package particles

import (
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

const maxArcRadians = float32(2 * math.Pi)

// EmitFrom selects which region of an emission shape spawns particles.
type EmitFrom uint8

const (
	// EmitFromDefault uses the shape's default region (volume for Sphere/Hemisphere/Box/Rect, base disk for Cone, opaque pixels for ImageMask).
	EmitFromDefault EmitFrom = iota
	// EmitFromVolume spawns uniformly throughout the shape's interior volume (Sphere, Hemisphere, Box, Cone, 2D Rect).
	EmitFromVolume
	// EmitFromShell spawns on the outer surface shell of a Sphere or Hemisphere.
	EmitFromShell
	// EmitFromSurface spawns on the outer faces of a Box or lateral surface of a Cone.
	EmitFromSurface
	// EmitFromEdges spawns uniformly along the 12 edges of a Box.
	EmitFromEdges
	// EmitFromBase spawns on the base disk of a Cone.
	EmitFromBase
	// EmitFromOutline spawns uniformly along the perimeter border of a 2D Rect.
	EmitFromOutline
)

// String returns the canonical string name of m, or "" for EmitFromDefault.
func (m EmitFrom) String() string {
	switch m {
	case EmitFromVolume:
		return "volume"
	case EmitFromShell:
		return "shell"
	case EmitFromSurface:
		return "surface"
	case EmitFromEdges:
		return "edges"
	case EmitFromBase:
		return "base"
	case EmitFromOutline:
		return "outline"
	default:
		return ""
	}
}

func parseEmitFrom2D(s string) (EmitFrom, error) {
	switch s {
	case "":
		return EmitFromDefault, nil
	case "volume":
		return EmitFromVolume, nil
	case "outline":
		return EmitFromOutline, nil
	default:
		return EmitFromDefault, fmt.Errorf("particles: unknown 2D emitFrom mode %q", s)
	}
}

func parseEmitFrom3D(s string) (EmitFrom, error) {
	switch s {
	case "":
		return EmitFromDefault, nil
	case "volume":
		return EmitFromVolume, nil
	case "shell":
		return EmitFromShell, nil
	case "surface":
		return EmitFromSurface, nil
	case "edges":
		return EmitFromEdges, nil
	case "base":
		return EmitFromBase, nil
	default:
		return EmitFromDefault, fmt.Errorf("particles: unknown 3D emitFrom mode %q", s)
	}
}

// AngleMode selects how a 2D [Emitter] computes each spawned particle's initial velocity angle.
type AngleMode uint8

const (
	// AngleModeFixed picks each particle's initial angle directly from [AngleMin, AngleMax] (default).
	AngleModeFixed AngleMode = iota
	// AngleModeRadial adds [AngleMin, AngleMax] as an offset from the shape's outward radial direction at the spawn position.
	AngleModeRadial
)

// String returns the canonical string name of m: "fixed" or "radial".
func (m AngleMode) String() string {
	switch m {
	case AngleModeRadial:
		return "radial"
	default:
		return "fixed"
	}
}

func parseAngleMode(s string) (AngleMode, error) {
	switch s {
	case "", "fixed":
		return AngleModeFixed, nil
	case "radial":
		return AngleModeRadial, nil
	default:
		return AngleModeFixed, fmt.Errorf("particles: unknown 2D angle mode %q", s)
	}
}

type shapeKind uint8

const (
	shapePoint shapeKind = iota
	shapeCircle
	shapeRing
	shapeRect
	shapeLine
	shapePoints
	shapeImage
)

// shape2DPointsData is stored behind a pointer on Shape so Shape stays comparable.
type shape2DPointsData struct {
	points  []math2d.Vec2
	normals []math2d.Vec2
}

func (d *shape2DPointsData) clone() *shape2DPointsData {
	if d == nil {
		return nil
	}
	out := &shape2DPointsData{}
	if len(d.points) > 0 {
		out.points = append([]math2d.Vec2(nil), d.points...)
	}
	if len(d.normals) > 0 {
		out.normals = append([]math2d.Vec2(nil), d.normals...)
	}
	return out
}

// shape2DImageData is stored behind a pointer on Shape so Shape stays comparable.
type shape2DImageData struct {
	path              string
	alphaThreshold    float32
	outline           bool
	width, height     int
	subsampled        bool
	outlineSubsampled bool
	points            []math2d.Vec2
	outlinePoints     []math2d.Vec2
}

func (d *shape2DImageData) clone() *shape2DImageData {
	if d == nil {
		return nil
	}
	out := *d
	if len(d.points) > 0 {
		out.points = append([]math2d.Vec2(nil), d.points...)
	}
	if len(d.outlinePoints) > 0 {
		out.outlinePoints = append([]math2d.Vec2(nil), d.outlinePoints...)
	}
	return &out
}

// Shape describes where an Emitter places each new particle relative to its X, Y position.
// Its zero value is Point, which emits at X, Y.
type Shape struct {
	// EmitFrom selects which region of the shape spawns particles (e.g. EmitFromOutline on Rect).
	EmitFrom EmitFrom
	// Offset shifts spawn positions in emitter-local coordinates before Emitter.Rotation and Emitter.X/Y.
	Offset math2d.Vec2
	// Rotation rotates spawn positions and shape outward directions in radians (clockwise on screen) before Offset and the emitter's own transform.
	Rotation float32
	// Scale scales spawn positions and shape outward directions before Rotation and Offset; zero means (1, 1).
	Scale math2d.Vec2

	kind          shapeKind
	radius        float32
	innerRadius   float32
	width, height float32
	length        float32
	arc           float32
	points        *shape2DPointsData
	image         *shape2DImageData
}

// Point returns a shape that emits particles at the emitter's X, Y position.
func Point() Shape { return Shape{kind: shapePoint} }

// Circle returns a shape that emits particles uniformly over a disk of radius centered on X, Y.
func Circle(radius float32) Shape { return Shape{kind: shapeCircle, radius: radius} }

// Ring returns a shape that emits particles uniformly on the circumference of a circle of radius centered on X, Y.
func Ring(radius float32) Shape { return Shape{kind: shapeRing, radius: radius} }

// Annulus returns a shape that emits particles uniformly by area between innerRadius and outerRadius centered on X, Y.
// When innerRadius <= 0, it returns Circle(outerRadius).
func Annulus(innerRadius, outerRadius float32) Shape {
	if !isPositiveFinite(innerRadius) {
		return Circle(outerRadius)
	}
	return Shape{kind: shapeRing, radius: outerRadius, innerRadius: innerRadius}
}

// WithInnerRadius returns s with its inner radius set to innerRadius when s is a circle or ring, keeping its kind, so either emits uniformly by area between innerRadius and Radius; an innerRadius <= 0 clears the inner radius. Other kinds come back unchanged.
func (s Shape) WithInnerRadius(innerRadius float32) Shape {
	if s.kind != shapeCircle && s.kind != shapeRing {
		return s
	}
	if innerRadius <= 0 {
		innerRadius = 0
	}
	s.innerRadius = innerRadius
	return s
}

// Rect returns a shape that emits particles uniformly inside a width by height rectangle centered on X, Y.
func Rect(width, height float32) Shape { return Shape{kind: shapeRect, width: width, height: height} }

// Line returns a shape that emits particles uniformly along a horizontal segment of length centered on X, Y.
// Rotate the emitter via Emitter.Rotation or the shape via Shape.Rotation to orient the segment at any angle.
func Line(length float32) Shape { return Shape{kind: shapeLine, length: length} }

// Points returns a 2D shape that picks uniformly from an explicit list of local positions.
// Empty or all-non-finite point slices safely emit at the shape origin.
func Points(points []math2d.Vec2) Shape {
	pts := make([]math2d.Vec2, 0, len(points))
	for _, p := range points {
		if !isBadFloat(p.X) && !isBadFloat(p.Y) {
			pts = append(pts, p)
		}
	}
	return Shape{
		kind:   shapePoints,
		points: &shape2DPointsData{points: pts},
	}
}

// PointsWithNormals returns a 2D shape that picks uniformly from an explicit list of local positions and supplies their corresponding outward normals for AngleModeRadial.
// If len(normals) != len(points), normals are omitted.
func PointsWithNormals(points, normals []math2d.Vec2) Shape {
	useNormals := len(normals) == len(points) && len(normals) > 0
	pts := make([]math2d.Vec2, 0, len(points))
	var norms []math2d.Vec2
	if useNormals {
		norms = make([]math2d.Vec2, 0, len(normals))
	}
	for i, p := range points {
		if isBadFloat(p.X) || isBadFloat(p.Y) {
			continue
		}
		pts = append(pts, p)
		if useNormals {
			if nx, ny, ok := unitVec2(normals[i].X, normals[i].Y); ok {
				norms = append(norms, math2d.Vec2{X: nx, Y: ny})
			} else {
				norms = append(norms, math2d.Vec2{})
			}
		}
	}
	return Shape{
		kind:   shapePoints,
		points: &shape2DPointsData{points: pts, normals: norms},
	}
}

// Outline returns a copy of s configured to emit along its border or boundary pixels (Rect perimeter or ImageMask outline).
func (s Shape) Outline() Shape {
	if s.kind == shapeImage {
		img := s.image.clone()
		if img == nil {
			img = &shape2DImageData{}
		}
		if !img.outline {
			img.outline = true
			switch {
			case len(img.outlinePoints) > 0:
				img.points = img.outlinePoints
				img.outlinePoints = nil
				img.subsampled = img.outlineSubsampled
				img.outlineSubsampled = false
			case len(img.points) > 0 && !img.subsampled && img.width > 0 && img.height > 0:
				img.points = filterOutlinePoints(img.points, img.width, img.height)
			case img.path != "":
				// Clear baked points so ResolveImageMasks re-bakes strictly from outline pixels.
				img.points = nil
				img.subsampled = false
			}
		}
		s.image = img
		return s
	}
	s.EmitFrom = EmitFromOutline
	return s
}

// Volume returns a copy of s configured to emit throughout its interior (Rect).
func (s Shape) Volume() Shape {
	s.EmitFrom = EmitFromVolume
	return s
}

// Arc returns a copy of s limited to an angular sector of radians in (0, 2π] measured from local +X (Circle, Ring, Annulus).
// Passing 0 restores the full 2π circle.
func (s Shape) Arc(radians float32) Shape {
	s.arc = radians
	return s
}

// WithEmitFrom returns a copy of s with EmitFrom set to mode.
func (s Shape) WithEmitFrom(mode EmitFrom) Shape {
	s.EmitFrom = mode
	return s
}

// WithOffset returns a copy of s with its local Offset set to offset.
func (s Shape) WithOffset(offset math2d.Vec2) Shape {
	s.Offset = offset
	return s
}

// WithRotation returns a copy of s with its local Rotation set to radians.
func (s Shape) WithRotation(radians float32) Shape {
	s.Rotation = radians
	return s
}

// WithScale returns a copy of s with its local Scale set to scale.
func (s Shape) WithScale(scale math2d.Vec2) Shape {
	s.Scale = scale
	return s
}

// Kind returns the canonical name of s: "point", "circle", "ring", "rect", "line", "points" or "image".
func (s Shape) Kind() string {
	switch s.kind {
	case shapeCircle:
		return "circle"
	case shapeRing:
		return "ring"
	case shapeRect:
		return "rect"
	case shapeLine:
		return "line"
	case shapePoints:
		return "points"
	case shapeImage:
		return "image"
	default:
		return "point"
	}
}

// Radius returns the outer radius of a circle or ring shape, or 0 for other kinds.
func (s Shape) Radius() float32 { return s.radius }

// InnerRadius returns the inner radius of an annulus (circle or ring) shape, or 0 when unset.
func (s Shape) InnerRadius() float32 { return s.innerRadius }

// Width returns the width of a rect shape, or 0 for other kinds.
func (s Shape) Width() float32 { return s.width }

// Height returns the height of a rect shape, or 0 for other kinds.
func (s Shape) Height() float32 { return s.height }

// Length returns the segment length of a line shape, or 0 for other kinds.
func (s Shape) Length() float32 { return s.length }

// ArcAngle returns the angular sector limit in radians (0 when unset, meaning full 2π).
func (s Shape) ArcAngle() float32 { return s.arc }

// Points returns a copy of the point list if s is a points shape, or nil otherwise.
func (s Shape) Points() []math2d.Vec2 {
	if s.kind != shapePoints || s.points == nil || len(s.points.points) == 0 {
		return nil
	}
	return append([]math2d.Vec2(nil), s.points.points...)
}

// PointNormals returns a copy of the point normals if s is a points shape with normals, or nil otherwise.
func (s Shape) PointNormals() []math2d.Vec2 {
	if s.kind != shapePoints || s.points == nil || len(s.points.normals) == 0 {
		return nil
	}
	return append([]math2d.Vec2(nil), s.points.normals...)
}

// ImagePath returns the asset path of an image mask shape, or "" otherwise.
func (s Shape) ImagePath() string {
	if s.kind != shapeImage || s.image == nil {
		return ""
	}
	return s.image.path
}

// AlphaThreshold returns the configured alpha threshold of an image mask shape (0 means default 0.5), or 0 for other kinds.
func (s Shape) AlphaThreshold() float32 {
	if s.kind != shapeImage || s.image == nil {
		return 0
	}
	return s.image.alphaThreshold
}

// IsOutline reports whether s is configured for outline/border emission (Rect with EmitFromOutline or ImageMask with outline enabled).
func (s Shape) IsOutline() bool {
	if s.kind == shapeImage {
		return s.image != nil && s.image.outline
	}
	return s.EmitFrom == EmitFromOutline
}

// MaskPoints returns a copy of the baked pixel positions if s is an image mask shape, or nil otherwise.
func (s Shape) MaskPoints() []math2d.Vec2 {
	if s.kind != shapeImage || s.image == nil || len(s.image.points) == 0 {
		return nil
	}
	return append([]math2d.Vec2(nil), s.image.points...)
}

func (s Shape) clone() Shape {
	out := s
	if s.points != nil {
		out.points = s.points.clone()
	}
	if s.image != nil {
		out.image = s.image.clone()
	}
	return out
}

func (s Shape) hasTransform() bool {
	return s.Scale != (math2d.Vec2{}) || s.Rotation != 0 || s.Offset != (math2d.Vec2{})
}

func (s Shape) sampleAngle(rng *rand.Rand) float64 {
	if s.arc > 0 && !isBadFloat(s.arc) {
		a := float64(s.arc)
		if a < 2*math.Pi {
			return rng.Float64() * a
		}
	}
	return rng.Float64() * 2 * math.Pi
}

func isPositiveFinite(v float32) bool {
	return v > 0 && !isBadFloat(v)
}

func unitVec2(x, y float32) (ux, uy float32, ok bool) {
	if isBadFloat(x) || isBadFloat(y) {
		return 0, 0, false
	}
	lSq := float64(x)*float64(x) + float64(y)*float64(y)
	if !(lSq > 1e-12) || math.IsInf(lSq, 0) {
		return 0, 0, false
	}
	inv := 1 / math.Sqrt(lSq)
	return float32(float64(x) * inv), float32(float64(y) * inv), true
}

// transformNormal2D transforms a 2D surface normal (covector) by S^{-T} while handling
// zero scale components via cofactor limits and preserving outward sign on reflections.
func transformNormal2D(nx, ny, sx, sy float32) (float32, float32, bool) {
	if isBadFloat(nx) || isBadFloat(ny) || isBadFloat(sx) || isBadFloat(sy) {
		return 0, 0, false
	}
	var rx, ry float64
	switch {
	case sx != 0 && sy != 0:
		rx = float64(nx) / float64(sx)
		ry = float64(ny) / float64(sy)
	case sx == 0 && sy != 0:
		rx = float64(nx)
	case sy == 0 && sx != 0:
		ry = float64(ny)
	default:
		return 0, 0, false
	}
	lSq := rx*rx + ry*ry
	if !(lSq > 1e-24) || math.IsInf(lSq, 0) || math.IsNaN(lSq) {
		return 0, 0, false
	}
	inv := 1 / math.Sqrt(lSq)
	return float32(rx * inv), float32(ry * inv), true
}

func (s Shape) applyTransform(dx, dy, ox, oy float32, hasDir, dirIsNormal bool) (float32, float32, float32, float32, bool) {
	if !s.hasTransform() {
		return dx, dy, ox, oy, hasDir
	}
	if s.Scale != (math2d.Vec2{}) {
		sx, sy := s.Scale.X, s.Scale.Y
		if !isBadFloat(sx) && !isBadFloat(sy) {
			dx *= sx
			dy *= sy
			if hasDir {
				if dirIsNormal {
					ox, oy, hasDir = transformNormal2D(ox, oy, sx, sy)
				} else {
					ox, oy, hasDir = unitVec2(ox*sx, oy*sy)
				}
			}
		}
	}
	if s.Rotation != 0 && !isBadFloat(s.Rotation) {
		sn, cs := math.Sincos(float64(s.Rotation))
		dx, dy = float32(float64(dx)*cs-float64(dy)*sn), float32(float64(dx)*sn+float64(dy)*cs)
		if hasDir {
			ox, oy = float32(float64(ox)*cs-float64(oy)*sn), float32(float64(ox)*sn+float64(oy)*cs)
		}
	}
	if !isBadFloat(s.Offset.X) {
		dx += s.Offset.X
	}
	if !isBadFloat(s.Offset.Y) {
		dy += s.Offset.Y
	}
	return dx, dy, ox, oy, hasDir
}

func (s Shape) sample(rng *rand.Rand) (dx, dy float32) {
	dx, dy, _, _, _ = s.sampleWithDir(rng)
	return dx, dy
}

func (s Shape) sampleWithDir(rng *rand.Rand) (dx, dy, ox, oy float32, hasDir bool) {
	switch s.kind {
	case shapeCircle:
		if !isPositiveFinite(s.radius) {
			return s.applyTransform(0, 0, 0, 0, false, false)
		}
		angle := s.sampleAngle(rng)
		rOut := float64(s.radius)
		var dist float64
		if isPositiveFinite(s.innerRadius) {
			rIn := min(float64(s.innerRadius), rOut)
			dist = math.Sqrt(rIn*rIn + rng.Float64()*(rOut*rOut-rIn*rIn))
		} else {
			dist = rOut * math.Sqrt(rng.Float64())
		}
		sin, cos := math.Sincos(angle)
		return s.applyTransform(float32(cos*dist), float32(sin*dist), float32(cos), float32(sin), true, false)

	case shapeRing:
		if !isPositiveFinite(s.radius) {
			return s.applyTransform(0, 0, 0, 0, false, false)
		}
		angle := s.sampleAngle(rng)
		sin, cos := math.Sincos(angle)
		rOut := float64(s.radius)
		r := rOut
		if isPositiveFinite(s.innerRadius) {
			rIn := min(float64(s.innerRadius), rOut)
			if rIn < rOut {
				r = math.Sqrt(rIn*rIn + rng.Float64()*(rOut*rOut-rIn*rIn))
			}
		}
		return s.applyTransform(float32(cos*r), float32(sin*r), float32(cos), float32(sin), true, false)

	case shapeRect:
		var w, h float32
		if isPositiveFinite(s.width) {
			w = s.width
		}
		if isPositiveFinite(s.height) {
			h = s.height
		}
		if s.EmitFrom == EmitFromOutline {
			perim := 2 * (float64(w) + float64(h))
			if !(perim > 0) {
				return s.applyTransform(0, 0, 0, 0, false, false)
			}
			hw := w * 0.5
			hh := h * 0.5
			u := rng.Float64() * perim
			w64 := float64(w)
			h64 := float64(h)
			switch {
			case w > 0 && u < w64:
				dx, dy = float32(u)-hw, -hh
				ox, oy, hasDir = 0, -1, true
			case w > 0 && u < 2*w64:
				dx, dy = float32(u-w64)-hw, hh
				ox, oy, hasDir = 0, 1, true
			case h > 0 && u < 2*w64+h64:
				dx, dy = -hw, float32(u-2*w64)-hh
				ox, oy, hasDir = -1, 0, true
			default:
				dx, dy = hw, float32(u-2*w64-h64)-hh
				ox, oy, hasDir = 1, 0, true
			}
			return s.applyTransform(dx, dy, ox, oy, hasDir, true)
		}
		if w > 0 {
			dx = (rng.Float32() - 0.5) * w
		}
		if h > 0 {
			dy = (rng.Float32() - 0.5) * h
		}
		ox, oy, hasDir = unitVec2(dx, dy)
		return s.applyTransform(dx, dy, ox, oy, hasDir, false)

	case shapeLine:
		if isPositiveFinite(s.length) {
			dx = (rng.Float32() - 0.5) * s.length
		}
		ox, oy, hasDir = unitVec2(dx, 0)
		return s.applyTransform(dx, 0, ox, oy, hasDir, false)

	case shapePoints:
		if s.points == nil || len(s.points.points) == 0 {
			return s.applyTransform(0, 0, 0, 0, false, false)
		}
		idx := rng.IntN(len(s.points.points))
		pt := s.points.points[idx]
		if idx < len(s.points.normals) {
			n := s.points.normals[idx]
			if nx, ny, ok := unitVec2(n.X, n.Y); ok {
				return s.applyTransform(pt.X, pt.Y, nx, ny, true, true)
			}
		}
		ox, oy, hasDir = unitVec2(pt.X, pt.Y)
		return s.applyTransform(pt.X, pt.Y, ox, oy, hasDir, false)

	case shapeImage:
		if s.image == nil || len(s.image.points) == 0 {
			return s.applyTransform(0, 0, 0, 0, false, false)
		}
		pt := s.image.points[rng.IntN(len(s.image.points))]
		ox, oy, hasDir = unitVec2(pt.X, pt.Y)
		return s.applyTransform(pt.X, pt.Y, ox, oy, hasDir, false)

	default:
		return s.applyTransform(0, 0, 0, 0, false, false)
	}
}
