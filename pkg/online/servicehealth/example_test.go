package servicehealth_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// A service wraps its player handler in a Requests, gives a Health its readiness check and collectors, and mounts the probes on a listener players do not reach, here an admin mux.
func Example() {
	players := http.NewServeMux()
	players.HandleFunc("GET /v1/hello", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") })
	var requests servicehealth.Requests
	handler := requests.Wrap(players)

	// In a daemon, Ready is the store's db.PingContext.
	health := servicehealth.New(func(context.Context) error { return nil })
	health.AddCollector(requests.Collect)
	admin := http.NewServeMux()
	health.Register(admin)

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/hello", nil))
	ready := httptest.NewRecorder()
	admin.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	scrape := httptest.NewRecorder()
	admin.ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	fmt.Print(ready.Body.String())
	for _, line := range strings.Split(scrape.Body.String(), "\n") {
		if strings.HasPrefix(line, "nsgo_http_requests_total") {
			fmt.Println(line)
		}
	}
	// Output:
	// ready
	// nsgo_http_requests_total{route="GET /v1/hello",code="200"} 1
}
