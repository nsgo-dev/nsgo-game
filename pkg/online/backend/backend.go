// Package backend is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package backend composes online service handlers and compiled game RPCs in one embeddable HTTP handler.
package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

// maxRPCBody is the largest JSON request body an RPC accepts.
const maxRPCBody = 1 << 20

// DefaultMaxRateLimitBuckets is the default cap on distinct client addresses
// tracked in memory by each rate limiter when Options.MaxRateLimitBuckets is zero.
const DefaultMaxRateLimitBuckets = 10_000

// RateLimit limits how many requests one client address may make within Window.
// Both Limit and Window must be positive when configured; the zero value leaves
// the limit disabled.
type RateLimit struct {
	// Limit is the maximum burst of requests allowed per client address within Window.
	Limit int
	// Window is the rolling duration over which Limit refills.
	Window time.Duration
}

// Options configures CORS and per-client rate limiting on a Backend.
type Options struct {
	// AllowedOrigins lists the web origins (such as "https://play.example.com")
	// allowed to call composed RPC routes from a browser. Entries are validated
	// with the same rules as the self-hosted online services: http or https
	// scheme, non-empty host, no path, query, fragment, userinfo, wildcard or
	// duplicate. When empty, cross-origin RPC preflight requests are refused
	// with 403 and no Access-Control-Allow-Origin header is sent.
	AllowedOrigins []string

	// RateLimit sets an optional per-client-address rate limit applied to every
	// non-preflight request handled by the backend (both mounted services and
	// RPCs). When zero, general rate limiting is disabled.
	RateLimit RateLimit

	// GuestCreateRateLimit sets an optional, separate per-client-address rate
	// limit for guest account creation routes (POST .../v1/guest on any mounted
	// accounts service, or the paths listed in GuestCreatePaths). When set, it
	// is enforced independently of RateLimit so guest-creation bursts can be
	// capped tightly without starving normal RPCs or mounted routes. When zero,
	// guest creation uses RateLimit if configured.
	GuestCreateRateLimit RateLimit

	// GuestCreatePaths optionally overrides the exact POST request paths (such
	// as "/accounts/v1/guest") subject to GuestCreateRateLimit. Each entry must
	// be a clean path starting with "/". When empty, POST requests whose cleaned
	// path is "/v1/guest" or ends with "/v1/guest" are matched.
	GuestCreatePaths []string

	// TrustedProxies lists reverse-proxy IP addresses or CIDR ranges (such as
	// "127.0.0.1" or "10.0.0.0/8") whose X-Forwarded-For header is trusted when
	// determining the client address for rate limiting. When empty,
	// X-Forwarded-For is ignored and r.RemoteAddr is always used.
	TrustedProxies []string

	// MaxRateLimitBuckets caps the number of distinct client-address buckets
	// tracked in memory per limiter so floods from random addresses cannot grow
	// memory without bound. Zero uses DefaultMaxRateLimitBuckets.
	MaxRateLimitBuckets int

	// Now returns the current time for rate-limit windows. Nil uses time.Now.
	Now func() time.Time
}

// Caller identifies the authenticated account invoking an RPC.
type Caller struct{ AccountID string }

// RPCFunc handles one game-defined JSON RPC.
type RPCFunc func(context.Context, Caller, json.RawMessage) (any, error)

// BeforeHook runs after RPC authentication and JSON decoding, before the game RPC. It returns a replacement JSON value, nil to keep the body unchanged, or an error. A StatusError exposes a safe 4xx or 5xx response to the caller; a replacement that is not valid JSON is answered with 500, as any other error is.
type BeforeHook func(context.Context, Caller, string, json.RawMessage) (json.RawMessage, error)

// AfterHook runs after a game RPC returns a result and before that result is encoded. It cannot change the response or reject the call.
type AfterHook func(context.Context, Caller, string, json.RawMessage, any)

// StatusError lets a game RPC choose its HTTP error status. Its message is sent to the client, so it must be safe to show.
type StatusError struct {
	Code int
	Err  error
}

// Error returns the wrapped error's message, or the status text when Err is nil.
func (e StatusError) Error() string {
	if e.Err == nil {
		return http.StatusText(e.Code)
	}
	return e.Err.Error()
}

// Unwrap returns the wrapped error.
func (e StatusError) Unwrap() error { return e.Err }

// Backend is an embeddable service mux. Hooks and service-specific auth remain owned by the mounted handlers, while RPC authorization is supplied by the auth function given to New or NewWithOptions. Register mounts and RPCs before serving; registration is not safe to run concurrently with itself or with ServeHTTP.
type Backend struct {
	mux             *http.ServeMux
	rpcMux          *http.ServeMux
	auth            func(*http.Request) (Caller, error)
	mounts          map[string]struct{}
	rpcs            map[string]struct{}
	realtimeMounted bool
	before          []BeforeHook
	after           []AfterHook
	allowedOrigins  map[string]bool
	limiter         *rateLimiter
	guestLimiter    *rateLimiter
	guestPaths      map[string]struct{}
	trustedProxies  []netip.Prefix
	now             func() time.Time
}

// New returns an empty backend with no allowed browser origins and no rate
// limiting. Auth is required for RPC calls and may inspect the request's bearer
// token using the application's verifier. Use NewWithOptions to configure CORS
// for RPCs or per-client rate limiting.
func New(auth func(*http.Request) (Caller, error)) *Backend {
	b, err := NewWithOptions(auth, Options{})
	if err != nil {
		panic(err)
	}
	return b
}

// NewWithOptions returns an empty backend configured with opts. It validates
// opts.AllowedOrigins, rate limits, guest paths, bucket cap, and trusted
// proxies, returning an error if any setting is invalid.
func NewWithOptions(auth func(*http.Request) (Caller, error), opts Options) (*Backend, error) {
	if err := cors.ValidateOrigins(opts.AllowedOrigins); err != nil {
		return nil, fmt.Errorf("backend: %w", err)
	}
	if err := validateRateLimit("rateLimit", opts.RateLimit); err != nil {
		return nil, err
	}
	if err := validateRateLimit("guestCreateRateLimit", opts.GuestCreateRateLimit); err != nil {
		return nil, err
	}
	if opts.MaxRateLimitBuckets < 0 {
		return nil, errors.New("backend: maxRateLimitBuckets must be non-negative")
	}
	maxBuckets := opts.MaxRateLimitBuckets
	if maxBuckets == 0 {
		maxBuckets = DefaultMaxRateLimitBuckets
	}
	guestPaths, err := parseGuestPaths(opts.GuestCreatePaths)
	if err != nil {
		return nil, err
	}
	trustedProxies, err := parseTrustedProxies(opts.TrustedProxies)
	if err != nil {
		return nil, err
	}

	origins := slices.Clone(opts.AllowedOrigins)
	allowedSet := make(map[string]bool, len(origins))
	for _, o := range origins {
		allowedSet[o] = true
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	mux := http.NewServeMux()
	rpcMux := http.NewServeMux()
	rpcHandler := cors.Wrap(rpcMux, cors.Policy{
		Origins: origins,
		Methods: []string{http.MethodPost},
		Headers: []string{"Authorization", "Content-Type"},
	})
	mux.Handle("/v1/rpc/", rpcHandler)

	var limiter, guestLimiter *rateLimiter
	if opts.RateLimit.Limit > 0 {
		limiter = newRateLimiter(opts.RateLimit, maxBuckets)
	}
	if opts.GuestCreateRateLimit.Limit > 0 {
		guestLimiter = newRateLimiter(opts.GuestCreateRateLimit, maxBuckets)
	}

	return &Backend{
		mux:            mux,
		rpcMux:         rpcMux,
		auth:           auth,
		mounts:         make(map[string]struct{}),
		rpcs:           make(map[string]struct{}),
		allowedOrigins: allowedSet,
		limiter:        limiter,
		guestLimiter:   guestLimiter,
		guestPaths:     guestPaths,
		trustedProxies: trustedProxies,
		now:            nowFn,
	}, nil
}

// Mount mounts an existing service handler below prefix, such as /accounts/. The handler sees request paths with the prefix removed. A prefix without a trailing slash gets one; a prefix of "/", one that is not a clean path, one under /v1/rpc/, or one with characters other than letters, digits, '-', '_', '.' and '/' is refused, as is a prefix mounted twice.
func (b *Backend) Mount(prefix string, h http.Handler) error {
	if b == nil || b.mux == nil || h == nil || !strings.HasPrefix(prefix, "/") || prefix == "/" || !validPath(prefix) {
		return errors.New("backend: invalid mount")
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	if path.Clean(prefix)+"/" != prefix || strings.HasPrefix(prefix, "/v1/rpc/") {
		return errors.New("backend: invalid mount")
	}
	if b.mounts == nil {
		b.mounts = make(map[string]struct{})
	}
	if _, exists := b.mounts[prefix]; exists {
		return errors.New("backend: duplicate mount")
	}
	if b.realtimeMounted && isRealtimePrefix(prefix) {
		return errors.New("backend: duplicate mount")
	}
	b.mux.Handle(prefix, http.StripPrefix(strings.TrimSuffix(prefix, "/"), h))
	b.mounts[prefix] = struct{}{}
	return nil
}

func isRealtimePrefix(prefix string) bool {
	return strings.HasPrefix(prefix, "/v1/socket/") || strings.HasPrefix(prefix, "/v1/notifications/")
}

// MountRealtime wires a realtime service handler (such as realtime.Service.Handler) directly onto the combined server's /v1/socket and /v1/notifications routes without stripping a prefix. Register it before serving; calling it with a nil handler, calling it twice, or colliding with an existing mount returns an error.
func (b *Backend) MountRealtime(h http.Handler) error {
	if b == nil || b.mux == nil || h == nil {
		return errors.New("backend: invalid realtime mount")
	}
	if b.realtimeMounted {
		return errors.New("backend: duplicate realtime mount")
	}
	for prefix := range b.mounts {
		if isRealtimePrefix(prefix) {
			return errors.New("backend: duplicate mount")
		}
	}
	b.mux.Handle("/v1/socket", h)
	b.mux.Handle("/v1/notifications", h)
	b.mux.Handle("/v1/notifications/", h)
	b.realtimeMounted = true
	return nil
}

// MountSocial mounts a social service HTTP handler (such as social.Service.Handler) directly at /v1/friends, /v1/friends/, /v1/groups and /v1/groups/ without stripping the prefixes. It returns an error when h is nil or either prefix has already been mounted.
func (b *Backend) MountSocial(h http.Handler) error {
	if b == nil || b.mux == nil || h == nil {
		return errors.New("backend: invalid mount")
	}
	if b.mounts == nil {
		b.mounts = make(map[string]struct{})
	}
	prefixes := []string{"/v1/friends/", "/v1/groups/"}
	for _, prefix := range prefixes {
		if _, exists := b.mounts[prefix]; exists {
			return errors.New("backend: duplicate mount")
		}
	}
	for _, prefix := range prefixes {
		b.mux.Handle(strings.TrimSuffix(prefix, "/"), h)
		b.mux.Handle(prefix, h)
		b.mounts[prefix] = struct{}{}
	}
	return nil
}

// AddBeforeHook registers a hook for every RPC. Hooks run in registration order. Register hooks before serving; registration is not safe to run concurrently with ServeHTTP.
func (b *Backend) AddBeforeHook(fn BeforeHook) error {
	if b == nil || b.mux == nil || fn == nil {
		return errors.New("backend: invalid before hook")
	}
	b.before = append(b.before, fn)
	return nil
}

// AddAfterHook registers a hook for every successful RPC. Hooks run in registration order after the RPC returns and before its result is encoded. Register hooks before serving; registration is not safe to run concurrently with ServeHTTP.
func (b *Backend) AddAfterHook(fn AfterHook) error {
	if b == nil || b.mux == nil || fn == nil {
		return errors.New("backend: invalid after hook")
	}
	b.after = append(b.after, fn)
	return nil
}

// RPC registers POST /v1/rpc/name. Name is made of letters, digits, '-', '_' and '.', is not "." or "..", and each name is registered once.
//
// The handler's result is encoded as JSON. A StatusError with a 4xx or 5xx code is answered with that code and its message; any other error is answered with 500 and a generic message, so internal error text never reaches the client.
func (b *Backend) RPC(name string, fn RPCFunc) error {
	if b == nil || b.mux == nil || b.rpcMux == nil || fn == nil || name == "" || name == "." || name == ".." || strings.Contains(name, "/") || !validPath(name) {
		return errors.New("backend: invalid rpc")
	}
	if b.rpcs == nil {
		b.rpcs = make(map[string]struct{})
	}
	if _, exists := b.rpcs[name]; exists {
		return errors.New("backend: duplicate rpc")
	}
	b.rpcs[name] = struct{}{}
	b.rpcMux.HandleFunc("POST /v1/rpc/"+name, func(w http.ResponseWriter, r *http.Request) {
		if b.auth == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		caller, err := b.auth(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRPCBody))
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		for _, hook := range b.before {
			rewritten, err := hook(r.Context(), caller, name, raw)
			if err != nil {
				writeRPCError(w, err)
				return
			}
			if rewritten == nil {
				continue
			}
			if !json.Valid(rewritten) {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			raw = rewritten
		}
		result, err := fn(r.Context(), caller, raw)
		if err != nil {
			writeRPCError(w, err)
			return
		}
		for _, hook := range b.after {
			hook(r.Context(), caller, name, raw, result)
		}
		body, err := json.Marshal(result)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(append(body, '\n'))
	})
	return nil
}

func writeRPCError(w http.ResponseWriter, err error) {
	var status StatusError
	if errors.As(err, &status) && status.Code >= 400 && status.Code <= 599 {
		http.Error(w, status.Error(), status.Code)
		return
	}
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// ServeHTTP serves mounted services and RPCs, enforcing any configured rate
// limits and applying CORS handling to RPC routes.
func (b *Backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if b == nil || b.mux == nil {
		http.NotFound(w, r)
		return
	}
	if !isCORSPreflight(r) {
		if lim := b.rateLimiterFor(r); lim != nil {
			now := time.Now
			if b.now != nil {
				now = b.now
			}
			if ok, wait := lim.allow(b.clientAddr(r), now()); !ok {
				b.writeRateLimited(w, r, wait)
				return
			}
		}
	}
	b.mux.ServeHTTP(w, r)
}

// validPath reports whether s holds only characters that ServeMux treats literally, so a mount or RPC name can never become a wildcard pattern.
func validPath(s string) bool {
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '/':
		default:
			return false
		}
	}
	return true
}
