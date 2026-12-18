//go:build !js

package gameserver_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

var (
	_ gameserver.DrainTransport = (*netplay.WebSocketServer)(nil)
	_ gameserver.DrainTransport = (*netplay.UDPServer)(nil)
)

func TestDrainWithRealWebSocketAndUDPTransports(t *testing.T) {
	wsSrv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("listen ws: %v", err)
	}
	defer func() { _ = wsSrv.Close() }()

	udpSrv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer func() { _ = udpSrv.Close() }()

	wsURL := "ws://" + wsSrv.Addr().String()
	wsCli, err := netplay.DialWebSocket(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer func() { _ = wsCli.Close() }()

	udpCli, err := netplay.DialUDP(udpSrv.Addr().String(), udpSrv.PublicKey(), nil)
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer func() { _ = udpCli.Close() }()

	rooms := gameserver.NewRooms()
	room, err := rooms.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), wsCli.LocalID()); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}

	health := gameserver.NewHealth(nil, nil)

	var jobDone, onStopDone atomic.Bool
	var jobRanBeforeOnStop atomic.Bool
	match := &gameserver.Match{
		Name: "arena",
		Rate: 60,
		Update: func(time.Duration) {
		},
		OnStop: func() {
			jobRanBeforeOnStop.Store(jobDone.Load())
			onStopDone.Store(true)
		},
	}
	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- (&gameserver.Runner{Matches: []*gameserver.Match{match}}).Run(runCtx)
	}()

	// Submit an async job that completes while Runner is stopping, before OnStop.
	jobStarted := make(chan struct{})
	releaseJob := make(chan struct{})
	gameserver.Go(match, func(context.Context) (struct{}, error) {
		close(jobStarted)
		<-releaseJob
		return struct{}{}, nil
	}, func(struct{}, error) {
		jobDone.Store(true)
	})
	<-jobStarted

	var onStopBeforeKick atomic.Bool
	drain := &gameserver.Drain{
		Health:     health,
		Transports: []gameserver.DrainTransport{wsSrv, udpSrv},
		Rooms:      rooms,
		Deadline:   200 * time.Millisecond,
		Notice: func(remaining time.Duration) {
			if got := probeStatus(health, "/readyz"); got != http.StatusServiceUnavailable {
				t.Errorf("/readyz during Notice = %d, want 503", got)
			}
			// New WebSocket and UDP clients must be refused with RejectMaintenance("draining").
			if _, err := netplay.DialWebSocket(wsURL, nil); err == nil {
				t.Errorf("new ws dial succeeded during drain")
			} else {
				var rej *netplay.RejectError
				if !errors.As(err, &rej) || rej.Code != netplay.RejectMaintenance || rej.Reason != "draining" || rej.RetryAfter <= 0 {
					t.Errorf("ws reject = %v, want RejectMaintenance(draining, RetryAfter>0)", err)
				}
			}
			if _, err := netplay.DialUDP(udpSrv.Addr().String(), udpSrv.PublicKey(), nil); err == nil {
				t.Errorf("new udp dial succeeded during drain")
			} else {
				var rej *netplay.RejectError
				if !errors.As(err, &rej) || rej.Code != netplay.RejectMaintenance || rej.Reason != "draining" || rej.RetryAfter <= 0 {
					t.Errorf("udp reject = %v, want RejectMaintenance(draining, RetryAfter>0)", err)
				}
			}
		},
		OnStep: func(step gameserver.DrainStep, _ time.Duration, _ error) {
			if step == gameserver.DrainStepCancelRunner {
				onStopBeforeKick.Store(onStopDone.Load())
			}
		},
	}

	err = drain.Run(context.Background(), func() {
		cancelRun()
		close(releaseJob)
		if rerr := <-runDone; rerr != nil {
			t.Errorf("Runner.Run = %v", rerr)
		}
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain.Run = %v, want context.DeadlineExceeded", err)
	}
	if !jobRanBeforeOnStop.Load() || !onStopBeforeKick.Load() {
		t.Fatalf("ordering broken: jobBeforeOnStop=%v onStopBeforeKick=%v", jobRanBeforeOnStop.Load(), onStopBeforeKick.Load())
	}

	// Both connected clients must observe KickError with reason "shutdown".
	waitForKick := func(name string, state func() netplay.ConnState, errFn func() error) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for state() != netplay.ConnDisconnected && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		var kick *netplay.KickError
		if err := errFn(); !errors.As(err, &kick) || kick.Reason != "shutdown" || !errors.Is(err, netplay.ErrKicked) {
			t.Fatalf("%s client Err = %v (state=%s), want KickError(shutdown)", name, err, state())
		}
	}
	waitForKick("ws", wsCli.State, wsCli.Err)
	waitForKick("udp", udpCli.State, udpCli.Err)
}
