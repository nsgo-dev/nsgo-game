package editor

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func encodeTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func setupTerrainSceneProject(t *testing.T) (string, *Editor) {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"scenes", "worlds", "textures", "materials"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	const cols, rows = 33, 33
	const cellSize = float32(0.5)
	const heightScale = float32(6.0)
	half := float32(cols-1) * cellSize * 0.5

	hm := world3d.NewHeightmap(cols, rows, cellSize, heightScale)
	hm.Origin = math3d.Vec3{X: -half, Y: 0, Z: -half}
	for r := range rows {
		for c := range cols {
			u := float64(c) / float64(cols-1)
			v := float64(r) / float64(rows-1)
			x := (u - 0.5) * 2
			z := (v - 0.5) * 2
			// Gentle rolling valley with distant perimeter ridges so center starts low and flat.
			rim := 0.28 * math.Exp(-((x+0.72)*(x+0.72)+(z+0.68)*(z+0.68))/0.18)
			rim += 0.30 * math.Exp(-((x-0.70)*(x-0.70)+(z+0.62)*(z+0.62))/0.20)
			base := 0.08 + 0.03*math.Sin(x*2.5)*math.Cos(z*2.5)
			hm.Heights[r*cols+c] = float32(min(base+rim, 1.0))
		}
	}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}

	// 32x32 4-channel splat map: mostly grass with dirt border and rock on ridges.
	const sw, sh = 32, 32
	splat0 := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	span := float32(cols-1) * cellSize
	for py := range sh {
		v := (float32(py) + 0.5) / float32(sh)
		wz := hm.Origin.Z + v*span
		for px := range sw {
			u := (float32(px) + 0.5) / float32(sw)
			wx := hm.Origin.X + u*span
			wy, _ := hm.HeightAt(wx, wz)
			normY := wy / heightScale
			if normY > 0.25 {
				splat0.SetNRGBA(px, py, color.NRGBA{R: 50, G: 0, B: 205, A: 0})
			} else {
				splat0.SetNRGBA(px, py, color.NRGBA{R: 255, G: 0, B: 0, A: 0})
			}
		}
	}

	// Procedural 16x16 layer textures.
	makeTex := func(r0, g0, b0 uint8, seed int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				d := int(math.Round(18 * math.Sin(float64(x+seed)*0.8) * math.Cos(float64(y-seed)*0.8)))
				clamp := func(v int) uint8 {
					if v < 0 {
						return 0
					}
					if v > 255 {
						return 255
					}
					return uint8(v)
				}
				img.SetNRGBA(x, y, color.NRGBA{R: clamp(int(r0) + d), G: clamp(int(g0) + d), B: clamp(int(b0) + d), A: 255})
			}
		}
		return img
	}

	write := func(rel string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	write("worlds/island_height.png", hmPNG)
	write("worlds/island_splat0.png", encodeTestPNG(t, splat0))
	write("textures/grass.png", encodeTestPNG(t, makeTex(68, 140, 54, 1)))
	write("textures/dirt.png", encodeTestPNG(t, makeTex(150, 102, 62, 2)))
	write("textures/rock.png", encodeTestPNG(t, makeTex(124, 126, 134, 3)))
	write("textures/snow.png", encodeTestPNG(t, makeTex(238, 244, 252, 4)))
	write("materials/beacon.material.yaml", []byte("type: material\nversion: 1\nname: beacon\nbaseColor: \"#d97736\"\nroughness: 0.45\n"))

	rough := func(v float32) *float32 { return &v }
	uv := func(u, v float32) *[2]float32 { return &[2]float32{u, v} }
	origin := [3]float32{-half, 0, -half}
	size := [2]int{cols, rows}
	tdoc := &world3d.TerrainDoc{
		Version:             world3d.TerrainFormatVersion,
		Name:                "Island",
		Size:                &size,
		Heightmap:           "worlds/island_height.png",
		CellSize:            cellSize,
		HeightScale:         heightScale,
		Origin:              &origin,
		ChunkSize:           16,
		SplatMaps:           []string{"worlds/island_splat0.png"},
		HeightBlendContrast: 0.45,
		Triplanar: &world3d.TerrainTriplanarDoc{
			Enabled:        true,
			SlopeThreshold: render3d.DefaultTerrainTriplanarSlope,
			SlopeBlend:     render3d.DefaultTerrainTriplanarBlend,
			Sharpness:      render3d.DefaultTerrainTriplanarSharp,
			Scale:          render3d.DefaultTerrainTriplanarScale,
		},
		Layers: []world3d.TerrainLayerDoc{
			{Name: "grass", Albedo: "textures/grass.png", Roughness: rough(0.88), UVScale: uv(6, 6)},
			{Name: "dirt", Albedo: "textures/dirt.png", Roughness: rough(0.92), UVScale: uv(5, 5)},
			{Name: "rock", Albedo: "textures/rock.png", Roughness: rough(0.80), UVScale: uv(5, 5)},
			{Name: "snow", Albedo: "textures/snow.png", Roughness: rough(0.50), UVScale: uv(5, 5)},
		},
	}
	terrainYAML, err := world3d.EncodeTerrain(tdoc)
	if err != nil {
		t.Fatalf("EncodeTerrain: %v", err)
	}
	write("worlds/island.terrain.yaml", terrainYAML)

	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Island Level",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{
					ID:      "ground",
					Terrain: "worlds/island.terrain.yaml",
				},
				{
					ID:       "marker",
					Mesh:     "box",
					Material: "materials/beacon.material.yaml",
					X:        4.0,
					Y:        1.2,
					PosZ:     -2.5,
				},
			},
		}},
	}
	sceneYAML, err := sceneformat.Encode(sceneDoc)
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}
	write("scenes/level.scene.yaml", sceneYAML)

	gameYAML := `version: 2
name: Island Demo
id: dev.example.island
appVersion: 1.0.0
window:
  width: 640
  height: 360
autoload:
  mainScene: level
  scenes:
    - name: level
      path: scenes/level.scene.yaml
`
	write("game.yaml", []byte(gameYAML))

	ed, err := New(nil, courtyardResolver{materials: scenemodel.NewAssets(os.DirFS(dir))})
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	ed.SetViewMode(ViewMode3D)
	ed.Camera3D = OrbitCamera3D{
		Target:   [3]float32{0, 1.0, 0},
		Yaw:      0.42,
		Pitch:    0.44,
		Distance: 13.5,
		FOV:      float32(math.Pi / 4),
		Near:     0.1,
		Far:      100,
	}
	return dir, ed
}

// TestEditorViewport3DTerrainSculptLiveUpdate verifies acceptance #2:
// the editor's 3D GPU viewport draws terrain objects through scenemodel.Renderer,
// and sculpting/painting the selected terrain object updates the drawn chunks and
// splats after each dab without reopening or rebuilding the scene.
func TestEditorViewport3DTerrainSculptLiveUpdate(t *testing.T) {
	_, ed := setupTerrainSceneProject(t)

	vp := newSoftwareViewport(t, ed)
	drew, beforeImg := vp.frame()
	if !drew {
		t.Fatal("expected initial GPU viewport frame to draw")
	}

	built, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D: %v", err)
	}
	if built.Terrains["ground"] == nil {
		t.Fatal("expected built.Terrains[\"ground\"] in editor 3D scene")
	}
	genBefore := ed.s3d.gen

	// Select the terrain object; this binds the terrain editor to the scene's terrain.
	if !ed.SelectObject("ground") {
		t.Fatal("SelectObject(ground) failed")
	}
	if !ed.TerrainOpen() || ed.TerrainObjectID() != "ground" {
		t.Fatalf("expected TerrainOpen=true ObjectID=ground, got open=%v id=%q", ed.TerrainOpen(), ed.TerrainObjectID())
	}

	// Sculpt a prominent central peak with the Raise brush.
	ed.SetTerrainBrush(TerrainBrush{
		Mode:     TerrainBrushRaise,
		Radius:   3.2,
		Strength: 1.0,
		Falloff:  TerrainFalloffSmooth,
	})
	if !ed.BeginTerrainStroke(0, 0) {
		t.Fatal("BeginTerrainStroke(Raise) failed")
	}
	for range 12 {
		ed.ContinueTerrainStroke(0.1, 0.1)
		ed.ContinueTerrainStroke(-0.1, -0.1)
	}
	if !ed.EndTerrainStroke() {
		t.Fatal("EndTerrainStroke(Raise) recorded nothing")
	}

	// Render right after sculpting, without reopening the scene.
	drewAfterSculpt, sculptedImg := vp.frame()
	if !drewAfterSculpt {
		t.Fatal("expected GPU viewport frame after sculpt stroke to draw")
	}
	if ed.s3d.gen != genBefore {
		t.Fatalf("sculpt stroke caused full 3D scene rebuild: gen %d -> %d", genBefore, ed.s3d.gen)
	}

	sculptDiff := 0
	for y := range gpuViewHeight {
		for x := range gpuViewWidth {
			a := beforeImg.RGBAAt(x, y)
			b := sculptedImg.RGBAAt(x, y)
			if absDiffU8(a.R, b.R)+absDiffU8(a.G, b.G)+absDiffU8(a.B, b.B) > 20 {
				sculptDiff++
			}
		}
	}
	if sculptDiff < 120 {
		t.Fatalf("expected sculpt stroke to visibly change GPU viewport pixels, only %d pixels changed", sculptDiff)
	}

	// Paint snow (layer 3) onto the sculpted peak and verify splat updates live too.
	ed.SetTerrainBrush(TerrainBrush{
		Mode:       TerrainBrushPaintLayer,
		Radius:     2.6,
		Strength:   1.0,
		Falloff:    TerrainFalloffSmooth,
		LayerIndex: 3,
	})
	if !ed.BeginTerrainStroke(0, 0) {
		t.Fatal("BeginTerrainStroke(PaintLayer) failed")
	}
	ed.ContinueTerrainStroke(0.2, -0.2)
	if !ed.EndTerrainStroke() {
		t.Fatal("EndTerrainStroke(PaintLayer) recorded nothing")
	}

	drewAfterPaint, afterImg := vp.frame()
	if !drewAfterPaint {
		t.Fatal("expected GPU viewport frame after paint stroke to draw")
	}
	if ed.s3d.gen != genBefore {
		t.Fatalf("paint stroke caused full 3D scene rebuild: gen %d -> %d", genBefore, ed.s3d.gen)
	}

	brightSnowPixels := 0
	for y := range gpuViewHeight {
		for x := range gpuViewWidth {
			a := beforeImg.RGBAAt(x, y)
			b := afterImg.RGBAAt(x, y)
			if int(b.R) > 170 && int(b.G) > 170 && int(b.B) > 170 && int(b.R)-int(a.R) > 50 {
				brightSnowPixels++
			}
		}
	}
	if brightSnowPixels < 40 {
		t.Fatalf("expected paint stroke to turn sculpted peak snow-white in GPU viewport, only %d bright pixels appeared", brightSnowPixels)
	}

	// Undo both strokes and confirm the GPU viewport returns to the before state without rebuilding.
	if !ed.Undo() {
		t.Fatal("expected Undo of paint stroke to succeed")
	}
	if !ed.Undo() {
		t.Fatal("expected Undo of sculpt stroke to succeed")
	}
	drewAfterUndo, undoImg := vp.frame()
	if !drewAfterUndo {
		t.Fatal("expected GPU viewport frame after Undo to draw")
	}
	if ed.s3d.gen != genBefore {
		t.Fatalf("Undo caused full 3D scene rebuild: gen %d -> %d", genBefore, ed.s3d.gen)
	}
	undoDiff := 0
	for y := range gpuViewHeight {
		for x := range gpuViewWidth {
			a := beforeImg.RGBAAt(x, y)
			b := undoImg.RGBAAt(x, y)
			if absDiffU8(a.R, b.R)+absDiffU8(a.G, b.G)+absDiffU8(a.B, b.B) > 6 {
				undoDiff++
			}
		}
	}
	if undoDiff > 0 {
		t.Fatalf("expected Undo to restore GPU viewport to exact before image, %d pixels still differed", undoDiff)
	}

	// Optional high-resolution before/after screenshot capture for docs/screenshots/scene3d-terrain/.
	if outDir := os.Getenv("CAPTURE_TERRAIN_VIEWPORT_SCREENSHOTS"); outDir != "" {
		captureHiResTerrainScreenshots(t, outDir)
	}
}

// TestEditorViewport3DTerrainUndoAfterCloseAndExclusivity verifies that:
// 1. Undoing/redoing a sculpt stroke still refreshes the GPU viewport even after CloseTerrain().
// 2. SetObjectGridMap and SetObjectModel refuse setting competing 3D geometry on a terrain object.
// 3. terrainStateMatchesSceneTerrain does not alias a different terrain path sharing the same object ID.
func TestEditorViewport3DTerrainUndoAfterCloseAndExclusivity(t *testing.T) {
	_, ed := setupTerrainSceneProject(t)

	if err := ed.SetObjectGridMap("ground", "worlds/other.gridmap.yaml"); err == nil {
		t.Fatal("expected SetObjectGridMap to refuse terrain object")
	}
	if err := ed.SetObjectModel("ground", "models/tree.glb"); err == nil {
		t.Fatal("expected SetObjectModel to refuse terrain object")
	}

	vp := newSoftwareViewport(t, ed)
	drew, beforeImg := vp.frame()
	if !drew {
		t.Fatal("expected initial GPU viewport frame to draw")
	}

	if !ed.SelectObject("ground") {
		t.Fatal("SelectObject(ground) failed")
	}
	ed.SetTerrainBrush(TerrainBrush{
		Mode:     TerrainBrushRaise,
		Radius:   3.2,
		Strength: 1.0,
		Falloff:  TerrainFalloffSmooth,
	})
	if !ed.BeginTerrainStroke(0, 0) {
		t.Fatal("BeginTerrainStroke failed")
	}
	for range 10 {
		ed.ContinueTerrainStroke(0.1, 0.1)
	}
	if !ed.EndTerrainStroke() {
		t.Fatal("EndTerrainStroke failed")
	}
	_, sculptedImg := vp.frame()

	// Close the terrain editor panel before pressing Undo: Undo must still sync the scene terrain.
	ed.CloseTerrain()
	if !ed.Undo() {
		t.Fatal("expected Undo after CloseTerrain to succeed")
	}
	_, afterUndoImg := vp.frame()

	sculptDiff, undoDiff := 0, 0
	for y := range gpuViewHeight {
		for x := range gpuViewWidth {
			a := beforeImg.RGBAAt(x, y)
			s := sculptedImg.RGBAAt(x, y)
			u := afterUndoImg.RGBAAt(x, y)
			if absDiffU8(a.R, s.R)+absDiffU8(a.G, s.G)+absDiffU8(a.B, s.B) > 20 {
				sculptDiff++
			}
			if absDiffU8(a.R, u.R)+absDiffU8(a.G, u.G)+absDiffU8(a.B, u.B) > 6 {
				undoDiff++
			}
		}
	}
	if sculptDiff < 100 {
		t.Fatalf("expected sculpt stroke to change pixels, got %d", sculptDiff)
	}
	if undoDiff > 0 {
		t.Fatalf("expected Undo after CloseTerrain to restore GPU viewport, %d pixels still differed", undoDiff)
	}

	// Verify terrainStateMatchesSceneTerrain does not match a different terrain path sharing the same object ID.
	other := &scenemodel.Terrain{Object: "ground", Path: "worlds/desert.terrain.yaml"}
	ts := &terrainState{
		hm:       world3d.NewHeightmap(2, 2, 1, 1),
		objectID: "ground",
		relPath:  "worlds/island.terrain.yaml",
	}
	if ed.terrainStateMatchesSceneTerrain(ts, other) {
		t.Fatal("terrainStateMatchesSceneTerrain matched different terrain path sharing the same object ID")
	}
}

func captureHiResTerrainScreenshots(t *testing.T, outDir string) {
	t.Helper()
	const w, h = 640, 400
	_, ed := setupTerrainSceneProject(t)

	sr := gpu.NewSoftwareRenderer(w, h, viewport3DDepthFormat)
	t.Cleanup(sr.Close)
	r, err := newViewport3DRenderer(ed, sr.Device())
	if err != nil {
		t.Fatalf("newViewport3DRenderer hi-res: %v", err)
	}
	t.Cleanup(func() { _ = r.close() })

	renderHiRes := func(name string) {
		dev := sr.Device()
		enc := dev.BeginEncoder()
		if _, err := r.render(enc, w, h); err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer %s: %v", name, err)
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}
		dst := filepath.Join(outDir, name)
		if err := os.WriteFile(dst, encodeTestPNG(t, sr.Image()), 0o644); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
	}

	renderHiRes("before.png")

	ed.SelectObject("ground")
	ed.SetTerrainBrush(TerrainBrush{
		Mode:     TerrainBrushRaise,
		Radius:   3.2,
		Strength: 1.0,
		Falloff:  TerrainFalloffSmooth,
	})
	ed.BeginTerrainStroke(0, 0)
	for range 12 {
		ed.ContinueTerrainStroke(0.15, 0.1)
		ed.ContinueTerrainStroke(-0.15, -0.1)
	}
	ed.EndTerrainStroke()

	ed.SetTerrainBrush(TerrainBrush{
		Mode:       TerrainBrushPaintLayer,
		Radius:     2.6,
		Strength:   1.0,
		Falloff:    TerrainFalloffSmooth,
		LayerIndex: 3,
	})
	ed.BeginTerrainStroke(0, 0)
	ed.ContinueTerrainStroke(0.25, -0.2)
	ed.EndTerrainStroke()

	renderHiRes("after.png")
}

func absDiffU8(a, b uint8) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}
