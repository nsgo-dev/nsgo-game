package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/game/pkg/particles"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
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

type particleDraw struct {
	gpu      *particles.GPUParticles3D
	pipe     *gpu.Pipeline
	texGroup *gpu.BindGroup
	count    int
	depth    float32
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
		capWant := em.Emitter.MaxParticles
		if capWant <= 0 {
			capWant = 256
		}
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
			gt, err := r.uploadTextureSync(fmt.Sprintf("%s.particles3d.%d.%d.tex", r.label, slot, i), em.Texture, true)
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
	r.particleDraws = nil
	return err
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

func (r *Renderer) prepareParticles(cam *scene3d.Camera, writeGPU bool) error {
	r.particleDraws = r.particleDraws[:0]
	layerMask := render3d.EffectiveLightMask(r.queue.LayerMask)
	camPos := cam.Pos
	camFwd := cam.Forward()
	camRight := cam.Right()
	camUp := cam.Up()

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
			}
			em.applyTransform()
			n := em.Emitter.TotalCount()
			if n == 0 {
				continue
			}
			if em.Emitter.Blend != particles.BlendAdditive {
				em.Emitter.SortByDepth(camPos, camFwd)
			}
			if writeGPU {
				flipbook := em.Emitter.Flipbook.Active()
				textured := pe.texGroup != nil || flipbook
				if pe.gpu == nil || pe.flipbook != flipbook {
					capWant := max(em.Emitter.MaxParticles, n)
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
					r.particleDraws = append(r.particleDraws, particleDraw{
						gpu:      pe.gpu,
						pipe:     pipe,
						texGroup: texGroup,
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
	if len(r.particleDraws) > 1 {
		slices.SortStableFunc(r.particleDraws, func(a, b particleDraw) int {
			return cmp.Compare(b.depth, a.depth)
		})
	}
	return nil
}

func (r *Renderer) hasParticles() bool {
	return len(r.particleDraws) > 0
}

func (r *Renderer) drawParticles(pass *gpu.RenderPass) {
	if len(r.particleDraws) == 0 {
		return
	}
	var lastPipe *gpu.Pipeline
	var lastTex *gpu.BindGroup
	for i := range r.particleDraws {
		d := &r.particleDraws[i]
		if !d.gpu.Valid() || d.pipe == nil || d.count == 0 {
			continue
		}
		if d.pipe != lastPipe {
			pass.SetPipeline(d.pipe)
			pass.SetBindGroup(0, r.cam.BindGroup())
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
