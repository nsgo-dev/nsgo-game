package lightbake

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// BakeScene builds doc using resolver, bakes lightmaps for every static object (`lightmap.static: true`) lit by every `bake: static` light plus sky and emissive surfaces, optionally bakes a LightProbeGrid for dynamic objects, and returns the encoded sidecar YAML, atlas images, optional UV2 .bin buffer, and optional probe grid YAML ready to write beside scenePath. Instanced parts (scenemodel.Drawable.Instances) take no part: they receive no lightmap and occlude nothing in the bake.
//
// Pass a resolved *sceneformat.SceneDoc (via sceneformat.Resolve) when doc inherits or instances other scenes.
func BakeScene(doc *sceneformat.SceneDoc, resolver scenemodel.ModelResolver, scenePath string, opts Options) (*BakeResult, error) {
	if doc == nil {
		return nil, fmt.Errorf("lightbake: nil scene document")
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if sceneHasMixedLights(doc) {
		return bakeSceneMixed(doc, resolver, scenePath, opts)
	}

	root := scene3d.NewNode("")
	built, err := scenemodel.Build(doc, root, resolver)
	if err != nil {
		return nil, fmt.Errorf("lightbake: build scene: %w", err)
	}

	// Collect per-object lightmap settings from the scene document.
	staticSettings := make(map[string]sceneformat.LightmapDoc)
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if l.Visible != nil && !*l.Visible {
			continue
		}
		sceneformat.WalkObjects(l.Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.Lightmap != nil && o.Lightmap.Static {
				staticSettings[o.ID] = *o.Lightmap
			}
			return true
		})
	}

	// Flatten drawables/parts per static object in deterministic document order matching scenemodel.
	partCounters := make(map[string]int)
	var staticMeshes []StaticMesh
	staticBounds := math3d.AABBEmpty()
	ktx2Cache := make(map[*scenemodel.Texture]image.Image)

	for _, d := range built.Drawables {
		if d == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() || d.LODLevel() > 0 {
			continue
		}
		lmDoc, isStatic := staticSettings[d.Object]
		if !isStatic {
			continue
		}
		world := d.Node.WorldMatrix()
		tScale := lmDoc.EffectiveTexelScale()
		for pi := range d.Parts {
			p := &d.Parts[pi]
			partIdx := partCounters[d.Object]
			partCounters[d.Object] = partIdx + 1
			// Renderer draws instanced parts without lightmaps, and one lightmap cannot cover several instances, so they are left out of the bake; their part index still counts, keeping the indices of the object's other parts.
			if d.Instances != nil {
				continue
			}
			mat := partMaterial(p)
			applyObjectColor(&mat, d)
			if err := decodeKTX2Textures(&mat, p, ktx2Cache); err != nil {
				return nil, fmt.Errorf("lightbake: object %q part %d: %w", d.Object, partIdx, err)
			}
			mesh := p.Mesh
			if mat.VertexColors && len(p.VertexColors) == len(mesh.Positions) {
				mesh.LinearColors = p.VertexColors
			}
			hasUV2 := len(p.Mesh.UV2s) == len(p.Mesh.Positions) && len(p.Mesh.UV2s) > 0
			staticMeshes = append(staticMeshes, StaticMesh{
				Object:     d.Object,
				Part:       partIdx,
				Mesh:       mesh,
				World:      world,
				Material:   mat,
				TexelScale: tScale,
				HasUV2:     hasUV2,
			})
			staticBounds = staticBounds.Union(p.Mesh.Bounds().Transform(world))
		}
	}

	if len(staticMeshes) == 0 {
		return nil, fmt.Errorf("lightbake: scene has no visible static objects marked lightmap.static: true")
	}

	sidecarPath := strings.TrimSpace(opts.SidecarPath)
	if sidecarPath == "" {
		if strings.TrimSpace(doc.Lightmaps) != "" {
			sidecarPath = strings.TrimSpace(doc.Lightmaps)
		} else if scenePath != "" {
			sidecarPath = render3d.LightmapSidecarPath(scenePath)
		} else {
			sidecarPath = "scene.lightmaps.yaml"
		}
	}
	if !validProjectPath(sidecarPath) {
		return nil, fmt.Errorf("lightbake: invalid sidecar path %q", sidecarPath)
	}
	stem := strings.TrimSuffix(sidecarPath, render3d.LightmapSidecarSuffix)
	if stem == sidecarPath {
		stem = strings.TrimSuffix(sidecarPath, path.Ext(sidecarPath))
	}
	if stem == "" || stem == "." || !validProjectPath(stem+".uv2.bin") {
		return nil, fmt.Errorf("lightbake: invalid sidecar path %q", sidecarPath)
	}

	var explicitProbeBounds bool
	probeBounds := staticBounds
	probeCounts := opts.ProbeCounts
	probeGridPath := stem + ".probes.yaml"
	if opts.GenerateProbeGrid {
		// If the scene explicitly declares a visible LightProbeGrid object, match its bounds, counts, and data path.
		for _, lpg := range built.LightProbeGrids {
			if lpg == nil || (lpg.Node != nil && (!lpg.Node.EffectiveVisible() || !lpg.Node.EffectiveEnabled())) {
				continue
			}
			probeBounds = lpg.WorldBounds()
			probeCounts = lpg.Doc.EffectiveCounts()
			explicitProbeBounds = true
			if lpg.Doc.Data != "" {
				probeGridPath = lpg.Doc.Data
			}
			break
		}
		if !validProjectPath(probeGridPath) {
			return nil, fmt.Errorf("lightbake: invalid probe grid path %q", probeGridPath)
		}
		if err := validateProbeCounts(probeCounts); err != nil {
			return nil, err
		}
	}

	// Collect static lights (bake: static).
	var staticLights []StaticLight
	for _, l := range built.Lights {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		if l.Doc.Bake != "static" {
			continue
		}
		sl, ok, err := staticLightFromScene(l, ktx2Cache)
		if err != nil {
			return nil, err
		}
		if ok {
			staticLights = append(staticLights, sl)
		}
	}

	sky := buildBakeSky(&built.Environment)
	bakeScene := &Scene{
		Meshes: staticMeshes,
		Lights: staticLights,
		Sky:    sky,
	}

	low, err := Bake(bakeScene, opts)
	if err != nil {
		return nil, err
	}

	files := make(map[string][]byte)
	atlasDocs := make([]render3d.LightmapAtlasDoc, len(low.Atlases))
	for ai := range low.Atlases {
		a := &low.Atlases[ai]
		id := fmt.Sprintf("atlas%d", ai)
		var atlasPath string
		var encoding string
		var rgbmMax float32
		if opts.Format == AtlasHDR {
			atlasPath = fmt.Sprintf("%s.lightmap_%d.hdr", stem, ai)
			encoding = "hdr"
			hdrImg, err := render3d.NewHDRImage(a.Width, a.Height)
			if err != nil {
				return nil, fmt.Errorf("lightbake: atlas %d HDR image: %w", ai, err)
			}
			for i, c := range a.Irradiance {
				hdrImg.RGB[i] = [3]float32{max(c.X, 0), max(c.Y, 0), max(c.Z, 0)}
			}
			var buf bytes.Buffer
			if err := render3d.EncodeHDR(&buf, hdrImg); err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d HDR: %w", ai, err)
			}
			files[atlasPath] = buf.Bytes()
		} else {
			atlasPath = fmt.Sprintf("%s.lightmap_%d.png", stem, ai)
			encoding = "rgbm"
			rgbmMax = opts.RGBMMaxRange
			rgbmImg, err := render3d.EncodeRGBMImage(a.Irradiance, a.Width, a.Height, rgbmMax)
			if err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d RGBM: %w", ai, err)
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, rgbmImg); err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d PNG: %w", ai, err)
			}
			files[atlasPath] = buf.Bytes()
		}

		var dirPath string
		if opts.Directional && len(a.Direction) == a.Width*a.Height {
			dirPath = fmt.Sprintf("%s.lightmap_%d_dir.png", stem, ai)
			dimg := encodeDirectionalImage(a.Direction, a.Directionality, a.Width, a.Height)
			var buf bytes.Buffer
			if err := png.Encode(&buf, dimg); err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d directional PNG: %w", ai, err)
			}
			files[dirPath] = buf.Bytes()
		}

		atlasDocs[ai] = render3d.LightmapAtlasDoc{
			ID:              id,
			Path:            atlasPath,
			DirectionalPath: dirPath,
			Width:           a.Width,
			Height:          a.Height,
			Encoding:        encoding,
			RGBMMaxRange:    rgbmMax,
		}
	}

	// Pack any generated UV2 slices into one shared glTF-style .bin buffer beside the sidecar.
	uv2BinPath := stem + ".uv2.bin"
	var uv2Bin bytes.Buffer
	objDocs := make([]render3d.LightmapObjectDoc, len(low.Objects))
	for i, bo := range low.Objects {
		var uv2Doc render3d.LightmapUV2Doc
		if bo.UsedTexCoord {
			uv2Doc = render3d.LightmapUV2Doc{Source: render3d.LightmapUV2TexCoord1}
		} else {
			offset := uv2Bin.Len()
			rawUV2, err := render3d.EncodeUV2Buffer(bo.GeneratedUV2)
			if err != nil {
				return nil, fmt.Errorf("lightbake: encode UV2 for %q: %w", bo.Object, err)
			}
			uv2Bin.Write(rawUV2)
			uv2Doc = render3d.LightmapUV2Doc{
				Source:      render3d.LightmapUV2Bin,
				Buffer:      uv2BinPath,
				ByteOffset:  offset,
				VertexCount: len(bo.GeneratedUV2),
				PerCorner:   bo.PerCorner,
			}
		}
		objDocs[i] = render3d.LightmapObjectDoc{
			Object:    bo.Object,
			Part:      bo.Part,
			Atlas:     atlasDocs[bo.AtlasIndex].ID,
			Scale:     render3d.LightmapVec2{bo.Scale[0], bo.Scale[1]},
			Offset:    render3d.LightmapVec2{bo.Offset[0], bo.Offset[1]},
			Intensity: 1,
			UV2:       uv2Doc,
		}
	}
	if uv2Bin.Len() > 0 {
		files[uv2BinPath] = uv2Bin.Bytes()
	}

	// Bake LightProbeGrid for dynamic objects.
	var probeGrid *render3d.LightProbeGrid
	var sidecarProbeGrid string
	stats := low.Stats
	if opts.GenerateProbeGrid {
		sidecarProbeGrid = probeGridPath
		if probeBounds.Empty() {
			probeBounds = math3d.AABB{Min: math3d.Vec3{X: -1, Y: 0, Z: -1}, Max: math3d.Vec3{X: 1, Y: 2, Z: 1}}
		}
		if !explicitProbeBounds {
			// Inset auto-derived bounds slightly inside room geometry so corner probes sit inside open space rather than buried inside walls.
			probeBounds = insetProbeBounds(probeBounds)
		}
		probeGrid, err = BakeLightProbeGrid(low.BVH, bakeScene, probeBounds, probeCounts, opts)
		if err != nil {
			return nil, err
		}
		pgDoc, err := render3d.LightProbeGridToDoc(probeGrid)
		if err != nil {
			return nil, fmt.Errorf("lightbake: probe grid doc: %w", err)
		}
		pgYAML, err := render3d.EncodeLightProbeGrid(pgDoc)
		if err != nil {
			return nil, fmt.Errorf("lightbake: encode probe grid: %w", err)
		}
		files[probeGridPath] = pgYAML
		stats.Probes = len(probeGrid.Probes)
	}

	sidecar := &render3d.LightmapSidecarDoc{
		Version:     render3d.LightmapSidecarVersion,
		SceneHash:   sceneformat.LightmapSceneHash(doc),
		Directional: opts.Directional,
		ProbeGrid:   sidecarProbeGrid,
		Atlases:     atlasDocs,
		Objects:     objDocs,
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		return nil, fmt.Errorf("lightbake: encode sidecar: %w", err)
	}
	files[sidecarPath] = sidecarYAML

	return &BakeResult{
		SidecarPath: sidecarPath,
		Sidecar:     sidecar,
		ProbeGrid:   probeGrid,
		Files:       files,
		Stats:       stats,
	}, nil
}

// volumeAttenuation returns the tracer's AttenuationDistance and AttenuationColor for v, or zeros where v absorbs nothing: a thin wall has no inside, and an infinite distance or a white color takes no light away.
func volumeAttenuation(v scenemodel.MaterialVolume) (float32, math3d.Vec3) {
	c := v.AttenuationColor
	if !(v.ThicknessFactor > 0) || !(v.AttenuationDistance > 0) || !isFinite32(v.AttenuationDistance) || c.X >= 1 && c.Y >= 1 && c.Z >= 1 {
		return 0, math3d.Vec3{}
	}
	if c == (math3d.Vec3{}) {
		// The tracer takes a zero color for no absorption, where a black volume lets next to nothing through.
		c = math3d.Vec3{X: 1e-6, Y: 1e-6, Z: 1e-6}
	}
	return v.AttenuationDistance, c
}

// partMaterial converts a built part's material into the tracer's Material.
func partMaterial(p *scenemodel.Part) Material {
	mat := Material{
		BaseColor:          p.Material.BaseColor.XYZ(),
		Metallic:           p.Material.Metallic,
		Roughness:          p.Material.Roughness,
		Clearcoat:          p.Material.Clearcoat,
		ClearcoatRoughness: p.Material.ClearcoatRoughness,
		Transmission:       p.Material.Transmission,
		IOR:                p.Material.IOR,
		Specular: MaterialSpecular{
			Enabled: p.Material.Specular.Enabled,
			Factor:  p.Material.Specular.Factor,
			Color:   p.Material.Specular.Color,
		},
		Iridescence: MaterialIridescence{
			Factor:           p.Material.Iridescence.Factor,
			IOR:              p.Material.Iridescence.IOR,
			ThicknessMinimum: p.Material.Iridescence.ThicknessMinimum,
			ThicknessMaximum: p.Material.Iridescence.ThicknessMaximum,
		},
		Emissive:     p.Material.Emissive,
		NoFog:        p.Material.NoFog,
		DoubleSided:  p.Material.DoubleSided,
		BevelRadius:  p.Material.Bevel.Radius,
		BevelSamples: p.Material.Bevel.Samples,
		AORadius:     p.Material.AmbientOcclusion.Radius,
		AOStrength:   p.Material.AmbientOcclusion.Strength,
		AOSamples:    p.Material.AmbientOcclusion.Samples,
		AOColor:      p.Material.AmbientOcclusion.Color,
	}
	if p.Material.Transmission > 0 {
		// Only refracted light splits; an opaque material keeps the zero value, which leaves its bake eligible for the RayQuery path.
		mat.Dispersion = p.Material.Dispersion
		// A volume always has an attenuation distance, so one without a thickness says that the surface is thin.
		mat.ThinWalled = p.Material.Volume.AttenuationDistance > 0 && p.Material.Volume.ThicknessFactor == 0
		mat.AttenuationDistance, mat.AttenuationColor = volumeAttenuation(p.Material.Volume)
	}
	sampler := func(t *scenemodel.Texture) *render3d.SamplerOptions {
		s := t.Sampler
		return &s
	}
	if t := p.Material.BaseColorTexture; t != nil {
		mat.BaseColorTexture = t.Image
		mat.Samplers.BaseColor = sampler(t)
	}
	if t := p.Material.MetallicRoughnessTexture; t != nil {
		mat.MetallicRoughnessTexture = t.Image
		mat.Samplers.MetallicRoughness = sampler(t)
	}
	if t := p.Material.NormalTexture; t != nil {
		mat.NormalTexture = t.Image
		mat.NormalScale = p.Material.NormalScale
		mat.Samplers.Normal = sampler(t)
	}
	if t := p.Material.EmissiveTexture; t != nil {
		mat.EmissiveTexture = t.Image
		mat.Samplers.Emissive = sampler(t)
	}
	if t := p.Material.OcclusionTexture; t != nil {
		mat.OcclusionTexture = t.Image
		mat.OcclusionStrength = p.Material.OcclusionStrength
		mat.Samplers.Occlusion = sampler(t)
	}
	mat.AlphaMode = p.Material.AlphaMode
	if p.Material.AlphaHash && mat.AlphaMode == render3d.AlphaOpaque {
		// Alpha hashing is a screen-space dither of the same coverage stochastic transparency integrates.
		mat.AlphaMode = render3d.AlphaBlend
	}
	mat.Alpha = p.Material.BaseColor.W
	mat.AlphaCutoff = p.Material.AlphaCutoff
	mat.UVTransform = p.Material.UVTransform
	if r := p.Material.UVRotation; mat.UVTransform.Rotation == 0 && isFinite32(r) {
		mat.UVTransform.Rotation = r
	}
	if p.Material.UVTexCoord == 1 {
		mat.UVSet = 1
	}
	mat.SlotUVs = p.Material.SlotUVs
	if lobes := p.Material.LobeTextureUVs(); lobes != mat.lobeUVs() {
		mat.LobeUVs = &lobes
	}
	mat.Unlit = p.Material.Unlit
	if t := p.Material.TransmissionTexture; t != nil {
		mat.TransmissionTexture = t.Image
		mat.Samplers.Transmission = sampler(t)
	}
	if t := p.Material.SpecularTexture; t != nil {
		mat.SpecularTexture = t.Image
		mat.Samplers.Specular = sampler(t)
	}
	if t := p.Material.SpecularColorTexture; t != nil {
		mat.SpecularColorTexture = t.Image
		mat.Samplers.SpecularColor = sampler(t)
	}
	if t := p.Material.IridescenceTexture; t != nil {
		mat.IridescenceTexture = t.Image
		mat.Samplers.Iridescence = sampler(t)
	}
	if t := p.Material.IridescenceThicknessTexture; t != nil {
		mat.IridescenceThicknessTexture = t.Image
		mat.Samplers.IridescenceThickness = sampler(t)
	}
	mat.Triplanar = p.Material.Triplanar
	if t := p.Material.DisplacementTexture; t != nil && p.Material.Shader == nil {
		mat.DisplacementTexture = t.Image
		mat.Displacement = p.Material.Displacement
		mat.Samplers.Displacement = sampler(t)
	}
	// Renderer shades sheen and subsurface on its opaque PBR pipelines only, not on transmissive or toon parts.
	if !p.Material.Unlit && p.Material.Shader == nil && !(p.Material.Transmission > 0) && p.Material.Shading != scenemodel.MaterialToon {
		mat.Anisotropy = p.Material.Anisotropy
		mat.Sheen, mat.Subsurface = p.Material.Sheen, p.Material.Subsurface
		for _, s := range []struct {
			tex  *scenemodel.Texture
			img  *image.Image
			samp **render3d.SamplerOptions
		}{
			{p.Material.SheenColorTexture, &mat.SheenColorTexture, &mat.Samplers.SheenColor},
			{p.Material.SheenRoughnessTexture, &mat.SheenRoughnessTexture, &mat.Samplers.SheenRoughness},
			{p.Material.SubsurfaceTexture, &mat.SubsurfaceTexture, &mat.Samplers.Subsurface},
			{p.Material.SubsurfaceColorTexture, &mat.SubsurfaceColorTexture, &mat.Samplers.SubsurfaceColor},
			{p.Material.ThicknessTexture, &mat.ThicknessTexture, &mat.Samplers.Thickness},
		} {
			if s.tex != nil {
				*s.img, *s.samp = s.tex.Image, sampler(s.tex)
			}
		}
	}
	// Renderer applies a blend mode to blended parts only, and draws transmissive ones with normal blending whatever it says.
	if p.Material.AlphaMode == render3d.AlphaBlend && !(p.Material.Transmission > 0 && !p.Material.Unlit) {
		mat.Blend = p.Material.Blend
	}
	// Renderer draws COLOR_0 unless the part is transmissive or has a custom shader (scenemodel's drawsVertexColors).
	mat.VertexColors = len(p.VertexColors) > 0 && !(p.Material.Transmission > 0 && !p.Material.Unlit) && p.Material.Shader == nil
	return mat
}

// applyObjectColor multiplies mat's base color by d's object color (its tint, selfModulate and the modulate of it and its ancestors), as Renderer does.
func applyObjectColor(mat *Material, d *scenemodel.Drawable) {
	if c, ok := d.ObjectColor(); ok {
		mat.BaseColor = math3d.Vec3{X: mat.BaseColor.X * c.X, Y: mat.BaseColor.Y * c.Y, Z: mat.BaseColor.Z * c.Z}
	}
}

// isEffect reports whether m blends with a lighter, multiply or screen mode, or is a label or sprite overlay.
func (m *Material) isEffect() bool {
	return m.overlay || (m.AlphaMode == render3d.AlphaBlend && m.Blend != scenemodel.MaterialBlendNormal)
}

// decodeKTX2Textures fills in the images of mat's textures that p's material holds as KTX2 containers, which have no decoded Image, by decoding each container's base level through cache. It names the texture in its error rather than leave the material untextured.
func decodeKTX2Textures(mat *Material, p *scenemodel.Part, cache map[*scenemodel.Texture]image.Image) error {
	slots := []struct {
		name string
		tex  *scenemodel.Texture
		dst  *image.Image
	}{
		{"base color", p.Material.BaseColorTexture, &mat.BaseColorTexture},
		{"metallic-roughness", p.Material.MetallicRoughnessTexture, &mat.MetallicRoughnessTexture},
		{"normal", p.Material.NormalTexture, &mat.NormalTexture},
		{"emissive", p.Material.EmissiveTexture, &mat.EmissiveTexture},
		{"occlusion", p.Material.OcclusionTexture, &mat.OcclusionTexture},
		{"transmission", p.Material.TransmissionTexture, &mat.TransmissionTexture},
		{"specular", p.Material.SpecularTexture, &mat.SpecularTexture},
		{"specular color", p.Material.SpecularColorTexture, &mat.SpecularColorTexture},
		{"iridescence", p.Material.IridescenceTexture, &mat.IridescenceTexture},
		{"iridescence thickness", p.Material.IridescenceThicknessTexture, &mat.IridescenceThicknessTexture},
		{"sheen color", p.Material.SheenColorTexture, &mat.SheenColorTexture},
		{"sheen roughness", p.Material.SheenRoughnessTexture, &mat.SheenRoughnessTexture},
		{"subsurface", p.Material.SubsurfaceTexture, &mat.SubsurfaceTexture},
		{"subsurface color", p.Material.SubsurfaceColorTexture, &mat.SubsurfaceColorTexture},
		{"thickness", p.Material.ThicknessTexture, &mat.ThicknessTexture},
		{"displacement", p.Material.DisplacementTexture, &mat.DisplacementTexture},
	}
	for _, s := range slots {
		if s.tex == nil || s.tex.Image != nil || s.tex.KTX2 == nil {
			continue
		}
		img, ok := cache[s.tex]
		if !ok {
			// The color space follows the slot, as Renderer uploads it: the decoded bytes are sRGB for base color and emissive, linear for the rest.
			dec, err := ktx2.DecodeRGBA(s.tex.KTX2.Bytes, 0)
			if err != nil {
				return fmt.Errorf("%s texture %s: decode KTX2: %w", s.name, s.tex.Name, err)
			}
			img = dec
			cache[s.tex] = img
		}
		*s.dst = img
	}
	return nil
}

// staticLightFromScene converts a built light at its node's current world transform into a StaticLight; it reports false for light kinds the tracer does not evaluate.
func staticLightFromScene(l *scenemodel.Light, ktx2Cache map[*scenemodel.Texture]image.Image) (StaticLight, bool, error) {
	var kind LightKind
	switch l.Doc.Kind {
	case sceneformat.LightDirectional:
		kind = LightDirectional
	case sceneformat.LightPoint:
		kind = LightPoint
	case sceneformat.LightSpot:
		kind = LightSpot
	case sceneformat.LightArea:
		kind = LightArea
	default:
		return StaticLight{}, false, nil
	}
	wt := l.Node.WorldTransform()
	rot := wt.Rot.Norm()
	dir := rot.RotateVec3(math3d.Vec3Forward())
	if dir.LenSq() <= 1e-12 {
		dir = math3d.Vec3Forward()
	}
	sl := StaticLight{
		Kind:           kind,
		Position:       wt.Pos,
		Direction:      dir,
		Color:          lightLinearColor(&l.Doc),
		Intensity:      l.Doc.EffectiveIntensity(),
		Range:          l.Doc.Range,
		InnerConeAngle: math3d.DegToRad(l.Doc.InnerCone),
		OuterConeAngle: math3d.DegToRad(l.Doc.EffectiveOuterCone()),
		LightMask:      l.Doc.LightMask,
		SpecularCut:    l.Doc.SpecularCut(),
		ShadowMask:     l.Doc.ShadowMask,
	}
	if kind == LightSpot {
		up := rot.RotateVec3(math3d.Vec3Up())
		if up.LenSq() <= 1e-12 {
			up = math3d.Vec3Up()
		}
		sl.Up = up
		if l.Projector != nil {
			img, err := decodeProjectorImage(l.Projector, ktx2Cache)
			if err != nil {
				return StaticLight{}, false, fmt.Errorf("lightbake: light %q projector %q: %w", l.Object, l.Projector.Name, err)
			}
			sl.Projector = img
		}
	}
	if kind == LightPoint && l.Projector != nil {
		img, err := decodeProjectorImage(l.Projector, ktx2Cache)
		if err != nil {
			return StaticLight{}, false, fmt.Errorf("lightbake: light %q projector %q: %w", l.Object, l.Projector.Name, err)
		}
		sl.Projector = img
		sl.Rotation = rot
	}
	if kind == LightPoint || kind == LightSpot {
		sl.Radius = l.Doc.Radius
	}
	if kind == LightArea {
		// The rectangle spans the node's local X and Y, scaled by its world scale, as scenemodel.Built.SceneLights builds render3d.AreaLight.
		sl.Right = rot.RotateVec3(math3d.Vec3Right())
		sl.Width = l.Doc.Size[0] * float32(math.Abs(float64(wt.Scale.X)))
		sl.Height = l.Doc.Size[1] * float32(math.Abs(float64(wt.Scale.Y)))
		if l.Doc.Shape == sceneformat.AreaDisk {
			sl.Shape = render3d.AreaShapeDisk
		}
		// Left at zero, the full spread, for 180 degrees, which a conversion to radians could round below pi.
		if spread := l.Doc.EffectiveSpread(); spread < 180 {
			sl.Spread = math3d.DegToRad(spread)
		}
		if l.Doc.Portal {
			sl.Portal, sl.Intensity = true, 0
		}
	}
	if kind == LightDirectional {
		sl.Angle = math3d.DegToRad(l.Doc.Angle)
	}
	return sl, true, nil
}

func insetProbeBounds(b math3d.AABB) math3d.AABB {
	sz := b.Size()
	inset := math3d.Vec3{
		X: min(sz.X*0.15, 0.5),
		Y: min(sz.Y*0.18, 0.6),
		Z: min(sz.Z*0.15, 0.5),
	}
	lo := b.Min.Add(inset)
	hi := b.Max.Sub(inset)
	if lo.X > hi.X {
		mid := 0.5 * (b.Min.X + b.Max.X)
		lo.X, hi.X = mid, mid
	}
	if lo.Y > hi.Y {
		mid := 0.5 * (b.Min.Y + b.Max.Y)
		lo.Y, hi.Y = mid, mid
	}
	if lo.Z > hi.Z {
		mid := 0.5 * (b.Min.Z + b.Max.Z)
		lo.Z, hi.Z = mid, mid
	}
	return math3d.AABB{Min: lo, Max: hi}
}

func buildBakeSky(env *scenemodel.Environment) Sky {
	if env == nil || !env.Present {
		return Sky{}
	}
	s := Sky{
		Ambient: env.Ambient.Color.Scale(env.Ambient.Intensity),
	}
	if env.Doc.Sky == nil {
		return s
	}
	s.Enabled = true
	s.Intensity = 1
	switch env.SkyKind {
	case sceneformat.SkyColor:
		s.SolidColor = env.SkyColor
	case sceneformat.SkyGradient:
		s.Gradient = true
		s.Zenith = parseCSSLinearRGB(env.Doc.Sky.EffectiveZenith())
		s.Horizon = parseCSSLinearRGB(env.Doc.Sky.EffectiveHorizon())
		s.Ground = parseCSSLinearRGB(env.Doc.Sky.EffectiveGround())
		if rotation, ok := scenemodel.SkyRotationMatrix(env.Doc.Sky.Rotation); ok {
			s.GradientRotation = &rotation
		}
	case sceneformat.SkyHDR, sceneformat.SkyProcedural, sceneformat.SkyPhysical, sceneformat.SkyStudio:
		s.Cubemap = env.SkyCubemap
		if env.IBLIntensity > 0 {
			s.Intensity = env.IBLIntensity
		}
	default:
		s.Enabled = false
	}
	return s
}

// lightLinearColor returns a static light's linear RGB tint the way scenemodel shades it in real time: its ColorLinear when set or its CSS color converted to linear light, multiplied component-wise by render3d.BlackbodyColor of its temperature when one is set.
func lightLinearColor(doc *sceneformat.LightDoc) math3d.Vec3 {
	var c math3d.Vec3
	if doc != nil && doc.ColorLinear != nil {
		c = math3d.Vec3{X: doc.ColorLinear[0], Y: doc.ColorLinear[1], Z: doc.ColorLinear[2]}
	} else {
		c = parseCSSLinearRGB(doc.EffectiveColor())
	}
	if doc != nil && doc.Temperature != nil {
		t := render3d.BlackbodyColor(*doc.Temperature)
		c.X *= t.X
		c.Y *= t.Y
		c.Z *= t.Z
	}
	return c
}

func parseCSSLinearRGB(css string) math3d.Vec3 {
	rgb, err := csscolor.ParseLinearRGB(css)
	if err != nil {
		return math3d.Vec3One()
	}
	return math3d.Vec3{X: rgb[0], Y: rgb[1], Z: rgb[2]}
}
