//go:build !js || !wasm

package httpfetch_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
)

func TestGetSendsHeadersAndReadsResponseHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q, want Bearer tok", got)
		}
		if got := r.Header.Values("X-Tag"); !slices.Equal(got, []string{"a", "b"}) {
			t.Errorf("X-Tag = %q, want [a b]", got)
		}
		if r.URL.RawQuery != "q=1" {
			t.Errorf("query = %q, want q=1", r.URL.RawQuery)
		}
		w.Header().Set("X-Request-Id", "req-7")
		w.Header().Add("X-Multi", "one")
		w.Header().Add("X-Multi", "two")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	resp, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{
		URL: srv.URL + "/v1/state?q=1",
		Header: map[string][]string{
			"Authorization": {"Bearer tok"},
			"X-Tag":         {"a", "b"},
		},
	}, 0)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("response = %d %q, want 200 {\"ok\":true}", resp.StatusCode, resp.Body)
	}
	if got := resp.Header.Get("x-request-id"); got != "req-7" {
		t.Errorf(`Header.Get("x-request-id") = %q, want req-7`, got)
	}
	if got := resp.Header.Values("X-MULTI"); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf(`Header.Values("X-MULTI") = %q, want [one two]`, got)
	}
	if got := resp.Header.Get("X-Multi"); got != "one, two" {
		t.Errorf(`Header.Get("X-Multi") = %q, want "one, two"`, got)
	}
	if got := resp.Header.Get("X-Absent"); got != "" {
		t.Errorf(`Header.Get("X-Absent") = %q, want ""`, got)
	}
}

func TestPostSendsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(append([]byte("echo:"), body...))
	}))
	defer srv.Close()

	resp, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{
		Method:      http.MethodPost,
		URL:         srv.URL + "/v1/scores",
		Header:      map[string][]string{"Content-Type": {"application/json"}},
		Body:        []byte(`{"score":42}`),
		Credentials: httpfetch.CredentialsOmit,
	}, 1024)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != http.StatusCreated || string(resp.Body) != `echo:{"score":42}` {
		t.Fatalf("response = %d %q, want 201 echo of the body", resp.StatusCode, resp.Body)
	}
}

func TestBodyLimit(t *testing.T) {
	const limit = 16
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/declared":
			_, _ = io.WriteString(w, strings.Repeat("x", limit+1))
		case "/chunked":
			// Flushing before the write drops Content-Length, so only the read limit can stop the body.
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, strings.Repeat("x", limit+1))
		case "/exact":
			_, _ = io.WriteString(w, strings.Repeat("x", limit))
		}
	}))
	defer srv.Close()
	tr := httpfetch.DefaultTransport()

	for _, path := range []string{"/declared", "/chunked"} {
		if _, err := tr.Do(context.Background(), httpfetch.Request{URL: srv.URL + path}, limit); !errors.Is(err, httpfetch.ErrResponseTooLarge) {
			t.Errorf("%s: err = %v, want ErrResponseTooLarge", path, err)
		}
	}
	resp, err := tr.Do(context.Background(), httpfetch.Request{URL: srv.URL + "/exact"}, limit)
	if err != nil || len(resp.Body) != limit {
		t.Fatalf("/exact = %d bytes, %v; want %d bytes", len(resp.Body), err, limit)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var followed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/steal" {
			followed.Add(1)
			return
		}
		http.Redirect(w, r, "/steal", http.StatusFound)
	}))
	defer srv.Close()

	resp, err := httpfetch.DefaultTransport().Do(context.Background(), httpfetch.Request{
		URL:    srv.URL + "/v1/state",
		Header: map[string][]string{"Authorization": {"Bearer tok"}},
	}, 0)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/steal" {
		t.Fatalf("response = %d Location %q, want 302 /steal", resp.StatusCode, resp.Header.Get("Location"))
	}
	if n := followed.Load(); n != 0 {
		t.Fatalf("redirect target hit %d times, want 0", n)
	}
}

func TestHTTPTransportLeavesTheClientUnchanged(t *testing.T) {
	c := &http.Client{}
	_ = httpfetch.HTTPTransport(c)
	if c.CheckRedirect != nil {
		t.Fatal("HTTPTransport set CheckRedirect on the caller's client")
	}
}

func TestContextCancellationAbortsTheRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	_, err := httpfetch.DefaultTransport().Do(ctx, httpfetch.Request{URL: srv.URL}, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestUnknownCredentialsModeIsRefused(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	tr := httpfetch.DefaultTransport()

	if _, err := tr.Do(context.Background(), httpfetch.Request{URL: srv.URL, Credentials: "everywhere"}, 0); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("err = %v, want an unknown credentials mode error", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("server hit %d times for a refused request, want 0", n)
	}
	for _, mode := range []httpfetch.Credentials{"", httpfetch.CredentialsSameOrigin, httpfetch.CredentialsOmit, httpfetch.CredentialsInclude} {
		if _, err := tr.Do(context.Background(), httpfetch.Request{URL: srv.URL, Credentials: mode}, 0); err != nil {
			t.Errorf("credentials %q: %v", mode, err)
		}
	}
}

func TestNewResponseHeader(t *testing.T) {
	src := map[string][]string{"Retry-After": {"30"}, "x-a": {"1", "2"}, "X-A": {"3"}, "X-a": {"4"}, "x-A": {"5"}}
	h := httpfetch.NewResponseHeader(src)
	src["Retry-After"][0] = "changed"
	if got := h.Get("retry-after"); got != "30" {
		t.Errorf(`Get("retry-after") = %q, want 30 (a copy of the input)`, got)
	}
	// Merged names follow the source names in byte order, whatever order the map ranges in, so build the header many times.
	want := []string{"3", "4", "5", "1", "2"}
	for range 50 {
		if got := httpfetch.NewResponseHeader(src).Values("x-a"); !slices.Equal(got, want) {
			t.Fatalf(`Values("x-a") = %q, want %q`, got, want)
		}
	}
	if got := h.Get("X-A"); got != "3, 4, 5, 1, 2" {
		t.Errorf(`Get("X-A") = %q, want the merged values in name order`, got)
	}
	got := h.Values("x-a")
	got[0] = "mutated"
	if slices.Contains(h.Values("x-a"), "mutated") {
		t.Error("Values returned the header's own slice")
	}
	var zero httpfetch.ResponseHeader
	if zero.Get("X") != "" || zero.Values("X") != nil {
		t.Error("the zero ResponseHeader reports a header")
	}
}
