package scenemodel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// fogVolumePipelineID marks fog volume DrawItems submitted to render3d.Queue so transparent meshes
// and local fog volumes sort back-to-front together without colliding with mesh pipeline IDs [0..3].
const fogVolumePipelineID uint32 = math.MaxUint32

// FogVolume is a local analytic 3D fog volume built from a scene object (sceneformat.ObjectDoc.FogVolume),
// attached to its scene3d.Node so moving, rotating or scaling the node updates the volume's world transform.
type FogVolume struct {
	// Node is the scene3d node placing, orienting and sizing the fog volume.
	Node *scene3d.Node
	// Object is the ID of the scene object the fog volume belongs to.
	Object string
	// Doc is a copy of the source fog volume definition.
	Doc sceneformat.FogVolumeDoc

	cachedColorStr    string
	cachedColorRGB    [3]float32
	cachedColorOK     bool
	cachedEmissionStr string
	cachedEmissionRGB [3]float32
	cachedEmissionOK  bool
}

func (f *FogVolume) linearColor() [3]float32 {
	s := f.Doc.EffectiveColor()
	if !f.cachedColorOK || f.cachedColorStr != s {
		c := parseCSSLinearRGB(s)
		f.cachedColorStr = s
		f.cachedColorRGB = [3]float32{c.X, c.Y, c.Z}
		f.cachedColorOK = true
	}
	return f.cachedColorRGB
}

func (f *FogVolume) linearEmission() [3]float32 {
	s := f.Doc.EffectiveEmission()
	if !f.cachedEmissionOK || f.cachedEmissionStr != s {
		c := parseCSSLinearRGB(s)
		f.cachedEmissionStr = s
		f.cachedEmissionRGB = [3]float32{c.X, c.Y, c.Z}
		f.cachedEmissionOK = true
	}
	return f.cachedEmissionRGB
}

// RuntimeVolume evaluates f at its node's current world transform, returning false when f is nil,
// disabled, hidden, has zero density, or has a non-invertible transform.
func (f *FogVolume) RuntimeVolume() (render3d.FogVolume, bool) {
	if f == nil || f.Node == nil || !f.Node.EffectiveVisible() || !f.Node.EffectiveEnabled() {
		return render3d.FogVolume{}, false
	}
	density := f.Doc.EffectiveDensity()
	if density <= 0 {
		return render3d.FogVolume{}, false
	}
	shape := render3d.FogBox
	switch f.Doc.EffectiveShape() {
	case sceneformat.FogVolumeEllipsoid:
		shape = render3d.FogEllipsoid
	case sceneformat.FogVolumeCylinder:
		shape = render3d.FogCylinder
	}
	world := f.Node.WorldMatrix()
	if _, ok := world.Inverse(); !ok {
		return render3d.FogVolume{}, false
	}
	v := render3d.FogVolume{
		Shape:         shape,
		Transform:     world,
		Density:       density,
		Color:         f.linearColor(),
		Emission:      f.linearEmission(),
		HeightFalloff: f.Doc.HeightFalloff,
		EdgeFade:      f.Doc.EdgeFade,
		Anisotropy:    f.Doc.Anisotropy,
	}
	if err := v.Validate(); err != nil {
		return render3d.FogVolume{}, false
	}
	return v, true
}

// ActiveFogVolumes evaluates every visible, enabled local fog volume in b at its current world transform
// and appends the valid render3d.FogVolume values onto dst[:0] without allocating when dst has capacity.
func (b *Built) ActiveFogVolumes(dst []render3d.FogVolume) []render3d.FogVolume {
	dst = dst[:0]
	if b == nil {
		return dst
	}
	for _, fv := range b.FogVolumes {
		if rv, ok := fv.RuntimeVolume(); ok {
			dst = append(dst, rv)
		}
	}
	return dst
}

type fogVolumeState struct {
	pass    *render3d.FogVolumePass
	volumes []render3d.FogVolume
	ordered []render3d.FogVolume
}

func (s *fogVolumeState) activeCount() int {
	if s == nil || s.pass == nil {
		return 0
	}
	return s.pass.Count()
}

func (s *fogVolumeState) close() error {
	if s == nil || s.pass == nil {
		return nil
	}
	err := s.pass.Close()
	s.pass = nil
	s.volumes = nil
	s.ordered = nil
	return err
}

func (r *Renderer) setupFogVolumes(cx *core.Scope, label string, opts RendererOptions) error {
	if len(r.built.FogVolumes) == 0 {
		return nil
	}
	if opts.SampleCount > 1 {
		return fmt.Errorf("scenemodel: fog volumes need a single-sampled renderer (SampleCount %d), because the fog volume pass samples the scene depth", opts.SampleCount)
	}
	colorFormat := opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = r.dev.SurfaceFormat()
	}
	maxVols := uint32(len(r.built.FogVolumes))
	if maxVols < render3d.DefaultMaxFogVolumes {
		maxVols = render3d.DefaultMaxFogVolumes
	}
	if maxVols > render3d.MaxFogVolumes {
		maxVols = render3d.MaxFogVolumes
	}
	pass, err := render3d.NewFogVolumePass(cx, r.dev, render3d.FogVolumePassOptions{
		Label:         label + ".fog_volumes",
		ColorFormat:   colorFormat,
		MaxVolumes:    maxVols,
		ShadowSamples: opts.FogVolumeShadowSamples,
		LinearOutput:  opts.LinearOutput,
		Retained:      opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: fog volumes: %w", err)
	}
	r.fogVols.pass = pass
	return nil
}

func (r *Renderer) appendFogVolumeItems() {
	if r.fogVols.pass == nil {
		return
	}
	r.fogVols.volumes = r.fogVols.volumes[:0]
	// The auxiliary passes write exact depth, normal and ID values, which a fog volume composited over them would change; with no volume planned, uploadFogVolumes prepares none and RecordScene composites none.
	if r.shading.auxiliary() {
		return
	}
	r.fogVols.volumes = r.built.ActiveFogVolumes(r.fogVols.volumes)
	for i := range r.fogVols.volumes {
		r.items = append(r.items, r.fogVols.volumes[i].DrawItem(uint64(i), fogVolumePipelineID))
	}
}

func (r *Renderer) uploadFogVolumes(cam *scene3d.Camera, vpW, vpH float32, lights render3d.LightRig) error {
	if r.fogVols.pass == nil {
		return nil
	}
	r.fogVols.ordered = r.fogVols.ordered[:0]
	for _, rd := range r.plan.Transparent {
		if rd.PipelineID != fogVolumePipelineID {
			continue
		}
		idx := int(rd.ID)
		if idx >= 0 && idx < len(r.fogVols.volumes) {
			r.fogVols.ordered = append(r.fogVols.ordered, r.fogVols.volumes[idx])
		}
	}
	var shadow *render3d.DirectionalShadowMap
	if r.dirShadowActive && r.shading == ShadingLit && r.fogVols.pass.ShadowSamples() > 0 {
		shadow = r.dirShadow
	}
	if _, err := r.fogVols.pass.PrepareSlots(r.dev, cam, vpW, vpH, lights, shadow, r.fogVols.ordered); err != nil {
		return fmt.Errorf("scenemodel: fog volumes: %w", err)
	}
	return nil
}

// HasFogVolumes reports whether the built scene has at least one visible prepared local fog volume.
func (r *Renderer) HasFogVolumes() bool {
	return r != nil && r.fogVols.activeCount() > 0
}

// DrawFogVolumes records all prepared local fog volumes into pass, which must target the renderer's
// ColorFormat with no depth attachment so sceneDepth (nil for unoccluded volumes) can be sampled safely.
func (r *Renderer) DrawFogVolumes(pass *gpu.RenderPass, sceneDepth *gpu.Texture) error {
	if r == nil || pass == nil || r.fogVols.activeCount() == 0 {
		return nil
	}
	return r.fogVols.pass.Draw(r.dev, pass, sceneDepth)
}

// RecordFogVolumes opens a color-only LoadLoad pass targeting colorTex (or the swapchain when nil)
// and draws all prepared local fog volumes clipped against sceneDepth.
func (r *Renderer) RecordFogVolumes(target render3d.ShadowPassTarget, colorTex, sceneDepth *gpu.Texture) error {
	if r == nil || target == nil || r.fogVols.activeCount() == 0 {
		return nil
	}
	return r.fogVols.pass.Apply(r.dev, target, colorTex, sceneDepth)
}

// recordSceneWithFogVolumes records shadows, sky + opaque geometry (storing depth), and then
// interleaves local fog volume runs (sampling scene depth in color-only LoadLoad passes) with
// transparent mesh runs in the exact back-to-front order produced by render3d.Queue.
func (r *Renderer) recordSceneWithFogVolumes(target render3d.ShadowPassTarget, desc gpu.RenderPassDesc) {
	r.RecordShadows(target)

	r.passColors = append(r.passColors[:0], desc.ColorAttachments...)
	var depthCopy gpu.DepthStencilAttachment
	hasDepth := desc.DepthStencil != nil
	var sceneDepth *gpu.Texture
	if hasDepth {
		depthCopy = *desc.DepthStencil
		if depthCopy.Texture != nil && depthCopy.Texture.Valid() {
			sceneDepth = depthCopy.Texture
		}
	}

	makeDesc := func(label string, preserve, attachDepth, keepDepth bool) gpu.RenderPassDesc {
		d := desc
		d.Label = label
		if r.gpuTimer.Supported() {
			d.TimingLabel = label
			d.TimestampQuery = r.gpuTimer.Pass(label)
		}
		if len(r.passColors) > 0 {
			if preserve {
				for i := range r.passColors {
					r.passColors[i].LoadOp = gpu.LoadLoad
				}
			}
			d.ColorAttachments = r.passColors
		}
		if attachDepth && hasDepth {
			if preserve {
				depthCopy.DepthLoadOp = gpu.LoadLoad
				depthCopy.StencilLoadOp = gpu.LoadLoad
			}
			if keepDepth {
				depthCopy.DepthStoreOp = gpu.StoreStore
			} else if desc.DepthStencil != nil {
				depthCopy.DepthStoreOp = desc.DepthStencil.DepthStoreOp
			}
			d.DepthStencil = &depthCopy
		} else {
			d.DepthStencil = nil
		}
		return d
	}

	preserve := false
	if r.gpuTimer.Supported() && r.HasSky() {
		if pass := target.BeginRenderPass(makeDesc("sky", preserve, true, true)); pass != nil {
			r.DrawSky(pass)
			pass.End()
			preserve = true
		}
		if pass := target.BeginRenderPass(makeDesc("opaque", preserve, true, true)); pass != nil {
			r.DrawOpaque(pass)
			pass.End()
			preserve = true
		}
	} else {
		if pass := target.BeginRenderPass(makeDesc("opaque", preserve, true, true)); pass != nil {
			r.DrawSky(pass)
			r.DrawOpaque(pass)
			pass.End()
			preserve = true
		}
	}

	// Interleave fog volume runs and transparent mesh runs in exact Queue back-to-front order.
	volSlot := 0
	maxSlots := r.fogVols.activeCount()
	trans := r.plan.Transparent
	foliageDrawn := false
	for i := 0; i < len(trans); {
		if trans[i].PipelineID == fogVolumePipelineID {
			j := i
			for j < len(trans) && trans[j].PipelineID == fogVolumePipelineID {
				j++
			}
			runCount := j - i
			if volSlot < maxSlots {
				if volSlot+runCount > maxSlots {
					runCount = maxSlots - volSlot
				}
				if pass := target.BeginRenderPass(makeDesc("fog_volumes", preserve, false, false)); pass != nil {
					_ = r.fogVols.pass.DrawRange(r.dev, pass, sceneDepth, volSlot, runCount)
					pass.End()
					preserve = true
				}
				volSlot += runCount
			}
			i = j
			continue
		}
		j := i
		for j < len(trans) && trans[j].PipelineID != fogVolumePipelineID {
			j++
		}
		moreAfter := j < len(trans)
		if pass := target.BeginRenderPass(makeDesc("transparent", preserve, true, moreAfter)); pass != nil {
			r.drawList(pass, trans[i:j])
			if !moreAfter && !foliageDrawn && r.hasTransparentFoliage() {
				r.drawFoliage(pass, true)
				foliageDrawn = true
			}
			pass.End()
			preserve = true
		}
		i = j
	}
	if !foliageDrawn && r.hasTransparentFoliage() {
		if pass := target.BeginRenderPass(makeDesc("transparent", preserve, true, false)); pass != nil {
			r.drawFoliage(pass, true)
			pass.End()
			preserve = true
		}
	}
}
