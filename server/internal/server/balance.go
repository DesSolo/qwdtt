package server

import (
	"context"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

type wgPool struct {
	sync.Mutex
	sessions map[string]*wgSession
}

type wgSession struct {
	conn        net.Conn
	workers     []*wgWorker
	next, count int
	start       time.Time
}

// Only the session reads UDP. Each handler owns its queue and cancellation.
type wgWorker struct {
	net.Conn
	lastSeen atomic.Int64
	queue    chan []byte
	remove   func()
}

func (w *wgWorker) receive(ctx context.Context, b []byte) (int, error) {
	if w.queue == nil {
		w.Conn.SetReadDeadline(time.Now().Add(30 * time.Minute))
		return w.Conn.Read(b)
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case p, ok := <-w.queue:
		if !ok {
			return 0, net.ErrClosed
		}
		return copy(b, p), nil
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
		go p.downlink(id, g)
	}
	w := &wgWorker{Conn: g.conn, queue: make(chan []byte, 256)}
	w.lastSeen.Store(time.Now().UnixMilli())
	g.workers = append(g.workers, w)
	w.remove = func() {
		p.Lock()
		defer p.Unlock()
		for i, v := range g.workers {
			if v == w {
				g.workers = slices.Delete(g.workers, i, i+1)
				g.next, g.count = 0, 0
				if len(g.workers) == 0 && p.sessions[id] == g {
					delete(p.sessions, id)
					g.conn.Close()
				}
				break
			}
		}
	}
	return w, nil
}

func (p *wgPool) downlink(id string, g *wgSession) {
	var buf [65536]byte
	for {
		n, err := g.conn.Read(buf[:])
		p.Lock()
		if p.sessions[id] != g {
			p.Unlock()
			return
		}
		if err != nil {
			delete(p.sessions, id)
			g.conn.Close()
			for _, w := range g.workers {
				close(w.queue)
			}
			p.Unlock()
			return
		}
		w := g.pick(n, time.Now())
		select {
		case w.queue <- append([]byte(nil), buf[:n]...):
		default: // A slow relay must not stall other workers.
		}
		p.Unlock()
	}
}

func (g *wgSession) pick(n int, now time.Time) *wgWorker {
	if g.count == 0 {
		g.start = now
	}
	if g.count > 0 && now.Sub(g.start) >= 15*time.Millisecond {
		g.next = (g.next + 1) % len(g.workers)
		g.count = 0
		g.start = now
	}
	// A disconnected client may leave old DTLS workers behind. Prefer
	// workers seen within two normal keepalive intervals. A sleeping
	// client may have no recent worker, so retain round robin then.
	for i := 0; i < len(g.workers); i++ {
		idx := (g.next + i) % len(g.workers)
		if now.UnixMilli()-g.workers[idx].lastSeen.Load() <= 10000 {
			if i != 0 {
				g.next = idx
				g.count = 0
				g.start = now
			}
			break
		}
	}
	w := g.workers[g.next]
	limit := 1
	switch {
	case n > 1100:
		limit = 64
	case n > 700:
		limit = 24
	case n > 300:
		limit = 8
	case n > 100:
		limit = 3
	}
	g.count++
	if g.count >= limit {
		g.next = (g.next + 1) % len(g.workers)
		g.count = 0
	}
	return w
}
