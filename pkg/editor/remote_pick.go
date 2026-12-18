package editor

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo/core"
)

const remoteMaxFlyPitch = float32(89 * math.Pi / 180)

// RemotePickMode reports whether clicking the game view while connected picks live entities via game_entity_at.
func (e *Editor) RemotePickMode() bool {
	if e == nil {
		return false
	}
	e.remote.mu.Lock()
	on := e.remote.pickMode && e.remote.snap.Connected
	e.remote.mu.Unlock()
	return on
}

// SetRemotePickMode toggles the Play bar's Select mode for picking entities by clicking the running game view.
func (e *Editor) SetRemotePickMode(on bool) {
	if e == nil {
		return
	}
	e.remote.mu.Lock()
	if on && !e.remote.snap.Connected {
		e.remote.mu.Unlock()
		return
	}
	if e.remote.pickMode == on {
		e.remote.mu.Unlock()
		return
	}
	e.remote.pickMode = on
	if !on {
		e.remote.pickHits = nil
		e.remote.pickIndex = 0
	}
	e.remote.seq++
	e.remote.mu.Unlock()
	if on {
		e.Status = "Remote select active — click game view to pick, Alt-click to cycle"
	} else {
		e.Status = "Remote select off"
	}
	e.notify()
}

// RemotePickHits returns a copy of the ordered hits from the most recent RemotePickAt call.
func (e *Editor) RemotePickHits() []gamemcp.PickHit {
	if e == nil {
		return nil
	}
	e.remote.mu.Lock()
	defer e.remote.mu.Unlock()
	if len(e.remote.pickHits) == 0 {
		return nil
	}
	return slices.Clone(e.remote.pickHits)
}

// RemotePickIndex returns the 0-based index of the currently picked hit within RemotePickHits.
func (e *Editor) RemotePickIndex() int {
	if e == nil {
		return 0
	}
	e.remote.mu.Lock()
	idx := e.remote.pickIndex
	e.remote.mu.Unlock()
	return idx
}

// RemotePickAt calls game_entity_at at (x, y) on the connected running game, switches the scene tree to the Remote tab,
// and selects the topmost hit (or cycles through overlapping hits when cycle is true, as on Alt-click) in the Remote tab and inspector.
func (e *Editor) RemotePickAt(x, y float32, cycle bool) (*gamemcp.PickHit, error) {
	return e.remotePickAtSpace(x, y, "", cycle)
}

func (e *Editor) remotePickAtSpace(x, y float32, space string, cycle bool) (*gamemcp.PickHit, error) {
	cs, ctx, err := e.remoteSession()
	if err != nil {
		return nil, err
	}
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return nil, errors.New("editor: pick coordinates must be finite")
	}

	args := map[string]any{
		"x":   x,
		"y":   y,
		"all": true,
	}
	if space != "" {
		args["space"] = space
	}
	var res gamemcp.EntityAtResult
	if err := callRemoteToolJSON(ctx, cs, gamemcp.ToolEntityAt, args, &res); err != nil {
		return nil, err
	}

	if len(res.Hits) == 0 {
		e.remote.mu.Lock()
		if e.remote.session != cs {
			e.remote.mu.Unlock()
			return nil, ErrRemoteNotConnected
		}
		e.remote.pickHits = nil
		e.remote.pickIndex = 0
		e.remote.snap.SelectedRef = ""
		e.remote.snap.Inspected = nil
		e.publishSnapLocked()
		e.remote.mu.Unlock()
		e.postRemoteStatus("No entity at clicked point")
		return nil, nil
	}

	e.remote.mu.Lock()
	if e.remote.session != cs {
		e.remote.mu.Unlock()
		return nil, ErrRemoteNotConnected
	}
	curSelected := e.remote.snap.SelectedRef
	prevHits := e.remote.pickHits
	prevIdx := e.remote.pickIndex
	idx := 0
	if cycle && len(res.Hits) > 1 {
		matched := false
		if curSelected != "" {
			for i, h := range res.Hits {
				if h.Ref == curSelected {
					idx = (i + 1) % len(res.Hits)
					matched = true
					break
				}
			}
		}
		if !matched && len(prevHits) == len(res.Hits) && samePickHitStack(prevHits, res.Hits) {
			idx = (prevIdx + 1) % len(res.Hits)
		}
	}
	chosen := res.Hits[idx]
	e.remote.pickHits = slices.Clone(res.Hits)
	e.remote.pickIndex = idx
	e.remote.tab = SceneTreeRemote
	e.remote.seq++
	e.remote.mu.Unlock()

	if chosen.Ref != "" {
		if err := e.SelectRemoteEntity(chosen.Ref); err != nil {
			return nil, err
		}
	} else {
		e.postRemoteNotify()
	}

	label := pickHitDisplayName(chosen)
	if len(res.Hits) > 1 {
		e.postRemoteStatus(fmt.Sprintf("Picked %s (%d/%d) — Alt-click to cycle", label, idx+1, len(res.Hits)))
	} else {
		e.postRemoteStatus(fmt.Sprintf("Picked %s", label))
	}
	cp := chosen
	return &cp, nil
}

func samePickHitStack(a, b []gamemcp.PickHit) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Ref != b[i].Ref || a[i].ObjectRef != b[i].ObjectRef || a[i].Layer != b[i].Layer || a[i].Kind != b[i].Kind {
			return false
		}
	}
	return true
}

func pickHitDisplayName(h gamemcp.PickHit) string {
	switch {
	case h.Name != "":
		return h.Name
	case h.ObjectRef != "":
		return h.ObjectRef
	case h.Ref != "":
		return h.Ref
	case h.Layer != "":
		return h.Layer
	default:
		return "entity"
	}
}

func (e *Editor) remotePickPointFromCanvas(x, y float32) (float32, float32, string) {
	if e == nil || e.ViewMode == ViewMode3D {
		return x, y, ""
	}
	gx, gy := e.CanvasToScreen(x, y)
	return gx, gy, "game"
}

// RemoteFreeCamera reports whether the detached debug camera override is currently enabled on the connected game.
func (e *Editor) RemoteFreeCamera() bool {
	if e == nil {
		return false
	}
	e.remote.mu.Lock()
	on := e.remote.freeCamEnabled && e.remote.snap.Connected
	e.remote.mu.Unlock()
	return on
}

// RemoteFreeCameraMode returns "2d", "3d", or "" for the currently active remote free camera.
func (e *Editor) RemoteFreeCameraMode() string {
	if e == nil {
		return ""
	}
	e.remote.mu.Lock()
	defer e.remote.mu.Unlock()
	if !e.remote.freeCamEnabled || !e.remote.snap.Connected {
		return ""
	}
	return e.remote.freeCam.Mode
}

// RemoteFreeCameraState returns the latest CameraOverrideResult reported by the connected game.
func (e *Editor) RemoteFreeCameraState() gamemcp.CameraOverrideResult {
	if e == nil {
		return gamemcp.CameraOverrideResult{}
	}
	e.remote.mu.Lock()
	st := e.remote.freeCam
	e.remote.mu.Unlock()
	return st
}

func (e *Editor) remoteFreeCam2DActive() bool {
	return e != nil && e.RemoteFreeCameraMode() == "2d"
}

func (e *Editor) remoteFreeCam3DActive() bool {
	return e != nil && e.RemoteFreeCameraMode() == "3d"
}

// SetRemoteFreeCamera enables or disables the running game's detached debug camera via game_camera_override.
func (e *Editor) SetRemoteFreeCamera(enabled bool) error {
	cs, ctx, err := e.remoteSession()
	if err != nil {
		return err
	}
	var res gamemcp.CameraOverrideResult
	if err := callRemoteToolJSON(ctx, cs, gamemcp.ToolCameraOverride, map[string]any{
		"enabled": enabled,
	}, &res); err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session != cs {
		e.remote.mu.Unlock()
		return ErrRemoteNotConnected
	}
	e.remote.freeCamEnabled = res.Enabled
	e.remote.freeCam = res
	if !res.Enabled {
		e.remote.freeCamFly = false
	}
	e.remote.seq++
	e.remote.mu.Unlock()

	if res.Enabled {
		switch res.Mode {
		case "3d":
			e.postRemoteStatus("Free camera active (3D) — right-drag to look, WASD/QE to fly")
		default:
			e.postRemoteStatus("Free camera active (2D) — drag to pan, wheel/pinch to zoom")
		}
	} else {
		e.postRemoteStatus("Restored game camera")
	}
	return nil
}

// RemotePanCamera2D pans the detached 2D debug camera by (dx, dy) viewport points and pushes the new pose via game_camera_override.
func (e *Editor) RemotePanCamera2D(dx, dy float32) error {
	if !isFiniteFloat32(dx) || !isFiniteFloat32(dy) || (dx == 0 && dy == 0) {
		return nil
	}
	cs, ctx, err := e.remoteSession()
	if err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session != cs || !e.remote.freeCamEnabled || e.remote.freeCam.Mode != "2d" {
		e.remote.mu.Unlock()
		return errors.New("editor: 2D remote free camera is not active")
	}
	var cx, cy, zoom, rot float32 = 0, 0, 1, 0
	if e.remote.freeCam.X != nil {
		cx = *e.remote.freeCam.X
	}
	if e.remote.freeCam.Y != nil {
		cy = *e.remote.freeCam.Y
	}
	if e.remote.freeCam.Zoom != nil && *e.remote.freeCam.Zoom > 0 {
		zoom = *e.remote.freeCam.Zoom
	}
	if e.remote.freeCam.Rotation != nil {
		rot = *e.remote.freeCam.Rotation
	}
	d := math2d.Rotate(rot).TransformVector(math2d.Vec2{X: dx / zoom, Y: dy / zoom})
	nx := cx - d.X
	ny := cy - d.Y
	e.remote.freeCam.X = &nx
	e.remote.freeCam.Y = &ny
	e.remote.mu.Unlock()

	var res gamemcp.CameraOverrideResult
	if err := callRemoteToolJSON(ctx, cs, gamemcp.ToolCameraOverride, map[string]any{
		"enabled": true,
		"x":       nx,
		"y":       ny,
		"zoom":    zoom,
	}, &res); err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session == cs && e.remote.freeCamEnabled {
		e.remote.freeCam = res
		e.remote.seq++
	}
	e.remote.mu.Unlock()
	e.postRemoteNotify()
	return nil
}

// RemoteZoomCamera2D zooms the detached 2D debug camera by factor about canvas point (x, y) and pushes the new pose via game_camera_override.
func (e *Editor) RemoteZoomCamera2D(x, y, factor float32) error {
	cw, ch := e.CanvasSize()
	return e.remoteZoomCamera2D(x, y, factor, cw, ch)
}

func (e *Editor) remoteZoomCamera2D(x, y, factor, cw, ch float32) error {
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) || !isFiniteFloat32(factor) || factor <= 0 {
		return nil
	}
	cs, ctx, err := e.remoteSession()
	if err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session != cs || !e.remote.freeCamEnabled || e.remote.freeCam.Mode != "2d" {
		e.remote.mu.Unlock()
		return errors.New("editor: 2D remote free camera is not active")
	}
	var cx, cy, zoom, rot float32 = 0, 0, 1, 0
	if e.remote.freeCam.X != nil {
		cx = *e.remote.freeCam.X
	}
	if e.remote.freeCam.Y != nil {
		cy = *e.remote.freeCam.Y
	}
	if e.remote.freeCam.Zoom != nil && *e.remote.freeCam.Zoom > 0 {
		zoom = *e.remote.freeCam.Zoom
	}
	if e.remote.freeCam.Rotation != nil {
		rot = *e.remote.freeCam.Rotation
	}
	if e.remote.freeCam.Width != nil && *e.remote.freeCam.Width > 0 && e.remote.freeCam.Height != nil && *e.remote.freeCam.Height > 0 {
		cw, ch = *e.remote.freeCam.Width, *e.remote.freeCam.Height
	}
	newZoom := clampView2DZoom(zoom * factor)
	if newZoom == zoom {
		e.remote.mu.Unlock()
		return nil
	}
	// Keep the world point under (x, y) fixed across the zoom change.
	oldOffset := math2d.Rotate(rot).TransformVector(math2d.Vec2{X: (x - cw/2) / zoom, Y: (y - ch/2) / zoom})
	wx, wy := cx+oldOffset.X, cy+oldOffset.Y
	newOffset := math2d.Rotate(rot).TransformVector(math2d.Vec2{X: (x - cw/2) / newZoom, Y: (y - ch/2) / newZoom})
	nx, ny := wx-newOffset.X, wy-newOffset.Y
	e.remote.freeCam.X = &nx
	e.remote.freeCam.Y = &ny
	e.remote.freeCam.Zoom = &newZoom
	e.remote.mu.Unlock()

	var res gamemcp.CameraOverrideResult
	if err := callRemoteToolJSON(ctx, cs, gamemcp.ToolCameraOverride, map[string]any{
		"enabled": true,
		"x":       nx,
		"y":       ny,
		"zoom":    newZoom,
	}, &res); err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session == cs && e.remote.freeCamEnabled {
		e.remote.freeCam = res
		e.remote.seq++
	}
	e.remote.mu.Unlock()
	e.postRemoteNotify()
	return nil
}

// RemoteBeginFly3D starts a right-button flight on the detached 3D remote camera.
func (e *Editor) RemoteBeginFly3D() bool {
	if e == nil || !e.remoteFreeCam3DActive() {
		return false
	}
	e.remote.mu.Lock()
	e.remote.freeCamFly = true
	e.remote.seq++
	e.remote.mu.Unlock()
	if e.FlySpeed3D <= 0 {
		e.FlySpeed3D = 10
	}
	e.notify()
	return true
}

// RemoteFlying3D reports whether the detached 3D remote camera is actively flying.
func (e *Editor) RemoteFlying3D() bool {
	if e == nil {
		return false
	}
	e.remote.mu.Lock()
	flying := e.remote.freeCamFly && e.remote.freeCamEnabled && e.remote.snap.Connected && e.remote.freeCam.Mode == "3d"
	e.remote.mu.Unlock()
	return flying
}

// RemoteEndFly3D ends an active flight on the detached 3D remote camera without turning off Free camera.
func (e *Editor) RemoteEndFly3D() {
	if e == nil {
		return
	}
	e.remote.mu.Lock()
	if !e.remote.freeCamFly {
		e.remote.mu.Unlock()
		return
	}
	e.remote.freeCamFly = false
	e.remote.seq++
	e.remote.mu.Unlock()
	e.notify()
}

// RemoteFlyLook3D rotates the detached 3D debug camera by pointer delta (dx, dy) points and pushes the new pose via game_camera_override.
func (e *Editor) RemoteFlyLook3D(dx, dy float32) error {
	if !isFiniteFloat32(dx) || !isFiniteFloat32(dy) || (dx == 0 && dy == 0) {
		return nil
	}
	cs, ctx, err := e.remoteSession()
	if err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session != cs || !e.remote.freeCamEnabled || e.remote.freeCam.Mode != "3d" {
		e.remote.mu.Unlock()
		return errors.New("editor: 3D remote free camera is not active")
	}
	pos := gamemcp.Vec3{}
	if e.remote.freeCam.Position != nil {
		pos = *e.remote.freeCam.Position
	}
	var yaw, pitch, fov float32 = 0, 0, 60
	if e.remote.freeCam.Yaw != nil {
		yaw = *e.remote.freeCam.Yaw
	}
	if e.remote.freeCam.Pitch != nil {
		pitch = *e.remote.freeCam.Pitch
	}
	if e.remote.freeCam.FOV != nil && *e.remote.freeCam.FOV > 0 {
		fov = *e.remote.freeCam.FOV
	}
	yaw -= dx * lookPerPixel3D
	pitch -= dy * lookPerPixel3D
	if pitch > remoteMaxFlyPitch {
		pitch = remoteMaxFlyPitch
	}
	if pitch < -remoteMaxFlyPitch {
		pitch = -remoteMaxFlyPitch
	}
	e.remote.freeCam.Yaw = &yaw
	e.remote.freeCam.Pitch = &pitch
	e.remote.mu.Unlock()

	var res gamemcp.CameraOverrideResult
	if err := callRemoteToolJSON(ctx, cs, gamemcp.ToolCameraOverride, map[string]any{
		"enabled":  true,
		"position": pos,
		"yaw":      yaw,
		"pitch":    pitch,
		"fov":      fov,
	}, &res); err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session == cs && e.remote.freeCamEnabled {
		e.remote.freeCam = res
		e.remote.seq++
	}
	e.remote.mu.Unlock()
	e.postRemoteNotify()
	return nil
}

// RemoteFlyMove3D translates the detached 3D debug camera along camera right, world up, and camera forward axes and pushes the new pose via game_camera_override.
func (e *Editor) RemoteFlyMove3D(right, up, forward float32, fast bool, dt time.Duration) error {
	var speed float32
	if e != nil {
		speed = e.FlySpeed3D
	}
	return e.remoteFlyMove3D(right, up, forward, fast, dt, speed)
}

func (e *Editor) remoteFlyMove3D(right, up, forward float32, fast bool, dt time.Duration, speed float32) error {
	if dt <= 0 || !isFiniteFloat32(right) || !isFiniteFloat32(up) || !isFiniteFloat32(forward) {
		return nil
	}
	n := float32(math.Sqrt(float64(right*right + up*up + forward*forward)))
	if n == 0 {
		return nil
	}
	cs, ctx, err := e.remoteSession()
	if err != nil {
		return err
	}
	if speed <= 0 {
		speed = 10
	}
	step := clampFlySpeed3D(speed) * float32(dt.Seconds()) / n
	if fast {
		step *= flyBoost3D
	}

	e.remote.mu.Lock()
	if e.remote.session != cs || !e.remote.freeCamEnabled || e.remote.freeCam.Mode != "3d" {
		e.remote.mu.Unlock()
		return errors.New("editor: 3D remote free camera is not active")
	}
	pos := gamemcp.Vec3{}
	if e.remote.freeCam.Position != nil {
		pos = *e.remote.freeCam.Position
	}
	var yaw, pitch, fov float32 = 0, 0, 60
	if e.remote.freeCam.Yaw != nil {
		yaw = *e.remote.freeCam.Yaw
	}
	if e.remote.freeCam.Pitch != nil {
		pitch = *e.remote.freeCam.Pitch
	}
	if e.remote.freeCam.FOV != nil && *e.remote.freeCam.FOV > 0 {
		fov = *e.remote.freeCam.FOV
	}
	sinY, cosY := math.Sincos(float64(yaw))
	sinP, cosP := math.Sincos(float64(pitch))
	fwdX, fwdY, fwdZ := -sinY*cosP, sinP, -cosY*cosP
	rightX, rightZ := cosY, -sinY

	pos.X += float32(rightX*float64(right*step) + fwdX*float64(forward*step))
	pos.Y += float32(float64(up*step) + fwdY*float64(forward*step))
	pos.Z += float32(rightZ*float64(right*step) + fwdZ*float64(forward*step))
	posCopy := pos
	e.remote.freeCam.Position = &posCopy
	e.remote.mu.Unlock()

	var res gamemcp.CameraOverrideResult
	if err := callRemoteToolJSON(ctx, cs, gamemcp.ToolCameraOverride, map[string]any{
		"enabled":  true,
		"position": pos,
		"yaw":      yaw,
		"pitch":    pitch,
		"fov":      fov,
	}, &res); err != nil {
		return err
	}
	e.remote.mu.Lock()
	if e.remote.session == cs && e.remote.freeCamEnabled {
		e.remote.freeCam = res
		e.remote.seq++
	}
	e.remote.mu.Unlock()
	e.postRemoteNotify()
	return nil
}

// drawRemotePickedOverlay highlights the selected live remote entity in the 2D viewport when its transform is known.
func (e *Editor) drawRemotePickedOverlay(d *core.Drawing) {
	if e == nil || d == nil || !e.RemoteConnected() {
		return
	}
	snap := e.remoteSnapshotShared()
	if snap == nil || snap.Inspected == nil {
		return
	}
	wx, wy, ok := remoteInspectedPosition2D(snap.Inspected)
	if !ok {
		return
	}
	cx, cy := e.WorldToCanvas(wx, wy)
	pal := e.Palette(nil)
	accent := pal.Accent.Fg
	const half float32 = 18
	const tick float32 = 6

	d.Save()
	d.SetStrokeColor(accent).SetLineWidth(2)
	d.StrokeRect(cx-half, cy-half, half*2, half*2)
	// Crosshair ticks at the entity's live origin.
	d.BeginPath().
		MoveTo(cx-tick, cy).LineTo(cx+tick, cy).
		MoveTo(cx, cy-tick).LineTo(cx, cy+tick).
		Stroke()

	label := snap.Inspected.Name
	if label == "" {
		label = snap.Inspected.Ref
	}
	if label != "" {
		pillW := float32(len(label))*7 + 14
		pillH := float32(20)
		px := cx - pillW/2
		py := cy - half - pillH - 6
		d.SetFillColor(pal.Accent.Fill).FillRect(px, py, pillW, pillH)
		d.SetStrokeColor(accent).SetLineWidth(1).StrokeRect(px, py, pillW, pillH)
		d.SetFillColor(accent).FillText(label, px+7, py+14, core.Font{Size: 11, Weight: 600})
	}
	d.Restore()
}

func remoteInspectedPosition2D(ins *gamemcp.EntityInspectResult) (float32, float32, bool) {
	if ins == nil || len(ins.Components) == 0 {
		return 0, 0, false
	}
	for _, key := range []string{"world_transform2d", "transform2d"} {
		raw, ok := ins.Components[key]
		if !ok || len(raw) == 0 {
			continue
		}
		var tr struct {
			X *float32 `json:"x"`
			Y *float32 `json:"y"`
		}
		if err := json.Unmarshal(raw, &tr); err == nil && tr.X != nil && tr.Y != nil {
			if isFiniteFloat32(*tr.X) && isFiniteFloat32(*tr.Y) {
				return *tr.X, *tr.Y, true
			}
		}
	}
	return 0, 0, false
}
