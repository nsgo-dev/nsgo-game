package lightbake

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const (
	// DefaultVolumeBounces is how many times light scatters in volumes when [VolumeOptions].Bounces is 0.
	DefaultVolumeBounces = 8
	// MaxVolumeBounces is the largest [VolumeOptions].Bounces.
	MaxVolumeBounces = 1024

	// maxVolumeDepth bounds the optical depth of the longest path across a volume without a closed form, whose tracking takes about one step per unit of it. A volume that dense is opaque within a ten-thousandth of its size, so the bound changes nothing visible and keeps any density from stalling a render.
	maxVolumeDepth = 1e4
	// maxFireSteps bounds how many points of a fire one path segment reads.
	maxFireSteps = 32
	// volumeRouletteStart is the number of scatterings after which dim paths end at random.
	volumeRouletteStart = 3
)

// VolumeOptions traces the scene's fog volumes and smoke domains in [RenderCamera] as participating media: they dim what lies behind them, cast shadows on surfaces and on themselves, scatter light any number of times, and glow. A volume's density is its extinction coefficient in inverse world units, its color the share of light each scattering keeps (at most 1), its anisotropy the Henyey-Greenstein g (within -0.95..0.95, as in the rasterizer), its emission the radiance it has where it is opaque, and the fire of a smoke domain radiates by its emission ramp per world unit. Overlapping volumes add up. The zero value is ready to use.
//
// Scattering is normalized to conserve energy, as surfaces are, while the rasterizer's fog multiplies a light by a phase function that is 1 for isotropic scattering; sunlight scattered once is therefore 4 pi times dimmer here than there.
type VolumeOptions struct {
	// Bounces is how many times light may scatter in volumes on its way to the camera, at most MaxVolumeBounces (0 uses DefaultVolumeBounces). It is counted apart from CameraRenderOptions.Bounces; bright, dense volumes such as clouds need more of them. With DirectOnly light scatters once.
	Bounces int
}

func (o VolumeOptions) normalized() (VolumeOptions, error) {
	if o.Bounces < 0 || o.Bounces > MaxVolumeBounces {
		return o, fmt.Errorf("lightbake: volume bounces %d must be within 0..%d (0 uses the default)", o.Bounces, MaxVolumeBounces)
	}
	if o.Bounces == 0 {
		o.Bounces = DefaultVolumeBounces
	}
	return o, nil
}

// cameraVolumes returns the visible fog volumes and smoke domains of built where they are now, the domains in the state they were last simulated to.
func cameraVolumes(built *scenemodel.Built) []render3d.FogVolume {
	volumes := built.ActiveFogVolumes(nil)
	for _, d := range built.SmokeDomains {
		if v, ok := d.MediumVolume(); ok {
			volumes = append(volumes, v)
		}
	}
	return volumes
}

// medium is one volume light is traced through.
type medium struct {
	vol              render3d.FogVolumeMedium
	albedo, emission math3d.Vec3
	g                float32
	// bound is the majorant of the extinction delta and ratio tracking step by, which they also clamp the extinction to.
	bound float32
	// closed marks extinction that is constant or decays exponentially with height, from density at the volume's bottom by decay per unit of normalized height, and is integrated exactly.
	closed         bool
	density, decay float64
	// voxels is half the resolution of a density grid, its voxels per unit of normalized space.
	voxels math3d.Vec3
}

// mediaSet is every volume of a scene, whose extinctions add up where they overlap.
type mediaSet struct {
	media   []medium
	bounces int
}

// newMediaSet prepares volumes for tracing; it returns nil when none of them affects light.
func newMediaSet(volumes []render3d.FogVolume, opts VolumeOptions) (*mediaSet, error) {
	set := &mediaSet{bounces: opts.Bounces}
	for i := range volumes {
		v := &volumes[i]
		vol, err := v.Medium()
		if err != nil {
			return nil, fmt.Errorf("lightbake: volume %d: %w", i, err)
		}
		if vol.MaxExtinction() <= 0 && !vol.HasFire() {
			continue
		}
		m := medium{
			vol:      vol,
			albedo:   math3d.Vec3{X: min(v.Color[0], 1), Y: min(v.Color[1], 1), Z: min(v.Color[2], 1)},
			emission: math3d.Vec3{X: v.Emission[0], Y: v.Emission[1], Z: v.Emission[2]},
			g:        math3d.Clamp(v.Anisotropy, -0.95, 0.95),
		}
		if abs32(m.g) < 1e-3 {
			m.g = 0
		}
		bounds := v.WorldBounds()
		m.bound = min(vol.MaxExtinction(), maxVolumeDepth/max(bounds.Max.Sub(bounds.Min).Len(), 1e-20))
		decay, closed := vol.HeightDecay()
		m.closed, m.density, m.decay = closed, float64(vol.MaxExtinction()), float64(decay)
		if v.DensityVolume != nil {
			g := v.DensityVolume.Grid
			m.voxels = math3d.Vec3{X: float32(g.NX) / 2, Y: float32(g.NY) / 2, Z: float32(g.NZ) / 2}
		}
		set.media = append(set.media, m)
	}
	if len(set.media) == 0 {
		return nil, nil
	}
	return set, nil
}

// mediumSpan is the part of a ray inside a volume, in its normalized space.
type mediumSpan struct {
	o, d   math3d.Vec3
	t0, t1 float32
}

func (s *mediumSpan) at(t float32) math3d.Vec3 { return s.o.Add(s.d.Scale(t)) }

// span clips r to the volume within [0, tMax].
func (m *medium) span(r Ray, tMax float32) (mediumSpan, bool) {
	o, d, t0, t1, ok := m.vol.Clip(r.Origin, r.Dir)
	if !ok {
		return mediumSpan{}, false
	}
	s := mediumSpan{o: o, d: d, t0: max(t0, 0), t1: min(t1, tMax)}
	return s, s.t1 > s.t0
}

// extinction returns the extinction at t, within the majorant.
func (m *medium) extinction(s *mediumSpan, t float32) float32 {
	return min(m.vol.Extinction(s.at(t)), m.bound)
}

// closedDepth returns the optical depth of s in a closed medium, and the distance from its start at which the optical depth reaches target, which lies past its end when target is larger than the depth.
func (m *medium) closedDepth(s *mediumSpan, target float64) (depth, reach float64) {
	length := float64(s.t1 - s.t0)
	at := func(t float32) float64 {
		return m.density * math.Exp(-m.decay*(min(max(float64(s.at(t).Y), -1), 1)+1))
	}
	rate := m.decay * float64(s.d.Y)
	sigma := at(s.t0)
	switch {
	case rate*length < -1:
		// The ray goes down into the denser part, where its start may be too thin for a float: measure from its end.
		sigma = at(s.t1)
		thin := math.Exp(rate * length)
		// thin itself underflows across a very steep falloff, where a target of 0 would otherwise reach back without end.
		return sigma * (thin - 1) / rate, max(length-math.Log(thin-target*rate/sigma)/rate, 0)
	case !(sigma > 0):
		return 0, math.Inf(1)
	case rate == 0:
		return sigma * length, target / sigma
	}
	reach = math.Inf(1)
	if x := target * rate / sigma; x < 1 {
		reach = -math.Log1p(-x) / rate
	}
	return -sigma * math.Expm1(-rate*length) / rate, reach
}

// randomDepth draws the optical depth light travels before it meets a particle.
func randomDepth(rng *texelRNG) float64 { return -math.Log(1 - float64(rng.float32())) }

// collide draws the distance at which light traveling along r first meets a particle of the medium, or reports that it does not within tMax: by inverting the optical depth where that has a closed form, and otherwise by delta (Woodcock) tracking, which steps through the medium as if it were as dense everywhere as bound and rejects a collision with the probability that the denser medium alone caused it.
func (m *medium) collide(r Ray, tMax float32, rng *texelRNG) (float32, bool) {
	s, ok := m.span(r, tMax)
	if !ok || !(m.bound > 0) {
		return 0, false
	}
	if m.closed {
		target := randomDepth(rng)
		depth, reach := m.closedDepth(&s, target)
		if !(target < depth) {
			return 0, false
		}
		return min(s.t0+float32(reach), s.t1), true
	}
	for t := float64(s.t0); ; {
		t += randomDepth(rng) / float64(m.bound)
		if !(t < float64(s.t1)) {
			return 0, false
		}
		if rng.float32()*m.bound < m.extinction(&s, float32(t)) {
			return float32(t), true
		}
	}
}

// transmittance returns the share of light that passes the medium along r within tMax: exactly where the optical depth has a closed form, and otherwise an unbiased estimate by ratio tracking.
func (m *medium) transmittance(r Ray, tMax float32, rng *texelRNG) float32 {
	s, ok := m.span(r, tMax)
	if !ok || !(m.bound > 0) {
		return 1
	}
	if m.closed {
		depth, _ := m.closedDepth(&s, 0)
		return float32(math.Exp(-depth))
	}
	tr := float32(1)
	for t := float64(s.t0); ; {
		t += randomDepth(rng) / float64(m.bound)
		if !(t < float64(s.t1)) {
			return tr
		}
		tr *= 1 - m.extinction(&s, float32(t))/m.bound
		if tr < 0.1 {
			// Russian roulette, so that crossing a dense medium takes few steps.
			if !(tr > 0) || rng.float32() < 0.5 {
				return 0
			}
			tr *= 2
		}
	}
}

// collide draws the first collision along r within tMax among all media, or returns tMax and nil. Collisions in overlapping media are independent, so the nearest of one draw from each is distributed as in a medium with their summed extinction, and falls to each with its share of that sum.
func (s *mediaSet) collide(r Ray, tMax float32, rng *texelRNG) (float32, *medium) {
	var first *medium
	for i := range s.media {
		if t, ok := s.media[i].collide(r, tMax, rng); ok {
			tMax, first = t, &s.media[i]
		}
	}
	return tMax, first
}

// transmittance returns the share of light that passes all media along r within tMax.
func (s *mediaSet) transmittance(r Ray, tMax float32, rng *texelRNG) float32 {
	tr := float32(1)
	for i := range s.media {
		if tr *= s.media[i].transmittance(r, tMax, rng); tr == 0 {
			return 0
		}
	}
	return tr
}

// fire returns the radiance the fires along r add within tMax, unattenuated: the caller cuts the ray at a drawn collision, which attenuates it on average. It reads each fire at evenly spaced points that one random number shifts, an unbiased estimate however few they are.
func (s *mediaSet) fire(r Ray, tMax float32, rng *texelRNG) math3d.Vec3 {
	var out math3d.Vec3
	for i := range s.media {
		m := &s.media[i]
		if !m.vol.HasFire() {
			continue
		}
		span, ok := m.span(r, tMax)
		if !ok {
			continue
		}
		length := span.t1 - span.t0
		crossed := length * max(abs32(span.d.X)*m.voxels.X, abs32(span.d.Y)*m.voxels.Y, abs32(span.d.Z)*m.voxels.Z)
		steps := int(math3d.Clamp(crossed, 1, maxFireSteps))
		dt := length / float32(steps)
		u := rng.float32()
		var sum math3d.Vec3
		for k := range steps {
			sum = sum.Add(m.vol.Fire(span.at(span.t0 + (float32(k)+u)*dt)))
		}
		out = out.Add(sum.Scale(dt))
	}
	return out
}

// throughMedia returns light c after it has crossed the scene's volumes along r within tMax.
func (rt *rayTracer) throughMedia(c math3d.Vec3, r Ray, tMax float32, rng *texelRNG) math3d.Vec3 {
	if rt.media == nil {
		return c
	}
	return c.Scale(rt.media.transmittance(r, tMax, rng))
}

// phase returns the Henyey-Greenstein phase function for light going from direction in to direction out, both unit directions of travel along the path. It integrates to 1 over the sphere, so it is also the density sampleHenyeyGreenstein draws out with.
func (m *medium) phase(in, out math3d.Vec3) float32 {
	return render3d.FogVolumePhaseHG(in.Dot(out), m.g) / (4 * math.Pi)
}

// mediumLayer is the light-linking layer of the particles of every volume, the default one, or 0 without links (see lightLinks.layer).
func (rt *rayTracer) mediumLayer() uint32 {
	if rt.links == nil {
		return 0
	}
	return render3d.EffectiveLayer(0)
}

// scatterInMedium continues a path that traveled along r and met a particle of m at ctx.pos, on ctx.layer, having scattered in media bounces times before. It adds the medium's glow and the light of the lights and emissive surfaces the particle scatters along the path, and returns the ray the path goes on with and its density. It reports false when the path ends. With directOnly set it ends here, after gathering the sky along one direction, as a surface does.
func (rt *rayTracer) scatterInMedium(m *medium, r Ray, bounces int, directOnly bool, throughput *math3d.Vec3, add func(math3d.Vec3), rng *texelRNG, shadows *rayQuery, ctx *lightTreeContext) (Ray, float32, bool) {
	if m.emission != (math3d.Vec3{}) {
		add(m.emission)
	}
	if bounces >= rt.media.bounces {
		return Ray{}, 0, false
	}
	*throughput = mulVec3(*throughput, m.albedo)
	brightest := max(throughput.X, throughput.Y, throughput.Z)
	if rt.guide != nil {
		// A guided bounce leaves a small throughput toward the light it favors; judge the path as pathGuide.spent does.
		brightest *= rt.guide.lift
	}
	if brightest < 1e-4 {
		return Ray{}, 0, false
	}
	pos := ctx.pos
	eval := func(dir math3d.Vec3) (math3d.Vec3, float32) {
		p := m.phase(r.Dir, dir)
		return math3d.Vec3{X: p, Y: p, Z: p}, p
	}
	leave := func(dir math3d.Vec3) Ray { return Ray{Origin: pos, Dir: dir} }
	add(rt.scatterLight(*ctx, eval, leave, !directOnly, rng, shadows))
	if rt.environment != nil {
		blocked := func(r Ray) bool { return rt.skyBlocked(r, scenemodel.RayDiffuse, directOnly, shadows) }
		add(rt.environmentScatter(pos, eval, leave, blocked, rng))
	}
	if directOnly {
		if rt.sky.lightsSurfaces() {
			next := leave(sampleHenyeyGreenstein(r.Dir, m.g, rng.float32(), rng.float32()))
			if !shadows.hidesSky(rt.bvh, next, true, next.Dir) {
				add(rt.throughMedia(rt.sky.eval(next.Dir).Scale(rt.environment.weight(pos, next.Dir, m.phase(r.Dir, next.Dir))), next, float32(math.Inf(1)), rng))
			}
		}
		return Ray{}, 0, false
	}
	if bounces >= volumeRouletteStart && brightest < 1 {
		survive := max(brightest, 0.05)
		if rng.float32() >= survive {
			return Ray{}, 0, false
		}
		*throughput = throughput.Scale(1 / survive)
	}
	next := leave(sampleHenyeyGreenstein(r.Dir, m.g, rng.float32(), rng.float32()))
	return next, m.phase(r.Dir, next.Dir), true
}
