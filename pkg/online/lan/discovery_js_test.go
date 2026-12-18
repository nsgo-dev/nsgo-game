//go:build js && wasm

package lan_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/lan"
)

func TestWebDiscoveryUnavailable(t *testing.T) {
	g := lan.Game{Name: "Host", Type: "_game._udp", Port: 7777, Players: 1, Capacity: 4}
	if _, err := lan.Advertise(nil, g); !errors.Is(err, lan.ErrDiscoveryUnavailable) {
		t.Fatalf("Advertise on web = %v, want ErrDiscoveryUnavailable", err)
	}
	if _, err := lan.Browse(nil, "_game._udp", nil); !errors.Is(err, lan.ErrDiscoveryUnavailable) {
		t.Fatalf("Browse on web = %v, want ErrDiscoveryUnavailable", err)
	}
}
