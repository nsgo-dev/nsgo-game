package scenemodel

import (
	"image"
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

type decalInternalResolver struct{}

func (decalInternalResolver) Model(string) (*gltf.Document, error) { return nil, nil }
func (decalInternalResolver) Image(string) (image.Image, error) {
	return image.NewNRGBA(image.Rect(0, 0, 2, 2)), nil
}

func TestPrepareDecalsFollowsNodeAndReusesGeometry(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: 4, Name: "decal", Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "ground", Mesh: "plane", ScaleX: sceneformat.Float32(8), ScaleZ: sceneformat.Float32(8)},
		{ID: "mark", Y: 0.5, RotX: -1.5708, Decal: &sceneformat.DecalDoc{Texture: "fx/mark.png", Size: [3]float32{1, 1, 2}}},
	}}}}
	sc := scene3d.NewScene()
	built, err := Build(doc, sc.Root(), decalInternalResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererWithConfig(16, 16, gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, 1)
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	if err := r.prepareDecals(); err != nil {
		t.Fatalf("prepareDecals: %v", err)
	}
	if r.decalGeom.TriangleCount() == 0 {
		t.Fatal("decal projected no triangles onto the ground")
	}
	center := func() math3d.Vec3 {
		b := r.decalGeom.Bounds()
		return b.Min.Add(b.Max).Scale(0.5)
	}
	before := center()
	node := built.Decals[0].Node
	node.SetPosition(math3d.Vec3{X: 1, Y: 0.5})
	if err := r.prepareDecals(); err != nil {
		t.Fatalf("prepareDecals: %v", err)
	}
	if moved := center(); moved.X-before.X < 0.9 || moved.X-before.X > 1.1 {
		t.Fatalf("projection center moved from %v to %v, want 1 unit along +X", before, moved)
	}
	if allocs := testing.AllocsPerRun(20, func() { _ = r.prepareDecals() }); allocs != 0 {
		t.Errorf("prepareDecals of an unchanged scene allocates %v times, want 0", allocs)
	}
	// Projection reuses the geometry's capacity; the only allocations left are the copies NSGo's gpu.Device.WriteBuffer documents taking of the vertex and index bytes it queues.
	x := float32(0)
	if allocs := testing.AllocsPerRun(20, func() {
		x = 1 - x
		node.SetPosition(math3d.Vec3{X: x, Y: 0.5})
		_ = r.prepareDecals()
	}); allocs > 2 {
		t.Errorf("prepareDecals after moving the decal allocates %v times, want at most the 2 buffer-write copies", allocs)
	}
}
