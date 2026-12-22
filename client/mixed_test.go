package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/armon/go-socks5"
)

func TestMixedProxy(t *testing.T) {
	origin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy credentials leaked")
		}
		io.WriteString(w, "ok")
	})
	plain := httptest.NewServer(origin)
	defer plain.Close()
	tls := httptest.NewTLSServer(origin)
	defer tls.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	socks, err := socks5.New(&socks5.Config{Credentials: socks5.StaticCredentials{"test": "pass"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveHTTPProxy(ctx, ln, "mixed", socks.ServeConn, (&net.Dialer{}).DialContext, true, "test", "pass")
	}()
	// Открытое соединение без данных не должно блокировать других клиентов.
	idle, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	for _, tc := range []struct {
		proxy, target string
		status        int
	}{
		{"http://", plain.URL, 407},
		{"http://test:pass@", plain.URL, 200},
		{"http://test:pass@", tls.URL, 200},
		{"socks5://test:pass@", plain.URL, 200},
	} {
		u, _ := url.Parse(tc.proxy + addr)
		tr := tls.Client().Transport.(*http.Transport).Clone()
		tr.Proxy = http.ProxyURL(u)
		client := http.Client{Transport: tr, Timeout: 3 * time.Second}
		resp, err := client.Get(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		tr.CloseIdleConnections()
		if err != nil || resp.StatusCode != tc.status || (tc.status == 200 && string(body) != "ok") {
			t.Fatalf("%s: %v %d %q", tc.proxy, err, resp.StatusCode, body)
		}
	}
	// CONNECT и начало потока могут прийти в одном TCP-сегменте.
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(c, "CONNECT "+plain.Listener.Addr().String()+" HTTP/1.1\r\nHost: "+plain.Listener.Addr().String()+"\r\nProxy-Authorization: Basic dGVzdDpwYXNz\r\n\r\nGET / HTTP/1.0\r\n\r\n")
	r := bufio.NewReader(c)
	for i := 0; i < 2; i++ {
		resp, err := http.ReadResponse(r, nil)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("response %d: %v %v", i, resp, err)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("proxy did not stop")
	}
}
