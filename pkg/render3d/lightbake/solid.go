package lightbake

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// solidGlass returns scene with the double-sided transmissive materials of closed meshes single-sided, so that rays refract into the solid they bound, as they do for an artist's glass whatever its culling flag says. A mesh of several materials counts as a whole, so that a bottle with a label on it is solid too. Rays meet both sides of a transmissive mesh either way. Meshes with a border stay thin walls, as do shader graph materials, which flip their normals by the flag.
func (scene *Scene) solidGlass() *Scene {
	type arrays struct {
		position *math3d.Vec3
		index    *uint32
	}
	// Instances share their mesh.
	solids := make(map[arrays]bool)
	wholes := make(map[any]bool)
	out := scene
	for i := range scene.Meshes {
		m, mesh := &scene.Meshes[i].Material, &scene.Meshes[i].Mesh
		if !m.DoubleSided || m.ThinWalled || m.Unlit || m.ShaderGraph != nil || !(m.Transmission > 0) || len(mesh.Positions) == 0 || len(mesh.Indices) == 0 {
			continue
		}
		key := arrays{&mesh.Positions[0], &mesh.Indices[0]}
		solid, ok := solids[key]
		if !ok {
			solid = boundsSolid(scene.Meshes[i].skinMirrored, mesh)
			solids[key] = solid
		}
		if owner := scene.Meshes[i].source.owner; !solid && owner != nil {
			if solid, ok = wholes[owner]; !ok {
				solid = scene.boundsSolidWhole(i)
				wholes[owner] = solid
			}
		}
		if !solid {
			continue
		}
		if out == scene {
			c := *scene
			c.Meshes = slices.Clone(scene.Meshes)
			out = &c
		}
		out.Meshes[i].Material.DoubleSided = false
	}
	return out
}

// boundsSolidWhole reports whether the parts of the drawable that mesh i belongs to, one per material, close around a volume together.
func (scene *Scene) boundsSolidWhole(i int) bool {
	of := &scene.Meshes[i]
	for i > 0 && scene.Meshes[i-1].source.owner == of.source.owner {
		i--
	}
	var parts []*render3d.Mesh
	first := &scene.Meshes[i]
	for part := -1; i < len(scene.Meshes) && scene.Meshes[i].source.owner == of.source.owner; i++ {
		// An instanced part repeats once per instance, the first of which are where the first of the other parts are.
		if m := &scene.Meshes[i]; m.source.part != part {
			if m.World != first.World || m.skinMirrored != first.skinMirrored {
				return false
			}
			part = m.source.part
			parts = append(parts, &m.Mesh)
		}
	}
	return len(parts) > 1 && boundsSolid(first.skinMirrored, parts...)
}

// solidWeld is the distance, as a share of the size of a mesh, within which boundsSolid takes two vertices for one: exporters split vertices along UV and normal seams, and generated shapes round the two ends of a seam differently.
const solidWeld = 1e-5

// boundsSolid reports whether the triangles of parts together close around a volume with their fronts outward, or inward when mirrored: every edge is run through as often one way as the other. Pieces of a mesh may touch, nest or intersect.
func boundsSolid(mirrored bool, parts ...*render3d.Mesh) bool {
	b := math3d.AABBEmpty()
	var positions []math3d.Vec3
	var indices []uint32
	for _, m := range parts {
		if m.Validate() != nil {
			return false
		}
		b = b.Union(m.Bounds())
		if len(parts) == 1 {
			positions, indices = m.Positions, m.Indices
			break
		}
		base := uint32(len(positions))
		positions = append(positions, m.Positions...)
		for _, i := range m.Indices {
			indices = append(indices, base+i)
		}
	}
	size := float64(b.Max.Sub(b.Min).Len())
	if len(indices) < 12 || !(size > 0) || math.IsInf(size, 0) {
		return false
	}
	ids := weldPositions(positions, b.Min, size*solidWeld)
	edges := make(map[uint64]int32, len(indices)/2)
	var volume, area float64
	for i := 0; i+2 < len(indices); i += 3 {
		tri := indices[i : i+3]
		for k := range 3 {
			from, to := ids[tri[k]], ids[tri[(k+1)%3]]
			if from < to {
				edges[uint64(from)<<32|uint64(to)]++
			} else if to < from {
				edges[uint64(to)<<32|uint64(from)]--
			}
		}
		p, q, r := positions[tri[0]].Sub(b.Min), positions[tri[1]].Sub(b.Min), positions[tri[2]].Sub(b.Min)
		n := q.Sub(p).Cross(r.Sub(p))
		volume += float64(p.Dot(n))
		area += float64(n.Len())
	}
	for _, n := range edges {
		if n != 0 {
			return false
		}
	}
	if mirrored {
		volume = -volume
	}
	// Two coincident sheets back to back are closed too, but there is nothing between them.
	return volume > 1e-6*area*size
}

// weldPositions returns, for each of ps, an index shared by the positions within about eps of each other.
func weldPositions(ps []math3d.Vec3, origin math3d.Vec3, eps float64) []uint32 {
	type cell [3]int32
	ids := make([]uint32, len(ps))
	exact := make(map[math3d.Vec3]uint32, len(ps)/2)
	cells := make(map[cell]uint32, len(ps)/2)
	side := 4 * eps
	for i, p := range ps {
		if id, ok := exact[p]; ok {
			ids[i] = id
			continue
		}
		id, d := uint32(i), p.Sub(origin)
		at, near := [3]float64{float64(d.X) / side, float64(d.Y) / side, float64(d.Z) / side}, [3]float64{}
		for k, v := range at {
			at[k] = math.Floor(v)
			// The neighbor across the closer face, when that face is within eps.
			switch f := v - at[k]; {
			case f < 0.25:
				near[k] = -1
			case f > 0.75:
				near[k] = 1
			}
		}
		for c := range 8 {
			var key cell
			skip := false
			for k := range 3 {
				key[k] = int32(at[k])
				if c>>k&1 == 1 {
					skip = skip || near[k] == 0
					key[k] += int32(near[k])
				}
			}
			if skip {
				continue
			}
			if other, ok := cells[key]; ok {
				id = other
				break
			}
		}
		if id == uint32(i) {
			cells[cell{int32(at[0]), int32(at[1]), int32(at[2])}] = id
		}
		exact[p], ids[i] = id, id
	}
	return ids
}
