package server

import (
	"context"
	"flag"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/config"
	"github.com/DesSolo/qwdtt/server/internal/profile"
)

func TestCancelStopsAcceptAndRead(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		serveConnections(ctx, l, func(conn net.Conn) {
			close(started)
			conn.Read(make([]byte, 1))
		})
	}()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no connection")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("listener stuck on shutdown")
	}
}

func TestAdminIsOptIn(t *testing.T) {
	parse := func(args ...string) (config.Config, error) {
		return config.Parse(flag.NewFlagSet("test", flag.ContinueOnError), args)
	}
	cfg, err := parse()
	if err != nil || cfg.AdminListen != "" || cfg.Listen != "0.0.0.0:56000" {
		t.Fatal("unexpected listener defaults", err)
	}
	if _, err := parse("-admin-listen", "127.0.0.1:8443"); err == nil {
		t.Fatal("accepted incomplete TLS configuration")
	}
	for _, path := range []string{"/", "/panel.js", "/admin/passwords", "/admin/profile"} {
		w := httptest.NewRecorder()
		profile.Handler(nil).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s exposed on profile API", path)
		}
	}
}
