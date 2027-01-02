package scenemodel

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Handle identifies a set of drawables added to a Renderer with Renderer.Add.
// Pass it to Renderer.Remove to release its per-part GPU buffers and decrement
// the reference counts on any shared meshes, textures and materials it uses.
// The zero Handle is invalid: Ready returns false, Err returns nil and Remove
// is a no-op.
type Handle struct {
	r    *Renderer
	slot uint32
	gen  uint32
}

// Valid reports whether h refers to a live, unremoved entry on an open Renderer.
func (h Handle) Valid() bool {
	if h.r == nil || h.gen == 0 || h.r.closed || h.r.cam == nil {
		return false
	}
	if int(h.slot) >= len(h.r.handles) {
		return false
	}
	he := &h.r.handles[h.slot]
	return he.alive && !he.isBase && he.gen == h.gen
}

// Ready reports whether every GPU mesh and texture needed by h has finished
// uploading and h's drawables are included in Prepare and Draw. It returns
// false for a zero, removed, failed or closed-renderer handle, or while an
// Uploader-backed Add is still streaming.
func (h Handle) Ready() bool {
	if !h.Valid() {
		return false
	}
	return h.r.handles[h.slot].ready
}

// Err returns the asynchronous upload error if an Uploader-backed upload for h
// failed, or nil while uploading, once ready, or for an invalid handle.
func (h Handle) Err() error {
	if !h.Valid() {
		return nil
	}
	return h.r.handles[h.slot].err
}

type resState uint8

const (
	resPending resState = iota
	resReady
	resFailed
)

type handleRef struct {
	slot uint32
	gen  uint32
}

type meshResKey struct {
	canonical   meshKey
	manualBuilt *Built
	manualID    uint32
	// skinned is the skinned part that owns the mesh: each one is posed on its own, so its vertex buffer is never shared. skinnedLOD is the index in its LODs of the coarser level the mesh holds, or 0 for the part's own mesh.
	skinned    *Part
	skinnedLOD int
	// colored reports whether this GPU mesh slot holds a ColoredVertexLayout mesh (glTF COLOR_0).
	colored bool
	// outlineChannel is the vertex color channel the slot's outline mesh carries as outline width weights (OutlineWidthSource.VertexChannel), so parts weighting their outlines by different channels, or not at all, do not share one.
	outlineChannel ColorChannel
	// uvSet is the UV set the slot's vertex UVs hold (vertexUVSet).
	uvSet uint8
	// uvPart is the part the mesh belongs to when uvSet is not 0 and the part has a lightmap, whose UV set 1 may be its own though it shares its other attributes with other parts (applyLightmapSidecar).
	uvPart *Part
}

// withVertexUVSet returns k for the mesh of a part or one of its levels when their vertex UVs hold the set p's maps share (vertexUVSet).
func (k meshResKey) withVertexUVSet(p *Part) meshResKey {
	return k.withUVSet(vertexUVSet(&p.Material), p)
}

// withUVSet returns k for the mesh of p or one of its levels when their vertex UVs hold set.
func (k meshResKey) withUVSet(set uint8, p *Part) meshResKey {
	k.uvSet, k.uvPart = set, nil
	if set != 0 && p.Lightmap != nil && k.skinned == nil {
		k.uvPart = p
	}
	return k
}

type materialResKey struct {
	canonical   materialKey
	manualBuilt *Built
	manualID    uint32
	// maps are the keys of the metallic-roughness, occlusion and emissive textures, so two materials that differ only in those get bind groups of their own.
	maps [materialMapCount]textureResKey
	// normalTex and normalScale keep materials differing only in their normal map or scale apart, heightTex and height only in their height map, depth or layer counts.
	normalTex   textureResKey
	normalScale uint32
	heightTex   textureResKey
	height      [3]uint32
	// outline fields keep materials differing only in their outline parameters apart.
	outlineColor       [4]uint32
	outlineWidth       uint32
	outlineScreen      bool
	outlineSource      [2]ColorChannel
	outlineMap         textureResKey
	outlineLightingMix uint32
	// trans is the key of the transmission texture of a material Renderer draws as transmissive.
	trans textureResKey
	// thickness is the key of the volume thickness texture of a material Renderer draws as transmissive.
	thickness textureResKey
	// shaderHash is customShaderKeyHash of a custom shader material, zero otherwise.
	shaderHash [32]byte
	// features keeps materials differing only in rim, backlight or anisotropy apart.
	features materialFeatureKey
	// lobeMaps are the keys of the sheen, subsurface, thickness, specular and iridescence textures Renderer samples (lobeTextures).
	lobeMaps [lobeTexCount]textureResKey
	// clearcoatMaps and clearcoatNormalScale keep materials differing only in clearcoat textures or coat normal scale apart.
	clearcoatMaps        [clearcoatTexCount]textureResKey
	clearcoatNormalScale uint32
	// baseCoverage is the math.Float32bits of baseColorCoverage, keeping materials whose base color mips preserve alpha coverage at different cutoffs, or not at all, apart.
	baseCoverage uint32
}

type textureResKey struct {
	canonical textureKey
	manualPtr *Texture
	srgb      bool
	// coverage is the math.Float32bits of the render3d.TextureUpload.AlphaCoverageCutoff the mip chain is built with (baseColorCoverage), zero for every texture but an alpha-tested base color.
	coverage uint32
	// maxDim caps decoded dimensions for 8-bit textures when Texture.MaxDimension is set.
	maxDim int
}

// The texture maps a material samples besides its base color, in the order of their bindings after base_tex and base_samp in the material bind group.
const (
	materialMapMetallicRoughness = iota
	materialMapOcclusion
	materialMapEmissive
	materialMapCount
)

// materialMapsSRGB says which of m's maps (materialMaps) hold sRGB color rather than linear data: the emissive map, and the toon ramp in the metallic-roughness slot.
func materialMapsSRGB(m *Material) [materialMapCount]bool {
	return [materialMapCount]bool{materialMapMetallicRoughness: toonRampMap(m) != nil, materialMapEmissive: true}
}

// materialMaps returns m's metallic-roughness, occlusion and emissive textures, each nil when m has none. A toon part's face shadow map (toonFaceMap) takes the occlusion slot and its ramp (toonRampMap) the metallic-roughness slot, which the toon shader reads them from and no other shader a toon part draws with samples.
func materialMaps(m *Material) [materialMapCount]*Texture {
	mr, occlusion := m.MetallicRoughnessTexture, m.OcclusionTexture
	if face := toonFaceMap(m); face != nil {
		occlusion = face
	}
	if ramp := toonRampMap(m); ramp != nil {
		mr = ramp
	}
	return [materialMapCount]*Texture{mr, occlusion, m.EmissiveTexture}
}

func makeMeshResKey(b *Built, mk meshKey, localID uint32, colored bool) meshResKey {
	if mk.valid {
		return meshResKey{canonical: mk, colored: colored}
	}
	return meshResKey{manualBuilt: b, manualID: localID, colored: colored}
}

func makeMaterialResKey(b *Built, mk materialKey, localID uint32, mat *Material) materialResKey {
	k := materialResKey{manualBuilt: b, manualID: localID}
	if mk.valid {
		k = materialResKey{canonical: mk}
		// A localMaterial copy's ID is unique only within its Built.
		if mk.local != 0 {
			k.manualBuilt = b
		}
	}
	if mat != nil && mat.ShaderGraph != nil {
		k.shaderHash = hashNodeShader(mat.ShaderGraph)
	} else {
		k.shaderHash = customShaderKeyHash(mat)
	}
	k.baseCoverage = math.Float32bits(baseColorCoverage(mat))
	srgb := materialMapsSRGB(mat)
	for i, t := range materialMaps(mat) {
		if t != nil {
			k.maps[i] = makeTextureResKey(t, srgb[i])
		}
	}
	if scale := effectiveNormalScale(mat.NormalScale); !mat.Unlit && mat.NormalTexture != nil && scale != 0 {
		k.normalTex = makeTextureResKey(mat.NormalTexture, false)
		k.normalScale = math.Float32bits(scale)
	}
	if depth := effectiveHeightScale(mat); !mat.Unlit && depth != 0 {
		minLayers, maxLayers := heightLayers(mat)
		k.heightTex = makeTextureResKey(mat.HeightTexture, false)
		k.height = [3]uint32{math.Float32bits(depth), minLayers, maxLayers}
	}
	if mat.HasOutline() {
		k.outlineColor = [4]uint32{
			math.Float32bits(sanitizeOutlineChannel(mat.OutlineColor.X)),
			math.Float32bits(sanitizeOutlineChannel(mat.OutlineColor.Y)),
			math.Float32bits(sanitizeOutlineChannel(mat.OutlineColor.Z)),
			math.Float32bits(sanitizeOutlineAlpha(mat.OutlineColor.W)),
		}
		k.outlineWidth = math.Float32bits(sanitizeOutlineChannel(mat.OutlineWidth))
		k.outlineScreen = mat.OutlineScreen
		k.outlineSource = [2]ColorChannel{mat.OutlineWidthSource.VertexChannel, outlineWidthMapChannel(mat.OutlineWidthSource)}
		k.outlineLightingMix = math.Float32bits(toonUnit(mat.Toon.OutlineLightingMix))
		if t := mat.OutlineWidthSource.Texture; t != nil {
			k.outlineMap = makeTextureResKey(t, false)
		}
	}
	if t := transmissionTexture(mat); t != nil {
		k.trans = makeTextureResKey(t, false)
	}
	if t := transThicknessTexture(mat); t != nil {
		k.thickness = makeTextureResKey(t, false)
	}
	setMaterialFeatureResKey(&k, mat)
	return k
}

// setMaterialFeatureResKey sets the fields of k that follow mat's rim, backlight, anisotropy, sheen, subsurface, specular and iridescence settings: features and lobeMaps, and clearcoatMaps and clearcoatNormalScale, which a material drawn on the feature pipelines leaves empty. Renderer.syncDrawnMaterialFeatures re-keys and re-uploads a part's GPU material from these fields when they change after Renderer.Add, so a lobe whose values the feature uniform carries belongs in materialFeatureKey, and one whose maps the feature pipelines sample belongs in lobeTextures.
func setMaterialFeatureResKey(k *materialResKey, mat *Material) {
	k.features = liveFeatureKey(mat)
	k.lobeMaps = [lobeTexCount]textureResKey{}
	for i, t := range lobeTextures(mat) {
		if t != nil {
			k.lobeMaps[i] = makeTextureResKey(t, false)
		}
	}
	k.clearcoatMaps = [clearcoatTexCount]textureResKey{}
	k.clearcoatNormalScale = 0
	ccTex := clearcoatMapTextures(mat)
	for i, t := range ccTex {
		if t != nil {
			k.clearcoatMaps[i] = makeTextureResKey(t, false)
		}
	}
	if ccTex[clearcoatTexNormal] != nil {
		k.clearcoatNormalScale = math.Float32bits(effectiveNormalScale(mat.ClearcoatNormalScale))
	}
}

// liveFeatureKey returns the materialFeatureKey of mat's feature uniform when Renderer draws mat on the feature pipelines (drawsFeatures), and the zero key otherwise.
func liveFeatureKey(mat *Material) materialFeatureKey {
	if !drawsFeatures(mat) {
		return materialFeatureKey{}
	}
	return makeMaterialFeatureKey(mat)
}

// transmissionTexture returns the transmission map Renderer samples for m: its TransmissionTexture when Renderer draws m as transmissive, otherwise nil.
func transmissionTexture(m *Material) *Texture {
	if !drawsTransmission(m) {
		return nil
	}
	return m.TransmissionTexture
}

// transThicknessTexture returns the linear volume thickness map Renderer samples for a transmissive material, or nil when m is not drawn as transmissive.
func transThicknessTexture(m *Material) *Texture {
	if !drawsTransmission(m) {
		return nil
	}
	return m.ThicknessTexture
}

// baseColorCoverage returns the render3d.TextureUpload.AlphaCoverageCutoff m's base color texture uploads with: the texture alpha at which m's alpha test passes (render3d.MaskCoverageCutoff of its cutoff and base color alpha, as the shaders apply them) for an alpha-tested (render3d.AlphaMask) built-in material whose base color texture is mipmapped from a decoded image, and zero, the plain box-filtered mip chain, for every other material. A KTX2 container carries its own mip levels.
func baseColorCoverage(m *Material) float32 {
	t := m.BaseColorTexture
	if t == nil || !t.Mipmaps || (t.KTX2 != nil && len(t.KTX2.Bytes) > 0) || m.Shader != nil || m.ShaderGraph != nil || m.AlphaHash {
		return 0
	}
	return render3d.MaskCoverageCutoff(m.AlphaMode, sanitizeAlphaCutoff(m.AlphaCutoff), min(max(m.BaseColor.W, 0), 1))
}

func makeTextureResKey(t *Texture, srgb bool) textureResKey {
	maxDim := max(t.MaxDimension, 0)
	if t.key.valid {
		return textureResKey{canonical: t.key, srgb: srgb, maxDim: maxDim}
	}
	return textureResKey{manualPtr: t, srgb: srgb, maxDim: maxDim}
}

type sharedMesh struct {
	key            meshResKey
	slot           uint32
	gpu            *render3d.GPUMesh
	colored        *render3d.GPUColoredMesh
	morph          *render3d.GPUMorphMesh
	refs           int
	state          resState
	err            error
	upload         *render3d.UploadHandle
	waiters        []handleRef
	outlineGPU     *render3d.GPUMesh
	outlineRefs    int
	outlineState   resState
	outlineErr     error
	outlineUpload  *render3d.UploadHandle
	outlineWaiters []handleRef
	// outlineWeights is the outline width weight of each vertex outlineGPU carries in its normals' lengths, nil for none.
	outlineWeights []float32

	// tangents is the vertex buffer of the mesh's tangents, which the normal-mapped pipelines read at slot 1, or nil when it has none.
	tangents *gpu.Buffer
	// slotUVs is the vertex buffer of UV set slotUVSet, which the slot-UV pipelines read besides the vertex UVs, or nil until a part needs it (slotUVBuffer).
	slotUVs   *gpu.Buffer
	slotUVSet uint8
	// slotUVGen is the morph generation (Drawable.morphGen) of slotUVs, or 0 when no morph target moves them.
	slotUVGen uint64
	// vertexInputs are the buffers of custom material vertex inputs (render3d.VertexInputSlot) the parts drawing this mesh declare, one per distinct input list.
	vertexInputs []meshVertexInputs
	// deferredSkin marks a skinned part's CPU-skinning slot whose mutable vertex buffers
	// were skipped at registration because GPU bone-texture skinning handles the part;
	// ensureCPUSkinMeshSlot materializes them lazily if runtime state falls back to CPU skinning.
	deferredSkin bool
}

type sharedTexture struct {
	key     textureResKey
	gpu     *render3d.GPUTexture
	refs    int
	state   resState
	err     error
	upload  *render3d.UploadHandle
	waiters []*sharedMaterial
}

type sharedSampler struct {
	opts render3d.SamplerOptions
	gpu  *render3d.GPUSampler
	refs int
}

type customTexBinding struct {
	name    string
	tex     *sharedTexture
	sampler *sharedSampler
}

type sharedMaterial struct {
	key                materialResKey
	slot               uint32
	group              *gpu.BindGroup
	featureBuf         *gpu.Buffer
	featureGroup       *gpu.BindGroup
	featureNormalGroup *gpu.BindGroup
	// lobeMaps is the sheen, subsurface and thickness map array of a material drawn with the lobe-mapped feature pipelines, nil otherwise; featureGroup and featureNormalGroup then bind it.
	lobeMaps *lobeMapArray
	// clearcoatMaps is the linear clearcoat factor/roughness/normal map array of a material drawn with the clearcoat-mapped lit pipelines, nil otherwise; clearcoatGroup and clearcoatNormalGroup bind it.
	clearcoatMaps        *clearcoatMapArray
	clearcoatGroup       *gpu.BindGroup
	clearcoatNormalGroup *gpu.BindGroup
	outlineBuf           *gpu.Buffer
	outlineGroup         *gpu.BindGroup
	outlineUploaded      [outlineUniformSize]byte
	tex                  *sharedTexture // nil when using r.white
	sampler              *sharedSampler // nil when using r.defaultSampler
	// maps are the metallic-roughness, occlusion and emissive textures and samplers, each nil when using r.white and r.defaultSampler.
	maps         [materialMapCount]sharedMaterialMap
	roughSrc     *Texture // source MetallicRoughnessTexture or RoughnessTexture, uploaded lazily when SSR runs
	roughGroup   *gpu.BindGroup
	roughTex     *sharedTexture
	roughSampler *sharedSampler
	// normal holds the normal map and the normal-mapped bind group, or nil when Renderer does not draw the material's normal map.
	normal *materialNormalMap
	// trans is the transmission texture and sampler of a material Renderer draws as transmissive, nil when using r.white and r.defaultSampler.
	trans sharedMaterialMap
	// thickness is the linear volume thickness texture and sampler of a material Renderer draws as transmissive, nil when using r.white and r.defaultSampler.
	thickness sharedMaterialMap
	// outlineMap is the outline width map (OutlineWidthSource.Texture) and its sampler, nil when using r.white and r.defaultSampler.
	outlineMap sharedMaterialMap
	// custom is the render3d.CustomMaterial of a custom shader material, built for the lit shading target; customMirrored its front-face-flipped twin for mirrored transforms (created on first use); customTargets the variants for a shading whose color target differs from the lit one (ShadingUnlit on a bloom-enabled renderer, created on first use); customDesc the description all of them are built from, customScene whether its shader calls the scene include and so binds the scene bind group at customSceneGroup, customDecals whether it applies the scene's lit decals itself in ShadingLit, customTex the parameter textures they bind and customPending how many of those are still uploading. A custom material also has a group of default textures so that the auxiliary shadings can draw its parts with their built-in pipelines.
	custom         *render3d.CustomMaterial
	customMirrored *render3d.CustomMaterial
	customTargets  map[customTargetKey]*render3d.CustomMaterial
	customDesc     render3d.CustomShaderDesc
	customScene    bool
	customDecals   bool
	customTex      []customTexBinding
	customPending  int
	nodeShader     *NodeShader
	nodeMats       map[nodeMatVariantKey]*render3d.NodeMaterial
	nodeFrameGen   uint64
	refs           int
	state          resState
	err            error
	waiters        []handleRef
}

// customTargetKey names one variant of a custom material's pipeline: the color format and sample count of the pass it draws into and whether it uses clockwise front faces.
type customTargetKey struct {
	format   gpu.TextureFormat
	samples  int
	mirrored bool
}

type sharedMaterialMap struct {
	tex     *sharedTexture
	sampler *sharedSampler
}

type partRecord struct {
	built    *Built
	drawable *Drawable
	part     *Part
	// uvSet is the UV set the part's meshes hold as their vertex UVs: the one the maps of its material share (vertexUVSet), which syncVertexUVSets keeps in step with a live material.
	uvSet           uint8
	objIdx          uint64
	meshSlot        uint32
	matSlot         uint32
	hasOutline      bool
	lodSlots        []uint32
	lodLevels       []render3d.LODLevel
	triangles       uint32
	vertices        uint32
	morphGen        uint64
	morphExtraDirty bool
	// morph is an unskinned part's morph targets over the base its Mesh held when the part was registered (partMorph), which its GPU morph mesh was built from and its morph aux buffers keep using, so the colored and outline passes draw the shape the shadow and depth passes do. It is nil for a part without targets or with a skin, which is posed from partMorph each time.
	morph     *render3d.MorphMesh
	draw      partDraw
	crossFade *crossFadeDraw
	// lmMesh and lmMat are the handle's lightmap mesh and material the part draws with when draw.lm is set. lmMatOwn is true once this part has forked its own GPUMaterial so per-part edits do not leak to siblings sharing MaterialID.
	lmMesh   *render3d.GPULightmapMesh
	lmMat    *render3d.GPUMaterial
	lmMatOwn bool
	// skin is the posing state of a skinned part, or nil for a rigid one. lodSkins holds, for a skinned part with coarser levels, the posing state of each level's mesh (lodSlots), nil at index 0, which is skin's.
	skin     *partSkinState
	lodSkins []*partSkinState
	// cloth and clothRev track a deforming cloth3d part so Renderer.Prepare rewrites its vertex buffer in place when its revision advances.
	cloth    *Cloth
	clothRev uint64
	// softBody, softRev and softTopo track a part SoftBodyBridge deforms, with the revision and topology its GPU mesh holds, so Renderer.Prepare rewrites its vertices in place or uploads a new mesh when tearing changed its topology.
	softBody *SoftBody
	softRev  uint64
	softTopo uint64
	// trans records whether the part was registered as transmissive (drawsTransmission), which sizes its draw buffer for the transmissive uniform and routes it through DrawTransmissive.
	trans bool
	// tinted records whether the part was registered as lobe-mapped (drawsLobeMaps), which sizes its draw buffer for the tint colors its feature pipeline reads after the draw uniform (tintDrawUniformSize).
	tinted bool
	// faceNode is the node whose axes the part's toon face shadow reads its head axes from (toonFaceNode), resolved for faceName, the face shadow's Node it was resolved for.
	faceNode *scene3d.Node
	faceName string
	// lodSync reports that a part of the record's drawable is hidden at some LOD level, because a coarser level has fewer parts or is drawn as a record of its own: every record of the drawable then takes the box around all of them as its draw item's WorldBounds, so render3d.Queue culls them together and selects the same level for all of them.
	lodSync bool
	// lodSrc, for the record of coarser level lodLevel drawn as an item of its own (Part.ownLODItems, lodItemPart), is the part it is a level of: Prepare copies the level's Material into the record's part each frame, so edits to PartLOD.Material, such as cutscene material tracks, reach it as edits to Part.Material reach a part's record.
	lodSrc   *Part
	lodLevel int
	// lodItem is the item of lodLevel the record draws (Part.lodItem): 0 for the level itself, 1 or more for one of its Extra parts.
	lodItem int
	// matSyncSeq is the Renderer.frameSeq of the frame whose material sync last compared the record's live Material with its GPU material (checkMaterialFeatures), so a record that several views draw is compared once per frame.
	matSyncSeq uint64
	// shaderParams records whether the last Prepare found per-object shader parameter values for the part's custom material (its object's ObjectDoc.ShaderParams), so the part draws with the instance in shaderInsts for the custom material variant in use rather than with the variant itself.
	shaderParams  bool
	shaderInsts   []partShaderInstance
	nodeMatOffset uint32
	nodeMatKey    nodeMatVariantKey
	nodeAttrBuf   *gpu.Buffer
	// rest is the box of the part's static mesh (meshBounds).
	rest restBounds
	// worldSeq and worldMat cache drawableWorldMatrix(drawable) within one prepareFrame pass so worldBounds, measureLODGroups and item building avoid redundant ancestor-chain walks.
	worldSeq  uint64
	worldMat  math3d.Mat4
	objIDName string
	objIDHash uint32
}

type partRange struct {
	start, end int
}

// restBounds is the box of a mesh and what it was measured from: the mesh's ID, which Built.GeometryChanged renews, and its position slice, which replacing the mesh changes.
type restBounds struct {
	meshID    uint32
	positions *math3d.Vec3
	count     int
	box       math3d.AABB
}

// meshBounds returns the box of the part's own mesh. Every frame asks for it several times for each part, so it measures the vertices once, except for a cloth's and a soft body's, which move in place.
func (pr *partRecord) meshBounds() math3d.AABB {
	m := &pr.part.Mesh
	if len(m.Positions) == 0 || pr.cloth != nil || pr.softBody != nil {
		return m.Bounds()
	}
	c := &pr.rest
	if c.positions != &m.Positions[0] || c.count != len(m.Positions) || c.meshID != pr.part.MeshID {
		*c = restBounds{meshID: pr.part.MeshID, positions: &m.Positions[0], count: len(m.Positions), box: m.Bounds()}
	}
	return c.box
}

type handleEntry struct {
	gen           uint32
	isBase        bool
	alive         bool
	ready         bool
	pending       int
	err           error
	activeIdx     int // index in r.activeHandles, or -1
	preparedSeq   uint64
	drawableCount int
	parts         []partRecord
	// drawCache backs parts[i].draw.drawUploaded in one contiguous slice so steady-state PrepareScene skips redundant WriteBuffer calls without per-part heap allocations.
	drawCache []byte
	// lodGroups reports that some of parts switch LOD level together with other drawables (Drawable.lodGroup), so Prepare measures their boxes (measureLODGroups).
	lodGroups bool
	// hasLightmaps reports whether any part in this handle carries a baked lightmap texture.
	hasLightmaps bool
	// skinnedRuns holds contiguous [start, end) ranges in parts for drawables with skinned parts (and rigid drawables sharing a lodGroup with them), so poseSkinnedParts skips rigid parts.
	skinnedRuns []partRange
	// morphParts holds indices in parts whose mesh or coarser LOD has morph targets, so syncMorphMeshes skips non-morphed parts.
	morphParts []int
	// lodNodes are the drawables with levels drawn at nodes of their own, which every frame brings up to date (Drawable.syncLODNodes).
	lodNodes  []*Drawable
	occluders []Occluder
	// lmMeshes, lmMaterials, lmTextures and lmSamplers are the GPU resources setupHandleLightmaps made for the handle's baked lightmap parts.
	lmMeshes    map[lmMeshKey]*render3d.GPULightmapMesh
	lmMaterials []*render3d.GPUMaterial
	lmTextures  []*render3d.GPUTexture
	lmSamplers  []*render3d.GPUSampler
	emitters    []particleEmitterGPU
	// furs are the GPU ribbon meshes and gradient textures setupHandleFurs made for the handle's static fur strands.
	furs []gpuFur
	// lines are the GPU line meshes setupHandleLines made for the handle's line drawables.
	lines []gpuLineItem
	// pointClouds are the GPU point clouds setupHandlePointClouds made for the handle's point cloud drawables.
	pointClouds []gpuPointCloudItem
	// labels3D and sprites3D are the GPU resources setupHandleBillboards made for the handle's label3d and sprite3d objects.
	labels3D  []gpuLabel3D
	sprites3D []gpuSprite3D
	// instanced are the GPU states setupHandleInstanced made for the handle's drawables with Instances, which have no parts records.
	instanced []gpuInstanced
}

// initSharedResources initializes the fallback white texture, default sampler and
// resource sharing maps owned by r.
func (r *Renderer) initSharedResources(label string, retained bool) error {
	white := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	white.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	var err error
	if r.white, err = render3d.UploadTexture(nil, r.dev, white, render3d.TextureUpload{
		Label:    label + ".white",
		SRGB:     true,
		Retained: retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: white texture: %w", err)
	}
	r.residentTextureBytes += r.white.ByteSize()

	sampOpts := render3d.SamplerLinearRepeat()
	sampOpts.Retained = retained
	if r.defaultSampler, err = render3d.NewGPUSampler(nil, r.dev, sampOpts); err != nil {
		return fmt.Errorf("scenemodel: sampler: %w", err)
	}

	r.meshByKey = make(map[meshResKey]uint32)
	r.matByKey = make(map[materialResKey]uint32)
	r.textures = make(map[textureResKey]*sharedTexture)
	r.samplers = make(map[render3d.SamplerOptions]*sharedSampler)
	return nil
}

// Add registers b's drawables (and any occluders) with r so they appear on the
// next frame. Meshes, textures and materials already resident in r (keyed by
// the same primitive, model path, material and texture keys Build uses) are
// shared and reference-counted instead of re-uploaded.
//
// When RendererOptions.Uploader is configured, meshes and textures not already
// resident are queued on the uploader so large prefabs do not stall the frame;
// Add returns before those parts appear and Handle.Ready reports when they do.
// When all resources are already resident or no Uploader is configured, the
// returned Handle is ready immediately.
//
// On any error, Add rolls back every buffer, texture and reference it acquired
// and leaves r unchanged.
func (r *Renderer) Add(b *Built) (Handle, error) {
	if r == nil || r.closed || r.cam == nil {
		return Handle{}, errors.New("scenemodel: Add on a closed renderer")
	}
	if b == nil {
		return Handle{}, errors.New("scenemodel: nil Built")
	}
	slot, gen, err := r.registerBuilt(b, false, r.uploader != nil)
	if err != nil {
		return Handle{}, err
	}
	return Handle{r: r, slot: slot, gen: gen}, nil
}

// Remove removes the drawables (and any occluders) added under h, immediately releasing their per-part GPU uniform buffers and bind groups and decrementing reference counts on shared meshes, textures, samplers and material bind groups (freeing any whose last user was removed, and canceling in-flight uploads that no other handle waits on). The next Prepare also releases the automatic instancing buffer when no mesh is left shared by two parts.
//
// Remove is safe and idempotent on a zero, already-removed, foreign or
// closed-renderer Handle.
func (r *Renderer) Remove(h Handle) {
	if r == nil || r.closed || r.cam == nil || h.r != r || h.gen == 0 {
		return
	}
	if int(h.slot) >= len(r.handles) {
		return
	}
	he := &r.handles[h.slot]
	if !he.alive || he.isBase || he.gen != h.gen {
		return
	}
	if slices.ContainsFunc(he.parts, func(pr partRecord) bool { return pr.part != nil && drawsTransmission(&pr.part.Material) }) {
		_ = r.releaseTransmissionLayers()
	}
	r.releaseHandle(h.slot)
	r.batchInst.removed = true
}

// DrawableCount returns the number of live ready drawables currently registered
// in r (from the initial Built and all ready, unremoved Handles added via Add).
func (r *Renderer) DrawableCount() int {
	if r == nil || r.closed || r.cam == nil {
		return 0
	}
	return r.liveDrawables
}

func (r *Renderer) allocHandleSlot(isBase bool) (uint32, uint32) {
	if !isBase && len(r.freeHandles) > 0 {
		last := len(r.freeHandles) - 1
		slot := r.freeHandles[last]
		r.freeHandles = r.freeHandles[:last]
		he := &r.handles[slot]
		he.gen++
		if he.gen == 0 {
			he.gen = 1
		}
		he.alive = true
		he.isBase = false
		he.ready = false
		he.pending = 0
		he.err = nil
		he.activeIdx = -1
		he.preparedSeq = 0
		he.drawableCount = 0
		he.hasLightmaps = false
		he.parts = he.parts[:0]
		he.skinnedRuns = he.skinnedRuns[:0]
		he.morphParts = he.morphParts[:0]
		he.occluders = he.occluders[:0]
		return slot, he.gen
	}
	slot := uint32(len(r.handles))
	gen := uint32(1)
	if isBase {
		gen = 0
	}
	r.handles = append(r.handles, handleEntry{
		gen:       gen,
		isBase:    isBase,
		alive:     true,
		activeIdx: -1,
	})
	return slot, gen
}

func (r *Renderer) activateHandle(slot uint32) {
	he := &r.handles[slot]
	if !he.alive || he.ready {
		return
	}
	he.ready = true
	he.activeIdx = len(r.activeHandles)
	r.activeHandles = append(r.activeHandles, slot)
	r.liveDrawables += he.drawableCount
	if he.hasLightmaps {
		r.lightmapHandleCount++
	}
	if len(he.skinnedRuns) > 0 {
		r.skinnedHandleCount++
	}
}

func (r *Renderer) deactivateHandle(slot uint32) {
	he := &r.handles[slot]
	if !he.ready || he.activeIdx < 0 {
		return
	}
	idx := he.activeIdx
	lastIdx := len(r.activeHandles) - 1
	if idx != lastIdx {
		moved := r.activeHandles[lastIdx]
		r.activeHandles[idx] = moved
		r.handles[moved].activeIdx = idx
	}
	r.activeHandles = r.activeHandles[:lastIdx]
	he.activeIdx = -1
	he.ready = false
	r.liveDrawables -= he.drawableCount
	if he.hasLightmaps {
		r.lightmapHandleCount--
	}
	if len(he.skinnedRuns) > 0 {
		r.skinnedHandleCount--
	}
}

func (r *Renderer) releaseHandle(slot uint32) {
	he := &r.handles[slot]
	if !he.alive {
		return
	}
	r.deactivateHandle(slot)
	for i := range he.parts {
		r.releasePart(&he.parts[i])
	}
	clear(he.parts)
	he.parts = he.parts[:0]
	r.releaseHandleLightmaps(he)
	r.releaseHandleParticles(he)
	r.releaseHandleBillboards(he)
	r.releaseHandleFurs(he)
	r.releaseHandleLines(he)
	r.releaseHandlePointClouds(he)
	r.releaseHandleInstanced(he)
	clear(he.occluders)
	he.occluders = he.occluders[:0]
	he.drawableCount = 0
	he.lodGroups = false
	he.hasLightmaps = false
	he.skinnedRuns = he.skinnedRuns[:0]
	he.morphParts = he.morphParts[:0]
	clear(he.lodNodes)
	he.lodNodes = he.lodNodes[:0]
	he.pending = 0
	he.preparedSeq = 0
	he.err = nil
	he.drawCache = nil
	he.alive = false
	if !he.isBase {
		he.gen++
		if he.gen == 0 {
			he.gen = 1
		}
		r.freeHandles = append(r.freeHandles, slot)
	}
}

func (r *Renderer) registerBuilt(b *Built, isBase, allowAsync bool) (uint32, uint32, error) {
	slot, gen := r.allocHandleSlot(isBase)
	ref := handleRef{slot: slot, gen: gen}

	totalParts := 0
	for _, d := range b.Drawables {
		if d != nil && d.Instances == nil {
			totalParts += len(d.Parts)
		}
	}

	he := &r.handles[slot]
	he.drawCache = nil
	if cap(he.parts) < totalParts {
		he.parts = make([]partRecord, 0, totalParts)
	} else {
		he.parts = he.parts[:0]
	}

	var zeroProbe render3d.ProbeIBLUniform
	zeroProbe.Encode(r.probeScratch[:])
	skyTex := r.dummyCube.Texture()
	if r.iblCube != nil {
		skyTex = r.iblCube.Texture()
	}

	rollback := func(err error) (uint32, uint32, error) {
		r.releaseHandle(slot)
		return 0, 0, err
	}

	// Held until everything is registered: a texture that a later part needs at once can complete the last pending upload before that.
	r.handles[slot].pending++
	drawableCount := 0
	hasLightmaps := false
	for di, d := range b.Drawables {
		if d == nil {
			continue
		}
		if d.Node == nil && len(d.Parts) > 0 {
			return rollback(fmt.Errorf("scenemodel: object %q drawable %d has a nil node", d.Object, di))
		}
		drawableCount++
		if !hasLightmaps {
			for pi := range d.Parts {
				if d.Parts[pi].Lightmap != nil && d.Parts[pi].Lightmap.Texture != nil {
					hasLightmaps = true
					break
				}
			}
		}
		if d.Instances != nil {
			if err := r.setupHandleInstanced(slot, b, d, skyTex, allowAsync); err != nil {
				return rollback(err)
			}
			continue
		}
		objIdx := r.internObjectName(d.Object)
		if d.syncLODNodes(); d.lodDrawables != nil {
			r.handles[slot].lodNodes = append(r.handles[slot].lodNodes, d)
		}
		firstRecord := len(r.handles[slot].parts)
		// A part registers one record for its own material and one for each coarser level with a material of its own or, on a skinned part, without a skin (lodItemPart), each drawing its levels and hidden at the others.
		for _, pl := range partRecordLevels(d) {
			pi, level, item := pl[0], pl[1], pl[2]
			p := &d.Parts[pi]
			// A level drawn at a node of its own is a record of the drawable standing for it there.
			d := d.lodDrawable(level)
			if err := p.checkNotDropped(); err != nil {
				return rollback(fmt.Errorf("object %q part %d: %w", d.Object, pi, err))
			}
			var lodSrc *Part
			if level > 0 {
				lodSrc, p = p, lodItemPart(p, level, item)
				if p.morph != nil && len(p.morph.Targets) != len(d.morphWeights) {
					// d's weights are not for these targets, so the level keeps the shape of its own default weights, which its Mesh holds, as such a level in the part's material does.
					p.morph, p.LODs = nil, slices.Clone(p.LODs)
					p.LODs[level].morph = nil
				}
			}
			// draws reports whether the record draws LOD level li of p.
			draws := func(li int) bool {
				if level > 0 {
					return li == level
				}
				return p.drawsLOD(li)
			}
			if !p.meshKey.valid && b.Meshes > 0 && int(p.MeshID) >= b.Meshes {
				return rollback(fmt.Errorf("scenemodel: object %q mesh ID %d is out of range for %d meshes", d.Object, p.MeshID, b.Meshes))
			}
			if !p.materialKey.valid && b.Materials > 0 && int(p.MaterialID) >= b.Materials {
				return rollback(fmt.Errorf("scenemodel: object %q material ID %d is out of range for %d materials", d.Object, p.MaterialID, b.Materials))
			}

			hasOutline := p.Material.HasOutline() && !r.opts.DisableOutlines
			outCh := outlineChannel(&p.Material, hasOutline)
			matKey := makeMaterialResKey(b, p.materialKey, p.MaterialID, &p.Material)
			matSlot, matPending, err := r.acquireMaterial(d.Object, matKey, &p.Material, ref, allowAsync)
			if err != nil {
				return rollback(err)
			}

			skinned := p.Skin != nil && d.Skin != nil
			partColored := drawsVertexColors(p)
			uvSet := vertexUVSet(&p.Material)
			gpuSkinEligible := skinned && r.canGPUSkinAtRegister(b, d, p, matSlot, level)
			var (
				meshSlot    uint32
				meshPending int
				partMM      *render3d.MorphMesh
			)
			if skinned {
				if err := checkPartSkin(d.Skin, p); err != nil {
					r.releaseMaterial(matSlot)
					return rollback(fmt.Errorf("scenemodel: object %q drawable %d part %d: %w", d.Object, di, pi, err))
				}
				if level > 0 {
					if err := p.LODs[level].checkSkinJoints(len(d.Skin.Joints)); err != nil {
						r.releaseMaterial(matSlot)
						return rollback(fmt.Errorf("scenemodel: object %q drawable %d part %d LOD %d: %w", d.Object, di, pi, level, err))
					}
				}
				if gpuSkinEligible {
					meshSlot = r.allocDeferredSkinMeshSlot(meshResKey{skinned: p, outlineChannel: outCh, uvSet: uvSet})
				} else {
					meshSlot, meshPending, err = r.acquireMesh(d.Object, meshResKey{skinned: p, outlineChannel: outCh, uvSet: uvSet}, p.Mesh, p.VertexColors, partColored, hasOutline, needsTangents(&p.Material), ref, allowAsync && p.cloth == nil && p.softBody == nil)
				}
			} else if p.morph != nil {
				partMM = partMorph(p)
				meshSlot, err = r.acquireMorphMesh(d.Object, *partMM, d.morphWeights, p.Mesh, p.VertexColors, partColored, hasOutline, &p.Material, uvSet)
			} else {
				meshKeyVal := makeMeshResKey(b, p.meshKey, p.MeshID, partColored).withVertexUVSet(p)
				meshKeyVal.outlineChannel = outCh
				meshSlot, meshPending, err = r.acquireMesh(d.Object, meshKeyVal, p.Mesh, p.VertexColors, partColored, hasOutline, needsTangents(&p.Material), ref, allowAsync && p.cloth == nil && p.softBody == nil)
			}
			if err != nil {
				r.releaseMaterial(matSlot)
				return rollback(err)
			}

			var lodSlots []uint32
			var lodLevels []render3d.LODLevel
			var lodSkins []*partSkinState
			if len(p.LODs) > 1 && skinned {
				// Each coarser level of a skinned part owns a mesh slot of its own, posed with the part's joints when the plan draws it (poseSkinnedLODs); level 0 is the part's own slot.
				lodSlots = make([]uint32, 0, len(p.LODs))
				lodLevels = make([]render3d.LODLevel, len(p.LODs))
				lodSkins = make([]*partSkinState, len(p.LODs))
				for li := range p.LODs {
					lv := &p.LODs[li]
					var (
						lSlot    uint32
						lPending int
						lErr     error
					)
					switch {
					case li == level || !draws(li):
						// The record's own level is its Mesh, posed as the part; a level it does not draw is hidden, so it holds the same slot.
						lSlot = meshSlot
						r.meshes[meshSlot].refs++
						if hasOutline && !r.meshes[meshSlot].deferredSkin {
							r.meshes[meshSlot].outlineRefs++
						}
					case lv.Skin == nil || len(lv.Skin.Joints) != len(lv.Mesh.Positions) || len(lv.Skin.Weights) != len(lv.Mesh.Positions):
						lErr = fmt.Errorf("scenemodel: object %q drawable %d part %d LOD %d: skin does not have one joint and weight entry for each of its %d vertices", d.Object, di, pi, li, len(lv.Mesh.Positions))
					default:
						if err := lv.checkSkinJoints(len(d.Skin.Joints)); err != nil {
							lErr = fmt.Errorf("scenemodel: object %q drawable %d part %d LOD %d: %w", d.Object, di, pi, li, err)
							break
						}
						if gpuSkinEligible {
							if err := lv.Mesh.Validate(); err != nil {
								lErr = fmt.Errorf("scenemodel: object %q drawable %d part %d LOD %d: %w", d.Object, di, pi, li, err)
								break
							}
							lSlot = r.allocDeferredSkinMeshSlot(meshResKey{skinned: p, skinnedLOD: li, outlineChannel: outCh, uvSet: uvSet})
						} else {
							lSlot, lPending, lErr = r.acquireMesh(d.Object, meshResKey{skinned: p, skinnedLOD: li, outlineChannel: outCh, uvSet: uvSet}, lv.Mesh, lv.VertexColors, partColored, hasOutline, needsTangents(&p.Material), ref, allowAsync)
						}
						lodSkins[li] = newPartSkinState(true, uvSet)
					}
					if lErr != nil {
						for _, ls := range lodSlots {
							r.releaseMesh(ls, hasOutline)
						}
						r.releaseMesh(meshSlot, hasOutline)
						r.releaseMaterial(matSlot)
						return rollback(lErr)
					}
					lodSlots = append(lodSlots, lSlot)
					lodLevels[li] = render3d.LODLevel{
						MeshID:         lSlot,
						MaxDistance:    lv.MaxDistance,
						MinScreenRatio: lv.MinScreenRatio,
						Triangles:      lv.Triangles,
						Vertices:       lv.Vertices,
						Hidden:         !draws(li),
					}
					r.handles[slot].pending += lPending
				}
			} else if len(p.LODs) > 0 && !skinned {
				lodSlots = make([]uint32, 0, len(p.LODs))
				lodLevels = make([]render3d.LODLevel, len(p.LODs))
				for li := range p.LODs {
					lv := &p.LODs[li]
					if !draws(li) {
						// A level the record does not draw is hidden, so it holds the record's own slot.
						lodSlots = append(lodSlots, meshSlot)
						r.meshes[meshSlot].refs++
						if hasOutline {
							r.meshes[meshSlot].outlineRefs++
						}
						lodLevels[li] = render3d.LODLevel{MeshID: meshSlot, MaxDistance: lv.MaxDistance, MinScreenRatio: lv.MinScreenRatio, Hidden: true}
						continue
					}
					if !lv.meshKey.valid && b.Meshes > 0 && int(lv.MeshID) >= b.Meshes {
						for _, ls := range lodSlots {
							r.releaseMesh(ls, hasOutline)
						}
						r.releaseMesh(meshSlot, hasOutline)
						r.releaseMaterial(matSlot)
						return rollback(fmt.Errorf("scenemodel: object %q mesh ID %d is out of range for %d meshes", d.Object, lv.MeshID, b.Meshes))
					}
					var (
						lSlot    uint32
						lPending int
						lErr     error
					)
					if lv.morph != nil {
						if li == level && p.morph != nil && lv.MeshID == p.MeshID {
							lSlot = meshSlot
							r.meshes[meshSlot].refs++
							if hasOutline {
								r.meshes[meshSlot].outlineRefs++
							}
						} else {
							w := lv.morph.Weights
							if len(lv.morph.Targets) == len(d.morphWeights) {
								w = d.morphWeights
							}
							lSlot, lErr = r.acquireMorphMesh(d.Object, *lv.morph, w, lv.Mesh, lv.VertexColors, partColored, hasOutline, &p.Material, uvSet)
						}
					} else {
						lk := makeMeshResKey(b, lv.meshKey, lv.MeshID, partColored).withVertexUVSet(p)
						lk.outlineChannel = outCh
						lSlot, lPending, lErr = r.acquireMesh(d.Object, lk, lv.Mesh, lv.VertexColors, partColored, hasOutline, needsTangents(&p.Material), ref, allowAsync)
					}
					if lErr != nil {
						for _, ls := range lodSlots {
							r.releaseMesh(ls, hasOutline)
						}
						r.releaseMesh(meshSlot, hasOutline)
						r.releaseMaterial(matSlot)
						return rollback(lErr)
					}
					lodSlots = append(lodSlots, lSlot)
					lodLevels[li] = render3d.LODLevel{
						MeshID:         lSlot,
						MaxDistance:    lv.MaxDistance,
						MinScreenRatio: lv.MinScreenRatio,
						Triangles:      lv.Triangles,
						Vertices:       lv.Vertices,
					}
					r.handles[slot].pending += lPending
				}
			}

			if p.lodGate != nil {
				lodLevels = p.lodGate.levels(meshSlot)
			}

			if err := r.attachPartVertexInputs(d.Object, p, meshSlot, lodSlots); err != nil {
				for _, ls := range lodSlots {
					r.releaseMesh(ls, hasOutline)
				}
				r.releaseMesh(meshSlot, hasOutline)
				r.releaseMaterial(matSlot)
				return rollback(err)
			}

			u := drawUniform(d, p, d.EffectiveLightLayer(), 1)
			trans := drawsTransmission(&p.Material)
			// A lobe-mapped part's feature pipeline reads the tint colors after its draw uniform, so its buffer carries them whether or not it has a tint mask.
			tinted := drawsLobeMaps(&p.Material)
			faceNode := toonFaceNode(d.Node, p.Material.Toon.FaceShadow.Node)
			drawData := encodePartDrawUniform(&u, &p.Material, faceNode, r.drawScratch[:])
			switch {
			case trans:
				drawData = encodeTransDrawUniform(r.transDrawScratch[:], &u, &p.Material)
			case tinted:
				drawData = encodeTintDrawUniform(r.tintDrawScratch[:], &u, &p.Material, faceNode)
			}
			r.tagDecalOwner(drawData, d.Object, r.handles[slot].isBase)
			drawBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    fmt.Sprintf("%s.draw.%d.%d.%d", r.label, slot, di, pi),
				Size:     drawUniformSize(trans, tinted),
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     drawData,
				Retained: r.opts.Retained,
			})
			if err != nil {
				for _, ls := range lodSlots {
					r.releaseMesh(ls, hasOutline)
				}
				r.releaseMesh(meshSlot, hasOutline)
				r.releaseMaterial(matSlot)
				return rollback(fmt.Errorf("scenemodel: object %q draw buffer: %w", d.Object, err))
			}
			probeBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    fmt.Sprintf("%s.probe.%d.%d.%d", r.label, slot, di, pi),
				Size:     render3d.ProbeIBLUniformSize,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     r.probeScratch[:],
				Retained: r.opts.Retained,
			})
			if err != nil {
				_ = drawBuf.Close()
				for _, ls := range lodSlots {
					r.releaseMesh(ls, hasOutline)
				}
				r.releaseMesh(meshSlot, hasOutline)
				r.releaseMaterial(matSlot)
				return rollback(fmt.Errorf("scenemodel: object %q probe buffer: %w", d.Object, err))
			}
			pd := partDraw{drawBuf: drawBuf, probeBuf: probeBuf}
			if err := r.rebindPartDraw(&pd, r.dummyCube.Texture(), r.dummyCube.Texture(), skyTex); err != nil {
				_ = drawBuf.Close()
				_ = probeBuf.Close()
				for _, ls := range lodSlots {
					r.releaseMesh(ls, hasOutline)
				}
				r.releaseMesh(meshSlot, hasOutline)
				r.releaseMaterial(matSlot)
				return rollback(fmt.Errorf("scenemodel: object %q draw bind group: %w", d.Object, err))
			}
			r.residentBufferBytes += drawUniformSize(trans, tinted) + render3d.ProbeIBLUniformSize

			if matPending {
				r.handles[slot].pending++
			}
			r.handles[slot].pending += meshPending

			tris := uint32(len(p.Mesh.Indices) / 3)
			if len(p.Mesh.Indices) == 0 {
				tris = uint32(len(p.Mesh.Positions) / 3)
			}
			var clothRev uint64
			if p.cloth != nil {
				clothRev = p.cloth.revision
			}
			var softRev, softTopo uint64
			if p.softBody != nil {
				softRev, softTopo = p.softBody.revision, p.softBody.topology
			}
			r.handles[slot].parts = append(r.handles[slot].parts, partRecord{
				built:      b,
				drawable:   d,
				part:       p,
				uvSet:      uvSet,
				objIdx:     objIdx,
				objIDName:  d.Object,
				objIDHash:  objectIDHash(d.Object),
				meshSlot:   meshSlot,
				matSlot:    matSlot,
				hasOutline: hasOutline,
				lodSlots:   lodSlots,
				lodLevels:  lodLevels,
				triangles:  tris,
				vertices:   uint32(len(p.Mesh.Positions)),
				morphGen:   d.morphGen,
				morph:      partMM,
				draw:       pd,
				skin:       newPartSkinState(skinned, uvSet),
				lodSkins:   lodSkins,
				cloth:      p.cloth,
				clothRev:   clothRev,
				softBody:   p.softBody,
				softRev:    softRev,
				softTopo:   softTopo,
				trans:      trans,
				tinted:     tinted,
				faceNode:   faceNode,
				faceName:   p.Material.Toon.FaceShadow.Node,
				lodSrc:     lodSrc,
				lodLevel:   level,
				lodItem:    item,
			})
			if gpuSkinEligible {
				pr := &r.handles[slot].parts[len(r.handles[slot].parts)-1]
				skinPending, err := r.preacquirePartGPUSkin(pr, ref, allowAsync)
				if err != nil {
					return rollback(fmt.Errorf("scenemodel: object %q gpu skinned mesh: %w", d.Object, err))
				}
				r.handles[slot].pending += skinPending
			} else if skinned {
				markPartCPUSkinRequired(p, lodSrc, level, item)
			}
		}
		// The records of a drawable with a part hidden at some level switch level together (lodSync).
		records := r.handles[slot].parts[firstRecord:]
		synced := false
		for i := range records {
			for _, lv := range records[i].lodLevels {
				synced = synced || lv.Hidden
			}
		}
		for i := range records {
			records[i].lodSync = synced || d.lodGroup != nil
		}
		r.handles[slot].lodGroups = r.handles[slot].lodGroups || d.lodGroup != nil
	}

	if hasLightmaps {
		if err := r.setupHandleLightmaps(slot); err != nil {
			return rollback(err)
		}
	}
	if len(b.Emitters3D) > 0 || len(b.Effects3D) > 0 {
		if err := r.setupHandleParticles(slot, b); err != nil {
			return rollback(err)
		}
	}
	if len(b.Furs) > 0 {
		if err := r.setupHandleFurs(slot, b.Furs); err != nil {
			return rollback(err)
		}
	}
	if len(b.Lines) > 0 {
		if err := r.setupHandleLines(slot, b.Lines); err != nil {
			return rollback(err)
		}
	}
	if len(b.PointClouds) > 0 {
		if err := r.setupHandlePointClouds(slot, b.PointClouds); err != nil {
			return rollback(err)
		}
	}
	if len(b.Labels3D) > 0 || len(b.Sprites3D) > 0 {
		if err := r.setupHandleBillboards(slot, b); err != nil {
			return rollback(err)
		}
	}

	he = &r.handles[slot]
	he.drawableCount = drawableCount
	he.hasLightmaps = hasLightmaps
	r.indexHandleParts(he)
	if isBase {
		r.builtHasLightmaps = hasLightmaps
		r.builtLightmapDrawables = len(b.Drawables)
		r.builtLightmapDLRev = builtDataLayerRev(b)
		r.builtLightmapValid = true
	}
	if len(b.Occluders) > 0 {
		he.occluders = append(he.occluders[:0], b.Occluders...)
		if !r.opts.DisableOcclusion && r.occ == nil {
			r.occ = render3d.NewOcclusionBuffer(r.opts.OcclusionWidth, r.opts.OcclusionHeight)
		}
	}

	he.pending--
	if he.pending == 0 && he.err == nil {
		r.activateHandle(slot)
	}
	return slot, gen, nil
}

func (r *Renderer) releasePart(pr *partRecord) {
	r.closePartShaderInstances(pr)
	r.closePartNodeAttrBuf(pr)
	r.releaseMToonPart(pr.part)
	r.releasePerMaterialPart(pr)
	r.releaseSurfaceMapPart(pr.part)
	if pr.skin != nil {
		_ = r.releasePartSkinGPU(pr.skin)
		delete(r.gpuSkin.states, pr.skin)
	}
	if pr.crossFade != nil {
		_ = r.closeCrossFadeEntry(pr.crossFade)
		pr.crossFade = nil
	}
	if pr.draw.lmDecals != nil {
		_ = pr.draw.lmDecals.Close()
		pr.draw.lmDecals = nil
	}
	if pr.draw.lmDrawGroup != nil {
		_ = pr.draw.lmDrawGroup.Close()
		pr.draw.lmDrawGroup = nil
		pr.draw.lmTex0, pr.draw.lmTex1, pr.draw.lmTexSky = nil, nil, nil
	}
	if pr.draw.lm != nil {
		_ = pr.draw.lm.Close()
		pr.draw.lm = nil
	}
	pr.lmMesh, pr.lmMat = nil, nil
	if pr.draw.group != nil {
		_ = pr.draw.group.Close()
		pr.draw.group = nil
	}
	_ = r.closePartClipDraw(&pr.draw)
	if pr.draw.transGroup != nil {
		_ = pr.draw.transGroup.Close()
		pr.draw.transGroup = nil
	}
	if pr.draw.drawBuf != nil {
		_ = pr.draw.drawBuf.Close()
		pr.draw.drawBuf = nil
		pr.draw.drawWritten = false
		pr.draw.drawUploaded = nil
		if size := drawUniformSize(pr.trans, pr.tinted); r.residentBufferBytes >= size {
			r.residentBufferBytes -= size
		} else {
			r.residentBufferBytes = 0
		}
	}
	if pr.draw.probeBuf != nil {
		r.residentBufferBytes -= min(r.residentBufferBytes, probeUniformSize(&pr.draw))
		_ = pr.draw.probeBuf.Close()
		pr.draw.probeBuf = nil
		pr.draw.probeSeq = 0
		pr.draw.probeWritten = false
		pr.draw.probeUploaded = nil
	}
	for _, ls := range pr.lodSlots {
		r.releaseMesh(ls, pr.hasOutline)
	}
	pr.lodSlots = nil
	pr.lodLevels = nil
	pr.lodSkins = nil
	r.releaseMesh(pr.meshSlot, pr.hasOutline)
	r.releaseMaterial(pr.matSlot)
}

func (r *Renderer) allocMeshSlot() uint32 {
	if len(r.freeMeshSlots) > 0 {
		last := len(r.freeMeshSlots) - 1
		slot := r.freeMeshSlots[last]
		r.freeMeshSlots = r.freeMeshSlots[:last]
		return slot
	}
	slot := uint32(len(r.meshes))
	r.meshes = append(r.meshes, nil)
	return slot
}

func (r *Renderer) allocMatSlot() uint32 {
	if len(r.freeMatSlots) > 0 {
		last := len(r.freeMatSlots) - 1
		slot := r.freeMatSlots[last]
		r.freeMatSlots = r.freeMatSlots[:last]
		return slot
	}
	slot := uint32(len(r.materials))
	r.materials = append(r.materials, nil)
	return slot
}

// canGPUSkinAtRegister reports whether a skinned part p is eligible for GPU bone-texture
// skinning at registration time, matching cpuSkinReason so we can skip uploading unused
// per-part CPU-skinning vertex buffers and pre-acquire the shared GPUFullSkinnedMesh.
func (r *Renderer) canGPUSkinAtRegister(b *Built, d *Drawable, p *Part, matSlot uint32, level int) bool {
	if level != 0 || d == nil || d.LODLevel() > 0 || r.opts.DisableGPUSkinning || r.activeOverrideMaterial() != nil {
		return false
	}
	if r.dev == nil || !r.dev.SupportsFormat(gpu.FormatRGBA32Float) || p == nil || p.Skin == nil || d.Skin == nil {
		return false
	}
	if n := len(d.Skin.Joints); n == 0 || n > render3d.MaxBoneTextureJoints {
		return false
	}
	if p.cloth != nil || p.softBody != nil {
		return false
	}
	if partMorph(p) != nil || partHasLODMorph(p) {
		return false
	}
	if hasNodeMeshCollider(d.Node) || hasNodeMeshCollider(d.Skin.Node) {
		return false
	}
	if drawsTransmission(&p.Material) {
		return false
	}
	if p.Lightmap != nil && b != nil && (p.Lightmap.Texture != nil || b.HasLightmaps()) {
		return false
	}
	if int(matSlot) < len(r.materials) {
		if mat := r.materials[matSlot]; mat != nil && (mat.custom != nil || mat.nodeShader != nil) {
			return false
		}
	}
	m := &p.Material
	if drawsFeatures(m) || drawsClearcoatMaps(m) || hasPerMaterialShading(m) || (drawsSurfaceMaps(m) && !drawsToon(m)) || drawsSlotUVs(m) {
		return false
	}
	if r.vsmShadow != nil || r.hasContactShadows() || (r.transShadow != nil && isColoredShadowCaster(m)) {
		return false
	}
	return true
}

// allocDeferredSkinMeshSlot reserves a lightweight sharedMesh slot for a GPU-skinned part
// without uploading mutable CPU-skinning vertex buffers.
func (r *Renderer) allocDeferredSkinMeshSlot(key meshResKey) uint32 {
	slot := r.allocMeshSlot()
	sm := &sharedMesh{
		key:          key,
		slot:         slot,
		refs:         1,
		state:        resReady,
		deferredSkin: true,
	}
	r.meshes[slot] = sm
	r.meshByKey[key] = slot
	return slot
}

func (r *Renderer) acquireMorphMesh(obj string, mm render3d.MorphMesh, weights []float32, evalMesh render3d.Mesh, colors []math3d.Vec4, colored, needOutline bool, mat *Material, uvSet uint8) (uint32, error) {
	mm, evalMesh = morphWithVertexUVs(mm, uvSet), withVertexUVs(evalMesh, uvSet)
	slot := r.allocMeshSlot()
	origWeights := mm.Weights
	mm.Weights = slices.Clone(weights)
	gm, err := render3d.UploadMorphMesh(nil, r.dev, mm, render3d.MeshUpload{
		Label:    fmt.Sprintf("%s.morph.%d", r.label, slot),
		Retained: r.opts.Retained,
	})
	if err != nil {
		r.freeMeshSlots = append(r.freeMeshSlots, slot)
		return 0, fmt.Errorf("scenemodel: object %q morph mesh: %w", obj, err)
	}
	sm := &sharedMesh{
		slot:  slot,
		gpu:   gm.Mesh(),
		morph: gm,
		refs:  1,
		state: resReady,
	}
	r.meshes[slot] = sm
	r.residentBufferBytes += gm.ByteSize()

	// If the caller mutated Drawable weights before registering this Built with Renderer, re-evaluate positions/normals for auxiliary buffers (tangents, vertex colors, outline) so they match the uploaded GPUMorphMesh.
	auxMesh := evalMesh
	if !slices.Equal(weights, origWeights) || len(evalMesh.Positions) != len(mm.Base.Positions) {
		pos, norm := evalMorphMeshCPU(&mm, weights, nil, nil)
		auxMesh = render3d.Mesh{Positions: pos, Normals: norm, UVs: morphedUVs(&mm, weights), Indices: mm.Base.Indices}
		colors = morphedColors(&mm, colors, weights)
		if len(evalMesh.Tangents) == len(evalMesh.Positions) && mat != nil {
			var written []math3d.Vec4
			if hasTangentDeltas(&mm) {
				written = render3d.MorphTangents(nil, mm.Base.Tangents, norm, mm.Targets, weights)
			}
			if nm, ok, tErr := withNormalMapTangents(auxMesh, mat, written); tErr == nil && ok {
				auxMesh.Tangents = nm.Tangents
			}
		}
	}

	if mat != nil && needsTangents(mat) {
		if sm.tangents, err = r.uploadTangents(slot, auxMesh); err != nil {
			r.releaseMesh(slot, false)
			return 0, fmt.Errorf("scenemodel: object %q morph mesh tangents: %w", obj, err)
		}
	}
	if colored {
		cm := render3d.ColoredMesh{
			Positions: auxMesh.Positions,
			Normals:   auxMesh.Normals,
			UVs:       auxMesh.UVs,
			Colors:    colors,
			Indices:   auxMesh.Indices,
		}
		gcm, cErr := render3d.UploadColoredMesh(nil, r.dev, cm, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.morph.%d.colored", r.label, slot),
			Retained: r.opts.Retained,
		})
		if cErr != nil {
			r.releaseMesh(slot, false)
			return 0, fmt.Errorf("scenemodel: object %q morph colored mesh: %w", obj, cErr)
		}
		sm.colored = gcm
		r.residentBufferBytes += gcm.ByteSize()
	}
	if needOutline {
		if _, outErr := r.acquireMeshOutline(obj, sm, auxMesh, outlineVertexWeights(colors, outlineChannel(mat, needOutline), len(auxMesh.Positions)), handleRef{}, false); outErr != nil {
			r.releaseMesh(slot, false)
			return 0, outErr
		}
	}
	return slot, nil
}

func (r *Renderer) acquireMesh(obj string, key meshResKey, mesh render3d.Mesh, colors []math3d.Vec4, colored, needOutline, tangents bool, waiter handleRef, allowAsync bool) (slot uint32, pending int, err error) {
	mesh = withVertexUVs(mesh, key.uvSet)
	if existingSlot, ok := r.meshByKey[key]; ok {
		sm := r.meshes[existingSlot]
		if sm != nil && sm.state != resFailed {
			// A slot that a part without a normal or height map created holds no tangents; the first part sharing it that draws them uploads them (#4101).
			if tangents && sm.tangents == nil {
				if sm.tangents, err = r.uploadTangents(existingSlot, mesh); err != nil {
					return 0, 0, fmt.Errorf("scenemodel: object %q mesh tangents: %w", obj, err)
				}
			}
			sm.refs++
			addedWaiter := false
			if sm.state == resPending {
				sm.waiters = append(sm.waiters, waiter)
				addedWaiter = true
				pending++
			}
			if needOutline {
				outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, outlineVertexWeights(colors, key.outlineChannel, len(mesh.Positions)), waiter, allowAsync)
				if outErr != nil {
					if addedWaiter && len(sm.waiters) > 0 {
						sm.waiters = sm.waiters[:len(sm.waiters)-1]
					}
					sm.refs--
					return 0, 0, outErr
				}
				if outPending {
					pending++
				}
			}
			return existingSlot, pending, nil
		}
	}

	slot = r.allocMeshSlot()
	sm := &sharedMesh{
		key:  key,
		slot: slot,
		refs: 1,
	}
	if tangents {
		if sm.tangents, err = r.uploadTangents(slot, mesh); err != nil {
			r.freeMeshSlots = append(r.freeMeshSlots, slot)
			return 0, 0, fmt.Errorf("scenemodel: object %q mesh tangents: %w", obj, err)
		}
	}

	if colored {
		cm := render3d.ColoredMesh{
			Positions: mesh.Positions,
			Normals:   mesh.Normals,
			UVs:       mesh.UVs,
			Colors:    colors,
			Indices:   mesh.Indices,
		}
		if !allowAsync || r.uploader == nil {
			gcm, err := render3d.UploadColoredMesh(nil, r.dev, cm, render3d.MeshUpload{
				Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
				Retained: r.opts.Retained,
			})
			if err != nil {
				r.releaseTangents(sm)
				r.freeMeshSlots = append(r.freeMeshSlots, slot)
				return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, err)
			}
			sm.colored = gcm
			sm.state = resReady
			r.meshes[slot] = sm
			r.meshByKey[key] = slot
			r.residentBufferBytes += gcm.ByteSize()
			if needOutline {
				outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, outlineVertexWeights(colors, key.outlineChannel, len(mesh.Positions)), waiter, allowAsync)
				if outErr != nil {
					r.releaseMesh(slot, false)
					return 0, 0, outErr
				}
				if outPending {
					pending++
				}
			}
			return slot, pending, nil
		}

		if err := cm.Validate(); err != nil {
			r.releaseTangents(sm)
			r.freeMeshSlots = append(r.freeMeshSlots, slot)
			return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, err)
		}

		sm.state = resPending
		r.meshes[slot] = sm
		r.meshByKey[key] = slot

		cmCopy := cm
		sm.upload = r.uploader.QueueColoredMesh(
			context.Background(),
			render3d.PriorityNormal,
			func(ctx context.Context) (render3d.ColoredMesh, error) {
				return cmCopy, nil
			},
			func(gcm *render3d.GPUColoredMesh, uploadErr error) {
				r.onColoredMeshUploaded(sm, gcm, uploadErr)
			},
			render3d.MeshUpload{
				Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
				Retained: r.opts.Retained,
			},
		)

		if sm.state == resFailed {
			failErr := sm.err
			r.releaseMesh(slot, false)
			return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, failErr)
		}
		if sm.state == resPending {
			sm.waiters = append(sm.waiters, waiter)
			pending++
		}
		if needOutline {
			outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, outlineVertexWeights(colors, key.outlineChannel, len(mesh.Positions)), waiter, allowAsync)
			if outErr != nil {
				r.releaseMesh(slot, false)
				return 0, 0, outErr
			}
			if outPending {
				pending++
			}
		}
		return slot, pending, nil
	}

	if !allowAsync || r.uploader == nil {
		gm, err := render3d.UploadMesh(nil, r.dev, mesh, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
			Retained: r.opts.Retained,
		})
		if err != nil {
			r.releaseTangents(sm)
			r.freeMeshSlots = append(r.freeMeshSlots, slot)
			return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, err)
		}
		sm.gpu = gm
		sm.state = resReady
		r.meshes[slot] = sm
		r.meshByKey[key] = slot
		r.residentBufferBytes += gm.ByteSize()
		if needOutline {
			outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, outlineVertexWeights(colors, key.outlineChannel, len(mesh.Positions)), waiter, allowAsync)
			if outErr != nil {
				r.releaseMesh(slot, false)
				return 0, 0, outErr
			}
			if outPending {
				pending++
			}
		}
		return slot, pending, nil
	}

	if err := mesh.Validate(); err != nil {
		r.releaseTangents(sm)
		r.freeMeshSlots = append(r.freeMeshSlots, slot)
		return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, err)
	}

	sm.state = resPending
	r.meshes[slot] = sm
	r.meshByKey[key] = slot

	meshCopy := mesh
	sm.upload = r.uploader.QueueMesh(
		context.Background(),
		render3d.PriorityNormal,
		func(ctx context.Context) (render3d.Mesh, error) {
			return meshCopy, nil
		},
		func(gm *render3d.GPUMesh, uploadErr error) {
			r.onMeshUploaded(sm, gm, uploadErr)
		},
		render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
			Retained: r.opts.Retained,
		},
	)

	if sm.state == resFailed {
		failErr := sm.err
		r.releaseMesh(slot, false)
		return 0, 0, fmt.Errorf("scenemodel: object %q mesh: %w", obj, failErr)
	}
	if sm.state == resPending {
		sm.waiters = append(sm.waiters, waiter)
		pending++
	}
	if needOutline {
		outPending, outErr := r.acquireMeshOutline(obj, sm, mesh, outlineVertexWeights(colors, key.outlineChannel, len(mesh.Positions)), waiter, allowAsync)
		if outErr != nil {
			r.releaseMesh(slot, false)
			return 0, 0, outErr
		}
		if outPending {
			pending++
		}
	}
	return slot, pending, nil
}

// outlineChannel returns the vertex color channel mat weights its outline width by, or ColorChannelNone when the part draws no outline.
func outlineChannel(mat *Material, hasOutline bool) ColorChannel {
	if mat == nil || !hasOutline {
		return ColorChannelNone
	}
	return mat.OutlineWidthSource.VertexChannel
}

// acquireMeshOutline takes a reference to sm's outline mesh, uploading mesh with smoothed normals scaled by weights (smoothOutlineMesh) the first time.
func (r *Renderer) acquireMeshOutline(obj string, sm *sharedMesh, mesh render3d.Mesh, weights []float32, waiter handleRef, allowAsync bool) (pending bool, err error) {
	if sm.outlineRefs > 0 && sm.outlineState != resFailed {
		sm.outlineRefs++
		if sm.outlineState == resPending {
			sm.outlineWaiters = append(sm.outlineWaiters, waiter)
			return true, nil
		}
		return false, nil
	}
	sm.outlineWeights = weights
	if !allowAsync || r.uploader == nil {
		smooth, err := smoothOutlineMesh(mesh, weights)
		if err != nil {
			return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, err)
		}
		gm, err := render3d.UploadMesh(nil, r.dev, smooth, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.outline_mesh.%d", r.label, sm.slot),
			Retained: r.opts.Retained,
		})
		if err != nil {
			return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, err)
		}
		sm.outlineGPU = gm
		sm.outlineState = resReady
		sm.outlineErr = nil
		sm.outlineRefs++
		r.residentBufferBytes += gm.ByteSize()
		return false, nil
	}
	if err := mesh.Validate(); err != nil {
		return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, err)
	}
	sm.outlineState = resPending
	sm.outlineErr = nil
	sm.outlineRefs++
	meshCopy := mesh
	sm.outlineUpload = r.uploader.QueueMesh(
		context.Background(),
		render3d.PriorityNormal,
		func(ctx context.Context) (render3d.Mesh, error) {
			return smoothOutlineMesh(meshCopy, weights)
		},
		func(gm *render3d.GPUMesh, uploadErr error) {
			r.onOutlineMeshUploaded(sm, gm, uploadErr)
		},
		render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.outline_mesh.%d", r.label, sm.slot),
			Retained: r.opts.Retained,
		},
	)
	if sm.outlineState == resFailed {
		failErr := sm.outlineErr
		r.releaseMeshOutline(sm)
		return false, fmt.Errorf("scenemodel: object %q outline mesh: %w", obj, failErr)
	}
	if sm.outlineState == resPending {
		sm.outlineWaiters = append(sm.outlineWaiters, waiter)
		return true, nil
	}
	return false, nil
}

func (r *Renderer) releaseMeshOutline(sm *sharedMesh) {
	if sm == nil || sm.outlineRefs <= 0 {
		return
	}
	sm.outlineRefs--
	if sm.outlineRefs > 0 {
		return
	}
	sm.outlineWaiters = nil
	sm.outlineState = resPending
	sm.outlineErr = nil
	if sm.outlineUpload != nil {
		sm.outlineUpload.Cancel()
		sm.outlineUpload = nil
	}
	if sm.outlineGPU != nil {
		sz := sm.outlineGPU.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.outlineGPU.Close()
		sm.outlineGPU = nil
	}
	sm.outlineWeights = nil
}

func (r *Renderer) onOutlineMeshUploaded(sm *sharedMesh, gm *render3d.GPUMesh, err error) {
	sm.outlineUpload = nil
	if r.closed || r.cam == nil || sm.outlineRefs <= 0 {
		if gm != nil {
			_ = gm.Close()
		}
		return
	}
	if err != nil {
		if gm != nil {
			_ = gm.Close()
		}
		sm.outlineState = resFailed
		sm.outlineErr = err
		waiters := sm.outlineWaiters
		sm.outlineWaiters = nil
		for _, w := range waiters {
			r.failHandleWaiter(w, err)
		}
		return
	}
	sm.outlineGPU = gm
	sm.outlineState = resReady
	r.residentBufferBytes += gm.ByteSize()
	waiters := sm.outlineWaiters
	sm.outlineWaiters = nil
	for _, w := range waiters {
		r.completeHandleWaiter(w)
	}
}

func (r *Renderer) releaseMesh(slot uint32, hadOutline bool) {
	if int(slot) >= len(r.meshes) {
		return
	}
	sm := r.meshes[slot]
	if sm == nil {
		return
	}
	if hadOutline {
		r.releaseMeshOutline(sm)
	}
	sm.refs--
	if sm.refs > 0 {
		return
	}
	if sm.morph == nil {
		if cur, ok := r.meshByKey[sm.key]; ok && cur == slot {
			delete(r.meshByKey, sm.key)
		}
	}
	r.meshes[slot] = nil
	r.freeMeshSlots = append(r.freeMeshSlots, slot)
	sm.waiters = nil
	if sm.upload != nil {
		sm.upload.Cancel()
		sm.upload = nil
	}
	if sm.colored != nil {
		sz := sm.colored.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.colored.Close()
		sm.colored = nil
	}
	if sm.morph != nil {
		sz := sm.morph.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.morph.Close()
		sm.morph = nil
		sm.gpu = nil
	} else if sm.gpu != nil {
		sz := sm.gpu.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.gpu.Close()
		sm.gpu = nil
	}
	r.releaseTangents(sm)
	r.releaseSlotUVBuffer(sm)
	r.releaseSurfaceMapMesh(sm)
	r.releaseVertexInputs(sm)
	if sm.outlineUpload != nil {
		sm.outlineUpload.Cancel()
		sm.outlineUpload = nil
	}
	if sm.outlineGPU != nil {
		sz := sm.outlineGPU.ByteSize()
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
		_ = sm.outlineGPU.Close()
		sm.outlineGPU = nil
	}
}

func (r *Renderer) onColoredMeshUploaded(sm *sharedMesh, gcm *render3d.GPUColoredMesh, err error) {
	sm.upload = nil
	if r.closed || r.cam == nil || sm.refs <= 0 {
		if gcm != nil {
			_ = gcm.Close()
		}
		return
	}
	if err != nil {
		if gcm != nil {
			_ = gcm.Close()
		}
		sm.state = resFailed
		sm.err = err
		if cur, ok := r.meshByKey[sm.key]; ok && cur == sm.slot {
			delete(r.meshByKey, sm.key)
		}
		waiters := sm.waiters
		sm.waiters = nil
		for _, w := range waiters {
			r.failHandleWaiter(w, err)
		}
		return
	}
	sm.colored = gcm
	sm.state = resReady
	r.residentBufferBytes += gcm.ByteSize()
	waiters := sm.waiters
	sm.waiters = nil
	for _, w := range waiters {
		r.completeHandleWaiter(w)
	}
}

func (r *Renderer) onMeshUploaded(sm *sharedMesh, gm *render3d.GPUMesh, err error) {
	sm.upload = nil
	if r.closed || r.cam == nil || sm.refs <= 0 {
		if gm != nil {
			_ = gm.Close()
		}
		return
	}
	if err != nil {
		if gm != nil {
			_ = gm.Close()
		}
		sm.state = resFailed
		sm.err = err
		if cur, ok := r.meshByKey[sm.key]; ok && cur == sm.slot {
			delete(r.meshByKey, sm.key)
		}
		waiters := sm.waiters
		sm.waiters = nil
		for _, w := range waiters {
			r.failHandleWaiter(w, err)
		}
		return
	}
	sm.gpu = gm
	sm.state = resReady
	r.residentBufferBytes += gm.ByteSize()
	waiters := sm.waiters
	sm.waiters = nil
	for _, w := range waiters {
		r.completeHandleWaiter(w)
	}
}

func (r *Renderer) acquireSampler(o render3d.SamplerOptions) (*sharedSampler, error) {
	o.Retained = r.opts.Retained
	if ss, ok := r.samplers[o]; ok {
		ss.refs++
		return ss, nil
	}
	gs, err := render3d.NewGPUSampler(nil, r.dev, o)
	if err != nil {
		return nil, err
	}
	ss := &sharedSampler{opts: o, gpu: gs, refs: 1}
	r.samplers[o] = ss
	return ss, nil
}

func (r *Renderer) releaseSampler(ss *sharedSampler) {
	if ss == nil {
		return
	}
	ss.refs--
	if ss.refs > 0 {
		return
	}
	if cur, ok := r.samplers[ss.opts]; ok && cur == ss {
		delete(r.samplers, ss.opts)
	}
	if ss.gpu != nil {
		_ = ss.gpu.Close()
		ss.gpu = nil
	}
}

// acquireTexture acquires t uploaded as sRGB color or linear data, with its mip chain preserving alpha coverage at coverage when it is above zero (see baseColorCoverage).
func (r *Renderer) acquireTexture(obj string, t *Texture, srgb bool, coverage float32, allowAsync bool) (*sharedTexture, error) {
	key := makeTextureResKey(t, srgb)
	key.coverage = math.Float32bits(coverage)
	if st, ok := r.textures[key]; ok && st.state != resFailed {
		if st.state == resPending && (!allowAsync || r.uploader == nil) {
			// The caller binds the texture at once, so it does not wait for the stream.
			gt, err := r.uploadTextureSync(r.label+" "+t.Name, t, srgb, coverage)
			if err != nil {
				return nil, fmt.Errorf("scenemodel: object %q texture %s: %w", obj, t.Name, err)
			}
			st.refs++
			streamed := st.upload
			r.onTextureUploaded(st, gt, nil)
			if streamed != nil {
				streamed.Cancel()
			}
			return st, nil
		}
		st.refs++
		return st, nil
	}

	st := &sharedTexture{
		key:  key,
		refs: 1,
	}

	// KTX2 containers upload synchronously: the Uploader queues decoded images only.
	if !allowAsync || r.uploader == nil || t.KTX2 != nil {
		gt, err := r.uploadTextureSync(r.label+" "+t.Name, t, srgb, coverage)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: object %q texture %s: %w", obj, t.Name, err)
		}
		st.gpu = gt
		st.state = resReady
		r.textures[key] = st
		r.residentTextureBytes += gt.ByteSize()
		return st, nil
	}

	if t.Image == nil {
		return nil, fmt.Errorf("scenemodel: object %q texture %s: nil image", obj, t.Name)
	}

	st.state = resPending
	r.textures[key] = st
	img := t.Image
	texUploadOpts := render3d.TextureUpload{
		Label:               r.label + " " + t.Name,
		SRGB:                srgb,
		Mipmaps:             t.Mipmaps,
		Retained:            r.opts.Retained,
		Precision:           t.Precision,
		AlphaCoverageCutoff: coverage,
	}
	if textureNeedsUploadDownscale(t) {
		maxDim := t.MaxDimension
		st.upload = r.uploader.QueueTexturePixels(
			context.Background(),
			render3d.PriorityNormal,
			func(ctx context.Context) (render3d.PixelBuffer, error) {
				return decodeRGBA8MaybeDownscale(img, maxDim, srgb)
			},
			func(gt *render3d.GPUTexture, uploadErr error) {
				r.onTextureUploaded(st, gt, uploadErr)
			},
			texUploadOpts,
		)
	} else {
		st.upload = r.uploader.QueueTexture(
			context.Background(),
			render3d.PriorityNormal,
			func(ctx context.Context) (image.Image, error) {
				return img, nil
			},
			func(gt *render3d.GPUTexture, uploadErr error) {
				r.onTextureUploaded(st, gt, uploadErr)
			},
			texUploadOpts,
		)
	}

	if st.state == resFailed {
		failErr := st.err
		r.releaseTexture(st)
		return nil, fmt.Errorf("scenemodel: object %q texture %s: %w", obj, t.Name, failErr)
	}
	return st, nil
}

// uploadTextureSync uploads t now: its encoded KTX2 container through render3d.LoadKTX2 when set, its decoded image through render3d.UploadTexture otherwise. srgb selects an sRGB GPU format, for base color and emissive textures, and coverage is the decoded image's render3d.TextureUpload.AlphaCoverageCutoff.
func (r *Renderer) uploadTextureSync(label string, t *Texture, srgb bool, coverage float32) (*render3d.GPUTexture, error) {
	if t.KTX2 != nil && len(t.KTX2.Bytes) > 0 {
		cs := render3d.KTX2ColorSpaceLinear
		if srgb {
			cs = render3d.KTX2ColorSpaceSRGB
		}
		gt, _, err := render3d.LoadKTX2(nil, r.dev, t.KTX2.Bytes, render3d.KTX2Upload{
			Label:      label,
			Retained:   r.opts.Retained,
			Sampler:    t.Sampler,
			ColorSpace: cs,
		})
		return gt, err
	}
	opts := render3d.TextureUpload{
		Label:               label,
		SRGB:                srgb,
		Mipmaps:             t.Mipmaps,
		Retained:            r.opts.Retained,
		Precision:           t.Precision,
		AlphaCoverageCutoff: coverage,
	}
	if res, ok, err := r.unpacking.take(t, srgb, coverage); err != nil {
		return nil, err
	} else if ok {
		if len(res.mips) > 0 {
			return render3d.UploadTextureMips(nil, r.dev, res.mips, opts)
		}
		return render3d.UploadTexturePixels(nil, r.dev, res.buf, opts)
	}
	if textureNeedsUploadDownscale(t) {
		buf, err := decodeRGBA8MaybeDownscale(t.Image, t.MaxDimension, srgb)
		if err != nil {
			return nil, err
		}
		return render3d.UploadTexturePixels(nil, r.dev, buf, opts)
	}
	return render3d.UploadTexture(nil, r.dev, t.Image, opts)
}

func (r *Renderer) releaseTexture(st *sharedTexture) {
	if st == nil {
		return
	}
	st.refs--
	if st.refs > 0 {
		return
	}
	if cur, ok := r.textures[st.key]; ok && cur == st {
		delete(r.textures, st.key)
	}
	st.waiters = nil
	if st.upload != nil {
		st.upload.Cancel()
		st.upload = nil
	}
	if st.gpu != nil {
		sz := st.gpu.ByteSize()
		if r.residentTextureBytes >= sz {
			r.residentTextureBytes -= sz
		} else {
			r.residentTextureBytes = 0
		}
		_ = st.gpu.Close()
		st.gpu = nil
	}
}

func (r *Renderer) onTextureUploaded(st *sharedTexture, gt *render3d.GPUTexture, err error) {
	st.upload = nil
	// A texture that is no longer pending was uploaded at once for a caller that could not wait.
	if r.closed || r.cam == nil || st.refs <= 0 || st.state != resPending {
		if gt != nil {
			_ = gt.Close()
		}
		return
	}
	if err != nil {
		if gt != nil {
			_ = gt.Close()
		}
		st.state = resFailed
		st.err = err
		if cur, ok := r.textures[st.key]; ok && cur == st {
			delete(r.textures, st.key)
		}
		waiters := st.waiters
		st.waiters = nil
		for _, sm := range waiters {
			r.failMaterial(sm, err)
		}
		return
	}
	st.gpu = gt
	st.state = resReady
	r.residentTextureBytes += gt.ByteSize()
	waiters := st.waiters
	st.waiters = nil
	for _, sm := range waiters {
		if sm.refs <= 0 || sm.state != resPending {
			continue
		}
		if sm.custom != nil {
			r.onCustomTextureUploaded(sm, st)
			continue
		}
		if sm.nodeShader != nil {
			for _, ct := range sm.customTex {
				if ct.tex == st && sm.customPending > 0 {
					sm.customPending--
				}
			}
			if sm.customPending == 0 {
				sm.state = resReady
				mWaiters := sm.waiters
				sm.waiters = nil
				for _, w := range mWaiters {
					r.completeHandleWaiter(w)
				}
			}
			continue
		}
		if !sm.texturesReady() {
			continue
		}
		bg, bindErr := r.bindMaterial(sm)
		if bindErr != nil {
			r.failMaterial(sm, bindErr)
			continue
		}
		if bindErr = r.bindNormalMap(sm); bindErr != nil {
			_ = bg.Close()
			r.failMaterial(sm, bindErr)
			continue
		}
		if bindErr = r.bindMaterialFeatures(sm); bindErr != nil {
			_ = bg.Close()
			if sm.normal != nil && sm.normal.group != nil {
				_ = sm.normal.group.Close()
				sm.normal.group = nil
			}
			r.failMaterial(sm, bindErr)
			continue
		}
		if bindErr = r.bindMaterialClearcoat(sm); bindErr != nil {
			_ = bg.Close()
			if sm.normal != nil && sm.normal.group != nil {
				_ = sm.normal.group.Close()
				sm.normal.group = nil
			}
			if sm.featureGroup != nil {
				_ = sm.featureGroup.Close()
				sm.featureGroup = nil
			}
			if sm.featureNormalGroup != nil {
				_ = sm.featureNormalGroup.Close()
				sm.featureNormalGroup = nil
			}
			r.failMaterial(sm, bindErr)
			continue
		}
		var outlineBG *gpu.BindGroup
		if sm.outlineBuf != nil {
			outlineBG, bindErr = r.createOutlineMaterialGroup(sm)
			if bindErr != nil {
				_ = bg.Close()
				if sm.normal != nil && sm.normal.group != nil {
					_ = sm.normal.group.Close()
					sm.normal.group = nil
				}
				if sm.featureGroup != nil {
					_ = sm.featureGroup.Close()
					sm.featureGroup = nil
				}
				if sm.featureNormalGroup != nil {
					_ = sm.featureNormalGroup.Close()
					sm.featureNormalGroup = nil
				}
				if sm.clearcoatGroup != nil {
					_ = sm.clearcoatGroup.Close()
					sm.clearcoatGroup = nil
				}
				if sm.clearcoatNormalGroup != nil {
					_ = sm.clearcoatNormalGroup.Close()
					sm.clearcoatNormalGroup = nil
				}
				r.failMaterial(sm, bindErr)
				continue
			}
		}
		sm.group = bg
		sm.outlineGroup = outlineBG
		sm.state = resReady
		mWaiters := sm.waiters
		sm.waiters = nil
		for _, w := range mWaiters {
			r.completeHandleWaiter(w)
		}
	}
}

// onCustomTextureUploaded binds st to every parameter of the custom material sm that samples it and, once no parameter texture is pending, syncs sm and completes its waiters.
func (r *Renderer) onCustomTextureUploaded(sm *sharedMaterial, st *sharedTexture) {
	for _, ct := range sm.customTex {
		if ct.tex != st {
			continue
		}
		var samp *render3d.GPUSampler
		if ct.sampler != nil {
			samp = ct.sampler.gpu
		}
		if err := sm.custom.SetTexture(ct.name, st.gpu, samp); err != nil {
			r.failMaterial(sm, err)
			return
		}
		if sm.customPending > 0 {
			sm.customPending--
		}
	}
	if sm.customPending > 0 {
		return
	}
	if err := sm.custom.Sync(r.dev); err != nil {
		r.failMaterial(sm, err)
		return
	}
	sm.state = resReady
	waiters := sm.waiters
	sm.waiters = nil
	for _, w := range waiters {
		r.completeHandleWaiter(w)
	}
}

func (r *Renderer) createOutlineMaterialGroup(sm *sharedMaterial) (*gpu.BindGroup, error) {
	if sm == nil || sm.outlineBuf == nil {
		return nil, fmt.Errorf("scenemodel: outline material group: missing outline buffer")
	}
	tex, samp := r.white, r.defaultSampler
	if sm.tex != nil {
		tex = sm.tex.gpu
	}
	if sm.sampler != nil {
		samp = sm.sampler.gpu
	}
	widthTex, widthSamp := r.white, r.defaultSampler
	if sm.outlineMap.tex != nil {
		widthTex = sm.outlineMap.tex.gpu
	}
	if sm.outlineMap.sampler != nil {
		widthSamp = sm.outlineMap.sampler.gpu
	}
	if tex == nil || samp == nil || widthTex == nil || widthSamp == nil {
		return nil, fmt.Errorf("scenemodel: outline material group: missing base or width texture or sampler")
	}
	return r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  r.label + ".outline.mat",
		Layout: r.outlineMatLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: sm.outlineBuf, Size: outlineUniformSize},
			{Binding: 1, Texture: tex.Texture()},
			{Binding: 2, Sampler: samp.Sampler()},
			{Binding: 3, Texture: widthTex.Texture()},
			{Binding: 4, Sampler: widthSamp.Sampler()},
		},
	})
}

// bindMaterialFeatures creates sm's feature-enabled BaseColorGroup bind group (and normal-mapped feature bind group when sm also has a normal map). It does nothing when sm.featureBuf is nil.
func (r *Renderer) bindMaterialFeatures(sm *sharedMaterial) error {
	if sm == nil || sm.featureBuf == nil {
		return nil
	}
	if err := r.ensureFeatureTexLayout(); err != nil {
		return err
	}
	layout := r.featureTexLayout
	baseCount := uint32(2 * (1 + materialMapCount))
	entries := append(r.materialBaseEntries(sm),
		gpu.BindGroupEntry{Binding: baseCount, Buffer: sm.featureBuf, Size: sm.featureBuf.Size()},
	)
	if sm.lobeMaps != nil {
		var err error
		if layout, err = r.ensureFeatureLobeTexLayout(false); err != nil {
			return err
		}
		entries = append(entries, lobeMapEntries(sm.lobeMaps, false)...)
	}
	fbg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:   r.label + ".material.features",
		Layout:  layout,
		Entries: entries,
	})
	if err != nil {
		return err
	}
	if sm.normal != nil {
		if err := r.ensureFeatureNormalTexLayout(); err != nil {
			_ = fbg.Close()
			return err
		}
		nEntries := append(append(r.materialBaseEntries(sm), r.normalMapEntries(sm.normal)...),
			gpu.BindGroupEntry{Binding: baseCount + 5, Buffer: sm.featureBuf, Size: sm.featureBuf.Size()},
		)
		nLayout := r.featureNormalTexLayout
		if sm.lobeMaps != nil {
			if nLayout, err = r.ensureFeatureLobeTexLayout(true); err != nil {
				_ = fbg.Close()
				return err
			}
			nEntries = append(nEntries, lobeMapEntries(sm.lobeMaps, true)...)
		}
		fnbg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:   r.label + ".normalmap.features",
			Layout:  nLayout,
			Entries: nEntries,
		})
		if err != nil {
			_ = fbg.Close()
			return err
		}
		sm.featureNormalGroup = fnbg
	}
	sm.featureGroup = fbg
	return nil
}
func (r *Renderer) acquireMaterial(obj string, key materialResKey, mat *Material, waiter handleRef, allowAsync bool) (slot uint32, pending bool, err error) {
	if existingSlot, ok := r.matByKey[key]; ok {
		sm := r.materials[existingSlot]
		if sm != nil && sm.state != resFailed {
			sm.refs++
			if sm.state == resPending {
				sm.waiters = append(sm.waiters, waiter)
				return existingSlot, true, nil
			}
			return existingSlot, false, nil
		}
	}

	if mat != nil && mat.Shader != nil {
		return r.acquireCustomMaterial(obj, key, mat, waiter, allowAsync)
	}
	if mat != nil && mat.ShaderGraph != nil {
		return r.acquireNodeMaterial(obj, key, mat, waiter, allowAsync)
	}

	sm := &sharedMaterial{key: key, refs: 1}
	if t := mat.BaseColorTexture; t != nil {
		if sm.tex, sm.sampler, err = r.acquireMaterialTexture(obj, t, true, baseColorCoverage(mat), allowAsync); err != nil {
			return 0, false, err
		}
	}
	srgb := materialMapsSRGB(mat)
	for i, t := range materialMaps(mat) {
		if t == nil {
			continue
		}
		mm := &sm.maps[i]
		if mm.tex, mm.sampler, err = r.acquireMaterialTexture(obj, t, srgb[i], 0, allowAsync); err != nil {
			r.releaseMaterialTextures(sm)
			return 0, false, err
		}
	}

	if t := transmissionTexture(mat); t != nil {
		if sm.trans.tex, sm.trans.sampler, err = r.acquireMaterialTexture(obj, t, false, 0, allowAsync); err != nil {
			r.releaseMaterialTextures(sm)
			return 0, false, err
		}
	}
	if t := transThicknessTexture(mat); t != nil {
		if sm.thickness.tex, sm.thickness.sampler, err = r.acquireMaterialTexture(obj, t, false, 0, allowAsync); err != nil {
			r.releaseMaterialTextures(sm)
			return 0, false, err
		}
	}

	if sm.normal, err = r.acquireNormalMap(obj, mat, allowAsync); err != nil {
		r.releaseMaterialTextures(sm)
		return 0, false, err
	}

	roughSrc := mat.MetallicRoughnessTexture
	if roughSrc == nil {
		roughSrc = mat.RoughnessTexture
	}

	if t := mat.OutlineWidthSource.Texture; t != nil && mat.HasOutline() && !r.opts.DisableOutlines {
		if sm.outlineMap.tex, sm.outlineMap.sampler, err = r.acquireMaterialTexture(obj, t, false, 0, allowAsync); err != nil {
			r.releaseNormalMap(sm.normal)
			sm.normal = nil
			r.releaseMaterialTextures(sm)
			return 0, false, err
		}
	}

	if mat.HasOutline() && !r.opts.DisableOutlines {
		if err := r.ensureOutlinePipelines(r.shading, false); err != nil {
			r.releaseNormalMap(sm.normal)
			sm.normal = nil
			r.releaseMaterialTextures(sm)
			return 0, false, fmt.Errorf("scenemodel: object %q outline pipeline: %w", obj, err)
		}
		enc := encodeOutlineUniform(r.outlineScratch[:], mat)
		sm.outlineBuf, err = r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.outline.mat.%s", r.label, obj),
			Size:     outlineUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     enc,
			Retained: r.opts.Retained,
		})
		if err == nil {
			copy(sm.outlineUploaded[:], enc)
		}
		if err != nil {
			r.releaseNormalMap(sm.normal)
			sm.normal = nil
			r.releaseMaterialTextures(sm)
			return 0, false, fmt.Errorf("scenemodel: object %q outline buffer: %w", obj, err)
		}
	}

	if drawsFeatures(mat) {
		if err := r.ensureFeatureTexLayout(); err != nil {
			if sm.outlineBuf != nil {
				_ = sm.outlineBuf.Close()
				sm.outlineBuf = nil
			}
			r.releaseNormalMap(sm.normal)
			sm.normal = nil
			r.releaseMaterialTextures(sm)
			return 0, false, fmt.Errorf("scenemodel: object %q feature layout: %w", obj, err)
		}
		if sm.lobeMaps, err = r.createLobeMaps(obj, mat); err != nil {
			if sm.outlineBuf != nil {
				_ = sm.outlineBuf.Close()
				sm.outlineBuf = nil
			}
			r.releaseNormalMap(sm.normal)
			sm.normal = nil
			r.releaseMaterialTextures(sm)
			return 0, false, err
		}
		enc := encodeFeatureUniform(*mat, r.featureScratch[:])
		encodeLobeMapLayers(enc, sm.lobeMaps)
		sm.featureBuf, err = r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.mat.features.%s", r.label, obj),
			Size:     uint64(len(enc)),
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     enc,
			Retained: r.opts.Retained,
		})
		if err != nil {
			if sm.outlineBuf != nil {
				_ = sm.outlineBuf.Close()
				sm.outlineBuf = nil
			}
			r.releaseNormalMap(sm.normal)
			sm.normal = nil
			r.releaseMaterialTextures(sm)
			return 0, false, fmt.Errorf("scenemodel: object %q feature uniform buffer: %w", obj, err)
		}
	}

	if drawsClearcoatMaps(mat) {
		if sm.clearcoatMaps, err = r.createClearcoatMaps(obj, mat); err != nil {
			if sm.featureBuf != nil {
				_ = sm.featureBuf.Close()
				sm.featureBuf = nil
			}
			if sm.outlineBuf != nil {
				_ = sm.outlineBuf.Close()
				sm.outlineBuf = nil
			}
			r.releaseNormalMap(sm.normal)
			sm.normal = nil
			r.releaseMaterialTextures(sm)
			return 0, false, err
		}
	}

	slot = r.allocMatSlot()
	sm.slot = slot
	sm.roughSrc = roughSrc
	if !sm.texturesReady() {
		sm.state = resPending
		sm.waiters = append(sm.waiters, waiter)
		r.materials[slot] = sm
		r.matByKey[key] = slot
		if sm.outlineBuf != nil {
			r.residentBufferBytes += outlineUniformSize
		}
		if sm.featureBuf != nil {
			r.residentBufferBytes += sm.featureBuf.Size()
		}
		ts := sm.textures()
		for i, st := range ts {
			if st != nil && st.state == resPending && !slices.Contains(ts[:i], st) {
				st.waiters = append(st.waiters, sm)
			}
		}
		return slot, true, nil
	}

	bg, err := r.bindMaterial(sm)
	if err == nil {
		if err = r.bindNormalMap(sm); err != nil {
			_ = bg.Close()
		}
	}
	if err == nil {
		if err = r.bindMaterialFeatures(sm); err != nil {
			_ = bg.Close()
		}
	}
	if err == nil {
		if err = r.bindMaterialClearcoat(sm); err != nil {
			_ = bg.Close()
		}
	}
	var outlineBG *gpu.BindGroup
	if err == nil && sm.outlineBuf != nil {
		if outlineBG, err = r.createOutlineMaterialGroup(sm); err != nil {
			_ = bg.Close()
		}
	}
	if err != nil {
		if sm.clearcoatGroup != nil {
			_ = sm.clearcoatGroup.Close()
			sm.clearcoatGroup = nil
		}
		if sm.clearcoatNormalGroup != nil {
			_ = sm.clearcoatNormalGroup.Close()
			sm.clearcoatNormalGroup = nil
		}
		if sm.featureGroup != nil {
			_ = sm.featureGroup.Close()
			sm.featureGroup = nil
		}
		if sm.featureNormalGroup != nil {
			_ = sm.featureNormalGroup.Close()
			sm.featureNormalGroup = nil
		}
		if sm.featureBuf != nil {
			_ = sm.featureBuf.Close()
			sm.featureBuf = nil
		}
		if sm.outlineBuf != nil {
			_ = sm.outlineBuf.Close()
			sm.outlineBuf = nil
		}
		r.releaseNormalMap(sm.normal)
		sm.normal = nil
		r.freeMatSlots = append(r.freeMatSlots, slot)
		r.releaseMaterialTextures(sm)
		return 0, false, fmt.Errorf("scenemodel: object %q material bind group: %w", obj, err)
	}
	sm.group = bg
	sm.outlineGroup = outlineBG
	sm.state = resReady
	r.materials[slot] = sm
	r.matByKey[key] = slot
	if sm.outlineBuf != nil {
		r.residentBufferBytes += outlineUniformSize
	}
	if sm.featureBuf != nil {
		r.residentBufferBytes += sm.featureBuf.Size()
	}
	return slot, false, nil
}

// acquireMaterialTexture acquires t, uploaded as sRGB color or linear data with the alpha coverage cutoff coverage (see acquireTexture), and its sampler for a material.
func (r *Renderer) acquireMaterialTexture(obj string, t *Texture, srgb bool, coverage float32, allowAsync bool) (*sharedTexture, *sharedSampler, error) {
	ss, err := r.acquireSampler(t.Sampler)
	if err != nil {
		return nil, nil, fmt.Errorf("scenemodel: object %q texture %s sampler: %w", obj, t.Name, err)
	}
	st, err := r.acquireTexture(obj, t, srgb, coverage, allowAsync)
	if err != nil {
		r.releaseSampler(ss)
		return nil, nil, err
	}
	return st, ss, nil
}

// textures returns the shared textures sm samples, base color first, then the PBR maps, the normal map, the transmission map, the height map, the outline width map, and the transmissive volume thickness map, nil for those it leaves to r.white or omits.
func (sm *sharedMaterial) textures() [6 + materialMapCount]*sharedTexture {
	ts := [6 + materialMapCount]*sharedTexture{sm.tex}
	for i := range sm.maps {
		ts[1+i] = sm.maps[i].tex
	}
	if sm.normal != nil {
		ts[1+materialMapCount] = sm.normal.tex
		ts[3+materialMapCount] = sm.normal.heightTex
	}
	ts[2+materialMapCount] = sm.trans.tex
	ts[4+materialMapCount] = sm.outlineMap.tex
	ts[5+materialMapCount] = sm.thickness.tex
	return ts
}

// texturesReady reports whether every texture sm samples is uploaded.
func (sm *sharedMaterial) texturesReady() bool {
	for _, st := range sm.textures() {
		if st != nil && st.state != resReady {
			return false
		}
	}
	return true
}

// materialBaseEntries returns the BaseColorGroup bind group entries (bindings 0-7) for sm's base color, metallic-roughness, occlusion and emissive textures and samplers, with r.white and r.defaultSampler standing in for those sm does not have.
func (r *Renderer) materialBaseEntries(sm *sharedMaterial) []gpu.BindGroupEntry {
	entries := make([]gpu.BindGroupEntry, 0, 2*(1+materialMapCount)+4)
	add := func(st *sharedTexture, ss *sharedSampler) {
		tex, samp := r.white, r.defaultSampler
		if st != nil {
			tex = st.gpu
		}
		if ss != nil {
			samp = ss.gpu
		}
		b := uint32(len(entries))
		entries = append(entries, gpu.BindGroupEntry{Binding: b, Texture: tex.Texture()}, gpu.BindGroupEntry{Binding: b + 1, Sampler: samp.Sampler()})
	}
	add(sm.tex, sm.sampler)
	for i := range sm.maps {
		add(sm.maps[i].tex, sm.maps[i].sampler)
	}
	return entries
}

// bindMaterial creates sm's bind group at BaseColorGroup: the base color, metallic-roughness, occlusion and emissive textures and samplers, r.white and r.defaultSampler standing in for those sm does not have.
func (r *Renderer) bindMaterial(sm *sharedMaterial) (*gpu.BindGroup, error) {
	return r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{Label: r.label + ".material", Layout: r.texLayout, Entries: r.materialBaseEntries(sm)})
}

// releaseMaterialTextures releases every texture and sampler sm holds.
func (r *Renderer) releaseMaterialTextures(sm *sharedMaterial) {
	if sm.tex != nil {
		r.releaseTexture(sm.tex)
		sm.tex = nil
	}
	if sm.sampler != nil {
		r.releaseSampler(sm.sampler)
		sm.sampler = nil
	}
	for i := range sm.maps {
		r.releaseMaterialMap(&sm.maps[i])
	}
	r.releaseMaterialMap(&sm.trans)
	r.releaseMaterialMap(&sm.thickness)
	r.releaseMaterialMap(&sm.outlineMap)
	r.releaseLobeMaps(sm)
	r.releaseClearcoatMaps(sm)
}

// releaseMaterialMap releases mm's texture and sampler.
func (r *Renderer) releaseMaterialMap(mm *sharedMaterialMap) {
	if mm.tex != nil {
		r.releaseTexture(mm.tex)
		mm.tex = nil
	}
	if mm.sampler != nil {
		r.releaseSampler(mm.sampler)
		mm.sampler = nil
	}
}

func (r *Renderer) acquireCustomMaterial(obj string, key materialResKey, mat *Material, waiter handleRef, allowAsync bool) (slot uint32, pending bool, err error) {
	cs := mat.Shader
	colorFmt := r.colorFormatFor(ShadingLit)
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	label := r.label + ".custom"
	if cs.Path != "" {
		label = r.label + ".custom." + cs.Path
	}
	desc := customShaderDescFromMaterial(label, mat, r.frame.Layout(), r.drawLayout, gpu.FrontCCW, colorFmt, depthFmt, r.sampleCountFor(ShadingLit), r.opts.Retained)
	usesScene := withCustomScene(&desc, cs, r.sceneLayout, r.clustered != nil && r.clustered.IsFallback(), r.litDecals)
	decalLines := 0
	if !usesScene {
		decalLayout, err := r.customDecalLayoutFor(cs)
		if err != nil {
			return 0, false, fmt.Errorf("scenemodel: object %q custom material %q: %w", obj, cs.Path, err)
		}
		decalLines = withCustomSceneDecals(&desc, cs, decalLayout)
	}
	cm, err := render3d.NewCustomMaterial(nil, r.dev, desc)
	if err = customSceneDecalsErr(err, decalLines); err != nil {
		return 0, false, fmt.Errorf("scenemodel: object %q custom material %q: %w", obj, cs.Path, err)
	}

	// The auxiliary shadings draw custom parts with their built-in pipelines, which sample the base color and map textures at BaseColorGroup; the defaults stand in for them.
	group, err := r.bindMaterial(&sharedMaterial{})
	if err != nil {
		_ = cm.Close()
		return 0, false, fmt.Errorf("scenemodel: object %q custom material %q default group: %w", obj, cs.Path, err)
	}

	var bindings []customTexBinding
	rollback := func(retErr error) (uint32, bool, error) {
		_ = group.Close()
		for _, ct := range bindings {
			if ct.tex != nil {
				r.releaseTexture(ct.tex)
			}
			if ct.sampler != nil {
				r.releaseSampler(ct.sampler)
			}
		}
		_ = cm.Close()
		return 0, false, retErr
	}

	pendingCount := 0
	var pendingTex []*sharedTexture
	pendingSeen := make(map[*sharedTexture]bool)
	for _, p := range cs.Params {
		if p.Kind != render3d.ParamTexture || p.Texture == nil {
			continue
		}
		ss, err := r.acquireSampler(p.Texture.Sampler)
		if err != nil {
			return rollback(fmt.Errorf("scenemodel: object %q shader texture %s sampler: %w", obj, p.Name, err))
		}
		st, err := r.acquireTexture(obj, p.Texture, p.SRGB, 0, allowAsync)
		if err != nil {
			r.releaseSampler(ss)
			return rollback(err)
		}
		bindings = append(bindings, customTexBinding{name: p.Name, tex: st, sampler: ss})
		if st.state == resReady {
			if err := cm.SetTexture(p.Name, st.gpu, ss.gpu); err != nil {
				return rollback(fmt.Errorf("scenemodel: object %q shader texture %s: %w", obj, p.Name, err))
			}
		} else {
			pendingCount++
			if !pendingSeen[st] {
				pendingSeen[st] = true
				pendingTex = append(pendingTex, st)
			}
		}
	}

	if pendingCount == 0 {
		if err := cm.Sync(r.dev); err != nil {
			return rollback(fmt.Errorf("scenemodel: object %q custom material %q sync: %w", obj, cs.Path, err))
		}
	}

	slot = r.allocMatSlot()
	sm := &sharedMaterial{
		key:           key,
		slot:          slot,
		group:         group,
		custom:        cm,
		customDesc:    desc,
		customScene:   usesScene,
		customDecals:  r.litDecals && customShaderCallsSceneDecals(cs),
		customTex:     bindings,
		customPending: pendingCount,
		refs:          1,
	}
	r.residentBufferBytes += cm.ByteSize()
	r.materials[slot] = sm
	r.matByKey[key] = slot

	if pendingCount > 0 {
		sm.state = resPending
		sm.waiters = append(sm.waiters, waiter)
		for _, st := range pendingTex {
			st.waiters = append(st.waiters, sm)
		}
		return slot, true, nil
	}

	sm.state = resReady
	return slot, false, nil
}

// customMaterialFor returns the render3d.CustomMaterial that draws the parts of the custom material sm in the current shading, with clockwise front faces when mirrored: sm.custom or sm.customMirrored when the shading's color target is the lit one, otherwise a variant in sm.customTargets compiled for that target. It returns nil in the auxiliary shadings, which draw custom parts with their built-in pipelines, and when the variant does not exist yet and create is false or sm is still waiting on its textures.
func (r *Renderer) customMaterialFor(sm *sharedMaterial, mirrored, create bool) (*render3d.CustomMaterial, error) {
	if sm == nil || sm.custom == nil || r.shading.auxiliary() {
		return nil, nil
	}
	mirrored = mirrored && sm.customDesc.Cull != gpu.CullNone
	format, samples := r.colorFormatFor(r.shading), r.sampleCountFor(r.shading)
	primary := format == sm.customDesc.ColorFormat && normalizedSampleCount(samples) == normalizedSampleCount(sm.customDesc.SampleCount)
	if primary && !mirrored {
		return sm.custom, nil
	}
	if primary && sm.customMirrored != nil {
		return sm.customMirrored, nil
	}
	key := customTargetKey{format: format, samples: normalizedSampleCount(samples), mirrored: mirrored}
	if !primary {
		if cm := sm.customTargets[key]; cm != nil {
			return cm, nil
		}
	}
	if !create || sm.state != resReady {
		return nil, nil
	}
	desc := sm.customDesc
	desc.ColorFormat = format
	desc.SampleCount = samples
	if !primary {
		desc.Label += fmt.Sprintf(".%s.x%d", format, key.samples)
	}
	if mirrored {
		desc.FrontFace = gpu.FrontCW
		desc.Label += ".mirrored"
	}
	cm, err := r.newCustomVariant(sm, desc)
	if err != nil {
		return nil, err
	}
	if primary {
		sm.customMirrored = cm
		return cm, nil
	}
	if sm.customTargets == nil {
		sm.customTargets = make(map[customTargetKey]*render3d.CustomMaterial)
	}
	sm.customTargets[key] = cm
	return cm, nil
}

// normalizedSampleCount returns n, with 0 (which pipelines take as one sample) as 1.
func normalizedSampleCount(n int) int {
	if n <= 0 {
		return 1
	}
	return n
}

// newCustomVariant compiles desc, a variant of sm.customDesc, and binds the parameter textures sm holds.
func (r *Renderer) newCustomVariant(sm *sharedMaterial, desc render3d.CustomShaderDesc) (*render3d.CustomMaterial, error) {
	cm, err := render3d.NewCustomMaterial(nil, r.dev, desc)
	if err != nil {
		return nil, err
	}
	for _, ct := range sm.customTex {
		if ct.tex == nil || ct.tex.gpu == nil {
			continue
		}
		var samp *render3d.GPUSampler
		if ct.sampler != nil {
			samp = ct.sampler.gpu
		}
		if err := cm.SetTexture(ct.name, ct.tex.gpu, samp); err != nil {
			_ = cm.Close()
			return nil, err
		}
	}
	if err := cm.Sync(r.dev); err != nil {
		_ = cm.Close()
		return nil, err
	}
	r.residentBufferBytes += cm.ByteSize()
	return cm, nil
}

// closeCustomMaterials closes every render3d.CustomMaterial sm holds and returns the resident bytes they used.
func (sm *sharedMaterial) closeCustomMaterials() (bytes uint64, err error) {
	closeOne := func(cm *render3d.CustomMaterial) {
		if cm != nil {
			bytes += cm.ByteSize()
			err = errors.Join(err, cm.Close())
		}
	}
	closeOne(sm.custom)
	closeOne(sm.customMirrored)
	for _, cm := range sm.customTargets {
		closeOne(cm)
	}
	sm.custom, sm.customMirrored, sm.customTargets = nil, nil, nil
	return bytes, err
}

func (r *Renderer) releaseMaterial(slot uint32) {
	if int(slot) >= len(r.materials) {
		return
	}
	sm := r.materials[slot]
	if sm == nil {
		return
	}
	sm.refs--
	if sm.refs > 0 {
		return
	}
	if cur, ok := r.matByKey[sm.key]; ok && cur == slot {
		delete(r.matByKey, sm.key)
	}
	r.materials[slot] = nil
	r.freeMatSlots = append(r.freeMatSlots, slot)
	sm.waiters = nil
	if sm.group != nil {
		_ = sm.group.Close()
		sm.group = nil
	}
	if sm.featureGroup != nil {
		_ = sm.featureGroup.Close()
		sm.featureGroup = nil
	}
	if sm.featureNormalGroup != nil {
		_ = sm.featureNormalGroup.Close()
		sm.featureNormalGroup = nil
	}
	if sm.clearcoatGroup != nil {
		_ = sm.clearcoatGroup.Close()
		sm.clearcoatGroup = nil
	}
	if sm.clearcoatNormalGroup != nil {
		_ = sm.clearcoatNormalGroup.Close()
		sm.clearcoatNormalGroup = nil
	}
	if sm.featureBuf != nil {
		size := sm.featureBuf.Size()
		_ = sm.featureBuf.Close()
		sm.featureBuf = nil
		if r.residentBufferBytes >= size {
			r.residentBufferBytes -= size
		} else {
			r.residentBufferBytes = 0
		}
	}
	if sm.outlineGroup != nil {
		_ = sm.outlineGroup.Close()
		sm.outlineGroup = nil
	}
	if sm.outlineBuf != nil {
		_ = sm.outlineBuf.Close()
		sm.outlineBuf = nil
		if r.residentBufferBytes >= outlineUniformSize {
			r.residentBufferBytes -= outlineUniformSize
		} else {
			r.residentBufferBytes = 0
		}
	}
	if sm.roughGroup != nil {
		_ = sm.roughGroup.Close()
		sm.roughGroup = nil
	}
	if sm.roughTex != nil {
		r.releaseTexture(sm.roughTex)
		sm.roughTex = nil
	}
	if sm.roughSampler != nil {
		r.releaseSampler(sm.roughSampler)
		sm.roughSampler = nil
	}
	sm.roughSrc = nil
	r.releaseNormalMap(sm.normal)
	sm.normal = nil
	r.releaseMaterialTextures(sm)
	if sz, _ := sm.closeCustomMaterials(); r.residentBufferBytes >= sz {
		r.residentBufferBytes -= sz
	} else {
		r.residentBufferBytes = 0
	}
	_ = sm.closeNodeMaterials()
	for _, ct := range sm.customTex {
		if ct.tex != nil {
			r.releaseTexture(ct.tex)
		}
		if ct.sampler != nil {
			r.releaseSampler(ct.sampler)
		}
	}
	sm.customTex = nil
}

func (r *Renderer) failMaterial(sm *sharedMaterial, err error) {
	if sm == nil || sm.refs <= 0 || sm.state == resFailed {
		return
	}
	sm.state = resFailed
	sm.err = err
	if cur, ok := r.matByKey[sm.key]; ok && cur == sm.slot {
		delete(r.matByKey, sm.key)
	}
	waiters := sm.waiters
	sm.waiters = nil
	for _, w := range waiters {
		r.failHandleWaiter(w, err)
	}
}

func (r *Renderer) completeHandleWaiter(w handleRef) {
	if int(w.slot) >= len(r.handles) {
		return
	}
	he := &r.handles[w.slot]
	if !he.alive || he.gen != w.gen {
		return
	}
	if he.pending > 0 {
		he.pending--
	}
	if he.pending == 0 && he.err == nil {
		r.activateHandle(w.slot)
	}
}

func (r *Renderer) failHandleWaiter(w handleRef, err error) {
	if int(w.slot) >= len(r.handles) {
		return
	}
	he := &r.handles[w.slot]
	if !he.alive || he.gen != w.gen {
		return
	}
	if he.err == nil {
		he.err = err
	}
	if he.pending > 0 {
		he.pending--
	}
}

// partRecordLevels returns, as [part index, LOD level, level item] triples in order, the records Renderer registers for the parts of d: level 0 for each part, drawing it with its own material, and each coarser level drawn as an item of its own (Part.ownLODItems) right after its part. The levels drawn at nodes of their own come last, level by level, so the records of each drawable standing for one (Drawable.lodDrawable) follow each other.
func partRecordLevels(d *Drawable) [][3]int {
	out := make([][3]int, 0, len(d.Parts))
	var apart [][3]int
	for pi := range d.Parts {
		out = append(out, [3]int{pi, 0, 0})
		d.Parts[pi].ownLODItems(func(k, x int, _ *PartLOD) {
			if d.lodDrawable(k) != d {
				apart = append(apart, [3]int{pi, k, x})
				return
			}
			out = append(out, [3]int{pi, k, x})
		})
	}
	slices.SortStableFunc(apart, func(a, b [3]int) int { return cmp.Compare(a[1], b[1]) })
	return append(out, apart...)
}

// lodSyncBounds returns the union of the bounds of parts[i] and the records after it that belong to the same drawable, the box every lodSync record of the drawable is culled and LOD-selected with, starting from its first record.
func (r *Renderer) lodSyncBounds(parts []partRecord, i int) math3d.AABB {
	d := parts[i].drawable
	bounds := math3d.AABBEmpty()
	for ; i < len(parts) && parts[i].drawable == d; i++ {
		if parts[i].posedOnDraw() {
			continue
		}
		bounds = bounds.Union(r.partBounds(&parts[i]))
	}
	return bounds
}

// indexHandleParts builds compact per-handle indices for skinned drawable runs and morphed parts so per-frame passes skip rigid/static parts.
func (r *Renderer) indexHandleParts(he *handleEntry) {
	he.skinnedRuns = he.skinnedRuns[:0]
	he.morphParts = he.morphParts[:0]
	var skinnedLODGroups map[*lodGroup]struct{}
	for start := 0; start < len(he.parts); {
		d := he.parts[start].drawable
		end := start + 1
		for end < len(he.parts) && he.parts[end].drawable == d {
			end++
		}
		hasSkin := false
		for i := start; i < end; i++ {
			pr := &he.parts[i]
			if pr.skin != nil {
				hasSkin = true
			}
			if int(pr.meshSlot) < len(r.meshes) {
				if sm := r.meshes[pr.meshSlot]; sm != nil && (sm.morph != nil || r.hasLODMorph(pr)) {
					he.morphParts = append(he.morphParts, i)
				}
			}
		}
		if hasSkin {
			he.skinnedRuns = append(he.skinnedRuns, partRange{start: start, end: end})
			if d.lodGroup != nil {
				if skinnedLODGroups == nil {
					skinnedLODGroups = make(map[*lodGroup]struct{})
				}
				skinnedLODGroups[d.lodGroup] = struct{}{}
			}
		}
		start = end
	}
	if len(skinnedLODGroups) > 0 {
		// Include rigid drawables belonging to a lodGroup that contains a skinned drawable so poseSkinnedParts measures the exact same union lodGroup box.
		he.skinnedRuns = he.skinnedRuns[:0]
		for start := 0; start < len(he.parts); {
			d := he.parts[start].drawable
			end := start + 1
			for end < len(he.parts) && he.parts[end].drawable == d {
				end++
			}
			include := false
			if d.lodGroup != nil {
				_, include = skinnedLODGroups[d.lodGroup]
			}
			if !include {
				for i := start; i < end; i++ {
					if he.parts[i].skin != nil {
						include = true
						break
					}
				}
			}
			if include {
				he.skinnedRuns = append(he.skinnedRuns, partRange{start: start, end: end})
			}
			start = end
		}
	}
}

// partWorldMatrix returns drawableWorldMatrix(pr.drawable), reusing the per-frame cached transform during prepareFrame to avoid repeated ancestor-chain walks.
func (r *Renderer) partWorldMatrix(pr *partRecord) math3d.Mat4 {
	if r.worldCacheActive {
		if pr.worldSeq == r.worldCacheSeq {
			return pr.worldMat
		}
		w := drawableWorldMatrix(pr.drawable)
		pr.worldMat = w
		pr.worldSeq = r.worldCacheSeq
		return w
	}
	return drawableWorldMatrix(pr.drawable)
}

// measureLODGroups sets r.lodGroupBoxes to the world box around the visible records of each LOD group in parts, the box every record of the group is culled and LOD-selected with.
func (r *Renderer) measureLODGroups(parts []partRecord) {
	clear(r.lodGroupBoxes)
	var lastDrawable *Drawable
	var lastWorld math3d.Mat4
	var lastActive bool
	for i := range parts {
		pr := &parts[i]
		d := pr.drawable
		if d.lodGroup == nil || pr.posedOnDraw() {
			continue
		}
		if d != lastDrawable {
			lastDrawable = d
			lastActive = d.Node != nil && d.Node.EffectiveVisible() && d.Node.EffectiveEnabled()
			if lastActive {
				lastWorld = r.partWorldMatrix(pr)
			}
		}
		if !lastActive {
			continue
		}
		if r.worldCacheActive && pr.worldSeq != r.worldCacheSeq {
			pr.worldMat = lastWorld
			pr.worldSeq = r.worldCacheSeq
		}
		r.addLODGroupBox(d.lodGroup, r.partBounds(pr).Transform(lastWorld))
	}
}

// addLODGroupBox grows the box of group in r.lodGroupBoxes by the world box box.
func (r *Renderer) addLODGroupBox(group *lodGroup, box math3d.AABB) {
	if r.lodGroupBoxes == nil {
		r.lodGroupBoxes = make(map[*lodGroup]math3d.AABB)
	}
	if have, ok := r.lodGroupBoxes[group]; ok {
		box = have.Union(box)
	}
	r.lodGroupBoxes[group] = box
}

// posedOnDraw reports whether pr is the skinned record of a coarser level with its own material, which is posed only after the plan selects its level (poseSkinnedLODs): before that its box is stale, so the drawable's other records, posed every frame, give the drawable's box, as a skinned part's box stands for its coarser levels.
func (pr *partRecord) posedOnDraw() bool {
	return pr.lodSrc != nil && pr.skin != nil
}

// partBounds returns pr's mesh bounds in its drawable's draw space (node space, or world space when Skin.WorldSpace is true): posed bounds for a skinned part, or the box its vertices lie in for the frame's joints when the frame culled it, the GPU skins it (partSkinState.byReach) or poseSkinnedParts asks for it (partSkinState.reach), live morphed bounds for a morphed part, or the static mesh bounds.
func (r *Renderer) partBounds(pr *partRecord) math3d.AABB {
	if pr.skin != nil && (pr.skin.culled || r.skinBoundsReach && pr.skin.reachOK) {
		return pr.skin.reach
	}
	if pr.skin != nil && pr.skin.valid {
		if pr.skin.byReach && pr.skin.reachOK {
			return pr.skin.reach
		}
		return pr.skin.bounds
	}
	if int(pr.meshSlot) < len(r.meshes) {
		if sm := r.meshes[pr.meshSlot]; sm != nil && sm.morph != nil {
			return sm.morph.Bounds()
		}
	}
	return pr.meshBounds()
}

func (r *Renderer) updateMorphAuxBuffers(sm *sharedMesh, mm *render3d.MorphMesh, weights []float32, colors []math3d.Vec4, mat *Material, uvSet uint8) {
	if sm == nil || mm == nil || (sm.colored == nil && sm.outlineGPU == nil && sm.tangents == nil) {
		return
	}
	drawn := morphWithVertexUVs(*mm, uvSet)
	mm = &drawn
	pos, norm := evalMorphMeshCPU(mm, weights, nil, nil)
	m := render3d.Mesh{
		Positions: pos,
		Normals:   norm,
		UVs:       morphedUVs(mm, weights),
		Indices:   mm.Base.Indices,
	}
	if sm.tangents != nil && hasTangentDeltas(mm) {
		m.Tangents = render3d.MorphTangents(nil, mm.Base.Tangents, norm, mm.Targets, weights)
	}
	if sm.colored != nil && sm.colored.Valid() {
		cm := render3d.ColoredMesh{
			Positions: pos,
			Normals:   norm,
			UVs:       m.UVs,
			Colors:    morphedColors(mm, colors, weights),
			Indices:   mm.Base.Indices,
		}
		if data := cm.AppendVertexData(nil); len(data) > 0 {
			r.dev.WriteBuffer(sm.colored.VertexBuffer(), 0, data)
		}
	}
	if sm.outlineGPU != nil && sm.outlineGPU.Valid() {
		om := m
		if smoothed, err := smoothOutlineNormalsInto(r.outlineNormalsScratch, m, sm.outlineWeights); err == nil {
			r.outlineNormalsScratch = smoothed
			om.Normals = smoothed
		}
		if data := om.AppendVertexData(nil); len(data) > 0 {
			r.dev.WriteBuffer(sm.outlineGPU.VertexBuffer(), 0, data)
		}
	}
	if sm.tangents != nil {
		r.updateTangents(sm.tangents, m, mat)
	}
}

// hasLODMorph reports whether a coarser LOD level of pr, one with a mesh slot of its own, is a morph mesh.
func (r *Renderer) hasLODMorph(pr *partRecord) bool {
	for _, ls := range pr.lodSlots {
		if ls != pr.meshSlot && int(ls) < len(r.meshes) {
			if lsm := r.meshes[ls]; lsm != nil && lsm.morph != nil {
				return true
			}
		}
	}
	return false
}

func (r *Renderer) syncMorphMeshes(writeGPU bool) {
	r.morphPasses++
	r.morphedParts = 0
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for _, pi := range he.morphParts {
			pr := &he.parts[pi]
			if int(pr.meshSlot) >= len(r.meshes) {
				continue
			}
			sm := r.meshes[pr.meshSlot]
			// A coarser level can have targets while the part has none (Drawable.SetLODMorphTargets on such a part), so its levels follow the weights even when the part's own mesh is not a morph mesh.
			if sm == nil || (sm.morph == nil && !r.hasLODMorph(pr)) {
				continue
			}
			d := pr.drawable
			if d != nil && pr.morphGen != d.morphGen {
				r.morphedParts++
				hasAux := false
				if sm.morph != nil {
					_ = sm.morph.SetWeights(d.morphWeights)
					hasAux = sm.colored != nil || sm.outlineGPU != nil || sm.tangents != nil
				}
				for _, ls := range pr.lodSlots {
					if ls == pr.meshSlot || int(ls) >= len(r.meshes) {
						continue
					}
					if lsm := r.meshes[ls]; lsm != nil && lsm.morph != nil && lsm.morph.TargetCount() == len(d.morphWeights) {
						_ = lsm.morph.SetWeights(d.morphWeights)
						if lsm.colored != nil || lsm.outlineGPU != nil || lsm.tangents != nil {
							hasAux = true
						}
					}
				}
				if hasAux {
					pr.morphExtraDirty = true
				}
				pr.morphGen = d.morphGen
			}
			if writeGPU {
				if sm.morph != nil {
					sm.morph.Update(r.dev)
				}
				for _, ls := range pr.lodSlots {
					if ls == pr.meshSlot || int(ls) >= len(r.meshes) {
						continue
					}
					if lsm := r.meshes[ls]; lsm != nil && lsm.morph != nil {
						lsm.morph.Update(r.dev)
					}
				}
				if pr.morphExtraDirty && d != nil {
					r.updateMorphAuxBuffers(sm, pr.morph, d.morphWeights, pr.part.VertexColors, &pr.part.Material, pr.uvSet)
					for li, ls := range pr.lodSlots {
						if ls == pr.meshSlot || int(ls) >= len(r.meshes) || li >= len(pr.part.LODs) {
							continue
						}
						if lsm := r.meshes[ls]; lsm != nil && lsm.morph != nil && lsm.morph.TargetCount() == len(d.morphWeights) {
							lv := &pr.part.LODs[li]
							r.updateMorphAuxBuffers(lsm, lv.morph, d.morphWeights, lv.VertexColors, &pr.part.Material, pr.uvSet)
						}
					}
					pr.morphExtraDirty = false
				}
			}
		}
		if len(he.instanced) > 0 {
			r.syncInstancedMorphs(he, writeGPU)
		}
	}
}

// worldBounds computes the union world-space AABB of all visible, enabled
// drawables across the initial Built and all active ready handles with zero
// allocations.
func (r *Renderer) worldBounds() (math3d.AABB, bool) {
	bounds := math3d.AABBEmpty()
	any := false
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		var lastDrawable *Drawable
		var lastWorld math3d.Mat4
		var lastVisible bool
		for pi := range he.parts {
			pr := &he.parts[pi]
			d := pr.drawable
			if d != lastDrawable {
				lastDrawable = d
				n := d.Node
				lastVisible = n != nil && n.EffectiveVisible() && n.EffectiveEnabled()
				if lastVisible {
					lastWorld = r.partWorldMatrix(pr)
				}
			}
			if !lastVisible {
				continue
			}
			if r.worldCacheActive && pr.worldSeq != r.worldCacheSeq {
				pr.worldMat = lastWorld
				pr.worldSeq = r.worldCacheSeq
			}
			if pr.posedOnDraw() {
				continue
			}
			b := r.partBounds(pr)
			if b.Empty() {
				continue
			}
			bounds = bounds.Union(b.Transform(lastWorld))
			any = true
		}
		for fi := range he.furs {
			f := he.furs[fi].src
			if f == nil || f.Node == nil || !f.Node.EffectiveVisible() || !f.Node.EffectiveEnabled() || f.LocalBounds.Empty() {
				continue
			}
			bounds = bounds.Union(f.LocalBounds.Transform(f.Node.WorldMatrix()))
			any = true
		}
	}
	for ti := range r.terrains {
		t := r.terrains[ti].src
		if t == nil || t.Node == nil || t.Heightmap == nil || !t.Node.EffectiveVisible() || !t.Node.EffectiveEnabled() {
			continue
		}
		b := t.Heightmap.Bounds()
		if b.Empty() {
			continue
		}
		for _, fl := range t.Foliage {
			if fl == nil || fl.Field == nil {
				continue
			}
			swayPad := foliageSwayPad(fl.Field.Layer, r.foliageWind)
			if fb := fl.Field.Bounds(); !fb.Empty() && aabbFinite(fb) {
				if swayPad > 0 {
					fb.Min.X -= swayPad
					fb.Max.X += swayPad
					fb.Min.Z -= swayPad
					fb.Max.Z += swayPad
				}
				if aabbFinite(fb) {
					b = b.Union(fb)
				}
			}
			if len(fl.Field.Layer.Instances) > 0 {
				rad := fl.Field.Layer.BoundingRadius
				if !isFinite32(rad) || rad <= 0 {
					rad = fl.defaultRadius
				}
				if !isFinite32(rad) || rad <= 0 {
					rad = 1
				}
				for _, inst := range fl.Field.Layer.Instances {
					if !isFinite32(inst.Position[0]) || !isFinite32(inst.Position[1]) {
						continue
					}
					if y, ok := t.Heightmap.HeightAt(inst.Position[0], inst.Position[1]); ok && isFinite32(y) {
						s := inst.Scale
						if !isFinite32(s) || s <= 0 {
							s = 1
						}
						radS := s * rad
						if !isFinite32(radS) {
							continue
						}
						padXZ := radS + swayPad
						if !isFinite32(padXZ) {
							padXZ = radS
						}
						p := math3d.Vec3{X: inst.Position[0], Y: y, Z: inst.Position[1]}
						pad := math3d.Vec3{X: padXZ, Y: radS, Z: padXZ}
						lo, hi := p.Sub(pad), p.Add(pad)
						if aabbFinite(math3d.AABB{Min: lo, Max: hi}) {
							b = b.ExpandPoint(lo).ExpandPoint(hi)
						}
					}
				}
			}
		}
		bounds = bounds.Union(b.Transform(r.terrainEffectiveModel(t)))
		any = true
	}
	return bounds, any
}
