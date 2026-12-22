package scenemodel

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// SetFloatingOrigin attaches an optional double-precision world3d.FloatingOrigin
// to r. When non-nil, terrain preparation evaluates TerrainLOD via
// TerrainLOD.UpdateWithOrigin in float64 world space and applies the rebased
// chunk transforms cleanly across arbitrarily large origin shifts without
// rebuilding cached terrain chunk meshes. Passing nil disables floating-origin
// terrain rebasing.
func (r *Renderer) SetFloatingOrigin(origin *world3d.FloatingOrigin) {
	if r == nil {
		return
	}
	r.floatingOrigin = origin
}

// FloatingOrigin returns the world3d.FloatingOrigin currently attached to r,
// or nil when none is configured.
func (r *Renderer) FloatingOrigin() *world3d.FloatingOrigin {
	if r == nil {
		return nil
	}
	return r.floatingOrigin
}

// ShiftOrigin updates r's world-space caches by delta (additive shift:
// newPos = oldPos + delta) after the rendered scene graph has been rebased by
// scene3d.Scene.ShiftOrigin(delta).
//
// Specifically, ShiftOrigin:
//   - records the cumulative scene-node shift so TerrainLOD.UpdateWithOrigin
//     does not double-shift terrain nodes whose scene3d.Node moved with the
//     scene graph,
//   - shifts active FoliageInteractor positions,
//   - shifts baked LightProbeGrid world-space bounds on r.built,
//   - shifts simulated Cloth SoftWorlds and refreshes their worldToLocal
//     matrices, and
//   - marks projected decals for refresh.
//
// Zero or non-finite deltas are ignored without modifying r.
func (r *Renderer) ShiftOrigin(delta math3d.Vec3) {
	if r == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}

	r.floatingOriginShift.X += float64(delta.X)
	r.floatingOriginShift.Y += float64(delta.Y)
	r.floatingOriginShift.Z += float64(delta.Z)

	for i := range r.foliageInteractors {
		r.foliageInteractors[i].Position = r.foliageInteractors[i].Position.Add(delta)
		r.foliageInteractors[i].EndPosition = r.foliageInteractors[i].EndPosition.Add(delta)
	}

	if r.built != nil {
		r.built.shiftOriginCaches(delta)
	}

	r.decalProjected = false
}

// RebaseOrigin coordinates a floating-origin shift across scene (when non-nil)
// and r in one call, shifting scene's nodes and BVH via scene.ShiftOrigin(delta)
// and updating r's world-space caches and terrain origin bookkeeping via
// r.ShiftOrigin(delta). Zero or non-finite deltas are ignored.
func (r *Renderer) RebaseOrigin(scene *scene3d.Scene, delta math3d.Vec3) {
	if delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	if scene != nil {
		scene.ShiftOrigin(delta)
	}
	if r != nil {
		r.ShiftOrigin(delta)
	}
}

// shiftOriginCaches shifts world-space caches on b that are not derived
// directly from scene3d.Node.WorldMatrix() (baked LightProbeGrid bounds and
// XPBD Cloth SoftWorlds).
func (b *Built) shiftOriginCaches(delta math3d.Vec3) {
	if b == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	for _, lpg := range b.LightProbeGrids {
		if lpg == nil || lpg.Grid == nil {
			continue
		}
		lpg.Grid.Bounds.Min = lpg.Grid.Bounds.Min.Add(delta)
		lpg.Grid.Bounds.Max = lpg.Grid.Bounds.Max.Add(delta)
	}

	if len(b.ClothList) > 0 {
		pDelta := physics3d.Vec3{X: delta.X, Y: delta.Y, Z: delta.Z}
		shiftedSoftWorlds := make(map[*physics3d.SoftWorld]struct{}, len(b.ClothList))
		shiftedGroups := make(map[*clothGroup]struct{}, len(b.ClothList))
		for _, c := range b.ClothList {
			if c == nil {
				continue
			}
			if c.SoftWorld != nil {
				if _, done := shiftedSoftWorlds[c.SoftWorld]; !done {
					c.SoftWorld.ShiftOrigin(pDelta)
					shiftedSoftWorlds[c.SoftWorld] = struct{}{}
				}
			}
			if c.group != nil {
				if _, done := shiftedGroups[c.group]; !done {
					for i := range c.group.members[0].restParticles {
						rp := &c.group.members[0].restParticles[i]
						rp.Pos = rp.Pos.Add(pDelta)
						rp.PrevPos = rp.PrevPos.Add(pDelta)
					}
					shiftedGroups[c.group] = struct{}{}
				}
			} else {
				for i := range c.restParticles {
					rp := &c.restParticles[i]
					rp.Pos = rp.Pos.Add(pDelta)
					rp.PrevPos = rp.PrevPos.Add(pDelta)
				}
			}
			if c.Node != nil {
				if inv, ok := c.Node.WorldMatrix().Inverse(); ok && mat4Finite(inv) {
					c.worldToLocal = inv
				}
			}
		}
	}
}

// evalTerrainFrame computes the effective local-space model matrix, heightmap-
// space foliage camera/frustum, and visible LOD chunks for t against cam.
//
// When r.floatingOrigin is non-nil, LOD selection and frustum culling run via
// TerrainLOD.UpdateWithOrigin in double-precision world space and the returned
// effectiveModel incorporates the rebased chunk transform while accounting for
// any scene-node shift recorded by ShiftOrigin so terrain nodes are never
// double-shifted.
func (r *Renderer) evalTerrainFrame(t *Terrain, cam *scene3d.Camera) (effectiveModel math3d.Mat4, foliageCamPos math3d.Vec3, foliageFrustum math3d.Frustum, chunks []world3d.TerrainLODChunk, ok bool) {
	worldMat := t.Node.WorldMatrix()
	if !mat4Finite(worldMat) {
		return math3d.Mat4{}, math3d.Vec3{}, math3d.Frustum{}, nil, false
	}

	fo := r.floatingOrigin
	if fo == nil {
		localCamPos := cam.Pos
		if worldMat != math3d.Mat4Identity() {
			inv, invOK := worldMat.Inverse()
			if !invOK || !mat4Finite(inv) {
				return math3d.Mat4{}, math3d.Vec3{}, math3d.Frustum{}, nil, false
			}
			localCamPos = inv.TransformPoint(cam.Pos)
		}
		localFrustum := math3d.FrustumFromMat4(cam.ViewProj().Mul(worldMat))
		chunks = t.LOD.Update(localCamPos, &localFrustum)
		chunkTransform := terrainChunkTransform(t, chunks, nil)
		effectiveModel = worldMat
		if chunkTransform != math3d.Mat4Identity() {
			effectiveModel = worldMat.Mul(chunkTransform)
			if !mat4Finite(effectiveModel) {
				return math3d.Mat4{}, math3d.Vec3{}, math3d.Frustum{}, nil, false
			}
			if invChunk, invOK := chunkTransform.Inverse(); invOK && mat4Finite(invChunk) {
				localCamPos = invChunk.TransformPoint(localCamPos)
				localFrustum = math3d.FrustumFromMat4(cam.ViewProj().Mul(effectiveModel))
			}
		}
		return effectiveModel, localCamPos, localFrustum, chunks, true
	}

	// Recover the terrain node's unshifted base transform by removing the
	// cumulative scene shift applied to scene nodes so TerrainLOD.UpdateWithOrigin
	// applies fo.Origin in float64 exactly once.
	baseT := world3d.WorldPos64{
		X: float64(worldMat[12]) - r.floatingOriginShift.X,
		Y: float64(worldMat[13]) - r.floatingOriginShift.Y,
		Z: float64(worldMat[14]) - r.floatingOriginShift.Z,
	}
	baseLinear := worldMat
	baseLinear[12], baseLinear[13], baseLinear[14] = 0, 0, 0

	var (
		lodCamPos  math3d.Vec3
		lodFrustum math3d.Frustum
		effOrigin  world3d.FloatingOrigin
	)
	if baseLinear == math3d.Mat4Identity() {
		lodCamPos = cam.Pos
		lodFrustum = math3d.FrustumFromMat4(cam.ViewProj())
		effOrigin = world3d.FloatingOrigin{
			Origin:    fo.Origin.Sub(baseT),
			Threshold: fo.Threshold,
		}
	} else {
		invLin, invOK := baseLinear.Inverse()
		if !invOK || !mat4Finite(invLin) {
			return math3d.Mat4{}, math3d.Vec3{}, math3d.Frustum{}, nil, false
		}
		lodCamPos = invLin.TransformDir(cam.Pos)
		lodFrustum = math3d.FrustumFromMat4(cam.ViewProj().Mul(baseLinear))
		diff := fo.Origin.Sub(baseT)
		effOrigin = world3d.FloatingOrigin{
			Origin: world3d.WorldPos64{
				X: float64(invLin[0])*diff.X + float64(invLin[4])*diff.Y + float64(invLin[8])*diff.Z,
				Y: float64(invLin[1])*diff.X + float64(invLin[5])*diff.Y + float64(invLin[9])*diff.Z,
				Z: float64(invLin[2])*diff.X + float64(invLin[6])*diff.Y + float64(invLin[10])*diff.Z,
			},
			Threshold: fo.Threshold,
		}
	}

	chunks = t.LOD.UpdateWithOrigin(lodCamPos, &lodFrustum, &effOrigin)
	chunkTransform := terrainChunkTransform(t, chunks, &effOrigin)
	effectiveModel = baseLinear.Mul(chunkTransform)
	if !mat4Finite(effectiveModel) {
		return math3d.Mat4{}, math3d.Vec3{}, math3d.Frustum{}, nil, false
	}

	foliageCamPos = cam.Pos
	if effectiveModel != math3d.Mat4Identity() {
		invEff, invOK := effectiveModel.Inverse()
		if !invOK || !mat4Finite(invEff) {
			return math3d.Mat4{}, math3d.Vec3{}, math3d.Frustum{}, nil, false
		}
		foliageCamPos = invEff.TransformPoint(cam.Pos)
	}
	foliageFrustum = math3d.FrustumFromMat4(cam.ViewProj().Mul(effectiveModel))
	return effectiveModel, foliageCamPos, foliageFrustum, chunks, true
}

func terrainChunkTransform(t *Terrain, chunks []world3d.TerrainLODChunk, origin *world3d.FloatingOrigin) math3d.Mat4 {
	if len(chunks) > 0 {
		return chunks[0].Transform
	}
	if t == nil || t.LOD == nil || t.Heightmap == nil {
		return math3d.Mat4Identity()
	}
	worldOrigin := t.LOD.WorldOrigin()
	var originPos world3d.WorldPos64
	if origin != nil {
		originPos = origin.Origin
	}
	shift := math3d.Vec3{
		X: float32(worldOrigin.X-originPos.X) - t.Heightmap.Origin.X,
		Y: float32(worldOrigin.Y-originPos.Y) - t.Heightmap.Origin.Y,
		Z: float32(worldOrigin.Z-originPos.Z) - t.Heightmap.Origin.Z,
	}
	if shift == (math3d.Vec3{}) {
		return math3d.Mat4Identity()
	}
	return math3d.Translate(shift)
}
