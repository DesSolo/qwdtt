package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"time"
)

type proxyDial func(context.Context, string, string) (net.Conn, error)

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

// Классификация идёт параллельно, чтобы медленный клиент не блокировал Accept.
type mixedListener struct {
	net.Listener
	ready chan net.Conn
	done  chan struct{}
	err   error
}

func (l *mixedListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ready:
		return c, nil
	case <-l.done:
		return nil, l.err
	}
}

func (l *mixedListener) dispatch(ctx context.Context, socks func(net.Conn) error) {
	defer close(l.done)
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			l.err = err
			return
		}
		go func() {
			stop := context.AfterFunc(ctx, func() { c.Close() })
			defer stop()
			c.SetReadDeadline(time.Now().Add(10 * time.Second))
			r := bufio.NewReader(c)
			b, err := r.Peek(1)
			if err != nil {
				c.Close()
				return
			}
			c.SetReadDeadline(time.Time{})
			conn := &bufferedConn{c, r}
			if b[0] == 5 {
				defer c.Close()
				socks(conn)
				return
			}
			select {
			case l.ready <- conn:
			case <-l.done:
				c.Close()
			case <-ctx.Done():
				c.Close()
			}
		}()
	}
}

func serveHTTPProxy(ctx context.Context, ln net.Listener, kind string, socks func(net.Conn) error, dial proxyDial, auth bool, user, pass string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if kind == "mixed" {
		ml := &mixedListener{Listener: ln, ready: make(chan net.Conn), done: make(chan struct{})}
		go ml.dispatch(ctx, socks)
		ln = ml
	}
	tr := &http.Transport{DialContext: dial, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 60 * time.Second}
	defer tr.CloseIdleConnections()
	forward := &httputil.ReverseProxy{Transport: tr, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.Header.Del("Proxy-Authorization")
		p.Out.Host = p.Out.URL.Host
	}}
	expected := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth && subtle.ConstantTimeCompare([]byte(r.Header.Get("Proxy-Authorization")), []byte(expected)) != 1 {
			w.Header().Set("Proxy-Authenticate", `Basic realm="qWDTT"`)
			http.Error(w, "Proxy authentication required", 407)
			return
		}
		if r.Method == http.MethodConnect {
			proxyConnect(w, r, dial)
			return
		}
		if r.URL.Scheme != "http" || r.URL.Host == "" || r.URL.User != nil {
			http.Error(w, "Expected absolute HTTP URL", 400)
			return
		}
		forward.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	defer srv.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	err := srv.Serve(ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func proxyConnect(w http.ResponseWriter, r *http.Request, dial proxyDial) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || host == "" || port == "" {
		http.Error(w, "Invalid CONNECT target", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	upstream, err := dial(ctx, "tcp", r.Host)
	cancel()
	if err != nil {
		http.Error(w, "Bad gateway", 502)
		return
	}
	defer upstream.Close()
	client, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if _, err = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	stop := context.AfterFunc(r.Context(), func() { client.Close(); upstream.Close() })
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		io.Copy(upstream, rw.Reader)
		if c, ok := upstream.(interface{ CloseWrite() error }); ok {
			c.CloseWrite()
		} else {
			upstream.Close()
		}
	}()
	io.Copy(client, upstream)
	client.Close()
	upstream.Close()
	<-done
}
