//go:build !js

package netplay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestUDPServerClient60HzReliablePacketRatio(t *testing.T) {
	srv := listenUDPServer(t, Auth{})
	var dataDgrams, totalDgrams atomic.Uint64
	proxy := newUDPTestProxy(t, srv.Addr(), func(fromClient bool, count int, dgram []byte) bool {
		if len(dgram) > 0 {
			switch dgram[0] {
			case udpReliable, udpServerReliable, udpAck, udpServerAck, udpPacked, udpServerPacked:
				totalDgrams.Add(1)
			}
			if dgram[0] == udpReliable || dgram[0] == udpServerReliable || dgram[0] == udpPacked || dgram[0] == udpServerPacked {
				dataDgrams.Add(1)
			}
		}
		return false
	})
	cli, err := DialUDP(proxy.addr(), srv.PublicKey(), []byte("tok"))
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	defer func() { _ = cli.Close() }()

	waitFor(t, "client joined server", func() bool {
		return len(srv.Peers()) == 1
	})
	cliID := srv.Peers()[0]

	const frames = 90 // 1.5s at 60 Hz
	var gotSrv, gotCli int
	ticker := time.NewTicker(time.Second / 60)
	defer ticker.Stop()

	for i := range frames {
		<-ticker.C
		for {
			if _, ok := srv.Recv(); !ok {
				break
			}
			gotSrv++
		}
		for {
			if _, ok := cli.Recv(); !ok {
				break
			}
			gotCli++
		}
		var msg [32]byte
		binary.BigEndian.PutUint32(msg[:4], uint32(i))
		if err := srv.Send(cliID, ChannelReliableOrdered, msg[:]); err != nil {
			t.Fatal(err)
		}
		if err := cli.Send(srv.LocalID(), ChannelReliableOrdered, msg[:]); err != nil {
			t.Fatal(err)
		}
	}
	awaitUDPCheck(t, 3*time.Second, "60 Hz UDP bidirectional stream to drain", func() bool {
		for {
			if _, ok := srv.Recv(); !ok {
				break
			}
			gotSrv++
		}
		for {
			if _, ok := cli.Recv(); !ok {
				break
			}
			gotCli++
		}
		return gotSrv == frames && gotCli == frames
	})

	wire := totalDgrams.Load()
	sentMsgs := uint64(frames * 2)
	ratio := float64(wire) / float64(sentMsgs)
	t.Logf("UDP 60Hz bidirectional: totalWire=%d dataDgrams=%d msgs=%d ratio=%.3f", wire, dataDgrams.Load(), sentMsgs, ratio)
	if !(ratio <= 1.1) {
		t.Fatalf("UDP 60 Hz reliable packet ratio = %.3f (wire=%d msgs=%d), want <= 1.100", ratio, wire, sentMsgs)
	}
	sSt, ok := srv.LinkStats(cliID)
	if !ok || sSt.SendRate <= 0 {
		t.Fatalf("srv.LinkStats = (%+v, %v), want SendRate > 0", sSt, ok)
	}
	cSt, ok := cli.LinkStats(srv.LocalID())
	if !ok || cSt.SendRate <= 0 {
		t.Fatalf("cli.LinkStats = (%+v, %v), want SendRate > 0", cSt, ok)
	}
}

func TestUDPServerClientFastRetransmit(t *testing.T) {
	srv := listenUDPServer(t, Auth{
		Congestion: CongestionConfig{RateMin: 512 << 10, RateMax: 512 << 10, InitialRate: 512 << 10},
	})
	var dropped atomic.Bool
	var seen atomic.Int32
	proxy := newUDPTestProxy(t, srv.Addr(), func(fromClient bool, count int, dgram []byte) bool {
		if fromClient && len(dgram) > 0 && (dgram[0] == udpReliable || dgram[0] == udpPacked) {
			if seen.Add(1) == 2 && dropped.CompareAndSwap(false, true) {
				return true
			}
		}
		return false
	})
	cli, err := DialUDPWith(proxy.addr(), srv.PublicKey(), DialOptions{
		Congestion: CongestionConfig{RateMin: 512 << 10, RateMax: 512 << 10, InitialRate: 512 << 10},
	})
	if err != nil {
		t.Fatalf("DialUDPWith: %v", err)
	}
	defer func() { _ = cli.Close() }()

	// Hold the client's retransmission timeout at its longest, so no segment sent below falls due within the test; only the three later acknowledgements can then resend the dropped one.
	cli.mu.Lock()
	if cli.peer == nil {
		cli.peer = &udpPeerState{}
		cli.peer.initPacer(cli.congestion, cli.channels)
	}
	lane := cli.peer.pacedLane(ChannelReliableOrdered)
	lane.stream.minRTO, lane.stream.rto = reliableMaxRTO, reliableMaxRTO
	cli.mu.Unlock()

	// Send 6 spaced messages so each leaves in its own datagram; datagram #2 is dropped, and #3-#5 trigger its fast retransmit.
	for i := range 6 {
		msg := bytes.Repeat([]byte{byte(i)}, 20)
		if err := cli.Send(srv.LocalID(), ChannelReliableOrdered, msg); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Push every unacknowledged segment's timer out of reach, so a slow run cannot let the timer resend the dropped segment before the acknowledgements do.
	cli.mu.Lock()
	for _, seg := range lane.stream.unacked {
		seg.due = time.Now().Add(time.Hour)
	}
	cli.mu.Unlock()
	var got [][]byte
	awaitUDPCheck(t, 10*time.Second, "fast retransmit recovery of 6 messages", func() bool {
		for {
			pkt, ok := srv.Recv()
			if !ok {
				break
			}
			got = append(got, pkt.Payload)
		}
		return len(got) == 6
	})
	if !dropped.Load() {
		t.Fatal("proxy never saw/dropped reliable datagram #2")
	}
	for i := range 6 {
		if got[i][0] != byte(i) {
			t.Fatalf("got[%d][0] = %d, want %d", i, got[i][0], i)
		}
	}
}

func TestUDPServerClientOverBudgetUnreliableRefuseAndLinkStats(t *testing.T) {
	cong := CongestionConfig{
		RateMin:                 32 << 10,
		RateMax:                 32 << 10,
		InitialRate:             32 << 10,
		MTU:                     512,
		UnreliablePolicy:        UnreliableRefuse,
		MaxUnreliableQueueBytes: 1200,
	}
	srv := listenUDPServer(t, Auth{Channels: ChannelConfig{MTU: 512}, Congestion: cong})
	cli, err := DialUDPWith(srv.Addr().String(), srv.PublicKey(), DialOptions{
		Channels:   ChannelConfig{MTU: 512},
		Congestion: cong,
	})
	if err != nil {
		t.Fatalf("DialUDPWith: %v", err)
	}
	defer func() { _ = cli.Close() }()

	var gotErr error
	for range 20 {
		if err := cli.Send(srv.LocalID(), ChannelUnreliable, make([]byte, 400)); err != nil {
			gotErr = err
			break
		}
	}
	if !errors.Is(gotErr, ErrCongestionBudget) {
		t.Fatalf("over-budget unreliable send = %v, want ErrCongestionBudget", gotErr)
	}
	st, ok := cli.LinkStats(srv.LocalID())
	if !ok || st.SendRate != 32<<10 || st.QueuedBytes == 0 || st.DrainTime == 0 {
		t.Fatalf("cli.LinkStats during queued burst = %+v (ok=%v)", st, ok)
	}
}
