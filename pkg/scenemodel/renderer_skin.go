package scenemodel

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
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
	// uvSet is the UV set the part's vertex UVs hold (vertexUVSet).
	uvSet uint8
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
	// morphUV and morphCol hold UV set 0 and the COLOR_0 values morphed by the targets that have deltas for them, the ones the vertex buffers take, or are nil when no target has.
	morphUV  []math3d.Vec2
	morphCol []math3d.Vec4
	// verts, coloredVerts, outlineVerts and tanVerts are the scratch the vertex data of the uncolored, vertex-colored, outline and tangent buffers is encoded into, apart so that a worker can encode all of them before the render goroutine writes them.
	verts, coloredVerts, outlineVerts, tanVerts []byte
	// outlineNormals reuses the welded outline normals scratch across frames on the CPU-skinned path.
	outlineNormals []math3d.Vec3
	// writes are the buffers the encoded vertex data goes to (skinWrites), and encoded reports that a worker encoded them this frame, so the render goroutine only writes them.
	writes  skinWrites
	encoded bool
	// changed reports that the frame's skinning moved the vertices, for the GPU writes and the WorldSpace bounds sync that follow it on the render goroutine.
	changed bool
	// culled reports that the frame left the part at its last pose because neither the view nor a shadow can see it (skinCuller); reach is the box its vertices lie in for the frame's joints (skinReach) when reachOK, which culling and the shadow fit read instead of bounds when the part is culled. A culled part is drawn in no pass.
	culled  bool
	reach   math3d.AABB
	reachOK bool
	// byReach reports that the GPU skinned the part and nothing measured its vertices, so bounds is stale and reach stands for it.
	byReach bool
	// jointRest holds, per joint index, the box of the rest positions the joint moves with a non-zero weight, empty for a joint that moves none; restSrc and restLen identify the positions it was measured from, and restReach reports that every weight is non-negative, without which a skinned vertex can leave its joints' boxes.
	jointRest []math3d.AABB
	restSrc   *math3d.Vec3
	restLen   int
	restReach bool
	// morphReach holds each morph target's largest displacement per axis, measured from the targets starting at morphReachSrc.
	morphReach    []math3d.Vec3
	morphReachSrc *render3d.MorphTarget

	// GPU bone-texture skinning state (zero per-frame full vertex-buffer re-uploads).
	// skinDraw holds 2 cached bind-group slots (0: primary, 1: Bayer LOD cross-fade)
	// so cross-fading parts allocate zero bind groups per frame in steady state.
	gpuMode bool
	// bonesPosed reports that boneTex holds the joint matrices in posed. The CPU path poses a part without uploading them, so a part that moves to the GPU path (cpuSkinReason reads runtime state) uploads its joints even when they did not move.
	bonesPosed   bool
	gpuMeshEntry *sharedGPUSkinMesh
	gpuMesh      *gpuSkinMesh
	lodGPUMeshes []*sharedGPUSkinMesh
	// outlines are the meshes of the inverted-hull outline by LOD level, with smoothed rest normals.
	outlines []gpuSkinOutline
	// cutMesh is what a masked or clipped part casts its shadow with, kept here so that a shadow pass allocates none.
	cutMesh           render3d.SkinnedShadowCutoutMesh
	boneSlot          *gpuSkinBoneSlot
	boneTex           *render3d.GPUBoneTexture
	skinDraw          [2]gpuSkinDrawCache
	retiredDrawGroups []*gpu.BindGroup
	lastSeenGen       uint64
	// cpuCountedGen is the frame (gpuSkinRendererState.sweepGen) FramePrepStats last counted this level record in, which each eye's plan may draw.
	cpuCountedGen uint64
}

// gpuSkinMesh wraps an immutable full-skinned vertex/index buffer pair, uploaded
// either synchronously via render3d.UploadFullSkinnedMesh (full != nil) or
// streamed incrementally within BytesPerFrame via render3d.Uploader.QueueRawBuffer
// (vertices/indices). It implements render3d.SkinnedDrawable.
type gpuSkinMesh struct {
	full        *render3d.GPUFullSkinnedMesh
	vertices    *gpu.Buffer
	indices     *gpu.Buffer
	indexFormat gpu.IndexFormat
	vertexCount uint32
	indexCount  uint32
}

func (m *gpuSkinMesh) Valid() bool {
	if m == nil {
		return false
	}
	if m.full != nil {
		return m.full.Valid()
	}
	if m.vertices == nil || !m.vertices.Valid() {
		return false
	}
	return m.indices == nil || m.indices.Valid()
}

func (m *gpuSkinMesh) Indexed() bool {
	if m == nil {
		return false
	}
	if m.full != nil {
		return m.full.Indexed()
	}
	return m.indices != nil
}

func (m *gpuSkinMesh) VertexCount() uint32 {
	if m == nil {
		return 0
	}
	if m.full != nil {
		return m.full.VertexCount()
	}
	return m.vertexCount
}

func (m *gpuSkinMesh) IndexCount() uint32 {
	if m == nil {
		return 0
	}
	if m.full != nil {
		return m.full.IndexCount()
	}
	return m.indexCount
}

func (m *gpuSkinMesh) ByteSize() uint64 {
	if m == nil {
		return 0
	}
	if m.full != nil {
		return m.full.ByteSize()
	}
	var n uint64
	if m.vertices != nil {
		n += m.vertices.Size()
	}
	if m.indices != nil {
		n += m.indices.Size()
	}
	return n
}

func (m *gpuSkinMesh) Bind(pass *gpu.RenderPass) {
	if m == nil || pass == nil || !m.Valid() {
		return
	}
	if m.full != nil {
		m.full.Bind(pass)
		return
	}
	pass.SetVertexBuffer(0, m.vertices, 0)
	if m.indices != nil {
		pass.SetIndexBuffer(m.indices, m.indexFormat, 0)
	}
}

func (m *gpuSkinMesh) Draw(pass *gpu.RenderPass) {
	if m == nil || pass == nil || !m.Valid() {
		return
	}
	if m.full != nil {
		m.full.Draw(pass)
		return
	}
	m.Bind(pass)
	if m.indices != nil {
		pass.DrawIndexed(m.indexCount, 0, 0)
		return
	}
	pass.Draw(m.vertexCount, 0)
}

func (m *gpuSkinMesh) Close() error {
	if m == nil {
		return nil
	}
	var err error
	if m.full != nil {
		err = errors.Join(err, m.full.Close())
		m.full = nil
	}
	if m.vertices != nil {
		err = errors.Join(err, m.vertices.Close())
		m.vertices = nil
	}
	if m.indices != nil {
		err = errors.Join(err, m.indices.Close())
		m.indices = nil
	}
	return err
}

// gpuSkinBoneSlot holds one GPUBoneTexture shared across all parts of a skinned
// character (same *Skin and draw-space transform) so a multi-part character
// allocates and uploads one bone texture per frame instead of one per part.
type gpuSkinBoneSlot struct {
	skin       *Skin
	boneTex    *render3d.GPUBoneTexture
	posed      []math3d.Mat4
	valid      bool
	frameGen   uint64
	frameWorld math3d.Mat4
	refs       int
}

type gpuSkinBoneGroup struct {
	slots []*gpuSkinBoneSlot
}

// gpuSkinOutline is the shared outline mesh of one level of a GPU-skinned part and the key it was acquired with.
type gpuSkinOutline struct {
	entry   *sharedGPUSkinMesh
	key     gpuSkinMeshKey
	channel ColorChannel
}

// gpuSkinMeshKey uniquely identifies an immutable GPUFullSkinnedMesh (base, LOD, or smoothed outline)
// so skinned instances sharing the same rest geometry, skinning weights and outline weighting reuse
// one set of GPU vertex/index buffers instead of uploading per-instance copies.
type gpuSkinMeshKey struct {
	canonical      meshKey
	manualBuilt    *Built
	manualID       uint32
	manualPart     *Part
	manualLOD      int
	uvSet          uint8
	colored        bool
	hasTangents    bool
	outline        bool
	outlineChannel ColorChannel
	outlineHash    uint64
	skinJointCount int
	skinHash       uint64
	colorHash      uint64
	indexed        bool
}

type gpuSkinAsyncStage struct {
	once        sync.Once
	err         error
	vBytes      []byte
	iBytes      []byte
	indexFormat gpu.IndexFormat
	vertexCount uint32
	indexCount  uint32
	cutoutSM    *render3d.SkinnedMesh
}

func (st *gpuSkinAsyncStage) prepare(build func() (render3d.SkinnedMesh, error), keepCutout bool) error {
	st.once.Do(func() {
		sm, err := build()
		if err != nil {
			st.err = err
			return
		}
		if err := sm.Validate(); err != nil {
			st.err = err
			return
		}
		st.vertexCount = uint32(len(sm.Positions))
		st.indexCount = uint32(len(sm.Indices))
		st.indexFormat = sm.IndexFormat()
		st.vBytes = sm.AppendFullVertexData(nil)
		if sm.Indexed() {
			st.iBytes = sm.AppendIndexData(nil)
		}
		if keepCutout {
			smCopy := sm
			st.cutoutSM = &smCopy
		}
	})
	return st.err
}

type sharedGPUSkinMesh struct {
	key          gpuSkinMeshKey
	label        string
	gpu          *gpuSkinMesh
	refs         int
	state        resState
	err          error
	waiters      []handleRef
	onReadyHooks []func()
	vUpload      *render3d.UploadHandle
	iUpload      *render3d.UploadHandle
	pendingBufs  int
	vBuf         *gpu.Buffer
	iBuf         *gpu.Buffer
	stage        *gpuSkinAsyncStage
	needsCutout  bool
	cutoutBuild  func() (render3d.SkinnedMesh, error)
}

func (e *sharedGPUSkinMesh) valid() bool {
	return e != nil && e.state == resReady && e.gpu != nil && e.gpu.Valid()
}

type gpuSkinDrawCache struct {
	bg       *gpu.BindGroup
	drawBuf  *gpu.Buffer
	probeBuf *gpu.Buffer
	tex0     *gpu.Texture
	tex1     *gpu.Texture
	texSky   *gpu.Texture
	boneTex  *render3d.GPUBoneTexture
	boneGen  uint64
}

// newPartSkinState returns the posing state of a part whose vertex UVs hold UV set uvSet, or nil when it is not skinned.
func newPartSkinState(skinned bool, uvSet uint8) *partSkinState {
	if !skinned {
		return nil
	}
	return &partSkinState{uvSet: uvSet}
}

// poseSkinnedLOD skins coarser level li of pr's part with the joint matrices poseSkinnedPart computed for the frame and writes it to the level's mesh when writeGPU is set. Only the level the plan draws is posed, so a far character costs the skinning of its base, which bounds and shadows use, and of the level it is drawn with.
func (r *Renderer) poseSkinnedLOD(pr *partRecord, li int, writeGPU bool) {
	s, d, p := pr.lodSkins[li], pr.drawable, pr.part
	if li >= len(p.LODs) || li >= len(pr.lodSlots) || !pr.skin.valid {
		return
	}
	if pr.skin.gpuActive() {
		if writeGPU {
			_ = r.ensureGPUSkinnedLODMesh(pr, li)
			_ = r.ensureGPUSkinOutline(pr, li)
		}
		return
	}
	if writeGPU {
		_ = r.ensureCPUSkinMeshSlot(pr, li)
	}
	lv := &p.LODs[li]
	s.joints = append(s.joints[:0], pr.skin.posed...)
	keepListedJoints(s.joints, lv.SkinJoints)
	mm := lv.morph
	if mm != nil && len(mm.Targets) != len(d.morphWeights) {
		mm = nil
	}
	r.poseSkinnedMesh(s, d, &p.Material, &lv.Mesh, lv.Skin, lv.VertexColors, mm, pr.lodSlots[li], writeGPU)
}

// poseSkinnedLODs poses the coarser level of every skinned part the plan draws with one, after LOD selection, and the record of every coarser level with its own material (partRecord.lodSrc) the plan draws.
func (r *Renderer) poseSkinnedLODs(writeGPU bool) {
	for _, list := range [][]render3d.ResolvedDraw{r.plan.Opaque, r.plan.Transparent} {
		for _, rd := range list {
			if rd.LODIndex <= 0 || rd.PipelineID == fogVolumePipelineID {
				continue
			}
			pr := r.partRecordFor(rd.ID)
			switch {
			case pr == nil || pr.skin == nil:
			case pr.lodSrc != nil:
				if rd.LODIndex == pr.lodLevel {
					r.poseSkinnedLevelRecord(pr, writeGPU)
				}
			case pr.part.lodGate != nil:
				// poseSkinnedParts left it culled, unless it could not tell the part's reach and posed it.
				if pr.skin.culled {
					r.poseSkinnedLevelRecord(pr, writeGPU)
				}
			case rd.LODIndex < len(pr.lodSkins) && pr.lodSkins[rd.LODIndex] != nil:
				r.poseSkinnedLOD(pr, rd.LODIndex, writeGPU)
			}
		}
	}
}

// poseSkinnedLevelRecord skins the mesh of pr, the record of a coarser level with its own material, with the joint matrices poseSkinnedParts computed for the frame and writes it to the record's mesh slot when writeGPU is set. poseSkinnedParts does not skin such a record, so, as for a skinned part's other coarser levels, only the level the plan draws costs skinning. The record of a drawable of a coarser level only (Drawable.LODLevel) is posed the same way.
func (r *Renderer) poseSkinnedLevelRecord(pr *partRecord, writeGPU bool) {
	s, d, p := pr.skin, pr.drawable, pr.part
	if s.cpuCountedGen != r.gpuSkin.sweepGen {
		s.cpuCountedGen = r.gpuSkin.sweepGen
		r.countCPUSkinned(CPUSkinLODMaterial)
	}
	if writeGPU {
		_ = r.ensureCPUSkinMeshSlot(pr, 0)
	}
	r.poseSkinnedMesh(s, d, &p.Material, &p.Mesh, p.Skin, p.VertexColors, partMorphCached(p, &s.morphBase), pr.meshSlot, writeGPU)
}

// poseSkinnedMesh skins mesh as skinMeshCPU does and writes the vertices to mesh slot slot when writeGPU is set.
func (r *Renderer) poseSkinnedMesh(s *partSkinState, d *Drawable, mat *Material, mesh *render3d.Mesh, ps *PartSkin, colors []math3d.Vec4, mm *render3d.MorphMesh, slot uint32, writeGPU bool) {
	skinMeshCPU(s, d, mat, mesh, ps, mm)
	r.writeSkinnedMesh(s, mesh, colors, slot, writeGPU)
}

// skinNeeded reports whether s must be skinned again on the CPU for the joint matrices in s.joints, mm blended at d's weights, and a target mesh of vertCount vertices.
func skinNeeded(s *partSkinState, d *Drawable, mm *render3d.MorphMesh, vertCount int) bool {
	return !s.valid || len(s.pos) != vertCount || (mm != nil && s.morphGen != d.morphGen) || !slices.Equal(s.joints, s.posed)
}

// skinMeshCPU skins mesh, with the morph targets mm blended at d's weights first when mm is not nil, by the joint matrices in s.joints when they or the weights changed since s was last posed, and sets s.changed to whether it did. It touches only s, so parts are skinned in parallel.
func skinMeshCPU(s *partSkinState, d *Drawable, mat *Material, mesh *render3d.Mesh, ps *PartSkin, mm *render3d.MorphMesh) {
	s.changed = false
	if ps == nil || len(ps.Joints) != len(mesh.Positions) || len(ps.Weights) != len(mesh.Positions) {
		return
	}
	if !skinNeeded(s, d, mm, len(mesh.Positions)) {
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
		uv, col := s.morphUV[:0], s.morphCol[:0]
		s.morphUV, s.morphCol = nil, nil
		set := drawnUVSet(mesh, s.uvSet)
		if base := meshUVSet(&mm.Base, set); hasUVDeltas(mm, set) && len(base) == len(meshUVSet(mesh, set)) {
			s.morphUV = render3d.MorphTexCoords(uv, base, set, mm.Targets, d.morphWeights)
			setMeshUVSet(&morphed, set, s.morphUV)
		}
		if hasColorDeltas(mm, 0) && len(mm.Base.LinearColors) == len(mesh.Positions) {
			s.morphCol = render3d.MorphColors(col, mm.Base.LinearColors, 0, mm.Targets, d.morphWeights)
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
	} else {
		s.morphUV, s.morphCol = nil, nil
	}
	s.pos, s.nrm, s.bounds = skinMesh(s.pos, s.nrm, srcMesh, ps, s.joints)
	// Only a part whose material samples a tangent-space map has a tangent buffer to pose (uploadTangents), so tangents kept for export alone (#4101) are not skinned.
	if needsTangents(mat) {
		s.tan = skinTangents(s.tan, srcMesh, s.nrm, ps, s.joints)
	} else {
		s.tan = s.tan[:0]
	}
	s.posed = append(s.posed[:0], s.joints...)
	s.bonesPosed = false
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
	uvs := vertexUVs(mesh, s.uvSet)
	if len(s.morphUV) == len(uvs) && s.morphUV != nil {
		uvs = s.morphUV
	}
	if len(s.morphCol) == len(colors) && s.morphCol != nil {
		colors = s.morphCol
	}
	if w.gpu != nil {
		m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: uvs}
		s.verts = m.AppendVertexData(s.verts[:0])
	}
	if w.colored != nil {
		cm := render3d.ColoredMesh{Positions: s.pos, Normals: s.nrm, UVs: uvs, Colors: colors}
		s.coloredVerts = cm.AppendVertexData(s.coloredVerts[:0])
	}
	if w.outline != nil {
		m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: uvs, Indices: mesh.Indices}
		if smoothed, err := smoothOutlineNormalsInto(s.outlineNormals, m, w.outlineWeights); err == nil {
			s.outlineNormals = smoothed
			m.Normals = smoothed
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
			r.gpuSkin.vertexUploads++
		}
		s.written = w.gpu
		s.dirty = false
	}
	if w.colored != nil {
		if len(s.coloredVerts) > 0 {
			r.dev.WriteBuffer(w.colored.VertexBuffer(), 0, s.coloredVerts)
			r.gpuSkin.vertexUploads++
		}
		s.coloredWritten = w.colored
		s.coloredDirty = false
	}
	if w.outline != nil {
		if len(s.outlineVerts) > 0 {
			r.dev.WriteBuffer(w.outline.VertexBuffer(), 0, s.outlineVerts)
			r.gpuSkin.vertexUploads++
		}
		s.outlineWritten = w.outline
		s.outlineDirty = false
	}
	if w.tangents != nil {
		if uint64(len(s.tanVerts)) == w.tangents.Size() {
			r.dev.WriteBuffer(w.tangents, 0, s.tanVerts)
			r.gpuSkin.vertexUploads++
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

// skinJob is a part poseSkinnedParts skins in a frame, with the morph mesh blended into it first, or nil, and the encoding of its vertices for the GPU when encode is set. When gpu is set the GPU skins the part's vertices, and the job only measures their bounds, which poseSkinnedParts asks for when the drawable's node takes them (Skin.WorldSpace) or the joints give no box (skinReach).
type skinJob struct {
	pr     *partRecord
	mm     *render3d.MorphMesh
	encode bool
	gpu    bool
}

// skinRun is the jobs[lo:hi] of one drawable's visible skinned parts, which poseSkinnedParts poses or culls together; always reports that the run is posed whatever the view. synced reports that the drawable's records are culled by one box around them all (partRecord.lodSync), and box is that box, in the drawable's draw space: a part is then drawn when any of the box is in view, such as the corner of a rigid far card, so the box decides whether the parts are posed. The drawables of a lodGroup are culled by one box around them all, r.lodGroupBoxes, which decides in the same way.
type skinRun struct {
	lo, hi int
	d      *Drawable
	always bool
	synced bool
	box    math3d.AABB
}

// poseSkinnedParts poses, before anything reads their bounds, every visible skinned part that c says the frame can see, so the directional shadow fit, culling and probe sampling all see the pose. Parts of one drawable are posed or culled together, and a culled part keeps its last pose and reports its skinReach box as its bounds. A WorldSpace skin (ObjectDoc.Skin) is never culled: the renderer keeps its node's LocalBounds and any attached *scene3d.MeshCollider at the pose every frame wherever the camera looks, so gameplay raycasts against it follow the pose. The parts whose joints or morph weights moved are skinned, and their vertices encoded for the GPU, in parallel, each writing only its own partSkinState; the GPU writes and, for WorldSpace skins, the refresh of the skinned node's LocalBounds and collider when the pose or node transform changed stay on the calling goroutine.
func (r *Renderer) poseSkinnedParts(c *skinCuller, writeGPU bool) {
	r.skinPasses++
	r.skinnedParts, r.skinCulledParts = 0, 0
	r.cpuSkinnedParts, r.cpuSkinnedBy = 0, [CPUSkinReasonCount]int{}
	r.gpuSkin.sweepGen++
	if r.skinnedHandleCount == 0 {
		if writeGPU && (len(r.gpuSkin.states) > 0 || len(r.gpuSkin.bones) > 0) {
			for s := range r.gpuSkin.states {
				s.beginFrame()
			}
			for _, grp := range r.gpuSkin.bones {
				for _, bs := range grp.slots {
					if bs.boneTex != nil {
						bs.boneTex.BeginFrame()
					}
				}
			}
			r.sweepRemovedGPUSkinStates()
		}
		return
	}
	if writeGPU {
		for s := range r.gpuSkin.states {
			s.beginFrame()
		}
		for _, grp := range r.gpuSkin.bones {
			for _, bs := range grp.slots {
				if bs.boneTex != nil {
					bs.boneTex.BeginFrame()
				}
			}
		}
	}
	jobs, runs := r.skinJobs[:0], r.skinRuns[:0]
	clear(r.lodGroupBoxes)
	sharedJoints := r.skinJointScratch[:0]
	defer func() { r.skinJointScratch = sharedJoints[:0] }()
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		if len(he.skinnedRuns) == 0 {
			continue
		}
		for _, sr := range he.skinnedRuns {
			parts := he.parts[sr.start:sr.end]
			d := parts[0].drawable
			n := d.Node
			visible := n != nil && n.EffectiveVisible() && n.EffectiveEnabled()
			run := skinRun{lo: len(jobs), d: d, always: d.Skin != nil && d.Skin.WorldSpace, box: math3d.AABBEmpty()}
			jointsReady := false
			for i := range parts {
				pr := &parts[i]
				s := pr.skin
				run.synced = run.synced || pr.lodSync
				if s == nil {
					if pr.lodSync && visible {
						run.box = run.box.Union(r.partBounds(pr))
					}
					continue
				}
				s.lastSeenGen = r.gpuSkin.sweepGen
				if pr.lodSrc != nil {
					// The record of a coarser level with its own material is skinned only when the plan draws it (poseSkinnedLevelRecord), but the frame's joints already decide the winding its draw item takes (partMirrored).
					if visible {
						if !jointsReady {
							sharedJoints = d.Skin.JointMatrices(sharedJoints[:0], n)
							jointsReady = true
						}
						s.joints = append(s.joints[:0], sharedJoints...)
						keepListedJoints(s.joints, pr.part.skinJoints)
						if s.jointWeight == nil {
							s.jointWeight = skinWeightPerJoint(pr.part.Skin)
						}
						s.mirrored = jointsMirror(s.jointWeight, s.joints)
					}
					continue
				}
				s.culled, s.reachOK = false, false
				if !visible {
					continue
				}
				if !jointsReady {
					sharedJoints = d.Skin.JointMatrices(sharedJoints[:0], n)
					jointsReady = true
				}
				s.joints = append(s.joints[:0], sharedJoints...)
				mm := partMorphCached(pr.part, &s.morphBase)
				s.reach, s.reachOK = skinReach(s, pr.part, mm, d.morphWeights)
				run.box = run.box.Union(s.reach)
				if d.LODLevel() > 0 && s.reachOK {
					// A drawable of a coarser level only is skinned when the plan draws it (poseSkinnedLODs), as a level with its own material is; culled makes its reach stand for its bounds until then, and it casts no shadow.
					s.culled = true
					if s.jointWeight == nil {
						s.jointWeight = skinWeightPerJoint(pr.part.Skin)
					}
					s.mirrored = jointsMirror(s.jointWeight, s.joints)
					continue
				}
				jobs = append(jobs, skinJob{pr: pr, mm: mm})
				run.always = run.always || !s.reachOK
			}
			if d.lodGroup != nil && visible {
				r.addLODGroupBox(d.lodGroup, run.box.Transform(r.partWorldMatrix(&parts[0])))
			}
			if run.hi = len(jobs); run.hi > run.lo {
				runs = append(runs, run)
			}
		}
	}
	if writeGPU {
		r.sweepRemovedGPUSkinStates()
	}
	if c.dirMap != nil {
		// The single directional map's texels follow the box it is fitted to, which this frame's poses decide; every part's reach holds its pose, so the scene box with skinned parts at their reach holds the one prepare fits the map to.
		r.skinBoundsReach = true
		if bounds, ok := r.worldBounds(); ok {
			c.dirReach = max(c.dirReach, c.dirMap.reach(bounds))
		}
		r.skinBoundsReach = false
	}
	kept, vertices, reached := 0, 0, 0
	for _, run := range runs {
		seen := run.always
		var runWorld math3d.Mat4
		hasRunWorld := false
		if !seen && run.synced {
			runWorld = r.partWorldMatrix(jobs[run.lo].pr)
			hasRunWorld = true
			seen = c.sees(run.box.Transform(runWorld), run.d)
		}
		if !seen && run.d.lodGroup != nil {
			seen = c.sees(r.lodGroupBoxes[run.d.lodGroup], run.d)
		}
		if !seen {
			if !hasRunWorld {
				runWorld = r.partWorldMatrix(jobs[run.lo].pr)
			}
			for _, j := range jobs[run.lo:run.hi] {
				if c.sees(j.pr.skin.reach.Transform(runWorld), run.d) {
					seen = true
					break
				}
			}
		}
		for _, j := range jobs[run.lo:run.hi] {
			s := j.pr.skin
			if !seen {
				s.culled = true
				r.skinCulledParts++
				continue
			}
			reason := r.cpuSkinReason(j.pr)
			if reason == cpuSkinNone {
				gpuPosed, onGPU := false, false
				if writeGPU {
					if err := r.ensurePartGPUSkin(j.pr); err == nil {
						gpuPosed, onGPU = r.updatePartGPUSkin(j.pr), true
					}
				} else if s.gpuActive() {
					gpuPosed, onGPU = r.updatePartGPUSkinStateOnly(j.pr), true
				}
				if onGPU {
					s.byReach = s.reachOK && !run.d.Skin.WorldSpace
				}
				if gpuPosed && s.byReach {
					reached++
				} else if gpuPosed {
					j.gpu = true
					jobs[kept] = j
					kept++
					vertices += len(j.pr.part.Mesh.Positions)
				}
				if onGPU {
					continue
				}
				reason = CPUSkinDevice
			}
			r.countCPUSkinned(reason)
			if s.gpuMode {
				s.gpuMode = false
				s.valid = false
			}
			s.byReach = false
			if writeGPU {
				_ = r.ensureCPUSkinMeshSlot(j.pr, 0)
			}
			if !skinNeeded(s, run.d, j.mm, len(j.pr.part.Mesh.Positions)) {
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
	r.skinnedParts = len(jobs) + reached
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
		if len(he.skinnedRuns) == 0 {
			continue
		}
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
		for _, sr := range he.skinnedRuns {
			for pi := sr.start; pi < sr.end; pi++ {
				pr := &he.parts[pi]
				if pr.lodSrc != nil {
					continue
				}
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
				if !pr.skin.gpuActive() {
					if pr.skin.encoded {
						r.uploadSkinWrites(pr.skin)
					} else {
						r.writeSkinnedMesh(pr.skin, &pr.part.Mesh, pr.part.VertexColors, pr.meshSlot, writeGPU)
					}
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
				if !pr.skin.gpuActive() {
					deformedBuf = append(deformedBuf, pr.skin.pos)
				}
			}
			flushWorldSkin()
		}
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

// run skins j's part on the CPU (skinMeshCPU) and, when j.encode is set, encodes its vertices for the buffers in its writes. A GPU-skinned part only gets the bounds of its skinned vertices.
func (j skinJob) run() {
	p, s := j.pr.part, j.pr.skin
	if j.gpu {
		s.bounds = skinnedBounds(&p.Mesh, p.Skin, s.posed)
		return
	}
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
	n := min(len(rest), min(len(ps.Joints), len(ps.Weights)))
	preNorm := ps.normalized
	for i := range n {
		p := rest[i]
		w := ps.Weights[i]
		if !preNorm {
			w = render3d.NormalizeSkinWeights(w)
		}
		if w.X < 0 || w.Y < 0 || w.Z < 0 || w.W < 0 {
			return dst, false
		}
		js := ps.Joints[i]
		if w.X != 0 {
			j := int(js[0])
			for len(dst) <= j {
				dst = append(dst, math3d.AABBEmpty())
			}
			dst[j] = dst[j].ExpandPoint(p)
		}
		if w.Y != 0 {
			j := int(js[1])
			for len(dst) <= j {
				dst = append(dst, math3d.AABBEmpty())
			}
			dst[j] = dst[j].ExpandPoint(p)
		}
		if w.Z != 0 {
			j := int(js[2])
			for len(dst) <= j {
				dst = append(dst, math3d.AABBEmpty())
			}
			dst[j] = dst[j].ExpandPoint(p)
		}
		if w.W != 0 {
			j := int(js[3])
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
		Positions:   base.Positions,
		Normals:     base.Normals,
		UVs:         base.UVs,
		Joints:      p.Skin.Joints,
		Weights:     p.Skin.Weights,
		Indices:     base.Indices,
		JointCount:  len(d.Skin.Joints),
		Tangents:    base.Tangents,
		UV2s:        base.UV2s,
		ExtraUVs:    base.ExtraUVs,
		ExtraColors: base.ExtraColors,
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
//
// Like [render3d.NewGPUMorphTable], it returns gpu.ErrUnsupported on devices without [gpu.FormatRGBA32Float] textures; keep the CPU morph path there.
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

// gpuSkinRendererState holds Renderer's lazily-initialized GPU skinning layouts, pipelines, active part tracking, and upload counters.
type gpuSkinRendererState struct {
	drawLayout         *gpu.BindGroupLayout
	boneLayout         *gpu.BindGroupLayout
	pipes              [shadingCount][pipelineIDs]*gpu.Pipeline
	coloredPipes       [shadingCount][pipelineIDs]*gpu.Pipeline
	normalPipes        [litPipelineIDs]*gpu.Pipeline
	normalColoredPipes [litPipelineIDs]*gpu.Pipeline
	dirShadowPipes     [4]*gpu.Pipeline
	csmShadowPipe      *gpu.Pipeline
	spotShadowPipes    [4]*gpu.Pipeline
	pointShadowPipes   [4]*gpu.Pipeline
	meshes             map[gpuSkinMeshKey]*sharedGPUSkinMesh
	bones              map[*Skin]*gpuSkinBoneGroup
	states             map[*partSkinState]struct{}
	sweepGen           uint64
	vertexUploads      uint64
	boneUploads        uint64
}

// SkinVertexUploadCount returns the cumulative number of CPU-skinned vertex-buffer WriteBuffer uploads performed by r. When GPU skinning handles all skinned meshes, this stays 0 across pose updates.
func (r *Renderer) SkinVertexUploadCount() uint64 {
	if r == nil {
		return 0
	}
	return r.gpuSkin.vertexUploads
}

// SkinBoneUploadCount returns the cumulative number of compact GPU bone-texture uploads performed by r.
func (r *Renderer) SkinBoneUploadCount() uint64 {
	if r == nil {
		return 0
	}
	return r.gpuSkin.boneUploads
}

func (s *partSkinState) gpuActive() bool {
	return s != nil && s.gpuMode && s.gpuMesh != nil && s.gpuMesh.Valid() && s.boneTex != nil && s.boneTex.Valid()
}

func (s *partSkinState) beginFrame() {
	if s == nil {
		return
	}
	for _, bg := range s.retiredDrawGroups {
		if bg != nil {
			_ = bg.Close()
		}
	}
	s.retiredDrawGroups = s.retiredDrawGroups[:0]
}

func (r *Renderer) releaseGPUSkinBoneSlot(bs *gpuSkinBoneSlot) error {
	if bs == nil {
		return nil
	}
	bs.refs--
	if bs.refs > 0 {
		return nil
	}
	if grp, ok := r.gpuSkin.bones[bs.skin]; ok {
		for i, cur := range grp.slots {
			if cur == bs {
				grp.slots = slices.Delete(grp.slots, i, i+1)
				break
			}
		}
		if len(grp.slots) == 0 {
			delete(r.gpuSkin.bones, bs.skin)
		}
	}
	var err error
	if bs.boneTex != nil {
		err = bs.boneTex.Close()
		bs.boneTex = nil
	}
	return err
}

func (r *Renderer) acquireGPUSkinBoneSlot(s *partSkinState, skin *Skin, atWorld math3d.Mat4, objLabel string) (*gpuSkinBoneSlot, error) {
	if r.gpuSkin.bones == nil {
		r.gpuSkin.bones = make(map[*Skin]*gpuSkinBoneGroup)
	}
	grp := r.gpuSkin.bones[skin]
	if grp == nil {
		grp = &gpuSkinBoneGroup{}
		r.gpuSkin.bones[skin] = grp
	}
	gen := r.gpuSkin.sweepGen
	var chosen *gpuSkinBoneSlot
	// 1. Reuse a slot already claimed for this exact (skin, atWorld) in this frame.
	for _, bs := range grp.slots {
		if bs.frameGen == gen && bs.frameWorld == atWorld && bs.boneTex != nil && bs.boneTex.Valid() {
			chosen = bs
			break
		}
	}
	// 2. Otherwise keep the part's own slot from the previous frame if not claimed by a different transform this frame.
	if chosen == nil && s.boneSlot != nil && s.boneSlot.skin == skin && s.boneSlot.frameGen != gen && s.boneSlot.boneTex != nil && s.boneSlot.boneTex.Valid() {
		chosen = s.boneSlot
		chosen.frameGen = gen
		chosen.frameWorld = atWorld
	}
	// 3. Otherwise reuse any unclaimed valid slot of this skin.
	if chosen == nil {
		for _, bs := range grp.slots {
			if bs.frameGen != gen && bs.boneTex != nil && bs.boneTex.Valid() {
				chosen = bs
				chosen.frameGen = gen
				chosen.frameWorld = atWorld
				break
			}
		}
	}
	// 4. Otherwise allocate a new GPUBoneTexture for this skin (once per character in the common case).
	if chosen == nil {
		bt, err := render3d.NewGPUBoneTexture(nil, r.dev, render3d.BoneTextureOptions{
			Label:         fmt.Sprintf("%s.gpu_bones.%s", r.label, objLabel),
			JointCapacity: max(len(skin.Joints), 64),
			Retained:      r.opts.Retained,
		})
		if err != nil {
			return nil, err
		}
		chosen = &gpuSkinBoneSlot{
			skin:       skin,
			boneTex:    bt,
			frameGen:   gen,
			frameWorld: atWorld,
		}
		grp.slots = append(grp.slots, chosen)
	}
	if s.boneSlot != chosen {
		chosen.refs++
		if s.boneSlot != nil {
			_ = r.releaseGPUSkinBoneSlot(s.boneSlot)
		}
		s.boneSlot = chosen
		s.boneTex = chosen.boneTex
		s.bonesPosed = false
	} else {
		s.boneTex = chosen.boneTex
	}
	return chosen, nil
}

func (r *Renderer) releasePartSkinGPU(s *partSkinState) error {
	if s == nil {
		return nil
	}
	var err error
	for _, bg := range s.retiredDrawGroups {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	s.retiredDrawGroups = nil
	for i := range s.skinDraw {
		if s.skinDraw[i].bg != nil {
			err = errors.Join(err, s.skinDraw[i].bg.Close())
		}
		s.skinDraw[i] = gpuSkinDrawCache{}
	}
	for i, e := range s.lodGPUMeshes {
		if e != nil {
			err = errors.Join(err, r.releaseSharedGPUSkinMesh(e))
			s.lodGPUMeshes[i] = nil
		}
	}
	s.lodGPUMeshes = nil
	for _, o := range s.outlines {
		if o.entry != nil {
			err = errors.Join(err, r.releaseSharedGPUSkinMesh(o.entry))
		}
	}
	s.outlines = nil
	s.cutMesh = render3d.SkinnedShadowCutoutMesh{}
	if s.gpuMeshEntry != nil {
		err = errors.Join(err, r.releaseSharedGPUSkinMesh(s.gpuMeshEntry))
		s.gpuMeshEntry = nil
	}
	s.gpuMesh = nil
	if s.boneSlot != nil {
		err = errors.Join(err, r.releaseGPUSkinBoneSlot(s.boneSlot))
		s.boneSlot = nil
	}
	s.boneTex = nil
	if s.gpuMode {
		// The GPU path posed the part last, so its CPU vertices are not at the pose.
		s.valid = false
	}
	s.gpuMode, s.bonesPosed = false, false
	return err
}

func (r *Renderer) sweepRemovedGPUSkinStates() {
	if len(r.gpuSkin.states) == 0 {
		return
	}
	for s := range r.gpuSkin.states {
		if s.lastSeenGen != r.gpuSkin.sweepGen {
			_ = r.releasePartSkinGPU(s)
			delete(r.gpuSkin.states, s)
		}
	}
}

func (r *Renderer) closeGPUSkinResources() error {
	var err error
	for s := range r.gpuSkin.states {
		err = errors.Join(err, r.releasePartSkinGPU(s))
	}
	r.gpuSkin.states = nil
	for k, grp := range r.gpuSkin.bones {
		for _, bs := range grp.slots {
			if bs != nil && bs.boneTex != nil {
				err = errors.Join(err, bs.boneTex.Close())
				bs.boneTex = nil
			}
		}
		delete(r.gpuSkin.bones, k)
	}
	r.gpuSkin.bones = nil
	for k, e := range r.gpuSkin.meshes {
		if e != nil {
			if e.vUpload != nil {
				e.vUpload.Cancel()
				e.vUpload = nil
			}
			if e.iUpload != nil {
				e.iUpload.Cancel()
				e.iUpload = nil
			}
			if e.vBuf != nil {
				err = errors.Join(err, e.vBuf.Close())
				e.vBuf = nil
			}
			if e.iBuf != nil {
				err = errors.Join(err, e.iBuf.Close())
				e.iBuf = nil
			}
			if e.gpu != nil {
				r.residentBufferBytes -= min(r.residentBufferBytes, e.gpu.ByteSize())
				err = errors.Join(err, e.gpu.Close())
				e.gpu = nil
			}
		}
		delete(r.gpuSkin.meshes, k)
	}
	r.gpuSkin.meshes = nil
	for si := range r.gpuSkin.pipes {
		for _, p := range r.gpuSkin.pipes[si] {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	for si := range r.gpuSkin.coloredPipes {
		for _, p := range r.gpuSkin.coloredPipes[si] {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	for _, p := range r.gpuSkin.normalPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.gpuSkin.normalColoredPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.gpuSkin.dirShadowPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	if r.gpuSkin.csmShadowPipe != nil {
		err = errors.Join(err, r.gpuSkin.csmShadowPipe.Close())
		r.gpuSkin.csmShadowPipe = nil
	}
	for _, p := range r.gpuSkin.spotShadowPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.gpuSkin.pointShadowPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	if r.gpuSkin.drawLayout != nil {
		err = errors.Join(err, r.gpuSkin.drawLayout.Close())
		r.gpuSkin.drawLayout = nil
	}
	if r.gpuSkin.boneLayout != nil {
		err = errors.Join(err, r.gpuSkin.boneLayout.Close())
		r.gpuSkin.boneLayout = nil
	}
	r.gpuSkin = gpuSkinRendererState{}
	return err
}

func hasNodeMeshCollider(n *scene3d.Node) bool {
	if n == nil {
		return false
	}
	_, ok := n.Collider.(*scene3d.MeshCollider)
	return ok
}

func partToFullSkinnedMesh(mesh *render3d.Mesh, ps *PartSkin, vertexColors []math3d.Vec4, jointCount int) render3d.SkinnedMesh {
	sm := render3d.SkinnedMesh{
		Positions:    mesh.Positions,
		Normals:      mesh.Normals,
		UVs:          mesh.UVs,
		Joints:       ps.Joints,
		Weights:      ps.Weights,
		Indices:      mesh.Indices,
		JointCount:   jointCount,
		Colors:       mesh.Colors,
		LinearColors: mesh.LinearColors,
		Tangents:     mesh.Tangents,
		UV2s:         mesh.UV2s,
		ExtraUVs:     mesh.ExtraUVs,
		ExtraColors:  mesh.ExtraColors,
	}
	if len(vertexColors) == len(mesh.Positions) {
		sm.LinearColors = vertexColors
	}
	return sm
}

func gpuSkinNormF32(v float32) uint32 {
	if v == 0 {
		return 0
	}
	return math.Float32bits(v)
}

func gpuSkinFNVMix(h, x uint64) uint64 {
	const prime = 1099511628211
	h ^= x
	h *= prime
	return h
}

func gpuSkinHashPartSkin(ps *PartSkin, vertCount int) uint64 {
	h := uint64(14695981039346656037)
	h = gpuSkinFNVMix(h, uint64(vertCount))
	if ps == nil {
		return h
	}
	h = gpuSkinFNVMix(h, uint64(len(ps.Joints)))
	for _, j := range ps.Joints {
		packed := uint64(j[0]) | uint64(j[1])<<16 | uint64(j[2])<<32 | uint64(j[3])<<48
		h = gpuSkinFNVMix(h, packed)
	}
	h = gpuSkinFNVMix(h, uint64(len(ps.Weights)))
	for _, w := range ps.Weights {
		lo := uint64(gpuSkinNormF32(w.X)) | uint64(gpuSkinNormF32(w.Y))<<32
		hi := uint64(gpuSkinNormF32(w.Z)) | uint64(gpuSkinNormF32(w.W))<<32
		h = gpuSkinFNVMix(h, lo)
		h = gpuSkinFNVMix(h, hi)
	}
	return h
}

func gpuSkinHashFloat32s(vs []float32) uint64 {
	if len(vs) == 0 {
		return 0
	}
	h := uint64(14695981039346656037)
	h = gpuSkinFNVMix(h, uint64(len(vs)))
	for _, v := range vs {
		h = gpuSkinFNVMix(h, uint64(gpuSkinNormF32(v)))
	}
	return h
}

func gpuSkinHashVec4s(vs []math3d.Vec4) uint64 {
	if len(vs) == 0 {
		return 0
	}
	h := uint64(14695981039346656037)
	h = gpuSkinFNVMix(h, uint64(len(vs)))
	for _, v := range vs {
		lo := uint64(gpuSkinNormF32(v.X)) | uint64(gpuSkinNormF32(v.Y))<<32
		hi := uint64(gpuSkinNormF32(v.Z)) | uint64(gpuSkinNormF32(v.W))<<32
		h = gpuSkinFNVMix(h, lo)
		h = gpuSkinFNVMix(h, hi)
	}
	return h
}

func (r *Renderer) makeGPUSkinMeshKey(pr *partRecord, li int, mesh *render3d.Mesh, ps *PartSkin, vertexColors []math3d.Vec4, outline bool, outCh ColorChannel, outWeights []float32) gpuSkinMeshKey {
	var (
		mk     meshKey
		meshID uint32
	)
	if li == 0 {
		mk, meshID = pr.part.meshKey, pr.part.MeshID
	} else {
		lv := &pr.part.LODs[li]
		mk, meshID = lv.meshKey, lv.MeshID
	}
	colored := !outline && len(vertexColors) == len(mesh.Positions) && len(vertexColors) > 0
	var colorHash uint64
	if colored {
		colorHash = gpuSkinHashVec4s(vertexColors)
	}
	k := gpuSkinMeshKey{
		uvSet:          pr.skin.uvSet,
		colored:        colored,
		hasTangents:    !outline && len(mesh.Tangents) == len(mesh.Positions) && len(mesh.Tangents) > 0,
		outline:        outline,
		outlineChannel: outCh,
		outlineHash:    gpuSkinHashFloat32s(outWeights),
		skinJointCount: len(pr.drawable.Skin.Joints),
		skinHash:       gpuSkinHashPartSkin(ps, len(mesh.Positions)),
		colorHash:      colorHash,
		indexed:        len(mesh.Indices) > 0,
	}
	switch {
	case mk.valid:
		k.canonical = mk
	case pr.built != nil && pr.built.Meshes > 0:
		k.manualBuilt = pr.built
		k.manualID = meshID
	default:
		k.manualPart = pr.part
		k.manualLOD = li
	}
	return k
}

func (r *Renderer) partNeedsShadowCutout(p *Part) bool {
	if p == nil {
		return false
	}
	if r.dirShadow == nil && r.csm == nil && r.spotShadow == nil && r.pointShadow == nil {
		return false
	}
	if drawBlendModePtr(&p.Material) == render3d.BlendAlphaMask {
		return true
	}
	if r.clip.planes.ClipShadows && r.clip.planes.Active() {
		return true
	}
	return p.Material.ClipPlanes != nil && p.Material.ClipPlanes.ClipShadows && p.Material.ClipPlanes.Active()
}

func (r *Renderer) promoteSharedGPUSkinMeshToFull(e *sharedGPUSkinMesh, build func() (render3d.SkinnedMesh, error)) error {
	if e == nil || e.gpu == nil || e.gpu.full != nil {
		return nil
	}
	sm, err := build()
	if err != nil {
		return err
	}
	full, err := render3d.UploadFullSkinnedMesh(nil, r.dev, sm, render3d.MeshUpload{
		Label:    e.label,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return err
	}
	oldSize := e.gpu.ByteSize()
	_ = e.gpu.Close()
	r.residentBufferBytes -= min(r.residentBufferBytes, oldSize)
	*e.gpu = gpuSkinMesh{full: full}
	r.residentBufferBytes += e.gpu.ByteSize()
	return nil
}

func (r *Renderer) ensurePartGPUSkinFullMesh(pr *partRecord) *render3d.GPUFullSkinnedMesh {
	if pr == nil || pr.skin == nil || pr.skin.gpuMesh == nil {
		return nil
	}
	if pr.skin.gpuMesh.full != nil {
		return pr.skin.gpuMesh.full
	}
	if pr.part == nil || pr.part.dropped != nil || pr.skin.gpuMeshEntry == nil {
		return nil
	}
	err := r.promoteSharedGPUSkinMeshToFull(pr.skin.gpuMeshEntry, func() (render3d.SkinnedMesh, error) {
		mesh := withVertexUVs(pr.part.Mesh, pr.skin.uvSet)
		return partToFullSkinnedMesh(&mesh, pr.part.Skin, pr.part.VertexColors, len(pr.drawable.Skin.Joints)), nil
	})
	if err != nil {
		return nil
	}
	pr.skin.gpuMesh = pr.skin.gpuMeshEntry.gpu
	return pr.skin.gpuMesh.full
}

func (r *Renderer) finishSharedGPUSkinMeshReady(e *sharedGPUSkinMesh, gm *gpuSkinMesh) {
	e.gpu = gm
	e.state = resReady
	e.stage = nil
	e.cutoutBuild = nil
	r.residentBufferBytes += gm.ByteSize()
	hooks := e.onReadyHooks
	e.onReadyHooks = nil
	for _, fn := range hooks {
		if fn != nil {
			fn()
		}
	}
	waiters := e.waiters
	e.waiters = nil
	for _, w := range waiters {
		r.completeHandleWaiter(w)
	}
}

func (r *Renderer) failSharedGPUSkinMesh(e *sharedGPUSkinMesh, err error) {
	if e.vUpload != nil {
		e.vUpload.Cancel()
		e.vUpload = nil
	}
	if e.iUpload != nil {
		e.iUpload.Cancel()
		e.iUpload = nil
	}
	if e.vBuf != nil {
		_ = e.vBuf.Close()
		e.vBuf = nil
	}
	if e.iBuf != nil {
		_ = e.iBuf.Close()
		e.iBuf = nil
	}
	e.stage = nil
	e.cutoutBuild = nil
	e.onReadyHooks = nil
	e.state = resFailed
	e.err = err
	if cur, ok := r.gpuSkin.meshes[e.key]; ok && cur == e {
		delete(r.gpuSkin.meshes, e.key)
	}
	waiters := e.waiters
	e.waiters = nil
	for _, w := range waiters {
		r.failHandleWaiter(w, err)
	}
}

func (r *Renderer) onGPUSkinBufferUploaded(e *sharedGPUSkinMesh, isIndex bool, buf *gpu.Buffer, err error) {
	if isIndex {
		e.iUpload = nil
	} else {
		e.vUpload = nil
	}
	if r.closed || r.cam == nil || e.refs <= 0 || e.state != resPending {
		if buf != nil {
			_ = buf.Close()
		}
		return
	}
	if err != nil {
		if buf != nil {
			_ = buf.Close()
		}
		r.failSharedGPUSkinMesh(e, err)
		return
	}
	if isIndex {
		e.iBuf = buf
	} else {
		e.vBuf = buf
	}
	e.pendingBufs--
	if e.pendingBufs > 0 {
		return
	}
	stage := e.stage
	var gm *gpuSkinMesh
	if e.needsCutout && stage != nil && stage.cutoutSM != nil {
		full, fErr := render3d.UploadFullSkinnedMesh(nil, r.dev, *stage.cutoutSM, render3d.MeshUpload{
			Label:    e.label,
			Retained: r.opts.Retained,
		})
		if e.vBuf != nil {
			_ = e.vBuf.Close()
			e.vBuf = nil
		}
		if e.iBuf != nil {
			_ = e.iBuf.Close()
			e.iBuf = nil
		}
		if fErr != nil {
			r.failSharedGPUSkinMesh(e, fErr)
			return
		}
		gm = &gpuSkinMesh{full: full}
	} else if e.needsCutout && e.cutoutBuild != nil {
		sm, bErr := e.cutoutBuild()
		if bErr == nil {
			full, fErr := render3d.UploadFullSkinnedMesh(nil, r.dev, sm, render3d.MeshUpload{
				Label:    e.label,
				Retained: r.opts.Retained,
			})
			if fErr == nil {
				if e.vBuf != nil {
					_ = e.vBuf.Close()
					e.vBuf = nil
				}
				if e.iBuf != nil {
					_ = e.iBuf.Close()
					e.iBuf = nil
				}
				gm = &gpuSkinMesh{full: full}
			} else {
				bErr = fErr
			}
		}
		if bErr != nil {
			r.failSharedGPUSkinMesh(e, bErr)
			return
		}
	} else {
		gm = &gpuSkinMesh{
			vertices:    e.vBuf,
			indices:     e.iBuf,
			indexFormat: stage.indexFormat,
			vertexCount: stage.vertexCount,
			indexCount:  stage.indexCount,
		}
		e.vBuf = nil
		e.iBuf = nil
	}
	r.finishSharedGPUSkinMeshReady(e, gm)
}

func (r *Renderer) acquireSharedGPUSkinMesh(key gpuSkinMeshKey, label string, build func() (render3d.SkinnedMesh, error)) (*sharedGPUSkinMesh, error) {
	e, _, err := r.acquireSharedGPUSkinMeshAsync(key, label, false, handleRef{}, false, build, nil)
	return e, err
}

func (r *Renderer) acquireSharedGPUSkinMeshAsync(key gpuSkinMeshKey, label string, needsCutout bool, waiter handleRef, allowAsync bool, build func() (render3d.SkinnedMesh, error), onReady func()) (*sharedGPUSkinMesh, int, error) {
	if r.gpuSkin.meshes == nil {
		r.gpuSkin.meshes = make(map[gpuSkinMeshKey]*sharedGPUSkinMesh)
	}
	if e, ok := r.gpuSkin.meshes[key]; ok && e != nil && e.state != resFailed {
		if e.state == resReady && e.gpu != nil && e.gpu.Valid() {
			if needsCutout && e.gpu.full == nil {
				if err := r.promoteSharedGPUSkinMeshToFull(e, build); err != nil {
					return nil, 0, err
				}
			}
			e.refs++
			if onReady != nil {
				onReady()
			}
			return e, 0, nil
		}
		if e.state == resPending {
			if !allowAsync || r.uploader == nil {
				// Caller needs this shared mesh synchronously right now: upload immediately and complete all waiters.
				sm, err := build()
				if err != nil {
					return nil, 0, err
				}
				full, err := render3d.UploadFullSkinnedMesh(nil, r.dev, sm, render3d.MeshUpload{
					Label:    label,
					Retained: r.opts.Retained,
				})
				if err != nil {
					return nil, 0, err
				}
				e.refs++
				vUp, iUp := e.vUpload, e.iUpload
				e.vUpload, e.iUpload = nil, nil
				if e.vBuf != nil {
					_ = e.vBuf.Close()
					e.vBuf = nil
				}
				if e.iBuf != nil {
					_ = e.iBuf.Close()
					e.iBuf = nil
				}
				if onReady != nil {
					e.onReadyHooks = append(e.onReadyHooks, onReady)
				}
				r.finishSharedGPUSkinMeshReady(e, &gpuSkinMesh{full: full})
				if vUp != nil {
					vUp.Cancel()
				}
				if iUp != nil {
					iUp.Cancel()
				}
				return e, 0, nil
			}
			e.refs++
			if needsCutout {
				e.needsCutout = true
				if e.cutoutBuild == nil {
					e.cutoutBuild = build
				}
			}
			e.waiters = append(e.waiters, waiter)
			if onReady != nil {
				e.onReadyHooks = append(e.onReadyHooks, onReady)
			}
			return e, 1, nil
		}
	}

	if !allowAsync || r.uploader == nil {
		sm, err := build()
		if err != nil {
			return nil, 0, err
		}
		full, err := render3d.UploadFullSkinnedMesh(nil, r.dev, sm, render3d.MeshUpload{
			Label:    label,
			Retained: r.opts.Retained,
		})
		if err != nil {
			return nil, 0, err
		}
		e := &sharedGPUSkinMesh{
			key:   key,
			label: label,
			gpu:   &gpuSkinMesh{full: full},
			refs:  1,
			state: resReady,
		}
		r.gpuSkin.meshes[key] = e
		r.residentBufferBytes += e.gpu.ByteSize()
		if onReady != nil {
			onReady()
		}
		return e, 0, nil
	}

	// Stream vertex and optional index buffers incrementally through r.uploader.QueueRawBuffer
	// within BytesPerFrame so NewRenderer / Add never stall synchronously on GPU-skinned uploads.
	stage := &gpuSkinAsyncStage{}
	e := &sharedGPUSkinMesh{
		key:         key,
		label:       label,
		refs:        1,
		state:       resPending,
		stage:       stage,
		needsCutout: needsCutout,
		pendingBufs: 1,
	}
	if needsCutout {
		e.cutoutBuild = build
	}
	// Determine whether the mesh is indexed without running full packing on the UI thread:
	// pre-check via a lightweight probe or check index count once stage.prepare runs.
	// Since indexed vs non-indexed is known cheaply from the Part / PartLOD Mesh, we check
	// via a quick helper before queueing the index buffer upload.
	indexed := key.indexed
	if indexed {
		e.pendingBufs = 2
	}
	r.gpuSkin.meshes[key] = e
	retained := r.opts.Retained
	keepCutout := needsCutout

	e.vUpload = r.uploader.QueueRawBuffer(
		context.Background(),
		render3d.PriorityNormal,
		func(ctx context.Context) (render3d.RawBufferUpload, error) {
			if err := stage.prepare(build, keepCutout); err != nil {
				return render3d.RawBufferUpload{}, err
			}
			return render3d.RawBufferUpload{
				Label:    label + " vertices",
				Usage:    gpu.UsageVertex,
				Data:     stage.vBytes,
				Retained: retained,
			}, nil
		},
		func(buf *gpu.Buffer, uploadErr error) {
			r.onGPUSkinBufferUploaded(e, false, buf, uploadErr)
		},
	)
	if indexed && e.state == resPending {
		e.iUpload = r.uploader.QueueRawBuffer(
			context.Background(),
			render3d.PriorityNormal,
			func(ctx context.Context) (render3d.RawBufferUpload, error) {
				if err := stage.prepare(build, keepCutout); err != nil {
					return render3d.RawBufferUpload{}, err
				}
				return render3d.RawBufferUpload{
					Label:    label + " indices",
					Usage:    gpu.UsageIndex,
					Data:     stage.iBytes,
					Retained: retained,
				}, nil
			},
			func(buf *gpu.Buffer, uploadErr error) {
				r.onGPUSkinBufferUploaded(e, true, buf, uploadErr)
			},
		)
	}

	if e.state == resFailed {
		failErr := e.err
		_ = r.releaseSharedGPUSkinMesh(e)
		return nil, 0, failErr
	}
	if e.state == resReady {
		if onReady != nil {
			onReady()
		}
		return e, 0, nil
	}
	e.waiters = append(e.waiters, waiter)
	if onReady != nil {
		e.onReadyHooks = append(e.onReadyHooks, onReady)
	}
	return e, 1, nil
}

func (r *Renderer) releaseSharedGPUSkinMesh(e *sharedGPUSkinMesh) error {
	if e == nil {
		return nil
	}
	e.refs--
	if e.refs > 0 {
		return nil
	}
	if cur, ok := r.gpuSkin.meshes[e.key]; ok && cur == e {
		delete(r.gpuSkin.meshes, e.key)
	}
	e.waiters = nil
	e.onReadyHooks = nil
	e.stage = nil
	e.cutoutBuild = nil
	var err error
	if e.vUpload != nil {
		e.vUpload.Cancel()
		e.vUpload = nil
	}
	if e.iUpload != nil {
		e.iUpload.Cancel()
		e.iUpload = nil
	}
	if e.vBuf != nil {
		err = errors.Join(err, e.vBuf.Close())
		e.vBuf = nil
	}
	if e.iBuf != nil {
		err = errors.Join(err, e.iBuf.Close())
		e.iBuf = nil
	}
	if e.gpu == nil {
		return err
	}
	r.residentBufferBytes -= min(r.residentBufferBytes, e.gpu.ByteSize())
	err = errors.Join(err, e.gpu.Close())
	e.gpu = nil
	return err
}

func markPartCPUSkinRequired(p, lodSrc *Part, level, item int) {
	if p != nil {
		p.cpuSkinRequired = true
		for li := range p.LODs {
			p.LODs[li].cpuSkinRequired = true
			for x := range p.LODs[li].Extra {
				p.LODs[li].Extra[x].cpuSkinRequired = true
			}
		}
	}
	if lodSrc != nil && level > 0 && level < len(lodSrc.LODs) {
		if item > 0 && item-1 < len(lodSrc.LODs[level].Extra) {
			lodSrc.LODs[level].Extra[item-1].cpuSkinRequired = true
		} else {
			lodSrc.LODs[level].cpuSkinRequired = true
		}
	}
}

// ensurePartGPUSkinMesh acquires the shared immutable GPU-skinned mesh for pr's base level.
func (r *Renderer) ensurePartGPUSkinMesh(pr *partRecord) error {
	_, err := r.ensurePartGPUSkinMeshAsync(pr, handleRef{}, false, nil)
	return err
}

func (r *Renderer) ensurePartGPUSkinMeshAsync(pr *partRecord, waiter handleRef, allowAsync bool, onReady func()) (int, error) {
	s := pr.skin
	if s.gpuMeshEntry != nil && s.gpuMeshEntry.valid() {
		s.gpuMesh = s.gpuMeshEntry.gpu
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	if pr.part.dropped != nil {
		return 0, ErrDataDropped
	}
	key := r.makeGPUSkinMeshKey(pr, 0, &pr.part.Mesh, pr.part.Skin, pr.part.VertexColors, false, ColorChannelNone, nil)
	if s.gpuMeshEntry != nil && s.gpuMeshEntry.key == key && s.gpuMeshEntry.valid() {
		s.gpuMesh = s.gpuMeshEntry.gpu
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	restMesh := pr.part.Mesh
	partSkin := pr.part.Skin
	colors := pr.part.VertexColors
	jointCount := len(pr.drawable.Skin.Joints)
	uvSet := s.uvSet
	needsCutout := r.partNeedsShadowCutout(pr.part)
	var entry *sharedGPUSkinMesh
	hook := func() {
		if entry != nil && entry.gpu != nil {
			s.gpuMesh = entry.gpu
		}
		if onReady != nil {
			onReady()
		}
	}
	var pending int
	var err error
	entry, pending, err = r.acquireSharedGPUSkinMeshAsync(
		key,
		fmt.Sprintf("%s.gpu_skin.%s", r.label, pr.drawable.Object),
		needsCutout,
		waiter,
		allowAsync,
		func() (render3d.SkinnedMesh, error) {
			mesh := withVertexUVs(restMesh, uvSet)
			return partToFullSkinnedMesh(&mesh, partSkin, colors, jointCount), nil
		},
		hook,
	)
	if err != nil {
		return 0, err
	}
	if old := s.gpuMeshEntry; old != nil {
		_ = r.releaseSharedGPUSkinMesh(old)
	}
	s.gpuMeshEntry = entry
	if entry.valid() {
		s.gpuMesh = entry.gpu
	}
	return pending, nil
}

// preacquirePartGPUSkin uploads or queues (via SceneUploader / Uploader) the shared GPU-skinned
// base mesh, outline mesh, and coarser GPU-skinned LOD meshes during NewRenderer / Add so Frame 1
// incurs zero skinned-mesh upload stalls. It also precomputes rest-pose reach boxes and joint
// weights while CPU skin slices are intact so Built.DropUploadedData can safely reclaim them.
func (r *Renderer) preacquirePartGPUSkin(pr *partRecord, waiter handleRef, allowAsync bool) (int, error) {
	s, d, p := pr.skin, pr.drawable, pr.part
	if s == nil || d == nil || d.Skin == nil || p == nil || p.Skin == nil {
		return 0, nil
	}
	// Precompute jointRest bounds and per-joint weights while p.Skin is guaranteed resident,
	// so skinReach and finishPartGPUSkinState never need to read p.Skin after DropUploadedData.
	if len(p.Mesh.Positions) > 0 {
		s.jointRest, s.restReach = jointRestBounds(s.jointRest[:0], p.Mesh.Positions, p.Skin)
		s.restSrc, s.restLen = &p.Mesh.Positions[0], len(p.Mesh.Positions)
	} else {
		s.restReach = true
	}
	s.jointWeight = skinWeightPerJoint(p.Skin)

	canDrop := !d.Skin.WorldSpace && s.restReach
	if !canDrop {
		markPartCPUSkinRequired(p, nil, 0, 0)
	}
	waiterLive := func() bool {
		if int(waiter.slot) >= len(r.handles) {
			return false
		}
		he := &r.handles[waiter.slot]
		return he.alive && he.gen == waiter.gen
	}

	totalPending := 0

	// Base level 0 mesh + optional outline.
	baseRem := 1
	if pr.hasOutline {
		baseRem = 2
	}
	markBaseReady := func() {
		baseRem--
		if baseRem == 0 && canDrop && waiterLive() {
			p.gpuSkinUploaded = true
		}
	}
	pend, err := r.ensurePartGPUSkinMeshAsync(pr, waiter, allowAsync, markBaseReady)
	if err != nil {
		return 0, err
	}
	totalPending += pend
	if pr.hasOutline {
		outPend, err := r.ensureGPUSkinOutlineAsync(pr, 0, waiter, allowAsync, markBaseReady)
		if err != nil {
			return 0, err
		}
		totalPending += outPend
	}

	// Preacquire/stream coarser GPU-skinned LOD levels and their outlines so LOD switches
	// never stall and DropUploadedData can safely reclaim LOD CPU attributes too.
	for li := 1; li < len(p.LODs); li++ {
		lv := &p.LODs[li]
		if lv.Skin == nil || !p.drawsLOD(li) {
			continue
		}
		lodIdx := li
		lodRem := 1
		if pr.hasOutline {
			lodRem = 2
		}
		markLODReady := func() {
			lodRem--
			if lodRem == 0 && canDrop && waiterLive() {
				p.LODs[lodIdx].gpuSkinUploaded = true
			}
		}
		lPend, err := r.ensureGPUSkinnedLODMeshAsync(pr, lodIdx, waiter, allowAsync, markLODReady)
		if err != nil {
			return 0, err
		}
		totalPending += lPend
		if pr.hasOutline {
			loPend, err := r.ensureGPUSkinOutlineAsync(pr, lodIdx, waiter, allowAsync, markLODReady)
			if err != nil {
				return 0, err
			}
			totalPending += loPend
		}
	}

	return totalPending, nil
}

func (r *Renderer) ensurePartGPUSkin(pr *partRecord) error {
	s := pr.skin
	if err := r.ensurePartGPUSkinMesh(pr); err != nil {
		return err
	}
	if r.gpuSkin.states == nil {
		r.gpuSkin.states = make(map[*partSkinState]struct{})
	}
	atWorld := math3d.Mat4Identity()
	if !pr.drawable.Skin.WorldSpace {
		atWorld = drawableWorldMatrix(pr.drawable)
	}
	if _, err := r.acquireGPUSkinBoneSlot(s, pr.drawable.Skin, atWorld, pr.drawable.Object); err != nil {
		return err
	}
	r.gpuSkin.states[s] = struct{}{}
	if err := r.ensureGPUSkinOutline(pr, 0); err != nil {
		return err
	}
	s.gpuMode = true
	return nil
}

func partHasLODMorph(p *Part) bool {
	if p == nil {
		return false
	}
	for i := range p.LODs {
		// A rigid level is drawn by a record of its own, whose targets do not involve the skinned one.
		if p.LODs[i].morph != nil && p.LODs[i].Skin != nil {
			return true
		}
	}
	return false
}

func (pr *partRecord) isUnskinnedLOD(lod int) bool {
	return pr != nil && pr.part != nil && lod > 0 && lod < len(pr.part.LODs) && pr.part.LODs[lod].Skin == nil
}

func (r *Renderer) ensureGPUSkinnedLODMesh(pr *partRecord, li int) error {
	_, err := r.ensureGPUSkinnedLODMeshAsync(pr, li, handleRef{}, false, nil)
	return err
}

func (r *Renderer) ensureGPUSkinnedLODMeshAsync(pr *partRecord, li int, waiter handleRef, allowAsync bool, onReady func()) (int, error) {
	s := pr.skin
	if li <= 0 || li >= len(pr.part.LODs) {
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	if li < len(s.lodGPUMeshes) && s.lodGPUMeshes[li] != nil && s.lodGPUMeshes[li].valid() {
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	if pr.part.dropped != nil {
		return 0, ErrDataDropped
	}
	lv := &pr.part.LODs[li]
	if lv.Skin == nil {
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	if len(s.lodGPUMeshes) <= li {
		grown := make([]*sharedGPUSkinMesh, len(pr.part.LODs))
		copy(grown, s.lodGPUMeshes)
		s.lodGPUMeshes = grown
	}
	key := r.makeGPUSkinMeshKey(pr, li, &lv.Mesh, lv.Skin, lv.VertexColors, false, ColorChannelNone, nil)
	if cur := s.lodGPUMeshes[li]; cur != nil && cur.key == key && cur.valid() {
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	restMesh := lv.Mesh
	partSkin := lv.Skin
	colors := lv.VertexColors
	jointCount := len(pr.drawable.Skin.Joints)
	uvSet := s.uvSet
	entry, pending, err := r.acquireSharedGPUSkinMeshAsync(
		key,
		fmt.Sprintf("%s.gpu_skin.%s.lod%d", r.label, pr.drawable.Object, li),
		false,
		waiter,
		allowAsync,
		func() (render3d.SkinnedMesh, error) {
			mesh := withVertexUVs(restMesh, uvSet)
			return partToFullSkinnedMesh(&mesh, partSkin, colors, jointCount), nil
		},
		onReady,
	)
	if err != nil {
		return 0, err
	}
	if old := s.lodGPUMeshes[li]; old != nil {
		_ = r.releaseSharedGPUSkinMesh(old)
	}
	s.lodGPUMeshes[li] = entry
	return pending, nil
}

// ensureCPUSkinMeshSlot lazily allocates mutable CPU-skinning vertex buffers
// (sm.gpu / sm.colored / sm.tangents / sm.outlineGPU) into a deferred skinned
// mesh slot when runtime state switches a GPU-skinned part back to CPU skinning.
func (r *Renderer) ensureCPUSkinMeshSlot(pr *partRecord, li int) error {
	if pr.part != nil {
		if err := pr.part.checkNotDropped(); err != nil {
			return err
		}
	}
	slot := pr.meshSlot
	mesh, colors := &pr.part.Mesh, pr.part.VertexColors
	if li > 0 {
		if li >= len(pr.lodSlots) || li >= len(pr.part.LODs) {
			return nil
		}
		slot = pr.lodSlots[li]
		mesh, colors = &pr.part.LODs[li].Mesh, pr.part.LODs[li].VertexColors
	}
	if int(slot) >= len(r.meshes) {
		return nil
	}
	sm := r.meshes[slot]
	if sm == nil || !sm.deferredSkin {
		return nil
	}
	meshUV := withVertexUVs(*mesh, pr.uvSet)
	partColored := drawsVertexColors(pr.part)
	tangents := needsTangents(&pr.part.Material)
	if tangents && sm.tangents == nil {
		tb, err := r.uploadTangents(slot, meshUV)
		if err != nil {
			return err
		}
		sm.tangents = tb
	}
	if partColored {
		cm := render3d.ColoredMesh{
			Positions: meshUV.Positions,
			Normals:   meshUV.Normals,
			UVs:       meshUV.UVs,
			Colors:    colors,
			Indices:   meshUV.Indices,
		}
		gcm, err := render3d.UploadColoredMesh(nil, r.dev, cm, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
			Retained: r.opts.Retained,
		})
		if err != nil {
			r.releaseTangents(sm)
			return err
		}
		sm.colored = gcm
		r.residentBufferBytes += gcm.ByteSize()
	} else {
		gm, err := render3d.UploadMesh(nil, r.dev, meshUV, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
			Retained: r.opts.Retained,
		})
		if err != nil {
			r.releaseTangents(sm)
			return err
		}
		sm.gpu = gm
		r.residentBufferBytes += gm.ByteSize()
	}
	if pr.hasOutline {
		weights := outlineVertexWeights(colors, outlineChannel(&pr.part.Material, true), len(meshUV.Positions))
		if _, err := r.acquireMeshOutline(pr.drawable.Object, sm, meshUV, weights, handleRef{}, false); err != nil {
			if sm.colored != nil {
				r.residentBufferBytes -= min(r.residentBufferBytes, sm.colored.ByteSize())
				_ = sm.colored.Close()
				sm.colored = nil
			}
			if sm.gpu != nil {
				r.residentBufferBytes -= min(r.residentBufferBytes, sm.gpu.ByteSize())
				_ = sm.gpu.Close()
				sm.gpu = nil
			}
			r.releaseTangents(sm)
			return err
		}
		// Match outlineRefs to sm.refs so releaseMesh decrements outlineRefs cleanly for every LOD referencing this slot.
		sm.outlineRefs = sm.refs
	}
	sm.deferredSkin = false
	return nil
}

// updatePartGPUSkin uploads the frame's joint matrices of pr to its shared bone texture once per character when they moved or the texture does not hold them yet, and reports whether it posed the part, whose bounds the caller then measures (skinJob.run).
func (r *Renderer) updatePartGPUSkin(pr *partRecord) bool {
	s := pr.skin
	s.changed = false
	bs := s.boneSlot
	if bs == nil || bs.boneTex == nil {
		return false
	}
	if !bs.valid || !slices.Equal(s.joints, bs.posed) {
		if err := bs.boneTex.Update(r.dev, s.joints); err != nil {
			return false
		}
		r.gpuSkin.boneUploads++
		bs.posed = append(bs.posed[:0], s.joints...)
		bs.valid = true
	}
	if s.valid && s.bonesPosed && slices.Equal(s.joints, s.posed) {
		return false
	}
	r.finishPartGPUSkinState(pr)
	s.bonesPosed = true
	return true
}

// updatePartGPUSkinStateOnly poses pr for a frame that writes nothing to the GPU, leaving its bone texture behind the pose.
func (r *Renderer) updatePartGPUSkinStateOnly(pr *partRecord) bool {
	s := pr.skin
	s.changed = false
	if s.valid && slices.Equal(s.joints, s.posed) {
		return false
	}
	r.finishPartGPUSkinState(pr)
	s.bonesPosed = false
	return true
}

func (r *Renderer) finishPartGPUSkinState(pr *partRecord) {
	s := pr.skin
	s.posed = append(s.posed[:0], s.joints...)
	if s.jointWeight == nil {
		s.jointWeight = skinWeightPerJoint(pr.part.Skin)
	}
	s.mirrored = jointsMirror(s.jointWeight, s.joints)
	s.valid = true
	s.changed = true
}

func (r *Renderer) ensureGPUSkinDrawLayout() (*gpu.BindGroupLayout, error) {
	if r.gpuSkin.drawLayout != nil && r.gpuSkin.drawLayout.Valid() {
		return r.gpuSkin.drawLayout, nil
	}
	var err error
	r.gpuSkin.drawLayout, err = r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: r.label + ".skin_draw",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 6, Visibility: gpu.StageVertex, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 7, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
		},
	})
	return r.gpuSkin.drawLayout, err
}

func (r *Renderer) ensureGPUSkinBoneLayout() (*gpu.BindGroupLayout, error) {
	if r.gpuSkin.boneLayout != nil && r.gpuSkin.boneLayout.Valid() {
		return r.gpuSkin.boneLayout, nil
	}
	var err error
	r.gpuSkin.boneLayout, err = render3d.BoneTextureBindGroupLayout(nil, r.dev)
	return r.gpuSkin.boneLayout, err
}

func (r *Renderer) ensurePartGPUSkinDrawGroup(s *partSkinState, pd *partDraw, slot int) (*gpu.BindGroup, error) {
	return r.ensurePartGPUSkinDrawGroupWithClip(s, pd, slot, false)
}

func (r *Renderer) ensurePartGPUSkinDrawGroupWithClip(s *partSkinState, pd *partDraw, slot int, clip bool) (*gpu.BindGroup, error) {
	if slot < 0 || slot >= len(s.skinDraw) {
		slot = 0
	}
	drawBuf := pd.drawBuf
	if clip {
		if pd.clip == nil || pd.clip.drawBuf == nil {
			return nil, errors.New("scenemodel: missing clip draw uniform buffer for skinned part")
		}
		drawBuf = pd.clip.drawBuf
	}
	c := &s.skinDraw[slot]
	gen := s.boneTex.TextureGeneration()
	if c.bg != nil && c.bg.Valid() &&
		c.drawBuf == drawBuf &&
		c.probeBuf == pd.probeBuf &&
		c.tex0 == pd.tex0 &&
		c.tex1 == pd.tex1 &&
		c.texSky == pd.texSky &&
		c.boneTex == s.boneTex &&
		c.boneGen == gen {
		return c.bg, nil
	}
	layout, err := r.ensureGPUSkinDrawLayout()
	if err != nil {
		return nil, err
	}
	bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  r.label + ".skin_draw.bg",
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			// The whole buffer: a cel-shaded part's shader reads the fields after the ones every part has.
			{Binding: 0, Buffer: drawBuf, Size: drawBuf.Size()},
			{Binding: 1, Buffer: pd.probeBuf, Size: render3d.ProbeIBLUniformSize},
			{Binding: 2, Texture: pd.tex0},
			{Binding: 3, Texture: pd.tex1},
			{Binding: 4, Texture: pd.texSky},
			{Binding: 5, Sampler: r.dummyCube.Sampler()},
			{Binding: 6, Buffer: s.boneTex.UniformBuffer(), Size: render3d.BoneTextureUniformSize},
			{Binding: 7, Texture: s.boneTex.Texture()},
		},
	})
	if err != nil {
		return nil, err
	}
	if c.bg != nil {
		s.retiredDrawGroups = append(s.retiredDrawGroups, c.bg)
	}
	*c = gpuSkinDrawCache{
		bg:       bg,
		drawBuf:  drawBuf,
		probeBuf: pd.probeBuf,
		tex0:     pd.tex0,
		tex1:     pd.tex1,
		texSky:   pd.texSky,
		boneTex:  s.boneTex,
		boneGen:  gen,
	}
	return bg, nil
}

// skinSceneShaderWGSL converts any scenemodel rigid or normal-mapped scene shader into its GPU-skinned variant reading FullSkinnedVertexLayout and GPUBoneTexture at @group(2) bindings 6 and 7.
func skinSceneShaderWGSL(src string, colored, normalMapped bool) (string, error) {
	const pbrDrawDecl = "@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;\n"
	if !strings.Contains(src, pbrDrawDecl) {
		return "", fmt.Errorf("scenemodel: gpu skin shader missing pbr_draw binding")
	}
	boneWGSL := render3d.BoneTextureWGSLAt(render3d.PBRDrawGroup, 6, 7)
	stripBone := []string{
		"bone_skin_position_at",
		"bone_skin_normal_at",
		"bone_skin_tangent_at",
		"bone_skin_position",
		"bone_skin_normal",
		"bone_skin_tangent",
	}
	if !normalMapped {
		stripBone = append(stripBone, "bone_skin_transform_tangent")
	}
	boneWGSL = stripWGSLFunctions(boneWGSL, stripBone...)
	src = strings.Replace(src, pbrDrawDecl, pbrDrawDecl+"\n"+boneWGSL+"\n", 1)

	var oldVertexIn string
	switch {
	case colored && normalMapped:
		oldVertexIn = "struct VertexIn {\n\t@location(0) pos: vec3<f32>,\n\t@location(1) normal: vec3<f32>,\n\t@location(2) uv: vec2<f32>,\n\t@location(3) color: vec4<f32>,\n\t@location(4) tangent: vec4<f32>,\n}"
	case colored:
		oldVertexIn = "struct VertexIn {\n\t@location(0) pos: vec3<f32>,\n\t@location(1) normal: vec3<f32>,\n\t@location(2) uv: vec2<f32>,\n\t@location(3) color: vec4<f32>,\n}"
	case normalMapped:
		oldVertexIn = "struct VertexIn {\n\t@location(0) pos: vec3<f32>,\n\t@location(1) normal: vec3<f32>,\n\t@location(2) uv: vec2<f32>,\n\t@location(3) tangent: vec4<f32>,\n}"
	default:
		oldVertexIn = "struct VertexIn {\n\t@location(0) pos: vec3<f32>,\n\t@location(1) normal: vec3<f32>,\n\t@location(2) uv: vec2<f32>,\n}"
	}
	const newVertexIn = `struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
	@location(5) tangent: vec4<f32>,
	@location(6) color: vec4<f32>,
	@location(7) uv2: vec2<f32>,
}`
	if !strings.Contains(src, oldVertexIn) {
		return "", fmt.Errorf("scenemodel: gpu skin shader missing VertexIn")
	}
	src = strings.Replace(src, oldVertexIn, newVertexIn, 1)

	const oldWorld = "\tlet world = pbr_draw.model * vec4<f32>(in.pos, 1.0);\n"
	const newWorld = `	let skin_m = bone_skin_blend_matrix(in.joints, in.weights, skin_bones.meta.y);
	let posed_pos = (skin_m * vec4<f32>(in.pos, 1.0)).xyz;
	let posed_nrm = bone_skin_transform_normal(skin_m, in.normal);
	let world = pbr_draw.model * vec4<f32>(posed_pos, 1.0);
`
	if !strings.Contains(src, oldWorld) {
		return "", fmt.Errorf("scenemodel: gpu skin shader missing world transform")
	}
	src = strings.Replace(src, oldWorld, newWorld, 1)

	const oldNormal = "\tout.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;\n"
	const newNormal = "\tout.world_normal = (pbr_draw.normal_matrix * vec4<f32>(posed_nrm, 0.0)).xyz;\n"
	if !strings.Contains(src, oldNormal) {
		return "", fmt.Errorf("scenemodel: gpu skin shader missing world_normal")
	}
	src = strings.Replace(src, oldNormal, newNormal, 1)

	const oldLocalPos = "\tout.local_pos = in.pos;\n"
	const oldLocalNrm = "\tout.local_normal = in.normal;\n"
	src = strings.Replace(src, oldLocalPos, "\tout.local_pos = posed_pos;\n", 1)
	src = strings.Replace(src, oldLocalNrm, "\tout.local_normal = posed_nrm;\n", 1)

	if normalMapped {
		const oldTan = "\tout.world_tangent = vec4<f32>((pbr_draw.model * vec4<f32>(in.tangent.xyz * u_sign, 0.0)).xyz, in.tangent.w * u_sign * v_sign * det_sign);\n"
		const newTan = "\tlet posed_tan = bone_skin_transform_tangent(skin_m, in.tangent, posed_nrm);\n\tout.world_tangent = vec4<f32>((pbr_draw.model * vec4<f32>(posed_tan.xyz * u_sign, 0.0)).xyz, posed_tan.w * u_sign * v_sign * det_sign);\n"
		if !strings.Contains(src, oldTan) {
			return "", fmt.Errorf("scenemodel: gpu skin normal-mapped shader missing world_tangent")
		}
		src = strings.Replace(src, oldTan, newTan, 1)
	}
	return src, nil
}

func (r *Renderer) ensureGPUSkinPipeline(s Shading, id uint32, colored, normalMapped bool) (*gpu.Pipeline, error) {
	if normalMapped && s == ShadingLit && id&unlitPipeline == 0 {
		idx := litPipeIndex(id)
		if colored {
			if p := r.gpuSkin.normalColoredPipes[idx]; p != nil {
				return p, nil
			}
		} else {
			if p := r.gpuSkin.normalPipes[idx]; p != nil {
				return p, nil
			}
		}
	} else if colored {
		if p := r.gpuSkin.coloredPipes[s][id]; p != nil {
			return p, nil
		}
	} else {
		if p := r.gpuSkin.pipes[s][id]; p != nil {
			return p, nil
		}
	}

	drawLayout, err := r.ensureGPUSkinDrawLayout()
	if err != nil {
		return nil, err
	}
	fallback := r.clustered != nil && r.clustered.IsFallback()
	litSrc, litSuffix, unlitSrc, unlitSuffix := sceneShaders(s, fallback, r.opts.LinearOutput, colored)
	src, suffix := litSrc, litSuffix
	if s == ShadingLit && id&unlitPipeline != 0 {
		src, suffix = unlitSrc, unlitSuffix
		normalMapped = false
	}
	if normalMapped {
		src, err = applyNormalMapWGSLEdits(src, colored)
		if err != nil {
			return nil, err
		}
		suffix += ".normalmap"
	}
	src, err = skinSceneShaderWGSL(src, colored, normalMapped)
	if err != nil {
		return nil, err
	}
	var mod *gpu.ShaderModule
	if s == ShadingLit && id&unlitPipeline == 0 {
		mod, err = r.litShaderModule(src)
	} else {
		mod, err = r.nonLitShaderModule(src)
	}
	if err != nil {
		return nil, fmt.Errorf("scenemodel: compile gpu skin shader: %w", err)
	}

	colorFormat := r.colorFormatFor(s)
	sampleCount := r.sampleCountFor(s)
	depthFormat := r.opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	matLayout := r.texLayout
	if normalMapped {
		matLayout = r.normalTexLayout
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = drawLayout
	layouts[BaseColorGroup] = matLayout

	frontFace := gpu.FrontCCW
	if id&mirroredPipeline != 0 {
		frontFace = gpu.FrontCW
	}
	blend := id&2 != 0
	cull, depth := pipelineState(int(id), depthFormat)
	target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
	if blend {
		target.Blend = gpu.BlendAlpha()
	}
	pipe, err := r.createPartPipeline(gpu.PipelineDesc{
		Label:         fmt.Sprintf("%s.gpu_skin.pipeline.%d%s", r.label, id, suffix),
		Layouts:       layouts,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.FullSkinnedVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		DepthStencil:  depth,
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   sampleCount,
		Retained:      r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	if normalMapped {
		idx := litPipeIndex(id)
		if colored {
			r.gpuSkin.normalColoredPipes[idx] = pipe
		} else {
			r.gpuSkin.normalPipes[idx] = pipe
		}
	} else if colored {
		r.gpuSkin.coloredPipes[s][id] = pipe
	} else {
		r.gpuSkin.pipes[s][id] = pipe
	}
	return pipe, nil
}

func (r *Renderer) drawGPUSkinnedResolved(pass *gpu.RenderPass, st *drawState, pr *partRecord, pd *partDraw, mat *sharedMaterial, rd render3d.ResolvedDraw) {
	s := pr.skin
	mesh := s.meshFor(rd.LODIndex)
	if mesh == nil || !mesh.Valid() || s.boneTex == nil || !s.boneTex.Valid() {
		return
	}
	isColored := rd.PipelineID&coloredPipelineBit != 0
	isNormal := rd.PipelineID&normalMapPipelineBit != 0 && r.shading == ShadingLit && mat.normal != nil && mat.normal.group != nil
	id := rd.PipelineID &^ (normalMapPipelineBit | coloredPipelineBit | toonPipelineBit | featurePipelineBit)
	if id&unlitPipeline != 0 {
		isNormal = false
	}
	matGroup := mat.group
	if rd.PipelineID&toonPipelineBit != 0 && r.shading == ShadingLit && !isNormal {
		if toon, group := r.toonPartPipeline(pr, isColored, id); toon != nil {
			if group != nil {
				matGroup = group
			}
			drawPipe, drawBG := r.skinnedPassDraw(pr, pd, rd, toon)
			if drawPipe == nil || drawBG == nil {
				return
			}
			st.setLightGroup(pass, r.sceneGroup)
			if !st.setPartPipeline(pass, drawPipe, &pr.part.Material) {
				return
			}
			s.bindDraw(pass, render3d.PBRDrawGroup, drawBG)
			pass.SetBindGroup(BaseColorGroup, matGroup)
			mesh.Draw(pass)
			return
		}
	}
	pipe, err := r.ensureGPUSkinPipeline(r.shading, id, isColored, isNormal)
	if err != nil || pipe == nil {
		return
	}
	drawSlot := 0
	if rd.LODSecondary {
		drawSlot = 1
	}
	clip := r.partDrawPreparedClip(pd)
	drawBG, err := r.ensurePartGPUSkinDrawGroupWithClip(s, pd, drawSlot, clip)
	if err != nil || drawBG == nil {
		return
	}
	if isNormal {
		matGroup = mat.normal.group
	}
	drawPipe := r.partPipeline(pipe, &pr.part.Material)
	if clip {
		drawPipe = r.clippedPipeline(drawPipe)
	}
	if drawPipe == nil {
		return
	}
	st.setLightGroup(pass, r.sceneGroup)
	if !st.setPartPipeline(pass, drawPipe, &pr.part.Material) {
		return
	}
	s.bindDraw(pass, render3d.PBRDrawGroup, drawBG)
	pass.SetBindGroup(BaseColorGroup, matGroup)
	mesh.Draw(pass)
}

func (r *Renderer) gpuSkinShadowCaster(i int) *partSkinState {
	it := &r.items[i]
	if it.PipelineID == fogVolumePipelineID {
		return nil
	}
	hSlot, pIdx := splitDrawItemID(it.ID)
	if hSlot < 0 || hSlot >= len(r.handles) {
		return nil
	}
	he := &r.handles[hSlot]
	if !he.alive || !he.ready || he.preparedSeq != r.planSeq || pIdx >= len(he.parts) {
		return nil
	}
	pr := &he.parts[pIdx]
	if pr.skin == nil || pr.skin.culled || !pr.skin.gpuActive() {
		return nil
	}
	blend := it.Blend
	if pr.trans && pr.part != nil {
		blend = drawBlendModePtr(&pr.part.Material)
	}
	if blend == render3d.BlendAlphaBlend || !it.Shadow.CastsShadow() {
		return nil
	}
	return pr.skin
}

func shadowPipeKey(mode render3d.ShadowMode, mirrored bool) (idx int, cull gpu.CullMode, front gpu.FrontFace) {
	cull = gpu.CullBack
	if mode == render3d.ShadowDoubleSided {
		cull = gpu.CullNone
		idx |= 1
	}
	front = gpu.FrontCCW
	if mirrored {
		front = gpu.FrontCW
		idx |= 2
	}
	return idx, cull, front
}

// localShadowPipeKey picks the cull mode and winding of a GPU-skinned spot or point caster as the map's own depth pipelines do: the map's configured cull mode with no rasterizer depth bias, no culling for a double-sided caster, and clockwise winding for a mirrored one when the map culls.
func localShadowPipeKey(mapCull gpu.CullMode, mode render3d.ShadowMode, mirrored bool) (idx int, cull gpu.CullMode, front gpu.FrontFace) {
	if mapCull == gpu.CullNone || mode.DoubleSided() {
		return 1, gpu.CullNone, gpu.FrontCCW
	}
	if mirrored {
		return 2, mapCull, gpu.FrontCW
	}
	return 0, mapCull, gpu.FrontCCW
}

func (r *Renderer) drawGPUSkinnedDirShadow(pass *gpu.RenderPass, s *partSkinState, model math3d.Mat4, mode render3d.ShadowMode, mirrored bool) bool {
	idx, cull, front := shadowPipeKey(mode, mirrored)
	pipe := r.gpuSkin.dirShadowPipes[idx]
	if pipe == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return false
		}
		pipe, err = render3d.NewScalableSkinnedShadowPipeline(nil, r.dev, r.dirShadow.CasterLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               fmt.Sprintf("%s.gpu_skin.dir_shadow.%d", r.label, idx),
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            cull,
			FrontFace:           front,
			DepthBias:           2,
			DepthBiasSlopeScale: 2,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return false
		}
		r.gpuSkin.dirShadowPipes[idx] = pipe
	}
	return r.dirShadow.DrawScalableSkinnedCaster(pass, pipe, s.gpuMesh, s.boneTex, model)
}

func (r *Renderer) drawGPUSkinnedCSMShadow(pass *gpu.RenderPass, s *partSkinState, model math3d.Mat4) bool {
	pipe := r.gpuSkin.csmShadowPipe
	if pipe == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return false
		}
		pipe, err = render3d.NewCascadedScalableSkinnedShadowPipeline(nil, r.dev, r.csm.CascadeLayout(), r.csm.CasterModelLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               r.label + ".gpu_skin.csm_shadow",
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            gpu.CullNone,
			FrontFace:           gpu.FrontCCW,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return false
		}
		r.gpuSkin.csmShadowPipe = pipe
	}
	return r.csm.DrawScalableSkinnedCaster(pass, pipe, s.gpuMesh, s.boneTex, model)
}

func (r *Renderer) drawGPUSkinnedSpotShadow(pass *gpu.RenderPass, s *partSkinState, model math3d.Mat4, mode render3d.ShadowMode, mirrored bool) bool {
	idx, cull, front := localShadowPipeKey(r.spotShadow.Config().CullMode, mode, mirrored)
	pipe := r.gpuSkin.spotShadowPipes[idx]
	if pipe == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return false
		}
		pipe, err = render3d.NewLocalScalableSkinnedShadowPipeline(nil, r.dev, r.spotShadow.CasterLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               fmt.Sprintf("%s.gpu_skin.spot_shadow.%d", r.label, idx),
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            cull,
			FrontFace:           front,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return false
		}
		r.gpuSkin.spotShadowPipes[idx] = pipe
	}
	return r.spotShadow.DrawScalableSkinnedCaster(pass, pipe, s.gpuMesh, s.boneTex, model)
}

func (r *Renderer) drawGPUSkinnedPointShadow(pass *gpu.RenderPass, s *partSkinState, model math3d.Mat4, mode render3d.ShadowMode, mirrored bool) bool {
	idx, cull, front := localShadowPipeKey(r.pointShadow.Config().CullMode, mode, mirrored)
	pipe := r.gpuSkin.pointShadowPipes[idx]
	if pipe == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return false
		}
		pipe, err = render3d.NewLocalScalableSkinnedShadowPipeline(nil, r.dev, r.pointShadow.CasterLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               fmt.Sprintf("%s.gpu_skin.point_shadow.%d", r.label, idx),
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            cull,
			FrontFace:           front,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return false
		}
		r.gpuSkin.pointShadowPipes[idx] = pipe
	}
	return r.pointShadow.DrawScalableSkinnedCaster(pass, pipe, s.gpuMesh, s.boneTex, model)
}
