package render3d_test

import (
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
)

// BenchmarkRender3DClusterAssign256SteadyState measures steady-state clustered light assignment
// per frame along with sustained multi-frame GC-pause and allocation metrics.
func BenchmarkRender3DClusterAssign256SteadyState(b *testing.B) {
	grid, err := render3d.NewClusterGrid(render3d.DefaultClusterConfig())
	if err != nil {
		b.Fatalf("NewClusterGrid: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 14, Z: 18}, math3d.DegToRad(50), 16.0/9.0, 0.5, 60)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	view := cam.ViewMatrix()
	proj := cam.ProjMatrix()
	lights := clusterTest256PointLights()

	frame := func() {
		grid.AssignLights(view, proj, 0.5, 60, lights)
	}
	frame()
	runtime.GC()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		frame()
	}
	bench.MeasureAndReportFrame(b, 8, 120, frame)
}
