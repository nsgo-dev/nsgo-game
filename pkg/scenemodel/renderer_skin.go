package scenemodel

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// partSkinState is what Renderer keeps to pose one skinned part. The part owns its mesh slot (meshResKey.skinned), whose vertex buffers (sm.gpu, sm.colored, sm.outlineGPU and the normal map's sm.tangents when present) poseSkinnedPart rewrites with the skinned vertices whenever the joint matrices change, so every pass that draws the mesh, the shadow, SSR and vertex-colored passes included, draws the pose.
type partSkinState struct {
	// joints is the scratch the frame's joint matrices are computed into.
	joints []math3d.Mat4
	// posed holds the joint matrices pos, nrm and bounds were skinned with; valid reports whether they were.
	posed []math3d.Mat4
	valid bool
	// morphBase caches the part's morph targets over its Mesh (partMorphCached), so posing a morphed part every frame does not derive them again.
	morphBase morphBaseCache
	// pos and nrm are the skinned positions and normals in the drawable node's space (or world space when Skin.WorldSpace is true), and bounds their box.
	pos, nrm []math3d.Vec3
	bounds   math3d.AABB
	// tan holds the skinned tangents when the part's mesh has one per position (a normal-mapped part), empty otherwise.
	tan []math3d.Vec4
	// mirrored reports that the joint matrices pos was skinned with mirror most of the part's skin weight (jointsMirror), and jointWeight holds that weight per joint, summed once from the part's PartSkin.
	mirrored    bool
	jointWeight []float32
	// lastNodeWorld tracks d.Node.WorldMatrix() at the last node-bounds sync for WorldSpace skins.
	lastNodeWorld  math3d.Mat4
	nodeWorldValid bool
	// written is the uncolored mesh the skinned vertices were last written to; dirty reports that the pose changed since.
	written *render3d.GPUMesh
	dirty   bool
	// coloredWritten is the vertex-colored mesh the skinned vertices were last written to; coloredDirty reports that the pose changed since.
	coloredWritten *render3d.GPUColoredMesh
	coloredDirty   bool
	// outlineWritten tracks the smoothed outline mesh last updated for this skinned part; outlineDirty reports that the pose changed since.
	outlineWritten *render3d.GPUMesh
	outlineDirty   bool
	// tangentsWritten is the tangent buffer the skinned tangents were last written to; tangentsDirty reports that the pose changed since.
	tangentsWritten *gpu.Buffer
	tangentsDirty   bool
	// morphGen, morphPos and morphNrm hold the CPU-blended morph vertices before skinning when a skinned part also has morph targets, and morphTan the tangents generated for them when the part is normal-mapped.
	morphGen uint64
	morphPos []math3d.Vec3
	morphNrm []math3d.Vec3
	morphTan []math3d.Vec4
	// verts, coloredVerts, outlineVerts and tanVerts are the scratch the vertex data of the uncolored, vertex-colored, outline and tangent buffers is encoded into, apart so that a worker can encode all of them before the render goroutine writes them.
	verts, coloredVerts, outlineVerts, tanVerts []byte
	// writes are the buffers the encoded vertex data goes to (skinWrites), and encoded reports that a worker encoded them this frame, so the render goroutine only writes them.
	writes  skinWrites
	encoded bool
	// changed reports that the frame's skinning moved the vertices, for the GPU writes and the WorldSpace bounds sync that follow it on the render goroutine.
	changed bool
	// culled reports that the frame left the part at its last pose because neither the view nor a shadow can see it (skinCuller); reach is the box its vertices lie in for the frame's joints (skinReach) when reachOK, which culling and the shadow fit read instead of bounds when the part is culled. A culled part is drawn in no pass.
	culled  bool
	reach   math3d.AABB
	reachOK bool
	// jointRest holds, per joint index, the box of the rest positions the joint moves with a non-zero weight, empty for a joint that moves none; restSrc and restLen identify the positions it was measured from, and restReach reports that every weight is non-negative, without which a skinned vertex can leave its joints' boxes.
	jointRest []math3d.AABB
	restSrc   *math3d.Vec3
	restLen   int
	restReach bool
	// morphReach holds each morph target's largest displacement per axis, measured from the targets starting at morphReachSrc.
	morphReach    []math3d.Vec3
	morphReachSrc *render3d.MorphTarget
}

// newPartSkinState returns the posing state of a part, or nil when it is not skinned.
func newPartSkinState(skinned bool) *partSkinState {
	if !skinned {
		return nil
	}
	return &partSkinState{}
}

// poseSkinnedLOD skins coarser level li of pr's part with the joint matrices poseSkinnedPart computed for the frame and writes it to the level's mesh when writeGPU is set. Only the level the plan draws is posed, so a far character costs the skinning of its base, which bounds and shadows use, and of the level it is drawn with.
func (r *Renderer) poseSkinnedLOD(pr *partRecord, li int, writeGPU bool) {
	s, d, p := pr.lodSkins[li], pr.drawable, pr.part
	if li >= len(p.LODs) || li >= len(pr.lodSlots) || !pr.skin.valid {
		return
	}
	lv := &p.LODs[li]
	s.joints = append(s.joints[:0], pr.skin.posed...)
	mm := lv.morph
	if mm != nil && len(mm.Targets) != len(d.morphWeights) {
		mm = nil
	}
	r.poseSkinnedMesh(s, d, &p.Material, &lv.Mesh, lv.Skin, lv.VertexColors, mm, pr.lodSlots[li], writeGPU)
}

// poseSkinnedLODs poses the coarser level of every skinned part the plan draws with one, after LOD selection.
func (r *Renderer) poseSkinnedLODs(writeGPU bool) {
	for _, list := range [][]render3d.ResolvedDraw{r.plan.Opaque, r.plan.Transparent} {
		for _, rd := range list {
			if rd.LODIndex <= 0 || rd.PipelineID == fogVolumePipelineID {
				continue
			}
			if pr := r.partRecordFor(rd.ID); pr != nil && pr.skin != nil && rd.LODIndex < len(pr.lodSkins) && pr.lodSkins[rd.LODIndex] != nil {
				r.poseSkinnedLOD(pr, rd.LODIndex, writeGPU)
			}
		}
	}
}

// poseSkinnedMesh skins mesh as skinMeshCPU does and writes the vertices to mesh slot slot when writeGPU is set.
func (r *Renderer) poseSkinnedMesh(s *partSkinState, d *Drawable, mat *Material, mesh *render3d.Mesh, ps *PartSkin, colors []math3d.Vec4, mm *render3d.MorphMesh, slot uint32, writeGPU bool) {
	skinMeshCPU(s, d, mat, mesh, ps, mm)
	r.writeSkinnedMesh(s, mesh, colors, slot, writeGPU)
}

// skinNeeded reports whether s must be skinned again for the joint matrices in s.joints and mm blended at d's weights.
func skinNeeded(s *partSkinState, d *Drawable, mm *render3d.MorphMesh) bool {
	return !s.valid || (mm != nil && s.morphGen != d.morphGen) || !slices.Equal(s.joints, s.posed)
}

// skinMeshCPU skins mesh, with the morph targets mm blended at d's weights first when mm is not nil, by the joint matrices in s.joints when they or the weights changed since s was last posed, and sets s.changed to whether it did. It touches only s, so parts are skinned in parallel.
func skinMeshCPU(s *partSkinState, d *Drawable, mat *Material, mesh *render3d.Mesh, ps *PartSkin, mm *render3d.MorphMesh) {
	s.changed = false
	if !skinNeeded(s, d, mm) {
		return
	}
	srcMesh := mesh
	if mm != nil {
		s.morphPos, s.morphNrm = evalMorphMeshCPU(mm, d.morphWeights, s.morphPos, s.morphNrm)
		morphed := *mesh
		morphed.Positions = s.morphPos
		if len(s.morphNrm) > 0 {
			morphed.Normals = s.morphNrm
		}
		// A normal-mapped part morphs its tangents by the targets' tangent deltas or, when they carry none, regenerates them for the blended shape, as updateMorphAuxBuffers does for an unskinned one, keeping the rest tangents when that fails.
		if len(morphed.Tangents) == len(morphed.Positions) {
			if hasTangentDeltas(mm) {
				s.morphTan = render3d.MorphTangents(s.morphTan, mm.Base.Tangents, morphed.Normals, mm.Targets, d.morphWeights)
				morphed.Tangents = s.morphTan
			} else if nm, ok, err := withNormalMapTangents(morphed, mat, nil); err == nil && ok && len(nm.Tangents) == len(morphed.Positions) {
				s.morphTan = nm.Tangents
				morphed.Tangents = s.morphTan
			}
		}
		srcMesh = &morphed
		s.morphGen = d.morphGen
	}
	s.pos, s.nrm, s.bounds = skinMesh(s.pos, s.nrm, srcMesh, ps, s.joints)
	s.tan = skinTangents(s.tan, srcMesh, s.nrm, ps, s.joints)
	s.posed = append(s.posed[:0], s.joints...)
	if s.jointWeight == nil {
		s.jointWeight = skinWeightPerJoint(ps)
	}
	s.mirrored = jointsMirror(s.jointWeight, s.joints)
	s.valid = true
	s.dirty = true
	s.coloredDirty = true
	s.outlineDirty = true
	s.tangentsDirty = true
	s.changed = true
}

// skinWrites are the buffers of a part's mesh slot that a frame writes its skinned vertices to, nil for those it leaves alone.
type skinWrites struct {
	gpu      *render3d.GPUMesh
	colored  *render3d.GPUColoredMesh
	outline  *render3d.GPUMesh
	tangents *gpu.Buffer
	// outlineWeights scale the smoothed outline normals (sharedMesh.outlineWeights).
	outlineWeights []float32
}

// selectSkinWrites returns the buffers of sm that have not received s's vertices, or all of them when posed reports that s is about to be posed again.
func selectSkinWrites(s *partSkinState, sm *sharedMesh, posed bool) skinWrites {
	var w skinWrites
	if gm := sm.gpu; gm != nil && gm.Valid() && (posed || s.dirty || gm != s.written) {
		w.gpu = gm
	}
	if gcm := sm.colored; gcm != nil && gcm.Valid() && (posed || s.coloredDirty || gcm != s.coloredWritten) {
		w.colored = gcm
	}
	if om := sm.outlineGPU; om != nil && om.Valid() && (posed || s.outlineDirty || om != s.outlineWritten) {
		w.outline, w.outlineWeights = om, sm.outlineWeights
	}
	if tb := sm.tangents; tb != nil && (posed || s.tangentsDirty || tb != s.tangentsWritten) {
		w.tangents = tb
	}
	return w
}

// encodeSkinWrites encodes s's skinned vertices for every buffer in s.writes into that buffer's scratch, dropping the tangent buffer when the part has no tangent per position. It touches only s and reads no GPU object, so parts are encoded in parallel.
func encodeSkinWrites(s *partSkinState, mesh *render3d.Mesh, colors []math3d.Vec4) {
	w := &s.writes
	if w.gpu != nil {
		m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: mesh.UVs}
		s.verts = m.AppendVertexData(s.verts[:0])
	}
	if w.colored != nil {
		cm := render3d.ColoredMesh{Positions: s.pos, Normals: s.nrm, UVs: mesh.UVs, Colors: colors}
		s.coloredVerts = cm.AppendVertexData(s.coloredVerts[:0])
	}
	if w.outline != nil {
		m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: mesh.UVs, Indices: mesh.Indices}
		if smoothed, err := smoothOutlineMesh(m, w.outlineWeights); err == nil {
			m = smoothed
		}
		s.outlineVerts = m.AppendVertexData(s.outlineVerts[:0])
	}
	if w.tangents != nil {
		if len(s.tan) != len(s.pos) {
			w.tangents = nil
		} else {
			s.tanVerts = appendTangentData(s.tanVerts[:0], s.tan)
		}
	}
}

// uploadSkinWrites writes the vertex data encodeSkinWrites encoded to the buffers in s.writes and records that they hold the pose.
func (r *Renderer) uploadSkinWrites(s *partSkinState) {
	w := &s.writes
	if w.gpu != nil {
		if len(s.verts) > 0 {
			r.dev.WriteBuffer(w.gpu.VertexBuffer(), 0, s.verts)
		}
		s.written = w.gpu
		s.dirty = false
	}
	if w.colored != nil {
		if len(s.coloredVerts) > 0 {
			r.dev.WriteBuffer(w.colored.VertexBuffer(), 0, s.coloredVerts)
		}
		s.coloredWritten = w.colored
		s.coloredDirty = false
	}
	if w.outline != nil {
		if len(s.outlineVerts) > 0 {
			r.dev.WriteBuffer(w.outline.VertexBuffer(), 0, s.outlineVerts)
		}
		s.outlineWritten = w.outline
		s.outlineDirty = false
	}
	if w.tangents != nil {
		if uint64(len(s.tanVerts)) == w.tangents.Size() {
			r.dev.WriteBuffer(w.tangents, 0, s.tanVerts)
		}
		s.tangentsWritten = w.tangents
		s.tangentsDirty = false
	}
	s.writes = skinWrites{}
	s.encoded = false
}

// skinMeshSlot returns the mesh in slot slot when writeGPU is set, or nil.
func (r *Renderer) skinMeshSlot(slot uint32, writeGPU bool) *sharedMesh {
	if !writeGPU || int(slot) >= len(r.meshes) {
		return nil
	}
	return r.meshes[slot]
}

// writeSkinnedMesh writes s's skinned vertices to the buffers of mesh slot slot that have not received them, when writeGPU is set.
func (r *Renderer) writeSkinnedMesh(s *partSkinState, mesh *render3d.Mesh, colors []math3d.Vec4, slot uint32, writeGPU bool) {
	sm := r.skinMeshSlot(slot, writeGPU)
	if sm == nil {
		return
	}
	s.writes = selectSkinWrites(s, sm, false)
	encodeSkinWrites(s, mesh, colors)
	r.uploadSkinWrites(s)
}

// skinParallelMinVertices is how many vertices the parts skinned in one frame must hold together before poseSkinnedParts spreads them over goroutines; below it starting them costs more than it saves.
var skinParallelMinVertices = 4096

// skinJob is a part poseSkinnedParts skins in a frame, with the morph mesh blended into it first, or nil, and the encoding of its vertices for the GPU when encode is set.
type skinJob struct {
	pr     *partRecord
	mm     *render3d.MorphMesh
	encode bool
}

// skinRun is the jobs[lo:hi] of one drawable's visible skinned parts, which poseSkinnedParts poses or culls together; always reports that the run is posed whatever the view.
type skinRun struct {
	lo, hi int
	d      *Drawable
	always bool
}

// poseSkinnedParts poses, before anything reads their bounds, every visible skinned part that c says the frame can see, so the directional shadow fit, culling and probe sampling all see the pose. Parts of one drawable are posed or culled together, and a culled part keeps its last pose and reports its skinReach box as its bounds. A WorldSpace skin (ObjectDoc.Skin) is never culled: the renderer keeps its node's LocalBounds and any attached *scene3d.MeshCollider at the pose every frame wherever the camera looks, so gameplay raycasts against it follow the pose. The parts whose joints or morph weights moved are skinned, and their vertices encoded for the GPU, in parallel, each writing only its own partSkinState; the GPU writes and, for WorldSpace skins, the refresh of the skinned node's LocalBounds and collider when the pose or node transform changed stay on the calling goroutine.
func (r *Renderer) poseSkinnedParts(c *skinCuller, writeGPU bool) {
	r.skinPasses++
	r.skinnedParts, r.skinCulledParts = 0, 0
	jobs, runs := r.skinJobs[:0], r.skinRuns[:0]
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for start := 0; start < len(he.parts); {
			d := he.parts[start].drawable
			end := start + 1
			for end < len(he.parts) && he.parts[end].drawable == d {
				end++
			}
			parts := he.parts[start:end]
			start = end
			n := d.Node
			visible := n != nil && n.EffectiveVisible() && n.EffectiveEnabled()
			run := skinRun{lo: len(jobs), d: d, always: d.Skin != nil && d.Skin.WorldSpace}
			for i := range parts {
				pr := &parts[i]
				s := pr.skin
				if s == nil {
					continue
				}
				s.culled, s.reachOK = false, false
				if !visible {
					continue
				}
				s.joints = d.Skin.JointMatrices(s.joints, n)
				mm := partMorphCached(pr.part, &s.morphBase)
				jobs = append(jobs, skinJob{pr: pr, mm: mm})
				s.reach, s.reachOK = skinReach(s, pr.part, mm, d.morphWeights)
				run.always = run.always || !s.reachOK
			}
			if run.hi = len(jobs); run.hi > run.lo {
				runs = append(runs, run)
			}
		}
	}
	if c.dirMap != nil {
		// The single directional map's texels follow the box it is fitted to, which this frame's poses decide; every part's reach holds its pose, so the scene box with skinned parts at their reach holds the one prepare fits the map to.
		r.skinBoundsReach = true
		if bounds, ok := r.worldBounds(); ok {
			c.dirReach = max(c.dirReach, c.dirMap.reach(bounds))
		}
		r.skinBoundsReach = false
	}
	kept, vertices := 0, 0
	for _, run := range runs {
		seen := run.always
		for _, j := range jobs[run.lo:run.hi] {
			if seen {
				break
			}
			seen = c.sees(j.pr.skin.reach.Transform(drawableWorldMatrix(run.d)), run.d)
		}
		for _, j := range jobs[run.lo:run.hi] {
			s := j.pr.skin
			if !seen {
				s.culled = true
				r.skinCulledParts++
				continue
			}
			if !skinNeeded(s, run.d, j.mm) {
				s.changed = false
				continue
			}
			if sm := r.skinMeshSlot(j.pr.meshSlot, writeGPU); sm != nil {
				s.writes, j.encode = selectSkinWrites(s, sm, true), true
			}
			jobs[kept] = j
			kept++
			vertices += len(j.pr.part.Mesh.Positions)
		}
	}
	clear(jobs[kept:])
	jobs = jobs[:kept]
	r.skinnedParts = len(jobs)
	if workers := min(runtime.GOMAXPROCS(0), len(jobs)); workers > 1 && vertices >= skinParallelMinVertices {
		runSkinJobs(jobs, workers)
	} else {
		for _, j := range jobs {
			j.run()
		}
	}
	clear(jobs)
	clear(runs)
	r.skinJobs, r.skinRuns = jobs[:0], runs[:0]

	var deformedBuf [][]math3d.Vec3
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		var (
			curDrawable *Drawable
			curBounds   math3d.AABB
			curSync     bool
		)
		flushWorldSkin := func() {
			if curDrawable != nil {
				if curSync {
					curDrawable.Skin.syncNodeBoundsWithDeformed(curBounds, deformedBuf)
				}
				curDrawable = nil
				deformedBuf = deformedBuf[:0]
			}
		}
		for pi := range he.parts {
			pr := &he.parts[pi]
			if pr.skin == nil || pr.skin.culled {
				flushWorldSkin()
				continue
			}
			d := pr.drawable
			n := d.Node
			if n == nil || !n.EffectiveVisible() || !n.EffectiveEnabled() {
				flushWorldSkin()
				continue
			}
			if pr.skin.encoded {
				r.uploadSkinWrites(pr.skin)
			} else {
				r.writeSkinnedMesh(pr.skin, &pr.part.Mesh, pr.part.VertexColors, pr.meshSlot, writeGPU)
			}
			bounds, changed := pr.skin.bounds, pr.skin.changed
			if !d.Skin.WorldSpace {
				flushWorldSkin()
				continue
			}
			if d != curDrawable {
				flushWorldSkin()
				curDrawable = d
				curBounds = math3d.AABBEmpty()
				curSync = false
			}
			nw := n.WorldMatrix()
			if !pr.skin.nodeWorldValid || pr.skin.lastNodeWorld != nw {
				pr.skin.lastNodeWorld = nw
				pr.skin.nodeWorldValid = true
				changed = true
			}
			if changed {
				curSync = true
			}
			curBounds = curBounds.Union(bounds)
			deformedBuf = append(deformedBuf, pr.skin.pos)
		}
		flushWorldSkin()
	}
}

// runSkinJobs runs jobs over workers goroutines. It is apart from poseSkinnedParts so that only a parallel frame allocates the state the goroutines share.
func runSkinJobs(jobs []skinJob, workers int) {
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(jobs) {
					return
				}
				jobs[i].run()
			}
		}()
	}
	wg.Wait()
}

// run skins j's part on the CPU (skinMeshCPU) and, when j.encode is set, encodes its vertices for the buffers in its writes.
func (j skinJob) run() {
	p, s := j.pr.part, j.pr.skin
	skinMeshCPU(s, j.pr.drawable, &p.Material, &p.Mesh, p.Skin, j.mm)
	if j.encode && s.changed {
		encodeSkinWrites(s, &p.Mesh, p.VertexColors)
		s.encoded = true
	}
}

// skinReach returns a box holding the vertices of p, skinned by the joint matrices in s.joints, in its drawable's draw space, without skinning them, and false when no such box can be given cheaply. Each skinned vertex is a weighted average of its joints' transforms of it, so it lies in the union of every joint's transform of the box of the rest vertices that joint moves; skinning starts from mm's base when mm is not nil, and its targets at weights widen every box by the furthest their weighted displacements reach. A negative weight takes a vertex outside that union, so a part with one gets false.
func skinReach(s *partSkinState, p *Part, mm *render3d.MorphMesh, weights []float32) (math3d.AABB, bool) {
	rest := p.Mesh.Positions
	if mm != nil {
		rest = mm.Base.Positions
	}
	if len(rest) == 0 {
		return math3d.AABBEmpty(), true
	}
	if s.restSrc != &rest[0] || s.restLen != len(rest) {
		s.jointRest, s.restReach = jointRestBounds(s.jointRest[:0], rest, p.Skin)
		s.restSrc, s.restLen = &rest[0], len(rest)
	}
	if !s.restReach {
		return math3d.AABBEmpty(), false
	}
	var grow math3d.Vec3
	if mm != nil && len(mm.Targets) > 0 {
		if s.morphReachSrc != &mm.Targets[0] || len(s.morphReach) != len(mm.Targets) {
			s.morphReach = morphTargetReach(s.morphReach[:0], mm.Targets)
			s.morphReachSrc = &mm.Targets[0]
		}
		for ti, w := range weights {
			if ti < len(s.morphReach) && w != 0 {
				grow = grow.Add(s.morphReach[ti].Scale(float32(math.Abs(float64(w)))))
			}
		}
	}
	out := math3d.AABBEmpty()
	ident := math3d.Mat4Identity()
	for j, b := range s.jointRest {
		if b.Empty() {
			continue
		}
		b.Min, b.Max = b.Min.Sub(grow), b.Max.Add(grow)
		m := ident
		if j < len(s.joints) {
			m = s.joints[j]
		}
		out = out.Union(b.Transform(m))
	}
	return out, true
}

// jointRestBounds appends to dst, indexed by joint, the box of the positions in rest that ps gives each joint a non-zero normalized weight over (render3d.NormalizeSkinWeights, as render3d.SkinVertex weighs them), and reports whether every such weight is positive.
func jointRestBounds(dst []math3d.AABB, rest []math3d.Vec3, ps *PartSkin) ([]math3d.AABB, bool) {
	for i, p := range rest {
		if i >= len(ps.Joints) || i >= len(ps.Weights) {
			break
		}
		w := render3d.NormalizeSkinWeights(ps.Weights[i])
		for k, wk := range [4]float32{w.X, w.Y, w.Z, w.W} {
			if wk == 0 {
				continue
			}
			if wk < 0 {
				return dst, false
			}
			j := int(ps.Joints[i][k])
			for len(dst) <= j {
				dst = append(dst, math3d.AABBEmpty())
			}
			dst[j] = dst[j].ExpandPoint(p)
		}
	}
	return dst, true
}

// morphTargetReach appends to dst each target's largest absolute displacement per axis.
func morphTargetReach(dst []math3d.Vec3, targets []render3d.MorphTarget) []math3d.Vec3 {
	for _, t := range targets {
		var m math3d.Vec3
		for _, d := range t.Positions {
			m = m.Max(math3d.Vec3{X: float32(math.Abs(float64(d.X))), Y: float32(math.Abs(float64(d.Y))), Z: float32(math.Abs(float64(d.Z)))})
		}
		dst = append(dst, m)
	}
	return dst
}

// skinCuller tells poseSkinnedParts which skinned parts a frame can see: those whose box can be in any of the frame's camera views, as render3d.Queue culls it, or can cast a shadow that one of the frame's shadow maps draws into one of those views.
type skinCuller struct {
	frustums   []math3d.Frustum
	frustumBuf [2]math3d.Frustum
	// anyView is true when reset received no cameras, so no skinned part is frustum-culled.
	anyView bool
	// dir is the direction the shadowed directional light travels, when hasDir, and dirReach how far past a caster's geometric edge its shadow can darken a receiver, in world units (csmShadowReach, dirShadowMapReach.reach).
	dir      math3d.Vec3
	hasDir   bool
	dirReach float32
	// dirMap, when not nil, is the single directional shadow map whose reach poseSkinnedParts adds to dirReach once the frame's skinned parts have their reach boxes.
	dirMap *dirShadowMapReach
	// lights are the spheres the shadowed point, spot and area lights reach, and anyCaster reports a shadowed local light without a range, which takes casters at any distance.
	lights    []math3d.Sphere
	anyCaster bool
}

// localShadowReachPad widens a local light's range, as a share of it, before the shadow test. A caster darkens a receiver only from between it and the light, so within the light's range; the pad covers the normal bias and filter taps that sample along rays next to the receiver's.
const localShadowReachPad = 0.1

// reset aims c at cams with no shadowed light. Passing no non-nil cameras disables view frustum culling so every visible skinned part is posed.
func (c *skinCuller) reset(cams []*scene3d.Camera) {
	c.frustums = c.frustumBuf[:0]
	c.anyView = false
	c.dir = math3d.Vec3{}
	c.hasDir = false
	c.dirReach = 0
	c.dirMap = nil
	c.lights = c.lights[:0]
	c.anyCaster = false
	for _, cam := range cams {
		if cam == nil {
			continue
		}
		c.frustums = append(c.frustums, math3d.FrustumFromMat4NO(cam.ViewProj()))
	}
	if len(c.frustums) == 0 {
		c.anyView = true
	}
}

// addLocal adds the shadow of a light at pos reaching lightRange (0 for no limit), at least just past the shadow map's near plane near as prepare draws it, and extent further for an area light's half diagonal.
func (c *skinCuller) addLocal(pos math3d.Vec3, lightRange, near, extent float32) {
	if !(lightRange > 0) || math.IsInf(float64(lightRange), 0) {
		c.anyCaster = true
		return
	}
	c.lights = append(c.lights, math3d.Sphere{Center: pos, Radius: max(lightRange, near+0.01)*(1+localShadowReachPad) + extent})
}

// csmShadowReach returns how far past a caster's geometric edge frame's cascades, filtered with PCF taps spacing texels apart, can darken a receiver, in world units: in the coarsest reach of any cascade, the taps reach spacing texels, rasterizing the caster one more, and the receiver's normal bias, scaled by the cascade's texel size against the nearest one's as the shader scales it, moves the point looked up further.
func csmShadowReach(frame *render3d.CSMFrame, spacing float32) float32 {
	count := min(max(frame.CascadeCount, 1), render3d.MaxCascades)
	base := max(frame.Cascades[0].TexelSize, 1e-4)
	var reach float32
	for i := range count {
		texel := frame.Cascades[i].TexelSize
		reach = max(reach, texel*(spacing+1)+frame.Config.NormalBias*max(texel/base, 1))
	}
	return reach
}

// dirShadowMapReach measures the reach of the single directional shadow map prepare fits for a light travelling along dir with shadow settings settings, from a camera at eye, at resolution res.
type dirShadowMapReach struct {
	dir      math3d.Vec3
	eye      math3d.Vec3
	settings sceneformat.ShadowSettings
	res      uint32
}

// reach returns how far past a caster's geometric edge the map fitted to the visible scene box bounds can darken a receiver, in world units: its PCF taps, rasterizing the caster one texel more, and the receiver's normal bias, as prepare sets them (DirectionalShadowRegion, shadowPCFSpacing, shadowBiasScale). A map fitted to a larger box has larger texels, so a box holding the frame's gives at least the frame's reach.
func (m *dirShadowMapReach) reach(bounds math3d.AABB) float32 {
	region, padding, ok := DirectionalShadowRegion(bounds, m.eye, m.settings.MaxDistance)
	if !ok {
		return 0
	}
	cfg := render3d.DefaultDirectionalShadowConfig()
	applyDirShadowSettings(&cfg, m.settings)
	cfg.CasterPadding = padding
	cfg.Resolution = m.res
	cfg.Direction = m.dir
	extent, err := cfg.FitExtent(m.dir, region)
	if err != nil || m.res == 0 {
		return 0
	}
	texel := extent / float32(m.res)
	spacing := shadowPCFSpacing(m.settings)
	normalBias := cfg.NormalBias*shadowBiasScale(m.settings) + max(spacing-1, 0)*texel
	return texel*(spacing+1) + normalBias
}

// sees reports whether the frame can see a part of d whose skinned vertices lie in the world-space box b.
func (c *skinCuller) sees(b math3d.AABB, d *Drawable) bool {
	if b.Empty() {
		return false
	}
	if c.anyView {
		return true
	}
	padded := cullMarginBounds(b, d.ExtraCullMargin)
	for i := range c.frustums {
		if c.frustums[i].IntersectsAABB(padded) {
			return true
		}
	}
	if !d.Shadow.CastsShadow() || (!c.hasDir && len(c.lights) == 0 && !c.anyCaster) {
		return false
	}
	if c.anyCaster {
		return true
	}
	if c.hasDir && c.sweepMeets(cullMarginBounds(b, c.dirReach)) {
		return true
	}
	for _, l := range c.lights {
		if l.IntersectsAABB(b) {
			return true
		}
	}
	return false
}

// sweepMeets reports whether b, swept without end along c.dir, can meet any frustum in c.frustums: it misses a frustum only when b lies wholly outside some plane and the light carries it no closer to that plane.
func (c *skinCuller) sweepMeets(b math3d.AABB) bool {
	for i := range c.frustums {
		hit := true
		for _, pl := range c.frustums[i].Planes {
			pv := b.Min
			if pl.Normal.X >= 0 {
				pv.X = b.Max.X
			}
			if pl.Normal.Y >= 0 {
				pv.Y = b.Max.Y
			}
			if pl.Normal.Z >= 0 {
				pv.Z = b.Max.Z
			}
			if pl.SignedDist(pv) < 0 && pl.Normal.Dot(c.dir) <= 0 {
				hit = false
				break
			}
		}
		if hit {
			return true
		}
	}
	return false
}

// cullMarginBounds widens b by margin on every side, as render3d.Queue does with DrawItem.ExtraCullMargin before culling.
func cullMarginBounds(b math3d.AABB, margin float32) math3d.AABB {
	if b.Empty() || !(margin > 0) || math.IsInf(float64(margin), 0) {
		return b
	}
	pad := math3d.Vec3{X: margin, Y: margin, Z: margin}
	return math3d.AABB{Min: b.Min.Sub(pad), Max: b.Max.Add(pad)}
}

// partMirrored reports whether pr's triangle winding is inverted on screen, drawn with the model matrix world. A skinned vertex reaches the screen through world times its joint matrices, so a skinned part is mirrored when exactly one of world and its joints mirrors; for a WorldSpace skin world is identity and the joints decide alone. One draw has one front face, so a part whose skin weight spans mirrored and unmirrored joints takes the winding of the joints carrying most of it (jointsMirror).
func partMirrored(pr *partRecord, world math3d.Mat4) bool {
	worldMirrored := world.Mat3().Det() < 0
	if pr.skin != nil && pr.drawable != nil && pr.drawable.Skin != nil {
		return pr.skin.mirrored != worldMirrored
	}
	return worldMirrored
}

// PartMorphMesh returns a [render3d.MorphMesh] view of partIndex of d with its
// unmorphed base geometry, morph targets, and current weights, or false when d
// is nil, partIndex is out of range, or the part carries no morph targets.
func (d *Drawable) PartMorphMesh(partIndex int) (render3d.MorphMesh, bool) {
	if d == nil || partIndex < 0 || partIndex >= len(d.Parts) {
		return render3d.MorphMesh{}, false
	}
	p := &d.Parts[partIndex]
	mm := partMorph(p)
	if mm == nil {
		return render3d.MorphMesh{}, false
	}
	out := *mm
	out.Weights = slices.Clone(d.morphWeights)
	return out, true
}

// PartSkinnedMesh returns a [render3d.SkinnedMesh] view of partIndex of d using
// the unmorphed rest positions and normals when the part also carries morph
// targets, ready for GPU combined morph+skinning via [render3d.UploadSkinnedMesh]
// and [render3d.NewGPUMorphTable]. Returns false when d is not skinned or
// partIndex is out of range.
func (d *Drawable) PartSkinnedMesh(partIndex int) (render3d.SkinnedMesh, bool) {
	if d == nil || d.Skin == nil || partIndex < 0 || partIndex >= len(d.Parts) {
		return render3d.SkinnedMesh{}, false
	}
	p := &d.Parts[partIndex]
	if p.Skin == nil || len(p.Skin.Joints) != len(p.Mesh.Positions) || len(p.Skin.Weights) != len(p.Mesh.Positions) {
		return render3d.SkinnedMesh{}, false
	}
	base := p.Mesh
	if mm := partMorph(p); mm != nil {
		base = mm.Base
	}
	return render3d.SkinnedMesh{
		Positions:  base.Positions,
		Normals:    base.Normals,
		UVs:        base.UVs,
		Joints:     p.Skin.Joints,
		Weights:    p.Skin.Weights,
		Indices:    base.Indices,
		JointCount: len(d.Skin.Joints),
		Tangents:   base.Tangents,
		UV2s:       base.UV2s,
		ExtraUVs:   base.ExtraUVs,
	}, true
}

// PartGPUMorphSkinOptions configures [NewPartGPUMorphSkin].
type PartGPUMorphSkinOptions struct {
	// Label names GPU resources in capture tools and render3d.Resources reports.
	Label string
	// Retained preserves owned GPU resources across device loss.
	Retained bool
}

// PartGPUMorphSkin uploads a morphed (and optionally skinned) [Drawable] part
// onto the GPU so morph target evaluation—and skeletal skinning when present—
// execute entirely in the vertex shader with zero per-frame vertex-buffer
// re-uploads.
//
// Call [PartGPUMorphSkin.BeginFrame] once per frame, [PartGPUMorphSkin.Sync]
// before recording passes to upload only compact changed morph weights and
// joint matrices, and [PartGPUMorphSkin.Draw] / [PartGPUMorphSkin.DrawShadow]
// in main and shadow passes.
type PartGPUMorphSkin struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	drawable   *Drawable
	partIndex  int
	closed     bool

	rigidMesh   *render3d.GPUMesh
	skinnedMesh *render3d.GPUSkinnedMesh
	morph       *render3d.GPUMorphTable
	skin        *render3d.GPUSkinPalette
	morphSkin   *render3d.GPUMorphSkinGroup

	syncedMorphGen uint64
	morphSynced    bool
	joints         []math3d.Mat4
	posed          []math3d.Mat4
	skinSynced     bool
}

// NewPartGPUMorphSkin uploads partIndex of d onto dev using [render3d.GPUMorphTable]
// (and [render3d.GPUSkinnedMesh] + [render3d.GPUSkinPalette] +
// [render3d.GPUMorphSkinGroup] when the part is skinned), owned by cx.
func NewPartGPUMorphSkin(cx *core.Scope, dev *gpu.Device, d *Drawable, partIndex int, opts PartGPUMorphSkinOptions) (*PartGPUMorphSkin, error) {
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: owning scope is disposed"}
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	mm, hasMorph := d.PartMorphMesh(partIndex)
	if !hasMorph {
		return nil, fmt.Errorf("%w: drawable part %d has no morph targets", render3d.ErrInvalidMesh, partIndex)
	}
	label := opts.Label
	if label == "" {
		label = fmt.Sprintf("scenemodel.%s.part%d.gpu_morph", d.Object, partIndex)
	}
	var baseScope *core.Scope
	if cx != nil {
		cx.Run(func() {
			baseScope = cx.Child()
		})
	}
	runBase := func(fn func()) {
		if baseScope == nil {
			fn()
			return
		}
		baseScope.Run(fn)
	}
	p := &PartGPUMorphSkin{
		ownerScope: cx,
		baseScope:  baseScope,
		dev:        dev,
		drawable:   d,
		partIndex:  partIndex,
	}
	ok := false
	defer func() {
		if !ok {
			_ = p.Close()
		}
	}()

	var err error
	runBase(func() {
		p.morph, err = render3d.NewGPUMorphTable(baseScope, dev, mm, render3d.MorphTableOptions{
			Label:    label + ".morph",
			Retained: opts.Retained,
		})
	})
	if err != nil {
		return nil, err
	}
	p.syncedMorphGen = d.morphGen
	p.morphSynced = true

	if sm, hasSkin := d.PartSkinnedMesh(partIndex); hasSkin {
		runBase(func() {
			p.skinnedMesh, err = render3d.UploadSkinnedMesh(baseScope, dev, sm, render3d.MeshUpload{
				Label:    label + ".mesh",
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		runBase(func() {
			p.skin, err = render3d.NewGPUSkinPalette(baseScope, dev, render3d.SkinPaletteOptions{
				Label:    label + ".skin",
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		p.joints = d.Skin.JointMatrices(p.joints[:0], d.Node)
		if err := p.skin.Update(dev, p.joints); err != nil {
			return nil, err
		}
		p.posed = append(p.posed[:0], p.joints...)
		p.skinSynced = true

		runBase(func() {
			p.morphSkin, err = render3d.NewGPUMorphSkinGroup(baseScope, dev, p.skin, p.morph, label+".group")
		})
		if err != nil {
			return nil, err
		}
	} else {
		runBase(func() {
			p.rigidMesh, err = render3d.UploadMesh(baseScope, dev, mm.Base, render3d.MeshUpload{
				Label:    label + ".mesh",
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
	}

	if cx != nil {
		cx.Run(func() {
			cx.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	ok = true
	return p, nil
}

// BeginFrame resets internal dynamic-offset ring cursors and flushes retired
// GPU objects from prior frames.
func (p *PartGPUMorphSkin) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	if p.morph != nil {
		p.morph.BeginFrame()
	}
	if p.morphSkin != nil {
		p.morphSkin.BeginFrame()
	}
}

// Sync checks whether the drawable's morph weights or joint transforms changed
// and uploads only the compact uniform buffers (never re-uploading vertex
// buffers). Never calls dev.Submit.
func (p *PartGPUMorphSkin) Sync(dev *gpu.Device) (morphUpdated, skinUpdated bool, err error) {
	if p == nil || p.closed {
		return false, false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: GPU morph part is nil or closed"}
	}
	if p.ownerScope != nil && p.ownerScope.Disposed() {
		return false, false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: GPU morph part scope is disposed"}
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil || dev.IsLost() {
		return false, false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	p.dev = dev

	if !p.morphSynced || p.syncedMorphGen != p.drawable.morphGen || p.morph.Dirty() {
		if err := p.morph.SetWeights(p.drawable.morphWeights); err != nil {
			return false, false, err
		}
		updated, err := p.morph.Update(dev)
		if err != nil {
			return false, false, err
		}
		morphUpdated = updated
		p.syncedMorphGen = p.drawable.morphGen
		p.morphSynced = true
	}

	if p.skin != nil && p.drawable.Skin != nil {
		p.joints = p.drawable.Skin.JointMatrices(p.joints[:0], p.drawable.Node)
		if !p.skinSynced || !slices.Equal(p.joints, p.posed) {
			if err := p.skin.Update(dev, p.joints); err != nil {
				return morphUpdated, false, err
			}
			p.posed = append(p.posed[:0], p.joints...)
			p.skinSynced = true
			skinUpdated = true
		}
	}
	if p.morphSkin != nil {
		if err := p.morphSkin.Sync(dev); err != nil {
			return morphUpdated, skinUpdated, err
		}
	}
	return morphUpdated, skinUpdated, nil
}

// Skinned reports whether this GPU part evaluates combined morph + skinning.
func (p *PartGPUMorphSkin) Skinned() bool { return p != nil && p.skinnedMesh != nil }

// WorldMatrix returns the model matrix placing this part in world space,
// matching [Renderer] (identity for WorldSpace skins, Drawable.Node.WorldMatrix
// otherwise).
func (p *PartGPUMorphSkin) WorldMatrix() math3d.Mat4 {
	if p == nil || p.drawable == nil {
		return math3d.Mat4Identity()
	}
	return drawableWorldMatrix(p.drawable)
}

// RigidMesh returns the immutable base [render3d.GPUMesh] for unskinned parts, or nil.
func (p *PartGPUMorphSkin) RigidMesh() *render3d.GPUMesh {
	if p == nil {
		return nil
	}
	return p.rigidMesh
}

// SkinnedMesh returns the immutable base [render3d.GPUSkinnedMesh] for skinned parts, or nil.
func (p *PartGPUMorphSkin) SkinnedMesh() *render3d.GPUSkinnedMesh {
	if p == nil {
		return nil
	}
	return p.skinnedMesh
}

// MorphTable returns the underlying [render3d.GPUMorphTable].
func (p *PartGPUMorphSkin) MorphTable() *render3d.GPUMorphTable {
	if p == nil {
		return nil
	}
	return p.morph
}

// SkinPalette returns the underlying [render3d.GPUSkinPalette] for skinned parts, or nil.
func (p *PartGPUMorphSkin) SkinPalette() *render3d.GPUSkinPalette {
	if p == nil {
		return nil
	}
	return p.skin
}

// MorphSkinGroup returns the combined [render3d.GPUMorphSkinGroup] for skinned parts, or nil.
func (p *PartGPUMorphSkin) MorphSkinGroup() *render3d.GPUMorphSkinGroup {
	if p == nil {
		return nil
	}
	return p.morphSkin
}

// Bind binds the morph or combined morph+skin group at group on pass.
func (p *PartGPUMorphSkin) Bind(pass *gpu.RenderPass, group uint32) {
	if p == nil || pass == nil || !p.Valid() {
		return
	}
	if p.morphSkin != nil {
		p.morphSkin.Bind(pass, group)
		return
	}
	p.morph.Bind(pass, group)
}

// Draw binds the morph (or combined morph+skin) group at group and draws the
// immutable vertex/index buffers on pass.
func (p *PartGPUMorphSkin) Draw(pass *gpu.RenderPass, group uint32) {
	if p == nil || pass == nil || !p.Valid() {
		return
	}
	p.Bind(pass, group)
	if p.skinnedMesh != nil {
		p.skinnedMesh.Draw(pass)
		return
	}
	p.rigidMesh.Draw(pass)
}

// DrawShadow records this part into an active directional shadow pass using
// pipe (created via [render3d.NewMorphShadowPipeline] or
// [render3d.NewMorphSkinnedShadowPipeline]).
func (p *PartGPUMorphSkin) DrawShadow(sm *render3d.DirectionalShadowMap, pass *gpu.RenderPass, pipe *gpu.Pipeline) bool {
	if p == nil || sm == nil || pass == nil || !p.Valid() {
		return false
	}
	world := p.WorldMatrix()
	if p.skinnedMesh != nil {
		return sm.DrawMorphSkinnedCaster(pass, pipe, p.skinnedMesh, p.morphSkin, world)
	}
	return sm.DrawMorphCaster(pass, pipe, p.rigidMesh, p.morph, world)
}

// WeightUploadCount returns how many compact weight-uniform uploads occurred
// after creation.
func (p *PartGPUMorphSkin) WeightUploadCount() uint64 {
	if p == nil || p.morph == nil {
		return 0
	}
	return p.morph.WeightUploadCount()
}

// VertexUploadCount always returns 0 because vertex buffers are immutable after
// initial upload.
func (p *PartGPUMorphSkin) VertexUploadCount() uint64 { return 0 }

// Valid reports whether all GPU resources owned by p are live.
func (p *PartGPUMorphSkin) Valid() bool {
	if p == nil || p.closed || p.morph == nil || !p.morph.Valid() {
		return false
	}
	if p.skinnedMesh != nil {
		return p.skinnedMesh.Valid() && p.skin != nil && p.skin.Valid() && p.morphSkin != nil && p.morphSkin.Valid()
	}
	return p.rigidMesh != nil && p.rigidMesh.Valid()
}

// Close releases all GPU resources owned by p immediately. Safe to call more
// than once.
func (p *PartGPUMorphSkin) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	if p.morphSkin != nil {
		err = errors.Join(err, p.morphSkin.Close())
		p.morphSkin = nil
	}
	if p.skin != nil {
		err = errors.Join(err, p.skin.Close())
		p.skin = nil
	}
	if p.skinnedMesh != nil {
		err = errors.Join(err, p.skinnedMesh.Close())
		p.skinnedMesh = nil
	}
	if p.rigidMesh != nil {
		err = errors.Join(err, p.rigidMesh.Close())
		p.rigidMesh = nil
	}
	if p.morph != nil {
		err = errors.Join(err, p.morph.Close())
		p.morph = nil
	}
	if p.baseScope != nil {
		p.baseScope.Dispose()
		p.baseScope = nil
	}
	return err
}
