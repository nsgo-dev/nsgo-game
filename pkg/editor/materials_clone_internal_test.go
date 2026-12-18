package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// TestCloneMaterialCopiesToonThreshold checks that cloneMaterial gives the copy its own toon threshold and face shadow, so editing the copy leaves the original material alone.
func TestCloneMaterialCopiesToonThreshold(t *testing.T) {
	threshold := float32(0.1)
	forward := [3]float32{0, 0, 1}
	face := &resource.ToonFaceShadowSettings{Texture: "textures/face_sdf.png", Forward: &forward}
	orig := resource.Material{Shading: "toon", Toon: resource.ToonSettings{Bands: 3, Smoothness: 0.2, Threshold: &threshold, ShadowColor: "#6a7fb0", FaceShadow: face}}
	cp := cloneMaterial(orig)
	if cp.Toon.Threshold == nil || *cp.Toon.Threshold != 0.1 || cp.Toon.Smoothness != 0.2 || cp.Toon.ShadowColor != "#6a7fb0" {
		t.Fatalf("clone toon = %+v, want the original's values", cp.Toon)
	}
	*cp.Toon.Threshold = 0.7
	if threshold != 0.1 {
		t.Fatalf("original threshold = %v after editing the clone, want 0.1", threshold)
	}
	cp.Toon.FaceShadow.Texture = "textures/other.png"
	cp.Toon.FaceShadow.Forward[2] = -1
	if face.Texture != "textures/face_sdf.png" || forward[2] != 1 {
		t.Fatalf("original face shadow = %+v forward %v after editing the clone, want it unchanged", face, forward)
	}
}
