package render3d

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func rtInternalTriMesh(z float32) Mesh {
	return Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: z}, {X: 1, Y: 0, Z: z}, {X: 0, Y: 1, Z: z}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
}

func newRTInternalScene(t *testing.T) (*RayTracingScene, *gpu.Device) {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	if !dev.SupportsRayQuery() {
		t.Skip("software device has no ray queries")
	}
	s, err := NewRayTracingScene(nil, dev, RayTracingSceneOptions{Label: "rt_internal"})
	if err != nil {
		t.Fatalf("NewRayTracingScene: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dev
}

func rtInternalBuild(t *testing.T, s *RayTracingScene, dev *gpu.Device) {
	t.Helper()
	s.BeginFrame()
	enc := dev.BeginEncoder()
	if err := s.Build(enc); err != nil {
		t.Fatalf("Build: %v", err)
	}
	dev.Submit(enc.Finish())
}

func TestRayTracingSceneDynamicUpdateUploadsOnlyItsRange(t *testing.T) {
	s, dev := newRTInternalScene(t)
	if _, err := s.RegisterMesh(rtInternalTriMesh(0), RTBLASOptions{}); err != nil {
		t.Fatalf("RegisterMesh static: %v", err)
	}
	dyn, err := s.RegisterMesh(rtInternalTriMesh(1), RTBLASOptions{Dynamic: true})
	if err != nil {
		t.Fatalf("RegisterMesh dynamic: %v", err)
	}
	if _, err := s.AddInstance(RTInstanceDesc{BLAS: dyn}); err != nil {
		t.Fatalf("AddInstance: %v", err)
	}
	rtInternalBuild(t, s, dev)

	if err := s.UpdateBLASMesh(dyn, rtInternalTriMesh(1.5)); err != nil {
		t.Fatalf("UpdateBLASMesh: %v", err)
	}
	if s.geoDirty {
		t.Fatal("UpdateBLASMesh scheduled a full geometry table upload")
	}
	start := 3 * rtVertexStride
	if len(s.geoVertDirty) != 1 || s.geoVertDirty[0] != [2]int{start, start + 3*rtVertexStride} {
		t.Fatalf("dirty vertex ranges = %v, want [[%d %d]]", s.geoVertDirty, start, start+3*rtVertexStride)
	}
	rtInternalBuild(t, s, dev)
	if s.geoDirty || len(s.geoVertDirty) != 0 {
		t.Fatalf("Build left geometry dirty: full=%v ranges=%v", s.geoDirty, s.geoVertDirty)
	}
}
