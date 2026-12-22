// Package tilemap draws tiled worlds, queries tile flags and rays against them, loads Tiled maps, and moves a 2D camera over the world.
package tilemap

import (
	"math"
	"math/rand/v2"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// ShakeProfile configures trauma-driven screen shake (Camera.AddTrauma): maximum world-point translation, maximum clockwise roll in radians, smooth noise frequency in cycles per second, and linear trauma decay rate per second.
//
// When a Camera's ShakeProfile is the zero value, AddTrauma uses DefaultShakeProfile. When any field is set, non-positive Frequency or Decay falls back to its default (12 and 1.5), and if both MaxOffset and MaxRoll are zero they fall back to their defaults (16 and 0.08); setting one of MaxOffset or MaxRoll while leaving the other 0 disables the zero axis.
type ShakeProfile struct {
	// MaxOffset is the maximum translation displacement in world points at full trauma (1).
	MaxOffset float32
	// MaxRoll is the maximum clockwise rotational displacement in radians at full trauma (1).
	MaxRoll float32
	// Frequency is the smooth noise sampling frequency in cycles per second.
	Frequency float32
	// Decay is the linear trauma decay rate per second (for example, 1.5 decays trauma from 1 to 0 in 2/3 s).
	Decay float32
}

// DefaultShakeProfile returns the default trauma shake profile: 16 world-point max offset, 0.08 rad max roll, 12 Hz smooth noise, and 1.5/s linear trauma decay.
func DefaultShakeProfile() ShakeProfile {
	return ShakeProfile{
		MaxOffset: 16,
		MaxRoll:   0.08,
		Frequency: 12,
		Decay:     1.5,
	}
}

func (p ShakeProfile) resolved() (maxOffset, maxRoll, freq, decay float64) {
	def := DefaultShakeProfile()
	if p == (ShakeProfile{}) {
		return float64(def.MaxOffset), float64(def.MaxRoll), float64(def.Frequency), float64(def.Decay)
	}
	if isFinite32(p.MaxOffset) && p.MaxOffset > 0 {
		maxOffset = float64(p.MaxOffset)
	}
	if isFinite32(p.MaxRoll) && p.MaxRoll > 0 {
		maxRoll = float64(p.MaxRoll)
	}
	if maxOffset == 0 && maxRoll == 0 {
		maxOffset = float64(def.MaxOffset)
		maxRoll = float64(def.MaxRoll)
	}
	if isFinite32(p.Frequency) && p.Frequency > 0 {
		freq = float64(p.Frequency)
	} else {
		freq = float64(def.Frequency)
	}
	if isFinite32(p.Decay) && p.Decay > 0 {
		decay = float64(p.Decay)
	} else {
		decay = float64(def.Decay)
	}
	return maxOffset, maxRoll, freq, decay
}

// Camera maps world coordinates to a view of size Width by Height centered on (X, Y), zoomed by Zoom and turned clockwise by Rotation.
//
// A zero or negative Zoom behaves as 1. When Bounds is set, Clamp and Follow keep the visible view inside it, centering any axis where the world is smaller than the view.
type Camera struct {
	// X and Y are the world point at the center of the view.
	X, Y float32
	// Zoom scales the world in the view; values <= 0 behave as 1.
	Zoom float32
	// Rotation turns the camera clockwise in the world, in radians.
	Rotation float32
	// Width and Height are the view's size in points.
	Width, Height float32
	// Bounds, when non-nil, limits where Clamp and Follow let the visible view reach.
	Bounds *core.Bounds
	// ShakeSeed seeds the deterministic shake offset; 0 uses a fixed default seed.
	ShakeSeed uint64
	// ShakeProfile configures trauma-driven screen shake (AddTrauma); the zero value uses DefaultShakeProfile.
	ShakeProfile ShakeProfile
	// PixelSnap snaps the effective view-space translation in Apply, WorldToView, ViewToWorld, and VisibleBounds to integer points to prevent tile-seam shimmer in pixel-art games. Read the fractional remainder in [-0.5, 0.5] with SubpixelOffset.
	PixelSnap bool

	prevX, prevY, prevRotation float32
	prevZoom                   float32
	prevValid                  bool

	shakeX, shakeY float32
	shakeIntensity float32
	shakeDuration  time.Duration
	shakeElapsed   time.Duration
	shakeRNG       *rand.Rand

	trauma       float32
	traumaTime   float64
	traumaShakeX float32
	traumaShakeY float32
	traumaRoll   float32
}

// BeginStep records the camera's X, Y, Rotation and effective Zoom as the previous pose; call it before each fixed-step update that moves or zooms the camera.
func (c *Camera) BeginStep() {
	if c != nil {
		c.prevX, c.prevY, c.prevRotation = c.X, c.Y, c.Rotation
		c.prevZoom = float32(c.zoom())
		c.prevValid = true
	}
}

// ResetInterpolation makes the current pose and zoom the previous ones too, so InterpolatedPose and InterpolatedZoom return them at every alpha; call it after a teleport or a cut.
func (c *Camera) ResetInterpolation() { c.BeginStep() }

// InterpolatedPose returns the X, Y and Rotation to draw at alpha (clamped to [0, 1]) between the pose recorded by the last BeginStep and the current one, turning along the shortest arc. Before the first BeginStep it returns the current pose. It does not change the camera; use InterpolatedZoom to interpolate Zoom across fixed steps.
func (c *Camera) InterpolatedPose(a float32) (float32, float32, float32) {
	if c == nil {
		return 0, 0, 0
	}
	if !c.prevValid {
		return c.X, c.Y, c.Rotation
	}
	if a < 0 {
		a = 0
	}
	if a > 1 {
		a = 1
	}
	turn := float32(math.Remainder(float64(c.Rotation-c.prevRotation), 2*math.Pi))
	return c.prevX + (c.X-c.prevX)*a, c.prevY + (c.Y-c.prevY)*a, c.prevRotation + turn*a
}

// InterpolatedZoom returns the linearly interpolated Zoom at alpha (clamped to [0, 1]) between the effective Zoom recorded by the last BeginStep and the current effective Zoom. Before the first BeginStep (or when alpha is NaN) it returns the current effective Zoom; on a nil camera it returns 1. It does not change the camera.
func (c *Camera) InterpolatedZoom(a float32) float32 {
	if c == nil {
		return 1
	}
	cur := c.zoom()
	if !c.prevValid || math.IsNaN(float64(a)) {
		return float32(cur)
	}
	prev := float64(c.prevZoom)
	if !isFinite64(prev) || prev <= 0 {
		prev = 1
	}
	if a <= 0 {
		return float32(prev)
	}
	if a >= 1 {
		return float32(cur)
	}
	return float32(prev + (cur-prev)*float64(a))
}

func (c *Camera) zoom() float64 {
	if !isFinite32(c.Zoom) || c.Zoom <= 0 {
		return 1
	}
	return float64(c.Zoom)
}

func (c *Camera) halfExtents() (halfW, halfH float64) {
	return c.halfExtentsFor(float64(c.Rotation))
}

func (c *Camera) halfExtentsFor(rot float64) (halfW, halfH float64) {
	z := c.zoom()
	hw := math.Max(0, finiteOrZero(c.Width)/2)
	hh := math.Max(0, finiteOrZero(c.Height)/2)
	if !isFinite64(rot) || rot == 0 {
		return hw / z, hh / z
	}
	sin, cos := math.Sincos(rot)
	acos, asin := math.Abs(cos), math.Abs(sin)
	return (hw*acos + hh*asin) / z, (hw*asin + hh*acos) / z
}

func (c *Camera) totalShake() (x, y, roll float32) {
	return c.shakeX + c.traumaShakeX, c.shakeY + c.traumaShakeY, c.traumaRoll
}

// TwoFingerGesture is the per-step continuous state of a two-finger pan and pinch that ApplyPinchPan applies, such as input.GestureRecognizer.
type TwoFingerGesture interface {
	// Pan returns the midpoint movement since the previous step and whether exactly two fingers are down.
	Pan() (core.Point, bool)
	// PinchCenter returns the midpoint of the two fingers in view points.
	PinchCenter() core.Point
	// PinchStepScale returns how much the fingers' spacing changed since the previous step, as a ratio, or 1 when it did not change.
	PinchStepScale() float64
}

// ApplyPinchPan zooms and moves the camera so the world point under the two fingers' midpoint stays under it, combining a two-finger pan and a pinch in one step. It reports whether two fingers were down.
//
// It does not clamp to Bounds or change the shake offset; call Clamp afterwards if the camera is bounded.
func (c *Camera) ApplyPinchPan(g TwoFingerGesture) bool {
	if c == nil || g == nil {
		return false
	}
	delta, ok := g.Pan()
	if !ok {
		return false
	}
	scale := g.PinchStepScale()
	if !(scale > 0) || math.IsInf(scale, 0) || math.IsNaN(scale) {
		scale = 1
	}
	z := c.zoom() * scale
	z32 := float32(z)
	if !(z32 > 0) || math.IsInf(float64(z32), 0) || math.IsNaN(float64(z32)) {
		return false
	}

	center := g.PinchCenter()
	previous := core.Point{X: center.X - delta.X, Y: center.Y - delta.Y}
	anchorX, anchorY := c.anchorPoint(previous)
	c.Zoom = z32
	dx, dy := c.viewOffset(center, float64(z32))
	c.X = float32(anchorX - dx)
	c.Y = float32(anchorY - dy)
	return true
}

// anchorPoint returns the world point at view point p without the shake offset, which moves the world on screen without moving the camera.
func (c *Camera) anchorPoint(p core.Point) (float64, float64) {
	dx, dy := c.viewOffset(p, c.zoom())
	return float64(c.X) + dx, float64(c.Y) + dy
}

// viewOffset returns the world-space offset from the camera's center to view point p at zoom z, turned by the camera's rotation.
func (c *Camera) viewOffset(p core.Point, z float64) (float64, float64) {
	rx := (float64(p.X) - float64(c.Width)/2) / z
	ry := (float64(p.Y) - float64(c.Height)/2) / z
	if c.Rotation == 0 {
		return rx, ry
	}
	sin, cos := math.Sincos(float64(c.Rotation))
	return rx*cos - ry*sin, rx*sin + ry*cos
}

// ZoomAt sets the camera's Zoom to newZoom and shifts (X, Y) so the world point beneath viewPoint (in view coordinates) stays beneath viewPoint across zoom and rotation. Non-positive or non-finite newZoom and non-finite viewPoint coordinates are ignored. When Bounds is non-nil, ZoomAt clamps the resulting camera position inside Bounds.
func (c *Camera) ZoomAt(viewPoint core.Point, newZoom float32) {
	if c == nil || !isFinite32(newZoom) || newZoom <= 0 {
		return
	}
	if !isFinite32(float32(viewPoint.X)) || !isFinite32(float32(viewPoint.Y)) {
		return
	}
	anchorX, anchorY := c.anchorPoint(viewPoint)
	dx, dy := c.viewOffset(viewPoint, float64(newZoom))
	nx32 := float32(anchorX - dx)
	ny32 := float32(anchorY - dy)
	if !isFinite32(nx32) || !isFinite32(ny32) {
		return
	}
	c.Zoom = newZoom
	c.X = nx32
	c.Y = ny32
	if c.Bounds != nil {
		c.Clamp()
	}
}

// ZoomBy multiplies the camera's effective Zoom by factor while keeping the world point beneath viewPoint (in view coordinates) anchored, delegating to ZoomAt. Non-positive or non-finite factor and non-finite viewPoint coordinates are ignored.
func (c *Camera) ZoomBy(viewPoint core.Point, factor float32) {
	if c == nil || !isFinite32(factor) || factor <= 0 {
		return
	}
	z := c.zoom() * float64(factor)
	z32 := float32(z)
	if !isFinite32(z32) || z32 <= 0 {
		return
	}
	c.ZoomAt(viewPoint, z32)
}

// viewOrigin returns the integer-rounded view-space origin of world (0, 0) and the fractional remainder (raw - snapped) in [-0.5, 0.5].
func (c *Camera) viewOrigin() (snapX, snapY, remX, remY float64) {
	z := c.zoom()
	sx, sy, roll := c.totalShake()
	cx := finiteOrZero(c.X) + finiteOrZero(sx)
	cy := finiteOrZero(c.Y) + finiteOrZero(sy)
	rot := finiteOrZero(c.Rotation) + finiteOrZero(roll)
	rx, ry := cx, cy
	if rot != 0 {
		sin, cos := math.Sincos(rot)
		rx = cx*cos + cy*sin
		ry = -cx*sin + cy*cos
	}
	rawX := finiteOrZero(c.Width)/2 - rx*z
	rawY := finiteOrZero(c.Height)/2 - ry*z
	snapX = math.Round(rawX)
	snapY = math.Round(rawY)
	remX = rawX - snapX
	remY = rawY - snapY
	if snapX == 0 {
		snapX = 0
	}
	if snapY == 0 {
		snapY = 0
	}
	if remX == 0 {
		remX = 0
	}
	if remY == 0 {
		remY = 0
	}
	return snapX, snapY, remX, remY
}

// SubpixelOffset returns the fractional view-space remainder (raw - snapped) in [-0.5, 0.5] when PixelSnap is true, or (0, 0) when PixelSnap is false or c is nil. Adding this offset when presenting a pixel-snapped framebuffer recovers the exact un-snapped sub-pixel camera position.
func (c *Camera) SubpixelOffset() core.Point {
	if c == nil || !c.PixelSnap {
		return core.Point{}
	}
	_, _, remX, remY := c.viewOrigin()
	return core.Point{
		X: core.Points(remX),
		Y: core.Points(remY),
	}
}

// WorldToView converts a point in world coordinates to its position in the view.
func (c *Camera) WorldToView(p core.Point) core.Point {
	z := c.zoom()
	sx, sy, roll := c.totalShake()
	rot := float64(c.Rotation + roll)
	if c.PixelSnap {
		snapX, snapY, _, _ := c.viewOrigin()
		px, py := float64(p.X), float64(p.Y)
		rx, ry := px, py
		if rot != 0 {
			sin, cos := math.Sincos(rot)
			rx = px*cos + py*sin
			ry = -px*sin + py*cos
		}
		return core.Point{
			X: core.Points(snapX + rx*z),
			Y: core.Points(snapY + ry*z),
		}
	}
	dx := float64(p.X) - float64(c.X+sx)
	dy := float64(p.Y) - float64(c.Y+sy)
	rx, ry := dx, dy
	if rot != 0 {
		sin, cos := math.Sincos(rot)
		rx = dx*cos + dy*sin
		ry = -dx*sin + dy*cos
	}
	return core.Point{
		X: core.Points(float64(c.Width)/2 + rx*z),
		Y: core.Points(float64(c.Height)/2 + ry*z),
	}
}

// ViewToWorld converts a point in the view to its position in world coordinates.
func (c *Camera) ViewToWorld(p core.Point) core.Point {
	z := c.zoom()
	sx, sy, roll := c.totalShake()
	rot := float64(c.Rotation + roll)
	if c.PixelSnap {
		snapX, snapY, _, _ := c.viewOrigin()
		rx := (float64(p.X) - snapX) / z
		ry := (float64(p.Y) - snapY) / z
		px, py := rx, ry
		if rot != 0 {
			sin, cos := math.Sincos(rot)
			px = rx*cos - ry*sin
			py = rx*sin + ry*cos
		}
		return core.Point{
			X: core.Points(px),
			Y: core.Points(py),
		}
	}
	rx := (float64(p.X) - float64(c.Width)/2) / z
	ry := (float64(p.Y) - float64(c.Height)/2) / z
	dx, dy := rx, ry
	if rot != 0 {
		sin, cos := math.Sincos(rot)
		dx = rx*cos - ry*sin
		dy = rx*sin + ry*cos
	}
	return core.Point{
		X: core.Points(float64(c.X+sx) + dx),
		Y: core.Points(float64(c.Y+sy) + dy),
	}
}

// VisibleBounds returns the axis-aligned world rectangle covering all four corners of the view at the camera's current position, zoom, rotation and shake offset.
func (c *Camera) VisibleBounds() core.Bounds {
	sx, sy, roll := c.totalShake()
	rot := float64(c.Rotation + roll)
	halfW, halfH := c.halfExtentsFor(rot)
	var cx, cy float64
	if c.PixelSnap {
		center := c.ViewToWorld(core.Point{X: core.Points(c.Width / 2), Y: core.Points(c.Height / 2)})
		cx, cy = float64(center.X), float64(center.Y)
	} else {
		cx = float64(c.X + sx)
		cy = float64(c.Y + sy)
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(cx - halfW), Y: core.Points(cy - halfH)},
		Size:   core.Size{Width: core.Points(2 * halfW), Height: core.Points(2 * halfH)},
	}
}

// Apply multiplies d's transform by the world-to-view transform, including any active shake offset and roll. When PixelSnap is true, the view-space translation is snapped to integer points.
func (c *Camera) Apply(d *core.Drawing) {
	z := float32(c.zoom())
	sx, sy, roll := c.totalShake()
	rot := c.Rotation + roll
	if c.PixelSnap {
		snapX, snapY, _, _ := c.viewOrigin()
		if tx, ty := float32(snapX), float32(snapY); tx != 0 || ty != 0 {
			d.Translate(tx, ty)
		}
		if z != 1 {
			d.Scale(z, z)
		}
		if rot != 0 {
			d.Rotate(-rot)
		}
		return
	}
	if c.Width != 0 || c.Height != 0 {
		d.Translate(c.Width/2, c.Height/2)
	}
	if z != 1 {
		d.Scale(z, z)
	}
	if rot != 0 {
		d.Rotate(-rot)
	}
	if tx, ty := -(c.X + sx), -(c.Y + sy); tx != 0 || ty != 0 {
		d.Translate(tx, ty)
	}
}

// Clamp keeps the camera's visible view inside Bounds when Bounds is non-nil. On any axis where Bounds is smaller than the view, it centers the camera on Bounds.
func (c *Camera) Clamp() {
	if c == nil || c.Bounds == nil {
		return
	}
	x, y := c.clampPoint(float64(c.X), float64(c.Y), *c.Bounds)
	c.X = float32(x)
	c.Y = float32(y)
}

func (c *Camera) clampPoint(x, y float64, b core.Bounds) (float64, float64) {
	halfW, halfH := c.halfExtents()

	minX := float64(b.Origin.X)
	maxX := minX + float64(b.Size.Width)
	if maxX-minX <= 2*halfW {
		x = (minX + maxX) / 2
	} else {
		lo, hi := minX+halfW, maxX-halfW
		if x < lo {
			x = lo
		} else if x > hi {
			x = hi
		}
	}

	minY := float64(b.Origin.Y)
	maxY := minY + float64(b.Size.Height)
	if maxY-minY <= 2*halfH {
		y = (minY + maxY) / 2
	} else {
		lo, hi := minY+halfH, maxY-halfH
		if y < lo {
			y = lo
		} else if y > hi {
			y = hi
		}
	}
	return x, y
}

// Follow moves the camera toward target with exponential smoothing over a fixed Loop step dt, then clamps to Bounds if set.
//
// A smoothing <= 0 snaps directly to target. Higher positive values converge faster (factor 1 - exp(-smoothing*dt)).
func (c *Camera) Follow(target core.Point, smoothing float32, dt time.Duration) {
	if smoothing <= 0 {
		c.X = float32(target.X)
		c.Y = float32(target.Y)
	} else if dt > 0 {
		t := 1 - math.Exp(-float64(smoothing)*dt.Seconds())
		c.X = float32(float64(c.X) + (float64(target.X)-float64(c.X))*t)
		c.Y = float32(float64(c.Y) + (float64(target.Y)-float64(c.Y))*t)
	}
	c.Clamp()
}

// Shake starts a deterministic screen shake with maximum displacement intensity in world points that decays to zero over duration.
//
// A non-positive intensity or duration cancels any active shake.
func (c *Camera) Shake(intensity float32, duration time.Duration) {
	if intensity <= 0 || duration <= 0 {
		c.shakeX, c.shakeY = 0, 0
		c.shakeIntensity = 0
		c.shakeDuration = 0
		c.shakeElapsed = 0
		return
	}
	seed := c.ShakeSeed
	if seed == 0 {
		seed = 1
	}
	c.shakeRNG = rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	c.shakeIntensity = intensity
	c.shakeDuration = duration
	c.shakeElapsed = 0
	c.sampleShake(1)
}

// AddTrauma adds amount to the camera's trauma level, clamped to [0, 1].
//
// Multiple hits accumulate cleanly instead of replacing one another. Trauma decays linearly at ShakeProfile.Decay per second during Update and drives smooth, deterministic translation and roll shake proportional to trauma² seeded by ShakeSeed. Non-positive or non-finite amounts are ignored.
func (c *Camera) AddTrauma(amount float32) {
	if c == nil || !isFinite32(amount) || amount <= 0 {
		return
	}
	next := float64(c.trauma) + float64(amount)
	if next > 1 {
		next = 1
	}
	c.trauma = float32(next)
	c.sampleTrauma()
}

// SetTrauma sets the camera's trauma level directly, clamped to [0, 1]. Passing 0 (or a non-positive value) clears active trauma shake immediately to exact zero; non-finite values are ignored.
func (c *Camera) SetTrauma(amount float32) {
	if c == nil || !isFinite32(amount) {
		return
	}
	if amount <= 0 {
		c.clearTrauma()
		return
	}
	if amount > 1 {
		amount = 1
	}
	c.trauma = amount
	c.sampleTrauma()
}

// Trauma returns the current trauma level in [0, 1], or 0 when c is nil or idle.
func (c *Camera) Trauma() float32 {
	if c == nil {
		return 0
	}
	return c.trauma
}

// Update advances any active screen shake (both Shake and AddTrauma) by dt, returning the shake offset and roll to exact zero once elapsed or decayed.
func (c *Camera) Update(dt time.Duration) {
	if c == nil || dt <= 0 {
		return
	}
	if c.shakeDuration > 0 {
		c.shakeElapsed += dt
		if c.shakeElapsed >= c.shakeDuration {
			c.shakeX, c.shakeY = 0, 0
			c.shakeIntensity = 0
			c.shakeDuration = 0
			c.shakeElapsed = 0
		} else {
			rem := 1 - float64(c.shakeElapsed)/float64(c.shakeDuration)
			c.sampleShake(rem * rem)
		}
	}
	if c.trauma > 0 {
		_, _, _, decay := c.ShakeProfile.resolved()
		dtSec := dt.Seconds()
		next := float64(c.trauma) - decay*dtSec
		if next <= 0 {
			c.clearTrauma()
		} else {
			c.trauma = float32(next)
			c.traumaTime += dtSec
			c.sampleTrauma()
		}
	}
}

// ShakeOffset returns the current screen shake displacement in world points (combining Shake and AddTrauma), or (0, 0) when idle.
func (c *Camera) ShakeOffset() core.Point {
	if c == nil {
		return core.Point{}
	}
	return core.Point{
		X: core.Points(c.shakeX + c.traumaShakeX),
		Y: core.Points(c.shakeY + c.traumaShakeY),
	}
}

// ShakeRoll returns the current trauma-driven rotational shake offset in radians, or 0 when idle.
func (c *Camera) ShakeRoll() float32 {
	if c == nil {
		return 0
	}
	return c.traumaRoll
}

// Parallax returns a Camera with c's zoom, effective rotation (including trauma roll), viewport size, and PixelSnap setting whose position (including any active shake offset) is scaled by factorX and factorY.
func (c *Camera) Parallax(factorX, factorY float32) Camera {
	if c == nil {
		return Camera{}
	}
	sx, sy, roll := c.totalShake()
	return Camera{
		X:         (c.X + sx) * factorX,
		Y:         (c.Y + sy) * factorY,
		Zoom:      c.Zoom,
		Rotation:  c.Rotation + roll,
		Width:     c.Width,
		Height:    c.Height,
		PixelSnap: c.PixelSnap,
	}
}

func (c *Camera) sampleShake(decay float64) {
	r := (0.5 + 0.5*c.shakeRNG.Float64()) * float64(c.shakeIntensity) * decay
	theta := c.shakeRNG.Float64() * 2 * math.Pi
	sin, cos := math.Sincos(theta)
	c.shakeX = float32(r * cos)
	c.shakeY = float32(r * sin)
}

func (c *Camera) clearTrauma() {
	c.trauma = 0
	c.traumaTime = 0
	c.traumaShakeX = 0
	c.traumaShakeY = 0
	c.traumaRoll = 0
}

func (c *Camera) sampleTrauma() {
	maxOffset, maxRoll, freq, _ := c.ShakeProfile.resolved()
	shake := float64(c.trauma) * float64(c.trauma)
	seed := c.ShakeSeed
	if seed == 0 {
		seed = 1
	}
	t := c.traumaTime*freq + 0.37
	if maxOffset > 0 {
		c.traumaShakeX = float32(smoothNoise1D(t, splitMix64(seed^0x243f6a8885a308d3)) * maxOffset * shake)
		c.traumaShakeY = float32(smoothNoise1D(t, splitMix64(seed^0x13198a2e03707344)) * maxOffset * shake)
	} else {
		c.traumaShakeX = 0
		c.traumaShakeY = 0
	}
	if maxRoll > 0 {
		c.traumaRoll = float32(smoothNoise1D(t, splitMix64(seed^0xa4093822299f31d0)) * maxRoll * shake)
	} else {
		c.traumaRoll = 0
	}
}

func splitMix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func hashNoise(i int64, seed uint64) float64 {
	h := splitMix64(seed ^ uint64(i)*0x9e3779b97f4a7c15)
	u := float64(h>>11) * (1.0 / (1 << 53))
	return u*2 - 1
}

// smoothNoise1D evaluates C2-continuous 1D value noise strictly in [-1, 1].
func smoothNoise1D(x float64, seed uint64) float64 {
	if !isFinite64(x) {
		return 0
	}
	// Wrap x modulo a power-of-two lattice period so long sessions or high frequencies never lose
	// float64 fractional precision or overflow int64 while staying C2-continuous at the wrap seam.
	const noisePeriod = 1 << 24
	const noiseMask = noisePeriod - 1
	x = math.Mod(x, noisePeriod)
	if x < 0 {
		x += noisePeriod
	}
	fl := math.Floor(x)
	i := int64(fl)
	f := x - fl
	u := f * f * f * (f*(f*6-15) + 10)
	v0 := hashNoise(i&noiseMask, seed)
	v1 := hashNoise((i+1)&noiseMask, seed)
	return v0 + (v1-v0)*u
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFinite64(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}
