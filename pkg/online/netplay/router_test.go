package netplay_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

const (
	chatSayID   = 3001
	chatEmoteID = 3002
)

type chatSayMsg struct {
	Channel uint16
	Body    []byte
}

func (m *chatSayMsg) AppendWire(dst []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, m.Channel)
	dst = binary.AppendUvarint(dst, uint64(len(m.Body)))
	dst = append(dst, m.Body...)
	return dst
}

func (m *chatSayMsg) DecodeWire(src []byte) (int, error) {
	if len(src) < 2 {
		return 0, wire.ErrShortBuffer
	}
	m.Channel = binary.BigEndian.Uint16(src[:2])
	off := 2
	nlen, vn := binary.Uvarint(src[off:])
	if vn <= 0 {
		return 0, netplay.ErrInvalidPacket
	}
	off += vn
	if uint64(len(src)-off) < nlen {
		return 0, wire.ErrShortBuffer
	}
	if nlen == 0 {
		m.Body = m.Body[:0]
	} else {
		m.Body = append(m.Body[:0], src[off:off+int(nlen)]...)
	}
	off += int(nlen)
	return off, nil
}

type chatEmoteMsg struct {
	Code uint32
}

func (m *chatEmoteMsg) AppendWire(dst []byte) []byte {
	return binary.BigEndian.AppendUint32(dst, m.Code)
}

func (m *chatEmoteMsg) DecodeWire(src []byte) (int, error) {
	if len(src) < 4 {
		return 0, wire.ErrShortBuffer
	}
	m.Code = binary.BigEndian.Uint32(src[:4])
	return 4, nil
}

type routerCounterSim struct {
	total uint64
}

func (s *routerCounterSim) Step(inputs []netplay.InputFrame) {
	for _, in := range inputs {
		s.total += uint64(in.Peer)*31 + in.Bits
	}
}

func (s *routerCounterSim) Save() []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], s.total)
	return b[:]
}

func (s *routerCounterSim) Load(data []byte) error {
	if len(data) < 8 {
		return errors.New("short sim snapshot")
	}
	s.total = binary.BigEndian.Uint64(data[:8])
	return nil
}

func (s *routerCounterSim) Checksum() uint64 {
	return netplay.ChecksumBytes(s.Save())
}

func TestRouterTwoSubViewsAndAppHandlersNoStolenPackets(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverTx := hub.AddPeer(1)
	clientTx := hub.AddPeer(2)

	serverRouter := netplay.NewRouter(serverTx)
	clientRouter := netplay.NewRouter(clientTx)

	// Two Sub views on each peer: Replication + Lockstep, sharing one transport.
	serverWorld := netplay.NewServerWorld(serverRouter.Sub(netplay.KindReplication))
	clientWorld := netplay.NewClientWorld(clientRouter.Sub(netplay.KindReplication), 1)

	simA := &routerCounterSim{}
	simB := &routerCounterSim{}
	lockA := netplay.NewLockstepSession(netplay.LockstepConfig{
		Transport:        serverRouter.Sub(netplay.KindLockstep),
		Sim:              simA,
		Peers:            []netplay.PeerID{1, 2},
		ChecksumInterval: 2,
	})
	lockB := netplay.NewLockstepSession(netplay.LockstepConfig{
		Transport:        clientRouter.Sub(netplay.KindLockstep),
		Sim:              simB,
		Peers:            []netplay.PeerID{1, 2},
		ChecksumInterval: 2,
	})

	// App handlers on the same routers.
	var serverSays []string
	var clientEmotes []uint32
	netplay.Handle(serverRouter, chatSayID, func(from netplay.PeerID, m *chatSayMsg) error {
		if from != 2 {
			t.Errorf("server chatSay from = %d, want 2", from)
		}
		serverSays = append(serverSays, string(m.Body))
		return nil
	})
	netplay.Handle(clientRouter, chatEmoteID, func(from netplay.PeerID, m *chatEmoteMsg) error {
		if from != 1 {
			t.Errorf("client chatEmote from = %d, want 1", from)
		}
		clientEmotes = append(clientEmotes, m.Code)
		return nil
	})

	var spawned []netplay.EntityID
	clientWorld.OnSpawn = func(e netplay.EntityState) {
		spawned = append(spawned, e.ID)
	}
	heroID := serverWorld.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 7, X: 12, Y: 34},
	})

	// Interleave replication snapshots, lockstep inputs, and app messages across 6 ticks.
	for tick := uint32(1); tick <= 6; tick++ {
		if err := serverWorld.Step(tick); err != nil {
			t.Fatalf("serverWorld.Step(%d): %v", tick, err)
		}
		if err := lockA.SubmitInput(netplay.InputFrame{Tick: tick - 1, Peer: 1, Bits: uint64(tick)}); err != nil {
			t.Fatalf("lockA.SubmitInput: %v", err)
		}
		if err := lockB.SubmitInput(netplay.InputFrame{Tick: tick - 1, Peer: 2, Bits: uint64(tick * 10)}); err != nil {
			t.Fatalf("lockB.SubmitInput: %v", err)
		}
		if err := netplay.Send(clientRouter, 1, netplay.ChannelReliableOrdered, chatSayID, &chatSayMsg{
			Channel: uint16(tick),
			Body:    []byte("msg-" + string(rune('0'+tick))),
		}); err != nil {
			t.Fatalf("Send chatSay: %v", err)
		}
		if err := netplay.Send(serverRouter, 2, netplay.ChannelReliableOrdered, chatEmoteID, &chatEmoteMsg{
			Code: 100 + tick,
		}); err != nil {
			t.Fatalf("Send chatEmote: %v", err)
		}

		hub.Advance(16 * time.Millisecond)

		serverRouter.Poll()
		clientRouter.Poll()

		clientWorld.Poll()
		lockA.Poll()
		lockB.Poll()
		_ = lockA.Step()
		_ = lockB.Step()
	}

	if len(spawned) != 1 || spawned[0] != heroID {
		t.Fatalf("clientWorld spawned = %v, want [%d]", spawned, heroID)
	}
	if lockA.Tick() != 6 || lockB.Tick() != 6 {
		t.Fatalf("lockstep ticks = (%d, %d), want (6, 6)", lockA.Tick(), lockB.Tick())
	}
	if simA.total != simB.total || simA.total == 0 {
		t.Fatalf("lockstep sim totals = (%d, %d), want equal non-zero", simA.total, simB.total)
	}
	if len(lockA.Desyncs()) != 0 || len(lockB.Desyncs()) != 0 {
		t.Fatalf("unexpected lockstep desyncs: A=%v B=%v", lockA.Desyncs(), lockB.Desyncs())
	}
	wantSays := []string{"msg-1", "msg-2", "msg-3", "msg-4", "msg-5", "msg-6"}
	if !slices.Equal(serverSays, wantSays) {
		t.Fatalf("serverSays = %v, want %v", serverSays, wantSays)
	}
	wantEmotes := []uint32{101, 102, 103, 104, 105, 106}
	if !slices.Equal(clientEmotes, wantEmotes) {
		t.Fatalf("clientEmotes = %v, want %v", clientEmotes, wantEmotes)
	}
	if st := serverRouter.Stats(); st.UnknownIDs != 0 || st.Malformed != 0 || st.HandlerErrors != 0 {
		t.Fatalf("serverRouter.Stats() = %+v, want zero errors/unknowns", st)
	}
	if st := clientRouter.Stats(); st.UnknownIDs != 0 || st.Malformed != 0 || st.HandlerErrors != 0 {
		t.Fatalf("clientRouter.Stats() = %+v, want zero errors/unknowns", st)
	}
}

func TestRouterMiddlewareOrderAndShortCircuit(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	sender := netplay.NewRouter(hub.AddPeer(1))
	recvTx := hub.AddPeer(2)
	r := netplay.NewRouter(recvTx)

	var trace []string
	sub := r.Sub(netplay.KindReplication)
	netplay.Handle(r, chatEmoteID, func(from netplay.PeerID, m *chatEmoteMsg) error {
		trace = append(trace, "handler")
		return nil
	})

	errDenied := errors.New("denied")
	blockPeer := false

	// Register middleware AFTER Sub and Handle (matching the documented usage order).
	r.Use(func(next netplay.Handler) netplay.Handler {
		return func(id netplay.MessageID, pkt netplay.Packet) error {
			trace = append(trace, "mw1-before")
			if blockPeer {
				trace = append(trace, "mw1-block")
				return errDenied
			}
			err := next(id, pkt)
			trace = append(trace, "mw1-after")
			return err
		}
	})
	r.Use(func(next netplay.Handler) netplay.Handler {
		return func(id netplay.MessageID, pkt netplay.Packet) error {
			trace = append(trace, "mw2-before")
			err := next(id, pkt)
			trace = append(trace, "mw2-after")
			return err
		}
	})

	var observedErr error
	r.SetOnError(func(id netplay.MessageID, pkt netplay.Packet, err error) {
		observedErr = err
	})

	if err := netplay.Send(sender, 2, netplay.ChannelReliableOrdered, chatEmoteID, &chatEmoteMsg{Code: 9}); err != nil {
		t.Fatal(err)
	}
	if got := r.Poll(); got != 1 {
		t.Fatalf("Poll() = %d, want 1", got)
	}
	wantTrace := []string{"mw1-before", "mw2-before", "handler", "mw2-after", "mw1-after"}
	if !slices.Equal(trace, wantTrace) {
		t.Fatalf("middleware trace = %v, want %v", trace, wantTrace)
	}

	// Short-circuit blocks both app handlers and Sub views.
	trace = nil
	blockPeer = true
	if err := netplay.Send(sender, 2, netplay.ChannelReliableOrdered, chatEmoteID, &chatEmoteMsg{Code: 10}); err != nil {
		t.Fatal(err)
	}
	if err := sender.SendRaw(2, netplay.ChannelReliableOrdered, netplay.KindReplication, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if got := r.Poll(); got != 2 {
		t.Fatalf("Poll() = %d, want 2", got)
	}
	if _, ok := sub.Recv(); ok {
		t.Fatal("blocked packet reached SubTransport")
	}
	if !errors.Is(observedErr, errDenied) {
		t.Fatalf("observedErr = %v, want %v", observedErr, errDenied)
	}
	if st := r.Stats(); st.HandlerErrors != 2 {
		t.Fatalf("HandlerErrors = %d, want 2", st.HandlerErrors)
	}
	wantBlocked := []string{"mw1-before", "mw1-block", "mw1-before", "mw1-block"}
	if !slices.Equal(trace, wantBlocked) {
		t.Fatalf("blocked trace = %v, want %v", trace, wantBlocked)
	}
}

func TestRouterUnknownAndMalformedPacketsCountedAndDropped(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	rawSender := hub.AddPeer(1)
	r := netplay.NewRouter(hub.AddPeer(2))

	mwCalls := 0
	handlerCalls := 0
	netplay.Handle(r, chatEmoteID, func(from netplay.PeerID, m *chatEmoteMsg) error {
		handlerCalls++
		return nil
	})
	r.Use(func(next netplay.Handler) netplay.Handler {
		return func(id netplay.MessageID, pkt netplay.Packet) error {
			mwCalls++
			return next(id, pkt)
		}
	})

	// 1. Unknown app ID (3999)
	_ = rawSender.Send(2, netplay.ChannelReliableOrdered, netplay.AppendEnvelope(nil, 3999, []byte("ignored")))
	// 2. Unregistered reserved ID (KindRelay = 5)
	_ = rawSender.Send(2, netplay.ChannelReliableOrdered, netplay.AppendEnvelope(nil, netplay.KindRelay, []byte("ignored")))
	// 3. Empty payload (malformed)
	_ = rawSender.Send(2, netplay.ChannelReliableOrdered, nil)
	// 4. ID 0 (malformed)
	_ = rawSender.Send(2, netplay.ChannelReliableOrdered, []byte{0x00, 0x01})
	// 5. Truncated varint (malformed)
	_ = rawSender.Send(2, netplay.ChannelReliableOrdered, []byte{0x80})
	// 6. Overflow varint (malformed: 11 continuation bytes)
	_ = rawSender.Send(2, netplay.ChannelReliableOrdered, bytes.Repeat([]byte{0x80}, 11))
	// 7. Valid registered message arrives after all the junk — drain must not abort.
	var validPayload []byte
	validPayload = netplay.AppendEnvelope(validPayload, chatEmoteID, (&chatEmoteMsg{Code: 42}).AppendWire(nil))
	_ = rawSender.Send(2, netplay.ChannelReliableOrdered, validPayload)

	if got := r.Poll(); got != 1 {
		t.Fatalf("Poll() = %d, want 1", got)
	}
	if mwCalls != 1 || handlerCalls != 1 {
		t.Fatalf("mwCalls=%d handlerCalls=%d, want 1, 1", mwCalls, handlerCalls)
	}
	st := r.Stats()
	if st.Dispatched != 1 || st.UnknownIDs != 2 || st.Malformed != 4 || st.HandlerErrors != 0 {
		t.Fatalf("Stats() = %+v, want Dispatched=1 UnknownIDs=2 Malformed=4 HandlerErrors=0", st)
	}
}

func TestRouterEnvelopeRoundTrip(t *testing.T) {
	ids := []netplay.MessageID{1, 5, 15, 16, 127, 128, 3001, 1 << 28, math.MaxUint64}
	payload := []byte("hello-wire")
	var buf []byte
	for _, id := range ids {
		buf = netplay.AppendEnvelope(buf[:0], id, payload)
		gotID, gotPayload, err := netplay.DecodeEnvelope(buf)
		if err != nil {
			t.Fatalf("DecodeEnvelope(%d): %v", id, err)
		}
		if gotID != id || !bytes.Equal(gotPayload, payload) {
			t.Fatalf("DecodeEnvelope(%d) = (%d, %q), want (%d, %q)", id, gotID, gotPayload, id, payload)
		}
	}
}

// ringTransport is a zero-allocation in-memory Transport used to assert that
// Router.Poll, Router.Dispatch, Send, and SubTransport.Recv allocate nothing.
type ringTransport struct {
	localID netplay.PeerID
	buf     [16]netplay.Packet
	head    int
	count   int
	lastOut []byte
}

func (rt *ringTransport) push(pkt netplay.Packet) {
	idx := (rt.head + rt.count) % len(rt.buf)
	rt.buf[idx] = pkt
	rt.count++
}

func (rt *ringTransport) Send(_ netplay.PeerID, _ netplay.Channel, payload []byte) error {
	rt.lastOut = append(rt.lastOut[:0], payload...)
	return nil
}

func (rt *ringTransport) Recv() (netplay.Packet, bool) {
	if rt.count == 0 {
		return netplay.Packet{}, false
	}
	pkt := rt.buf[rt.head]
	rt.head = (rt.head + 1) % len(rt.buf)
	rt.count--
	return pkt, true
}

func (rt *ringTransport) LocalID() netplay.PeerID { return rt.localID }
func (rt *ringTransport) Peers() []netplay.PeerID { return nil }
func (rt *ringTransport) Close() error            { return nil }

func TestRouterDispatchZeroAllocs(t *testing.T) {
	tx := &ringTransport{localID: 1, lastOut: make([]byte, 0, 128)}
	r := netplay.NewRouter(tx)

	sub := r.Sub(netplay.KindReplication)
	var lastChan uint16
	var lastBodyLen int
	netplay.Handle(r, chatSayID, func(from netplay.PeerID, m *chatSayMsg) error {
		lastChan = m.Channel
		lastBodyLen = len(m.Body)
		return nil
	})
	var mwCount uint64
	r.Use(func(next netplay.Handler) netplay.Handler {
		return func(id netplay.MessageID, pkt netplay.Packet) error {
			mwCount++
			return next(id, pkt)
		}
	})

	sayFrame := netplay.AppendEnvelope(nil, chatSayID, (&chatSayMsg{
		Channel: 7,
		Body:    []byte("hello world"),
	}).AppendWire(nil))
	repFrame := netplay.AppendEnvelope(nil, netplay.KindReplication, []byte{0x21, 1, 2, 3, 4})
	unknownFrame := netplay.AppendEnvelope(nil, 9999, []byte{1, 2, 3})

	sayPkt := netplay.Packet{From: 2, Channel: netplay.ChannelReliableOrdered, Payload: sayFrame, Seq: 1}
	repRelPkt := netplay.Packet{From: 2, Channel: netplay.ChannelReliableOrdered, Payload: repFrame, Seq: 2}
	repUnrelPkt := netplay.Packet{From: 2, Channel: netplay.ChannelUnreliable, Payload: repFrame, Seq: 3}
	unknownPkt := netplay.Packet{From: 2, Channel: netplay.ChannelUnreliable, Payload: unknownFrame, Seq: 4}

	outMsg := chatSayMsg{Channel: 7, Body: []byte("hello world")}

	// Warm up reusable decoder slices, SubTransport inbox buffers, and Router send buffer.
	for range 4 {
		tx.push(sayPkt)
		tx.push(repRelPkt)
		tx.push(repUnrelPkt)
		tx.push(unknownPkt)
		r.Poll()
		for {
			if _, ok := sub.Recv(); !ok {
				break
			}
		}
		if err := netplay.Send(r, 2, netplay.ChannelReliableOrdered, chatSayID, &outMsg); err != nil {
			t.Fatal(err)
		}
	}

	gamedebug.AssertZeroAllocs(t, 200, func() {
		tx.push(sayPkt)
		tx.push(repRelPkt)
		tx.push(repUnrelPkt)
		tx.push(unknownPkt)
		if got := r.Poll(); got != 3 {
			t.Fatalf("Poll() = %d, want 3", got)
		}
		if _, ok := sub.Recv(); !ok {
			t.Fatal("missing reliable sub packet")
		}
		if _, ok := sub.Recv(); !ok {
			t.Fatal("missing unreliable sub packet")
		}
		if err := netplay.Send(r, 2, netplay.ChannelReliableOrdered, chatSayID, &outMsg); err != nil {
			t.Fatal(err)
		}
	})

	if lastChan != 7 || lastBodyLen != len("hello world") || mwCount == 0 {
		t.Fatalf("unexpected state after zero-alloc test: chan=%d bodyLen=%d mw=%d", lastChan, lastBodyLen, mwCount)
	}
}

func TestRouterSubCloseDoesNotCloseUnderlyingTransport(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txA := hub.AddPeer(1)
	txB := hub.AddPeer(2)

	rA := netplay.NewRouter(txA)
	rB := netplay.NewRouter(txB)

	subRepA := rA.Sub(netplay.KindReplication)
	subLockA := rA.Sub(netplay.KindLockstep)
	subRepB := rB.Sub(netplay.KindReplication)
	subLockB := rB.Sub(netplay.KindLockstep)

	if err := subRepB.Close(); err != nil {
		t.Fatalf("subRepB.Close(): %v", err)
	}
	if err := subRepB.Send(1, netplay.ChannelReliableOrdered, []byte("x")); !errors.Is(err, netplay.ErrClosed) {
		t.Fatalf("closed sub Send = %v, want ErrClosed", err)
	}
	if peers := subRepB.Peers(); peers != nil {
		t.Fatalf("closed sub Peers = %v, want nil", peers)
	}

	// Sending to closed subRepB is dropped as unknown, while subLockB stays alive.
	if err := subRepA.Send(2, netplay.ChannelReliableOrdered, []byte("dropped")); err != nil {
		t.Fatalf("subRepA.Send: %v", err)
	}
	if err := subLockA.Send(2, netplay.ChannelReliableOrdered, []byte("alive")); err != nil {
		t.Fatalf("subLockA.Send: %v", err)
	}

	if got := rB.Poll(); got != 1 {
		t.Fatalf("rB.Poll() = %d, want 1", got)
	}
	if st := rB.Stats(); st.UnknownIDs != 1 {
		t.Fatalf("rB UnknownIDs = %d, want 1", st.UnknownIDs)
	}
	pkt, ok := subLockB.Recv()
	if !ok || string(pkt.Payload) != "alive" {
		t.Fatalf("subLockB.Recv() = (%+v, %v), want payload 'alive'", pkt, ok)
	}
	if _, ok := subRepB.Recv(); ok {
		t.Fatal("closed subRepB unexpectedly received a packet")
	}

	// Closing the Router closes remaining subs and the underlying transport.
	if err := rB.Close(); err != nil {
		t.Fatalf("rB.Close(): %v", err)
	}
	if err := subLockB.Send(1, netplay.ChannelReliableOrdered, []byte("after-close")); !errors.Is(err, netplay.ErrClosed) {
		t.Fatalf("subLockB.Send after Router.Close = %v, want ErrClosed", err)
	}
}

func TestRouterSubSendManyAndInboxLimits(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	r1 := netplay.NewRouter(hub.AddPeer(1))
	r2 := netplay.NewRouter(hub.AddPeer(2))
	r3 := netplay.NewRouter(hub.AddPeer(3))

	sub1 := r1.Sub(netplay.KindReplication)
	sub2 := r2.Sub(netplay.KindReplication)
	sub3 := r3.Sub(netplay.KindReplication)
	sub2.SetInboxLimits(netplay.InboxLimits{Unreliable: 1})

	failed, err := netplay.SendMany(sub1, []netplay.PeerID{2, 3, 99}, netplay.ChannelUnreliable, []byte("snap-1"))
	if !errors.Is(err, netplay.ErrUnknownPeer) || !slices.Equal(failed, []netplay.PeerID{99}) {
		t.Fatalf("SendMany = (%v, %v), want ([99], ErrUnknownPeer)", failed, err)
	}
	_ = sub1.Send(2, netplay.ChannelUnreliable, []byte("snap-2"))

	r2.Poll()
	r3.Poll()

	if st := sub2.InboxStats(); st.UnreliableDropped != 1 || st.Unreliable != 1 {
		t.Fatalf("sub2.InboxStats() = %+v, want Unreliable=1 UnreliableDropped=1", st)
	}
	p2, ok := sub2.Recv()
	if !ok || string(p2.Payload) != "snap-2" {
		t.Fatalf("sub2.Recv() = (%+v, %v), want snap-2", p2, ok)
	}
	p3, ok := sub3.Recv()
	if !ok || string(p3.Payload) != "snap-1" {
		t.Fatalf("sub3.Recv() = (%+v, %v), want snap-1", p3, ok)
	}
}

func TestRouterTrailingBytesAndRegistrationGuards(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	rawTx := hub.AddPeer(1)
	r := netplay.NewRouter(hub.AddPeer(2))

	called := false
	netplay.Handle(r, chatEmoteID, func(from netplay.PeerID, m *chatEmoteMsg) error {
		called = true
		return nil
	})

	// 4 bytes for uint32 + 1 extra trailing byte -> must fail with ErrInvalidPacket.
	bad := netplay.AppendEnvelope(nil, chatEmoteID, []byte{0, 0, 0, 1, 0xff})
	_ = rawTx.Send(2, netplay.ChannelReliableOrdered, bad)
	r.Poll()
	if called {
		t.Fatal("handler ran on payload with trailing bytes")
	}
	if st := r.Stats(); st.HandlerErrors != 1 {
		t.Fatalf("HandlerErrors = %d, want 1", st.HandlerErrors)
	}

	assertPanic := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s: expected panic, did not panic", name)
			}
		}()
		fn()
	}

	assertPanic("Sub(0)", func() { r.Sub(0) })
	assertPanic("Handle reserved ID", func() {
		netplay.Handle(r, netplay.KindReplication, func(netplay.PeerID, *chatEmoteMsg) error { return nil })
	})
	assertPanic("HandleRaw reserved ID", func() {
		r.HandleRaw(15, func(netplay.MessageID, netplay.Packet) error { return nil })
	})
	assertPanic("duplicate Handle", func() {
		netplay.Handle(r, chatEmoteID, func(netplay.PeerID, *chatEmoteMsg) error { return nil })
	})
	assertPanic("duplicate Sub over Handle", func() { r.Sub(chatEmoteID) })
	assertPanic("nil Use middleware", func() { r.Use(nil) })
	assertPanic("nil Handle fn", func() {
		netplay.Handle[chatEmoteMsg](r, 3099, nil)
	})
}

func TestRouterGeneratedWireCodecIntegration(t *testing.T) {
	// Verify wire-generated types (which implement AppendWire/DecodeWire) work directly with netplay.Handle and netplay.Send.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	rA := netplay.NewRouter(hub.AddPeer(1))
	rB := netplay.NewRouter(hub.AddPeer(2))

	const customID = 4001
	var got wire.InputFrame
	netplay.Handle(rB, customID, func(from netplay.PeerID, m *wire.InputFrame) error {
		got = *m
		return nil
	})
	want := wire.InputFrame{Tick: 123, Peer: 1, Bits: 0xdeadbeef}
	if err := netplay.Send(rA, 2, netplay.ChannelReliableOrdered, customID, &want); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if n := rB.Poll(); n != 1 {
		t.Fatalf("Poll() = %d, want 1", n)
	}
	if got != want {
		t.Fatalf("decoded = %+v, want %+v", got, want)
	}
}

func TestRouterClosedLifecycle(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txA := hub.AddPeer(1)
	txB := hub.AddPeer(2)
	rA := netplay.NewRouter(txA)
	rB := netplay.NewRouter(txB)

	calls := 0
	netplay.Handle(rB, chatEmoteID, func(from netplay.PeerID, m *chatEmoteMsg) error {
		calls++
		// Close the router mid-Poll on the first packet.
		return rB.Close()
	})

	for i := uint32(1); i <= 3; i++ {
		if err := netplay.Send(rA, 2, netplay.ChannelReliableOrdered, chatEmoteID, &chatEmoteMsg{Code: i}); err != nil {
			t.Fatalf("Send %d: %v", i, err)
		}
	}

	if got := rB.Poll(); got != 1 {
		t.Fatalf("Poll() = %d, want 1 (should stop after handler closes router)", got)
	}
	if calls != 1 {
		t.Fatalf("handler calls = %d, want 1", calls)
	}
	// Polling again after Close must not drain or count remaining packets as unknown/malformed.
	if got := rB.Poll(); got != 0 {
		t.Fatalf("Poll() after Close = %d, want 0", got)
	}

	// Registering a new handler after Close must stay closed.
	afterCloseCalled := false
	rB.HandleRaw(3999, func(netplay.MessageID, netplay.Packet) error {
		afterCloseCalled = true
		return nil
	})

	validPkt := netplay.Packet{
		From:    1,
		Channel: netplay.ChannelReliableOrdered,
		Payload: netplay.AppendEnvelope(nil, 3999, []byte("late")),
	}
	if err := rB.Dispatch(validPkt); !errors.Is(err, netplay.ErrClosed) {
		t.Fatalf("Dispatch(valid) after Close = %v, want ErrClosed", err)
	}
	if afterCloseCalled {
		t.Fatal("handler registered after Close ran on Dispatch")
	}
	if err := rB.Dispatch(netplay.Packet{From: 1, Payload: nil}); !errors.Is(err, netplay.ErrClosed) {
		t.Fatalf("Dispatch(malformed) after Close = %v, want ErrClosed", err)
	}
	if st := rB.Stats(); st.UnknownIDs != 0 || st.Malformed != 0 || st.Dispatched != 1 {
		t.Fatalf("Stats() after Close = %+v, want Dispatched=1 UnknownIDs=0 Malformed=0", st)
	}
}

func TestRouterConcurrentDispatchRaceFree(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	r := netplay.NewRouter(hub.AddPeer(1))
	_ = hub.AddPeer(2)

	var handled atomic.Uint64
	var mismatch atomic.Uint64
	netplay.Handle(r, chatSayID, func(from netplay.PeerID, m *chatSayMsg) error {
		if uint64(m.Channel) != uint64(from) || len(m.Body) != int(from) {
			mismatch.Add(1)
		}
		handled.Add(1)
		return nil
	})
	sub := r.Sub(netplay.KindReplication)

	const workers = 6
	const iters = 100
	var wg sync.WaitGroup
	for w := 1; w <= workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := netplay.AppendEnvelope(nil, chatSayID, (&chatSayMsg{
				Channel: uint16(w),
				Body:    bytes.Repeat([]byte{byte('a' + w)}, w),
			}).AppendWire(nil))
			subPayload := netplay.AppendEnvelope(nil, netplay.KindReplication, []byte{byte(w)})
			for range iters {
				if err := r.Dispatch(netplay.Packet{
					From:    netplay.PeerID(w),
					Channel: netplay.ChannelReliableOrdered,
					Payload: payload,
				}); err != nil {
					t.Errorf("Dispatch chatSay: %v", err)
				}
				if err := r.Dispatch(netplay.Packet{
					From:    netplay.PeerID(w),
					Channel: netplay.ChannelUnreliable,
					Payload: subPayload,
				}); err != nil {
					t.Errorf("Dispatch sub: %v", err)
				}
				_ = r.Stats()
				_ = netplay.Send(r, 2, netplay.ChannelReliableOrdered, chatEmoteID, &chatEmoteMsg{Code: uint32(w)})
			}
		}()
	}
	wg.Wait()

	if got := handled.Load(); got != workers*iters {
		t.Fatalf("handled = %d, want %d", got, workers*iters)
	}
	if mismatch.Load() != 0 {
		t.Fatalf("detected %d corrupted concurrent decodes", mismatch.Load())
	}
	subCount := 0
	for {
		if _, ok := sub.Recv(); !ok {
			break
		}
		subCount++
	}
	if subCount == 0 {
		t.Fatal("expected packets queued in SubTransport")
	}
}

type panickingEncoder struct{}

func (p *panickingEncoder) AppendWire(_ []byte) []byte {
	panic("boom")
}

func TestRouterSendPanicUnlocks(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	rA := netplay.NewRouter(hub.AddPeer(1))
	_ = hub.AddPeer(2)

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic from panickingEncoder")
			}
		}()
		_ = netplay.Send(rA, 2, netplay.ChannelReliableOrdered, chatEmoteID, &panickingEncoder{})
	}()

	// Subsequent Send must not deadlock.
	if err := netplay.Send(rA, 2, netplay.ChannelReliableOrdered, chatEmoteID, &chatEmoteMsg{Code: 7}); err != nil {
		t.Fatalf("Send after panic failed: %v", err)
	}
}
