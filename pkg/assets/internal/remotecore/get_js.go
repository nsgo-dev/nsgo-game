//go:build js && wasm

package remotecore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall/js"
)

// errBodyClosed is what reading a response body after Close returns.
var errBodyClosed = errors.New("assets: remote: read on closed response body")

// DefaultGet sends through the browser's fetch API rather than net/http, so a web build of a game that loads remote assets or DLC does not link Go's HTTP and TLS stack (#4637). It asks for what net/http's js/wasm transport asked for (credentials "same-origin", redirects followed, the request aborted when ctx ends) and streams the body instead of buffering it.
func DefaultGet(ctx context.Context, rawURL string, offset int64) (*Response, error) {
	// net/http parses the URL before sending, so a malformed one is refused the same way on every target.
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, &RequestError{Err: err}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g := js.Global()
	fetchFn := g.Get("fetch")
	if fetchFn.Type() != js.TypeFunction {
		return nil, errors.New("assets: remote: the browser fetch API is unavailable")
	}

	init := g.Get("Object").New()
	init.Set("method", "GET")
	init.Set("credentials", "same-origin")
	if offset > 0 {
		headers := g.Get("Object").New()
		headers.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		init.Set("headers", headers)
	}
	abort := func() {}
	if ac := g.Get("AbortController"); ac.Type() == js.TypeFunction {
		ctrl := ac.New()
		init.Set("signal", ctrl.Get("signal"))
		var once sync.Once
		abort = func() { once.Do(func() { ctrl.Call("abort") }) }
	}
	respVal, err := awaitPromise(ctx, fetchFn.Invoke(u.String(), init), abort)
	if err != nil {
		return nil, err
	}
	if respVal.Type() != js.TypeObject || respVal.IsNull() || respVal.Get("status").Type() != js.TypeNumber {
		abort()
		return nil, errors.New("assets: remote: fetch returned a malformed response")
	}
	header := func(name string) string {
		h := respVal.Get("headers")
		if h.Type() != js.TypeObject || h.IsNull() || h.Get("get").Type() != js.TypeFunction {
			return ""
		}
		if v := h.Call("get", name); v.Type() == js.TypeString {
			return v.String()
		}
		return ""
	}

	contentLength := int64(-1)
	if cl := strings.TrimSpace(header("Content-Length")); cl != "" {
		n, err := strconv.ParseInt(cl, 10, 64)
		if err != nil || n < 0 {
			abort()
			return nil, fmt.Errorf("assets: remote: invalid Content-Length header %q", cl)
		}
		contentLength = n
	}
	// The body stream yields decoded bytes while Content-Length counts the encoded ones, so the length is unknown for an encoded response.
	if ce := strings.TrimSpace(header("Content-Encoding")); ce != "" && !strings.EqualFold(ce, "identity") {
		contentLength = -1
	}

	code := respVal.Get("status").Int()
	status := strconv.Itoa(code)
	if text := respVal.Get("statusText"); text.Type() == js.TypeString && text.String() != "" {
		status += " " + text.String()
	}

	body := &fetchBody{ctx: ctx, resp: respVal, abort: abort}
	if b := respVal.Get("body"); b.Type() == js.TypeObject && !b.IsNull() && b.Get("getReader").Type() == js.TypeFunction {
		body.reader = b.Call("getReader")
	}
	return &Response{
		StatusCode:    code,
		Status:        status,
		ContentLength: contentLength,
		ContentRange:  header("Content-Range"),
		RetryAfter:    header("Retry-After"),
		Body:          body,
	}, nil
}

// fetchBody streams a fetch Response's body through its ReadableStream reader, or reads it whole through arrayBuffer() when the response has no stream.
type fetchBody struct {
	ctx     context.Context
	resp    js.Value
	reader  js.Value // undefined when the response has no body stream
	abort   func()
	pending []byte
	err     error
	read    bool // arrayBuffer() was read
}

func (b *fetchBody) Read(p []byte) (int, error) {
	if len(p) == 0 && b.err == nil {
		return 0, nil
	}
	for len(b.pending) == 0 {
		if b.err != nil {
			return 0, b.err
		}
		b.err = b.fill()
	}
	n := copy(p, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}

// fill reads the next chunk into pending, returning io.EOF at the end of the body.
func (b *fetchBody) fill() error {
	if b.reader.Type() != js.TypeObject {
		if b.read {
			return io.EOF
		}
		b.read = true
		if b.resp.Get("arrayBuffer").Type() != js.TypeFunction {
			return errors.New("assets: remote: fetch response has neither a body stream nor arrayBuffer")
		}
		buf, err := awaitPromise(b.ctx, b.resp.Call("arrayBuffer"), b.abort)
		if err != nil {
			return err
		}
		if buf.Type() != js.TypeObject || buf.IsNull() {
			return errors.New("assets: remote: arrayBuffer() did not return an ArrayBuffer")
		}
		return b.take(js.Global().Get("Uint8Array").New(buf))
	}
	chunk, err := awaitPromise(b.ctx, b.reader.Call("read"), b.abort)
	if err != nil {
		return err
	}
	if chunk.Type() != js.TypeObject || chunk.IsNull() {
		return errors.New("assets: remote: malformed body stream chunk")
	}
	if chunk.Get("done").Truthy() {
		return io.EOF
	}
	return b.take(chunk.Get("value"))
}

func (b *fetchBody) take(u8 js.Value) error {
	if !u8.InstanceOf(js.Global().Get("Uint8Array")) {
		return errors.New("assets: remote: body chunk is not a Uint8Array")
	}
	b.pending = make([]byte, u8.Get("byteLength").Int())
	js.CopyBytesToGo(b.pending, u8)
	return nil
}

func (b *fetchBody) Close() error {
	if b.err == errBodyClosed {
		return nil
	}
	if b.err != io.EOF && b.reader.Type() == js.TypeObject && b.reader.Get("cancel").Type() == js.TypeFunction {
		ignorePromise(b.reader.Call("cancel"))
	}
	b.err, b.pending = errBodyClosed, nil
	return nil
}

// awaitPromise waits for promise to settle, or aborts the fetch with abort and returns ctx.Err() once ctx ends. Both callbacks are released when the promise settles.
func awaitPromise(ctx context.Context, promise js.Value, abort func()) (js.Value, error) {
	if promise.Type() != js.TypeObject || promise.IsNull() || promise.Get("then").Type() != js.TypeFunction {
		return js.Value{}, errors.New("assets: remote: expected a JavaScript Promise")
	}
	type outcome struct {
		val js.Value
		err error
	}
	ch := make(chan outcome, 1)
	var onFulfilled, onRejected js.Func
	var once sync.Once
	settle := func(o outcome) {
		once.Do(func() {
			onFulfilled.Release()
			onRejected.Release()
			ch <- o
		})
	}
	onFulfilled = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		settle(outcome{val: v})
		return nil
	})
	onRejected = js.FuncOf(func(_ js.Value, args []js.Value) any {
		settle(outcome{err: fmt.Errorf("assets: remote: fetch failed: %s", jsErrorMessage(args))})
		return nil
	})
	promise.Call("then", onFulfilled, onRejected)

	select {
	case o := <-ch:
		if o.err != nil && ctx.Err() != nil {
			return js.Value{}, ctx.Err()
		}
		return o.val, o.err
	case <-ctx.Done():
		abort()
		return js.Value{}, ctx.Err()
	}
}

// ignorePromise attaches no-op handlers so a rejection, such as cancelling an aborted stream, is not reported as unhandled.
func ignorePromise(p js.Value) {
	if p.Type() != js.TypeObject || p.IsNull() || p.Get("then").Type() != js.TypeFunction {
		return
	}
	var fn js.Func
	var once sync.Once
	fn = js.FuncOf(func(js.Value, []js.Value) any {
		once.Do(fn.Release)
		return nil
	})
	p.Call("then", fn, fn)
}

// jsErrorMessage describes a rejection reason as net/http's js/wasm transport does: its toString(), followed by its cause when it has one.
func jsErrorMessage(args []js.Value) string {
	if len(args) == 0 {
		return "unknown error"
	}
	reason := args[0]
	msg := describe(reason)
	if reason.Type() == js.TypeObject && !reason.IsNull() {
		if cause := reason.Get("cause"); !cause.IsUndefined() && !cause.IsNull() {
			msg += ": " + describe(cause)
		}
	}
	return msg
}

func describe(v js.Value) string {
	switch v.Type() {
	case js.TypeString:
		return v.String()
	case js.TypeObject:
		if !v.IsNull() && v.Get("toString").Type() == js.TypeFunction {
			if s := v.Call("toString"); s.Type() == js.TypeString {
				return s.String()
			}
		}
	}
	return v.Type().String()
}
