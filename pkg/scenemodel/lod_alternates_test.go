package scenemodel_test

import (
	"slices"
	"strings"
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

// lodChildNearZ and lodChildFarZ are camera distances that draw levels 0 and 1 of lodChildDoc's Body with the default thresholds.
const lodChildNearZ, lodChildFarZ = 8, 70

// lodChildDoc returns heroDoc's model with one MSFT_lod alternate that has a child: node 2, Body, draws the red quad; its alternate node 3, Body_LOD1, the green triangle; and node 4, Decals_LOD1, a child of the alternate, a blue quad centered on X = 4, beside the body. With skinned all three are skinned to joint Hips, else none is, and with morph a target of Decals_LOD1 moves it 3 to the right.
func lodChildDoc(skinned, morph bool) *gltf.Document {
	doc := heroDoc(true, math3d.Vec3{}, 2)
	n := doc.Nodes
	n[0].Children = []int{1, 2}
	n[2].Name, n[2].LODs = "Body", []int{3}
	n[3].Name, n[3].Parent, n[3].Children = "Body_LOD1", -1, []int{4}
	n[4].Name, n[4].Parent = "Decals_LOD1", 3
	decals := &doc.Meshes[2].Primitives[0]
	for i := range decals.Positions {
		decals.Positions[i].X += 4
	}
	if skinned {
		n[4].Skin = 0
		decals.Joints0, decals.Weights0 = make([][4]uint16, 4), slices.Repeat([]math3d.Vec4{{X: 1}}, 4)
	} else {
		n[2].Skin, n[3].Skin = -1, -1
		for i := range 2 {
			doc.Meshes[i].Primitives[0].Joints0, doc.Meshes[i].Primitives[0].Weights0 = nil, nil
		}
	}
	if morph {
		decals.Targets = []gltf.MorphTarget{{Positions: slices.Repeat([]math3d.Vec3{{X: 3}}, 4)}}
	}
	return doc
}

// addLODChild appends a node named name drawing mesh to doc as a child of node parent and returns its index.
func addLODChild(doc *gltf.Document, name string, mesh, parent int) int {
	n := lodMaterialNode(name, mesh)
	n.Parent = parent
	doc.Nodes = append(doc.Nodes, n)
	i := len(doc.Nodes) - 1
	doc.Nodes[parent].Children = append(doc.Nodes[parent].Children, i)
	return i
}

// blueColumn returns the mean column of the blue pixels of sr's last frame.
func blueColumn(t *testing.T, sr *gpu.SoftwareRenderer) float64 {
	t.Helper()
	img := sr.Image()
	var sum, n float64
	for y := range lodColorHeight {
		for x := range lodColorWidth {
			if c := img.Pix[img.PixOffset(x, y):]; c[2] > 120 && int(c[2]) > 2*int(c[0]) && int(c[2]) > 2*int(c[1]) {
				sum += float64(x)
				n++
			}
		}
	}
	if n == 0 {
		t.Fatal("no blue pixels, want the decals")
	}
	return sum / n
}

// TestMSFTLODAlternateChildDrawsAtItsLevel draws a node whose MSFT_lod alternate has a child with a mesh, rigid and skinned, with and without morph targets and with either skinning path, and checks that the child is drawn at the alternate's level only and follows its joint and its morph weights (#5160).
func TestMSFTLODAlternateChildDrawsAtItsLevel(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		skinned, morph, cpus bool
	}{
		{name: "rigid"},
		{name: "rigid with morph targets", morph: true},
		{name: "skinned", skinned: true},
		{name: "skinned with morph targets", skinned: true, morph: true},
		{name: "skinned on the CPU", skinned: true, cpus: true},
		{name: "skinned with morph targets on the CPU", skinned: true, morph: true, cpus: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildTreeModel(t, lodChildDoc(tc.skinned, tc.morph))
			if len(built.Drawables) != 2 {
				t.Fatalf("%d drawables, want Body and Decals_LOD1", len(built.Drawables))
			}
			decals := drawableByName(t, built, "Decals_LOD1")
			if (decals.Skin != nil) != tc.skinned {
				t.Fatalf("Decals_LOD1 skinned %v, want %v", decals.Skin != nil, tc.skinned)
			}
			sr := gpu.NewSoftwareRenderer(lodColorWidth, lodColorHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "lod-child", DisableGPUSkinning: tc.cpus})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			near := func() {
				t.Helper()
				red, green, blue, draws := lodFrameColorCounts(t, sr, r, lodChildNearZ)
				if red == 0 || green != 0 || blue != 0 || draws != 1 {
					t.Fatalf("near: %d red, %d green and %d blue pixels in %d draws, want the red body alone", red, green, blue, draws)
				}
				if n := r.FramePrepStats().CPUSkinnedBy[scenemodel.CPUSkinLODMaterial]; n != 0 {
					t.Fatalf("near: %d parts of coarser levels skinned, want none", n)
				}
			}
			far := func() float64 {
				t.Helper()
				red, green, blue, draws := lodFrameColorCounts(t, sr, r, lodChildFarZ)
				if red != 0 || green == 0 || blue == 0 || draws != 2 {
					t.Fatalf("far: %d red, %d green and %d blue pixels in %d draws, want the green body and the blue decals", red, green, blue, draws)
				}
				return blueColumn(t, sr)
			}
			near()
			x := far()
			if tc.skinned {
				moveNode(decals.Skin.Joints[0], math3d.Vec3{X: 3})
				if got := far(); !(got >= x+3) {
					t.Fatalf("after moving the joint the decals are at column %v from %v, want them moved right", got, x)
				}
				moveNode(decals.Skin.Joints[0], math3d.Vec3{X: -3})
			}
			if tc.morph {
				if err := decals.SetMorphWeights([]float32{1}); err != nil {
					t.Fatal(err)
				}
				if got := far(); !(got >= x+3) {
					t.Fatalf("at weight 1 the decals are at column %v from %v, want them moved right", got, x)
				}
			}
			near()
		})
	}
}

// TestMSFTLODAlternateChildDrawItems checks that a render3d.Queue draws AppendDrawItems's items of a rigid model as Renderer does, and that a skinned one, whose items stay at the finest level, has none for the coarser level's child (#5160).
func TestMSFTLODAlternateChildDrawItems(t *testing.T) {
	built := buildTreeModel(t, lodChildDoc(false, false))
	items := built.AppendDrawItems(nil)
	decals := scenemodel.DrawItemID(slices.Index(built.Drawables, drawableByName(t, built, "Decals_LOD1")), 0)
	for level, z := range []float32{lodChildNearZ, lodChildFarZ} {
		var q render3d.Queue
		draws := q.Build(lodCamera(z).ViewProj(), math3d.Vec3{Z: z}, items).Opaque
		if len(draws) != level+1 {
			t.Fatalf("level %d: %d draws, want %d", level, len(draws), level+1)
		}
		for _, d := range draws {
			if d.LODIndex != level || d.ID == decals && level == 0 {
				t.Errorf("level %d: item %#x drawn at level %d", level, d.ID, d.LODIndex)
			}
		}
	}

	built = buildTreeModel(t, lodChildDoc(true, false))
	if items := built.AppendDrawItems(nil); len(items) != 1 || len(items[0].LODs) != 0 {
		t.Fatalf("a skinned model has %d items, want its finest level's alone without LODs", len(items))
	}
}

// TestMSFTLODAlternateTrees checks which nodes of a chain draw at each level when the finest node has children, or it or its alternate has no mesh, and that each node below an alternate is built under the node it stands for (#5160).
func TestMSFTLODAlternateTrees(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(doc *gltf.Document)
		// near and far are the names of the nodes drawn at levels 0 and 1; the alternate's own mesh is drawn by Body, which it replaces, when that has a mesh.
		near, far []string
	}{
		{"child of the finest node", func(doc *gltf.Document) { addLODChild(doc, "Hat", 0, 2) }, []string{"Body", "Hat"}, []string{"Body", "Decals_LOD1"}},
		{"grandchild of the alternate", func(doc *gltf.Document) { addLODChild(doc, "Badge", 2, 4) }, []string{"Body"}, []string{"Badge", "Body", "Decals_LOD1"}},
		{"finest node without a mesh", func(doc *gltf.Document) { doc.Nodes[2].Mesh = -1; addLODChild(doc, "Hat", 0, 2) }, []string{"Hat"}, []string{"Body_LOD1", "Decals_LOD1"}},
		{"alternate without a mesh", func(doc *gltf.Document) { doc.Nodes[3].Mesh = -1 }, []string{"Body"}, []string{"Decals_LOD1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := lodChildDoc(false, false)
			tc.setup(doc)
			built := buildTreeModel(t, doc)
			model := built.Models["tree"]
			if len(model.LODProblems) != 0 {
				t.Fatalf("problems %q, want none", model.LODProblems)
			}
			if at := model.Nodes[4].Parent(); at != model.Nodes[2] {
				t.Fatalf("Decals_LOD1 is under %v, want Body", at)
			}
			_, r := newLODColorRenderer(t, built)
			for level, want := range [][]string{tc.near, tc.far} {
				z := []float32{lodChildNearZ, lodChildFarZ}[level]
				if _, err := r.Prepare(lodCamera(z), levelLights); err != nil {
					t.Fatal(err)
				}
				if n := len(r.Plan().Opaque); n != len(want) {
					t.Errorf("Renderer draws %d items at level %d, want %v", n, level, want)
				}
				var got []string
				var q render3d.Queue
				for _, d := range q.Build(lodCamera(z).ViewProj(), math3d.Vec3{Z: z}, built.AppendDrawItems(nil)).Opaque {
					got = append(got, built.Drawables[d.ID>>32-1].Node.Name)
				}
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Errorf("level %d draws %v, want %v", level, got, want)
				}
			}
			for _, d := range built.Drawables {
				want := 0
				if slices.Contains(tc.far, d.Node.Name) && !slices.Contains(tc.near, d.Node.Name) {
					want = 1
				}
				if got := d.LODLevel(); got != want {
					t.Errorf("LODLevel of %s is %d, want %d", d.Node.Name, got, want)
				}
			}
		})
	}
}

// TestMSFTLODAlternateGroupIsPosedTogether looks past the body at the decals of its coarser level and checks that both are drawn and posed, since one box culls them (#5160).
func TestMSFTLODAlternateGroupIsPosedTogether(t *testing.T) {
	built := buildTreeModel(t, lodChildDoc(true, false))
	_, r := newLODColorRenderer(t, built)
	// The left edge of the view at the model is just right of the body.
	half := float32(0.41421356*lodChildFarZ) * lodColorWidth / lodColorHeight
	x := half + 2.5
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: x, Z: lodChildFarZ}, math3d.DegToRad(45), float32(lodColorWidth)/lodColorHeight, 0.1, 200)
	cam.LookAt(math3d.Vec3{X: x}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, levelLights); err != nil {
		t.Fatal(err)
	}
	if n, culled := len(r.Plan().Opaque), r.FramePrepStats().SkinCulledParts; n != 2 || culled != 0 {
		t.Fatalf("%d draws with %d skinned parts culled, want the body and the decals drawn and posed", n, culled)
	}
}

// TestMSFTLODAlternateProblems checks that what cannot be drawn below an MSFT_lod alternate is reported when the model loads, by Model.LODProblems and LODAlternateProblems, and that nothing is for alternates without children (#5160).
func TestMSFTLODAlternateProblems(t *testing.T) {
	const decals = `node "Decals_LOD1" below MSFT_lod alternate "Body_LOD1" of node "Body" `
	for _, tc := range []struct {
		name  string
		setup func(doc *gltf.Document)
		// want is the one problem's text, "" for none, and drawn whether Decals_LOD1 is drawn all the same.
		want  string
		drawn bool
	}{
		{"drawn", func(*gltf.Document) {}, "", true},
		{"no children", func(doc *gltf.Document) { doc.Nodes[3].Children = nil }, "", false},
		{"child without a mesh", func(doc *gltf.Document) { doc.Nodes[4].Mesh = -1 }, "", false},
		{"instanced child", func(doc *gltf.Document) {
			doc.Nodes[4].Instances = &gltf.NodeInstances{Translations: []math3d.Vec3{{}, {X: 2}}}
		}, decals + "is instanced with EXT_mesh_gpu_instancing, so it is not drawn", false},
		{"sheared child", func(doc *gltf.Document) { doc.Nodes[4].MatrixNotTRS = true }, decals + "has a sheared matrix", false},
		{"child with alternates", func(doc *gltf.Document) {
			doc.Nodes = append(doc.Nodes, lodMaterialNode("Decals_Far", 1))
			doc.Nodes[4].LODs = []int{5}
		}, decals + "has MSFT_lod alternates of its own", true},
		{"child with coarser siblings", func(doc *gltf.Document) { addLODChild(doc, "Decals_LOD2", 1, 3) }, `node "Decals_LOD2" below MSFT_lod alternate "Body_LOD1" of node "Body" is a coarser LOD of a node there`, true},
		{"lines", func(doc *gltf.Document) {
			doc.Meshes[2].Primitives = append(doc.Meshes[2].Primitives, gltf.Primitive{Mode: gltf.ModeLines, Material: -1, Positions: []math3d.Vec3{{}, {X: 1}}})
		}, decals + "has line or point primitives", true},
		{"light", func(doc *gltf.Document) {
			doc.Lights, doc.Nodes[4].Light = []gltf.Light{{Type: gltf.LightPoint, Color: [3]float32{1, 1, 1}, Intensity: 1}}, 0
		}, decals + "has a light", true},
		{"camera", func(doc *gltf.Document) {
			doc.Cameras, doc.Nodes[4].Camera = []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.1}}, 0
		}, decals + "has a camera", true},
		{"instanced finest node", func(doc *gltf.Document) {
			doc.Nodes[2].Instances = &gltf.NodeInstances{Translations: []math3d.Vec3{{}, {X: 2}}}
		}, `the nodes below the MSFT_lod alternates of node "Body" are not drawn, because it is instanced`, false},
		{"finest node without a mesh and no children", func(doc *gltf.Document) { doc.Nodes[2].Mesh, doc.Nodes[3].Children = -1, nil }, `MSFT_lod alternate "Body_LOD1" of node "Body" is not drawn, because "Body" has no mesh to replace`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := lodChildDoc(false, false)
			tc.setup(doc)
			built := buildTreeModel(t, doc)
			for from, got := range map[string][]string{"Model.LODProblems": built.Models["tree"].LODProblems, "LODAlternateProblems": scenemodel.LODAlternateProblems(doc)} {
				if tc.want == "" {
					if len(got) != 0 {
						t.Errorf("%s is %q, want none", from, got)
					}
				} else if len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
					t.Errorf("%s is %q, want one starting with %q", from, got, tc.want)
				}
			}
			drawn := slices.ContainsFunc(built.Drawables, func(d *scenemodel.Drawable) bool { return d.Node.Name == "Decals_LOD1" })
			if drawn != tc.drawn {
				t.Errorf("Decals_LOD1 drawn %v, want %v", drawn, tc.drawn)
			}
			if len(built.Lines) != 0 || len(built.Cameras) != 0 {
				t.Errorf("%d line drawables and %d cameras, want none", len(built.Lines), len(built.Cameras))
			}
			if tc.name == "no children" {
				if n := len(built.Drawables[0].Parts[0].LODs); len(built.Drawables) != 1 || n != 2 {
					t.Errorf("%d drawables, the first with %d levels, want Body with 2", len(built.Drawables), n)
				}
			}
		})
	}
}

// TestMSFTLODAlternateBuildProblems checks the reports of what depends on the object and the skeleton rather than the glTF file alone: import settings with levels of their own, an object skin, and a skin whose joint is not built (#5160).
func TestMSFTLODAlternateBuildProblems(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  *gltf.Document
		obj  sceneformat.ObjectDoc
		lods []importsettings.ModelLOD
		want string
	}{
		{name: "import settings", doc: lodChildDoc(false, false), lods: []importsettings.ModelLOD{{MinScreenRatio: 0.3}, {Mesh: "Mid"}}, want: `the nodes below the MSFT_lod alternates of node "Body" are not drawn, because the model's import settings choose its LOD levels`},
		{name: "object skin", doc: func() *gltf.Document {
			doc := lodChildDoc(false, false)
			doc.Skins = nil // Build refuses an object skin on a model that has one of its own.
			return doc
		}(), obj: sceneformat.ObjectDoc{Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}}}, want: `the nodes below the MSFT_lod alternates of node "Body" are not drawn, because the object's skin deforms its finest level only`},
		{name: "joint that is not built", doc: func() *gltf.Document {
			doc := lodChildDoc(true, false)
			doc.Nodes = append(doc.Nodes, lodMaterialNode("Loose", -1))
			doc.Skins = append(doc.Skins, gltf.Skin{Joints: []int{5}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}})
			doc.Nodes[4].Skin = 1
			return doc
		}(), want: `node "Decals_LOD1" below an MSFT_lod alternate is skinned to a joint that is not built, so it is drawn without its skin`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.doc.Meshes[1].Name = "Mid"
			tc.obj.ID, tc.obj.Model = "hero", "models/hero.glb"
			models := &mapModelResolver{models: map[string]*gltf.Document{"models/hero.glb": tc.doc}}
			if tc.lods != nil {
				models.sidecars = map[string]*importsettings.File{"models/hero.glb": {Version: importsettings.CurrentVersion, Model: &importsettings.Model{LODs: tc.lods}}}
			}
			built, err := scenemodel.Build(&sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hip"}, tc.obj}}},
			}, scene3d.NewScene().Root(), models)
			if err != nil {
				t.Fatal(err)
			}
			if got := built.Models["hero"].LODProblems; len(got) != 1 || got[0] != tc.want {
				t.Fatalf("LODProblems is %q, want %q", got, tc.want)
			}
		})
	}
}

// TestMSFTLODAlternateChildIsNotScenery checks that what takes a scene's geometry once leaves out a node drawn only at a coarser level: rays and GPU picking pass through it, and the exporters report it (#5160).
func TestMSFTLODAlternateChildIsNotScenery(t *testing.T) {
	scene := scene3d.NewScene()
	built, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "tree", Model: "models/tree.glb"}}}},
	}, scene.Root(), docMapResolver{"models/tree.glb": lodChildDoc(false, false)})
	if err != nil {
		t.Fatal(err)
	}
	body := drawableByName(t, built, "Body").Node
	for _, colliders := range []bool{false, true} {
		if colliders {
			built.AttachMeshColliders()
		}
		down := math3d.Vec3{Z: -1}
		if hits := scene.Raycast(math3d.Ray{Origin: math3d.Vec3{X: 4, Z: 10}, Dir: down}, ^uint32(0)); len(hits) != 0 {
			t.Errorf("mesh colliders %v: a ray at the decals hits %q, want nothing", colliders, hits[0].Node.Name)
		}
		if hit, ok := scene.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{Z: 10}, Dir: down}, ^uint32(0)); !ok || hit.Node != body {
			t.Errorf("mesh colliders %v: a ray at the body hits %v, want Body", colliders, hit.Node)
		}
	}
	if n := len(scenemodel.GPUPickEntriesFromBuilt(built)); n != 1 {
		t.Errorf("%d GPU pick entries, want Body's", n)
	}
	// The coarser levels are left out here; with them the decals go below Body_LOD1 (#5230).
	var report scenemodel.ExportReport
	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{Report: &report}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if i := scenemodel.FindNode(out, "Decals_LOD1"); i >= 0 && out.Nodes[i].Mesh >= 0 {
		t.Error("the exported Decals_LOD1 has a mesh, which would be drawn at every distance")
	}
	want := scenemodel.ExportSkipped{Kind: "lod", Target: "tree", Detail: `node "Decals_LOD1", drawn only at LOD level 1, omitted`}
	if !slices.Contains(report.Skipped, want) {
		t.Errorf("skipped %+v, want %+v among them", report.Skipped, want)
	}
}

// TestMSFTLODAlternateSoftBodyLevels turns the finest level's drawable of a chain into a soft body, which gives it a mesh of its own, and checks that its draw item keeps switching level with the chain, with that mesh (#5160).
func TestMSFTLODAlternateSoftBodyLevels(t *testing.T) {
	doc := lodChildDoc(false, false)
	doc.Nodes[2].Mesh = -1
	addLODChild(doc, "Hat", 0, 2)
	built, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "tree", Model: "models/tree.glb", SoftBody3D: &sceneformat.SoftBody3DDoc{Mode: sceneformat.SoftBody3DShapeMatching}}}}},
	}, scene3d.NewScene().Root(), docMapResolver{"models/tree.glb": doc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scenemodel.BuildSoftBodies(built, nil); err != nil {
		t.Fatal(err)
	}
	hat := drawableByName(t, built, "Hat")
	id := scenemodel.DrawItemID(slices.Index(built.Drawables, hat), 0)
	for _, it := range built.AppendDrawItems(nil) {
		if it.ID != id {
			continue
		}
		if len(it.LODs) != 2 || it.LODs[0].Hidden || !it.LODs[1].Hidden || it.LODs[0].MeshID != hat.Parts[0].MeshID {
			t.Fatalf("Hat's item has levels %+v, want its mesh %d at level 0 and nothing at level 1", it.LODs, hat.Parts[0].MeshID)
		}
		return
	}
	t.Fatal("Hat has no draw item")
}
