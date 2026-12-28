package scenemodel

import (
	"fmt"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// denseBoxes builds n rigid objects of a mesh with vertices vertices, and a renderer over them.
func denseBoxes(t testing.TB, n, vertices int) (*Built, *Renderer) {
	t.Helper()
	var objects []sceneformat.ObjectDoc
	for i := range n {
		objects = append(objects, sceneformat.ObjectDoc{ID: fmt.Sprintf("b%d", i), X: float32(i%10) * 2, PosZ: -float32(i/10) * 2, Model: "Box.gltf"})
	}
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "boxes",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/Box/glTF")))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, d := range built.Drawables {
		p := &d.Parts[0]
		m := mesh3d.Mesh{Positions: make([]math3d.Vec3, 0, vertices), Normals: make([]math3d.Vec3, 0, vertices)}
		for i := range vertices {
			m.Positions = append(m.Positions, p.Mesh.Positions[i%len(p.Mesh.Positions)])
			m.Normals = append(m.Normals, math3d.Vec3{Y: 1})
		}
		p.Mesh = m
		built.GeometryChanged(d)
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return built, r
}

// TestPartBoundsFollowTheMesh checks that the box kept for a rigid part is measured again once its mesh changes.
func TestPartBoundsFollowTheMesh(t *testing.T) {
	built, r := denseBoxes(t, 1, 36)
	d := built.Drawables[0]
	pr := &r.handles[r.activeHandles[0]].parts[0]
	first := r.partBounds(pr)
	if want := pr.part.Mesh.Bounds(); first != want || first.Empty() {
		t.Fatalf("bounds %+v, want the mesh's %+v", first, want)
	}
	if n := testing.AllocsPerRun(10, func() { r.partBounds(pr) }); n != 0 {
		t.Errorf("asking again allocates %v times", n)
	}

	// Edited in place and announced.
	d.Parts[0].Mesh.Positions[0] = math3d.Vec3{X: 40}
	built.GeometryChanged(d)
	if got := r.partBounds(pr); got.Max.X != 40 {
		t.Errorf("after an edit in place the box ends at %v, want 40", got.Max.X)
	}

	// Another mesh.
	d.Parts[0].Mesh = mesh3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 7}}}
	if got := r.partBounds(pr); got.Max.Y != 7 || got.Max.X != 1 {
		t.Errorf("after another mesh the box ends at %v", got.Max)
	}

	// A cloth moves its vertices every frame without a word.
	pr.cloth = &Cloth{}
	r.partBounds(pr)
	d.Parts[0].Mesh.Positions[2] = math3d.Vec3{Y: 9}
	if got := r.partBounds(pr); got.Max.Y != 9 {
		t.Errorf("a cloth's box ends at %v, want 9", got.Max.Y)
	}
}

// TestReadsPlainUVs checks the short way against IsIdentity.
func TestReadsPlainUVs(t *testing.T) {
	for _, uv := range []render3d.TextureUV{
		{}, {UVSet: 1}, {Transform: render3d.UVTransform{Scale: [2]float32{1, 1}}}, {Transform: render3d.UVTransform{Scale: [2]float32{2, 1}}},
		{Transform: render3d.UVTransform{Offset: [2]float32{.5, 0}}}, {Transform: render3d.UVTransform{Rotation: 1}},
	} {
		if got, want := readsPlainUVs(&uv), uv.IsIdentity(); got != want {
			t.Errorf("readsPlainUVs(%+v) = %v, want %v", uv, got, want)
		}
	}
}

// BenchmarkPrepareRigidParts prepares a still scene of 100 rigid objects with 10,000 vertices each.
func BenchmarkPrepareRigidParts(b *testing.B) {
	_, r := denseBoxes(b, 100, 9999)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 9, Y: 12, Z: 14}, math3d.DegToRad(70), 1, 0.1, 200)
	cam.LookAt(math3d.Vec3{X: 9, Z: -9}, math3d.Vec3{Y: 1})
	if _, err := r.PrepareScene(cam); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := r.PrepareScene(cam); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHasPlainUVs(b *testing.B) {
	m := &Material{}
	for b.Loop() {
		if !hasPlainUVs(m) {
			b.Fatal("a plain material")
		}
	}
}
