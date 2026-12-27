package remotecore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultRetryBackoff is the wait before the first retry when none is configured.
const DefaultRetryBackoff = 100 * time.Millisecond

const (
	// maxRetryBackoff caps exponential retry backoff so large retry counts do
	// not overflow time.Duration or stall indefinitely.
	maxRetryBackoff = 30 * time.Second
	// maxThrottleBurst caps the token bucket burst size so throttled downloads
	// stay close to the configured BytesPerSecond rate.
	maxThrottleBurst = 16 * 1024
)

// HTTPStatusError is the error for a response whose status is not the one asked for.
type HTTPStatusError struct {
	StatusCode int
	Status     string
	RetryAfter time.Duration
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %s", e.Status)
}

// HTTPStatus implements pkg/assets's structural HTTP status check for
// player-facing error classification and per-item retry decisions.
func (e *HTTPStatusError) HTTPStatus() int {
	return e.StatusCode
}

// Transient reports whether the same request can succeed later.
func (e *HTTPStatusError) Transient() bool {
	return e.StatusCode == StatusTooManyRequests || e.StatusCode >= 500
}

// NewHTTPStatusError makes the error for resp, with the wait its Retry-After asks for.
func NewHTTPStatusError(resp *Response) *HTTPStatusError {
	return &HTTPStatusError{
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
		RetryAfter: parseRetryAfter(resp.RetryAfter, time.Now()),
	}
}

// RetryAfterFromError returns the wait an HTTPStatusError in err's chain asks for, or 0.
func RetryAfterFromError(err error) time.Duration {
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.RetryAfter
	}
	return 0
}

func parseRetryAfter(header string, now time.Time) time.Duration {
	h := strings.TrimSpace(header)
	if h == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(h, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		if secs > int64(maxRetryBackoff/time.Second) {
			return maxRetryBackoff
		}
		return time.Duration(secs) * time.Second
	}
	if when, err := parseHTTPDate(h); err == nil {
		d := when.Sub(now)
		if d <= 0 {
			return 0
		}
		if d > maxRetryBackoff {
			return maxRetryBackoff
		}
		return d
	}
	return 0
}

// RetryDelay is the wait before the given attempt: base doubled for each attempt after the first, at least retryAfter, and never more than maxRetryBackoff.
func RetryDelay(base time.Duration, attempt int, retryAfter time.Duration) time.Duration {
	if base <= 0 {
		base = DefaultRetryBackoff
	}
	delay := base
	for i := 1; i < attempt && delay < maxRetryBackoff; i++ {
		if delay > maxRetryBackoff/2 {
			delay = maxRetryBackoff
			break
		}
		delay *= 2
	}
	if retryAfter > delay {
		delay = min(retryAfter, maxRetryBackoff)
	}
	return delay
}

// SleepWithContext waits for d and returns early with ctx's error when it ends.
func SleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// IsTransient reports whether sending a request again can help after err: not once its context ended, not for an error matching one of permanent, and for an HTTP status only when it is 429 or 5xx.
func IsTransient(err error, permanent ...error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	for _, p := range permanent {
		if errors.Is(err, p) {
			return false
		}
	}
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.Transient()
	}
	return true
}

// RateLimiter enforces a shared bytes-per-second token bucket cap across
// concurrent downloads.
type RateLimiter struct {
	mu     sync.Mutex
	rate   int64
	burst  int64
	tokens float64
	last   time.Time
}

// NewRateLimiter returns a limiter for bytesPerSecond, or nil, which never waits, when that is not positive.
func NewRateLimiter(bytesPerSecond int64) *RateLimiter {
	if bytesPerSecond <= 0 {
		return nil
	}
	burst := bytesPerSecond / 10
	if burst < 1 {
		burst = 1
	}
	if burst > maxThrottleBurst {
		burst = maxThrottleBurst
	}
	return &RateLimiter{
		rate:  bytesPerSecond,
		burst: burst,
	}
}

// ReadChunkSize caps a single Read call so low byte-rate caps pace smoothly
// and notice context cancellation promptly.
func (l *RateLimiter) ReadChunkSize(bufLen int) int {
	if l == nil || bufLen <= 0 {
		return bufLen
	}
	if int64(bufLen) > l.burst {
		return int(l.burst)
	}
	return bufLen
}

// Wait blocks until n bytes are permitted by the token bucket or ctx is done.
func (l *RateLimiter) Wait(ctx context.Context, n int) error {
	if l == nil || n <= 0 {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	now := time.Now()
	if l.last.IsZero() {
		l.last = now
	} else if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens = min(l.tokens+elapsed*float64(l.rate), float64(l.burst))
		l.last = now
	}
	l.tokens -= float64(n)
	if l.tokens >= 0 {
		l.mu.Unlock()
		return nil
	}
	waitSecs := -l.tokens / float64(l.rate)
	waitDur := max(time.Duration(waitSecs*float64(time.Second)), time.Nanosecond)
	l.mu.Unlock()
	return SleepWithContext(ctx, waitDur)
}
