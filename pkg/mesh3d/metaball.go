package mesh3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

type metaballKind uint8

const (
	metaballBall metaballKind = iota
	metaballCapsule
	metaballBox
	metaballPlane
)

// metaballPlaneFalloffScale controls the smooth outside decay of half-space planes:
// sd <= 0 -> strength * (1 - sd/scale), sd > 0 -> strength / (1 + sd/scale), which is
// C1-continuous at sd = 0 with exact value == strength on the plane.
const metaballPlaneFalloffScale = 0.25

type metaballPrim struct {
	kind     metaballKind
	a        math3d.Vec3 // center (ball/box), endpoint A (capsule), raw normal (plane)
	b        math3d.Vec3 // endpoint B (capsule), halfExtents (box)
	radius   float32     // ball/capsule radius
	offset   float32     // plane offset
	strength float32
	color    math3d.Vec4
}

// MetaballField accumulates blobby implicit primitives (balls, capsules, boxes, and
// half-space planes) and evaluates them into reusable 3D scalar and linear-RGBA color
// grids with zero steady-state heap allocations.
//
// Evaluated scalar values follow the density convention: positive contributions sum across
// primitives, a lone unit-strength primitive evaluates to 1.0 on its surface and > 1.0
// inside, and negative strength subtracts density to carve cavities. Extract the surface
// with MarchingCubesOptions{IsoLevel: 1, InsideGreater: true}.
type MetaballField struct {
	prims []metaballPrim
}

// Reset clears all primitives while retaining backing storage for zero-allocation reuse.
func (f *MetaballField) Reset() {
	if f == nil {
		return
	}
	f.prims = f.prims[:0]
}

// Len returns the number of primitives currently added to f.
func (f *MetaballField) Len() int {
	if f == nil {
		return 0
	}
	return len(f.prims)
}

func resolvePrimColor(color []math3d.Vec4) math3d.Vec4 {
	if len(color) > 0 {
		return color[0]
	}
	return math3d.Vec4One()
}

// AddBall adds a spherical metaball centered at center with positive radius and strength.
// At distance == radius a unit-strength ball contributes 1.0; negative strength carves a cavity.
// Pass an optional linear RGBA color for [MetaballField.EvaluateWithColors] (defaults to opaque white).
func (f *MetaballField) AddBall(center math3d.Vec3, radius, strength float32, color ...math3d.Vec4) {
	if f == nil {
		return
	}
	f.prims = append(f.prims, metaballPrim{
		kind:     metaballBall,
		a:        center,
		radius:   radius,
		strength: strength,
		color:    resolvePrimColor(color),
	})
}

// AddCapsule adds a capsule metaball along segment [a, b] with positive radius and strength.
// Pass an optional linear RGBA color for [MetaballField.EvaluateWithColors] (defaults to opaque white).
func (f *MetaballField) AddCapsule(a, b math3d.Vec3, radius, strength float32, color ...math3d.Vec4) {
	if f == nil {
		return
	}
	f.prims = append(f.prims, metaballPrim{
		kind:     metaballCapsule,
		a:        a,
		b:        b,
		radius:   radius,
		strength: strength,
		color:    resolvePrimColor(color),
	})
}

// AddBox adds an axis-aligned box primitive centered at center with positive halfExtents
// and strength. Pass an optional linear RGBA color for [MetaballField.EvaluateWithColors].
func (f *MetaballField) AddBox(center, halfExtents math3d.Vec3, strength float32, color ...math3d.Vec4) {
	if f == nil {
		return
	}
	f.prims = append(f.prims, metaballPrim{
		kind:     metaballBox,
		a:        center,
		b:        halfExtents,
		strength: strength,
		color:    resolvePrimColor(color),
	})
}

// AddPlane adds a half-space plane primitive where dot(p, normalize(normal)) <= offset is
// inside and dot(p, normalize(normal)) > offset decays smoothly outside.
// Pass an optional linear RGBA color for [MetaballField.EvaluateWithColors].
func (f *MetaballField) AddPlane(normal math3d.Vec3, offset, strength float32, color ...math3d.Vec4) {
	if f == nil {
		return
	}
	unit, _ := unitVec3d(vec3ToD(normal))
	f.prims = append(f.prims, metaballPrim{
		kind:     metaballPlane,
		a:        normal,
		b:        unit.toVec3(),
		offset:   offset,
		strength: strength,
		color:    resolvePrimColor(color),
	})
}

// AddPlaneX adds a +X-facing half-space plane where x <= xOffset is inside.
func (f *MetaballField) AddPlaneX(xOffset, strength float32, color ...math3d.Vec4) {
	f.AddPlane(math3d.Vec3{X: 1}, xOffset, strength, color...)
}

// AddPlaneY adds a +Y-facing floor half-space plane where y <= yOffset is inside.
func (f *MetaballField) AddPlaneY(yOffset, strength float32, color ...math3d.Vec4) {
	f.AddPlane(math3d.Vec3{Y: 1}, yOffset, strength, color...)
}

// AddPlaneZ adds a +Z-facing half-space plane where z <= zOffset is inside.
func (f *MetaballField) AddPlaneZ(zOffset, strength float32, color ...math3d.Vec4) {
	f.AddPlane(math3d.Vec3{Z: 1}, zOffset, strength, color...)
}

// Evaluate fills dst (reusing its capacity when >= nx*ny*nz) with scalar density values
// in i + nx*(j + ny*k) order over bounds.
func (f *MetaballField) Evaluate(nx, ny, nz int, bounds math3d.AABB, dst []float32) ([]float32, error) {
	vals, _, err := f.evaluate(nx, ny, nz, bounds, dst, nil, false)
	return vals, err
}

// EvaluateWithColors fills dstValues and dstColors (reusing their capacities when >= nx*ny*nz)
// with scalar density values and contribution-weighted linear RGBA colors in i + nx*(j + ny*k)
// order over bounds.
func (f *MetaballField) EvaluateWithColors(nx, ny, nz int, bounds math3d.AABB, dstValues []float32, dstColors []math3d.Vec4) ([]float32, []math3d.Vec4, error) {
	return f.evaluate(nx, ny, nz, bounds, dstValues, dstColors, true)
}

func (f *MetaballField) validatePrims() error {
	for i, p := range f.prims {
		if !finite(p.strength) {
			return fmt.Errorf("%w: metaball primitive %d strength %v must be finite", ErrInvalidMesh, i, p.strength)
		}
		if !finite(p.color.X) || !finite(p.color.Y) || !finite(p.color.Z) || !finite(p.color.W) {
			return fmt.Errorf("%w: metaball primitive %d color is not finite", ErrInvalidMesh, i)
		}
		switch p.kind {
		case metaballBall:
			if !finite3(p.a) {
				return fmt.Errorf("%w: metaball ball %d center is not finite", ErrInvalidMesh, i)
			}
			if !finite(p.radius) || p.radius <= 0 {
				return fmt.Errorf("%w: metaball ball %d radius %v must be finite and positive", ErrInvalidMesh, i, p.radius)
			}
		case metaballCapsule:
			if !finite3(p.a) || !finite3(p.b) {
				return fmt.Errorf("%w: metaball capsule %d endpoints must be finite", ErrInvalidMesh, i)
			}
			if !finite(p.radius) || p.radius <= 0 {
				return fmt.Errorf("%w: metaball capsule %d radius %v must be finite and positive", ErrInvalidMesh, i, p.radius)
			}
		case metaballBox:
			if !finite3(p.a) || !finite3(p.b) {
				return fmt.Errorf("%w: metaball box %d center and halfExtents must be finite", ErrInvalidMesh, i)
			}
			if p.b.X <= 0 || p.b.Y <= 0 || p.b.Z <= 0 {
				return fmt.Errorf("%w: metaball box %d halfExtents %v must be positive", ErrInvalidMesh, i, p.b)
			}
		case metaballPlane:
			if !finite3(p.a) || !finite(p.offset) {
				return fmt.Errorf("%w: metaball plane %d normal and offset must be finite", ErrInvalidMesh, i)
			}
			if vec3ToD(p.a).lenSq() <= 1e-12 {
				return fmt.Errorf("%w: metaball plane %d normal must be non-zero", ErrInvalidMesh, i)
			}
		}
	}
	return nil
}

func (f *MetaballField) evaluate(nx, ny, nz int, bounds math3d.AABB, dstValues []float32, dstColors []math3d.Vec4, withColors bool) ([]float32, []math3d.Vec4, error) {
	if f == nil {
		return nil, nil, fmt.Errorf("%w: nil MetaballField", ErrInvalidMesh)
	}
	total, err := validateGridDims(nx, ny, nz, "metaball field")
	if err != nil {
		return nil, nil, err
	}
	if err := validateGridBounds(bounds, "metaball field"); err != nil {
		return nil, nil, err
	}
	if err := f.validatePrims(); err != nil {
		return nil, nil, err
	}

	dstValues = ensureFloat32Slice(dstValues, total)
	if withColors {
		dstColors = ensureVec4Slice(dstColors, total)
	}

	if len(f.prims) == 0 {
		clear(dstValues)
		if withColors {
			white := math3d.Vec4One()
			for i := range total {
				dstColors[i] = white
			}
		}
		return dstValues, dstColors, nil
	}

	minX, minY, minZ := float64(bounds.Min.X), float64(bounds.Min.Y), float64(bounds.Min.Z)
	dx := (float64(bounds.Max.X) - minX) / float64(nx-1)
	dy := (float64(bounds.Max.Y) - minY) / float64(ny-1)
	dz := (float64(bounds.Max.Z) - minZ) / float64(nz-1)
	strideZ := nx * ny

	// Normalize plane normals in place on a small value copy per prim during evaluation (zero allocations).
	const eps = 1e-6
	const invPlaneScale = 1.0 / metaballPlaneFalloffScale
	white := math3d.Vec4One()

	for k := range nz {
		pz := minZ + float64(k)*dz
		kBase := k * strideZ
		for j := range ny {
			py := minY + float64(j)*dy
			jBase := kBase + j*nx
			for i := range nx {
				px := minX + float64(i)*dx
				var sum float64
				var sumW, cr, cg, cb, ca float64
				for idx := range f.prims {
					p := &f.prims[idx]
					var contrib float64
					switch p.kind {
					case metaballBall:
						ox := px - float64(p.a.X)
						oy := py - float64(p.a.Y)
						oz := pz - float64(p.a.Z)
						d2 := ox*ox + oy*oy + oz*oz
						r := float64(p.radius)
						contrib = float64(p.strength) * (r * r) / (d2 + eps)
					case metaballCapsule:
						ax, ay, az := float64(p.a.X), float64(p.a.Y), float64(p.a.Z)
						abx := float64(p.b.X) - ax
						aby := float64(p.b.Y) - ay
						abz := float64(p.b.Z) - az
						apx := px - ax
						apy := py - ay
						apz := pz - az
						abLen2 := abx*abx + aby*aby + abz*abz
						var t float64
						if abLen2 > 1e-18 {
							t = (apx*abx + apy*aby + apz*abz) / abLen2
							if t < 0 {
								t = 0
							} else if t > 1 {
								t = 1
							}
						}
						dxp := apx - abx*t
						dyp := apy - aby*t
						dzp := apz - abz*t
						d2 := dxp*dxp + dyp*dyp + dzp*dzp
						r := float64(p.radius)
						contrib = float64(p.strength) * (r * r) / (d2 + eps)
					case metaballBox:
						hx, hy, hz := float64(p.b.X), float64(p.b.Y), float64(p.b.Z)
						qx := math.Abs(px-float64(p.a.X)) - hx
						qy := math.Abs(py-float64(p.a.Y)) - hy
						qz := math.Abs(pz-float64(p.a.Z)) - hz
						ox, oy, oz := max(qx, 0.0), max(qy, 0.0), max(qz, 0.0)
						sd := math.Sqrt(ox*ox+oy*oy+oz*oz) + min(max(qx, max(qy, qz)), 0.0)
						scale := min(hx, min(hy, hz))
						u := sd / scale
						if u <= 0 {
							contrib = float64(p.strength) * (1.0 - u)
						} else {
							contrib = float64(p.strength) / (1.0 + u)
						}
					case metaballPlane:
						sd := px*float64(p.b.X) + py*float64(p.b.Y) + pz*float64(p.b.Z) - float64(p.offset)
						u := sd * invPlaneScale
						if u <= 0 {
							contrib = float64(p.strength) * (1.0 - u)
						} else {
							contrib = float64(p.strength) / (1.0 + u)
						}
					}
					sum += contrib
					if withColors && contrib > 0 {
						sumW += contrib
						cr += contrib * float64(p.color.X)
						cg += contrib * float64(p.color.Y)
						cb += contrib * float64(p.color.Z)
						ca += contrib * float64(p.color.W)
					}
				}
				outIdx := jBase + i
				dstValues[outIdx] = cleanMeshFloat32(float32(sum))
				if withColors {
					if sumW > 0 {
						invW := 1.0 / sumW
						dstColors[outIdx] = cleanMeshVec4(math3d.Vec4{
							X: float32(cr * invW),
							Y: float32(cg * invW),
							Z: float32(cb * invW),
							W: float32(ca * invW),
						})
					} else {
						dstColors[outIdx] = white
					}
				}
			}
		}
	}
	return dstValues, dstColors, nil
}
