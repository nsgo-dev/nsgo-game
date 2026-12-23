package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

type particlePipeKey struct {
	blend       particles.ParticleBlendMode
	textured    bool
	flipbook    bool
	colorFormat gpu.TextureFormat
	sampleCount int
}

type particleEmitterGPU struct {
	emitter  *Emitter3D
	gpu      *particles.GPUParticles3D
	flipbook bool
	tex      *render3d.GPUTexture
	sampler  *render3d.GPUSampler
	texGroup *gpu.BindGroup
}

type particleExtGPU struct {
	gpu      *particles.GPUParticles3D
	flipbook bool
}

type spawnedParticleDef struct {
	ref      string
	cfg      particles.Emitter3DConfig
	tex      *render3d.GPUTexture
	sampler  *render3d.GPUSampler
	texGroup *gpu.BindGroup
	pool     []*spawnedParticle
}

type spawnedParticle struct {
	def       *spawnedParticleDef
	emitter   *particles.Emitter3D
	gpu       *particles.GPUParticles3D
	flipbook  bool
	slot      int
	liveIdx   int
	gen       uint64
	running   bool
	attached  bool
	node      *scene3d.Node
	offset    math3d.Transform
	follow    FollowRule
	transform math3d.Transform
}

type spawnedParticleSlot struct {
	gen uint64
	sp  *spawnedParticle
}

// ParticleHandle references a live fire-and-forget 3D particle spawn created by
// [Renderer.SpawnParticles3D] or [Renderer.SpawnParticles3DAttached].
// A zero handle is inert and reports Alive() == false.
type ParticleHandle struct {
	r    *Renderer
	slot int
	gen  uint64
}

func (h ParticleHandle) resolve() *spawnedParticle {
	if h.r == nil || h.r.closed || h.gen == 0 || h.slot < 0 || h.slot >= len(h.r.spawnedSlots) {
		return nil
	}
	s := h.r.spawnedSlots[h.slot]
	if s.gen != h.gen || s.sp == nil {
		return nil
	}
	return s.sp
}

// Alive reports whether the spawned particle effect is still live and has not been recycled.
func (h ParticleHandle) Alive() bool {
	return h.resolve() != nil
}

// Stop stops new emission on the spawned effect while allowing existing live particles,
// trails, and child sub-emitters to expire before recycling.
func (h ParticleHandle) Stop() {
	sp := h.resolve()
	if sp == nil {
		return
	}
	sp.running = false
	if sp.emitter == nil || !sp.emitter.Active() {
		h.r.recycleSpawnedParticle(sp)
	}
}

// StopAndClear immediately stops emission, clears all live particles, trails, and
// child sub-emitters, and recycles the spawned emitter back to its pool.
func (h ParticleHandle) StopAndClear() {
	sp := h.resolve()
	if sp == nil {
		return
	}
	sp.running = false
	if sp.emitter != nil {
		sp.emitter.Clear()
	}
	h.r.recycleSpawnedParticle(sp)
}

type particleDraw struct {
	gpu      *particles.GPUParticles3D
	pipe     *gpu.Pipeline
	texGroup *gpu.BindGroup
	name     string
	blend    particles.ParticleBlendMode
	count    int
	depth    float32
}

// SetParticles3D sets the external 3D particle emitters drawn after transparent geometry during Draw, DrawTransparent, RecordScene and CaptureFrame. Passing no emitters clears the list; nil entries are ignored.
//
// Each emitter is uploaded into a renderer-owned particles.GPUParticles3D using the camera right and up axes from the last Prepare or PrepareScene call, drawn depth-tested without depth writes using the emitter's Blend mode, sorted back-to-front by camera depth together with built-in scene emitters (preserving submission order for equal depths), and released by Close.
//
// Emitters set after Prepare are uploaded by the next draw call. When that upload fails (creating the pipeline or the instance buffer), the emitter whose upload failed and those after it in the list are not drawn (the ones before it still are), CaptureFrame returns the error, and otherwise the next Prepare or PrepareScene returns it.
func (r *Renderer) SetParticles3D(emitters ...*particles.Emitter3D) {
	if r == nil || r.closed {
		return
	}
	r.particleEmitters = r.particleEmitters[:0]
	for _, e := range emitters {
		if e != nil {
			r.particleEmitters = append(r.particleEmitters, e)
		}
	}
	r.particlesDirty = true
}

const initialParticleGPUCap = 256

// initialParticleBufferCap returns the initial GPU instance buffer capacity for a 3D particle emitter:
// capped at initialParticleGPUCap when idle so a scene or external emitter with a large maxParticles never
// allocates its full buffer up front; GPUParticles3D.Upload grows geometrically on demand.
func initialParticleBufferCap(maxParticles, live int) int {
	capWant := maxParticles
	if capWant <= 0 || capWant > initialParticleGPUCap {
		capWant = initialParticleGPUCap
	}
	if live > capWant {
		capWant = live
	}
	return capWant
}

func (r *Renderer) setupHandleParticles(slot uint32, b *Built) error {
	if len(b.Emitters3D) == 0 {
		return nil
	}
	he := &r.handles[slot]
	he.emitters = make([]particleEmitterGPU, 0, len(b.Emitters3D))
	for i, em := range b.Emitters3D {
		if em == nil || em.Emitter == nil {
			continue
		}
		flipbook := em.Emitter.Flipbook.Active()
		capWant := initialParticleBufferCap(em.Emitter.MaxParticles, em.Emitter.TotalCount())
		gp, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
			Label:    fmt.Sprintf("%s.particles3d.%d.%d", r.label, slot, i),
			Capacity: capWant,
			Flipbook: flipbook,
			Retained: r.opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: object %q particles3d GPU buffer: %w", em.Object, err)
		}
		pe := particleEmitterGPU{
			emitter:  em,
			gpu:      gp,
			flipbook: flipbook,
		}
		if em.Texture != nil {
			gt, err := r.uploadTextureSync(fmt.Sprintf("%s.particles3d.%d.%d.tex", r.label, slot, i), em.Texture, true, 0)
			if err != nil {
				_ = gp.Close()
				return fmt.Errorf("scenemodel: object %q particles3d texture: %w", em.Object, err)
			}
			pe.tex = gt
			samp := r.defaultSampler
			if em.Texture.Sampler != (render3d.SamplerOptions{}) {
				sopts := em.Texture.Sampler
				sopts.Label = fmt.Sprintf("%s.particles3d.%d.%d.samp", r.label, slot, i)
				sopts.Retained = r.opts.Retained
				gs, err := render3d.NewGPUSampler(nil, r.dev, sopts)
				if err != nil {
					_ = gt.Close()
					_ = gp.Close()
					return fmt.Errorf("scenemodel: object %q particles3d sampler: %w", em.Object, err)
				}
				pe.sampler = gs
				samp = gs
			}
			bg, err := render3d.BindTexture(nil, r.dev, r.texLayout, gt, samp)
			if err != nil {
				if pe.sampler != nil {
					_ = pe.sampler.Close()
				}
				_ = gt.Close()
				_ = gp.Close()
				return fmt.Errorf("scenemodel: object %q particles3d bind group: %w", em.Object, err)
			}
			pe.texGroup = bg
		}
		textured := pe.texGroup != nil || flipbook
		if _, err := r.ensureParticlePipeline(em.Emitter.Blend, textured, flipbook); err != nil {
			if pe.texGroup != nil {
				_ = pe.texGroup.Close()
			}
			if pe.sampler != nil {
				_ = pe.sampler.Close()
			}
			if pe.tex != nil {
				_ = pe.tex.Close()
			}
			_ = gp.Close()
			return err
		}
		if textured && pe.texGroup == nil {
			if _, err := r.ensureParticleWhiteGroup(); err != nil {
				_ = gp.Close()
				return err
			}
		}
		he.emitters = append(he.emitters, pe)
	}
	return nil
}

func (r *Renderer) releaseHandleParticles(he *handleEntry) {
	for i := range he.emitters {
		pe := &he.emitters[i]
		if pe.texGroup != nil {
			_ = pe.texGroup.Close()
			pe.texGroup = nil
		}
		if pe.sampler != nil {
			_ = pe.sampler.Close()
			pe.sampler = nil
		}
		if pe.tex != nil {
			_ = pe.tex.Close()
			pe.tex = nil
		}
		if pe.gpu != nil {
			_ = pe.gpu.Close()
			pe.gpu = nil
		}
	}
	clear(he.emitters)
	he.emitters = he.emitters[:0]
}

func (r *Renderer) closeParticles() error {
	var err error
	for i := range r.particleExtBuffers {
		if r.particleExtBuffers[i].gpu != nil {
			err = errors.Join(err, r.particleExtBuffers[i].gpu.Close())
			r.particleExtBuffers[i].gpu = nil
		}
	}
	r.particleExtBuffers = nil
	r.particleEmitters = nil
	if r.particleWhiteGroup != nil {
		err = errors.Join(err, r.particleWhiteGroup.Close())
		r.particleWhiteGroup = nil
	}
	for k, p := range r.particlePipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.particlePipes, k)
	}
	r.particleSceneDraws = nil
	r.particleDraws = nil
	r.hasParticleCam = false
	r.hasParticleFrustum = false
	r.particlesDirty = false
	r.particleSyncErr = nil
	if r.built != nil && r.built.onStepParticlesOwner == r {
		r.built.onStepParticles = nil
		r.built.onStepParticlesOwner = nil
	}
	for _, sp := range r.spawnedLive {
		if sp != nil && sp.gpu != nil {
			err = errors.Join(err, sp.gpu.Close())
			sp.gpu = nil
		}
	}
	r.spawnedLive = nil
	r.spawnedSlots = nil
	r.spawnedFreeSlots = nil
	for ref, def := range r.spawnedDefs {
		if def != nil {
			for _, sp := range def.pool {
				if sp != nil && sp.gpu != nil {
					err = errors.Join(err, sp.gpu.Close())
					sp.gpu = nil
				}
			}
			def.pool = nil
			if def.texGroup != nil {
				err = errors.Join(err, def.texGroup.Close())
				def.texGroup = nil
			}
			if def.sampler != nil {
				err = errors.Join(err, def.sampler.Close())
				def.sampler = nil
			}
			if def.tex != nil {
				err = errors.Join(err, def.tex.Close())
				def.tex = nil
			}
		}
		delete(r.spawnedDefs, ref)
	}
	return err
}

func (r *Renderer) ensureExternalParticleBuffer(slot, capacity, maxParticles int, flipbook bool) (*particles.GPUParticles3D, error) {
	for len(r.particleExtBuffers) <= slot {
		r.particleExtBuffers = append(r.particleExtBuffers, particleExtGPU{})
	}
	stride := uint64(particles.ParticleInstanceStride)
	if flipbook {
		stride = uint64(particles.ParticleFlipbookInstanceStride)
	}
	if limit := r.dev.Limits().MaxBufferSize; limit > 0 && maxParticles > 0 && uint64(maxParticles) > limit/stride {
		return nil, fmt.Errorf("maxParticles %d (%d bytes) exceeds device buffer size limit %d", maxParticles, uint64(maxParticles)*stride, limit)
	}
	cur := &r.particleExtBuffers[slot]
	if cur.gpu != nil && cur.gpu.Valid() && cur.flipbook == flipbook {
		return cur.gpu, nil
	}
	if cur.gpu != nil {
		_ = cur.gpu.Close()
		cur.gpu = nil
	}
	buf, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
		Label:    fmt.Sprintf("%s.particles3d.ext.%d", r.label, slot),
		Capacity: max(capacity, 1),
		Flipbook: flipbook,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	cur.gpu = buf
	cur.flipbook = flipbook
	return buf, nil
}

func (r *Renderer) ensureParticleWhiteGroup() (*gpu.BindGroup, error) {
	if r.particleWhiteGroup != nil {
		return r.particleWhiteGroup, nil
	}
	bg, err := render3d.BindTexture(nil, r.dev, r.texLayout, r.white, r.defaultSampler)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: particles3d white bind group: %w", err)
	}
	r.particleWhiteGroup = bg
	return bg, nil
}

func (r *Renderer) ensureParticlePipeline(blend particles.ParticleBlendMode, textured, flipbook bool) (*gpu.Pipeline, error) {
	if r.particlePipes == nil {
		r.particlePipes = make(map[particlePipeKey]*gpu.Pipeline)
	}
	colorFmt := r.colorFormatFor(r.shading)
	sampleCount := r.sampleCountFor(r.shading)
	key := particlePipeKey{blend: blend, textured: textured, flipbook: flipbook, colorFormat: colorFmt, sampleCount: sampleCount}
	if p, ok := r.particlePipes[key]; ok && p != nil {
		return p, nil
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	var texLayout *gpu.BindGroupLayout
	if textured || flipbook {
		texLayout = r.texLayout
	}
	label := fmt.Sprintf("%s.particles3d.%s", r.label, blend)
	if flipbook {
		label += ".flipbook"
	} else if textured {
		label += ".textured"
	}
	pipe, err := particles.NewParticlePipeline(nil, r.dev, particles.ParticlePipelineOptions{
		Label:         label,
		CameraLayout:  r.cam.Layout(),
		TextureLayout: texLayout,
		ColorFormat:   colorFmt,
		DepthFormat:   depthFmt,
		DepthWrite:    false,
		Blend:         blend,
		Flipbook:      flipbook,
		SampleCount:   sampleCount,
		Retained:      r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: particles3d pipeline (%s): %w", blend, err)
	}
	r.particlePipes[key] = pipe
	return pipe, nil
}

func (r *Renderer) beginParticleFrame() {
	if r == nil || r.closed {
		return
	}
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for i := range he.emitters {
			em := he.emitters[i].emitter
			if em == nil {
				continue
			}
			em.offscreen = em.Offscreen == "pause"
		}
	}
}

func (r *Renderer) prepareParticles(cam *scene3d.Camera, layerMask uint32, writeGPU bool) error {
	camPos := cam.Pos
	camFwd := cam.Forward()
	camRight := cam.Right()
	camUp := cam.Up()
	frustum := cam.Frustum()
	if writeGPU {
		r.particleCamPos = camPos
		r.particleCamFwd = camFwd
		r.particleCamRight = camRight
		r.particleCamUp = camUp
		r.particleFrustum = frustum
		r.hasParticleCam = true
		r.hasParticleFrustum = true
		r.particleSceneDraws = r.particleSceneDraws[:0]
	}

	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for i := range he.emitters {
			pe := &he.emitters[i]
			em := pe.emitter
			if em == nil || em.Emitter == nil {
				continue
			}
			if em.Node != nil {
				if !em.Node.EffectiveVisible() || !em.Node.EffectiveEnabled() {
					continue
				}
				layer := em.Node.Layer
				if layer == 0 {
					layer = scene3d.LayerDefault
				}
				if layer&layerMask == 0 {
					continue
				}
			} else if layerMask == 0 {
				continue
			}
			em.applyTransform()
			visible := em.testVisibility(frustum)
			if em.Offscreen != "pause" {
				em.offscreen = false
			} else if visible {
				em.offscreen = false
			}
			n := em.Emitter.TotalCount()
			if n == 0 || !visible {
				continue
			}
			if writeGPU {
				if em.Emitter.Blend != particles.BlendAdditive {
					em.Emitter.SortByDepth(camPos, camFwd)
				}
				flipbook := em.Emitter.Flipbook.Active()
				textured := pe.texGroup != nil || flipbook
				if pe.gpu == nil || pe.flipbook != flipbook {
					capWant := initialParticleBufferCap(em.Emitter.MaxParticles, n)
					next, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
						Label:    fmt.Sprintf("%s.particles3d.%d.%d", r.label, hSlot, i),
						Capacity: capWant,
						Flipbook: flipbook,
						Retained: r.opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: object %q particles3d GPU buffer: %w", em.Object, err)
					}
					if pe.gpu != nil {
						_ = pe.gpu.Close()
					}
					pe.gpu = next
					pe.flipbook = flipbook
				}
				pipe, err := r.ensureParticlePipeline(em.Emitter.Blend, textured, flipbook)
				if err != nil {
					return err
				}
				texGroup := pe.texGroup
				if textured && texGroup == nil {
					texGroup, err = r.ensureParticleWhiteGroup()
					if err != nil {
						return err
					}
				}
				if err := pe.gpu.Upload(em.Emitter, camRight, camUp); err != nil {
					return fmt.Errorf("scenemodel: object %q particles3d upload: %w", em.Object, err)
				}
				if cnt := int(pe.gpu.Count()); cnt > 0 {
					depth := em.Emitter.Position.Sub(camPos).Dot(camFwd)
					r.particleSceneDraws = append(r.particleSceneDraws, particleDraw{
						gpu:      pe.gpu,
						pipe:     pipe,
						texGroup: texGroup,
						name:     em.Object,
						blend:    em.Emitter.Blend,
						count:    cnt,
						depth:    depth,
					})
				}
			}
			r.plan.Stats.Particles += n
			r.plan.Stats.TransparentDraws++
			r.plan.Stats.TotalDrawCalls++
			r.plan.Stats.Triangles += 2 * uint64(n)
			r.plan.Stats.Vertices += 4 * uint64(n)
		}
	}

	for _, sp := range r.spawnedLive {
		if sp == nil || sp.emitter == nil {
			continue
		}
		if sp.attached && sp.node != nil {
			if !sp.node.EffectiveVisible() || !sp.node.EffectiveEnabled() {
				continue
			}
			layer := sp.node.Layer
			if layer == 0 {
				layer = scene3d.LayerDefault
			}
			if layer&layerMask == 0 {
				continue
			}
		} else if layerMask == 0 {
			continue
		}
		sp.applyTransform()
		n := sp.emitter.TotalCount()
		if n == 0 {
			continue
		}
		if bounds, ok := sp.emitter.Bounds(); ok && !frustum.IntersectsAABB(bounds) {
			continue
		}
		if writeGPU {
			if sp.emitter.Blend != particles.BlendAdditive {
				sp.emitter.SortByDepth(camPos, camFwd)
			}
			flipbook := sp.emitter.Flipbook.Active()
			textured := (sp.def != nil && sp.def.texGroup != nil) || flipbook
			if sp.gpu == nil || !sp.gpu.Valid() || sp.flipbook != flipbook {
				capWant := initialParticleBufferCap(sp.emitter.MaxParticles, n)
				next, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
					Label:    fmt.Sprintf("%s.particles3d.spawn.%d", r.label, sp.slot),
					Capacity: capWant,
					Flipbook: flipbook,
					Retained: r.opts.Retained,
				})
				if err != nil {
					return fmt.Errorf("scenemodel: spawned particles3d GPU buffer: %w", err)
				}
				if sp.gpu != nil {
					_ = sp.gpu.Close()
				}
				sp.gpu = next
				sp.flipbook = flipbook
			}
			pipe, err := r.ensureParticlePipeline(sp.emitter.Blend, textured, flipbook)
			if err != nil {
				return err
			}
			var texGroup *gpu.BindGroup
			if sp.def != nil {
				texGroup = sp.def.texGroup
			}
			if textured && texGroup == nil {
				texGroup, err = r.ensureParticleWhiteGroup()
				if err != nil {
					return err
				}
			}
			if err := sp.gpu.Upload(sp.emitter, camRight, camUp); err != nil {
				return fmt.Errorf("scenemodel: spawned particles3d upload: %w", err)
			}
			if cnt := int(sp.gpu.Count()); cnt > 0 {
				depth := sp.emitter.Position.Sub(camPos).Dot(camFwd)
				name := "spawned_particles3d"
				if sp.def != nil && sp.def.ref != "" {
					name = sp.def.ref
				}
				r.particleSceneDraws = append(r.particleSceneDraws, particleDraw{
					gpu:      sp.gpu,
					pipe:     pipe,
					texGroup: texGroup,
					name:     name,
					blend:    sp.emitter.Blend,
					count:    cnt,
					depth:    depth,
				})
			}
		}
		r.plan.Stats.Particles += n
		r.plan.Stats.TransparentDraws++
		r.plan.Stats.TotalDrawCalls++
		r.plan.Stats.Triangles += 2 * uint64(n)
		r.plan.Stats.Vertices += 4 * uint64(n)
	}

	extStats, err := r.prepareExternalParticles(writeGPU, frustum, true)
	if err != nil {
		return err
	}
	r.plan.Stats = r.plan.Stats.Add(extStats)
	return nil
}

func (r *Renderer) prepareExternalParticles(writeGPU bool, frustum math3d.Frustum, hasFrustum bool) (render3d.RenderStats, error) {
	var stats render3d.RenderStats
	if !writeGPU {
		for _, e := range r.particleEmitters {
			if e == nil {
				continue
			}
			n := e.TotalCount()
			if n == 0 {
				continue
			}
			if hasFrustum {
				if bounds, ok := e.Bounds(); ok && !frustum.IntersectsAABB(bounds) {
					continue
				}
			}
			stats.Particles += n
			stats.TransparentDraws++
			stats.TotalDrawCalls++
			stats.Triangles += 2 * uint64(n)
			stats.Vertices += 4 * uint64(n)
		}
		return stats, nil
	}

	r.particleDraws = append(r.particleDraws[:0], r.particleSceneDraws...)
	for i, e := range r.particleEmitters {
		if e == nil {
			continue
		}
		n := e.TotalCount()
		if n == 0 {
			if i < len(r.particleExtBuffers) && r.particleExtBuffers[i].gpu.Valid() {
				_ = r.particleExtBuffers[i].gpu.Upload(nil, r.particleCamRight, r.particleCamUp)
			}
			continue
		}
		if hasFrustum {
			if bounds, ok := e.Bounds(); ok && !frustum.IntersectsAABB(bounds) {
				continue
			}
		}
		stats.Particles += n
		stats.TransparentDraws++
		stats.TotalDrawCalls++
		stats.Triangles += 2 * uint64(n)
		stats.Vertices += 4 * uint64(n)

		if e.Blend != particles.BlendAdditive {
			e.SortByDepth(r.particleCamPos, r.particleCamFwd)
		}
		flipbook := e.Flipbook.Active()
		pipe, err := r.ensureParticlePipeline(e.Blend, flipbook, flipbook)
		if err != nil {
			return render3d.RenderStats{}, err
		}
		var texGroup *gpu.BindGroup
		if flipbook {
			texGroup, err = r.ensureParticleWhiteGroup()
			if err != nil {
				return render3d.RenderStats{}, err
			}
		}
		buf, err := r.ensureExternalParticleBuffer(i, initialParticleBufferCap(e.MaxParticles, n), e.MaxParticles, flipbook)
		if err != nil {
			return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d buffer: %w", err)
		}
		if err := buf.Upload(e, r.particleCamRight, r.particleCamUp); err != nil {
			return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d upload: %w", err)
		}
		if cnt := int(buf.Count()); cnt > 0 {
			depth := e.Position.Sub(r.particleCamPos).Dot(r.particleCamFwd)
			r.particleDraws = append(r.particleDraws, particleDraw{
				gpu:      buf,
				pipe:     pipe,
				texGroup: texGroup,
				name:     fmt.Sprintf("particles3d[%d]", i),
				blend:    e.Blend,
				count:    cnt,
				depth:    depth,
			})
		}
	}
	for i := len(r.particleEmitters); i < len(r.particleExtBuffers); i++ {
		if r.particleExtBuffers[i].gpu.Valid() {
			_ = r.particleExtBuffers[i].gpu.Upload(nil, math3d.Vec3{}, math3d.Vec3{})
		}
	}
	if len(r.particleDraws) > 1 {
		slices.SortStableFunc(r.particleDraws, func(a, b particleDraw) int {
			return cmp.Compare(b.depth, a.depth)
		})
	}
	r.particlesDirty = false
	return stats, nil
}

// syncDirtyParticles uploads the emitters SetParticles3D set since the last upload for the draw calls that have no error result, keeping the first failure for the next Prepare or PrepareScene to return.
func (r *Renderer) syncDirtyParticles() {
	if err := r.trySyncDirtyParticles(); err != nil && r.particleSyncErr == nil {
		r.particleSyncErr = err
	}
}

// trySyncDirtyParticles uploads the emitters SetParticles3D set since the last upload. A failure clears particlesDirty so the remaining draw calls of the frame do not retry it; the next Prepare or SetParticles3D does.
func (r *Renderer) trySyncDirtyParticles() error {
	if r == nil || r.closed || !r.particlesDirty || !r.hasParticleCam {
		return nil
	}
	if _, err := r.prepareExternalParticles(true, r.particleFrustum, r.hasParticleFrustum); err != nil {
		r.particlesDirty = false
		return err
	}
	return nil
}

func (r *Renderer) hasParticles() bool {
	if r == nil || r.closed {
		return false
	}
	if len(r.particleDraws) > 0 {
		return true
	}
	if r.particlesDirty && r.hasParticleCam {
		for _, e := range r.particleEmitters {
			if e != nil && e.TotalCount() > 0 {
				return true
			}
		}
	}
	return false
}

func (r *Renderer) drawParticles(pass *gpu.RenderPass) {
	if r == nil || pass == nil || r.cam == nil || r.closed {
		return
	}
	r.syncDirtyParticles()
	if len(r.particleDraws) == 0 {
		return
	}
	fc := r.activeCapture()
	pushed := false
	var lastPipe *gpu.Pipeline
	var lastTex *gpu.BindGroup
	for i := range r.particleDraws {
		d := &r.particleDraws[i]
		if !d.gpu.Valid() || d.pipe == nil || d.count == 0 {
			continue
		}
		if fc != nil {
			if !fc.RecordDraw(render3d.CapturedDraw{
				ObjectName:    d.name,
				Mesh:          "billboard_quad",
				Material:      "particles3d",
				Shader:        "particles3d",
				PipelineKey:   "particles3d." + d.blend.String(),
				BlendState:    d.blend.String(),
				DepthState:    "less_equal/read",
				InstanceCount: d.count,
				Triangles:     uint64(2 * d.count),
				Vertices:      uint64(4 * d.count),
			}) {
				continue
			}
		}
		if !pushed {
			pass.PushDebugGroup("render3d.particles3d")
			defer pass.PopDebugGroup()
			pushed = true
		}
		if d.pipe != lastPipe {
			pass.SetPipeline(d.pipe)
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			lastPipe = d.pipe
			lastTex = nil
		}
		if d.texGroup != nil && d.texGroup != lastTex {
			pass.SetBindGroup(1, d.texGroup)
			lastTex = d.texGroup
		}
		d.gpu.Draw(pass)
	}
}

// SpawnParticles3D spawns a fire-and-forget 3D particle emitter defined by the
// .particles3d.yaml file at ref (resolved through the scene's ModelResolver /
// Particles3DResolver) placed at world transform at. Emitters and GPU buffers
// are pooled per definition, stepped by StepParticles (or Built.StepParticles),
// and automatically recycled once emission ends and no particles, trails, or
// sub-emitter children remain alive.
func (r *Renderer) SpawnParticles3D(ref string, at math3d.Transform) (ParticleHandle, error) {
	return r.spawnParticles3D(ref, false, nil, at, DefaultFollowRule())
}

// SpawnParticles3DAttached spawns a fire-and-forget 3D particle emitter defined
// by ref attached to node with local offset and follow rules. Emitters and GPU
// buffers are pooled per definition, follow node on every step and prepare, and
// recycle automatically once emission ends and nothing remains alive.
func (r *Renderer) SpawnParticles3DAttached(ref string, node *scene3d.Node, offset math3d.Transform, follow FollowRule) (ParticleHandle, error) {
	if node == nil {
		return ParticleHandle{}, scene3d.ErrNilNode
	}
	return r.spawnParticles3D(ref, true, node, offset, follow)
}

// StepParticles advances every scene 3D particle emitter across active handles
// and every fire-and-forget 3D particle spawn, recycling finished spawns back
// to their per-definition pools.
func (r *Renderer) StepParticles(dt time.Duration) {
	if r == nil || r.closed || dt <= 0 {
		return
	}
	if r.built != nil {
		r.built.stepSceneParticles(dt)
	}
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		if he.isBase {
			continue
		}
		for i := range he.emitters {
			stepEmitter3D(he.emitters[i].emitter, dt)
		}
	}
	r.stepSpawnedParticles(dt)
}

func (r *Renderer) spawnParticles3D(ref string, attached bool, node *scene3d.Node, atOrOffset math3d.Transform, follow FollowRule) (ParticleHandle, error) {
	if r == nil || r.closed {
		return ParticleHandle{}, errors.New("scenemodel: SpawnParticles3D on a nil or closed renderer")
	}
	if ref == "" {
		return ParticleHandle{}, errors.New("scenemodel: SpawnParticles3D ref must not be empty")
	}
	def, err := r.loadSpawnedParticleDef(ref)
	if err != nil {
		return ParticleHandle{}, err
	}
	initCfg := def.cfg
	initCfg.Prewarm = 0

	var sp *spawnedParticle
	if n := len(def.pool); n > 0 {
		sp = def.pool[n-1]
		def.pool[n-1] = nil
		def.pool = def.pool[:n-1]
		sp.emitter.ReloadConfig(initCfg)
		sp.emitter.Reset()
		sp.emitter.Prewarm = def.cfg.Prewarm
	} else {
		em := particles.NewEmitter3D(initCfg)
		em.Prewarm = def.cfg.Prewarm
		sp = &spawnedParticle{
			def:     def,
			emitter: em,
		}
	}

	var slot int
	if n := len(r.spawnedFreeSlots); n > 0 {
		slot = r.spawnedFreeSlots[n-1]
		r.spawnedFreeSlots = r.spawnedFreeSlots[:n-1]
	} else {
		slot = len(r.spawnedSlots)
		r.spawnedSlots = append(r.spawnedSlots, spawnedParticleSlot{})
	}
	r.nextSpawnGen++
	gen := r.nextSpawnGen

	sp.slot = slot
	sp.gen = gen
	sp.running = true
	sp.attached = attached
	sp.node = node
	if attached {
		sp.offset = atOrOffset
		sp.follow = follow
		sp.transform = math3d.TransformIdentity()
	} else {
		sp.transform = atOrOffset
		sp.offset = math3d.TransformIdentity()
		sp.follow = DefaultFollowRule()
	}
	sp.applyTransform()
	if def.cfg.Prewarm > 0 {
		sp.emitter.Seek(def.cfg.Prewarm, particles.DefaultPrewarmStep)
	}
	sp.liveIdx = len(r.spawnedLive)
	r.spawnedLive = append(r.spawnedLive, sp)
	r.spawnedSlots[slot] = spawnedParticleSlot{gen: gen, sp: sp}
	return ParticleHandle{r: r, slot: slot, gen: gen}, nil
}

func (r *Renderer) loadSpawnedParticleDef(ref string) (*spawnedParticleDef, error) {
	if r.spawnedDefs == nil {
		r.spawnedDefs = make(map[string]*spawnedParticleDef)
	}
	if def, ok := r.spawnedDefs[ref]; ok && def != nil {
		return def, nil
	}
	var models ModelResolver
	if r.built != nil {
		models = r.built.models
	}
	resolver, ok := models.(Particles3DResolver)
	if !ok {
		return nil, fmt.Errorf("scenemodel: SpawnParticles3D %q requires a Built built with a Particles3DResolver", ref)
	}
	cfg, err := resolver.Particles3D(ref)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: SpawnParticles3D %q: %w", ref, err)
	}
	def := &spawnedParticleDef{
		ref: ref,
		cfg: cfg,
	}
	var tex *Texture
	for _, dp := range cfg.DrawPasses {
		if dp.Kind == particles.DrawPass3DQuad && dp.Material != "" {
			if _, ok := models.(sceneformat.MaterialResolver); ok {
				b := newBuilder(r.built, models)
				mat, _, _, err := b.fileMaterial(dp.Material)
				if err != nil {
					return nil, fmt.Errorf("scenemodel: SpawnParticles3D %q material %q: %w", ref, dp.Material, err)
				}
				tex = mat.BaseColorTexture
			}
			break
		}
	}
	if tex != nil && r.dev != nil {
		gt, err := r.uploadTextureSync(fmt.Sprintf("%s.particles3d.spawn.%s.tex", r.label, ref), tex, true, 0)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: SpawnParticles3D %q texture: %w", ref, err)
		}
		def.tex = gt
		samp := r.defaultSampler
		if tex.Sampler != (render3d.SamplerOptions{}) {
			sopts := tex.Sampler
			sopts.Label = fmt.Sprintf("%s.particles3d.spawn.%s.samp", r.label, ref)
			sopts.Retained = r.opts.Retained
			gs, err := render3d.NewGPUSampler(nil, r.dev, sopts)
			if err != nil {
				_ = gt.Close()
				return nil, fmt.Errorf("scenemodel: SpawnParticles3D %q sampler: %w", ref, err)
			}
			def.sampler = gs
			samp = gs
		}
		bg, err := render3d.BindTexture(nil, r.dev, r.texLayout, gt, samp)
		if err != nil {
			if def.sampler != nil {
				_ = def.sampler.Close()
			}
			_ = gt.Close()
			return nil, fmt.Errorf("scenemodel: SpawnParticles3D %q bind group: %w", ref, err)
		}
		def.texGroup = bg
	}
	r.spawnedDefs[ref] = def
	return def, nil
}

func (sp *spawnedParticle) applyTransform() {
	if sp == nil || sp.emitter == nil || sp.def == nil {
		return
	}
	if sp.attached {
		if sp.node == nil {
			return
		}
		applyEmitterTransform(sp.emitter, sp.node.WorldTransform(), sp.offset, sp.def.cfg.Position, sp.def.cfg.Rotation, sp.follow)
		return
	}
	applyEmitterTransform(sp.emitter, sp.transform, math3d.TransformIdentity(), sp.def.cfg.Position, sp.def.cfg.Rotation, FollowRule{Position: true, Rotation: true, Scale: true})
}

func (r *Renderer) recycleSpawnedParticle(sp *spawnedParticle) {
	if r == nil || sp == nil {
		return
	}
	if sp.slot >= 0 && sp.slot < len(r.spawnedSlots) && r.spawnedSlots[sp.slot].sp == sp {
		r.spawnedSlots[sp.slot].sp = nil
		r.spawnedFreeSlots = append(r.spawnedFreeSlots, sp.slot)
	}
	if idx := sp.liveIdx; idx >= 0 && idx < len(r.spawnedLive) && r.spawnedLive[idx] == sp {
		last := len(r.spawnedLive) - 1
		if idx != last {
			moved := r.spawnedLive[last]
			r.spawnedLive[idx] = moved
			if moved != nil {
				moved.liveIdx = idx
			}
		}
		r.spawnedLive[last] = nil
		r.spawnedLive = r.spawnedLive[:last]
	}
	sp.liveIdx = -1
	sp.slot = -1
	sp.gen = 0
	sp.running = false
	sp.attached = false
	sp.node = nil
	if sp.emitter != nil {
		sp.emitter.Clear()
	}
	if sp.def != nil {
		sp.def.pool = append(sp.def.pool, sp)
	}
}

func (r *Renderer) stepSpawnedParticles(dt time.Duration) {
	if r == nil || r.closed || dt <= 0 || len(r.spawnedLive) == 0 {
		return
	}
	for i := 0; i < len(r.spawnedLive); {
		sp := r.spawnedLive[i]
		if sp == nil || sp.emitter == nil {
			r.recycleSpawnedParticle(sp)
			continue
		}
		sp.applyTransform()
		if sp.running {
			sp.emitter.Step(dt)
			if !sp.emitter.IsEmitting() && !sp.emitter.Active() {
				r.recycleSpawnedParticle(sp)
				continue
			}
		} else {
			if sp.emitter.Active() {
				sp.emitter.Advance(dt)
			}
			if !sp.emitter.Active() {
				r.recycleSpawnedParticle(sp)
				continue
			}
		}
		i++
	}
}
