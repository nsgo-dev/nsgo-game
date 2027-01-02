package lightbake

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// minSphereLightSine is the smallest sine of the half-angle a sphere light is sampled with: a sphere seen smaller than this is widened to it, which no image can show, so its solid angle and density stay well inside float32's range.
const minSphereLightSine = 1e-6

// validateLights reports the first light of lights whose Radius, Spread or SpecularCut is out of range, or whose Portal contradicts the rest of it. Bake, BakeLightProbeGrid, BakeTetrahedralProbes and RenderCamera call it before tracing.
func validateLights(lights []StaticLight) error {
	for i := range lights {
		l := &lights[i]
		if !isFinite32(l.Radius) || l.Radius < 0 {
			return fmt.Errorf("lightbake: light %d radius %v must be finite and non-negative", i, l.Radius)
		}
		if !isFinite32(l.Spread) || l.Spread < 0 || l.Spread > float32(math.Pi) {
			return fmt.Errorf("lightbake: light %d spread %v must be within 0..pi radians (0 uses pi)", i, l.Spread)
		}
		if !(l.SpecularCut >= 0 && l.SpecularCut <= 1) {
			return fmt.Errorf("lightbake: light %d specular cut %v must be within 0..1", i, l.SpecularCut)
		}
		if l.Portal && l.Kind != LightArea {
			return fmt.Errorf("lightbake: light %d is a portal, which only an area light can be", i)
		}
		if l.Portal && l.Shape > render3d.AreaShapeDisk {
			return fmt.Errorf("lightbake: light %d is a portal, which must be a rectangle or an ellipse", i)
		}
		if l.Portal && l.Intensity != 0 {
			return fmt.Errorf("lightbake: light %d is a portal, which emits nothing, so its intensity %v must be 0", i, l.Intensity)
		}
	}
	return nil
}

// isSphere reports whether l is a point or spot light with a Radius, which the tracer samples as a glowing sphere.
func (l *StaticLight) isSphere() bool {
	return l.Radius > 0 && (l.Kind == LightPoint || l.Kind == LightSpot)
}

// hasExtent reports whether l is an emitter of finite size, sampled at a random point and reachable by sampled rays: an area light or a sphere light.
func (l *StaticLight) hasExtent() bool { return l.Kind == LightArea || l.isSphere() }

// narrowed reports whether l is an area light whose Spread keeps it from emitting into its whole half-space.
func (l *StaticLight) narrowed() bool {
	return l.Kind == LightArea && l.Spread > 0 && l.Spread < float32(math.Pi)
}

// sampleExtentLight draws two random numbers and picks a point on light i, for which hasExtent holds, as seen from pos; it reports false when the light gives pos nothing through that point.
func (rt *rayTracer) sampleExtentLight(i int, pos math3d.Vec3, rng *texelRNG) (areaSample, bool) {
	l := &rt.lights[i]
	if l.isSphere() {
		return rt.sampleSphereLight(i, pos, rng)
	}
	if l.narrowed() {
		return sampleSpreadLight(l, pos, rng)
	}
	as, ok := sampleAreaLight(l, pos, rng)
	as.area = l.areaSize()
	return as, ok
}

// sampleShapedLight is sampleAreaLights' estimate for one light that is a sphere or has a narrowed Spread: the irradiance / pi it gives pos with normal n and the direction that came from, black when the sample is unlit.
func (rt *rayTracer) sampleShapedLight(i int, pos, n, fn math3d.Vec3, bias float32, edge *terminator, rng *texelRNG) (rad, toLight math3d.Vec3) {
	as, ok := rt.sampleExtentLight(i, pos, rng)
	if !ok {
		return rad, toLight
	}
	cosSurf := n.Dot(as.toLight)
	if cosSurf <= 0 || edge.blocked(rt.bvh, pos, n, fn, as.toLight, bias, shadowReach(as.dist, bias)) {
		return rad, toLight
	}
	l := &rt.lights[i]
	rad = l.Color.Scale(l.Intensity * as.window * cosSurf * as.cosEmit / max(as.distSq, 1e-4) * invPi)
	if as.tinted {
		rad = mulVec3(rad, as.tint)
	}
	return rad, as.toLight
}

// sphereView is a sphere light as seen from a point.
type sphereView struct {
	axis math3d.Vec3 // unit direction to the center
	// oneMinusCos is 1 minus the cosine of the half-angle of the cone the sphere fills, or 2, the whole sphere of directions, from inside it.
	oneMinusCos float64
	// scale is the attenuation, relative to Intensity, of the light's radiance from here: the Range window and the spot cone, both measured from the center, over the sphere's projected area.
	scale float64
	// cookie is a spot light's projected cookie here, when tinted is set.
	cookie math3d.Vec3
	tinted bool
}

// pdf returns the solid-angle density of a direction drawn uniformly over the sphere as seen from here.
func (s *sphereView) pdf() float64 { return 1 / (2 * math.Pi * s.oneMinusCos) }

// viewSphereLight returns sphere light i as seen from pos, which both light sampling and a sampled ray that reaches the sphere derive their densities from; it reports false when the light gives pos nothing.
//
// The sphere's radiance is Intensity over its projected area pi * Radius^2, so a surface that sees the whole sphere receives exactly Intensity * cos / d^2, what the light gives without a radius.
func (rt *rayTracer) viewSphereLight(i int, pos math3d.Vec3) (sphereView, bool) {
	l := &rt.lights[i]
	if !(l.Intensity > 0) || !isFinite32(l.Intensity) || !isFiniteVec3(l.Color) || !isFiniteVec3(l.Position) {
		return sphereView{}, false
	}
	delta := l.Position.Sub(pos)
	dist := delta.Len()
	if !isFinite32(dist) {
		return sphereView{}, false
	}
	s := sphereView{axis: math3d.Vec3{Y: 1}, oneMinusCos: 2, scale: float64(pointRangeWindow(dist, sanitizeRange(l.Range)))}
	if dist > 0 {
		s.axis = delta.Scale(1 / dist)
	}
	if l.Kind == LightSpot {
		sl := l.Direction.Len()
		if !(sl > 1e-8) || !isFinite32(sl) {
			return sphereView{}, false
		}
		s.scale *= float64(spotConeAttenuation(l, l.Direction.Scale(1/sl), s.axis))
	}
	if !(s.scale > 0) {
		return sphereView{}, false
	}
	if s.cookie, s.tinted = rt.evalSpotCookie(i, pos); s.tinted && !(s.cookie.X > 0 || s.cookie.Y > 0 || s.cookie.Z > 0) {
		return sphereView{}, false
	}
	radius := float64(l.Radius)
	if d := float64(dist); d > radius {
		sin := max(radius/d, minSphereLightSine)
		radius = sin * d
		// Cancellation-free 1 - sqrt(1 - sin^2).
		s.oneMinusCos = sin * sin / (1 + math.Sqrt(1-sin*sin))
	}
	s.scale /= math.Pi * radius * radius
	return s, true
}

// sphereDistance returns the distance along the unit direction dir from origin to sphere light l's surface, from inside it to the far side; it reports false when the ray misses the sphere. With clamp set a direction is taken to reach the sphere even when rounding put it just outside, at its closest approach.
func (l *StaticLight) sphereDistance(origin, dir math3d.Vec3, clamp bool) (float32, bool) {
	ox, oy, oz := float64(l.Position.X)-float64(origin.X), float64(l.Position.Y)-float64(origin.Y), float64(l.Position.Z)-float64(origin.Z)
	dx, dy, dz := float64(dir.X), float64(dir.Y), float64(dir.Z)
	distSq := ox*ox + oy*oy + oz*oz
	along := ox*dx + oy*dy + oz*dz
	// The squared distance from the center to the ray, taken from the perpendicular vector so that a small distant sphere does not cancel.
	px, py, pz := ox-dx*along, oy-dy*along, oz-dz*along
	radius := float64(l.Radius)
	if distSq > radius*radius {
		radius = max(radius, minSphereLightSine*math.Sqrt(distSq))
	}
	half := radius*radius - (px*px + py*py + pz*pz)
	if half < 0 {
		if !clamp {
			return 0, false
		}
		half = 0
	}
	half = math.Sqrt(half)
	if distSq <= radius*radius {
		return float32(along + half), true
	}
	return float32(along - half), along > 0
}

// sampleSphereLight draws two random numbers and picks a direction from pos toward sphere light i, uniform over the cone the sphere fills, or over every direction from inside it. The sample is expressed as the area sample of a disk of the sphere's projected area facing pos, at the distance that gives the same solid angle.
func (rt *rayTracer) sampleSphereLight(i int, pos math3d.Vec3, rng *texelRNG) (areaSample, bool) {
	u1, u2 := rng.float32(), rng.float32()
	s, ok := rt.viewSphereLight(i, pos)
	if !ok {
		return areaSample{}, false
	}
	l := &rt.lights[i]
	dir := sampleUniformCone(s.axis, s.oneMinusCos, u1, u2)
	dist, ok := l.sphereDistance(pos, dir, true)
	if !ok {
		return areaSample{}, false
	}
	// Callers weigh the sample by window / max(distSq, 1e-4) and its density by distSq / area; holding distSq at 1 leaves the solid angle in window and area, clear of that clamp.
	pdf := s.pdf()
	window := float32(s.scale / pdf)
	if !isFinite32(window) {
		return areaSample{}, false
	}
	return areaSample{toLight: dir, dist: dist, distSq: 1, cosEmit: 1, window: window, area: float32(1 / pdf), tint: s.cookie, tinted: s.tinted}, true
}

// shapedLightsAlong returns the radiance of the lights areaLightsAlong leaves out that ray r reaches between tMin and tMax: the point and spot lights with a Radius and the area lights with a narrowed Spread, except those link skips. They are weighted against directLight's sampling of them by the power heuristic when bsdfPdf is the density r was sampled with, so r starts where that sampling was done.
func (rt *rayTracer) shapedLightsAlong(r Ray, tMin, tMax, bsdfPdf float32, link *linkPath, lightCtx *lightTreeContext) math3d.Vec3 {
	var out math3d.Vec3
	if rt.lightTree != nil && !rt.lightTree.hasExtentLights {
		return out
	}
	for i := range rt.lights {
		l := &rt.lights[i]
		if link.skips(i, l) {
			continue
		}
		var c math3d.Vec3
		if l.isSphere() {
			c = rt.sphereLightAlong(i, r, tMin, tMax, bsdfPdf, lightCtx)
		} else if l.narrowed() {
			pmf := float32(1)
			if bsdfPdf > 0 {
				pmf = rt.lightTreePMF(i, lightCtx)
			}
			c = l.spreadLightAlong(r, tMin, tMax, bsdfPdf, pmf)
		}
		c = link.cut(c, l)
		if c != (math3d.Vec3{}) {
			out = out.Add(c)
			rt.rec.reaches(i, c, 1)
		}
	}
	return out
}

// sphereLightAlong is shapedLightsAlong for sphere light i.
func (rt *rayTracer) sphereLightAlong(i int, r Ray, tMin, tMax, bsdfPdf float32, lightCtx *lightTreeContext) math3d.Vec3 {
	l := &rt.lights[i]
	t, ok := l.sphereDistance(r.Origin, r.Dir, false)
	if !ok || !(t > tMin) || t >= tMax {
		return math3d.Vec3{}
	}
	s, ok := rt.viewSphereLight(i, r.Origin)
	if !ok {
		return math3d.Vec3{}
	}
	w := float32(1)
	if bsdfPdf > 0 {
		w = powerHeuristic(bsdfPdf, float32(s.pdf())*rt.lightTreePMF(i, lightCtx))
	}
	c := l.Color.Scale(float32(float64(l.Intensity)*s.scale) * w)
	if s.tinted {
		c = mulVec3(c, s.cookie)
	}
	if !isFiniteVec3(c) {
		return math3d.Vec3{}
	}
	return c
}

// spreadLightAlong is shapedLightsAlong for area light l, whose Spread is narrowed.
func (l *StaticLight) spreadLightAlong(r Ray, tMin, tMax, bsdfPdf, pmf float32) math3d.Vec3 {
	if l.Intensity <= 0 || !(l.Width > 0) || !(l.Height > 0) {
		return math3d.Vec3{}
	}
	dir, right := areaLightAxes(l.Direction, l.Right)
	up := right.Cross(dir)
	cosEmit := -dir.Dot(r.Dir)
	rel := r.Origin.Sub(l.Position)
	a, b, height := rel.Dot(right), rel.Dot(up), rel.Dot(dir)
	if !(cosEmit > 1e-6) || !(height > 0) {
		return math3d.Vec3{}
	}
	t := height / cosEmit
	if !(t > tMin) || t >= tMax || !l.areaContains(a+t*r.Dir.Dot(right), b+t*r.Dir.Dot(up)) {
		return math3d.Vec3{}
	}
	region, ok := l.spreadRegion(a, b, height)
	if !ok || cosEmit < region.cosMin {
		return math3d.Vec3{}
	}
	w := float32(1)
	if bsdfPdf > 0 {
		w = powerHeuristic(bsdfPdf, t*t/(region.area*cosEmit)*pmf)
	}
	return l.Color.Scale(l.Intensity / l.areaSize() * l.rangeWindowAt(a, b, height) * w)
}

// rangeWindowAt returns area light l's Range window at a point at offsets (a, b) along the light's axes and height above its plane, evaluated at the closest point of the shape.
func (l *StaticLight) rangeWindowAt(a, b, height float32) float32 {
	if l.Range <= 0 {
		return 1
	}
	ca, cb := l.areaClosest(a, b)
	return pointRangeWindow(math3d.Vec3{X: ca - a, Y: cb - b, Z: height}.Len(), l.Range)
}

// spreadRegion is the part of an area light that a Spread narrower than its half-space lets a point see, and that light sampling draws from: the shape itself, or when it is smaller the box around the circle the cone cuts out of the light's plane, clipped to the shape's own box.
type spreadRegion struct {
	// a0, a1, b0 and b1 bound the box along the light's width and height axes, when boxed is set.
	a0, a1, b0, b1 float32
	boxed          bool
	area           float32
	cosMin         float32 // cosine of the cone's half-angle
}

// spreadRegion returns the region of narrowed area light l that reaches a point at offsets (a, b) along the light's axes and height above its plane; it reports false when none does.
func (l *StaticLight) spreadRegion(a, b, height float32) (spreadRegion, bool) {
	half := 0.5 * float64(l.Spread)
	reach := float32(min(float64(height)*math.Tan(half), math.MaxFloat32))
	halfW, halfH := 0.5*l.Width, 0.5*l.Height
	r := spreadRegion{area: l.areaSize(), cosMin: float32(math.Cos(half))}
	a0, a1 := max(a-reach, -halfW), min(a+reach, halfW)
	b0, b1 := max(b-reach, -halfH), min(b+reach, halfH)
	if !(a1 > a0) || !(b1 > b0) {
		return r, false
	}
	if box := (a1 - a0) * (b1 - b0); box < r.area {
		if !(box > 0) {
			return r, false
		}
		r.a0, r.a1, r.b0, r.b1, r.area, r.boxed = a0, a1, b0, b1, box, true
	}
	return r, true
}

// sampleSpreadLight is sampleAreaLight for a light with a narrowed Spread: it draws two random numbers and picks a uniform point of the region that can reach pos, and reports false when the light gives pos nothing or the point does not emit toward pos.
func sampleSpreadLight(l *StaticLight, pos math3d.Vec3, rng *texelRNG) (areaSample, bool) {
	u, v := rng.float32(), rng.float32()
	if l.Intensity <= 0 || !(l.Width > 0) || !(l.Height > 0) {
		return areaSample{}, false
	}
	dir, right := areaLightAxes(l.Direction, l.Right)
	up := right.Cross(dir)
	rel := pos.Sub(l.Position)
	pa, pb, height := rel.Dot(right), rel.Dot(up), rel.Dot(dir)
	// One-sided: only points in front of the emitting face are lit.
	if !(height > 0) {
		return areaSample{}, false
	}
	region, ok := l.spreadRegion(pa, pb, height)
	if !ok {
		return areaSample{}, false
	}
	window := l.rangeWindowAt(pa, pb, height)
	if window <= 0 {
		return areaSample{}, false
	}
	var a, b float32
	if region.boxed {
		a, b = region.a0+u*(region.a1-region.a0), region.b0+v*(region.b1-region.b0)
		if !l.areaContains(a, b) {
			return areaSample{}, false
		}
	} else {
		a, b = l.areaPoint(2*u-1, 2*v-1)
	}
	delta := l.Position.Add(right.Scale(a)).Add(up.Scale(b)).Sub(pos)
	distSq := delta.LenSq()
	if distSq <= 1e-12 {
		return areaSample{}, false
	}
	dist := float32(math.Sqrt(float64(distSq)))
	toLight := delta.Scale(1 / dist)
	cosEmit := -dir.Dot(toLight)
	if cosEmit <= 0 || cosEmit < region.cosMin {
		return areaSample{}, false
	}
	// The radiance stays Intensity / areaSize; drawing from a smaller region only makes each point stand for less of the light.
	return areaSample{toLight: toLight, dist: dist, distSq: distSq, cosEmit: cosEmit, window: window * region.area / l.areaSize(), area: region.area}, true
}
