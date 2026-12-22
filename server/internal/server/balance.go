package server

import (
	"context"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/transport"
)

const (
	wgQueueDepth = 256
	// Два интервала keepalive при выключенном экране.
	wgFreshness   = 40 * time.Second
	wgIdleTimeout = 90 * time.Second
)

type wgPacket struct {
	buf *[]byte
	n   int
}

type wgPool struct {
	sync.Mutex
	sessions map[string]*wgSession
}

// При захвате обоих замков первым берём wgPool, затем wgSession.
type wgSession struct {
	mu          sync.Mutex
	closed      bool
	conn        net.Conn
	workers     []*wgWorker
	next, count int
	start       time.Time
}

// Only the session reads UDP. Each handler owns its queue and cancellation.
type wgWorker struct {
	net.Conn
	lastSeen atomic.Int64
	queue    chan wgPacket
	remove   func()
}

func (w *wgWorker) receive(ctx context.Context, b []byte) (int, error) {
	if w.queue == nil {
		w.Conn.SetReadDeadline(time.Now().Add(30 * time.Minute))
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return w.Conn.Read(b)
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case p, ok := <-w.queue:
		if !ok {
			return 0, net.ErrClosed
		}
		n := copy(b, (*p.buf)[:p.n])
		transport.PutBuf(p.buf)
		return n, nil
	}
}

func (w *wgWorker) Close() error {
	if w.remove == nil {
		return w.Conn.Close()
	}
	w.remove()
	return nil
}

func openWG(addr string) (net.Conn, error) {
	c, err := net.Dial("udp", addr)
	if err != nil {
		return nil, err
	}
	u := c.(*net.UDPConn)
	u.SetReadBuffer(2 << 20)
	u.SetWriteBuffer(2 << 20)
	return c, nil
}

func (s *Server) dialWG(addr, id string) (*wgWorker, error) {
	if !s.cfg.BalanceWG {
		c, err := openWG(addr)
		if err != nil {
			return nil, err
		}
		return &wgWorker{Conn: c}, nil
	}
	p := &s.wg
	p.Lock()
	defer p.Unlock()
	if p.sessions == nil {
		p.sessions = make(map[string]*wgSession)
	}
	g := p.sessions[id]
	if g == nil {
		c, err := openWG(addr)
		if err != nil {
			return nil, err
		}
		g = &wgSession{conn: c}
		p.sessions[id] = g
		go s.downlink(id, g)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	w := &wgWorker{Conn: g.conn, queue: make(chan wgPacket, wgQueueDepth)}
	w.lastSeen.Store(time.Now().UnixMilli())
	g.workers = append(g.workers, w)
	w.remove = func() {
		p.Lock()
		defer p.Unlock()
		g.mu.Lock()
		defer g.mu.Unlock()
		for i, v := range g.workers {
			if v == w {
				g.workers = slices.Delete(g.workers, i, i+1)
				g.next, g.count = 0, 0
				if !g.closed {
					close(w.queue)
				}
				for pkt := range w.queue {
					transport.PutBuf(pkt.buf)
				}
				if len(g.workers) == 0 && p.sessions[id] == g {
					g.closed = true
					delete(p.sessions, id)
					g.conn.Close()
				}
				break
			}
		}
	}
	return w, nil
}

// После нового GETCONF старый воркер должен подтвердить активность.
// Это также позволяет пережить повторный GETCONF без разрыва живых соединений.
func (p *wgPool) resetActivity(id string) {
	p.Lock()
	defer p.Unlock()
	if g := p.sessions[id]; g != nil {
		g.mu.Lock()
		defer g.mu.Unlock()
		for _, w := range g.workers {
			w.lastSeen.Store(0)
		}
		g.count = 0
	}
}

func (s *Server) downlink(id string, g *wgSession) {
	for {
		b := transport.GetBuf()
		n, err := g.conn.Read(*b)
		if err != nil {
			transport.PutBuf(b)
			s.wg.Lock()
			defer s.wg.Unlock()
			if s.wg.sessions[id] == g {
				g.mu.Lock()
				defer g.mu.Unlock()
				delete(s.wg.sessions, id)
				g.closed = true
				g.conn.Close()
				for _, w := range g.workers {
					close(w.queue)
				}
			}
			return
		}
		s.enqueueWG(g, wgPacket{b, n})
	}
}

func (s *Server) enqueueWG(g *wgSession, pkt wgPacket) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closed {
		if w := g.pick(pkt.n, time.Now()); w != nil {
			select {
			case w.queue <- pkt:
				return
			default:
				s.meter.WGQueueDrops.Add(1)
			}
		}
	}
	transport.PutBuf(pkt.buf)
}

func (g *wgSession) pick(n int, now time.Time) *wgWorker {
	if g.count == 0 {
		g.start = now
	}
	if g.count > 0 && now.Sub(g.start) >= transport.DownlinkMaxDwell {
		g.next = (g.next + 1) % len(g.workers)
		g.count = 0
		g.start = now
	}
	// Не отправляем пакеты в неподтверждённые или зависшие соединения.
	var w *wgWorker
	for i := 0; i < len(g.workers); i++ {
		idx := (g.next + i) % len(g.workers)
		if seen := g.workers[idx].lastSeen.Load(); seen != 0 && now.UnixMilli()-seen <= wgFreshness.Milliseconds() {
			w = g.workers[idx]
			if i != 0 {
				g.next = idx
				g.count = 0
				g.start = now
			}
			break
		}
	}
	if w == nil {
		return nil
	}
	g.count++
	if g.count >= transport.DownlinkChunkSize(n) {
		g.next = (g.next + 1) % len(g.workers)
		g.count = 0
	}
	return w
}
