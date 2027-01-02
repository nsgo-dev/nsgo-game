package scenemodel

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"image"
	"image/png"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

const defaultGLBGenerator = "nsgo-dev/game scenemodel"

// ExportOptions configures [ExportGLB].
type ExportOptions struct {
	// IncludeHidden includes nodes whose EffectiveVisible() or EffectiveEnabled() is false (including hidden layers). When false (the default), hidden and disabled subtrees are skipped, matching Built.AppendDrawItems.
	IncludeHidden bool
	// NodeVisibility exports hidden nodes as hidden glTF nodes: a node that is not visible is exported as a visible one would be, and its glTF node carries KHR_node_visibility with visible false (declared in extensionsUsed), which gltf.Load reads into gltf.Node.Hidden and Build turns back into a hidden scene node. A node under an exported parent is marked when its own Visible (or, with IncludeHidden, Enabled) is false; one written as a scene root, such as every node with Flatten, a skinned mesh node or a child of a collapsed layer, is marked when it or any ancestor is hidden or disabled. Disabled subtrees are still skipped unless IncludeHidden is set.
	NodeVisibility bool
	// NodeExtras writes each exported node's ExtrasAttachmentKey attachment, a json.RawMessage, as the extras of its glTF node, which gltf.Load reads into gltf.Node.Extras and Build attaches to the scene node again. A node split in two (see ExportGLB) writes them on the half that keeps its name, and coarser LOD level nodes carry those of their LODNode.Extras. An attachment of another type or that is not valid JSON is an error, and JSON null writes no extras.
	NodeExtras bool
	// ResourceExtras writes the extras the Built carries for other glTF objects: each exported material's Material.Extras, the Drawable.MeshExtras of each drawable's level 0 mesh and LODNode.MeshExtras of its coarser ones, and the Camera.Extras, Light.Extras and Skin.Extras of each camera (with Cameras), light (with Lights) and skin it writes, which gltf.Load reads into the Extras of gltf.Material, gltf.Mesh, gltf.Camera, gltf.Light and gltf.Skin. Each must be valid JSON, and JSON null writes no extras, as empty extras do. A material with a DepthLayer, or a mesh with named morph targets, writes extras.depthLayer or extras.targetNames over its own extras, which must then be a JSON object. A material, mesh or skin written once for several parts or drawables (those sharing a MaterialID, the same mesh or *Skin) carries the extras of the first; drawables whose MeshExtras differ do not share a mesh.
	ResourceExtras bool
	// Scenes, when not empty, writes one glTF scene for each entry instead of the single scene "Scene" holding every export root (the nodes of Built.Layers, else of the topmost Built.Objects, else the topmost Built.Drawables). Each scene's root nodes are the glTF nodes exported for its Nodes, so scenes share the meshes, materials, accessors and buffer of the one GLB, and a node listed by several scenes is written once and listed by each. Nodes the export needs outside every scene's Nodes, such as skin joints, cameras, lights, kept, animated or physics nodes elsewhere and animation camera nodes, are roots of every scene. A scene must hold the joints of every skinned node it holds, as glTF requires, so joints under a node only other scenes list are an error; list that node in the skinned node's scene too. A nil node, a node listed twice in one scene, or a node under another listed node is an error.
	Scenes []GLBScene
	// DefaultScene is the index into Scenes of the scene viewers show first, written as the GLB's scene; it must be 0 without Scenes.
	DefaultScene int
	// Flatten bakes each exported drawable node's world transform into a single-level list of glTF scene root nodes instead of preserving the scene3d parent-child hierarchy. Returns an error wrapping scene3d.ErrNotDecomposable if an exported node has a sheared world matrix that cannot be represented as glTF TRS.
	Flatten bool
	// Report, when non-nil, is populated with counts of exported entities and a deterministic list of textures, material maps, and scene features that ExportGLB intentionally did not export.
	Report *ExportReport
	// Animations holds sampled clips, such as those cutscene.SampleGLTFAnimation returns, written as glTF animations with translation, rotation, scale and morph weights channels on the exported nodes, each keyed at its own Times or the clip's and interpolated as its Interpolation says (LINEAR by default), so a clip that moves skin joints plays on the exported skin. A weights channel animates the mesh of its node (for a split skinned node, the root node carrying the mesh); one whose node has no exported morph targets is left out and recorded as "animation_channel". Each clip's GLBAnimation.Skipped entries are copied into Report.Skipped. A channel's node is exported with its ancestors even when it draws nothing; a channel whose node is hidden or disabled (and not a skin joint) is left out and recorded as "animation_channel". A clip's CameraNode is written once per name as an extra root node carrying a glTF camera, and a channel with no Node resolves its NodeName against those camera nodes, then Built.Objects IDs, then exported node names. A clip's Pointers are written as KHR_animation_pointer channels, which gltf.Load reads back into gltf.Animation.Pointers; one whose node, material, camera or (with Lights) KHR_lights_punctual light index the GLB does not hold, whose GLBPointerTarget names an object it does not write, or that targets anything else, is left out and recorded as "animation_channel". Animations cannot be combined with Flatten, because their channels hold local transforms.
	Animations []GLBAnimation
	// Cameras writes each visible, enabled scene camera (Built.Cameras) as a glTF camera on its node, exporting the node and its ancestors, instead of recording it as skipped. A camera of a loaded model keeps its glTF name, aspect ratio, xmag and infinite far plane until its Doc's projection, field of view, size or clip planes change, from when it is written as a scene camera is, from its Doc and named after its Object.
	Cameras bool
	// Lights writes each visible, enabled directional, point and spot scene light (Built.Lights) as a KHR_lights_punctual light on its node, exporting the node and its ancestors, instead of recording it as skipped. Area lights, which the extension cannot describe, stay skipped.
	Lights bool
	// LightIntensityScale multiplies the intensity of each light Lights writes; 0 means 1. A scene light's intensity is a unitless scale, which the model-light import reads back unchanged at 1, while KHR_lights_punctual specifies lux for directional and candela for point and spot lights, so a caller handing the file to an engine sets the factor that maps its scene's brightness to those units. It must be finite and non-negative.
	LightIntensityScale float32
	// LODs writes each coarser LOD level of a drawable (Part.LODs) as a sibling of the node carrying its mesh, named after that node with an "_LOD<n>" suffix and holding the same transform and, unless the level is rigid (PartLOD.Skin), skin, so Build reads the chain back with its default thresholds. A level with a Node of its own (Drawable.LODNodes) holds that node's transform, children and animation channels instead, and its mesh and skin the names given there, and drawables limited to a level (Drawable.LODLevel) are written below its node. A level's mesh has a primitive for each part drawn at it, with the level's own material and variants when it has them (PartLOD.Material and Variants); a part hidden at the level has none. The node of a skinned mesh with a rigid level or one with a Node of its own stays at its place in the hierarchy as with KeepSkinnedInPlace, or with Flatten keeps its world transform, since the rigid level is drawn with it. Viewers that do not know the convention draw every level, so without it only level 0 is written and coarser levels are recorded as "lod".
	LODs bool
	// LODFormat picks how LODs writes the coarser levels: as siblings by default, or with LODFormatMSFT as MSFT_lod alternates. It has no effect without LODs.
	LODFormat LODFormat
	// Meshopt, when non-nil, compresses the GLB with gltf.CompressGLB and these options, so viewers need EXT_meshopt_compression (or KHR_meshopt_compression) support to read it.
	Meshopt *gltf.MeshoptOptions
	// Generator overrides asset.generator when non-empty (defaults to "nsgo-dev/game scenemodel").
	Generator string
	// Copyright, when non-empty, is written as asset.copyright, which gltf.Load reads into gltf.Asset.Copyright.
	Copyright string
	// Extras and AssetExtras, when not empty, are written as the extras of the glTF root and of its asset, which gltf.Load reads into gltf.Document.Extras and gltf.Asset.Extras, so file-level metadata such as a manifest, a unit or provenance survives Load, Build and ExportGLB when the caller passes those values back. Each must be valid JSON, and JSON null writes no extras, as empty extras do.
	Extras      json.RawMessage
	AssetExtras json.RawMessage
	// WeightFormat picks the component type of skinned meshes' WEIGHTS_0 accessors. The default, WeightFloat, writes FLOAT; WeightUnsignedByte and WeightUnsignedShort write normalized integers, a quarter or half the size, as mobile and web targets often ship them.
	WeightFormat WeightFormat
	// KeepNodes, when non-nil, is called once on each node under the export roots (the nodes of Built.Layers, else of the topmost Built.Objects, else the topmost Built.Drawables) that IncludeHidden or NodeVisibility lets through, in document order. Each node it returns true for is exported with its name and transform, and with its ancestors, even when nothing under it draws, so empty socket and attachment nodes a game finds by name survive the export. A kept node that draws is exported as it would be without the option.
	KeepNodes func(*scene3d.Node) bool
	// KeepSkeleton exports every node of each exported skin's skeleton as KeepNodes exports a kept node, not only its joints, so a skin listing a subset of a skeleton's joints (a skeleton LOD that drops finger, face or twist joints) writes the same hierarchy as the full skin while the glTF skin still lists only the subset. The skeleton is the nearest common ancestor of the skin's joints and every node under it; when that ancestor is a Built.Layers node, the parent of an export root, or above either, it is each joint and every node under it instead. Hidden skeleton nodes are kept only with IncludeHidden or NodeVisibility, and disabled ones only with IncludeHidden, while the joints themselves are always exported.
	KeepSkeleton bool
	// Skins lists skins to write after those of the exported drawables, for an armature no mesh deforms, such as one that is only animated, only carries attachments, or whose meshes are in another file. Each is written as a drawable's skin is, with its joint nodes, skeleton root and inverse bind matrices, so a loader or retargeting tool finds the skeleton. One listed twice or also used by an exported drawable is written once. A nil skin, or one without joints or with a nil joint, is an error.
	Skins []*Skin
	// Physics writes KHR_physics_rigid_bodies and KHR_implicit_shapes for the scene's 3D physics components (body3d, collider3d, trigger3d, and joint3d) on their nodes, exporting those nodes and their ancestors. Physics features the extensions cannot express are recorded in Report.Skipped. Without it, physics components are not exported and output is unchanged.
	Physics bool
	// KeepSkinnedInPlace writes each skinned mesh node at its place in the hierarchy, under its own name and with its own transform, children, camera, light and animation channels, carrying its mesh and skin, as glTF 2.0 permits because it ignores a skinned mesh node's transform. No "_mesh" or "_transform" node is split off, so a converter reproducing another tool's node tree, such as Blender's glTF exporter, keeps its names and parents. Viewers that wrongly apply a skinned mesh node's transform draw the mesh moved by it, and the Khronos validator warns with NODE_SKINNED_MESH_NON_ROOT (or NODE_SKINNED_MESH_LOCAL_TRANSFORMS for a root) and, for a channel on the node, ANIMATION_CHANNEL_TARGET_NODE_SKIN. It cannot be combined with Flatten, which writes no hierarchy.
	KeepSkinnedInPlace bool
}

// WeightFormat is the component type [ExportGLB] writes WEIGHTS_0 with.
type WeightFormat int

const (
	// WeightFloat writes FLOAT weights.
	WeightFloat WeightFormat = iota
	// WeightUnsignedByte writes normalized UNSIGNED_BYTE weights whose four components sum to exactly 255 on every vertex.
	WeightUnsignedByte
	// WeightUnsignedShort writes normalized UNSIGNED_SHORT weights whose four components sum to exactly 65535 on every vertex.
	WeightUnsignedShort
)

// LODFormat is the form [ExportGLB] writes coarser LOD levels in with ExportOptions.LODs.
type LODFormat int

const (
	// LODFormatSiblings writes each level as an _LOD<n> sibling of the node carrying level 0, which Build reads with its default thresholds and viewers that do not know the names draw on top of it.
	LODFormatSiblings LODFormat = iota
	// LODFormatMSFT writes each level as a node with the same name and transform, but in no scene, and lists them in MSFT_lod.ids of the node carrying level 0, with every level's PartLOD.MinScreenRatio in its extras as MSFT_screencoverage, beside those NodeExtras writes. Build reads the same levels and thresholds back, and a viewer without MSFT_lod, which only extensionsUsed lists, draws level 0 alone. MSFT_lod has no distance thresholds, so a level's MaxDistance is recorded as "lod".
	//
	// Drawables limited to one level (Drawable.LODLevel) go below the alternate of their level, and the skinned meshes among them and beside them keep their place in the hierarchy as with KeepSkinnedInPlace. With Flatten, which writes no hierarchy, they are left out and recorded as "lod".
	//
	// A viewer with MSFT_lod replaces level 0's node together with its children, while Build keeps drawing children that belong to no level.
	LODFormatMSFT
)

// ExportReport summarizes what [ExportGLB] wrote and what it intentionally left out.
type ExportReport struct {
	// Nodes, Meshes, Materials, Textures, Skins, Cameras, Lights, and Animations count the entities written to the GLB.
	Nodes      int
	Meshes     int
	Materials  int
	Textures   int
	Skins      int
	Cameras    int
	Lights     int
	Animations int
	// NodeIndex, MaterialIndex, CameraIndex and LightIndex map each scene node, MaterialID, Built.Cameras camera and Built.Lights light ExportGLB writes to its index among the GLB's nodes, materials, cameras and KHR_lights_punctual lights, so a caller can address them, as GLBPointerTarget does, without matching names. A skinned node split in two (see ExportGLB) maps to the half holding its transform and children, not the root node carrying its mesh. ExportUSDZ leaves them nil.
	NodeIndex     map[*scene3d.Node]int
	MaterialIndex map[uint32]int
	CameraIndex   map[*Camera]int
	LightIndex    map[*Light]int
	// Skipped lists textures, material maps, material properties, LODs, lightmaps, second UV sets without a first, animation channels, and out-of-scope scene objects (such as terrains, cameras unless ExportOptions.Cameras is set, and lights unless ExportOptions.Lights is set) that were not written into the GLB, in deterministic order.
	Skipped []ExportSkipped
}

// ExportSkipped records one texture, material map, material property, or scene feature that [ExportGLB] did not write into the GLB.
type ExportSkipped struct {
	// Kind identifies the category of omitted data, such as "shader_material", "material_property", "uv_transform", "lod", "lightmap", "texcoord_1", "extra_uv_set", "extra_color_set", "custom_attribute", "material_variant", "morph_targets", "lod_morph_targets", "animation_channel", "animation_events", "point_cloud", "line", "camera", "light", "terrain", "decal", "fog_volume", "particles3d", "reflection_probe", "light_probe_grid", or, with ExportOptions.Physics, "physics_property", "physics_collider", "physics_material", "physics_joint", or "physics_collision_ignore".
	Kind string
	// Target names the affected material or scene object.
	Target string
	// Detail gives extra context such as the texture name, shader path, material file key of a material property, or reason.
	Detail string
}

// ExportGLB writes the built scene b to w as a deterministic binary glTF 2.0 (.glb) document using each scene3d node's current live transform, so calling ExportGLB after cutscene.TimelinePlayer.Seek exports the posed scene.
//
// Each visible, enabled node with geometry (and any ancestor or joint node needed to hold its transform or skin) is exported in document order with its local translation, rotation, and scale (or baked world transform when opts.Flatten is true). Geometry parts sharing a MeshID share binary vertex and index accessors, any other vertex attribute or index accessor whose component type, type, count, normalization, bounds and bytes match one already written reuses it, and drawables with the same parts and materials share one glTF mesh. A mesh's second UV set (render3d.Mesh.UV2s, such as a glTF TEXCOORD_1 lightmap unwrap) is written as TEXCOORD_1 when the mesh also has UVs, and recorded in opts.Report.Skipped as "texcoord_1" when it does not. Its further UV sets (render3d.Mesh.ExtraUVs) follow as TEXCOORD_2, TEXCOORD_3 and so on, each written only when every lower-numbered set is, as glTF requires; a set left out that way, or that a coarser LOD level lacks while its level 0 writes it, is recorded as "extra_uv_set". Its additional vertex color sets (render3d.Mesh.ExtraColors) follow COLOR_0 as COLOR_1, COLOR_2 and so on, each written only when COLOR_0 and every lower-numbered color set are; a set left out that way, or that a coarser LOD level lacks while its level 0 writes it, is recorded as "extra_color_set". Each application-specific attribute in render3d.Mesh.Custom is written as an accessor under its name, keeping its component type, and a coarser LOD level that lacks one its level 0 has is recorded as "custom_attribute". The polygons of a mesh with valid Faces (render3d.Mesh.FacesValid) are written as the extras gltf.ExtrasFaces of its primitive, which gltf.Load reads into gltf.Primitive.Faces and Build gives the part's mesh again; other viewers draw the same triangles. Skinned drawables (from glTF models or ObjectDoc.Skin) export JOINTS_0 and WEIGHTS_0 vertex attributes alongside glTF skins with inverseBindMatrices, joint node indices, and an optional common skeleton root. An envelope-skinned object that is not a root, or has exported children, a camera, a light or animation channels, keeps its node without the mesh, and its mesh and skin go on an extra root node named after it with a "_mesh" suffix and no transform, so viewers that apply a skinned mesh node's transform agree with glTF 2.0, which ignores it. A glTF model's skinned mesh node is likewise written as a root node with no transform under its source name; its exported children, camera, light or animation channels other than weights stay on a transform-only node named after it with a "_transform" suffix. With opts.KeepSkinnedInPlace neither split happens, and every skinned mesh node stays where it is. With opts.Flatten, a skinned node's camera or light is split off the same way, onto a node with its world transform. Only LOD level 0 is written unless opts.LODs is set.
//
// A drawable with morph targets (Drawable.MorphWeights) writes each part's Mesh as the base geometry, so an edit to Mesh after Build that keeps its vertex count is exported with the deltas unchanged, with each target's POSITION and NORMAL deltas, and its TEXCOORD_n and COLOR_n deltas for the UV and color sets the primitive writes, as primitive targets, its current weights as mesh.weights and, when any target is named, the target names as mesh.extras.targetNames, which Blender and three.js read; drawables share such a mesh only when their weights match. A drawable whose parts cannot carry the same targets, or whose geometry was expanded after Build, is exported at its built shape and recorded as "morph_targets".
//
// Each material is named after its material file's path, else its source glTF material's name, else "material_<MaterialID>", with a ".001", ".002", ... suffix on a name an earlier material already took. A material whose object has a color (ObjectDoc.Tint, Modulate of it or an ancestor, or SelfModulate) is written in that color, as Renderer draws it, once for each color, with the color as "_rrggbb" after its name; a GLBPointerTarget on its MaterialID animates every copy, its base color in the color of each. Materials carry baseColorFactor, metallicFactor, roughnessFactor, emissiveFactor (using KHR_materials_emissive_strength when any channel exceeds 1), alphaMode, alphaCutoff (for AlphaMask), doubleSided, KHR_materials_unlit for Unlit, KHR_materials_transmission (transmissionFactor and transmissionTexture) when Transmission is above 0 or TransmissionTexture is set, KHR_materials_clearcoat (clearcoatFactor, clearcoatRoughnessFactor, clearcoatTexture, clearcoatRoughnessTexture, and clearcoatNormalTexture with scale) when Clearcoat is above 0 or any clearcoat texture is set, KHR_materials_sheen (sheenColorFactor, sheenRoughnessFactor and their textures) when Sheen.Color is not black, KHR_materials_diffuse_transmission (diffuseTransmissionFactor, diffuseTransmissionColorFactor and their textures) when Subsurface.Amount is above 0, KHR_materials_volume for an explicit Volume or a solid subsurface (using Subsurface.Radius for both distances only when Volume is absent), KHR_materials_ior when the effective IOR is not glTF's default 1.5, KHR_materials_specular (specularFactor, specularColorFactor and their textures) when Specular.Enabled is set, KHR_materials_anisotropy (anisotropyStrength, anisotropyRotation and anisotropyTexture, a negative Strength written as the tangent turned a quarter turn, and TANGENT derived for its primitives that have normals but no tangents) when Anisotropy.Strength is not 0 or AnisotropyTexture is set, KHR_materials_iridescence (its factor, IOR, thickness range and textures) when Iridescence or one of its textures is set, and KHR_materials_dispersion when Dispersion is above 0. Decoded BaseColorTexture, MetallicRoughnessTexture, NormalTexture (with scale), OcclusionTexture (with strength), EmissiveTexture, TransmissionTexture, clearcoat textures, and the sheen, subsurface, thickness, specular, anisotropy and iridescence textures of the extensions it writes are embedded as deduplicated images with their glTF samplers and the UV sets and KHR_texture_transform of Material.UVTransform, Material.UVRotation, Material.UVTexCoord and Material.SlotUVs: textures with Texture.KTX2 write KTX2 containers via KHR_texture_basisu, textures whose unmodified Texture.Encoded carries PNG, JPEG, or WebP write their original bytes unchanged (WebP via EXT_texture_webp), and modified, procedural, or other textures are encoded as PNG. A RoughnessTexture without a MetallicRoughnessTexture is composed into a metallic-roughness PNG with its red channel as roughness in green and 255 in blue, so metallicFactor alone carries the metalness. A part's Variants are written as its primitive's KHR_materials_variants mappings, their materials exported and shared as the parts' own are, and Built.Variants as the root variants list when any exported primitive has mappings, so a file without them is unchanged. A variant Build left out of Part.Variants because its material reads other UVs than the part's mesh carries is recorded as "material_variant". Custom shader materials, material settings glTF has no place for (toon shading, outlines, rim, backlight, parallax height, triplanar mapping, alpha hashing, non-normal blend modes, front-face culling and depth overrides, each as "material_property" with its material file key as Detail), coarser LODs, lightmaps, and non-mesh scene objects (terrains, decals, fog volumes, 3D particle emitters, probes, cameras unless opts.Cameras is set, and lights unless opts.Lights is set) are omitted and recorded in opts.Report.Skipped when opts.Report is non-nil.
//
// opts.Animations adds sampled clips as glTF animations, opts.Cameras adds the scene's cameras, opts.Lights adds its lights, and opts.KeepNodes and opts.KeepSkeleton keep nodes that would otherwise be pruned, such as sockets and the skeleton joints a coarser skin dropped, and opts.Skins adds skins no drawable uses; with all of them unset the output is the same as without them. opts.NodeVisibility writes hidden nodes marked hidden with KHR_node_visibility and opts.NodeExtras writes each node's ExtrasAttachmentKey attachment as its extras, so a hidden part and node metadata survive export and load; with both unset the output is the same as without them. opts.ResourceExtras writes the extras of materials, meshes, cameras, lights and skins, each GLBAnimation's Extras become its animation's, and opts.Scenes writes several glTF scenes sharing one set of meshes, materials and accessors; with ResourceExtras and Scenes unset and no animation Extras the output is the same as without them.
func ExportGLB(b *Built, w io.Writer, opts ExportOptions) error {
	if b == nil {
		return errors.New("scenemodel: nil Built")
	}
	if w == nil {
		return errors.New("scenemodel: nil writer")
	}
	if err := b.checkNotDropped(); err != nil {
		return err
	}
	return newGLBExporter(b, opts).export(w)
}

type exportGLTFAsset struct {
	Version   string          `json:"version"`
	Generator string          `json:"generator"`
	Copyright string          `json:"copyright,omitempty"`
	Extras    json.RawMessage `json:"extras,omitempty"`
}

type exportGLTFBuffer struct {
	ByteLength int `json:"byteLength"`
}

type exportGLTFBufferView struct {
	Buffer     int `json:"buffer"`
	ByteOffset int `json:"byteOffset"`
	ByteLength int `json:"byteLength"`
	ByteStride int `json:"byteStride,omitempty"`
	Target     int `json:"target,omitempty"`
}

type exportGLTFAccessor struct {
	// BufferView is -1 for an accessor without one, whose elements are zero but for those Sparse lists.
	BufferView    int                       `json:"bufferView"`
	ComponentType int                       `json:"componentType"`
	Normalized    bool                      `json:"normalized,omitempty"`
	Count         int                       `json:"count"`
	Type          string                    `json:"type"`
	Min           []float32                 `json:"min,omitempty"`
	Max           []float32                 `json:"max,omitempty"`
	Sparse        *exportGLTFAccessorSparse `json:"sparse,omitempty"`
}

// MarshalJSON leaves bufferView out when BufferView is -1.
func (a exportGLTFAccessor) MarshalJSON() ([]byte, error) {
	type plain exportGLTFAccessor
	if a.BufferView >= 0 {
		return json.Marshal(plain(a))
	}
	return json.Marshal(struct {
		BufferView *int `json:"bufferView,omitempty"`
		plain
	}{plain: plain(a)})
}

type exportGLTFAccessorSparse struct {
	Count   int `json:"count"`
	Indices struct {
		BufferView    int `json:"bufferView"`
		ComponentType int `json:"componentType"`
	} `json:"indices"`
	Values struct {
		BufferView int `json:"bufferView"`
	} `json:"values"`
}

type exportGLTFSampler struct {
	MagFilter int `json:"magFilter,omitempty"`
	MinFilter int `json:"minFilter,omitempty"`
	WrapS     int `json:"wrapS,omitempty"`
	WrapT     int `json:"wrapT,omitempty"`
}

type exportGLTFImage struct {
	Name       string `json:"name,omitempty"`
	BufferView int    `json:"bufferView"`
	MimeType   string `json:"mimeType"`
}

type exportGLTFTextureSource struct {
	Source int `json:"source"`
}

type exportGLTFTexture struct {
	Sampler    int            `json:"sampler"`
	Source     *int           `json:"source,omitempty"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

type exportGLTFTextureTransform struct {
	Offset   *[2]float32 `json:"offset,omitempty"`
	Rotation float32     `json:"rotation,omitempty"`
	Scale    *[2]float32 `json:"scale,omitempty"`
}

// exportGLTFTextureUV is where a texture reads its UVs: the core texCoord selects the set, and the KHR_texture_transform extension holds a transform.
type exportGLTFTextureUV struct {
	TexCoord   int            `json:"texCoord,omitempty"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

type exportGLTFTextureInfo struct {
	Index int `json:"index"`
	exportGLTFTextureUV
}

type exportGLTFNormalTextureInfo struct {
	Index int      `json:"index"`
	Scale *float32 `json:"scale,omitempty"`
	exportGLTFTextureUV
}

type exportGLTFOcclusionTextureInfo struct {
	Index    int      `json:"index"`
	Strength *float32 `json:"strength,omitempty"`
	exportGLTFTextureUV
}

type exportGLTFPBR struct {
	BaseColorFactor          [4]float32             `json:"baseColorFactor"`
	BaseColorTexture         *exportGLTFTextureInfo `json:"baseColorTexture,omitempty"`
	MetallicFactor           float32                `json:"metallicFactor"`
	RoughnessFactor          float32                `json:"roughnessFactor"`
	MetallicRoughnessTexture *exportGLTFTextureInfo `json:"metallicRoughnessTexture,omitempty"`
}

type exportGLTFTransmission struct {
	TransmissionFactor  float32                `json:"transmissionFactor"`
	TransmissionTexture *exportGLTFTextureInfo `json:"transmissionTexture,omitempty"`
}

type exportGLTFClearcoat struct {
	ClearcoatFactor           float32                      `json:"clearcoatFactor"`
	ClearcoatTexture          *exportGLTFTextureInfo       `json:"clearcoatTexture,omitempty"`
	ClearcoatRoughnessFactor  float32                      `json:"clearcoatRoughnessFactor,omitempty"`
	ClearcoatRoughnessTexture *exportGLTFTextureInfo       `json:"clearcoatRoughnessTexture,omitempty"`
	ClearcoatNormalTexture    *exportGLTFNormalTextureInfo `json:"clearcoatNormalTexture,omitempty"`
}

type exportGLTFSheen struct {
	SheenColorFactor      [3]float32             `json:"sheenColorFactor"`
	SheenColorTexture     *exportGLTFTextureInfo `json:"sheenColorTexture,omitempty"`
	SheenRoughnessFactor  float32                `json:"sheenRoughnessFactor,omitempty"`
	SheenRoughnessTexture *exportGLTFTextureInfo `json:"sheenRoughnessTexture,omitempty"`
}

type exportGLTFDiffuseTransmission struct {
	Factor       float32                `json:"diffuseTransmissionFactor"`
	Texture      *exportGLTFTextureInfo `json:"diffuseTransmissionTexture,omitempty"`
	ColorFactor  [3]float32             `json:"diffuseTransmissionColorFactor"`
	ColorTexture *exportGLTFTextureInfo `json:"diffuseTransmissionColorTexture,omitempty"`
}

// Omit the unbounded distance because JSON cannot represent positive infinity.
type exportGLTFVolume struct {
	ThicknessFactor     float32                `json:"thicknessFactor"`
	ThicknessTexture    *exportGLTFTextureInfo `json:"thicknessTexture,omitempty"`
	AttenuationDistance float32                `json:"attenuationDistance,omitempty"`
	AttenuationColor    *[3]float32            `json:"attenuationColor,omitempty"`
}

type exportGLTFIOR struct {
	IOR float32 `json:"ior"`
}

type exportGLTFSpecular struct {
	SpecularFactor       float32                `json:"specularFactor"`
	SpecularTexture      *exportGLTFTextureInfo `json:"specularTexture,omitempty"`
	SpecularColorFactor  [3]float32             `json:"specularColorFactor"`
	SpecularColorTexture *exportGLTFTextureInfo `json:"specularColorTexture,omitempty"`
}

type exportGLTFAnisotropy struct {
	AnisotropyStrength float32                `json:"anisotropyStrength"`
	AnisotropyRotation float32                `json:"anisotropyRotation,omitempty"`
	AnisotropyTexture  *exportGLTFTextureInfo `json:"anisotropyTexture,omitempty"`
}

// A zero IOR is omitted so glTF's default 1.3 applies.
type exportGLTFIridescence struct {
	IridescenceFactor           float32                `json:"iridescenceFactor"`
	IridescenceTexture          *exportGLTFTextureInfo `json:"iridescenceTexture,omitempty"`
	IridescenceIOR              float32                `json:"iridescenceIor,omitempty"`
	IridescenceThicknessMinimum float32                `json:"iridescenceThicknessMinimum"`
	IridescenceThicknessMaximum float32                `json:"iridescenceThicknessMaximum"`
	IridescenceThicknessTexture *exportGLTFTextureInfo `json:"iridescenceThicknessTexture,omitempty"`
}

type exportGLTFDispersion struct {
	Dispersion float32 `json:"dispersion"`
}

type exportGLTFAnimTarget struct {
	Node       *int           `json:"node,omitempty"`
	Path       string         `json:"path"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

type exportGLTFAnimPointer struct {
	Pointer string `json:"pointer"`
}

type exportGLTFAnimChannel struct {
	Sampler int                  `json:"sampler"`
	Target  exportGLTFAnimTarget `json:"target"`
}

type exportGLTFAnimSampler struct {
	Input         int    `json:"input"`
	Interpolation string `json:"interpolation"`
	Output        int    `json:"output"`
}

type exportGLTFAnimation struct {
	Name     string                  `json:"name,omitempty"`
	Channels []exportGLTFAnimChannel `json:"channels"`
	Samplers []exportGLTFAnimSampler `json:"samplers"`
	Extras   json.RawMessage         `json:"extras,omitempty"`
}

type exportGLTFEmissiveStrength struct {
	EmissiveStrength float32 `json:"emissiveStrength"`
}

type exportGLTFMaterial struct {
	Name                 string                          `json:"name,omitempty"`
	PBRMetallicRoughness exportGLTFPBR                   `json:"pbrMetallicRoughness"`
	NormalTexture        *exportGLTFNormalTextureInfo    `json:"normalTexture,omitempty"`
	OcclusionTexture     *exportGLTFOcclusionTextureInfo `json:"occlusionTexture,omitempty"`
	EmissiveTexture      *exportGLTFTextureInfo          `json:"emissiveTexture,omitempty"`
	EmissiveFactor       *[3]float32                     `json:"emissiveFactor,omitempty"`
	AlphaMode            string                          `json:"alphaMode,omitempty"`
	AlphaCutoff          *float32                        `json:"alphaCutoff,omitempty"`
	DoubleSided          bool                            `json:"doubleSided,omitempty"`
	Extensions           map[string]any                  `json:"extensions,omitempty"`
	// Extras holds a *exportGLTFMaterialExtras, or the json.RawMessage ExportOptions.ResourceExtras writes.
	Extras any `json:"extras,omitempty"`
}

// exportGLTFMaterialExtras is a material's extras object: depthLayer is the Material.DepthLayer that gltf.Material.DepthLayer and render3d read back.
type exportGLTFMaterialExtras struct {
	DepthLayer float32 `json:"depthLayer"`
}

type exportGLTFPrimitive struct {
	Attributes map[string]int   `json:"attributes"`
	Indices    *int             `json:"indices,omitempty"`
	Material   int              `json:"material"`
	Mode       int              `json:"mode"`
	Targets    []map[string]int `json:"targets,omitempty"`
	Extensions map[string]any   `json:"extensions,omitempty"`
	Extras     map[string]any   `json:"extras,omitempty"`
}

type exportGLTFVariant struct {
	Name   string          `json:"name"`
	Extras json.RawMessage `json:"extras,omitempty"`
}

type exportGLTFVariants struct {
	Variants []exportGLTFVariant `json:"variants"`
}

type exportGLTFVariantMapping struct {
	Material int   `json:"material"`
	Variants []int `json:"variants"`
}

type exportGLTFPrimitiveVariants struct {
	Mappings []exportGLTFVariantMapping `json:"mappings"`
}

type exportGLTFMeshExtras struct {
	TargetNames []string `json:"targetNames"`
}

type exportGLTFMesh struct {
	Name       string                `json:"name,omitempty"`
	Primitives []exportGLTFPrimitive `json:"primitives"`
	Weights    []float32             `json:"weights,omitempty"`
	// Extras holds a *exportGLTFMeshExtras, or the json.RawMessage ExportOptions.ResourceExtras writes.
	Extras any `json:"extras,omitempty"`
}

type exportGLTFSkin struct {
	Name                string          `json:"name,omitempty"`
	InverseBindMatrices *int            `json:"inverseBindMatrices,omitempty"`
	Skeleton            *int            `json:"skeleton,omitempty"`
	Joints              []int           `json:"joints"`
	Extras              json.RawMessage `json:"extras,omitempty"`
}

type exportGLTFNode struct {
	Name        string          `json:"name,omitempty"`
	Children    []int           `json:"children,omitempty"`
	Skin        *int            `json:"skin,omitempty"`
	Mesh        *int            `json:"mesh,omitempty"`
	Camera      *int            `json:"camera,omitempty"`
	Translation *[3]float32     `json:"translation,omitempty"`
	Rotation    *[4]float32     `json:"rotation,omitempty"`
	Scale       *[3]float32     `json:"scale,omitempty"`
	Extensions  map[string]any  `json:"extensions,omitempty"`
	Extras      json.RawMessage `json:"extras,omitempty"`
}

type exportGLTFScene struct {
	Name   string          `json:"name,omitempty"`
	Nodes  []int           `json:"nodes,omitempty"`
	Extras json.RawMessage `json:"extras,omitempty"`
}

type exportGLTFRoot struct {
	Asset              exportGLTFAsset        `json:"asset"`
	ExtensionsUsed     []string               `json:"extensionsUsed,omitempty"`
	ExtensionsRequired []string               `json:"extensionsRequired,omitempty"`
	Scene              int                    `json:"scene"`
	Scenes             []exportGLTFScene      `json:"scenes"`
	Nodes              []exportGLTFNode       `json:"nodes,omitempty"`
	Cameras            []exportGLTFCamera     `json:"cameras,omitempty"`
	Meshes             []exportGLTFMesh       `json:"meshes,omitempty"`
	Skins              []exportGLTFSkin       `json:"skins,omitempty"`
	Materials          []exportGLTFMaterial   `json:"materials,omitempty"`
	Textures           []exportGLTFTexture    `json:"textures,omitempty"`
	Samplers           []exportGLTFSampler    `json:"samplers,omitempty"`
	Images             []exportGLTFImage      `json:"images,omitempty"`
	Animations         []exportGLTFAnimation  `json:"animations,omitempty"`
	Accessors          []exportGLTFAccessor   `json:"accessors,omitempty"`
	BufferViews        []exportGLTFBufferView `json:"bufferViews,omitempty"`
	Buffers            []exportGLTFBuffer     `json:"buffers,omitempty"`
	Extensions         map[string]any         `json:"extensions,omitempty"`
	Extras             json.RawMessage        `json:"extras,omitempty"`
}

type exportGeomKey struct {
	meshID    uint32
	morph     bool
	hasColor0 bool
	colorHash [32]byte
	hasSkin   bool
	jointsU16 bool
	skinHash  [32]byte
	// morphHash tells apart parts that share a MeshID but carry different morph targets, as code-built parts given targets by Drawable.SetMorphTargets can.
	morphHash [32]byte
	// customHash tells apart parts that share a MeshID but carry different render3d.Mesh.Custom attributes, as instances given their own values in code can.
	hasCustom  bool
	customHash [32]byte
	// extraUVHash does the same for render3d.Mesh.ExtraUVs.
	hasExtraUV  bool
	extraUVHash [32]byte
	// extraColorHash does the same for render3d.Mesh.ExtraColors.
	hasExtraColor  bool
	extraColorHash [32]byte
	// facesHash does the same for render3d.Mesh.Faces.
	hasFaces  bool
	facesHash [32]byte
	// anisotropyTangents marks geometry written with the tangents exportAnisotropyTangents derives, so a mesh shared with a part whose material is not anisotropic keeps its own accessors.
	anisotropyTangents bool
}

// lodSkinKey identifies the skin of a coarser LOD level by the skin it is a subset of and its joints, as fmt prints their indices.
type lodSkinKey struct {
	skin   *Skin
	joints string
	// name is the name of a copy of skin named by LODNode.SkinName, or "".
	name string
}

type pendingNodeSkin struct {
	nodeIdx int
	skin    *Skin
}

type exportGeomAccessors struct {
	attrs   map[string]int
	indices *int
	// targets holds the POSITION and NORMAL delta accessors of each morph target, nil without targets.
	targets []map[string]int
	// extras keep the mesh's Faces, nil without them.
	extras map[string]any
}

type exportSamplerKey struct {
	magFilter int
	minFilter int
	wrapS     int
	wrapT     int
}

type exportTexKey struct {
	imageIdx   int
	samplerIdx int
	basisU     bool
	webp       bool
}

type exportImgKey struct {
	mime string
	hash [32]byte
}

type glbExporter struct {
	built *Built
	opts  ExportOptions

	drawableByNode    map[*scene3d.Node]*Drawable
	pointCloudsByNode map[*scene3d.Node][]*PointCloudDrawable
	linesByNode       map[*scene3d.Node][]*LineDrawable

	bin         bytes.Buffer
	bufferViews []exportGLTFBufferView
	accessors   []exportGLTFAccessor
	samplers    []exportGLTFSampler
	images      []exportGLTFImage
	textures    []exportGLTFTexture
	materials   []exportGLTFMaterial
	meshes      []exportGLTFMesh
	skins       []exportGLTFSkin
	cameras     []exportGLTFCamera
	lights      []exportGLTFLight
	animations  []exportGLTFAnimation
	nodes       []exportGLTFNode
	rootNodes   []int
	// sceneRoots maps each node of ExportOptions.Scenes to the indices of the root nodes exported for it; it is nil without Scenes.
	sceneRoots  map[*scene3d.Node][]int
	extUsed     map[string]bool
	extRequired map[string]bool

	geomCache           map[exportGeomKey]exportGeomAccessors
	extraGeomCache      map[[32]byte]exportGeomAccessors
	exportedPointClouds map[*PointCloudDrawable]bool
	exportedLines       map[*LineDrawable]bool
	meshCache           map[string]int
	matCache            map[exportMaterialKey]int
	// matCopies are the materials written for each MaterialID, one for each object color its parts have, in the order they were written.
	matCopies    map[uint32][]exportMaterialCopy
	imgPtrCache  map[*Texture]int
	imgHashCache map[exportImgKey]int
	samplerCache map[exportSamplerKey]int
	texCache     map[exportTexKey]int
	skinCache    map[*Skin]int
	// lodSkins maps a drawable's skin and the joint subset of a coarser level (PartLOD.SkinJoints) to the skin written for that level.
	lodSkins     map[lodSkinKey]*Skin
	roughMRCache map[*Texture]*Texture
	// morphDeltaCache maps a morphDeltaHash sum of a morph delta accessor's content to the accessors written with that sum, in the order they were added.
	morphDeltaCache map[uint64][]int
	morphDeltaHash  maphash.Hash
	// geomAccessorCache maps a geomAccessorHash sum of a vertex attribute or index accessor's content to the accessors addGeometryAccessor wrote with that sum, in the order they were added.
	geomAccessorCache map[uint64][]int
	geomAccessorHash  maphash.Hash
	// materialNames holds the names given to exported materials so far.
	materialNames map[string]bool
	// variantsUsed reports whether an exported primitive has KHR_materials_variants mappings, so write lists Built.Variants.
	variantsUsed bool

	exportedSkins     []*Skin
	requiredJoints    map[*scene3d.Node]bool
	requiredNodes     map[*scene3d.Node]bool
	requiredAncestors map[*scene3d.Node]bool
	cameraNodes       map[*scene3d.Node]*Camera
	lightNodes        map[*scene3d.Node]*Light
	animatedNodes     map[*scene3d.Node]bool
	animatedNames     map[string]bool
	nodeIndex         map[*scene3d.Node]int
	cameraIndex       map[*Camera]int
	lightIndex        map[*Light]int
	pendingNodeSkins  []pendingNodeSkin
	// meshNodeOf maps the index of a node that keeps a split skinned drawable's transform to the index of the root node carrying its mesh, so a weights channel on it animates that mesh.
	meshNodeOf map[int]int
	// skinnedMeshRoots collects the identity root nodes holding skinned meshes split off or moved out of the hierarchy while one export root is visited.
	skinnedMeshRoots []int
	// lodSiblings maps the index of a node carrying a drawable's mesh in the hierarchy to the nodes of its coarser LOD levels (ExportOptions.LODs), which go right after it among its siblings, or with LODFormatMSFT in no scene.
	lodSiblings map[int][]int
	// lodGroups maps each node whose coarser levels have drawables below them to its group, and lodBelow each child of such a node that belongs below a level to that level (registerLODGroups).
	lodGroups map[*scene3d.Node]*lodGroup
	lodBelow  map[*scene3d.Node]int
	// lodLevels maps each node a coarser level is drawn at (LODNode.Node) to the level. exportLODNodes writes it beside level 0, so the traversal passes it by.
	lodLevels map[*scene3d.Node]lodLevelRef
	// skinnedMeshLODs maps the index of an identity root node carrying a skinned mesh split off or moved out of the hierarchy to the root nodes of its coarser LOD levels, so a visibility pointer track reaches them.
	skinnedMeshLODs map[int][]int
	// splitTransformNodes maps the source name of each glTF-sourced skinned node split into a mesh root and a transform node to the transform node's index, so a channel naming it targets the transform node.
	splitTransformNodes map[string]int
	// keepLayerTree, which only the deprecated EncodeGLB sets, exports every node reached from Built.Layers, with each layer node as a scene root, under the names layerTree records.
	keepLayerTree bool
	// layerTree holds, with keepLayerTree, the export name of each node reached from Built.Layers.
	layerTree map[*scene3d.Node]layerTreeName
	// instanceCache holds the EXT_mesh_gpu_instancing extension object written for each Instances, so a drawable's coarser LOD nodes share its accessors.
	instanceCache map[*Instances]map[string]any
	physics       *glbPhysicsExporter

	report ExportReport
}

func newGLBExporter(b *Built, opts ExportOptions) *glbExporter {
	drawableByNode := make(map[*scene3d.Node]*Drawable, len(b.Drawables))
	lodLevels := make(map[*scene3d.Node]lodLevelRef)
	for _, d := range b.Drawables {
		if d != nil && d.Node != nil && d.LODLevel() == 0 {
			drawableByNode[d.Node] = d
			d.syncLODNodes()
			for k := range d.LODNodes {
				if n := d.LODNodes[k].Node; n != nil {
					lodLevels[n] = lodLevelRef{drawable: d, level: k}
				}
			}
		}
	}
	pointCloudsByNode := make(map[*scene3d.Node][]*PointCloudDrawable, len(b.PointClouds))
	for _, pd := range b.PointClouds {
		if pd != nil && pd.Node != nil && len(pd.Cloud.Positions) > 0 {
			pointCloudsByNode[pd.Node] = append(pointCloudsByNode[pd.Node], pd)
		}
	}
	linesByNode := make(map[*scene3d.Node][]*LineDrawable, len(b.Lines))
	for _, ld := range b.Lines {
		if ld != nil && ld.Node != nil && len(ld.Mesh.Positions) > 0 {
			linesByNode[ld.Node] = append(linesByNode[ld.Node], ld)
		}
	}
	return &glbExporter{
		built:               b,
		opts:                opts,
		drawableByNode:      drawableByNode,
		lodLevels:           lodLevels,
		pointCloudsByNode:   pointCloudsByNode,
		linesByNode:         linesByNode,
		extUsed:             make(map[string]bool),
		extRequired:         make(map[string]bool),
		geomCache:           make(map[exportGeomKey]exportGeomAccessors),
		extraGeomCache:      make(map[[32]byte]exportGeomAccessors),
		exportedPointClouds: make(map[*PointCloudDrawable]bool),
		exportedLines:       make(map[*LineDrawable]bool),
		meshCache:           make(map[string]int),
		matCache:            make(map[exportMaterialKey]int),
		matCopies:           make(map[uint32][]exportMaterialCopy),
		materialNames:       make(map[string]bool),
		imgPtrCache:         make(map[*Texture]int),
		imgHashCache:        make(map[exportImgKey]int),
		samplerCache:        make(map[exportSamplerKey]int),
		texCache:            make(map[exportTexKey]int),
		skinCache:           make(map[*Skin]int),
		lodSkins:            make(map[lodSkinKey]*Skin),
		roughMRCache:        make(map[*Texture]*Texture),
		morphDeltaCache:     make(map[uint64][]int),
		geomAccessorCache:   make(map[uint64][]int),
		requiredJoints:      make(map[*scene3d.Node]bool),
		requiredNodes:       make(map[*scene3d.Node]bool),
		requiredAncestors:   make(map[*scene3d.Node]bool),
		cameraNodes:         make(map[*scene3d.Node]*Camera),
		lightNodes:          make(map[*scene3d.Node]*Light),
		animatedNodes:       make(map[*scene3d.Node]bool),
		animatedNames:       make(map[string]bool),
		splitTransformNodes: make(map[string]int),
		nodeIndex:           make(map[*scene3d.Node]int),
		cameraIndex:         make(map[*Camera]int),
		lightIndex:          make(map[*Light]int),
		meshNodeOf:          make(map[int]int),
		lodSiblings:         make(map[int][]int),
		skinnedMeshLODs:     make(map[int][]int),
		instanceCache:       make(map[*Instances]map[string]any),
	}
}

// export builds the GLB and writes it to w, resetting opts.Report first and filling it after a successful write.
func (e *glbExporter) export(w io.Writer) error {
	if e.opts.Report != nil {
		*e.opts.Report = ExportReport{}
	}
	if err := e.build(); err != nil {
		return err
	}
	for _, d := range e.built.Drawables {
		if d.LODLevel() > 0 && e.nodeIncluded(d.Node) && e.drawableByNode[d.Node] != d {
			e.addSkip("lod", d.Object, coarserLODSkip(d))
		}
	}
	if err := e.write(w); err != nil {
		return err
	}
	if e.opts.Report != nil {
		*e.opts.Report = e.report
	}
	return nil
}

func (e *glbExporter) build() error {
	if e.opts.Flatten && len(e.opts.Animations) > 0 {
		return errors.New("scenemodel: ExportOptions.Animations cannot be combined with Flatten, because animation channels hold local transforms")
	}
	if e.opts.Flatten && e.opts.KeepSkinnedInPlace {
		return errors.New("scenemodel: ExportOptions.KeepSkinnedInPlace cannot be combined with Flatten, which writes no hierarchy to keep a skinned node in")
	}
	switch e.opts.WeightFormat {
	case WeightFloat, WeightUnsignedByte, WeightUnsignedShort:
	default:
		return fmt.Errorf("scenemodel: unknown ExportOptions.WeightFormat %d", e.opts.WeightFormat)
	}
	switch e.opts.LODFormat {
	case LODFormatSiblings, LODFormatMSFT:
	default:
		return fmt.Errorf("scenemodel: unknown ExportOptions.LODFormat %d", e.opts.LODFormat)
	}
	if s := e.opts.LightIntensityScale; !isFinite(s) || s < 0 {
		return fmt.Errorf("scenemodel: ExportOptions.LightIntensityScale %v must be finite and non-negative", s)
	}
	if len(e.opts.Extras) > 0 && !json.Valid(e.opts.Extras) {
		return errors.New("scenemodel: ExportOptions.Extras: root extras are not valid JSON")
	}
	if len(e.opts.AssetExtras) > 0 && !json.Valid(e.opts.AssetExtras) {
		return errors.New("scenemodel: ExportOptions.AssetExtras: asset extras are not valid JSON")
	}
	roots, err := e.sceneExportRoots()
	if err != nil {
		return err
	}
	switch {
	case roots != nil:
	case e.keepLayerTree:
		roots = e.prepareLayerTree()
	default:
		roots = e.orderedExportRoots()
	}
	e.registerLODGroups(roots)
	roots, err = e.prepareRequiredNodes(roots)
	if err != nil {
		return err
	}
	if e.opts.Flatten {
		for _, r := range roots {
			start := len(e.rootNodes)
			if err := e.visitFlattened(r); err != nil {
				return err
			}
			e.recordRootSource(r, start)
		}
	} else {
		for _, r := range roots {
			start := len(e.rootNodes)
			e.skinnedMeshRoots = e.skinnedMeshRoots[:0]
			idx, ok, err := e.visitHierarchical(r, true)
			if err != nil {
				return err
			}
			if err := e.exportGLTFSkinRoots(r); err != nil {
				return err
			}
			if ok {
				e.rootNodes = append(e.rootNodes, idx)
				e.rootNodes = append(e.rootNodes, e.lodNodesInScene(e.lodSiblings[idx])...)
			}
			e.rootNodes = append(e.rootNodes, e.skinnedMeshRoots...)
			e.recordRootSource(r, start)
		}
	}

	if err := e.exportSkins(); err != nil {
		return err
	}
	if err := e.exportAnimations(); err != nil {
		return err
	}
	if err := e.exportPhysics(); err != nil {
		return err
	}
	if err := e.checkSceneSkins(); err != nil {
		return err
	}

	e.recordSkippedSceneObjects()
	e.align4()
	e.report.Nodes = len(e.nodes)
	e.report.Meshes = len(e.meshes)
	e.report.Materials = len(e.materials)
	e.report.Textures = len(e.textures)
	e.report.Skins = len(e.skins)
	e.report.Cameras = len(e.cameras)
	e.report.Lights = len(e.lights)
	e.report.Animations = len(e.animations)
	e.report.NodeIndex = e.nodeIndex
	e.report.MaterialIndex = make(map[uint32]int, len(e.matCopies))
	for id := range e.matCopies {
		e.report.MaterialIndex[id], _ = e.materialIndex(id)
	}
	e.report.CameraIndex = e.cameraIndex
	e.report.LightIndex = e.lightIndex
	return nil
}

func (e *glbExporter) write(w io.Writer) error {
	var extUsed []string
	if len(e.extUsed) > 0 {
		extUsed = slices.Sorted(maps.Keys(e.extUsed))
	}
	var extRequired []string
	if len(e.extRequired) > 0 {
		extRequired = slices.Sorted(maps.Keys(e.extRequired))
	}
	root := exportGLTFRoot{
		Asset: exportGLTFAsset{
			Version:   "2.0",
			Generator: cmp.Or(e.opts.Generator, defaultGLBGenerator),
			Copyright: e.opts.Copyright,
		},
		ExtensionsUsed:     extUsed,
		ExtensionsRequired: extRequired,
		Scene:              e.opts.DefaultScene,
		Scenes:             e.exportScenes(),
		Nodes:              e.nodes,
		Cameras:            e.cameras,
		Meshes:             e.meshes,
		Skins:              e.skins,
		Materials:          e.materials,
		Textures:           e.textures,
		Samplers:           e.samplers,
		Images:             e.images,
		Animations:         e.animations,
		Accessors:          e.accessors,
		BufferViews:        e.bufferViews,
	}
	if len(e.lights) > 0 {
		root.Extensions = withExtension(root.Extensions, extLightsPunctual, exportGLTFLights{Lights: e.lights})
	}
	if e.variantsUsed {
		variants := make([]exportGLTFVariant, len(e.built.Variants))
		for i, v := range e.built.Variants {
			variants[i] = exportGLTFVariant{Name: v.Name}
			if writesExtras(v.Extras) {
				variants[i].Extras = v.Extras
			}
		}
		root.Extensions = withExtension(root.Extensions, extMaterialsVariants, exportGLTFVariants{Variants: variants})
	}
	if e.physics != nil {
		if len(e.physics.shapes) > 0 {
			root.Extensions = withExtension(root.Extensions, gltf.ExtImplicitShapes, exportGLTFImplicitShapes{Shapes: e.physics.shapes})
		}
		if e.physics.hasRootData() {
			root.Extensions = withExtension(root.Extensions, gltf.ExtPhysicsRigidBodies, e.physics.rootExtension())
		}
	}
	if writesExtras(e.opts.AssetExtras) {
		root.Asset.Extras = e.opts.AssetExtras
	}
	if writesExtras(e.opts.Extras) {
		root.Extras = e.opts.Extras
	}
	if e.bin.Len() > 0 {
		root.Buffers = []exportGLTFBuffer{{ByteLength: e.bin.Len()}}
	}
	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return fmt.Errorf("scenemodel: encode GLB JSON: %w", err)
	}
	if e.opts.Meshopt == nil {
		if err := glb.Write(w, jsonBytes, e.bin.Bytes()); err != nil {
			return fmt.Errorf("scenemodel: write GLB: %w", err)
		}
		return nil
	}
	plain, err := glb.Encode(jsonBytes, e.bin.Bytes())
	if err != nil {
		return fmt.Errorf("scenemodel: write GLB: %w", err)
	}
	compressed, err := gltf.CompressGLB(plain, *e.opts.Meshopt)
	if err != nil {
		return fmt.Errorf("scenemodel: %w", err)
	}
	if n, err := w.Write(compressed); err != nil || n != len(compressed) {
		return fmt.Errorf("scenemodel: write GLB: %w", cmp.Or(err, io.ErrShortWrite))
	}
	return nil
}

// orderedExportRoots returns the top-level scene3d nodes belonging to Built in
// deterministic document order.
func (e *glbExporter) orderedExportRoots() []*scene3d.Node {
	if len(e.built.Layers) > 0 {
		layers := orderedMapNodes(e.built.Layers)
		var roots []*scene3d.Node
		for _, ln := range layers {
			if !e.nodeIncluded(ln) {
				continue
			}
			if !e.nodeHasGeometry(ln) && isIdentityTransform(ln.Local) {
				roots = append(roots, ln.Children()...)
			} else {
				roots = append(roots, ln)
			}
		}
		return roots
	}
	if len(e.built.Objects) > 0 {
		inObjects := make(map[*scene3d.Node]bool, len(e.built.Objects))
		for _, n := range e.built.Objects {
			if n != nil {
				inObjects[n] = true
			}
		}
		topObjects := make(map[string]*scene3d.Node)
		for id, n := range e.built.Objects {
			if n != nil && !hasAncestorIn(n, inObjects) {
				topObjects[id] = n
			}
		}
		return orderedMapNodes(topObjects)
	}
	inDrawables := make(map[*scene3d.Node]bool, len(e.built.Drawables)+len(e.built.PointClouds)+len(e.built.Lines))
	for _, d := range e.built.Drawables {
		if d != nil && d.Node != nil {
			inDrawables[d.Node] = true
		}
	}
	for _, pd := range e.built.PointClouds {
		if pd != nil && pd.Node != nil && len(pd.Cloud.Positions) > 0 {
			inDrawables[pd.Node] = true
		}
	}
	for _, ld := range e.built.Lines {
		if ld != nil && ld.Node != nil && len(ld.Mesh.Positions) > 0 {
			inDrawables[ld.Node] = true
		}
	}
	seen := make(map[*scene3d.Node]bool, len(inDrawables))
	var roots []*scene3d.Node
	addRoot := func(n *scene3d.Node) {
		if n != nil && !seen[n] && !hasAncestorIn(n, inDrawables) {
			seen[n] = true
			roots = append(roots, n)
		}
	}
	for _, d := range e.built.Drawables {
		if d != nil {
			addRoot(d.Node)
		}
	}
	for _, pd := range e.built.PointClouds {
		if pd != nil && len(pd.Cloud.Positions) > 0 {
			addRoot(pd.Node)
		}
	}
	for _, ld := range e.built.Lines {
		if ld != nil && len(ld.Mesh.Positions) > 0 {
			addRoot(ld.Node)
		}
	}
	return roots
}

func hasAncestorIn(n *scene3d.Node, set map[*scene3d.Node]bool) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if set[p] {
			return true
		}
	}
	return false
}

// orderedMapNodes recovers sibling document order for nodes stored in a map by
// walking their parent's Children() slice, falling back to sorted map key order
// for detached nodes so the output is always deterministic.
func orderedMapNodes(m map[string]*scene3d.Node) []*scene3d.Node {
	names := slices.Sorted(maps.Keys(m))
	inMap := make(map[*scene3d.Node]bool, len(m))
	for _, name := range names {
		if n := m[name]; n != nil {
			inMap[n] = true
		}
	}
	seen := make(map[*scene3d.Node]bool, len(m))
	out := make([]*scene3d.Node, 0, len(m))
	for _, name := range names {
		n := m[name]
		if n == nil || seen[n] {
			continue
		}
		if p := n.Parent(); p != nil {
			for _, c := range p.Children() {
				if inMap[c] && !seen[c] {
					seen[c] = true
					out = append(out, c)
				}
			}
		}
	}
	for _, name := range names {
		n := m[name]
		if n != nil && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// layerTreeName is the export name keepLayerTree gives a node: name, or, for an unnamed node inside object owner, "<owner>/node_<index>".
type layerTreeName struct {
	name  string
	owner string
}

// prepareLayerTree records the export name of every node reached from Built.Layers and returns the included layer nodes in document order as the export roots. A node is named after its Built.Objects ID (the first in sorted order), a layer node after its Built.Layers key, and any other node inside an object, or carrying a drawable of one, "<object ID>/<node name>"; nodes outside every object keep their own names.
func (e *glbExporter) prepareLayerTree() []*scene3d.Node {
	objectIDs := make(map[*scene3d.Node]string, len(e.built.Objects))
	for _, id := range slices.Sorted(maps.Keys(e.built.Objects)) {
		if n := e.built.Objects[id]; n != nil {
			if _, ok := objectIDs[n]; !ok {
				objectIDs[n] = id
			}
		}
	}
	layerNames := make(map[*scene3d.Node]string, len(e.built.Layers))
	for _, name := range slices.Sorted(maps.Keys(e.built.Layers)) {
		if n := e.built.Layers[name]; n != nil {
			if _, ok := layerNames[n]; !ok {
				layerNames[n] = name
			}
		}
	}
	e.layerTree = make(map[*scene3d.Node]layerTreeName)
	var walk func(n *scene3d.Node, layer bool, owner string)
	walk = func(n *scene3d.Node, layer bool, owner string) {
		if n == nil || !e.nodeIncluded(n) {
			return
		}
		if _, seen := e.layerTree[n]; seen {
			return
		}
		var entry layerTreeName
		if id, ok := objectIDs[n]; ok {
			entry.name, owner = id, id
		} else if layer {
			entry.name, owner = layerNames[n], ""
		} else {
			if owner == "" {
				if d := e.drawableByNode[n]; d != nil {
					owner = d.Object
				} else if pcs := e.pointCloudsByNode[n]; len(pcs) > 0 {
					owner = pcs[0].Object
				} else if lds := e.linesByNode[n]; len(lds) > 0 {
					owner = lds[0].Object
				}
			}
			switch {
			case owner == "":
				entry.name = n.Name
			case n.Name == "":
				entry.owner = owner
			default:
				entry.name = owner + "/" + n.Name
			}
		}
		e.layerTree[n] = entry
		for _, c := range n.Children() {
			walk(c, false, owner)
		}
	}
	var roots []*scene3d.Node
	for _, ln := range orderedMapNodes(e.built.Layers) {
		if e.nodeIncluded(ln) {
			walk(ln, true, "")
			roots = append(roots, ln)
		}
	}
	return roots
}

// exportNodeName returns the name n is written under as the next node: its layerTree name with keepLayerTree, otherwise its own name.
func (e *glbExporter) exportNodeName(n *scene3d.Node) string {
	entry, ok := e.layerTree[n]
	switch {
	case !ok:
		return n.Name
	case entry.owner != "":
		return fmt.Sprintf("%s/node_%d", entry.owner, len(e.nodes))
	}
	return entry.name
}

func (e *glbExporter) nodeIncluded(n *scene3d.Node) bool {
	if n == nil {
		return false
	}
	if e.opts.IncludeHidden {
		return true
	}
	if e.opts.NodeVisibility {
		return n.EffectiveEnabled()
	}
	return n.EffectiveVisible() && n.EffectiveEnabled()
}

// exportGLTFNodeVisibility is the KHR_node_visibility object of a node.
type exportGLTFNodeVisibility struct {
	Visible bool `json:"visible"`
}

// decorateNode adds to gn, the glTF node written for scene node n, the KHR_node_visibility marker ExportOptions.NodeVisibility asks for and, when named reports that gn keeps n's name, the extras ExportOptions.NodeExtras asks for. root reports that gn is a scene root, so no exported parent carries the visibility of n's ancestors.
func (e *glbExporter) decorateNode(gn *exportGLTFNode, n *scene3d.Node, root, named bool) error {
	if e.opts.NodeVisibility {
		hidden := !n.Visible || !n.Enabled
		if root {
			hidden = !n.EffectiveVisible() || !n.EffectiveEnabled()
		}
		if hidden {
			gn.Extensions = withExtension(gn.Extensions, gltf.ExtNodeVisibility, exportGLTFNodeVisibility{Visible: false})
			e.extUsed[gltf.ExtNodeVisibility] = true
		}
	}
	if !e.opts.NodeExtras || !named {
		return nil
	}
	v, ok := n.Attachment(ExtrasAttachmentKey)
	if !ok {
		return nil
	}
	raw, ok := v.(json.RawMessage)
	if !ok {
		return fmt.Errorf("scenemodel: node %q %s attachment is %T, not json.RawMessage", n.Name, ExtrasAttachmentKey, v)
	}
	if len(raw) == 0 {
		return nil
	}
	if !json.Valid(raw) {
		return fmt.Errorf("scenemodel: node %q %s attachment is not valid JSON", n.Name, ExtrasAttachmentKey)
	}
	if !writesExtras(raw) {
		return nil
	}
	gn.Extras = raw
	return nil
}

func drawableHasSkin(d *Drawable) bool {
	if d == nil || d.Skin == nil || len(d.Skin.Joints) == 0 {
		return false
	}
	for i := range d.Parts {
		if d.Parts[i].Skin != nil {
			return true
		}
	}
	return false
}

// prepareRequiredNodes collects the exported skins and marks the nodes that must be exported even when nothing under them draws: skin joints, the nodes of exported cameras and lights, and animated nodes. Each one's ancestors up to an export root are marked too, and a required node outside every root adds its topmost ancestor as a new root.
func (e *glbExporter) prepareRequiredNodes(roots []*scene3d.Node) ([]*scene3d.Node, error) {
	seenSkins := make(map[*Skin]bool)
	var collect func(n *scene3d.Node) error
	collect = func(n *scene3d.Node) error {
		if !e.nodeIncluded(n) {
			return nil
		}
		if d := e.drawableByNode[n]; drawableHasSkin(d) {
			if err := validateExportSkin(d); err != nil {
				return err
			}
			if !seenSkins[d.Skin] {
				seenSkins[d.Skin] = true
				e.exportedSkins = append(e.exportedSkins, d.Skin)
			}
		}
		for _, c := range n.Children() {
			if err := collect(c); err != nil {
				return err
			}
		}
		return nil
	}
	for _, r := range roots {
		if err := collect(r); err != nil {
			return nil, err
		}
	}
	for i, s := range e.opts.Skins {
		label := fmt.Sprintf("ExportOptions.Skins[%d]", i)
		if s == nil {
			return nil, fmt.Errorf("scenemodel: %s is nil", label)
		}
		if err := validateExportSkinJoints(s, label); err != nil {
			return nil, err
		}
		if !seenSkins[s] {
			seenSkins[s] = true
			e.exportedSkins = append(e.exportedSkins, s)
		}
	}
	var required []*scene3d.Node
	for _, s := range e.exportedSkins {
		for _, jn := range s.Joints {
			e.requiredJoints[jn] = true
			required = append(required, jn)
		}
	}
	if e.opts.Cameras {
		for _, c := range e.built.Cameras {
			if c == nil || !e.nodeIncluded(c.Node) || e.cameraNodes[c.Node] != nil {
				continue
			}
			e.cameraNodes[c.Node] = c
			e.requiredNodes[c.Node] = true
			required = append(required, c.Node)
		}
	}
	if e.opts.Lights {
		for _, l := range e.built.Lights {
			if l == nil || !punctualLightKind(l.Doc.Kind) || !e.nodeIncluded(l.Node) || e.lightNodes[l.Node] != nil {
				continue
			}
			e.lightNodes[l.Node] = l
			if !e.requiredNodes[l.Node] {
				e.requiredNodes[l.Node] = true
				required = append(required, l.Node)
			}
		}
	}
	for ai := range e.opts.Animations {
		for _, ch := range e.opts.Animations[ai].Channels {
			switch {
			case ch.Node != nil:
				e.animatedNodes[ch.Node] = true
			case ch.NodeName != "":
				if on := e.built.Objects[ch.NodeName]; on != nil {
					e.animatedNodes[on] = true
				}
				e.animatedNames[ch.NodeName] = true
			}
			// A node drawing a glTF-sourced skin is exported anyway, and a weights channel on it alone must not keep it out of gltfSkinOnRoot.
			if ch.Node != nil && e.nodeIncluded(ch.Node) && !e.requiredNodes[ch.Node] && (ch.Path != GLBPathWeights || !e.drawsGLTFSkin(ch.Node)) {
				e.requiredNodes[ch.Node] = true
				required = append(required, ch.Node)
			}
		}
		// A pointer naming a node keeps it as a channel on that node does, and a transform track splits a skinned node as a transform channel does, so it lands on the node keeping the transform, which glTF does not ignore. A weights or visibility track alone acts on the mesh, so it leaves a glTF-skinned node to gltfSkinOnRoot.
		for _, p := range e.opts.Animations[ai].Pointers {
			t := p.Target
			if t == nil || t.Node == nil {
				continue
			}
			if isNodeTransformPath(t.Path) {
				e.animatedNodes[t.Node] = true
			}
			if e.nodeIncluded(t.Node) && !e.requiredNodes[t.Node] && (t.Path != string(GLBPathWeights) && t.Path != nodeVisibilityPath || !e.drawsGLTFSkin(t.Node)) {
				e.requiredNodes[t.Node] = true
				required = append(required, t.Node)
			}
		}
	}
	if e.opts.Physics {
		e.preparePhysicsNodes(&required)
	}
	required = e.keepNodes(roots, required)
	if len(required) == 0 {
		return roots, nil
	}

	isLayerNode := make(map[*scene3d.Node]bool, len(e.built.Layers))
	for _, ln := range e.built.Layers {
		if ln != nil {
			isLayerNode[ln] = true
		}
	}
	rootSet := make(map[*scene3d.Node]bool, len(roots))
	rootAncestors := make(map[*scene3d.Node]bool)
	recordRoot := func(r *scene3d.Node) {
		rootSet[r] = true
		for p := r.Parent(); p != nil; p = p.Parent() {
			rootAncestors[p] = true
		}
	}
	for _, r := range roots {
		if r != nil {
			recordRoot(r)
		}
	}

	for _, jn := range required {
		path := []*scene3d.Node{jn}
		cur := jn
		for {
			if rootSet[cur] {
				for _, anc := range path[1:] {
					e.requiredAncestors[anc] = true
				}
				break
			}
			p := cur.Parent()
			if p == nil || rootAncestors[p] {
				addRoot := cur
				markEnd := len(path)
				if isLayerNode[cur] && !e.nodeHasGeometry(cur) && isIdentityTransform(cur.Local) && len(path) >= 2 {
					addRoot = path[len(path)-2]
					markEnd = len(path) - 1
				}
				if !rootSet[addRoot] {
					roots = append(roots, addRoot)
					recordRoot(addRoot)
				}
				for _, anc := range path[1:markEnd] {
					e.requiredAncestors[anc] = true
				}
				break
			}
			cur = p
			path = append(path, cur)
		}
	}
	return roots, nil
}

// keepNodes marks the nodes opts.KeepNodes selects under roots and, with opts.KeepSkeleton, the skeleton nodes of every exported skin as required, appending each newly marked node to required in document order.
func (e *glbExporter) keepNodes(roots, required []*scene3d.Node) []*scene3d.Node {
	// A node that draws is exported anyway, and marking it would change how a skinned one is laid out.
	keep := func(n *scene3d.Node) {
		if e.nodeHasGeometry(n) {
			return
		}
		if !e.requiredJoints[n] && !e.requiredNodes[n] {
			e.requiredNodes[n] = true
			required = append(required, n)
		}
	}
	walked := make(map[*scene3d.Node]bool)
	var walk func(n *scene3d.Node, pick func(*scene3d.Node) bool)
	walk = func(n *scene3d.Node, pick func(*scene3d.Node) bool) {
		if !e.nodeIncluded(n) || walked[n] {
			return
		}
		walked[n] = true
		if pick(n) {
			keep(n)
		}
		for _, c := range n.Children() {
			walk(c, pick)
		}
	}
	if e.opts.KeepNodes != nil {
		for _, r := range roots {
			walk(r, e.opts.KeepNodes)
		}
	}
	if !e.opts.KeepSkeleton || len(e.exportedSkins) == 0 {
		return required
	}
	// KeepNodes already decided on the nodes walked above, so the skeleton walk starts afresh and keeps every node it reaches.
	clear(walked)
	// A layer node, an export root's parent and every node above them hold more than one skeleton, or nodes outside Built, so a skeleton root among them falls back to each joint's subtree.
	notSkeleton := make(map[*scene3d.Node]bool)
	markUp := func(n *scene3d.Node) {
		for cur := n; cur != nil && !notSkeleton[cur]; cur = cur.Parent() {
			notSkeleton[cur] = true
		}
	}
	for _, ln := range e.built.Layers {
		markUp(ln)
	}
	for _, r := range roots {
		if r != nil {
			markUp(r.Parent())
		}
	}
	keepAll := func(*scene3d.Node) bool { return true }
	for _, s := range e.exportedSkins {
		if r := jointsCommonAncestor(s.Joints); r != nil && !notSkeleton[r] {
			walk(r, keepAll)
			continue
		}
		for _, jn := range s.Joints {
			walk(jn, keepAll)
		}
	}
	return required
}

// jointsCommonAncestor returns the nearest node that is an ancestor of, or one of, every joint in joints, or nil when they share none.
func jointsCommonAncestor(joints []*scene3d.Node) *scene3d.Node {
	if len(joints) == 0 {
		return nil
	}
	// chain lists the first joint and its ancestors, nearest first; the common ancestors of all joints are a suffix of it.
	var chain []*scene3d.Node
	for cur := joints[0]; cur != nil; cur = cur.Parent() {
		chain = append(chain, cur)
	}
	for _, jn := range joints[1:] {
		lineage := make(map[*scene3d.Node]bool)
		for cur := jn; cur != nil; cur = cur.Parent() {
			lineage[cur] = true
		}
		i := slices.IndexFunc(chain, func(n *scene3d.Node) bool { return lineage[n] })
		if i < 0 {
			return nil
		}
		chain = chain[i:]
	}
	return chain[0]
}

// validateExportSkinJoints reports why s, which label locates in errors, cannot be written as a glTF skin: no joints, a joint without a node, or an inverse bind matrix that is not finite.
func validateExportSkinJoints(s *Skin, label string) error {
	if len(s.Joints) == 0 {
		return fmt.Errorf("scenemodel: %s skin %q has no joints", label, s.Name)
	}
	for i, jn := range s.Joints {
		if jn == nil {
			return fmt.Errorf("scenemodel: %s skin %q joint %d has no node", label, s.Name, i)
		}
	}
	limit := min(len(s.InverseBind), len(s.Joints))
	for i := range limit {
		for k, v := range s.InverseBind[i] {
			if !isFinite(v) {
				return fmt.Errorf("scenemodel: %s skin %q inverseBindMatrices[%d][%d] is not finite", label, s.Name, i, k)
			}
		}
	}
	return nil
}

func validateExportSkin(d *Drawable) error {
	s := d.Skin
	if err := validateExportSkinJoints(s, fmt.Sprintf("object %q", d.Object)); err != nil {
		return err
	}
	for pi := range d.Parts {
		p := &d.Parts[pi]
		if p.Skin == nil {
			continue
		}
		if err := checkPartSkin(s, p); err != nil {
			return fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
		}
		for vi, js := range p.Skin.Joints {
			w := p.Skin.Weights[vi]
			ws := [4]float32{w.X, w.Y, w.Z, w.W}
			for k := range 4 {
				if !isFinite(ws[k]) || ws[k] < 0 {
					return fmt.Errorf("scenemodel: object %q part %d vertex %d weight[%d] = %v must be finite and non-negative", d.Object, pi, vi, k, ws[k])
				}
				if int(js[k]) >= len(s.Joints) {
					return fmt.Errorf("scenemodel: object %q part %d vertex %d joint %d is past skin %q's %d joints", d.Object, pi, vi, js[k], s.Name, len(s.Joints))
				}
			}
		}
	}
	return nil
}

func (e *glbExporter) exportSkins() error {
	if len(e.exportedSkins) == 0 {
		return nil
	}
	for _, s := range e.exportedSkins {
		jointIndices := make([]int, len(s.Joints))
		for i, jn := range s.Joints {
			idx, ok := e.nodeIndex[jn]
			if !ok {
				return fmt.Errorf("scenemodel: skin %q joint %d (%q) was not exported", s.Name, i, jn.Name)
			}
			jointIndices[i] = idx
		}

		ibmBuf := make([]byte, len(s.Joints)*64)
		for i := range s.Joints {
			mat := math3d.Mat4Identity()
			if i < len(s.InverseBind) {
				mat = s.InverseBind[i]
			}
			off := i * 64
			for k := range 16 {
				binary.LittleEndian.PutUint32(ibmBuf[off+k*4:], math.Float32bits(cleanFloat32(mat[k])))
			}
		}
		// Per glTF 2.0 spec, bufferViews for inverseBindMatrices must omit target.
		ibmBV := e.addBufferView(ibmBuf, 0)
		ibmAcc := e.addAccessor(exportGLTFAccessor{
			BufferView:    ibmBV,
			ComponentType: int(gltf.ComponentFloat),
			Count:         len(s.Joints),
			Type:          string(gltf.AccessorMat4),
		})

		gs := exportGLTFSkin{
			Name:                s.Name,
			InverseBindMatrices: &ibmAcc,
			Joints:              jointIndices,
		}
		if skelIdx, ok := e.skeletonRootIndex(s); ok {
			gs.Skeleton = &skelIdx
		}
		if e.opts.ResourceExtras && writesExtras(s.Extras) {
			var err error
			if gs.Extras, err = exportExtras(fmt.Sprintf("skin %q", s.Name), s.Extras, nil); err != nil {
				return err
			}
		}
		skinIdx := len(e.skins)
		e.skins = append(e.skins, gs)
		e.skinCache[s] = skinIdx
	}

	for _, ps := range e.pendingNodeSkins {
		skinIdx, ok := e.skinCache[ps.skin]
		if !ok {
			return fmt.Errorf("scenemodel: missing exported skin %q", ps.skin.Name)
		}
		e.nodes[ps.nodeIdx].Skin = &skinIdx
	}
	return nil
}

func (e *glbExporter) skeletonRootIndex(s *Skin) (int, bool) {
	if len(s.Joints) == 0 {
		return -1, false
	}
	if e.opts.Flatten {
		if len(s.Joints) == 1 {
			idx, ok := e.nodeIndex[s.Joints[0]]
			return idx, ok
		}
		return -1, false
	}
	var chain []*scene3d.Node
	for cur := s.Joints[0]; cur != nil; cur = cur.Parent() {
		if _, ok := e.nodeIndex[cur]; ok {
			chain = append(chain, cur)
		}
	}
	if len(chain) == 0 {
		return -1, false
	}
	for _, jn := range s.Joints[1:] {
		anc := make(map[*scene3d.Node]bool)
		for cur := jn; cur != nil; cur = cur.Parent() {
			if _, ok := e.nodeIndex[cur]; ok {
				anc[cur] = true
			}
		}
		filtered := chain[:0]
		for _, n := range chain {
			if anc[n] {
				filtered = append(filtered, n)
			}
		}
		chain = filtered
		if len(chain) == 0 {
			return -1, false
		}
	}
	idx, ok := e.nodeIndex[chain[0]]
	return idx, ok
}

// exportAnimations writes opts.Animations after every node has its index: each clip's camera node as an extra root, then one glTF animation per clip with one sampler per channel and pointer, which takes the track's interpolation and shares the time input of every track of the clip with equal key times.
func (e *glbExporter) exportAnimations() error {
	if len(e.opts.Animations) == 0 {
		return nil
	}
	byName := e.channelNameIndex()
	cameraNodes := make(map[string]int)
	for ai := range e.opts.Animations {
		anim := &e.opts.Animations[ai]
		e.report.Skipped = append(e.report.Skipped, anim.Skipped...)
		if anim.CameraNode != nil {
			if err := e.exportAnimationCameraNode(ai, anim.CameraNode, cameraNodes); err != nil {
				return err
			}
		}
		extras, err := glbAnimationExtras(ai, anim)
		if err != nil {
			return err
		}
		if len(anim.Channels) == 0 && len(anim.Pointers) == 0 {
			e.skipAnimationEvents(anim)
			continue
		}
		if err := validateGLBAnimationTimes(ai, anim); err != nil {
			return err
		}

		type channelKey struct {
			node int
			path GLBPath
		}
		seen := make(map[channelKey]bool, len(anim.Channels))
		var ga exportGLTFAnimation
		var channels []*GLBChannel
		for ci := range anim.Channels {
			ch := &anim.Channels[ci]
			target := -1
			switch {
			case ch.Node != nil:
				idx, ok := e.nodeIndex[ch.Node]
				if !ok {
					why := "a hidden or disabled node"
					if ref, level := e.lodLevels[ch.Node]; level {
						why = fmt.Sprintf("LOD level %d of %q, which is not exported", ref.level, ref.drawable.Node.Name)
					}
					e.addSkip("animation_channel", ch.Node.Name, fmt.Sprintf("animation %q %s channel targets %s", anim.Name, ch.Path, why))
					continue
				}
				target = idx
			case ch.NodeName != "":
				if idx, ok := cameraNodes[ch.NodeName]; ok {
					target = idx
				} else if idx, ok := byName[ch.NodeName]; ok {
					target = idx
				} else {
					return fmt.Errorf("scenemodel: animation %d (%q) channel %d targets unknown node %q", ai, anim.Name, ci, ch.NodeName)
				}
			default:
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d has no target node", ai, anim.Name, ci)
			}
			if ch.Path == GLBPathWeights {
				if mi, ok := e.meshNodeOf[target]; ok {
					target = mi
				}
				count := e.nodeMorphTargetCount(target)
				if count == 0 {
					e.addSkip("animation_channel", e.nodes[target].Name, fmt.Sprintf("animation %q weights channel targets a node without exported morph targets", anim.Name))
					continue
				}
				if len(ch.Weights) > 0 && len(ch.Weights[0]) != count {
					return fmt.Errorf("scenemodel: animation %d (%q) channel %d has %d weights per key for %d morph targets", ai, anim.Name, ci, len(ch.Weights[0]), count)
				}
			}
			key := channelKey{node: target, path: ch.Path}
			if seen[key] {
				return fmt.Errorf("scenemodel: animation %d (%q) has duplicate channel for node %d path %q", ai, anim.Name, target, ch.Path)
			}
			seen[key] = true
			if err := validateGLBChannel(ai, anim, ci, ch); err != nil {
				return err
			}
			ga.Channels = append(ga.Channels, exportGLTFAnimChannel{
				Sampler: len(channels),
				Target:  exportGLTFAnimTarget{Node: &target, Path: string(ch.Path)},
			})
			channels = append(channels, ch)
		}
		pointers, err := e.animationPointers(ai, anim)
		if err != nil {
			return err
		}
		if len(channels) == 0 && len(pointers) == 0 {
			e.skipAnimationEvents(anim)
			continue
		}

		// Tracks with equal key times share one input accessor, written before the first output that uses it, so a clip whose tracks all use its Times writes one input ahead of every output.
		inputs := make(map[string]int)
		inputFor := func(times []float32) int {
			key := make([]byte, 0, 4*len(times))
			for _, ts := range times {
				key = binary.LittleEndian.AppendUint32(key, math.Float32bits(cleanFloat32(ts)))
			}
			if idx, ok := inputs[string(key)]; ok {
				return idx
			}
			idx := e.addFloatAccessor(times, len(times), gltf.AccessorScalar, []float32{times[0]}, []float32{times[len(times)-1]})
			inputs[string(key)] = idx
			return idx
		}
		ga.Name = anim.Name
		ga.Extras = extras
		for _, ch := range channels {
			times := glbKeyTimes(anim, ch.Times)
			perKey := glbValuesPerKey(ch.Interpolation)
			var vals []float32
			typ := gltf.AccessorVec3
			count := perKey * len(times)
			switch ch.Path {
			case GLBPathWeights:
				typ = gltf.AccessorScalar
				count *= len(ch.Weights[0])
				vals = slices.Concat(ch.Weights...)
			case GLBPathTranslation:
				vals = flattenVec3s(ch.Translations)
			case GLBPathScale:
				vals = flattenVec3s(ch.Scales)
			case GLBPathRotation:
				typ = gltf.AccessorVec4
				vals = make([]float32, 0, 4*len(ch.Rotations))
				for k, q := range ch.Rotations {
					// A CUBICSPLINE key's tangents are not rotations and keep their length.
					if perKey == 1 || k%perKey == 1 {
						q = unitQuatPreserveSign(q)
					}
					vals = append(vals, q.X, q.Y, q.Z, q.W)
				}
			}
			input := inputFor(times)
			ga.Samplers = append(ga.Samplers, exportGLTFAnimSampler{
				Input:         input,
				Interpolation: glbSamplerInterpolation(ch.Interpolation),
				Output:        e.addFloatAccessor(vals, count, typ, nil, nil),
			})
		}
		for _, p := range pointers {
			times := glbKeyTimes(anim, p.Times)
			keys := glbValuesPerKey(p.Interpolation) * len(times)
			stride := len(p.Values) / keys
			ga.Channels = append(ga.Channels, exportGLTFAnimChannel{
				Sampler: len(ga.Samplers),
				Target: exportGLTFAnimTarget{
					Path:       string(gltf.PathPointer),
					Extensions: map[string]any{gltf.ExtAnimationPointer: exportGLTFAnimPointer{Pointer: p.Pointer}},
				},
			})
			input := inputFor(times)
			var output int
			if gltf.IsNodeVisibilityPointer(p.Pointer) {
				// KHR_animation_pointer stores a bool as an unsigned byte, 0 for false and 1 here for true.
				output = e.addBoolAccessor(p.Values)
			} else {
				vals := make([]float32, len(p.Values))
				for i, v := range p.Values {
					vals[i] = cleanFloat32(v)
				}
				typ, count := gltf.AccessorScalar, len(vals)
				if !isWeightsPointer(p.Pointer) {
					typ, count = pointerAccessorTypes[stride], keys
				}
				output = e.addFloatAccessor(vals, count, typ, nil, nil)
			}
			ga.Samplers = append(ga.Samplers, exportGLTFAnimSampler{
				Input:         input,
				Interpolation: glbSamplerInterpolation(p.Interpolation),
				Output:        output,
			})
			e.extUsed[gltf.ExtAnimationPointer] = true
		}
		e.animations = append(e.animations, ga)
	}
	return nil
}

// pointerAccessorTypes maps a pointer track's components per key to its output accessor type.
var pointerAccessorTypes = [5]gltf.AccessorType{1: gltf.AccessorScalar, 2: gltf.AccessorVec2, 3: gltf.AccessorVec3, 4: gltf.AccessorVec4}

// isWeightsPointer reports whether pointer names a morph weights array, which KHR_animation_pointer keys as a SCALAR output holding the whole array per key, so it may have any number of values per key.
func isWeightsPointer(pointer string) bool {
	return strings.HasSuffix(pointer, "/weights")
}

// animationPointers validates anim's pointer tracks and returns those whose target the GLB holds: a node, material, camera or KHR_lights_punctual light index below the number written, or a GLBPointerTarget object it wrote, returned as a copy holding the resolved Pointer. Any other target is recorded as "animation_channel".
func (e *glbExporter) animationPointers(ai int, anim *GLBAnimation) ([]*GLBPointerChannel, error) {
	var out []*GLBPointerChannel
	seen := make(map[string]bool, len(anim.Pointers))
	mirrored := false
	for pi := range anim.Pointers {
		p := &anim.Pointers[pi]
		// pointer is empty for a Target the GLB does not hold, which target then names.
		pointer, label, weightsPath, target := p.Pointer, p.Pointer, p.Pointer, ""
		if p.Target != nil {
			if p.Pointer != "" {
				return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %d sets both Pointer and Target", ai, anim.Name, pi)
			}
			var err error
			if pointer, target, err = e.resolvePointerTarget(p.Target); err != nil {
				return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %d: %w", ai, anim.Name, pi, err)
			}
			label, weightsPath = cmp.Or(pointer, target+" "+p.Target.Path), "/"+p.Target.Path
		} else if err := validateExportPointer(p.Pointer); err != nil {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %d: %w", ai, anim.Name, pi, err)
		}
		if pointer != "" {
			if seen[pointer] {
				return nil, fmt.Errorf("scenemodel: animation %d (%q) has duplicate pointer %q", ai, anim.Name, pointer)
			}
			seen[pointer] = true
		}
		times := glbKeyTimes(anim, p.Times)
		if err := validateGLBTrackKeys(p.Times, times, p.Interpolation); err != nil {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %q %w", ai, anim.Name, label, err)
		}
		perKey := glbValuesPerKey(p.Interpolation)
		stride := 0
		if keys := perKey * len(times); keys > 0 && len(p.Values)%keys == 0 {
			stride = len(p.Values) / keys
		}
		if stride < 1 || stride > 4 && !isWeightsPointer(weightsPath) {
			want := "one to four per time (any number for weights)"
			if perKey > 1 {
				want += ", each as an in-tangent, value and out-tangent with CUBICSPLINE"
			}
			return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %q has %d values for %d times, want %s", ai, anim.Name, label, len(p.Values), len(times), want)
		}
		for k, v := range p.Values {
			if !isFinite(v) {
				return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %q value %d is not finite", ai, anim.Name, label, k)
			}
		}
		// KHR_animation_pointer keys a bool such as KHR_node_visibility's visible with STEP. A LINEAR track is written as STEP with the same keys, so it shows and hides the node when gltf.PointerChannel.Sample and anim3d do: they step a visibility track between keys whatever its interpolation. They step a CUBICSPLINE one from another tool through its key values too, but the extension forbids that sampler, so a caller asking for one gets an error rather than a track without its tangents.
		visibility := gltf.IsNodeVisibilityPointer(pointer) || p.Target != nil && p.Target.Node != nil && p.Target.Path == nodeVisibilityPath
		if visibility && p.Interpolation == gltf.InterpolationCubicSpline {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %q animates a KHR_node_visibility bool, which needs STEP or LINEAR, not CUBICSPLINE", ai, anim.Name, label)
		}
		if visibility && stride != 1 {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) pointer %q has %d values for %d times, want one value per key for a KHR_node_visibility bool", ai, anim.Name, label, len(p.Values), len(times))
		}
		if pointer == "" {
			e.addSkip("animation_channel", target, fmt.Sprintf("animation %q pointer %s targets an object the GLB does not hold", anim.Name, p.Target.Path))
			continue
		}
		collection, rest, _ := strings.Cut(pointer[1:], "/")
		if lights, ok := strings.CutPrefix(rest, extLightsPunctual+"/lights/"); ok && collection == "extensions" {
			collection, rest = extLightsPunctual, lights
		}
		index, _, _ := strings.Cut(rest, "/")
		count := map[string]int{"nodes": len(e.nodes), "materials": len(e.materials), "cameras": len(e.cameras), extLightsPunctual: len(e.lights)}[collection]
		if i, err := strconv.Atoi(index); err != nil || i < 0 || i >= count || strconv.Itoa(i) != index {
			e.addSkip("animation_channel", pointer, fmt.Sprintf("animation %q pointer targets nothing in the exported GLB", anim.Name))
			continue
		}
		if visibility && p.Interpolation != gltf.InterpolationStep {
			stepped := *p
			stepped.Interpolation = gltf.InterpolationStep
			p = &stepped
		}
		var mirrors []int
		if t := p.Target; t != nil {
			if t.Node != nil && t.Path == nodeVisibilityPath {
				mirrors = e.geometryNodesOutside(t.Node)
			}
			resolved := *p
			resolved.Pointer, resolved.Target = pointer, nil
			p = &resolved
		}
		if t := anim.Pointers[pi].Target; t != nil && t.MaterialID != nil {
			out = append(out, e.materialPointers(p, *t.MaterialID, t.Path)...)
			continue
		}
		out = append(out, p)
		// The track is repeated, as the pointer strings it would take, on every node outside the target's subtree that draws its geometry or a descendant's, which KHR_node_visibility would otherwise leave visible.
		for _, mi := range mirrors {
			mirror := *p
			mirror.Pointer = "/nodes/" + strconv.Itoa(mi) + "/" + nodeVisibilityPath
			out = append(out, &mirror)
			mirrored = true
		}
	}
	if !mirrored {
		return out, nil
	}
	return combineVisibilityPointers(anim, out), nil
}

// nodeVisibilityPath is the GLBPointerTarget Path of a node's KHR_node_visibility visible property.
const nodeVisibilityPath = "extensions/" + gltf.ExtNodeVisibility + "/visible"

// geometryNodesOutside returns the exported nodes outside the subtree of n's exported node that carry the geometry of n or of a node under it, in n's subtree order: a glTF-skinned mesh gltfSkinOnRoot moved to a scene root, the root node holding a split skinned mesh, the nodes of the coarser LOD levels of such a mesh, and the coarser LOD level nodes of n's own mesh. A node below n stands for its own MSFT_lod alternates, which replace it in place. As decorateNode does for static visibility, with ExportOptions.NodeVisibility it leaves out the geometry of every node that one other than n hides or disables, since those root nodes are written hidden and a visibility track on them would show them.
func (e *glbExporter) geometryNodesOutside(n *scene3d.Node) []int {
	if e.opts.NodeVisibility {
		for a := n.Parent(); a != nil; a = a.Parent() {
			if !a.Visible || !a.Enabled {
				return nil
			}
		}
	}
	inside := map[int]bool{}
	var markInside func(int)
	markInside = func(i int) {
		inside[i] = true
		for _, c := range e.nodes[i].Children {
			markInside(c)
			for _, l := range e.lodSiblings[c] {
				markInside(l)
			}
		}
	}
	markInside(e.nodeIndex[n])
	var out []int
	add := func(idxs ...int) {
		for _, i := range idxs {
			if !inside[i] {
				markInside(i)
				out = append(out, i)
			}
		}
	}
	var visit func(d *scene3d.Node)
	visit = func(d *scene3d.Node) {
		if d != n && e.opts.NodeVisibility && (!d.Visible || !d.Enabled) {
			return
		}
		if idx, ok := e.nodeIndex[d]; ok {
			meshIdx := idx
			add(idx)
			if mi, split := e.meshNodeOf[idx]; split {
				add(mi)
				meshIdx = mi
			}
			add(e.skinnedMeshLODs[meshIdx]...)
			add(e.lodSiblings[idx]...)
		}
		for _, c := range d.Children() {
			visit(c)
		}
	}
	visit(n)
	return out
}

// combineVisibilityPointers replaces the tracks of out writing the same pointer, which happens only when geometryNodesOutside copies a visibility track onto a node that another target's copy or the node's own visibility track also animates, with one track at the first one's place that is visible only while every one of them is, as KHR_node_visibility shows a node only while it and all its ancestors are visible. The combined track is keyed at every key time of the tracks it replaces, which animationPointers has made STEP with one value per key.
func combineVisibilityPointers(anim *GLBAnimation, out []*GLBPointerChannel) []*GLBPointerChannel {
	byPointer := make(map[string][]*GLBPointerChannel, len(out))
	for _, p := range out {
		byPointer[p.Pointer] = append(byPointer[p.Pointer], p)
	}
	if len(byPointer) == len(out) {
		return out
	}
	combined := make([]*GLBPointerChannel, 0, len(byPointer))
	for _, p := range out {
		tracks := byPointer[p.Pointer]
		switch {
		case len(tracks) == 1:
			combined = append(combined, p)
		case tracks[0] == p:
			var times []float32
			for _, tr := range tracks {
				times = append(times, glbKeyTimes(anim, tr.Times)...)
			}
			slices.Sort(times)
			times = slices.Compact(times)
			values := make([]float32, len(times))
			for k, at := range times {
				values[k] = 1
				for _, tr := range tracks {
					own := glbKeyTimes(anim, tr.Times)
					// A STEP track holds a key's value until the next key, and its first value before it.
					i, _ := slices.BinarySearch(own, at)
					if i == len(own) || own[i] != at {
						i = max(i-1, 0)
					}
					if tr.Values[i] == 0 {
						values[k] = 0
					}
				}
			}
			combined = append(combined, &GLBPointerChannel{Pointer: p.Pointer, Values: values, Times: times, Interpolation: gltf.InterpolationStep})
		}
	}
	return combined
}

// resolvePointerTarget returns the JSON pointer t names in the GLB being written, or "" when the GLB does not hold its object, and the object's name for ExportReport.Skipped.
func (e *glbExporter) resolvePointerTarget(t *GLBPointerTarget) (pointer, name string, err error) {
	set := 0
	for _, isSet := range []bool{t.Node != nil, t.MaterialID != nil, t.Camera != nil, t.Light != nil} {
		if isSet {
			set++
		}
	}
	if set != 1 {
		return "", "", errors.New("target must name exactly one of Node, MaterialID, Camera and Light")
	}
	if t.Path == "" || strings.HasPrefix(t.Path, "/") {
		return "", "", fmt.Errorf("target Path %q must name the property after the object's index, such as emissiveFactor", t.Path)
	}
	if err := validateExportPointer("/_/0/" + t.Path); err != nil {
		return "", "", fmt.Errorf("target Path %q has an invalid ~ escape", t.Path)
	}
	var prefix string
	idx, ok := -1, false
	switch {
	case t.Node != nil:
		name, prefix = t.Node.Name, "/nodes/"
		if idx, ok = e.nodeIndex[t.Node]; ok && t.Path == string(GLBPathWeights) {
			if mi, split := e.meshNodeOf[idx]; split {
				idx = mi
			}
		}
	case t.MaterialID != nil:
		name, prefix = fmt.Sprintf("material_%d", *t.MaterialID), "/materials/"
		idx, ok = e.materialIndex(*t.MaterialID)
	case t.Camera != nil:
		name, prefix = pointerTargetName(t.Camera.Node, t.Camera.Object), "/cameras/"
		idx, ok = e.cameraIndex[t.Camera]
	default:
		name, prefix = pointerTargetName(t.Light.Node, t.Light.Object), "/extensions/"+extLightsPunctual+"/lights/"
		idx, ok = e.lightIndex[t.Light]
	}
	if !ok {
		return "", name, nil
	}
	return prefix + strconv.Itoa(idx) + "/" + t.Path, name, nil
}

// pointerTargetName names a camera or light in ExportReport.Skipped by its node, else its object.
func pointerTargetName(n *scene3d.Node, object string) string {
	if n != nil && n.Name != "" {
		return n.Name
	}
	return object
}

// validateExportPointer checks that pointer is a JSON pointer below the document root naming a property inside an item, with only the ~0 and ~1 escapes gltf.Load accepts.
func validateExportPointer(pointer string) error {
	if !strings.HasPrefix(pointer, "/") || strings.Count(pointer, "/") < 3 {
		return fmt.Errorf("pointer %q must start with / and name a property inside an item, such as /materials/0/emissiveFactor", pointer)
	}
	for j := 0; j < len(pointer); j++ {
		if pointer[j] == '~' && (j+1 == len(pointer) || (pointer[j+1] != '0' && pointer[j+1] != '1')) {
			return fmt.Errorf("pointer %q has an invalid ~ escape", pointer)
		}
	}
	return nil
}

// skipAnimationEvents records anim's events as "animation_events" when anim writes no glTF animation to carry them.
func (e *glbExporter) skipAnimationEvents(anim *GLBAnimation) {
	if len(anim.Events) > 0 {
		e.addSkip("animation_events", anim.Name, fmt.Sprintf("animation %q has %d events but no exported channels to carry them", anim.Name, len(anim.Events)))
	}
}

// channelNameIndex maps the names an animation channel's NodeName may use to exported node indices: Built.Objects IDs first, in sorted order, then the source names of split glTF-sourced skinned nodes, which resolve to their transform nodes, then each exported node's name, the first in document order winning.
func (e *glbExporter) channelNameIndex() map[string]int {
	byName := make(map[string]int, len(e.nodes))
	for _, id := range slices.Sorted(maps.Keys(e.built.Objects)) {
		if idx, ok := e.nodeIndex[e.built.Objects[id]]; ok {
			byName[id] = idx
		}
	}
	for _, name := range slices.Sorted(maps.Keys(e.splitTransformNodes)) {
		if _, ok := byName[name]; !ok {
			byName[name] = e.splitTransformNodes[name]
		}
	}
	for i, n := range e.nodes {
		if _, ok := byName[n.Name]; n.Name != "" && !ok {
			byName[n.Name] = i
		}
	}
	return byName
}

// nodeMorphTargetCount returns the number of morph targets of the mesh on exported node idx, 0 when it has no mesh or targets.
func (e *glbExporter) nodeMorphTargetCount(idx int) int {
	if m := e.nodes[idx].Mesh; m != nil {
		return len(e.meshes[*m].Weights)
	}
	return 0
}

// exportAnimationCameraNode writes cn once per name (default "cutscene_camera") as an extra root node carrying a glTF camera, recording its index in byName.
func (e *glbExporter) exportAnimationCameraNode(ai int, cn *GLBCameraNode, byName map[string]int) error {
	name := cn.Name
	if name == "" {
		name = "cutscene_camera"
	}
	if _, ok := byName[name]; ok {
		return nil
	}
	gn, err := makeGLTFNode(name, math3d.Transform{Pos: cn.Translation, Rot: cn.Rotation, Scale: math3d.Vec3One()})
	if err != nil {
		return fmt.Errorf("%w (animation %d camera)", err, ai)
	}
	gc, err := projectionCameraToGLTF(name, cn.Projection)
	if err != nil {
		return fmt.Errorf("scenemodel: animation %d camera %q: %w", ai, name, err)
	}
	camIdx := len(e.cameras)
	e.cameras = append(e.cameras, gc)
	gn.Camera = &camIdx
	idx := len(e.nodes)
	e.nodes = append(e.nodes, gn)
	e.rootNodes = append(e.rootNodes, idx)
	byName[name] = idx
	return nil
}

func flattenVec3s(vs []math3d.Vec3) []float32 {
	out := make([]float32, 0, 3*len(vs))
	for _, v := range vs {
		out = append(out, v.X, v.Y, v.Z)
	}
	return out
}

// addFloatAccessor writes vals as little-endian floats in a bufferView without a target, as animation data requires, and returns a FLOAT accessor of count elements of type typ.
func (e *glbExporter) addFloatAccessor(vals []float32, count int, typ gltf.AccessorType, minV, maxV []float32) int {
	buf := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(cleanFloat32(v)))
	}
	return e.addAccessor(exportGLTFAccessor{
		BufferView:    e.addBufferView(buf, 0),
		ComponentType: int(gltf.ComponentFloat),
		Count:         count,
		Type:          string(typ),
		Min:           minV,
		Max:           maxV,
	})
}

// addBoolAccessor writes vals as an unsigned byte SCALAR accessor holding 0 for each zero value and 1 for any other, the encoding KHR_animation_pointer gives a bool property's output.
func (e *glbExporter) addBoolAccessor(vals []float32) int {
	buf := make([]byte, len(vals))
	for i, v := range vals {
		if v != 0 {
			buf[i] = 1
		}
	}
	return e.addAccessor(exportGLTFAccessor{
		BufferView:    e.addBufferView(buf, 0),
		ComponentType: int(gltf.ComponentUnsignedByte),
		Count:         len(vals),
		Type:          string(gltf.AccessorScalar),
	})
}

func (e *glbExporter) subtreeHasDrawable(n *scene3d.Node) bool {
	if _, level := e.lodLevels[n]; level || !e.nodeIncluded(n) {
		return false
	}
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 && !e.gltfSkinOnRoot(n) {
		return true
	}
	if len(e.pointCloudsByNode[n]) > 0 || len(e.linesByNode[n]) > 0 {
		return true
	}
	for _, c := range n.Children() {
		if e.subtreeHasDrawable(c) {
			return true
		}
	}
	return false
}

// nodeAnimated reports that an animation channel of opts.Animations targets n, by node, by Built.Objects ID or by name, or that a pointer track's Target animates n's translation, rotation or scale.
func (e *glbExporter) nodeAnimated(n *scene3d.Node) bool {
	return e.animatedNodes[n] || e.animatedNames[n.Name]
}

// isNodeTransformPath reports whether a GLBPointerTarget Path names a node's translation, rotation or scale.
func isNodeTransformPath(path string) bool {
	switch GLBPath(path) {
	case GLBPathTranslation, GLBPathRotation, GLBPathScale:
		return true
	}
	return false
}

// nodeTransformAnimated reports that an animation channel of opts.Animations other than a weights channel targets n, by node, by Built.Objects ID or by name, as nodeAnimated matches them.
func (e *glbExporter) nodeTransformAnimated(n *scene3d.Node) bool {
	for ai := range e.opts.Animations {
		for _, ch := range e.opts.Animations[ai].Channels {
			if ch.Path == GLBPathWeights {
				continue
			}
			switch {
			case ch.Node != nil:
				if ch.Node == n {
					return true
				}
			case ch.NodeName != "":
				if ch.NodeName == n.Name || e.built.Objects[ch.NodeName] == n {
					return true
				}
			}
		}
	}
	return false
}

// drawsGLTFSkin reports that n draws a glTF-sourced skin, not a WorldSpace envelope skin.
func (e *glbExporter) drawsGLTFSkin(n *scene3d.Node) bool {
	d := e.drawableByNode[n]
	return d != nil && len(d.Parts) > 0 && drawableHasSkin(d) && !d.Skin.WorldSpace
}

// keepsSkinInPlace reports that the skinned drawable d is written at its place in the hierarchy with its transform: with opts.KeepSkinnedInPlace, when d switches level with drawables written below its coarser levels, which the hierarchy ties to their level, and when opts.LODs writes a level of a glTF-sourced skin that has a node of its own (LODNode.Node) or is rigid, which unlike the skinned mesh moves with the node. A rigid level of a WorldSpace skin is in world space, so the identity node its mesh goes on places it.
func (e *glbExporter) keepsSkinInPlace(d *Drawable) bool {
	if d.lodGroup != nil && e.lodGroups[d.lodGroup.node] == d.lodGroup {
		return true
	}
	if e.opts.LODs && !d.Skin.WorldSpace && slices.ContainsFunc(d.LODNodes, func(ln LODNode) bool { return ln.Node != nil }) {
		return true
	}
	return e.opts.KeepSkinnedInPlace || e.opts.LODs && !d.Skin.WorldSpace && slices.ContainsFunc(d.Parts, func(p Part) bool {
		for k := 1; k < len(p.LODs); k++ {
			if p.rigidLOD(k) {
				return true
			}
		}
		return false
	})
}

// gltfSkinOnRoot reports that n draws a glTF-sourced skin and has nothing else to export: no exported children, camera, animation channel other than weights, joint or ancestor role, and no place in a kept layer tree. Such a node leaves the hierarchy, and exportGLTFSkinRoots writes it as a root with no transform under its own name, which glTF 2.0 evaluates the same since it ignores a skinned mesh node's transform; its weights channels animate the mesh it carries. It is always false for a node keepsSkinInPlace holds for.
func (e *glbExporter) gltfSkinOnRoot(n *scene3d.Node) bool {
	if !e.nodeIncluded(n) || !e.drawsGLTFSkin(n) || e.keepsSkinInPlace(e.drawableByNode[n]) {
		return false
	}
	if _, kept := e.layerTree[n]; kept {
		return false
	}
	if e.requiredJoints[n] || e.requiredNodes[n] || e.requiredAncestors[n] || e.carriesCameraOrLight(n) || len(e.pointCloudsByNode[n]) > 0 || len(e.linesByNode[n]) > 0 {
		return false
	}
	for _, c := range n.Children() {
		if e.subtreeNeeded(c) {
			return false
		}
	}
	return !e.nodeTransformAnimated(n)
}

// exportGLTFSkinRoots writes every node under export root r (r included) for which gltfSkinOnRoot holds as a root node with no transform carrying its mesh and skin under the node's name, adding it to skinnedMeshRoots.
func (e *glbExporter) exportGLTFSkinRoots(r *scene3d.Node) error {
	if !e.nodeIncluded(r) {
		return nil
	}
	if e.gltfSkinOnRoot(r) {
		d := e.drawableByNode[r]
		meshIdx, err := e.exportDrawableMesh(d)
		if err != nil {
			return err
		}
		gn := exportGLTFNode{Name: r.Name, Mesh: &meshIdx}
		if err := e.decorateNode(&gn, r, true, true); err != nil {
			return err
		}
		idx := len(e.nodes)
		e.nodes = append(e.nodes, gn)
		e.nodeIndex[r] = idx
		e.pendingNodeSkins = append(e.pendingNodeSkins, pendingNodeSkin{nodeIdx: idx, skin: d.Skin})
		e.skinnedMeshRoots = append(e.skinnedMeshRoots, idx)
		lods, err := e.exportLODNodes(idx, r, d, r.Name, math3d.TransformIdentity(), d.Skin, true, nil)
		if err != nil {
			return err
		}
		if len(lods) > 0 {
			e.skinnedMeshLODs[idx] = lods
		}
		e.skinnedMeshRoots = append(e.skinnedMeshRoots, e.lodNodesInScene(lods)...)
	}
	for _, c := range r.Children() {
		if err := e.exportGLTFSkinRoots(c); err != nil {
			return err
		}
	}
	return nil
}

func (e *glbExporter) subtreeNeeded(n *scene3d.Node) bool {
	if n == nil {
		return false
	}
	if _, level := e.lodLevels[n]; level {
		return false
	}
	if _, kept := e.layerTree[n]; kept {
		return true
	}
	if e.requiredJoints[n] || e.requiredNodes[n] || e.requiredAncestors[n] {
		return true
	}
	return e.subtreeHasDrawable(n)
}

// visitHierarchical exports n and its needed descendants with their local transforms and returns n's node index; root reports that n is a scene root of the export.
//
// A WorldSpace skin (ObjectDoc.Skin) draws its world-space vertices with an identity model matrix, which glTF matches because it ignores a skinned mesh node's transform. For viewers that apply that transform anyway, and to satisfy the Khronos validator, the skinned mesh must sit on a root node without a transform. A skinned node that is a root without exported children, camera, animation channels, pointer tracks moving its transform or joint role is written in place with an identity transform; any other one keeps its transform, children, camera and channels without the mesh, and its mesh and skin go on a new identity root node named after it with a "_mesh" suffix, listed in the scene right after the export root it came from.
//
// A glTF-sourced skin evaluates the same wherever its mesh node sits, since its joint matrices undo the node's world transform at run time. A glTF-sourced skinned node with nothing else to export leaves the hierarchy (see gltfSkinOnRoot); one with exported children, a camera, animation channels other than weights or a joint role is visited here and split the other way round: the mesh and skin go on a new identity root node under the source name, which name lookups and re-import expect, and the node keeping the transform, children, camera and channels is renamed with a "_transform" suffix.
//
// With opts.KeepSkinnedInPlace, and for a skinned node with a rigid LOD level to write (keepsSkinInPlace), neither split happens: the skinned node is written here with its own name and local transform, carrying its mesh and skin, and any point or line primitives go on a child node, so the skinned mesh's primitives all carry JOINTS_0 and WEIGHTS_0.
func (e *glbExporter) visitHierarchical(n *scene3d.Node, root bool) (int, bool, error) {
	if !e.subtreeNeeded(n) {
		return -1, false, nil
	}
	var drawable *Drawable
	var pointClouds []*PointCloudDrawable
	var lines []*LineDrawable
	if e.nodeIncluded(n) {
		if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
			drawable = d
		}
		pointClouds = e.pointCloudsByNode[n]
		lines = e.linesByNode[n]
	}
	hasSkin := drawableHasSkin(drawable)
	hasExtraPrims := len(pointClouds) > 0 || len(lines) > 0

	hasExportedChild := false
	for _, c := range n.Children() {
		if e.subtreeNeeded(c) {
			hasExportedChild = true
			break
		}
	}

	localTransform := n.Local
	splitMesh := false
	nodeName := e.exportNodeName(n)
	meshName := nodeName
	switch {
	case hasSkin && e.keepsSkinInPlace(drawable):
	case hasSkin && drawable.Skin.WorldSpace:
		if root && !hasExportedChild && !hasExtraPrims && !e.requiredJoints[n] && !e.carriesCameraOrLight(n) && !e.nodeAnimated(n) {
			localTransform = math3d.TransformIdentity()
		} else {
			splitMesh = true
			if meshName != "" {
				meshName += "_mesh"
			}
		}
	case hasSkin:
		splitMesh = true
		if nodeName != "" {
			nodeName += "_transform"
		}
	}

	gn, err := makeGLTFNode(nodeName, localTransform)
	if err != nil {
		return -1, false, err
	}
	// A glTF-sourced skin's split leaves the source name to the mesh root node, so the extras go there.
	if err := e.decorateNode(&gn, n, root, !splitMesh || drawable.Skin.WorldSpace); err != nil {
		return -1, false, err
	}
	if err := e.attachCamera(&gn, n); err != nil {
		return -1, false, err
	}
	if err := e.attachLight(&gn, n); err != nil {
		return -1, false, err
	}
	meshIdx := -1
	extraChildMeshIdx := -1
	switch {
	case drawable != nil && splitMesh:
		meshIdx, err = e.exportDrawableMesh(drawable)
		if err != nil {
			return -1, false, err
		}
		if hasExtraPrims {
			extraMeshIdx, err := e.exportExtraPrimitivesMesh(n, pointClouds, lines)
			if err != nil {
				return -1, false, err
			}
			gn.Mesh = &extraMeshIdx
		}
	case drawable != nil && !hasExtraPrims:
		meshIdx, err = e.exportDrawableMesh(drawable)
		if err != nil {
			return -1, false, err
		}
		gn.Mesh = &meshIdx
	case drawable == nil && hasExtraPrims:
		meshIdx, err = e.exportExtraPrimitivesMesh(n, pointClouds, lines)
		if err != nil {
			return -1, false, err
		}
		gn.Mesh = &meshIdx
	case drawable != nil && hasExtraPrims:
		if hasSkin || drawable.Instances != nil || (len(drawable.morphWeights) > 0 && partsMorphUnexportable(drawable.Parts, len(drawable.morphWeights)) == "") {
			meshIdx, err = e.exportDrawableMesh(drawable)
			if err != nil {
				return -1, false, err
			}
			gn.Mesh = &meshIdx
			extraChildMeshIdx, err = e.exportExtraPrimitivesMesh(n, pointClouds, lines)
			if err != nil {
				return -1, false, err
			}
		} else {
			meshIdx, err = e.exportDrawableLevelMeshWithExtras(drawable, 0, pointClouds, lines)
			if err != nil {
				return -1, false, err
			}
			gn.Mesh = &meshIdx
		}
	}

	// Reserve this node's index in pre-order (document order) before visiting children.
	idx := len(e.nodes)
	e.nodes = append(e.nodes, gn)
	e.nodeIndex[n] = idx
	if splitMesh && !drawable.Skin.WorldSpace && n.Name != "" {
		if _, ok := e.splitTransformNodes[n.Name]; !ok {
			e.splitTransformNodes[n.Name] = idx
		}
	}
	if hasSkin && !splitMesh {
		e.pendingNodeSkins = append(e.pendingNodeSkins, pendingNodeSkin{nodeIdx: idx, skin: drawable.Skin})
	}

	var childIndices []int
	if extraChildMeshIdx >= 0 {
		childNode := exportGLTFNode{Name: nodeName, Mesh: &extraChildMeshIdx}
		childIdx := len(e.nodes)
		e.nodes = append(e.nodes, childNode)
		childIndices = append(childIndices, childIdx)
	}
	var below map[int][]int
	for _, c := range n.Children() {
		ci, ok, err := e.visitHierarchical(c, false)
		if err != nil {
			return -1, false, err
		}
		level := e.lodBelow[c]
		if level == 0 && !splitMesh {
			level = e.lodLevelBelow(n, drawable, c)
		}
		if ok && level > 0 {
			if below == nil {
				below = make(map[int][]int)
			}
			below[level] = append(below[level], ci)
		} else if ok {
			childIndices = append(childIndices, ci)
			childIndices = append(childIndices, e.lodNodesInScene(e.lodSiblings[ci])...)
		}
	}
	if len(childIndices) > 0 {
		e.nodes[idx].Children = childIndices
	}
	if splitMesh {
		meshNode := exportGLTFNode{Name: meshName, Mesh: &meshIdx}
		if err := e.decorateNode(&meshNode, n, true, !drawable.Skin.WorldSpace); err != nil {
			return -1, false, err
		}
		meshNodeIdx := len(e.nodes)
		e.meshNodeOf[idx] = meshNodeIdx
		e.nodes = append(e.nodes, meshNode)
		e.pendingNodeSkins = append(e.pendingNodeSkins, pendingNodeSkin{nodeIdx: meshNodeIdx, skin: drawable.Skin})
		e.skinnedMeshRoots = append(e.skinnedMeshRoots, meshNodeIdx)
		lods, err := e.exportLODNodes(meshNodeIdx, n, drawable, meshName, math3d.TransformIdentity(), drawable.Skin, true, nil)
		if err != nil {
			return -1, false, err
		}
		if len(lods) > 0 {
			e.skinnedMeshLODs[meshNodeIdx] = lods
		}
		e.skinnedMeshRoots = append(e.skinnedMeshRoots, e.lodNodesInScene(lods)...)
	} else if drawable != nil || len(below) > 0 {
		var skin *Skin
		if hasSkin {
			skin = drawable.Skin
		}
		lods, err := e.exportLODNodes(idx, n, drawable, nodeName, localTransform, skin, root, below)
		if err != nil {
			return -1, false, err
		}
		if len(lods) > 0 {
			e.lodSiblings[idx] = lods
		}
		if drawable != nil {
			if err := e.attachInstances(drawable, append([]int{idx}, lods...)); err != nil {
				return -1, false, err
			}
		}
	}
	return idx, true, nil
}

func (e *glbExporter) visitFlattened(n *scene3d.Node) error {
	if n == nil {
		return nil
	}
	if _, level := e.lodLevels[n]; level {
		return nil
	}
	included := e.nodeIncluded(n)
	if !included && !e.requiredJoints[n] && !e.requiredAncestors[n] {
		return nil
	}
	var drawable *Drawable
	var pointClouds []*PointCloudDrawable
	var lines []*LineDrawable
	if included {
		if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
			drawable = d
		}
		pointClouds = e.pointCloudsByNode[n]
		lines = e.linesByNode[n]
	}
	hasSkin := drawableHasSkin(drawable)
	hasExtraPrims := len(pointClouds) > 0 || len(lines) > 0
	if drawable != nil || hasExtraPrims || e.requiredJoints[n] || e.carriesCameraOrLight(n) || e.requiredNodes[n] {
		identitySkin := hasSkin && !e.requiredJoints[n] && !e.keepsSkinInPlace(drawable)
		// A skinned mesh node sits at the identity, so a camera, light, or unskinned point/line primitive on the same node keeps the world transform on its own node, named as visitHierarchical names the split.
		splitMesh := identitySkin && (e.carriesCameraOrLight(n) || hasExtraPrims)
		nodeName, meshName := n.Name, n.Name
		if splitMesh && n.Name != "" {
			if drawable.Skin.WorldSpace {
				meshName += "_mesh"
			} else {
				nodeName += "_transform"
			}
		}
		var world math3d.Transform
		if identitySkin && !splitMesh {
			world = math3d.TransformIdentity()
		} else {
			var err error
			world, err = flattenedWorldTransform(n)
			if err != nil {
				return err
			}
		}
		gn, err := makeGLTFNode(nodeName, world)
		if err != nil {
			return err
		}
		if err := e.decorateNode(&gn, n, true, !splitMesh || drawable.Skin.WorldSpace); err != nil {
			return err
		}
		if err := e.attachCamera(&gn, n); err != nil {
			return err
		}
		if err := e.attachLight(&gn, n); err != nil {
			return err
		}
		meshIdx := -1
		extraSiblingMeshIdx := -1
		switch {
		case drawable != nil && splitMesh:
			meshIdx, err = e.exportDrawableMesh(drawable)
			if err != nil {
				return err
			}
			if hasExtraPrims {
				extraMeshIdx, err := e.exportExtraPrimitivesMesh(n, pointClouds, lines)
				if err != nil {
					return err
				}
				gn.Mesh = &extraMeshIdx
			}
		case drawable != nil && !hasExtraPrims:
			meshIdx, err = e.exportDrawableMesh(drawable)
			if err != nil {
				return err
			}
			gn.Mesh = &meshIdx
		case drawable == nil && hasExtraPrims:
			meshIdx, err = e.exportExtraPrimitivesMesh(n, pointClouds, lines)
			if err != nil {
				return err
			}
			gn.Mesh = &meshIdx
		case drawable != nil && hasExtraPrims:
			if hasSkin || drawable.Instances != nil || (len(drawable.morphWeights) > 0 && partsMorphUnexportable(drawable.Parts, len(drawable.morphWeights)) == "") {
				meshIdx, err = e.exportDrawableMesh(drawable)
				if err != nil {
					return err
				}
				gn.Mesh = &meshIdx
				extraSiblingMeshIdx, err = e.exportExtraPrimitivesMesh(n, pointClouds, lines)
				if err != nil {
					return err
				}
			} else {
				meshIdx, err = e.exportDrawableLevelMeshWithExtras(drawable, 0, pointClouds, lines)
				if err != nil {
					return err
				}
				gn.Mesh = &meshIdx
			}
		}
		idx := len(e.nodes)
		e.nodes = append(e.nodes, gn)
		e.nodeIndex[n] = idx
		e.rootNodes = append(e.rootNodes, idx)
		if extraSiblingMeshIdx >= 0 {
			extraNode, err := makeGLTFNode(nodeName, world)
			if err != nil {
				return err
			}
			extraNode.Mesh = &extraSiblingMeshIdx
			if err := e.decorateNode(&extraNode, n, true, false); err != nil {
				return err
			}
			extraIdx := len(e.nodes)
			e.nodes = append(e.nodes, extraNode)
			e.rootNodes = append(e.rootNodes, extraIdx)
		}
		meshNodeIdx, meshTransform := idx, world
		if splitMesh {
			meshNode := exportGLTFNode{Name: meshName, Mesh: &meshIdx}
			if err := e.decorateNode(&meshNode, n, true, !drawable.Skin.WorldSpace); err != nil {
				return err
			}
			meshNodeIdx, meshTransform = len(e.nodes), math3d.TransformIdentity()
			e.nodes = append(e.nodes, meshNode)
			e.rootNodes = append(e.rootNodes, meshNodeIdx)
		}
		if hasSkin {
			e.pendingNodeSkins = append(e.pendingNodeSkins, pendingNodeSkin{nodeIdx: meshNodeIdx, skin: drawable.Skin})
		}
		if drawable != nil {
			var skin *Skin
			if hasSkin {
				skin = drawable.Skin
			}
			lods, err := e.exportLODNodes(meshNodeIdx, n, drawable, meshName, meshTransform, skin, true, nil)
			if err != nil {
				return err
			}
			e.rootNodes = append(e.rootNodes, e.lodNodesInScene(lods)...)
			if err := e.attachInstances(drawable, append([]int{meshNodeIdx}, lods...)); err != nil {
				return err
			}
		}
	}
	for _, c := range n.Children() {
		if err := e.visitFlattened(c); err != nil {
			return err
		}
	}
	return nil
}

// attachCamera writes n's exported scene camera, if any, as a glTF camera on gn.
func (e *glbExporter) attachCamera(gn *exportGLTFNode, n *scene3d.Node) error {
	cam := e.cameraNodes[n]
	if cam == nil {
		return nil
	}
	gc, err := cameraToGLTF(cam, n.Name)
	if err != nil {
		return fmt.Errorf("scenemodel: node %q: %w", n.Name, err)
	}
	if e.opts.ResourceExtras && writesExtras([]byte(cam.Extras)) {
		if gc.Extras, err = exportExtras(fmt.Sprintf("camera %q", cmp.Or(gc.Name, cam.Object)), json.RawMessage(cam.Extras), nil); err != nil {
			return err
		}
	}
	idx := len(e.cameras)
	e.cameras = append(e.cameras, gc)
	e.cameraIndex[cam] = idx
	gn.Camera = &idx
	return nil
}

// carriesCameraOrLight reports that n holds an exported scene camera or light.
func (e *glbExporter) carriesCameraOrLight(n *scene3d.Node) bool {
	return e.cameraNodes[n] != nil || e.lightNodes[n] != nil
}

// attachLight writes n's exported scene light, if any, as a KHR_lights_punctual light on gn.
func (e *glbExporter) attachLight(gn *exportGLTFNode, n *scene3d.Node) error {
	l := e.lightNodes[n]
	if l == nil {
		return nil
	}
	gl, err := sceneLightToGLTF(l, n.Name, cmp.Or(e.opts.LightIntensityScale, 1))
	if err != nil {
		return fmt.Errorf("scenemodel: node %q: %w", n.Name, err)
	}
	if e.opts.ResourceExtras && writesExtras([]byte(l.Extras)) {
		if gl.Extras, err = exportExtras(fmt.Sprintf("light %q", gl.Name), json.RawMessage(l.Extras), nil); err != nil {
			return err
		}
	}
	idx := len(e.lights)
	e.lights = append(e.lights, gl)
	e.lightIndex[l] = idx
	gn.Extensions = withExtension(gn.Extensions, extLightsPunctual, exportGLTFNodeLight{Light: idx})
	e.extUsed[extLightsPunctual] = true
	return nil
}

const extLightsPunctual = "KHR_lights_punctual"

const extMaterialsVariants = "KHR_materials_variants"

type exportGLTFLights struct {
	Lights []exportGLTFLight `json:"lights"`
}

type exportGLTFLight struct {
	Name      string               `json:"name,omitempty"`
	Type      string               `json:"type"`
	Color     [3]float32           `json:"color"`
	Intensity float32              `json:"intensity"`
	Range     float32              `json:"range,omitempty"`
	Spot      *exportGLTFLightSpot `json:"spot,omitempty"`
	Extras    json.RawMessage      `json:"extras,omitempty"`
}

type exportGLTFLightSpot struct {
	InnerConeAngle float32 `json:"innerConeAngle"`
	OuterConeAngle float32 `json:"outerConeAngle"`
}

type exportGLTFNodeLight struct {
	Light int `json:"light"`
}

// punctualLightKind reports whether KHR_lights_punctual can describe a scene light of kind k.
func punctualLightKind(k sceneformat.LightKind) bool {
	return k == sceneformat.LightDirectional || k == sceneformat.LightPoint || k == sceneformat.LightSpot
}

// sceneLightToGLTF converts a directional, point or spot scene light into a KHR_lights_punctual light named after its model node, else its object, else fallbackName. The color is the light's linear tint with its temperature applied, the intensity is multiplied by intensityScale, and range carries over unchanged.
func sceneLightToGLTF(l *Light, fallbackName string, intensityScale float32) (exportGLTFLight, error) {
	name := cmp.Or(l.ModelNode, l.Object, fallbackName)
	c := lightLinearColor(&l.Doc)
	intensity := l.Doc.EffectiveIntensity() * intensityScale
	for _, v := range []float32{c.X, c.Y, c.Z, intensity, l.Doc.Range} {
		if !isFinite(v) || v < 0 {
			return exportGLTFLight{}, errors.New("light color, intensity and range must be finite and non-negative")
		}
	}
	if maxC := max(c.X, c.Y, c.Z); maxC > 1 {
		c.X /= maxC
		c.Y /= maxC
		c.Z /= maxC
		intensity *= maxC
	}
	gl := exportGLTFLight{
		Name:      name,
		Type:      string(l.Doc.Kind),
		Color:     [3]float32{cleanFloat32(c.X), cleanFloat32(c.Y), cleanFloat32(c.Z)},
		Intensity: cleanFloat32(intensity),
	}
	if l.Doc.Kind != sceneformat.LightDirectional {
		gl.Range = cleanFloat32(l.Doc.Range)
	}
	if l.Doc.Kind == sceneformat.LightSpot {
		inner := math3d.DegToRad(l.Doc.InnerCone)
		outer := math3d.DegToRad(l.Doc.EffectiveOuterCone())
		if !isFinite(inner) || !isFinite(outer) || inner < 0 || inner >= outer || outer > math.Pi/2 {
			return exportGLTFLight{}, errors.New("spot cone angles must satisfy 0 <= inner < outer <= 90 degrees")
		}
		gl.Spot = &exportGLTFLightSpot{InnerConeAngle: cleanFloat32(inner), OuterConeAngle: cleanFloat32(outer)}
	}
	return gl, nil
}

func flattenedWorldTransform(n *scene3d.Node) (math3d.Transform, error) {
	wm := n.WorldMatrix()
	for i, v := range wm {
		if !isFinite(v) {
			return math3d.Transform{}, fmt.Errorf("scenemodel: node %q world matrix element %d is not finite", n.Name, i)
		}
	}
	if pos, rot, scale, ok := wm.Decompose(); ok {
		return math3d.Transform{Pos: pos, Rot: rot, Scale: scale}, nil
	}
	// A node with a zero scale axis fails Decompose because the matrix is
	// singular, even without shear. Keep its composed TRS when it matches wm.
	wt := n.WorldTransform()
	if wt.ToMat4().ApproxEqual(wm, 1e-4) {
		return wt, nil
	}
	return math3d.Transform{}, fmt.Errorf("scenemodel: node %q cannot be flattened: %w", n.Name, scene3d.ErrNotDecomposable)
}

func makeGLTFNode(name string, t math3d.Transform) (exportGLTFNode, error) {
	if err := validateFiniteVec3(t.Pos, "position"); err != nil {
		return exportGLTFNode{}, fmt.Errorf("scenemodel: node %q %w", name, err)
	}
	if err := validateFiniteVec3(t.Scale, "scale"); err != nil {
		return exportGLTFNode{}, fmt.Errorf("scenemodel: node %q %w", name, err)
	}
	if !isFinite(t.Rot.X) || !isFinite(t.Rot.Y) || !isFinite(t.Rot.Z) || !isFinite(t.Rot.W) {
		return exportGLTFNode{}, fmt.Errorf("scenemodel: node %q rotation is not finite", name)
	}

	rot := normalizeExportQuat(t.Rot)

	pos := [3]float32{cleanFloat32(t.Pos.X), cleanFloat32(t.Pos.Y), cleanFloat32(t.Pos.Z)}
	q := [4]float32{cleanFloat32(rot.X), cleanFloat32(rot.Y), cleanFloat32(rot.Z), cleanFloat32(rot.W)}
	scale := [3]float32{cleanFloat32(t.Scale.X), cleanFloat32(t.Scale.Y), cleanFloat32(t.Scale.Z)}

	node := exportGLTFNode{Name: name}
	if pos != [3]float32{0, 0, 0} {
		node.Translation = &pos
	}
	if q != [4]float32{0, 0, 0, 1} {
		node.Rotation = &q
	}
	if scale != [3]float32{1, 1, 1} {
		node.Scale = &scale
	}
	return node, nil
}

func (e *glbExporter) exportDrawableMesh(d *Drawable) (int, error) {
	return e.exportDrawableLevelMesh(d, 0)
}

// drawableLODCount returns the number of LOD levels of d's parts, level 0 included: the longest Part.LODs, or 1 when no part has coarser levels.
func drawableLODCount(d *Drawable) int {
	n := 1
	for i := range d.Parts {
		n = max(n, len(d.Parts[i].LODs))
	}
	return n
}

// exportLODNodes writes, with ExportOptions.LODs, a node for each coarser LOD level of n, whose level 0 node finest carries: named name (or d.Object when name is empty) with an "_LOD<n>" suffix, holding transform t, or the place the level has of its own (Drawable.LODNodes), the mesh of n's drawable d at the level and, when skin is not nil and the level is not rigid, skin. It returns their indices. root reports that the nodes stand in for a scene root, for the visibility marker they share with the node carrying level 0. With LODFormatMSFT it lists them on finest as MSFT_lod alternates, a level d draws nothing at included, with below[k] as the children of level k's; d may then be nil.
func (e *glbExporter) exportLODNodes(finest int, n *scene3d.Node, d *Drawable, name string, t math3d.Transform, skin *Skin, root bool, below map[int][]int) ([]int, error) {
	if !e.opts.LODs {
		return nil, nil
	}
	count := 1
	if d != nil {
		count = drawableLODCount(d)
		name = cmp.Or(name, d.Object)
	} else if group := e.lodGroups[n]; group != nil {
		count = len(group.ratios)
	}
	if count < 2 {
		return nil, nil
	}
	msft := e.opts.LODFormat == LODFormatMSFT
	var out []int
	for k := 1; k < count; k++ {
		var ln LODNode
		if d != nil {
			ln = d.lodNode(k)
		}
		meshIdx := -1
		if d != nil {
			var err error
			if meshIdx, err = e.exportDrawableLevelMesh(d, k); err != nil {
				return nil, err
			}
		}
		if meshIdx < 0 && !msft {
			continue
		}
		levelAt, levelNode := t, n
		if ln.Node != nil {
			levelNode = ln.Node
			var ok bool
			if levelAt, ok = e.lodLevelTransform(n, t, ln.Node); !ok {
				e.addSkip("lod", cmp.Or(d.Object, n.Name), fmt.Sprintf("LOD %d: the transform of node %q is sheared as seen from %q, so the level is written in the place of %q", k, ln.Node.Name, n.Name, n.Name))
				levelAt = t
			}
		}
		gn, err := makeGLTFNode(lodLevelName(name, k), levelAt)
		if err != nil {
			return nil, err
		}
		if meshIdx >= 0 {
			gn.Mesh = &meshIdx
		}
		gn.Children = below[k]
		if err := e.decorateNode(&gn, levelNode, root, false); err != nil {
			return nil, err
		}
		if e.opts.NodeExtras && writesExtras(ln.Extras) {
			if !json.Valid(ln.Extras) {
				return nil, fmt.Errorf("scenemodel: object %q LOD %d: LODNodes extras are not valid JSON", d.Object, k)
			}
			gn.Extras = ln.Extras
		}
		idx := len(e.nodes)
		e.nodes = append(e.nodes, gn)
		if ln.Node != nil {
			e.nodeIndex[ln.Node] = idx
			if !e.opts.Flatten {
				for _, c := range ln.Node.Children() {
					ci, ok, err := e.visitHierarchical(c, false)
					if err != nil {
						return nil, err
					}
					if ok {
						e.nodes[idx].Children = append(e.nodes[idx].Children, ci)
					}
				}
			}
		}
		if skin != nil {
			levelSkin, err := e.lodLevelSkin(d, skin, k, lodLevelParts(d, k))
			if err != nil {
				return nil, err
			}
			if levelSkin != nil {
				e.pendingNodeSkins = append(e.pendingNodeSkins, pendingNodeSkin{nodeIdx: idx, skin: levelSkin})
			}
		}
		out = append(out, idx)
	}
	if msft {
		if err := e.writeMSFTLOD(finest, n, d, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// lodLevelName names LOD level k of a node or mesh named name. A name that already ends in an _LOD<n> suffix, such as the X_LOD0 finest node of a file that names every level, keeps its base and gets level n+k, so X_LOD0 gives X_LOD1 and Build reads the chain back as one drawable instead of pairing X_LOD0_LOD1 under the base X_LOD0.
func lodLevelName(name string, k int) string {
	if base, n, ok := gltf.ParseLODNodeName(name); ok {
		return fmt.Sprintf("%s_LOD%d", base, n+k)
	}
	return fmt.Sprintf("%s_LOD%d", name, k)
}

// lodLevelParts returns, for level > 0, a part for each part of d that draws something at that LOD level, holding the level's geometry, skin, morph targets and material (Part.LODMaterial), with no lightmap or LODs, followed by the level's PartLOD.Extra parts.
func lodLevelParts(d *Drawable, level int) []Part {
	var out []Part
	for i := range d.Parts {
		p := &d.Parts[i]
		if level >= len(p.LODs) || p.LODs[level].hidden() {
			continue
		}
		lv := &p.LODs[level]
		lp := *p
		lp.Mesh, lp.MeshID, lp.VertexColors, lp.meshKey = lv.Mesh, lv.MeshID, lv.VertexColors, lv.meshKey
		lp.Skin, lp.morph, lp.Lightmap, lp.LODs, lp.lodLevels = lv.Skin, lv.morph, nil, nil, nil
		lp.skinJoints, lp.droppedVariants = lv.SkinJoints, lv.droppedVariants
		if lv.Variants != nil {
			lp.Variants = lv.Variants
		}
		if lv.Material != nil {
			lp.Material, lp.MaterialID, lp.materialKey, lp.materialName = *lv.Material, lv.MaterialID, lv.materialKey, lv.materialName
		}
		out = append(out, lp)
	}
	for i := range d.Parts {
		p := &d.Parts[i]
		if level >= len(p.LODs) {
			continue
		}
		for x := range p.LODs[level].Extra {
			if !p.LODs[level].Extra[x].ownMaterial() {
				continue
			}
			lp := lodItemPart(p, level, x+1)
			lp.LODs = nil
			out = append(out, *lp)
		}
	}
	return out
}

// lodLevelSkin returns the skin LOD level level of d, whose parts lodLevelParts gives, is written with: skin itself, or a skin of only the joints the level's parts list (PartLOD.SkinJoints) when each of them lists some, named as LODNode.SkinName says, or nil when none of them is skinned.
func (e *glbExporter) lodLevelSkin(d *Drawable, skin *Skin, level int, parts []Part) (*Skin, error) {
	if !slices.ContainsFunc(parts, func(p Part) bool { return p.Skin != nil }) {
		return nil, nil
	}
	name := d.lodNode(level).SkinName
	var joints []int
	for i := range parts {
		p := &parts[i]
		if p.Skin == nil || len(p.skinJoints) == 0 {
			return e.namedLODSkin(skin, name), nil
		}
		lv := PartLOD{Skin: p.Skin, SkinJoints: p.skinJoints}
		if err := lv.checkSkinJoints(len(skin.Joints)); err != nil {
			return nil, fmt.Errorf("scenemodel: object %q LOD %d: %w", d.Object, level, err)
		}
		for _, j := range p.skinJoints {
			if !slices.Contains(joints, j) {
				joints = append(joints, j)
			}
		}
	}
	if len(joints) == 0 || len(joints) == len(skin.Joints) {
		return e.namedLODSkin(skin, name), nil
	}
	key := lodSkinKey{skin: skin, joints: fmt.Sprint(joints)}
	if s := e.lodSkins[key]; s != nil {
		return e.namedLODSkin(s, name), nil
	}
	s := &Skin{Name: name}
	if name == "" && skin.Name != "" {
		s.Name = lodLevelName(skin.Name, level)
	}
	for _, j := range joints {
		bind := math3d.Mat4Identity()
		if j < len(skin.InverseBind) {
			bind = skin.InverseBind[j]
		}
		s.Joints = append(s.Joints, skin.Joints[j])
		s.InverseBind = append(s.InverseBind, bind)
	}
	e.lodSkins[key] = s
	e.exportedSkins = append(e.exportedSkins, s)
	return s, nil
}

// namedLODSkin returns skin, or when name is neither empty nor its name a copy of it named name, one for every level that asks for it.
func (e *glbExporter) namedLODSkin(skin *Skin, name string) *Skin {
	if name == "" || name == skin.Name {
		return skin
	}
	key := lodSkinKey{skin: skin, name: name}
	s := e.lodSkins[key]
	if s == nil {
		s = &Skin{Name: name, Joints: skin.Joints, InverseBind: skin.InverseBind, Node: skin.Node}
		e.lodSkins[key] = s
		e.exportedSkins = append(e.exportedSkins, s)
	}
	return s
}

// remapPartSkins rewrites the joint indices of parts from from's joints to those of to, a subset of them. A joint to lacks has no weight (PartLOD.checkSkinJoints) and becomes 0.
func remapPartSkins(parts []Part, from, to *Skin) {
	at := make(map[*scene3d.Node]uint16, len(to.Joints))
	for i, n := range to.Joints {
		at[n] = uint16(i)
	}
	for i := range parts {
		ps := parts[i].Skin
		joints := make([][4]uint16, len(ps.Joints))
		for v, js := range ps.Joints {
			for k, j := range js {
				if int(j) < len(from.Joints) {
					joints[v][k] = at[from.Joints[j]]
				}
			}
		}
		parts[i].Skin = &PartSkin{Joints: joints, Weights: ps.Weights}
	}
}

// exportDrawableLevelMesh writes the glTF mesh of LOD level level of d, level 0 being its parts themselves, shared with other drawables that have the same geometry and materials, and returns its index, or -1 when no part has the level.
func (e *glbExporter) exportDrawableLevelMesh(d *Drawable, level int) (int, error) {
	return e.exportDrawableLevelMeshWithExtras(d, level, nil, nil)
}

func (e *glbExporter) exportDrawableLevelMeshWithExtras(d *Drawable, level int, pointClouds []*PointCloudDrawable, lines []*LineDrawable) (int, error) {
	var sig strings.Builder
	parts := d.Parts
	var skin *Skin
	if drawableHasSkin(d) {
		skin = d.Skin
	}
	var morph bool
	if level == 0 {
		morph = e.drawableMorphExportable(d)
	} else {
		parts = lodLevelParts(d, level)
		if len(parts) == 0 {
			return -1, nil
		}
		if skin != nil {
			levelSkin, err := e.lodLevelSkin(d, skin, level, parts)
			if err != nil {
				return -1, err
			}
			if levelSkin != nil && levelSkin != skin {
				remapPartSkins(parts, skin, levelSkin)
			}
			skin = levelSkin
		}
		morph = e.lodMorphExportable(d, parts, level)
		// A LOD level the caller built without a custom attribute its level 0 has cannot write it; generated levels (render3d.SimplifyMesh) carry every one.
		for pi := range d.Parts {
			p := &d.Parts[pi]
			if level >= len(p.LODs) || p.LODs[level].hidden() {
				continue
			}
			for _, name := range slices.Sorted(maps.Keys(p.Mesh.Custom)) {
				if _, ok := p.LODs[level].Mesh.Custom[name]; !ok {
					e.addSkip("custom_attribute", d.Object, fmt.Sprintf("part %d LOD level %d has no %s, which level 0 carries", pi, level, name))
				}
			}
			lod := &p.LODs[level].Mesh
			for k := range exportableExtraUVs(&p.Mesh) {
				if k >= len(lod.ExtraUVs) || len(lod.ExtraUVs[k]) != len(lod.Positions) {
					e.addSkip("extra_uv_set", d.Object, fmt.Sprintf("part %d LOD level %d has no TEXCOORD_%d, which level 0 carries", pi, level, k+2))
				}
			}
			for k := range exportableExtraColors(&p.Mesh, hasPartColor0(p)) {
				if k >= len(lod.ExtraColors) || len(lod.ExtraColors[k]) != len(lod.Positions) {
					e.addSkip("extra_color_set", d.Object, fmt.Sprintf("part %d LOD level %d has no COLOR_%d, which level 0 carries", pi, level, k+1))
				}
			}
		}
		sig.WriteString("lod")
		sig.WriteString(strconv.Itoa(level))
		sig.WriteByte('|')
	}
	prims := make([]exportGLTFPrimitive, 0, len(parts))
	for pi := range parts {
		p := &parts[pi]
		if len(p.LODs) > 1 && !e.opts.LODs {
			e.addSkip("lod", d.Object, fmt.Sprintf("%d coarser LOD level(s) omitted", len(p.LODs)-1))
		}
		if p.Lightmap != nil {
			detail := "baked lightmap"
			if p.Lightmap.Texture != nil && p.Lightmap.Texture.Name != "" {
				detail = p.Lightmap.Texture.Name
			}
			e.addSkip("lightmap", d.Object, detail)
		}
		if n := len(p.Mesh.Positions); len(p.Mesh.UV2s) == n && len(p.Mesh.UVs) != n {
			e.addSkip("texcoord_1", d.Object, fmt.Sprintf("part %d has a second UV set (UV2s) but no first one, which glTF requires before TEXCOORD_1", pi))
		}
		e.reportExtraUVGaps(&p.Mesh, d.Object, pi)
		e.reportExtraColorGaps(&p.Mesh, hasPartColor0(p), d.Object, pi)

		matIdx, err := e.exportMaterial(d.Node, p.MaterialID, p.Material, p.MaterialExportName())
		if err != nil {
			return -1, fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
		}
		mappings, err := e.exportVariantMappings(d.Node, p)
		if err != nil {
			return -1, fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
		}
		for _, dv := range p.droppedVariants {
			if level > 0 {
				dv = fmt.Sprintf("LOD level %d %s", level, dv)
			}
			e.addSkip("material_variant", d.Object, fmt.Sprintf("part %d %s: its base color texture reads another UV set or texture transform than the part's material, whose UVs the mesh carries", pi, dv))
		}
		geomKey, acc, err := e.exportPartGeometry(p, skin, morph)
		if err != nil {
			return -1, fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
		}
		if field, tc := exportedUVSet(&p.Material); tc > 0 {
			attrName := fmt.Sprintf("TEXCOORD_%d", tc)
			if _, ok := acc.attrs[attrName]; !ok {
				return -1, fmt.Errorf("scenemodel: object %q part %d: material %q %s = %d requires %s on mesh", d.Object, pi, p.MaterialExportName(), field, tc, attrName)
			}
		}
		for vi := range p.Variants {
			v := &p.Variants[vi]
			if field, tc := exportedUVSet(&v.Material); tc > 0 {
				attrName := fmt.Sprintf("TEXCOORD_%d", tc)
				if _, ok := acc.attrs[attrName]; !ok {
					return -1, fmt.Errorf("scenemodel: object %q part %d: variant %d material %q %s = %d requires %s on mesh", d.Object, pi, v.Variant, v.MaterialExportName(), field, tc, attrName)
				}
			}
		}

		if pi > 0 {
			sig.WriteByte(';')
		}
		sig.WriteString(strconv.FormatUint(uint64(geomKey.meshID), 10))
		sig.WriteByte(':')
		sig.WriteString(strconv.Itoa(matIdx))
		if geomKey.morph {
			sig.WriteString(":m")
			sig.WriteString(hex.EncodeToString(geomKey.morphHash[:]))
		}
		if geomKey.hasColor0 {
			sig.WriteByte(':')
			sig.WriteString(hex.EncodeToString(geomKey.colorHash[:]))
		}
		if geomKey.hasCustom {
			sig.WriteString(":c")
			sig.WriteString(hex.EncodeToString(geomKey.customHash[:]))
		}
		if geomKey.hasExtraUV {
			sig.WriteString(":u")
			sig.WriteString(hex.EncodeToString(geomKey.extraUVHash[:]))
		}
		if geomKey.hasExtraColor {
			sig.WriteString(":C")
			sig.WriteString(hex.EncodeToString(geomKey.extraColorHash[:]))
		}
		if geomKey.hasFaces {
			sig.WriteString(":f")
			sig.WriteString(hex.EncodeToString(geomKey.facesHash[:]))
		}
		if geomKey.hasSkin {
			sig.WriteString(":s")
			if geomKey.jointsU16 {
				sig.WriteByte('2')
			} else {
				sig.WriteByte('1')
			}
			sig.WriteString(hex.EncodeToString(geomKey.skinHash[:]))
		}
		var exts map[string]any
		if len(mappings) > 0 {
			sig.WriteString(":v")
			for _, m := range mappings {
				sig.WriteByte(',')
				sig.WriteString(strconv.Itoa(m.Material))
				for _, v := range m.Variants {
					sig.WriteByte('/')
					sig.WriteString(strconv.Itoa(v))
				}
			}
			exts = map[string]any{extMaterialsVariants: exportGLTFPrimitiveVariants{Mappings: mappings}}
		}

		attrs := make(map[string]int, len(acc.attrs))
		maps.Copy(attrs, acc.attrs)
		prims = append(prims, exportGLTFPrimitive{
			Attributes: attrs,
			Indices:    acc.indices,
			Material:   matIdx,
			Mode:       int(gltf.ModeTriangles),
			Targets:    acc.targets,
			Extensions: exts,
			Extras:     acc.extras,
		})
	}

	for _, pd := range pointClouds {
		prim, primSig, err := e.exportPointCloudPrimitive(pd)
		if err != nil {
			return -1, err
		}
		if len(prims) > 0 {
			sig.WriteByte(';')
		}
		sig.WriteString(primSig)
		prims = append(prims, prim)
	}
	for _, ld := range lines {
		prim, primSig, err := e.exportLinePrimitive(ld)
		if err != nil {
			return -1, err
		}
		if len(prims) > 0 {
			sig.WriteByte(';')
		}
		sig.WriteString(primSig)
		prims = append(prims, prim)
	}

	var weights []float32
	var extras *exportGLTFMeshExtras
	if morph {
		own := d.morphWeights
		if level > 0 {
			own = d.lodWeights(level)
		}
		weights = make([]float32, len(own))
		for i, w := range own {
			weights[i] = cleanFloat32(w)
		}
		// Meshes with targets are shared only by drawables with the same weights, since glTF keeps the default weights on the mesh.
		sig.WriteString(":w")
		for _, w := range weights {
			sig.WriteByte(',')
			sig.WriteString(strconv.FormatUint(uint64(math.Float32bits(w)), 16))
		}
		if slices.ContainsFunc(d.morphRawNames, func(n string) bool { return n != "" }) {
			extras = &exportGLTFMeshExtras{TargetNames: d.MorphTargetNames()}
		}
	}
	var meshExtras any
	if extras != nil {
		meshExtras = extras
	}
	own := d.lodNode(level)
	userExtras := own.MeshExtras
	if level == 0 {
		userExtras = d.MeshExtras
	}
	if e.opts.ResourceExtras && writesExtras(userExtras) {
		var err error
		if meshExtras, err = exportExtras(fmt.Sprintf("mesh of %q", d.Object), userExtras, meshExtras); err != nil {
			return -1, err
		}
		// Drawables share a mesh only when their extras match.
		sig.WriteString(":x")
		sig.Write(userExtras)
	}

	if level == 0 && d.MeshName != "" {
		// Drawables share a mesh only when they agree on its name.
		sig.WriteString(":n")
		sig.WriteString(strconv.Quote(d.MeshName))
	}

	key, named := sig.String(), ""
	if idx, ok := e.meshCache[key]; ok && (own.MeshName == "" || own.MeshName == e.meshes[idx].Name) {
		return idx, nil
	}
	if own.MeshName != "" {
		// A level with a mesh name of its own shares only a mesh of that name.
		named = key + ":n" + strconv.Quote(own.MeshName)
		if idx, ok := e.meshCache[named]; ok {
			return idx, nil
		}
	}
	meshIdx := len(e.meshes)
	name := d.MeshName
	if name == "" && d.Node != nil {
		name = d.Node.Name
	}
	if name == "" {
		name = d.Object
	}
	if name == "" {
		name = fmt.Sprintf("mesh_%d", meshIdx)
	}
	if level > 0 {
		name = cmp.Or(own.MeshName, lodLevelName(name, level))
	}
	e.meshes = append(e.meshes, exportGLTFMesh{
		Name:       name,
		Primitives: prims,
		Weights:    weights,
		Extras:     meshExtras,
	})
	if named != "" {
		e.meshCache[named] = meshIdx
	}
	if _, ok := e.meshCache[key]; !ok {
		e.meshCache[key] = meshIdx
	}
	return meshIdx, nil
}

// exportAnisotropyTangents returns tangents for m, which has normals but no tangents, for a part whose material ExportGLB writes as KHR_materials_anisotropy: glTF requires a tangent space for it, and Build gives tangents only to parts with UVs, so a part without UVs or one built in code may have none. They are MikkTSpace tangents when m has UVs, as glTF specifies for a primitive without TANGENT, and otherwise render3d.FallbackTangent of each normal, the direction Renderer stretches the highlight along without UVs.
func exportAnisotropyTangents(m render3d.Mesh) ([]math3d.Vec4, error) {
	if len(m.UVs) == len(m.Positions) {
		if err := m.GenerateMikkTSpaceTangents(); err != nil {
			return nil, err
		}
		return m.Tangents, nil
	}
	tangents := make([]math3d.Vec4, len(m.Normals))
	for i, n := range m.Normals {
		t := render3d.FallbackTangent(normalizeExportVec3(n, math3d.Vec3{Y: 1}))
		tangents[i] = math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: 1}
	}
	return tangents, nil
}

// exportPartGeometry writes p's vertex attributes and indices, shared by parts with the same key. With morph set, the morph base positions and normals (partMorph), and its tangents when targets morph them, replace the evaluated ones and each target's deltas are written beside them.
func (e *glbExporter) exportPartGeometry(p *Part, skin *Skin, morph bool) (exportGeomKey, exportGeomAccessors, error) {
	m := p.Mesh
	if err := m.Validate(); err != nil {
		return exportGeomKey{}, exportGeomAccessors{}, err
	}
	var mm *render3d.MorphMesh
	if morph {
		mm = partMorph(p)
		m.Positions = mm.Base.Positions
		if len(mm.Base.Normals) == len(m.Positions) {
			m.Normals = mm.Base.Normals
		}
		// A target TANGENT needs the base TANGENT it displaces, so a morph with tangent deltas writes its base tangents even for a part whose material maps no tangent space.
		if hasTangentDeltas(mm) {
			m.Tangents = mm.Base.Tangents
		}
	}
	colors, err := partColor0(p)
	if err != nil {
		return exportGeomKey{}, exportGeomAccessors{}, err
	}
	if morph {
		colors = morphBaseSets(&m, mm, colors)
	}
	if err := validateExtraColors(&m, len(colors) == len(m.Positions)); err != nil {
		return exportGeomKey{}, exportGeomAccessors{}, err
	}
	var skinJoints [][4]uint16
	var skinWeights []math3d.Vec4
	key := exportGeomKey{
		meshID:    p.MeshID,
		morph:     morph,
		hasColor0: len(colors) > 0,
	}
	if morph {
		key.morphHash = hashMorphMesh(mm)
	}
	if key.hasColor0 {
		key.colorHash = hashVec4Slice(colors)
	}
	if len(m.Custom) > 0 {
		key.hasCustom = true
		key.customHash = hashCustom(m.Custom)
	}
	if len(m.ExtraUVs) > 0 {
		key.hasExtraUV = true
		key.extraUVHash = hashExtraUVs(m.ExtraUVs)
	}
	if len(m.ExtraColors) > 0 {
		key.hasExtraColor = true
		key.extraColorHash = hashExtraColors(m.ExtraColors)
	}
	var faces []uint32
	if m.FacesValid() {
		faces = gltf.EncodeFaces(m.Faces)
	}
	if len(faces) > 0 {
		key.hasFaces = true
		key.facesHash = hashFaces(faces)
	}
	if anisotropic(&p.Material) && len(m.Tangents) != len(m.Positions) && len(m.Normals) == len(m.Positions) {
		tangents, err := exportAnisotropyTangents(m)
		if err != nil {
			return exportGeomKey{}, exportGeomAccessors{}, err
		}
		m.Tangents = tangents
		key.anisotropyTangents = true
	}
	if skin != nil && p.Skin != nil {
		skinJoints, skinWeights = preparePartSkinData(p.Skin)
		key.hasSkin = true
		key.jointsU16 = len(skin.Joints) > 256
		key.skinHash = hashPartSkin(skinJoints, skinWeights)
	}
	if acc, ok := e.geomCache[key]; ok {
		return key, acc, nil
	}

	n := len(m.Positions)
	posBuf := make([]byte, n*12)
	minP := [3]float32{cleanFloat32(m.Positions[0].X), cleanFloat32(m.Positions[0].Y), cleanFloat32(m.Positions[0].Z)}
	maxP := minP
	for i, pt := range m.Positions {
		x, y, z := cleanFloat32(pt.X), cleanFloat32(pt.Y), cleanFloat32(pt.Z)
		if x < minP[0] {
			minP[0] = x
		}
		if y < minP[1] {
			minP[1] = y
		}
		if z < minP[2] {
			minP[2] = z
		}
		if x > maxP[0] {
			maxP[0] = x
		}
		if y > maxP[1] {
			maxP[1] = y
		}
		if z > maxP[2] {
			maxP[2] = z
		}
		binary.LittleEndian.PutUint32(posBuf[i*12+0:], math.Float32bits(x))
		binary.LittleEndian.PutUint32(posBuf[i*12+4:], math.Float32bits(y))
		binary.LittleEndian.PutUint32(posBuf[i*12+8:], math.Float32bits(z))
	}
	posAcc := e.addGeometryAccessor(exportGLTFAccessor{
		ComponentType: int(gltf.ComponentFloat),
		Count:         n,
		Type:          string(gltf.AccessorVec3),
		Min:           []float32{minP[0], minP[1], minP[2]},
		Max:           []float32{maxP[0], maxP[1], maxP[2]},
	}, posBuf, 34962, 0) // ARRAY_BUFFER

	attrs := map[string]int{"POSITION": posAcc}

	if len(m.Normals) == n {
		nrmBuf := make([]byte, n*12)
		for i, nrm := range m.Normals {
			nrm = normalizeExportVec3(nrm, math3d.Vec3{Y: 1})
			binary.LittleEndian.PutUint32(nrmBuf[i*12+0:], math.Float32bits(cleanFloat32(nrm.X)))
			binary.LittleEndian.PutUint32(nrmBuf[i*12+4:], math.Float32bits(cleanFloat32(nrm.Y)))
			binary.LittleEndian.PutUint32(nrmBuf[i*12+8:], math.Float32bits(cleanFloat32(nrm.Z)))
		}
		attrs["NORMAL"] = e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec3),
		}, nrmBuf, 34962, 0)
	}

	if len(m.UVs) == n {
		uvBuf := make([]byte, n*8)
		for i, uv := range m.UVs {
			binary.LittleEndian.PutUint32(uvBuf[i*8+0:], math.Float32bits(cleanFloat32(uv.X)))
			binary.LittleEndian.PutUint32(uvBuf[i*8+4:], math.Float32bits(cleanFloat32(uv.Y)))
		}
		attrs["TEXCOORD_0"] = e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec2),
		}, uvBuf, 34962, 0)
	}

	// glTF requires TEXCOORD_n sets to be numbered from 0, so the second UV set is written only beside the first and each extra set only after every lower one; exportDrawableLevelMesh reports the sets left out.
	if len(m.UVs) == n && len(m.UV2s) == n {
		uv2Buf := make([]byte, n*8)
		for i, uv := range m.UV2s {
			binary.LittleEndian.PutUint32(uv2Buf[i*8+0:], math.Float32bits(cleanFloat32(uv.X)))
			binary.LittleEndian.PutUint32(uv2Buf[i*8+4:], math.Float32bits(cleanFloat32(uv.Y)))
		}
		attrs["TEXCOORD_1"] = e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec2),
		}, uv2Buf, 34962, 0)
	}
	e.exportExtraUVs(&m, attrs)

	if len(m.Tangents) == n {
		tanBuf := make([]byte, n*16)
		for i, t := range m.Tangents {
			v := normalizeExportVec3(math3d.Vec3{X: t.X, Y: t.Y, Z: t.Z}, math3d.Vec3{X: 1})
			w := float32(1)
			if t.W < 0 {
				w = -1
			}
			binary.LittleEndian.PutUint32(tanBuf[i*16+0:], math.Float32bits(cleanFloat32(v.X)))
			binary.LittleEndian.PutUint32(tanBuf[i*16+4:], math.Float32bits(cleanFloat32(v.Y)))
			binary.LittleEndian.PutUint32(tanBuf[i*16+8:], math.Float32bits(cleanFloat32(v.Z)))
			binary.LittleEndian.PutUint32(tanBuf[i*16+12:], math.Float32bits(w))
		}
		attrs["TANGENT"] = e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec4),
		}, tanBuf, 34962, 0)
	}

	if len(colors) == n {
		colBuf := make([]byte, n*16)
		for i, c := range colors {
			binary.LittleEndian.PutUint32(colBuf[i*16+0:], math.Float32bits(cleanFloat32(c.X)))
			binary.LittleEndian.PutUint32(colBuf[i*16+4:], math.Float32bits(cleanFloat32(c.Y)))
			binary.LittleEndian.PutUint32(colBuf[i*16+8:], math.Float32bits(cleanFloat32(c.Z)))
			binary.LittleEndian.PutUint32(colBuf[i*16+12:], math.Float32bits(cleanFloat32(c.W)))
		}
		attrs["COLOR_0"] = e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec4),
		}, colBuf, 34962, 0)
	}
	e.exportExtraColors(&m, len(colors) == n, attrs)

	e.exportCustomAttributes(&m, attrs)

	if key.hasSkin {
		// Quantize weights before JOINTS_0 is written: a weight that rounds to 0 clears its joint index, as preparePartSkinData does for zero float weights, so no joint is used with zero weight (the validator's ACCESSOR_JOINTS_USED_ZERO_WEIGHT).
		var qTotal uint32
		switch e.opts.WeightFormat {
		case WeightUnsignedByte:
			qTotal = math.MaxUint8
		case WeightUnsignedShort:
			qTotal = math.MaxUint16
		}
		var qWeights [][4]uint32
		if qTotal > 0 {
			qWeights = make([][4]uint32, n)
			for i, w := range skinWeights {
				q := quantizeSkinWeights(w, qTotal)
				for k := range 4 {
					if q[k] == 0 {
						skinJoints[i][k] = 0
					}
				}
				qWeights[i] = q
			}
		}

		var jointBuf []byte
		jointCompType := int(gltf.ComponentUnsignedByte)
		if key.jointsU16 {
			jointCompType = int(gltf.ComponentUnsignedShort)
			jointBuf = make([]byte, n*8)
			for i, js := range skinJoints {
				binary.LittleEndian.PutUint16(jointBuf[i*8+0:], js[0])
				binary.LittleEndian.PutUint16(jointBuf[i*8+2:], js[1])
				binary.LittleEndian.PutUint16(jointBuf[i*8+4:], js[2])
				binary.LittleEndian.PutUint16(jointBuf[i*8+6:], js[3])
			}
		} else {
			jointBuf = make([]byte, n*4)
			for i, js := range skinJoints {
				jointBuf[i*4+0] = byte(js[0])
				jointBuf[i*4+1] = byte(js[1])
				jointBuf[i*4+2] = byte(js[2])
				jointBuf[i*4+3] = byte(js[3])
			}
		}
		attrs["JOINTS_0"] = e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: jointCompType,
			Count:         n,
			Type:          string(gltf.AccessorVec4),
		}, jointBuf, 34962, 0)

		var weightBuf []byte
		weightCompType := int(gltf.ComponentFloat)
		switch e.opts.WeightFormat {
		case WeightUnsignedByte:
			weightCompType = int(gltf.ComponentUnsignedByte)
			weightBuf = make([]byte, n*4)
			for i, q := range qWeights {
				for k := range 4 {
					weightBuf[i*4+k] = byte(q[k])
				}
			}
		case WeightUnsignedShort:
			weightCompType = int(gltf.ComponentUnsignedShort)
			weightBuf = make([]byte, n*8)
			for i, q := range qWeights {
				for k := range 4 {
					binary.LittleEndian.PutUint16(weightBuf[i*8+k*2:], uint16(q[k]))
				}
			}
		default:
			weightBuf = make([]byte, n*16)
			for i, w := range skinWeights {
				binary.LittleEndian.PutUint32(weightBuf[i*16+0:], math.Float32bits(w.X))
				binary.LittleEndian.PutUint32(weightBuf[i*16+4:], math.Float32bits(w.Y))
				binary.LittleEndian.PutUint32(weightBuf[i*16+8:], math.Float32bits(w.Z))
				binary.LittleEndian.PutUint32(weightBuf[i*16+12:], math.Float32bits(w.W))
			}
		}
		attrs["WEIGHTS_0"] = e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: weightCompType,
			Count:         n,
			Type:          string(gltf.AccessorVec4),
			Normalized:    weightCompType != int(gltf.ComponentFloat),
		}, weightBuf, 34962, 0)
	}

	var idxAccPtr *int
	if len(m.Indices) > 0 {
		var idxBuf []byte
		idxCompType := int(gltf.ComponentUnsignedInt)
		// Keep index 0xFFFF unused per glTF 2.0 / WebGL 2 primitive restart rule.
		if n <= math.MaxUint16 {
			idxCompType = int(gltf.ComponentUnsignedShort)
			idxBuf = make([]byte, len(m.Indices)*2)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint16(idxBuf[i*2:], uint16(idx))
			}
		} else {
			idxBuf = make([]byte, len(m.Indices)*4)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint32(idxBuf[i*4:], idx)
			}
		}
		idxAcc := e.addGeometryAccessor(exportGLTFAccessor{
			ComponentType: idxCompType,
			Count:         len(m.Indices),
			Type:          string(gltf.AccessorScalar),
		}, idxBuf, 34963, 0) // ELEMENT_ARRAY_BUFFER
		idxAccPtr = &idxAcc
	}

	acc := exportGeomAccessors{attrs: attrs, indices: idxAccPtr}
	if len(faces) > 0 {
		acc.extras = map[string]any{gltf.ExtrasFaces: faces}
	}
	if morph {
		acc.targets = e.exportMorphTargets(mm, n, attrs)
	}
	e.geomCache[key] = acc
	return key, acc, nil
}

// drawableMorphExportable reports whether d's morph targets can be written as glTF primitive targets: every part has a render3d.MorphMesh with the drawable's target count and its base still matches the part's vertices. A drawable with morph targets that cannot be written is recorded as "morph_targets" and exported at its evaluated shape.
func (e *glbExporter) drawableMorphExportable(d *Drawable) bool {
	n := len(d.morphWeights)
	if n == 0 {
		return false
	}
	if reason := partsMorphUnexportable(d.Parts, n); reason != "" {
		e.addSkip("morph_targets", d.Object, reason)
		return false
	}
	return true
}

// lodMorphExportable reports whether the parts of LOD level level of d, from lodLevelParts, can carry d's morph targets the way drawableMorphExportable requires of its parts. A level that cannot, while the drawable's own targets are written, is recorded as "lod_morph_targets" and exported at its built shape, so the loss of expressions on that level is visible; a drawable whose own targets cannot be written was already recorded as "morph_targets".
func (e *glbExporter) lodMorphExportable(d *Drawable, parts []Part, level int) bool {
	n := len(d.morphWeights)
	if n == 0 || partsMorphUnexportable(d.Parts, n) != "" {
		return false
	}
	if reason := partsMorphUnexportable(parts, n); reason != "" {
		e.addSkip("lod_morph_targets", d.Object, fmt.Sprintf("LOD %d: %s", level, reason))
		return false
	}
	return true
}

// partsMorphUnexportable returns why parts cannot be written with n shared glTF morph targets, or "" when every part has a render3d.MorphMesh with n targets whose base still matches the part's vertices.
func partsMorphUnexportable(parts []Part, n int) string {
	for pi := range parts {
		p := &parts[pi]
		switch {
		case p.morph == nil:
			return fmt.Sprintf("part %d has no morph targets, but glTF gives every primitive of a mesh the same targets", pi)
		case len(p.morph.Targets) != n:
			return fmt.Sprintf("part %d has %d morph targets, want %d", pi, len(p.morph.Targets), n)
		case len(p.morph.Base.Positions) != len(p.Mesh.Positions):
			return fmt.Sprintf("part %d has %d vertices but its morph base has %d (expanded after build)", pi, len(p.Mesh.Positions), len(p.morph.Base.Positions))
		}
	}
	return ""
}

// exportMorphTargets writes each target of mm as POSITION (with the min and max glTF requires), NORMAL and, when mm morphs its base tangents (which exportPartGeometry then writes as the base TANGENT), TANGENT delta accessors for n vertices, and as TEXCOORD_n and COLOR_n delta accessors for each UV and color set it has deltas for that the primitive writes in attrs, since glTF lets a target displace only attributes its primitive has (#5003); a target with no deltas gets a zero POSITION delta, since a glTF target needs an attribute. An accessor is sparse when that form takes fewer bytes than the dense one (12 per vertex for a VEC3, 8 for a VEC2, 16 for a VEC4): it has no bufferView, so its other elements are zero, and lists the non-zero ones by vertex index, the value bytes plus a 2-byte index each (4 past 65,535 vertices) with the index view padded to 4 bytes, so a target moving up to about 6/7 of a small mesh, or 3/4 of a large one, is smaller sparse (#3886, #4110). Face rigs, where each target moves a small region, and smear ghosts, which move most but not all of a part, need it to stay small. A tie stays dense, which importers read more simply. Byte-identical delta arrays share one accessor across targets and primitives (addMorphDeltaAccessor).
func (e *glbExporter) exportMorphTargets(mm *render3d.MorphMesh, n int, baseAttrs map[string]int) []map[string]int {
	// deltaAccessor writes n elements of comps floats each, element i being vals[i*comps:(i+1)*comps].
	deltaAccessor := func(vals []float32, comps int, typ gltf.AccessorType, bounds bool) int {
		elemSize := comps * 4
		var minV, maxV []float32
		if bounds {
			minV, maxV = make([]float32, comps), make([]float32, comps)
		}
		var moved []int
		for i := range n {
			elem := vals[i*comps : (i+1)*comps]
			nonZero := false
			for c, v := range elem {
				v = cleanFloat32(v)
				if bounds {
					if i == 0 {
						minV[c], maxV[c] = v, v
					}
					minV[c], maxV[c] = min(minV[c], v), max(maxV[c], v)
				}
				if v != 0 {
					nonZero = true
				}
			}
			if nonZero {
				moved = append(moved, i)
			}
		}
		putElem := func(buf []byte, i int) {
			for c, v := range vals[i*comps : (i+1)*comps] {
				binary.LittleEndian.PutUint32(buf[c*4:], math.Float32bits(cleanFloat32(v)))
			}
		}
		acc := exportGLTFAccessor{
			BufferView:    -1,
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(typ),
			Min:           minV,
			Max:           maxV,
		}
		var dense, idx, valBytes []byte
		idxType, idxSize := gltf.ComponentUnsignedShort, 2
		if n > math.MaxUint16 {
			idxType, idxSize = gltf.ComponentUnsignedInt, 4
		}
		// Both forms start at a 4-byte boundary and the values end on one, so the only padding they differ by is after the sparse indices.
		sparseBytes := (len(moved)*idxSize+3)&^3 + len(moved)*elemSize
		switch {
		case sparseBytes >= n*elemSize:
			dense = make([]byte, n*elemSize)
			for i := range n {
				putElem(dense[i*elemSize:], i)
			}
		case len(moved) > 0:
			// glTF requires a sparse accessor to list at least one element; an all-zero one lists none and has no sparse.
			idx = make([]byte, len(moved)*idxSize)
			valBytes = make([]byte, len(moved)*elemSize)
			for k, i := range moved {
				if idxSize == 2 {
					binary.LittleEndian.PutUint16(idx[k*2:], uint16(i))
				} else {
					binary.LittleEndian.PutUint32(idx[k*4:], uint32(i))
				}
				putElem(valBytes[k*elemSize:], i)
			}
			acc.Sparse = &exportGLTFAccessorSparse{Count: len(moved)}
			acc.Sparse.Indices.ComponentType = int(idxType)
		}
		return e.addMorphDeltaAccessor(acc, dense, idx, valBytes)
	}
	vec3Accessor := func(vs []math3d.Vec3, bounds bool) int {
		vals := make([]float32, 0, 3*len(vs))
		for _, v := range vs {
			vals = append(vals, v.X, v.Y, v.Z)
		}
		return deltaAccessor(vals, 3, gltf.AccessorVec3, bounds)
	}
	tangents := hasTangentDeltas(mm)
	uvSets, colorSets := morphUVSets(mm), morphColorSets(mm)
	targets := make([]map[string]int, len(mm.Targets))
	for ti, t := range mm.Targets {
		attrs := make(map[string]int, 3)
		if len(t.Positions) == n {
			attrs["POSITION"] = vec3Accessor(t.Positions, true)
		}
		if len(t.Normals) == n {
			attrs["NORMAL"] = vec3Accessor(t.Normals, false)
		}
		if tangents && len(t.Tangents) == n {
			attrs["TANGENT"] = vec3Accessor(t.Tangents, false)
		}
		for set := range min(uvSets, len(t.TexCoords)) {
			name := fmt.Sprintf("TEXCOORD_%d", set)
			if _, ok := baseAttrs[name]; ok && len(t.TexCoords[set]) == n {
				vals := make([]float32, 0, 2*n)
				for _, v := range t.TexCoords[set] {
					vals = append(vals, v.X, v.Y)
				}
				attrs[name] = deltaAccessor(vals, 2, gltf.AccessorVec2, false)
			}
		}
		for set := range min(colorSets, len(t.Colors)) {
			name := fmt.Sprintf("COLOR_%d", set)
			if _, ok := baseAttrs[name]; ok && len(t.Colors[set]) == n {
				vals := make([]float32, 0, 4*n)
				for _, v := range t.Colors[set] {
					vals = append(vals, v.X, v.Y, v.Z, v.W)
				}
				attrs[name] = deltaAccessor(vals, 4, gltf.AccessorVec4, false)
			}
		}
		if len(attrs) == 0 {
			attrs["POSITION"] = vec3Accessor(make([]math3d.Vec3, n), true)
		}
		targets[ti] = attrs
	}
	return targets
}

func preparePartSkinData(ps *PartSkin) ([][4]uint16, []math3d.Vec4) {
	n := len(ps.Joints)
	joints := make([][4]uint16, n)
	weights := make([]math3d.Vec4, n)
	for i := range n {
		w := ps.Weights[i]
		sum := float64(w.X) + float64(w.Y) + float64(w.Z) + float64(w.W)
		if math.Abs(sum-1) > 1e-5 {
			w = render3d.NormalizeSkinWeights(w)
		}
		w = math3d.Vec4{
			X: cleanFloat32(w.X),
			Y: cleanFloat32(w.Y),
			Z: cleanFloat32(w.Z),
			W: cleanFloat32(w.W),
		}
		js := ps.Joints[i]
		if w.X == 0 {
			js[0] = 0
		}
		if w.Y == 0 {
			js[1] = 0
		}
		if w.Z == 0 {
			js[2] = 0
		}
		if w.W == 0 {
			js[3] = 0
		}
		joints[i] = js
		weights[i] = w
	}
	return joints, weights
}

// quantizeSkinWeights scales w to integers that sum to exactly total by the largest-remainder rule: each clamped, renormalized weight is floored and the units left over go to the largest fractional parts, ties to the lower component, so the integers still sum to 1 once normalized. A vertex with no positive finite weight gets total on its first component, as render3d.NormalizeSkinWeights binds it.
func quantizeSkinWeights(w math3d.Vec4, total uint32) [4]uint32 {
	ws := [4]float64{float64(w.X), float64(w.Y), float64(w.Z), float64(w.W)}
	var sum float64
	for k, v := range ws {
		if !(v > 0) || math.IsInf(v, 1) {
			ws[k] = 0
		}
		sum += ws[k]
	}
	var q [4]uint32
	if !(sum > 0) {
		q[0] = total
		return q
	}
	var frac [4]float64
	left := total
	for k, v := range ws {
		scaled := v / sum * float64(total)
		f := min(math.Floor(scaled), float64(left))
		q[k] = uint32(f)
		frac[k] = scaled - f
		left -= q[k]
	}
	for ; left > 0; left-- {
		best := 0
		for k := 1; k < 4; k++ {
			if frac[k] > frac[best] {
				best = k
			}
		}
		q[best]++
		frac[best] = -1
	}
	return q
}

func hashPartSkin(joints [][4]uint16, weights []math3d.Vec4) [32]byte {
	h := sha256.New()
	var buf [24]byte
	for i := range joints {
		js := joints[i]
		w := weights[i]
		binary.LittleEndian.PutUint16(buf[0:2], js[0])
		binary.LittleEndian.PutUint16(buf[2:4], js[1])
		binary.LittleEndian.PutUint16(buf[4:6], js[2])
		binary.LittleEndian.PutUint16(buf[6:8], js[3])
		binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(w.X))
		binary.LittleEndian.PutUint32(buf[12:16], math.Float32bits(w.Y))
		binary.LittleEndian.PutUint32(buf[16:20], math.Float32bits(w.Z))
		binary.LittleEndian.PutUint32(buf[20:24], math.Float32bits(w.W))
		_, _ = h.Write(buf[:])
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func partColor0(p *Part) ([]math3d.Vec4, error) {
	n := len(p.Mesh.Positions)
	if len(p.VertexColors) > 0 {
		if len(p.VertexColors) != n {
			return nil, fmt.Errorf("vertex colors length %d does not match %d positions", len(p.VertexColors), n)
		}
		for i, c := range p.VertexColors {
			if !isFinite(c.X) || !isFinite(c.Y) || !isFinite(c.Z) || !isFinite(c.W) {
				return nil, fmt.Errorf("vertex color %d is not finite", i)
			}
			if c.X < 0 || c.Y < 0 || c.Z < 0 || c.W < 0 {
				return nil, fmt.Errorf("vertex color %d has negative component", i)
			}
		}
		return p.VertexColors, nil
	}
	if len(p.Mesh.LinearColors) > 0 {
		if len(p.Mesh.LinearColors) != n {
			return nil, fmt.Errorf("linear colors length %d does not match %d positions", len(p.Mesh.LinearColors), n)
		}
		for i, c := range p.Mesh.LinearColors {
			if !isFinite(c.X) || !isFinite(c.Y) || !isFinite(c.Z) || !isFinite(c.W) {
				return nil, fmt.Errorf("linear color %d is not finite", i)
			}
			if c.X < 0 || c.Y < 0 || c.Z < 0 || c.W < 0 {
				return nil, fmt.Errorf("linear color %d has negative component", i)
			}
		}
		return p.Mesh.LinearColors, nil
	}
	if len(p.Mesh.Colors) > 0 {
		out := make([]math3d.Vec4, len(p.Mesh.Colors))
		for i, c := range p.Mesh.Colors {
			r, g, bl, a := c.Components()
			out[i] = math3d.Vec4{
				X: srgbToLinear(r),
				Y: srgbToLinear(g),
				Z: srgbToLinear(bl),
				W: float32(a),
			}
		}
		return out, nil
	}
	return nil, nil
}

// hashMorphMesh hashes the base positions and normals, the base tangents when targets morph them, the base UV and color sets targets have deltas for, and the target deltas of mm, the geometry ExportGLB writes for a part with morph targets.
func hashMorphMesh(mm *render3d.MorphMesh) [32]byte {
	h := sha256.New()
	var buf [12]byte
	vec3s := func(tag byte, vs []math3d.Vec3) {
		_, _ = h.Write([]byte{tag})
		binary.LittleEndian.PutUint32(buf[0:4], uint32(len(vs)))
		_, _ = h.Write(buf[:4])
		for _, v := range vs {
			binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(v.X)))
			binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(cleanFloat32(v.Y)))
			binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(cleanFloat32(v.Z)))
			_, _ = h.Write(buf[:])
		}
	}
	vec3s('p', mm.Base.Positions)
	vec3s('n', mm.Base.Normals)
	if hasTangentDeltas(mm) {
		_, _ = h.Write([]byte{'t'})
		var tb [16]byte
		for _, t := range mm.Base.Tangents {
			binary.LittleEndian.PutUint32(tb[0:4], math.Float32bits(cleanFloat32(t.X)))
			binary.LittleEndian.PutUint32(tb[4:8], math.Float32bits(cleanFloat32(t.Y)))
			binary.LittleEndian.PutUint32(tb[8:12], math.Float32bits(cleanFloat32(t.Z)))
			binary.LittleEndian.PutUint32(tb[12:16], math.Float32bits(cleanFloat32(t.W)))
			_, _ = h.Write(tb[:])
		}
		for _, t := range mm.Targets {
			vec3s('T', t.Tangents)
		}
	}
	for _, t := range mm.Targets {
		vec3s('P', t.Positions)
		vec3s('N', t.Normals)
	}
	// UV and color deltas, and the base sets exportPartGeometry writes for them, are hashed only when a target has some, so other morphs keep their keys.
	floats := func(tag byte, set int, vs []float32) {
		_, _ = h.Write([]byte{tag})
		binary.LittleEndian.PutUint32(buf[0:4], uint32(set))
		binary.LittleEndian.PutUint32(buf[4:8], uint32(len(vs)))
		_, _ = h.Write(buf[:8])
		for _, v := range vs {
			binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(v)))
			_, _ = h.Write(buf[:4])
		}
	}
	vec2s := func(tag byte, set int, vs []math3d.Vec2) {
		f := make([]float32, 0, 2*len(vs))
		for _, v := range vs {
			f = append(f, v.X, v.Y)
		}
		floats(tag, set, f)
	}
	vec4s := func(tag byte, set int, vs []math3d.Vec4) {
		f := make([]float32, 0, 4*len(vs))
		for _, v := range vs {
			f = append(f, v.X, v.Y, v.Z, v.W)
		}
		floats(tag, set, f)
	}
	for set := range morphUVSets(mm) {
		vec2s('u', set, meshUVSet(&mm.Base, set))
		for _, t := range mm.Targets {
			if set < len(t.TexCoords) {
				vec2s('U', set, t.TexCoords[set])
			} else {
				vec2s('U', set, nil)
			}
		}
	}
	for set := range morphColorSets(mm) {
		if set == 0 {
			vec4s('c', set, mm.Base.LinearColors)
		} else {
			vec4s('c', set, meshExtraColorSet(&mm.Base, set))
		}
		for _, t := range mm.Targets {
			if set < len(t.Colors) {
				vec4s('C', set, t.Colors[set])
			} else {
				vec4s('C', set, nil)
			}
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func hashFaces(faces []uint32) [32]byte {
	buf := make([]byte, 0, 4*len(faces))
	for _, n := range faces {
		buf = binary.LittleEndian.AppendUint32(buf, n)
	}
	return sha256.Sum256(buf)
}

func hashVec4Slice(vs []math3d.Vec4) [32]byte {
	h := sha256.New()
	var buf [16]byte
	for _, v := range vs {
		binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(v.X)))
		binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(cleanFloat32(v.Y)))
		binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(cleanFloat32(v.Z)))
		binary.LittleEndian.PutUint32(buf[12:16], math.Float32bits(cleanFloat32(v.W)))
		_, _ = h.Write(buf[:])
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// exportVariantMappings writes the materials of p's KHR_materials_variants variants and returns the primitive's mappings, one per exported material in the order of its first variant, or nil when p has no variants.
func (e *glbExporter) exportVariantMappings(n *scene3d.Node, p *Part) ([]exportGLTFVariantMapping, error) {
	if len(p.Variants) == 0 {
		return nil, nil
	}
	variants := slices.Clone(p.Variants)
	slices.SortStableFunc(variants, func(a, b PartVariant) int { return cmp.Compare(a.Variant, b.Variant) })
	var out []exportGLTFVariantMapping
	byMaterial := make(map[int]int, len(variants))
	for i := range variants {
		v := &variants[i]
		if v.Variant < 0 || v.Variant >= len(e.built.Variants) {
			return nil, fmt.Errorf("variant %d is out of range for %d Built.Variants", v.Variant, len(e.built.Variants))
		}
		if i > 0 && variants[i-1].Variant == v.Variant {
			return nil, fmt.Errorf("variant %d (%q) is mapped more than once", v.Variant, e.built.Variants[v.Variant].Name)
		}
		matIdx, err := e.exportMaterial(n, v.MaterialID, v.Material, v.MaterialExportName())
		if err != nil {
			return nil, fmt.Errorf("variant %d (%q): %w", v.Variant, e.built.Variants[v.Variant].Name, err)
		}
		if k, ok := byMaterial[matIdx]; ok {
			out[k].Variants = append(out[k].Variants, v.Variant)
			continue
		}
		byMaterial[matIdx] = len(out)
		out = append(out, exportGLTFVariantMapping{Material: matIdx, Variants: []int{v.Variant}})
	}
	e.variantsUsed = true
	e.extUsed[extMaterialsVariants] = true
	return out, nil
}

// exportMaterialKey is a material as an object's color makes it: its MaterialID and the linear color objectColor gives, white for none.
type exportMaterialKey struct {
	id    uint32
	color math3d.Vec3
}

// uncolored is the object color that leaves a material as it is.
var uncolored = math3d.Vec3{X: 1, Y: 1, Z: 1}

// exportMaterialCopy is one of the materials written for a MaterialID: its index and the object color it carries, white for none.
type exportMaterialCopy struct {
	index int
	color math3d.Vec3
}

// colored is m with the color of the object that owns node n multiplied into its base color, as the renderer draws it, under a name that says so, and the key the two share.
func colored(n *scene3d.Node, id uint32, m Material, name string) (Material, string, exportMaterialKey) {
	c, ok := objectColor(n)
	if !ok {
		return m, name, exportMaterialKey{id, uncolored}
	}
	m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z = m.BaseColor.X*c.X, m.BaseColor.Y*c.Y, m.BaseColor.Z*c.Z
	to := func(v float32) int { return int(math.Round(255 * float64(render3d.LinearToSRGBChannel(v)))) }
	return m, fmt.Sprintf("%s_%02x%02x%02x", name, to(c.X), to(c.Y), to(c.Z)), exportMaterialKey{id, c}
}

// exportMaterial writes m, the material with MaterialID id, in the color of the object that owns node n under a unique form of baseName, once for each color, and returns its index.
func (e *glbExporter) exportMaterial(n *scene3d.Node, id uint32, m Material, baseName string) (int, error) {
	m, baseName, key := colored(n, id, m, baseName)
	if idx, ok := e.matCache[key]; ok {
		return idx, nil
	}
	idx, err := e.writeMaterial(m, baseName)
	if err != nil {
		return -1, err
	}
	e.matCache[key] = idx
	e.matCopies[id] = append(e.matCopies[id], exportMaterialCopy{idx, key.color})
	return idx, nil
}

// materialIndex returns the index of the material with MaterialID id, the one without an object's color when it is written, else the first.
func (e *glbExporter) materialIndex(id uint32) (int, bool) {
	if idx, ok := e.matCache[exportMaterialKey{id, uncolored}]; ok {
		return idx, true
	}
	if c := e.matCopies[id]; len(c) > 0 {
		return c[0].index, true
	}
	return -1, false
}

// materialPointers returns p, a track on the material with MaterialID id, once for each material written for it, a track of the base color in the object color of each.
func (e *glbExporter) materialPointers(p *GLBPointerChannel, id uint32, path string) []*GLBPointerChannel {
	var out []*GLBPointerChannel
	for _, c := range e.matCopies[id] {
		q := *p
		q.Pointer = "/materials/" + strconv.Itoa(c.index) + "/" + path
		if path == "pbrMetallicRoughness/baseColorFactor" && len(p.Values)%4 == 0 && c.color != uncolored {
			q.Values = slices.Clone(p.Values)
			for i := 0; i < len(q.Values); i += 4 {
				q.Values[i], q.Values[i+1], q.Values[i+2] = q.Values[i]*c.color.X, q.Values[i+1]*c.color.Y, q.Values[i+2]*c.color.Z
			}
		}
		out = append(out, &q)
	}
	return out
}

func (e *glbExporter) writeMaterial(m Material, baseName string) (int, error) {
	name := e.uniqueMaterialName(baseName)
	if err := validateExportMaterial(m, name); err != nil {
		return -1, err
	}

	gm := exportGLTFMaterial{
		Name: name,
		PBRMetallicRoughness: exportGLTFPBR{
			BaseColorFactor: [4]float32{
				cleanFloat32(m.BaseColor.X),
				cleanFloat32(m.BaseColor.Y),
				cleanFloat32(m.BaseColor.Z),
				cleanFloat32(m.BaseColor.W),
			},
			MetallicFactor:  cleanFloat32(m.Metallic),
			RoughnessFactor: cleanFloat32(m.Roughness),
		},
		DoubleSided: m.DoubleSided,
	}
	if layer := render3d.ClampDepthLayer(m.DepthLayer); layer != 0 {
		gm.Extras = &exportGLTFMaterialExtras{DepthLayer: layer}
	}
	if e.opts.ResourceExtras && writesExtras([]byte(m.Extras)) {
		extras, err := exportExtras(fmt.Sprintf("material %q", name), json.RawMessage(m.Extras), gm.Extras)
		if err != nil {
			return -1, err
		}
		gm.Extras = extras
	}

	em := [3]float32{cleanFloat32(m.Emissive.X), cleanFloat32(m.Emissive.Y), cleanFloat32(m.Emissive.Z)}
	if em != [3]float32{0, 0, 0} {
		maxComp := max(em[0], max(em[1], em[2]))
		if maxComp > 1 {
			normEm := [3]float32{
				cleanFloat32(em[0] / maxComp),
				cleanFloat32(em[1] / maxComp),
				cleanFloat32(em[2] / maxComp),
			}
			gm.EmissiveFactor = &normEm
			gm.Extensions = withExtension(gm.Extensions, "KHR_materials_emissive_strength", exportGLTFEmissiveStrength{
				EmissiveStrength: maxComp,
			})
			e.extUsed["KHR_materials_emissive_strength"] = true
		} else {
			gm.EmissiveFactor = &em
		}
	}

	switch m.AlphaMode {
	case render3d.AlphaOpaque:
		// Default in glTF 2.0; omit alphaMode and alphaCutoff.
	case render3d.AlphaMask:
		gm.AlphaMode = string(gltf.AlphaMask)
		cutoff := cleanFloat32(m.AlphaCutoff)
		gm.AlphaCutoff = &cutoff
	case render3d.AlphaBlend:
		gm.AlphaMode = string(gltf.AlphaBlend)
	}

	uvNorm := m.UVTransform.Normalized()
	uvRot := cleanFloat32(m.UVRotation)
	if uvRot == 0 {
		uvRot = cleanFloat32(uvNorm.Rotation)
	}
	uvTexCoord := m.UVTexCoord
	hasUVTransform := uvNorm.Scale != [2]float32{1, 1} || uvNorm.Offset != [2]float32{0, 0} || uvRot != 0 || uvTexCoord != 0
	if !hasUVTransform && !m.SlotUVs.BaseColor.IsIdentity() && m.SlotUVs.BaseColor.Transform.Center == (math3d.Vec2{}) {
		sb := m.SlotUVs.BaseColor.Sanitized()
		uvNorm = sb.Transform.Normalized()
		uvRot = cleanFloat32(uvNorm.Rotation)
		uvTexCoord = int(sb.UVSet)
		hasUVTransform = uvNorm.Scale != [2]float32{1, 1} || uvNorm.Offset != [2]float32{0, 0} || uvRot != 0 || uvTexCoord != 0
	}
	materialUV := func() exportGLTFTextureUV {
		return e.textureUV(uvNorm.Offset, uvNorm.Scale, uvRot, uvTexCoord)
	}

	// slotUV returns the UV set and transform of a core texture whose own UVs are slot: the material's when slot sets none, or when it turns about a Center, which glTF cannot write.
	resolvedUVs := resolveMaterialSlotUVs(&m)
	slotUV := func(slot, resolved render3d.TextureUV) exportGLTFTextureUV {
		if slot.Sanitized().IsIdentity() && m.SlotUVs.BaseColor.Sanitized().IsIdentity() || resolved.Transform.Center != (math3d.Vec2{}) {
			return materialUV()
		}
		n := resolved.Transform.Normalized()
		return e.textureUV(n.Offset, n.Scale, n.Rotation, int(resolved.UVSet))
	}

	// lobeUV returns the UV set and transform Renderer samples the extension texture of slot at: its own when the material has LobeUVs, and the base color texture's otherwise.
	lobeUV := func(slot int) exportGLTFTextureUV {
		if _, ok := vertexTextureUV(&m); m.LobeUVs == nil && (!ok || m.UVTexCoord > 1) {
			return materialUV()
		}
		uvs, _ := slotTextureUVs(&m)
		uv := uvs[min(slot, slotUVCount-1)]
		if slot == slotUVCount && m.LobeUVs != nil {
			uv = withoutUVPivot(m.LobeUVs.Anisotropy)
		}
		return e.textureUV(uv.Transform.Offset, uv.Transform.Scale, uv.Transform.Rotation, int(uv.UVSet))
	}

	exportedAnyTex := false
	exportSlot := func(tex *Texture, slotLabel string) (int, bool, error) {
		if tex == nil {
			return -1, false, nil
		}
		if tex.Image == nil && tex.KTX2 == nil && tex.Encoded == nil {
			return -1, false, nil
		}
		texIdx, err := e.exportTexture(tex)
		if err != nil {
			return -1, false, fmt.Errorf("material %q %s: %w", name, slotLabel, err)
		}
		exportedAnyTex = true
		return texIdx, true, nil
	}

	if texIdx, ok, err := exportSlot(m.BaseColorTexture, "base color texture"); err != nil {
		return -1, err
	} else if ok {
		gm.PBRMetallicRoughness.BaseColorTexture = &exportGLTFTextureInfo{
			Index:               texIdx,
			exportGLTFTextureUV: slotUV(m.SlotUVs.BaseColor, resolvedUVs.BaseColor),
		}
	}

	exportedMRTex := false
	if texIdx, ok, err := exportSlot(m.MetallicRoughnessTexture, "metallic-roughness texture"); err != nil {
		return -1, err
	} else if ok {
		gm.PBRMetallicRoughness.MetallicRoughnessTexture = &exportGLTFTextureInfo{
			Index:               texIdx,
			exportGLTFTextureUV: slotUV(m.SlotUVs.MetallicRoughness, resolvedUVs.MetallicRoughness),
		}
		exportedMRTex = true
	}

	if rt := m.RoughnessTexture; rt != nil && !exportedMRTex {
		switch {
		case rt.Image != nil:
			texIdx, err := e.exportTexture(e.roughnessAsMetallicRoughness(rt))
			if err != nil {
				return -1, fmt.Errorf("material %q roughness texture: %w", name, err)
			}
			exportedAnyTex = true
			gm.PBRMetallicRoughness.MetallicRoughnessTexture = &exportGLTFTextureInfo{
				Index:               texIdx,
				exportGLTFTextureUV: slotUV(m.SlotUVs.MetallicRoughness, resolvedUVs.MetallicRoughness),
			}
		case rt.KTX2 != nil:
			dec, err := ktx2.DecodeRGBA(rt.KTX2.Bytes, 0)
			if err != nil {
				return -1, fmt.Errorf("material %q roughness texture: decode KTX2: %w", name, err)
			}
			decoded := &Texture{
				Name:          rt.Name,
				Image:         dec,
				Sampler:       rt.Sampler,
				Mipmaps:       rt.Mipmaps,
				gltfLabel:     rt.gltfLabel,
				gltfImageName: rt.gltfImageName,
			}
			texIdx, err := e.exportTexture(e.roughnessAsMetallicRoughness(decoded))
			if err != nil {
				return -1, fmt.Errorf("material %q roughness texture: %w", name, err)
			}
			exportedAnyTex = true
			gm.PBRMetallicRoughness.MetallicRoughnessTexture = &exportGLTFTextureInfo{
				Index:               texIdx,
				exportGLTFTextureUV: slotUV(m.SlotUVs.MetallicRoughness, resolvedUVs.MetallicRoughness),
			}
		case rt.Encoded != nil && len(rt.Encoded.Bytes) > 0:
			dec, _, err := image.Decode(bytes.NewReader(rt.Encoded.Bytes))
			if err != nil {
				return -1, fmt.Errorf("material %q roughness texture: decode encoded bytes: %w", name, err)
			}
			decoded := &Texture{
				Name:          rt.Name,
				Image:         dec,
				Sampler:       rt.Sampler,
				Mipmaps:       rt.Mipmaps,
				gltfLabel:     rt.gltfLabel,
				gltfImageName: rt.gltfImageName,
			}
			texIdx, err := e.exportTexture(e.roughnessAsMetallicRoughness(decoded))
			if err != nil {
				return -1, fmt.Errorf("material %q roughness texture: %w", name, err)
			}
			exportedAnyTex = true
			gm.PBRMetallicRoughness.MetallicRoughnessTexture = &exportGLTFTextureInfo{
				Index:               texIdx,
				exportGLTFTextureUV: slotUV(m.SlotUVs.MetallicRoughness, resolvedUVs.MetallicRoughness),
			}
		}
	}

	if texIdx, ok, err := exportSlot(m.NormalTexture, "normal texture"); err != nil {
		return -1, err
	} else if ok {
		info := &exportGLTFNormalTextureInfo{
			Index:               texIdx,
			exportGLTFTextureUV: slotUV(m.SlotUVs.Normal, resolvedUVs.Normal),
		}
		if sc := cleanFloat32(m.NormalScale); sc != 1 {
			info.Scale = &sc
		}
		gm.NormalTexture = info
	}

	if texIdx, ok, err := exportSlot(m.OcclusionTexture, "occlusion texture"); err != nil {
		return -1, err
	} else if ok {
		info := &exportGLTFOcclusionTextureInfo{
			Index:               texIdx,
			exportGLTFTextureUV: slotUV(m.SlotUVs.Occlusion, resolvedUVs.Occlusion),
		}
		if st := cleanFloat32(m.OcclusionStrength); st != 1 {
			info.Strength = &st
		}
		gm.OcclusionTexture = info
	}

	if texIdx, ok, err := exportSlot(m.EmissiveTexture, "emissive texture"); err != nil {
		return -1, err
	} else if ok {
		gm.EmissiveTexture = &exportGLTFTextureInfo{
			Index:               texIdx,
			exportGLTFTextureUV: slotUV(m.SlotUVs.Emissive, resolvedUVs.Emissive),
		}
	}

	if m.Transmission > 0 || m.TransmissionTexture != nil {
		// glTF's default transmissionFactor is 0, which would switch a transmission texture off, so the factor is always written.
		tr := exportGLTFTransmission{TransmissionFactor: cleanFloat32(m.Transmission)}
		if texIdx, ok, err := exportSlot(m.TransmissionTexture, "transmission texture"); err != nil {
			return -1, err
		} else if ok {
			tr.TransmissionTexture = &exportGLTFTextureInfo{
				Index:               texIdx,
				exportGLTFTextureUV: lobeUV(slotUVTransmission),
			}
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_transmission", tr)
		e.extUsed["KHR_materials_transmission"] = true
	}
	// lobeSlot exports tex as an extension's texture info, nil when it is nil or has no image/KTX2 payload.
	lobeSlot := func(tex *Texture, slot int, slotLabel string) (*exportGLTFTextureInfo, error) {
		texIdx, ok, err := exportSlot(tex, slotLabel)
		if err != nil || !ok {
			return nil, err
		}
		return &exportGLTFTextureInfo{Index: texIdx, exportGLTFTextureUV: lobeUV(slot)}, nil
	}
	if m.Clearcoat > 0 || m.ClearcoatTexture != nil || m.ClearcoatRoughnessTexture != nil || m.ClearcoatNormalTexture != nil {
		cc := exportGLTFClearcoat{
			ClearcoatFactor:          cleanFloat32(m.Clearcoat),
			ClearcoatRoughnessFactor: cleanFloat32(m.ClearcoatRoughness),
		}
		var err error
		if cc.ClearcoatTexture, err = lobeSlot(m.ClearcoatTexture, slotUVClearcoat, "clearcoat texture"); err != nil {
			return -1, err
		}
		if cc.ClearcoatRoughnessTexture, err = lobeSlot(m.ClearcoatRoughnessTexture, slotUVClearcoatRoughness, "clearcoat roughness texture"); err != nil {
			return -1, err
		}
		if texIdx, ok, err := exportSlot(m.ClearcoatNormalTexture, "clearcoat normal texture"); err != nil {
			return -1, err
		} else if ok {
			info := &exportGLTFNormalTextureInfo{
				Index:               texIdx,
				exportGLTFTextureUV: lobeUV(slotUVClearcoatNormal),
			}
			if sc := cleanFloat32(m.ClearcoatNormalScale); sc != 1 {
				info.Scale = &sc
			}
			cc.ClearcoatNormalTexture = info
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_clearcoat", cc)
		e.extUsed["KHR_materials_clearcoat"] = true
	}
	if m.Sheen.Color != [3]float32{} {
		sh := exportGLTFSheen{
			SheenColorFactor:     [3]float32{cleanFloat32(m.Sheen.Color[0]), cleanFloat32(m.Sheen.Color[1]), cleanFloat32(m.Sheen.Color[2])},
			SheenRoughnessFactor: cleanFloat32(m.Sheen.Roughness),
		}
		var err error
		if sh.SheenColorTexture, err = lobeSlot(m.SheenColorTexture, slotUVSheenColor, "sheen color texture"); err != nil {
			return -1, err
		}
		if sh.SheenRoughnessTexture, err = lobeSlot(m.SheenRoughnessTexture, slotUVSheenRoughness, "sheen roughness texture"); err != nil {
			return -1, err
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_sheen", sh)
		e.extUsed["KHR_materials_sheen"] = true
	}
	if m.Subsurface.Amount > 0 {
		ss := m.Subsurface
		dt := exportGLTFDiffuseTransmission{
			Factor:      ss.Amount,
			ColorFactor: [3]float32{cleanFloat32(ss.Color[0]), cleanFloat32(ss.Color[1]), cleanFloat32(ss.Color[2])},
		}
		var err error
		if dt.Texture, err = lobeSlot(m.SubsurfaceTexture, slotUVSubsurface, "diffuse transmission texture"); err != nil {
			return -1, err
		}
		if dt.ColorTexture, err = lobeSlot(m.SubsurfaceColorTexture, slotUVSubsurfaceColor, "diffuse transmission color texture"); err != nil {
			return -1, err
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_diffuse_transmission", dt)
		e.extUsed["KHR_materials_diffuse_transmission"] = true
	}
	if v := m.Volume; v != (MaterialVolume{}) || (m.Subsurface.Amount > 0 && m.Subsurface.Radius > 0) {
		vol := exportGLTFVolume{}
		if v != (MaterialVolume{}) {
			vol.ThicknessFactor = cleanFloat32(v.ThicknessFactor)
			if !math.IsInf(float64(v.AttenuationDistance), 1) {
				vol.AttenuationDistance = v.AttenuationDistance
			}
			c := v.AttenuationColor
			vol.AttenuationColor = &[3]float32{cleanFloat32(c.X), cleanFloat32(c.Y), cleanFloat32(c.Z)}
		} else {
			vol.ThicknessFactor, vol.AttenuationDistance = m.Subsurface.Radius, m.Subsurface.Radius
		}
		var err error
		if vol.ThicknessTexture, err = lobeSlot(m.ThicknessTexture, slotUVThickness, "thickness texture"); err != nil {
			return -1, err
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_volume", vol)
		e.extUsed["KHR_materials_volume"] = true
	}
	if ior := m.EffectiveIOR(); ior != render3d.DefaultMaterialIOR {
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_ior", exportGLTFIOR{IOR: ior})
		e.extUsed["KHR_materials_ior"] = true
	}
	if sp := m.Specular; sp.Enabled {
		spec := exportGLTFSpecular{
			SpecularFactor:      cleanFloat32(sp.Factor),
			SpecularColorFactor: [3]float32{cleanFloat32(sp.Color.X), cleanFloat32(sp.Color.Y), cleanFloat32(sp.Color.Z)},
		}
		var err error
		if spec.SpecularTexture, err = lobeSlot(m.SpecularTexture, slotUVSpecular, "specular texture"); err != nil {
			return -1, err
		}
		if spec.SpecularColorTexture, err = lobeSlot(m.SpecularColorTexture, slotUVSpecularColor, "specular color texture"); err != nil {
			return -1, err
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_specular", spec)
		e.extUsed["KHR_materials_specular"] = true
	}
	if an := m.Anisotropy; anisotropic(&m) {
		strength, rotation := an.Strength, an.Rotation
		if strength < 0 {
			// Renderer stretches a negative strength's highlight along the bitangent, which glTF writes as the tangent turned a quarter turn.
			strength, rotation = -strength, float32(float64(rotation)+math.Pi/2)
		}
		aniso := exportGLTFAnisotropy{AnisotropyStrength: cleanFloat32(strength), AnisotropyRotation: cleanFloat32(rotation)}
		var err error
		if aniso.AnisotropyTexture, err = lobeSlot(m.AnisotropyTexture, slotUVCount, "anisotropy texture"); err != nil {
			return -1, err
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_anisotropy", aniso)
		e.extUsed["KHR_materials_anisotropy"] = true
	}
	if ir := m.Iridescence; ir != (MaterialIridescence{}) || m.IridescenceTexture != nil || m.IridescenceThicknessTexture != nil {
		irid := exportGLTFIridescence{
			IridescenceFactor:           cleanFloat32(ir.Factor),
			IridescenceIOR:              cleanFloat32(ir.IOR),
			IridescenceThicknessMinimum: cleanFloat32(ir.ThicknessMinimum),
			IridescenceThicknessMaximum: cleanFloat32(ir.ThicknessMaximum),
		}
		var err error
		if irid.IridescenceTexture, err = lobeSlot(m.IridescenceTexture, slotUVIridescence, "iridescence texture"); err != nil {
			return -1, err
		}
		if irid.IridescenceThicknessTexture, err = lobeSlot(m.IridescenceThicknessTexture, slotUVIridescenceThickness, "iridescence thickness texture"); err != nil {
			return -1, err
		}
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_iridescence", irid)
		e.extUsed["KHR_materials_iridescence"] = true
	}
	if m.Dispersion > 0 {
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_dispersion", exportGLTFDispersion{Dispersion: m.Dispersion})
		e.extUsed["KHR_materials_dispersion"] = true
	}
	if m.Unlit {
		gm.Extensions = withExtension(gm.Extensions, "KHR_materials_unlit", struct{}{})
		e.extUsed["KHR_materials_unlit"] = true
	}

	if hasUVTransform && !exportedAnyTex {
		e.addSkip("uv_transform", name, "material UV transform without an exported texture")
	}
	if m.Shader != nil {
		e.addSkip("shader_material", name, m.Shader.Path)
	}
	if m.ShaderGraph != nil {
		e.addSkip("shader_graph_material", name, m.ShaderGraph.Path)
	}
	for _, prop := range droppedMaterialProperties {
		if prop.set(m) {
			e.addSkip("material_property", name, prop.key)
		}
	}

	idx := len(e.materials)
	e.materials = append(e.materials, gm)
	return idx, nil
}

// exportedUVSet returns the UV set above 0 that m's exported textures read and the Material field that selects it, or 0 when every one reads TEXCOORD_0.
func exportedUVSet(m *Material) (field string, set int) {
	if m.UVTexCoord > 0 {
		return "UVTexCoord", m.UVTexCoord
	}
	for _, s := range []struct {
		field string
		tex   *Texture
		uv    render3d.TextureUV
	}{
		{"SlotUVs.BaseColor.UVSet", m.BaseColorTexture, m.SlotUVs.BaseColor},
		{"SlotUVs.MetallicRoughness.UVSet", m.MetallicRoughnessTexture, m.SlotUVs.MetallicRoughness},
		{"SlotUVs.Normal.UVSet", m.NormalTexture, m.SlotUVs.Normal},
		{"SlotUVs.Occlusion.UVSet", m.OcclusionTexture, m.SlotUVs.Occlusion},
		{"SlotUVs.Emissive.UVSet", m.EmissiveTexture, m.SlotUVs.Emissive},
	} {
		if s.tex != nil && s.uv.UVSet == 1 {
			return s.field, 1
		}
	}
	if m.LobeUVs != nil {
		textures := slotUVTextures(m)
		for i, uv := range m.LobeUVs.slots() {
			tex := m.AnisotropyTexture
			if i < len(lobeUVFields)-1 {
				tex = textures[slotUVCoreCount+i]
			}
			if tex != nil && uv.UVSet == 1 {
				return "LobeUVs." + lobeUVFields[i] + ".UVSet", 1
			}
		}
	}
	return "", 0
}

// textureUV returns the UVs of a texture sampled at UV set texCoord with offset, scale and rotation, without the extension when those three change nothing, so that a viewer without KHR_texture_transform still reads the right set.
func (e *glbExporter) textureUV(offset, scale [2]float32, rotation float32, texCoord int) exportGLTFTextureUV {
	off := [2]float32{cleanFloat32(offset[0]), cleanFloat32(offset[1])}
	sc := [2]float32{cleanFloat32(scale[0]), cleanFloat32(scale[1])}
	tr := exportGLTFTextureTransform{Rotation: cleanFloat32(rotation)}
	if off != [2]float32{0, 0} {
		tr.Offset = &off
	}
	if sc != [2]float32{1, 1} {
		tr.Scale = &sc
	}
	uv := exportGLTFTextureUV{TexCoord: texCoord}
	if tr != (exportGLTFTextureTransform{}) {
		e.extUsed["KHR_texture_transform"] = true
		uv.Extensions = map[string]any{"KHR_texture_transform": tr}
	}
	return uv
}

// droppedMaterialProperties lists the Material settings Renderer or the path tracer draws that ExportGLB has no glTF 2.0 property or ratified extension to write, each named after its material file key; a material that sets one is recorded as a "material_property" skip. A setting of the built-in lit shading counts only where Renderer would draw it (see the Material field docs). A setting the exporter learns to write leaves this list.
var droppedMaterialProperties = []struct {
	key string
	set func(m Material) bool
}{
	{"shading: toon", func(m Material) bool { return opaqueLitMaterial(m) && m.Shading == MaterialToon }},
	{"outline", Material.HasOutline},
	{"rim", func(m Material) bool { return pbrFeatureMaterial(m) && m.Rim.Amount != 0 }},
	{"backlight", func(m Material) bool { return pbrFeatureMaterial(m) && m.Backlight.Color != [3]float32{} }},
	{"heightMap", func(m Material) bool {
		return pbrFeatureMaterial(m) && !m.Triplanar && m.HeightTexture != nil && m.Height.Scale != 0
	}},
	{"tintMask", func(m Material) bool { return pbrFeatureMaterial(m) && m.TintMaskTexture != nil }},
	{"displacement", func(m Material) bool {
		return m.Shader == nil && m.ShaderGraph == nil && m.DisplacementTexture != nil && m.Displacement.Scale != 0
	}},
	{"uv.triplanar", func(m Material) bool { return m.Triplanar }},
	{"alpha.hash", func(m Material) bool { return m.AlphaHash }},
	{"blend", func(m Material) bool { return m.AlphaMode == render3d.AlphaBlend && m.Blend != MaterialBlendNormal }},
	{"cull: front", func(m Material) bool { return m.CullFront }},
	{"depth.write", func(m Material) bool { return m.DepthWrite != DepthWriteAuto }},
	{"depth.test", func(m Material) bool { return m.NoDepthTest }},
}

// opaqueLitMaterial reports whether Renderer lights m with its built-in, non-transmissive shading: m is not Unlit, has no custom Shader and no Transmission.
func opaqueLitMaterial(m Material) bool {
	return !m.Unlit && m.Shader == nil && m.ShaderGraph == nil && m.Transmission <= 0
}

// pbrFeatureMaterial reports whether Renderer draws m's optional PBR features (rim, backlight, anisotropy, parallax): m is opaqueLitMaterial and not toon-shaded.
func pbrFeatureMaterial(m Material) bool {
	return opaqueLitMaterial(m) && m.Shading != MaterialToon
}

// withExtension returns exts with name set to v, allocating the map when exts is nil.
func withExtension(exts map[string]any, name string, v any) map[string]any {
	if exts == nil {
		exts = make(map[string]any, 1)
	}
	exts[name] = v
	return exts
}

// roughnessAsMetallicRoughness returns a texture holding rt's roughness as a glTF metallic-roughness image: rt's red channel in green, as a material file's roughnessMap is composed at build time, and 255 in red, blue and alpha so metallicFactor alone carries the metalness. It is cached per source texture.
func (e *glbExporter) roughnessAsMetallicRoughness(rt *Texture) *Texture {
	if t, ok := e.roughMRCache[rt]; ok {
		return t
	}
	b := rt.Image.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for i := range out.Pix {
		out.Pix[i] = 255
	}
	for p, v := range redChannel(rt.Image) {
		out.Pix[4*p+1] = v
	}
	t := &Texture{
		Name:          rt.Name,
		Image:         out,
		Sampler:       rt.Sampler,
		Mipmaps:       rt.Mipmaps,
		gltfLabel:     rt.gltfLabel,
		gltfImageName: rt.gltfImageName,
	}
	e.roughMRCache[rt] = t
	return t
}

// textureExportName returns the glTF image name written for t. Textures loaded from glTF export their source image's own name (or empty for unnamed images) unless the caller replaced Name, so load/export round trips stay idempotent without stripping user-supplied names.
func textureExportName(t *Texture) string {
	if t == nil {
		return ""
	}
	if t.gltfLabel != "" && t.Name == t.gltfLabel {
		return t.gltfImageName
	}
	return t.Name
}

// MaterialExportName returns the name ExportGLB writes for p's material: its Material.Name, else the path of the material file it was loaded from, else its source glTF material's name, else "material_<MaterialID>" for unnamed and default materials. ExportGLB adds a ".001", ".002", ... suffix when an earlier material in the same file already took the name, so tools selecting parts by material name stay in step with the exported file.
func (p *Part) MaterialExportName() string {
	return materialExportName(&p.Material, p.materialKey, p.materialName, p.MaterialID)
}

// MaterialExportName returns the name ExportGLB writes for v's material, chosen as [Part.MaterialExportName] chooses a part's.
func (v *PartVariant) MaterialExportName() string {
	return materialExportName(&v.Material, v.materialKey, v.materialName, v.MaterialID)
}

func materialExportName(m *Material, key materialKey, gltfName string, id uint32) string {
	if m.Name != "" {
		return m.Name
	}
	if key.file != "" {
		return key.file
	}
	if gltfName != "" {
		return gltfName
	}
	return fmt.Sprintf("material_%d", id)
}

// SourceMaterialName returns the name of the glTF material p was loaded from, as the glTF file writes it, or "" when that material is unnamed, when p draws the glTF default material, a material file that replaces the model's materials, or a material built in code. Unlike MaterialExportName it never falls back to the material file path or to a generated "material_<MaterialID>", so exporters to other formats can apply their own fallback and tell a real name such as "material_7" from a generated one. A glTF material with a materialOverlay file laid over it keeps its glTF name. It names p's Material, which level 0 and every coarser level without its own PartLOD.Material draw with; PartLOD.SourceMaterialName names a level's own.
func (p *Part) SourceMaterialName() string {
	return p.materialName
}

// SourceMaterialName returns the name of the glTF material v draws, as the glTF file writes it, or "" when that material is unnamed, chosen as [Part.SourceMaterialName] chooses a part's.
func (v *PartVariant) SourceMaterialName() string {
	return v.materialName
}

// SourceMaterialName returns the name of the glTF material that lv, a coarser LOD level with its own Material or one of its Extra parts, was loaded with, as the glTF file writes it, or "" when that material is unnamed, chosen as [Part.SourceMaterialName] chooses a part's. It is also "" when lv has no Material and so draws with its part's, whose name Part.SourceMaterialName returns.
func (lv *PartLOD) SourceMaterialName() string {
	if lv.Material == nil {
		return ""
	}
	return lv.materialName
}

// MaterialFile returns the path of the material file p's material was loaded from (an object's or primitive shape's material, including a per-object local copy), or "" for glTF materials, including those a materialOverlay file is laid over, for the primitives' default material, and for materials built in code.
func (p *Part) MaterialFile() string {
	return p.materialKey.file
}

// uniqueMaterialName returns name, or when an earlier exported material already took it, name with the first free ".001", ".002", ... suffix, as Blender names duplicates, so every exported material name is unique.
func (e *glbExporter) uniqueMaterialName(name string) string {
	unique := name
	for i := 1; e.materialNames[unique]; i++ {
		unique = fmt.Sprintf("%s.%03d", name, i)
	}
	e.materialNames[unique] = true
	return unique
}

func validateExportMaterial(m Material, name string) error {
	for i, c := range []float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W} {
		if !isFinite(c) || c < 0 || c > 1 {
			return fmt.Errorf("material %q baseColor[%d] = %v must be finite in [0, 1]", name, i, c)
		}
	}
	if !isFinite(m.Metallic) || m.Metallic < 0 || m.Metallic > 1 {
		return fmt.Errorf("material %q metallic = %v must be finite in [0, 1]", name, m.Metallic)
	}
	if !isFinite(m.Roughness) || m.Roughness < 0 || m.Roughness > 1 {
		return fmt.Errorf("material %q roughness = %v must be finite in [0, 1]", name, m.Roughness)
	}
	for i, c := range []float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z} {
		if !isFinite(c) || c < 0 {
			return fmt.Errorf("material %q emissive[%d] = %v must be finite and non-negative", name, i, c)
		}
	}
	if m.NormalTexture != nil && !isFinite(m.NormalScale) {
		return fmt.Errorf("material %q normalScale = %v must be finite", name, m.NormalScale)
	}
	if !isFinite(m.Transmission) || m.Transmission < 0 || m.Transmission > 1 {
		return fmt.Errorf("material %q transmission = %v must be finite in [0, 1]", name, m.Transmission)
	}
	if !isFinite(m.Clearcoat) || m.Clearcoat < 0 || m.Clearcoat > 1 {
		return fmt.Errorf("material %q clearcoat = %v must be finite in [0, 1]", name, m.Clearcoat)
	}
	if (m.Clearcoat > 0 || m.ClearcoatTexture != nil || m.ClearcoatRoughnessTexture != nil || m.ClearcoatNormalTexture != nil) && (!isFinite(m.ClearcoatRoughness) || m.ClearcoatRoughness < 0 || m.ClearcoatRoughness > 1) {
		return fmt.Errorf("material %q clearcoatRoughness = %v must be finite in [0, 1]", name, m.ClearcoatRoughness)
	}
	if m.ClearcoatNormalTexture != nil && !isFinite(m.ClearcoatNormalScale) {
		return fmt.Errorf("material %q clearcoatNormalScale = %v must be finite", name, m.ClearcoatNormalScale)
	}
	if m.Sheen.Color != [3]float32{} {
		for i, c := range m.Sheen.Color {
			if !isFinite(c) || c < 0 || c > 1 {
				return fmt.Errorf("material %q sheen color[%d] = %v must be finite in [0, 1]", name, i, c)
			}
		}
		if !isFinite(m.Sheen.Roughness) || m.Sheen.Roughness < 0 || m.Sheen.Roughness > 1 {
			return fmt.Errorf("material %q sheen roughness = %v must be finite in [0, 1]", name, m.Sheen.Roughness)
		}
	}
	if m.Subsurface.Amount != 0 {
		ss := m.Subsurface
		if !isFinite(ss.Amount) || ss.Amount < 0 || ss.Amount > 1 {
			return fmt.Errorf("material %q subsurface amount = %v must be finite in [0, 1]", name, ss.Amount)
		}
		if !isFinite(ss.Radius) || ss.Radius < 0 {
			return fmt.Errorf("material %q subsurface radius = %v must be finite and non-negative", name, ss.Radius)
		}
		for i, c := range ss.Color {
			if !isFinite(c) || c < 0 || c > 1 {
				return fmt.Errorf("material %q subsurface color[%d] = %v must be finite in [0, 1]", name, i, c)
			}
		}
	}
	if !isFinite(m.IOR) || (m.IOR != 0 && m.IOR < 1) {
		return fmt.Errorf("material %q ior = %v must be 0 or a finite number at least 1", name, m.IOR)
	}
	if sp := m.Specular; sp.Enabled {
		if !isFinite(sp.Factor) || sp.Factor < 0 || sp.Factor > 1 {
			return fmt.Errorf("material %q specular factor = %v must be finite in [0, 1]", name, sp.Factor)
		}
		for i, c := range []float32{sp.Color.X, sp.Color.Y, sp.Color.Z} {
			if !isFinite(c) || c < 0 {
				return fmt.Errorf("material %q specular color[%d] = %v must be finite and non-negative", name, i, c)
			}
		}
	} else if m.SpecularTexture != nil || m.SpecularColorTexture != nil {
		return fmt.Errorf("material %q has a specular texture without Specular.Enabled", name)
	}
	if an := m.Anisotropy; anisotropic(&m) {
		if !isFinite(an.Strength) || an.Strength < -1 || an.Strength > 1 {
			return fmt.Errorf("material %q anisotropy strength = %v must be finite in [-1, 1]", name, an.Strength)
		}
		if !isFinite(an.Rotation) {
			return fmt.Errorf("material %q anisotropy rotation = %v must be finite", name, an.Rotation)
		}
	}
	if ir := m.Iridescence; ir != (MaterialIridescence{}) || m.IridescenceTexture != nil || m.IridescenceThicknessTexture != nil {
		if !isFinite(ir.Factor) || ir.Factor < 0 || ir.Factor > 1 {
			return fmt.Errorf("material %q iridescence factor = %v must be finite in [0, 1]", name, ir.Factor)
		}
		if !isFinite(ir.IOR) || (ir.IOR != 0 && ir.IOR < 1) {
			return fmt.Errorf("material %q iridescence ior = %v must be 0 or a finite number at least 1", name, ir.IOR)
		}
		for _, v := range []float32{ir.ThicknessMinimum, ir.ThicknessMaximum} {
			if !isFinite(v) || v < 0 {
				return fmt.Errorf("material %q iridescence thickness = %v must be finite and non-negative", name, v)
			}
		}
	}
	if !isFinite(m.Dispersion) || m.Dispersion < 0 {
		return fmt.Errorf("material %q dispersion = %v must be finite and non-negative", name, m.Dispersion)
	}
	if m.OcclusionTexture != nil && (!isFinite(m.OcclusionStrength) || m.OcclusionStrength < 0 || m.OcclusionStrength > 1) {
		return fmt.Errorf("material %q occlusionStrength = %v must be finite in [0, 1]", name, m.OcclusionStrength)
	}
	switch m.AlphaMode {
	case render3d.AlphaOpaque, render3d.AlphaMask, render3d.AlphaBlend:
	default:
		return fmt.Errorf("material %q has unknown alphaMode %d", name, m.AlphaMode)
	}
	if !isFinite(m.AlphaCutoff) || m.AlphaCutoff < 0 {
		return fmt.Errorf("material %q alphaCutoff = %v must be finite and non-negative", name, m.AlphaCutoff)
	}
	for i, v := range []float32{m.UVTransform.Scale[0], m.UVTransform.Scale[1], m.UVTransform.Offset[0], m.UVTransform.Offset[1]} {
		if !isFinite(v) {
			return fmt.Errorf("material %q UVTransform[%d] is not finite", name, i)
		}
	}
	if !isFinite(m.UVRotation) {
		return fmt.Errorf("material %q UVRotation = %v is not finite", name, m.UVRotation)
	}
	if m.UVTexCoord < 0 || m.UVTexCoord >= 2 {
		return fmt.Errorf("material %q UVTexCoord = %d must be 0 or 1", name, m.UVTexCoord)
	}
	return nil
}

func (e *glbExporter) exportTexture(tex *Texture) (int, error) {
	isKTX2 := tex.Image == nil && tex.KTX2 != nil
	var (
		imgIdx int
		isWebP bool
		err    error
	)
	if isKTX2 {
		imgIdx, err = e.exportKTX2Image(tex)
	} else {
		var mime string
		imgIdx, mime, err = e.exportImage(tex)
		isWebP = mime == "image/webp"
	}
	if err != nil {
		return -1, err
	}
	sampIdx := e.exportSampler(tex.Sampler, tex.Mipmaps)
	key := exportTexKey{imageIdx: imgIdx, samplerIdx: sampIdx, basisU: isKTX2, webp: isWebP}
	if idx, ok := e.texCache[key]; ok {
		return idx, nil
	}
	idx := len(e.textures)
	gt := exportGLTFTexture{Sampler: sampIdx}
	switch {
	case isKTX2:
		gt.Extensions = map[string]any{
			"KHR_texture_basisu": exportGLTFTextureSource{Source: imgIdx},
		}
		e.extUsed["KHR_texture_basisu"] = true
		e.extRequired["KHR_texture_basisu"] = true
	case isWebP:
		gt.Extensions = map[string]any{
			gltf.ExtTextureWebP: exportGLTFTextureSource{Source: imgIdx},
		}
		e.extUsed[gltf.ExtTextureWebP] = true
		e.extRequired[gltf.ExtTextureWebP] = true
	default:
		src := imgIdx
		gt.Source = &src
	}
	e.textures = append(e.textures, gt)
	e.texCache[key] = idx
	return idx, nil
}

func (e *glbExporter) exportKTX2Image(tex *Texture) (int, error) {
	if idx, ok := e.imgPtrCache[tex]; ok {
		return idx, nil
	}
	if tex.KTX2 == nil || len(tex.KTX2.Bytes) == 0 {
		return -1, errors.New("empty KTX2 texture")
	}
	if _, _, err := ktx2.DecodeHeader(tex.KTX2.Bytes); err != nil {
		return -1, fmt.Errorf("invalid KTX2 texture: %w", err)
	}
	key := exportImgKey{mime: "image/ktx2", hash: sha256.Sum256(tex.KTX2.Bytes)}
	if idx, ok := e.imgHashCache[key]; ok {
		e.imgPtrCache[tex] = idx
		return idx, nil
	}
	// Per glTF 2.0 spec, bufferViews used for images must omit target.
	bv := e.addBufferView(tex.KTX2.Bytes, 0)
	idx := len(e.images)
	e.images = append(e.images, exportGLTFImage{
		Name:       textureExportName(tex),
		BufferView: bv,
		MimeType:   "image/ktx2",
	})
	e.imgPtrCache[tex] = idx
	e.imgHashCache[key] = idx
	return idx, nil
}

// exportableEncodedImage returns tex's original encoded bytes and canonical glTF
// MIME type when tex.Encoded carries a valid PNG, JPEG, or WebP image whose
// decoded pixels in tex.Image have not been resized, replaced, or mutated.
func exportableEncodedImage(tex *Texture) ([]byte, string, bool) {
	if tex == nil || tex.Encoded == nil || len(tex.Encoded.Bytes) == 0 {
		return nil, "", false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(tex.Encoded.Bytes))
	if err != nil {
		return nil, "", false
	}
	detected := mimeTypeForImageFormat(format)
	if detected == "" {
		return nil, "", false
	}
	if strings.TrimSpace(tex.Encoded.MimeType) != "" {
		if normalizeGLTFImageMIME(tex.Encoded.MimeType) != detected {
			return nil, "", false
		}
	}
	if tex.Image != nil {
		b := tex.Image.Bounds()
		if b.Dx() != cfg.Width || b.Dy() != cfg.Height {
			return nil, "", false
		}
		if tex.hasSourceImageHash {
			fp, ok := textureImageFingerprint(tex.Image)
			if !ok || fp != tex.sourceImageHash {
				return nil, "", false
			}
		}
	}
	return tex.Encoded.Bytes, detected, true
}

func (e *glbExporter) exportImage(tex *Texture) (int, string, error) {
	if idx, ok := e.imgPtrCache[tex]; ok {
		return idx, e.images[idx].MimeType, nil
	}
	if raw, mime, ok := exportableEncodedImage(tex); ok {
		key := exportImgKey{mime: mime, hash: sha256.Sum256(raw)}
		if idx, ok := e.imgHashCache[key]; ok {
			e.imgPtrCache[tex] = idx
			return idx, mime, nil
		}
		// Per glTF 2.0 spec, bufferViews used for images must omit target.
		bv := e.addBufferView(raw, 0)
		idx := len(e.images)
		e.images = append(e.images, exportGLTFImage{
			Name:       textureExportName(tex),
			BufferView: bv,
			MimeType:   mime,
		})
		e.imgPtrCache[tex] = idx
		e.imgHashCache[key] = idx
		return idx, mime, nil
	}
	// Normalize through PixelBufferFromImageRGBA8 so PNG encoding matches the exact straight-alpha RGBA8 pixels Renderer uploads to the GPU (including JPEG and non-zero-origin sub-images).
	pb, err := render3d.PixelBufferFromImageRGBA8(tex.Image)
	if err != nil {
		return -1, "", err
	}
	nrgba := &image.NRGBA{
		Pix:    pb.Pixels,
		Stride: pb.Stride,
		Rect:   image.Rect(0, 0, pb.Width, pb.Height),
	}
	var pngBuf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&pngBuf, nrgba); err != nil {
		return -1, "", fmt.Errorf("encode PNG: %w", err)
	}
	pngBytes := pngBuf.Bytes()
	key := exportImgKey{mime: "image/png", hash: sha256.Sum256(pngBytes)}
	if idx, ok := e.imgHashCache[key]; ok {
		e.imgPtrCache[tex] = idx
		return idx, "image/png", nil
	}
	// Per glTF 2.0 spec, bufferViews used for images must omit target.
	bv := e.addBufferView(pngBytes, 0)
	idx := len(e.images)
	e.images = append(e.images, exportGLTFImage{
		Name:       textureExportName(tex),
		BufferView: bv,
		MimeType:   "image/png",
	})
	e.imgPtrCache[tex] = idx
	e.imgHashCache[key] = idx
	return idx, "image/png", nil
}

func (e *glbExporter) exportSampler(opts render3d.SamplerOptions, mipmaps bool) int {
	key := samplerKeyFromOptions(opts, mipmaps)
	if idx, ok := e.samplerCache[key]; ok {
		return idx
	}
	idx := len(e.samplers)
	e.samplers = append(e.samplers, exportGLTFSampler{
		MagFilter: key.magFilter,
		MinFilter: key.minFilter,
		WrapS:     key.wrapS,
		WrapT:     key.wrapT,
	})
	e.samplerCache[key] = idx
	return idx
}

func samplerKeyFromOptions(opts render3d.SamplerOptions, mipmaps bool) exportSamplerKey {
	mag := int(gltf.FilterLinear)
	if opts.MagFilter == gpu.FilterNearest {
		mag = int(gltf.FilterNearest)
	}
	noMips := !mipmaps || (opts.MaxLOD > 0 && opts.MaxLOD <= 0.5)
	var minF int
	switch {
	case noMips && opts.MinFilter == gpu.FilterNearest:
		minF = int(gltf.FilterNearest)
	case noMips:
		minF = int(gltf.FilterLinear)
	case opts.MinFilter == gpu.FilterNearest && opts.MipmapFilter == gpu.FilterNearest:
		minF = int(gltf.FilterNearestMipmapNearest)
	case opts.MinFilter == gpu.FilterNearest:
		minF = int(gltf.FilterNearestMipmapLinear)
	case opts.MipmapFilter == gpu.FilterNearest:
		minF = int(gltf.FilterLinearMipmapNearest)
	default:
		minF = int(gltf.FilterLinearMipmapLinear)
	}
	return exportSamplerKey{
		magFilter: mag,
		minFilter: minF,
		wrapS:     gltfWrapFromAddress(opts.AddressU),
		wrapT:     gltfWrapFromAddress(opts.AddressV),
	}
}

func gltfWrapFromAddress(mode gpu.AddressMode) int {
	switch mode {
	case gpu.AddressClampToEdge:
		return int(gltf.WrapClampToEdge)
	case gpu.AddressMirrorRepeat:
		return int(gltf.WrapMirroredRepeat)
	default:
		return int(gltf.WrapRepeat)
	}
}

func (e *glbExporter) recordSkippedSceneObjects() {
	for _, c := range e.built.Cameras {
		switch {
		case c == nil || (c.Node != nil && !e.nodeIncluded(c.Node)):
		case !e.opts.Cameras:
			e.addSkip("camera", c.Object, "cameras are not exported")
		case c.Node == nil:
			e.addSkip("camera", c.Object, "camera has no node")
		}
	}
	for _, l := range e.built.Lights {
		switch {
		case l == nil || (l.Node != nil && !e.nodeIncluded(l.Node)):
		case !e.opts.Lights:
			e.addSkip("light", l.Object, "lights are not exported")
		case l.Node == nil:
			e.addSkip("light", l.Object, "light has no node")
		case !punctualLightKind(l.Doc.Kind):
			e.addSkip("light", l.Object, fmt.Sprintf("%s lights have no KHR_lights_punctual equivalent", l.Doc.Kind))
		case e.lightNodes[l.Node] != l:
			e.addSkip("light", l.Object, "its node already carries a light")
		}
	}
	for _, tr := range e.built.TerrainList {
		if tr != nil && (tr.Node == nil || e.nodeIncluded(tr.Node)) {
			e.addSkip("terrain", tr.Object, "terrains are not exported")
		}
	}
	for _, d := range e.built.Decals {
		if d != nil && (d.Node == nil || e.nodeIncluded(d.Node)) {
			e.addSkip("decal", d.Object, "decals are not exported")
		}
	}
	for _, fv := range e.built.FogVolumes {
		if fv != nil && (fv.Node == nil || e.nodeIncluded(fv.Node)) {
			e.addSkip("fog_volume", fv.Object, "fog volumes are not exported")
		}
	}
	for _, em := range e.built.Emitters3D {
		if em != nil && (em.Node == nil || e.nodeIncluded(em.Node)) {
			e.addSkip("particles3d", em.Object, "3D particle emitters are not exported")
		}
	}
	for _, rp := range e.built.ReflectionProbes {
		if rp != nil && (rp.Node == nil || e.nodeIncluded(rp.Node)) {
			e.addSkip("reflection_probe", rp.Object, "reflection probes are not exported")
		}
	}
	for _, lp := range e.built.LightProbeGrids {
		if lp != nil && (lp.Node == nil || e.nodeIncluded(lp.Node)) {
			e.addSkip("light_probe_grid", lp.Object, "light probe grids are not exported")
		}
	}
	e.recordSkippedPointsAndLines()
}

func (e *glbExporter) addSkip(kind, target, detail string) {
	e.report.Skipped = append(e.report.Skipped, ExportSkipped{
		Kind:   kind,
		Target: target,
		Detail: detail,
	})
}

func (e *glbExporter) align4() {
	for e.bin.Len()%4 != 0 {
		e.bin.WriteByte(0)
	}
}

func (e *glbExporter) addBufferView(data []byte, target int) int {
	return e.addStridedBufferView(data, target, 0)
}

// addStridedBufferView is addBufferView with an explicit byteStride, left out of the JSON when it is 0.
func (e *glbExporter) addStridedBufferView(data []byte, target, stride int) int {
	e.align4()
	off := e.bin.Len()
	e.bin.Write(data)
	idx := len(e.bufferViews)
	e.bufferViews = append(e.bufferViews, exportGLTFBufferView{
		Buffer:     0,
		ByteOffset: off,
		ByteLength: len(data),
		ByteStride: stride,
		Target:     target,
	})
	return idx
}

func (e *glbExporter) addAccessor(a exportGLTFAccessor) int {
	idx := len(e.accessors)
	e.accessors = append(e.accessors, a)
	return idx
}

// addMorphDeltaAccessor adds acc, a morph target delta accessor, writing dense as its bufferView or, when acc.Sparse is set, idx and vals as its sparse indices and values. An accessor already added with the same count, bounds and bytes is returned instead, so copies of a part or targets with the same normal deltas store them once (#4111); with no such accessor the output is what writing acc directly gives.
func (e *glbExporter) addMorphDeltaAccessor(acc exportGLTFAccessor, dense, idx, vals []byte) int {
	h := &e.morphDeltaHash
	h.Reset()
	var hdr [32]byte
	binary.LittleEndian.PutUint64(hdr[0:], uint64(acc.Count))
	binary.LittleEndian.PutUint64(hdr[8:], uint64(len(dense)))
	binary.LittleEndian.PutUint64(hdr[16:], uint64(len(idx)))
	binary.LittleEndian.PutUint64(hdr[24:], uint64(len(vals)))
	h.Write(hdr[:])
	h.Write(dense)
	h.Write(idx)
	h.Write(vals)
	sum := h.Sum64()
	for _, ai := range e.morphDeltaCache[sum] {
		if e.sameMorphDelta(e.accessors[ai], acc, dense, idx, vals) {
			return ai
		}
	}
	switch {
	case acc.Sparse != nil:
		acc.Sparse.Indices.BufferView = e.addBufferView(idx, 0)
		acc.Sparse.Values.BufferView = e.addBufferView(vals, 0)
	case dense != nil:
		acc.BufferView = e.addBufferView(dense, 34962)
	}
	ai := e.addAccessor(acc)
	e.morphDeltaCache[sum] = append(e.morphDeltaCache[sum], ai)
	return ai
}

// sameMorphDelta reports whether the written accessor a holds exactly what addMorphDeltaAccessor would write for b with dense, idx and vals, comparing bounds bit for bit and data against the BIN chunk.
func (e *glbExporter) sameMorphDelta(a, b exportGLTFAccessor, dense, idx, vals []byte) bool {
	sameBits := func(x, y float32) bool { return math.Float32bits(x) == math.Float32bits(y) }
	if a.Count != b.Count || a.Type != b.Type || a.ComponentType != b.ComponentType || !slices.EqualFunc(a.Min, b.Min, sameBits) || !slices.EqualFunc(a.Max, b.Max, sameBits) {
		return false
	}
	if (a.Sparse != nil) != (b.Sparse != nil) || (a.BufferView >= 0) != (b.Sparse == nil && dense != nil) {
		return false
	}
	if a.Sparse != nil {
		return a.Sparse.Count == b.Sparse.Count && a.Sparse.Indices.ComponentType == b.Sparse.Indices.ComponentType && bytes.Equal(e.bufferViewBytes(a.Sparse.Indices.BufferView), idx) && bytes.Equal(e.bufferViewBytes(a.Sparse.Values.BufferView), vals)
	}
	return a.BufferView < 0 || bytes.Equal(e.bufferViewBytes(a.BufferView), dense)
}

// addGeometryAccessor adds acc, a vertex attribute or index accessor, writing data as its bufferView with target and byte stride stride (0 leaves it out). An accessor already added this way with the same component type, type, count, normalization, bounds, target, stride and bytes is returned instead, so meshes with different MeshIDs that repeat an index buffer or attribute, such as resized, mirrored or recolored copies of one shape, store it once (#5036). The first accessor written owns the data, so the output stays deterministic, and with no such accessor it is what writing acc directly gives. The match covers bounds and target, so a POSITION never takes the accessor of a NORMAL with its bytes, nor an attribute that of an index list; instancing attributes and morph deltas (addMorphDeltaAccessor) are kept apart.
func (e *glbExporter) addGeometryAccessor(acc exportGLTFAccessor, data []byte, target, stride int) int {
	h := &e.geomAccessorHash
	h.Reset()
	var hdr [16]byte
	binary.LittleEndian.PutUint64(hdr[0:], uint64(acc.Count))
	binary.LittleEndian.PutUint64(hdr[8:], uint64(len(data)))
	h.Write(hdr[:])
	h.Write(data)
	sum := h.Sum64()
	for _, ai := range e.geomAccessorCache[sum] {
		if e.sameGeometryAccessor(e.accessors[ai], acc, data, target, stride) {
			return ai
		}
	}
	acc.BufferView = e.addStridedBufferView(data, target, stride)
	ai := e.addAccessor(acc)
	e.geomAccessorCache[sum] = append(e.geomAccessorCache[sum], ai)
	return ai
}

// sameGeometryAccessor reports whether the accessor a, written by addGeometryAccessor, holds exactly what it would write for b with data, target and stride, comparing bounds bit for bit and data against the BIN chunk.
func (e *glbExporter) sameGeometryAccessor(a, b exportGLTFAccessor, data []byte, target, stride int) bool {
	sameBits := func(x, y float32) bool { return math.Float32bits(x) == math.Float32bits(y) }
	if a.Count != b.Count || a.Type != b.Type || a.ComponentType != b.ComponentType || a.Normalized != b.Normalized || !slices.EqualFunc(a.Min, b.Min, sameBits) || !slices.EqualFunc(a.Max, b.Max, sameBits) {
		return false
	}
	v := e.bufferViews[a.BufferView]
	return v.Target == target && v.ByteStride == stride && bytes.Equal(e.bufferViewBytes(a.BufferView), data)
}

// bufferViewBytes returns the bytes bufferView i holds in the BIN chunk written so far.
func (e *glbExporter) bufferViewBytes(i int) []byte {
	v := e.bufferViews[i]
	return e.bin.Bytes()[v.ByteOffset : v.ByteOffset+v.ByteLength]
}

func isIdentityTransform(t math3d.Transform) bool {
	if t.Pos != (math3d.Vec3{}) {
		return false
	}
	if t.Scale != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		return false
	}
	if !isFinite(t.Rot.X) || !isFinite(t.Rot.Y) || !isFinite(t.Rot.Z) || !isFinite(t.Rot.W) {
		return false
	}
	rot := normalizeExportQuat(t.Rot)
	return rot == math3d.QuatIdentity() || rot == (math3d.Quat{W: -1})
}

func validateFiniteVec3(v math3d.Vec3, label string) error {
	if !isFinite(v.X) || !isFinite(v.Y) || !isFinite(v.Z) {
		return fmt.Errorf("%s is not finite", label)
	}
	return nil
}

func isFinite(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func normalizeExportQuat(q math3d.Quat) math3d.Quat {
	if q.X == 0 && q.Y == 0 && q.Z == 0 && q.W == 0 {
		return math3d.QuatIdentity()
	}
	if lsq := q.LenSq(); lsq > 0 && isFinite(lsq) {
		return q.Norm()
	}
	x, y, z, w := float64(q.X), float64(q.Y), float64(q.Z), float64(q.W)
	l := math.Sqrt(x*x + y*y + z*z + w*w)
	if l == 0 {
		return math3d.QuatIdentity()
	}
	return math3d.Quat{
		X: float32(x / l),
		Y: float32(y / l),
		Z: float32(z / l),
		W: float32(w / l),
	}
}

func normalizeExportVec3(v, fallback math3d.Vec3) math3d.Vec3 {
	if v.X == 0 && v.Y == 0 && v.Z == 0 {
		return fallback
	}
	if lsq := v.LenSq(); lsq > 0 && isFinite(lsq) {
		l := float32(math.Sqrt(float64(lsq)))
		if math.Abs(float64(l)-1) > 1e-5 {
			return v.Scale(1 / l)
		}
		return v
	}
	x, y, z := float64(v.X), float64(v.Y), float64(v.Z)
	l := math.Sqrt(x*x + y*y + z*z)
	if l == 0 {
		return fallback
	}
	return math3d.Vec3{
		X: float32(x / l),
		Y: float32(y / l),
		Z: float32(z / l),
	}
}

func cleanFloat32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

// attachInstances writes d's Instances, when it has any, as the EXT_mesh_gpu_instancing extension of the nodes at indices, the node carrying d's mesh and those of its coarser LOD levels, which share its accessors.
func (e *glbExporter) attachInstances(d *Drawable, indices []int) error {
	if d.Instances == nil {
		return nil
	}
	ext, ok := e.instanceCache[d.Instances]
	if !ok {
		var err error
		if ext, err = e.exportInstances(d.Instances); err != nil {
			return fmt.Errorf("scenemodel: object %q: %w", d.Object, err)
		}
		e.instanceCache[d.Instances] = ext
	}
	for _, idx := range indices {
		e.nodes[idx].Extensions = withExtension(e.nodes[idx].Extensions, gltf.ExtMeshGPUInstancing, ext)
	}
	e.extUsed[gltf.ExtMeshGPUInstancing] = true
	// EXT_mesh_gpu_instancing gives no fallback for a viewer that draws the mesh once, so the specification asks files using it to require it.
	e.extRequired[gltf.ExtMeshGPUInstancing] = true
	return nil
}

// exportInstances writes the accessors of in and returns its EXT_mesh_gpu_instancing extension object: TRANSLATION, ROTATION and SCALE as FLOAT accessors, each when the source glTF node gave it or an instance differs from its default (TRANSLATION when none would be written), and every custom attribute under its name, keeping its format.
func (e *glbExporter) exportInstances(in *Instances) (map[string]any, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	n := len(in.Transforms)
	if n == 0 {
		return nil, errors.New("instances: none to export, and a glTF accessor needs at least one element")
	}
	writeT, writeR, writeS := in.translations, in.rotations, in.scales
	for _, t := range in.Transforms {
		writeT = writeT || t.Pos != (math3d.Vec3{})
		writeR = writeR || normalizeExportQuat(t.Rot) != math3d.QuatIdentity()
		writeS = writeS || t.Scale != math3d.Vec3One()
	}
	if !writeT && !writeR && !writeS {
		writeT = true
	}
	attrs := make(map[string]int, 3+len(in.Custom))
	if writeT {
		vals := make([]float32, 0, 3*n)
		for _, t := range in.Transforms {
			vals = append(vals, t.Pos.X, t.Pos.Y, t.Pos.Z)
		}
		attrs["TRANSLATION"] = e.addFloatAccessor(vals, n, gltf.AccessorVec3, nil, nil)
	}
	if writeR {
		vals := make([]float32, 0, 4*n)
		for _, t := range in.Transforms {
			q := normalizeExportQuat(t.Rot)
			vals = append(vals, q.X, q.Y, q.Z, q.W)
		}
		attrs["ROTATION"] = e.addFloatAccessor(vals, n, gltf.AccessorVec4, nil, nil)
	}
	if writeS {
		vals := make([]float32, 0, 3*n)
		for _, t := range in.Transforms {
			vals = append(vals, t.Scale.X, t.Scale.Y, t.Scale.Z)
		}
		attrs["SCALE"] = e.addFloatAccessor(vals, n, gltf.AccessorVec3, nil, nil)
	}
	e.writeCustomAttributes(in.Custom, n, false, attrs)
	return map[string]any{"attributes": attrs}, nil
}
