package mesh3d

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

const samplerMinArea2Sq = 1e-12

// MeshSurfaceSamplerOptions configures [NewMeshSurfaceSamplerWithOptions].
type MeshSurfaceSamplerOptions struct {
	// Weights optionally supplies non-negative per-vertex density weights
	// (len == len(Mesh.Positions)). Each triangle's sampling weight is
	// proportional to triangleArea * (wA + wB + wC) / 3. Triangles with
	// zero total weight are excluded from sampling.
	Weights []float32
	// WeightAttribute optionally names a 1-component custom vertex attribute
	// in [Mesh.Custom] (for example "_DENSITY") to use as per-vertex density
	// weights when Weights is empty. Setting both Weights and WeightAttribute
	// returns an error.
	WeightAttribute string
}

// MeshSurfaceSample is one point sampled from a triangle mesh surface by [MeshSurfaceSampler].
type MeshSurfaceSample struct {
	// Pos is the interpolated point on the mesh surface in the mesh's local space.
	Pos math3d.Vec3
	// SmoothNormal is the unit barycentric-interpolated vertex normal, falling back to
	// FaceNormal when the mesh has no normals or the interpolated normal is degenerate.
	SmoothNormal math3d.Vec3
	// FaceNormal is the unit outward geometric normal of the sampled triangle (CCW winding).
	FaceNormal math3d.Vec3
	// UV is the barycentric-interpolated primary texture coordinate (zero when absent).
	UV math3d.Vec2
	// Color is the barycentric-interpolated linear RGBA vertex color (from LinearColors,
	// or sRGB-decoded from Colors, or opaque white (1, 1, 1, 1) when absent).
	Color math3d.Vec4
	// TriangleIndex is the 0-based index of the sampled triangle in the input mesh.
	TriangleIndex int
	// Barycentric holds the barycentric weights (wA, wB, wC) summing to 1 for vertices (A, B, C).
	Barycentric math3d.Vec3
}

type surfaceSamplerTri struct {
	a, b, c    math3d.Vec3
	faceNormal math3d.Vec3
	na, nb, nc math3d.Vec3
	uva        math3d.Vec2
	uvb        math3d.Vec2
	uvc        math3d.Vec2
	ca, cb, cc math3d.Vec4
	triIndex   int
}

// MeshSurfaceSampler precomputes an area- and weight-weighted cumulative distribution
// over a [Mesh]'s triangles for deterministic O(log T) surface point sampling.
type MeshSurfaceSampler struct {
	tris        []surfaceSamplerTri
	cdf         []float64
	totalWeight float64
	totalArea   float64
	hasNormals  bool
	hasUVs      bool
	hasColors   bool
}

// NewMeshSurfaceSampler builds a uniform area-weighted surface sampler over m.
// Degenerate zero-area triangles are skipped; if m is invalid or has no positive-area
// triangles, an error wrapping [ErrInvalidMesh] is returned.
func NewMeshSurfaceSampler(m Mesh) (*MeshSurfaceSampler, error) {
	return NewMeshSurfaceSamplerWithOptions(m, MeshSurfaceSamplerOptions{})
}

// NewMeshSurfaceSamplerWithOptions builds an area- and optional per-vertex-weight-weighted
// surface sampler over m. Every validation error wraps [ErrInvalidMesh].
func NewMeshSurfaceSamplerWithOptions(m Mesh, opts MeshSurfaceSamplerOptions) (*MeshSurfaceSampler, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	n := len(m.Positions)
	if len(opts.Weights) > 0 && opts.WeightAttribute != "" {
		return nil, fmt.Errorf("%w: sampler options cannot set both Weights and WeightAttribute", ErrInvalidMesh)
	}
	var weights []float32
	if len(opts.Weights) > 0 {
		if len(opts.Weights) != n {
			return nil, fmt.Errorf("%w: %d sampler weights for %d positions", ErrInvalidMesh, len(opts.Weights), n)
		}
		weights = opts.Weights
	} else if opts.WeightAttribute != "" {
		attr, ok := m.Custom[opts.WeightAttribute]
		if !ok {
			return nil, fmt.Errorf("%w: weight attribute %q not found in mesh Custom attributes", ErrInvalidMesh, opts.WeightAttribute)
		}
		if attr.Components != 1 {
			return nil, fmt.Errorf("%w: weight attribute %q has %d components, want 1", ErrInvalidMesh, opts.WeightAttribute, attr.Components)
		}
		if len(attr.Data) != n {
			return nil, fmt.Errorf("%w: weight attribute %q has %d values for %d positions", ErrInvalidMesh, opts.WeightAttribute, len(attr.Data), n)
		}
		weights = attr.Data
	}
	for i, w := range weights {
		if !finite(w) || w < 0 {
			return nil, fmt.Errorf("%w: sampler weight %d is %v, must be finite and >= 0", ErrInvalidMesh, i, w)
		}
	}

	hasNormals := len(m.Normals) == n
	hasUVs := len(m.UVs) == n
	hasLinearColors := len(m.LinearColors) == n
	hasSRGBColors := !hasLinearColors && len(m.Colors) == n
	hasColors := hasLinearColors || hasSRGBColors

	var triCount int
	if len(m.Indices) == 0 {
		triCount = n / 3
	} else {
		triCount = len(m.Indices) / 3
	}

	s := &MeshSurfaceSampler{
		tris:       make([]surfaceSamplerTri, 0, triCount),
		cdf:        make([]float64, 0, triCount),
		hasNormals: hasNormals,
		hasUVs:     hasUVs,
		hasColors:  hasColors,
	}

	addTri := func(triIdx int, i0, i1, i2 uint32) {
		a, b, c := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		area2, fn, ok := triangleArea2AndNormal(a, b, c)
		if !ok {
			return
		}
		area := 0.5 * area2
		weight := area
		if len(weights) > 0 {
			avgW := (float64(weights[i0]) + float64(weights[i1]) + float64(weights[i2])) / 3.0
			weight = area * avgW
			if math.IsNaN(weight) || math.IsInf(weight, 0) || !(weight > 0) {
				return
			}
		}

		tri := surfaceSamplerTri{
			a:          a,
			b:          b,
			c:          c,
			faceNormal: fn,
			triIndex:   triIdx,
		}
		if hasNormals {
			tri.na, tri.nb, tri.nc = m.Normals[i0], m.Normals[i1], m.Normals[i2]
		}
		if hasUVs {
			tri.uva, tri.uvb, tri.uvc = m.UVs[i0], m.UVs[i1], m.UVs[i2]
		}
		if hasLinearColors {
			tri.ca, tri.cb, tri.cc = m.LinearColors[i0], m.LinearColors[i1], m.LinearColors[i2]
		} else if hasSRGBColors {
			tri.ca = srgbColorToLinearVec4(m.Colors[i0])
			tri.cb = srgbColorToLinearVec4(m.Colors[i1])
			tri.cc = srgbColorToLinearVec4(m.Colors[i2])
		}

		s.totalArea += area
		s.totalWeight += weight
		s.tris = append(s.tris, tri)
		s.cdf = append(s.cdf, s.totalWeight)
	}

	if len(m.Indices) == 0 {
		for t := range triCount {
			base := uint32(t * 3)
			addTri(t, base, base+1, base+2)
		}
	} else {
		for t := range triCount {
			base := t * 3
			addTri(t, m.Indices[base], m.Indices[base+1], m.Indices[base+2])
		}
	}

	if len(s.tris) == 0 || !(s.totalWeight > 0) {
		return nil, fmt.Errorf("%w: mesh has no sampleable triangles with positive area and weight", ErrInvalidMesh)
	}
	return s, nil
}

// NewMeshSurfaceSamplerFromTriangles builds an area-weighted surface sampler directly
// from vertex positions and optional triangle indices, safely skipping non-finite,
// out-of-range, and degenerate triangles without returning an error.
// If no valid triangles remain, the returned sampler is empty (TriangleCount() == 0).
func NewMeshSurfaceSamplerFromTriangles(positions []math3d.Vec3, indices []uint32) *MeshSurfaceSampler {
	s := &MeshSurfaceSampler{}
	addTri := func(triIdx int, a, b, c math3d.Vec3) {
		if !a.IsFinite() || !b.IsFinite() || !c.IsFinite() {
			return
		}
		area2, fn, ok := triangleArea2AndNormal(a, b, c)
		if !ok {
			return
		}
		area := 0.5 * area2
		s.totalArea += area
		s.totalWeight += area
		s.tris = append(s.tris, surfaceSamplerTri{
			a:          a,
			b:          b,
			c:          c,
			faceNormal: fn,
			triIndex:   triIdx,
		})
		s.cdf = append(s.cdf, s.totalWeight)
	}

	if len(indices) == 0 {
		for i := 0; i+2 < len(positions); i += 3 {
			addTri(i/3, positions[i], positions[i+1], positions[i+2])
		}
	} else {
		nPos := uint32(len(positions))
		for i := 0; i+2 < len(indices); i += 3 {
			i0, i1, i2 := indices[i], indices[i+1], indices[i+2]
			if i0 >= nPos || i1 >= nPos || i2 >= nPos {
				continue
			}
			addTri(i/3, positions[i0], positions[i1], positions[i2])
		}
	}
	return s
}

// TriangleCount returns the number of valid sampleable triangles in s.
func (s *MeshSurfaceSampler) TriangleCount() int {
	if s == nil {
		return 0
	}
	return len(s.tris)
}

// TotalArea returns the total surface area of all sampleable triangles in s.
func (s *MeshSurfaceSampler) TotalArea() float64 {
	if s == nil {
		return 0
	}
	return s.totalArea
}

// TotalWeight returns the total sampling weight across all sampleable triangles in s.
// When constructed without per-vertex weights, TotalWeight equals TotalArea.
func (s *MeshSurfaceSampler) TotalWeight() float64 {
	if s == nil {
		return 0
	}
	return s.totalWeight
}

// Sample draws one deterministic surface point using three Float64 draws from rng.
// It returns (zero, false) if s is nil/empty or rng is nil.
func (s *MeshSurfaceSampler) Sample(rng *rand.Rand) (MeshSurfaceSample, bool) {
	if s == nil || rng == nil || len(s.tris) == 0 || !(s.totalWeight > 0) {
		return MeshSurfaceSample{}, false
	}
	uTri := rng.Float64()
	u1 := rng.Float64()
	u2 := rng.Float64()
	return s.SampleWith(uTri, u1, u2)
}

// SampleWith draws one deterministic surface point from three uniform variates in [0, 1].
// uTri selects the triangle through the cumulative weight distribution in O(log T);
// u1 and u2 generate a uniform barycentric point on that triangle.
// Returns (zero, false) if s is nil/empty or any variate is non-finite.
func (s *MeshSurfaceSampler) SampleWith(uTri, u1, u2 float64) (MeshSurfaceSample, bool) {
	if s == nil || len(s.tris) == 0 || !(s.totalWeight > 0) {
		return MeshSurfaceSample{}, false
	}
	if !isFinite64(uTri) || !isFinite64(u1) || !isFinite64(u2) {
		return MeshSurfaceSample{}, false
	}
	uTri = clamp01Float64(uTri)
	u1 = clamp01Float64(u1)
	u2 = clamp01Float64(u2)

	u := uTri * s.totalWeight
	idx := sort.SearchFloat64s(s.cdf, u)
	if idx >= len(s.tris) {
		idx = len(s.tris) - 1
	}
	tri := s.tris[idx]

	r1 := math.Sqrt(u1)
	wA := 1.0 - r1
	wB := r1 * (1.0 - u2)
	wC := r1 * u2

	pos := math3d.Vec3{
		X: float32(float64(tri.a.X)*wA + float64(tri.b.X)*wB + float64(tri.c.X)*wC),
		Y: float32(float64(tri.a.Y)*wA + float64(tri.b.Y)*wB + float64(tri.c.Y)*wC),
		Z: float32(float64(tri.a.Z)*wA + float64(tri.b.Z)*wB + float64(tri.c.Z)*wC),
	}

	smoothN := tri.faceNormal
	if s.hasNormals {
		nx := float64(tri.na.X)*wA + float64(tri.nb.X)*wB + float64(tri.nc.X)*wC
		ny := float64(tri.na.Y)*wA + float64(tri.nb.Y)*wB + float64(tri.nc.Y)*wC
		nz := float64(tri.na.Z)*wA + float64(tri.nb.Z)*wB + float64(tri.nc.Z)*wC
		lenSq := nx*nx + ny*ny + nz*nz
		if lenSq > 1e-12 && isFinite64(lenSq) {
			inv := 1.0 / math.Sqrt(lenSq)
			smoothN = math3d.Vec3{X: float32(nx * inv), Y: float32(ny * inv), Z: float32(nz * inv)}
		}
	}

	var uv math3d.Vec2
	if s.hasUVs {
		uv = math3d.Vec2{
			X: float32(float64(tri.uva.X)*wA + float64(tri.uvb.X)*wB + float64(tri.uvc.X)*wC),
			Y: float32(float64(tri.uva.Y)*wA + float64(tri.uvb.Y)*wB + float64(tri.uvc.Y)*wC),
		}
	}

	col := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	if s.hasColors {
		col = math3d.Vec4{
			X: float32(float64(tri.ca.X)*wA + float64(tri.cb.X)*wB + float64(tri.cc.X)*wC),
			Y: float32(float64(tri.ca.Y)*wA + float64(tri.cb.Y)*wB + float64(tri.cc.Y)*wC),
			Z: float32(float64(tri.ca.Z)*wA + float64(tri.cb.Z)*wB + float64(tri.cc.Z)*wC),
			W: float32(float64(tri.ca.W)*wA + float64(tri.cb.W)*wB + float64(tri.cc.W)*wC),
		}
	}

	return MeshSurfaceSample{
		Pos:           pos,
		SmoothNormal:  smoothN,
		FaceNormal:    tri.faceNormal,
		UV:            uv,
		Color:         col,
		TriangleIndex: tri.triIndex,
		Barycentric:   math3d.Vec3{X: float32(wA), Y: float32(wB), Z: float32(wC)},
	}, true
}

// SampleN deterministically draws n surface samples from s using a PCG generator seeded from seed.
// Returns nil if s is nil/empty or n <= 0.
func (s *MeshSurfaceSampler) SampleN(seed uint64, n int) []MeshSurfaceSample {
	if s == nil || n <= 0 || len(s.tris) == 0 || !(s.totalWeight > 0) {
		return nil
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	out := make([]MeshSurfaceSample, n)
	for i := range n {
		sample, _ := s.Sample(rng)
		out[i] = sample
	}
	return out
}

func triangleArea2AndNormal(a, b, c math3d.Vec3) (area2 float64, normal math3d.Vec3, ok bool) {
	abx := float64(b.X) - float64(a.X)
	aby := float64(b.Y) - float64(a.Y)
	abz := float64(b.Z) - float64(a.Z)
	acx := float64(c.X) - float64(a.X)
	acy := float64(c.Y) - float64(a.Y)
	acz := float64(c.Z) - float64(a.Z)
	cx := aby*acz - abz*acy
	cy := abz*acx - abx*acz
	cz := abx*acy - aby*acx
	area2Sq := cx*cx + cy*cy + cz*cz
	if !isFinite64(area2Sq) || !(area2Sq > samplerMinArea2Sq) {
		return 0, math3d.Vec3{}, false
	}
	area2 = math.Sqrt(area2Sq)
	if !isFinite64(area2) || !(area2 > 0) {
		return 0, math3d.Vec3{}, false
	}
	inv := 1.0 / area2
	return area2, math3d.Vec3{
		X: float32(cx * inv),
		Y: float32(cy * inv),
		Z: float32(cz * inv),
	}, true
}

func isFinite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clamp01Float64(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func srgbColorToLinearVec4(c core.Color) math3d.Vec4 {
	if c == core.Transparent {
		return math3d.Vec4{}
	}
	r, g, b, a := c.Components()
	return math3d.Vec4{
		X: srgbChannelToLinear(float64(r)),
		Y: srgbChannelToLinear(float64(g)),
		Z: srgbChannelToLinear(float64(b)),
		W: float32(a),
	}
}

func srgbChannelToLinear(c float64) float32 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 1
	}
	if c <= 0.04045 {
		return float32(c / 12.92)
	}
	return float32(math.Pow((c+0.055)/1.055, 2.4))
}
