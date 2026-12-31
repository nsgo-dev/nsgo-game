package lightbake

import (
	"math"
	"slices"
	"sort"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// gradientEnvironmentSize is the face size of the cube grid a gradient sky's distribution is tabulated on. The gradient is smooth, so the grid only has to follow it roughly; the light itself is always read from the sky.
const gradientEnvironmentSize = 32

// environmentSampler draws the directions light sampling looks for the sky in, for CameraRenderOptions.EnvironmentSampling. A nil sampler leaves the sky to the directions sampled from surfaces.
type environmentSampler struct {
	// bright is the sky's distribution, nil for a sky as bright in every direction.
	bright *skyDistribution
	// portals are the area lights with Portal set.
	portals []environmentPortal
	// pathView reports whether the scene has triangles that paths and shadow rays see differently: effect surfaces, which paths composite through, fur whose castShadow is off or only, and objects hidden from some kinds of rays.
	pathView bool
}

// newEnvironmentSampler returns the sampler for rt's sky and portals, or nil when there is nothing light sampling could find better than the surfaces' own directions: a sky that lights nothing, or one as bright everywhere without portals.
func newEnvironmentSampler(rt *rayTracer) *environmentSampler {
	if !rt.sky.lightsSurfaces() {
		return nil
	}
	e := &environmentSampler{bright: newSkyDistribution(rt.sky)}
	for i := range rt.lights {
		if p, ok := newEnvironmentPortal(rt.lights, i); ok {
			e.portals = append(e.portals, p)
		}
	}
	if e.bright == nil && len(e.portals) == 0 {
		return nil
	}
	e.pathView = rt.bvh.shadowFlagged
	for i := range rt.tris {
		if t := &rt.tris[i]; t.effect || t.noShadow || t.shadowOnly || t.hidden != 0 {
			e.pathView = true
			break
		}
	}
	return e
}

// forWorker returns a copy of e whose portals movePortal can move for one worker's paths.
func (e *environmentSampler) forWorker() *environmentSampler {
	if e == nil || len(e.portals) == 0 {
		return e
	}
	own := *e
	own.portals = slices.Clone(e.portals)
	return &own
}

// movePortal takes the portal that lights[i] is, if it is one, to where the light is now. A light that is no portal at this moment of the shutter leaves its portal where it was, which only steers the samples.
func (e *environmentSampler) movePortal(lights []StaticLight, i int) {
	if e == nil {
		return
	}
	for k := range e.portals {
		if e.portals[k].index == i {
			if p, ok := newEnvironmentPortal(lights, i); ok {
				e.portals[k] = p
			}
			return
		}
	}
}

// sample draws a direction from pos toward the sky, and its solid-angle density as pdf reports it. In front of a portal it aims at one of those portals or draws from the sky's distribution with even odds, and reports false for a direction that passes through none of them. It always takes three numbers from rng.
func (e *environmentSampler) sample(pos math3d.Vec3, rng *texelRNG) (math3d.Vec3, float32, bool) {
	rng.open(setEnvironment, 3)
	choice := rng.float64()
	u1, u2 := rng.float64(), rng.float64()
	facing := 0
	for i := range e.portals {
		if e.portals[i].faces(pos) {
			facing++
		}
	}
	var dir math3d.Vec3
	if facing > 0 && (e.bright == nil || choice < 0.5) {
		if e.bright != nil {
			choice *= 2
		}
		pick := min(int(choice*float64(facing)), facing-1)
		for i := range e.portals {
			if !e.portals[i].faces(pos) {
				continue
			}
			if pick == 0 {
				dir = e.portals[i].toward(pos, float32(u1), float32(u2))
				break
			}
			pick--
		}
	} else if e.bright != nil {
		dir = e.bright.sample(u1, u2)
	}
	if dir == (math3d.Vec3{}) {
		return dir, 0, false
	}
	pdf := e.pdf(pos, dir)
	return dir, pdf, pdf > 0 && isFinite32(pdf)
}

// pdf returns the solid-angle density with which sample draws unit direction dir from pos.
func (e *environmentSampler) pdf(pos, dir math3d.Vec3) float32 {
	var through float32
	facing := 0
	for i := range e.portals {
		if e.portals[i].faces(pos) {
			facing++
			through += e.portals[i].pdf(pos, dir)
		}
	}
	if facing == 0 {
		return e.bright.pdf(dir)
	}
	if through <= 0 {
		return 0
	}
	through /= float32(facing)
	if e.bright == nil {
		return through
	}
	return 0.5*through + 0.5*e.bright.pdf(dir)
}

// weight returns the power heuristic's share of the sky that direction dir, sampled with density bsdfPdf from the surface at pos, reaches past every surface: all of it for a direction light sampling could not have drawn, which a zero bsdfPdf stands for. pos must be the point given to sample, not the origin of the ray moved off the surface: for a wall flush with a portal the two can lie on either side of its plane, and the sky would count twice.
func (e *environmentSampler) weight(pos, dir math3d.Vec3, bsdfPdf float32) float32 {
	if e == nil || !(bsdfPdf > 0) {
		return 1
	}
	return powerHeuristic(bsdfPdf, e.pdf(pos, dir))
}

// environmentLight returns the radiance toward v that the sky reflects at pos through s, or through microsurface ms when it is not nil, estimated from one direction rt.environment draws and weighted by the power heuristic against the direction the path goes on in. Occlusion maps dim it as they dim that direction, by occlusion.
//
// last says that the path ends at pos and only looks for the sky, as DirectOnly does: its ray then passes the surfaces shadow rays pass, and a surface with a random walk picks it among its other lobes. closed are the kinds of rays the path cannot go on with, whose lobes send no ray to the sky.
//
// It covers exactly the directions whose escaping rays environmentSampler.weight weighs down, so the two add up to the sky's light. Glass blocks it, whatever TransmissiveShadows says, since refracted rays carry the sky through glass in full.
//
//go:noinline
func (rt *rayTracer) environmentLight(pos, n, fn, v math3d.Vec3, s *surface, ms *microsurface, occlusion float32, last bool, closed scenemodel.RayKinds, rng *texelRNG, query *rayQuery) math3d.Vec3 {
	pdfScale := float32(1)
	if last && s.randomWalkSub && s.ssEntry > 0 && s.pSub > 0 {
		rem := s.pDiffuse + s.pSpec + s.pCoat + s.pTrans
		if !(rem > 0) {
			return math3d.Vec3{}
		}
		pdfScale = 1 / rem
	}
	l, lightPdf, ok := rt.environment.sample(pos, rng)
	if !ok {
		return math3d.Vec3{}
	}
	side := l.Dot(fn)
	from := pos.Add(fn.Scale(s.bias))
	var f math3d.Vec3
	var bsdfPdf float32
	sub := ms == nil && s.pSub > 0 && !s.randomWalkSub
	switch {
	case ms != nil:
		if side <= 0 {
			return math3d.Vec3{}
		}
		f, bsdfPdf = ms.evalCos(l), ms.pdf(l)
	case sub:
		// The wrapped or thin subsurface lobe also catches light from below the surface.
		from = offsetToward(pos, fn, l, s.bias)
		f, bsdfPdf = s.evalCos(n, fn, v, l), s.pdf(n, v, l)
	default:
		ndotl := n.Dot(l)
		if ndotl <= 0 || side <= 0 {
			return math3d.Vec3{}
		}
		f, bsdfPdf = s.evalReflect(n, v, l).Scale(ndotl), s.pdfReflect(n, v, l)
	}
	if f == (math3d.Vec3{}) {
		return f
	}
	hidden := closed | rt.skyHidden(Ray{Origin: from, Dir: l, start: closeBias(s.bias)}, closed, last, query)
	f = seenLobes(f, hidden, n, v, l, s, ms, sub)
	if f == (math3d.Vec3{}) {
		return f
	}
	bsdfPdf *= pdfScale
	if rt.guide != nil {
		bsdfPdf = rt.guide.mixed(bsdfPdf, l)
	}
	c := mulVec3(f, rt.sky.eval(l)).Scale(occlusion * powerHeuristic(lightPdf, bsdfPdf) / lightPdf)
	rt.rec.sampledSky(f, c, hidden, n, fn, v, l, s, ms)
	return rt.throughMedia(c, Ray{Origin: from, Dir: l, start: closeBias(s.bias)}, float32(math.Inf(1)), rng)
}

// environmentScatter is environmentLight for a point without a surface, a strand traced as a fiber or a particle in a volume, which scatters light from every side. eval and leave are those of scatterLight, and blocked reports whether a ray toward the sky does not get there.
//
//go:noinline
func (rt *rayTracer) environmentScatter(pos math3d.Vec3, eval func(math3d.Vec3) (math3d.Vec3, float32), leave func(math3d.Vec3) Ray, blocked func(Ray) bool, rng *texelRNG) math3d.Vec3 {
	l, lightPdf, ok := rt.environment.sample(pos, rng)
	if !ok {
		return math3d.Vec3{}
	}
	f, pdf := eval(l)
	if !(f.X > 0 || f.Y > 0 || f.Z > 0) || !isFinite32(pdf) {
		return math3d.Vec3{}
	}
	r := leave(l)
	if blocked(r) {
		return math3d.Vec3{}
	}
	return rt.throughMedia(mulVec3(f, rt.sky.eval(l)).Scale(powerHeuristic(lightPdf, pdf)/lightPdf), r, float32(math.Inf(1)), rng)
}

// environmentHair is environmentScatter for a strand, which sends one kind of ray in each direction. ps and diffused tell which kinds the path can still go on with.
func (rt *rayTracer) environmentHair(hv *hairVertex, last, diffused bool, ps *pathState, rng *texelRNG, query *rayQuery) math3d.Vec3 {
	blocked := func(r Ray) bool {
		if last {
			return query.occluded(rt.bvh, r, r.start, float32(math.Inf(1)))
		}
		kind := scatterKind(false, r.Dir, hv.front.vec3())
		return (ps != nil && !ps.available(kind, diffused)) || rt.skyBlocked(r, rayKindOf(kind), false, query)
	}
	return rt.environmentScatter(hv.pos, hv.eval, hv.ray, blocked, rng)
}

// reflectedRays are the kinds of rays light sampling stands in for; it leaves refractions to the path.
const reflectedRays = scenemodel.RayDiffuse | scenemodel.RayGlossy

// closed returns the kinds of rays a path that has or has not scattered diffusely can no longer go on with by its bounce limits and caustic settings. The last vertex goes on with none, and only DirectOnly, which has no limits, looks for the sky there.
func (ps *pathState) closed(last, diffused bool) scenemodel.RayKinds {
	var k scenemodel.RayKinds
	if ps == nil || last {
		return k
	}
	if !ps.available(diffuseBounce, diffused) {
		k |= scenemodel.RayDiffuse
	}
	if !ps.available(glossyBounce, diffused) {
		k |= scenemodel.RayGlossy
	}
	return k
}

// skyHidden returns the kinds of reflected rays for which r meets a surface before it leaves the scene, all of them unless ray flags make them differ; it leaves out those in skip.
func (rt *rayTracer) skyHidden(r Ray, skip scenemodel.RayKinds, last bool, query *rayQuery) scenemodel.RayKinds {
	if skip&reflectedRays == reflectedRays {
		return 0
	}
	if query == nil || query.view == nil {
		if rt.skyBlocked(r, 0, last, query) {
			return reflectedRays
		}
		return 0
	}
	if rt.vis.partial&reflectedRays == 0 {
		if rt.skyBlocked(r, scenemodel.RayDiffuse, last, query) {
			return reflectedRays
		}
		return 0
	}
	var hidden scenemodel.RayKinds
	for _, kind := range [...]scenemodel.RayKinds{scenemodel.RayDiffuse, scenemodel.RayGlossy} {
		if skip&kind == 0 && rt.skyBlocked(r, kind, last, query) {
			hidden |= kind
		}
	}
	return hidden
}

// skyBlocked reports whether r meets a surface that its kind of ray sees before it leaves the scene, or passes through more alpha surfaces than the path has left. Unless last is set, that includes the effect surfaces a path would meet, so light sampling leaves the sky behind one to the paths that composite through it, which count it in full. A last ray without ray flags is a shadow ray (see rayQuery.hidesSky). Asking spends none of the path's alpha pass-throughs.
func (rt *rayTracer) skyBlocked(r Ray, kind scenemodel.RayKinds, last bool, query *rayQuery) bool {
	inf := float32(math.Inf(1))
	viewed := query != nil && query.view != nil
	if !viewed && (last || !rt.environment.pathView) {
		return query.occluded(rt.bvh, r, r.start, inf)
	}
	budget := query != nil && query.alpha != nil
	if query != nil && !viewed && !budget {
		_, hit := query.trace(r, r.start, math.MaxFloat32, pathRay)
		return hit
	}
	if _, hit := rt.bvh.nearestSeen(r, r.start, inf, kind, last); hit || !budget {
		return hit
	}
	if viewed {
		// The budget counts the surfaces the path's current kind of ray sees.
		current := query.view.kind
		query.view.kind = kind
		defer func() { query.view.kind = current }()
	}
	left := query.alpha.left(r, pathRay)
	n, _ := query.alpha.cross(r, r.start, inf, left, false)
	return n > left
}

// skyDistribution is a piecewise constant density over directions, one value per texel of a cube grid laid out as sampleHDRCubemapDir reads a cubemap. It is proportional to how far the sky's luminance rises above its mean over the sphere (Karlik et al. 2019, "MIS Compensation"): directions sampled from surfaces already find an even sky well, so light sampling goes only where they do not, and the power heuristic leaves the rest to them.
type skyDistribution struct {
	size int
	// rows is the cumulative probability of the six faces' rows in order, and cols, for each row, that of its texels within the row.
	rows []float64
	cols []float32
}

// newSkyDistribution tabulates the sky's unscaled radiance, so neither the scale it lights with nor the even ambient term matters; it returns nil for a sky as bright in every direction.
func newSkyDistribution(s *Sky) *skyDistribution {
	if !s.Enabled || (s.Lighting != nil && !(*s.Lighting > 0)) {
		return nil
	}
	var size int
	var texel func(face, x, y int) math3d.Vec3
	switch {
	case s.Cubemap != nil:
		size = s.Cubemap.Size
		if size <= 0 {
			return nil
		}
		texel = func(face, x, y int) math3d.Vec3 {
			c := s.Cubemap.Faces[face][y*size+x]
			return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
		}
	case s.Gradient:
		size = gradientEnvironmentSize
		texel = func(face, x, y int) math3d.Vec3 {
			return s.radiance(cubeDirection(face, (float64(x)+0.5)/float64(size), (float64(y)+0.5)/float64(size)))
		}
	default:
		return nil
	}
	lum := func(face, x, y int) float64 {
		if l := luminance(texel(face, x, y)); l > 0 && isFinite32(l) {
			return float64(l)
		}
		return 0
	}
	// solid is a texel's solid angle up to the constant 4 / size^2.
	solid := make([]float64, size*size)
	var sphere float64
	for y := range size {
		for x := range size {
			a, b := 2*(float64(x)+0.5)/float64(size)-1, 2*(float64(y)+0.5)/float64(size)-1
			d2 := 1 + a*a + b*b
			solid[y*size+x] = 1 / (d2 * math.Sqrt(d2))
			sphere += 6 * solid[y*size+x]
		}
	}
	var mean float64
	for face := range 6 {
		for y := range size {
			for x := range size {
				mean += lum(face, x, y) * solid[y*size+x] / sphere
			}
		}
	}
	// Rounding in the mean must not leave an even sky with a distribution of noise.
	floor := mean * (1 + 1e-5)
	d := &skyDistribution{size: size, rows: make([]float64, 6*size), cols: make([]float32, 6*size*size)}
	row := make([]float64, size)
	var total float64
	for r := range d.rows {
		var sum float64
		for x := range size {
			sum += max(lum(r/size, x, r%size)-floor, 0) * solid[(r%size)*size+x]
			row[x] = sum
		}
		if sum > 0 {
			for x := range size {
				d.cols[r*size+x] = float32(row[x] / sum)
			}
		}
		total += sum
		d.rows[r] = total
	}
	if !(total > 0) || math.IsInf(total, 0) {
		return nil
	}
	for r := range d.rows {
		d.rows[r] /= total
	}
	return d
}

// sample maps (u1, u2), uniform in [0, 1)^2, to a direction.
func (d *skyDistribution) sample(u1, u2 float64) math3d.Vec3 {
	r := min(sort.Search(len(d.rows), func(i int) bool { return d.rows[i] > u1 }), len(d.rows)-1)
	var lo float64
	if r > 0 {
		lo = d.rows[r-1]
	}
	cols := d.cols[r*d.size : (r+1)*d.size]
	x := min(sort.Search(d.size, func(i int) bool { return float64(cols[i]) > u2 }), d.size-1)
	var left float64
	if x > 0 {
		left = float64(cols[x-1])
	}
	// What is left of each number within its interval places the direction inside the texel.
	tx := (u2 - left) / (float64(cols[x]) - left)
	ty := (u1 - lo) / (d.rows[r] - lo)
	return cubeDirection(r/d.size, (float64(x)+tx)/float64(d.size), (float64(r%d.size)+ty)/float64(d.size))
}

// pdf returns the solid-angle density with which sample draws unit direction dir; a nil d draws none.
func (d *skyDistribution) pdf(dir math3d.Vec3) float32 {
	if d == nil {
		return 0
	}
	face, u, v, ok := cubemapFace(dir)
	if !ok {
		return 0
	}
	x := min(max(int(u*float32(d.size)), 0), d.size-1)
	y := min(max(int(v*float32(d.size)), 0), d.size-1)
	r := face*d.size + y
	p := d.rows[r]
	if r > 0 {
		p -= d.rows[r-1]
	}
	c := float64(d.cols[r*d.size+x])
	if x > 0 {
		c -= float64(d.cols[r*d.size+x-1])
	}
	a, b := 2*float64(u)-1, 2*float64(v)-1
	d2 := 1 + a*a + b*b
	return float32(p * c * float64(d.size*d.size) / 4 * d2 * math.Sqrt(d2))
}

// cubeDirection returns the unit direction through (u, v), each in [0, 1], of a cubemap face, the inverse of cubemapFace.
func cubeDirection(face int, u, v float64) math3d.Vec3 {
	sc, tc := 2*u-1, 2*v-1
	var x, y, z float64
	switch face {
	case 0:
		x, y, z = 1, -tc, -sc
	case 1:
		x, y, z = -1, -tc, sc
	case 2:
		x, y, z = sc, 1, tc
	case 3:
		x, y, z = sc, -1, -tc
	case 4:
		x, y, z = sc, -tc, 1
	default:
		x, y, z = -sc, -tc, -1
	}
	l := math.Sqrt(x*x + y*y + z*z)
	return math3d.Vec3{X: float32(x / l), Y: float32(y / l), Z: float32(z / l)}
}

// environmentPortal is an area light with Portal set, resolved to its unit axes.
type environmentPortal struct {
	// light is a copy of the light at index, as it was when the axes were resolved.
	light          StaticLight
	index          int
	dir, right, up math3d.Vec3
	area           float32
}

func newEnvironmentPortal(lights []StaticLight, i int) (environmentPortal, bool) {
	l := lights[i]
	if !l.Portal || l.Kind != LightArea || !(l.Width > 0) || !(l.Height > 0) {
		return environmentPortal{}, false
	}
	dir, right := areaLightAxes(l.Direction, l.Right)
	return environmentPortal{index: i, light: l, dir: dir, right: right, up: right.Cross(dir), area: l.areaSize()}, true
}

// faces reports whether pos lies on the side of the portal its light would shine to, where the sky comes in through it, and not flush with it.
func (p *environmentPortal) faces(pos math3d.Vec3) bool {
	return pos.Sub(p.light.Position).Dot(p.dir) > min(max(p.light.Width, p.light.Height), 1)*maxRayBias
}

// toward returns the unit direction from pos to the point of the portal that (u1, u2), uniform in [0, 1)^2, picks.
func (p *environmentPortal) toward(pos math3d.Vec3, u1, u2 float32) math3d.Vec3 {
	a, b := p.light.areaPoint(2*u1-1, 2*u2-1)
	return p.light.Position.Add(p.right.Scale(a)).Add(p.up.Scale(b)).Sub(pos).Norm()
}

// pdf returns the solid-angle density with which toward draws unit direction dir from pos, 0 when dir misses the portal.
func (p *environmentPortal) pdf(pos, dir math3d.Vec3) float32 {
	cos := -dir.Dot(p.dir)
	if !(cos > 1e-6) {
		return 0
	}
	rel := pos.Sub(p.light.Position)
	t := rel.Dot(p.dir) / cos
	hit := rel.Add(dir.Scale(t))
	if !(t > 0) || !p.light.areaContains(hit.Dot(p.right), hit.Dot(p.up)) {
		return 0
	}
	return t * t / (p.area * cos)
}

// float64 returns a uniform number in [0, 1) with 53 bits, enough to pick a texel of a large sky and a point inside it, the leading ones from the open Sobol set if there is one.
func (r *texelRNG) float64() float64 {
	z := r.nextUint64() ^ r.sobol.masks
	r.sobol.masks <<= sobolBits
	return float64(z>>11) * (1.0 / (1 << 53))
}
