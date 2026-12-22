package physics3d

import (
	"cmp"
	"math"
	"slices"
)

type softCell struct{ x, y, z int64 }

// Rebuild topology once per Step because callers can edit Distances and radii directly.
type softContacts struct {
	diameter  float64
	bounds    []softSweep
	heads     map[softCell]int
	next      []int
	neighbors map[[2]int]struct{}
}

func (c *softContacts) prepare(sw *SoftWorld) {
	for i := range sw.Particles {
		r := float64(sw.Particles[i].Radius)
		if r > 0 && !math.IsInf(r, 0) {
			c.diameter = max(c.diameter, 2*r)
		}
	}
	if c.diameter == 0 {
		return
	}
	if sw.SweptSelfContact {
		c.bounds = make([]softSweep, 0, len(sw.Particles))
	} else {
		c.heads = make(map[softCell]int, len(sw.Particles))
		c.next = make([]int, len(sw.Particles))
	}
	c.neighbors = make(map[[2]int]struct{}, len(sw.Distances))
	for _, d := range sw.Distances {
		if !d.MaxOnly && !d.Broken {
			c.neighbors[[2]int{min(d.A, d.B), max(d.A, d.B)}] = struct{}{}
		}
	}
}

// Insert in particle order and visit only earlier indices. One-based linked lists keep map iteration and bucket allocations out of the solver.
func (c *softContacts) solve(sw *SoftWorld, pos, prev []vec3d, rigid []int) {
	if sw.SweptSelfContact {
		c.sweep(sw, pos, prev, rigid)
		return
	}
	clear(c.heads)
	cell := func(x float64) int64 { return int64(math.Floor(x / c.diameter)) }
	for i, p := range pos {
		a := &sw.Particles[i]
		if !(a.Radius > 0) || math.IsInf(float64(a.Radius), 0) {
			continue
		}
		key := softCell{cell(p.x), cell(p.y), cell(p.z)}
		wa := a.effectiveInvMass()
		if rigid[i] >= 0 {
			wa = 0
		}
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				for dz := int64(-1); dz <= 1; dz++ {
					bucket := softCell{key.x + dx, key.y + dy, key.z + dz}
					for k := c.heads[bucket]; k != 0; k = c.next[k-1] {
						c.separate(sw, pos, prev, rigid, i, k-1, wa)
					}
				}
			}
		}
		c.next[i] = c.heads[key]
		c.heads[key] = i + 1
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
	if _, neighbor := c.neighbors[[2]int{j, i}]; neighbor || !canCollideMasks(a.Layer, a.Mask, b.Layer, b.Mask) {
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
