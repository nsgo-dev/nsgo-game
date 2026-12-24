package camera_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

func TestVCamControllers3DAndRig2D(t *testing.T) {
	// Orbit, FPS, ThirdPerson, LookAt wrapped into VirtualCameras.
	cam3d := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d3 := camera.NewDirector3D(cam3d)
	d3.DefaultBlend = camera.BlendDef{} // cuts for direct pose verification

	hero := scene3d.NewNode("hero")
	hero.SetPosition(math3d.Vec3{X: 4, Y: 0, Z: -2})

	orbit := scene3d.NewOrbitController(math3d.Vec3{}, 8)
	orbit.SetAngles(0, 0.4)
	vOrbit := camera.NewOrbit3D("orbit", orbit)
	vOrbit.OrbitTargetNode = hero

	fps := scene3d.NewFPSController(math3d.Vec3{X: 1, Y: 1.7, Z: 2})
	fps.Look(0.5, -0.1)
	vFPS := camera.NewFPS3D("fps", fps)

	tp := scene3d.NewThirdPersonController()
	tp.PositionSmoothing = 0
	tp.LookSmoothing = 0
	vTP := camera.NewThirdPerson3D("tp", tp)
	vTP.ThirdTargetNode = hero

	vLook := camera.NewLookAt3D("look", math3d.Vec3{X: 0, Y: 5, Z: 5}, math3d.Vec3{})
	vLook.LookAt3D.AimNode = hero

	d3.Add(vOrbit, 1)
	d3.Add(vFPS, 0)
	d3.Add(vTP, 0)
	d3.Add(vLook, 0)

	d3.Step(16 * time.Millisecond)
	if !approxVec3(orbit.Target, hero.Local.Pos, 1e-4) {
		t.Fatalf("Orbit target = %v, want %v", orbit.Target, hero.Local.Pos)
	}

	d3.SetPriority(vFPS, 5)
	d3.Step(16 * time.Millisecond)
	if !approxVec3(cam3d.Pos, fps.Pos, 1e-4) {
		t.Fatalf("FPS cam.Pos = %v, want %v", cam3d.Pos, fps.Pos)
	}

	d3.SetPriority(vTP, 10)
	d3.Step(16 * time.Millisecond)
	// ThirdPerson stands behind hero (+Z since hero identity looks down -Z) at Distance=5, Height=2.
	if !approxVec3(cam3d.Pos, math3d.Vec3{X: 4, Y: 2, Z: 3}, 1e-3) {
		t.Fatalf("ThirdPerson cam.Pos = %v, want (4, 2, 3)", cam3d.Pos)
	}

	d3.SetPriority(vLook, 15)
	d3.Step(16 * time.Millisecond)
	if _, _, vis := cam3d.WorldToScreen(hero.Local.Pos, 1280, 720); !vis {
		t.Fatal("LookAt camera does not see hero node")
	}

	// 2D CameraRig wrapped in VirtualCamera.
	cam2d := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	d2 := camera.NewDirector2D(cam2d)
	d2.DefaultBlend = camera.BlendDef{}

	playerPos := core.Point{X: 120, Y: 80}
	rig := &tilemap.CameraRig{
		Offset:        core.Point{Y: -10},
		PositionSpeed: 0, // snap
	}
	vRig := camera.NewRig2D("follow2d", rig)
	vRig.Rig2DPosFn = func() core.Point { return playerPos }
	d2.Add(vRig, 1)
	d2.Step(16 * time.Millisecond)
	if !approxEq32(cam2d.X, 120, 1e-3) || !approxEq32(cam2d.Y, 70, 1e-3) {
		t.Fatalf("Rig2D pose = (%v, %v), want (120, 70)", cam2d.X, cam2d.Y)
	}
}

func TestVCamDolly3DAnd2D(t *testing.T) {
	path3 := camera.NewPath3D([]camera.PathPoint3D{
		{Pos: math3d.Vec3{X: 0, Y: 2, Z: 0}, Out: math3d.Vec3{X: 3, Y: 0, Z: 0}},
		{Pos: math3d.Vec3{X: 10, Y: 2, Z: 0}, In: math3d.Vec3{X: -3, Y: 0, Z: 0}},
	}, false)

	// Auto-travel Dolly3D.
	vDolly := camera.NewDolly3D("dolly3", path3)
	vDolly.Dolly3D.Speed = 5 // 5 m/s along length ~10m
	vDolly.Dolly3D.Orient = camera.DollyOrientLookAt
	vDolly.Dolly3D.AimTarget = math3d.Vec3{X: 5, Y: 0, Z: -10}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.Add(vDolly, 1)
	d.Step(1 * time.Second)
	if !approxEq32(cam.Pos.X, 5, 0.2) || !approxEq32(cam.Pos.Y, 2, 1e-3) {
		t.Fatalf("Dolly3D auto-travel Pos = %v, want ~(5, 2, 0)", cam.Pos)
	}

	// Closest-point target tracking Dolly3D.
	targetPos := math3d.Vec3{X: 8, Y: 0, Z: 4}
	vTrack := camera.NewDolly3D("track3", path3)
	vTrack.Dolly3D.FollowFunc = func() math3d.Vec3 { return targetPos }
	d.Add(vTrack, 10)
	d.Snap()
	if !approxEq32(cam.Pos.X, 8, 0.1) {
		t.Fatalf("Dolly3D closest-point Pos.X = %v, want ~8", cam.Pos.X)
	}

	// 2D Dolly along tween.BezierPath.
	bp := tween.NewBezierPath([]tween.BezierPoint{
		{Pos: core.Point{X: 0, Y: 0}, Out: core.Point{X: 50, Y: 0}},
		{Pos: core.Point{X: 100, Y: 0}, In: core.Point{X: -50, Y: 0}},
	}, false)
	cam2 := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	d2 := camera.NewDirector2D(cam2)
	vDolly2 := camera.NewDolly2D("dolly2", bp)
	vDolly2.Dolly2D.Speed = 50
	d2.Add(vDolly2, 1)
	d2.Step(1 * time.Second)
	if !approxEq32(cam2.X, 50, 1) || !approxEq32(cam2.Y, 0, 1e-2) {
		t.Fatalf("Dolly2D Pos = (%v, %v), want ~(50, 0)", cam2.X, cam2.Y)
	}
}

func TestVCamGroupFraming3DAnd2D(t *testing.T) {
	// 3D Group framing: Distance mode keeps both weighted targets inside frustum.
	p1 := math3d.Vec3{X: -4, Y: 0, Z: 0}
	p2 := math3d.Vec3{X: 4, Y: 0, Z: 0}
	vGroup := camera.NewGroup3D("group3",
		camera.GroupTarget3D{PosFunc: func() math3d.Vec3 { return p1 }, Weight: 3, Radius: 0.5},
		camera.GroupTarget3D{PosFunc: func() math3d.Vec3 { return p2 }, Weight: 1, Radius: 0.5},
	)
	vGroup.Group3D.Mode = camera.GroupFrameDistance
	vGroup.Group3D.Padding = 1
	vGroup.Group3D.PositionSmoothing = 0
	vGroup.Group3D.ZoomSmoothing = 0
	vGroup.Group3D.Pitch = 0

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.Add(vGroup, 1)
	d.Step(16 * time.Millisecond)

	// Weighted centroid: (3*(-4) + 1*(4)) / 4 = -2.
	if !approxEq32(cam.Pos.X, -2, 1e-3) {
		t.Fatalf("Group3D weighted centroid X = %v, want -2", cam.Pos.X)
	}
	if _, _, vis1 := cam.WorldToScreen(p1, 1280, 720); !vis1 {
		t.Fatal("Group3D p1 not visible in frustum")
	}
	if _, _, vis2 := cam.WorldToScreen(p2, 1280, 720); !vis2 {
		t.Fatal("Group3D p2 not visible in frustum")
	}

	// Spread targets further apart -> distance increases monotonically!
	distClose := cam.Pos.Z
	p2.X = 12
	d.Step(16 * time.Millisecond)
	if !(cam.Pos.Z > distClose) {
		t.Fatalf("expected Group3D to pull back when targets spread: before=%v after=%v", distClose, cam.Pos.Z)
	}
	if _, _, vis1 := cam.WorldToScreen(p1, 1280, 720); !vis1 {
		t.Fatal("Group3D wide p1 not visible in frustum")
	}
	if _, _, vis2 := cam.WorldToScreen(p2, 1280, 720); !vis2 {
		t.Fatal("Group3D wide p2 not visible in frustum")
	}

	// FOV framing mode adjusts FOVY instead of moving past Distance.
	vGroup.Group3D.Mode = camera.GroupFrameFOV
	vGroup.Group3D.Distance = 12
	vGroup.Group3D.MinFOV = math3d.DegToRad(20)
	vGroup.Group3D.MaxFOV = math3d.DegToRad(110)
	d.Step(16 * time.Millisecond)
	if !(cam.Projection.FOVY > math3d.DegToRad(60)) {
		t.Fatalf("expected GroupFrameFOV to widen FOVY > 60deg, got %v rad", cam.Projection.FOVY)
	}

	// 2D Group framing adjusts center and Zoom.
	t1 := core.Point{X: 0, Y: 0}
	t2 := core.Point{X: 200, Y: 0}
	cam2 := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	d2 := camera.NewDirector2D(cam2)
	vg2 := camera.NewGroup2D("group2",
		camera.GroupTarget2D{PosFunc: func() core.Point { return t1 }, Weight: 1, Radius: 10},
		camera.GroupTarget2D{PosFunc: func() core.Point { return t2 }, Weight: 1, Radius: 10},
	)
	vg2.Group2D.Padding = 20
	vg2.Group2D.PositionSpeed = 0
	vg2.Group2D.ZoomSpeed = 0
	d2.Add(vg2, 1)
	d2.Step(16 * time.Millisecond)
	if !approxEq32(cam2.X, 100, 1e-3) {
		t.Fatalf("Group2D center X = %v, want 100", cam2.X)
	}
	// Both targets (with radius 10 + pad 20 => halfW=130 -> width=260, view=320 -> zoom ~ 320/260 ~ 1.23) fit inside VisibleBounds!
	vb := cam2.VisibleBounds()
	if !(float32(t1.X) >= float32(vb.Origin.X)) || !(float32(t2.X) <= float32(vb.Origin.X+vb.Size.Width)) {
		t.Fatalf("Group2D targets outside VisibleBounds: vb=%+v", vb)
	}
}
