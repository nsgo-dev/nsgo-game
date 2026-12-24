package scenemodel_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// lodMaterialPrim returns a glTF primitive drawing m, scaled by scale and moved by offset, with material mat.
func lodMaterialPrim(m render3d.Mesh, scale, offset math3d.Vec3, mat int) gltf.Primitive {
	pos := make([]math3d.Vec3, len(m.Positions))
	for i, p := range m.Positions {
		pos[i] = math3d.Vec3{X: p.X*scale.X + offset.X, Y: p.Y*scale.Y + offset.Y, Z: p.Z*scale.Z + offset.Z}
	}
	return gltf.Primitive{Mode: gltf.ModeTriangles, Positions: pos, Normals: m.Normals, TexCoords0: m.UVs, Indices: m.Indices, Material: mat}
}

// lodMaterialNode returns a root glTF node named name drawing mesh.
func lodMaterialNode(name string, mesh int) gltf.Node {
	return gltf.Node{Name: name, Mesh: mesh, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
}

// unlitGLTFMaterial returns an unlit glTF material named name with base color c, so rendered pixels show c as it is.
func unlitGLTFMaterial(name string, c math3d.Vec4) gltf.Material {
	return gltf.Material{Name: name, BaseColorFactor: c, RoughnessFactor: 1, Unlit: true, DoubleSided: true}
}

// treeLODModelDoc builds a glTF tree whose Tree node draws a red trunk and a green canopy (materials 0 and 1), whose Tree_LOD1 draws coarser boxes with the same materials, and whose Tree_LOD2 is one billboard card with its own alpha-cutout material (2) sampling a blue texture.
func treeLODModelDoc(t *testing.T) *gltf.Document {
	t.Helper()
	box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	sphere, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
	if err != nil {
		t.Fatal(err)
	}
	card := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -0.8, Y: -1}, {X: 0.8, Y: -1}, {X: 0.8, Y: 1.2}, {X: -0.8, Y: 1.2}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	trunkScale, trunkAt := math3d.Vec3{X: 0.3, Y: 1, Z: 0.3}, math3d.Vec3{Y: -0.5}
	canopyScale, canopyAt := math3d.Vec3{X: 1.4, Y: 1.2, Z: 1.4}, math3d.Vec3{Y: 0.5}
	blue := solidPNGBytes(t, 30, 60, 230, 255)
	cardMat := unlitGLTFMaterial("Card", math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
	cardMat.BaseColorTexture = &gltf.TextureRef{TextureIndex: 0}
	cardMat.AlphaMode = gltf.AlphaMask
	cardMat.AlphaCutoff = 0.5
	return &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0, 1, 2}}},
		Buffers:     []gltf.Buffer{{ByteLength: len(blue), Data: blue}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteLength: len(blue)}},
		Images:      []gltf.Image{{MimeType: "image/png", BufferView: 0}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1}},
		Materials: []gltf.Material{
			unlitGLTFMaterial("Bark", math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1}),
			unlitGLTFMaterial("Leaves", math3d.Vec4{X: 0.05, Y: 1, Z: 0.05, W: 1}),
			cardMat,
		},
		Nodes: []gltf.Node{lodMaterialNode("Tree", 0), lodMaterialNode("Tree_LOD1", 1), lodMaterialNode("Tree_LOD2", 2)},
		Meshes: []gltf.Mesh{
			{Name: "Tree", Primitives: []gltf.Primitive{lodMaterialPrim(box, trunkScale, trunkAt, 0), lodMaterialPrim(sphere, canopyScale, canopyAt, 1)}},
			{Name: "Tree_LOD1", Primitives: []gltf.Primitive{lodMaterialPrim(box, trunkScale, trunkAt, 0), lodMaterialPrim(box, canopyScale, canopyAt, 1)}},
			{Name: "Tree_LOD2", Primitives: []gltf.Primitive{lodMaterialPrim(card, math3d.Vec3One(), math3d.Vec3{}, 2)}},
		},
	}
}

// buildTreeModel builds a scene whose one object draws model doc.
func buildTreeModel(t *testing.T, doc *gltf.Document) *scenemodel.Built {
	t.Helper()
	scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "tree", Model: "models/tree.glb"}}}}}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/tree.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// lodCamera looks at the origin from z on the +Z axis.
func lodCamera(z float32) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: z}, math3d.DegToRad(45), 4.0/3.0, 0.1, 200)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

// lodCameraForLevel returns the camera distance at which every item of items selects LOD level want, scanning outward from the model.
func lodCameraForLevel(t *testing.T, items []render3d.DrawItem, want int) float32 {
	t.Helper()
	for z := float32(2); z < 150; z += 0.25 {
		var q render3d.Queue
		plan := q.Build(lodCamera(z).ViewProj(), math3d.Vec3{Z: z}, items)
		draws := append(slices.Clone(plan.Opaque), plan.Transparent...)
		if len(draws) > 0 && !slices.ContainsFunc(draws, func(rd render3d.ResolvedDraw) bool { return rd.LODIndex != want }) {
			return z
		}
	}
	t.Fatalf("no camera distance draws LOD level %d", want)
	return 0
}

const lodColorWidth, lodColorHeight = 96, 72

// newLODColorRenderer returns a software Renderer for built, sized for lodFrameColorCounts.
func newLODColorRenderer(t *testing.T, built *scenemodel.Built) (*gpu.SoftwareRenderer, *scenemodel.Renderer) {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(lodColorWidth, lodColorHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "lod-material"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return sr, r
}

// lodColorCounts renders built from z with a software Renderer and counts the pixels whose dominant channel is red, green and blue.
func lodColorCounts(t *testing.T, built *scenemodel.Built, z float32) (red, green, blue, draws int) {
	t.Helper()
	sr, r := newLODColorRenderer(t, built)
	return lodFrameColorCounts(t, sr, r, z)
}

// lodFrameColorCounts renders a frame of r from z and counts the pixels whose dominant channel is red, green and blue.
func lodFrameColorCounts(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, z float32) (red, green, blue, draws int) {
	t.Helper()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: z}, math3d.DegToRad(45), float32(lodColorWidth)/lodColorHeight, 0.1, 200)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, levelLights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	plan := r.Plan()
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	pix := sr.Image().Pix
	for i := 0; i+3 < len(pix); i += 4 {
		c := [3]int{int(pix[i]), int(pix[i+1]), int(pix[i+2])}
		switch {
		case c[0] > 120 && c[0] > 2*c[1] && c[0] > 2*c[2]:
			red++
		case c[1] > 120 && c[1] > 2*c[0] && c[1] > 2*c[2]:
			green++
		case c[2] > 120 && c[2] > 2*c[0] && c[2] > 2*c[1]:
			blue++
		}
	}
	return red, green, blue, len(plan.Opaque) + len(plan.Transparent)
}

// TestCoarserLODLevelDrawsWithItsOwnMaterial builds a statue whose Statue_LOD1 has a blue material of its own and checks that the level keeps it (PartLOD.Material), that AppendDrawItems hands it out as a second item with that material, and that Renderer draws the far statue blue and the near one red (#4076).
func TestCoarserLODLevelDrawsWithItsOwnMaterial(t *testing.T) {
	doc, _, _ := twoLODModelDoc(t, "Tree")
	doc.Materials = []gltf.Material{
		unlitGLTFMaterial("Stone", math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1}),
		unlitGLTFMaterial("Baked", math3d.Vec4{X: 0.05, Y: 0.1, Z: 1, W: 1}),
	}
	doc.Meshes[0].Primitives[0].Material = 0
	doc.Meshes[1].Primitives[0].Material = 1
	built := buildTreeModel(t, doc)
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("built %d drawables, want one with one part", len(built.Drawables))
	}
	p := &built.Drawables[0].Parts[0]
	if len(p.LODs) != 2 {
		t.Fatalf("part has %d LOD levels, want 2", len(p.LODs))
	}
	lv := &p.LODs[1]
	if lv.Material == nil || lv.MaterialID == p.MaterialID || !(lv.Material.BaseColor.Z >= 0.9) {
		t.Fatalf("LOD 1 material = %+v (ID %d, part ID %d), want its own blue material", lv.Material, lv.MaterialID, p.MaterialID)
	}
	if mat, id := p.LODMaterial(1); mat != lv.Material || id != lv.MaterialID {
		t.Errorf("LODMaterial(1) = %p, %d, want the level's", mat, id)
	}
	if mat, id := p.LODMaterial(0); mat != &p.Material || id != p.MaterialID {
		t.Errorf("LODMaterial(0) = %p, %d, want the part's", mat, id)
	}

	items := built.AppendDrawItems(nil)
	if len(items) != 2 || items[1].MaterialID != lv.MaterialID || items[1].MeshID != lv.MeshID || items[0].WorldBounds != items[1].WorldBounds {
		t.Fatalf("AppendDrawItems = %+v, want the part's item and one for LOD 1 with its material and the same bounds", items)
	}
	nearZ := lodCameraForLevel(t, items, 0)
	farZ := lodCameraForLevel(t, items, 1)
	var q render3d.Queue
	plan := q.Build(lodCamera(farZ).ViewProj(), math3d.Vec3{Z: farZ}, items)
	if len(plan.Opaque) != 1 || plan.Opaque[0].MaterialID != lv.MaterialID || plan.Opaque[0].LODIndex != 1 {
		t.Fatalf("far plan = %+v, want one draw of LOD 1 with material %d", plan.Opaque, lv.MaterialID)
	}

	if red, _, blue, draws := lodColorCounts(t, built, nearZ); draws != 1 || red == 0 || blue != 0 {
		t.Errorf("near statue: %d draws, %d red and %d blue pixels, want one red draw", draws, red, blue)
	}
	if red, _, blue, draws := lodColorCounts(t, built, farZ); draws != 1 || blue == 0 || red != 0 {
		t.Errorf("far statue: %d draws, %d red and %d blue pixels, want one blue draw", draws, red, blue)
	}

	// A Renderer draws the level's own material as edited after registration, as it does a part's Material, so cutscene material tracks reach it.
	sr, r := newLODColorRenderer(t, built)
	if _, _, blue, _ := lodFrameColorCounts(t, sr, r, farZ); blue == 0 {
		t.Fatal("far statue before the edit has no blue pixels")
	}
	lv.Material.BaseColor = math3d.Vec4{X: 0.05, Y: 1, Z: 0.05, W: 1}
	if _, green, blue, _ := lodFrameColorCounts(t, sr, r, farZ); green == 0 || blue != 0 {
		t.Errorf("far statue after editing LOD 1's material green: %d green and %d blue pixels, want only green", green, blue)
	}
}

// TestBillboardLODReplacesEveryPart builds a tree whose trunk and canopy give way to a one-part billboard card at Tree_LOD2 and checks that past the card's threshold only the card is drawn, with its own textured alpha-cutout material, while nearer levels draw both parts (#4076).
func TestBillboardLODReplacesEveryPart(t *testing.T) {
	built := buildTreeModel(t, treeLODModelDoc(t))
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 2 {
		t.Fatalf("built %d drawables, want one with two parts", len(built.Drawables))
	}
	trunk, canopy := &built.Drawables[0].Parts[0], &built.Drawables[0].Parts[1]
	if len(trunk.LODs) != 3 || len(canopy.LODs) != 3 {
		t.Fatalf("trunk has %d levels and canopy %d, want 3 each", len(trunk.LODs), len(canopy.LODs))
	}
	if trunk.LODs[1].Material != nil || canopy.LODs[1].Material != nil {
		t.Error("LOD 1 uses the base materials, want no material of its own")
	}
	if len(canopy.LODs[2].Mesh.Positions) != 0 {
		t.Errorf("canopy LOD 2 has %d vertices, want it hidden", len(canopy.LODs[2].Mesh.Positions))
	}
	card := trunk.LODs[2].Material
	if card == nil || card.BaseColorTexture == nil || card.AlphaMode != render3d.AlphaMask {
		t.Fatalf("card material = %+v, want its own textured alpha-cutout material", card)
	}

	items := built.AppendDrawItems(nil)
	if len(items) != 3 {
		t.Fatalf("AppendDrawItems gave %d items, want trunk, card and canopy", len(items))
	}
	for _, it := range items[1:] {
		if it.WorldBounds != items[0].WorldBounds {
			t.Fatalf("item bounds %v and %v differ, want the drawable's shared box", it.WorldBounds, items[0].WorldBounds)
		}
	}
	for level, want := range []int{2, 2, 1} {
		z := lodCameraForLevel(t, items, level)
		var q render3d.Queue
		plan := q.Build(lodCamera(z).ViewProj(), math3d.Vec3{Z: z}, items)
		draws := append(slices.Clone(plan.Opaque), plan.Transparent...)
		if len(draws) != want {
			t.Fatalf("level %d: %d draws %+v, want %d", level, len(draws), draws, want)
		}
		if level == 2 {
			_, p, ok := built.Part(draws[0].ID)
			if !ok || p != trunk {
				t.Fatalf("level 2 draw %+v names part %p, want the trunk", draws[0], p)
			}
			mat, id := p.LODMaterial(draws[0].LODIndex)
			if mat != card || draws[0].MaterialID != id || draws[0].MeshID != trunk.LODs[2].MeshID {
				t.Fatalf("level 2 draw %+v, want the card with material %d", draws[0], id)
			}
		}
		red, green, blue, n := lodColorCounts(t, built, z)
		if n != want {
			t.Errorf("Renderer at level %d: %d draws, want %d", level, n, want)
		}
		if level < 2 && (red == 0 || green == 0 || blue != 0) {
			t.Errorf("Renderer at level %d: %d red, %d green and %d blue pixels, want the red trunk and green canopy only", level, red, green, blue)
		}
		if level == 2 && (blue == 0 || red != 0 || green != 0) {
			t.Errorf("Renderer at level 2: %d red, %d green and %d blue pixels, want the blue card only", red, green, blue)
		}
	}
}

// TestExportGLBKeepsLODLevelMaterials exports the billboard tree with ExportOptions.LODs and checks that each level's mesh keeps its own materials, the card level has only the card with its textured material, and building the file reads the same chain back and exports it the same way (#4076).
func TestExportGLBKeepsLODLevelMaterials(t *testing.T) {
	built := buildTreeModel(t, treeLODModelDoc(t))
	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true}), nil)
	if err != nil {
		t.Fatal(err)
	}
	materials := func(doc *gltf.Document, node string) []string {
		ni := scenemodel.FindNode(doc, node)
		if ni < 0 || doc.Nodes[ni].Mesh < 0 {
			t.Fatalf("exported GLB has no drawn node %q", node)
		}
		var names []string
		for _, prim := range doc.Meshes[doc.Nodes[ni].Mesh].Primitives {
			names = append(names, doc.Materials[prim.Material].Name)
		}
		return names
	}
	if got := materials(out, "Tree_LOD1"); !slices.Equal(got, []string{"Bark", "Leaves"}) {
		t.Errorf("Tree_LOD1 materials = %v, want [Bark Leaves]", got)
	}
	if got := materials(out, "Tree_LOD2"); !slices.Equal(got, []string{"Card"}) {
		t.Fatalf("Tree_LOD2 materials = %v, want [Card]", got)
	}
	ni := scenemodel.FindNode(out, "Tree_LOD2")
	cardMat := out.Materials[out.Meshes[out.Nodes[ni].Mesh].Primitives[0].Material]
	if cardMat.BaseColorTexture == nil || cardMat.AlphaMode != gltf.AlphaMask {
		t.Errorf("exported card material = %+v, want its texture and alpha cutout", cardMat)
	}

	again := buildTreeModel(t, out)
	if len(again.Drawables) != 1 || len(again.Drawables[0].Parts) != 2 {
		t.Fatalf("rebuilt %d drawables, want one with two parts", len(again.Drawables))
	}
	trunk, canopy := &again.Drawables[0].Parts[0], &again.Drawables[0].Parts[1]
	if len(trunk.LODs) != 3 || trunk.LODs[2].Material == nil || trunk.LODs[2].Material.BaseColorTexture == nil || trunk.LODs[1].Material != nil {
		t.Fatalf("rebuilt trunk levels = %d, want the card's own textured material at LOD 2 only", len(trunk.LODs))
	}
	if len(canopy.LODs) != 3 || len(canopy.LODs[2].Mesh.Positions) != 0 {
		t.Fatalf("rebuilt canopy levels = %d, want it hidden at LOD 2", len(canopy.LODs))
	}
	reexported, err := gltf.Load(exportBytes(t, again, scenemodel.ExportOptions{LODs: true}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{"Tree", "Tree_LOD1", "Tree_LOD2"} {
		if got, want := materials(reexported, node), materials(out, node); !slices.Equal(got, want) {
			t.Errorf("re-exported %s materials = %v, want %v", node, got, want)
		}
	}
}
