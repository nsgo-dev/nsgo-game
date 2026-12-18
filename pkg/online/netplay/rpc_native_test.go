//go:build !js

package netplay_test

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRPCWebSocketResumeDedupAndPeerLeftClearsCache(t *testing.T) {
	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{
		GracePeriod: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	serverRouter := netplay.NewRouter(srv)
	defer serverRouter.Close()

	var handlerRuns atomic.Int32
	netplay.Serve(serverRouter, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		n := handlerRuns.Add(1)
		return &shopBuyRes{Receipt: uint64(n), Balance: 1000 - req.Item}, nil
	})

	wsURL := fmt.Sprintf("ws://%s", srv.Addr().String())
	cli, err := netplay.DialWebSocket(wsURL, []byte("tok"))
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	clientRouter := netplay.NewRouter(cli)
	defer clientRouter.Close()

	// Drain initial PeerJoined on server.
	waitEvent(t, serverRouter, netplay.PeerJoined)

	// Send first RPC, then reconnect immediately within the grace period so the
	// client resumes with the same PeerID and resends the pending request with
	// its original request ID.
	var got *shopBuyRes
	var gotErr error
	var doneCount int
	netplay.Call(clientRouter, 1, shopBuyID, &shopBuyReq{Item: 7, Qty: 1}, netplay.CallOptions{Timeout: 5 * time.Second},
		func(res *shopBuyRes, err error) {
			doneCount++
			got = res
			gotErr = err
		})

	// Let server process the first request before the client reconnects (so the
	// server's cache holds request 1 when the resumed resend arrives).
	deadline := time.Now().Add(3 * time.Second)
	for handlerRuns.Load() == 0 && time.Now().Before(deadline) {
		serverRouter.Poll()
		time.Sleep(5 * time.Millisecond)
	}
	if handlerRuns.Load() != 1 {
		t.Fatalf("handlerRuns = %d, want 1 before reconnect", handlerRuns.Load())
	}

	// Reconnect before clientRouter.Poll drains the response: the old socket is
	// dropped without a goodbye, and the new socket resumes the same PeerID.
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("cli.Reconnect: %v", err)
	}
	if !cli.Resumed() {
		t.Fatal("cli.Resumed() = false, want true within grace period")
	}

	// Poll both routers until the callback runs and server processes the resend.
	deadline = time.Now().Add(3 * time.Second)
	for (doneCount == 0 || serverRouter.RPCStats().CacheHits == 0) && time.Now().Before(deadline) {
		clientRouter.Poll()
		serverRouter.Poll()
		for {
			if _, ok := serverRouter.NextEvent(); !ok {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}

	if doneCount != 1 || gotErr != nil || got == nil || got.Receipt != 1 || got.Balance != 993 {
		t.Fatalf("result = (%+v, %v, count=%d), want Receipt=1 Balance=993 count=1", got, gotErr, doneCount)
	}
	if handlerRuns.Load() != 1 {
		t.Fatalf("handlerRuns = %d, want 1 (duplicate request must hit cache)", handlerRuns.Load())
	}
	if st := serverRouter.RPCStats(); st.CacheHits < 1 || st.CachedPeers != 1 || st.CachedEntries != 1 {
		t.Fatalf("server RPCStats before leave = %+v, want CacheHits>=1 CachedPeers=1 CachedEntries=1", st)
	}
	if st := clientRouter.RPCStats(); st.CallsResent < 1 {
		t.Fatalf("client RPCStats = %+v, want CallsResent>=1", st)
	}

	// Clean client close triggers PeerLeft on serverRouter.NextEvent(), clearing the cache.
	if err := clientRouter.Close(); err != nil {
		t.Fatalf("clientRouter.Close: %v", err)
	}
	waitEvent(t, serverRouter, netplay.PeerLeft)

	if st := serverRouter.RPCStats(); st.CachedPeers != 0 || st.CachedEntries != 0 {
		t.Fatalf("server RPCStats after PeerLeft = %+v, want 0 cached", st)
	}
}

func TestRPCUDPResumeDedupAndPeerLeftClearsCache(t *testing.T) {
	srv, err := netplay.ListenUDPServer("127.0.0.1:0", 1, netplay.Auth{
		GracePeriod: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ListenUDPServer: %v", err)
	}
	serverRouter := netplay.NewRouter(srv)
	defer serverRouter.Close()

	var handlerRuns atomic.Int32
	netplay.Serve(serverRouter, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		n := handlerRuns.Add(1)
		return &shopBuyRes{Receipt: uint64(n), Balance: 500 - req.Item}, nil
	})

	cli, err := netplay.DialUDP(srv.Addr().String(), srv.PublicKey(), []byte("tok"))
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	clientRouter := netplay.NewRouter(cli)
	defer clientRouter.Close()

	waitEvent(t, serverRouter, netplay.PeerJoined)

	var got *shopBuyRes
	var gotErr error
	var doneCount int
	netplay.Call(clientRouter, 1, shopBuyID, &shopBuyReq{Item: 12, Qty: 1}, netplay.CallOptions{Timeout: 5 * time.Second},
		func(res *shopBuyRes, err error) {
			doneCount++
			got = res
			gotErr = err
		})

	deadline := time.Now().Add(3 * time.Second)
	for handlerRuns.Load() == 0 && time.Now().Before(deadline) {
		serverRouter.Poll()
		time.Sleep(5 * time.Millisecond)
	}
	if handlerRuns.Load() != 1 {
		t.Fatalf("handlerRuns = %d, want 1", handlerRuns.Load())
	}

	if err := cli.Reconnect(); err != nil {
		t.Fatalf("UDP cli.Reconnect: %v", err)
	}
	if !cli.Resumed() {
		t.Fatal("UDP cli.Resumed() = false, want true")
	}

	deadline = time.Now().Add(3 * time.Second)
	for (doneCount == 0 || serverRouter.RPCStats().CacheHits == 0) && time.Now().Before(deadline) {
		clientRouter.Poll()
		serverRouter.Poll()
		for {
			if _, ok := serverRouter.NextEvent(); !ok {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}

	if doneCount != 1 || gotErr != nil || got == nil || got.Receipt != 1 || got.Balance != 488 {
		t.Fatalf("UDP result = (%+v, %v, count=%d), want Receipt=1 Balance=488 count=1", got, gotErr, doneCount)
	}
	if handlerRuns.Load() != 1 {
		t.Fatalf("UDP handlerRuns = %d, want 1", handlerRuns.Load())
	}
	if st := serverRouter.RPCStats(); st.CacheHits < 1 || st.CachedEntries != 1 {
		t.Fatalf("UDP server RPCStats = %+v, want CacheHits>=1 CachedEntries=1", st)
	}

	_ = clientRouter.Close()
	waitEvent(t, serverRouter, netplay.PeerLeft)
	if st := serverRouter.RPCStats(); st.CachedPeers != 0 || st.CachedEntries != 0 {
		t.Fatalf("UDP server RPCStats after PeerLeft = %+v, want 0 cached", st)
	}
}

func TestRPCWebSocketExpiredGraceFailsPendingCallWithoutDoubleExec(t *testing.T) {
	// GracePeriod 0 means a dropped connection is immediately treated as PeerLeft,
	// so Reconnect admits the client as a fresh peer (Resumed() == false).
	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{
		GracePeriod: 0,
	})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	serverRouter := netplay.NewRouter(srv)
	defer serverRouter.Close()

	var handlerRuns atomic.Int32
	netplay.Serve(serverRouter, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		n := handlerRuns.Add(1)
		return &shopBuyRes{Receipt: uint64(n)}, nil
	})

	wsURL := fmt.Sprintf("ws://%s", srv.Addr().String())
	cli, err := netplay.DialWebSocket(wsURL, []byte("tok"))
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	clientRouter := netplay.NewRouter(cli)
	defer clientRouter.Close()

	waitEvent(t, serverRouter, netplay.PeerJoined)

	var gotErr error
	var doneCount int
	netplay.Call(clientRouter, 1, shopBuyID, &shopBuyReq{Item: 5, Qty: 1}, netplay.CallOptions{Timeout: 5 * time.Second},
		func(_ *shopBuyRes, err error) {
			doneCount++
			gotErr = err
		})

	// Drop the socket and wait for the server to end the session before reconnecting. Reconnect alone closes and redials at once, and a resume hello that reaches the server before it notices the old socket closed still finds the session connected and resumes it, whatever the grace period.
	netplay.CutWS(cli)
	waitEvent(t, serverRouter, netplay.PeerLeft)

	// Reconnect without resuming: server clears old session and admits a new peer.
	if err := cli.Reconnect(); err != nil {
		t.Fatalf("cli.Reconnect: %v", err)
	}
	if cli.Resumed() {
		t.Fatal("cli.Resumed() = true, want false when GracePeriod == 0")
	}

	// Client must fail the pending call with CodeUnavailable ("session reset")
	// rather than resending under the new PeerID.
	clientRouter.Poll()
	if doneCount != 1 || netplay.StatusCode(gotErr) != netplay.CodeUnavailable {
		t.Fatalf("after non-resumed reconnect: doneCount=%d err=%v, want 1 and CodeUnavailable", doneCount, gotErr)
	}
	if st := clientRouter.RPCStats(); st.CallsResent != 0 {
		t.Fatalf("CallsResent = %d, want 0 on fresh admission", st.CallsResent)
	}
}

func waitEvent(t *testing.T, r *netplay.Router, want netplay.PeerEventKind) netplay.PeerEvent {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for ev, ok := r.NextEvent(); ok; ev, ok = r.NextEvent() {
			if ev.Kind == want {
				return ev
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for PeerEvent %v", want)
	return netplay.PeerEvent{}
}
