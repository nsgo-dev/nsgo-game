package netplay_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestPeerBudgetReportsConfiguredRate(t *testing.T) {
	w := netplay.NewServerWorld(netplay.NewLoopbackHub(netplay.LoopbackConfig{}).AddPeer(1))
	if got, hz := w.PeerBudget(); got != 0 || hz != 0 {
		t.Fatalf("default budget=%d/%d", got, hz)
	}
	w.SetPeerBudget(64*1024, 30)
	if got, hz := w.PeerBudget(); got != 64*1024 || hz != 30 {
		t.Fatalf("budget=%d/%d", got, hz)
	}
	// 100 / (100 / 11) is 10.999... in floating point, so a truncating division reported 10.
	w.SetPeerBudget(100, 11)
	if got, hz := w.PeerBudget(); got != 100 || hz != 11 {
		t.Fatalf("budget=%d/%d, want 100/11", got, hz)
	}
}
