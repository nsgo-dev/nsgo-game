package netplay_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestSignalCodecStrictRoundTripAndValidation(t *testing.T) {
	idx := uint16(0)
	samples := []netplay.SignalMessage{
		{
			Session: "room-42",
			From:    1,
			To:      2,
			Kind:    netplay.SignalOffer,
			SDP:     "v=0\r\no=- 1 2 IN IP4 127.0.0.1\r\n",
		},
		{
			From: 2,
			To:   1,
			Kind: netplay.SignalAnswer,
			SDP:  "v=0\r\no=- 3 4 IN IP4 127.0.0.1\r\n",
		},
		{
			From: 1,
			To:   2,
			Kind: netplay.SignalCandidate,
			Candidate: &netplay.ICECandidate{
				Candidate:     "candidate:1 1 UDP 2122252543 192.0.2.1 54321 typ srflx",
				SDPMid:        "0",
				SDPMLineIndex: &idx,
				Type:          netplay.CandidateServerReflexive,
				Addr:          "192.0.2.1:54321",
				Priority:      100,
			},
		},
		{
			From: 1,
			To:   2,
			Kind: netplay.SignalCandidatesDone,
		},
		{
			From: 1,
			To:   2,
			Kind: netplay.SignalBye,
		},
	}

	for _, in := range samples {
		raw, err := netplay.EncodeSignal(in)
		if err != nil {
			t.Fatalf("EncodeSignal(%s): %v", in.Kind, err)
		}
		got, err := netplay.DecodeSignal(raw)
		if err != nil {
			t.Fatalf("DecodeSignal(%s): %v", in.Kind, err)
		}
		if got.Version != netplay.SignalVersion || got.Kind != in.Kind || got.From != in.From || got.To != in.To || got.SDP != in.SDP {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", got, in)
		}
	}

	badPayloads := []string{
		``,
		`{"v":2,"from":1,"to":2,"kind":"bye"}`,
		`{"v":1,"from":1,"to":2,"kind":"bye","extra":true}`,
		`{"v":1,"from":1,"to":2,"kind":"bye"}{"v":1}`,
		`{"v":1,"from":1,"to":2,"kind":"offer"}`,
		`{"v":1,"from":1,"to":2,"kind":"candidate"}`,
		`{"v":1,"from":1,"to":2,"kind":"candidate","candidate":{"addr":"1.2.3.4:5","type":"bogus"}}`,
		`{"v":1,"from":1,"to":2,"kind":"candidate","candidate":{"addr":"not-an-addr"}}`,
		`{"v":1,"from":1,"to":2,"kind":"candidate","candidate":{"addr":"192.0.2.1:0"}}`,
		`{"v":1,"from":1,"to":2,"kind":"unknown"}`,
	}
	for _, raw := range badPayloads {
		if _, err := netplay.DecodeSignal([]byte(raw)); !errors.Is(err, netplay.ErrInvalidSignal) {
			t.Fatalf("DecodeSignal(%q) err = %v, want ErrInvalidSignal", raw, err)
		}
	}
}

func TestTransportSignalerOverRouterSubView(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Seed: 1})
	txA := hub.AddPeer(1)
	txB := hub.AddPeer(2)

	rA := netplay.NewRouter(txA)
	rB := netplay.NewRouter(txB)
	subA := rA.Sub(netplay.KindSignaling)
	subB := rB.Sub(netplay.KindSignaling)

	sigA, err := netplay.NewTransportSignaler(subA, netplay.TransportSignalerConfig{
		RemotePeer:   2,
		Session:      "match-7",
		PollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewTransportSignaler A: %v", err)
	}
	defer func() { _ = sigA.Close() }()

	sigB, err := netplay.NewTransportSignaler(subB, netplay.TransportSignalerConfig{
		RemotePeer:   1,
		Session:      "match-7",
		PollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewTransportSignaler B: %v", err)
	}
	defer func() { _ = sigB.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := sigA.SendSignal(ctx, netplay.SignalMessage{
		From: 1,
		To:   2,
		Kind: netplay.SignalOffer,
		SDP:  "offer-sdp",
	}); err != nil {
		t.Fatalf("SendSignal: %v", err)
	}

	// Pump routers once so the message moves through LoopbackHub + Router.Sub(KindSignaling).
	hub.Advance(time.Millisecond)
	rA.Poll()
	rB.Poll()

	got, err := sigB.RecvSignal(ctx)
	if err != nil {
		t.Fatalf("RecvSignal: %v", err)
	}
	if got.Kind != netplay.SignalOffer || got.SDP != "offer-sdp" || got.Session != "match-7" {
		t.Fatalf("got %+v, want offer-sdp in match-7", got)
	}
}

type statefulSignalStubTx struct {
	netplay.Transport
	mu    sync.Mutex
	state netplay.ConnState
	err   error
}

func (s *statefulSignalStubTx) State() netplay.ConnState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *statefulSignalStubTx) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func TestTransportSignalerRejectsSpoofingSupportsForwarderAndExitsOnClose(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Seed: 2})
	tx1 := hub.AddPeer(1)
	tx2 := hub.AddPeer(2)
	tx3 := hub.AddPeer(3) // attacker attempting to spoof peer 2

	sig1, err := netplay.NewTransportSignaler(tx1, netplay.TransportSignalerConfig{
		RemotePeer:   2,
		Session:      "room-1",
		PollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewTransportSignaler: %v", err)
	}
	defer func() { _ = sig1.Close() }()

	// Peer 3 sends a forged SignalMessage claiming From: 2.
	forged, _ := netplay.EncodeSignal(netplay.SignalMessage{
		Session: "room-1",
		From:    2,
		To:      1,
		Kind:    netplay.SignalOffer,
		SDP:     "spoofed-sdp",
	})
	_ = tx3.Send(1, netplay.ChannelReliableOrdered, forged)

	// Legitimate peer 2 sends its offer.
	legit, _ := netplay.EncodeSignal(netplay.SignalMessage{
		Session: "room-1",
		From:    2,
		To:      1,
		Kind:    netplay.SignalOffer,
		SDP:     "real-sdp",
	})
	_ = tx2.Send(1, netplay.ChannelReliableOrdered, legit)
	hub.Advance(time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := sig1.RecvSignal(ctx)
	if err != nil {
		t.Fatalf("RecvSignal: %v", err)
	}
	if got.SDP != "real-sdp" {
		t.Fatalf("got SDP %q, want real-sdp (spoofed packet from peer 3 must be dropped)", got.SDP)
	}

	// ForwarderPeer mode accepts messages forwarded by trusted server peer 3 on behalf of peer 2.
	sigFwd, err := netplay.NewTransportSignaler(tx1, netplay.TransportSignalerConfig{
		RemotePeer:    2,
		ForwarderPeer: 3,
		Session:       "room-1",
		PollInterval:  time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewTransportSignaler forwarder: %v", err)
	}
	defer func() { _ = sigFwd.Close() }()
	_ = tx3.Send(1, netplay.ChannelReliableOrdered, legit)
	hub.Advance(time.Millisecond)
	gotFwd, err := sigFwd.RecvSignal(ctx)
	if err != nil || gotFwd.SDP != "real-sdp" {
		t.Fatalf("forwarded RecvSignal = (%+v, %v), want real-sdp", gotFwd, err)
	}

	// Disconnected underlying transport exits RecvSignal immediately rather than spinning until ctx expires.
	stub := &statefulSignalStubTx{Transport: tx1, state: netplay.ConnDisconnected, err: netplay.ErrDisconnected}
	sigClosed, err := netplay.NewTransportSignaler(stub, netplay.TransportSignalerConfig{
		RemotePeer:   2,
		PollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewTransportSignaler stub: %v", err)
	}
	defer func() { _ = sigClosed.Close() }()

	longCtx, longCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer longCancel()
	start := time.Now()
	if _, err := sigClosed.RecvSignal(longCtx); !errors.Is(err, netplay.ErrDisconnected) {
		t.Fatalf("RecvSignal on disconnected tx = %v, want ErrDisconnected", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("RecvSignal spun for %v on disconnected transport", elapsed)
	}
}

type fakeRealtimeSender struct {
	mu      sync.Mutex
	onSend  func(msgType string, raw []byte)
	msgType string
}

func (f *fakeRealtimeSender) Send(msgType string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.msgType = msgType
	cb := f.onSend
	f.mu.Unlock()
	if cb != nil {
		cb(msgType, raw)
	}
	return nil
}

func TestRealtimeSignalerBridge(t *testing.T) {
	senderA := &fakeRealtimeSender{}
	senderB := &fakeRealtimeSender{}

	sigA, err := netplay.NewRealtimeSignaler(netplay.RealtimeSignalerConfig{
		Sender:  senderA,
		Target:  "acct-b",
		Session: "party-9",
	})
	if err != nil {
		t.Fatalf("NewRealtimeSignaler A: %v", err)
	}
	defer func() { _ = sigA.Close() }()

	sigB, err := netplay.NewRealtimeSignaler(netplay.RealtimeSignalerConfig{
		Sender:  senderB,
		Target:  "acct-a",
		Session: "party-9",
	})
	if err != nil {
		t.Fatalf("NewRealtimeSignaler B: %v", err)
	}
	defer func() { _ = sigB.Close() }()

	// Simulate the realtime server forwarding outbound envelopes to the peer's notification callback.
	senderA.onSend = func(_ string, raw []byte) { _ = sigB.Push(raw) }
	senderB.onSend = func(_ string, raw []byte) { _ = sigA.Push(raw) }

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	// Push an unrelated session signal first — it must be ignored.
	otherRaw, _ := netplay.EncodeSignal(netplay.SignalMessage{
		Session: "other-party",
		From:    1,
		To:      2,
		Kind:    netplay.SignalBye,
	})
	if err := sigB.Push(otherRaw); err != nil {
		t.Fatalf("Push unrelated session: %v", err)
	}

	if err := sigA.SendSignal(ctx, netplay.SignalMessage{
		From: 1,
		To:   2,
		Kind: netplay.SignalCandidate,
		Candidate: &netplay.ICECandidate{
			Addr: "203.0.113.5:4000",
			Type: netplay.CandidateServerReflexive,
		},
	}); err != nil {
		t.Fatalf("SendSignal: %v", err)
	}
	if senderA.msgType != netplay.RealtimeSignalType {
		t.Fatalf("realtime msgType = %q, want %q", senderA.msgType, netplay.RealtimeSignalType)
	}

	got, err := sigB.RecvSignal(ctx)
	if err != nil {
		t.Fatalf("RecvSignal: %v", err)
	}
	if got.Kind != netplay.SignalCandidate || got.Candidate == nil || got.Candidate.Addr != "203.0.113.5:4000" {
		t.Fatalf("got %+v, want candidate 203.0.113.5:4000", got)
	}
}
