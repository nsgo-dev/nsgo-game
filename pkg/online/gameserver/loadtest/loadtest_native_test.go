//go:build !js

package loadtest_test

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

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRunEndToEndWebSocketWithAuthKickAndMetrics(t *testing.T) {
	wsSrv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{
		MaxPeers: 16,
		Verify: func(_ netplay.PeerID, token []byte) error {
			if !strings.HasPrefix(string(token), "valid-") {
				return errors.New("denied")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = wsSrv.Close() }()

	health := gameserver.NewHealth(func() bool { return true }, func() gameserver.Metrics {
		return gameserver.Metrics{
			Peers: len(wsSrv.Peers()),
			Rooms: 1,
		}
	})
	health.ObserveMatchTick("echo", 500*time.Microsecond)
	health.AddCollector(gameserver.InboxCollector("ws", wsSrv))
	metricsSrv := httptest.NewServer(health)
	defer metricsSrv.Close()

	// Echo server loop that also kicks one peer after receiving 2 packets.
	srvCtx, cancelSrv := context.WithCancel(context.Background())
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		seen := make(map[netplay.PeerID]int)
		kickedOnce := false
		for {
			select {
			case <-srvCtx.Done():
				return
			case <-ticker.C:
				for {
					if _, ok := wsSrv.NextEvent(); !ok {
						break
					}
				}
				for pkt, ok := wsSrv.Recv(); ok; pkt, ok = wsSrv.Recv() {
					seen[pkt.From]++
					if !kickedOnce && seen[pkt.From] == 2 {
						kickedOnce = true
						wsSrv.Kick(pkt.From, "test kick")
						continue
					}
					_ = wsSrv.Send(pkt.From, pkt.Channel, pkt.Payload)
				}
			}
		}
	}()
	defer func() {
		cancelSrv()
		<-srvDone
	}()

	cfg := loadtest.Config{
		Version:         loadtest.ConfigVersion,
		Target:          "ws://" + wsSrv.Addr().String() + "/game",
		Clients:         6,
		RampUp:          40 * time.Millisecond,
		Duration:        160 * time.Millisecond,
		StepInterval:    20 * time.Millisecond,
		Script:          "pingpong",
		MetricsURL:      metricsSrv.URL + "/metrics",
		MetricsInterval: 80 * time.Millisecond,
	}
	scripts := map[string]func(int) loadtest.Client{
		"pingpong": func(_ int) loadtest.Client {
			return loadtest.ClientFunc(func(_ context.Context, tx netplay.Transport, _ time.Time) error {
				for _, ok := tx.Recv(); ok; _, ok = tx.Recv() {
				}
				return tx.Send(0, netplay.ChannelReliableOrdered, []byte("ping"))
			})
		},
	}

	rep, err := loadtest.RunWith(context.Background(), cfg, scripts, loadtest.Options{
		Token: func(i int) []byte {
			if i == 0 {
				return []byte("invalid-token")
			}
			return fmt.Appendf(nil, "valid-%d", i)
		},
	})
	if err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if rep.Clients.Configured != 6 || rep.Clients.Connected != 5 || rep.Clients.Rejected != 1 || rep.Clients.DialErrors != 0 {
		t.Fatalf("clients = %+v, want 5 connected / 1 rejected / 0 dialErrors", rep.Clients)
	}
	if rep.Clients.Disconnects != 1 {
		t.Fatalf("disconnects = %d, want 1 from server kick", rep.Clients.Disconnects)
	}
	if len(rep.Rejects) != 1 || rep.Rejects[0].Reason != "invalid token: denied" || rep.Rejects[0].Count != 1 {
		t.Fatalf("rejects = %+v", rep.Rejects)
	}
	if rep.Handshake.Count != 5 {
		t.Fatalf("handshake count = %d, want 5", rep.Handshake.Count)
	}
	if rep.RTT.Count == 0 {
		t.Fatal("expected automatic send->recv RTT samples > 0")
	}
	if rep.ServerMetrics == nil || rep.ServerMetrics.ScrapeErrors != 0 || len(rep.ServerMetrics.Samples) == 0 {
		t.Fatalf("serverMetrics = %+v", rep.ServerMetrics)
	}
	last := rep.ServerMetrics.Samples[len(rep.ServerMetrics.Samples)-1]
	if last.Peers != 4 || last.Rooms != 1 || len(last.Matches) != 1 || last.Matches[0].Match != "echo" {
		t.Fatalf("last server metrics sample = %+v", last)
	}
}

func TestRunEndToEndUDPAndCLI(t *testing.T) {
	udpSrv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{MaxPeers: 16})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	defer func() { _ = udpSrv.Close() }()

	srvCtx, cancelSrv := context.WithCancel(context.Background())
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-srvCtx.Done():
				return
			case <-ticker.C:
				for {
					if _, ok := udpSrv.NextEvent(); !ok {
						break
					}
				}
				for pkt, ok := udpSrv.Recv(); ok; pkt, ok = udpSrv.Recv() {
					_ = udpSrv.Send(pkt.From, pkt.Channel, pkt.Payload)
				}
			}
		}
	}()
	defer func() {
		cancelSrv()
		<-srvDone
	}()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "loadtest.yaml")
	outPath := filepath.Join(dir, "out.report.yaml")
	cfg := loadtest.Config{
		Version:      loadtest.ConfigVersion,
		Target:       "udp://" + udpSrv.Addr().String(),
		UDPPublicKey: hex.EncodeToString(udpSrv.PublicKey().Bytes()),
		Clients:      4,
		RampUp:       100 * time.Millisecond,
		Duration:     800 * time.Millisecond,
		StepInterval: 25 * time.Millisecond,
		Script:       "echo",
	}
	if err := loadtest.SaveFile(cfgPath, cfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}

	scripts := map[string]func(int) loadtest.Client{
		"echo": func(_ int) loadtest.Client {
			return loadtest.ClientFunc(func(_ context.Context, tx netplay.Transport, _ time.Time) error {
				for _, ok := tx.Recv(); ok; _, ok = tx.Recv() {
				}
				return tx.Send(0, netplay.ChannelUnreliable, []byte("udp-ping"))
			})
		},
	}

	var stdout, stderr bytes.Buffer
	if err := loadtest.RunCLI(context.Background(), []string{"-config", cfgPath, "-out", outPath}, scripts, loadtest.Options{}, &stdout, &stderr); err != nil {
		t.Fatalf("RunCLI: %v\nstderr: %s", err, stderr.String())
	}
	rep, err := loadtest.LoadReportFile(outPath)
	if err != nil {
		t.Fatalf("LoadReportFile: %v", err)
	}
	if rep.Clients.Connected != 4 || rep.Clients.Rejected != 0 || rep.Clients.DialErrors != 0 || rep.Clients.Disconnects != 0 {
		t.Fatalf("clients = %+v", rep.Clients)
	}
	if len(rep.Channels) == 0 || rep.Channels[0].Sent == 0 || rep.Channels[0].Received == 0 {
		t.Fatalf("channels = %+v", rep.Channels)
	}
}
