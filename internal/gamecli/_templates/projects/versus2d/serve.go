//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/signal"
	"syscall"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// ListenRelay listens for players on addr and returns the WebSocket server with the relay that forwards their packets, which Serve runs. The relay's Join turns the room code a player connects with into the relay session they share with the other player, and refuses a third.
func ListenRelay(addr string) (*netplay.WebSocketServer, *netplay.Relay, error) {
	relay, err := netplay.NewRelay(netplay.RelayConfig{Join: joinRoom, MaxSessionPeers: 2})
	if err != nil {
		return nil, nil, err
	}
	ws, err := netplay.ListenWebSocket(addr, 1, relay.Auth(netplay.Auth{}))
	if err != nil {
		return nil, nil, err
	}
	return ws, relay, nil
}

// joinRoom admits a player to the room whose code is their token.
func joinRoom(_ netplay.PeerID, token []byte) (string, error) {
	code := string(token)
	if code == "" || NormalizeCode(code) != code {
		return "", errors.New("not a room code")
	}
	return code, nil
}

// serve runs the relay on addr until the process is interrupted or terminated.
func serve(addr string, log io.Writer) error {
	ws, relay, err := ListenRelay(addr)
	if err != nil {
		return err
	}
	defer func() { _ = ws.Close() }()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(log, "versus relay listening on ws://%s\n", ws.Addr())
	if err := relay.Serve(ctx, ws); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
