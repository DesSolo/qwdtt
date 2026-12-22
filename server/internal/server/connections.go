package server

import (
	"context"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/dtls/v3"

	"github.com/DesSolo/qwdtt/server/internal/transport"
	"github.com/DesSolo/qwdtt/server/internal/wireguard"
)

func (s *Server) handleConn(ctx context.Context, clientConn net.Conn, wgEndpoint string, keys *wireguard.Keys) {
	atomic.AddInt64(&s.meter.Total, 1)

	// DTLS-клиенты (обратная совместимость): хендшейк перед чтением данных.
	// Прямые (-notls) клиенты приходят уже как directConn — RTP-obfs AEAD
	// уже дал шифрование+аутентификацию, второй хендшейк не нужен.
	if dtlsConn, ok := clientConn.(*dtls.Conn); ok {
		hctx, hcancel := context.WithTimeout(ctx, 60*time.Second)
		if err := dtlsConn.HandshakeContext(hctx); err != nil {
			hcancel()
			// Диагностическая проба (netdiag.go) — не DTLS-клиент, ответ
			// уже отправлен; это не ошибка рукопожатия.
			if !strings.Contains(err.Error(), transport.ErrDiagnosticProbe.Error()) {
				log.Printf("[DTLS] [ERR] Handshake failed from %s: %v", clientConn.RemoteAddr().String(), err)
			}
			return
		}
		hcancel()
	}

	atomic.AddInt32(&s.meter.Connections, 1)
	defer atomic.AddInt32(&s.meter.Connections, -1)

	hello, ok := s.access.ReadHello(clientConn, "GETCONF")
	if !ok {
		return
	}
	response, release, accepted := s.access.StartWG(clientConn, hello, keys, s.cfg.DNS)
	if !accepted {
		clientConn.Write([]byte(response))
		return
	}
	defer release()
	if hello.Configure {
		if _, err := clientConn.Write([]byte(response)); err != nil {
			return
		}
		if s.cfg.BalanceWG {
			s.wg.resetActivity(hello.DeviceID)
		}
	}
	buf := make([]byte, 1600)
	clientConn.SetReadDeadline(time.Now().Add(5 * time.Minute))
	n, err := clientConn.Read(buf)
	if err != nil {
		return
	}
	clientConn.SetReadDeadline(time.Time{})
	firstPacket := buf[:n]
	if string(firstPacket) == "READY" {
		clientConn.Write([]byte("READY_OK"))
		clientConn.SetReadDeadline(time.Now().Add(10 * time.Minute))
		n, err = clientConn.Read(buf)
		if err != nil {
			return
		}
		clientConn.SetReadDeadline(time.Time{})
		firstPacket = buf[:n]
	}

	// WG прокси
	wgConn, err := s.dialWG(wgEndpoint, hello.DeviceID)
	if err != nil {
		return
	}
	defer wgConn.Close()

	// Трекинг онлайн-статуса
	defer s.meter.Track(hello.DeviceID)()

	pctx, pcancel := context.WithCancel(ctx)
	defer pcancel()

	context.AfterFunc(pctx, func() {
		clientConn.SetDeadline(time.Now())
		if !s.cfg.BalanceWG {
			wgConn.SetDeadline(time.Now())
		}
	})

	var proxyWg sync.WaitGroup
	proxyWg.Add(2)

	// Клиент → WG
	go func() {
		defer proxyWg.Done()
		defer pcancel()
		idle := 30 * time.Minute
		if s.cfg.BalanceWG {
			idle = wgIdleTimeout
		}
		for pkt := firstPacket; pctx.Err() == nil; {
			if wgConn.queue != nil {
				wgConn.lastSeen.Store(time.Now().UnixMilli())
			}
			if len(pkt) > 0 && pkt[0] == 0xff {
				transport.AnswerKeepalive(clientConn, len(pkt))
			} else {
				if _, err := wgConn.Write(pkt); err != nil {
					return
				}
				atomic.AddInt64(&s.meter.FromClient, int64(len(pkt)))
			}
			clientConn.SetReadDeadline(time.Now().Add(idle))
			if pctx.Err() != nil {
				return
			}
			n, err := clientConn.Read(buf)
			if err != nil {
				return
			}
			pkt = buf[:n]
		}
	}()

	// WG → Клиент
	go func() {
		defer proxyWg.Done()
		defer pcancel()
		b := transport.GetBuf()
		defer transport.PutBuf(b)
		for {
			select {
			case <-pctx.Done():
				return
			default:
			}
			nn, err := wgConn.receive(pctx, *b)
			if err != nil {
				if transport.IsTimeout(err) {
					if pctx.Err() != nil {
						return
					}
					continue
				}
				return
			}
			atomic.AddInt64(&s.meter.ToClient, int64(nn))
			// Учёт трафика теперь происходит через IpcGet()

			if _, err := clientConn.Write((*b)[:nn]); err != nil {
				return
			}
		}
	}()

	proxyWg.Wait()
}
