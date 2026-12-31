package lightbake

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

const (
	// DefaultBevelSamples is the probe ray count of a material with a BevelRadius that leaves BevelSamples at 0.
	DefaultBevelSamples = 4
	// MaxBevelSamples is the largest BevelSamples RenderCamera accepts.
	MaxBevelSamples = resource.MaxMaterialProbeSamples
	// DefaultMaterialAOSamples is the occlusion ray count of a material with an AORadius that leaves AOSamples at 0.
	DefaultMaterialAOSamples = 4
	// MaxMaterialAOSamples is the largest AOSamples RenderCamera accepts.
	MaxMaterialAOSamples = resource.MaxMaterialProbeSamples

	// bevelMinCos is the smallest cosine a bevelled normal keeps to the face normal, so the surface still faces the side it is seen from.
	bevelMinCos = 1e-3
)

// Salts that give the bevel and occlusion probes of one hit independent random streams.
const (
	bevelProbeSalt uint64 = 0x6265766c70726f62
	aoProbeSalt    uint64 = 0x616f636370726f62
)

// normalizeSurfaceProbes checks m's bevel and ambient occlusion inputs and fills in the default sample counts.
func (m *Material) normalizeSurfaceProbes() error {
	if !isFinite32(m.BevelRadius) || m.BevelRadius < 0 {
		return fmt.Errorf("bevel radius %v must be finite and at least 0", m.BevelRadius)
	}
	if m.BevelSamples < 0 || m.BevelSamples > MaxBevelSamples {
		return fmt.Errorf("bevel samples %d must be within 0..%d (0 uses the default)", m.BevelSamples, MaxBevelSamples)
	}
	if !isFinite32(m.AORadius) || m.AORadius < 0 {
		return fmt.Errorf("ambient occlusion radius %v must be finite and at least 0", m.AORadius)
	}
	if !(m.AOStrength >= 0 && m.AOStrength <= 1) {
		return fmt.Errorf("ambient occlusion strength %v must be within 0..1", m.AOStrength)
	}
	if m.AOSamples < 0 || m.AOSamples > MaxMaterialAOSamples {
		return fmt.Errorf("ambient occlusion samples %d must be within 0..%d (0 uses the default)", m.AOSamples, MaxMaterialAOSamples)
	}
	if c := m.AOColor; !isFiniteVec3(c) || c.X < 0 || c.Y < 0 || c.Z < 0 {
		return fmt.Errorf("ambient occlusion color %v must be finite and at least 0", c)
	}
	if m.BevelSamples == 0 {
		m.BevelSamples = DefaultBevelSamples
	}
	if m.AOSamples == 0 {
		m.AOSamples = DefaultMaterialAOSamples
	}
	return nil
}

// occludesBase reports whether m's ambient occlusion input changes its base color.
func (m *Material) occludesBase() bool {
	return m.AORadius > 0 && m.AOStrength > 0
}

// bevelGroups numbers the meshes that bevel probes treat as one object: the parts of an object share a number, as Cycles' Bevel node sees the whole object, a mesh without an object name keeps to itself, and so does each foliage instance of a terrain. Fur strands, labels and sprites get -1, which no probe hits: strands carry root normals rather than a surface's, and the other two are turned toward the camera. It returns nil when no material has a bevel.
func bevelGroups(meshes []StaticMesh) []int {
	used := false
	for i := range meshes {
		used = used || meshes[i].Material.BevelRadius > 0
	}
	if !used {
		return nil
	}
	groups := make([]int, len(meshes))
	type object struct {
		name     string
		instance int
	}
	first := make(map[object]int)
	for i := range meshes {
		groups[i] = i
		if m := &meshes[i].Material; m.strand || m.overlay {
			groups[i] = -1
		} else if meshes[i].Object != "" {
			key := object{meshes[i].Object, meshes[i].instance}
			if g, ok := first[key]; ok {
				groups[i] = g
			} else {
				first[key] = i
			}
		}
	}
	return groups
}

// probeRNG returns the random stream of the probes shot where ray r hit triangle tri. Like rayTriangleHash it depends on the ray alone, so probes draw nothing from the path's sequence: a surface they leave as it was renders the same bits as without them, on any worker and with either the CPU or the GPU tracing the paths.
func probeRNG(r Ray, tri int, salt uint64) texelRNG {
	h := splitMix64(salt ^ uint64(tri))
	h = splitMix64(h ^ uint64(math.Float32bits(r.Origin.X)) ^ uint64(math.Float32bits(r.Origin.Y))<<32)
	h = splitMix64(h ^ uint64(math.Float32bits(r.Origin.Z)) ^ uint64(math.Float32bits(r.Dir.X))<<32)
	h = splitMix64(h ^ uint64(math.Float32bits(r.Dir.Y)) ^ uint64(math.Float32bits(r.Dir.Z))<<32)
	return texelRNG{state: h}
}

// bevelKernel is the unnormalized weight (1 - d/radius)^3 a bevel gives the surface at distance d, the falloff of Cycles' Bevel node.
func bevelKernel(d, radius float32) float32 {
	x := max(1-d/radius, 0)
	return x * x * x
}

// sampleBevelDisk draws a distance from a disk's center with bevelKernel's density over the disk's area. That density times the circumference is a Beta(2, 4) distribution of d / radius, the distribution of the second smallest of five uniform numbers.
func sampleBevelDisk(radius float32, rng *texelRNG) float32 {
	lo, second := float32(1), float32(1)
	for range 5 {
		u := rng.float32()
		if u < lo {
			lo, second = u, lo
		} else if u < second {
			second = u
		}
	}
	return second * radius
}

// bevelSum estimates the integral of the outward shading normal over the surfaces of hit's object, each point weighted by the kernel of its distance to hit, up to a constant factor. bent is false when every probe saw a normal equal to ref.
//
// Each probe crosses the kernel's sphere along the face normal or one of two tangents, through a point drawn on the disk perpendicular to it, and gathers every surface it crosses. A surface point could have been found along any of the three axes, so it is divided by the sum of the three densities (the balance heuristic), which keeps the estimate unbiased for surfaces of any orientation and its weights bounded.
func (rt *rayTracer) bevelSum(hit *Hit, radius float32, samples int, ref math3d.Vec3, rng *texelRNG) (sum math3d.Vec3, bent bool) {
	t, b := orthonormalBasis(hit.FaceNormal)
	axes := [3]math3d.Vec3{hit.FaceNormal, t, b}
	pick := [3]float32{0.5, 0.25, 0.25}
	group, effect := rt.bevelGroups[hit.MatIdx], rt.tris[hit.TriIdx].effect
	for i := range samples {
		// Stratify the choice of axis over the samples.
		u := (float32(i) + rng.float32()) / float32(samples)
		a := 0
		if u >= 0.75 {
			a = 2
		} else if u >= 0.5 {
			a = 1
		}
		d := sampleBevelDisk(radius, rng)
		sin, cos := math.Sincos(2 * math.Pi * float64(rng.float32()))
		half := float32(math.Sqrt(float64(max(radius*radius-d*d, 0))))
		offset := axes[(a+1)%3].Scale(d * float32(cos)).Add(axes[(a+2)%3].Scale(d * float32(sin)))
		probe := Ray{Origin: hit.Pos.Add(offset).Add(axes[a].Scale(half)), Dir: axes[a].Scale(-1)}
		rt.bvh.visitObject(probe, 2*half, rt.bevelGroups, group, effect, func(tri *bvhTriangle, dist, u, v float32) {
			// The offset from the hit, without the rounding of world positions.
			rel := offset.Add(axes[a].Scale(half - dist))
			k := bevelKernel(rel.Len(), radius)
			if !(k > 0) {
				return
			}
			var density float32
			for j, axis := range axes {
				along := rel.Dot(axis)
				across := float32(math.Sqrt(float64(max(rel.LenSq()-along*along, 0))))
				density += pick[j] * float32(math.Abs(float64(axis.Dot(tri.faceNormal)))) * bevelKernel(across, radius)
			}
			if !(density > 0) {
				return
			}
			n := tri.n0.Scale(1 - u - v).Add(tri.n1.Scale(u)).Add(tri.n2.Scale(v))
			if l := n.Len(); l > 1e-8 {
				n = n.Scale(1 / l)
			} else {
				n = tri.faceNormal
			}
			bent = bent || n.Dot(ref) < 1-1e-6
			sum = sum.Add(n.Scale(k / density))
		})
	}
	return sum.Scale(1 / float32(samples)), bent
}

// bevelNormal returns the shading normal at hit, where ray r reached triangle tri, rounded by the material's BevelRadius: the average normal of the object's surfaces around the hit, on the side of the surface hit.FaceNormal is on. It returns n itself where every surface in reach has the normal n was interpolated to.
func (rt *rayTracer) bevelNormal(hit *Hit, tri *bvhTriangle, r Ray, n math3d.Vec3) math3d.Vec3 {
	mat := &rt.materials[hit.MatIdx]
	fn := hit.FaceNormal
	// Triangles keep their outward normals; a hit from behind a double-sided surface reports them flipped.
	side := float32(1)
	if tri.faceNormal.Dot(fn) < 0 {
		side = -1
	}
	rng := probeRNG(r, hit.TriIdx, bevelProbeSalt)
	sum, bent := rt.bevelSum(hit, mat.BevelRadius, mat.BevelSamples, hit.Normal.Scale(side), &rng)
	l := sum.Len()
	if !bent || !(l > 1e-4) || !isFinite32(l) {
		return n
	}
	out := sum.Scale(side / l)
	if c := out.Dot(fn); c < bevelMinCos {
		out = out.Add(fn.Scale(bevelMinCos - c)).Norm()
	}
	return out
}

// bevelShadingNormal is bevelNormal for a hit seen from v: a rounded normal that would mirror v below the triangle is bent toward the face normal, as a normal map's is (see ensureValidReflection), so it always faces v.
func (rt *rayTracer) bevelShadingNormal(hit *Hit, tri *bvhTriangle, r Ray, n, v math3d.Vec3) math3d.Vec3 {
	if b := rt.bevelNormal(hit, tri, r, n); b != n {
		return ensureValidReflection(hit.FaceNormal, v, b)
	}
	return n
}

// applyBevel moves sp, shaded at a hit with interpolated normal n, onto the bevelled normal: its normal turns with n, so normal maps and decals keep their relief over the rounded edge. A turned normal that faces away from the ray r falls back to the bevelled one, as a mapped normal facing away falls back to n.
func (sp *shadingPoint) applyBevel(r Ray, n, bevelled math3d.Vec3) {
	if bevelled == n {
		return
	}
	if sp.n != n {
		if m := rotateBetween(sp.n, n, bevelled); m.Dot(r.Dir) < 0 {
			sp.n = m
			return
		}
	}
	sp.n = bevelled
}

// rotateBetween turns v by the smallest rotation taking unit vector a to unit vector b.
func rotateBetween(v, a, b math3d.Vec3) math3d.Vec3 {
	c := 1 + a.Dot(b)
	if !(c > 1e-4) {
		return b
	}
	w := a.Cross(b)
	x := w.Cross(v)
	return v.Add(x).Add(w.Cross(x).Scale(1 / c)).Norm()
}

// occludedBase returns base color base with the ambient occlusion input of hit's material applied: mixed toward AOColor by AOStrength times the share of cosine-weighted rays around n that geometry blocks within AORadius. The share is an unbiased estimate and reflected light is linear in the base color, so AOSamples changes only the noise, except inside a random subsurface walk, whose albedo is not linear in it. Rays leave from the side fn faces and see what shadow rays do; query, when not nil, traces them.
func (rt *rayTracer) occludedBase(hit *Hit, r Ray, n, fn, base math3d.Vec3, query *rayQuery) math3d.Vec3 {
	mat := &rt.materials[hit.MatIdx]
	rng := probeRNG(r, hit.TriIdx, aoProbeSalt)
	origin := hit.Pos.Add(fn.Scale(hit.bias))
	blocked := 0
	for range mat.AOSamples {
		d := sampleCosineHemisphere(n, rng.float32(), rng.float32())
		if d.Dot(fn) <= 0 {
			d = sampleCosineHemisphere(fn, rng.float32(), rng.float32())
		}
		if query.occluded(rt.bvh, Ray{Origin: origin, Dir: d}, closeBias(hit.bias), mat.AORadius) {
			blocked++
		}
	}
	if blocked == 0 {
		return base
	}
	k := mat.AOStrength * float32(blocked) / float32(mat.AOSamples)
	return base.Scale(1 - k).Add(mat.AOColor.Scale(k))
}

// visitObject calls visit for every triangle whose mesh is in group that ray crosses within maxT, from either side, in traversal order. It visits either the effect triangles alone or the others alone, so a glow blended over a surface does not round it, and passes through shadow-only triangles and through alpha-tested ones where they let the ray through.
func (b *BVH) visitObject(ray Ray, maxT float32, groups []int, group int, effect bool, visit func(tri *bvhTriangle, dist, u, v float32)) {
	if b != nil && b.motion != nil {
		b.motion.still.visitObject(ray, maxT, groups, group, effect, visit)
		wanted := func(t *bvhTriangle) bool { return groups[t.matIdx] == group && t.effect == effect && !t.shadowOnly }
		b.motion.visit(ray, 0, maxT, true, wanted, func(t *bvhTriangle, d, u, v float32) float32 {
			if !b.passes(t, ray, u, v) {
				visit(t, d, u, v)
			}
			return maxT
		})
		return
	}
	if b == nil || len(b.nodes) == 0 {
		return
	}
	invDir := invRayDir(ray.Dir)
	var stack [64]int
	sp := 1
	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if _, ok := intersectAABB(n.bounds, ray.Origin, invDir, 0, maxT); !ok {
			continue
		}
		if n.triCount == 0 {
			stack[sp], stack[sp+1] = int(n.leftFirst)+1, int(n.leftFirst)
			sp += 2
			continue
		}
		for i := n.leftFirst; i < n.leftFirst+n.triCount; i++ {
			t := &b.leafTris[i]
			if groups[t.matIdx] != group || t.effect != effect || t.shadowOnly {
				continue
			}
			dist, u, v, _, ok := intersectTriangleDoubleSided(t, ray, 0, maxT)
			if !ok || (t.alphaTested && b.alpha != nil && b.alpha.passes(t, ray, u, v)) {
				continue
			}
			visit(t, dist, u, v)
		}
	}
}
