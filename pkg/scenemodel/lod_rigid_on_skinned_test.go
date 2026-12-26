package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// heroNearZ, heroMidZ and heroFarZ are camera distances that draw levels 0, 1 and 2 of heroDoc's Hero with the default thresholds.
const heroNearZ, heroMidZ, heroFarZ = 8, 40, 110

// heroDoc returns a glTF model of a character under an Armature node at armature: a red quad and a coarser green triangle skinned to joint Hips, and a blue far card without a skin, cardHalfWidth wide on each side. The levels are siblings named Hero_LOD0 to Hero_LOD2, or with msft the MSFT_lod alternates Hero_Mid and Hero_Card of Hero.
func heroDoc(msft bool, armature math3d.Vec3, cardHalfWidth float32) *gltf.Document {
	prim := func(skinned bool, mat int, indices []uint32, pos ...math3d.Vec3) gltf.Mesh {
		p := gltf.Primitive{Mode: gltf.ModeTriangles, Material: mat, Positions: pos, Indices: indices}
		for range pos {
			p.Normals = append(p.Normals, math3d.Vec3{Z: 1})
			if skinned {
				p.Joints0 = append(p.Joints0, [4]uint16{})
				p.Weights0 = append(p.Weights0, math3d.Vec4{X: 1})
			}
		}
		return gltf.Mesh{Primitives: []gltf.Primitive{p}}
	}
	quad := []uint32{0, 1, 2, 0, 2, 3}
	names := [3]string{"Hero_LOD0", "Hero_LOD1", "Hero_LOD2"}
	if msft {
		names = [3]string{"Hero", "Hero_Mid", "Hero_Card"}
	}
	root, hips := lodMaterialNode("Armature", -1), lodMaterialNode("Hips", -1)
	root.Translation, root.Children, hips.Parent = armature, []int{1, 2, 3, 4}, 0
	doc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{root, hips},
		Skins:  []gltf.Skin{{Joints: []int{1}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}}},
		Meshes: []gltf.Mesh{
			prim(true, 0, quad, math3d.Vec3{X: -2, Y: -2}, math3d.Vec3{X: 2, Y: -2}, math3d.Vec3{X: 2, Y: 2}, math3d.Vec3{X: -2, Y: 2}),
			prim(true, 1, []uint32{0, 1, 2}, math3d.Vec3{X: -2, Y: -2}, math3d.Vec3{X: 2, Y: -2}, math3d.Vec3{Y: 2}),
			prim(false, 2, quad, math3d.Vec3{X: -cardHalfWidth, Y: -2}, math3d.Vec3{X: cardHalfWidth, Y: -2}, math3d.Vec3{X: cardHalfWidth, Y: 2}, math3d.Vec3{X: -cardHalfWidth, Y: 2}),
		},
		Materials: []gltf.Material{
			unlitGLTFMaterial("Skin", math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1}),
			unlitGLTFMaterial("SkinMid", math3d.Vec4{X: 0.05, Y: 1, Z: 0.05, W: 1}),
			unlitGLTFMaterial("Card", math3d.Vec4{X: 0.05, Y: 0.05, Z: 1, W: 1}),
		},
	}
	for i, name := range names {
		n := lodMaterialNode(name, i)
		n.Parent = 0
		if i < 2 {
			n.Skin = 0
		}
		if msft && i == 0 {
			n.LODs = []int{3, 4}
		}
		doc.Nodes = append(doc.Nodes, n)
	}
	return doc
}

// heroDrawable returns the one drawable of built, checking that it is skinned and has a skinned level 1 and a rigid level 2 drawn with the material Card.
func heroDrawable(t *testing.T, built *scenemodel.Built) *scenemodel.Drawable {
	t.Helper()
	if len(built.Drawables) != 1 || built.Drawables[0].Skin == nil || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("%d drawables, want one skinned drawable with one part", len(built.Drawables))
	}
	d := built.Drawables[0]
	p := &d.Parts[0]
	if len(p.LODs) != 3 {
		t.Fatalf("%d LOD levels, want 3", len(p.LODs))
	}
	if p.LODs[1].Skin == nil || p.LODs[2].Skin != nil {
		t.Fatalf("level 1 skinned %v, level 2 skinned %v, want level 1 only", p.LODs[1].Skin != nil, p.LODs[2].Skin != nil)
	}
	if mat, _ := p.LODMaterial(2); mat == &p.Material || mat.BaseColor.Z != 1 {
		t.Fatalf("level 2 draws with %+v, want the card's own blue material", mat)
	}
	return d
}

// moveNode moves n by by in its parent's space.
func moveNode(n *scene3d.Node, by math3d.Vec3) {
	l := n.Local
	l.Pos = l.Pos.Add(by)
	n.SetLocal(l)
}

// heroFrame renders a frame of r from z and returns the LOD level of its one draw and the mean column of the card's blue pixels.
func heroFrame(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, z float32) (level int, meanX float64) {
	t.Helper()
	_, _, _, draws := lodFrameColorCounts(t, sr, r, z)
	if draws != 1 {
		t.Fatalf("z %v: %d draws, want 1", z, draws)
	}
	img := sr.Image()
	var sum, n float64
	for y := range lodColorHeight {
		for x := range lodColorWidth {
			o := img.PixOffset(x, y)
			if c := img.Pix[o : o+3]; c[2] > 120 && int(c[2]) > 2*int(c[0]) && int(c[2]) > 2*int(c[1]) {
				sum += float64(x)
				n++
			}
		}
	}
	if n == 0 {
		t.Fatalf("z %v: no blue pixels, want the card", z)
	}
	return r.Plan().Opaque[0].LODIndex, sum / n
}

// TestSkinnedDrawableDrawsRigidLOD loads a character with two skinned levels and a far card without a skin, as _LOD<n> siblings and as MSFT_lod alternates, and checks that each level draws at its distance, that the card costs no skinning of its own, stays put when a joint moves and moves with the drawable's node (#5159).
func TestSkinnedDrawableDrawsRigidLOD(t *testing.T) {
	for _, msft := range []bool{false, true} {
		name := "siblings"
		if msft {
			name = "MSFT_lod"
		}
		t.Run(name, func(t *testing.T) {
			built := buildTreeModel(t, heroDoc(msft, math3d.Vec3{}, 2))
			d := heroDrawable(t, built)
			sr := gpu.NewSoftwareRenderer(lodColorWidth, lodColorHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "rigid-lod", DisableGPUSkinning: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			for level, z := range []float32{heroNearZ, heroMidZ, heroFarZ} {
				red, green, blue, draws := lodFrameColorCounts(t, sr, r, z)
				counts := [3]int{red, green, blue}
				if draws != 1 || r.Plan().Opaque[0].LODIndex != level {
					t.Fatalf("z %v: draws %+v, want level %d alone", z, r.Plan().Opaque, level)
				}
				for k, n := range counts {
					if (n > 0) != (k == level) {
						t.Fatalf("z %v: %v red, green and blue pixels, want only level %d's color", z, counts, level)
					}
				}
				// Level 1 has a material of its own, so it is skinned on its own when drawn; the card must not be.
				want := 0
				if level == 1 {
					want = 1
				}
				if got := r.FramePrepStats().CPUSkinnedBy[scenemodel.CPUSkinLODMaterial]; got != want {
					t.Fatalf("level %d: %d levels skinned, want %d", level, got, want)
				}
			}

			_, x0 := heroFrame(t, sr, r, heroFarZ)
			hips, move := d.Skin.Joints[0], math3d.Vec3{X: 2}
			moveNode(hips, move)
			if level, x := heroFrame(t, sr, r, heroFarZ); level != 2 || x != x0 {
				t.Fatalf("after moving the joint: level %d, mean x %v from %v, want the card where it was", level, x, x0)
			}
			moveNode(hips, math3d.Vec3{X: 10})
			moveNode(d.Node, math3d.Vec3{X: 12})
			if level, x := heroFrame(t, sr, r, heroFarZ); level != 2 || !(x >= x0+5) {
				t.Fatalf("after moving the node: level %d, mean x %v from %v, want the card moved right", level, x, x0)
			}
		})
	}
}

// TestRigidLODMorphKeepsGPUSkinning checks that a far card with morph targets does not move the skinned part to CPU skinning, as a skinned level with targets does (#5159).
func TestRigidLODMorphKeepsGPUSkinning(t *testing.T) {
	doc := heroDoc(false, math3d.Vec3{}, 2)
	doc.Meshes[2].Primitives[0].Targets = []gltf.MorphTarget{{Positions: make([]math3d.Vec3, 4)}}
	built := buildTreeModel(t, doc)
	heroDrawable(t, built)
	sr, r := newLODColorRenderer(t, built)
	for _, z := range []float32{heroNearZ, heroFarZ} {
		lodFrameColorCounts(t, sr, r, z)
		if s := r.FramePrepStats(); s.CPUSkinnedParts != 0 {
			t.Fatalf("z %v: %d parts skinned on the CPU for %v, want none", z, s.CPUSkinnedParts, s.CPUSkinnedBy)
		}
	}
}

// TestRigidLODKeepsVisibleBodyPosed looks past the character at the end of a wide far card and checks that a body drawn because its drawable's box reaches the view was posed for the frame, not culled and left at an old pose (#5159).
func TestRigidLODKeepsVisibleBodyPosed(t *testing.T) {
	built := buildTreeModel(t, heroDoc(false, math3d.Vec3{}, 12))
	heroDrawable(t, built)
	_, r := newLODColorRenderer(t, built)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 9, Z: heroNearZ}, math3d.DegToRad(45), float32(lodColorWidth)/lodColorHeight, 0.1, 200)
	cam.LookAt(math3d.Vec3{X: 9}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, levelLights); err != nil {
		t.Fatal(err)
	}
	if n, culled := len(r.Plan().Opaque), r.FramePrepStats().SkinCulledParts; n != 1 || culled != 0 {
		t.Fatalf("%d draws with %d skinned parts culled, want the body drawn and posed", n, culled)
	}
}

// TestHandBuiltRigidLODDrawsPartMaterial gives a skinned part a far level with neither a skin nor a material and checks that it draws in the part's material, follows an edit to it, and is exported without a skin (#5159).
func TestHandBuiltRigidLODDrawsPartMaterial(t *testing.T) {
	doc := heroDoc(false, math3d.Vec3{}, 2)
	doc.Nodes[0].Children, doc.Nodes = []int{1, 2}, doc.Nodes[:3]
	built := buildTreeModel(t, doc)
	d := built.Drawables[0]
	p := &d.Parts[0]
	card := render3d.Mesh{Positions: []math3d.Vec3{{X: -2, Y: -2}, {X: 2, Y: -2}, {Y: 2}}, Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}}, Indices: []uint32{0, 1, 2}}
	p.LODs = []scenemodel.PartLOD{
		{Mesh: p.Mesh, MeshID: p.MeshID, Skin: p.Skin, MinScreenRatio: 0.25},
		{Mesh: card, MeshID: uint32(built.Meshes)},
	}
	built.Meshes++
	built.GeometryChanged(d)
	sr, r := newLODColorRenderer(t, built)
	if red, _, _, draws := lodFrameColorCounts(t, sr, r, heroFarZ); red == 0 || draws != 1 || r.Plan().Opaque[0].LODIndex != 1 {
		t.Fatalf("far frame: %d red pixels, draws %+v, want level 1 in the part's red", red, r.Plan().Opaque)
	}
	p.Material.BaseColor = math3d.Vec4{X: 0.05, Y: 0.05, Z: 1, W: 1}
	if red, _, blue, _ := lodFrameColorCounts(t, sr, r, heroFarZ); red != 0 || blue == 0 {
		t.Fatalf("after making the part blue: %d red and %d blue pixels, want blue only", red, blue)
	}
	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if i := scenemodel.FindNode(out, "Hero_LOD1"); i < 0 || out.Nodes[i].Skin >= 0 || out.Nodes[i].Mesh < 0 {
		t.Fatalf("exported Hero_LOD1 is node %d, want a mesh node without a skin", i)
	}
}

// TestExportGLBRoundTripsRigidLODOfSkinned exports a character standing away from the origin with its rigid far level and checks that the level has no skin or joint influences, that the model loads back with the same three levels, and that the card is still drawn where it was, with and without Flatten (#5159).
func TestExportGLBRoundTripsRigidLODOfSkinned(t *testing.T) {
	at := math3d.Vec3{X: 5, Y: 1}
	for _, tc := range []struct {
		name          string
		msft, flatten bool
	}{
		{name: "siblings"},
		{name: "MSFT_lod", msft: true},
		{name: "flatten", flatten: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildTreeModel(t, heroDoc(tc.msft, at, 2))
			want := heroDrawable(t, built)
			data := exportBytes(t, built, scenemodel.ExportOptions{LODs: true, Flatten: tc.flatten})
			doc, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatal(err)
			}
			card := scenemodel.FindNode(doc, "Hero_LOD2")
			if card < 0 || doc.Nodes[card].Skin >= 0 {
				t.Fatalf("exported Hero_LOD2 is node %d, want a node without a skin", card)
			}
			if prims := doc.Meshes[doc.Nodes[card].Mesh].Primitives; len(prims) != 1 || len(prims[0].Joints0) != 0 {
				t.Fatalf("exported card has %d primitives, want one without joint influences", len(prims))
			}
			got := heroDrawable(t, buildTreeModel(t, doc))
			for k := range want.Parts[0].LODs {
				w, g := &want.Parts[0].LODs[k], &got.Parts[0].LODs[k]
				if g.Triangles != w.Triangles || g.Vertices != w.Vertices || g.MinScreenRatio != w.MinScreenRatio {
					t.Errorf("level %d loads back with %d triangles, %d vertices and ratio %v, want %d, %d and %v", k, g.Triangles, g.Vertices, g.MinScreenRatio, w.Triangles, w.Vertices, w.MinScreenRatio)
				}
			}
			if p := got.Node.WorldMatrix().TransformPoint(math3d.Vec3{}); !(p.Sub(at).Len() <= 1e-5) {
				t.Errorf("the card loads back at %v, want %v", p, at)
			}
		})
	}
}

// TestRigidLODSidecarTargets checks which *.import.yaml level targets a skinned part takes: a mesh, or a node of another model, without joint influences is a rigid level, and a mesh whose joint influences no skin poses is left out (#5159).
func TestRigidLODSidecarTargets(t *testing.T) {
	for _, tc := range []struct {
		name string
		lod  importsettings.ModelLOD
		want int
	}{
		{name: "rigid mesh", lod: importsettings.ModelLOD{Mesh: "Card"}, want: 2},
		{name: "rigid node of another model", lod: importsettings.ModelLOD{Model: "models/far.glb", Node: "Hero_Card"}, want: 2},
		{name: "mesh with joint influences", lod: importsettings.ModelLOD{Mesh: "Mid"}, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := heroDoc(true, math3d.Vec3{}, 2)
			doc.Nodes[2].LODs = nil
			doc.Nodes[0].Children, doc.Nodes = []int{1, 2}, doc.Nodes[:3]
			doc.Meshes[0].Name, doc.Meshes[1].Name, doc.Meshes[2].Name = "Body", "Mid", "Card"
			built, err := scenemodel.Build(&sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "models/hero.glb"}}}},
			}, scene3d.NewScene().Root(), &mapModelResolver{
				models: map[string]*gltf.Document{"models/hero.glb": doc, "models/far.glb": heroDoc(true, math3d.Vec3{}, 2)},
				sidecars: map[string]*importsettings.File{"models/hero.glb": {
					Version: importsettings.CurrentVersion,
					Model:   &importsettings.Model{LODs: []importsettings.ModelLOD{{MinScreenRatio: 0.3}, tc.lod}},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			p := &built.Drawables[0].Parts[0]
			if p.Skin == nil || len(p.LODs) != tc.want {
				t.Fatalf("skinned %v with %d levels, want a skinned part with %d", p.Skin != nil, len(p.LODs), tc.want)
			}
			if tc.want == 2 && p.LODs[1].Skin != nil {
				t.Fatal("the level is skinned, want it rigid")
			}
		})
	}
}

// TestApplyPointersSkipRigidLODWithoutMaterial clears the material of a loaded rigid level, so it draws in its part's, and checks that a KHR_animation_pointer sample on the glTF material it had does not reach for the missing one and one on the part's material still applies (#5159).
func TestApplyPointersSkipRigidLODWithoutMaterial(t *testing.T) {
	built := buildTreeModel(t, heroDoc(false, math3d.Vec3{}, 2))
	p := &heroDrawable(t, built).Parts[0]
	p.LODs[2].Material = nil
	const factor = "/pbrMetallicRoughness/baseColorFactor"
	white := []float32{1, 1, 1, 1}
	n := built.ApplyPointers("tree", []gltf.PointerSample{{Pointer: "/materials/2" + factor, Values: white}, {Pointer: "/materials/0" + factor, Values: white}})
	if want := (math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}); n != 1 || p.Material.BaseColor != want {
		t.Fatalf("applied %d samples, part color %v, want 1 and %v", n, p.Material.BaseColor, want)
	}
}
