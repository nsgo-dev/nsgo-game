package physics3d

import (
	"cmp"
	"math"
	"slices"
)

type softCell struct{ x, y, z int64 }

func softCellHash(x, y, z int64) uint64 {
	h := uint64(x)*73856093 ^ uint64(y)*19349663 ^ uint64(z)*83492791
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	return h
}

// Rebuild topology when Distances or radii change, reusing scratch storage across Steps.
type softContacts struct {
	diameter float64
	bounds   []softSweep
	heads    []int32
	stamps   []uint32
	epoch    uint32
	next     []int32
	cells    []softCell

	// Cached bilateral neighbor adjacency (stores j < i per particle i) keyed by distance topology signature.
	distSig  uint64
	nbrBuilt bool
	nbrOff   []int32
	nbrIdx   []int32
	nbrDeg   []int32
}

func (c *softContacts) distanceSig(sw *SoftWorld) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	mix := func(v uint64) {
		h ^= v
		h *= prime64
	}
	mix(uint64(len(sw.Particles)))
	mix(uint64(len(sw.Distances)))
	for i := range sw.Distances {
		d := &sw.Distances[i]
		if d.MaxOnly || d.Broken {
			continue
		}
		mix(uint64(d.A))
		mix(uint64(d.B))
	}
	return h
}

func (c *softContacts) ensureNeighbors(sw *SoftWorld) {
	sig := c.distanceSig(sw)
	if c.nbrBuilt && c.distSig == sig {
		return
	}
	n := len(sw.Particles)
	if cap(c.nbrDeg) < n {
		c.nbrDeg = make([]int32, n)
	} else {
		c.nbrDeg = c.nbrDeg[:n]
		clear(c.nbrDeg)
	}
	for i := range sw.Distances {
		d := &sw.Distances[i]
		if d.MaxOnly || d.Broken {
			continue
		}
		hi := max(d.A, d.B)
		lo := min(d.A, d.B)
		if lo >= 0 && hi < n && lo != hi {
			c.nbrDeg[hi]++
		}
	}
	if cap(c.nbrOff) < n+1 {
		c.nbrOff = make([]int32, n+1)
	} else {
		c.nbrOff = c.nbrOff[:n+1]
	}
	var total int32
	for i := range n {
		c.nbrOff[i] = total
		total += c.nbrDeg[i]
		c.nbrDeg[i] = c.nbrOff[i]
	}
	c.nbrOff[n] = total
	if cap(c.nbrIdx) < int(total) {
		c.nbrIdx = make([]int32, total)
	} else {
		c.nbrIdx = c.nbrIdx[:total]
	}
	for i := range sw.Distances {
		d := &sw.Distances[i]
		if d.MaxOnly || d.Broken {
			continue
		}
		hi := max(d.A, d.B)
		lo := min(d.A, d.B)
		if lo >= 0 && hi < n && lo != hi {
			pos := c.nbrDeg[hi]
			c.nbrIdx[pos] = int32(lo)
			c.nbrDeg[hi] = pos + 1
		}
	}
	c.distSig = sig
	c.nbrBuilt = true
}

func (c *softContacts) isNeighbor(j, i int) bool {
	if i < 0 || i+1 >= len(c.nbrOff) {
		return false
	}
	lo, hi := c.nbrOff[i], c.nbrOff[i+1]
	target := int32(j)
	for p := lo; p < hi; p++ {
		if c.nbrIdx[p] == target {
			return true
		}
	}
	return false
}

func (c *softContacts) prepare(sw *SoftWorld) {
	c.diameter = 0
	for i := range sw.Particles {
		r := float64(sw.Particles[i].Radius)
		if r > 0 && !math.IsInf(r, 0) {
			c.diameter = max(c.diameter, 2*r)
		}
	}
	if c.diameter == 0 {
		return
	}
	n := len(sw.Particles)
	if sw.SweptSelfContact {
		if cap(c.bounds) < n {
			c.bounds = make([]softSweep, 0, n)
		} else {
			c.bounds = c.bounds[:0]
		}
	} else {
		tableSize := 64
		for tableSize < n*2 {
			tableSize <<= 1
		}
		if len(c.heads) < tableSize {
			c.heads = make([]int32, tableSize)
			c.stamps = make([]uint32, tableSize)
			c.epoch = 0
		}
		if len(c.next) < n {
			c.next = make([]int32, n)
			c.cells = make([]softCell, n)
		}
	}
	c.ensureNeighbors(sw)
}

// Insert in particle order and visit only earlier indices. One-based linked lists keep map iteration and bucket allocations out of the solver.
func (c *softContacts) solve(sw *SoftWorld, pos, prev []vec3d, rigid []int) {
	if sw.SweptSelfContact {
		c.sweep(sw, pos, prev, rigid)
		return
	}
	c.epoch++
	if c.epoch == 0 {
		clear(c.stamps)
		c.epoch = 1
	}
	epoch := c.epoch
	mask := uint64(len(c.heads) - 1)
	heads := c.heads
	stamps := c.stamps
	next := c.next
	cells := c.cells
	diam := c.diameter
	for i, p := range pos {
		a := &sw.Particles[i]
		if !(a.Radius > 0) || math.IsInf(float64(a.Radius), 0) {
			continue
		}
		kx := int64(math.Floor(p.x / diam))
		ky := int64(math.Floor(p.y / diam))
		kz := int64(math.Floor(p.z / diam))
		key := softCell{kx, ky, kz}
		wa := a.effectiveInvMass()
		if rigid[i] >= 0 {
			wa = 0
		}
		for dx := int64(-1); dx <= 1; dx++ {
			bx := kx + dx
			for dy := int64(-1); dy <= 1; dy++ {
				by := ky + dy
				for dz := int64(-1); dz <= 1; dz++ {
					bz := kz + dz
					h := softCellHash(bx, by, bz) & mask
					if stamps[h] != epoch {
						continue
					}
					bucket := softCell{bx, by, bz}
					for k := heads[h]; k != 0; k = next[k-1] {
						if cells[k-1] == bucket {
							c.separate(sw, pos, prev, rigid, i, int(k-1), wa)
						}
					}
				}
			}
		}
		cells[i] = key
		kh := softCellHash(kx, ky, kz) & mask
		if stamps[kh] != epoch {
			stamps[kh] = epoch
			next[i] = 0
		} else {
			next[i] = heads[kh]
		}
		heads[kh] = int32(i + 1)
	}
}

func (c *softContacts) separate(sw *SoftWorld, pos, prev []vec3d, rigid []int, i, j int, wa float64) {
	a := &sw.Particles[i]
	b := &sw.Particles[j]
	delta := pos[i].sub(pos[j])
	r := float64(a.Radius) + float64(b.Radius)
	d2 := delta.lenSq()
	var normal vec3d
	swept := false
	if sw.SweptSelfContact {
		normal, swept = impactNormal(prev[i].sub(prev[j]), delta, r)
	}
	if !swept && d2 >= r*r {
		return
	}
	if c.isNeighbor(j, i) || !canCollideMasks(a.Layer, a.Mask, b.Layer, b.Mask) {
		return
	}
	wb := b.effectiveInvMass()
	if rigid[j] >= 0 {
		wb = 0
	}
	if wa+wb == 0 {
		return
	}
	length := math.Sqrt(d2)
	if swept {
		// Project only the remaining inward motion onto the entry plane. Tangential travel is unconstrained.
		length = delta.dot(normal)
		if length >= r {
			return
		}
	} else if length > 0 {
		normal = delta.scale(1 / length)
	} else if prior := prev[i].sub(prev[j]); prior.lenSq() > 0 {
		normal = prior.scale(1 / prior.len())
	} else {
		normal = vec3d{x: 1}
	}
	// Move the previous pose by the pre-existing penetration only. This stops closing motion without launching initially overlapping particles.
	if prior := prev[i].sub(prev[j]).dot(normal); prior < r {
		bias := normal.scale(min(r-length, r-prior) / (wa + wb))
		prev[i] = prev[i].add(bias.scale(wa))
		prev[j] = prev[j].sub(bias.scale(wb))
	}
	correction := normal.scale((r - length) / (wa + wb))
	pos[i] = pos[i].add(correction.scale(wa))
	pos[j] = pos[j].sub(correction.scale(wb))
}

// Swept boxes cost one entry per particle even when a single step crosses millions of grid cells.
type softSweep struct {
	index  int
	lo, hi vec3d
}

func (c *softContacts) sweep(sw *SoftWorld, pos, prev []vec3d, rigid []int) {
	c.bounds = c.bounds[:0]
	for i, b := range pos {
		r := float64(sw.Particles[i].Radius)
		if !(r > 0) || math.IsInf(r, 0) {
			continue
		}
		a := prev[i]
		c.bounds = append(c.bounds, softSweep{i, vec3d{min(a.x, b.x) - r, min(a.y, b.y) - r, min(a.z, b.z) - r}, vec3d{max(a.x, b.x) + r, max(a.y, b.y) + r, max(a.z, b.z) + r}})
	}
	slices.SortFunc(c.bounds, func(a, b softSweep) int {
		if v := cmp.Compare(a.lo.x, b.lo.x); v != 0 {
			return v
		}
		return cmp.Compare(a.index, b.index)
	})
	for k, a := range c.bounds {
		for _, b := range c.bounds[k+1:] {
			if b.lo.x > a.hi.x {
				break
			}
			if b.lo.y > a.hi.y || a.lo.y > b.hi.y || b.lo.z > a.hi.z || a.lo.z > b.hi.z {
				continue
			}
			i, j := max(a.index, b.index), min(a.index, b.index)
			wa := sw.Particles[i].effectiveInvMass()
			if rigid[i] >= 0 {
				wa = 0
			}
			c.separate(sw, pos, prev, rigid, i, j, wa)
		}
	}
}

// The relative trajectory enters a sphere of radius r at the smaller quadratic root. Use the conjugate form to retain precision near an existing contact.
func impactNormal(start, end vec3d, r float64) (vec3d, bool) {
	v := end.sub(start)
	approach := -start.dot(v)
	gap := start.lenSq() - float64(r*r)
	if approach <= 0 {
		return vec3d{}, false
	}
	// Preserve the original side when a closing pair starts slightly inside the contact shell.
	if gap < 0 {
		return start.scale(1 / start.len()), true
	}
	// The cross product avoids subtracting two large, nearly equal terms on long paths.
	disc := float64(r*r*v.lenSq()) - start.cross(v).lenSq()
	if disc <= 0 {
		return vec3d{}, false
	}
	t := gap / (approach + math.Sqrt(disc))
	if t > 1 {
		return vec3d{}, false
	}
	hit := start.add(v.scale(t))
	if hit.lenSq() == 0 {
		return vec3d{}, false
	}
	return hit.scale(1 / hit.len()), true
}
