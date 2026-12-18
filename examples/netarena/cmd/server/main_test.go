//go:build !js

package main

import (
	"context"
	"io"
	"log"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/examples/netarena/arena"
)

func TestDedicatedServerRunsWebSocketAndUDPAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, "127.0.0.1:0", "127.0.0.1:0", arena.ServerConfig{
			RoomCapacity: 4,
			TickRate:     60,
			IdleTimeout:  time.Minute,
		}, log.New(io.Discard, "", 0))
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop after context cancellation")
	}
}
