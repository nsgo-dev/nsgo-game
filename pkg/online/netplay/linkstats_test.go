package netplay_test

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestLossFraction(t *testing.T) {
	if netplay.LossFraction(10, 8) != 0.2 || netplay.LossFraction(0, 0) != 0 || netplay.LossFraction(5, 8) != 0 {
		t.Fatal("unexpected LossFraction result")
	}
}

func TestLoopbackLinkStatsLatencyLossAndCounters(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:  40 * time.Millisecond,
		Jitter:   9 * time.Millisecond,
		LossRate: 0.20,
		Seed:     42,
	})
	p1 := hub.AddPeer(1)
	p2 := hub.AddPeer(2)

	// Compile-time LinkReporter checks.
	var _ netplay.LinkReporter = p1

	// Unknown / self peer returns false.
	if _, ok := p1.LinkStats(1); ok {
		t.Fatal("LinkStats(self) = true, want false")
	}
	if _, ok := p1.LinkStats(99); ok {
		t.Fatal("LinkStats(unknown) = true, want false")
	}

	// Before any traffic, configured latency/jitter/loss are reported.
	st0, ok := p1.LinkStats(2)
	if !ok {
		t.Fatal("LinkStats(2) = false, want true")
	}
	if st0.RTT != 80*time.Millisecond {
		t.Fatalf("initial RTT = %v, want 80ms", st0.RTT)
	}
	if st0.RTTVar != 6*time.Millisecond {
		t.Fatalf("initial RTTVar = %v, want 6ms", st0.RTTVar)
	}
	if !(math.Abs(st0.Loss-0.20) <= 1e-9) {
		t.Fatalf("initial Loss = %v, want 0.20", st0.Loss)
	}

	// Send 400 unreliable packets each way and check empirical loss + counters.
	const n = 400
	payload := []byte("hello-world")
	for range n {
		if err := p1.Send(2, netplay.ChannelUnreliable, payload); err != nil {
			t.Fatalf("p1.Send: %v", err)
		}
		if err := p2.Send(1, netplay.ChannelUnreliable, payload); err != nil {
			t.Fatalf("p2.Send: %v", err)
		}
		hub.Advance(5 * time.Millisecond)
	}
	hub.Advance(100 * time.Millisecond)

	recv1, recv2 := uint64(0), uint64(0)
	for {
		if _, ok := p1.Recv(); !ok {
			break
		}
		recv1++
	}
	for {
		if _, ok := p2.Recv(); !ok {
			break
		}
		recv2++
	}

	st1, ok := p1.LinkStats(2)
	if !ok {
		t.Fatal("p1.LinkStats(2) = false")
	}
	if st1.RTT != 80*time.Millisecond || st1.RTTVar != 6*time.Millisecond {
		t.Fatalf("p1 RTT=%v RTTVar=%v, want 80ms / 6ms", st1.RTT, st1.RTTVar)
	}
	if !(math.Abs(st1.Loss-0.20) <= 0.08) {
		t.Fatalf("p1 Loss = %.3f, want within 0.08 of 0.20", st1.Loss)
	}
	if st1.PacketsSent != n || st1.BytesSent != uint64(n*len(payload)) {
		t.Fatalf("p1 sent = %d/%d, want %d/%d", st1.PacketsSent, st1.BytesSent, n, n*len(payload))
	}
	if st1.PacketsRecv != recv1 || st1.BytesRecv != recv1*uint64(len(payload)) {
		t.Fatalf("p1 recv = %d/%d, want %d/%d", st1.PacketsRecv, st1.BytesRecv, recv1, recv1*uint64(len(payload)))
	}

	st2, ok := p2.LinkStats(1)
	if !ok {
		t.Fatal("p2.LinkStats(1) = false")
	}
	if !(math.Abs(st2.Loss-0.20) <= 0.08) {
		t.Fatalf("p2 Loss = %.3f, want within 0.08 of 0.20", st2.Loss)
	}
	if st2.PacketsRecv != recv2 {
		t.Fatalf("p2 PacketsRecv = %d, want %d", st2.PacketsRecv, recv2)
	}

	// Router, SubTransport, and CaptureTransport forward LinkStats.
	r := netplay.NewRouter(p1)
	sub := r.Sub(netplay.KindReplication)
	capTx := netplay.NewCaptureTransport(sub, nil, netplay.CaptureOptions{})
	if got, ok := r.LinkStats(2); !ok || got != st1 {
		t.Fatalf("Router.LinkStats = (%+v, %v), want (%+v, true)", got, ok, st1)
	}
	if got, ok := sub.LinkStats(2); !ok || got != st1 {
		t.Fatalf("SubTransport.LinkStats = (%+v, %v), want (%+v, true)", got, ok, st1)
	}
	if lr, ok := capTx.(netplay.LinkReporter); !ok {
		t.Fatal("CaptureTransport does not implement LinkReporter")
	} else if got, ok := lr.LinkStats(2); !ok || got != st1 {
		t.Fatalf("CaptureTransport.LinkStats = (%+v, %v), want (%+v, true)", got, ok, st1)
	}

	// NaN / out-of-range loss config is clamped cleanly.
	hub.SetConfig(netplay.LoopbackConfig{Latency: -5 * time.Millisecond, Jitter: -3 * time.Millisecond, LossRate: math.NaN()})
	p3 := hub.AddPeer(3)
	st3, ok := p3.LinkStats(1)
	if !ok {
		t.Fatal("p3.LinkStats(1) = false")
	}
	if st3.RTT != 0 || st3.RTTVar != 0 || math.IsNaN(st3.Loss) || st3.Loss != 0 {
		t.Fatalf("negative/NaN config produced invalid stats: %+v", st3)
	}

	// Closed transport returns false.
	_ = p1.Close()
	if _, ok := p1.LinkStats(2); ok {
		t.Fatal("closed LoopbackTransport.LinkStats = true, want false")
	}
}

func TestRelayTransportLinkStatsRTTLossAndCounters(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:  25 * time.Millisecond, // 50ms one-way peer->relay->peer, 100ms RTT
		LossRate: 0.10,
		Seed:     11,
	})
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }

	srvTx := hub.AddPeer(1)
	c2 := hub.AddPeer(2)
	c3 := hub.AddPeer(3)
	r2 := netplay.NewRelayTransport(c2, netplay.RelayTransportConfig{Now: clock})
	r3 := netplay.NewRelayTransport(c3, netplay.RelayTransportConfig{Now: clock})

	var _ netplay.LinkReporter = r2

	// Announce session membership {2, 3} from relay (peer 1) using wire format:
	// version(1)=1 | from(4)=0 | kind(1)=1 | epoch(4)=1 | count(2)=2 | peer(4)=2 | peer(4)=3.
	membersFrame := make([]byte, 5+7+8)
	membersFrame[0] = 1
	membersFrame[5] = 1
	binary.BigEndian.PutUint32(membersFrame[6:10], 1)
	binary.BigEndian.PutUint16(membersFrame[10:12], 2)
	binary.BigEndian.PutUint32(membersFrame[12:16], 2)
	binary.BigEndian.PutUint32(membersFrame[16:20], 3)

	// Minimal deterministic relay forwarder over LoopbackHub.
	forward := func() {
		for {
			pkt, ok := srvTx.Recv()
			if !ok {
				break
			}
			if len(pkt.Payload) < 5 || pkt.Payload[0] != 1 {
				continue
			}
			dst := netplay.PeerID(binary.BigEndian.Uint32(pkt.Payload[1:5]))
			out := make([]byte, len(pkt.Payload))
			copy(out, pkt.Payload)
			binary.BigEndian.PutUint32(out[1:5], uint32(pkt.From))
			_ = srvTx.Send(dst, netplay.ChannelUnreliable, out)
		}
	}

	step := func(dt time.Duration) {
		now = now.Add(dt)
		hub.Advance(dt)
		forward()
		for {
			if _, ok := r2.Recv(); !ok {
				break
			}
		}
		for {
			if _, ok := r3.Recv(); !ok {
				break
			}
		}
	}

	// Announce membership until both peers see each other.
	for range 20 {
		_ = srvTx.Send(2, netplay.ChannelUnreliable, membersFrame)
		_ = srvTx.Send(3, netplay.ChannelUnreliable, membersFrame)
		step(10 * time.Millisecond)
		if len(r2.Peers()) == 1 && len(r3.Peers()) == 1 {
			break
		}
	}
	if len(r2.Peers()) != 1 || len(r3.Peers()) != 1 {
		t.Fatalf("relay peers not discovered: r2=%v r3=%v", r2.Peers(), r3.Peers())
	}

	// Send reliable and unreliable traffic so SRTT, RTTVar, loss, and counters populate.
	for i := range 60 {
		if err := r2.Send(3, netplay.ChannelReliableOrdered, []byte{byte(i)}); err != nil {
			t.Fatalf("r2 reliable send %d: %v", i, err)
		}
		if err := r2.Send(3, netplay.ChannelUnreliable, []byte{byte(i), 1, 2}); err != nil {
			t.Fatalf("r2 unreliable send %d: %v", i, err)
		}
		if err := r3.Send(2, netplay.ChannelReliableOrdered, []byte{byte(i)}); err != nil {
			t.Fatalf("r3 reliable send %d: %v", i, err)
		}
		step(20 * time.Millisecond)
	}
	for range 30 {
		step(20 * time.Millisecond)
	}

	st2, ok := r2.LinkStats(3)
	if !ok {
		t.Fatal("r2.LinkStats(3) = false")
	}
	// End-to-end RTT is 4 hops * 25ms = 100ms (plus relay/poll step quantization ~20-40ms).
	if st2.RTT < 80*time.Millisecond || st2.RTT > 220*time.Millisecond {
		t.Fatalf("relay RTT = %v, want roughly 100ms-160ms", st2.RTT)
	}
	if st2.PacketsSent == 0 || st2.BytesSent == 0 || st2.PacketsRecv == 0 || st2.BytesRecv == 0 {
		t.Fatalf("expected non-zero relay counters: %+v", st2)
	}
	if !(st2.Loss >= 0) || !(st2.Loss <= 1) || math.IsNaN(st2.Loss) {
		t.Fatalf("invalid relay Loss = %v", st2.Loss)
	}
	if _, ok := r2.LinkStats(99); ok {
		t.Fatal("r2.LinkStats(unknown) = true, want false")
	}
	_ = r2.Close()
	if _, ok := r2.LinkStats(3); ok {
		t.Fatal("closed RelayTransport.LinkStats(3) = true, want false")
	}
}
