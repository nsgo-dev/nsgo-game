package particles

import (
	"math"
	"math/rand/v2"
)

type shapeKind uint8

const (
	shapePoint shapeKind = iota
	shapeCircle
	shapeRing
	shapeRect
	shapeLine
)

// Shape describes where an Emitter places each new particle relative to its X, Y position.
// Its zero value is Point, which emits at X, Y.
type Shape struct {
	kind          shapeKind
	radius        float32
	innerRadius   float32
	width, height float32
	length        float32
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
	if innerRadius <= 0 {
		return Circle(outerRadius)
	}
	return Shape{kind: shapeRing, radius: outerRadius, innerRadius: innerRadius}
}

// Rect returns a shape that emits particles uniformly inside a width by height rectangle centered on X, Y.
func Rect(width, height float32) Shape { return Shape{kind: shapeRect, width: width, height: height} }

// Line returns a shape that emits particles uniformly along a horizontal segment of length centered on X, Y.
// Rotate the emitter via Emitter.Rotation to orient the segment at any angle.
func Line(length float32) Shape { return Shape{kind: shapeLine, length: length} }

// Kind returns the canonical name of s: "point", "circle", "ring", "rect" or "line".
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

func (s Shape) sample(rng *rand.Rand) (dx, dy float32) {
	switch s.kind {
	case shapeCircle:
		if s.radius <= 0 {
			return 0, 0
		}
		angle := rng.Float64() * 2 * math.Pi
		rOut := float64(s.radius)
		var dist float64
		if s.innerRadius > 0 {
			rIn := min(float64(s.innerRadius), rOut)
			dist = math.Sqrt(rIn*rIn + rng.Float64()*(rOut*rOut-rIn*rIn))
		} else {
			dist = rOut * math.Sqrt(rng.Float64())
		}
		sin, cos := math.Sincos(angle)
		return float32(cos * dist), float32(sin * dist)
	case shapeRing:
		if s.radius <= 0 {
			return 0, 0
		}
		angle := rng.Float64() * 2 * math.Pi
		sin, cos := math.Sincos(angle)
		rOut := float64(s.radius)
		r := rOut
		if s.innerRadius > 0 {
			rIn := min(float64(s.innerRadius), rOut)
			if rIn < rOut {
				r = math.Sqrt(rIn*rIn + rng.Float64()*(rOut*rOut-rIn*rIn))
			}
		}
		return float32(cos * r), float32(sin * r)
	case shapeRect:
		if s.width > 0 {
			dx = (rng.Float32() - 0.5) * s.width
		}
		if s.height > 0 {
			dy = (rng.Float32() - 0.5) * s.height
		}
		return dx, dy
	case shapeLine:
		if s.length > 0 {
			dx = (rng.Float32() - 0.5) * s.length
		}
		return dx, 0
	default:
		return 0, 0
	}
}
