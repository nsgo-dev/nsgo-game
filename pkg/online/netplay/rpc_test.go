package netplay_test

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
)

const (
	shopBuyID  netplay.MessageID = 3101
	shopPingID netplay.MessageID = 3102
	shopFailID netplay.MessageID = 3103

	codeInsufficientFunds netplay.Code = netplay.CodeCustomMin + 1
)

type shopBuyReq struct {
	Item uint32
	Qty  uint16
}

func (m *shopBuyReq) AppendWire(dst []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, m.Item)
	dst = binary.BigEndian.AppendUint16(dst, m.Qty)
	return dst
}

func (m *shopBuyReq) DecodeWire(src []byte) (int, error) {
	if len(src) < 6 {
		return 0, wire.ErrShortBuffer
	}
	m.Item = binary.BigEndian.Uint32(src[:4])
	m.Qty = binary.BigEndian.Uint16(src[4:6])
	return 6, nil
}

type shopBuyRes struct {
	Receipt uint64
	Balance uint32
}

func (m *shopBuyRes) AppendWire(dst []byte) []byte {
	dst = binary.BigEndian.AppendUint64(dst, m.Receipt)
	dst = binary.BigEndian.AppendUint32(dst, m.Balance)
	return dst
}

func (m *shopBuyRes) DecodeWire(src []byte) (int, error) {
	if len(src) < 12 {
		return 0, wire.ErrShortBuffer
	}
	m.Receipt = binary.BigEndian.Uint64(src[:8])
	m.Balance = binary.BigEndian.Uint32(src[8:12])
	return 12, nil
}

// rpcFaultTransport wraps a Transport to deterministically drop selected sends
// or simulate ErrDisconnected while keeping the underlying LoopbackTransport intact.
type rpcFaultTransport struct {
	inner        netplay.Transport
	mu           sync.Mutex
	disconnected bool
	dropNext     int
	dropped      int
	state        netplay.ConnState
	resumed      bool
}

func (f *rpcFaultTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	f.mu.Lock()
	if f.disconnected {
		f.mu.Unlock()
		return netplay.ErrDisconnected
	}
	if f.dropNext > 0 {
		f.dropNext--
		f.dropped++
		f.mu.Unlock()
		return nil
	}
	f.mu.Unlock()
	return f.inner.Send(to, ch, payload)
}

func (f *rpcFaultTransport) Recv() (netplay.Packet, bool) { return f.inner.Recv() }
func (f *rpcFaultTransport) LocalID() netplay.PeerID      { return f.inner.LocalID() }
func (f *rpcFaultTransport) Peers() []netplay.PeerID      { return f.inner.Peers() }
func (f *rpcFaultTransport) Close() error                 { return f.inner.Close() }

func (f *rpcFaultTransport) State() netplay.ConnState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *rpcFaultTransport) Resumed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.resumed
}

func TestRPCWireRoundTripAndMalformed(t *testing.T) {
	reqPayload := netplay.AppendRPCRequest(nil, shopBuyID, 42, []byte("req-body"))
	method, reqID, body, err := netplay.DecodeRPCRequest(reqPayload)
	if err != nil {
		t.Fatalf("DecodeRPCRequest: %v", err)
	}
	if method != shopBuyID || reqID != 42 || string(body) != "req-body" {
		t.Fatalf("DecodeRPCRequest = (%d, %d, %q), want (%d, 42, req-body)", method, reqID, body, shopBuyID)
	}

	// Malformed requests: empty, reserved method ID, zero request ID, truncated/overflowing varints.
	overflowVarint := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x02}
	badReqs := [][]byte{
		nil,
		{0x00, 0x01},
		netplay.AppendRPCRequest(nil, netplay.KindReplication, 1, nil),
		netplay.AppendRPCRequest(nil, netplay.ReservedMessageIDMax, 1, nil),
		netplay.AppendRPCRequest(nil, shopBuyID, 0, nil),
		{0x80},
		binary.AppendUvarint(nil, uint64(shopBuyID)),
		overflowVarint,
		append(binary.AppendUvarint(nil, uint64(shopBuyID)), overflowVarint...),
	}
	for i, bad := range badReqs {
		if _, _, _, err := netplay.DecodeRPCRequest(bad); !errors.Is(err, netplay.ErrInvalidPacket) {
			t.Errorf("badReqs[%d]: err = %v, want ErrInvalidPacket", i, err)
		}
	}

	// Response round-trip including custom code and UTF-8 message truncation.
	longMsg := strings.Repeat("界", 500) // 1500 bytes (> MaxStatusMessageBytes=1024)
	respPayload := netplay.AppendRPCResponse(nil, 99, codeInsufficientFunds, longMsg, []byte("ok-body"))
	gotReqID, gotCode, gotMsg, gotBody, err := netplay.DecodeRPCResponse(respPayload)
	if err != nil {
		t.Fatalf("DecodeRPCResponse: %v", err)
	}
	if gotReqID != 99 || gotCode != codeInsufficientFunds || string(gotBody) != "ok-body" {
		t.Fatalf("DecodeRPCResponse = (%d, %v, %q), want (99, %v, ok-body)", gotReqID, gotCode, gotBody, codeInsufficientFunds)
	}
	if len(gotMsg) > netplay.MaxStatusMessageBytes || !utf8.ValidString(gotMsg) {
		t.Fatalf("truncated message invalid: len=%d validUTF8=%v", len(gotMsg), utf8.ValidString(gotMsg))
	}

	// Malformed responses: empty, zero reqID, code > uint16, msgLen > MaxStatusMessageBytes, short msg.
	var badCode []byte
	badCode = binary.AppendUvarint(badCode, 1)
	badCode = binary.AppendUvarint(badCode, 70000)
	badCode = binary.AppendUvarint(badCode, 0)

	var badMsgLen []byte
	badMsgLen = binary.AppendUvarint(badMsgLen, 1)
	badMsgLen = binary.AppendUvarint(badMsgLen, uint64(netplay.CodeInternal))
	badMsgLen = binary.AppendUvarint(badMsgLen, netplay.MaxStatusMessageBytes+1)

	var shortMsg []byte
	shortMsg = binary.AppendUvarint(shortMsg, 1)
	shortMsg = binary.AppendUvarint(shortMsg, uint64(netplay.CodeNotFound))
	shortMsg = binary.AppendUvarint(shortMsg, 10)
	shortMsg = append(shortMsg, "abc"...)

	badResps := [][]byte{
		nil,
		netplay.AppendRPCResponse(nil, 0, netplay.CodeOK, "", nil),
		badCode,
		badMsgLen,
		shortMsg,
		overflowVarint,
		append(binary.AppendUvarint(nil, 1), overflowVarint...),
		append(binary.AppendUvarint(binary.AppendUvarint(nil, 1), uint64(netplay.CodeOK)), overflowVarint...),
	}
	for i, bad := range badResps {
		if _, _, _, _, err := netplay.DecodeRPCResponse(bad); !errors.Is(err, netplay.ErrInvalidPacket) {
			t.Errorf("badResps[%d]: err = %v, want ErrInvalidPacket", i, err)
		}
	}
}

func TestRPCSuccessAndGeneratedWireTypes(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	server := netplay.NewRouter(hub.AddPeer(1))
	client := netplay.NewRouter(hub.AddPeer(2))

	var receipts uint64
	netplay.Serve(server, shopBuyID, func(from netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		if from != 2 {
			t.Errorf("from = %d, want 2", from)
		}
		receipts++
		return &shopBuyRes{
			Receipt: receipts,
			Balance: 1000 - req.Item*uint32(req.Qty),
		}, nil
	})
	// Also test with generated wire types (wire.InputFrame).
	netplay.Serve(server, shopPingID, func(from netplay.PeerID, req *wire.InputFrame) (*wire.InputFrame, error) {
		return &wire.InputFrame{Tick: req.Tick + 1, Peer: uint32(from), Bits: req.Bits ^ 0xff}, nil
	})

	var gotBuy *shopBuyRes
	var buyDone bool
	netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: 7, Qty: 3}, netplay.CallOptions{Timeout: 5 * time.Second},
		func(res *shopBuyRes, err error) {
			buyDone = true
			if err != nil {
				t.Errorf("Buy err = %v", err)
			}
			gotBuy = res
		})

	var gotPing *wire.InputFrame
	netplay.Call(client, 1, shopPingID, &wire.InputFrame{Tick: 10, Peer: 2, Bits: 0x0f}, netplay.CallOptions{},
		func(res *wire.InputFrame, err error) {
			if err != nil {
				t.Errorf("Ping err = %v", err)
			}
			gotPing = res
		})

	// Done must never fire synchronously inside Call.
	if buyDone {
		t.Fatal("done callback ran synchronously inside Call")
	}

	server.Poll()
	client.Poll()

	if !buyDone || gotBuy == nil || gotBuy.Receipt != 1 || gotBuy.Balance != 979 {
		t.Fatalf("Buy result = %+v (done=%v), want Receipt=1 Balance=979", gotBuy, buyDone)
	}
	if gotPing == nil || gotPing.Tick != 11 || gotPing.Peer != 2 || gotPing.Bits != 0xf0 {
		t.Fatalf("Ping result = %+v, want Tick=11 Peer=2 Bits=0xf0", gotPing)
	}
	if st := server.RPCStats(); st.RequestsHandled != 2 || st.CacheHits != 0 || st.CachedEntries != 2 {
		t.Fatalf("server.RPCStats() = %+v, want RequestsHandled=2 CacheHits=0 CachedEntries=2", st)
	}
	if st := client.RPCStats(); st.CallsSent != 2 || st.PendingCalls != 0 {
		t.Fatalf("client.RPCStats() = %+v, want CallsSent=2 PendingCalls=0", st)
	}
}

func TestRPCStatusErrorsAndInternalHiding(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	server := netplay.NewRouter(hub.AddPeer(1))
	client := netplay.NewRouter(hub.AddPeer(2))

	var serverObservedErr error
	server.SetOnError(func(id netplay.MessageID, _ netplay.Packet, err error) {
		if id == netplay.KindRPCRequest {
			serverObservedErr = err
		}
	})

	netplay.Serve(server, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		switch req.Item {
		case 1:
			return nil, netplay.StatusError(netplay.CodeNotFound, "item 1 not sold")
		case 2:
			return nil, &netplay.Status{Code: codeInsufficientFunds, Message: "need 50 gold"}
		case 3:
			// Plain server error must map to CodeInternal with an empty message.
			return nil, errors.New("sql: duplicate key violation in table ledger_prod")
		case 4:
			// Returning a nil response with nil error must encode a valid zero response.
			return nil, nil
		default:
			return nil, &netplay.Status{Code: netplay.CodePermissionDenied, Message: "banned"}
		}
	})

	type result struct {
		res *shopBuyRes
		err error
	}
	results := make([]result, 5)
	for i := range 5 {
		idx := i
		netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: uint32(i + 1), Qty: 1}, netplay.CallOptions{},
			func(res *shopBuyRes, err error) {
				results[idx] = result{res: res, err: err}
			})
	}
	// Also call an unregistered method -> CodeNotFound.
	var unknownErr error
	netplay.Call(client, 1, 3999, &shopBuyReq{Item: 1}, netplay.CallOptions{},
		func(_ *shopBuyRes, err error) {
			unknownErr = err
		})

	server.Poll()
	client.Poll()

	// 1. Built-in Status error.
	var st *netplay.Status
	if !errors.As(results[0].err, &st) || st.Code != netplay.CodeNotFound || st.Message != "item 1 not sold" {
		t.Fatalf("item 1 err = %v, want CodeNotFound 'item 1 not sold'", results[0].err)
	}
	if !errors.Is(results[0].err, &netplay.Status{Code: netplay.CodeNotFound}) {
		t.Fatalf("errors.Is(CodeNotFound) = false")
	}
	if netplay.StatusCode(results[0].err) != netplay.CodeNotFound {
		t.Fatalf("StatusCode = %v, want CodeNotFound", netplay.StatusCode(results[0].err))
	}

	// 2. Custom game Status code >= 1000.
	if !errors.As(results[1].err, &st) || st.Code != codeInsufficientFunds || st.Message != "need 50 gold" {
		t.Fatalf("item 2 err = %v, want custom code %d 'need 50 gold'", results[1].err, codeInsufficientFunds)
	}
	if got := codeInsufficientFunds.String(); got != "code(1001)" {
		t.Fatalf("custom code String() = %q, want code(1001)", got)
	}

	// 3. Plain error -> CodeInternal with empty message (no server internal leak!).
	if !errors.As(results[2].err, &st) || st.Code != netplay.CodeInternal || st.Message != "" {
		t.Fatalf("item 3 err = %#v, want CodeInternal with empty message", results[2].err)
	}
	if strings.Contains(results[2].err.Error(), "sql") {
		t.Fatalf("internal error leaked into Error(): %q", results[2].err.Error())
	}
	if serverObservedErr == nil || !strings.Contains(serverObservedErr.Error(), "sql") {
		t.Fatalf("server SetOnError = %v, want internal sql error", serverObservedErr)
	}
	// Only the plain internal error should count as HandlerErrors, not normal Status errors.
	if stats := server.Stats(); stats.HandlerErrors != 1 {
		t.Fatalf("server.Stats().HandlerErrors = %d, want 1", stats.HandlerErrors)
	}

	// 4. Nil response with nil error decodes cleanly as zero-valued response.
	if results[3].err != nil || results[3].res == nil || results[3].res.Receipt != 0 || results[3].res.Balance != 0 {
		t.Fatalf("item 4 = %+v, want zero response with nil error", results[3])
	}

	// 5. PermissionDenied.
	if netplay.StatusCode(results[4].err) != netplay.CodePermissionDenied {
		t.Fatalf("item 5 code = %v, want CodePermissionDenied", netplay.StatusCode(results[4].err))
	}

	// 6. Unknown method -> CodeNotFound.
	if netplay.StatusCode(unknownErr) != netplay.CodeNotFound {
		t.Fatalf("unknown method err = %v, want CodeNotFound", unknownErr)
	}
}

func TestRPCTimeoutUsesRouterClockAndIgnoresLateReply(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 300 * time.Millisecond,
	})
	server := netplay.NewRouter(hub.AddPeer(1))
	client := netplay.NewRouter(hub.AddPeer(2))

	netplay.Serve(server, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		return &shopBuyRes{Receipt: 1, Balance: req.Item}, nil
	})

	calls := 0
	var gotErr error
	netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: 7, Qty: 1}, netplay.CallOptions{Timeout: 400 * time.Millisecond},
		func(_ *shopBuyRes, err error) {
			calls++
			gotErr = err
		})

	// Round trip is 600ms > 400ms timeout.
	// At t=350ms, request arrived on server and reply is in flight, but not expired yet.
	hub.Advance(350 * time.Millisecond)
	server.Poll()
	client.Poll()
	if calls != 0 {
		t.Fatalf("callback fired early at 350ms (calls=%d)", calls)
	}

	// At t=400ms, deadline expires deterministically on the router's hub clock.
	hub.Advance(50 * time.Millisecond)
	client.Poll()
	if calls != 1 {
		t.Fatalf("calls at 400ms = %d, want 1", calls)
	}
	if netplay.StatusCode(gotErr) != netplay.CodeDeadlineExceeded {
		t.Fatalf("timeout err = %v, want CodeDeadlineExceeded", gotErr)
	}
	if !errors.Is(gotErr, context.DeadlineExceeded) {
		t.Fatalf("errors.Is(timeoutErr, context.DeadlineExceeded) = false")
	}
	if st := client.RPCStats(); st.CallsTimedOut != 1 || st.PendingCalls != 0 {
		t.Fatalf("client.RPCStats() = %+v, want CallsTimedOut=1 PendingCalls=0", st)
	}

	// At t=700ms, the late server response arrives; callback must NOT fire a second time.
	hub.Advance(300 * time.Millisecond)
	client.Poll()
	if calls != 1 {
		t.Fatalf("late reply invoked callback again: calls = %d, want 1", calls)
	}
}

func TestRPCSetClockCustomClock(t *testing.T) {
	tx := &ringTransport{localID: 2, lastOut: make([]byte, 0, 64)}
	client := netplay.NewRouter(tx)

	now := time.Unix(1_700_000_000, 0)
	client.SetClock(func() time.Time { return now })

	var gotErr error
	netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: 1}, netplay.CallOptions{Timeout: 2 * time.Second},
		func(_ *shopBuyRes, err error) {
			gotErr = err
		})

	now = now.Add(1999 * time.Millisecond)
	client.Poll()
	if gotErr != nil {
		t.Fatalf("expired early: %v", gotErr)
	}

	now = now.Add(time.Millisecond)
	client.Poll()
	if netplay.StatusCode(gotErr) != netplay.CodeDeadlineExceeded {
		t.Fatalf("err at exact deadline = %v, want CodeDeadlineExceeded", gotErr)
	}
}

func TestRPCResendAfterResumeReturnsCachedResult(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverFault := &rpcFaultTransport{inner: hub.AddPeer(1), state: netplay.ConnOpen}
	clientFault := &rpcFaultTransport{inner: hub.AddPeer(2), state: netplay.ConnOpen}
	server := netplay.NewRouter(serverFault)
	client := netplay.NewRouter(clientFault)

	// Drop the server's first response (simulating the client dropping into its
	// grace period after the server already executed the purchase).
	serverFault.dropNext = 1

	handlerRuns := 0
	gold := uint32(500)
	netplay.Serve(server, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		handlerRuns++
		gold -= 100
		return &shopBuyRes{Receipt: uint64(handlerRuns), Balance: gold}, nil
	})

	var got *shopBuyRes
	var gotErr error
	callbacks := 0
	netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: 7, Qty: 1}, netplay.CallOptions{Timeout: 5 * time.Second},
		func(res *shopBuyRes, err error) {
			callbacks++
			got = res
			gotErr = err
		})

	// Server processes request 1, deducts 100 gold, caches response, and sends it,
	// but the response is dropped on the broken link.
	server.Poll()
	client.Poll()
	if handlerRuns != 1 || gold != 400 {
		t.Fatalf("after first attempt: handlerRuns=%d gold=%d, want 1, 400", handlerRuns, gold)
	}
	if callbacks != 0 || serverFault.dropped != 1 {
		t.Fatalf("callbacks=%d dropped=%d, want 0, 1", callbacks, serverFault.dropped)
	}

	// Client drops and resumes within the grace period (detected via rpcStateObserver).
	clientFault.mu.Lock()
	clientFault.state = netplay.ConnDisconnected
	clientFault.mu.Unlock()
	client.Poll()

	clientFault.mu.Lock()
	clientFault.state = netplay.ConnOpen
	clientFault.resumed = true
	clientFault.mu.Unlock()

	// Next client.Poll detects resume and resends request 1 with its original ID.
	client.Poll()
	server.Poll()
	client.Poll()

	if handlerRuns != 1 || gold != 400 {
		t.Fatalf("after resend: handlerRuns=%d gold=%d, want 1, 400 (no double purchase)", handlerRuns, gold)
	}
	if callbacks != 1 || gotErr != nil || got == nil || got.Receipt != 1 || got.Balance != 400 {
		t.Fatalf("callback result = (%+v, %v, count=%d), want Receipt=1 Balance=400 count=1", got, gotErr, callbacks)
	}
	if st := server.RPCStats(); st.RequestsHandled != 1 || st.CacheHits != 1 {
		t.Fatalf("server.RPCStats() = %+v, want RequestsHandled=1 CacheHits=1", st)
	}
	if st := client.RPCStats(); st.CallsSent != 1 || st.CallsResent != 1 {
		t.Fatalf("client.RPCStats() = %+v, want CallsSent=1 CallsResent=1", st)
	}
}

func TestRPCCacheEvictionAndConfig(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	server := netplay.NewRouter(hub.AddPeer(1))
	rawClient := hub.AddPeer(2)

	// Keep only the last 3 results per peer.
	server.SetRPCCacheSize(3)

	runs := make(map[uint32]int)
	netplay.Serve(server, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		runs[req.Item]++
		return &shopBuyRes{Receipt: uint64(runs[req.Item]), Balance: req.Item}, nil
	})

	sendReq := func(reqID uint64, item uint32) (code netplay.Code, res shopBuyRes) {
		t.Helper()
		body := (&shopBuyReq{Item: item, Qty: 1}).AppendWire(nil)
		frame := netplay.AppendEnvelope(nil, netplay.KindRPCRequest, netplay.AppendRPCRequest(nil, shopBuyID, reqID, body))
		if err := rawClient.Send(1, netplay.ChannelReliableOrdered, frame); err != nil {
			t.Fatalf("Send req %d: %v", reqID, err)
		}
		server.Poll()
		pkt, ok := rawClient.Recv()
		if !ok {
			t.Fatalf("no response for req %d", reqID)
		}
		envID, payload, err := netplay.DecodeEnvelope(pkt.Payload)
		if err != nil || envID != netplay.KindRPCResponse {
			t.Fatalf("envelope = (%d, %v), want KindRPCResponse", envID, err)
		}
		gotID, c, _, respBody, err := netplay.DecodeRPCResponse(payload)
		if err != nil || gotID != reqID {
			t.Fatalf("DecodeRPCResponse = (%d, %v), want reqID=%d", gotID, err, reqID)
		}
		if c == netplay.CodeOK {
			if _, err := res.DecodeWire(respBody); err != nil {
				t.Fatalf("DecodeWire: %v", err)
			}
		}
		return c, res
	}

	// Execute requests 1, 2, 3 (fills cache of size 3).
	for id := uint64(1); id <= 3; id++ {
		c, res := sendReq(id, uint32(id*10))
		if c != netplay.CodeOK || res.Receipt != 1 {
			t.Fatalf("req %d: (%v, %+v)", id, c, res)
		}
	}

	// Replaying request 1 hits the cache (still present).
	c, res := sendReq(1, 10)
	if c != netplay.CodeOK || res.Receipt != 1 || runs[10] != 1 {
		t.Fatalf("cached replay of req 1: (%v, %+v, runs=%d), want Receipt=1 runs=1", c, res, runs[10])
	}

	// Executing request 4 evicts request 1 (oldest). Cache now holds {2, 3, 4}.
	c, res = sendReq(4, 40)
	if c != netplay.CodeOK || res.Receipt != 1 {
		t.Fatalf("req 4: (%v, %+v)", c, res)
	}
	if st := server.RPCStats(); st.CacheEvictions != 1 || st.CachedEntries != 3 {
		t.Fatalf("after eviction RPCStats = %+v, want CacheEvictions=1 CachedEntries=3", st)
	}

	// Replaying request 2 still hits cache.
	c, res = sendReq(2, 20)
	if c != netplay.CodeOK || res.Receipt != 1 || runs[20] != 1 {
		t.Fatalf("cached replay of req 2: (%v, %+v, runs=%d), want Receipt=1 runs=1", c, res, runs[20])
	}

	// Replaying evicted request 1 re-runs the handler (Receipt increments to 2).
	c, res = sendReq(1, 10)
	if c != netplay.CodeOK || res.Receipt != 2 || runs[10] != 2 {
		t.Fatalf("evicted replay of req 1: (%v, %+v, runs=%d), want Receipt=2 runs=2", c, res, runs[10])
	}

	// Lowering cache size to 1 trims existing entries immediately.
	server.SetRPCCacheSize(1)
	if st := server.RPCStats(); st.CachedEntries != 1 {
		t.Fatalf("after shrink CachedEntries = %d, want 1", st.CachedEntries)
	}

	// Negative cache size disables caching completely.
	server.SetRPCCacheSize(-1)
	if st := server.RPCStats(); st.CachedEntries != 0 || st.CachedPeers != 0 {
		t.Fatalf("after disable RPCStats = %+v, want 0 cached", st)
	}
	c, res = sendReq(1, 10)
	if c != netplay.CodeOK || res.Receipt != 3 || runs[10] != 3 {
		t.Fatalf("uncached req 1: (%v, %+v, runs=%d), want Receipt=3 runs=3", c, res, runs[10])
	}
}

func TestRPCCacheClearedOnPeerLeft(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	server := netplay.NewRouter(hub.AddPeer(1))
	rawPeer2 := hub.AddPeer(2)
	rawPeer3 := hub.AddPeer(3)

	runs := make(map[netplay.PeerID]int)
	netplay.Serve(server, shopBuyID, func(from netplay.PeerID, _ *shopBuyReq) (*shopBuyRes, error) {
		runs[from]++
		return &shopBuyRes{Receipt: uint64(runs[from])}, nil
	})

	sendReq1 := func(tx *netplay.LoopbackTransport) uint64 {
		t.Helper()
		body := (&shopBuyReq{Item: 1, Qty: 1}).AppendWire(nil)
		frame := netplay.AppendEnvelope(nil, netplay.KindRPCRequest, netplay.AppendRPCRequest(nil, shopBuyID, 1, body))
		if err := tx.Send(1, netplay.ChannelReliableOrdered, frame); err != nil {
			t.Fatal(err)
		}
		server.Poll()
		pkt, ok := tx.Recv()
		if !ok {
			t.Fatal("missing response")
		}
		_, payload, _ := netplay.DecodeEnvelope(pkt.Payload)
		_, _, _, respBody, err := netplay.DecodeRPCResponse(payload)
		if err != nil {
			t.Fatal(err)
		}
		var res shopBuyRes
		if _, err := res.DecodeWire(respBody); err != nil {
			t.Fatal(err)
		}
		return res.Receipt
	}

	if r := sendReq1(rawPeer2); r != 1 {
		t.Fatalf("peer 2 first = %d, want 1", r)
	}
	if r := sendReq1(rawPeer3); r != 1 {
		t.Fatalf("peer 3 first = %d, want 1", r)
	}
	// Replay before leave hits cache for both peers.
	if r := sendReq1(rawPeer2); r != 1 {
		t.Fatalf("peer 2 cached = %d, want 1", r)
	}
	if r := sendReq1(rawPeer3); r != 1 {
		t.Fatalf("peer 3 cached = %d, want 1", r)
	}

	// Peer 2 leaves: its cache is cleared while peer 3's cache remains intact.
	server.HandlePeerEvent(netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: 2})
	if st := server.RPCStats(); st.CachedPeers != 1 || st.CachedEntries != 1 {
		t.Fatalf("after peer 2 left: RPCStats = %+v, want CachedPeers=1 CachedEntries=1", st)
	}

	// Peer 3 still hits cache; peer 2 re-runs handler.
	if r := sendReq1(rawPeer3); r != 1 || runs[3] != 1 {
		t.Fatalf("peer 3 after peer 2 left: receipt=%d runs=%d, want 1, 1", r, runs[3])
	}
	if r := sendReq1(rawPeer2); r != 2 || runs[2] != 2 {
		t.Fatalf("peer 2 after leave: receipt=%d runs=%d, want 2, 2", r, runs[2])
	}
}

func TestRPCDeterministicLoopbackLatencyAndLoss(t *testing.T) {
	run := func() ([]uint64, int, netplay.RPCStats, netplay.RPCStats) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
			Latency:       45 * time.Millisecond,
			Jitter:        15 * time.Millisecond,
			LossRate:      0.30,
			DuplicateRate: 0.15,
			Seed:          1317,
		})
		serverFault := &rpcFaultTransport{inner: hub.AddPeer(1), state: netplay.ConnOpen}
		clientFault := &rpcFaultTransport{inner: hub.AddPeer(2), state: netplay.ConnOpen}
		server := netplay.NewRouter(serverFault)
		client := netplay.NewRouter(clientFault)
		// Bind both routers to the hub's deterministic virtual clock through the wrapper.
		hubClock := func() time.Time { return time.Time{}.Add(hub.Now()) }
		server.SetClock(hubClock)
		client.SetClock(hubClock)

		// Unreliable replication traffic shares the same router under 30% packet loss.
		serverWorld := netplay.NewServerWorld(server.Sub(netplay.KindReplication))
		clientWorld := netplay.NewClientWorld(client.Sub(netplay.KindReplication), 1)
		spawned := 0
		clientWorld.OnSpawn = func(netplay.EntityState) { spawned++ }
		heroID := serverWorld.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10, Y: 20}})

		var nextReceipt uint64
		netplay.Serve(server, shopBuyID, func(_ netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
			nextReceipt++
			return &shopBuyRes{Receipt: nextReceipt, Balance: 1000 - req.Item}, nil
		})

		var receipts []uint64
		for tick := uint32(1); tick <= 30; tick++ {
			serverWorld.Update(heroID, netplay.EntityState{
				ID:             heroID,
				ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick), Y: 20},
			})
			if err := serverWorld.Step(tick); err != nil {
				t.Fatalf("serverWorld.Step(%d): %v", tick, err)
			}

			// Issue an RPC every 5 ticks; on tick 10 simulate a lost response + resume.
			if tick%5 == 0 {
				if tick == 10 {
					serverFault.mu.Lock()
					serverFault.dropNext = 1
					serverFault.mu.Unlock()
				}
				netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: tick, Qty: 1}, netplay.CallOptions{Timeout: 2 * time.Second},
					func(res *shopBuyRes, err error) {
						if err != nil {
							t.Errorf("tick %d call failed: %v", tick, err)
							return
						}
						receipts = append(receipts, res.Receipt)
					})
			}

			// On tick 14, client resumes after the tick-10 response was lost.
			if tick == 14 {
				client.HandlePeerEvent(netplay.PeerEvent{Kind: netplay.PeerResumed, Peer: 1})
			}

			hub.Advance(20 * time.Millisecond)
			server.Poll()
			client.Poll()
			clientWorld.Poll()
		}

		// Drain remaining in-flight reliable replies.
		for range 20 {
			hub.Advance(20 * time.Millisecond)
			server.Poll()
			client.Poll()
			clientWorld.Poll()
		}
		return receipts, spawned, server.RPCStats(), client.RPCStats()
	}

	receiptsA, spawnedA, srvA, cliA := run()
	receiptsB, spawnedB, srvB, cliB := run()

	// Exact determinism across identical seeded runs.
	if !slices.Equal(receiptsA, receiptsB) || spawnedA != spawnedB || srvA != srvB || cliA != cliB {
		t.Fatalf("non-deterministic loopback run:\nA: receipts=%v spawned=%d srv=%+v cli=%+v\nB: receipts=%v spawned=%d srv=%+v cli=%+v",
			receiptsA, spawnedA, srvA, cliA, receiptsB, spawnedB, srvB, cliB)
	}
	if len(receiptsA) != 6 {
		t.Fatalf("receipts = %v, want 6 replies", receiptsA)
	}
	if spawnedA != 1 {
		t.Fatalf("replication spawned = %d, want 1", spawnedA)
	}
	if srvA.RequestsHandled != 6 || srvA.CacheHits != 1 {
		t.Fatalf("server RPCStats = %+v, want RequestsHandled=6 CacheHits=1", srvA)
	}
	if cliA.CallsSent != 6 || cliA.CallsResent != 1 || cliA.PendingCalls != 0 || cliA.CallsTimedOut != 0 {
		t.Fatalf("client RPCStats = %+v, want CallsSent=6 CallsResent=1 PendingCalls=0 CallsTimedOut=0", cliA)
	}
}

func TestRPCMiddlewareShortCircuitAndSpoofProtection(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	server := netplay.NewRouter(hub.AddPeer(1))
	client := netplay.NewRouter(hub.AddPeer(2))
	attacker := hub.AddPeer(3)

	handlerCalls := 0
	netplay.Serve(server, shopBuyID, func(_ netplay.PeerID, _ *shopBuyReq) (*shopBuyRes, error) {
		handlerCalls++
		return &shopBuyRes{Receipt: 77}, nil
	})

	blocked := true
	server.Use(func(next netplay.Handler) netplay.Handler {
		return func(id netplay.MessageID, pkt netplay.Packet) error {
			if id == netplay.KindRPCRequest && blocked {
				return netplay.StatusError(netplay.CodeRateLimited, "slow down")
			}
			return next(id, pkt)
		}
	})

	var rateErr error
	netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: 1}, netplay.CallOptions{},
		func(_ *shopBuyRes, err error) {
			rateErr = err
		})
	server.Poll()
	client.Poll()
	if netplay.StatusCode(rateErr) != netplay.CodeRateLimited || handlerCalls != 0 {
		t.Fatalf("middleware block: err=%v handlerCalls=%d, want CodeRateLimited and 0", rateErr, handlerCalls)
	}

	// Unblock and verify a spoofed response from peer 3 for peer 1's pending call is ignored.
	blocked = false
	var got *shopBuyRes
	netplay.Call(client, 1, shopBuyID, &shopBuyReq{Item: 2}, netplay.CallOptions{},
		func(res *shopBuyRes, err error) {
			if err != nil {
				t.Errorf("unexpected err: %v", err)
			}
			got = res
		})

	// Attacker (peer 3) forges a response with requestID 2 before server replies.
	spoof := netplay.AppendEnvelope(nil, netplay.KindRPCResponse,
		netplay.AppendRPCResponse(nil, 2, netplay.CodeOK, "", (&shopBuyRes{Receipt: 9999}).AppendWire(nil)))
	if err := attacker.Send(2, netplay.ChannelReliableOrdered, spoof); err != nil {
		t.Fatal(err)
	}
	client.Poll()
	if got != nil {
		t.Fatalf("accepted spoofed response from wrong peer: %+v", got)
	}

	// Real server replies with Receipt=77.
	server.Poll()
	client.Poll()
	if got == nil || got.Receipt != 77 {
		t.Fatalf("real response = %+v, want Receipt=77", got)
	}
}

func TestRPCReentrancyCallRawAndConcurrency(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	server := netplay.NewRouter(hub.AddPeer(1))
	client := netplay.NewRouter(hub.AddPeer(2))

	server.ServeRaw(shopFailID, func(_ netplay.PeerID, body []byte) ([]byte, error) {
		return append([]byte("echo:"), body...), nil
	})

	// Re-entrant nested CallRaw from inside a done callback.
	var secondReply string
	client.CallRaw(1, shopFailID, []byte("one"), netplay.CallOptions{}, func(body []byte, err error) {
		if err != nil || string(body) != "echo:one" {
			t.Errorf("first CallRaw = (%q, %v)", body, err)
		}
		client.CallRaw(1, shopFailID, []byte("two"), netplay.CallOptions{}, func(body2 []byte, err2 error) {
			if err2 != nil {
				t.Errorf("second CallRaw err = %v", err2)
				return
			}
			secondReply = string(body2)
		})
	})

	server.Poll()
	client.Poll()
	server.Poll()
	client.Poll()
	if secondReply != "echo:two" {
		t.Fatalf("secondReply = %q, want echo:two", secondReply)
	}

	// PeerLeft fails pending client calls on next Poll.
	var leftErr error
	client.CallRaw(1, shopFailID, []byte("pending"), netplay.CallOptions{}, func(_ []byte, err error) {
		leftErr = err
	})
	client.HandlePeerEvent(netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: 1})
	client.Poll()
	if netplay.StatusCode(leftErr) != netplay.CodeUnavailable {
		t.Fatalf("PeerLeft client err = %v, want CodeUnavailable", leftErr)
	}

	// Concurrent Dispatch on server must remain race-free under -race.
	var handled atomic.Uint64
	netplay.Serve(server, shopBuyID, func(from netplay.PeerID, req *shopBuyReq) (*shopBuyRes, error) {
		if req.Item != uint32(from) {
			t.Errorf("corrupted concurrent decode: from=%d item=%d", from, req.Item)
		}
		handled.Add(1)
		return &shopBuyRes{Receipt: uint64(req.Item)}, nil
	})

	var wg sync.WaitGroup
	for w := 1; w <= 4; w++ {
		peer := netplay.PeerID(10 + w)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := uint64(1); i <= 50; i++ {
				body := (&shopBuyReq{Item: uint32(peer), Qty: 1}).AppendWire(nil)
				pkt := netplay.Packet{
					From:    peer,
					Channel: netplay.ChannelReliableOrdered,
					Payload: netplay.AppendEnvelope(nil, netplay.KindRPCRequest, netplay.AppendRPCRequest(nil, shopBuyID, i, body)),
				}
				_ = server.Dispatch(pkt)
				_ = server.RPCStats()
			}
		}()
	}
	wg.Wait()
	if got := handled.Load(); got != 200 {
		t.Fatalf("concurrent handled = %d, want 200", got)
	}

	// Verify invalid arguments queue CodeInvalidArgument on next Poll and CallRaw/Serve guards.
	var invalidErr error
	netplay.Call(client, 1, shopBuyID, (*shopBuyReq)(nil), netplay.CallOptions{}, func(_ *shopBuyRes, err error) {
		invalidErr = err
	})
	client.Poll()
	if netplay.StatusCode(invalidErr) != netplay.CodeInvalidArgument {
		t.Fatalf("nil req err = %v, want CodeInvalidArgument", invalidErr)
	}

	var reservedErr error
	client.CallRaw(1, netplay.KindReplication, nil, netplay.CallOptions{}, func(_ []byte, err error) {
		reservedErr = err
	})
	client.Poll()
	if netplay.StatusCode(reservedErr) != netplay.CodeInvalidArgument {
		t.Fatalf("reserved method err = %v, want CodeInvalidArgument", reservedErr)
	}

	var broadcastErr error
	beforeSent := client.RPCStats().CallsSent
	client.CallRaw(netplay.PeerBroadcast, shopFailID, []byte("nope"), netplay.CallOptions{}, func(_ []byte, err error) {
		broadcastErr = err
	})
	client.Poll()
	if netplay.StatusCode(broadcastErr) != netplay.CodeInvalidArgument {
		t.Fatalf("PeerBroadcast target err = %v, want CodeInvalidArgument", broadcastErr)
	}
	if afterSent := client.RPCStats().CallsSent; afterSent != beforeSent {
		t.Fatalf("PeerBroadcast target transmitted a packet: CallsSent %d -> %d", beforeSent, afterSent)
	}

	// Registration panics match Router.Handle.
	assertPanic := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s: expected panic", name)
			}
		}()
		fn()
	}
	assertPanic("Serve(0)", func() {
		netplay.Serve(server, 0, func(netplay.PeerID, *shopBuyReq) (*shopBuyRes, error) { return nil, nil })
	})
	assertPanic("Serve(reserved)", func() {
		netplay.Serve(server, netplay.KindRPCRequest, func(netplay.PeerID, *shopBuyReq) (*shopBuyRes, error) { return nil, nil })
	})
	assertPanic("duplicate Serve", func() {
		netplay.Serve(server, shopBuyID, func(netplay.PeerID, *shopBuyReq) (*shopBuyRes, error) { return nil, nil })
	})
	assertPanic("nil Serve fn", func() {
		netplay.Serve[shopBuyReq, shopBuyRes](server, 3998, nil)
	})
}
