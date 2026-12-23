package lightbake_test

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
)

// TestScenePasses renders a scene file with passes: light groups name its objects, and the index passes the objects and materials the camera sees.
func TestScenePasses(t *testing.T) {
	built := buildCornerScene(t, cornerSceneYAML)
	cam, ok := built.ActiveCamera(4.0 / 3.0)
	if !ok {
		t.Fatal("no active camera")
	}
	o := lightbake.CameraRenderOptions{Width: 32, Height: 24, Samples: 4, Passes: lightbake.PassLight | lightbake.PassData,
		LightGroups: &lightbake.CameraLightGroups{{Name: "sun", Objects: []string{"sun"}}, {Name: "sky", Environment: true}}}
	img, err := lightbake.RenderCamera(built, cam, o)
	if err != nil {
		t.Fatal(err)
	}
	p := img.Passes
	seen := map[string]bool{}
	for i, want := range img.Pix {
		if got := p.LightGroups[0][i].Add(p.LightGroups[1][i]); !(got.Sub(want).Len() <= 1e-4*(1+want.Len())) || p.Ungrouped[i] != (math3d.Vec3{}) {
			t.Fatalf("pixel %d: sun and sky give %v of %v, and %v is ungrouped", i, got, want, p.Ungrouped[i])
		}
		if (p.ObjectIndex[i] < 0) != math.IsInf(float64(p.Depth[i]), 1) {
			t.Fatalf("pixel %d: object %d at depth %v", i, p.ObjectIndex[i], p.Depth[i])
		}
		if k := p.ObjectIndex[i]; k >= 0 {
			seen[p.Objects[k]] = true
			// The floor and the crate share the default material, and the wall has its own.
			if wall := p.Materials[p.MaterialIndex[i]].Object == "red_wall"; wall != (p.Objects[k] == "red_wall") && p.Coverage[i] == 1 && p.Albedo[i].X > 2*p.Albedo[i].Y == (p.Objects[k] != "red_wall") {
				t.Fatalf("pixel %d: object %q has material %v", i, p.Objects[k], p.Materials[p.MaterialIndex[i]])
			}
		}
	}
	if !seen["floor"] || !seen["red_wall"] || !seen["crate"] || !slices.Contains(p.Objects, "crate") || len(p.Materials) != 2 {
		t.Fatalf("camera sees %v among objects %q and materials %v", seen, p.Objects, p.Materials)
	}

	(*o.LightGroups)[0].Objects = []string{"moon"}
	if _, err := lightbake.RenderCamera(built, cam, o); err == nil || !strings.Contains(err.Error(), `object "moon"`) {
		t.Errorf("a light group of an unknown object: err = %v", err)
	}
	o.LightGroups = nil
	if _, err := lightbake.RenderCameraImage(built, cam, o); err == nil || !strings.Contains(err.Error(), "RenderCameraImage") {
		t.Errorf("RenderCameraImage with passes: err = %v", err)
	}
}
