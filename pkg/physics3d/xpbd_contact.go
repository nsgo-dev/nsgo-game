package physics3d

import "math"

type softCell struct{ x, y, z int64 }

// Rebuild topology once per Step because callers can edit Distances and radii directly.
type softContacts struct {
	diameter  float64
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
	c.heads = make(map[softCell]int, len(sw.Particles))
	c.next = make([]int, len(sw.Particles))
	c.neighbors = make(map[[2]int]struct{}, len(sw.Distances))
	for _, d := range sw.Distances {
		if !d.MaxOnly {
			c.neighbors[[2]int{min(d.A, d.B), max(d.A, d.B)}] = struct{}{}
		}
	}
}

// Insert in particle order and visit only earlier indices. One-based linked lists keep map iteration and bucket allocations out of the solver.
func (c *softContacts) solve(sw *SoftWorld, pos, prev []vec3d, rigid []int) {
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
	if d2 >= r*r {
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
	normal := vec3d{x: 1}
	if length > 0 {
		normal = delta.scale(1 / length)
	} else if prior := prev[i].sub(prev[j]); prior.lenSq() > 0 {
		normal = prior.scale(1 / prior.len())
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
