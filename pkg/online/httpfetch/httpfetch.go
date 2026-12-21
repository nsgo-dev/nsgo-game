package httpfetch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// DefaultMaxResponseBytes is the response body limit Transport.Do applies when its maxBytes argument is zero or negative (4 MiB).
const DefaultMaxResponseBytes int64 = 4 << 20

var (
	// ErrResponseTooLarge reports that a response body, or its declared Content-Length, exceeds the maxBytes limit passed to Transport.Do.
	ErrResponseTooLarge = errors.New("httpfetch: response exceeds size limit")
	// ErrRedirect reports, on js/wasm, that the server answered with a redirect, which the transport does not follow. Native transports return the 3xx response instead.
	ErrRedirect = errors.New("httpfetch: redirect not followed")
)

// Credentials is the fetch credentials mode of a request: whether the browser sends cookies and HTTP authentication with it, and accepts cookies from its response. Native transports ignore it.
type Credentials string

// The credentials modes of the Fetch API. The zero value means CredentialsSameOrigin.
const (
	// CredentialsSameOrigin sends credentials only to the page's own origin, the Fetch API's default.
	CredentialsSameOrigin Credentials = "same-origin"
	// CredentialsOmit never sends credentials.
	CredentialsOmit Credentials = "omit"
	// CredentialsInclude sends credentials to any origin; a cross-origin server must answer with Access-Control-Allow-Credentials: true and an explicit Access-Control-Allow-Origin.
	CredentialsInclude Credentials = "include"
)

// mode returns the fetch credentials value for c, or an error for an unknown mode.
func (c Credentials) mode() (string, error) {
	switch c {
	case "":
		return string(CredentialsSameOrigin), nil
	case CredentialsSameOrigin, CredentialsOmit, CredentialsInclude:
		return string(c), nil
	}
	return "", fmt.Errorf("httpfetch: unknown credentials mode %q", string(c))
}

// Request is one HTTP request passed to a Transport.
type Request struct {
	// Method is the HTTP method, such as "GET" or "POST"; empty means GET.
	Method string
	// URL is the absolute request URL, including any escaped path and query string.
	URL string
	// Header holds the request headers; each value of a name is sent. Browsers refuse to set forbidden headers such as Host, Cookie and Content-Length.
	Header map[string][]string
	// Body is the optional request body.
	Body []byte
	// Credentials is the fetch credentials mode on js/wasm; zero means CredentialsSameOrigin. Do fails for a value that is not one of the Credentials constants, on every target.
	Credentials Credentials
}

// Response is an HTTP response returned by a Transport.
type Response struct {
	// StatusCode is the HTTP status code.
	StatusCode int
	// Header holds the response headers.
	Header ResponseHeader
	// Body is the whole response body, at most the maxBytes passed to Transport.Do.
	Body []byte
}

// ResponseHeader is a read-only, case-insensitive view of response headers. The zero value has no headers.
type ResponseHeader struct {
	values map[string][]string // keyed by lowercase name
}

// NewResponseHeader returns a ResponseHeader holding a copy of h, merging names that differ only in case. The merged values follow the source names in byte order (so "X-A" before "x-a"), each name's values in their own order, so Get and Values do not depend on map iteration. Custom transports and tests use it to build a Response.
func NewResponseHeader(h map[string][]string) ResponseHeader {
	if len(h) == 0 {
		return ResponseHeader{}
	}
	values := make(map[string][]string, len(h))
	for _, name := range slices.Sorted(maps.Keys(h)) {
		key := strings.ToLower(name)
		values[key] = append(values[key], h[name]...)
	}
	return ResponseHeader{values: values}
}

// Get returns the values of the named header joined with ", ", as the Fetch API's Headers.get does, or "" when it is absent.
func (h ResponseHeader) Get(name string) string {
	return strings.Join(h.values[strings.ToLower(name)], ", ")
}

// Values returns a copy of the named header's values, or nil when it is absent. On js/wasm the browser combines repeated headers, so a name has at most one value.
func (h ResponseHeader) Values(name string) []string {
	return slices.Clone(h.values[strings.ToLower(name)])
}

// Transport executes one HTTP request and reads its response body, up to maxBytes (DefaultMaxResponseBytes when maxBytes is zero or negative).
// Implementations must respect ctx cancellation, must not follow HTTP redirects (so bearer tokens are never forwarded), and must return an error wrapping ErrResponseTooLarge when the response body exceeds maxBytes.
type Transport interface {
	Do(ctx context.Context, req Request, maxBytes int64) (Response, error)
}

// TransportFunc adapts a function to Transport.
type TransportFunc func(ctx context.Context, req Request, maxBytes int64) (Response, error)

// Do calls f(ctx, req, maxBytes).
func (f TransportFunc) Do(ctx context.Context, req Request, maxBytes int64) (Response, error) {
	return f(ctx, req, maxBytes)
}

// DefaultTransport returns the platform default Transport: net/http (http.DefaultClient with redirects refused) on native targets and the browser fetch API on js/wasm.
func DefaultTransport() Transport {
	return defaultTransport()
}

// limit returns the body limit Do applies for maxBytes.
func limit(maxBytes int64) int64 {
	if maxBytes <= 0 {
		return DefaultMaxResponseBytes
	}
	return maxBytes
}
