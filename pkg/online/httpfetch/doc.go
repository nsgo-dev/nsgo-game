// Package httpfetch is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package httpfetch is a small HTTP client transport for a game's own HTTP APIs that keeps net/http, net and crypto/tls out of web builds. On native targets DefaultTransport uses net/http; on js/wasm it uses the browser's fetch API through syscall/js and never imports net/http, so a web game that only calls a handful of JSON routes does not ship the Go HTTP and TLS stack.
//
// A Transport sends one Request and reads the whole response body into Response.Body, up to a byte limit: a response past it fails with an error wrapping ErrResponseTooLarge. Cancelling the context aborts the request (through an AbortController on js/wasm).
//
// Redirects are never followed, so a bearer token in a request header is never sent to another host. On native targets the 3xx response itself is returned, with its status and headers. On js/wasm the browser hides a redirect from the page (an opaque redirect), and Do returns an error wrapping ErrRedirect.
//
// Request.Credentials sets the fetch credentials mode on js/wasm. The zero value is CredentialsSameOrigin, the Fetch API's default: cookies and HTTP authentication go only to the page's own origin. Native targets ignore the mode and send no cookies unless the http.Client passed to HTTPTransport has a cookie jar.
//
// On js/wasm, Response.Header holds only the headers the browser exposes to the page: for a cross-origin request, the CORS-safelisted response headers and those the server names in Access-Control-Expose-Headers. A fetch shim whose Headers object has get but not entries exposes only Content-Length, Content-Type and Retry-After.
package httpfetch
