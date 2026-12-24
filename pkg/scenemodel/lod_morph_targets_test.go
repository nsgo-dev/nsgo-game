package scenemodel_test

import (
	"bytes"
	"errors"
	"math"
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

// smileTargets returns one "smile" target raising each of n vertices by 0.5, as suffixedLODMorphDoc gives its levels.
func smileTargets(n int) []scenemodel.MorphTarget {
	up := make([]math3d.Vec3, n)
	for i := range up {
		up[i] = math3d.Vec3{Y: 0.5}
	}
	return []scenemodel.MorphTarget{{Name: "smile", Positions: up}}
}

// lodMorphFrame renders built from z on a software renderer and returns the LOD level drawn, the same for every part, and the mean y of the drawn pixels, which a raised shape lowers.
type lodMorphFrame func(z float32) (int, float64)

func newLODMorphFrame(t *testing.T, built *scenemodel.Built) lodMorphFrame {
	t.Helper()
	const width, height = 96, 72
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "lod-morph"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return func(z float32) (int, float64) {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: z}, math3d.DegToRad(45), float32(width)/height, 0.1, 200)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		if _, err := r.Prepare(cam, levelLights); err != nil {
			t.Fatal(err)
		}
		plan := r.Plan()
		parts := 0
		for _, d := range built.Drawables {
			parts += len(d.Parts)
		}
		if len(plan.Opaque) != parts {
			t.Fatalf("plan.Opaque = %+v, want one draw for each of %d parts", plan.Opaque, parts)
		}
		for _, op := range plan.Opaque {
			if op.LODIndex != plan.Opaque[0].LODIndex {
				t.Fatalf("plan.Opaque = %+v, want every part on one LOD level", plan.Opaque)
			}
		}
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
			t.Fatal(err)
		}
		img := sr.Image()
		bg := slices.Clone(img.Pix[:3])
		var sum, n float64
		for y := range height {
			for x := range width {
				o := img.PixOffset(x, y)
				if !bytes.Equal(img.Pix[o:o+3], bg) {
					sum += float64(y)
					n++
				}
			}
		}
		if n == 0 {
			t.Fatalf("nothing drawn from z=%v", z)
		}
		return plan.Opaque[0].LODIndex, sum / n
	}
}

// TestSetLODMorphTargetsDrawsCoarserLevelMorphed gives LOD 1 of a model morph targets after Build, once where LOD 0 came with targets from the model and LOD 1 without (loaded), and once where no level had any and the part gets its own through SetMorphTargets (set), and checks that with the weight at 1 both levels draw raised at their distances, while LOD 1 left without targets draws as built (#4080).
func TestSetLODMorphTargetsDrawsCoarserLevelMorphed(t *testing.T) {
	const near, far = 4, 12
	for _, tc := range []struct {
		name string
		bare []int
	}{
		{name: "loaded", bare: []int{1}},
		{name: "set", bare: []int{0, 1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, give := range []bool{false, true} {
				built := buildLODModel(t, suffixedLODMorphDoc(t, tc.bare...))
				d := built.Drawables[0]
				p := &d.Parts[0]
				if len(p.LODs) != 3 {
					t.Fatalf("built %d LOD levels, want 3", len(p.LODs))
				}
				if slices.Contains(tc.bare, 0) {
					if err := d.SetMorphTargets(0, smileTargets(len(p.Mesh.Positions))); err != nil {
						t.Fatal(err)
					}
				}
				if give {
					if err := d.SetLODMorphTargets(0, 1, smileTargets(len(p.LODs[1].Mesh.Positions))); err != nil {
						t.Fatal(err)
					}
				}
				frame := newLODMorphFrame(t, built)
				nearLOD, nearY := frame(near)
				farLOD, farY := frame(far)
				if nearLOD != 0 || farLOD != 1 {
					t.Fatalf("LOD near = %d, far = %d, want 0 and 1", nearLOD, farLOD)
				}
				if err := d.SetMorphWeights([]float32{1}); err != nil {
					t.Fatal(err)
				}
				if lod, y := frame(near); lod != 0 || !(nearY-y >= 2) {
					t.Fatalf("near frame at weight 1: LOD %d, mean y %.1f from %.1f, want LOD 0 raised", lod, y, nearY)
				}
				lod, y := frame(far)
				if lod != 1 {
					t.Fatalf("far frame at weight 1 draws LOD %d, want 1", lod)
				}
				if give && !(farY-y >= 1) {
					t.Fatalf("far frame with LOD 1 targets: mean y %.1f from %.1f, want LOD 1 raised", y, farY)
				}
				if !give && y != farY {
					t.Fatalf("far frame without LOD 1 targets: mean y %.1f from %.1f, want LOD 1 as built", y, farY)
				}
			}
		})
	}
}

// TestSetLODMorphTargetsOnPartWithoutTargets gives LOD 1 of a part that has no targets of its own the drawable's target, and checks that the level follows SetMorphWeights after the Renderer prepared the drawable, as a level of a part with targets does (#4080).
func TestSetLODMorphTargetsOnPartWithoutTargets(t *testing.T) {
	built := buildLODModel(t, suffixedLODMorphDoc(t, 1))
	d := built.Drawables[0]
	p := d.Parts[0]
	p.LODs = slices.Clone(p.LODs)
	d.Parts = append(d.Parts, p)
	if err := d.SetMorphTargets(1, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.SetLODMorphTargets(1, 1, smileTargets(len(p.LODs[1].Mesh.Positions))); err != nil {
		t.Fatal(err)
	}
	frame := newLODMorphFrame(t, built)
	lod, before := frame(12)
	if lod != 1 {
		t.Fatalf("far frame draws LOD %d, want 1", lod)
	}
	if err := d.SetMorphWeights([]float32{1}); err != nil {
		t.Fatal(err)
	}
	// Part 0's LOD 1 has no targets, so only part 1's LOD 1 can move.
	if lod, y := frame(12); lod != 1 || !(before-y >= 1) {
		t.Fatalf("far frame at weight 1: LOD %d, mean y %.1f from %.1f, want part 1's LOD 1 raised", lod, y, before)
	}
}

// TestSetLODMorphTargetsValidates checks that SetLODMorphTargets refuses level 0, levels and parts out of range, a drawable without targets, delta counts that differ from the level's vertex count, non-finite deltas and targets whose names or count differ from the drawable's, leaving the level without targets, that LODMorphTargets returns what was set, and that nil removes it (#4080).
func TestSetLODMorphTargetsValidates(t *testing.T) {
	d := buildLODModel(t, suffixedLODMorphDoc(t, 1)).Drawables[0]
	n := len(d.Parts[0].LODs[1].Mesh.Positions)
	nan := smileTargets(n)
	nan[0].Positions[0].X = float32(math.NaN())
	unnamed := smileTargets(n)
	unnamed[0].Name = ""
	for _, tc := range []struct {
		name         string
		pi, level    int
		targets      []scenemodel.MorphTarget
		invalidInput bool
	}{
		{name: "level 0", level: 0, targets: smileTargets(len(d.Parts[0].Mesh.Positions))},
		{name: "level out of range", level: 3, targets: smileTargets(n)},
		{name: "negative level", level: -1, targets: smileTargets(n)},
		{name: "part out of range", pi: 1, level: 1, targets: smileTargets(n)},
		{name: "delta count", level: 1, targets: smileTargets(n + 1), invalidInput: true},
		{name: "normal count", level: 1, targets: []scenemodel.MorphTarget{{Name: "smile", Positions: smileTargets(n)[0].Positions, Normals: make([]math3d.Vec3, n-1)}}, invalidInput: true},
		{name: "non-finite", level: 1, targets: nan, invalidInput: true},
		{name: "name", level: 1, targets: unnamed, invalidInput: true},
		{name: "count", level: 1, targets: append(smileTargets(n), scenemodel.MorphTarget{Name: "frown", Positions: make([]math3d.Vec3, n)}), invalidInput: true},
	} {
		err := d.SetLODMorphTargets(tc.pi, tc.level, tc.targets)
		if err == nil {
			t.Fatalf("%s: SetLODMorphTargets succeeded, want an error", tc.name)
		}
		if tc.invalidInput && !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("%s: error %v, want render3d.ErrInvalidMesh", tc.name, err)
		}
		if got := d.LODMorphTargets(0, 1); got != nil {
			t.Fatalf("%s: LOD 1 has targets %+v after the error", tc.name, got)
		}
	}

	bare := buildLODModel(t, suffixedLODMorphDoc(t, 0, 1, 2)).Drawables[0]
	if err := bare.SetLODMorphTargets(0, 1, smileTargets(n)); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("drawable without targets: error %v, want render3d.ErrInvalidMesh", err)
	}

	want := smileTargets(n)
	if err := d.SetLODMorphTargets(0, 1, want); err != nil {
		t.Fatal(err)
	}
	want[0].Positions[0].Y = 9
	got := d.LODMorphTargets(0, 1)
	if len(got) != 1 || got[0].Name != "smile" || !slices.Equal(got[0].Positions, smileTargets(n)[0].Positions) || got[0].Normals != nil {
		t.Fatalf("LODMorphTargets = %+v, want the smile target as set, not sharing its deltas", got)
	}
	if w := d.MorphWeights(); len(w) != 1 || w[0] != 0 || !slices.Equal(d.MorphTargetNames(), []string{"smile"}) {
		t.Fatalf("drawable weights %v and names %q changed", w, d.MorphTargetNames())
	}
	if got := d.LODMorphTargets(0, 2); len(got) != 1 || got[0].Name != "smile" {
		t.Fatalf("LODMorphTargets(0, 2) = %+v, want the loaded smile target", got)
	}
	if got := d.LODMorphTargets(0, 0); got != nil {
		t.Fatalf("LODMorphTargets(0, 0) = %+v, want nil for the part itself", got)
	}
	if err := d.SetLODMorphTargets(0, 1, nil); err != nil {
		t.Fatal(err)
	}
	if got := d.LODMorphTargets(0, 1); got != nil {
		t.Fatalf("LOD 1 keeps targets %+v after removing them", got)
	}
}

// TestExportGLBWritesSetLODMorphTargets gives LOD 1 of a model, which came without targets, the drawable's target after Build, and checks that ExportGLB with ExportOptions.LODs writes it on X_LOD1 without a "lod_morph_targets" skip and that building the export reads the level's target back (#4080).
func TestExportGLBWritesSetLODMorphTargets(t *testing.T) {
	built := buildLODModel(t, suffixedLODMorphDoc(t, 1))
	d := built.Drawables[0]
	n := len(d.Parts[0].LODs[1].Mesh.Positions)
	if err := d.SetLODMorphTargets(0, 1, smileTargets(n)); err != nil {
		t.Fatal(err)
	}
	var report scenemodel.ExportReport
	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, Report: &report}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 0 {
		t.Fatalf("Skipped = %+v, want none", report.Skipped)
	}
	ni := scenemodel.FindNode(out, "X_LOD1")
	if ni < 0 {
		t.Fatal("exported GLB lacks X_LOD1")
	}
	if m := &out.Meshes[out.Nodes[ni].Mesh]; len(m.Primitives[0].Targets) != 1 || !slices.Equal(m.TargetNames(), []string{"smile"}) {
		t.Fatalf("X_LOD1 has %d targets named %q, want one named smile", len(m.Primitives[0].Targets), m.TargetNames())
	}
	again := buildLODModel(t, out).Drawables[0]
	got := again.LODMorphTargets(0, 1)
	if len(got) != 1 || got[0].Name != "smile" || len(got[0].Positions) != len(again.Parts[0].LODs[1].Mesh.Positions) {
		t.Fatalf("re-imported LOD 1 targets %+v, want one smile target per vertex", got)
	}
	for i, dp := range got[0].Positions {
		if dp != (math3d.Vec3{Y: 0.5}) {
			t.Fatalf("re-imported LOD 1 delta %d = %v, want (0, 0.5, 0)", i, dp)
		}
	}
}

// TestGeometryChangedKeepsSetLODMorphTargets checks that Built.GeometryChanged keeps targets set on a coarser level whose Mesh kept its vertex count and drops them when the count changes (#4080).
func TestGeometryChangedKeepsSetLODMorphTargets(t *testing.T) {
	built := buildLODModel(t, suffixedLODMorphDoc(t, 1))
	d := built.Drawables[0]
	lv := &d.Parts[0].LODs[1]
	if err := d.SetLODMorphTargets(0, 1, smileTargets(len(lv.Mesh.Positions))); err != nil {
		t.Fatal(err)
	}
	scaled := lv.Mesh
	scaled.Positions = slices.Clone(scaled.Positions)
	for i := range scaled.Positions {
		scaled.Positions[i] = scaled.Positions[i].Scale(2)
	}
	lv.Mesh = scaled
	built.GeometryChanged(d)
	if got := d.LODMorphTargets(0, 1); len(got) != 1 || got[0].Name != "smile" {
		t.Fatalf("LOD 1 targets after a same-count edit = %+v, want the smile target kept", got)
	}
	box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	if len(box.Positions) == len(lv.Mesh.Positions) {
		t.Fatal("the box has as many vertices as LOD 1")
	}
	lv.Mesh = box
	built.GeometryChanged(d)
	if got := d.LODMorphTargets(0, 1); got != nil {
		t.Fatalf("LOD 1 targets after a vertex count change = %+v, want none", got)
	}
}
