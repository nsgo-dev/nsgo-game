package scene3d

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// SensorFit selects which sensor dimension a focal-length lens fits to the viewport.
type SensorFit string

const (
	// SensorFitAuto fits the sensor width to the larger viewport dimension, matching Blender's Auto sensor fit.
	SensorFitAuto SensorFit = "auto"
	// SensorFitHorizontal fits the sensor width to the viewport width.
	SensorFitHorizontal SensorFit = "horizontal"
	// SensorFitVertical fits the sensor height to the viewport height.
	SensorFitVertical SensorFit = "vertical"
)

func finiteOrZero32(v float32) float32 {
	if !finite32(v) {
		return 0
	}
	return v
}

func isFinitePos32(v float32) bool {
	return finite32(v) && v > 0
}

// FOVYFromFocalLength converts a lens focal length and sensor dimensions (in millimetres) to a vertical field of view in radians for the given viewport aspect ratio (width / height). SensorFitAuto and the empty string apply sensorWidthMM to the larger viewport dimension, matching Blender's Auto rule. Non-finite or non-positive focal length or sensor dimensions fall back to 60 degrees; a non-finite or non-positive aspect falls back to 1.
func FOVYFromFocalLength(focalMM, sensorWidthMM, sensorHeightMM float32, fit SensorFit, aspect float32) float32 {
	if !isFinitePos32(focalMM) || !isFinitePos32(sensorWidthMM) || !isFinitePos32(sensorHeightMM) {
		return math3d.DegToRad(60)
	}
	if !isFinitePos32(aspect) {
		aspect = 1
	}
	switch fit {
	case SensorFitVertical:
		return float32(2 * math.Atan(float64(sensorHeightMM)/(2*float64(focalMM))))
	case SensorFitHorizontal:
		return float32(2 * math.Atan(float64(sensorWidthMM)/(2*float64(focalMM)*float64(aspect))))
	default:
		// SensorFitAuto (and empty default): apply sensorWidthMM to the larger frame dimension.
		if aspect < 1 {
			return float32(2 * math.Atan(float64(sensorWidthMM)/(2*float64(focalMM))))
		}
		return float32(2 * math.Atan(float64(sensorWidthMM)/(2*float64(focalMM)*float64(aspect))))
	}
}

// ProjectionKind selects perspective or orthographic camera projection.
type ProjectionKind uint8

const (
	// ProjectionPerspective projects a perspective view frustum.
	ProjectionPerspective ProjectionKind = iota
	// ProjectionOrthographic projects an orthographic parallel view volume.
	ProjectionOrthographic
)

// ProjectionRegion is a rectangle of the full frame that a projection renders on its own, like Blender's render region with "Crop to Render Region". Coordinates are normalized to the full frame, with (0, 0) at its top-left corner and (1, 1) at its bottom-right, as in image coordinates. The zero value and (0, 0, 1, 1) both mean the full frame.
//
// A region narrows only what reaches the render target: [Projection.Matrix] maps the region to the whole of clip space, so every pixel of a region image lands exactly where the same pixel lies in the full frame. Decisions that depend on the whole frame, such as LOD selection and shadow cascade fitting, use [Projection.FullMatrix] instead. Screen-space post effects (SSAO, SSR, bloom, depth of field, motion blur) read neighboring pixels that may lie outside the region, so near its edges they can differ from the full frame.
type ProjectionRegion struct {
	MinX, MinY, MaxX, MaxY float32
}

// FullRegion returns the region that covers the whole frame, (0, 0, 1, 1).
func FullRegion() ProjectionRegion {
	return ProjectionRegion{MaxX: 1, MaxY: 1}
}

// IsFull reports whether r covers the whole frame: it is the zero value or equals [FullRegion].
func (r ProjectionRegion) IsFull() bool {
	return r == ProjectionRegion{} || r == FullRegion()
}

// Validate returns an error unless r is the zero value or a non-empty rectangle within the frame: every bound finite and within [0, 1], MinX < MaxX and MinY < MaxY.
func (r ProjectionRegion) Validate() error {
	if r == (ProjectionRegion{}) {
		return nil
	}
	for _, v := range [...]float32{r.MinX, r.MinY, r.MaxX, r.MaxY} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 || v > 1 {
			return fmt.Errorf("scene3d: projection region (%g, %g)-(%g, %g) has a bound that is not a number within [0, 1]", r.MinX, r.MinY, r.MaxX, r.MaxY)
		}
	}
	if r.MinX >= r.MaxX || r.MinY >= r.MaxY {
		return fmt.Errorf("scene3d: projection region (%g, %g)-(%g, %g) is empty: each Min must be below its Max", r.MinX, r.MinY, r.MaxX, r.MaxY)
	}
	return nil
}

// orFull returns r, or [FullRegion] when r is the zero value.
func (r ProjectionRegion) orFull() ProjectionRegion {
	if r == (ProjectionRegion{}) {
		return FullRegion()
	}
	return r
}

// ProjectionJitterFromPixels converts a pixel offset (offsetX, offsetY) in a frame of size (width, height) into the full-frame NDC offset for [Projection.Jitter]. Coordinates use top-left image conventions (+X right, +Y down): a positive offsetX shifts the rendered image right (+2*offsetX/width in NDC X) and a positive offsetY shifts it down (-2*offsetY/height in NDC Y). Returns the zero vector when width or height is not positive and finite; a non-finite offset component produces 0 on that axis.
func ProjectionJitterFromPixels(offsetX, offsetY, width, height float32) math3d.Vec2 {
	if !validViewportSize(width) || !validViewportSize(height) {
		return math3d.Vec2{}
	}
	var j math3d.Vec2
	if finite32(offsetX) && offsetX != 0 {
		if x := float32(2 * float64(offsetX) / float64(width)); finite32(x) {
			j.X = x
		}
	}
	if finite32(offsetY) && offsetY != 0 {
		if y := float32(-2 * float64(offsetY) / float64(height)); finite32(y) {
			j.Y = y
		}
	}
	return j
}

// Projection configures a Camera's projection matrix.
type Projection struct {
	Kind        ProjectionKind
	FOVY        float32          // Vertical field of view in radians (ProjectionPerspective)
	OrthoHeight float32          // Full vertical world height (ProjectionOrthographic)
	Aspect      float32          // Viewport width / height
	Near        float32          // Near clip plane distance
	Far         float32          // Far clip plane distance
	Zoom        float32          // Optical zoom multiplier (> 0; 0, negative, or non-finite defaults to 1); values > 1 zoom in by dividing frustum half-extents by Zoom
	ShiftX      float32          // Horizontal lens shift as a fraction of the larger frame dimension; positive moves the frame right (subjects left)
	ShiftY      float32          // Vertical lens shift as a fraction of the larger frame dimension; positive moves the frame up (subjects down)
	Region      ProjectionRegion // Rectangle of the full frame to render; the zero value renders the whole frame. Aspect stays the full frame's.
	Jitter      math3d.Vec2      // Sub-pixel clip-space offset in full-frame NDC (+X right, +Y up) for accumulation or temporal antialiasing; applied in Matrix before Region and ignored by FullMatrix. Non-finite components are treated as 0.
	ReversedZ   bool             // Maps near to 1.0 and far to 0.0 in [0, 1] NDC depth (for Depth32Float + CompareGreater) to eliminate medium/far-range Z-fighting.
	// Asymmetric uses TanLeft/TanRight/TanBottom/TanTop for perspective projections, or OrthoLeft/OrthoRight/OrthoBottom/OrthoTop for orthographic projections, instead of symmetric FOVY/OrthoHeight and Aspect.
	Asymmetric bool
	// TanLeft, TanRight, TanBottom, and TanTop are signed frustum edge tangents at unit distance (left = TanLeft*Near, etc., with TanLeft < TanRight and TanBottom < TanTop) when Kind is ProjectionPerspective and Asymmetric is true.
	TanLeft   float32
	TanRight  float32
	TanBottom float32
	TanTop    float32
	// OrthoLeft, OrthoRight, OrthoBottom, and OrthoTop are explicit view-space orthographic bounds (OrthoLeft < OrthoRight and OrthoBottom < OrthoTop) when Kind is ProjectionOrthographic and Asymmetric is true.
	OrthoLeft   float32
	OrthoRight  float32
	OrthoBottom float32
	OrthoTop    float32
	// CustomMatrix, when HasCustomMatrix is true, is returned directly by FullMatrix instead of building a projection from FOVY, OrthoHeight, or asymmetric bounds (for external XR projection matrices). Non-finite or singular matrices fall back to standard projection parameters.
	CustomMatrix    math3d.Mat4
	HasCustomMatrix bool
}

// PerspectiveProjection returns a perspective Projection configuration.
func PerspectiveProjection(fovY, aspect, near, far float32) Projection {
	return Projection{
		Kind:   ProjectionPerspective,
		FOVY:   fovY,
		Aspect: aspect,
		Near:   near,
		Far:    far,
	}
}

// PerspectiveReversedProjection returns a perspective Projection configured with ReversedZ enabled
// (near -> 1.0, far -> 0.0 in [0, 1] NDC depth).
func PerspectiveReversedProjection(fovY, aspect, near, far float32) Projection {
	p := PerspectiveProjection(fovY, aspect, near, far)
	p.ReversedZ = true
	return p
}

// OrthographicProjection returns an orthographic Projection configuration.
func OrthographicProjection(orthoHeight, aspect, near, far float32) Projection {
	return Projection{
		Kind:        ProjectionOrthographic,
		OrthoHeight: orthoHeight,
		Aspect:      aspect,
		Near:        near,
		Far:         far,
	}
}

// OrthographicReversedProjection returns an orthographic Projection configured with ReversedZ enabled
// (near -> 1.0, far -> 0.0 in [0, 1] NDC depth).
func OrthographicReversedProjection(orthoHeight, aspect, near, far float32) Projection {
	p := OrthographicProjection(orthoHeight, aspect, near, far)
	p.ReversedZ = true
	return p
}

// WithReversedZ returns a copy of p with ReversedZ set to reversedZ.
func (p Projection) WithReversedZ(reversedZ bool) Projection {
	p.ReversedZ = reversedZ
	return p
}

// WithZoom returns a copy of p with Zoom set to zoom.
func (p Projection) WithZoom(zoom float32) Projection {
	p.Zoom = zoom
	return p
}

// AsymmetricOrthographicProjection returns an orthographic Projection configured with explicit view-space bounds (left < right and bottom < top).
func AsymmetricOrthographicProjection(left, right, bottom, top, near, far float32) Projection {
	return Projection{
		Kind:        ProjectionOrthographic,
		Asymmetric:  true,
		OrthoLeft:   left,
		OrthoRight:  right,
		OrthoBottom: bottom,
		OrthoTop:    top,
		Near:        near,
		Far:         far,
	}
}

// AsymmetricOrthographicReversedProjection returns an asymmetric orthographic Projection with ReversedZ enabled (near -> 1.0, far -> 0.0 in [0, 1] NDC depth).
func AsymmetricOrthographicReversedProjection(left, right, bottom, top, near, far float32) Projection {
	p := AsymmetricOrthographicProjection(left, right, bottom, top, near, far)
	p.ReversedZ = true
	return p
}

// AsymmetricPerspectiveProjection returns a perspective Projection configured with explicit frustum edge tangents at unit distance (left = tanLeft*near, right = tanRight*near, bottom = tanBottom*near, top = tanTop*near). Left and bottom edges on the negative side of the optical axis use negative tangents, matching OpenXR XrFovf tangent conventions (tanLeft < tanRight and tanBottom < tanTop).
func AsymmetricPerspectiveProjection(tanLeft, tanRight, tanBottom, tanTop, near, far float32) Projection {
	return Projection{
		Kind:       ProjectionPerspective,
		Asymmetric: true,
		TanLeft:    tanLeft,
		TanRight:   tanRight,
		TanBottom:  tanBottom,
		TanTop:     tanTop,
		Near:       near,
		Far:        far,
	}
}

// AsymmetricPerspectiveReversedProjection returns an asymmetric perspective Projection with ReversedZ enabled (near -> 1.0, far -> 0.0 in [0, 1] NDC depth).
func AsymmetricPerspectiveReversedProjection(tanLeft, tanRight, tanBottom, tanTop, near, far float32) Projection {
	p := AsymmetricPerspectiveProjection(tanLeft, tanRight, tanBottom, tanTop, near, far)
	p.ReversedZ = true
	return p
}

// AsymmetricPerspectiveFromAngles returns an asymmetric perspective Projection from signed frustum half-angles in radians (matching OpenXR XrFovf: left < right, bottom < top, each strictly within (-pi/2, pi/2)). If any angle is out of range, non-finite, or inverted, the returned projection falls back cleanly in Matrix/FullMatrix to default symmetric perspective parameters.
func AsymmetricPerspectiveFromAngles(left, right, bottom, top, near, far float32) Projection {
	p := Projection{
		Kind:       ProjectionPerspective,
		Asymmetric: true,
		Near:       near,
		Far:        far,
	}
	_ = p.SetAsymmetricAngles(left, right, bottom, top)
	return p
}

// CustomProjection returns a Projection whose FullMatrix uses m directly (with near, far, and reversedZ recorded for depth-range consumers such as clustered lighting and shadow cascades). If m is non-finite or singular, FullMatrix falls back to standard perspective defaults.
func CustomProjection(m math3d.Mat4, near, far float32, reversedZ bool) Projection {
	return Projection{
		Kind:            ProjectionPerspective,
		Near:            near,
		Far:             far,
		ReversedZ:       reversedZ,
		CustomMatrix:    m,
		HasCustomMatrix: true,
	}
}

// SetAsymmetricTangents validates and sets explicit perspective frustum tangents (tanLeft < tanRight, tanBottom < tanTop, all finite) on p, enabling Asymmetric and clearing HasCustomMatrix. Returns an error and leaves p unchanged if any bound is invalid.
func (p *Projection) SetAsymmetricTangents(tanLeft, tanRight, tanBottom, tanTop float32) error {
	if p == nil {
		return fmt.Errorf("scene3d: nil projection")
	}
	if !finite32(tanLeft) || !finite32(tanRight) || !finite32(tanBottom) || !finite32(tanTop) {
		return fmt.Errorf("scene3d: asymmetric frustum tangents (%g, %g, %g, %g) must be finite", tanLeft, tanRight, tanBottom, tanTop)
	}
	if tanLeft >= tanRight || tanBottom >= tanTop {
		return fmt.Errorf("scene3d: asymmetric frustum tangents (%g, %g, %g, %g) require tanLeft < tanRight and tanBottom < tanTop", tanLeft, tanRight, tanBottom, tanTop)
	}
	p.Kind = ProjectionPerspective
	p.Asymmetric = true
	p.HasCustomMatrix = false
	p.TanLeft = tanLeft
	p.TanRight = tanRight
	p.TanBottom = tanBottom
	p.TanTop = tanTop
	return nil
}

// SetAsymmetricAngles converts signed perspective frustum half-angles in radians (matching OpenXR XrFovf: left < right, bottom < top, each strictly within (-pi/2, pi/2)) to tangents and enables Asymmetric on p. Returns an error and leaves p unchanged if any angle is invalid.
func (p *Projection) SetAsymmetricAngles(left, right, bottom, top float32) error {
	if p == nil {
		return fmt.Errorf("scene3d: nil projection")
	}
	const maxHalfAngle = math.Pi*0.5 - 1e-6
	for _, a := range [...]float32{left, right, bottom, top} {
		if !finite32(a) || math.Abs(float64(a)) >= maxHalfAngle {
			return fmt.Errorf("scene3d: asymmetric frustum angles (%g, %g, %g, %g) must be finite and within (-pi/2, pi/2)", left, right, bottom, top)
		}
	}
	if left >= right || bottom >= top {
		return fmt.Errorf("scene3d: asymmetric frustum angles (%g, %g, %g, %g) require left < right and bottom < top", left, right, bottom, top)
	}
	return p.SetAsymmetricTangents(
		float32(math.Tan(float64(left))),
		float32(math.Tan(float64(right))),
		float32(math.Tan(float64(bottom))),
		float32(math.Tan(float64(top))),
	)
}

// SetAsymmetricOrthoBounds validates and sets explicit orthographic view-space bounds (left < right, bottom < top, all finite) on p, setting Kind to ProjectionOrthographic, enabling Asymmetric, and clearing HasCustomMatrix. Returns an error and leaves p unchanged if any bound is invalid.
func (p *Projection) SetAsymmetricOrthoBounds(left, right, bottom, top float32) error {
	if p == nil {
		return fmt.Errorf("scene3d: nil projection")
	}
	if !finite32(left) || !finite32(right) || !finite32(bottom) || !finite32(top) {
		return fmt.Errorf("scene3d: asymmetric orthographic bounds (%g, %g, %g, %g) must be finite", left, right, bottom, top)
	}
	if left >= right || bottom >= top {
		return fmt.Errorf("scene3d: asymmetric orthographic bounds (%g, %g, %g, %g) require left < right and bottom < top", left, right, bottom, top)
	}
	p.Kind = ProjectionOrthographic
	p.Asymmetric = true
	p.HasCustomMatrix = false
	p.OrthoLeft = left
	p.OrthoRight = right
	p.OrthoBottom = bottom
	p.OrthoTop = top
	return nil
}

func (p Projection) effectiveZoom() float32 {
	if !isFinitePos32(p.Zoom) {
		return 1
	}
	return p.Zoom
}

func (p Projection) validAsymmetricTangents() bool {
	return finite32(p.TanLeft) && finite32(p.TanRight) && finite32(p.TanBottom) && finite32(p.TanTop) &&
		p.TanLeft < p.TanRight && p.TanBottom < p.TanTop
}

func (p Projection) validAsymmetricOrthoBounds() bool {
	return finite32(p.OrthoLeft) && finite32(p.OrthoRight) && finite32(p.OrthoBottom) && finite32(p.OrthoTop) &&
		p.OrthoLeft < p.OrthoRight && p.OrthoBottom < p.OrthoTop
}

func (p Projection) effectiveRawTangents() (tanL, tanR, tanB, tanT float32) {
	if p.Asymmetric && p.validAsymmetricTangents() {
		return p.TanLeft, p.TanRight, p.TanBottom, p.TanTop
	}
	tanHalfY := float32(math.Tan(float64(p.FOVY) * 0.5))
	tanHalfX := tanHalfY * p.Aspect
	return -tanHalfX, tanHalfX, -tanHalfY, tanHalfY
}

func (p Projection) effectiveTangents() (tanL, tanR, tanB, tanT float32) {
	tanL, tanR, tanB, tanT = p.effectiveRawTangents()
	if z := p.effectiveZoom(); z != 1 {
		cx := (tanL + tanR) * 0.5
		dx := (tanR - tanL) * 0.5 / z
		cy := (tanB + tanT) * 0.5
		dy := (tanT - tanB) * 0.5 / z
		tanL, tanR = cx-dx, cx+dx
		tanB, tanT = cy-dy, cy+dy
	}
	return tanL, tanR, tanB, tanT
}

func (p Projection) effectiveRawOrthoBounds() (left, right, bottom, top float32) {
	if p.Asymmetric && p.validAsymmetricOrthoBounds() {
		return p.OrthoLeft, p.OrthoRight, p.OrthoBottom, p.OrthoTop
	}
	halfH := p.OrthoHeight * 0.5
	halfW := halfH * p.Aspect
	return -halfW, halfW, -halfH, halfH
}

func validCustomProjectionMatrix(m math3d.Mat4) bool {
	for _, v := range m {
		if !finite32(v) {
			return false
		}
	}
	_, ok := m.Inverse()
	return ok
}

// effective returns p with the defaults Matrix applies filled in: Aspect 1 when not positive or non-finite; for a perspective projection FOVY 60 degrees when not positive or non-finite, Near 0.1 when not positive or non-finite, and invalid Asymmetric tangents replaced by symmetric tangents from FOVY/Aspect; for an orthographic one OrthoHeight 2 when not positive or non-finite and Near, Far 0.1, 1000 when both are zero; under either kind Far Near+1000 when it is not beyond Near (preserving +Inf Far for ReversedZ perspective); and ShiftX/ShiftY and Jitter components 0 when non-finite.
func (p Projection) effective() Projection {
	if !isFinitePos32(p.Aspect) {
		p.Aspect = 1
	}
	p.ShiftX = finiteOrZero32(p.ShiftX)
	p.ShiftY = finiteOrZero32(p.ShiftY)
	p.Jitter.X = finiteOrZero32(p.Jitter.X)
	p.Jitter.Y = finiteOrZero32(p.Jitter.Y)
	switch p.Kind {
	case ProjectionOrthographic:
		if !isFinitePos32(p.OrthoHeight) {
			p.OrthoHeight = 2
		}
		if !finite32(p.Near) {
			p.Near = 0.1
		}
		if p.Near == 0 && p.Far == 0 {
			p.Near, p.Far = 0.1, 1000
		} else if !finite32(p.Far) || p.Far <= p.Near {
			p.Far = p.Near + 1000
		}
		if p.Asymmetric && !p.validAsymmetricOrthoBounds() {
			halfH := p.OrthoHeight * 0.5
			halfW := halfH * p.Aspect
			p.OrthoLeft, p.OrthoRight = -halfW, halfW
			p.OrthoBottom, p.OrthoTop = -halfH, halfH
		}
	default:
		if !isFinitePos32(p.FOVY) {
			p.FOVY = math3d.DegToRad(60)
		}
		if !isFinitePos32(p.Near) {
			p.Near = 0.1
		}
		if !(p.ReversedZ && math.IsInf(float64(p.Far), 1)) {
			if !finite32(p.Far) || p.Far <= p.Near {
				p.Far = p.Near + 1000
			}
		}
		if p.Asymmetric && !p.validAsymmetricTangents() {
			tanHalfY := float32(math.Tan(float64(p.FOVY) * 0.5))
			tanHalfX := tanHalfY * p.Aspect
			p.TanLeft, p.TanRight = -tanHalfX, tanHalfX
			p.TanBottom, p.TanTop = -tanHalfY, tanHalfY
		}
	}
	return p
}

// FullMatrix builds the column-major projection matrix of the full frame for p using [0, 1] NDC depth, ignoring Region and Jitter. Fields left at zero or otherwise out of range take defaults: Aspect 1; FOVY 60 degrees and Near 0.1 for a perspective projection; OrthoHeight 2, and Near, Far 0.1, 1000 when both are zero, for an orthographic one; Far Near+1000 when it is not beyond Near (preserving +Inf Far when ReversedZ is true on perspective projections); and non-finite ShiftX/ShiftY become 0. When HasCustomMatrix is true and CustomMatrix is finite and invertible, FullMatrix returns CustomMatrix directly. When Asymmetric is true on a perspective projection, TanLeft/TanRight/TanBottom/TanTop define the unit-distance frustum bounds via math3d.PerspectiveOffCenter (or PerspectiveOffCenterReversedZO when ReversedZ is true). When ShiftX and ShiftY are non-zero, the projection window shifts by ShiftX*s horizontally and ShiftY*s vertically, where s is the larger dimension of the near-plane (perspective) or view-plane (orthographic) window.
func (p Projection) FullMatrix() math3d.Mat4 {
	if p.HasCustomMatrix && validCustomProjectionMatrix(p.CustomMatrix) {
		return p.CustomMatrix
	}
	e := p.effective()
	zoom := e.effectiveZoom()
	switch e.Kind {
	case ProjectionOrthographic:
		var left, right, bottom, top float32
		if e.Asymmetric {
			left, right, bottom, top = e.OrthoLeft, e.OrthoRight, e.OrthoBottom, e.OrthoTop
			if zoom != 1 {
				cx := (left + right) * 0.5
				dx := (right - left) * 0.5 / zoom
				cy := (bottom + top) * 0.5
				dy := (top - bottom) * 0.5 / zoom
				left, right = cx-dx, cx+dx
				bottom, top = cy-dy, cy+dy
			}
		} else {
			halfH := e.OrthoHeight * 0.5
			halfW := halfH * e.Aspect
			if zoom != 1 {
				halfH /= zoom
				halfW /= zoom
			}
			left, right = -halfW, halfW
			bottom, top = -halfH, halfH
		}
		if e.ShiftX != 0 || e.ShiftY != 0 {
			s := max(right-left, top-bottom)
			dx, dy := e.ShiftX*s, e.ShiftY*s
			left += dx
			right += dx
			bottom += dy
			top += dy
		}
		if !finite32(left) || !finite32(right) || !(left < right) || !finite32(bottom) || !finite32(top) || !(bottom < top) {
			halfH := e.OrthoHeight * 0.5
			halfW := halfH * e.Aspect
			left, right, bottom, top = -halfW, halfW, -halfH, halfH
		}
		if e.ReversedZ {
			return math3d.OrthoReversedZO(left, right, bottom, top, e.Near, e.Far)
		}
		return math3d.Ortho(left, right, bottom, top, e.Near, e.Far)
	default:
		if e.Asymmetric {
			tanL, tanR, tanB, tanT := e.effectiveTangents()
			left := tanL * e.Near
			right := tanR * e.Near
			bottom := tanB * e.Near
			top := tanT * e.Near
			if e.ShiftX != 0 || e.ShiftY != 0 {
				s := max(right-left, top-bottom)
				dx, dy := e.ShiftX*s, e.ShiftY*s
				left += dx
				right += dx
				bottom += dy
				top += dy
			}
			if !finite32(left) || !finite32(right) || !(left < right) || !finite32(bottom) || !finite32(top) || !(bottom < top) {
				if e.ReversedZ {
					return math3d.PerspectiveReversedZO(e.FOVY, e.Aspect, e.Near, e.Far)
				}
				return math3d.Perspective(e.FOVY, e.Aspect, e.Near, e.Far)
			}
			if e.ReversedZ {
				return math3d.PerspectiveOffCenterReversedZO(left, right, bottom, top, e.Near, e.Far)
			}
			return math3d.PerspectiveOffCenter(left, right, bottom, top, e.Near, e.Far)
		}
		if e.ShiftX == 0 && e.ShiftY == 0 && zoom == 1 {
			if e.ReversedZ {
				return math3d.PerspectiveReversedZO(e.FOVY, e.Aspect, e.Near, e.Far)
			}
			return math3d.Perspective(e.FOVY, e.Aspect, e.Near, e.Far)
		}
		halfH := e.Near * float32(math.Tan(float64(e.FOVY)*0.5))
		if zoom != 1 {
			halfH /= zoom
		}
		halfW := halfH * e.Aspect
		var dx, dy float32
		if e.ShiftX != 0 || e.ShiftY != 0 {
			s := 2 * max(halfW, halfH)
			dx, dy = e.ShiftX*s, e.ShiftY*s
		}
		left, right, bottom, top := -halfW+dx, halfW+dx, -halfH+dy, halfH+dy
		if !finite32(left) || !finite32(right) || !(left < right) || !finite32(bottom) || !finite32(top) || !(bottom < top) {
			if e.ReversedZ {
				return math3d.PerspectiveReversedZO(e.FOVY, e.Aspect, e.Near, e.Far)
			}
			return math3d.Perspective(e.FOVY, e.Aspect, e.Near, e.Far)
		}
		if e.ReversedZ {
			return math3d.PerspectiveOffCenterReversedZO(left, right, bottom, top, e.Near, e.Far)
		}
		return math3d.PerspectiveOffCenter(left, right, bottom, top, e.Near, e.Far)
	}
}

// Matrix builds the column-major projection matrix for p using [0, 1] NDC depth: [Projection.FullMatrix], left-multiplied by the clip-space offset for Jitter and scale/offset that map Region to [-1, 1] in X and Y. Depth is untouched, and the same remap serves perspective and orthographic projections. Jitter applies in full-frame NDC before Region crops the frame, so a jittered region image matches the same rectangle of the jittered full frame. A full-frame Region (see [ProjectionRegion.IsFull]) with zero Jitter returns FullMatrix unchanged, and a Region that fails [ProjectionRegion.Validate] is ignored while any valid Jitter still applies; callers that take a region from outside validate it first. Non-finite Jitter components are treated as 0.
func (p Projection) Matrix() math3d.Mat4 {
	base := p.FullMatrix()
	jx, jy := finiteOrZero32(p.Jitter.X), finiteOrZero32(p.Jitter.Y)
	r := p.Region
	hasRegion := !r.IsFull() && r.Validate() == nil
	if !hasRegion && jx == 0 && jy == 0 {
		return base
	}
	sx, sy := float32(1), float32(1)
	var ox, oy float32
	if hasRegion {
		// Region X grows rightward like NDC X, so the region's clip-space center is MinX+MaxX-1. Region Y grows downward, against NDC Y, so its center is 1-(MinY+MaxY).
		sx, sy = 1/(r.MaxX-r.MinX), 1/(r.MaxY-r.MinY)
		ox = -(r.MinX + r.MaxX - 1) * sx
		oy = (r.MinY + r.MaxY - 1) * sy
	}
	if jx != 0 {
		ox += jx * sx
	}
	if jy != 0 {
		oy += jy * sy
	}
	remap := math3d.Mat4FromCols(math3d.Vec4{X: sx}, math3d.Vec4{Y: sy}, math3d.Vec4{Z: 1}, math3d.Vec4{X: ox, Y: oy, W: 1})
	return remap.Mul(base)
}

// Lerp interpolates from p (t=0) to b (t=1). When both projections share a Kind (and neither uses CustomMatrix), FOVY, OrthoHeight, Aspect, Near, Far, ShiftX, ShiftY and Jitter blend linearly between the values Matrix uses, so a field left at zero blends from its default rather than from zero. When either perspective endpoint is Asymmetric, both convert to unit-distance frustum tangents and blend linearly as Asymmetric. Region blends the same way, with the zero value standing for the full frame, and stays the zero value when both regions are full; when the Kinds differ or either uses CustomMatrix there is nothing between them to blend, so Lerp returns p for t < 1 and b from t = 1 on.
func (p Projection) Lerp(b Projection, t float32) Projection {
	if p.Kind != b.Kind || p.HasCustomMatrix || b.HasCustomMatrix {
		if t < 1 {
			return p
		}
		return b
	}
	p, b = p.effective(), b.effective()
	var region ProjectionRegion
	if !p.Region.IsFull() || !b.Region.IsFull() {
		pr, br := p.Region.orFull(), b.Region.orFull()
		region = ProjectionRegion{
			MinX: math3d.Lerp(pr.MinX, br.MinX, t),
			MinY: math3d.Lerp(pr.MinY, br.MinY, t),
			MaxX: math3d.Lerp(pr.MaxX, br.MaxX, t),
			MaxY: math3d.Lerp(pr.MaxY, br.MaxY, t),
		}
	}
	revZ := p.ReversedZ
	if t >= 1 {
		revZ = b.ReversedZ
	}
	var zoom float32
	if p.Zoom != 0 || b.Zoom != 0 {
		zoom = math3d.Lerp(p.effectiveZoom(), b.effectiveZoom(), t)
	}
	out := Projection{
		Kind:        p.Kind,
		FOVY:        math3d.Lerp(p.FOVY, b.FOVY, t),
		OrthoHeight: math3d.Lerp(p.OrthoHeight, b.OrthoHeight, t),
		Aspect:      math3d.Lerp(p.Aspect, b.Aspect, t),
		Near:        math3d.Lerp(p.Near, b.Near, t),
		Far:         math3d.Lerp(p.Far, b.Far, t),
		Zoom:        zoom,
		ShiftX:      math3d.Lerp(p.ShiftX, b.ShiftX, t),
		ShiftY:      math3d.Lerp(p.ShiftY, b.ShiftY, t),
		Region:      region,
		Jitter:      p.Jitter.Lerp(b.Jitter, t),
		ReversedZ:   revZ,
	}
	if p.Kind == ProjectionPerspective && (p.Asymmetric || b.Asymmetric) {
		pL, pR, pB, pT := p.effectiveRawTangents()
		bL, bR, bB, bT := b.effectiveRawTangents()
		out.Asymmetric = true
		out.TanLeft = math3d.Lerp(pL, bL, t)
		out.TanRight = math3d.Lerp(pR, bR, t)
		out.TanBottom = math3d.Lerp(pB, bB, t)
		out.TanTop = math3d.Lerp(pT, bT, t)
	} else if p.Kind == ProjectionOrthographic && (p.Asymmetric || b.Asymmetric) {
		pL, pR, pB, pT := p.effectiveRawOrthoBounds()
		bL, bR, bB, bT := b.effectiveRawOrthoBounds()
		out.Asymmetric = true
		out.OrthoLeft = math3d.Lerp(pL, bL, t)
		out.OrthoRight = math3d.Lerp(pR, bR, t)
		out.OrthoBottom = math3d.Lerp(pB, bB, t)
		out.OrthoTop = math3d.Lerp(pT, bT, t)
	}
	return out
}

// Camera defines a 3D viewpoint and projection.
//
// In right-handed Y-up space, an identity Rot looks down -Z with +X right and
// +Y up.
type Camera struct {
	Pos        math3d.Vec3
	Rot        math3d.Quat
	Projection Projection
	// LayerMask selects which [Node.Layer] bits this camera sees. Zero defaults
	// to [LayerAll] via [Camera.EffectiveLayerMask] so zero-valued Camera structs
	// render and query every layer unless restricted.
	LayerMask uint32
	// MotionBlur records the player's camera preference (save.CameraSettings.MotionBlur) for renderers that implement a motion-blur pass. Lerp takes it from the camera it blends toward.
	MotionBlur bool
}

// EffectiveLayerMask returns c.LayerMask, defaulting zero (or a nil receiver)
// to [LayerAll].
func (c *Camera) EffectiveLayerMask() uint32 {
	if c == nil || c.LayerMask == 0 {
		return LayerAll
	}
	return c.LayerMask
}

// ApplyCameraSettings applies the player's validated camera preferences to c: a perspective camera's FOVY takes FieldOfView, converted from degrees to radians, and MotionBlur is copied. An orthographic camera keeps its projection.
func (c *Camera) ApplyCameraSettings(settings save.CameraSettings) {
	if c == nil {
		return
	}
	settings.Validate()
	if c.Projection.Kind == ProjectionPerspective && !c.Projection.Asymmetric && !c.Projection.HasCustomMatrix {
		c.Projection.FOVY = math3d.DegToRad(float32(settings.FieldOfView))
	}
	c.MotionBlur = settings.MotionBlur
}

// NewPerspectiveCamera creates a perspective Camera looking down -Z.
func NewPerspectiveCamera(pos math3d.Vec3, fovY, aspect, near, far float32) *Camera {
	return &Camera{
		Pos:        pos,
		Rot:        math3d.QuatIdentity(),
		Projection: PerspectiveProjection(fovY, aspect, near, far),
		LayerMask:  LayerAll,
	}
}

// NewOrthographicCamera creates an orthographic Camera looking down -Z.
func NewOrthographicCamera(pos math3d.Vec3, orthoHeight, aspect, near, far float32) *Camera {
	return &Camera{
		Pos:        pos,
		Rot:        math3d.QuatIdentity(),
		Projection: OrthographicProjection(orthoHeight, aspect, near, far),
		LayerMask:  LayerAll,
	}
}

// LookAt orients the camera at its current Pos toward target with world up vector up.
func (c *Camera) LookAt(target, up math3d.Vec3) {
	c.Rot = math3d.LookRotation(target.Sub(c.Pos), up)
}

// SyncFromNode copies world position and rotation from node into c.
func (c *Camera) SyncFromNode(node *Node) {
	if node == nil {
		return
	}
	wt := node.WorldTransform()
	c.Pos = wt.Pos
	c.Rot = wt.Rot
}

// Forward returns the camera's unit world-space forward direction (-Z in local space).
func (c *Camera) Forward() math3d.Vec3 {
	return c.Rot.Norm().RotateVec3(math3d.Vec3Forward())
}

// Right returns the camera's unit world-space right direction (+X in local space).
func (c *Camera) Right() math3d.Vec3 {
	return c.Rot.Norm().RotateVec3(math3d.Vec3Right())
}

// Up returns the camera's unit world-space up direction (+Y in local space).
func (c *Camera) Up() math3d.Vec3 {
	return c.Rot.Norm().RotateVec3(math3d.Vec3Up())
}

// ViewMatrix returns the right-handed view matrix transforming world space into
// camera view space (inverse of the camera's rigid world transform).
func (c *Camera) ViewMatrix() math3d.Mat4 {
	q := c.Rot.Norm()
	r := q.RotateVec3(math3d.Vec3Right())
	u := q.RotateVec3(math3d.Vec3Up())
	b := q.RotateVec3(math3d.Vec3UnitZ()) // backward (-forward)
	return math3d.Mat4{
		r.X, u.X, b.X, 0,
		r.Y, u.Y, b.Y, 0,
		r.Z, u.Z, b.Z, 0,
		-r.Dot(c.Pos), -u.Dot(c.Pos), -b.Dot(c.Pos), 1,
	}
}

// Eye returns the camera's eye point in homogeneous world coordinates: (Pos, 1) for a perspective camera, and the direction toward the viewer (-Forward, 0) for an orthographic one, whose eye lies at infinity.
//
// A shader finds the unit vector from a world point p toward the viewer as normalize(eye.xyz - p*eye.w) under either projection.
func (c *Camera) Eye() math3d.Vec4 {
	if c.Projection.Kind == ProjectionOrthographic {
		return c.Forward().Neg().Vec4(0)
	}
	return c.Pos.Vec4(1)
}

// SetViewport sets Projection.Aspect to width / height, so the projection follows the drawable it renders into (call it from a GPU view's resize callback). It leaves the camera unchanged unless both sizes are positive and finite, so a NaN or infinite size never reaches the projection.
func (c *Camera) SetViewport(width, height float32) {
	if !validViewportSize(width) || !validViewportSize(height) {
		return
	}
	c.Projection.Aspect = width / height
}

// SetSubPixelJitter sets Projection.Jitter from a pixel offset (offsetX, offsetY) in a frame of size (width, height), using [ProjectionJitterFromPixels]. Positive offsetX shifts the rendered image right and positive offsetY shifts it down. Passing zero offsets or a non-positive or non-finite frame size clears the jitter to zero.
func (c *Camera) SetSubPixelJitter(offsetX, offsetY, width, height float32) {
	if c == nil {
		return
	}
	c.Projection.Jitter = ProjectionJitterFromPixels(offsetX, offsetY, width, height)
}

func validViewportSize(v float32) bool {
	return v > 0 && !math.IsInf(float64(v), 1)
}

// Lerp returns the camera between c (t=0) and b (t=1): Pos blends linearly, Rot by shortest-path spherical interpolation, and the projection by [Projection.Lerp].
//
// A game driven by gameloop.Loop keeps the camera from the previous update and draws prev.Lerp(cam, alpha) in Draw, so the view moves smoothly between fixed steps at any display rate.
func (c *Camera) Lerp(b *Camera, t float32) Camera {
	return Camera{
		Pos:        c.Pos.Lerp(b.Pos, t),
		Rot:        c.Rot.Slerp(b.Rot, t),
		Projection: c.Projection.Lerp(b.Projection, t),
		LayerMask:  b.LayerMask,
		MotionBlur: b.MotionBlur,
	}
}

// ProjMatrix returns the camera's projection matrix, [Projection.Matrix], which includes Jitter and renders only the projection's Region.
func (c *Camera) ProjMatrix() math3d.Mat4 {
	return c.Projection.Matrix()
}

// FullProjMatrix returns the camera's full-frame projection matrix, [Projection.FullMatrix], which ignores the projection's Region and Jitter. Decisions that must not change with the region or per-sample jitter, such as shadow cascade fitting, use it.
func (c *Camera) FullProjMatrix() math3d.Mat4 {
	return c.Projection.FullMatrix()
}

// ViewProj returns the combined projection-view matrix (Proj * View) including Jitter and the projection's Region. Frustum culling, ScreenRay and WorldToScreen use it.
func (c *Camera) ViewProj() math3d.Mat4 {
	return c.ProjMatrix().Mul(c.ViewMatrix())
}

// FullViewProj returns the combined full-frame projection-view matrix (FullProjMatrix * View), ignoring the projection's Region and Jitter. Decisions that size something by its share of the frame, such as LOD selection, use it.
func (c *Camera) FullViewProj() math3d.Mat4 {
	return c.FullProjMatrix().Mul(c.ViewMatrix())
}

// Frustum extracts the camera's 6-plane view frustum in world space.
func (c *Camera) Frustum() math3d.Frustum {
	f := math3d.FrustumFromMat4(c.ViewProj())
	if c.Projection.ReversedZ {
		f.Planes[math3d.FrustumNear], f.Planes[math3d.FrustumFar] = f.Planes[math3d.FrustumFar], f.Planes[math3d.FrustumNear]
	}
	return f
}

// ReflectedCamera holds the reflected camera view, Lengyel oblique-clipped
// projection, and world-space reflection metadata returned by
// [Camera.ReflectAcrossPlane].
//
// Because planar reflection across a mirror plane has determinant -1, View
// (mainView * Reflection) inverts triangle winding relative to a rigid camera;
// reflection render passes must invert face culling (for example gpu.CullFront
// instead of gpu.CullBack) while keeping the main pass untouched.
type ReflectedCamera struct {
	// Camera is a copy of the source camera positioned at the reflected eye with
	// reflected orientation and the source Projection parameters (ReversedZ,
	// Aspect, Near, Far, FOVY, OrthoHeight) preserved and CustomMatrix set to
	// ObliqueProj. Because Camera.ViewMatrix() is always proper right-handed
	// (det +1), reflection shaders should upload View, ObliqueProj, ViewProj,
	// and Eye rather than calling Camera.ViewMatrix().
	Camera Camera
	// Plane is the normalized world-space reflection plane (Normal · p + D = 0).
	Plane math3d.Plane
	// Reflection is the world-space Householder reflection matrix across Plane.
	Reflection math3d.Mat4
	// View is the reflected view matrix (mainView * Reflection, determinant -1).
	View math3d.Mat4
	// Proj is the source camera's projection matrix prior to oblique clipping.
	Proj math3d.Mat4
	// ObliqueProj is Proj with its near plane replaced by ClipPlaneView via
	// [math3d.ObliqueProjection].
	ObliqueProj math3d.Mat4
	// ViewProj is the combined reflected view-projection matrix (ObliqueProj * View).
	ViewProj math3d.Mat4
	// ClipPlaneView is Plane transformed into the reflected camera's view space
	// ((View^-1)^T * Plane), oriented so ClipPlaneView · p_view > 0 on the
	// visible side of Plane.
	ClipPlaneView math3d.Vec4
	// Eye is the homogeneous reflected eye point: (reflectedPos, 1) for a
	// perspective camera or (-reflectedForward, 0) for an orthographic camera.
	Eye math3d.Vec4
}

// Frustum extracts the 6-plane world-space frustum of the reflected camera
// (including its oblique near plane).
func (r ReflectedCamera) Frustum() math3d.Frustum {
	f := math3d.FrustumFromMat4(r.ViewProj)
	if r.Camera.Projection.ReversedZ {
		f.Planes[math3d.FrustumNear], f.Planes[math3d.FrustumFar] = f.Planes[math3d.FrustumFar], f.Planes[math3d.FrustumNear]
	}
	return f
}

// ReflectAcrossPlane computes the planar-reflected view and Lengyel oblique
// near-plane projection for c mirrored across plane (Normal · p + D = 0)
// without mutating c.
//
// It returns (ReflectedCamera{}, false) if c is nil, plane is degenerate or
// non-finite, c.Pos lies on or behind plane (SignedDist(c.Pos) <= 0), or the
// entire reflected frustum lies behind plane (for example when the camera looks
// completely away from the reflector).
func (c *Camera) ReflectAcrossPlane(plane math3d.Plane) (ReflectedCamera, bool) {
	if c == nil {
		return ReflectedCamera{}, false
	}
	if !finite32(plane.Normal.X) || !finite32(plane.Normal.Y) || !finite32(plane.Normal.Z) || !finite32(plane.D) {
		return ReflectedCamera{}, false
	}
	if plane.Normal.LenSq() <= 1e-12 {
		return ReflectedCamera{}, false
	}
	np := plane.Normalized()
	if !finite32(np.Normal.X) || !finite32(np.Normal.Y) || !finite32(np.Normal.Z) || !finite32(np.D) {
		return ReflectedCamera{}, false
	}
	dist := np.SignedDist(c.Pos)
	if !finite32(dist) || dist <= 1e-5 {
		return ReflectedCamera{}, false
	}

	reflMat := math3d.ReflectionMatrix(np)
	mainView := c.ViewMatrix()
	reflView := mainView.Mul(reflMat)
	invReflView, ok := reflView.Inverse()
	if !ok {
		return ReflectedCamera{}, false
	}

	planeVec := math3d.Vec4{X: np.Normal.X, Y: np.Normal.Y, Z: np.Normal.Z, W: np.D}
	clipPlaneView := invReflView.Transpose().MulVec4(planeVec)

	proj := c.ProjMatrix()
	if !obliqueClipPlaneActive(proj, clipPlaneView, c.Projection.ReversedZ) {
		return ReflectedCamera{}, false
	}
	obliqueProj := math3d.ObliqueProjection(proj, clipPlaneView, c.Projection.ReversedZ)
	viewProj := obliqueProj.Mul(reflView)

	reflPos := reflMat.TransformPoint(c.Pos)
	reflFwd := reflMat.TransformDir(c.Forward()).Norm()
	reflUp := reflMat.TransformDir(c.Up()).Norm()

	reflCam := *c
	reflCam.Pos = reflPos
	reflCam.Rot = math3d.LookRotation(reflFwd, reflUp)
	// Store ObliqueProj as CustomMatrix and clear Region/Jitter because proj
	// already includes them; keep FOVY, OrthoHeight, Aspect, Near, Far, and
	// ReversedZ intact for consumers inspecting Projection fields.
	reflCam.Projection.CustomMatrix = obliqueProj
	reflCam.Projection.HasCustomMatrix = true
	reflCam.Projection.Region = ProjectionRegion{}
	reflCam.Projection.Jitter = math3d.Vec2{}

	var eye math3d.Vec4
	if c.Projection.Kind == ProjectionOrthographic {
		eye = reflFwd.Neg().Vec4(0)
	} else {
		eye = reflPos.Vec4(1)
	}

	return ReflectedCamera{
		Camera:        reflCam,
		Plane:         np,
		Reflection:    reflMat,
		View:          reflView,
		Proj:          proj,
		ObliqueProj:   obliqueProj,
		ViewProj:      viewProj,
		ClipPlaneView: clipPlaneView,
		Eye:           eye,
	}, true
}

// obliqueClipPlaneActive reports whether clipPlaneView validly intersects or
// clips proj in the requested depth orientation (matching math3d.ObliqueProjection's
// cNDC.Z sign and positive far-corner C·Q checks).
func obliqueClipPlaneActive(proj math3d.Mat4, clipPlaneView math3d.Vec4, reversedZ bool) bool {
	if !finite32(clipPlaneView.X) || !finite32(clipPlaneView.Y) || !finite32(clipPlaneView.Z) || !finite32(clipPlaneView.W) {
		return false
	}
	nLen := math3d.Vec3{X: clipPlaneView.X, Y: clipPlaneView.Y, Z: clipPlaneView.Z}.Len()
	if !finite32(nLen) || nLen <= 1e-6 {
		return false
	}
	invN := 1 / nLen
	c := math3d.Vec4{
		X: clipPlaneView.X * invN,
		Y: clipPlaneView.Y * invN,
		Z: clipPlaneView.Z * invN,
		W: clipPlaneView.W * invN,
	}
	invP, ok := proj.Inverse()
	if !ok {
		return false
	}
	cNDC := invP.Transpose().MulVec4(c)
	if !finite32(cNDC.X) || !finite32(cNDC.Y) || !finite32(cNDC.Z) || !finite32(cNDC.W) {
		return false
	}
	if (!reversedZ && cNDC.Z <= 1e-6) || (reversedZ && cNDC.Z >= -1e-6) {
		return false
	}
	farZ := float32(1)
	if reversedZ {
		farZ = 0
	}
	maxFar := float32(math.Abs(float64(cNDC.X))+math.Abs(float64(cNDC.Y))) + farZ*cNDC.Z + cNDC.W
	return finite32(maxFar) && maxFar > 1e-6
}

// ScreenRay unprojects pixel coordinates (screenX, screenY) in a viewport of
// size (viewW, viewH) through the inverse ViewProj matrix into a world-space
// Ray with unit direction.
//
// Screen coordinates use (0, 0) at top-left and (viewW, viewH) at bottom-right.
// Works identically for both perspective and orthographic cameras.
//
// With a projection Region set, the viewport is the region image: screen coordinates are its pixels, not the full frame's.
func (c *Camera) ScreenRay(screenX, screenY, viewW, viewH float32) math3d.Ray {
	if viewW <= 0 || viewH <= 0 {
		return math3d.Ray{Origin: c.Pos, Dir: c.Forward()}
	}
	invVP, ok := c.ViewProj().Inverse()
	if !ok {
		return math3d.Ray{Origin: c.Pos, Dir: c.Forward()}
	}
	ndcX := (2*screenX)/viewW - 1
	ndcY := 1 - (2*screenY)/viewH
	nearZ, farZ := float32(0), float32(1)
	if c.Projection.ReversedZ {
		// Reversed-Z maps near -> 1 and far -> 0; sample Z = 0.5 as the second ray point
		// so infinite-far reversed projections avoid w = 0 at Z = 0.
		nearZ, farZ = 1, 0.5
	}
	nearPt := invVP.TransformPoint(math3d.Vec3{X: ndcX, Y: ndcY, Z: nearZ})
	farPt := invVP.TransformPoint(math3d.Vec3{X: ndcX, Y: ndcY, Z: farZ})
	dir := farPt.Sub(nearPt).Norm()
	return math3d.Ray{Origin: nearPt, Dir: dir}
}

// WorldToScreen projects a world-space point into viewport pixel coordinates
// (top-left origin), returning NDC depth in [0, 1] and whether the point lies
// within the camera frustum.
//
// With a projection Region set, the viewport is the region image: the result is in its pixels, not the full frame's, and visible reports whether the point lies inside the region.
func (c *Camera) WorldToScreen(worldPos math3d.Vec3, viewW, viewH float32) (screen math3d.Vec2, depth float32, visible bool) {
	clip := c.ViewProj().MulVec4(worldPos.Vec4(1))
	if clip.W <= 1e-6 {
		return math3d.Vec2{}, 0, false
	}
	invW := 1 / clip.W
	ndcX := clip.X * invW
	ndcY := clip.Y * invW
	ndcZ := clip.Z * invW
	sx := (ndcX + 1) * 0.5 * viewW
	sy := (1 - ndcY) * 0.5 * viewH
	inView := ndcX >= -1 && ndcX <= 1 && ndcY >= -1 && ndcY <= 1 && ndcZ >= 0 && ndcZ <= 1
	return math3d.Vec2{X: sx, Y: sy}, ndcZ, inView
}

var (
	defaultMinPitch = -math3d.DegToRad(89)
	defaultMaxPitch = math3d.DegToRad(89)
)

func pitchBounds(minP, maxP float32) (float32, float32) {
	if minP == 0 && maxP == 0 {
		return defaultMinPitch, defaultMaxPitch
	}
	if minP > maxP {
		minP, maxP = maxP, minP
	}
	return minP, maxP
}

func dampingAlpha(rate float32, dt time.Duration) float32 {
	if rate <= 0 || dt <= 0 {
		return 1
	}
	return float32(1 - math.Exp(-float64(rate)*dt.Seconds()))
}

// OrbitPanMode selects the plane in which [OrbitController.Pan] moves Target.
type OrbitPanMode uint8

const (
	// PanScreenSpace pans Target in the camera's local right/up plane (default).
	PanScreenSpace OrbitPanMode = iota
	// PanGroundPlane pans Target horizontally on the world XZ plane (MapControls style).
	PanGroundPlane
)

// OrbitController orbits a Camera around Target using spherical coordinates
// (Yaw, Pitch, Distance) with clamped pitch, optional azimuth clamps,
// auto-rotation, zoom limits, screen-space or ground-plane panning,
// orthographic OrthoHeight zooming, zoom-to-cursor, and optional exponential
// per-step damping.
type OrbitController struct {
	Target          math3d.Vec3
	Yaw             float32      // Radians around +Y (0 places camera at +Z looking down -Z)
	Pitch           float32      // Radians elevation above Target (clamped to [MinPitch, MaxPitch])
	Distance        float32      // Distance from Target (clamped to [MinDistance, MaxDistance])
	MinPitch        float32      // Defaults to -89° when MinPitch == MaxPitch == 0
	MaxPitch        float32      // Defaults to +89° when MinPitch == MaxPitch == 0
	MinYaw          float32      // Minimum azimuth in radians (clamping active when MinYaw < MaxYaw)
	MaxYaw          float32      // Maximum azimuth in radians (clamping active when MinYaw < MaxYaw)
	MinDistance     float32      // Minimum zoom distance (clamped >= 0.001)
	MaxDistance     float32      // Maximum zoom distance (<= 0 means unbounded)
	Damping         float32      // Exponential damping rate in 1/s (<= 0 disables damping)
	PanMode         OrbitPanMode // PanScreenSpace (default) or PanGroundPlane (MapControls)
	AutoRotate      bool         // Continuously orbits Yaw in Step/Update when true
	AutoRotateSpeed float32      // Radians per second when AutoRotate is true (defaults to 30°/s when 0)

	initialized      bool
	desiredTarget    math3d.Vec3
	desiredYaw       float32
	desiredPitch     float32
	desiredDistance  float32
	orthoRefDistance float32
	orthoRatio       float32
	orthoSynced      bool
	lastOrthoHeight  float32
	lastOrthoDist    float32
}

// NewOrbitController creates an OrbitController orbiting target at distance
// with default pitch limits [-89°, +89°] and zoom limits [0.1, 1000].
func NewOrbitController(target math3d.Vec3, distance float32) *OrbitController {
	c := &OrbitController{
		Target:      target,
		Distance:    distance,
		MinPitch:    defaultMinPitch,
		MaxPitch:    defaultMaxPitch,
		MinDistance: 0.1,
		MaxDistance: 1000,
	}
	c.ensureInit()
	return c
}

// NewMapController creates an [OrbitController] configured for horizontal
// map/terrain navigation (MapControls preset): [PanGroundPlane] XZ panning,
// pitch clamped to [0°, 89°] above the ground plane, initial 45° elevation,
// and zoom limits [0.1, 1000].
func NewMapController(target math3d.Vec3, distance float32) *OrbitController {
	c := &OrbitController{
		Target:      target,
		Pitch:       math3d.DegToRad(45),
		Distance:    distance,
		MinPitch:    0,
		MaxPitch:    defaultMaxPitch,
		MinDistance: 0.1,
		MaxDistance: 1000,
		PanMode:     PanGroundPlane,
	}
	c.ensureInit()
	return c
}

func (c *OrbitController) ensureInit() {
	if c.initialized {
		return
	}
	if !c.Target.IsFinite() {
		c.Target = math3d.Vec3Zero()
	}
	if !finite32(c.Yaw) {
		c.Yaw = 0
	}
	if !finite32(c.Pitch) {
		c.Pitch = 0
	}
	if !finite32(c.Distance) {
		c.Distance = 1
	}
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	c.MinPitch, c.MaxPitch = minP, maxP
	c.Yaw = c.clampYaw(c.Yaw)
	c.Pitch = math3d.Clamp(c.Pitch, c.MinPitch, c.MaxPitch)
	c.Distance = c.clampDistance(c.Distance)
	c.desiredTarget = c.Target
	c.desiredYaw = c.Yaw
	c.desiredPitch = c.Pitch
	c.desiredDistance = c.Distance
	c.orthoRefDistance = c.Distance
	c.initialized = true
}

func (c *OrbitController) hasYawBounds() bool {
	return finite32(c.MinYaw) && finite32(c.MaxYaw) && c.MinYaw < c.MaxYaw
}

func (c *OrbitController) clampYaw(yaw float32) float32 {
	if !finite32(yaw) {
		return 0
	}
	if c.hasYawBounds() {
		return math3d.Clamp(yaw, c.MinYaw, c.MaxYaw)
	}
	return yaw
}

func (c *OrbitController) clampDistance(d float32) float32 {
	minD := c.MinDistance
	if !finite32(minD) || minD < 1e-3 {
		minD = 1e-3
	}
	if !finite32(d) || d < minD {
		d = minD
	}
	if finite32(c.MaxDistance) && c.MaxDistance > 0 && d > c.MaxDistance {
		if c.MaxDistance < minD {
			return minD
		}
		d = c.MaxDistance
	}
	return d
}

func (c *OrbitController) noDamping() bool {
	return !finite32(c.Damping) || c.Damping <= 0
}

// Orbit adjusts the desired yaw and pitch by (deltaYaw, deltaPitch) radians,
// clamping pitch to [MinPitch, MaxPitch] and yaw to [MinYaw, MaxYaw] when
// MinYaw < MaxYaw. Non-finite deltas are ignored. When Damping <= 0, current
// angles update immediately.
func (c *OrbitController) Orbit(deltaYaw, deltaPitch float32) {
	if c == nil || !finite32(deltaYaw) || !finite32(deltaPitch) {
		return
	}
	c.ensureInit()
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	c.desiredYaw = c.clampYaw(c.desiredYaw + deltaYaw)
	c.desiredPitch = math3d.Clamp(c.desiredPitch+deltaPitch, minP, maxP)
	if c.noDamping() {
		c.Yaw = c.desiredYaw
		c.Pitch = c.desiredPitch
	}
}

// Zoom adjusts the desired orbit distance by delta (positive zooms out,
// negative zooms in), clamped to [MinDistance, MaxDistance]. Non-finite deltas
// are ignored.
func (c *OrbitController) Zoom(delta float32) {
	if c == nil || !finite32(delta) {
		return
	}
	c.ensureInit()
	c.desiredDistance = c.clampDistance(c.desiredDistance + delta)
	if c.noDamping() {
		c.Distance = c.desiredDistance
	}
}

// ZoomBy scales the desired orbit distance by 1/factor: factor > 1 zooms in,
// 0 < factor < 1 zooms out. Non-finite or non-positive factors are ignored.
func (c *OrbitController) ZoomBy(factor float32) {
	if c == nil || !isFinitePos32(factor) {
		return
	}
	c.ensureInit()
	c.desiredDistance = c.clampDistance(c.desiredDistance / factor)
	if c.noDamping() {
		c.Distance = c.desiredDistance
	}
}

// SetDistance sets the desired orbit distance, clamped to [MinDistance, MaxDistance].
// Non-finite distances are ignored.
func (c *OrbitController) SetDistance(distance float32) {
	if c == nil || !finite32(distance) {
		return
	}
	c.ensureInit()
	c.desiredDistance = c.clampDistance(distance)
	if c.noDamping() {
		c.Distance = c.desiredDistance
	}
}

// SetTarget updates the desired orbit target. Non-finite targets are ignored.
func (c *OrbitController) SetTarget(target math3d.Vec3) {
	if c == nil || !target.IsFinite() {
		return
	}
	c.ensureInit()
	c.desiredTarget = target
	if c.noDamping() {
		c.Target = c.desiredTarget
	}
}

// SetAngles sets the desired yaw and pitch in radians, clamping pitch and
// optional yaw bounds. Non-finite angles are ignored.
func (c *OrbitController) SetAngles(yaw, pitch float32) {
	if c == nil || !finite32(yaw) || !finite32(pitch) {
		return
	}
	c.ensureInit()
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	c.desiredYaw = c.clampYaw(yaw)
	c.desiredPitch = math3d.Clamp(pitch, minP, maxP)
	if c.noDamping() {
		c.Yaw = c.desiredYaw
		c.Pitch = c.desiredPitch
	}
}

// Pan shifts the orbit target in either the camera's local right/up plane
// ([PanScreenSpace], default) or the horizontal XZ ground plane
// ([PanGroundPlane]). Non-finite deltas are ignored.
func (c *OrbitController) Pan(deltaRight, deltaUp float32) {
	if c == nil || !finite32(deltaRight) || !finite32(deltaUp) {
		return
	}
	c.ensureInit()
	var right, up math3d.Vec3
	if c.PanMode == PanGroundPlane {
		right, up = orbitGroundBasis(c.desiredYaw)
	} else {
		right, up = orbitBasis(c.desiredYaw, c.desiredPitch)
	}
	c.desiredTarget = c.desiredTarget.Add(right.Scale(deltaRight)).Add(up.Scale(deltaUp))
	if c.noDamping() {
		c.Target = c.desiredTarget
	}
}

// ZoomToCursor zooms by factor (factor > 1 zooms in, 0 < factor < 1 zooms out)
// while keeping the world point under viewport pixel (screenX, screenY)
// anchored on the target plane (horizontal XZ plane through Target when
// PanMode == PanGroundPlane, or camera-facing plane through Target when
// PanMode == PanScreenSpace). In PanGroundPlane mode, if the cursor ray misses
// the ground plane in front of the camera (above the horizon or grazing), the
// camera zooms in place without shifting Target off the ground plane. Works
// for both perspective and orthographic cameras. Non-finite or invalid
// arguments are ignored.
func (c *OrbitController) ZoomToCursor(cam *Camera, screenX, screenY, viewW, viewH, factor float32) {
	if c == nil || cam == nil || !isFinitePos32(factor) || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(screenX) || !finite32(screenY) {
		return
	}
	if factor == 1 {
		return
	}
	c.ensureInit()

	oldDist := c.clampDistance(c.desiredDistance)
	newDist := c.clampDistance(oldDist / factor)
	if newDist == oldDist {
		return
	}
	ratio := newDist / oldDist

	// Build a temporary camera matching the controller's desired pose so repeated
	// ZoomToCursor calls before Apply stay accurate.
	beforeCam := *cam
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	yaw := c.clampYaw(c.desiredYaw)
	pitch := math3d.Clamp(c.desiredPitch, minP, maxP)
	offset := orbitOffset(yaw, pitch, oldDist)
	beforeCam.Pos = c.desiredTarget.Add(offset)
	beforeCam.Rot = math3d.LookRotation(offset.Neg(), math3d.Vec3Up())
	if beforeCam.Projection.Kind == ProjectionOrthographic {
		oldH := c.projectedOrthoHeight(cam, oldDist)
		newH := c.projectedOrthoHeight(cam, newDist)
		beforeCam.Projection.OrthoHeight = oldH
		if oldH <= 0 || newH == oldH {
			ratio = 1
		} else {
			ratio = newH / oldH
		}
	}

	if ratio != 1 {
		ray := beforeCam.ScreenRay(screenX, screenY, viewW, viewH)
		var plane math3d.Plane
		hit := false
		var t float32
		if c.PanMode == PanGroundPlane {
			plane = math3d.PlaneFromPointNormal(c.desiredTarget, math3d.Vec3Up())
			if math.Abs(float64(ray.Dir.Dot(plane.Normal))) >= 0.02 {
				t, hit = ray.IntersectPlane(plane)
			}
		} else {
			plane = math3d.PlaneFromPointNormal(c.desiredTarget, beforeCam.Forward().Neg())
			t, hit = ray.IntersectPlane(plane)
		}
		if hit && finite32(t) {
			anchor := ray.At(t)
			if anchor.IsFinite() {
				c.desiredTarget = anchor.Add(c.desiredTarget.Sub(anchor).Scale(ratio))
			}
		}
	}

	c.desiredDistance = newDist
	if c.noDamping() {
		c.Target = c.desiredTarget
		c.Distance = c.desiredDistance
	}
}

func (c *OrbitController) projectedOrthoHeight(cam *Camera, dist float32) float32 {
	curH := cam.Projection.effective().OrthoHeight
	if !c.orthoSynced {
		refDist := c.orthoRefDistance
		if !isFinitePos32(refDist) {
			refDist = dist
		}
		ratio := curH / refDist
		return max(dist*ratio, 1e-4)
	}
	if math.Abs(float64(curH-c.lastOrthoHeight)) > 1e-4 && isFinitePos32(c.lastOrthoDist) {
		return max(dist*(curH/c.lastOrthoDist), 1e-4)
	}
	return max(dist*c.orthoRatio, 1e-4)
}

func (c *OrbitController) applyOrthoHeight(cam *Camera, dist float32) {
	if cam.Projection.Kind != ProjectionOrthographic {
		return
	}
	curH := cam.Projection.effective().OrthoHeight
	if !c.orthoSynced {
		refDist := c.orthoRefDistance
		if !isFinitePos32(refDist) {
			refDist = dist
		}
		c.orthoRatio = curH / refDist
		c.orthoSynced = true
	} else if math.Abs(float64(curH-c.lastOrthoHeight)) > 1e-4 && isFinitePos32(c.lastOrthoDist) {
		c.orthoRatio = curH / c.lastOrthoDist
	}
	newH := max(dist*c.orthoRatio, 1e-4)
	cam.Projection.OrthoHeight = newH
	c.lastOrthoHeight = newH
	c.lastOrthoDist = dist
}

// Snap immediately sets current Target, Yaw, Pitch, and Distance to their
// desired values with no damping lag.
func (c *OrbitController) Snap() {
	if c == nil {
		return
	}
	c.ensureInit()
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	c.desiredYaw = c.clampYaw(c.desiredYaw)
	c.desiredPitch = math3d.Clamp(c.desiredPitch, minP, maxP)
	c.desiredDistance = c.clampDistance(c.desiredDistance)
	c.Target = c.desiredTarget
	c.Yaw = c.desiredYaw
	c.Pitch = c.desiredPitch
	c.Distance = c.desiredDistance
}

// Step advances auto-rotation and orbit damping by dt. Call this inside
// gameloop.Loop.Update.
func (c *OrbitController) Step(dt time.Duration) {
	if c == nil {
		return
	}
	c.ensureInit()
	if c.AutoRotate && dt > 0 {
		speed := c.AutoRotateSpeed
		if !finite32(speed) {
			speed = 0
		} else if speed == 0 {
			speed = math3d.DegToRad(30)
		}
		c.desiredYaw = c.clampYaw(c.desiredYaw + speed*float32(dt.Seconds()))
	}
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	c.desiredYaw = c.clampYaw(c.desiredYaw)
	c.desiredPitch = math3d.Clamp(c.desiredPitch, minP, maxP)
	c.desiredDistance = c.clampDistance(c.desiredDistance)
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Snap()
		return
	}
	if dt <= 0 {
		return
	}
	alpha := dampingAlpha(c.Damping, dt)
	c.Target = c.Target.Lerp(c.desiredTarget, alpha)
	c.Yaw = c.clampYaw(math3d.Lerp(c.Yaw, c.desiredYaw, alpha))
	c.Pitch = math3d.Clamp(math3d.Lerp(c.Pitch, c.desiredPitch, alpha), minP, maxP)
	c.Distance = c.clampDistance(math3d.Lerp(c.Distance, c.desiredDistance, alpha))
}

// Apply writes the controller's current pose into cam. When cam uses an
// orthographic projection, cam.Projection.OrthoHeight scales proportionally
// with Distance.
func (c *OrbitController) Apply(cam *Camera) {
	if c == nil || cam == nil {
		return
	}
	c.ensureInit()
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	yaw := c.clampYaw(c.Yaw)
	pitch := math3d.Clamp(c.Pitch, minP, maxP)
	dist := c.clampDistance(c.Distance)
	offset := orbitOffset(yaw, pitch, dist)
	cam.Pos = c.Target.Add(offset)
	cam.Rot = math3d.LookRotation(offset.Neg(), math3d.Vec3Up())
	c.applyOrthoHeight(cam, dist)
}

// Update advances auto-rotation and damping by dt and applies the resulting
// pose to cam.
func (c *OrbitController) Update(cam *Camera, dt time.Duration) {
	if c == nil {
		return
	}
	c.Step(dt)
	c.Apply(cam)
}

func orbitOffset(yaw, pitch, distance float32) math3d.Vec3 {
	sp, cp := math.Sincos(float64(pitch))
	sy, cy := math.Sincos(float64(yaw))
	horiz := float64(distance) * cp
	return math3d.Vec3{
		X: float32(horiz * sy),
		Y: float32(float64(distance) * sp),
		Z: float32(horiz * cy),
	}
}

func orbitBasis(yaw, pitch float32) (right, up math3d.Vec3) {
	offset := orbitOffset(yaw, pitch, 1)
	rot := math3d.LookRotation(offset.Neg(), math3d.Vec3Up())
	return rot.RotateVec3(math3d.Vec3Right()), rot.RotateVec3(math3d.Vec3Up())
}

func orbitGroundBasis(yaw float32) (right, forward math3d.Vec3) {
	sy, cy := math.Sincos(float64(yaw))
	right = math3d.Vec3{X: float32(cy), Z: float32(-sy)}
	forward = math3d.Vec3{X: float32(-sy), Z: float32(-cy)}
	return right, forward
}

// FPSController implements a first-person camera controller with yaw/pitch
// orientation, clamped pitch, and local forward/right/up movement.
type FPSController struct {
	Pos       math3d.Vec3
	Yaw       float32 // Radians around +Y (0 faces -Z)
	Pitch     float32 // Radians around local +X (positive looks up)
	MinPitch  float32 // Defaults to -89° when MinPitch == MaxPitch == 0
	MaxPitch  float32 // Defaults to +89° when MinPitch == MaxPitch == 0
	MoveSpeed float32 // Speed multiplier in units/second (defaults to 1 when <= 0)
	Grounded  bool    // When true, forward/right move on the horizontal XZ plane and up moves along +Y
	// MaxLookDelta, when positive, drops any single Look call whose |deltaYaw|
	// or |deltaPitch| exceeds it (in radians), guarding against pointer-warp or
	// window-focus-switch spikes. Zero disables the guard.
	MaxLookDelta float32
	CameraBob    float32 // Player-controlled bob strength, normalized to [0, 1].
	CameraSway   float32 // Player-controlled sway strength, normalized to [0, 1].
}

// ApplyCameraSettings stores the player's validated camera bob and sway strengths for the game's head-bob and sway code to scale its motion by; the controller itself does not bob or sway.
func (c *FPSController) ApplyCameraSettings(settings save.CameraSettings) {
	if c == nil {
		return
	}
	settings.Validate()
	c.CameraBob = float32(settings.CameraBob)
	c.CameraSway = float32(settings.CameraSway)
}

// NewFPSController creates an FPSController at pos with pitch clamped to [-89°, +89°].
func NewFPSController(pos math3d.Vec3) *FPSController {
	return &FPSController{
		Pos:       pos,
		MinPitch:  defaultMinPitch,
		MaxPitch:  defaultMaxPitch,
		MoveSpeed: 1,
	}
}

// NewFlyController creates an ungrounded [FPSController] positioned at pos
// looking toward target, with [FPSController.MaxLookDelta] set to 0.6 radians
// to ignore bogus pointer spikes across window focus changes.
func NewFlyController(pos, target math3d.Vec3) *FPSController {
	c := NewFPSController(pos)
	c.MaxLookDelta = 0.6
	c.LookAt(target)
	return c
}

// LookAt sets Yaw and Pitch so the controller faces target from Pos, clamping
// Pitch to [MinPitch, MaxPitch]. Degenerate or non-finite targets are ignored.
func (c *FPSController) LookAt(target math3d.Vec3) {
	if c == nil {
		return
	}
	d := target.Sub(c.Pos)
	lenSq := float64(d.LenSq())
	if math.IsNaN(lenSq) || math.IsInf(lenSq, 0) || lenSq <= 1e-12 {
		return
	}
	dir := d.Norm()
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	if float64(dir.X)*float64(dir.X)+float64(dir.Z)*float64(dir.Z) > 1e-12 {
		c.Yaw = float32(math.Atan2(float64(-dir.X), float64(-dir.Z)))
	}
	c.Pitch = math3d.Clamp(float32(math.Asin(float64(math3d.Clamp(dir.Y, -1, 1)))), minP, maxP)
}

// Look adjusts Yaw and Pitch by (deltaYaw, deltaPitch) radians, clamping Pitch
// to [MinPitch, MaxPitch]. Non-finite deltas are ignored, and when
// [FPSController.MaxLookDelta] > 0, calls whose |deltaYaw| or |deltaPitch|
// exceed MaxLookDelta are ignored.
func (c *FPSController) Look(deltaYaw, deltaPitch float32) {
	if c == nil {
		return
	}
	dy, dp := float64(deltaYaw), float64(deltaPitch)
	if math.IsNaN(dy) || math.IsInf(dy, 0) || math.IsNaN(dp) || math.IsInf(dp, 0) {
		return
	}
	if c.MaxLookDelta > 0 && (math.Abs(dy) > float64(c.MaxLookDelta) || math.Abs(dp) > float64(c.MaxLookDelta)) {
		return
	}
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	c.Yaw += deltaYaw
	c.Pitch = math3d.Clamp(c.Pitch+deltaPitch, minP, maxP)
}

// Rotation returns the unit orientation quaternion for (Yaw, Pitch).
func (c *FPSController) Rotation() math3d.Quat {
	minP, maxP := pitchBounds(c.MinPitch, c.MaxPitch)
	pitch := math3d.Clamp(c.Pitch, minP, maxP)
	return math3d.QuatFromEuler(pitch, c.Yaw, 0)
}

// Forward returns the controller's local unit forward vector.
func (c *FPSController) Forward() math3d.Vec3 {
	return c.Rotation().RotateVec3(math3d.Vec3Forward())
}

// Right returns the controller's local unit right vector.
func (c *FPSController) Right() math3d.Vec3 {
	return c.Rotation().RotateVec3(math3d.Vec3Right())
}

// Up returns the controller's local unit up vector.
func (c *FPSController) Up() math3d.Vec3 {
	return c.Rotation().RotateVec3(math3d.Vec3Up())
}

// Move translates Pos along the controller's local forward, right, and up axes
// scaled by MoveSpeed and dt.
func (c *FPSController) Move(forward, right, up float32, dt time.Duration) {
	if dt <= 0 {
		return
	}
	speed := c.MoveSpeed
	if speed <= 0 {
		speed = 1
	}
	scale := speed * float32(dt.Seconds())

	var fwdAxis, rightAxis, upAxis math3d.Vec3
	if c.Grounded {
		yawRot := math3d.QuatFromEuler(0, c.Yaw, 0)
		fwdAxis = yawRot.RotateVec3(math3d.Vec3Forward())
		rightAxis = yawRot.RotateVec3(math3d.Vec3Right())
		upAxis = math3d.Vec3Up()
	} else {
		rot := c.Rotation()
		fwdAxis = rot.RotateVec3(math3d.Vec3Forward())
		rightAxis = rot.RotateVec3(math3d.Vec3Right())
		upAxis = rot.RotateVec3(math3d.Vec3Up())
	}

	delta := fwdAxis.Scale(forward).Add(rightAxis.Scale(right)).Add(upAxis.Scale(up))
	c.Pos = c.Pos.Add(delta.Scale(scale))
}

// Apply writes the controller's current Pos and Rotation into cam.
func (c *FPSController) Apply(cam *Camera) {
	if cam == nil {
		return
	}
	cam.Pos = c.Pos
	cam.Rot = c.Rotation()
}

// ThirdPersonController follows a moving target position and facing direction
// with configurable offset, trailing distance, height, look-ahead, exponential
// per-step smoothing, and optional raycast obstruction pullback.
type ThirdPersonController struct {
	// Offset shifts the target pivot in target-local coordinates (+X right, +Y up, +Z forward).
	Offset math3d.Vec3
	// Distance is the trailing distance behind the target pivot.
	Distance float32
	// Height is the vertical elevation above the target pivot.
	Height float32
	// LookAhead shifts the look point forward along target facing from the pivot.
	LookAhead float32
	// PositionSmoothing is the exponential smoothing rate (1/s) for camera Pos (<= 0 snaps).
	PositionSmoothing float32
	// LookSmoothing is the exponential smoothing rate (1/s) for LookTarget (<= 0 snaps).
	LookSmoothing float32
	// ObstructionPadding keeps the pulled-back camera this distance in front of an obstacle.
	ObstructionPadding float32
	// MinDistance is the closest distance the camera pulls to the pivot when obstructed.
	MinDistance float32
	// ObstructionCheck tests the segment from the target pivot (from) to the camera
	// position (to). When obstructed, it returns the normalized hit fraction t in [0, 1]
	// along from->to and true.
	ObstructionCheck func(from, to math3d.Vec3) (float32, bool)

	// Pos is the current world-space camera position.
	Pos math3d.Vec3
	// LookTarget is the current world-space point the camera is looking at.
	LookTarget math3d.Vec3
	CameraBob  float32 // Player-controlled bob strength, normalized to [0, 1].
	CameraSway float32 // Player-controlled sway strength, normalized to [0, 1].
}

// ApplyCameraSettings stores the player's validated camera bob and sway strengths for the game's head-bob and sway code to scale its motion by; the controller itself does not bob or sway.
func (c *ThirdPersonController) ApplyCameraSettings(settings save.CameraSettings) {
	if c == nil {
		return
	}
	settings.Validate()
	c.CameraBob = float32(settings.CameraBob)
	c.CameraSway = float32(settings.CameraSway)
}

// NewThirdPersonController returns a ThirdPersonController with balanced defaults.
func NewThirdPersonController() *ThirdPersonController {
	return &ThirdPersonController{
		Distance:           5,
		Height:             2,
		PositionSmoothing:  8,
		LookSmoothing:      12,
		ObstructionPadding: 0.15,
		MinDistance:        0.2,
	}
}

func (c *ThirdPersonController) computeGoals(targetPos, targetForward math3d.Vec3) (pivot, desiredPos, desiredLook math3d.Vec3) {
	fwd := targetForward
	if fwd.LenSq() < 1e-12 {
		fwd = math3d.Vec3Forward()
	} else {
		fwd = fwd.Norm()
	}
	right := fwd.Cross(math3d.Vec3Up())
	if right.LenSq() < 1e-12 {
		right = math3d.Vec3Right()
	} else {
		right = right.Norm()
	}
	up := right.Cross(fwd).Norm()

	pivot = targetPos.
		Add(right.Scale(c.Offset.X)).
		Add(up.Scale(c.Offset.Y)).
		Add(fwd.Scale(c.Offset.Z))

	desiredPos = pivot.
		Sub(fwd.Scale(c.Distance)).
		Add(math3d.Vec3Up().Scale(c.Height))

	desiredLook = pivot.Add(fwd.Scale(c.LookAhead))
	return pivot, desiredPos, desiredLook
}

func (c *ThirdPersonController) resolveObstruction(pivot, camPos math3d.Vec3) math3d.Vec3 {
	if c.ObstructionCheck == nil {
		return camPos
	}
	t, blocked := c.ObstructionCheck(pivot, camPos)
	if !blocked {
		return camPos
	}
	t = math3d.Clamp(t, 0, 1)
	seg := camPos.Sub(pivot)
	segLen := seg.Len()
	if segLen < 1e-6 {
		return pivot
	}
	hitDist := t * segLen
	pad := max(float32(0), c.ObstructionPadding)
	pullDist := hitDist - pad
	if pullDist < c.MinDistance {
		pullDist = min(c.MinDistance, hitDist)
	}
	if pullDist < 0 {
		pullDist = 0
	}
	return pivot.Add(seg.Scale(pullDist / segLen))
}

// Snap immediately moves Pos and LookTarget to the ideal follow configuration
// for (targetPos, targetForward), respecting ObstructionCheck.
func (c *ThirdPersonController) Snap(targetPos, targetForward math3d.Vec3) {
	pivot, desiredPos, desiredLook := c.computeGoals(targetPos, targetForward)
	c.Pos = c.resolveObstruction(pivot, desiredPos)
	c.LookTarget = desiredLook
}

// Step advances the third-person camera toward (targetPos, targetForward) by dt
// using exponential smoothing and pulls in front of any obstruction immediately.
func (c *ThirdPersonController) Step(targetPos, targetForward math3d.Vec3, dt time.Duration) {
	pivot, desiredPos, desiredLook := c.computeGoals(targetPos, targetForward)
	desiredPos = c.resolveObstruction(pivot, desiredPos)

	if c.PositionSmoothing <= 0 {
		c.Pos = desiredPos
	} else if dt > 0 {
		c.Pos = c.Pos.Lerp(desiredPos, dampingAlpha(c.PositionSmoothing, dt))
	}
	// Guarantee the smoothed position never remains behind a wall.
	c.Pos = c.resolveObstruction(pivot, c.Pos)

	if c.LookSmoothing <= 0 {
		c.LookTarget = desiredLook
	} else if dt > 0 {
		c.LookTarget = c.LookTarget.Lerp(desiredLook, dampingAlpha(c.LookSmoothing, dt))
	}
}

// Apply writes the controller's current Pos and orientation into cam.
func (c *ThirdPersonController) Apply(cam *Camera) {
	if cam == nil {
		return
	}
	cam.Pos = c.Pos
	cam.LookAt(c.LookTarget, math3d.Vec3Up())
}

// Update steps the controller by dt and applies the resulting pose to cam.
func (c *ThirdPersonController) Update(cam *Camera, targetPos, targetForward math3d.Vec3, dt time.Duration) {
	c.Step(targetPos, targetForward, dt)
	c.Apply(cam)
}
