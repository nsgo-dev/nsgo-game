package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// particlePipeKey selects a particle pipeline. linear is set where the billboard pipelines set it, so particles match sprites on every target: lit shading under RendererOptions.LinearOutput, which a glow or auto-exposure scene forces, writes linear RGB, and other passes encode to sRGB unless the target format does.
type particlePipeKey struct {
	blend       particles.ParticleBlendMode
	textured    bool
	flipbook    bool
	hdr         bool
	depthWrite  bool
	alphaCutoff float32
	colorFormat gpu.TextureFormat
	sampleCount int
	linear      bool
}

type particleMeshPipeKey struct {
	blend       particles.ParticleBlendMode
	textured    bool
	unlit       bool
	colorFormat gpu.TextureFormat
	sampleCount int
}

type particleTrailPipeKey struct {
	blend       particles.ParticleBlendMode
	colorFormat gpu.TextureFormat
	sampleCount int
}

type particleMeshPassGPU struct {
	pass     particles.DrawPass3D
	meshes   []*particles.GPUMeshParticles3D
	tex      *render3d.GPUTexture
	sampler  *render3d.GPUSampler
	texGroup *gpu.BindGroup
	unlit    bool
	scratch  [][]byte
}

// particleNodeGPU is the quad instance buffer of one child sub-emitter, in the layout its Flipbook and HDR intensity need, and the name of its draw.
type particleNodeGPU struct {
	gpu      *particles.GPUParticles3D
	flipbook bool
	hdr      bool
	name     string
}

type particleEmitterGPU struct {
	emitter    *Emitter3D
	effect     *Effect3D
	gpu        *particles.GPUParticles3D
	flipbook   bool
	hdr        bool
	subs       []particleNodeGPU
	tex        *render3d.GPUTexture
	sampler    *render3d.GPUSampler
	texGroup   *gpu.BindGroup
	meshPasses []particleMeshPassGPU
	trailGPU   *particles.GPUParticleTrails3D
}

type particleExtGPU struct {
	gpu      *particles.GPUParticles3D
	flipbook bool
	hdr      bool
	subs     []particleNodeGPU
	trailGPU *particles.GPUParticleTrails3D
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
	hdr       bool
	subs      []particleNodeGPU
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

type particleDrawKind uint8

const (
	particleDrawQuad particleDrawKind = iota
	particleDrawMesh
	particleDrawTrail
)

type particleDraw struct {
	kind         particleDrawKind
	gpu          *particles.GPUParticles3D
	meshGPU      *particles.GPUMeshParticles3D
	trailGPU     *particles.GPUParticleTrails3D
	pipe         *gpu.Pipeline
	lightGroup   *gpu.BindGroup
	texGroup     *gpu.BindGroup
	name         string
	blend        particles.ParticleBlendMode
	flipbook     bool
	depthWrite   bool
	opaque       bool
	sortPriority int
	count        int
	triangles    uint64
	vertices     uint64
	depth        float32
}

// SetParticles3D sets the external 3D particle emitters drawn after transparent geometry during Draw, DrawTransparent, RecordScene and CaptureFrame. Passing no emitters clears the list; nil entries are ignored.
//
// Each emitter is uploaded into a renderer-owned particles.GPUParticles3D (and particles.GPUParticleTrails3D when Trail is configured) using the camera right and up axes from the last Prepare or PrepareScene call, drawn depth-tested without depth writes using the emitter's Blend mode, sorted back-to-front by camera depth together with built-in scene emitters (preserving submission order for equal depths), and released by Close.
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
	total := len(b.Emitters3D)
	for _, ef := range b.Effects3D {
		if ef != nil {
			total += len(ef.Slots)
		}
	}
	if total == 0 {
		return nil
	}
	he := &r.handles[slot]
	he.emitters = make([]particleEmitterGPU, 0, total)

	addEmitter := func(idx int, em *Emitter3D, ef *Effect3D) error {
		if em == nil || em.Emitter == nil {
			return nil
		}
		pe := particleEmitterGPU{
			emitter: em,
			effect:  ef,
		}
		cleanup := func() {
			r.releaseParticleEmitterGPU(&pe)
		}
		if em.HasQuadPass {
			flipbook := em.Emitter.Flipbook.Active()
			hdr := em.Emitter.HasHDRIntensity()
			capWant := initialParticleBufferCap(em.Emitter.MaxParticles, em.Emitter.TotalCount())
			gp, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
				Label:    fmt.Sprintf("%s.particles3d.%d.%d", r.label, slot, idx),
				Capacity: capWant,
				Flipbook: flipbook,
				HDR:      hdr,
				Retained: r.opts.Retained,
			})
			if err != nil {
				cleanup()
				return fmt.Errorf("scenemodel: object %q particles3d GPU buffer: %w", em.Object, err)
			}
			pe.gpu = gp
			pe.flipbook = flipbook
			pe.hdr = hdr
			if em.Texture != nil {
				gt, gs, bg, err := r.uploadParticleTexture(fmt.Sprintf("%s.particles3d.%d.%d", r.label, slot, idx), em.Texture)
				if err != nil {
					cleanup()
					return fmt.Errorf("scenemodel: object %q particles3d texture: %w", em.Object, err)
				}
				pe.tex = gt
				pe.sampler = gs
				pe.texGroup = bg
			}
			textured := pe.texGroup != nil || flipbook
			if _, err := r.ensureParticlePipeline(em.Emitter.Blend, textured, flipbook, hdr, em.Emitter.EffectiveDepthWrite(), em.Emitter.AlphaCutoff); err != nil {
				cleanup()
				return err
			}
			if textured && pe.texGroup == nil {
				if _, err := r.ensureParticleWhiteGroup(); err != nil {
					cleanup()
					return err
				}
			}
		}
		if len(em.MeshPasses) > 0 {
			pe.meshPasses = make([]particleMeshPassGPU, 0, len(em.MeshPasses))
			capWant := initialParticleBufferCap(em.Emitter.MaxParticles, em.Emitter.TotalCount())
			for pi, mp := range em.MeshPasses {
				mpg := particleMeshPassGPU{
					pass:   mp.Pass,
					meshes: make([]*particles.GPUMeshParticles3D, 0, len(mp.Meshes)),
					unlit:  mp.Unlit,
				}
				for mi, md := range mp.Meshes {
					gm, err := particles.NewGPUMeshParticles3D(nil, r.dev, md, particles.GPUMeshParticles3DOptions{
						Label:    fmt.Sprintf("%s.particles3d.mesh.%d.%d.%d.%d", r.label, slot, idx, pi, mi),
						Capacity: capWant,
						Retained: r.opts.Retained,
					})
					if err != nil {
						for _, prev := range mpg.meshes {
							_ = prev.Close()
						}
						cleanup()
						return fmt.Errorf("scenemodel: object %q particles3d mesh buffer: %w", em.Object, err)
					}
					mpg.meshes = append(mpg.meshes, gm)
				}
				if mp.Texture != nil {
					gt, gs, bg, err := r.uploadParticleTexture(fmt.Sprintf("%s.particles3d.mesh.%d.%d.%d", r.label, slot, idx, pi), mp.Texture)
					if err != nil {
						for _, prev := range mpg.meshes {
							_ = prev.Close()
						}
						cleanup()
						return fmt.Errorf("scenemodel: object %q particles3d mesh texture: %w", em.Object, err)
					}
					mpg.tex = gt
					mpg.sampler = gs
					mpg.texGroup = bg
				}
				unlit := mp.Unlit || r.shading == ShadingUnlit
				if _, err := r.ensureParticleMeshPipeline(em.Emitter.Blend, mpg.texGroup != nil, unlit); err != nil {
					if mpg.texGroup != nil {
						_ = mpg.texGroup.Close()
					}
					if mpg.sampler != nil {
						_ = mpg.sampler.Close()
					}
					if mpg.tex != nil {
						_ = mpg.tex.Close()
					}
					for _, prev := range mpg.meshes {
						_ = prev.Close()
					}
					cleanup()
					return err
				}
				pe.meshPasses = append(pe.meshPasses, mpg)
			}
		}
		if em.Emitter.Trail != nil {
			tg, err := particles.NewGPUParticleTrails3D(nil, r.dev, particles.GPUParticleTrails3DOptions{
				Label:    fmt.Sprintf("%s.particles3d.trail.%d.%d", r.label, slot, idx),
				Capacity: 512,
				Retained: r.opts.Retained,
			})
			if err != nil {
				cleanup()
				return fmt.Errorf("scenemodel: object %q particles3d trail buffer: %w", em.Object, err)
			}
			pe.trailGPU = tg
			if _, err := r.ensureParticleTrailPipeline(em.Emitter.Blend); err != nil {
				cleanup()
				return err
			}
		}
		he.emitters = append(he.emitters, pe)
		return nil
	}

	idx := 0
	for _, em := range b.Emitters3D {
		if err := addEmitter(idx, em, nil); err != nil {
			return err
		}
		idx++
	}
	for _, ef := range b.Effects3D {
		if ef == nil {
			continue
		}
		for _, em := range ef.Slots {
			if err := addEmitter(idx, em, ef); err != nil {
				return err
			}
			idx++
		}
	}
	return nil
}

func (r *Renderer) uploadParticleTexture(label string, tex *Texture) (*render3d.GPUTexture, *render3d.GPUSampler, *gpu.BindGroup, error) {
	gt, err := r.uploadTextureSync(label+".tex", tex, true, 0)
	if err != nil {
		return nil, nil, nil, err
	}
	var gs *render3d.GPUSampler
	samp := r.defaultSampler
	if tex.Sampler != (render3d.SamplerOptions{}) {
		sopts := tex.Sampler
		sopts.Label = label + ".samp"
		sopts.Retained = r.opts.Retained
		gs, err = render3d.NewGPUSampler(nil, r.dev, sopts)
		if err != nil {
			_ = gt.Close()
			return nil, nil, nil, err
		}
		samp = gs
	}
	bg, err := render3d.BindTexture(nil, r.dev, r.texLayout, gt, samp)
	if err != nil {
		if gs != nil {
			_ = gs.Close()
		}
		_ = gt.Close()
		return nil, nil, nil, err
	}
	return gt, gs, bg, nil
}

func (r *Renderer) releaseParticleEmitterGPU(pe *particleEmitterGPU) {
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
	_ = closeParticleNodes(pe.subs)
	pe.subs = nil
	for i := range pe.meshPasses {
		mp := &pe.meshPasses[i]
		if mp.texGroup != nil {
			_ = mp.texGroup.Close()
			mp.texGroup = nil
		}
		if mp.sampler != nil {
			_ = mp.sampler.Close()
			mp.sampler = nil
		}
		if mp.tex != nil {
			_ = mp.tex.Close()
			mp.tex = nil
		}
		for _, gm := range mp.meshes {
			if gm != nil {
				_ = gm.Close()
			}
		}
		mp.meshes = nil
	}
	pe.meshPasses = nil
	if pe.trailGPU != nil {
		_ = pe.trailGPU.Close()
		pe.trailGPU = nil
	}
}

func (r *Renderer) releaseHandleParticles(he *handleEntry) {
	for i := range he.emitters {
		r.releaseParticleEmitterGPU(&he.emitters[i])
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
		err = errors.Join(err, closeParticleNodes(r.particleExtBuffers[i].subs))
		if r.particleExtBuffers[i].trailGPU != nil {
			err = errors.Join(err, r.particleExtBuffers[i].trailGPU.Close())
			r.particleExtBuffers[i].trailGPU = nil
		}
	}
	r.particleExtBuffers = nil
	r.particleEmitters = nil
	r.particleTree = nil
	r.particleScratch = nil
	if r.particleWhiteGroup != nil {
		err = errors.Join(err, r.particleWhiteGroup.Close())
		r.particleWhiteGroup = nil
	}
	if r.particleLightGroup != nil {
		err = errors.Join(err, r.particleLightGroup.Close())
		r.particleLightGroup = nil
	}
	if r.particleLightLayout != nil {
		err = errors.Join(err, r.particleLightLayout.Close())
		r.particleLightLayout = nil
	}
	for k, p := range r.particlePipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.particlePipes, k)
	}
	for k, p := range r.particleMeshPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.particleMeshPipes, k)
	}
	for k, p := range r.particleTrailPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.particleTrailPipes, k)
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
		if sp != nil {
			err = errors.Join(err, closeParticleNodes(sp.subs))
			sp.subs = nil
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
				if sp != nil {
					err = errors.Join(err, closeParticleNodes(sp.subs))
					sp.subs = nil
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

func (r *Renderer) ensureExternalParticleBuffer(slot, capacity, maxParticles int, flipbook, hdr bool) (*particles.GPUParticles3D, error) {
	for len(r.particleExtBuffers) <= slot {
		r.particleExtBuffers = append(r.particleExtBuffers, particleExtGPU{})
	}
	stride := uint64(particles.ParticleInstanceStride)
	switch {
	case flipbook && hdr:
		stride = uint64(particles.ParticleFlipbookHDRInstanceStride)
	case flipbook:
		stride = uint64(particles.ParticleFlipbookInstanceStride)
	case hdr:
		stride = uint64(particles.ParticleHDRInstanceStride)
	}
	if limit := r.dev.Limits().MaxBufferSize; limit > 0 && maxParticles > 0 && uint64(maxParticles) > limit/stride {
		return nil, fmt.Errorf("maxParticles %d (%d bytes) exceeds device buffer size limit %d", maxParticles, uint64(maxParticles)*stride, limit)
	}
	cur := &r.particleExtBuffers[slot]
	if cur.gpu != nil && cur.gpu.Valid() && cur.flipbook == flipbook && cur.hdr == hdr {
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
		HDR:      hdr,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	cur.gpu = buf
	cur.flipbook = flipbook
	cur.hdr = hdr
	return buf, nil
}

func (r *Renderer) ensureExternalTrailBuffer(slot int) (*particles.GPUParticleTrails3D, error) {
	for len(r.particleExtBuffers) <= slot {
		r.particleExtBuffers = append(r.particleExtBuffers, particleExtGPU{})
	}
	cur := &r.particleExtBuffers[slot]
	if cur.trailGPU != nil && cur.trailGPU.Valid() {
		return cur.trailGPU, nil
	}
	if cur.trailGPU != nil {
		_ = cur.trailGPU.Close()
		cur.trailGPU = nil
	}
	tb, err := particles.NewGPUParticleTrails3D(nil, r.dev, particles.GPUParticleTrails3DOptions{
		Label:    fmt.Sprintf("%s.particles3d.ext.trail.%d", r.label, slot),
		Capacity: 512,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	cur.trailGPU = tb
	return tb, nil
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

func (r *Renderer) ensureParticleLightBinding() (*gpu.BindGroupLayout, *gpu.BindGroup, error) {
	if r.particleLightLayout != nil && r.particleLightGroup != nil {
		return r.particleLightLayout, r.particleLightGroup, nil
	}
	if r.clustered == nil || r.clustered.RigBuffer() == nil {
		return nil, nil, nil
	}
	if r.particleLightLayout == nil {
		layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label:    r.label + ".particles3d.lights.layout",
			Retained: r.opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:    0,
				Visibility: gpu.StageFragment,
				Type:       gpu.BindingUniform,
			}},
		})
		if err != nil {
			return nil, nil, fmt.Errorf("scenemodel: particles3d light layout: %w", err)
		}
		r.particleLightLayout = layout
	}
	if r.particleLightGroup == nil {
		bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:  r.label + ".particles3d.lights",
			Layout: r.particleLightLayout,
			Entries: []gpu.BindGroupEntry{{
				Binding: 0,
				Buffer:  r.clustered.RigBuffer(),
				Size:    render3d.LightUniformSize,
			}},
		})
		if err != nil {
			return nil, nil, fmt.Errorf("scenemodel: particles3d light bind group: %w", err)
		}
		r.particleLightGroup = bg
	}
	return r.particleLightLayout, r.particleLightGroup, nil
}

func (r *Renderer) ensureParticlePipeline(blend particles.ParticleBlendMode, textured, flipbook, hdr, depthWrite bool, alphaCutoff float32) (*gpu.Pipeline, error) {
	if r.particlePipes == nil {
		r.particlePipes = make(map[particlePipeKey]*gpu.Pipeline)
	}
	if !(alphaCutoff > 0) || math.IsInf(float64(alphaCutoff), 0) {
		alphaCutoff = 0
	}
	colorFmt := r.colorFormatFor(r.shading)
	sampleCount := r.sampleCountFor(r.shading)
	key := particlePipeKey{
		blend:       blend,
		textured:    textured,
		flipbook:    flipbook,
		hdr:         hdr,
		depthWrite:  depthWrite,
		alphaCutoff: alphaCutoff,
		colorFormat: colorFmt,
		sampleCount: sampleCount,
		linear:      r.opts.LinearOutput && r.shading == ShadingLit,
	}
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
	if hdr {
		label += ".hdr"
	}
	if depthWrite {
		label += ".dw"
	}
	if alphaCutoff > 0 {
		label += ".clip"
	}
	pipe, err := particles.NewParticlePipeline(nil, r.dev, particles.ParticlePipelineOptions{
		Label:         label,
		CameraLayout:  r.cam.Layout(),
		TextureLayout: texLayout,
		ColorFormat:   colorFmt,
		DepthFormat:   depthFmt,
		DepthWrite:    depthWrite,
		Blend:         blend,
		AlphaCutoff:   alphaCutoff,
		HDR:           hdr,
		LinearOutput:  key.linear,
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

func (r *Renderer) ensureParticleMeshPipeline(blend particles.ParticleBlendMode, textured, unlit bool) (*gpu.Pipeline, error) {
	if r.particleMeshPipes == nil {
		r.particleMeshPipes = make(map[particleMeshPipeKey]*gpu.Pipeline)
	}
	colorFmt := r.colorFormatFor(r.shading)
	sampleCount := r.sampleCountFor(r.shading)
	var lightLayout *gpu.BindGroupLayout
	if !unlit {
		var err error
		lightLayout, _, err = r.ensureParticleLightBinding()
		if err != nil {
			return nil, err
		}
		if lightLayout == nil {
			unlit = true
		}
	}
	key := particleMeshPipeKey{blend: blend, textured: textured, unlit: unlit, colorFormat: colorFmt, sampleCount: sampleCount}
	if p, ok := r.particleMeshPipes[key]; ok && p != nil {
		return p, nil
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	var texLayout *gpu.BindGroupLayout
	if textured {
		texLayout = r.texLayout
	}
	label := fmt.Sprintf("%s.particles3d.mesh.%s", r.label, blend)
	if unlit {
		label += ".unlit"
	} else {
		label += ".lit"
	}
	if textured {
		label += ".textured"
	}
	pipe, err := particles.NewMeshParticlePipeline(nil, r.dev, particles.MeshParticlePipelineOptions{
		Label:         label,
		CameraLayout:  r.cam.Layout(),
		LightLayout:   lightLayout,
		TextureLayout: texLayout,
		Unlit:         unlit,
		ColorFormat:   colorFmt,
		DepthFormat:   depthFmt,
		DepthWrite:    false,
		CullMode:      gpu.CullBack,
		Blend:         blend,
		SampleCount:   sampleCount,
		Retained:      r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: particles3d mesh pipeline (%s): %w", blend, err)
	}
	r.particleMeshPipes[key] = pipe
	return pipe, nil
}

func (r *Renderer) ensureParticleTrailPipeline(blend particles.ParticleBlendMode) (*gpu.Pipeline, error) {
	if r.particleTrailPipes == nil {
		r.particleTrailPipes = make(map[particleTrailPipeKey]*gpu.Pipeline)
	}
	colorFmt := r.colorFormatFor(r.shading)
	sampleCount := r.sampleCountFor(r.shading)
	key := particleTrailPipeKey{blend: blend, colorFormat: colorFmt, sampleCount: sampleCount}
	if p, ok := r.particleTrailPipes[key]; ok && p != nil {
		return p, nil
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	pipe, err := particles.NewTrail3DPipeline(nil, r.dev, particles.Trail3DPipelineOptions{
		Label:        fmt.Sprintf("%s.particles3d.trail.%s", r.label, blend),
		CameraLayout: r.cam.Layout(),
		ColorFormat:  colorFmt,
		DepthFormat:  depthFmt,
		DepthWrite:   false,
		Blend:        blend,
		SampleCount:  sampleCount,
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: particles3d trail pipeline (%s): %w", blend, err)
	}
	r.particleTrailPipes[key] = pipe
	return pipe, nil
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
			if pe.effect != nil {
				pe.effect.applyTransform()
			} else {
				em.applyTransform()
			}
			visible := em.testVisibility(frustum)
			if em.Offscreen != "pause" {
				em.offscreen = false
			} else if visible {
				em.offscreen = false
			}
			n := em.Emitter.TotalCount()
			if !visible {
				continue
			}
			depth := em.Emitter.Position.Sub(camPos).Dot(camFwd)
			if n > 0 {
				r.plan.Stats.Particles += n
				if writeGPU {
					em.Emitter.SortParticles(camPos, camFwd)
				}
				if em.HasQuadPass {
					opaque := em.Emitter.IsOpaqueStage()
					if writeGPU {
						flipbook := em.Emitter.Flipbook.Active()
						hdr := em.Emitter.HasHDRIntensity()
						depthWrite := em.Emitter.EffectiveDepthWrite()
						textured := pe.texGroup != nil || flipbook
						if pe.gpu == nil || pe.flipbook != flipbook || pe.hdr != hdr {
							capWant := initialParticleBufferCap(em.Emitter.MaxParticles, n)
							next, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
								Label:    fmt.Sprintf("%s.particles3d.%d.%d", r.label, hSlot, i),
								Capacity: capWant,
								Flipbook: flipbook,
								HDR:      hdr,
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
							pe.hdr = hdr
						}
						pipe, err := r.ensureParticlePipeline(em.Emitter.Blend, textured, flipbook, hdr, depthWrite, em.Emitter.AlphaCutoff)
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
						if err := r.uploadOwnParticles(pe.gpu, em.Emitter, flipbook, hdr, camRight, camUp); err != nil {
							return fmt.Errorf("scenemodel: object %q particles3d upload: %w", em.Object, err)
						}
						if cnt := int(pe.gpu.Count()); cnt > 0 {
							r.particleSceneDraws = append(r.particleSceneDraws, particleDraw{
								kind:         particleDrawQuad,
								gpu:          pe.gpu,
								pipe:         pipe,
								texGroup:     texGroup,
								name:         em.Object,
								blend:        em.Emitter.Blend,
								flipbook:     flipbook,
								depthWrite:   depthWrite,
								opaque:       opaque,
								sortPriority: em.Emitter.SortPriority,
								count:        cnt,
								triangles:    2 * uint64(cnt),
								vertices:     4 * uint64(cnt),
								depth:        depth,
							})
						}
						if len(em.Emitter.Children()) > 0 {
							r.particleSceneDraws, err = r.appendSubEmitterDraws(r.particleSceneDraws, &pe.subs, em.Emitter, pe.texGroup, fmt.Sprintf("%s.particles3d.%d.%d", r.label, hSlot, i), em.Object, depth, fmt.Sprintf("scenemodel: object %q particles3d", em.Object), camRight, camUp)
							if err != nil {
								return err
							}
						}
					}
					addQuadDrawStats(&r.plan.Stats, em.Emitter)
				}

				for pi := range pe.meshPasses {
					mp := &pe.meshPasses[pi]
					if len(mp.meshes) == 0 {
						continue
					}
					unlit := mp.unlit || r.shading == ShadingUnlit
					var pipe *gpu.Pipeline
					var lightGroup *gpu.BindGroup
					if writeGPU {
						var err error
						pipe, err = r.ensureParticleMeshPipeline(em.Emitter.Blend, mp.texGroup != nil, unlit)
						if err != nil {
							return err
						}
						if !unlit {
							_, lightGroup, err = r.ensureParticleLightBinding()
							if err != nil {
								return err
							}
						}
					}
					if len(mp.meshes) == 1 {
						gm := mp.meshes[0]
						tris := gm.TriangleCount() * uint64(n)
						verts := gm.VertexCount() * uint64(n)
						if writeGPU {
							if err := gm.Upload(em.Emitter); err != nil {
								return fmt.Errorf("scenemodel: object %q particles3d mesh upload: %w", em.Object, err)
							}
							if cnt := int(gm.Count()); cnt > 0 {
								r.particleSceneDraws = append(r.particleSceneDraws, particleDraw{
									kind:       particleDrawMesh,
									meshGPU:    gm,
									pipe:       pipe,
									lightGroup: lightGroup,
									texGroup:   mp.texGroup,
									name:       em.Object,
									blend:      em.Emitter.Blend,
									count:      cnt,
									triangles:  gm.TriangleCount() * uint64(cnt),
									vertices:   gm.VertexCount() * uint64(cnt),
									depth:      depth,
								})
							}
						}
						r.plan.Stats.TransparentDraws++
						r.plan.Stats.TotalDrawCalls++
						r.plan.Stats.Triangles += tris
						r.plan.Stats.Vertices += verts
					} else {
						for vi := range mp.scratch {
							mp.scratch[vi] = mp.scratch[vi][:0]
						}
						mp.scratch = em.Emitter.AppendMeshInstancesByVariant(mp.scratch, mp.pass)
						for vi, gm := range mp.meshes {
							if vi >= len(mp.scratch) {
								break
							}
							data := mp.scratch[vi]
							cnt := len(data) / particles.ParticleMeshInstanceStride
							if cnt == 0 {
								if writeGPU {
									_ = gm.UploadBytes(nil)
								}
								continue
							}
							tris := gm.TriangleCount() * uint64(cnt)
							verts := gm.VertexCount() * uint64(cnt)
							if writeGPU {
								if err := gm.UploadBytes(data); err != nil {
									return fmt.Errorf("scenemodel: object %q particles3d mesh variant %d upload: %w", em.Object, vi, err)
								}
								r.particleSceneDraws = append(r.particleSceneDraws, particleDraw{
									kind:       particleDrawMesh,
									meshGPU:    gm,
									pipe:       pipe,
									lightGroup: lightGroup,
									texGroup:   mp.texGroup,
									name:       em.Object,
									blend:      em.Emitter.Blend,
									count:      cnt,
									triangles:  tris,
									vertices:   verts,
									depth:      depth,
								})
							}
							r.plan.Stats.TransparentDraws++
							r.plan.Stats.TotalDrawCalls++
							r.plan.Stats.Triangles += tris
							r.plan.Stats.Vertices += verts
						}
					}
				}
			}

			if em.Emitter.Trail != nil || pe.trailGPU != nil {
				if writeGPU {
					if pe.trailGPU == nil {
						tg, err := particles.NewGPUParticleTrails3D(nil, r.dev, particles.GPUParticleTrails3DOptions{
							Label:    fmt.Sprintf("%s.particles3d.trail.%d.%d", r.label, hSlot, i),
							Capacity: 512,
							Retained: r.opts.Retained,
						})
						if err != nil {
							return fmt.Errorf("scenemodel: object %q particles3d trail buffer: %w", em.Object, err)
						}
						pe.trailGPU = tg
					}
					if err := pe.trailGPU.Upload(em.Emitter, camPos, camRight, camUp); err != nil {
						return fmt.Errorf("scenemodel: object %q particles3d trail upload: %w", em.Object, err)
					}
					if verts := int(pe.trailGPU.VertexCount()); verts > 0 {
						pipe, err := r.ensureParticleTrailPipeline(em.Emitter.Blend)
						if err != nil {
							return err
						}
						tris := uint64(verts) / 3
						r.particleSceneDraws = append(r.particleSceneDraws, particleDraw{
							kind:         particleDrawTrail,
							trailGPU:     pe.trailGPU,
							pipe:         pipe,
							name:         em.Object + ".trail",
							blend:        em.Emitter.Blend,
							sortPriority: em.Emitter.SortPriority,
							count:        1,
							triangles:    tris,
							vertices:     uint64(verts),
							depth:        depth,
						})
						r.plan.Stats.TransparentDraws++
						r.plan.Stats.TotalDrawCalls++
						r.plan.Stats.Triangles += tris
						r.plan.Stats.Vertices += uint64(verts)
					}
				} else {
					raw := em.Emitter.AppendTrailVertices(nil, camPos, camRight, camUp)
					if verts := len(raw) / particles.Trail3DVertexStride; verts > 0 {
						r.plan.Stats.TransparentDraws++
						r.plan.Stats.TotalDrawCalls++
						r.plan.Stats.Triangles += uint64(verts) / 3
						r.plan.Stats.Vertices += uint64(verts)
					}
				}
			}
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
		opaque := sp.emitter.IsOpaqueStage()
		if writeGPU {
			sp.emitter.SortParticles(camPos, camFwd)
			flipbook := sp.emitter.Flipbook.Active()
			hdr := sp.emitter.HasHDRIntensity()
			depthWrite := sp.emitter.EffectiveDepthWrite()
			textured := (sp.def != nil && sp.def.texGroup != nil) || flipbook
			if sp.gpu == nil || !sp.gpu.Valid() || sp.flipbook != flipbook || sp.hdr != hdr {
				capWant := initialParticleBufferCap(sp.emitter.MaxParticles, n)
				next, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
					Label:    fmt.Sprintf("%s.particles3d.spawn.%d", r.label, sp.slot),
					Capacity: capWant,
					Flipbook: flipbook,
					HDR:      hdr,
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
				sp.hdr = hdr
			}
			pipe, err := r.ensureParticlePipeline(sp.emitter.Blend, textured, flipbook, hdr, depthWrite, sp.emitter.AlphaCutoff)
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
			if err := r.uploadOwnParticles(sp.gpu, sp.emitter, flipbook, hdr, camRight, camUp); err != nil {
				return fmt.Errorf("scenemodel: spawned particles3d upload: %w", err)
			}
			depth := sp.emitter.Position.Sub(camPos).Dot(camFwd)
			name := "spawned_particles3d"
			if sp.def != nil && sp.def.ref != "" {
				name = sp.def.ref
			}
			if cnt := int(sp.gpu.Count()); cnt > 0 {
				r.particleSceneDraws = append(r.particleSceneDraws, particleDraw{
					gpu:          sp.gpu,
					pipe:         pipe,
					texGroup:     texGroup,
					name:         name,
					blend:        sp.emitter.Blend,
					flipbook:     flipbook,
					depthWrite:   depthWrite,
					opaque:       opaque,
					sortPriority: sp.emitter.SortPriority,
					count:        cnt,
					depth:        depth,
				})
			}
			if len(sp.emitter.Children()) > 0 {
				var defTex *gpu.BindGroup
				if sp.def != nil {
					defTex = sp.def.texGroup
				}
				r.particleSceneDraws, err = r.appendSubEmitterDraws(r.particleSceneDraws, &sp.subs, sp.emitter, defTex, fmt.Sprintf("%s.particles3d.spawn.%d", r.label, sp.slot), name, depth, "scenemodel: spawned particles3d", camRight, camUp)
				if err != nil {
					return err
				}
			}
		}
		r.plan.Stats.Particles += n
		addQuadDrawStats(&r.plan.Stats, sp.emitter)
	}

	extStats, err := r.prepareExternalParticles(camPos, camRight, camUp, writeGPU, frustum, true)
	if err != nil {
		return err
	}
	r.plan.Stats = r.plan.Stats.Add(extStats)
	return nil
}

func emitterDrawsQuadPass(e *particles.Emitter3D) bool {
	if len(e.DrawPasses) == 0 {
		return true
	}
	for _, dp := range e.DrawPasses {
		if dp.Kind == particles.DrawPass3DQuad {
			return true
		}
	}
	return false
}

func (r *Renderer) prepareExternalParticles(camPos, camRight, camUp math3d.Vec3, writeGPU bool, frustum math3d.Frustum, hasFrustum bool) (render3d.RenderStats, error) {
	var stats render3d.RenderStats
	if !writeGPU {
		for _, e := range r.particleEmitters {
			if e == nil {
				continue
			}
			if hasFrustum {
				if bounds, ok := e.Bounds(); ok && !frustum.IntersectsAABB(bounds) {
					continue
				}
			}
			n := e.TotalCount()
			if n > 0 {
				stats.Particles += n
				if emitterDrawsQuadPass(e) {
					addQuadDrawStats(&stats, e)
				}
			}
			if e.Trail != nil {
				raw := e.AppendTrailVertices(nil, camPos, camRight, camUp)
				if verts := len(raw) / particles.Trail3DVertexStride; verts > 0 {
					stats.TransparentDraws++
					stats.TotalDrawCalls++
					stats.Triangles += uint64(verts) / 3
					stats.Vertices += uint64(verts)
				}
			}
		}
		return stats, nil
	}

	r.particleDraws = append(r.particleDraws[:0], r.particleSceneDraws...)
	for i, e := range r.particleEmitters {
		if e == nil {
			continue
		}
		if hasFrustum {
			if bounds, ok := e.Bounds(); ok && !frustum.IntersectsAABB(bounds) {
				continue
			}
		}
		depth := e.Position.Sub(r.particleCamPos).Dot(r.particleCamFwd)
		n := e.TotalCount()
		if n == 0 {
			if i < len(r.particleExtBuffers) && r.particleExtBuffers[i].gpu.Valid() {
				_ = r.particleExtBuffers[i].gpu.Upload(nil, r.particleCamRight, r.particleCamUp)
			}
		} else {
			stats.Particles += n
			if emitterDrawsQuadPass(e) {
				opaque := e.IsOpaqueStage()
				addQuadDrawStats(&stats, e)

				e.SortParticles(r.particleCamPos, r.particleCamFwd)
				flipbook := e.Flipbook.Active()
				hdr := e.HasHDRIntensity()
				depthWrite := e.EffectiveDepthWrite()
				pipe, err := r.ensureParticlePipeline(e.Blend, flipbook, flipbook, hdr, depthWrite, e.AlphaCutoff)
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
				buf, err := r.ensureExternalParticleBuffer(i, initialParticleBufferCap(e.MaxParticles, n), e.MaxParticles, flipbook, hdr)
				if err != nil {
					return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d buffer: %w", err)
				}
				if err := r.uploadOwnParticles(buf, e, flipbook, hdr, r.particleCamRight, r.particleCamUp); err != nil {
					return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d upload: %w", err)
				}
				if cnt := int(buf.Count()); cnt > 0 {
					r.particleDraws = append(r.particleDraws, particleDraw{
						kind:         particleDrawQuad,
						gpu:          buf,
						pipe:         pipe,
						texGroup:     texGroup,
						name:         fmt.Sprintf("particles3d[%d]", i),
						blend:        e.Blend,
						flipbook:     flipbook,
						depthWrite:   depthWrite,
						opaque:       opaque,
						sortPriority: e.SortPriority,
						count:        cnt,
						triangles:    2 * uint64(cnt),
						vertices:     4 * uint64(cnt),
						depth:        depth,
					})
				}
				if len(e.Children()) > 0 {
					r.particleDraws, err = r.appendSubEmitterDraws(r.particleDraws, &r.particleExtBuffers[i].subs, e, nil, fmt.Sprintf("%s.particles3d.ext.%d", r.label, i), fmt.Sprintf("particles3d[%d]", i), depth, "scenemodel: particles3d", r.particleCamRight, r.particleCamUp)
					if err != nil {
						return render3d.RenderStats{}, err
					}
				}
			}
		}

		if e.Trail != nil || (i < len(r.particleExtBuffers) && r.particleExtBuffers[i].trailGPU != nil) {
			tb, err := r.ensureExternalTrailBuffer(i)
			if err != nil {
				return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d trail buffer: %w", err)
			}
			if err := tb.Upload(e, r.particleCamPos, r.particleCamRight, r.particleCamUp); err != nil {
				return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d trail upload: %w", err)
			}
			if verts := int(tb.VertexCount()); verts > 0 {
				pipe, err := r.ensureParticleTrailPipeline(e.Blend)
				if err != nil {
					return render3d.RenderStats{}, err
				}
				tris := uint64(verts) / 3
				stats.TransparentDraws++
				stats.TotalDrawCalls++
				stats.Triangles += tris
				stats.Vertices += uint64(verts)
				r.particleDraws = append(r.particleDraws, particleDraw{
					kind:         particleDrawTrail,
					trailGPU:     tb,
					pipe:         pipe,
					name:         fmt.Sprintf("particles3d[%d].trail", i),
					blend:        e.Blend,
					sortPriority: e.SortPriority,
					count:        1,
					triangles:    tris,
					vertices:     uint64(verts),
					depth:        depth,
				})
			}
		}
	}
	for i := len(r.particleEmitters); i < len(r.particleExtBuffers); i++ {
		if r.particleExtBuffers[i].gpu.Valid() {
			_ = r.particleExtBuffers[i].gpu.Upload(nil, math3d.Vec3{}, math3d.Vec3{})
		}
		if r.particleExtBuffers[i].trailGPU.Valid() {
			_ = r.particleExtBuffers[i].trailGPU.Upload(nil, math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{})
		}
	}
	if len(r.particleDraws) > 1 {
		slices.SortStableFunc(r.particleDraws, func(a, b particleDraw) int {
			if c := cmp.Compare(a.sortPriority, b.sortPriority); c != 0 {
				return c
			}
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
	if _, err := r.prepareExternalParticles(r.particleCamPos, r.particleCamRight, r.particleCamUp, true, r.particleFrustum, r.hasParticleFrustum); err != nil {
		r.particlesDirty = false
		return err
	}
	return nil
}

func (r *Renderer) hasParticlesStage(opaque bool) bool {
	if r == nil || r.closed || r.shading.auxiliary() {
		return false
	}
	for i := range r.particleDraws {
		if r.particleDraws[i].opaque == opaque {
			return true
		}
	}
	if r.particlesDirty && r.hasParticleCam {
		for _, e := range r.particleEmitters {
			if e == nil {
				continue
			}
			if !opaque && e.Trail != nil {
				return true
			}
			if e.TotalCount() > 0 && emitterDrawsQuadPass(e) && particleTreeHasStage(e, opaque) {
				return true
			}
		}
	}
	return false
}

// particleTreeHasStage reports whether e or one of its child sub-emitters has live particles whose quad draw belongs to the opaque or the transparent stage, walking the hierarchy the way prepareExternalParticles and appendSubEmitterDraws draw it: each emitter draws in its own stage, so an opaque child of a transparent root draws in the opaque stage.
func particleTreeHasStage(e *particles.Emitter3D, opaque bool) bool {
	if e.Count() > 0 && e.IsOpaqueStage() == opaque {
		return true
	}
	for _, ch := range e.Children() {
		if ch != nil && particleTreeHasStage(ch, opaque) {
			return true
		}
	}
	return false
}

func (r *Renderer) hasOpaqueParticles() bool {
	return r.hasParticlesStage(true)
}

func (r *Renderer) hasParticles() bool {
	return r.hasParticlesStage(false)
}

func (r *Renderer) drawParticlesOpaque(pass *gpu.RenderPass) {
	r.drawParticlesStage(pass, true)
}

func (r *Renderer) drawParticles(pass *gpu.RenderPass) {
	r.drawParticlesStage(pass, false)
}

func (r *Renderer) drawParticlesStage(pass *gpu.RenderPass, opaque bool) {
	if r == nil || pass == nil || r.cam == nil || r.closed || r.shading.auxiliary() {
		return
	}
	r.syncDirtyParticles()
	if len(r.particleDraws) == 0 {
		return
	}
	fc := r.activeCapture()
	pushed := false
	var lastPipe *gpu.Pipeline
	var lastGroup1 *gpu.BindGroup
	var lastGroup2 *gpu.BindGroup
	for i := range r.particleDraws {
		d := &r.particleDraws[i]
		if d.opaque != opaque || d.pipe == nil || d.count == 0 {
			continue
		}
		switch d.kind {
		case particleDrawQuad:
			if !d.gpu.Valid() {
				continue
			}
		case particleDrawMesh:
			if !d.meshGPU.Valid() {
				continue
			}
		case particleDrawTrail:
			if !d.trailGPU.Valid() {
				continue
			}
		}
		if fc != nil {
			meshName := "billboard_quad"
			shaderName := "particles3d"
			pipeKey := particlePipelineKeyName(d.blend, d.flipbook)
			switch d.kind {
			case particleDrawMesh:
				meshName = "particle_mesh"
				shaderName = "particles3d.mesh"
				pipeKey = "particles3d.mesh." + d.blend.String()
			case particleDrawTrail:
				meshName = "particle_trail"
				shaderName = "particles3d.trail"
				pipeKey = "particles3d.trail." + d.blend.String()
			}
			depthState := "less_equal/read"
			if d.depthWrite {
				depthState = "less_equal/write"
			}
			if !fc.RecordDraw(render3d.CapturedDraw{
				ObjectName:    d.name,
				Mesh:          meshName,
				Material:      "particles3d",
				Shader:        shaderName,
				PipelineKey:   pipeKey,
				BlendState:    d.blend.String(),
				DepthState:    depthState,
				InstanceCount: d.count,
				Triangles:     d.triangles,
				Vertices:      d.vertices,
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
			lastGroup1 = nil
			lastGroup2 = nil
		}
		switch d.kind {
		case particleDrawQuad:
			if d.texGroup != nil && d.texGroup != lastGroup1 {
				pass.SetBindGroup(1, d.texGroup)
				lastGroup1 = d.texGroup
			}
			d.gpu.Draw(pass)
		case particleDrawMesh:
			if d.lightGroup != nil {
				if d.lightGroup != lastGroup1 {
					pass.SetBindGroup(1, d.lightGroup)
					lastGroup1 = d.lightGroup
				}
				if d.texGroup != nil && d.texGroup != lastGroup2 {
					pass.SetBindGroup(2, d.texGroup)
					lastGroup2 = d.texGroup
				}
			} else if d.texGroup != nil && d.texGroup != lastGroup1 {
				pass.SetBindGroup(1, d.texGroup)
				lastGroup1 = d.texGroup
			}
			d.meshGPU.Draw(pass)
		case particleDrawTrail:
			d.trailGPU.Draw(pass)
		}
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
	initCfg := particles.CPUConfig3D(def.cfg)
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

// uploadOwnParticles packs e's own live particles, without its child sub-emitters, in the layout buf was created for and uploads them to buf.
func (r *Renderer) uploadOwnParticles(buf *particles.GPUParticles3D, e *particles.Emitter3D, flipbook, hdr bool, camRight, camUp math3d.Vec3) error {
	switch {
	case flipbook && hdr:
		r.particleScratch = e.AppendOwnFlipbookHDRInstances(r.particleScratch[:0], camRight, camUp)
	case flipbook:
		r.particleScratch = e.AppendOwnFlipbookInstances(r.particleScratch[:0], camRight, camUp)
	case hdr:
		r.particleScratch = e.AppendOwnHDRInstances(r.particleScratch[:0], camRight, camUp)
	default:
		r.particleScratch = e.AppendOwnInstances(r.particleScratch[:0], camRight, camUp)
	}
	return buf.UploadBytes(r.particleScratch)
}

// appendParticleChildren appends e's child sub-emitters, depth first with each emitter before its own children, to dst.
func appendParticleChildren(dst []*particles.Emitter3D, e *particles.Emitter3D) []*particles.Emitter3D {
	for _, ch := range e.Children() {
		if ch != nil {
			dst = append(dst, ch)
			dst = appendParticleChildren(dst, ch)
		}
	}
	return dst
}

// appendSubEmitterDraws uploads each child sub-emitter of root that has live particles into its own instance buffer in subs and appends one quad draw for it to dst, with that child's blend, flipbook and HDR layout, depth state and alpha cutoff, so a child never draws with its parent's material. The draws take root's camera depth and sort priority and follow root's draw, so the stable back-to-front sort keeps a hierarchy together. label names the buffers, name the draws, and errPrefix starts the errors.
func (r *Renderer) appendSubEmitterDraws(dst []particleDraw, subs *[]particleNodeGPU, root *particles.Emitter3D, texGroup *gpu.BindGroup, label, name string, depth float32, errPrefix string, camRight, camUp math3d.Vec3) ([]particleDraw, error) {
	r.particleTree = appendParticleChildren(r.particleTree[:0], root)
	defer clear(r.particleTree)
	for k, ch := range r.particleTree {
		n := ch.Count()
		if n == 0 {
			continue
		}
		for len(*subs) <= k {
			*subs = append(*subs, particleNodeGPU{})
		}
		node := &(*subs)[k]
		flipbook := ch.Flipbook.Active()
		hdr := ch.HasHDRIntensity()
		if !node.gpu.Valid() || node.flipbook != flipbook || node.hdr != hdr {
			if node.gpu != nil {
				_ = node.gpu.Close()
				node.gpu = nil
			}
			buf, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
				Label:    fmt.Sprintf("%s.sub%d", label, k+1),
				Capacity: initialParticleBufferCap(ch.MaxParticles, n),
				Flipbook: flipbook,
				HDR:      hdr,
				Retained: r.opts.Retained,
			})
			if err != nil {
				return dst, fmt.Errorf("%s GPU buffer: %w", errPrefix, err)
			}
			node.gpu = buf
			node.flipbook = flipbook
			node.hdr = hdr
			node.name = fmt.Sprintf("%s.sub%d", name, k+1)
		}
		depthWrite := ch.EffectiveDepthWrite()
		textured := texGroup != nil || flipbook
		pipe, err := r.ensureParticlePipeline(ch.Blend, textured, flipbook, hdr, depthWrite, ch.AlphaCutoff)
		if err != nil {
			return dst, err
		}
		group := texGroup
		if textured && group == nil {
			if group, err = r.ensureParticleWhiteGroup(); err != nil {
				return dst, err
			}
		}
		if err := r.uploadOwnParticles(node.gpu, ch, flipbook, hdr, camRight, camUp); err != nil {
			return dst, fmt.Errorf("%s upload: %w", errPrefix, err)
		}
		if cnt := int(node.gpu.Count()); cnt > 0 {
			dst = append(dst, particleDraw{
				kind:         particleDrawQuad,
				gpu:          node.gpu,
				pipe:         pipe,
				texGroup:     group,
				name:         node.name,
				blend:        ch.Blend,
				flipbook:     flipbook,
				depthWrite:   depthWrite,
				opaque:       ch.IsOpaqueStage(),
				sortPriority: root.SortPriority,
				count:        cnt,
				triangles:    2 * uint64(cnt),
				vertices:     4 * uint64(cnt),
				depth:        depth,
			})
		}
	}
	return dst, nil
}

// addQuadDrawStats adds one quad draw for e and for each of its child sub-emitters that has live particles, as the quad pass records them.
func addQuadDrawStats(stats *render3d.RenderStats, e *particles.Emitter3D) {
	if n := e.Count(); n > 0 {
		if e.IsOpaqueStage() {
			stats.OpaqueDraws++
		} else {
			stats.TransparentDraws++
		}
		stats.TotalDrawCalls++
		stats.Triangles += 2 * uint64(n)
		stats.Vertices += 4 * uint64(n)
	}
	for _, ch := range e.Children() {
		if ch != nil {
			addQuadDrawStats(stats, ch)
		}
	}
}

// closeParticleNodes closes the instance buffers of nodes, returning the joined errors.
func closeParticleNodes(nodes []particleNodeGPU) error {
	var err error
	for i := range nodes {
		if nodes[i].gpu != nil {
			err = errors.Join(err, nodes[i].gpu.Close())
			nodes[i].gpu = nil
		}
	}
	return err
}

// particlePipelineKeyName names the pipeline of a quad particle draw in frame captures: particles3d.<blend>, with a .flipbook suffix for the flipbook instance layout.
func particlePipelineKeyName(blend particles.ParticleBlendMode, flipbook bool) string {
	if flipbook {
		return "particles3d." + blend.String() + ".flipbook"
	}
	return "particles3d." + blend.String()
}
