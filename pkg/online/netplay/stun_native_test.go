//go:build !js

package netplay_test

import (
	"context"
	"errors"
	stdnet "net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// startMockSTUNServer runs a local RFC 5389 STUN responder on loopback that replies with XOR-MAPPED-ADDRESS (or MAPPED-ADDRESS when useLegacyMapped is true) after dropping dropFirst requests.
func startMockSTUNServer(t *testing.T, network, addr string, dropFirst int32, useLegacyMapped bool) (string, func()) {
	t.Helper()
	pc, err := stdnet.ListenPacket(network, addr)
	if err != nil {
		t.Fatalf("listen mock STUN (%s %s): %v", network, addr, err)
	}
	var seen atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 1500)
		for {
			n, from, rerr := pc.ReadFrom(buf)
			if rerr != nil {
				return
			}
			txID, derr := netplay.DecodeSTUNBindingRequest(buf[:n])
			if derr != nil {
				continue
			}
			if seen.Add(1) <= dropFirst {
				continue
			}
			ua, ok := from.(*stdnet.UDPAddr)
			if !ok {
				continue
			}
			var resp []byte
			if useLegacyMapped {
				resp, err = netplay.EncodeSTUNMappedResponse(txID, ua.AddrPort())
			} else {
				resp, err = netplay.EncodeSTUNBindingResponse(txID, ua.AddrPort())
			}
			if err == nil {
				_, _ = pc.WriteTo(resp, from)
			}
		}
	}()
	stop := func() {
		_ = pc.Close()
		<-done
	}
	t.Cleanup(stop)
	return pc.LocalAddr().String(), stop
}

func TestDiscoverReflexiveAddrLoopbackRetryAndNoise(t *testing.T) {
	// Drop first 2 requests to exercise RFC 5389 exponential retransmission backoff.
	stunAddr, _ := startMockSTUNServer(t, "udp4", "127.0.0.1:0", 2, false)

	clientConn, err := stdnet.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	defer func() { _ = clientConn.Close() }()

	// Inject noise and a STUN response with a wrong transaction ID into clientConn while discovery runs.
	noiseConn, err := stdnet.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("noise ListenPacket: %v", err)
	}
	defer func() { _ = noiseConn.Close() }()
	wrongResp, _ := netplay.EncodeSTUNBindingResponse(netplay.NewSTUNTransactionID(), netip.MustParseAddrPort("198.51.100.1:9999"))
	_, _ = noiseConn.WriteTo([]byte("unrelated-game-bytes"), clientConn.LocalAddr())
	_, _ = noiseConn.WriteTo(wrongResp, clientConn.LocalAddr())

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := netplay.DiscoverReflexiveAddr(ctx, clientConn, netplay.STUNConfig{
		Servers:            []string{"stun:" + stunAddr},
		Timeout:            2 * time.Second,
		RetransmitInterval: 20 * time.Millisecond,
		MaxAttempts:        5,
	})
	if err != nil {
		t.Fatalf("DiscoverReflexiveAddr: %v", err)
	}
	want := clientConn.LocalAddr().(*stdnet.UDPAddr).AddrPort()
	if got != want {
		t.Fatalf("reflexive addr = %s, want %s", got, want)
	}
}

func TestDiscoverReflexiveAddrServerFallbackTimeoutAndCancel(t *testing.T) {
	// Unresponsive blackhole UDP socket as first server, live mock STUN server as second.
	blackhole, err := stdnet.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("blackhole listen: %v", err)
	}
	defer func() { _ = blackhole.Close() }()

	liveSTUN, _ := startMockSTUNServer(t, "udp4", "127.0.0.1:0", 0, true)

	clientConn, err := stdnet.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("client listen: %v", err)
	}
	defer func() { _ = clientConn.Close() }()

	got, err := netplay.DiscoverReflexiveAddr(context.Background(), clientConn, netplay.STUNConfig{
		Servers:            []string{blackhole.LocalAddr().String(), liveSTUN},
		Timeout:            2 * time.Second,
		RetransmitInterval: 15 * time.Millisecond,
		MaxAttempts:        2,
	})
	if err != nil {
		t.Fatalf("DiscoverReflexiveAddr fallback: %v", err)
	}
	want := clientConn.LocalAddr().(*stdnet.UDPAddr).AddrPort()
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}

	// Timeout against blackhole only.
	_, err = netplay.DiscoverReflexiveAddr(context.Background(), clientConn, netplay.STUNConfig{
		Servers:            []string{blackhole.LocalAddr().String()},
		Timeout:            80 * time.Millisecond,
		RetransmitInterval: 15 * time.Millisecond,
		MaxAttempts:        2,
	})
	if !errors.Is(err, netplay.ErrSTUNTimeout) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v, want ErrSTUNTimeout or DeadlineExceeded", err)
	}

	// Immediate context cancellation.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = netplay.DiscoverReflexiveAddr(cancelCtx, clientConn, netplay.STUNConfig{
		Servers: []string{blackhole.LocalAddr().String()},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}
}

func TestDiscoverReflexiveAddrDefaultConfigMultiServerAndIPv6(t *testing.T) {
	// With default STUNConfig (no custom Timeout/Retransmit/MaxAttempts), a dead first server must still leave time to succeed on server #2.
	blackhole, err := stdnet.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("blackhole listen: %v", err)
	}
	defer func() { _ = blackhole.Close() }()

	liveSTUN, _ := startMockSTUNServer(t, "udp4", "127.0.0.1:0", 0, false)
	clientConn, err := stdnet.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("client listen: %v", err)
	}
	defer func() { _ = clientConn.Close() }()

	// Include an incompatible IPv6 literal first and case-insensitive "STUN:" prefix on the live IPv4 server.
	got, err := netplay.DiscoverReflexiveAddr(context.Background(), clientConn, netplay.STUNConfig{
		Servers: []string{"[::1]:3478", blackhole.LocalAddr().String(), "STUN:" + liveSTUN},
	})
	if err != nil {
		t.Fatalf("default-config multi-server fallback failed: %v", err)
	}
	want := clientConn.LocalAddr().(*stdnet.UDPAddr).AddrPort()
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}

	// Exercise IPv6 loopback STUN when the host supports IPv6 loopback.
	if pc6, err6 := stdnet.ListenPacket("udp6", "[::1]:0"); err6 == nil {
		defer func() { _ = pc6.Close() }()
		stun6, _ := startMockSTUNServer(t, "udp6", "[::1]:0", 0, false)
		got6, err := netplay.DiscoverReflexiveAddr(context.Background(), pc6, netplay.STUNConfig{
			Servers:            []string{"STUN:" + stun6},
			Timeout:            time.Second,
			RetransmitInterval: 20 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("IPv6 DiscoverReflexiveAddr: %v", err)
		}
		want6 := pc6.LocalAddr().(*stdnet.UDPAddr).AddrPort()
		if got6 != want6 {
			t.Fatalf("IPv6 reflexive = %s, want %s", got6, want6)
		}
	}
}
