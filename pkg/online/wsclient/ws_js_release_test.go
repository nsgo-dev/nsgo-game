//go:build js && wasm

package wsclient

import (
	"errors"
	"fmt"
	"syscall/js"
	"testing"
)

// fakeWebSocketSource defines a stand-in for the browser's WebSocket constructor. A new socket opens (or, in "drop" mode, closes with 1006 before opening) on the next event-loop turn, as a browser's does, and close only records its arguments, so the tests decide when the peer's close event arrives; like a browser's, close throws an InvalidAccessError for a code other than 1000 or 3000-4999. Each handler attribute is an accessor that counts how often it was set to null, which is how a test sees that the client detached its callbacks exactly once.
const fakeWebSocketSource = `
function FakeWebSocket(url, protocols) {
	const ws = this;
	ws.url = url;
	ws.protocol = "";
	ws.readyState = 0;
	ws.binaryType = "blob";
	ws.closeCalls = [];
	ws.nulled = {onopen: 0, onmessage: 0, onclose: 0, onerror: 0};
	const handlers = {onopen: null, onmessage: null, onclose: null, onerror: null};
	for (const name of Object.keys(handlers)) {
		Object.defineProperty(ws, name, {
			get() { return handlers[name]; },
			set(v) { if (v === null) ws.nulled[name]++; handlers[name] = v; },
		});
	}
	FakeWebSocket.made.push(ws);
	const mode = FakeWebSocket.mode;
	setTimeout(() => {
		if (mode === "drop") {
			ws.peerClose(1006, "");
			return;
		}
		ws.readyState = 1;
		if (ws.onopen) ws.onopen({});
	}, 0);
}
FakeWebSocket.made = [];
FakeWebSocket.mode = "open";
FakeWebSocket.prototype.send = function () {};
FakeWebSocket.prototype.close = function (code, reason) {
	if (code !== undefined && code !== 1000 && (code < 3000 || code > 4999)) {
		throw new DOMException("close code " + code + " is neither 1000 nor in 3000-4999", "InvalidAccessError");
	}
	this.closeCalls.push([code === undefined ? 0 : code, reason === undefined ? "" : reason]);
	this.readyState = 2;
};
FakeWebSocket.prototype.peerMessage = function (data) {
	if (this.onmessage) this.onmessage({data: data});
};
FakeWebSocket.prototype.peerClose = function (code, reason) {
	this.readyState = 3;
	if (this.onclose) this.onclose({code: code, reason: reason});
};
return FakeWebSocket;
`

// installFakeWebSocket swaps the global WebSocket for the stand-in until the test ends and returns its constructor, whose made array lists the sockets Dial opened.
func installFakeWebSocket(t *testing.T, mode string) js.Value {
	t.Helper()
	prior := js.Global().Get("WebSocket")
	ctor := js.Global().Get("Function").New(fakeWebSocketSource).Invoke()
	ctor.Set("mode", mode)
	js.Global().Set("WebSocket", ctor)
	t.Cleanup(func() { js.Global().Set("WebSocket", prior) })
	return ctor
}

// assertReleased fails the test unless the client dropped its handles and the socket's four handler attributes were each set to null exactly once and are null now.
func assertReleased(t *testing.T, c *Client, ws js.Value) {
	t.Helper()
	c.mu.Lock()
	funcs := c.funcs
	c.mu.Unlock()
	if funcs != nil {
		t.Errorf("c.funcs holds %d handles after the close, want nil", len(funcs))
	}
	for _, name := range []string{"onopen", "onmessage", "onclose", "onerror"} {
		if v := ws.Get(name); !v.IsNull() {
			t.Errorf("socket %s = %v after the close, want null", name, v.Type())
		}
		if n := ws.Get("nulled").Get(name).Int(); n != 1 {
			t.Errorf("socket %s was detached %d times, want once", name, n)
		}
	}
}

func dialFake(t *testing.T, ctor js.Value, opts Options) (*Client, js.Value) {
	t.Helper()
	c, err := Dial(t.Context(), "ws://example.test/ws", opts)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	made := ctor.Get("made")
	return c, made.Index(made.Length() - 1)
}

// A server or network close releases the client's callbacks, keeps what was queued and the peer's close status readable, and leaves a later Close a no-op, on every reconnect of a loop (#4369).
func TestJSPeerCloseReleasesTheHandlers(t *testing.T) {
	ctor := installFakeWebSocket(t, "open")
	const rounds = 3
	for round := range rounds {
		for _, peer := range []struct {
			code   int
			reason string
			lost   bool
		}{
			{CloseAbnormal, "", true},
			{4503, "server busy", false},
		} {
			t.Run(fmt.Sprintf("round%d/%d", round, peer.code), func(t *testing.T) {
				c, ws := dialFake(t, ctor, Options{})
				ws.Call("peerMessage", "first")
				ws.Call("peerMessage", js.Global().Get("Uint8Array").New(js.ValueOf([]any{1, 2, 3})).Get("buffer"))
				ws.Call("peerClose", peer.code, peer.reason)

				if got := c.State(); got != Closed {
					t.Fatalf("State = %v after the peer closed, want Closed", got)
				}
				assertReleased(t, c, ws)
				if code, reason := c.CloseStatus(); code != peer.code || reason != peer.reason {
					t.Errorf("CloseStatus = %d %q, want %d %q", code, reason, peer.code, peer.reason)
				}
				if err := c.Err(); (err != nil) != peer.lost {
					t.Errorf("Err = %v, want an error only for a lost connection", err)
				}
				if msg, ok := c.Recv(); !ok || !msg.Text || string(msg.Data) != "first" {
					t.Errorf("first Recv = %+v %v, want the queued text message", msg, ok)
				}
				if msg, ok := c.Recv(); !ok || msg.Text || string(msg.Data) != "\x01\x02\x03" {
					t.Errorf("second Recv = %+v %v, want the queued binary message", msg, ok)
				}
				if _, ok := c.Recv(); ok {
					t.Error("Recv returned a third message, want the inbox drained")
				}
				if err := c.Close(CloseNormal, ""); err != nil {
					t.Errorf("Close after the peer closed = %v, want nil", err)
				}
				if n := ws.Get("closeCalls").Length(); n != 0 {
					t.Errorf("Close after the peer closed called the socket's close %d times, want none", n)
				}
				assertReleased(t, c, ws)
			})
		}
	}
}

// An incoming message over MaxMessage closes the socket and releases the callbacks there, since the browser's close event that follows no longer reaches the client. The browser refuses 1009 in close, so the frame carries 1000 and a reason while CloseStatus reports 1009.
func TestJSOversizedMessageReleasesTheHandlers(t *testing.T) {
	ctor := installFakeWebSocket(t, "open")
	c, ws := dialFake(t, ctor, Options{MaxMessage: 4})
	ws.Call("peerMessage", "ok")
	ws.Call("peerMessage", "too long")

	if !errors.Is(c.Err(), ErrMessageTooLarge) {
		t.Fatalf("Err = %v, want ErrMessageTooLarge", c.Err())
	}
	assertReleased(t, c, ws)
	calls := ws.Get("closeCalls")
	if calls.Length() != 1 || calls.Index(0).Index(0).Int() != CloseNormal || calls.Index(0).Index(1).String() != "message too big" {
		t.Fatalf("socket close calls = %d, want one with code %d and a reason", calls.Length(), CloseNormal)
	}
	ws.Call("peerClose", CloseNormal, "message too big")
	if code, _ := c.CloseStatus(); code != CloseMessageTooBig {
		t.Errorf("CloseStatus code = %d, want %d", code, CloseMessageTooBig)
	}
	if msg, ok := c.Recv(); !ok || string(msg.Data) != "ok" {
		t.Errorf("Recv = %+v %v, want the message queued before the oversized one", msg, ok)
	}
	if err := c.Close(CloseNormal, ""); err != nil {
		t.Errorf("Close = %v, want nil", err)
	}
	assertReleased(t, c, ws)
}

// Close releases the callbacks itself, so the peer's close event that answers it finds no handler, and neither it nor a second Close detaches anything again or overwrites the status Close recorded.
func TestJSCloseThenPeerCloseReleasesOnce(t *testing.T) {
	ctor := installFakeWebSocket(t, "open")
	c, ws := dialFake(t, ctor, Options{})
	if err := c.Close(CloseNormal, "bye"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertReleased(t, c, ws)
	ws.Call("peerClose", CloseAbnormal, "")
	if err := c.Close(CloseGoingAway, ""); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
	assertReleased(t, c, ws)
	if code, reason := c.CloseStatus(); code != CloseNormal || reason != "bye" {
		t.Errorf("CloseStatus = %d %q, want %d %q", code, reason, CloseNormal, "bye")
	}
	if n := ws.Get("closeCalls").Length(); n != 1 {
		t.Errorf("socket close calls = %d, want one from the first Close", n)
	}
}

// A socket that closes before it opens fails the Dial, and the close handler and the failed Dial both reach release, which detaches the callbacks only once.
func TestJSFailedDialReleasesOnce(t *testing.T) {
	ctor := installFakeWebSocket(t, "drop")
	if _, err := Dial(t.Context(), "ws://example.test/ws", Options{}); err == nil {
		t.Fatal("Dial succeeded on a socket that closed before opening")
	}
	made := ctor.Get("made")
	if made.Length() != 1 {
		t.Fatalf("Dial opened %d sockets, want 1", made.Length())
	}
	ws := made.Index(0)
	for _, name := range []string{"onopen", "onmessage", "onclose", "onerror"} {
		if v := ws.Get(name); !v.IsNull() {
			t.Errorf("socket %s = %v after the failed Dial, want null", name, v.Type())
		}
		if n := ws.Get("nulled").Get(name).Int(); n != 1 {
			t.Errorf("socket %s was detached %d times, want once", name, n)
		}
	}
}

// Close passes the browser only a code its close accepts: 1000 and 3000-4999 as given, no code for zero, and 1000 with the reason for any other valid code, while CloseStatus reports the code Close was called with.
func TestJSCloseSendsOnlyCodesTheBrowserAccepts(t *testing.T) {
	ctor := installFakeWebSocket(t, "open")
	for _, tc := range []struct {
		code, sent, status int
	}{
		{CloseNormal, CloseNormal, CloseNormal},
		{4001, 4001, 4001},
		{0, 0, CloseNoStatus},
		{CloseGoingAway, CloseNormal, CloseGoingAway},
		{CloseProtocolError, CloseNormal, CloseProtocolError},
		{CloseMessageTooBig, CloseNormal, CloseMessageTooBig},
		{1011, CloseNormal, 1011},
	} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			c, ws := dialFake(t, ctor, Options{})
			reason := ""
			if tc.code != 0 {
				reason = "bye"
			}
			if err := c.Close(tc.code, reason); err != nil {
				t.Fatalf("Close(%d): %v", tc.code, err)
			}
			calls := ws.Get("closeCalls")
			if calls.Length() != 1 || calls.Index(0).Index(0).Int() != tc.sent || calls.Index(0).Index(1).String() != reason {
				t.Fatalf("socket close calls = %d, want one with code %d and reason %q", calls.Length(), tc.sent, reason)
			}
			if code, got := c.CloseStatus(); code != tc.status || got != reason {
				t.Errorf("CloseStatus = %d %q, want %d %q", code, got, tc.status, reason)
			}
			assertReleased(t, c, ws)
		})
	}
}
