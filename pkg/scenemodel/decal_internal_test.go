package scenemodel

import (
	"encoding/binary"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

type decalInternalResolver struct{}

func (decalInternalResolver) Model(string) (*gltf.Document, error) { return nil, nil }
func (decalInternalResolver) Image(string) (image.Image, error) {
	return image.NewNRGBA(image.Rect(0, 0, 2, 2)), nil
}

// newDecalInternalRenderer builds a ground plane under a 1x1 decal, extra changing the decal's record, and a renderer for it on a software device.
func newDecalInternalRenderer(t *testing.T, extra func(*sceneformat.DecalDoc)) (*Built, *Renderer) {
	t.Helper()
	decal := &sceneformat.DecalDoc{Texture: "fx/mark.png", Size: [3]float32{1, 1, 2}}
	if extra != nil {
		extra(decal)
	}
	doc := &sceneformat.SceneDoc{Version: 4, Name: "decal", Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "ground", Mesh: "plane", ScaleX: sceneformat.Float32(8), ScaleZ: sceneformat.Float32(8)},
		{ID: "mark", Y: 0.5, RotX: -1.5708, Decal: decal},
	}}}}
	sc := scene3d.NewScene()
	built, err := Build(doc, sc.Root(), decalInternalResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return built, r
}

func TestPrepareDecalsFollowsNodeAndReusesGeometry(t *testing.T) {
	built, r := newDecalInternalRenderer(t, nil)
	// Unlit shading draws every decal through the overlay, whose geometry this test follows; lit shading leaves the ground's decal to the shaders (TestPrepareDecalsLitUniformFollowsNode).
	if err := r.SetShading(ShadingUnlit); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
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
	if moved := center(); !(moved.X-before.X >= 0.9) || !(moved.X-before.X <= 1.1) {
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
	}); !(allocs <= 2) {
		t.Errorf("prepareDecals after moving the decal allocates %v times, want at most the 2 buffer-write copies", allocs)
	}
}

// TestPrepareDecalsLitUniformFollowsNode checks that in lit shading the ground's decal goes to the shaders rather than the overlay, that its box follows the node, and that an unchanged scene neither allocates nor uploads again.
func TestPrepareDecalsLitUniformFollowsNode(t *testing.T) {
	built, r := newDecalInternalRenderer(t, nil)
	if !r.litDecals || r.decalAtlas == nil {
		t.Fatal("a lit decal did not make the renderer compile lit decal shaders")
	}
	if err := r.prepareDecals(); err != nil {
		t.Fatalf("prepareDecals: %v", err)
	}
	if n := r.decalGeom.TriangleCount(); n != 0 {
		t.Fatalf("the overlay projected %d triangles onto a ground the shaders light the decal on", n)
	}
	if got := binary.LittleEndian.Uint32(r.decalUniform); got != 1 || !r.decalInShader[0] {
		t.Fatalf("decal count %d, in shader %v; want the one decal", got, r.decalInShader)
	}
	// box_x.w is -dot(box_x.xyz, center); box_x.xyz is the decal's X axis over its 1-unit width.
	boxXW := func() float32 { return math.Float32frombits(binary.LittleEndian.Uint32(r.decalUniform[16+12:])) }
	before := boxXW()
	built.Decals[0].Node.SetPosition(math3d.Vec3{X: 1, Y: 0.5})
	if err := r.prepareDecals(); err != nil {
		t.Fatalf("prepareDecals: %v", err)
	}
	if moved := boxXW(); !(moved-before <= -0.9) || !(moved-before >= -1.1) {
		t.Fatalf("box_x.w went from %v to %v, want 1 less for a box 1 unit along +X", before, moved)
	}
	if allocs := testing.AllocsPerRun(20, func() { _ = r.prepareDecals() }); allocs != 0 {
		t.Errorf("prepareDecals of an unchanged scene allocates %v times, want 0", allocs)
	}
}

// TestUnlitDecalStaysOverlayInLitShading checks that DecalDoc.Unlit keeps the decal out of the shaders, so a renderer whose only decal is unlit compiles no lit decal variant, and the overlay draws it in lit shading.
func TestUnlitDecalStaysOverlayInLitShading(t *testing.T) {
	_, r := newDecalInternalRenderer(t, func(d *sceneformat.DecalDoc) { d.Unlit = true })
	if r.litDecals || r.decalAtlas != nil {
		t.Fatal("an unlit decal made the renderer compile lit decal shaders")
	}
	if err := r.prepareDecals(); err != nil {
		t.Fatalf("prepareDecals: %v", err)
	}
	if r.decalGeom.TriangleCount() == 0 {
		t.Fatal("the overlay projected no triangles for an unlit decal")
	}
}
