//go:build js && wasm

package remote

import (
	"context"
	"strings"
	"syscall/js"
	"testing"
)

func TestDLCManagerFetchesItsCatalogThroughTheBrowser(t *testing.T) {
	g := js.Global()
	orig := g.Get("fetch")
	t.Cleanup(func() { g.Set("fetch", orig); g.Delete("__fetchURL") })
	g.Set("fetch", g.Get("Function").New("url", `globalThis.__fetchURL = url; return Promise.resolve(new Response("gone", {status: 404, statusText: "Not Found"}));`))

	d := NewDLCManager(DLCOptions{})
	_, err := d.FetchCatalog(context.Background(), "https://cdn.example.com/dlc/catalog.json")
	if err == nil || !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("FetchCatalog err = %v, want the 404 from fetch", err)
	}
	if url := g.Get("__fetchURL").String(); url != "https://cdn.example.com/dlc/catalog.json" {
		t.Errorf("url = %q", url)
	}
}
