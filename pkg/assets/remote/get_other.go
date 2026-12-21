//go:build !js || !wasm

package remote

import (
	"context"
	"fmt"
	"net/http"
)

// defaultGet sends through http.DefaultClient.
func defaultGet(ctx context.Context, rawURL string, offset int64) (*response, error) {
	return clientGet(http.DefaultClient)(ctx, rawURL, offset)
}

// clientGet returns a getFunc that sends through c.
func clientGet(c *http.Client) getFunc {
	return func(ctx context.Context, rawURL string, offset int64) (*response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, &requestError{err: err}
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		return &response{
			statusCode:    resp.StatusCode,
			status:        resp.Status,
			contentLength: resp.ContentLength,
			contentRange:  resp.Header.Get("Content-Range"),
			retryAfter:    resp.Header.Get("Retry-After"),
			body:          resp.Body,
		}, nil
	}
}
