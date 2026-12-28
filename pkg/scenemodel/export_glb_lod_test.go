package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// msftLODHeroDoc returns heroDoc's model with every level skinned, a second primitive in a material of its own at level 1, a "smile" target raising each primitive by another height, and thresholds other than the default ones.
func msftLODHeroDoc() *gltf.Document {
	doc := heroDoc(true, math3d.Vec3{}, 2)
	card := &doc.Meshes[2].Primitives[0]
	card.Joints0, card.Weights0 = make([][4]uint16, 4), slices.Repeat([]math3d.Vec4{{X: 1}}, 4)
	doc.Nodes[4].Skin = 0
	hat := *card
	hat.Positions = slices.Clone(card.Positions)
	for i := range hat.Positions {
		hat.Positions[i].Y += 4
	}
	doc.Meshes[1].Primitives = append(doc.Meshes[1].Primitives, hat)
	y := float32(0)
	for i := range doc.Meshes {
		for j := range doc.Meshes[i].Primitives {
			y += 0.25
			prim := &doc.Meshes[i].Primitives[j]
			prim.Targets = []gltf.MorphTarget{{Positions: raiseTargets(len(prim.Positions), y)[0].Positions}}
		}
		doc.Meshes[i].Weights, doc.Meshes[i].Extras = []float32{0.5}, json.RawMessage(`{"targetNames":["smile"]}`)
	}
	doc.Nodes[2].LODScreenCoverage = []float32{0.45, 0.2, 0.05}
	return doc
}

// msftLODChildDoc returns lodChildDoc's model with its own thresholds and with Body and its decals away from their parents, changed by setup.
func msftLODChildDoc(skinned, morph bool, setup func(doc *gltf.Document)) *gltf.Document {
	doc := lodChildDoc(skinned, morph)
	doc.Nodes[2].LODScreenCoverage = []float32{0.4, 0.05}
	doc.Nodes[2].Translation = math3d.Vec3{X: 1, Y: 2}
	doc.Nodes[4].Translation = math3d.Vec3{Z: 3}
	if setup != nil {
		setup(doc)
	}
	return doc
}

// addLODChildAtLevel2 gives Body in lodChildDoc's model a second alternate, Body_LOD2, with a child of its own, Decals_LOD2.
func addLODChildAtLevel2(doc *gltf.Document) {
	doc.Nodes = append(doc.Nodes, lodMaterialNode("Body_LOD2", 2))
	doc.Nodes[2].LODs, doc.Nodes[2].LODScreenCoverage = []int{3, 5}, []float32{0.4, 0.2, 0.05}
	addLODChild(doc, "Decals_LOD2", 0, 5)
}

// checkSameLODModel checks that got draws what want does: the same drawables in the same places, with the same skins, morph targets and materials at the same levels and thresholds.
func checkSameLODModel(t *testing.T, want, got *scenemodel.Built) {
	t.Helper()
	if len(got.Drawables) != len(want.Drawables) {
		t.Fatalf("%d drawables, want %d", len(got.Drawables), len(want.Drawables))
	}
	joints := func(d *scenemodel.Drawable) (names []string) {
		if d.Skin != nil {
			for _, j := range d.Skin.Joints {
				names = append(names, j.Name)
			}
		}
		return names
	}
	sameMesh := func(a, b *render3d.Mesh) bool {
		return slices.Equal(a.Positions, b.Positions) && slices.Equal(a.Indices, b.Indices)
	}
	sameSkin := func(a, b *scenemodel.PartSkin) bool {
		return (a == nil) == (b == nil) && (a == nil || slices.Equal(a.Joints, b.Joints) && slices.Equal(a.Weights, b.Weights))
	}
	for i, w := range want.Drawables {
		g := got.Drawables[i]
		if g.Node.Name != w.Node.Name || g.LODLevel() != w.LODLevel() || !slices.Equal(joints(g), joints(w)) || len(g.Parts) != len(w.Parts) {
			t.Fatalf("drawable %d is %q at level %d with joints %q and %d parts, want %q at %d with %q and %d", i, g.Node.Name, g.LODLevel(), joints(g), len(g.Parts), w.Node.Name, w.LODLevel(), joints(w), len(w.Parts))
		}
		if !g.Node.WorldMatrix().ApproxEqual(w.Node.WorldMatrix(), 1e-5) {
			t.Errorf("%s is at %v, want %v", w.Node.Name, g.Node.WorldMatrix(), w.Node.WorldMatrix())
		}
		if !slices.Equal(g.MorphTargetNames(), w.MorphTargetNames()) || !slices.Equal(g.MorphWeights(), w.MorphWeights()) {
			t.Errorf("%s has targets %q at %v, want %q at %v", w.Node.Name, g.MorphTargetNames(), g.MorphWeights(), w.MorphTargetNames(), w.MorphWeights())
		}
		for pi := range w.Parts {
			wp, gp := &w.Parts[pi], &g.Parts[pi]
			if !sameMesh(&gp.Mesh, &wp.Mesh) || !sameSkin(gp.Skin, wp.Skin) || gp.Material.BaseColor != wp.Material.BaseColor || !sameTargets(g.MorphTargets(pi), w.MorphTargets(pi)) {
				t.Errorf("%s part %d differs", w.Node.Name, pi)
			}
			if len(gp.LODs) != len(wp.LODs) {
				t.Fatalf("%s part %d has %d levels, want %d", w.Node.Name, pi, len(gp.LODs), len(wp.LODs))
			}
			for k := range wp.LODs {
				wl, gl := &wp.LODs[k], &gp.LODs[k]
				if gl.MinScreenRatio != wl.MinScreenRatio {
					t.Errorf("%s level %d has threshold %v, want %v", w.Node.Name, k, gl.MinScreenRatio, wl.MinScreenRatio)
				}
				wm, _ := wp.LODMaterial(k)
				gm, _ := gp.LODMaterial(k)
				if !sameMesh(&gl.Mesh, &wl.Mesh) || !sameSkin(gl.Skin, wl.Skin) || !slices.Equal(gl.SkinJoints, wl.SkinJoints) || gm.BaseColor != wm.BaseColor || gl.SourceMaterialName() != wl.SourceMaterialName() || k > 0 && !sameTargets(g.LODMorphTargets(pi, k), w.LODMorphTargets(pi, k)) {
					t.Errorf("%s part %d level %d differs", w.Node.Name, pi, k)
				}
				if len(gl.Extra) != len(wl.Extra) {
					t.Fatalf("%s part %d level %d has %d extra parts, want %d", w.Node.Name, pi, k, len(gl.Extra), len(wl.Extra))
				}
				for x := range wl.Extra {
					we, ge := &wl.Extra[x], &gl.Extra[x]
					if !sameMesh(&ge.Mesh, &we.Mesh) || !sameSkin(ge.Skin, we.Skin) || ge.Material.BaseColor != we.Material.BaseColor || !sameTargets(g.LODExtraMorphTargets(pi, k, x), w.LODExtraMorphTargets(pi, k, x)) {
						t.Errorf("%s part %d level %d extra part %d differs", w.Node.Name, pi, k, x)
					}
				}
			}
		}
	}
	// The items carry the thresholds of drawables limited to one level, which have no Part.LODs.
	wantItems, gotItems := want.AppendDrawItems(nil), got.AppendDrawItems(nil)
	if len(gotItems) != len(wantItems) {
		t.Fatalf("%d draw items, want %d", len(gotItems), len(wantItems))
	}
	for i := range wantItems {
		if !slices.EqualFunc(gotItems[i].LODs, wantItems[i].LODs, func(a, b render3d.LODLevel) bool {
			return a.MinScreenRatio == b.MinScreenRatio && a.Hidden == b.Hidden
		}) {
			t.Errorf("draw item %d has levels %+v, want %+v", i, gotItems[i].LODs, wantItems[i].LODs)
		}
	}
}

// TestExportGLBMSFTLODRoundTrip exports models with ExportOptions.LODFormat LODFormatMSFT and checks that the file loads back with the same levels, thresholds, skins, morph targets and materials, rigid levels, drawables below alternates and extra parts included, and that a viewer without MSFT_lod draws the finest level only (#5166).
func TestExportGLBMSFTLODRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		doc     *gltf.Document
		flatten bool
	}{
		{name: "skinned with morph targets and an extra part", doc: msftLODHeroDoc()},
		{name: "skinned, flattened", doc: msftLODHeroDoc(), flatten: true},
		{name: "rigid level of a skinned node", doc: heroDoc(true, math3d.Vec3{X: 5, Y: 1}, 2)},
		{name: "rigid level of a skinned node, flattened", doc: heroDoc(true, math3d.Vec3{X: 5, Y: 1}, 2), flatten: true},
		{name: "extra parts with morph targets", doc: splitLODMorphModelDoc()},
		{name: "rigid child", doc: msftLODChildDoc(false, false, nil)},
		{name: "rigid child with morph targets", doc: msftLODChildDoc(false, true, nil)},
		{name: "skinned child", doc: msftLODChildDoc(true, false, nil)},
		{name: "skinned child with morph targets", doc: msftLODChildDoc(true, true, nil)},
		{name: "child of the finest node", doc: msftLODChildDoc(false, false, func(doc *gltf.Document) { addLODChild(doc, "Hat", 0, 2) })},
		{name: "skinned child of the finest node", doc: msftLODChildDoc(true, false, func(doc *gltf.Document) {
			hat := addLODChild(doc, "Hat", 0, 2)
			doc.Nodes[hat].Skin = 0
		})},
		{name: "grandchild of the alternate", doc: msftLODChildDoc(false, false, func(doc *gltf.Document) { addLODChild(doc, "Badge", 2, 4) })},
		{name: "finest node without a mesh", doc: msftLODChildDoc(false, false, func(doc *gltf.Document) { doc.Nodes[2].Mesh = -1; addLODChild(doc, "Hat", 0, 2) })},
		{name: "alternate without a mesh", doc: msftLODChildDoc(false, false, func(doc *gltf.Document) { doc.Nodes[3].Mesh = -1 })},
		{name: "children at two levels", doc: msftLODChildDoc(false, false, addLODChildAtLevel2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildTreeModel(t, tc.doc)
			var report scenemodel.ExportReport
			data := exportBytes(t, built, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT, Flatten: tc.flatten, Report: &report})
			validateGLBSpec(t, data)
			if len(report.Skipped) != 0 {
				t.Fatalf("Skipped = %+v, want none", report.Skipped)
			}
			out, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(out.ExtensionsUsed, gltf.ExtMSFTLOD) || slices.Contains(out.ExtensionsRequired, gltf.ExtMSFTLOD) {
				t.Errorf("extensionsUsed %q and extensionsRequired %q, want MSFT_lod in the first only", out.ExtensionsUsed, out.ExtensionsRequired)
			}
			checkSameLODModel(t, built, buildTreeModel(t, out))

			var finest []string
			for _, d := range built.Drawables {
				if d.LODLevel() == 0 {
					finest = append(finest, d.Node.Name)
				}
			}
			for i := range out.Nodes {
				out.Nodes[i].LODs = nil
			}
			var plain []string
			for _, d := range buildTreeModel(t, out).Drawables {
				plain = append(plain, d.Node.Name)
				for pi := range d.Parts {
					if len(d.Parts[pi].LODs) != 0 {
						t.Errorf("%s has levels without MSFT_lod", d.Node.Name)
					}
				}
			}
			if !slices.Equal(plain, finest) {
				t.Errorf("a viewer without MSFT_lod draws %q, want %q", plain, finest)
			}
		})
	}
}

// TestExportGLBLODGoldens pins the bytes of both forms of coarser LOD levels in files the Khronos glTF-Validator accepts (checkAnimGolden): MSFT_lod alternates with morph targets, their thresholds and children at two levels, and the _LOD<n> siblings of a skinned character with morph targets and an extra part, which ExportGLB wrote before it could write alternates and must keep writing by default (#5166).
func TestExportGLBLODGoldens(t *testing.T) {
	alternates := buildTreeModel(t, msftLODChildDoc(false, true, func(doc *gltf.Document) {
		addLODChildAtLevel2(doc)
		// The alternates stand where Body does: one with a transform of its own keeps it (#5230).
		for _, ni := range doc.Nodes[2].LODs {
			doc.Nodes[ni].Translation = doc.Nodes[2].Translation
		}
	}))
	checkAnimGolden(t, "lod_msft.glb", exportBytes(t, alternates, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT}))
	checkAnimGolden(t, "lod_siblings.glb", exportBytes(t, buildTreeModel(t, msftLODHeroDoc()), scenemodel.ExportOptions{LODs: true}))
}

// TestExportGLBMSFTLODExtras checks that the thresholds a caller set are written beside the extras of NodeExtras, replacing the ones the node was loaded with, and that without LODs the format changes nothing (#5166).
func TestExportGLBMSFTLODExtras(t *testing.T) {
	built := buildTreeModel(t, splitLODMorphModelDoc())
	d := built.Drawables[0]
	d.Parts[0].LODs[0].MinScreenRatio, d.Parts[0].LODs[1].MinScreenRatio = 0.375, 0.125
	d.Node.SetAttachment(scenemodel.ExtrasAttachmentKey, json.RawMessage(`{"role":"card","MSFT_screencoverage":[1,0.5]}`))
	for _, tc := range []struct {
		nodeExtras bool
		want       string
	}{
		{false, `{"MSFT_screencoverage":[0.375,0.125]}`},
		{true, `{"MSFT_screencoverage":[0.375,0.125],"role":"card"}`},
	} {
		out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT, NodeExtras: tc.nodeExtras}), nil)
		if err != nil {
			t.Fatal(err)
		}
		card, far := scenemodel.FindNode(out, "Card"), scenemodel.FindNode(out, "Card_LOD1")
		if card < 0 || far < 0 || !slices.Equal(out.Nodes[card].LODs, []int{far}) {
			t.Fatalf("Card is node %d and Card_LOD1 node %d, want the second as the first's alternate", card, far)
		}
		if got := string(out.Nodes[card].Extras); got != tc.want {
			t.Errorf("NodeExtras %v: Card has extras %s, want %s", tc.nodeExtras, got, tc.want)
		}
		if len(out.Nodes[far].Extras) != 0 {
			t.Errorf("NodeExtras %v: Card_LOD1 has extras %s, want none", tc.nodeExtras, out.Nodes[far].Extras)
		}
	}

	if !bytes.Equal(exportBytes(t, built, scenemodel.ExportOptions{LODFormat: scenemodel.LODFormatMSFT}), exportBytes(t, built, scenemodel.ExportOptions{})) {
		t.Error("LODFormat changes the export without LODs")
	}

	d.Node.SetAttachment(scenemodel.ExtrasAttachmentKey, json.RawMessage(`[1]`))
	if err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT, NodeExtras: true}); err == nil || !strings.Contains(err.Error(), "must be a JSON object") {
		t.Errorf("extras that are an array give the error %v, want one asking for an object", err)
	}
}

// TestExportGLBMSFTLODLimits checks what MSFT_lod cannot hold: a distance threshold is reported, a level that draws nothing becomes an alternate without a mesh, drawables below alternates are reported with Flatten, and invalid values are errors (#5166).
func TestExportGLBMSFTLODLimits(t *testing.T) {
	export := func(built *scenemodel.Built, flatten bool) (*gltf.Document, []scenemodel.ExportSkipped) {
		t.Helper()
		var report scenemodel.ExportReport
		out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT, Flatten: flatten, Report: &report}), nil)
		if err != nil {
			t.Fatal(err)
		}
		return out, report.Skipped
	}

	built := buildTreeModel(t, splitLODMorphModelDoc())
	lods := built.Drawables[0].Parts[0].LODs
	lods[0].MaxDistance = 20
	if _, skipped := export(built, false); !slices.Equal(skipped, []scenemodel.ExportSkipped{{Kind: "lod", Target: "tree", Detail: "LOD 0: MaxDistance 20 omitted, since MSFT_lod has screen ratios only"}}) {
		t.Errorf("Skipped = %+v, want level 0's distance", skipped)
	}

	lods[0].MaxDistance, lods[1].Mesh, lods[1].Extra = 0, render3d.Mesh{}, nil
	out, skipped := export(built, false)
	if far := scenemodel.FindNode(out, "Card_LOD1"); len(skipped) != 0 || far < 0 || out.Nodes[far].Mesh >= 0 {
		t.Errorf("Card_LOD1 is node %d and Skipped %+v, want a node without a mesh", far, skipped)
	}

	out, skipped = export(buildTreeModel(t, msftLODChildDoc(false, false, nil)), true)
	if want := (scenemodel.ExportSkipped{Kind: "lod", Target: "tree", Detail: `node "Decals_LOD1", drawn only at LOD level 1, omitted`}); !slices.Contains(skipped, want) {
		t.Errorf("Skipped = %+v with Flatten, want %+v among them", skipped, want)
	}
	if body := scenemodel.FindNode(out, "Body"); body < 0 || len(out.Nodes[body].LODs) != 1 {
		t.Error("the flattened Body has no alternate")
	}

	for _, tc := range []struct {
		ratio  float32
		format scenemodel.LODFormat
		want   string
	}{
		{1.5, scenemodel.LODFormatMSFT, `object "tree" LOD 0: MinScreenRatio 1.5 must be in [0, 1]`},
		{float32(math.NaN()), scenemodel.LODFormatMSFT, `object "tree" LOD 0: MinScreenRatio NaN must be in [0, 1]`},
		{0.5, scenemodel.LODFormatMSFT + 1, "unknown ExportOptions.LODFormat 2"},
	} {
		lods[0].MinScreenRatio = tc.ratio
		if err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{LODs: true, LODFormat: tc.format}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ratio %v, format %d: error %v, want %q", tc.ratio, tc.format, err, tc.want)
		}
	}
}

// TestExportGLBMSFTLODVisibilityPointers checks which nodes a visibility track is written on when the coarser levels are in no scene: a node's own alternates, which replace it, get a copy, and those of a node below it need none (#5166).
func TestExportGLBMSFTLODVisibilityPointers(t *testing.T) {
	built := buildTreeModel(t, msftLODChildDoc(false, false, nil))
	for _, tc := range []struct {
		node *scene3d.Node
		want []string
	}{
		{built.Objects["tree"], []string{"tree"}},
		{drawableByName(t, built, "Body").Node, []string{"Body", "Body_LOD1"}},
		{drawableByName(t, built, "Decals_LOD1").Node, []string{"Decals_LOD1"}},
	} {
		anim := scenemodel.GLBAnimation{Name: "blink", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{{
			Target:        &scenemodel.GLBPointerTarget{Node: tc.node, Path: "extensions/KHR_node_visibility/visible"},
			Values:        []float32{1, 0},
			Interpolation: gltf.InterpolationStep,
		}}}
		out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT, Animations: []scenemodel.GLBAnimation{anim}}), nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range out.Animations[0].Pointers {
			got = append(got, out.Nodes[pointerNodeIndex(t, p.Pointer)].Name)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("the track of %s is written on %q, want %q", tc.node.Name, got, tc.want)
		}
	}
}
