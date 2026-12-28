package scenemodel_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// The nodes of levelNodeDoc, and the end of its camera range that draws each level.
const (
	levelRoot, levelBody, levelFar = 0, 1, 2
	levelNearZ, levelFarZ          = 8, 70
)

// levelNodeDoc returns a model whose node 1, Body, draws a red quad and whose node 2, Body_LOD1, draws a blue one as its coarser level: a sibling of it, or with msft its MSFT_lod alternate. A "slide" target moves each quad 3 to the right. Both nodes stand 0.5 above their parent, node 0, and mesh 2, a green quad, is not used.
func levelNodeDoc(msft bool) *gltf.Document {
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	mesh := func(name string, mat int) gltf.Mesh {
		p := lodMaterialPrim(quad, math3d.Vec3One(), math3d.Vec3{}, mat)
		p.Targets = []gltf.MorphTarget{{Positions: slices.Repeat([]math3d.Vec3{{X: 3}}, 4)}}
		return gltf.Mesh{Name: name, Primitives: []gltf.Primitive{p}, Weights: []float32{0}, Extras: json.RawMessage(`{"targetNames":["slide"]}`)}
	}
	doc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{levelRoot}}},
		Materials: []gltf.Material{
			unlitGLTFMaterial("Red", math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1}),
			unlitGLTFMaterial("Blue", math3d.Vec4{X: 0.05, Y: 0.05, Z: 1, W: 1}),
			unlitGLTFMaterial("Green", math3d.Vec4{X: 0.05, Y: 1, Z: 0.05, W: 1}),
		},
		Meshes: []gltf.Mesh{mesh("Quad", 0), mesh("Quad_LOD1", 1), mesh("Green", 2)},
		Nodes:  []gltf.Node{lodMaterialNode("Root", -1), lodMaterialNode("Body", 0), lodMaterialNode("Body_LOD1", 1)},
	}
	doc.Meshes[2].Primitives[0].Targets, doc.Meshes[2].Weights, doc.Meshes[2].Extras = nil, nil, nil
	n := doc.Nodes
	n[levelBody].Parent, n[levelFar].Parent = levelRoot, levelRoot
	n[levelBody].Translation, n[levelFar].Translation = math3d.Vec3{Y: 0.5}, math3d.Vec3{Y: 0.5}
	n[levelRoot].Children = []int{levelBody, levelFar}
	if msft {
		n[levelRoot].Children, n[levelBody].LODs, n[levelFar].Parent = []int{levelBody}, []int{levelFar}, -1
	}
	return doc
}

// levelForms runs test for a chain of _LOD<n> siblings and for one of MSFT_lod alternates.
func levelForms(t *testing.T, test func(t *testing.T, msft bool)) {
	for _, msft := range []bool{false, true} {
		t.Run(map[bool]string{false: "siblings", true: "MSFT_lod"}[msft], func(t *testing.T) { test(t, msft) })
	}
}

// buildLevelModel builds doc as the model of object tree, with its material variants.
func buildLevelModel(t *testing.T, doc *gltf.Document) *scenemodel.Built {
	t.Helper()
	scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "tree", Model: "models/tree.glb"}}}}}
	built, err := scenemodel.BuildWith(scene, scene3d.NewScene().Root(), docMapResolver{"models/tree.glb": doc}, scenemodel.BuildOptions{MaterialVariants: true})
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// levelAnimations returns the animations of doc on the nodes built made for them.
func levelAnimations(t *testing.T, built *scenemodel.Built, doc *gltf.Document) (out []scenemodel.GLBAnimation) {
	t.Helper()
	nodes := built.Models["tree"].Nodes
	for _, a := range doc.Animations {
		anim := scenemodel.GLBAnimation{Name: a.Name}
		for _, ch := range a.Channels {
			if nodes[ch.TargetNode] == nil {
				t.Fatalf("Model.Nodes has no node for %q, which animation %q moves", doc.Nodes[ch.TargetNode].Name, a.Name)
			}
			g := scenemodel.GLBChannel{Node: nodes[ch.TargetNode], Path: scenemodel.GLBPath(ch.Path), Times: ch.Times}
			for v := range slices.Chunk(ch.Values, ch.Stride) {
				if ch.Path == gltf.PathWeights {
					g.Weights = append(g.Weights, v)
				} else {
					g.Translations = append(g.Translations, math3d.Vec3{X: v[0], Y: v[1], Z: v[2]})
				}
			}
			anim.Channels = append(anim.Channels, g)
		}
		out = append(out, anim)
	}
	return out
}

// animateLevel adds an animation to doc that moves node ni to X = 4 and its "slide" weight to 1 within a second.
func animateLevel(doc *gltf.Document, name string, ni int) {
	times, y := []float32{0, 1}, doc.Nodes[ni].Translation.Y
	doc.Animations = append(doc.Animations, gltf.Animation{Name: name, Duration: 1, Channels: []gltf.AnimationChannel{
		{TargetNode: ni, Path: gltf.PathTranslation, Interpolation: gltf.InterpolationLinear, Times: times, Values: []float32{0, y, 0, 4, y, 0}, Stride: 3},
		{TargetNode: ni, Path: gltf.PathWeights, Interpolation: gltf.InterpolationLinear, Times: times, Values: []float32{0, 1}, Stride: 1},
	}})
}

// levelNodeOf returns the index of Body's coarser level k in doc.
func levelNodeOf(t *testing.T, doc *gltf.Document, msft bool, k int) int {
	t.Helper()
	body := scenemodel.FindNode(doc, "Body")
	if body < 0 {
		t.Fatal("no node Body")
	}
	name := fmt.Sprintf("Body_LOD%d", k)
	ni := scenemodel.FindNode(doc, name)
	if msft && (len(doc.Nodes[body].LODs) < k || doc.Nodes[body].LODs[k-1] != ni) {
		t.Fatalf("Body has alternates %v, want %s, node %d, at %d", doc.Nodes[body].LODs, name, ni, k-1)
	}
	siblings := func(nodes []int) bool { return slices.Contains(nodes, body) && slices.Contains(nodes, ni) }
	if ni < 0 || !msft && !siblings(doc.Scenes[0].Roots) && !slices.ContainsFunc(doc.Nodes, func(n gltf.Node) bool { return siblings(n.Children) }) {
		t.Fatalf("%s is node %d, want a sibling of Body", name, ni)
	}
	return ni
}

// TestLODLevelRoundTrip gives a coarser level's glTF node each thing it can have of its own, loads the model and exports it with ExportOptions.LODs, and checks that the level still has it and the finest node does not, that nothing is reported lost, and that all of it also holds for the exported file (#5230).
func TestLODLevelRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(doc *gltf.Document)
		check func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, farIndex int)
	}{
		{"transform", func(doc *gltf.Document) {
			n := &doc.Nodes[levelFar]
			n.Translation, n.Scale = math3d.Vec3{X: 4, Y: 1}, math3d.Vec3{X: 2, Y: 3, Z: 1}
			n.Rotation = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.5)
		}, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, _ int) {
			if want := (math3d.Transform{Pos: math3d.Vec3{X: 4, Y: 1}, Rot: math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.5), Scale: math3d.Vec3{X: 2, Y: 3, Z: 1}}); !far.Transform().ToMat4().ApproxEqual(want.ToMat4(), 1e-6) {
				t.Errorf("the level is at %+v, want %+v", far.Transform(), want)
			}
			if body.Translation != (math3d.Vec3{Y: 0.5}) {
				t.Errorf("Body is at %v, want it where it was", body.Translation)
			}
		}},
		{"children", func(doc *gltf.Document) {
			decals := addLODChild(doc, "Decals", 2, levelFar)
			doc.Nodes[decals].Translation = math3d.Vec3{X: 5}
			addLODChild(doc, "Badge", 2, decals)
		}, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, _ int) {
			decals := scenemodel.FindNode(doc, "Decals")
			if !slices.Equal(far.Children, []int{decals}) || len(body.Children) != 0 {
				t.Fatalf("the level has children %v and Body %v, want Decals, node %d, below the level", far.Children, body.Children, decals)
			}
			badge := scenemodel.FindNode(doc, "Badge")
			if n := doc.Nodes[decals]; n.Mesh < 0 || n.Translation != (math3d.Vec3{X: 5}) || !slices.Equal(n.Children, []int{badge}) || doc.Nodes[badge].Mesh < 0 {
				t.Errorf("Decals is %+v, want its mesh at X = 5 with Badge, node %d, below it", n, badge)
			}
		}},
		{"children of a level elsewhere", func(doc *gltf.Document) {
			doc.Nodes[levelFar].Translation = math3d.Vec3{X: 4}
			doc.Nodes[addLODChild(doc, "Decals", 2, levelFar)].Translation = math3d.Vec3{X: 5}
		}, func(t *testing.T, doc *gltf.Document, _, far *gltf.Node, _ int) {
			decals := scenemodel.FindNode(doc, "Decals")
			if !slices.Equal(far.Children, []int{decals}) || far.Translation != (math3d.Vec3{X: 4}) || doc.Nodes[decals].Translation != (math3d.Vec3{X: 5}) {
				t.Errorf("the level is %+v, want it at X = 4 with Decals, node %d, at X = 5 below it", far, decals)
			}
		}},
		{"extras", func(doc *gltf.Document) {
			doc.Nodes[levelBody].Extras, doc.Nodes[levelFar].Extras = json.RawMessage(`{"tag":"near"}`), json.RawMessage(`{"tag":"far"}`)
		}, func(t *testing.T, _ *gltf.Document, body, far *gltf.Node, _ int) {
			if string(far.Extras) != `{"tag":"far"}` || !strings.Contains(string(body.Extras), `"tag":"near"`) {
				t.Errorf("the level has extras %s and Body %s, want their own", far.Extras, body.Extras)
			}
		}},
		{"mesh name", func(doc *gltf.Document) { doc.Meshes[1].Name = "Impostor" }, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, _ int) {
			if b, f := doc.Meshes[body.Mesh].Name, doc.Meshes[far.Mesh].Name; b != "Quad" || f != "Impostor" {
				t.Errorf("the meshes are named %q and %q, want Quad and Impostor", b, f)
			}
		}},
		{"skin name", func(doc *gltf.Document) {
			// The level lists only the first of the skin's joints.
			hips := addLODChild(doc, "Hips", -1, levelRoot)
			head := addLODChild(doc, "Head", -1, hips)
			bind := []math3d.Mat4{math3d.Mat4Identity(), math3d.Mat4Identity()}
			doc.Skins = []gltf.Skin{{Name: "Rig", Skeleton: -1, Joints: []int{hips, head}, InverseBindMatrices: bind}, {Name: "FarRig", Skeleton: -1, Joints: []int{hips}, InverseBindMatrices: bind[:1]}}
			for i := range 2 {
				p := &doc.Meshes[i].Primitives[0]
				p.Joints0, p.Weights0 = make([][4]uint16, 4), slices.Repeat([]math3d.Vec4{{X: 1}}, 4)
				doc.Nodes[1+i].Skin = i
			}
		}, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, _ int) {
			if body.Skin < 0 || far.Skin < 0 {
				t.Fatalf("the nodes have skins %d and %d, want one each", body.Skin, far.Skin)
			}
			b, f := doc.Skins[body.Skin], doc.Skins[far.Skin]
			if b.Name != "Rig" || len(b.Joints) != 2 || f.Name != "FarRig" || len(f.Joints) != 1 {
				t.Errorf("the skins are %q with %d joints and %q with %d, want Rig with 2 and FarRig with 1", b.Name, len(b.Joints), f.Name, len(f.Joints))
			}
		}},
		{"name of a skin with the same joints", func(doc *gltf.Document) {
			hips := addLODChild(doc, "Hips", -1, levelRoot)
			for i, name := range []string{"Rig", "FarRig"} {
				doc.Skins = append(doc.Skins, gltf.Skin{Name: name, Skeleton: -1, Joints: []int{hips}, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}})
				p := &doc.Meshes[i].Primitives[0]
				p.Joints0, p.Weights0 = make([][4]uint16, 4), slices.Repeat([]math3d.Vec4{{X: 1}}, 4)
				doc.Nodes[1+i].Skin = i
			}
		}, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, _ int) {
			if body.Skin < 0 || far.Skin < 0 || doc.Skins[body.Skin].Name != "Rig" || doc.Skins[far.Skin].Name != "FarRig" {
				t.Errorf("the nodes have skins %d and %d of %+v, want Rig and FarRig", body.Skin, far.Skin, doc.Skins)
			}
		}},
		{"material variants", func(doc *gltf.Document) {
			doc.Variants = []gltf.MaterialVariant{{Name: "Day"}, {Name: "Night"}}
			doc.Meshes[0].Primitives[0].VariantMappings = map[int]int{0: 0, 1: 1}
			doc.Meshes[1].Primitives[0].VariantMappings = map[int]int{1: 2}
		}, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, _ int) {
			named := func(n *gltf.Node) map[string]string {
				out := make(map[string]string)
				for v, m := range doc.Meshes[n.Mesh].Primitives[0].VariantMappings {
					out[doc.Variants[v].Name] = doc.Materials[m].Name
				}
				return out
			}
			if got, want := named(body), map[string]string{"Day": "Red", "Night": "Blue"}; !maps.Equal(got, want) {
				t.Errorf("Body maps %v, want %v", got, want)
			}
			if got, want := named(far), map[string]string{"Night": "Green"}; !maps.Equal(got, want) {
				t.Errorf("the level maps %v, want %v", got, want)
			}
		}},
		{"no material variants", func(doc *gltf.Document) {
			doc.Variants = []gltf.MaterialVariant{{Name: "Day"}, {Name: "Night"}}
			doc.Meshes[0].Primitives[0].VariantMappings = map[int]int{1: 2}
		}, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, _ int) {
			if b, f := doc.Meshes[body.Mesh].Primitives[0].VariantMappings, doc.Meshes[far.Mesh].Primitives[0].VariantMappings; len(b) != 1 || len(f) != 0 {
				t.Errorf("Body maps %v and the level %v, want one mapping and none", b, f)
			}
		}},
		{"animation", func(doc *gltf.Document) {
			doc.Nodes[levelFar].Weights = []float32{0.25}
			animateLevel(doc, "Slide", levelFar)
		}, func(t *testing.T, doc *gltf.Document, body, far *gltf.Node, farIndex int) {
			if len(doc.Animations) != 1 || len(doc.Animations[0].Channels) != 2 {
				t.Fatalf("animations %+v, want one with two channels", doc.Animations)
			}
			for i, want := range [][]float32{{0, 0.5, 0, 4, 0.5, 0}, {0, 1}} {
				if ch := doc.Animations[0].Channels[i]; ch.TargetNode != farIndex || !slices.Equal(ch.Values, want) {
					t.Errorf("channel %d moves node %d through %v, want the level, node %d, through %v", i, ch.TargetNode, ch.Values, farIndex, want)
				}
			}
			if b, f := gltf.ResolveWeights(doc, scenemodel.FindNode(doc, body.Name)), gltf.ResolveWeights(doc, farIndex); !slices.Equal(b, []float32{0}) || !slices.Equal(f, []float32{0.25}) {
				t.Errorf("the nodes rest at weights %v and %v, want 0 and 0.25", b, f)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			levelForms(t, func(t *testing.T, msft bool) {
				doc := levelNodeDoc(msft)
				tc.edit(doc)
				opts := scenemodel.ExportOptions{LODs: true, NodeExtras: true}
				if msft {
					opts.LODFormat = scenemodel.LODFormatMSFT
				}
				// The second round exports the exported file.
				for range 2 {
					built := buildLevelModel(t, doc)
					if p := built.Models["tree"].LODProblems; len(p) != 0 {
						t.Fatalf("loading reports %q, want nothing", p)
					}
					var report scenemodel.ExportReport
					opts.Report, opts.Animations = &report, levelAnimations(t, built, doc)
					data := exportBytes(t, built, opts)
					validateGLBSpec(t, data)
					if len(report.Skipped) != 0 {
						t.Fatalf("Skipped = %+v, want none", report.Skipped)
					}
					var err error
					if doc, err = gltf.Load(data, nil); err != nil {
						t.Fatal(err)
					}
					far := levelNodeOf(t, doc, msft, 1)
					tc.check(t, doc, &doc.Nodes[scenemodel.FindNode(doc, "Body")], &doc.Nodes[far], far)
				}
			})
		})
	}
}

// TestLODLevelNodes checks which node each level is drawn at: a chain whose levels stand where the finest node does, with nothing of their own, gets no LODNodes, a level with a transform of its own a sibling of the finest node, whose place among the built nodes LODAlternateNodes tells, and the nodes below it stand below that (#5230).
func TestLODLevelNodes(t *testing.T) {
	levelForms(t, func(t *testing.T, msft bool) {
		doc := levelNodeDoc(msft)
		built := buildTreeModel(t, doc)
		if d := built.Drawables[0]; len(built.Drawables) != 1 || d.LODNodes != nil || built.Models["tree"].Nodes[levelFar] != nil {
			t.Fatalf("%d drawables, LODNodes %+v, want one that its level follows", len(built.Drawables), d.LODNodes)
		}

		doc = levelNodeDoc(msft)
		doc.Nodes[levelFar].Translation = math3d.Vec3{X: 4}
		decals := addLODChild(doc, "Decals", 2, levelFar)
		built = buildTreeModel(t, doc)
		nodes := built.Models["tree"].Nodes
		body := drawableByName(t, built, "Body")
		if len(body.LODNodes) != 2 || body.LODNodes[1].Node == nil || body.LODNodes[1].Node != nodes[levelFar] || body.LODNodes[0].Node != nil {
			t.Fatalf("LODNodes are %+v, want level 1 at its glTF node's", body.LODNodes)
		}
		if at := nodes[levelFar]; at.Parent() != nodes[levelRoot] || at.Local.Pos != (math3d.Vec3{X: 4}) || nodes[decals].Parent() != at {
			t.Errorf("Body_LOD1 is at %v under %v and Decals under %v, want it at X = 4 beside Body with Decals below it", at.Local.Pos, at.Parent(), nodes[decals].Parent())
		}
		if got, want := scenemodel.LODAlternateNodes(doc, levelBody), map[int]int{levelFar: levelRoot, decals: levelFar}; !maps.Equal(got, want) {
			t.Errorf("LODAlternateNodes = %v, want %v", got, want)
		}
		if n := drawableByName(t, built, "Decals").LODLevel(); n != 1 {
			t.Errorf("Decals is drawn at level %d, want 1", n)
		}
	})
}

// levelFrame draws a frame of level 1 with Renderer, checks that a render3d.Queue of AppendDrawItems places the same blue quad, and returns its mean column.
func levelFrame(t *testing.T, built *scenemodel.Built, frame func(z float32) (red, green, blue, draws int), column func() float64, wantX float32) float64 {
	t.Helper()
	if red, _, blue, draws := frame(levelNearZ); red == 0 || blue != 0 || draws != 1 {
		t.Fatalf("near: %d red and %d blue pixels in %d draws, want the red quad alone", red, blue, draws)
	}
	if red, _, blue, draws := frame(levelFarZ); red != 0 || blue == 0 || draws != 1 {
		t.Fatalf("far: %d red and %d blue pixels in %d draws, want the blue quad alone", red, blue, draws)
	}
	for level, z := range []float32{levelNearZ, levelFarZ} {
		var q render3d.Queue
		draws := q.Build(lodCamera(z).ViewProj(), math3d.Vec3{Z: z}, built.AppendDrawItems(nil)).Opaque
		if len(draws) != 1 || draws[0].LODIndex != level {
			t.Fatalf("the queue draws %+v at z %v, want one item at level %d", draws, z, level)
		}
		if at := draws[0].Transform.TransformPoint(math3d.Vec3{}); level == 1 && at.X != wantX {
			t.Errorf("the queue draws level 1 at %v, want X = %v", at, wantX)
		}
	}
	return column()
}

// TestLODLevelDrawnAtItsNode draws a level with a transform and morph weights of its own in Renderer and through AppendDrawItems, and checks that it is drawn at its node with its weights, moves with that node only, and is shown and switched with the finest one (#5230).
func TestLODLevelDrawnAtItsNode(t *testing.T) {
	levelForms(t, func(t *testing.T, msft bool) {
		draw := func(built *scenemodel.Built) func(wantX float32) float64 {
			sr, r := newLODColorRenderer(t, built)
			return func(wantX float32) float64 {
				t.Helper()
				return levelFrame(t, built, func(z float32) (int, int, int, int) { return lodFrameColorCounts(t, sr, r, z) }, func() float64 { return blueColumn(t, sr) }, wantX)
			}
		}
		x := draw(buildTreeModel(t, levelNodeDoc(msft)))(0)

		doc := levelNodeDoc(msft)
		doc.Nodes[levelFar].Translation.X = 4
		built := buildTreeModel(t, doc)
		body, far := built.Drawables[0], built.Models["tree"].Nodes[levelFar]
		frame := draw(built)
		moved := frame(4)
		if !(moved >= x+4) {
			t.Fatalf("the level is at column %v, want it right of %v, where it is drawn without its transform", moved, x)
		}
		if err := body.SetLODMorphWeights(1, []float32{1}); err != nil {
			t.Fatal(err)
		}
		if got := frame(4); !(got >= moved+3) {
			t.Errorf("at a weight of its own the level is at column %v from %v, want it moved right", got, moved)
		}
		if w := body.MorphWeights(); !slices.Equal(w, []float32{0}) || !slices.Equal(body.LODMorphWeights(1), []float32{1}) {
			t.Errorf("weights %v and level 1's %v, want 0 and 1", w, body.LODMorphWeights(1))
		}
		// SetMorphWeights moves every level again.
		if err := body.SetMorphWeights([]float32{0}); err != nil {
			t.Fatal(err)
		}
		if got := frame(4); got != moved || body.LODMorphWeights(1) != nil {
			t.Errorf("after SetMorphWeights the level is at column %v with weights %v of its own, want %v and none", got, body.LODMorphWeights(1), moved)
		}

		moveNode(far, math3d.Vec3{X: -4})
		if got := frame(0); got != x {
			t.Errorf("the level's node moved back to Body, but it is drawn at column %v, want %v", got, x)
		}
		sr, r := newLODColorRenderer(t, built)
		body.Node.SetVisible(false)
		if _, _, blue, draws := lodFrameColorCounts(t, sr, r, levelFarZ); blue != 0 || draws != 0 {
			t.Errorf("%d blue pixels in %d draws while Body is hidden, want none", blue, draws)
		}
		body.Node.SetVisible(true)
		if _, _, blue, _ := lodFrameColorCounts(t, sr, r, levelFarZ); blue == 0 {
			t.Error("no blue pixels once Body is shown again")
		}
	})
}

// TestLODLevelAnimation plays an animation of a level's glTF node, with a GLTFAnimation and with ApplyPointers, beside one of the finest node, and checks that each moves its own node and weights whichever comes first (#5230).
func TestLODLevelAnimation(t *testing.T) {
	levelForms(t, func(t *testing.T, msft bool) {
		doc := levelNodeDoc(msft)
		animateLevel(doc, "Far", levelFar)
		animateLevel(doc, "Near", levelBody)
		doc.Animations[1].Channels[1].Values = []float32{0.5, 0.5}
		for _, clips := range []string{"[Far, Near]", "[Near, Far]"} {
			scene, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: tree
        model: models/tree.glb
        components:
          gltfAnimation: {clip: ` + clips + `, loop: false, autoPlay: false}
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/tree.glb": doc})
			if err != nil {
				t.Fatal(err)
			}
			body, far := built.Drawables[0], built.Models["tree"].Nodes[levelFar]
			if far == nil {
				t.Fatal("no node was built for the animated level")
			}
			check := func(what string, x, weight float32) {
				t.Helper()
				if far.Local.Pos.X != x || !slices.Equal(body.LODMorphWeights(1), []float32{weight}) {
					t.Errorf("clips %s: %s the level is at %v with weights %v, want X = %v and %v", clips, what, far.Local.Pos, body.LODMorphWeights(1), x, weight)
				}
			}
			check("at the start", 0, 0)
			built.GLTFAnimation("tree").Seek(1e9)
			check("after a second", 4, 1)
			if w := body.MorphWeights(); !slices.Equal(w, []float32{0.5}) || body.Node.Local.Pos.X != 4 {
				t.Errorf("clips %s: Body is at %v with weights %v, want X = 4 and 0.5", clips, body.Node.Local.Pos, w)
			}

			samples := []gltf.PointerSample{{Pointer: "/nodes/2/weights", Values: []float32{0.75}}, {Pointer: "/nodes/1/weights", Values: []float32{0.25}}, {Pointer: "/nodes/2/translation", Values: []float32{2, 0, 0}}}
			if n := built.Models["tree"].ApplyPointers(samples); n != 3 {
				t.Errorf("ApplyPointers applied %d samples, want 3", n)
			}
			check("after ApplyPointers", 2, 0.75)
		}
	})
}

// TestLODLevelProblems checks that loading reports what a level's glTF node has that Build cannot keep (#5230).
func TestLODLevelProblems(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(doc *gltf.Document)
		// want is what the problem says after naming the level and the node.
		want string
	}{
		{"camera", func(doc *gltf.Document) {
			doc.Cameras = []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.1}}
			doc.Nodes[levelFar].Camera = 0
		}, "has a camera, which is not used"},
		{"light", func(doc *gltf.Document) {
			doc.Lights = []gltf.Light{{Type: gltf.LightPoint, Intensity: 1}}
			doc.Nodes[levelFar].Light = 0
		}, "has a light, which is not used"},
		{"lines", func(doc *gltf.Document) {
			p := doc.Meshes[1].Primitives[0]
			p.Mode, p.Targets = gltf.ModeLineStrip, nil
			doc.Meshes[1].Primitives = append(doc.Meshes[1].Primitives, p)
		}, "has line or point primitives, which are not drawn"},
		{"sheared matrix", func(doc *gltf.Document) { doc.Nodes[levelFar].MatrixNotTRS = true }, `has a sheared matrix, which a scene3d node cannot hold, so it is drawn in the place of "Body"`},
		{"instanced level", func(doc *gltf.Document) { doc.Nodes[levelFar].Instances = levelInstances() }, `is instanced with EXT_mesh_gpu_instancing, which is not used, because "Body" is not`},
		{"instanced finest level", func(doc *gltf.Document) {
			doc.Nodes[levelBody].Instances, doc.Nodes[levelFar].Translation.X = levelInstances(), 4
		}, `has a transform or an animation of its own, which it is not drawn with, because "Body" is instanced with EXT_mesh_gpu_instancing`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			levelForms(t, func(t *testing.T, msft bool) {
				doc := levelNodeDoc(msft)
				tc.edit(doc)
				want := []string{map[bool]string{false: "LOD level", true: "MSFT_lod alternate"}[msft] + ` "Body_LOD1" of node "Body" ` + tc.want}
				if got := buildTreeModel(t, doc).Models["tree"].LODProblems; !slices.Equal(got, want) {
					t.Errorf("LODProblems is %q, want %q", got, want)
				}
				if got := scenemodel.LODAlternateProblems(doc); !slices.Equal(got, want) {
					t.Errorf("LODAlternateProblems is %q, want %q", got, want)
				}
			})
		})
	}
}

// TestSetLODMorphWeightsErrors checks which weights SetLODMorphWeights refuses, leaving the level's as they are, and that fewer weights than targets leave the rest at zero (#5230).
func TestSetLODMorphWeightsErrors(t *testing.T) {
	doc := levelNodeDoc(false)
	doc.Nodes[levelFar].Translation.X = 4
	d := buildTreeModel(t, doc).Drawables[0]
	if err := d.SetLODMorphWeights(1, []float32{0.5}); err != nil {
		t.Fatal(err)
	}
	var nan float32
	nan /= nan
	for _, tc := range []struct {
		d       *scenemodel.Drawable
		level   int
		weights []float32
		want    string
	}{
		{nil, 1, []float32{1}, "nil drawable"},
		{d, 0, []float32{1}, "LOD 0 has no node of its own"},
		{d, 2, []float32{1}, "LOD 2 has no node of its own"},
		{d, 1, []float32{1, 1}, "2 weights for 1 morph targets"},
		{d, 1, []float32{nan}, "morph weight 0 is not finite"},
		{buildTreeModel(t, levelNodeDoc(false)).Drawables[0], 1, []float32{1}, "LOD 1 has no node of its own"},
	} {
		if err := tc.d.SetLODMorphWeights(tc.level, tc.weights); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("SetLODMorphWeights(%d, %v) gives %v, want an error with %q", tc.level, tc.weights, err, tc.want)
		}
	}
	if w := d.LODMorphWeights(1); !slices.Equal(w, []float32{0.5}) {
		t.Errorf("level 1 has weights %v after the errors, want 0.5", w)
	}
	if err := d.SetLODMorphWeights(1, []float32{}); err != nil || !slices.Equal(d.LODMorphWeights(1), []float32{0}) {
		t.Errorf("no weights give %v and level 1 %v, want 0", err, d.LODMorphWeights(1))
	}
	if err := d.SetLODMorphWeights(1, nil); err != nil || d.LODMorphWeights(1) != nil {
		t.Errorf("nil weights give %v and level 1 %v of its own, want none", err, d.LODMorphWeights(1))
	}
}

// levelInstances places a node's mesh twice.
func levelInstances() *gltf.NodeInstances {
	return &gltf.NodeInstances{Count: 2, Translations: []math3d.Vec3{{}, {Y: 3}}}
}

// TestLODLevelOfSkinnedDrawableAtItsNode moves the nodes of a skinned character's skinned level and rigid far level, and checks that the skinned one stays with its joints, as glTF places skinned meshes, the rigid one is drawn at its node, and the export keeps both transforms (#5230).
func TestLODLevelOfSkinnedDrawableAtItsNode(t *testing.T) {
	levelForms(t, func(t *testing.T, msft bool) {
		for _, cpu := range []bool{false, true} {
			// With the far level 3 to the right the character is wider, so it switches level from farther away.
			const x, midZ, farZ = 3, 70, 195
			doc := heroDoc(msft, math3d.Vec3{}, 2)
			doc.Meshes[1].Primitives[0].Material = doc.Meshes[2].Primitives[0].Material
			doc.Nodes[3].Translation.X, doc.Nodes[4].Translation.X = x, x
			built := buildTreeModel(t, doc)
			sr := gpu.NewSoftwareRenderer(lodColorWidth, lodColorHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "level-node", DisableGPUSkinning: cpu})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if red, _, blue, draws := lodFrameColorCounts(t, sr, r, heroNearZ); red == 0 || blue != 0 || draws != 1 {
				t.Fatalf("near: %d red and %d blue pixels in %d draws, want the finest level alone", red, blue, draws)
			}
			level, column := heroFrame(t, sr, r, midZ)
			if center := float64(lodColorWidth-1) / 2; level != 1 || !(column >= center-1.5 && column <= center+1.5) {
				t.Errorf("CPU skinning %v: level %d is drawn at column %v, want the skinned level 1 at its joints, column %v", cpu, level, column, center)
			}
			level, column = heroFrame(t, sr, r, farZ)
			if at := r.Plan().Opaque[0].Transform.TransformPoint(math3d.Vec3{}); level != 2 || at.X != x || !(column > float64(lodColorWidth)/2) {
				t.Errorf("CPU skinning %v: level %d is drawn at %v, column %v, want level 2 at its node, X = %v", cpu, level, at, column, x)
			}

			opts := scenemodel.ExportOptions{LODs: true}
			if msft {
				opts.LODFormat = scenemodel.LODFormatMSFT
			}
			out, err := gltf.Load(exportBytes(t, built, opts), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"Hero_LOD1", "Hero_LOD2"} {
				if ni := scenemodel.FindNode(out, name); ni < 0 || out.Nodes[ni].Translation.X != x {
					t.Errorf("%s is node %d of the export, want it at X = %v", name, ni, x)
				}
			}
		}
	})
}

// TestLODLevelOfNodeWithoutMesh gives an MSFT_lod alternate of a node without a mesh a place, extras and a child, and checks that both are drawn there at its level and that the export keeps them (#5230).
func TestLODLevelOfNodeWithoutMesh(t *testing.T) {
	doc := levelNodeDoc(true)
	doc.Nodes[levelBody].Mesh = -1
	addLODChild(doc, "Hat", 0, levelBody)
	n := &doc.Nodes[levelFar]
	n.Translation, n.Extras = math3d.Vec3{X: 4, Y: 0.5}, json.RawMessage(`{"tag":"far"}`)
	doc.Nodes[addLODChild(doc, "Decals", 2, levelFar)].Translation = math3d.Vec3{X: 5}
	for _, file := range []string{"the model", "its export"} {
		built := buildTreeModel(t, doc)
		if p := built.Models["tree"].LODProblems; len(p) != 0 {
			t.Fatalf("%s: problems %q, want none", file, p)
		}
		for name, x := range map[string]float32{"Body_LOD1": 4, "Decals": 9} {
			d := drawableByName(t, built, name)
			if at := d.Node.WorldMatrix().TransformPoint(math3d.Vec3{}); d.LODLevel() != 1 || !(at.Sub(math3d.Vec3{X: x, Y: 0.5}).Len() <= 1e-5) {
				t.Errorf("%s: %s is drawn at %v at level %d, want X = %v at level 1", file, name, at, d.LODLevel(), x)
			}
		}
		var err error
		if doc, err = gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT, NodeExtras: true}), nil); err != nil {
			t.Fatal(err)
		}
	}
	found := false
	for i := range doc.Nodes {
		found = found || string(doc.Nodes[i].Extras) == `{"tag":"far"}`
	}
	if !found {
		t.Error("the export has no node with the alternate's extras")
	}
}
