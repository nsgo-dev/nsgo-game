//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/examples/netarena/arena"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestCheckedInConfigsAndReportsRoundTrip(t *testing.T) {
	for _, rel := range []string{"../../loadtest.yaml", "../../loadtest-udp.yaml"} {
		cfg, err := loadtest.LoadFile(filepath.FromSlash(rel))
		if err != nil {
			t.Fatalf("LoadFile(%s): %v", rel, err)
		}
		if cfg.Clients != 16 || cfg.Script != "arena" {
			t.Fatalf("%s = %+v, want 16 clients and script arena", rel, cfg)
		}
	}

	for _, rel := range []string{
		"../../reports/loadtest-ws-16.report.yaml",
		"../../reports/loadtest-udp-16.report.yaml",
	} {
		rep, err := loadtest.LoadReportFile(filepath.FromSlash(rel))
		if err != nil {
			t.Fatalf("LoadReportFile(%s): %v", rel, err)
		}
		if rep.Clients.Configured != 16 || rep.Clients.Connected != 16 || rep.Clients.Rejected != 0 || rep.Clients.Disconnects != 0 {
			t.Fatalf("%s clients = %+v, want 16/16 connected with 0 rejects/disconnects", rel, rep.Clients)
		}
		if rep.ServerMetrics == nil || len(rep.ServerMetrics.Samples) == 0 || rep.ServerMetrics.ScrapeErrors != 0 {
			t.Fatalf("%s serverMetrics = %+v", rel, rep.ServerMetrics)
		}
		a, err := rep.Marshal()
		if err != nil {
			t.Fatalf("%s Marshal: %v", rel, err)
		}
		back, err := loadtest.ParseReport(a)
		if err != nil {
			t.Fatalf("%s ParseReport: %v", rel, err)
		}
		b, err := back.Marshal()
		if err != nil {
			t.Fatalf("%s second Marshal: %v", rel, err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("%s did not round-trip deterministically", rel)
		}
	}
}

func TestNetArenaLoadtest16ClientsWebSocketAndUDP(t *testing.T) {
	auth := netplay.Auth{
		MaxPeers: 32,
		Verify: func(_ netplay.PeerID, token []byte) error {
			if !strings.HasPrefix(string(token), "netarena-bot-") {
				return errors.New("bad token")
			}
			return nil
		},
	}

	t.Run("websocket", func(t *testing.T) {
		wsSrv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, auth)
		if err != nil {
			t.Fatalf("ListenWebSocket: %v", err)
		}
		defer func() { _ = wsSrv.Close() }()

		runArenaLoadtest(t, wsSrv, "ws", "ws://"+wsSrv.Addr().String()+"/game", "")
	})

	t.Run("udp", func(t *testing.T) {
		udpSrv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, auth)
		if err != nil {
			t.Fatalf("ListenUDPServer: %v", err)
		}
		defer func() { _ = udpSrv.Close() }()

		pub := hex.EncodeToString(udpSrv.PublicKey().Bytes())
		runArenaLoadtest(t, udpSrv, "udp", "udp://"+udpSrv.Addr().String(), pub)
	})
}

func runArenaLoadtest(t *testing.T, tr gameserver.Transport, name, target, udpPubKey string) {
	t.Helper()

	var srv *arena.Server
	health := gameserver.NewHealth(
		func() bool { return true },
		func() gameserver.Metrics {
			if srv == nil {
				return gameserver.Metrics{}
			}
			return srv.Metrics()
		},
	)
	srv = arena.NewServer(tr, arena.ServerConfig{
		RoomCapacity:  4,
		TickRate:      60,
		IdleTimeout:   time.Minute,
		EmptyTimeout:  time.Hour,
		HostStep:      2 * time.Millisecond,
		Health:        health,
		TransportName: name,
	})

	metricsSrv := httptest.NewServer(health)
	defer metricsSrv.Close()

	srvCtx, cancelSrv := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Run(srvCtx) }()
	defer func() {
		cancelSrv()
		if err := <-srvDone; err != nil {
			t.Errorf("Server.Run: %v", err)
		}
	}()

	cfg := loadtest.Config{
		Version:         loadtest.ConfigVersion,
		Target:          target,
		UDPPublicKey:    udpPubKey,
		Clients:         16,
		RampUp:          300 * time.Millisecond,
		Duration:        900 * time.Millisecond,
		StepInterval:    40 * time.Millisecond,
		Script:          "arena",
		MetricsURL:      metricsSrv.URL + "/metrics",
		MetricsInterval: 500 * time.Millisecond,
	}
	rep, err := loadtest.RunWith(context.Background(), cfg, scripts(), loadtest.Options{
		Token: func(i int) []byte {
			return fmt.Appendf(nil, "netarena-bot-%d", i)
		},
	})
	if err != nil {
		t.Fatalf("RunWith(%s): %v", name, err)
	}
	if rep.Clients.Configured != 16 || rep.Clients.Connected != 16 || rep.Clients.Rejected != 0 || rep.Clients.DialErrors != 0 || rep.Clients.Disconnects != 0 {
		t.Fatalf("%s clients = %+v, want 16/16 connected cleanly", name, rep.Clients)
	}
	if rep.Handshake.Count != 16 || rep.RTT.Count != 16 {
		t.Fatalf("%s latencies: handshake=%d rtt=%d, want 16 each", name, rep.Handshake.Count, rep.RTT.Count)
	}
	if len(rep.Channels) == 0 {
		t.Fatalf("%s expected channel packet stats", name)
	}
	if rep.ServerMetrics == nil || rep.ServerMetrics.ScrapeErrors != 0 || len(rep.ServerMetrics.Samples) == 0 {
		t.Fatalf("%s serverMetrics = %+v", name, rep.ServerMetrics)
	}
	last := rep.ServerMetrics.Samples[len(rep.ServerMetrics.Samples)-1]
	if last.Peers != 16 || last.Rooms != 4 || len(last.Matches) != 4 {
		t.Fatalf("%s last server metrics = peers:%d rooms:%d matches:%d, want 16/4/4", name, last.Peers, last.Rooms, len(last.Matches))
	}
}
