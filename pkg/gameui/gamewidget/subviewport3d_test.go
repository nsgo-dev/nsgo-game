package gamewidget_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type stubViewport3DRenderer struct {
	mu         sync.Mutex
	calls      int
	gpuCalls   int
	closed     bool
	gpuClosed  bool
	lastCfg    gamewidget.SubViewport3DRenderConfig
	fillColor  color.RGBA
	renderErr  error
	supportGPU bool
}

func (s *stubViewport3DRenderer) RenderRGBA(cfg gamewidget.SubViewport3DRenderConfig) (*image.RGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.lastCfg = cfg
	if s.renderErr != nil {
		return nil, s.renderErr
	}
	img := image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
	col := s.fillColor
	if col == (color.RGBA{}) {
		if cfg.TransparentBackground {
			col = color.RGBA{R: 0, G: 0, B: 0, A: 0}
		} else {
			col = color.RGBA{R: 32, G: 64, B: 128, A: 255}
		}
	}
	for y := range cfg.Height {
		for x := range cfg.Width {
			img.SetRGBA(x, y, col)
		}
	}
	// Paint a center square with opaque red so tests can detect geometry vs background.
	cx, cy := cfg.Width/2, cfg.Height/2
	if cx < cfg.Width && cy < cfg.Height {
		img.SetRGBA(cx, cy, color.RGBA{R: 220, G: 40, B: 40, A: 255})
	}
	return img, nil
}

func (s *stubViewport3DRenderer) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

func (s *stubViewport3DRenderer) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *stubViewport3DRenderer) config() gamewidget.SubViewport3DRenderConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCfg
}

type stubGPUViewport3DRenderer struct {
	stubViewport3DRenderer
	sampleLimit int
}

func (s *stubGPUViewport3DRenderer) RenderGPU(_ *gpu.Device, _ *gpu.Frame, cfg gamewidget.SubViewport3DRenderConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gpuCalls++
	s.lastCfg = cfg
	return s.renderErr
}

func (s *stubGPUViewport3DRenderer) CloseGPU() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gpuClosed = true
}

func (s *stubGPUViewport3DRenderer) ClampSampleCount(requested int) int {
	if s.sampleLimit > 0 {
		if requested > s.sampleLimit {
			return s.sampleLimit
		}
		if requested < 1 {
			return 1
		}
		return requested
	}
	if requested >= 2 {
		return 4
	}
	return 1
}

func (s *stubGPUViewport3DRenderer) gpuCallCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gpuCalls
}

func (s *stubGPUViewport3DRenderer) isClosed() (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed, s.gpuClosed
}

func TestSubViewport3DLayoutDPRResizeAndContainers(t *testing.T) {
	stub := &stubViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(stub)
	vp.Flex = 1
	vp.TransparentBackground = true
	vp.MSAA = 4

	sidebar := &gamewidget.Button{Text: "Equip", Width: 100, Height: 40}
	root := gamewidget.NewRoot(&gamewidget.Panel{
		Padding: core.Edges{Top: 10, Right: 10, Bottom: 10, Left: 10},
		Child: &gamewidget.HBox{
			Spacing: 10,
			Children: []gamewidget.Widget{
				sidebar,
				vp,
			},
		},
	})
	root.DevicePixelRatio = 2

	d := core.NewDrawing(nil)
	root.Draw(d, core.Bounds{Size: core.Size{Width: 420, Height: 220}})

	// Panel inner: 400x200; HBox: 100 (btn) + 10 (spacing) + 290 (vp) x 200.
	got := vp.Bounds()
	if got.Size.Width != 290 || got.Size.Height != 200 {
		t.Fatalf("SubViewport3D bounds = %+v, want 290x200", got)
	}
	pw, ph := vp.PixelSize()
	if pw != 580 || ph != 400 {
		t.Fatalf("DPR=2 PixelSize = (%d, %d), want (580, 400)", pw, ph)
	}
	if stub.callCount() != 1 {
		t.Fatalf("initial render calls = %d, want 1", stub.callCount())
	}
	cfg := stub.config()
	if !cfg.TransparentBackground || cfg.MSAA != 4 {
		t.Fatalf("render config = %+v, want TransparentBackground=true MSAA=4", cfg)
	}
	if !almostEq32(cfg.Camera.Projection.Aspect, 290.0/200.0, 1e-3) {
		t.Fatalf("camera aspect = %v, want %v", cfg.Camera.Projection.Aspect, 290.0/200.0)
	}

	// Second Draw with unchanged bounds and OnDemand mode should not re-render.
	d2 := core.NewDrawing(nil)
	root.Draw(d2, core.Bounds{Size: core.Size{Width: 420, Height: 220}})
	if stub.callCount() != 1 {
		t.Fatalf("OnDemand unchanged draw rendered %d times, want 1", stub.callCount())
	}

	// Resize layout triggers immediate DPR-scaled re-render with updated aspect ratio.
	d3 := core.NewDrawing(nil)
	root.Draw(d3, core.Bounds{Size: core.Size{Width: 520, Height: 320}})
	if stub.callCount() != 2 {
		t.Fatalf("resized draw calls = %d, want 2", stub.callCount())
	}
	pw, ph = vp.PixelSize()
	if pw != 780 || ph != 600 {
		t.Fatalf("resized DPR=2 PixelSize = (%d, %d), want (780, 600)", pw, ph)
	}
	if !almostEq32(stub.config().Camera.Projection.Aspect, 390.0/300.0, 1e-3) {
		t.Fatalf("resized camera aspect = %v, want %v", stub.config().Camera.Projection.Aspect, 390.0/300.0)
	}

	// Also verify Grid layout participation.
	gridVP := gamewidget.NewSubViewport3D(&stubViewport3DRenderer{})
	gridRoot := gamewidget.NewRoot(&gamewidget.Grid{
		Columns: 2,
		Spacing: 8,
		Children: []gamewidget.Widget{
			&gamewidget.Button{Text: "A", Width: 80, Height: 80},
			gridVP,
		},
	})
	gridRoot.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 120}})
	if !(gridVP.Bounds().Size.Width > 0) || !(gridVP.Bounds().Size.Height > 0) {
		t.Fatalf("Grid child SubViewport3D got empty bounds %+v", gridVP.Bounds())
	}
}

func TestSubViewport3DSuspensionHiddenClippedZeroSizeAndRefreshRate(t *testing.T) {
	stub := &stubViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(stub)
	vp.Width = 120
	vp.Height = 120
	vp.UpdateMode = gamewidget.SubViewport3DUpdateAlways

	// Put vp below a tall spacer inside a Scroll container so we can scroll it completely out of view.
	spacer := &gamewidget.Spacer{Height: 300}
	scroll := &gamewidget.Scroll{
		Width:    160,
		Height:   140,
		Vertical: true,
		Child: &gamewidget.VBox{
			Children: []gamewidget.Widget{spacer, vp},
		},
	}
	root := gamewidget.NewRoot(scroll)

	// Scroll offset = 0: vp is at Y=[300..420], completely outside Scroll viewport [0..140].
	d := core.NewDrawing(nil)
	root.Draw(d, core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	if stub.callCount() != 0 {
		t.Fatalf("clipped-away SubViewport3D rendered %d times, want 0", stub.callCount())
	}
	if !vp.Suspended() {
		t.Fatal("clipped-away SubViewport3D should report Suspended() == true")
	}

	// Scroll down so vp enters the clip rectangle.
	scroll.SetScrollOffset(0, 260)
	d2 := core.NewDrawing(nil)
	root.Draw(d2, core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	if stub.callCount() != 1 {
		t.Fatalf("scrolled-in SubViewport3D rendered %d times, want 1", stub.callCount())
	}
	if vp.Suspended() {
		t.Fatal("visible SubViewport3D should report Suspended() == false")
	}

	// Hide widget: stops rendering and reports Suspended.
	vp.Hidden = true
	d3 := core.NewDrawing(nil)
	root.Draw(d3, core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	if stub.callCount() != 1 {
		t.Fatalf("hidden SubViewport3D rendered again (calls=%d), want 1", stub.callCount())
	}
	if !vp.Suspended() {
		t.Fatal("hidden SubViewport3D should report Suspended() == true")
	}

	// Unhide, scroll back into view, and set fixed RefreshRate = 10 Hz (100ms period).
	vp.Hidden = false
	vp.RefreshRate = 10
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	scroll.SetScrollOffset(0, 260)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	// Because cachedImg already exists at same size and 100ms hasn't elapsed, no new render yet.
	if stub.callCount() != 1 {
		t.Fatalf("RefreshRate-throttled draw rendered early (calls=%d), want 1", stub.callCount())
	}
	root.Update(50 * time.Millisecond)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	if stub.callCount() != 1 {
		t.Fatalf("RefreshRate-throttled draw rendered at 50ms (calls=%d), want 1", stub.callCount())
	}
	root.Update(60 * time.Millisecond) // total 110ms >= 100ms
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	if stub.callCount() != 2 {
		t.Fatalf("RefreshRate-paced draw did not render at 110ms (calls=%d), want 2", stub.callCount())
	}

	// Zero-sized layout suspends rendering cleanly.
	zeroRoot := gamewidget.NewRoot(vp)
	zeroRoot.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 0, Height: 0}})
	if stub.callCount() != 2 || !vp.Suspended() {
		t.Fatalf("zero-sized viewport rendered (calls=%d) or not suspended (%v)", stub.callCount(), vp.Suspended())
	}
}

func TestSubViewport3DNaNInfAndEdgeSanitization(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	stub := &stubViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(stub)
	vp.Width = 100
	vp.Height = 100
	vp.DevicePixelRatio = nan
	vp.RefreshRate = negInf
	vp.CornerRadius = nan
	vp.BorderWidth = inf
	vp.MaxRenderSize = 64
	vp.Orbit = gamewidget.SubViewport3DOrbit{
		Target:          math3d.Vec3{X: nan, Y: inf, Z: negInf},
		Yaw:             nan,
		Pitch:           inf,
		Distance:        nan,
		MinDistance:     -5,
		MaxDistance:     nan,
		FOVY:            nan,
		Near:            -1,
		Far:             nan,
		OrthoHeight:     -10,
		DragSensitivity: nan,
		ZoomSensitivity: inf,
		AutoRotateSpeed: nan,
	}
	vp.Interaction = gamewidget.SubViewport3DInteractionOrbit

	root := gamewidget.NewRoot(vp)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 160, Height: 80}})
	pw, ph := vp.PixelSize()
	// MaxRenderSize=64 clamps 160x80 while preserving 2:1 aspect -> 64x32.
	if pw != 64 || ph != 32 {
		t.Fatalf("clamped PixelSize = (%d, %d), want (64, 32)", pw, ph)
	}
	cam := vp.EffectiveCamera(2)
	vpMat := cam.ViewProj()
	for i, val := range vpMat {
		if math.IsNaN(float64(val)) || math.IsInf(float64(val), 0) {
			t.Fatalf("ViewProj[%d] is non-finite: %v", i, val)
		}
	}

	// Reset Orbit to finite values, then feed non-finite pointer, wheel, and gamepad inputs:
	// they must not panic or poison Orbit.
	vp.Orbit = gamewidget.DefaultSubViewport3DOrbit()
	vp.OnPointer(gamewidget.PointerEvent{Kind: gamewidget.PointerDown, Position: core.Point{X: core.Points(nan), Y: core.Points(inf)}})
	vp.OnWheel(core.WheelEvent{Delta: core.Point{Y: core.Points(nan)}})
	vp.HandleGamepadAxes(nan, inf, negInf, 16*time.Millisecond)
	if math.IsNaN(float64(vp.Orbit.Yaw)) || math.IsNaN(float64(vp.Orbit.Pitch)) || math.IsNaN(float64(vp.Orbit.Distance)) {
		t.Fatalf("non-finite input poisoned Orbit: %+v", vp.Orbit)
	}

	// Minimap camera helper with degenerate inputs stays valid and finite.
	mc := gamewidget.NewMinimapCamera(math3d.Vec3{X: nan}, -1, 0, nan)
	if mc.Projection.Kind != scene3d.ProjectionOrthographic {
		t.Fatalf("NewMinimapCamera kind = %v, want ProjectionOrthographic", mc.Projection.Kind)
	}
	for i, val := range mc.ViewProj() {
		if math.IsNaN(float64(val)) || math.IsInf(float64(val), 0) {
			t.Fatalf("minimap ViewProj[%d] non-finite: %v", i, val)
		}
	}
}

func TestSubViewport3DTurntableOrbitZoomAndNoInputLeakage(t *testing.T) {
	stub := &stubViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(stub)
	vp.Width = 200
	vp.Height = 200
	vp.Interaction = gamewidget.SubViewport3DInteractionOrbit
	vp.Orbit.Distance = 5
	vp.Orbit.MinDistance = 2
	vp.Orbit.MaxDistance = 10

	camChanges := 0
	vp.OnCameraChange = func(*scene3d.Camera) { camChanges++ }

	// Nest SubViewport3D inside a Scroll container AND inside a Tabs container with an adjacent button
	// to verify drag, wheel, and gamepad orbit/zoom NEVER leak to outer widgets!
	outerBtnClicks := 0
	outerBtn := &gamewidget.Button{
		Text:    "Outer",
		Width:   120,
		Height:  40,
		OnClick: func() { outerBtnClicks++ },
	}
	scroll := &gamewidget.Scroll{
		Width:    240,
		Height:   220,
		Vertical: true,
		Child: &gamewidget.VBox{
			Spacing: 8,
			Children: []gamewidget.Widget{
				vp,
				&gamewidget.Spacer{Height: 400},
				outerBtn,
			},
		},
	}
	tabChanges := 0
	tabs := &gamewidget.Tabs{
		Tabs: []gamewidget.Tab{
			{Text: "Inspect", Child: scroll},
			{Text: "Stats", Child: &gamewidget.Label{Text: "Stats"}},
		},
		OnChange: func(int) { tabChanges++ },
	}
	root := gamewidget.NewRoot(tabs)
	root.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 300}})

	vpBounds := vp.Bounds()
	start := core.Point{
		X: vpBounds.Origin.X + vpBounds.Size.Width/2,
		Y: vpBounds.Origin.Y + vpBounds.Size.Height/2,
	}

	// 1. Pointer drag inside SubViewport3D rotates yaw+pitch and does NOT scroll outer Scroll!
	if !root.OnPointerDown(start) {
		t.Fatal("OnPointerDown on interactive SubViewport3D should return true")
	}
	if root.Focused() != vp {
		t.Fatalf("Focused = %T, want *SubViewport3D", root.Focused())
	}
	initYaw, initPitch := vp.Orbit.Yaw, vp.Orbit.Pitch
	dragEnd := core.Point{X: start.X + 40, Y: start.Y - 30}
	if !root.OnPointerMove(dragEnd) {
		t.Fatal("OnPointerMove during viewport drag should return true")
	}
	if !root.OnPointerUp(dragEnd) {
		t.Fatal("OnPointerUp after viewport drag should return true")
	}
	if vp.Orbit.Yaw == initYaw || vp.Orbit.Pitch == initPitch {
		t.Fatalf("Orbit did not change after drag: yaw=%v pitch=%v", vp.Orbit.Yaw, vp.Orbit.Pitch)
	}
	if scroll.ScrollOffsetY() != 0 {
		t.Fatalf("pointer drag leaked into outer Scroll: OffsetY=%v, want 0", scroll.ScrollOffsetY())
	}

	// 2. Wheel zoom inside SubViewport3D adjusts distance and does NOT scroll outer Scroll!
	prevDist := vp.Orbit.Distance
	if !root.OnWheel(core.WheelEvent{Position: start, Delta: core.Point{Y: -120}}) {
		t.Fatal("OnWheel over SubViewport3D should return true")
	}
	if !(vp.Orbit.Distance < prevDist) {
		t.Fatalf("wheel zoom in should reduce Distance: before=%v after=%v", prevDist, vp.Orbit.Distance)
	}
	if scroll.ScrollOffsetY() != 0 {
		t.Fatalf("wheel event leaked into outer Scroll: OffsetY=%v, want 0", scroll.ScrollOffsetY())
	}

	// 3. Gamepad / SpatialNavigator orbit & LB/RB zoom do NOT move focus or switch outer Tabs!
	nav := gamewidget.NewSpatialNavigator(root)
	yawBeforeNav := vp.Orbit.Yaw
	pitchBeforeNav := vp.Orbit.Pitch
	distBeforeNav := vp.Orbit.Distance

	if !nav.HandleAction(gamewidget.NavRight) || !nav.HandleAction(gamewidget.NavUp) {
		t.Fatal("SpatialNavigator orbit actions should be consumed by focused SubViewport3D")
	}
	if root.Focused() != vp {
		t.Fatalf("NavRight/NavUp leaked focus away from SubViewport3D to %T", root.Focused())
	}
	if !(vp.Orbit.Yaw > yawBeforeNav) || !(vp.Orbit.Pitch > pitchBeforeNav) {
		t.Fatalf("gamepad orbit did not update yaw/pitch: yaw %v->%v pitch %v->%v", yawBeforeNav, vp.Orbit.Yaw, pitchBeforeNav, vp.Orbit.Pitch)
	}

	// Gamepad LB/RB zooms instead of switching outer Tabs!
	if !root.HandleGamepadButton(gamepad.ButtonRB) {
		t.Fatal("ButtonRB should be consumed by focused SubViewport3D zoom")
	}
	if !(vp.Orbit.Distance < distBeforeNav) {
		t.Fatalf("ButtonRB zoom in did not reduce distance: before=%v after=%v", distBeforeNav, vp.Orbit.Distance)
	}
	if tabChanges != 0 || tabs.Selected != 0 {
		t.Fatalf("ButtonRB leaked into outer Tabs: selected=%d changes=%d", tabs.Selected, tabChanges)
	}
	if outerBtnClicks != 0 {
		t.Fatalf("unexpected outer button clicks: %d", outerBtnClicks)
	}
	if camChanges == 0 {
		t.Fatal("expected OnCameraChange callbacks to fire")
	}

	// 4. Turntable mode keeps pitch fixed on vertical drag and lets NavUp/NavDown leave focus if desired.
	vp.Interaction = gamewidget.SubViewport3DInteractionTurntable
	fixedPitch := vp.Orbit.Pitch
	root.OnPointerDown(start)
	root.OnPointerMove(core.Point{X: start.X + 20, Y: start.Y + 50})
	root.OnPointerUp(core.Point{X: start.X + 20, Y: start.Y + 50})
	if vp.Orbit.Pitch != fixedPitch {
		t.Fatalf("turntable mode changed pitch from %v to %v", fixedPitch, vp.Orbit.Pitch)
	}

	// 5. Analog right-stick orbit + trigger zoom via HandleGamepadAxes.
	yawBeforeStick := vp.Orbit.Yaw
	if !vp.HandleGamepadAxes(0.75, 0.5, 0.5, 100*time.Millisecond) {
		t.Fatal("HandleGamepadAxes should report camera change")
	}
	if !(vp.Orbit.Yaw > yawBeforeStick) {
		t.Fatalf("analog stick did not rotate yaw: before=%v after=%v", yawBeforeStick, vp.Orbit.Yaw)
	}
}

func TestSubViewport3DMinimapPresetOrthographicTopDown(t *testing.T) {
	vp := gamewidget.NewSubViewport3D(nil)
	vp.UseMinimapPreset(math3d.Vec3{X: 12, Y: 0, Z: -8}, 40)
	vp.Orbit.Yaw = math.Pi / 2 // 90 deg heading rotation

	cam := vp.EffectiveCamera(1.5)
	if cam.Projection.Kind != scene3d.ProjectionOrthographic {
		t.Fatalf("minimap camera kind = %v, want Orthographic", cam.Projection.Kind)
	}
	if !almostEq32(cam.Projection.OrthoHeight, 40, 1e-3) {
		t.Fatalf("OrthoHeight = %v, want 40", cam.Projection.OrthoHeight)
	}
	if !almostEq32(cam.Projection.Aspect, 1.5, 1e-3) {
		t.Fatalf("Aspect = %v, want 1.5", cam.Projection.Aspect)
	}
	if cam.Pos.X != 12 || cam.Pos.Z != -8 || !(cam.Pos.Y > 0) {
		t.Fatalf("minimap camera position = %+v, want directly above (12, 0, -8)", cam.Pos)
	}

	// Orthographic zoom adjusts OrthoHeight instead of Distance.
	vp.Interaction = gamewidget.SubViewport3DInteractionTurntable
	vp.OnWheel(core.WheelEvent{Delta: core.Point{Y: -120}})
	if !(vp.Orbit.OrthoHeight < 40) {
		t.Fatalf("minimap wheel zoom in did not shrink OrthoHeight: %v", vp.Orbit.OrthoHeight)
	}
}

func TestSubViewport3DOverlayHostSyncSuspendZeroAllocAndFallback(t *testing.T) {
	gpuStub := &stubGPUViewport3DRenderer{}
	swOnlyStub := &stubViewport3DRenderer{}

	vpGPU := gamewidget.NewSubViewport3D(gpuStub)
	vpGPU.Width = 100
	vpGPU.Height = 50
	vpGPU.CornerRadius = 6
	vpGPU.TransparentBackground = true
	vpGPU.MSAA = 4
	vpGPU.Transform = gamewidget.Transform{
		X:        10,
		Y:        5,
		Rotation: 0.25,
		Alpha:    gamewidget.Float32(0.85),
	}

	vpSW := gamewidget.NewSubViewport3D(swOnlyStub)
	vpSW.Mode = gamewidget.SubViewport3DSoftware
	vpSW.Width = 60
	vpSW.Height = 60

	vpHidden := gamewidget.NewSubViewport3D(&stubGPUViewport3DRenderer{})
	vpHidden.Width = 80
	vpHidden.Height = 80
	vpHidden.Hidden = true

	root := gamewidget.NewRoot(&gamewidget.VBox{
		Spacing: 10,
		Children: []gamewidget.Widget{
			vpGPU,
			vpSW,
			vpHidden,
		},
	})
	// Virtual 320x180 inside 640x400 window with ScaleFit: scale=2, offsetY=20.
	vpScale := gamewidget.NewViewport(320, 180, gamewidget.ScaleFit)
	root.Viewport = &vpScale
	root.DevicePixelRatio = 2

	overlay := gamewidget.NewSubViewport3DOverlay(nil)
	overlay.TestID = "vp3d-overlay"
	root.SubViewport3DOverlay = overlay

	winBounds := core.Bounds{Size: core.Size{Width: 640, Height: 400}}
	root.Draw(core.NewDrawing(nil), winBounds)

	// 1. Only vpGPU should be synced to overlay; vpSW renders in software; vpHidden is excluded.
	regs := overlay.Regions()
	if len(regs) != 1 {
		t.Fatalf("overlay Regions count = %d, want 1 (%+v)", len(regs), regs)
	}
	reg := regs[0]
	if reg.Viewport != vpGPU {
		t.Fatal("overlay region viewport mismatch")
	}
	// Virtual (10, 5, 100, 50) * scale 2 + offset (0, 20) => window (20, 30, 200, 100).
	if !almostEq32(float32(reg.Bounds.Origin.X), 20, 1e-2) ||
		!almostEq32(float32(reg.Bounds.Origin.Y), 30, 1e-2) ||
		!almostEq32(float32(reg.Bounds.Size.Width), 200, 1e-2) ||
		!almostEq32(float32(reg.Bounds.Size.Height), 100, 1e-2) {
		t.Fatalf("synced window bounds = %+v, want (20, 30, 200, 100)", reg.Bounds)
	}
	// Physical pixels at DPR=2: 400x200.
	if reg.PixelWidth != 400 || reg.PixelHeight != 200 {
		t.Fatalf("synced pixel size = (%d, %d), want (400, 200)", reg.PixelWidth, reg.PixelHeight)
	}
	if !reg.TransparentBackground || reg.MSAA != 4 || !almostEq32(reg.CornerRadius, 12, 1e-2) || !almostEq32(reg.Opacity, 0.85, 1e-3) {
		t.Fatalf("synced region metadata mismatch: %+v", reg)
	}
	// vpGPU is in Auto mode with GPU overlay active -> must NOT have run software fallback!
	if gpuStub.callCount() != 0 {
		t.Fatalf("Auto+GPU overlay ran software RenderRGBA %d times, want 0", gpuStub.callCount())
	}
	// vpSW is explicitly Software -> MUST have run software RenderRGBA!
	if swOnlyStub.callCount() != 1 {
		t.Fatalf("Software mode RenderRGBA calls = %d, want 1", swOnlyStub.callCount())
	}

	// 2. Steady-state SyncSubViewports3D must allocate 0 bytes.
	allocs := testing.AllocsPerRun(50, func() {
		root.SyncSubViewports3D()
	})
	if allocs != 0 {
		t.Fatalf("steady-state SyncSubViewports3D allocs = %v, want 0", allocs)
	}

	// 3. Disabling overlay clears regions and triggers automatic software fallback for Auto mode!
	overlay.Disabled = true
	root.Draw(core.NewDrawing(nil), winBounds)
	if len(overlay.Regions()) != 0 {
		t.Fatalf("disabled overlay still has %d regions", len(overlay.Regions()))
	}
	if gpuStub.callCount() != 1 {
		t.Fatalf("Auto mode did not fall back to software when overlay disabled (calls=%d)", gpuStub.callCount())
	}

	// 4. Re-enable overlay and test native NSGo View mounting via nsgotest.
	overlay.Disabled = false
	var mountedOv *gamewidget.SubViewport3DOverlay
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mountedOv = gamewidget.NewSubViewport3DOverlay(cx)
		mountedOv.TestID = "mounted-vp3d-overlay"
		root.SubViewport3DOverlay = mountedOv
		root.Draw(core.NewDrawing(nil), winBounds)
		return mountedOv.Node(cx)
	}, nsgotest.Size(640, 400))

	ovNode := app.Find("id:mounted-vp3d-overlay")
	if ovNode.Props.PointerEvents != core.PointerEventsNone {
		t.Fatalf("overlay PointerEvents = %v, want PointerEventsNone", ovNode.Props.PointerEvents)
	}
	if len(ovNode.Children) != 1 {
		t.Fatalf("overlay mounted children = %d, want 1", len(ovNode.Children))
	}
	// Hiding vpGPU removes its mounted view from the overlay on next Draw.
	vpGPU.Hidden = true
	root.Draw(core.NewDrawing(nil), winBounds)
	if len(mountedOv.Regions()) != 0 {
		t.Fatalf("hidden vpGPU still in overlay regions: %d", len(mountedOv.Regions()))
	}
	if !vpGPU.Suspended() {
		t.Fatal("hidden vpGPU should be suspended")
	}

	// 5. Explicit SubViewport3DGPU mode never invokes software renderer even if overlay is disabled.
	vpGPU.Hidden = false
	vpGPU.Mode = gamewidget.SubViewport3DGPU
	mountedOv.Disabled = true
	before := gpuStub.callCount()
	root.Draw(core.NewDrawing(nil), winBounds)
	if gpuStub.callCount() != before {
		t.Fatalf("SubViewport3DGPU invoked software RenderRGBA (calls %d -> %d)", before, gpuStub.callCount())
	}
}

func TestScreenViewport3DValidationRoundTripOverridesAndBuild(t *testing.T) {
	validYAML := `version: 1
name: hero_screen
designWidth: 640
designHeight: 360
nodes:
  - id: hero_view
    type: viewport3d
    anchor: center
    width: 240
    height: 240
    focusOrder: 1
    cornerRadius: 8
    scene: scenes/hero.scene.yaml
    camera:
      preset: turntable
      target: [0, 1, 0]
      distance: 4
      minDistance: 1.5
      maxDistance: 10
      yaw: 0.5
      pitch: 0.25
      fov: 50
      near: 0.1
      far: 200
      autoRotateSpeed: 0.4
    renderMode: software
    updateMode: on_demand
    refreshRate: 30
    interaction: orbit
    transparentBackground: true
    msaa: 4
`
	doc, err := gamewidget.ParseScreen([]byte(validYAML))
	if err != nil {
		t.Fatalf("ParseScreen valid viewport3d failed: %v", err)
	}
	enc1, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen failed: %v", err)
	}
	doc2, err := gamewidget.ParseScreen(enc1)
	if err != nil {
		t.Fatalf("ParseScreen round-trip failed: %v", err)
	}
	enc2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("EncodeScreen second pass failed: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("EncodeScreen not deterministic:\n--- first ---\n%s\n--- second ---\n%s", enc1, enc2)
	}

	// BuildScreen with Viewports3D resolver attaches renderer and applies all properties.
	stub := &stubViewport3DRenderer{}
	var seenScene string
	built, err := gamewidget.BuildScreen(doc2, gamewidget.ScreenBuildOptions{
		Viewports3D: func(node gamewidget.ScreenNodeDoc) (gamewidget.SubViewport3DRenderer, error) {
			seenScene = node.Scene
			return stub, nil
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen failed: %v", err)
	}
	if seenScene != "scenes/hero.scene.yaml" {
		t.Fatalf("Viewports3D saw scene %q, want scenes/hero.scene.yaml", seenScene)
	}
	vp, ok := built.Widget("hero_view").(*gamewidget.SubViewport3D)
	if !ok {
		t.Fatalf("hero_view widget = %T, want *SubViewport3D", built.Widget("hero_view"))
	}
	if vp.Mode != gamewidget.SubViewport3DSoftware ||
		vp.UpdateMode != gamewidget.SubViewport3DUpdateOnDemand ||
		vp.Interaction != gamewidget.SubViewport3DInteractionOrbit ||
		vp.Preset != gamewidget.SubViewport3DPresetTurntable ||
		!vp.TransparentBackground ||
		vp.MSAA != 4 ||
		vp.RefreshRate != 30 ||
		vp.CornerRadius != 8 ||
		vp.FocusOrder != 1 {
		t.Fatalf("built SubViewport3D fields mismatch: %+v", vp)
	}

	// BuildScreen propagates Viewports3D loader errors cleanly.
	if _, err := gamewidget.BuildScreen(doc2, gamewidget.ScreenBuildOptions{
		Viewports3D: func(gamewidget.ScreenNodeDoc) (gamewidget.SubViewport3DRenderer, error) {
			return nil, errors.New("missing model")
		},
	}); err == nil {
		t.Fatal("BuildScreen should return error when Viewports3D fails")
	}

	// v2 fragment overrides on viewport3d node.
	fsys := fstest.MapFS{
		"screens/part.screen.yaml": &fstest.MapFile{Data: []byte(`version: 2
designWidth: 200
designHeight: 200
nodes:
  - id: preview
    type: viewport3d
    width: 180
    height: 180
    scene: scenes/default.scene.yaml
    interaction: turntable
`)},
		"screens/main.screen.yaml": &fstest.MapFile{Data: []byte(`version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: card
    screen: screens/part.screen.yaml
    overrides:
      preview:
        scene: scenes/sword.scene.yaml
        interaction: orbit
        transparentBackground: true
        msaa: 4
        camera:
          preset: minimap
          orthoHeight: 24
`)},
	}
	mainDoc, err := gamewidget.LoadScreenFS(fsys, "screens/main.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS v2 override failed: %v", err)
	}
	resolved, err := gamewidget.ResolveScreen(mainDoc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen v2 override failed: %v", err)
	}
	builtV2, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen v2 failed: %v", err)
	}
	v2VP := builtV2.Widget("card/preview").(*gamewidget.SubViewport3D)
	if v2VP.ScenePath != "scenes/sword.scene.yaml" ||
		v2VP.Interaction != gamewidget.SubViewport3DInteractionOrbit ||
		v2VP.Preset != gamewidget.SubViewport3DPresetMinimap ||
		!v2VP.TransparentBackground ||
		v2VP.MSAA != 4 ||
		v2VP.Orbit.OrthoHeight != 24 ||
		v2VP.Orbit.Distance != 24 {
		t.Fatalf("v2 override SubViewport3D mismatch: %+v", v2VP)
	}

	// Negative validation cases: unknown fields, wrong node types, invalid enums/ranges.
	invalidCases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown_field",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    unknownKey: true\n",
			want: "unknownKey",
		},
		{
			name: "scene_on_label",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: l\n    type: label\n    textKey: k\n    scene: scenes/a.scene.yaml\n",
			want: "scene",
		},
		{
			name: "invalid_msaa",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    msaa: 3\n",
			want: "msaa",
		},
		{
			name: "invalid_renderMode",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    renderMode: vulkan\n",
			want: "renderMode",
		},
		{
			name: "invalid_interaction",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    interaction: fly\n",
			want: "interaction",
		},
		{
			name: "invalid_camera_fov_zero",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      fov: 0\n",
			want: "fov",
		},
		{
			name: "invalid_camera_near_ge_far",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      near: 10\n      far: 5\n",
			want: "far",
		},
		{
			name: "invalid_camera_min_gt_max",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      minDistance: 8\n      maxDistance: 4\n",
			want: "maxDistance",
		},
		{
			name: "negative_refreshRate",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    refreshRate: -10\n",
			want: "refreshRate",
		},
		{
			name: "invalid_scene_path",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    scene: ../escape.scene.yaml\n",
			want: "scene",
		},
		{
			name: "unknown_field_in_camera",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      bogusCamField: 1\n",
			want: "bogusCamField",
		},
		{
			name: "unknown_field_in_override_camera",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: card\n    screen: screens/part.screen.yaml\n    overrides:\n      preview:\n        camera:\n          bogusOverrideCam: 2\n",
			want: "bogusOverrideCam",
		},
		{
			name: "camera_target_too_short",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      target: [1, 2]\n",
			want: "want 3 elements",
		},
		{
			name: "camera_target_too_long",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      target: [1, 2, 3, 4]\n",
			want: "want 3 elements",
		},
		{
			name: "camera_distance_subnormal_underflow",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      distance: 1e-46\n",
			want: "distance",
		},
		{
			name: "camera_distance_float64_underflow",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: v\n    type: viewport3d\n    camera:\n      distance: 1e-400\n",
			want: "distance",
		},
		{
			name: "override_empty_renderMode",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: card\n    screen: screens/part.screen.yaml\n    overrides:\n      preview:\n        renderMode: \"\"\n",
			want: "renderMode",
		},
		{
			name: "override_empty_updateMode",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: card\n    screen: screens/part.screen.yaml\n    overrides:\n      preview:\n        updateMode: \"\"\n",
			want: "updateMode",
		},
		{
			name: "override_empty_interaction",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: card\n    screen: screens/part.screen.yaml\n    overrides:\n      preview:\n        interaction: \"\"\n",
			want: "interaction",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := gamewidget.ParseScreen([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error for %s = %q, want substring %q", tc.name, err.Error(), tc.want)
			}
		})
	}

	// Authored distance > default MaxDistance (50) and orthoHeight > default MaxOrthoHeight (500)
	// must NOT be silently clamped when bounds are omitted.
	wideDistDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: far_view
    type: viewport3d
    width: 100
    height: 100
    camera:
      distance: 120
      orthoHeight: 800
`))
	if err != nil {
		t.Fatalf("ParseScreen wide distance/orthoHeight failed: %v", err)
	}
	builtWide, err := gamewidget.BuildScreen(wideDistDoc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen wide distance/orthoHeight failed: %v", err)
	}
	wideVP := builtWide.Widget("far_view").(*gamewidget.SubViewport3D)
	if wideVP.Orbit.Distance != 120 {
		t.Fatalf("authored Distance = %v, want 120 (must not clamp to default MaxDistance)", wideVP.Orbit.Distance)
	}
	if wideVP.Orbit.OrthoHeight != 800 {
		t.Fatalf("authored OrthoHeight = %v, want 800 (must not clamp to default MaxOrthoHeight)", wideVP.Orbit.OrthoHeight)
	}
	if cam := wideVP.EffectiveCamera(1); !(cam.Pos.Len() >= 110) {
		t.Fatalf("EffectiveCamera distance = %v, want ~120", cam.Pos.Len())
	}
}

func TestSubViewport3DMSAANormalizationRemountCloseAndSampleLimiter(t *testing.T) {
	// 1. MSAA=2 normalizes to 4 in software mode; SubViewport3D.Close releases renderer & GPU resources.
	swStub := &stubGPUViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(swStub)
	vp.Mode = gamewidget.SubViewport3DSoftware
	vp.MSAA = 2
	vp.Width = 64
	vp.Height = 64
	root := gamewidget.NewRoot(vp)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	if got := swStub.config().MSAA; got != 4 {
		t.Fatalf("MSAA=2 software config MSAA = %d, want 4", got)
	}

	// 2. SubViewport3DSampleLimiter clamps MSAA=4 down to 1 (e.g. SSR/fog/DOF scenes).
	limitedStub := &stubGPUViewport3DRenderer{sampleLimit: 1}
	vp.SetRenderer(limitedStub)
	vp.MSAA = 4
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	if got := limitedStub.config().MSAA; got != 1 {
		t.Fatalf("sample-limited MSAA = %d, want 1", got)
	}

	// 3. SubViewport3D.Close closes both software and GPU paths on its active renderer.
	vp.Close()
	closed, gpuClosed := limitedStub.isClosed()
	if !closed || !gpuClosed {
		t.Fatalf("after Close(): closed=%v gpuClosed=%v, want true, true", closed, gpuClosed)
	}

	// 4. Runtime MSAA change remounts gpu.View with updated sample count, and SetRenderer closes old GPU renderer.
	firstGR := &stubGPUViewport3DRenderer{}
	secondGR := &stubGPUViewport3DRenderer{}
	gpuVP := gamewidget.NewSubViewport3D(firstGR)
	gpuVP.Mode = gamewidget.SubViewport3DAuto
	gpuVP.Width = 80
	gpuVP.Height = 60
	gpuVP.MSAA = 1
	gpuRoot := gamewidget.NewRoot(gpuVP)
	winBounds := core.Bounds{Size: core.Size{Width: 160, Height: 120}}

	var ov *gamewidget.SubViewport3DOverlay
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ov = gamewidget.NewSubViewport3DOverlay(cx)
		ov.TestID = "msaa-remount-overlay"
		gpuRoot.SubViewport3DOverlay = ov
		gpuRoot.Draw(core.NewDrawing(nil), winBounds)
		return ov.Node(cx)
	}, nsgotest.Size(160, 120))

	if regs := ov.Regions(); len(regs) != 1 || regs[0].MSAA != 1 {
		t.Fatalf("initial GPU overlay regions = %+v, want 1 region with MSAA=1", regs)
	}
	// Trigger MSAA change from 1 -> 2 (promoted to 4): overlay remounts and closes previous GPU resources.
	gpuVP.MSAA = 2
	gpuRoot.Draw(core.NewDrawing(nil), winBounds)
	if regs := ov.Regions(); len(regs) != 1 || regs[0].MSAA != 4 {
		t.Fatalf("after MSAA=2 GPU overlay regions = %+v, want 1 region with MSAA=4", regs)
	}
	// Swap renderer while mounted; next draw / unmount closes firstGR's GPU state without data races.
	gpuVP.SetRenderer(secondGR)
	gpuRoot.Draw(core.NewDrawing(nil), winBounds)
	app.Find("id:msaa-remount-overlay")
	_, firstGPUClosed := firstGR.isClosed()
	if !firstGPUClosed {
		t.Fatal("expected first GPU renderer to have CloseGPU called on remount/swap")
	}
}

func TestSubViewport3DDragCancellationNeverSticks(t *testing.T) {
	newScene := func() (*gamewidget.Root, *gamewidget.SubViewport3D, core.Point) {
		vp := gamewidget.NewSubViewport3D(&stubViewport3DRenderer{})
		vp.Width = 120
		vp.Height = 120
		vp.Interaction = gamewidget.SubViewport3DInteractionOrbit
		vp.Orbit.DragSensitivity = 0.05
		root := gamewidget.NewRoot(vp)
		root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})
		b := vp.Bounds()
		center := core.Point{X: b.Origin.X + b.Size.Width/2, Y: b.Origin.Y + b.Size.Height/2}
		return root, vp, center
	}

	t.Run("hide_mid_drag", func(t *testing.T) {
		root, vp, c := newScene()
		root.OnPointerDown(c)
		vp.Hidden = true
		root.OnPointerMove(core.Point{X: c.X + 20, Y: c.Y})
		vp.Hidden = false
		yaw := vp.Orbit.Yaw
		root.OnPointerMove(core.Point{X: c.X + 40, Y: c.Y})
		if vp.Orbit.Yaw != yaw {
			t.Fatalf("drag stuck after hide/unhide: yaw changed %v -> %v", yaw, vp.Orbit.Yaw)
		}
	})

	t.Run("disable_mid_drag", func(t *testing.T) {
		root, vp, c := newScene()
		root.OnPointerDown(c)
		vp.Disabled = true
		root.OnPointerUp(core.Point{X: c.X + 10, Y: c.Y})
		vp.Disabled = false
		yaw := vp.Orbit.Yaw
		root.OnPointerMove(core.Point{X: c.X + 40, Y: c.Y})
		if vp.Orbit.Yaw != yaw {
			t.Fatalf("drag stuck after disable+up+reenable: yaw changed %v -> %v", yaw, vp.Orbit.Yaw)
		}
	})

	t.Run("clear_interaction_mid_drag", func(t *testing.T) {
		root, vp, c := newScene()
		root.OnPointerDown(c)
		vp.Interaction = gamewidget.SubViewport3DInteractionNone
		root.OnPointerUp(core.Point{X: c.X + 10, Y: c.Y})
		vp.Interaction = gamewidget.SubViewport3DInteractionOrbit
		yaw := vp.Orbit.Yaw
		root.OnPointerMove(core.Point{X: c.X + 40, Y: c.Y})
		if vp.Orbit.Yaw != yaw {
			t.Fatalf("drag stuck after clearing Interaction: yaw changed %v -> %v", yaw, vp.Orbit.Yaw)
		}
	})

	t.Run("pointer_up_outside_bounds", func(t *testing.T) {
		root, vp, c := newScene()
		root.OnPointerDown(c)
		root.OnPointerMove(core.Point{X: 190, Y: 190})
		root.OnPointerUp(core.Point{X: 190, Y: 190})
		yaw := vp.Orbit.Yaw
		root.OnPointerMove(core.Point{X: c.X + 30, Y: c.Y})
		if vp.Orbit.Yaw != yaw {
			t.Fatalf("drag stuck after pointer-up outside bounds: yaw changed %v -> %v", yaw, vp.Orbit.Yaw)
		}
	})

	t.Run("drag_and_drop_finishes_mid_drag", func(t *testing.T) {
		vp := gamewidget.NewSubViewport3D(&stubViewport3DRenderer{})
		vp.Width = 100
		vp.Height = 100
		vp.Interaction = gamewidget.SubViewport3DInteractionOrbit
		vp.Orbit.DragSensitivity = 0.05
		vp.Drag = &gamewidget.DragSource{Data: "item", Slop: 4}
		drop := &gamewidget.Panel{
			Width:  100,
			Height: 100,
			Drop: &gamewidget.DropTarget{
				Accept: func(any) bool { return true },
				OnDrop: func(any) {},
			},
		}
		root := gamewidget.NewRoot(&gamewidget.HBox{Children: []gamewidget.Widget{vp, drop}})
		root.Layout(core.Bounds{Size: core.Size{Width: 220, Height: 120}})
		vpC := core.Point{X: 50, Y: 50}
		dropC := core.Point{X: 150, Y: 50}
		root.OnPointerDown(vpC)
		root.OnPointerMove(dropC)
		root.OnPointerUp(dropC)
		yaw := vp.Orbit.Yaw
		root.OnPointerMove(core.Point{X: 75, Y: 50})
		if vp.Orbit.Yaw != yaw {
			t.Fatalf("drag stuck after drag-and-drop up: yaw changed %v -> %v", yaw, vp.Orbit.Yaw)
		}
	})
}

func TestSubViewport3DLayersUpdateAndPointerDragRouting(t *testing.T) {
	stub := &stubViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(stub)
	vp.Width = 140
	vp.Height = 140
	vp.UpdateMode = gamewidget.SubViewport3DUpdateAlways
	vp.RefreshRate = 10 // 100ms period
	vp.Interaction = gamewidget.SubViewport3DInteractionOrbit
	vp.Orbit.AutoRotateSpeed = 1.0
	vp.Orbit.DragSensitivity = 0.05

	baseRoot := gamewidget.NewRoot(vp)
	layers := gamewidget.NewLayers(baseRoot)

	// Push a non-modal HUD overlay layer above the base layer.
	toast := &gamewidget.Label{Text: "HUD", Width: 60, Height: 20}
	layers.Push(gamewidget.NewRoot(toast), gamewidget.LayerOptions{Modal: false})

	bounds := core.Bounds{Size: core.Size{Width: 200, Height: 200}}
	layers.Draw(core.NewDrawing(nil), bounds)
	if stub.callCount() != 1 {
		t.Fatalf("initial Layers.Draw calls = %d, want 1", stub.callCount())
	}

	// Layers.Update(dt) must advance AutoRotateSpeed and RefreshRate!
	yawBefore := vp.Orbit.Yaw
	layers.Update(120 * time.Millisecond)
	if !(vp.Orbit.Yaw > yawBefore) {
		t.Fatalf("Layers.Update did not advance AutoRotateSpeed: yaw %v -> %v", yawBefore, vp.Orbit.Yaw)
	}
	layers.Draw(core.NewDrawing(nil), bounds)
	if stub.callCount() != 2 {
		t.Fatalf("Layers.Update did not trigger RefreshRate redraw: calls=%d, want 2", stub.callCount())
	}

	// Pointer drag started on vp in base layer must continue routing via Layers even over top non-modal layer.
	start := core.Point{X: 70, Y: 70}
	if !layers.OnPointerDown(start) {
		t.Fatal("Layers.OnPointerDown on SubViewport3D should return true")
	}
	yawDragStart := vp.Orbit.Yaw
	if !layers.OnPointerMove(core.Point{X: 10, Y: 10}) {
		t.Fatal("Layers.OnPointerMove during captured viewport drag should return true")
	}
	if vp.Orbit.Yaw == yawDragStart {
		t.Fatal("Layers.OnPointerMove did not rotate captured SubViewport3D")
	}
	if !layers.OnPointerUp(core.Point{X: 10, Y: 10}) {
		t.Fatal("Layers.OnPointerUp after captured viewport drag should return true")
	}
	// After release, moving pointer must no longer rotate vp.
	yawAfterUp := vp.Orbit.Yaw
	layers.OnPointerMove(core.Point{X: 90, Y: 90})
	if vp.Orbit.Yaw != yawAfterUp {
		t.Fatalf("Layers drag stuck after OnPointerUp: yaw %v -> %v", yawAfterUp, vp.Orbit.Yaw)
	}
}

func TestSubViewport3DOverlayPartialClipNilRendererAndNoGPUFallback(t *testing.T) {
	// 1. SubViewport3DAuto with Renderer == nil must NOT emit an empty native GPU overlay region.
	nilVP := gamewidget.NewSubViewport3D(nil)
	nilVP.Width = 100
	nilVP.Height = 100
	nilRoot := gamewidget.NewRoot(nilVP)
	nilOv := gamewidget.NewSubViewport3DOverlay(nil)
	nilRoot.SubViewport3DOverlay = nilOv
	nilRoot.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 160, Height: 160}})
	if got := len(nilOv.Regions()); got != 0 {
		t.Fatalf("Auto mode with nil Renderer emitted %d overlay regions, want 0", got)
	}

	// 2. Partial clipping inside Scroll emits HasClip == true with intersected Clip rect < Bounds.
	gpuStub := &stubGPUViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(gpuStub)
	vp.Width = 100
	vp.Height = 100
	scroll := &gamewidget.Scroll{
		Width:    100,
		Height:   80,
		Vertical: true,
		Child: &gamewidget.VBox{
			Children: []gamewidget.Widget{
				&gamewidget.Spacer{Height: 40},
				vp,
			},
		},
	}
	clipRoot := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{scroll}})
	clipOv := gamewidget.NewSubViewport3DOverlay(nil)
	clipRoot.SubViewport3DOverlay = clipOv
	clipRoot.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 120, Height: 120}})
	regs := clipOv.Regions()
	if len(regs) != 1 {
		t.Fatalf("partially clipped overlay regions = %d, want 1", len(regs))
	}
	if !regs[0].HasClip {
		t.Fatal("expected HasClip == true for partially clipped SubViewport3D")
	}
	if !(regs[0].Clip.Size.Height < regs[0].Bounds.Size.Height) {
		t.Fatalf("expected Clip height (%v) < Bounds height (%v)", regs[0].Clip.Size.Height, regs[0].Bounds.Size.Height)
	}
	if !almostEq32(float32(regs[0].Clip.Origin.Y), 0, 1e-2) || !almostEq32(float32(regs[0].Clip.Size.Height), 80, 1e-2) {
		t.Fatalf("unexpected partial Clip rect = %+v, want Y=0 H=80", regs[0].Clip)
	}
	if !almostEq32(float32(regs[0].Bounds.Origin.Y), 40, 1e-2) || !almostEq32(float32(regs[0].Bounds.Size.Height), 100, 1e-2) {
		t.Fatalf("unexpected unclipped Bounds rect = %+v, want Y=40 H=100", regs[0].Bounds)
	}

	// 3. Under nsgotest.NoGPU(), gpu.View reports gpu.ErrUnsupported:
	//    - Auto mode falls back to software cleanly and unmounts from GPU overlay.
	//    - Explicit SubViewport3DGPU mode records gpu.ErrUnsupported in LastError without calling software.
	fbStub := &stubGPUViewport3DRenderer{}
	fbVP := gamewidget.NewSubViewport3D(fbStub)
	fbVP.Mode = gamewidget.SubViewport3DAuto
	fbVP.Width = 80
	fbVP.Height = 60
	strictStub := &stubGPUViewport3DRenderer{}
	strictVP := gamewidget.NewSubViewport3D(strictStub)
	strictVP.Mode = gamewidget.SubViewport3DGPU
	strictVP.Width = 80
	strictVP.Height = 60
	fbRoot := gamewidget.NewRoot(&gamewidget.HBox{Children: []gamewidget.Widget{fbVP, strictVP}})
	winBounds := core.Bounds{Size: core.Size{Width: 160, Height: 100}}

	var noGPUOv *gamewidget.SubViewport3DOverlay
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		noGPUOv = gamewidget.NewSubViewport3DOverlay(cx)
		fbRoot.SubViewport3DOverlay = noGPUOv
		fbRoot.Draw(core.NewDrawing(nil), winBounds)
		return noGPUOv.Node(cx)
	}, nsgotest.Size(160, 100), nsgotest.NoGPU())

	if fbVP.GPUActive() {
		t.Fatal("Auto viewport should not report GPUActive after gpu.ErrUnsupported")
	}
	if !errors.Is(strictVP.LastError(), gpu.ErrUnsupported) {
		t.Fatalf("explicit SubViewport3DGPU NoGPU LastError = %v, want gpu.ErrUnsupported", strictVP.LastError())
	}
	// Next Draw should automatically fall back fbVP to software and leave strictVP without software calls.
	fbRoot.Draw(core.NewDrawing(nil), winBounds)
	if fbStub.callCount() != 1 {
		t.Fatalf("NoGPU software fallback RenderRGBA calls = %d, want 1", fbStub.callCount())
	}
	if strictStub.callCount() != 0 {
		t.Fatalf("explicit SubViewport3DGPU called software RenderRGBA %d times, want 0", strictStub.callCount())
	}
	for _, r := range noGPUOv.Regions() {
		if r.Viewport == fbVP {
			t.Fatal("Auto viewport should have unmounted from GPU overlay after gpu.ErrUnsupported")
		}
	}
}

func TestSubViewport3DInteractionNoneAndContinuousWheelZoom(t *testing.T) {
	// 1. SubViewport3DInteractionNone does not steal focus, nav, or wheel events from outer Scroll.
	vpNone := gamewidget.NewSubViewport3D(&stubViewport3DRenderer{})
	vpNone.Width = 120
	vpNone.Height = 120
	vpNone.Interaction = gamewidget.SubViewport3DInteractionNone
	scroll := &gamewidget.Scroll{
		Width:    140,
		Height:   120,
		Vertical: true,
		Child: &gamewidget.VBox{
			Children: []gamewidget.Widget{
				vpNone,
				&gamewidget.Spacer{Height: 300},
			},
		},
	}
	root := gamewidget.NewRoot(scroll)
	root.Layout(core.Bounds{Size: core.Size{Width: 160, Height: 160}})
	root.SetFocus(vpNone)
	if root.Focused() == vpNone {
		t.Fatal("SubViewport3DInteractionNone should not accept focus")
	}
	if vpNone.OnNav(gamewidget.NavRight) {
		t.Fatal("SubViewport3DInteractionNone should not consume OnNav")
	}
	if !root.OnWheel(core.WheelEvent{Position: core.Point{X: 40, Y: 40}, Delta: core.Point{Y: -60}}) {
		t.Fatal("OnWheel over non-interactive SubViewport3D should fall through to outer Scroll")
	}
	if !(scroll.ScrollOffsetY() > 0) {
		t.Fatalf("outer Scroll did not receive wheel event: OffsetY=%v", scroll.ScrollOffsetY())
	}

	// 2. Continuous wheel zoom scaling has no discontinuity jump around |Delta.Y| == 12.
	zoomDelta := func(dy float32) float32 {
		vp := gamewidget.NewSubViewport3D(nil)
		vp.Interaction = gamewidget.SubViewport3DInteractionOrbit
		vp.Orbit.Distance = 5
		vp.Orbit.MinDistance = 1
		vp.Orbit.MaxDistance = 20
		vp.OnWheel(core.WheelEvent{Delta: core.Point{Y: core.Points(dy)}})
		return 5 - vp.Orbit.Distance
	}
	d10, d12, d14 := zoomDelta(-10), zoomDelta(-12), zoomDelta(-14)
	if !(d10 > 0 && d10 < d12 && d12 < d14) {
		t.Fatalf("wheel zoom deltas not strictly monotonic across 10/12/14: d10=%v d12=%v d14=%v", d10, d12, d14)
	}
	// Ratio between 12 and 10 must be close to 1.2, nowhere near a 20x discontinuity.
	if ratio := d12 / d10; !(ratio >= 1.1) || !(ratio <= 1.35) {
		t.Fatalf("wheel zoom discontinuity at |Delta.Y|=12: d12/d10 = %v, want ~1.2", ratio)
	}
}

func TestSubViewport3DPitchBoundsAndUpdateOverflow(t *testing.T) {
	// 1. Out-of-range pitch bounds [pi/2, 2.0] and [-2.0, -pi/2] must clamp safely inside +/-84.8 deg.
	for _, pair := range [][2]float32{
		{math.Pi / 2, 2.0},
		{-2.0, -math.Pi / 2},
		{2.0, math.Pi / 2},
	} {
		vp := gamewidget.NewSubViewport3D(nil)
		vp.Orbit.MinPitch = pair[0]
		vp.Orbit.MaxPitch = pair[1]
		vp.Orbit.Pitch = pair[0]
		cam := vp.EffectiveCamera(1)
		// Camera eye must not sit directly on the +/-Y pole (would cause gimbal singularity).
		horiz := math.Hypot(float64(cam.Pos.X), float64(cam.Pos.Z))
		if !(horiz >= 0.05) {
			t.Fatalf("pitch bounds %v collapsed to gimbal pole: pos=%+v", pair, cam.Pos)
		}
		for i, v := range cam.ViewProj() {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("pitch bounds %v produced non-finite ViewProj[%d]=%v", pair, i, v)
			}
		}
	}

	// 2. Huge dt and tiny RefreshRate must never overflow int64 time.Duration or panic.
	vpTiny := gamewidget.NewSubViewport3D(&stubViewport3DRenderer{})
	vpTiny.UpdateMode = gamewidget.SubViewport3DUpdateAlways
	vpTiny.RefreshRate = 1e-30
	_ = vpTiny.Update(time.Duration(math.MaxInt64 / 2))

	stub := &stubViewport3DRenderer{}
	vpHuge := gamewidget.NewSubViewport3D(stub)
	vpHuge.Width = 40
	vpHuge.Height = 40
	vpHuge.UpdateMode = gamewidget.SubViewport3DUpdateAlways
	vpHuge.RefreshRate = 10
	root := gamewidget.NewRoot(vpHuge)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 40, Height: 40}})
	if !vpHuge.Update(time.Duration(math.MaxInt64 / 2)) {
		t.Fatal("huge dt with RefreshRate=10 should mark refresh due")
	}
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 40, Height: 40}})
	if stub.callCount() != 2 {
		t.Fatalf("huge dt RefreshRate redraw calls = %d, want 2", stub.callCount())
	}
}

func TestSubViewport3DMinimapPresetAltitudeClearsTallGeometry(t *testing.T) {
	vp := gamewidget.NewSubViewport3D(nil)
	vp.UseMinimapPreset(math3d.Vec3{}, 64)
	if cam := vp.EffectiveCamera(1); !almostEq32(cam.Pos.Y, 64, 1e-3) {
		t.Fatalf("minimap altitude after NewSubViewport3D = %v, want max(20, orthoHeight) = 64", cam.Pos.Y)
	}

	small := gamewidget.NewSubViewport3D(nil)
	small.UseMinimapPreset(math3d.Vec3{Y: 5}, 8)
	if cam := small.EffectiveCamera(1); !almostEq32(cam.Pos.Y, 25, 1e-3) {
		t.Fatalf("minimap altitude for orthoHeight 8 = %v, want target.Y + 20 = 25", cam.Pos.Y)
	}

	// An altitude chosen before the preset is kept.
	chosen := gamewidget.NewSubViewport3D(nil)
	chosen.Orbit.Distance = 120
	chosen.UseMinimapPreset(math3d.Vec3{}, 40)
	if chosen.Orbit.Distance != 120 {
		t.Fatalf("UseMinimapPreset replaced an explicit altitude: %v", chosen.Orbit.Distance)
	}

	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: map\n    type: viewport3d\n    width: 100\n    height: 100\n    camera:\n      preset: minimap\n"))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	if d := built.Widget("map").(*gamewidget.SubViewport3D).Orbit.Distance; d != 20 {
		t.Fatalf("screen minimap without distance has altitude %v, want 20", d)
	}
}

func TestSubViewport3DScenePresetUsesRendererCamera(t *testing.T) {
	stub := &stubViewport3DRenderer{}
	vp := gamewidget.NewSubViewport3D(stub)
	vp.Width = 64
	vp.Height = 64
	vp.Mode = gamewidget.SubViewport3DSoftware
	vp.Preset = gamewidget.SubViewport3DPresetScene
	vp.Interaction = gamewidget.SubViewport3DInteractionOrbit

	root := gamewidget.NewRoot(vp)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	if stub.callCount() != 1 {
		t.Fatalf("render calls = %d, want 1", stub.callCount())
	}
	if cam := stub.config().Camera; cam != nil {
		t.Fatalf("scene preset passed camera %+v, want nil so the renderer uses the scene camera", cam)
	}
	if vp.OnWheel(core.WheelEvent{Delta: core.Point{Y: -120}}) {
		t.Fatal("scene preset should not consume wheel zoom")
	}

	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: hero\n    type: viewport3d\n    width: 100\n    height: 100\n    camera:\n      preset: scene\n"))
	if err != nil {
		t.Fatalf("ParseScreen preset scene: %v", err)
	}
	enc, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen: %v", err)
	}
	if !strings.Contains(string(enc), "preset: scene") {
		t.Fatalf("preset scene did not round-trip:\n%s", enc)
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	if p := built.Widget("hero").(*gamewidget.SubViewport3D).Preset; p != gamewidget.SubViewport3DPresetScene {
		t.Fatalf("built preset = %v, want scene", p)
	}
}

func TestSubViewport3DGPUSurfaceLeavesOverlayWhenCovered(t *testing.T) {
	t.Run("root on-screen keyboard", func(t *testing.T) {
		gpuStub := &stubGPUViewport3DRenderer{}
		vp := gamewidget.NewSubViewport3D(gpuStub)
		vp.Width = 100
		vp.Height = 60
		field := &gamewidget.TextField{Width: 100, Height: 30}
		root := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{vp, field}})
		root.SubViewport3DOverlay = gamewidget.NewSubViewport3DOverlay(nil)
		bounds := core.Bounds{Size: core.Size{Width: 320, Height: 240}}
		root.Layout(bounds)

		root.Draw(core.NewDrawing(nil), bounds)
		if n := len(root.SubViewport3DRegions()); n != 1 {
			t.Fatalf("regions before keyboard = %d, want 1", n)
		}
		if gpuStub.callCount() != 0 {
			t.Fatalf("Auto viewport rendered in software while its GPU surface was free: %d", gpuStub.callCount())
		}

		root.OpenOnScreenKeyboard(field)
		if n := len(root.SubViewport3DRegions()); n != 0 {
			t.Fatalf("regions with on-screen keyboard open = %d, want 0", n)
		}
		root.Draw(core.NewDrawing(nil), bounds)
		if gpuStub.callCount() != 1 {
			t.Fatalf("covered Auto viewport software renders = %d, want 1", gpuStub.callCount())
		}

		root.OnScreenKeyboard.Close(false)
		if n := len(root.SubViewport3DRegions()); n != 1 {
			t.Fatalf("regions after keyboard closed = %d, want 1", n)
		}
	})

	t.Run("layers", func(t *testing.T) {
		vp := gamewidget.NewSubViewport3D(&stubGPUViewport3DRenderer{})
		vp.Width = 100
		vp.Height = 60
		layers := gamewidget.NewLayers(gamewidget.NewRoot(vp))
		layers.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 240}})
		if n := len(layers.SubViewport3DRegions()); n != 1 {
			t.Fatalf("base regions = %d, want 1", n)
		}

		layers.Push(gamewidget.NewRoot(&gamewidget.Label{Text: "HUD", Width: 60, Height: 20}), gamewidget.LayerOptions{})
		if n := len(layers.SubViewport3DRegions()); n != 1 {
			t.Fatalf("regions under a plain HUD layer = %d, want 1", n)
		}

		layers.Push(gamewidget.NewRoot(&gamewidget.Label{Text: "Paused", Width: 60, Height: 20}), gamewidget.LayerOptions{Modal: true})
		if n := len(layers.SubViewport3DRegions()); n != 0 {
			t.Fatalf("regions under a modal layer = %d, want 0", n)
		}
		layers.Pop()
		if n := len(layers.SubViewport3DRegions()); n != 1 {
			t.Fatalf("regions after popping the modal layer = %d, want 1", n)
		}
	})

	t.Run("overlay below canvas keeps root surfaces", func(t *testing.T) {
		gpuStub := &stubGPUViewport3DRenderer{}
		vp := gamewidget.NewSubViewport3D(gpuStub)
		vp.Width = 100
		vp.Height = 60
		field := &gamewidget.TextField{Width: 100, Height: 30}
		root := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{vp, field}})
		root.SubViewport3DOverlay = gamewidget.NewSubViewport3DOverlay(nil)
		root.SubViewport3DOverlay.BelowCanvas = true
		bounds := core.Bounds{Size: core.Size{Width: 320, Height: 240}}
		root.Layout(bounds)

		root.OpenOnScreenKeyboard(field)
		if n := len(root.SubViewport3DRegions()); n != 1 {
			t.Fatalf("regions with on-screen keyboard over a below-canvas overlay = %d, want 1", n)
		}
		root.Draw(core.NewDrawing(nil), bounds)
		if n := len(root.SubViewport3DOverlay.Regions()); n != 1 {
			t.Fatalf("synced regions with on-screen keyboard over a below-canvas overlay = %d, want 1", n)
		}
		if gpuStub.callCount() != 0 {
			t.Fatalf("Auto viewport under a below-canvas overlay rendered in software: %d", gpuStub.callCount())
		}
	})

	t.Run("overlay below canvas keeps layer surfaces", func(t *testing.T) {
		vp := gamewidget.NewSubViewport3D(&stubGPUViewport3DRenderer{})
		vp.Width = 100
		vp.Height = 60
		layers := gamewidget.NewLayers(gamewidget.NewRoot(vp))
		overlay := gamewidget.NewSubViewport3DOverlay(nil)
		overlay.BelowCanvas = true
		layers.SubViewport3DOverlay = overlay
		bounds := core.Bounds{Size: core.Size{Width: 320, Height: 240}}
		layers.Layout(bounds)

		layers.Push(gamewidget.NewRoot(&gamewidget.Label{Text: "Paused", Width: 60, Height: 20}), gamewidget.LayerOptions{Modal: true, Dim: core.RGBA(0x000000, 0.5)})
		if n := len(layers.SubViewport3DRegions()); n != 1 {
			t.Fatalf("regions under a modal layer with a below-canvas overlay = %d, want 1", n)
		}
		overlay.SyncLayers(layers)
		if n := len(overlay.Regions()); n != 1 {
			t.Fatalf("SyncLayers regions under a modal layer with a below-canvas overlay = %d, want 1", n)
		}
		overlay.BelowCanvas = false
		overlay.SyncLayers(layers)
		if n := len(overlay.Regions()); n != 0 {
			t.Fatalf("SyncLayers regions under a modal layer with an above-canvas overlay = %d, want 0", n)
		}
	})
}
