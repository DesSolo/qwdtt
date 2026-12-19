package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"wg-turn-client/internal/clientrun"
)

func TestShutdownWithActiveListener(t *testing.T) {
	for _, manual := range []bool{false, true} {
		name := "workers_exit"
		if manual {
			name = "manual_stop"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			// Like serveBackup, the config handler stays in Accept until cancellation.
			ready := make(chan struct{})
			session := clientrun.Start(ctx, cancel, func(ctx context.Context, _ string) error {
				context.AfterFunc(ctx, func() { ln.Close() })
				close(ready)
				conn, err := ln.Accept()
				if err == nil {
					conn.Close()
				}
				if !errors.Is(err, net.ErrClosed) {
					t.Errorf("Accept: %v", err)
				}
				return nil
			})
			session.Config() <- "test"
			<-ready

			var workers sync.WaitGroup
			workers.Add(1)
			done := make(chan struct{})
			go func() {
				if err := session.Wait(&workers); err != nil {
					t.Error(err)
				}
				close(done)
			}()
			if manual {
				cancel()
			}
			workers.Done()
			select {
			case <-done:
				if ctx.Err() == nil {
					t.Fatal("client still running")
				}
			case <-time.After(time.Second):
				t.Fatal("workers exited but shutdown blocked on configDone")
			}
		})
	}
}

// Exercise the real stdin protocol without contacting a TURN server.
func TestClientStartupShutdown(t *testing.T) {
	if os.Getenv("QWDTT_TEST_CLIENT") == "1" {
		flag.CommandLine = flag.NewFlagSet("client", flag.ExitOnError)
		os.Args = []string{
			"client", "-mode", "socks", "-listen", "127.0.0.1:0",
			"-peer", "127.0.0.1:12345", "-password", "test",
			"-vk-auth", "account", "-vk", "first,second,third",
			"-n", "3", "-account-per-hash", "1", "-diag-auto=false",
		}
		runClient(nil)
		return
	}
	for _, command := range []string{"STOP", "TURN_CREDS|error:test"} {
		t.Run(command, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestClientStartupShutdown$")
			cmd.Env = append(os.Environ(), "QWDTT_TEST_CLIENT=1")
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = cmd.Stdout
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			requests := 0
			scanner := bufio.NewScanner(stdout)
			for scanner.Scan() {
				t.Log(scanner.Text())
				if strings.HasPrefix(scanner.Text(), "VK_AUTH_REQUIRED|") {
					requests++
					if _, err := fmt.Fprintln(stdin, command); err != nil {
						t.Error(err)
					}
				}
			}
			if err := scanner.Err(); err != nil {
				t.Error(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("client did not exit cleanly: %v (context: %v)", err, ctx.Err())
			}
			if requests != 1 {
				t.Fatalf("got %d auth requests, want 1", requests)
			}
		})
	}
}

func TestCancelPendingTunFD(t *testing.T) {
	for _, stage := range []string{"accept", "read"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := t.TempDir() + "/tun.sock"
			done := make(chan error, 1)
			go func() {
				_, err := recvTunFD(ctx, path)
				done <- err
			}()
			deadline := time.Now().Add(time.Second)
			for {
				if _, err := os.Stat(path); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("listener failed: %v", err)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("listener did not start")
				}
				time.Sleep(time.Millisecond)
			}
			if stage == "read" {
				conn, err := net.DialTimeout("unix", path, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, net.ErrClosed) {
					t.Fatalf("recvTunFD: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("cancellation did not unblock recvTunFD")
			}
		})
	}
}
