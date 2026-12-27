//go:build !js || !wasm

package remotecore

import (
	"context"
	"fmt"
	"net/http"
)

// DefaultGet sends through http.DefaultClient.
func DefaultGet(ctx context.Context, rawURL string, offset int64) (*Response, error) {
	return ClientGet(http.DefaultClient)(ctx, rawURL, offset)
}

// ClientGet returns a GetFunc that sends through c.
func ClientGet(c *http.Client) GetFunc {
	return func(ctx context.Context, rawURL string, offset int64) (*Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, &RequestError{Err: err}
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		return &Response{
			StatusCode:    resp.StatusCode,
			Status:        resp.Status,
			ContentLength: resp.ContentLength,
			ContentRange:  resp.Header.Get("Content-Range"),
			RetryAfter:    resp.Header.Get("Retry-After"),
			Body:          resp.Body,
		}, nil
	}
}
