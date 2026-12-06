package scenemodel

import (
	"errors"
	"fmt"
	"sort"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/particles"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const particleBlendCount = 3

type externalParticleDraw struct {
	index int
	depth float32
}

func particleBlendIndex(b particles.ParticleBlendMode) int {
	switch b {
	case particles.BlendAdditive:
		return 1
	case particles.BlendPremultiplied:
		return 2
	default:
		return 0
	}
}

// SetParticles3D sets the external 3D particle emitters drawn after transparent geometry during Draw, DrawTransparent, RecordScene and CaptureFrame. Passing no emitters clears the list; nil entries are ignored.
//
// Each emitter is uploaded into a renderer-owned particles.GPUParticles3D using the camera right and up axes from the last Prepare or PrepareScene call, drawn depth-tested without depth writes using the emitter's Blend mode, and released by Close.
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

func (r *Renderer) hasParticles3D() bool {
	if r == nil {
		return false
	}
	for _, e := range r.particleEmitters {
		if e != nil && e.TotalCount() > 0 {
			return true
		}
	}
	return false
}

func (r *Renderer) ensureParticlePipeline(blend particles.ParticleBlendMode) (*gpu.Pipeline, error) {
	idx := particleBlendIndex(blend)
	if r.particlePipes[idx] != nil {
		return r.particlePipes[idx], nil
	}
	colorFormat := r.opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = r.dev.SurfaceFormat()
	}
	depthFormat := r.opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	pipe, err := particles.NewParticlePipeline(nil, r.dev, particles.ParticlePipelineOptions{
		Label:        fmt.Sprintf("%s.particles3d.%s", r.label, blend.String()),
		CameraLayout: r.cam.Layout(),
		ColorFormat:  colorFormat,
		DepthFormat:  depthFormat,
		DepthWrite:   false,
		Blend:        blend,
		SampleCount:  r.opts.SampleCount,
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	r.particlePipes[idx] = pipe
	return pipe, nil
}

func (r *Renderer) ensureParticleBuffer(slot, capacity int) (*particles.GPUParticles3D, error) {
	for len(r.particleBuffers) <= slot {
		r.particleBuffers = append(r.particleBuffers, nil)
	}
	if buf := r.particleBuffers[slot]; buf != nil && buf.Valid() {
		return buf, nil
	}
	buf, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{
		Label:    fmt.Sprintf("%s.particles3d.%d", r.label, slot),
		Capacity: capacity,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	r.particleBuffers[slot] = buf
	return buf, nil
}

func (r *Renderer) prepareParticles3D(writeGPU bool) (render3d.RenderStats, error) {
	var stats render3d.RenderStats
	r.particleDrawOrder = r.particleDrawOrder[:0]
	for i, e := range r.particleEmitters {
		if e == nil {
			continue
		}
		n := e.TotalCount()
		stats.Particles += n
		if n > 0 {
			r.particleDrawOrder = append(r.particleDrawOrder, externalParticleDraw{
				index: i,
				depth: e.Position.Sub(r.particleCamPos).Dot(r.particleCamFwd),
			})
			stats.TransparentDraws++
			stats.TotalDrawCalls++
			stats.Triangles += 2 * uint64(n)
			stats.Vertices += 4 * uint64(n)
		}
		if !writeGPU {
			continue
		}
		if n == 0 {
			if i < len(r.particleBuffers) && r.particleBuffers[i] != nil {
				_ = r.particleBuffers[i].Upload(nil, r.particleCamRight, r.particleCamUp)
			}
			continue
		}
		if _, err := r.ensureParticlePipeline(e.Blend); err != nil {
			return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d pipeline: %w", err)
		}
		buf, err := r.ensureParticleBuffer(i, max(n, e.MaxParticles))
		if err != nil {
			return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d buffer: %w", err)
		}
		if e.Blend != particles.BlendAdditive {
			e.SortByDepth(r.particleCamPos, r.particleCamFwd)
		}
		if err := buf.Upload(e, r.particleCamRight, r.particleCamUp); err != nil {
			return render3d.RenderStats{}, fmt.Errorf("scenemodel: particles3d upload: %w", err)
		}
	}
	transparent := r.particleOrderScratch[:0]
	for _, draw := range r.particleDrawOrder {
		if r.particleEmitters[draw.index].Blend != particles.BlendAdditive {
			transparent = append(transparent, draw)
		}
	}
	sort.SliceStable(transparent, func(i, j int) bool {
		return transparent[i].depth > transparent[j].depth
	})
	transparentIndex := 0
	for i := range r.particleDrawOrder {
		if r.particleEmitters[r.particleDrawOrder[i].index].Blend != particles.BlendAdditive {
			r.particleDrawOrder[i] = transparent[transparentIndex]
			transparentIndex++
		}
	}
	r.particleOrderScratch = transparent
	if writeGPU {
		for i := len(r.particleEmitters); i < len(r.particleBuffers); i++ {
			if r.particleBuffers[i] != nil {
				_ = r.particleBuffers[i].Upload(nil, math3d.Vec3{}, math3d.Vec3{})
			}
		}
		r.particlesDirty = false
	}
	return stats, nil
}

func (r *Renderer) syncDirtyParticles3D() {
	if r != nil && !r.closed && r.particlesDirty && r.hasParticleCam {
		_, _ = r.prepareParticles3D(true)
	}
}

func (r *Renderer) drawParticles3D(pass *gpu.RenderPass) {
	if r == nil || pass == nil || r.cam == nil || len(r.particleEmitters) == 0 {
		return
	}
	r.syncDirtyParticles3D()
	fc := r.activeCapture()
	pushed := false
	var activePipe *gpu.Pipeline
	for _, draw := range r.particleDrawOrder {
		i := draw.index
		e := r.particleEmitters[i]
		if e == nil || i >= len(r.particleBuffers) {
			continue
		}
		buf := r.particleBuffers[i]
		if buf == nil || !buf.Valid() || buf.Count() == 0 {
			continue
		}
		pipe := r.particlePipes[particleBlendIndex(e.Blend)]
		if pipe == nil {
			continue
		}
		if fc != nil {
			cnt := int(buf.Count())
			if !fc.RecordDraw(render3d.CapturedDraw{
				ObjectName:    fmt.Sprintf("particles3d[%d]", i),
				Mesh:          "billboard_quad",
				Material:      "particles3d",
				Shader:        "particles3d",
				PipelineKey:   "particles3d." + e.Blend.String(),
				BlendState:    e.Blend.String(),
				DepthState:    "less_equal/read",
				InstanceCount: cnt,
				Triangles:     uint64(2 * cnt),
				Vertices:      uint64(4 * cnt),
			}) {
				continue
			}
		}
		if !pushed {
			pass.PushDebugGroup("render3d.particles3d")
			defer pass.PopDebugGroup()
			pushed = true
		}
		if pipe != activePipe {
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			activePipe = pipe
		}
		buf.Draw(pass)
	}
}

func (r *Renderer) closeParticles3D() error {
	var err error
	for i, buf := range r.particleBuffers {
		if buf != nil {
			err = errors.Join(err, buf.Close())
			r.particleBuffers[i] = nil
		}
	}
	r.particleBuffers = nil
	for i, pipe := range r.particlePipes {
		if pipe != nil {
			err = errors.Join(err, pipe.Close())
			r.particlePipes[i] = nil
		}
	}
	r.particleEmitters = nil
	r.particleDrawOrder = nil
	r.particleOrderScratch = nil
	r.hasParticleCam = false
	r.particlesDirty = false
	return err
}
