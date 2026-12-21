//go:build js && wasm

package wsclient_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

func TestBrowserDialRejectsHeaders(t *testing.T) {
	_, err := wsclient.Dial(context.Background(), "ws://127.0.0.1:1/", wsclient.Options{
		Header: map[string][]string{"Authorization": {"Bearer tok-123"}},
	})
	if !errors.Is(err, wsclient.ErrHeadersUnsupported) {
		t.Fatalf("Dial with a header in the browser = %v, want ErrHeadersUnsupported", err)
	}
}
