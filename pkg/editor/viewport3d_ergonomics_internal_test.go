package editor

import (
	"bytes"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestViewStateBookmarksValidationAndRoundTrip(t *testing.T) {
	validYAML := []byte(`version: 1
scenes:
  - path: scenes/main.scene.yaml
    camera3D:
      target: [0, 0, 0]
      yaw: 0.5
      pitch: 0.3
      distance: 100
      fov: 1.0471976
      near: 0.5
      far: 5000
    bookmarks:
      - slot: 3
        camera3D:
          target: [1, 2, 3]
          yaw: 1.2
          pitch: 0.4
          distance: 50
          fov: 1
          near: 0.5
          far: 2000
      - slot: 1
        camera3D:
          target: [0, 0, 0]
          yaw: 0
          pitch: 1.5707964
          distance: 80
          fov: 1
          near: 0.5
          far: 2000
          orthographic: true
`)
	v, err := parseViewState(validYAML)
	if err != nil {
		t.Fatalf("parseViewState valid bookmarks: %v", err)
	}
	out1, err := encodeViewState(v)
	if err != nil {
		t.Fatalf("encodeViewState: %v", err)
	}
	v2, err := parseViewState(out1)
	if err != nil {
		t.Fatalf("re-parse encoded bookmarks: %v\n%s", err, out1)
	}
	if len(v2.Scenes) != 1 || len(v2.Scenes[0].Bookmarks) != 2 {
		t.Fatalf("expected 2 bookmarks after round trip, got %+v", v2.Scenes)
	}
	// Canonical output must sort slots ascending (1 before 3).
	if v2.Scenes[0].Bookmarks[0].Slot != 1 || v2.Scenes[0].Bookmarks[1].Slot != 3 {
		t.Fatalf("bookmarks not sorted by slot: %+v", v2.Scenes[0].Bookmarks)
	}
	out2, err := encodeViewState(v2)
	if err != nil || !bytes.Equal(out1, out2) {
		t.Fatalf("bookmark viewstate encode not deterministic:\n%s\nvs\n%s", out1, out2)
	}

	// Invalid bookmark inputs must be refused.
	baseScene := "version: 1\nscenes:\n  - path: a.yaml\n    camera3D:\n      target: [0, 0, 0]\n      yaw: 0\n      pitch: 0\n      distance: 100\n      fov: 1\n      near: 0.5\n      far: 1000\n    bookmarks:\n"
	badCases := map[string]string{
		"slot 0":      baseScene + "      - slot: 0\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"slot 10":     baseScene + "      - slot: 10\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"dup slot":    baseScene + "      - slot: 2\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n      - slot: 2\n        camera3D: {target: [1,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"nan camera":  baseScene + "      - slot: 1\n        camera3D: {target: [0,0,0], yaw: .nan, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"+inf camera": baseScene + "      - slot: 1\n        camera3D: {target: [0,0,0], yaw: .inf, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"-inf camera": baseScene + "      - slot: 1\n        camera3D: {target: [0,0,0], yaw: -.inf, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"extra key":   baseScene + "      - slot: 1\n        bogus: true\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
	}
	for name, doc := range badCases {
		if _, err := parseViewState([]byte(doc)); err == nil {
			t.Errorf("%s: parseViewState accepted invalid YAML:\n%s", name, doc)
		}
	}
}

func TestViewport3DMultiPaneGPURendererLifecycleNoLeaks(t *testing.T) {
	ed := openCourtyard(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return EditorView(cx, ed) }, nsgotest.Size(820, 560))
	app.Advance(20 * time.Millisecond)

	if ed.gpuRenderers3D != 1 {
		t.Fatalf("Single layout active GPU renderers = %d, want 1", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutSplit) })
	app.Settle()
	app.Advance(20 * time.Millisecond)
	if ed.gpuRenderers3D != 2 {
		t.Fatalf("Split layout active GPU renderers = %d, want 2", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutQuad) })
	app.Settle()
	app.Advance(20 * time.Millisecond)
	if ed.gpuRenderers3D != 4 {
		t.Fatalf("Quad layout active GPU renderers = %d, want 4", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutSingle) })
	app.Settle()
	app.Advance(20 * time.Millisecond)
	if ed.gpuRenderers3D != 1 {
		t.Fatalf("Back to Single layout active GPU renderers = %d, want 1", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewMode(ViewMode2D) })
	app.Settle()
	if ed.gpuRenderers3D != 0 {
		t.Fatalf("2D mode active GPU renderers = %d, want 0 (leaked renderer)", ed.gpuRenderers3D)
	}
}

func TestViewport3DMultiPaneErrorCanvasSizeAndLocalizedLabelsNoOverlap(t *testing.T) {
	ed := openCourtyard(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return EditorView(cx, ed) }, nsgotest.Size(1120, 680))
	app.Advance(20 * time.Millisecond)

	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutQuad) })
	app.Settle()
	app.Advance(20 * time.Millisecond)

	// CanvasSize tracks active pane when switching panes.
	app.Post(func() {
		ed.setViewport3DPaneSize(0, 410, 260)
		ed.setViewport3DPaneSize(2, 405, 255)
		ed.SetActiveViewport3DPane(2)
	})
	app.Settle()
	cw, ch := ed.CanvasSize()
	if cw != 405 || ch != 255 {
		t.Fatalf("CanvasSize after SetActiveViewport3DPane(2) = (%v, %v), want (405, 255)", cw, ch)
	}

	// Non-zero pane GPU errors surface in Viewport3DError() while active, and disappear when leaving Quad.
	paneErr := errors.New("pane 2 device failure")
	app.Post(func() { ed.setViewport3DPaneGPU(2, false, paneErr) })
	app.Settle()
	if ed.Viewport3DError() == nil || ed.Viewport3DError().Error() != paneErr.Error() {
		t.Fatalf("Viewport3DError() = %v, want %v", ed.Viewport3DError(), paneErr)
	}
	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutSingle) })
	app.Settle()
	if ed.Viewport3DError() != nil {
		t.Fatalf("Viewport3DError() in Single layout = %v, want nil", ed.Viewport3DError())
	}

	// Pane labels must not overlap view3d-bottom-bar or view3d-bar in Split or Quad, and must localize in ZH.
	for _, layout := range []Viewport3DLayout{Viewport3DLayoutSplit, Viewport3DLayoutQuad} {
		app.Post(func() { ed.SetViewport3DLayout(layout) })
		app.Settle()
		bar := app.Find("id:view3d-bottom-bar")
		if bar == nil {
			t.Fatalf("layout %v: view3d-bottom-bar missing", layout)
		}
		barB := bar.Bounds()
		topBar := app.Find("id:view3d-bar")
		for p := 0; p < ed.Viewport3DPaneCount(); p++ {
			lbl := app.Find("id:view3d-pane-" + string(rune('0'+p)) + "-label")
			if lbl == nil {
				t.Fatalf("layout %v: pane %d label missing", layout, p)
			}
			lb := lbl.Bounds()
			overlap := func(a, b core.Bounds) bool {
				return a.Origin.X < b.Origin.X+b.Size.Width && b.Origin.X < a.Origin.X+a.Size.Width &&
					a.Origin.Y < b.Origin.Y+b.Size.Height && b.Origin.Y < a.Origin.Y+a.Size.Height
			}
			if overlap(lb, barB) {
				t.Fatalf("layout %v: pane %d label %+v overlaps view3d-bottom-bar %+v", layout, p, lb, barB)
			}
			if topBar != nil && overlap(lb, topBar.Bounds()) {
				t.Fatalf("layout %v: pane %d label %+v overlaps view3d-bar %+v", layout, p, lb, topBar.Bounds())
			}
		}
	}

	// Verify ZH localization on pane labels.
	app.Post(func() {
		s := ed.Settings()
		s.Language = LanguageChinese
		_ = ed.ApplySettings(s)
	})
	app.Settle()
	lbl1 := app.Find("id:view3d-pane-1-label")
	var gotText string
	if lbl1 != nil {
		if len(lbl1.Children) > 0 {
			gotText = lbl1.Children[0].Text
		} else {
			gotText = lbl1.Text
		}
	}
	if gotText == "" || gotText == "Top · ortho" {
		t.Fatalf("expected localized ZH pane 1 label, got %q", gotText)
	}
}

func TestDropSelectedToGround3DOffCenterPivotOnTiltedRampAndTerrainCursorRay(t *testing.T) {
	// 1. Off-center geometry bounds (Min=[2,0,2], Max=[4,2,4] relative to origin (0,0,0)) dropped onto a 30 deg ramp with alignNormal=true.
	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		Name:            "OffCenterRamp",
		VirtualWidth:    640,
		VirtualHeight:   360,
		BackgroundColor: "#141824",
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "ramp",
						Mesh:   "box",
						X:      0,
						Y:      0,
						PosZ:   0,
						RotX:   float32(math.Pi / 6), // 30 deg tilt
						ScaleX: sceneformat.Float32(30),
						ScaleY: sceneformat.Float32(1),
						ScaleZ: sceneformat.Float32(30),
					},
					{ID: "offcenter", Mesh: "box", X: 0, Y: 10, PosZ: 0},
				},
			},
		},
	}
	ed, err := New(doc, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ed.SetViewMode(ViewMode3D)
	s3 := ed.scene3D()
	// Shift offcenter's built mesh vertices by (+3, +1, +3) so its local bounds are [2.5..3.5, 0.5..1.5, 2.5..3.5] (strongly off-center from pivot!).
	for _, dr := range s3.built.Drawables {
		if dr != nil && eDocMatches(ed, dr.Object, "offcenter") {
			for pi := range dr.Parts {
				for vi := range dr.Parts[pi].Mesh.Positions {
					dr.Parts[pi].Mesh.Positions[vi].X += 3
					dr.Parts[pi].Mesh.Positions[vi].Y += 1
					dr.Parts[pi].Mesh.Positions[vi].Z += 3
				}
			}
		}
	}
	// Recompute cached local geometry bounds for offcenter.
	delete(s3.bounds, "offcenter")

	ed.SelectObject("offcenter")
	if err := ed.DropSelectedToGround3D(true); err != nil {
		t.Fatalf("DropSelectedToGround3D(true): %v", err)
	}
	obj, _ := ed.FindResolvedObject("offcenter")
	corners := ed.ObjectCorners3D(obj)
	// Ramp plane normal for RotX=+30deg: (0, cos30, sin30); ramp top surface passes through (0, 0.5*cos30, 0.5*sin30) with distance +0.5 along normal from origin.
	hitN := [3]float64{0, math.Cos(math.Pi / 6), math.Sin(math.Pi / 6)}
	minSignedDist := math.Inf(1)
	for _, c := range corners {
		// Plane equation of ramp top face: dot(p, hitN) = 0.5.
		signedDist := dot64(vec64(c), hitN) - 0.5
		minSignedDist = min(minSignedDist, signedDist)
	}
	if !(minSignedDist >= -0.02) || !(minSignedDist <= 0.05) {
		t.Fatalf("off-center aligned drop lowest corner signed distance to tilted ramp = %v, want ~0 (no sinking)", minSignedDist)
	}

	// 2. nearestTargetSnap3D cursor raycast onto standalone open terrain hits the cursor ray point (not directly below camera origin).
	hm := world3d.NewHeightmap(33, 33, 1, 10)
	for i := range hm.Heights {
		hm.Heights[i] = 0.1 // 0.1 * heightScale(10) = 1.0
	}
	tdoc := &world3d.TerrainDoc{
		Version:     1,
		Name:        "Flat",
		Size:        &[2]int{33, 33},
		CellSize:    1,
		HeightScale: 10,
		Layers:      []world3d.TerrainLayerDoc{{Name: "grass"}},
	}
	if err := ed.OpenTerrain(tdoc, hm, nil); err != nil {
		t.Fatalf("OpenTerrain: %v", err)
	}
	ed.Camera3D = OrbitCamera3D{
		Target:   [3]float32{16, 1, 16},
		Yaw:      0,
		Pitch:    0.7,
		Distance: 25,
		FOV:      float32(math.Pi / 3),
		Near:     0.1,
		Far:      500,
	}
	// Exclude all scene objects so nearestTargetSnap3D falls back to raycasting e.terrain along the cursor ray.
	exclude := map[string]bool{"ramp": true, "offcenter": true}
	px, py, _, vis := ed.Camera3D.Project([3]float32{22, 1, 14}, 640, 360)
	if !vis {
		t.Fatal("terrain target point not visible")
	}
	pt, isSurf, ok := ed.nearestTargetSnap3D(exclude, px, py, 640, 360)
	if !ok || !isSurf {
		t.Fatalf("nearestTargetSnap3D terrain raycast = (%v, isSurf=%v, ok=%v), want surface hit", pt, isSurf, ok)
	}
	if !(math.Abs(pt[0]-22) <= 0.25) || !(math.Abs(pt[1]-1) <= 0.1) || !(math.Abs(pt[2]-14) <= 0.25) {
		t.Fatalf("terrain cursor ray hit = %v, want ~(22, 1, 14)", pt)
	}
}

func eDocMatches(ed *Editor, drObj, target string) bool {
	return ed.docObjectFor(drObj) == target
}
