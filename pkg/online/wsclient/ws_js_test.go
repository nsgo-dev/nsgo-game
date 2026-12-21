//go:build js && wasm

package wsclient_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

// installStubWebSocket swaps the global WebSocket for a constructor whose socket opens on the next event loop turn, as a browser's does, whose send adds the message's length to bufferedAmount, as a browser's does while the bytes wait for the network, and whose close throws an InvalidAccessError for a code other than 1000 or 3000-4999, as a browser's does. It returns the sockets made, so a test can set bufferedAmount or fire onclose itself.
func installStubWebSocket(t *testing.T) *[]js.Value {
	t.Helper()
	prior := js.Global().Get("WebSocket")
	made := &[]js.Value{}
	var funcs []js.Func
	ctor := js.FuncOf(func(this js.Value, args []js.Value) any {
		ws := js.Global().Get("Object").New()
		ws.Set("readyState", 0)
		ws.Set("bufferedAmount", 0)
		ws.Set("protocol", "")
		send := js.FuncOf(func(_ js.Value, sendArgs []js.Value) any {
			n := 0
			if v := sendArgs[0]; v.Type() == js.TypeString {
				n = len(v.String())
			} else {
				n = v.Get("byteLength").Int()
			}
			ws.Set("bufferedAmount", ws.Get("bufferedAmount").Int()+n)
			return nil
		})
		closeFn := js.Global().Get("Function").New("code", "reason", `
			if (code !== undefined && code !== 1000 && (code < 3000 || code > 4999)) {
				throw new DOMException("close code " + code + " is neither 1000 nor in 3000-4999", "InvalidAccessError");
			}
			this.readyState = 3;
		`)
		open := js.FuncOf(func(js.Value, []js.Value) any {
			ws.Set("readyState", 1)
			if h := ws.Get("onopen"); h.Type() == js.TypeFunction {
				h.Invoke(js.Global().Get("Object").New())
			}
			return nil
		})
		funcs = append(funcs, send, open)
		ws.Set("send", send)
		ws.Set("close", closeFn)
		js.Global().Call("setTimeout", open, 0)
		*made = append(*made, ws)
		return ws
	})
	js.Global().Set("WebSocket", ctor)
	t.Cleanup(func() {
		js.Global().Set("WebSocket", prior)
		ctor.Release()
		for _, f := range funcs {
			f.Release()
		}
	})
	return made
}

func dialStub(t *testing.T) (*wsclient.Client, js.Value) {
	t.Helper()
	made := installStubWebSocket(t)
	c, err := wsclient.Dial(context.Background(), "ws://example.test/socket", wsclient.Options{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if n := len(*made); n != 1 {
		t.Fatalf("opened %d WebSockets, want 1", n)
	}
	return c, (*made)[0]
}

func TestBufferedAmountReadsTheBrowserSendQueue(t *testing.T) {
	c, ws := dialStub(t)
	if n := c.BufferedAmount(); n != 0 {
		t.Fatalf("BufferedAmount before any send = %d, want 0", n)
	}
	if err := c.Send([]byte{1, 2, 3}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if err := c.SendText("hello"); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	if n := c.BufferedAmount(); n != 8 {
		t.Fatalf("BufferedAmount after 8 bytes queued = %d, want 8", n)
	}
	ws.Set("bufferedAmount", 4096)
	if n := c.BufferedAmount(); n != 4096 {
		t.Fatalf("BufferedAmount = %d, want the socket's 4096", n)
	}

	if err := c.Close(wsclient.CloseNormal, "done"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if n := c.BufferedAmount(); n != 0 {
		t.Fatalf("BufferedAmount after Close = %d, want 0 though the socket still reports 4096", n)
	}
}

func TestBufferedAmountIsZeroOnceThePeerCloses(t *testing.T) {
	c, ws := dialStub(t)
	ws.Set("bufferedAmount", 512)
	if n := c.BufferedAmount(); n != 512 {
		t.Fatalf("BufferedAmount = %d, want 512", n)
	}

	ws.Set("readyState", 3)
	ev := js.Global().Get("Object").New()
	ev.Set("code", wsclient.CloseGoingAway)
	ev.Set("reason", "bye")
	ws.Call("onclose", ev)
	if c.State() != wsclient.Closed {
		t.Fatalf("State after the peer closed = %v, want Closed", c.State())
	}
	if n := c.BufferedAmount(); n != 0 {
		t.Fatalf("BufferedAmount after the peer closed = %d, want 0 though the socket still reports 512", n)
	}
}

func TestBrowserCloseWithACodeTheBrowserRefuses(t *testing.T) {
	c, ws := dialStub(t)
	if err := c.Close(wsclient.CloseGoingAway, "leaving"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := ws.Get("readyState").Int(); got != 3 {
		t.Fatalf("readyState after Close = %d, want 3", got)
	}
	if code, reason := c.CloseStatus(); code != wsclient.CloseGoingAway || reason != "leaving" {
		t.Fatalf("CloseStatus = %d %q, want %d %q", code, reason, wsclient.CloseGoingAway, "leaving")
	}
}

func TestBrowserDialRejectsHeaders(t *testing.T) {
	_, err := wsclient.Dial(context.Background(), "ws://127.0.0.1:1/", wsclient.Options{
		Header: map[string][]string{"Authorization": {"Bearer tok-123"}},
	})
	if !errors.Is(err, wsclient.ErrHeadersUnsupported) {
		t.Fatalf("Dial with a header in the browser = %v, want ErrHeadersUnsupported", err)
	}
}
