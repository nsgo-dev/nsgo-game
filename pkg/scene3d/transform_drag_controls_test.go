package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func projectPoint(t *testing.T, cam *scene3d.Camera, p math3d.Vec3, viewW, viewH float32) (float32, float32) {
	t.Helper()
	sc, _, vis := cam.WorldToScreen(p, viewW, viewH)
	if !vis {
		t.Fatalf("point %v not visible in camera", p)
	}
	return sc.X, sc.Y
}

func TestTransformControlsWorldAndLocalWithRotatedParent(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 12}, math3d.DegToRad(50), viewW/viewH, 0.1, 200)

	// Parent rotated +90° around Y and scaled 2x uniformly; child offset and rotated +45° around Z.
	sc := scene3d.NewScene()
	parent := scene3d.NewNode("parent")
	parent.SetPosition(math3d.Vec3{X: 1, Y: 0, Z: 0})
	parent.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2))
	parent.SetScale(math3d.Vec3{X: 2, Y: 2, Z: 2})
	child := scene3d.NewNode("child")
	child.SetPosition(math3d.Vec3{X: 0, Y: 0.5, Z: 0}) // world pos = (1, 1, 0)
	child.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math.Pi/4))
	_ = parent.AddChild(child)
	_ = sc.Add(parent)
	sc.UpdateTransforms()

	tc := scene3d.NewTransformControls()
	tc.Attach(child)
	tc.FixedScale = 2.0

	// 1. World-space Translate along world +X with snapping (0.5).
	tc.Mode = scene3d.TransformTranslate
	tc.Space = scene3d.TransformSpaceWorld
	tc.TranslateSnap = 0.5

	origWorld := tc.Origin()
	sx0, sy0 := projectPoint(t, cam, origWorld.Add(math3d.Vec3{X: 1.2}), viewW, viewH)
	if !tc.PointerDown(cam, sx0, sy0, viewW, viewH) {
		t.Fatal("World Translate PointerDown missed X shaft")
	}
	if tc.ActiveAxis() != scene3d.TransformAxisX || !tc.Dragging() {
		t.Fatalf("ActiveAxis = %v, Dragging = %v", tc.ActiveAxis(), tc.Dragging())
	}
	sx1, sy1 := projectPoint(t, cam, origWorld.Add(math3d.Vec3{X: 2.8}), viewW, viewH) // +1.6 -> snaps to +1.5
	tc.PointerMove(cam, sx1, sy1, viewW, viewH)
	gotWorld := tc.Origin()
	wantWorld := origWorld.Add(math3d.Vec3{X: 1.5})
	if !gotWorld.ApproxEqual(wantWorld, 1e-2) {
		t.Fatalf("World Translate snapped world pos = %v, want %v", gotWorld, wantWorld)
	}

	// Cancel restores exact pre-drag Local transform!
	startLocal := math3d.Transform{
		Pos:   math3d.Vec3{X: 0, Y: 0.5, Z: 0},
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math.Pi/4),
		Scale: math3d.Vec3One(),
	}
	if !tc.Cancel() {
		t.Fatal("Cancel returned false")
	}
	if tc.Dragging() || !child.Local.ApproxEqual(startLocal, 1e-5) {
		t.Fatalf("Cancel did not roll back Local: got %+v, want %+v", child.Local, startLocal)
	}

	// 2. Local-space Translate along child's local +X axis (which points along world (0, +sin45, -cos45)).
	tc.Space = scene3d.TransformSpaceLocal
	tc.TranslateSnap = 0
	localXWorld := tc.Orientation().RotateVec3(math3d.Vec3UnitX())
	camSide := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 12, Y: 1, Z: 0}, math3d.DegToRad(50), viewW/viewH, 0.1, 200)
	camSide.LookAt(origWorld, math3d.Vec3Up())

	lsx0, lsy0 := projectPoint(t, camSide, origWorld.Add(localXWorld.Scale(1.2)), viewW, viewH)
	if !tc.PointerDown(camSide, lsx0, lsy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisX {
		t.Fatalf("Local Translate PointerDown got axis=%v, want AxisX", tc.ActiveAxis())
	}
	lsx1, lsy1 := projectPoint(t, camSide, origWorld.Add(localXWorld.Scale(2.7)), viewW, viewH) // +1.5 along local X
	tc.PointerMove(camSide, lsx1, lsy1, viewW, viewH)
	tc.PointerUp()
	moved := tc.Origin().Sub(origWorld)
	// Motion must lie strictly along localXWorld with length ~1.5.
	if !moved.ApproxEqual(localXWorld.Scale(1.5), 2e-2) {
		t.Fatalf("Local Translate world displacement = %v, want %v", moved, localXWorld.Scale(1.5))
	}
	// Reset child for rotation test.
	child.SetLocal(startLocal)

	// 3. Local-space Rotate around child's local Z ring + World-space Screen Rotate ring with RotateSnap.
	tc.Mode = scene3d.TransformRotate
	tc.Space = scene3d.TransformSpaceLocal
	tc.RotateSnap = math3d.DegToRad(15)
	// Place camera along child's local +Z axis (which is world +X, since parent rotated +90° Y!).
	camFrontLocal := scene3d.NewPerspectiveCamera(origWorld.Add(math3d.Vec3{X: 10}), math3d.DegToRad(50), viewW/viewH, 0.1, 200)
	camFrontLocal.LookAt(origWorld, math3d.Vec3Up())

	localX := tc.Orientation().RotateVec3(math3d.Vec3UnitX())
	localY := tc.Orientation().RotateVec3(math3d.Vec3UnitY())
	rotBefore := child.WorldTransform().Rot
	// Pick at 45° along the local Z ring (XY plane), away from the X and Y ring intersections.
	startAng := float64(math.Pi / 4)
	pStart := origWorld.Add(localX.Scale(float32(math.Cos(startAng)) * 2.0)).
		Add(localY.Scale(float32(math.Sin(startAng)) * 2.0))
	rsx0, rsy0 := projectPoint(t, camFrontLocal, pStart, viewW, viewH)
	if !tc.PointerDown(camFrontLocal, rsx0, rsy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisZ {
		t.Fatalf("Local Rotate Z ring pick = %v, want AxisZ", tc.ActiveAxis())
	}
	// Drag by 28° around local Z -> snaps to 30°.
	endAng := startAng + float64(math3d.DegToRad(28))
	p28 := origWorld.Add(localX.Scale(float32(math.Cos(endAng)) * 2.0)).
		Add(localY.Scale(float32(math.Sin(endAng)) * 2.0))
	rsx1, rsy1 := projectPoint(t, camFrontLocal, p28, viewW, viewH)
	tc.PointerMove(camFrontLocal, rsx1, rsy1, viewW, viewH)
	ang := rotBefore.AngleTo(child.WorldTransform().Rot)
	if !math3d.ApproxEqual(ang, math3d.DegToRad(30), 2e-2) {
		t.Fatalf("snapped local Z rotation angle = %v deg, want 30 deg", math3d.RadToDeg(ang))
	}
	tc.Cancel()

	// Screen-space outer rotate ring (at radius 1.2 * scale = 2.4 perpendicular to view).
	tc.Space = scene3d.TransformSpaceWorld
	tc.RotateSnap = 0
	ssx0, ssy0 := projectPoint(t, cam, origWorld.Add(math3d.Vec3{X: 2.4}), viewW, viewH)
	if !tc.PointerDown(cam, ssx0, ssy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisScreen {
		t.Fatalf("Screen outer rotate ring pick = %v, want AxisScreen", tc.ActiveAxis())
	}
	ssx1, ssy1 := projectPoint(t, cam, origWorld.Add(math3d.Vec3{Y: 2.4}), viewW, viewH) // +90° CCW around +Z
	tc.PointerMove(cam, ssx1, ssy1, viewW, viewH)
	angScreen := rotBefore.AngleTo(child.WorldTransform().Rot)
	if !math3d.ApproxEqual(angScreen, math.Pi/2, 2e-2) {
		t.Fatalf("screen rotate ring angle = %v deg, want 90 deg", math3d.RadToDeg(angScreen))
	}
	tc.Cancel()

	// 4. Local-space Scale (single axis + planar XY + snapping) and World-space Scale on rotated node.
	tc.Mode = scene3d.TransformScale
	tc.Space = scene3d.TransformSpaceLocal
	tc.ScaleSnap = 0.25
	// Pick planar XY handle in child's local frame (midway at 0.185*2 = 0.37 along local X and Y).
	xyPt := origWorld.Add(localX.Scale(0.37)).Add(localY.Scale(0.37))
	px0, py0 := projectPoint(t, camFrontLocal, xyPt, viewW, viewH)
	if !tc.PointerDown(camFrontLocal, px0, py0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisXY {
		t.Fatalf("Local Scale planar XY pick = %v, want AxisXY", tc.ActiveAxis())
	}
	xyPt2 := xyPt.Add(localX.Scale(0.6)).Add(localY.Scale(1.1)) // snaps to (+0.5, +1.0)
	px1, py1 := projectPoint(t, camFrontLocal, xyPt2, viewW, viewH)
	tc.PointerMove(camFrontLocal, px1, py1, viewW, viewH)
	wantScale := math3d.Vec3{X: 1.5, Y: 2.0, Z: 1.0}
	if !child.Local.Scale.ApproxEqual(wantScale, 1e-2) {
		t.Fatalf("Local planar XY scale = %v, want %v", child.Local.Scale, wantScale)
	}
	tc.PointerUp()

	// Detach cancels any active drag cleanly.
	tc.Detach()
	if tc.Node != nil {
		t.Fatal("Detach did not clear Node")
	}
}

func TestDragControlsCameraPlaneCustomPlaneSnapAndRollback(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6, Z: 10}, math3d.DegToRad(50), viewW/viewH, 0.1, 200)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	sc := scene3d.NewScene()
	parent := scene3d.NewNode("parent")
	parent.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: 0})
	parent.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2))
	box := scene3d.NewNode("box")
	box.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5},
		Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
	})
	_ = parent.AddChild(box)
	_ = sc.Add(parent)
	sc.UpdateTransforms()

	// 1. Custom ground plane (y = 0) drag with grid snap = 0.5 and callbacks.
	dc := scene3d.NewDragControls(sc)
	dc.PlaneMode = scene3d.DragPlaneCustom
	dc.CustomPlane = math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up())
	dc.Snap = 0.5

	var started, ended, cancelled bool
	dc.OnDragStart = func(n *scene3d.Node) { started = n == box }
	dc.OnDragEnd = func(n *scene3d.Node) { ended = n == box }
	dc.OnCancel = func(n *scene3d.Node) { cancelled = n == box }

	sx0, sy0 := projectPoint(t, cam, math3d.Vec3Zero(), viewW, viewH)
	picked, ok := dc.PointerDown(cam, sx0, sy0, viewW, viewH)
	if !ok || picked != box || !started || !dc.Dragging() {
		t.Fatalf("DragControls PointerDown = (%v, %v), started=%v", picked, ok, started)
	}
	// Drag to world (1.6, 0, -0.9) -> snaps to (1.5, 0, -1.0) on y=0 plane.
	sx1, sy1 := projectPoint(t, cam, math3d.Vec3{X: 1.6, Y: 0, Z: -0.9}, viewW, viewH)
	dc.PointerMove(cam, sx1, sy1, viewW, viewH)
	gotWorld := box.WorldTransform().Pos
	wantWorld := math3d.Vec3{X: 1.5, Y: 0, Z: -1.0}
	if !gotWorld.ApproxEqual(wantWorld, 2e-2) {
		t.Fatalf("ground-plane dragged world pos = %v, want %v", gotWorld, wantWorld)
	}
	if !dc.PointerUp() || !ended || dc.Dragging() {
		t.Fatalf("PointerUp failed: ended=%v dragging=%v", ended, dc.Dragging())
	}

	// 2. Camera-facing plane drag + Cancel rollback.
	dc.PlaneMode = scene3d.DragPlaneCamera
	dc.Snap = 0
	savedLocal := box.Local
	savedWorld := box.WorldTransform().Pos

	cx0, cy0 := projectPoint(t, cam, savedWorld, viewW, viewH)
	if !dc.BeginDrag(box, cam, cx0, cy0, viewW, viewH) {
		t.Fatal("BeginDrag failed")
	}
	// Move along camera right + up in the camera-facing plane through savedWorld.
	camPlaneTarget := savedWorld.Add(cam.Right().Scale(2.0)).Add(cam.Up().Scale(1.0))
	cx1, cy1 := projectPoint(t, cam, camPlaneTarget, viewW, viewH)
	dc.PointerMove(cam, cx1, cy1, viewW, viewH)
	movedWorld := box.WorldTransform().Pos
	if !movedWorld.ApproxEqual(camPlaneTarget, 2e-2) {
		t.Fatalf("camera-plane drag world pos = %v, want %v", movedWorld, camPlaneTarget)
	}
	// Verify motion stayed strictly orthogonal to camera forward.
	planeOffset := movedWorld.Sub(savedWorld).Dot(cam.Forward())
	if !(math.Abs(float64(planeOffset)) <= 1e-2) {
		t.Fatalf("camera-plane drag drifted along view axis by %v", planeOffset)
	}
	// Cancel rolls back exact local transform.
	if !dc.Cancel() || !cancelled || !box.Local.ApproxEqual(savedLocal, 1e-5) {
		t.Fatalf("Cancel rollback failed: cancelled=%v local=%+v want=%+v", cancelled, box.Local, savedLocal)
	}

	// 3. Explicit Objects filter ignores unlisted nodes.
	other := scene3d.NewNode("other")
	other.SetPosition(math3d.Vec3{X: -3, Y: 0, Z: 0})
	other.SetLocalBounds(box.LocalBounds)
	_ = sc.Add(other)
	sc.UpdateTransforms()

	dcFiltered := scene3d.NewDragControls(sc, box)
	ox, oy := projectPoint(t, cam, other.WorldTransform().Pos, viewW, viewH)
	if n, hit := dcFiltered.PointerDown(cam, ox, oy, viewW, viewH); hit || n != nil {
		t.Fatalf("filtered DragControls unexpectedly picked unlisted node %v", n)
	}
}

func TestTransformControlsMirroredAndNonUniformParentRotation(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(50), viewW/viewH, 0.1, 200)

	// 1. Root node with mirrored Scale (-1, 1, 1): 0° drag keeps exact Local.Rot (no 180° flip).
	rootMirrored := scene3d.NewNode("mirrored_root")
	rootMirrored.SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	tc := scene3d.NewTransformControls()
	tc.Attach(rootMirrored)
	tc.Mode = scene3d.TransformRotate
	tc.Space = scene3d.TransformSpaceLocal
	tc.FixedScale = 2.0

	pStart := math3d.Vec3{X: float32(math.Sqrt2), Y: float32(math.Sqrt2)}
	sx0, sy0 := projectPoint(t, cam, pStart, viewW, viewH)
	if !tc.PointerDown(cam, sx0, sy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisZ {
		t.Fatalf("mirrored root Z ring pick = %v, want AxisZ", tc.ActiveAxis())
	}
	// Zero-degree drag (same pointer position).
	tc.PointerMove(cam, sx0, sy0, viewW, viewH)
	if !rootMirrored.Local.Rot.ApproxEqual(math3d.QuatIdentity(), 1e-5) {
		t.Fatalf("mirrored root 0° drag flipped rot to %v, want identity", rootMirrored.Local.Rot)
	}
	tc.PointerUp()

	// 2. Child under mirrored parent (Scale -1, 1, 1): 0° drag stays identity and +90° world Z drag
	// moves child's point local (1,0,0) (world (-1,0,0)) visually CCW to world (0,-1,0).
	mirroredParent := scene3d.NewNode("mirrored_parent")
	mirroredParent.SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	child := scene3d.NewNode("child")
	_ = mirroredParent.AddChild(child)

	tc.Attach(child)
	tc.Space = scene3d.TransformSpaceWorld
	if !tc.PointerDown(cam, sx0, sy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisZ {
		t.Fatalf("mirrored parent child Z ring pick = %v, want AxisZ", tc.ActiveAxis())
	}
	tc.PointerMove(cam, sx0, sy0, viewW, viewH)
	if !child.Local.Rot.ApproxEqual(math3d.QuatIdentity(), 1e-5) {
		t.Fatalf("mirrored parent child 0° drag changed rot to %v", child.Local.Rot)
	}
	// Drag +90° CCW on world Z ring: (sqrt2, sqrt2) -> (-sqrt2, sqrt2).
	pEnd := math3d.Vec3{X: -float32(math.Sqrt2), Y: float32(math.Sqrt2)}
	sx1, sy1 := projectPoint(t, cam, pEnd, viewW, viewH)
	tc.PointerMove(cam, sx1, sy1, viewW, viewH)
	gotWorldPt := child.WorldMatrix().TransformPoint(math3d.Vec3UnitX())
	wantWorldPt := math3d.Vec3{Y: -1} // world (-1,0,0) rotated +90° CCW around +Z = (0,-1,0)
	if !gotWorldPt.ApproxEqual(wantWorldPt, 2e-2) {
		t.Fatalf("mirrored parent +90° Z drag moved local +X to world %v, want %v", gotWorldPt, wantWorldPt)
	}
	tc.PointerUp()

	// 3. Rotated child under non-uniformly scaled parent (2, 1, 1): 0° drag must not jump (no 18.4° shear jump).
	nuParent := scene3d.NewNode("nu_parent")
	nuParent.SetScale(math3d.Vec3{X: 2, Y: 1, Z: 1})
	nuChild := scene3d.NewNode("nu_child")
	initRot := math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math3d.DegToRad(30))
	nuChild.SetRotation(initRot)
	_ = nuParent.AddChild(nuChild)

	tc.Attach(nuChild)
	tc.Space = scene3d.TransformSpaceWorld
	if !tc.PointerDown(cam, sx0, sy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisZ {
		t.Fatalf("non-uniform parent Z ring pick = %v, want AxisZ", tc.ActiveAxis())
	}
	tc.PointerMove(cam, sx0, sy0, viewW, viewH)
	if !nuChild.Local.Rot.ApproxEqual(initRot, 1e-5) {
		t.Fatalf("non-uniform parent 0° drag jumped rot from %v to %v (diff=%v deg)",
			initRot, nuChild.Local.Rot, math3d.RadToDeg(initRot.AngleTo(nuChild.Local.Rot)))
	}
	tc.PointerUp()
}

func TestTransformControlsRotateSnapAcrossPiAndGrazingGuard(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(50), viewW/viewH, 0.1, 200)

	node := scene3d.NewNode("spin")
	tc := scene3d.NewTransformControls()
	tc.Attach(node)
	tc.Mode = scene3d.TransformRotate
	tc.Space = scene3d.TransformSpaceWorld
	tc.FixedScale = 2.0
	tc.RotateSnap = math3d.DegToRad(50) // non-divisor of 360°

	ringPt := func(deg float32) (float32, float32) {
		rad := float64(math3d.DegToRad(deg))
		return projectPoint(t, cam, math3d.Vec3{X: float32(math.Cos(rad)) * 2, Y: float32(math.Sin(rad)) * 2}, viewW, viewH)
	}

	// Start at 45° (Z ring) and drag continuously past 180° (delta = +70°, +140°, +195°, +250°).
	sx0, sy0 := ringPt(45)
	if !tc.PointerDown(cam, sx0, sy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisZ {
		t.Fatalf("Z ring pick = %v, want AxisZ", tc.ActiveAxis())
	}
	for _, step := range []struct {
		deg     float32
		wantDeg float32
	}{
		{45 + 70, 50},
		{45 + 140, 150},
		{45 + 195, 200}, // crosses +180° without wrapping to -150°!
		{45 + 250, 250},
	} {
		sx, sy := ringPt(step.deg)
		tc.PointerMove(cam, sx, sy, viewW, viewH)
		wantQ := math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math3d.DegToRad(step.wantDeg))
		if !node.Local.Rot.ApproxEqual(wantQ, 2e-2) {
			t.Fatalf("at drag %v deg: rot=%v, want %v deg (%v)", step.deg-45, node.Local.Rot, step.wantDeg, wantQ)
		}
	}
	tc.PointerUp()

	// Grazing edge-on ring camera skips update instead of flipping/jumping.
	edgeCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 10, Y: 0, Z: 0.01}, math3d.DegToRad(50), viewW/viewH, 0.1, 200)
	edgeCam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	rotBefore := node.Local.Rot
	tc.RotateSnap = 0
	if tc.PointerDown(cam, sx0, sy0, viewW, viewH) {
		// Move with a grazing camera nearly coplanar with the XY ring plane.
		tc.PointerMove(edgeCam, viewW*0.5, viewH*0.5, viewW, viewH)
		if !node.Local.Rot.ApproxEqual(rotBefore, 1e-5) {
			t.Fatalf("grazing rotate ray modified rot from %v to %v", rotBefore, node.Local.Rot)
		}
		tc.PointerUp()
	}
}

func TestTransformControlsHorizonZeroScaleAndMidDragReparent(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)
	// Camera looking slightly downward toward horizontal Z axis.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 8}, math3d.DegToRad(60), viewW/viewH, 0.1, 200)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	node := scene3d.NewNode("n")
	tc := scene3d.NewTransformControls()
	tc.Attach(node)
	tc.Mode = scene3d.TransformTranslate
	tc.Space = scene3d.TransformSpaceWorld
	tc.FixedScale = 2.0

	// 1. Grab +Z shaft and drag pointer above horizon (y=0 -> ray tilts upward, closest point on Z line is behind camera).
	sx0, sy0 := projectPoint(t, cam, math3d.Vec3{Z: 1.2}, viewW, viewH)
	if !tc.PointerDown(cam, sx0, sy0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisZ {
		t.Fatalf("Z shaft pick = %v, want AxisZ", tc.ActiveAxis())
	}
	tc.PointerMove(cam, viewW*0.5, 0, viewW, viewH)
	// Must not teleport behind camera (Z > 8).
	if !(node.Local.Pos.Z <= 4) {
		t.Fatalf("horizon drag teleported node behind camera: pos=%v", node.Local.Pos)
	}
	// Switching Mode mid-drag must still execute startMode (Translate) rather than mutating Scale/Rot.
	tc.Mode = scene3d.TransformScale
	sx1, sy1 := projectPoint(t, cam, math3d.Vec3{Z: 1.8}, viewW, viewH)
	tc.PointerMove(cam, sx1, sy1, viewW, viewH)
	if !node.Local.Scale.ApproxEqual(math3d.Vec3One(), 1e-5) {
		t.Fatalf("mid-drag Mode change unexpectedly mutated Scale: %v", node.Local.Scale)
	}
	tc.PointerUp()

	// 2. Single-axis X scaling preserves an untouched 0 component on Y.
	node.SetPosition(math3d.Vec3Zero())
	node.SetScale(math3d.Vec3{X: 1, Y: 0, Z: 1})
	camFront := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(50), viewW/viewH, 0.1, 200)
	tc.Mode = scene3d.TransformScale
	tc.Space = scene3d.TransformSpaceLocal
	x0, y0 := projectPoint(t, camFront, math3d.Vec3{X: 1.2}, viewW, viewH)
	if !tc.PointerDown(camFront, x0, y0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisX {
		t.Fatalf("Scale X pick = %v, want AxisX", tc.ActiveAxis())
	}
	x1, y1 := projectPoint(t, camFront, math3d.Vec3{X: 2.2}, viewW, viewH)
	tc.PointerMove(camFront, x1, y1, viewW, viewH)
	if node.Local.Scale.Y != 0 {
		t.Fatalf("single-axis X scale altered untouched Y=0 to %v", node.Local.Scale.Y)
	}
	tc.PointerUp()

	// 3. Mid-drag parent movement / reparenting updates live in both TransformControls and DragControls.
	parentA := scene3d.NewNode("parentA")
	parentA.SetPosition(math3d.Vec3{X: 1, Y: 0, Z: 0})
	parentB := scene3d.NewNode("parentB")
	parentB.SetPosition(math3d.Vec3{X: -4, Y: 0, Z: 0})
	child := scene3d.NewNode("child")
	child.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
	_ = parentA.AddChild(child)

	tc.Attach(child)
	tc.Mode = scene3d.TransformTranslate
	tc.Space = scene3d.TransformSpaceWorld
	tx0, ty0 := projectPoint(t, camFront, math3d.Vec3{X: 2.2}, viewW, viewH) // 1.0 + 1.2 along X
	if !tc.PointerDown(camFront, tx0, ty0, viewW, viewH) || tc.ActiveAxis() != scene3d.TransformAxisX {
		t.Fatalf("child X pick = %v, want AxisX", tc.ActiveAxis())
	}
	// Reparent child to parentB mid-drag!
	_ = parentB.AddChild(child)
	tx1, ty1 := projectPoint(t, camFront, math3d.Vec3{X: 3.2}, viewW, viewH) // +1.0 along world X -> want world X = 2.0
	tc.PointerMove(camFront, tx1, ty1, viewW, viewH)
	if !child.WorldTransform().Pos.ApproxEqual(math3d.Vec3{X: 2, Y: 0, Z: 0}, 2e-2) {
		t.Fatalf("TransformControls mid-drag reparent world pos = %v, want (2,0,0)", child.WorldTransform().Pos)
	}
	tc.PointerUp()

	// Same mid-drag reparent check for DragControls.
	dc := scene3d.NewDragControls(nil, child)
	dc.PlaneMode = scene3d.DragPlaneCamera
	dx0, dy0 := projectPoint(t, camFront, child.WorldTransform().Pos, viewW, viewH)
	if !dc.BeginDrag(child, camFront, dx0, dy0, viewW, viewH) {
		t.Fatal("DragControls BeginDrag failed")
	}
	_ = parentA.AddChild(child)
	dx1, dy1 := projectPoint(t, camFront, math3d.Vec3{X: 0, Y: 1, Z: 0}, viewW, viewH)
	dc.PointerMove(camFront, dx1, dy1, viewW, viewH)
	if !child.WorldTransform().Pos.ApproxEqual(math3d.Vec3{X: 0, Y: 1, Z: 0}, 2e-2) {
		t.Fatalf("DragControls mid-drag reparent world pos = %v, want (0,1,0)", child.WorldTransform().Pos)
	}
	dc.PointerUp()
}
