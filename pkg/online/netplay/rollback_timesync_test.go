package netplay_test

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type tsCounterSim struct {
	ticks uint32
	sum   uint64
}

func (s *tsCounterSim) Step(inputs []netplay.InputFrame) {
	s.ticks++
	for _, in := range inputs {
		s.sum = s.sum*31 + uint64(in.Peer)*17 + in.Bits + uint64(in.Tick)
	}
}

func (s *tsCounterSim) Save() []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint32(b[0:4], s.ticks)
	binary.BigEndian.PutUint64(b[4:12], s.sum)
	return b
}

func (s *tsCounterSim) Load(b []byte) error {
	s.ticks = binary.BigEndian.Uint32(b[0:4])
	s.sum = binary.BigEndian.Uint64(b[4:12])
	return nil
}

func (s *tsCounterSim) Checksum() uint64 {
	return netplay.ChecksumBytes(s.Save())
}

func TestRollbackSuggestedWaitZeroWhenSynchronized(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 50 * time.Millisecond, // 3 ticks at 60 Hz
		Jitter:  5 * time.Millisecond,
		Seed:    17,
	})
	s1 := netplay.NewRollbackSession(netplay.RollbackConfig{
		Transport:        hub.AddPeer(1),
		Sim:              &tsCounterSim{},
		Peers:            []netplay.PeerID{1, 2},
		MaxRollback:      10,
		InputDelay:       1,
		ChecksumInterval: 15,
	})
	s2 := netplay.NewRollbackSession(netplay.RollbackConfig{
		Transport:        hub.AddPeer(2),
		Sim:              &tsCounterSim{},
		Peers:            []netplay.PeerID{1, 2},
		MaxRollback:      10,
		InputDelay:       1,
		ChecksumInterval: 15,
	})

	const step = time.Second / 60
	for i := range 120 {
		if err := s1.Step(netplay.InputFrame{Bits: uint64(i & 3)}); err != nil {
			t.Fatalf("tick %d s1.Step: %v", i, err)
		}
		if err := s2.Step(netplay.InputFrame{Bits: uint64((i + 1) & 3)}); err != nil {
			t.Fatalf("tick %d s2.Step: %v", i, err)
		}
		hub.Advance(step)
		if i > 20 {
			if w1, w2 := s1.SuggestedWait(), s2.SuggestedWait(); w1 != 0 || w2 != 0 {
				t.Fatalf("tick %d synchronized peers got SuggestedWait = (%d, %d), want (0, 0)", i, w1, w2)
			}
		}
	}
}

func TestRollbackSuggestedWaitConvergesSkewedClocksBySkippingSteps(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 50 * time.Millisecond, // 3 ticks one-way at 60 Hz
		Jitter:  4 * time.Millisecond,
		Seed:    33,
	})
	sim1 := &tsCounterSim{}
	sim2 := &tsCounterSim{}
	s1 := netplay.NewRollbackSession(netplay.RollbackConfig{
		Transport:        hub.AddPeer(1),
		Sim:              sim1,
		Peers:            []netplay.PeerID{1, 2},
		MaxRollback:      12,
		InputDelay:       1,
		ChecksumInterval: 15,
	})
	s2 := netplay.NewRollbackSession(netplay.RollbackConfig{
		Transport:        hub.AddPeer(2),
		Sim:              sim2,
		Peers:            []netplay.PeerID{1, 2},
		MaxRollback:      12,
		InputDelay:       1,
		ChecksumInterval: 15,
	})

	const step = time.Second / 60
	// Peer 1 runs 6 ticks ahead initially.
	for range 6 {
		if err := s1.Step(netplay.InputFrame{Bits: 1}); err != nil {
			t.Fatalf("initial s1.Step: %v", err)
		}
		hub.Advance(step)
	}
	if s1.Tick() != 6 || s2.Tick() != 0 {
		t.Fatalf("initial ticks = (%d, %d), want (6, 0)", s1.Tick(), s2.Tick())
	}

	// Now both peers run on their own 60 Hz loops, skipping a step whenever SuggestedWait() > 0.
	p1Waits := 0
	for frame := range 120 {
		if err := s1.Poll(); err != nil {
			t.Fatalf("frame %d s1.Poll: %v", frame, err)
		}
		if w := s1.SuggestedWait(); w > 0 {
			p1Waits++
		} else {
			if err := s1.Step(netplay.InputFrame{Bits: uint64(frame & 7)}); err != nil {
				t.Fatalf("frame %d s1.Step: %v", frame, err)
			}
		}

		if err := s2.Poll(); err != nil {
			t.Fatalf("frame %d s2.Poll: %v", frame, err)
		}
		if s2.SuggestedWait() == 0 {
			if err := s2.Step(netplay.InputFrame{Bits: uint64((frame + 2) & 7)}); err != nil {
				t.Fatalf("frame %d s2.Step: %v", frame, err)
			}
		}
		hub.Advance(step)
	}

	if p1Waits == 0 {
		t.Fatal("expected peer 1 to receive positive SuggestedWait")
	}
	diff := int(s1.Tick()) - int(s2.Tick())
	if diff < 0 {
		diff = -diff
	}
	if diff > 1 {
		t.Fatalf("after sync ticks = (%d, %d), diff=%d want <= 1 (p1Waits=%d)", s1.Tick(), s2.Tick(), diff, p1Waits)
	}
	if len(s1.Desyncs()) > 0 || len(s2.Desyncs()) > 0 {
		t.Fatalf("unexpected desyncs: s1=%v s2=%v", s1.Desyncs(), s2.Desyncs())
	}
}

func TestRollbackSuggestedWaitPreventsStallUnderContinuousClockSkew(t *testing.T) {
	// Peer 1's clock runs 10% faster than Peer 2's clock (66 Hz vs 60 Hz).
	// Without time sync, Peer 1 outruns Peer 2 and hits ErrRollbackStalled within ~1.5s.
	// With time sync applied like Loop.SetTimeScale, both peers stay aligned for 5 seconds with zero stalls.
	runSkewed := func(useTimeSync bool) (stalled bool, maxTickGap int) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
			Latency: 40 * time.Millisecond,
			Jitter:  4 * time.Millisecond,
			Seed:    99,
		})
		s1 := netplay.NewRollbackSession(netplay.RollbackConfig{
			Transport:        hub.AddPeer(1),
			Sim:              &tsCounterSim{},
			Peers:            []netplay.PeerID{1, 2},
			MaxRollback:      8,
			InputDelay:       1,
			ChecksumInterval: 30,
		})
		s2 := netplay.NewRollbackSession(netplay.RollbackConfig{
			Transport:        hub.AddPeer(2),
			Sim:              &tsCounterSim{},
			Peers:            []netplay.PeerID{1, 2},
			MaxRollback:      8,
			InputDelay:       1,
			ChecksumInterval: 30,
		})

		const (
			dt      = time.Millisecond
			stepDur = float64(time.Second) / 60.0
		)
		acc1, acc2 := 0.0, 0.0
		for ms := range 5000 { // 5 virtual seconds (~300 ticks)
			scale1 := 1.0
			scale2 := 1.0
			if useTimeSync {
				if w := s1.SuggestedWait(); w > 0 {
					scale1 = math.Max(0.5, 1.0-0.15*float64(w))
				}
				if w := s2.SuggestedWait(); w > 0 {
					scale2 = math.Max(0.5, 1.0-0.15*float64(w))
				}
			}
			// Peer 1 hardware clock runs 10% fast; Peer 2 runs at 1.0x.
			acc1 += float64(dt) * 1.10 * scale1
			acc2 += float64(dt) * 1.00 * scale2

			for acc1 >= stepDur {
				acc1 -= stepDur
				if err := s1.Step(netplay.InputFrame{Bits: uint64(ms & 3)}); err != nil {
					if errors.Is(err, netplay.ErrRollbackStalled) {
						stalled = true
					} else {
						t.Fatalf("ms=%d s1.Step: %v", ms, err)
					}
				}
			}
			for acc2 >= stepDur {
				acc2 -= stepDur
				if err := s2.Step(netplay.InputFrame{Bits: uint64((ms + 1) & 3)}); err != nil {
					if errors.Is(err, netplay.ErrRollbackStalled) {
						stalled = true
					} else {
						t.Fatalf("ms=%d s2.Step: %v", ms, err)
					}
				}
			}
			hub.Advance(dt)
			gap := int(s1.Tick()) - int(s2.Tick())
			if gap < 0 {
				gap = -gap
			}
			if gap > maxTickGap {
				maxTickGap = gap
			}
		}
		if useTimeSync && (len(s1.Desyncs()) > 0 || len(s2.Desyncs()) > 0) {
			t.Fatalf("desync detected (useTimeSync=%v): s1=%v s2=%v", useTimeSync, s1.Desyncs(), s2.Desyncs())
		}
		return stalled, maxTickGap
	}

	unsyncedStalled, _ := runSkewed(false)
	if !unsyncedStalled {
		t.Fatal("expected unsynchronized 10 percent skewed peers to hit ErrRollbackStalled")
	}

	syncedStalled, maxGap := runSkewed(true)
	if syncedStalled {
		t.Fatalf("time-synced peers stalled despite SuggestedWait (maxGap=%d)", maxGap)
	}
	if maxGap > 4 {
		t.Fatalf("time-synced max tick gap = %d, want <= 4", maxGap)
	}
}

func TestRollbackSuggestedWaitThreePeersAndExtremeAdvantageGuard(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 30 * time.Millisecond,
		Seed:    5,
	})
	tx1 := hub.AddPeer(1)
	tx2 := hub.AddPeer(2)
	tx3 := hub.AddPeer(3)
	s1 := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: tx1, Sim: &tsCounterSim{}, Peers: []netplay.PeerID{1, 2, 3}, MaxRollback: 8})
	s2 := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: tx2, Sim: &tsCounterSim{}, Peers: []netplay.PeerID{1, 2, 3}, MaxRollback: 8})
	s3 := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: tx3, Sim: &tsCounterSim{}, Peers: []netplay.PeerID{1, 2, 3}, MaxRollback: 8})

	// Peer 1 injects a forged extreme negative frame advantage (-32767) to Peer 2:
	// SuggestedWait must stay bounded by MaxRollback (8) and never panic on malformed packets.
	forged := []byte{15, 0x80, 0x01, 0} // tag=15, adv=-32767, count=0
	_ = tx1.Send(2, netplay.ChannelReliableOrdered, forged)
	_ = tx1.Send(2, netplay.ChannelReliableOrdered, []byte{15, 0x00}) // truncated tag=15
	hub.Advance(50 * time.Millisecond)
	if err := s2.Poll(); err != nil {
		t.Fatalf("s2.Poll on forged/truncated sync: %v", err)
	}
	if w := s2.SuggestedWait(); w < 0 || w > 8 {
		t.Fatalf("SuggestedWait = %d, want in [0, 8]", w)
	}

	// Step all three peers cleanly.
	const step = time.Second / 60
	for range 30 {
		_ = s1.Step(netplay.InputFrame{Bits: 1})
		_ = s2.Step(netplay.InputFrame{Bits: 2})
		_ = s3.Step(netplay.InputFrame{Bits: 3})
		hub.Advance(step)
	}
	if w := s1.SuggestedWait(); w != 0 {
		t.Fatalf("synchronized 3-peer SuggestedWait = %d, want 0", w)
	}
}
