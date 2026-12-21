//go:build !js || !wasm

package httpfetch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
)

func defaultTransport() Transport {
	return HTTPTransport(nil)
}

// HTTPTransport returns a Transport backed by c (or http.DefaultClient when c is nil). It sends through a shallow copy of c whose CheckRedirect refuses redirects, so a 3xx response is returned as is and bearer tokens are never sent to another host.
func HTTPTransport(c *http.Client) Transport {
	if c == nil {
		c = http.DefaultClient
	}
	noRedirect := *c
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &httpTransport{client: &noRedirect}
}

type httpTransport struct {
	client *http.Client
}

func (t *httpTransport) Do(ctx context.Context, req Request, maxBytes int64) (Response, error) {
	if _, err := req.Credentials.mode(); err != nil {
		return Response{}, err
	}
	var bodyReader io.Reader
	if len(req.Body) > 0 {
		bodyReader = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, bodyReader)
	if err != nil {
		return Response{}, err
	}
	for name, values := range req.Header {
		for _, v := range values {
			httpReq.Header.Add(name, v)
		}
	}
	httpResp, err := t.client.Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = httpResp.Body.Close() }()

	maxBytes = limit(maxBytes)
	if httpResp.ContentLength > maxBytes {
		return Response{}, fmt.Errorf("%w: Content-Length %d exceeds %d bytes", ErrResponseTooLarge, httpResp.ContentLength, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(httpResp.Body, maxBytes+1))
	if err != nil {
		return Response{}, err
	}
	if int64(len(data)) > maxBytes {
		return Response{}, fmt.Errorf("%w: response exceeds %d bytes", ErrResponseTooLarge, maxBytes)
	}
	return Response{
		StatusCode: httpResp.StatusCode,
		Header:     NewResponseHeader(httpResp.Header),
		Body:       data,
	}, nil
}
