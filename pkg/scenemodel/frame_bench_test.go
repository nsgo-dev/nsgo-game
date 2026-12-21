package scenemodel

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
)

// BenchmarkScenemodelPrepareSkinnedSteadyState measures steady-state 3D skinned scene preparation
// per frame along with sustained multi-frame GC-pause and allocation metrics.
func BenchmarkScenemodelPrepareSkinnedSteadyState(b *testing.B) {
	at := make([]math3d.Vec3, 0, 16)
	for i := range 16 {
		at = append(at, math3d.Vec3{X: float32(i%4)*25 - 37.5, Z: -float32(i/4) * 25})
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 200, Z: -37.5}, math3d.DegToRad(90), 1, 0.1, 500)
	cam.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -math.Pi/2)

	built, r := skinCullRenderer(b, at)
	bones := make([]*scene3d.Node, len(at))
	baseRots := make([]math3d.Quat, len(at))
	for i := range at {
		n := built.Objects[fmt.Sprintf("c%d", i)].FindByName("Bone.001")
		if n == nil {
			b.Fatalf("c%d missing Bone.001", i)
		}
		bones[i] = n
		baseRots[i] = n.Local.Rot.Norm()
	}

	step := 0
	frame := func() {
		step++
		angle := 0.01 * float32(step%360+1)
		dq := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, angle)
		for i, n := range bones {
			local := n.Local
			local.Rot = baseRots[i].Mul(dq).Norm()
			n.SetLocal(local)
		}
		if _, err := r.PrepareScene(cam); err != nil {
			b.Fatal(err)
		}
	}
	frame()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		frame()
	}
	bench.MeasureAndReportFrame(b, 4, 60, frame)
}
