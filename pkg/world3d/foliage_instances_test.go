package world3d_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// TestExplicitFoliageInstancesUseTerrainHeight places instances on a sloped heightmap and checks each stands on the terrain at its X and Z with its yaw and scale, that Seed does not move them, and that one off the terrain is skipped.
func TestExplicitFoliageInstancesUseTerrainHeight(t *testing.T) {
	hm := world3d.NewHeightmap(3, 3, 1, 4)
	for row := range 3 {
		for col := range 3 {
			hm.Heights[row*3+col] = float32(col) / 2 // height rises along +X: 0, 2, 4 world units
		}
	}
	layer := world3d.FoliageLayer{Seed: 1, Instances: []world3d.FoliageInstanceDoc{
		{Position: [2]float32{1, 1}, Yaw: math.Pi / 2, Scale: 2},
		{Position: [2]float32{9, 9}},
		{Position: [2]float32{1.5, 0.5}},
	}}
	got := layer.ExplicitInstances(hm)
	if len(got) != 2 {
		t.Fatalf("ExplicitInstances = %d instances, want 2 (the one at (9, 9) is off the terrain)", len(got))
	}
	wantY1, _ := hm.HeightAt(1, 1)
	if p := got[0].Transform.TransformPoint(math3d.Vec3{}); !p.ApproxEqual(math3d.Vec3{X: 1, Y: wantY1, Z: 1}, 1e-5) || got[0].Fade != 1 {
		t.Errorf("first instance origin = %v, fade %v; want (1, %v, 1), fade 1", p, got[0].Fade, wantY1)
	}
	// A quarter turn about +Y at scale 2 maps +X to -2Z.
	if v := got[0].Transform.TransformPoint(math3d.Vec3{X: 1}).Sub(got[0].Transform.TransformPoint(math3d.Vec3{})); !v.ApproxEqual(math3d.Vec3{Z: -2}, 1e-5) {
		t.Errorf("first instance +X axis = %v, want (0, 0, -2)", v)
	}
	wantY2, _ := hm.HeightAt(1.5, 0.5)
	if p := got[1].Transform.TransformPoint(math3d.Vec3{X: 1}); !p.ApproxEqual(math3d.Vec3{X: 2.5, Y: wantY2, Z: 0.5}, 1e-5) {
		t.Errorf("unscaled instance +X point = %v, want scale 1 at (2.5, %v, 0.5)", p, wantY2)
	}
	layer.Seed = 99
	again := layer.ExplicitInstances(hm)
	if again[0].Transform != got[0].Transform || again[1].Transform != got[1].Transform {
		t.Error("changing Seed moved hand-placed instances")
	}
}

// TestFoliageInstancesValidation refuses instance records a renderer could not place.
func TestFoliageInstancesValidation(t *testing.T) {
	for _, tc := range []struct{ name, inst, want string }{
		{"NaN position", "{position: [.nan, 1]}", "instances[0].position"},
		{"infinite yaw", "{position: [1, 1], yaw: .inf}", "instances[0].yaw"},
		{"negative scale", "{position: [1, 1], scale: -1}", "instances[0].scale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := world3d.ParseFoliage([]byte("version: 1\nlayers:\n  - name: trees\n    mesh: models/tree.glb\n    density: 0.1\n    instances: [" + tc.inst + "]\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one naming %s", err, tc.want)
			}
		})
	}
	if _, err := world3d.ParseFoliage([]byte("version: 1\nlayers:\n  - name: trees\n    mesh: models/tree.glb\n    density: 0.1\n    instances: [{position: [1, 2], yaw: 0.5, scale: 1.5}]\n")); err != nil {
		t.Fatalf("valid instance refused: %v", err)
	}
}
