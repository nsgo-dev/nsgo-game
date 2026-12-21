package gamewidget

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// Pivot is a normalized anchor inside a widget's laid-out bounds used as the origin for Scale and Rotation.
// (0, 0) is the top-left corner, (0.5, 0.5) is the center, and (1, 1) is the bottom-right corner.
type Pivot struct {
	// X is the normalized horizontal pivot coordinate inside the node's bounds (0 = left, 0.5 = center, 1 = right).
	X float32 `yaml:"x,omitempty"`
	// Y is the normalized vertical pivot coordinate inside the node's bounds (0 = top, 0.5 = center, 1 = bottom).
	Y float32 `yaml:"y,omitempty"`
}

// Transform holds per-node visual and hit-test transform properties applied around Pivot
// on top of a widget's laid-out bounds during drawing and pointer hit testing.
//
// The zero value is the identity transform:
//   - Alpha == nil means fully opaque (1); pointing to 0 means fully transparent.
//   - ScaleX == nil and ScaleY == nil mean unscaled (1); pointing to 0 collapses that axis.
//   - Pivot == nil defaults to the center of the widget's bounds (0.5, 0.5).
//   - X and Y translate the widget and its children in virtual points.
//   - Rotation turns the widget clockwise in radians about Pivot.
type Transform struct {
	// X is the horizontal translation offset in virtual points.
	X float32
	// Y is the vertical translation offset in virtual points.
	Y float32
	// ScaleX scales the widget horizontally about Pivot; nil defaults to 1 and negative mirrors.
	ScaleX *float32
	// ScaleY scales the widget vertically about Pivot; nil defaults to 1 and negative mirrors.
	ScaleY *float32
	// Rotation rotates the widget clockwise in radians about Pivot.
	Rotation float32
	// Alpha multiplies the widget and its subtree's opacity in [0, 1]; nil defaults to 1.
	Alpha *float32
	// Pivot sets the normalized origin inside the widget's bounds for Scale and Rotation; nil defaults to (0.5, 0.5).
	Pivot *Pivot
}

// Float32 returns a pointer to v for initializing optional float32 fields such as Transform.Alpha or Transform.ScaleX.
func Float32(v float32) *float32 { return &v }

// Bool returns a pointer to v for initializing optional bool fields such as SplitContainer.Draggable, TreeItem.Selectable, SpinBox.Editable, or ColorPicker.ShowHex.
func Bool(v bool) *bool { return &v }

// EffectiveAlpha returns the transform's opacity clamped into [0, 1], defaulting to 1 when nil or NaN.
func (t *Transform) EffectiveAlpha() float32 {
	if t == nil || t.Alpha == nil || math.IsNaN(float64(*t.Alpha)) {
		return 1
	}
	return clampf(*t.Alpha, 0, 1)
}

// EffectiveScaleX returns the transform's horizontal scale, defaulting to 1 when nil or non-finite.
func (t *Transform) EffectiveScaleX() float32 {
	if t == nil || t.ScaleX == nil || !isFinite32(*t.ScaleX) {
		return 1
	}
	return *t.ScaleX
}

// EffectiveScaleY returns the transform's vertical scale, defaulting to 1 when nil or non-finite.
func (t *Transform) EffectiveScaleY() float32 {
	if t == nil || t.ScaleY == nil || !isFinite32(*t.ScaleY) {
		return 1
	}
	return *t.ScaleY
}

// EffectivePivot returns the transform's normalized pivot, defaulting to the center (0.5, 0.5) when nil or non-finite.
func (t *Transform) EffectivePivot() Pivot {
	if t == nil || t.Pivot == nil {
		return Pivot{X: 0.5, Y: 0.5}
	}
	p := *t.Pivot
	if !isFinite32(p.X) {
		p.X = 0.5
	}
	if !isFinite32(p.Y) {
		p.Y = 0.5
	}
	return p
}

// SetAlpha sets t.Alpha clamped into [0, 1], reusing the pointer when already allocated.
// Non-finite NaN values default to 1.
func (t *Transform) SetAlpha(v float32) {
	if t == nil {
		return
	}
	if math.IsNaN(float64(v)) {
		v = 1
	} else {
		v = clampf(v, 0, 1)
	}
	if t.Alpha == nil {
		t.Alpha = new(float32)
	}
	*t.Alpha = v
}

// SetScale sets both ScaleX and ScaleY, reusing their pointers when already allocated.
func (t *Transform) SetScale(sx, sy float32) {
	t.SetScaleX(sx)
	t.SetScaleY(sy)
}

// SetScaleX sets t.ScaleX, reusing the pointer when already allocated.
func (t *Transform) SetScaleX(v float32) {
	if t == nil {
		return
	}
	if t.ScaleX == nil {
		t.ScaleX = new(float32)
	}
	*t.ScaleX = v
}

// SetScaleY sets t.ScaleY, reusing the pointer when already allocated.
func (t *Transform) SetScaleY(v float32) {
	if t == nil {
		return
	}
	if t.ScaleY == nil {
		t.ScaleY = new(float32)
	}
	*t.ScaleY = v
}

// SetPivot sets the normalized pivot inside the widget's bounds, reusing the pointer when already allocated.
func (t *Transform) SetPivot(x, y float32) {
	if t == nil {
		return
	}
	if t.Pivot == nil {
		t.Pivot = new(Pivot)
	}
	*t.Pivot = Pivot{X: x, Y: y}
}

func finiteOrZero(v float32) float32 {
	if !isFinite32(v) {
		return 0
	}
	return v
}

// HasSpatialTransform reports whether t translates, scales, or rotates a widget away from its laid-out bounds.
func (t *Transform) HasSpatialTransform() bool {
	if t == nil {
		return false
	}
	return finiteOrZero(t.X) != 0 || finiteOrZero(t.Y) != 0 || finiteOrZero(t.Rotation) != 0 || t.EffectiveScaleX() != 1 || t.EffectiveScaleY() != 1
}

// IsIdentity reports whether t leaves both spatial placement and opacity unchanged.
func (t *Transform) IsIdentity() bool {
	return !t.HasSpatialTransform() && t.EffectiveAlpha() >= 1
}

// PivotPoint returns the pivot's coordinates in parent space for a widget laid out into bounds.
func (t *Transform) PivotPoint(bounds core.Bounds) (px, py float32) {
	piv := t.EffectivePivot()
	return float32(bounds.Origin.X) + float32(piv.X*float32(bounds.Size.Width)),
		float32(bounds.Origin.Y) + float32(piv.Y*float32(bounds.Size.Height))
}

// ApplyPoint transforms local (in the widget's untransformed layout space) into parent space.
func (t *Transform) ApplyPoint(bounds core.Bounds, local core.Point) core.Point {
	if !t.HasSpatialTransform() {
		return local
	}
	tx, ty, rot := finiteOrZero(t.X), finiteOrZero(t.Y), finiteOrZero(t.Rotation)
	px, py := t.PivotPoint(bounds)
	sx, sy := float64(t.EffectiveScaleX()), float64(t.EffectiveScaleY())
	lx := (float64(local.X) - float64(px)) * sx
	ly := (float64(local.Y) - float64(py)) * sy
	var rx, ry float64
	if rot != 0 {
		sin, cos := math.Sincos(float64(rot))
		rx = float64(lx*cos) - float64(ly*sin)
		ry = float64(lx*sin) + float64(ly*cos)
	} else {
		rx, ry = lx, ly
	}
	return core.Point{
		X: core.Points(float64(px+tx) + rx),
		Y: core.Points(float64(py+ty) + ry),
	}
}

// InvertPoint maps parent (in parent space) back into the widget's untransformed layout space.
// It returns (zero, false) when ScaleX or ScaleY is zero (collapsed to zero area).
func (t *Transform) InvertPoint(bounds core.Bounds, parent core.Point) (core.Point, bool) {
	if !t.HasSpatialTransform() {
		return parent, true
	}
	sx, sy := float64(t.EffectiveScaleX()), float64(t.EffectiveScaleY())
	if sx == 0 || sy == 0 {
		return core.Point{}, false
	}
	tx, ty, rot := finiteOrZero(t.X), finiteOrZero(t.Y), finiteOrZero(t.Rotation)
	px, py := t.PivotPoint(bounds)
	dx := float64(parent.X) - float64(px+tx)
	dy := float64(parent.Y) - float64(py+ty)
	var rx, ry float64
	if rot != 0 {
		sin, cos := math.Sincos(float64(rot))
		rx = float64(dx*cos) + float64(dy*sin)
		ry = float64(-dx*sin) + float64(dy*cos)
	} else {
		rx, ry = dx, dy
	}
	return core.Point{
		X: core.Points(rx/sx + float64(px)),
		Y: core.Points(ry/sy + float64(py)),
	}, true
}

func (t *Transform) applyToDrawing(d *core.Drawing, bounds core.Bounds) {
	tx, ty, rot := finiteOrZero(t.X), finiteOrZero(t.Y), finiteOrZero(t.Rotation)
	px, py := t.PivotPoint(bounds)
	sx, sy := t.EffectiveScaleX(), t.EffectiveScaleY()
	if rot == 0 && sx == 1 && sy == 1 {
		if tx != 0 || ty != 0 {
			d.Translate(tx, ty)
		}
		return
	}
	d.Translate(px+tx, py+ty)
	if rot != 0 {
		d.Rotate(rot)
	}
	if sx != 1 || sy != 1 {
		d.Scale(sx, sy)
	}
	d.Translate(-px, -py)
}

type transformWidget interface {
	widgetTransform() *Transform
}

// WidgetTransform returns a pointer to w's per-node Transform, or nil if w does not carry one.
func WidgetTransform(w Widget) *Transform {
	if tw, ok := w.(transformWidget); ok {
		return tw.widgetTransform()
	}
	return nil
}
