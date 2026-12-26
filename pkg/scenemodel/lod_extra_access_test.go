package scenemodel_test

import (
	"encoding/json"
	"errors"
	"image"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// raiseTargets returns one "smile" target raising each of n vertices by y.
func raiseTargets(n int, y float32) []scenemodel.MorphTarget {
	up := make([]math3d.Vec3, n)
	for i := range up {
		up[i] = math3d.Vec3{Y: y}
	}
	return []scenemodel.MorphTarget{{Name: "smile", Positions: up}}
}

// splitLODMorphModelDoc is splitLODModelDoc with a "smile" target on every primitive, which raises the card by 0.25 at level 0 and the red, green and blue cards of level 1 by 0.25, 0.5 and 0.75.
func splitLODMorphModelDoc() *gltf.Document {
	doc := splitLODModelDoc()
	for mi := range doc.Meshes {
		m := &doc.Meshes[mi]
		for pi := range m.Primitives {
			prim := &m.Primitives[pi]
			prim.Targets = []gltf.MorphTarget{{Positions: raiseTargets(len(prim.Positions), 0.25*float32(pi+1))[0].Positions}}
		}
		m.Weights = []float32{0}
		m.Extras = json.RawMessage(`{"targetNames":["smile"]}`)
	}
	return doc
}

func sameTargets(got, want []scenemodel.MorphTarget) bool {
	return slices.EqualFunc(got, want, func(a, b scenemodel.MorphTarget) bool {
		return a.Name == b.Name && slices.Equal(a.Positions, b.Positions)
	})
}

// TestLODExtraMorphTargetsRoundTrip loads a level with more primitives than its base and targets on each, checks that the targets of both extra parts are readable, sets new ones, one of them after an edit that changed the vertex count, and checks that ExportGLB with ExportOptions.LODs writes them and that loading the file returns them (#5164).
func TestLODExtraMorphTargetsRoundTrip(t *testing.T) {
	built := buildTreeModel(t, splitLODMorphModelDoc())
	d := built.Drawables[0]
	if len(d.Parts) != 1 || len(d.Parts[0].LODs) != 2 || len(d.Parts[0].LODs[1].Extra) != 2 {
		t.Fatalf("built parts %+v, want one with two levels and two extra parts", d.Parts)
	}
	extra := d.Parts[0].LODs[1].Extra
	for x, y := range []float32{0.5, 0.75} {
		if got, want := d.LODExtraMorphTargets(0, 1, x), raiseTargets(4, y); !sameTargets(got, want) {
			t.Fatalf("extra part %d loaded with targets %+v, want %+v", x, got, want)
		}
	}

	green, blue := raiseTargets(4, 1), raiseTargets(3, 2)
	extra[1].Mesh.Positions, extra[1].Mesh.Normals, extra[1].Mesh.Indices = extra[1].Mesh.Positions[:3], extra[1].Mesh.Normals[:3], []uint32{0, 1, 2}
	built.GeometryChanged(d)
	if got := d.LODExtraMorphTargets(0, 1, 1); got != nil {
		t.Fatalf("extra part 1 has targets %+v after its vertex count changed, want none", got)
	}
	for x, targets := range [][]scenemodel.MorphTarget{green, blue} {
		if err := d.SetLODExtraMorphTargets(0, 1, x, targets); err != nil {
			t.Fatal(err)
		}
	}

	var report scenemodel.ExportReport
	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, Report: &report}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 0 {
		t.Fatalf("Skipped = %+v, want none", report.Skipped)
	}
	again := buildTreeModel(t, out).Drawables[0]
	if got, want := again.LODMorphTargets(0, 1), raiseTargets(4, 0.25); !sameTargets(got, want) {
		t.Errorf("re-imported level 1 targets %+v, want %+v as loaded", got, want)
	}
	for x, want := range [][]scenemodel.MorphTarget{green, blue} {
		if got := again.LODExtraMorphTargets(0, 1, x); !sameTargets(got, want) {
			t.Errorf("re-imported extra part %d targets %+v, want %+v", x, got, want)
		}
	}
}

// TestSetLODExtraMorphTargetsDraws gives the green extra part a target that shrinks it to a point and checks that Renderer draws the part at weight 0 and not at weight 1 (#5164).
func TestSetLODExtraMorphTargetsDraws(t *testing.T) {
	built := buildTreeModel(t, splitLODMorphModelDoc())
	d := built.Drawables[0]
	shrink := raiseTargets(4, 0)
	for i, p := range d.Parts[0].LODs[1].Extra[0].Mesh.Positions {
		shrink[0].Positions[i] = p.Scale(-1)
	}
	if err := d.SetLODExtraMorphTargets(0, 1, 0, shrink); err != nil {
		t.Fatal(err)
	}
	// Well past the switch distance, so the raised cards' larger box still selects level 1.
	z := 1.5 * lodCameraForLevel(t, built.AppendDrawItems(nil), 1)
	sr, r := newLODColorRenderer(t, built)
	for _, weight := range []float32{0, 1} {
		if err := d.SetMorphWeights([]float32{weight}); err != nil {
			t.Fatal(err)
		}
		_, green, blue, _ := lodFrameColorCounts(t, sr, r, z)
		if blue == 0 || (green > 0) != (weight == 0) {
			t.Errorf("weight %v: %d green and %d blue pixels, want blue and green only at weight 0", weight, green, blue)
		}
	}
}

// TestSetLODExtraMorphTargetsValidates checks that SetLODExtraMorphTargets refuses what SetLODMorphTargets refuses and an extra index out of range, changing neither the extra parts nor the level's own targets, that it copies the deltas and that nil removes them (#5164).
func TestSetLODExtraMorphTargetsValidates(t *testing.T) {
	d := buildTreeModel(t, splitLODMorphModelDoc()).Drawables[0]
	nan, unnamed := raiseTargets(4, 1), raiseTargets(4, 1)
	nan[0].Positions[0].X = float32(math.NaN())
	unnamed[0].Name = ""
	for _, tc := range []struct {
		name             string
		pi, level, extra int
		targets          []scenemodel.MorphTarget
		invalidInput     bool
	}{
		{name: "part out of range", pi: 1, level: 1, targets: raiseTargets(4, 1)},
		{name: "level 0", level: 0, targets: raiseTargets(4, 1)},
		{name: "level out of range", level: 2, targets: raiseTargets(4, 1)},
		{name: "extra out of range", level: 1, extra: 2, targets: raiseTargets(4, 1)},
		{name: "negative extra", level: 1, extra: -1, targets: raiseTargets(4, 1)},
		{name: "remove a negative extra", level: 1, extra: -1},
		{name: "delta count", level: 1, targets: raiseTargets(5, 1), invalidInput: true},
		{name: "non-finite", level: 1, targets: nan, invalidInput: true},
		{name: "name", level: 1, targets: unnamed, invalidInput: true},
		{name: "count", level: 1, targets: append(raiseTargets(4, 1), scenemodel.MorphTarget{Name: "frown", Positions: make([]math3d.Vec3, 4)}), invalidInput: true},
	} {
		err := d.SetLODExtraMorphTargets(tc.pi, tc.level, tc.extra, tc.targets)
		if err == nil {
			t.Fatalf("%s: SetLODExtraMorphTargets succeeded, want an error", tc.name)
		}
		if tc.invalidInput && !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("%s: error %v, want render3d.ErrInvalidMesh", tc.name, err)
		}
		if !sameTargets(d.LODMorphTargets(0, 1), raiseTargets(4, 0.25)) || !sameTargets(d.LODExtraMorphTargets(0, 1, 0), raiseTargets(4, 0.5)) || !sameTargets(d.LODExtraMorphTargets(0, 1, 1), raiseTargets(4, 0.75)) {
			t.Fatalf("%s: targets changed after the error", tc.name)
		}
	}
	for _, at := range [][3]int{{1, 1, 0}, {0, 0, 0}, {0, 2, 0}, {0, 1, 2}, {0, 1, -1}} {
		if got := d.LODExtraMorphTargets(at[0], at[1], at[2]); got != nil {
			t.Errorf("LODExtraMorphTargets(%v) = %+v, want nil", at, got)
		}
	}

	bare := buildTreeModel(t, splitLODModelDoc()).Drawables[0]
	if err := bare.SetLODExtraMorphTargets(0, 1, 0, raiseTargets(4, 1)); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("drawable without targets: error %v, want render3d.ErrInvalidMesh", err)
	}

	set := raiseTargets(4, 1)
	if err := d.SetLODExtraMorphTargets(0, 1, 0, set); err != nil {
		t.Fatal(err)
	}
	set[0].Positions[0].Y = 9
	if got := d.LODExtraMorphTargets(0, 1, 0); !sameTargets(got, raiseTargets(4, 1)) {
		t.Fatalf("LODExtraMorphTargets = %+v, want the target as set, not sharing its deltas", got)
	}
	if err := d.SetLODExtraMorphTargets(0, 1, 0, nil); err != nil {
		t.Fatal(err)
	}
	if got := d.LODExtraMorphTargets(0, 1, 0); got != nil {
		t.Fatalf("extra part 0 keeps targets %+v after removing them", got)
	}
}

// TestPartLODSourceMaterialName checks that PartLOD.SourceMaterialName returns the glTF name of a level's own material and of each extra part's, and "" for an unnamed one and for a level that draws with its part's material (#5164).
func TestPartLODSourceMaterialName(t *testing.T) {
	shared := buildTreeModel(t, splitLODModelDoc()).Drawables[0].Parts[0]
	for k := range shared.LODs {
		if got := shared.LODs[k].SourceMaterialName(); got != "" {
			t.Errorf("level %d in its part's material: SourceMaterialName = %q, want empty", k, got)
		}
	}

	doc := splitLODModelDoc()
	white := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	doc.Materials = append(doc.Materials, unlitGLTFMaterial("Far", white), unlitGLTFMaterial("", white))
	doc.Meshes[1].Primitives[0].Material = 3
	doc.Meshes[1].Primitives[2].Material = 4
	p := buildTreeModel(t, doc).Drawables[0].Parts[0]
	if got := p.SourceMaterialName(); got != "Red" {
		t.Errorf("part: SourceMaterialName = %q, want Red", got)
	}
	lv := &p.LODs[1]
	if got := lv.SourceMaterialName(); got != "Far" {
		t.Errorf("level 1: SourceMaterialName = %q, want Far", got)
	}
	for x, want := range []string{"Green", ""} {
		if got := lv.Extra[x].SourceMaterialName(); got != want {
			t.Errorf("extra part %d: SourceMaterialName = %q, want %q", x, got, want)
		}
	}
	lv.Material = nil
	if got := lv.SourceMaterialName(); got != "" {
		t.Errorf("level 1 without its own material: SourceMaterialName = %q, want empty", got)
	}
}

// countMismatchDoc is heroDoc, without its skins unless skinned is set, with counts[k] morph targets on level k. A coarser level's first target makes it out of a point at its default weight 1.
func countMismatchDoc(skinned bool, counts [3]int) *gltf.Document {
	doc := heroDoc(false, math3d.Vec3{}, 2)
	for mi := range doc.Meshes {
		m := &doc.Meshes[mi]
		prim := &m.Primitives[0]
		n := len(prim.Positions)
		for range counts[mi] {
			prim.Targets = append(prim.Targets, gltf.MorphTarget{Positions: raiseTargets(n, 0.25)[0].Positions})
		}
		m.Weights = make([]float32, counts[mi])
		if mi > 0 && counts[mi] > 0 {
			prim.Targets[0].Positions, prim.Positions = prim.Positions, make([]math3d.Vec3, n)
			m.Weights[0] = 1
		}
	}
	if !skinned {
		for ni := range doc.Nodes {
			doc.Nodes[ni].Skin = -1
		}
	}
	return doc
}

// TestLODMorphTargetCountMismatchDraws gives the coarser levels of a character, each with a material of its own, another number of morph targets than level 0, more and fewer, and checks that a Renderer takes the model and draws each level in its default shape, at the same place whatever the drawable's weights are. The skinned level and the rigid card are apart, since NewRenderer refuses only the card without the check and would hide what the skinned level draws (#5164).
func TestLODMorphTargetCountMismatchDraws(t *testing.T) {
	for _, tc := range []struct {
		name    string
		skinned bool
		counts  [3]int
	}{
		{name: "rigid model, 1 and 2 targets", counts: [3]int{1, 2, 2}},
		{name: "rigid model, 2 and 1 targets", counts: [3]int{2, 1, 1}},
		{name: "rigid model, no targets and 1", counts: [3]int{0, 1, 1}},
		{name: "skinned level, 1 and 2 targets", skinned: true, counts: [3]int{1, 2, 0}},
		{name: "skinned level, 2 and 1 targets", skinned: true, counts: [3]int{2, 1, 0}},
		{name: "skinned level, no targets and 1", skinned: true, counts: [3]int{0, 1, 0}},
		{name: "card of a skinned model, 1 and 2 targets", skinned: true, counts: [3]int{1, 0, 2}},
		{name: "card of a skinned model, 2 and 1 targets", skinned: true, counts: [3]int{2, 0, 1}},
		{name: "card of a skinned model, no targets and 1", skinned: true, counts: [3]int{0, 0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildTreeModel(t, countMismatchDoc(tc.skinned, tc.counts))
			d := built.Drawables[0]
			if len(built.Drawables) != 1 || (d.Skin != nil) != tc.skinned || len(d.MorphWeights()) != tc.counts[0] || len(d.Parts[0].LODs) != 3 || (d.Parts[0].LODs[1].Skin != nil) != tc.skinned {
				t.Fatalf("%d drawables, the first skinned %v with %d weights and %d levels, want one skinned %v with %d weights and 3 levels", len(built.Drawables), d.Skin != nil, len(d.MorphWeights()), len(d.Parts[0].LODs), tc.skinned, tc.counts[0])
			}
			sr, r := newLODColorRenderer(t, built)
			var rest [3]image.Rectangle
			for _, weight := range []float32{0, 1} {
				if tc.counts[0] > 0 {
					if err := d.SetMorphWeights([]float32{weight}); err != nil {
						t.Fatal(err)
					}
				}
				for level, z := range []float32{heroNearZ, heroMidZ, heroFarZ} {
					red, green, blue, _ := lodFrameColorCounts(t, sr, r, z)
					if [3]int{red, green, blue}[level] == 0 {
						t.Errorf("weight %v: level %d is not drawn", weight, level)
						continue
					}
					if level == 0 {
						continue
					}
					if box := drawnBox(sr); weight == 0 {
						rest[level] = box
					} else if box != rest[level] {
						t.Errorf("level %d covers %v at weight %v, want %v as at weight 0", level, box, weight, rest[level])
					}
				}
			}
		})
	}
}

// drawnBox returns the box of the pixels of sr's last frame that differ from the background in the top left corner.
func drawnBox(sr *gpu.SoftwareRenderer) image.Rectangle {
	img := sr.Image()
	var box image.Rectangle
	for y := range lodColorHeight {
		for x := range lodColorWidth {
			if img.RGBAAt(x, y) != img.RGBAAt(0, 0) {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box
}

// TestWireframeLODMorphTargetCountMismatch checks that a coarser level in its part's material with another number of morph targets than level 0 has the same outline as a Material.Wireframe drawing as it has drawn solid, whatever the drawable's weights are (#5164).
func TestWireframeLODMorphTargetCountMismatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		skinned bool
		counts  [3]int
	}{
		{name: "rigid, 1 and 2 targets", counts: [3]int{1, 2, 2}},
		{name: "rigid, 2 and 1 targets", counts: [3]int{2, 1, 1}},
		{name: "skinned, 1 and 2 targets", skinned: true, counts: [3]int{1, 2, 0}},
		{name: "skinned, 2 and 1 targets", skinned: true, counts: [3]int{2, 1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// frames returns the drawn box of level 1 at the weights 0 and 1.
			frames := func(wireframe bool) (boxes [2]image.Rectangle) {
				doc := countMismatchDoc(tc.skinned, tc.counts)
				for mi := range doc.Meshes {
					doc.Meshes[mi].Primitives[0].Material = 0
				}
				built := buildTreeModel(t, doc)
				d := built.Drawables[0]
				p := &d.Parts[0]
				if len(p.LODs) != 3 || p.LODs[1].Material != nil {
					t.Fatalf("levels = %+v, want 3 with level 1 in the part's material", p.LODs)
				}
				p.Material.Wireframe = wireframe
				sr, r := newLODColorRenderer(t, built)
				for i := range boxes {
					if err := d.SetMorphWeights([]float32{float32(i)}); err != nil {
						t.Fatal(err)
					}
					lodFrameColorCounts(t, sr, r, heroMidZ)
					boxes[i] = drawnBox(sr)
					if draws := r.Plan().Opaque; len(draws) != 1 || draws[0].LODIndex != 1 {
						t.Fatalf("drew %+v, want level 1 alone", draws)
					}
				}
				return boxes
			}
			solid, wire := frames(false), frames(true)
			for i := range solid {
				// An edge is drawn centered on the outline, so it can reach 2 pixels past it.
				if solid[i].Dx() < 6 || solid[i].Dy() < 6 || !wire[i].In(solid[i].Inset(-2)) || !solid[i].Inset(2).In(wire[i]) {
					t.Errorf("weight %d: the wireframe covers %v, want the solid level's %v", i, wire[i], solid[i])
				}
			}
		})
	}
}
