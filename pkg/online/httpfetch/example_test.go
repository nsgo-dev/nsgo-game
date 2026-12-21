package httpfetch_test

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
)

func ExampleDefaultTransport() {
	tr := httpfetch.DefaultTransport()
	resp, err := tr.Do(context.Background(), httpfetch.Request{
		Method: "POST",
		URL:    "https://api.example.com/v1/runs",
		Header: map[string][]string{
			"Authorization": {"Bearer example-token"},
			"Content-Type":  {"application/json"},
		},
		Body:        []byte(`{"stage":3,"time":91.5}`),
		Credentials: httpfetch.CredentialsOmit,
	}, 64<<10)
	if err != nil {
		panic(err)
	}
	var run struct{ ID string }
	if err := json.Unmarshal(resp.Body, &run); err != nil {
		panic(err)
	}
	fmt.Println(resp.StatusCode, run.ID, resp.Header.Get("Retry-After"))
}

func ExampleTransportFunc() {
	// A fake server for tests of code that takes a Transport.
	fake := httpfetch.TransportFunc(func(_ context.Context, req httpfetch.Request, _ int64) (httpfetch.Response, error) {
		return httpfetch.Response{
			StatusCode: 429,
			Header:     httpfetch.NewResponseHeader(map[string][]string{"Retry-After": {"30"}}),
			Body:       []byte(`{"error":"rate_limited","path":"` + req.URL + `"}`),
		}, nil
	})
	resp, err := fake.Do(context.Background(), httpfetch.Request{URL: "/v1/scores"}, 0)
	if err != nil {
		panic(err)
	}
	fmt.Println(resp.StatusCode, resp.Header.Get("retry-after"), string(resp.Body))
	// Output: 429 30 {"error":"rate_limited","path":"/v1/scores"}
}

func ExampleResponseHeader_Values() {
	h := httpfetch.NewResponseHeader(map[string][]string{"Cache-Control": {"no-store", "private"}})
	fmt.Println(h.Values("cache-control"))
	fmt.Println(h.Get("CACHE-CONTROL"))
	// Output:
	// [no-store private]
	// no-store, private
}
