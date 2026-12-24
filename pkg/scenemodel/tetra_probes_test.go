package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestTetrahedralProbeSetAndDynamicSamplingBridge(t *testing.T) {
	roomSH := render3d.ProjectDirectionIrradianceSH(math3d.Vec3{Y: 1}, [3]float32{2, 1, 0.5})
	outdoorSH := render3d.ProjectDirectionIrradianceSH(math3d.Vec3{Y: 1}, [3]float32{0.2, 0.4, 1.2})

	roomVol, err := render3d.NewTetrahedralProbeVolume([]render3d.TetraProbe{
		{Position: math3d.Vec3{X: 0, Y: 0, Z: 0}, SH: roomSH},
		{Position: math3d.Vec3{X: 2, Y: 0, Z: 0}, SH: roomSH},
		{Position: math3d.Vec3{X: 0, Y: 2, Z: 0}, SH: roomSH},
		{Position: math3d.Vec3{X: 0, Y: 0, Z: 2}, SH: roomSH},
	})
	if err != nil {
		t.Fatal(err)
	}
	outdoorVol, err := render3d.NewTetrahedralProbeVolume([]render3d.TetraProbe{
		{Position: math3d.Vec3{X: -10, Y: -1, Z: -10}, SH: outdoorSH},
		{Position: math3d.Vec3{X: 10, Y: -1, Z: -10}, SH: outdoorSH},
		{Position: math3d.Vec3{X: 0, Y: 10, Z: 10}, SH: outdoorSH},
		{Position: math3d.Vec3{X: 0, Y: -1, Z: 10}, SH: outdoorSH},
	})
	if err != nil {
		t.Fatal(err)
	}

	var set scenemodel.TetrahedralProbeSet
	set.Add(
		scenemodel.TetrahedralProbeEntry{Name: "outdoor", Volume: outdoorVol, Priority: 0},
		scenemodel.TetrahedralProbeEntry{Name: "room", Volume: roomVol, Priority: 5, Intensity: 1.5},
	)

	// Inside overlapping region: higher-priority room volume wins with Intensity 1.5.
	sh, ok := scenemodel.SampleDynamicObjectLightProbes(nil, &set, math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}, math3d.Vec3{Y: 1})
	if !ok {
		t.Fatal("expected tetrahedral probe sample")
	}
	got := sh.Evaluate(math3d.Vec3{Y: 1})
	want := roomSH.Scale(1.5).Evaluate(math3d.Vec3{Y: 1})
	if !(got[0] >= want[0]*0.95) || !(got[0] <= want[0]*1.05) {
		t.Fatalf("inside room sample = %v, want %v", got, want)
	}

	// Outside room volume, inside outdoor volume: outdoor volume wins.
	shOut, ok := scenemodel.SampleDynamicObjectLightProbes(nil, &set, math3d.Vec3{X: -4, Y: 1, Z: 0}, math3d.Vec3{Y: 1})
	if !ok {
		t.Fatal("expected outdoor tetrahedral probe sample")
	}
	gotOut := shOut.Evaluate(math3d.Vec3{Y: 1})
	wantOut := outdoorSH.Evaluate(math3d.Vec3{Y: 1})
	if !(gotOut[2] >= wantOut[2]*0.95) || !(gotOut[2] <= wantOut[2]*1.05) {
		t.Fatalf("outdoor sample = %v, want %v", gotOut, wantOut)
	}

	// Non-finite worldPos must be rejected cleanly with ok=false.
	for _, badPos := range []math3d.Vec3{
		{X: float32(math.NaN()), Y: 0, Z: 0},
		{X: 0, Y: float32(math.Inf(1)), Z: 0},
		{X: 0, Y: 0, Z: float32(math.Inf(-1))},
	} {
		if shBad, ok := set.SampleSH(badPos, math3d.Vec3{Y: 1}); ok || shBad != (render3d.IrradianceSH{}) {
			t.Fatalf("SampleSH(%v) = (%v, %v), want (zero, false)", badPos, shBad, ok)
		}
	}
}
