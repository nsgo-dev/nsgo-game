package remotecore

import (
	"net/http"
	"testing"
	"time"
)

func TestParseRetryAfterAndDelayCapping(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	if got := parseRetryAfter("2", now); got != 2*time.Second {
		t.Fatalf("parseRetryAfter(2) = %v, want 2s", got)
	}
	if got := parseRetryAfter("999999999", now); got != maxRetryBackoff {
		t.Fatalf("parseRetryAfter(999999999) = %v, want %v", got, maxRetryBackoff)
	}
	if got := parseRetryAfter("-5", now); got != 0 {
		t.Fatalf("parseRetryAfter(-5) = %v, want 0", got)
	}
	futureDate := now.Add(5 * time.Second).Format(http.TimeFormat)
	if got := parseRetryAfter(futureDate, now); got != 5*time.Second {
		t.Fatalf("parseRetryAfter(futureDate) = %v, want 5s", got)
	}
	farFutureDate := now.Add(24 * time.Hour).Format(http.TimeFormat)
	if got := parseRetryAfter(farFutureDate, now); got != maxRetryBackoff {
		t.Fatalf("parseRetryAfter(farFutureDate) = %v, want %v", got, maxRetryBackoff)
	}
	pastDate := now.Add(-5 * time.Second).Format(http.TimeFormat)
	if got := parseRetryAfter(pastDate, now); got != 0 {
		t.Fatalf("parseRetryAfter(pastDate) = %v, want 0", got)
	}

	// Huge attempt count must cap at maxRetryBackoff without overflowing int64.
	if got := RetryDelay(100*time.Millisecond, 100, 0); got != maxRetryBackoff {
		t.Fatalf("RetryDelay(100ms, 100, 0) = %v, want %v", got, maxRetryBackoff)
	}
	if got := RetryDelay(10*time.Millisecond, 1, 2*time.Second); got != 2*time.Second {
		t.Fatalf("RetryDelay(10ms, 1, 2s) = %v, want 2s", got)
	}
	if got := RetryDelay(10*time.Millisecond, 1, 10*time.Hour); got != maxRetryBackoff {
		t.Fatalf("RetryDelay(10ms, 1, 10h) = %v, want %v", got, maxRetryBackoff)
	}
}

// TestParseHTTPDateMatchesNetHTTP pins the local HTTP date parser, which keeps net/http out of web builds, to net/http's ParseTime.
func TestParseHTTPDateMatchesNetHTTP(t *testing.T) {
	when := time.Date(2026, 12, 21, 12, 0, 5, 0, time.UTC)
	for _, s := range []string{
		when.Format(http.TimeFormat),
		when.Format(time.RFC850),
		when.Format(time.ANSIC),
		"Mon, 21 Dec 2026 12:00:05 UTC",
		"tomorrow",
		"",
	} {
		want, wantErr := http.ParseTime(s)
		got, err := parseHTTPDate(s)
		if !got.Equal(want) || (err == nil) != (wantErr == nil) {
			t.Errorf("parseHTTPDate(%q) = %v, %v; http.ParseTime = %v, %v", s, got, err, want, wantErr)
		}
	}
}
