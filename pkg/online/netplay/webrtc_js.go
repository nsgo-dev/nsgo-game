//go:build js && wasm

package netplay

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall/js"
)

// WebRTCSupported reports whether the browser exposes the WebRTC RTCPeerConnection API.
func WebRTCSupported() bool {
	return js.Global().Get("RTCPeerConnection").Truthy()
}

// DialWebRTC opens a browser RTCPeerConnection with dual RTCDataChannels ("nsgo-reliable" ordered and "nsgo-unreliable" unordered with maxRetransmits: 0) negotiated over cfg.Signaler.
//
// Negotiation runs asynchronously: DialWebRTC returns immediately in ConnConnecting and transitions to ConnOpen once both data channels open (or falls back to cfg.RelayFallback if WebRTC is unavailable, ICE fails, or ConnectTimeout elapses).
func DialWebRTC(ctx context.Context, cfg WebRTCConfig) (*WebRTCTransport, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !WebRTCSupported() {
		if cfg.RelayFallback != nil {
			relay, err := cfg.RelayFallback(ctx)
			if err != nil {
				return nil, err
			}
			if relay == nil {
				return nil, errors.New("net: relay fallback returned nil Transport")
			}
			return newWebRTCTransportWithRelay(cfg, relay), nil
		}
		return nil, ErrWebRTCUnavailable
	}
	return startWebRTCTransport(ctx, cfg, func(offerer bool, cb rtcCallbacks) (rtcBackend, error) {
		return newJSRTCBackend(cfg.ICEServers, offerer, cb)
	})
}

type jsRTCBackend struct {
	mu      sync.Mutex
	closed  bool
	pc      js.Value
	relDC   js.Value
	unrelDC js.Value
	cb      rtcCallbacks
	funcs   []js.Func
}

func newJSRTCBackend(iceServers []ICEServer, offerer bool, cb rtcCallbacks) (backend *jsRTCBackend, err error) {
	defer func() {
		if r := recover(); r != nil {
			if backend != nil {
				_ = backend.Close()
			}
			backend = nil
			err = fmt.Errorf("net: failed to construct browser RTCPeerConnection: %v", r)
		}
	}()

	pcOpts := js.Global().Get("Object").New()
	if len(iceServers) > 0 {
		arr := js.Global().Get("Array").New(len(iceServers))
		for i, srv := range iceServers {
			entry := js.Global().Get("Object").New()
			urls := js.Global().Get("Array").New(len(srv.URLs))
			for j, u := range srv.URLs {
				urls.SetIndex(j, u)
			}
			entry.Set("urls", urls)
			if srv.Username != "" {
				entry.Set("username", srv.Username)
			}
			if srv.Credential != "" {
				entry.Set("credential", srv.Credential)
			}
			arr.SetIndex(i, entry)
		}
		pcOpts.Set("iceServers", arr)
	}

	pc := js.Global().Get("RTCPeerConnection").New(pcOpts)
	backend = &jsRTCBackend{
		pc:      pc,
		relDC:   js.Null(),
		unrelDC: js.Null(),
		cb:      cb,
	}

	onICECandidate := js.FuncOf(func(_ js.Value, args []js.Value) any {
		backend.mu.Lock()
		closed := backend.closed
		backend.mu.Unlock()
		if closed || len(args) == 0 {
			return nil
		}
		candVal := args[0].Get("candidate")
		if candVal.IsNull() || candVal.IsUndefined() {
			if backend.cb.OnLocalCandidate != nil {
				backend.cb.OnLocalCandidate(nil)
			}
			return nil
		}
		candStr := candVal.Get("candidate").String()
		if candStr == "" {
			if backend.cb.OnLocalCandidate != nil {
				backend.cb.OnLocalCandidate(nil)
			}
			return nil
		}
		ic := &ICECandidate{
			Candidate: candStr,
		}
		if mid := candVal.Get("sdpMid"); mid.Type() == js.TypeString {
			ic.SDPMid = mid.String()
		}
		if idx := candVal.Get("sdpMLineIndex"); idx.Type() == js.TypeNumber {
			v := uint16(idx.Int())
			ic.SDPMLineIndex = &v
		}
		if backend.cb.OnLocalCandidate != nil {
			backend.cb.OnLocalCandidate(ic)
		}
		return nil
	})
	pc.Set("onicecandidate", onICECandidate)
	backend.funcs = append(backend.funcs, onICECandidate)

	onICEState := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		backend.mu.Lock()
		closed := backend.closed
		backend.mu.Unlock()
		if closed {
			return nil
		}
		if st := pc.Get("iceConnectionState"); st.Type() == js.TypeString && backend.cb.OnICEStateChange != nil {
			backend.cb.OnICEStateChange(st.String())
		}
		return nil
	})
	pc.Set("oniceconnectionstatechange", onICEState)
	backend.funcs = append(backend.funcs, onICEState)

	onConnState := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		backend.mu.Lock()
		closed := backend.closed
		backend.mu.Unlock()
		if closed {
			return nil
		}
		if st := pc.Get("connectionState"); st.Type() == js.TypeString && backend.cb.OnICEStateChange != nil {
			backend.cb.OnICEStateChange(st.String())
		}
		return nil
	})
	pc.Set("onconnectionstatechange", onConnState)
	backend.funcs = append(backend.funcs, onConnState)

	if offerer {
		relOpts := js.Global().Get("Object").New()
		relOpts.Set("ordered", true)
		relDC := pc.Call("createDataChannel", rtcLabelReliable, relOpts)
		backend.attachChannelLocked(relDC, true)

		unrelOpts := js.Global().Get("Object").New()
		unrelOpts.Set("ordered", false)
		unrelOpts.Set("maxRetransmits", 0)
		unrelDC := pc.Call("createDataChannel", rtcLabelUnreliable, unrelOpts)
		backend.attachChannelLocked(unrelDC, false)
	} else {
		onDataChannel := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) == 0 {
				return nil
			}
			dc := args[0].Get("channel")
			if !dc.Truthy() {
				return nil
			}
			label := dc.Get("label").String()
			backend.mu.Lock()
			if backend.closed {
				backend.mu.Unlock()
				closeJSChannelSafe(dc)
				return nil
			}
			switch label {
			case rtcLabelReliable:
				// Ignore duplicate channels with the same label so Close() never leaves an orphaned channel referencing released js.Funcs.
				if !backend.relDC.IsNull() && !backend.relDC.IsUndefined() {
					backend.mu.Unlock()
					closeJSChannelSafe(dc)
					return nil
				}
				backend.attachChannelLocked(dc, true)
			case rtcLabelUnreliable:
				if !backend.unrelDC.IsNull() && !backend.unrelDC.IsUndefined() {
					backend.mu.Unlock()
					closeJSChannelSafe(dc)
					return nil
				}
				backend.attachChannelLocked(dc, false)
			default:
				backend.mu.Unlock()
				closeJSChannelSafe(dc)
				return nil
			}
			backend.mu.Unlock()
			return nil
		})
		pc.Set("ondatachannel", onDataChannel)
		backend.funcs = append(backend.funcs, onDataChannel)
	}

	return backend, nil
}

func (b *jsRTCBackend) attachChannelLocked(dc js.Value, reliable bool) {
	dc.Set("binaryType", "arraybuffer")
	if reliable {
		b.relDC = dc
	} else {
		b.unrelDC = dc
	}

	onOpen := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if !closed && b.cb.OnChannelOpen != nil {
			b.cb.OnChannelOpen(reliable)
		}
		return nil
	})
	onMessage := js.FuncOf(func(_ js.Value, args []js.Value) any {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed || len(args) == 0 {
			return nil
		}
		buf, ok := jsBinaryFrameBytes(args[0].Get("data"), maxWebRTCMessageSize)
		if !ok {
			return nil
		}
		if b.cb.OnChannelMessage != nil {
			b.cb.OnChannelMessage(reliable, buf)
		}
		return nil
	})
	onClose := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if !closed && b.cb.OnChannelClose != nil {
			b.cb.OnChannelClose(reliable)
		}
		return nil
	})
	onError := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if !closed && b.cb.OnChannelError != nil {
			b.cb.OnChannelError(reliable, ErrDisconnected)
		}
		return nil
	})

	dc.Set("onopen", onOpen)
	dc.Set("onmessage", onMessage)
	dc.Set("onclose", onClose)
	dc.Set("onerror", onError)
	b.funcs = append(b.funcs, onOpen, onMessage, onClose, onError)

	// Handle channels that are already open when received via ondatachannel.
	if rs := dc.Get("readyState"); rs.Type() == js.TypeString && rs.String() == "open" && b.cb.OnChannelOpen != nil {
		go b.cb.OnChannelOpen(reliable)
	}
}

// jsBinaryFrameBytes validates that data is a binary ArrayBuffer or ArrayBufferView whose byte length does not exceed maxBytes before allocating Go memory, rejecting text/string frames that would otherwise misinterpret numeric strings as Uint8Array lengths.
func jsBinaryFrameBytes(data js.Value, maxBytes int) ([]byte, bool) {
	if !data.Truthy() || data.Type() != js.TypeObject {
		return nil, false
	}
	abCtor := js.Global().Get("ArrayBuffer")
	u8Ctor := js.Global().Get("Uint8Array")
	var u8 js.Value
	switch {
	case data.InstanceOf(u8Ctor):
		u8 = data
	case data.InstanceOf(abCtor):
		n := data.Get("byteLength").Int()
		if n <= 0 || n > maxBytes {
			return nil, false
		}
		u8 = u8Ctor.New(data)
	case abCtor.Call("isView", data).Bool():
		n := data.Get("byteLength").Int()
		if n <= 0 || n > maxBytes {
			return nil, false
		}
		u8 = u8Ctor.New(data.Get("buffer"), data.Get("byteOffset").Int(), n)
	default:
		return nil, false
	}
	n := u8.Get("byteLength").Int()
	if n <= 0 || n > maxBytes {
		return nil, false
	}
	buf := make([]byte, n)
	js.CopyBytesToGo(buf, u8)
	return buf, true
}

func callJSPromise(fn func() js.Value) (p js.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			p = js.Undefined()
			err = fmt.Errorf("net: browser WebRTC call failed: %v", r)
		}
	}()
	p = fn()
	if !p.Truthy() {
		return js.Undefined(), errors.New("net: browser WebRTC call returned empty promise")
	}
	return p, nil
}

func (b *jsRTCBackend) CreateOffer(ctx context.Context) (string, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return "", ErrClosed
	}
	pc := b.pc
	b.mu.Unlock()
	p, err := callJSPromise(func() js.Value { return pc.Call("createOffer") })
	if err != nil {
		return "", err
	}
	desc, err := awaitPromiseCtx(ctx, p)
	if err != nil {
		return "", err
	}
	return desc.Get("sdp").String(), nil
}

func (b *jsRTCBackend) CreateAnswer(ctx context.Context) (string, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return "", ErrClosed
	}
	pc := b.pc
	b.mu.Unlock()
	p, err := callJSPromise(func() js.Value { return pc.Call("createAnswer") })
	if err != nil {
		return "", err
	}
	desc, err := awaitPromiseCtx(ctx, p)
	if err != nil {
		return "", err
	}
	return desc.Get("sdp").String(), nil
}

func (b *jsRTCBackend) SetLocalDescription(ctx context.Context, sdpType, sdp string) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	pc := b.pc
	b.mu.Unlock()
	desc := js.Global().Get("Object").New()
	desc.Set("type", sdpType)
	desc.Set("sdp", sdp)
	p, err := callJSPromise(func() js.Value { return pc.Call("setLocalDescription", desc) })
	if err != nil {
		return err
	}
	_, err = awaitPromiseCtx(ctx, p)
	return err
}

func (b *jsRTCBackend) SetRemoteDescription(ctx context.Context, sdpType, sdp string) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	pc := b.pc
	b.mu.Unlock()
	desc := js.Global().Get("Object").New()
	desc.Set("type", sdpType)
	desc.Set("sdp", sdp)
	p, err := callJSPromise(func() js.Value { return pc.Call("setRemoteDescription", desc) })
	if err != nil {
		return err
	}
	_, err = awaitPromiseCtx(ctx, p)
	return err
}

func (b *jsRTCBackend) AddICECandidate(ctx context.Context, cand ICECandidate) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	pc := b.pc
	b.mu.Unlock()
	var arg any
	if cand.Candidate == "" {
		// End-of-candidates signal per W3C WebRTC specification.
		arg = js.Null()
	} else {
		initObj := js.Global().Get("Object").New()
		initObj.Set("candidate", cand.Candidate)
		if cand.SDPMid != "" {
			initObj.Set("sdpMid", cand.SDPMid)
		}
		if cand.SDPMLineIndex != nil {
			initObj.Set("sdpMLineIndex", int(*cand.SDPMLineIndex))
		}
		arg = initObj
	}
	p, err := callJSPromise(func() js.Value { return pc.Call("addIceCandidate", arg) })
	if err != nil {
		return err
	}
	_, err = awaitPromiseCtx(ctx, p)
	return err
}

func (b *jsRTCBackend) SendReliable(frame []byte) error {
	return b.sendOnChannel(true, frame)
}

func (b *jsRTCBackend) SendUnreliable(frame []byte) error {
	return b.sendOnChannel(false, frame)
}

func (b *jsRTCBackend) sendOnChannel(reliable bool, frame []byte) (err error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	dc := b.unrelDC
	if reliable {
		dc = b.relDC
	}
	b.mu.Unlock()
	if dc.IsNull() || dc.IsUndefined() {
		return ErrDisconnected
	}
	if rs := dc.Get("readyState"); rs.Type() == js.TypeString && rs.String() != "open" {
		return ErrDisconnected
	}
	// Bound SCTP send buffer growth so a stalled peer cannot exhaust WASM/browser memory.
	if ba := dc.Get("bufferedAmount"); ba.Type() == js.TypeNumber {
		buffered := ba.Int()
		if reliable {
			if buffered+len(frame) > maxWebRTCReliableBuffered {
				return ErrReliableBacklog
			}
		} else if buffered+len(frame) > maxWebRTCUnreliableBuffered {
			return nil
		}
	}
	defer func() {
		if r := recover(); r != nil {
			err = ErrDisconnected
		}
	}()
	dc.Call("send", bytesToJS(frame))
	return nil
}

// Close detaches all JavaScript event handlers, closes both RTCDataChannels and the RTCPeerConnection, and releases every js.Func handle to prevent WASM memory leaks.
func (b *jsRTCBackend) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	pc := b.pc
	relDC := b.relDC
	unrelDC := b.unrelDC
	funcs := b.funcs
	b.pc = js.Null()
	b.relDC = js.Null()
	b.unrelDC = js.Null()
	b.funcs = nil
	b.mu.Unlock()

	detachAndCloseJSChannel(relDC)
	detachAndCloseJSChannel(unrelDC)
	detachAndCloseJSPC(pc)
	for _, f := range funcs {
		f.Release()
	}
	return nil
}

func detachAndCloseJSChannel(dc js.Value) {
	if dc.IsNull() || dc.IsUndefined() {
		return
	}
	defer func() { _ = recover() }()
	dc.Set("onopen", js.Null())
	dc.Set("onmessage", js.Null())
	dc.Set("onclose", js.Null())
	dc.Set("onerror", js.Null())
	dc.Call("close")
}

func closeJSChannelSafe(dc js.Value) {
	if dc.IsNull() || dc.IsUndefined() {
		return
	}
	defer func() { _ = recover() }()
	dc.Call("close")
}

func detachAndCloseJSPC(pc js.Value) {
	if pc.IsNull() || pc.IsUndefined() {
		return
	}
	defer func() { _ = recover() }()
	pc.Set("onicecandidate", js.Null())
	pc.Set("oniceconnectionstatechange", js.Null())
	pc.Set("onconnectionstatechange", js.Null())
	pc.Set("ondatachannel", js.Null())
	pc.Call("close")
}

// awaitPromiseCtx waits for promise p to settle or ctx to cancel, guaranteeing onFulfill and onReject are released exactly once across every settle/cancel interleaving via Dekker atomic handoff.
func awaitPromiseCtx(ctx context.Context, p js.Value) (js.Value, error) {
	ch := make(chan promiseResult, 1)
	var settled atomic.Bool
	var canceled atomic.Bool
	var relOnce sync.Once
	var onFulfill, onReject js.Func

	releaseSync := func() {
		relOnce.Do(func() {
			onFulfill.Release()
			onReject.Release()
		})
	}
	releaseAsync := func() {
		relOnce.Do(func() {
			go func() {
				onFulfill.Release()
				onReject.Release()
			}()
		})
	}

	onFulfill = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		select {
		case ch <- promiseResult{val: v}:
		default:
		}
		settled.Store(true)
		if canceled.Load() {
			releaseAsync()
		}
		return nil
	})
	onReject = js.FuncOf(func(_ js.Value, args []js.Value) any {
		msg := "net: webrtc promise rejected"
		if len(args) > 0 && args[0].Truthy() {
			msg = args[0].Call("toString").String()
		}
		select {
		case ch <- promiseResult{err: errors.New(msg)}:
		default:
		}
		settled.Store(true)
		if canceled.Load() {
			releaseAsync()
		}
		return nil
	})

	if _, err := callJSPromise(func() js.Value { return p.Call("then", onFulfill, onReject) }); err != nil {
		releaseSync()
		return js.Undefined(), err
	}

	if ctx == nil {
		res := <-ch
		releaseSync()
		return res.val, res.err
	}
	select {
	case res := <-ch:
		releaseSync()
		return res.val, res.err
	case <-ctx.Done():
		canceled.Store(true)
		if settled.Load() {
			releaseSync()
		}
		return js.Undefined(), ctx.Err()
	}
}
