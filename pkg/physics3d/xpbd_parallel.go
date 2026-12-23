package physics3d

import (
	"runtime"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/internal/workpool"
)

// ConstraintColorBatch names a contiguous slice [Start, End) in a
// ConstraintColoring.Order whose constraints share no particle vertices (and,
// for SoftWorld distance batches, no attached rigid bodies) so they can be
// solved concurrently without races or order dependence.
type ConstraintColorBatch struct {
	Start int
	End   int
}

// ConstraintColoring holds a deterministic greedy graph coloring of a
// constraint list. Order contains original constraint indices grouped by color,
// and each entry in Batches delimits one independent color group inside Order.
type ConstraintColoring struct {
	Order   []int
	Batches []ConstraintColorBatch
}

// ColorDistanceConstraints builds a deterministic greedy graph coloring over
// constraints so no two constraints in the same color batch share a particle.
// Constraints with out-of-range or identical endpoints are omitted.
func ColorDistanceConstraints(numParticles int, constraints []DistanceConstraint) ConstraintColoring {
	return colorDistancesWithBodies(numParticles, 0, constraints, nil, nil, nil)
}

// ColorDistanceConstraintsSkipPinned is ColorDistanceConstraints over particles, except that a pinned particle (Particle.IsPinned) does not count as shared: no constraint projection moves it, so constraints that share only pinned particles can land in one batch, and N tethers to one pin take one batch instead of N. The coloring stays valid only while those particles stay pinned.
func ColorDistanceConstraintsSkipPinned(particles []Particle, constraints []DistanceConstraint) ConstraintColoring {
	return colorDistancesWithBodies(len(particles), 0, constraints, nil, nil, pinnedMask(particles))
}

// ColorBendingConstraints builds a deterministic greedy graph coloring over
// dihedral bending constraints so no two constraints in the same color batch
// share any of their four particles.
func ColorBendingConstraints(numParticles int, constraints []BendingConstraint) ConstraintColoring {
	return colorBendings(numParticles, constraints, nil)
}

// ColorBendingConstraintsSkipPinned is ColorBendingConstraints over particles, except that pinned particles do not count as shared, as in ColorDistanceConstraintsSkipPinned.
func ColorBendingConstraintsSkipPinned(particles []Particle, constraints []BendingConstraint) ConstraintColoring {
	return colorBendings(len(particles), constraints, pinnedMask(particles))
}

// ColorVolumeConstraints builds a deterministic greedy graph coloring over
// tetrahedral volume constraints so no two constraints in the same color batch
// share any of their four particles.
func ColorVolumeConstraints(numParticles int, constraints []VolumeConstraint) ConstraintColoring {
	return colorVolumes(numParticles, constraints, nil)
}

// ColorVolumeConstraintsSkipPinned is ColorVolumeConstraints over particles, except that pinned particles do not count as shared, as in ColorDistanceConstraintsSkipPinned.
func ColorVolumeConstraintsSkipPinned(particles []Particle, constraints []VolumeConstraint) ConstraintColoring {
	return colorVolumes(len(particles), constraints, pinnedMask(particles))
}

// pinnedMask reports Particle.IsPinned for each particle, or returns nil when none is pinned.
func pinnedMask(particles []Particle) []bool {
	var mask []bool
	for i := range particles {
		if particles[i].IsPinned() {
			if mask == nil {
				mask = make([]bool, len(particles))
			}
			mask[i] = true
		}
	}
	return mask
}

func colorBendings(numParticles int, constraints []BendingConstraint, pinned []bool) ConstraintColoring {
	return buildConstraintColoring(numParticles, len(constraints), pinned, func(i int, out *[6]int) int {
		c := &constraints[i]
		if c.A < 0 || c.A >= numParticles ||
			c.B < 0 || c.B >= numParticles ||
			c.C < 0 || c.C >= numParticles ||
			c.D < 0 || c.D >= numParticles {
			return 0
		}
		out[0], out[1], out[2], out[3] = c.A, c.B, c.C, c.D
		return 4
	})
}

func colorVolumes(numParticles int, constraints []VolumeConstraint, pinned []bool) ConstraintColoring {
	return buildConstraintColoring(numParticles, len(constraints), pinned, func(i int, out *[6]int) int {
		c := &constraints[i]
		if c.A < 0 || c.A >= numParticles ||
			c.B < 0 || c.B >= numParticles ||
			c.C < 0 || c.C >= numParticles ||
			c.D < 0 || c.D >= numParticles {
			return 0
		}
		out[0], out[1], out[2], out[3] = c.A, c.B, c.C, c.D
		return 4
	})
}

func colorDistancesWithBodies(
	numParticles, numTracked int,
	constraints []DistanceConstraint,
	rigidAttachForParticle []int,
	attachToTracked []int,
	pinned []bool,
) ConstraintColoring {
	totalNodes := numParticles + numTracked
	return buildConstraintColoring(totalNodes, len(constraints), pinned, func(i int, out *[6]int) int {
		c := &constraints[i]
		if c.Broken || c.A < 0 || c.A >= numParticles || c.B < 0 || c.B >= numParticles || c.A == c.B {
			return 0
		}
		n := 2
		out[0], out[1] = c.A, c.B
		if len(rigidAttachForParticle) == numParticles && len(attachToTracked) > 0 {
			if ai := rigidAttachForParticle[c.A]; ai >= 0 {
				if ti := attachToTracked[ai]; ti >= 0 && ti < numTracked {
					out[n] = numParticles + ti
					n++
				}
			}
			if bi := rigidAttachForParticle[c.B]; bi >= 0 {
				if ti := attachToTracked[bi]; ti >= 0 && ti < numTracked {
					out[n] = numParticles + ti
					n++
				}
			}
		}
		return n
	})
}

// buildConstraintColoring assigns the smallest free color to each valid constraint in ascending index order using per-node 64-bit fast bitsets with overflow slices for high-degree nodes. Nodes with skip[node] set are left out of the conflict test, so constraints that share only such nodes may share a color, and a constraint whose nodes are all skipped takes color 0. A nil skip leaves every node in.
func buildConstraintColoring(numNodes, numConstraints int, skip []bool, verticesOf func(i int, out *[6]int) int) ConstraintColoring {
	if numNodes <= 0 || numConstraints <= 0 {
		return ConstraintColoring{}
	}
	usedLow := make([]uint64, numNodes)
	var usedHigh [][]uint64
	colorOf := make([]int, numConstraints)
	for i := range colorOf {
		colorOf[i] = -1
	}

	var colorCounts []int
	var verts [6]int
	validTotal := 0

	hasColor := func(node, c int) bool {
		if c < 64 {
			return (usedLow[node] & (uint64(1) << uint(c))) != 0
		}
		if usedHigh == nil {
			return false
		}
		word := (c - 64) / 64
		if word >= len(usedHigh[node]) {
			return false
		}
		return (usedHigh[node][word] & (uint64(1) << uint((c-64)%64))) != 0
	}

	setColor := func(node, c int) {
		if c < 64 {
			usedLow[node] |= uint64(1) << uint(c)
			return
		}
		if usedHigh == nil {
			usedHigh = make([][]uint64, numNodes)
		}
		word := (c - 64) / 64
		if word >= len(usedHigh[node]) {
			grown := make([]uint64, word+1)
			copy(grown, usedHigh[node])
			usedHigh[node] = grown
		}
		usedHigh[node][word] |= uint64(1) << uint((c-64)%64)
	}

	for ci := range numConstraints {
		nv := verticesOf(ci, &verts)
		if nv == 0 {
			continue
		}
		if skip != nil {
			kept := 0
			for k := range nv {
				if v := verts[k]; v >= len(skip) || !skip[v] {
					verts[kept] = v
					kept++
				}
			}
			nv = kept
		}
		// Fast path: union the low 64-bit masks of all incident nodes.
		var mask uint64
		for k := range nv {
			mask |= usedLow[verts[k]]
		}
		color := -1
		if ^mask != 0 {
			// Find lowest clear bit in mask.
			inv := ^mask
			c := 0
			for (inv & (uint64(1) << uint(c))) == 0 {
				c++
			}
			color = c
		} else {
			for c := 64; ; c++ {
				free := true
				for k := range nv {
					if hasColor(verts[k], c) {
						free = false
						break
					}
				}
				if free {
					color = c
					break
				}
			}
		}
		colorOf[ci] = color
		for k := range nv {
			setColor(verts[k], color)
		}
		if color >= len(colorCounts) {
			grown := make([]int, color+1)
			copy(grown, colorCounts)
			colorCounts = grown
		}
		colorCounts[color]++
		validTotal++
	}

	if validTotal == 0 {
		return ConstraintColoring{}
	}

	batches := make([]ConstraintColorBatch, len(colorCounts))
	offsets := make([]int, len(colorCounts))
	cur := 0
	for c, cnt := range colorCounts {
		batches[c] = ConstraintColorBatch{Start: cur, End: cur + cnt}
		offsets[c] = cur
		cur += cnt
	}
	order := make([]int, validTotal)
	for ci, c := range colorOf {
		if c < 0 {
			continue
		}
		order[offsets[c]] = ci
		offsets[c]++
	}
	return ConstraintColoring{
		Order:   order,
		Batches: batches,
	}
}

type softColorCache struct {
	valid    bool
	sig      uint64
	dist     ConstraintColoring
	bend     ConstraintColoring
	vol      ConstraintColoring
	faceN    []vec3d
	vertOff  []int
	vertTris []int
}

func (sw *SoftWorld) topologySignature(rigidAttachForParticle, attachToTracked []int, numTracked int) uint64 {
	h := detmath.NewHasher()
	h.WriteInt(len(sw.Particles))
	h.WriteInt(len(sw.Distances))
	h.WriteInt(len(sw.Bendings))
	h.WriteInt(len(sw.Volumes))
	h.WriteInt(numTracked)
	for i := range sw.Distances {
		c := &sw.Distances[i]
		h.WriteInt(c.A)
		h.WriteInt(c.B)
		if c.Broken {
			h.WriteInt(1)
		} else {
			h.WriteInt(0)
		}
	}
	for i := range sw.Bendings {
		c := &sw.Bendings[i]
		h.WriteInt(c.A)
		h.WriteInt(c.B)
		h.WriteInt(c.C)
		h.WriteInt(c.D)
	}
	for i := range sw.Volumes {
		c := &sw.Volumes[i]
		h.WriteInt(c.A)
		h.WriteInt(c.B)
		h.WriteInt(c.C)
		h.WriteInt(c.D)
	}
	for _, ai := range rigidAttachForParticle {
		if ai >= 0 {
			h.WriteInt(attachToTracked[ai])
		} else {
			h.WriteInt(-1)
		}
	}
	// The coloring lets constraints share pinned particles, so pinning or releasing one must rebuild it.
	for i := range sw.Particles {
		if sw.Particles[i].IsPinned() {
			h.WriteInt(i)
		}
	}
	return h.Sum64()
}

func (sw *SoftWorld) ensureColoring(rigidAttachForParticle, attachToTracked []int, numTracked int) {
	sig := sw.topologySignature(rigidAttachForParticle, attachToTracked, numTracked)
	if sw.colorCache.valid && sw.colorCache.sig == sig {
		return
	}
	n := len(sw.Particles)
	pinned := pinnedMask(sw.Particles)
	sw.colorCache.dist = colorDistancesWithBodies(n, numTracked, sw.Distances, rigidAttachForParticle, attachToTracked, pinned)
	sw.colorCache.bend = colorBendings(n, sw.Bendings, pinned)
	sw.colorCache.vol = colorVolumes(n, sw.Volumes, pinned)
	sw.colorCache.sig = sig
	sw.colorCache.valid = true
}

func softChunkRange(total, chunks, task int) (int, int) {
	base := total / chunks
	rem := total % chunks
	if task < rem {
		lo := task * (base + 1)
		return lo, lo + base + 1
	}
	lo := rem*(base+1) + (task-rem)*base
	return lo, lo + base
}

type softFuncRunner struct {
	fn func(task int)
}

func (r *softFuncRunner) RunTask(task int) { r.fn(task) }

func runSoftParallel(workers, total int, fn func(lo, hi int)) {
	if total <= 0 {
		return
	}
	if workers <= 1 || runtime.GOARCH == "wasm" || total < 2 {
		fn(0, total)
		return
	}
	chunks := min(workers, total)
	runner := softFuncRunner{
		fn: func(task int) {
			lo, hi := softChunkRange(total, chunks, task)
			if lo < hi {
				fn(lo, hi)
			}
		},
	}
	workpool.Run(workers, chunks, &runner)
}

// Checksum returns a deterministic 64-bit FNV-1a digest of sw's particle state
// (positions, previous positions, velocities, inverse masses, radii, and pin
// flags). Workers is excluded from Checksum so single-worker and multi-worker
// graph-colored runs produce identical digests.
func (sw *SoftWorld) Checksum() uint64 {
	h := detmath.NewHasher()
	h.WriteString("physics3d.SoftWorld.v1")
	if sw == nil {
		h.WriteInt(0)
		return h.Sum64()
	}
	h.WriteInt(len(sw.Particles))
	for i := range sw.Particles {
		p := &sw.Particles[i]
		for _, v := range [3]Vec3{p.Pos, p.PrevPos, p.Vel} {
			h.WriteFloat32(v.X)
			h.WriteFloat32(v.Y)
			h.WriteFloat32(v.Z)
		}
		h.WriteFloat32(p.InvMass)
		h.WriteFloat32(p.Radius)
		if p.Pinned {
			h.WriteInt(1)
		} else {
			h.WriteInt(0)
		}
	}
	return h.Sum64()
}

// Triangles returns the 2*Cols*Rows triangle index triples for g's cloth grid
// using the same diagonal split as SoftWorld.AddCloth.
func (g ClothGrid) Triangles() [][3]int {
	if g.Cols <= 0 || g.Rows <= 0 || len(g.Particles) < (g.Cols+1)*(g.Rows+1) {
		return nil
	}
	tris := make([][3]int, 0, g.Cols*g.Rows*2)
	for r := range g.Rows {
		for c := range g.Cols {
			a := g.Index(c, r)
			b := g.Index(c+1, r)
			d := g.Index(c, r+1)
			e := g.Index(c+1, r+1)
			tris = append(tris, [3]int{a, d, e}, [3]int{a, e, b})
		}
	}
	return tris
}

// ComputeVertexNormals computes deterministic smooth area-weighted unit vertex
// normals for sw.Particles over triangles, writing into dst (growing it when
// short) and returning the slice. When sw.Workers > 1, face normals and vertex
// normal reductions run in parallel across contiguous ranges while accumulating
// incident triangles in canonical ascending index order so results are
// bit-identical for any value of sw.Workers.
func (sw *SoftWorld) ComputeVertexNormals(triangles [][3]int, dst []Vec3) []Vec3 {
	if sw == nil || len(sw.Particles) == 0 {
		return dst[:0]
	}
	nVerts := len(sw.Particles)
	if cap(dst) < nVerts {
		dst = make([]Vec3, nVerts)
	} else {
		dst = dst[:nVerts]
	}
	nTris := len(triangles)
	if nTris == 0 {
		for i := range dst {
			dst[i] = Vec3{Y: 1}
		}
		return dst
	}

	if cap(sw.colorCache.faceN) < nTris {
		sw.colorCache.faceN = make([]vec3d, nTris)
	}
	faceN := sw.colorCache.faceN[:nTris]

	workers := sw.Workers
	runSoftParallel(workers, nTris, func(lo, hi int) {
		for t := lo; t < hi; t++ {
			tri := triangles[t]
			a, b, c := tri[0], tri[1], tri[2]
			if !sw.validParticle(a) || !sw.validParticle(b) || !sw.validParticle(c) {
				faceN[t] = vec3d{}
				continue
			}
			pa := toVec3d(sw.Particles[a].Pos)
			pb := toVec3d(sw.Particles[b].Pos)
			pc := toVec3d(sw.Particles[c].Pos)
			faceN[t] = pb.sub(pa).cross(pc.sub(pa))
		}
	})

	// Build CSR vertex -> incident triangle list in canonical ascending triangle order.
	if cap(sw.colorCache.vertOff) < nVerts+1 {
		sw.colorCache.vertOff = make([]int, nVerts+1)
	}
	vertOff := sw.colorCache.vertOff[:nVerts+1]
	clear(vertOff)
	for t := range nTris {
		tri := triangles[t]
		for k := range 3 {
			v := tri[k]
			if v >= 0 && v < nVerts {
				vertOff[v+1]++
			}
		}
	}
	for v := range nVerts {
		vertOff[v+1] += vertOff[v]
	}
	totalRefs := vertOff[nVerts]
	if cap(sw.colorCache.vertTris) < totalRefs {
		sw.colorCache.vertTris = make([]int, totalRefs)
	}
	vertTris := sw.colorCache.vertTris[:totalRefs]
	cursor := make([]int, nVerts)
	copy(cursor, vertOff[:nVerts])
	for t := range nTris {
		tri := triangles[t]
		for k := range 3 {
			v := tri[k]
			if v >= 0 && v < nVerts {
				vertTris[cursor[v]] = t
				cursor[v]++
			}
		}
	}

	runSoftParallel(workers, nVerts, func(lo, hi int) {
		for v := lo; v < hi; v++ {
			var sum vec3d
			for p := vertOff[v]; p < vertOff[v+1]; p++ {
				sum = sum.add(faceN[vertTris[p]])
			}
			l := sum.len()
			if l > 1e-12 {
				dst[v] = sum.scale(1.0 / l).toVec3()
			} else {
				dst[v] = Vec3{Y: 1}
			}
		}
	})
	return dst
}
