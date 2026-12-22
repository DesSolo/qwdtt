package server

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/stats"
	"github.com/DesSolo/qwdtt/server/internal/transport"
)

func TestWGSharedEndpoint(t *testing.T) {
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	udp.SetDeadline(time.Now().Add(3 * time.Second))
	s := new(Server)
	s.cfg.BalanceWG = true
	join := func(id string) *wgWorker {
		w, err := s.dialWG(udp.LocalAddr().String(), id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { w.Close() })
		return w
	}
	a, b, c := join("one"), join("one"), join("two")
	if a.LocalAddr().String() != b.LocalAddr().String() || a.LocalAddr().String() == c.LocalAddr().String() {
		t.Fatal("unexpected endpoint sharing")
	}
	for i, w := range []*wgWorker{a, b, b} {
		if i == 2 {
			a.Close()
		}
		if _, err := udp.WriteTo([]byte{byte(i)}, b.LocalAddr()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		var data [16]byte
		n, err := w.receive(ctx, data[:])
		cancel()
		if err != nil || n != 1 || int(data[0]) != i {
			t.Fatalf("packet %d: %v %v", i, data[:n], err)
		}
	}
	b.Close()
	c.Close()
	s.wg.Lock()
	defer s.wg.Unlock()
	if len(s.wg.sessions) != 0 {
		t.Fatal("session leak")
	}
}

func TestWGChunk(t *testing.T) {
	a, b := new(wgWorker), new(wgWorker)
	g := wgSession{workers: []*wgWorker{a, b}}
	now := time.Now()
	a.lastSeen.Store(now.UnixMilli())
	b.lastSeen.Store(now.UnixMilli())
	for i := 0; i < 64; i++ {
		if g.pick(1300, now) != a {
			t.Fatal(i)
		}
	}
	if g.pick(1300, now) != b || g.pick(1300, now.Add(15*time.Millisecond)) != a {
		t.Fatal("rotation")
	}
}

func TestWGSkipStale(t *testing.T) {
	a, b := new(wgWorker), new(wgWorker)
	g := wgSession{workers: []*wgWorker{a, b}}
	now := time.Now()
	b.lastSeen.Store(now.UnixMilli())
	if g.pick(90, now) != b {
		t.Fatal("selected stale connection")
	}
	a.lastSeen.Store(now.UnixMilli())
	if g.pick(90, now) != a {
		t.Fatal("did not resume")
	}
}

func TestWGReconnect(t *testing.T) {
	now := time.Now()
	old, fresh := new(wgWorker), new(wgWorker)
	old.lastSeen.Store(now.Add(-20 * time.Second).UnixMilli())
	g := &wgSession{workers: []*wgWorker{old}}
	p := wgPool{sessions: map[string]*wgSession{"device": g}}
	if g.pick(90, now) != old {
		t.Fatal("sleeping worker skipped")
	}
	p.resetActivity("device")
	if g.pick(90, now) != nil {
		t.Fatal("stale worker used after GETCONF")
	}
	fresh.lastSeen.Store(now.UnixMilli())
	g.workers = append(g.workers, fresh)
	if g.pick(90, now) != fresh {
		t.Fatal("new worker skipped")
	}
	old.lastSeen.Store(now.UnixMilli())
	if g.pick(90, now) != old {
		t.Fatal("worker did not rejoin")
	}
	if g.pick(90, now.Add(wgFreshness+time.Second)) != nil {
		t.Fatal("expired worker selected")
	}
}

func TestWGQueueOverflow(t *testing.T) {
	s := &Server{meter: stats.New()}
	w := &wgWorker{queue: make(chan wgPacket, 1)}
	w.lastSeen.Store(time.Now().UnixMilli())
	g := &wgSession{workers: []*wgWorker{w}}
	for i := 0; i < 2; i++ {
		b := transport.GetBuf()
		(*b)[0] = byte(i)
		s.enqueueWG(g, wgPacket{b, 1})
	}
	if s.meter.WGQueueDrops.Load() != 1 {
		t.Fatal("missing drop")
	}
	var b [1]byte
	if n, err := w.receive(t.Context(), b[:]); err != nil || n != 1 || b[0] != 0 {
		t.Fatal("queued packet corrupted")
	}
}

func TestWGConcurrentClose(t *testing.T) {
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	s := &Server{meter: stats.New()}
	s.cfg.BalanceWG = true
	w, err := s.dialWG(udp.LocalAddr().String(), "one")
	if err != nil {
		t.Fatal(err)
	}
	g := s.wg.sessions["one"]
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 512; i++ {
			s.enqueueWG(g, wgPacket{transport.GetBuf(), 1})
			if i == 0 {
				close(started)
			}
		}
	}()
	<-started
	w.Close()
	<-done
	if len(w.queue) != 0 {
		t.Fatal("closed worker retained buffers")
	}
}
