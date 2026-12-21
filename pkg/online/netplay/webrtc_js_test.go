//go:build js && wasm

package netplay

import (
	"context"
	"syscall/js"
	"testing"
	"time"
)

type fakeJSRTCChannel struct {
	val    js.Value
	label  string
	opts   js.Value
	sent   [][]byte
	closed bool
	funcs  []js.Func
}

type fakeJSRTCPeer struct {
	val      js.Value
	opts     js.Value
	channels []*fakeJSRTCChannel
	closed   bool
	funcs    []js.Func
}

func installFakeRTCPeerConnection(t *testing.T) *[]*fakeJSRTCPeer {
	t.Helper()
	prior := js.Global().Get("RTCPeerConnection")
	made := &[]*fakeJSRTCPeer{}

	resolvedPromise := func(val any) js.Value {
		return js.Global().Get("Promise").Call("resolve", val)
	}

	ctor := js.FuncOf(func(_ js.Value, args []js.Value) any {
		obj := js.Global().Get("Object").New()
		peer := &fakeJSRTCPeer{val: obj}
		if len(args) > 0 {
			peer.opts = args[0]
		}
		createDC := js.FuncOf(func(_ js.Value, dcArgs []js.Value) any {
			dcObj := js.Global().Get("Object").New()
			dc := &fakeJSRTCChannel{
				val:   dcObj,
				label: dcArgs[0].String(),
			}
			if len(dcArgs) > 1 {
				dc.opts = dcArgs[1]
			}
			dcObj.Set("label", dc.label)
			dcObj.Set("readyState", "open")
			sendFn := js.FuncOf(func(_ js.Value, sendArgs []js.Value) any {
				if len(sendArgs) > 0 && sendArgs[0].Truthy() {
					dc.sent = append(dc.sent, jsToBytes(sendArgs[0]))
				}
				return nil
			})
			closeFn := js.FuncOf(func(js.Value, []js.Value) any {
				dc.closed = true
				dcObj.Set("readyState", "closed")
				return nil
			})
			dcObj.Set("send", sendFn)
			dcObj.Set("close", closeFn)
			dc.funcs = append(dc.funcs, sendFn, closeFn)
			peer.channels = append(peer.channels, dc)
			return dcObj
		})
		createOffer := js.FuncOf(func(js.Value, []js.Value) any {
			d := js.Global().Get("Object").New()
			d.Set("type", "offer")
			d.Set("sdp", "v=0\r\no=fake-offer\r\n")
			return resolvedPromise(d)
		})
		createAnswer := js.FuncOf(func(js.Value, []js.Value) any {
			d := js.Global().Get("Object").New()
			d.Set("type", "answer")
			d.Set("sdp", "v=0\r\no=fake-answer\r\n")
			return resolvedPromise(d)
		})
		setLocal := js.FuncOf(func(js.Value, []js.Value) any { return resolvedPromise(js.Undefined()) })
		setRemote := js.FuncOf(func(js.Value, []js.Value) any { return resolvedPromise(js.Undefined()) })
		addICE := js.FuncOf(func(js.Value, []js.Value) any { return resolvedPromise(js.Undefined()) })
		closePC := js.FuncOf(func(js.Value, []js.Value) any {
			peer.closed = true
			return nil
		})

		obj.Set("createDataChannel", createDC)
		obj.Set("createOffer", createOffer)
		obj.Set("createAnswer", createAnswer)
		obj.Set("setLocalDescription", setLocal)
		obj.Set("setRemoteDescription", setRemote)
		obj.Set("addIceCandidate", addICE)
		obj.Set("close", closePC)
		peer.funcs = append(peer.funcs, createDC, createOffer, createAnswer, setLocal, setRemote, addICE, closePC)
		*made = append(*made, peer)
		return obj
	})

	js.Global().Set("RTCPeerConnection", ctor)
	t.Cleanup(func() {
		js.Global().Set("RTCPeerConnection", prior)
		ctor.Release()
		for _, p := range *made {
			for _, f := range p.funcs {
				f.Release()
			}
			for _, dc := range p.channels {
				for _, f := range dc.funcs {
					f.Release()
				}
			}
		}
	})
	return made
}

func TestJSWebRTCDualChannelSetupAndRelease(t *testing.T) {
	made := installFakeRTCPeerConnection(t)
	if !WebRTCSupported() {
		t.Fatal("WebRTCSupported = false with fake RTCPeerConnection")
	}
	sigA, sigB := NewMemorySignalerPair()
	defer func() { _ = sigA.Close(); _ = sigB.Close() }()

	tx, err := DialWebRTC(context.Background(), WebRTCConfig{
		LocalID:  1,
		RemoteID: 2,
		Signaler: sigA,
		ICEServers: []ICEServer{
			{URLs: []string{"stun:stun.example.test:3478"}},
		},
	})
	if err != nil {
		t.Fatalf("DialWebRTC: %v", err)
	}
	if len(*made) != 1 {
		t.Fatalf("opened %d RTCPeerConnections, want 1", len(*made))
	}
	pc := (*made)[0]
	if len(pc.channels) != 2 {
		t.Fatalf("created %d data channels, want 2", len(pc.channels))
	}
	if pc.channels[0].label != rtcLabelReliable || !pc.channels[0].opts.Get("ordered").Bool() {
		t.Fatalf("channel[0] = %q ordered=%v, want reliable ordered", pc.channels[0].label, pc.channels[0].opts.Get("ordered").Bool())
	}
	if pc.channels[1].label != rtcLabelUnreliable || pc.channels[1].opts.Get("ordered").Bool() || pc.channels[1].opts.Get("maxRetransmits").Int() != 0 {
		t.Fatalf("channel[1] = %q ordered=%v maxRetransmits=%d", pc.channels[1].label, pc.channels[1].opts.Get("ordered").Bool(), pc.channels[1].opts.Get("maxRetransmits").Int())
	}

	// Receive the SDP offer on sigB.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	offer, err := sigB.RecvSignal(ctx)
	if err != nil || offer.Kind != SignalOffer {
		t.Fatalf("offer = (%+v, %v), want SignalOffer", offer, err)
	}

	// Simulate both channels opening and verify Send/Recv routing across the two RTCDataChannels.
	pc.channels[0].val.Call("onopen")
	pc.channels[1].val.Call("onopen")
	if tx.State() != ConnOpen || tx.Path() != PathDirect {
		t.Fatalf("state=%v path=%v, want open/direct", tx.State(), tx.Path())
	}

	if err := tx.Send(2, ChannelReliableOrdered, []byte("hello-rel")); err != nil {
		t.Fatalf("Send reliable: %v", err)
	}
	if err := tx.Send(2, ChannelUnreliable, []byte("hello-unrel")); err != nil {
		t.Fatalf("Send unreliable: %v", err)
	}
	if len(pc.channels[0].sent) != 1 || len(pc.channels[1].sent) != 1 {
		t.Fatalf("sent counts = (%d, %d), want (1, 1)", len(pc.channels[0].sent), len(pc.channels[1].sent))
	}

	// Text/string frames in onmessage must be ignored safely (preventing Uint8Array(str) OOM).
	evText := js.Global().Get("Object").New()
	evText.Set("data", "999999999")
	pc.channels[0].val.Call("onmessage", evText)
	if _, ok := tx.Recv(); ok {
		t.Fatal("text frame should have been ignored")
	}

	// BufferedAmount backpressure on reliable channel must return ErrReliableBacklog.
	pc.channels[0].val.Set("bufferedAmount", maxWebRTCReliableBuffered)
	if err := tx.Send(2, ChannelReliableOrdered, []byte("backpressure")); err != ErrReliableBacklog {
		t.Fatalf("bufferedAmount Send = %v, want ErrReliableBacklog", err)
	}
	pc.channels[0].val.Set("bufferedAmount", 0)

	// Close must detach handlers and close both data channels + RTCPeerConnection cleanly.
	if err := tx.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !pc.closed || !pc.channels[0].closed || !pc.channels[1].closed {
		t.Fatalf("closed flags = (pc=%v rel=%v unrel=%v), want all true", pc.closed, pc.channels[0].closed, pc.channels[1].closed)
	}
}
