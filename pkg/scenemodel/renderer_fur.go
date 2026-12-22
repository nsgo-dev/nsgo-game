package scenemodel

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const furGradientWidth = 256

type gpuFur struct {
	src        *Fur
	gpuMesh    *render3d.GPUMesh
	gradTex    *render3d.GPUTexture
	gradSamp   *render3d.GPUSampler
	matGroup   *gpu.BindGroup
	draw       partDraw
	visible    bool
	wasVisible bool
	castShadow bool
	layer      uint32
}

// furGradientImage builds a 256x1 sRGB RGBA texture linearly interpolating rootLin to tipLin in linear RGB light so GPU sRGB sampling reproduces exact linear color interpolation along each strand.
func furGradientImage(rootLin, tipLin math3d.Vec3) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, furGradientWidth, 1))
	for x := range furGradientWidth {
		t := float32(x) / float32(furGradientWidth-1)
		lin := math3d.Vec3{
			X: rootLin.X + (tipLin.X-rootLin.X)*t,
			Y: rootLin.Y + (tipLin.Y-rootLin.Y)*t,
			Z: rootLin.Z + (tipLin.Z-rootLin.Z)*t,
		}
		img.SetRGBA(x, 0, color.RGBA{
			R: linearChannelToSRGBByte(lin.X),
			G: linearChannelToSRGBByte(lin.Y),
			B: linearChannelToSRGBByte(lin.Z),
			A: 255,
		})
	}
	return img
}

func linearChannelToSRGBByte(c float32) uint8 {
	if math.IsNaN(float64(c)) || c <= 0 {
		return 0
	}
	if c >= 1 {
		return 255
	}
	var s float64
	if c <= 0.0031308 {
		s = 12.92 * float64(c)
	} else {
		s = 1.055*math.Pow(float64(c), 1.0/2.4) - 0.055
	}
	return uint8(math.Round(s * 255))
}

func (r *Renderer) setupHandleFurs(slot uint32, furs []*Fur) error {
	if len(furs) == 0 {
		return nil
	}
	he := &r.handles[slot]
	dev := r.dev
	retained := r.opts.Retained
	skyTex := r.dummyCube.Texture()
	if r.iblCube != nil && r.iblCube.Valid() {
		skyTex = r.iblCube.Texture()
	}

	rollback := func(err error) error {
		r.releaseHandleFurs(he)
		return err
	}

	for fi, f := range furs {
		if f == nil || f.Strands.Count() == 0 {
			continue
		}
		gm, err := render3d.NewStrandRibbonMesh(nil, dev, f.Strands.Count(), f.Strands.Segments, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.fur.%d.%d", r.label, slot, fi),
			Retained: retained,
		})
		if err != nil {
			return rollback(fmt.Errorf("scenemodel: object %q fur mesh: %w", f.Object, err))
		}
		gradImg := furGradientImage(f.RootColor, f.TipColor)
		gradTex, err := render3d.UploadTexture(nil, dev, gradImg, render3d.TextureUpload{
			Label:    fmt.Sprintf("%s.fur.grad.%d.%d", r.label, slot, fi),
			SRGB:     true,
			Retained: retained,
		})
		if err != nil {
			_ = gm.Close()
			return rollback(fmt.Errorf("scenemodel: object %q fur gradient texture: %w", f.Object, err))
		}
		sampOpts := render3d.SamplerLinearClamp()
		sampOpts.Retained = retained
		gradSamp, err := render3d.NewGPUSampler(nil, dev, sampOpts)
		if err != nil {
			_ = gradTex.Close()
			_ = gm.Close()
			return rollback(fmt.Errorf("scenemodel: object %q fur sampler: %w", f.Object, err))
		}
		matEntries := make([]gpu.BindGroupEntry, 0, 2*(1+materialMapCount))
		matEntries = append(matEntries,
			gpu.BindGroupEntry{Binding: 0, Texture: gradTex.Texture()},
			gpu.BindGroupEntry{Binding: 1, Sampler: gradSamp.Sampler()},
		)
		for b := uint32(2); b < 2*(1+materialMapCount); b += 2 {
			matEntries = append(matEntries,
				gpu.BindGroupEntry{Binding: b, Texture: r.white.Texture()},
				gpu.BindGroupEntry{Binding: b + 1, Sampler: r.defaultSampler.Sampler()},
			)
		}
		matGroup, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:   fmt.Sprintf("%s.fur.mat.%d.%d", r.label, slot, fi),
			Layout:  r.texLayout,
			Entries: matEntries,
		})
		if err != nil {
			_ = gradSamp.Close()
			_ = gradTex.Close()
			_ = gm.Close()
			return rollback(fmt.Errorf("scenemodel: object %q fur material bind group: %w", f.Object, err))
		}
		drawBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.fur.draw.%d.%d", r.label, slot, fi),
			Size:     sceneDrawUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     r.drawScratch[:sceneDrawUniformSize],
			Retained: retained,
		})
		if err != nil {
			_ = matGroup.Close()
			_ = gradSamp.Close()
			_ = gradTex.Close()
			_ = gm.Close()
			return rollback(fmt.Errorf("scenemodel: object %q fur draw buffer: %w", f.Object, err))
		}
		probeBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.fur.probe.%d.%d", r.label, slot, fi),
			Size:     render3d.ProbeIBLUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     r.probeScratch[:],
			Retained: retained,
		})
		if err != nil {
			_ = drawBuf.Close()
			_ = matGroup.Close()
			_ = gradSamp.Close()
			_ = gradTex.Close()
			_ = gm.Close()
			return rollback(fmt.Errorf("scenemodel: object %q fur probe buffer: %w", f.Object, err))
		}
		pd := partDraw{drawBuf: drawBuf, probeBuf: probeBuf}
		if err := r.rebindPartDraw(&pd, r.dummyCube.Texture(), r.dummyCube.Texture(), skyTex); err != nil {
			_ = probeBuf.Close()
			_ = drawBuf.Close()
			_ = matGroup.Close()
			_ = gradSamp.Close()
			_ = gradTex.Close()
			_ = gm.Close()
			return rollback(fmt.Errorf("scenemodel: object %q fur draw bind group: %w", f.Object, err))
		}
		r.residentBufferBytes += gm.ByteSize() + sceneDrawUniformSize + render3d.ProbeIBLUniformSize
		r.residentTextureBytes += gradTex.ByteSize()

		he.furs = append(he.furs, gpuFur{
			src:      f,
			gpuMesh:  gm,
			gradTex:  gradTex,
			gradSamp: gradSamp,
			matGroup: matGroup,
			draw:     pd,
		})
	}
	return nil
}

func (r *Renderer) releaseHandleFurs(he *handleEntry) {
	for i := range he.furs {
		gf := &he.furs[i]
		if gf.draw.group != nil {
			_ = gf.draw.group.Close()
			gf.draw.group = nil
		}
		if gf.draw.drawBuf != nil {
			if r.residentBufferBytes >= sceneDrawUniformSize {
				r.residentBufferBytes -= sceneDrawUniformSize
			}
			_ = gf.draw.drawBuf.Close()
			gf.draw.drawBuf = nil
		}
		if gf.draw.probeBuf != nil {
			if r.residentBufferBytes >= render3d.ProbeIBLUniformSize {
				r.residentBufferBytes -= render3d.ProbeIBLUniformSize
			}
			_ = gf.draw.probeBuf.Close()
			gf.draw.probeBuf = nil
		}
		if gf.matGroup != nil {
			_ = gf.matGroup.Close()
			gf.matGroup = nil
		}
		if gf.gradSamp != nil {
			_ = gf.gradSamp.Close()
			gf.gradSamp = nil
		}
		if gf.gradTex != nil {
			if sz := gf.gradTex.ByteSize(); r.residentTextureBytes >= sz {
				r.residentTextureBytes -= sz
			}
			_ = gf.gradTex.Close()
			gf.gradTex = nil
		}
		if gf.gpuMesh != nil {
			if sz := gf.gpuMesh.ByteSize(); r.residentBufferBytes >= sz {
				r.residentBufferBytes -= sz
			}
			_ = gf.gpuMesh.Close()
			gf.gpuMesh = nil
		}
	}
	clear(he.furs)
	he.furs = he.furs[:0]
}

// prepareFurShadows sets shadow flags and uploads world-space strand ribbons during view-independent frame preparation so RecordShadows called before PrepareEye draws current frame-N fur shadows on frame 1 and frames 2+.
func (r *Renderer) prepareFurShadows(cam *scene3d.Camera, writeGPU bool) {
	if cam == nil {
		fallback := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 1000)
		cam = fallback
	}
	camPos := cam.Pos
	camRight := cam.Right()
	camUp := cam.Up()
	isOrtho := cam.Projection.Kind == scene3d.ProjectionOrthographic
	orthoToCam := cam.Forward().Neg().Scale(1e4)

	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for fi := range he.furs {
			gf := &he.furs[fi]
			gf.castShadow = false

			f := gf.src
			if f == nil || f.Node == nil || gf.gpuMesh == nil || !f.Node.EffectiveVisible() || !f.Node.EffectiveEnabled() {
				continue
			}
			gf.layer = render3d.EffectiveLayer(f.Node.Layer)
			gf.castShadow = f.Shadow.CastsShadow()
			if !gf.castShadow {
				continue
			}
			world := f.Node.WorldMatrix()
			ribbonCamPos := camPos
			if isOrtho {
				ribbonCamPos = f.LocalBounds.Transform(world).Center().Add(orthoToCam)
			}
			r.furVertScratch = render3d.AppendTransformedStrandRibbons(r.furVertScratch[:0], f.Strands, world, ribbonCamPos, camRight, camUp)
			if writeGPU {
				r.dev.WriteBuffer(gf.gpuMesh.VertexBuffer(), 0, r.furVertScratch)
			}
		}
	}
}

func (r *Renderer) prepareFurs(cam *scene3d.Camera, layerMask uint32, probeSet render3d.ReflectionProbeSet, skyCube *render3d.GPUCubemap, skyTex *gpu.Texture, envIBL float32, writeGPU bool) error {
	camPos := cam.Pos
	camRight := cam.Right()
	camUp := cam.Up()
	isOrtho := cam.Projection.Kind == scene3d.ProjectionOrthographic
	orthoToCam := cam.Forward().Neg().Scale(1e4)
	frustum := cam.Frustum()
	hasShadows := r.dirShadowActive || r.spotShadowActive || r.ptShadowActive

	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for fi := range he.furs {
			gf := &he.furs[fi]
			gf.visible = false
			gf.castShadow = false

			f := gf.src
			if f == nil || f.Node == nil || gf.gpuMesh == nil || !f.Node.EffectiveVisible() || !f.Node.EffectiveEnabled() {
				gf.wasVisible = false
				continue
			}
			layer := render3d.EffectiveLayer(f.Node.Layer)
			gf.layer = layer
			world := f.Node.WorldMatrix()
			worldBounds := f.LocalBounds.Transform(world)
			cullBounds := worldBounds
			if f.ExtraCullMargin > 0 {
				m := math3d.Vec3{X: f.ExtraCullMargin, Y: f.ExtraCullMargin, Z: f.ExtraCullMargin}
				cullBounds.Min = cullBounds.Min.Sub(m)
				cullBounds.Max = cullBounds.Max.Add(m)
			}

			gf.castShadow = f.Shadow.CastsShadow()

			drawsMain := f.Shadow.DrawsMain()
			if drawsMain && (layer&layerMask) == 0 {
				drawsMain = false
			}
			fade := float32(1)
			fadeInverted := false
			if drawsMain && !nodeEffectiveSkipFrustumCull(f.Node) {
				if !frustum.IntersectsAABB(cullBounds) {
					drawsMain = false
				}
			}
			if drawsMain && f.VisibilityRange.Active() {
				beginDist := worldBounds.Center().Sub(cam.Pos).Len()
				endDist := beginDist
				if o := visibilityOrigins(f.visObject, f.visParent); o.Set {
					beginDist, endDist = o.Begin.Sub(cam.Pos).Len(), o.End.Sub(cam.Pos).Len()
				}
				var vis bool
				vis, fade, fadeInverted = f.VisibilityRange.EvaluateBands(beginDist, endDist, gf.wasVisible)
				drawsMain = vis
			}
			gf.visible = drawsMain
			gf.wasVisible = drawsMain

			if !gf.visible && !(gf.castShadow && hasShadows) {
				continue
			}

			ribbonCamPos := camPos
			if isOrtho {
				ribbonCamPos = worldBounds.Center().Add(orthoToCam)
			}
			r.furVertScratch = render3d.AppendTransformedStrandRibbons(r.furVertScratch[:0], f.Strands, world, ribbonCamPos, camRight, camUp)
			if writeGPU {
				r.dev.WriteBuffer(gf.gpuMesh.VertexBuffer(), 0, r.furVertScratch)
			}

			if !gf.visible {
				continue
			}

			// Vertices and root normals are already in world space, so Model and NormalMatrix are identity.
			// PBRParams.W stays 0 so the CullNone pipeline never flips the root surface normal on grazing angles.
			u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
				BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1},
				Metallic:  0,
				Roughness: 0.9,
			})
			u.BaseColor.W = 1
			if c, ok := f.ObjectColor(); ok {
				u.BaseColor.X *= c.X
				u.BaseColor.Y *= c.Y
				u.BaseColor.Z *= c.Z
			}
			u.Layer = layer
			u.Fade = fade
			u.InvertDither = fadeInverted
			u.ObjectID = objectIDHash(f.Object)
			drawEncoded := r.drawScratch[:sceneDrawUniformSize]
			u.Encode(drawEncoded)
			putDrawExt(drawEncoded, 0)
			r.tagDecalOwner(drawEncoded, f.Object, he.isBase)
			if writeGPU {
				r.dev.WriteBuffer(gf.draw.drawBuf, 0, drawEncoded)
			}

			worldCenter := worldBounds.Center()
			blend := render3d.ProbeBlendResult{SkyWeight: 1}
			var sh render3d.IrradianceSH
			hasLPG := false
			if !r.opts.DisableProbes {
				if len(probeSet.Probes) > 0 {
					blend = probeSet.SelectReflectionProbes(worldCenter)
				}
				sh, hasLPG = r.built.SampleLightProbes(worldCenter)
			}
			if !hasLPG {
				sh = r.rotatedEnvSH(envIBL)
			}
			pu := render3d.NewProbeIBLUniform(sh, blend, skyCube, 1)
			pu.SkyWeight *= envIBL
			pu.SkyRotation = r.EnvironmentRotation()
			if !hasLPG && envIBL <= 0 && pu.Probe0Weight <= 0 && pu.Probe1Weight <= 0 {
				pu.Intensity = 0
			}
			tex0 := r.dummyCube.Texture()
			if blend.Primary != nil && blend.Primary.GPUCubemap != nil && blend.Primary.GPUCubemap.Valid() && pu.Probe0Weight > 0 {
				tex0 = blend.Primary.GPUCubemap.Texture()
			}
			tex1 := r.dummyCube.Texture()
			if blend.Secondary != nil && blend.Secondary.GPUCubemap != nil && blend.Secondary.GPUCubemap.Valid() && pu.Probe1Weight > 0 {
				tex1 = blend.Secondary.GPUCubemap.Texture()
			}
			if err := r.rebindPartDraw(&gf.draw, tex0, tex1, skyTex); err != nil {
				return fmt.Errorf("scenemodel: bind probes for fur %q: %w", f.Object, err)
			}
			probeEncoded := pu.Encode(r.probeScratch[:])
			if writeGPU {
				r.dev.WriteBuffer(gf.draw.probeBuf, 0, probeEncoded)
			}

			r.plan.Stats.Strands += f.Strands.Count()
			r.plan.Stats.OpaqueDraws++
			r.plan.Stats.TotalDrawCalls++
			r.plan.Stats.Triangles += uint64(gf.gpuMesh.Triangles())
			r.plan.Stats.Vertices += uint64(gf.gpuMesh.VertexCount())
		}
	}
	return nil
}

func (r *Renderer) hasVisibleFur() bool {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for fi := range he.furs {
			if he.furs[fi].visible {
				return true
			}
		}
	}
	return false
}

func (r *Renderer) drawFursOpaque(pass *gpu.RenderPass) {
	if !r.hasVisibleFur() {
		return
	}
	// Use the double-sided (CullNone) opaque pipeline with PBRParams.W == 0 so grazing ribbons are never culled and root surface normals stay unflipped.
	pipeID := DrawPipeline(Material{DoubleSided: true})
	pipe := r.pipes[r.shading][pipeID]
	if pipe == nil {
		return
	}
	pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
	pass.SetBindGroup(render3d.LightGroup, r.sceneGroup)
	pass.SetPipeline(pipe)
	fc := r.activeCapture()
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for fi := range he.furs {
			gf := &he.furs[fi]
			if !gf.visible || gf.gpuMesh == nil || gf.matGroup == nil || gf.draw.group == nil {
				continue
			}
			if fc != nil && !fc.RecordDraw(render3d.CapturedDraw{
				ObjectName:    gf.src.Object + ".fur",
				Mesh:          fmt.Sprintf("fur_strands#%d", gf.src.Strands.Count()),
				Material:      "fur_gradient",
				Shader:        "pbr",
				BlendState:    "opaque",
				DepthState:    "less/write",
				InstanceCount: 1,
				Triangles:     uint64(gf.gpuMesh.Triangles()),
				Vertices:      uint64(gf.gpuMesh.VertexCount()),
			}) {
				continue
			}
			pass.SetBindGroup(render3d.PBRDrawGroup, gf.draw.group)
			pass.SetBindGroup(BaseColorGroup, gf.matGroup)
			gf.gpuMesh.Draw(pass)
		}
	}
}

func (r *Renderer) recordFurShadows(pass *gpu.RenderPass, shadowMask uint32, draw func(*gpu.RenderPass, *render3d.GPUMesh, math3d.Mat4, render3d.ShadowMode) bool) {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for fi := range he.furs {
			gf := &he.furs[fi]
			if !gf.castShadow || gf.gpuMesh == nil {
				continue
			}
			if !render3d.LightMatchesLayer(shadowMask, gf.layer) {
				continue
			}
			// Ribbons face the camera rather than the light, so render them double-sided in shadow passes.
			draw(pass, gf.gpuMesh, math3d.Mat4Identity(), render3d.ShadowDoubleSided)
		}
	}
}
