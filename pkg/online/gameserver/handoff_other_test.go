//go:build !unix

package gameserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

func TestHandoffUnsupportedOnNonUnix(t *testing.T) {
	if ln, ok := gameserver.Inherited("ws"); ok || ln != nil {
		t.Fatalf("Inherited = (%v, %v), want (nil, false)", ln, ok)
	}
	if err := (&gameserver.Handoff{}).Upgrade(context.Background()); !errors.Is(err, gameserver.ErrUpgradeUnsupported) {
		t.Fatalf("Upgrade = %v, want ErrUpgradeUnsupported", err)
	}
	called := false
	h := &gameserver.Handoff{
		Ready: func() bool {
			called = true
			return true
		},
	}
	if err := h.SignalReady(context.Background()); err != nil || !called {
		t.Fatalf("SignalReady = %v (called=%v), want nil (called=true)", err, called)
	}
}
