package gamewidget

import (
	"image"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	defaultSubViewportWidth         float32 = 240
	defaultSubViewportHeight        float32 = 240
	defaultSubViewportMaxRenderSize int     = 2048
	defaultSubViewportDistance      float32 = 3
	defaultSubViewportMinDistance   float32 = 0.5
	defaultSubViewportMaxDistance   float32 = 50
	defaultSubViewportMinPitch      float32 = -1.48 // ~ -84.8 deg
	defaultSubViewportMaxPitch      float32 = 1.48  // ~ +84.8 deg
	defaultSubViewportFOVY          float32 = 45 * math.Pi / 180
	defaultSubViewportNear          float32 = 0.1
	defaultSubViewportFar           float32 = 1000
	defaultSubViewportOrthoHeight   float32 = 20
	defaultSubViewportMinOrtho      float32 = 1
	defaultSubViewportMaxOrtho      float32 = 500
	defaultSubViewportDragSens      float32 = 0.01
	defaultSubViewportZoomSens      float32 = 0.1
	defaultSubViewportGamepadYaw    float32 = 0.25
	defaultSubViewportGamepadPitch  float32 = 0.18
	defaultSubViewportGamepadZoom   float32 = 0.15
)

// SubViewport3DMode selects whether a SubViewport3D renders through a hardware GPU host overlay
// or an offscreen software core.ImageSource.
type SubViewport3DMode uint8

const (
	// SubViewport3DAuto mounts a hardware gpu.View via SubViewport3DOverlay when available and
	// falls back to offscreen software rendering into core.ImageSource otherwise.
	SubViewport3DAuto SubViewport3DMode = iota
	// SubViewport3DGPU renders exclusively through a host SubViewport3DOverlay gpu.View.
	SubViewport3DGPU
	// SubViewport3DSoftware renders exclusively through SubViewport3DRenderer into a core.ImageSource.
	SubViewport3DSoftware
)

// String returns the canonical lowercase name of m ("auto", "gpu", or "software").
func (m SubViewport3DMode) String() string {
	switch m {
	case SubViewport3DGPU:
		return "gpu"
	case SubViewport3DSoftware:
		return "software"
	default:
		return "auto"
	}
}

// ParseSubViewport3DMode parses a screen-file renderMode name ("auto", "gpu", or "software").
func ParseSubViewport3DMode(s string) (SubViewport3DMode, bool) {
	switch s {
	case "", "auto":
		return SubViewport3DAuto, true
	case "gpu":
		return SubViewport3DGPU, true
	case "software":
		return SubViewport3DSoftware, true
	default:
		return SubViewport3DAuto, false
	}
}

// SubViewport3DUpdateMode controls how often a SubViewport3D re-renders its 3D scene.
type SubViewport3DUpdateMode uint8

const (
	// SubViewport3DUpdateOnDemand re-renders only when dirty (resize, DPR change, camera/orbit input,
	// renderer/scene change, or explicit Invalidate).
	SubViewport3DUpdateOnDemand SubViewport3DUpdateMode = iota
	// SubViewport3DUpdateAlways re-renders on every draw (or at SubViewport3D.RefreshRate Hz when > 0).
	SubViewport3DUpdateAlways
)

// String returns the canonical lowercase name of m ("on_demand" or "always").
func (m SubViewport3DUpdateMode) String() string {
	if m == SubViewport3DUpdateAlways {
		return "always"
	}
	return "on_demand"
}

// ParseSubViewport3DUpdateMode parses a screen-file updateMode name ("on_demand" or "always").
func ParseSubViewport3DUpdateMode(s string) (SubViewport3DUpdateMode, bool) {
	switch s {
	case "", "on_demand":
		return SubViewport3DUpdateOnDemand, true
	case "always":
		return SubViewport3DUpdateAlways, true
	default:
		return SubViewport3DUpdateOnDemand, false
	}
}

// SubViewport3DInteraction selects the built-in pointer and gamepad camera manipulation mode.
type SubViewport3DInteraction uint8

const (
	// SubViewport3DInteractionNone disables built-in pointer drag and gamepad orbit controls.
	SubViewport3DInteractionNone SubViewport3DInteraction = iota
	// SubViewport3DInteractionTurntable rotates yaw horizontally on pointer drag or gamepad left/right
	// and zooms on wheel or LB/RB while keeping pitch fixed.
	SubViewport3DInteractionTurntable
	// SubViewport3DInteractionOrbit rotates both yaw and clamped pitch on pointer drag or gamepad
	// directional input and zooms on wheel or LB/RB.
	SubViewport3DInteractionOrbit
)

// String returns the canonical lowercase name of m ("none", "turntable", or "orbit").
func (m SubViewport3DInteraction) String() string {
	switch m {
	case SubViewport3DInteractionTurntable:
		return "turntable"
	case SubViewport3DInteractionOrbit:
		return "orbit"
	default:
		return "none"
	}
}

// ParseSubViewport3DInteraction parses a screen-file interaction name ("none", "turntable", or "orbit").
func ParseSubViewport3DInteraction(s string) (SubViewport3DInteraction, bool) {
	switch s {
	case "", "none":
		return SubViewport3DInteractionNone, true
	case "turntable":
		return SubViewport3DInteractionTurntable, true
	case "orbit":
		return SubViewport3DInteractionOrbit, true
	default:
		return SubViewport3DInteractionNone, false
	}
}

// SubViewport3DCameraPreset selects how SubViewport3D builds its active camera when not caller-driven.
type SubViewport3DCameraPreset uint8

const (
	// SubViewport3DPresetCustom uses SubViewport3D.Camera when non-nil and Interaction is None,
	// otherwise derives a perspective camera from SubViewport3D.Orbit.
	SubViewport3DPresetCustom SubViewport3DCameraPreset = iota
	// SubViewport3DPresetTurntable derives a perspective turntable/orbit camera from SubViewport3D.Orbit.
	SubViewport3DPresetTurntable
	// SubViewport3DPresetMinimap derives an orthographic top-down camera looking along -Y onto Orbit.Target.
	SubViewport3DPresetMinimap
	// SubViewport3DPresetScene leaves SubViewport3DRenderConfig.Camera nil so the renderer draws from the scene's own camera (for scenemodel, SubViewport3DOptions.CameraID or the scene's active camera). Orbit, Camera, and Interaction do not move it.
	SubViewport3DPresetScene
)

// String returns the canonical lowercase name of p ("custom", "turntable", "minimap", or "scene").
func (p SubViewport3DCameraPreset) String() string {
	switch p {
	case SubViewport3DPresetTurntable:
		return "turntable"
	case SubViewport3DPresetMinimap:
		return "minimap"
	case SubViewport3DPresetScene:
		return "scene"
	default:
		return "custom"
	}
}

// ParseSubViewport3DCameraPreset parses a screen-file camera preset name ("custom", "turntable", "minimap", or "scene").
func ParseSubViewport3DCameraPreset(s string) (SubViewport3DCameraPreset, bool) {
	switch s {
	case "", "custom":
		return SubViewport3DPresetCustom, true
	case "turntable":
		return SubViewport3DPresetTurntable, true
	case "minimap":
		return SubViewport3DPresetMinimap, true
	case "scene":
		return SubViewport3DPresetScene, true
	default:
		return SubViewport3DPresetCustom, false
	}
}

// SubViewport3DRenderConfig carries per-frame render parameters from SubViewport3D to a renderer backend.
type SubViewport3DRenderConfig struct {
	// Width and Height are the physical render target dimensions in pixels (DPR-scaled, >= 1).
	Width, Height int
	// Camera is the resolved 3D camera with Projection.Aspect matched to the viewport, or nil under SubViewport3DPresetScene, where the renderer uses the scene's own camera.
	Camera *scene3d.Camera
	// TransparentBackground clears the frame to transparent black {0, 0, 0, 0} and suppresses sky rendering.
	TransparentBackground bool
	// ClearColor is used when TransparentBackground is false (zero lets the scene's sky or default clear apply).
	ClearColor core.Color
	// MSAA is the requested sample count (0 or 1 = single-sampled; 2 or 4 = MSAA). A GPU renderer draws into the swapchain, so it uses gpu.Device.SurfaceSampleCount instead.
	MSAA int
}

// SubViewport3DRenderer renders a 3D scene into a premultiplied RGBA image for SubViewport3D's
// offscreen/software path (such as scenemodel.NewSubViewport3DRenderer).
type SubViewport3DRenderer interface {
	RenderRGBA(cfg SubViewport3DRenderConfig) (*image.RGBA, error)
	Close()
}

// SubViewport3DGPURenderer optionally extends SubViewport3DRenderer with direct hardware gpu.View rendering
// driven by SubViewport3DOverlay. A renderer that implements both interfaces seamlessly switches between
// hardware GPU and software fallback under SubViewport3DAuto.
type SubViewport3DGPURenderer interface {
	RenderGPU(dev *gpu.Device, frame *gpu.Frame, cfg SubViewport3DRenderConfig) error
	CloseGPU()
}

// SubViewport3DSampleLimiter optionally caps the MSAA sample count negotiated for a SubViewport3D's
// software render target and hardware gpu.View swapchain (for example, returning 1 when a scene
// enables SSR, fog volumes, smoke domains, or depth of field that require single-sampled attachments).
type SubViewport3DSampleLimiter interface {
	ClampSampleCount(requested int) int
}

// SubViewport3DOrbit configures turntable, orbit, zoom, and orthographic top-down minimap camera parameters.
type SubViewport3DOrbit struct {
	// Target is the 3D world point the camera orbits around or looks down onto.
	Target math3d.Vec3
	// Yaw is the horizontal azimuth angle in radians around +Y.
	Yaw float32
	// Pitch is the elevation angle in radians above the XZ plane (positive looks down from above).
	Pitch float32
	// Distance is the camera distance from Target in perspective modes (or altitude above Target in minimap mode). Zero defaults to 3 (or 20 in minimap preset); UseMinimapPreset and a screen minimap camera without distance set it to max(20, OrthoHeight).
	Distance float32
	// MinDistance and MaxDistance clamp perspective Distance during zoom. Zero values use defaults (0.5 and 50).
	MinDistance float32
	MaxDistance float32
	// MinPitch and MaxPitch clamp elevation angle in radians during orbit. Zero values use defaults (~ -85..+85 deg).
	MinPitch float32
	MaxPitch float32
	// FOVY is the vertical field of view in radians for perspective modes. Zero defaults to 45 degrees.
	FOVY float32
	// Near and Far are the camera clip planes. Zero values use defaults (0.1 and 1000).
	Near float32
	Far  float32
	// OrthoHeight is the vertical world span for orthographic minimap cameras. Zero defaults to 20.
	OrthoHeight float32
	// MinOrthoHeight and MaxOrthoHeight clamp orthographic zoom. Zero values use defaults (1 and 500).
	MinOrthoHeight float32
	MaxOrthoHeight float32
	// DragSensitivity is radians rotated per virtual point of pointer drag. Zero defaults to 0.01.
	DragSensitivity float32
	// ZoomSensitivity is the fractional zoom factor per wheel unit. Zero defaults to 0.1.
	ZoomSensitivity float32
	// GamepadYawStep is radians rotated per NavLeft/NavRight press. Zero defaults to 0.25.
	GamepadYawStep float32
	// GamepadPitchStep is radians tilted per NavUp/NavDown press in Orbit mode. Zero defaults to 0.18.
	GamepadPitchStep float32
	// GamepadZoomStep is the fractional zoom step per NavPrevTab/NavNextTab or key zoom press. Zero defaults to 0.15.
	GamepadZoomStep float32
	// AutoRotateSpeed rotates Yaw continuously in radians per second during Update(dt) while not dragged.
	AutoRotateSpeed float32
}

// DefaultSubViewport3DOrbit returns a SubViewport3DOrbit initialized with sensible inspection defaults.
func DefaultSubViewport3DOrbit() SubViewport3DOrbit {
	return SubViewport3DOrbit{
		Distance:         defaultSubViewportDistance,
		MinDistance:      defaultSubViewportMinDistance,
		MaxDistance:      defaultSubViewportMaxDistance,
		MinPitch:         defaultSubViewportMinPitch,
		MaxPitch:         defaultSubViewportMaxPitch,
		FOVY:             defaultSubViewportFOVY,
		Near:             defaultSubViewportNear,
		Far:              defaultSubViewportFar,
		OrthoHeight:      defaultSubViewportOrthoHeight,
		MinOrthoHeight:   defaultSubViewportMinOrtho,
		MaxOrthoHeight:   defaultSubViewportMaxOrtho,
		DragSensitivity:  defaultSubViewportDragSens,
		ZoomSensitivity:  defaultSubViewportZoomSens,
		GamepadYawStep:   defaultSubViewportGamepadYaw,
		GamepadPitchStep: defaultSubViewportGamepadPitch,
		GamepadZoomStep:  defaultSubViewportGamepadZoom,
	}
}

func (o SubViewport3DOrbit) distanceBounds() (minD, maxD float32) {
	minD = o.MinDistance
	if !isPositiveFinite32(minD) {
		minD = defaultSubViewportMinDistance
	}
	maxD = o.MaxDistance
	if !isPositiveFinite32(maxD) {
		maxD = defaultSubViewportMaxDistance
	}
	if maxD < minD {
		maxD = minD
	}
	return minD, maxD
}

func (o SubViewport3DOrbit) orthoBounds() (minH, maxH float32) {
	minH = o.MinOrthoHeight
	if !isPositiveFinite32(minH) {
		minH = defaultSubViewportMinOrtho
	}
	maxH = o.MaxOrthoHeight
	if !isPositiveFinite32(maxH) {
		maxH = defaultSubViewportMaxOrtho
	}
	if maxH < minH {
		maxH = minH
	}
	return minH, maxH
}

func (o SubViewport3DOrbit) pitchBounds() (minP, maxP float32) {
	minP, maxP = o.MinPitch, o.MaxPitch
	if !isFinite32(minP) || !isFinite32(maxP) || (minP == 0 && maxP == 0) {
		return defaultSubViewportMinPitch, defaultSubViewportMaxPitch
	}
	if minP > maxP {
		minP, maxP = maxP, minP
	}
	minP = clampf(minP, -defaultSubViewportMaxPitch, defaultSubViewportMaxPitch)
	maxP = clampf(maxP, -defaultSubViewportMaxPitch, defaultSubViewportMaxPitch)
	if minP > maxP {
		minP, maxP = maxP, minP
	}
	return minP, maxP
}

func (o SubViewport3DOrbit) effectiveDistance(minimap bool) float32 {
	d := o.Distance
	if !isPositiveFinite32(d) {
		if minimap {
			return defaultSubViewportOrthoHeight
		}
		d = defaultSubViewportDistance
	}
	if minimap {
		return d
	}
	minD, maxD := o.distanceBounds()
	return clampf(d, minD, maxD)
}

func (o SubViewport3DOrbit) effectiveOrthoHeight() float32 {
	h := o.OrthoHeight
	if !isPositiveFinite32(h) {
		h = defaultSubViewportOrthoHeight
	}
	minH, maxH := o.orthoBounds()
	return clampf(h, minH, maxH)
}

func (o SubViewport3DOrbit) effectiveNearFar() (near, far float32) {
	near = o.Near
	if !isPositiveFinite32(near) {
		near = defaultSubViewportNear
	}
	far = o.Far
	if !isPositiveFinite32(far) || far <= near {
		far = max(defaultSubViewportFar, near+1000)
	}
	return near, far
}

func sanitizeVec3(v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: finiteOrZero(v.X),
		Y: finiteOrZero(v.Y),
		Z: finiteOrZero(v.Z),
	}
}

// NewMinimapCamera builds a top-down orthographic scene3d.Camera positioned height units above target
// looking straight down -Y with -Z (north) pointing up on screen. Non-finite or non-positive inputs fall back
// to safe positive defaults.
func NewMinimapCamera(target math3d.Vec3, height, orthoHeight, aspect float32) *scene3d.Camera {
	target = sanitizeVec3(target)
	if !isPositiveFinite32(height) {
		height = defaultSubViewportOrthoHeight
	}
	if !isPositiveFinite32(orthoHeight) {
		orthoHeight = defaultSubViewportOrthoHeight
	}
	if !isPositiveFinite32(aspect) {
		aspect = 1
	}
	near := defaultSubViewportNear
	far := max(defaultSubViewportFar, height*2+100)
	pos := math3d.Vec3{X: target.X, Y: target.Y + height, Z: target.Z}
	cam := scene3d.NewOrthographicCamera(pos, orthoHeight, aspect, near, far)
	cam.LookAt(target, math3d.Vec3{X: 0, Y: 0, Z: -1})
	return cam
}

// EffectiveCamera builds a scene3d.Camera for preset and aspect ratio (width/height), sanitizing all non-finite
// or degenerate parameters so the resulting camera always has a valid view and projection matrix.
func (o SubViewport3DOrbit) EffectiveCamera(preset SubViewport3DCameraPreset, aspect float32) *scene3d.Camera {
	if !isPositiveFinite32(aspect) {
		aspect = 1
	}
	target := sanitizeVec3(o.Target)
	yaw := finiteOrZero(o.Yaw)
	near, far := o.effectiveNearFar()

	if preset == SubViewport3DPresetMinimap {
		altitude := o.effectiveDistance(true)
		orthoH := o.effectiveOrthoHeight()
		if far <= altitude+near {
			far = altitude*2 + 100
		}
		pos := math3d.Vec3{X: target.X, Y: target.Y + altitude, Z: target.Z}
		sinY, cosY := math.Sincos(float64(yaw))
		// Rotate north (-Z) around +Y so heading-up minimaps never hit gimbal singularity.
		up := math3d.Vec3{X: float32(-sinY), Y: 0, Z: float32(-cosY)}
		cam := scene3d.NewOrthographicCamera(pos, orthoH, aspect, near, far)
		cam.LookAt(target, up)
		return cam
	}

	minP, maxP := o.pitchBounds()
	pitch := clampf(finiteOrZero(o.Pitch), minP, maxP)
	dist := o.effectiveDistance(false)
	fovY := o.FOVY
	if !isPositiveFinite32(fovY) || fovY >= math.Pi {
		fovY = defaultSubViewportFOVY
	}
	sinY, cosY := math.Sincos(float64(yaw))
	sinP, cosP := math.Sincos(float64(pitch))
	eye := math3d.Vec3{
		X: target.X + float32(dist*float32(cosP*sinY)),
		Y: target.Y + float32(dist*float32(sinP)),
		Z: target.Z + float32(dist*float32(cosP*cosY)),
	}
	cam := scene3d.NewPerspectiveCamera(eye, fovY, aspect, near, far)
	cam.LookAt(target, math3d.Vec3{X: 0, Y: 1, Z: 0})
	return cam
}

// OrbitBy increments Yaw by dYaw and, when allowPitch is true, increments Pitch by dPitch clamped to [MinPitch, MaxPitch].
// Returns true if the camera orientation changed.
func (o *SubViewport3DOrbit) OrbitBy(dYaw, dPitch float32, allowPitch bool) bool {
	if o == nil {
		return false
	}
	changed := false
	if isFinite32(dYaw) && dYaw != 0 {
		o.Yaw = finiteOrZero(o.Yaw) + dYaw
		changed = true
	}
	if allowPitch && isFinite32(dPitch) && dPitch != 0 {
		minP, maxP := o.pitchBounds()
		prev := clampf(finiteOrZero(o.Pitch), minP, maxP)
		next := clampf(prev+dPitch, minP, maxP)
		if next != prev || o.Pitch != next {
			o.Pitch = next
			changed = true
		}
	}
	return changed
}

// ZoomBy scales Distance (or OrthoHeight when ortho is true) by exp(-delta) clamped to configured min/max bounds.
// Positive delta zooms in (smaller distance / ortho height); negative delta zooms out.
// Returns true if the zoom value changed.
func (o *SubViewport3DOrbit) ZoomBy(delta float32, ortho bool) bool {
	if o == nil || !isFinite32(delta) || delta == 0 {
		return false
	}
	factor := float32(math.Exp(float64(-clampf(delta, -4, 4))))
	if ortho {
		cur := o.effectiveOrthoHeight()
		minH, maxH := o.orthoBounds()
		next := clampf(cur*factor, minH, maxH)
		if next != cur || o.OrthoHeight != next {
			o.OrthoHeight = next
			return true
		}
		return false
	}
	cur := o.effectiveDistance(false)
	minD, maxD := o.distanceBounds()
	next := clampf(cur*factor, minD, maxD)
	if next != cur || o.Distance != next {
		o.Distance = next
		return true
	}
	return false
}

// SyncFromCamera initializes Target, Yaw, Pitch, Distance, FOVY, OrthoHeight, Near, and Far from cam.
func (o *SubViewport3DOrbit) SyncFromCamera(cam *scene3d.Camera, target math3d.Vec3) {
	if o == nil || cam == nil {
		return
	}
	target = sanitizeVec3(target)
	o.Target = target
	offset := math3d.Vec3{
		X: finiteOrZero(cam.Pos.X) - target.X,
		Y: finiteOrZero(cam.Pos.Y) - target.Y,
		Z: finiteOrZero(cam.Pos.Z) - target.Z,
	}
	dist := float32(math.Sqrt(float64(float32(offset.X*offset.X) + float32(offset.Y*offset.Y) + float32(offset.Z*offset.Z))))
	if dist > 1e-5 {
		o.Distance = dist
		horiz := math.Hypot(float64(offset.X), float64(offset.Z))
		o.Yaw = float32(math.Atan2(float64(offset.X), float64(offset.Z)))
		minP, maxP := o.pitchBounds()
		o.Pitch = clampf(float32(math.Atan2(float64(offset.Y), horiz)), minP, maxP)
	}
	if isPositiveFinite32(cam.Projection.FOVY) {
		o.FOVY = cam.Projection.FOVY
	}
	if isPositiveFinite32(cam.Projection.OrthoHeight) {
		o.OrthoHeight = cam.Projection.OrthoHeight
	}
	if isPositiveFinite32(cam.Projection.Near) {
		o.Near = cam.Projection.Near
	}
	if isPositiveFinite32(cam.Projection.Far) {
		o.Far = cam.Projection.Far
	}
}

// SubViewport3D embeds a bounded live 3D viewport inside gameui layouts, participating in normal
// layout, focus, clipping, and Transform.
//
// Behind one widget API it supports two rendering modes:
//   - Hardware GPU mode (SubViewport3DGPU or SubViewport3DAuto with Root.SubViewport3DOverlay):
//     syncs a bounded gpu.View aligned to the widget's Viewport-mapped window bounds, suspending
//     automatically when Hidden, clipped away, or zero-sized.
//   - Offscreen / Software fallback (SubViewport3DSoftware or SubViewport3DAuto without GPU):
//     renders via Renderer (such as scenemodel.NewSubViewport3DRenderer) into a cached core.ImageSource
//     with TransparentBackground alpha compositing, MSAA, DPR-aware resizing, and on-demand or fixed
//     refresh rate updates.
//
// Set Interaction to SubViewport3DInteractionTurntable or SubViewport3DInteractionOrbit for pointer
// drag, wheel zoom, and gamepad orbit controls that consume handled events without leaking to outer
// widgets. Use UseMinimapPreset (or Preset: SubViewport3DPresetMinimap) for orthographic top-down 3D minimaps.
type SubViewport3D struct {
	// Scene optionally references the live scene3d.Scene shown by this viewport.
	Scene *scene3d.Scene
	// Renderer produces 3D frames for this viewport (software SubViewport3DRenderer and optionally
	// hardware SubViewport3DGPURenderer, such as scenemodel.NewSubViewport3DRenderer).
	Renderer SubViewport3DRenderer
	// Camera optionally overrides the camera when Preset is SubViewport3DPresetCustom and Interaction is None.
	// Its Projection.Aspect is automatically updated on a copy to match the laid-out viewport dimensions.
	Camera *scene3d.Camera
	// Preset selects custom, perspective turntable/orbit, orthographic top-down minimap, or the scene's own camera.
	Preset SubViewport3DCameraPreset
	// Orbit configures turntable/orbit/zoom and minimap camera parameters.
	Orbit SubViewport3DOrbit
	// Mode selects SubViewport3DAuto (default), SubViewport3DGPU, or SubViewport3DSoftware.
	Mode SubViewport3DMode
	// UpdateMode selects SubViewport3DUpdateOnDemand (default) or SubViewport3DUpdateAlways.
	UpdateMode SubViewport3DUpdateMode
	// RefreshRate limits software re-renders to at most RefreshRate Hz when > 0 (0 renders immediately when dirty).
	// Call Root.Update(dt), Layers.Update(dt), or SubViewport3D.Update(dt) each frame to advance the refresh timer.
	RefreshRate float32
	// Interaction enables pointer drag, wheel zoom, and gamepad orbit controls when set to Turntable or Orbit.
	Interaction SubViewport3DInteraction
	// DisableZoom turns off wheel and gamepad/keyboard zoom while keeping turntable/orbit rotation active.
	DisableZoom bool
	// TransparentBackground clears the 3D render target to transparent black {0, 0, 0, 0} and suppresses sky
	// drawing so 3D geometry composites with alpha over UI panels and frames.
	TransparentBackground bool
	// MSAA requests multi-sample antialiasing (0 or 1 = single-sampled; 2 or 4 normalizes to 4x MSAA,
	// falling back to 1 when the renderer or device requires single-sampled attachments).
	MSAA int
	// DevicePixelRatio overrides the pixel density multiplier for DPR-aware render target sizing.
	// Zero inherits Root.DevicePixelRatio (or SubViewport3DOverlay.DevicePixelRatio, defaulting to 1).
	DevicePixelRatio float32
	// MaxRenderSize caps the physical pixel width and height of the offscreen software target (0 defaults to 2048).
	MaxRenderSize int
	// Background optionally draws a background fill behind the 3D surface inside the widget's bounds.
	Background core.Color
	// BorderColor and BorderWidth optionally stroke a frame border around the widget's bounds.
	BorderColor core.Color
	BorderWidth float32
	// CornerRadius clips the 3D viewport and rounds its background, border, and focus ring.
	CornerRadius float32
	// ScenePath records the project-relative *.scene.yaml path when built from a *.screen.yaml viewport3d node.
	ScenePath string

	Width, Height       float32
	MinWidth, MinHeight float32
	Flex                float32
	Align               Align
	Hidden              bool
	Disabled            bool
	// Focusable forces the widget to participate in focus traversal even when Interaction is None.
	Focusable     bool
	FocusOrder    int
	Nav           NavOverrides
	Transform     Transform
	OnContextMenu func(core.Point)
	// OnCameraChange is invoked whenever pointer drag, wheel zoom, gamepad nav, or auto-rotation updates the camera.
	OnCameraChange func(*scene3d.Camera)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds core.Bounds

	mu                sync.Mutex
	revision          uint64
	dirty             bool
	refreshAccum      time.Duration
	refreshDue        bool
	cachedImg         *image.RGBA
	cachedSrc         core.ImageSource
	imgVer            uint64
	cachedW           int
	cachedH           int
	cachedMSAA        int
	cachedTransparent bool
	cachedClear       core.Color
	cachedRev         uint64
	pixelW            int
	pixelH            int
	renderCount       uint64
	lastErr           error
	suspended         bool
	clippedOut        bool
	gpuActive         bool
	gpuUnsupported    bool
	gpuSuspended      bool
	lastRoot          *Root
	lastDrawFrame     uint64

	dragging        bool
	lastPointer     core.Point
	initialOrbit    SubViewport3DOrbit
	hasInitialOrbit bool
}

// NewSubViewport3D returns a SubViewport3D configured with renderer and default orbit parameters.
func NewSubViewport3D(renderer SubViewport3DRenderer) *SubViewport3D {
	return &SubViewport3D{
		Renderer: renderer,
		Orbit:    DefaultSubViewport3DOrbit(),
		dirty:    true,
		revision: 1,
	}
}

// Bounds returns the viewport's laid-out rectangle from the last layout pass.
func (v *SubViewport3D) Bounds() core.Bounds { return v.bounds }
func (v *SubViewport3D) spec() layoutSpec {
	return layoutSpec{
		Width:     v.Width,
		Height:    v.Height,
		MinWidth:  v.MinWidth,
		MinHeight: v.MinHeight,
		Flex:      v.Flex,
		Align:     v.Align,
		Hidden:    v.Hidden,
	}
}

func (v *SubViewport3D) measure(_ *Theme) core.Size {
	prefW := defaultSubViewportWidth
	prefH := defaultSubViewportHeight
	if isPositiveFinite32(v.Width) {
		prefW = v.Width
	}
	if isPositiveFinite32(v.Height) {
		prefH = v.Height
	}
	return applySizeConstraints(prefW, prefH, v.spec())
}

func (v *SubViewport3D) layout(bounds core.Bounds, _ *Theme) {
	v.bounds = bounds
	if bounds.Size.Width <= 0 || bounds.Size.Height <= 0 {
		v.mu.Lock()
		v.suspended = true
		v.mu.Unlock()
	}
}

func (v *SubViewport3D) focusable() bool {
	if v == nil || v.Hidden || v.Disabled {
		return false
	}
	return v.Focusable || v.Interaction != SubViewport3DInteractionNone
}

func (v *SubViewport3D) childWidgets() []Widget            { return nil }
func (v *SubViewport3D) setBounds(b core.Bounds)           { v.bounds = b }
func (v *SubViewport3D) focusOrder() int                   { return v.FocusOrder }
func (v *SubViewport3D) widgetTransform() *Transform       { return &v.Transform }
func (v *SubViewport3D) contextMenuFunc() func(core.Point) { return v.OnContextMenu }

// SetRenderer replaces the widget's 3D renderer backend and marks the viewport dirty.
func (v *SubViewport3D) SetRenderer(r SubViewport3DRenderer) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.Renderer = r
	v.cachedImg = nil
	v.cachedSrc = core.ImageSource{}
	v.lastErr = nil
	v.gpuUnsupported = false
	v.dirty = true
	v.revision++
	v.mu.Unlock()
}

// Close releases the attached Renderer's software and GPU resources and clears cached frame state.
func (v *SubViewport3D) Close() {
	if v == nil {
		return
	}
	v.mu.Lock()
	r := v.Renderer
	v.cachedImg = nil
	v.cachedSrc = core.ImageSource{}
	v.gpuActive = false
	v.suspended = true
	v.mu.Unlock()
	if gr, ok := r.(SubViewport3DGPURenderer); ok && gr != nil {
		gr.CloseGPU()
	}
	if r != nil {
		r.Close()
	}
}

// Invalidate marks the viewport dirty so its next draw or GPU frame re-renders the 3D scene.
func (v *SubViewport3D) Invalidate() {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.dirty = true
	v.revision++
	v.mu.Unlock()
}

// Revision returns a monotonically increasing version bumped on Invalidate, camera changes, and renderer swaps.
func (v *SubViewport3D) Revision() uint64 {
	if v == nil {
		return 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.revision
}

// RenderCount returns the number of 3D frames rendered so far (software or GPU).
func (v *SubViewport3D) RenderCount() uint64 {
	if v == nil {
		return 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.renderCount
}

// LastError returns the error from the most recent render attempt, or nil.
func (v *SubViewport3D) LastError() error {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lastErr
}

// Suspended reports whether rendering is currently suspended because the viewport is hidden,
// clipped away, zero-sized, or not drawn during the latest frame.
func (v *SubViewport3D) Suspended() bool {
	if v == nil || v.Hidden {
		return true
	}
	w, h := float32(v.bounds.Size.Width), float32(v.bounds.Size.Height)
	if !isPositiveFinite32(w) || !isPositiveFinite32(h) {
		return true
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.suspended || v.clippedOut {
		return true
	}
	if v.lastRoot != nil && v.lastRoot.drawFrame > 0 && v.lastDrawFrame != v.lastRoot.drawFrame {
		return true
	}
	if v.Mode == SubViewport3DGPU && v.gpuSuspended {
		return true
	}
	return false
}

// GPUActive reports whether a host SubViewport3DOverlay gpu.View is currently active for this widget.
func (v *SubViewport3D) GPUActive() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.gpuActive && !v.gpuSuspended
}

// CachedImage returns the latest software-rendered RGBA image, or nil before the first software frame.
func (v *SubViewport3D) CachedImage() *image.RGBA {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cachedImg
}

// PixelSize returns the most recently computed DPR-scaled physical pixel dimensions.
func (v *SubViewport3D) PixelSize() (width, height int) {
	if v == nil {
		return 0, 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pixelW, v.pixelH
}

// UseMinimapPreset configures the viewport as an orthographic top-down 3D minimap centered on target with vertical world extent orthoHeight. When Orbit.Distance is unset or still the perspective default, the camera altitude becomes max(20, orthoHeight); set Orbit.Distance afterwards to choose another altitude.
func (v *SubViewport3D) UseMinimapPreset(target math3d.Vec3, orthoHeight float32) {
	if v == nil {
		return
	}
	v.Preset = SubViewport3DPresetMinimap
	v.Orbit.Target = sanitizeVec3(target)
	if isPositiveFinite32(orthoHeight) {
		v.Orbit.OrthoHeight = orthoHeight
	} else {
		v.Orbit.OrthoHeight = defaultSubViewportOrthoHeight
	}
	// The perspective default distance (set by NewSubViewport3D) is far too low for a top-down altitude: anything taller would sit behind the camera and be clipped.
	if !isPositiveFinite32(v.Orbit.Distance) || v.Orbit.Distance == defaultSubViewportDistance {
		v.Orbit.Distance = minimapAltitude(v.Orbit.OrthoHeight)
	}
	v.Invalidate()
}

// minimapAltitude is the default camera height above Orbit.Target for a minimap whose vertical world span is orthoHeight.
func minimapAltitude(orthoHeight float32) float32 {
	if !isPositiveFinite32(orthoHeight) {
		return defaultSubViewportOrthoHeight
	}
	return max(defaultSubViewportOrthoHeight, orthoHeight)
}

// ResetOrbit restores Orbit to its initial pose captured before the first interactive drag/zoom
// (or DefaultSubViewport3DOrbit when none was captured).
func (v *SubViewport3D) ResetOrbit() {
	if v == nil {
		return
	}
	if v.hasInitialOrbit {
		v.Orbit = v.initialOrbit
	} else {
		v.Orbit = DefaultSubViewport3DOrbit()
	}
	v.Invalidate()
	v.notifyCameraChanged()
}

// movesCamera reports whether built-in pointer, wheel, and gamepad controls drive v's camera: Interaction is set and the renderer is not drawing from the scene's own camera.
func (v *SubViewport3D) movesCamera() bool {
	return v.Interaction != SubViewport3DInteractionNone && v.Preset != SubViewport3DPresetScene
}

// EffectiveCamera returns the active scene3d.Camera with its aspect ratio adjusted to aspect (width/height). Under SubViewport3DPresetScene the renderer draws from the scene's camera instead and EffectiveCamera returns the Orbit-derived perspective camera.
func (v *SubViewport3D) EffectiveCamera(aspect float32) *scene3d.Camera {
	if !isPositiveFinite32(aspect) {
		aspect = 1
	}
	if v == nil {
		return DefaultSubViewport3DOrbit().EffectiveCamera(SubViewport3DPresetTurntable, aspect)
	}
	if v.Camera != nil && v.Preset == SubViewport3DPresetCustom && v.Interaction == SubViewport3DInteractionNone {
		cam := *v.Camera
		cam.Projection.Aspect = aspect
		return &cam
	}
	return v.Orbit.EffectiveCamera(v.Preset, aspect)
}

func (v *SubViewport3D) effectiveAspect() float32 {
	w, h := float32(v.bounds.Size.Width), float32(v.bounds.Size.Height)
	if isPositiveFinite32(w) && isPositiveFinite32(h) {
		return w / h
	}
	return 1
}

func (v *SubViewport3D) notifyCameraChanged() {
	if v != nil && v.OnCameraChange != nil {
		v.OnCameraChange(v.EffectiveCamera(v.effectiveAspect()))
	}
}

func (v *SubViewport3D) captureInitialOrbit() {
	if !v.hasInitialOrbit {
		v.initialOrbit = v.Orbit
		v.hasInitialOrbit = true
	}
}

func (v *SubViewport3D) renderer() SubViewport3DRenderer {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.Renderer
}

func (v *SubViewport3D) effectiveMSAA() int {
	samples := 1
	if v != nil && v.MSAA >= 2 {
		samples = 4
	}
	if lim, ok := v.renderer().(SubViewport3DSampleLimiter); ok && lim != nil {
		clamped := lim.ClampSampleCount(samples)
		if clamped >= 2 {
			return 4
		}
		return 1
	}
	return samples
}

func (v *SubViewport3D) effectiveMaxRenderSize() int {
	if v != nil && v.MaxRenderSize > 0 {
		return v.MaxRenderSize
	}
	return defaultSubViewportMaxRenderSize
}

func (v *SubViewport3D) effectiveDPR(rootDPR float32) float32 {
	if v != nil && isPositiveFinite32(v.DevicePixelRatio) {
		return clampf(v.DevicePixelRatio, 0.25, 8)
	}
	if isPositiveFinite32(rootDPR) {
		return clampf(rootDPR, 0.25, 8)
	}
	return 1
}

func (v *SubViewport3D) computePixelSize(bounds core.Bounds, scaleX, scaleY, dpr float32) (int, int, float32) {
	bw, bh := float32(bounds.Size.Width), float32(bounds.Size.Height)
	if !isPositiveFinite32(bw) || !isPositiveFinite32(bh) {
		return 0, 0, 1
	}
	if !isPositiveFinite32(scaleX) {
		scaleX = 1
	}
	if !isPositiveFinite32(scaleY) {
		scaleY = 1
	}
	dpr = v.effectiveDPR(dpr)
	winW := float64(bw) * float64(scaleX)
	winH := float64(bh) * float64(scaleY)
	if winW <= 0 || winH <= 0 || math.IsNaN(winW) || math.IsInf(winW, 0) || math.IsNaN(winH) || math.IsInf(winH, 0) {
		return 0, 0, 1
	}
	aspect := float32(winW / winH)
	if !isPositiveFinite32(aspect) {
		aspect = 1
	}
	rawW := math.Round(winW * float64(dpr))
	rawH := math.Round(winH * float64(dpr))
	maxDim := float64(v.effectiveMaxRenderSize())
	// Preserve aspect ratio when clamping oversized render targets.
	if rawW > maxDim || rawH > maxDim {
		ratio := maxDim / max(rawW, rawH)
		rawW = math.Round(rawW * ratio)
		rawH = math.Round(rawH * ratio)
	}
	pw := max(1, int(rawW))
	ph := max(1, int(rawH))
	return pw, ph, aspect
}

func (v *SubViewport3D) renderConfig(pw, ph int, aspect float32) SubViewport3DRenderConfig {
	if pw <= 0 {
		pw = 1
	}
	if ph <= 0 {
		ph = 1
	}
	if !isPositiveFinite32(aspect) {
		aspect = float32(pw) / float32(ph)
	}
	var clearCol core.Color
	if !v.TransparentBackground && visibleColor(v.Background) {
		clearCol = v.Background
	}
	var cam *scene3d.Camera
	if v.Preset != SubViewport3DPresetScene {
		cam = v.EffectiveCamera(aspect)
	}
	return SubViewport3DRenderConfig{
		Width:                 pw,
		Height:                ph,
		Camera:                cam,
		TransparentBackground: v.TransparentBackground,
		ClearColor:            clearCol,
		MSAA:                  v.effectiveMSAA(),
	}
}

func (v *SubViewport3D) supportsGPU() bool {
	if v == nil {
		return false
	}
	r := v.renderer()
	if r == nil {
		return false
	}
	_, ok := r.(SubViewport3DGPURenderer)
	return ok
}

func (v *SubViewport3D) isGPUUnsupported() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.gpuUnsupported
}

func (v *SubViewport3D) setGPUActive(active bool, err error) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.gpuActive = active
	if err != nil {
		v.lastErr = err
	}
	v.mu.Unlock()
}

func (v *SubViewport3D) setGPUUnsupported(unsupported bool) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.gpuUnsupported = unsupported
	if unsupported {
		v.gpuActive = false
	}
	v.mu.Unlock()
}

func (v *SubViewport3D) setGPUSuspended(suspended bool) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.gpuSuspended = suspended
	if suspended {
		v.gpuActive = false
	}
	v.mu.Unlock()
}

func (v *SubViewport3D) usesNativeGPU(theme *Theme) bool {
	switch v.Mode {
	case SubViewport3DSoftware:
		return false
	case SubViewport3DGPU:
		return true
	default: // SubViewport3DAuto
		return theme != nil && theme.nativeSubViewport3D && v.supportsGPU() && !v.isGPUUnsupported()
	}
}

func (v *SubViewport3D) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := v.bounds
	x, y := float32(b.Origin.X), float32(b.Origin.Y)
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if !isPositiveFinite32(w) || !isPositiveFinite32(h) {
		v.mu.Lock()
		v.suspended = true
		v.mu.Unlock()
		return
	}
	if theme != nil && theme.hasActiveClip {
		mapped := b
		if theme.hasBackdropMat {
			mapped = theme.backdropMat.mapAABB(b)
		}
		if _, ok := intersectBounds(mapped, theme.activeClip); !ok {
			v.mu.Lock()
			v.clippedOut = true
			v.suspended = true
			v.mu.Unlock()
			return
		}
	}

	v.mu.Lock()
	v.clippedOut = false
	v.suspended = false
	if theme != nil && theme.backdropRoot != nil {
		v.lastRoot = theme.backdropRoot
		v.lastDrawFrame = theme.backdropRoot.drawFrame
	}
	v.mu.Unlock()

	r := max(0, finiteOrZero(v.CornerRadius))
	if visibleColor(v.Background) {
		d.SetFillColor(v.Background).FillPath(rectPath(x, y, w, h, r), core.NonZero)
	}

	if !v.usesNativeGPU(theme) && v.renderer() != nil {
		scaleX, scaleY := float32(1), float32(1)
		if theme != nil && theme.hasBackdropMat {
			_, _, sx, sy := theme.backdropMat.mapRect(b)
			if isPositiveFinite32(sx) {
				scaleX = sx
			}
			if isPositiveFinite32(sy) {
				scaleY = sy
			}
		}
		rootDPR := float32(0)
		if theme != nil && theme.backdropRoot != nil {
			rootDPR = theme.backdropRoot.effectiveDPR()
		}
		pw, ph, aspect := v.computePixelSize(b, scaleX, scaleY, rootDPR)
		if pw > 0 && ph > 0 {
			effMSAA := v.effectiveMSAA()
			var clearCol core.Color
			if !v.TransparentBackground && visibleColor(v.Background) {
				clearCol = v.Background
			}
			v.mu.Lock()
			v.pixelW, v.pixelH = pw, ph
			sizeChanged := v.cachedImg == nil || v.cachedW != pw || v.cachedH != ph ||
				v.cachedMSAA != effMSAA || v.cachedTransparent != v.TransparentBackground || v.cachedClear != clearCol
			revChanged := v.dirty || v.cachedRev != v.revision
			var needRender bool
			if sizeChanged {
				needRender = true
			} else if isPositiveFinite32(v.RefreshRate) {
				needRender = v.refreshDue && (revChanged || v.UpdateMode == SubViewport3DUpdateAlways)
			} else {
				needRender = revChanged || v.UpdateMode == SubViewport3DUpdateAlways
			}
			curRev := v.revision
			renderer := v.Renderer
			v.mu.Unlock()

			if needRender && renderer != nil {
				cfg := v.renderConfig(pw, ph, aspect)
				img, err := renderer.RenderRGBA(cfg)
				v.mu.Lock()
				v.lastErr = err
				if err == nil && img != nil && !img.Bounds().Empty() {
					v.cachedImg = img
					v.imgVer++
					ib := img.Bounds()
					v.cachedSrc = core.ImageSource{
						Pixels:  img,
						Version: v.imgVer,
						Size:    core.Size{Width: core.Points(ib.Dx()), Height: core.Points(ib.Dy())},
					}
					v.cachedW = pw
					v.cachedH = ph
					v.cachedMSAA = effMSAA
					v.cachedTransparent = v.TransparentBackground
					v.cachedClear = clearCol
					v.cachedRev = curRev
					v.dirty = false
					v.refreshDue = false
					v.renderCount++
				}
				v.mu.Unlock()
			}

			v.mu.Lock()
			src := v.cachedSrc
			hasImg := v.cachedImg != nil
			v.mu.Unlock()

			if hasImg {
				if r > 0 {
					d.Save()
					d.ClipPath(rectPath(x, y, w, h, r), core.NonZero)
					d.DrawImageIn(src, x, y, w, h)
					d.Restore()
				} else {
					d.DrawImageIn(src, x, y, w, h)
				}
			}
		}
	}

	if visibleColor(v.BorderColor) {
		bw := v.BorderWidth
		if !isPositiveFinite32(bw) && theme != nil {
			bw = theme.BorderWidth
		}
		if isPositiveFinite32(bw) {
			d.SetStrokeColor(v.BorderColor).SetLineWidth(bw).StrokePath(rectPath(x, y, w, h, r))
		}
	}
	if state.Focused && theme != nil {
		DrawFocusRing(d, b, r, theme.FocusRing, theme)
	}
}

// OnPointer handles turntable or orbit pointer drag in local widget coordinates (relative to Bounds().Origin).
// Returns true when the event is consumed so it does not leak to outer widgets or scroll containers.
func (v *SubViewport3D) OnPointer(ev PointerEvent) bool {
	if v == nil {
		return false
	}
	if ev.Kind == PointerCancel {
		if !v.dragging {
			return false
		}
		v.dragging = false
		return true
	}
	if ev.Kind == PointerUp {
		if !v.dragging {
			return false
		}
		v.dragging = false
		return true
	}
	if v.Hidden || v.Disabled || !v.movesCamera() {
		v.dragging = false
		return false
	}
	if !isFinitePoint(ev.Position) {
		return false
	}
	switch ev.Kind {
	case PointerDown:
		v.captureInitialOrbit()
		v.dragging = true
		v.lastPointer = ev.Position
		return true
	case PointerMove:
		if !v.dragging {
			return false
		}
		dx := float32(ev.Position.X - v.lastPointer.X)
		dy := float32(ev.Position.Y - v.lastPointer.Y)
		v.lastPointer = ev.Position
		sens := v.Orbit.DragSensitivity
		if !isPositiveFinite32(sens) {
			sens = defaultSubViewportDragSens
		}
		allowPitch := v.Interaction == SubViewport3DInteractionOrbit && v.Preset != SubViewport3DPresetMinimap
		if v.Orbit.OrbitBy(-dx*sens, dy*sens, allowPitch) {
			v.Invalidate()
			v.notifyCameraChanged()
		}
		return true
	default:
		return false
	}
}

// OnWheel zooms the sub-viewport camera when Interaction is enabled and DisableZoom is false.
// Returns true when consumed so the wheel event does not leak to outer Scroll or ScrollList containers.
func (v *SubViewport3D) OnWheel(ev core.WheelEvent) bool {
	if v == nil || v.Hidden || v.Disabled || !v.movesCamera() || v.DisableZoom {
		return false
	}
	dy := float32(ev.Delta.Y)
	if !isFinite32(dy) || dy == 0 {
		return false
	}
	sens := v.Orbit.ZoomSensitivity
	if !isPositiveFinite32(sens) {
		sens = defaultSubViewportZoomSens
	}
	// Smooth continuous scaling matching standard 120-unit wheel notches without step discontinuities.
	step := clampf(-dy/120, -2, 2)
	v.captureInitialOrbit()
	if v.Orbit.ZoomBy(step*sens, v.Preset == SubViewport3DPresetMinimap) {
		v.Invalidate()
		v.notifyCameraChanged()
	}
	return true
}

// OnNav handles gamepad and keyboard navigation actions while this SubViewport3D holds focus.
// Returning true consumes the action inside the viewport instead of leaking focus or tab switches to outer widgets.
func (v *SubViewport3D) OnNav(action NavAction) bool {
	if v == nil || v.Hidden || v.Disabled || !v.movesCamera() {
		return false
	}
	yawStep := v.Orbit.GamepadYawStep
	if !isPositiveFinite32(yawStep) {
		yawStep = defaultSubViewportGamepadYaw
	}
	pitchStep := v.Orbit.GamepadPitchStep
	if !isPositiveFinite32(pitchStep) {
		pitchStep = defaultSubViewportGamepadPitch
	}
	zoomStep := v.Orbit.GamepadZoomStep
	if !isPositiveFinite32(zoomStep) {
		zoomStep = defaultSubViewportGamepadZoom
	}
	switch action {
	case NavLeft:
		v.captureInitialOrbit()
		if v.Orbit.OrbitBy(-yawStep, 0, false) {
			v.Invalidate()
			v.notifyCameraChanged()
		}
		return true
	case NavRight:
		v.captureInitialOrbit()
		if v.Orbit.OrbitBy(yawStep, 0, false) {
			v.Invalidate()
			v.notifyCameraChanged()
		}
		return true
	case NavUp:
		if v.Interaction == SubViewport3DInteractionOrbit && v.Preset != SubViewport3DPresetMinimap {
			v.captureInitialOrbit()
			if v.Orbit.OrbitBy(0, pitchStep, true) {
				v.Invalidate()
				v.notifyCameraChanged()
			}
			return true
		}
		return false
	case NavDown:
		if v.Interaction == SubViewport3DInteractionOrbit && v.Preset != SubViewport3DPresetMinimap {
			v.captureInitialOrbit()
			if v.Orbit.OrbitBy(0, -pitchStep, true) {
				v.Invalidate()
				v.notifyCameraChanged()
			}
			return true
		}
		return false
	case NavPrevTab:
		if v.DisableZoom {
			return false
		}
		v.captureInitialOrbit()
		if v.Orbit.ZoomBy(-zoomStep, v.Preset == SubViewport3DPresetMinimap) {
			v.Invalidate()
			v.notifyCameraChanged()
		}
		return true
	case NavNextTab:
		if v.DisableZoom {
			return false
		}
		v.captureInitialOrbit()
		if v.Orbit.ZoomBy(zoomStep, v.Preset == SubViewport3DPresetMinimap) {
			v.Invalidate()
			v.notifyCameraChanged()
		}
		return true
	case NavConfirm:
		v.ResetOrbit()
		return true
	default:
		return false
	}
}

// HandleGamepadAxes applies continuous analog stick orbit (rx, ry in [-1, 1]) and trigger zoom
// (zoom in [-1, 1], positive zooms in) scaled by dt. Returns true if the camera changed.
func (v *SubViewport3D) HandleGamepadAxes(rx, ry, zoom float32, dt time.Duration) bool {
	if v == nil || v.Hidden || v.Disabled || !v.movesCamera() || dt <= 0 {
		return false
	}
	sec := float32(dt.Seconds())
	if !isPositiveFinite32(sec) {
		return false
	}
	const deadzone = 0.08
	const angularSpeed = 2.0 // rad/sec at full stick deflection
	const zoomSpeed = 1.5
	changed := false
	if isFinite32(rx) && float32(math.Abs(float64(rx))) > deadzone {
		v.captureInitialOrbit()
		if v.Orbit.OrbitBy(clampf(rx, -1, 1)*angularSpeed*sec, 0, false) {
			changed = true
		}
	}
	if v.Interaction == SubViewport3DInteractionOrbit && v.Preset != SubViewport3DPresetMinimap &&
		isFinite32(ry) && float32(math.Abs(float64(ry))) > deadzone {
		v.captureInitialOrbit()
		if v.Orbit.OrbitBy(0, -clampf(ry, -1, 1)*angularSpeed*sec, true) {
			changed = true
		}
	}
	if !v.DisableZoom && isFinite32(zoom) && float32(math.Abs(float64(zoom))) > deadzone {
		v.captureInitialOrbit()
		if v.Orbit.ZoomBy(clampf(zoom, -1, 1)*zoomSpeed*sec, v.Preset == SubViewport3DPresetMinimap) {
			changed = true
		}
	}
	if changed {
		v.Invalidate()
		v.notifyCameraChanged()
	}
	return changed
}

// Update advances optional turntable auto-rotation and fixed RefreshRate pacing.
// Returns true if the viewport became ready to re-render.
func (v *SubViewport3D) Update(dt time.Duration) bool {
	if v == nil || dt <= 0 || v.Hidden {
		return false
	}
	if v.Suspended() {
		return false
	}
	changed := false
	if isFinite32(v.Orbit.AutoRotateSpeed) && v.Orbit.AutoRotateSpeed != 0 && !v.dragging && !v.Disabled {
		sec := float32(dt.Seconds())
		if isPositiveFinite32(sec) {
			if v.Orbit.OrbitBy(v.Orbit.AutoRotateSpeed*sec, 0, false) {
				v.Invalidate()
				v.notifyCameraChanged()
				changed = true
			}
		}
	}
	if isPositiveFinite32(v.RefreshRate) {
		periodNS := float64(time.Second) / float64(v.RefreshRate)
		var interval time.Duration
		if math.IsNaN(periodNS) || math.IsInf(periodNS, 0) || periodNS >= float64(math.MaxInt64) {
			interval = math.MaxInt64
		} else if periodNS < 1 {
			interval = 1
		} else {
			interval = time.Duration(periodNS)
		}
		v.mu.Lock()
		if dt >= interval || v.refreshAccum >= interval-dt {
			v.refreshAccum = (v.refreshAccum%interval + dt%interval) % interval
			v.refreshDue = true
			if v.dirty || v.cachedRev != v.revision || v.UpdateMode == SubViewport3DUpdateAlways {
				changed = true
			}
		} else {
			v.refreshAccum += dt
		}
		v.mu.Unlock()
	}
	return changed
}

func (v *SubViewport3D) localPoint(p core.Point) core.Point {
	return core.Point{X: p.X - v.bounds.Origin.X, Y: p.Y - v.bounds.Origin.Y}
}

func updateSubViewports3D(w Widget, dt time.Duration) bool {
	if w == nil || w.spec().Hidden {
		return false
	}
	changed := false
	if vp, ok := w.(*SubViewport3D); ok {
		if vp.Update(dt) {
			changed = true
		}
		return changed
	}
	for _, c := range w.childWidgets() {
		if updateSubViewports3D(c, dt) {
			changed = true
		}
	}
	return changed
}

// --- Hardware GPU Host Overlay (SubViewport3DRegion & SubViewport3DOverlay) ---

// SubViewport3DRegion describes one visible hardware-rendered SubViewport3D collected from a Root or
// Layers stack in physical window coordinates, ready to sync into a SubViewport3DOverlay.
type SubViewport3DRegion struct {
	// ID uniquely identifies the sub-viewport across frames for stable native gpu.View reconciliation.
	ID string
	// Viewport is the owning SubViewport3D widget.
	Viewport *SubViewport3D
	// Bounds is the viewport's rectangle in physical window coordinates (points).
	Bounds core.Bounds
	// Clip is an optional ancestor clip rectangle in window coordinates when HasClip is true.
	Clip core.Bounds
	// HasClip reports whether Clip constrains this region.
	HasClip bool
	// CornerRadius is the scaled corner radius in window points.
	CornerRadius float32
	// Rotation is the clockwise rotation in radians when the widget or an ancestor is rotated.
	Rotation float32
	// Opacity is the effective opacity in [0, 1] after combining ancestor Transforms.
	Opacity float32
	// DevicePixelRatio is the resolved display scale factor.
	DevicePixelRatio float32
	// PixelWidth and PixelHeight are the DPR-scaled physical target dimensions in pixels.
	PixelWidth  int
	PixelHeight int
	// TransparentBackground mirrors SubViewport3D.TransparentBackground.
	TransparentBackground bool
	// MSAA is the resolved sample count (1, 2, or 4).
	MSAA int
	// Revision tracks SubViewport3D.Revision() so the overlay knows when the 3D scene or camera changed.
	Revision uint64
}

type subViewport3DEntry struct {
	id       string
	baseID   string
	viewport *SubViewport3D
	region   *core.Signal[SubViewport3DRegion]
	last     SubViewport3DRegion
}

type subViewport3DLastGPUFrame struct {
	rev         uint64
	w, h        int
	msaa        int
	transparent bool
	clearColor  core.Color
}

// SubViewport3DOverlay mounts bounded native gpu.View nodes aligned to visible SubViewport3D widgets
// inside a non-blocking absolute overlay (PointerEventsNone so pointer, touch, and wheel events pass
// straight through to the gameui core.Canvas).
//
// Mount View(cx) / Node(cx) above the gameui core.Canvas so transparent 3D surfaces composite over canvas-drawn panel frames, or below a canvas with transparent cutouts (and set BelowCanvas) so canvas borders, tooltips, and modal layers paint over the 3D surface.
// Call Sync (or attach to Root.SubViewport3DOverlay / Layers.SubViewport3DOverlay) each frame.
// Hidden, zero-sized, or clipped-away widgets are removed from the overlay and automatically suspended.
// Changing a viewport's effective MSAA remounts its gpu.View so swapchain and pipeline sample counts stay matched.
// Unchanged geometry performs zero allocations and zero signal writes.
type SubViewport3DOverlay struct {
	// TestID optionally sets the TestID on the overlay container view.
	TestID string
	// Disabled hides and suspends all native gpu.View nodes when true, allowing SubViewport3DAuto
	// widgets to fall back cleanly to software core.ImageSource rendering.
	Disabled bool
	// DevicePixelRatio optionally sets the display scale factor when Root.DevicePixelRatio is unset.
	// Zero reads cx.Env().PixelRatio when bound to a scope, defaulting to 1.
	DevicePixelRatio float32
	// BelowCanvas declares that Node is mounted below a gameui core.Canvas with transparent cutouts, so canvas content already paints over the surfaces. Viewports then stay on the overlay while a popup menu, on-screen keyboard, or modal, dimmed, backdrop-blurred, or popup-menu layer is open. When false (mounted above the canvas), a covered root's viewports leave the overlay instead of hiding that content.
	BelowCanvas bool

	cx      *core.Scope
	order   *core.Signal[[]string]
	ids     []string
	baseIDs []string
	msaa    []int
	anon    []bool
	entries map[string]*subViewport3DEntry
	last    []SubViewport3DRegion
	lastDis bool
	scratch []SubViewport3DRegion
}

// NewSubViewport3DOverlay creates a signal-driven SubViewport3DOverlay bound to cx.
// A nil cx is safe for headless region inspection and testing without reactive UI updates.
func NewSubViewport3DOverlay(cx *core.Scope) *SubViewport3DOverlay {
	o := &SubViewport3DOverlay{
		cx:      cx,
		entries: make(map[string]*subViewport3DEntry),
	}
	if cx != nil {
		o.order = core.NewSignalFunc(cx, []string(nil), slices.Equal)
	}
	return o
}

// mountedBelowCanvas reports whether o is set up below the canvas, where canvas content already paints over its surfaces. A nil overlay counts as mounted above.
func (o *SubViewport3DOverlay) mountedBelowCanvas() bool {
	return o != nil && o.BelowCanvas
}

func (o *SubViewport3DOverlay) effectiveDPR() float32 {
	if o == nil {
		return 1
	}
	if isPositiveFinite32(o.DevicePixelRatio) {
		return clampf(o.DevicePixelRatio, 0.25, 8)
	}
	if o.cx != nil && !o.cx.Disposed() {
		dpr := core.Untracked(o.cx, func() float32 {
			return o.cx.Env().PixelRatio()
		})
		if isPositiveFinite32(dpr) {
			return clampf(dpr, 0.25, 8)
		}
	}
	return 1
}

// Regions returns a copy of the last synced SubViewport3DRegion slice.
func (o *SubViewport3DOverlay) Regions() []SubViewport3DRegion {
	if o == nil || len(o.last) == 0 {
		return nil
	}
	return slices.Clone(o.last)
}

// Sync reconciles mounted gpu.View entries with regions. When regions and Disabled are identical
// to the previous sync, Sync returns immediately with zero allocations.
// Viewports removed from regions are marked suspended and unmounted.
func (o *SubViewport3DOverlay) Sync(regions []SubViewport3DRegion) {
	if o == nil {
		return
	}
	if o.Disabled {
		regions = nil
	}
	if o.lastDis == o.Disabled && len(regions) == len(o.last) {
		same := true
		for i := range regions {
			if regions[i] != o.last[i] {
				same = false
				break
			}
		}
		if same {
			return
		}
	}
	o.lastDis = o.Disabled
	o.last = append(o.last[:0], regions...)

	sameIDs := len(regions) == len(o.ids)
	if sameIDs {
		for i := range regions {
			samples := 1
			if regions[i].MSAA >= 2 {
				samples = 4
			}
			if i >= len(o.msaa) || o.msaa[i] != samples {
				sameIDs = false
				break
			}
			if regions[i].ID == "" {
				if i >= len(o.anon) || !o.anon[i] {
					sameIDs = false
					break
				}
			} else if i >= len(o.baseIDs) || regions[i].ID != o.baseIDs[i] {
				sameIDs = false
				break
			}
		}
	}

	if sameIDs {
		changed := 0
		for i := range regions {
			reg := regions[i]
			id := o.ids[i]
			reg.ID = o.baseIDs[i]
			if entry := o.entries[id]; entry != nil && entry.last != reg {
				changed++
			}
		}
		if changed == 0 {
			return
		}
		applyChanged := func() {
			for i := range regions {
				reg := regions[i]
				id := o.ids[i]
				reg.ID = o.baseIDs[i]
				if entry := o.entries[id]; entry != nil && entry.last != reg {
					if entry.viewport != nil && entry.viewport != reg.Viewport {
						entry.viewport.setGPUSuspended(true)
					}
					entry.viewport = reg.Viewport
					if reg.Viewport != nil {
						reg.Viewport.setGPUSuspended(false)
					}
					entry.last = reg
					if entry.region != nil {
						entry.region.Set(reg)
					}
				}
			}
		}
		if changed == 1 || o.cx == nil {
			applyChanged()
			return
		}
		o.cx.Batch(applyChanged)
		return
	}

	apply := func() {
		keep := make(map[string]bool, len(regions))
		o.ids = o.ids[:0]
		o.baseIDs = o.baseIDs[:0]
		o.msaa = o.msaa[:0]
		o.anon = o.anon[:0]
		for i := range regions {
			reg := regions[i]
			baseID := reg.ID
			isAnon := false
			if baseID == "" {
				baseID = "subviewport3d-" + strconv.Itoa(i)
				reg.ID = baseID
				isAnon = true
			}
			samples := 1
			if reg.MSAA >= 2 {
				samples = 4
			}
			reg.MSAA = samples
			mountID := baseID + "@" + strconv.Itoa(samples)
			if keep[mountID] {
				continue
			}
			keep[mountID] = true
			o.ids = append(o.ids, mountID)
			o.baseIDs = append(o.baseIDs, baseID)
			o.msaa = append(o.msaa, samples)
			o.anon = append(o.anon, isAnon)
			if reg.Viewport != nil {
				reg.Viewport.setGPUSuspended(false)
			}
			if entry, ok := o.entries[mountID]; ok {
				if entry.viewport != nil && entry.viewport != reg.Viewport {
					entry.viewport.setGPUSuspended(true)
				}
				entry.viewport = reg.Viewport
				entry.baseID = baseID
				if entry.last != reg {
					entry.last = reg
					if entry.region != nil {
						entry.region.Set(reg)
					}
				}
			} else {
				var sig *core.Signal[SubViewport3DRegion]
				if o.cx != nil {
					sig = core.NewSignal(o.cx, reg)
				}
				o.entries[mountID] = &subViewport3DEntry{
					id:       mountID,
					baseID:   baseID,
					viewport: reg.Viewport,
					region:   sig,
					last:     reg,
				}
			}
		}
		for id, entry := range o.entries {
			if !keep[id] {
				if entry != nil && entry.viewport != nil {
					stillActive := false
					for _, curID := range o.ids {
						if cur := o.entries[curID]; cur != nil && cur.viewport == entry.viewport {
							stillActive = true
							break
						}
					}
					if !stillActive {
						entry.viewport.setGPUSuspended(true)
					}
				}
				delete(o.entries, id)
			}
		}
		if o.order != nil {
			o.order.Set(slices.Clone(o.ids))
		}
	}

	if o.cx != nil {
		o.cx.Batch(apply)
	} else {
		apply()
	}
}

// SyncRoot collects visible GPU SubViewport3DRegions from root and syncs them to o without allocating
// when geometry is unchanged.
func (o *SubViewport3DOverlay) SyncRoot(root *Root) {
	if o == nil {
		return
	}
	if root == nil {
		o.Sync(nil)
		return
	}
	o.scratch = root.appendSubViewports3DForLayer(o.scratch[:0], nil, nil, o)
	o.Sync(o.scratch)
}

// SyncLayers collects visible GPU SubViewport3DRegions across layers and syncs them to o without allocating
// when geometry is unchanged.
func (o *SubViewport3DOverlay) SyncLayers(layers *Layers) {
	if o == nil {
		return
	}
	if layers == nil {
		o.Sync(nil)
		return
	}
	o.scratch = layers.appendSubViewports3D(o.scratch[:0], o)
	o.Sync(o.scratch)
}

// Node returns o.View(cx) as a core.Node for composing into NSGo view trees.
func (o *SubViewport3DOverlay) Node(cx *core.Scope) core.Node {
	return o.View(cx)
}

// View returns the non-blocking absolute overlay core.View hosting bounded gpu.View surfaces for all
// currently visible GPU-mode SubViewport3D widgets. PointerEventsNone lets pointer, touch, and wheel
// events pass through to the gameui core.Canvas.
func (o *SubViewport3DOverlay) View(_ *core.Scope) core.View {
	if o == nil {
		return core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(0),
				Left:          core.Pt(0),
				Right:         core.Pt(0),
				Bottom:        core.Pt(0),
				PointerEvents: core.PointerEventsNone,
			},
		}
	}
	return core.View{
		TestID:        o.TestID,
		PointerEvents: core.PointerEventsNone,
		Style: core.Style{
			Position:      core.Absolute,
			Top:           core.Pt(0),
			Left:          core.Pt(0),
			Right:         core.Pt(0),
			Bottom:        core.Pt(0),
			PointerEvents: core.PointerEventsNone,
		},
		Children: []core.Node{
			core.Each(
				func() []string { return o.order.Get() },
				func(id string) string { return id },
				func(itemCx *core.Scope, item func() string, _ func() int) core.Node {
					id := item()
					entry := o.entries[id]
					if entry == nil {
						return nil
					}
					return core.View{
						TestID:        "subviewport3d-clip:" + entry.baseID,
						PointerEvents: core.PointerEventsNone,
						StyleFunc: func() core.Style {
							reg := entry.region.Get()
							if reg.HasClip {
								return core.Style{
									Position:      core.Absolute,
									Left:          core.Pt(reg.Clip.Origin.X),
									Top:           core.Pt(reg.Clip.Origin.Y),
									Width:         core.Pt(reg.Clip.Size.Width),
									Height:        core.Pt(reg.Clip.Size.Height),
									Overflow:      core.Hidden,
									PointerEvents: core.PointerEventsNone,
								}
							}
							return core.Style{
								Position:      core.Absolute,
								Left:          core.Pt(0),
								Top:           core.Pt(0),
								Right:         core.Pt(0),
								Bottom:        core.Pt(0),
								PointerEvents: core.PointerEventsNone,
							}
						},
						Children: []core.Node{
							mountSubViewport3DGPUView(itemCx, entry.baseID, entry),
						},
					}
				},
			),
		},
	}
}

func mountSubViewport3DGPUView(cx *core.Scope, id string, entry *subViewport3DEntry) core.Node {
	var dev *gpu.Device
	var activeGR SubViewport3DGPURenderer
	var lastDrawn subViewport3DLastGPUFrame
	var hasDrawn bool

	initReg := entry.region.GetUntracked()
	sampleCount := 1
	if initReg.MSAA >= 2 {
		sampleCount = 4
	}
	devSampleCount := sampleCount

	drop := func(err error) {
		dev = nil
		hasDrawn = false
		if activeGR != nil {
			activeGR.CloseGPU()
			activeGR = nil
		}
		reg := entry.region.GetUntracked()
		if vp := reg.Viewport; vp != nil {
			if gr, ok := vp.renderer().(SubViewport3DGPURenderer); ok && gr != nil {
				gr.CloseGPU()
			}
			vp.setGPUActive(false, err)
		}
	}
	if cx != nil {
		cx.Cleanup(func() { drop(nil) })
	}

	return gpu.View(cx, gpu.ViewProps{
		TestID:      "subviewport3d:" + id,
		Label:       "3D SubViewport",
		DepthFormat: gpu.FormatDepth32Float,
		SampleCount: sampleCount,
		StyleFunc: func() core.Style {
			return subViewport3DRegionStyle(entry.region.Get())
		},
		OnReady: func(d *gpu.Device) {
			dev = d
			devSampleCount = d.SurfaceSampleCount()
			hasDrawn = false
			reg := entry.region.GetUntracked()
			if reg.Viewport != nil {
				reg.Viewport.setGPUUnsupported(false)
				reg.Viewport.setGPUActive(true, nil)
			}
		},
		OnResize: func(_, _ int) {
			hasDrawn = false
		},
		OnFrame: func(f *gpu.Frame) {
			if dev == nil || f == nil {
				return
			}
			reg := entry.region.GetUntracked()
			vp := reg.Viewport
			if vp == nil || vp.Hidden {
				return
			}
			gr, ok := vp.renderer().(SubViewport3DGPURenderer)
			if !ok || gr == nil {
				if activeGR != nil {
					activeGR.CloseGPU()
					activeGR = nil
					hasDrawn = false
				}
				return
			}
			if activeGR != nil && activeGR != gr {
				activeGR.CloseGPU()
				hasDrawn = false
			}
			activeGR = gr
			w, h := f.Size()
			if w <= 0 || h <= 0 {
				return
			}
			var clearCol core.Color
			if !vp.TransparentBackground && visibleColor(vp.Background) {
				clearCol = vp.Background
			}
			cur := subViewport3DLastGPUFrame{
				rev:         vp.Revision(),
				w:           w,
				h:           h,
				msaa:        devSampleCount,
				transparent: vp.TransparentBackground,
				clearColor:  clearCol,
			}
			if hasDrawn && vp.UpdateMode == SubViewport3DUpdateOnDemand && cur == lastDrawn {
				return
			}
			aspect := float32(w) / float32(h)
			if reg.Bounds.Size.Width > 0 && reg.Bounds.Size.Height > 0 {
				aspect = float32(reg.Bounds.Size.Width) / float32(reg.Bounds.Size.Height)
			}
			cfg := vp.renderConfig(w, h, aspect)
			cfg.MSAA = devSampleCount
			err := gr.RenderGPU(dev, f, cfg)
			vp.mu.Lock()
			vp.lastErr = err
			vp.pixelW, vp.pixelH = w, h
			if err == nil {
				vp.renderCount++
				vp.gpuActive = true
				vp.dirty = false
				vp.cachedRev = cur.rev
			}
			vp.mu.Unlock()
			if err == nil {
				lastDrawn = cur
				hasDrawn = true
			}
		},
		OnDeviceLost: func(gpu.DeviceLostEvent) { drop(nil) },
		OnError: func(err gpu.Error) {
			reg := entry.region.GetUntracked()
			if err.Code == gpu.ErrUnsupported {
				var reportErr error
				if reg.Viewport != nil && reg.Viewport.Mode == SubViewport3DGPU {
					reportErr = err
				}
				drop(reportErr)
				if reg.Viewport != nil {
					reg.Viewport.setGPUUnsupported(true)
				}
				return
			}
			if reg.Viewport != nil {
				reg.Viewport.setGPUActive(reg.Viewport.GPUActive(), err)
			}
		},
	})
}

func subViewport3DRegionStyle(reg SubViewport3DRegion) core.Style {
	x := reg.Bounds.Origin.X
	y := reg.Bounds.Origin.Y
	if reg.HasClip {
		x -= reg.Clip.Origin.X
		y -= reg.Clip.Origin.Y
	}
	st := core.Style{
		Position:      core.Absolute,
		Left:          core.Pt(x),
		Top:           core.Pt(y),
		Width:         core.Pt(reg.Bounds.Size.Width),
		Height:        core.Pt(reg.Bounds.Size.Height),
		PointerEvents: core.PointerEventsNone,
	}
	if reg.TransparentBackground {
		st.Background = core.Transparent
	}
	if isPositiveFinite32(reg.CornerRadius) {
		st.CornerRadius = core.Points(reg.CornerRadius)
		st.Overflow = core.Hidden
	}
	if isFinite32(reg.Opacity) && reg.Opacity < 1 {
		st.Opacity = core.Alpha(clampf(reg.Opacity, 0, 1))
	}
	if isFinite32(reg.Rotation) && reg.Rotation != 0 {
		st.Transform = core.Transform{Rotate: reg.Rotation * 180 / math.Pi}
	}
	return st
}

// --- Root & Layers SubViewport3D Region Collection ---

func (r *Root) effectiveDPR() float32 {
	if r == nil {
		return 1
	}
	if isPositiveFinite32(r.DevicePixelRatio) {
		return clampf(r.DevicePixelRatio, 0.25, 8)
	}
	if r.layers != nil && isPositiveFinite32(r.layers.DevicePixelRatio) {
		return clampf(r.layers.DevicePixelRatio, 0.25, 8)
	}
	if r.SubViewport3DOverlay != nil {
		return r.SubViewport3DOverlay.effectiveDPR()
	}
	if r.layers != nil && r.layers.SubViewport3DOverlay != nil {
		return r.layers.SubViewport3DOverlay.effectiveDPR()
	}
	if r.inputBridge != nil && r.inputBridge.cx != nil && !r.inputBridge.cx.Disposed() {
		dpr := core.Untracked(r.inputBridge.cx, func() float32 {
			return r.inputBridge.cx.Env().PixelRatio()
		})
		if isPositiveFinite32(dpr) {
			return clampf(dpr, 0.25, 8)
		}
	}
	return 1
}

func (r *Root) subViewport3DWidgetID(w Widget) string {
	if r.subViewportIDs == nil {
		r.subViewportIDs = make(map[Widget]string)
	}
	if id, ok := r.subViewportIDs[w]; ok {
		return id
	}
	id := "vp" + strconv.Itoa(r.subViewportSeq)
	r.subViewportSeq++
	r.subViewportIDs[w] = id
	return id
}

// SubViewport3DRegions collects all visible GPU-mode SubViewport3DRegions from r in physical window coordinates.
// To avoid slice allocations across frames, reuse a buffer with AppendSubViewports3D instead.
func (r *Root) SubViewport3DRegions() []SubViewport3DRegion {
	if r == nil {
		return nil
	}
	return r.AppendSubViewports3D(nil)
}

// SyncSubViewports3D collects visible GPU-mode SubViewport3DRegions from r into an internal scratch buffer
// and syncs them to r.SubViewport3DOverlay when set, with zero allocations when geometry is unchanged.
func (r *Root) SyncSubViewports3D() {
	if r == nil || r.SubViewport3DOverlay == nil {
		return
	}
	r.subViewportBuf = r.AppendSubViewports3D(r.subViewportBuf[:0])
	r.SubViewport3DOverlay.Sync(r.subViewportBuf)
}

// AppendSubViewports3D appends every visible GPU-eligible SubViewport3DRegion in r in physical window
// coordinates (honoring Viewport scaling, KeyboardOffset, Transform, Scroll clipping, and Hidden) to dst.
func (r *Root) AppendSubViewports3D(dst []SubViewport3DRegion) []SubViewport3DRegion {
	if r == nil {
		return dst
	}
	return r.appendSubViewports3DForLayer(dst, nil, nil, r.subViewport3DOverlay())
}

// subViewport3DOverlay returns the overlay r's GPU viewports sync into: r.SubViewport3DOverlay, else its Layers' overlay.
func (r *Root) subViewport3DOverlay() *SubViewport3DOverlay {
	if r.SubViewport3DOverlay == nil && r.layers != nil {
		return r.layers.SubViewport3DOverlay
	}
	return r.SubViewport3DOverlay
}

func (r *Root) appendSubViewports3DForLayer(dst []SubViewport3DRegion, layers *Layers, layer *Layer, overlay *SubViewport3DOverlay) []SubViewport3DRegion {
	if r == nil || r.Child == nil || r.Child.spec().Hidden {
		return dst
	}
	if !overlay.mountedBelowCanvas() && r.subViewports3DCovered(layers, layer) {
		return dst
	}
	mat := identityAff2D()
	var clip core.Bounds
	hasClip := false

	shiftY := float64(r.KeyboardOffset())
	if r.Viewport != nil {
		sx, sy := r.Viewport.ScaleXY()
		if sx <= 0 || sy <= 0 {
			return dst
		}
		vr := r.Viewport.Rect()
		vis := r.Viewport.VisibleBounds()
		if vis.Size.Width <= 0 || vis.Size.Height <= 0 {
			return dst
		}
		ox := float64(r.bounds.Origin.X)
		oy := float64(r.bounds.Origin.Y)
		clip = core.Bounds{
			Origin: core.Point{
				X: core.Points(ox + float64(vis.Origin.X)),
				Y: core.Points(oy + float64(vis.Origin.Y) - shiftY),
			},
			Size: vis.Size,
		}
		hasClip = true
		mat = backdropAff2D{
			a:  float64(sx),
			d:  float64(sy),
			tx: ox + float64(vr.Origin.X),
			ty: oy + float64(vr.Origin.Y) - shiftY,
		}
	} else if shiftY > 0 {
		mat.ty = -shiftY
	}

	rootDPR := r.effectiveDPR()
	return r.collectWidgetSubViewports3D(dst, r.Child, mat, 1, clip, hasClip, rootDPR, layers, layer)
}

func (r *Root) collectWidgetSubViewports3D(
	dst []SubViewport3DRegion,
	w Widget,
	mat backdropAff2D,
	parentAlpha float32,
	clip core.Bounds,
	hasClip bool,
	rootDPR float32,
	layers *Layers,
	layer *Layer,
) []SubViewport3DRegion {
	if w == nil || w.spec().Hidden || parentAlpha <= 0 {
		return dst
	}
	alpha := parentAlpha
	if tr := WidgetTransform(w); tr != nil && !tr.IsIdentity() {
		localAlpha := tr.EffectiveAlpha()
		alpha = parentAlpha * localAlpha
		if alpha <= 0 {
			return dst
		}
		if tr.EffectiveScaleX() == 0 || tr.EffectiveScaleY() == 0 {
			return dst
		}
		if tr.HasSpatialTransform() {
			mat = mat.applyWidgetTransform(tr, w.Bounds())
		}
	}

	if vp, ok := w.(*SubViewport3D); ok {
		eligible := vp.Mode == SubViewport3DGPU || (vp.Mode == SubViewport3DAuto && vp.supportsGPU() && !vp.isGPUUnsupported())
		if eligible {
			localRect := vp.bounds
			if localRect.Size.Width > 0 && localRect.Size.Height > 0 {
				winRect, rot, sx, sy := mat.mapRect(localRect)
				if winRect.Size.Width > 0 && winRect.Size.Height > 0 {
					visible := true
					if hasClip {
						aabb := mat.mapAABB(localRect)
						if _, inter := intersectBounds(aabb, clip); !inter {
							visible = false
						}
					}
					if visible {
						dpr := vp.effectiveDPR(rootDPR)
						pw, ph, _ := vp.computePixelSize(localRect, sx, sy, dpr)
						var id string
						if layers != nil && layer != nil {
							id = layers.subViewport3DIDForWidget(layer, w)
						} else {
							id = r.subViewport3DWidgetID(w)
						}
						radScale := min(sx, sy)
						cr := max(0, finiteOrZero(vp.CornerRadius))
						if isPositiveFinite32(radScale) {
							cr *= radScale
						}
						dst = append(dst, SubViewport3DRegion{
							ID:                    id,
							Viewport:              vp,
							Bounds:                winRect,
							Clip:                  clip,
							HasClip:               hasClip,
							CornerRadius:          cr,
							Rotation:              rot,
							Opacity:               alpha,
							DevicePixelRatio:      dpr,
							PixelWidth:            pw,
							PixelHeight:           ph,
							TransparentBackground: vp.TransparentBackground,
							MSAA:                  vp.effectiveMSAA(),
							Revision:              vp.Revision(),
						})
					}
				}
			}
		}
		return dst
	}

	childClip := clip
	childHasClip := hasClip
	if cl, ok := w.(childClipper); ok {
		if cb, _, want := cl.childClipBounds(); want {
			if cb.Size.Width <= 0 || cb.Size.Height <= 0 {
				return dst
			}
			mapped := mat.mapAABB(cb)
			if childHasClip {
				inter, ok := intersectBounds(childClip, mapped)
				if !ok {
					return dst
				}
				childClip = inter
			} else {
				if mapped.Size.Width <= 0 || mapped.Size.Height <= 0 {
					return dst
				}
				childClip = mapped
				childHasClip = true
			}
		}
	}

	switch c := w.(type) {
	case *Panel:
		if c.Child != nil {
			dst = r.collectWidgetSubViewports3D(dst, c.Child, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	case *VBox:
		for _, ch := range c.Children {
			dst = r.collectWidgetSubViewports3D(dst, ch, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	case *HBox:
		for _, ch := range c.Children {
			dst = r.collectWidgetSubViewports3D(dst, ch, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	case *Grid:
		for _, ch := range c.Children {
			dst = r.collectWidgetSubViewports3D(dst, ch, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	case *Flow:
		for _, ch := range c.Children {
			dst = r.collectWidgetSubViewports3D(dst, ch, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	case *AspectBox:
		if c.Child != nil {
			dst = r.collectWidgetSubViewports3D(dst, c.Child, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	case *Scroll:
		if c.Child != nil {
			dst = r.collectWidgetSubViewports3D(dst, c.Child, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	case *Tabs:
		if sel := c.effectiveSelected(); sel >= 0 && sel < len(c.Tabs) {
			if c.Tabs[sel].Child != nil {
				dst = r.collectWidgetSubViewports3D(dst, c.Tabs[sel].Child, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
			}
		}
	case *ScreenCanvas:
		for i := range c.Items {
			if c.Items[i].Widget != nil {
				dst = r.collectWidgetSubViewports3D(dst, c.Items[i].Widget, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
			}
		}
	case *CustomContainer:
		for _, ch := range c.Children {
			dst = r.collectWidgetSubViewports3D(dst, ch, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	default:
		for _, ch := range w.childWidgets() {
			dst = r.collectWidgetSubViewports3D(dst, ch, mat, alpha, childClip, childHasClip, rootDPR, layers, layer)
		}
	}
	return dst
}

// subViewports3DCovered reports whether canvas content paints over r's whole area: an open popup menu or on-screen keyboard on r, or a modal, dimmed, backdrop-blurred, or popup-menu layer above r's layer. Native gpu.View surfaces mounted above the canvas would hide that content, so callers drop a covered root's viewports from such an overlay (GPU mode shows Background, Auto falls back to software); an overlay with BelowCanvas skips this check.
func (r *Root) subViewports3DCovered(layers *Layers, layer *Layer) bool {
	if r.popupOpen() || r.oskOpen() {
		return true
	}
	if layers == nil {
		layers = r.layers
	}
	if layers == nil {
		return false
	}
	if layer == nil {
		for _, cur := range layers.stack {
			if cur != nil && cur.root == r {
				layer = cur
				break
			}
		}
		if layer == nil {
			return false
		}
	}
	above := false
	for _, cur := range layers.stack {
		if cur == layer {
			above = true
			continue
		}
		if !above || cur == nil || cur.closed || cur.tooltipLayer {
			continue
		}
		if cur.opts.Modal || cur.popupMenu != nil || visibleColor(cur.opts.Dim) || cur.opts.Backdrop.Active() {
			return true
		}
	}
	return false
}

func (l *Layers) subViewport3DIDForWidget(layer *Layer, w Widget) string {
	if l.subViewportWidgetIDs == nil {
		l.subViewportWidgetIDs = make(map[layerWidgetKey]string)
	}
	k := layerWidgetKey{layer: layer, widget: w}
	if id, ok := l.subViewportWidgetIDs[k]; ok {
		return id
	}
	id := "lvp" + strconv.Itoa(l.subViewportSeq)
	l.subViewportSeq++
	l.subViewportWidgetIDs[k] = id
	return id
}

// SubViewport3DRegions collects all visible GPU-mode SubViewport3DRegions across the layer stack
// in bottom-to-top draw order. To avoid slice allocations across frames, use AppendSubViewports3D.
func (l *Layers) SubViewport3DRegions() []SubViewport3DRegion {
	if l == nil {
		return nil
	}
	return l.AppendSubViewports3D(nil)
}

// SyncSubViewports3D collects visible GPU-mode SubViewport3DRegions across all layers into an internal
// scratch buffer and syncs them to l.SubViewport3DOverlay when set, with zero allocations when unchanged.
func (l *Layers) SyncSubViewports3D() {
	if l == nil || l.SubViewport3DOverlay == nil {
		return
	}
	l.subViewportBuf = l.AppendSubViewports3D(l.subViewportBuf[:0])
	l.SubViewport3DOverlay.Sync(l.subViewportBuf)
}

// AppendSubViewports3D appends every visible GPU-eligible SubViewport3DRegion across l's stack
// in physical window coordinates to dst.
func (l *Layers) AppendSubViewports3D(dst []SubViewport3DRegion) []SubViewport3DRegion {
	if l == nil {
		return dst
	}
	return l.appendSubViewports3D(dst, l.SubViewport3DOverlay)
}

func (l *Layers) appendSubViewports3D(dst []SubViewport3DRegion, overlay *SubViewport3DOverlay) []SubViewport3DRegion {
	for _, layer := range l.stack {
		if layer == nil || layer.closed || layer.tooltipLayer || layer.root == nil {
			continue
		}
		dst = layer.root.appendSubViewports3DForLayer(dst, l, layer, overlay)
	}
	return dst
}

func isInteractiveSubViewport3D(w Widget) bool {
	vp, ok := w.(*SubViewport3D)
	return ok && !vp.Hidden && !vp.Disabled && vp.movesCamera()
}

func parseSubViewport3DMSAA(n int) bool {
	return n == 0 || n == 1 || n == 2 || n == 4
}
