//go:build js && wasm

package remote

import (
	"context"
	"errors"
	"io"
	"strings"
	"syscall/js"
	"testing"
	"time"
)

// installFetch replaces globalThis.fetch for the test with a function built from respond, the JavaScript body of a function (url, init) that returns the fetch Promise. Every call is recorded in globalThis.__fetchCalls.
func installFetch(t *testing.T, respond string) {
	t.Helper()
	g := js.Global()
	orig := g.Get("fetch")
	g.Set("__fetchCalls", g.Get("Array").New())
	g.Set("fetch", g.Get("Function").New("url", "init", "globalThis.__fetchCalls.push({url, init});\n"+respond))
	t.Cleanup(func() {
		g.Set("fetch", orig)
		g.Delete("__fetchCalls")
	})
}

// lastCall returns the url and init of the latest fetch call, failing the test when there was none.
func lastCall(t *testing.T) (string, js.Value) {
	t.Helper()
	calls := js.Global().Get("__fetchCalls")
	if calls.Length() == 0 {
		t.Fatal("fetch was not called")
	}
	c := calls.Index(calls.Length() - 1)
	return c.Get("url").String(), c.Get("init")
}

func TestDefaultGetSendsARangeRequestAndStreamsTheBody(t *testing.T) {
	installFetch(t, `
		const body = new ReadableStream({start(c) {
			c.enqueue(new TextEncoder().encode("pa"));
			c.enqueue(new Uint8Array(0));
			c.enqueue(new TextEncoder().encode("ck"));
			c.close();
		}});
		return Promise.resolve(new Response(body, {status: 206, statusText: "Partial Content", headers: {"Content-Length": "4", "Content-Range": "bytes 6-9/10", "Retry-After": "7"}}));`)

	resp, err := defaultGet(context.Background(), "https://cdn.example.com/dlc/pack.zip", 6)
	if err != nil {
		t.Fatalf("defaultGet: %v", err)
	}
	if resp.statusCode != 206 || resp.status != "206 Partial Content" || resp.contentLength != 4 || resp.contentRange != "bytes 6-9/10" || resp.retryAfter != "7" {
		t.Fatalf("response = %+v", resp)
	}
	// A one-byte buffer reads across the chunk boundaries and the empty chunk.
	var got []byte
	buf := make([]byte, 1)
	for {
		n, err := resp.body.Read(buf)
		got = append(got, buf[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
	}
	if string(got) != "pack" {
		t.Fatalf("body = %q, want pack", got)
	}
	if err := resp.body.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := resp.body.Read(buf); !errors.Is(err, errBodyClosed) {
		t.Fatalf("Read after Close = %v, want errBodyClosed", err)
	}

	url, init := lastCall(t)
	if url != "https://cdn.example.com/dlc/pack.zip" {
		t.Errorf("url = %q", url)
	}
	for key, want := range map[string]string{"method": "GET", "credentials": "same-origin"} {
		if got := init.Get(key).String(); got != want {
			t.Errorf("init.%s = %q, want %q", key, got, want)
		}
	}
	if got := init.Get("headers").Get("Range").String(); got != "bytes=6-" {
		t.Errorf("Range = %q, want bytes=6-", got)
	}
	if init.Get("signal").IsUndefined() {
		t.Error("init has no AbortSignal")
	}
}

func TestDefaultGetSendsNoRangeFromTheStart(t *testing.T) {
	installFetch(t, `return Promise.resolve(new Response("x"));`)
	resp, err := defaultGet(context.Background(), "/assets/a.png", 0)
	if err != nil {
		t.Fatalf("defaultGet: %v", err)
	}
	_ = resp.body.Close()
	if _, init := lastCall(t); !init.Get("headers").IsUndefined() {
		t.Errorf("init.headers = %v, want none", init.Get("headers"))
	}
	if resp.contentLength != -1 {
		t.Errorf("contentLength = %d without a Content-Length header, want -1", resp.contentLength)
	}
}

func TestDefaultGetForgetsTheLengthOfAnEncodedBody(t *testing.T) {
	// The stream yields the decoded bytes, so the encoded length would fail the size checks.
	installFetch(t, `return Promise.resolve(new Response("decoded body", {headers: {"Content-Length": "5", "Content-Encoding": "br"}}));`)
	resp, err := defaultGet(context.Background(), "/assets/a.json", 0)
	if err != nil {
		t.Fatalf("defaultGet: %v", err)
	}
	_ = resp.body.Close()
	if resp.contentLength != -1 {
		t.Fatalf("contentLength = %d, want -1", resp.contentLength)
	}
}

func TestDefaultGetReadsABodyWithoutAStream(t *testing.T) {
	installFetch(t, `return Promise.resolve({status: 200, statusText: "", headers: new Headers(), body: null, arrayBuffer: () => Promise.resolve(new TextEncoder().encode("whole").buffer)});`)
	resp, err := defaultGet(context.Background(), "/assets/a.txt", 0)
	if err != nil {
		t.Fatalf("defaultGet: %v", err)
	}
	got, err := io.ReadAll(resp.body)
	if err != nil || string(got) != "whole" {
		t.Fatalf("ReadAll = %q, %v; want whole", got, err)
	}
	if resp.status != "200" {
		t.Errorf("status = %q without a status text, want 200", resp.status)
	}
}

func TestDefaultGetRefusesAMalformedURLWithoutFetching(t *testing.T) {
	installFetch(t, `return Promise.resolve(new Response(""));`)
	_, err := defaultGet(context.Background(), "http://[::1", 0)
	var reqErr *requestError
	if !errors.As(err, &reqErr) {
		t.Fatalf("err = %v, want a *requestError", err)
	}
	if n := js.Global().Get("__fetchCalls").Length(); n != 0 {
		t.Fatalf("fetch called %d times, want 0", n)
	}
}

func TestDefaultGetReportsAFetchFailure(t *testing.T) {
	installFetch(t, `return Promise.reject(new TypeError("Failed to fetch", {cause: "connection refused"}));`)
	_, err := defaultGet(context.Background(), "/assets/a.png", 0)
	if err == nil || !strings.Contains(err.Error(), "Failed to fetch: connection refused") {
		t.Fatalf("err = %v, want the rejection and its cause", err)
	}
}

func TestDefaultGetAbortsTheFetchWhenTheContextEnds(t *testing.T) {
	installFetch(t, `return new Promise((resolve, reject) => init.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))));`)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	if _, err := defaultGet(ctx, "/assets/a.png", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if _, init := lastCall(t); !init.Get("signal").Get("aborted").Bool() {
		t.Error("the fetch was not aborted")
	}
}

func TestDefaultGetEndsABodyReadWhenTheContextEnds(t *testing.T) {
	// The body sends one chunk and then stalls until the fetch is aborted.
	installFetch(t, `
		const body = new ReadableStream({start(c) {
			c.enqueue(new TextEncoder().encode("a"));
			init.signal.addEventListener("abort", () => c.error(new DOMException("aborted", "AbortError")));
		}});
		return Promise.resolve(new Response(body));`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := defaultGet(ctx, "/dlc/pack.zip", 0)
	if err != nil {
		t.Fatalf("defaultGet: %v", err)
	}
	defer func() { _ = resp.body.Close() }()
	buf := make([]byte, 8)
	if n, err := resp.body.Read(buf); n != 1 || err != nil {
		t.Fatalf("first Read = %d, %v; want 1, nil", n, err)
	}
	time.AfterFunc(10*time.Millisecond, cancel)
	if _, err := resp.body.Read(buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("stalled Read = %v, want context.Canceled", err)
	}
	if _, init := lastCall(t); !init.Get("signal").Get("aborted").Bool() {
		t.Error("the fetch was not aborted")
	}
}

func TestDefaultRemoteFetchReturnsARetryableStatusError(t *testing.T) {
	installFetch(t, `return Promise.resolve(new Response("busy", {status: 429, statusText: "Too Many Requests", headers: {"Retry-After": "3"}}));`)
	_, _, err := defaultRemoteFetch(context.Background(), "/assets/a.png")
	var statusErr *remoteHTTPStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("err = %v, want a *remoteHTTPStatusError", err)
	}
	if statusErr.HTTPStatus() != 429 || !statusErr.retryable() || statusErr.retryAfter != 3*time.Second {
		t.Fatalf("status error = %+v, want a retryable 429 after 3s", statusErr)
	}
	if got := err.Error(); got != "unexpected HTTP status 429 Too Many Requests" {
		t.Errorf("Error() = %q", got)
	}
}

func TestDLCManagerFetchesItsCatalogThroughTheBrowser(t *testing.T) {
	installFetch(t, `return Promise.resolve(new Response("gone", {status: 404, statusText: "Not Found"}));`)
	d := NewDLCManager(DLCOptions{})
	_, err := d.FetchCatalog(context.Background(), "https://cdn.example.com/dlc/catalog.json")
	if err == nil || !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("FetchCatalog err = %v, want the 404 from fetch", err)
	}
	if url, _ := lastCall(t); url != "https://cdn.example.com/dlc/catalog.json" {
		t.Errorf("url = %q", url)
	}
}
