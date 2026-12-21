package netplay

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

// mockRTCBackend is an in-memory paired RTCPeerConnection + dual RTCDataChannel simulator for deterministic -race testing of WebRTCTransport's signaling state machine, early ICE buffering, dual-channel framing, sequencing, link stats, and RelayFallback on native builds.
type mockRTCBackend struct {
	mu           sync.Mutex
	peer         *mockRTCBackend
	offerer      bool
	cb           rtcCallbacks
	localSDP     string
	remoteSDP    string
	remoteICE    []ICECandidate
	closed       bool
	failICE      bool
	dropUnrelSeq map[uint32]bool
	unrelReorder [][]byte
	delayOpen    bool
}

func newMockRTCBackendPair(failICE bool) (offerBackend, answerBackend func(offerer bool, cb rtcCallbacks) (rtcBackend, error), aRef, bRef **mockRTCBackend) {
	var a, b *mockRTCBackend
	a = &mockRTCBackend{offerer: true, failICE: failICE}
	b = &mockRTCBackend{offerer: false, failICE: failICE}
	a.peer = b
	b.peer = a
	aRef, bRef = &a, &b

	makeA := func(offerer bool, cb rtcCallbacks) (rtcBackend, error) {
		a.mu.Lock()
		a.offerer = offerer
		a.cb = cb
		a.mu.Unlock()
		return a, nil
	}
	makeB := func(offerer bool, cb rtcCallbacks) (rtcBackend, error) {
		b.mu.Lock()
		b.offerer = offerer
		b.cb = cb
		b.mu.Unlock()
		return b, nil
	}
	return makeA, makeB, aRef, bRef
}

func (m *mockRTCBackend) CreateOffer(_ context.Context) (string, error) {
	return "v=0\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\n", nil
}

func (m *mockRTCBackend) CreateAnswer(_ context.Context) (string, error) {
	return "v=0\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\na=setup:active\r\n", nil
}

func (m *mockRTCBackend) SetLocalDescription(_ context.Context, sdpType, sdp string) error {
	m.mu.Lock()
	m.localSDP = sdpType + ":" + sdp
	cb := m.cb
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return ErrClosed
	}
	// Emit two trickle ICE candidates and an end-of-candidates signal.
	if cb.OnLocalCandidate != nil {
		idx := uint16(0)
		cb.OnLocalCandidate(&ICECandidate{
			Candidate:     "candidate:1 1 UDP 2122252543 192.0.2.1 50000 typ host",
			SDPMid:        "0",
			SDPMLineIndex: &idx,
			Type:          CandidateHost,
		})
		cb.OnLocalCandidate(nil)
	}
	return nil
}

func (m *mockRTCBackend) SetRemoteDescription(_ context.Context, sdpType, sdp string) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	m.remoteSDP = sdpType + ":" + sdp
	m.mu.Unlock()
	m.maybeConnect()
	return nil
}

func (m *mockRTCBackend) AddICECandidate(_ context.Context, cand ICECandidate) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	if m.remoteSDP == "" {
		m.mu.Unlock()
		return errors.New("addIceCandidate called before setRemoteDescription")
	}
	m.remoteICE = append(m.remoteICE, cand)
	m.mu.Unlock()
	m.maybeConnect()
	return nil
}

func (m *mockRTCBackend) maybeConnect() {
	m.mu.Lock()
	peer := m.peer
	mReady := m.localSDP != "" && m.remoteSDP != "" && len(m.remoteICE) > 0 && !m.closed
	fail := m.failICE
	delay := m.delayOpen
	cb := m.cb
	m.mu.Unlock()

	if !mReady || peer == nil {
		return
	}
	peer.mu.Lock()
	pReady := peer.localSDP != "" && peer.remoteSDP != "" && len(peer.remoteICE) > 0 && !peer.closed
	peerCB := peer.cb
	peer.mu.Unlock()

	if !pReady {
		return
	}
	if fail {
		go func() {
			if cb.OnICEStateChange != nil {
				cb.OnICEStateChange("failed")
			}
			if peerCB.OnICEStateChange != nil {
				peerCB.OnICEStateChange("failed")
			}
		}()
		return
	}
	if delay {
		return
	}
	go func() {
		if cb.OnChannelOpen != nil {
			cb.OnChannelOpen(true)
			cb.OnChannelOpen(false)
		}
		if peerCB.OnChannelOpen != nil {
			peerCB.OnChannelOpen(true)
			peerCB.OnChannelOpen(false)
		}
	}()
}

func (m *mockRTCBackend) SendReliable(frame []byte) error {
	m.mu.Lock()
	closed := m.closed
	peer := m.peer
	m.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if peer == nil {
		return ErrDisconnected
	}
	peer.mu.Lock()
	peerClosed := peer.closed
	cb := peer.cb
	peer.mu.Unlock()
	if peerClosed {
		return ErrDisconnected
	}
	cp := slices.Clone(frame)
	if cb.OnChannelMessage != nil {
		cb.OnChannelMessage(true, cp)
	}
	return nil
}

func (m *mockRTCBackend) SendUnreliable(frame []byte) error {
	m.mu.Lock()
	closed := m.closed
	peer := m.peer
	m.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if peer == nil {
		return ErrDisconnected
	}
	peer.mu.Lock()
	peerClosed := peer.closed
	cb := peer.cb
	peer.mu.Unlock()
	if peerClosed {
		return ErrDisconnected
	}
	cp := slices.Clone(frame)
	if cb.OnChannelMessage != nil {
		cb.OnChannelMessage(false, cp)
	}
	return nil
}

func (m *mockRTCBackend) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}

func waitWebRTCOpen(t *testing.T, tx *WebRTCTransport, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if tx.State() == ConnOpen {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("WebRTCTransport did not open (state=%v, err=%v)", tx.State(), tx.Err())
}

func TestWebRTCSignalingDualChannelsConformanceAndEarlyICE(t *testing.T) {
	baseGoroutines := runtime.NumGoroutine()
	sigA, sigB := NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	// Pre-inject an early remote ICE candidate into B's signaler BEFORE B even receives the SDP offer, verifying early-candidate buffering until SetRemoteDescription completes!
	earlyIdx := uint16(0)
	if err := sigA.SendSignal(context.Background(), SignalMessage{
		Session: "rtc-room",
		From:    1,
		To:      2,
		Kind:    SignalCandidate,
		Candidate: &ICECandidate{
			Candidate:     "candidate:early 1 UDP 2122252543 192.0.2.99 44444 typ srflx",
			SDPMid:        "0",
			SDPMLineIndex: &earlyIdx,
			Type:          CandidateServerReflexive,
		},
	}); err != nil {
		t.Fatalf("send early candidate: %v", err)
	}

	makeA, makeB, _, bRef := newMockRTCBackendPair(false)
	ctx := context.Background()

	txA, err := startWebRTCTransport(ctx, WebRTCConfig{
		LocalID:      1,
		RemoteID:     2,
		Session:      "rtc-room",
		Signaler:     sigA,
		PingInterval: 15 * time.Millisecond,
		Channels:     ChannelConfig{Lanes: 1},
	}, makeA)
	if err != nil {
		t.Fatalf("startWebRTCTransport A: %v", err)
	}
	defer func() { _ = txA.Close() }()

	txB, err := startWebRTCTransport(ctx, WebRTCConfig{
		LocalID:      2,
		RemoteID:     1,
		Session:      "rtc-room",
		Signaler:     sigB,
		PingInterval: 15 * time.Millisecond,
		Channels:     ChannelConfig{Lanes: 1},
	}, makeB)
	if err != nil {
		t.Fatalf("startWebRTCTransport B: %v", err)
	}
	defer func() { _ = txB.Close() }()

	// Send while ConnConnecting to verify early-frame queuing and flush on open.
	if err := txA.Send(2, ChannelReliableOrdered, []byte("early-queued")); err != nil {
		t.Fatalf("early Send: %v", err)
	}

	waitWebRTCOpen(t, txA, 2*time.Second)
	waitWebRTCOpen(t, txB, 2*time.Second)

	if txA.Path() != PathDirect || txB.Path() != PathDirect {
		t.Fatalf("paths = (%v, %v), want (direct, direct)", txA.Path(), txB.Path())
	}
	if !slices.Equal(txA.Peers(), []PeerID{2}) || !slices.Equal(txB.Peers(), []PeerID{1}) {
		t.Fatalf("peers = (%v, %v), want ([2], [1])", txA.Peers(), txB.Peers())
	}

	// Verify early candidate was buffered and applied after SetRemoteDescription.
	(*bRef).mu.Lock()
	gotEarly := false
	for _, c := range (*bRef).remoteICE {
		if c.Candidate == "candidate:early 1 UDP 2122252543 192.0.2.99 44444 typ srflx" {
			gotEarly = true
		}
	}
	(*bRef).mu.Unlock()
	if !gotEarly {
		t.Fatal("early ICE candidate was not flushed after SetRemoteDescription")
	}

	// Verify early-queued frame arrived in order before subsequent frames.
	if err := txA.Send(2, ChannelReliableOrdered, []byte("rel-2")); err != nil {
		t.Fatalf("Send rel-2: %v", err)
	}
	if err := txA.Send(2, ReliableLane(0), []byte("lane-0")); err != nil {
		t.Fatalf("Send lane-0: %v", err)
	}
	if err := txA.Send(PeerBroadcast, ChannelUnreliable, []byte("unrel-1")); err != nil {
		t.Fatalf("Send unrel-1: %v", err)
	}
	if err := txB.Send(1, ChannelReliableOrdered, []byte("b-to-a")); err != nil {
		t.Fatalf("Send b-to-a: %v", err)
	}

	var gotB []Packet
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && len(gotB) < 4 {
		if p, ok := txB.Recv(); ok {
			gotB = append(gotB, p)
		}
		time.Sleep(time.Millisecond)
	}
	if len(gotB) != 4 {
		t.Fatalf("B got %d packets, want 4", len(gotB))
	}
	if string(gotB[0].Payload) != "early-queued" || gotB[0].Channel != ChannelReliableOrdered {
		t.Fatalf("pkt[0] = %+v, want early-queued", gotB[0])
	}
	if string(gotB[1].Payload) != "rel-2" || gotB[1].Channel != ChannelReliableOrdered {
		t.Fatalf("pkt[1] = %+v, want rel-2", gotB[1])
	}
	if string(gotB[2].Payload) != "lane-0" || gotB[2].Channel != ReliableLane(0) {
		t.Fatalf("pkt[2] = %+v, want lane-0", gotB[2])
	}
	if string(gotB[3].Payload) != "unrel-1" || gotB[3].Channel != ChannelUnreliable {
		t.Fatalf("pkt[3] = %+v, want unrel-1", gotB[3])
	}

	// Verify ChannelUnreliableSequenced drops stale out-of-order packets.
	txB.handleChannelMessage(false, encodeWireFrame(ChannelUnreliableSequenced, 5, []byte("seq-5")))
	txB.handleChannelMessage(false, encodeWireFrame(ChannelUnreliableSequenced, 3, []byte("seq-3-stale")))
	txB.handleChannelMessage(false, encodeWireFrame(ChannelUnreliableSequenced, 6, []byte("seq-6")))
	p5, ok5 := txB.Recv()
	p6, ok6 := txB.Recv()
	if !ok5 || !ok6 || string(p5.Payload) != "seq-5" || string(p6.Payload) != "seq-6" {
		t.Fatalf("sequenced packets = (%q/%v, %q/%v), want seq-5 then seq-6", p5.Payload, ok5, p6.Payload, ok6)
	}

	// Verify B->A delivery.
	pA, okA := txA.Recv()
	if !okA || pA.From != 2 || !bytes.Equal(pA.Payload, []byte("b-to-a")) {
		t.Fatalf("A pkt = (%+v, %v), want b-to-a from 2", pA, okA)
	}

	// Verify channel mismatch rejection (reliable frame on unreliable DC must be ignored, and vice versa).
	txB.handleChannelMessage(false, encodeWireFrame(ChannelReliableOrdered, 99, []byte("forged-rel")))
	txB.handleChannelMessage(true, encodeWireFrame(ChannelUnreliable, 99, []byte("forged-unrel")))
	if _, ok := txB.Recv(); ok {
		t.Fatal("mismatched channel frame should have been ignored")
	}

	// Wait briefly for at least one app ping/pong cycle and verify LinkStats.
	time.Sleep(40 * time.Millisecond)
	stA, ok := txA.LinkStats(2)
	if !ok || stA.PacketsSent == 0 || stA.PacketsRecv == 0 {
		t.Fatalf("A LinkStats = (%+v, %v), want active stats", stA, ok)
	}

	// Error checks: unknown peer, oversized payload, undeclared lane.
	if err := txA.Send(99, ChannelReliableOrdered, []byte("x")); !errors.Is(err, ErrUnknownPeer) {
		t.Fatalf("Send unknown peer = %v, want ErrUnknownPeer", err)
	}
	if err := txA.Send(2, ReliableLane(5), []byte("x")); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("Send undeclared lane = %v, want ErrInvalidPacket", err)
	}
	if err := txA.Send(2, ChannelReliableOrdered, make([]byte, maxWebRTCMessageSize)); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("Send oversized = %v, want ErrPayloadTooLarge", err)
	}

	// Clean Close + ErrClosed + zero goroutine leaks.
	if err := txA.Close(); err != nil {
		t.Fatalf("txA.Close: %v", err)
	}
	if err := txB.Close(); err != nil {
		t.Fatalf("txB.Close: %v", err)
	}
	if err := txA.Send(2, ChannelReliableOrdered, []byte("closed")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Send after Close = %v, want ErrClosed", err)
	}
	_ = sigA.Close()
	_ = sigB.Close()

	waitInternalGoroutines(t, baseGoroutines)
}

func TestWebRTCICEFailureFallsBackToRelay(t *testing.T) {
	baseGoroutines := runtime.NumGoroutine()
	sigA, sigB := NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	hub := NewLoopbackHub(LoopbackConfig{Seed: 7})
	fbA := hub.AddPeer(1)
	fbB := hub.AddPeer(2)

	makeA, makeB, _, _ := newMockRTCBackendPair(true) // failICE = true
	txA, err := startWebRTCTransport(context.Background(), WebRTCConfig{
		LocalID:        1,
		RemoteID:       2,
		Signaler:       sigA,
		ConnectTimeout: time.Second,
		RelayFallback: func(_ context.Context) (Transport, error) {
			return fbA, nil
		},
	}, makeA)
	if err != nil {
		t.Fatalf("startWebRTCTransport A: %v", err)
	}
	defer func() { _ = txA.Close() }()

	txB, err := startWebRTCTransport(context.Background(), WebRTCConfig{
		LocalID:        2,
		RemoteID:       1,
		Signaler:       sigB,
		ConnectTimeout: time.Second,
		RelayFallback: func(_ context.Context) (Transport, error) {
			return fbB, nil
		},
	}, makeB)
	if err != nil {
		t.Fatalf("startWebRTCTransport B: %v", err)
	}
	defer func() { _ = txB.Close() }()

	// Queue a frame before ICE fails; it must flush over the fallback relay transport once fallback opens.
	if err := txA.Send(2, ChannelReliableOrdered, []byte("via-relay-fallback")); err != nil {
		t.Fatalf("early Send: %v", err)
	}

	waitWebRTCOpen(t, txA, 2*time.Second)
	waitWebRTCOpen(t, txB, 2*time.Second)
	if txA.Path() != PathRelay || txB.Path() != PathRelay {
		t.Fatalf("paths = (%v, %v), want (relay, relay)", txA.Path(), txB.Path())
	}

	hub.Advance(time.Millisecond)
	pkt, ok := txB.Recv()
	if !ok || string(pkt.Payload) != "via-relay-fallback" {
		t.Fatalf("fallback pkt = (%+v, %v), want via-relay-fallback", pkt, ok)
	}

	if err := txA.Close(); err != nil {
		t.Fatalf("txA.Close: %v", err)
	}
	if err := txB.Close(); err != nil {
		t.Fatalf("txB.Close: %v", err)
	}
	_ = sigA.Close()
	_ = sigB.Close()
	waitInternalGoroutines(t, baseGoroutines)
}

func TestDialWebRTCNativeFallbackAndUnavailable(t *testing.T) {
	if WebRTCSupported() {
		t.Fatal("WebRTCSupported = true on native build, want false")
	}
	if _, err := DialWebRTC(context.Background(), WebRTCConfig{LocalID: 1, RemoteID: 2}); !errors.Is(err, ErrWebRTCUnavailable) {
		t.Fatalf("DialWebRTC without fallback = %v, want ErrWebRTCUnavailable", err)
	}
	hub := NewLoopbackHub(LoopbackConfig{})
	p1 := hub.AddPeer(1)
	_ = hub.AddPeer(2)
	tx, err := DialWebRTC(context.Background(), WebRTCConfig{
		LocalID:  1,
		RemoteID: 2,
		RelayFallback: func(_ context.Context) (Transport, error) {
			return p1, nil
		},
	})
	if err != nil {
		t.Fatalf("DialWebRTC with fallback: %v", err)
	}
	defer func() { _ = tx.Close() }()
	if tx.Path() != PathRelay || tx.State() != ConnOpen {
		t.Fatalf("path=%v state=%v, want relay/open", tx.Path(), tx.State())
	}
}

type statefulMockRelay struct {
	Transport
	mu    sync.Mutex
	state ConnState
	err   error
}

func (s *statefulMockRelay) State() ConnState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *statefulMockRelay) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func TestWebRTCBackToBackFallbackAndChannelOpenRace(t *testing.T) {
	baseG := runtime.NumGoroutine()
	sigA, sigB := NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	hub := NewLoopbackHub(LoopbackConfig{Seed: 11})
	fb := &statefulMockRelay{Transport: hub.AddPeer(1), state: ConnOpen}
	_ = hub.AddPeer(2)

	makeA, _, aRef, _ := newMockRTCBackendPair(false)
	var fallbackCalls int
	var fbMu sync.Mutex
	fallbackStarted := make(chan struct{})
	releaseFallback := make(chan struct{})

	tx, err := startWebRTCTransport(context.Background(), WebRTCConfig{
		LocalID:        1,
		RemoteID:       2,
		Session:        "race-room",
		Signaler:       sigA,
		ConnectTimeout: 5 * time.Second,
		RelayFallback: func(ctx context.Context) (Transport, error) {
			fbMu.Lock()
			fallbackCalls++
			fbMu.Unlock()
			close(fallbackStarted)
			<-releaseFallback
			return fb, nil
		},
	}, makeA)
	if err != nil {
		t.Fatalf("startWebRTCTransport: %v", err)
	}
	defer func() { _ = tx.Close() }()

	// Trigger back-to-back browser ICE + connectionState "failed" events AND a racing OnChannelOpen while RelayFallback is still in flight.
	(*aRef).mu.Lock()
	cb := (*aRef).cb
	(*aRef).mu.Unlock()
	cb.OnICEStateChange("failed")
	<-fallbackStarted
	cb.OnICEStateChange("failed")
	cb.OnChannelOpen(true)
	cb.OnChannelOpen(false)
	cb.OnChannelMessage(true, encodeWireFrame(ChannelReliableOrdered, 1, []byte("ignored-during-fallback")))
	close(releaseFallback)

	waitWebRTCOpen(t, tx, 2*time.Second)
	if tx.Path() != PathRelay {
		t.Fatalf("Path = %v, want PathRelay", tx.Path())
	}
	fbMu.Lock()
	calls := fallbackCalls
	fbMu.Unlock()
	if calls != 1 {
		t.Fatalf("RelayFallback called %d times, want 1", calls)
	}

	// Verify State() and Err() delegate to the underlying RelayFallback.
	fb.mu.Lock()
	fb.state = ConnDisconnected
	fb.err = ErrDisconnected
	fb.mu.Unlock()
	if tx.State() != ConnDisconnected || !errors.Is(tx.Err(), ErrDisconnected) {
		t.Fatalf("delegated State/Err = (%v, %v), want (ConnDisconnected, ErrDisconnected)", tx.State(), tx.Err())
	}

	_ = tx.Close()
	_ = sigA.Close()
	_ = sigB.Close()
	waitInternalGoroutines(t, baseG)
}

func TestWebRTCCloseCancelsInFlightRelayFallback(t *testing.T) {
	baseG := runtime.NumGoroutine()
	sigA, sigB := NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	makeA, _, aRef, _ := newMockRTCBackendPair(false)
	entered := make(chan struct{})
	canceled := make(chan struct{})

	tx, err := startWebRTCTransport(context.Background(), WebRTCConfig{
		LocalID:        1,
		RemoteID:       2,
		Signaler:       sigA,
		ConnectTimeout: 5 * time.Second,
		RelayFallback: func(ctx context.Context) (Transport, error) {
			close(entered)
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		},
	}, makeA)
	if err != nil {
		t.Fatalf("startWebRTCTransport: %v", err)
	}

	(*aRef).mu.Lock()
	cb := (*aRef).cb
	(*aRef).mu.Unlock()
	cb.OnICEStateChange("failed")
	<-entered

	doneClose := make(chan error, 1)
	go func() { doneClose <- tx.Close() }()

	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel in-flight RelayFallback context")
	}
	select {
	case cerr := <-doneClose:
		if cerr != nil {
			t.Fatalf("Close err = %v", cerr)
		}
	case <-time.After(time.Second):
		t.Fatal("Close hung waiting for canceled RelayFallback")
	}
	_ = sigA.Close()
	_ = sigB.Close()
	waitInternalGoroutines(t, baseG)
}

func TestWebRTCReliableBacklogAndCandidatesDoneAndScopedSession(t *testing.T) {
	sigA, sigB := NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	makeA, makeB, _, bRef := newMockRTCBackendPair(false)
	(*bRef).delayOpen = true

	txA, err := startWebRTCTransport(context.Background(), WebRTCConfig{
		LocalID:  1,
		RemoteID: 2,
		Session:  "scoped-room",
		Signaler: sigA,
	}, makeA)
	if err != nil {
		t.Fatalf("startWebRTCTransport A: %v", err)
	}
	defer func() { _ = txA.Close() }()

	// Fill ConnConnecting pending queue to maxWebRTCPendingFrames.
	for range maxWebRTCPendingFrames {
		if err := txA.Send(2, ChannelReliableOrdered, []byte("m")); err != nil {
			t.Fatalf("Send within pending cap: %v", err)
		}
	}
	// Next reliable send must return ErrReliableBacklog without incrementing seq; unreliable send drops cleanly.
	txA.mu.Lock()
	seqBefore := txA.seq[ChannelReliableOrdered]
	txA.mu.Unlock()
	if err := txA.Send(2, ChannelReliableOrdered, []byte("overflow")); !errors.Is(err, ErrReliableBacklog) {
		t.Fatalf("overflow reliable Send = %v, want ErrReliableBacklog", err)
	}
	txA.mu.Lock()
	seqAfter := txA.seq[ChannelReliableOrdered]
	txA.mu.Unlock()
	if seqAfter != seqBefore {
		t.Fatalf("seq incremented on ErrReliableBacklog: %d -> %d", seqBefore, seqAfter)
	}
	if err := txA.Send(2, ChannelUnreliable, []byte("drop-unrel")); err != nil {
		t.Fatalf("overflow unreliable Send = %v, want nil", err)
	}

	// Send an empty-session offer to B (which expects Session: "scoped-room"): it must be ignored until A's real scoped offer arrives.
	_ = sigA.SendSignal(context.Background(), SignalMessage{
		From: 1,
		To:   2,
		Kind: SignalOffer,
		SDP:  "unscoped-should-be-ignored",
	})
	txB, err := startWebRTCTransport(context.Background(), WebRTCConfig{
		LocalID:  2,
		RemoteID: 1,
		Session:  "scoped-room",
		Signaler: sigB,
	}, makeB)
	if err != nil {
		t.Fatalf("startWebRTCTransport B: %v", err)
	}
	defer func() { _ = txB.Close() }()

	// Wait for B to process A's real scoped offer and SignalCandidatesDone (empty ICECandidate{} forwarded to AddICECandidate).
	deadline := time.Now().Add(2 * time.Second)
	gotEndOfCandidates := false
	for time.Now().Before(deadline) {
		(*bRef).mu.Lock()
		if (*bRef).remoteSDP == "offer:unscoped-should-be-ignored" {
			(*bRef).mu.Unlock()
			t.Fatal("B accepted empty-session SignalOffer despite Session: scoped-room")
		}
		for _, c := range (*bRef).remoteICE {
			if c.Candidate == "" {
				gotEndOfCandidates = true
			}
		}
		(*bRef).mu.Unlock()
		if gotEndOfCandidates {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !gotEndOfCandidates {
		t.Fatal("SignalCandidatesDone did not forward empty end-of-candidates to AddICECandidate")
	}
}

func waitInternalGoroutines(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cur := runtime.NumGoroutine(); cur > baseline+2 {
		t.Fatalf("goroutine leak suspected: baseline=%d current=%d", baseline, cur)
	}
}
