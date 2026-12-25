package scenemodel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// CameraLayout returns the @group(0) bind group layout bound by r for camera
// uniforms, or nil when r is nil or closed. Pass it as
// [render3d.CustomShaderDesc.CameraLayout] when compiling a
// [*render3d.CustomMaterial] for [Renderer.SetOverrideMaterial].
func (r *Renderer) CameraLayout() *gpu.BindGroupLayout {
	if r == nil || r.closed || r.cam == nil {
		return nil
	}
	return r.cam.Layout()
}

// DrawLayout returns the @group(2) ([render3d.PBRDrawGroup]) bind group layout bound by r for per-part world transforms and draw uniforms, or nil when r is nil or closed. Pass it as [render3d.CustomShaderDesc.DrawLayout] when compiling a [*render3d.CustomMaterial] for [Renderer.SetOverrideMaterial] so the override shader can read pbr_draw.model and transform normals with (pbr_draw.normal_matrix * vec4<f32>(normal, 0.0)).xyz. Use the normal matrix only that way: a toon part carries its specular in the matrix's fourth column and its face shadow in the w of the other three.
func (r *Renderer) DrawLayout() *gpu.BindGroupLayout {
	if r == nil || r.closed {
		return nil
	}
	return r.drawLayout
}

// SetOverrideMaterial sets an optional [*render3d.CustomMaterial] used to draw
// every planned scene mesh part (opaque, transmissive, and transparent) instead
// of its own PBR, unlit, toon, lightmapped, or per-material custom shader,
// while still reusing the renderer's culling, LOD selection, skinning, morph
// targets, and transforms. Passing nil restores normal shading.
//
// Call SetOverrideMaterial before [Renderer.Prepare] / [Renderer.PrepareScene]
// when the scene contains skinned meshes (so CPU skinning updates standard
// mesh vertex buffers) or vertex-colored meshes drawn with a non-colored
// override shader (so fallback uncolored vertex buffers are uploaded). Setting
// or updating uniform parameters after Prepare still takes effect because
// RecordScene and CaptureFrame flush dirty uniforms before opening a pass.
//
// The caller retains ownership of mat (Renderer.Close never closes it). For
// shaders that transform vertices by each part's world transform, create mat
// with CameraLayout: r.CameraLayout() and DrawLayout: r.DrawLayout(); set
// Cull: gpu.CullNone if mirrored or double-sided parts should render from both
// sides under the override. Automatic batch instancing is bypassed while an
// override material is active. A closed/invalid material or an instanced
// CustomMaterial (non-empty InstanceLayouts) is ignored and falls back to
// normal shading.
func (r *Renderer) SetOverrideMaterial(mat *render3d.CustomMaterial) {
	if r == nil || r.closed {
		return
	}
	r.overrideMat = mat
}

// OverrideMaterial returns the active override material set via
// [Renderer.SetOverrideMaterial], or nil when normal shading is active.
func (r *Renderer) OverrideMaterial() *render3d.CustomMaterial {
	if r == nil || r.closed {
		return nil
	}
	return r.overrideMat
}

// activeOverrideMaterial returns r.overrideMat when it is non-nil, valid, and
// compatible with per-part non-instanced rendering; otherwise it returns nil
// so Renderer falls back cleanly to normal shading instead of rendering blank.
func (r *Renderer) activeOverrideMaterial() *render3d.CustomMaterial {
	if r == nil || r.closed || r.overrideMat == nil {
		return nil
	}
	if !r.overrideMat.Valid() || len(r.overrideMat.InstanceLayouts()) > 0 {
		return nil
	}
	return r.overrideMat
}

// SetOpaqueSort sets an optional custom comparator on the renderer's internal
// [render3d.Queue] for opaque/alpha-mask draws (nil restores the default
// ascending [scene3d.Node.RenderOrder] + state + front-to-back sort).
func (r *Renderer) SetOpaqueSort(cmp func(a, b render3d.ResolvedDraw) int) {
	if r == nil {
		return
	}
	r.queue.OpaqueSort = cmp
}

// SetTransparentSort sets an optional custom comparator on the renderer's
// internal [render3d.Queue] for alpha-blended draws (nil restores the default
// ascending [scene3d.Node.RenderOrder] + back-to-front sort).
func (r *Renderer) SetTransparentSort(cmp func(a, b render3d.ResolvedDraw) int) {
	if r == nil {
		return
	}
	r.queue.TransparentSort = cmp
}

// SetViewportRect configures an optional pixel-space sub-viewport rectangle
// (x, y, width, height) in top-left coordinates applied to render passes
// recorded by [Renderer.RecordScene] and [Renderer.CaptureFrame] (for
// split-screen and picture-in-picture rendering). Passing non-positive or
// non-finite width/height clears the sub-viewport so RecordScene renders
// across the full target.
//
// When no explicit scissor rectangle is active via [Renderer.SetScissorRect],
// the scissor rectangle matches the clamped viewport rectangle. Coordinates are
// clamped to the target's pixel bounds [0, W] x [0, H].
//
// Note: screen-space effects that index framebuffer coordinates from a (0, 0)
// origin (such as clustered local lights, SSAO, and SSR) assume full-target
// coordinates. For full-featured lit split-screen views with local lights or
// screen-space effects, render each view into its own [render3d.RenderTexture]
// or use [render3d.ViewportRenderer].
func (r *Renderer) SetViewportRect(x, y, width, height float32) {
	if r == nil {
		return
	}
	if !isFinite32(x) || !isFinite32(y) || !isFinite32(width) || !isFinite32(height) || width <= 0 || height <= 0 {
		r.hasViewportRect = false
		r.vpRectX, r.vpRectY, r.vpRectW, r.vpRectH = 0, 0, 0, 0
		return
	}
	r.hasViewportRect = true
	r.vpRectX, r.vpRectY, r.vpRectW, r.vpRectH = x, y, width, height
}

// ClearViewportRect clears any sub-viewport rectangle configured via
// [Renderer.SetViewportRect] so [Renderer.RecordScene] targets the full surface.
func (r *Renderer) ClearViewportRect() {
	if r == nil {
		return
	}
	r.hasViewportRect = false
	r.vpRectX, r.vpRectY, r.vpRectW, r.vpRectH = 0, 0, 0, 0
}

// ViewportRect returns the pixel-space sub-viewport configured via
// [Renderer.SetViewportRect] and whether one is active.
func (r *Renderer) ViewportRect() (x, y, width, height float32, active bool) {
	if r == nil || !r.hasViewportRect {
		return 0, 0, 0, 0, false
	}
	return r.vpRectX, r.vpRectY, r.vpRectW, r.vpRectH, true
}

// SetScissorRect configures an optional pixel-space scissor rectangle
// (x, y, width, height) in top-left coordinates applied independently of the
// viewport in [Renderer.RecordScene] and [Renderer.CaptureFrame]. Coordinates
// are clamped to the target's pixel bounds [0, W] x [0, H]; a zero-area or
// out-of-bounds scissor skips draws safely without passing an invalid
// rectangle to the GPU. Passing negative width or height clears the custom
// scissor (same as [Renderer.ClearScissorRect]).
func (r *Renderer) SetScissorRect(x, y, width, height int32) {
	if r == nil {
		return
	}
	if width < 0 || height < 0 {
		r.ClearScissorRect()
		return
	}
	r.hasScissorRect = true
	r.scRectX, r.scRectY, r.scRectW, r.scRectH = x, y, width, height
}

// ClearScissorRect clears any custom scissor rectangle configured via
// [Renderer.SetScissorRect] so [Renderer.RecordScene] matches the active
// viewport rectangle (or full target).
func (r *Renderer) ClearScissorRect() {
	if r == nil {
		return
	}
	r.hasScissorRect = false
	r.scRectX, r.scRectY, r.scRectW, r.scRectH = 0, 0, 0, 0
}

// ScissorRect returns the pixel-space scissor rectangle configured via
// [Renderer.SetScissorRect] and whether one is active.
func (r *Renderer) ScissorRect() (x, y, width, height int32, active bool) {
	if r == nil || !r.hasScissorRect {
		return 0, 0, 0, 0, false
	}
	return r.scRectX, r.scRectY, r.scRectW, r.scRectH, true
}

// nodeEffectiveRenderOrder returns the RenderOrder of n or its nearest
// ancestor with a non-zero RenderOrder (0 if none is set), so setting
// RenderOrder on an object/model root node propagates cleanly to its mesh parts.
func nodeEffectiveRenderOrder(n *scene3d.Node) int {
	for cur := n; cur != nil; cur = cur.Parent() {
		if cur.RenderOrder != 0 {
			return cur.RenderOrder
		}
	}
	return 0
}

func (r *Renderer) sortByRenderQueueOffsetPreservingOrder(draws []render3d.ResolvedDraw, customSort bool) {
	if customSort || len(draws) <= 1 {
		return
	}
	firstOrder := draws[0].RenderOrder
	mixed := false
	for i := 1; i < len(draws); i++ {
		if draws[i].RenderOrder != firstOrder {
			mixed = true
			break
		}
	}
	if !mixed {
		r.sortByRenderQueueOffset(draws)
		return
	}
	for i := 0; i < len(draws); {
		order := draws[i].RenderOrder
		j := i + 1
		for j < len(draws) && draws[j].RenderOrder == order {
			j++
		}
		r.sortByRenderQueueOffset(draws[i:j])
		i = j
	}
}

func isColoredVertexLayout(l gpu.VertexBufferLayout) bool {
	want := render3d.ColoredVertexLayout()
	return l.Stride == want.Stride && len(l.Attributes) == len(want.Attributes)
}

// invalidateCPUSkinStatesForGPU clears cached pose validity on parts that were
// posed on CPU during an override pass so switching back to GPU skinning
// uploads the current joint matrices into newly created GPUBoneTexture buffers
// even when joints did not move between frames.
func (r *Renderer) invalidateCPUSkinStatesForGPU() {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for pi := range he.parts {
			pr := &he.parts[pi]
			if pr.skin != nil && !pr.skin.gpuMode {
				pr.skin.valid = false
			}
			for _, ls := range pr.lodSkins {
				if ls != nil && !ls.gpuMode {
					ls.valid = false
				}
			}
		}
	}
}

func (r *Renderer) syncOverrideMaterial() error {
	om := r.activeOverrideMaterial()
	if om == nil || !om.Dirty() {
		return nil
	}
	if err := om.Sync(r.dev); err != nil {
		return fmt.Errorf("scenemodel: sync override material: %w", err)
	}
	return nil
}

func (r *Renderer) prepareOverrideMaterial() error {
	om := r.activeOverrideMaterial()
	if om == nil {
		return nil
	}
	if err := r.syncOverrideMaterial(); err != nil {
		return err
	}
	if isColoredVertexLayout(om.VertexLayout()) {
		return nil
	}
	ensureList := func(draws []render3d.ResolvedDraw) error {
		for _, rd := range draws {
			if rd.PipelineID == fogVolumePipelineID {
				continue
			}
			if int(rd.MeshID) >= len(r.meshes) {
				continue
			}
			sm := r.meshes[rd.MeshID]
			if sm == nil || sm.gpu != nil || sm.colored == nil || sm.state != resReady {
				continue
			}
			pr := r.partRecordFor(rd.ID)
			if pr == nil || pr.part == nil {
				continue
			}
			srcMesh := &pr.part.Mesh
			srcColors := pr.part.VertexColors
			skinState := pr.skin
			if rd.LODIndex >= 0 && rd.LODIndex < len(pr.part.LODs) {
				lv := &pr.part.LODs[rd.LODIndex]
				if len(lv.Mesh.Positions) > 0 {
					srcMesh = &lv.Mesh
					srcColors = lv.VertexColors
				}
				if rd.LODIndex > 0 && rd.LODIndex < len(pr.lodSkins) {
					skinState = pr.lodSkins[rd.LODIndex]
				}
			}
			if len(srcMesh.Positions) == 0 {
				continue
			}
			var (
				gm  *render3d.GPUMesh
				err error
			)
			runInScopeScenemodel(r.cx, func() {
				gm, err = render3d.UploadMesh(nil, r.dev, withVertexUVs(*srcMesh, pr.uvSet), render3d.MeshUpload{
					Label:    fmt.Sprintf("%s.mesh.%d.override", r.label, sm.slot),
					Retained: r.opts.Retained,
				})
			})
			if err != nil {
				return fmt.Errorf("scenemodel: override mesh upload: %w", err)
			}
			sm.gpu = gm
			r.residentBufferBytes += gm.ByteSize()
			// If this part (or LOD) was posed on CPU, immediately sync its posed vertices
			// into the newly created standard vertex buffer so the first override draw is posed.
			if skinState != nil && skinState.valid && len(skinState.pos) == len(srcMesh.Positions) {
				r.writeSkinnedMesh(skinState, srcMesh, srcColors, rd.MeshID, true)
			}
		}
		return nil
	}
	if err := ensureList(r.plan.Opaque); err != nil {
		return err
	}
	if err := ensureList(r.transmissive); err != nil {
		return err
	}
	return ensureList(r.blended)
}

func (r *Renderer) drawOverrideList(pass *gpu.RenderPass, draws []render3d.ResolvedDraw, overlays, countOpaqueStats bool) {
	om := r.activeOverrideMaterial()
	if om == nil || len(draws) == 0 {
		return
	}
	wantColored := isColoredVertexLayout(om.VertexLayout())
	fc := r.activeCapture()
	boundPipeline := false
	for _, rd := range draws {
		if rd.PipelineID == fogVolumePipelineID || isOverlay(rd) != overlays {
			continue
		}
		if fc != nil && !fc.RecordDraw(r.capturedSceneDraw(rd)) {
			continue
		}
		pr := r.partRecordFor(rd.ID)
		if pr == nil || int(rd.MeshID) >= len(r.meshes) {
			continue
		}
		mesh := r.meshes[rd.MeshID]
		if mesh == nil {
			continue
		}
		if wantColored {
			if mesh.colored == nil || !mesh.colored.Valid() {
				continue
			}
		} else {
			if mesh.gpu == nil || !mesh.gpu.Valid() {
				continue
			}
		}
		pd := r.partDrawFor(pr, rd)
		if pd == nil || pd.group == nil || !pd.group.Valid() {
			continue
		}
		if !boundPipeline {
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			om.Bind(pass)
			boundPipeline = true
		}
		pass.SetBindGroup(render3d.PBRDrawGroup, pd.group)
		if wantColored {
			mesh.colored.Draw(pass)
		} else {
			mesh.gpu.Draw(pass)
		}
		if countOpaqueStats {
			r.batchInst.stats.UnbatchedDraws++
			r.batchInst.stats.DrawCalls++
		}
	}
}

func clampPassInt64(v, lo, hi int64) int32 {
	if v < lo {
		v = lo
	}
	if v > hi {
		v = hi
	}
	return int32(v)
}

func clampPassFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type resolvedPassRect struct {
	vx, vy, vw, vh float32
	sx, sy, sw, sh int32
	active         bool
}

// passTargetSizeFor returns the physical pixel dimensions of desc's target.
// For swapchain passes (Texture == nil && ResolveTarget == nil), it prefers
// dev.SurfaceSize() when positive before falling back to effectiveViewport().
func (r *Renderer) passTargetSizeFor(desc gpu.RenderPassDesc) (int, int) {
	if len(desc.ColorAttachments) > 0 {
		ca := desc.ColorAttachments[0]
		if ca.ResolveTarget != nil && ca.ResolveTarget.Valid() {
			d := ca.ResolveTarget.Desc()
			if d.Width > 0 && d.Height > 0 {
				return int(d.Width), int(d.Height)
			}
		}
		if ca.Texture != nil && ca.Texture.Valid() {
			d := ca.Texture.Desc()
			if d.Width > 0 && d.Height > 0 {
				return int(d.Width), int(d.Height)
			}
		}
	}
	if r.dev != nil {
		if w, h := r.dev.SurfaceSize(); w > 0 && h > 0 {
			return w, h
		}
	}
	w, h := r.effectiveViewport()
	return int(w), int(h)
}

func (r *Renderer) resolvePassViewportAndScissor(desc gpu.RenderPassDesc) (resolvedPassRect, bool) {
	if !r.hasViewportRect && !r.hasScissorRect {
		return resolvedPassRect{}, true
	}
	targetW, targetH := r.passTargetSizeFor(desc)
	if targetW <= 0 || targetH <= 0 {
		return resolvedPassRect{}, false
	}
	tw := float64(targetW)
	th := float64(targetH)

	vx0, vy0, vx1, vy1 := 0.0, 0.0, tw, th
	if r.hasViewportRect {
		vx0 = clampPassFloat64(float64(r.vpRectX), 0, tw)
		vy0 = clampPassFloat64(float64(r.vpRectY), 0, th)
		vx1 = clampPassFloat64(float64(r.vpRectX)+float64(r.vpRectW), 0, tw)
		vy1 = clampPassFloat64(float64(r.vpRectY)+float64(r.vpRectH), 0, th)
		if vx1 <= vx0 || vy1 <= vy0 {
			return resolvedPassRect{}, false
		}
	}

	var sx0, sy0, sw, sh int32
	if r.hasScissorRect {
		tw64 := int64(targetW)
		th64 := int64(targetH)
		sx0 = clampPassInt64(int64(r.scRectX), 0, tw64)
		sy0 = clampPassInt64(int64(r.scRectY), 0, th64)
		sx1 := clampPassInt64(int64(r.scRectX)+int64(r.scRectW), 0, tw64)
		sy1 := clampPassInt64(int64(r.scRectY)+int64(r.scRectH), 0, th64)
		sw = sx1 - sx0
		sh = sy1 - sy0
	} else {
		sx0 = int32(math.Round(vx0))
		sy0 = int32(math.Round(vy0))
		sx1 := int32(math.Round(vx1))
		sy1 := int32(math.Round(vy1))
		sw = sx1 - sx0
		sh = sy1 - sy0
	}
	if sw <= 0 || sh <= 0 {
		return resolvedPassRect{}, false
	}
	return resolvedPassRect{
		vx:     float32(vx0),
		vy:     float32(vy0),
		vw:     float32(vx1 - vx0),
		vh:     float32(vy1 - vy0),
		sx:     sx0,
		sy:     sy0,
		sw:     sw,
		sh:     sh,
		active: true,
	}, true
}

// applyPassViewportAndScissor applies any active sub-viewport (SetViewportRect)
// and/or decoupled scissor (SetScissorRect) clamped to desc's target bounds.
// It returns false when the clamped viewport or scissor has empty area so the
// caller skips recording draws instead of submitting invalid GPU rects.
func (r *Renderer) applyPassViewportAndScissor(pass *gpu.RenderPass, desc gpu.RenderPassDesc) bool {
	if pass == nil || (!r.hasViewportRect && !r.hasScissorRect) {
		return true
	}
	rect, ok := r.resolvePassViewportAndScissor(desc)
	if !ok {
		return false
	}
	if rect.active {
		pass.SetViewport(rect.vx, rect.vy, rect.vw, rect.vh, 0, 1)
		pass.SetScissor(rect.sx, rect.sy, rect.sw, rect.sh)
	}
	return true
}
