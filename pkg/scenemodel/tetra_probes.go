package scenemodel

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TetrahedralProbeEntry pairs a runtime [*render3d.TetrahedralProbeVolume] with priority and intensity
// scaling for multi-volume dynamic-object diffuse GI sampling in a scene.
type TetrahedralProbeEntry struct {
	// Name optionally identifies the probe volume (for debugging or editor tooling).
	Name string
	// Volume holds the Delaunay tetrahedral light probe volume.
	Volume *render3d.TetrahedralProbeVolume
	// Intensity scales sampled SH irradiance; 0 defaults to 1.0 (use Disabled to turn off).
	Intensity float32
	// Priority breaks ties when multiple volumes contain the queried position (higher wins).
	Priority int
	// Disabled excludes this volume from sampling without removing it.
	Disabled bool
}

// EffectiveIntensity returns e's non-negative irradiance multiplier, defaulting 0 to 1.
func (e TetrahedralProbeEntry) EffectiveIntensity() float32 {
	if e.Disabled || math.IsNaN(float64(e.Intensity)) || math.IsInf(float64(e.Intensity), 0) || e.Intensity < 0 {
		return 0
	}
	if e.Intensity == 0 {
		return 1
	}
	return e.Intensity
}

// TetrahedralProbeSet manages one or more irregular [*render3d.TetrahedralProbeVolume]s for runtime
// dynamic-object GI sampling alongside [Built.SampleLightProbes].
type TetrahedralProbeSet struct {
	Volumes []TetrahedralProbeEntry
}

// Add appends a tetrahedral probe volume entry to s.
func (s *TetrahedralProbeSet) Add(entries ...TetrahedralProbeEntry) {
	s.Volumes = append(s.Volumes, entries...)
}

func tetraFiniteVec3(v math3d.Vec3) bool {
	return !math.IsNaN(float64(v.X)) && !math.IsInf(float64(v.X), 0) &&
		!math.IsNaN(float64(v.Y)) && !math.IsInf(float64(v.Y), 0) &&
		!math.IsNaN(float64(v.Z)) && !math.IsInf(float64(v.Z), 0)
}

// SampleSH selects the best active tetrahedral probe volume at worldPos (preferring interior matches
// with highest Priority, then smallest bounding volume; otherwise the closest volume's exterior
// projection) and returns its normal-biased L2 [render3d.IrradianceSH] scaled by Intensity.
// Returns (zero, false) when s is empty, has no active volumes, or worldPos is non-finite.
func (s *TetrahedralProbeSet) SampleSH(worldPos, normal math3d.Vec3) (render3d.IrradianceSH, bool) {
	if s == nil || len(s.Volumes) == 0 || !tetraFiniteVec3(worldPos) {
		return render3d.IrradianceSH{}, false
	}
	var (
		bestInside  *TetrahedralProbeEntry
		bestInQ     render3d.TetraQueryResult
		bestPrio    int
		bestVol     = float64(math.Inf(1))
		bestOutside *TetrahedralProbeEntry
		bestOutQ    render3d.TetraQueryResult
		bestDistSq  = float64(math.Inf(1))
	)
	for i := range s.Volumes {
		e := &s.Volumes[i]
		if e.Disabled || e.Volume == nil || len(e.Volume.Probes) == 0 {
			continue
		}
		q := e.Volume.Query(worldPos)
		if q.Indices[0] < 0 {
			continue
		}
		if !q.Exterior {
			sz := e.Volume.Bounds.Size()
			vol := float64(sz.X) * float64(sz.Y) * float64(sz.Z)
			if bestInside == nil || e.Priority > bestPrio || (e.Priority == bestPrio && vol < bestVol) {
				bestInside = e
				bestInQ = q
				bestPrio = e.Priority
				bestVol = vol
			}
			continue
		}
		if bestInside != nil {
			continue
		}
		b := e.Volume.Bounds
		dx := float64(worldPos.X) - float64(math3d.Clamp(worldPos.X, b.Min.X, b.Max.X))
		dy := float64(worldPos.Y) - float64(math3d.Clamp(worldPos.Y, b.Min.Y, b.Max.Y))
		dz := float64(worldPos.Z) - float64(math3d.Clamp(worldPos.Z, b.Min.Z, b.Max.Z))
		d2 := dx*dx + dy*dy + dz*dz
		if bestOutside == nil || d2 < bestDistSq {
			bestOutside = e
			bestOutQ = q
			bestDistSq = d2
		}
	}
	if bestInside != nil {
		sh := bestInside.Volume.SampleSHFromQuery(bestInQ, worldPos, normal).Scale(bestInside.EffectiveIntensity())
		return sh, true
	}
	if bestOutside != nil {
		sh := bestOutside.Volume.SampleSHFromQuery(bestOutQ, worldPos, normal).Scale(bestOutside.EffectiveIntensity())
		return sh, true
	}
	return render3d.IrradianceSH{}, false
}

// SampleDynamicObjectLightProbes samples diffuse L2 SH irradiance for a dynamic object at (worldPos, normal),
// preferring irregular tetrahedral probe volumes in tetraSet when available and falling back to
// built.SampleLightProbes (regular LightProbeGrid) otherwise.
func SampleDynamicObjectLightProbes(built *Built, tetraSet *TetrahedralProbeSet, worldPos, normal math3d.Vec3) (render3d.IrradianceSH, bool) {
	if sh, ok := tetraSet.SampleSH(worldPos, normal); ok {
		return sh, true
	}
	if built != nil {
		return built.SampleLightProbes(worldPos)
	}
	return render3d.IrradianceSH{}, false
}

// UpdateProbeIBLForDynamicObject samples reflection probes and tetrahedral (or fallback grid) light probes
// at (worldPos, normal) and uploads the blended state into buf.
func UpdateProbeIBLForDynamicObject(
	buf *render3d.GPUProbeIBLBuffer,
	dev *gpu.Device,
	built *Built,
	tetraSet *TetrahedralProbeSet,
	reflections *render3d.ReflectionProbeSet,
	sky *render3d.GPUCubemap,
	worldPos, normal math3d.Vec3,
	intensity float32,
) error {
	blend := reflections.SelectReflectionProbes(worldPos)
	sh, _ := SampleDynamicObjectLightProbes(built, tetraSet, worldPos, normal)
	return buf.UpdateBlend(dev, sh, blend, sky, intensity)
}
