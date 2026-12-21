package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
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
	r.particlesDirty = false
	r.particleSyncErr = nil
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

func (r *Renderer) prepareParticles(cam *scene3d.Camera, layerMask uint32, writeGPU bool) error {
	camPos := cam.Pos
	camFwd := cam.Forward()
	camRight := cam.Right()
	camUp := cam.Up()
	if writeGPU {
		r.particleCamPos = camPos
		r.particleCamFwd = camFwd
		r.particleCamRight = camRight
		r.particleCamUp = camUp
		r.hasParticleCam = true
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
			n := em.Emitter.TotalCount()
			if n == 0 {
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

	extStats, err := r.prepareExternalParticles(writeGPU)
	if err != nil {
		return err
	}
	r.plan.Stats = r.plan.Stats.Add(extStats)
	return nil
}

func (r *Renderer) prepareExternalParticles(writeGPU bool) (render3d.RenderStats, error) {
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
	if _, err := r.prepareExternalParticles(true); err != nil {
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
