package server

import (
	"context"
	"net"
	"testing"
	"time"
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
