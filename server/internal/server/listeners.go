package server

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

func serveConnections(ctx context.Context, l net.Listener, handle func(net.Conn)) {
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	var connections sync.WaitGroup
	defer connections.Wait()
	for ctx.Err() == nil {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return
			}
			log.Printf("[SERVER] accept %s: %v", l.Addr(), err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		connections.Go(func() {
			closeConn := sync.OnceFunc(func() { c.Close() })
			stop := context.AfterFunc(ctx, closeConn)
			defer stop()
			defer closeConn()
			handle(c)
		})
	}
}

func serveHTTP(ctx context.Context, addr string, handler http.Handler, cert, key string) {
	server := &http.Server{
		Addr:              addr,
		Handler:           http.MaxBytesHandler(handler, 64<<10),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
	}
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	var err error
	if cert != "" {
		log.Printf("[ADMIN API] HTTPS на %s", addr)
		err = server.ListenAndServeTLS(cert, key)
	} else {
		log.Printf("[API] HTTP на %s", addr)
		err = server.ListenAndServe()
	}
	if !errors.Is(err, http.ErrServerClosed) {
		log.Printf("[HTTP] %s: %v", addr, err)
	}
}
