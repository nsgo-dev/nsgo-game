package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// maxRetryBackoff caps exponential retry backoff so large retry counts do
	// not overflow time.Duration or stall indefinitely.
	maxRetryBackoff = 30 * time.Second
	// maxThrottleBurst caps the token bucket burst size so throttled downloads
	// stay close to the configured BytesPerSecond rate.
	maxThrottleBurst = 16 * 1024
)

type remoteHTTPStatusError struct {
	statusCode int
	status     string
	retryAfter time.Duration
}

func (e *remoteHTTPStatusError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %s", e.status)
}

// HTTPStatus implements pkg/assets's structural HTTP status check for
// player-facing error classification and per-item retry decisions.
func (e *remoteHTTPStatusError) HTTPStatus() int {
	return e.statusCode
}

func (e *remoteHTTPStatusError) retryable() bool {
	return e.statusCode == http.StatusTooManyRequests || e.statusCode >= 500
}

func newHTTPStatusError(resp *http.Response) *remoteHTTPStatusError {
	return &remoteHTTPStatusError{
		statusCode: resp.StatusCode,
		status:     resp.Status,
		retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
	}
}

func retryAfterFromError(err error) time.Duration {
	var statusErr *remoteHTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.retryAfter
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
	if when, err := http.ParseTime(h); err == nil {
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

func retryDelay(base time.Duration, attempt int, retryAfter time.Duration) time.Duration {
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

func sleepWithContext(ctx context.Context, d time.Duration) error {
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

func isRetryableRemoteError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, ErrHashMismatch) ||
		errors.Is(err, ErrSizeMismatch) ||
		errors.Is(err, ErrPackTooLarge) ||
		errors.Is(err, ErrInvalidSignature) ||
		errors.Is(err, ErrCorruptPack) ||
		errors.Is(err, ErrIncompatibleBuild) {
		return false
	}
	var statusErr *remoteHTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.retryable()
	}
	return true
}

// rateLimiter enforces a shared bytes-per-second token bucket cap across
// concurrent downloads.
type rateLimiter struct {
	mu     sync.Mutex
	rate   int64
	burst  int64
	tokens float64
	last   time.Time
}

func newRateLimiter(bytesPerSecond int64) *rateLimiter {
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
	return &rateLimiter{
		rate:  bytesPerSecond,
		burst: burst,
	}
}

// readChunkSize caps a single Read call so low byte-rate caps pace smoothly
// and notice context cancellation promptly.
func (l *rateLimiter) readChunkSize(bufLen int) int {
	if l == nil || bufLen <= 0 {
		return bufLen
	}
	if int64(bufLen) > l.burst {
		return int(l.burst)
	}
	return bufLen
}

// wait blocks until n bytes are permitted by the token bucket or ctx is done.
func (l *rateLimiter) wait(ctx context.Context, n int) error {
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
	return sleepWithContext(ctx, waitDur)
}
