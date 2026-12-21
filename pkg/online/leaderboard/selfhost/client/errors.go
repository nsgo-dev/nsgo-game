package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
)

// Sentinel errors matching the self-hosted leaderboard service's HTTP error contract and client limits.
// Callers may test errors returned by Client methods with errors.Is, or extract *APIError with errors.As.
var (
	// ErrInvalidToken reports HTTP 401 invalid_token (missing, expired, malformed, or wrong-audience bearer token).
	ErrInvalidToken = errors.New("leaderboard client: invalid token")
	// ErrProofRequired reports HTTP 403 proof_required on a board with validation: signed.
	ErrProofRequired = errors.New("leaderboard client: proof required")
	// ErrInvalidProof reports HTTP 403 invalid_proof (malformed, wrong key/board/account/score, or future-dated).
	ErrInvalidProof = errors.New("leaderboard client: invalid proof")
	// ErrProofExpired reports HTTP 403 proof_expired (older than proofTTL or from an earlier period).
	ErrProofExpired = errors.New("leaderboard client: proof expired")
	// ErrUnknownBoard reports HTTP 404 unknown_board.
	ErrUnknownBoard = errors.New("leaderboard client: unknown board")
	// ErrUnknownPeriod reports HTTP 404 unknown_period.
	ErrUnknownPeriod = errors.New("leaderboard client: unknown period")
	// ErrNotRanked reports HTTP 404 not_ranked (the player has no score in the period).
	ErrNotRanked = errors.New("leaderboard client: not ranked")
	// ErrBadRequest reports HTTP 400 bad_request.
	ErrBadRequest = errors.New("leaderboard client: bad request")
	// ErrInvalidAccount reports HTTP 400 invalid_account.
	ErrInvalidAccount = errors.New("leaderboard client: invalid account")
	// ErrScoreOutOfRange reports HTTP 400 score_out_of_range.
	ErrScoreOutOfRange = errors.New("leaderboard client: score out of range")
	// ErrInvalidMetadata reports HTTP 400 invalid_metadata.
	ErrInvalidMetadata = errors.New("leaderboard client: invalid metadata")
	// ErrRequestTooLarge reports HTTP 413 request_too_large.
	ErrRequestTooLarge = errors.New("leaderboard client: request too large")
	// ErrRateLimited reports HTTP 429 from a rate limiter in front of the service.
	ErrRateLimited = errors.New("leaderboard client: rate limited")
	// ErrUnavailable reports HTTP 503 unavailable or a transient service/transport failure.
	ErrUnavailable = errors.New("leaderboard client: unavailable")
	// ErrInternal reports HTTP 500 internal.
	ErrInternal = errors.New("leaderboard client: internal server error")
	// ErrResponseTooLarge reports that the server sent more bytes than Options.MaxResponseBytes allows. It is httpfetch.ErrResponseTooLarge, which the default transports wrap.
	ErrResponseTooLarge = httpfetch.ErrResponseTooLarge
)

// APIError describes an error HTTP response returned by the leaderboard service or a proxy in front of it.
type APIError struct {
	// StatusCode is the HTTP status code.
	StatusCode int
	// Code is the machine-readable error code from {"error": code}, if present.
	Code string
	// Message is an optional human-readable error message decoded from the response body, if present.
	Message string
	// RetryAfter is the parsed Retry-After duration (for example on HTTP 429 or 503), when present and valid.
	RetryAfter time.Duration
	// RawRetryAfter is the raw Retry-After response header value, if present.
	RawRetryAfter string
}

// Error formats the HTTP status code, error code, optional message, and retry hint.
func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "leaderboard client: HTTP %d", e.StatusCode)
	if e.Code != "" {
		b.WriteString(" ")
		b.WriteString(e.Code)
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	if e.RetryAfter > 0 {
		fmt.Fprintf(&b, " (retry after %s)", e.RetryAfter)
	}
	return b.String()
}

// Unwrap returns the package sentinel error matching e.Code or e.StatusCode, or nil when none applies.
func (e *APIError) Unwrap() error {
	switch e.Code {
	case "invalid_token":
		return ErrInvalidToken
	case "proof_required":
		return ErrProofRequired
	case "invalid_proof":
		return ErrInvalidProof
	case "proof_expired":
		return ErrProofExpired
	case "unknown_board":
		return ErrUnknownBoard
	case "unknown_period":
		return ErrUnknownPeriod
	case "not_ranked":
		return ErrNotRanked
	case "bad_request":
		return ErrBadRequest
	case "invalid_account":
		return ErrInvalidAccount
	case "score_out_of_range":
		return ErrScoreOutOfRange
	case "invalid_metadata":
		return ErrInvalidMetadata
	case "request_too_large":
		return ErrRequestTooLarge
	case "rate_limited":
		return ErrRateLimited
	case "unavailable":
		return ErrUnavailable
	case "internal":
		return ErrInternal
	}
	switch e.StatusCode {
	case 400:
		return ErrBadRequest
	case 401:
		return ErrInvalidToken
	case 413:
		return ErrRequestTooLarge
	case 429:
		return ErrRateLimited
	case 500:
		return ErrInternal
	case 502, 503, 504:
		return ErrUnavailable
	}
	return nil
}

// maxErrorBodyDecodeBytes caps the JSON payload inspected when decoding an error response.
const maxErrorBodyDecodeBytes = 64 << 10

type errorBodyJSON struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func decodeAPIError(status int, retryAfter string, body []byte, now time.Time) *APIError {
	apiErr := &APIError{
		StatusCode:    status,
		RawRetryAfter: strings.TrimSpace(retryAfter),
		RetryAfter:    parseRetryAfter(retryAfter, now),
	}
	if len(body) > 0 {
		slice := body
		if len(slice) > maxErrorBodyDecodeBytes {
			slice = slice[:maxErrorBodyDecodeBytes]
		}
		var parsed errorBodyJSON
		if err := json.Unmarshal(slice, &parsed); err == nil {
			apiErr.Code = strings.TrimSpace(parsed.Error)
			apiErr.Message = strings.TrimSpace(parsed.Message)
		}
	}
	return apiErr
}

// httpDateLayouts lists RFC 9110 §5.6.7 HTTP-date formats (plus explicit UTC and numeric offsets) without importing net/http.
// Named non-UTC zone abbreviations (such as PST or EST) are intentionally not accepted because time.Parse resolves unknown
// abbreviations as UTC+0 or depends on the host OS timezone.
var httpDateLayouts = []string{
	"Mon, 02 Jan 2006 15:04:05 GMT",
	"Mon, 02 Jan 2006 15:04:05 UTC",
	time.RFC1123Z,
	"Monday, 02-Jan-06 15:04:05 GMT",
	"Monday, 02-Jan-06 15:04:05 UTC",
	time.ANSIC,
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	// RFC 9110 §10.2.3 delay-seconds is 1*DIGIT; clamp positive overflow to the max time.Duration in whole seconds.
	if isASCIIDigits(raw) {
		const maxSecs = int64(^uint64(0)>>1) / int64(time.Second)
		secs, err := strconv.ParseInt(raw, 10, 64)
		if errors.Is(err, strconv.ErrRange) || secs > maxSecs {
			return time.Duration(maxSecs) * time.Second
		}
		if err != nil || secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if strings.HasPrefix(raw, "-") && isASCIIDigits(raw[1:]) {
		return 0
	}
	for _, layout := range httpDateLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			if d := t.Sub(now); d > 0 {
				return d
			}
			return 0
		}
	}
	return 0
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
