package servicehealth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// passThrough stands for a wrapper such as a CORS policy that hands the same request to the mux.
func passThrough(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { next.ServeHTTP(w, r) })
}

func TestRequestsCountByRouteAndStatus(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/signin/email", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ok") == "" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("{}"))
	})
	mux.HandleFunc("GET /v1/saves/{slot}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusContinue)
		w.WriteHeader(http.StatusNoContent)
	})
	var q servicehealth.Requests
	h := q.Wrap(passThrough(mux))
	for _, req := range []struct{ method, target string }{
		{http.MethodPost, "/v1/signin/email?ok=1"},
		{http.MethodPost, "/v1/signin/email?ok=1"},
		{http.MethodPost, "/v1/signin/email"},
		{http.MethodGet, "/v1/saves/main"},
		{http.MethodGet, "/v1/saves/other"},
		{http.MethodGet, "/no/such/route"},
	} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(req.method, req.target, nil))
	}
	if got := q.Codes("POST /v1/signin/email"); len(got) != 2 || got[200] != 2 || got[401] != 1 {
		t.Fatalf("Codes(sign-in) = %v", got)
	}
	if got := q.Codes("GET /v1/saves/{slot}"); len(got) != 1 || got[204] != 2 {
		t.Fatalf("Codes(saves) = %v, want the final status, not the 1xx", got)
	}
	if got := q.Codes(servicehealth.UnmatchedRoute); got[404] != 1 {
		t.Fatalf("Codes(unmatched) = %v", got)
	}
	if got := q.Codes("GET /v1/never"); len(got) != 0 {
		t.Fatalf("Codes(never served) = %v", got)
	}

	var b strings.Builder
	q.Collect(context.Background(), &b)
	out := b.String()
	for _, line := range []string{
		"# TYPE nsgo_http_requests_total counter\n",
		`nsgo_http_requests_total{route="GET /v1/saves/{slot}",code="204"} 2` + "\n",
		`nsgo_http_requests_total{route="POST /v1/signin/email",code="200"} 2` + "\n",
		`nsgo_http_requests_total{route="POST /v1/signin/email",code="401"} 1` + "\n",
		`nsgo_http_requests_total{route="unmatched",code="404"} 1` + "\n",
		"# TYPE nsgo_http_request_duration_seconds histogram\n",
		`nsgo_http_request_duration_seconds_bucket{route="POST /v1/signin/email",le="+Inf"} 3` + "\n",
		`nsgo_http_request_duration_seconds_count{route="POST /v1/signin/email"} 3` + "\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("Collect is missing %q in\n%s", line, out)
		}
	}
	// Routes come out sorted, so a scrape is stable from one call to the next.
	if strings.Index(out, `route="GET /v1/saves/{slot}"`) > strings.Index(out, `route="POST /v1/signin/email"`) {
		t.Errorf("routes out of order:\n%s", out)
	}
}

func TestRequestsHistogramBuckets(t *testing.T) {
	var q servicehealth.Requests
	q.Observe("GET /x", 200, 3*time.Millisecond)
	q.Observe("GET /x", 200, 300*time.Millisecond)
	q.Observe("GET /x", 500, 30*time.Second)
	var b strings.Builder
	q.Collect(context.Background(), &b)
	out := b.String()
	for _, line := range []string{
		`nsgo_http_request_duration_seconds_bucket{route="GET /x",le="0.005"} 1`,
		`nsgo_http_request_duration_seconds_bucket{route="GET /x",le="0.25"} 1`,
		`nsgo_http_request_duration_seconds_bucket{route="GET /x",le="0.5"} 2`,
		`nsgo_http_request_duration_seconds_bucket{route="GET /x",le="10"} 2`,
		`nsgo_http_request_duration_seconds_bucket{route="GET /x",le="+Inf"} 3`,
	} {
		if !strings.Contains(out, line+"\n") {
			t.Errorf("Collect is missing %q in\n%s", line, out)
		}
	}
}

func TestLabelEscapes(t *testing.T) {
	if got, want := servicehealth.Label("route", "a\"b\\c\nd"), `route="a\"b\\c\nd"`; got != want {
		t.Fatalf("Label = %s, want %s", got, want)
	}
}
