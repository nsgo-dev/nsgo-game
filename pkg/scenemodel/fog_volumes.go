package scenemodel

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// fogVolumePipelineID marks fog volume DrawItems submitted to render3d.Queue so transparent meshes
// and local fog volumes sort back-to-front together without colliding with mesh pipeline IDs [0..3].
const fogVolumePipelineID uint32 = math.MaxUint32

// FogVolume is a local analytic or 3D-density-grid fog volume built from a scene object (sceneformat.ObjectDoc.FogVolume),
// attached to its scene3d.Node so moving, rotating or scaling the node updates the volume's world transform.
type FogVolume struct {
	// Node is the scene3d node placing, orienting and sizing the fog volume.
	Node *scene3d.Node
	// Object is the ID of the scene object the fog volume belongs to.
	Object string
	// Doc is a copy of the source fog volume definition.
	Doc sceneformat.FogVolumeDoc
	// DensityGrid holds the decoded 3D density (and optional temperature/flame) voxel grid when Doc.DensityGrid is set.
	DensityGrid *render3d.FogVolumeDensityGrid
	// Fire holds the optional temperature/flame-driven emissive fire configuration when DensityGrid is set with temperature or flame data.
	Fire *render3d.FogVolumeFire

	cpuDensityVol render3d.FogVolumeDensity

	cachedColorStr    string
	cachedColorRGB    [3]float32
	cachedColorOK     bool
	cachedEmissionStr string
	cachedEmissionRGB [3]float32
	cachedEmissionOK  bool
}

func (b *builder) buildFogVolume(o *sceneformat.ObjectDoc, n *scene3d.Node) (*FogVolume, error) {
	doc := *o.FogVolume.Clone()
	fv := &FogVolume{
		Node:   n,
		Object: o.ID,
		Doc:    doc,
	}
	if doc.DensityGrid == nil {
		return fv, nil
	}
	br, ok := b.models.(BytesResolver)
	if !ok {
		return nil, &objectFieldError{
			field: "fogVolume",
			path:  []string{"densityGrid", "path"},
			err:   fmt.Errorf("fogVolume.densityGrid %q: %w", doc.DensityGrid.Path, errNoFogVolumeGridResolver),
		}
	}
	grid, err := LoadFogVolumeDensityGrid(&doc, br.Bytes)
	if err != nil {
		field := "densityGrid"
		var gridErr *FogVolumeGridError
		if errors.As(err, &gridErr) && gridErr.Field != "" {
			field = gridErr.Field
		}
		return nil, &objectFieldError{
			field: "fogVolume",
			path:  []string{field},
			err:   err,
		}
	}
	fv.DensityGrid = grid
	if doc.TemperatureGrid != nil || doc.FlameGrid != nil {
		var fireDoc sceneformat.FogVolumeFireDoc
		if doc.Fire != nil {
			fireDoc = *doc.Fire
		}
		if fireDoc.EffectiveIntensity() > 0 {
			rampStrs := fireDoc.EffectiveEmissionRamp()
			ramp := make([][3]float32, len(rampStrs))
			for i, s := range rampStrs {
				c := parseCSSLinearRGB(s)
				ramp[i] = [3]float32{c.X, c.Y, c.Z}
			}
			fv.Fire = &render3d.FogVolumeFire{
				Ignition:     fireDoc.Ignition,
				Intensity:    fireDoc.EffectiveIntensity(),
				EmissionRamp: ramp,
			}
		}
	}
	fv.cpuDensityVol = render3d.FogVolumeDensity{
		Grid: fv.DensityGrid,
		Fire: fv.Fire,
	}
	return fv, nil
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
// disabled, hidden, has zero density (without fire emission), or has a non-invertible transform.
func (f *FogVolume) RuntimeVolume() (render3d.FogVolume, bool) {
	if f == nil || f.Node == nil || !f.Node.EffectiveVisible() || !f.Node.EffectiveEnabled() {
		return render3d.FogVolume{}, false
	}
	density := f.Doc.EffectiveDensity()
	if density <= 0 && f.Fire == nil {
		return render3d.FogVolume{}, false
	}
	shape := render3d.FogBox
	if f.DensityGrid == nil {
		switch f.Doc.EffectiveShape() {
		case sceneformat.FogVolumeEllipsoid:
			shape = render3d.FogEllipsoid
		case sceneformat.FogVolumeCylinder:
			shape = render3d.FogCylinder
		}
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
	if f.DensityGrid != nil {
		f.cpuDensityVol.Grid = f.DensityGrid
		f.cpuDensityVol.Fire = f.Fire
		v.DensityVolume = &f.cpuDensityVol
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

type smokeDomainGPU struct {
	domain       *SmokeDomain
	tex          *gpu.Texture
	scratch      []byte
	lastRev      uint64
	lastLightDir [3]float32
	lastExt      float32
	uploaded     bool
	uploadCount  uint64
}

type densityFogGPU struct {
	vol        *FogVolume
	tex        *gpu.Texture
	densityVol render3d.FogVolumeDensity
}

type fogVolumeState struct {
	pass             *render3d.FogVolumePass
	volumes          []render3d.FogVolume
	volumeSmokeIdx   []int
	volumeDensityIdx []int
	ordered          []render3d.FogVolume
	smoke            []smokeDomainGPU
	density          []densityFogGPU
}

func (s *fogVolumeState) findDensityIndex(fv *FogVolume) int {
	if s == nil || fv == nil || fv.DensityGrid == nil {
		return -1
	}
	for i := range s.density {
		if s.density[i].vol == fv {
			return i
		}
	}
	return -1
}

func (s *fogVolumeState) activeCount() int {
	if s == nil || s.pass == nil {
		return 0
	}
	return s.pass.Count()
}

func (s *fogVolumeState) close() error {
	if s == nil {
		return nil
	}
	var firstErr error
	for i := range s.smoke {
		if s.smoke[i].tex != nil {
			if err := s.smoke[i].tex.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
			s.smoke[i].tex = nil
		}
		s.smoke[i].scratch = nil
	}
	s.smoke = nil
	for i := range s.density {
		if s.density[i].tex != nil {
			if err := render3d.CloseFogVolumeDensityTexture(s.density[i].tex); err != nil && firstErr == nil {
				firstErr = err
			}
			s.density[i].tex = nil
		}
	}
	s.density = nil
	if s.pass != nil {
		if err := s.pass.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.pass = nil
	}
	s.volumes = nil
	s.volumeSmokeIdx = nil
	s.volumeDensityIdx = nil
	s.ordered = nil
	return firstErr
}

func (r *Renderer) setupFogVolumes(cx *core.Scope, label string, opts RendererOptions) error {
	totalVols := len(r.built.FogVolumes) + len(r.built.SmokeDomains)
	if totalVols == 0 {
		return nil
	}
	hasDensityVols := false
	for _, fv := range r.built.FogVolumes {
		if fv != nil && fv.DensityGrid != nil {
			hasDensityVols = true
			break
		}
	}
	if (len(r.built.SmokeDomains) > 0 || hasDensityVols) && !r.dev.SupportsTexture3D() {
		return fmt.Errorf("scenemodel: density-grid fog volumes and smoke domains require 3D texture support (Device.SupportsTexture3D is false)")
	}
	if opts.SampleCount > 1 {
		return fmt.Errorf("scenemodel: fog volumes need a single-sampled renderer (SampleCount %d), because the fog volume pass samples the scene depth", opts.SampleCount)
	}
	colorFormat := opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = r.dev.SurfaceFormat()
	}
	maxVols := uint32(totalVols)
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

	if hasDensityVols {
		for i, fv := range r.built.FogVolumes {
			if fv == nil || fv.DensityGrid == nil {
				continue
			}
			tex, err := render3d.UploadFogVolumeDensityTexture(
				cx,
				r.dev,
				fmt.Sprintf("%s.fog_density.%d", label, i),
				fv.DensityGrid,
				opts.Retained,
			)
			if err != nil {
				_ = r.fogVols.close()
				return fmt.Errorf("scenemodel: fog volume %q 3D density texture: %w", fv.Object, err)
			}
			r.fogVols.density = append(r.fogVols.density, densityFogGPU{
				vol: fv,
				tex: tex,
				densityVol: render3d.FogVolumeDensity{
					Texture: tex,
					Grid:    fv.DensityGrid,
					Fire:    fv.Fire,
				},
			})
		}
	}

	if len(r.built.SmokeDomains) > 0 {
		r.fogVols.smoke = make([]smokeDomainGPU, 0, len(r.built.SmokeDomains))
		for i, sd := range r.built.SmokeDomains {
			if sd == nil || sd.sim == nil {
				continue
			}
			nx, ny, nz := sd.sim.Dims()
			tex, err := r.dev.CreateTexture(cx, gpu.TextureDesc{
				Label:     fmt.Sprintf("%s.smoke.%d", label, i),
				Dimension: gpu.Dim3D,
				Width:     uint32(nx),
				Height:    uint32(ny),
				Depth:     uint32(nz),
				MipLevels: 1,
				Format:    render3d.FogVolumeDensityFormat,
				Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
				Retained:  opts.Retained,
			})
			if err != nil {
				_ = r.fogVols.close()
				return fmt.Errorf("scenemodel: smoke domain %q 3D texture: %w", sd.Object, err)
			}
			r.fogVols.smoke = append(r.fogVols.smoke, smokeDomainGPU{
				domain: sd,
				tex:    tex,
			})
		}
	}
	return nil
}

func (r *Renderer) appendFogVolumeItems() {
	if r.fogVols.pass == nil {
		return
	}
	r.fogVols.volumes = r.fogVols.volumes[:0]
	r.fogVols.volumeSmokeIdx = r.fogVols.volumeSmokeIdx[:0]
	r.fogVols.volumeDensityIdx = r.fogVols.volumeDensityIdx[:0]
	// The auxiliary passes write exact depth, normal and ID values, which a fog volume composited over them would change; on a bloom-enabled renderer, fog volumes target the HDR format and only run in ShadingLit.
	if r.shading.auxiliary() || (r.bloomPost != nil && r.shading != ShadingLit) {
		return
	}
	for _, fv := range r.built.FogVolumes {
		rv, ok := fv.RuntimeVolume()
		if !ok {
			continue
		}
		idx := len(r.fogVols.volumes)
		r.fogVols.volumes = append(r.fogVols.volumes, rv)
		r.fogVols.volumeSmokeIdx = append(r.fogVols.volumeSmokeIdx, -1)
		r.fogVols.volumeDensityIdx = append(r.fogVols.volumeDensityIdx, r.fogVols.findDensityIndex(fv))
		r.items = append(r.items, rv.DrawItem(uint64(idx), fogVolumePipelineID))
	}
	for si := range r.fogVols.smoke {
		entry := &r.fogVols.smoke[si]
		sd := entry.domain
		if sd == nil || sd.Node == nil || sd.sim == nil || !sd.Node.EffectiveVisible() || !sd.Node.EffectiveEnabled() {
			continue
		}
		density := sd.Doc.EffectiveDensity()
		if density <= 0 && sd.fire == nil {
			continue
		}
		world := sd.Node.WorldMatrix()
		if _, ok := world.Inverse(); !ok {
			continue
		}
		idx := len(r.fogVols.volumes)
		stub := render3d.FogVolume{
			Shape:     render3d.FogBox,
			Transform: world,
			Density:   density,
		}
		r.fogVols.volumes = append(r.fogVols.volumes, stub)
		r.fogVols.volumeSmokeIdx = append(r.fogVols.volumeSmokeIdx, si)
		r.fogVols.volumeDensityIdx = append(r.fogVols.volumeDensityIdx, -1)
		r.items = append(r.items, stub.DrawItem(uint64(idx), fogVolumePipelineID))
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
		if idx < 0 || idx >= len(r.fogVols.volumes) {
			continue
		}
		smokeIdx := r.fogVols.volumeSmokeIdx[idx]
		if smokeIdx < 0 {
			rv := r.fogVols.volumes[idx]
			if dIdx := r.fogVols.volumeDensityIdx[idx]; dIdx >= 0 && dIdx < len(r.fogVols.density) {
				entry := &r.fogVols.density[dIdx]
				entry.densityVol.Texture = entry.tex
				entry.densityVol.Grid = entry.vol.DensityGrid
				entry.densityVol.Fire = entry.vol.Fire
				rv.DensityVolume = &entry.densityVol
			}
			r.fogVols.ordered = append(r.fogVols.ordered, rv)
			continue
		}
		entry := &r.fogVols.smoke[smokeIdx]
		sd := entry.domain
		world := sd.Node.WorldMatrix()
		localLight := sd.localLightDir(world, lights)
		ext := sd.Doc.EffectiveDensity()
		grid, _ := sd.densityGrid(localLight, ext)
		rev := sd.Revision()
		if !entry.uploaded || entry.lastRev != rev || entry.lastLightDir != localLight || entry.lastExt != ext {
			var err error
			entry.scratch, err = render3d.WriteFogVolumeDensityTexture(r.dev, entry.tex, grid, entry.scratch)
			if err != nil {
				return fmt.Errorf("scenemodel: smoke domain %q upload: %w", sd.Object, err)
			}
			entry.lastRev = rev
			entry.lastLightDir = localLight
			entry.lastExt = ext
			entry.uploaded = true
			entry.uploadCount++
		}
		if rv, ok := sd.RuntimeVolume(entry.tex, lights); ok {
			r.fogVols.ordered = append(r.fogVols.ordered, rv)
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

// HasSmokeDomains reports whether the renderer owns GPU 3D textures for one or more smoke domains.
func (r *Renderer) HasSmokeDomains() bool {
	return r != nil && len(r.fogVols.smoke) > 0
}

// HasDensityFogPipeline reports whether the renderer's FogVolumePass has compiled the 3D density-texture ray-march pipeline variant.
func (r *Renderer) HasDensityFogPipeline() bool {
	return r != nil && r.fogVols.pass != nil && r.fogVols.pass.HasDensityPipeline()
}

// SmokeDomainUploadCount returns how many times the 3D density texture for smoke domain index has been uploaded to the GPU.
func (r *Renderer) SmokeDomainUploadCount(index int) uint64 {
	if r == nil || index < 0 || index >= len(r.fogVols.smoke) {
		return 0
	}
	return r.fogVols.smoke[index].uploadCount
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

	// Every pass after the first loads the color the one before stored, and which pass is the last depends on the queue, so every pass stores color even when desc discards it (an MSAA attachment's samples, for one).
	r.passColors = append(r.passColors[:0], desc.ColorAttachments...)
	for i := range r.passColors {
		r.passColors[i].StoreOp = gpu.StoreStore
	}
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
			if r.applyPassViewportAndScissor(pass, desc) {
				r.DrawSky(pass)
			}
			pass.End()
			preserve = true
		}
		if pass := target.BeginRenderPass(makeDesc("opaque", preserve, true, true)); pass != nil {
			if r.applyPassViewportAndScissor(pass, desc) {
				r.DrawOpaque(pass)
			}
			pass.End()
			preserve = true
		}
	} else {
		if pass := target.BeginRenderPass(makeDesc("opaque", preserve, true, true)); pass != nil {
			if r.applyPassViewportAndScissor(pass, desc) {
				r.DrawSky(pass)
				r.DrawOpaque(pass)
			}
			pass.End()
			preserve = true
		}
	}

	// Transmissive parts sample the opaque scene behind them, so they draw before the fog volumes and blended parts, which they would otherwise have to see through.
	if r.HasTransmission() && r.shading == ShadingLit {
		if !r.snapshotTransmissionLayers(func() *gpu.Texture { return r.copyOpaqueSnapshot(target, desc) }, func(draw func(*gpu.RenderPass)) {
			if pass := target.BeginRenderPass(makeDesc("transmissive", preserve, true, true)); pass != nil {
				if r.applyPassViewportAndScissor(pass, desc) {
					draw(pass)
				}
				pass.End()
			}
		}) {
			_ = r.RecordTransmissionBackground(target, colorClear(desc), nil)
		}
	}
	if len(r.transmissive) > 0 {
		if pass := target.BeginRenderPass(makeDesc("transmissive", preserve, true, true)); pass != nil {
			if r.applyPassViewportAndScissor(pass, desc) {
				_ = r.DrawTransmissive(pass, nil)
			}
			pass.End()
			preserve = true
		}
	}

	// Interleave fog volume runs and transparent mesh runs in exact Queue back-to-front order.
	volSlot := 0
	maxSlots := r.fogVols.activeCount()
	trans := r.blended
	foliageDrawn, overlaysDrawn, contactShadowsDrawn := false, false, false
	// nextBillboard is the first prepared label or sprite not yet drawn: each transparent run draws the ones farther than its parts, and the last run the rest.
	nextBillboard := 0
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
					if r.applyPassViewportAndScissor(pass, desc) {
						_ = r.fogVols.pass.DrawRange(r.dev, pass, sceneDepth, volSlot, runCount)
					}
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
			if r.applyPassViewportAndScissor(pass, desc) {
				if !contactShadowsDrawn && r.hasContactShadows() {
					r.drawContactShadowsInPass(pass)
					contactShadowsDrawn = true
				}
				nextBillboard = r.drawBlended(pass, trans[i:j], nextBillboard, !moreAfter)
				if !moreAfter {
					if !foliageDrawn && (r.hasTransparentFoliage() || r.hasParticles() || r.hasVisibleTransparentDepthLines() || r.hasVisibleTransparentDepthPointClouds()) {
						r.drawFoliage(pass, true)
						r.drawParticles(pass)
						r.drawLinesTransparent(pass)
						r.drawPointCloudsTransparent(pass)
						foliageDrawn = true
					}
					r.drawList(pass, trans, true)
					r.drawLinesTransparentOverlay(pass)
					r.drawPointCloudsTransparentOverlay(pass)
					overlaysDrawn = true
				}
			}
			pass.End()
			preserve = true
		}
		i = j
	}
	if (!contactShadowsDrawn && r.hasContactShadows()) || (!foliageDrawn && (r.hasTransparentFoliage() || r.hasParticles() || r.hasVisibleTransparentDepthLines() || r.hasVisibleTransparentDepthPointClouds())) || (!overlaysDrawn && (slices.ContainsFunc(trans, isOverlay) || r.hasVisibleTransparentOverlayLines() || r.hasVisibleTransparentOverlayPointClouds())) || nextBillboard < len(r.billboardDraws) {
		if pass := target.BeginRenderPass(makeDesc("transparent", preserve, true, false)); pass != nil {
			if r.applyPassViewportAndScissor(pass, desc) {
				if !contactShadowsDrawn && r.hasContactShadows() {
					r.drawContactShadowsInPass(pass)
					contactShadowsDrawn = true
				}
				r.drawBlended(pass, nil, nextBillboard, true)
				if !foliageDrawn {
					r.drawFoliage(pass, true)
					r.drawParticles(pass)
					r.drawLinesTransparent(pass)
					r.drawPointCloudsTransparent(pass)
				}
				if !overlaysDrawn {
					r.drawList(pass, trans, true)
					r.drawLinesTransparentOverlay(pass)
					r.drawPointCloudsTransparentOverlay(pass)
				}
			}
			pass.End()
			preserve = true
		}
	}
}
