package remotecore

import (
	"context"
	"io"
	"time"
)

// HTTP status codes the loaders branch on, spelled out here so the package does not need net/http on js/wasm, where the browser's fetch API makes the requests (#4637).
const (
	StatusOK                           = 200
	StatusPartialContent               = 206
	StatusRequestedRangeNotSatisfiable = 416
	StatusTooManyRequests              = 429
)

// Response is the answer to one GET: from net/http on native targets and from the browser's fetch API on js/wasm.
type Response struct {
	StatusCode int
	// Status is the status line without the protocol, such as "404 Not Found".
	Status string
	// ContentLength is the body's length in bytes, or -1 when it is unknown.
	ContentLength int64
	// ContentRange and RetryAfter are the Content-Range and Retry-After headers, empty when absent.
	ContentRange string
	RetryAfter   string
	Body         io.ReadCloser
}

// GetFunc sends a GET for rawURL, asking for the bytes from offset on with a Range header when offset is positive. An error that wraps *RequestError means the request could not be built, and sending it again cannot help.
type GetFunc func(ctx context.Context, rawURL string, offset int64) (*Response, error)

// RequestError reports a request that could not be built, such as one for a malformed URL.
type RequestError struct {
	Err error
}

func (e *RequestError) Error() string { return e.Err.Error() }

func (e *RequestError) Unwrap() error { return e.Err }

// parseHTTPDate parses an HTTP date in the three formats HTTP/1.1 allows, as net/http's ParseTime does.
func parseHTTPDate(s string) (time.Time, error) {
	var (
		t   time.Time
		err error
	)
	for _, layout := range [...]string{"Mon, 02 Jan 2006 15:04:05 GMT", time.RFC850, time.ANSIC} {
		if t, err = time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return t, err
}

// DefaultFetch gets rawURL with DefaultGet and returns its body and length. A status other than 200 is an *HTTPStatusError.
func DefaultFetch(ctx context.Context, rawURL string) (io.ReadCloser, int64, error) {
	resp, err := DefaultGet(ctx, rawURL, 0)
	if err != nil {
		return nil, -1, err
	}
	if resp.StatusCode != StatusOK {
		_ = resp.Body.Close()
		return nil, -1, NewHTTPStatusError(resp)
	}
	return resp.Body, resp.ContentLength, nil
}
