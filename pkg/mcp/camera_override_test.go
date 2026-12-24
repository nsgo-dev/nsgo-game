//go:build !release

package mcp_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCameraOverride2DRestoresExactStateAndStepsUnaffected(t *testing.T) {
	bounds := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1000, Height: 600}}
	gameCam := &tilemap.Camera{
		X:        120,
		Y:        80,
		Zoom:     1.5,
		Rotation: 0.25,
		Width:    640,
		Height:   360,
		Bounds:   &bounds,
	}
	gameCam.BeginStep()

	sc := scene.NewScene(gameCam)
	w := entities.NewWorld()
	offscreenEnt := w.Spawn()
	entities.Set(w, offscreenEnt, sceneformat.ObjectRef{ID: "offscreen_enemy", Layer: "actors"})

	layer := scene.NewLayer("actors", scene.SpaceWorld, 10)
	sp := sprite.NewSprite(sprite.Frame{Name: "enemy", W: 32, H: 32, Width: 32, Height: 32})
	sp.X, sp.Y = 900, 450
	sp.OriginX, sp.OriginY = 16, 16
	layer.AddBatch(&sprite.Batch{Sprites: []*sprite.Sprite{&sp}})
	sc.AddLayer(layer)

	loop := &gameloop.Loop{
		Rate: 60,
		Update: func(dt time.Duration) {
			gameCam.BeginStep()
			gameCam.X += 2.5
			gameCam.Y += 1.0
		},
	}

	bridge := mcp.New(mcp.Config{
		Scene:      sc,
		World:      w,
		Loop:       loop,
		CameraFunc: func() *tilemap.Camera { return gameCam },
		SpriteEntity: func(s *sprite.Sprite) entities.Entity {
			if s == &sp {
				return offscreenEnt
			}
			return entities.Zero
		},
	})

	// Before override, Bridge.Camera() returns the exact gameCam pointer.
	if bridge.Camera() != gameCam {
		t.Fatalf("Bridge.Camera() before override = %p, want %p", bridge.Camera(), gameCam)
	}

	// Enable 2D override positioned over the off-screen enemy at (900, 450), zoom 2.0.
	res := callJSONTool[mcp.CameraOverrideResult](t, bridge, mcp.ToolCameraOverride, map[string]any{
		"enabled": true,
		"x":       900,
		"y":       450,
		"zoom":    2.0,
	})
	if !res.Enabled || res.Mode != "2d" || res.X == nil || *res.X != 900 || res.Y == nil || *res.Y != 450 || res.Zoom == nil || *res.Zoom != 2.0 {
		t.Fatalf("override result = %+v", res)
	}
	if !bridge.CameraOverrideActive() {
		t.Fatal("CameraOverrideActive() = false, want true")
	}

	// Game's own camera struct is completely untouched.
	if gameCam.X != 120 || gameCam.Y != 80 || gameCam.Zoom != 1.5 || gameCam.Rotation != 0.25 || gameCam.Bounds != &bounds {
		t.Fatalf("gameCam mutated during override: %+v", gameCam)
	}

	// Bridge.Camera() returns a distinct detached camera with the override pose.
	drawCam := bridge.Camera()
	if drawCam == gameCam {
		t.Fatal("Bridge.Camera() returned gameCam while override enabled")
	}
	if drawCam.X != 900 || drawCam.Y != 450 || drawCam.Zoom != 2.0 || drawCam.Width != 640 || drawCam.Height != 360 {
		t.Fatalf("drawCam = %+v, want (900, 450, zoom=2, 640x360)", drawCam)
	}

	// WithDrawCamera swaps sc.Camera only during draw and restores exact gameCam pointer afterwards.
	var seenInDraw *tilemap.Camera
	bridge.WithDrawCamera(func() {
		seenInDraw = sc.Camera
	})
	if seenInDraw != drawCam {
		t.Fatalf("WithDrawCamera saw %p, want override %p", seenInDraw, drawCam)
	}
	if sc.Camera != gameCam {
		t.Fatalf("sc.Camera after WithDrawCamera = %p, want %p", sc.Camera, gameCam)
	}

	// Picking at viewport center (320, 180) while overridden hits the off-screen enemy!
	pickRes := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{
		"x": 320, "y": 180,
	})
	if pickRes.Hit == nil || pickRes.Hit.ObjectRef != "offscreen_enemy" {
		t.Fatalf("pick under overridden 2D camera = %+v, want offscreen_enemy", pickRes.Hit)
	}

	// Step the game 10 times while camera override is active:
	// gameCam advances normally by (25, 10), and the detached override camera stays at (900, 450)!
	callJSONTool[mcp.LoopStepResult](t, bridge, mcp.ToolLoopStep, map[string]any{"count": 10})
	if gameCam.X != 145 || gameCam.Y != 90 || gameCam.Zoom != 1.5 || gameCam.Rotation != 0.25 {
		t.Fatalf("gameCam after 10 steps while overridden = %+v, want X=145, Y=90, Zoom=1.5, Rot=0.25", gameCam)
	}
	if bridge.Camera().X != 900 || bridge.Camera().Y != 450 || bridge.Camera().Zoom != 2.0 {
		t.Fatalf("override camera changed during game steps: %+v", bridge.Camera())
	}

	// Disable override: restores gameCam exactly.
	offRes := callJSONTool[mcp.CameraOverrideResult](t, bridge, mcp.ToolCameraOverride, map[string]any{
		"enabled": false,
	})
	if offRes.Enabled || offRes.Mode != "2d" || offRes.X == nil || *offRes.X != 145 || offRes.Y == nil || *offRes.Y != 90 {
		t.Fatalf("disable result = %+v, want restored gameCam (145, 90)", offRes)
	}
	if bridge.CameraOverrideActive() {
		t.Fatal("CameraOverrideActive() = true after disable")
	}
	if bridge.Camera() != gameCam {
		t.Fatalf("Bridge.Camera() after disable = %p, want %p", bridge.Camera(), gameCam)
	}
}

func TestCameraOverride3DRestoresExactStateAndPicksThroughOverride(t *testing.T) {
	gameCam3D := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 0, Y: 2, Z: 10},
		math3d.DegToRad(60),
		16.0/9.0,
		0.1,
		500,
	)
	origPos := gameCam3D.Pos
	origRot := gameCam3D.Rot
	origProj := gameCam3D.Projection

	sc3D := scene3d.NewScene()
	w := entities.NewWorld()
	hiddenEnt := w.Spawn()
	entities.Set(w, hiddenEnt, sceneformat.ObjectRef{ID: "behind_wall", Layer: "world3d"})

	// Place a 3D node off to +X=50 so the game's camera looking down -Z at x=0 cannot see it.
	node := scene3d.NewNode("behind_wall")
	node.SetPosition(math3d.Vec3{X: 50, Y: 2, Z: 0})
	node.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -1, Y: -1, Z: -1},
		Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
	})
	node.UserData = hiddenEnt
	if err := sc3D.Add(node); err != nil {
		t.Fatal(err)
	}

	loop := &gameloop.Loop{
		Rate: 60,
		Update: func(dt time.Duration) {
			gameCam3D.Pos.Z -= 0.5
		},
	}

	bridge := mcp.New(mcp.Config{
		World:        w,
		Loop:         loop,
		Scene3DFunc:  func() *scene3d.Scene { return sc3D },
		Camera3DFunc: func() *scene3d.Camera { return gameCam3D },
		ViewSizeFunc: func() core.Size { return core.Size{Width: 640, Height: 360} },
	})

	// Before override, center click misses behind_wall.
	miss := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{"x": 320, "y": 180})
	if len(miss.Hits) != 0 {
		t.Fatalf("expected miss before 3D override, got %+v", miss.Hits)
	}

	// Fly the detached 3D camera to (50, 2, 6), looking straight down -Z (yaw=0, pitch=0), fov=75.
	onRes := callJSONTool[mcp.CameraOverrideResult](t, bridge, mcp.ToolCameraOverride, map[string]any{
		"enabled":  true,
		"position": map[string]any{"x": 50, "y": 2, "z": 6},
		"yaw":      0,
		"pitch":    0,
		"fov":      75,
	})
	if !onRes.Enabled || onRes.Mode != "3d" || onRes.Position == nil || onRes.Position.X != 50 || onRes.FOV == nil || *onRes.FOV != 75 {
		t.Fatalf("3D override result = %+v", onRes)
	}

	// Game camera is completely untouched.
	if gameCam3D.Pos != origPos || gameCam3D.Rot != origRot || gameCam3D.Projection != origProj {
		t.Fatalf("gameCam3D mutated while overridden: %+v", gameCam3D)
	}

	// Detached camera has the requested FOV and pose, and picking hits behind_wall.
	overrideCam := bridge.Camera3D()
	if overrideCam == gameCam3D {
		t.Fatal("Bridge.Camera3D() returned gameCam3D while overridden")
	}
	if !(math.Abs(float64(math3d.RadToDeg(overrideCam.Projection.FOVY)-75)) <= 1e-3) {
		t.Fatalf("overrideCam FOV = %v deg, want 75", math3d.RadToDeg(overrideCam.Projection.FOVY))
	}
	hitRes := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{"x": 320, "y": 180})
	if hitRes.Hit == nil || hitRes.Hit.ObjectRef != "behind_wall" {
		t.Fatalf("pick under overridden 3D camera = %+v, want behind_wall", hitRes.Hit)
	}

	// Stepping while overridden moves gameCam3D normally without touching overrideCam.
	callJSONTool[mcp.LoopStepResult](t, bridge, mcp.ToolLoopStep, map[string]any{"count": 4})
	if !(math.Abs(float64(gameCam3D.Pos.Z-8.0)) <= 1e-4) {
		t.Fatalf("gameCam3D.Pos.Z after 4 steps = %v, want 8.0", gameCam3D.Pos.Z)
	}
	if overrideCam.Pos.X != 50 || overrideCam.Pos.Z != 6 {
		t.Fatalf("overrideCam mutated by game steps: %+v", overrideCam.Pos)
	}

	// Disabling override restores exact gameCam3D.
	offRes := callJSONTool[mcp.CameraOverrideResult](t, bridge, mcp.ToolCameraOverride, map[string]any{"enabled": false})
	if offRes.Enabled || bridge.Camera3D() != gameCam3D {
		t.Fatalf("after disable: res=%+v, cam=%p (want %p)", offRes, bridge.Camera3D(), gameCam3D)
	}
	if gameCam3D.Rot != origRot || gameCam3D.Projection != origProj {
		t.Fatalf("gameCam3D rotation/projection changed: rot=%+v proj=%+v", gameCam3D.Rot, gameCam3D.Projection)
	}
}

func TestCameraOverrideValidation(t *testing.T) {
	cam2D := &tilemap.Camera{X: 0, Y: 0, Zoom: 1, Width: 320, Height: 180}
	cam3D := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	bridge := mcp.New(mcp.Config{
		CameraFunc:   func() *tilemap.Camera { return cam2D },
		Camera3DFunc: func() *scene3d.Camera { return cam3D },
	})

	cases := []struct {
		name string
		args string
		want string
	}{
		{"missing enabled", `{}`, "enabled is required"},
		{"mix 2d and 3d", `{"enabled":true,"x":10,"yaw":1}`, "cannot mix 2D"},
		{"non-positive zoom", `{"enabled":true,"zoom":0}`, "zoom must be"},
		{"fov out of range", `{"enabled":true,"fov":180}`, "fov must be"},
		{"unknown field", `{"enabled":true,"roll":1}`, "unknown field"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := bridge.CallTool(context.Background(), mcp.ToolCameraOverride, json.RawMessage(tc.args)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CallTool(%s) err = %v, want substring %q", tc.args, err, tc.want)
			}
		})
	}
}

func TestCameraOverrideClearedOnDetachAndViewportSizeFallback(t *testing.T) {
	gameCam := &tilemap.Camera{X: 10, Y: 20, Zoom: 1}
	vp := screen.Viewport{Width: 320, Height: 180, Mode: screen.ModeFit}
	var b *mcp.Bridge
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		b, err = mcp.Attach(cx, mcp.Config{
			CameraFunc: func() *tilemap.Camera { return gameCam },
			Viewport:   &vp,
		})
		if err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})

	app.Post(func() {
		res := callJSONTool[mcp.CameraOverrideResult](t, b, mcp.ToolCameraOverride, map[string]any{
			"enabled": true,
			"x":       250,
			"y":       120,
			"zoom":    2,
		})
		if res.Width == nil || *res.Width != 320 || res.Height == nil || *res.Height != 180 {
			t.Errorf("override viewport fallback size = (%v, %v), want (320, 180)", res.Width, res.Height)
		}
		if drawCam := b.Camera(); drawCam == gameCam || drawCam.Width != 320 || drawCam.Height != 180 {
			t.Errorf("Camera() while overridden = %+v, want detached 320x180", drawCam)
		}
		b.Detach()
		if b.CameraOverrideActive() {
			t.Error("CameraOverrideActive() = true after Detach")
		}
		if b.Camera() != gameCam {
			t.Errorf("Camera() after Detach = %p, want %p", b.Camera(), gameCam)
		}
	})
	app.Settle()
}
