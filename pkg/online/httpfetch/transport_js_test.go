//go:build js && wasm

package httpfetch_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"syscall/js"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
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

func TestFetchSendsTheRequestAndReadsTheResponse(t *testing.T) {
	installFetch(t, `return Promise.resolve(new Response('{"ok":true}', {status: 201, headers: {"X-Request-Id": "req-7", "Retry-After": "30"}}));`)

	resp, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{
		Method: "POST",
		URL:    "https://api.example.com/v1/runs",
		Header: map[string][]string{
			"Authorization": {"Bearer tok"},
			"X-Tag":         {"a", "b"},
		},
		Body:        []byte(`{"stage":3}`),
		Credentials: httpfetch.CredentialsInclude,
	}, 0)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != 201 || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("response = %d %q, want 201 {\"ok\":true}", resp.StatusCode, resp.Body)
	}
	if resp.Header.Get("X-REQUEST-ID") != "req-7" || resp.Header.Get("retry-after") != "30" {
		t.Fatalf("response headers X-Request-Id %q Retry-After %q, want req-7 and 30", resp.Header.Get("X-Request-Id"), resp.Header.Get("Retry-After"))
	}

	url, init := lastCall(t)
	if url != "https://api.example.com/v1/runs" {
		t.Errorf("url = %q", url)
	}
	for key, want := range map[string]string{"method": "POST", "redirect": "manual", "cache": "no-store", "credentials": "include"} {
		if got := init.Get(key).String(); got != want {
			t.Errorf("init.%s = %q, want %q", key, got, want)
		}
	}
	headers := init.Get("headers")
	if got := headers.Get("X-Tag").String(); got != "a, b" {
		t.Errorf("X-Tag = %q, want \"a, b\"", got)
	}
	if got := headers.Get("Authorization").String(); got != "Bearer tok" {
		t.Errorf("Authorization = %q, want Bearer tok", got)
	}
	body := init.Get("body")
	buf := make([]byte, body.Get("byteLength").Int())
	js.CopyBytesToGo(buf, body)
	if string(buf) != `{"stage":3}` {
		t.Errorf("body = %q", buf)
	}
	if init.Get("signal").IsUndefined() {
		t.Error("init has no AbortSignal")
	}
}

func TestFetchDefaultsToSameOriginCredentialsAndGet(t *testing.T) {
	installFetch(t, `return Promise.resolve(new Response(""));`)
	if _, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{URL: "/v1/state"}, 0); err != nil {
		t.Fatalf("Do: %v", err)
	}
	_, init := lastCall(t)
	if got := init.Get("credentials").String(); got != "same-origin" {
		t.Errorf("credentials = %q, want same-origin", got)
	}
	if !init.Get("method").IsUndefined() {
		t.Errorf("method = %v, want unset (GET)", init.Get("method"))
	}
}

func TestFetchRefusesAnUnknownCredentialsMode(t *testing.T) {
	installFetch(t, `return Promise.resolve(new Response(""));`)
	_, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{URL: "/v1/state", Credentials: "everywhere"}, 0)
	if err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("err = %v, want an unknown credentials mode error", err)
	}
	if n := js.Global().Get("__fetchCalls").Length(); n != 0 {
		t.Fatalf("fetch called %d times, want 0", n)
	}
}

func TestFetchReportsARedirect(t *testing.T) {
	installFetch(t, `return Promise.resolve({type: "opaqueredirect", status: 0, headers: new Headers(), body: null});`)
	_, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{URL: "/v1/state"}, 0)
	if !errors.Is(err, httpfetch.ErrRedirect) {
		t.Fatalf("err = %v, want ErrRedirect", err)
	}
}

func TestFetchBodyLimit(t *testing.T) {
	const limit = 16
	tr := httpfetch.DefaultTransport()

	installFetch(t, `return Promise.resolve(new Response("x".repeat(17)));`)
	if _, err := tr.Do(context.Background(), httpfetch.Request{URL: "/streamed"}, limit); !errors.Is(err, httpfetch.ErrResponseTooLarge) {
		t.Errorf("streamed body: err = %v, want ErrResponseTooLarge", err)
	}

	installFetch(t, `return Promise.resolve(new Response("x", {headers: {"Content-Length": "4096"}}));`)
	if _, err := tr.Do(context.Background(), httpfetch.Request{URL: "/declared"}, limit); !errors.Is(err, httpfetch.ErrResponseTooLarge) {
		t.Errorf("declared Content-Length: err = %v, want ErrResponseTooLarge", err)
	}

	installFetch(t, `return Promise.resolve(new Response("x".repeat(16)));`)
	resp, err := tr.Do(context.Background(), httpfetch.Request{URL: "/exact"}, limit)
	if err != nil || len(resp.Body) != limit {
		t.Errorf("body at the limit = %d bytes, %v; want %d bytes", len(resp.Body), err, limit)
	}
}

// getOnlyResponse is the JavaScript of a fetch shim's response whose Headers object has get() but no entries(), holding headers (a JavaScript object literal keyed by lowercase name) and body.
func getOnlyResponse(status int, headers, body string) string {
	return `const h = ` + headers + `;
return Promise.resolve({
	type: "basic",
	status: ` + strconv.Itoa(status) + `,
	headers: {get(name) { const v = h[String(name).toLowerCase()]; return v === undefined ? null : v; }},
	body: new Response(` + strconv.Quote(body) + `).body,
});`
}

func TestFetchReadsHeadersThroughGetWithoutEntries(t *testing.T) {
	installFetch(t, getOnlyResponse(429, `{"retry-after": "30", "content-type": "application/json", "x-other": "1"}`, `{"error":"slow down"}`))
	resp, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{URL: "/v1/scores"}, 0)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != 429 || string(resp.Body) != `{"error":"slow down"}` {
		t.Fatalf("response = %d %q, want 429 and the body", resp.StatusCode, resp.Body)
	}
	// The leaderboard client reads the first Retry-After value into its Response.RetryAfter.
	if got := resp.Header.Values("Retry-After"); !slices.Equal(got, []string{"30"}) {
		t.Errorf(`Header.Values("Retry-After") = %q, want [30]`, got)
	}
	if got := resp.Header.Get("content-type"); got != "application/json" {
		t.Errorf(`Header.Get("content-type") = %q, want application/json`, got)
	}
	if got := resp.Header.Get("Content-Length"); got != "" {
		t.Errorf(`Header.Get("Content-Length") = %q, want "" for a header the response lacks`, got)
	}
}

func TestFetchChecksContentLengthThroughGetWithoutEntries(t *testing.T) {
	const limit = 16
	// The body is under the limit, so only the declared Content-Length can refuse it.
	installFetch(t, getOnlyResponse(200, `{"content-length": "4096"}`, "x"))
	if _, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{URL: "/declared"}, limit); !errors.Is(err, httpfetch.ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge from the declared Content-Length", err)
	}
}

func TestFetchContextCancellationAborts(t *testing.T) {
	called := make(chan struct{})
	onFetch := js.FuncOf(func(js.Value, []js.Value) any {
		close(called)
		return nil
	})
	js.Global().Set("__onFetch", onFetch)
	t.Cleanup(func() {
		js.Global().Delete("__onFetch")
		js.Global().Delete("__fetchAborted")
		onFetch.Release()
	})
	installFetch(t, `
globalThis.__fetchAborted = false;
globalThis.__onFetch();
return new Promise((resolve, reject) => {
	init.signal.addEventListener("abort", () => { globalThis.__fetchAborted = true; reject(new Error("aborted")); });
});`)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-called
		cancel()
	}()
	_, err := httpfetch.DefaultTransport().Do(ctx, httpfetch.Request{URL: "/slow"}, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !js.Global().Get("__fetchAborted").Bool() {
		t.Fatal("the AbortController was not aborted")
	}
}
