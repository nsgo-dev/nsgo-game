package editor

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestPath3DAltDragFromGestureBeganInDefaultNavPreset(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}
	ed, err := New(doc, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ed.SetViewMode(ViewMode3D)
	ed.SetCanvasSize(800, 600)
	ed.SetNavigation3D(Navigation3DDefault)
	ed.Camera3D = OrbitCamera3D{
		Target:   [3]float32{0, 1, 0},
		Distance: 12,
		Yaw:      0,
		Pitch:    0.15,
	}
	origIn := [3]float32{-1.0, 0.5, 0.25}
	origOut := [3]float32{2.0, -0.5, 0.0}
	id, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID: "rail",
		Path3D: &sceneformat.Path3DDoc{
			Points: []sceneformat.Path3DPoint{
				{P: [3]float32{-4, 0, 0}, Out: [3]float32{1, 1, 0}},
				{P: [3]float32{0, 1, -1}, In: origIn, Out: origOut},
				{P: [3]float32{4, 0, 0}, In: [3]float32{-1, 1, 0}},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject: %v", err)
	}
	ed.SelectObject(id)

	var outHandle Path3DHandle
	for _, hd := range ed.Path3DHandles() {
		if hd.Kind == Handle3DPathOut && hd.Index == 1 {
			outHandle = hd
		}
	}
	ox, oy, _, vis := ed.Camera3D.Project(outHandle.WorldPos, 800, 600)
	if !vis {
		t.Fatal("out handle not visible")
	}

	// Alt-click on tangent handle selects knot 1 without deselecting the Path3D object.
	ed.HandleViewport3DPressWithModifiers(ox, oy, 800, 600, false, false, true)
	if ed.SelectedID != id {
		t.Fatalf("Alt-click on tangent handle changed SelectedID = %q, want %q", ed.SelectedID, id)
	}
	if _, idx, ok := ed.SelectedPath3DPoint(); !ok || idx != 1 {
		t.Fatalf("Alt-click on tangent handle SelectedPath3DPoint = (%d, %v), want (1, true)", idx, ok)
	}

	// Drive viewport3DGestures.pan with Alt held from GestureBegan in Navigation3DDefault.
	var g viewport3DGestures
	noMod := func() bool { return false }
	altOn := func() bool { return true }
	startCam := ed.Camera3D
	histBefore := ed.History.Len()

	pressPt := core.Point{X: core.Points(ox), Y: core.Points(oy)}
	g.touch(ed, core.TouchEvent{
		Phase:   core.TouchStart,
		Touches: []core.Touch{{ID: 1, Position: pressPt, Changed: true}},
	})
	g.pan(ed, core.PanEvent{
		Phase:       core.GestureBegan,
		Position:    pressPt,
		Translation: core.Point{X: 12, Y: -8},
	}, noMod, altOn)
	if ed.drag3D.kind != drag3DHandle || ed.drag3D.handle != Handle3DPathOut {
		t.Fatalf("Alt+GestureBegan on Path3D Out handle started drag (%v, %v), want (drag3DHandle, Handle3DPathOut)", ed.drag3D.kind, ed.drag3D.handle)
	}
	if ed.Camera3D != startCam {
		t.Fatal("Alt+GestureBegan on Path3D Out handle orbited the camera")
	}
	// GestureChanged with Alt still held keeps In unchanged while Out moves.
	g.pan(ed, core.PanEvent{
		Phase:       core.GestureChanged,
		Position:    core.Point{X: pressPt.X + 40, Y: pressPt.Y - 20},
		Translation: core.Point{X: 40, Y: -20},
	}, noMod, altOn)
	obj, _ := ed.FindResolvedObject(id)
	outMid := obj.Path3D.Points[1].Out
	if obj.Path3D.Points[1].In != origIn {
		t.Fatalf("Alt+GestureChanged mutated In = %v, want %v", obj.Path3D.Points[1].In, origIn)
	}
	if outMid == origOut {
		t.Fatal("Alt+GestureChanged did not move Out handle")
	}
	// GestureEnded carries an additional final translation delta that must be applied before commit.
	g.pan(ed, core.PanEvent{
		Phase:       core.GestureEnded,
		Position:    core.Point{X: pressPt.X + 70, Y: pressPt.Y - 35},
		Translation: core.Point{X: 70, Y: -35},
	}, noMod, altOn)
	if ed.Camera3D != startCam {
		t.Fatal("Alt-drag on Path3D Out handle orbited the camera during drag")
	}
	if ed.History.Len() != histBefore+1 {
		t.Fatalf("History.Len = %d, want %d", ed.History.Len(), histBefore+1)
	}
	obj, _ = ed.FindResolvedObject(id)
	if obj.Path3D.Points[1].In != origIn {
		t.Fatalf("committed Alt-drag mutated In = %v, want %v", obj.Path3D.Points[1].In, origIn)
	}
	if !(math.Abs(float64(obj.Path3D.Points[1].Out[0]-outMid[0])) >= 0.05) {
		t.Fatalf("GestureEnded final translation delta was not applied: mid=%v end=%v", outMid, obj.Path3D.Points[1].Out)
	}
}
