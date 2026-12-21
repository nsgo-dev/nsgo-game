//go:build !js || !wasm

package client

import (
	"net/http"

	"github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
)

// HTTPTransport returns a Transport backed by c (or http.DefaultClient when c is nil), through httpfetch.HTTPTransport.
// It operates on a shallow copy whose CheckRedirect refuses redirects so bearer tokens are never sent to another host.
func HTTPTransport(c *http.Client) Transport {
	return fetchTransport{t: httpfetch.HTTPTransport(c)}
}
