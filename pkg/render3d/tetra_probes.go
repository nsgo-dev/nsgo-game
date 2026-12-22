package render3d

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"sort"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"go.yaml.in/yaml/v3"
)

const (
	// MaxTetrahedralProbes caps the total number of probes accepted in a [TetrahedralProbeVolume].
	MaxTetrahedralProbes = 65536

	// MaxTetrahedralCells caps the total number of tetrahedra accepted when decoding a [TetrahedralProbeVolumeDoc].
	MaxTetrahedralCells = 524288

	tetraProbeFormatVersion = LightProbeGridVersion
	tetraMaxGridDim         = 32
	tetraOrientEps          = 1e-13
	tetraSphereEps          = 1e-13
	tetraBaryEps            = 1e-6
)

// tetFaceVerts lists the 3 local vertex indices of the face opposite local vertex opp
// for a positively oriented tetrahedron (orient3d(v0, v1, v2, v3) > 0), ordered so
// (v[b] - v[a]) x (v[c] - v[a]) points OUTWARD away from v[opp].
var tetFaceVerts = [4][3]int{
	{1, 2, 3}, // opposite v0
	{0, 3, 2}, // opposite v1
	{0, 1, 3}, // opposite v2
	{0, 2, 1}, // opposite v3
}

// TetraProbe is one world-space L2 spherical harmonic light probe inside a [TetrahedralProbeVolume].
type TetraProbe struct {
	// Position is the probe's world-space sample position (used for Delaunay tetrahedralization and barycentric weights).
	Position math3d.Vec3
	// SH holds the baked cosine-convolved L2 spherical harmonic irradiance coefficients.
	SH IrradianceSH
	// Validity is the probe's validity weight in [0, 1] (0 for probes embedded inside solid geometry, 1 for open-space probes).
	// When every probe passed to [NewTetrahedralProbeVolume] has Validity == 0, Invalid == false, and BackfaceFraction == 0,
	// all probes default to Validity = 1.
	Validity float32
	// BackfaceFraction records the fraction of rays that hit backfaces during baking, in [0, 1].
	BackfaceFraction float32
	// VirtualOffset records the world-space offset applied away from nearby walls during baking.
	VirtualOffset math3d.Vec3
	// Normal optionally records the outward room direction away from a nearby wall (zero when unconstrained).
	// Used by [TetrahedralProbeVolume.SampleSHWithNormal] to suppress light leaks across thin separating walls.
	Normal math3d.Vec3
	// WallDistance optionally records the distance from Position to the nearest wall plane behind -Normal
	// (> 0 when baked near a wall). Used with Normal to evaluate exact wall-side half-space consistency.
	WallDistance float32
	// Invalid explicitly marks a probe embedded inside solid geometry so it receives zero blend weight.
	Invalid bool
}

// EffectiveValidity returns p's clamped validity weight in [0, 1], returning 0 when Invalid is true.
func (p TetraProbe) EffectiveValidity() float32 {
	if p.Invalid || !finite(p.Validity) || p.Validity <= 0 {
		return 0
	}
	if p.Validity >= 1 {
		return 1
	}
	return p.Validity
}

// Tetrahedron is one positively oriented Delaunay tetrahedron inside a [TetrahedralProbeVolume].
type Tetrahedron struct {
	// Vertices indexes four probes in [TetrahedralProbeVolume.Probes] with positive orientation orient3d(v0, v1, v2, v3) > 0.
	Vertices [4]int32
	// Neighbors[f] is the index of the adjacent tetrahedron sharing the face opposite Vertices[f], or -1 on the convex hull boundary.
	Neighbors [4]int32
}

// TetraQueryResult holds the barycentric lookup result of [TetrahedralProbeVolume.Query].
type TetraQueryResult struct {
	// Tetrahedron is the containing tetrahedron index, or the nearest convex-hull boundary tetrahedron when Exterior is true (-1 when empty or degenerate).
	Tetrahedron int32
	// Indices holds up to four contributing probe indices in [TetrahedralProbeVolume.Probes] (-1 for unused slots).
	Indices [4]int32
	// Weights holds the non-negative barycentric or boundary-projection weights corresponding to Indices, summing to 1 when valid.
	Weights [4]float32
	// Exterior is true when the queried position lay outside the probe convex hull and was projected onto the hull boundary (or when empty/invalid).
	Exterior bool
}

type tetraHullFace struct {
	tet      int32
	localOpp int8
	verts    [3]int32
	normal   math3d.Vec3
	bounds   math3d.AABB
}

// tetraAccel holds immutable spatial lookup structures published atomically so concurrent Query/SampleSH
// calls are race-free even on freshly decoded or manually populated volumes.
type tetraAccel struct {
	hullFaces  []tetraHullFace
	gridCounts [3]int
	gridMin    math3d.Vec3
	gridInvSz  math3d.Vec3
	cellSeeds  []int32
	degenerate bool
	degenTris  [][3]int32
}

// TetrahedralProbeVolume stores an irregular 3D cloud of L2 spherical harmonic light probes partitioned by
// a 3D Delaunay tetrahedralization for O(1) cell-seeded tetrahedral walks, C0-continuous barycentric SH
// interpolation inside the convex hull, and C0-continuous closest-point projection outside the hull.
type TetrahedralProbeVolume struct {
	Probes     []TetraProbe
	Tetrahedra []Tetrahedron
	Bounds     math3d.AABB
	FallbackSH IrradianceSH

	accel atomic.Pointer[tetraAccel]
}

// NewTetrahedralProbeVolume builds a [TetrahedralProbeVolume] from an arbitrary 3D probe cloud using
// pure-Go 3D Bowyer-Watson Delaunay tetrahedralization, neighbor adjacency construction, convex-hull
// extraction, and a spatial seed grid for O(1) tetrahedral walk queries.
//
// Duplicate probe positions within a small scene-relative tolerance are deterministically merged
// (keeping the higher-validity probe), non-finite probes are rejected with [ErrInvalidProbe], and
// degenerate clouds (< 4 unique probes, collinear, or coplanar) degrade gracefully without crashing or
// producing zero-volume tetrahedra.
func NewTetrahedralProbeVolume(probes []TetraProbe) (*TetrahedralProbeVolume, error) {
	return BuildTetrahedralProbeVolume(probes, IrradianceSH{})
}

// BuildTetrahedralProbeVolume constructs a [TetrahedralProbeVolume] with fallbackSH used when the volume
// has no valid probes.
func BuildTetrahedralProbeVolume(probes []TetraProbe, fallbackSH IrradianceSH) (*TetrahedralProbeVolume, error) {
	if len(probes) > MaxTetrahedralProbes {
		return nil, fmt.Errorf("%w: tetrahedral probe count %d exceeds maximum %d", ErrInvalidProbe, len(probes), MaxTetrahedralProbes)
	}
	if err := validateTetraSH(fallbackSH, "fallbackSH"); err != nil {
		return nil, err
	}
	for i := range probes {
		if err := validateTetraProbe(i, &probes[i]); err != nil {
			return nil, err
		}
	}

	vol := &TetrahedralProbeVolume{
		FallbackSH: fallbackSH,
	}
	if len(probes) == 0 {
		vol.rebuildAccelerators()
		return vol, nil
	}

	// Normalize default validity: if no probe specifies a positive Validity, Invalid, or BackfaceFraction,
	// default all probes to Validity = 1 so manually constructed TetraProbe{Position, SH} slices work directly.
	anyExplicitValidity := false
	for i := range probes {
		if probes[i].Validity > 0 || probes[i].Invalid || probes[i].BackfaceFraction > 0 {
			anyExplicitValidity = true
			break
		}
	}

	cleaned := make([]TetraProbe, len(probes))
	minX, minY, minZ := math.MaxFloat64, math.MaxFloat64, math.MaxFloat64
	maxX, maxY, maxZ := -math.MaxFloat64, -math.MaxFloat64, -math.MaxFloat64
	for i, p := range probes {
		if !anyExplicitValidity {
			p.Validity = 1
		} else if p.Invalid {
			p.Validity = 0
		}
		if p.Normal.LenSq() > 1e-12 {
			p.Normal = p.Normal.Norm()
		} else {
			p.Normal = math3d.Vec3Zero()
			p.WallDistance = 0
		}
		cleaned[i] = p
		px, py, pz := float64(p.Position.X), float64(p.Position.Y), float64(p.Position.Z)
		if px < minX {
			minX = px
		}
		if py < minY {
			minY = py
		}
		if pz < minZ {
			minZ = pz
		}
		if px > maxX {
			maxX = px
		}
		if py > maxY {
			maxY = py
		}
		if pz > maxZ {
			maxZ = pz
		}
	}

	// Deduplicate coincident probes in O(N) using a spatial hash grid (checking the 27 neighboring cells).
	maxExt := math.Max(maxX-minX, math.Max(maxY-minY, maxZ-minZ))
	dedupEps := math.Max(maxExt*1e-5, 1e-5)
	dedupEpsSq := dedupEps * dedupEps
	invCell := 1.0 / dedupEps

	type cellKey struct{ ix, iy, iz int64 }
	grid := make(map[cellKey][]int, len(cleaned))
	unique := make([]TetraProbe, 0, len(cleaned))

	for i := range cleaned {
		p := cleaned[i]
		px, py, pz := float64(p.Position.X), float64(p.Position.Y), float64(p.Position.Z)
		cx := int64(math.Floor((px - minX) * invCell))
		cy := int64(math.Floor((py - minY) * invCell))
		cz := int64(math.Floor((pz - minZ) * invCell))

		dupIdx := -1
		for dz := int64(-1); dz <= 1; dz++ {
			for dy := int64(-1); dy <= 1; dy++ {
				for dx := int64(-1); dx <= 1; dx++ {
					for _, j := range grid[cellKey{cx + dx, cy + dy, cz + dz}] {
						dxp := px - float64(unique[j].Position.X)
						dyp := py - float64(unique[j].Position.Y)
						dzp := pz - float64(unique[j].Position.Z)
						if dxp*dxp+dyp*dyp+dzp*dzp <= dedupEpsSq {
							if dupIdx < 0 || j < dupIdx {
								dupIdx = j
							}
						}
					}
				}
			}
		}
		if dupIdx >= 0 {
			// Keep the probe with higher validity (ties keep earlier probe for determinism).
			if p.EffectiveValidity() > unique[dupIdx].EffectiveValidity() {
				unique[dupIdx] = p
			}
			continue
		}
		idx := len(unique)
		unique = append(unique, p)
		ck := cellKey{cx, cy, cz}
		grid[ck] = append(grid[ck], idx)
	}

	vol.Probes = unique
	vol.Bounds = math3d.AABBEmpty()
	for i := range unique {
		vol.Bounds = vol.Bounds.ExpandPoint(unique[i].Position)
	}

	if err := vol.tetrahedralize(); err != nil {
		return nil, err
	}
	vol.rebuildAccelerators()
	return vol, nil
}

func validateTetraSH(sh IrradianceSH, name string) error {
	for k := range 9 {
		for ch := range 3 {
			if !finite(sh.Coeff[k][ch]) {
				return fmt.Errorf("%w: %s SH coefficient %d channel %d is not finite", ErrInvalidProbe, name, k, ch)
			}
		}
	}
	return nil
}

func validateTetraProbe(i int, p *TetraProbe) error {
	if !finite3(p.Position) {
		return fmt.Errorf("%w: probe %d position is not finite", ErrInvalidProbe, i)
	}
	if !finite3(p.VirtualOffset) {
		return fmt.Errorf("%w: probe %d virtualOffset is not finite", ErrInvalidProbe, i)
	}
	if !finite3(p.Normal) {
		return fmt.Errorf("%w: probe %d normal is not finite", ErrInvalidProbe, i)
	}
	if !finite(p.WallDistance) || p.WallDistance < 0 {
		return fmt.Errorf("%w: probe %d wallDistance %v must be finite and non-negative", ErrInvalidProbe, i, p.WallDistance)
	}
	if !finite(p.Validity) || p.Validity < 0 || p.Validity > 1 {
		return fmt.Errorf("%w: probe %d validity %v must be finite and in [0, 1]", ErrInvalidProbe, i, p.Validity)
	}
	if !finite(p.BackfaceFraction) || p.BackfaceFraction < 0 || p.BackfaceFraction > 1 {
		return fmt.Errorf("%w: probe %d backfaceFraction %v must be finite and in [0, 1]", ErrInvalidProbe, i, p.BackfaceFraction)
	}
	return validateTetraSH(p.SH, fmt.Sprintf("probe %d", i))
}

func validateNeighborSymmetry(nTets int, getVerts func(int) [4]int32, getNeighbors func(int) [4]int32) (badTet, badFace int, badNb int32, ok bool) {
	for ti := range nTets {
		v := getVerts(ti)
		nbArr := getNeighbors(ti)
		for f := range 4 {
			nb := nbArr[f]
			if nb < 0 {
				continue
			}
			fv := tetFaceVerts[f]
			myKey := makeFaceKey(v[fv[0]], v[fv[1]], v[fv[2]])
			nbV := getVerts(int(nb))
			nbN := getNeighbors(int(nb))
			matched := false
			for nf := range 4 {
				if nbN[nf] == int32(ti) {
					nfv := tetFaceVerts[nf]
					if makeFaceKey(nbV[nfv[0]], nbV[nfv[1]], nbV[nfv[2]]) == myKey {
						matched = true
						break
					}
				}
			}
			if !matched {
				return ti, f, nb, false
			}
		}
	}
	return 0, 0, 0, true
}

// Validate checks that v's probes, bounds, and tetrahedral mesh indices, neighbor symmetry, and orientations are valid.
// Every error wraps [ErrInvalidProbe].
func (v *TetrahedralProbeVolume) Validate() error {
	if v == nil {
		return fmt.Errorf("%w: nil tetrahedral probe volume", ErrInvalidProbe)
	}
	if len(v.Probes) > MaxTetrahedralProbes {
		return fmt.Errorf("%w: tetrahedral probe count %d exceeds maximum %d", ErrInvalidProbe, len(v.Probes), MaxTetrahedralProbes)
	}
	if len(v.Tetrahedra) > MaxTetrahedralCells {
		return fmt.Errorf("%w: tetrahedron count %d exceeds maximum %d", ErrInvalidProbe, len(v.Tetrahedra), MaxTetrahedralCells)
	}
	if err := validateTetraSH(v.FallbackSH, "fallbackSH"); err != nil {
		return err
	}
	for i := range v.Probes {
		if err := validateTetraProbe(i, &v.Probes[i]); err != nil {
			return err
		}
	}
	if len(v.Probes) > 0 {
		if !finite3(v.Bounds.Min) || !finite3(v.Bounds.Max) ||
			v.Bounds.Min.X > v.Bounds.Max.X || v.Bounds.Min.Y > v.Bounds.Max.Y || v.Bounds.Min.Z > v.Bounds.Max.Z {
			return fmt.Errorf("%w: tetrahedral probe volume bounds are invalid", ErrInvalidProbe)
		}
	}
	nProbes := int32(len(v.Probes))
	nTets := int32(len(v.Tetrahedra))
	for ti, tet := range v.Tetrahedra {
		for k := range 4 {
			vi := tet.Vertices[k]
			if vi < 0 || vi >= nProbes {
				return fmt.Errorf("%w: tetrahedron %d vertex %d index %d out of range [0, %d)", ErrInvalidProbe, ti, k, vi, nProbes)
			}
			for j := k + 1; j < 4; j++ {
				if vi == tet.Vertices[j] {
					return fmt.Errorf("%w: tetrahedron %d has duplicate vertex index %d", ErrInvalidProbe, ti, vi)
				}
			}
			nb := tet.Neighbors[k]
			if nb < -1 || nb >= nTets || nb == int32(ti) {
				return fmt.Errorf("%w: tetrahedron %d neighbor %d index %d out of range", ErrInvalidProbe, ti, k, nb)
			}
		}
		p0 := tetraVec3From32(v.Probes[tet.Vertices[0]].Position)
		p1 := tetraVec3From32(v.Probes[tet.Vertices[1]].Position)
		p2 := tetraVec3From32(v.Probes[tet.Vertices[2]].Position)
		p3 := tetraVec3From32(v.Probes[tet.Vertices[3]].Position)
		if !(orient3d64(p0, p1, p2, p3) > 0) {
			return fmt.Errorf("%w: tetrahedron %d has non-positive orientation", ErrInvalidProbe, ti)
		}
	}
	if ti, f, nb, ok := validateNeighborSymmetry(
		len(v.Tetrahedra),
		func(i int) [4]int32 { return v.Tetrahedra[i].Vertices },
		func(i int) [4]int32 { return v.Tetrahedra[i].Neighbors },
	); !ok {
		return fmt.Errorf("%w: tetrahedron %d face %d neighbor %d is not symmetric across the shared face", ErrInvalidProbe, ti, f, nb)
	}
	return nil
}

// --- Robust Float64 Geometric Predicates ---

type tetraVec3d struct{ x, y, z float64 }

func tetraVec3From32(v math3d.Vec3) tetraVec3d {
	return tetraVec3d{float64(v.X), float64(v.Y), float64(v.Z)}
}

func (a tetraVec3d) sub(b tetraVec3d) tetraVec3d {
	return tetraVec3d{a.x - b.x, a.y - b.y, a.z - b.z}
}

func (a tetraVec3d) dot(b tetraVec3d) float64 {
	return a.x*b.x + a.y*b.y + a.z*b.z
}

func (a tetraVec3d) cross(b tetraVec3d) tetraVec3d {
	return tetraVec3d{
		a.y*b.z - a.z*b.y,
		a.z*b.x - a.x*b.z,
		a.x*b.y - a.y*b.x,
	}
}

func (a tetraVec3d) lenSq() float64 {
	return a.x*a.x + a.y*a.y + a.z*a.z
}

// orient3d64 returns dot((b-a) x (c-a), d-a), positive when d lies on the positive right-hand normal side of (a,b,c).
func orient3d64(a, b, c, d tetraVec3d) float64 {
	ab := b.sub(a)
	ac := c.sub(a)
	ad := d.sub(a)
	return ab.cross(ac).dot(ad)
}

// inSphere64 returns the 4x4 insphere determinant for a positively oriented tetrahedron (a,b,c,d) and query point p.
// For orient3d64(a,b,c,d) > 0: negative => p is strictly INSIDE circumsphere, zero => cospherical, positive => OUTSIDE.
func inSphere64(a, b, c, d, p tetraVec3d) float64 {
	ax, ay, az := a.x-p.x, a.y-p.y, a.z-p.z
	bx, by, bz := b.x-p.x, b.y-p.y, b.z-p.z
	cx, cy, cz := c.x-p.x, c.y-p.y, c.z-p.z
	dx, dy, dz := d.x-p.x, d.y-p.y, d.z-p.z

	al := ax*ax + ay*ay + az*az
	bl := bx*bx + by*by + bz*bz
	cl := cx*cx + cy*cy + cz*cz
	dl := dx*dx + dy*dy + dz*dz

	ab := ax*by - bx*ay
	bc := bx*cy - cx*by
	cd := cx*dy - dx*cy
	da := dx*ay - ax*dy
	ac := ax*cy - cx*ay
	bd := bx*dy - dx*by

	abc := az*bc - bz*ac + cz*ab
	bcd := bz*cd - cz*bd + dz*bc
	cda := cz*da + dz*ac + az*cd
	dab := dz*ab + az*bd + bz*da

	return -al*bcd + bl*cda - cl*dab + dl*abc
}

// --- Pure-Go 3D Bowyer-Watson Delaunay Tetrahedralization ---

type bwTet struct {
	v     [4]int32
	nb    [4]int32
	alive bool
}

type faceKey struct {
	a, b, c int32 // sorted ascending
}

func makeFaceKey(a, b, c int32) faceKey {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b, c = c, b
	}
	if a > b {
		a, b = b, a
	}
	return faceKey{a: a, b: b, c: c}
}

func (v *TetrahedralProbeVolume) tetrahedralize() error {
	n := len(v.Probes)
	if n < 4 {
		v.Tetrahedra = nil
		return nil
	}

	// Normalize coordinates uniformly into [-0.5, 0.5]^3 preserving Euclidean angles and spheres.
	center := tetraVec3d{
		0.5 * (float64(v.Bounds.Min.X) + float64(v.Bounds.Max.X)),
		0.5 * (float64(v.Bounds.Min.Y) + float64(v.Bounds.Max.Y)),
		0.5 * (float64(v.Bounds.Min.Z) + float64(v.Bounds.Max.Z)),
	}
	extX := float64(v.Bounds.Max.X) - float64(v.Bounds.Min.X)
	extY := float64(v.Bounds.Max.Y) - float64(v.Bounds.Min.Y)
	extZ := float64(v.Bounds.Max.Z) - float64(v.Bounds.Min.Z)
	maxExt := math.Max(extX, math.Max(extY, extZ))
	if !(maxExt > 1e-12) {
		v.Tetrahedra = nil
		return nil
	}
	invScale := 1.0 / maxExt

	pts := make([]tetraVec3d, n+4)
	for i := range n {
		p := tetraVec3From32(v.Probes[i].Position)
		pts[i] = tetraVec3d{
			(p.x - center.x) * invScale,
			(p.y - center.y) * invScale,
			(p.z - center.z) * invScale,
		}
	}

	// Check affine dimension: pick well-conditioned 3D simplex to detect collinear/coplanar clouds.
	i0 := 0
	i1 := -1
	bestD2 := 0.0
	for i := 1; i < n; i++ {
		d2 := pts[i].sub(pts[i0]).lenSq()
		if d2 > bestD2 {
			bestD2 = d2
			i1 = i
		}
	}
	if i1 < 0 || bestD2 < 1e-14 {
		v.Tetrahedra = nil
		return nil
	}
	e01 := pts[i1].sub(pts[i0])
	i2 := -1
	bestArea2 := 0.0
	for i := range n {
		if i == i0 || i == i1 {
			continue
		}
		a2 := e01.cross(pts[i].sub(pts[i0])).lenSq()
		if a2 > bestArea2 {
			bestArea2 = a2
			i2 = i
		}
	}
	if i2 < 0 || bestArea2 < 1e-16 {
		v.Tetrahedra = nil
		return nil
	}
	i3 := -1
	bestVol := 0.0
	for i := range n {
		if i == i0 || i == i1 || i == i2 {
			continue
		}
		vol := math.Abs(orient3d64(pts[i0], pts[i1], pts[i2], pts[i]))
		if vol > bestVol {
			bestVol = vol
			i3 = i
		}
	}
	if i3 < 0 || bestVol < 1e-12 {
		v.Tetrahedra = nil
		return nil
	}

	// Build a generously scaled super-tetrahedron enclosing [-0.5, 0.5]^3 (large enough for high aspect ratios).
	const superR = 100.0
	pts[n+0] = tetraVec3d{-superR, -superR, -superR}
	pts[n+1] = tetraVec3d{3 * superR, -superR, -superR}
	pts[n+2] = tetraVec3d{-superR, 3 * superR, -superR}
	pts[n+3] = tetraVec3d{-superR, -superR, 3 * superR}

	tets := make([]bwTet, 1, n*6)
	tets[0] = bwTet{
		v:     [4]int32{int32(n), int32(n + 1), int32(n + 2), int32(n + 3)},
		nb:    [4]int32{-1, -1, -1, -1},
		alive: true,
	}

	// Deterministic spatial insertion order (Morton Z-order) improves tetrahedral walk locality.
	order := make([]int32, n)
	for i := range n {
		order[i] = int32(i)
	}
	sort.Slice(order, func(a, b int) bool {
		pa, pb := pts[order[a]], pts[order[b]]
		ka := mortonKey3D(pa)
		kb := mortonKey3D(pb)
		if ka != kb {
			return ka < kb
		}
		return order[a] < order[b]
	})

	lastTet := int32(0)
	inBad := make([]uint32, 0, n*6)
	isSeed := make([]uint32, 0, n*6)
	visited := make([]uint32, 0, n*6)
	var stamp uint32

	ensureCap := func(sz int) {
		if len(inBad) < sz {
			grow := max(sz, cap(inBad)*2+64)
			nb := make([]uint32, grow)
			copy(nb, inBad)
			inBad = nb
			ns := make([]uint32, grow)
			copy(ns, isSeed)
			isSeed = ns
			nv := make([]uint32, grow)
			copy(nv, visited)
			visited = nv
		}
	}
	ensureCap(len(tets))

	var badList []int32
	var queue []int32
	type boundaryFace struct {
		a, b, c int32 // outward CCW order from cavity
		outerNb int32 // tetrahedron outside cavity across this face (-1 on super-tet boundary)
		outerOp int8  // local vertex index in outerNb opposite this face
	}
	var boundary []boundaryFace
	faceMap := make(map[faceKey]struct {
		tet int32
		opp int8
	}, 64)

	findContaining := func(p tetraVec3d, start int32) int32 {
		cur := start
		if cur < 0 || int(cur) >= len(tets) || !tets[cur].alive {
			cur = -1
			for i := int32(len(tets) - 1); i >= 0; i-- {
				if tets[i].alive {
					cur = i
					break
				}
			}
		}
		if cur < 0 {
			return -1
		}
		// Directed walk to the tetrahedron containing p.
		for range min(len(tets)+16, 4096) {
			t := &tets[cur]
			worstFace := -1
			worstVal := -tetraOrientEps
			// Point is outside face f (outward normal (B-A)x(C-A)) when orient3d(A, C, B, p) < 0.
			for f := range 4 {
				fv := tetFaceVerts[f]
				val := orient3d64(pts[t.v[fv[0]]], pts[t.v[fv[2]]], pts[t.v[fv[1]]], p)
				if val < worstVal {
					worstVal = val
					worstFace = f
				}
			}
			if worstFace < 0 {
				return cur
			}
			next := t.nb[worstFace]
			if next < 0 || !tets[next].alive {
				break
			}
			cur = next
		}
		// Fallback linear scan if numerical walk stalled.
		best := int32(-1)
		bestMin := -math.MaxFloat64
		for i := range tets {
			if !tets[i].alive {
				continue
			}
			t := &tets[i]
			minVal := math.MaxFloat64
			for f := range 4 {
				fv := tetFaceVerts[f]
				val := orient3d64(pts[t.v[fv[0]]], pts[t.v[fv[2]]], pts[t.v[fv[1]]], p)
				if val < minVal {
					minVal = val
				}
			}
			if minVal >= -tetraOrientEps {
				return int32(i)
			}
			if minVal > bestMin {
				bestMin = minVal
				best = int32(i)
			}
		}
		return best
	}

	collectBoundary := func(p tetraVec3d, curStamp uint32) ([]boundaryFace, bool) {
		boundary = boundary[:0]
		for _, ti := range badList {
			if inBad[ti] != curStamp {
				continue
			}
			t := &tets[ti]
			for f := range 4 {
				nb := t.nb[f]
				if nb >= 0 && inBad[nb] == curStamp {
					continue
				}
				fv := tetFaceVerts[f]
				a, b, c := t.v[fv[0]], t.v[fv[1]], t.v[fv[2]]
				if !(orient3d64(pts[a], pts[c], pts[b], p) > 0) {
					return nil, false
				}
				outerOp := int8(-1)
				if nb >= 0 {
					for of := range 4 {
						if tets[nb].nb[of] == ti {
							outerOp = int8(of)
							break
						}
					}
				}
				boundary = append(boundary, boundaryFace{
					a:       a,
					b:       b,
					c:       c,
					outerNb: nb,
					outerOp: outerOp,
				})
			}
		}
		return boundary, len(boundary) > 0
	}

	pruneDisconnected := func(seed int32, curStamp uint32) bool {
		if len(badList) <= 1 {
			return false
		}
		stamp++
		visStamp := stamp
		queue = queue[:0]
		visited[seed] = visStamp
		queue = append(queue, seed)
		for head := 0; head < len(queue); head++ {
			ti := queue[head]
			for f := range 4 {
				nb := tets[ti].nb[f]
				if nb >= 0 && inBad[nb] == curStamp && visited[nb] != visStamp {
					visited[nb] = visStamp
					queue = append(queue, nb)
				}
			}
		}
		pruned := false
		if len(queue) < len(badList) {
			for _, ti := range badList {
				if inBad[ti] == curStamp && visited[ti] != visStamp {
					inBad[ti] = 0
					pruned = true
				}
			}
			badList = append(badList[:0], queue...)
		}
		return pruned
	}

	for _, pi := range order {
		p := pts[pi]
		seed := findContaining(p, lastTet)
		if seed < 0 {
			continue
		}

		stamp++
		cavStamp := stamp
		ensureCap(len(tets))
		badList = badList[:0]
		queue = queue[:0]

		// Seed cavity with seed tet; expand across any face p lies on and across circumsphere-violating neighbors.
		inBad[seed] = cavStamp
		isSeed[seed] = cavStamp
		badList = append(badList, seed)
		queue = append(queue, seed)

		for head := 0; head < len(queue); head++ {
			ti := queue[head]
			t := &tets[ti]
			for f := range 4 {
				nb := t.nb[f]
				if nb < 0 || !tets[nb].alive || inBad[nb] == cavStamp {
					continue
				}
				fv := tetFaceVerts[f]
				faceOrient := orient3d64(pts[t.v[fv[0]]], pts[t.v[fv[2]]], pts[t.v[fv[1]]], p)
				onFace := isSeed[ti] == cavStamp && faceOrient <= tetraOrientEps
				nt := &tets[nb]
				inSph := inSphere64(pts[nt.v[0]], pts[nt.v[1]], pts[nt.v[2]], pts[nt.v[3]], p) < -tetraSphereEps
				if onFace || inSph {
					inBad[nb] = cavStamp
					if onFace {
						isSeed[nb] = cavStamp
					}
					badList = append(badList, nb)
					queue = append(queue, nb)
				}
			}
		}

		// Iterate star-shapedness repair AND connected-component pruning together to a fixed point
		// so pruning disconnected tets cannot expose a non-positive boundary face.
		for iter := 0; iter < len(badList)*2+16; iter++ {
			changed := false
			for idx := 0; idx < len(badList); idx++ {
				ti := badList[idx]
				if inBad[ti] != cavStamp {
					continue
				}
				t := &tets[ti]
				for f := range 4 {
					nb := t.nb[f]
					if nb >= 0 && inBad[nb] == cavStamp {
						continue
					}
					fv := tetFaceVerts[f]
					vol := orient3d64(pts[t.v[fv[0]]], pts[t.v[fv[2]]], pts[t.v[fv[1]]], p)
					if vol > tetraOrientEps {
						continue
					}
					if isSeed[ti] != cavStamp {
						inBad[ti] = 0
						changed = true
						break
					}
					if nb >= 0 && tets[nb].alive && inBad[nb] != cavStamp {
						inBad[nb] = cavStamp
						isSeed[nb] = cavStamp
						badList = append(badList, nb)
						changed = true
					}
				}
			}
			if pruneDisconnected(seed, cavStamp) {
				changed = true
			}
			if !changed {
				break
			}
		}

		faces, allPositive := collectBoundary(p, cavStamp)
		if !allPositive {
			// Fall back to splitting only the minimal seed cluster containing p (guaranteed star-shaped).
			stamp++
			cavStamp = stamp
			badList = badList[:0]
			queue = queue[:0]
			inBad[seed] = cavStamp
			isSeed[seed] = cavStamp
			badList = append(badList, seed)
			queue = append(queue, seed)
			for head := 0; head < len(queue); head++ {
				ti := queue[head]
				t := &tets[ti]
				for f := range 4 {
					nb := t.nb[f]
					if nb < 0 || !tets[nb].alive || inBad[nb] == cavStamp {
						continue
					}
					fv := tetFaceVerts[f]
					if orient3d64(pts[t.v[fv[0]]], pts[t.v[fv[2]]], pts[t.v[fv[1]]], p) <= tetraOrientEps {
						inBad[nb] = cavStamp
						isSeed[nb] = cavStamp
						badList = append(badList, nb)
						queue = append(queue, nb)
					}
				}
			}
			faces, allPositive = collectBoundary(p, cavStamp)
			if !allPositive {
				continue
			}
		}

		// Mark cavity tets dead.
		for _, ti := range badList {
			if inBad[ti] == cavStamp {
				tets[ti].alive = false
			}
		}

		// Create one new positively oriented tet (a, c, b, pi) per boundary face and wire neighbors.
		clear(faceMap)
		baseIdx := int32(len(tets))
		for bi, bf := range faces {
			ntIdx := baseIdx + int32(bi)
			nt := bwTet{
				v:     [4]int32{bf.a, bf.c, bf.b, pi},
				nb:    [4]int32{-1, -1, -1, bf.outerNb},
				alive: true,
			}
			if bf.outerNb >= 0 && bf.outerOp >= 0 {
				tets[bf.outerNb].nb[bf.outerOp] = ntIdx
			}
			tets = append(tets, nt)
		}
		ensureCap(len(tets))

		// Stitch the 3 internal faces (opp v[0], v[1], v[2]) of each newly created tetrahedron.
		for bi := range faces {
			ntIdx := baseIdx + int32(bi)
			nt := &tets[ntIdx]
			for f := range 3 {
				fv := tetFaceVerts[f]
				key := makeFaceKey(nt.v[fv[0]], nt.v[fv[1]], nt.v[fv[2]])
				if prev, ok := faceMap[key]; ok {
					tets[ntIdx].nb[f] = prev.tet
					tets[prev.tet].nb[prev.opp] = ntIdx
					delete(faceMap, key)
				} else {
					faceMap[key] = struct {
						tet int32
						opp int8
					}{tet: ntIdx, opp: int8(f)}
				}
			}
		}
		lastTet = baseIdx
	}

	// Compact all live real-vertex tetrahedra (every live real tet is positively oriented by construction;
	// never drop an interior real tet so no interior -1 holes can appear in the mesh).
	remap := make([]int32, len(tets))
	for i := range remap {
		remap[i] = -1
	}
	realN := int32(n)
	liveCount := int32(0)
	for i := range tets {
		if !tets[i].alive {
			continue
		}
		t := &tets[i]
		if t.v[0] >= realN || t.v[1] >= realN || t.v[2] >= realN || t.v[3] >= realN {
			continue
		}
		remap[i] = liveCount
		liveCount++
	}

	if liveCount == 0 {
		v.Tetrahedra = nil
		return nil
	}

	finalTets := make([]Tetrahedron, 0, liveCount)
	for i := range tets {
		if remap[i] < 0 {
			continue
		}
		t := &tets[i]
		var nb [4]int32
		for f := range 4 {
			if t.nb[f] >= 0 && remap[t.nb[f]] >= 0 {
				nb[f] = remap[t.nb[f]]
			} else {
				nb[f] = -1
			}
		}
		finalTets = append(finalTets, Tetrahedron{
			Vertices:  t.v,
			Neighbors: nb,
		})
	}
	v.Tetrahedra = finalTets
	return nil
}

func mortonKey3D(p tetraVec3d) uint64 {
	quant := func(c float64) uint64 {
		u := (c + 0.5) * 1023.0
		if u < 0 {
			u = 0
		} else if u > 1023 {
			u = 1023
		}
		return uint64(u)
	}
	split := func(x uint64) uint64 {
		x &= 0x3ff
		x = (x | (x << 16)) & 0x30000ff
		x = (x | (x << 8)) & 0x300f00f
		x = (x | (x << 4)) & 0x30c30c3
		x = (x | (x << 2)) & 0x9249249
		return x
	}
	return split(quant(p.x)) | (split(quant(p.y)) << 1) | (split(quant(p.z)) << 2)
}

func buildDegenerateTris(probes []TetraProbe) [][3]int32 {
	n := len(probes)
	if n < 3 {
		return nil
	}
	p0 := tetraVec3From32(probes[0].Position)
	i1 := -1
	bestD2 := 0.0
	for i := 1; i < n; i++ {
		d2 := tetraVec3From32(probes[i].Position).sub(p0).lenSq()
		if d2 > bestD2 {
			bestD2 = d2
			i1 = i
		}
	}
	if i1 < 0 || bestD2 < 1e-12 {
		return nil
	}
	axisU := tetraVec3From32(probes[i1].Position).sub(p0)
	uLen := math.Sqrt(axisU.lenSq())
	axisU = tetraVec3d{axisU.x / uLen, axisU.y / uLen, axisU.z / uLen}

	var planeN tetraVec3d
	bestArea2 := 0.0
	for i := range n {
		if i == 0 || i == i1 {
			continue
		}
		cr := axisU.cross(tetraVec3From32(probes[i].Position).sub(p0))
		a2 := cr.lenSq()
		if a2 > bestArea2 {
			bestArea2 = a2
			planeN = cr
		}
	}
	if bestArea2 < 1e-12 {
		return nil // collinear
	}
	nLen := math.Sqrt(bestArea2)
	planeN = tetraVec3d{planeN.x / nLen, planeN.y / nLen, planeN.z / nLen}
	axisV := planeN.cross(axisU)

	type pt2 struct{ x, y float64 }
	pts2 := make([]pt2, n+3)
	minX, minY := math.MaxFloat64, math.MaxFloat64
	maxX, maxY := -math.MaxFloat64, -math.MaxFloat64
	for i := range n {
		d := tetraVec3From32(probes[i].Position).sub(p0)
		px, py := d.dot(axisU), d.dot(axisV)
		pts2[i] = pt2{px, py}
		minX = math.Min(minX, px)
		minY = math.Min(minY, py)
		maxX = math.Max(maxX, px)
		maxY = math.Max(maxY, py)
	}
	span := math.Max(maxX-minX, maxY-minY)
	if span < 1e-9 {
		return nil
	}
	cx, cy := 0.5*(minX+maxX), 0.5*(minY+maxY)
	r := span * 100.0
	pts2[n+0] = pt2{cx - r, cy - r}
	pts2[n+1] = pt2{cx + 3*r, cy - r}
	pts2[n+2] = pt2{cx - r, cy + 3*r}

	type tri2 struct {
		v     [3]int32
		alive bool
	}
	tris := []tri2{{v: [3]int32{int32(n), int32(n + 1), int32(n + 2)}, alive: true}}

	orient2d := func(a, b, c pt2) float64 {
		return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
	}
	inCircle := func(a, b, c, p pt2) bool {
		ax, ay := a.x-p.x, a.y-p.y
		bx, by := b.x-p.x, b.y-p.y
		cx, cy := c.x-p.x, c.y-p.y
		det := (ax*ax+ay*ay)*(bx*cy-by*cx) -
			(bx*bx+by*by)*(ax*cy-ay*cx) +
			(cx*cx+cy*cy)*(ax*by-ay*bx)
		return det > 1e-12*span*span*span*span
	}
	type edge2 struct{ a, b int32 }

	for pi := range n {
		p := pts2[pi]
		var bad []int
		for ti := range tris {
			if !tris[ti].alive {
				continue
			}
			t := tris[ti].v
			if inCircle(pts2[t[0]], pts2[t[1]], pts2[t[2]], p) {
				bad = append(bad, ti)
			}
		}
		if len(bad) == 0 {
			continue
		}
		edgeCount := make(map[edge2]int, len(bad)*3)
		for _, ti := range bad {
			t := tris[ti].v
			tris[ti].alive = false
			for k := range 3 {
				a, b := t[k], t[(k+1)%3]
				rev := edge2{b, a}
				if edgeCount[rev] > 0 {
					edgeCount[rev]--
					if edgeCount[rev] == 0 {
						delete(edgeCount, rev)
					}
				} else {
					edgeCount[edge2{a, b}]++
				}
			}
		}
		edges := make([]edge2, 0, len(edgeCount))
		for e, cnt := range edgeCount {
			if cnt > 0 {
				edges = append(edges, e)
			}
		}
		sort.Slice(edges, func(i, j int) bool {
			if edges[i].a != edges[j].a {
				return edges[i].a < edges[j].a
			}
			return edges[i].b < edges[j].b
		})
		for _, e := range edges {
			if orient2d(pts2[e.a], pts2[e.b], p) > 1e-12*span*span {
				tris = append(tris, tri2{v: [3]int32{e.a, e.b, int32(pi)}, alive: true})
			}
		}
	}

	realN := int32(n)
	var out [][3]int32
	for _, t := range tris {
		if !t.alive || t.v[0] >= realN || t.v[1] >= realN || t.v[2] >= realN {
			continue
		}
		out = append(out, t.v)
	}
	return out
}

// --- Spatial Seed Grid & Convex-Hull Boundary Extraction ---

func (v *TetrahedralProbeVolume) buildAccel() *tetraAccel {
	a := &tetraAccel{}
	if len(v.Tetrahedra) == 0 {
		a.degenerate = true
		if len(v.Probes) >= 3 {
			a.degenTris = buildDegenerateTris(v.Probes)
		}
		return a
	}

	// 1. Extract convex-hull boundary faces (where Neighbors[f] == -1).
	for ti := range v.Tetrahedra {
		t := &v.Tetrahedra[ti]
		for f := range 4 {
			if t.Neighbors[f] >= 0 {
				continue
			}
			fv := tetFaceVerts[f]
			va, vb, vc := t.Vertices[fv[0]], t.Vertices[fv[1]], t.Vertices[fv[2]]
			pa, pb, pc := v.Probes[va].Position, v.Probes[vb].Position, v.Probes[vc].Position
			n := pb.Sub(pa).Cross(pc.Sub(pa))
			if l := n.Len(); l > 1e-12 {
				n = n.Scale(1 / l)
			}
			box := math3d.AABBEmpty().ExpandPoint(pa).ExpandPoint(pb).ExpandPoint(pc)
			a.hullFaces = append(a.hullFaces, tetraHullFace{
				tet:      int32(ti),
				localOpp: int8(f),
				verts:    [3]int32{va, vb, vc},
				normal:   n,
				bounds:   box,
			})
		}
	}

	// 2. Build a compact 3D seed grid mapping spatial cells to a starting tetrahedron for O(1) walk seeding.
	sz := v.Bounds.Size()
	maxExt := max(sz.X, max(sz.Y, sz.Z))
	if !(maxExt > 1e-8) {
		a.gridCounts = [3]int{1, 1, 1}
		a.gridMin = v.Bounds.Min
		a.gridInvSz = math3d.Vec3Zero()
		a.cellSeeds = []int32{0}
		return a
	}
	targetCells := math.Cbrt(float64(len(v.Tetrahedra)))
	axisCount := func(extent float32) int {
		if extent <= 1e-6 {
			return 1
		}
		c := int(math.Round(targetCells * float64(extent/maxExt)))
		return clampInt(c, 1, tetraMaxGridDim)
	}
	nx, ny, nz := axisCount(sz.X), axisCount(sz.Y), axisCount(sz.Z)
	a.gridCounts = [3]int{nx, ny, nz}
	a.gridMin = v.Bounds.Min
	invAxis := func(extent float32, cnt int) float32 {
		if extent <= 1e-6 || cnt <= 1 {
			return 0
		}
		return float32(cnt) / extent
	}
	a.gridInvSz = math3d.Vec3{
		X: invAxis(sz.X, nx),
		Y: invAxis(sz.Y, ny),
		Z: invAxis(sz.Z, nz),
	}
	total := nx * ny * nz
	seeds := make([]int32, total)
	for i := range seeds {
		seeds[i] = -1
	}
	cellIdx := func(ix, iy, iz int) int {
		return (iz*ny+iy)*nx + ix
	}
	coordIdx := func(p, gMin, gInv float32, cnt int) int {
		if cnt <= 1 || gInv == 0 {
			return 0
		}
		u := math.Floor((float64(p) - float64(gMin)) * float64(gInv))
		if math.IsNaN(u) || u <= 0 {
			return 0
		}
		if u >= float64(cnt-1) {
			return cnt - 1
		}
		return int(u)
	}

	for ti := range v.Tetrahedra {
		t := &v.Tetrahedra[ti]
		p0 := v.Probes[t.Vertices[0]].Position
		p1 := v.Probes[t.Vertices[1]].Position
		p2 := v.Probes[t.Vertices[2]].Position
		p3 := v.Probes[t.Vertices[3]].Position
		tb := math3d.AABBEmpty().ExpandPoint(p0).ExpandPoint(p1).ExpandPoint(p2).ExpandPoint(p3)
		x0, x1 := coordIdx(tb.Min.X, a.gridMin.X, a.gridInvSz.X, nx), coordIdx(tb.Max.X, a.gridMin.X, a.gridInvSz.X, nx)
		y0, y1 := coordIdx(tb.Min.Y, a.gridMin.Y, a.gridInvSz.Y, ny), coordIdx(tb.Max.Y, a.gridMin.Y, a.gridInvSz.Y, ny)
		z0, z1 := coordIdx(tb.Min.Z, a.gridMin.Z, a.gridInvSz.Z, nz), coordIdx(tb.Max.Z, a.gridMin.Z, a.gridInvSz.Z, nz)
		for iz := z0; iz <= z1; iz++ {
			for iy := y0; iy <= y1; iy++ {
				for ix := x0; ix <= x1; ix++ {
					ci := cellIdx(ix, iy, iz)
					if seeds[ci] < 0 {
						seeds[ci] = int32(ti)
					}
				}
			}
		}
		cent := p0.Add(p1).Add(p2).Add(p3).Scale(0.25)
		cx := coordIdx(cent.X, a.gridMin.X, a.gridInvSz.X, nx)
		cy := coordIdx(cent.Y, a.gridMin.Y, a.gridInvSz.Y, ny)
		cz := coordIdx(cent.Z, a.gridMin.Z, a.gridInvSz.Z, nz)
		seeds[cellIdx(cx, cy, cz)] = int32(ti)
	}

	// Propagate nearest valid seed to any empty cells via 6-neighbor BFS so every cell has a valid seed.
	bfs := make([]int, 0, total)
	for i, s := range seeds {
		if s >= 0 {
			bfs = append(bfs, i)
		}
	}
	if len(bfs) == 0 {
		for i := range seeds {
			seeds[i] = 0
		}
	} else {
		dirs := [6][3]int{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1}}
		for head := 0; head < len(bfs); head++ {
			ci := bfs[head]
			iz := ci / (nx * ny)
			rem := ci % (nx * ny)
			iy := rem / nx
			ix := rem % nx
			s := seeds[ci]
			for _, d := range dirs {
				jx, jy, jz := ix+d[0], iy+d[1], iz+d[2]
				if jx < 0 || jx >= nx || jy < 0 || jy >= ny || jz < 0 || jz >= nz {
					continue
				}
				ni := cellIdx(jx, jy, jz)
				if seeds[ni] < 0 {
					seeds[ni] = s
					bfs = append(bfs, ni)
				}
			}
		}
	}
	a.cellSeeds = seeds
	return a
}

func (v *TetrahedralProbeVolume) rebuildAccelerators() {
	v.accel.Store(v.buildAccel())
}

func (v *TetrahedralProbeVolume) ensureAccel() *tetraAccel {
	if a := v.accel.Load(); a != nil {
		return a
	}
	a := v.buildAccel()
	if v.accel.CompareAndSwap(nil, a) {
		return a
	}
	return v.accel.Load()
}

func (a *tetraAccel) seedTetFor(pos math3d.Vec3, nTets int) int32 {
	if len(a.cellSeeds) == 0 {
		return 0
	}
	nx, ny, nz := a.gridCounts[0], a.gridCounts[1], a.gridCounts[2]
	axisCell := func(p, gMin, gInv float32, cnt int) int {
		if cnt <= 1 || gInv == 0 {
			return 0
		}
		u := math.Floor((float64(p) - float64(gMin)) * float64(gInv))
		if math.IsNaN(u) || u <= 0 {
			return 0
		}
		if u >= float64(cnt-1) {
			return cnt - 1
		}
		return int(u)
	}
	ix := axisCell(pos.X, a.gridMin.X, a.gridInvSz.X, nx)
	iy := axisCell(pos.Y, a.gridMin.Y, a.gridInvSz.Y, ny)
	iz := axisCell(pos.Z, a.gridMin.Z, a.gridInvSz.Z, nz)
	s := a.cellSeeds[(iz*ny+iy)*nx+ix]
	if s < 0 || int(s) >= nTets {
		return 0
	}
	return s
}

func (v *TetrahedralProbeVolume) tetBarycentrics(ti int32, p tetraVec3d) ([4]float64, bool) {
	t := &v.Tetrahedra[ti]
	p0 := tetraVec3From32(v.Probes[t.Vertices[0]].Position)
	p1 := tetraVec3From32(v.Probes[t.Vertices[1]].Position)
	p2 := tetraVec3From32(v.Probes[t.Vertices[2]].Position)
	p3 := tetraVec3From32(v.Probes[t.Vertices[3]].Position)
	vol := orient3d64(p0, p1, p2, p3)
	if !(vol > 0) {
		return [4]float64{}, false
	}
	invVol := 1.0 / vol
	w0 := orient3d64(p, p1, p2, p3) * invVol
	w1 := orient3d64(p0, p, p2, p3) * invVol
	w2 := orient3d64(p0, p1, p, p3) * invVol
	w3 := orient3d64(p0, p1, p2, p) * invVol
	return [4]float64{w0, w1, w2, w3}, true
}

// Query locates pos in v using a spatial-grid-seeded tetrahedral walk and returns exact barycentric
// weights inside the convex hull or C0-continuous closest-point convex-hull projection weights outside.
func (v *TetrahedralProbeVolume) Query(pos math3d.Vec3) TetraQueryResult {
	empty := TetraQueryResult{
		Tetrahedron: -1,
		Indices:     [4]int32{-1, -1, -1, -1},
		Exterior:    true,
	}
	if v == nil || len(v.Probes) == 0 || !finite3(pos) {
		return empty
	}
	acc := v.ensureAccel()
	if acc.degenerate || len(v.Tetrahedra) == 0 {
		return v.queryDegenerate(acc, pos)
	}

	p := tetraVec3From32(pos)
	cur := acc.seedTetFor(pos, len(v.Tetrahedra))
	var recent [8]int32
	for i := range recent {
		recent[i] = -1
	}
	recentPos := 0
	maxSteps := min(len(v.Tetrahedra)+16, 2048)
	exitedHull := false

	for range maxSteps {
		w, ok := v.tetBarycentrics(cur, p)
		if !ok {
			break
		}
		if w[0] >= -tetraBaryEps && w[1] >= -tetraBaryEps && w[2] >= -tetraBaryEps && w[3] >= -tetraBaryEps {
			return makeInsideResult(cur, v.Tetrahedra[cur].Vertices, w)
		}
		recent[recentPos] = cur
		recentPos = (recentPos + 1) & 7

		t := &v.Tetrahedra[cur]
		bestInterior := -1
		bestInteriorW := -tetraBaryEps
		hitHull := false

		for f := range 4 {
			if w[f] >= -tetraBaryEps {
				continue
			}
			nb := t.Neighbors[f]
			if nb < 0 {
				hitHull = true
				continue
			}
			cycled := false
			for _, r := range recent {
				if r == nb {
					cycled = true
					break
				}
			}
			if cycled {
				continue
			}
			if w[f] < bestInteriorW {
				bestInteriorW = w[f]
				bestInterior = f
			}
		}
		if bestInterior >= 0 {
			cur = t.Neighbors[bestInterior]
			continue
		}
		if hitHull {
			// Every non-cycling negative face is a hull face: pos is strictly outside a supporting plane of the convex hull.
			exitedHull = true
		}
		break
	}

	if !exitedHull {
		// Exact linear scan fallback handles cycles on sliver tetrahedra or walks exceeding maxSteps.
		for ti := range v.Tetrahedra {
			w, ok := v.tetBarycentrics(int32(ti), p)
			if ok && w[0] >= -tetraBaryEps && w[1] >= -tetraBaryEps && w[2] >= -tetraBaryEps && w[3] >= -tetraBaryEps {
				return makeInsideResult(int32(ti), v.Tetrahedra[ti].Vertices, w)
			}
		}
	}
	return v.projectOntoHull(acc, pos)
}

func makeInsideResult(tet int32, verts [4]int32, w [4]float64) TetraQueryResult {
	var wf [4]float64
	sum := 0.0
	for k := range 4 {
		if w[k] > 0 {
			wf[k] = w[k]
			sum += w[k]
		}
	}
	if sum <= 0 {
		wf = [4]float64{0.25, 0.25, 0.25, 0.25}
		sum = 1
	}
	inv := 1.0 / sum
	return TetraQueryResult{
		Tetrahedron: tet,
		Indices:     verts,
		Weights: [4]float32{
			float32(wf[0] * inv),
			float32(wf[1] * inv),
			float32(wf[2] * inv),
			float32(wf[3] * inv),
		},
		Exterior: false,
	}
}

// projectOntoHull projects pos onto the exact closest point on the closed convex hull surface,
// yielding a unique 1-Lipschitz C0-continuous mapping across every hull face, edge, and vertex.
func (v *TetrahedralProbeVolume) projectOntoHull(acc *tetraAccel, pos math3d.Vec3) TetraQueryResult {
	p := tetraVec3From32(pos)
	bestDistSq := math.MaxFloat64
	bestTet := int32(-1)
	bestVerts := [3]int32{-1, -1, -1}
	bestBary := [3]float64{1, 0, 0}

	for i := range acc.hullFaces {
		hf := &acc.hullFaces[i]
		if aabbPointDistSq64(hf.bounds, p) > bestDistSq {
			continue
		}
		a := tetraVec3From32(v.Probes[hf.verts[0]].Position)
		b := tetraVec3From32(v.Probes[hf.verts[1]].Position)
		c := tetraVec3From32(v.Probes[hf.verts[2]].Position)
		u, vv, w, d2 := closestPointOnTriangle3D64(p, a, b, c)
		if d2 < bestDistSq {
			bestDistSq = d2
			bestTet = hf.tet
			bestVerts = hf.verts
			bestBary = [3]float64{u, vv, w}
		}
	}

	if bestTet < 0 {
		return v.queryDegenerate(acc, pos)
	}
	return TetraQueryResult{
		Tetrahedron: bestTet,
		Indices:     [4]int32{bestVerts[0], bestVerts[1], bestVerts[2], -1},
		Weights:     [4]float32{float32(bestBary[0]), float32(bestBary[1]), float32(bestBary[2]), 0},
		Exterior:    true,
	}
}

func aabbPointDistSq64(box math3d.AABB, p tetraVec3d) float64 {
	var d2 float64
	if p.x < float64(box.Min.X) {
		dx := float64(box.Min.X) - p.x
		d2 += dx * dx
	} else if p.x > float64(box.Max.X) {
		dx := p.x - float64(box.Max.X)
		d2 += dx * dx
	}
	if p.y < float64(box.Min.Y) {
		dy := float64(box.Min.Y) - p.y
		d2 += dy * dy
	} else if p.y > float64(box.Max.Y) {
		dy := p.y - float64(box.Max.Y)
		d2 += dy * dy
	}
	if p.z < float64(box.Min.Z) {
		dz := float64(box.Min.Z) - p.z
		d2 += dz * dz
	} else if p.z > float64(box.Max.Z) {
		dz := p.z - float64(box.Max.Z)
		d2 += dz * dz
	}
	return d2
}

// closestPointOnTriangle3D64 computes the exact closest point on triangle (a, b, c) to p (Ericson, Real-Time Collision Detection)
// and returns its normalized barycentric weights (u, v, w) >= 0 (u+v+w = 1) and squared distance.
func closestPointOnTriangle3D64(p, a, b, c tetraVec3d) (u, v, w, distSq float64) {
	ab := b.sub(a)
	ac := c.sub(a)
	ap := p.sub(a)
	d1 := ab.dot(ap)
	d2 := ac.dot(ap)
	if d1 <= 0 && d2 <= 0 {
		return 1, 0, 0, ap.lenSq()
	}

	bp := p.sub(b)
	d3 := ab.dot(bp)
	d4 := ac.dot(bp)
	if d3 >= 0 && d4 <= d3 {
		return 0, 1, 0, bp.lenSq()
	}

	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		denom := d1 - d3
		t := 0.0
		if denom > 0 {
			t = clamp64(d1/denom, 0, 1)
		}
		q := tetraVec3d{a.x + ab.x*t, a.y + ab.y*t, a.z + ab.z*t}
		return 1 - t, t, 0, p.sub(q).lenSq()
	}

	cp := p.sub(c)
	d5 := ab.dot(cp)
	d6 := ac.dot(cp)
	if d6 >= 0 && d5 <= d6 {
		return 0, 0, 1, cp.lenSq()
	}

	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		denom := d2 - d6
		t := 0.0
		if denom > 0 {
			t = clamp64(d2/denom, 0, 1)
		}
		q := tetraVec3d{a.x + ac.x*t, a.y + ac.y*t, a.z + ac.z*t}
		return 1 - t, 0, t, p.sub(q).lenSq()
	}

	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		denom := (d4 - d3) + (d5 - d6)
		t := 0.0
		if denom > 0 {
			t = clamp64((d4-d3)/denom, 0, 1)
		}
		bc := c.sub(b)
		q := tetraVec3d{b.x + bc.x*t, b.y + bc.y*t, b.z + bc.z*t}
		return 0, 1 - t, t, p.sub(q).lenSq()
	}

	sum := va + vb + vc
	if !(sum > 0) {
		da, db, dc := ap.lenSq(), bp.lenSq(), cp.lenSq()
		if da <= db && da <= dc {
			return 1, 0, 0, da
		}
		if db <= dc {
			return 0, 1, 0, db
		}
		return 0, 0, 1, dc
	}
	inv := 1.0 / sum
	v = vb * inv
	w = vc * inv
	u = 1.0 - v - w
	q := tetraVec3d{
		a.x*u + b.x*v + c.x*w,
		a.y*u + b.y*v + c.y*w,
		a.z*u + b.z*v + c.z*w,
	}
	return u, v, w, p.sub(q).lenSq()
}

// queryDegenerate handles < 4 probes, collinear probes, and coplanar probe sheets smoothly without zero-volume tetrahedra.
func (v *TetrahedralProbeVolume) queryDegenerate(acc *tetraAccel, pos math3d.Vec3) TetraQueryResult {
	p := tetraVec3From32(pos)
	n := len(v.Probes)
	if n == 1 {
		return TetraQueryResult{
			Tetrahedron: -1,
			Indices:     [4]int32{0, -1, -1, -1},
			Weights:     [4]float32{1, 0, 0, 0},
			Exterior:    true,
		}
	}
	if len(acc.degenTris) > 0 {
		bestD2 := math.MaxFloat64
		bestTri := [3]int32{-1, -1, -1}
		bestBary := [3]float64{1, 0, 0}
		for _, tri := range acc.degenTris {
			a := tetraVec3From32(v.Probes[tri[0]].Position)
			b := tetraVec3From32(v.Probes[tri[1]].Position)
			c := tetraVec3From32(v.Probes[tri[2]].Position)
			u, vv, w, d2 := closestPointOnTriangle3D64(p, a, b, c)
			if d2 < bestD2 {
				bestD2 = d2
				bestTri = tri
				bestBary = [3]float64{u, vv, w}
			}
		}
		return TetraQueryResult{
			Tetrahedron: -1,
			Indices:     [4]int32{bestTri[0], bestTri[1], bestTri[2], -1},
			Weights:     [4]float32{float32(bestBary[0]), float32(bestBary[1]), float32(bestBary[2]), 0},
			Exterior:    bestD2 > 1e-8,
		}
	}
	if n == 2 {
		a := tetraVec3From32(v.Probes[0].Position)
		b := tetraVec3From32(v.Probes[1].Position)
		ab := b.sub(a)
		lenSq := ab.lenSq()
		t := 0.0
		if lenSq > 1e-12 {
			t = clamp64(p.sub(a).dot(ab)/lenSq, 0, 1)
		}
		return TetraQueryResult{
			Tetrahedron: -1,
			Indices:     [4]int32{0, 1, -1, -1},
			Weights:     [4]float32{float32(1 - t), float32(t), 0, 0},
			Exterior:    true,
		}
	}
	p0 := tetraVec3From32(v.Probes[0].Position)
	dir := tetraVec3From32(v.Probes[1].Position).sub(p0)
	for i := 2; i < n && dir.lenSq() < 1e-12; i++ {
		dir = tetraVec3From32(v.Probes[i].Position).sub(p0)
	}
	if dir.lenSq() < 1e-12 {
		return TetraQueryResult{
			Tetrahedron: -1,
			Indices:     [4]int32{0, -1, -1, -1},
			Weights:     [4]float32{1, 0, 0, 0},
			Exterior:    true,
		}
	}
	type projPt struct {
		idx int32
		s   float64
	}
	order := make([]projPt, n)
	for i := range n {
		order[i] = projPt{idx: int32(i), s: tetraVec3From32(v.Probes[i].Position).sub(p0).dot(dir)}
	}
	sort.Slice(order, func(i, j int) bool { return order[i].s < order[j].s })
	sp := p.sub(p0).dot(dir)
	if sp <= order[0].s {
		return TetraQueryResult{
			Tetrahedron: -1,
			Indices:     [4]int32{order[0].idx, -1, -1, -1},
			Weights:     [4]float32{1, 0, 0, 0},
			Exterior:    true,
		}
	}
	last := order[n-1]
	if sp >= last.s {
		return TetraQueryResult{
			Tetrahedron: -1,
			Indices:     [4]int32{last.idx, -1, -1, -1},
			Weights:     [4]float32{1, 0, 0, 0},
			Exterior:    true,
		}
	}
	for i := 0; i < n-1; i++ {
		if sp <= order[i+1].s {
			span := order[i+1].s - order[i].s
			t := 0.0
			if span > 1e-12 {
				t = clamp64((sp-order[i].s)/span, 0, 1)
			}
			return TetraQueryResult{
				Tetrahedron: -1,
				Indices:     [4]int32{order[i].idx, order[i+1].idx, -1, -1},
				Weights:     [4]float32{float32(1 - t), float32(t), 0, 0},
				Exterior:    true,
			}
		}
	}
	return TetraQueryResult{
		Tetrahedron: -1,
		Indices:     [4]int32{last.idx, -1, -1, -1},
		Weights:     [4]float32{1, 0, 0, 0},
		Exterior:    true,
	}
}

// --- L2 SH Sampling & Thin-Wall Anti-Leak ---

// SampleSH returns the C0-continuous barycentrically interpolated L2 [IrradianceSH] at pos,
// weighting each contributing tetrahedron corner by its [TetraProbe.EffectiveValidity].
// Non-finite positions or volumes with no valid probes safely return FallbackSH.
func (v *TetrahedralProbeVolume) SampleSH(pos math3d.Vec3) IrradianceSH {
	return v.SampleSHWithNormal(pos, math3d.Vec3Zero())
}

// SampleSHWithNormal interpolates L2 [IrradianceSH] at pos with wall-plane consistency and optional
// receiver surface normal bias to eliminate light leaks across thin separating walls (even for
// dynamic-object surfaces whose normal faces directly toward the separating wall).
func (v *TetrahedralProbeVolume) SampleSHWithNormal(pos, normal math3d.Vec3) IrradianceSH {
	if v == nil {
		return IrradianceSH{}
	}
	if len(v.Probes) == 0 || !finite3(pos) {
		return v.FallbackSH
	}
	return v.SampleSHFromQuery(v.Query(pos), pos, normal)
}

// SampleSHFromQuery evaluates L2 [IrradianceSH] using a precomputed [TetraQueryResult] from [Query],
// avoiding duplicate tetrahedral walks when callers inspect query metadata before sampling.
func (v *TetrahedralProbeVolume) SampleSHFromQuery(q TetraQueryResult, pos, normal math3d.Vec3) IrradianceSH {
	if v == nil || len(v.Probes) == 0 || !finite3(pos) {
		if v == nil {
			return IrradianceSH{}
		}
		return v.FallbackSH
	}
	hasNormal := finite3(normal) && normal.LenSq() > 1e-12
	var unitN math3d.Vec3
	if hasNormal {
		unitN = normal.Norm()
	}

	// Detect whether any corner of this cell carries wall-plane or opposing-wall separation info.
	wallGated := false
	var wallWeight [4]float32
	for k := range 4 {
		wallWeight[k] = 1
		idx := q.Indices[k]
		if idx < 0 || int(idx) >= len(v.Probes) || q.Weights[k] <= 0 {
			continue
		}
		pr := &v.Probes[idx]
		if pr.EffectiveValidity() <= 0 || pr.Normal.LenSq() <= 1e-12 {
			continue
		}
		if pr.WallDistance > 0 {
			// Exact half-space test against the wall plane behind -pr.Normal at distance pr.WallDistance:
			// signedDist > 0 means pos is on the probe's open side of the wall; < 0 means pos is across the wall.
			signedDist := pos.Sub(pr.Position).Dot(pr.Normal) + pr.WallDistance
			if signedDist <= -0.02 {
				wallWeight[k] = 0
				wallGated = true
			} else if signedDist < 0.02 {
				s := (signedDist + 0.02) / 0.04
				wallWeight[k] = s * s
				wallGated = true
			}
			continue
		}
		// Without an explicit WallDistance, detect tetrahedra straddling a thin wall via opposing corner normals.
		for j := range 4 {
			if j == k {
				continue
			}
			oIdx := q.Indices[j]
			if oIdx < 0 || int(oIdx) >= len(v.Probes) {
				continue
			}
			other := &v.Probes[oIdx]
			if other.EffectiveValidity() <= 0 || other.Normal.LenSq() <= 1e-12 {
				continue
			}
			if pr.Normal.Dot(other.Normal) < -0.25 && pr.Position.Sub(other.Position).Dot(pr.Normal) > 0 {
				mid := pr.Position.Add(other.Position).Scale(0.5)
				side := pos.Sub(mid).Dot(pr.Normal)
				if side <= 0 {
					wallWeight[k] = 0
					wallGated = true
					break
				}
			}
		}
	}

	var accum IrradianceSH
	var wSum float32

	// Pass 1: barycentric weights modulated by probe validity, wall-side consistency (primary),
	// and receiver surface normal weighting (secondary).
	for k := range 4 {
		idx := q.Indices[k]
		if idx < 0 || int(idx) >= len(v.Probes) {
			continue
		}
		bw := q.Weights[k]
		if bw <= 0 {
			continue
		}
		pr := &v.Probes[idx]
		val := pr.EffectiveValidity()
		if val <= 0 {
			continue
		}
		w := bw * val
		if hasNormal {
			w *= wallWeight[k]
			if w <= 0 {
				continue
			}
			delta := pr.Position.Sub(pos)
			distSq := delta.LenSq()
			if distSq > 1e-8 {
				invDist := float32(1.0 / math.Sqrt(float64(distSq)))
				nd := delta.Scale(invDist).Dot(unitN)
				if wallGated {
					// Wall-side gating already eliminated cross-wall probes; keep a positive floor so
					// a surface facing toward the separating wall still samples its own room's probes.
					s := math3d.Clamp((nd+1)*0.5, 0, 1)
					w *= 0.1 + 0.9*s*s
				} else {
					if nd <= -0.05 {
						w = 0
					} else {
						s := math3d.Clamp((nd+0.05)/1.05, 0, 1)
						w *= s * s
					}
				}
			}
		}
		if w > 0 {
			accum = accum.Add(pr.SH.Scale(w))
			wSum += w
		}
	}
	if wSum > 1e-8 {
		return accum.Scale(1.0 / wSum)
	}

	// Pass 2: if receiver normal gating rejected every valid corner, fall back to wall-consistent
	// (then pure validity-weighted) barycentric weights inside the cell.
	for _, useWall := range [...]bool{true, false} {
		accum = IrradianceSH{}
		wSum = 0
		for k := range 4 {
			idx := q.Indices[k]
			if idx < 0 || int(idx) >= len(v.Probes) {
				continue
			}
			bw := q.Weights[k]
			if bw <= 0 {
				continue
			}
			val := v.Probes[idx].EffectiveValidity()
			if val <= 0 {
				continue
			}
			w := bw * val
			if useWall && hasNormal {
				w *= wallWeight[k]
			}
			if w > 0 {
				accum = accum.Add(v.Probes[idx].SH.Scale(w))
				wSum += w
			}
		}
		if wSum > 1e-8 {
			return accum.Scale(1.0 / wSum)
		}
	}

	// Pass 3: nearest valid probe in float64 distance (avoiding float32 overflow on large coordinates).
	p64 := tetraVec3From32(pos)
	bestIdx := -1
	bestScore := math.MaxFloat64
	for i := range v.Probes {
		val := v.Probes[i].EffectiveValidity()
		if val <= 0 {
			continue
		}
		d64 := tetraVec3From32(v.Probes[i].Position).sub(p64)
		d2 := d64.lenSq()
		if hasNormal && d2 > 1e-8 {
			invD := 1.0 / math.Sqrt(d2)
			nd := d64.x*invD*float64(unitN.X) + d64.y*invD*float64(unitN.Y) + d64.z*invD*float64(unitN.Z)
			if nd < -0.1 {
				d2 *= 16
			}
		}
		if d2 < bestScore {
			bestScore = d2
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return v.Probes[bestIdx].SH
	}
	return v.FallbackSH
}

// SampleIrradiance evaluates the diffuse linear RGB irradiance at pos for surface normal normal.
func (v *TetrahedralProbeVolume) SampleIrradiance(pos, normal math3d.Vec3) [3]float32 {
	if v == nil || !finite3(normal) || normal.LenSq() < 1e-12 {
		return [3]float32{}
	}
	return v.SampleSHWithNormal(pos, normal).Evaluate(normal)
}

// --- Deterministic Versioned YAML Persistence ---

// TetraIndices4 is a 4-element int32 tuple serialized in compact flow style [a, b, c, d].
type TetraIndices4 [4]int32

// MarshalYAML encodes v in compact single-line flow style [a, b, c, d].
func (v TetraIndices4) MarshalYAML() (any, error) {
	return probeFlowNode([]int32{v[0], v[1], v[2], v[3]})
}

// TetraProbeDoc is the versioned YAML representation of one [TetraProbe].
type TetraProbeDoc struct {
	Position         ProbeVec3    `yaml:"position"`
	SH               [9]ProbeVec3 `yaml:"sh"`
	Validity         float32      `yaml:"validity"`
	BackfaceFraction float32      `yaml:"backfaceFraction,omitempty"`
	VirtualOffset    *ProbeVec3   `yaml:"virtualOffset,omitempty"`
	Normal           *ProbeVec3   `yaml:"normal,omitempty"`
	WallDistance     float32      `yaml:"wallDistance,omitempty"`
	Invalid          bool         `yaml:"invalid,omitempty"`
}

// TetrahedronDoc is the versioned YAML representation of one [Tetrahedron].
type TetrahedronDoc struct {
	Vertices  TetraIndices4 `yaml:"vertices"`
	Neighbors TetraIndices4 `yaml:"neighbors"`
}

// TetrahedralProbeVolumeDoc is the versioned plain-text YAML document storing a [TetrahedralProbeVolume].
type TetrahedralProbeVolumeDoc struct {
	Version    int              `yaml:"version"`
	BoundsMin  ProbeVec3        `yaml:"boundsMin"`
	BoundsMax  ProbeVec3        `yaml:"boundsMax"`
	Probes     []TetraProbeDoc  `yaml:"probes"`
	Tetrahedra []TetrahedronDoc `yaml:"tetrahedra,omitempty"`
	FallbackSH *LightProbeSHDoc `yaml:"fallbackSH,omitempty"`
}

// TetrahedralProbeVolumeToDoc converts a validated [*TetrahedralProbeVolume] into a versioned
// [*TetrahedralProbeVolumeDoc] ready for deterministic YAML serialization.
func TetrahedralProbeVolumeToDoc(v *TetrahedralProbeVolume) (*TetrahedralProbeVolumeDoc, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	var bMin, bMax ProbeVec3
	if len(v.Probes) > 0 {
		bMin = ProbeVec3{cleanZero32(v.Bounds.Min.X), cleanZero32(v.Bounds.Min.Y), cleanZero32(v.Bounds.Min.Z)}
		bMax = ProbeVec3{cleanZero32(v.Bounds.Max.X), cleanZero32(v.Bounds.Max.Y), cleanZero32(v.Bounds.Max.Z)}
	}
	doc := &TetrahedralProbeVolumeDoc{
		Version:   tetraProbeFormatVersion,
		BoundsMin: bMin,
		BoundsMax: bMax,
		Probes:    make([]TetraProbeDoc, len(v.Probes)),
	}
	for i, p := range v.Probes {
		entry := TetraProbeDoc{
			Position:         ProbeVec3{cleanZero32(p.Position.X), cleanZero32(p.Position.Y), cleanZero32(p.Position.Z)},
			Validity:         cleanZero32(p.Validity),
			BackfaceFraction: cleanZero32(p.BackfaceFraction),
			WallDistance:     cleanZero32(p.WallDistance),
			Invalid:          p.Invalid,
		}
		for k := range 9 {
			entry.SH[k] = ProbeVec3{
				cleanZero32(p.SH.Coeff[k][0]),
				cleanZero32(p.SH.Coeff[k][1]),
				cleanZero32(p.SH.Coeff[k][2]),
			}
		}
		if p.VirtualOffset != (math3d.Vec3{}) {
			vo := ProbeVec3{cleanZero32(p.VirtualOffset.X), cleanZero32(p.VirtualOffset.Y), cleanZero32(p.VirtualOffset.Z)}
			entry.VirtualOffset = &vo
		}
		if p.Normal != (math3d.Vec3{}) {
			nm := ProbeVec3{cleanZero32(p.Normal.X), cleanZero32(p.Normal.Y), cleanZero32(p.Normal.Z)}
			entry.Normal = &nm
		}
		doc.Probes[i] = entry
	}
	if len(v.Tetrahedra) > 0 {
		doc.Tetrahedra = make([]TetrahedronDoc, len(v.Tetrahedra))
		for i, t := range v.Tetrahedra {
			doc.Tetrahedra[i] = TetrahedronDoc{
				Vertices:  TetraIndices4(t.Vertices),
				Neighbors: TetraIndices4(t.Neighbors),
			}
		}
	}
	if v.FallbackSH != (IrradianceSH{}) {
		fb := &LightProbeSHDoc{}
		for k := range 9 {
			fb.SH[k] = ProbeVec3{
				cleanZero32(v.FallbackSH.Coeff[k][0]),
				cleanZero32(v.FallbackSH.Coeff[k][1]),
				cleanZero32(v.FallbackSH.Coeff[k][2]),
			}
		}
		doc.FallbackSH = fb
	}
	if err := ValidateTetrahedralProbeVolumeDoc(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// ValidateTetrahedralProbeVolumeDoc validates d strictly against the versioned tetrahedral probe schema.
// Every error wraps [ErrInvalidProbe].
func ValidateTetrahedralProbeVolumeDoc(d *TetrahedralProbeVolumeDoc) error {
	if d == nil {
		return loaderr.Errorf("", "pass a non-nil *render3d.TetrahedralProbeVolumeDoc", "%w: nil tetrahedral probe volume document", ErrInvalidProbe)
	}
	if d.Version != tetraProbeFormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the tetrahedral probe volume file", tetraProbeFormatVersion), "%w: unsupported tetrahedral probe volume version %d (want %d)", ErrInvalidProbe, d.Version, tetraProbeFormatVersion)
	}
	if len(d.Probes) > MaxTetrahedralProbes {
		return loaderr.Errorf("probes", fmt.Sprintf("reduce probe count to at most %d", MaxTetrahedralProbes), "%w: tetrahedral probe count %d exceeds maximum %d", ErrInvalidProbe, len(d.Probes), MaxTetrahedralProbes)
	}
	if len(d.Tetrahedra) > MaxTetrahedralCells {
		return loaderr.Errorf("tetrahedra", fmt.Sprintf("reduce tetrahedron count to at most %d", MaxTetrahedralCells), "%w: tetrahedron count %d exceeds maximum %d", ErrInvalidProbe, len(d.Tetrahedra), MaxTetrahedralCells)
	}
	for axis := range 3 {
		if !finite(d.BoundsMin[axis]) {
			return loaderr.Errorf(fmt.Sprintf("boundsMin[%d]", axis), "set boundsMin coordinates to finite numbers", "%w: boundsMin must be finite", ErrInvalidProbe)
		}
		if !finite(d.BoundsMax[axis]) {
			return loaderr.Errorf(fmt.Sprintf("boundsMax[%d]", axis), "set boundsMax coordinates to finite numbers", "%w: boundsMax must be finite", ErrInvalidProbe)
		}
		if len(d.Probes) > 0 && d.BoundsMin[axis] > d.BoundsMax[axis] {
			return loaderr.Errorf(fmt.Sprintf("boundsMin[%d]", axis), "ensure boundsMin <= boundsMax on every axis", "%w: boundsMin[%d] (%v) exceeds boundsMax[%d] (%v)", ErrInvalidProbe, axis, d.BoundsMin[axis], axis, d.BoundsMax[axis])
		}
	}
	if d.FallbackSH != nil {
		for k := range 9 {
			for ch := range 3 {
				if !finite(d.FallbackSH.SH[k][ch]) {
					return loaderr.Errorf(fmt.Sprintf("fallbackSH.sh[%d][%d]", k, ch), "replace NaN or Inf SH coefficients with finite numbers", "%w: fallbackSH coefficient %d channel %d is not finite", ErrInvalidProbe, k, ch)
				}
			}
		}
	}
	for i := range d.Probes {
		p := &d.Probes[i]
		for axis := range 3 {
			if !finite(p.Position[axis]) {
				return loaderr.Errorf(fmt.Sprintf("probes[%d].position[%d]", i, axis), "set probe position to finite numbers", "%w: probe %d position is not finite", ErrInvalidProbe, i)
			}
		}
		if !finite(p.Validity) || p.Validity < 0 || p.Validity > 1 {
			return loaderr.Errorf(fmt.Sprintf("probes[%d].validity", i), "set validity to a finite number in [0, 1]", "%w: probe %d validity %v must be in [0, 1]", ErrInvalidProbe, i, p.Validity)
		}
		if !finite(p.BackfaceFraction) || p.BackfaceFraction < 0 || p.BackfaceFraction > 1 {
			return loaderr.Errorf(fmt.Sprintf("probes[%d].backfaceFraction", i), "set backfaceFraction to a finite number in [0, 1]", "%w: probe %d backfaceFraction %v must be in [0, 1]", ErrInvalidProbe, i, p.BackfaceFraction)
		}
		if !finite(p.WallDistance) || p.WallDistance < 0 {
			return loaderr.Errorf(fmt.Sprintf("probes[%d].wallDistance", i), "set wallDistance to a finite non-negative number", "%w: probe %d wallDistance %v must be finite and non-negative", ErrInvalidProbe, i, p.WallDistance)
		}
		if p.VirtualOffset != nil {
			for axis := range 3 {
				if !finite((*p.VirtualOffset)[axis]) {
					return loaderr.Errorf(fmt.Sprintf("probes[%d].virtualOffset[%d]", i, axis), "set virtualOffset to finite numbers", "%w: probe %d virtualOffset is not finite", ErrInvalidProbe, i)
				}
			}
		}
		if p.Normal != nil {
			for axis := range 3 {
				if !finite((*p.Normal)[axis]) {
					return loaderr.Errorf(fmt.Sprintf("probes[%d].normal[%d]", i, axis), "set normal to finite numbers", "%w: probe %d normal is not finite", ErrInvalidProbe, i)
				}
			}
		}
		for k := range 9 {
			for ch := range 3 {
				if !finite(p.SH[k][ch]) {
					return loaderr.Errorf(fmt.Sprintf("probes[%d].sh[%d][%d]", i, k, ch), "replace NaN or Inf SH coefficients with finite numbers", "%w: probe %d SH coefficient %d channel %d is not finite", ErrInvalidProbe, i, k, ch)
				}
			}
		}
	}
	nProbes := int32(len(d.Probes))
	nTets := int32(len(d.Tetrahedra))
	for ti, tet := range d.Tetrahedra {
		for k := range 4 {
			vi := tet.Vertices[k]
			if vi < 0 || vi >= nProbes {
				return loaderr.Errorf(fmt.Sprintf("tetrahedra[%d].vertices[%d]", ti, k), fmt.Sprintf("use a probe index in [0, %d)", nProbes), "%w: tetrahedron %d vertex %d index %d out of range [0, %d)", ErrInvalidProbe, ti, k, vi, nProbes)
			}
			for j := k + 1; j < 4; j++ {
				if vi == tet.Vertices[j] {
					return loaderr.Errorf(fmt.Sprintf("tetrahedra[%d].vertices", ti), "use four distinct probe indices per tetrahedron", "%w: tetrahedron %d has duplicate vertex index %d", ErrInvalidProbe, ti, vi)
				}
			}
			nb := tet.Neighbors[k]
			if nb < -1 || nb >= nTets || nb == int32(ti) {
				return loaderr.Errorf(fmt.Sprintf("tetrahedra[%d].neighbors[%d]", ti, k), fmt.Sprintf("use -1 or a valid adjacent tetrahedron index in [0, %d)", nTets), "%w: tetrahedron %d neighbor %d index %d out of range", ErrInvalidProbe, ti, k, nb)
			}
		}
		p0 := tetraVec3d{float64(d.Probes[tet.Vertices[0]].Position[0]), float64(d.Probes[tet.Vertices[0]].Position[1]), float64(d.Probes[tet.Vertices[0]].Position[2])}
		p1 := tetraVec3d{float64(d.Probes[tet.Vertices[1]].Position[0]), float64(d.Probes[tet.Vertices[1]].Position[1]), float64(d.Probes[tet.Vertices[1]].Position[2])}
		p2 := tetraVec3d{float64(d.Probes[tet.Vertices[2]].Position[0]), float64(d.Probes[tet.Vertices[2]].Position[1]), float64(d.Probes[tet.Vertices[2]].Position[2])}
		p3 := tetraVec3d{float64(d.Probes[tet.Vertices[3]].Position[0]), float64(d.Probes[tet.Vertices[3]].Position[1]), float64(d.Probes[tet.Vertices[3]].Position[2])}
		if !(orient3d64(p0, p1, p2, p3) > 0) {
			return loaderr.Errorf(fmt.Sprintf("tetrahedra[%d].vertices", ti), "orient tetrahedron vertices positively (orient3d > 0)", "%w: tetrahedron %d has non-positive orientation", ErrInvalidProbe, ti)
		}
	}
	if ti, f, nb, ok := validateNeighborSymmetry(
		len(d.Tetrahedra),
		func(i int) [4]int32 { return [4]int32(d.Tetrahedra[i].Vertices) },
		func(i int) [4]int32 { return [4]int32(d.Tetrahedra[i].Neighbors) },
	); !ok {
		return loaderr.Errorf(fmt.Sprintf("tetrahedra[%d].neighbors[%d]", ti, f), "ensure adjacent tetrahedra reference each other across matching shared faces", "%w: tetrahedron %d face %d neighbor %d is not symmetric across the shared face", ErrInvalidProbe, ti, f, nb)
	}
	return nil
}

// ToVolume converts a validated [TetrahedralProbeVolumeDoc] into a runtime [*TetrahedralProbeVolume],
// preserving its exact tetrahedral mesh (or rebuilding it when Tetrahedra is omitted on a 3D probe cloud)
// and constructing its spatial seed grid and convex-hull boundary table.
func (d *TetrahedralProbeVolumeDoc) ToVolume() (*TetrahedralProbeVolume, error) {
	if err := ValidateTetrahedralProbeVolumeDoc(d); err != nil {
		return nil, err
	}
	vol := &TetrahedralProbeVolume{
		Bounds: math3d.AABB{
			Min: math3d.Vec3{X: d.BoundsMin[0], Y: d.BoundsMin[1], Z: d.BoundsMin[2]},
			Max: math3d.Vec3{X: d.BoundsMax[0], Y: d.BoundsMax[1], Z: d.BoundsMax[2]},
		},
		Probes: make([]TetraProbe, len(d.Probes)),
	}
	if d.FallbackSH != nil {
		for k := range 9 {
			vol.FallbackSH.Coeff[k] = [3]float32{d.FallbackSH.SH[k][0], d.FallbackSH.SH[k][1], d.FallbackSH.SH[k][2]}
		}
	}
	probeBounds := math3d.AABBEmpty()
	for i, p := range d.Probes {
		tp := TetraProbe{
			Position:         math3d.Vec3{X: p.Position[0], Y: p.Position[1], Z: p.Position[2]},
			Validity:         p.Validity,
			BackfaceFraction: p.BackfaceFraction,
			WallDistance:     p.WallDistance,
			Invalid:          p.Invalid,
		}
		if tp.Invalid {
			tp.Validity = 0
		}
		for k := range 9 {
			tp.SH.Coeff[k] = [3]float32{p.SH[k][0], p.SH[k][1], p.SH[k][2]}
		}
		if p.VirtualOffset != nil {
			tp.VirtualOffset = math3d.Vec3{X: (*p.VirtualOffset)[0], Y: (*p.VirtualOffset)[1], Z: (*p.VirtualOffset)[2]}
		}
		if p.Normal != nil {
			n := math3d.Vec3{X: (*p.Normal)[0], Y: (*p.Normal)[1], Z: (*p.Normal)[2]}
			switch l := n.LenSq(); {
			case l <= 1e-12:
				tp.WallDistance = 0
			case math.Abs(float64(l)-1) <= 1e-6:
				// Already unit length to float32 precision, as every saved normal is. Normalizing again can move the last digit, and a loaded volume must save back to the same bytes.
				tp.Normal = n
			default:
				tp.Normal = n.Norm()
			}
		} else {
			tp.WallDistance = 0
		}
		vol.Probes[i] = tp
		probeBounds = probeBounds.ExpandPoint(tp.Position)
	}
	if len(d.Tetrahedra) > 0 {
		vol.Tetrahedra = make([]Tetrahedron, len(d.Tetrahedra))
		for i, t := range d.Tetrahedra {
			vol.Tetrahedra[i] = Tetrahedron{
				Vertices:  [4]int32(t.Vertices),
				Neighbors: [4]int32(t.Neighbors),
			}
		}
	} else if len(vol.Probes) >= 4 {
		if vol.Bounds.Min == (math3d.Vec3{}) && vol.Bounds.Max == (math3d.Vec3{}) {
			vol.Bounds = probeBounds
		}
		if err := vol.tetrahedralize(); err != nil {
			return nil, err
		}
	}
	vol.rebuildAccelerators()
	return vol, nil
}

// ParseTetrahedralProbeVolume strictly decodes and validates a versioned tetrahedral probe volume YAML document,
// refusing unknown fields, trailing documents, invalid versions, non-finite values, and out-of-range indices.
func ParseTetrahedralProbeVolume(data []byte) (*TetrahedralProbeVolumeDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add a tetrahedral probe volume YAML document starting with version: %d", tetraProbeFormatVersion), "%w: empty tetrahedral probe volume document", ErrInvalidProbe), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc TetrahedralProbeVolumeDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("%w: decode tetrahedral probe volume: %w", ErrInvalidProbe, err), "", data, "check the YAML syntax and field names in the tetrahedral probe volume file")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document and remove any --- separator", "%w: unexpected trailing YAML document in tetrahedral probe volume", ErrInvalidProbe), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("%w: decode tetrahedral probe volume: %w", ErrInvalidProbe, err), "", data, "remove trailing YAML content after the tetrahedral probe volume")
	}
	if err := ValidateTetrahedralProbeVolumeDoc(&doc); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	yamlzero.Normalize(&doc)
	return &doc, nil
}

// EncodeTetrahedralProbeVolume validates d and serializes it as deterministic 2-space YAML.
// Round-tripping through [ParseTetrahedralProbeVolume] and EncodeTetrahedralProbeVolume produces identical bytes.
func EncodeTetrahedralProbeVolume(d *TetrahedralProbeVolumeDoc) ([]byte, error) {
	if err := ValidateTetrahedralProbeVolumeDoc(d); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(d); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("%w: encode tetrahedral probe volume: %w", ErrInvalidProbe, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%w: encode tetrahedral probe volume: %w", ErrInvalidProbe, err)
	}
	return buf.Bytes(), nil
}

// SaveYAML encodes v as deterministic versioned YAML bytes.
func (v *TetrahedralProbeVolume) SaveYAML() ([]byte, error) {
	doc, err := TetrahedralProbeVolumeToDoc(v)
	if err != nil {
		return nil, err
	}
	return EncodeTetrahedralProbeVolume(doc)
}

// LoadTetrahedralProbeVolumeYAML parses and validates a versioned tetrahedral probe volume YAML document.
func LoadTetrahedralProbeVolumeYAML(data []byte) (*TetrahedralProbeVolume, error) {
	doc, err := ParseTetrahedralProbeVolume(data)
	if err != nil {
		return nil, err
	}
	return doc.ToVolume()
}

// LoadTetrahedralProbeVolumeFS reads, parses, and validates a tetrahedral probe volume YAML file from fsys.
func LoadTetrahedralProbeVolumeFS(fsys fs.FS, name string) (*TetrahedralProbeVolume, error) {
	if fsys == nil {
		return nil, loaderr.Locate(errors.New("render3d: nil file system"), name, nil, "pass a non-nil fs.FS containing the tetrahedral probe volume file")
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("render3d: read tetrahedral probe volume %q: %w", name, err), name, nil, "check that the tetrahedral probe volume file exists and is readable")
	}
	doc, err := ParseTetrahedralProbeVolume(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return doc.ToVolume()
}

// MarshalYAML implements [yaml.Marshaler] so yaml.Marshal encodes v as a deterministic versioned [TetrahedralProbeVolumeDoc].
func (v *TetrahedralProbeVolume) MarshalYAML() (any, error) {
	return TetrahedralProbeVolumeToDoc(v)
}

// UnmarshalYAML implements [yaml.Unmarshaler] with strict unknown-field refusal (KnownFields) and schema validation.
func (v *TetrahedralProbeVolume) UnmarshalYAML(value *yaml.Node) error {
	if value == nil {
		return fmt.Errorf("%w: nil YAML node", ErrInvalidProbe)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(value); err != nil {
		_ = enc.Close()
		return fmt.Errorf("%w: decode tetrahedral probe volume: %w", ErrInvalidProbe, err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("%w: decode tetrahedral probe volume: %w", ErrInvalidProbe, err)
	}
	parsed, err := LoadTetrahedralProbeVolumeYAML(buf.Bytes())
	if err != nil {
		return err
	}
	v.Probes = parsed.Probes
	v.Tetrahedra = parsed.Tetrahedra
	v.Bounds = parsed.Bounds
	v.FallbackSH = parsed.FallbackSH
	v.accel.Store(parsed.accel.Load())
	return nil
}
