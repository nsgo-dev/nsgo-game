//go:build !release

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/automation"
)

const (
	maxOverridePitchRad = float32(89 * math.Pi / 180)
	defaultOverrideFOV  = float32(60)
)

type cameraOverrideState struct {
	enabled2D bool
	cam2D     tilemap.Camera

	enabled3D bool
	cam3D     scene3d.Camera
	yaw3D     float32
	pitch3D   float32
	fov3D     float32
}

var schemaCameraOverride = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["enabled"],
	"properties": {
		"enabled": {
			"type": "boolean",
			"description": "Enable or disable the detached debug camera override. Disabling restores the game's own camera without modifying game state."
		},
		"x": {
			"type": "number",
			"description": "2D detached camera center X in world coordinates."
		},
		"y": {
			"type": "number",
			"description": "2D detached camera center Y in world coordinates."
		},
		"zoom": {
			"type": "number",
			"exclusiveMinimum": 0,
			"description": "2D detached camera zoom scale (> 0)."
		},
		"position": {
			"type": "object",
			"additionalProperties": false,
			"required": ["x", "y", "z"],
			"properties": {
				"x": {"type": "number"},
				"y": {"type": "number"},
				"z": {"type": "number"}
			},
			"description": "3D detached camera world position."
		},
		"yaw": {
			"type": "number",
			"description": "3D detached camera yaw in radians around +Y (0 faces -Z)."
		},
		"pitch": {
			"type": "number",
			"description": "3D detached camera pitch in radians (positive looks up, clamped to [-89deg, +89deg])."
		},
		"fov": {
			"type": "number",
			"exclusiveMinimum": 0,
			"exclusiveMaximum": 180,
			"description": "3D detached camera vertical field of view in degrees (0..180)."
		}
	}
}`)

func (b *Bridge) cameraOverrideTools() []automation.Tool {
	return []automation.Tool{
		{
			Name:        ToolCameraOverride,
			Description: "Enable, update, or disable a detached 2D (x, y, zoom) or 3D (position, yaw, pitch, fov) debug camera override for rendering without touching game state.",
			InputSchema: schemaCameraOverride,
			Handler:     b.handleCameraOverride,
		},
	}
}

func (b *Bridge) clearCameraOverride() {
	if b == nil {
		return
	}
	b.camOverride = cameraOverrideState{}
}

// CameraOverrideActive reports whether a 2D or 3D detached debug camera override is currently enabled on b.
func (b *Bridge) CameraOverrideActive() bool {
	return b != nil && (b.camOverride.enabled2D || b.camOverride.enabled3D)
}

// Camera returns the 2D camera the game should draw with: the bridge's detached override camera while a 2D override is enabled, or the game's own camera (from Config.CameraFunc, Config.Camera, or the current active scene's Camera) otherwise.
// Game simulation steps should continue using the game's own camera directly so steps remain unaffected while overridden.
func (b *Bridge) Camera() *tilemap.Camera {
	if b == nil {
		return nil
	}
	gameCam := b.gameCamera2D()
	if !b.camOverride.enabled2D {
		return gameCam
	}
	if gameCam != nil && gameCam.Width > 0 && gameCam.Height > 0 {
		b.camOverride.cam2D.Width = gameCam.Width
		b.camOverride.cam2D.Height = gameCam.Height
	} else if vp, ok := b.activeViewport(); ok {
		b.camOverride.cam2D.Width = vp.Width
		b.camOverride.cam2D.Height = vp.Height
	}
	return &b.camOverride.cam2D
}

// Camera3D returns the 3D camera the game should draw with: the bridge's detached override camera while a 3D override is enabled, or the game's own 3D camera (from Config.Camera3DFunc or Config.Camera3D) otherwise.
// Game simulation steps should continue using the game's own 3D camera directly so steps remain unaffected while overridden.
func (b *Bridge) Camera3D() *scene3d.Camera {
	if b == nil {
		return nil
	}
	gameCam := b.gameCamera3D()
	if !b.camOverride.enabled3D {
		return gameCam
	}
	if gameCam != nil {
		if gameCam.Projection.Aspect > 0 {
			b.camOverride.cam3D.Projection.Aspect = gameCam.Projection.Aspect
		}
		if gameCam.Projection.Near > 0 {
			b.camOverride.cam3D.Projection.Near = gameCam.Projection.Near
		}
		if gameCam.Projection.Far > b.camOverride.cam3D.Projection.Near {
			b.camOverride.cam3D.Projection.Far = gameCam.Projection.Far
		}
	}
	return &b.camOverride.cam3D
}

// WithDrawCamera temporarily swaps the active 2D scenes' Camera pointers to the bridge's detached override camera for the duration of fn, then restores each scene's original Camera pointer before returning.
// When no 2D override is active, fn runs directly without touching any scene.
func (b *Bridge) WithDrawCamera(fn func()) {
	if fn == nil {
		return
	}
	if b == nil || !b.camOverride.enabled2D {
		fn()
		return
	}
	overrideCam := b.Camera()
	if overrideCam == nil {
		fn()
		return
	}
	type savedCam struct {
		sc  *scene.Scene
		cam *tilemap.Camera
	}
	var saved []savedCam
	seen := make(map[*scene.Scene]struct{})
	swapScene := func(sc *scene.Scene) {
		if sc == nil {
			return
		}
		if _, dup := seen[sc]; dup {
			return
		}
		seen[sc] = struct{}{}
		saved = append(saved, savedCam{sc: sc, cam: sc.Camera})
		sc.Camera = overrideCam
	}
	if _, scenes, err := b.resolveScreenshotScenes(""); err == nil {
		for _, sc := range scenes {
			swapScene(sc)
		}
	}
	if cur := b.currentActiveScene(); cur != nil {
		swapScene(cur)
	}
	defer func() {
		for i := len(saved) - 1; i >= 0; i-- {
			saved[i].sc.Camera = saved[i].cam
		}
	}()
	fn()
}

type cameraOverrideArgs struct {
	Enabled  *bool    `json:"enabled"`
	X        *float64 `json:"x"`
	Y        *float64 `json:"y"`
	Zoom     *float64 `json:"zoom"`
	Position *Vec3    `json:"position"`
	Yaw      *float64 `json:"yaw"`
	Pitch    *float64 `json:"pitch"`
	FOV      *float64 `json:"fov"`
}

func (b *Bridge) handleCameraOverride(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[cameraOverrideArgs](raw)
	if err != nil {
		return nil, err
	}
	if args.Enabled == nil {
		return nil, errors.New("mcp: enabled is required")
	}

	has2D := args.X != nil || args.Y != nil || args.Zoom != nil
	has3D := args.Position != nil || args.Yaw != nil || args.Pitch != nil || args.FOV != nil
	if has2D && has3D {
		return nil, errors.New("mcp: cannot mix 2D (x, y, zoom) and 3D (position, yaw, pitch, fov) camera override fields")
	}

	if !*args.Enabled {
		wasMode := ""
		switch {
		case b.camOverride.enabled3D:
			wasMode = "3d"
		case b.camOverride.enabled2D:
			wasMode = "2d"
		}
		b.clearCameraOverride()
		return b.restoredCameraResult(wasMode), nil
	}

	// Validate supplied coordinates and parameters.
	if args.X != nil {
		if err := validateCoord("x", *args.X); err != nil {
			return nil, err
		}
	}
	if args.Y != nil {
		if err := validateCoord("y", *args.Y); err != nil {
			return nil, err
		}
	}
	if args.Zoom != nil {
		if math.IsNaN(*args.Zoom) || math.IsInf(*args.Zoom, 0) || *args.Zoom <= 0 || *args.Zoom > math.MaxFloat32 {
			return nil, errors.New("mcp: zoom must be a finite positive number")
		}
	}
	if args.Position != nil {
		if err := validateCoord("position.x", float64(args.Position.X)); err != nil {
			return nil, err
		}
		if err := validateCoord("position.y", float64(args.Position.Y)); err != nil {
			return nil, err
		}
		if err := validateCoord("position.z", float64(args.Position.Z)); err != nil {
			return nil, err
		}
	}
	if args.Yaw != nil {
		if err := validateCoord("yaw", *args.Yaw); err != nil {
			return nil, err
		}
	}
	if args.Pitch != nil {
		if err := validateCoord("pitch", *args.Pitch); err != nil {
			return nil, err
		}
	}
	if args.FOV != nil {
		if math.IsNaN(*args.FOV) || math.IsInf(*args.FOV, 0) || *args.FOV <= 0 || *args.FOV >= 180 {
			return nil, errors.New("mcp: fov must be a finite angle in (0, 180) degrees")
		}
	}

	// Select target mode (2D vs 3D).
	mode := ""
	switch {
	case has3D:
		mode = "3d"
	case has2D:
		mode = "2d"
	case b.camOverride.enabled3D:
		mode = "3d"
	case b.camOverride.enabled2D:
		mode = "2d"
	default:
		if b.gameCamera2D() != nil {
			mode = "2d"
		} else if b.gameCamera3D() != nil {
			mode = "3d"
		} else {
			return nil, errors.New("mcp: no camera configured (set Config.CameraFunc, Config.Camera, Scene.Camera, Config.Camera3DFunc, or Config.Camera3D)")
		}
	}

	if mode == "2d" {
		gameCam := b.gameCamera2D()
		if gameCam == nil {
			return nil, errors.New("mcp: no 2D camera configured (set Config.CameraFunc, Config.Camera, or Scene.Camera)")
		}
		if !b.camOverride.enabled2D {
			zoom := gameCam.Zoom
			if zoom <= 0 {
				zoom = 1
			}
			b.camOverride.cam2D = tilemap.Camera{
				X:        gameCam.X,
				Y:        gameCam.Y,
				Zoom:     zoom,
				Rotation: gameCam.Rotation,
				Width:    gameCam.Width,
				Height:   gameCam.Height,
			}
			b.camOverride.enabled2D = true
			b.camOverride.enabled3D = false
		}
		if args.X != nil {
			b.camOverride.cam2D.X = float32(*args.X)
		}
		if args.Y != nil {
			b.camOverride.cam2D.Y = float32(*args.Y)
		}
		if args.Zoom != nil {
			b.camOverride.cam2D.Zoom = float32(*args.Zoom)
		}
		if gameCam.Width > 0 && gameCam.Height > 0 {
			b.camOverride.cam2D.Width = gameCam.Width
			b.camOverride.cam2D.Height = gameCam.Height
		} else if vp, ok := b.activeViewport(); ok {
			b.camOverride.cam2D.Width = vp.Width
			b.camOverride.cam2D.Height = vp.Height
		}
		return camera2DOverrideResult(true, &b.camOverride.cam2D), nil
	}

	// 3D mode.
	gameCam := b.gameCamera3D()
	if gameCam == nil {
		return nil, errors.New("mcp: no 3D camera configured (set Config.Camera3DFunc or Config.Camera3D)")
	}
	if !b.camOverride.enabled3D {
		yaw, pitch := camera3DYawPitchFromForward(gameCam.Forward())
		fov := defaultOverrideFOV
		if gameCam.Projection.FOVY > 0 {
			fov = math3d.RadToDeg(gameCam.Projection.FOVY)
		}
		proj := gameCam.Projection
		if proj.Aspect <= 0 {
			proj.Aspect = 16.0 / 9.0
		}
		if proj.Near <= 0 {
			proj.Near = 0.1
		}
		if proj.Far <= proj.Near {
			proj.Far = 1000
		}
		proj.Kind = scene3d.ProjectionPerspective
		proj.FOVY = math3d.DegToRad(fov)
		b.camOverride.cam3D = scene3d.Camera{
			Pos:        gameCam.Pos,
			Rot:        camera3DRotation(yaw, pitch),
			Projection: proj,
		}
		b.camOverride.yaw3D = yaw
		b.camOverride.pitch3D = pitch
		b.camOverride.fov3D = fov
		b.camOverride.enabled3D = true
		b.camOverride.enabled2D = false
	}
	if args.Position != nil {
		b.camOverride.cam3D.Pos = math3d.Vec3{X: args.Position.X, Y: args.Position.Y, Z: args.Position.Z}
	}
	if args.Yaw != nil {
		b.camOverride.yaw3D = float32(*args.Yaw)
	}
	if args.Pitch != nil {
		b.camOverride.pitch3D = clampOverridePitch(float32(*args.Pitch))
	}
	if args.FOV != nil {
		b.camOverride.fov3D = float32(*args.FOV)
		b.camOverride.cam3D.Projection.Kind = scene3d.ProjectionPerspective
		b.camOverride.cam3D.Projection.FOVY = math3d.DegToRad(b.camOverride.fov3D)
	}
	b.camOverride.cam3D.Rot = camera3DRotation(b.camOverride.yaw3D, b.camOverride.pitch3D)
	return camera3DOverrideResult(true, &b.camOverride.cam3D, b.camOverride.yaw3D, b.camOverride.pitch3D, b.camOverride.fov3D), nil
}

func (b *Bridge) restoredCameraResult(preferredMode string) CameraOverrideResult {
	if preferredMode == "3d" {
		if cam := b.gameCamera3D(); cam != nil {
			yaw, pitch := camera3DYawPitchFromForward(cam.Forward())
			fov := defaultOverrideFOV
			if cam.Projection.FOVY > 0 {
				fov = math3d.RadToDeg(cam.Projection.FOVY)
			}
			return camera3DOverrideResult(false, cam, yaw, pitch, fov)
		}
	}
	if cam := b.gameCamera2D(); cam != nil {
		return camera2DOverrideResult(false, cam)
	}
	if cam := b.gameCamera3D(); cam != nil {
		yaw, pitch := camera3DYawPitchFromForward(cam.Forward())
		fov := defaultOverrideFOV
		if cam.Projection.FOVY > 0 {
			fov = math3d.RadToDeg(cam.Projection.FOVY)
		}
		return camera3DOverrideResult(false, cam, yaw, pitch, fov)
	}
	return CameraOverrideResult{Enabled: false}
}

func camera2DOverrideResult(enabled bool, cam *tilemap.Camera) CameraOverrideResult {
	zoom := cam.Zoom
	if zoom <= 0 {
		zoom = 1
	}
	x, y, rot := cam.X, cam.Y, cam.Rotation
	w, h := cam.Width, cam.Height
	return CameraOverrideResult{
		Enabled:  enabled,
		Mode:     "2d",
		X:        &x,
		Y:        &y,
		Zoom:     &zoom,
		Rotation: &rot,
		Width:    &w,
		Height:   &h,
	}
}

func camera3DOverrideResult(enabled bool, cam *scene3d.Camera, yaw, pitch, fov float32) CameraOverrideResult {
	pos := Vec3{X: cam.Pos.X, Y: cam.Pos.Y, Z: cam.Pos.Z}
	return CameraOverrideResult{
		Enabled:  enabled,
		Mode:     "3d",
		Position: &pos,
		Yaw:      &yaw,
		Pitch:    &pitch,
		FOV:      &fov,
	}
}

func clampOverridePitch(p float32) float32 {
	if p > maxOverridePitchRad {
		return maxOverridePitchRad
	}
	if p < -maxOverridePitchRad {
		return -maxOverridePitchRad
	}
	return p
}

func camera3DRotation(yaw, pitch float32) math3d.Quat {
	return math3d.QuatFromEuler(clampOverridePitch(pitch), yaw, 0)
}

func camera3DYawPitchFromForward(fwd math3d.Vec3) (yaw, pitch float32) {
	n := fwd.Norm()
	if n.LenSq() == 0 {
		return 0, 0
	}
	y := float64(n.Y)
	if y > 1 {
		y = 1
	} else if y < -1 {
		y = -1
	}
	pitch = clampOverridePitch(float32(math.Asin(y)))
	yaw = float32(math.Atan2(float64(-n.X), float64(-n.Z)))
	return yaw, pitch
}
