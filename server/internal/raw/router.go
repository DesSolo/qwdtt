package raw

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/access"
	"github.com/DesSolo/qwdtt/server/internal/network"
	"github.com/DesSolo/qwdtt/server/internal/stats"
	"github.com/DesSolo/qwdtt/server/internal/transport"
)

// ==================== Raw-IP роутер (без WireGuard) ====================
//
// Полностью параллельный WG-пути транспорт: клиент шлёт/получает сырые IP-
// пакеты прямо через RTP-obfs/TURN (см. -listen-raw), без WireGuard-протокола
// и без loopback-UDP-хопа в userspace WG. Аплинк — просто Write в TUN, ядро
// само маршрутизирует/NAT'ит дальше; даунлинк — один общий ридер TUN,
// раздающий пакеты по dst IP в нужную клиентскую сессию.

// downlinkChunkSizeFor — сколько подряд downlink-пакетов такого размера
// уходят через один и тот же воркер/TURN-relay, прежде чем переключиться на
// следующий. Как и в клиентском dispatcher.go (chunkSizeFor): без этого
// пакеты одного TCP-потока летят вперемешку через relay с разным latency →
// reorder на клиенте → cwnd collapse. Размер зависит от размера пакета по
// той же логике, что и на клиенте — крупные пакеты группируем покрупнее,
// мелкие (вероятно ACK встречного аплоада) переключаем/размазываем быстрее.
// Аплинк размазывается по воркерам естественно (каждый воркер пишет в общий
// TUN сам по себе), а вот даунлинк — один читатель (downlinkLoop), поэтому
// распределение по воркерам нужно делать явно.
const downlinkMaxDwellMS = 15

// downlinkChunkSizeFor зеркалит chunkSizeFor из client/dispatcher.go —
// это отдельный Go-модуль (собственный go.mod), общий код не переиспользуется,
// но пороги должны совпадать с клиентскими для симметричного поведения.
func downlinkChunkSizeFor(pktSize int) int {
	switch {
	case pktSize > 1100:
		return 64
	case pktSize >= 701:
		return 24
	case pktSize >= 301:
		return 8
	case pktSize >= 101:
		return 3
	default:
		return 1
	}
}

// downlinkWorkerBuf — глубина канала пакетов, ожидающих отправки через один
// relay-воркер. Тот же порядок величины, что клиентский returnChBuf (BDP при
// ~70-80 Мбит/с и RTT 50-60мс), с запасом на то, что здесь общий downlinkLoop
// раздаёт пакеты быстрее, чем один relay успевает их вытолкнуть в сеть.
const downlinkWorkerBuf = 256

// downlinkWorker — per-conn writer: раньше downlinkLoop писал в conn.Write
// синхронно сам, из единственного потока на весь сервер — если один relay
// подтормаживал, вставал весь downlink всех клиентов сразу. Теперь
// downlinkLoop только раскладывает пакеты по каналам (быстро, неблокирующе),
// а фактическую запись в каждый conn делает своя горутина — так запись в N
// relay идёт параллельно, и медленный конкретный relay не блокирует остальные.
type downlinkWorker struct {
	meter    *stats.Meter
	conn     net.Conn
	deviceID string
	sendCh   chan []byte
	done     chan struct{}
}

func newDownlinkWorker(conn net.Conn, deviceID string, meter *stats.Meter) *downlinkWorker {
	w := &downlinkWorker{meter: meter,
		conn:     conn,
		deviceID: deviceID,
		sendCh:   make(chan []byte, downlinkWorkerBuf),
		done:     make(chan struct{}),
	}
	go w.run()
	return w
}

func (w *downlinkWorker) run() {
	defer close(w.done)
	for pkt := range w.sendCh {
		if _, err := w.conn.Write(pkt); err == nil {
			atomic.AddInt64(&w.meter.ToClient, int64(len(pkt)))
			w.meter.AddDownload(w.deviceID, int64(len(pkt)))
		}
		putBuf2048(pkt)
	}
}

// enqueue кладёт пакет в очередь на отправку. Неблокирующе: если воркер
// отстаёт и канал переполнен, пакет дропается — как и раньше при синхронной
// записи, отставший relay не должен задерживать остальных или копить
// неограниченную очередь просроченных данных.
func (w *downlinkWorker) enqueue(pkt []byte) bool {
	select {
	case w.sendCh <- pkt:
		return true
	default:
		putBuf2048(pkt)
		return false
	}
}

func (w *downlinkWorker) stop() {
	close(w.sendCh)
	<-w.done
}

type rawClientSessions struct {
	workers      []*downlinkWorker
	rrIndex      int
	rrCount      int
	chunkStartTs int64 // unix millis начала текущего chunk'а — для downlinkMaxDwellMS
}

type Router struct {
	meter           *stats.Meter
	file            *os.File
	mu              sync.RWMutex
	sessions        map[string]*rawClientSessions // keyed by assigned raw IP клиента
	uplinkErrLogged uint32                        // чтобы не заспамить лог при устойчивой ошибке записи
	firstUplink     uint32
	firstDownlink   uint32
	noSessionLogged uint32
}

func createRawTUNFile(name string) (*os.File, error) {
	return network.CreateBasicTUNFile(name, false)
}

func Open(manageNetwork bool, meter *stats.Meter) (*Router, error) {
	network.RunCmdSilent("ip", "link", "del", network.RawIfaceName)
	time.Sleep(100 * time.Millisecond)

	tunFile, err := createRawTUNFile(network.RawIfaceName)
	if err != nil {
		return nil, fmt.Errorf("raw TUN: %w", err)
	}

	for _, cmd := range [][]string{
		{"ip", "addr", "add", network.RawServerCIDR, "dev", network.RawIfaceName},
		{"ip", "link", "set", "mtu", fmt.Sprintf("%d", network.RawMTU), "dev", network.RawIfaceName},
		{"ip", "link", "set", network.RawIfaceName, "up"},
	} {
		out, err := network.RunCmd(cmd[0], cmd[1:]...)
		if err != nil && !strings.Contains(out, "File exists") {
			tunFile.Close()
			return nil, fmt.Errorf("%s: %s", strings.Join(cmd, " "), out)
		}
	}

	if manageNetwork {
		if err := network.SetupRawNAT(network.RawIfaceName); err != nil {
			tunFile.Close()
			return nil, err
		}
	}

	r := NewRouter(tunFile, meter)
	go r.downlinkLoop()
	log.Printf("[RAW] TUN %s поднят (%s), MTU %d", network.RawIfaceName, network.RawServerCIDR, network.RawMTU)
	return r, nil
}

func (r *Router) downlinkLoop() {
	buf := make([]byte, 2048)
	for {
		n, err := r.file.Read(buf)
		if err != nil {
			log.Printf("[RAW] downlink остановлен: %v", err)
			return
		}
		pkt := buf[:n]
		if len(pkt) < 20 || pkt[0]>>4 != 4 {
			continue // короткий пакет или не IPv4 — raw-режим IPv6 не поддерживает, как и WG-путь
		}
		dst := net.IP(pkt[16:20]).String()
		if !r.enqueueDownlink(dst, pkt) {
			if atomic.CompareAndSwapUint32(&r.noSessionLogged, 0, 1) {
				log.Printf("[RAW] downlink: нет сессии для %s (пакет от интернета, но клиент не зарегистрирован)", dst)
			}
			continue
		}
		if atomic.CompareAndSwapUint32(&r.firstDownlink, 0, 1) {
			log.Printf("[RAW] Первый downlink-пакет доставлен клиенту %s (%d байт)", dst, len(pkt))
		}
	}
}

// Выбор воркера и неблокирующая отправка идут под одним замком.
// Иначе unregister может закрыть канал между этими операциями.
func (r *Router) enqueueDownlink(dst string, pkt []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	w := r.pickDownlinkLocked(dst, len(pkt))
	if w == nil {
		return false
	}
	out := getBuf2048()[:len(pkt)]
	copy(out, pkt)
	w.enqueue(out)
	return true
}

func (r *Router) pickDownlinkLocked(dst string, pktSize int) *downlinkWorker {
	cs := r.sessions[dst]
	if cs == nil || len(cs.workers) == 0 {
		return nil
	}
	if cs.rrIndex >= len(cs.workers) {
		cs.rrIndex = 0
	}

	now := time.Now().UnixMilli()
	if cs.chunkStartTs == 0 {
		cs.chunkStartTs = now
	} else if now-cs.chunkStartTs >= downlinkMaxDwellMS {
		cs.rrIndex = (cs.rrIndex + 1) % len(cs.workers)
		cs.rrCount = 0
		cs.chunkStartTs = now
	}

	w := cs.workers[cs.rrIndex]
	cs.rrCount++
	if cs.rrCount >= downlinkChunkSizeFor(pktSize) {
		cs.rrIndex = (cs.rrIndex + 1) % len(cs.workers)
		cs.rrCount = 0
		cs.chunkStartTs = now
	}
	return w
}

func (r *Router) register(ip string, conn net.Conn, deviceID string) *downlinkWorker {
	w := newDownlinkWorker(conn, deviceID, r.meter)
	r.mu.Lock()
	cs := r.sessions[ip]
	if cs == nil {
		cs = &rawClientSessions{}
		r.sessions[ip] = cs
	}
	cs.workers = append(cs.workers, w)
	r.mu.Unlock()
	return w
}

func (r *Router) unregister(ip string, w *downlinkWorker) {
	r.mu.Lock()
	if cs := r.sessions[ip]; cs != nil {
		for i, existing := range cs.workers {
			if existing == w {
				cs.workers = append(cs.workers[:i], cs.workers[i+1:]...)
				break
			}
		}
		if cs.rrIndex >= len(cs.workers) {
			cs.rrIndex = 0
		}
		cs.rrCount = 0
		if len(cs.workers) == 0 {
			delete(r.sessions, ip)
		}
	}
	r.mu.Unlock()
	// stop() вне r.mu — ждёт завершения writer-горутины (после close(sendCh)
	// она дожигает уже поставленные в очередь пакеты), не держим лок роутера
	// на время этого ожидания.
	w.stop()
}

func (r *Router) writeUplink(pkt []byte) error {
	_, err := r.file.Write(pkt)
	return err
}

// Handle обслуживает клиента в raw-IP режиме: сначала GETCONF_RAW
// (пароль + deviceID), выдаём IP/DNS/MTU, дальше просто перекачиваем сырые
// IP-пакеты между activeConn и общим TUN-роутером. Никакого WireGuard.
func (router *Router) Handle(ctx context.Context, clientConn net.Conn, svc *access.Service, dns string) {
	meter := router.meter
	atomic.AddInt64(&meter.Total, 1)
	atomic.AddInt32(&meter.Connections, 1)
	defer atomic.AddInt32(&meter.Connections, -1)

	hello, ok := svc.ReadHello(clientConn, "GETCONF_RAW")
	if !ok {
		return
	}
	assignedIP, release, accepted := svc.StartRaw(clientConn, hello)
	if !accepted {
		if hello.Configure || assignedIP != "NOCONF" {
			clientConn.Write([]byte(assignedIP))
		}
		return
	}
	defer release()
	if hello.Configure {
		if _, err := fmt.Fprintf(clientConn, "RAWCONF:%s|%s|%d", assignedIP, dns, network.RawMTU); err != nil {
			return
		}
	}
	deviceID := hello.DeviceID
	dlWorker := router.register(assignedIP, clientConn, deviceID)
	defer router.unregister(assignedIP, dlWorker)
	log.Printf("[RAW] Сессия %s зарегистрирована (ip=%s, getConf=%v)", deviceID, assignedIP, hello.Configure)
	defer log.Printf("[RAW] Сессия %s (ip=%s) завершена", deviceID, assignedIP)

	defer meter.Track(deviceID)()

	b := transport.GetBuf()
	defer transport.PutBuf(b)
	assignedAddr := net.ParseIP(assignedIP).To4()
	// В отличие от классического WG-пути (30 минут простоя — не страшно, это
	// просто неиспользуемая горутина), мёртвая raw-сессия продолжает висеть в
	// r.sessions[ip].workers и отравляет round-robin в pickDownlinkConn для
	// НОВЫХ переподключений того же устройства. Читаем с коротким таймаутом
	// и реально закрываем сессию, если дольше idleTimeout не было ни данных,
	// ни network.Keepalive (клиент шлёт network.Keepalive каждые 15с — см. keepaliveInterval
	// в session.go), вместо того чтобы просто бесконечно перевзводить дедлайн.
	const idleTimeout = 90 * time.Second
	lastActivity := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		clientConn.SetReadDeadline(time.Now().Add(20 * time.Second))
		nn, err := clientConn.Read(*b)
		if err != nil {
			if transport.IsTimeout(err) {
				if ctx.Err() != nil {
					return
				}
				if time.Since(lastActivity) > idleTimeout {
					return
				}
				continue
			}
			return
		}
		lastActivity = time.Now()
		// Keepalive: первый байт 0xFF, размер переменный (25-44 байта,
		// имитация OPUS-тишины — см. keepaliveMinSize/MaxSize в client/
		// session.go). Раньше был жёстко 1 байт; первый байт настоящего
		// IPv4-пакета всегда 0x45 (версия 4, IHL 5) и никогда не 0xFF, так
		// что разбор по первому байту безопасен для любой длины.
		if nn > 0 && (*b)[0] == 0xFF {
			transport.AnswerKeepalive(clientConn, nn) // network.Keepalive
			continue
		}
		if strings.HasPrefix(string((*b)[:nn]), "DISCONNECT_RAW:") {
			// Клиент явно сообщил об отключении — сразу освобождаем слот,
			// не дожидаясь idleTimeout (см. комментарий выше и session.go).
			return
		}
		if nn < 20 || (*b)[0]>>4 != 4 || assignedAddr == nil || !bytes.Equal((*b)[12:16], assignedAddr) {
			continue
		}
		atomic.AddInt64(&meter.FromClient, int64(nn))
		meter.AddUpload(deviceID, int64(nn))
		if wErr := router.writeUplink((*b)[:nn]); wErr != nil {
			if atomic.CompareAndSwapUint32(&router.uplinkErrLogged, 0, 1) {
				log.Printf("[RAW] Ошибка записи в TUN (ip=%s): %v", assignedIP, wErr)
			}
		} else if atomic.CompareAndSwapUint32(&router.firstUplink, 0, 1) {
			log.Printf("[RAW] Первый uplink-пакет от %s записан в TUN (%d байт)", assignedIP, nn)
		}
	}
}

func NewRouter(file *os.File, meter *stats.Meter) *Router {
	return &Router{file: file, meter: meter, sessions: make(map[string]*rawClientSessions)}
}

func (r *Router) Close() error { return r.file.Close() }
