package main

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

func TestRawSocksConfig(t *testing.T) {
	for _, c := range [][3]string{
		{"bad", "8.8.8.8", "1280"},
		{"10.70.0.1", "bad", "1280"},
		{"10.70.0.1", "", "1280"},
		{"10.70.0.1", "8.8.8.8", "0"},
		{"10.70.0.1", "8.8.8.8", "9000"},
	} {
		if dev, _, err := newRawStack(c[0], c[1], c[2]); err == nil {
			dev.Close()
			t.Errorf("accepted %v", c)
		}
	}
}

func TestRawSocksPackets(t *testing.T) {
	a, client, err := newRawStack("10.70.0.1", "8.8.8.8, 1.1.1.1", "1280")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, server, err := newRawStack("10.70.0.2", "8.8.8.8", "1280")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	dst := netip.MustParseAddrPort("10.70.0.2:5050")
	listener, err := server.ListenUDPAddrPort(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	conn, err := client.DialUDPAddrPort(netip.AddrPort{}, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, readBufSize)
		n, err := (rawPackets{a}).Read(buf)
		if err == nil {
			_, err = (rawPackets{b}).Write(buf[:n])
		}
		done <- err
	}()
	if _, err = conn.Write([]byte("rawsocks")); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("packet transfer blocked")
	}
	listener.SetReadDeadline(time.Now().Add(time.Second))
	var buf [32]byte
	n, err := listener.Read(buf[:])
	if err != nil || string(buf[:n]) != "rawsocks" {
		t.Fatalf("received %q: %v", buf[:n], err)
	}
}

func TestRawSocksStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dev, _, err := newRawStack("10.70.0.1", "8.8.8.8", "1280")
	if err != nil {
		t.Fatal(err)
	}
	d := NewDispatcherPendingTUN(ctx, NewStats())
	d.AttachTUN(rawPackets{dev})
	done := make(chan struct{})
	go func() {
		cancel()
		dev.Close()
		d.Shutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("dispatcher did not stop")
	}
}
