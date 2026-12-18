package render3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestFitCascadesFromCameraIgnoresJitter(t *testing.T) {
	base := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 16.0/9, 0.1, 100)
	base.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	jittered := *base
	jittered.SetSubPixelJitter(0.5, -0.5, 320, 180)

	lightDir := math3d.Vec3{X: -0.3, Y: -1, Z: -0.2}.Norm()
	cfg := render3d.CSMConfig{}
	if got, want := render3d.FitCascadesFromCamera(&jittered, lightDir, cfg), render3d.FitCascadesFromCamera(base, lightDir, cfg); got != want {
		t.Fatalf("cascades with jitter = %+v, want identical %+v", got, want)
	}
}

func TestQueueLODIgnoresJitter(t *testing.T) {
	levels := []render3d.LODLevel{
		{MeshID: 200, MinScreenRatio: 0.25},
		{MeshID: 201, MinScreenRatio: 0.08},
		{MeshID: 202},
	}
	item := render3d.DrawItem{ID: 1, PipelineID: 1, MaterialID: 1, MeshID: 999, WorldBounds: unitBoxAt(math3d.Vec3{X: -3, Y: 1.5}, 0.8), LODs: levels}

	base := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 16.0/9, 0.1, 100)
	base.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	jittered := *base
	jittered.SetSubPixelJitter(0.5, -0.5, 320, 180)

	var q render3d.Queue
	want := q.BuildWithLODViewProj(base.ViewProj(), base.FullViewProj(), base.Pos, []render3d.DrawItem{item}, nil)
	got := q.BuildWithLODViewProj(jittered.ViewProj(), jittered.FullViewProj(), jittered.Pos, []render3d.DrawItem{item}, nil)
	if len(got.Opaque) != 1 || len(want.Opaque) != 1 || got.Opaque[0].MeshID != want.Opaque[0].MeshID {
		t.Fatalf("jittered LOD plan = %+v, want same mesh as %+v", got.Opaque, want.Opaque)
	}
}

func TestPostConfigsStayValidWithJitter(t *testing.T) {
	for _, base := range []*scene3d.Camera{
		scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(50), 16.0/9, 0.25, 150),
		scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 6, 16.0/9, 0.25, 150),
	} {
		jittered := *base
		jittered.SetSubPixelJitter(0.5, -0.5, 320, 180)

		ssaoBase := render3d.SSAOConfigFromCamera(base)
		ssaoJit := render3d.SSAOConfigFromCamera(&jittered)
		if err := ssaoJit.Validate(); err != nil {
			t.Fatalf("SSAOConfigFromCamera with jitter failed validation: %v", err)
		}
		if ssaoJit.Near != ssaoBase.Near || ssaoJit.Far != ssaoBase.Far {
			t.Fatalf("SSAO clip planes with jitter = (%g, %g), want (%g, %g)", ssaoJit.Near, ssaoJit.Far, ssaoBase.Near, ssaoBase.Far)
		}

		dofBase := render3d.DepthOfFieldConfigFromCamera(base, 5, 2, 8)
		dofJit := render3d.DepthOfFieldConfigFromCamera(&jittered, 5, 2, 8)
		if dofJit.Near != dofBase.Near || dofJit.Far != dofBase.Far || dofJit.Orthographic != dofBase.Orthographic {
			t.Fatalf("DoF clip planes with jitter = (%g, %g, ortho=%v), want (%g, %g, ortho=%v)", dofJit.Near, dofJit.Far, dofJit.Orthographic, dofBase.Near, dofBase.Far, dofBase.Orthographic)
		}
	}
}
