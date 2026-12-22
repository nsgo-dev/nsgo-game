package render3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// FogVolumeMedium is a [FogVolume] prepared for renderers that trace light through it: the same shapes, height falloff, edge fade, density grid and fire ramp [FogVolume.EvaluateRay] integrates, as an extinction coefficient and an emission at each point. Points are in the volume's normalized space, where every shape fits [-1, 1]^3; [FogVolumeMedium.Clip] takes a world-space ray there. Build one with [FogVolume.Medium].
type FogVolumeMedium struct {
	volume      FogVolume
	invModel    math3d.Mat4
	heightScale float32
	max         float32
	fire        bool
}

// Medium validates v and prepares it for tracing. A density volume needs its CPU Grid, which the medium keeps reading.
func (v FogVolume) Medium() (FogVolumeMedium, error) {
	if err := v.Validate(); err != nil {
		return FogVolumeMedium{}, err
	}
	_, inv, heightScale, ok := fogVolumeNormalizedModel(v.Transform)
	if !ok {
		return FogVolumeMedium{}, fmt.Errorf("%w: fog volume transform is not invertible", ErrInvalidFog)
	}
	m := FogVolumeMedium{volume: v, invModel: inv, heightScale: heightScale, max: v.Density}
	if dv := v.DensityVolume; dv != nil {
		if dv.Grid == nil {
			return FogVolumeMedium{}, fmt.Errorf("%w: tracing a density fog volume requires its Grid", ErrInvalidFog)
		}
		// Interpolation never exceeds the largest voxel.
		var densest, hottest float32
		n := dv.Grid.NX * dv.Grid.NY * dv.Grid.NZ
		for _, d := range dv.Grid.Density[:n] {
			if finite(d) {
				densest = max(densest, d)
			}
		}
		for _, t := range dv.Grid.Temperature {
			if finite(t) {
				hottest = max(hottest, t)
			}
		}
		m.max = v.Density * densest
		m.fire = dv.Fire != nil && hottest > dv.Fire.Ignition
	}
	return m, nil
}

// Clip returns the world-space ray origin + dir*t in normalized space, as o + d*t with the same t, and the interval [tEnter, tExit] over which it is inside the volume; tEnter is negative when origin is inside. dir must have unit length for t to be in world units.
func (m *FogVolumeMedium) Clip(origin, dir math3d.Vec3) (o, d math3d.Vec3, tEnter, tExit float32, hit bool) {
	o, d = fogVolumeLocalRay(m.invModel, origin, dir)
	shape := m.volume.Shape
	if m.volume.DensityVolume != nil {
		shape = FogBox
	}
	tEnter, tExit, hit = fogVolumeIntersectLocal(shape, o, d)
	return o, d, tEnter, tExit, hit
}

// Extinction returns the extinction coefficient in inverse world units at normalized point q inside the volume.
func (m *FogVolumeMedium) Extinction(q math3d.Vec3) float32 {
	v := &m.volume
	if v.DensityVolume != nil {
		density, _, _ := v.DensityVolume.Grid.sampleTrilinear(q.X*0.5+0.5, q.Y*0.5+0.5, q.Z*0.5+0.5)
		return v.Density * density
	}
	sigma := v.Density
	if v.HeightFalloff > 0 {
		h := (fogClamp(q.Y, -1, 1) + 1) * 0.5 * m.heightScale
		sigma *= float32(math.Exp(float64(-v.HeightFalloff * h)))
	}
	if v.EdgeFade > 0 {
		sigma *= fogVolumeSmoothstep(0, v.EdgeFade, fogVolumeSurfaceDist(v.Shape, q))
	}
	return sigma
}

// MaxExtinction returns an upper bound of [FogVolumeMedium.Extinction] over the volume.
func (m *FogVolumeMedium) MaxExtinction() float32 { return m.max }

// HeightDecay returns the rate at which extinction falls exponentially per unit of normalized height, and whether that, or a rate of 0, is the only way it varies, so that its integral along a ray has a closed form.
func (m *FogVolumeMedium) HeightDecay() (rate float32, exponential bool) {
	if m.volume.DensityVolume != nil || m.volume.EdgeFade > 0 {
		return 0, false
	}
	return m.volume.HeightFalloff * 0.5 * m.heightScale, true
}

// HasFire reports whether any part of the volume is hot enough to burn.
func (m *FogVolumeMedium) HasFire() bool { return m.fire }

// Fire returns the linear RGB radiance the fire ramp emits per world unit at normalized point q, whatever the smoke's density there.
func (m *FogVolumeMedium) Fire(q math3d.Vec3) math3d.Vec3 {
	if !m.fire {
		return math3d.Vec3{}
	}
	_, temperature, _ := m.volume.DensityVolume.Grid.sampleTrilinear(q.X*0.5+0.5, q.Y*0.5+0.5, q.Z*0.5+0.5)
	return m.volume.DensityVolume.Fire.evaluateEmission(temperature)
}
