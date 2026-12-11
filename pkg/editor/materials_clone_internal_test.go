package editor

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/resource"
)

// TestCloneMaterialCopiesToonThreshold checks that cloneMaterial gives the copy its own toon threshold, so editing the copy leaves the original material alone.
func TestCloneMaterialCopiesToonThreshold(t *testing.T) {
	threshold := float32(0.1)
	orig := resource.Material{Shading: "toon", Toon: resource.ToonSettings{Bands: 3, Smoothness: 0.2, Threshold: &threshold, ShadowColor: "#6a7fb0"}}
	cp := cloneMaterial(orig)
	if cp.Toon.Threshold == nil || *cp.Toon.Threshold != 0.1 || cp.Toon.Smoothness != 0.2 || cp.Toon.ShadowColor != "#6a7fb0" {
		t.Fatalf("clone toon = %+v, want the original's values", cp.Toon)
	}
	*cp.Toon.Threshold = 0.7
	if threshold != 0.1 {
		t.Fatalf("original threshold = %v after editing the clone, want 0.1", threshold)
	}
}
