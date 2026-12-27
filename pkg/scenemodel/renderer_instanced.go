package scenemodel

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// gpuInstancedPart is one part of an instanced drawable: its mesh and material slots, shared except for the morph mesh of a part with targets, and its draw uniform, drawn with the foliage pipelines for every instance in the drawable's instance buffers.
type gpuInstancedPart struct {
	part     *Part
	meshSlot uint32
	matSlot  uint32
	hasMesh  bool
	hasMat   bool
	// uvSet is the UV set the mesh holds as its vertex UVs (vertexUVSet).
	uvSet      uint8
	pipelineID uint32
	draw       partDraw
	// animBuf is the all-zero FoliageAnimUniform the foliage pipelines read, which leaves the instances undeformed by foliage wind and interactors.
	animBuf   *gpu.Buffer
	triangles uint32
	vertices  uint32
}

// gpuInstanced is the GPU state of a drawable with Instances in one handle. inst holds the instances whose world matrices keep the mesh's winding and mirrored those that reverse it, which draw with the clockwise mirroredPipeline variant of each part's pipeline.
type gpuInstanced struct {
	src    *Drawable
	objIdx uint64
	parts  []gpuInstancedPart
	// localBounds holds the drawable's parts at every instance in its node's space (instancedBounds), measured at setup and when the morph weights change so culling does not walk the instances every frame.
	localBounds math3d.AABB
	// morphGen is the drawable's morphGen its parts' morph meshes were last blended for (syncInstancedMorphs).
	morphGen uint64
	inst     *render3d.InstanceBuffer
	mirrored *render3d.InstanceBuffer
	count    uint32
	mirCount uint32
	// world is the node world matrix the instance buffers were last filled for; uploaded is false until the first fill.
	world      math3d.Mat4
	uploaded   bool
	visible    bool
	wasVisible bool
}

// setupHandleInstanced acquires the meshes and materials of instanced drawable d in handle slot and creates its draw uniforms and instance buffers, appending it to the handle's instanced drawables. On error it releases what it acquired for d.
func (r *Renderer) setupHandleInstanced(slot uint32, b *Built, d *Drawable, skyTex *gpu.Texture, allowAsync bool) error {
	if err := d.Instances.validate(); err != nil {
		return fmt.Errorf("scenemodel: object %q: %w", d.Object, err)
	}
	if err := r.ensureFoliageDrawLayout(); err != nil {
		return err
	}
	he := &r.handles[slot]
	ref := handleRef{slot: slot, gen: he.gen}
	pending := 0
	gi := gpuInstanced{src: d, objIdx: r.internObjectName(d.Object), parts: make([]gpuInstancedPart, 0, len(d.Parts)), morphGen: d.morphGen}
	fail := func(err error) error {
		r.releaseInstanced(&gi)
		return err
	}
	for pi := range d.Parts {
		p := &d.Parts[pi]
		if !p.meshKey.valid && b.Meshes > 0 && int(p.MeshID) >= b.Meshes {
			return fail(fmt.Errorf("scenemodel: object %q mesh ID %d is out of range for %d meshes", d.Object, p.MeshID, b.Meshes))
		}
		if !p.materialKey.valid && b.Materials > 0 && int(p.MaterialID) >= b.Materials {
			return fail(fmt.Errorf("scenemodel: object %q material ID %d is out of range for %d materials", d.Object, p.MaterialID, b.Materials))
		}
		gp := gpuInstancedPart{part: p, pipelineID: DrawPipeline(p.Material), uvSet: vertexUVSet(&p.Material), vertices: uint32(len(p.Mesh.Positions))}
		gp.triangles = uint32(len(p.Mesh.Indices) / 3)
		if len(p.Mesh.Indices) == 0 {
			gp.triangles = uint32(len(p.Mesh.Positions) / 3)
		}
		matSlot, matPending, err := r.acquireMaterial(d.Object, makeMaterialResKey(b, p.materialKey, p.MaterialID, &p.Material), &p.Material, ref, allowAsync)
		if err != nil {
			return fail(err)
		}
		if matPending {
			pending++
		}
		gp.matSlot, gp.hasMat = matSlot, true
		var meshSlot uint32
		if p.morph != nil {
			// The mesh is the drawable's own, since another drawable may draw the same MeshID at other weights. The instanced pipelines read no tangents, vertex colors or outline, so it goes without them.
			meshSlot, err = r.acquireMorphMesh(d.Object, *partMorph(p), d.morphWeights, p.Mesh, nil, false, false, nil, gp.uvSet)
		} else {
			var meshPending int
			meshSlot, meshPending, err = r.acquireMesh(d.Object, makeMeshResKey(b, p.meshKey, p.MeshID, false).withVertexUVSet(p), p.Mesh, nil, false, false, needsTangents(&p.Material), ref, allowAsync)
			pending += meshPending
		}
		if err != nil {
			r.releaseMaterial(matSlot)
			return fail(err)
		}
		gp.meshSlot, gp.hasMesh = meshSlot, true
		gi.parts = append(gi.parts, gp)
		last := &gi.parts[len(gi.parts)-1]
		u := drawUniform(d, p, d.EffectiveLightLayer(), 1)
		drawBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.instanced.draw.%d.%d", r.label, slot, pi),
			Size:     sceneDrawUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     encodeDrawUniform(&u, &p.Material, r.drawScratch[:]),
			Retained: r.opts.Retained,
		})
		if err != nil {
			return fail(fmt.Errorf("scenemodel: object %q instanced draw buffer: %w", d.Object, err))
		}
		last.draw.drawBuf = drawBuf
		r.residentBufferBytes += sceneDrawUniformSize
		probeBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.instanced.probe.%d.%d", r.label, slot, pi),
			Size:     render3d.ProbeIBLUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     r.probeScratch[:],
			Retained: r.opts.Retained,
		})
		if err != nil {
			return fail(fmt.Errorf("scenemodel: object %q instanced probe buffer: %w", d.Object, err))
		}
		last.draw.probeBuf = probeBuf
		r.residentBufferBytes += render3d.ProbeIBLUniformSize
		animBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.instanced.anim.%d.%d", r.label, slot, pi),
			Size:     foliageAnimUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     make([]byte, foliageAnimUniformSize),
			Retained: r.opts.Retained,
		})
		if err != nil {
			return fail(fmt.Errorf("scenemodel: object %q instanced anim buffer: %w", d.Object, err))
		}
		last.animBuf = animBuf
		r.residentBufferBytes += foliageAnimUniformSize
		if err := r.rebindFoliageDraw(&last.draw, last.animBuf, r.dummyCube.Texture(), r.dummyCube.Texture(), skyTex); err != nil {
			return fail(fmt.Errorf("scenemodel: object %q instanced draw bind group: %w", d.Object, err))
		}
	}
	gi.localBounds = r.instancedBounds(&gi)
	inst, err := render3d.NewInstanceBuffer(nil, r.dev, render3d.InstanceBufferOptions{
		Label:    fmt.Sprintf("%s.instanced.%d.%s", r.label, slot, d.Object),
		Capacity: max(1, len(d.Instances.Transforms)),
		Retained: r.opts.Retained,
	})
	if err != nil {
		return fail(fmt.Errorf("scenemodel: object %q instance buffer: %w", d.Object, err))
	}
	gi.inst = inst
	he.instanced = append(he.instanced, gi)
	he.pending += pending
	return nil
}

// instancedBounds returns the bounds of gi's parts, at the weights their morph meshes hold, placed at every instance, in the space of the drawable's node.
func (r *Renderer) instancedBounds(gi *gpuInstanced) math3d.AABB {
	local := math3d.AABBEmpty()
	for i := range gi.parts {
		gp := &gi.parts[i]
		if sm := r.meshes[gp.meshSlot]; sm != nil && sm.morph != nil {
			local = local.Union(sm.morph.Bounds())
			continue
		}
		local = local.Union(gp.part.Mesh.Bounds())
	}
	return gi.src.Instances.bounds(local)
}

// syncInstancedMorphs gives the morph meshes of he's instanced drawables their drawable's current weights, which all of its instances share, measures the bounds again when they changed, and with writeGPU uploads the blended vertices. Every pass that draws instances draws from these meshes.
func (r *Renderer) syncInstancedMorphs(he *handleEntry, writeGPU bool) {
	for ii := range he.instanced {
		gi := &he.instanced[ii]
		changed := gi.morphGen != gi.src.morphGen
		for pi := range gi.parts {
			sm := r.meshes[gi.parts[pi].meshSlot]
			if sm == nil || sm.morph == nil {
				continue
			}
			if changed {
				r.morphedParts++
				_ = sm.morph.SetWeights(gi.src.morphWeights)
			}
			if writeGPU {
				sm.morph.Update(r.dev)
			}
		}
		if changed {
			gi.morphGen = gi.src.morphGen
			gi.localBounds = r.instancedBounds(gi)
		}
	}
}

// releaseInstanced releases the GPU resources and the shared mesh and material references of gi.
func (r *Renderer) releaseInstanced(gi *gpuInstanced) {
	for i := range gi.parts {
		gp := &gi.parts[i]
		if gp.draw.group != nil {
			_ = gp.draw.group.Close()
			gp.draw.group = nil
		}
		for _, buf := range []**gpu.Buffer{&gp.draw.drawBuf, &gp.draw.probeBuf, &gp.animBuf} {
			if *buf == nil {
				continue
			}
			if sz := (*buf).Size(); r.residentBufferBytes >= sz {
				r.residentBufferBytes -= sz
			} else {
				r.residentBufferBytes = 0
			}
			_ = (*buf).Close()
			*buf = nil
		}
		if gp.hasMesh {
			r.releaseMesh(gp.meshSlot, false)
			gp.hasMesh = false
		}
		if gp.hasMat {
			r.releaseMaterial(gp.matSlot)
			gp.hasMat = false
		}
	}
	for _, buf := range []**render3d.InstanceBuffer{&gi.inst, &gi.mirrored} {
		if *buf != nil {
			_ = (*buf).Close()
			*buf = nil
		}
	}
	gi.count, gi.mirCount = 0, 0
}

// releaseHandleInstanced releases every instanced drawable of he.
func (r *Renderer) releaseHandleInstanced(he *handleEntry) {
	for i := range he.instanced {
		r.releaseInstanced(&he.instanced[i])
	}
	clear(he.instanced)
	he.instanced = he.instanced[:0]
}

// uploadInstances fills gi's instance buffers with its instances placed at world, splitting those whose matrices mirror the mesh's winding into gi.mirrored. Each instance's custom value is (1, 0, 0, 0): the foliage shaders read its x as the distance fade, which must be 1 to draw the instance whole, and y, z and w as wind phase and position, which the all-zero animation uniform leaves unused.
func (r *Renderer) uploadInstances(gi *gpuInstanced, world math3d.Mat4) error {
	in := gi.src.Instances
	r.instMatScratch = r.instMatScratch[:0]
	r.instMirMatScratch = r.instMirMatScratch[:0]
	r.instColorScratch = in.colors(r.instColorScratch)
	colors := r.instColorScratch
	r.instKeepColorScratch = r.instKeepColorScratch[:0]
	r.instMirColorScratch = r.instMirColorScratch[:0]
	for i := range in.Transforms {
		m := world.Mul(in.Matrix(i))
		if m.Mat3().Det() < 0 {
			r.instMirMatScratch = append(r.instMirMatScratch, m)
			if colors != nil {
				r.instMirColorScratch = append(r.instMirColorScratch, colors[i])
			}
			continue
		}
		r.instMatScratch = append(r.instMatScratch, m)
		if colors != nil {
			r.instKeepColorScratch = append(r.instKeepColorScratch, colors[i])
		}
	}
	var keepColors, mirColors []core.Color
	if colors != nil {
		keepColors, mirColors = r.instKeepColorScratch, r.instMirColorScratch
	}
	r.instCustomScratch = r.instCustomScratch[:0]
	for range max(len(r.instMatScratch), len(r.instMirMatScratch)) {
		r.instCustomScratch = append(r.instCustomScratch, math3d.Vec4{X: 1})
	}
	if err := gi.inst.Upload(r.instMatScratch, keepColors, r.instCustomScratch[:len(r.instMatScratch)]); err != nil {
		return err
	}
	gi.count = gi.inst.Count()
	gi.mirCount = 0
	if len(r.instMirMatScratch) > 0 {
		if gi.mirrored == nil {
			buf, err := render3d.NewInstanceBuffer(nil, r.dev, render3d.InstanceBufferOptions{
				Label:    fmt.Sprintf("%s.instanced.mirrored.%s", r.label, gi.src.Object),
				Capacity: len(r.instMirMatScratch),
				Retained: r.opts.Retained,
			})
			if err != nil {
				return err
			}
			gi.mirrored = buf
		}
		if err := gi.mirrored.Upload(r.instMirMatScratch, mirColors, r.instCustomScratch[:len(r.instMirMatScratch)]); err != nil {
			return err
		}
		gi.mirCount = gi.mirrored.Count()
	}
	gi.world, gi.uploaded = world, true
	return nil
}

// prepareInstanced culls each instanced drawable of the active handles as a whole, by its node, the view's layerMask and the bounds of its parts at every instance, refills its instance buffers when its node moved, writes its parts' draw and probe uniforms, makes the pipelines they draw with in the current shading and counts their draws.
func (r *Renderer) prepareInstanced(cam *scene3d.Camera, layerMask uint32, probeSet render3d.ReflectionProbeSet, skyCube *render3d.GPUCubemap, skyTex *gpu.Texture, envIBL float32, writeGPU bool) error {
	frustum := cam.Frustum()
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			gi.visible = false
			d := gi.src
			if d == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() || !d.Shadow.DrawsMain() {
				gi.wasVisible = false
				continue
			}
			world := d.Node.WorldMatrix()
			layer := render3d.EffectiveLayer(d.Node.Layer)
			if !mat4Finite(world) || layer&layerMask == 0 {
				gi.wasVisible = false
				continue
			}
			worldBounds := gi.localBounds.Transform(world)
			cullBounds := worldBounds
			if m := d.ExtraCullMargin; m > 0 {
				cullBounds.Min = cullBounds.Min.Sub(math3d.Vec3{X: m, Y: m, Z: m})
				cullBounds.Max = cullBounds.Max.Add(math3d.Vec3{X: m, Y: m, Z: m})
			}
			if worldBounds.Empty() || !nodeEffectiveSkipFrustumCull(d.Node) && !frustum.IntersectsAABB(cullBounds) {
				gi.wasVisible = false
				continue
			}
			fade := float32(1)
			if d.VisibilityRange.Active() {
				var vis bool
				vis, fade = d.VisibilityRange.Evaluate(worldBounds.Center().Sub(cam.Pos).Len(), gi.wasVisible)
				if !vis {
					gi.wasVisible = false
					continue
				}
			}
			gi.visible, gi.wasVisible = true, true

			if writeGPU && (!gi.uploaded || world != gi.world) {
				if err := r.uploadInstances(gi, world); err != nil {
					return fmt.Errorf("scenemodel: upload instances of %q: %w", d.Object, err)
				}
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
				sh = r.built.Environment.IBLIrradiance.Scale(envIBL)
			}
			pu := render3d.NewProbeIBLUniform(sh, blend, skyCube, 1)
			pu.SkyWeight *= envIBL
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
			probeEncoded := pu.Encode(r.probeScratch[:])

			for pi := range gi.parts {
				gp := &gi.parts[pi]
				if err := r.ensureFoliagePipelines(r.shading, gi.pipelineIDs(gp)...); err != nil {
					return err
				}
				u := drawUniform(d, gp.part, d.EffectiveLightLayer(), fade)
				drawEncoded := encodeDrawUniform(&u, &gp.part.Material, r.drawScratch[:])
				r.tagDecalOwner(drawEncoded, d.Object, he.isBase)
				if err := r.rebindFoliageDraw(&gp.draw, gp.animBuf, tex0, tex1, skyTex); err != nil {
					return fmt.Errorf("scenemodel: bind probes for instanced %q: %w", d.Object, err)
				}
				if writeGPU {
					r.dev.WriteBuffer(gp.draw.drawBuf, 0, drawEncoded)
					r.dev.WriteBuffer(gp.draw.probeBuf, 0, probeEncoded)
				}
				for _, n := range [2]uint32{gi.count, gi.mirCount} {
					if n == 0 {
						continue
					}
					if gp.part.Material.AlphaMode == render3d.AlphaBlend {
						r.plan.Stats.TransparentDraws++
					} else {
						r.plan.Stats.OpaqueDraws++
					}
					r.plan.Stats.InstancedBatches++
					r.plan.Stats.TotalDrawCalls++
					r.plan.Stats.Triangles += uint64(gp.triangles) * uint64(n)
					r.plan.Stats.Vertices += uint64(gp.vertices) * uint64(n)
				}
			}
		}
	}
	return nil
}

// pipelineIDs returns the foliage pipeline IDs part gp of gi draws with this frame: its DrawPipeline ID for the instances that keep their winding and that ID with mirroredPipeline for the mirrored ones.
func (gi *gpuInstanced) pipelineIDs(gp *gpuInstancedPart) []int {
	switch {
	case gi.count > 0 && gi.mirCount > 0:
		return []int{int(gp.pipelineID), int(gp.pipelineID | mirroredPipeline)}
	case gi.mirCount > 0:
		return []int{int(gp.pipelineID | mirroredPipeline)}
	case gi.count > 0:
		return []int{int(gp.pipelineID)}
	}
	return nil
}

// ensureInstancedPipelines makes the foliage pipelines of shading s that the instanced drawables of the active handles drew with in the last Prepare, so Draw can record them in s before the next one.
func (r *Renderer) ensureInstancedPipelines(s Shading) error {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			for pi := range gi.parts {
				if err := r.ensureFoliagePipelines(s, gi.pipelineIDs(&gi.parts[pi])...); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// hasInstanced reports whether Prepare planned an instanced drawable part that is alpha blended (transparent) or not.
func (r *Renderer) hasInstanced(transparent bool) bool {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			if !gi.visible || gi.count+gi.mirCount == 0 {
				continue
			}
			for pi := range gi.parts {
				if (gi.parts[pi].part.Material.AlphaMode == render3d.AlphaBlend) == transparent {
					return true
				}
			}
		}
	}
	return false
}

// instancedReady returns the shared mesh and material part gp draws with, or false when either is missing, still uploading or has a custom shader, which the instanced pipelines cannot draw.
func (r *Renderer) instancedReady(gp *gpuInstancedPart) (*sharedMesh, *sharedMaterial, bool) {
	if int(gp.matSlot) >= len(r.materials) || int(gp.meshSlot) >= len(r.meshes) || gp.draw.group == nil {
		return nil, nil, false
	}
	mat, mesh := r.materials[gp.matSlot], r.meshes[gp.meshSlot]
	if mat == nil || mat.group == nil || mat.custom != nil || mesh == nil || mesh.gpu == nil {
		return nil, nil, false
	}
	return mesh, mat, true
}

// drawInstanced records the alpha-blended (transparent) or the other parts of the visible instanced drawables, one instanced draw call per part for the instances that keep their winding and one for the mirrored ones.
func (r *Renderer) drawInstanced(pass *gpu.RenderPass, transparent bool) {
	boundHeader := false
	var curPipe *gpu.Pipeline
	fc := r.activeCapture()
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			if !gi.visible {
				continue
			}
			for pi := range gi.parts {
				gp := &gi.parts[pi]
				if (gp.part.Material.AlphaMode == render3d.AlphaBlend) != transparent {
					continue
				}
				mesh, mat, ok := r.instancedReady(gp)
				if !ok {
					continue
				}
				for _, batch := range [2]struct {
					buf   *render3d.InstanceBuffer
					count uint32
					id    uint32
				}{{gi.inst, gi.count, gp.pipelineID}, {gi.mirrored, gi.mirCount, gp.pipelineID | mirroredPipeline}} {
					pipe := r.foliagePipes[r.shading][batch.id]
					if batch.count == 0 || pipe == nil {
						continue
					}
					if fc != nil && !fc.RecordDraw(render3d.CapturedDraw{
						ObjectName:    gi.src.Object,
						Mesh:          fmt.Sprintf("mesh#%d", gp.part.MeshID),
						Material:      gp.part.MaterialExportName(),
						Shader:        "pbr_instanced",
						PipelineKey:   fmt.Sprintf("instanced.%d", batch.id),
						BlendState:    drawBlendMode(gp.part.Material).String(),
						InstanceCount: int(batch.count),
						Triangles:     uint64(gp.triangles) * uint64(batch.count),
						Vertices:      uint64(gp.vertices) * uint64(batch.count),
					}) {
						continue
					}
					if !boundHeader {
						pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
						pass.SetBindGroup(render3d.LightGroup, r.sceneGroup)
						boundHeader = true
					}
					if pipe != curPipe {
						curPipe = pipe
						pass.SetPipeline(pipe)
					}
					pass.SetBindGroup(render3d.PBRDrawGroup, gp.draw.group)
					pass.SetBindGroup(BaseColorGroup, mat.group)
					mesh.gpu.DrawInstanced(pass, batch.buf, 0, batch.count)
				}
			}
		}
	}
}

// drawInstancedDepth records the opaque, cutout and alpha-hashed instanced drawable parts into the SSAO depth prepass with the foliage depth pipelines, a mirrored batch with the opposite face culled.
func (r *Renderer) drawInstancedDepth(pass *gpu.RenderPass) {
	bound := false
	var curPipe *gpu.Pipeline
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			if !gi.visible {
				continue
			}
			for pi := range gi.parts {
				gp := &gi.parts[pi]
				m := &gp.part.Material
				if m.AlphaMode == render3d.AlphaBlend || ssaoDepthSkipsDraw(gp.pipelineID) {
					continue
				}
				mesh, mat, ok := r.instancedReady(gp)
				if !ok {
					continue
				}
				masked := m.AlphaMode == render3d.AlphaMask || m.AlphaHash
				for _, batch := range [2]struct {
					buf      *render3d.InstanceBuffer
					count    uint32
					mirrored bool
				}{{gi.inst, gi.count, false}, {gi.mirrored, gi.mirCount, true}} {
					if batch.count == 0 {
						continue
					}
					cullID := instancedDepthCullIndex(gp.pipelineID, batch.mirrored)
					pipe := r.foliageDepthPipes[cullID]
					if masked {
						pipe = r.foliageDepthMaskPipes[cullID]
					}
					if pipe == nil {
						continue
					}
					if !bound {
						pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
						bound = true
					}
					if pipe != curPipe {
						curPipe = pipe
						pass.SetPipeline(pipe)
					}
					pass.SetBindGroup(1, gp.draw.group)
					if masked {
						pass.SetBindGroup(2, mat.group)
					}
					mesh.gpu.DrawInstanced(pass, batch.buf, 0, batch.count)
					r.countDepthPrepass(uint64(mesh.gpu.Triangles())*uint64(batch.count), uint64(mesh.gpu.VertexCount())*uint64(batch.count))
				}
			}
		}
	}
}

// instancedDepthCullIndex returns the foliage depth prepass pipeline index (ssaoCullIndex) an instanced part of PipelineID id draws with: for mirrored instances, whose winding is reversed under the counter-clockwise depth pipelines, back and front culling swap.
func instancedDepthCullIndex(id uint32, mirrored bool) int {
	c := ssaoCullIndex(id)
	if mirrored && c != 1 {
		c = 2 - c
	}
	return c
}

// instancedDepthMasks returns the foliage depth prepass pipelines (bits of ssaoCullIndex) the visible instanced drawables need, solid and alpha-masked.
func (r *Renderer) instancedDepthMasks() (solid, masked uint8) {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			if !gi.visible {
				continue
			}
			for pi := range gi.parts {
				gp := &gi.parts[pi]
				m := &gp.part.Material
				if m.AlphaMode == render3d.AlphaBlend || ssaoDepthSkipsDraw(gp.pipelineID) {
					continue
				}
				var bits uint8
				if gi.count > 0 {
					bits |= 1 << instancedDepthCullIndex(gp.pipelineID, false)
				}
				if gi.mirCount > 0 {
					bits |= 1 << instancedDepthCullIndex(gp.pipelineID, true)
				}
				if m.AlphaMode == render3d.AlphaMask || m.AlphaHash {
					masked |= bits
				} else {
					solid |= bits
				}
			}
		}
	}
	return solid, masked
}
