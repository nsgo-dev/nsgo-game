// Package acoustics3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package acoustics3d adapts pkg/physics3d worlds to pkg/sound's engine-agnostic AcousticOccluder
// interface so 3D audio occlusion, obstruction, portal routing, and ray-driven early reflections
// query rigid bodies, triangle meshes, heightfields, and voxel colliders directly.
package acoustics3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// Physics3DOccluder adapts a *physics3d.World to sound.AcousticOccluder using
// physics3d.World.RaycastLayer across rigid bodies, triangle meshes, heightfields, and
// voxel colliders (automatically skipping trigger sensor volumes).
type Physics3DOccluder struct {
	world          *physics3d.World
	layerMask      physics3d.LayerMask
	materialLookup func(physics3d.RaycastHit) sound.AcousticMaterial
}

// NewPhysics3DOccluder creates a sound.AcousticOccluder backed by world and layerMask (0 defaults
// to physics3d.LayerAll). Optional materialLookup maps each struck physics3d.RaycastHit to its
// sound.AcousticMaterial; when nil or returning the zero AcousticMaterial,
// sound.DefaultAcousticMaterial is used.
func NewPhysics3DOccluder(world *physics3d.World, layerMask physics3d.LayerMask, materialLookup func(physics3d.RaycastHit) sound.AcousticMaterial) *Physics3DOccluder {
	if layerMask == 0 {
		layerMask = physics3d.LayerAll
	}
	return &Physics3DOccluder{
		world:          world,
		layerMask:      layerMask,
		materialLookup: materialLookup,
	}
}

type colliderKey struct {
	bodyID int
	child  int
	triID  int
	hfID   int
	voxID  int
}

func colliderKeyForHit(h physics3d.RaycastHit) colliderKey {
	k := colliderKey{child: h.ChildIndex}
	if h.Body != nil {
		k.bodyID = h.Body.ID
	}
	if h.TriMesh != nil {
		k.triID = h.TriMesh.ID
	}
	if h.Heightfield != nil {
		k.hfID = h.Heightfield.ID
	}
	if h.Voxel != nil {
		k.voxID = h.Voxel.ID
	}
	return k
}

func finite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func finiteVec3(v sound.Vec3) bool {
	return finite32(v.X) && finite32(v.Y) && finite32(v.Z)
}

func sanitizeMaterial(m sound.AcousticMaterial) sound.AcousticMaterial {
	if !finite32(m.Transmission) {
		m.Transmission = 0
	} else {
		m.Transmission = min(max(m.Transmission, 0), 1)
	}
	if !finite32(m.Absorption) {
		m.Absorption = sound.DefaultEarlyReflectionAbsorption
	} else {
		m.Absorption = min(max(m.Absorption, 0), 1)
	}
	if !finite32(m.LowPassHz) || m.LowPassHz <= 0 {
		m.LowPassHz = 0
	}
	return m
}

// TraceOcclusion traces the 3D segment from->to against solid colliders matching layerMask,
// measuring first-hit fraction, wall count, cumulative wall thickness (via reverse exit raycast),
// and combined AcousticMaterial. Trigger bodies (Body.IsTrigger) are ignored.
func (o *Physics3DOccluder) TraceOcclusion(from, to sound.Vec3) sound.OcclusionHit {
	if o == nil || o.world == nil || !finiteVec3(from) || !finiteVec3(to) {
		return sound.OcclusionHit{HitFraction: 1}
	}
	dx := float64(to.X) - float64(from.X)
	dy := float64(to.Y) - float64(from.Y)
	dz := float64(to.Z) - float64(from.Z)
	segLen := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if math.IsNaN(segLen) || math.IsInf(segLen, 0) || !(segLen > 1e-6) {
		return sound.OcclusionHit{HitFraction: 1}
	}

	pFrom := physics3d.Vec3{X: from.X, Y: from.Y, Z: from.Z}
	pTo := physics3d.Vec3{X: to.X, Y: to.Y, Z: to.Z}
	fwdHits := o.world.RaycastLayer(pFrom, pTo, o.layerMask)
	if len(fwdHits) == 0 {
		return sound.OcclusionHit{HitFraction: 1}
	}

	// Filter out trigger volumes and deduplicate colliders.
	solid := make([]physics3d.RaycastHit, 0, len(fwdHits))
	seen := make(map[colliderKey]struct{}, len(fwdHits))
	for _, h := range fwdHits {
		if h.Body != nil && h.Body.IsTrigger {
			continue
		}
		k := colliderKeyForHit(h)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		solid = append(solid, h)
	}
	if len(solid) == 0 {
		return sound.OcclusionHit{HitFraction: 1}
	}

	// Cast reverse segment to measure solid exit distances and per-collider wall thickness.
	exitDistFromStart := make(map[colliderKey]float64, len(solid))
	revHits := o.world.RaycastLayer(pTo, pFrom, o.layerMask)
	for _, rh := range revHits {
		if rh.Body != nil && rh.Body.IsTrigger {
			continue
		}
		k := colliderKeyForHit(rh)
		if _, tracked := seen[k]; !tracked {
			continue
		}
		dFromStart := segLen - float64(rh.Distance)
		if prev, ok := exitDistFromStart[k]; !ok || dFromStart > prev {
			exitDistFromStart[k] = dFromStart
		}
	}

	first := solid[0]
	var (
		totalThickness float64
		combinedTrans  = 1.0
		minCutoffHz    = float64(0)
		firstMat       sound.AcousticMaterial
	)
	for i, h := range solid {
		k := colliderKeyForHit(h)
		if exitD, ok := exitDistFromStart[k]; ok {
			thick := exitD - float64(h.Distance)
			if thick > 0 && !math.IsNaN(thick) && !math.IsInf(thick, 0) {
				totalThickness += thick
			}
		}
		var mat sound.AcousticMaterial
		if o.materialLookup != nil {
			mat = o.materialLookup(h)
		}
		if mat == (sound.AcousticMaterial{}) {
			mat = sound.DefaultAcousticMaterial()
		} else {
			mat = sanitizeMaterial(mat)
		}
		if i == 0 {
			firstMat = mat
		}
		combinedTrans *= float64(mat.Transmission)
		if mat.LowPassHz > 0 {
			if minCutoffHz == 0 || float64(mat.LowPassHz) < minCutoffHz {
				minCutoffHz = float64(mat.LowPassHz)
			}
		}
	}

	// Normalize combined material so AcousticEngine's wall-count power reproduces the product of
	// heterogeneous materials when multiple distinct walls are crossed.
	effMat := firstMat
	if len(solid) > 1 {
		if combinedTrans > 0 {
			effMat.Transmission = float32(math.Pow(combinedTrans, 1.0/float64(len(solid))))
		} else {
			effMat.Transmission = 0
		}
		effMat.LowPassHz = float32(minCutoffHz)
	}

	frac := float64(first.T)
	if math.IsNaN(frac) || frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	return sound.OcclusionHit{
		Hit:         true,
		HitFraction: float32(frac),
		Distance:    first.Distance,
		Point:       sound.Vec3{X: first.Point.X, Y: first.Point.Y, Z: first.Point.Z},
		Normal:      sound.Vec3{X: first.Normal.X, Y: first.Normal.Y, Z: first.Normal.Z},
		WallCount:   len(solid),
		Thickness:   float32(totalThickness),
		Material:    effMat,
	}
}
