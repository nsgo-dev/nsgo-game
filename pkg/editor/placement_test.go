package editor

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestEditorPlacementPreviewLiveRerunAndUndo2D(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"scenes", "placements"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte("version: 1\nid: dev.example.demo2d\nname: demo2d\nappVersion: 0.1.0\nwindow:\n  width: 800\n  height: 600\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "meadow",
		VirtualWidth:  64,
		VirtualHeight: 48,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{ID: "cabin", X: 32, Y: 24, Prefab: "cabin"},
					{
						ID: "road",
						X:  4,
						Y:  12,
						Components: map[string]any{
							sceneformat.Path2DComponentName: map[string]any{
								"version": 1,
								"points": []sceneformat.PathPoint2D{
									{X: 0, Y: 0},
									{X: 40, Y: 0},
								},
							},
						},
					},
				},
			},
		},
	}
	sYAML, err := sceneformat.Encode(sceneDoc)
	if err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "meadow.scene.yaml")
	if err := os.WriteFile(scenePath, sYAML, 0o644); err != nil {
		t.Fatal(err)
	}

	placementPath := filepath.Join(dir, "placements", "meadow.placement.yaml")
	initialYAML := `version: 1
seed: 7
steps:
  - id: lamps
    sampler: path
    path: road
    spacing: 10
    offset: 3
    prefab: lamp
`
	if err := os.WriteFile(placementPath, []byte(initialYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(filepath.Join(dir, "game.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenFile(scenePath); err != nil {
		t.Fatal(err)
	}

	// Open placement preview and verify initial points.
	if err := ed.OpenPlacementPreview("placements/meadow.placement.yaml"); err != nil {
		t.Fatalf("OpenPlacementPreview: %v", err)
	}
	if !ed.ShowPlacementPreview() {
		t.Fatal("expected ShowPlacementPreview to be true")
	}
	pts := ed.PlacementPreviewPoints()
	if len(pts) != 5 {
		t.Fatalf("initial preview points = %d, want 5", len(pts))
	}

	// Editing the placement file on disk and calling PollDiskChanges must reload and rerun automatically.
	updatedYAML := `version: 1
seed: 7
steps:
  - id: lamps
    sampler: path
    path: road
    spacing: 5
    offset: 3
    prefab: lamp
`
	if err := os.WriteFile(placementPath, []byte(updatedYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	poll := ed.PollDiskChanges()
	if !slices.Contains(poll.Reloaded, DiskFilePlacement) {
		t.Fatalf("PollDiskChanges Reloaded = %v, want DiskFilePlacement", poll.Reloaded)
	}
	if got := len(ed.PlacementPreviewPoints()); got != 9 {
		t.Fatalf("after disk reload preview points = %d, want 9", got)
	}

	// Moving the road path object in the editor must automatically rerun the preview via afterMutate.
	beforeY := ed.PlacementPreviewPoints()[0].Y
	ed.Doc.Layers[0].Objects[1].Y = 20
	ed.afterMutate()
	afterY := ed.PlacementPreviewPoints()[0].Y
	if !(math.Abs(float64(afterY-(beforeY+8))) <= 1e-3) {
		t.Errorf("preview did not rerun after path edit: beforeY=%v afterY=%v", beforeY, afterY)
	}

	// Apply placement into the scene as a generated group, then Undo and Redo.
	res, err := ed.ApplyPlacementPreview()
	if err != nil {
		t.Fatalf("ApplyPlacementPreview: %v", err)
	}
	if res.ObjectsPlaced != 9 {
		t.Fatalf("ObjectsPlaced = %d, want 9", res.ObjectsPlaced)
	}
	if len(ed.Doc.Layers[0].Objects) != 3 {
		t.Fatalf("expected 3 top-level objects after apply, got %d", len(ed.Doc.Layers[0].Objects))
	}
	if !sceneformat.IsGeneratedPlacementGroup(&ed.Doc.Layers[0].Objects[2]) {
		t.Fatal("expected generated placement group marker")
	}
	if !ed.Undo() {
		t.Fatal("expected Undo to succeed")
	}
	if len(ed.Doc.Layers[0].Objects) != 2 {
		t.Fatalf("expected Undo to restore 2 top-level objects, got %d", len(ed.Doc.Layers[0].Objects))
	}
	if !ed.Redo() {
		t.Fatal("expected Redo to succeed")
	}
	if len(ed.Doc.Layers[0].Objects) != 3 {
		t.Fatalf("expected Redo to restore 3 top-level objects, got %d", len(ed.Doc.Layers[0].Objects))
	}
}

func TestEditorPlacementPreview3DTerrainAndScreenshots(t *testing.T) {
	_, ed := setupTerrainSceneProject(t)

	p, err := procgen.ParsePlacement([]byte(`version: 1
seed: 21
steps:
  - id: scatter
    sampler: surface
    minDistance: 1.8
  - id: flat-band
    filter: slope
    input: scatter
    maxSlope: 28
  - id: clearing
    filter: subtract
    input: flat-band
    shapes:
      - circle: {x: 0, y: 0, radius: 2.2}
  - id: trees
    filter: density
    input: clearing
    density: 0.9
    rotation: [0, 360]
    scale: [0.45, 0.85]
    alignToNormal: 0.65
    spawn:
      - mesh: cylinder
        weight: 3
      - mesh: sphere
        weight: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetPlacementPreview(p, "placements/valley.placement.yaml"); err != nil {
		t.Fatalf("SetPlacementPreview: %v", err)
	}
	pts := ed.PlacementPreviewPoints()
	if len(pts) == 0 {
		t.Fatal("expected 3D terrain placement preview points")
	}
	for _, pt := range pts {
		if !(math.Hypot(float64(pt.X), float64(pt.Y)) >= 2.2-1e-3) {
			t.Errorf("point %s (%v, %v) violated central clearing subtract", pt.ID, pt.X, pt.Y)
		}
		if pt.Normal == (math3d.Vec3{}) {
			t.Errorf("point %s missing terrain normal", pt.ID)
		}
	}

	vp := newSoftwareViewport(t, ed)
	drew, beforeImg := vp.frame()
	if !drew {
		t.Fatal("expected initial 3D viewport frame to draw")
	}

	res, err := ed.ApplyPlacementPreview()
	if err != nil {
		t.Fatalf("ApplyPlacementPreview 3D: %v", err)
	}
	if res.ObjectsPlaced == 0 {
		t.Fatal("expected 3D meshes placed on terrain")
	}
	drew, afterImg := vp.frame()
	if !drew {
		t.Fatal("expected post-placement 3D viewport frame to draw")
	}

	diffPixels := 0
	for y := range gpuViewHeight {
		for x := range gpuViewWidth {
			a := beforeImg.RGBAAt(x, y)
			b := afterImg.RGBAAt(x, y)
			if absDiffU8(a.R, b.R)+absDiffU8(a.G, b.G)+absDiffU8(a.B, b.B) > 12 {
				diffPixels++
			}
		}
	}
	if diffPixels < 100 {
		t.Fatalf("expected placed 3D meshes to visibly change viewport (>=100 px), got %d px", diffPixels)
	}

	if outDir := os.Getenv("CAPTURE_PLACEMENT_SCREENSHOTS"); outDir != "" {
		capturePlacementScreenshots(t, outDir)
	}
}

func capturePlacementScreenshots(t *testing.T, outDir string) {
	t.Helper()
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}

	// 1. 3D terrain before/after screenshots rendered through the real GPU software renderer.
	_, ed3d := setupTerrainSceneProject(t)
	const w3d, h3d = 960, 600
	sr := gpu.NewSoftwareRenderer(w3d, h3d, viewport3DDepthFormat)
	t.Cleanup(sr.Close)
	r, err := newViewport3DRenderer(ed3d, sr.Device())
	if err != nil {
		t.Fatalf("newViewport3DRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.close() })

	render3D := func(name string) {
		dev := sr.Device()
		enc := dev.BeginEncoder()
		if _, err := r.render(enc, w3d, h3d); err != nil {
			t.Fatalf("render 3D %s: %v", name, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(outDir, name), encodeTestPNG(t, sr.Image()), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	render3D("3d-before.png")

	p3d, err := procgen.ParsePlacement([]byte(`version: 1
seed: 21
steps:
  - id: scatter
    sampler: surface
    minDistance: 1.6
  - id: gentle
    filter: slope
    input: scatter
    maxSlope: 28
  - id: clearing
    filter: subtract
    input: gentle
    shapes:
      - circle: {x: 0, y: 0, radius: 2.0}
  - id: trees
    filter: density
    input: clearing
    density: 0.95
    rotation: [0, 360]
    scale: [0.45, 0.9]
    alignToNormal: 0.65
    spawn:
      - mesh: cylinder
        weight: 3
      - mesh: sphere
        weight: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ed3d.SetPlacementPreview(p3d, "placements/valley.placement.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := ed3d.ApplyPlacementPreview(); err != nil {
		t.Fatal(err)
	}
	render3D("3d-after.png")

	// 2. 2D meadow + road path before/after screenshots rendered cleanly from the 2D scene & placement points.
	capture2DPlacementScreenshots(t, outDir)
}

func capture2DPlacementScreenshots(t *testing.T, outDir string) {
	t.Helper()
	const imgW, imgH = 800, 560
	const gridW, gridH = 40, 28
	const tilePx = 20

	sceneDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "meadow2d",
		VirtualWidth:  gridW,
		VirtualHeight: gridH,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "road",
						X:  0,
						Y:  0,
						Components: map[string]any{
							sceneformat.Path2DComponentName: map[string]any{
								"version": 1,
								"points": []sceneformat.PathPoint2D{
									{X: 1, Y: 14, OutX: 10, OutY: -6},
									{X: 20, Y: 13, InX: -8, InY: 5, OutX: 8, OutY: -5},
									{X: 39, Y: 15, InX: -10, InY: 6},
								},
							},
						},
					},
				},
			},
		},
	}

	p2d, err := procgen.ParsePlacement([]byte(`version: 1
seed: 42
steps:
  - id: road-center
    sampler: path
    path: road
    spacing: 1
  - id: road-lamps
    sampler: path
    path: road
    spacing: 4
    offset: 1.8
    prefab: lamp
  - id: scatter
    sampler: poisson
    minDistance: 2.2
  - id: off-road
    filter: distanceTo
    input: scatter
    to: road-center
    minDistance: 2.4
  - id: wild
    filter: subtract
    input: off-road
    shapes:
      - circle: {x: 20, y: 13, radius: 5.0}
  - id: trees
    filter: density
    input: wild
    density: 0.85
    noiseFrequency: 0.12
    rotation: [0, 360]
    scale: [0.8, 1.3]
    spawn:
      - prefab: oak
        weight: 3
      - prefab: pine
        weight: 2
  - id: rocks
    filter: distanceTo
    input: wild
    to: road-center
    minDistance: 2.4
    maxDistance: 4.2
    scale: [0.7, 1.1]
    prefab: rock
`))
	if err != nil {
		t.Fatal(err)
	}

	render2D := func(placed []procgen.PlacementPoint) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))
		// Meadow grass checkerboard + sandy beach along the right edge.
		for y := range imgH {
			gy := y / tilePx
			for x := range imgW {
				gx := x / tilePx
				var c color.RGBA
				switch {
				case gx >= 33:
					c = color.RGBA{R: 224, G: 206, B: 152, A: 255}
					if (gx+gy)%2 == 0 {
						c = color.RGBA{R: 217, G: 198, B: 144, A: 255}
					}
				case (gx+gy)%2 == 0:
					c = color.RGBA{R: 122, G: 174, B: 96, A: 255}
				default:
					c = color.RGBA{R: 114, G: 166, B: 89, A: 255}
				}
				img.SetRGBA(x, y, c)
			}
		}

		fillDisc := func(cx, cy, r float64, c color.RGBA) {
			r2 := r * r
			x0 := max(0, int(math.Floor(cx-r)))
			x1 := min(imgW-1, int(math.Ceil(cx+r)))
			y0 := max(0, int(math.Floor(cy-r)))
			y1 := min(imgH-1, int(math.Ceil(cy+r)))
			for py := y0; py <= y1; py++ {
				for px := x0; px <= x1; px++ {
					dx := float64(px) - cx
					dy := float64(py) - cy
					if dx*dx+dy*dy <= r2 {
						img.SetRGBA(px, py, c)
					}
				}
			}
		}

		// Village clearing circle at (20, 13), radius 4.5.
		fillDisc(20*tilePx, 13*tilePx, 4.5*tilePx, color.RGBA{R: 186, G: 168, B: 128, A: 255})
		// Draw road Bezier path.
		in, _ := sceneformat.ExtractPlacementInput(sceneDoc, sceneformat.PlacementSceneOptions{})
		if bp := in.Paths["road"]; bp != nil {
			total := bp.Length()
			for d := float32(0); d <= total; d += 0.2 {
				pt := bp.PointAtDistance(d)
				fillDisc(float64(pt.X)*tilePx, float64(pt.Y)*tilePx, 1.1*tilePx, color.RGBA{R: 158, G: 140, B: 112, A: 255})
			}
		}
		// Hand-placed village cottage in the clearing.
		for py := 12*tilePx - 14; py <= 12*tilePx+22; py++ {
			for px := 20*tilePx - 20; px <= 20*tilePx+20; px++ {
				img.SetRGBA(px, py, color.RGBA{R: 168, G: 92, B: 68, A: 255})
			}
		}

		// Spawned props.
		for _, pt := range placed {
			px := float64(pt.X) * tilePx
			py := float64(pt.Y) * tilePx
			sc := float64(pt.Scale)
			if sc <= 0 {
				sc = 1
			}
			switch pt.Prefab {
			case "oak":
				fillDisc(px+3, py+4, 11*sc, color.RGBA{R: 52, G: 92, B: 44, A: 255})
				fillDisc(px, py, 10*sc, color.RGBA{R: 46, G: 120, B: 56, A: 255})
				fillDisc(px-2, py-2, 5*sc, color.RGBA{R: 72, G: 150, B: 74, A: 255})
			case "pine":
				fillDisc(px+3, py+4, 9*sc, color.RGBA{R: 34, G: 68, B: 44, A: 255})
				fillDisc(px, py, 8.5*sc, color.RGBA{R: 30, G: 88, B: 58, A: 255})
				fillDisc(px-1.5, py-1.5, 4*sc, color.RGBA{R: 52, G: 118, B: 80, A: 255})
			case "lamp":
				fillDisc(px, py, 7, color.RGBA{R: 255, G: 224, B: 120, A: 255})
				fillDisc(px, py, 3.5, color.RGBA{R: 255, G: 248, B: 208, A: 255})
			case "rock":
				fillDisc(px+2, py+2, 6*sc, color.RGBA{R: 88, G: 90, B: 96, A: 255})
				fillDisc(px, py, 5.5*sc, color.RGBA{R: 136, G: 140, B: 148, A: 255})
			}
		}
		return img
	}

	if err := os.WriteFile(filepath.Join(outDir, "2d-before.png"), encodeTestPNG(t, render2D(nil)), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := sceneformat.ApplyPlacement(sceneDoc, p2d, sceneformat.PlacementSceneOptions{Source: "placements/meadow2d.placement.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "2d-after.png"), encodeTestPNG(t, render2D(res.Points)), 0o644); err != nil {
		t.Fatal(err)
	}
}
