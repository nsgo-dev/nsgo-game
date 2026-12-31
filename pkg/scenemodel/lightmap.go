package scenemodel

import (
	"errors"
	"fmt"
	"image"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// BuildOptions configures [BuildWith].
type BuildOptions struct {
	// ScenePath is the slash-separated project path of the scene file (such as "scenes/level.scene.yaml").
	// When SceneDoc.Lightmaps and LightmapSidecar are empty, BuildWith looks for a companion sidecar at
	// render3d.LightmapSidecarPath(ScenePath) and loads it if it exists.
	ScenePath string
	// LightmapSidecar explicitly names the *.lightmaps.yaml sidecar path to load, overriding
	// SceneDoc.Lightmaps and ScenePath auto-discovery.
	LightmapSidecar string
	// PickColliders makes BuildWith call Built.AttachMeshColliders, so scene3d's raycasts and picks hit the triangles each drawing node draws. Off by default: without it, a built node has no collider and picking falls back to its LocalBounds box, which hits the empty corners of round or concave geometry and reports axis-aligned normals and TriangleIndex -1.
	PickColliders bool
	// MaterialVariants keeps each glTF primitive's KHR_materials_variants mappings on Part.Variants and lists the variants in Built.Variants, so ExportGLB writes them back. Off by default: Renderer never draws a variant material, yet keeping it builds the material and decodes its textures, which costs load time and memory and fails the build when a texture only a variant uses cannot be loaded.
	MaterialVariants bool
	// PhysicsLayers optionally resolves named collision layers and masks on cloth3d and collider3d components when building cloth simulations.
	PhysicsLayers *sceneformat.PhysicsLayerTable
	// WorldGravity3D optionally sets the 3D world gravity passed to 3D particle emitters (overriding any gravity read from game.yaml or a sceneformat.PhysicsGravityResolver).
	WorldGravity3D *math3d.Vec3
	// IgnoreDataLayers builds every object as if the scene declared no data layers (SceneDoc.DataLayers), whatever their states and editor-only flags, as an editor's viewport shows a scene for editing. The Built then has no data layers for Built.SetDataLayer to switch. Off by default, so a game builds the objects the layers allow and leaves editor-only ones out, as sceneformat.Build and sceneformat.PartitionScene do.
	IgnoreDataLayers bool
}

// LightmapTexture is a decoded baked lightmap image (an 8-bit PNG image for RGBM/RGBD/sRGB/linear
// or a linear Radiance *render3d.HDRImage for .hdr atlases) shared by every Part that samples it.
type LightmapTexture struct {
	// Name identifies the texture source for debug labels.
	Name string
	// Image holds the decoded 8-bit image when the lightmap is not a Radiance .hdr file.
	Image image.Image
	// HDR holds the decoded linear floating-point Radiance image when the lightmap is a .hdr file.
	HDR *render3d.HDRImage
	// Encoding specifies how texels decode to linear irradiance.
	Encoding render3d.LightmapEncoding
	// RGBMMaxRange sets the peak multiplier for render3d.LightmapRGBM (0 uses DefaultRGBMMaxRange).
	RGBMMaxRange float32
	// Sampler configures filtering and wrapping (defaults to linear clamp-to-edge).
	Sampler render3d.SamplerOptions
}

// PartLightmap binds a Part to its baked lightmap texture, atlas UV transform, encoding, and intensity.
type PartLightmap struct {
	// Texture is the primary baked irradiance lightmap texture.
	Texture *LightmapTexture
	// DirectionalTexture is an optional companion L1 SH directional lightmap texture.
	DirectionalTexture *LightmapTexture
	// ShadowmaskTexture is an optional companion 4-channel linear RGBA8 static shadowmask texture for mixed lights.
	ShadowmaskTexture *LightmapTexture
	// ShadowmaskLights lists up to 4 scene light object IDs corresponding to the R, G, B, and A channels of ShadowmaskTexture.
	ShadowmaskLights []string
	// UVTransform maps UV2 (TEXCOORD_1) into the lightmap atlas sub-rectangle.
	UVTransform render3d.UVTransform
	// Encoding specifies how Texture texels decode to linear irradiance.
	Encoding render3d.LightmapEncoding
	// Intensity scales decoded irradiance when shading.
	Intensity float32
	// RGBMMaxRange sets the peak multiplier for render3d.LightmapRGBM (0 uses DefaultRGBMMaxRange).
	RGBMMaxRange float32
	// FromSidecar reports whether this lightmap came from the scene's .lightmaps.yaml sidecar.
	FromSidecar bool
}

// HasLightmaps reports whether any part in b carries a baked lightmap (from a sidecar or glTF extension).
func (b *Built) HasLightmaps() bool {
	if b == nil {
		return false
	}
	for _, d := range b.Drawables {
		for i := range d.Parts {
			if d.Parts[i].Lightmap != nil && d.Parts[i].Lightmap.Texture != nil {
				return true
			}
		}
	}
	return false
}

// HasBakedLightProbeGrid reports whether b has at least one visible, enabled light probe grid with baked SH data.
func (b *Built) HasBakedLightProbeGrid() bool {
	if b == nil {
		return false
	}
	for _, lpg := range b.LightProbeGrids {
		if lpg == nil || lpg.Grid == nil {
			continue
		}
		if lpg.Node != nil && (!lpg.Node.EffectiveVisible() || !lpg.Node.EffectiveEnabled()) {
			continue
		}
		return true
	}
	return false
}

var (
	errNoLightmapSidecarResolver = errors.New("loading a lightmap sidecar requires a LightmapSidecarResolver")
	errNoBytesResolver           = errors.New("loading a generated UV2 .bin buffer requires a BytesResolver")
)

type gltfLightmapKey struct {
	doc     *gltf.Document
	image   int
	sampler int
	enc     render3d.LightmapEncoding
}

func (g *gltfObject) gltfPartLightmap(mi int) (*PartLightmap, *gltf.LightmapRef, error) {
	if g.override != "" && !g.overlay || mi < 0 || mi >= len(g.doc.Materials) {
		return nil, nil, nil
	}
	ref, err := g.doc.MaterialLightmap(mi)
	if err != nil {
		return nil, nil, fmt.Errorf("material %d lightmap: %w", mi, err)
	}
	if ref == nil {
		return nil, nil, nil
	}
	enc := render3d.LightmapLinear
	if ref.Encoding != "" {
		enc, err = render3d.ParseLightmapEncoding(ref.Encoding)
		if err != nil {
			return nil, nil, fmt.Errorf("material %d lightmap: %w", mi, err)
		}
	}
	ti := ref.Texture.TextureIndex
	if ti < 0 || ti >= len(g.doc.Textures) {
		return nil, nil, fmt.Errorf("material %d lightmap texture %d out of range", mi, ti)
	}
	t := &g.doc.Textures[ti]
	if t.Source < 0 {
		return nil, ref, nil
	}
	key := gltfLightmapKey{doc: g.doc, image: t.Source, sampler: t.Sampler, enc: enc}
	lt, ok := g.gltfLightmaps[key]
	if !ok {
		samp := render3d.SamplerLinearClamp()
		if t.Sampler >= 0 && t.Sampler < len(g.doc.Samplers) {
			var err error
			samp, _, err = render3d.SamplerOptionsFromGLTF(g.doc.Samplers[t.Sampler])
			if err != nil {
				return nil, nil, fmt.Errorf("material %d lightmap sampler: %w", mi, err)
			}
		}
		img, err := g.doc.DecodeImage(t.Source)
		if err != nil {
			return nil, nil, fmt.Errorf("material %d lightmap image %d: %w", mi, t.Source, err)
		}
		name := fmt.Sprintf("lightmap image %d", t.Source)
		if n := g.doc.Images[t.Source].Name; n != "" {
			name = fmt.Sprintf("lightmap image %d (%s)", t.Source, n)
		}
		lt = &LightmapTexture{
			Name:         name,
			Image:        img,
			Encoding:     enc,
			RGBMMaxRange: ref.RGBMMaxRange,
			Sampler:      samp,
		}
		if g.gltfLightmaps == nil {
			g.gltfLightmaps = make(map[gltfLightmapKey]*LightmapTexture)
		}
		g.gltfLightmaps[key] = lt
	}
	plm := &PartLightmap{
		Texture:      lt,
		UVTransform:  render3d.UVTransform{Scale: ref.UVScale, Offset: ref.UVOffset}.Normalized(),
		Encoding:     enc,
		Intensity:    ref.Intensity,
		RGBMMaxRange: ref.RGBMMaxRange,
	}
	return plm, ref, nil
}

func (b *builder) applyLightmapSidecar(doc *sceneformat.SceneDoc, opts BuildOptions) error {
	sidecarPath := strings.TrimSpace(opts.LightmapSidecar)
	required := sidecarPath != ""
	if sidecarPath == "" && doc != nil && strings.TrimSpace(doc.Lightmaps) != "" {
		sidecarPath = strings.TrimSpace(doc.Lightmaps)
		required = true
	}
	if sidecarPath == "" && strings.TrimSpace(opts.ScenePath) != "" {
		sidecarPath = render3d.LightmapSidecarPath(strings.TrimSpace(opts.ScenePath))
		required = false
	}
	if sidecarPath == "" {
		return nil
	}
	lr, ok := b.models.(LightmapSidecarResolver)
	if !ok {
		if !required {
			return nil
		}
		return fmt.Errorf("scenemodel: lightmap sidecar %q: %w", sidecarPath, errNoLightmapSidecarResolver)
	}
	sidecar, err := lr.LightmapSidecar(sidecarPath)
	if err != nil {
		if !required && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("scenemodel: lightmap sidecar %q: %w", sidecarPath, err)
	}
	if sidecar == nil {
		return nil
	}
	b.built.LightmapSidecar = sidecar

	// Attach baked probe grid referenced by the sidecar so dynamic objects receive baked GI.
	if sidecar.ProbeGrid != "" {
		alreadyLoaded := false
		for _, existing := range b.built.LightProbeGrids {
			if existing != nil && existing.Doc.Data == sidecar.ProbeGrid && existing.Grid != nil {
				alreadyLoaded = true
				break
			}
		}
		if !alreadyLoaded {
			pr, ok := b.models.(LightProbeGridResolver)
			if !ok {
				return fmt.Errorf("scenemodel: lightmap sidecar %q probeGrid %q: %w", sidecarPath, sidecar.ProbeGrid, errNoLightProbeResolver)
			}
			grid, err := pr.LightProbeGrid(sidecar.ProbeGrid)
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q probeGrid %q: %w", sidecarPath, sidecar.ProbeGrid, err)
			}
			if grid != nil {
				b.built.LightProbeGrids = append(b.built.LightProbeGrids, &LightProbeGrid{
					Object: "__lightmap_probes__",
					Doc:    sceneformat.LightProbeGridDoc{Data: sidecar.ProbeGrid},
					Grid:   grid,
				})
			}
		}
	}

	type atlasEntry struct {
		doc        render3d.LightmapAtlasDoc
		tex        *LightmapTexture
		dir        *LightmapTexture
		shadowmask *LightmapTexture
	}
	atlases := make(map[string]atlasEntry, len(sidecar.Atlases))
	for _, a := range sidecar.Atlases {
		enc, err := render3d.ParseSidecarLightmapEncoding(a.Encoding)
		if err != nil {
			return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q: %w", sidecarPath, a.ID, err)
		}
		lt := &LightmapTexture{
			Name:         a.Path,
			Encoding:     enc,
			RGBMMaxRange: a.RGBMMaxRange,
			Sampler:      render3d.SamplerLinearClamp(),
		}
		isHDR := a.Encoding == "hdr" || strings.EqualFold(path.Ext(a.Path), ".hdr") || strings.EqualFold(path.Ext(a.Path), ".pic")
		if isHDR {
			hr, ok := b.models.(HDRResolver)
			if !ok {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q (%q): %w", sidecarPath, a.ID, a.Path, errNoHDRResolver)
			}
			hdrImg, err := hr.HDR(a.Path)
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q (%q): %w", sidecarPath, a.ID, a.Path, err)
			}
			if hdrImg == nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q (%q): HDRResolver returned nil", sidecarPath, a.ID, a.Path)
			}
			lt.HDR = hdrImg
			lt.Encoding = render3d.LightmapLinear
		} else {
			ir, ok := b.models.(ImageResolver)
			if !ok {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q (%q): image loading requires ImageResolver", sidecarPath, a.ID, a.Path)
			}
			img, err := ir.Image(a.Path)
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q (%q): %w", sidecarPath, a.ID, a.Path, err)
			}
			lt.Image = img
		}
		var dirTex *LightmapTexture
		if a.DirectionalPath != "" {
			ir, ok := b.models.(ImageResolver)
			if !ok {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q directional %q: requires ImageResolver", sidecarPath, a.ID, a.DirectionalPath)
			}
			dimg, err := ir.Image(a.DirectionalPath)
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q directional %q: %w", sidecarPath, a.ID, a.DirectionalPath, err)
			}
			dirTex = &LightmapTexture{
				Name:     a.DirectionalPath,
				Image:    dimg,
				Encoding: render3d.LightmapLinear,
				Sampler:  render3d.SamplerLinearClamp(),
			}
		}
		var smTex *LightmapTexture
		if a.ShadowmaskPath != "" {
			ir, ok := b.models.(ImageResolver)
			if !ok {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q shadowmask %q: requires ImageResolver", sidecarPath, a.ID, a.ShadowmaskPath)
			}
			simg, err := ir.Image(a.ShadowmaskPath)
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q atlas %q shadowmask %q: %w", sidecarPath, a.ID, a.ShadowmaskPath, err)
			}
			smTex = &LightmapTexture{
				Name:     a.ShadowmaskPath,
				Image:    simg,
				Encoding: render3d.LightmapLinear,
				Sampler:  render3d.SamplerLinearClamp(),
			}
		}
		atlases[a.ID] = atlasEntry{doc: a, tex: lt, dir: dirTex, shadowmask: smTex}
	}

	// Index built parts per object ID in deterministic document order.
	type partLoc struct {
		di int
		pi int
	}
	objParts := make(map[string][]partLoc)
	for di, d := range b.built.Drawables {
		// A light bake leaves out drawables of a coarser level and does not count their parts.
		if d.LODLevel() > 0 {
			continue
		}
		for pi := range d.Parts {
			objParts[d.Object] = append(objParts[d.Object], partLoc{di: di, pi: pi})
		}
	}

	uv2BufCache := make(map[string][]byte)
	for _, entry := range sidecar.Objects {
		locs := objParts[entry.Object]
		if entry.Part < 0 || entry.Part >= len(locs) {
			continue
		}
		loc := locs[entry.Part]
		part := &b.built.Drawables[loc.di].Parts[loc.pi]
		atlas, ok := atlases[entry.Atlas]
		if !ok {
			return fmt.Errorf("scenemodel: lightmap sidecar %q object %q references unknown atlas %q", sidecarPath, entry.Object, entry.Atlas)
		}
		enc := atlas.tex.Encoding
		if entry.Encoding != "" {
			var err error
			enc, err = render3d.ParseSidecarLightmapEncoding(entry.Encoding)
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q object %q: %w", sidecarPath, entry.Object, err)
			}
		}
		if entry.UV2.Source == render3d.LightmapUV2Bin {
			bufData, ok := uv2BufCache[entry.UV2.Buffer]
			if !ok {
				br, ok := b.models.(BytesResolver)
				if !ok {
					return fmt.Errorf("scenemodel: lightmap sidecar %q object %q uv2 %q: %w", sidecarPath, entry.Object, entry.UV2.Buffer, errNoBytesResolver)
				}
				var err error
				bufData, err = br.Bytes(entry.UV2.Buffer)
				if err != nil {
					return fmt.Errorf("scenemodel: lightmap sidecar %q object %q uv2 %q: %w", sidecarPath, entry.Object, entry.UV2.Buffer, err)
				}
				uv2BufCache[entry.UV2.Buffer] = bufData
			}
			uv2s, err := render3d.DecodeUV2Buffer(bufData, entry.UV2.ByteOffset, entry.UV2.VertexCount)
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap sidecar %q object %q uv2: %w", sidecarPath, entry.Object, err)
			}
			// Chosen before the per-corner expansion drops the canonical mesh key it tells apart.
			meshID := b.replacedMeshID(part.MeshID, part.meshKey)
			if entry.UV2.PerCorner {
				expanded, err := expandMeshWithCornerUV2(part.Mesh, uv2s)
				if err != nil {
					return fmt.Errorf("scenemodel: lightmap sidecar %q object %q uv2: %w", sidecarPath, entry.Object, err)
				}
				if len(part.Mesh.Indices) > 0 {
					part.VertexColors = cornerColors(part.VertexColors, part.Mesh)
					part.Skin = cornerSkin(part.Skin, part.Mesh.Indices)
					part.meshKey = meshKey{}
				}
				part.Mesh = expanded
			} else {
				if len(uv2s) != len(part.Mesh.Positions) {
					return fmt.Errorf("scenemodel: lightmap sidecar %q object %q uv2 count %d does not match vertex count %d", sidecarPath, entry.Object, len(uv2s), len(part.Mesh.Positions))
				}
				// The part keeps its canonical mesh key, sharing the GPU mesh of the same geometry: only its lightmap mesh, built per part, carries these UV2, and a lightmapped part never reads the surface map UV2 cached per GPU mesh (syncSurfaceMapPart).
				part.Mesh.UV2s = uv2s
			}
			part.MeshID = meshID
			if len(part.LODs) > 0 {
				// Level 0 mirrors the part (PartLOD), and Renderer draws it from the level's own Mesh, MeshID and mesh key.
				lv := &part.LODs[0]
				lv.Mesh, lv.MeshID, lv.VertexColors, lv.Skin, lv.meshKey = part.Mesh, part.MeshID, part.VertexColors, part.Skin, part.meshKey
				lv.Triangles, lv.Vertices = meshTriCount(part.Mesh), uint32(len(part.Mesh.Positions))
			}
			setPartLODLevels(part)
		}
		part.Lightmap = &PartLightmap{
			Texture:            atlas.tex,
			DirectionalTexture: atlas.dir,
			ShadowmaskTexture:  atlas.shadowmask,
			ShadowmaskLights:   slices.Clone(atlas.doc.ShadowmaskLights),
			UVTransform: render3d.UVTransform{
				Scale:  [2]float32{entry.Scale[0], entry.Scale[1]},
				Offset: [2]float32{entry.Offset[0], entry.Offset[1]},
			}.Normalized(),
			Encoding:     enc,
			Intensity:    entry.Intensity,
			RGBMMaxRange: atlas.doc.RGBMMaxRange,
			FromSidecar:  true,
		}
	}
	return nil
}

// expandMeshWithCornerUV2 expands m's triangles into a non-indexed triangle list so each corner
// carries its exact UV2 coordinate across chart seams.
func expandMeshWithCornerUV2(m render3d.Mesh, cornerUV2 []math3d.Vec2) (render3d.Mesh, error) {
	idx := m.Indices
	if len(idx) == 0 {
		if len(cornerUV2) != len(m.Positions) {
			return render3d.Mesh{}, fmt.Errorf("corner UV2 count %d does not match non-indexed vertex count %d", len(cornerUV2), len(m.Positions))
		}
		out := m
		out.UV2s = slices.Clone(cornerUV2)
		return out, nil
	}
	if len(cornerUV2) != len(idx) {
		return render3d.Mesh{}, fmt.Errorf("corner UV2 count %d does not match index count %d", len(cornerUV2), len(idx))
	}
	n := len(idx)
	hasNormals := len(m.Normals) == len(m.Positions)
	hasUV0 := len(m.UVs) == len(m.Positions)
	hasTangents := len(m.Tangents) == len(m.Positions)
	hasLinearColors := len(m.LinearColors) == len(m.Positions)
	out := render3d.Mesh{
		Positions: make([]math3d.Vec3, n),
		UV2s:      slices.Clone(cornerUV2),
		Faces:     m.Faces,
	}
	if hasNormals {
		out.Normals = make([]math3d.Vec3, n)
	}
	if hasUV0 {
		out.UVs = make([]math3d.Vec2, n)
	}
	if hasTangents {
		out.Tangents = make([]math3d.Vec4, n)
	}
	if hasLinearColors {
		out.LinearColors = make([]math3d.Vec4, n)
	}
	for i, vi := range idx {
		if int(vi) >= len(m.Positions) {
			return render3d.Mesh{}, fmt.Errorf("index %d out of range for %d positions", vi, len(m.Positions))
		}
		out.Positions[i] = m.Positions[vi]
		if hasNormals {
			out.Normals[i] = m.Normals[vi]
		}
		if hasUV0 {
			out.UVs[i] = m.UVs[vi]
		}
		if hasTangents {
			out.Tangents[i] = m.Tangents[vi]
		}
		if hasLinearColors {
			out.LinearColors[i] = m.LinearColors[vi]
		}
	}
	out.ExtraUVs = gatherExtraUVs(m.ExtraUVs, idx)
	out.ExtraColors = gatherExtraColors(m.ExtraColors, idx)
	out.Custom = gatherCustom(m.Custom, idx)
	return out, nil
}
