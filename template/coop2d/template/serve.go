//go:build !js

package main

import (
	"context"
	"fmt"
	"io"
	"os/signal"
	"syscall"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// serve runs the dedicated server on addr until the process is interrupted or terminated, logging every membership change to log.
func serve(addr string, log io.Writer) error {
	ws, err := netplay.ListenWebSocket(addr, 1, netplay.Auth{GracePeriod: Coop.RejoinGrace})
	if err != nil {
		return err
	}
	defer func() { _ = ws.Close() }()
	srv, err := NewSessionServer(ws, Coop, func(m Membership) {
		fmt.Fprintf(log, "room %s: player %d %s\n", m.Code, m.Player, m.Kind)
	})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(log, "coop server listening on ws://%s\n", ws.Addr())
	if err := srv.Run(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
