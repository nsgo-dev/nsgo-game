package analytics

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/klauspost/compress/gzip"
)

var analyticsGzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

// HTTPSinkOptions configures the built-in gzipped JSON Lines HTTP client sink.
type HTTPSinkOptions struct {
	// Endpoint is the collector's POST /v1/events URL. Required.
	Endpoint string
	// Client is the HTTP client used to upload batches (defaults to a 15s timeout client).
	Client *http.Client
	// Token optionally returns a player bearer token attached as Authorization: Bearer <token>.
	// Returning an empty string sends the batch anonymously.
	Token func() string
}

// HTTPError is returned by the HTTP sink when the collector answers with a non-2xx status.
type HTTPError struct {
	StatusCode int
	Body       string
}

// Error formats the HTTP status code and optional response body returned by the collector.
func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("analytics: collector returned HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("analytics: collector returned HTTP %d: %s", e.StatusCode, e.Body)
}

// NewHTTPSink returns a batch upload function that gzip-compresses JSON Lines
// payloads and POSTs them to opts.Endpoint. It matches liveops.BatchSink.
func NewHTTPSink(opts HTTPSinkOptions) (func([]byte) error, error) {
	if opts.Endpoint == "" {
		return nil, errors.New("analytics: HTTPSinkOptions.Endpoint is required")
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return func(batch []byte) error {
		return PostBatch(context.Background(), client, opts.Endpoint, opts.Token, batch)
	}, nil
}

// PostBatch gzip-compresses a JSON Lines batch and POSTs it to endpoint.
func PostBatch(ctx context.Context, client *http.Client, endpoint string, token func() string, batch []byte) error {
	if endpoint == "" {
		return errors.New("analytics: endpoint is empty")
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	var compressed bytes.Buffer
	gz := analyticsGzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(&compressed)
	if _, err := gz.Write(batch); err != nil {
		_ = gz.Close()
		gz.Reset(io.Discard)
		analyticsGzipWriterPool.Put(gz)
		return err
	}
	if err := gz.Close(); err != nil {
		gz.Reset(io.Discard)
		analyticsGzipWriterPool.Put(gz)
		return err
	}
	gz.Reset(io.Discard)
	analyticsGzipWriterPool.Put(gz)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &compressed)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	req.Header.Set("Content-Encoding", "gzip")
	if token != nil {
		if tok := token(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return &HTTPError{
		StatusCode: resp.StatusCode,
		Body:       string(bytes.TrimSpace(body)),
	}
}
