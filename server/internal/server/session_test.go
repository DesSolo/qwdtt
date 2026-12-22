package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/config"
	"github.com/DesSolo/qwdtt/server/internal/raw"
	"github.com/DesSolo/qwdtt/server/internal/transport"
	"github.com/DesSolo/qwdtt/server/internal/wireguard"
)

func TestRawAndWireGuardSessions(t *testing.T) {
	dir := t.TempDir()
	const legacy = `{"passwords":{"first":{"device_id":"phone"},"second":{}},"devices":{}}`
	if err := os.WriteFile(filepath.Join(dir, "passwords.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := New(config.Config{BalanceWG: true, ConfigDir: dir, MainPass: "owner", DNS: "8.8.8.8"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	router := raw.NewRouter(nil, s.meter)
	listen := func(name string, handler func(net.Conn)) *net.UDPAddr {
		l, err := transport.ListenPackets(name, "127.0.0.1:0", s.keys, s.diag)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { defer close(done); serveConnections(ctx, l, handler) }()
		t.Cleanup(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Error("listener did not stop")
			}
		})
		return l.Addr().(*net.UDPAddr)
	}
	raw := listen("raw", func(c net.Conn) { router.Handle(ctx, c, s.access, s.cfg.DNS) })
	endpoint, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer endpoint.Close()
	direct := listen("direct", func(c net.Conn) {
		s.handleConn(ctx, c, endpoint.LocalAddr().String(), &wireguard.Keys{ServerPublic: "test"})
	})
	client := func(addr *net.UDPAddr, password string) func(string) string {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		key, err := transport.DeriveKey(password)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := transport.NewObfsConfig("audio")
		st, _ := transport.NewObfsState()
		return func(payload string) string {
			t.Helper()
			wire, err := transport.WrapPacket(key, []byte(payload), cfg, st, nil)
			if err != nil {
				t.Fatal(err)
			}
			c.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := c.WriteToUDP(wire, addr); err != nil {
				t.Fatal(err)
			}
			reply := make([]byte, 2048)
			size, err := c.Read(reply)
			if err != nil {
				t.Fatal(err)
			}
			reply = reply[:size]
			buf := make([]byte, 2048)
			n, err := transport.UnwrapPacket(key, reply, buf)
			if err != nil {
				t.Fatal(err)
			}
			return string(buf[:n])
		}
	}
	first, second := client(raw, "first"), client(raw, "second")
	if !strings.HasPrefix(first("GETCONF_RAW:phone|first"), "RAWCONF:") || !strings.HasPrefix(second("GETCONF_RAW:laptop|second"), "RAWCONF:") {
		t.Fatal("no raw configuration")
	}
	const ping = "\xff\x00"
	if first(ping) != "\xff" || second(ping) != "\xff" {
		t.Fatal("missing pong")
	}
	wg := client(direct, "first")
	if !strings.Contains(wg("GETCONF:9123|phone|first"), "Endpoint = 127.0.0.1:9123") {
		t.Fatal("missing WireGuard config after RAW")
	}
	if wg(ping) != "\xff" || wg(ping) != "\xff" {
		t.Fatal("missing WG keepalive reply")
	}
	if _, err := s.access.Deactivate("first"); err != nil {
		t.Fatal(err)
	}
	if second(ping) != "\xff" {
		t.Fatal("second session interrupted")
	}
	if err := s.access.Reload(); err != nil {
		t.Fatal(err)
	}
	entries := s.access.List()
	if !entries["first"].IsDeactivated || entries["second"].IsDeactivated {
		t.Fatal("unexpected state after reload")
	}
	cancel()
}
