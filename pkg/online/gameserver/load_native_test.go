//go:build !js

package gameserver_test

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRefuseWhenBusyWebSocketAndUDPAllowResume(t *testing.T) {
	t.Run("websocket", func(t *testing.T) {
		var busy atomic.Bool
		auth := netplay.Auth{
			GracePeriod: 5 * time.Second,
			Verify:      gameserver.RefuseWhenBusy(busy.Load, nil),
		}
		srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, auth)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		url := "ws://" + srv.Addr().String()

		// Client 1 connects while server is healthy.
		c1, err := netplay.DialWebSocket(url, nil)
		if err != nil {
			t.Fatalf("initial dial: %v", err)
		}
		defer func() { _ = c1.Close() }()
		origID := c1.LocalID()

		// Flip server busy: new handshakes are refused with RejectServerFull ("busy").
		busy.Store(true)
		if _, err := netplay.DialWebSocket(url, nil); err == nil {
			t.Fatal("new WebSocket client admitted while busy")
		} else {
			var rej *netplay.RejectError
			if !errors.Is(err, netplay.ErrRejected) || !errors.As(err, &rej) || rej.Code != netplay.RejectServerFull || rej.Reason != "busy" {
				t.Fatalf("busy WebSocket dial err = %v, want RejectError(RejectServerFull, busy)", err)
			}
		}

		// Client 1 still resumes within its grace period while busy.
		if err := c1.Reconnect(); err != nil {
			t.Fatalf("WebSocket resume while busy = %v, want nil", err)
		}
		if c1.LocalID() != origID {
			t.Fatalf("resumed peer ID = %d, want %d", c1.LocalID(), origID)
		}

		// Once busy clears, new handshakes succeed again.
		busy.Store(false)
		c2, err := netplay.DialWebSocket(url, nil)
		if err != nil {
			t.Fatalf("WebSocket dial after recovery = %v", err)
		}
		_ = c2.Close()
	})

	t.Run("udp", func(t *testing.T) {
		var busy atomic.Bool
		auth := netplay.Auth{
			GracePeriod: 5 * time.Second,
			Verify:      gameserver.RefuseWhenBusy(busy.Load, nil),
		}
		srv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, auth)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		addr := srv.Addr().String()
		pub := srv.PublicKey()

		// Client 1 connects while server is healthy.
		c1, err := netplay.DialUDP(addr, pub, nil)
		if err != nil {
			t.Fatalf("initial UDP dial: %v", err)
		}
		defer func() { _ = c1.Close() }()
		origID := c1.LocalID()

		// Flip server busy: new handshakes are refused with RejectServerFull ("busy").
		busy.Store(true)
		if _, err := netplay.DialUDP(addr, pub, nil); err == nil {
			t.Fatal("new UDP client admitted while busy")
		} else {
			var rej *netplay.RejectError
			if !errors.Is(err, netplay.ErrRejected) || !errors.As(err, &rej) || rej.Code != netplay.RejectServerFull || rej.Reason != "busy" {
				t.Fatalf("busy UDP dial err = %v, want RejectError(RejectServerFull, busy)", err)
			}
		}

		// Client 1 still resumes within its grace period while busy.
		if err := c1.Reconnect(); err != nil {
			t.Fatalf("UDP resume while busy = %v, want nil", err)
		}
		if c1.LocalID() != origID {
			t.Fatalf("resumed UDP peer ID = %d, want %d", c1.LocalID(), origID)
		}

		// Once busy clears, new handshakes succeed again.
		busy.Store(false)
		c2, err := netplay.DialUDP(addr, pub, nil)
		if err != nil {
			t.Fatalf("UDP dial after recovery = %v", err)
		}
		_ = c2.Close()
	})
}
