package scenemodel

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"image"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/proctex"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// AttachmentKey is the scene3d.Node attachment under which Build stores the *Drawable of each node that draws geometry, so code that holds a node, such as an editor's picking, can find what it draws with scene3d.AttachmentAs.
const AttachmentKey = "scenemodel.drawable"

// ExtrasAttachmentKey is the scene3d.Node attachment holding a node's glTF extras as a json.RawMessage. Build stores the extras of each glTF model node on the scene node it builds for it, and ExportGLB with ExportOptions.NodeExtras writes the attachment as the extras of the node's glTF node, so code that builds or edits a scene can attach metadata, such as a gameplay role, that survives export and load.
const ExtrasAttachmentKey = "scenemodel.extras"

// Decal is a scene object's projected texture, from ObjectDoc.Decal. Renderer projects Value onto the parts of every drawn receiver whose layer matches Value.LayerMask, placing the box from Node's current world transform, so game code moves a decal by moving Node and fades it through Value.Opacity or Value.Albedo.
type Decal struct {
	// Node is the scene object's node; the decal is not drawn while Node or an ancestor is hidden or disabled.
	Node *scene3d.Node
	// Object is the ID of the scene object that declares the decal.
	Object string
	// Doc is the decal record as the scene file wrote it.
	Doc sceneformat.DecalDoc
	// Value is the scene3d projection: its box is DecalDoc.Size (a zero component counts as 1) trimmed to DecalDoc.Near and DecalDoc.Far, its LayerMask is DecalDoc.Layers, or scene3d.LayerAll when that is 0, its AngleFadeStart and AngleFadeEnd are DecalDoc.AngleFade in radians, its Opacity DecalDoc.Opacity, its Albedo DecalDoc.Tint and its Region DecalDoc.Region, each left at scene3d.NewDecal's default when omitted. Renderer overwrites Value.Transform and Value.TextureID.
	Value scene3d.Decal
	// Texture is the resolved DecalDoc.Texture image.
	Texture image.Image
	// Normal is the resolved DecalDoc.Normal image, nil when the record names none. Renderer uploads it as a tangent-space normal map and, in ShadingLit, shades the receiver with its relief, weighted by the decal's alpha.
	Normal image.Image

	// depthOffset is the box center's offset from Node along local Z, in Node's unscaled units, that Near and Far move it by.
	depthOffset float32
}

// WorldTransform returns the transform Value's projection box takes from Node's current world transform: Node's, moved along its local Z so the box covers DecalDoc.Near to DecalDoc.Far.
func (d *Decal) WorldTransform() math3d.Transform {
	t := d.Node.WorldTransform()
	if d.depthOffset == 0 {
		return t
	}
	scaleZ := t.Scale.Z
	if t.Scale == (math3d.Vec3{}) {
		scaleZ = 1
	}
	rot := t.Rot
	if rot.LenSq() < 1e-12 {
		rot = math3d.QuatIdentity()
	}
	t.Pos = t.Pos.Add(rot.Norm().RotateVec3(math3d.Vec3{Z: d.depthOffset * scaleZ}))
	return t
}

// MaterialShading selects how Renderer lights a Material that is not Unlit when Renderer's shading is ShadingLit.
type MaterialShading uint8

const (
	// MaterialPBR lights the surface with metallic-roughness PBR (the zero value).
	MaterialPBR MaterialShading = iota
	// MaterialToon lights the surface with banded cel diffuse lighting and an optional Fresnel rim.
	MaterialToon
	// MaterialShadingMatcap shades the surface with a view-space spherical MatCap texture independent of scene lights.
	MaterialShadingMatcap
	// MaterialShadingNormal shades the surface with world-space geometric normal visualization ((N*0.5+0.5), 1).
	MaterialShadingNormal
	// MaterialShadingDepth shades the surface with linear view-space depth visualization (white at near, black at far).
	MaterialShadingDepth
	// MaterialShadingDefault is an alias for MaterialPBR (the zero value), selecting default scene shading.
	MaterialShadingDefault = MaterialPBR
)

// String returns "pbr", "toon", "matcap", "normal" or "depth", or "MaterialShading(n)" for any other value.
func (s MaterialShading) String() string {
	switch s {
	case MaterialPBR:
		return "pbr"
	case MaterialToon:
		return "toon"
	case MaterialShadingMatcap:
		return "matcap"
	case MaterialShadingNormal:
		return "normal"
	case MaterialShadingDepth:
		return "depth"
	}
	return fmt.Sprintf("MaterialShading(%d)", uint8(s))
}

// MaterialBlend selects how Renderer mixes a blended part (AlphaMode render3d.AlphaBlend) with what is drawn beneath it.
type MaterialBlend uint8

const (
	// MaterialBlendNormal alpha-blends the surface over what is beneath (the zero value).
	MaterialBlendNormal MaterialBlend = iota
	// MaterialBlendAdd adds the surface's color, scaled by its alpha, to what is beneath, as a material file's blend: lighter does.
	MaterialBlendAdd
	// MaterialBlendMultiply multiplies what is beneath by the surface's color; the surface's alpha does not fade it.
	MaterialBlendMultiply
	// MaterialBlendScreen lightens what is beneath by the surface's color (1 - (1 - src)(1 - dst)); the surface's alpha does not fade it.
	MaterialBlendScreen
	// MaterialBlendPremultipliedAlpha composites premultiplied alpha surfaces (src + dst*(1 - srcAlpha)).
	MaterialBlendPremultipliedAlpha
	// MaterialBlendSubtractive subtracts src*srcAlpha from what is beneath (dst - src*srcAlpha) while preserving destination alpha.
	MaterialBlendSubtractive
)

// String returns "normal", "add", "multiply", "screen", "premultiplied_alpha", "subtractive", or "MaterialBlend(n)" for any other value.
func (b MaterialBlend) String() string {
	switch b {
	case MaterialBlendNormal:
		return "normal"
	case MaterialBlendAdd:
		return "add"
	case MaterialBlendMultiply:
		return "multiply"
	case MaterialBlendScreen:
		return "screen"
	case MaterialBlendPremultipliedAlpha:
		return "premultiplied_alpha"
	case MaterialBlendSubtractive:
		return "subtractive"
	}
	return fmt.Sprintf("MaterialBlend(%d)", uint8(b))
}

// ToonShading holds the cel-shading controls used when Material.Shading is MaterialToon.
type ToonShading struct {
	// Bands is the number of discrete diffuse lighting bands, in [render3d.MinToonBands, render3d.MaxToonBands] (2..8); Renderer draws any other value with render3d.DefaultToonBands (3).
	Bands int
	// Rim is the Fresnel rim highlight strength, from 0 to 1.
	Rim float32
	// CelRimColor is the linear RGB color of the cel rim Rim draws, times Rim, from a material file's toon.rimColor; zero is white, as the rim drew before it had a color (#4233). It does not apply where RimColor or RimMultiplyTexture draws MToon's parametric rim instead.
	CelRimColor math3d.Vec3
	// RimThreshold, when not nil, is the 1 - N·V the rim's edge is centered on, from 0 to 1, and RimSmoothness its softness on each side, from 0 (hard) to 0.5; nil takes resource.DefaultToonRimThreshold (0.65) and resource.DefaultToonRimSmoothness (0.04). The renderer clamps both and treats NaN as nil.
	RimThreshold, RimSmoothness *float32
	// Ramp, when not nil, is an sRGB ramp image each light's share is read from instead of the bands (#4233): the color of its middle row at U = clamp(N·L, 0, 1), times the cast shadow's share (toonShadowStep), or at the face shadow map's lit share when FaceShadow has one, so Bands, Threshold, ShadowColor and ShadowColorKeyOnly do not apply to the diffuse light. Renderer binds it, clamped, in place of the metallic-roughness texture, which toon parts do not sample.
	Ramp *Texture
	// RampFullRange reads Ramp at U = N·L * 0.5 + 0.5, half-Lambert, instead of clamp(N·L, 0, 1), so its left half shades the side facing away from each light; a cast shadow still moves the lookup to the left end.
	RampFullRange bool
	// Smoothness softens each band edge, and the edge of a cast shadow, as render3d.ToonQuantizeBand's smoothness does: 0 draws hard steps, 0.5 blends across a whole band; the renderer clamps it to [0, 0.5].
	Smoothness float32
	// Threshold, when not nil, is the N·L, in [-1, 1), at which the darkest band ends, the other edges spacing the rest of the range evenly; nil puts the edges at N·L = 1/Bands, 2/Bands and so on, as render3d.ToonQuantizeBand does. 0 puts the first edge on the terminator.
	Threshold *float32
	// ShadowColor is the linear share of each light that the darkest band and cast shadows still receive, each band blending from it to the full light; zero, black, leaves them only the ambient light. Every light adds its share, a light behind the surface included, so several lights add several shares to the lit side, unless ShadowColorKeyOnly is set.
	ShadowColor math3d.Vec3
	// ShadowColorKeyOnly gives the ShadowColor share to the key light alone, the first directional light (the first one casting shadows, when any does), and lets every other light add only its band, so a back rim or fill light adds nothing to a surface it does not reach. A scene without a directional light then gives no light a ShadowColor share.
	ShadowColorKeyOnly bool
	// Specular is the linear RGB color of a stepped cel highlight, times each light's color, added where a light reaches the surface outside cast shadows; zero, the default, draws none. It moves with the view, as a Blinn-Phong highlight does.
	Specular math3d.Vec3
	// SpecularSize is the highlight's size, from 0 to 1: it lights where pow(x, 32) reaches 1 - SpecularSize, x being N·H, or with SpecularStrands the sine between the strand tangent and H. 0 or NaN draws 0.5.
	SpecularSize float32
	// SpecularSmoothness softens the highlight's edge as Smoothness softens the bands' edges: 0 draws a hard edge, 0.5 the widest blend; the renderer clamps it to [0, 0.5].
	SpecularSmoothness float32
	// SpecularStrands draws the highlight as a Kajiya-Kay band across hair strands instead of a spot: the strands run along the part's local Y axis, projected onto the surface, so on a head of hair the band rings the crown like an anime angel ring and slides along the strands as the view or the light moves.
	SpecularStrands bool
	// FaceShadow, when its Map is set, shades a face from an authored threshold map instead of its normals (#3946).
	FaceShadow ToonFaceShadow
	// ShadeColor is MToon's linear RGB shadeColorFactor, multiplied by ShadeMultiplyTexture when set.
	ShadeColor math3d.Vec3
	// ShadeMultiplyTexture is MToon's sRGB shadeMultiplyTexture modulating the shaded color.
	ShadeMultiplyTexture *Texture
	// ShadingShiftTexture is MToon's linear shadingShiftTexture whose red channel scaled by ShadingShiftTextureScale offsets the shading threshold.
	ShadingShiftTexture *Texture
	// ShadingShiftTextureScale scales ShadingShiftTexture.r before shifting the toon threshold (MToon default 1).
	ShadingShiftTextureScale float32
	// MatcapFactor is MToon's linear RGB matcapFactor multiplying MatcapTexture.
	MatcapFactor math3d.Vec3
	// MatcapTexture is MToon's sRGB matcapTexture sampled by view-space spherical normal.
	MatcapTexture *Texture
	// RimMultiplyTexture is MToon's sRGB rimMultiplyTexture modulating rim lighting.
	RimMultiplyTexture *Texture
	// RimColor is MToon's linear RGB parametricRimColorFactor.
	RimColor math3d.Vec3
	// RimFresnelPower is MToon's parametricRimFresnelPowerFactor (default 5 when RimColor is active).
	RimFresnelPower float32
	// RimLift is MToon's parametricRimLiftFactor offsetting the Fresnel term.
	RimLift float32
	// RimLightingMix is MToon's rimLightingMixFactor in [0, 1], blending rim light between unlit (0) and scene lighting (1). It applies to the cel rim Rim draws as well as to MToon's parametric rim.
	RimLightingMix float32
	// OutlineLightingMix is MToon's outlineLightingMixFactor in [0, 1], blending outline color between unlit (0) and scene lighting (1).
	OutlineLightingMix float32
	// GIEqualization is MToon's giEqualizationFactor in [0, 1], interpolating directional GI toward uniform GI.
	GIEqualization float32
	// UVAnimationMaskTexture is MToon's linear uvAnimationMaskTexture whose blue channel modulates UV animation speed.
	UVAnimationMaskTexture *Texture
	// UVAnimationScrollX is MToon's uvAnimationScrollXSpeedFactor in UV units per second.
	UVAnimationScrollX float32
	// UVAnimationScrollY is MToon's uvAnimationScrollYSpeedFactor in UV units per second.
	UVAnimationScrollY float32
	// UVAnimationRotation is MToon's uvAnimationRotationSpeedFactor in radians per second around (0.5, 0.5).
	UVAnimationRotation float32
	// UVAnimationTime is the elapsed UV animation time in seconds (updated by VRMController.Update or callers).
	UVAnimationTime float32
}

// ToonFaceShadow draws a toon face's diffuse shadow from a threshold map, as anime faces are, instead of from N·L, so a nose, lips and cheeks do not break the shadow into fragments as the light moves. Each light lights a texel when the light's angle around the head's up axis, 0 straight ahead (Forward) to 1 straight behind, is below the texel's threshold; a lit texel takes the brightest band and an unlit one the darkest, cast shadows still capping it. The specular and rim keep using the normal.
type ToonFaceShadow struct {
	// Map is the threshold map, read from its red channel as linear data, authored for a light on the head's Right side; a light on the other side reads it mirrored in U. Nil leaves the bands to N·L. Renderer binds it in place of the occlusion texture, which toon parts do not sample.
	Map *Texture
	// Forward and Right are the head's facing and right-hand directions in the space of the node Node names, or of the part's own node; a zero Forward is +Z and a zero Right -X, a glTF character's (+Y up). Renderer makes Right perpendicular to Forward, and falls back to both defaults when they are parallel.
	Forward, Right math3d.Vec3
	// Node names the node whose axes Forward and Right are given in, such as a skinned face's head bone: Renderer takes the first node of that name in the subtree of the part's node, then of each of its ancestors, nearest first, when it registers the part. Empty, or a name no such node has, uses the part's node.
	Node string
	// Smoothness softens the shadow's edge, in the map's units on each side of it: 0 draws a hard edge; the renderer clamps it to [0, 0.5].
	Smoothness float32
}

// Material is the surface a Part draws with, in glTF 2.0's metallic-roughness terms.
type Material struct {
	// Name is the name ExportGLB gives the material, ahead of its material file's path, source glTF material name and the material_<MaterialID> fallback; Build leaves it empty, so it is for parts built in code. Renderer ignores it.
	Name string
	// Extras, when not empty, is the JSON text ExportGLB with ExportOptions.ResourceExtras writes as the glTF material's extras, which gltf.Load reads into gltf.Material.Extras. It is a string so Material stays comparable; Build leaves it empty, and Renderer ignores it.
	Extras string
	// BaseColor is the linear RGBA base color, multiplied by BaseColorTexture's texels.
	BaseColor math3d.Vec4
	// Metallic and Roughness are the metalness and perceptual roughness, from 0 to 1.
	Metallic, Roughness float32
	// Clearcoat and ClearcoatRoughness are the KHR_materials_clearcoat coating intensity and perceptual roughness, from 0 to 1; zero Clearcoat disables the coat.
	Clearcoat, ClearcoatRoughness float32
	// ClearcoatTexture is glTF's clearcoatTexture, a linear image whose red channel multiplies Clearcoat, or nil for none.
	ClearcoatTexture *Texture
	// ClearcoatRoughnessTexture is glTF's clearcoatRoughnessTexture, a linear image whose green channel multiplies ClearcoatRoughness, or nil for none.
	ClearcoatRoughnessTexture *Texture
	// ClearcoatNormalTexture is glTF's clearcoatNormalTexture, a tangent-space normal map that perturbs only the clearcoat layer, or nil for none.
	ClearcoatNormalTexture *Texture
	// ClearcoatNormalScale scales ClearcoatNormalTexture's X and Y, as glTF's clearcoatNormalTexture.scale; it is 0 when ClearcoatNormalTexture is nil.
	ClearcoatNormalScale float32
	// Transmission is the optical transmission factor from 0 (opaque) to 1 (fully transmissive), multiplied by TransmissionTexture's red channel when present. Renderer draws it on lit surfaces only; an Unlit surface ignores it.
	Transmission float32
	// IOR is the dielectric index of refraction; 0 uses render3d.DefaultMaterialIOR (1.5), as render3d does, which is also what a glTF KHR_materials_ior of 0 draws as.
	IOR float32
	// Emissive is the linear RGB light the surface gives off, its glTF emissive strength included.
	Emissive math3d.Vec3
	// BaseColorTexture is the sRGB base color image, or nil for none.
	BaseColorTexture *Texture
	// MetallicRoughnessTexture is the glTF metallic-roughness or material ormMap image, roughness in green and metalness in blue, multiplied by Roughness and Metallic, or nil for none. Renderer samples it in ShadingLit; a material file's metallicMap and roughnessMap are composed into one such image at build time.
	MetallicRoughnessTexture *Texture
	// RoughnessTexture is a separate linear roughness map from a material file's roughnessMap field, multiplied by Roughness, or nil for none.
	RoughnessTexture *Texture
	// NormalTexture is the tangent-space normal map, or nil for none. Build gives each part it maps, when the part has UVs, one Mesh.Tangents entry per position, and Renderer's lit shading perturbs the part's normal with it.
	NormalTexture *Texture
	// OcclusionTexture is the ambient occlusion image, occlusion in red, or nil for none. Renderer samples it in ShadingLit and applies it, scaled by OcclusionStrength, to the ambient and image-based light only, never to direct light.
	OcclusionTexture *Texture
	// EmissiveTexture is the sRGB emissive image, multiplied by Emissive, or nil for none. Renderer samples it in ShadingLit and ShadingUnlit.
	EmissiveTexture *Texture
	// TransmissionTexture is the linear transmission map whose red channel modulates Transmission, or nil for none.
	TransmissionTexture *Texture
	// NormalScale scales the normal map's X and Y, as glTF's normalTexture.scale; it is 0 when NormalTexture is nil.
	NormalScale float32
	// HeightTexture is the parallax height map, height in red (white at the surface, black deepest), or nil for none. Like NormalTexture it gives each part with UVs tangents at Build, and Renderer's lit shading shifts every texture lookup of a part along the view ray by parallax occlusion mapping (render3d.ParallaxOcclusionWGSL) at Height's Scale and layer counts. Unlit, toon, transmissive, lightmapped and triplanar parts, terrain and the path tracer ignore it.
	HeightTexture *Texture
	// Height holds the depth (Scale, in repeats of the textures it shifts) and the MinLayers and MaxLayers steps HeightTexture is shaded with; a zero Scale disables parallax, and zero layer counts take render3d.DefaultHeightMinLayers and DefaultHeightMaxLayers. Texture and Sampler are not used by Renderer.
	Height render3d.HeightFeature
	// TintMaskTexture is the channel-packed tint mask, linear RGBA, whose red, green, blue and alpha weight how much TintMask's four colors tint the base color texel at the same UVs (render3d.TintMaskFeature), or nil for none. Renderer draws a lit part with one on its feature pipeline, as it does rim or sheen, carrying the mask in the part's lobe map array, so the base color is tinted before lighting, shadows, image-based light and probes; that pipeline shades no clear coat. Unlit, toon, transmissive and lightmapped parts, terrain, the path tracer and ExportGLB ignore it.
	TintMaskTexture *Texture
	// TintMask holds the linear RGB colors of TintMaskTexture's four regions, each channel in [0, 1]; the zero value is black, so set every region (render3d.WhiteTintColors leaves them untinted). Renderer reads them on every draw, so changing them recolors a registered part without registering it again. Texture and Sampler are not used by Renderer.
	TintMask render3d.TintMaskFeature
	// DisplacementTexture is the linear map Displacement moves the surface by, or nil for none. Only the path tracer (render3d/lightbake's RenderCamera) displaces geometry; Renderer draws the part undisplaced.
	DisplacementTexture *Texture
	// Displacement is how far and which way DisplacementTexture moves the surface; a zero Scale disables it.
	Displacement render3d.DisplacementFeature
	// OcclusionStrength blends the occlusion map in from 0 (none) to 1 (full), as glTF's occlusionTexture.strength; it is 0 when OcclusionTexture is nil.
	OcclusionStrength float32
	// AlphaMode says how the base color's alpha is used: ignored, a cutout at AlphaCutoff, or blended over what is behind.
	AlphaMode render3d.AlphaMode
	// AlphaCutoff is the alpha below which a render3d.AlphaMask surface is discarded.
	AlphaCutoff float32
	// AlphaHash discards fragments whose base color alpha is at or below a deterministic screen-space hash threshold while drawing on the opaque, depth-writing pipeline.
	AlphaHash bool
	// DoubleSided draws the back faces too, lit from the side the viewer sees.
	DoubleSided bool
	// Unlit draws the surface at its base color times its base color texture plus emissive without lighting, shadows, IBL or probes, while still applying scene fog, exposure and tone mapping.
	Unlit bool
	// CullFront culls the front faces instead of the back ones, for a part seen from inside such as a dome or a room. A material file's cull: front sets DoubleSided with it, since every face the viewer then sees is a back face.
	CullFront bool
	// DepthWrite says whether the part writes depth; the zero value, DepthWriteAuto, writes it unless AlphaMode is render3d.AlphaBlend.
	DepthWrite DepthWriteMode
	// RenderQueueOffset adjusts relative draw order within opaque or transparent passes (lower offsets draw first, matching MToon renderQueueOffsetNumber in [-9, 9]).
	RenderQueueOffset int
	// VertexColors draws a CSG part's vertex colors, which it carries where a csg.mesh operand's glTF COLOR_0 reaches its surface (opaque white elsewhere), multiplied into the base color and alpha as a glTF model's COLOR_0 is. A material file's vertexColors sets it. Build keeps a glTF model's COLOR_0 on Part.VertexColors whether it is set or not, and primitive shapes carry no vertex colors.
	VertexColors bool
	// Blend selects how a blended part mixes with what is beneath it; Renderer applies it only when AlphaMode is render3d.AlphaBlend, drawing the part in the transparent pass, back to front with the other blended parts. Transmissive parts and baked-lightmap parts draw with MaterialBlendNormal whatever it says.
	Blend MaterialBlend
	// NoDepthTest draws the part without testing depth, over whatever is already drawn; Renderer draws such parts after the other parts of their pass.
	NoDepthTest bool
	// DepthLayer pulls the part's depth toward the camera (positive) or pushes it away (negative) by render3d.ApplyDepthLayer's step per unit, a few depth-buffer units at every camera distance, so an overlay that lies on another surface, such as a decal, trim, sign, road marking or rug, draws over it without z-fighting; screen positions do not move. It is clamped to [-render3d.MaxDepthLayer, render3d.MaxDepthLayer], and 0 leaves depth unchanged. Build takes it from a glTF material's extras.depthLayer (or depth_layer) and a material file's depthLayer. Renderer applies it in every pass that draws the part's depth from the camera, the SSAO and SSR prepasses included; parts with a custom Shader, terrain foliage, fur and outlines ignore it.
	DepthLayer float32
	// UVTransform scales and offsets the texture coordinates every texture is sampled at (uv * Scale + Offset), as a material file's uv block sets it; Renderer applies it per draw, so parts that share a mesh keep sharing it. The zero value is the identity.
	UVTransform render3d.UVTransform
	// UVRotation is an optional counter-clockwise UV rotation in radians written to KHR_texture_transform by ExportGLB; zero means no rotation.
	UVRotation float32
	// UVTexCoord is an optional non-negative UV set index ExportGLB writes as the texCoord of each texture when non-zero; zero uses TEXCOORD_0.
	UVTexCoord int
	// Shader is non-nil when the material comes from a material file with a custom .wgsl or .kage shader; Renderer draws it through render3d.CustomMaterial instead of the built-in PBR pipeline. It is a pointer so Material stays comparable.
	Shader *CustomShader
	// ShaderGraph is non-nil when the material comes from a material file referencing a declarative *.shadergraph.yaml file; Renderer draws it through render3d.NodeMaterial and lightbake.RenderCamera evaluates its graph IR on the CPU. It is a pointer so Material stays comparable.
	ShaderGraph *NodeShader
	// ClipPlanes optionally specifies per-material world-space clipping planes evaluated in addition to Renderer.ClipPlanes. It is a pointer so Material stays comparable.
	ClipPlanes *render3d.ClipPlanes
	// Triplanar projects the material's textures along the three object-space axes (YZ, XZ, XY) blended by normal weights instead of reading mesh UVs, using UVTransform as repeats per object-space meter and post-scale offset. Lightmapped parts do not use it.
	Triplanar bool
	// OutlineColor is the linear RGBA color of the inverted-hull silhouette outline pass; an alpha of 0 disables the outline.
	OutlineColor math3d.Vec4
	// OutlineWidth is the extrusion thickness of the inverted-hull silhouette outline pass: in pixels at the render target's height (times RendererOptions.OutlinePixelScale) when OutlineScreen is true, or in world units when OutlineScreen is false. Non-positive disables the outline.
	OutlineWidth float32
	// OutlineScreen extrudes outline vertices along their projected normal in clip space (width in pixels at the render target's height) instead of in world space.
	OutlineScreen bool
	// OutlineWidthSource scales OutlineWidth per vertex, so lines thin out at eyes, fingertips and hair tips and vanish along seams; the zero value scales nothing.
	OutlineWidthSource OutlineWidthSource
	// Shading selects how the surface is lit when it is not Unlit, has no custom Shader, and Renderer's shading is ShadingLit; the zero value is MaterialPBR. Renderer draws a MaterialToon part with cel shading unless it is transmissive, has a baked lightmap, or is a terrain foliage part, which keep PBR shading; a toon part draws without its normal map.
	Shading MaterialShading
	// Toon holds the cel-shading controls when Shading is MaterialToon.
	Toon ToonShading
	// Rim adds optional view-edge rim lighting on lit surfaces; a zero Amount disables it. Lightmapped parts, transmissive parts, toon parts and terrain ignore it.
	Rim render3d.RimFeature
	// Backlight adds optional thin-surface wrapped back-face diffuse lighting in linear RGB; a zero Color disables it. Lightmapped parts, transmissive parts, toon parts and terrain ignore it.
	Backlight render3d.BacklightFeature
	// Anisotropy selects optional anisotropic GGX highlights (KHR_materials_anisotropy); a zero Strength disables it. FlowMap and FlowSampler are not used by Renderer. Lightmapped parts, transmissive parts, toon parts and terrain ignore it. Build gives each part with UVs that sets it, or AnisotropyTexture, Mesh.Tangents as it does for NormalTexture, since glTF requires a tangent space for the anisotropy ExportGLB writes.
	Anisotropy render3d.AnisotropyFeature
	// Sheen adds an optional Charlie sheen layer (KHR_materials_sheen) in linear RGB; a zero Color disables it. Lightmapped parts, transmissive parts, toon parts and terrain ignore it.
	Sheen render3d.SheenFeature
	// Subsurface adds optional subsurface scattering (KHR_materials_diffuse_transmission, with KHR_materials_volume's attenuationDistance as its Radius); a zero Amount disables it. Lightmapped parts, transmissive parts, toon parts and terrain ignore it.
	Subsurface render3d.SubsurfaceFeature
	// SheenColorTexture is glTF's sheenColorTexture, an sRGB image whose RGB multiplies Sheen.Color, and SheenRoughnessTexture its sheenRoughnessTexture, a linear image whose alpha multiplies Sheen.Roughness; each is nil for none. Renderer and the path tracer sample them where they shade Sheen, at their LobeUVs.
	SheenColorTexture, SheenRoughnessTexture *Texture
	// SubsurfaceTexture is glTF's diffuseTransmissionTexture, a linear image whose alpha multiplies Subsurface.Amount, and SubsurfaceColorTexture its diffuseTransmissionColorTexture, an sRGB image whose RGB multiplies Subsurface.Color; each is nil for none. Renderer and the path tracer sample them where they shade Subsurface.
	SubsurfaceTexture, SubsurfaceColorTexture *Texture
	// Volume preserves glTF volume optics independently of the diffuse scattering approximation. The zero value means no explicit volume.
	Volume MaterialVolume
	// ThicknessTexture is the linear green-channel multiplier for volume thickness and solid subsurface shading.
	ThicknessTexture *Texture
	// Matcap is a pre-uploaded spherical MatCap texture used when Shading is MaterialShadingMatcap. When nil, Renderer uploads MatcapImage (if set) or falls back to a 1x1 white MatCap texture.
	Matcap *render3d.GPUTexture
	// MatcapImage is an optional CPU image uploaded as an sRGB spherical MatCap texture when Shading is MaterialShadingMatcap and Matcap is nil.
	MatcapImage image.Image
	// Wireframe draws the part's triangle edges using a portable barycentric wireframe pass instead of solid shading when Renderer's shading is non-auxiliary.
	Wireframe bool
	// WireframeColor is the linear RGBA color of the wireframe edges when Wireframe is true; a zero value falls back to BaseColor (or opaque white when BaseColor is also zero).
	WireframeColor [4]float32
	// WireframeWidth is the wireframe edge thickness in pixels when Wireframe is true; non-positive values default to 1.5.
	WireframeWidth float32
	// Bevel rounds the shading normal near the object's edges in path-traced renders (lightbake.RenderCamera); a zero Radius disables it. Renderer ignores it.
	Bevel MaterialBevel
	// AmbientOcclusion tints the base color where geometry is near in path-traced renders (lightbake.RenderCamera); a zero Radius or Strength disables it. Renderer ignores it.
	AmbientOcclusion MaterialAmbientOcclusion
	// AnisotropyTexture is glTF's anisotropyTexture, a linear image whose red and green hold the highlight direction in tangent space and whose blue multiplies Anisotropy.Strength, or nil for none. Renderer does not sample it; ExportGLB writes it back with KHR_materials_anisotropy.
	AnisotropyTexture *Texture
	// Specular carries KHR_materials_specular, which Build fills from a glTF model and ExportGLB writes back. Renderer draws a part whose Specular changes the reflection (HasSpecularLayer) with the specular-layer variant of its feature pipeline, which scales and tints the dielectric reflection as render3d.EvaluatePBRSpecularLayer does and lays the material's clearcoat factor over it; lightmapped, transmissive, toon and terrain parts ignore it.
	Specular MaterialSpecular
	// SpecularTexture is glTF's specularTexture, a linear image whose alpha multiplies Specular.Factor, and SpecularColorTexture its specularColorTexture, an sRGB image whose RGB multiplies Specular.Color; each is nil for none and needs Specular.Enabled. Renderer samples them where it draws Specular, at their LobeUVs.
	SpecularTexture, SpecularColorTexture *Texture
	// Iridescence carries KHR_materials_iridescence; the zero value means none. Build fills it from a glTF model and ExportGLB writes it back. Renderer draws a part with a film (HasSpecularLayer) as it draws Specular, with the thin-film interference render3d.EvaluatePBRSpecularLayer evaluates.
	Iridescence MaterialIridescence
	// IridescenceTexture is glTF's iridescenceTexture, a linear image whose red multiplies Iridescence.Factor, and IridescenceThicknessTexture its iridescenceThicknessTexture, a linear image whose green picks the film thickness between Iridescence.ThicknessMinimum and ThicknessMaximum; each is nil for none. Renderer samples them where it draws Iridescence.
	IridescenceTexture, IridescenceThicknessTexture *Texture
	// Dispersion is KHR_materials_dispersion's dispersion, 20 divided by the Abbe number of the volume's material, 0 or more; 0 means none. Renderer does not draw it.
	Dispersion float32
	// SlotUVs configures per-slot UV transforms (Scale, Offset, Rotation, Center) and UV channel indices (0 = TEXCOORD_0, 1 = TEXCOORD_1) for base color, metallic-roughness, normal, occlusion, emissive, alpha, bump, displacement, detail, and anisotropy flow maps.
	SlotUVs render3d.MaterialSlotUVs
	// LobeUVs gives the maps of the extension lobes (clearcoat, transmission, volume, sheen, diffuse transmission, specular, iridescence and anisotropy) UV sets and transforms of their own; nil draws them at the UVs of the base color map. Build sets it for a glTF material whose lobes read other UVs than that, and the parts of the material share it, so replace it rather than change it. Lightmapped parts, instanced drawables, terrain foliage, HLOD proxies and the extended MToon shader sample every map at the UVs of the base color map, whatever it and SlotUVs say.
	LobeUVs *MaterialLobeUVs
	// AlphaMap is an optional separate grayscale alpha texture (red channel) multiplied into final alpha independently of BaseColorTexture.A.
	AlphaMap *Texture
	// BumpMap is an optional linear height map (red channel) perturbing the shading normal via screen-space derivatives scaled by BumpScale.
	BumpMap *Texture
	// BumpScale controls bump perturbation strength when BumpMap is set.
	BumpScale float32
	// DisplacementMap is an optional linear height map (red channel) displacing local vertex positions along local normals in the vertex shader by (h * DisplacementScale + DisplacementBias).
	DisplacementMap *Texture
	// DisplacementScale multiplies DisplacementMap height in local mesh units.
	DisplacementScale float32
	// DisplacementBias shifts DisplacementMap height in local mesh units.
	DisplacementBias float32
	// DetailAlbedoTexture, DetailNormalTexture, and DetailMaskTexture supply optional detail albedo, tangent-space detail normal, and mask maps blended onto the base surface.
	// DetailAlbedoTexture and DetailNormalTexture sample SlotUVs.Detail (falling back to DetailUVSet), whereas DetailMaskTexture always samples untransformed TEXCOORD_0 (in.uv0).
	DetailAlbedoTexture *Texture
	DetailNormalTexture *Texture
	DetailMaskTexture   *Texture
	// DetailBlend selects how DetailAlbedoTexture blends with base color (Multiply, Add, Overlay).
	DetailBlend render3d.DetailBlendMode
	// DetailUVSet selects TEXCOORD_0 (0) or TEXCOORD_1 (1) for detail maps when SlotUVs.Detail.UVSet is 0.
	DetailUVSet uint8
	// DetailNormalScale scales DetailNormalTexture XY perturbation (0 defaults to 1.0).
	DetailNormalScale float32
	// AnisotropyFlowMap is an optional linear RG flow map rotating the tangent-space anisotropy direction ([0, 1] -> [-1, 1]).
	AnisotropyFlowMap *Texture
	// EnvMap overrides the scene environment cubemap for specular IBL reflections on this material.
	EnvMap *render3d.GPUCubemap
	// EnvMapRotation rotates the lookup direction for EnvMap (zero quaternion = identity).
	EnvMapRotation math3d.Quat
	// EnvMapIntensity scales per-material EnvMap reflections (0 defaults to 1.0 when EnvMap is set).
	EnvMapIntensity float32
	// NoReceiveShadow skips shadow-map evaluation when true while keeping direct lighting, IBL, and shadow casting independent (zero value receives shadows, #4269).
	NoReceiveShadow bool
	// ShadowCatcher draws the part as a transparent shadow receiver (analogous to Three.js ShadowMaterial) outputting vec4(ShadowColor, (1 - combinedVisibility) * ShadowOpacity) from active directional/CSM, spot, and point shadow maps (#4269).
	ShadowCatcher bool
	// ShadowColor is the linear RGB color of cast shadows when ShadowCatcher is true (zero is black).
	ShadowColor [3]float32
	// ShadowOpacity is the maximum opacity in [0, 1] of cast shadows when ShadowCatcher is true; non-positive values default to 1.
	ShadowOpacity float32
	// RenderState optionally overrides color write mask, blending, blend constant, depth compare/write, hardware depth bias, and stencil state on this material's GPU pipeline.
	RenderState render3d.PipelineRenderState
	// NoFog skips scene fog attenuation on this material.
	NoFog bool
	// NoToneMap skips scene tone mapping on this material while preserving sRGB/linear output encoding.
	NoToneMap bool
	// FlatShading computes geometric face normals per fragment via screen-space derivatives (dpdx/dpdy on world position) instead of interpolated vertex normals.
	FlatShading bool
	// Dithering applies 8-bit output debanding before final quantization.
	Dithering bool
}

// MaterialBevel carries a material file's bevel block.
type MaterialBevel struct {
	Radius  float32 // World units.
	Samples int     // Probe rays per hit, 0 for the path tracer's default.
}

// MaterialAmbientOcclusion carries a material file's ambientOcclusion block.
type MaterialAmbientOcclusion struct {
	Radius   float32     // World units.
	Strength float32     // From 0 to 1.
	Color    math3d.Vec3 // Linear RGB that occluded points take.
	Samples  int         // Occlusion rays per hit, 0 for the path tracer's default.
}

// MaterialSpecular carries KHR_materials_specular in glTF's terms. glTF draws a material without the extension as Factor 1 and a white Color, so the zero value, with Enabled false, means none.
type MaterialSpecular struct {
	// Enabled says the material has the extension; Factor and Color are ignored without it.
	Enabled bool
	// Factor is specularFactor, from 0 to 1: the strength of the dielectric specular reflection.
	Factor float32
	// Color is specularColorFactor, linear RGB each 0 or more, scaling the dielectric F0; glTF clamps the product to 1.
	Color math3d.Vec3
}

// MaterialIridescence carries KHR_materials_iridescence in glTF's terms. A glTF film always has an IOR of 1 or more, so the zero value means none.
type MaterialIridescence struct {
	// Factor is iridescenceFactor, from 0 to 1: how much of the surface the thin film covers.
	Factor float32
	// IOR is iridescenceIor, the film's index of refraction, 1 or more; 0 uses glTF's default 1.3.
	IOR float32
	// ThicknessMinimum and ThicknessMaximum are the film's thickness range in nanometers, each 0 or more; the film is ThicknessMaximum thick without IridescenceThicknessTexture, and mix(ThicknessMinimum, ThicknessMaximum, green) thick with it, so a minimum above the maximum, which glTF allows, inverts the map.
	ThicknessMinimum, ThicknessMaximum float32
}

// MaterialVolume carries KHR_materials_volume parameters in their original units.
type MaterialVolume struct {
	ThicknessFactor     float32     // Mesh units, zero for a thin surface.
	AttenuationDistance float32     // World units, +Inf for the unbounded glTF default.
	AttenuationColor    math3d.Vec3 // Linear RGB after one attenuation distance.
}

// ColorChannel names one channel of an RGBA color or texel.
type ColorChannel uint8

const (
	// ColorChannelNone reads no channel.
	ColorChannelNone ColorChannel = iota
	ColorChannelR
	ColorChannelG
	ColorChannelB
	ColorChannelA
)

// colorChannelFromName returns the channel a material file names "r", "g", "b" or "a", ColorChannelNone for anything else.
func colorChannelFromName(s string) ColorChannel {
	switch s {
	case "r":
		return ColorChannelR
	case "g":
		return ColorChannelG
	case "b":
		return ColorChannelB
	case "a":
		return ColorChannelA
	}
	return ColorChannelNone
}

// OutlineWidthSource says what scales a material's outline width at each vertex. Both factors multiply OutlineWidth in screen and world space alike, and a surface whose factor is 0 at all three corners of a triangle draws no outline there.
type OutlineWidthSource struct {
	// VertexChannel multiplies the width by that channel of the part's Part.VertexColors (a glTF model's COLOR_0), clamped to [0, 1]; a part without vertex colors keeps its full width.
	VertexChannel ColorChannel
	// Texture is a linear image whose TextureChannel multiplies the width, sampled in the outline's vertex stage at the UVs and UVTransform the base color texture uses, or nil for none. TextureChannel ColorChannelNone reads red.
	Texture        *Texture
	TextureChannel ColorChannel
}

// FeatureUniform returns the render3d.MaterialFeatureUniform carrying m's rim, backlight and anisotropy settings.
func (m Material) FeatureUniform() render3d.MaterialFeatureUniform {
	return featureUniform(&m)
}

// LobeUniform returns the render3d.MaterialLobeUniform carrying m's sheen and subsurface settings.
func (m Material) LobeUniform() render3d.MaterialLobeUniform {
	return lobeUniform(&m)
}

// HasFeatures reports whether m enables any optional lit-pass shading feature (rim, backlight, anisotropy, sheen, subsurface, a tint mask, or a specular layer as HasSpecularLayer reports it).
func (m Material) HasFeatures() bool {
	return hasFeatures(&m)
}

// featureUniform, lobeUniform and hasFeatures are Material.FeatureUniform, LobeUniform and HasFeatures taking a pointer: Material is over 1.6 KB, and Renderer.checkMaterialFeatures evaluates them for every drawn part on every frame, where the value receivers' copies dominated its cost.
func featureUniform(m *Material) render3d.MaterialFeatureUniform {
	return render3d.MaterialFeatureUniform{
		RimAmount:          m.Rim.Amount,
		RimTint:            m.Rim.Tint,
		AnisotropyStrength: m.Anisotropy.Strength,
		AnisotropyRotation: m.Anisotropy.Rotation,
		BacklightColor:     math3d.Vec3{X: m.Backlight.Color[0], Y: m.Backlight.Color[1], Z: m.Backlight.Color[2]},
	}
}

func lobeUniform(m *Material) render3d.MaterialLobeUniform {
	return render3d.MaterialLobeUniform{Sheen: m.Sheen, Subsurface: m.Subsurface}
}

func hasFeatures(m *Material) bool {
	return featureUniform(m).Enabled() || lobeUniform(m).Enabled() || m.TintMaskTexture != nil || hasSpecularLayer(m)
}

// HasSpecularLayer reports whether m's KHR_materials_specular or KHR_materials_iridescence changes the reflection its IOR alone gives: Specular.Enabled with a Factor other than 1, a Color other than white or a specular texture, or a film with an Iridescence.Factor above 0 that is thick somewhere (ThicknessMaximum above 0, or ThicknessMinimum above 0 with an IridescenceThicknessTexture). Spelled-out defaults report false, so such a part keeps the pipeline it draws with without the extensions.
func (m Material) HasSpecularLayer() bool {
	return hasSpecularLayer(&m)
}

// SpecularLayerUniform returns the render3d.SpecularLayerUniform carrying m's specular and iridescence settings and its effective IOR: glTF's defaults (factor 1, white) when Specular.Enabled is off, and no film unless HasSpecularLayer finds one.
func (m Material) SpecularLayerUniform() render3d.SpecularLayerUniform {
	return specularLayerUniform(&m)
}

// hasSpecularLayer and specularLayerUniform are Material.HasSpecularLayer and SpecularLayerUniform taking a pointer, for the same reason as featureUniform.
func hasSpecularLayer(m *Material) bool {
	s := &m.Specular
	if s.Enabled && (s.Factor != 1 || s.Color != (math3d.Vec3{X: 1, Y: 1, Z: 1}) || m.SpecularTexture != nil || m.SpecularColorTexture != nil) {
		return true
	}
	return hasFilm(m)
}

// hasFilm reports whether m's iridescence film covers some of the surface and is thick somewhere its thickness map may leave it.
func hasFilm(m *Material) bool {
	ir := &m.Iridescence
	return ir.Factor > 0 && (ir.ThicknessMaximum > 0 || (m.IridescenceThicknessTexture != nil && ir.ThicknessMinimum > 0))
}

func specularLayerUniform(m *Material) render3d.SpecularLayerUniform {
	l := render3d.DefaultSpecularLayer()
	if s := &m.Specular; s.Enabled {
		l.SpecularFactor, l.SpecularColor = s.Factor, [3]float32{s.Color.X, s.Color.Y, s.Color.Z}
	}
	u := render3d.SpecularLayerUniform{IOR: m.EffectiveIOR()}
	if ir := &m.Iridescence; hasFilm(m) {
		l.IridescenceFactor, l.IridescenceIOR, l.IridescenceThickness = ir.Factor, ir.IOR, ir.ThicknessMaximum
		u.ThicknessMin = ir.ThicknessMinimum
	}
	u.Layer = l
	return u
}

// HasOutline reports whether m draws an inverted-hull outline: no custom Shader, opaque, cutout or alpha-hashed mode (not AlphaBlend), finite positive OutlineWidth, and positive finite OutlineColor alpha.
func (m Material) HasOutline() bool {
	return m.Shader == nil && m.ShaderGraph == nil &&
		m.AlphaMode != render3d.AlphaBlend &&
		m.OutlineWidth > 0 &&
		!math.IsNaN(float64(m.OutlineWidth)) &&
		!math.IsInf(float64(m.OutlineWidth), 0) &&
		m.OutlineColor.W > 0 &&
		!math.IsNaN(float64(m.OutlineColor.W)) &&
		!math.IsInf(float64(m.OutlineColor.W), 0)
}

// DepthWriteMode says whether a part writes depth.
type DepthWriteMode uint8

const (
	// DepthWriteAuto writes depth for opaque and cutout parts and not for blended ones.
	DepthWriteAuto DepthWriteMode = iota
	// DepthWriteOn always writes depth.
	DepthWriteOn
	// DepthWriteOff never writes depth.
	DepthWriteOff
)

// EffectiveIOR returns m.IOR, defaulting to render3d.DefaultMaterialIOR (1.5) when m.IOR is zero.
func (m Material) EffectiveIOR() float32 {
	if m.IOR == 0 {
		return render3d.DefaultMaterialIOR
	}
	return m.IOR
}

// drawsTransmission reports whether Renderer draws m as a transmissive surface: it transmits light, is lit, has no custom Shader, and has no per-material shading override.
func drawsTransmission(m *Material) bool {
	return m.Transmission > 0 && !m.Unlit && m.Shader == nil && m.ShaderGraph == nil && !hasPerMaterialShading(m)
}

// KTX2Data holds the encoded bytes of a KTX2 container shared across materials that sample it.
type KTX2Data struct {
	// Bytes are the encoded KTX2 file bytes passed to render3d.LoadKTX2.
	Bytes []byte
}

// EncodedImage holds the original encoded bytes and MIME type of a decoded
// [Texture.Image], so [ExportGLB] can write them unchanged without re-encoding.
type EncodedImage struct {
	// Bytes are the original encoded image bytes (such as PNG, JPEG, or WebP).
	Bytes []byte
	// MimeType is the normalized MIME type of Bytes, such as "image/png", "image/jpeg", or "image/webp".
	MimeType string
}

// Texture is an image or KTX2 container a Material samples. Build returns one *Texture per image and sampler, which every material that uses them shares, so a renderer uploads each once.
type Texture struct {
	// Name says where the image came from, such as "models/crate.glb image 0" or "textures/stone.png", for debug labels.
	Name string
	// Image is the decoded PNG, JPEG, or WebP image, or a render3d.EncodedImage with Assets.KeepImagesPacked: sRGB color for a base color or emissive texture, linear data for a metallic-roughness, normal or occlusion texture. Nil when KTX2 is set.
	Image image.Image
	// Encoded holds the original encoded bytes and MIME type of Image when decoded without modifying its pixels. ExportGLB writes Bytes unchanged when non-nil, glTF can carry MimeType (image/png, image/jpeg, or image/webp via EXT_texture_webp), and Image was not replaced or mutated after import; otherwise it encodes Image as PNG. Nil for procedurally generated, channel-packed, or modified textures.
	Encoded *EncodedImage
	// KTX2 holds the encoded KTX2 container when the texture comes from a .ktx2 material texture or a glTF KHR_texture_basisu image, for render3d.LoadKTX2 at upload. Nil for PNG and JPEG textures.
	KTX2 *KTX2Data
	// Sampler is how the image is filtered and wrapped: the glTF texture's sampler, or the material file's sampler (with a KTX2 file's game.filter applied when present).
	Sampler render3d.SamplerOptions
	// Mipmaps reports whether the texture carries or needs a mip chain.
	Mipmaps bool
	// Precision is how many bits per channel Renderer keeps when it uploads a 16-bit or float Image: render3d.TexturePrecision8 (the zero value) for every texture but a custom shader texture its material file's params.texturePrecision names.
	Precision render3d.TexturePrecision
	// MaxDimension caps the decoded width and height of Image at upload time
	// (preserving aspect ratio) for 8-bit textures (Precision == render3d.TexturePrecision8),
	// covering both packed [render3d.EncodedImage] textures decoded lazily by
	// unpackAhead or [render3d.Uploader] and eagerly decoded CPU images. Values <= 0
	// mean uncapped.
	//
	// Build populates MaxDimension from [Assets.MaxTextureDimensionFor] and
	// [Assets.MaxTextureDimension]. Callers may also inspect or override MaxDimension
	// directly on a [Built] texture before passing it to [NewRenderer] or [Renderer.Add].
	// KTX2 compressed textures, OpenEXR/HDR images, and non-8-bit Precision textures
	// are unchanged.
	MaxDimension int

	// key is the canonical texture cache key set by Build/BuildObject/BuildPrefab
	// so Renderer shares GPU textures across dynamically added Built instances.
	key textureKey
	// gltfLabel is the debug label assigned by decodeGLTFTexture ("image N" or
	// "image N (name)"), and gltfImageName is the source glTF image's own name.
	// When Name still equals gltfLabel, ExportGLB writes gltfImageName instead
	// of Name so load/export round trips do not nest wrappers and unnamed glTF
	// images stay unnamed.
	gltfLabel     string
	gltfImageName string
	// sourceImageHash records a fingerprint of Image when an importer attaches
	// Encoded, so ExportGLB detects replacements or in-place pixel mutations.
	sourceImageHash    uint64
	hasSourceImageHash bool
}

// SourceName returns the own name of the glTF image t was decoded from, which ExportGLB writes as the image's name while Name keeps the label Build gave it, such as "wood" for "image 0 (wood)". It returns "" for an unnamed image and for a texture that does not come from a glTF image.
func (t *Texture) SourceName() string {
	return t.gltfImageName
}

// Part is one piece of geometry a node draws with one material.
type Part struct {
	// Mesh is the triangle geometry in the space of the node that draws it.
	Mesh render3d.Mesh
	// VertexColors holds the glTF primitive's COLOR_0 values as linear RGBA, one per vertex of Mesh (so they follow Mesh when a primitive without normals is flat-shaded, simplified into a generated LOD, deformed, or expanded per corner by a lightmap sidecar). Mesh.LinearColors carries the same slice so callers passing Mesh directly to render3d.Mesh.Subdivide or render3d.SimplifyMesh keep linear vertex colors without precision loss. VEC3 COLOR_0 accessors expand to alpha 1. Renderer uploads both rigid and skinned parts (glTF skins and envelope skins) with VertexColors through render3d's colored vertex pipelines and multiplies the base color and alpha by them (even when an object's material file replaces the glTF materials); transmissive parts (Material.Transmission above 0, not unlit) and custom-shader parts keep drawing without vertex colors. It is nil when the primitive has no COLOR_0, and for parts that are not from glTF models unless populated by the caller.
	VertexColors []math3d.Vec4
	// MeshID identifies Mesh among the meshes of one Built, from 0 up: parts that draw the same glTF primitive or primitive shape share it, as render3d.DrawItem.MeshID expects.
	MeshID uint32
	// Material is the surface Mesh draws with.
	Material Material
	// MaterialID identifies Material among the materials of one Built, from 0 up, shared by the parts that use the same glTF material or material file.
	MaterialID uint32
	// Variants are the materials the part draws with under the KHR_materials_variants variants of Built.Variants that its glTF primitive maps, ordered by PartVariant.Variant. Renderer draws Material; ExportGLB writes Variants as the primitive's mappings. It is nil unless BuildWith ran with BuildOptions.MaterialVariants, for a part without mappings, and when a material file replaces the model's materials. A variant whose material's base color texture reads another UV set or KHR_texture_transform than Material's is left out, because the part's mesh UVs follow Material's, and ExportGLB reports it as "material_variant".
	Variants []PartVariant
	// Lightmap optionally binds this part to a baked lightmap from the scene's .lightmaps.yaml sidecar or a glTF MOZ_lightmap/EXT_lightmap/extras.lightmap material extension.
	Lightmap *PartLightmap
	// LODs are the detail levels for this part, ordered from finest (index 0, matching Mesh and MeshID) to coarsest. Empty when the part has only one detail level.
	LODs []PartLOD
	// Skin holds the joint influences of each of Mesh's vertices when the part is skinned to its Drawable's Skin, or nil for a rigid part. A skinned part's LODs are skinned too, except for rigid ones such as a far card (PartLOD.Skin), and Renderer poses the level it draws.
	Skin *PartSkin
	// NoReceiveShadow skips shadow-map evaluation for this part when true while keeping direct lighting, IBL, and shadow casting independent (#4269).
	NoReceiveShadow bool

	// lodLevels is the prebuilt render3d.LODLevel slice for AppendDrawItems so frame submission does not allocate.
	lodLevels []render3d.LODLevel
	// lodGate, when not nil, limits the part to one level of its drawable's lodGroup; LODs is then empty.
	lodGate *lodGate
	// skinJoints is the PartLOD.SkinJoints of the LOD level the part is built from or stands for (attachPartLODs, lodItemPart), nil for a drawable's own part.
	skinJoints []int
	// skinUnbound marks a part built from a glTF primitive with joint influences that no skin poses, which attachPartLODs does not take for a rigid level of a skinned part (matchLODSkins).
	skinUnbound bool
	// meshKey and materialKey carry the canonical resource keys assigned by
	// Build/BuildObject/BuildPrefab so Renderer shares GPU meshes and materials
	// across dynamically added Built instances.
	meshKey meshKey
	// meshName is the name of the glTF mesh the part comes from, or "".
	meshName      string
	materialKey   materialKey
	morph         *render3d.MorphMesh
	morphRawNames []string
	// morphBounds caches the bounds of Mesh at the drawable's morph weights for AppendDrawItems, and its vertices for the mesh collider of an envelope skin.
	morphBounds morphBoundsCache
	// materialName is the source glTF material's name, which ExportGLB writes and SourceMaterialName returns; it is empty for unnamed and default glTF materials and for material files.
	materialName string
	// gltfMatIndexPlus1 stores prim.Material+1 for parts built directly from a glTF material (0 for default/non-glTF/overridden materials), so Model.ApplyPointers can target live parts by glTF material index without mutating *gltf.Document.
	gltfMatIndexPlus1 int
	// cloth links a deforming cloth3d part back to its *Cloth so Renderer.Prepare detects revision changes.
	cloth *Cloth
	// softBody links a part BuildSoftBodies deforms back to its *SoftBody so Renderer.Prepare rewrites its vertices when the revision advances and uploads a new mesh when tearing changes its topology.
	softBody *SoftBody
	// droppedVariants describes the variants left out of Variants because their material reads other UVs than the mesh carries, for ExportGLB to report as "material_variant".
	droppedVariants []string
	// dropped is set once DropUploadedData freed the part's vertex attributes.
	dropped *droppedData
	// gpuSkinUploaded is set once a Renderer uploaded this skinned part's immutable GPU skin buffers.
	// cpuSkinRequired is set if any Renderer needs this part's CPU skinning attributes at runtime.
	gpuSkinUploaded bool
	cpuSkinRequired bool
	// meshBounds caches Mesh.Bounds() when known from a cached glTF primitive so attach() skips rescanning vertices.
	meshBounds    math3d.AABB
	hasMeshBounds bool
	// sharedMorphMesh is true while this morphed part shares its zero-weight base
	// MeshID, meshKey, and immutable *render3d.MorphMesh template across instances;
	// the first non-zero SetMorphWeights materializes a unique MeshID and private
	// MorphMesh copy lazily.
	sharedMorphMesh bool
}

// PartVariant is the material a [Part] draws with under one KHR_materials_variants variant. It reads the part's UVs, which follow the base color texture of the part's own Material.
type PartVariant struct {
	// Variant indexes Built.Variants.
	Variant int
	// Material is the surface the part draws with under the variant, with a material file's shading laid over it when the object sets ObjectDoc.MaterialOverlay.
	Material Material
	// MaterialID identifies Material among the materials of one Built, as Part.MaterialID does; a material only variants use has one too and is counted in Built.Materials.
	MaterialID uint32

	materialKey materialKey
	// materialName is the source glTF material's name, which ExportGLB writes and SourceMaterialName returns.
	materialName string
}

// Drawable is a node that draws geometry: an object's node, or a node Build made for a node of the object's model.
type Drawable struct {
	// Node is the scene3d node the parts are drawn at; its LocalBounds hold the parts' bounds.
	Node *scene3d.Node
	// Object is the ID of the scene object the drawable belongs to.
	Object string
	// Parts are what the node draws, in the order the model lists them.
	Parts []Part
	// Shadow controls how the drawable participates in shadow and main passes (#1370).
	Shadow render3d.ShadowMode
	// Rays is how the drawable takes part in a path-traced image.
	Rays RayFlags
	// NoReceiveShadow skips shadow-map evaluation for all parts of this drawable when true while keeping direct lighting, IBL, and shadow casting independent (#4269).
	NoReceiveShadow bool
	// LightMask overrides the 32-bit 3D render-layer bitmask matched against lights' LightMask; 0 falls back to Node.Layer (#4864).
	LightMask uint32
	// ShadowMask overrides the 32-bit 3D render-layer bitmask matched against lights' ShadowMask; 0 falls back to Node.Layer (#4864).
	ShadowMask uint32
	// VisibilityRange configures distance culling and optional screen-door dither fading (#1370).
	VisibilityRange render3d.VisibilityRange
	// ExtraCullMargin expands the world-space AABB for frustum and occlusion culling (#1370).
	ExtraCullMargin float32
	// SkipOcclusion exempts the drawable from CPU software occlusion culling (#1370).
	SkipOcclusion bool
	// Skin is the skeleton that deforms the parts that have a PartSkin, or nil when the drawable is rigid. Several drawables of one glTF model share the *Skin of the glTF skin they name; a scene object declaring ObjectDoc.Skin gets its own WorldSpace *Skin also recorded in Built.Skins.
	Skin *Skin
	// Instances holds the copies of the parts the drawable draws, from its glTF node's EXT_mesh_gpu_instancing extension, or nil when it draws them once at its node. The node's LocalBounds hold the parts at every instance.
	Instances *Instances
	// MeshExtras, when not empty, is the JSON ExportGLB with ExportOptions.ResourceExtras writes as the extras of the glTF mesh of the drawable's LOD level 0, which gltf.Load reads into gltf.Mesh.Extras; Build leaves it empty. Node extras are the ExtrasAttachmentKey attachment of Node instead.
	MeshExtras json.RawMessage
	// MeshName, when not empty, is the name ExportGLB gives the glTF mesh of the drawable. A coarser LOD level's mesh gets it with an _LOD<n> suffix, but drawables whose levels are identical share one mesh, named after the first of them, even when their MeshNames differ. Build sets it to the name of the glTF mesh the parts come from. Empty names the mesh after Node, or after Object when Node has no name.
	MeshName string
	// LODNodes, indexed by level like Part.LODs, holds what the coarser LOD levels have of their own besides geometry: a place, names, extras and morph weights. Entry 0 is unused, and a level past its end has nothing of its own. Call Built.GeometryChanged after changing which levels have a Node.
	LODNodes []LODNode

	// visObject is the drawable's object when it takes part in an HLOD hand-off, and visParent the HLOD parent the object names; both nil otherwise (#4086).
	visObject, visParent *visibilityObject

	// lodGroup is the chain d switches level with together with other drawables and with its levels drawn at nodes of their own, nil when it switches on its own or not at all.
	lodGroup *lodGroup

	// lodDrawables holds, by level, the copies of d standing for the levels drawn at nodes of their own (syncLODNodes).
	lodDrawables []*Drawable

	// morphRawNames holds the raw glTF morph target names ("" for unnamed targets), nil when the drawable has no morph targets.
	morphRawNames []string
	// morphWeights holds the active per-target weights, updated by SetMorphWeights and uploaded on Renderer.Prepare.
	morphWeights []float32
	// morphGen increments whenever morphWeights changes so any Renderer holding this drawable syncs its GPUMorphMesh.
	morphGen uint64
	// owner links back to the Built scene that created d so lazy copy-on-write
	// morph materialization can allocate a valid unique MeshID below owner.Meshes.
	owner *Built
}

// EffectiveLightLayer returns d.LightMask when non-zero, otherwise render3d.EffectiveLayer(d.Node.Layer).
func (d *Drawable) EffectiveLightLayer() uint32 {
	if d != nil && d.LightMask != 0 {
		return d.LightMask
	}
	if d != nil && d.Node != nil {
		return render3d.EffectiveLayer(d.Node.Layer)
	}
	return scene3d.LayerDefault
}

// EffectiveShadowLayer returns d.ShadowMask when non-zero, otherwise render3d.EffectiveLayer(d.Node.Layer).
func (d *Drawable) EffectiveShadowLayer() uint32 {
	if d != nil && d.ShadowMask != 0 {
		return d.ShadowMask
	}
	if d != nil && d.Node != nil {
		return render3d.EffectiveLayer(d.Node.Layer)
	}
	return scene3d.LayerDefault
}

// MorphTargetNames returns the morph target names of d in target index order, or nil when d is nil or has no morph targets. Each unnamed target falls back to its decimal index ("0", "1", ...).
func (d *Drawable) MorphTargetNames() []string {
	if d == nil || len(d.morphRawNames) == 0 {
		return nil
	}
	out := make([]string, len(d.morphRawNames))
	for i, name := range d.morphRawNames {
		if name != "" {
			out[i] = name
		} else {
			out[i] = strconv.Itoa(i)
		}
	}
	return out
}

// MorphWeights returns a copy of d's active morph target weights, or nil when d is nil or has no morph targets.
func (d *Drawable) MorphWeights() []float32 {
	if d == nil || len(d.morphWeights) == 0 {
		return nil
	}
	return slices.Clone(d.morphWeights)
}

// MorphTargetIndex resolves key to a morph target index on d: exact match against the glTF target names first, then canonical decimal index ("0", "1", ...) as a fallback. It returns -1 when d is nil or key names no target.
func (d *Drawable) MorphTargetIndex(key string) int {
	if d == nil || len(d.morphRawNames) == 0 {
		return -1
	}
	return resolveMorphTargetIndex(d.morphRawNames, key)
}

// SetMorphWeights updates d's active morph target weights, which every coarser LOD level follows until SetLODMorphWeights gives it its own again; the next Renderer.Prepare uploads the blended geometry to the GPU. Passing fewer weights than targets (including nil) zeroes the remaining trailing targets. Passing more weights than targets, a non-finite weight, or calling on a nil drawable returns an error without modifying the current weights.
func (d *Drawable) SetMorphWeights(weights []float32) error {
	if d == nil {
		return errors.New("scenemodel: nil drawable")
	}
	n := len(d.morphRawNames)
	if len(weights) > n {
		return fmt.Errorf("%w: object %q: %d weights for %d morph targets", render3d.ErrInvalidMesh, d.Object, len(weights), n)
	}
	for i, w := range weights {
		if math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) {
			return fmt.Errorf("%w: object %q: morph weight %d is not finite", render3d.ErrInvalidMesh, d.Object, i)
		}
	}
	d.followLODWeights()
	if n == 0 {
		return nil
	}
	changed := false
	for i := range n {
		var next float32
		if i < len(weights) {
			next = weights[i]
		}
		if next != d.morphWeights[i] {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	for i := range n {
		if i < len(weights) {
			d.morphWeights[i] = weights[i]
		} else {
			d.morphWeights[i] = 0
		}
	}
	if anyNonZero(d.morphWeights) {
		d.materializeSharedMorphMeshes()
	}
	d.morphGen++
	d.syncMorphColliderAndBounds()
	return nil
}

// materializeSharedMorphMeshes performs copy-on-write detachment for parts that
// initially shared a zero-weight morphed primitive's MeshID, meshKey, and
// immutable *render3d.MorphMesh template.
func (d *Drawable) materializeSharedMorphMeshes() {
	for i := range d.Parts {
		p := &d.Parts[i]
		if !p.sharedMorphMesh {
			continue
		}
		p.sharedMorphMesh = false
		p.meshKey = meshKey{}
		if d.owner != nil {
			p.MeshID = d.owner.allocRuntimeMeshID()
		}
		if p.morph != nil {
			mmCopy := *p.morph
			mmCopy.Weights = slices.Clone(p.morph.Weights)
			p.morph = &mmCopy
		}
		if len(p.LODs) > 0 {
			p.LODs[0].MeshID = p.MeshID
			p.LODs[0].meshKey = meshKey{}
			p.LODs[0].morph = p.morph
		}
	}
}

// MorphTarget is a named shape key for Drawable.SetMorphTargets: per-vertex deltas added to a part's Mesh, scaled by the target's weight.
type MorphTarget struct {
	// Name is what MorphTargetNames returns, MorphTargetIndex and cutscene morph.<name> tracks resolve, and ExportGLB writes to mesh.extras.targetNames. An empty name falls back to the target's decimal index; non-empty names must be unique.
	Name string
	// Positions holds one position delta per vertex of the part's Mesh.
	Positions []math3d.Vec3
	// Normals optionally holds one normal delta per vertex of the part's Mesh; nil leaves the normals unchanged.
	Normals []math3d.Vec3
	// Tangents optionally holds one tangent xyz delta per vertex of the part's Mesh, added to Mesh.Tangents (the handedness in W is not morphed) and made orthogonal to the morphed normal, as a glTF target's TANGENT is; nil leaves a normal-mapped part to regenerate its tangents for the morphed shape. The deltas are ignored while the Mesh has no tangents.
	Tangents []math3d.Vec3
	// TexCoords optionally holds UV deltas for the part's UV sets, numbered as ExportGLB writes them as TEXCOORD_n: TexCoords[0] for Mesh.UVs, [1] for Mesh.UV2s and [k] for Mesh.ExtraUVs[k-2]. Each set is nil, leaving that set unchanged, or holds one delta per vertex of the Mesh, which must have the set. Renderer draws Mesh.UVs morphed, which scrolls or warps the textures they map.
	TexCoords [][]math3d.Vec2
	// Colors optionally holds linear RGBA deltas for the part's vertex color sets, numbered as glTF COLOR_n: Colors[0] for the part's VertexColors and [k] for Mesh.ExtraColors[k-1]. Each set is nil, leaving that set unchanged, or holds one delta per vertex of the Mesh, and the part must have the set. Each morphed color component is clamped to [0, 1]. Renderer draws VertexColors morphed.
	Colors [][]math3d.Vec4
}

// SetMorphTargets gives part pi of d the morph targets targets, with the part's Mesh as the base shape, so the part renders, poses through SetMorphWeights and cutscene morph tracks, and exports through ExportGLB like a part built from a glTF model with targets; level 0 of the part's LODs, which is the part, takes the same targets, and SetLODMorphTargets gives its coarser levels theirs. Every part of d that has targets must use the same names in the same order; a nil or empty targets removes part pi's targets. Each call resets d's weights to 0. Call it before a Renderer prepares d: a Renderer that already holds d keeps the geometry it uploaded. It returns an error, leaving d unchanged, when pi is out of range, a target's delta count differs from the part's vertex count, a delta is not finite, two targets share a non-empty name, or the names differ from another part's.
func (d *Drawable) SetMorphTargets(pi int, targets []MorphTarget) error {
	if d == nil {
		return errors.New("scenemodel: nil drawable")
	}
	if pi < 0 || pi >= len(d.Parts) {
		return fmt.Errorf("scenemodel: object %q: part %d out of range [0, %d)", d.Object, pi, len(d.Parts))
	}
	p := &d.Parts[pi]
	mm, names, err := newMorphMesh(p.Mesh, p.VertexColors, targets, fmt.Sprintf("object %q part %d", d.Object, pi))
	if err != nil {
		return err
	}
	// The other parts with targets fix the drawable's names.
	var others []string
	for i := range d.Parts {
		if i != pi && d.Parts[i].morph != nil {
			others = d.Parts[i].morphRawNames
			break
		}
	}
	if others != nil && names != nil && !slices.Equal(others, names) {
		return fmt.Errorf("%w: object %q part %d: morph target names %q differ from the drawable's %q", render3d.ErrInvalidMesh, d.Object, pi, names, others)
	}
	p.morph, p.morphRawNames = mm, names
	// Renderer draws a part with LODs through its levels, and level 0 is the part.
	if len(p.LODs) > 0 {
		p.LODs[0].morph = mm
	}
	if names == nil {
		names = others
	}
	if names == nil {
		d.morphRawNames, d.morphWeights = nil, nil
	} else {
		d.morphRawNames, d.morphWeights = slices.Clone(names), make([]float32, len(names))
	}
	d.followLODWeights()
	d.morphGen++
	d.syncMorphColliderAndBounds()
	return nil
}

// MorphTargets returns part pi's morph targets in the form SetMorphTargets takes, so SetMorphTargets(pi, d.MorphTargets(pi)) keeps them: each target's name ("" when the model or SetMorphTargets left it unnamed, where MorphTargetNames shows the index), a copy of its position deltas, one per vertex of the part's base shape (zeros for a glTF target without POSITION), and copies of its normal, tangent, UV and color deltas or nil. The deltas add to the part's Mesh and VertexColors, less the default weights' deltas when the part comes from a glTF mesh whose mesh.weights are not zero. It returns nil when d is nil, pi is out of range, or the part has no targets.
func (d *Drawable) MorphTargets(pi int) []MorphTarget {
	if d == nil || pi < 0 || pi >= len(d.Parts) || d.Parts[pi].morph == nil {
		return nil
	}
	p := &d.Parts[pi]
	return morphTargetsOf(p.morph, p.morphRawNames)
}

// SetLODMorphTargets gives coarser LOD level level of part pi of d (p.LODs[level], level 1 or more) the morph targets targets, with the level's Mesh as the base shape, so the level draws morphed by SetMorphWeights and cutscene morph tracks as the part does, and ExportGLB with ExportOptions.LODs writes the targets on the level's mesh. A level's targets are driven by d's weights, so d must have targets on one of its parts, and targets must hold one target for each name MorphTargetNames lists, in the same order and with the same name the drawable's target has (MorphTargets returns those names, "" for an unnamed one); a nil or empty targets removes the level's targets, so it draws its Mesh. d's names and weights are unchanged. Level 0 is the part itself, whose targets SetMorphTargets sets. Call it before a Renderer prepares d: a Renderer that already holds d keeps the geometry it uploaded. Built.GeometryChanged keeps the targets over an edited level Mesh with the same vertex count and drops them when the count changes. It returns an error, leaving d unchanged, when pi or level is out of range, level is 0, d has no targets, a target's delta count differs from the level's vertex count, a delta is not finite, or the targets' count or names differ from d's.
func (d *Drawable) SetLODMorphTargets(pi, level int, targets []MorphTarget) error {
	lv, where, err := d.coarserLOD(pi, level)
	if err != nil {
		return err
	}
	return d.setLevelMorph(lv, where, targets)
}

// SetLODExtraMorphTargets gives part extra of the PartLOD.Extra parts of coarser LOD level level of part pi of d (p.LODs[level].Extra[extra]) the morph targets targets, with that extra part's Mesh as the base shape. The rules, the errors and the effect are those of SetLODMorphTargets, which sets the level's own targets; it also returns an error when extra is out of range. glTF gives every primitive of a mesh the same targets, so ExportGLB writes a level's targets only when the level and each of its Extra parts have them.
func (d *Drawable) SetLODExtraMorphTargets(pi, level, extra int, targets []MorphTarget) error {
	lv, where, err := d.coarserLOD(pi, level)
	if err != nil {
		return err
	}
	if extra < 0 || extra >= len(lv.Extra) {
		return fmt.Errorf("scenemodel: %s: extra part %d out of range [0, %d)", where, extra, len(lv.Extra))
	}
	return d.setLevelMorph(&lv.Extra[extra], fmt.Sprintf("%s extra part %d", where, extra), targets)
}

// coarserLOD returns coarser LOD level level of part pi of d and how errors name it, or an error when d is nil, pi or level is out of range, or level is 0.
func (d *Drawable) coarserLOD(pi, level int) (*PartLOD, string, error) {
	if d == nil {
		return nil, "", errors.New("scenemodel: nil drawable")
	}
	if pi < 0 || pi >= len(d.Parts) {
		return nil, "", fmt.Errorf("scenemodel: object %q: part %d out of range [0, %d)", d.Object, pi, len(d.Parts))
	}
	p := &d.Parts[pi]
	if level == 0 {
		return nil, "", fmt.Errorf("scenemodel: object %q part %d: LOD 0 is the part itself; set its targets with SetMorphTargets", d.Object, pi)
	}
	if level < 0 || level >= len(p.LODs) {
		return nil, "", fmt.Errorf("scenemodel: object %q part %d: LOD %d out of range [1, %d)", d.Object, pi, level, len(p.LODs))
	}
	return &p.LODs[level], fmt.Sprintf("object %q part %d LOD %d", d.Object, pi, level), nil
}

// setLevelMorph gives lv, a coarser level of a part of d or one of its Extra parts, which errors name where, the morph targets targets by the rules of SetLODMorphTargets.
func (d *Drawable) setLevelMorph(lv *PartLOD, where string, targets []MorphTarget) error {
	if len(targets) == 0 {
		lv.morph = nil
		return nil
	}
	if len(d.morphRawNames) == 0 {
		return fmt.Errorf("%w: %s: the drawable has no morph targets to drive the level's; give its parts targets with SetMorphTargets first", render3d.ErrInvalidMesh, where)
	}
	mm, names, err := newMorphMesh(lv.Mesh, lv.VertexColors, targets, where)
	if err != nil {
		return err
	}
	if !slices.Equal(names, d.morphRawNames) {
		return fmt.Errorf("%w: %s: morph target names %q differ from the drawable's %q", render3d.ErrInvalidMesh, where, names, d.morphRawNames)
	}
	lv.morph = mm
	return nil
}

// LODMorphTargets returns the morph targets of coarser LOD level level of part pi of d in the form SetLODMorphTargets takes, as MorphTargets does for the part: each target named as d's target with the same index, a copy of its position deltas, one per vertex of the level's base shape, and a copy of its normal deltas or nil. A level loaded from a glTF model whose target count differs from d's, which d's weights do not drive, gets unnamed targets. It returns nil when d is nil, pi or level is out of range, level is 0 (the part itself, whose targets MorphTargets returns), or the level has no targets.
func (d *Drawable) LODMorphTargets(pi, level int) []MorphTarget {
	lv, _, err := d.coarserLOD(pi, level)
	if err != nil {
		return nil
	}
	return d.levelMorphTargets(lv)
}

// LODExtraMorphTargets returns the morph targets of part extra of the PartLOD.Extra parts of coarser LOD level level of part pi of d in the form SetLODExtraMorphTargets takes, as LODMorphTargets does for the level itself. It returns nil when d is nil, pi, level or extra is out of range, level is 0, or the extra part has no targets.
func (d *Drawable) LODExtraMorphTargets(pi, level, extra int) []MorphTarget {
	lv, _, err := d.coarserLOD(pi, level)
	if err != nil || extra < 0 || extra >= len(lv.Extra) {
		return nil
	}
	return d.levelMorphTargets(&lv.Extra[extra])
}

// levelMorphTargets returns the morph targets of lv, a coarser level of a part of d or one of its Extra parts, as LODMorphTargets describes them.
func (d *Drawable) levelMorphTargets(lv *PartLOD) []MorphTarget {
	if lv.morph == nil {
		return nil
	}
	var names []string
	if len(lv.morph.Targets) == len(d.morphRawNames) {
		names = d.morphRawNames
	}
	return morphTargetsOf(lv.morph, names)
}

// newMorphMesh returns targets as a render3d.MorphMesh over base, whose COLOR_0 values are colors, with zero initial weights, and their names, or nil and nil when targets is empty. A target with COLOR_0 deltas makes colors the base's LinearColors, where the rest of the package reads the colors the deltas add to. It reports, prefixed with where, a target whose delta count differs from base's vertex count, a UV or color delta set base or colors lacks, a delta that is not finite or two targets sharing a non-empty name.
func newMorphMesh(base render3d.Mesh, colors []math3d.Vec4, targets []MorphTarget, where string) (*render3d.MorphMesh, []string, error) {
	if len(targets) == 0 {
		return nil, nil, nil
	}
	n := len(base.Positions)
	names := make([]string, len(targets))
	mm := &render3d.MorphMesh{Base: base, Targets: make([]render3d.MorphTarget, len(targets)), Weights: make([]float32, len(targets))}
	for ti, t := range targets {
		if len(t.Positions) != n {
			return nil, nil, fmt.Errorf("%w: %s: morph target %d (%q) has %d position deltas for %d vertices", render3d.ErrInvalidMesh, where, ti, t.Name, len(t.Positions), n)
		}
		if len(t.Normals) != 0 && len(t.Normals) != n {
			return nil, nil, fmt.Errorf("%w: %s: morph target %d (%q) has %d normal deltas for %d vertices", render3d.ErrInvalidMesh, where, ti, t.Name, len(t.Normals), n)
		}
		if len(t.Tangents) != 0 && len(t.Tangents) != n {
			return nil, nil, fmt.Errorf("%w: %s: morph target %d (%q) has %d tangent deltas for %d vertices", render3d.ErrInvalidMesh, where, ti, t.Name, len(t.Tangents), n)
		}
		for set, uvs := range t.TexCoords {
			if len(uvs) == 0 {
				continue
			}
			if len(uvs) != n {
				return nil, nil, fmt.Errorf("%w: %s: morph target %d (%q) has %d TEXCOORD_%d deltas for %d vertices", render3d.ErrInvalidMesh, where, ti, t.Name, len(uvs), set, n)
			}
			if len(meshUVSet(&base, set)) != n {
				return nil, nil, fmt.Errorf("%w: %s: morph target %d (%q) has TEXCOORD_%d deltas, but the mesh has no such UV set", render3d.ErrInvalidMesh, where, ti, t.Name, set)
			}
		}
		for set, cs := range t.Colors {
			if len(cs) == 0 {
				continue
			}
			if len(cs) != n {
				return nil, nil, fmt.Errorf("%w: %s: morph target %d (%q) has %d COLOR_%d deltas for %d vertices", render3d.ErrInvalidMesh, where, ti, t.Name, len(cs), set, n)
			}
			if (set == 0 && len(colors) != n) || (set > 0 && len(meshExtraColorSet(&base, set)) != n) {
				return nil, nil, fmt.Errorf("%w: %s: morph target %d (%q) has COLOR_%d deltas, but the part has no such color set", render3d.ErrInvalidMesh, where, ti, t.Name, set)
			}
		}
		if t.Name != "" && slices.Contains(names[:ti], t.Name) {
			return nil, nil, fmt.Errorf("%w: %s: morph target name %q is used twice", render3d.ErrInvalidMesh, where, t.Name)
		}
		names[ti] = t.Name
		mm.Targets[ti] = render3d.MorphTarget{Positions: slices.Clone(t.Positions), TexCoords: cloneSets(t.TexCoords), Colors: cloneSets(t.Colors)}
		if len(t.Normals) != 0 {
			mm.Targets[ti].Normals = slices.Clone(t.Normals)
		}
		if len(t.Tangents) != 0 {
			mm.Targets[ti].Tangents = slices.Clone(t.Tangents)
		}
	}
	if hasColorDeltas(mm, 0) {
		mm.Base.LinearColors = colors
	}
	if err := mm.Validate(); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", where, err)
	}
	return mm, names, nil
}

// morphTargetsOf returns copies of mm's targets as MorphTargets, named from names where it has an entry: position deltas one per vertex of mm's base (zeros for a target without them), and normal and tangent deltas or nil, and copies of its UV and color delta sets or nil.
func morphTargetsOf(mm *render3d.MorphMesh, names []string) []MorphTarget {
	n := len(mm.Base.Positions)
	out := make([]MorphTarget, len(mm.Targets))
	for ti, t := range mm.Targets {
		if ti < len(names) {
			out[ti].Name = names[ti]
		}
		if len(t.Positions) == n {
			out[ti].Positions = slices.Clone(t.Positions)
		} else {
			out[ti].Positions = make([]math3d.Vec3, n)
		}
		if len(t.Normals) != 0 {
			out[ti].Normals = slices.Clone(t.Normals)
		}
		if len(t.Tangents) != 0 {
			out[ti].Tangents = slices.Clone(t.Tangents)
		}
		out[ti].TexCoords, out[ti].Colors = cloneSets(t.TexCoords), cloneSets(t.Colors)
	}
	return out
}

// partMorph returns p's morph targets over the base shape p.Mesh holds now, so an edit to Mesh that keeps its vertex count, such as a scale or a reshape, is what Renderer uploads, PosedMesh poses and ExportGLB writes, with the deltas unchanged. Mesh is the shape at the targets' initial weights: with all of them zero it is the base itself, and otherwise the base positions are Mesh's less the weighted deltas, or p.morph's own base while Mesh still matches it. With non-zero initial weights the built Mesh.Normals are the morphed normals renormalized, which subtracting the deltas cannot undo, so the base keeps p.morph's normals while Mesh.Normals are unchanged, and an edit to them is taken as the base normals as they are. Tangent deltas keep applying to p.morph's base tangents unless Mesh has its own and the initial weights are zero. A UV or color set with deltas is taken back to its base as the positions are, COLOR_0 from VertexColors into the base's LinearColors. It returns p.morph as is when p has no targets or Mesh's vertex count differs from the base's. It never writes p, so readers of a Built stay read-only.
func partMorph(p *Part) *render3d.MorphMesh {
	return partMorphCached(p, nil)
}

// partMorphCached is partMorph reusing, and refreshing, c when it is not nil, so a caller that poses p every frame, such as Renderer.poseSkinnedPart, does not evaluate and invert the targets each time while Mesh and VertexColors are unchanged.
func partMorphCached(p *Part, c *morphBaseCache) *render3d.MorphMesh {
	mm := p.morph
	if mm == nil {
		return nil
	}
	n := len(p.Mesh.Positions)
	if n == 0 || len(mm.Base.Positions) != n || (len(p.Mesh.Normals) != 0 && len(p.Mesh.Normals) != n) {
		return mm
	}
	if !anyNonZero(mm.Weights) {
		if sameVec3s(p.Mesh.Positions, mm.Base.Positions) && sameVec3s(p.Mesh.Normals, mm.Base.Normals) && partMorphSetsMatch(p, mm, func(set int) []math3d.Vec2 { return meshUVSet(&mm.Base, set) }, func(set int) []math3d.Vec4 { return morphBaseColorSet(mm, set) }, false) {
			return mm
		}
		out := *mm
		out.Base = p.Mesh
		if len(p.Mesh.Tangents) != n && hasTangentDeltas(mm) {
			out.Base.Tangents = mm.Base.Tangents
		}
		// COLOR_0 deltas add to the colors the part draws with.
		if len(p.VertexColors) == n && hasColorDeltas(mm, 0) {
			out.Base.LinearColors = p.VertexColors
		}
		return &out
	}
	if c == nil {
		return derivePartMorph(p, mm)
	}
	if c.src == mm && slices.Equal(c.positions, p.Mesh.Positions) && slices.Equal(c.normals, p.Mesh.Normals) && partMorphSetsMatch(p, mm, func(set int) []math3d.Vec2 { return setAt(c.uvs, set) }, func(set int) []math3d.Vec4 { return setAt(c.colors, set) }, true) {
		return c.out
	}
	out := derivePartMorph(p, mm)
	// The positions, normals and sets are copies, so an edit in place to Mesh or VertexColors is seen.
	*c = morphBaseCache{src: mm, positions: slices.Clone(p.Mesh.Positions), normals: slices.Clone(p.Mesh.Normals), out: out}
	c.uvs, c.colors = partMorphSetsCopy(p, mm)
	return out
}

// partMorphSetsMatch reports whether each UV and color set of p a target of mm has deltas for, COLOR_0 being p.VertexColors, is the set uv or color returns for its number: the same slice, against mm's base sets, to tell whether p still holds them, or, with byValue, equal values, against a morphBaseCache's copies, to tell whether they are unchanged since.
func partMorphSetsMatch(p *Part, mm *render3d.MorphMesh, uv func(set int) []math3d.Vec2, color func(set int) []math3d.Vec4, byValue bool) bool {
	for set := range morphUVSets(mm) {
		if hasUVDeltas(mm, set) && !sameOrEqual(meshUVSet(&p.Mesh, set), uv(set), byValue) {
			return false
		}
	}
	for set := range morphColorSets(mm) {
		if hasColorDeltas(mm, set) && !sameOrEqual(partColorSet(p, set), color(set), byValue) {
			return false
		}
	}
	return true
}

// partMorphSetsCopy returns copies of the sets partMorphSetsMatch compares, indexed by set number with nil for a set without deltas, for a morphBaseCache.
func partMorphSetsCopy(p *Part, mm *render3d.MorphMesh) (uvs [][]math3d.Vec2, colors [][]math3d.Vec4) {
	if n := morphUVSets(mm); n > 0 {
		uvs = make([][]math3d.Vec2, n)
		for set := range n {
			if hasUVDeltas(mm, set) {
				uvs[set] = slices.Clone(meshUVSet(&p.Mesh, set))
			}
		}
	}
	if n := morphColorSets(mm); n > 0 {
		colors = make([][]math3d.Vec4, n)
		for set := range n {
			if hasColorDeltas(mm, set) {
				colors[set] = slices.Clone(partColorSet(p, set))
			}
		}
	}
	return uvs, colors
}

// partColorSet returns p's color set set: VertexColors for COLOR_0, Mesh.ExtraColors above it.
func partColorSet(p *Part, set int) []math3d.Vec4 {
	if set == 0 {
		return p.VertexColors
	}
	return meshExtraColorSet(&p.Mesh, set)
}

// morphBaseColorSet returns mm's base color set set: Base.LinearColors for COLOR_0, Base.ExtraColors above it.
func morphBaseColorSet(mm *render3d.MorphMesh, set int) []math3d.Vec4 {
	if set == 0 {
		return mm.Base.LinearColors
	}
	return meshExtraColorSet(&mm.Base, set)
}

// setAt returns sets[i], or nil when sets has no such index.
func setAt[T any](sets [][]T, i int) []T {
	if i < len(sets) {
		return sets[i]
	}
	return nil
}

// sameOrEqual reports whether a and b hold equal values when byValue is set, and otherwise whether they are the same slice, as sameVec3s does.
func sameOrEqual[T comparable](a, b []T, byValue bool) bool {
	if byValue {
		return slices.Equal(a, b)
	}
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// derivePartMorph returns mm over the base p.Mesh holds at mm's non-zero initial weights, as partMorph describes.
func derivePartMorph(p *Part, mm *render3d.MorphMesh) *render3d.MorphMesh {
	n := len(p.Mesh.Positions)
	pos, nrm := evalMorphMeshCPU(mm, mm.Weights, nil, nil)
	samePos := slices.Equal(pos, p.Mesh.Positions)
	sameNrm := len(p.Mesh.Normals) == 0 || slices.Equal(nrm, p.Mesh.Normals)
	base := p.Mesh
	sameSets := deriveMorphBaseSets(&base, p, mm)
	if samePos && sameNrm && sameSets {
		return mm
	}
	if sameNrm && len(p.Mesh.Normals) != 0 {
		base.Normals = mm.Base.Normals
	}
	// Mesh.Tangents are morphed and renormalized at the initial weights like the normals, so the deltas keep applying to the base tangents.
	if hasTangentDeltas(mm) {
		base.Tangents = mm.Base.Tangents
	}
	if samePos {
		base.Positions = mm.Base.Positions
	} else {
		base.Positions = slices.Clone(p.Mesh.Positions)
		for ti, w := range mm.Weights {
			if w == 0 || ti >= len(mm.Targets) {
				continue
			}
			for i, dp := range mm.Targets[ti].Positions {
				if i < n {
					base.Positions[i] = base.Positions[i].Sub(dp.Scale(w))
				}
			}
		}
	}
	out := *mm
	out.Base = base
	return &out
}

// deriveMorphBaseSets sets, in base, a copy of p.Mesh, each UV and color set a target of mm has deltas for, which p holds morphed at mm's non-zero initial weights as it holds its positions, to its base: mm's own base set while p's set is still what the deltas give, or p's set less the weighted deltas after an edit (COLOR_0 being p.VertexColors and the base's LinearColors). It reports whether every such set was unedited.
func deriveMorphBaseSets(base *render3d.Mesh, p *Part, mm *render3d.MorphMesh) bool {
	n := len(mm.Base.Positions)
	same := true
	for set := range morphUVSets(mm) {
		cur, mb := meshUVSet(&p.Mesh, set), meshUVSet(&mm.Base, set)
		if len(cur) != n || len(mb) != n || !hasUVDeltas(mm, set) {
			continue
		}
		if slices.Equal(render3d.MorphTexCoords(nil, mb, set, mm.Targets, mm.Weights), cur) {
			setMeshUVSet(base, set, mb)
			continue
		}
		same = false
		inv := slices.Clone(cur)
		for ti, w := range mm.Weights {
			if w != 0 && ti < len(mm.Targets) && set < len(mm.Targets[ti].TexCoords) && len(mm.Targets[ti].TexCoords[set]) == n {
				for i, d := range mm.Targets[ti].TexCoords[set] {
					inv[i] = inv[i].Sub(d.Scale(w))
				}
			}
		}
		setMeshUVSet(base, set, inv)
	}
	for set := range morphColorSets(mm) {
		var cur, mb []math3d.Vec4
		if set == 0 {
			cur, mb = p.VertexColors, mm.Base.LinearColors
		} else {
			cur, mb = meshExtraColorSet(&p.Mesh, set), meshExtraColorSet(&mm.Base, set)
		}
		if len(cur) != n || len(mb) != n || !hasColorDeltas(mm, set) {
			continue
		}
		baseSet := mb
		if !slices.Equal(render3d.MorphColors(nil, mb, set, mm.Targets, mm.Weights), cur) {
			same = false
			baseSet = slices.Clone(cur)
			for ti, w := range mm.Weights {
				if w != 0 && ti < len(mm.Targets) && set < len(mm.Targets[ti].Colors) && len(mm.Targets[ti].Colors[set]) == n {
					for i, d := range mm.Targets[ti].Colors[set] {
						baseSet[i] = baseSet[i].Sub(d.Scale(w))
					}
				}
			}
		}
		if set == 0 {
			base.LinearColors = baseSet
		} else {
			base.ExtraColors = slices.Clone(base.ExtraColors)
			base.ExtraColors[set-1] = baseSet
		}
	}
	return same
}

// hasTangentDeltas reports whether mm morphs its base's tangents: the base has one tangent per vertex and a target has tangent deltas.
func hasTangentDeltas(mm *render3d.MorphMesh) bool {
	if mm == nil || len(mm.Base.Tangents) == 0 || len(mm.Base.Tangents) != len(mm.Base.Positions) {
		return false
	}
	for _, t := range mm.Targets {
		if len(t.Tangents) == len(mm.Base.Tangents) {
			return true
		}
	}
	return false
}

// morphBaseCache records partMorphCached's result for a part whose targets' initial weights are not zero: src is the morph it was derived from, positions and normals are copies of the Mesh it was derived from, uvs and colors copies of the part's UV and color sets with deltas (partMorphSetsCopy), and out is the result.
type morphBaseCache struct {
	src                *render3d.MorphMesh
	positions, normals []math3d.Vec3
	uvs                [][]math3d.Vec2
	colors             [][]math3d.Vec4
	out                *render3d.MorphMesh
}

// sameVec3s reports whether a and b are the same slice: equal length and, when not empty, the same first element.
func sameVec3s(a, b []math3d.Vec3) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// Model records the parsed glTF document and the scene3d nodes Build created for one scene object that named ObjectDoc.Model.
type Model struct {
	// Doc is the parsed glTF document loaded for the object.
	Doc *gltf.Document
	// Nodes maps each glTF node index in Doc.Nodes to the scene3d.Node built for it, or nil for nodes Build did not create (such as coarser LOD levels that need no node of their own, see LODNode, nodes outside a ModelNode selection, or nodes outside the active glTF scene) and for a ModelNode selection drawn on the object's own node.
	Nodes []*scene3d.Node
	// SkinInfluenceLoss reports the weight Build dropped from skinned vertices with more than four non-zero joint influences across their JOINTS_n / WEIGHTS_n sets, each of which keeps its four largest influences (render3d.GLTFSkinInfluences). It counts every vertex of each skinned primitive Build drew once, however many nodes draw it, and is zero when no vertex lost an influence.
	SkinInfluenceLoss render3d.SkinInfluenceLoss
	// LODProblems describes what Build left out of the coarser LOD levels of the nodes it drew for the object, _LOD<n> siblings and MSFT_lod alternates, and below them (LODAlternateProblems), and is nil when it kept everything there.
	LODProblems []string

	drawables           []*Drawable
	lights              map[int][]*Light
	cameras             map[int][]*Camera
	modelLightIntensity float32
	pointerState        *modelPointerState
}

// Built is a scene's 3D node tree with the geometry, lights, cameras and environment each scene declares, from Build.
type Built struct {
	// Nodes3D holds the layer and object nodes, as sceneformat.BuildNodes3D builds them.
	sceneformat.Nodes3D
	// Drawables are the nodes that draw geometry, depth first in document order: an object's node, then the nodes made for its model's nodes or grid map instances, then its child objects.
	Drawables []*Drawable
	// Skins holds the scene's automatic envelope skins (from ObjectDoc.Skin) in depth-first document order, mapping each skinned drawable's node to its joint nodes, inverse bind matrices and weighted parts. glTF skins are not listed here: each one can be shared by several drawables and is reached through those drawables' Drawable.Skin.
	Skins []*Skin
	// Models maps each object ID that named ObjectDoc.Model to its parsed glTF document and glTF node-index-to-scene3d.Node mapping.
	Models map[string]*Model
	// GLTFAnimations holds the built default glTF animations (from the built-in gltfAnimation component) in depth-first document order. Nil when no object declares gltfAnimation.
	GLTFAnimations []*GLTFAnimation
	// GridMaps maps each object ID that named ObjectDoc.GridMap to its constructed runtime *world3d.GridMap, for collision queries, raycasting, or custom instancing.
	GridMaps map[string]*world3d.GridMap
	// Terrains maps each object ID that named ObjectDoc.Terrain to its built *Terrain (heightmap, TerrainLOD, TerrainMaterial and foliage).
	Terrains map[string]*Terrain
	// TerrainList holds the built *Terrain objects in depth-first document order.
	TerrainList []*Terrain
	// CSGColliders maps each CSG object ID that set collision: true to its world-space static *physics3d.TriMeshCollider, baked at the pose its node had when Build finished. After a CSG node or one of its ancestors moves, RefreshCSGColliders rebakes the moved entries at the current pose; BuildPhysics, AddCSGCollidersToWorld and the cutscene ragdoll track call it themselves.
	CSGColliders map[string]*physics3d.TriMeshCollider
	// Cloths maps each object ID carrying the built-in cloth3d component to its built *Cloth simulation. Nil when the scene has no cloth3d objects.
	Cloths map[string]*Cloth
	// ClothList holds the built *Cloth simulations in depth-first document order. Nil when the scene has no cloth3d objects.
	ClothList []*Cloth
	// Occluders are the occluders built from scene objects that set ObjectDoc.Occluder, in document order.
	Occluders []Occluder
	// LODHysteresis is the largest non-zero lodHysteresis declared by any model import sidecar in the built scene, or 0 when none sets one.
	LODHysteresis float32
	// Lights are the scene's 3D light objects in depth-first document order, linked to their scene3d nodes, together with the lights imported from models whose object sets ModelLights.
	Lights []*Light
	// Cameras are the scene's 3D camera objects in depth-first document order, linked to their scene3d nodes.
	Cameras []*Camera
	// ReflectionProbes are the scene's 3D reflection probe objects in depth-first document order, linked to their scene3d nodes and any loaded baked cubemaps.
	ReflectionProbes []*ReflectionProbe
	// PlanarReflectionProbes are the scene's 3D planar reflection probe objects in depth-first document order, linked to their scene3d nodes.
	PlanarReflectionProbes []*PlanarReflectionProbe
	// LightProbeGrids are the scene's 3D light probe grid objects in depth-first document order, linked to their scene3d nodes and any loaded baked SH irradiance grids.
	LightProbeGrids []*LightProbeGrid
	// LightmapSidecar holds the parsed *.lightmaps.yaml sidecar loaded for the scene, or nil when none was loaded.
	LightmapSidecar *render3d.LightmapSidecarDoc
	// FogVolumes are the scene's local analytic 3D fog volume objects in depth-first document order, linked to their scene3d nodes.
	FogVolumes []*FogVolume
	// SmokeDomains are the scene's deterministic fixed-step 3D smoke and fire domains in depth-first document order, linked to their scene3d nodes and source nodes.
	SmokeDomains []*SmokeDomain
	// Decals are the projected textures declared by scene objects, in depth-first document order. Renderer draws the decals of the Built it was created with; it does not draw those of a Built passed to Renderer.Add, whose parts still receive decals.
	Decals []*Decal
	// Emitters3D are the scene's CPU-simulated 3D particle emitters in depth-first document order.
	Emitters3D []*Emitter3D
	// Effects3D are the scene's composite 3D particle effects in depth-first document order.
	Effects3D []*Effect3D
	// Labels3D are the world-space text labels built from objects that set ObjectDoc.Label3D, in depth-first document order.
	Labels3D []*Label3D
	// Sprites3D are the textured quads built from objects that set ObjectDoc.Sprite3D, in depth-first document order.
	Sprites3D []*Sprite3D
	// Furs are the static fur/hair strand sets built from objects that set ObjectDoc.Fur, in depth-first document order.
	Furs []*Fur
	// Lines are the 3D line primitives (such as glTF ModeLines, ModeLineStrip, and ModeLineLoop primitives) built in depth-first document order.
	Lines []*LineDrawable
	// PointClouds are the 3D point cloud primitives (such as glTF ModePoints primitives) built in depth-first document order.
	PointClouds []*PointCloudDrawable
	// Sockets are the named attachment sockets discovered on built glTF models (Socket_*, *-socket, or extras.socket), in deterministic object and glTF node-index order.
	Sockets []Socket
	// Environment holds the resolved sky, ambient/IBL lighting, fog, tone mapping and exposure from SceneDoc.Environment.
	Environment Environment
	// Render holds a copy of the scene's default output render settings from SceneDoc.Render, or nil when unset.
	Render *sceneformat.RenderDoc
	// Meshes and Materials count the MeshID and MaterialID values given out, so every part's and PartVariant entry's IDs are below them; right after a build they are the distinct values in use. Unloading objects with SetDataLayer keeps their IDs reserved, so no ID a Renderer has cached comes to name other geometry or another material, and reloaded shared geometry and materials get their old IDs back. A part with geometry of its own (skinned, deformed, lightmapped by a sidecar, with generated LODs, or passed to GeometryChanged) takes a fresh MeshID each time it is built, so every reload of such an object raises Meshes: it is a high-water mark of IDs, not of memory, since a Renderer frees an unloaded object's GPU meshes when it drops the object.
	Meshes, Materials int
	// Variants lists the KHR_materials_variants variants of the scene's glTF models that Part.Variants index, each model's in its own order. Models share an entry by name, the n-th variant of a name in a model being the n-th entry of that name, so team colors or skins named alike across models switch together. It is nil when no part has variant mappings, and always without BuildOptions.MaterialVariants.
	Variants []gltf.MaterialVariant

	// objectOrder records object IDs in depth-first document order for deterministic physics construction.
	objectOrder []string
	// csgColliders keeps each CSGColliders entry's node and local-space mesh, in document order, for RefreshCSGColliders.
	csgColliders []csgColliderSource
	// models retains the ModelResolver passed to Build/BuildObject so BuildPhysics can share loaded models, terrains, and physics materials when no separate resolver is passed.
	models ModelResolver
	// seekTime is the time SeekTime last set, which a Renderer created with this Built writes to custom shader materials as frame.time.
	seekTime time.Duration
	// shaderParamKinds maps the ObjectDoc of each object that draws parts to the uniform parameters their custom shader materials declare, indexed by the first SetShaderParam.
	shaderParamKinds map[*sceneformat.ObjectDoc]map[string]shaderParamKinds
	// dataLayers holds the data-layer states of a scene that declares SceneDoc.DataLayers, or nil.
	dataLayers *dataLayers
	// onStepParticles is optionally set by a Renderer bound to this Built so Built.StepParticles also steps fire-and-forget spawned emitters.
	onStepParticles      func(time.Duration)
	onStepParticlesOwner *Renderer
	// meshIDMu guards lazy MeshID allocation from Built.Meshes during copy-on-write morph materialization.
	// Stored as a pointer so shallow copies of Built (e.g. shadow catcher setup) never copy a sync.Mutex value.
	meshIDMu *sync.Mutex
}

func (b *Built) allocRuntimeMeshID() uint32 {
	if b.meshIDMu != nil {
		b.meshIDMu.Lock()
		defer b.meshIDMu.Unlock()
	}
	id := uint32(b.Meshes)
	b.Meshes++
	return id
}

// Build builds doc's layers and objects into a 3D node tree under parent, as sceneformat.BuildNodes3D does, and gives every object that names a look its geometry and material:
//
//   - ObjectDoc.Mesh, a built-in primitive (PrimitiveMesh), drawn on the object's node with the object's material, or with a white, non-metallic, fully rough surface when it names none;
//   - ObjectDoc.Model, a glTF model loaded through models: with ModelMesh, that mesh drawn on the object's node; with ModelNode, that node's mesh drawn on the object's node and each of its descendants as a child node with its own transform; and with neither, a child node for each root node of the model's default scene (or of its first scene, or every parentless node when it has none) and their descendants. The model's materials are used unless the object names a material file, which replaces them all. Each model object is also recorded in Built.Models with its parsed *gltf.Document and glTF node-index-to-node slice so animation players (such as anim3d.Player and cutscene.TimelinePlayer) can pose its nodes.
//   - ObjectDoc.GridMap, a 3D grid map loaded through a GridMapResolver and its glTF mesh library through models, instanced with world3d.GridMap.BuildInstances as child nodes of the object's node sharing the tile meshes and materials, with the built *world3d.GridMap recorded in Built.GridMaps.
//   - ObjectDoc.Particles3D, a 3D particle emitter definition loaded through a Particles3DResolver, recorded as a CPU-simulated *Emitter3D on Built.Emitters3D that follows the object's node.
//
// A node Build makes for a glTF node is named after it, and is added after the object's child objects. A node gltf.Node.IsDrawable reports false for, such as a collision-only *-colonly or *-convcolonly node, is made but draws nothing. Every node that draws gets its geometry's bounds as its LocalBounds and its *Drawable as the attachment AttachmentKey. Build attaches no collider, so scene3d picking hits a drawing node's LocalBounds box; BuildWith with BuildOptions.PickColliders, or Built.AttachMeshColliders, makes picks hit its triangles. A scene object with ObjectDoc.Skin (a built-in primitive, a glTF model/modelMesh/modelNode without a glTF skin, or a CSG root) is baked in world space at its rest pose, weighted automatically to its named scene joint objects (subdividing capsules and cylinders along Y), keeping all primitive materials and COLOR_0 vertex colors, and recorded in Built.Skins; moving the skinned object afterwards does not move its vertices, only its joints do. Primitives with morph targets start at their glTF default weights (or the node's weights) overridden by ObjectDoc.MorphWeights, upload as per-instance render3d.GPUMorphMesh instances (static primitives without targets keep sharing cached static geometry), and can be updated at run time with Drawable.SetMorphWeights; glTF line primitives (ModeLines, ModeLineStrip, ModeLineLoop) are recorded in Built.Lines, and point primitives (ModePoints) are recorded in Built.PointClouds. A model's KHR_lights_punctual lights are used only when the object sets ModelLights: each lit glTF node Build makes adds a Light to Built.Lights on that node, with its intensity multiplied by ModelLightIntensity, its cone angles in degrees and shadows off; with ModelNode only that node's subtree adds lights, and with ModelMesh none does. Cameras on glTF nodes are added to Built.Cameras and can be selected by their model-object/node ID. A node with a skin draws its triangle primitives skinned to the nodes Build made for the skin's joints (Drawable.Skin), as glTF 2.0 places a skinned mesh: by its joints' world transforms, ignoring the mesh node's own transform, so the model draws in its bind pose until a joint node moves (Skin.ApplyPose poses them from an anim3d pose). A skin whose joints are not all under the object's node, as with ModelNode naming a part of the skeleton, is dropped and its meshes draw rigidly at their node; a ModelNode that is a joint is built as a child of the object's node with its own transform, so posing it does not move the object. A primitive's COLOR_0 values are kept on Part.VertexColors in linear RGBA, one per vertex of the part's Mesh, and Renderer multiplies the base color (including alpha for cutout and blend modes, on both rigid and skinned primitives, and when an object's material file replaces the glTF materials) by them. A primitive without normals draws flat-shaded, and the base color texture's UV set and KHR_texture_transform are applied to the UVs. With BuildOptions.MaterialVariants, a primitive's KHR_materials_variants mappings are kept on Part.Variants, whose materials count in Built.Materials but are not drawn, and their variants are listed in Built.Variants.
//
// models may be nil when no object names a model, grid map or 3D particle emitter. It must implement sceneformat.MaterialResolver when an object names a material file, ImageResolver when such a file names a texture, GridMapResolver when an object names a grid map, and Particles3DResolver when an object names a particles3d file; Assets does all five. A material file is read when Build runs: build again to see it edited.
//
// A scene that declares SceneDoc.DataLayers is built as sceneformat.Build builds it: an object its data layers leave unloaded is not built, with its children, an object they leave loaded is built with its node disabled (scene3d.Node.Enabled false), so it neither draws nor lights nor picks and BuildPhysics gives it no body, and Built.SetDataLayer switches a layer at run time. The objects of editor-only layers (DataLayerDoc.EditorOnly, or under such a parent layer) are never built. BuildWith with BuildOptions.IgnoreDataLayers builds every object instead, as an editor shows the scene.
//
// Build returns an error and leaves parent unchanged when doc is invalid or still instances or inherits other scene files (pass it through sceneformat.Resolve first), when parent is nil, or when a model, node, mesh, grid map, particle emitter, material or image cannot be loaded or found.
func Build(doc *sceneformat.SceneDoc, parent *scene3d.Node, models ModelResolver) (*Built, error) {
	return BuildWith(doc, parent, models, BuildOptions{})
}

// BuildWith is [Build] with additional options such as a scene path or explicit lightmap sidecar path for loading baked *.lightmaps.yaml lightmaps, or triangle-exact pick colliders.
func BuildWith(doc *sceneformat.SceneDoc, parent *scene3d.Node, models ModelResolver, opts BuildOptions) (*Built, error) {
	if parent == nil {
		return nil, scene3d.ErrNilNode
	}
	if docHasFileDataLayer(doc) {
		var err error
		doc, err = resolveFileDataLayers(doc, models)
		if err != nil {
			return nil, err
		}
	}
	staging := scene3d.NewNode("")
	nodes, err := sceneformat.BuildNodes3D(doc, staging)
	if err != nil {
		return nil, err
	}
	env, err := buildEnvironment(doc.Environment, models)
	if err != nil {
		return nil, err
	}
	var dl *dataLayers
	if len(doc.DataLayers) > 0 && !opts.IgnoreDataLayers {
		dl = newDataLayers(doc, opts)
		dl.prune(nodes)
	}
	objHint := len(nodes.Objects)
	var (
		modelsMap map[string]*Model
		drawables []*Drawable
	)
	if objHint > 8 {
		capHint := min(objHint, 64)
		modelsMap = make(map[string]*Model, capHint)
		drawables = make([]*Drawable, 0, capHint)
	} else {
		modelsMap = make(map[string]*Model)
	}
	b := newBuilder(&Built{Nodes3D: *nodes, Models: modelsMap, Drawables: drawables, GridMaps: make(map[string]*world3d.GridMap), Terrains: make(map[string]*Terrain), CSGColliders: make(map[string]*physics3d.TriMeshCollider), Environment: env, Render: doc.Render.Clone(), models: models, dataLayers: dl, meshIDMu: new(sync.Mutex)}, models)
	b.physicsLayers = opts.PhysicsLayers
	b.materialVariants = opts.MaterialVariants
	if doc.Physics3D != nil && doc.Physics3D.Gravity != nil {
		// The scene's physics3d.gravity overrides game.yaml's physics.gravity3D for particle world gravity, as it does for the 3D physics world; opts.WorldGravity3D still wins.
		g := doc.Physics3D.Gravity
		b.worldGravity3D = math3d.Vec3{X: g[0], Y: g[1], Z: g[2]}
	}
	if opts.WorldGravity3D != nil {
		b.worldGravity3D = *opts.WorldGravity3D
	}
	b.initCSGIndex(doc)
	if b.assets != nil {
		b.assets.prewarmModels(collectSceneModelPaths(doc, nodes.Objects))
		b.prewarmTextures(doc, nodes.Objects)
		defer func() { b.pixels = nil }()
	}
	var idxBuf [16]int
	for li := range doc.Layers {
		l := &doc.Layers[li]
		var objErr error
		walkObjectIndices(l.Objects, nil, idxBuf[:0], func(o, parentObj *sceneformat.ObjectDoc, indices []int) bool {
			if nodes.Objects[o.ID] == nil {
				// The data layers leave the object unloaded, or it is editor-only.
				return true
			}
			b.built.objectOrder = append(b.built.objectOrder, o.ID)
			var path []string
			if (o.Particles3D != nil && o.Particles3D.Effect == "" && o.Particles3D.Attach != "") || o.Skin != nil {
				path = layerObjectDocPath(li, indices)
			}
			if err := b.object(o, parentObj, nodes.Objects[o.ID], l.Name, path); err != nil {
				if path == nil {
					path = layerObjectDocPath(li, indices)
				}
				err = locateBuildError(err, path)
				objErr = &ObjectError{Layer: l.Name, Object: o.ID, Err: err}
				return false
			}
			return true
		})
		if objErr != nil {
			return nil, objErr
		}
	}
	if err := b.built.bakePhysicalSky(); err != nil {
		return nil, err
	}
	if err := bakeProceduralSky(&b.built.Environment, b.built.Lights, parent); err != nil {
		return nil, err
	}
	if err := b.applyLightmapSidecar(doc, opts); err != nil {
		return nil, err
	}
	// Move the finished layer nodes under parent last, so a failure above leaves parent untouched.
	layers := staging.Children()
	for i, ln := range layers {
		if err := parent.AddChild(ln); err != nil {
			for _, moved := range layers[:i] {
				parent.RemoveChild(moved)
			}
			return nil, fmt.Errorf("scenemodel: layer %q: %w", ln.Name, err)
		}
	}
	if err := b.finalizeEnvelopeSkins(); err != nil {
		for _, moved := range layers {
			parent.RemoveChild(moved)
		}
		return nil, err
	}
	b.linkVisibilityParents()
	b.finalizeCSGColliders()
	clothDoc := doc
	if dl != nil {
		// A cloth collides only with the objects the data layers leave active.
		dl.syncActive(b.built)
		clothDoc = dl.activeDoc(b.built)
	}
	if err := b.finalizeCloths(clothDoc); err != nil {
		for _, moved := range layers {
			parent.RemoveChild(moved)
		}
		return nil, err
	}
	if err := b.finalizeParticleAttachments(); err != nil {
		for _, moved := range layers {
			parent.RemoveChild(moved)
		}
		return nil, err
	}
	for _, em := range b.built.Emitters3D {
		em.applyTransform()
	}
	b.built.Meshes, b.built.Materials = int(b.nextMeshID), int(b.nextMatID)
	if opts.PickColliders {
		b.built.AttachMeshColliders()
	}
	if len(b.built.GLTFAnimations) > 0 {
		b.built.UpdateSkinBounds()
	}
	if dl != nil && len(dl.blueprints) > 0 {
		dl.builder = b
	}
	return b.built, nil
}

// BuildObject builds one scene object o (and any child objects in o.Children) into a 3D node subtree attached directly under parent, sharing the model, material and texture caches of models (such as an *Assets).
//
// Like Build, it resolves primitives (ObjectDoc.Mesh), glTF models (ObjectDoc.Model, ModelNode, ModelMesh), grid maps (ObjectDoc.GridMap), material overrides (ObjectDoc.Material), LODs, occluders, lights, cameras and probes. When o (or a descendant) instances another scene file via ObjectDoc.Scene, models must implement sceneformat.SceneResolver (as Assets does) and BuildObject resolves it automatically.
//
// Unlike Build, BuildObject attaches o's node directly as a child of parent without a wrapper layer node; Built.Objects maps o.ID and each descendant object ID to its node. On any error, BuildObject leaves parent unchanged.
func BuildObject(o *sceneformat.ObjectDoc, parent *scene3d.Node, models ModelResolver) (*Built, error) {
	return buildObjectWithOptions(o, parent, models, BuildOptions{})
}

func buildObjectWithOptions(o *sceneformat.ObjectDoc, parent *scene3d.Node, models ModelResolver, opts BuildOptions) (*Built, error) {
	if parent == nil {
		return nil, scene3d.ErrNilNode
	}
	if o == nil {
		return nil, errors.New("scenemodel: nil ObjectDoc")
	}
	wrapper := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "object",
			Objects: []sceneformat.ObjectDoc{*o},
		}},
	}
	if err := sceneformat.Validate(wrapper); err != nil {
		return nil, err
	}
	resolved := wrapper.RefersToScenes()
	if resolved {
		sr, ok := models.(sceneformat.SceneResolver)
		if !ok {
			return nil, fmt.Errorf("scenemodel: object %q instances a scene and requires a ModelResolver that is also a sceneformat.SceneResolver", o.ID)
		}
		var err error
		wrapper, err = sceneformat.Resolve(wrapper, sr)
		if err != nil {
			return nil, err
		}
	}
	rootObj := &wrapper.Layers[0].Objects[0]
	staging := scene3d.NewNode("")
	nodes := sceneformat.Nodes3D{
		Layers:  make(map[string]*scene3d.Node),
		Objects: make(map[string]*scene3d.Node),
	}
	var linkErr error
	sceneformat.WalkObjects(wrapper.Layers[0].Objects, func(obj, po *sceneformat.ObjectDoc) bool {
		n := scene3d.NewNode(obj.ID)
		n.Local = sceneformat.ObjectLocalTransform3D(obj)
		if obj == rootObj && !resolved {
			// Preserve the caller's *ObjectDoc pointer as UserData when not rewritten by Resolve.
			n.UserData = o
		} else {
			n.UserData = obj
		}
		nodes.Objects[obj.ID] = n
		under := staging
		if po != nil {
			under = nodes.Objects[po.ID]
		}
		if err := under.AddChild(n); err != nil {
			linkErr = fmt.Errorf("scenemodel: object %q: %w", obj.ID, err)
			return false
		}
		return true
	})
	if linkErr != nil {
		return nil, linkErr
	}
	b := newBuilder(&Built{Nodes3D: nodes, Models: make(map[string]*Model), GridMaps: make(map[string]*world3d.GridMap), Terrains: make(map[string]*Terrain), CSGColliders: make(map[string]*physics3d.TriMeshCollider), models: models, meshIDMu: new(sync.Mutex)}, models)
	b.physicsLayers = opts.PhysicsLayers
	b.materialVariants = opts.MaterialVariants
	b.initCSGIndex(wrapper)
	if b.assets != nil {
		b.assets.prewarmModels(collectSceneModelPaths(wrapper, nodes.Objects))
		b.prewarmTextures(wrapper, nodes.Objects)
		defer func() { b.pixels = nil }()
	}
	var objErr error
	var idxBuf [16]int
	walkObjectIndices(wrapper.Layers[0].Objects, nil, idxBuf[:0], func(obj, po *sceneformat.ObjectDoc, indices []int) bool {
		b.built.objectOrder = append(b.built.objectOrder, obj.ID)
		var path []string
		if (obj.Particles3D != nil && obj.Particles3D.Effect == "" && obj.Particles3D.Attach != "") || obj.Skin != nil {
			path = layerObjectDocPath(0, indices)
		}
		if err := b.object(obj, po, nodes.Objects[obj.ID], "", path); err != nil {
			if path == nil {
				path = layerObjectDocPath(0, indices)
			}
			err = locateBuildError(err, path)
			objErr = fmt.Errorf("scenemodel: object %q: %w", obj.ID, err)
			return false
		}
		return true
	})
	if objErr != nil {
		return nil, objErr
	}
	// Move the finished object subtree under parent last, so a failure above leaves parent untouched.
	roots := staging.Children()
	for i, rn := range roots {
		if err := parent.AddChild(rn); err != nil {
			for _, moved := range roots[:i] {
				parent.RemoveChild(moved)
			}
			return nil, fmt.Errorf("scenemodel: object %q: %w", rn.Name, err)
		}
	}
	if err := b.finalizeEnvelopeSkins(); err != nil {
		for _, moved := range roots {
			parent.RemoveChild(moved)
		}
		return nil, err
	}
	b.linkVisibilityParents()
	b.finalizeCSGColliders()
	if err := b.finalizeCloths(wrapper); err != nil {
		for _, moved := range roots {
			parent.RemoveChild(moved)
		}
		return nil, err
	}
	if err := b.finalizeParticleAttachments(); err != nil {
		for _, moved := range roots {
			parent.RemoveChild(moved)
		}
		return nil, err
	}
	for _, em := range b.built.Emitters3D {
		em.applyTransform()
	}
	if len(b.built.GLTFAnimations) > 0 {
		b.built.UpdateSkinBounds()
	}
	b.built.Meshes, b.built.Materials = int(b.nextMeshID), int(b.nextMatID)
	return b.built, nil
}

// BuildPrefab loads the prefab scene file at path through models (which must implement sceneformat.SceneResolver, as Assets does), resolves any nested scene instances or inheritance, and builds its 3D node subtree under parent while sharing models' caches (models, materials, textures, scenes).
//
// Pass the returned *Built to Renderer.Add to draw the spawned prefab instance on the next frame (reusing already-uploaded GPU meshes and textures) and pass the returned Handle to Renderer.Remove when freeing it. On any error, BuildPrefab leaves parent unchanged.
func BuildPrefab(path string, parent *scene3d.Node, models ModelResolver) (*Built, error) {
	if parent == nil {
		return nil, scene3d.ErrNilNode
	}
	if path == "" {
		return nil, errors.New("scenemodel: empty prefab path")
	}
	sr, ok := models.(sceneformat.SceneResolver)
	if !ok {
		return nil, fmt.Errorf("scenemodel: prefab %q requires a ModelResolver that is also a sceneformat.SceneResolver", path)
	}
	doc, err := sr.Scene(path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: prefab %q: %w", path, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("scenemodel: prefab %q: the SceneResolver returned no document", path)
	}
	if doc.RefersToScenes() {
		doc, err = sceneformat.Resolve(doc, sr)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: prefab %q: %w", path, err)
		}
	}
	built, err := Build(doc, parent, models)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: prefab %q: %w", path, err)
	}
	return built, nil
}

func resolveWorldGravity3D(models ModelResolver) math3d.Vec3 {
	if gr, ok := models.(sceneformat.PhysicsGravityResolver); ok {
		if g, ok := gr.PhysicsGravity3D(); ok {
			return g
		}
	}
	if br, ok := models.(BytesResolver); ok {
		if data, err := br.Bytes("game.yaml"); err == nil {
			_, _, g3, ok := sceneformat.ParseProjectPhysicsGravity(data)
			if ok {
				return g3
			}
		}
	}
	return math3d.Vec3{}
}

func newBuilder(built *Built, models ModelResolver) *builder {
	assets, _ := models.(*Assets)
	return &builder{
		built:          built,
		models:         models,
		assets:         assets,
		worldGravity3D: resolveWorldGravity3D(models),
	}
}

// gltfPrimMeshKey identifies a built non-morph glTF primitive mesh together with
// whether its material requires tangent-space tangents.
type gltfPrimMeshKey struct {
	doc          *gltf.Document
	mesh         int
	prim         int
	uvFrom       int
	uvSets       gltfUVSets
	hasLightmap  bool
	needTangents bool
	// secondUVTangents is meshKey.secondUVTangents.
	secondUVTangents bool
}

// altGLTFPrimMeshKeys returns the other tangent-flag variants of key so a cache
// miss can reuse an already-built base mesh and skip primitiveMesh.
func altGLTFPrimMeshKeys(key gltfPrimMeshKey) [2]gltfPrimMeshKey {
	a, b := key, key
	switch {
	case !key.needTangents:
		a.needTangents, a.secondUVTangents = true, false
		b.needTangents, b.secondUVTangents = true, true
	case !key.secondUVTangents:
		a.needTangents, a.secondUVTangents = false, false
		b.needTangents, b.secondUVTangents = true, true
	default:
		a.needTangents, a.secondUVTangents = false, false
		b.needTangents, b.secondUVTangents = true, false
	}
	return [2]gltfPrimMeshKey{a, b}
}

type cachedGLTFPrimMesh struct {
	mesh        render3d.Mesh
	bounds      math3d.AABB
	hasTangents bool
}

type cachedGLTFPrimMorphMesh struct {
	mesh             render3d.Mesh
	mm               *render3d.MorphMesh
	bounds           math3d.AABB
	hasTangents      bool
	hasTangentDeltas bool
}

// gltfPrimSkinKey identifies a primitive's computed PartSkin for a given glTF skin
// and mesh vertex count (distinguishing flat-shaded expanded primitives).
type gltfPrimSkinKey struct {
	doc   *gltf.Document
	mesh  int
	prim  int
	skin  *gltf.Skin
	count int
}

// gltfPrimKey identifies a single primitive within a glTF document.
type gltfPrimKey struct {
	doc  *gltf.Document
	mesh int
	prim int
}

// meshKey identifies a mesh's geometry: a primitive shape by name, or a glTF primitive by its model path (or document when path is empty), mesh and primitive index, the UV set its base color texture reads, and optional LOD simplification parameters.
// Kept <= 128 bytes so Go's runtime map stores keys inline without per-insert heap allocations.
type meshKey struct {
	primitive string
	modelPath string
	doc       *gltf.Document
	// cloth uniquely identifies one deforming cloth3d mesh so Renderer never shares its GPU buffer across cloths.
	cloth *Cloth
	// softBody uniquely identifies one mesh a softBody3d simulation deforms, for the same reason.
	softBody *SoftBody
	mesh     int32
	prim     int32
	// uvFrom is the glTF material m whose base color texture chose the UVs, -2-m for a material that chose the order of the primitive's UV sets (gltfUVSets), or -1 for the primitive's own.
	uvFrom int32
	// subdivide is the Loop subdivision levels applied to a primitive shape, 0 for none; a CSG mesh's csgHash covers its own.
	subdivide int32
	// lodRatio and lodMaxError hold normalized IEEE-754 float32 bits for a generated simplified LOD; both are 0 for authored geometry.
	lodRatio    uint32
	lodMaxError uint32
	// csgHash identifies a baked CSG submesh by its subtree hash and prim (material ID).
	csgHash [32]byte
	// tangents marks geometry that carries tangents: those a normal-mapped material needs (#3213), or a glTF primitive's TANGENT kept for a material without one (#4101).
	tangents bool
	// secondUVTangents marks tangents for the second UV set (see tangentUVSet), which materials that read their normal map from different sets do not share.
	secondUVTangents bool
	// colors marks a CSG submesh that keeps its vertex colors because its material sets VertexColors (#3705).
	colors bool
	valid  bool
}

// materialFeatureKey identifies a material's optional lit-pass shading features using a 192-bit SHA-256 digest of the canonical encoded feature, lobe, and specular-layer uniforms (zero when all encoded bytes are zero), keeping materialKey <= 128 bytes for inline Go map key storage.
type materialFeatureKey [24]byte

func makeMaterialFeatureKey(m *Material) materialFeatureKey {
	var raw [render3d.MaterialFeatureUniformSize + render3d.MaterialLobeUniformSize + render3d.SpecularLayerUniformSize]byte
	const (
		featEnd = render3d.MaterialFeatureUniformSize
		lobeEnd = featEnd + render3d.MaterialLobeUniformSize
	)
	featureUniform(m).Encode(raw[:featEnd])
	lobeUniform(m).Encode(raw[featEnd:lobeEnd])
	hasSpec := hasSpecularLayer(m)
	if hasSpec {
		specularLayerUniform(m).Encode(raw[lobeEnd:])
	}
	nonZero := hasSpec
	if !nonZero {
		for _, b := range raw[:lobeEnd] {
			if b != 0 {
				nonZero = true
				break
			}
		}
	}
	if !nonZero {
		return materialFeatureKey{}
	}
	sum := sha256.Sum256(raw[:])
	var fk materialFeatureKey
	copy(fk[:], sum[:len(fk)])
	return fk
}

// materialKey identifies a material: a glTF material by model path (or document) and index (-1 for the glTF default), with the path of the material file laid over it by materialOverlay, a material file by path (and shader/parameter content hash for custom shader materials, plus a per-object local ID when localMaterial is set), or the primitives' default, along with whether it is unlit and its optional shading features.
// Kept <= 128 bytes so Go's runtime map stores keys inline without per-insert heap allocations.
type materialKey struct {
	modelPath  string
	file       string
	overlay    string
	doc        *gltf.Document
	index      int32
	local      uint32
	shaderHash [32]byte
	features   materialFeatureKey
	// uvSets tells apart the copies of a glTF material for parts whose primitives take their UV sets in another order.
	uvSets gltfUVSets
	unlit  bool
	valid  bool
}

// textureKey identifies a glTF image sampled with one sampler, or a material file's texture image by path and sampler setup.
type textureKey struct {
	modelPath string
	doc       *gltf.Document
	image     int
	sampler   int
	file      fileTexKey
	maxDim    int
	srgb      bool
	valid     bool
}

// gltfTextureDigestKey deduplicates byte-identical embedded glTF textures across
// distinct models when their resolved sampler behavior, mipmap state, packing
// mode, container kind, dimension cap, and upload precision match.
type gltfTextureDigestKey struct {
	digest    [32]byte
	sampler   render3d.SamplerOptions
	mipmaps   bool
	packed    bool
	ktx2      bool
	maxDim    int
	srgb      bool
	precision render3d.TexturePrecision
}

func makeGLTFTextureKey(modelPath string, doc *gltf.Document, imgIdx, sampIdx int) textureKey {
	if modelPath != "" {
		return textureKey{modelPath: modelPath, image: imgIdx, sampler: sampIdx, valid: true}
	}
	return textureKey{doc: doc, image: imgIdx, sampler: sampIdx, valid: true}
}

func makeGLTFMeshKey(modelPath string, doc *gltf.Document, meshIdx, primIdx, uvFrom int) meshKey {
	if modelPath != "" {
		return meshKey{modelPath: modelPath, mesh: int32(meshIdx), prim: int32(primIdx), uvFrom: int32(uvFrom), valid: true}
	}
	return meshKey{doc: doc, mesh: int32(meshIdx), prim: int32(primIdx), uvFrom: int32(uvFrom), valid: true}
}

func makeGLTFMaterialKey(modelPath string, doc *gltf.Document, matIdx int, unlit bool) materialKey {
	if modelPath != "" {
		return materialKey{modelPath: modelPath, index: int32(matIdx), unlit: unlit, valid: true}
	}
	return materialKey{doc: doc, index: int32(matIdx), unlit: unlit, valid: true}
}

// fileTexKey identifies a material file texture loaded with one sampler setup: an image by path, or a generated texture by procedural.
type fileTexKey struct {
	path string
	// roughness is the roughnessMap path when composite is set, which makes path the metallicMap path (either may be empty) and the texture the two composed into one metallic-roughness image.
	roughness string
	composite bool
	// procedural is the canonical form of the resolved resource.ProceduralTexture the texture is generated from (proceduralKey), or empty for an image file.
	procedural     string
	sampler        render3d.SamplerOptions
	mipmaps        bool
	explicitFilter bool
	// precision is the texture precision a custom shader's params.texturePrecision declares for the texture, zero (8-bit) for every other material texture.
	precision render3d.TexturePrecision
	// maxDim is the resolved per-texture dimension cap for non-KTX2 8-bit image files (0 means uncapped).
	maxDim int
}

// gltfMatKey is the compact cache key for builder.gltfMats (32 bytes vs 128 for materialKey).
type gltfMatKey struct {
	modelPath string
	doc       *gltf.Document
	index     int32
	unlit     bool
}

type gltfMatEntry struct {
	mat *Material
	id  uint32
}

type meshIDEntry struct {
	key meshKey
	id  uint32
}

type matIDEntry struct {
	key materialKey
	id  uint32
}

// builder holds what one Build has loaded so far.
type builder struct {
	built  *Built
	models ModelResolver
	assets *Assets
	docs   map[string]*gltf.Document
	// pixels are the images prewarmTextures decoded ahead.
	pixels           map[gltfTextureDigestKey]*gltfPixels
	gridMaps         map[string]*world3d.GridMapDoc
	terrains         map[string]*TerrainAsset
	sidecars         map[string]*importsettings.File
	sidecarLoaded    map[string]bool
	meshIDs          map[meshKey]uint32
	meshInline       [2]meshIDEntry
	meshInlineLen    uint8
	nextMeshID       uint32
	matIDs           map[materialKey]uint32
	matInline        [2]matIDEntry
	matInlineLen     uint8
	nextMatID        uint32
	nextLocalMat     uint32
	gltfMats         map[gltfMatKey]gltfMatEntry
	fileMats         map[string]Material
	textures         map[textureKey]*Texture
	texturesByDigest map[gltfTextureDigestKey]*Texture
	fileTexts        map[fileTexKey]*Texture
	gltfLightmaps    map[gltfLightmapKey]*LightmapTexture
	simplifiedMeshes map[meshKey]render3d.Mesh
	// gltfPrimMeshes, gltfPrimMorphMeshes, gltfPrimSkins, and gltfSkinLoss cache built
	// primitive meshes (including tangent and zero-weight morph templates), PartSkin
	// influences, and per-primitive skin influence loss across instances within one Build.
	gltfPrimMeshes      map[gltfPrimMeshKey]cachedGLTFPrimMesh
	gltfPrimMorphMeshes map[gltfPrimMeshKey]cachedGLTFPrimMorphMesh
	gltfPrimSkins       map[gltfPrimSkinKey]*PartSkin
	gltfSkinLoss        map[gltfPrimKey]render3d.SkinInfluenceLoss
	primMeshBuilds      uint64
	primTangentGens     uint64
	primSkinBuilds      uint64
	// skinBindBounds caches bind-pose local AABBs per (doc, node, skin, mesh) across repeated glTF instances in one Build.
	skinBindBounds map[skinBindBoundsKey]skinBindBoundsEntry
	// materialVariants is BuildOptions.MaterialVariants: keep KHR_materials_variants mappings on Part.Variants.
	materialVariants bool
	// worldGravity3D is the project 3D gravity passed to built 3D particle emitters.
	worldGravity3D math3d.Vec3
	// variantIdx maps each glTF document whose variants a part maps to the Built.Variants index of each of its KHR_materials_variants variants; variantIndices makes it on first use.
	variantIdx map[*gltf.Document][]int
	// shapes caches the geometry of each primitive shape at each subdivision level.
	shapes map[shapeKey]render3d.Mesh
	// path3Ds maps object ID -> ObjectDoc for Path3D objects in the scene.
	path3Ds map[string]*sceneformat.ObjectDoc
	// csgHash reuses a buffered SHA-256 writer across CSG evaluations in one build.
	csgHash csgHasher
	// pendingCSGColliders collects CSG meshes needing world-space TriMeshColliders once parented.
	pendingCSGColliders []pendingCSGCollider
	// physicsLayers optionally resolves named physics layers for cloth3d and static colliders.
	physicsLayers *sceneformat.PhysicsLayerTable
	// pendingCloths collects cloth3d objects needing SoftWorlds once parented and CSG colliders are finalized.
	pendingCloths []pendingCloth
	// pendingEnvelopeSkins collects objects declaring ObjectDoc.Skin needing world-space rest geometry, inverse bind matrices and automatic envelope weights once parented.
	pendingEnvelopeSkins []pendingEnvelopeSkin
	// visRanges maps the ID of each object whose visibilityRange has fade "dependencies" to that range, and visParents the ID of each one naming an HLOD parent to the parent's ID, for linkVisibilityParents (#4086).
	visRanges  map[string]render3d.VisibilityRange
	visParents map[string]string
}

// object gives the object o, built at node n, its geometry, optional occluder, light and 3D camera.
func (b *builder) object(o, parentObj *sceneformat.ObjectDoc, n *scene3d.Node, layer string, docPath []string) error {
	if o.Particles3D != nil {
		if err := b.particles3D(o, n, docPath); err != nil {
			return err
		}
	}
	if o.Label3D != nil {
		if err := b.label3D(o, n); err != nil {
			return err
		}
	}
	if o.Sprite3D != nil {
		if err := b.sprite3D(o, n); err != nil {
			return err
		}
	}
	startDrawables := len(b.built.Drawables)
	startColliders := len(b.pendingCSGColliders)
	if o.Light != nil {
		light := &Light{Node: n, Object: o.ID, Doc: *o.Light.Clone()}
		if light.Doc.Projector != "" {
			tex, err := b.lightProjectorTexture(light.Doc.Kind, light.Doc.Projector)
			if err != nil {
				return &objectFieldError{
					field: "light",
					path:  []string{"projector"},
					err:   fmt.Errorf("light.projector %q: %w", light.Doc.Projector, err),
				}
			}
			light.Projector = tex
		}
		b.built.Lights = append(b.built.Lights, light)
	}
	if o.Camera != nil {
		c := &Camera{Node: n, Object: o.ID, Doc: *o.Camera.Clone()}
		if c.Doc.DOF != nil && c.Doc.DOF.FocusObject != "" {
			c.FocusNode = b.built.Objects[c.Doc.DOF.FocusObject]
		}
		b.built.Cameras = append(b.built.Cameras, c)
	}
	if o.FogVolume != nil {
		fv, err := b.buildFogVolume(o, n)
		if err != nil {
			return err
		}
		b.built.FogVolumes = append(b.built.FogVolumes, fv)
	}
	if o.SmokeDomain != nil {
		sd, err := newSmokeDomain(o, n, b.built.Objects)
		if err != nil {
			return err
		}
		b.built.SmokeDomains = append(b.built.SmokeDomains, sd)
	}
	if err := b.buildReflectionProbe(o, n); err != nil {
		return err
	}
	if err := b.buildPlanarReflectionProbe(o, n); err != nil {
		return err
	}
	if err := b.buildLightProbeGrid(o, n); err != nil {
		return err
	}
	if err := b.buildDecal(o, n); err != nil {
		return err
	}
	var copies []furCopyRange
	inCSGCombiner := parentObj != nil && parentObj.CSG != nil && parentObj.CSG.Shape == ""
	switch {
	case o.CSG != nil:
		if !inCSGCombiner {
			if err := b.csgObject(o, n); err != nil {
				return err
			}
		}
	case o.Mesh != "", o.Model != "":
		var err error
		copies, err = b.arrayGeometry(o, n)
		if err != nil {
			return err
		}
	case o.GridMap != "":
		if err := b.gridMap(o, n); err != nil {
			return err
		}
	case o.Terrain != "":
		if err := b.terrain(o, n); err != nil {
			return err
		}
	case hasCloth3DComponent(o):
		if err := b.cloth3d(o, n); err != nil {
			return err
		}
	}
	if len(o.Deform) > 0 {
		b.deformObject(o, startDrawables, startColliders)
	}
	if o.Fur != nil && len(copies) > 0 {
		if err := b.buildObjectFurs(o, copies); err != nil {
			return err
		}
	}
	shadow := shadowModeFromDoc(o.CastShadow)
	if hasCloth3DComponent(o) && o.CastShadow == "" {
		shadow = render3d.ShadowDoubleSided
	}
	noReceiveShadow := o.ReceiveShadow != nil && !*o.ReceiveShadow
	visRange := visibilityRangeFromDoc(o.VisibilityRange)
	b.recordVisibilityParent(o, visRange)
	rays := rayFlagsFromDoc(o)
	for _, d := range b.built.Drawables[startDrawables:] {
		d.Shadow = shadow
		d.Rays = rays
		d.NoReceiveShadow = noReceiveShadow
		d.VisibilityRange = visRange
		d.ExtraCullMargin = o.ExtraCullMargin
		d.SkipOcclusion = o.SkipOcclusion
		if o.Layers != 0 && d.Node != nil {
			d.Node.Layer = o.Layers
		}
	}
	if err := validateObjectShaderParams(o, b.built.Drawables[startDrawables:]); err != nil {
		return err
	}
	if o.Skin != nil {
		b.queueEnvelopeSkins(o, n, startDrawables, layer, docPath)
	}
	if err := b.buildGLTFAnimation(o, n); err != nil {
		return err
	}
	return b.buildObjectOccluders(o, n, startDrawables, copies)
}

// buildDecal resolves o's decal texture and normal map through the ImageResolver and records the projection in Built.Decals. The box spans DecalDoc.Size, centered on n, projecting along n's local -Z; Near and Far, measured from the box's front (+Z) face into it, trim that depth.
func (b *builder) buildDecal(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	doc := o.Decal
	if doc == nil {
		return nil
	}
	ir, ok := b.models.(ImageResolver)
	if !ok {
		return &objectFieldError{field: "decal.texture", err: fmt.Errorf("decal.texture requires a ModelResolver that is also an ImageResolver")}
	}
	if int64(doc.Layers) > math.MaxUint32 {
		return &objectFieldError{field: "decal.layers", err: fmt.Errorf("decal.layers %d exceeds the 32 render layers", doc.Layers)}
	}
	size := doc.Size
	for i := range size {
		if size[i] == 0 {
			size[i] = 1
		}
	}
	far := size[2]
	if doc.Far > 0 && doc.Far < far {
		far = doc.Far
	}
	if doc.Near >= far {
		return &objectFieldError{field: "decal.near", err: fmt.Errorf("decal.near %g leaves nothing of the projection depth %g", doc.Near, far)}
	}
	texture, err := ir.Image(doc.Texture)
	if err != nil {
		return &objectFieldError{field: "decal.texture", err: err}
	}
	var normal image.Image
	if doc.Normal != "" {
		if normal, err = ir.Image(doc.Normal); err != nil {
			return &objectFieldError{field: "decal.normal", err: err}
		}
	}
	d := &Decal{Node: n, Object: o.ID, Doc: *doc, Texture: texture, Normal: normal, depthOffset: size[2]*0.5 - (doc.Near+far)*0.5}
	d.Value = scene3d.NewDecal()
	d.Value.HalfExtents = math3d.Vec3{X: size[0] * 0.5, Y: size[1] * 0.5, Z: (far - doc.Near) * 0.5}
	if doc.Layers != 0 {
		d.Value.LayerMask = uint32(doc.Layers)
	}
	if f := doc.AngleFade; f != nil {
		const toRad = math.Pi / 180
		d.Value.AngleFadeStart = f[0] * toRad
		d.Value.AngleFadeEnd = f[1] * toRad
	}
	if doc.Opacity != nil {
		d.Value.Opacity = *doc.Opacity
	}
	if doc.Tint != "" {
		tint, err := csscolor.Parse(doc.Tint)
		if err != nil {
			return &objectFieldError{field: "decal.tint", err: err}
		}
		if tint == 0 {
			// A zero Albedo means opaque white to scene3d, so a fully transparent black tint hides the decal through its opacity instead.
			d.Value.Opacity = 0
		} else {
			d.Value.Albedo = tint
		}
	}
	if doc.Region != nil {
		d.Value.Region = *doc.Region
	}
	d.Value.Transform = d.WorldTransform()
	b.built.Decals = append(b.built.Decals, d)
	return nil
}

// furCopyRange is the node of one copy of an object's mesh or model (the object's own node, or an array copy's) and the range of Built.Drawables built for it.
type furCopyRange struct {
	node       *scene3d.Node
	start, end int
}

// arrayGeometry builds the mesh or model of o at node n, or, when o.Array asks for more than one copy, once per copy on a child node "<id>_array_<i>" of n placed by arrayCopyTransform. A count of 1 builds the same nodes as no array. It returns each copy's node and drawables when o has fur or a "mesh" occluder, which follow every copy.
func (b *builder) arrayGeometry(o *sceneformat.ObjectDoc, n *scene3d.Node) ([]furCopyRange, error) {
	wantCopies := o.Fur != nil || (o.Occluder != nil && o.Occluder.Mode == sceneformat.OccluderMesh)
	if o.Array == nil || o.Array.Count == 1 {
		start := len(b.built.Drawables)
		if err := b.meshOrModel(o, n); err != nil {
			return nil, err
		}
		if !wantCopies {
			return nil, nil
		}
		return []furCopyRange{{node: n, start: start, end: len(b.built.Drawables)}}, nil
	}
	var copies []furCopyRange
	if wantCopies {
		copies = make([]furCopyRange, 0, o.Array.Count)
	}
	for i := range o.Array.Count {
		cn := scene3d.NewNode(fmt.Sprintf("%s_array_%d", o.ID, i))
		cn.Local = arrayCopyTransform(o.Array, i)
		if o.Layers != 0 {
			cn.Layer = o.Layers
		}
		if err := n.AddChild(cn); err != nil {
			return nil, &objectFieldError{field: "array", err: fmt.Errorf("copy %d: %w", i, err)}
		}
		start := len(b.built.Drawables)
		if err := b.meshOrModel(o, cn); err != nil {
			return nil, err
		}
		if wantCopies {
			copies = append(copies, furCopyRange{node: cn, start: start, end: len(b.built.Drawables)})
		}
	}
	return copies, nil
}

// meshOrModel builds the primitive mesh or glTF model of o at node n.
func (b *builder) meshOrModel(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	if o.Mesh == "" {
		return b.model(o, n)
	}
	levels := subdivideLevels(o)
	var (
		mesh render3d.Mesh
		err  error
		mk   meshKey
		mid  uint32
	)
	if o.Skin != nil {
		mesh, err = skinnedPrimitiveMesh(o.Mesh, o.Skin.Subdivisions)
		if err != nil {
			return err
		}
		if levels > 0 {
			if mesh, err = mesh.Subdivide(levels); err != nil {
				return &objectFieldError{field: "subdivide", err: fmt.Errorf("scenemodel: subdivide %s: %w", o.Mesh, err)}
			}
		}
		mid = b.allocUniqueMeshID()
	} else {
		mesh, err = b.shape(o.Mesh, levels)
		if err != nil {
			return err
		}
	}
	var (
		mat    Material
		matID  uint32
		matKey materialKey
	)
	if o.Material != "" && o.LocalMaterial {
		mat, matID, matKey, err = b.fileMaterialLocal(o.Material)
	} else {
		mat, matID, matKey, err = b.primitiveMaterial(o.Material)
	}
	if err != nil {
		return &objectFieldError{field: "material", err: err}
	}
	if o.Skin == nil {
		mk = meshKey{primitive: o.Mesh, subdivide: int32(levels), uvFrom: -1, valid: true}
		if mesh, mk.tangents, err = b.shapeTangents(o.Mesh, levels, mesh, &mat); err != nil {
			return err
		}
		mid = b.meshID(mk)
	}
	b.attach(o.ID, n, []Part{{Mesh: mesh, MeshID: mid, Material: mat, MaterialID: matID, meshKey: mk, materialKey: matKey}})
	return nil
}

// arrayCopyTransform returns the local transform of copy i of a, T(pivot) · R(i·rotate) · T(-pivot) · T(i·offset), with R composed as sceneformat.ObjectLocalTransform3D composes rotX, rotY and rotZ.
func arrayCopyTransform(a *sceneformat.ArrayDoc, i int) math3d.Transform {
	k := float32(i)
	rot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, k*a.Rotate[2]).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, k*a.Rotate[1])).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, k*a.Rotate[0]))
	pivot := math3d.Vec3{X: a.Pivot[0], Y: a.Pivot[1], Z: a.Pivot[2]}
	step := math3d.Vec3{X: k * a.Offset[0], Y: k * a.Offset[1], Z: k * a.Offset[2]}
	return math3d.Transform{Pos: pivot.Add(rot.RotateVec3(step.Sub(pivot))), Rot: rot, Scale: math3d.Vec3One()}
}

func shadowModeFromDoc(m sceneformat.CastShadowMode) render3d.ShadowMode {
	switch m {
	case sceneformat.CastShadowOff:
		return render3d.ShadowOff
	case sceneformat.CastShadowDoubleSided:
		return render3d.ShadowDoubleSided
	case sceneformat.CastShadowOnly:
		return render3d.ShadowOnly
	default:
		return render3d.ShadowOn
	}
}

func visibilityRangeFromDoc(vr *sceneformat.VisibilityRangeDoc) render3d.VisibilityRange {
	if vr == nil {
		return render3d.VisibilityRange{}
	}
	out := render3d.VisibilityRange{
		Begin:       vr.Begin,
		End:         vr.End,
		BeginMargin: vr.BeginMargin,
		EndMargin:   vr.EndMargin,
	}
	switch vr.Fade {
	case sceneformat.VisibilityFadeSelf:
		out.Fade = render3d.VisibilityFadeSelf
	case sceneformat.VisibilityFadeDependencies:
		out.Fade = render3d.VisibilityFadeDependencies
	default:
		out.Fade = render3d.VisibilityFadeDisabled
	}
	return out
}

// shapeKey identifies the geometry of a primitive shape: its name, the Loop subdivision levels applied (0 for none), and whether it carries normal-map tangents.
type shapeKey struct {
	name     string
	levels   int
	tangents bool
}

// shape returns the geometry of the primitive shape name subdivided levels times (0 for none), building it once.
func (b *builder) shape(name string, levels int) (render3d.Mesh, error) {
	k := shapeKey{name: name, levels: levels}
	if m, ok := b.shapes[k]; ok {
		return m, nil
	}
	m, err := PrimitiveMesh(name)
	if err != nil {
		return render3d.Mesh{}, err
	}
	if levels > 0 {
		if m, err = m.Subdivide(levels); err != nil {
			return render3d.Mesh{}, &objectFieldError{field: "subdivide", err: fmt.Errorf("scenemodel: subdivide %s: %w", name, err)}
		}
	}
	if b.shapes == nil {
		b.shapes = make(map[shapeKey]render3d.Mesh)
	}
	b.shapes[k] = m
	return m, nil
}

// subdivideLevels returns the Loop subdivision levels o asks for, 0 for none.
func subdivideLevels(o *sceneformat.ObjectDoc) int {
	if o.Subdivide == nil {
		return 0
	}
	return o.Subdivide.Levels
}

// shapeTangents returns mesh, the geometry of the primitive shape name at subdivision levels, with the tangents mat's normal map needs, building them once per shape, and whether it has them.
func (b *builder) shapeTangents(name string, levels int, mesh render3d.Mesh, mat *Material) (render3d.Mesh, bool, error) {
	if !needsTangents(mat) {
		return mesh, false, nil
	}
	key := shapeKey{name: name, levels: levels, tangents: true}
	if m, ok := b.shapes[key]; ok {
		return m, true, nil
	}
	m, ok, err := withNormalMapTangents(mesh, mat, nil)
	if err != nil || !ok {
		return mesh, false, err
	}
	if b.shapes == nil {
		b.shapes = make(map[shapeKey]render3d.Mesh)
	}
	b.shapes[key] = m
	return m, true, nil
}

// defaultPrimitiveMaterial is the surface of a primitive shape that names no material file: white, non-metallic and fully rough.
var defaultPrimitiveMaterial = Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1, AlphaMode: render3d.AlphaOpaque, AlphaCutoff: 0.5}

// primitiveMaterial returns the material of a primitive shape whose object names the material file path, or "" for none.
func (b *builder) primitiveMaterial(path string) (Material, uint32, materialKey, error) {
	if path == "" {
		k := materialKey{index: -1, valid: true}
		return defaultPrimitiveMaterial, b.materialID(k), k, nil
	}
	return b.fileMaterial(path)
}

// meshID returns the ID of the geometry k, giving it the next one on first use.
func (b *builder) meshID(k meshKey) uint32 {
	if b.meshIDs == nil {
		for i := uint8(0); i < b.meshInlineLen; i++ {
			if b.meshInline[i].key == k {
				return b.meshInline[i].id
			}
		}
		id := b.nextMeshID
		b.nextMeshID++
		if int(b.meshInlineLen) < len(b.meshInline) {
			b.meshInline[b.meshInlineLen] = meshIDEntry{key: k, id: id}
			b.meshInlineLen++
			return id
		}
		b.meshIDs = make(map[meshKey]uint32, 8)
		for i := uint8(0); i < b.meshInlineLen; i++ {
			b.meshIDs[b.meshInline[i].key] = b.meshInline[i].id
		}
		b.meshIDs[k] = id
		return id
	}
	if id, ok := b.meshIDs[k]; ok {
		return id
	}
	id := b.nextMeshID
	b.nextMeshID++
	b.meshIDs[k] = id
	return id
}

// allocUniqueMeshID allocates a fresh MeshID for a part whose geometry was customized (such as per-object UV2 from a lightmap sidecar).
func (b *builder) allocUniqueMeshID() uint32 {
	id := b.nextMeshID
	b.nextMeshID++
	return id
}

// replacedMeshID returns the MeshID for geometry the build replaces on a part (or LOD level) holding id under key: a part keeps an ID allocUniqueMeshID gave it, which no other part holds and no Renderer has seen yet, and takes a fresh one in place of a shared canonical ID. Steps that replace geometry one after another (deform, a lightmap sidecar's UV2, an envelope skin) so give the part one ID between them.
func (b *builder) replacedMeshID(id uint32, key meshKey) uint32 {
	if !key.valid {
		return id
	}
	if b.meshIDs == nil {
		for i := uint8(0); i < b.meshInlineLen; i++ {
			if b.meshInline[i].key == key {
				if b.meshInline[i].id != id {
					return id
				}
				break
			}
		}
		return b.allocUniqueMeshID()
	}
	if canonical, ok := b.meshIDs[key]; ok && canonical != id {
		return id
	}
	return b.allocUniqueMeshID()
}

// materialID returns the ID of the material k, giving it the next one on first use.
func (b *builder) materialID(k materialKey) uint32 {
	if b.matIDs == nil {
		for i := uint8(0); i < b.matInlineLen; i++ {
			if b.matInline[i].key == k {
				return b.matInline[i].id
			}
		}
		id := b.nextMatID
		b.nextMatID++
		if int(b.matInlineLen) < len(b.matInline) {
			b.matInline[b.matInlineLen] = matIDEntry{key: k, id: id}
			b.matInlineLen++
			return id
		}
		b.matIDs = make(map[materialKey]uint32, 8)
		for i := uint8(0); i < b.matInlineLen; i++ {
			b.matIDs[b.matInline[i].key] = b.matInline[i].id
		}
		b.matIDs[k] = id
		return id
	}
	if id, ok := b.matIDs[k]; ok {
		return id
	}
	id := b.nextMatID
	b.nextMatID++
	b.matIDs[k] = id
	return id
}

// attach records parts as what node n of object id draws, when there are any, and returns their drawable, or nil when there are none.
func (b *builder) attach(id string, n *scene3d.Node, parts []Part) *Drawable {
	if len(parts) == 0 {
		return nil
	}
	bounds := math3d.AABBEmpty()
	var (
		morphRawNames []string
		morphWeights  []float32
	)
	for i := range parts {
		if parts[i].hasMeshBounds {
			bounds = bounds.Union(parts[i].meshBounds)
		} else {
			bounds = bounds.Union(parts[i].Mesh.Bounds())
		}
		if morphRawNames == nil && parts[i].morph != nil {
			morphRawNames = slices.Clone(parts[i].morphRawNames)
			morphWeights = make([]float32, len(parts[i].morph.Targets))
			copy(morphWeights, parts[i].morph.Weights)
		}
	}
	d := &Drawable{Node: n, Object: id, Parts: parts, MeshName: parts[0].meshName, owner: b.built}
	if len(morphRawNames) > 0 {
		d.morphRawNames = morphRawNames
		d.morphWeights = morphWeights
		d.morphGen = 1
	}
	n.SetLocalBounds(bounds)
	n.SetAttachment(AttachmentKey, d)
	b.built.Drawables = append(b.built.Drawables, d)
	return d
}

// errNoModelResolver is why Build cannot load a model without a ModelResolver.
var errNoModelResolver = errors.New("naming a model requires a ModelResolver")

// model gives the object o, built at node n, the geometry of its model, pairing any LOD levels declared in its import sidecar or by the _LOD1/_LOD2 node-name convention.
func (b *builder) model(o *sceneformat.ObjectDoc, n *scene3d.Node) (buildErr error) {
	defer func() {
		if buildErr == nil {
			return
		}
		var existing *objectFieldError
		if errors.As(buildErr, &existing) {
			return
		}
		var materialErr *materialBuildError
		if errors.As(buildErr, &materialErr) {
			buildErr = &objectFieldError{field: "material", err: buildErr}
			return
		}
		buildErr = &objectFieldError{field: "model", err: buildErr}
	}()

	if len(o.MorphWeights) > 0 {
		for _, name := range slices.Sorted(maps.Keys(o.MorphWeights)) {
			if strings.TrimSpace(name) == "" {
				return &objectFieldError{field: "morphWeights", err: errors.New("morphWeights contains an empty target name")}
			}
			w := o.MorphWeights[name]
			if math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) {
				return &objectFieldError{field: "morphWeights", path: []string{name}, err: fmt.Errorf("morphWeights[%q] must be finite", name)}
			}
		}
	}
	doc, err := b.loadModel(o.Model)
	if err != nil {
		return err
	}
	if len(o.NodeMasks) > 0 {
		if o.ModelMesh != "" {
			return &objectFieldError{field: "nodeMasks", err: errors.New("nodeMasks cannot be combined with modelMesh")}
		}
		for _, name := range slices.Sorted(maps.Keys(o.NodeMasks)) {
			if strings.TrimSpace(name) == "" {
				return &objectFieldError{field: "nodeMasks", err: errors.New("nodeMasks contains an empty node name")}
			}
			entry := o.NodeMasks[name]
			if entry.LightMask == nil && entry.ShadowMask == nil {
				return &objectFieldError{field: "nodeMasks", path: []string{name}, err: fmt.Errorf("nodeMasks[%q] must set lightMask or shadowMask", name)}
			}
			if entry.LightMask != nil && *entry.LightMask == 0 {
				return &objectFieldError{field: "nodeMasks", path: []string{name, "lightMask"}, err: fmt.Errorf("nodeMasks[%q].lightMask must be non-zero", name)}
			}
			if entry.ShadowMask != nil && *entry.ShadowMask == 0 {
				return &objectFieldError{field: "nodeMasks", path: []string{name, "shadowMask"}, err: fmt.Errorf("nodeMasks[%q].shadowMask must be non-zero", name)}
			}
			if FindNode(doc, name) < 0 {
				return &objectFieldError{field: "nodeMasks", path: []string{name}, err: fmt.Errorf("model %q has no node %q", o.Model, name)}
			}
		}
	}
	sidecar, err := b.loadImportSettings(o.Model)
	if err != nil {
		return err
	}
	var sidecarLODs []importsettings.ModelLOD
	if sidecar != nil && sidecar.Model != nil {
		sidecarLODs = sidecar.Model.LODs
		if sidecar.Model.LODHysteresis > b.built.LODHysteresis {
			b.built.LODHysteresis = sidecar.Model.LODHysteresis
		}
	}
	modelLightIntensity := float32(1)
	if o.ModelLightIntensity != nil {
		modelLightIntensity = *o.ModelLightIntensity
	}
	var matchedMorph map[string]bool
	if len(o.MorphWeights) > 0 {
		matchedMorph = make(map[string]bool, len(o.MorphWeights))
	}
	g := gltfObject{
		builder:             b,
		doc:                 doc,
		modelPath:           o.Model,
		object:              o.ID,
		override:            o.Material,
		overrideLocal:       o.LocalMaterial,
		overlay:             o.MaterialOverlay,
		sidecarLODs:         sidecarLODs,
		morphWeights:        o.MorphWeights,
		matchedMorphKeys:    matchedMorph,
		nodeMasks:           o.NodeMasks,
		modelLights:         o.ModelLights,
		modelLightIntensity: modelLightIntensity,
	}
	if len(o.MorphWeights) > 0 {
		// Runs before the deferred wrapper above, so a key no drawn mesh has is reported at morphWeights.<key> once the rest of the model has built.
		defer func() {
			if buildErr != nil {
				return
			}
			for _, key := range slices.Sorted(maps.Keys(o.MorphWeights)) {
				if !g.matchedMorphKeys[key] {
					buildErr = &objectFieldError{field: "morphWeights", path: []string{key}, err: fmt.Errorf("model %q draws no mesh with morph target %q", o.Model, key)}
					return
				}
			}
		}()
	}
	// Joints may be built after the meshes they skin, so skins are bound once the whole model is built. The model is recorded in Built.Models on every successful path here too.
	defer func() {
		if buildErr == nil {
			g.bindSkins()
			g.recordSockets(n)
			g.recordModel(n)
		}
	}()
	if o.Skin != nil {
		if err := checkModelHasNoGLTFSkin(o, doc); err != nil {
			return err
		}
		if slices.ContainsFunc(doc.Nodes, func(gn gltf.Node) bool { return gn.Instances != nil }) {
			return &objectFieldError{field: "skin", err: fmt.Errorf("skin cannot be combined with model %q because it instances nodes with %s", o.Model, gltf.ExtMeshGPUInstancing)}
		}
	}
	if g.occluderNode, g.hasOccluderNode, err = ownOccluderNode(o, doc, sidecarLODs); err != nil {
		return err
	}
	if o.Skin != nil {
		g.lodAlternatesOff = "the object's skin deforms its finest level only"
	}
	if len(sidecarLODs) > 0 && hasExplicitLODTargets(sidecarLODs) {
		g.lodAlternatesOff = "the model's import settings choose its LOD levels"
		return g.buildExplicitSidecarLODs(o, n, sidecarLODs)
	}
	switch {
	case o.ModelMesh != "":
		mi := FindMesh(doc, o.ModelMesh)
		if mi < 0 {
			return &objectFieldError{field: "modelMesh", err: fmt.Errorf("model %q has no mesh %q", o.Model, o.ModelMesh)}
		}
		parts, err := g.meshParts(mi, nil)
		if err != nil {
			return err
		}
		if coarseMeshes := findLODMeshes(doc, mi); len(coarseMeshes) > 0 {
			coarseParts := make([][]Part, len(coarseMeshes))
			for k, cmi := range coarseMeshes {
				cp, err := g.meshParts(cmi, nil)
				if err != nil {
					return err
				}
				coarseParts[k] = cp
			}
			ratios, dists := resolveThresholds(1+len(coarseMeshes), sidecarLODs, nil)
			attachPartLODs(parts, coarseParts, ratios, dists)
		}
		g.attachDrawable(o.ID, n, parts)
		if err := g.appendMeshLines(o.ID, n, mi); err != nil {
			return err
		}
		if err := g.appendMeshPoints(o.ID, n, mi); err != nil {
			return err
		}
		return nil
	case o.ModelNode != "":
		ni := FindNode(doc, o.ModelNode)
		if ni < 0 {
			return &objectFieldError{field: "modelNode", err: fmt.Errorf("model %q has no node %q", o.Model, o.ModelNode)}
		}
		consumed := msftLODConsumed(doc)
		var primary map[int][]int
		if len(doc.Nodes[ni].LODs) == 0 {
			if coarse := findSiblingLODsForNode(doc, ni, consumed); len(coarse) > 0 {
				primary = map[int][]int{ni: coarse}
			}
		}
		inhLight, inhShadow := ancestorNodeMasks(doc, ni, g.nodeMasks)
		return g.nodeWithConsumedMasks(ni, n, isJoint(doc, ni), consumed, primary, inhLight, inhShadow)
	}
	roots := sceneRoots(doc)
	consumed := msftLODConsumed(doc)
	primary, siblingConsumed := groupSiblingLODs(doc, roots, consumed)
	if consumed == nil {
		consumed = siblingConsumed
	} else {
		for k, v := range siblingConsumed {
			consumed[k] = v
		}
	}
	for _, root := range roots {
		if consumed[root] {
			continue
		}
		if err := g.nodeWithConsumed(root, n, true, consumed, primary); err != nil {
			return err
		}
	}
	return nil
}

// loadModel loads the model at path through the ModelResolver once.
func (b *builder) loadModel(path string) (*gltf.Document, error) {
	if doc, ok := b.docs[path]; ok {
		return doc, nil
	}
	if b.models == nil {
		return nil, fmt.Errorf("model %q: %w", path, errNoModelResolver)
	}
	doc, err := b.models.Model(path)
	if err != nil {
		return nil, fmt.Errorf("model %q: %w", path, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("model %q: the ModelResolver returned no document", path)
	}
	if b.docs == nil {
		b.docs = make(map[string]*gltf.Document)
	}
	b.docs[path] = doc
	return doc, nil
}

// loadGridMap loads the grid map document at path through the resolver's GridMapResolver once.
func (b *builder) loadGridMap(path string) (*world3d.GridMapDoc, error) {
	if doc, ok := b.gridMaps[path]; ok {
		return doc, nil
	}
	gr, ok := b.models.(GridMapResolver)
	if !ok {
		return nil, fmt.Errorf("gridMap %q requires a ModelResolver that is also a GridMapResolver", path)
	}
	doc, err := gr.GridMap(path)
	if err != nil {
		return nil, fmt.Errorf("gridMap %q: %w", path, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("gridMap %q: the GridMapResolver returned no document", path)
	}
	if b.gridMaps == nil {
		b.gridMaps = make(map[string]*world3d.GridMapDoc)
	}
	b.gridMaps[path] = doc
	return doc, nil
}

// gridMap loads the GridMap document and its glTF mesh library (sceneformat.GridMapMeshLibrary) for object o, builds the runtime *world3d.GridMap, and instances its tiles under node n via world3d.GridMap.BuildInstances, one child node per tile part.
func (b *builder) gridMap(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	gdoc, err := b.loadGridMap(o.GridMap)
	if err != nil {
		return err
	}
	if gdoc.MeshLibrary == "" {
		gm, err := gdoc.Build(nil)
		if err != nil {
			return fmt.Errorf("gridMap %q: %w", o.GridMap, err)
		}
		b.built.GridMaps[o.ID] = gm
		return nil
	}
	gltfDoc, err := b.loadModel(gdoc.MeshLibrary)
	if err != nil {
		return fmt.Errorf("gridMap %q: %w", o.GridMap, err)
	}
	lib := sceneformat.GridMapMeshLibrary(gltfDoc)
	gm, err := gdoc.Build(lib)
	if err != nil {
		return fmt.Errorf("gridMap %q: %w", o.GridMap, err)
	}
	b.built.GridMaps[o.ID] = gm
	if bounds := gm.Bounds(); !bounds.Empty() {
		n.SetLocalBounds(bounds)
	}

	batches := gm.BuildInstances(nil, nil)
	g := gltfObject{builder: b, doc: gltfDoc, modelPath: gdoc.MeshLibrary, object: o.ID, override: o.Material, overrideLocal: o.LocalMaterial, overlay: o.MaterialOverlay}
	for _, batch := range batches {
		mi := int(batch.MeshID)
		if mi < 0 || mi >= len(gltfDoc.Meshes) {
			return fmt.Errorf("gridMap %q: invalid mesh index %d", o.GridMap, mi)
		}
		parts, err := g.meshParts(mi, nil)
		if err != nil {
			var materialErr *materialBuildError
			if errors.As(err, &materialErr) {
				return &objectFieldError{field: "material", err: fmt.Errorf("gridMap %q: %w", o.GridMap, err)}
			}
			return fmt.Errorf("gridMap %q: %w", o.GridMap, err)
		}
		if len(parts) == 0 {
			continue
		}
		// Sort instance transforms deterministically by position (Y, Z, X) then matrix entries so Built.Drawables is reproducible across runs.
		transforms := slices.Clone(batch.Transforms)
		slices.SortFunc(transforms, compareMat4)
		for idx, xform := range transforms {
			// A mirrored orientation or a tile part's node scale leaves a scale here, negative on X for a mirror image, which the renderer draws with reversed winding.
			pos, rot, scale, ok := xform.Decompose()
			if !ok {
				if min(abs32(scale.X), abs32(scale.Y), abs32(scale.Z)) < 1e-18 {
					continue
				}
				return fmt.Errorf("gridMap %q: mesh %d instance %d has a sheared transform, which a scene node cannot hold; remove the shear from the mesh library's node transforms", o.GridMap, batch.MeshID, idx)
			}
			cn := scene3d.NewNode(fmt.Sprintf("%s_grid_%d_%d", o.ID, batch.MeshID, idx))
			cn.Local = math3d.Transform{Pos: pos, Rot: rot, Scale: scale}
			if err := n.AddChild(cn); err != nil {
				return fmt.Errorf("gridMap %q instance %d: %w", o.GridMap, idx, err)
			}
			b.attach(o.ID, cn, parts)
		}
	}
	return nil
}

func compareMat4(a, b math3d.Mat4) int {
	if c := cmp.Or(cmp.Compare(a[13], b[13]), cmp.Compare(a[14], b[14]), cmp.Compare(a[12], b[12])); c != 0 {
		return c
	}
	for i := range 12 {
		if c := cmp.Compare(a[i], b[i]); c != 0 {
			return c
		}
	}
	return 0
}

// FindNode returns the index of the first node of doc named name, or -1 when none is, as sceneformat.ObjectDoc.ModelNode looks it up.
func FindNode(doc *gltf.Document, name string) int {
	if doc == nil {
		return -1
	}
	for i := range doc.Nodes {
		if doc.Nodes[i].Name == name {
			return i
		}
	}
	return -1
}

// FindMesh returns the index of the first mesh of doc named name, or -1 when none is, as sceneformat.ObjectDoc.ModelMesh looks it up.
func FindMesh(doc *gltf.Document, name string) int {
	if doc == nil {
		return -1
	}
	for i := range doc.Meshes {
		if doc.Meshes[i].Name == name {
			return i
		}
	}
	return -1
}

// sceneRoots returns the root nodes a whole model draws: those of its default scene, or of its first scene when it names no default, or every node without a parent when it has no scenes.
func sceneRoots(doc *gltf.Document) []int {
	si := doc.Scene
	if si < 0 || si >= len(doc.Scenes) {
		si = 0
	}
	if si < len(doc.Scenes) {
		return doc.Scenes[si].Roots
	}
	var roots []int
	for i := range doc.Nodes {
		if doc.Nodes[i].Parent < 0 {
			roots = append(roots, i)
		}
	}
	return roots
}

// gltfObject builds the glTF nodes of one object's model.
type gltfObject struct {
	*builder
	doc       *gltf.Document
	modelPath string
	object    string
	// override is the material file that replaces the model's materials, or, when overlay is set, whose shading is laid over them; or "".
	override      string
	overrideLocal bool
	overlay       bool
	overrideReady bool
	overrideMat   Material
	overrideMatID uint32
	overrideKey   materialKey
	// sidecarLODs holds threshold-only LOD entries from the model's *.import.yaml sidecar, if any.
	sidecarLODs []importsettings.ModelLOD
	// sidecarModel is the model whose import settings' model.materials replace its glTF materials when modelPath is empty, as for terrain foliage, whose material keys do not carry the model path.
	sidecarModel string
	// morphWeights holds per-object morph target overrides from ObjectDoc.MorphWeights.
	morphWeights map[string]float32
	// matchedMorphKeys records which keys of morphWeights matched at least one mesh built for this object.
	matchedMorphKeys map[string]bool
	// nodeMasks holds per-glTF-node 3D light and shadow mask overrides from ObjectDoc.NodeMasks.
	nodeMasks map[string]sceneformat.NodeMasksDoc
	// nodes maps each glTF node index built so far to its scene3d node, and skinned lists the drawables of skinned nodes, both for bindSkins.
	nodes   []*scene3d.Node
	skinned []pendingSkin
	// modelLights reports whether the object adds the KHR_lights_punctual lights of the nodes it builds (ObjectDoc.ModelLights), each with its intensity multiplied by modelLightIntensity.
	modelLights         bool
	modelLightIntensity float32
	// skinLoss sums render3d.GLTFSkinInfluenceLoss over the skinned primitives built so far, each mesh and primitive index pair in skinLossSeen counted once, for Model.SkinInfluenceLoss.
	skinLoss     render3d.SkinInfluenceLoss
	skinLossSeen map[[2]int]bool
	// drawables, lights, and cameras record the built runtime instances belonging to this glTF model so Model.ApplyPointers can animate them without mutating Doc.
	drawables []*Drawable
	lights    map[int][]*Light
	cameras   map[int][]*Camera
	// occluderNode is the glTF node whose subtree the object's "mesh" occluder takes from its own model, which is not built or drawn, when hasOccluderNode is set.
	occluderNode    int
	hasOccluderNode bool
	// animated is what the model's animations move of each node (lodChannelsOf), nil until a node has coarser levels.
	animated map[int]lodChannels
	// lodScope is the chain of LOD levels the nodes being built switch level with, lodAlternatesOff why the object draws nothing below coarser levels, or "", and lodProblems what is left out there, for Model.LODProblems.
	lodScope         lodScope
	lodAlternatesOff string
	lodProblems      []string
}

func (g *gltfObject) attachDrawable(id string, n *scene3d.Node, parts []Part) *Drawable {
	d := g.attach(id, n, parts)
	if d != nil {
		g.drawables = append(g.drawables, d)
	}
	return d
}

// recordModel stores the object's glTF document and its glTF node-index-to-node slice in Built.Models. A glTF node built on the object's own node objNode (a ModelNode selection that is not a joint) maps to nil, so an animation player never overwrites the object's scene placement with the glTF node's local transform.
func (g *gltfObject) recordModel(objNode *scene3d.Node) {
	nodes := g.nodes
	if nodes == nil {
		nodes = make([]*scene3d.Node, len(g.doc.Nodes))
	} else {
		for ni, node := range nodes {
			if node == objNode {
				nodes[ni] = nil
			}
		}
	}
	if g.built.Models == nil {
		g.built.Models = make(map[string]*Model)
	}
	g.built.Models[g.object] = &Model{
		Doc:                 g.doc,
		Nodes:               nodes,
		SkinInfluenceLoss:   g.skinLoss,
		LODProblems:         g.lodProblems,
		drawables:           g.drawables,
		lights:              g.lights,
		cameras:             g.cameras,
		modelLightIntensity: g.modelLightIntensity,
	}
}

// noteSkinLoss adds the influence loss of primitive pi of mesh mi to g.skinLoss the first time that primitive is skinned.
func (g *gltfObject) noteSkinLoss(mi, pi int, prim *gltf.Primitive) {
	key := [2]int{mi, pi}
	if g.skinLossSeen[key] {
		return
	}
	if g.skinLossSeen == nil {
		g.skinLossSeen = make(map[[2]int]bool)
	}
	g.skinLossSeen[key] = true
	pk := gltfPrimKey{doc: g.doc, mesh: mi, prim: pi}
	var loss render3d.SkinInfluenceLoss
	if g.assets != nil {
		loss = g.assets.gltfPrimSkinLoss(pk, func() render3d.SkinInfluenceLoss {
			return render3d.GLTFSkinInfluenceLoss(prim)
		})
	} else {
		var ok bool
		loss, ok = g.gltfSkinLoss[pk]
		if !ok {
			loss = render3d.GLTFSkinInfluenceLoss(prim)
			if g.gltfSkinLoss == nil {
				g.gltfSkinLoss = make(map[gltfPrimKey]render3d.SkinInfluenceLoss)
			}
			g.gltfSkinLoss[pk] = loss
		}
	}
	g.skinLoss.Merge(loss)
}

// modelCameraID returns the object ID of the camera on glTF node ni: "<object>/<name>" when ni's trimmed name is not empty, does not start with '#', contains no '/' and is unique among the model's camera nodes, and "<object>/#<ni>" otherwise. A kept name never has the index form and two camera nodes never share a name, so no two camera nodes of one model share an ID, and no ID reads as a child path.
func (g *gltfObject) modelCameraID(ni int) string {
	gn := &g.doc.Nodes[ni]
	name := strings.TrimSpace(gn.Name)
	if name != "" && name[0] != '#' && !strings.Contains(name, "/") {
		duplicate := false
		for i := range g.doc.Nodes {
			if i != ni && g.doc.Nodes[i].Camera >= 0 && strings.TrimSpace(g.doc.Nodes[i].Name) == name {
				duplicate = true
				break
			}
		}
		if !duplicate {
			return g.object + "/" + name
		}
	}
	return fmt.Sprintf("%s/#%d", g.object, ni)
}

// modelCameraDoc returns the scene camera definition Build gives a camera of a glTF model, or false when gc has an unsupported type.
func modelCameraDoc(gc *gltf.Camera) (sceneformat.Camera3DDoc, bool) {
	doc := sceneformat.Camera3DDoc{}
	switch gc.Type {
	case gltf.CameraOrthographic:
		doc.Projection = sceneformat.ProjectionOrthographic
		h := 2 * gc.YMag
		doc.OrthoHeight = &h
	case gltf.CameraPerspective:
		fov := math3d.RadToDeg(gc.YFOV)
		doc.FOV = &fov
	default:
		return doc, false
	}
	near := gc.ZNear
	doc.Near = &near
	if gc.ZFar > 0 {
		far := gc.ZFar
		doc.Far = &far
	} else if gc.Type == gltf.CameraPerspective && near >= doc.EffectiveFar() {
		// A perspective camera without zfar has an infinite far plane; the default far would put it at or before near, so push it well past near instead.
		far := near * 1000
		doc.Far = &far
	}
	return doc, true
}

func (g *gltfObject) appendModelCamera(ni int, at *scene3d.Node) error {
	gn := &g.doc.Nodes[ni]
	if gn.Camera < 0 || gn.Camera >= len(g.doc.Cameras) {
		return nil
	}
	id := g.modelCameraID(ni)
	if _, exists := g.built.Nodes3D.Objects[id]; exists {
		return fmt.Errorf("model camera object ID %q conflicts with a scene object", id)
	}
	gc := &g.doc.Cameras[gn.Camera]
	doc, ok := modelCameraDoc(gc)
	if !ok {
		return fmt.Errorf("model camera %d has unsupported type %q", gn.Camera, gc.Type)
	}
	if err := sceneformat.CheckObjectCamera3D(&sceneformat.ObjectDoc{ID: id, Camera: &doc}); err != nil {
		return fmt.Errorf("model %q node %d (%q) camera %d: %w", g.modelPath, ni, gn.Name, gn.Camera, err)
	}
	cam := &Camera{Node: at, Object: id, ModelNode: gn.Name, ModelCamera: true, Doc: doc, source: gc}
	g.built.Cameras = append(g.built.Cameras, cam)
	if g.cameras == nil {
		g.cameras = make(map[int][]*Camera)
	}
	g.cameras[gn.Camera] = append(g.cameras[gn.Camera], cam)
	return nil
}

// nodeWithConsumed builds glTF node ni: under n as a new child node with the glTF node's transform when child is true, and on n itself otherwise. Any coarser _LOD sibling nodes listed in primary[ni] are attached as Part.LODs instead of being emitted as separate nodes, and nodes in consumed are skipped, as is the object's own "mesh" occluder node with its subtree.
func (g *gltfObject) nodeWithConsumed(ni int, n *scene3d.Node, child bool, consumed map[int]bool, primary map[int][]int) error {
	return g.nodeWithConsumedInSocket(ni, n, child, consumed, primary, false, 0, 0)
}

func (g *gltfObject) nodeWithConsumedMasks(ni int, n *scene3d.Node, child bool, consumed map[int]bool, primary map[int][]int, inheritedLightMask, inheritedShadowMask uint32) error {
	return g.nodeWithConsumedInSocket(ni, n, child, consumed, primary, false, inheritedLightMask, inheritedShadowMask)
}

func resolveNodeMasks(nodeMasks map[string]sceneformat.NodeMasksDoc, name string, inheritedLight, inheritedShadow uint32) (uint32, uint32) {
	lightMask, shadowMask := inheritedLight, inheritedShadow
	if len(nodeMasks) == 0 {
		return lightMask, shadowMask
	}
	if entry, ok := nodeMasks[name]; ok {
		if entry.LightMask != nil {
			lightMask = *entry.LightMask
		}
		if entry.ShadowMask != nil {
			shadowMask = *entry.ShadowMask
		}
	}
	return lightMask, shadowMask
}

// ancestorNodeMasks resolves the inherited light and shadow masks from the glTF ancestors strictly above target in doc, from root down to target's parent.
func ancestorNodeMasks(doc *gltf.Document, target int, nodeMasks map[string]sceneformat.NodeMasksDoc) (uint32, uint32) {
	if len(nodeMasks) == 0 || doc == nil || target < 0 || target >= len(doc.Nodes) {
		return 0, 0
	}
	parent := make([]int, len(doc.Nodes))
	for i := range parent {
		parent[i] = -1
	}
	for i := range doc.Nodes {
		for _, c := range doc.Nodes[i].Children {
			if c >= 0 && c < len(parent) {
				parent[c] = i
			}
		}
	}
	var chain []int
	for cur := parent[target]; cur >= 0; cur = parent[cur] {
		chain = append(chain, cur)
		if len(chain) > len(doc.Nodes) {
			break
		}
	}
	var lightMask, shadowMask uint32
	for i := len(chain) - 1; i >= 0; i-- {
		lightMask, shadowMask = resolveNodeMasks(nodeMasks, doc.Nodes[chain[i]].Name, lightMask, shadowMask)
	}
	return lightMask, shadowMask
}

func (g *gltfObject) nodeWithConsumedInSocket(ni int, n *scene3d.Node, child bool, consumed map[int]bool, primary map[int][]int, inSocket bool, inheritedLightMask, inheritedShadowMask uint32) error {
	if g.hasOccluderNode && ni == g.occluderNode {
		return nil
	}
	gn := &g.doc.Nodes[ni]
	lightMask, shadowMask := resolveNodeMasks(g.nodeMasks, gn.Name, inheritedLightMask, inheritedShadowMask)
	isSocket := inSocket || gn.IsSocket()
	at := n
	if child {
		if gn.MatrixNotTRS {
			return fmt.Errorf("model node %d (%q) has a sheared matrix, which a scene3d node cannot hold", ni, gn.Name)
		}
		at = scene3d.NewNode(gn.Name)
		at.Local = gn.Transform()
		// A KHR_node_visibility hidden node starts hidden with its subtree; a node built on the object's own node keeps the object's visibility instead.
		at.Visible = !gn.Hidden
		if err := n.AddChild(at); err != nil {
			return fmt.Errorf("model node %d (%q): %w", ni, gn.Name, err)
		}
	}
	if len(gn.Extras) > 0 {
		at.SetAttachment(ExtrasAttachmentKey, slices.Clone(gn.Extras))
	}
	outer := g.lodScope
	defer func() { g.lodScope = outer }()
	// Below an MSFT_lod alternate only meshes are used: a light or camera would add to the finest level's at every distance (planLODAlternates reports them).
	belowAlternate := outer.level > 0
	if g.modelLights && !belowAlternate && gn.Light >= 0 && gn.Light < len(g.doc.Lights) {
		gl := g.doc.Lights[gn.Light]
		// glTF light colors are linear and may exceed 1, while LightDoc.Color is an 8-bit sRGB CSS color, so the brightest channel above 1 moves into the intensity.
		color, scale := gl.Color, float32(1)
		if peak := max(color[0], color[1], color[2]); peak > 1 {
			scale = peak
			for i := range color {
				color[i] /= peak
			}
		}
		ld := sceneformat.LightDoc{Kind: sceneformat.LightKind(gl.Type), Color: linearRGBHex(color), Range: gl.Range}
		intensity := gl.Intensity * scale * g.modelLightIntensity
		ld.Intensity = &intensity
		if gl.Type == gltf.LightSpot {
			ld.InnerCone = math3d.RadToDeg(gl.InnerCone)
			outer := math3d.RadToDeg(gl.OuterCone)
			ld.OuterCone = &outer
		}
		light := &Light{Node: at, Object: g.object, ModelNode: gn.Name, Doc: ld}
		g.built.Lights = append(g.built.Lights, light)
		if g.lights == nil {
			g.lights = make(map[int][]*Light)
		}
		g.lights[gn.Light] = append(g.lights[gn.Light], light)
	}
	if g.nodes == nil {
		g.nodes = make([]*scene3d.Node, len(g.doc.Nodes))
	}
	g.nodes[ni] = at
	// A collision-only node (such as one named *-convcolonly, or with extras.collider.draw false) or a socket node (and any debug helper mesh under it) keeps its scene3d node for transforms and children but draws nothing.
	drawable := !isSocket && gn.IsDrawable()
	var thresholdSidecar []importsettings.ModelLOD
	if !hasExplicitLODTargets(g.sidecarLODs) {
		thresholdSidecar = g.sidecarLODs
	}
	coarseNodes, screenCoverage := nodeCoarseLODs(g.doc, ni, primary)
	var (
		ratios, dists []float32
		group         *lodGroup
		alternates    map[int]int
		// levels is the level each of coarseNodes became, and levelNodes the nodes made for those with a place of their own.
		levels     map[int]int
		levelNodes map[int]*scene3d.Node
	)
	if belowAlternate {
		coarseNodes = nil
		drawable = drawable && gn.Instances == nil
	} else if len(coarseNodes) > 0 {
		// A node with levels of its own keeps switching them on its own, with everything below it.
		g.lodScope = lodScope{}
		ratios, dists = resolveThresholds(1+len(coarseNodes), thresholdSidecar, screenCoverage)
		if !isSocket {
			group, alternates = g.lodAlternateGroup(ni, at, coarseNodes, consumed, ratios, dists)
		}
	}
	// joinLODs makes d, which the node draws, switch level with the chain it belongs to.
	joinLODs := func(d *Drawable) {
		switch {
		case group != nil:
			d.lodGroup = group
		case g.lodScope.group != nil && gn.Instances == nil:
			d.setLODGate(g.lodScope.group, g.lodScope.level)
		}
	}
	drawn := false
	if drawable && gn.Mesh >= 0 && gn.Mesh < len(g.doc.Meshes) && gn.Skin >= 0 && gn.Skin < len(g.doc.Skins) {
		if gn.Instances != nil {
			return fmt.Errorf("model node %d (%q) is skinned and instanced with %s, which Renderer cannot draw", ni, gn.Name, gltf.ExtMeshGPUInstancing)
		}
		parts, err := g.meshPartsSkinned(gn.Mesh, gn.Weights, &g.doc.Skins[gn.Skin])
		if err != nil {
			return fmt.Errorf("model node %d (%q): %w", ni, gn.Name, err)
		}
		// A coarser _LOD sibling or MSFT_lod alternate is a level when it is skinned to joints of this node's skin, and is then skinned with this node's joint matrices, or when it has no joint influences, and is then drawn rigidly at this node; any other one stays consumed and is not drawn (game check warns about it).
		if len(coarseNodes) > 0 {
			coarseParts := make([][]Part, len(coarseNodes))
			for k, cni := range coarseNodes {
				if g.doc.Nodes[cni].Mesh < 0 || g.doc.Nodes[cni].Mesh >= len(g.doc.Meshes) {
					continue
				}
				cp, err := g.lodNodeParts(cni)
				if err != nil {
					return fmt.Errorf("model node %d (%q) LOD %d (%q): %w", ni, gn.Name, k+1, g.doc.Nodes[cni].Name, err)
				}
				matchLODSkins(g.doc, gn.Skin, cni, cp)
				coarseParts[k] = cp
			}
			if group != nil {
				hideEmptyLevels(coarseParts)
			}
			attachPartLODs(parts, coarseParts, ratios, dists)
			levels = keptLODLevels(parts, coarseParts, coarseNodes)
		}
		if d := g.attachDrawable(g.object, at, parts); d != nil {
			d.LightMask = lightMask
			d.ShadowMask = shadowMask
			joinLODs(d)
			drawn = true
			if levelNodes, err = g.attachLODNodes(d, ni, at, n, child, coarseNodes, levels); err != nil {
				return err
			}
			g.skinned = append(g.skinned, pendingSkin{drawable: d, node: ni, skin: gn.Skin, mesh: gn.Mesh})
		}
	} else if drawable && gn.Mesh >= 0 && gn.Mesh < len(g.doc.Meshes) {
		parts, err := g.meshParts(gn.Mesh, gn.Weights)
		if err != nil {
			return fmt.Errorf("model node %d (%q): %w", ni, gn.Name, err)
		}
		if len(coarseNodes) > 0 {
			coarseParts := make([][]Part, len(coarseNodes))
			for k, cni := range coarseNodes {
				cn := &g.doc.Nodes[cni]
				if cn.Mesh < 0 || cn.Mesh >= len(g.doc.Meshes) {
					continue
				}
				cp, err := g.meshParts(cn.Mesh, cn.Weights)
				if err != nil {
					return fmt.Errorf("model node %d (%q) LOD %d (%q): %w", ni, gn.Name, k+1, cn.Name, err)
				}
				coarseParts[k] = cp
			}
			if group != nil {
				hideEmptyLevels(coarseParts)
			}
			attachPartLODs(parts, coarseParts, ratios, dists)
			levels = keptLODLevels(parts, coarseParts, coarseNodes)
		}
		if d := g.attachDrawable(g.object, at, parts); d != nil {
			d.LightMask = lightMask
			d.ShadowMask = shadowMask
			joinLODs(d)
			drawn = true
			if levelNodes, err = g.attachLODNodes(d, ni, at, n, child, coarseNodes, levels); err != nil {
				return err
			}
			if gn.Instances != nil {
				d.setInstances(instancesFromGLTF(gn.Instances))
			}
		}
	}
	if !belowAlternate {
		if drawable && gn.Mesh >= 0 && gn.Mesh < len(g.doc.Meshes) {
			if err := g.appendMeshLines(g.object, at, gn.Mesh); err != nil {
				return fmt.Errorf("model node %d (%q): %w", ni, gn.Name, err)
			}
			if err := g.appendMeshPoints(g.object, at, gn.Mesh); err != nil {
				return fmt.Errorf("model node %d (%q): %w", ni, gn.Name, err)
			}
		}
		if err := g.appendModelCamera(ni, at); err != nil {
			return err
		}
	}
	if group != nil {
		g.lodScope = lodScope{group: group}
	}
	childPrimary, childConsumed := groupSiblingLODs(g.doc, gn.Children, consumed)
	for _, c := range gn.Children {
		if consumed[c] || childConsumed[c] {
			continue
		}
		if belowAlternate {
			if _, ok := outer.nodes[c]; !ok {
				continue
			}
		}
		if err := g.nodeWithConsumedInSocket(c, at, true, consumed, childPrimary, isSocket, lightMask, shadowMask); err != nil {
			return err
		}
	}
	if len(alternates) > 0 {
		return g.buildLODAlternates(ni, at, coarseNodes, levels, levelNodes, group, alternates, consumed, drawn, isSocket, lightMask, shadowMask)
	}
	return nil
}

// overrideMaterial returns the material of g's override file, g's own copy of it when overrideLocal is set.
func (g *gltfObject) overrideMaterial() (Material, uint32, materialKey, error) {
	if !g.overrideLocal {
		return g.fileMaterial(g.override)
	}
	if !g.overrideReady {
		var err error
		if g.overrideMat, g.overrideMatID, g.overrideKey, err = g.fileMaterialLocal(g.override); err != nil {
			return Material{}, 0, materialKey{}, err
		}
		g.overrideReady = true
	}
	return g.overrideMat, g.overrideMatID, g.overrideKey, nil
}

// overlayMaterial returns the glTF material m, whose key is key, with the shading of g's override file laid over it (overlayShading), and the material ID of that combination, one per glTF material and file (and per object with overrideLocal).
func (g *gltfObject) overlayMaterial(m Material, key materialKey) (Material, uint32, materialKey, error) {
	over, _, overKey, err := g.overrideMaterial()
	if err != nil {
		return Material{}, 0, materialKey{}, err
	}
	m = overlayShading(m, over)
	key.overlay, key.local = g.override, overKey.local
	key.unlit, key.features = m.Unlit, makeMaterialFeatureKey(&m)
	return m, g.materialID(key), key, nil
}

// overlayShading returns m with over's shading laid over it, as ObjectDoc.MaterialOverlay does: over's Shading, Toon, outline and Rim replace m's, and m draws unlit when either is unlit; everything else, the base color, textures, alpha and maps included, stays m's.
func overlayShading(m, over Material) Material {
	m.Unlit = m.Unlit || over.Unlit
	m.Shading, m.Toon = over.Shading, over.Toon
	m.OutlineColor, m.OutlineWidth, m.OutlineScreen, m.OutlineWidthSource = over.OutlineColor, over.OutlineWidth, over.OutlineScreen, over.OutlineWidthSource
	m.Rim = over.Rim
	return m
}

// lodNodeParts returns the parts of glTF node ni's mesh as a coarser LOD level, skinned against the node's own skin when it has one.
func (g *gltfObject) lodNodeParts(ni int) ([]Part, error) {
	cn := &g.doc.Nodes[ni]
	if cn.Skin >= 0 && cn.Skin < len(g.doc.Skins) {
		return g.meshPartsSkinned(cn.Mesh, cn.Weights, &g.doc.Skins[cn.Skin])
	}
	return g.meshParts(cn.Mesh, cn.Weights)
}

// meshParts returns a part for each triangle primitive of mesh mi, with morph weights, when non-empty, in place of the mesh's own.
func (g *gltfObject) meshParts(mi int, weights []float32) ([]Part, error) {
	return g.meshPartsSkinned(mi, weights, nil)
}

// meshPartsSkinned is meshParts giving each primitive with JOINTS_0 and WEIGHTS_0 a PartSkin against skin, when skin is not nil, and adding its dropped influences to g.skinLoss.
func (g *gltfObject) meshPartsSkinned(mi int, weights []float32, skin *gltf.Skin) ([]Part, error) {
	gm := &g.doc.Meshes[mi]
	if len(weights) == 0 {
		weights = gm.Weights
	}
	var (
		rawNames        []string
		resolvedWeights []float32
	)
	if len(gm.Primitives) > 0 && len(gm.Primitives[0].Targets) > 0 {
		rawNames = gm.MorphTargetNames()
		if len(g.morphWeights) > 0 || anyNonZero(weights) {
			resolvedWeights = make([]float32, len(gm.Primitives[0].Targets))
			copy(resolvedWeights, weights)
			if len(g.morphWeights) > 0 {
				applyMorphWeightOverrides(resolvedWeights, rawNames, g.morphWeights, g.matchedMorphKeys)
			}
		}
	}
	triPrims := 0
	for pi := range gm.Primitives {
		switch gm.Primitives[pi].Mode {
		case gltf.ModeTriangles, gltf.ModeTriangleStrip, gltf.ModeTriangleFan:
			triPrims++
		}
	}
	parts := make([]Part, 0, triPrims)
	for pi := range gm.Primitives {
		prim := &gm.Primitives[pi]
		if prim.Mode != gltf.ModeTriangles && prim.Mode != gltf.ModeTriangleStrip && prim.Mode != gltf.ModeTriangleFan {
			continue
		}
		var mat Material
		var matID uint32
		var matKey materialKey
		var matName string
		var err error
		if g.override != "" && !g.overlay {
			mat, matID, matKey, err = g.overrideMaterial()
		} else {
			mat, matID, matKey, err = g.gltfMaterial(prim.Material)
			if prim.Material >= 0 && prim.Material < len(g.doc.Materials) {
				matName = g.doc.Materials[prim.Material].Name
			}
			if err == nil && g.override != "" {
				mat, matID, matKey, err = g.overlayMaterial(mat, matKey)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, gm.Name, pi, err)
		}
		plm, lmRef, err := g.gltfPartLightmap(prim.Material)
		if err != nil {
			return nil, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, gm.Name, pi, err)
		}
		// Material.SlotUVs and LobeUVs keep the UV set and transform of each map. They number two sets, so a material whose maps read others besides takes its primitive's sets in another order (orderUVSets).
		// The UVs of the base color texture, or without one those every other map shares, are baked into Mesh.UVs instead for a skinned primitive whose maps all read them, which the GPU then skins like any other; for a single set above TEXCOORD_1; and for a lightmapped part or an extended MToon material, whose shaders read every map at one UV.
		// When an animation drives KHR_texture_transform pointers on this material, seed Material.UVTransform / Material.UVRotation and clear SlotUVs.BaseColor so runtime pointer updates never double-apply the initial transform.
		var uvRef *gltf.TextureRef
		var variantUVRef *gltf.TextureRef
		var uvSets gltfUVSets
		uvFrom, bakedUVs := -1, false
		mapped, err := g.sidecarMaterial(prim.Material)
		if err != nil {
			return nil, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, gm.Name, pi, err)
		}
		gltfMatIdxPlus1 := 0
		if (g.override == "" || g.overlay) && mapped == "" && prim.Material >= 0 && prim.Material < len(g.doc.Materials) {
			gltfMatIdxPlus1 = prim.Material + 1
			gltfMat := &g.doc.Materials[prim.Material]
			ref := gltfMat.BaseColorTexture
			if hasAnimatedTextureTransform(g.doc, prim.Material) || hasVRMTextureTransformBind(g.doc, prim.Material) {
				tf := initialAnimatedTextureTransform(g.doc, prim.Material)
				if tf == nil && ref != nil {
					tf = ref.Transform
				}
				if tf != nil {
					mat.UVTransform = render3d.UVTransform{Scale: tf.Scale, Offset: tf.Offset}
					mat.UVRotation = tf.Rotation
				}
				mat.SlotUVs.BaseColor = render3d.TextureUV{}
				if ref != nil && ref.EffectiveTexCoord() != 0 {
					noTransform := *ref
					noTransform.TexCoord = ref.EffectiveTexCoord()
					noTransform.Transform = nil
					uvRef, uvFrom = &noTransform, prim.Material
				}
				variantUVRef = uvRef
			} else {
				variantUVRef = ref
				src := cmp.Or(ref, g.bakedMapRef(prim))
				var refBuf [slotUVCount + 1]*gltf.TextureRef
				refs := g.primitiveMapRefs(prim, ref, refBuf[:0])
				mixed := mixedUVSources(refs)
				oneUV := plm != nil || drawsMToonExtended(&mat)
				if (mixed || src == nil) && !oneUV {
					if sets, ok := orderUVSets(ref, refs); ok {
						if p, err := sets.primitive(g.doc, prim); err == nil {
							prim, uvSets, uvFrom = p, sets, -2-prim.Material
							setGLTFSlotUVs(&mat, gltfMat, sets)
							matKey.uvSets = sets
							matID = g.materialID(matKey)
						}
					}
				}
				if src != nil && uvSets == (gltfUVSets{}) && (src.EffectiveTexCoord() != 0 || src.Transform != nil) {
					needsBake := src.EffectiveTexCoord() >= 2 ||
						skin != nil && !mixed ||
						oneUV && (src.EffectiveTexCoord() != 0 || mixed)
					if needsBake {
						uvRef, variantUVRef, uvFrom, bakedUVs = src, src, prim.Material, true
						clearBakedSlotUVs(&mat, src)
					}
				}
			}
		}
		variants, droppedVariants, err := g.partVariants(prim, variantUVRef, uvSets)
		if err != nil {
			return nil, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, gm.Name, pi, err)
		}
		if bakedUVs {
			for i := range variants {
				clearBakedSlotUVs(&variants[i].Material, uvRef)
			}
		}
		if len(prim.Targets) > 0 {
			cm, err := g.cachedPrimitiveMorphMesh(mi, pi, gm.Name, prim, uvRef, lmRef, uvFrom, uvSets, &mat)
			if err != nil {
				return nil, err
			}
			var (
				mesh          render3d.Mesh
				colors        []math3d.Vec4
				mm            *render3d.MorphMesh
				meshID        uint32
				mKey          meshKey
				meshBounds    math3d.AABB
				hasMeshBounds bool
				sharedMorph   bool
			)
			if !anyNonZero(resolvedWeights) {
				// Share the immutable zero-weight base mesh, morph template, bounds, and
				// canonical MeshID across instances; SetMorphWeights detaches lazily on
				// the first non-zero weight update.
				mesh = cm.mesh
				colors = cm.mesh.LinearColors
				mm = cm.mm
				mKey = makeGLTFMeshKey(g.modelPath, g.doc, mi, pi, uvFrom)
				mKey.tangents = cm.hasTangents
				mKey.secondUVTangents = cm.hasTangents && tangentUVSet(&mat) == 1
				meshID = g.meshID(mKey)
				meshBounds = cm.bounds
				hasMeshBounds = true
				sharedMorph = true
			} else {
				primWeights := make([]float32, len(prim.Targets))
				copy(primWeights, resolvedWeights)
				mmCopy := *cm.mm
				mmCopy.Weights = primWeights
				mm = &mmCopy
				mesh = cm.mm.Base
				colors = cm.mm.Base.LinearColors
				pos, norm := evalMorphMeshCPU(mm, primWeights, nil, nil)
				mesh.Positions = pos
				if norm != nil {
					mesh.Normals = norm
				}
				if len(cm.mm.Base.Tangents) != 0 {
					mesh.Tangents = render3d.MorphTangents(nil, cm.mm.Base.Tangents, mesh.Normals, mm.Targets, primWeights)
				}
				morphMeshSets(&mesh, mm, primWeights)
				if len(colors) != 0 && hasColorDeltas(mm, 0) {
					colors = mesh.LinearColors
				}
				var written []math3d.Vec4
				if cm.hasTangentDeltas {
					written, mesh.Tangents = mesh.Tangents, nil
				}
				if mesh, _, err = withPrimitiveTangents(mesh, &mat, written); err != nil {
					return nil, fmt.Errorf("mesh %d (%q) primitive %d tangents: %w", mi, gm.Name, pi, err)
				}
				meshID = g.allocUniqueMeshID()
			}
			part := Part{
				Mesh:              mesh,
				VertexColors:      colors,
				MeshID:            meshID,
				Material:          mat,
				MaterialID:        matID,
				Variants:          variants,
				droppedVariants:   droppedVariants,
				Lightmap:          plm,
				meshKey:           mKey,
				materialKey:       matKey,
				materialName:      matName,
				gltfMatIndexPlus1: gltfMatIdxPlus1,
				meshName:          gm.Name,
				morph:             mm,
				morphRawNames:     rawNames,
				meshBounds:        meshBounds,
				hasMeshBounds:     hasMeshBounds,
				sharedMorphMesh:   sharedMorph,
			}
			if skin != nil {
				if part.Skin, err = g.cachedPrimitiveSkin(mi, pi, prim, skin, len(mesh.Positions)); err != nil {
					return nil, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, gm.Name, pi, err)
				}
				if part.Skin != nil {
					g.noteSkinLoss(mi, pi, prim)
				}
			}
			part.skinUnbound = part.Skin == nil && len(prim.Joints0) > 0
			parts = append(parts, part)
			continue
		}
		key := makeGLTFMeshKey(g.modelPath, g.doc, mi, pi, uvFrom)
		mesh, colors, meshBounds, hasTangents, err := g.cachedPrimitiveMesh(mi, pi, gm.Name, prim, uvRef, lmRef, uvFrom, uvSets, &mat)
		if err != nil {
			return nil, err
		}
		key.tangents = hasTangents
		key.secondUVTangents = hasTangents && tangentUVSet(&mat) == 1
		part := Part{Mesh: mesh, VertexColors: colors, MeshID: g.meshID(key), Material: mat, MaterialID: matID, Variants: variants, droppedVariants: droppedVariants, Lightmap: plm, meshKey: key, materialKey: matKey, materialName: matName, gltfMatIndexPlus1: gltfMatIdxPlus1, meshName: gm.Name, meshBounds: meshBounds, hasMeshBounds: true}
		if skin != nil {
			if part.Skin, err = g.cachedPrimitiveSkin(mi, pi, prim, skin, len(mesh.Positions)); err != nil {
				return nil, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, gm.Name, pi, err)
			}
			if part.Skin != nil {
				g.noteSkinLoss(mi, pi, prim)
			}
		}
		part.skinUnbound = part.Skin == nil && len(prim.Joints0) > 0
		parts = append(parts, part)
	}
	return parts, nil
}

// cachedPrimitiveMesh returns the built mesh, linear vertex colors, and tangent presence
// for a non-morph glTF primitive, reusing both the base primitive geometry and the
// tangent-augmented result across instances within the same Build and across Builds
// sharing an *Assets.
//
// Returned attribute slices are shared read-only across cached instances and with the
// source *gltf.Document (matching Positions, Normals, UVs, and Indices). Callers editing
// a Part's geometry before Built.GeometryChanged must replace slices rather than mutating
// elements in place.
func (g *gltfObject) cachedPrimitiveMesh(mi, pi int, meshName string, prim *gltf.Primitive, uvRef *gltf.TextureRef, lmRef *gltf.LightmapRef, uvFrom int, uvSets gltfUVSets, mat *Material) (render3d.Mesh, []math3d.Vec4, math3d.AABB, bool, error) {
	pmKey := gltfPrimMeshKey{
		doc:          g.doc,
		mesh:         mi,
		prim:         pi,
		uvFrom:       uvFrom,
		uvSets:       uvSets,
		hasLightmap:  lmRef != nil,
		needTangents: needsTangents(mat),
	}
	pmKey.secondUVTangents = pmKey.needTangents && tangentUVSet(mat) == 1
	bakedUVs := uvRef != nil

	buildEntry := func(alt cachedGLTFPrimMesh, hasAlt bool) (cachedGLTFPrimMesh, bool, error) {
		var (
			mesh   render3d.Mesh
			bounds math3d.AABB
			err    error
		)
		if hasAlt {
			mesh = alt.mesh
			mesh.Tangents = nil
			bounds = alt.bounds
		} else {
			g.primMeshBuilds++
			mesh, _, err = g.primitiveMesh(prim, uvRef, lmRef)
			if err != nil {
				return cachedGLTFPrimMesh{}, false, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, meshName, pi, err)
			}
			// Reuse gltf.Primitive.Bounds when Positions were not expanded by flatShaded.
			if len(mesh.Positions) == len(prim.Positions) && !prim.Bounds.Empty() {
				bounds = prim.Bounds
			} else {
				bounds = mesh.Bounds()
			}
		}
		// A written TANGENT follows TEXCOORD_0 and the authored normals; generate tangents when the base color's UV set or transform replaced the UVs or when normals were flat-shaded.
		written := prim.Tangents
		if bakedUVs || len(prim.Normals) == 0 {
			written = nil
		}
		generatedTangents := pmKey.needTangents &&
			len(mesh.UVs) > 0 && len(mesh.UVs) == len(mesh.Positions) &&
			!(len(written) == len(mesh.Positions) && len(mesh.Normals) == len(mesh.Positions))
		var hasTangents bool
		if mesh, hasTangents, err = withPrimitiveTangents(mesh, mat, written); err != nil {
			return cachedGLTFPrimMesh{}, false, fmt.Errorf("mesh %d (%q) primitive %d tangents: %w", mi, meshName, pi, err)
		}
		if generatedTangents {
			g.primTangentGens++
		}
		return cachedGLTFPrimMesh{mesh: mesh, bounds: bounds, hasTangents: hasTangents}, generatedTangents, nil
	}

	if g.assets != nil {
		c, _, err := g.assets.gltfPrimMesh(pmKey, buildEntry)
		if err != nil {
			return render3d.Mesh{}, nil, math3d.AABB{}, false, err
		}
		return c.mesh, c.mesh.LinearColors, c.bounds, c.hasTangents, nil
	}

	if c, ok := g.gltfPrimMeshes[pmKey]; ok {
		return c.mesh, c.mesh.LinearColors, c.bounds, c.hasTangents, nil
	}
	var (
		alt    cachedGLTFPrimMesh
		hasAlt bool
	)
	for _, ak := range altGLTFPrimMeshKeys(pmKey) {
		if c, ok := g.gltfPrimMeshes[ak]; ok {
			alt, hasAlt = c, true
			break
		}
	}
	entry, _, err := buildEntry(alt, hasAlt)
	if err != nil {
		return render3d.Mesh{}, nil, math3d.AABB{}, false, err
	}
	if g.gltfPrimMeshes == nil {
		g.gltfPrimMeshes = make(map[gltfPrimMeshKey]cachedGLTFPrimMesh)
	}
	g.gltfPrimMeshes[pmKey] = entry
	return entry.mesh, entry.mesh.LinearColors, entry.bounds, entry.hasTangents, nil
}

// cachedPrimitiveMorphMesh returns the immutable zero-weight morph primitive
// template (base mesh with tangents, validated MorphMesh with zero weights,
// rest-pose bounds, and tangent flags), computing it once per unique key within
// a Build or across Builds sharing an *Assets.
func (g *gltfObject) cachedPrimitiveMorphMesh(mi, pi int, meshName string, prim *gltf.Primitive, uvRef *gltf.TextureRef, lmRef *gltf.LightmapRef, uvFrom int, uvSets gltfUVSets, mat *Material) (cachedGLTFPrimMorphMesh, error) {
	pmKey := gltfPrimMeshKey{
		doc:          g.doc,
		mesh:         mi,
		prim:         pi,
		uvFrom:       uvFrom,
		uvSets:       uvSets,
		hasLightmap:  lmRef != nil,
		needTangents: needsTangents(mat),
	}
	pmKey.secondUVTangents = pmKey.needTangents && tangentUVSet(mat) == 1

	buildEntry := func() (cachedGLTFPrimMorphMesh, error) {
		zeroWeights := make([]float32, len(prim.Targets))
		zeroWeights = zeroWeights[:len(prim.Targets):len(prim.Targets)]
		mesh, _, mm, err := g.primitiveMorphMesh(prim, uvRef, lmRef, zeroWeights)
		if err != nil {
			return cachedGLTFPrimMorphMesh{}, fmt.Errorf("mesh %d (%q) primitive %d: %w", mi, meshName, pi, err)
		}
		// Keep mm.Weights capacity-capped so shared zero-weight templates cannot be mutated via append.
		mm.Weights = zeroWeights
		td := hasTangentDeltas(mm)
		written := prim.Tangents
		if td {
			written, mesh.Tangents = mesh.Tangents, nil
		} else if uvRef != nil || len(prim.Normals) == 0 {
			written = nil
		}
		var hasTangents bool
		if !td && (pmKey.needTangents || len(prim.Tangents) > 0) {
			cachedMesh, _, _, ct, err := g.cachedPrimitiveMesh(mi, pi, meshName, prim, uvRef, lmRef, uvFrom, uvSets, mat)
			if err != nil {
				return cachedGLTFPrimMorphMesh{}, err
			}
			mesh.Tangents = cachedMesh.Tangents
			hasTangents = ct
		} else if mesh, hasTangents, err = withPrimitiveTangents(mesh, mat, written); err != nil {
			return cachedGLTFPrimMorphMesh{}, fmt.Errorf("mesh %d (%q) primitive %d tangents: %w", mi, meshName, pi, err)
		}
		var bounds math3d.AABB
		if len(mesh.Positions) == len(prim.Positions) && !prim.Bounds.Empty() {
			bounds = prim.Bounds
		} else {
			bounds = mesh.Bounds()
		}
		return cachedGLTFPrimMorphMesh{
			mesh:             mesh,
			mm:               mm,
			bounds:           bounds,
			hasTangents:      hasTangents,
			hasTangentDeltas: td,
		}, nil
	}

	if g.assets != nil {
		c, _, err := g.assets.gltfPrimMorphMesh(pmKey, buildEntry)
		return c, err
	}
	if c, ok := g.gltfPrimMorphMeshes[pmKey]; ok {
		return c, nil
	}
	entry, err := buildEntry()
	if err != nil {
		return cachedGLTFPrimMorphMesh{}, err
	}
	if g.gltfPrimMorphMeshes == nil {
		g.gltfPrimMorphMeshes = make(map[gltfPrimMeshKey]cachedGLTFPrimMorphMesh)
	}
	g.gltfPrimMorphMeshes[pmKey] = entry
	return entry, nil
}

// cachedPrimitiveSkin returns the read-only PartSkin for (doc, mi, pi, skin, count), computing primitiveSkin at most once per unique key during a Build or across Builds sharing an *Assets. Returned Joints and Weights slices are shared read-only across instances; DropUploadedData replaces Part.Skin with a fresh empty &PartSkin{} rather than mutating elements.
func (g *gltfObject) cachedPrimitiveSkin(mi, pi int, prim *gltf.Primitive, skin *gltf.Skin, count int) (*PartSkin, error) {
	skKey := gltfPrimSkinKey{
		doc:   g.doc,
		mesh:  mi,
		prim:  pi,
		skin:  skin,
		count: count,
	}
	if g.assets != nil {
		ps, _, err := g.assets.gltfPrimSkin(skKey, func() (*PartSkin, error) {
			g.primSkinBuilds++
			return primitiveSkin(prim, skin, count)
		})
		if err != nil {
			return nil, err
		}
		return ps, nil
	}
	if ps, ok := g.gltfPrimSkins[skKey]; ok {
		return ps, nil
	}
	g.primSkinBuilds++
	ps, err := primitiveSkin(prim, skin, count)
	if err != nil {
		return nil, err
	}
	if g.gltfPrimSkins == nil {
		g.gltfPrimSkins = make(map[gltfPrimSkinKey]*PartSkin)
	}
	g.gltfPrimSkins[skKey] = ps
	return ps, nil
}

// partVariants returns the materials prim draws with under the KHR_materials_variants variants it maps, ordered by their Built.Variants index, with the object's overlaid shading as its default material has. It returns nil when BuildOptions.MaterialVariants is off, when prim maps none and when a material file replaces the model's materials, since the variants would draw that file too.
//
// The part's mesh UVs are the UV set uvRef reads, through its KHR_texture_transform (TEXCOORD_0 untransformed when uvRef is nil), so a variant material whose base color texture reads another UV set or transform is left out: exported, it would sample the default material's UVs. sets is the order the part takes the primitive's UV sets in. dropped describes each one left out, for ExportGLB to report.
func (g *gltfObject) partVariants(prim *gltf.Primitive, uvRef *gltf.TextureRef, sets gltfUVSets) (out []PartVariant, dropped []string, err error) {
	if !g.materialVariants || len(prim.VariantMappings) == 0 || g.override != "" && !g.overlay {
		return nil, nil, nil
	}
	idx := g.variantIndices(g.doc)
	for _, vi := range slices.Sorted(maps.Keys(prim.VariantMappings)) {
		mi := prim.VariantMappings[vi]
		var matName string
		if mi >= 0 && mi < len(g.doc.Materials) {
			matName = g.doc.Materials[mi].Name
			if ref := g.doc.Materials[mi].BaseColorTexture; mi != prim.Material && ref != nil && !sameUVSource(ref, uvRef) {
				dropped = append(dropped, fmt.Sprintf("variant %q material %q", g.doc.Variants[vi].Name, matName))
				continue
			}
		}
		mat, matID, key, err := g.gltfMaterial(mi)
		if err == nil && g.override != "" {
			mat, matID, key, err = g.overlayMaterial(mat, key)
		}
		if err == nil && sets != (gltfUVSets{}) && key.file == "" && mi >= 0 && mi < len(g.doc.Materials) {
			setGLTFSlotUVs(&mat, &g.doc.Materials[mi], sets)
			key.uvSets = sets
			matID = g.materialID(key)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("variant %d (%q): %w", vi, g.doc.Variants[vi].Name, err)
		}
		out = append(out, PartVariant{Variant: idx[vi], Material: mat, MaterialID: matID, materialKey: key, materialName: matName})
	}
	slices.SortFunc(out, func(a, b PartVariant) int { return cmp.Compare(a.Variant, b.Variant) })
	return out, dropped, nil
}

// clearBakedSlotUVs drops the UV set and transform of ref, which the mesh UVs already went through, from m and from its maps that read them.
func clearBakedSlotUVs(m *Material, ref *gltf.TextureRef) {
	baked := gltfTextureUV(ref)
	for _, s := range [...]*render3d.TextureUV{&m.SlotUVs.BaseColor, &m.SlotUVs.MetallicRoughness, &m.SlotUVs.Normal, &m.SlotUVs.Occlusion, &m.SlotUVs.Emissive} {
		if textureUVEqual(*s, baked) {
			*s = render3d.TextureUV{}
		}
	}
	m.UVTransform, m.UVRotation = render3d.UVTransform{}, 0
	if m.LobeUVs == nil {
		return
	}
	// The material the parts share has these LobeUVs.
	lobes, used := *m.LobeUVs, false
	for _, s := range lobes.slots() {
		if textureUVEqual(*s, baked) {
			*s = render3d.TextureUV{}
		}
		used = used || !s.IsIdentity()
	}
	m.LobeUVs = nil
	if used {
		m.LobeUVs = &lobes
	}
}

// sharedMapRef returns the first of gm's maps, the base color texture aside, when every one of them samples the same UV set other than 0 through the same transform, and nil otherwise.
func sharedMapRef(gm *gltf.Material) *gltf.TextureRef {
	var first *gltf.TextureRef
	for _, ref := range [...]*gltf.TextureRef{gm.MetallicRoughnessTexture, gm.NormalTexture, gm.OcclusionTexture, gm.EmissiveTexture} {
		switch {
		case ref == nil:
		case first == nil:
			first = ref
		case !sameUVSource(ref, first):
			return nil
		}
	}
	if first == nil || first.EffectiveTexCoord() == 0 {
		return nil
	}
	return first
}

// bakedMapRef returns the reference whose UV set and transform prim's mesh UVs can take when its material has no base color texture: sharedMapRef's, or nil when a KHR_materials_variants variant the part keeps has a map reading other UVs, which switching to it would then draw at the wrong coordinates.
func (g *gltfObject) bakedMapRef(prim *gltf.Primitive) *gltf.TextureRef {
	shared := sharedMapRef(&g.doc.Materials[prim.Material])
	if shared == nil || !g.materialVariants {
		return shared
	}
	for _, mi := range prim.VariantMappings {
		if mi < 0 || mi >= len(g.doc.Materials) {
			continue
		}
		gm := &g.doc.Materials[mi]
		for _, ref := range [...]*gltf.TextureRef{gm.BaseColorTexture, gm.MetallicRoughnessTexture, gm.NormalTexture, gm.OcclusionTexture, gm.EmissiveTexture} {
			if ref != nil && !sameUVSource(ref, shared) {
				return nil
			}
		}
	}
	return shared
}

// gltfTextureUV returns the UV set and transform ref reads for a [render3d.MaterialSlotUVs] slot, which numbers only sets 0 and 1: a higher one becomes 0.
func gltfTextureUV(ref *gltf.TextureRef) render3d.TextureUV {
	if ref == nil {
		return render3d.TextureUV{}
	}
	var uvSet uint8
	if tc := ref.EffectiveTexCoord(); tc == 1 {
		uvSet = 1
	}
	return render3d.TextureUV{
		Transform: render3d.UVTransformFromGLTF(ref.Transform),
		UVSet:     uvSet,
	}
}

// sameUVSource reports whether a texture read through ref samples the UVs a mesh built for uvRef carries: the same UV set through the same KHR_texture_transform, a nil uvRef standing for TEXCOORD_0 untransformed.
func sameUVSource(ref, uvRef *gltf.TextureRef) bool {
	tc, tf := 0, (*gltf.TextureTransform)(nil)
	if uvRef != nil {
		tc, tf = uvRef.EffectiveTexCoord(), uvRef.Transform
	}
	if ref.EffectiveTexCoord() != tc {
		return false
	}
	a, b := ref.Transform, tf
	identity := gltf.DefaultTextureTransform()
	if a == nil {
		a = &identity
	}
	if b == nil {
		b = &identity
	}
	return a.Offset == b.Offset && a.Rotation == b.Rotation && a.Scale == b.Scale
}

// variantIndices returns the Built.Variants index of each KHR_materials_variants variant of doc, appending the variants Built.Variants lacks on first use: the n-th variant of a name in doc is the n-th entry of that name, so a single model keeps its own list and models share the variants they name alike.
func (b *builder) variantIndices(doc *gltf.Document) []int {
	if idx, ok := b.variantIdx[doc]; ok {
		return idx
	}
	idx := make([]int, len(doc.Variants))
	seen := make(map[string]int, len(doc.Variants))
	for i, v := range doc.Variants {
		nth := seen[v.Name]
		seen[v.Name] = nth + 1
		idx[i] = -1
		for j, bv := range b.built.Variants {
			if bv.Name != v.Name {
				continue
			}
			if nth == 0 {
				idx[i] = j
				break
			}
			nth--
		}
		if idx[i] < 0 {
			idx[i] = len(b.built.Variants)
			b.built.Variants = append(b.built.Variants, gltf.MaterialVariant{Name: v.Name, Extras: slices.Clone(v.Extras)})
		}
	}
	if b.variantIdx == nil {
		b.variantIdx = make(map[*gltf.Document][]int)
	}
	b.variantIdx[doc] = idx
	return idx
}

// cornerColors returns colors laid out for the vertices flatShaded or expandMeshWithCornerUV2 makes from m: one per triangle corner, read through m's indices (or, without indices, the vertices of m's whole triangles). It returns nil when colors is empty, and colors unchanged when an index is out of range, which the mesh's own expansion reports.
func cornerColors(colors []math3d.Vec4, m render3d.Mesh) []math3d.Vec4 {
	if len(colors) == 0 {
		return nil
	}
	if len(m.Indices) == 0 {
		return slices.Clone(colors[:len(colors)-len(colors)%3])
	}
	out := make([]math3d.Vec4, len(m.Indices))
	for i, v := range m.Indices {
		if int(v) >= len(colors) {
			return colors
		}
		out[i] = colors[v]
	}
	return out
}

// resolveMorphTargetIndex resolves key against rawNames ("" for unnamed targets): exact non-empty name match first, then canonical decimal index ("0", "1", ...). Returns -1 when unmatched.
func resolveMorphTargetIndex(rawNames []string, key string) int {
	if key == "" || len(rawNames) == 0 {
		return -1
	}
	for i, name := range rawNames {
		if name != "" && name == key {
			return i
		}
	}
	if idx, err := strconv.Atoi(key); err == nil && idx >= 0 && idx < len(rawNames) && strconv.Itoa(idx) == key {
		return idx
	}
	return -1
}

// applyMorphWeightOverrides writes matching entries of overrides onto dst in deterministic order (index fallbacks first, then exact name matches so explicit names win when both target the same slot) and records matched keys in matched.
func applyMorphWeightOverrides(dst []float32, rawNames []string, overrides map[string]float32, matched map[string]bool) {
	keys := slices.Sorted(maps.Keys(overrides))
	// Pass 1: decimal index fallbacks (keys that do not match an explicit name).
	for _, k := range keys {
		if hasExactMorphName(rawNames, k) {
			continue
		}
		if idx, err := strconv.Atoi(k); err == nil && idx >= 0 && idx < len(dst) && strconv.Itoa(idx) == k {
			dst[idx] = overrides[k]
			if matched != nil {
				matched[k] = true
			}
		}
	}
	// Pass 2: explicit target name matches (applied to every target carrying that name).
	for _, k := range keys {
		if k == "" {
			continue
		}
		hit := false
		for i, name := range rawNames {
			if name == k {
				dst[i] = overrides[k]
				hit = true
			}
		}
		if hit && matched != nil {
			matched[k] = true
		}
	}
}

func hasExactMorphName(rawNames []string, key string) bool {
	if key == "" {
		return false
	}
	for _, name := range rawNames {
		if name == key {
			return true
		}
	}
	return false
}

// anyNonZero reports whether any weight is not zero.
func anyNonZero(weights []float32) bool {
	for _, w := range weights {
		if w != 0 {
			return true
		}
	}
	return false
}

// evalMorphMeshCPU evaluates mm's base geometry with weights into posDst and normDst, growing or reusing the provided slices.
func evalMorphMeshCPU(mm *render3d.MorphMesh, weights []float32, posDst, normDst []math3d.Vec3) ([]math3d.Vec3, []math3d.Vec3) {
	pos := append(posDst[:0], mm.Base.Positions...)
	var norm []math3d.Vec3
	hasNormals := len(mm.Base.Normals) > 0
	if hasNormals {
		norm = append(normDst[:0], mm.Base.Normals...)
	}
	morphedNormals := false
	for ti, w := range weights {
		if w == 0 || ti >= len(mm.Targets) {
			continue
		}
		t := mm.Targets[ti]
		if len(t.Positions) > 0 {
			for i, d := range t.Positions {
				pos[i] = pos[i].Add(d.Scale(w))
			}
		}
		if hasNormals && len(t.Normals) > 0 {
			morphedNormals = true
			for i, d := range t.Normals {
				norm[i] = norm[i].Add(d.Scale(w))
			}
		}
	}
	if morphedNormals {
		for i := range norm {
			norm[i] = norm[i].Norm()
		}
	}
	return pos, norm
}

// linearRGBHex returns linear RGB c, clamped to [0, 1], as an sRGB "#rrggbb" color.
func linearRGBHex(c [3]float32) string {
	toSRGB := func(v float32) int {
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*float32(math.Pow(float64(v), 1/2.4)) - 0.055
		}
		return int(v*255 + 0.5)
	}
	return fmt.Sprintf("#%02x%02x%02x", toSRGB(c[0]), toSRGB(c[1]), toSRGB(c[2]))
}

// primitiveMesh converts a static glTF triangle primitive into a triangle list, with UVs from uvRef's UV set and transform when it is not nil, UV2s from lmRef (or TEXCOORD_1 when present), ExtraUVs from TEXCOORD_2 and up, ExtraColors from COLOR_1 and up, and Custom from its underscore-prefixed attributes. It also returns the primitive's COLOR_0 values, one per vertex of the returned mesh, or nil when it has none.
func (g *gltfObject) primitiveMesh(prim *gltf.Primitive, uvRef *gltf.TextureRef, lmRef *gltf.LightmapRef) (render3d.Mesh, []math3d.Vec4, error) {
	m := render3d.Mesh{Positions: prim.Positions, Normals: prim.Normals, UVs: prim.TexCoords0}
	if uvRef != nil {
		uvs, err := g.doc.TransformTexCoords(*prim, uvRef, nil)
		if err != nil {
			return render3d.Mesh{}, nil, err
		}
		m.UVs = uvs
	}
	if lmRef != nil {
		uv2, _, err := g.doc.LightmapTexCoords(*prim, lmRef)
		if err != nil {
			return render3d.Mesh{}, nil, err
		}
		m.UV2s = uv2
	} else if len(prim.TexCoords1) == len(m.Positions) && len(prim.TexCoords1) > 0 {
		m.UV2s = prim.TexCoords1
	}
	indices, err := triangleList(prim.Mode, prim.Indices, len(m.Positions))
	if err != nil {
		return render3d.Mesh{}, nil, err
	}
	m.Indices, m.Faces = indices, prim.Faces
	m.ExtraUVs = gltfExtraUVs(prim)
	m.ExtraColors = gltfExtraColors(prim)
	m.Custom = customFromGLTF(prim)
	var colors []math3d.Vec4
	if len(prim.Colors0) > 0 {
		if len(prim.Colors0) != len(m.Positions) {
			return render3d.Mesh{}, nil, fmt.Errorf("%d COLOR_0 values for %d positions", len(prim.Colors0), len(m.Positions))
		}
		for i, c := range prim.Colors0 {
			if math.IsNaN(float64(c.X)) || math.IsInf(float64(c.X), 0) ||
				math.IsNaN(float64(c.Y)) || math.IsInf(float64(c.Y), 0) ||
				math.IsNaN(float64(c.Z)) || math.IsInf(float64(c.Z), 0) ||
				math.IsNaN(float64(c.W)) || math.IsInf(float64(c.W), 0) {
				return render3d.Mesh{}, nil, fmt.Errorf("COLOR_0 element %d is not finite", i)
			}
		}
		colors = prim.Colors0
		m.LinearColors = colors
	}
	if len(m.Normals) == 0 {
		m = flatShaded(m)
		colors = m.LinearColors
	}
	if err := m.Validate(); err != nil {
		return render3d.Mesh{}, nil, err
	}
	if len(colors) != 0 && len(colors) != len(m.Positions) {
		return render3d.Mesh{}, nil, fmt.Errorf("%d COLOR_0 values for %d positions", len(colors), len(m.Positions))
	}
	return m, colors, nil
}

// primitiveMorphMesh converts a glTF triangle primitive with morph targets into both its runtime render3d.MorphMesh (base geometry, targets and initial weights) and its initially evaluated render3d.Mesh for bounds, picking and static inspection. It also returns the primitive's COLOR_0 values aligned with the mesh's vertices, or nil when it has none.
func (g *gltfObject) primitiveMorphMesh(prim *gltf.Primitive, uvRef *gltf.TextureRef, lmRef *gltf.LightmapRef, weights []float32) (render3d.Mesh, []math3d.Vec4, *render3d.MorphMesh, error) {
	base := render3d.Mesh{Positions: prim.Positions, Normals: prim.Normals, UVs: prim.TexCoords0}
	// uvSrc records the glTF set each of the mesh's first two UV sets comes from, and uvTransform the transform its UVs take.
	uvSrc := [2]int{0, 1}
	var uvTransform *gltf.TextureTransform
	if uvRef != nil {
		uvs, err := g.doc.TransformTexCoords(*prim, uvRef, nil)
		if err != nil {
			return render3d.Mesh{}, nil, nil, err
		}
		base.UVs = uvs
		uvSrc[0], uvTransform = uvRef.EffectiveTexCoord(), uvRef.Transform
	}
	if lmRef != nil {
		uv2, fallback, err := g.doc.LightmapTexCoords(*prim, lmRef)
		if err != nil {
			return render3d.Mesh{}, nil, nil, err
		}
		base.UV2s = uv2
		uvSrc[1] = lmRef.Texture.EffectiveTexCoord()
		if fallback {
			uvSrc[1] = 0
		}
	} else if len(prim.TexCoords1) == len(base.Positions) && len(prim.TexCoords1) > 0 {
		base.UV2s = prim.TexCoords1
	}
	indices, err := triangleList(prim.Mode, prim.Indices, len(base.Positions))
	if err != nil {
		return render3d.Mesh{}, nil, nil, err
	}
	base.Indices, base.Faces = indices, prim.Faces
	base.ExtraUVs = gltfExtraUVs(prim)
	base.ExtraColors = gltfExtraColors(prim)
	base.Custom = customFromGLTF(prim)
	var colors []math3d.Vec4
	if len(prim.Colors0) > 0 {
		if len(prim.Colors0) != len(base.Positions) {
			return render3d.Mesh{}, nil, nil, fmt.Errorf("%d COLOR_0 values for %d positions", len(prim.Colors0), len(base.Positions))
		}
		for i, c := range prim.Colors0 {
			if math.IsNaN(float64(c.X)) || math.IsInf(float64(c.X), 0) ||
				math.IsNaN(float64(c.Y)) || math.IsInf(float64(c.Y), 0) ||
				math.IsNaN(float64(c.Z)) || math.IsInf(float64(c.Z), 0) ||
				math.IsNaN(float64(c.W)) || math.IsInf(float64(c.W), 0) {
				return render3d.Mesh{}, nil, nil, fmt.Errorf("COLOR_0 element %d is not finite", i)
			}
		}
		colors = prim.Colors0
		base.LinearColors = colors
	}

	targets := make([]render3d.MorphTarget, len(prim.Targets))
	// The UV and color deltas follow the sets the part's mesh takes from the primitive's.
	uvSets := make([][][]math3d.Vec2, len(prim.Targets))
	colorSets := make([][][]math3d.Vec4, len(prim.Targets))
	for ti, rt := range prim.Targets {
		uvSets[ti], colorSets[ti] = gltfMorphSets(rt, &base, uvSrc, uvTransform)
	}
	if len(base.Normals) == 0 {
		origPosCount := len(base.Positions)
		idx := base.Indices
		if len(idx) == 0 {
			idx = make([]uint32, origPosCount-origPosCount%3)
			for i := range idx {
				idx[i] = uint32(i)
			}
		}
		base = flatShaded(base)
		colors = base.LinearColors
		for ti, rt := range prim.Targets {
			if len(rt.Positions) == origPosCount && len(base.Positions) == len(idx) {
				expanded := make([]math3d.Vec3, len(idx))
				valid := true
				for j, v := range idx {
					if int(v) >= origPosCount {
						valid = false
						break
					}
					expanded[j] = rt.Positions[v]
				}
				if valid {
					targets[ti].Positions = expanded
				}
			}
			// Flat shading gives each corner its own vertex, so the deltas are spread to the corners as the base sets are.
			if len(base.Positions) == len(idx) {
				for set, d := range uvSets[ti] {
					if e := gatherDeltas(d, idx); e != nil {
						targets[ti].TexCoords = append(targets[ti].TexCoords, make([][]math3d.Vec2, set+1-len(targets[ti].TexCoords))...)
						targets[ti].TexCoords[set] = e
					}
				}
				for set, d := range colorSets[ti] {
					if e := gatherDeltas(d, idx); e != nil {
						targets[ti].Colors = append(targets[ti].Colors, make([][]math3d.Vec4, set+1-len(targets[ti].Colors))...)
						targets[ti].Colors[set] = e
					}
				}
			}
		}
	} else {
		// TANGENT deltas apply to the written TANGENT over TEXCOORD_0, so they are kept only where the base keeps it (see withNormalMapTangents' callers): a base color UV set or transform makes the part generate its tangents instead.
		morphTangents := uvRef == nil && len(prim.Tangents) == len(base.Positions) && slices.ContainsFunc(prim.Targets, func(t gltf.MorphTarget) bool { return len(t.Tangents) != 0 })
		if morphTangents {
			base.Tangents = prim.Tangents
		}
		for ti, rt := range prim.Targets {
			targets[ti] = render3d.MorphTarget{
				Positions: rt.Positions,
				Normals:   rt.Normals,
				TexCoords: uvSets[ti],
				Colors:    colorSets[ti],
			}
			if morphTangents {
				targets[ti].Tangents = rt.Tangents
			}
		}
	}

	mm := &render3d.MorphMesh{
		Base:    base,
		Targets: targets,
		Weights: slices.Clone(weights),
	}
	if err := mm.Validate(); err != nil {
		return render3d.Mesh{}, nil, nil, err
	}
	if len(colors) != 0 && len(colors) != len(base.Positions) {
		return render3d.Mesh{}, nil, nil, fmt.Errorf("%d COLOR_0 values for %d positions", len(colors), len(base.Positions))
	}

	evalMesh := base
	if anyNonZero(weights) {
		pos, norm := evalMorphMeshCPU(mm, weights, nil, nil)
		evalMesh.Positions = pos
		if norm != nil {
			evalMesh.Normals = norm
		}
		if len(base.Tangents) != 0 {
			evalMesh.Tangents = render3d.MorphTangents(nil, base.Tangents, evalMesh.Normals, targets, weights)
		}
		morphMeshSets(&evalMesh, mm, weights)
		// Part.VertexColors and Mesh.LinearColors are one slice.
		if len(colors) != 0 && hasColorDeltas(mm, 0) {
			colors = evalMesh.LinearColors
		}
	}
	return evalMesh, colors, mm, nil
}

// triangleList returns the indices of a triangle list drawing the triangles of mode, with indices or, when it has none, its count vertices in order. A list keeps its indices, nil when it has none; a strip or fan is unrolled, with every other strip triangle's first two vertices swapped to keep its winding.
func triangleList(mode gltf.PrimitiveMode, indices []uint32, count int) ([]uint32, error) {
	if mode == gltf.ModeTriangles {
		return indices, nil
	}
	at := func(i int) uint32 { return uint32(i) }
	n := count
	if len(indices) > 0 {
		at = func(i int) uint32 { return indices[i] }
		n = len(indices)
	}
	if n < 3 {
		return nil, fmt.Errorf("a triangle strip or fan needs 3 vertices, not %d", n)
	}
	out := make([]uint32, 0, 3*(n-2))
	for i := 0; i+2 < n; i++ {
		switch {
		case mode == gltf.ModeTriangleFan:
			out = append(out, at(0), at(i+1), at(i+2))
		case i%2 == 0:
			out = append(out, at(i), at(i+1), at(i+2))
		default:
			out = append(out, at(i+1), at(i), at(i+2))
		}
	}
	return out, nil
}

// flatShaded returns m with one vertex per triangle corner and each triangle's face normal, as glTF says to draw a primitive without normals.
func flatShaded(m render3d.Mesh) render3d.Mesh {
	if err := m.GenerateNormals(false, 0); err != nil {
		return m // Validate reports the bad index or attribute.
	}
	return m
}

// mtoonScreenOutlineReferenceHeight converts VRMC_materials_mtoon's screenCoordinates outlineWidthFactor (a ratio to viewport height) into pixels for Material.OutlineWidth with OutlineScreen set.
const mtoonScreenOutlineReferenceHeight float32 = 1080

// mtoonToToonShading converts a glTF VRMC_materials_mtoon extension into ToonShading for a material whose linear base color factor is baseColor.
// MToon's 2-tone transition maps to Bands 2, Threshold clamped(-ShadingShiftFactor, -1, 0.999), Smoothness (1 - clamp(ShadingToonyFactor, 0, 1)) * 0.5, ShadowColor per-channel clamp(shadeColorFactor / baseColorFactor, 0, 1) (0 where baseColorFactor is <= 0) so baseColor * ShadowColor reproduces shadeColorFactor, and Rim to the Rec. 709 luminance of parametricRimColorFactor scaled by pow(clamp(0.85 + parametricRimLiftFactor, 0, 1), max(parametricRimFresnelPowerFactor, 1e-5)) at the midpoint of the toon shader's grazing rim band.
func mtoonToToonShading(mt *gltf.MToon, baseColor math3d.Vec4) ToonShading {
	threshold := min(max(-mt.ShadingShiftFactor, -1), 0.999)
	if math.IsNaN(float64(threshold)) || threshold == 0 {
		threshold = 0
	}
	toony := toonUnit(mt.ShadingToonyFactor)
	smoothness := (1 - toony) * 0.5

	shadowRatio := func(shade, base float32) float32 {
		if !(base > 0) || !(shade > 0) || math.IsInf(float64(shade), 0) || math.IsInf(float64(base), 0) {
			return 0
		}
		return toonUnit(shade / base)
	}
	shadow := math3d.Vec3{
		X: shadowRatio(mt.ShadeColorFactor.X, baseColor.X),
		Y: shadowRatio(mt.ShadeColorFactor.Y, baseColor.Y),
		Z: shadowRatio(mt.ShadeColorFactor.Z, baseColor.Z),
	}

	rimColor := mt.ParametricRimColorFactor
	luma := 0.2126*toonUnit(rimColor.X) + 0.7152*toonUnit(rimColor.Y) + 0.0722*toonUnit(rimColor.Z)
	var rim float32
	if luma > 0 {
		lift := mt.ParametricRimLiftFactor
		if math.IsNaN(float64(lift)) {
			lift = 0
		}
		power := mt.ParametricRimFresnelPowerFactor
		if math.IsNaN(float64(power)) || power < 1e-5 {
			power = 1e-5
		}
		baseTerm := toonUnit(0.85 + lift)
		rim = toonUnit(luma * float32(math.Pow(float64(baseTerm), float64(power))))
	}

	return ToonShading{
		Bands:               2,
		Rim:                 rim,
		Smoothness:          smoothness,
		Threshold:           &threshold,
		ShadowColor:         shadow,
		ShadeColor:          mt.ShadeColorFactor,
		MatcapFactor:        math3d.Vec3{X: mt.MatcapFactor[0], Y: mt.MatcapFactor[1], Z: mt.MatcapFactor[2]},
		RimColor:            mt.ParametricRimColorFactor,
		RimFresnelPower:     mt.ParametricRimFresnelPowerFactor,
		RimLift:             mt.ParametricRimLiftFactor,
		RimLightingMix:      toonUnit(mt.RimLightingMixFactor),
		OutlineLightingMix:  toonUnit(mt.OutlineLightingMixFactor),
		GIEqualization:      toonUnit(mt.GIEqualizationFactor),
		UVAnimationScrollX:  mt.UVAnimationScrollXSpeedFactor,
		UVAnimationScrollY:  mt.UVAnimationScrollYSpeedFactor,
		UVAnimationRotation: mt.UVAnimationRotationSpeedFactor,
	}
}

// sidecarMaterial returns the material file the model's import settings map glTF material mi to by its name (importsettings.Model.Materials), or "" when they map none. It reports a mapped name no material of the model has, so a misspelt name does not silently keep the glTF material.
func (g *gltfObject) sidecarMaterial(mi int) (string, error) {
	model := g.modelPath
	if model == "" {
		model = g.sidecarModel
	}
	if model == "" || mi < 0 || mi >= len(g.doc.Materials) {
		return "", nil
	}
	f, err := g.loadImportSettings(model)
	if err != nil {
		return "", err
	}
	if f == nil || f.Model == nil || len(f.Model.Materials) == 0 {
		return "", nil
	}
	for _, name := range slices.Sorted(maps.Keys(f.Model.Materials)) {
		if !slices.ContainsFunc(g.doc.Materials, func(m gltf.Material) bool { return m.Name == name }) {
			return "", fmt.Errorf("import settings %q model.materials: model %q has no material named %q", importsettings.Path(model), model, name)
		}
	}
	return f.Model.Materials[g.doc.Materials[mi].Name], nil
}

// gltfMaterial returns the glTF material mi of the model, or glTF's default material for -1, or, when the model's import settings map mi's name to a material file (sidecarMaterial), that file's material.
func (g *gltfObject) gltfMaterial(mi int) (Material, uint32, materialKey, error) {
	if mi < 0 || mi >= len(g.doc.Materials) {
		mi = -1
	}
	if path, err := g.sidecarMaterial(mi); err != nil {
		return Material{}, 0, materialKey{}, err
	} else if path != "" {
		return g.fileMaterial(path)
	}
	unlit := mi >= 0 && g.doc.Materials[mi].Unlit && g.doc.Materials[mi].MToon == nil
	key := makeGLTFMaterialKey(g.modelPath, g.doc, mi, unlit)
	gkey := gltfMatKey{modelPath: key.modelPath, doc: key.doc, index: key.index, unlit: unlit}
	if entry, ok := g.gltfMats[gkey]; ok {
		return *entry.mat, entry.id, key, nil
	}
	m := Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Metallic: 1, Roughness: 1, IOR: render3d.DefaultMaterialIOR, AlphaMode: render3d.AlphaOpaque, AlphaCutoff: 0.5}
	if mi >= 0 {
		gm := &g.doc.Materials[mi]
		mode, err := render3d.AlphaModeFromGLTF(gm.AlphaMode)
		if err != nil {
			return Material{}, 0, materialKey{}, err
		}
		strength, err := gm.EmissiveStrength()
		if err != nil {
			return Material{}, 0, materialKey{}, err
		}
		ior, err := gm.IOR()
		if err != nil {
			return Material{}, 0, materialKey{}, err
		}
		depthLayer, err := gm.DepthLayer()
		if err != nil {
			return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q): %w", mi, gm.Name, err)
		}
		m = Material{
			BaseColor:   gm.BaseColorFactor,
			Metallic:    gm.MetallicFactor,
			Roughness:   gm.RoughnessFactor,
			IOR:         ior,
			Emissive:    gm.EmissiveFactor.Scale(strength),
			AlphaMode:   mode,
			AlphaCutoff: gm.AlphaCutoff,
			DoubleSided: gm.DoubleSided,
			Unlit:       gm.Unlit && gm.MToon == nil,
			DepthLayer:  render3d.ClampDepthLayer(depthLayer),
		}
		if mt := gm.MToon; mt != nil {
			m.Shading = MaterialToon
			m.Toon = mtoonToToonShading(mt, m.BaseColor)
			m.RenderQueueOffset = mt.RenderQueueOffsetNumber
			if mt.ShadeMultiplyTexture != nil {
				tex, err := g.gltfTexture(mt.ShadeMultiplyTexture.TextureIndex, true)
				if err != nil {
					return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) mtoon shade multiply texture: %w", mi, gm.Name, err)
				}
				m.Toon.ShadeMultiplyTexture = tex
			}
			if mt.ShadingShiftTexture != nil {
				tex, err := g.gltfTexture(mt.ShadingShiftTexture.TextureIndex, false)
				if err != nil {
					return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) mtoon shading shift texture: %w", mi, gm.Name, err)
				}
				m.Toon.ShadingShiftTexture = tex
				m.Toon.ShadingShiftTextureScale = mt.ShadingShiftTexture.Scale
			}
			if mt.MatcapTexture != nil {
				tex, err := g.gltfTexture(mt.MatcapTexture.TextureIndex, true)
				if err != nil {
					return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) mtoon matcap texture: %w", mi, gm.Name, err)
				}
				m.Toon.MatcapTexture = tex
			}
			if mt.RimMultiplyTexture != nil {
				tex, err := g.gltfTexture(mt.RimMultiplyTexture.TextureIndex, true)
				if err != nil {
					return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) mtoon rim multiply texture: %w", mi, gm.Name, err)
				}
				m.Toon.RimMultiplyTexture = tex
			}
			if mt.UVAnimationMaskTexture != nil {
				tex, err := g.gltfTexture(mt.UVAnimationMaskTexture.TextureIndex, false)
				if err != nil {
					return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) mtoon uv animation mask texture: %w", mi, gm.Name, err)
				}
				m.Toon.UVAnimationMaskTexture = tex
			}
			if mt.TransparentWithZWrite && m.AlphaMode == render3d.AlphaBlend {
				m.DepthWrite = DepthWriteOn
			}
			if mt.OutlineWidthFactor > 0 && !math.IsInf(float64(mt.OutlineWidthFactor), 0) {
				oc := mt.OutlineColorFactor
				switch mt.OutlineWidthMode {
				case gltf.MToonOutlineWorldCoordinates:
					m.OutlineScreen = false
					m.OutlineWidth = mt.OutlineWidthFactor
					m.OutlineColor = math3d.Vec4{X: oc.X, Y: oc.Y, Z: oc.Z, W: 1}
				case gltf.MToonOutlineScreenCoordinates:
					m.OutlineScreen = true
					m.OutlineWidth = mt.OutlineWidthFactor * mtoonScreenOutlineReferenceHeight
					m.OutlineColor = math3d.Vec4{X: oc.X, Y: oc.Y, Z: oc.Z, W: 1}
				}
				if m.OutlineWidth > 0 && mt.OutlineWidthMultiplyTexture != nil {
					tex, err := g.gltfTexture(mt.OutlineWidthMultiplyTexture.TextureIndex, false)
					if err != nil {
						return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) mtoon outline width texture: %w", mi, gm.Name, err)
					}
					if tex != nil {
						m.OutlineWidthSource = OutlineWidthSource{
							Texture:        tex,
							TextureChannel: ColorChannelG,
						}
					}
				}
			}
		}
		if gm.Transmission != nil {
			m.Transmission = gm.Transmission.Factor
			if gm.Transmission.Texture != nil {
				m.TransmissionTexture, err = g.gltfTexture(gm.Transmission.Texture.TextureIndex, false)
				if err != nil {
					return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) transmission texture: %w", mi, gm.Name, err)
				}
			}
		}
		lobeTexture := func(ref *gltf.TextureRef, dst **Texture, slot string, srgb bool) error {
			if ref == nil {
				return nil
			}
			var err error
			if *dst, err = g.gltfTexture(ref.TextureIndex, srgb); err != nil {
				return fmt.Errorf("material %d (%q) %s: %w", mi, gm.Name, slot, err)
			}
			return nil
		}
		if gm.Clearcoat != nil {
			m.Clearcoat = gm.Clearcoat.Factor
			m.ClearcoatRoughness = gm.Clearcoat.RoughnessFactor
			if err := lobeTexture(gm.Clearcoat.Texture, &m.ClearcoatTexture, "clearcoat texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			if err := lobeTexture(gm.Clearcoat.RoughnessTexture, &m.ClearcoatRoughnessTexture, "clearcoat roughness texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			if err := lobeTexture(gm.Clearcoat.NormalTexture, &m.ClearcoatNormalTexture, "clearcoat normal texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			if gm.Clearcoat.NormalTexture != nil {
				m.ClearcoatNormalScale = gm.Clearcoat.NormalTexture.Scale
			}
		}
		if sh := gm.Sheen; sh != nil {
			m.Sheen = render3d.SheenFeature{Color: [3]float32{sh.ColorFactor.X, sh.ColorFactor.Y, sh.ColorFactor.Z}, Roughness: sh.RoughnessFactor}
			if err := lobeTexture(sh.ColorTexture, &m.SheenColorTexture, "sheen color texture", true); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			if err := lobeTexture(sh.RoughnessTexture, &m.SheenRoughnessTexture, "sheen roughness texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
		}
		if dt := gm.DiffuseTransmission; dt != nil {
			m.Subsurface = render3d.SubsurfaceFeature{Amount: dt.Factor, Color: [3]float32{dt.ColorFactor.X, dt.ColorFactor.Y, dt.ColorFactor.Z}}
			if err := lobeTexture(dt.Texture, &m.SubsurfaceTexture, "diffuse transmission texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			if err := lobeTexture(dt.ColorTexture, &m.SubsurfaceColorTexture, "diffuse transmission color texture", true); err != nil {
				return Material{}, 0, materialKey{}, err
			}
		}
		if an := gm.Anisotropy; an != nil {
			m.Anisotropy = render3d.AnisotropyFeature{Strength: an.Strength, Rotation: an.Rotation}
			if err := lobeTexture(an.Texture, &m.AnisotropyTexture, "anisotropy texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
		}
		if sp := gm.Specular; sp != nil {
			m.Specular = MaterialSpecular{Enabled: true, Factor: sp.Factor, Color: sp.ColorFactor}
			if err := lobeTexture(sp.Texture, &m.SpecularTexture, "specular texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			if err := lobeTexture(sp.ColorTexture, &m.SpecularColorTexture, "specular color texture", true); err != nil {
				return Material{}, 0, materialKey{}, err
			}
		}
		if ir := gm.Iridescence; ir != nil {
			m.Iridescence = MaterialIridescence{Factor: ir.Factor, IOR: ir.IOR, ThicknessMinimum: ir.ThicknessMinimum, ThicknessMaximum: ir.ThicknessMaximum}
			if err := lobeTexture(ir.Texture, &m.IridescenceTexture, "iridescence texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			if err := lobeTexture(ir.ThicknessTexture, &m.IridescenceThicknessTexture, "iridescence thickness texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
		}
		if dp := gm.Dispersion; dp != nil {
			m.Dispersion = dp.Dispersion
		}
		if v := gm.Volume; v != nil {
			m.Volume = MaterialVolume{ThicknessFactor: v.ThicknessFactor, AttenuationDistance: v.AttenuationDistance, AttenuationColor: v.AttenuationColor}
			if err := lobeTexture(v.ThicknessTexture, &m.ThicknessTexture, "thickness texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
			// Diffuse shading needs one radius. Keep its approximation separate from the original optics.
			if gm.DiffuseTransmission != nil && v.ThicknessFactor > 0 {
				m.Subsurface.Radius = v.ThicknessFactor
				if !math.IsInf(float64(v.AttenuationDistance), 1) {
					m.Subsurface.Radius = v.AttenuationDistance
				}
			}
		}
		// Without a map or with a factor of 0 the extension only shifts the whole surface by a constant, which is not relief and is left out.
		if d := gm.Displacement; d != nil && d.Texture != nil && d.Factor != 0 {
			m.Displacement = render3d.DisplacementFeature{Scale: d.Factor, Midlevel: -d.Offset / d.Factor}
			if err := lobeTexture(d.Texture, &m.DisplacementTexture, "displacement texture", false); err != nil {
				return Material{}, 0, materialKey{}, err
			}
		}
		if gm.BaseColorTexture != nil {
			tex, err := g.gltfTexture(gm.BaseColorTexture.TextureIndex, true)
			if err != nil {
				return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) base color texture: %w", mi, gm.Name, err)
			}
			m.BaseColorTexture = tex
		}
		if gm.MetallicRoughnessTexture != nil {
			m.MetallicRoughnessTexture, err = g.gltfTexture(gm.MetallicRoughnessTexture.TextureIndex, false)
			if err != nil {
				return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) metallic-roughness texture: %w", mi, gm.Name, err)
			}
		}
		if gm.NormalTexture != nil {
			m.NormalTexture, err = g.gltfTexture(gm.NormalTexture.TextureIndex, false)
			if err != nil {
				return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) normal texture: %w", mi, gm.Name, err)
			}
			m.NormalScale = gm.NormalTexture.Scale
		}
		if gm.OcclusionTexture != nil {
			m.OcclusionTexture, err = g.gltfTexture(gm.OcclusionTexture.TextureIndex, false)
			if err != nil {
				return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) occlusion texture: %w", mi, gm.Name, err)
			}
			m.OcclusionStrength = gm.OcclusionTexture.Strength
		}
		if gm.EmissiveTexture != nil {
			m.EmissiveTexture, err = g.gltfTexture(gm.EmissiveTexture.TextureIndex, true)
			if err != nil {
				return Material{}, 0, materialKey{}, fmt.Errorf("material %d (%q) emissive texture: %w", mi, gm.Name, err)
			}
		}
		setGLTFSlotUVs(&m, gm, gltfUVSets{})
	}
	id := g.materialID(key)
	if g.gltfMats == nil {
		g.gltfMats = make(map[gltfMatKey]gltfMatEntry)
	}
	mc := m
	g.gltfMats[gkey] = gltfMatEntry{mat: &mc, id: id}
	return m, id, key, nil
}

type preparedGLTFTexture struct {
	raw       []byte
	sampler   render3d.SamplerOptions
	mipmaps   bool
	packed    bool
	ktx2      bool
	maxDim    int
	srgb      bool
	name      string
	rawName   string
	digestKey gltfTextureDigestKey
}

// collectSceneModelPaths gathers unique glTF model paths referenced by active
// objects in document order so Assets.prewarmModels can load them concurrently.
func collectSceneModelPaths(doc *sceneformat.SceneDoc, builtObjects map[string]*scene3d.Node) []string {
	var paths []string
	var seen map[string]struct{}
	add := func(p string) {
		if p == "" {
			return
		}
		if seen == nil {
			seen = make(map[string]struct{})
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		paths = append(paths, p)
	}
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if builtObjects[o.ID] == nil {
				return true
			}
			add(o.Model)
			if o.Occluder != nil {
				add(o.Occluder.Model)
			}
			return true
		})
	}
	return paths
}

// prepareGLTFTexture resolves the glTF sampler, extracts the raw embedded image
// or KTX2 bytes, and computes its content-deduplication key before any pixel
// decoding occurs.
func prepareGLTFTexture(doc *gltf.Document, t *gltf.Texture, imgIdx int, packed bool, maxDim int, srgb bool) (preparedGLTFTexture, error) {
	var s gltf.Sampler
	if t.Sampler >= 0 && t.Sampler < len(doc.Samplers) {
		s = doc.Samplers[t.Sampler]
	}
	opts, mips, err := render3d.SamplerOptionsFromGLTF(s)
	if err != nil {
		return preparedGLTFTexture{}, err
	}
	rawName := doc.Images[imgIdx].Name
	name := fmt.Sprintf("image %d", imgIdx)
	if rawName != "" {
		name = fmt.Sprintf("image %d (%s)", imgIdx, rawName)
	}
	isKTX2 := t.BasisSource >= 0 || isGLTFImageKTX2(doc.Images[imgIdx])
	var raw []byte
	if isKTX2 {
		raw, err = doc.ImageKTX2(imgIdx)
		if err != nil {
			return preparedGLTFTexture{}, err
		}
		h, _, err := ktx2.DecodeHeader(raw)
		if err != nil {
			return preparedGLTFTexture{}, fmt.Errorf("ktx2 %s: %w", name, err)
		}
		if opts, err = render3d.KTX2Sampler(raw, opts); err != nil {
			return preparedGLTFTexture{}, fmt.Errorf("ktx2 %s: %w", name, err)
		}
		mips = h.LevelCount > 1
	} else {
		raw, err = doc.ImageBytes(imgIdx)
		if err != nil {
			return preparedGLTFTexture{}, err
		}
		if bytes.HasPrefix(raw, ktx2.Identifier[:]) {
			return preparedGLTFTexture{}, fmt.Errorf("gltf: image %d is a KTX2 texture (KHR_texture_basisu); use ImageKTX2 instead of DecodeImage", imgIdx)
		}
	}
	effMaxDim := 0
	if !isKTX2 && maxDim > 0 {
		effMaxDim = maxDim
	}
	effPacked := packed && !isKTX2
	digestSRGB := effMaxDim > 0 && !effPacked && srgb
	samplerKey := opts
	samplerKey.Label = ""
	return preparedGLTFTexture{
		raw:     raw,
		sampler: opts,
		mipmaps: mips,
		packed:  effPacked,
		ktx2:    isKTX2,
		maxDim:  effMaxDim,
		srgb:    srgb,
		name:    name,
		rawName: rawName,
		digestKey: gltfTextureDigestKey{
			digest:    sha256.Sum256(raw),
			sampler:   samplerKey,
			mipmaps:   mips,
			packed:    effPacked,
			ktx2:      isKTX2,
			maxDim:    effMaxDim,
			srgb:      digestSRGB,
			precision: render3d.TexturePrecision8,
		},
	}, nil
}

// finishDecodeGLTFTexture completes decoding (or packing) of a texture prepared
// by prepareGLTFTexture into a *Texture, taking an image of its own from pixels when it is not nil.
func finishDecodeGLTFTexture(imgIdx int, key textureKey, prep preparedGLTFTexture, pixels *gltfPixels) (*Texture, error) {
	if prep.ktx2 {
		raw := prep.raw
		if cap(raw) > len(raw) {
			// Copy out of a larger doc.Buffers chunk because DropUploadedData keeps KTX2Data.
			raw = bytes.Clone(raw)
		}
		return &Texture{
			Name:          prep.name,
			KTX2:          &KTX2Data{Bytes: raw},
			Sampler:       prep.sampler,
			Mipmaps:       prep.mipmaps,
			key:           key,
			gltfLabel:     prep.name,
			gltfImageName: prep.rawName,
		}, nil
	}
	if prep.packed {
		// Cap capacity to length so the read-only payload cannot overwrite adjacent buffer bytes.
		// DropUploadedData clears both Image and Encoded along with doc.Buffers, so no extra copy is needed.
		raw := prep.raw[:len(prep.raw):len(prep.raw)]
		img, err := render3d.NewEncodedImage(raw)
		if err != nil {
			return nil, fmt.Errorf("gltf: decode image %d: %w", imgIdx, err)
		}
		tex := &Texture{
			Name:          prep.name,
			Image:         img,
			Sampler:       prep.sampler,
			Mipmaps:       prep.mipmaps,
			MaxDimension:  prep.maxDim,
			key:           key,
			gltfLabel:     prep.name,
			gltfImageName: prep.rawName,
		}
		if mime := mimeTypeForImageBytes(raw); mime != "" {
			tex.Encoded = &EncodedImage{Bytes: raw, MimeType: mime}
		}
		return tex, nil
	}
	if pixels == nil {
		var err error
		if pixels, err = decodeGLTFPixels(imgIdx, prep); err != nil {
			return nil, err
		}
	}
	return &Texture{
		Name:               prep.name,
		Image:              pixels.img,
		Encoded:            pixels.encoded,
		Sampler:            prep.sampler,
		Mipmaps:            prep.mipmaps,
		MaxDimension:       prep.maxDim,
		key:                key,
		gltfLabel:          prep.name,
		gltfImageName:      prep.rawName,
		sourceImageHash:    pixels.hash,
		hasSourceImageHash: pixels.hasHash,
	}, nil
}

// decodeGLTFPixels decodes the image of a texture that prepareGLTFTexture prepared and that stays neither packed nor KTX2.
func decodeGLTFPixels(imgIdx int, prep preparedGLTFTexture) (*gltfPixels, error) {
	r := bytePeeker{b: prep.raw}
	img, format, err := image.Decode(&r)
	if err != nil {
		return nil, fmt.Errorf("gltf: decode image %d: %w", imgIdx, err)
	}
	scaled := false
	if prep.maxDim > 0 {
		img, scaled = downscaleImage(img, prep.maxDim, prep.srgb)
	}
	px := &gltfPixels{img: img}
	if !scaled {
		if mime := mimeTypeForImageFormat(format); mime != "" {
			px.encoded = &EncodedImage{Bytes: prep.raw[:len(prep.raw):len(prep.raw)], MimeType: mime}
			px.hash, px.hasHash = textureImageFingerprint(img)
		}
	}
	return px, nil
}

// decodeGLTFTexture decodes the image (or keeps the encoded KTX2 container, and with packed any other image as a render3d.EncodedImage) and sampler of the glTF texture t, whose image index is imgIdx.
func decodeGLTFTexture(doc *gltf.Document, t *gltf.Texture, imgIdx int, key textureKey, packed bool) (*Texture, error) {
	prep, err := prepareGLTFTexture(doc, t, imgIdx, packed, 0, false)
	if err != nil {
		return nil, err
	}
	return finishDecodeGLTFTexture(imgIdx, key, prep, nil)
}

var imageFingerprintSeed = maphash.MakeSeed()

// normalizeGLTFImageMIME returns the canonical MIME type glTF 2.0 (or
// EXT_texture_webp) can carry, or "" for any other MIME type.
func normalizeGLTFImageMIME(mime string) string {
	base, _, _ := strings.Cut(mime, ";")
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "image/png":
		return "image/png"
	case "image/jpeg", "image/jpg":
		return "image/jpeg"
	case "image/webp":
		return "image/webp"
	default:
		return ""
	}
}

func mimeTypeForImageFormat(format string) string {
	switch strings.ToLower(format) {
	case "png":
		return "image/png"
	case "jpeg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	default:
		return ""
	}
}

// mimeTypeForImageBytes returns the canonical glTF image MIME type for raw bytes
// already validated by image.DecodeConfig, or "" for non-glTF image formats.
func mimeTypeForImageBytes(raw []byte) string {
	switch {
	case len(raw) >= 8 && raw[0] == 0x89 && raw[1] == 'P' && raw[2] == 'N' && raw[3] == 'G' && raw[4] == '\r' && raw[5] == '\n' && raw[6] == 0x1a && raw[7] == '\n':
		return "image/png"
	case len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff:
		return "image/jpeg"
	case len(raw) >= 12 && raw[0] == 'R' && raw[1] == 'I' && raw[2] == 'F' && raw[3] == 'F' && raw[8] == 'W' && raw[9] == 'E' && raw[10] == 'B' && raw[11] == 'P':
		return "image/webp"
	default:
		return ""
	}
}

func imageFormatForGLTFMIME(mime string) string {
	switch mime {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpeg"
	case "image/webp":
		return "webp"
	default:
		return ""
	}
}

// textureImageFingerprint hashes img's concrete type, bounds, and pixel memory
// without allocating for standard Go image types so ExportGLB can tell whether
// an imported Texture.Image was replaced or mutated in place.
func textureImageFingerprint(img image.Image) (uint64, bool) {
	if img == nil {
		return 0, false
	}
	var h maphash.Hash
	h.SetSeed(imageFingerprintSeed)
	var scratch [32]byte
	writeRect := func(tag byte, r image.Rectangle, s0, s1 int) {
		scratch[0] = tag
		binary.LittleEndian.PutUint32(scratch[1:5], uint32(r.Min.X))
		binary.LittleEndian.PutUint32(scratch[5:9], uint32(r.Min.Y))
		binary.LittleEndian.PutUint32(scratch[9:13], uint32(r.Max.X))
		binary.LittleEndian.PutUint32(scratch[13:17], uint32(r.Max.Y))
		binary.LittleEndian.PutUint32(scratch[17:21], uint32(s0))
		binary.LittleEndian.PutUint32(scratch[21:25], uint32(s1))
		_, _ = h.Write(scratch[:25])
	}
	switch m := img.(type) {
	case *image.NRGBA:
		writeRect(1, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.RGBA:
		writeRect(2, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.YCbCr:
		writeRect(3, m.Rect, m.YStride, m.CStride)
		_ = h.WriteByte(byte(m.SubsampleRatio))
		_, _ = h.Write(m.Y)
		_, _ = h.Write(m.Cb)
		_, _ = h.Write(m.Cr)
	case *image.NYCbCrA:
		writeRect(4, m.Rect, m.YStride, m.CStride)
		_ = h.WriteByte(byte(m.SubsampleRatio))
		binary.LittleEndian.PutUint32(scratch[:4], uint32(m.AStride))
		_, _ = h.Write(scratch[:4])
		_, _ = h.Write(m.Y)
		_, _ = h.Write(m.Cb)
		_, _ = h.Write(m.Cr)
		_, _ = h.Write(m.A)
	case *image.Gray:
		writeRect(5, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.Gray16:
		writeRect(6, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.NRGBA64:
		writeRect(7, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.RGBA64:
		writeRect(8, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.Alpha:
		writeRect(9, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.Alpha16:
		writeRect(10, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	case *image.Paletted:
		writeRect(11, m.Rect, m.Stride, len(m.Palette))
		for _, c := range m.Palette {
			r, g, b, a := c.RGBA()
			binary.LittleEndian.PutUint32(scratch[0:4], r)
			binary.LittleEndian.PutUint32(scratch[4:8], g)
			binary.LittleEndian.PutUint32(scratch[8:12], b)
			binary.LittleEndian.PutUint32(scratch[12:16], a)
			_, _ = h.Write(scratch[:16])
		}
		_, _ = h.Write(m.Pix)
	case *image.CMYK:
		writeRect(12, m.Rect, m.Stride, 0)
		_, _ = h.Write(m.Pix)
	default:
		pb, err := render3d.PixelBufferFromImageRGBA8(img)
		if err != nil {
			return 0, false
		}
		writeRect(255, image.Rect(0, 0, pb.Width, pb.Height), pb.Stride, 0)
		_, _ = h.Write(pb.Pixels)
	}
	return h.Sum64(), true
}

// gltfTextureImage returns the glTF texture ti of doc and its image index, or a negative index for a texture without an image.
func gltfTextureImage(doc *gltf.Document, ti int) (*gltf.Texture, int, error) {
	if ti < 0 || ti >= len(doc.Textures) {
		return nil, -1, fmt.Errorf("texture %d is out of range", ti)
	}
	t := &doc.Textures[ti]
	imgIdx := t.ImageIndex()
	if imgIdx < 0 {
		return t, -1, nil
	}
	if imgIdx >= len(doc.Images) {
		return nil, -1, fmt.Errorf("texture %d image %d is out of range", ti, imgIdx)
	}
	return t, imgIdx, nil
}

func isGLTFImageKTX2(img gltf.Image) bool {
	if strings.EqualFold(img.MimeType, "image/ktx2") {
		return true
	}
	uri := strings.ToLower(img.URI)
	if strings.HasPrefix(uri, "data:image/ktx2;") || strings.HasPrefix(uri, "data:image/ktx2,") {
		return true
	}
	if q := strings.IndexByte(uri, '?'); q >= 0 {
		uri = uri[:q]
	}
	return strings.HasSuffix(uri, ".ktx2")
}

// gltfTexture returns the decoded image or KTX2 container and sampler of the model's texture ti, or nil for a texture without an image.
func (g *gltfObject) gltfTexture(ti int, srgb bool) (*Texture, error) {
	if g.assets != nil {
		return g.assets.gltfTexture(g.modelPath, g.doc, ti, srgb, g.pixels)
	}
	t, imgIdx, err := gltfTextureImage(g.doc, ti)
	if err != nil || imgIdx < 0 {
		return nil, err
	}
	key := makeGLTFTextureKey(g.modelPath, g.doc, imgIdx, t.Sampler)
	if tex, ok := g.textures[key]; ok {
		return tex, nil
	}
	prep, err := prepareGLTFTexture(g.doc, t, imgIdx, false, 0, srgb)
	if err != nil {
		return nil, err
	}
	if existing, ok := g.texturesByDigest[prep.digestKey]; ok {
		if g.textures == nil {
			g.textures = make(map[textureKey]*Texture)
		}
		g.textures[key] = existing
		return existing, nil
	}
	tex, err := finishDecodeGLTFTexture(imgIdx, key, prep, nil)
	if err != nil {
		return nil, err
	}
	if g.textures == nil {
		g.textures = make(map[textureKey]*Texture)
	}
	g.textures[key] = tex
	if g.texturesByDigest == nil {
		g.texturesByDigest = make(map[gltfTextureDigestKey]*Texture)
	}
	g.texturesByDigest[prep.digestKey] = tex
	return tex, nil
}

// fileMaterial returns the material of the material file at path, loaded through the ModelResolver's sceneformat.MaterialResolver.
func (b *builder) fileMaterial(path string) (Material, uint32, materialKey, error) {
	if m, ok := b.fileMats[path]; ok {
		key := materialKey{file: path, index: -1, unlit: m.Unlit, shaderHash: customShaderKeyHash(&m), features: makeMaterialFeatureKey(&m), valid: true}
		return m, b.materialID(key), key, nil
	}
	mr, ok := b.models.(sceneformat.MaterialResolver)
	if !ok {
		return Material{}, 0, materialKey{}, &materialBuildError{err: fmt.Errorf("material %q requires a ModelResolver that is also a sceneformat.MaterialResolver", path)}
	}
	rm, err := mr.Material(path)
	if err != nil {
		return Material{}, 0, materialKey{}, &materialBuildError{err: fmt.Errorf("material %q: %w", path, err)}
	}
	m, err := b.materialFromFile(rm)
	if err != nil {
		return Material{}, 0, materialKey{}, &materialBuildError{err: fmt.Errorf("material %q: %w", path, err)}
	}
	if b.fileMats == nil {
		b.fileMats = make(map[string]Material)
	}
	b.fileMats[path] = m
	key := materialKey{file: path, index: -1, unlit: m.Unlit, shaderHash: customShaderKeyHash(&m), features: makeMaterialFeatureKey(&m), valid: true}
	return m, b.materialID(key), key, nil
}

// fileMaterialLocal returns an isolated per-object copy of the material file at path for ObjectDoc.LocalMaterial, with its own MaterialID and cloned CustomShader so editing its parameters does not affect other objects using the same file.
func (b *builder) fileMaterialLocal(path string) (Material, uint32, materialKey, error) {
	m, _, key, err := b.fileMaterial(path)
	if err != nil {
		return Material{}, 0, materialKey{}, err
	}
	if m.Shader != nil {
		m.Shader = m.Shader.Clone()
	}
	if m.ShaderGraph != nil {
		m.ShaderGraph = m.ShaderGraph.Clone()
	}
	b.nextLocalMat++
	key.local = b.nextLocalMat
	return m, b.materialID(key), key, nil
}

// MaterialFromFile converts a material file into a Material without its texture: the base color, emissive, backlight and outline CSS colors converted from sRGB to linear light, the emissive color times emissiveStrength, the base color's alpha times the opacity, the alpha mode from alpha.mode (when omitted, render3d.AlphaBlend when that alpha is below 1 and render3d.AlphaOpaque otherwise; opaque stays render3d.AlphaOpaque even below 1; cutout sets render3d.AlphaMask with alpha.cutoff defaulting to 0.5; hash sets AlphaHash on the opaque pipeline; blend sets render3d.AlphaBlend even at alpha 1; alpha.cutoff is ignored outside cutout), the metalness, roughness, clearcoat, clearcoat roughness, transmission, IOR, double-sidedness, rim, backlight and anisotropy as written, specular (its factor and its color, sRGB converted to linear light) and volume (its thickness, attenuation color, sRGB converted to linear light, and attenuation distance, +Inf when unset), the UV sets and transforms of textureUV, ormMapUV, normalMap and emissiveMap as SlotUVs, sheen (its color, sRGB converted to linear light, times its strength, and its roughness, defaulting to white, 1 and resource.DefaultSheenRoughness) subsurface (its amount, its color converted to linear light, defaulting to white, and its radius) and tintMask's colors (sRGB converted to linear light, white for a region without one) as TintMask.Colors (Build loads its texture), Unlit when unlit is true or shading is "unlit", Shading MaterialToon when shading is "toon" with toon.bands (0 becoming render3d.DefaultToonBands), toon.rim, toon.smoothness, toon.threshold, toon.shadowColor and toon.specular (sRGB converted to linear light), toon.shadowColorKeyOnly, toon.specularSize, toon.specularSmoothness, toon.specularStrands, toon.rimColor (sRGB converted to linear light, as CelRimColor), toon.rimThreshold, toon.rimSmoothness and toon.faceShadow's axes, node and smoothness (Build loads its texture and toon.ramp's) as Toon, cull ("back" clears DoubleSided, "front" sets CullFront and DoubleSided, "none" sets DoubleSided), depth.write ("auto", "on", "off") and depth.test (false sets NoDepthTest), uv.scale and uv.offset as the UVTransform, an unset scale being [1, 1], uv.triplanar as Triplanar, vertexColors as VertexColors, depthLayer as DepthLayer, outline.color, outline.width and outline.space as OutlineColor, OutlineWidth and OutlineScreen, and outline.widthVertexChannel and outline.widthMap.channel as OutlineWidthSource's channels. blend sets Blend and render3d.AlphaBlend whatever alpha.mode says (lighter is MaterialBlendAdd, multiply MaterialBlendMultiply and screen MaterialBlendScreen; every other 2D blend mode leaves MaterialBlendNormal). It leaves Shader nil: Build resolves a custom shader through ShaderResolver and compile-checks it.
func MaterialFromFile(rm *resource.Material) Material {
	r, g, bl, a := rm.Color().Components()
	m := Material{
		BaseColor:          math3d.Vec4{X: srgbToLinear(r), Y: srgbToLinear(g), Z: srgbToLinear(bl), W: float32(a) * rm.EffectiveOpacity()},
		Metallic:           rm.Metallic,
		Roughness:          rm.EffectiveRoughness(),
		Clearcoat:          rm.Clearcoat,
		ClearcoatRoughness: rm.ClearcoatRoughness,
		Transmission:       rm.Transmission,
		IOR:                rm.IOR,
		AlphaMode:          render3d.AlphaOpaque,
		AlphaCutoff:        0.5,
		DoubleSided:        rm.DoubleSided,
		Unlit:              rm.Unlit || rm.Shading == "unlit",
	}
	switch rm.Alpha.Mode {
	case "":
		if m.BaseColor.W < 1 {
			m.AlphaMode = render3d.AlphaBlend
		}
	case "opaque":
		m.AlphaMode = render3d.AlphaOpaque
	case "cutout":
		m.AlphaMode = render3d.AlphaMask
		if rm.Alpha.Cutoff != nil {
			c := *rm.Alpha.Cutoff
			if !math.IsNaN(float64(c)) {
				m.AlphaCutoff = min(max(c, 0), 1)
			}
		}
	case "hash":
		m.AlphaMode = render3d.AlphaOpaque
		m.AlphaHash = true
	case "blend":
		m.AlphaMode = render3d.AlphaBlend
	}
	switch rm.Blend {
	case "lighter":
		m.Blend, m.AlphaMode = MaterialBlendAdd, render3d.AlphaBlend
	case "multiply":
		m.Blend, m.AlphaMode = MaterialBlendMultiply, render3d.AlphaBlend
	case "screen":
		m.Blend, m.AlphaMode = MaterialBlendScreen, render3d.AlphaBlend
	}
	m.Triplanar = rm.UV.Triplanar
	m.VertexColors = rm.VertexColors
	m.NoFog = rm.NoFog
	m.NoToneMap = rm.NoToneMap
	m.FlatShading = rm.FlatShading
	m.Dithering = rm.Dithering
	m.DepthLayer = render3d.ClampDepthLayer(rm.DepthLayer)
	switch rm.Cull {
	case "back":
		m.DoubleSided = false
	case "front":
		m.CullFront, m.DoubleSided = true, true
	case "none":
		m.DoubleSided = true
	}
	switch rm.Depth.Write {
	case "on":
		m.DepthWrite = DepthWriteOn
	case "off":
		m.DepthWrite = DepthWriteOff
	}
	m.NoDepthTest = rm.Depth.Test != nil && !*rm.Depth.Test
	if rm.UV.Scale != [2]float32{} || rm.UV.Offset != [2]float32{} {
		m.UVTransform = render3d.UVTransform{Scale: rm.UV.Scale, Offset: rm.UV.Offset}.Normalized()
	}
	m.SlotUVs = materialFileSlotUVs(rm)
	if c, ok := rm.EmissiveColor(); ok {
		er, eg, eb, _ := c.Components()
		m.Emissive = math3d.Vec3{X: srgbToLinear(er), Y: srgbToLinear(eg), Z: srgbToLinear(eb)}.Scale(rm.EffectiveEmissiveStrength())
	}
	if rm.Outline != nil {
		oc := rm.Outline.EffectiveColor()
		or, og, ob, oa := oc.Components()
		m.OutlineColor = math3d.Vec4{X: srgbToLinear(or), Y: srgbToLinear(og), Z: srgbToLinear(ob), W: float32(oa)}
		m.OutlineWidth = rm.Outline.Width
		m.OutlineScreen = rm.Outline.EffectiveSpace() == "screen"
		m.OutlineWidthSource.VertexChannel = colorChannelFromName(rm.Outline.WidthVertexChannel)
		if rm.Outline.WidthMap.Texture != "" {
			m.OutlineWidthSource.TextureChannel = colorChannelFromName(rm.Outline.WidthMap.EffectiveChannel())
		}
	}
	if rm.Shading == "toon" {
		m.Shading = MaterialToon
		m.Toon = ToonShading{Bands: render3d.DefaultToonBands, Rim: rm.Toon.Rim, Smoothness: rm.Toon.Smoothness, ShadowColorKeyOnly: rm.Toon.ShadowColorKeyOnly, RampFullRange: rm.Toon.RampRange == "full", RimLightingMix: rm.Toon.RimLightingMix}
		if rm.Toon.Bands != 0 {
			m.Toon.Bands = int(rm.Toon.Bands)
		}
		if rm.Toon.Threshold != nil {
			t := *rm.Toon.Threshold
			m.Toon.Threshold = &t
		}
		if rm.Toon.ShadowColor != "" {
			if c, err := csscolor.Parse(rm.Toon.ShadowColor); err == nil {
				sr, sg, sb, _ := c.Components()
				m.Toon.ShadowColor = math3d.Vec3{X: srgbToLinear(sr), Y: srgbToLinear(sg), Z: srgbToLinear(sb)}
			}
		}
		if rm.Toon.Specular != "" {
			if c, err := csscolor.Parse(rm.Toon.Specular); err == nil {
				sr, sg, sb, _ := c.Components()
				m.Toon.Specular = math3d.Vec3{X: srgbToLinear(sr), Y: srgbToLinear(sg), Z: srgbToLinear(sb)}
			}
		}
		m.Toon.SpecularSize, m.Toon.SpecularSmoothness, m.Toon.SpecularStrands = rm.Toon.SpecularSize, rm.Toon.SpecularSmoothness, rm.Toon.SpecularStrands
		if rm.Toon.RimColor != "" {
			if c, err := csscolor.Parse(rm.Toon.RimColor); err == nil {
				cr, cg, cb, _ := c.Components()
				m.Toon.CelRimColor = math3d.Vec3{X: srgbToLinear(cr), Y: srgbToLinear(cg), Z: srgbToLinear(cb)}
			}
		}
		if v := rm.Toon.RimThreshold; v != nil {
			t := *v
			m.Toon.RimThreshold = &t
		}
		if v := rm.Toon.RimSmoothness; v != nil {
			s := *v
			m.Toon.RimSmoothness = &s
		}
		if f := rm.Toon.FaceShadow; f != nil {
			m.Toon.FaceShadow = ToonFaceShadow{Node: f.Node, Smoothness: f.Smoothness}
			if f.Forward != nil {
				m.Toon.FaceShadow.Forward = math3d.Vec3{X: f.Forward[0], Y: f.Forward[1], Z: f.Forward[2]}
			}
			if f.Right != nil {
				m.Toon.FaceShadow.Right = math3d.Vec3{X: f.Right[0], Y: f.Right[1], Z: f.Right[2]}
			}
		}
	}
	if rm.Rim != nil {
		m.Rim = render3d.RimFeature{Amount: rm.Rim.Amount, Tint: rm.Rim.Tint}
	}
	if rm.Backlight != nil {
		if c, ok := rm.Backlight.ParsedColor(); ok {
			br, bg, bb, _ := c.Components()
			s := rm.Backlight.EffectiveStrength()
			m.Backlight = render3d.BacklightFeature{
				Color: [3]float32{srgbToLinear(br) * s, srgbToLinear(bg) * s, srgbToLinear(bb) * s},
			}
		}
	}
	if rm.Anisotropy != nil {
		m.Anisotropy = render3d.AnisotropyFeature{Strength: rm.Anisotropy.Strength, Rotation: rm.Anisotropy.Rotation}
	}
	if rm.Specular != nil {
		sr, sg, sb, _ := rm.Specular.ParsedColor().Components()
		m.Specular = MaterialSpecular{Enabled: true, Factor: rm.Specular.EffectiveFactor(), Color: math3d.Vec3{X: srgbToLinear(sr), Y: srgbToLinear(sg), Z: srgbToLinear(sb)}}
	}
	if v := rm.Volume; v != nil {
		vr, vg, vb, _ := v.ParsedAttenuationColor().Components()
		m.Volume = MaterialVolume{ThicknessFactor: v.Thickness, AttenuationDistance: float32(math.Inf(1)), AttenuationColor: math3d.Vec3{X: srgbToLinear(vr), Y: srgbToLinear(vg), Z: srgbToLinear(vb)}}
		if v.AttenuationDistance != nil {
			m.Volume.AttenuationDistance = *v.AttenuationDistance
		}
	}
	if rm.Sheen != nil {
		sr, sg, sb, _ := rm.Sheen.ParsedColor().Components()
		s := rm.Sheen.EffectiveStrength()
		m.Sheen = render3d.SheenFeature{
			Color:     [3]float32{srgbToLinear(sr) * s, srgbToLinear(sg) * s, srgbToLinear(sb) * s},
			Roughness: rm.Sheen.EffectiveRoughness(),
		}
	}
	if rm.Subsurface != nil {
		sr, sg, sb, _ := rm.Subsurface.ParsedColor().Components()
		m.Subsurface = render3d.SubsurfaceFeature{
			Amount: rm.Subsurface.Amount,
			Color:  [3]float32{srgbToLinear(sr), srgbToLinear(sg), srgbToLinear(sb)},
			Radius: rm.Subsurface.Radius,
		}
	}
	if rm.Bevel != nil {
		m.Bevel = MaterialBevel{Radius: rm.Bevel.Radius, Samples: rm.Bevel.Samples}
	}
	if ao := rm.AmbientOcclusion; ao != nil {
		r, g, b, _ := ao.ParsedColor().Components()
		m.AmbientOcclusion = MaterialAmbientOcclusion{
			Radius:   ao.Radius,
			Strength: ao.EffectiveStrength(),
			Color:    math3d.Vec3{X: srgbToLinear(r), Y: srgbToLinear(g), Z: srgbToLinear(b)},
			Samples:  ao.Samples,
		}
	}
	if rm.TintMask != nil {
		for i, c := range rm.TintMask.ParsedColors() {
			tr, tg, tb, _ := c.Components()
			m.TintMask.Colors[i] = [3]float32{srgbToLinear(tr), srgbToLinear(tg), srgbToLinear(tb)}
		}
	}
	return m
}

// materialFileSlotUVs returns the UV sets and transforms rm gives its single maps, zero for a map that takes the material's uv.
func materialFileSlotUVs(rm *resource.Material) render3d.MaterialSlotUVs {
	slot := func(set int, u *resource.UVTransform) render3d.TextureUV {
		out := render3d.TextureUV{UVSet: uint8(set)}
		if u != nil {
			out.Transform = render3d.UVTransform{Scale: u.Scale, Offset: u.Offset, Rotation: u.Rotation}.Normalized()
		}
		return out
	}
	var s render3d.MaterialSlotUVs
	if u := rm.TextureUV; u != nil {
		s.BaseColor = slot(u.UVSet, &u.UVTransform)
	}
	if u := rm.ORMMapUV; u != nil {
		s.MetallicRoughness = slot(u.UVSet, &u.UVTransform)
		s.Occlusion = s.MetallicRoughness
	}
	if tm := rm.NormalMap; tm != nil {
		s.Normal = slot(tm.UVSet, tm.UV)
	}
	if tm := rm.EmissiveMap; tm != nil {
		s.Emissive = slot(tm.UVSet, tm.UV)
	}
	return s
}

// validateMaterialToon reports a toon.bands that is not 0 or an integer in [render3d.MinToonBands, render3d.MaxToonBands], which resource.Parse lets through, on a shading: toon material file.
func validateMaterialToon(rm *resource.Material) error {
	if rm.Shading != "toon" {
		return nil
	}
	b := float64(rm.Toon.Bands)
	if b != 0 && (math.IsNaN(b) || math.Trunc(b) != b || b < render3d.MinToonBands || b > render3d.MaxToonBands) {
		return fmt.Errorf("toon.bands %v must be 0 or an integer in [%d, %d]", rm.Toon.Bands, render3d.MinToonBands, render3d.MaxToonBands)
	}
	return nil
}

func materialSampler(rm *resource.Material) (opts render3d.SamplerOptions, mips, explicitFilter bool) {
	opts = render3d.SamplerLinearRepeat()
	mips = true
	if rm.Repeat != nil && !*rm.Repeat {
		opts.AddressU = gpu.AddressClampToEdge
		opts.AddressV = gpu.AddressClampToEdge
	}
	switch rm.Filter {
	case "nearest":
		opts.MinFilter, opts.MagFilter, opts.MipmapFilter = gpu.FilterNearest, gpu.FilterNearest, gpu.FilterNearest
		opts.MaxAnisotropy = 0
		mips = false
		explicitFilter = true
	case "linear":
		opts.MinFilter, opts.MagFilter = gpu.FilterLinear, gpu.FilterLinear
		opts.MipmapFilter = gpu.FilterNearest
		mips = false
		explicitFilter = true
	case "nearestMipmap":
		opts.MinFilter, opts.MagFilter, opts.MipmapFilter = gpu.FilterNearest, gpu.FilterNearest, gpu.FilterNearest
		opts.MaxAnisotropy = 0
		mips = true
		explicitFilter = true
	case "linearMipmap":
		opts.MinFilter, opts.MagFilter, opts.MipmapFilter = gpu.FilterLinear, gpu.FilterLinear, gpu.FilterLinear
		mips = true
		explicitFilter = true
	}
	return opts, mips, explicitFilter
}

// materialFromFile converts the material file rm, loading its textures through the ModelResolver's ImageResolver or KTX2Resolver and its custom shader through ShaderResolver when rm.Shader is set.
func (b *builder) materialFromFile(rm *resource.Material) (Material, error) {
	if rm == nil {
		return Material{}, errors.New("the MaterialResolver returned no material")
	}
	if err := validateMaterialToon(rm); err != nil {
		return Material{}, err
	}
	m := MaterialFromFile(rm)
	opts, mips, explicitFilter := materialSampler(rm)
	if rm.Shader != "" {
		if err := b.customShaderFromFile(rm, &m, opts, mips, explicitFilter); err != nil {
			return Material{}, err
		}
		return m, nil
	}
	if rm.ShaderGraph != "" {
		loadTex := func(texPath string, precision render3d.TexturePrecision) (*Texture, error) {
			return b.cachedFileTexture(fileTexKey{path: texPath, sampler: opts, mipmaps: mips, explicitFilter: explicitFilter, precision: precision})
		}
		if err := b.nodeShaderFromFile(rm, &m, loadTex); err != nil {
			return Material{}, err
		}
		return m, nil
	}
	if rm.Procedural != nil {
		if rm.Texture != "" {
			return Material{}, errors.New("procedural: cannot be combined with texture")
		}
		spec, err := proceduralKey(rm.Procedural)
		if err != nil {
			return Material{}, fmt.Errorf("procedural: %w", err)
		}
		key := fileTexKey{procedural: spec, sampler: opts, mipmaps: mips, explicitFilter: explicitFilter}
		tex, err := b.materialTexture(key, func() (*Texture, error) { return generateTexture(*rm.Procedural, key) })
		if err != nil {
			return Material{}, fmt.Errorf("procedural: %w", err)
		}
		m.BaseColorTexture = tex
	}
	if rm.Texture != "" {
		tex, err := b.fileTexture(rm.Texture, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("texture %q: %w", rm.Texture, err)
		}
		m.BaseColorTexture = tex
	}
	if rm.NormalMap != nil {
		tex, err := b.fileTexture(rm.NormalMap.Texture, mapSampler(opts, rm.NormalMap), mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("normalMap %q: %w", rm.NormalMap.Texture, err)
		}
		m.NormalTexture = tex
		m.NormalScale = 1
		if rm.NormalMap.Scale != nil {
			m.NormalScale = *rm.NormalMap.Scale
		}
	}
	if rm.HeightMap != nil {
		tex, err := b.fileTexture(rm.HeightMap.Texture, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("heightMap %q: %w", rm.HeightMap.Texture, err)
		}
		m.HeightTexture = tex
		minLayers, maxLayers := rm.HeightMap.EffectiveLayers()
		m.Height = render3d.HeightFeature{Scale: rm.HeightMap.EffectiveScale(), MinLayers: uint32(minLayers), MaxLayers: uint32(maxLayers)}
	}
	if rm.TintMask != nil {
		tex, err := b.fileTexture(rm.TintMask.Texture, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("tintMask %q: %w", rm.TintMask.Texture, err)
		}
		m.TintMaskTexture = tex
	}
	if d := rm.Displacement; d != nil {
		tex, err := b.fileTexture(d.Texture, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("displacement %q: %w", d.Texture, err)
		}
		m.DisplacementTexture = tex
		m.Displacement = render3d.DisplacementFeature{Scale: d.EffectiveScale(), Midlevel: d.EffectiveMidlevel(), Vector: d.Vector}
	}
	if rm.ORMMap != "" {
		tex, err := b.fileTexture(rm.ORMMap, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("ormMap %q: %w", rm.ORMMap, err)
		}
		m.MetallicRoughnessTexture = tex
		m.OcclusionTexture = tex
		m.OcclusionStrength = 1
	} else if rm.MetallicMap != "" || rm.RoughnessMap != "" {
		tex, err := b.cachedFileTexture(fileTexKey{path: rm.MetallicMap, roughness: rm.RoughnessMap, composite: true, sampler: opts, mipmaps: mips, explicitFilter: explicitFilter})
		if err != nil {
			return Material{}, err
		}
		m.MetallicRoughnessTexture = tex
	}
	if rm.RoughnessMap != "" {
		tex, err := b.fileTexture(rm.RoughnessMap, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("roughnessMap %q: %w", rm.RoughnessMap, err)
		}
		m.RoughnessTexture = tex
	}
	if rm.Outline != nil && rm.Outline.WidthMap.Texture != "" {
		tex, err := b.fileTexture(rm.Outline.WidthMap.Texture, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("outline.widthMap %q: %w", rm.Outline.WidthMap.Texture, err)
		}
		m.OutlineWidthSource.Texture = tex
	}
	if f := rm.Toon.FaceShadow; f != nil && m.Shading == MaterialToon {
		tex, err := b.fileTexture(f.Texture, opts, mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("toon.faceShadow %q: %w", f.Texture, err)
		}
		m.Toon.FaceShadow.Map = tex
	}
	if ramp := rm.Toon.Ramp; ramp != "" && m.Shading == MaterialToon {
		clamped := opts
		clamped.AddressU, clamped.AddressV = gpu.AddressClampToEdge, gpu.AddressClampToEdge
		tex, err := b.fileTexture(ramp, clamped, false, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("toon.ramp %q: %w", ramp, err)
		}
		m.Toon.Ramp = tex
	}
	for _, lm := range []struct {
		field string
		src   *resource.TextureMap
		dst   **Texture
	}{
		{"clearcoatMap", rm.ClearcoatMap, &m.ClearcoatTexture},
		{"clearcoatRoughnessMap", rm.ClearcoatRoughnessMap, &m.ClearcoatRoughnessTexture},
		{"clearcoatNormalMap", rm.ClearcoatNormalMap, &m.ClearcoatNormalTexture},
		{"transmissionMap", rm.TransmissionMap, &m.TransmissionTexture},
		{"anisotropy.map", anisotropyMap(rm.Anisotropy), &m.AnisotropyTexture},
		{"specular.map", specularMap(rm.Specular, false), &m.SpecularTexture},
		{"specular.colorMap", specularMap(rm.Specular, true), &m.SpecularColorTexture},
		{"volume.thicknessMap", thicknessMap(rm.Volume), &m.ThicknessTexture},
		{"sheen.colorMap", sheenMap(rm.Sheen, false), &m.SheenColorTexture},
		{"sheen.roughnessMap", sheenMap(rm.Sheen, true), &m.SheenRoughnessTexture},
	} {
		if lm.src == nil {
			continue
		}
		tex, err := b.fileTexture(lm.src.Texture, mapSampler(opts, lm.src), mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("%s %q: %w", lm.field, lm.src.Texture, err)
		}
		*lm.dst = tex
	}
	if rm.ClearcoatNormalMap != nil {
		m.ClearcoatNormalScale = 1
		if rm.ClearcoatNormalMap.Scale != nil {
			m.ClearcoatNormalScale = *rm.ClearcoatNormalMap.Scale
		}
	}
	if rm.EmissiveMap != nil {
		tex, err := b.fileTexture(rm.EmissiveMap.Texture, mapSampler(opts, rm.EmissiveMap), mips, explicitFilter)
		if err != nil {
			return Material{}, fmt.Errorf("emissiveMap %q: %w", rm.EmissiveMap.Texture, err)
		}
		m.EmissiveTexture = tex
		// A map given a strength glows white without an emissive color; MaterialFromFile already scaled a non-black color by emissiveStrength.
		if m.Emissive == (math3d.Vec3{}) && (rm.EmissiveMap.Strength != nil || rm.EmissiveStrength != nil) {
			m.Emissive = math3d.Vec3{X: 1, Y: 1, Z: 1}.Scale(rm.EffectiveEmissiveStrength())
		}
		if rm.EmissiveMap.Strength != nil {
			m.Emissive = m.Emissive.Scale(*rm.EmissiveMap.Strength)
		}
	}
	return m, nil
}

// mapSampler returns the material's sampler opts with the address modes of tm's repeat override, opts unchanged when tm leaves repeat unset.
func mapSampler(opts render3d.SamplerOptions, tm *resource.TextureMap) render3d.SamplerOptions {
	if tm == nil || tm.Repeat == nil {
		return opts
	}
	mode := gpu.AddressRepeat
	if !*tm.Repeat {
		mode = gpu.AddressClampToEdge
	}
	opts.AddressU, opts.AddressV = mode, mode
	return opts
}

// sheenMap returns the sheen block's roughness map when roughness is set, its color map otherwise, nil when s is nil.
func sheenMap(s *resource.SheenSettings, roughness bool) *resource.TextureMap {
	if s == nil {
		return nil
	}
	if roughness {
		return s.RoughnessMap
	}
	return s.ColorMap
}

// anisotropyMap returns a's direction and strength map, nil when a is nil.
func anisotropyMap(a *resource.AnisotropySettings) *resource.TextureMap {
	if a == nil {
		return nil
	}
	return a.Map
}

// specularMap returns the specular block's color map when color is set, its strength map otherwise, nil when s is nil.
func specularMap(s *resource.SpecularSettings, color bool) *resource.TextureMap {
	if s == nil {
		return nil
	}
	if color {
		return s.ColorMap
	}
	return s.Map
}

// thicknessMap returns v's thickness map, nil when v is nil.
func thicknessMap(v *resource.VolumeSettings) *resource.TextureMap {
	if v == nil {
		return nil
	}
	return v.ThicknessMap
}

func (b *builder) fileTexture(texPath string, baseOpts render3d.SamplerOptions, baseMips, explicitFilter bool) (*Texture, error) {
	return b.cachedFileTexture(fileTexKey{path: texPath, sampler: baseOpts, mipmaps: baseMips, explicitFilter: explicitFilter})
}

// cachedFileTexture returns the material file texture key, loading it once per Build, or once per Assets when the builder has one.
func (b *builder) cachedFileTexture(key fileTexKey) (*Texture, error) {
	if b.assets != nil && !key.composite && key.procedural == "" && key.path != "" && key.precision == render3d.TexturePrecision8 {
		key.maxDim = b.assets.resolveMaxTexDim("", key.path)
	}
	return b.materialTexture(key, func() (*Texture, error) { return loadFileTexture(b.models, key) })
}

// materialTexture returns the material file texture key, calling load for it once per Build, or once across the builds that share b.assets.
func (b *builder) materialTexture(key fileTexKey, load func() (*Texture, error)) (*Texture, error) {
	if b.assets != nil {
		return b.assets.fileTexture(key, load)
	}
	if tex, ok := b.fileTexts[key]; ok {
		return tex, nil
	}
	tex, err := load()
	if err != nil {
		return nil, err
	}
	if b.fileTexts == nil {
		b.fileTexts = make(map[fileTexKey]*Texture)
	}
	b.fileTexts[key] = tex
	return tex, nil
}

// proceduralKey returns p's canonical form, with its defaults filled in and its colors written as #rrggbbaa, so two specs that generate the same image share one key.
func proceduralKey(p *resource.ProceduralTexture) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	r := p.Resolved()
	colors := make([]string, len(r.Colors))
	for i, s := range r.Colors {
		c, err := csscolor.Parse(s)
		if err != nil {
			return "", err
		}
		colors[i] = fmt.Sprintf("#%08x", uint32(c))
	}
	return fmt.Sprintf("%s size=%d scale=%g seed=%d octaves=%d direction=%s colors=%s", r.Kind, r.Size, r.Scale, r.Seed, r.Octaves, r.Direction, strings.Join(colors, ",")), nil
}

// generateTexture generates the texture spec describes, with key's sampler setup.
func generateTexture(spec resource.ProceduralTexture, key fileTexKey) (*Texture, error) {
	img, err := proctex.Generate(spec)
	if err != nil {
		return nil, err
	}
	return &Texture{Name: "procedural " + spec.Kind, Image: img, Sampler: key.sampler, Mipmaps: key.mipmaps, key: textureKey{file: key, valid: true}}, nil
}

// loadFileTexture loads the material file texture key.path through models' ImageResolver or KTX2Resolver with key's sampler setup.
func loadFileTexture(models ModelResolver, key fileTexKey) (*Texture, error) {
	if key.composite {
		return composeMetallicRoughness(models, key)
	}
	texPath := key.path
	img, raw, enc, srcHash, hasSrcHash, err := loadFileTextureData(models, texPath, key.maxDim)
	if err != nil {
		return nil, err
	}
	cacheKey := textureKey{file: key, valid: true}
	if len(raw) > 0 {
		h, _, err := ktx2.DecodeHeader(raw)
		if err != nil {
			return nil, err
		}
		samp := key.sampler
		if !key.explicitFilter {
			if samp, err = render3d.KTX2Sampler(raw, samp); err != nil {
				return nil, err
			}
		} else if _, err := render3d.KTX2Sampler(raw, samp); err != nil {
			return nil, err
		}
		return &Texture{Name: texPath, KTX2: &KTX2Data{Bytes: raw}, Sampler: samp, Mipmaps: h.LevelCount > 1, key: cacheKey}, nil
	}
	texMaxDim := 0
	if key.maxDim > 0 && key.precision == render3d.TexturePrecision8 {
		if _, isFloat := img.(*render3d.FloatImage); !isFloat {
			texMaxDim = key.maxDim
		}
	}
	tex := &Texture{
		Name:               texPath,
		Image:              img,
		Encoded:            enc,
		Sampler:            key.sampler,
		Mipmaps:            key.mipmaps,
		Precision:          key.precision,
		MaxDimension:       texMaxDim,
		key:                cacheKey,
		sourceImageHash:    srcHash,
		hasSourceImageHash: hasSrcHash,
	}
	if enc != nil && !hasSrcHash {
		tex.sourceImageHash, tex.hasSourceImageHash = textureImageFingerprint(img)
	}
	return tex, nil
}

// loadFileTextureData reads the material file texture texPath through models: its decoded image (and optional encoded source bytes plus decode-time pixel fingerprint), or its encoded KTX2 bytes when it is a KTX2 container.
func loadFileTextureData(models ModelResolver, texPath string, maxDim int) (img image.Image, raw []byte, enc *EncodedImage, srcHash uint64, hasSrcHash bool, err error) {
	if tr, ok := models.(textureDataResolver); ok {
		return tr.loadTextureData(texPath, maxDim)
	}
	if strings.HasSuffix(strings.ToLower(texPath), ".ktx2") {
		kr, ok := models.(KTX2Resolver)
		if !ok {
			return nil, nil, nil, 0, false, fmt.Errorf("requires a ModelResolver that is also a KTX2Resolver")
		}
		raw, err = kr.KTX2(texPath)
		return nil, raw, nil, 0, false, err
	}
	ir, ok := models.(ImageResolver)
	if !ok {
		return nil, nil, nil, 0, false, fmt.Errorf("requires a ModelResolver that is also an ImageResolver")
	}
	img, err = ir.Image(texPath)
	return img, nil, nil, 0, false, err
}

// composeMetallicRoughness builds the linear glTF metallic-roughness image of a material file's metallicMap (key.path) and roughnessMap (key.roughness): roughness from the roughness image's red channel into green, metalness from the metallic image's red channel into blue, and 1 where a map is absent. Its errors are *sceneformat.FieldError values whose Path is the offending field of the material file.
func composeMetallicRoughness(models ModelResolver, key fileTexKey) (*Texture, error) {
	type source struct {
		field, path string
		img         image.Image
	}
	sources := []*source{{field: "metallicMap", path: key.path}, {field: "roughnessMap", path: key.roughness}}
	var size image.Point
	var sized *source
	for _, src := range sources {
		if src.path == "" {
			continue
		}
		img, raw, _, _, _, err := loadFileTextureData(models, src.path, -1)
		if err != nil {
			return nil, &sceneformat.FieldError{Path: []string{src.field}, Err: fmt.Errorf("%s %q: %w", src.field, src.path, err)}
		}
		if img == nil || len(raw) > 0 {
			return nil, &sceneformat.FieldError{Path: []string{src.field}, Err: fmt.Errorf("%s %q must be a PNG or JPEG image, because it is composed with the other map into one metallic-roughness texture; use ormMap for a KTX2 texture", src.field, src.path)}
		}
		src.img = img
		if sized == nil {
			size, sized = img.Bounds().Size(), src
		} else if got := img.Bounds().Size(); got != size {
			return nil, &sceneformat.FieldError{Path: []string{src.field}, Err: fmt.Errorf("%s %q is %dx%d but %s %q is %dx%d; give both maps the same size", src.field, src.path, got.X, got.Y, sized.field, sized.path, size.X, size.Y)}
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, size.X, size.Y))
	for i := range out.Pix {
		out.Pix[i] = 255
	}
	for i, src := range sources {
		if src.img == nil {
			continue
		}
		// Metalness goes to blue and roughness to green, as glTF's metallicRoughnessTexture has them.
		for p, v := range redChannel(src.img) {
			out.Pix[4*p+2-i] = v
		}
	}
	name := key.path + " + " + key.roughness
	return &Texture{Name: strings.Trim(name, " +"), Image: out, Sampler: key.sampler, Mipmaps: key.mipmaps, key: textureKey{file: key, valid: true}}, nil
}

// redChannel returns the red channel of img as non-premultiplied 8-bit values, row by row from its bounds' minimum point, as color.NRGBAModel converts its pixels. It reads the pixel memory of the image types PNG and JPEG decode to directly, because going through image.Image.At allocates per pixel and takes seconds on a 4K map.
func redChannel(img image.Image) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	red := make([]byte, w*h)
	switch m := img.(type) {
	case *image.Gray:
		for y := range h {
			o := m.PixOffset(b.Min.X, b.Min.Y+y)
			copy(red[y*w:(y+1)*w], m.Pix[o:o+w])
		}
	case *image.NRGBA:
		for y := range h {
			o := m.PixOffset(b.Min.X, b.Min.Y+y)
			for x := range w {
				red[y*w+x] = m.Pix[o+4*x]
			}
		}
	case *image.RGBA:
		for y := range h {
			o := m.PixOffset(b.Min.X, b.Min.Y+y)
			for x := range w {
				r, a := uint32(m.Pix[o+4*x]), uint32(m.Pix[o+4*x+3])
				switch a {
				case 255:
					red[y*w+x] = byte(r)
				case 0:
					red[y*w+x] = 0
				default:
					// The same un-premultiplication color.NRGBAModel does on the 16-bit values, clamped for non-canonical premultiplied pixels.
					red[y*w+x] = byte(min((r*0x101*0xffff/(a*0x101))>>8, 255))
				}
			}
		}
	case *image.YCbCr:
		for y := range h {
			for x := range w {
				r, _, _, _ := m.YCbCrAt(b.Min.X+x, b.Min.Y+y).RGBA()
				red[y*w+x] = byte(r >> 8)
			}
		}
	default:
		for y := range h {
			for x := range w {
				red[y*w+x] = color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA).R
			}
		}
	}
	return red
}

// srgbToLinear converts one sRGB channel from 0 to 1 into linear light.
func srgbToLinear(c float64) float32 {
	return render3d.SRGBToLinearChannel(float32(c))
}

// AppendDrawItems appends a render3d.DrawItem for every part of every drawable whose node is visible and enabled, in Drawables order, and returns the extended slice for render3d.Queue.Build. An item's ID holds the drawable's index in Drawables plus one in its high 32 bits and the part's index in its low 32 bits (DrawItemID), so no item's ID is 0, which render3d.Queue reads as no ID; its PipelineID is DrawPipeline of the part's material; its Transform is the node's world matrix and WorldBounds the part's bounds under it at the drawable's current morph weights, for a skinned part a conservative box around its morphed vertices at the joints' current pose (render3d.SkinnedBounds), so a posed character is not culled by its bind pose. A rigid part's coarser LOD level with its own material (PartLOD.Material) gets an item of its own right after the part's, with the part's ID, the level's MeshID, MaterialID and pipeline, and LODs hidden at every other level, which the part's item hides in turn, so ResolvedDraw.LODIndex and Part.LODMaterial name what a drawn item shows. A drawable with Instances has no items, since a render3d.DrawItem draws one copy; Renderer draws its parts instanced. When a part of a drawable is hidden at some level, every item of the drawable takes the box around all of its parts and such levels as WorldBounds, so they are culled together and switch level together. The drawables of a glTF node whose MSFT_lod alternates bring drawables of their own (Drawable.LODLevel) share one box in the same way, each item hidden at the levels its drawable does not draw; when the node's own drawable is skinned they stay at the finest level with it, and those of coarser levels have no items.
func (b *Built) AppendDrawItems(dst []render3d.DrawItem) []render3d.DrawItem {
	if b == nil {
		return dst
	}
	var skinMatBuf [render3d.MaxSkinJoints]math3d.Mat4
	for _, d := range b.Drawables {
		d.syncLODNodes()
	}
	var group *lodGroup
	var groupBounds math3d.AABB
	for di, d := range b.Drawables {
		if d.Instances != nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
			continue
		}
		grouped := d.lodGroup != nil && !d.lodGroup.skinned
		if !grouped && d.LODLevel() > 0 {
			continue
		}
		if grouped && d.lodGroup != group {
			group, groupBounds = d.lodGroup, b.lodGroupBounds(d.lodGroup, skinMatBuf[:0])
		}
		world, jointMats := d.drawPose(skinMatBuf[:0])
		partBounds := func(pi int) math3d.AABB { return d.partDrawBounds(pi, world, jointMats) }
		// The items of a drawable whose parts are hidden at some level share one box, around every part and every level drawn as an item of its own, so render3d.Queue culls them together and selects the same level for all of them.
		synced := lodSynced(d)
		var syncedBounds math3d.AABB
		if synced {
			syncedBounds = d.syncedDrawBounds(world, jointMats)
		}
		if grouped {
			synced, syncedBounds = true, groupBounds
		}
		for pi := range d.Parts {
			p := &d.Parts[pi]
			tris := uint32(len(p.Mesh.Indices) / 3)
			if len(p.Mesh.Indices) == 0 {
				tris = uint32(len(p.Mesh.Positions) / 3)
			}
			worldBounds := syncedBounds
			if !synced {
				worldBounds = partBounds(pi)
			}
			lods := p.lodLevels
			if !grouped && p.lodGate != nil {
				lods = nil
			}
			dst = append(dst, render3d.DrawItem{
				ID:                DrawItemID(di, pi),
				MeshID:            p.MeshID,
				MaterialID:        p.MaterialID,
				PipelineID:        DrawPipeline(p.Material),
				Blend:             drawBlendMode(p.Material),
				Shadow:            d.Shadow,
				NoReceiveShadow:   d.NoReceiveShadow || p.NoReceiveShadow || p.Material.NoReceiveShadow,
				Layer:             d.Node.Layer,
				LightMask:         d.LightMask,
				ShadowMask:        d.ShadowMask,
				RenderOrder:       nodeEffectiveRenderOrder(d.Node),
				ExtraCullMargin:   d.ExtraCullMargin,
				SkipOcclusion:     d.SkipOcclusion,
				Visibility:        d.VisibilityRange,
				VisibilityOrigins: visibilityOrigins(d.visObject, d.visParent),
				Transform:         world,
				WorldBounds:       worldBounds,
				Triangles:         tris,
				Vertices:          uint32(len(p.Mesh.Positions)),
				LODs:              lods,
			})
			p.ownLODItems(func(k, _ int, lv *PartLOD) {
				if lv.drawLevels == nil {
					return
				}
				world := world
				if ld := d.lodDrawable(k); ld != d {
					if !ld.Node.EffectiveVisible() || !ld.Node.EffectiveEnabled() {
						return
					}
					world = ld.Node.WorldMatrix()
				}
				mat, matID := lv.Material, lv.MaterialID
				if mat == nil {
					mat, matID = &p.Material, p.MaterialID
				}
				dst = append(dst, render3d.DrawItem{
					ID:                DrawItemID(di, pi),
					MeshID:            lv.MeshID,
					MaterialID:        matID,
					PipelineID:        DrawPipeline(*mat),
					Blend:             drawBlendMode(*mat),
					Shadow:            d.Shadow,
					NoReceiveShadow:   d.NoReceiveShadow || p.NoReceiveShadow || mat.NoReceiveShadow,
					Layer:             d.Node.Layer,
					LightMask:         d.LightMask,
					ShadowMask:        d.ShadowMask,
					ExtraCullMargin:   d.ExtraCullMargin,
					SkipOcclusion:     d.SkipOcclusion,
					Visibility:        d.VisibilityRange,
					VisibilityOrigins: visibilityOrigins(d.visObject, d.visParent),
					Transform:         world,
					WorldBounds:       worldBounds,
					Triangles:         lv.Triangles,
					Vertices:          lv.Vertices,
					LODs:              lv.drawLevels,
				})
			})
		}
	}
	return dst
}

// drawPose returns the model matrix AppendDrawItems places d with and, when d is skinned, its skin's joint matrices, appended to buf.
func (d *Drawable) drawPose(buf []math3d.Mat4) (math3d.Mat4, []math3d.Mat4) {
	switch {
	case d.Skin == nil:
		return d.Node.WorldMatrix(), nil
	case d.Skin.WorldSpace:
		return math3d.Mat4Identity(), d.Skin.JointMatrices(buf, nil)
	}
	return d.Node.WorldMatrix(), d.Skin.JointMatrices(buf, d.Node)
}

// partDrawBounds returns the world bounds AppendDrawItems gives part pi of d, posed by drawPose's world and joints.
func (d *Drawable) partDrawBounds(pi int, world math3d.Mat4, joints []math3d.Mat4) math3d.AABB {
	p := &d.Parts[pi]
	switch {
	case d.Skin != nil && d.Skin.WorldSpace:
		return d.Skin.PartWorldBounds(pi, joints)
	case d.Skin != nil && p.Skin != nil:
		return render3d.SkinnedBounds(d.drawnBounds(&p.Mesh, p.morph, &p.morphBounds), joints).Transform(world)
	default:
		return d.drawnBounds(&p.Mesh, p.morph, &p.morphBounds).Transform(world)
	}
}

// syncedDrawBounds returns the world box around every part of d and every level drawn as an item of its own, posed by drawPose's world and joints.
func (d *Drawable) syncedDrawBounds(world math3d.Mat4, joints []math3d.Mat4) math3d.AABB {
	bounds := math3d.AABBEmpty()
	for pi := range d.Parts {
		bounds = bounds.Union(d.partDrawBounds(pi, world, joints))
		d.Parts[pi].ownLODItems(func(k, _ int, lv *PartLOD) {
			if lv.drawLevels == nil {
				return
			}
			ld, at := d.lodDrawable(k), world
			if ld != d {
				if !ld.Node.EffectiveVisible() || !ld.Node.EffectiveEnabled() {
					return
				}
				at = ld.Node.WorldMatrix()
			}
			bounds = bounds.Union(ld.drawnBounds(&lv.Mesh, lv.morph, &lv.morphBounds).Transform(at))
		})
	}
	return bounds
}

// lodGroupBounds returns the world box around every visible drawable of group, using buf for joint matrices.
func (b *Built) lodGroupBounds(group *lodGroup, buf []math3d.Mat4) math3d.AABB {
	bounds := math3d.AABBEmpty()
	for _, d := range b.Drawables {
		if d.lodGroup == group && d.Node.EffectiveVisible() && d.Node.EffectiveEnabled() {
			world, joints := d.drawPose(buf)
			bounds = bounds.Union(d.syncedDrawBounds(world, joints))
		}
	}
	return bounds
}

// morphBoundsCache holds the bounds drawnBounds measured for a mesh: src and gen are the targets and the drawable's morphGen it measured them at, src nil before the first time. pos holds the blended vertices too once drawnPositions has asked for them, and stays nil in a part only its bounds are read of.
type morphBoundsCache struct {
	src    *render3d.MorphMesh
	gen    uint64
	bounds math3d.AABB
	pos    []math3d.Vec3
}

// drawnBounds returns the bounds of mesh, the geometry of a part of d or of one of its LOD levels, with its morph targets mm (nil for none) at d's weights and before any skin moves it, in the space mesh is in. It blends the vertices again only after the weights or the targets change, or refreshPartGeometry clears c.
func (d *Drawable) drawnBounds(mesh *render3d.Mesh, mm *render3d.MorphMesh, c *morphBoundsCache) math3d.AABB {
	// mesh holds the shape at the weights it was built at, so zero weights still need a blend when those are not zero.
	if mm == nil || !d.drivesTargets(mm) || !anyNonZero(d.morphWeights) && !anyNonZero(mm.Weights) {
		return mesh.Bounds()
	}
	if c.src != mm || c.gen != d.morphGen {
		pos, _ := evalMorphMeshCPU(partMorph(&Part{Mesh: *mesh, morph: mm}), d.morphWeights, c.pos, nil)
		if len(pos) != len(mesh.Positions) {
			return mesh.Bounds()
		}
		c.src, c.gen, c.bounds = mm, d.morphGen, render3d.Mesh{Positions: pos}.Bounds()
		if c.pos != nil {
			c.pos = pos
		}
	}
	return c.bounds
}

// drivesTargets reports whether d's weights move mm, the targets of a part of d or of one of its LOD levels. A coarser level with a target count of its own stays at the weights it was built at, while a part always takes the weights by index as far as both go: the parts an envelope skin merges from several glTF meshes can have different counts.
func (d *Drawable) drivesTargets(mm *render3d.MorphMesh) bool {
	if len(mm.Targets) == len(d.morphWeights) {
		return true
	}
	for i := range d.Parts {
		if d.Parts[i].morph == mm {
			return true
		}
	}
	return false
}

// drawnPositions returns the vertices of p, a part of d, with its morph targets at d's weights and before any skin moves them, in the space p.Mesh is in: p.Mesh.Positions itself when no target moves them. The result is read-only. It is kept in p.morphBounds, so the vertices are blended again only when drawnBounds would measure them again.
func (d *Drawable) drawnPositions(p *Part) []math3d.Vec3 {
	mm, c := p.morph, &p.morphBounds
	if mm == nil || !anyNonZero(d.morphWeights) && !anyNonZero(mm.Weights) {
		return p.Mesh.Positions
	}
	if c.src != mm || c.gen != d.morphGen || len(c.pos) != len(p.Mesh.Positions) {
		pos, _ := evalMorphMeshCPU(partMorph(p), d.morphWeights, c.pos, nil)
		if len(pos) != len(p.Mesh.Positions) {
			return p.Mesh.Positions
		}
		*c = morphBoundsCache{src: mm, gen: d.morphGen, bounds: render3d.Mesh{Positions: pos}.Bounds(), pos: pos}
	}
	return c.pos
}

// lodSynced reports whether the parts of d switch LOD level together because one of them is hidden at some level: a coarser level has fewer or more parts than d, or one of its levels draws with its own material as an item of its own (setPartLODLevels).
func lodSynced(d *Drawable) bool {
	for pi := range d.Parts {
		for _, lv := range d.Parts[pi].lodLevels {
			if lv.Hidden {
				return true
			}
		}
		for k := range d.Parts[pi].LODs {
			if len(d.Parts[pi].LODs[k].Extra) > 0 {
				return true
			}
		}
	}
	return false
}

// DrawItemID returns the render3d.DrawItem ID AppendDrawItems gives part pi of drawable di. It is never 0: the high 32 bits hold di+1, because render3d.Queue keeps no LOD, visibility-range or Queue.Visible history for ID 0.
func DrawItemID(di, pi int) uint64 { return uint64(di+1)<<32 | uint64(uint32(pi)) }

// splitDrawItemID returns the slot and part indices a DrawItemID-encoded ID names; slot is -1 for an ID whose high 32 bits are 0, which DrawItemID never makes.
func splitDrawItemID(id uint64) (slot, part int) {
	return int(id>>32) - 1, int(uint32(id))
}

// Part returns the drawable and part a render3d.DrawItem ID from AppendDrawItems names, and false when it names none.
func (b *Built) Part(id uint64) (*Drawable, *Part, bool) {
	if b == nil {
		return nil, nil, false
	}
	di, pi := splitDrawItemID(id)
	if di < 0 || di >= len(b.Drawables) || pi >= len(b.Drawables[di].Parts) {
		return nil, nil, false
	}
	d := b.Drawables[di]
	return d, &d.Parts[pi], true
}

// The DrawPipeline bits above the alpha, sidedness and unlit ones (0-7); bit 3 (8) is the renderer's mirroredPipeline, bit 7 (128) is normalMapPipelineBit, bit 8 (256) is coloredPipelineBit, bit 9 (512) is toonPipelineBit, and bit 10 (1024) is featurePipelineBit.
const (
	// cullFrontPipeline culls front faces instead of back ones (Material.CullFront).
	cullFrontPipeline = 16
	// depthWriteFlippedPipeline inverts the depth writes the alpha mode selects: off for an opaque, cutout or alpha-hashed part, on for a blended one (Material.DepthWrite).
	depthWriteFlippedPipeline = 32
	// noDepthTestPipeline draws without testing depth (Material.NoDepthTest).
	noDepthTestPipeline = 64
	// pipelineIDs is the number of pipeline IDs DrawPipeline and mirroredPipeline make together (bits 0-6).
	pipelineIDs = 128
	// litPipelineIDs is the compact lit-only pipeline space (omitting unlitPipeline, bit 2) for lightmap and normal-mapped pipelines.
	litPipelineIDs = pipelineIDs / 2
)

// drawBlendMode returns the render3d.BlendMode a part drawn with m uses in render3d.Queue: BlendAlphaBlend for blended surfaces, BlendAlphaMask for cutout and alpha-hashed surfaces (opaque, depth-writing pass sorted separately from solid opaque), and BlendOpaque for solid opaque surfaces.
func drawBlendMode(m Material) render3d.BlendMode {
	if m.ShadowCatcher || m.AlphaMode == render3d.AlphaBlend {
		return render3d.BlendAlphaBlend
	}
	if m.AlphaMode == render3d.AlphaMask || m.AlphaHash {
		return render3d.BlendAlphaMask
	}
	return render3d.BlendOpaque
}

// DrawPipeline returns the render3d.DrawItem PipelineID of a part drawn with m: 0-3 for a lit surface (0 single-sided opaque, cutout or alpha-hashed, 1 double-sided opaque, cutout or alpha-hashed, 2 single-sided blended, 3 double-sided blended) and 4-7 for an unlit surface (the same double-sided and blend combinations with bit 2 set), plus 16 when it culls front faces, 32 when its depth writes are the opposite of what its alpha mode selects (DepthWriteOff on an opaque, cutout or alpha-hashed surface, DepthWriteOn on a blended one) and 64 when it does not test depth. Renderer draws each with its own pipeline.
func DrawPipeline(m Material) uint32 {
	var id uint32
	if m.DoubleSided {
		id = 1
	}
	blend := m.ShadowCatcher || m.AlphaMode == render3d.AlphaBlend
	if blend {
		id += 2
	}
	if m.Unlit {
		id += 4
	}
	if m.CullFront {
		id |= cullFrontPipeline
	}
	if (m.DepthWrite == DepthWriteOff && !blend) || (m.DepthWrite == DepthWriteOn && blend) {
		id |= depthWriteFlippedPipeline
	}
	if m.NoDepthTest {
		id |= noDepthTestPipeline
	}
	return id
}

// pipelineState returns the face culling and the depth state of the pipeline of PipelineID id; the front-face winding of its mirroredPipeline bit is the caller's.
func pipelineState(id int, depthFormat gpu.TextureFormat) (gpu.CullMode, *gpu.DepthStencilState) {
	cull := gpu.CullBack
	if id&cullFrontPipeline != 0 {
		cull = gpu.CullFront
	} else if id&1 != 0 {
		cull = gpu.CullNone
	}
	depth := &gpu.DepthStencilState{Format: depthFormat, DepthWrite: (id&2 == 0) != (id&depthWriteFlippedPipeline != 0), DepthCompare: gpu.CompareLess}
	if id&noDepthTestPipeline != 0 {
		depth.DepthCompare = gpu.CompareAlways
	}
	return cull, depth
}
