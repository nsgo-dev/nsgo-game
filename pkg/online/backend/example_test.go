package backend_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/backend"
)

// A Backend serves mounted service handlers and authenticated game RPCs from one handler.
func ExampleBackend() {
	b := backend.New(func(r *http.Request) (backend.Caller, error) {
		if r.Header.Get("Authorization") != "Bearer ana-token" {
			return backend.Caller{}, errors.New("bad token")
		}
		return backend.Caller{AccountID: "ana"}, nil
	})
	_ = b.Mount("/status", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok at", r.URL.Path)
	}))
	_ = b.RPC("add", func(_ context.Context, c backend.Caller, raw json.RawMessage) (any, error) {
		var in struct{ A, B int }
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, backend.StatusError{Code: http.StatusBadRequest, Err: errors.New("want two numbers")}
		}
		return map[string]any{"account": c.AccountID, "sum": in.A + in.B}, nil
	})

	call := func(method, target, body, token string) {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		fmt.Println(rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	call("GET", "/status/health", "", "")
	call("POST", "/v1/rpc/add", `{"A":2,"B":3}`, "ana-token")
	call("POST", "/v1/rpc/add", `[1,2]`, "ana-token")
	call("POST", "/v1/rpc/add", `{"A":2,"B":3}`, "")
	// Output:
	// 200 ok at /health
	// 200 {"account":"ana","sum":5}
	// 400 want two numbers
	// 401 unauthorized
}
