package remote

import (
	"context"
	"io"
	"time"
)

// HTTP status codes the loaders branch on, spelled out here so the package does not need net/http on js/wasm, where the browser's fetch API makes the requests (#4637).
const (
	statusOK                           = 200
	statusPartialContent               = 206
	statusRequestedRangeNotSatisfiable = 416
	statusTooManyRequests              = 429
)

// response is the answer to one GET: from net/http on native targets and from the browser's fetch API on js/wasm.
type response struct {
	statusCode int
	// status is the status line without the protocol, such as "404 Not Found".
	status string
	// contentLength is the body's length in bytes, or -1 when it is unknown.
	contentLength int64
	// contentRange and retryAfter are the Content-Range and Retry-After headers, empty when absent.
	contentRange string
	retryAfter   string
	body         io.ReadCloser
}

// getFunc sends a GET for rawURL, asking for the bytes from offset on with a Range header when offset is positive. An error that wraps *requestError means the request could not be built, and sending it again cannot help.
type getFunc func(ctx context.Context, rawURL string, offset int64) (*response, error)

// requestError reports a request that could not be built, such as one for a malformed URL.
type requestError struct {
	err error
}

func (e *requestError) Error() string { return e.err.Error() }

func (e *requestError) Unwrap() error { return e.err }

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
