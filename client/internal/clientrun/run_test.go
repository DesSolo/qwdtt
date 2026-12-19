package clientrun

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestHandlerFailureStopsWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	want := errors.New("listen failed")
	session := Start(ctx, cancel, func(context.Context, string) error { return want })
	var workers sync.WaitGroup
	workers.Go(func() { session.Config() <- "config"; <-ctx.Done() })
	if err := session.Wait(&workers); !errors.Is(err, want) || ctx.Err() != context.Canceled {
		t.Fatalf("Wait: %v, context: %v", err, ctx.Err())
	}
}
