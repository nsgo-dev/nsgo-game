package editor_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func objectWorldBounds2D(t *testing.T, ed *editor.Editor, id string) (minX, minY, maxX, maxY float64) {
	t.Helper()
	scene := ed.ActiveScene()
	if scene == nil {
		t.Fatal("ActiveScene is nil")
	}
	bo := scene.Object(id)
	if bo == nil || bo.Doc == nil {
		t.Fatalf("object %q not found in built scene", id)
	}
	var rx, ry, rw, rh float32
	if bo.Sprite != nil && bo.Sprite.Frame.Width > 0 && bo.Sprite.Frame.Height > 0 {
		rx, ry, rw, rh = -bo.Doc.OriginX, -bo.Doc.OriginY, bo.Sprite.Frame.Width, bo.Sprite.Frame.Height
	} else {
		rx, ry, rw, rh = -8, -8, 16, 16
	}
	corners := [4][2]float32{{rx, ry}, {rx + rw, ry}, {rx + rw, ry + rh}, {rx, ry + rh}}
	for i, c := range corners {
		wx := float64(bo.World.A)*float64(c[0]) + float64(bo.World.C)*float64(c[1]) + float64(bo.World.Tx)
		wy := float64(bo.World.B)*float64(c[0]) + float64(bo.World.D)*float64(c[1]) + float64(bo.World.Ty)
		if i == 0 {
			minX, maxX, minY, maxY = wx, wx, wy, wy
		} else {
			minX, maxX = min(minX, wx), max(maxX, wx)
			minY, maxY = min(minY, wy), max(maxY, wy)
		}
	}
	return minX, minY, maxX, maxY
}

func findMenuItemByLabel(items []desktop.MenuItem, label string) (desktop.MenuItem, bool) {
	for _, it := range items {
		if it.Label == label {
			return it, true
		}
		if len(it.Items) > 0 {
			if found, ok := findMenuItemByLabel(it.Items, label); ok {
				return found, true
			}
		}
	}
	return desktop.MenuItem{}, false
}

// --- 1. Rulers ---

func TestRulers2DWorldCoordinateAlignment(t *testing.T) {
	ed := newTestEditor(t)
	ed.SetCanvasSize(640, 360)
	ed.SetShowRulers(true)

	// Verify zoom-adaptive nice 1-2-5 intervals.
	for _, zoom := range []float32{0.05, 0.25, 0.5, 1, 2, 4, 10, 32} {
		major, minor := editor.RulerStep2D(zoom)
		if !(major > 0 && minor > 0) || !(minor <= major) {
			t.Fatalf("RulerStep2D(%v) = (%v, %v), want positive minor <= major", zoom, major, minor)
		}
		if px := major * float64(zoom); !(px >= 59.9) {
			t.Fatalf("RulerStep2D(%v) major=%v spans only %v px (< 60)", zoom, major, px)
		}
		// Check major is a 1, 2, or 5 times power of 10.
		norm := major / math.Pow(10, math.Floor(math.Log10(major)))
		if !(math.Abs(norm-1) <= 1e-6) && !(math.Abs(norm-2) <= 1e-6) && !(math.Abs(norm-5) <= 1e-6) {
			t.Fatalf("RulerStep2D(%v) major=%v not in 1-2-5 sequence (norm=%v)", zoom, major, norm)
		}
	}

	// Verify tick canvas positions align accurately with View2D world coordinates across zoom & pan.
	views := []editor.View2D{
		{X: 0, Y: 0, Zoom: 1},
		{X: 145, Y: -73, Zoom: 2.5},
		{X: -320, Y: 480, Zoom: 0.25},
		{X: 40, Y: 40, Zoom: 8},
	}
	for _, v := range views {
		if !ed.SetView2D(v) {
			t.Fatalf("SetView2D(%+v) failed", v)
		}
		topTicks := ed.RulerTicks2D(0)
		if len(topTicks) == 0 {
			t.Fatalf("no top ruler ticks for view %+v", v)
		}
		majorCount := 0
		for _, tk := range topTicks {
			wantX, _ := ed.WorldToCanvas(tk.World, v.Y)
			if !(math.Abs(float64(tk.Canvas-wantX)) <= 1e-2) {
				t.Fatalf("top tick world=%v canvas=%v, want WorldToCanvas.X=%v (view=%+v)", tk.World, tk.Canvas, wantX, v)
			}
			if tk.Major {
				majorCount++
				if tk.Label == "" {
					t.Fatalf("major top tick at world=%v missing label", tk.World)
				}
			}
		}
		if majorCount == 0 {
			t.Fatalf("no major top ticks for view %+v", v)
		}

		leftTicks := ed.RulerTicks2D(1)
		if len(leftTicks) == 0 {
			t.Fatalf("no left ruler ticks for view %+v", v)
		}
		for _, tk := range leftTicks {
			_, wantY := ed.WorldToCanvas(v.X, tk.World)
			if !(math.Abs(float64(tk.Canvas-wantY)) <= 1e-2) {
				t.Fatalf("left tick world=%v canvas=%v, want WorldToCanvas.Y=%v (view=%+v)", tk.World, tk.Canvas, wantY, v)
			}
		}
	}
}

func TestRulers2DCursorMarkerDrawingAndExtremeZoom(t *testing.T) {
	ed := newTestEditor(t)
	ed.SetCanvasSize(640, 360)

	countOps := func() (strokes, texts int) {
		var d core.Drawing
		ed.DrawViewport(&d, core.Size{Width: 640, Height: 360})
		for _, op := range d.Ops {
			switch op.Kind {
			case core.DrawStroke:
				strokes++
			case core.DrawFillText:
				texts++
			}
		}
		return strokes, texts
	}

	baseStrokes, baseTexts := countOps()
	ed.SetShowRulers(true)
	withRulersStrokes, withRulersTexts := countOps()
	if withRulersStrokes <= baseStrokes || withRulersTexts <= baseTexts {
		t.Fatalf("ShowRulers did not draw ruler ticks and labels: base=(%d,%d) withRulers=(%d,%d)",
			baseStrokes, baseTexts, withRulersStrokes, withRulersTexts)
	}

	// Cursor indicator marker tracks SetViewportPointer2D.
	if _, _, ok := ed.RulerCursor2D(); ok {
		t.Fatal("RulerCursor2D should be false before pointer enters viewport")
	}
	ed.SetViewportPointer2D(240, 150)
	cx, cy, ok := ed.RulerCursor2D()
	if !ok || cx != 240 || cy != 150 {
		t.Fatalf("RulerCursor2D = (%v, %v, %v), want (240, 150, true)", cx, cy, ok)
	}
	withCursorStrokes, _ := countOps()
	if withCursorStrokes <= withRulersStrokes {
		t.Fatalf("cursor marker did not emit ruler stroke ops (without=%d, with=%d)", withRulersStrokes, withCursorStrokes)
	}

	// Extreme zooms and non-finite inputs must not panic or hang.
	for _, z := range []float32{editor.MinView2DZoom, editor.MaxView2DZoom} {
		ed.SetView2D(editor.View2D{X: 1e5, Y: -1e5, Zoom: z})
		var d core.Drawing
		ed.DrawViewport(&d, core.Size{Width: 1600, Height: 900})
	}
	if maj, min := editor.RulerStep2D(float32(math.NaN())); !(maj > 0 && min > 0) {
		t.Fatalf("RulerStep2D(NaN) = (%v, %v), want positive fallback", maj, min)
	}
}

func TestRulers2DViewportChromeNoOverlap(t *testing.T) {
	for _, sz := range []struct {
		name string
		w, h core.Points
	}{
		{"compact-1120x680", 1120, 680},
		{"desktop-1440x900", 1440, 900},
	} {
		t.Run(sz.name, func(t *testing.T) {
			ed := newTestEditor(t)
			ed.SetShowRulers(true)
			ed.ShowToast(editor.Toast{ID: "ruler-check", Kind: editor.ToastInfo, Message: "Ruler layout check"})
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return editor.EditorView(cx, ed)
			}, nsgotest.Size(sz.w, sz.h), nsgotest.Environment(core.Environment{
				OS:     core.OSMacOS,
				Idiom:  core.IdiomDesktop,
				Dark:   true,
				Locale: "en-US",
			}))
			app.Settle()

			vp := app.Find("id:editor-viewport-container").Bounds()
			bar2D := app.Find("id:viewport-overlay-bar").Bounds()
			toast2D := app.Find("id:editor-toast").Bounds()
			legend := app.Find("id:viewport-overlay-legend").Bounds()
			rulerT := core.Points(editor.RulerThickness2D)

			if !(bar2D.Size.Height <= 44) {
				t.Fatalf("2D viewport-overlay-bar wrapped to height %v", bar2D.Size.Height)
			}
			if !(toast2D.Origin.Y+toast2D.Size.Height <= bar2D.Origin.Y) {
				t.Fatalf("2D toast %+v overlaps viewport-overlay-bar %+v", toast2D, bar2D)
			}
			if !(bar2D.Origin.X >= vp.Origin.X+rulerT) || !(bar2D.Origin.Y >= vp.Origin.Y+rulerT) {
				t.Fatalf("2D viewport-overlay-bar %+v overlaps rulers inside %+v", bar2D, vp)
			}
			if !(legend.Origin.X >= vp.Origin.X+rulerT) || !(legend.Origin.Y >= vp.Origin.Y+rulerT) {
				t.Fatalf("2D viewport-overlay-legend %+v overlaps 20pt rulers inside %+v", legend, vp)
			}
			if capNode := app.Find("id:viewport-camera-caption"); capNode != nil {
				cb := capNode.Bounds()
				if !(cb.Origin.X >= vp.Origin.X+rulerT) || !(cb.Origin.Y >= vp.Origin.Y+rulerT) {
					t.Fatalf("2D viewport-camera-caption %+v overlaps 20pt rulers inside %+v", cb, vp)
				}
			}
		})
	}
}

// --- 2. Draggable Guides ---

func TestGuides2DCreateDragDeleteAndRightClick(t *testing.T) {
	ed := newTestEditor(t)
	ed.SetShowRulers(true)
	app := mountEditor(t, ed)
	beforeYAML := saveYAML(t, ed)

	// Pull down from top ruler to create a horizontal guide at world Y = 100.
	_, targetCY := ed.WorldToCanvas(0, 100)
	startTop := pt(120, 8)
	if axis := ed.PickRuler2D(float32(startTop.X), float32(startTop.Y)); axis != editor.GuideHorizontal {
		t.Fatalf("PickRuler2D(top) = %v, want GuideHorizontal", axis)
	}
	app.DragAt("id:editor-viewport", startTop, pt(0, targetCY-8))

	g := ed.Guides2D()
	if len(g.Horizontal) != 1 || !near(g.Horizontal[0], 100, 1e-2) {
		t.Fatalf("horizontal guides after pulling from top ruler = %v, want [100]", g.Horizontal)
	}
	if ed.SceneDirty() || !bytes.Equal(saveYAML(t, ed), beforeYAML) {
		t.Fatal("creating a guide modified or dirtied scene YAML")
	}

	// Pull right from left ruler to create a vertical guide at world X = 120.
	targetCX, _ := ed.WorldToCanvas(120, 0)
	startLeft := pt(8, 120)
	if axis := ed.PickRuler2D(float32(startLeft.X), float32(startLeft.Y)); axis != editor.GuideVertical {
		t.Fatalf("PickRuler2D(left) = %v, want GuideVertical", axis)
	}
	app.DragAt("id:editor-viewport", startLeft, pt(targetCX-8, 0))

	g = ed.Guides2D()
	if len(g.Vertical) != 1 || !near(g.Vertical[0], 120, 1e-2) {
		t.Fatalf("vertical guides after pulling from left ruler = %v, want [120]", g.Vertical)
	}

	// Drag existing horizontal guide from world Y=100 to world Y=140.
	_, oldY := ed.WorldToCanvas(0, 100)
	_, newY := ed.WorldToCanvas(0, 140)
	app.DragAt("id:editor-viewport", pt(200, oldY), pt(0, newY-oldY))
	g = ed.Guides2D()
	if len(g.Horizontal) != 1 || !near(g.Horizontal[0], 140, 1e-2) {
		t.Fatalf("horizontal guides after moving = %v, want [140]", g.Horizontal)
	}

	// Drag existing horizontal guide back onto the top ruler to delete it.
	_, curY := ed.WorldToCanvas(0, 140)
	app.DragAt("id:editor-viewport", pt(200, curY), pt(0, 6-curY))
	if g := ed.Guides2D(); len(g.Horizontal) != 0 {
		t.Fatalf("dragging horizontal guide onto top ruler did not delete it: %v", g.Horizontal)
	}

	// Right-click on the vertical guide via HandleCanvasSecondaryPress deletes it.
	gxCanvas, _ := ed.WorldToCanvas(120, 0)
	if !ed.HandleCanvasSecondaryPress(gxCanvas, 150) {
		t.Fatal("HandleCanvasSecondaryPress on vertical guide returned false")
	}
	if g := ed.Guides2D(); len(g.Vertical) != 0 {
		t.Fatalf("right-click did not delete vertical guide: %v", g.Vertical)
	}
}

func TestGuides2DCancelOnPlaySaveTabAndEscape(t *testing.T) {
	ed, dir := openTestProject(t)
	ed.SetShowRulers(true)
	ed.AddGuide2D(editor.GuideHorizontal, 64)
	app := mountEditor(t, ed)

	startGuideMove := func() {
		_, gy := ed.WorldToCanvas(0, 64)
		app.Post(func() {
			if !ed.BeginGuideDrag2D(200, gy) {
				t.Error("BeginGuideDrag2D failed")
			}
			ed.UpdateGuideDrag2D(200, gy+40)
		})
		app.Settle()
		if !ed.GuideDragging2D() {
			t.Fatal("expected GuideDragging2D() == true")
		}
	}

	// 1. Escape cancels guide drag and keeps original guide coordinate.
	startGuideMove()
	app.Key("escape")
	if ed.GuideDragging2D() {
		t.Fatal("Escape did not cancel active guide drag")
	}
	if got := ed.Guides2D().Horizontal; len(got) != 1 || !near(got[0], 64, 1e-3) {
		t.Fatalf("guides after Escape = %v, want [64]", got)
	}

	// 2. Play cancels active guide drag.
	startGuideMove()
	app.Post(func() {
		if err := ed.Play(); err != nil {
			t.Errorf("Play: %v", err)
		}
	})
	app.Settle()
	if ed.GuideDragging2D() {
		t.Fatal("Play did not cancel active guide drag")
	}
	app.Post(func() { _ = ed.Stop() })
	app.Settle()

	// 3. Save cancels active guide drag.
	startGuideMove()
	app.Post(func() {
		if err := ed.Save(); err != nil {
			t.Errorf("Save: %v", err)
		}
	})
	app.Settle()
	if ed.GuideDragging2D() {
		t.Fatal("Save did not cancel active guide drag")
	}

	// 4. Tab switch cancels active guide drag.
	sceneYAML := saveYAML(t, ed)
	secondScene := filepath.Join(dir, "scenes", "second.yaml")
	if err := os.WriteFile(secondScene, sceneYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		if err := ed.OpenFile(secondScene); err != nil {
			t.Errorf("OpenFile second: %v", err)
		}
		if err := ed.SelectTab(0); err != nil {
			t.Errorf("SelectTab(0): %v", err)
		}
	})
	app.Settle()
	startGuideMove()
	app.Post(func() {
		if err := ed.SelectTab(1); err != nil {
			t.Errorf("SelectTab(1): %v", err)
		}
	})
	app.Settle()
	if ed.GuideDragging2D() {
		t.Fatal("SelectTab did not cancel active guide drag")
	}
	// Tab 0 still has its horizontal guide at 64, tab 1 has none.
	if len(ed.Guides2D().Horizontal) != 0 {
		t.Fatalf("tab 1 should have no guides, got %+v", ed.Guides2D())
	}
	app.Post(func() { _ = ed.SelectTab(0) })
	app.Settle()
	if got := ed.Guides2D().Horizontal; len(got) != 1 || !near(got[0], 64, 1e-3) {
		t.Fatalf("tab 0 lost guide after tab switch: %v", got)
	}
}

func TestGuides2DSnapObjectMoveAndScaleWithBypass(t *testing.T) {
	ed := newTestEditor(t)
	// Hero starts at (40, 40) with 16x16 sprite and origin (8,8), bounds [32,48] x [32,48].
	ed.AddGuide2D(editor.GuideVertical, 100)
	ed.AddGuide2D(editor.GuideHorizontal, 80)
	ed.SetView2D(editor.View2D{X: 70, Y: 60, Zoom: 2})
	ed.SetCanvasSize(640, 360)

	// Drag hero so its right edge is within 2 world units (4 canvas px < 6px tolerance) of vertical guide X=100,
	// and its center Y is within 1.5 world units (3 canvas px) of horizontal guide Y=80.
	// Target right edge = 100 => hero.X = 92; target center Y = 80 => hero.Y = 80.
	hx, hy := ed.WorldToCanvas(40, 40)
	if h := ed.BeginDrag2D(hx, hy); h == editor.Handle2DNone {
		t.Fatal("BeginDrag2D failed")
	}
	dx, dy := ed.WorldToCanvas(90, 78.5)
	ed.UpdateDrag2D(dx, dy, false)
	lines := ed.ActiveSnapLines2D()
	if len(lines) < 2 {
		t.Fatalf("expected 2 guide snap lines during drag, got %+v", lines)
	}
	ed.EndDrag2D()
	if len(ed.ActiveSnapLines2D()) != 0 {
		t.Fatal("ActiveSnapLines2D not cleared after EndDrag2D")
	}
	hero, _, _ := ed.FindObject("hero")
	if !near(hero.X, 92, 1e-3) || !near(hero.Y, 80, 1e-3) {
		t.Fatalf("hero after guide snap = (%v, %v), want (92, 80)", hero.X, hero.Y)
	}

	// Modifier bypass (SetSnapInvert(true)) suppresses guide snapping.
	ed.MoveObject("hero", 40, 40)
	hx, hy = ed.WorldToCanvas(40, 40)
	ed.BeginDrag2D(hx, hy)
	ed.SetSnapInvert(true)
	dx, dy = ed.WorldToCanvas(90, 78.5)
	ed.UpdateDrag2D(dx, dy, false)
	ed.SetSnapInvert(false)
	if len(ed.ActiveSnapLines2D()) != 0 {
		t.Fatalf("modifier bypass should emit no snap lines, got %+v", ed.ActiveSnapLines2D())
	}
	ed.EndDrag2D()
	hero, _, _ = ed.FindObject("hero")
	// Note: with SnapToGrid off and SetSnapInvert(true), grid snap temporarily activates to 8-pt grid (88, 80);
	// verify it did NOT snap hero's right edge to guide X=100 (which would be hero.X = 92).
	if near(hero.X, 92, 1e-2) {
		t.Fatalf("modifier bypass still snapped hero right edge to guide X=100 (hero.X=%v)", hero.X)
	}

	// Scale drag snaps right edge of hero to vertical guide X=100.
	ed.MoveObject("hero", 60, 60)
	ed.SelectObject("hero")
	ed.SetView2D(editor.View2D{X: 80, Y: 60, Zoom: 4})
	// Hero right edge is at 68 (origin 60, half-width 8). Drag right edge near X=100 (say 99.2 -> within 6/4 = 1.5 world units).
	ex, ey := ed.WorldToCanvas(68, 60)
	if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleE {
		t.Fatalf("BeginDrag2D on right scale handle = %v, want Scale E", h)
	}
	tx, ty := ed.WorldToCanvas(99.2, 60)
	ed.UpdateDrag2D(tx, ty, false)
	ed.EndDrag2D()
	_, _, maxX, _ := objectWorldBounds2D(t, ed, "hero")
	if !near(float32(maxX), 100, 1e-2) {
		t.Fatalf("scale drag snapped right edge to %v, want 100", maxX)
	}
}

func TestGuides2DPersistenceAndNonFiniteRejection(t *testing.T) {
	ed, dir := openTestProject(t)
	sceneBefore := saveYAML(t, ed)

	ed.SetShowRulers(true)
	ed.SetSmartSnap(true)
	ed.AddGuide2D(editor.GuideHorizontal, 120)
	ed.AddGuide2D(editor.GuideHorizontal, 24)
	ed.AddGuide2D(editor.GuideVertical, 88.5)
	// Reject non-finite AddGuide2D / SetGuide2D.
	if idx := ed.AddGuide2D(editor.GuideHorizontal, float32(math.NaN())); idx != -1 {
		t.Fatalf("AddGuide2D(NaN) = %d, want -1", idx)
	}
	if idx := ed.AddGuide2D(editor.GuideVertical, float32(math.Inf(1))); idx != -1 {
		t.Fatalf("AddGuide2D(+Inf) = %d, want -1", idx)
	}
	if ed.SetGuide2D(editor.GuideHorizontal, 0, float32(math.Inf(-1))) {
		t.Fatal("SetGuide2D(-Inf) returned true")
	}

	if ed.SceneDirty() || !bytes.Equal(saveYAML(t, ed), sceneBefore) {
		t.Fatal("guides/rulers/smartSnap dirtied or altered scene YAML")
	}

	// Verify .game/editor.yaml contains guides2D, showRulers, and smartSnap.
	statePath := filepath.Join(dir, filepath.FromSlash(editor.ViewStateFile))
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read %s: %v", statePath, err)
	}
	txt := string(data)
	for _, want := range []string{"guides2D:", "horizontal: [24, 120]", "vertical: [88.5]", "showRulers: true", "smartSnap: true"} {
		if !strings.Contains(txt, want) {
			t.Fatalf(".game/editor.yaml missing %q:\n%s", want, txt)
		}
	}

	// Reopen project in a fresh Editor and verify guides + ShowRulers + SmartSnap restored.
	again, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.WaitForProblems)
	if err := again.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if !again.ShowRulers || !again.SmartSnap {
		t.Fatalf("reopened snap settings = %+v, want ShowRulers=true SmartSnap=true", again.SnapSettings())
	}
	gotGuides := again.Guides2D()
	if len(gotGuides.Horizontal) != 2 || gotGuides.Horizontal[0] != 24 || gotGuides.Horizontal[1] != 120 {
		t.Fatalf("restored horizontal guides = %v, want [24 120]", gotGuides.Horizontal)
	}
	if len(gotGuides.Vertical) != 1 || gotGuides.Vertical[0] != 88.5 {
		t.Fatalf("restored vertical guides = %v, want [88.5]", gotGuides.Vertical)
	}

	// OpenDemo resets guides and snap preferences cleanly.
	if err := again.OpenDemo(); err != nil {
		t.Fatal(err)
	}
	if g := again.Guides2D(); len(g.Horizontal) != 0 || len(g.Vertical) != 0 {
		t.Fatalf("OpenDemo left stale guides: %+v", g)
	}
	if again.ShowRulers || again.SmartSnap {
		t.Fatalf("OpenDemo left stale snap flags: %+v", again.SnapSettings())
	}

	// Reject NaN / +Inf / -Inf in .game/editor.yaml on load (both OpenProject and OpenScene).
	mainScenePath := ed.ScenePath
	for _, bad := range []string{".nan", ".inf", "-.inf"} {
		corrupt := "version: 1\nscenes:\n  - path: " + mainScenePath + "\n    camera3D:\n      target: [0, 0, 0]\n      yaw: 0\n      pitch: 0\n      distance: 10\n      fov: 60\n      near: 0.1\n      far: 100\n    guides2D:\n      horizontal: [" + bad + "]\n"
		if err := os.WriteFile(statePath, []byte(corrupt), 0o644); err != nil {
			t.Fatal(err)
		}
		edBad, err := editor.New(nil, testResolver())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(edBad.WaitForProblems)
		if err := edBad.OpenProject(dir); err != nil {
			t.Fatalf("OpenProject with corrupt guide (%s) returned error: %v", bad, err)
		}
		if g := edBad.Guides2D(); len(g.Horizontal) != 0 || len(g.Vertical) != 0 {
			t.Fatalf("corrupt guide (%s) was not rejected: %+v", bad, g)
		}
		if err := edBad.OpenScene(mainScenePath); err != nil {
			t.Fatalf("OpenScene with corrupt guide (%s): %v", bad, err)
		}
		if g := edBad.Guides2D(); len(g.Horizontal) != 0 || len(g.Vertical) != 0 {
			t.Fatalf("corrupt guide (%s) was not rejected on OpenScene: %+v", bad, g)
		}
	}
	// Also test vertical non-finite rejection.
	corruptV := "version: 1\nscenes:\n  - path: " + mainScenePath + "\n    camera3D:\n      target: [0, 0, 0]\n      yaw: 0\n      pitch: 0\n      distance: 10\n      fov: 60\n      near: 0.1\n      far: 100\n    guides2D:\n      vertical: [.nan]\n"
	if err := os.WriteFile(statePath, []byte(corruptV), 0o644); err != nil {
		t.Fatal(err)
	}
	edBadV, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(edBadV.WaitForProblems)
	if err := edBadV.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject with corrupt vertical guide: %v", err)
	}
	if g := edBadV.Guides2D(); len(g.Horizontal) != 0 || len(g.Vertical) != 0 {
		t.Fatalf("corrupt vertical guide was not rejected: %+v", g)
	}
}

// --- 3. Smart Sibling Snapping ---

func TestSmartSnap2DMoveEdgesCentersAndFiltering(t *testing.T) {
	ed := newTestEditor(t)
	// Hero is on "actors" at (40, 40), bounds [32, 48] x [32, 48].
	// Add a visible sibling "target" at (100, 120) -> bounds [92, 108] x [112, 128].
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "target", X: 100, Y: 120, OriginX: 8, OriginY: 8,
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
	}); err != nil {
		t.Fatal(err)
	}
	// Add a hidden sibling at (70, 70) -> must be ignored.
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "hidden_sib", X: 70, Y: 70, OriginX: 8, OriginY: 8,
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
	}); err != nil {
		t.Fatal(err)
	}
	ed.SetObjectHidden("hidden_sib", true)
	// Add a doc-invisible sibling at (75, 75) -> must be ignored.
	visFalse := false
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "invis_sib", X: 75, Y: 75, Visible: &visFalse, OriginX: 8, OriginY: 8,
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
	}); err != nil {
		t.Fatal(err)
	}
	// Add an object on a DIFFERENT layer ("floor") at (60, 60) -> must be ignored.
	if _, err := ed.PlaceObject("floor", sceneformat.ObjectDoc{
		ID: "other_layer", X: 60, Y: 60,
	}); err != nil {
		t.Fatal(err)
	}
	// Add a child under hero -> must NOT snap hero to its own descendant!
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "hero_child", X: 4, Y: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.ReparentObject("hero_child", "hero", 0); err != nil {
		t.Fatal(err)
	}

	ed.SetSmartSnap(true)
	ed.SetView2D(editor.View2D{X: 80, Y: 80, Zoom: 2})
	ed.SetCanvasSize(640, 360)

	// 1. Snap hero's left edge (hero.X - 8) to target's right edge (108) -> hero.X = 116,
	//    and hero's centerY to target's centerY (120) -> hero.Y = 120.
	ed.SelectObject("hero")
	hx, hy := ed.WorldToCanvas(40, 40)
	if h := ed.BeginDrag2D(hx, hy); h == editor.Handle2DNone {
		t.Fatal("BeginDrag2D failed")
	}
	// Drag to (115, 119): left edge = 107 (within 1 world unit of 108), centerY = 119 (within 1 of 120).
	nx, ny := ed.WorldToCanvas(115, 119)
	ed.UpdateDrag2D(nx, ny, false)
	lines := ed.ActiveSnapLines2D()
	if len(lines) != 2 {
		t.Fatalf("expected 2 smart snap lines (X & Y), got %+v", lines)
	}
	for _, ln := range lines {
		if ln.FromGuide || ln.TargetID != "target" {
			t.Fatalf("unexpected snap line metadata: %+v", ln)
		}
	}
	// Verify DrawViewport renders snap lines cleanly.
	var draw core.Drawing
	ed.DrawViewport(&draw, core.Size{Width: 640, Height: 360})

	ed.EndDrag2D()
	if len(ed.ActiveSnapLines2D()) != 0 {
		t.Fatal("smart snap lines not cleared after EndDrag2D")
	}
	hero, _, _ := ed.FindObject("hero")
	if !near(hero.X, 116, 1e-3) || !near(hero.Y, 120, 1e-3) {
		t.Fatalf("smart-snapped hero = (%v, %v), want (116, 120)", hero.X, hero.Y)
	}

	// 2. Hidden sibling (70,70), doc-invisible (75,75), and other-layer (60,60) must NOT snap.
	for _, probe := range [][2]float32{{69, 69}, {74, 74}, {59, 59}} {
		ed.MoveObject("hero", 40, 40)
		hx, hy = ed.WorldToCanvas(40, 40)
		ed.BeginDrag2D(hx, hy)
		px, py := ed.WorldToCanvas(probe[0], probe[1])
		ed.UpdateDrag2D(px, py, false)
		if got := ed.ActiveSnapLines2D(); len(got) != 0 {
			t.Fatalf("smart snap erroneously matched excluded/hidden/other-layer object at %v: %+v", probe, got)
		}
		ed.CancelDrag2D()
	}

	// 3. CancelDrag2D clears snap lines and restores pre-drag transform.
	ed.MoveObject("hero", 40, 40)
	hx, hy = ed.WorldToCanvas(40, 40)
	ed.BeginDrag2D(hx, hy)
	nx, ny = ed.WorldToCanvas(99, 119)
	ed.UpdateDrag2D(nx, ny, false)
	if len(ed.ActiveSnapLines2D()) == 0 {
		t.Fatal("expected active snap lines before CancelDrag2D")
	}
	ed.CancelDrag2D()
	if len(ed.ActiveSnapLines2D()) != 0 {
		t.Fatal("CancelDrag2D did not clear ActiveSnapLines2D")
	}
	hero, _, _ = ed.FindObject("hero")
	if !near(hero.X, 40, 1e-3) || !near(hero.Y, 40, 1e-3) {
		t.Fatalf("CancelDrag2D left hero at (%v, %v), want (40, 40)", hero.X, hero.Y)
	}
}

func TestSmartSnap2DParentedChildAndScale(t *testing.T) {
	ed := newTestEditor(t)
	// Create a rotated & scaled parent at (100, 100), scale (2, 2), rotation 90°.
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "parent", X: 100, Y: 100, Rotation: float32(math.Pi / 2),
		ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "child", X: 10, Y: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.ReparentObject("child", "parent", 0); err != nil {
		t.Fatal(err)
	}
	// Set child's local coordinates under parent explicitly (ReparentObject preserves world position).
	if err := ed.MoveObject("child", 10, 0); err != nil {
		t.Fatal(err)
	}
	// Sibling at world (200, 120) -> centerX=200, centerY=120.
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "ref", X: 200, Y: 120,
	}); err != nil {
		t.Fatal(err)
	}

	ed.SetSmartSnap(true)
	ed.SetView2D(editor.View2D{X: 150, Y: 120, Zoom: 2})
	ed.SetCanvasSize(640, 360)

	// Child starts at world (100, 120) because parent rotated 90° and scaled 2x maps local (10, 0) -> (0, 20) + (100, 100) = (100, 120).
	ed.SelectObject("child")
	cx, cy := ed.WorldToCanvas(100, 120)
	if h := ed.BeginDrag2D(cx, cy); h == editor.Handle2DNone {
		t.Fatal("BeginDrag2D on parented child failed")
	}
	// Drag child close to world (199, 120) -> should snap centerX to 200 and centerY to 120!
	tx, ty := ed.WorldToCanvas(199, 120)
	ed.UpdateDrag2D(tx, ty, false)
	ed.EndDrag2D()

	minX, minY, maxX, maxY := objectWorldBounds2D(t, ed, "child")
	gotCX := (minX + maxX) * 0.5
	gotCY := (minY + maxY) * 0.5
	if !near(float32(gotCX), 200, 1e-2) || !near(float32(gotCY), 120, 1e-2) {
		t.Fatalf("parented child snapped world center = (%v, %v), want (200, 120)", gotCX, gotCY)
	}

	// Scale drag on hero snaps right edge to ref's left edge (192).
	ed.MoveObject("hero", 160, 120)
	ed.SelectObject("hero")
	ed.SetView2D(editor.View2D{X: 180, Y: 120, Zoom: 4})
	ex, ey := ed.WorldToCanvas(168, 120)
	if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleE {
		t.Fatalf("BeginDrag2D on scale E = %v", h)
	}
	sx, sy := ed.WorldToCanvas(191.2, 120)
	ed.UpdateDrag2D(sx, sy, false)
	ed.EndDrag2D()
	_, _, heroMaxX, _ := objectWorldBounds2D(t, ed, "hero")
	if !near(float32(heroMaxX), 192, 1e-2) {
		t.Fatalf("smart-snapped scale right edge = %v, want 192", heroMaxX)
	}

	// Multi-selection move snaps combined bounds to visible sibling while preserving relative offset.
	if err := ed.ScaleObject("hero", 1, 1); err != nil {
		t.Fatal(err)
	}
	ed.MoveObject("hero", 40, 40)
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "mate", X: 60, Y: 40, OriginX: 8, OriginY: 8,
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
	}); err != nil {
		t.Fatal(err)
	}
	// Combined selection bounds: X in [32, 68], Y in [32, 48].
	// ref is at (200, 120), left edge = 192, top = 112.
	// Move selection by (+123, +79) -> right edge 191 (snaps to 192 -> deltaX=+124), top 111 (snaps to 112 -> deltaY=+80).
	ed.SelectObjects([]string{"hero", "mate"})
	ed.SetView2D(editor.View2D{X: 120, Y: 80, Zoom: 2})
	hx, hy := ed.WorldToCanvas(40, 40)
	if h := ed.BeginDrag2D(hx, hy); h == editor.Handle2DNone {
		t.Fatal("BeginDrag2D multi failed")
	}
	dx, dy := ed.WorldToCanvas(163, 119)
	ed.UpdateDrag2D(dx, dy, false)
	ed.EndDrag2D()
	hero, _, _ := ed.FindObject("hero")
	mate, _, _ := ed.FindObject("mate")
	if !near(hero.X, 164, 1e-2) || !near(hero.Y, 120, 1e-2) || !near(mate.X, 184, 1e-2) || !near(mate.Y, 120, 1e-2) {
		t.Fatalf("multi-selection smart snap left hero=(%v,%v) mate=(%v,%v), want (164,120) and (184,120)",
			hero.X, hero.Y, mate.X, mate.Y)
	}
}

// --- 4. Multi-Selection Align & Distribute ---

func TestAlignObjects2DAllModesAndSingleUndo(t *testing.T) {
	setup := func(t *testing.T) *editor.Editor {
		t.Helper()
		ed := newTestEditor(t)
		// hero at (40, 40) bounds [32,48] x [32,48] (16x16)
		// boxB at (100, 70) scale (2, 1) -> bounds [84,116] x [62,78] (32x16)
		// boxC at (70, 130) scale (1, 3) -> bounds [62,78] x [106,154] (16x48)
		if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
			ID: "boxB", X: 100, Y: 70, OriginX: 8, OriginY: 8,
			ScaleX: sceneformat.Float32(2),
			Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
			ID: "boxC", X: 70, Y: 130, OriginX: 8, OriginY: 8,
			ScaleY: sceneformat.Float32(3),
			Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		}); err != nil {
			t.Fatal(err)
		}
		ed.History.Clear()
		ed.SelectObjects([]string{"hero", "boxB", "boxC"})
		return ed
	}

	// Selection union bounds: X in [32, 116] (center 74), Y in [32, 154] (center 93).
	cases := []struct {
		mode  editor.AlignMode2D
		check func(t *testing.T, ed *editor.Editor, id string)
	}{
		{editor.AlignLeft, func(t *testing.T, ed *editor.Editor, id string) {
			minX, _, _, _ := objectWorldBounds2D(t, ed, id)
			if !near(float32(minX), 32, 1e-3) {
				t.Fatalf("%s minX = %v, want 32", id, minX)
			}
		}},
		{editor.AlignCenterX, func(t *testing.T, ed *editor.Editor, id string) {
			minX, _, maxX, _ := objectWorldBounds2D(t, ed, id)
			if !near(float32((minX+maxX)*0.5), 74, 1e-3) {
				t.Fatalf("%s centerX = %v, want 74", id, (minX+maxX)*0.5)
			}
		}},
		{editor.AlignRight, func(t *testing.T, ed *editor.Editor, id string) {
			_, _, maxX, _ := objectWorldBounds2D(t, ed, id)
			if !near(float32(maxX), 116, 1e-3) {
				t.Fatalf("%s maxX = %v, want 116", id, maxX)
			}
		}},
		{editor.AlignTop, func(t *testing.T, ed *editor.Editor, id string) {
			_, minY, _, _ := objectWorldBounds2D(t, ed, id)
			if !near(float32(minY), 32, 1e-3) {
				t.Fatalf("%s minY = %v, want 32", id, minY)
			}
		}},
		{editor.AlignCenterY, func(t *testing.T, ed *editor.Editor, id string) {
			_, minY, _, maxY := objectWorldBounds2D(t, ed, id)
			if !near(float32((minY+maxY)*0.5), 93, 1e-3) {
				t.Fatalf("%s centerY = %v, want 93", id, (minY+maxY)*0.5)
			}
		}},
		{editor.AlignBottom, func(t *testing.T, ed *editor.Editor, id string) {
			_, _, _, maxY := objectWorldBounds2D(t, ed, id)
			if !near(float32(maxY), 154, 1e-3) {
				t.Fatalf("%s maxY = %v, want 154", id, maxY)
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.mode.String(), func(t *testing.T) {
			ed := setup(t)
			before := saveYAML(t, ed)
			if err := ed.AlignObjects2D(tc.mode); err != nil {
				t.Fatalf("AlignObjects2D(%v): %v", tc.mode, err)
			}
			for _, id := range []string{"hero", "boxB", "boxC"} {
				tc.check(t, ed, id)
			}
			if ed.History.Len() != 1 {
				t.Fatalf("History.Len() = %d, want 1 atomic step", ed.History.Len())
			}
			after := saveYAML(t, ed)
			if !ed.Undo() {
				t.Fatal("Undo returned false")
			}
			if got := saveYAML(t, ed); !bytes.Equal(got, before) {
				t.Fatalf("Undo did not restore exact YAML")
			}
			if !ed.Redo() {
				t.Fatal("Redo returned false")
			}
			if got := saveYAML(t, ed); !bytes.Equal(got, after) {
				t.Fatalf("Redo did not restore aligned YAML")
			}
		})
	}

	// < 2 objects is a clean no-op with 0 history steps.
	ed1 := setup(t)
	ed1.SelectObject("hero")
	if err := ed1.AlignObjects2D(editor.AlignLeft); err != nil {
		t.Fatalf("AlignObjects2D(<2): %v", err)
	}
	if ed1.History.Len() != 0 {
		t.Fatalf("AlignObjects2D(<2) recorded %d history steps, want 0", ed1.History.Len())
	}
}

func TestAlignObjects2DParentedRotatedAndSkipsLockedOrDescendant(t *testing.T) {
	ed := newTestEditor(t)
	// Parent at (100, 50) rotated 45° with a child at local (20, 0).
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "rotParent", X: 100, Y: 50, Rotation: float32(math.Pi / 4),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "rotChild", X: 20, Y: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.ReparentObject("rotChild", "rotParent", 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.MoveObject("rotChild", 20, 0); err != nil {
		t.Fatal(err)
	}
	// Locked object at X=200 must be skipped completely.
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "lockedObj", X: 200, Y: 50,
	}); err != nil {
		t.Fatal(err)
	}
	ed.SetObjectLocked("lockedObj", true)
	ed.History.Clear()

	// Select hero, rotParent, rotChild (descendant of selected rotParent), and lockedObj.
	ed.SelectObjects([]string{"hero", "rotParent", "rotChild", "lockedObj"})
	if err := ed.AlignObjects2D(editor.AlignLeft); err != nil {
		t.Fatalf("AlignObjects2D: %v", err)
	}

	// hero (minX=32) and rotParent (whose rotated 16x16 box now has minX=32) align cleanly;
	// rotChild kept its exact local offset (20, 0) without being double-moved!
	// lockedObj stayed at X=200 untouched!
	heroMinX, _, _, _ := objectWorldBounds2D(t, ed, "hero")
	rotMinX, _, _, _ := objectWorldBounds2D(t, ed, "rotParent")
	if !near(float32(heroMinX), 32, 1e-2) || !near(float32(rotMinX), 32, 1e-2) {
		t.Fatalf("aligned minX: hero=%v rotParent=%v, want 32", heroMinX, rotMinX)
	}
	child, _, _ := ed.FindObject("rotChild")
	if !near(child.X, 20, 1e-4) || !near(child.Y, 0, 1e-4) {
		t.Fatalf("descendant rotChild local pos changed to (%v, %v), want (20, 0)", child.X, child.Y)
	}
	locked, _, _ := ed.FindObject("lockedObj")
	if locked.X != 200 {
		t.Fatalf("lockedObj moved to X=%v, want 200", locked.X)
	}
}

func TestDistributeObjects2DHorizontalVerticalAndUndo(t *testing.T) {
	ed := newTestEditor(t)
	// Place 3 objects with different widths along X (and Y):
	// a: X=10 (width 16 => [2, 18])
	// b: X=30, scaleX=2 (width 32 => [14, 46])
	// c: X=110 (width 16 => [102, 118])
	// Total span = 118 - 2 = 116; sum widths = 16 + 32 + 16 = 64; gap = (116 - 64)/2 = 26.
	// Expected bounds after horizontal distribute:
	//   a: [2, 18] (unchanged)
	//   b: [18 + 26, 18 + 26 + 32] = [44, 76]
	//   c: [102, 118] (gap 102 - 76 = 26, unchanged)
	ed.MoveObject("hero", 10, 20)
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "mid", X: 30, Y: 40, OriginX: 8, OriginY: 8,
		ScaleX: sceneformat.Float32(2),
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "far", X: 110, Y: 140, OriginX: 8, OriginY: 8,
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
	}); err != nil {
		t.Fatal(err)
	}
	ed.History.Clear()

	// < 3 selected objects is a clean no-op.
	ed.SelectObjects([]string{"hero", "mid"})
	if err := ed.DistributeObjects2D(editor.DistributeHorizontal); err != nil {
		t.Fatalf("DistributeObjects2D(<3): %v", err)
	}
	if ed.History.Len() != 0 {
		t.Fatalf("DistributeObjects2D(<3) recorded %d steps, want 0", ed.History.Len())
	}

	// Horizontal distribute with 3 objects (intentionally selected out of sorted order).
	ed.SelectObjects([]string{"far", "hero", "mid"})
	beforeH := saveYAML(t, ed)
	if err := ed.DistributeObjects2D(editor.DistributeHorizontal); err != nil {
		t.Fatalf("DistributeObjects2D(Horizontal): %v", err)
	}
	aMinX, _, aMaxX, _ := objectWorldBounds2D(t, ed, "hero")
	bMinX, _, bMaxX, _ := objectWorldBounds2D(t, ed, "mid")
	cMinX, _, cMaxX, _ := objectWorldBounds2D(t, ed, "far")
	if !near(float32(aMinX), 2, 1e-2) || !near(float32(bMinX), 44, 1e-2) || !near(float32(bMaxX), 76, 1e-2) || !near(float32(cMaxX), 118, 1e-2) {
		t.Fatalf("horizontal bounds = a[%v,%v] b[%v,%v] c[%v,%v], want a[2,18] b[44,76] c[102,118]",
			aMinX, aMaxX, bMinX, bMaxX, cMinX, cMaxX)
	}
	gap1 := bMinX - aMaxX
	gap2 := cMinX - bMaxX
	if !near(float32(gap1), float32(gap2), 1e-2) {
		t.Fatalf("unequal horizontal gaps: gap1=%v gap2=%v", gap1, gap2)
	}
	if ed.History.Len() != 1 {
		t.Fatalf("History.Len() = %d, want 1", ed.History.Len())
	}
	afterH := saveYAML(t, ed)
	ed.Undo()
	if !bytes.Equal(saveYAML(t, ed), beforeH) {
		t.Fatal("Undo did not restore pre-distribute YAML")
	}
	ed.Redo()
	if !bytes.Equal(saveYAML(t, ed), afterH) {
		t.Fatal("Redo did not restore distributed YAML")
	}

	// Vertical distribute with 3 equal-height objects: Y = 20, 40, 140 -> mid moves to Y = 80.
	ed.History.Clear()
	if err := ed.DistributeObjects2D(editor.DistributeVertical); err != nil {
		t.Fatalf("DistributeObjects2D(Vertical): %v", err)
	}
	mid, _, _ := ed.FindObject("mid")
	if !near(mid.Y, 80, 1e-2) {
		t.Fatalf("vertically distributed mid.Y = %v, want 80", mid.Y)
	}
	if ed.History.Len() != 1 {
		t.Fatalf("vertical distribute History.Len() = %d, want 1", ed.History.Len())
	}
}

func TestRulersGuidesAlignCommandsMenusAndPopover(t *testing.T) {
	ed := newTestEditor(t)
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{ID: "p2", X: 80, Y: 90}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{ID: "p3", X: 140, Y: 120}); err != nil {
		t.Fatal(err)
	}
	ed.SelectObjects([]string{"hero", "p2", "p3"})

	// Commands toggle ShowRulers & SmartSnap and clear guides.
	if err := ed.ExecuteCommand(editor.CmdToggleShowRulers); err != nil {
		t.Fatalf("CmdToggleShowRulers: %v", err)
	}
	if !ed.ShowRulers {
		t.Fatal("CmdToggleShowRulers did not enable ShowRulers")
	}
	if err := ed.ExecuteCommand(editor.CmdToggleSmartSnap); err != nil {
		t.Fatalf("CmdToggleSmartSnap: %v", err)
	}
	if !ed.SmartSnap {
		t.Fatal("CmdToggleSmartSnap did not enable SmartSnap")
	}
	ed.AddGuide2D(editor.GuideHorizontal, 50)
	if err := ed.ExecuteCommand(editor.CmdClearGuides2D); err != nil {
		t.Fatalf("CmdClearGuides2D: %v", err)
	}
	if len(ed.Guides2D().Horizontal) != 0 {
		t.Fatal("CmdClearGuides2D did not clear guides")
	}

	// Execute all 6 Align + 2 Distribute commands via registry.
	for _, cmdID := range []string{
		editor.CmdAlignLeft2D,
		editor.CmdAlignCenterX2D,
		editor.CmdAlignRight2D,
		editor.CmdAlignTop2D,
		editor.CmdAlignCenterY2D,
		editor.CmdAlignBottom2D,
		editor.CmdDistributeHorizontal2D,
		editor.CmdDistributeVertical2D,
	} {
		if err := ed.ExecuteCommand(cmdID); err != nil {
			t.Fatalf("ExecuteCommand(%q): %v", cmdID, err)
		}
	}

	// Check menu bar contains the new items in both English and Chinese.
	menuEN := ed.ApplicationMenu()
	for _, lbl := range []string{"Show 2D Rulers", "Smart Snap (2D)", "Clear 2D Guides", "Align & Distribute", "Align Left", "Distribute Horizontally"} {
		if _, ok := findMenuItemByLabel(menuEN, lbl); !ok {
			t.Errorf("English ApplicationMenu missing %q", lbl)
		}
	}
	ed.SetLanguage(editor.LanguageChinese)
	menuZH := ed.ApplicationMenu()
	for _, lbl := range []string{"显示 2D 标尺", "智能吸附（2D）", "清除 2D 参考线", "对齐与分布", "左对齐", "水平均匀分布"} {
		if _, ok := findMenuItemByLabel(menuZH, lbl); !ok {
			t.Errorf("Chinese ApplicationMenu missing %q", lbl)
		}
	}
	ed.SetLanguage(editor.LanguageEnglish)

	// Popover checkboxes toggle ShowRulers and SmartSnap cleanly.
	ed.SetShowRulers(false)
	ed.SetSmartSnap(false)
	app := mountEditor(t, ed)
	app.Press("id:view-snap-settings")
	app.Settle()
	app.Press("id:snap-show-rulers")
	app.Press("id:snap-smart-toggle")
	if !ed.ShowRulers || !ed.SmartSnap {
		t.Fatalf("snap popover checkboxes did not toggle ShowRulers=%v SmartSnap=%v", ed.ShowRulers, ed.SmartSnap)
	}
}

// --- 5. Adversarial Regression Tests ---

func TestRulers2DCornerDragAndContextMenuBlocked(t *testing.T) {
	ed := newTestEditor(t)
	ed.SetShowRulers(true)
	app := mountEditor(t, ed)

	// Position hero directly behind the [0..20, 0..20] ruler corner square AND top ruler strip.
	cw, ch := ed.CanvasSize()
	// Canvas point (8, 8) maps to world (v.X + (8 - cw/2), v.Y + (8 - ch/2)) at zoom=1.
	// Place hero at world (40, 40) and pan View2D so world (40, 40) lands at canvas (8, 8).
	ed.SetView2D(editor.View2D{X: 40 + (cw/2 - 8), Y: 40 + (ch/2 - 8), Zoom: 1})
	hx, hy := ed.WorldToCanvas(40, 40)
	if !near(hx, 8, 0.5) || !near(hy, 8, 0.5) {
		t.Fatalf("setup hero canvas = (%v, %v), want (8, 8)", hx, hy)
	}
	ed.ClearSelection()

	// Drag starting inside the [0..20, 0..20] corner square must NOT drag hero, start marquee, or create a guide.
	app.DragAt("id:editor-viewport", pt(8, 8), pt(120, 120))
	hero, _, _ := ed.FindObject("hero")
	if !near(hero.X, 40, 1e-3) || !near(hero.Y, 40, 1e-3) {
		t.Fatalf("dragging from ruler corner moved hero to (%v, %v), want (40, 40)", hero.X, hero.Y)
	}
	if ed.SelectionCount() != 0 {
		t.Fatalf("dragging from ruler corner leaked into marquee/selection: %v", ed.SelectedIDs())
	}
	if g := ed.Guides2D(); len(g.Horizontal) != 0 || len(g.Vertical) != 0 {
		t.Fatalf("dragging from ruler corner created guides: %+v", g)
	}

	// Move hero behind the top ruler strip at canvas (100, 8) and verify Control-click & right-click context menu are blocked.
	ed.SetView2D(editor.View2D{X: 40 + (cw/2 - 100), Y: 40 + (ch/2 - 8), Zoom: 1})
	app.KeyDown("ctrl")
	app.MouseDownAt("id:editor-viewport-frame", pt(100, 8), core.MouseButtonLeft)
	app.MouseUpAt("id:editor-viewport-frame", pt(100, 8), core.MouseButtonLeft)
	app.KeyUp("ctrl")
	app.Settle()
	if ed.ObjectContextMenuOpen() {
		t.Fatal("Control-click on top ruler strip opened context menu for object behind ruler")
	}
	app.MouseDownAt("id:editor-viewport-frame", pt(100, 8), core.MouseButtonRight)
	app.MouseUpAt("id:editor-viewport-frame", pt(100, 8), core.MouseButtonRight)
	app.RightClick("id:editor-viewport-frame")
	if ed.ObjectContextMenuOpen() {
		t.Fatal("Right-click on top ruler strip opened context menu for object behind ruler")
	}

	// HandleCanvasSecondaryPress off any guide returns false and leaves guides intact.
	ed.AddGuide2D(editor.GuideHorizontal, 200)
	if ed.HandleCanvasSecondaryPress(200, 200) {
		t.Fatal("HandleCanvasSecondaryPress far from guide returned true")
	}
	if got := ed.Guides2D().Horizontal; len(got) != 1 || got[0] != 200 {
		t.Fatalf("off-guide secondary press altered guides: %v", got)
	}
}

func TestAlignAndDistribute2DRejectedInViewMode3D(t *testing.T) {
	ed := newTestEditor(t)
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{ID: "b", X: 80, Y: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{ID: "c", X: 140, Y: 100}); err != nil {
		t.Fatal(err)
	}
	ed.SelectObjects([]string{"hero", "b", "c"})
	ed.History.Clear()
	ed.SetViewMode(editor.ViewMode3D)
	before := saveYAML(t, ed)

	if err := ed.AlignObjects2D(editor.AlignLeft); err == nil {
		t.Fatal("AlignObjects2D succeeded in ViewMode3D, want error")
	}
	if err := ed.DistributeObjects2D(editor.DistributeHorizontal); err == nil {
		t.Fatal("DistributeObjects2D succeeded in ViewMode3D, want error")
	}
	if ed.History.Len() != 0 {
		t.Fatalf("3D-rejected align/distribute pushed %d history steps, want 0", ed.History.Len())
	}
	if !bytes.Equal(saveYAML(t, ed), before) {
		t.Fatal("3D-rejected align/distribute mutated scene YAML")
	}
}

func TestAlignAndDistribute2DChildUnderTransformedParentAndLayerFilters(t *testing.T) {
	ed := newTestEditor(t)
	// Parent with rotation (90°), negative X scale (-2), and non-uniform Y scale (3).
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "xformParent", X: 100, Y: 100,
		Rotation: float32(math.Pi / 2),
		ScaleX:   sceneformat.Float32(-2),
		ScaleY:   sceneformat.Float32(3),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "nestedChild", X: 0, Y: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.ReparentObject("nestedChild", "xformParent", 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.MoveObject("nestedChild", 10, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "farPeer", X: 220, Y: 60,
	}); err != nil {
		t.Fatal(err)
	}
	// Object on locked layer "floor" must be skipped.
	if _, err := ed.PlaceObject("floor", sceneformat.ObjectDoc{
		ID: "lockedLayerObj", X: 300, Y: 50,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLayerLocked("floor", true); err != nil {
		t.Fatal(err)
	}
	// Hidden layer with an object must also be skipped.
	if err := ed.AddLayer("hiddenLayer", sceneformat.SpaceWorld); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("hiddenLayer", sceneformat.ObjectDoc{
		ID: "hiddenLayerObj", X: 350, Y: 50,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLayerVisible("hiddenLayer", false); err != nil {
		t.Fatal(err)
	}
	ed.History.Clear()

	// Select nestedChild itself (NOT xformParent!) plus hero, farPeer, and the locked/hidden layer objects.
	ed.SelectObjects([]string{"hero", "nestedChild", "farPeer", "lockedLayerObj", "hiddenLayerObj"})
	if err := ed.AlignObjects2D(editor.AlignLeft); err != nil {
		t.Fatalf("AlignObjects2D: %v", err)
	}
	hMinX, _, _, _ := objectWorldBounds2D(t, ed, "hero")
	cMinX, _, _, _ := objectWorldBounds2D(t, ed, "nestedChild")
	fMinX, _, _, _ := objectWorldBounds2D(t, ed, "farPeer")
	if !near(float32(hMinX), float32(cMinX), 1e-2) || !near(float32(hMinX), float32(fMinX), 1e-2) {
		t.Fatalf("aligned minX mismatch: hero=%v nestedChild=%v farPeer=%v", hMinX, cMinX, fMinX)
	}
	if lo, _, _ := ed.FindObject("lockedLayerObj"); lo.X != 300 {
		t.Fatalf("lockedLayerObj moved to X=%v, want 300", lo.X)
	}
	if ho, _, _ := ed.FindObject("hiddenLayerObj"); ho.X != 350 {
		t.Fatalf("hiddenLayerObj moved to X=%v, want 350", ho.X)
	}

	// Undo, then distribute horizontally across hero, nestedChild, farPeer.
	ed.Undo()
	if err := ed.DistributeObjects2D(editor.DistributeHorizontal); err != nil {
		t.Fatalf("DistributeObjects2D: %v", err)
	}
	hMinX, _, hMaxX, _ := objectWorldBounds2D(t, ed, "hero")
	cMinX, _, cMaxX, _ := objectWorldBounds2D(t, ed, "nestedChild")
	fMinX, _, fMaxX, _ := objectWorldBounds2D(t, ed, "farPeer")
	_ = hMinX
	_ = fMaxX
	gap1 := cMinX - hMaxX
	gap2 := fMinX - cMaxX
	if !near(float32(gap1), float32(gap2), 1e-1) {
		t.Fatalf("distributed gaps unequal with transformed child: gap1=%v gap2=%v (hero=[%v,%v] child=[%v,%v] far=[%v,%v])",
			gap1, gap2, hMinX, hMaxX, cMinX, cMaxX, fMinX, fMaxX)
	}
	if lo, _, _ := ed.FindObject("lockedLayerObj"); lo.X != 300 {
		t.Fatalf("lockedLayerObj moved during distribute to X=%v, want 300", lo.X)
	}
	if ho, _, _ := ed.FindObject("hiddenLayerObj"); ho.X != 350 {
		t.Fatalf("hiddenLayerObj moved during distribute to X=%v, want 350", ho.X)
	}
}

func TestScaleDrag2DSmartSnapRotatedNegativeKeepAspectAndRefused(t *testing.T) {
	// 1. 90-degree rotated object: dragging Handle2DScaleE moves along world Y, so it snaps to horizontal guide
	//    and NEVER emits a bogus vertical snap line on stationary X.
	t.Run("rotated-90-scaleE", func(t *testing.T) {
		ed := newTestEditor(t)
		if err := ed.MoveObject("hero", 100, 100); err != nil {
			t.Fatal(err)
		}
		if err := ed.RotateObject("hero", float32(math.Pi/2)); err != nil {
			t.Fatal(err)
		}
		// At 90°, local +X maps to world +Y, so ScaleE handle starts at world (100, 108).
		ed.AddGuide2D(editor.GuideVertical, 100)
		ed.AddGuide2D(editor.GuideHorizontal, 140)
		ed.SelectObject("hero")
		ed.SetView2D(editor.View2D{X: 100, Y: 120, Zoom: 4})
		ed.SetCanvasSize(640, 360)

		ex, ey := ed.WorldToCanvas(100, 108)
		if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleE {
			t.Fatalf("BeginDrag2D(90deg ScaleE) = %v, want Scale E", h)
		}
		tx, ty := ed.WorldToCanvas(100, 139.2)
		ed.UpdateDrag2D(tx, ty, false)
		lines := ed.ActiveSnapLines2D()
		if len(lines) != 1 || lines[0].Axis != editor.GuideHorizontal || !near(lines[0].Coord, 140, 1e-2) {
			t.Fatalf("90deg ScaleE ActiveSnapLines2D = %+v, want single GuideHorizontal@140", lines)
		}
		ed.EndDrag2D()
		_, _, _, maxY := objectWorldBounds2D(t, ed, "hero")
		if !near(float32(maxY), 140, 1e-2) {
			t.Fatalf("90deg ScaleE snapped maxY = %v, want 140", maxY)
		}
	})

	// 2. 45-degree rotated object: dragging Handle2DScaleE snaps the dragged handle's exact world X onto a vertical guide.
	t.Run("rotated-45-scaleE", func(t *testing.T) {
		ed := newTestEditor(t)
		if err := ed.MoveObject("hero", 100, 100); err != nil {
			t.Fatal(err)
		}
		if err := ed.RotateObject("hero", float32(math.Pi/4)); err != nil {
			t.Fatal(err)
		}
		// At 45°, local (8, 0) maps to world (100 + 8*cos45, 100 + 8*sin45) ≈ (105.657, 105.657).
		ed.AddGuide2D(editor.GuideVertical, 120)
		ed.SelectObject("hero")
		ed.SetView2D(editor.View2D{X: 110, Y: 110, Zoom: 4})
		ed.SetCanvasSize(640, 360)

		c45 := float32(8 * math.Cos(math.Pi/4))
		ex, ey := ed.WorldToCanvas(100+c45, 100+c45)
		if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleE {
			t.Fatalf("BeginDrag2D(45deg ScaleE) = %v, want Scale E", h)
		}
		tx, ty := ed.WorldToCanvas(119.3, 119.3)
		ed.UpdateDrag2D(tx, ty, false)
		lines := ed.ActiveSnapLines2D()
		if len(lines) != 1 || lines[0].Axis != editor.GuideVertical || !near(lines[0].Coord, 120, 1e-2) {
			t.Fatalf("45deg ScaleE ActiveSnapLines2D = %+v, want single GuideVertical@120", lines)
		}
		ed.EndDrag2D()
		// Verify handle point (local +8, 0) landed exactly at world X = 120.
		bo := ed.ActiveScene().Object("hero")
		gotEdgeX := float64(bo.World.A)*8 + float64(bo.World.Tx)
		if !near(float32(gotEdgeX), 120, 1e-2) {
			t.Fatalf("45deg ScaleE actual handle world X = %v, want 120", gotEdgeX)
		}
	})

	// 3. Negative scale (ScaleX = -1): dragging Handle2DScaleE snaps cleanly to a vertical guide.
	t.Run("negative-scaleX", func(t *testing.T) {
		ed := newTestEditor(t)
		if err := ed.MoveObject("hero", 100, 100); err != nil {
			t.Fatal(err)
		}
		if err := ed.ScaleObject("hero", -1, 1); err != nil {
			t.Fatal(err)
		}
		// With ScaleX = -1, local +8 is at world X = 92.
		ed.AddGuide2D(editor.GuideVertical, 70)
		ed.SelectObject("hero")
		ed.SetView2D(editor.View2D{X: 85, Y: 100, Zoom: 4})
		ed.SetCanvasSize(640, 360)

		ex, ey := ed.WorldToCanvas(92, 100)
		if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleE {
			t.Fatalf("BeginDrag2D(neg ScaleE) = %v, want Scale E", h)
		}
		tx, ty := ed.WorldToCanvas(70.7, 100)
		ed.UpdateDrag2D(tx, ty, false)
		ed.EndDrag2D()
		minX, _, _, _ := objectWorldBounds2D(t, ed, "hero")
		if !near(float32(minX), 70, 1e-2) {
			t.Fatalf("negative-scale ScaleE snapped minX = %v, want 70", minX)
		}
	})

	// 4. keepAspect == true on corner handle: when both X and Y guides are within tolerance,
	//    only the applied axis snap line is retained (discarded axis line is filtered out).
	t.Run("keepAspect-filters-discarded-line", func(t *testing.T) {
		ed := newTestEditor(t)
		if err := ed.MoveObject("hero", 100, 100); err != nil {
			t.Fatal(err)
		}
		// SE corner starts at (108, 108). Dragging uniformly to (120, 120):
		// Put vertical guide at 120.2 (0.2 away -> winner) and horizontal guide at 121.1 (1.1 away -> within 1.5 tol, but discarded!).
		ed.AddGuide2D(editor.GuideVertical, 120.2)
		ed.AddGuide2D(editor.GuideHorizontal, 121.1)
		ed.SelectObject("hero")
		ed.SetView2D(editor.View2D{X: 110, Y: 110, Zoom: 4})
		ed.SetCanvasSize(640, 360)

		ex, ey := ed.WorldToCanvas(108, 108)
		if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleSE {
			t.Fatalf("BeginDrag2D(ScaleSE) = %v, want Scale SE", h)
		}
		tx, ty := ed.WorldToCanvas(120, 120)
		ed.UpdateDrag2D(tx, ty, true)
		lines := ed.ActiveSnapLines2D()
		if len(lines) != 1 || lines[0].Axis != editor.GuideVertical || !near(lines[0].Coord, 120.2, 1e-2) {
			t.Fatalf("keepAspect ActiveSnapLines2D = %+v, want only applied GuideVertical@120.2", lines)
		}
		ed.EndDrag2D()
		_, _, maxX, maxY := objectWorldBounds2D(t, ed, "hero")
		if !near(float32(maxX), 120.2, 1e-2) || !near(float32(maxY), 120.2, 1e-2) {
			t.Fatalf("keepAspect bounds max = (%v, %v), want (120.2, 120.2)", maxX, maxY)
		}
	})

	// 4b. Multi-object keepAspect == true on corner handle also retains only the applied axis snap line.
	t.Run("keepAspect-multi-filters-discarded-line", func(t *testing.T) {
		ed := newTestEditor(t)
		if err := ed.MoveObject("hero", 90, 90); err != nil {
			t.Fatal(err)
		}
		if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
			ID: "mate", X: 110, Y: 110, OriginX: 8, OriginY: 8,
			Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		}); err != nil {
			t.Fatal(err)
		}
		// Combined outline [82, 118] x [82, 118], pivot (100, 100), SE corner (118, 118).
		// Dragging uniformly toward (136, 136): vertical guide 136.2 wins, horizontal guide 137.1 is discarded.
		ed.AddGuide2D(editor.GuideVertical, 136.2)
		ed.AddGuide2D(editor.GuideHorizontal, 137.1)
		ed.SelectObjects([]string{"hero", "mate"})
		ed.SetView2D(editor.View2D{X: 110, Y: 110, Zoom: 4})
		ed.SetCanvasSize(640, 360)

		ex, ey := ed.WorldToCanvas(118, 118)
		if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleSE {
			t.Fatalf("BeginDrag2D(multi ScaleSE) = %v, want Scale SE", h)
		}
		tx, ty := ed.WorldToCanvas(136, 136)
		ed.UpdateDrag2D(tx, ty, true)
		lines := ed.ActiveSnapLines2D()
		if len(lines) != 1 || lines[0].Axis != editor.GuideVertical || !near(lines[0].Coord, 136.2, 1e-2) {
			t.Fatalf("multi keepAspect ActiveSnapLines2D = %+v, want only applied GuideVertical@136.2", lines)
		}
		ed.EndDrag2D()
	})

	// 5. Refused scale (zero scale) clears ActiveSnapLines2D in both single and multi drag.
	t.Run("refused-scale-clears-snap-lines", func(t *testing.T) {
		ed := newTestEditor(t)
		if err := ed.MoveObject("hero", 100, 100); err != nil {
			t.Fatal(err)
		}
		ed.AddGuide2D(editor.GuideVertical, 120)
		ed.AddGuide2D(editor.GuideVertical, 100)
		ed.SelectObject("hero")
		ed.SetView2D(editor.View2D{X: 110, Y: 100, Zoom: 4})
		ed.SetCanvasSize(640, 360)

		ex, ey := ed.WorldToCanvas(108, 100)
		if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleE {
			t.Fatalf("BeginDrag2D(ScaleE) = %v, want Scale E", h)
		}
		// First snap to guide@120 so ActiveSnapLines2D is populated.
		tx, ty := ed.WorldToCanvas(119.5, 100)
		ed.UpdateDrag2D(tx, ty, false)
		if len(ed.ActiveSnapLines2D()) == 0 {
			t.Fatal("expected ActiveSnapLines2D before zero-scale refusal")
		}
		// Drag onto hero's origin X=100 so scaleX collapses to 0 (refused) and clears ActiveSnapLines2D.
		tx, ty = ed.WorldToCanvas(100, 100)
		ed.UpdateDrag2D(tx, ty, false)
		if !strings.HasPrefix(ed.Status, "Scale refused") {
			t.Fatalf("single zero-scale drag Status = %q, want Scale refused", ed.Status)
		}
		if got := ed.ActiveSnapLines2D(); len(got) != 0 {
			t.Fatalf("refused single scale leaked ActiveSnapLines2D: %+v", got)
		}
		ed.CancelDrag2D()

		// Multi-object zero-scale refusal also clears ActiveSnapLines2D.
		if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
			ID: "mate", X: 130, Y: 100, OriginX: 8, OriginY: 8,
			Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		}); err != nil {
			t.Fatal(err)
		}
		ed.AddGuide2D(editor.GuideVertical, 160)
		ed.AddGuide2D(editor.GuideVertical, 115)
		ed.SelectObjects([]string{"hero", "mate"})
		// Combined outline X in [92, 138], pivot at X=115, ScaleE at (138, 100).
		ex, ey = ed.WorldToCanvas(138, 100)
		if h := ed.BeginDrag2D(ex, ey); h != editor.Handle2DScaleE {
			t.Fatalf("BeginDrag2D(multi ScaleE) = %v, want Scale E", h)
		}
		tx, ty = ed.WorldToCanvas(159.5, 100)
		ed.UpdateDrag2D(tx, ty, false)
		if len(ed.ActiveSnapLines2D()) == 0 {
			t.Fatal("expected multi ActiveSnapLines2D before zero-scale refusal")
		}
		tx, ty = ed.WorldToCanvas(115, 100)
		ed.UpdateDrag2D(tx, ty, false)
		if !strings.HasPrefix(ed.Status, "Scale refused") {
			t.Fatalf("multi zero-scale drag Status = %q, want Scale refused", ed.Status)
		}
		if got := ed.ActiveSnapLines2D(); len(got) != 0 {
			t.Fatalf("refused multi scale leaked ActiveSnapLines2D: %+v", got)
		}
		ed.CancelDrag2D()
	})
}

func TestMultiDrag2DAnchorMismatchAndCrossSpaceBounds(t *testing.T) {
	ed := newTestEditor(t)
	// Add a SpaceScreen layer with a HUD object at screen (20, 20).
	if err := ed.AddLayer("hud", sceneformat.SpaceScreen); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("hud", sceneformat.ObjectDoc{
		ID: "hudObj", X: 20, Y: 20,
	}); err != nil {
		t.Fatal(err)
	}
	// Sibling on "actors" (SpaceWorld) at (120, 40) -> left edge 112.
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "worldRef", X: 120, Y: 40, OriginX: 8, OriginY: 8,
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
	}); err != nil {
		t.Fatal(err)
	}
	ed.SetSmartSnap(true)
	ed.SetView2D(editor.View2D{X: 80, Y: 40, Zoom: 2})
	ed.SetCanvasSize(640, 360)

	// Select hero and hudObj with SelectedID == "hudObj" (SpaceScreen), then drag by clicking directly on hero (SpaceWorld).
	// anchorID = "hero" != SelectedID ("hudObj").
	ed.SelectObjects([]string{"hero", "hudObj"})
	if ed.SelectedID != "hudObj" {
		// Ensure SelectedID is hudObj (last in SelectObjects or ToggleSelectObject).
		ed.SelectObject("hero")
		ed.ToggleSelectObject("hudObj")
	}
	if ed.SelectedID != "hudObj" {
		t.Fatalf("setup SelectedID = %q, want hudObj", ed.SelectedID)
	}

	// Click directly on hero at world (40, 40) -> sets anchorID="hero" (SpaceWorld, layer "actors").
	hx, hy := ed.WorldToCanvas(40, 40)
	if h := ed.BeginDrag2D(hx, hy); h != editor.Handle2DBody {
		t.Fatalf("BeginDrag2D on hero body = %v, want Body", h)
	}
	// Drag hero so its right edge (hero.X + 8) approaches worldRef's left edge (112) => target hero.X = 104.
	tx, ty := ed.WorldToCanvas(103, 40)
	ed.UpdateDrag2D(tx, ty, false)
	lines := ed.ActiveSnapLines2D()
	if len(lines) == 0 || lines[0].TargetID != "worldRef" {
		t.Fatalf("expected smart snap against worldRef on anchor layer, got %+v", lines)
	}
	ed.EndDrag2D()
	hero, _, _ := ed.FindObject("hero")
	if !near(hero.X, 104, 1e-2) {
		t.Fatalf("hero.X after cross-space multi-drag snap = %v, want 104", hero.X)
	}
}

func TestGuides2DMultiTabPersistenceDeduplicationAndCap(t *testing.T) {
	ed, dir := openTestProject(t)
	mainPath := ed.ScenePath
	sceneYAML := saveYAML(t, ed)
	secondPath := filepath.Join(dir, "scenes", "second.yaml")
	if err := os.WriteFile(secondPath, sceneYAML, 0o644); err != nil {
		t.Fatal(err)
	}

	// Deduplication in AddGuide2D & SetGuide2D.
	i0 := ed.AddGuide2D(editor.GuideHorizontal, 50)
	iDup := ed.AddGuide2D(editor.GuideHorizontal, 50)
	if i0 != 0 || iDup != 0 || len(ed.Guides2D().Horizontal) != 1 {
		t.Fatalf("AddGuide2D duplicate: i0=%d iDup=%d guides=%v", i0, iDup, ed.Guides2D().Horizontal)
	}
	i1 := ed.AddGuide2D(editor.GuideHorizontal, 100)
	if i1 != 1 {
		t.Fatalf("second distinct guide idx = %d, want 1", i1)
	}
	// Moving guide 1 onto guide 0 coalesces them without leaving duplicates.
	if !ed.SetGuide2D(editor.GuideHorizontal, 1, 50) {
		t.Fatal("SetGuide2D coalescing returned false")
	}
	if got := ed.Guides2D().Horizontal; len(got) != 1 || got[0] != 50 {
		t.Fatalf("guides after coalescing SetGuide2D = %v, want [50]", got)
	}
	ed.AddGuide2D(editor.GuideVertical, 75)

	// Open second tab and add distinct guides there.
	if err := ed.OpenFile(secondPath); err != nil {
		t.Fatal(err)
	}
	ed.AddGuide2D(editor.GuideHorizontal, 240)
	ed.AddGuide2D(editor.GuideVertical, 320)
	if err := ed.SaveViewState(); err != nil {
		t.Fatal(err)
	}

	// Reload in a fresh Editor and verify both scenes retained their own distinct guides.
	fresh, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fresh.WaitForProblems)
	if err := fresh.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := fresh.OpenScene(mainPath); err != nil {
		t.Fatal(err)
	}
	gMain := fresh.Guides2D()
	if len(gMain.Horizontal) != 1 || gMain.Horizontal[0] != 50 || len(gMain.Vertical) != 1 || gMain.Vertical[0] != 75 {
		t.Fatalf("reloaded main guides = %+v, want H=[50] V=[75]", gMain)
	}
	if err := fresh.OpenScene("scenes/second.yaml"); err != nil {
		t.Fatal(err)
	}
	gSec := fresh.Guides2D()
	if len(gSec.Horizontal) != 1 || gSec.Horizontal[0] != 240 || len(gSec.Vertical) != 1 || gSec.Vertical[0] != 320 {
		t.Fatalf("reloaded second guides = %+v, want H=[240] V=[320]", gSec)
	}

	// Enforce MaxGuidesPerAxis2D cap in AddGuide2D.
	fresh.ClearGuides2D()
	for i := range editor.MaxGuidesPerAxis2D {
		if idx := fresh.AddGuide2D(editor.GuideHorizontal, float32(i)); idx != i {
			t.Fatalf("AddGuide2D(%d) = %d, want %d", i, idx, i)
		}
	}
	if idx := fresh.AddGuide2D(editor.GuideHorizontal, float32(editor.MaxGuidesPerAxis2D+10)); idx != -1 {
		t.Fatalf("AddGuide2D beyond MaxGuidesPerAxis2D = %d, want -1", idx)
	}
}
