package scenemodel

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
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
//   - shifts simulated Cloth SoftWorlds, their Built-owned static collision
//     worlds, and refreshes their worldToLocal matrices, and
//   - marks projected decals for refresh.
//
// Local-space 3D particle emitters (particles.SpaceLocal) follow their shifted
// scene3d.Node automatically; world-space emitters (particles.SpaceWorld) keep
// live particle positions in world space and are caller-managed across rebases.
//
// Zero or non-finite deltas are ignored without modifying r.
func (r *Renderer) ShiftOrigin(delta math3d.Vec3) {
	if r == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}

	r.floatingOriginShift.X += float64(delta.X)
	r.floatingOriginShift.Y += float64(delta.Y)
	r.floatingOriginShift.Z += float64(delta.Z)

	for i := range r.terrains {
		gt := &r.terrains[i]
		if !gt.basePosInit {
			continue
		}
		expected := gt.lastNodePos.Add(delta)
		tol := vec3ShiftTol(gt.lastNodePos, expected)
		if gt.src != nil && gt.src.Node != nil {
			wm := gt.src.Node.WorldMatrix()
			if mat4Finite(wm) {
				curPos := math3d.Vec3{X: wm[12], Y: wm[13], Z: wm[14]}
				if curPos != gt.lastNodePos && vec3WithinTol(curPos, expected, tol+gt.pendingShiftTol) {
					gt.lastNodePos = curPos
					gt.pendingShiftTol = 0
					continue
				}
			}
		}
		gt.lastNodePos = expected
		gt.pendingShiftTol += tol
	}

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
	if len(b.LightProbeGrids) > 0 {
		seenGrids := make(map[*render3d.LightProbeGrid]struct{}, len(b.LightProbeGrids))
		for _, lpg := range b.LightProbeGrids {
			if lpg == nil || lpg.Grid == nil {
				continue
			}
			if _, done := seenGrids[lpg.Grid]; done {
				continue
			}
			seenGrids[lpg.Grid] = struct{}{}
			lpg.Grid.Bounds.Min = lpg.Grid.Bounds.Min.Add(delta)
			lpg.Grid.Bounds.Max = lpg.Grid.Bounds.Max.Add(delta)
		}
	}

	if len(b.ClothList) > 0 {
		pDelta := physics3d.Vec3{X: delta.X, Y: delta.Y, Z: delta.Z}
		shiftedSoftWorlds := make(map[*physics3d.SoftWorld]struct{}, len(b.ClothList))
		shiftedStaticWorlds := make(map[*physics3d.World]struct{}, 1)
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
				if c.ownedStaticWorld != nil && c.SoftWorld.World == c.ownedStaticWorld {
					if _, done := shiftedStaticWorlds[c.ownedStaticWorld]; !done {
						c.ownedStaticWorld.ShiftOrigin(pDelta)
						shiftedStaticWorlds[c.ownedStaticWorld] = struct{}{}
					}
				}
			}
			if c.group != nil {
				if len(c.group.members) > 0 {
					if _, done := shiftedGroups[c.group]; !done {
						for i := range c.group.members[0].restParticles {
							rp := &c.group.members[0].restParticles[i]
							rp.Pos = rp.Pos.Add(pDelta)
							rp.PrevPos = rp.PrevPos.Add(pDelta)
						}
						shiftedGroups[c.group] = struct{}{}
					}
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
			if c.mesh != nil {
				for _, pose := range []clothPose{c.mesh.from, c.mesh.to} {
					for k := range pose.pos {
						pose.pos[k] = pose.pos[k].Add(delta)
					}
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
func (r *Renderer) evalTerrainFrame(gt *gpuTerrain, t *Terrain, cam *scene3d.Camera) (effectiveModel math3d.Mat4, foliageCamPos math3d.Vec3, foliageFrustum math3d.Frustum, chunks []world3d.TerrainLODChunk, ok bool) {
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
		chunkTransform := terrainChunkTransform(t, chunks)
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

	// Recover the terrain node's unshifted base translation in float64 without
	// accumulating float32 rounding error across repeated ShiftOrigin calls:
	// ShiftOrigin advances gt.lastNodePos with the same float32 addition as
	// scene3d.Scene.ShiftOrigin, so gt.basePos updates only on initial sight or
	// when the terrain node moves independently of ShiftOrigin.
	curNodePos := math3d.Vec3{X: worldMat[12], Y: worldMat[13], Z: worldMat[14]}
	var baseT world3d.WorldPos64
	if gt != nil {
		if !gt.basePosInit {
			gt.basePos = world3d.WorldPos64{
				X: float64(curNodePos.X) - r.floatingOriginShift.X,
				Y: float64(curNodePos.Y) - r.floatingOriginShift.Y,
				Z: float64(curNodePos.Z) - r.floatingOriginShift.Z,
			}
			gt.lastNodePos = curNodePos
			gt.pendingShiftTol = 0
			gt.basePosInit = true
		} else if curNodePos == gt.lastNodePos {
			gt.pendingShiftTol = 0
		} else if gt.pendingShiftTol > 0 && vec3WithinTol(curNodePos, gt.lastNodePos, gt.pendingShiftTol) {
			gt.lastNodePos = curNodePos
			gt.pendingShiftTol = 0
		} else {
			gt.basePos = world3d.WorldPos64{
				X: float64(curNodePos.X) - r.floatingOriginShift.X,
				Y: float64(curNodePos.Y) - r.floatingOriginShift.Y,
				Z: float64(curNodePos.Z) - r.floatingOriginShift.Z,
			}
			gt.lastNodePos = curNodePos
			gt.pendingShiftTol = 0
		}
		baseT = gt.basePos
	} else {
		baseT = world3d.WorldPos64{
			X: float64(curNodePos.X) - r.floatingOriginShift.X,
			Y: float64(curNodePos.Y) - r.floatingOriginShift.Y,
			Z: float64(curNodePos.Z) - r.floatingOriginShift.Z,
		}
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
	effectiveModel = terrainRebasedModel(t, baseLinear, baseT, fo.Origin)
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

// terrainEffectiveModel returns the effective local-space model matrix for t
// used to transform terrain bounds in worldBounds (e.g. directional shadow
// fitting). When a FloatingOrigin or explicit LOD WorldOrigin is active, this
// accounts for the rebased chunk transform rather than only raw t.Node.WorldMatrix().
func (r *Renderer) terrainEffectiveModel(t *Terrain) math3d.Mat4 {
	if t == nil || t.Node == nil {
		return math3d.Mat4Identity()
	}
	var gt *gpuTerrain
	for i := range r.terrains {
		if r.terrains[i].src == t {
			gt = &r.terrains[i]
			break
		}
	}
	worldMat := t.Node.WorldMatrix()
	if !mat4Finite(worldMat) {
		return math3d.Mat4Identity()
	}
	fo := r.floatingOrigin
	if fo == nil {
		chunkTransform := terrainChunkTransform(t, nil)
		if chunkTransform == math3d.Mat4Identity() {
			return worldMat
		}
		eff := worldMat.Mul(chunkTransform)
		if !mat4Finite(eff) {
			return worldMat
		}
		return eff
	}
	curNodePos := math3d.Vec3{X: worldMat[12], Y: worldMat[13], Z: worldMat[14]}
	var baseT world3d.WorldPos64
	if gt != nil && gt.basePosInit && (curNodePos == gt.lastNodePos || (gt.pendingShiftTol > 0 && vec3WithinTol(curNodePos, gt.lastNodePos, gt.pendingShiftTol))) {
		baseT = gt.basePos
	} else {
		baseT = world3d.WorldPos64{
			X: float64(curNodePos.X) - r.floatingOriginShift.X,
			Y: float64(curNodePos.Y) - r.floatingOriginShift.Y,
			Z: float64(curNodePos.Z) - r.floatingOriginShift.Z,
		}
	}
	baseLinear := worldMat
	baseLinear[12], baseLinear[13], baseLinear[14] = 0, 0, 0
	eff := terrainRebasedModel(t, baseLinear, baseT, fo.Origin)
	if !mat4Finite(eff) {
		return worldMat
	}
	return eff
}

// terrainRebasedModel computes baseLinear * Translate(worldOrigin - hm.Origin) + Translate(baseT - origin)
// in float64 before narrowing to float32, avoiding inv(baseLinear)*baseLinear round-trip drift
// for rotated or scaled terrain nodes under FloatingOrigin.
func terrainRebasedModel(t *Terrain, baseLinear math3d.Mat4, baseT, origin world3d.WorldPos64) math3d.Mat4 {
	var hmOff world3d.WorldPos64
	if t != nil && t.LOD != nil && t.Heightmap != nil {
		wo := t.LOD.WorldOrigin()
		hmOff = world3d.WorldPos64{
			X: wo.X - float64(t.Heightmap.Origin.X),
			Y: wo.Y - float64(t.Heightmap.Origin.Y),
			Z: wo.Z - float64(t.Heightmap.Origin.Z),
		}
	}
	delta := baseT.Sub(origin)
	eff := baseLinear
	eff[12] = float32(float64(baseLinear[0])*hmOff.X + float64(baseLinear[4])*hmOff.Y + float64(baseLinear[8])*hmOff.Z + delta.X)
	eff[13] = float32(float64(baseLinear[1])*hmOff.X + float64(baseLinear[5])*hmOff.Y + float64(baseLinear[9])*hmOff.Z + delta.Y)
	eff[14] = float32(float64(baseLinear[2])*hmOff.X + float64(baseLinear[6])*hmOff.Y + float64(baseLinear[10])*hmOff.Z + delta.Z)
	return eff
}

func terrainChunkTransform(t *Terrain, chunks []world3d.TerrainLODChunk) math3d.Mat4 {
	if len(chunks) > 0 {
		return chunks[0].Transform
	}
	if t == nil || t.LOD == nil || t.Heightmap == nil {
		return math3d.Mat4Identity()
	}
	worldOrigin := t.LOD.WorldOrigin()
	shift := math3d.Vec3{
		X: float32(worldOrigin.X) - t.Heightmap.Origin.X,
		Y: float32(worldOrigin.Y) - t.Heightmap.Origin.Y,
		Z: float32(worldOrigin.Z) - t.Heightmap.Origin.Z,
	}
	if shift == (math3d.Vec3{}) {
		return math3d.Mat4Identity()
	}
	return math3d.Translate(shift)
}

func vec3ShiftTol(a, b math3d.Vec3) float32 {
	maxAbs := float32(0)
	for _, v := range [6]float32{a.X, a.Y, a.Z, b.X, b.Y, b.Z} {
		if v < 0 {
			v = -v
		}
		if v > maxAbs {
			maxAbs = v
		}
	}
	tol := maxAbs * 1e-6
	if tol < 1e-4 {
		tol = 1e-4
	}
	return tol
}

func vec3WithinTol(a, b math3d.Vec3, tol float32) bool {
	dx := a.X - b.X
	dy := a.Y - b.Y
	dz := a.Z - b.Z
	return dx >= -tol && dx <= tol && dy >= -tol && dy <= tol && dz >= -tol && dz <= tol
}
