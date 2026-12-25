package scenemodel

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// runInScope executes fn with sc as the active NSGo scope owner when sc is
// non-nil, ensuring any GPU pipelines, layouts, or passes created during
// pre-warming bind to the Renderer's owning scope rather than any transient
// enclosing reactive Effect or Dynamic computation scope.
func runInScope(sc *core.Scope, fn func()) {
	if sc == nil {
		fn()
		return
	}
	sc.Run(fn)
}

// PipelineDeriveOptions configures static pipeline variant derivation in DerivePipelineManifest.
type PipelineDeriveOptions struct {
	// AppKey optionally populates PipelineManifest.AppKey.
	AppKey string
	// Built optionally includes already-built runtime scenes or prefabs (covering
	// glTF meshes, vertex colors, tangents, skins, lightmaps, emitters, labels, and sprites).
	Built []*Built
	// Emitters optionally includes external 3D particle emitters passed to Renderer.SetParticles3D.
	Emitters []*particles.Emitter3D
	// ParticleConfigs optionally includes standalone *.particles3d.yaml configurations
	// so non-flipbook textured quad draw passes warm the textured particle pipeline.
	ParticleConfigs []particles.Emitter3DConfig
	// Assets optionally resolves material and particles3d paths referenced from SceneDoc objects.
	Assets ModelResolver
	// Shadings lists the renderer Shading modes to emit variants for; empty defaults to [ShadingLit].
	Shadings []Shading
	// ColorFormat, DepthFormat, SampleCount, and LinearOutput optionally tag derived
	// variants with target pipeline state; zero values stay wildcard/renderer-default.
	ColorFormat  gpu.TextureFormat
	DepthFormat  gpu.TextureFormat
	SampleCount  int
	LinearOutput bool
	// IncludeMirrored additionally emits clockwise front-face (negative-scale) variants.
	IncludeMirrored bool
	// IncludeSSAO emits SSAO depth-prepass variants even when no input scene sets environment.ssao.
	IncludeSSAO bool
}

// RecordPipelineManifest enables continuous variant recording on r (across subsequent
// Prepare, Draw, RecordScene, and SetShading calls), snapshots every pipeline variant
// currently compiled on r, and returns a deduplicated, canonically sorted copy of the
// recorded manifest.
func (r *Renderer) RecordPipelineManifest() *render3d.PipelineManifest {
	if r == nil || r.closed || r.cam == nil {
		return render3d.NewPipelineManifest()
	}
	r.recordingManifest = true
	if r.recordedManifest == nil {
		r.recordedManifest = render3d.NewPipelineManifest()
	}
	r.captureCompiledVariants()
	out := r.recordedManifest.Clone()
	out.Sort()
	return out
}

// PipelineManifest returns a deduplicated, canonically sorted copy of all pipeline
// variants recorded on r (including any pipelines compiled on r up to this call).
func (r *Renderer) PipelineManifest() *render3d.PipelineManifest {
	if r == nil || r.closed || r.cam == nil {
		return render3d.NewPipelineManifest()
	}
	if r.recordedManifest == nil {
		r.recordedManifest = render3d.NewPipelineManifest()
	}
	r.captureCompiledVariants()
	out := r.recordedManifest.Clone()
	out.Sort()
	return out
}

func (r *Renderer) addRecordedVariant(v render3d.PipelineVariant) {
	if r.recordedManifest == nil {
		r.recordedManifest = render3d.NewPipelineManifest()
	}
	if r.recordedKeys == nil {
		r.recordedKeys = make(map[string]struct{})
	}
	c := v.Canonical()
	key := c.Key()
	if _, exists := r.recordedKeys[key]; exists {
		return
	}
	r.recordedKeys[key] = struct{}{}
	r.recordedManifest.Variants = append(r.recordedManifest.Variants, c)
}

// captureCompiledVariants inspects r's compiled pipeline tables and adds their
// canonical PipelineVariant descriptions into r.recordedManifest.
func (r *Renderer) captureCompiledVariants() {
	if r == nil || r.closed || r.cam == nil {
		return
	}
	if r.recordedManifest == nil {
		r.recordedManifest = render3d.NewPipelineManifest()
	}
	depthFmt := render3d.PipelineDepthFormatName(r.effectiveDepthFormat())

	// Map base pipeline pointers so Material.Blend variants in r.blendPipes resolve accurately.
	type baseInfo struct {
		variant render3d.PipelineVariant
	}
	baseByPtr := make(map[*gpu.Pipeline]baseInfo)

	addBase := func(p *gpu.Pipeline, v render3d.PipelineVariant) {
		if p == nil {
			return
		}
		r.addRecordedVariant(v)
		baseByPtr[p] = baseInfo{variant: v}
	}

	makePartVariant := func(kind render3d.PipelineKind, s Shading, id uint32, colored, normalMapped bool, extraFeats ...string) render3d.PipelineVariant {
		cull, depth := pipelineState(int(id), r.effectiveDepthFormat())
		v := render3d.PipelineVariant{
			Kind:         kind,
			Shading:      shadingManifestName(s),
			Blend:        "opaque",
			Cull:         cullManifestName(cull),
			FrontFace:    "ccw",
			DepthCompare: compareManifestName(depth.DepthCompare),
			SampleCount:  r.sampleCountFor(s),
			ColorFormat:  render3d.PipelineColorFormatName(r.colorFormatFor(s)),
			DepthFormat:  depthFmt,
			LinearOutput: r.opts.LinearOutput && s == ShadingLit,
		}
		if id&mirroredPipeline != 0 {
			v.FrontFace = "cw"
		}
		if id&2 != 0 {
			v.Blend = "alpha"
		}
		dw := depth.DepthWrite
		v.DepthWrite = &dw
		if kind == render3d.PipelineKindSkinned {
			v.VertexAttributes = append(v.VertexAttributes, "skinned")
		}
		if colored {
			v.VertexAttributes = append(v.VertexAttributes, "colored")
		}
		if normalMapped {
			v.VertexAttributes = append(v.VertexAttributes, "tangents")
		}
		if id&1 != 0 && id&cullFrontPipeline == 0 {
			v.MaterialFeatures = append(v.MaterialFeatures, "double_sided")
		}
		if id&2 != 0 {
			v.MaterialFeatures = append(v.MaterialFeatures, "alpha_blend")
		}
		if s == ShadingLit && id&unlitPipeline != 0 {
			v.MaterialFeatures = append(v.MaterialFeatures, "unlit_material")
		}
		v.MaterialFeatures = append(v.MaterialFeatures, extraFeats...)
		return v
	}

	// Standard and vertex-colored mesh pipelines per shading.
	for s := Shading(0); s < shadingCount; s++ {
		for id := uint32(0); id < pipelineIDs; id++ {
			if p := r.pipes[s][id]; p != nil {
				addBase(p, makePartVariant(render3d.PipelineKindMesh, s, id, false, false))
			}
			if p := r.coloredPipes[s][id]; p != nil {
				addBase(p, makePartVariant(render3d.PipelineKindMesh, s, id, true, false))
			}
		}
		// Inverted-hull outline pipelines (lit and unlit shadings only).
		if int(s) < len(r.outlinePipes) {
			for variant := range len(r.outlinePipes[s]) {
				if r.outlinePipes[s][variant] != nil {
					ff := "ccw"
					if variant == 1 {
						ff = "cw"
					}
					dw := true
					v := render3d.PipelineVariant{
						Kind:         render3d.PipelineKindOutline,
						Shading:      shadingManifestName(s),
						Blend:        "opaque",
						Cull:         "front",
						FrontFace:    ff,
						DepthWrite:   &dw,
						DepthCompare: "less_equal",
						SampleCount:  r.opts.SampleCount,
						ColorFormat:  render3d.PipelineColorFormatName(r.effectiveColorFormat()),
						DepthFormat:  depthFmt,
						LinearOutput: r.opts.LinearOutput && s == ShadingLit,
					}
					r.addRecordedVariant(v)
					if r.clip.skinned[r.outlinePipes[s][variant]] != nil {
						v.VertexAttributes = []string{"skinned"}
						r.addRecordedVariant(v)
					}
				}
			}
		}
	}

	// Lit-only compact pipeline families (indexed by litPipeIndex).
	litIDFromIdx := func(idx int) uint32 {
		g := idx >> 2
		sub := idx & 3
		return uint32(g<<3 | sub)
	}
	for idx := range litPipelineIDs {
		id := litIDFromIdx(idx)
		if p := r.normalPipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, false, true))
		}
		if p := r.normalColoredPipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, true, true))
		}
		if p := r.lmPipes[idx]; p != nil {
			v := makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, false, false, "lightmap")
			v.VertexAttributes = append(v.VertexAttributes, "uv2")
			addBase(p, v)
		}
		if p := r.lmColoredPipes[idx]; p != nil {
			v := makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, true, false, "lightmap")
			v.VertexAttributes = append(v.VertexAttributes, "uv2")
			addBase(p, v)
		}
		if p := r.featurePipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, false, false, "rim"))
		}
		if p := r.featureColoredPipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, true, false, "rim"))
		}
		if p := r.featureNormalPipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, false, true, "rim"))
		}
		if p := r.featureNormalColoredPipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, true, true, "rim"))
		}
		for fv := range 4 {
			colored, normal := fv&1 != 0, fv&2 != 0
			if p := r.featureLobePipes[fv][idx]; p != nil {
				addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, colored, normal, "sheen", "lobe_maps"))
			}
			if p := r.featureLobePipes[featureLobeVariant(colored, normal, true)][idx]; p != nil {
				addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, colored, normal, "sheen", "lobe_maps", "specular"))
			}
			if p := r.clearcoatPipes[fv][idx]; p != nil {
				addBase(p, makePartVariant(render3d.PipelineKindMesh, ShadingLit, id, colored, normal, "clearcoat", "clearcoat_maps"))
			}
		}
		for c := range 2 {
			colored := c == 1
			if p := r.toonPipes[c][idx]; p != nil {
				v := makePartVariant(render3d.PipelineKindToon, ShadingLit, id, colored, false)
				addBase(p, v)
				if sp := r.clip.skinned[p]; sp != nil {
					v = v.Clone()
					v.VertexAttributes = append(v.VertexAttributes, "skinned")
					addBase(sp, v)
				}
			}
			if p := r.mtoonPipes[c][idx]; p != nil {
				v := makePartVariant(render3d.PipelineKindToon, ShadingLit, id, colored, false, "mtoon")
				addBase(p, v)
				if sp := r.clip.skinned[p]; sp != nil {
					v = v.Clone()
					v.VertexAttributes = append(v.VertexAttributes, "skinned")
					addBase(sp, v)
				}
			}
		}
	}

	// GPU-skinned pipelines.
	for s := Shading(0); s < shadingCount; s++ {
		for id := uint32(0); id < pipelineIDs; id++ {
			if p := r.gpuSkin.pipes[s][id]; p != nil {
				addBase(p, makePartVariant(render3d.PipelineKindSkinned, s, id, false, false))
			}
			if p := r.gpuSkin.coloredPipes[s][id]; p != nil {
				addBase(p, makePartVariant(render3d.PipelineKindSkinned, s, id, true, false))
			}
		}
	}
	for idx := range litPipelineIDs {
		id := litIDFromIdx(idx)
		if p := r.gpuSkin.normalPipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindSkinned, ShadingLit, id, false, true))
		}
		if p := r.gpuSkin.normalColoredPipes[idx]; p != nil {
			addBase(p, makePartVariant(render3d.PipelineKindSkinned, ShadingLit, id, true, true))
		}
	}
	for idx := range 4 {
		if r.gpuSkin.dirShadowPipes[idx] != nil || r.gpuSkin.spotShadowPipes[idx] != nil || r.gpuSkin.pointShadowPipes[idx] != nil {
			cull := "back"
			if idx&1 != 0 {
				cull = "none"
			}
			ff := "ccw"
			if idx&2 != 0 {
				ff = "cw"
			}
			dw := true
			r.addRecordedVariant(render3d.PipelineVariant{
				Kind:             render3d.PipelineKindShadow,
				VertexAttributes: []string{"skinned"},
				Cull:             cull,
				FrontFace:        ff,
				DepthWrite:       &dw,
				DepthCompare:     "less",
				DepthFormat:      "Depth32Float",
			})
		}
	}
	if r.gpuSkin.csmShadowPipe != nil {
		dw := true
		r.addRecordedVariant(render3d.PipelineVariant{
			Kind:             render3d.PipelineKindShadow,
			VertexAttributes: []string{"skinned"},
			MaterialFeatures: []string{"csm"},
			Cull:             "none",
			FrontFace:        "ccw",
			DepthWrite:       &dw,
			DepthCompare:     "less",
			DepthFormat:      "Depth32Float",
		})
	}

	// Custom Material.Blend variants (additive, multiply, screen).
	for key, p := range r.blendPipes {
		if p == nil {
			continue
		}
		if info, ok := baseByPtr[key.base]; ok {
			v := info.variant.Clone()
			v.Blend = materialBlendManifestName(key.blend)
			r.addRecordedVariant(v)
		}
	}

	// Transmissive pipelines.
	for id, p := range r.transPipes {
		if p == nil {
			continue
		}
		v := makePartVariant(render3d.PipelineKindTransmission, ShadingLit, uint32(id), false, false, "transmission")
		v.ColorFormat = render3d.PipelineColorFormatName(r.effectiveColorFormat())
		v.SampleCount = r.opts.SampleCount
		r.addRecordedVariant(v)
	}

	// Particle pipelines (record Shading so bloom-enabled renderers distinguish lit HDR vs unlit targets).
	inferTargetShading := func(colorFmt gpu.TextureFormat, sampleCount int) string {
		if r.bloomPost != nil && (colorFmt != r.colorFormatFor(ShadingLit) || sampleCount != r.sampleCountFor(ShadingLit)) {
			return "unlit"
		}
		return "lit"
	}
	for key, p := range r.particlePipes {
		if p == nil {
			continue
		}
		dw := key.depthWrite
		var feats []string
		if key.textured {
			feats = append(feats, "textured")
		}
		if key.flipbook {
			feats = append(feats, "flipbook")
		}
		if key.hdr {
			feats = append(feats, "hdr")
		}
		r.addRecordedVariant(render3d.PipelineVariant{
			Kind:             render3d.PipelineKindParticle,
			Shading:          inferTargetShading(key.colorFormat, key.sampleCount),
			MaterialFeatures: feats,
			Blend:            particleBlendManifestName(key.blend),
			Cull:             "none",
			FrontFace:        "ccw",
			DepthWrite:       &dw,
			DepthCompare:     "less_equal",
			SampleCount:      key.sampleCount,
			ColorFormat:      render3d.PipelineColorFormatName(key.colorFormat),
			DepthFormat:      depthFmt,
		})
	}

	// Billboard (label3d / sprite3d) pipelines.
	for key, p := range r.billboardPipes {
		if p == nil {
			continue
		}
		dw := false
		feat := "sprite"
		if key.text {
			feat = "text"
		}
		shading := inferTargetShading(key.colorFormat, key.sampleCount)
		if r.opts.LinearOutput && !key.linear {
			shading = "unlit"
		}
		r.addRecordedVariant(render3d.PipelineVariant{
			Kind:             render3d.PipelineKindBillboard,
			Shading:          shading,
			MaterialFeatures: []string{feat, "double_sided", "alpha_blend"},
			Blend:            "alpha",
			Cull:             "none",
			FrontFace:        "ccw",
			DepthWrite:       &dw,
			DepthCompare:     "less",
			SampleCount:      key.sampleCount,
			ColorFormat:      render3d.PipelineColorFormatName(key.colorFormat),
			DepthFormat:      depthFmt,
			LinearOutput:     key.linear,
		})
	}

	// SSAO / depth prepass pipelines (mesh, foliage instanced, terrain).
	cullNames := [3]string{"back", "none", "front"}
	recordDepthSet := func(pipes *[6]*gpu.Pipeline, colored, masked bool) {
		for id, p := range pipes {
			if p == nil {
				continue
			}
			ff := "ccw"
			if id >= 3 {
				ff = "cw"
			}
			dw := true
			v := render3d.PipelineVariant{
				Kind:         render3d.PipelineKindSSAO,
				Cull:         cullNames[id%3],
				FrontFace:    ff,
				DepthWrite:   &dw,
				DepthCompare: "less",
				SampleCount:  1,
				DepthFormat:  "Depth32Float",
			}
			if colored {
				v.VertexAttributes = []string{"colored"}
			}
			if masked {
				v.MaterialFeatures = []string{"alpha_mask"}
			}
			r.addRecordedVariant(v)
		}
	}
	recordDepthSet(&r.depthPipes, false, false)
	recordDepthSet(&r.depthMaskPipes, false, true)
	recordDepthSet(&r.depthColoredPipes, true, false)
	recordDepthSet(&r.depthColoredMaskPipes, true, true)
	recordFoliageDepthSet := func(pipes *[3]*gpu.Pipeline, masked bool) {
		for id, p := range pipes {
			if p == nil {
				continue
			}
			dw := true
			v := render3d.PipelineVariant{
				Kind:             render3d.PipelineKindSSAO,
				VertexAttributes: []string{"instanced"},
				Cull:             cullNames[id],
				FrontFace:        "ccw",
				DepthWrite:       &dw,
				DepthCompare:     "less",
				SampleCount:      1,
				DepthFormat:      "Depth32Float",
			}
			if masked {
				v.MaterialFeatures = []string{"alpha_mask"}
			}
			r.addRecordedVariant(v)
		}
	}
	recordFoliageDepthSet(&r.foliageDepthPipes, false)
	recordFoliageDepthSet(&r.foliageDepthMaskPipes, true)
	if r.ssaoPass != nil || r.terrainDepthPipe != nil {
		dw := true
		r.addRecordedVariant(render3d.PipelineVariant{
			Kind:         render3d.PipelineKindSSAO,
			Cull:         "back",
			FrontFace:    "ccw",
			DepthWrite:   &dw,
			DepthCompare: "less",
			SampleCount:  1,
			DepthFormat:  "Depth32Float",
		})
	}

	if r.bloomPost != nil {
		r.addRecordedVariant(render3d.PipelineVariant{
			Kind:         render3d.PipelineKindPost,
			SampleCount:  r.opts.SampleCount,
			ColorFormat:  render3d.PipelineColorFormatName(r.effectiveColorFormat()),
			LinearOutput: r.opts.LinearOutput,
		})
	}
}

// DerivePipelineManifest statically derives the GPU pipeline variants required by
// scenes, prefabs, standalone material files, built scenes/prefabs, and emitters
// without requiring a live GPU or gameplay walkthrough.
func DerivePipelineManifest(scenes, prefabs []*sceneformat.SceneDoc, materials []*resource.Material, opts PipelineDeriveOptions) *render3d.PipelineManifest {
	m := render3d.NewPipelineManifest()
	m.AppKey = opts.AppKey

	shadings := opts.Shadings
	if len(shadings) == 0 {
		shadings = []Shading{ShadingLit}
	}
	colorFmt := render3d.PipelineColorFormatName(opts.ColorFormat)
	depthFmt := render3d.PipelineDepthFormatName(opts.DepthFormat)
	sampleCount := opts.SampleCount
	linearOutput := opts.LinearOutput

	hasSSAO := opts.IncludeSSAO
	hasMasked := false
	hasColored := false
	hasMirrored := opts.IncludeMirrored

	var matResolver sceneformat.MaterialResolver
	if opts.Assets != nil {
		matResolver, _ = opts.Assets.(sceneformat.MaterialResolver)
	}
	var partResolver Particles3DResolver
	if opts.Assets != nil {
		partResolver, _ = opts.Assets.(Particles3DResolver)
	}

	addMaterialVariants := func(mat Material, colored, normalMapped, lightmapped, skinned, mirrored bool) {
		if mat.AlphaMode == render3d.AlphaMask || mat.AlphaHash {
			hasMasked = true
		}
		if colored {
			hasColored = true
		}
		if mirrored {
			hasMirrored = true
		}
		id := DrawPipeline(mat)
		if mirrored {
			id |= mirroredPipeline
		}
		cull, depth := pipelineState(int(id), gpu.FormatDepth24Plus)
		dw := depth.DepthWrite
		ff := "ccw"
		if mirrored {
			ff = "cw"
		}
		blendName := "opaque"
		if mat.AlphaMode == render3d.AlphaBlend {
			blendName = materialBlendManifestName(mat.Blend)
		}

		// Transmissive lit parts draw through transPipes.
		if drawsTransmission(&mat) {
			transID := transPipelineID(id)
			tcull, tdepth := pipelineState(int(transID), gpu.FormatDepth24Plus)
			tdw := tdepth.DepthWrite
			tBlend := "opaque"
			if transID&2 != 0 {
				tBlend = "alpha"
			}
			m.Add(render3d.PipelineVariant{
				Kind:             render3d.PipelineKindTransmission,
				Shading:          "lit",
				MaterialFeatures: []string{"transmission"},
				Blend:            tBlend,
				Cull:             cullManifestName(tcull),
				FrontFace:        ff,
				DepthWrite:       &tdw,
				DepthCompare:     compareManifestName(tdepth.DepthCompare),
				SampleCount:      sampleCount,
				ColorFormat:      colorFmt,
				DepthFormat:      depthFmt,
				LinearOutput:     linearOutput,
			})
		}

		for _, s := range shadings {
			var kind render3d.PipelineKind
			var attrs []string
			var feats []string
			switch {
			case drawsToon(&mat) && s == ShadingLit:
				kind = render3d.PipelineKindToon
				if skinned {
					attrs = append(attrs, "skinned")
				}
				if drawsMToonExtended(&mat) {
					feats = append(feats, "mtoon")
				}
			case skinned:
				kind = render3d.PipelineKindSkinned
				attrs = append(attrs, "skinned")
			default:
				kind = render3d.PipelineKindMesh
			}
			if colored && !drawsTransmission(&mat) {
				attrs = append(attrs, "colored")
			}
			if normalMapped && s == ShadingLit && !mat.Unlit && !drawsToon(&mat) && !drawsTransmission(&mat) {
				attrs = append(attrs, "tangents")
			}
			if lightmapped && s == ShadingLit && !mat.Unlit {
				attrs = append(attrs, "uv2")
				feats = append(feats, "lightmap")
			}
			if mat.DoubleSided && !mat.CullFront {
				feats = append(feats, "double_sided")
			}
			if mat.AlphaMode == render3d.AlphaMask {
				feats = append(feats, "alpha_mask")
			}
			if mat.AlphaHash {
				feats = append(feats, "alpha_hash")
			}
			if mat.AlphaMode == render3d.AlphaBlend {
				feats = append(feats, "alpha_blend")
			}
			if mat.Triplanar {
				feats = append(feats, "triplanar")
			}
			if s == ShadingLit && mat.Unlit {
				feats = append(feats, "unlit_material")
			}
			if s == ShadingLit && drawsFeatures(&mat) && !drawsTransmission(&mat) && !lightmapped {
				if mat.Rim.Amount > 0 {
					feats = append(feats, "rim")
				}
				if mat.Backlight.Color != [3]float32{} {
					feats = append(feats, "backlight")
				}
				if mat.Anisotropy.Strength > 0 {
					feats = append(feats, "anisotropy")
				}
				if mat.Sheen.Color != [3]float32{} {
					feats = append(feats, "sheen")
				}
				if mat.Subsurface.Amount > 0 {
					feats = append(feats, "subsurface")
				}
				if drawsSpecularLayer(&mat) {
					if mat.Specular.Enabled {
						feats = append(feats, "specular")
					}
					if hasFilm(&mat) {
						feats = append(feats, "iridescence")
					}
				}
				if drawsLobeMaps(&mat) {
					feats = append(feats, "lobe_maps")
				}
			} else if s == ShadingLit && !mat.Unlit && !drawsToon(&mat) && !drawsTransmission(&mat) && !lightmapped && drawsClearcoatMaps(&mat) {
				feats = append(feats, "clearcoat", "clearcoat_maps")
			} else if mat.Clearcoat > 0 {
				feats = append(feats, "clearcoat")
			}
			v := render3d.PipelineVariant{
				Kind:             kind,
				Shading:          shadingManifestName(s),
				VertexAttributes: attrs,
				MaterialFeatures: feats,
				Blend:            blendName,
				Cull:             cullManifestName(cull),
				FrontFace:        ff,
				DepthWrite:       &dw,
				DepthCompare:     compareManifestName(depth.DepthCompare),
				SampleCount:      sampleCount,
				ColorFormat:      colorFmt,
				DepthFormat:      depthFmt,
				LinearOutput:     linearOutput && s == ShadingLit,
			}
			m.Add(v)
			// Toon/MToon parts also require the base mesh pipeline group in case of fallback or non-lit shading.
			if kind == render3d.PipelineKindToon {
				base := v.Clone()
				base.Kind = render3d.PipelineKindMesh
				if skinned {
					base.Kind = render3d.PipelineKindSkinned
				}
				base.MaterialFeatures = removeFeature(base.MaterialFeatures, "mtoon")
				m.Add(base)
			}
			if mat.HasOutline() && !s.auxiliary() {
				odw := true
				var outlineAttrs []string
				if skinned {
					outlineAttrs = []string{"skinned"}
				}
				m.Add(render3d.PipelineVariant{
					Kind:             render3d.PipelineKindOutline,
					Shading:          shadingManifestName(s),
					VertexAttributes: outlineAttrs,
					Blend:            "opaque",
					Cull:             "front",
					FrontFace:        ff,
					DepthWrite:       &odw,
					DepthCompare:     "less_equal",
					SampleCount:      sampleCount,
					ColorFormat:      colorFmt,
					DepthFormat:      depthFmt,
					LinearOutput:     linearOutput && s == ShadingLit,
				})
			}
		}
		if skinned {
			sdw := true
			shadowCull := "back"
			if mat.DoubleSided {
				shadowCull = "none"
			}
			m.Add(render3d.PipelineVariant{
				Kind:             render3d.PipelineKindShadow,
				VertexAttributes: []string{"skinned"},
				Cull:             shadowCull,
				FrontFace:        ff,
				DepthWrite:       &sdw,
				DepthCompare:     "less",
				DepthFormat:      "Depth32Float",
			})
		}
	}

	deriveResourceMaterial := func(rm *resource.Material, mirrored, skinned bool) {
		if rm == nil {
			return
		}
		mat := MaterialFromFile(rm)
		normalMapped := rm.NormalMap != nil || rm.HeightMap != nil
		addMaterialVariants(mat, mat.VertexColors, normalMapped, false, skinned, mirrored)
		if opts.IncludeMirrored && !mirrored {
			addMaterialVariants(mat, mat.VertexColors, normalMapped, false, skinned, true)
		}
	}

	deriveParticleVariant := func(blend particles.ParticleBlendMode, textured, flipbook, hdr, depthWrite bool) {
		dw := depthWrite
		var feats []string
		if textured || flipbook {
			feats = append(feats, "textured")
		}
		if flipbook {
			feats = append(feats, "flipbook")
		}
		if hdr {
			feats = append(feats, "hdr")
		}
		for _, s := range shadings {
			if s.auxiliary() {
				continue
			}
			m.Add(render3d.PipelineVariant{
				Kind:             render3d.PipelineKindParticle,
				Shading:          shadingManifestName(s),
				MaterialFeatures: feats,
				Blend:            particleBlendManifestName(blend),
				Cull:             "none",
				FrontFace:        "ccw",
				DepthWrite:       &dw,
				DepthCompare:     "less_equal",
				SampleCount:      sampleCount,
				ColorFormat:      colorFmt,
				DepthFormat:      depthFmt,
			})
		}
	}

	deriveParticleConfig := func(cfg particles.Emitter3DConfig, objectMaterial string, hasGeom bool) {
		flipbook := cfg.Flipbook.Active()
		textured := flipbook || (objectMaterial != "" && !hasGeom)
		if !textured {
			for _, dp := range cfg.DrawPasses {
				if dp.Kind == particles.DrawPass3DQuad && dp.Material != "" {
					textured = true
					break
				}
			}
		}
		hdr := (cfg.Intensity > 0 && cfg.Intensity != 1) || len(cfg.IntensityCurve) > 0
		depthWrite := cfg.Blend == particles.BlendOpaque || (cfg.AlphaCutoff > 0 && cfg.AlphaCutoff == cfg.AlphaCutoff)
		if cfg.DepthWrite != nil {
			depthWrite = *cfg.DepthWrite
		}
		deriveParticleVariant(cfg.Blend, textured, flipbook, hdr, depthWrite)
	}

	deriveBillboardVariant := func(text bool) {
		dw := false
		feat := "sprite"
		if text {
			feat = "text"
		}
		for _, s := range shadings {
			if s.auxiliary() {
				continue
			}
			m.Add(render3d.PipelineVariant{
				Kind:             render3d.PipelineKindBillboard,
				Shading:          shadingManifestName(s),
				MaterialFeatures: []string{feat, "double_sided", "alpha_blend"},
				Blend:            "alpha",
				Cull:             "none",
				FrontFace:        "ccw",
				DepthWrite:       &dw,
				DepthCompare:     "less",
				SampleCount:      sampleCount,
				ColorFormat:      colorFmt,
				DepthFormat:      depthFmt,
				LinearOutput:     linearOutput && s == ShadingLit,
			})
		}
	}

	inspectOverride := func(ov sceneformat.ObjectOverride, parentMirrored bool) {
		sx, sy, sz := float32(1), float32(1), float32(1)
		if ov.ScaleX != nil {
			sx = *ov.ScaleX
		}
		if ov.ScaleY != nil {
			sy = *ov.ScaleY
		}
		if ov.ScaleZ != nil {
			sz = *ov.ScaleZ
		}
		mirrored := parentMirrored != (sx*sy*sz < 0)
		if mirrored {
			hasMirrored = true
		}
		skinned := ov.Skin != nil
		hasGeom := (ov.Mesh != nil && *ov.Mesh != "") ||
			(ov.Model != nil && *ov.Model != "") ||
			ov.CSG != nil ||
			(ov.GridMap != nil && *ov.GridMap != "") ||
			(ov.Terrain != nil && *ov.Terrain != "")
		if ov.Material != nil && *ov.Material != "" && matResolver != nil {
			if rm, err := matResolver.Material(*ov.Material); err == nil && rm != nil {
				deriveResourceMaterial(rm, mirrored, skinned)
			}
		} else if hasGeom || (mirrored && !parentMirrored) || skinned {
			addMaterialVariants(Material{AlphaMode: render3d.AlphaOpaque}, false, false, false, skinned, mirrored)
		}
		if ov.Particles3D != nil {
			derived := false
			if partResolver != nil && ov.Particles3D.File != "" {
				if cfg, err := partResolver.Particles3D(ov.Particles3D.File); err == nil {
					matPath := ""
					if ov.Material != nil {
						matPath = *ov.Material
					}
					deriveParticleConfig(cfg, matPath, hasGeom)
					derived = true
				}
			}
			if !derived {
				deriveParticleVariant(particles.BlendAlpha, false, false, false, false)
				deriveParticleVariant(particles.BlendAdditive, false, false, false, false)
			}
		}
		if ov.Label3D != nil {
			deriveBillboardVariant(true)
		}
		if ov.Sprite3D != nil {
			deriveBillboardVariant(false)
		}
	}

	var walkObjects func(objs []sceneformat.ObjectDoc, parentMirrored bool)
	walkObjects = func(objs []sceneformat.ObjectDoc, parentMirrored bool) {
		for i := range objs {
			o := &objs[i]
			sx, sy, sz := float32(1), float32(1), float32(1)
			if o.ScaleX != nil {
				sx = *o.ScaleX
			}
			if o.ScaleY != nil {
				sy = *o.ScaleY
			}
			if o.ScaleZ != nil {
				sz = *o.ScaleZ
			}
			mirrored := parentMirrored != (sx*sy*sz < 0)
			if mirrored {
				hasMirrored = true
			}
			skinned := o.Skin != nil
			hasGeom := o.Mesh != "" || o.Model != "" || o.CSG != nil || o.GridMap != "" || o.Terrain != ""
			if o.Material != "" && matResolver != nil {
				if rm, err := matResolver.Material(o.Material); err == nil && rm != nil {
					deriveResourceMaterial(rm, mirrored, skinned)
				}
			} else if hasGeom {
				addMaterialVariants(Material{AlphaMode: render3d.AlphaOpaque}, false, false, false, skinned, mirrored)
			}
			if o.Particles3D != nil {
				derived := false
				if partResolver != nil && o.Particles3D.File != "" {
					if cfg, err := partResolver.Particles3D(o.Particles3D.File); err == nil {
						deriveParticleConfig(cfg, o.Material, hasGeom)
						derived = true
					}
				}
				if !derived {
					deriveParticleVariant(particles.BlendAlpha, false, false, false, false)
					deriveParticleVariant(particles.BlendAdditive, false, false, false, false)
				}
			}
			if o.Label3D != nil {
				deriveBillboardVariant(true)
			}
			if o.Sprite3D != nil {
				deriveBillboardVariant(false)
			}
			for _, ov := range o.Overrides {
				inspectOverride(ov, mirrored)
			}
			if len(o.Children) > 0 {
				walkObjects(o.Children, mirrored)
			}
		}
	}

	allDocs := make([]*sceneformat.SceneDoc, 0, len(scenes)+len(prefabs))
	allDocs = append(allDocs, scenes...)
	allDocs = append(allDocs, prefabs...)

	for _, doc := range allDocs {
		if doc == nil {
			continue
		}
		if env := doc.Environment; env != nil {
			if env.SSAO != nil {
				hasSSAO = true
			}
			if env.Glow != nil || env.AutoExposure.EffectiveEnabled() {
				m.Add(render3d.PipelineVariant{
					Kind:         render3d.PipelineKindPost,
					SampleCount:  sampleCount,
					ColorFormat:  colorFmt,
					LinearOutput: true,
				})
			}
		}
		for li := range doc.Layers {
			walkObjects(doc.Layers[li].Objects, false)
		}
		for _, ov := range doc.Overrides {
			inspectOverride(ov, false)
		}
	}

	for _, rm := range materials {
		deriveResourceMaterial(rm, false, false)
	}

	for _, b := range opts.Built {
		if b == nil {
			continue
		}
		if b.Environment.HasSSAO {
			hasSSAO = true
		}
		if b.Environment.HasBloom || b.Environment.HasAutoExposure {
			m.Add(render3d.PipelineVariant{
				Kind:         render3d.PipelineKindPost,
				SampleCount:  sampleCount,
				ColorFormat:  colorFmt,
				LinearOutput: true,
			})
		}
		for _, d := range b.Drawables {
			if d == nil {
				continue
			}
			mirrored := false
			if d.Node != nil {
				mirrored = d.Node.WorldMatrix().Mat3().Det() < 0
			}
			for pi := range d.Parts {
				p := &d.Parts[pi]
				colored := drawsVertexColors(p)
				normalMapped := drawsNormalMap(p)
				lightmapped := p.Lightmap != nil
				skinned := p.Skin != nil && d.Skin != nil
				addMaterialVariants(p.Material, colored, normalMapped, lightmapped, skinned, mirrored)
				if opts.IncludeMirrored && !mirrored {
					addMaterialVariants(p.Material, colored, normalMapped, lightmapped, skinned, true)
				}
			}
		}
		for _, em := range b.Emitters3D {
			if em == nil || em.Emitter == nil {
				continue
			}
			flipbook := em.Emitter.Flipbook.Active()
			textured := em.Texture != nil || flipbook
			deriveParticleVariant(em.Emitter.Blend, textured, flipbook, em.Emitter.HasHDRIntensity(), em.Emitter.EffectiveDepthWrite())
		}
		for _, l := range b.Labels3D {
			if l != nil {
				deriveBillboardVariant(true)
			}
		}
		for _, s := range b.Sprites3D {
			if s != nil {
				deriveBillboardVariant(false)
			}
		}
	}

	for _, cfg := range opts.ParticleConfigs {
		deriveParticleConfig(cfg, "", false)
	}

	for _, em := range opts.Emitters {
		if em == nil {
			continue
		}
		flipbook := em.Flipbook.Active()
		deriveParticleVariant(em.Blend, flipbook, flipbook, em.HasHDRIntensity(), em.EffectiveDepthWrite())
	}

	if hasSSAO {
		dw := true
		emitSSAO := func(cull, ff string, colored, masked bool) {
			v := render3d.PipelineVariant{
				Kind:         render3d.PipelineKindSSAO,
				Cull:         cull,
				FrontFace:    ff,
				DepthWrite:   &dw,
				DepthCompare: "less",
				SampleCount:  1,
				DepthFormat:  "Depth32Float",
			}
			if colored {
				v.VertexAttributes = []string{"colored"}
			}
			if masked {
				v.MaterialFeatures = []string{"alpha_mask"}
			}
			m.Add(v)
		}
		for _, cull := range []string{"back", "none"} {
			emitSSAO(cull, "ccw", false, false)
			if hasMasked {
				emitSSAO(cull, "ccw", false, true)
			}
			if hasColored {
				emitSSAO(cull, "ccw", true, false)
				if hasMasked {
					emitSSAO(cull, "ccw", true, true)
				}
			}
			if hasMirrored {
				emitSSAO(cull, "cw", false, false)
				if hasMasked {
					emitSSAO(cull, "cw", false, true)
				}
			}
		}
	}

	m.Sort()
	return m
}

// PipelinePrewarmer incrementally compiles a PipelineManifest's GPU pipeline
// variants on a Renderer within a per-frame time budget so loading screens stay
// responsive without first-sighting gameplay stutters.
type PipelinePrewarmer struct {
	r        *Renderer
	variants []render3d.PipelineVariant
	cursor   int
	compiled int
	err      error
	nowFn    func() time.Time
}

// NewPrewarmer returns a time-sliced PipelinePrewarmer that warms every unique
// variant in manifest into r's own pipeline caches (owned by r's scope and
// released cleanly by r.Close). Each variant is compiled against r's configured
// color/depth target formats, MSAA sample count, and LinearOutput mode so one
// manifest works cleanly across platforms whose swapchain formats differ.
func (r *Renderer) NewPrewarmer(manifest *render3d.PipelineManifest) *PipelinePrewarmer {
	pw := &PipelinePrewarmer{
		r:     r,
		nowFn: time.Now,
	}
	if r == nil || r.closed || r.cam == nil || (r.cx != nil && r.cx.Disposed()) {
		pw.err = errors.New("scenemodel: NewPrewarmer on a closed or disposed renderer")
		return pw
	}
	if manifest == nil {
		return pw
	}
	if err := manifest.Validate(); err != nil {
		pw.err = err
		return pw
	}
	if len(manifest.Variants) == 0 {
		return pw
	}
	cp := manifest.Clone()
	cp.Sort()
	pw.variants = cp.Variants
	return pw
}

// Step compiles queued pipeline variants until either all variants are warm or
// elapsed wall-clock time reaches budget. When remaining variants exist, Step
// always advances by at least one variant so progress is guaranteed monotonic
// even with a tiny or zero budget. GPU objects created during Step are bound
// under r's owning core.Scope so calling Step inside a reactive Effect or
// Dynamic computation never attaches prewarmed pipelines to a transient scope.
func (p *PipelinePrewarmer) Step(budget time.Duration) (compiled, total int, done bool) {
	if p == nil {
		return 0, 0, true
	}
	total = len(p.variants)
	if p.err != nil || p.cursor >= total {
		return p.compiled, total, true
	}
	if p.r == nil || p.r.closed || p.r.cam == nil || (p.r.cx != nil && p.r.cx.Disposed()) {
		p.err = errors.New("scenemodel: Prewarmer.Step on a closed or disposed renderer")
		return p.compiled, total, true
	}
	start := p.nowFn()
	for p.cursor < total {
		v := p.variants[p.cursor]
		var stepErr error
		runInScope(p.r.cx, func() {
			stepErr = p.r.prewarmVariant(v)
		})
		if stepErr != nil {
			p.err = fmt.Errorf("scenemodel: prewarm variant %d (%s): %w", p.cursor, v.Kind, stepErr)
			return p.compiled, total, true
		}
		p.cursor++
		p.compiled++
		if p.cursor >= total {
			break
		}
		if budget <= 0 || p.nowFn().Sub(start) >= budget {
			break
		}
	}
	return p.compiled, total, p.cursor >= total
}

// Progress returns completion progress in [0, 1]. A valid empty manifest reports 1;
// a prewarmer that failed initialization with 0 queued variants reports 0.
func (p *PipelinePrewarmer) Progress() float32 {
	if p == nil {
		return 1
	}
	if len(p.variants) == 0 {
		if p.err != nil {
			return 0
		}
		return 1
	}
	return float32(p.cursor) / float32(len(p.variants))
}

// Compiled returns the number of manifest variants processed so far.
func (p *PipelinePrewarmer) Compiled() int {
	if p == nil {
		return 0
	}
	return p.compiled
}

// Total returns the total number of deduplicated manifest variants queued.
func (p *PipelinePrewarmer) Total() int {
	if p == nil {
		return 0
	}
	return len(p.variants)
}

// Done reports whether every queued variant has been warmed (or prewarming stopped on an error).
func (p *PipelinePrewarmer) Done() bool {
	if p == nil {
		return true
	}
	return p.err != nil || p.cursor >= len(p.variants)
}

// Err returns the first error encountered during NewPrewarmer or Step, if any.
func (p *PipelinePrewarmer) Err() error {
	if p == nil {
		return nil
	}
	return p.err
}

// CacheStats returns the current PipelineCacheStats of the underlying Renderer's pipeline cache.
func (p *PipelinePrewarmer) CacheStats() gpu.PipelineCacheStats {
	if p == nil || p.r == nil {
		return gpu.PipelineCacheStats{}
	}
	return p.r.PipelineCacheStats()
}

// prewarmVariant compiles the pipeline(s) corresponding to v directly into r's
// own pipeline caches so subsequent Prepare/Draw/RecordScene frames hit them
// with zero shader compilations.
func (r *Renderer) prewarmVariant(v render3d.PipelineVariant) error {
	if v.Shading == "wireframe" {
		return errors.New("scenemodel: wireframe shading is not supported by Renderer")
	}
	s := shadingFromManifestName(v.Shading)
	colored := slices.Contains(v.VertexAttributes, "colored")
	normalMapped := slices.Contains(v.VertexAttributes, "tangents")
	instanced := slices.Contains(v.VertexAttributes, "instanced")
	skinned := slices.Contains(v.VertexAttributes, "skinned")
	lightmap := slices.Contains(v.MaterialFeatures, "lightmap")
	unlitMat := slices.Contains(v.MaterialFeatures, "unlit_material")
	specularLayer := slices.Contains(v.MaterialFeatures, "specular") || slices.Contains(v.MaterialFeatures, "iridescence")
	lobeMapped := specularLayer || slices.Contains(v.MaterialFeatures, "lobe_maps")
	clearcoatMapped := slices.Contains(v.MaterialFeatures, "clearcoat_maps")
	hasFeatures := lobeMapped ||
		slices.Contains(v.MaterialFeatures, "rim") ||
		slices.Contains(v.MaterialFeatures, "backlight") ||
		slices.Contains(v.MaterialFeatures, "anisotropy") ||
		slices.Contains(v.MaterialFeatures, "sheen") ||
		slices.Contains(v.MaterialFeatures, "subsurface")

	id := pipelineIDFromVariant(v, unlitMat)
	gBit := uint16(1) << pipelineGroup(id)
	matBlend := materialBlendFromManifestName(v.Blend)

	switch v.Kind {
	case render3d.PipelineKindMesh:
		if err := r.ensureBaseShadingPipelines(s); err != nil {
			return err
		}
		if colored {
			if err := r.ensureColoredPipelineGroups(s, gBit); err != nil {
				return err
			}
			r.coloredPipeGroups |= gBit
		} else if gBit&^1 != 0 {
			if err := r.ensurePipelineGroups(s, gBit); err != nil {
				return err
			}
			r.pipeGroups |= gBit
		}
		var basePipe *gpu.Pipeline
		if colored {
			basePipe = r.coloredPipes[s][id]
		} else {
			basePipe = r.pipes[s][id]
		}
		if s == ShadingLit {
			litIdx := litPipeIndex(id)
			switch {
			case unlitMat:
				if err := r.ensureUnlitPipelineGroups(gBit, colored); err != nil {
					return err
				}
				if colored {
					r.unlitColoredPipeGroups |= gBit
					basePipe = r.coloredPipes[ShadingLit][id|unlitPipeline]
				} else {
					r.unlitPipeGroups |= gBit
					basePipe = r.pipes[ShadingLit][id|unlitPipeline]
				}
			case lightmap:
				if err := r.ensureLightmapPipelines(gBit); err != nil {
					return err
				}
				if colored {
					if err := r.ensureColoredLightmapPipelines(gBit); err != nil {
						return err
					}
					basePipe = r.lmColoredPipes[litIdx]
				} else {
					basePipe = r.lmPipes[litIdx]
				}
			case hasFeatures:
				if err := r.ensureFeaturePipelineGroups(gBit, colored, normalMapped, lobeMapped, specularLayer); err != nil {
					return err
				}
				switch {
				case lobeMapped:
					basePipe = r.featureLobePipes[featureLobeVariant(colored, normalMapped, specularLayer)][litIdx]
				case colored && normalMapped:
					basePipe = r.featureNormalColoredPipes[litIdx]
				case colored:
					basePipe = r.featureColoredPipes[litIdx]
				case normalMapped:
					basePipe = r.featureNormalPipes[litIdx]
				default:
					basePipe = r.featurePipes[litIdx]
				}
			case clearcoatMapped:
				if err := r.ensureClearcoatPipelineGroups(gBit, colored, normalMapped); err != nil {
					return err
				}
				basePipe = r.clearcoatPipes[featurePipeVariant(colored, normalMapped)][litIdx]
			case normalMapped:
				if err := r.ensureNormalPipelineGroups(gBit, colored); err != nil {
					return err
				}
				if colored {
					r.normalColoredPipeGroups |= gBit
					basePipe = r.normalColoredPipes[litIdx]
				} else {
					r.normalPipeGroups |= gBit
					basePipe = r.normalPipes[litIdx]
				}
			}
		}
		if matBlend != MaterialBlendNormal && basePipe != nil {
			r.blendPipeline(basePipe, matBlend)
		}
		return nil

	case render3d.PipelineKindSkinned:
		if err := r.ensureBaseShadingPipelines(s); err != nil {
			return err
		}
		pipe, err := r.ensureGPUSkinPipeline(s, id, colored, normalMapped)
		if err != nil {
			return err
		}
		if matBlend != MaterialBlendNormal && pipe != nil {
			r.blendPipeline(pipe, matBlend)
		}
		return nil

	case render3d.PipelineKindToon:
		if err := r.ensureBaseShadingPipelines(ShadingLit); err != nil {
			return err
		}
		if colored {
			if err := r.ensureColoredPipelineGroups(ShadingLit, gBit); err != nil {
				return err
			}
			r.coloredPipeGroups |= gBit
		} else if gBit&^1 != 0 {
			if err := r.ensurePipelineGroups(ShadingLit, gBit); err != nil {
				return err
			}
			r.pipeGroups |= gBit
		}
		c := toonPipeIndex(colored)
		litIdx := litPipeIndex(id)
		var basePipe *gpu.Pipeline
		if slices.Contains(v.MaterialFeatures, "mtoon") {
			if err := r.ensureMToonPipelineGroups(gBit, colored); err != nil {
				return err
			}
			r.mtoonPipeGroups[c] |= gBit
			basePipe = r.mtoonPipes[c][litIdx]
		} else {
			if err := r.ensureToonPipelineGroups(gBit, colored); err != nil {
				return err
			}
			r.toonPipeGroups[c] |= gBit
			basePipe = r.toonPipes[c][litIdx]
		}
		if matBlend != MaterialBlendNormal && basePipe != nil {
			basePipe = r.blendPipeline(basePipe, matBlend)
		}
		if skinned {
			return r.prewarmSkinned(basePipe)
		}
		return nil

	case render3d.PipelineKindOutline:
		if err := r.ensureOutlinePipelines(s, v.FrontFace == "cw"); err != nil || !skinned || s.auxiliary() {
			return err
		}
		if v.FrontFace == "cw" {
			return r.prewarmSkinned(r.outlinePipes[s][1])
		}
		return r.prewarmSkinned(r.outlinePipes[s][0])

	case render3d.PipelineKindTransmission:
		if err := r.ensureTransmissionPipeline(id); err != nil {
			return err
		}
		// Warm the opaque-snapshot copy pipeline used by RecordScene when the target is sampleable.
		return r.ensureTransCopyPipeline(r.effectiveColorFormat())

	case render3d.PipelineKindParticle:
		blend := particleBlendFromManifestName(v.Blend)
		flipbook := slices.Contains(v.MaterialFeatures, "flipbook")
		textured := slices.Contains(v.MaterialFeatures, "textured") || flipbook
		hdr := slices.Contains(v.MaterialFeatures, "hdr")
		depthWrite := blend == particles.BlendOpaque
		if v.DepthWrite != nil {
			depthWrite = *v.DepthWrite
		}
		prev := r.shading
		r.shading = s
		_, err := r.ensureParticlePipeline(blend, textured, flipbook, hdr, depthWrite, 0)
		r.shading = prev
		return err

	case render3d.PipelineKindBillboard:
		isText := slices.Contains(v.MaterialFeatures, "text")
		isSprite := slices.Contains(v.MaterialFeatures, "sprite")
		prev := r.shading
		r.shading = s
		var err error
		if isText {
			_, err = r.ensureBillboardPipeline(true)
		}
		if err == nil && (isSprite || !isText) {
			_, err = r.ensureBillboardPipeline(false)
		}
		r.shading = prev
		return err

	case render3d.PipelineKindSSAO:
		cullIdx := 0
		switch v.Cull {
		case "none":
			cullIdx = 1
		case "front":
			cullIdx = 2
		}
		masked := slices.Contains(v.MaterialFeatures, "alpha_mask") || slices.Contains(v.MaterialFeatures, "alpha_hash")
		var solidMask, maskMask, coloredSolidMask, coloredMaskMask, foliageSolidMask, foliageMaskMask uint8
		if instanced {
			if r.foliageDrawLayout == nil {
				layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
					Label: r.label + ".foliage.draw",
					Entries: []gpu.BindGroupLayoutEntry{
						{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
						{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
						{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
						{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
						{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
						{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
						{Binding: 6, Visibility: gpu.StageVertex, Type: gpu.BindingUniform},
					},
				})
				if err != nil {
					return fmt.Errorf("scenemodel: foliage draw layout: %w", err)
				}
				r.foliageDrawLayout = layout
			}
			fBit := uint8(1) << cullIdx
			if masked {
				foliageMaskMask = fBit
			} else {
				foliageSolidMask = fBit
			}
		} else {
			if v.FrontFace == "cw" {
				cullIdx += 3
			}
			bit := uint8(1) << cullIdx
			switch {
			case colored && masked:
				coloredMaskMask = bit
			case colored:
				coloredSolidMask = bit
			case masked:
				maskMask = bit
			default:
				solidMask = bit
			}
		}
		if err := r.ensureDepthPrepassPipelines(solidMask, maskMask, coloredSolidMask, coloredMaskMask, foliageSolidMask, foliageMaskMask); err != nil {
			return err
		}
		if r.ssaoPass == nil {
			vw, vh := r.effectiveViewport()
			w, h := uint32(max(vw, 1)), uint32(max(vh, 1))
			cfg := render3d.DefaultSSAOConfig()
			if r.built != nil && r.built.Environment.HasSSAO {
				cfg = r.built.Environment.SSAO
			}
			if err := r.ensureSSAOPass(w, h, cfg); err != nil {
				return err
			}
		}
		return nil

	case render3d.PipelineKindShadow:
		if slices.Contains(v.VertexAttributes, "skinned") {
			return r.prewarmSkinnedShadowPipelines(v)
		}
		return nil

	case render3d.PipelineKindPost:
		// PostTarget pipelines are compiled on NewPostTarget during NewRenderer.
		return nil

	default:
		return fmt.Errorf("unsupported pipeline kind %q", v.Kind)
	}
}

// prewarmSkinned makes the GPU-skinned variant of base on a device that skins on the GPU.
func (r *Renderer) prewarmSkinned(base *gpu.Pipeline) error {
	if r.opts.DisableGPUSkinning || !r.dev.SupportsFormat(gpu.FormatRGBA32Float) {
		return nil
	}
	if r.skinnedPipeline(base) == nil {
		return errors.New("scenemodel: cannot make the GPU-skinned variant of a pipeline")
	}
	return nil
}

func (r *Renderer) prewarmSkinnedShadowPipelines(v render3d.PipelineVariant) error {
	mode := render3d.ShadowOn
	if v.Cull == "none" {
		mode = render3d.ShadowDoubleSided
	}
	mirrored := v.FrontFace == "cw"
	idx, cull, front := shadowPipeKey(mode, mirrored)
	if r.dirShadow != nil && r.gpuSkin.dirShadowPipes[idx] == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return err
		}
		pipe, err := render3d.NewScalableSkinnedShadowPipeline(nil, r.dev, r.dirShadow.CasterLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               fmt.Sprintf("%s.gpu_skin.dir_shadow.%d", r.label, idx),
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            cull,
			FrontFace:           front,
			DepthBias:           2,
			DepthBiasSlopeScale: 2,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return err
		}
		r.gpuSkin.dirShadowPipes[idx] = pipe
	}
	if r.csm != nil && r.gpuSkin.csmShadowPipe == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return err
		}
		pipe, err := render3d.NewCascadedScalableSkinnedShadowPipeline(nil, r.dev, r.csm.CascadeLayout(), r.csm.CasterModelLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               r.label + ".gpu_skin.csm_shadow",
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            gpu.CullNone,
			FrontFace:           gpu.FrontCCW,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return err
		}
		r.gpuSkin.csmShadowPipe = pipe
	}
	if r.spotShadow != nil && r.gpuSkin.spotShadowPipes[idx] == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return err
		}
		pipe, err := render3d.NewLocalScalableSkinnedShadowPipeline(nil, r.dev, r.spotShadow.CasterLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               fmt.Sprintf("%s.gpu_skin.spot_shadow.%d", r.label, idx),
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            cull,
			FrontFace:           front,
			DepthBias:           2,
			DepthBiasSlopeScale: 2,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return err
		}
		r.gpuSkin.spotShadowPipes[idx] = pipe
	}
	if r.pointShadow != nil && r.gpuSkin.pointShadowPipes[idx] == nil {
		boneLayout, err := r.ensureGPUSkinBoneLayout()
		if err != nil {
			return err
		}
		pipe, err := render3d.NewLocalScalableSkinnedShadowPipeline(nil, r.dev, r.pointShadow.CasterLayout(), boneLayout, render3d.ScalableSkinShadowPipelineOptions{
			Label:               fmt.Sprintf("%s.gpu_skin.point_shadow.%d", r.label, idx),
			DepthFormat:         gpu.FormatDepth32Float,
			CullMode:            cull,
			FrontFace:           front,
			DepthBias:           2,
			DepthBiasSlopeScale: 2,
			UseFullVertexLayout: true,
			Retained:            r.opts.Retained,
		})
		if err != nil {
			return err
		}
		r.gpuSkin.pointShadowPipes[idx] = pipe
	}
	return nil
}

func pipelineIDFromVariant(v render3d.PipelineVariant, unlitMat bool) uint32 {
	var id uint32
	if v.Cull == "none" || slices.Contains(v.MaterialFeatures, "double_sided") {
		id |= 1
	}
	blend := (v.Blend != "" && v.Blend != "opaque") || slices.Contains(v.MaterialFeatures, "alpha_blend")
	if blend {
		id |= 2
	}
	if unlitMat {
		id |= unlitPipeline
	}
	if v.FrontFace == "cw" {
		id |= mirroredPipeline
	}
	if v.Cull == "front" {
		id |= cullFrontPipeline
	}
	if v.DepthWrite != nil {
		defaultWrite := !blend
		if *v.DepthWrite != defaultWrite {
			id |= depthWriteFlippedPipeline
		}
	}
	if v.DepthCompare == "always" {
		id |= noDepthTestPipeline
	}
	return id
}

func shadingManifestName(s Shading) string {
	switch s {
	case ShadingLit:
		return "lit"
	case ShadingUnlit:
		return "unlit"
	case ShadingDepth:
		return "depth"
	case ShadingNormal:
		return "normal"
	case ShadingObjectID:
		return "object_id"
	default:
		return "lit"
	}
}

func shadingFromManifestName(s string) Shading {
	switch s {
	case "unlit":
		return ShadingUnlit
	case "depth":
		return ShadingDepth
	case "normal":
		return ShadingNormal
	case "object_id":
		return ShadingObjectID
	default:
		return ShadingLit
	}
}

func cullManifestName(c gpu.CullMode) string {
	switch c {
	case gpu.CullFront:
		return "front"
	case gpu.CullNone:
		return "none"
	default:
		return "back"
	}
}

func compareManifestName(c gpu.CompareFunc) string {
	switch c {
	case gpu.CompareNever:
		return "never"
	case gpu.CompareLess:
		return "less"
	case gpu.CompareEqual:
		return "equal"
	case gpu.CompareLessEqual:
		return "less_equal"
	case gpu.CompareGreater:
		return "greater"
	case gpu.CompareNotEqual:
		return "not_equal"
	case gpu.CompareGreaterEqual:
		return "greater_equal"
	case gpu.CompareAlways:
		return "always"
	default:
		return "less"
	}
}

func materialBlendManifestName(b MaterialBlend) string {
	switch b {
	case MaterialBlendAdd:
		return "additive"
	case MaterialBlendMultiply:
		return "multiply"
	case MaterialBlendScreen:
		return "screen"
	default:
		return "alpha"
	}
}

func materialBlendFromManifestName(s string) MaterialBlend {
	switch s {
	case "additive":
		return MaterialBlendAdd
	case "multiply":
		return MaterialBlendMultiply
	case "screen":
		return MaterialBlendScreen
	default:
		return MaterialBlendNormal
	}
}

func particleBlendManifestName(b particles.ParticleBlendMode) string {
	switch b {
	case particles.BlendAdditive:
		return "additive"
	case particles.BlendPremultiplied:
		return "premultiplied"
	case particles.BlendMultiply:
		return "multiply"
	case particles.BlendOpaque:
		return "opaque"
	default:
		return "alpha"
	}
}

func particleBlendFromManifestName(s string) particles.ParticleBlendMode {
	switch s {
	case "additive":
		return particles.BlendAdditive
	case "premultiplied":
		return particles.BlendPremultiplied
	case "multiply":
		return particles.BlendMultiply
	case "opaque":
		return particles.BlendOpaque
	default:
		return particles.BlendAlpha
	}
}

func removeFeature(feats []string, drop string) []string {
	if len(feats) == 0 {
		return nil
	}
	out := make([]string, 0, len(feats))
	for _, f := range feats {
		if f != drop {
			out = append(out, f)
		}
	}
	return out
}
