package scene

import (
	"image"
	"math"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const sceneTransOffscreenIDBase uint64 = (1 << 62) | (1 << 61) | (1 << 60)

var (
	nextSceneTransOffscreenID  atomic.Uint64
	nextSceneTransOffscreenVer atomic.Uint64
)

// Direction is the travel direction of a Wipe, Slide, or Push transition.
type Direction uint8

const (
	// DirectionLeft moves from right to left (Wipe reveals the new scene on the right; Slide/Push enter from the right edge).
	DirectionLeft Direction = iota
	// DirectionRight moves from left to right (Wipe reveals the new scene on the left; Slide/Push enter from the left edge).
	DirectionRight
	// DirectionUp moves from bottom to top (Wipe reveals the new scene on the bottom; Slide/Push enter from the bottom edge).
	DirectionUp
	// DirectionDown moves from top to bottom (Wipe reveals the new scene on the top; Slide/Push enter from the top edge).
	DirectionDown
)

type transitionKind uint8

const (
	transitionCustom transitionKind = iota
	transitionCrossfade
	transitionFadeColor
	transitionWipe
	transitionSlide
	transitionPush
	transitionIris
	transitionClockWipe
	transitionDissolve
	transitionShader
	transitionNone
)

type offscreenCapture func(size core.Size, drawOld, drawNew func(*core.Drawing)) (oldSrc, newSrc core.ImageSource)

// Transition animates the visual handoff between an outgoing scene and an incoming scene over Duration.
type Transition struct {
	// Duration is how long the transition runs; a non-positive Duration switches immediately.
	Duration time.Duration
	// Curve eases the linear progress in [0, 1]; its zero value is core.Linear.
	Curve core.Curve
	// Draw draws one transition frame at eased progress in [0, 1] into d for a canvas of size, calling drawOld and drawNew as needed to render the outgoing and incoming scenes. When Draw is nil, Manager.Draw and Manager.View show the incoming scene for the whole Duration.
	Draw func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing))

	kind            transitionKind
	fadeColor       core.Color
	wipeDir         Direction
	irisCenter      core.Point
	irisOut         bool
	clockStart      float64
	dissolveMask    *image.RGBA
	dissolveFeather float64
	shaderProg      *core.ShaderProgram
	shaderUniforms  func(progress float64) core.Uniforms

	// builtinDraw is the code pointer of the Draw a constructor installed, so Manager.View can tell when a caller replaced or cleared it.
	builtinDraw uintptr

	// Reusable standalone offscreen IDs used only when Transition.Draw is called directly outside a Manager.
	standaloneMu  sync.Mutex
	standaloneOld uint64
	standaloneNew uint64
}

func builtinTransition(t *Transition) *Transition {
	t.builtinDraw = reflect.ValueOf(t.Draw).Pointer()
	return t
}

// hostKind is how Manager.View renders t: transitionNone when Draw is nil (the incoming scene shows at once, as Manager.Draw draws only the new stack), transitionCustom when a caller replaced a constructor's Draw, and the constructor's kind otherwise.
func (t *Transition) hostKind() transitionKind {
	if t.Draw == nil {
		return transitionNone
	}
	if t.kind != transitionCustom && reflect.ValueOf(t.Draw).Pointer() != t.builtinDraw {
		return transitionCustom
	}
	return t.kind
}

func (t *Transition) needsOffscreen() bool {
	if t == nil {
		return false
	}
	switch t.hostKind() {
	case transitionDissolve, transitionShader:
		return true
	default:
		return false
	}
}

func validTransitionSize(size core.Size) bool {
	w, h := float64(size.Width), float64(size.Height)
	return w > 0 && h > 0 && !math.IsInf(w, 0) && !math.IsInf(h, 0)
}

func isNilImage(img image.Image) bool {
	if img == nil {
		return true
	}
	v := reflect.ValueOf(img)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	}
	return false
}

func (t *Transition) standaloneCapture(size core.Size, drawOld, drawNew func(*core.Drawing)) (oldSrc, newSrc core.ImageSource) {
	if !validTransitionSize(size) {
		return core.ImageSource{}, core.ImageSource{}
	}
	t.standaloneMu.Lock()
	if t.standaloneOld == 0 {
		t.standaloneOld = sceneTransOffscreenIDBase | nextSceneTransOffscreenID.Add(1)
		t.standaloneNew = sceneTransOffscreenIDBase | nextSceneTransOffscreenID.Add(1)
	}
	oldID, newID := t.standaloneOld, t.standaloneNew
	t.standaloneMu.Unlock()

	ver := nextSceneTransOffscreenVer.Add(1)

	oldDraw := core.NewDrawing(nil)
	if drawOld != nil {
		drawOld(oldDraw)
	}
	oldOff := &core.OffscreenCanvas{ID: oldID, Version: ver, Size: size, Scale: 1, Drawing: oldDraw}
	oldSrc = core.ImageSource{Offscreen: oldOff, Size: size, Version: ver}

	newDraw := core.NewDrawing(nil)
	if drawNew != nil {
		drawNew(newDraw)
	}
	newOff := &core.OffscreenCanvas{ID: newID, Version: ver, Size: size, Scale: 1, Drawing: newDraw}
	newSrc = core.ImageSource{Offscreen: newOff, Size: size, Version: ver}

	return oldSrc, newSrc
}

func (t *Transition) drawWithCapture(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing), capture offscreenCapture) {
	switch t.hostKind() {
	case transitionDissolve:
		t.drawDissolve(d, size, progress, drawOld, drawNew, capture)
	case transitionShader:
		t.drawShader(d, size, progress, drawOld, drawNew, capture)
	default:
		if t.Draw != nil {
			t.Draw(d, size, progress, drawOld, drawNew)
		} else if drawNew != nil {
			drawNew(d)
		}
	}
}

// Fade returns a Transition lasting duration.
//
// When color is 0 or core.Transparent, it crossfades directly from the old scene (alpha 1 to 0) to the new scene (alpha 0 to 1).
// When color is non-transparent, it fades the old scene to color over the first half of duration and reveals the new scene from color over the second half.
func Fade(duration time.Duration, color core.Color) *Transition {
	if color == 0 || color == core.Transparent {
		return builtinTransition(&Transition{
			Duration: duration,
			kind:     transitionCrossfade,
			Draw:     drawCrossfadeFrame,
		})
	}
	return builtinTransition(&Transition{
		Duration:  duration,
		kind:      transitionFadeColor,
		fadeColor: color,
		Draw: func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
			p := clamp01(progress)
			var overlayAlpha float32
			if p < 0.5 {
				if drawOld != nil {
					d.Save()
					drawOld(d)
					d.Restore()
				}
				overlayAlpha = float32(p * 2)
			} else {
				if drawNew != nil {
					d.Save()
					drawNew(d)
					d.Restore()
				}
				overlayAlpha = float32((1 - p) * 2)
			}
			if overlayAlpha > 0 && validTransitionSize(size) {
				d.Save()
				d.SetAlpha(overlayAlpha)
				d.SetFillColor(color)
				d.FillRect(0, 0, float32(size.Width), float32(size.Height))
				d.Restore()
			}
		},
	})
}

func drawCrossfadeFrame(d *core.Drawing, _ core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
	p := clamp01(progress)
	if oldAlpha := float32(1 - p); oldAlpha > 0 && drawOld != nil {
		d.Save()
		d.SetAlpha(oldAlpha)
		drawOld(d)
		d.Restore()
	}
	if newAlpha := float32(p); newAlpha > 0 && drawNew != nil {
		d.Save()
		d.SetAlpha(newAlpha)
		drawNew(d)
		d.Restore()
	}
}

// Crossfade returns a Transition that crossfades directly from the old scene to the new scene over duration.
func Crossfade(duration time.Duration) *Transition {
	return Fade(duration, 0)
}

// Wipe returns a Transition that clips the old and new scenes along an axis-aligned dividing edge moving in dir over duration.
func Wipe(duration time.Duration, dir Direction) *Transition {
	return builtinTransition(&Transition{
		Duration: duration,
		kind:     transitionWipe,
		wipeDir:  dir,
		Draw: func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
			p := clamp01(progress)
			if p <= 0 {
				if drawOld != nil {
					d.Save()
					drawOld(d)
					d.Restore()
				}
				return
			}
			if p >= 1 {
				if drawNew != nil {
					d.Save()
					drawNew(d)
					d.Restore()
				}
				return
			}
			if !validTransitionSize(size) {
				return
			}
			w, h := float32(size.Width), float32(size.Height)
			var oldX, oldY, oldW, oldH float32
			var newX, newY, newW, newH float32
			switch dir {
			case DirectionRight:
				split := w * float32(p)
				oldX, oldY, oldW, oldH = split, 0, w-split, h
				newX, newY, newW, newH = 0, 0, split, h
			case DirectionDown:
				split := h * float32(p)
				oldX, oldY, oldW, oldH = 0, split, w, h-split
				newX, newY, newW, newH = 0, 0, w, split
			case DirectionUp:
				split := h * float32(1-p)
				oldX, oldY, oldW, oldH = 0, 0, w, split
				newX, newY, newW, newH = 0, split, w, h-split
			default: // DirectionLeft
				split := w * float32(1-p)
				oldX, oldY, oldW, oldH = 0, 0, split, h
				newX, newY, newW, newH = split, 0, w-split, h
			}
			if drawOld != nil && oldW > 0 && oldH > 0 {
				d.Save()
				d.BeginPath().Rect(oldX, oldY, oldW, oldH).Clip().BeginPath()
				drawOld(d)
				d.Restore()
			}
			if drawNew != nil && newW > 0 && newH > 0 {
				d.Save()
				d.BeginPath().Rect(newX, newY, newW, newH).Clip().BeginPath()
				drawNew(d)
				d.Restore()
			}
		},
	})
}

// Slide returns a Transition that slides the incoming scene in along dir over a stationary outgoing scene over duration.
//
// For example, DirectionLeft slides the incoming scene in from the right edge moving left, and DirectionUp slides it in from the bottom edge moving up.
func Slide(duration time.Duration, dir Direction) *Transition {
	return builtinTransition(&Transition{
		Duration: duration,
		kind:     transitionSlide,
		wipeDir:  dir,
		Draw: func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
			drawSlideFrame(d, size, progress, dir, drawOld, drawNew)
		},
	})
}

func drawSlideFrame(d *core.Drawing, size core.Size, progress float64, dir Direction, drawOld, drawNew func(*core.Drawing)) {
	p := clamp01(progress)
	if p <= 0 {
		if drawOld != nil {
			d.Save()
			drawOld(d)
			d.Restore()
		}
		return
	}
	if p >= 1 {
		if drawNew != nil {
			d.Save()
			drawNew(d)
			d.Restore()
		}
		return
	}
	if !validTransitionSize(size) {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	if drawOld != nil {
		d.Save()
		d.BeginPath().Rect(0, 0, w, h).Clip().BeginPath()
		drawOld(d)
		d.Restore()
	}
	if drawNew != nil {
		dx, dy := slideInOffset(dir, w, h, p)
		drawTranslatedClipped(d, w, h, dx, dy, drawNew)
	}
}

func drawSlidePopFrame(d *core.Drawing, size core.Size, progress float64, dir Direction, drawOld, drawNew func(*core.Drawing)) {
	p := clamp01(progress)
	if p <= 0 {
		if drawOld != nil {
			d.Save()
			drawOld(d)
			d.Restore()
		}
		return
	}
	if p >= 1 {
		if drawNew != nil {
			d.Save()
			drawNew(d)
			d.Restore()
		}
		return
	}
	if !validTransitionSize(size) {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	if drawNew != nil {
		d.Save()
		d.BeginPath().Rect(0, 0, w, h).Clip().BeginPath()
		drawNew(d)
		d.Restore()
	}
	drawSlideOutFrame(d, size, p, dir, drawOld)
}

func drawSlideOutFrame(d *core.Drawing, size core.Size, progress float64, dir Direction, drawOld func(*core.Drawing)) {
	p := clamp01(progress)
	if p >= 1 || drawOld == nil {
		return
	}
	if p <= 0 {
		d.Save()
		drawOld(d)
		d.Restore()
		return
	}
	if !validTransitionSize(size) {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	dx, dy := slideOutOffset(dir, w, h, p)
	drawTranslatedClipped(d, w, h, dx, dy, drawOld)
}

// Push returns a Transition that slides both the outgoing and incoming scenes simultaneously along dir over duration (room-scroll style).
func Push(duration time.Duration, dir Direction) *Transition {
	return builtinTransition(&Transition{
		Duration: duration,
		kind:     transitionPush,
		wipeDir:  dir,
		Draw: func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
			drawPushFrame(d, size, progress, dir, drawOld, drawNew)
		},
	})
}

func drawPushFrame(d *core.Drawing, size core.Size, progress float64, dir Direction, drawOld, drawNew func(*core.Drawing)) {
	p := clamp01(progress)
	if p <= 0 {
		if drawOld != nil {
			d.Save()
			drawOld(d)
			d.Restore()
		}
		return
	}
	if p >= 1 {
		if drawNew != nil {
			d.Save()
			drawNew(d)
			d.Restore()
		}
		return
	}
	if !validTransitionSize(size) {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	if drawOld != nil {
		oldDX, oldDY := slideOutOffset(dir, w, h, p)
		drawTranslatedClipped(d, w, h, oldDX, oldDY, drawOld)
	}
	if drawNew != nil {
		newDX, newDY := slideInOffset(dir, w, h, p)
		drawTranslatedClipped(d, w, h, newDX, newDY, drawNew)
	}
}

func slideInOffset(dir Direction, w, h float32, p float64) (dx, dy float32) {
	rem := float32(1 - p)
	switch dir {
	case DirectionRight:
		return -w * rem, 0
	case DirectionDown:
		return 0, -h * rem
	case DirectionUp:
		return 0, h * rem
	default: // DirectionLeft
		return w * rem, 0
	}
}

func slideOutOffset(dir Direction, w, h float32, p float64) (dx, dy float32) {
	pf := float32(p)
	switch dir {
	case DirectionRight:
		return w * pf, 0
	case DirectionDown:
		return 0, h * pf
	case DirectionUp:
		return 0, -h * pf
	default: // DirectionLeft
		return -w * pf, 0
	}
}

func drawTranslatedClipped(d *core.Drawing, w, h, dx, dy float32, draw func(*core.Drawing)) {
	// Intersect canvas [0, w]x[0, h] with the translated scene box [dx, dx+w]x[dy, dy+h].
	x0 := max(float32(0), dx)
	y0 := max(float32(0), dy)
	x1 := min(w, dx+w)
	y1 := min(h, dy+h)
	cw, ch := x1-x0, y1-y0
	if cw <= 0 || ch <= 0 {
		return
	}
	d.Save()
	d.BeginPath().Rect(x0, y0, cw, ch).Clip().BeginPath()
	d.Translate(dx, dy)
	draw(d)
	d.Restore()
}

// Iris returns a circular iris wipe Transition centered at center over duration.
//
// When both center.X and center.Y lie in [0, 1], center is interpreted as normalized canvas coordinates ((0.5, 0.5) is the canvas center, (0, 0) top-left, (1, 1) bottom-right). Otherwise, center is interpreted as canvas-space points. Non-finite coordinates fall back to the canvas center.
//
// When out is true, the iris opens outward from center to reveal the incoming scene inside the expanding circle. When out is false, the iris closes inward toward center, shrinking the outgoing scene inside the circle while revealing the incoming scene outside. The maximum radius always reaches the farthest corner of the canvas.
func Iris(duration time.Duration, center core.Point, out bool) *Transition {
	return builtinTransition(&Transition{
		Duration:   duration,
		kind:       transitionIris,
		irisCenter: center,
		irisOut:    out,
		Draw: func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
			p := clamp01(progress)
			if p <= 0 {
				if drawOld != nil {
					d.Save()
					drawOld(d)
					d.Restore()
				}
				return
			}
			if p >= 1 {
				if drawNew != nil {
					d.Save()
					drawNew(d)
					d.Restore()
				}
				return
			}
			if !validTransitionSize(size) {
				return
			}
			w, h := float64(size.Width), float64(size.Height)
			cx, cy := resolveIrisCenter(center, w, h)
			maxDX := max(math.Abs(cx), math.Abs(w-cx))
			maxDY := max(math.Abs(cy), math.Abs(h-cy))
			maxR := math.Hypot(maxDX, maxDY) + 1

			var bgDraw, fgDraw func(*core.Drawing)
			var r float32
			if out {
				bgDraw, fgDraw = drawOld, drawNew
				r = float32(p * maxR)
			} else {
				bgDraw, fgDraw = drawNew, drawOld
				r = float32((1 - p) * maxR)
			}
			if bgDraw != nil {
				d.Save()
				d.BeginPath().Rect(0, 0, float32(w), float32(h)).Clip().BeginPath()
				bgDraw(d)
				d.Restore()
			}
			if fgDraw != nil && r > 0 {
				d.Save()
				d.BeginPath().Rect(0, 0, float32(w), float32(h)).Clip().BeginPath()
				d.BeginPath().Arc(float32(cx), float32(cy), r, 0, float32(2*math.Pi), false).ClosePath().Clip().BeginPath()
				fgDraw(d)
				d.Restore()
			}
		},
	})
}

func resolveIrisCenter(center core.Point, w, h float64) (float64, float64) {
	x, y := float64(center.X), float64(center.Y)
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
		return w * 0.5, h * 0.5
	}
	if x >= 0 && x <= 1 && y >= 0 && y <= 1 {
		return x * w, y * h
	}
	return x, y
}

// ClockWipe returns a radial angular sweep Transition sweeping clockwise by 2*pi radians from startAngle (in radians, where 0 is +X and -pi/2 is top) over duration.
// Non-finite startAngle values default to 0.
func ClockWipe(duration time.Duration, startAngle float64) *Transition {
	start := startAngle
	if math.IsNaN(start) || math.IsInf(start, 0) {
		start = 0
	} else {
		start = math.Mod(start, 2*math.Pi)
	}
	return builtinTransition(&Transition{
		Duration:   duration,
		kind:       transitionClockWipe,
		clockStart: start,
		Draw: func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
			p := clamp01(progress)
			if p <= 0 {
				if drawOld != nil {
					d.Save()
					drawOld(d)
					d.Restore()
				}
				return
			}
			if p >= 1 {
				if drawNew != nil {
					d.Save()
					drawNew(d)
					d.Restore()
				}
				return
			}
			if !validTransitionSize(size) {
				return
			}
			w, h := float64(size.Width), float64(size.Height)
			cx, cy := float32(w*0.5), float32(h*0.5)
			r := float32(math.Hypot(w*0.5, h*0.5) + 2)
			if drawOld != nil {
				d.Save()
				d.BeginPath().Rect(0, 0, float32(w), float32(h)).Clip().BeginPath()
				drawOld(d)
				d.Restore()
			}
			if drawNew != nil {
				a0 := start
				a1 := start + 2*math.Pi*p
				d.Save()
				d.BeginPath().Rect(0, 0, float32(w), float32(h)).Clip().BeginPath()
				d.BeginPath().MoveTo(cx, cy).Arc(cx, cy, r, float32(a0), float32(a1), false).ClosePath().Clip().BeginPath()
				drawNew(d)
				d.Restore()
			}
		},
	})
}

// Dissolve returns a Transition that reveals the incoming scene using a luma/gradient mask (when maskImage is non-nil and non-empty) or a deterministic seeded noise pattern (when maskImage is nil or empty) with soft transition edge width feather in [0, 1].
//
// Darker mask values transition earlier than brighter mask values. Non-positive or NaN feather values produce a hard threshold edge; values above 1 clamp to 1. Masks whose dimensions differ from the canvas are stretched smoothly across the canvas.
//
// In builds without shader support (-tags nsgo_noshader), Dissolve falls back cleanly to a crossfade.
func Dissolve(duration time.Duration, maskImage image.Image, feather float64) *Transition {
	f := sanitizeFeather(feather)
	var mask *image.RGBA
	if !isNilImage(maskImage) && !maskImage.Bounds().Empty() {
		mask = normalizeMaskImage(maskImage)
	}
	tr := &Transition{
		Duration:        duration,
		kind:            transitionDissolve,
		dissolveMask:    mask,
		dissolveFeather: f,
	}
	tr.Draw = func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
		tr.drawDissolve(d, size, progress, drawOld, drawNew, tr.standaloneCapture)
	}
	return builtinTransition(tr)
}

func sanitizeFeather(v float64) float64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if math.IsInf(v, 1) || v > 1 {
		return 1
	}
	return v
}

func (t *Transition) drawDissolve(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing), capture offscreenCapture) {
	p := clamp01(progress)
	if p <= 0 {
		if drawOld != nil {
			d.Save()
			drawOld(d)
			d.Restore()
		}
		return
	}
	if p >= 1 {
		if drawNew != nil {
			d.Save()
			drawNew(d)
			d.Restore()
		}
		return
	}
	if !validTransitionSize(size) {
		return
	}
	prog, err := dissolveProgram()
	if err != nil || prog == nil {
		drawCrossfadeFrame(d, size, p, drawOld, drawNew)
		return
	}
	if capture == nil {
		capture = t.standaloneCapture
	}
	oldSrc, newSrc := capture(size, drawOld, drawNew)
	mask := t.dissolveMask
	if mask == nil {
		mask = dissolveDefaultNoise()
	}
	maskSrc := core.ImageSource{Pixels: mask, Version: 1}
	u := core.Uniforms{
		"Progress": p,
		"Feather":  t.dissolveFeather,
	}
	d.Save()
	d.DrawShader(prog.Paint(u, oldSrc, newSrc, maskSrc), 0, 0, float32(size.Width), float32(size.Height))
	d.Restore()
}

// ShaderTransition returns a Transition that captures the outgoing and incoming scenes into reusable offscreen inputs and runs program over them for duration.
//
// For Kage shaders (core.CompileShader), image0At/image0Size read the outgoing scene and image1At/image1Size read the incoming scene. If program declares a Progress uniform and uniforms(progress) does not set "Progress", Progress is populated automatically with the clamped eased progress in [0, 1].
//
// When program is nil (for example when shader compilation is unavailable under -tags nsgo_noshader), ShaderTransition falls back cleanly to a crossfade.
func ShaderTransition(duration time.Duration, program *core.ShaderProgram, uniforms func(progress float64) core.Uniforms) *Transition {
	tr := &Transition{
		Duration:       duration,
		kind:           transitionShader,
		shaderProg:     program,
		shaderUniforms: uniforms,
	}
	tr.Draw = func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing)) {
		tr.drawShader(d, size, progress, drawOld, drawNew, tr.standaloneCapture)
	}
	return builtinTransition(tr)
}

func (t *Transition) drawShader(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing), capture offscreenCapture) {
	p := clamp01(progress)
	if !validTransitionSize(size) {
		return
	}
	if t.shaderProg == nil {
		drawCrossfadeFrame(d, size, p, drawOld, drawNew)
		return
	}
	if capture == nil {
		capture = t.standaloneCapture
	}
	oldSrc, newSrc := capture(size, drawOld, drawNew)
	var u core.Uniforms
	if t.shaderUniforms != nil {
		u = t.shaderUniforms(p)
	}
	if t.shaderProg.HasUniform("Progress") {
		if _, exists := u["Progress"]; !exists {
			merged := make(core.Uniforms, len(u)+1)
			for k, v := range u {
				merged[k] = v
			}
			merged["Progress"] = p
			u = merged
		}
	}
	d.Save()
	d.DrawShader(t.shaderProg.Paint(u, oldSrc, newSrc), 0, 0, float32(size.Width), float32(size.Height))
	d.Restore()
}

// CustomTransition returns a Transition driven over duration with a caller-supplied draw function.
func CustomTransition(duration time.Duration, draw func(d *core.Drawing, size core.Size, progress float64, drawOld, drawNew func(*core.Drawing))) *Transition {
	return &Transition{
		Duration: duration,
		Draw:     draw,
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

const dissolveShaderSource = `package main

var Progress float
var Feather float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := max(rectSize(), vec2(1))
	uv := clamp(pos/sz, vec2(0), vec2(0.999999))
	oldC := image0At(uv * image0Size())
	newC := image1At(uv * image1Size())
	m := image2At(uv * image2Size()).r
	t := 0.0
	if Progress <= 0.0 {
		t = 0.0
	} else if Progress >= 1.0 {
		t = 1.0
	} else if Feather <= 0.0 {
		if m <= Progress {
			t = 1.0
		}
	} else {
		u := clamp((Progress*(1.0+Feather)-m)/Feather, 0.0, 1.0)
		t = u * u * (3.0 - 2.0*u)
	}
	return mix(oldC, newC, t)
}
`

var (
	dissolveProgOnce sync.Once
	dissolveProg     *core.ShaderProgram
	dissolveProgErr  error

	dissolveNoiseOnce sync.Once
	dissolveNoiseImg  *image.RGBA
)

func dissolveProgram() (*core.ShaderProgram, error) {
	dissolveProgOnce.Do(func() {
		dissolveProg, dissolveProgErr = core.CompileShader(dissolveShaderSource)
	})
	return dissolveProg, dissolveProgErr
}

// dissolveDefaultNoise builds a deterministic 64x64 seeded noise mask once so
// Dissolve(duration, nil, feather) produces identical patterns across GPUs and runs.
func dissolveDefaultNoise() *image.RGBA {
	dissolveNoiseOnce.Do(func() {
		const side = 64
		img := image.NewRGBA(image.Rect(0, 0, side, side))
		state := uint64(0x9e3779b97f4a7c15)
		for y := range side {
			row := img.Pix[y*img.Stride:]
			for x := range side {
				// SplitMix64 step.
				state += 0x9e3779b97f4a7c15
				z := state
				z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
				z = (z ^ (z >> 27)) * 0x94d049bb133111eb
				z = z ^ (z >> 31)
				v := uint8(z >> 56)
				off := x * 4
				row[off] = v
				row[off+1] = v
				row[off+2] = v
				row[off+3] = 255
			}
		}
		dissolveNoiseImg = img
	})
	return dissolveNoiseImg
}

// normalizeMaskImage converts any non-empty image.Image into a 0-based opaque
// RGBA image storing per-pixel Rec.709 luminance (or alpha for *image.Alpha) in RGB.
func normalizeMaskImage(src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	switch im := src.(type) {
	case *image.Gray:
		for y := range h {
			srow := im.Pix[(b.Min.Y+y-im.Rect.Min.Y)*im.Stride:]
			drow := dst.Pix[y*dst.Stride:]
			for x := range w {
				v := srow[b.Min.X+x-im.Rect.Min.X]
				off := x * 4
				drow[off] = v
				drow[off+1] = v
				drow[off+2] = v
				drow[off+3] = 255
			}
		}
	case *image.Alpha:
		for y := range h {
			srow := im.Pix[(b.Min.Y+y-im.Rect.Min.Y)*im.Stride:]
			drow := dst.Pix[y*dst.Stride:]
			for x := range w {
				v := srow[b.Min.X+x-im.Rect.Min.X]
				off := x * 4
				drow[off] = v
				drow[off+1] = v
				drow[off+2] = v
				drow[off+3] = 255
			}
		}
	default:
		for y := range h {
			drow := dst.Pix[y*dst.Stride:]
			for x := range w {
				r16, g16, b16, a16 := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
				// Unpremultiply RGB when partially transparent so luma reflects straight color.
				var rf, gf, bf float64
				if a16 > 0 && a16 < 0xffff {
					inv := 1.0 / float64(a16)
					rf = min(1.0, float64(r16)*inv)
					gf = min(1.0, float64(g16)*inv)
					bf = min(1.0, float64(b16)*inv)
				} else {
					rf = float64(r16) / 65535.0
					gf = float64(g16) / 65535.0
					bf = float64(b16) / 65535.0
				}
				luma := 0.2126*rf + 0.7152*gf + 0.0722*bf
				v := uint8(math.Round(clamp01(luma) * 255))
				off := x * 4
				drow[off] = v
				drow[off+1] = v
				drow[off+2] = v
				drow[off+3] = 255
			}
		}
	}
	return dst
}
