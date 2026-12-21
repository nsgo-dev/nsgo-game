package netplay_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRateLimitMiddlewarePerPeerAndRefill(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewRouter(hub.AddPeer(1))
	cli2 := netplay.NewRouter(hub.AddPeer(2))
	cli3 := netplay.NewRouter(hub.AddPeer(3))
	defer func() {
		_ = srv.Close()
		_ = cli2.Close()
		_ = cli3.Close()
	}()

	const msgMove netplay.MessageID = 16
	const msgChat netplay.MessageID = 17

	var limited int
	var lastErr error
	srv.SetOnError(func(_ netplay.MessageID, _ netplay.Packet, err error) {
		lastErr = err
	})
	srv.Use(netplay.RateLimitMiddleware(netplay.RateLimitConfig{
		PacketsPerSecond: 2,
		Burst:            2,
		MessageIDs:       []netplay.MessageID{msgMove},
		Now:              srv.Now,
		OnLimit: func(_ netplay.MessageID, _ netplay.Packet) {
			limited++
		},
	}))

	var moveCount, chatCount int
	srv.HandleRaw(msgMove, func(_ netplay.MessageID, _ netplay.Packet) error {
		moveCount++
		return nil
	})
	srv.HandleRaw(msgChat, func(_ netplay.MessageID, _ netplay.Packet) error {
		chatCount++
		return nil
	})

	// Peer 2 sends 4 moves (burst=2, so 2 pass and 2 are limited) plus 3 chats (unfiltered).
	for range 4 {
		_ = cli2.SendRaw(1, netplay.ChannelReliableOrdered, msgMove, []byte("m"))
	}
	for range 3 {
		_ = cli2.SendRaw(1, netplay.ChannelReliableOrdered, msgChat, []byte("c"))
	}
	// Peer 3 has its own bucket and is unaffected.
	_ = cli3.SendRaw(1, netplay.ChannelReliableOrdered, msgMove, []byte("m"))

	srv.Poll()
	if moveCount != 3 || chatCount != 3 || limited != 2 {
		t.Fatalf("moveCount=%d chatCount=%d limited=%d, want 3, 3, 2", moveCount, chatCount, limited)
	}
	if !errors.Is(lastErr, netplay.ErrRateLimited) {
		t.Fatalf("lastErr = %v, want ErrRateLimited", lastErr)
	}

	// Advancing virtual clock refills peer 2's bucket.
	hub.Advance(time.Second)
	_ = cli2.SendRaw(1, netplay.ChannelReliableOrdered, msgMove, []byte("m"))
	srv.Poll()
	if moveCount != 4 {
		t.Fatalf("moveCount after refill = %d, want 4", moveCount)
	}
}

func TestRPCRateLimitMiddlewareReturnsCodeRateLimitedWithoutInvokingHandler(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewRouter(hub.AddPeer(1))
	cli := netplay.NewRouter(hub.AddPeer(2))
	defer func() {
		_ = srv.Close()
		_ = cli.Close()
	}()

	const methodFire netplay.MessageID = 20
	const methodPing netplay.MessageID = 21

	var fireCalls, pingCalls, limitedCalls int
	srv.Use(netplay.RPCRateLimitMiddleware(netplay.RPCRateLimitConfig{
		RequestsPerSecond: 10,
		Burst:             10,
		Methods: map[netplay.MessageID]netplay.RPCRateLimit{
			methodFire: {RequestsPerSecond: 1, Burst: 1},
		},
		Now: srv.Now,
		OnLimit: func(_ netplay.PeerID, method netplay.MessageID, _ uint64) {
			if method == methodFire {
				limitedCalls++
			}
		},
	}))
	srv.ServeRaw(methodFire, func(_ netplay.PeerID, body []byte) ([]byte, error) {
		fireCalls++
		return body, nil
	})
	srv.ServeRaw(methodPing, func(_ netplay.PeerID, body []byte) ([]byte, error) {
		pingCalls++
		return body, nil
	})

	var results []error
	for range 3 {
		cli.CallRaw(1, methodFire, []byte("bang"), netplay.CallOptions{}, func(_ []byte, err error) {
			results = append(results, err)
		})
	}
	var pingErr error
	var pingDone bool
	cli.CallRaw(1, methodPing, []byte("ok"), netplay.CallOptions{}, func(_ []byte, err error) {
		pingDone = true
		pingErr = err
	})

	srv.Poll()
	cli.Poll()

	if fireCalls != 1 {
		t.Fatalf("methodFire handler ran %d times, want 1", fireCalls)
	}
	if pingCalls != 1 || !pingDone || pingErr != nil {
		t.Fatalf("methodPing affected by methodFire limit: calls=%d done=%v err=%v", pingCalls, pingDone, pingErr)
	}
	if limitedCalls != 2 {
		t.Fatalf("OnLimit called %d times, want 2", limitedCalls)
	}
	if len(results) != 3 {
		t.Fatalf("got %d RPC responses, want 3", len(results))
	}
	if results[0] != nil {
		t.Fatalf("first call err = %v, want nil", results[0])
	}
	for i := 1; i < 3; i++ {
		if code := netplay.StatusCode(results[i]); code != netplay.CodeRateLimited {
			t.Fatalf("call %d code = %v (err=%v), want CodeRateLimited", i, code, results[i])
		}
	}

	// After 1s refill, a subsequent call succeeds cleanly.
	hub.Advance(time.Second)
	var retryErr error
	var retryDone bool
	cli.CallRaw(1, methodFire, []byte("bang2"), netplay.CallOptions{}, func(_ []byte, err error) {
		retryDone = true
		retryErr = err
	})
	srv.Poll()
	cli.Poll()
	if !retryDone || retryErr != nil || fireCalls != 2 {
		t.Fatalf("retry after refill: done=%v err=%v fireCalls=%d", retryDone, retryErr, fireCalls)
	}
}

func TestMaxPayloadMiddlewareRejectsOversizedMessagesAndRPCs(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewRouter(hub.AddPeer(1))
	cli := netplay.NewRouter(hub.AddPeer(2))
	defer func() {
		_ = srv.Close()
		_ = cli.Close()
	}()

	const msgData netplay.MessageID = 30
	const methodUpload netplay.MessageID = 31

	var lastErr error
	srv.SetOnError(func(_ netplay.MessageID, _ netplay.Packet, err error) {
		lastErr = err
	})
	srv.Use(netplay.MaxPayloadMiddleware(16))

	var dataCalls, rpcCalls int
	srv.HandleRaw(msgData, func(_ netplay.MessageID, _ netplay.Packet) error {
		dataCalls++
		return nil
	})
	srv.ServeRaw(methodUpload, func(_ netplay.PeerID, body []byte) ([]byte, error) {
		rpcCalls++
		return body, nil
	})

	// Within cap passes.
	_ = cli.SendRaw(1, netplay.ChannelReliableOrdered, msgData, make([]byte, 16))
	// Over cap fails with ErrPayloadTooLarge without invoking handler.
	_ = cli.SendRaw(1, netplay.ChannelReliableOrdered, msgData, make([]byte, 17))
	srv.Poll()
	if dataCalls != 1 {
		t.Fatalf("dataCalls = %d, want 1", dataCalls)
	}
	if !errors.Is(lastErr, netplay.ErrPayloadTooLarge) {
		t.Fatalf("lastErr = %v, want ErrPayloadTooLarge", lastErr)
	}

	// Oversized RPC request returns CodeInvalidArgument without invoking handler.
	var rpcErr error
	var rpcDone bool
	cli.CallRaw(1, methodUpload, make([]byte, 64), netplay.CallOptions{}, func(_ []byte, err error) {
		rpcDone = true
		rpcErr = err
	})
	srv.Poll()
	cli.Poll()
	if rpcCalls != 0 {
		t.Fatalf("oversized RPC invoked handler %d times, want 0", rpcCalls)
	}
	if !rpcDone || netplay.StatusCode(rpcErr) != netplay.CodeInvalidArgument {
		t.Fatalf("oversized RPC result: done=%v err=%v, want CodeInvalidArgument", rpcDone, rpcErr)
	}
}

func TestMiddlewareNaNBurstCannotBypassRateLimit(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewRouter(hub.AddPeer(1))
	cli := netplay.NewRouter(hub.AddPeer(2))
	defer func() {
		_ = srv.Close()
		_ = cli.Close()
	}()

	const msgID netplay.MessageID = 40
	const rpcID netplay.MessageID = 41

	srv.Use(
		netplay.RateLimitMiddleware(netplay.RateLimitConfig{
			PacketsPerSecond: 1,
			Burst:            math.NaN(),
			MessageIDs:       []netplay.MessageID{msgID},
			Now:              srv.Now,
		}),
		netplay.RPCRateLimitMiddleware(netplay.RPCRateLimitConfig{
			Methods: map[netplay.MessageID]netplay.RPCRateLimit{
				rpcID: {RequestsPerSecond: 1, Burst: math.NaN()},
			},
			Now: srv.Now,
		}),
	)

	var msgCalls, rpcCalls int
	srv.HandleRaw(msgID, func(_ netplay.MessageID, _ netplay.Packet) error {
		msgCalls++
		return nil
	})
	srv.ServeRaw(rpcID, func(_ netplay.PeerID, body []byte) ([]byte, error) {
		rpcCalls++
		return body, nil
	})

	for range 3 {
		_ = cli.SendRaw(1, netplay.ChannelReliableOrdered, msgID, []byte("x"))
	}
	var codes []netplay.Code
	for range 3 {
		cli.CallRaw(1, rpcID, []byte("y"), netplay.CallOptions{}, func(_ []byte, err error) {
			codes = append(codes, netplay.StatusCode(err))
		})
	}
	srv.Poll()
	cli.Poll()

	if msgCalls != 1 {
		t.Fatalf("RateLimitMiddleware with NaN burst allowed %d calls, want 1", msgCalls)
	}
	if rpcCalls != 1 {
		t.Fatalf("RPCRateLimitMiddleware with NaN burst allowed %d calls, want 1", rpcCalls)
	}
	if len(codes) != 3 || codes[0] != netplay.CodeOK || codes[1] != netplay.CodeRateLimited || codes[2] != netplay.CodeRateLimited {
		t.Fatalf("RPC codes = %v, want [ok rate_limited rate_limited]", codes)
	}
}

func TestRPCRateLimitHeterogeneousRateEvictionPreservesExhaustedSlowBucket(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewRouter(hub.AddPeer(1))
	cli2 := netplay.NewRouter(hub.AddPeer(2))
	cli3 := netplay.NewRouter(hub.AddPeer(3))
	defer func() {
		_ = srv.Close()
		_ = cli2.Close()
		_ = cli3.Close()
	}()

	const methodSlow netplay.MessageID = 50
	const methodFast netplay.MessageID = 51

	var slowCalls int
	srv.Use(netplay.RPCRateLimitMiddleware(netplay.RPCRateLimitConfig{
		MaxTrackedKeys: 2,
		Methods: map[netplay.MessageID]netplay.RPCRateLimit{
			methodSlow: {RequestsPerSecond: 0.1, Burst: 1}, // 10s per request
			methodFast: {RequestsPerSecond: 1000, Burst: 1},
		},
		Now: srv.Now,
	}))
	srv.ServeRaw(methodSlow, func(_ netplay.PeerID, body []byte) ([]byte, error) {
		slowCalls++
		return body, nil
	})
	srv.ServeRaw(methodFast, func(_ netplay.PeerID, body []byte) ([]byte, error) {
		return body, nil
	})

	// Peer 2 exhausts its slow bucket and touches the fast bucket at t=0 (table holds 2/2 keys).
	cli2.CallRaw(1, methodSlow, []byte("s1"), netplay.CallOptions{}, nil)
	cli2.CallRaw(1, methodFast, []byte("f1"), netplay.CallOptions{}, nil)
	srv.Poll()
	cli2.Poll()
	if slowCalls != 1 {
		t.Fatalf("initial slowCalls = %d, want 1", slowCalls)
	}

	// After 5ms, peer 2's fast bucket (1000/s) is full while its slow bucket (0.1/s) is still exhausted.
	// Peer 3 calling methodFast triggers eviction: it must evict peer 2's full fast bucket, not its exhausted slow bucket.
	hub.Advance(5 * time.Millisecond)
	cli3.CallRaw(1, methodFast, []byte("f2"), netplay.CallOptions{}, nil)
	srv.Poll()
	cli3.Poll()

	// Peer 2 retrying methodSlow must still be rate-limited.
	var secondErr error
	var done bool
	cli2.CallRaw(1, methodSlow, []byte("s2"), netplay.CallOptions{}, func(_ []byte, err error) {
		done = true
		secondErr = err
	})
	srv.Poll()
	cli2.Poll()
	if !done || netplay.StatusCode(secondErr) != netplay.CodeRateLimited || slowCalls != 1 {
		t.Fatalf("slow bucket was falsely evicted: done=%v err=%v slowCalls=%d", done, secondErr, slowCalls)
	}
}
