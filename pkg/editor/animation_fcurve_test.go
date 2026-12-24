package editor_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func newFCurveTestEditor(t *testing.T) *editor.Editor {
	t.Helper()
	ed := newTestEditor(t)
	if err := ed.NewClip("hero", "CurveTest", 2*time.Second); err != nil {
		t.Fatalf("NewClip: %v", err)
	}
	addKey := func(prop string, at time.Duration, val float64) (int, int) {
		t.Helper()
		tr, k, err := ed.KeyProperty("", prop, at)
		if err != nil {
			t.Fatalf("KeyProperty(%s, %v): %v", prop, at, err)
		}
		if err := ed.SetKeyValue(tr, k, val); err != nil {
			t.Fatalf("SetKeyValue(%s, %v): %v", prop, val, err)
		}
		return tr, k
	}
	addKey("x", 0, 0)
	addKey("x", time.Second, 100)
	addKey("x", 2*time.Second, 200)
	addKey("y", 0, 10)
	addKey("y", 2*time.Second, 50)
	return ed
}

// #4405 Acceptance: Switching a key to InterpBezier initializes smooth non-nil Auto tangents
// and produces non-linear cubic interpolation when evaluated by resource.Track and animclip.
func TestFCurveSwitchToBezierInitializesAutoTangentsAndNonLinearEval(t *testing.T) {
	ed := newFCurveTestEditor(t)

	// Before switching, keys have linear interp and nil handles.
	before := ed.Clip()
	if before.Tracks[0].Keys[0].In != nil || before.Tracks[0].Keys[0].Out != nil {
		t.Fatalf("expected nil initial handles on linear key, got in=%v out=%v", before.Tracks[0].Keys[0].In, before.Tracks[0].Keys[0].Out)
	}

	if err := ed.SetKeyInterp(0, 0, resource.InterpBezier); err != nil {
		t.Fatalf("SetKeyInterp(InterpBezier): %v", err)
	}

	clip := ed.Clip()
	k0 := clip.Tracks[0].Keys[0]
	k1 := clip.Tracks[0].Keys[1]
	if k0.Interp != resource.InterpBezier {
		t.Fatalf("k0.Interp = %q, want bezier", k0.Interp)
	}
	if k0.In == nil || k0.Out == nil {
		t.Fatalf("switching to InterpBezier did not initialize k0 In/Out handles: in=%v out=%v", k0.In, k0.Out)
	}
	if !(k0.In[0] <= 0) || !(k0.Out[0] > 0) {
		t.Fatalf("k0 handle dt sign invalid: in=%v out=%v", *k0.In, *k0.Out)
	}
	if k1.In == nil || !(k1.In[0] < 0) {
		t.Fatalf("switching k0 to InterpBezier did not initialize k1.In handle: %v", k1.In)
	}
	if ed.KeyHandleMode(0, 0) != editor.FCurveHandleAuto {
		t.Fatalf("KeyHandleMode(0, 0) = %q, want auto", ed.KeyHandleMode(0, 0))
	}

	// Evaluate at t=0.25s: linear chord would be 25.0; smooth cubic Bezier starts flat and must differ meaningfully.
	trVal := clip.Tracks[0].Eval(0.25)
	if !(math.Abs(float64(trVal)-25.0) >= 2.0) {
		t.Fatalf("Bezier segment evaluated near linear chord at t=0.25: got %v, linear=25.0", trVal)
	}

	// Verify runtime animclip.Player matches resource.Track.Eval identically.
	sceneYAML, err := ed.SaveYAML()
	if err != nil {
		t.Fatalf("SaveYAML: %v", err)
	}
	doc, err := sceneformat.Parse(sceneYAML)
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	built, err := sceneformat.Build(doc, testResolver())
	if err != nil {
		t.Fatalf("Build scene: %v", err)
	}
	player, err := animclip.NewPlayer(clip, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	player.Seek(250 * time.Millisecond)
	if !(math.Abs(float64(built.Object("hero").Doc.X)-float64(trVal)) <= 1e-3) {
		t.Fatalf("animclip.Player X = %v, resource.Track.Eval = %v", built.Object("hero").Doc.X, trVal)
	}

	// Single-key clip gets flat non-nil tangents too.
	singleEd := newTestEditor(t)
	if err := singleEd.NewClip("hero", "Single", time.Second); err != nil {
		t.Fatal(err)
	}
	trIdx, kIdx, err := singleEd.KeyProperty("", "x", 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := singleEd.SetKeyInterp(trIdx, kIdx, resource.InterpBezier); err != nil {
		t.Fatalf("SetKeyInterp single key: %v", err)
	}
	sk := singleEd.Clip().Tracks[0].Keys[0]
	if sk.In == nil || sk.Out == nil || sk.In[1] != 0 || sk.Out[1] != 0 || !(sk.In[0] < 0) || !(sk.Out[0] > 0) {
		t.Fatalf("single-key Bezier handles not flat/valid: in=%v out=%v", sk.In, sk.Out)
	}

	// Undo restores linear interp and nil handles; Redo restores Bezier auto tangents.
	if !ed.Undo() {
		t.Fatal("Undo failed")
	}
	undone := ed.Clip()
	if undone.Tracks[0].Keys[0].Interp != "" || undone.Tracks[0].Keys[0].Out != nil {
		t.Fatalf("Undo did not restore linear/nil handles: %+v", undone.Tracks[0].Keys[0])
	}
	if !ed.Redo() {
		t.Fatal("Redo failed")
	}
	if ed.Clip().Tracks[0].Keys[0].Interp != resource.InterpBezier || ed.Clip().Tracks[0].Keys[0].Out == nil {
		t.Fatalf("Redo did not restore Bezier handles: %+v", ed.Clip().Tracks[0].Keys[0])
	}
}

func TestFCurveHandleModesValidationAndUndo(t *testing.T) {
	ed := newFCurveTestEditor(t)
	// Make track 0 key 0 and key 1 Bezier so key 1 has both In and Out active.
	if err := ed.SetKeyInterp(0, 0, resource.InterpBezier); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyInterp(0, 1, resource.InterpBezier); err != nil {
		t.Fatal(err)
	}

	// 1. Auto mode: moving neighbor key 2 value recomputes key 1's Auto tangents smoothly.
	k1Before := ed.Clip().Tracks[0].Keys[1]
	if err := ed.SetKeyValue(0, 2, 0); err != nil { // turns key 1 (100) into a local peak between 0 and 0 -> flat auto tangent!
		t.Fatalf("SetKeyValue neighbor: %v", err)
	}
	k1Peak := ed.Clip().Tracks[0].Keys[1]
	if k1Peak.Out == nil || k1Peak.Out[1] != 0 || k1Peak.In == nil || k1Peak.In[1] != 0 {
		t.Fatalf("Auto mode did not flatten peak tangents after neighbor moved: before=%+v after=%+v", k1Before, k1Peak)
	}
	if err := ed.SetKeyValue(0, 2, 200); err != nil { // restore monotonic ramp
		t.Fatal(err)
	}
	k1Ramp := ed.Clip().Tracks[0].Keys[1]
	if k1Ramp.Out == nil || !(k1Ramp.Out[1] > 0) || k1Ramp.In == nil || !(k1Ramp.In[1] < 0) {
		t.Fatalf("Auto mode did not recompute sloped tangents on monotonic ramp: in=%v out=%v", k1Ramp.In, k1Ramp.Out)
	}

	// 2. Aligned mode: dragging Out rotates In to exact opposite direction (collinear).
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleAligned); err != nil {
		t.Fatalf("SetKeyHandleMode(Aligned): %v", err)
	}
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatalf("BeginFCurveHandleDrag: %v", err)
	}
	if err := ed.UpdateFCurveHandleDrag(0.4, 80); err != nil {
		t.Fatalf("UpdateFCurveHandleDrag: %v", err)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatalf("EndFCurveHandleDrag: %v", err)
	}
	k1Aligned := ed.Clip().Tracks[0].Keys[1]
	inLen := math.Hypot(float64(k1Aligned.In[0]), float64(k1Aligned.In[1]))
	outLen := math.Hypot(float64(k1Aligned.Out[0]), float64(k1Aligned.Out[1]))
	dot := (float64(k1Aligned.In[0])/inLen)*(float64(k1Aligned.Out[0])/outLen) +
		(float64(k1Aligned.In[1])/inLen)*(float64(k1Aligned.Out[1])/outLen)
	if !(dot <= -0.999) {
		t.Fatalf("Aligned handles not collinear opposite: in=%v out=%v dot=%v", *k1Aligned.In, *k1Aligned.Out, dot)
	}

	// 3. Broken mode: dragging Out leaves In completely untouched.
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleBroken); err != nil {
		t.Fatalf("SetKeyHandleMode(Broken): %v", err)
	}
	savedIn := *ed.Clip().Tracks[0].Keys[1].In
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(0.25, -45); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatal(err)
	}
	k1Broken := ed.Clip().Tracks[0].Keys[1]
	if *k1Broken.In != savedIn {
		t.Fatalf("Broken mode modified In handle: got %v, want %v", *k1Broken.In, savedIn)
	}
	if k1Broken.Out[0] != 0.25 || k1Broken.Out[1] != -45 {
		t.Fatalf("Broken mode Out = %v, want [0.25 -45]", *k1Broken.Out)
	}

	// 4. Free mode: dragging In leaves Out completely untouched.
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleFree); err != nil {
		t.Fatalf("SetKeyHandleMode(Free): %v", err)
	}
	savedOut := *ed.Clip().Tracks[0].Keys[1].Out
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleIn); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(-0.5, 60); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatal(err)
	}
	k1Free := ed.Clip().Tracks[0].Keys[1]
	if *k1Free.Out != savedOut {
		t.Fatalf("Free mode modified Out handle: got %v, want %v", *k1Free.Out, savedOut)
	}
	if k1Free.In[0] != -0.5 || k1Free.In[1] != 60 {
		t.Fatalf("Free mode In = %v, want [-0.5 60]", *k1Free.In)
	}

	// 5. Flat mode: zeroes slope (dv == 0) immediately and during drag.
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleFlat); err != nil {
		t.Fatalf("SetKeyHandleMode(Flat): %v", err)
	}
	k1Flat := ed.Clip().Tracks[0].Keys[1]
	if k1Flat.In[1] != 0 || k1Flat.Out[1] != 0 {
		t.Fatalf("Flat mode did not zero slopes: in=%v out=%v", *k1Flat.In, *k1Flat.Out)
	}
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(0.6, 123.4); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatal(err)
	}
	k1FlatAfter := ed.Clip().Tracks[0].Keys[1]
	if k1FlatAfter.Out[1] != 0 || k1FlatAfter.Out[0] != 0.6 {
		t.Fatalf("Flat drag did not clamp dv to 0: out=%v", *k1FlatAfter.Out)
	}

	// 6. Monotonic X clamping during drag: Out > segDt clamps to <= segDt; Out < 0 clamps to 0; In > 0 clamps to 0; In < -segDt clamps to >= -segDt.
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleFree); err != nil {
		t.Fatal(err)
	}
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(5.0, 20); err != nil { // segDt is 1.0
		t.Fatal(err)
	}
	if got := ed.Clip().Tracks[0].Keys[1].Out[0]; !(got <= 1.0) || !(got >= 0.999) {
		t.Fatalf("Out dt past next key not clamped to segDt=1.0: got %v", got)
	}
	if err := ed.UpdateFCurveHandleDrag(-2.0, 20); err != nil {
		t.Fatal(err)
	}
	if got := ed.Clip().Tracks[0].Keys[1].Out[0]; got != 0 {
		t.Fatalf("negative Out dt not clamped to 0: got %v", got)
	}
	ed.CancelFCurveDrag()

	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleIn); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(-5.0, 10); err != nil {
		t.Fatal(err)
	}
	if got := ed.Clip().Tracks[0].Keys[1].In[0]; !(got >= -1.0) || !(got <= -0.999) {
		t.Fatalf("In dt before prev key not clamped to -1.0: got %v", got)
	}
	if err := ed.UpdateFCurveHandleDrag(2.0, 10); err != nil {
		t.Fatal(err)
	}
	if got := ed.Clip().Tracks[0].Keys[1].In[0]; got != 0 {
		t.Fatalf("positive In dt not clamped to 0: got %v", got)
	}
	ed.CancelFCurveDrag()

	// 7. NaN / Inf & sign rejection on SetKeyHandles and UpdateFCurveHandleDrag.
	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))
	if err := ed.SetKeyHandles(0, 1, &[2]float32{nan32, 0}, nil); err == nil {
		t.Fatal("SetKeyHandles accepted NaN In")
	}
	if err := ed.SetKeyHandles(0, 1, nil, &[2]float32{0.2, inf32}); err == nil {
		t.Fatal("SetKeyHandles accepted Inf Out")
	}
	if err := ed.SetKeyHandles(0, 1, &[2]float32{0.1, 0}, nil); err == nil {
		t.Fatal("SetKeyHandles accepted positive In[0]")
	}
	if err := ed.SetKeyHandles(0, 1, nil, &[2]float32{-0.1, 0}); err == nil {
		t.Fatal("SetKeyHandles accepted negative Out[0]")
	}
	if err := ed.SetKeyHandles(0, 1, nil, &[2]float32{2.0, 0}); err == nil {
		t.Fatal("SetKeyHandles accepted Out[0] reaching past next key")
	}
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(nan32, 0); err == nil {
		t.Fatal("UpdateFCurveHandleDrag accepted NaN")
	}
	if err := ed.UpdateFCurveHandleDrag(0.2, inf32); err == nil {
		t.Fatal("UpdateFCurveHandleDrag accepted Inf")
	}
	ed.CancelFCurveDrag()

	// 8. Zero-delta drag pushes ZERO undo entries!
	undoBefore := ed.History.Index()
	curOut := *ed.Clip().Tracks[0].Keys[1].Out
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(curOut[0], curOut[1]); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatal(err)
	}
	if ed.History.Index() != undoBefore {
		t.Fatalf("zero-delta handle drag pushed undo entry: before=%d after=%d", undoBefore, ed.History.Index())
	}

	// 9. Multi-update handle drag coalesces to ONE undo entry and undoes/redoes cleanly.
	beforeDragOut := *ed.Clip().Tracks[0].Keys[1].Out
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(0.1, 10); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(0.2, 20); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(0.35, 42); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatal(err)
	}
	if ed.History.Index() != undoBefore+1 {
		t.Fatalf("coalesced handle drag pushed %d entries, want 1", ed.History.Index()-undoBefore)
	}
	if !ed.Undo() {
		t.Fatal("Undo handle drag failed")
	}
	if got := *ed.Clip().Tracks[0].Keys[1].Out; got != beforeDragOut {
		t.Fatalf("after Undo Out = %v, want %v", got, beforeDragOut)
	}
	if !ed.Redo() {
		t.Fatal("Redo handle drag failed")
	}
	if got := *ed.Clip().Tracks[0].Keys[1].Out; got != ([2]float32{0.35, 42}) {
		t.Fatalf("after Redo Out = %v, want [0.35 42]", got)
	}
}

func TestFCurveMultiKeyBoxSelectDragAndCancellation(t *testing.T) {
	ed := newFCurveTestEditor(t)

	// Box-select keys around t in [0, 1.1], value in [0, 110]: matches (0,0), (0,1), and (1,0).
	sel := ed.BoxSelectFCurveKeys(0, 1.1, 0, 110, false)
	if len(sel) != 3 {
		t.Fatalf("BoxSelectFCurveKeys matched %v (len %d), want 3 keys", sel, len(sel))
	}

	// Hide track 1 -> box-select skips hidden tracks.
	ed.SetFCurveTrackVisible(1, false)
	selVisible := ed.BoxSelectFCurveKeys(0, 1.1, 0, 110, false)
	if len(selVisible) != 2 {
		t.Fatalf("BoxSelectFCurveKeys with track 1 hidden matched %v, want 2 keys", selVisible)
	}
	ed.SetFCurveTrackVisible(1, true)

	// Additive box-select adds track 1 key 1 (t=2, v=50).
	selAdd := ed.BoxSelectFCurveKeys(1.9, 2.1, 40, 60, true)
	if len(selAdd) != 3 {
		t.Fatalf("additive BoxSelectFCurveKeys matched %v, want 3 keys", selAdd)
	}

	// Zero-delta key drag pushes zero undo entries.
	undoBefore := ed.History.Index()
	if err := ed.BeginFCurveKeyDrag(selAdd); err != nil {
		t.Fatalf("BeginFCurveKeyDrag: %v", err)
	}
	if err := ed.UpdateFCurveKeyDrag(0, 0); err != nil {
		t.Fatalf("UpdateFCurveKeyDrag(0,0): %v", err)
	}
	if err := ed.EndFCurveKeyDrag(); err != nil {
		t.Fatalf("EndFCurveKeyDrag: %v", err)
	}
	if ed.History.Index() != undoBefore {
		t.Fatalf("zero-delta key drag pushed undo entry: before=%d after=%d", undoBefore, ed.History.Index())
	}

	// Multi-key drag moves all selected keys in time & value as ONE coalesced undo entry.
	ed.SetSelectedFCurveKeys([]editor.FCurveKeyRef{{Track: 0, Key: 1}, {Track: 1, Key: 0}})
	if err := ed.BeginFCurveKeyDrag(nil); err != nil {
		t.Fatalf("BeginFCurveKeyDrag: %v", err)
	}
	if err := ed.UpdateFCurveKeyDrag(0.1, 5); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveKeyDrag(0.25, 15); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndFCurveKeyDrag(); err != nil {
		t.Fatal(err)
	}
	if ed.History.Index() != undoBefore+1 {
		t.Fatalf("multi-key drag pushed %d undo entries, want 1", ed.History.Index()-undoBefore)
	}
	clip := ed.Clip()
	if !(math.Abs(float64(clip.Tracks[0].Keys[1].Time)-1.25) <= 1e-4) || clip.Tracks[0].Keys[1].Value != 115 {
		t.Fatalf("moved (0,1) = (%v, %v), want (1.25, 115)", clip.Tracks[0].Keys[1].Time, clip.Tracks[0].Keys[1].Value)
	}
	if !(math.Abs(float64(clip.Tracks[1].Keys[0].Time)-0.25) <= 1e-4) || clip.Tracks[1].Keys[0].Value != 25 {
		t.Fatalf("moved (1,0) = (%v, %v), want (0.25, 25)", clip.Tracks[1].Keys[0].Time, clip.Tracks[1].Keys[0].Value)
	}

	// Undo restores all moved keys at once.
	if !ed.Undo() {
		t.Fatal("Undo multi-key drag failed")
	}
	restored := ed.Clip()
	if restored.Tracks[0].Keys[1].Time != 1 || restored.Tracks[0].Keys[1].Value != 100 ||
		restored.Tracks[1].Keys[0].Time != 0 || restored.Tracks[1].Keys[0].Value != 10 {
		t.Fatalf("Undo did not restore multi-key drag: t0k1=%+v t1k0=%+v", restored.Tracks[0].Keys[1], restored.Tracks[1].Keys[0])
	}

	// Programmatic edit while a drag is active cleanly cancels the stale drag first!
	if err := ed.BeginFCurveKeyDrag([]editor.FCurveKeyRef{{Track: 0, Key: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveKeyDrag(0.4, 99); err != nil {
		t.Fatal(err)
	}
	if !ed.FCurveDragging() {
		t.Fatal("expected FCurveDragging() == true")
	}
	// Now programmatically set key value on track 1 key 0: stale drag on track 0 key 1 must be rolled back first!
	if err := ed.SetKeyValue(1, 0, 33); err != nil {
		t.Fatalf("SetKeyValue during drag: %v", err)
	}
	if ed.FCurveDragging() {
		t.Fatal("SetKeyValue did not cancel active F-Curve drag")
	}
	afterProg := ed.Clip()
	if afterProg.Tracks[0].Keys[1].Time != 1 || afterProg.Tracks[0].Keys[1].Value != 100 {
		t.Fatalf("stale drag leaked into programmatic edit: t0k1=%+v", afterProg.Tracks[0].Keys[1])
	}
	if afterProg.Tracks[1].Keys[0].Value != 33 {
		t.Fatalf("programmatic edit lost: t1k0.Value = %v, want 33", afterProg.Tracks[1].Keys[0].Value)
	}
}

func TestFCurveViewportZoomPanFitRoundTrip(t *testing.T) {
	ed := newFCurveTestEditor(t)
	ed.FitFCurveAll()
	vp := ed.FCurveViewport()
	if !vp.Valid() {
		t.Fatalf("FitFCurveAll produced invalid viewport: %+v", vp)
	}
	// Coordinate round-trips.
	const w, h float32 = 400, 200
	for _, sampleT := range []float64{0, 0.5, 1.0, 2.0} {
		x := vp.TimeToX(sampleT, w)
		gotT := vp.XToTime(x, w)
		if !(math.Abs(gotT-sampleT) <= 1e-4) {
			t.Fatalf("TimeToX/XToTime round-trip %v -> %v -> %v", sampleT, x, gotT)
		}
	}
	for _, sampleV := range []float64{0, 50, 100, 200} {
		y := vp.ValueToY(sampleV, h)
		gotV := vp.YToValue(y, h)
		if !(math.Abs(gotV-sampleV) <= 1e-4) {
			t.Fatalf("ValueToY/YToValue round-trip %v -> %v -> %v", sampleV, y, gotV)
		}
	}

	// Zoom around anchor preserves anchor pixel position!
	anchorT, anchorV := 1.0, 100.0
	anchorXBefore := vp.TimeToX(anchorT, w)
	anchorYBefore := vp.ValueToY(anchorV, h)
	ed.ZoomFCurve(0.5, 0.5, anchorT, anchorV)
	vpZoom := ed.FCurveViewport()
	if !(math.Abs(float64(vpZoom.TimeToX(anchorT, w)-anchorXBefore)) <= 1e-2) ||
		!(math.Abs(float64(vpZoom.ValueToY(anchorV, h)-anchorYBefore)) <= 1e-2) {
		t.Fatalf("ZoomFCurve shifted anchor pixel: before=(%v,%v) after=(%v,%v)",
			anchorXBefore, anchorYBefore, vpZoom.TimeToX(anchorT, w), vpZoom.ValueToY(anchorV, h))
	}

	// Pan shifts domain identically.
	ed.PanFCurve(0.5, -25)
	vpPan := ed.FCurveViewport()
	if !(math.Abs((vpPan.TimeMin-vpZoom.TimeMin)-0.5) <= 1e-6) || !(math.Abs((vpPan.ValueMin-vpZoom.ValueMin)-(-25)) <= 1e-6) {
		t.Fatalf("PanFCurve delta mismatch: before=%+v after=%+v", vpZoom, vpPan)
	}

	// FitFCurveSelected frames only selected key(s).
	ed.SetSelectedFCurveKeys([]editor.FCurveKeyRef{{Track: 1, Key: 0}, {Track: 1, Key: 1}})
	ed.FitFCurveSelected()
	vpSel := ed.FCurveViewport()
	if !(vpSel.ValueMin <= 10) || !(vpSel.ValueMax >= 50) || !(vpSel.ValueMax <= 120) {
		t.Fatalf("FitFCurveSelected did not frame track 1 [10,50]: %+v", vpSel)
	}
}

func TestFCurveYAMLRoundTripAndRuntimePlayback(t *testing.T) {
	ed := newFCurveTestEditor(t)
	if err := ed.SetKeyInterp(0, 0, resource.InterpBezier); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyHandles(0, 0, nil, &[2]float32{0.2, 85}); err != nil {
		t.Fatalf("SetKeyHandles k0: %v", err)
	}
	if err := ed.SetKeyHandles(0, 1, &[2]float32{-0.2, 20}, nil); err != nil {
		t.Fatalf("SetKeyHandles k1: %v", err)
	}

	yaml1, err := ed.SaveClipYAML()
	if err != nil {
		t.Fatalf("SaveClipYAML: %v", err)
	}
	if !bytes.Contains(yaml1, []byte("interp: bezier")) || !bytes.Contains(yaml1, []byte("out:")) || !bytes.Contains(yaml1, []byte("in:")) {
		t.Fatalf("saved clip YAML missing bezier handles:\n%s", yaml1)
	}

	// Deterministic reload -> re-save round-trip.
	reopened := newTestEditor(t)
	if err := reopened.OpenClipYAML(yaml1, "hero"); err != nil {
		t.Fatalf("OpenClipYAML: %v", err)
	}
	yaml2, err := reopened.SaveClipYAML()
	if err != nil {
		t.Fatalf("SaveClipYAML reopened: %v", err)
	}
	if !bytes.Equal(yaml1, yaml2) {
		t.Fatalf("YAML changed across save/reload round-trip:\n%s\n---\n%s", yaml1, yaml2)
	}

	// Runtime animclip playback matches editor preview across the cubic Bezier segment.
	parsed, err := resource.ParseAs[*resource.Animation](yaml1)
	if err != nil {
		t.Fatalf("ParseAs Animation: %v", err)
	}
	sceneYAML, _ := ed.SaveYAML()
	doc, _ := sceneformat.Parse(sceneYAML)
	built, _ := sceneformat.Build(doc, testResolver())
	player, err := animclip.NewPlayer(parsed, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	for _, ms := range []int{0, 150, 350, 500, 750, 1000} {
		at := time.Duration(ms) * time.Millisecond
		player.Seek(at)
		ed.SeekClip(at)
		gotPlayer := built.Object("hero").Doc.X
		gotEditor := ed.ActiveScene().Object("hero").Doc.X
		if !(math.Abs(float64(gotPlayer-gotEditor)) <= 1e-3) {
			t.Fatalf("at %v player X=%v != editor preview X=%v", at, gotPlayer, gotEditor)
		}
		if ms == 500 && !(math.Abs(float64(gotPlayer)-50.0) >= 5.0) {
			t.Fatalf("at 500ms expected non-linear Bezier curve value away from 50.0, got %v", gotPlayer)
		}
	}
}

func TestFCurveUIViewToggleAndThemeSwitch(t *testing.T) {
	ed := newFCurveTestEditor(t)
	ed.SelectClipKey(0, 0)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))

	// Switch key 0 to Bezier via the quick interp toggle button.
	if !app.Exists("id:anim-interp-bezier") {
		t.Fatal("missing id:anim-interp-bezier button")
	}
	app.Press("id:anim-interp-bezier")
	if ed.Clip().Tracks[0].Keys[0].Interp != resource.InterpBezier || ed.Clip().Tracks[0].Keys[0].Out == nil {
		t.Fatalf("pressing anim-interp-bezier did not initialize Bezier handles: %+v", ed.Clip().Tracks[0].Keys[0])
	}

	// Switch from Dope Sheet to F-Curve Graph view.
	if !app.Exists("id:anim-view-fcurve") {
		t.Fatal("missing id:anim-view-fcurve toggle")
	}
	app.Press("id:anim-view-fcurve")
	if ed.AnimationViewMode() != editor.AnimationViewFCurve {
		t.Fatalf("AnimationViewMode = %v, want AnimationViewFCurve", ed.AnimationViewMode())
	}
	if !app.Exists("id:fcurve-canvas") || !app.Exists("id:fcurve-toolbar") {
		t.Fatalf("F-Curve canvas or toolbar did not mount: canvas=%t toolbar=%t",
			app.Exists("id:fcurve-canvas"), app.Exists("id:fcurve-toolbar"))
	}

	// Canvas renders curves, grid, playhead, diamonds, and handles in Dark theme.
	darkCanvas := app.Find("id:fcurve-canvas")
	if darkCanvas == nil || len(darkCanvas.Ops) < 10 {
		t.Fatalf("fcurve-canvas drew too few ops in dark mode: %v", darkCanvas)
	}

	// Toggle handle mode via UI button (Flat).
	app.Press("id:fcurve-handle-flat")
	if ed.KeyHandleMode(0, 0) != editor.FCurveHandleFlat {
		t.Fatalf("pressing fcurve-handle-flat did not switch mode to flat, got %q", ed.KeyHandleMode(0, 0))
	}

	// Toggle Auto Tangents button.
	app.Press("id:fcurve-auto-tangents")
	if ed.KeyHandleMode(0, 0) != editor.FCurveHandleAuto {
		t.Fatalf("pressing fcurve-auto-tangents did not switch mode to auto, got %q", ed.KeyHandleMode(0, 0))
	}

	// Toggle track visibility button.
	app.Press("id:fcurve-track-vis-1")
	if ed.FCurveTrackVisible(1) {
		t.Fatal("pressing fcurve-track-vis-1 did not hide track 1")
	}

	// Live switch Dark -> Light repaints F-Curve canvas with Light palette without remounting.
	app.SetEnvironment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   false,
		Locale: "en-US",
	})
	lightCanvas := app.Find("id:fcurve-canvas")
	if lightCanvas == nil || len(lightCanvas.Ops) == 0 {
		t.Fatal("fcurve-canvas drew 0 ops in light mode")
	}
	if lightCanvas.Ops[0].Color != theme.Light().Viewport {
		t.Fatalf("fcurve-canvas background in light mode = #%08X, want theme.Light().Viewport #%08X",
			uint32(lightCanvas.Ops[0].Color), uint32(theme.Light().Viewport))
	}

	// Toggle back to Dope Sheet.
	app.Press("id:anim-view-dopesheet")
	if ed.AnimationViewMode() != editor.AnimationViewDopeSheet {
		t.Fatalf("AnimationViewMode = %v, want AnimationViewDopeSheet", ed.AnimationViewMode())
	}
}

func TestFCurveCutsceneTrackIntegration(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	mustWrite("game.yaml", "version: 2\nname: CutsceneCurveTest\nid: dev.nsgo.cutscenecurvetest\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: stage\n  scenes:\n    - name: stage\n      path: scenes/stage.scene.yaml\n")
	mustWrite("scenes/stage.scene.yaml", `version: 2
name: stage
virtualWidth: 640
virtualHeight: 360
layers:
  - name: actors
    objects:
      - id: hero
        x: 0
        y: 0
`)
	animPath := mustWrite("anims/hero_move.animation.yaml", `type: animation
version: 1
name: HeroMove
length: 2
tracks:
  - property: x
    keys:
      - time: 0
        value: 0
      - time: 2
        value: 200
`)
	cutPath := mustWrite("cutscenes/intro.cutscene.yaml", `version: 2
kind: timeline
scene: scenes/stage.scene.yaml
length: 2s
tracks:
  - id: hero_anim
    kind: animation
    target: hero
    clips:
      - id: move_clip
        start: 0s
        duration: 2s
        animation: anims/hero_move.animation.yaml
`)

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := ed.OpenCutsceneFile(cutPath); err != nil {
		t.Fatalf("OpenCutsceneFile: %v", err)
	}
	if !ed.CutsceneHasCurveTracks() {
		t.Fatal("CutsceneHasCurveTracks() = false, want true for TrackAnimation clip")
	}

	// Open the cutscene's animation track clip in F-Curve mode.
	if err := ed.OpenCutsceneClipFCurve(0, 0); err != nil {
		t.Fatalf("OpenCutsceneClipFCurve: %v", err)
	}
	if ed.CutsceneViewMode() != editor.AnimationViewFCurve {
		t.Fatalf("CutsceneViewMode = %v, want AnimationViewFCurve", ed.CutsceneViewMode())
	}

	// Baseline linear cutscene preview at 0.5s: x == 50.
	ed.SeekCutscene(500 * time.Millisecond)
	if got := ed.CutscenePreviewScene().Object("hero").Doc.X; !(math.Abs(float64(got-50)) <= 1e-2) {
		t.Fatalf("linear cutscene hero X @ 0.5s = %v, want 50", got)
	}

	// Switch key 0 to Bezier and drag Out handle sharply upward so 0.5s X jumps well above 50!
	if err := ed.SetKeyInterp(0, 0, resource.InterpBezier); err != nil {
		t.Fatalf("SetKeyInterp: %v", err)
	}
	if err := ed.BeginFCurveHandleDrag(0, 0, editor.FCurveHandleOut); err != nil {
		t.Fatalf("BeginFCurveHandleDrag: %v", err)
	}
	if err := ed.UpdateFCurveHandleDrag(0.3, 180); err != nil {
		t.Fatalf("UpdateFCurveHandleDrag: %v", err)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatalf("EndFCurveHandleDrag: %v", err)
	}

	// Live cutscene preview immediately reflects the edited cubic Bezier curve via overlay FS.
	ed.SeekCutscene(500 * time.Millisecond)
	curvedX := ed.CutscenePreviewScene().Object("hero").Doc.X
	if !(curvedX > 70) {
		t.Fatalf("live cutscene preview did not reflect Bezier handle drag at 0.5s: got X=%v, want > 70", curvedX)
	}

	// Save edited animation clip back to disk and verify deterministic YAML round-trip.
	if err := ed.SaveClipFile(animPath); err != nil {
		t.Fatalf("SaveClipFile: %v", err)
	}
	diskYAML, err := os.ReadFile(animPath)
	if err != nil {
		t.Fatalf("ReadFile animPath: %v", err)
	}
	if !bytes.Contains(diskYAML, []byte("interp: bezier")) || !bytes.Contains(diskYAML, []byte("out:")) {
		t.Fatalf("saved cutscene animation YAML missing bezier handles:\n%s", diskYAML)
	}

	// Mount CutscenePanelView and verify the F-Curve toggle & canvas work inside the cutscene drawer.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1360, 860))
	if !app.Exists("id:cutscene-view-fcurve") || !app.Exists("id:fcurve-canvas") {
		t.Fatal("cutscene F-Curve toggle or canvas missing when CutsceneViewMode is FCurve")
	}
	app.Press("id:cutscene-view-timeline")
	if ed.CutsceneViewMode() != editor.AnimationViewDopeSheet {
		t.Fatalf("pressing cutscene-view-timeline did not return to timeline view")
	}
}

func TestFCurveKeyReorderMultiBoundaryAndModeSync(t *testing.T) {
	ed := newFCurveTestEditor(t)
	// Add a 4th key on track 0 so we have 4 keys at 0, 0.5, 1.0, 2.0.
	if _, _, err := ed.KeyProperty("", "x", 500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyValue(0, 1, 50); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := ed.SetKeyInterp(0, i, resource.InterpBezier); err != nil {
			t.Fatal(err)
		}
	}
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleBroken); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyHandleMode(0, 2, editor.FCurveHandleFlat); err != nil {
		t.Fatal(err)
	}

	// 1. Key reordering during drag + CancelFCurveDrag restores order, handles, modes, and selection.
	ed.SetSelectedFCurveKeys([]editor.FCurveKeyRef{{Track: 0, Key: 1}})
	origClip := ed.Clip()
	if err := ed.BeginFCurveKeyDrag(nil); err != nil {
		t.Fatal(err)
	}
	// Drag key 1 (t=0.5) past key 2 (t=1.0) to t=1.5 -> reorders into index 2.
	if err := ed.UpdateFCurveKeyDrag(1.0, 0); err != nil {
		t.Fatal(err)
	}
	if got := ed.SelectedFCurveKeys(); len(got) != 1 || got[0] != (editor.FCurveKeyRef{Track: 0, Key: 2}) {
		t.Fatalf("reordered drag selection = %v, want [(0,2)]", got)
	}
	if ed.KeyHandleMode(0, 2) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 1) != editor.FCurveHandleFlat {
		t.Fatalf("modes did not follow reordered keys during drag: k1=%q k2=%q", ed.KeyHandleMode(0, 1), ed.KeyHandleMode(0, 2))
	}
	if !ed.CancelFCurveDrag() {
		t.Fatal("CancelFCurveDrag returned false")
	}
	if ed.KeyHandleMode(0, 1) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 2) != editor.FCurveHandleFlat {
		t.Fatalf("CancelFCurveDrag did not restore modes: k1=%q k2=%q", ed.KeyHandleMode(0, 1), ed.KeyHandleMode(0, 2))
	}
	if got := ed.SelectedFCurveKeys(); len(got) != 1 || got[0] != (editor.FCurveKeyRef{Track: 0, Key: 1}) {
		t.Fatalf("CancelFCurveDrag did not restore selection: %v", got)
	}
	if ed.Clip().Tracks[0].Keys[1].Time != origClip.Tracks[0].Keys[1].Time {
		t.Fatalf("CancelFCurveDrag did not restore key time")
	}

	// 2. Commit reordered drag, then Undo/Redo restores order, handles, modes, and selection.
	if err := ed.BeginFCurveKeyDrag(nil); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveKeyDrag(1.0, 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndFCurveKeyDrag(); err != nil {
		t.Fatal(err)
	}
	if !ed.Undo() {
		t.Fatal("Undo reordered drag failed")
	}
	if got := ed.SelectedFCurveKeys(); len(got) != 1 || got[0] != (editor.FCurveKeyRef{Track: 0, Key: 1}) {
		t.Fatalf("Undo reordered drag did not restore selection: %v", got)
	}
	if ed.KeyHandleMode(0, 1) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 2) != editor.FCurveHandleFlat {
		t.Fatalf("Undo reordered drag did not restore modes: k1=%q k2=%q", ed.KeyHandleMode(0, 1), ed.KeyHandleMode(0, 2))
	}
	if !ed.Redo() {
		t.Fatal("Redo reordered drag failed")
	}
	if got := ed.SelectedFCurveKeys(); len(got) != 1 || got[0] != (editor.FCurveKeyRef{Track: 0, Key: 2}) {
		t.Fatalf("Redo reordered drag did not restore selection: %v", got)
	}
	if ed.KeyHandleMode(0, 2) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 1) != editor.FCurveHandleFlat {
		t.Fatalf("Redo reordered drag did not restore modes: k1=%q k2=%q", ed.KeyHandleMode(0, 1), ed.KeyHandleMode(0, 2))
	}
	ed.Undo() // back to 0, 0.5, 1.0, 2.0

	// 3. Multi-key drag of 3 keys hitting t=0 and t=clip.Length preserves exact relative spacing and never errors.
	three := []editor.FCurveKeyRef{{Track: 0, Key: 1}, {Track: 0, Key: 2}, {Track: 0, Key: 3}}
	if err := ed.BeginFCurveKeyDrag(three); err != nil {
		t.Fatal(err)
	}
	// Dragging left by -10s clamps group delta to -0.5s so (0.5, 1.0, 2.0) -> (0.0001?, wait key 0 is unmoved at 0!).
	// Key 0 is unmoved at t=0 and must NEVER be shifted!
	if err := ed.UpdateFCurveKeyDrag(-10.0, 0); err != nil {
		t.Fatalf("multi-key drag to t=0 failed: %v", err)
	}
	if got := ed.Clip().Tracks[0].Keys[0].Time; got != 0 {
		t.Fatalf("unmoved key 0 at t=0 was shifted to %v", got)
	}
	// Also test dragging 3 keys when key 0 IS included -> exact 0, 0.5, 1.0 spacing at t=0 and 1.0, 1.5, 2.0 at t=Length.
	ed.CancelFCurveDrag()
	firstThree := []editor.FCurveKeyRef{{Track: 0, Key: 0}, {Track: 0, Key: 1}, {Track: 0, Key: 2}}
	if err := ed.MoveFCurveKeys(firstThree, 10.0, 0); err != nil {
		t.Fatalf("MoveFCurveKeys 3 keys to clip.Length failed: %v", err)
	}
	// Wait: key 3 is unmoved at t=2.0, so let's drag all 4 keys to test exact spacing preservation at both ends!
	ed.Undo()
	// Create a clean 3-key track at 0.4, 0.9, 1.4 inside length 2.0.
	ed3 := newTestEditor(t)
	if err := ed3.NewClip("hero", "Spacing", 2*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, ms := range []int{400, 900, 1400} {
		if _, _, err := ed3.KeyProperty("", "x", time.Duration(ms)*time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	all3 := []editor.FCurveKeyRef{{Track: 0, Key: 0}, {Track: 0, Key: 1}, {Track: 0, Key: 2}}
	if err := ed3.MoveFCurveKeys(all3, -5.0, 0); err != nil {
		t.Fatalf("MoveFCurveKeys 3 keys left past 0: %v", err)
	}
	ks := ed3.Clip().Tracks[0].Keys
	if !(math.Abs(float64(ks[0].Time)-0.0) <= 1e-4) || !(math.Abs(float64(ks[1].Time)-0.5) <= 1e-4) || !(math.Abs(float64(ks[2].Time)-1.0) <= 1e-4) {
		t.Fatalf("left-boundary multi-key drag broke relative spacing: times=%v,%v,%v", ks[0].Time, ks[1].Time, ks[2].Time)
	}
	if err := ed3.MoveFCurveKeys(all3, 5.0, 0); err != nil {
		t.Fatalf("MoveFCurveKeys 3 keys right past length: %v", err)
	}
	ks = ed3.Clip().Tracks[0].Keys
	if !(math.Abs(float64(ks[0].Time)-1.0) <= 1e-4) || !(math.Abs(float64(ks[1].Time)-1.5) <= 1e-4) || !(math.Abs(float64(ks[2].Time)-2.0) <= 1e-4) {
		t.Fatalf("right-boundary multi-key drag broke relative spacing: times=%v,%v,%v", ks[0].Time, ks[1].Time, ks[2].Time)
	}

	// 4. MoveKey, DeleteKey, KeyProperty (inside Bezier segment with long handles), SetKeyHandles, and RemoveClipTrack sync modes & hiddenTracks.
	// Give key 0 a long Out handle (0.45s) inside [0, 0.5], then insert a key at 0.25s via KeyProperty!
	if err := ed.SetKeyHandles(0, 0, nil, &[2]float32{0.45, 25}); err != nil {
		t.Fatalf("SetKeyHandles long out: %v", err)
	}
	// SetKeyHandles must promote mode off Auto so neighbor edits do not overwrite user handle.
	if ed.KeyHandleMode(0, 0) == editor.FCurveHandleAuto {
		t.Fatalf("SetKeyHandles left key 0 in Auto mode")
	}
	if err := ed.SetKeyValue(0, 1, 80); err != nil {
		t.Fatal(err)
	}
	if got := *ed.Clip().Tracks[0].Keys[0].Out; got != ([2]float32{0.45, 25}) {
		t.Fatalf("neighbor edit overwrote SetKeyHandles handle: got %v, want [0.45 25]", got)
	}
	// Inserting a key at 0.25s inside [0, 0.5] must clamp key 0's 0.45s Out handle to <= 0.25s and shift modes!
	if _, kIns, err := ed.KeyProperty("", "x", 250*time.Millisecond); err != nil || kIns != 1 {
		t.Fatalf("KeyProperty inside long Bezier segment failed: k=%d err=%v", kIns, err)
	}
	if got := ed.Clip().Tracks[0].Keys[0].Out[0]; !(got <= 0.25+1e-5) {
		t.Fatalf("KeyProperty did not clamp long Out handle: got %v", got)
	}
	// Old key 1 (Broken) shifted to index 2; old key 2 (Flat) shifted to index 3.
	if ed.KeyHandleMode(0, 2) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 3) != editor.FCurveHandleFlat {
		t.Fatalf("KeyProperty did not shift modes: k2=%q k3=%q", ed.KeyHandleMode(0, 2), ed.KeyHandleMode(0, 3))
	}
	// MoveKey reorders key 2 (Broken) past key 3 (Flat) -> modes follow and Undo restores!
	movedIdx, err := ed.MoveKey(0, 2, 1500*time.Millisecond)
	if err != nil || movedIdx != 3 {
		t.Fatalf("MoveKey: idx=%d err=%v", movedIdx, err)
	}
	if ed.KeyHandleMode(0, 3) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 2) != editor.FCurveHandleFlat {
		t.Fatalf("MoveKey did not remap modes: k2=%q k3=%q", ed.KeyHandleMode(0, 2), ed.KeyHandleMode(0, 3))
	}
	ed.Undo()
	if ed.KeyHandleMode(0, 2) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 3) != editor.FCurveHandleFlat {
		t.Fatalf("Undo MoveKey did not restore modes: k2=%q k3=%q", ed.KeyHandleMode(0, 2), ed.KeyHandleMode(0, 3))
	}
	// DeleteKey shifts modes down and Undo restores!
	if err := ed.DeleteKey(0, 1); err != nil {
		t.Fatal(err)
	}
	if ed.KeyHandleMode(0, 1) != editor.FCurveHandleBroken || ed.KeyHandleMode(0, 2) != editor.FCurveHandleFlat {
		t.Fatalf("DeleteKey did not shift modes: k1=%q k2=%q", ed.KeyHandleMode(0, 1), ed.KeyHandleMode(0, 2))
	}
	// RemoveClipTrack cleans hiddenTracks and Undo restores hiddenTracks!
	ed.SetFCurveTrackVisible(1, false)
	if ed.FCurveTrackVisible(1) {
		t.Fatal("track 1 should be hidden")
	}
	if err := ed.RemoveClipTrack(1); err != nil {
		t.Fatal(err)
	}
	ed.Undo()
	if ed.FCurveTrackVisible(1) {
		t.Fatal("Undo RemoveClipTrack did not restore hidden track visibility")
	}
}

func TestFCurveBezierRestrictionsEdgeCasesAndBatchActions(t *testing.T) {
	ed := newFCurveTestEditor(t)

	// 1. Non-Bezier keys reject SetKeyHandleMode, BeginFCurveHandleDrag, and SetKeyHandles (non-nil); ApplyAutoTangents skips them.
	if err := ed.SetKeyHandleMode(0, 0, editor.FCurveHandleFlat); err == nil {
		t.Fatal("SetKeyHandleMode succeeded on linear key")
	}
	if err := ed.BeginFCurveHandleDrag(0, 0, editor.FCurveHandleOut); err == nil {
		t.Fatal("BeginFCurveHandleDrag succeeded on linear key")
	}
	if err := ed.SetKeyHandles(0, 0, nil, &[2]float32{0.2, 5}); err == nil {
		t.Fatal("SetKeyHandles succeeded on linear key")
	}
	if err := ed.ApplyAutoTangents(0); err != nil {
		t.Fatalf("ApplyAutoTangents on linear track failed: %v", err)
	}
	if ed.Clip().Tracks[0].Keys[0].Out != nil || ed.Clip().Tracks[0].Keys[1].In != nil {
		t.Fatal("ApplyAutoTangents polluted linear keys with handles")
	}

	// 2. Switch to InterpBezier then back to Linear -> dead handles cleared and absent from YAML.
	if err := ed.SetKeyInterp(0, 0, resource.InterpBezier); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyInterp(0, 0, resource.InterpLinear); err != nil {
		t.Fatal(err)
	}
	if ed.Clip().Tracks[0].Keys[0].In != nil || ed.Clip().Tracks[0].Keys[0].Out != nil || ed.Clip().Tracks[0].Keys[1].In != nil {
		t.Fatalf("switching away from Bezier left dead handles: k0=%+v k1=%+v", ed.Clip().Tracks[0].Keys[0], ed.Clip().Tracks[0].Keys[1])
	}
	raw, err := ed.SaveClipYAML()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("in:")) || bytes.Contains(raw, []byte("out:")) {
		t.Fatalf("linear YAML still contains dead handles:\n%s", raw)
	}

	// 3. Aligned drag to (0,0), across dt=0, and SetKeyHandleMode(Aligned) falling back to In when Out is [0,0].
	if err := ed.SetKeysInterp([]editor.FCurveKeyRef{{Track: 0, Key: 0}, {Track: 0, Key: 1}}, resource.InterpBezier); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleAligned); err != nil {
		t.Fatal(err)
	}
	if err := ed.BeginFCurveHandleDrag(0, 1, editor.FCurveHandleOut); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveHandleDrag(0, 0); err != nil {
		t.Fatalf("Aligned drag to (0,0) failed: %v", err)
	}
	if err := ed.UpdateFCurveHandleDrag(-0.5, 20); err != nil {
		t.Fatalf("Aligned drag across dt=0 failed: %v", err)
	}
	if ed.Clip().Tracks[0].Keys[1].Out[0] != 0 {
		t.Fatalf("Aligned drag across dt=0 did not clamp Out[0] to 0: %v", *ed.Clip().Tracks[0].Keys[1].Out)
	}
	if err := ed.EndFCurveHandleDrag(); err != nil {
		t.Fatal(err)
	}
	// Set Out=[0,0] and non-zero In=[-0.3, 15], then SetKeyHandleMode(Aligned) must align Out from In!
	if err := ed.SetKeyHandles(0, 1, &[2]float32{-0.3, 15}, &[2]float32{0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleAligned); err != nil {
		t.Fatal(err)
	}
	if got := *ed.Clip().Tracks[0].Keys[1].Out; !(got[0] > 0) || !(got[1] < 0) {
		t.Fatalf("SetKeyHandleMode(Aligned) did not fall back to In when Out=[0,0]: out=%v", got)
	}

	// 4. Flat constant curve (minV == maxV) FitFCurveAll / FitFCurveSelected produces valid viewport.
	flatEd := newTestEditor(t)
	if err := flatEd.NewClip("hero", "Flat", time.Second); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{0, time.Second} {
		tr, k, err := flatEd.KeyProperty("", "x", at)
		if err != nil {
			t.Fatal(err)
		}
		if err := flatEd.SetKeyValue(tr, k, 42); err != nil {
			t.Fatal(err)
		}
	}
	flatEd.FitFCurveAll()
	if vp := flatEd.FCurveViewport(); !vp.Valid() || !(vp.ValueMin < 42) || !(vp.ValueMax > 42) {
		t.Fatalf("FitFCurveAll on flat curve invalid: %+v", vp)
	}
	flatEd.SetSelectedFCurveKeys([]editor.FCurveKeyRef{{Track: 0, Key: 0}, {Track: 0, Key: 1}})
	flatEd.FitFCurveSelected()
	if vp := flatEd.FCurveViewport(); !vp.Valid() || !(vp.ValueMin < 42) || !(vp.ValueMax > 42) {
		t.Fatalf("FitFCurveSelected on flat curve invalid: %+v", vp)
	}

	// 5. Single-command multi-key batch actions: SetKeysHandleMode (mixed modes), ApplyAutoTangentsForKeys, DeleteFCurveKeys.
	if err := ed.SetKeyHandleMode(0, 0, editor.FCurveHandleFlat); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetKeyHandleMode(0, 1, editor.FCurveHandleBroken); err != nil {
		t.Fatal(err)
	}
	pair := []editor.FCurveKeyRef{{Track: 0, Key: 0}, {Track: 0, Key: 1}}
	undoBefore := ed.History.Index()
	if err := ed.SetKeysHandleMode(pair, editor.FCurveHandleFlat); err != nil {
		t.Fatal(err)
	}
	if ed.History.Index() != undoBefore+1 {
		t.Fatalf("SetKeysHandleMode pushed %d undo entries, want 1", ed.History.Index()-undoBefore)
	}
	if ed.KeyHandleMode(0, 0) != editor.FCurveHandleFlat || ed.KeyHandleMode(0, 1) != editor.FCurveHandleFlat {
		t.Fatalf("SetKeysHandleMode did not update both keys: %q %q", ed.KeyHandleMode(0, 0), ed.KeyHandleMode(0, 1))
	}
	undoBefore = ed.History.Index()
	if err := ed.ApplyAutoTangentsForKeys(pair); err != nil {
		t.Fatal(err)
	}
	if ed.History.Index() != undoBefore+1 {
		t.Fatalf("ApplyAutoTangentsForKeys pushed %d undo entries, want 1", ed.History.Index()-undoBefore)
	}
	undoBefore = ed.History.Index()
	if err := ed.DeleteFCurveKeys([]editor.FCurveKeyRef{{Track: 0, Key: 1}, {Track: 1, Key: 0}}); err != nil {
		t.Fatal(err)
	}
	if ed.History.Index() != undoBefore+1 {
		t.Fatalf("DeleteFCurveKeys pushed %d undo entries, want 1", ed.History.Index()-undoBefore)
	}
	if len(ed.Clip().Tracks[0].Keys) != 2 || len(ed.Clip().Tracks[1].Keys) != 1 {
		t.Fatalf("DeleteFCurveKeys counts = (%d, %d), want (2, 1)", len(ed.Clip().Tracks[0].Keys), len(ed.Clip().Tracks[1].Keys))
	}
	ed.Undo()
	if len(ed.Clip().Tracks[0].Keys) != 3 || len(ed.Clip().Tracks[1].Keys) != 2 {
		t.Fatalf("Undo DeleteFCurveKeys did not restore keys")
	}

	// 6. Active drag cancellation across SaveClipFile, SetClipTarget, CloseClip, OpenProject.
	clipFile := filepath.Join(t.TempDir(), "test.animation.yaml")
	if err := ed.BeginFCurveKeyDrag([]editor.FCurveKeyRef{{Track: 0, Key: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveKeyDrag(0.2, 50); err != nil {
		t.Fatal(err)
	}
	if err := ed.SaveClipFile(clipFile); err != nil {
		t.Fatal(err)
	}
	if ed.FCurveDragging() {
		t.Fatal("SaveClipFile did not cancel active F-Curve drag")
	}
	if ed.Clip().Tracks[0].Keys[1].Time != 1 {
		t.Fatalf("SaveClipFile persisted uncommitted drag time %v", ed.Clip().Tracks[0].Keys[1].Time)
	}
	if err := ed.BeginFCurveKeyDrag([]editor.FCurveKeyRef{{Track: 0, Key: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetClipTarget("hero"); err != nil {
		t.Fatal(err)
	}
	if ed.FCurveDragging() {
		t.Fatal("SetClipTarget did not cancel active F-Curve drag")
	}
	if err := ed.BeginFCurveKeyDrag([]editor.FCurveKeyRef{{Track: 0, Key: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := ed.CloseClip(); err != nil {
		t.Fatal(err)
	}
	if ed.FCurveDragging() {
		t.Fatal("CloseClip did not cancel active F-Curve drag")
	}
}

func TestFCurveCutsceneIsolationUndoEmptySceneAndStaleIndices(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	mustWrite("game.yaml", "version: 2\nname: CutIso\nid: dev.nsgo.cutiso\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: empty\n  scenes:\n    - name: empty\n      path: scenes/empty.scene.yaml\n    - name: stage\n      path: scenes/stage.scene.yaml\n")
	// Active scene tab has ZERO objects; cutscene references scenes/stage.scene.yaml!
	mustWrite("scenes/empty.scene.yaml", "version: 2\nname: empty\nvirtualWidth: 640\nvirtualHeight: 360\nlayers:\n  - name: main\n    objects: []\n")
	mustWrite("scenes/stage.scene.yaml", "version: 2\nname: stage\nvirtualWidth: 640\nvirtualHeight: 360\nlayers:\n  - name: actors\n    objects:\n      - id: hero\n        x: 0\n        y: 0\n")
	mustWrite("anims/hero.animation.yaml", "type: animation\nversion: 1\nname: Hero\nlength: 2\ntracks:\n  - property: x\n    keys:\n      - time: 0\n        value: 0\n      - time: 2\n        value: 200\n")
	cutWithAnim := mustWrite("cutscenes/with_anim.cutscene.yaml", "version: 2\nkind: timeline\nscene: scenes/stage.scene.yaml\nlength: 2s\ntracks:\n  - id: hero_anim\n    kind: animation\n    target: hero\n    clips:\n      - id: c1\n        start: 0s\n        duration: 2s\n        animation: anims/hero.animation.yaml\n")
	cutNoAnim := mustWrite("cutscenes/no_anim.cutscene.yaml", "version: 2\nkind: timeline\nscene: scenes/stage.scene.yaml\nlength: 2s\ntracks:\n  - id: cam\n    kind: camera\n    clips:\n      - id: cam1\n        start: 0s\n        duration: 2s\n        action: hold\n        target: hero\n")

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	// 1. Non-animation cutscene reports CutsceneHasCurveTracks() == false and SetCutsceneViewMode(FCurve) refuses to flip.
	if err := ed.OpenCutsceneFile(cutNoAnim); err != nil {
		t.Fatal(err)
	}
	if ed.CutsceneHasCurveTracks() {
		t.Fatal("CutsceneHasCurveTracks() = true on camera-only cutscene")
	}
	ed.SetCutsceneViewMode(editor.AnimationViewFCurve)
	if ed.CutsceneViewMode() != editor.AnimationViewDopeSheet {
		t.Fatal("SetCutsceneViewMode(FCurve) flipped on cutscene without animation tracks")
	}

	// 2. OpenCutsceneClipFCurve works even when active scene tab has 0 objects (and normalizes leading '/').
	if err := ed.OpenCutsceneFile(cutWithAnim); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenCutsceneClipFCurve(0, 0); err != nil {
		t.Fatalf("OpenCutsceneClipFCurve on empty active scene tab failed: %v", err)
	}
	if ed.CutsceneViewMode() != editor.AnimationViewFCurve {
		t.Fatal("CutsceneViewMode did not switch to FCurve")
	}
	if ed.ClipError() != nil {
		t.Fatalf("unexpected ClipError on cutscene F-Curve with empty active scene tab: %v", ed.ClipError())
	}

	// 3. Undo OpenCutsceneClipFCurve atomically restores clip=nil and CutsceneViewMode=DopeSheet; Redo restores both.
	if !ed.Undo() {
		t.Fatal("Undo OpenCutsceneClipFCurve failed")
	}
	if ed.Clip() != nil || ed.CutsceneViewMode() != editor.AnimationViewDopeSheet {
		t.Fatalf("Undo OpenCutsceneClipFCurve left stale state: clip=%v viewMode=%v", ed.Clip(), ed.CutsceneViewMode())
	}
	if !ed.Redo() {
		t.Fatal("Redo OpenCutsceneClipFCurve failed")
	}
	if ed.Clip() == nil || ed.CutsceneViewMode() != editor.AnimationViewFCurve {
		t.Fatalf("Redo OpenCutsceneClipFCurve did not restore F-Curve state")
	}

	// 4. Opening an unrelated animation clip clears cutscene overlay so cutscene preview does not read the unrelated clip!
	unrelatedYAML := []byte("type: animation\nversion: 1\nname: Other\nlength: 2\ntracks:\n  - property: x\n    keys:\n      - time: 0\n        value: 999\n      - time: 2\n        value: 999\n")
	// Add an object on empty scene temporarily or open stage scene so OpenClipYAML has a target.
	if err := ed.OpenFile(filepath.Join(dir, "scenes/stage.scene.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenClipYAML(unrelatedYAML, "hero"); err != nil {
		t.Fatal(err)
	}
	ed.SeekCutscene(time.Second)
	if got := ed.CutscenePreviewScene().Object("hero").Doc.X; !(math.Abs(float64(got-100)) <= 1e-2) {
		t.Fatalf("unrelated OpenClipYAML polluted cutsceneProjectFS preview: got X=%v, want 100", got)
	}

	// 5. Deleting the bound cutscene clip invalidates stale indices and leaves F-Curve mode cleanly.
	if err := ed.OpenCutsceneClipFCurve(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.DeleteCutsceneClip(0, 0); err != nil {
		t.Fatal(err)
	}
	if ed.CutsceneViewMode() != editor.AnimationViewDopeSheet {
		t.Fatalf("deleting bound cutscene clip left CutsceneViewMode = %v, want DopeSheet", ed.CutsceneViewMode())
	}
}

func TestFCurveUIEscapeCancelToolbarControlsAndExtremePanGrid(t *testing.T) {
	ed := newFCurveTestEditor(t)
	ed.SetAnimationViewMode(editor.AnimationViewFCurve)
	ed.SelectClipKey(0, 0)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))

	// 1. F-Curve toolbar exposes interpolation selector and delete-keys button directly.
	if !app.Exists("id:fcurve-interp") || !app.Exists("id:fcurve-delete-keys") {
		t.Fatalf("missing fcurve-interp (%t) or fcurve-delete-keys (%t) in toolbar",
			app.Exists("id:fcurve-interp"), app.Exists("id:fcurve-delete-keys"))
	}

	// 2. Active key drag cancels cleanly via Escape key shortcut without needing canvas focus.
	if err := ed.BeginFCurveKeyDrag([]editor.FCurveKeyRef{{Track: 0, Key: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateFCurveKeyDrag(0.3, 40); err != nil {
		t.Fatal(err)
	}
	app.Key("escape")
	if ed.FCurveDragging() {
		t.Fatal("pressing Escape did not cancel active F-Curve drag")
	}
	if ed.Clip().Tracks[0].Keys[1].Time != 1 || ed.Clip().Tracks[0].Keys[1].Value != 100 {
		t.Fatalf("Escape cancel did not restore pre-drag key: %+v", ed.Clip().Tracks[0].Keys[1])
	}

	// 3. Extreme pan coordinates (where ULP(t) > stepT) render cleanly without hanging!
	ed.SetFCurveViewport(editor.FCurveViewport{
		TimeMin:  1e18,
		TimeMax:  1e18 + 1000,
		ValueMin: -1e18 - 1000,
		ValueMax: -1e18,
	})
	app.Advance(16 * time.Millisecond)
	canvas := app.Find("id:fcurve-canvas")
	if canvas == nil || len(canvas.Ops) == 0 {
		t.Fatal("fcurve-canvas failed to render after extreme pan")
	}

	// 4. Delete button in F-Curve toolbar deletes the selected key.
	ed.FitFCurveAll()
	ed.SelectClipKey(0, 1)
	app.Press("id:fcurve-delete-keys")
	if len(ed.Clip().Tracks[0].Keys) != 2 {
		t.Fatalf("pressing fcurve-delete-keys left %d keys, want 2", len(ed.Clip().Tracks[0].Keys))
	}
}
