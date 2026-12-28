package scenemodel

import (
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

type lodDecalResolver struct{ doc *gltf.Document }

func (r lodDecalResolver) Model(string) (*gltf.Document, error) { return r.doc, nil }
func (lodDecalResolver) Image(string) (image.Image, error) {
	return image.NewNRGBA(image.Rect(0, 0, 2, 2)), nil
}

func TestDecalSkipsLODLevelRecords(t *testing.T) {
	// #4076: a coarser level drawn with its own material is a record of its own that level 0 never draws, so the overlay must not project decals onto it; here the decal touches only the card.
	box, err := PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	// The base is two small boxes at opposite corners, so its bounds, which the decal must overlap, hold the decal's box while its triangles stay outside it.
	var base gltf.Primitive
	for _, at := range []math3d.Vec3{{X: -1, Y: -1, Z: -0.5}, {X: 1, Y: 1, Z: 0.5}} {
		first := uint32(len(base.Positions))
		for i, p := range box.Positions {
			base.Positions = append(base.Positions, p.Scale(0.2).Add(at))
			base.Normals = append(base.Normals, box.Normals[i])
		}
		for _, ix := range box.Indices {
			base.Indices = append(base.Indices, first+ix)
		}
	}
	base.Mode = gltf.ModeTriangles
	card := gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
		Material:  1,
	}
	node := func(name string, mesh int) gltf.Node {
		return gltf.Node{Name: name, Mesh: mesh, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	}
	doc := &gltf.Document{
		Scenes:    []gltf.Scene{{Roots: []int{0, 1}}},
		Materials: []gltf.Material{{Name: "Base", BaseColorFactor: math3d.Vec4{X: 1, W: 1}, RoughnessFactor: 1}, {Name: "Card", BaseColorFactor: math3d.Vec4{Z: 1, W: 1}, RoughnessFactor: 1, DoubleSided: true}},
		Nodes:     []gltf.Node{node("Tree", 0), node("Tree_LOD1", 1)},
		Meshes: []gltf.Mesh{
			{Name: "Tree", Primitives: []gltf.Primitive{base}},
			{Name: "Tree_LOD1", Primitives: []gltf.Primitive{card}},
		},
	}
	scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
		{ID: "tree", Model: "models/tree.glb"},
		{ID: "mark", Decal: &sceneformat.DecalDoc{Texture: "fx/mark.png", Size: [3]float32{0.4, 0.4, 0.4}}},
	}}}}
	built, err := Build(scene, scene3d.NewScene().Root(), lodDecalResolver{doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if p := &built.Drawables[0].Parts[0]; len(p.LODs) != 2 || !p.LODs[1].ownMaterial() {
		t.Fatalf("tree levels = %d, want a coarser level with its own material", len(p.LODs))
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.SetShading(ShadingUnlit); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
	if err := r.prepareDecals(); err != nil {
		t.Fatalf("prepareDecals: %v", err)
	}
	if n := r.decalGeom.TriangleCount(); n != 0 {
		t.Fatalf("the overlay projected %d triangles onto the card level, which level 0 does not draw", n)
	}
	// The card's own record is still drawn far away, so the change must not drop it.
	var levelRecords int
	for _, hSlot := range r.activeHandles {
		for i := range r.handles[hSlot].parts {
			if lv := r.handles[hSlot].parts[i].lodLevels; len(lv) > 0 && lv[0].Hidden {
				levelRecords++
			}
		}
	}
	if levelRecords != 1 {
		t.Fatalf("level records = %d, want the card's one", levelRecords)
	}
}
