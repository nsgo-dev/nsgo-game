//go:build js && wasm

package netplay

import (
	"context"
	"errors"
	"sync"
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
			err = errors.New("net: failed to construct browser RTCPeerConnection")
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
	b := &jsRTCBackend{
		pc:      pc,
		relDC:   js.Null(),
		unrelDC: js.Null(),
		cb:      cb,
	}

	onICECandidate := js.FuncOf(func(_ js.Value, args []js.Value) any {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed || len(args) == 0 {
			return nil
		}
		candVal := args[0].Get("candidate")
		if candVal.IsNull() || candVal.IsUndefined() {
			if b.cb.OnLocalCandidate != nil {
				b.cb.OnLocalCandidate(nil)
			}
			return nil
		}
		candStr := candVal.Get("candidate").String()
		if candStr == "" {
			if b.cb.OnLocalCandidate != nil {
				b.cb.OnLocalCandidate(nil)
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
		if b.cb.OnLocalCandidate != nil {
			b.cb.OnLocalCandidate(ic)
		}
		return nil
	})
	pc.Set("onicecandidate", onICECandidate)
	b.funcs = append(b.funcs, onICECandidate)

	onICEState := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			return nil
		}
		if st := pc.Get("iceConnectionState"); st.Type() == js.TypeString && b.cb.OnICEStateChange != nil {
			b.cb.OnICEStateChange(st.String())
		}
		return nil
	})
	pc.Set("oniceconnectionstatechange", onICEState)
	b.funcs = append(b.funcs, onICEState)

	onConnState := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			return nil
		}
		if st := pc.Get("connectionState"); st.Type() == js.TypeString && b.cb.OnICEStateChange != nil {
			b.cb.OnICEStateChange(st.String())
		}
		return nil
	})
	pc.Set("onconnectionstatechange", onConnState)
	b.funcs = append(b.funcs, onConnState)

	if offerer {
		relOpts := js.Global().Get("Object").New()
		relOpts.Set("ordered", true)
		relDC := pc.Call("createDataChannel", rtcLabelReliable, relOpts)
		b.attachChannelLocked(relDC, true)

		unrelOpts := js.Global().Get("Object").New()
		unrelOpts.Set("ordered", false)
		unrelOpts.Set("maxRetransmits", 0)
		unrelDC := pc.Call("createDataChannel", rtcLabelUnreliable, unrelOpts)
		b.attachChannelLocked(unrelDC, false)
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
			b.mu.Lock()
			if b.closed {
				b.mu.Unlock()
				closeJSChannelSafe(dc)
				return nil
			}
			switch label {
			case rtcLabelReliable:
				b.attachChannelLocked(dc, true)
			case rtcLabelUnreliable:
				b.attachChannelLocked(dc, false)
			}
			b.mu.Unlock()
			return nil
		})
		pc.Set("ondatachannel", onDataChannel)
		b.funcs = append(b.funcs, onDataChannel)
	}

	return b, nil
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
		data := args[0].Get("data")
		if !data.Truthy() {
			return nil
		}
		buf := jsToBytes(data)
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

func (b *jsRTCBackend) CreateOffer(ctx context.Context) (string, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return "", ErrClosed
	}
	pc := b.pc
	b.mu.Unlock()
	desc, err := awaitPromiseCtx(ctx, pc.Call("createOffer"))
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
	desc, err := awaitPromiseCtx(ctx, pc.Call("createAnswer"))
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
	_, err := awaitPromiseCtx(ctx, pc.Call("setLocalDescription", desc))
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
	_, err := awaitPromiseCtx(ctx, pc.Call("setRemoteDescription", desc))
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
	initObj := js.Global().Get("Object").New()
	initObj.Set("candidate", cand.Candidate)
	if cand.SDPMid != "" {
		initObj.Set("sdpMid", cand.SDPMid)
	}
	if cand.SDPMLineIndex != nil {
		initObj.Set("sdpMLineIndex", int(*cand.SDPMLineIndex))
	}
	_, err := awaitPromiseCtx(ctx, pc.Call("addIceCandidate", initObj))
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

// awaitPromiseCtx waits for promise p to settle or ctx to cancel, releasing its js.Func callbacks cleanly in both paths without panicking if p settles after cancellation.
func awaitPromiseCtx(ctx context.Context, p js.Value) (js.Value, error) {
	ch := make(chan promiseResult, 1)
	var relOnce sync.Once
	var onFulfill, onReject js.Func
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
		if ctx != nil && ctx.Err() != nil {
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
		if ctx != nil && ctx.Err() != nil {
			releaseAsync()
		}
		return nil
	})
	p.Call("then", onFulfill, onReject)
	if ctx == nil {
		res := <-ch
		relOnce.Do(func() {
			onFulfill.Release()
			onReject.Release()
		})
		return res.val, res.err
	}
	select {
	case res := <-ch:
		relOnce.Do(func() {
			onFulfill.Release()
			onReject.Release()
		})
		return res.val, res.err
	case <-ctx.Done():
		return js.Undefined(), ctx.Err()
	}
}
