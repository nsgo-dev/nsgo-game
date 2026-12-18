//go:build unix

package gameserver_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	envHelperMode       = "NSGO_HANDOFF_TEST_MODE"
	envHelperReadyDelay = "NSGO_HANDOFF_TEST_READY_DELAY_MS"
	envHelperClaimName  = "NSGO_HANDOFF_TEST_CLAIM_NAME"
)

// TestHandoffHelperProcess is executed as a child subprocess by the handoff
// integration tests when NSGO_HANDOFF_TEST_MODE is set.
func TestHandoffHelperProcess(t *testing.T) {
	mode := os.Getenv(envHelperMode)
	if mode == "" {
		return
	}
	switch mode {
	case "fail-exit":
		os.Exit(1)
	case "hang":
		// Keep a timer live so the helper remains blocked until Upgrade
		// reaches its context deadline. An empty select triggers Go's
		// all-goroutines-asleep deadlock detector and exits early.
		time.Sleep(10 * time.Second)
	case "close-ready-no-msg":
		if raw := os.Getenv("NSGO_HANDOFF_READY_FD"); raw != "" {
			if fd, err := strconv.Atoi(raw); err == nil {
				_ = syscall.Close(fd)
			}
		}
		time.Sleep(10 * time.Second)
		os.Exit(0)
	case "systemd":
		name := os.Getenv(envHelperClaimName)
		ln, ok := gameserver.Inherited(name)
		if !ok {
			fmt.Fprintf(os.Stderr, "Inherited(%q) returned false\n", name)
			os.Exit(2)
		}
		// Second claim for the same name must return false.
		if dup, ok := gameserver.Inherited(name); ok {
			_ = dup.Close()
			fmt.Fprintf(os.Stderr, "second Inherited(%q) succeeded\n", name)
			os.Exit(3)
		}
		srv, err := netplay.ServeWebSocket(ln, 1, netplay.Auth{})
		if err != nil {
			_ = ln.Close()
			fmt.Fprintf(os.Stderr, "ServeWebSocket: %v\n", err)
			os.Exit(4)
		}
		// Accept one client, echo one packet prefixed with "systemd:", then exit cleanly.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if pkt, ok := srv.Recv(); ok {
				_ = srv.Send(pkt.From, netplay.ChannelReliableOrdered, append([]byte("systemd:"), pkt.Payload...))
				time.Sleep(50 * time.Millisecond)
				_ = srv.Close()
				os.Exit(0)
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = srv.Close()
		fmt.Fprintln(os.Stderr, "timed out waiting for client packet")
		os.Exit(5)
	case "serve":
		ln, ok := gameserver.Inherited("ws")
		if !ok {
			fmt.Fprintln(os.Stderr, "Inherited(ws) returned false")
			os.Exit(2)
		}
		srv, err := netplay.ServeWebSocket(ln, 1, netplay.Auth{})
		if err != nil {
			_ = ln.Close()
			fmt.Fprintf(os.Stderr, "ServeWebSocket: %v\n", err)
			os.Exit(3)
		}

		var ready atomic.Bool
		delayMS, _ := strconv.Atoi(os.Getenv(envHelperReadyDelay))
		if delayMS > 0 {
			time.AfterFunc(time.Duration(delayMS)*time.Millisecond, func() {
				ready.Store(true)
			})
		} else {
			ready.Store(true)
		}

		h := &gameserver.Handoff{
			Listeners: map[string]net.Listener{"ws": ln},
			Ready:     ready.Load,
		}
		if err := h.SignalReady(context.Background()); err != nil {
			_ = srv.Close()
			fmt.Fprintf(os.Stderr, "SignalReady: %v\n", err)
			os.Exit(4)
		}
		// Calling SignalReady again is a safe no-op.
		if err := h.SignalReady(context.Background()); err != nil {
			_ = srv.Close()
			fmt.Fprintf(os.Stderr, "second SignalReady: %v\n", err)
			os.Exit(5)
		}

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		defer signal.Stop(sigCh)

		stop := time.NewTimer(15 * time.Second)
		defer stop.Stop()
		for {
			select {
			case <-sigCh:
				_ = srv.Close()
				os.Exit(0)
			case <-stop.C:
				_ = srv.Close()
				os.Exit(0)
			default:
			}
			for _, ok := srv.NextEvent(); ok; _, ok = srv.NextEvent() {
			}
			if pkt, ok := srv.Recv(); ok {
				if bytes.Equal(pkt.Payload, []byte("shutdown")) {
					_ = srv.Send(pkt.From, netplay.ChannelReliableOrdered, []byte("child:bye"))
					time.Sleep(30 * time.Millisecond)
					_ = srv.Close()
					os.Exit(0)
				}
				_ = srv.Send(pkt.From, netplay.ChannelReliableOrdered, append([]byte("child:"), pkt.Payload...))
				continue
			}
			time.Sleep(2 * time.Millisecond)
		}
	case "unix-echo":
		ln, ok := gameserver.Inherited("sock")
		if !ok {
			fmt.Fprintln(os.Stderr, "Inherited(sock) returned false")
			os.Exit(2)
		}
		h := &gameserver.Handoff{Listeners: map[string]net.Listener{"sock": ln}}
		if err := h.SignalReady(context.Background()); err != nil {
			_ = ln.Close()
			fmt.Fprintf(os.Stderr, "SignalReady: %v\n", err)
			os.Exit(3)
		}
		if ul, ok := ln.(*net.UnixListener); ok {
			_ = ul.SetDeadline(time.Now().Add(5 * time.Second))
		}
		conn, err := ln.Accept()
		if err != nil {
			_ = ln.Close()
			fmt.Fprintf(os.Stderr, "Accept: %v\n", err)
			os.Exit(4)
		}
		_, _ = conn.Write([]byte("unix-child-ok"))
		_ = conn.Close()
		_ = ln.Close()
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode %q\n", mode)
		os.Exit(9)
	}
}

func helperHandoff(t *testing.T, listeners map[string]net.Listener, mode string, extraEnv ...string) *gameserver.Handoff {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	env := append(os.Environ(), envHelperMode+"="+mode)
	env = append(env, extraEnv...)
	return &gameserver.Handoff{
		Listeners:  listeners,
		Executable: exe,
		Args:       []string{"-test.run=^TestHandoffHelperProcess$"},
		Env:        env,
	}
}

func dialAndRoundTrip(wsURL string, msg []byte, timeout time.Duration) ([]byte, error) {
	cli, err := netplay.DialWebSocket(wsURL, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cli.Close() }()
	if err := cli.Send(1, netplay.ChannelReliableOrdered, msg); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pkt, ok := cli.Recv(); ok {
			return pkt.Payload, nil
		}
		if cli.State() == netplay.ConnDisconnected {
			return nil, fmt.Errorf("disconnected: %w", cli.Err())
		}
		time.Sleep(2 * time.Millisecond)
	}
	return nil, errors.New("timed out waiting for reply")
}

func waitClientReply(t *testing.T, cli *netplay.WebSocketTransport, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pkt, ok := cli.Recv(); ok {
			return pkt.Payload
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for reply on existing client (state=%s err=%v)", cli.State(), cli.Err())
	return nil
}

func TestHandoffUpgradeContinuousWebSocketAndOldRoomFinishes(t *testing.T) {
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wsSrv, err := netplay.ServeWebSocket(rawLn, 1, netplay.Auth{})
	if err != nil {
		_ = rawLn.Close()
		t.Fatal(err)
	}
	defer func() { _ = wsSrv.Close() }()

	wsURL := "ws://" + wsSrv.Addr().String()
	rooms := gameserver.NewRooms()
	peerRooms := make(map[netplay.PeerID]*gameserver.Room)

	match := &gameserver.Match{
		Name: "handoff",
		Rate: 100,
		Update: func(time.Duration) {
			for ev, ok := wsSrv.NextEvent(); ok; ev, ok = wsSrv.NextEvent() {
				switch ev.Kind {
				case netplay.PeerJoined:
					r, err := rooms.Create(4, false)
					if err == nil {
						if _, err := rooms.Join(r.ID(), ev.Peer); err == nil {
							_ = r.Start()
							peerRooms[ev.Peer] = r
						}
					}
				case netplay.PeerLeft:
					if r := peerRooms[ev.Peer]; r != nil {
						rooms.Leave(r.ID(), ev.Peer)
						delete(peerRooms, ev.Peer)
					}
				}
			}
			for pkt, ok := wsSrv.Recv(); ok; pkt, ok = wsSrv.Recv() {
				if bytes.Equal(pkt.Payload, []byte("finish")) {
					if r := peerRooms[pkt.From]; r != nil {
						r.End()
					}
					_ = wsSrv.Send(pkt.From, netplay.ChannelReliableOrdered, []byte("parent:finished"))
					continue
				}
				_ = wsSrv.Send(pkt.From, netplay.ChannelReliableOrdered, append([]byte("parent:"), pkt.Payload...))
			}
			rooms.Tick()
		},
	}
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	runDone := make(chan error, 1)
	go func() {
		runDone <- (&gameserver.Runner{Matches: []*gameserver.Match{match}}).Run(runCtx)
	}()

	// Connect a client to the old process and verify it is playing in an active room.
	oldCli, err := netplay.DialWebSocket(wsURL, nil)
	if err != nil {
		t.Fatalf("dial old client: %v", err)
	}
	defer func() { _ = oldCli.Close() }()
	if err := oldCli.Send(1, netplay.ChannelReliableOrdered, []byte("before")); err != nil {
		t.Fatalf("oldCli.Send(before): %v", err)
	}
	if got := waitClientReply(t, oldCli, 2*time.Second); string(got) != "parent:before" {
		t.Fatalf("old client reply before upgrade = %q, want parent:before", got)
	}

	// Continuously connect fresh clients throughout the entire upgrade and drain.
	stopDialing := make(chan struct{})
	var dialWG sync.WaitGroup
	var totalDials, childDials atomic.Int64
	var dialErrMu sync.Mutex
	var dialErrs []error

	dialWG.Add(1)
	go func() {
		defer dialWG.Done()
		for {
			select {
			case <-stopDialing:
				return
			default:
			}
			reply, err := dialAndRoundTrip(wsURL, []byte("probe"), 2*time.Second)
			// A connection the parent accepted just before StopAccepting can reach its netplay handshake after Drain has set the transport draining, and the parent then refuses it with RejectMaintenance, as SetDraining documents. A client honors that by dialing again, which can only reach the child once the parent's listener is closed, so the retry must succeed on the child for the upgrade to count as seamless.
			var reject *netplay.RejectError
			if errors.As(err, &reject) && reject.Code == netplay.RejectMaintenance {
				reply, err = dialAndRoundTrip(wsURL, []byte("probe"), 2*time.Second)
				if err == nil && !bytes.HasPrefix(reply, []byte("child:")) {
					err = fmt.Errorf("retry after a draining refusal reached the parent: %q", reply)
				}
			}
			totalDials.Add(1)
			if err != nil {
				dialErrMu.Lock()
				dialErrs = append(dialErrs, err)
				dialErrMu.Unlock()
			} else if bytes.HasPrefix(reply, []byte("child:")) {
				childDials.Add(1)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	// Let a few dials land on the parent before triggering the upgrade.
	time.Sleep(30 * time.Millisecond)

	// Upgrade to child (with a 40ms Ready delay to verify Handoff.Ready polling).
	h := helperHandoff(t, map[string]net.Listener{"ws": rawLn}, "serve", envHelperReadyDelay+"=40")
	upCtx, cancelUp := context.WithTimeout(context.Background(), 5*time.Second)
	err = h.Upgrade(upCtx)
	cancelUp()
	if err != nil {
		close(stopDialing)
		dialWG.Wait()
		t.Fatalf("Upgrade failed: %v", err)
	}

	// Ensure the child process is always cleaned up at the end of the test.
	defer func() {
		_, _ = dialAndRoundTrip(wsURL, []byte("shutdown"), 2*time.Second)
	}()

	// Stop accepting in parent and start draining active rooms.
	if err := wsSrv.StopAccepting(); err != nil {
		t.Fatalf("StopAccepting: %v", err)
	}
	drainDone := make(chan error, 1)
	go func() {
		drain := &gameserver.Drain{
			Transports: []gameserver.DrainTransport{wsSrv},
			Rooms:      rooms,
			Deadline:   5 * time.Second,
		}
		drainDone <- drain.Run(context.Background(), func() {
			cancelRun()
			<-runDone
		})
	}()

	// Verify new clients now reach the child process.
	reply, err := dialAndRoundTrip(wsURL, []byte("new-player"), 2*time.Second)
	if err != nil {
		t.Fatalf("new client after upgrade failed: %v", err)
	}
	if string(reply) != "child:new-player" {
		t.Fatalf("new client reply = %q, want child:new-player", reply)
	}

	// Verify the client connected to the old process is still playing in its room!
	if err := oldCli.Send(1, netplay.ChannelReliableOrdered, []byte("still-playing")); err != nil {
		t.Fatalf("oldCli.Send(still-playing): %v", err)
	}
	if got := waitClientReply(t, oldCli, 2*time.Second); string(got) != "parent:still-playing" {
		t.Fatalf("old client reply during drain = %q, want parent:still-playing", got)
	}

	// Confirm the old process is still draining while the room is active.
	select {
	case err := <-drainDone:
		t.Fatalf("old process finished draining while room was still active: %v", err)
	case <-time.After(30 * time.Millisecond):
	}

	// End the old client's room; the old process must finish draining promptly without deadline error.
	if err := oldCli.Send(1, netplay.ChannelReliableOrdered, []byte("finish")); err != nil {
		t.Fatalf("oldCli.Send(finish): %v", err)
	}
	if got := waitClientReply(t, oldCli, 2*time.Second); string(got) != "parent:finished" {
		t.Fatalf("old client reply on finish = %q, want parent:finished", got)
	}
	select {
	case err := <-drainDone:
		if err != nil {
			t.Fatalf("old process drain returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("old process did not finish draining after room ended")
	}

	// Stop continuous dialer and assert zero refusals across the entire upgrade and drain!
	close(stopDialing)
	dialWG.Wait()

	dialErrMu.Lock()
	errsCopy := append([]error(nil), dialErrs...)
	dialErrMu.Unlock()
	if len(errsCopy) > 0 {
		t.Fatalf("continuous WebSocket dialer observed %d errors during upgrade (first: %v)", len(errsCopy), errsCopy[0])
	}
	if totalDials.Load() == 0 || childDials.Load() == 0 {
		t.Fatalf("continuous dialer counts too low: total=%d child=%d", totalDials.Load(), childDials.Load())
	}

	// Child must still serve cleanly even after the old process closed its WebSocketServer.
	reply, err = dialAndRoundTrip(wsURL, []byte("after-old-exit"), 2*time.Second)
	if err != nil {
		t.Fatalf("dial after old exit failed: %v", err)
	}
	if string(reply) != "child:after-old-exit" {
		t.Fatalf("reply after old exit = %q, want child:after-old-exit", reply)
	}
}

func TestHandoffUpgradeFailedChildLeavesParentServing(t *testing.T) {
	cases := []struct {
		name        string
		mode        string
		timeout     time.Duration
		wantErrIs   error
		wantErrText string
	}{
		{
			name:        "exits non-zero before ready",
			mode:        "fail-exit",
			timeout:     5 * time.Second,
			wantErrText: "exited before ready",
		},
		{
			name:      "hangs past timeout",
			mode:      "hang",
			timeout:   200 * time.Millisecond,
			wantErrIs: context.DeadlineExceeded,
		},
		{
			// The context outlives Upgrade's 2s grace for a child that closed the pipe, so the grace decides the outcome rather than whether a race-built child starts within a short deadline.
			name:        "closes ready pipe without token",
			mode:        "close-ready-no-msg",
			timeout:     30 * time.Second,
			wantErrText: "closed ready pipe without signaling ready",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawLn, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			wsSrv, err := netplay.ServeWebSocket(rawLn, 1, netplay.Auth{})
			if err != nil {
				_ = rawLn.Close()
				t.Fatal(err)
			}
			defer func() { _ = wsSrv.Close() }()

			stopEcho := make(chan struct{})
			defer close(stopEcho)
			go func() {
				for {
					select {
					case <-stopEcho:
						return
					default:
					}
					if pkt, ok := wsSrv.Recv(); ok {
						_ = wsSrv.Send(pkt.From, netplay.ChannelReliableOrdered, append([]byte("parent:"), pkt.Payload...))
						continue
					}
					time.Sleep(2 * time.Millisecond)
				}
			}()

			wsURL := "ws://" + wsSrv.Addr().String()
			existing, err := netplay.DialWebSocket(wsURL, nil)
			if err != nil {
				t.Fatalf("dial existing: %v", err)
			}
			defer func() { _ = existing.Close() }()

			h := helperHandoff(t, map[string]net.Listener{"ws": rawLn}, tc.mode)
			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			err = h.Upgrade(ctx)
			cancel()
			if err == nil {
				t.Fatalf("Upgrade succeeded for mode %q, want error", tc.mode)
			}
			if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
				t.Fatalf("Upgrade err = %v, want %v", err, tc.wantErrIs)
			}
			if tc.wantErrText != "" && !strings.Contains(err.Error(), tc.wantErrText) {
				t.Fatalf("Upgrade err = %q, want substring %q", err.Error(), tc.wantErrText)
			}

			// Existing client still works on parent.
			if err := existing.Send(1, netplay.ChannelReliableOrdered, []byte("alive")); err != nil {
				t.Fatalf("existing.Send: %v", err)
			}
			if got := waitClientReply(t, existing, 2*time.Second); string(got) != "parent:alive" {
				t.Fatalf("existing reply = %q, want parent:alive", got)
			}

			// Parent still accepts new clients.
			got, err := dialAndRoundTrip(wsURL, []byte("fresh"), 2*time.Second)
			if err != nil {
				t.Fatalf("new client after failed upgrade: %v", err)
			}
			if string(got) != "parent:fresh" {
				t.Fatalf("new client reply = %q, want parent:fresh", got)
			}
		})
	}
}

func TestHandoffSystemdSocketActivationSubprocess(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		fdNames   string
		claimName string
	}{
		{name: "named socket", fdNames: "ws", claimName: "ws"},
		{name: "single unnamed socket", fdNames: "", claimName: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawLn, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := rawLn.Addr().String()
			lnFile, err := rawLn.(*net.TCPListener).File()
			if err != nil {
				_ = rawLn.Close()
				t.Fatal(err)
			}
			// Close parent's listener so only the systemd-activated child accepts on addr.
			_ = rawLn.Close()

			// Use sh exec so LISTEN_PID equals the exact PID of the Go test binary, matching systemd.
			cmd := exec.Command("sh", "-c", `LISTEN_PID=$$ exec "$0" "$@"`, exe, "-test.run=^TestHandoffHelperProcess$")
			cmd.ExtraFiles = []*os.File{lnFile}
			env := append(os.Environ(),
				envHelperMode+"=systemd",
				envHelperClaimName+"="+tc.claimName,
				"LISTEN_FDS=1",
			)
			if tc.fdNames != "" {
				env = append(env, "LISTEN_FDNAMES="+tc.fdNames)
			}
			cmd.Env = env
			var stderr bytes.Buffer
			cmd.Stderr = &stderr

			if err := cmd.Start(); err != nil {
				_ = lnFile.Close()
				t.Fatalf("start systemd child: %v", err)
			}
			_ = lnFile.Close()

			waitCh := make(chan error, 1)
			go func() { waitCh <- cmd.Wait() }()

			// Dial the inherited socket; the child echoes "systemd:hello" and exits 0.
			var reply []byte
			var dialErr error
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				reply, dialErr = dialAndRoundTrip("ws://"+addr, []byte("hello"), 2*time.Second)
				if dialErr == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if dialErr != nil {
				_ = cmd.Process.Kill()
				<-waitCh
				t.Fatalf("dial systemd child failed: %v (stderr: %s)", dialErr, stderr.String())
			}
			if string(reply) != "systemd:hello" {
				t.Fatalf("systemd child reply = %q, want systemd:hello", reply)
			}
			select {
			case err := <-waitCh:
				if err != nil {
					t.Fatalf("systemd child exited with error: %v (stderr: %s)", err, stderr.String())
				}
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-waitCh
				t.Fatal("systemd child did not exit")
			}
		})
	}
}

type fakeListener struct{}

func (fakeListener) Accept() (net.Conn, error) { return nil, errors.New("fake") }
func (fakeListener) Close() error              { return nil }
func (fakeListener) Addr() net.Addr            { return &net.TCPAddr{} }

func TestHandoffValidationAndConcurrencyErrors(t *testing.T) {
	if err := (&gameserver.Handoff{}).Upgrade(context.Background()); err == nil {
		t.Fatal("empty Handoff.Upgrade succeeded")
	}
	if err := (&gameserver.Handoff{Listeners: map[string]net.Listener{"ws": nil}}).Upgrade(context.Background()); err == nil {
		t.Fatal("nil listener accepted")
	}
	if err := (&gameserver.Handoff{Listeners: map[string]net.Listener{"ws": fakeListener{}}}).Upgrade(context.Background()); err == nil {
		t.Fatal("listener without File() accepted")
	}
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawLn.Close() }()
	for _, badName := range []string{"", "a,b", "a:b", "a=b"} {
		if err := (&gameserver.Handoff{Listeners: map[string]net.Listener{badName: rawLn}}).Upgrade(context.Background()); err == nil {
			t.Fatalf("invalid listener name %q accepted", badName)
		}
	}

	// Concurrent Upgrade on the same Handoff returns ErrUpgradeInProgress.
	// The first Upgrade runs until it is canceled, and the second starts only once the first holds the upgrade, so it can never start a child of its own.
	h := helperHandoff(t, map[string]net.Listener{"ws": rawLn}, "hang")
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	done1 := make(chan error, 1)
	go func() { done1 <- h.Upgrade(ctx1) }()
	waitUntil(t, func() bool { return gameserver.HandoffUpgrading(h) }, "first Upgrade never started")
	if err := h.Upgrade(context.Background()); !errors.Is(err, gameserver.ErrUpgradeInProgress) {
		cancel1()
		<-done1
		t.Fatalf("concurrent Upgrade err = %v, want ErrUpgradeInProgress", err)
	}
	cancel1()
	if err := <-done1; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Upgrade err = %v, want context.Canceled", err)
	}

	// Retrying Upgrade on the same Handoff after a failed attempt must succeed cleanly.
	h.Env = append(os.Environ(), envHelperMode+"=serve")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	if err := h.Upgrade(ctx2); err != nil {
		t.Fatalf("retry Upgrade after failure failed: %v", err)
	}
	wsURL := "ws://" + rawLn.Addr().String()
	defer func() {
		_, _ = dialAndRoundTrip(wsURL, []byte("shutdown"), 2*time.Second)
	}()
	// Close parent's copy so only the child accepts.
	_ = rawLn.Close()
	reply, err := dialAndRoundTrip(wsURL, []byte("after-retry"), 2*time.Second)
	if err != nil {
		t.Fatalf("dial after retry upgrade: %v", err)
	}
	if string(reply) != "child:after-retry" {
		t.Fatalf("reply after retry upgrade = %q, want child:after-retry", reply)
	}
}

func TestHandoffUnixListenerDoesNotUnlinkOnParentClose(t *testing.T) {
	// Keep the Unix socket path short so sun_path stays well under Darwin's 104-byte limit.
	sockDir, err := os.MkdirTemp("", "nsgo-u-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "s")
	rawLn, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	h := helperHandoff(t, map[string]net.Listener{"sock": rawLn}, "unix-echo")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Upgrade(ctx); err != nil {
		_ = rawLn.Close()
		t.Fatalf("Upgrade unix listener: %v", err)
	}

	// Closing parent's UnixListener must NOT unlink sockPath out from under the child.
	if err := rawLn.Close(); err != nil {
		t.Fatalf("parent rawLn.Close: %v", err)
	}

	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		t.Fatalf("dial unix socket after parent close failed (socket unlinked?): %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 32)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read from unix child: %v", err)
	}
	if string(buf[:n]) != "unix-child-ok" {
		t.Fatalf("unix child reply = %q, want unix-child-ok", buf[:n])
	}
}
