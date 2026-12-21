package netplay

import (
	"errors"
	"sync"
	"time"
)

// ErrRateLimited is returned by RateLimitMiddleware when a peer exceeds its
// configured packet rate.
var ErrRateLimited = errors.New("net: rate limited")

// RateLimitConfig configures per-peer (and optionally per-MessageID)
// token-bucket rate limiting for RateLimitMiddleware.
type RateLimitConfig struct {
	// PacketsPerSecond is the sustained packet rate allowed per peer (or per
	// (peer, MessageID) pair when PerMessageID is true). Non-positive disables
	// rate limiting.
	PacketsPerSecond float64
	// Burst is the maximum token-bucket burst; defaults to max(1, PacketsPerSecond)
	// when zero or negative and PacketsPerSecond > 0.
	Burst float64
	// PerMessageID, when true, tracks an independent bucket per (PeerID, MessageID)
	// instead of one shared bucket per PeerID.
	PerMessageID bool
	// MessageIDs, when non-empty, restricts rate limiting to packets carrying one
	// of the listed MessageIDs; all other IDs pass through untouched.
	MessageIDs []MessageID
	// Now is the token-bucket clock; nil uses time.Now.
	Now func() time.Time
	// OnLimit, when set, is called whenever a packet is rejected by the limiter.
	OnLimit func(id MessageID, pkt Packet)
}

type peerMsgKey struct {
	peer PeerID
	id   MessageID
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

const maxMiddlewareBuckets = 65536

func consumeTokenBucket(buckets map[peerMsgKey]*tokenBucket, key peerMsgKey, rate, burst float64, now time.Time) bool {
	if rate <= 0 {
		return true
	}
	if burst <= 0 {
		burst = max(1.0, rate)
	}
	b, ok := buckets[key]
	if !ok {
		if len(buckets) >= maxMiddlewareBuckets {
			evictTokenBucket(buckets, now, rate, burst)
		}
		b = &tokenBucket{tokens: burst, last: now}
		buckets[key] = b
	} else {
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens += rate * elapsed
			if b.tokens > burst {
				b.tokens = burst
			}
			b.last = now
		}
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func evictTokenBucket(buckets map[peerMsgKey]*tokenBucket, now time.Time, rate, burst float64) {
	var oldestKey peerMsgKey
	var oldestTime time.Time
	hasOldest := false
	for k, b := range buckets {
		if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 && b.tokens+rate*elapsed >= burst {
			delete(buckets, k)
			return
		}
		if !hasOldest || b.last.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.last
			hasOldest = true
		}
	}
	if hasOldest {
		delete(buckets, oldestKey)
	}
}

// RateLimitMiddleware returns a Router Middleware that enforces per-peer
// token-bucket rate limits configured by cfg. Over-quota packets are rejected
// without invoking next, returning ErrRateLimited (or
// StatusError(CodeRateLimited, "rate limited") for KindRPCRequest so RPC
// callers receive a structured CodeRateLimited reply).
func RateLimitMiddleware(cfg RateLimitConfig) Middleware {
	var filter map[MessageID]struct{}
	if len(cfg.MessageIDs) > 0 {
		filter = make(map[MessageID]struct{}, len(cfg.MessageIDs))
		for _, id := range cfg.MessageIDs {
			filter[id] = struct{}{}
		}
	}
	var (
		mu      sync.Mutex
		buckets = make(map[peerMsgKey]*tokenBucket)
	)
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	onLimit := cfg.OnLimit
	rate := cfg.PacketsPerSecond
	burst := cfg.Burst
	perID := cfg.PerMessageID

	return func(next Handler) Handler {
		return func(id MessageID, pkt Packet) error {
			if rate <= 0 {
				return next(id, pkt)
			}
			if filter != nil {
				if _, ok := filter[id]; !ok {
					return next(id, pkt)
				}
			}
			key := peerMsgKey{peer: pkt.From}
			if perID {
				key.id = id
			}
			mu.Lock()
			allowed := consumeTokenBucket(buckets, key, rate, burst, nowFn())
			mu.Unlock()
			if !allowed {
				if onLimit != nil {
					onLimit(id, pkt)
				}
				if id == KindRPCRequest {
					return StatusError(CodeRateLimited, "rate limited")
				}
				return ErrRateLimited
			}
			return next(id, pkt)
		}
	}
}

// RPCRateLimit configures the sustained request rate and burst for one RPC
// method in RPCRateLimitConfig.Methods.
type RPCRateLimit struct {
	// RequestsPerSecond is the sustained RPC rate allowed per peer for this method.
	RequestsPerSecond float64
	// Burst is the maximum token-bucket burst; defaults to max(1, RequestsPerSecond)
	// when zero or negative and RequestsPerSecond > 0.
	Burst float64
}

// RPCRateLimitConfig configures per-peer and per-method token-bucket rate
// limiting for KindRPCRequest packets handled by a Router.
type RPCRateLimitConfig struct {
	// RequestsPerSecond is the default sustained RPC request rate per peer (or
	// per (peer, method) when PerMethod is true) for methods not overridden in
	// Methods. Non-positive disables the default bucket.
	RequestsPerSecond float64
	// Burst is the default token-bucket burst; defaults to max(1, RequestsPerSecond)
	// when zero or negative and RequestsPerSecond > 0.
	Burst float64
	// PerMethod, when true, tracks an independent default bucket per
	// (PeerID, method) instead of one shared bucket per PeerID.
	PerMethod bool
	// Methods configures per-RPC-method limits overriding the default bucket
	// for those method IDs.
	Methods map[MessageID]RPCRateLimit
	// Now is the token-bucket clock; nil uses time.Now.
	Now func() time.Time
	// OnLimit, when set, is called whenever an RPC request is rejected.
	OnLimit func(peer PeerID, method MessageID, requestID uint64)
}

// RPCRateLimitMiddleware returns a Router Middleware that enforces per-peer
// and per-method rate limits on KindRPCRequest packets before invoking RPC
// handlers. Non-RPC packets pass through unchanged. Over-quota requests return
// StatusError(CodeRateLimited, "rate limited") without calling next; Router
// sends a CodeRateLimited RPC response to the caller and does not cache the
// rejection.
func RPCRateLimitMiddleware(cfg RPCRateLimitConfig) Middleware {
	var methods map[MessageID]RPCRateLimit
	if len(cfg.Methods) > 0 {
		methods = make(map[MessageID]RPCRateLimit, len(cfg.Methods))
		for k, v := range cfg.Methods {
			methods[k] = v
		}
	}
	var (
		mu      sync.Mutex
		buckets = make(map[peerMsgKey]*tokenBucket)
	)
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	defaultRate := cfg.RequestsPerSecond
	defaultBurst := cfg.Burst
	perMethod := cfg.PerMethod
	onLimit := cfg.OnLimit

	return func(next Handler) Handler {
		return func(id MessageID, pkt Packet) error {
			if id != KindRPCRequest {
				return next(id, pkt)
			}
			method, reqID, _, err := DecodeRPCRequest(pkt.Payload)
			if err != nil {
				// Let the RPC route reject malformed envelopes with ErrInvalidPacket.
				return next(id, pkt)
			}
			rate := defaultRate
			burst := defaultBurst
			key := peerMsgKey{peer: pkt.From}
			if override, ok := methods[method]; ok {
				rate = override.RequestsPerSecond
				burst = override.Burst
				key.id = method
			} else if perMethod {
				key.id = method
			}
			if rate <= 0 {
				return next(id, pkt)
			}
			mu.Lock()
			allowed := consumeTokenBucket(buckets, key, rate, burst, nowFn())
			mu.Unlock()
			if !allowed {
				if onLimit != nil {
					onLimit(pkt.From, method, reqID)
				}
				return StatusError(CodeRateLimited, "rate limited")
			}
			return next(id, pkt)
		}
	}
}

// MaxPayloadMiddleware returns a Router Middleware that rejects packets whose
// payload (after stripping the leading MessageID envelope) exceeds maxBytes
// without invoking next. Non-positive maxBytes disables the limit.
//
// Oversized KindRPCRequest packets return StatusError(CodeInvalidArgument,
// "payload too large") so RPC callers receive a structured error response; all
// other oversized packets return ErrPayloadTooLarge.
func MaxPayloadMiddleware(maxBytes int) Middleware {
	return func(next Handler) Handler {
		return func(id MessageID, pkt Packet) error {
			if maxBytes > 0 && len(pkt.Payload) > maxBytes {
				if id == KindRPCRequest {
					return StatusError(CodeInvalidArgument, "payload too large")
				}
				return ErrPayloadTooLarge
			}
			return next(id, pkt)
		}
	}
}
