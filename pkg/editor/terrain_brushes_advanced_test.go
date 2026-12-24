package editor_test

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestTerrainAdvancedBrushesDeterministicAndUndoRedo(t *testing.T) {
	t.Run("Ramp", func(t *testing.T) {
		ed := newTerrainTestEditor(t)
		hm := ed.Terrain()
		// Build a low flat left side (0.1) and high flat right side (0.7).
		for r := range hm.Rows {
			for c := range hm.Cols {
				if c >= 10 {
					hm.Heights[r*hm.Cols+c] = 0.7
				} else {
					hm.Heights[r*hm.Cols+c] = 0.1
				}
			}
		}
		before := slices.Clone(hm.Heights)

		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:      editor.TerrainBrushRamp,
			Radius:    4,
			RampWidth: 8,
			Strength:  1.0,
			Falloff:   editor.TerrainFalloffSmooth,
		})
		if !ed.SetTerrainRampStart(8, 16) {
			t.Fatal("SetTerrainRampStart failed")
		}
		if start, ok := ed.TerrainRampStart(); !ok || start != [2]float32{8, 16} {
			t.Fatalf("TerrainRampStart = (%v, %v), want ([8 16], true)", start, ok)
		}
		if !ed.ApplyTerrainRamp(8, 16, 24, 16) {
			t.Fatal("ApplyTerrainRamp returned false")
		}
		if _, ok := ed.TerrainRampStart(); ok {
			t.Fatal("ramp start was not cleared after ApplyTerrainRamp")
		}
		if ed.History.Len() != 1 {
			t.Fatalf("History.Len() = %d, want 1", ed.History.Len())
		}

		// Midpoint along ramp should be interpolated strictly between 0.1 and 0.7 (~0.4).
		midH := hm.Heights[8*hm.Cols+8] // world (16, 16)
		if !(midH > 0.25) || !(midH < 0.55) {
			t.Fatalf("ramp midpoint normalized height = %v, want ~0.4", midH)
		}
		// Interactive drag stroke preview + cancel restores cleanly.
		snapAfterRamp := slices.Clone(hm.Heights)
		if !ed.BeginTerrainStroke(8, 8) {
			t.Fatal("BeginTerrainStroke(ramp) failed")
		}
		ed.ContinueTerrainStroke(24, 8)
		ed.CancelTerrainStroke()
		if !slices.Equal(hm.Heights, snapAfterRamp) {
			t.Fatal("CancelTerrainStroke did not restore ramp preview edits")
		}

		// Undo & Redo restore exact states.
		if !ed.Undo() {
			t.Fatal("Undo failed")
		}
		if !slices.Equal(hm.Heights, before) {
			t.Fatal("Undo did not restore pre-ramp heights")
		}
		if !ed.Redo() {
			t.Fatal("Redo failed")
		}
		if !slices.Equal(hm.Heights, snapAfterRamp) {
			t.Fatal("Redo did not restore post-ramp heights")
		}
	})

	t.Run("Terrace", func(t *testing.T) {
		ed := newTerrainTestEditor(t)
		hm := ed.Terrain()
		// Smooth linear ramp across X from 0 to 1.
		for r := range hm.Rows {
			for c := range hm.Cols {
				hm.Heights[r*hm.Cols+c] = float32(c) / float32(hm.Cols-1)
			}
		}
		before := slices.Clone(hm.Heights)

		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:             editor.TerrainBrushTerrace,
			Radius:           20,
			Strength:         1.0,
			Falloff:          editor.TerrainFalloffFlat,
			TerraceSteps:     4,
			TerraceSharpness: 1.0,
		})
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatal("terrace stroke failed")
		}
		// Every modified sample inside the terrace brush should snap to multiples of 0.25.
		snapped := 0
		for r := 4; r <= 12; r++ {
			for c := 4; c <= 12; c++ {
				h := hm.Heights[r*hm.Cols+c]
				q := float32(math.Round(float64(h*4))) / 4
				if !(math.Abs(float64(h-q)) <= 1e-3) {
					t.Fatalf("terrace sample (%d,%d) = %v, expected quantized step %v", c, r, h, q)
				}
				snapped++
			}
		}
		if snapped == 0 {
			t.Fatal("no samples verified")
		}
		if !ed.Undo() || !slices.Equal(hm.Heights, before) {
			t.Fatal("terrace Undo failed")
		}
		if !ed.Redo() {
			t.Fatal("terrace Redo failed")
		}
	})

	t.Run("NoiseDeterministicAndSeeded", func(t *testing.T) {
		runNoise := func(seed uint64) []float32 {
			ed := newTerrainTestEditor(t)
			hm := ed.Terrain()
			for i := range hm.Heights {
				hm.Heights[i] = 0.5
			}
			ed.SetTerrainBrush(editor.TerrainBrush{
				Mode:         editor.TerrainBrushNoise,
				Radius:       10,
				Strength:     0.8,
				Falloff:      editor.TerrainFalloffSmooth,
				NoiseSeed:    seed,
				NoiseScale:   0.15,
				NoiseOctaves: 4,
				NoiseMode:    editor.TerrainNoiseBipolar,
			})
			if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
				t.Fatal("noise stroke failed")
			}
			got := slices.Clone(hm.Heights)
			if !ed.Undo() {
				t.Fatal("noise Undo failed")
			}
			for i, h := range hm.Heights {
				if h != 0.5 {
					t.Fatalf("height[%d] after noise Undo = %v, want 0.5", i, h)
				}
			}
			return got
		}

		a1 := runNoise(42)
		a2 := runNoise(42)
		b := runNoise(99)
		if !slices.Equal(a1, a2) {
			t.Fatal("Noise brush is not deterministic for identical seeds")
		}
		if slices.Equal(a1, b) {
			t.Fatal("Noise brush produced identical output for different seeds")
		}
		above, below := 0, 0
		for _, h := range a1 {
			if h > 0.5 {
				above++
			} else if h < 0.5 {
				below++
			}
		}
		if above == 0 && below == 0 {
			t.Fatal("Noise brush did not modify any terrain heights")
		}
	})

	t.Run("Erosion", func(t *testing.T) {
		ed := newTerrainTestEditor(t)
		hm := ed.Terrain()
		// Create a sharp steep peak at center (8, 8).
		hm.Heights[8*hm.Cols+8] = 0.95
		before := slices.Clone(hm.Heights)

		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:              editor.TerrainBrushErosion,
			Radius:            8,
			Strength:          0.9,
			Falloff:           editor.TerrainFalloffSmooth,
			ErosionIterations: 6,
			TalusAngle:        25,
		})
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatal("erosion stroke failed")
		}
		peak := hm.Heights[8*hm.Cols+8]
		if !(peak < 0.95) {
			t.Fatalf("erosion did not lower sharp peak: got %v", peak)
		}
		// Material should transfer downhill to adjacent neighbors.
		nb := hm.Heights[8*hm.Cols+9]
		if !(nb > 0) {
			t.Fatalf("erosion did not deposit material on neighbor: got %v", nb)
		}
		after := slices.Clone(hm.Heights)

		// Determinism check: Undo and re-run produces identical output.
		if !ed.Undo() || !slices.Equal(hm.Heights, before) {
			t.Fatal("erosion Undo failed")
		}
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatal("second erosion stroke failed")
		}
		if !slices.Equal(hm.Heights, after) {
			t.Fatal("erosion brush is not deterministic")
		}
	})

	t.Run("StampPresetAndCustomImage", func(t *testing.T) {
		ed := newTerrainTestEditor(t)
		hm := ed.Terrain()

		// 1. Built-in Plateau preset.
		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:        editor.TerrainBrushStamp,
			Radius:      6,
			Strength:    1.0,
			StampPreset: editor.TerrainStampPlateau,
			StampMode:   editor.TerrainStampAdd,
			StampScale:  1.0,
		})
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatal("plateau stamp stroke failed")
		}
		if !(hm.Heights[8*hm.Cols+8] > 0.2) {
			t.Fatalf("plateau center height = %v, want > 0.2", hm.Heights[8*hm.Cols+8])
		}
		if !ed.Undo() {
			t.Fatal("plateau Undo failed")
		}

		// 2. Custom grayscale image stamp loaded via LoadTerrainStampImage.
		img := image.NewGray(image.Rect(0, 0, 8, 8))
		for y := range 8 {
			for x := range 8 {
				if x >= 2 && x <= 5 && y >= 2 && y <= 5 {
					img.SetGray(x, y, color.Gray{Y: 255})
				}
			}
		}
		grid, sw, sh := editor.LoadTerrainStampImage(img)
		if sw != 8 || sh != 8 || len(grid) != 64 {
			t.Fatalf("LoadTerrainStampImage = (%d, %d, len=%d), want (8, 8, 64)", sw, sh, len(grid))
		}
		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:        editor.TerrainBrushStamp,
			Radius:      6,
			Strength:    1.0,
			StampGrid:   grid,
			StampWidth:  sw,
			StampHeight: sh,
			StampMode:   editor.TerrainStampAdd,
		})
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatal("custom stamp stroke failed")
		}
		if !(hm.Heights[8*hm.Cols+8] > 0.2) {
			t.Fatalf("custom stamp center height = %v, want > 0.2", hm.Heights[8*hm.Cols+8])
		}
		if hm.Heights[0] != 0 {
			t.Fatalf("corner outside custom stamp modified to %v", hm.Heights[0])
		}

		// Preset generator sanity.
		pg, pw, ph := editor.GenerateTerrainStampPreset(editor.TerrainStampCrater, 16)
		if pw != 16 || ph != 16 || len(pg) != 256 {
			t.Fatalf("GenerateTerrainStampPreset = (%d, %d, %d)", pw, ph, len(pg))
		}
	})

	t.Run("HolePaintRestoreUndoSaveRoundTrip", func(t *testing.T) {
		ed := newTerrainTestEditor(t)
		hm := ed.Terrain()

		// Carve holes around center (16, 16).
		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:      editor.TerrainBrushHole,
			Radius:    3,
			HoleErase: false,
		})
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatal("hole carve stroke failed")
		}
		if !hm.HasHoles() || !hm.IsHole(8, 8) {
			t.Fatal("expected carved hole at cell (8, 8)")
		}
		if _, ok := hm.HeightAt(17, 17); ok {
			t.Fatal("HeightAt inside carved hole should return ok=false")
		}

		// Zero-delta re-carve of the same cells should NOT add a history entry.
		histLen := ed.History.Len()
		if !ed.BeginTerrainStroke(16, 16) {
			t.Fatal("second hole stroke Begin returned false")
		}
		if ed.EndTerrainStroke() {
			t.Fatal("zero-delta hole stroke should return false")
		}
		if ed.History.Len() != histLen {
			t.Fatalf("zero-delta hole stroke pushed history (%d -> %d)", histLen, ed.History.Len())
		}

		// Save and reload terrain to verify HoleMap PNG persistence.
		savePath := filepath.Join(t.TempDir(), "hole_test.terrain.yaml")
		if err := ed.SaveTerrainTo(savePath); err != nil {
			t.Fatalf("SaveTerrainTo: %v", err)
		}
		ed2, err := editor.New(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := ed2.OpenTerrainFile(savePath); err != nil {
			t.Fatalf("OpenTerrainFile: %v", err)
		}
		if !ed2.Terrain().IsHole(8, 8) {
			t.Fatal("reloaded terrain lost carved hole at (8, 8)")
		}

		// Restore holes with HoleErase=true.
		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:      editor.TerrainBrushHole,
			Radius:    4,
			HoleErase: true,
		})
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatal("hole restore stroke failed")
		}
		if hm.HasHoles() {
			t.Fatal("expected all holes restored after HoleErase stroke")
		}
		// Undo restore -> holes come back; Undo carve -> holes gone.
		if !ed.Undo() || !hm.IsHole(8, 8) {
			t.Fatal("Undo of hole restore did not restore carved hole")
		}
		if !ed.Undo() || hm.HasHoles() {
			t.Fatal("Undo of hole carve did not clear carved holes")
		}
		if !ed.Redo() || !hm.IsHole(8, 8) {
			t.Fatal("Redo of hole carve did not re-carve hole")
		}
	})

	t.Run("ValidationAndEdgeCases", func(t *testing.T) {
		ed := newTerrainTestEditor(t)
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:              editor.TerrainBrushNoise,
			Radius:            nan,
			Strength:          inf,
			RampWidth:         -5,
			TerraceSteps:      9999,
			TerraceSharpness:  -1,
			NoiseScale:        0,
			NoiseOctaves:      50,
			ErosionIterations: -2,
			TalusAngle:        200,
			StampScale:        nan,
		})
		b := ed.TerrainBrush()
		if b.Radius != 8 || b.Strength != 0.5 || b.TerraceSteps != 256 || b.NoiseOctaves != 8 || b.ErosionIterations != 4 || b.TalusAngle != 89 || b.StampScale != 1 {
			t.Fatalf("SetTerrainBrush did not sanitize invalid params: %+v", b)
		}
		// NaN world coordinates rejected cleanly.
		if ed.BeginTerrainStroke(nan, 16) {
			t.Fatal("BeginTerrainStroke accepted NaN coordinate")
		}
		// Out-of-bounds stroke records zero-delta early-out.
		if !ed.BeginTerrainStroke(-500, -500) {
			t.Fatal("BeginTerrainStroke out-of-bounds should start cleanly")
		}
		if ed.EndTerrainStroke() {
			t.Fatal("out-of-bounds stroke should early-out without pushing History")
		}
	})
}

func TestScatter3DBrushTerrainAndSceneMeshes(t *testing.T) {
	t.Run("TerrainExplicitFoliageInstances", func(t *testing.T) {
		ed := newTerrainTestEditor(t)
		hm := ed.Terrain()
		// Create a steep cliff on the right half (x >= 20) to verify MaxSlope filtering.
		for r := range hm.Rows {
			for c := range hm.Cols {
				if c >= 10 {
					hm.Heights[r*hm.Cols+c] = 1.0
				}
			}
		}

		brush := editor.DefaultScatterBrush3D()
		brush.Mode = editor.ScatterBrushPaint
		brush.Target = editor.ScatterTargetFoliage
		brush.Radius = 6
		brush.Density = 1.0
		brush.MinSpacing = 2.0
		brush.MinSlope = 0
		brush.MaxSlope = 20
		brush.ScaleMin = 0.75
		brush.ScaleMax = 1.5
		brush.YawMin = 0.5
		brush.YawMax = 2.5
		brush.Seed = 1234
		brush.FoliageIndex = 0
		ed.SetScatterBrush3D(brush)

		if !ed.BeginScatter3DStroke(math3d.Vec3{X: 8, Y: 0, Z: 16}, math3d.Vec3Up(), true) {
			t.Fatal("BeginScatter3DStroke on terrain failed")
		}
		if !ed.EndScatter3DStroke() {
			t.Fatal("EndScatter3DStroke returned false")
		}
		insts := ed.TerrainFoliageInstances("fern")
		if len(insts) == 0 {
			t.Fatal("expected scattered explicit foliage instances on flat terrain")
		}
		// Verify spacing, scale, yaw, and slope constraints on every instance.
		for i, a := range insts {
			if !(a.Scale >= 0.75-1e-4) || !(a.Scale <= 1.5+1e-4) {
				t.Fatalf("instance[%d].Scale = %v outside [0.75, 1.5]", i, a.Scale)
			}
			if !(a.Yaw >= 0.5-1e-4) || !(a.Yaw <= 2.5+1e-4) {
				t.Fatalf("instance[%d].Yaw = %v outside [0.5, 2.5]", i, a.Yaw)
			}
			n := hm.NormalAt(a.Position[0], a.Position[1])
			slopeDeg := math.Acos(math.Max(-1, math.Min(1, float64(n.Y)))) * 180 / math.Pi
			if !(slopeDeg <= 20.1) {
				t.Fatalf("instance[%d] placed on slope %v deg > MaxSlope 20", i, slopeDeg)
			}
			for j := i + 1; j < len(insts); j++ {
				dx := a.Position[0] - insts[j].Position[0]
				dz := a.Position[1] - insts[j].Position[1]
				dist := math.Hypot(float64(dx), float64(dz))
				if !(dist >= 2.0-1e-4) {
					t.Fatalf("instances %d and %d violated MinSpacing: dist=%v < 2.0", i, j, dist)
				}
			}
		}

		// Determinism: Undo and replay with same Seed produces identical instances.
		snap := slices.Clone(insts)
		if !ed.Undo() {
			t.Fatal("Undo foliage scatter failed")
		}
		if len(ed.TerrainFoliageInstances("fern")) != 0 {
			t.Fatal("Undo did not clear scattered foliage instances")
		}
		if !ed.BeginScatter3DStroke(math3d.Vec3{X: 8, Y: 0, Z: 16}, math3d.Vec3Up(), true) || !ed.EndScatter3DStroke() {
			t.Fatal("replay scatter stroke failed")
		}
		if !slices.Equal(ed.TerrainFoliageInstances("fern"), snap) {
			t.Fatal("3D foliage scatter is not deterministic for identical seed and stroke")
		}

		// Erase mode removes instances within radius and supports Undo/Redo.
		brush.Mode = editor.ScatterBrushErase
		brush.Radius = 8
		ed.SetScatterBrush3D(brush)
		if !ed.BeginScatter3DStroke(math3d.Vec3{X: 8, Y: 0, Z: 16}, math3d.Vec3Up(), true) || !ed.EndScatter3DStroke() {
			t.Fatal("erase foliage scatter stroke failed")
		}
		if got := len(ed.TerrainFoliageInstances("fern")); got != 0 {
			t.Fatalf("expected 0 instances after erase, got %d", got)
		}
		if !ed.Undo() || len(ed.TerrainFoliageInstances("fern")) != len(snap) {
			t.Fatal("Undo of foliage erase did not restore instances")
		}
	})

	t.Run("ArbitrarySceneMeshSlopeAlignmentAndErase", func(t *testing.T) {
		// Build a 3D scene with a tilted 30-degree ramp box mesh (no terrain open!).
		tiltRad := float32(30 * math.Pi / 180)
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "Scatter Mesh Test",
			Layers: []sceneformat.LayerDoc{{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "ramp_mesh",
						Mesh:   "box",
						X:      0,
						Y:      0,
						PosZ:   0,
						RotZ:   tiltRad,
						ScaleX: sceneformat.Float32(20),
						ScaleY: sceneformat.Float32(1),
						ScaleZ: sceneformat.Float32(20),
					},
				},
			}},
		}
		ed, err := editor.New(doc, nil)
		if err != nil {
			t.Fatalf("editor.New: %v", err)
		}
		ed.SetViewMode(editor.ViewMode3D)
		if _, err := ed.Scene3D(); err != nil {
			t.Fatalf("Scene3D: %v", err)
		}

		// Compute the tilted box top-face surface normal: rotate +Y by +30° around Z -> (-sin30, cos30, 0).
		rampNormal := math3d.Vec3{X: -float32(math.Sin(float64(tiltRad))), Y: float32(math.Cos(float64(tiltRad))), Z: 0}.Norm()
		rampTop := rampNormal.Scale(0.5)

		// 1. With MaxSlope = 15 (< 30 deg), scatter on the 30° ramp should reject all candidates (zero-delta).
		brush := editor.DefaultScatterBrush3D()
		brush.Mode = editor.ScatterBrushPaint
		brush.Target = editor.ScatterTargetAuto
		brush.Radius = 4
		brush.Density = 1.0
		brush.MinSpacing = 1.5
		brush.MaxSlope = 15
		brush.AlignToNormal = 1.0
		brush.ScaleMin = 0.5
		brush.ScaleMax = 1.0
		brush.YawMin = 0
		brush.YawMax = float32(math.Pi)
		brush.PropMesh = "cylinder"
		brush.Seed = 77
		ed.SetScatterBrush3D(brush)

		if !ed.BeginScatter3DStroke(rampTop, rampNormal, false) {
			t.Fatal("BeginScatter3DStroke on mesh returned false")
		}
		if ed.EndScatter3DStroke() {
			t.Fatal("scatter stroke on 30° ramp with MaxSlope=15 should reject all candidates")
		}
		if len(ed.ScatteredProps3D()) != 0 {
			t.Fatalf("expected 0 scattered props, got %d", len(ed.ScatteredProps3D()))
		}

		// 2. With MaxSlope = 45 (>= 30 deg) and AlignToNormal = 1.0, props scatter onto the tilted mesh triangles and align to the ramp normal!
		brush.MaxSlope = 45
		ed.SetScatterBrush3D(brush)
		if !ed.BeginScatter3DStroke(rampTop, rampNormal, false) || !ed.EndScatter3DStroke() {
			t.Fatal("scatter stroke on 30° ramp with MaxSlope=45 failed")
		}
		props := ed.ScatteredProps3D()
		if len(props) == 0 {
			t.Fatal("expected scattered props on tilted 3D mesh")
		}
		for i, p := range props {
			if p.Mesh != "cylinder" {
				t.Fatalf("prop[%d].Mesh = %q, want cylinder", i, p.Mesh)
			}
			// Check scale range.
			if p.ScaleX == nil || !(*p.ScaleX >= 0.5-1e-4) || !(*p.ScaleX <= 1.0+1e-4) {
				t.Fatalf("prop[%d].ScaleX = %v outside [0.5, 1.0]", i, p.ScaleX)
			}
			// Check normal alignment: transforming local +Y by ObjectDoc's Rz * Ry * Rx rotation should match rampNormal.
			tr := sceneformat.ObjectLocalTransform3D(p)
			upDir := tr.Rot.RotateVec3(math3d.Vec3Up())
			if dot := upDir.Dot(rampNormal); !(dot >= 0.99) {
				t.Fatalf("prop[%d] upDir %v not aligned with ramp normal %v (dot=%v)", i, upDir, rampNormal, dot)
			}
			// Check MinSpacing in 3D.
			pPos := math3d.Vec3{X: p.X, Y: p.Y, Z: p.PosZ}
			for j := i + 1; j < len(props); j++ {
				qPos := math3d.Vec3{X: props[j].X, Y: props[j].Y, Z: props[j].PosZ}
				if d := pPos.Sub(qPos).Len(); !(d >= 1.5-1e-4) {
					t.Fatalf("props %d and %d violated MinSpacing: dist=%v < 1.5", i, j, d)
				}
			}
		}
		countBeforeErase := len(props)

		// 3. Cancel active stroke restores scene cleanly.
		brush.Seed = 999
		ed.SetScatterBrush3D(brush)
		if !ed.BeginScatter3DStroke(rampTop, rampNormal, false) {
			t.Fatal("BeginScatter3DStroke for cancel test failed")
		}
		ed.CancelScatter3DStroke()
		if len(ed.ScatteredProps3D()) != countBeforeErase {
			t.Fatalf("CancelScatter3DStroke left %d props, want %d", len(ed.ScatteredProps3D()), countBeforeErase)
		}

		// 4. Erase removes scattered props within radius without touching ramp_mesh!
		brush.Mode = editor.ScatterBrushErase
		brush.Radius = 6
		ed.SetScatterBrush3D(brush)
		if !ed.BeginScatter3DStroke(rampTop, rampNormal, false) || !ed.EndScatter3DStroke() {
			t.Fatal("erase prop scatter stroke failed")
		}
		if len(ed.ScatteredProps3D()) != 0 {
			t.Fatalf("expected 0 scattered props after erase, got %d", len(ed.ScatteredProps3D()))
		}
		if ramp, _, _ := ed.FindObject("ramp_mesh"); ramp == nil {
			t.Fatal("erase stroke deleted the underlying scene mesh ramp_mesh!")
		}

		// 5. Undo erase restores all scattered props; Undo paint removes them all.
		if !ed.Undo() || len(ed.ScatteredProps3D()) != countBeforeErase {
			t.Fatalf("Undo erase restored %d props, want %d", len(ed.ScatteredProps3D()), countBeforeErase)
		}
		if !ed.Undo() || len(ed.ScatteredProps3D()) != 0 {
			t.Fatalf("Undo paint left %d props, want 0", len(ed.ScatteredProps3D()))
		}
		if !ed.Redo() || len(ed.ScatteredProps3D()) != countBeforeErase {
			t.Fatalf("Redo paint restored %d props, want %d", len(ed.ScatteredProps3D()), countBeforeErase)
		}
	})
}

func TestTerrainErosionPitStabilityAndMassConservation(t *testing.T) {
	for _, strength := range []float32{0.5, 1.0} {
		ed := newTerrainTestEditor(t)
		hm := ed.Terrain()
		for i := range hm.Heights {
			hm.Heights[i] = 0.8
		}
		// 1-cell deep pit at (8, 8) inside the brush interior.
		pitIdx := 8*hm.Cols + 8
		hm.Heights[pitIdx] = 0.0
		var sumBefore float64
		for _, h := range hm.Heights {
			sumBefore += float64(h)
		}

		ed.SetTerrainBrush(editor.TerrainBrush{
			Mode:              editor.TerrainBrushErosion,
			Radius:            10,
			Strength:          strength,
			Falloff:           editor.TerrainFalloffFlat,
			ErosionIterations: 12,
			TalusAngle:        10,
		})
		if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
			t.Fatalf("strength=%v erosion stroke failed", strength)
		}

		pitAfter := hm.Heights[pitIdx]
		if !(pitAfter > 0) {
			t.Fatalf("strength=%v pit did not receive sediment: %v", strength, pitAfter)
		}
		minNeighbor := float32(1.0)
		for dr := -1; dr <= 1; dr++ {
			for dc := -1; dc <= 1; dc++ {
				if dr == 0 && dc == 0 {
					continue
				}
				nb := hm.Heights[(8+dr)*hm.Cols+(8+dc)]
				minNeighbor = min(minNeighbor, nb)
			}
		}
		if !(pitAfter <= minNeighbor+1e-4) {
			t.Fatalf("strength=%v Jacobi overshoot in 1-cell pit: pit=%v > minNeighbor=%v", strength, pitAfter, minNeighbor)
		}

		var sumAfter float64
		for _, h := range hm.Heights {
			sumAfter += float64(h)
		}
		if !(math.Abs(sumAfter-sumBefore) <= 1e-3) {
			t.Fatalf("strength=%v erosion mass lost/gained: before=%v after=%v diff=%v", strength, sumBefore, sumAfter, sumAfter-sumBefore)
		}
	}
}

func TestTerrainStampRotated45PreservesCorners(t *testing.T) {
	ed := newTerrainTestEditor(t)
	hm := ed.Terrain()
	for i := range hm.Heights {
		hm.Heights[i] = 0
	}
	// Uniform 16x16 square stamp of value 1.0.
	grid := make([]float32, 16*16)
	for i := range grid {
		grid[i] = 1.0
	}
	ed.SetTerrainBrush(editor.TerrainBrush{
		Mode:          editor.TerrainBrushStamp,
		Radius:        4,
		Strength:      1.0,
		StampPreset:   editor.TerrainStampCustom,
		StampMode:     editor.TerrainStampAdd,
		StampRotation: float32(math.Pi / 4),
		StampScale:    1.0,
		StampGrid:     grid,
		StampWidth:    16,
		StampHeight:   16,
	})
	if !ed.BeginTerrainStroke(16, 16) || !ed.EndTerrainStroke() {
		t.Fatal("rotated stamp stroke failed")
	}
	// At 45 deg rotation with radius=4, the rotated square extends to 4*sqrt(2) ~= 5.656 along world X and Z axes.
	// CellSize=2, so center=(8,8) at (16,16); +/-2.5 cells = +/-5 world units, and +/-2 cells = +/-4, +/-3 cells = +/-6 (outside).
	// Check +/-2.5 -> actually cell offsets +/-2 (dist=4) and check a finer cellSize=1 terrain so +/-5 is an exact vertex!
	ed2, err := editor.New(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Rotated Stamp Fine",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Space: sceneformat.SpaceWorld}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed2.NewTerrain(editor.NewTerrainOptions{Cols: 33, Rows: 33, CellSize: 1, HeightScale: 10}); err != nil {
		t.Fatal(err)
	}
	ed2.SetTerrainBrush(editor.TerrainBrush{
		Mode:          editor.TerrainBrushStamp,
		Radius:        4,
		Strength:      1.0,
		StampPreset:   editor.TerrainStampCustom,
		StampMode:     editor.TerrainStampAdd,
		StampRotation: float32(math.Pi / 4),
		StampScale:    1.0,
		StampGrid:     grid,
		StampWidth:    16,
		StampHeight:   16,
	})
	if !ed2.BeginTerrainStroke(16, 16) || !ed2.EndTerrainStroke() {
		t.Fatal("fine rotated stamp stroke failed")
	}
	hm2 := ed2.Terrain()
	corners := [][2]int{{16 + 5, 16}, {16 - 5, 16}, {16, 16 + 5}, {16, 16 - 5}}
	for _, pt := range corners {
		h := hm2.Heights[pt[1]*hm2.Cols+pt[0]]
		if !(h > 0.1) {
			t.Fatalf("45°-rotated square stamp clipped corner at (%d,%d): height=%v, want > 0.1", pt[0], pt[1], h)
		}
	}
}

func TestTerrainRampDragBackInvalidatesUnionAndPreservesPendingAnchor(t *testing.T) {
	dir := t.TempDir()
	terrPath := filepath.Join(dir, "ground.terrain.yaml")
	ed, err := editor.New(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Ramp Scene",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "ground", Terrain: "ground.terrain.yaml"},
			},
		}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.NewTerrain(editor.NewTerrainOptions{
		Name:        "ground",
		Path:        terrPath,
		Cols:        33,
		Rows:        33,
		CellSize:    1,
		HeightScale: 10,
	}); err != nil {
		t.Fatal(err)
	}
	hm := ed.Terrain()
	for r := range hm.Rows {
		for c := range hm.Cols {
			if c >= 16 {
				hm.Heights[r*hm.Cols+c] = 0.8
			} else {
				hm.Heights[r*hm.Cols+c] = 0.1
			}
		}
	}
	if err := ed.SaveTerrainTo(terrPath); err != nil {
		t.Fatal(err)
	}
	// Attach scene to temp project directory so Scene3D loads ground.terrain.yaml.
	ed.FilePath = filepath.Join(dir, "scene.scene.yaml")
	ed.Rebuild()
	built, err := ed.Scene3D()
	if err != nil || len(built.TerrainList) == 0 {
		t.Fatalf("Scene3D terrain setup failed: err=%v terrains=%d", err, len(built.TerrainList))
	}
	ed.SetTerrainBrush(editor.TerrainBrush{
		Mode:      editor.TerrainBrushRamp,
		RampWidth: 6,
		Strength:  1.0,
		Falloff:   editor.TerrainFalloffFlat,
	})

	// 1. Drag from (4, 16) far out to (28, 16), then drag BACK to (12, 16).
	if !ed.BeginTerrainStroke(4, 16) {
		t.Fatal("BeginTerrainStroke failed")
	}
	ed.ContinueTerrainStroke(28, 16)
	// Confirm far point (24, 16) was modified during forward drag.
	if hMid := hm.Heights[16*hm.Cols+24]; !(math.Abs(float64(hMid-0.8)) >= 0.05) {
		t.Fatalf("forward drag did not modify (24,16): got %v", hMid)
	}
	// Drag back to (12, 16): (24, 16) must revert to 0.8 AND scene3D terrain heightmap/LOD must match.
	ed.ContinueTerrainStroke(12, 16)
	if hBack := hm.Heights[16*hm.Cols+24]; !(math.Abs(float64(hBack-0.8)) <= 1e-4) {
		t.Fatalf("drag-back did not restore (24,16) height: got %v, want 0.8", hBack)
	}
	bt := built.TerrainList[0]
	if bt.Heightmap == nil || !(math.Abs(float64(bt.Heightmap.Heights[16*hm.Cols+24]-0.8)) <= 1e-4) {
		t.Fatalf("Scene3D terrain heightmap stale after ramp drag-back")
	}
	ed.CancelTerrainStroke()

	// 2. Pending two-point anchor via SetTerrainRampStart is preserved if second click jitters into BeginTerrainStroke.
	if !ed.SetTerrainRampStart(4, 16) {
		t.Fatal("SetTerrainRampStart failed")
	}
	if !ed.BeginTerrainStroke(28, 16) {
		t.Fatal("BeginTerrainStroke on second point failed")
	}
	if !ed.EndTerrainStroke() {
		t.Fatal("EndTerrainStroke after jittered second point failed")
	}
	// Midpoint (16, 16) should interpolate halfway between 0.1 and 0.8 (~0.45), proving start stayed at (4, 16)!
	midH := hm.Heights[16*hm.Cols+16]
	if !(midH >= 0.35) || !(midH <= 0.55) {
		t.Fatalf("jittered second click reset pending ramp anchor: mid (16,16) = %v, want ~0.45", midH)
	}
}

func TestScatter3DNonUniformScaledTerrainNormalAndWorldSpacing(t *testing.T) {
	dir := t.TempDir()
	terrPath := filepath.Join(dir, "scaled.terrain.yaml")
	scaleX, scaleY, scaleZ := float32(1), float32(4), float32(1)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Scaled Terrain Scatter",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{
					ID:      "scaled_terr",
					Terrain: "scaled.terrain.yaml",
					ScaleX:  &scaleX,
					ScaleY:  &scaleY,
					ScaleZ:  &scaleZ,
				},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.FilePath = filepath.Join(dir, "scene.scene.yaml")
	if err := ed.NewTerrain(editor.NewTerrainOptions{
		Name:        "scaled",
		Path:        terrPath,
		Cols:        17,
		Rows:        17,
		CellSize:    2,
		HeightScale: 10,
		Foliage:     []world3d.FoliageLayerDoc{{Name: "grass", Mesh: "cylinder", Density: 0.1}},
	}); err != nil {
		t.Fatal(err)
	}
	hm := ed.Terrain()
	// Build a constant local slope along +X: dy_local/dx_local = 0.36 (~20 deg local).
	// Under ScaleY = 4, world slope is dy_world/dx_world = 4 * 0.36 = 1.44 (~55.2 deg world!).
	// Forward-matrix normal transform would falsely report ~5 deg instead of ~55.2 deg!
	for r := range hm.Rows {
		for c := range hm.Cols {
			hm.Heights[r*hm.Cols+c] = float32(c) * 0.072 // delta_y = 0.072 * 10 = 0.72 per 2m cell => slope = 0.36
		}
	}
	if err := ed.SaveTerrainTo(terrPath); err != nil {
		t.Fatal(err)
	}
	// Select the terrain object so activeTerrainWorldMatrix() picks up Scale(1, 4, 1).
	ed.SelectObjectsWithPrimary([]string{"scaled_terr"}, "scaled_terr")
	ed.SetViewMode(editor.ViewMode3D)

	// Verify standalone terrain raycast transforms normal with inverse-transpose (world slope ~55.2°, NOT ~5°).
	ed.Camera3D = editor.OrbitCamera3D{
		Target:   [3]float32{16, 23.04, 16},
		Yaw:      0,
		Pitch:    float32(math.Pi / 2.2),
		Distance: 30,
		FOV:      float32(math.Pi / 3),
		Near:     0.1,
		Far:      200,
	}
	if hit, ok := ed.RaycastScatterSurface3D(100, 100, 200, 200); !ok {
		t.Fatal("RaycastScatterSurface3D on standalone scaled terrain missed")
	} else {
		slopeDeg := float32(math.Acos(float64(math3d.Clamp(hit.Normal.Y, -1, 1))) * 180.0 / math.Pi)
		if !(slopeDeg >= 45) || !(slopeDeg <= 65) {
			t.Fatalf("standalone scaled terrain raycast normal %v had slope %.1f°, want ~55.2° (inverse-transpose)", hit.Normal, slopeDeg)
		}
	}

	if _, err := ed.Scene3D(); err != nil {
		t.Fatalf("Scene3D: %v", err)
	}

	// Center point in world space: local (16, y=0.576*10=5.76, 16) -> world (16, 23.04, 16).
	worldPos := math3d.Vec3{X: 16, Y: 23.04, Z: 16}
	worldNorm := math3d.Vec3{X: -1.44, Y: 1, Z: 0}.Norm()

	// 1. MaxSlope = 35 deg MUST reject the ~55.2 deg world slope (even though local slope is ~20 deg).
	brush := editor.DefaultScatterBrush3D()
	brush.Mode = editor.ScatterBrushPaint
	brush.Target = editor.ScatterTargetFoliage
	brush.Radius = 6
	brush.Density = 1.0
	brush.MinSpacing = 2.0
	brush.MaxSlope = 35
	brush.Seed = 11
	ed.SetScatterBrush3D(brush)
	if !ed.BeginScatter3DStroke(worldPos, worldNorm, true) {
		t.Fatal("BeginScatter3DStroke failed")
	}
	if ed.EndScatter3DStroke() {
		t.Fatal("expected MaxSlope=35 to reject ~55.2° world-scaled slope")
	}
	if got := len(ed.TerrainFoliageInstances("grass")); got != 0 {
		t.Fatalf("expected 0 instances on steep scaled terrain, got %d", got)
	}

	// 2. MaxSlope = 65 deg accepts candidates and enforces MinSpacing in world space.
	brush.MaxSlope = 65
	ed.SetScatterBrush3D(brush)
	if !ed.BeginScatter3DStroke(worldPos, worldNorm, true) || !ed.EndScatter3DStroke() {
		t.Fatal("scatter stroke with MaxSlope=65 failed")
	}
	insts := ed.TerrainFoliageInstances("grass")
	if len(insts) == 0 {
		t.Fatal("expected instances on ~55.2° world-scaled slope when MaxSlope=65")
	}
	toWorld := func(inst world3d.FoliageInstanceDoc) math3d.Vec3 {
		hy, _ := hm.HeightAt(inst.Position[0], inst.Position[1])
		return math3d.Vec3{X: inst.Position[0] * scaleX, Y: hy * scaleY, Z: inst.Position[1] * scaleZ}
	}
	for i := range insts {
		pi := toWorld(insts[i])
		for j := i + 1; j < len(insts); j++ {
			pj := toWorld(insts[j])
			if d := pi.Sub(pj).Len(); !(d >= 2.0-1e-3) {
				t.Fatalf("world-space MinSpacing violated on scaled terrain: dist=%v < 2.0", d)
			}
		}
	}
}

func TestScatter3DUnsavedFoliageSurvivesSceneRebuild(t *testing.T) {
	dir := t.TempDir()
	terrPath := filepath.Join(dir, "meadow.terrain.yaml")
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Unsaved Foliage Rebuild",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "meadow", Terrain: "meadow.terrain.yaml"},
				{ID: "marker", Mesh: "box", X: 2, Y: 1, PosZ: 2},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.FilePath = filepath.Join(dir, "scene.scene.yaml")
	if err := ed.NewTerrain(editor.NewTerrainOptions{
		Name:        "meadow",
		Path:        terrPath,
		Cols:        17,
		Rows:        17,
		CellSize:    2,
		HeightScale: 10,
		Foliage:     []world3d.FoliageLayerDoc{{Name: "bushes", Mesh: "cylinder", Density: 0.1}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SaveTerrainTo(terrPath); err != nil {
		t.Fatal(err)
	}
	ed.SelectObjectsWithPrimary([]string{"meadow"}, "meadow")
	if _, err := ed.Scene3D(); err != nil {
		t.Fatalf("Scene3D: %v", err)
	}

	brush := editor.DefaultScatterBrush3D()
	brush.Mode = editor.ScatterBrushPaint
	brush.Target = editor.ScatterTargetFoliage
	brush.Radius = 6
	brush.Density = 0.8
	brush.MinSpacing = 1.5
	brush.Seed = 29
	ed.SetScatterBrush3D(brush)
	if !ed.BeginScatter3DStroke(math3d.Vec3{X: 16, Y: 0, Z: 16}, math3d.Vec3Up(), true) || !ed.EndScatter3DStroke() {
		t.Fatal("scatter foliage stroke failed")
	}
	wantCount := len(ed.TerrainFoliageInstances("bushes"))
	if wantCount == 0 {
		t.Fatal("expected scattered foliage instances")
	}

	// Trigger a full 3D scene rebuild WITHOUT saving terrain to disk.
	ed.Rebuild()
	built, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D after Rebuild: %v", err)
	}
	if len(built.TerrainList) == 0 || len(built.TerrainList[0].Foliage) == 0 {
		t.Fatal("rebuilt scene missing terrain foliage")
	}
	if got := len(built.TerrainList[0].Foliage[0].Doc.Instances); got != wantCount {
		t.Fatalf("unsaved scattered foliage lost on Rebuild: got %d instances, want %d", got, wantCount)
	}
}

func TestScatter3DLifecycleFlushOnSaveAndClose(t *testing.T) {
	dir := t.TempDir()
	scenePath := filepath.Join(dir, "world.scene.yaml")
	terrPath := filepath.Join(dir, "hill.terrain.yaml")
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Scatter Flush",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "floor", Mesh: "box", X: 0, Y: -0.5, PosZ: 0, ScaleX: sceneformat.Float32(20), ScaleY: sceneformat.Float32(1), ScaleZ: sceneformat.Float32(20)},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.FilePath = scenePath
	if err := ed.SaveFile(scenePath); err != nil {
		t.Fatal(err)
	}
	if err := ed.NewTerrain(editor.NewTerrainOptions{
		Name:        "hill",
		Path:        terrPath,
		Cols:        17,
		Rows:        17,
		CellSize:    2,
		HeightScale: 10,
		Foliage:     []world3d.FoliageLayerDoc{{Name: "ferns", Mesh: "cylinder", Density: 0.1}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SaveTerrainTo(terrPath); err != nil {
		t.Fatal(err)
	}

	// 1. Active foliage scatter stroke flushed on SaveTerrainTo.
	brush := editor.DefaultScatterBrush3D()
	brush.Mode = editor.ScatterBrushPaint
	brush.Target = editor.ScatterTargetFoliage
	brush.Radius = 6
	brush.Density = 0.8
	brush.MinSpacing = 1.5
	brush.Seed = 5
	ed.SetScatterBrush3D(brush)
	if !ed.BeginScatter3DStroke(math3d.Vec3{X: 16, Y: 0, Z: 16}, math3d.Vec3Up(), true) {
		t.Fatal("BeginScatter3DStroke foliage failed")
	}
	if !ed.Scatter3DStrokeActive() {
		t.Fatal("expected active scatter stroke before SaveTerrainTo")
	}
	if err := ed.SaveTerrainTo(terrPath); err != nil {
		t.Fatalf("SaveTerrainTo: %v", err)
	}
	if ed.Scatter3DStrokeActive() {
		t.Fatal("SaveTerrainTo did not flush active scatter stroke")
	}
	savedYAML, err := os.ReadFile(terrPath)
	if err != nil {
		t.Fatal(err)
	}
	parsedDoc, err := world3d.ParseTerrainWith(savedYAML, terrPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsedDoc.Foliage) == 0 || len(parsedDoc.Foliage[0].Instances) == 0 {
		t.Fatal("SaveTerrainTo did not persist flushed scattered foliage instances")
	}

	// 2. Active foliage scatter stroke flushed on CloseTerrain (no dangling terrainState).
	brush.Seed = 6
	ed.SetScatterBrush3D(brush)
	if !ed.BeginScatter3DStroke(math3d.Vec3{X: 16, Y: 0, Z: 16}, math3d.Vec3Up(), true) {
		t.Fatal("BeginScatter3DStroke before CloseTerrain failed")
	}
	ed.CloseTerrain()
	if ed.Scatter3DStrokeActive() {
		t.Fatal("CloseTerrain left scatter stroke active with dangling terrainState")
	}

	// 3. Active prop scatter stroke flushed on SaveAll.
	ed.SetViewMode(editor.ViewMode3D)
	if _, err := ed.Scene3D(); err != nil {
		t.Fatalf("Scene3D: %v", err)
	}
	brush.Target = editor.ScatterTargetProp
	brush.Radius = 4
	brush.Density = 0.8
	brush.MinSpacing = 1.5
	brush.Seed = 7
	ed.SetScatterBrush3D(brush)
	if !ed.BeginScatter3DStroke(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up(), false) {
		t.Fatal("BeginScatter3DStroke prop failed")
	}
	if !ed.Scatter3DStrokeActive() {
		t.Fatal("expected active prop scatter stroke before SaveAll")
	}
	if err := ed.SaveAll(); err != nil {
		t.Fatalf("SaveAll: %v", err)
	}
	if ed.Scatter3DStrokeActive() {
		t.Fatal("SaveAll did not flush active prop scatter stroke")
	}
	if len(ed.ScatteredProps3D()) == 0 {
		t.Fatal("expected scattered props to persist after SaveAll flush")
	}
}
