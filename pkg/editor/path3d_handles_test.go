package editor_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func newPath3DTestEditor(t *testing.T, closed bool) (*editor.Editor, string) {
	t.Helper()
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}
	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetViewMode(editor.ViewMode3D)
	ed.SetCanvasSize(800, 600)
	ed.Camera3D = editor.OrbitCamera3D{
		Target:   [3]float32{0, 1, 0},
		Distance: 12,
		Yaw:      0,
		Pitch:    0.15,
	}
	id, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID:   "rail",
		Name: "Rail Path",
		Path3D: &sceneformat.Path3DDoc{
			Closed: closed,
			Points: []sceneformat.Path3DPoint{
				{
					P:    [3]float32{-4, 0, 0},
					In:   [3]float32{-1, 0, 0},
					Out:  [3]float32{1.5, 2.5, 0.5},
					Tilt: 0,
				},
				{
					P:    [3]float32{0, 1, -1},
					In:   [3]float32{-1.2, 1.8, -0.4},
					Out:  [3]float32{1.2, -1.8, 0.4},
					Tilt: 60,
				},
				{
					P:    [3]float32{4, 0, 0},
					In:   [3]float32{-1.5, 2.0, -0.5},
					Out:  [3]float32{1, 0, 0},
					Tilt: -30,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject Path3D: %v", err)
	}
	ed.SelectObject(id)
	return ed, id
}

func evalCubic3DTest(p0, p1, p2, p3 [3]float32, t float64) [3]float64 {
	u := 1 - t
	uu := u * u
	tt := t * t
	return [3]float64{
		uu*u*float64(p0[0]) + 3*uu*t*float64(p1[0]) + 3*u*tt*float64(p2[0]) + tt*t*float64(p3[0]),
		uu*u*float64(p0[1]) + 3*uu*t*float64(p1[1]) + 3*u*tt*float64(p2[1]) + tt*t*float64(p3[1]),
		uu*u*float64(p0[2]) + 3*uu*t*float64(p1[2]) + 3*u*tt*float64(p2[2]) + tt*t*float64(p3[2]),
	}
}

func dist3DTest(a, b [3]float64) float64 {
	dx, dy, dz := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func add3Test(a, b [3]float32) [3]float32 {
	return [3]float32{a[0] + b[0], a[1] + b[1], a[2] + b[2]}
}

func TestPath3DCubicBezierTessellationTiltAndWorldTransforms(t *testing.T) {
	ed, id := newPath3DTestEditor(t, false)
	samples := ed.SamplePath3DWorld(id, 24)
	if len(samples) != 2*24+1 {
		t.Fatalf("open SamplePath3DWorld len = %d, want %d", len(samples), 2*24+1)
	}

	// Verify midpoint of segment 0 deviates significantly from the straight chord and matches analytical cubic Bézier.
	obj, _ := ed.FindResolvedObject(id)
	a, b := obj.Path3D.Points[0], obj.Path3D.Points[1]
	wantMid := evalCubic3DTest(a.P, add3Test(a.P, a.Out), add3Test(b.P, b.In), b.P, 0.5)
	chordMid := [3]float64{
		0.5 * float64(a.P[0]+b.P[0]),
		0.5 * float64(a.P[1]+b.P[1]),
		0.5 * float64(a.P[2]+b.P[2]),
	}
	gotMid := [3]float64{float64(samples[12].Pos[0]), float64(samples[12].Pos[1]), float64(samples[12].Pos[2])}
	if errDist := dist3DTest(gotMid, wantMid); !(errDist <= 1e-4) {
		t.Fatalf("cubic midpoint error = %v, want < 1e-4 (got=%v want=%v)", errDist, gotMid, wantMid)
	}
	if chordDev := dist3DTest(gotMid, chordMid); !(chordDev >= 1.0) {
		t.Fatalf("cubic midpoint deviation from straight chord = %v, want > 1.0", chordDev)
	}

	// Closed loop adds closing segment back to knot 0.
	if err := ed.SetPath3DClosed(id, true); err != nil {
		t.Fatalf("SetPath3DClosed: %v", err)
	}
	closedSamples := ed.SamplePath3DWorld(id, 24)
	if len(closedSamples) != 3*24+1 {
		t.Fatalf("closed SamplePath3DWorld len = %d, want %d", len(closedSamples), 3*24+1)
	}
	firstP := [3]float64{float64(closedSamples[0].Pos[0]), float64(closedSamples[0].Pos[1]), float64(closedSamples[0].Pos[2])}
	lastP := [3]float64{float64(closedSamples[len(closedSamples)-1].Pos[0]), float64(closedSamples[len(closedSamples)-1].Pos[1]), float64(closedSamples[len(closedSamples)-1].Pos[2])}
	if d := dist3DTest(firstP, lastP); !(d <= 1e-4) {
		t.Fatalf("closed loop endpoint gap = %v, want < 1e-4", d)
	}

	// Verify parallel-transport tilt roll angle rotates Up around Tangent by 90 degrees.
	if !ed.ShowPath3DTiltTicks() {
		t.Fatal("ShowPath3DTiltTicks should default to true")
	}
	ed.SetShowPath3DTiltTicks(false)
	if ed.ShowPath3DTiltTicks() {
		t.Fatal("SetShowPath3DTiltTicks(false) did not disable tilt ticks")
	}
	ed.SetShowPath3DTiltTicks(true)

	tiltID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID: "tilt_rail",
		Path3D: &sceneformat.Path3DDoc{
			Points: []sceneformat.Path3DPoint{
				{P: [3]float32{0, 0, 0}, Out: [3]float32{1, 0, 0}, Tilt: 0},
				{P: [3]float32{4, 0, 0}, In: [3]float32{-1, 0, 0}, Tilt: 90},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject tilt_rail: %v", err)
	}
	tiltSamples := ed.SamplePath3DWorld(tiltID, 12)
	u0 := tiltSamples[0].Up
	uEnd := tiltSamples[len(tiltSamples)-1].Up
	dot := float64(u0[0]*uEnd[0] + u0[1]*uEnd[1] + u0[2]*uEnd[2])
	if !(math.Abs(dot) <= 1e-3) {
		t.Fatalf("90-deg tilt dot(Up0, UpEnd) = %v, want ~0 (u0=%v uEnd=%v)", dot, u0, uEnd)
	}

	// Parent chain + rotation (90 deg around Y) + non-uniform negative scale transforms curve accurately.
	parentID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID:     "parent_rig",
		X:      10,
		Y:      2,
		PosZ:   -5,
		RotY:   float32(math.Pi / 2),
		ScaleX: sceneformat.Float32(-2),
		ScaleY: sceneformat.Float32(3),
		ScaleZ: sceneformat.Float32(1),
		Children: []sceneformat.ObjectDoc{
			{
				ID:   "child_path",
				X:    1,
				Y:    0,
				PosZ: 0,
				Path3D: &sceneformat.Path3DDoc{
					Points: []sceneformat.Path3DPoint{
						{P: [3]float32{0, 0, 0}, Out: [3]float32{0, 1, 0}},
						{P: [3]float32{1, 0, 0}, In: [3]float32{0, 1, 0}},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject parent_rig: %v", err)
	}
	_ = parentID
	childSamples := ed.SamplePath3DWorld("child_path", 8)
	if len(childSamples) != 9 {
		t.Fatalf("childSamples len = %d, want 9", len(childSamples))
	}
	// Local (0,0,0) on child at X=1 -> parent local (1,0,0) -> scale (-2,3,1) -> (-2,0,0) -> rotY(90°) -> (0,0,2) -> + (10,2,-5) = (10,2,-3).
	wantStart := [3]float64{10, 2, -3}
	gotStart := [3]float64{float64(childSamples[0].Pos[0]), float64(childSamples[0].Pos[1]), float64(childSamples[0].Pos[2])}
	if d := dist3DTest(gotStart, wantStart); !(d <= 1e-3) {
		t.Fatalf("parented/rotated/neg-scaled start = %v, want %v (dist=%v)", gotStart, wantStart, d)
	}

	// Zero-scale singular matrix must never produce NaN/Inf or allow singular handle drags.
	zeroID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID:     "zero_path",
		ScaleX: sceneformat.Float32(0),
		Path3D: &sceneformat.Path3DDoc{
			Points: []sceneformat.Path3DPoint{
				{P: [3]float32{0, 0, 0}, Out: [3]float32{1, 1, 0}},
				{P: [3]float32{2, 0, 0}, In: [3]float32{-1, 1, 0}},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject zero_path: %v", err)
	}
	ed.SelectObject(zeroID)
	zeroSamples := ed.SamplePath3DWorld(zeroID, 8)
	for i, s := range zeroSamples {
		for axis := range 3 {
			if math.IsNaN(float64(s.Pos[axis])) || math.IsInf(float64(s.Pos[axis]), 0) {
				t.Fatalf("zero-scale sample %d produced non-finite Pos: %v", i, s.Pos)
			}
		}
	}
	zeroHandles := ed.Path3DHandles()
	if len(zeroHandles) == 0 {
		t.Fatal("expected handles on zero-scale path")
	}
	sx, sy, _, vis := ed.Camera3D.Project(zeroHandles[0].WorldPos, 800, 600)
	if vis && ed.BeginPath3DHandleDrag(zeroHandles[0], sx, sy, 800, 600) {
		t.Fatal("BeginPath3DHandleDrag succeeded on singular zero-scale world matrix, want false")
	}

	// Smoke-render 3D viewport with selected curved Path3D (must not panic).
	ed.SelectObject(id)
	d := core.NewDrawing(nil)
	ed.DrawViewport3D(d, core.Size{Width: 800, Height: 600})
}

func TestPath3DHandlePickingDragSnapCancelAndTangentModes(t *testing.T) {
	ed, id := newPath3DTestEditor(t, false)
	const w, h float32 = 800, 600

	handles := ed.Path3DHandles()
	findHandle := func(kind editor.Handle3DKind, idx int) editor.Path3DHandle {
		t.Helper()
		for _, hd := range handles {
			if hd.Kind == kind && hd.Index == idx {
				return hd
			}
		}
		t.Fatalf("handle kind=%v idx=%d not found", kind, idx)
		return editor.Path3DHandle{}
	}

	// 1. Pick discrete knot, In, Out, and continuous curve-insert handles.
	knot1 := findHandle(editor.Handle3DPathKnot, 1)
	kx, ky, _, ok := ed.Camera3D.Project(knot1.WorldPos, w, h)
	if !ok {
		t.Fatal("knot 1 not visible")
	}
	if ph, hit := ed.PickPath3DHandle(kx, ky, w, h); !hit || ph.Kind != editor.Handle3DPathKnot || ph.Index != 1 {
		t.Fatalf("PickPath3DHandle(knot1) = (%+v, %v), want Handle3DPathKnot idx=1", ph, hit)
	}
	if kind := ed.PickHandle3D(kx, ky, w, h); kind != editor.Handle3DPathKnot {
		t.Fatalf("PickHandle3D(knot1) = %v, want Handle3DPathKnot", kind)
	}

	out1 := findHandle(editor.Handle3DPathOut, 1)
	ox, oy, _, ok := ed.Camera3D.Project(out1.WorldPos, w, h)
	if !ok {
		t.Fatal("out1 not visible")
	}
	if ph, hit := ed.PickPath3DHandle(ox, oy, w, h); !hit || ph.Kind != editor.Handle3DPathOut || ph.Index != 1 {
		t.Fatalf("PickPath3DHandle(out1) = (%+v, %v), want Handle3DPathOut idx=1", ph, hit)
	}

	in1 := findHandle(editor.Handle3DPathIn, 1)
	ix, iy, _, ok := ed.Camera3D.Project(in1.WorldPos, w, h)
	if !ok {
		t.Fatal("in1 not visible")
	}
	if ph, hit := ed.PickPath3DHandle(ix, iy, w, h); !hit || ph.Kind != editor.Handle3DPathIn || ph.Index != 1 {
		t.Fatalf("PickPath3DHandle(in1) = (%+v, %v), want Handle3DPathIn idx=1", ph, hit)
	}

	// Pick continuous curve at t=0.35 on segment 0 (away from midpoint 0.5).
	obj, _ := ed.FindResolvedObject(id)
	a, b := obj.Path3D.Points[0], obj.Path3D.Points[1]
	pt35 := evalCubic3DTest(a.P, add3Test(a.P, a.Out), add3Test(b.P, b.In), b.P, 0.35)
	cx, cy, _, ok := ed.Camera3D.Project([3]float32{float32(pt35[0]), float32(pt35[1]), float32(pt35[2])}, w, h)
	if !ok {
		t.Fatal("curve point at t=0.35 not visible")
	}
	phIns, hitIns := ed.PickPath3DHandle(cx, cy, w, h)
	if !hitIns || phIns.Kind != editor.Handle3DPathInsert || phIns.Index != 0 {
		t.Fatalf("PickPath3DHandle(curve t=0.35) = (%+v, %v), want Handle3DPathInsert seg=0", phIns, hitIns)
	}
	if !(math.Abs(phIns.Param-0.35) <= 0.03) {
		t.Fatalf("PickPath3DHandle curve Param = %v, want ~0.35", phIns.Param)
	}

	// 2. Knot drag with grid snap, undo/redo, and rigid preservation of relative In/Out handles.
	ed.SetSnapSettings(editor.SnapSettings{Grid: true, GridSize: 1})
	origKnot1 := obj.Path3D.Points[1]
	histBefore := ed.History.Len()
	if got := ed.BeginHandleDrag3D(kx, ky, w, h); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D(knot1) = %v, want Handle3DPathKnot", got)
	}
	ed.UpdateHandleDrag3D(kx+60, ky-40)
	if !ed.EndHandleDrag3D() {
		t.Fatal("EndHandleDrag3D returned false")
	}
	if ed.History.Len() != histBefore+1 {
		t.Fatalf("History.Len = %d, want %d", ed.History.Len(), histBefore+1)
	}
	obj, _ = ed.FindResolvedObject(id)
	moved := obj.Path3D.Points[1]
	if moved.P == origKnot1.P {
		t.Fatalf("knot 1 did not move: %v", moved.P)
	}
	// Check grid snap (step = 1).
	for axis, v := range moved.P {
		if !(math.Abs(float64(v)-math.Round(float64(v))) <= 1e-4) {
			t.Fatalf("moved knot1 axis %d = %v, want integer grid snap", axis, v)
		}
	}
	// Relative In/Out handles must be preserved rigidly.
	if moved.In != origKnot1.In || moved.Out != origKnot1.Out {
		t.Fatalf("knot drag modified relative tangents: in=%v out=%v, want in=%v out=%v", moved.In, moved.Out, origKnot1.In, origKnot1.Out)
	}
	if !ed.Undo() {
		t.Fatal("Undo knot drag failed")
	}
	obj, _ = ed.FindResolvedObject(id)
	if obj.Path3D.Points[1] != origKnot1 {
		t.Fatalf("after Undo knot1 = %+v, want %+v", obj.Path3D.Points[1], origKnot1)
	}
	if !ed.Redo() {
		t.Fatal("Redo knot drag failed")
	}
	obj, _ = ed.FindResolvedObject(id)
	if obj.Path3D.Points[1] != moved {
		t.Fatalf("after Redo knot1 = %+v, want %+v", obj.Path3D.Points[1], moved)
	}
	ed.Undo()
	ed.SetSnapSettings(editor.DefaultSnapSettings())

	// 3. Cancel drag restores exact state with ZERO History entries.
	histBeforeCancel := ed.History.Len()
	if got := ed.BeginHandleDrag3D(kx, ky, w, h); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D(cancel test) = %v, want Handle3DPathKnot", got)
	}
	ed.UpdateHandleDrag3D(kx+90, ky+40)
	ed.CancelHandleDrag3D()
	obj, _ = ed.FindResolvedObject(id)
	if obj.Path3D.Points[1] != origKnot1 {
		t.Fatalf("CancelHandleDrag3D left knot1=%+v, want %+v", obj.Path3D.Points[1], origKnot1)
	}
	if ed.History.Len() != histBeforeCancel {
		t.Fatalf("CancelHandleDrag3D pushed History entry: got %d, want %d", ed.History.Len(), histBeforeCancel)
	}

	// 4. Tangent drag: mirrored by default, Alt-drag breaks tangents, including dynamic mid-drag Alt toggle!
	// First set asymmetric initial handles on knot 1 so mid-drag Alt toggle clearly shows revert to original In.
	asym := origKnot1
	asym.In = [3]float32{-1.0, 0.5, 0.25}
	asym.Out = [3]float32{2.0, -0.5, 0.0}
	if err := ed.SetPath3DPoint(id, 1, asym); err != nil {
		t.Fatalf("SetPath3DPoint asym: %v", err)
	}
	handles = ed.Path3DHandles()
	out1 = findHandle(editor.Handle3DPathOut, 1)
	ox, oy, _, _ = ed.Camera3D.Project(out1.WorldPos, w, h)

	if got := ed.BeginHandleDrag3D(ox, oy, w, h); got != editor.Handle3DPathOut {
		t.Fatalf("BeginHandleDrag3D(out1) = %v, want Handle3DPathOut", got)
	}
	// Mirrored (Alt=false): In == -Out.
	ed.UpdateHandleDrag3DWith(ox+45, oy-30, false)
	obj, _ = ed.FindResolvedObject(id)
	cur := obj.Path3D.Points[1]
	for axis := range 3 {
		if !(math.Abs(float64(cur.In[axis]+cur.Out[axis])) <= 1e-4) {
			t.Fatalf("mirrored drag axis %d: In=%v Out=%v, want In==-Out", axis, cur.In, cur.Out)
		}
	}
	// Dynamic mid-drag Alt ON: In reverts to asymmetric start In while Out stays dragged!
	ed.UpdateHandleDrag3DWith(ox+45, oy-30, true)
	obj, _ = ed.FindResolvedObject(id)
	cur = obj.Path3D.Points[1]
	if cur.In != asym.In {
		t.Fatalf("mid-drag Alt=true did not restore original In: got %v, want %v", cur.In, asym.In)
	}
	if cur.Out == asym.Out {
		t.Fatalf("mid-drag Alt=true did not move Out: %v", cur.Out)
	}
	// Dynamic mid-drag Alt OFF again: In mirrors -Out again!
	ed.UpdateHandleDrag3DWith(ox+45, oy-30, false)
	obj, _ = ed.FindResolvedObject(id)
	cur = obj.Path3D.Points[1]
	for axis := range 3 {
		if !(math.Abs(float64(cur.In[axis]+cur.Out[axis])) <= 1e-4) {
			t.Fatalf("mid-drag Alt=false did not re-mirror axis %d: In=%v Out=%v", axis, cur.In, cur.Out)
		}
	}
	// Finish with Alt=true so broken tangent commits.
	ed.UpdateHandleDrag3DWith(ox+55, oy-20, true)
	if !ed.EndHandleDrag3D() {
		t.Fatal("EndHandleDrag3D(broken tangent) returned false")
	}
	obj, _ = ed.FindResolvedObject(id)
	if obj.Path3D.Points[1].In != asym.In {
		t.Fatalf("committed broken tangent modified In: got %v, want %v", obj.Path3D.Points[1].In, asym.In)
	}

	// Also verify dragging Handle3DPathIn mirrors Out when Alt=false.
	handles = ed.Path3DHandles()
	in1 = findHandle(editor.Handle3DPathIn, 1)
	ix, iy, _, _ = ed.Camera3D.Project(in1.WorldPos, w, h)
	if got := ed.BeginHandleDrag3D(ix, iy, w, h); got != editor.Handle3DPathIn {
		t.Fatalf("BeginHandleDrag3D(in1) = %v, want Handle3DPathIn", got)
	}
	ed.UpdateHandleDrag3DWith(ix-35, iy+25, false)
	obj, _ = ed.FindResolvedObject(id)
	cur = obj.Path3D.Points[1]
	for axis := range 3 {
		if !(math.Abs(float64(cur.In[axis]+cur.Out[axis])) <= 1e-4) {
			t.Fatalf("mirrored In drag axis %d: In=%v Out=%v, want Out==-In", axis, cur.In, cur.Out)
		}
	}
	ed.CancelHandleDrag3D()
}

func TestPath3DDeCasteljauSubdivisionOpenAndClosed(t *testing.T) {
	ed, id := newPath3DTestEditor(t, false)
	obj, _ := ed.FindResolvedObject(id)

	// 1. Open segment 0 subdivision at t=0.37: verify < 1e-4 geometric invariance across 20 samples + Tilt interpolation.
	origA, origB := obj.Path3D.Points[0], obj.Path3D.Points[1]
	const splitT = 0.37
	beforePts := make([][3]float64, 20)
	for i := range 20 {
		u := float64(i) / 19.0
		beforePts[i] = evalCubic3DTest(origA.P, add3Test(origA.P, origA.Out), add3Test(origB.P, origB.In), origB.P, u)
	}
	if err := ed.InsertPath3DPoint(id, 0, splitT); err != nil {
		t.Fatalf("InsertPath3DPoint open: %v", err)
	}
	selObj, selIdx, ok := ed.SelectedPath3DPoint()
	if !ok || selObj != id || selIdx != 1 {
		t.Fatalf("SelectedPath3DPoint after insert = (%q, %d, %v), want (%q, 1, true)", selObj, selIdx, ok, id)
	}
	obj, _ = ed.FindResolvedObject(id)
	if len(obj.Path3D.Points) != 4 {
		t.Fatalf("len(Points) = %d, want 4", len(obj.Path3D.Points))
	}
	wantTilt := origA.Tilt + (origB.Tilt-origA.Tilt)*float32(splitT)
	if !(math.Abs(float64(obj.Path3D.Points[1].Tilt-wantTilt)) <= 1e-3) {
		t.Fatalf("inserted Tilt = %v, want %v", obj.Path3D.Points[1].Tilt, wantTilt)
	}
	p0, p1, p2 := obj.Path3D.Points[0], obj.Path3D.Points[1], obj.Path3D.Points[2]
	for i := range 20 {
		u := float64(i) / 19.0
		var got [3]float64
		if u <= splitT {
			got = evalCubic3DTest(p0.P, add3Test(p0.P, p0.Out), add3Test(p1.P, p1.In), p1.P, u/splitT)
		} else {
			got = evalCubic3DTest(p1.P, add3Test(p1.P, p1.Out), add3Test(p2.P, p2.In), p2.P, (u-splitT)/(1-splitT))
		}
		if d := dist3DTest(got, beforePts[i]); !(d <= 1e-4) {
			t.Fatalf("open De Casteljau sample %d error = %v, want < 1e-4", i, d)
		}
	}

	// 2. Closed loop closing-segment subdivision at t=0.62: verify < 1e-4 invariance + Tilt interpolation.
	if err := ed.ExecuteCommand(editor.CmdTogglePath3DClosed); err != nil {
		t.Fatalf("CmdTogglePath3DClosed: %v", err)
	}
	obj, _ = ed.FindResolvedObject(id)
	if !obj.Path3D.Closed {
		t.Fatal("CmdTogglePath3DClosed did not set Closed=true")
	}
	closingSeg := len(obj.Path3D.Points) - 1
	closeA, closeB := obj.Path3D.Points[closingSeg], obj.Path3D.Points[0]
	const closeT = 0.62
	closeBefore := make([][3]float64, 20)
	for i := range 20 {
		u := float64(i) / 19.0
		closeBefore[i] = evalCubic3DTest(closeA.P, add3Test(closeA.P, closeA.Out), add3Test(closeB.P, closeB.In), closeB.P, u)
	}
	if err := ed.InsertPath3DPoint(id, closingSeg, closeT); err != nil {
		t.Fatalf("InsertPath3DPoint closing seg: %v", err)
	}
	obj, _ = ed.FindResolvedObject(id)
	if len(obj.Path3D.Points) != 5 {
		t.Fatalf("len(Points) after closing insert = %d, want 5", len(obj.Path3D.Points))
	}
	c0, c1, c2 := obj.Path3D.Points[closingSeg], obj.Path3D.Points[closingSeg+1], obj.Path3D.Points[0]
	wantCloseTilt := closeA.Tilt + (closeB.Tilt-closeA.Tilt)*float32(closeT)
	if !(math.Abs(float64(c1.Tilt-wantCloseTilt)) <= 1e-3) {
		t.Fatalf("closing inserted Tilt = %v, want %v", c1.Tilt, wantCloseTilt)
	}
	for i := range 20 {
		u := float64(i) / 19.0
		var got [3]float64
		if u <= closeT {
			got = evalCubic3DTest(c0.P, add3Test(c0.P, c0.Out), add3Test(c1.P, c1.In), c1.P, u/closeT)
		} else {
			got = evalCubic3DTest(c1.P, add3Test(c1.P, c1.Out), add3Test(c2.P, c2.In), c2.P, (u-closeT)/(1-closeT))
		}
		if d := dist3DTest(got, closeBefore[i]); !(d <= 1e-4) {
			t.Fatalf("closed closing-seg De Casteljau sample %d error = %v, want < 1e-4", i, d)
		}
	}

	// 3. Click-and-drag on curve insert handle + cancel restores pre-insert point count with zero History entries.
	const w, h float32 = 800, 600
	midPt := evalCubic3DTest(obj.Path3D.Points[0].P, add3Test(obj.Path3D.Points[0].P, obj.Path3D.Points[0].Out), add3Test(obj.Path3D.Points[1].P, obj.Path3D.Points[1].In), obj.Path3D.Points[1].P, 0.5)
	sx, sy, _, ok := ed.Camera3D.Project([3]float32{float32(midPt[0]), float32(midPt[1]), float32(midPt[2])}, w, h)
	if !ok {
		t.Fatal("segment 0 midpoint not visible")
	}
	histBefore := ed.History.Len()
	if got := ed.BeginHandleDrag3D(sx, sy, w, h); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D(curve insert) = %v, want Handle3DPathKnot", got)
	}
	obj, _ = ed.FindResolvedObject(id)
	if len(obj.Path3D.Points) != 6 {
		t.Fatalf("live len(Points) during curve insert drag = %d, want 6", len(obj.Path3D.Points))
	}
	ed.CancelHandleDrag3D()
	obj, _ = ed.FindResolvedObject(id)
	if len(obj.Path3D.Points) != 5 {
		t.Fatalf("len(Points) after cancel insert drag = %d, want 5", len(obj.Path3D.Points))
	}
	if ed.History.Len() != histBefore {
		t.Fatalf("cancel insert drag left History.Len=%d, want %d", ed.History.Len(), histBefore)
	}

	// Click on curve via HandleViewport3DPress inserts a knot in one undoable step.
	ed.HandleViewport3DPress(sx, sy, w, h)
	obj, _ = ed.FindResolvedObject(id)
	if len(obj.Path3D.Points) != 6 {
		t.Fatalf("len(Points) after HandleViewport3DPress on curve = %d, want 6", len(obj.Path3D.Points))
	}
}

func TestPath3DKnotDeletionSelectionAnd2D3DIsolation(t *testing.T) {
	ed, id := newPath3DTestEditor(t, false)
	if _, err := ed.AddPath3DPoint(id); err != nil {
		t.Fatalf("AddPath3DPoint: %v", err)
	}
	// Now 4 knots: 0, 1, 2, 3. Select knot 2.
	if !ed.SelectPath3DPoint(id, 2) {
		t.Fatal("SelectPath3DPoint(2) returned false")
	}
	// Delete knot 0 (before selected) -> selected index shifts from 2 to 1.
	if err := ed.RemovePath3DPoint(id, 0); err != nil {
		t.Fatalf("RemovePath3DPoint(0): %v", err)
	}
	if _, idx, ok := ed.SelectedPath3DPoint(); !ok || idx != 1 {
		t.Fatalf("selected index after deleting before = (%d, %v), want (1, true)", idx, ok)
	}
	// Delete knot 2 (after selected) -> selected index stays 1.
	if err := ed.RemovePath3DPoint(id, 2); err != nil {
		t.Fatalf("RemovePath3DPoint(2): %v", err)
	}
	if _, idx, ok := ed.SelectedPath3DPoint(); !ok || idx != 1 {
		t.Fatalf("selected index after deleting after = (%d, %v), want (1, true)", idx, ok)
	}
	// Now only 2 knots left: minimum-2-knot guard refuses deletion.
	if err := ed.RemovePath3DPoint(id, 1); err == nil {
		t.Fatal("RemovePath3DPoint allowed fewer than 2 points")
	}

	// Add 2 more knots so we have 4 knots, select knot 3 (last), delete via CmdDelete -> deletes knot, NOT object, clamps selection to 2!
	_, _ = ed.AddPath3DPoint(id)
	_, _ = ed.AddPath3DPoint(id)
	ed.SelectPath3DPoint(id, 3)
	if err := ed.ExecuteCommand(editor.CmdDelete); err != nil {
		t.Fatalf("CmdDelete on selected Path3D knot: %v", err)
	}
	obj, _ := ed.FindResolvedObject(id)
	if obj == nil || obj.Path3D == nil || len(obj.Path3D.Points) != 3 {
		t.Fatalf("CmdDelete did not remove only the selected knot: obj=%v", obj)
	}
	if _, idx, ok := ed.SelectedPath3DPoint(); !ok || idx != 2 {
		t.Fatalf("selected index after deleting last knot = (%d, %v), want (2, true)", idx, ok)
	}

	// Rename object preserves knot selection under new ID.
	if err := ed.SetObjectID(id, "rail_renamed"); err != nil {
		t.Fatalf("SetObjectID: %v", err)
	}
	id = "rail_renamed"
	if gotID, idx, ok := ed.SelectedPath3DPoint(); !ok || gotID != id || idx != 2 {
		t.Fatalf("SelectedPath3DPoint after rename = (%q, %d, %v), want (%q, 2, true)", gotID, idx, ok, id)
	}

	// Hiding selection overlay hides handles and makes SelectedPath3DPoint return false.
	_ = ed.SetOverlayLegendKind(editor.OverlayLegendSelection, false)
	if _, _, ok := ed.SelectedPath3DPoint(); ok {
		t.Fatal("SelectedPath3DPoint must be false when selection overlay is hidden")
	}
	_ = ed.SetOverlayLegendKind(editor.OverlayLegendSelection, true)

	// Switching to ToolPlace clears knot selection.
	ed.SelectPath3DPoint(id, 1)
	ed.SetTool(editor.ToolPlace)
	if _, _, ok := ed.SelectedPath3DPoint(); ok {
		t.Fatal("SelectedPath3DPoint must be false in ToolPlace")
	}
	ed.SetTool(editor.ToolSelect)

	// Switching to ViewMode2D clears Path3D knot selection and never hijacks 2D Delete!
	ed.SelectPath3DPoint(id, 1)
	ed.SetViewMode(editor.ViewMode2D)
	if _, _, ok := ed.SelectedPath3DPoint(); ok {
		t.Fatal("SelectedPath3DPoint must be false in ViewMode2D")
	}
	if ed.ClearPath3DPointSelection() {
		t.Fatal("ClearPath3DPointSelection must return false in ViewMode2D")
	}
	// CmdDelete in ViewMode2D deletes the object itself (not a Path3D knot).
	if err := ed.ExecuteCommand(editor.CmdDelete); err != nil {
		t.Fatalf("CmdDelete in ViewMode2D: %v", err)
	}
	if obj, _ := ed.FindResolvedObject(id); obj != nil {
		t.Fatal("CmdDelete in ViewMode2D should delete the object, not be hijacked by Path3D")
	}
	ed.Undo()

	// Back in ViewMode3D: Escape clears knot selection without deselecting object; second Escape deselects object.
	ed.SetViewMode(editor.ViewMode3D)
	ed.SelectObject(id)
	ed.SelectPath3DPoint(id, 1)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900))
	app.Key("escape")
	app.Settle()
	if _, _, ok := ed.SelectedPath3DPoint(); ok {
		t.Fatal("Escape in 3D did not clear Path3D knot selection")
	}
	if ed.SelectedID != id {
		t.Fatalf("first Escape deselected object: SelectedID=%q, want %q", ed.SelectedID, id)
	}
	// CmdDelete now deletes the object itself since no knot is selected.
	if err := ed.ExecuteCommand(editor.CmdDelete); err != nil {
		t.Fatalf("CmdDelete after clearing knot selection: %v", err)
	}
	if obj, _ := ed.FindResolvedObject(id); obj != nil {
		t.Fatal("CmdDelete should delete the object after knot selection was cleared")
	}
}

func TestPath3DInspectorEditingYAMLRoundTripGuardsAndPrefabOverride(t *testing.T) {
	ed, id := newPath3DTestEditor(t, false)

	// 1. Live Inspector UI renders per-knot fields and buttons.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 1400))
	for _, tid := range []string{
		"id:inspector-path3d-closed",
		"id:inspector-path3d-add-pt",
		"id:inspector-path3d-insert-pt",
		"id:inspector-path3d-remove-pt-of-3",
		"id:inspector-path3d-knot-0",
		"id:inspector-path3d-knot-1",
		"id:inspector-path3d-knot-2",
		"id:inspector-path3d-pt-p-x",
		"id:inspector-path3d-pt-in-y",
		"id:inspector-path3d-pt-out-z",
		"id:inspector-path3d-pt-tilt",
	} {
		if !app.Exists(tid) {
			t.Fatalf("expected Path3D inspector control %s to exist", tid)
		}
	}
	// Clicking knot #2 chip selects knot 2 in the 3D viewport too.
	app.Press("id:inspector-path3d-knot-2")
	app.Settle()
	if gotID, idx, ok := ed.SelectedPath3DPoint(); !ok || gotID != id || idx != 2 {
		t.Fatalf("pressing inspector-path3d-knot-2 gave SelectedPath3DPoint = (%q, %d, %v), want (%q, 2, true)", gotID, idx, ok, id)
	}

	// 2. Per-knot P, In, Out, Tilt editing with Undo/Redo and YAML round-trip fidelity.
	edited := sceneformat.Path3DPoint{
		P:    [3]float32{2.5, 3.25, -1.75},
		In:   [3]float32{-0.75, 0.5, 0.25},
		Out:  [3]float32{1.25, -0.5, -0.25},
		Tilt: 42.5,
	}
	if err := ed.SetPath3DPoint(id, 1, edited); err != nil {
		t.Fatalf("SetPath3DPoint: %v", err)
	}
	raw, err := sceneformat.Encode(ed.Doc)
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}
	decoded, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	if err := sceneformat.Validate(decoded); err != nil {
		t.Fatalf("sceneformat.Validate: %v", err)
	}
	var roundTripped *sceneformat.Path3DDoc
	for _, l := range decoded.Layers {
		for _, o := range l.Objects {
			if o.ID == id {
				roundTripped = o.Path3D
			}
		}
	}
	if roundTripped == nil || roundTripped.Points[1] != edited {
		t.Fatalf("YAML round-trip Path3D point 1 = %+v, want %+v", roundTripped, edited)
	}
	if !ed.Undo() {
		t.Fatal("Undo SetPath3DPoint failed")
	}
	obj, _ := ed.FindResolvedObject(id)
	if obj.Path3D.Points[1] == edited {
		t.Fatal("Undo did not restore prior Path3D point")
	}
	if !ed.Redo() {
		t.Fatal("Redo SetPath3DPoint failed")
	}
	obj, _ = ed.FindResolvedObject(id)
	if obj.Path3D.Points[1] != edited {
		t.Fatalf("Redo Path3D point 1 = %+v, want %+v", obj.Path3D.Points[1], edited)
	}

	// 3. Guards: non-finite inputs, locked/hidden, HistoryPreviewActive, agent touch-lock, playing.
	badPt := edited
	badPt.P[0] = float32(math.NaN())
	if err := ed.SetPath3DPoint(id, 1, badPt); err == nil {
		t.Fatal("SetPath3DPoint accepted NaN P[0]")
	}
	badPt = edited
	badPt.Tilt = float32(math.Inf(1))
	if err := ed.SetPath3DPoint(id, 1, badPt); err == nil {
		t.Fatal("SetPath3DPoint accepted +Inf Tilt")
	}
	if err := ed.InsertPath3DPoint(id, 0, math.NaN()); err == nil {
		t.Fatal("InsertPath3DPoint accepted NaN t")
	}
	if err := ed.InsertPath3DPoint(id, 0, 0); err == nil {
		t.Fatal("InsertPath3DPoint accepted t=0")
	}

	// Locked object guard.
	ed.SetObjectLocked(id, true)
	if err := ed.SetPath3DPoint(id, 1, edited); err == nil {
		t.Fatal("SetPath3DPoint allowed editing locked object")
	}
	if len(ed.Path3DHandles()) != 0 {
		t.Fatal("Path3DHandles must be empty for locked object")
	}
	ed.SetObjectLocked(id, false)

	// Hidden object guard.
	ed.SetObjectHidden(id, true)
	if err := ed.InsertPath3DPoint(id, 0, 0.5); err == nil {
		t.Fatal("InsertPath3DPoint allowed editing hidden object")
	}
	ed.SetObjectHidden(id, false)

	// Agent touch-lock guard.
	ed.BeginAgentStep([]string{id}, "editing rail")
	if err := ed.SetPath3DPoint(id, 1, edited); !errors.Is(err, editor.ErrAgentTouchingObject) {
		t.Fatalf("SetPath3DPoint while agent touching err = %v, want ErrAgentTouchingObject", err)
	}
	ed.EndAgentStep()

	// HistoryPreviewActive guard.
	entries := ed.HistoryEntries()
	if len(entries) == 0 {
		t.Fatal("expected non-empty HistoryEntries")
	}
	if err := ed.PreviewHistoryEntry(entries[0].ID); err != nil {
		t.Fatalf("PreviewHistoryEntry: %v", err)
	}
	if err := ed.SetPath3DClosed(id, true); !errors.Is(err, editor.ErrHistoryPreview) {
		t.Fatalf("SetPath3DClosed during history preview err = %v, want ErrHistoryPreview", err)
	}
	if len(ed.Path3DHandles()) != 0 {
		t.Fatal("Path3DHandles must be empty during history preview")
	}
	ed.ExitHistoryPreview()

	// Play mode guard.
	if err := ed.Play(); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if err := ed.SetPath3DClosed(id, true); !errors.Is(err, editor.ErrPlaying) {
		t.Fatalf("SetPath3DClosed while playing err = %v, want ErrPlaying", err)
	}
	ed.Stop()

	// 4. Prefab instance with Path3D: drag, insert, delete, closed toggle, Undo/Redo via ObjectOverride.Path3D.
	const prefabRail = `version: 4
layers:
  - name: world
    objects:
      - id: rail
        path3d:
          points:
            - p: [-3, 0, 0]
              out: [1, 1, 0]
            - p: [0, 1, 0]
              in: [-1, 0, 0]
              out: [1, 0, 0]
            - p: [3, 0, 0]
              in: [-1, 1, 0]
`
	const mainScene = `version: 4
layers:
  - name: world
    objects:
      - id: track_inst
        scene: prefabs/rail.scene.yaml
`
	resolver := sceneFiles{
		AtlasMap: testResolver(),
		files: map[string]string{
			"prefabs/rail.scene.yaml": prefabRail,
		},
	}
	ped, err := editor.New(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}, resolver)
	if err != nil {
		t.Fatalf("editor.New prefab: %v", err)
	}
	if err := ped.OpenYAML([]byte(mainScene)); err != nil {
		t.Fatalf("OpenYAML prefab scene: %v", err)
	}
	ped.SetViewMode(editor.ViewMode3D)
	ped.SetCanvasSize(800, 600)
	ped.Camera3D = editor.OrbitCamera3D{
		Target:   [3]float32{0, 1, 0},
		Distance: 12,
		Yaw:      0,
		Pitch:    0.15,
	}
	instRailID := "track_inst/rail"
	ped.SelectObject(instRailID)
	phList := ped.Path3DHandles()
	if len(phList) == 0 {
		t.Fatal("expected Path3DHandles on prefab instance child")
	}
	// Drag knot 1 on prefab instance and commit via override.
	var instKnot1 editor.Path3DHandle
	for _, h := range phList {
		if h.Kind == editor.Handle3DPathKnot && h.Index == 1 {
			instKnot1 = h
		}
	}
	sx, sy, _, vis := ped.Camera3D.Project(instKnot1.WorldPos, 800, 600)
	if !vis {
		t.Fatal("prefab knot 1 not visible")
	}
	if got := ped.BeginHandleDrag3D(sx, sy, 800, 600); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D on prefab = %v, want Handle3DPathKnot", got)
	}
	ped.UpdateHandleDrag3D(sx+50, sy-30)
	if !ped.EndHandleDrag3D() {
		t.Fatal("EndHandleDrag3D on prefab returned false")
	}
	pObj, _ := ped.FindResolvedObject(instRailID)
	if pObj.Path3D.Points[1].P == ([3]float32{0, 1, 0}) {
		t.Fatal("prefab knot 1 did not update via override")
	}
	if err := ped.InsertPath3DPoint(instRailID, 0, 0.5); err != nil {
		t.Fatalf("InsertPath3DPoint on prefab: %v", err)
	}
	pObj, _ = ped.FindResolvedObject(instRailID)
	if len(pObj.Path3D.Points) != 4 {
		t.Fatalf("prefab len(Points) after insert = %d, want 4", len(pObj.Path3D.Points))
	}
	if err := ped.ExecuteCommand(editor.CmdDelete); err != nil {
		t.Fatalf("CmdDelete selected knot on prefab: %v", err)
	}
	pObj, _ = ped.FindResolvedObject(instRailID)
	if len(pObj.Path3D.Points) != 3 {
		t.Fatalf("prefab len(Points) after CmdDelete knot = %d, want 3", len(pObj.Path3D.Points))
	}
	if err := ped.ExecuteCommand(editor.CmdTogglePath3DClosed); err != nil {
		t.Fatalf("CmdTogglePath3DClosed on prefab: %v", err)
	}
	pObj, _ = ped.FindResolvedObject(instRailID)
	if !pObj.Path3D.Closed {
		t.Fatal("prefab Path3D.Closed = false, want true")
	}
	if !ped.Undo() {
		t.Fatal("Undo on prefab failed")
	}
	pObj, _ = ped.FindResolvedObject(instRailID)
	if pObj.Path3D.Closed {
		t.Fatal("Undo did not restore prefab Path3D.Closed=false")
	}
}

func TestPath3DReviewRegressionsPrefabCancelZeroDeltaPriorityAndEdgeGeometry(t *testing.T) {
	// 1. Prefab zero-delta drag, CancelHandleDrag3D override cleanup, and stale-obj cancel-before-read guard.
	const prefabRail = `version: 4
layers:
  - name: world
    objects:
      - id: rail
        path3d:
          points:
            - p: [-3, 0, 0]
              out: [1, 1, 0]
            - p: [0, 1, 0]
              in: [-1, 0, 0]
              out: [1, 0, 0]
            - p: [3, 0, 0]
              in: [-1, 1, 0]
`
	const mainScene = `version: 4
layers:
  - name: world
    objects:
      - id: track_inst
        scene: prefabs/rail.scene.yaml
`
	resolver := sceneFiles{
		AtlasMap: testResolver(),
		files:    map[string]string{"prefabs/rail.scene.yaml": prefabRail},
	}
	ped, err := editor.New(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}, resolver)
	if err != nil {
		t.Fatalf("editor.New prefab: %v", err)
	}
	if err := ped.OpenYAML([]byte(mainScene)); err != nil {
		t.Fatalf("OpenYAML prefab: %v", err)
	}
	ped.SetViewMode(editor.ViewMode3D)
	ped.SetCanvasSize(800, 600)
	ped.Camera3D = editor.OrbitCamera3D{Target: [3]float32{0, 1, 0}, Distance: 12, Yaw: 0, Pitch: 0.15}
	instRailID := "track_inst/rail"
	ped.SelectObject(instRailID)

	findInstOverride := func() (sceneformat.ObjectOverride, bool) {
		inst, _, _ := ped.FindObject("track_inst")
		if inst == nil || inst.Overrides == nil {
			return sceneformat.ObjectOverride{}, false
		}
		ov, ok := inst.Overrides["rail"]
		return ov, ok
	}

	var knot1 editor.Path3DHandle
	for _, h := range ped.Path3DHandles() {
		if h.Kind == editor.Handle3DPathKnot && h.Index == 1 {
			knot1 = h
		}
	}
	sx, sy, _, vis := ped.Camera3D.Project(knot1.WorldPos, 800, 600)
	if !vis {
		t.Fatal("prefab knot 1 not visible")
	}

	// Zero-delta drag (with and without UpdateHandleDrag3D at start pixel) leaves zero overrides & 0 History entries.
	hist0 := ped.History.Len()
	if got := ped.BeginHandleDrag3D(sx, sy, 800, 600); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D zero-delta = %v, want Handle3DPathKnot", got)
	}
	ped.UpdateHandleDrag3D(sx, sy)
	if ped.EndHandleDrag3D() {
		t.Fatal("EndHandleDrag3D on zero-delta prefab drag returned true, want false")
	}
	if ped.History.Len() != hist0 {
		t.Fatalf("zero-delta prefab drag added History entry: got %d, want %d", ped.History.Len(), hist0)
	}
	if ov, ok := findInstOverride(); ok && ov.Path3D != nil {
		t.Fatalf("zero-delta prefab drag left ObjectOverride.Path3D = %+v, want nil", ov.Path3D)
	}

	// CancelHandleDrag3D after moving prefab knot leaves zero overrides & 0 History entries.
	if got := ped.BeginHandleDrag3D(sx, sy, 800, 600); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D cancel = %v, want Handle3DPathKnot", got)
	}
	ped.UpdateHandleDrag3D(sx+60, sy-40)
	ped.CancelHandleDrag3D()
	if ped.History.Len() != hist0 {
		t.Fatalf("CancelHandleDrag3D on prefab added History entry: got %d, want %d", ped.History.Len(), hist0)
	}
	if ov, ok := findInstOverride(); ok && ov.Path3D != nil {
		t.Fatalf("CancelHandleDrag3D on prefab left ObjectOverride.Path3D = %+v, want nil", ov.Path3D)
	}

	// Active prefab live drag + InsertPath3DPoint / RemovePath3DPoint / SetPath3DPoint must cancel drag BEFORE reading points!
	origObj, _ := ped.FindResolvedObject(instRailID)
	origP1 := origObj.Path3D.Points[1].P
	if got := ped.BeginHandleDrag3D(sx, sy, 800, 600); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D live-edit = %v, want Handle3DPathKnot", got)
	}
	ped.UpdateHandleDrag3D(sx+90, sy-50)
	// While drag is active (knot 1 temporarily moved), insert a knot on segment 0: knot 1 must revert to origP1, NOT bake the cancelled drag!
	if err := ped.InsertPath3DPoint(instRailID, 0, 0.5); err != nil {
		t.Fatalf("InsertPath3DPoint during active prefab drag: %v", err)
	}
	pObj, _ := ped.FindResolvedObject(instRailID)
	if len(pObj.Path3D.Points) != 4 || pObj.Path3D.Points[2].P != origP1 {
		t.Fatalf("InsertPath3DPoint baked stale cancelled drag: len=%d p2=%v want p2=%v", len(pObj.Path3D.Points), pObj.Path3D.Points[2].P, origP1)
	}
	ped.Undo()

	// Start curve-insert drag (4 live points) on prefab, then call RemovePath3DPoint(instRailID, 3) -> must cancel insert drag first so index 3 is out of range on the restored 3-point path!
	midPt := evalCubic3DTest(origObj.Path3D.Points[0].P, add3Test(origObj.Path3D.Points[0].P, origObj.Path3D.Points[0].Out), add3Test(origObj.Path3D.Points[1].P, origObj.Path3D.Points[1].In), origObj.Path3D.Points[1].P, 0.5)
	mx, my, _, mVis := ped.Camera3D.Project([3]float32{float32(midPt[0]), float32(midPt[1]), float32(midPt[2])}, 800, 600)
	if !mVis {
		t.Fatal("prefab midpoint not visible")
	}
	if got := ped.BeginHandleDrag3D(mx, my, 800, 600); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D curve-insert on prefab = %v, want Handle3DPathKnot", got)
	}
	if err := ped.RemovePath3DPoint(instRailID, 3); err == nil {
		t.Fatal("RemovePath3DPoint(3) during cancelled insert drag succeeded against stale 4-point slice, want out-of-range error")
	}
	pObj, _ = ped.FindResolvedObject(instRailID)
	if len(pObj.Path3D.Points) != 3 {
		t.Fatalf("len(Points) after cancelled insert drag = %d, want 3", len(pObj.Path3D.Points))
	}

	// Start knot drag on prefab, then call SetPath3DPoint on knot 2 -> must restore knot 1 first and only modify knot 2.
	if got := ped.BeginHandleDrag3D(sx, sy, 800, 600); got != editor.Handle3DPathKnot {
		t.Fatalf("BeginHandleDrag3D set-point = %v, want Handle3DPathKnot", got)
	}
	ped.UpdateHandleDrag3D(sx+80, sy-40)
	pt2 := sceneformat.Path3DPoint{P: [3]float32{5, 0, 0}, In: [3]float32{-1, 1, 0}}
	if err := ped.SetPath3DPoint(instRailID, 2, pt2); err != nil {
		t.Fatalf("SetPath3DPoint during active prefab drag: %v", err)
	}
	pObj, _ = ped.FindResolvedObject(instRailID)
	if pObj.Path3D.Points[1].P != origP1 || pObj.Path3D.Points[2].P != pt2.P {
		t.Fatalf("SetPath3DPoint during drag left p1=%v (want %v) p2=%v (want %v)", pObj.Path3D.Points[1].P, origP1, pObj.Path3D.Points[2].P, pt2.P)
	}

	// 2. HandleViewport3DPressWithModifiers priority (Light handle beats Path3D insert) & LookThroughCamera3D guard.
	ed, _ := newPath3DTestEditor(t, false)
	comboID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID: "combo_light_path",
		Light: &sceneformat.LightDoc{
			Kind:  sceneformat.LightPoint,
			Range: 2,
		},
		Path3D: &sceneformat.Path3DDoc{
			Points: []sceneformat.Path3DPoint{
				{P: [3]float32{0, 0, 0}},
				{P: [3]float32{4, 0, 0}},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject combo_light_path: %v", err)
	}
	ed.SelectObject(comboID)
	// Point light range handle sits at (2, 0, 0), directly on top of the Path3D segment midpoint!
	rangePos, ok := ed.HandlePosition3D(editor.Handle3DLightRange)
	if !ok {
		t.Fatal("HandlePosition3D(Handle3DLightRange) returned false")
	}
	rx, ry, _, rVis := ed.Camera3D.Project(rangePos, 800, 600)
	if !rVis {
		t.Fatal("light range handle not visible")
	}
	if kind := ed.PickHandle3D(rx, ry, 800, 600); kind != editor.Handle3DLightRange {
		t.Fatalf("PickHandle3D at overlapping light range / curve midpoint = %v, want Handle3DLightRange", kind)
	}
	ed.HandleViewport3DPress(rx, ry, 800, 600)
	comboObj, _ := ed.FindResolvedObject(comboID)
	if len(comboObj.Path3D.Points) != 2 {
		t.Fatalf("HandleViewport3DPress on Handle3DLightRange inserted a Path3D knot (len=%d), want 2", len(comboObj.Path3D.Points))
	}

	// LookThroughCamera3D guard on object carrying both Camera and Path3D.
	camPathID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID:   "cam_path",
		PosZ: 8,
		Camera: &sceneformat.Camera3DDoc{
			Current: true,
		},
		Path3D: &sceneformat.Path3DDoc{
			Points: []sceneformat.Path3DPoint{
				{P: [3]float32{-2, 0, -5}},
				{P: [3]float32{2, 0, -5}},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject cam_path: %v", err)
	}
	ed.SelectObject(camPathID)
	ed.SetLookThroughCamera3D(true)
	if _, camID, ok := ed.ActiveSceneCamera3D(800, 600); !ok || camID != camPathID {
		t.Fatalf("ActiveSceneCamera3D = (%q, %v), want (%q, true)", camID, ok, camPathID)
	}
	// Center of screen hits the segment midpoint at world (0, 0, 3), directly in front of cam_path.
	if kind := ed.PickHandle3D(400, 300, 800, 600); kind != editor.Handle3DNone {
		t.Fatalf("PickHandle3D while looking through own camera = %v, want Handle3DNone", kind)
	}
	ed.HandleViewport3DPress(400, 300, 800, 600)
	camObj, _ := ed.FindResolvedObject(camPathID)
	if len(camObj.Path3D.Points) != 2 {
		t.Fatalf("HandleViewport3DPress while looking through own camera inserted knot (len=%d), want 2", len(camObj.Path3D.Points))
	}
	ed.SetLookThroughCamera3D(false)

	// 3. Edge geometry: coincident knots, Tilt: 180°, and dragging a tangent handle to exact (0, 0, 0).
	coincID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID: "coincident_path",
		Path3D: &sceneformat.Path3DDoc{
			Points: []sceneformat.Path3DPoint{
				{P: [3]float32{1, 1, 1}},
				{P: [3]float32{1, 1, 1}},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject coincident_path: %v", err)
	}
	ed.SelectObject(coincID)
	for i, s := range ed.SamplePath3DWorld(coincID, 8) {
		for axis := range 3 {
			if math.IsNaN(float64(s.Pos[axis])) || math.IsInf(float64(s.Pos[axis]), 0) {
				t.Fatalf("coincident sample %d non-finite Pos: %v", i, s.Pos)
			}
		}
	}
	ed.DrawViewport3D(core.NewDrawing(nil), core.Size{Width: 800, Height: 600})

	tilt180ID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{
		ID: "tilt_180",
		Path3D: &sceneformat.Path3DDoc{
			Points: []sceneformat.Path3DPoint{
				{P: [3]float32{0, 0, 0}, Out: [3]float32{1, 0, 0}, Tilt: 0},
				{P: [3]float32{4, 0, 0}, In: [3]float32{-1, 0, 0}, Tilt: 180},
			},
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject tilt_180: %v", err)
	}
	ts180 := ed.SamplePath3DWorld(tilt180ID, 12)
	u0, uEnd := ts180[0].Up, ts180[len(ts180)-1].Up
	dot180 := float64(u0[0]*uEnd[0] + u0[1]*uEnd[1] + u0[2]*uEnd[2])
	if !(math.Abs(dot180+1) <= 1e-3) {
		t.Fatalf("180-deg tilt dot(Up0, UpEnd) = %v, want -1 (u0=%v uEnd=%v)", dot180, u0, uEnd)
	}

	// Drag Out handle directly onto knot P (exact zero tangent).
	ed.SelectObject(tilt180ID)
	var knot0H, out0H editor.Path3DHandle
	for _, h := range ed.Path3DHandles() {
		if h.Kind == editor.Handle3DPathKnot && h.Index == 0 {
			knot0H = h
		}
		if h.Kind == editor.Handle3DPathOut && h.Index == 0 {
			out0H = h
		}
	}
	kx0, ky0, _, _ := ed.Camera3D.Project(knot0H.WorldPos, 800, 600)
	ox0, oy0, _, _ := ed.Camera3D.Project(out0H.WorldPos, 800, 600)
	ed.SetSnapSettings(editor.SnapSettings{Grid: true, GridSize: 1})
	if got := ed.BeginHandleDrag3D(ox0, oy0, 800, 600); got != editor.Handle3DPathOut {
		t.Fatalf("BeginHandleDrag3D(out0) = %v, want Handle3DPathOut", got)
	}
	ed.UpdateHandleDrag3D(kx0, ky0)
	// Handle stays exposed in Path3DHandles() while dragging even at zero offset.
	foundZeroWhileDragging := false
	for _, h := range ed.Path3DHandles() {
		if h.Kind == editor.Handle3DPathOut && h.Index == 0 {
			foundZeroWhileDragging = true
		}
	}
	if !foundZeroWhileDragging {
		t.Fatal("dragging Out handle to (0,0,0) hid handle mid-drag")
	}
	if !ed.EndHandleDrag3D() {
		t.Fatal("EndHandleDrag3D zero-tangent returned false")
	}
	t180Obj, _ := ed.FindResolvedObject(tilt180ID)
	if t180Obj.Path3D.Points[0].Out != ([3]float32{0, 0, 0}) {
		t.Fatalf("zero-tangent Out = %v, want [0 0 0]", t180Obj.Path3D.Points[0].Out)
	}
	ed.SetSnapSettings(editor.DefaultSnapSettings())

	// 4. Inspector inspectedKnot persistence across section remounts in ViewMode2D (when SelectedPath3DPoint is inactive).
	ed2, id2 := newPath3DTestEditor(t, false)
	ed2.SetViewMode(editor.ViewMode2D)
	ed2.SelectObject(id2)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed2)
	}, nsgotest.Size(1280, 1400))
	app.Press("id:inspector-path3d-knot-2")
	app.Settle()
	app.Press("id:inspector-path3d-add-pt")
	app.Settle()
	// After adding knot #3 in ViewMode2D (triggering |PT:3 -> |PT:4 remount), removing should delete knot #3 (not knot #0!).
	oBeforeRem, _ := ed2.FindResolvedObject(id2)
	origKnot0Pos := oBeforeRem.Path3D.Points[0].P
	app.Press("id:inspector-path3d-remove-pt-of-4")
	app.Settle()
	oAfterRem, _ := ed2.FindResolvedObject(id2)
	if len(oAfterRem.Path3D.Points) != 3 {
		t.Fatalf("len(Points) after 2D inspector remove = %d, want 3", len(oAfterRem.Path3D.Points))
	}
	if oAfterRem.Path3D.Points[0].P != origKnot0Pos {
		t.Fatalf("2D inspector remount reset inspectedKnot to #0 and deleted knot #0! p0=%v want %v", oAfterRem.Path3D.Points[0].P, origKnot0Pos)
	}
}
