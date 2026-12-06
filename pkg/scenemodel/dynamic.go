package scenemodel

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Handle identifies a set of drawables added to a Renderer with Renderer.Add.
// Pass it to Renderer.Remove to release its per-part GPU buffers and decrement
// the reference counts on any shared meshes, textures and materials it uses.
// The zero Handle is invalid: Ready returns false, Err returns nil and Remove
// is a no-op.
type Handle struct {
	r    *Renderer
	slot uint32
	gen  uint32
}

// Valid reports whether h refers to a live, unremoved entry on an open Renderer.
func (h Handle) Valid() bool {
	if h.r == nil || h.gen == 0 || h.r.closed || h.r.cam == nil {
		return false
	}
	if int(h.slot) >= len(h.r.handles) {
		return false
	}
	he := &h.r.handles[h.slot]
	return he.alive && !he.isBase && he.gen == h.gen
}

// Ready reports whether every GPU mesh and texture needed by h has finished
// uploading and h's drawables are included in Prepare and Draw. It returns
// false for a zero, removed, failed or closed-renderer handle, or while an
// Uploader-backed Add is still streaming.
func (h Handle) Ready() bool {
	if !h.Valid() {
		return false
	}
	return h.r.handles[h.slot].ready
}

// Err returns the asynchronous upload error if an Uploader-backed upload for h
// failed, or nil while uploading, once ready, or for an invalid handle.
func (h Handle) Err() error {
	if !h.Valid() {
		return nil
	}
	return h.r.handles[h.slot].err
}

type resState uint8

const (
	resPending resState = iota
	resReady
	resFailed
)

type handleRef struct {
	slot uint32
	gen  uint32
}

type meshResKey struct {
	canonical   meshKey
	manualBuilt *Built
	manualID    uint32
}

type materialResKey struct {
	canonical   materialKey
	manualBuilt *Built
	manualID    uint32
}

type textureResKey struct {
	canonical textureKey
	manualPtr *Texture
}

func makeMeshResKey(b *Built, mk meshKey, localID uint32) meshResKey {
	if mk.valid {
		return meshResKey{canonical: mk}
	}
	return meshResKey{manualBuilt: b, manualID: localID}
}

func makeMaterialResKey(b *Built, mk materialKey, localID uint32) materialResKey {
	if mk.valid {
		return materialResKey{canonical: mk}
	}
	return materialResKey{manualBuilt: b, manualID: localID}
}

func makeTextureResKey(t *Texture) textureResKey {
	if t.key.valid {
		return textureResKey{canonical: t.key}
	}
	return textureResKey{manualPtr: t}
}

type sharedMesh struct {
	key            meshResKey
	slot           uint32
	gpu            *render3d.GPUMesh
	refs           int
	state          resState
	err            error
	upload         *render3d.UploadHandle
	waiters        []handleRef
	outlineGPU     *render3d.GPUMesh
	outlineRefs    int
	outlineState   resState
	outlineErr     error
	outlineUpload  *render3d.UploadHandle
	outlineWaiters []handleRef
}

type sharedTexture struct {
	key     textureResKey
	gpu     *render3d.GPUTexture
	refs    int
	state   resState
	err     error
	upload  *render3d.UploadHandle
	waiters []*sharedMaterial
}

type sharedSampler struct {
	opts render3d.SamplerOptions
	gpu  *render3d.GPUSampler
	refs int
}

type sharedMaterial struct {
	key          materialResKey
	slot         uint32
	group        *gpu.BindGroup
	outlineBuf   *gpu.Buffer
	outlineGroup *gpu.BindGroup
	tex          *sharedTexture // nil when using r.white
	sampler      *sharedSampler // nil when using r.defaultSampler
	refs         int
	state        resState
	err          error
	waiters      []handleRef
}

type partRecord struct {
	drawable   *Drawable
	part       *Part
	objIdx     uint64
	meshSlot   uint32
	matSlot    uint32
	hasOutline bool
	lodSlots   []uint32
	lodLevels  []render3d.LODLevel
	triangles  uint32
	vertices   uint32
	draw       partDraw
	// lmMesh and lmMat are the handle's lightmap mesh and material the part draws with when draw.lm is set.
	lmMesh *render3d.GPULightmapMesh
	lmMat  *render3d.GPUMaterial
}

type handleEntry struct {
	gen           uint32
	isBase        bool
	alive         bool
	ready         bool
	pending       int
	err           error
	activeIdx     int // index in r.activeHandles, or -1
	preparedSeq   uint64
	drawableCount int
	parts         []partRecord
	occluders     []Occluder
	// lmMeshes, lmMaterials, lmTextures and lmSamplers are the GPU resources setupHandleLightmaps made for the handle's baked lightmap parts.
	lmMeshes    []*render3d.GPULightmapMesh
	lmMaterials []*render3d.GPUMaterial
	lmTextures  []*render3d.GPUTexture
	lmSamplers  []*render3d.GPUSampler
}

// initSharedResources initializes the fallback white texture, default sampler and
// resource sharing maps owned by r.
func (r *Renderer) initSharedResources(label string, retained bool) error {
	white := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	white.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	var err error
	if r.white, err = render3d.UploadTexture(nil, r.dev, white, render3d.TextureUpload{
		Label:    label + ".white",
		SRGB:     true,
		Retained: retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: white texture: %w", err)
	}
	r.residentTextureBytes += r.white.ByteSize()

	sampOpts := render3d.SamplerLinearRepeat()
	sampOpts.Retained = retained
	if r.defaultSampler, err = render3d.NewGPUSampler(nil, r.dev, sampOpts); err != nil {
		return fmt.Errorf("scenemodel: sampler: %w", err)
	}

	r.meshByKey = make(map[meshResKey]uint32)
	r.matByKey = make(map[materialResKey]uint32)
	r.textures = make(map[textureResKey]*sharedTexture)
	r.samplers = make(map[render3d.SamplerOptions]*sharedSampler)
	return nil
}

// Add registers b's drawables (and any occluders) with r so they appear on the
// next frame. Meshes, textures and materials already resident in r (keyed by
// the same primitive, model path, material and texture keys Build uses) are
// shared and reference-counted instead of re-uploaded.
//
// When RendererOptions.Uploader is configured, meshes and textures not already
// resident are queued on the uploader so large prefabs do not stall the frame;
// Add returns before those parts appear and Handle.Ready reports when they do.
// When all resources are already resident or no Uploader is configured, the
// returned Handle is ready immediately.
//
// On any error, Add rolls back every buffer, texture and reference it acquired
// and leaves r unchanged.
func (r *Renderer) Add(b *Built) (Handle, error) {
	if r == nil || r.closed || r.cam == nil {
		return Handle{}, errors.New("scenemodel: Add on a closed renderer")
	}
	if b == nil {
		return Handle{}, errors.New("scenemodel: nil Built")
	}
	slot, gen, err := r.registerBuilt(b, false, r.uploader != nil)
	if err != nil {
		return Handle{}, err
	}
	return Handle{r: r, slot: slot, gen: gen}, nil
}

// Remove removes the drawables (and any occluders) added under h, immediately
// releasing their per-part GPU uniform buffers and bind groups and decrementing
// reference counts on shared meshes, textures, samplers and material bind
// groups (freeing any whose last user was removed, and canceling in-flight
// uploads that no other handle waits on).
//
// Remove is safe and idempotent on a zero, already-removed, foreign or
// closed-renderer Handle.
func (r *Renderer) Remove(h Handle) {
	if r == nil || r.closed || r.cam == nil || h.r != r || h.gen == 0 {
		return
	}
	if int(h.slot) >= len(r.handles) {
		return
	}
	he := &r.handles[h.slot]
	if !he.alive || he.isBase || he.gen != h.gen {
		return
	}
	r.releaseHandle(h.slot)
}

// DrawableCount returns the number of live ready drawables currently registered
// in r (from the initial Built and all ready, unremoved Handles added via Add).
func (r *Renderer) DrawableCount() int {
	if r == nil || r.closed || r.cam == nil {
		return 0
	}
	return r.liveDrawables
}

func (r *Renderer) allocHandleSlot(isBase bool) (uint32, uint32) {
	if !isBase && len(r.freeHandles) > 0 {
		last := len(r.freeHandles) - 1
		slot := r.freeHandles[last]
		r.freeHandles = r.freeHandles[:last]
		he := &r.handles[slot]
		he.gen++
		if he.gen == 0 {
			he.gen = 1
		}
		he.alive = true
		he.isBase = false
		he.ready = false
		he.pending = 0
		he.err = nil
		he.activeIdx = -1
		he.preparedSeq = 0
		he.drawableCount = 0
		he.parts = he.parts[:0]
		he.occluders = he.occluders[:0]
		return slot, he.gen
	}
	slot := uint32(len(r.handles))
	gen := uint32(1)
	if isBase {
		gen = 0
	}
	r.handles = append(r.handles, handleEntry{
		gen:       gen,
		isBase:    isBase,
		alive:     true,
		activeIdx: -1,
	})
	return slot, gen
}

func (r *Renderer) activateHandle(slot uint32) {
	he := &r.handles[slot]
	if !he.alive || he.ready {
		return
	}
	he.ready = true
	he.activeIdx = len(r.activeHandles)
	r.activeHandles = append(r.activeHandles, slot)
	r.liveDrawables += he.drawableCount
}

func (r *Renderer) deactivateHandle(slot uint32) {
	he := &r.handles[slot]
	if !he.ready || he.activeIdx < 0 {
		return
	}
	idx := he.activeIdx
	lastIdx := len(r.activeHandles) - 1
	if idx != lastIdx {
		moved := r.activeHandles[lastIdx]
		r.activeHandles[idx] = moved
		r.handles[moved].activeIdx = idx
	}
	r.activeHandles = r.activeHandles[:lastIdx]
	he.activeIdx = -1
	he.ready = false
	r.liveDrawables -= he.drawableCount
}

func (r *Renderer) releaseHandle(slot uint32) {
	he := &r.handles[slot]
	if !he.alive {
		return
	}
	r.deactivateHandle(slot)
	for i := range he.parts {
		r.releasePart(&he.parts[i])
	}
	clear(he.parts)
	he.parts = he.parts[:0]
	r.releaseHandleLightmaps(he)
	clear(he.occluders)
	he.occluders = he.occluders[:0]
	he.drawableCount = 0
	he.pending = 0
	he.preparedSeq = 0
	he.err = nil
	he.alive = false
	if !he.isBase {
		he.gen++
		if he.gen == 0 {
			he.gen = 1
		}
		r.freeHandles = append(r.freeHandles, slot)
	}
}

func (r *Renderer) registerBuilt(b *Built, isBase, allowAsync bool) (uint32, uint32, error) {
	slot, gen := r.allocHandleSlot(isBase)
	ref := handleRef{slot: slot, gen: gen}

	totalParts := 0
	for _, d := range b.Drawables {
		if d != nil {
			totalParts += len(d.Parts)
		}
	}

	he := &r.handles[slot]
	if cap(he.parts) < totalParts {
		he.parts = make([]partRecord, 0, totalParts)
	} else {
		he.parts = he.parts[:0]
	}

	var zeroProbe render3d.ProbeIBLUniform
	zeroProbe.Encode(r.probeScratch[:])
	skyTex := r.dummyCube.Texture()
	if r.iblCube != nil {
		skyTex = r.iblCube.Texture()
	}

	rollback := func(err error) (uint32, uint32, error) {
		r.releaseHandle(slot)
		return 0, 0, err
	}

	drawableCount := 0
	for di, d := range b.Drawables {
		if d == nil {
			continue
		}
		if d.Node == nil && len(d.Parts) > 0 {
			return rollback(fmt.Errorf("scenemodel: object %q drawable %d has a nil node", d.Object, di))
		}
		drawableCount++
		objIdx := r.internObjectName(d.Object)
		for pi := range d.Parts {
			p := &d.Parts[pi]
			if !p.meshKey.valid && b.Meshes > 0 && int(p.MeshID) >= b.Meshes {
				return rollback(fmt.Errorf("scenemodel: object %q mesh ID %d is out of range for %d meshes", d.Object, p.MeshID, b.Meshes))
			}
			if !p.materialKey.valid && b.Materials > 0 && int(p.MaterialID) >= b.Materials {
				return rollback(fmt.Errorf("scenemodel: object %q material ID %d is out of range for %d materials", d.Object, p.MaterialID, b.Materials))
			}

			hasOutline := p.Material.HasOutline() && !r.opts.DisableOutlines

			matKey := makeMaterialResKey(b, p.materialKey, p.MaterialID)
			matSlot, matPending, err := r.acquireMaterial(d.Object, matKey, &p.Material, ref, allowAsync)
			if err != nil {
				return rollback(err)
			}

			meshKeyVal := makeMeshResKey(b, p.meshKey, p.MeshID)
			meshSlot, meshPending, err := r.acquireMesh(d.Object, meshKeyVal, p.Mesh, hasOutline, ref, allowAsync)
			if err != nil {
				r.releaseMaterial(matSlot)
				return rollback(err)
			}

			var lodSlots []uint32
			var lodLevels []render3d.LODLevel
			if len(p.LODs) > 0 {
				lodSlots = make([]uint32, 0, len(p.LODs))
				lodLevels = make([]render3d.LODLevel, len(p.LODs))
				for li := range p.LODs {
					lv := &p.LODs[li]
					if !lv.meshKey.valid && b.Meshes > 0 && int(lv.MeshID) >= b.Meshes {
						for _, ls := range lodSlots {
							r.releaseMesh(ls, hasOutline)
						}
						r.releaseMesh(meshSlot, hasOutline)
						r.releaseMaterial(matSlot)
						return rollback(fmt.Errorf("scenemodel: object %q mesh ID %d is out of range for %d meshes", d.Object, lv.MeshID, b.Meshes))
					}
					lk := makeMeshResKey(b, lv.meshKey, lv.MeshID)
					lSlot, lPending, lErr := r.acquireMesh(d.Object, lk, lv.Mesh, hasOutline, ref, allowAsync)
					if lErr != nil {
						for _, ls := range lodSlots {
							r.releaseMesh(ls, hasOutline)
						}
						r.releaseMesh(meshSlot, hasOutline)
						r.releaseMaterial(matSlot)
						return rollback(lErr)
					}
					lodSlots = append(lodSlots, lSlot)
					lodLevels[li] = render3d.LODLevel{
						MeshID:         lSlot,
						MaxDistance:    lv.MaxDistance,
						MinScreenRatio: lv.MinScreenRatio,
						Triangles:      lv.Triangles,
						Vertices:       lv.Vertices,
					}
					r.handles[slot].pending += lPending
				}
			}

			u := drawUniform(d, p, d.Node.Layer, 1)
			drawBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    fmt.Sprintf("%s.draw.%d.%d.%d", r.label, slot, di, pi),
				Size:     render3d.PBRDrawUniformSize,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     u.Encode(r.drawScratch[:]),
				Retained: r.opts.Retained,
			})
			if err != nil {
				for _, ls := range lodSlots {
					r.releaseMesh(ls, hasOutline)
				}
				r.releaseMesh(meshSlot, hasOutline)
				r.releaseMaterial(matSlot)
				return rollback(fmt.Errorf("scenemodel: object %q draw buffer: %w", d.Object, err))
			}
			probeBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    fmt.Sprintf("%s.probe.%d.%d.%d", r.label, slot, di, pi),
				Size:     render3d.ProbeIBLUniformSize,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     r.probeScratch[:],
				Retained: r.opts.Retained,
			})
			if err != nil {
				_ = drawBuf.Close()
				for _, ls := range lodSlots {
					r.releaseMesh(ls, hasOutline)
				}
				r.releaseMesh(meshSlot, hasOutline)
				r.releaseMaterial(matSlot)
				return rollback(fmt.Errorf("scenemodel: object %q probe buffer: %w", d.Object, err))
			}
			pd := partDraw{drawBuf: drawBuf, probeBuf: probeBuf}
			if err := r.rebindPartDraw(&pd, r.dummyCube.Texture(), r.dummyCube.Texture(), skyTex); err != nil {
				_ = drawBuf.Close()
				_ = probeBuf.Close()
				for _, ls := range lodSlots {
					r.releaseMesh(ls, hasOutline)
				}
				r.releaseMesh(meshSlot, hasOutline)
				r.releaseMaterial(matSlot)
				return rollback(fmt.Errorf("scenemodel: object %q draw bind group: %w", d.Object, err))
			}
			r.residentBufferBytes += render3d.PBRDrawUniformSize + render3d.ProbeIBLUniformSize

			if matPending {
				r.handles[slot].pending++
			}
			r.handles[slot].pending += meshPending

			tris := uint32(len(p.Mesh.Indices) / 3)
			if len(p.Mesh.Indices) == 0 {
				tris = uint32(len(p.Mesh.Positions) / 3)
			}
			r.handles[slot].parts = append(r.handles[slot].parts, partRecord{
				drawable:   d,
				part:       p,
				objIdx:     objIdx,
				meshSlot:   meshSlot,
				matSlot:    matSlot,
				hasOutline: hasOutline,
				lodSlots:   lodSlots,
				lodLevels:  lodLevels,
				triangles:  tris,
				vertices:   uint32(len(p.Mesh.Positions)),
				draw:       pd,
			})
		}
	}

	if b.HasLightmaps() {
		if err := r.setupHandleLightmaps(slot); err != nil {
			return rollback(err)
		}
	}

	he = &r.handles[slot]
	he.drawableCount = drawableCount
	if len(b.Occluders) > 0 {
		he.occluders = append(he.occluders[:0], b.Occluders...)
		if !r.opts.DisableOcclusion && r.occ == nil {
			r.occ = render3d.NewOcclusionBuffer(r.opts.OcclusionWidth, r.opts.OcclusionHeight)
		}
	}

	if he.pending == 0 && he.err == nil {
		r.activateHandle(slot)
	}
	return slot, gen, nil
}

func (r *Renderer) releasePart(pr *partRecord) {
	if pr.draw.lm != nil {
		_ = pr.draw.lm.Close()
		pr.draw.lm = nil
	}
	pr.lmMesh, pr.lmMat = nil, nil
	if pr.draw.group != nil {
		_ = pr.draw.group.Close()
		pr.draw.group = nil
	}
	if pr.draw.drawBuf != nil {
		_ = pr.draw.drawBuf.Close()
		pr.draw.drawBuf = nil
		if r.residentBufferBytes >= render3d.PBRDrawUniformSize {
			r.residentBufferBytes -= render3d.PBRDrawUniformSize
		} else {
			r.residentBufferBytes = 0
		}
	}
	if pr.draw.probeBuf != nil {
		_ = pr.draw.probeBuf.Close()
		pr.draw.probeBuf = nil
		if r.residentBufferBytes >= render3d.ProbeIBLUniformSize {
			r.residentBufferBytes -= render3d.ProbeIBLUniformSize
		} else {
			r.residentBufferBytes = 0
		}
	}
	for _, ls := range pr.lodSlots {
		r.releaseMesh(ls, pr.hasOutline)
	}
	pr.lodSlots = nil
	pr.lodLevels = nil
	r.releaseMesh(pr.meshSlot, pr.hasOutline)
	r.releaseMaterial(pr.matSlot)
}

func (r *Renderer) allocMeshSlot() uint32 {
	if len(r.freeMeshSlots) > 0 {
		last := len(r.freeMeshSlots) - 1
		slot := r.freeMeshSlots[last]
		r.freeMeshSlots = r.freeMeshSlots[:last]
		return slot
	}
	slot := uint32(len(r.meshes))
	r.meshes = append(r.meshes, nil)
	return slot
}

func (r *Renderer) allocMatSlot() uint32 {
	if len(r.freeMatSlots) > 0 {
		last := len(r.freeMatSlots) - 1
		slot := r.freeMatSlots[last]
		r.freeMatSlots = r.freeMatSlots[:last]
		return slot
	}
	slot := uint32(len(r.materials))
	r.materials = append(r.materials, nil)
	return slot
}

func (r *Renderer) acquireMesh(obj string, key meshResKey, mesh render3d.Mesh, needOutline bool, waiter handleRef, allowAsync bool) (slot uint32, pending int, err error) {
	if existingSlot, ok := r.meshByKey[key]; ok {
		sm := r.meshes[existingSlot]
		if sm != nil && sm.state != resFailed {
			sm.refs++
			addedWaiter := false
			if sm.state == resPending {
				sm.waiters = append(sm.waiters, waiter)
				addedWaiter = true
				pending++
			}
			if needOutline {
				outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, waiter, allowAsync)
				if outErr != nil {
					if addedWaiter && len(sm.waiters) > 0 {
						sm.waiters = sm.waiters[:len(sm.waiters)-1]
					}
					sm.refs--
					return 0, 0, outErr
				}
				if outPending {
					pending++
				}
			}
			return existingSlot, pending, nil
		}
	}

	slot = r.allocMeshSlot()
	sm := &sharedMesh{
		key:  key,
		slot: slot,
		refs: 1,
	}

	if !allowAsync || r.uploader == nil {
		gm, err := render3d.UploadMesh(nil, r.dev, mesh, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
			Retained: r.opts.Retained,
		})
		if err != nil {
			r.freeMeshSlots = append(r.freeMeshSlots, slot)
			return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, err)
		}
		sm.gpu = gm
		sm.state = resReady
		r.meshes[slot] = sm
		r.meshByKey[key] = slot
		r.residentBufferBytes += gm.ByteSize()
		if needOutline {
			outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, waiter, allowAsync)
			if outErr != nil {
				r.releaseMesh(slot, false)
				return 0, 0, outErr
			}
			if outPending {
				pending++
			}
		}
		return slot, pending, nil
	}

	if err := mesh.Validate(); err != nil {
		r.freeMeshSlots = append(r.freeMeshSlots, slot)
		return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, err)
	}

	sm.state = resPending
	r.meshes[slot] = sm
	r.meshByKey[key] = slot

	meshCopy := mesh
	sm.upload = r.uploader.QueueMesh(
		context.Background(),
		render3d.PriorityNormal,
		func(ctx context.Context) (render3d.Mesh, error) {
			return meshCopy, nil
		},
		func(gm *render3d.GPUMesh, uploadErr error) {
			r.onMeshUploaded(sm, gm, uploadErr)
		},
		render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
			Retained: r.opts.Retained,
		},
	)

	if sm.state == resFailed {
		failErr := sm.err
		r.releaseMesh(slot, false)
		return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, failErr)
	}
	if sm.state == resPending {
		sm.waiters = append(sm.waiters, waiter)
		pending++
	}
	if needOutline {
		outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, waiter, allowAsync)
		if outErr != nil {
			r.releaseMesh(slot, false)
			return 0, 0, outErr
		}
		if outPending {
			pending++
		}
	}
	return slot, pending, nil
}

func (r *Renderer) acquireMeshOutline(obj string, sm *sharedMesh, mesh render3d.Mesh, waiter handleRef, allowAsync bool) (pending bool, err error) {
	if sm.outlineRefs > 0 && sm.outlineState != resFailed {
		sm.outlineRefs++
		if sm.outlineState == resPending {
			sm.outlineWaiters = append(sm.outlineWaiters, waiter)
			return true, nil
		}
		return false, nil
	}
	if !allowAsync || r.uploader == nil {
		smooth, err := render3d.SmoothOutlineNormals(mesh)
		if err != nil {
			return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, err)
		}
		gm, err := render3d.UploadMesh(nil, r.dev, smooth, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.outline_mesh.%d", r.label, sm.slot),
			Retained: r.opts.Retained,
		})
		if err != nil {
			return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, err)
		}
		sm.outlineGPU = gm
		sm.outlineState = resReady
		sm.outlineErr = nil
		sm.outlineRefs = 1
		r.residentBufferBytes += gm.ByteSize()
		return false, nil
	}
	if err := mesh.Validate(); err != nil {
		return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, err)
	}
	sm.outlineState = resPending
	sm.outlineErr = nil
	sm.outlineRefs = 1
	meshCopy := mesh
	sm.outlineUpload = r.uploader.QueueMesh(
		context.Background(),
		render3d.PriorityNormal,
		func(ctx context.Context) (render3d.Mesh, error) {
			return render3d.SmoothOutlineNormals(meshCopy)
		},
		func(gm *render3d.GPUMesh, uploadErr error) {
			r.onOutlineMeshUploaded(sm, gm, uploadErr)
		},
		render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.outline_mesh.%d", r.label, sm.slot),
			Retained: r.opts.Retained,
		},
	)
	if sm.outlineState == resFailed {
		failErr := sm.outlineErr
		r.releaseMeshOutline(sm)
		return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, failErr)
	}
	if sm.outlineState == resPending {
		sm.outlineWaiters = append(sm.outlineWaiters, waiter)
		return true, nil
	}
	return false, nil
}

func (r *Renderer) releaseMeshOutline(sm *sharedMesh) {
	if sm == nil || sm.outlineRefs <= 0 {
		return
	}
	sm.outlineRefs--
	if sm.outlineRefs > 0 {
		return
	}
	sm.outlineWaiters = nil
	sm.outlineState = resPending
	sm.outlineErr = nil
	if sm.outlineUpload != nil {
		sm.outlineUpload.Cancel()
		sm.outlineUpload = nil
	}
	if sm.outlineGPU != nil {
		sz := sm.outlineGPU.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.outlineGPU.Close()
		sm.outlineGPU = nil
	}
}

func (r *Renderer) onOutlineMeshUploaded(sm *sharedMesh, gm *render3d.GPUMesh, err error) {
	sm.outlineUpload = nil
	if r.closed || r.cam == nil || sm.outlineRefs <= 0 {
		if gm != nil {
			_ = gm.Close()
		}
		return
	}
	if err != nil {
		if gm != nil {
			_ = gm.Close()
		}
		sm.outlineState = resFailed
		sm.outlineErr = err
		waiters := sm.outlineWaiters
		sm.outlineWaiters = nil
		for _, w := range waiters {
			r.failHandleWaiter(w, err)
		}
		return
	}
	sm.outlineGPU = gm
	sm.outlineState = resReady
	r.residentBufferBytes += gm.ByteSize()
	waiters := sm.outlineWaiters
	sm.outlineWaiters = nil
	for _, w := range waiters {
		r.completeHandleWaiter(w)
	}
}

func (r *Renderer) releaseMesh(slot uint32, hadOutline bool) {
	if int(slot) >= len(r.meshes) {
		return
	}
	sm := r.meshes[slot]
	if sm == nil {
		return
	}
	if hadOutline {
		r.releaseMeshOutline(sm)
	}
	sm.refs--
	if sm.refs > 0 {
		return
	}
	if cur, ok := r.meshByKey[sm.key]; ok && cur == slot {
		delete(r.meshByKey, sm.key)
	}
	r.meshes[slot] = nil
	r.freeMeshSlots = append(r.freeMeshSlots, slot)
	sm.waiters = nil
	if sm.upload != nil {
		sm.upload.Cancel()
		sm.upload = nil
	}
	if sm.gpu != nil {
		sz := sm.gpu.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.gpu.Close()
		sm.gpu = nil
	}
	if sm.outlineUpload != nil {
		sm.outlineUpload.Cancel()
		sm.outlineUpload = nil
	}
	if sm.outlineGPU != nil {
		sz := sm.outlineGPU.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.outlineGPU.Close()
		sm.outlineGPU = nil
	}
}

func (r *Renderer) onMeshUploaded(sm *sharedMesh, gm *render3d.GPUMesh, err error) {
	sm.upload = nil
	if r.closed || r.cam == nil || sm.refs <= 0 {
		if gm != nil {
			_ = gm.Close()
		}
		return
	}
	if err != nil {
		if gm != nil {
			_ = gm.Close()
		}
		sm.state = resFailed
		sm.err = err
		if cur, ok := r.meshByKey[sm.key]; ok && cur == sm.slot {
			delete(r.meshByKey, sm.key)
		}
		waiters := sm.waiters
		sm.waiters = nil
		for _, w := range waiters {
			r.failHandleWaiter(w, err)
		}
		return
	}
	sm.gpu = gm
	sm.state = resReady
	r.residentBufferBytes += gm.ByteSize()
	waiters := sm.waiters
	sm.waiters = nil
	for _, w := range waiters {
		r.completeHandleWaiter(w)
	}
}

func (r *Renderer) acquireSampler(o render3d.SamplerOptions) (*sharedSampler, error) {
	o.Retained = r.opts.Retained
	if ss, ok := r.samplers[o]; ok {
		ss.refs++
		return ss, nil
	}
	gs, err := render3d.NewGPUSampler(nil, r.dev, o)
	if err != nil {
		return nil, err
	}
	ss := &sharedSampler{opts: o, gpu: gs, refs: 1}
	r.samplers[o] = ss
	return ss, nil
}

func (r *Renderer) releaseSampler(ss *sharedSampler) {
	if ss == nil {
		return
	}
	ss.refs--
	if ss.refs > 0 {
		return
	}
	if cur, ok := r.samplers[ss.opts]; ok && cur == ss {
		delete(r.samplers, ss.opts)
	}
	if ss.gpu != nil {
		_ = ss.gpu.Close()
		ss.gpu = nil
	}
}

func (r *Renderer) acquireTexture(obj string, t *Texture, allowAsync bool) (*sharedTexture, error) {
	key := makeTextureResKey(t)
	if st, ok := r.textures[key]; ok && st.state != resFailed {
		st.refs++
		return st, nil
	}

	st := &sharedTexture{
		key:  key,
		refs: 1,
	}

	// KTX2 containers upload synchronously: the Uploader queues decoded images only.
	if !allowAsync || r.uploader == nil || t.KTX2 != nil {
		gt, err := r.uploadTextureSync(r.label+" "+t.Name, t, true)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: object %q texture %s: %w", obj, t.Name, err)
		}
		st.gpu = gt
		st.state = resReady
		r.textures[key] = st
		r.residentTextureBytes += gt.ByteSize()
		return st, nil
	}

	if t.Image == nil {
		return nil, fmt.Errorf("scenemodel: object %q texture %s: nil image", obj, t.Name)
	}

	st.state = resPending
	r.textures[key] = st
	img := t.Image
	st.upload = r.uploader.QueueTexture(
		context.Background(),
		render3d.PriorityNormal,
		func(ctx context.Context) (image.Image, error) {
			return img, nil
		},
		func(gt *render3d.GPUTexture, uploadErr error) {
			r.onTextureUploaded(st, gt, uploadErr)
		},
		render3d.TextureUpload{
			Label:    r.label + " " + t.Name,
			SRGB:     true,
			Mipmaps:  t.Mipmaps,
			Retained: r.opts.Retained,
		},
	)

	if st.state == resFailed {
		failErr := st.err
		r.releaseTexture(st)
		return nil, fmt.Errorf("scenemodel: object %q texture %s: %w", obj, t.Name, failErr)
	}
	return st, nil
}

// uploadTextureSync uploads t now: its encoded KTX2 container through render3d.LoadKTX2 when set, its decoded image through render3d.UploadTexture otherwise. srgb selects an sRGB GPU format, for base color and emissive textures.
func (r *Renderer) uploadTextureSync(label string, t *Texture, srgb bool) (*render3d.GPUTexture, error) {
	if t.KTX2 != nil && len(t.KTX2.Bytes) > 0 {
		cs := render3d.KTX2ColorSpaceLinear
		if srgb {
			cs = render3d.KTX2ColorSpaceSRGB
		}
		gt, _, err := render3d.LoadKTX2(nil, r.dev, t.KTX2.Bytes, render3d.KTX2Upload{
			Label:      label,
			Retained:   r.opts.Retained,
			Sampler:    t.Sampler,
			ColorSpace: cs,
		})
		return gt, err
	}
	return render3d.UploadTexture(nil, r.dev, t.Image, render3d.TextureUpload{
		Label:    label,
		SRGB:     srgb,
		Mipmaps:  t.Mipmaps,
		Retained: r.opts.Retained,
	})
}

func (r *Renderer) releaseTexture(st *sharedTexture) {
	if st == nil {
		return
	}
	st.refs--
	if st.refs > 0 {
		return
	}
	if cur, ok := r.textures[st.key]; ok && cur == st {
		delete(r.textures, st.key)
	}
	st.waiters = nil
	if st.upload != nil {
		st.upload.Cancel()
		st.upload = nil
	}
	if st.gpu != nil {
		sz := st.gpu.ByteSize()
		if r.residentTextureBytes >= sz {
			r.residentTextureBytes -= sz
		} else {
			r.residentTextureBytes = 0
		}
		_ = st.gpu.Close()
		st.gpu = nil
	}
}

func (r *Renderer) onTextureUploaded(st *sharedTexture, gt *render3d.GPUTexture, err error) {
	st.upload = nil
	if r.closed || r.cam == nil || st.refs <= 0 {
		if gt != nil {
			_ = gt.Close()
		}
		return
	}
	if err != nil {
		if gt != nil {
			_ = gt.Close()
		}
		st.state = resFailed
		st.err = err
		if cur, ok := r.textures[st.key]; ok && cur == st {
			delete(r.textures, st.key)
		}
		waiters := st.waiters
		st.waiters = nil
		for _, sm := range waiters {
			r.failMaterial(sm, err)
		}
		return
	}
	st.gpu = gt
	st.state = resReady
	r.residentTextureBytes += gt.ByteSize()
	waiters := st.waiters
	st.waiters = nil
	for _, sm := range waiters {
		if sm.refs <= 0 || sm.state != resPending {
			continue
		}
		samp := r.defaultSampler
		if sm.sampler != nil {
			samp = sm.sampler.gpu
		}
		bg, bindErr := render3d.BindTexture(nil, r.dev, r.texLayout, st.gpu, samp)
		if bindErr != nil {
			r.failMaterial(sm, bindErr)
			continue
		}
		sm.group = bg
		if sm.outlineBuf != nil {
			outlineBG, outlineErr := r.createOutlineMaterialGroup(sm.outlineBuf, st.gpu, samp)
			if outlineErr != nil {
				r.failMaterial(sm, outlineErr)
				continue
			}
			sm.outlineGroup = outlineBG
		}
		sm.state = resReady
		mWaiters := sm.waiters
		sm.waiters = nil
		for _, w := range mWaiters {
			r.completeHandleWaiter(w)
		}
	}
}

func (r *Renderer) createOutlineMaterialGroup(buf *gpu.Buffer, tex *render3d.GPUTexture, samp *render3d.GPUSampler) (*gpu.BindGroup, error) {
	if buf == nil || tex == nil || samp == nil {
		return nil, fmt.Errorf("scenemodel: outline material group: missing resource")
	}
	return r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  r.label + ".outline.mat",
		Layout: r.outlineMatLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: buf, Size: outlineUniformSize},
			{Binding: 1, Texture: tex.Texture()},
			{Binding: 2, Sampler: samp.Sampler()},
		},
	})
}

func (r *Renderer) acquireMaterial(obj string, key materialResKey, mat *Material, waiter handleRef, allowAsync bool) (slot uint32, pending bool, err error) {
	if existingSlot, ok := r.matByKey[key]; ok {
		sm := r.materials[existingSlot]
		if sm != nil && sm.state != resFailed {
			sm.refs++
			if sm.state == resPending {
				sm.waiters = append(sm.waiters, waiter)
				return existingSlot, true, nil
			}
			return existingSlot, false, nil
		}
	}

	var st *sharedTexture
	var ss *sharedSampler
	tex := r.white
	samp := r.defaultSampler

	if t := mat.BaseColorTexture; t != nil {
		ss, err = r.acquireSampler(t.Sampler)
		if err != nil {
			return 0, false, fmt.Errorf("scenemodel: object %q texture %s sampler: %w", obj, t.Name, err)
		}
		st, err = r.acquireTexture(obj, t, allowAsync)
		if err != nil {
			r.releaseSampler(ss)
			return 0, false, err
		}
		samp = ss.gpu
		if st.state == resReady {
			tex = st.gpu
		}
	}

	var outlineBuf *gpu.Buffer
	var outlineGroup *gpu.BindGroup
	cleanupOutline := func() {
		if outlineGroup != nil {
			_ = outlineGroup.Close()
			outlineGroup = nil
		}
		if outlineBuf != nil {
			_ = outlineBuf.Close()
			outlineBuf = nil
		}
	}
	if mat.HasOutline() && !r.opts.DisableOutlines {
		if err := r.ensureOutlinePipelines(r.shading, false); err != nil {
			if st != nil {
				r.releaseTexture(st)
			}
			if ss != nil {
				r.releaseSampler(ss)
			}
			return 0, false, fmt.Errorf("scenemodel: object %q outline pipeline: %w", obj, err)
		}
		outlineBuf, err = r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.outline.mat.%s", r.label, obj),
			Size:     outlineUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     encodeOutlineUniform(r.outlineScratch[:], mat),
			Retained: r.opts.Retained,
		})
		if err != nil {
			if st != nil {
				r.releaseTexture(st)
			}
			if ss != nil {
				r.releaseSampler(ss)
			}
			return 0, false, fmt.Errorf("scenemodel: object %q outline buffer: %w", obj, err)
		}
		if st == nil || st.state == resReady {
			outlineGroup, err = r.createOutlineMaterialGroup(outlineBuf, tex, samp)
			if err != nil {
				cleanupOutline()
				if st != nil {
					r.releaseTexture(st)
				}
				if ss != nil {
					r.releaseSampler(ss)
				}
				return 0, false, fmt.Errorf("scenemodel: object %q outline bind group: %w", obj, err)
			}
		}
	}

	slot = r.allocMatSlot()
	sm := &sharedMaterial{
		key:          key,
		slot:         slot,
		outlineBuf:   outlineBuf,
		outlineGroup: outlineGroup,
		tex:          st,
		sampler:      ss,
		refs:         1,
	}

	if st != nil && st.state == resPending {
		sm.state = resPending
		sm.waiters = append(sm.waiters, waiter)
		r.materials[slot] = sm
		r.matByKey[key] = slot
		if outlineBuf != nil {
			r.residentBufferBytes += outlineUniformSize
		}
		st.waiters = append(st.waiters, sm)
		return slot, true, nil
	}

	bg, err := render3d.BindTexture(nil, r.dev, r.texLayout, tex, samp)
	if err != nil {
		cleanupOutline()
		r.freeMatSlots = append(r.freeMatSlots, slot)
		if st != nil {
			r.releaseTexture(st)
		}
		if ss != nil {
			r.releaseSampler(ss)
		}
		return 0, false, fmt.Errorf("scenemodel: object %q material bind group: %w", obj, err)
	}
	sm.group = bg
	sm.state = resReady
	r.materials[slot] = sm
	r.matByKey[key] = slot
	if outlineBuf != nil {
		r.residentBufferBytes += outlineUniformSize
	}
	return slot, false, nil
}

func (r *Renderer) releaseMaterial(slot uint32) {
	if int(slot) >= len(r.materials) {
		return
	}
	sm := r.materials[slot]
	if sm == nil {
		return
	}
	sm.refs--
	if sm.refs > 0 {
		return
	}
	if cur, ok := r.matByKey[sm.key]; ok && cur == slot {
		delete(r.matByKey, sm.key)
	}
	r.materials[slot] = nil
	r.freeMatSlots = append(r.freeMatSlots, slot)
	sm.waiters = nil
	if sm.group != nil {
		_ = sm.group.Close()
		sm.group = nil
	}
	if sm.outlineGroup != nil {
		_ = sm.outlineGroup.Close()
		sm.outlineGroup = nil
	}
	if sm.outlineBuf != nil {
		_ = sm.outlineBuf.Close()
		sm.outlineBuf = nil
		if r.residentBufferBytes >= outlineUniformSize {
			r.residentBufferBytes -= outlineUniformSize
		} else {
			r.residentBufferBytes = 0
		}
	}
	if sm.tex != nil {
		r.releaseTexture(sm.tex)
		sm.tex = nil
	}
	if sm.sampler != nil {
		r.releaseSampler(sm.sampler)
		sm.sampler = nil
	}
}

func (r *Renderer) failMaterial(sm *sharedMaterial, err error) {
	if sm == nil || sm.refs <= 0 {
		return
	}
	sm.state = resFailed
	sm.err = err
	if cur, ok := r.matByKey[sm.key]; ok && cur == sm.slot {
		delete(r.matByKey, sm.key)
	}
	waiters := sm.waiters
	sm.waiters = nil
	for _, w := range waiters {
		r.failHandleWaiter(w, err)
	}
}

func (r *Renderer) completeHandleWaiter(w handleRef) {
	if int(w.slot) >= len(r.handles) {
		return
	}
	he := &r.handles[w.slot]
	if !he.alive || he.gen != w.gen {
		return
	}
	if he.pending > 0 {
		he.pending--
	}
	if he.pending == 0 && he.err == nil {
		r.activateHandle(w.slot)
	}
}

func (r *Renderer) failHandleWaiter(w handleRef, err error) {
	if int(w.slot) >= len(r.handles) {
		return
	}
	he := &r.handles[w.slot]
	if !he.alive || he.gen != w.gen {
		return
	}
	if he.err == nil {
		he.err = err
	}
	if he.pending > 0 {
		he.pending--
	}
}

// worldBounds computes the union world-space AABB of all visible, enabled
// drawables across the initial Built and all active ready handles with zero
// allocations.
func (r *Renderer) worldBounds() (math3d.AABB, bool) {
	bounds := math3d.AABBEmpty()
	any := false
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for pi := range he.parts {
			pr := &he.parts[pi]
			n := pr.drawable.Node
			if n == nil || !n.EffectiveVisible() || !n.EffectiveEnabled() {
				continue
			}
			world := n.WorldMatrix()
			b := pr.part.Mesh.Bounds()
			if b.Empty() {
				continue
			}
			bounds = bounds.Union(b.Transform(world))
			any = true
		}
	}
	for ti := range r.terrains {
		t := r.terrains[ti].src
		if t == nil || t.Node == nil || t.Heightmap == nil || !t.Node.EffectiveVisible() || !t.Node.EffectiveEnabled() {
			continue
		}
		b := t.Heightmap.Bounds()
		if b.Empty() {
			continue
		}
		bounds = bounds.Union(b.Transform(t.Node.WorldMatrix()))
		any = true
	}
	return bounds, any
}
