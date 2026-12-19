// Package clientrun coordinates transport workers and the local service
// that consumes their first configuration.
package clientrun

import (
	"context"
	"sync"
)

type Handler func(context.Context, string) error

type Session struct {
	config chan string
	done   chan error
	cancel context.CancelFunc
}

func Start(ctx context.Context, cancel context.CancelFunc, handle Handler) *Session {
	s := &Session{config: make(chan string, 1), done: make(chan error, 1), cancel: cancel}
	go func() {
		defer close(s.done)
		select {
		case conf := <-s.config:
			if conf != "" && ctx.Err() == nil {
				if err := handle(ctx, conf); err != nil {
					s.done <- err
					cancel()
				}
			}
		case <-ctx.Done():
		}
	}()
	return s
}

func (s *Session) Config() chan<- string { return s.config }

func (s *Session) Wait(workers *sync.WaitGroup) error {
	workers.Wait()
	// Listeners need cancellation before they can return from Accept.
	s.cancel()
	close(s.config)
	return <-s.done
}
