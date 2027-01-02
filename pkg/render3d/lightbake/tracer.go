package lightbake

import (
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// Material describes the surface reflectance and emission of a static mesh. Bakes use its diffuse albedo, (1 - Metallic) times the base color, its emission and its alpha, since a lightmap stores the irradiance a diffuse surface receives; RenderCamera shades the whole metallic-roughness BSDF, with clearcoat, transmission, sheen and subsurface, as render3d.EvaluatePBR and render3d.ShadePoint do, and also reads the fields documented as RenderCamera only.
type Material struct {
	// BaseColor is the linear RGB base color multiplier.
	BaseColor math3d.Vec3
	// Metallic is the surface metalness in [0, 1]; diffuse albedo is (1 - Metallic) * BaseColor.
	Metallic float32
	// Roughness is the perceptual roughness in [0, 1].
	Roughness float32
	// Clearcoat and ClearcoatRoughness are the coat layer's intensity and perceptual roughness in [0, 1]; zero Clearcoat disables the coat.
	Clearcoat, ClearcoatRoughness float32
	// Transmission is the share of the non-metallic base that refracts through the surface instead of scattering diffusely, in [0, 1]. A transmissive mesh is the boundary of a solid: RenderCamera refracts into it and out through its back faces.
	Transmission float32
	// IOR is the dielectric index of refraction; 0 uses render3d.DefaultMaterialIOR (1.5).
	IOR float32
	// Dispersion splits the light the surface refracts into its colors, as KHR_materials_dispersion does: 20 divided by the material's Abbe number, so 0 turns it off and diamond has 0.36, flint glass 0.55 and rutile 2.04; it takes an IOR of at least 1. IOR is then the index at 587.6 nm. A path the surface refracts carries on at one random wavelength, bent by the index there and colored so that all wavelengths together stay white, and so does a caustic photon, which adds color noise that more samples and photons average out. Reflection off the outside and straight TransmissiveShadows rays, which do not bend, keep using IOR. RenderCamera only.
	Dispersion float32
	// Specular scales and tints the dielectric reflection IOR gives, as KHR_materials_specular does, and the diffuse and transmitted light keeps what the reflection no longer takes; the zero value leaves both as they are. SpecularTexture is an optional linear image whose alpha multiplies Specular.Factor, and SpecularColorTexture an optional sRGB image whose RGB multiplies Specular.Color, as glTF's specularTexture and specularColorTexture; they need Specular.Enabled. Metals ignore all three. RenderCamera only.
	Specular                              MaterialSpecular
	SpecularTexture, SpecularColorTexture image.Image
	// Iridescence lays a thin film over the base, as KHR_materials_iridescence does, whose interference colors the reflection by angle and thickness; what it reflects in its strongest channel is missing from the diffuse and transmitted light. A clearcoat lies over the film. IridescenceTexture is an optional linear image whose red multiplies Iridescence.Factor, and IridescenceThicknessTexture an optional linear image whose green picks the thickness from Iridescence.ThicknessMinimum at 0 to ThicknessMaximum at 1, as glTF's iridescenceTexture and iridescenceThicknessTexture. RenderCamera only.
	Iridescence                                     MaterialIridescence
	IridescenceTexture, IridescenceThicknessTexture image.Image
	// AttenuationDistance is the world-space distance over which light traveling inside a transmissive solid attenuates to AttenuationColor by Beer-Lambert absorption; 0 disables volume absorption. RenderCamera only.
	AttenuationDistance float32
	// AttenuationColor is the linear RGB transmittance reached at AttenuationDistance (channels in (0, 1]); a zero vector disables volume absorption. RenderCamera only.
	AttenuationColor math3d.Vec3
	// Sheen is the Charlie sheen layer render3d.EvaluatePBR adds over the base; a zero Color disables it. RenderCamera samples it with the diffuse lobe. RenderCamera only.
	Sheen render3d.SheenFeature
	// Anisotropy controls the camera tracer's directional GGX response. Missing mesh tangents use render3d.FallbackTangent.
	Anisotropy render3d.AnisotropyFeature
	tangent    math3d.Vec3
	// curvature is how far the shading normal turns per scene unit where RenderCamera shades a solid subsurface, which widens its wrap as render3d.SubsurfaceWrap says.
	curvature float32
	// Subsurface is the share of the diffuse light that scatters under the surface and comes back tinted, a zero Amount disabling it. RenderCamera traces it as a lobe of its own with the rasterizer's per-light weight: a thin surface (Radius 0) transmits it diffusely to its other side, and a solid one spreads it around the terminator by render3d.SubsurfaceWrap of Radius and the curvature the triangle's vertex normals describe, so light from just below the surface reaches it where shadow rays toward that light are not blocked, which the solid mesh itself usually blocks. When CameraRenderOptions.RandomWalkSubsurface is non-nil, closed solids (!DoubleSided) with a positive mean free path trace a volumetric random walk instead. RenderCamera only.
	Subsurface render3d.SubsurfaceFeature
	// SubsurfaceAnisotropy is the per-material Henyey-Greenstein phase function asymmetry parameter g in (-1, 1) used by random-walk subsurface scattering (0 defers to RandomWalkSubsurfaceOptions.Anisotropy; non-finite values read as 0 and magnitudes are clamped to 0.99). RenderCamera only.
	SubsurfaceAnisotropy float32
	// SubsurfaceRadius optionally overrides the per-channel world-space mean free path (RGB) for random-walk subsurface scattering; when all positive channels are zero, the mean free path is derived from Subsurface.Radius * Subsurface.Color (both scaled by ThicknessTexture when present). RenderCamera only.
	SubsurfaceRadius math3d.Vec3
	// BevelRadius rounds the shading normal within this world-space distance of the object's edges, as Cycles' Bevel node does, so sharp edges catch highlights as wide as the radius; geometry, silhouettes and shadows stay as they are, and 0 disables it. The normal becomes the average of the normals of the object's surfaces in reach, found by BevelSamples short probe rays per hit (0 uses DefaultBevelSamples, at most MaxBevelSamples): more samples narrow the spread of the averaged normal, which blurs the highlight a little when there are few. The parts of one StaticMesh.Object round into each other; a mesh without an object name, and each foliage instance of a terrain, rounds alone, and blended effect surfaces (lighter, multiply and screen) round apart from the others. Unlit surfaces ignore it. RenderCamera only.
	BevelRadius  float32
	BevelSamples int
	// AORadius and AOStrength darken or mask the base color where geometry is near, both off at 0: the base color mixes toward the linear RGB AOColor (the zero value darkens) by AOStrength, in [0, 1], times the share of cosine-weighted rays that hit something within the world-space AORadius, as Options.AORadius and Options.AOStrength darken a lightmap. AOSamples is the ray count per hit (0 uses DefaultMaterialAOSamples, at most MaxMaterialAOSamples), which changes only the noise. Unlit surfaces ignore it. RenderCamera only.
	AORadius, AOStrength float32
	AOSamples            int
	AOColor              math3d.Vec3
	// Emissive is the linear RGB emitted radiance of the surface.
	Emissive math3d.Vec3
	// BaseColorTexture is an optional sRGB albedo image.
	BaseColorTexture image.Image
	// DoubleSided allows rays to intersect both sides of triangles with this material. RenderCamera takes a double-sided transmissive mesh for thin walls with no inside, unless it is closed and so bounds a solid.
	DoubleSided bool
	// ThinWalled keeps a double-sided transmissive mesh thin walls even where it is closed. RenderCamera only.
	ThinWalled bool

	// MetallicRoughnessTexture is an optional linear image whose green channel multiplies Roughness and blue channel Metallic, as glTF's metallicRoughnessTexture. RenderCamera only.
	MetallicRoughnessTexture image.Image
	// NormalTexture is an optional tangent-space normal map, its X and Y scaled by NormalScale (0 ignores the map), applied with the mesh's Tangents; a mesh without a tangent per position draws unperturbed. RenderCamera only.
	NormalTexture image.Image
	NormalScale   float32
	// EmissiveTexture is an optional sRGB image multiplying Emissive.
	EmissiveTexture image.Image
	// OcclusionTexture is an optional linear ambient occlusion image, occlusion in red, blended in by OcclusionStrength from 0 (none) to 1. As the rasterizer applies it to ambient and image-based light only, RenderCamera applies it to light arriving along directions sampled from the surface (the sky and bounced light), not to lights and emissive surfaces it samples directly. RenderCamera only.
	OcclusionTexture  image.Image
	OcclusionStrength float32
	// AlphaMode is how the base color alpha, Alpha times the base color texture's alpha, is used: render3d.AlphaMask lets rays through where it is below AlphaCutoff, render3d.AlphaBlend with probability 1 - alpha (stochastic transparency), for camera, shadow and bounce rays alike. The zero value, render3d.AlphaOpaque, ignores Alpha.
	AlphaMode   render3d.AlphaMode
	Alpha       float32
	AlphaCutoff float32
	// UVTransform scales, turns and offsets the UVs before every texture lookup, as the rasterizer applies a material's uv block; the zero value is the identity.
	UVTransform render3d.UVTransform
	// UVSet is the UV set every texture is read from: 0 for the mesh's UVs, 1 for its UV2s, which a mesh without them replaces by its UVs.
	UVSet uint8
	// SlotUVs gives the base color, metallic-roughness, normal, occlusion, emissive and displacement textures a UV set and transform of their own, merged with UVSet and UVTransform as scenemodel.Material's are: a transform that changes nothing takes UVTransform, and set 0 takes UVSet. A normal map's Tangents belong to the UV set it is read from. Triplanar materials ignore it, and the other slots.
	SlotUVs render3d.MaterialSlotUVs
	// LobeUVs gives the transmission, sheen, subsurface, thickness, specular and iridescence textures a UV set and transform of their own, each used as it is; nil reads them all from UVSet through UVTransform.
	LobeUVs *scenemodel.MaterialLobeUVs
	// Samplers are how each texture is filtered and wrapped.
	Samplers TextureSamplers
	// Unlit shows the surface at BaseColor times its texture and vertex color, plus emission, whatever lights it: a ray that hits it ends there, it still blocks shadow rays, and it lights nothing, as the rasterizer draws an unlit material. RenderCamera only.
	Unlit bool
	// VertexColors multiplies BaseColor and the base color alpha by the mesh's LinearColors, interpolated at the hit, as the rasterizer does with glTF COLOR_0.
	VertexColors bool
	// TransmissionTexture is an optional linear image whose red channel multiplies Transmission, as glTF's transmissionTexture. RenderCamera only.
	TransmissionTexture image.Image
	// SheenColorTexture is an optional sRGB image whose RGB multiplies Sheen.Color, and SheenRoughnessTexture an optional linear image whose alpha multiplies Sheen.Roughness, as glTF's sheenColorTexture and sheenRoughnessTexture. RenderCamera only.
	SheenColorTexture, SheenRoughnessTexture image.Image
	// SubsurfaceTexture is an optional linear image whose alpha multiplies Subsurface.Amount, and SubsurfaceColorTexture an optional sRGB image whose RGB multiplies Subsurface.Color, as glTF's diffuseTransmissionTexture and diffuseTransmissionColorTexture. RenderCamera only.
	SubsurfaceTexture, SubsurfaceColorTexture image.Image
	// ThicknessTexture is an optional linear image whose green channel multiplies Subsurface.Radius, as KHR_materials_volume's thicknessTexture scales the thickness: a solid subsurface shades as a thin one where it is 0. RenderCamera only.
	ThicknessTexture image.Image
	// Blend is how a blended surface (AlphaMode render3d.AlphaBlend) mixes with what lies behind it, as the rasterizer draws a material's blend: scenemodel.MaterialBlendNormal (the zero value) by its alpha as above; MaterialBlendAdd adds the surface's color times its alpha, MaterialBlendMultiply multiplies what lies behind by its color, and MaterialBlendScreen lightens what lies behind by it. RenderCamera composites the three over what the ray reaches beyond the surface; like the rasterizer's blended parts they cast no shadow, and bakes see through them.
	Blend scenemodel.MaterialBlend
	// DisplacementTexture is an optional linear map RenderCamera moves the mesh's surface by, as Displacement says, after dicing the mesh finely (see CameraRenderOptions.Displacement), so silhouettes, shadows, reflections and shading normals follow the relief. It is read once per diced vertex at full precision, through its UVs or the triplanar projection. The other maps, a normal map included, apply on top of the displaced surface; decals and fur stay placed by the undisplaced mesh. A mesh without UVs needs Triplanar, and a vector map needs Tangents. RenderCamera only.
	DisplacementTexture image.Image
	// Displacement is how far, in mesh units, and which way DisplacementTexture moves the surface; a zero Scale disables it. RenderCamera only.
	Displacement render3d.DisplacementFeature
	// NoFog keeps the environment's fog off the surface, as a material's noFog does in the rasterizer (see CameraRenderOptions.Fog). RenderCamera only.
	NoFog bool
	// overlay marks a label or sprite: an unlit, double-sided quad that RenderCamera composites over what lies behind it by its alpha, as the rasterizer blends billboards, and that casts no shadow, as the rasterizer's shadow pass leaves billboards out.
	overlay bool
	// strand marks fur ribbons, whose normals are their strands' root normals: RenderCamera shades and lights them through that normal whichever side a ray reaches them from and whichever way it faces, never through the ribbon's own face, as the rasterizer draws fur without flipping or replacing the root normal.
	strand bool
	// unculled marks a single-sided material that IgnoreCulling made double-sided: rays hit and light both of its sides, but its mesh still bounds a solid.
	unculled bool
	// shadow is how the mesh takes part in shadows, as the rasterizer's ShadowMode says (RenderCamera only): render3d.ShadowOff casts none, and render3d.ShadowOnly is seen by shadow rays alone, as the rasterizer draws it into its shadow passes and not its main pass. Only fur sets it.
	shadow render3d.ShadowMode
	// Triplanar reads every texture by box projection along the mesh's own axes, blended by its normal, instead of at its UVs, with UVTransform as repeats per object-space meter and post-scale offset, as the rasterizer's triplanar materials do.
	Triplanar bool
	// ShaderGraph is an optional compiled CPU evaluator for a declarative render3d.ShaderGraph material (populated by RenderCamera from scenemodel.Material.ShaderGraph). When non-nil, RenderCamera evaluates the graph at each hit to produce albedo, metallic, roughness, clearcoat, AO, emissive, opacity, and optional world-space normal perturbation. RenderCamera only.
	ShaderGraph *render3d.ShaderGraphEvaluator
	// ShaderGraphTime is the timeline time in seconds passed to render3d.NodeTime when evaluating ShaderGraph.
	ShaderGraphTime float32
	// ObjectRandom is the deterministic per-object random value in [0, 1) passed to render3d.NodeObjectRandom when evaluating ShaderGraph.
	ObjectRandom float32
}

// TextureSamplers are the samplers RenderCamera reads a Material's textures with: bilinear or nearest by MagFilter, and repeat, clamp-to-edge or mirrored repeat by AddressU and AddressV, as the rasterizer's sampler for that texture filters and wraps it (mip selection is not modeled, since many samples per pixel already average a minified footprint). A nil entry samples bilinearly with repeat.
type TextureSamplers struct {
	BaseColor, MetallicRoughness, Normal, Emissive, Occlusion, Transmission *render3d.SamplerOptions
	SheenColor, SheenRoughness, Subsurface, SubsurfaceColor, Thickness      *render3d.SamplerOptions
	Specular, SpecularColor                                                 *render3d.SamplerOptions
	Iridescence, IridescenceThickness                                       *render3d.SamplerOptions
	Displacement                                                            *render3d.SamplerOptions
}

var (
	srgb8ToLinearOnce sync.Once
	srgb8ToLinearLUT  [256]float32
)

func ensureSRGB8LUT() {
	srgb8ToLinearOnce.Do(func() {
		for i := range 256 {
			srgb8ToLinearLUT[i] = render3d.SRGBToLinearChannel(float32(i) / 255.0)
		}
	})
}

// bounceAlbedo returns the diffuse albedo, (1 - Metallic) times the base color, with which a bake's bounce reflects light at hit: the base color read as RenderCamera reads it (its texture through the material's sampler and UV transform or triplanar projection, with straight alpha, times the vertex color).
func (rt *rayTracer) bounceAlbedo(hit *Hit) math3d.Vec3 {
	m := &rt.materials[hit.MatIdx]
	c := m.BaseColor
	if rt.mapsFor(hit.MatIdx) != nil {
		tri := &rt.tris[hit.TriIdx]
		tc := rt.hitTexCoord(hit, tri)
		c = rt.texturedBase(hit, tri, &tc)
	}
	kd := 1 - math3d.Clamp(m.Metallic, 0, 1)
	return math3d.Vec3{
		X: max(c.X*kd, 0),
		Y: max(c.Y*kd, 0),
		Z: max(c.Z*kd, 0),
	}
}

// LightKind selects the kind of static analytical light baked into lightmaps.
type LightKind uint8

const (
	LightDirectional LightKind = iota
	LightPoint
	LightSpot
	// LightArea is a one-sided rectangle or ellipse (Shape) centered on Position, emitting along Direction, with Width along Right and Height along Right x Direction, as [render3d.AreaLight]. Intensity is spread over the shape (radiance = Intensity / Shape.Area(Width, Height)), and the tracer samples a point on it with a shadow ray per sample, so its shadows are soft.
	LightArea
)

// StaticLight is a light marked `bake: static` evaluated during lightmap and probe baking.
type StaticLight struct {
	Kind           LightKind
	Position       math3d.Vec3
	Direction      math3d.Vec3 // direction light travels (normalized)
	Color          math3d.Vec3 // linear RGB
	Intensity      float32
	Range          float32 // 0 = unbounded inverse square
	InnerConeAngle float32 // radians (spot only)
	OuterConeAngle float32 // radians (spot only)
	// Up is an optional world-space up axis orienting a spot light's projector cookie around Direction (spot only), matching [render3d.SpotLight.Up]. Zero falls back to [render3d.SpotCookieViewProj]'s default (+Y, or +Z when |dir.Y| > 0.99).
	Up math3d.Vec3
	// Projector is an optional sRGB cookie image (spot and point only). A spot light projects it across its cone, matching [render3d.EvaluateSpotCookie]; a point light reads it as a single-image cubemap (6x1 or 1x6 strip, 4x3 or 3x4 cross) oriented by Rotation, matching [render3d.EvaluatePointCookie]. Nil leaves the light unprojected.
	Projector image.Image
	// Rotation is a point light's world-space orientation (unit quaternion; zero means identity) that orients its cubemap Projector, matching [render3d.PointLight.Rotation] (point only).
	Rotation math3d.Quat
	// Right is an area light's width axis; the tracer makes it orthogonal to Direction (area only).
	Right math3d.Vec3
	// Width and Height are an area light's full extents along Right and Right x Direction in world units (area only); a light with either at or below zero emits nothing.
	Width, Height float32
	// Shape is an area light's outline within Width by Height: the full rectangle, or the inscribed ellipse the tracer samples exactly (area only).
	Shape render3d.AreaShape
	// Angle is a directional light's angular diameter in radians, in [0, pi] (directional only). Above zero the tracer and RenderCamera aim each shadow ray at a direction drawn uniformly inside the cone of that diameter around -Direction, so shadows sharpen at contact and soften with distance from the occluder; 0 traces the single direction. Probes' direct term keeps the cone's axis.
	Angle float32
	// object is the ID of the scene object the light belongs to (RenderCamera only).
	object string
	// Radius makes a point or spot light a glowing sphere of this radius in world units (point and spot only; 0 is infinitesimal). Its radiance is Intensity / (pi * Radius^2), so an unoccluded surface receives what it would without a radius, while the tracer aims each shadow ray at a random part of the sphere, so shadows sharpen at contact and soften with distance from the occluder. Range, the spot cone and Projector are evaluated from the center. Reflected and refracted rays see the sphere, camera rays do not. Probes' direct term keeps the center.
	Radius float32
	// Spread is the full angle in radians, in [0, pi], of the cone around Direction that each point of an area light emits into (area only); 0 means pi, the whole half-space in front of the light. Radiance inside the cone does not change, so a narrower spread shrinks the lit area and lowers the total power.
	Spread float32
	// LightMask is the bitmask of render layers (StaticMesh.Layer) the light illuminates, and ShadowMask that of the layers that cast shadows from it; 0 means all layers. A surface outside LightMask gets no light from it directly, does not show the light's own shape and focuses no caustic from it, but still gets what other surfaces bounce, reflect or refract; a mesh outside ShadowMask is still lit and still bounces and refracts light. RenderCamera only: bakes light and shadow every layer.
	LightMask, ShadowMask uint32
	// SpecularCut is the share, within 0..1, of the light's specular reflections that surfaces leave out, as [render3d.PointLight.SpecularCut]: at 1 it lights diffuse, sheen and subsurface lobes alone, so it adds no highlight, and neither a mirror nor glass shows its shape. The light it casts on diffuse surfaces does not change, nor do caustics and volumes (RenderCamera only; a lightmap holds no highlights).
	SpecularCut float32
	// Portal makes an area light emit nothing and mark instead an opening the sky comes in through, on the side Direction points away from: from every surface in front of it, CameraRenderOptions.EnvironmentSampling then looks for the sky only through its portals (rectangular and elliptical area lights only; Intensity must be 0). The mark changes the noise of a render, not its light, so put one over each window; the sky through an opening without one still counts, by the directions sampled from surfaces. Shape, Width, Height and Right outline it.
	Portal bool
}

// Sky evaluates directional background sky radiance for rays that escape static scene geometry.
type Sky struct {
	// Enabled activates sky evaluation on escaped rays.
	Enabled bool
	// SolidColor is used when Gradient is false and Cubemap is nil.
	SolidColor math3d.Vec3
	// Gradient blends Zenith, Horizon, and Ground by direction Y.
	Gradient bool
	Zenith   math3d.Vec3
	Horizon  math3d.Vec3
	Ground   math3d.Vec3
	// GradientRotation, when non-nil, turns the gradient sky by this pure rotation: a ray direction d reads the gradient at GradientRotation^-1 * d, matching render3d.GradientSkyHDRCubemapRotated.
	GradientRotation *math3d.Mat4
	// Cubemap samples a linear HDR sky cubemap when non-nil.
	Cubemap *render3d.HDRCubemap
	// Intensity scales sky radiance (0 defaults to 1 when Enabled is true).
	Intensity float32
	// Lighting, when non-nil, replaces Intensity as the scale of the sky radiance that lights surfaces (escaped bounce and probe rays), while rays seen directly keep Intensity; 0 means the sky lights nothing and escaped rays return only Ambient. It lets a sky show in the background without lighting the scene, as the rasterizer does for skies whose image-based lighting is off. Nil lights with Intensity.
	Lighting *float32
	// Ambient is a uniform fallback ambient irradiance (linear RGB) added when no sky is active or scaled alongside sky.
	Ambient math3d.Vec3
}

// eval returns the radiance an escaped lighting ray gathers along dir: Ambient plus the sky scaled by Lighting, or by Intensity when Lighting is nil.
func (s *Sky) eval(dir math3d.Vec3) math3d.Vec3 {
	if s == nil {
		return math3d.Vec3Zero()
	}
	if !s.Enabled {
		return s.Ambient
	}
	if s.Lighting != nil {
		if *s.Lighting == 0 {
			return s.Ambient
		}
		return s.Ambient.Add(s.radiance(dir).Scale(*s.Lighting))
	}
	return s.Ambient.Add(s.background(dir))
}

// lightsSurfaces reports whether eval can return anything but black: an ambient term, or a sky that lights.
func (s *Sky) lightsSurfaces() bool {
	if s == nil {
		return false
	}
	if s.Ambient != (math3d.Vec3{}) {
		return true
	}
	return s.Enabled && (s.Lighting == nil || *s.Lighting != 0)
}

// background returns the sky radiance seen along dir without the Ambient term, which models irradiance rather than a visible background.
func (s *Sky) background(dir math3d.Vec3) math3d.Vec3 {
	if s == nil || !s.Enabled {
		return math3d.Vec3Zero()
	}
	scale := s.Intensity
	if scale == 0 {
		scale = 1
	}
	return s.radiance(dir).Scale(scale)
}

// radiance returns the unscaled sky color along dir.
func (s *Sky) radiance(dir math3d.Vec3) math3d.Vec3 {
	var skyCol math3d.Vec3
	switch {
	case s.Cubemap != nil:
		c := sampleHDRCubemapDir(s.Cubemap, dir)
		skyCol = math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
	case s.Gradient:
		if s.GradientRotation != nil {
			dir = s.GradientRotation.Transpose().TransformDir(dir)
		}
		y := math3d.Clamp(dir.Y, -1, 1)
		if y >= 0 {
			t := float32(math.Sqrt(float64(y)))
			skyCol = s.Horizon.Lerp(s.Zenith, t)
		} else {
			t := float32(math.Sqrt(float64(-y)))
			skyCol = s.Horizon.Lerp(s.Ground, t)
		}
	default:
		skyCol = s.SolidColor
	}
	return skyCol
}

func sampleHDRCubemapDir(cm *render3d.HDRCubemap, dir math3d.Vec3) [3]float32 {
	if cm == nil || cm.Size <= 0 {
		return [3]float32{}
	}
	face, u, v, ok := cubemapFace(dir)
	if !ok {
		return [3]float32{}
	}
	px := min(max(int(u*float32(cm.Size)), 0), cm.Size-1)
	py := min(max(int(v*float32(cm.Size)), 0), cm.Size-1)
	return cm.Faces[face][py*cm.Size+px]
}

// cubemapFace returns the cubemap face dir points through and where on it, u and v in [0, 1]; it reports false for a zero dir.
func cubemapFace(dir math3d.Vec3) (face int, u, v float32, ok bool) {
	ax := float32(math.Abs(float64(dir.X)))
	ay := float32(math.Abs(float64(dir.Y)))
	az := float32(math.Abs(float64(dir.Z)))
	var sc, tc, ma float32
	switch {
	case ax >= ay && ax >= az:
		ma = ax
		if dir.X >= 0 {
			face, sc, tc = 0, -dir.Z, -dir.Y
		} else {
			face, sc, tc = 1, dir.Z, -dir.Y
		}
	case ay >= ax && ay >= az:
		ma = ay
		if dir.Y >= 0 {
			face, sc, tc = 2, dir.X, dir.Z
		} else {
			face, sc, tc = 3, dir.X, -dir.Z
		}
	default:
		ma = az
		if dir.Z >= 0 {
			face, sc, tc = 4, dir.X, -dir.Y
		} else {
			face, sc, tc = 5, -dir.X, -dir.Y
		}
	}
	if ma < 1e-8 {
		return 0, 0, 0, false
	}
	return face, 0.5*(sc/ma) + 0.5, 0.5*(tc/ma) + 0.5, true
}

// StaticMesh is one static object part participating in lightmap baking.
type StaticMesh struct {
	Object   string
	Part     int
	Mesh     render3d.Mesh
	World    math3d.Mat4
	Material Material
	// Layer is the bitmask of render layers the mesh is on, matched against the lights' LightMask and ShadowMask; 0 means scene3d.LayerDefault. RenderCamera only.
	Layer uint32
	// LightMask optionally overrides Layer when matched against lights' LightMask; 0 falls back to Layer. RenderCamera only.
	LightMask uint32
	// ShadowMask optionally overrides Layer when matched against lights' ShadowMask; 0 falls back to Layer. RenderCamera only.
	ShadowMask uint32
	TexelScale float32
	// HasUV2 indicates Mesh.UV2s already holds authored non-overlapping UV2 coordinates (e.g. glTF TEXCOORD_1).
	HasUV2 bool
	// skinMirrored marks posed vertices that a skin's joints already mirror, which reverses their winding on top of whatever World does (RenderCamera only).
	skinMirrored bool
	// terrain shades the mesh with a terrain's splat-blended material in place of Material's colors and maps (RenderCamera only).
	terrain *terrainShading
	// instance tells apart the separate copies of a mesh that share one Object name, a terrain's foliage instances, so that bevels round each copy alone; 0 is the object itself.
	instance int
	// decals are the decals Renderer projects onto the mesh, in drawing order (RenderCamera only).
	decals []*cameraDecal
	// rays is how the object takes part in the image (RenderCamera only).
	rays scenemodel.RayFlags
	// material is one more than the scenemodel.Part.MaterialID the mesh is drawn with, or 0 for a material of its own (RenderCamera only).
	material int
	// source names what RenderCamera made the mesh from, to find it again in another pose.
	source meshSource
}

// Scene holds the static geometry, static lights, and sky baked by [Bake].
type Scene struct {
	Meshes []StaticMesh
	Lights []StaticLight
	Sky    Sky
	// furs are the furs RenderCamera traces as curves (see CameraRenderOptions.Hair).
	furs []strandCurves
	// volumes are the fog volumes and smoke domains RenderCamera traces light through (see CameraRenderOptions.Volumes).
	volumes []render3d.FogVolume
	// fog is the environment's fog when RenderCamera draws it (see CameraRenderOptions.Fog), nil otherwise.
	fog *render3d.Fog
	// lightSources are what Lights were made from, and decals all of its decals (RenderCamera only).
	lightSources []lightSource
	decals       []*cameraDecal
	// motion is how the scene moves while RenderCamera's shutter is open, nil when it stands still.
	motion *sceneMotion
}

// AtlasData holds the baked floating-point irradiance and optional L1 SH direction buffers for one atlas.
type AtlasData struct {
	Width  int
	Height int
	// Irradiance stores linear diffuse irradiance / pi (matching render3d.PBRLightmapWGSL) in row-major order.
	Irradiance []math3d.Vec3
	// Direction stores normalized dominant incoming light direction (XYZ in [-1, 1]) when Directional is enabled.
	Direction []math3d.Vec3
	// Directionality stores directional coherence in [0, 1] when Directional is enabled.
	Directionality []float32
	// Valid marks texels covered by static geometry (before dilation).
	Valid []bool
}

// BakedObject records the UV2 source and atlas placement produced for one [StaticMesh].
type BakedObject struct {
	Object       string
	Part         int
	AtlasIndex   int
	Scale        [2]float32
	Offset       [2]float32
	GeneratedUV2 []math3d.Vec2
	PerCorner    bool
	UsedTexCoord bool
	Charts       []UV2Chart
}

// LowLevelBakeResult is returned by [Bake] before encoding into sidecar/atlas files.
type LowLevelBakeResult struct {
	Atlases []AtlasData
	Objects []BakedObject
	BVH     *BVH
	Stats   Stats
}

type emissiveTri struct {
	triIdx int
	cdf    float32
	pdfA   float32
}

type texelSample struct {
	worldPos   math3d.Vec3
	normal     math3d.Vec3
	faceNormal math3d.Vec3
	bias       float32 // see rayBias
	lift       math3d.Vec3
	curved     bool // with lift, see terminator
	chartID    int32
	priority   uint8 // 0 = empty, 1 = conservative edge, 2 = exact center
}

// edge returns the terminator of the texel's point.
func (ts *texelSample) edge() terminator {
	return terminator{ng: ts.normal, lift: ts.lift, curved: ts.curved}
}

// Bake unwraps missing UV2s, packs all static meshes into lightmap atlas(es), builds a BVH over
// static geometry, and runs the deterministic multithreaded CPU path tracer, denoiser, and dilation.
func Bake(scene *Scene, opts Options) (*LowLevelBakeResult, error) {
	if scene == nil {
		return nil, fmt.Errorf("lightbake: nil scene")
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if err := validateLights(scene.Lights); err != nil {
		return nil, err
	}
	if opts.IgnoreCulling {
		scene = scene.ignoringCulling(false)
	}
	if len(scene.Meshes) == 0 {
		return &LowLevelBakeResult{Stats: Stats{Device: "cpu"}}, nil
	}

	// 1. Unwrap meshes lacking UV2 (or when ForceUnwrap is set) and compute object UV2 grid sizes.
	bakedObjs := make([]BakedObject, len(scene.Meshes))
	objSizes := make([][2]int, len(scene.Meshes))
	objUV2s := make([][]math3d.Vec2, len(scene.Meshes))
	objPerCorner := make([]bool, len(scene.Meshes))

	maxObjSize := max(minChartTexels, opts.Resolution-2*opts.Padding)
	for i := range scene.Meshes {
		sm := &scene.Meshes[i]
		if err := sm.Mesh.Validate(); err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d invalid mesh: %w", sm.Object, sm.Part, err)
		}
		world := sm.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		tScale := sm.TexelScale
		if !isFinite32(tScale) || tScale < 0 {
			return nil, fmt.Errorf("lightbake: object %q part %d texelScale %v must be finite and non-negative", sm.Object, sm.Part, tScale)
		}
		if tScale == 0 {
			tScale = 1
		}
		effTPU := opts.TexelsPerUnit * tScale
		if sm.HasUV2 && !opts.ForceUnwrap && len(sm.Mesh.UV2s) == len(sm.Mesh.Positions) {
			area := meshWorldArea(sm.Mesh, world)
			sideF := math.Ceil(math.Sqrt(float64(area)) * float64(effTPU))
			side := maxObjSize
			if !math.IsNaN(sideF) && !math.IsInf(sideF, 0) && sideF < float64(maxObjSize) {
				side = max(minChartTexels*2, int(sideF))
			}
			objSizes[i] = [2]int{side, side}
			objUV2s[i] = sm.Mesh.UV2s
			bakedObjs[i] = BakedObject{
				Object:       sm.Object,
				Part:         sm.Part,
				UsedTexCoord: true,
			}
			continue
		}
		unwrapped, err := UnwrapMesh(sm.Mesh, world, effTPU, opts.Padding, maxObjSize)
		if err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d: %w", sm.Object, sm.Part, err)
		}
		objSizes[i] = [2]int{unwrapped.Width, unwrapped.Height}
		objUV2s[i] = unwrapped.UV2
		objPerCorner[i] = unwrapped.PerCorner
		bakedObjs[i] = BakedObject{
			Object:       sm.Object,
			Part:         sm.Part,
			GeneratedUV2: unwrapped.UV2,
			PerCorner:    unwrapped.PerCorner,
			Charts:       unwrapped.Charts,
		}
	}

	// 2. Pack all objects into one or more Resolution x Resolution atlases.
	placements, numAtlases := packObjectsIntoAtlases(objSizes, opts.Resolution, opts.Padding)
	for i := range bakedObjs {
		bakedObjs[i].AtlasIndex = placements[i].AtlasIndex
		bakedObjs[i].Scale = placements[i].Scale
		bakedObjs[i].Offset = placements[i].Offset
	}

	// 3. Build world-space BVH triangles and emissive CDF.
	materials := make([]Material, len(scene.Meshes))
	var bvhTris []bvhTriangle
	type triAtlasInfo struct {
		atlasIdx int
		chartID  int32
		uv0, uv1 math3d.Vec2
		uv2      math3d.Vec2
	}
	var triAtlas []triAtlasInfo

	nextChartID := int32(1)
	surf := newSurfaceMaps(len(scene.Meshes))
	for i := range scene.Meshes {
		sm := &scene.Meshes[i]
		materials[i] = sm.Material
		world := sm.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		ma := surf.addMesh(i, sm, world)

		// Map triangle index -> chart ID for chart-isolated denoising.
		m := sm.Mesh
		triCount := len(m.Positions) / 3
		if len(m.Indices) > 0 {
			triCount = len(m.Indices) / 3
		}
		triChart := make([]int32, triCount)
		if len(bakedObjs[i].Charts) > 0 {
			for _, ch := range bakedObjs[i].Charts {
				cid := nextChartID
				nextChartID++
				for _, t := range ch.Triangles {
					if t >= 0 && t < triCount {
						triChart[t] = cid
					}
				}
			}
		} else {
			cid := nextChartID
			nextChartID++
			for t := range triCount {
				triChart[t] = cid
			}
		}

		uv2Data := objUV2s[i]
		perCorner := objPerCorner[i]
		pl := placements[i]
		mirrored := world.Mat3().Det() < 0
		forEachWorldTriangle(m, world, mirrored, func(t int, idx [3]uint32, tri bvhTriangle) {
			var luv [3]math3d.Vec2
			for k := range 3 {
				var raw math3d.Vec2
				if perCorner {
					// Per-corner UV2 follows the mesh's corner order, which a mirrored triangle swaps.
					c := k
					if mirrored && k > 0 {
						c = 3 - k
					}
					raw = uv2Data[t*3+c]
				} else if int(idx[k]) < len(uv2Data) {
					raw = uv2Data[idx[k]]
				}
				luv[k] = math3d.Vec2{
					X: raw.X*pl.Scale[0] + pl.Offset[0],
					Y: raw.Y*pl.Scale[1] + pl.Offset[1],
				}
			}
			tri.matIdx = i
			tri.doubleSided, tri.unculled = sm.Material.DoubleSided, sm.Material.unculled
			tri.alphaTested = ma.alphaTested()
			tri.effect = sm.Material.isEffect()
			tri.origIdx = len(bvhTris)
			surf.addTri(&ma, len(bvhTris), idx)
			bvhTris = append(bvhTris, tri)
			triAtlas = append(triAtlas, triAtlasInfo{
				atlasIdx: pl.AtlasIndex,
				chartID:  triChart[t],
				uv0:      luv[0],
				uv1:      luv[1],
				uv2:      luv[2],
			})
		})
	}

	bvh := buildBVH(bvhTris)
	surf.attach(bvh)
	bvh.seeThroughEffects = true
	emissives, totalEmissiveFlux := buildEmissiveTable(bvhTris, materials, false)

	// 4. Rasterize static triangles into per-atlas texel G-buffers.
	res := opts.Resolution
	gbufs := make([][]texelSample, numAtlases)
	for ai := range numAtlases {
		gbufs[ai] = make([]texelSample, res*res)
	}
	for ti := range bvhTris {
		t := &bvhTris[ti]
		info := triAtlas[ti]
		rasterizeTriangleTexels(gbufs[info.atlasIdx], res, res, t, info.uv0, info.uv1, info.uv2, info.chartID)
	}

	// 5. Path-trace every covered texel in parallel with deterministic per-texel RNG seeds.
	atlases := make([]AtlasData, numAtlases)
	totalCovered := 0

	rt := &rayTracer{
		bvh:               bvh,
		tris:              bvhTris,
		materials:         materials,
		maps:              bvh.maps,
		triData:           bvh.triData,
		lights:            scene.Lights,
		spotCookies:       buildSpotCookies(scene.Lights),
		sky:               &scene.Sky,
		emissives:         emissives,
		totalEmissiveFlux: totalEmissiveFlux,
		opts:              opts,
	}

	// Use GPU RayQuery compute baking when available and supported by the scene's materials;
	// if BLAS/TLAS scene setup fails or the scene has no visible GPU triangles, fall back cleanly to CPU.
	var rqSc *rqScene
	bakeDevice := "cpu"
	var fallbackReason string
	if opts.GPUDevice != nil || opts.Hardware != nil {
		if dev, wait, lastErr, ok := opts.rayQueryDevice(); !ok {
			fallbackReason = "device does not support RayQuery compute"
		} else if reason := rt.rayQueryFallbackReason(); reason != "" {
			fallbackReason = reason
		} else {
			sc, rqErr := buildRayQueryScene(dev, wait, lastErr, rt, false)
			if rqErr != nil {
				fallbackReason = fmt.Sprintf("rayquery scene build: %v", rqErr)
			} else if sc == nil {
				fallbackReason = "no visible GPU triangles"
			} else {
				rqSc = sc
				defer rqSc.Close()
				bakeDevice = "gpu-rayquery"
			}
		}
	}

	for ai := range numAtlases {
		gb := gbufs[ai]
		irr := make([]math3d.Vec3, res*res)
		valid := make([]bool, res*res)
		var dirBuf []math3d.Vec3
		var dirWeight []float32
		if opts.Directional {
			dirBuf = make([]math3d.Vec3, res*res)
			dirWeight = make([]float32, res*res)
		}

		if rqSc != nil {
			if err := rt.bakeAtlasRayQuery(rqSc, ai, gb, irr, dirBuf, dirWeight, valid); err != nil {
				return nil, err
			}
		} else {
			// Collect covered rows for balanced parallel work distribution.
			var wg sync.WaitGroup
			rowCh := make(chan int, res)
			for y := range res {
				rowCh <- y
			}
			close(rowCh)

			workers := min(opts.Workers, res)
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					for y := range rowCh {
						rowOff := y * res
						for x := range res {
							idx := rowOff + x
							ts := &gb[idx]
							if ts.priority == 0 {
								continue
							}
							valid[idx] = true
							rng := newTexelRNG(opts.Seed, uint64(ai), uint64(y), uint64(x))
							col, domDir, domCoh := rt.integrateTexel(ts, &rng)
							irr[idx] = col
							if opts.Directional {
								dirBuf[idx] = domDir
								dirWeight[idx] = domCoh
							}
						}
					}
				}()
			}
			wg.Wait()
		}

		for _, v := range valid {
			if v {
				totalCovered++
			}
		}

		// 6. Denoise (before dilation so chart edges are clean).
		switch opts.Denoise {
		case DenoiseATrous:
			irr = denoiseATrous(irr, gb, res, res, opts.DenoiseIterations)
		case DenoiseBilateral:
			irr = denoiseBilateral(irr, gb, res, res)
		}

		// 7. Dilate across chart boundaries to prevent dark seam bleeding under bilinear filtering.
		if opts.Dilation > 0 {
			dilateAtlas(irr, dirBuf, dirWeight, valid, res, res, opts.Dilation)
		}

		atlases[ai] = AtlasData{
			Width:          res,
			Height:         res,
			Irradiance:     irr,
			Direction:      dirBuf,
			Directionality: dirWeight,
			Valid:          valid,
		}
	}

	return &LowLevelBakeResult{
		Atlases: atlases,
		Objects: bakedObjs,
		BVH:     bvh,
		Stats: Stats{
			Atlases:         numAtlases,
			Objects:         len(bakedObjs),
			StaticTriangles: len(bvhTris),
			CoveredTexels:   totalCovered,
			Device:          bakeDevice,
			FallbackReason:  fallbackReason,
		},
	}, nil
}

// forEachWorldTriangle transforms every triangle of m by world and calls emit, in triangle order, with the mesh-local triangle index, its vertex indices and its world-space geometry; degenerate triangles are skipped. When mirrored is set, because world or the mesh's own pose reverses its winding, every triangle's second and third corners swap (idx included), so its face normal points out of the surface as the interpolated normals do and single-sided culling keeps the outside, as the rasterizer's clockwise front faces do. emit sets matIdx, doubleSided and origIdx.
func forEachWorldTriangle(m render3d.Mesh, world math3d.Mat4, mirrored bool, emit func(t int, idx [3]uint32, tri bvhTriangle)) {
	nm3, okNM := math3d.NormalMatrix(world)
	transformNormal := func(n math3d.Vec3) math3d.Vec3 {
		if !okNM {
			return n
		}
		out := math3d.Vec3{
			X: nm3[0]*n.X + nm3[3]*n.Y + nm3[6]*n.Z,
			Y: nm3[1]*n.X + nm3[4]*n.Y + nm3[7]*n.Z,
			Z: nm3[2]*n.X + nm3[5]*n.Y + nm3[8]*n.Z,
		}
		if l := out.Len(); l > 1e-8 {
			return out.Scale(1 / l)
		}
		return math3d.Vec3{Y: 1}
	}
	triCount := len(m.Positions) / 3
	if len(m.Indices) > 0 {
		triCount = len(m.Indices) / 3
	}
	hasNormals := len(m.Normals) == len(m.Positions)
	hasUV0 := len(m.UVs) == len(m.Positions)
	for t := range triCount {
		var idx [3]uint32
		if len(m.Indices) > 0 {
			idx[0], idx[1], idx[2] = m.Indices[t*3], m.Indices[t*3+1], m.Indices[t*3+2]
		} else {
			idx[0], idx[1], idx[2] = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
		}
		if mirrored {
			idx[1], idx[2] = idx[2], idx[1]
		}
		p0 := world.TransformPoint(m.Positions[idx[0]])
		p1 := world.TransformPoint(m.Positions[idx[1]])
		p2 := world.TransformPoint(m.Positions[idx[2]])
		e1 := p1.Sub(p0)
		e2 := p2.Sub(p0)
		cross := e1.Cross(e2)
		area2 := cross.Len()
		if degenerate(e1, e2, area2) {
			continue
		}
		fn := cross.Scale(1 / area2)
		var n0, n1, n2 math3d.Vec3
		if hasNormals {
			n0 = transformNormal(m.Normals[idx[0]])
			n1 = transformNormal(m.Normals[idx[1]])
			n2 = transformNormal(m.Normals[idx[2]])
		} else {
			n0, n1, n2 = fn, fn, fn
		}
		var uv0_0, uv0_1, uv0_2 math3d.Vec2
		if hasUV0 {
			uv0_0, uv0_1, uv0_2 = m.UVs[idx[0]], m.UVs[idx[1]], m.UVs[idx[2]]
		}
		emit(t, idx, bvhTriangle{
			v0:         p0,
			e1:         e1,
			e2:         e2,
			n0:         n0,
			n1:         n1,
			n2:         n2,
			uv0:        uv0_0,
			uv1:        uv0_1,
			uv2:        uv0_2,
			faceNormal: fn,
			centroid:   p0.Add(p1).Add(p2).Scale(1.0 / 3.0),
			bounds:     math3d.AABBEmpty().ExpandPoint(p0).ExpandPoint(p1).ExpandPoint(p2),
			area:       0.5 * area2,
			minDet:     leastDet(e1, e2),
		})
	}
}

func meshWorldArea(m render3d.Mesh, world math3d.Mat4) float32 {
	triCount := len(m.Positions) / 3
	if len(m.Indices) > 0 {
		triCount = len(m.Indices) / 3
	}
	var sum float32
	for t := range triCount {
		var i0, i1, i2 uint32
		if len(m.Indices) > 0 {
			i0, i1, i2 = m.Indices[t*3], m.Indices[t*3+1], m.Indices[t*3+2]
		} else {
			i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
		}
		p0 := world.TransformPoint(m.Positions[i0])
		p1 := world.TransformPoint(m.Positions[i1])
		p2 := world.TransformPoint(m.Positions[i2])
		sum += 0.5 * p1.Sub(p0).Cross(p2.Sub(p0)).Len()
	}
	return max(sum, 1e-4)
}

// buildEmissiveTable returns the flux-weighted CDF of tris' emissive triangles and their total flux, leaving out unlit materials when skipUnlit is set (RenderCamera: an unlit surface lights nothing).
func buildEmissiveTable(tris []bvhTriangle, mats []Material, skipUnlit bool) ([]emissiveTri, float32) {
	var list []emissiveTri
	var totalFlux float64
	for i := range tris {
		if skipUnlit && mats[tris[i].matIdx].Unlit {
			continue
		}
		if lit := scenemodel.RayDiffuse | scenemodel.RayGlossy; tris[i].hidden&lit == lit {
			// No surface that samples it reflects its light.
			continue
		}
		em := mats[tris[i].matIdx].Emissive
		lum := luminance(em)
		if !(lum > 1e-6) || math.IsInf(float64(lum), 0) || !(tris[i].area > 1e-8) || math.IsInf(float64(tris[i].area), 0) {
			continue
		}
		flux := float64(lum) * float64(tris[i].area)
		totalFlux += flux
		list = append(list, emissiveTri{triIdx: i, cdf: float32(totalFlux)})
	}
	if len(list) == 0 || totalFlux <= 0 {
		return nil, 0
	}
	invFlux := 1.0 / totalFlux
	for i := range list {
		list[i].cdf = float32(float64(list[i].cdf) * invFlux)
		lum := luminance(mats[tris[list[i].triIdx].matIdx].Emissive)
		list[i].pdfA = float32(float64(lum) * invFlux)
	}
	list[len(list)-1].cdf = 1
	return list, float32(totalFlux)
}

func luminance(c math3d.Vec3) float32 {
	return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z
}

// rasterizeTriangleTexels conservatively covers every texel whose center or cell overlaps triangle t in UV2 space.
func rasterizeTriangleTexels(gbuf []texelSample, w, h int, t *bvhTriangle, uv0, uv1, uv2 math3d.Vec2, chartID int32) {
	p0 := math3d.Vec2{X: uv0.X * float32(w), Y: uv0.Y * float32(h)}
	p1 := math3d.Vec2{X: uv1.X * float32(w), Y: uv1.Y * float32(h)}
	p2 := math3d.Vec2{X: uv2.X * float32(w), Y: uv2.Y * float32(h)}
	if !isFinite32(p0.X) || !isFinite32(p0.Y) || !isFinite32(p1.X) || !isFinite32(p1.Y) || !isFinite32(p2.X) || !isFinite32(p2.Y) {
		return
	}

	denom := signedArea2D(p0, p1, p2)
	if !isFinite32(denom) || !(math.Abs(float64(denom)) >= 1e-8) {
		return
	}
	invDenom := 1 / denom

	minX := max(0, int(math.Floor(float64(min(p0.X, min(p1.X, p2.X)))))-1)
	maxX := min(w-1, int(math.Ceil(float64(max(p0.X, max(p1.X, p2.X))))))
	minY := max(0, int(math.Floor(float64(min(p0.Y, min(p1.Y, p2.Y)))))-1)
	maxY := min(h-1, int(math.Ceil(float64(max(p0.Y, max(p1.Y, p2.Y))))))

	bary := func(pt math3d.Vec2) (float32, float32, float32) {
		b0 := signedArea2D(p1, p2, pt) * invDenom
		b1 := signedArea2D(p2, p0, pt) * invDenom
		b2 := 1 - b0 - b1
		return b0, b1, b2
	}

	writeTexel := func(x, y int, b0, b1, b2 float32, prio uint8) {
		idx := y*w + x
		if gbuf[idx].priority >= prio {
			return
		}
		v1 := t.v0.Add(t.e1)
		v2 := t.v0.Add(t.e2)
		wp := t.v0.Scale(b0).Add(v1.Scale(b1)).Add(v2.Scale(b2))
		n := t.n0.Scale(b0).Add(t.n1.Scale(b1)).Add(t.n2.Scale(b2))
		if nl := n.Len(); nl > 1e-8 {
			n = n.Scale(1 / nl)
		} else {
			n = t.faceNormal
		}
		edge := t.newTerminator(wp, n, t.faceNormal, b1, b2)
		gbuf[idx] = texelSample{
			worldPos:   wp,
			normal:     n,
			faceNormal: t.faceNormal,
			bias:       t.rayBias(0),
			lift:       edge.lift,
			curved:     edge.curved,
			chartID:    chartID,
			priority:   prio,
		}
	}

	for y := minY; y <= maxY; y++ {
		cy := float32(y) + 0.5
		for x := minX; x <= maxX; x++ {
			cx := float32(x) + 0.5
			b0, b1, b2 := bary(math3d.Vec2{X: cx, Y: cy})
			if b0 >= -1e-4 && b1 >= -1e-4 && b2 >= -1e-4 {
				// Clamp tiny negative epsilons to stay strictly on triangle.
				b0, b1, b2 = clampBary(b0, b1, b2)
				writeTexel(x, y, b0, b1, b2, 2)
				continue
			}
			// Conservative edge check: project center onto closest point of triangle in texel space.
			cp := closestPointOnTriangle2D(math3d.Vec2{X: cx, Y: cy}, p0, p1, p2)
			dx, dy := cp.X-cx, cp.Y-cy
			if dx*dx+dy*dy <= 0.5625 { // within 0.75 texel radius (covers cell corners & edges cleanly)
				cb0, cb1, cb2 := bary(cp)
				cb0, cb1, cb2 = clampBary(cb0, cb1, cb2)
				writeTexel(x, y, cb0, cb1, cb2, 1)
			}
		}
	}
}

func clampBary(b0, b1, b2 float32) (float32, float32, float32) {
	b0 = max(b0, 0)
	b1 = max(b1, 0)
	b2 = max(b2, 0)
	s := b0 + b1 + b2
	if s <= 1e-8 {
		return 1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0
	}
	inv := 1 / s
	return b0 * inv, b1 * inv, b2 * inv
}

func closestPointOnSegment2D(p, a, b math3d.Vec2) math3d.Vec2 {
	ab := b.Sub(a)
	d2 := ab.X*ab.X + ab.Y*ab.Y
	if d2 < 1e-10 {
		return a
	}
	t := ((p.X-a.X)*ab.X + (p.Y-a.Y)*ab.Y) / d2
	t = math3d.Clamp(t, 0, 1)
	return math3d.Vec2{X: a.X + ab.X*t, Y: a.Y + ab.Y*t}
}

func closestPointOnTriangle2D(p, a, b, c math3d.Vec2) math3d.Vec2 {
	q0 := closestPointOnSegment2D(p, a, b)
	q1 := closestPointOnSegment2D(p, b, c)
	q2 := closestPointOnSegment2D(p, c, a)
	d0 := (q0.X-p.X)*(q0.X-p.X) + (q0.Y-p.Y)*(q0.Y-p.Y)
	d1 := (q1.X-p.X)*(q1.X-p.X) + (q1.Y-p.Y)*(q1.Y-p.Y)
	d2 := (q2.X-p.X)*(q2.X-p.X) + (q2.Y-p.Y)*(q2.Y-p.Y)
	if d0 <= d1 && d0 <= d2 {
		return q0
	}
	if d1 <= d2 {
		return q1
	}
	return q2
}

// --- Deterministic SplitMix64 RNG ---

type texelRNG struct {
	state uint64
	// sobol replaces the numbers RenderCamera draws from a Sobol sequence instead; bakes leave it zero.
	sobol sobolState
}

func splitMix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func newTexelRNG(seed, a, b, c uint64) texelRNG {
	s := splitMix64(seed ^ 0x243f6a8885a308d3)
	s = splitMix64(s ^ (a * 0x9e3779b97f4a7c15))
	s = splitMix64(s ^ (b * 0xbf58476d1ce4e5b9))
	s = splitMix64(s ^ (c * 0x94d049bb133111eb))
	return texelRNG{state: s}
}

func (r *texelRNG) nextUint64() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *texelRNG) float32() float32 {
	// An open Sobol set replaces the top bits (see texelRNG.open). A branch or a call here would change how the compiler fuses the callers' arithmetic, and so the bits of every render and bake.
	z := r.nextUint64() ^ r.sobol.masks
	r.sobol.masks <<= sobolBits
	// 24 bits of mantissa in [0, 1).
	return float32(z>>40) * (1.0 / (1 << 24))
}

// --- Path Tracer ---

type rayTracer struct {
	bvh *BVH
	// unready is what is left to do before the host can trace, for a render the device may do alone; see readyHost.
	unready func()
	// device is where a ray-query device's part of the scene stays, nil for none that outlives the render.
	device            *rqKept
	tris              []bvhTriangle
	materials         []Material
	lights            []StaticLight
	spotCookies       []*spotCookie
	sky               *Sky
	emissives         []emissiveTri
	totalEmissiveFlux float32
	opts              Options
	// maps holds the per-material textures and alpha (nil entries, or a nil slice, for materials without any), and triData what its triangles' materials read per corner.
	maps    []*cameraMaps
	triData cameraTriData
	// hasTransmissive reports whether any material in the scene has positive Transmission (and is not Unlit).
	hasTransmissive bool
	// transmissiveShadows accumulates RGB transmittance through transmissive surfaces along direct-light shadow rays in RenderCamera.
	transmissiveShadows bool
	// fog is the fog between the camera and what it sees, nil without any.
	fog *cameraFog
	// causticMap holds the deterministic punctual-light caustic photon map when RenderCamera is called with CameraRenderOptions.Caustics.
	causticMap *causticMap
	// randomWalkSubsurface holds normalized random-walk SSS settings when enabled on CameraRenderOptions.
	randomWalkSubsurface *RandomWalkSubsurfaceOptions
	// hasRandomWalkSubsurface reports whether any mesh in the scene can run volumetric random-walk SSS.
	hasRandomWalkSubsurface bool
	// meshBounds stores per-mesh world-space AABBs when hasRandomWalkSubsurface is true, used to detect walks escaping open/non-closed meshes.
	meshBounds []math3d.AABB
	// pixelFilter draws RenderCamera's primary ray offsets, nil for the default one-pixel box.
	pixelFilter *pixelFilterSampler
	// paths holds RenderCamera's bounce limits, clamps, glossy filter and caustic toggles, nil when they are all at their defaults.
	paths *lightPaths
	// bevelGroups numbers the object each mesh belongs to for bevel probes, nil when no material has a bevel.
	bevelGroups []int
	// vis holds what RenderCamera's per-object ray flags change, nil when no object sets any.
	vis *visibility
	// passes holds the passes RenderCamera records, nil for none, and rec records them for the goroutine this copy of the tracer belongs to; see recording.
	passes *passFilm
	rec    *passPixel
	// scene is what RenderCamera renders, for the names of its objects; nil in a bake.
	scene *Scene
	// links holds RenderCamera's light and shadow linking, nil when no light's mask leaves out a mesh.
	links *lightLinks
	// specularCuts marks a light with a SpecularCut.
	specularCuts bool
	// picks marks lamps enough for a path to take one of them where it goes on from a rough surface (see lampPick).
	picks bool
	// lightTree accelerates many-light sampling in RenderCamera when local light count exceeds lightTreeThreshold; nil for small scenes.
	lightTree *lightTree
	// cameraPos and viewMatrix supply camera-space inputs to CPU ShaderGraph evaluation in RenderCamera.
	cameraPos     math3d.Vec3
	viewMatrix    math3d.Mat4
	hasViewMatrix bool
	// guide is what RenderCamera learned with PathGuiding, nil without it, and the state of the path this copy of the tracer traces; see recording.
	guide *pathGuide
	// media holds the volumes light is traced through, nil without any or when CameraRenderOptions.Volumes is nil.
	media *mediaSet
	// motion moves the scene to each camera path's moment in the shutter, nil when nothing moves.
	motion *tracerMotion
	// environment draws the directions RenderCamera's light sampling looks for the sky in, nil without CameraRenderOptions.EnvironmentSampling or when that has nothing to add.
	environment *environmentSampler
	// skies keeps the distribution environment draws from for the next view of a CameraScene, nil elsewhere.
	skies *skyDistributions
}

const (
	// maxRayBias and rayBiasScale are those of rayBias; rqCommonWGSL holds copies.
	maxRayBias       float32 = 1e-3
	rayBiasScale     float32 = 1.0 / (1 << 17)
	invPi            float32 = 1.0 / math.Pi
	maxSampleClamp   float32 = 32.0
	maxIndirectClamp float32 = 16.0
)

// rayBias returns how far off its surface a ray starts so as not to meet that surface again, for a point worked out from numbers up to size: the corners of its triangle, and the distance of the ray that found it. Rounding moves such a point by a few parts in 2^24 of size, and the bias is 128 of them, so it shrinks with the scene instead of opening gaps in a small one. rq_ray_bias is its WGSL copy.
func rayBias(size float32) float32 { return min(size*rayBiasScale, maxRayBias) }

// rayBias is rayBias for a point on t that a ray found at distance dist.
func (t *bvhTriangle) rayBias(dist float32) float32 {
	return rayBias(max(dist, maxAbs(t.v0), maxAbs(t.e1), maxAbs(t.e2)))
}

// closeBias holds bias to a tenth of maxRayBias. It is the distance at which a ray that leaves a surface starts to look, for surfaces the step along the normal does not clear: a strand of fur, whose normal is that of its root, and whatever stands against the edge of a face, in whose plane the texels at that edge lie. Photons and points on no surface use it too.
func closeBias(bias float32) float32 { return min(bias, 0.1*maxRayBias) }

// endBias returns how far short of something at distance dist a ray stops that started with the given bias: a thousandth of the way, so that a lamp mounted on a surface, or an emissive triangle, does not shadow itself at any angle.
func endBias(dist, bias float32) float32 { return max(bias, min(dist, 1)*maxRayBias) }

// shadowReach returns how far a shadow ray that started with the given bias looks toward a light at distance dist. It is never 0, which the wavefront shader reads as a camera ray.
func shadowReach(dist, bias float32) float32 { return max(dist-endBias(dist, bias), bias) }

// emitterReach is shadowReach for a point on emissive triangle t; there is nothing to look for when it is not positive.
func (t *bvhTriangle) emitterReach(dist, bias float32) float32 {
	return dist - 2*endBias(dist, max(bias, t.rayBias(dist)))
}

func (rt *rayTracer) integrateTexel(ts *texelSample, rng *texelRNG) (irr math3d.Vec3, domDir math3d.Vec3, coherence float32) {
	p := ts.worldPos
	n := ts.normal
	fn, bias := ts.faceNormal, ts.bias
	edge := ts.edge()
	samples := rt.opts.Samples
	bounces := rt.opts.Bounces

	// Deterministic direct analytical lights (exact, zero variance).
	directLight, dirSum, lumSum := rt.evalDirectLights(p, n, fn, bias, &edge)

	// Stratified 2D sampling for bounce-1 hemisphere rays: exact jittered grid when samples is a
	// perfect square, and unbiased Cranley-Patterson rotated R2 low-discrepancy sequence otherwise
	// so every sample count uniformly covers the full hemisphere with zero azimuthal bias.
	gridN := int(math.Round(math.Sqrt(float64(samples))))
	useSquareGrid := gridN > 0 && gridN*gridN == samples
	var invGrid float32
	var cpU1, cpU2 float64
	if useSquareGrid {
		invGrid = 1.0 / float32(gridN)
	} else {
		cpU1 = float64(rng.float32())
		cpU2 = float64(rng.float32())
	}
	const (
		r2Alpha1 = 0.7548776662466927 // 1 / g (plastic constant)
		r2Alpha2 = 0.5698402909980532 // 1 / g^2
	)

	var emissiveAccum math3d.Vec3
	var indirectAccum math3d.Vec3
	var indDirSum math3d.Vec3
	var indLumSum float32

	for s := range samples {
		// 1. Direct emissive surface NEE.
		if len(rt.emissives) > 0 {
			ec, eDir := rt.sampleDirectEmissive(p, n, fn, bias, &edge, rng)
			emissiveAccum = emissiveAccum.Add(ec)
			if rt.opts.Directional {
				el := luminance(ec)
				indDirSum = indDirSum.Add(eDir.Scale(el))
				indLumSum += el
			}
		}

		// 2. Area light NEE: one point on each rectangle per sample.
		ac, aDir, aLum := rt.sampleAreaLights(p, n, fn, bias, &edge, rng)
		emissiveAccum = emissiveAccum.Add(ac)
		indDirSum = indDirSum.Add(aDir)
		indLumSum += aLum

		if bounces == 0 {
			continue
		}

		// 3. Multi-bounce indirect path starting with cosine-weighted hemisphere ray.
		var u1, u2 float32
		if useSquareGrid {
			gx := s % gridN
			gy := s / gridN
			u1 = (float32(gx) + rng.float32()) * invGrid
			u2 = (float32(gy) + rng.float32()) * invGrid
		} else {
			f1 := cpU1 + float64(s+1)*r2Alpha1
			f2 := cpU2 + float64(s+1)*r2Alpha2
			u1 = float32(f1 - math.Floor(f1))
			u2 = float32(f2 - math.Floor(f2))
		}
		firstDir := sampleCosineHemisphere(n, u1, u2)
		if firstDir.Dot(fn) <= 0 && !edge.curved {
			firstDir = sampleCosineHemisphere(fn, u1, u2)
		}

		var pathRad math3d.Vec3
		if ray, ok := edge.leave(rt.bvh, p, n, fn, firstDir, bias); ok {
			pathRad = clampRadianceMax(rt.traceIndirectPath(ray, bounces, rng), maxIndirectClamp)
		}
		indirectAccum = indirectAccum.Add(pathRad)
		if rt.opts.Directional {
			pl := luminance(pathRad)
			indDirSum = indDirSum.Add(firstDir.Scale(pl))
			indLumSum += pl
		}
	}

	invS := 1.0 / float32(samples)
	directTotal := directLight.Add(emissiveAccum.Scale(invS))
	indirectTotal := indirectAccum.Scale(invS)

	// Optional extra AO modulation on indirect lighting.
	if rt.opts.AORadius > 0 && rt.opts.AOStrength > 0 {
		ao := rt.evalAO(p, n, fn, bias, rng)
		aoFactor := 1 - rt.opts.AOStrength*(1-ao)
		indirectTotal = indirectTotal.Scale(aoFactor)
	}

	irr = directTotal.Add(indirectTotal)
	if rt.opts.Directional {
		totalDir := dirSum.Add(indDirSum.Scale(invS))
		totalLum := lumSum + indLumSum*invS
		if totalLum > 1e-6 {
			dlen := totalDir.Len()
			if dlen > 1e-6 {
				domDir = totalDir.Scale(1 / dlen)
				coherence = math3d.Clamp(dlen/totalLum, 0, 1)
			} else {
				domDir = n
			}
		} else {
			domDir = n
		}
	}
	return irr, domDir, coherence
}

// traceIndirectPath returns the light that arrives along ray, which leaves a surface, over up to bounces surfaces.
func (rt *rayTracer) traceIndirectPath(ray Ray, bounces int, rng *texelRNG) math3d.Vec3 {
	var total math3d.Vec3
	throughput := math3d.Vec3One()

	for b := 1; b <= bounces; b++ {
		hit, ok := rt.bvh.Intersect(ray, ray.start, float32(math.Inf(1)))
		if !ok {
			skyRad := rt.sky.eval(ray.Dir)
			total = total.Add(mulVec3(throughput, skyRad))
			break
		}
		albedo := rt.bounceAlbedo(&hit)
		throughput = mulVec3(throughput, albedo)
		if throughput.X < 1e-4 && throughput.Y < 1e-4 && throughput.Z < 1e-4 {
			break
		}

		// Next-event estimation at hit point: direct static lights + direct emissive surfaces.
		edge := rt.terminatorAt(&hit, rt.triangle(hit.TriIdx), hit.Normal)
		dl, _, _ := rt.evalDirectLights(hit.Pos, hit.Normal, hit.FaceNormal, hit.bias, &edge)
		if len(rt.emissives) > 0 {
			ec, _ := rt.sampleDirectEmissive(hit.Pos, hit.Normal, hit.FaceNormal, hit.bias, &edge, rng)
			dl = dl.Add(ec)
		}
		ac, _, _ := rt.sampleAreaLights(hit.Pos, hit.Normal, hit.FaceNormal, hit.bias, &edge, rng)
		dl = dl.Add(ac)
		total = total.Add(mulVec3(throughput, dl))

		if b == bounces {
			break
		}
		nextDir := sampleCosineHemisphere(hit.Normal, rng.float32(), rng.float32())
		if nextDir.Dot(hit.FaceNormal) <= 0 && !edge.curved {
			nextDir = sampleCosineHemisphere(hit.FaceNormal, rng.float32(), rng.float32())
		}
		if ray, ok = edge.leave(rt.bvh, hit.Pos, hit.Normal, hit.FaceNormal, nextDir, hit.bias); !ok {
			break
		}
	}
	return total
}

func (rt *rayTracer) evalDirectLights(pos, n, fn math3d.Vec3, bias float32, edge *terminator) (rad math3d.Vec3, dirSum math3d.Vec3, lumSum float32) {
	if len(rt.lights) == 0 {
		return rad, dirSum, lumSum
	}
	for i := range rt.lights {
		toLight, atten, maxT, ok := punctualLight(&rt.lights[i], pos, bias)
		if !ok {
			continue
		}
		l := &rt.lights[i]
		ndotl := n.Dot(toLight)
		if ndotl <= 0 {
			continue
		}
		cookie, hasCookie := rt.evalSpotCookie(i, pos)
		if hasCookie && !(cookie.X > 0 || cookie.Y > 0 || cookie.Z > 0) {
			continue
		}
		if edge.blocked(rt.bvh, pos, n, fn, toLight, bias, maxT) {
			continue
		}
		// Divide by pi so baked lightmap matches render3d.PBRLightmapWGSL's (1-m)*baseColor*lightmap convention.
		c := l.Color.Scale(l.Intensity * atten * ndotl * invPi)
		if hasCookie {
			c = mulVec3(c, cookie)
		}
		rad = rad.Add(c)
		if rt.opts.Directional {
			cl := luminance(c)
			dirSum = dirSum.Add(toLight.Scale(cl))
			lumSum += cl
		}
	}
	return rad, dirSum, lumSum
}

// punctualLight returns the unit direction from pos toward a directional, point or spot light, its distance and cone attenuation, and the length of a shadow ray that leaves pos with the given bias; it reports false for an area light, a point or spot light with a Radius (see sampleExtentLight), a directional light with an Angle (see sampleSunLight), a light with no intensity, or a pos the light does not reach.
func punctualLight(l *StaticLight, pos math3d.Vec3, bias float32) (toLight math3d.Vec3, atten, maxT float32, ok bool) {
	if l.isSphere() || !(l.Intensity > 0) || !isFinite32(l.Intensity) || !isFiniteVec3(l.Color) {
		return toLight, 0, 0, false
	}
	atten = 1
	switch l.Kind {
	case LightDirectional:
		if l.Angle > 0 {
			// Sampled per path by sampleAreaLights.
			return toLight, 0, 0, false
		}
		toLight = l.Direction.Scale(-1)
		if lenL := toLight.Len(); lenL > 1e-8 && isFinite32(lenL) {
			toLight = toLight.Scale(1 / lenL)
		} else {
			return toLight, 0, 0, false
		}
		maxT = float32(math.Inf(1))
	case LightPoint:
		if !isFiniteVec3(l.Position) {
			return toLight, 0, 0, false
		}
		delta := l.Position.Sub(pos)
		distSq := delta.LenSq()
		if !(distSq > 1e-12) || !isFinite32(distSq) {
			return toLight, 0, 0, false
		}
		dist := float32(math.Sqrt(float64(distSq)))
		toLight = delta.Scale(1 / dist)
		r := l.Range
		if !isFinite32(r) || r < 0 {
			r = 0
		}
		atten = render3d.PointLightAttenuation(distSq, r)
		if !(atten > 0) {
			return toLight, 0, 0, false
		}
		maxT = shadowReach(dist, bias)
	case LightSpot:
		if !isFiniteVec3(l.Position) || !isFiniteVec3(l.Direction) {
			return toLight, 0, 0, false
		}
		delta := l.Position.Sub(pos)
		distSq := delta.LenSq()
		if !(distSq > 1e-12) || !isFinite32(distSq) {
			return toLight, 0, 0, false
		}
		dist := float32(math.Sqrt(float64(distSq)))
		toLight = delta.Scale(1 / dist)
		spotDir := l.Direction
		if sl := spotDir.Len(); sl > 1e-8 && isFinite32(sl) {
			spotDir = spotDir.Scale(1 / sl)
		} else {
			return toLight, 0, 0, false
		}
		r := l.Range
		if !isFinite32(r) || r < 0 {
			r = 0
		}
		atten = render3d.PointLightAttenuation(distSq, r) * spotConeAttenuation(l, spotDir, toLight)
		if !(atten > 0) {
			return toLight, 0, 0, false
		}
		maxT = shadowReach(dist, bias)
	default:
		// Area lights are sampled per path by sampleAreaLights.
		return toLight, 0, 0, false
	}
	return toLight, atten, maxT, true
}

// spotConeAttenuation evaluates render3d.SpotConeAttenuation from l's cone half-angles in radians, converting them via SpotLight.ConeScaleOffset.
func spotConeAttenuation(l *StaticLight, spotDir, toLight math3d.Vec3) float32 {
	if !isFinite32(l.OuterConeAngle) || !(l.OuterConeAngle > 0) {
		return 0
	}
	outer := min(l.OuterConeAngle, float32(math.Pi/2))
	inner := l.InnerConeAngle
	if !isFinite32(inner) || inner < 0 {
		inner = 0
	}
	if inner > outer {
		inner = outer
	}
	scale, offset := render3d.SpotLight{InnerConeAngle: inner, OuterConeAngle: outer}.ConeScaleOffset()
	return render3d.SpotConeAttenuation(spotDir, toLight, scale, offset)
}

// sampleAreaLights estimates the irradiance / pi that every LightArea light and every point and spot light with a Radius gives pos with normal n, from one randomly chosen point on each light's shape and a shadow ray to it, and that every directional light with an Angle gives it from one direction inside its cone, and returns it with the luminance-weighted direction sum and luminance sum Directional bakes use. It draws two random numbers per such light, and none when the scene has none, so renders without one keep their random sequence.
//
// With the point chosen at density 1 / area and the shape's radiance Intensity / area, the estimate is Color * Intensity * cos(surface) * cos(emitter) / d^2 / pi, the inverse-square law of a point light of the same intensity at that point, times the emitter's cosine; like the rasterizer's area light, the smooth Range window is evaluated at the shape's closest point.
func (rt *rayTracer) sampleAreaLights(pos, n, fn math3d.Vec3, bias float32, edge *terminator, rng *texelRNG) (rad, dirSum math3d.Vec3, lumSum float32) {
	for i := range rt.lights {
		l := &rt.lights[i]
		if l.Kind == LightDirectional && l.Angle > 0 {
			toLight, ok := sampleSunLight(l, rng)
			if !ok {
				continue
			}
			ndotl := n.Dot(toLight)
			if ndotl <= 0 {
				continue
			}
			if edge.blocked(rt.bvh, pos, n, fn, toLight, bias, float32(math.Inf(1))) {
				continue
			}
			c := l.Color.Scale(l.Intensity * ndotl * invPi)
			rad = rad.Add(c)
			if rt.opts.Directional {
				cl := luminance(c)
				dirSum = dirSum.Add(toLight.Scale(cl))
				lumSum += cl
			}
			continue
		}
		if l.isSphere() || l.narrowed() {
			// Kept out of this loop's body: compilers fuse its arithmetic, and more of it here changes the bits of every bake.
			c, toLight := rt.sampleShapedLight(i, pos, n, fn, bias, edge, rng)
			rad = rad.Add(c)
			cl := luminance(c)
			dirSum = dirSum.Add(toLight.Scale(cl))
			lumSum += cl
			continue
		}
		if l.Kind != LightArea {
			continue
		}
		as, ok := sampleAreaLight(l, pos, rng)
		if !ok {
			continue
		}
		cosSurf := n.Dot(as.toLight)
		if cosSurf <= 0 {
			continue
		}
		if edge.blocked(rt.bvh, pos, n, fn, as.toLight, bias, shadowReach(as.dist, bias)) {
			continue
		}
		c := l.Color.Scale(l.Intensity * as.window * cosSurf * as.cosEmit / max(as.distSq, 1e-4) * invPi)
		rad = rad.Add(c)
		if rt.opts.Directional {
			cl := luminance(c)
			dirSum = dirSum.Add(as.toLight.Scale(cl))
			lumSum += cl
		}
	}
	return rad, dirSum, lumSum
}

// sampleSunLight draws two random numbers and returns a unit direction toward directional light l chosen uniformly by solid angle inside the cone of diameter l.Angle around -l.Direction; it reports false when l emits nothing.
func sampleSunLight(l *StaticLight, rng *texelRNG) (math3d.Vec3, bool) {
	u1, u2 := rng.float32(), rng.float32()
	axis := l.Direction.Scale(-1)
	lenA := axis.Len()
	if l.Intensity <= 0 || lenA <= 1e-8 {
		return math3d.Vec3{}, false
	}
	axis = axis.Scale(1 / lenA)
	cosMax := math.Cos(0.5 * float64(min(l.Angle, math.Pi)))
	cosT := 1 - float64(u1)*(1-cosMax)
	sinT := math.Sqrt(max(1-cosT*cosT, 0))
	phi := 2 * math.Pi * float64(u2)
	t, b := orthonormalBasis(axis)
	d := t.Scale(float32(sinT * math.Cos(phi))).Add(b.Scale(float32(sinT * math.Sin(phi)))).Add(axis.Scale(float32(cosT)))
	if dl := d.Len(); dl > 1e-8 {
		return d.Scale(1 / dl), true
	}
	return axis, true
}

// areaSample is a point sampleExtentLight chose on a light of finite size, seen from a shaded position.
type areaSample struct {
	toLight      math3d.Vec3 // unit direction to the point
	dist, distSq float32
	cosEmit      float32     // cosine between the light's emitting direction and the direction from the point
	window       float32     // the light's Range window at its closest point, times the share of the light the point stands for
	area         float32     // the area the point was drawn from uniformly
	tint         math3d.Vec3 // a spot light's cookie at the shaded position, when tinted is set
	tinted       bool
}

// sampleAreaLight draws two random numbers and picks a uniform point on area light l as seen from pos; it reports false when l emits nothing toward pos or the point is behind its emitting face.
func sampleAreaLight(l *StaticLight, pos math3d.Vec3, rng *texelRNG) (areaSample, bool) {
	u := 2*rng.float32() - 1
	v := 2*rng.float32() - 1
	if l.Intensity <= 0 || !(l.Width > 0) || !(l.Height > 0) {
		return areaSample{}, false
	}
	dir, right := areaLightAxes(l.Direction, l.Right)
	up := right.Cross(dir)
	rel := pos.Sub(l.Position)
	// One-sided: only points in front of the emitting face are lit.
	if rel.Dot(dir) <= 0 {
		return areaSample{}, false
	}
	window := float32(1)
	if l.Range > 0 {
		cu, cv := l.areaClosest(rel.Dot(right), rel.Dot(up))
		closest := l.Position.Add(right.Scale(cu)).Add(up.Scale(cv))
		ratio := closest.Sub(pos).Len() / l.Range
		ratio2 := ratio * ratio
		w := math3d.Clamp(1-ratio2*ratio2, 0, 1)
		window = w * w
		if window <= 0 {
			return areaSample{}, false
		}
	}
	a, b := l.areaPoint(u, v)
	q := l.Position.Add(right.Scale(a)).Add(up.Scale(b))
	delta := q.Sub(pos)
	distSq := delta.LenSq()
	if distSq <= 1e-12 {
		return areaSample{}, false
	}
	dist := float32(math.Sqrt(float64(distSq)))
	toLight := delta.Scale(1 / dist)
	cosEmit := -dir.Dot(toLight)
	if cosEmit <= 0 {
		return areaSample{}, false
	}
	return areaSample{toLight: toLight, dist: dist, distSq: distSq, cosEmit: cosEmit, window: window}, true
}

// areaSize returns the emitting area of area light l.
func (l *StaticLight) areaSize() float32 { return l.Shape.Area(l.Width, l.Height) }

// areaPoint maps (u, v), uniform in [-1, 1]^2, to offsets along an area light's width and height axes uniform over its shape: a disk through Shirley and Chiu's concentric mapping, stretched to the ellipse.
func (l *StaticLight) areaPoint(u, v float32) (a, b float32) {
	halfW, halfH := 0.5*l.Width, 0.5*l.Height
	if l.Shape != render3d.AreaShapeDisk {
		return u * halfW, v * halfH
	}
	if u == 0 && v == 0 {
		return 0, 0
	}
	var r, phi float64
	if math.Abs(float64(u)) > math.Abs(float64(v)) {
		r, phi = float64(u), math.Pi/4*float64(v/u)
	} else {
		r, phi = float64(v), math.Pi/2-math.Pi/4*float64(u/v)
	}
	return float32(r*math.Cos(phi)) * halfW, float32(r*math.Sin(phi)) * halfH
}

// areaContains reports whether offsets (a, b) along an area light's width and height axes lie on its shape.
func (l *StaticLight) areaContains(a, b float32) bool {
	halfW, halfH := 0.5*l.Width, 0.5*l.Height
	if l.Shape != render3d.AreaShapeDisk {
		return float32(math.Abs(float64(a))) <= halfW && float32(math.Abs(float64(b))) <= halfH
	}
	x, y := a/halfW, b/halfH
	return x*x+y*y <= 1
}

// areaClosest returns the point of an area light's shape nearest offsets (a, b) in its plane, where the Range window is evaluated: clamped to the rectangle, or pulled toward the center onto an ellipse's edge, exact for a disk and close for an ellipse.
func (l *StaticLight) areaClosest(a, b float32) (float32, float32) {
	halfW, halfH := 0.5*l.Width, 0.5*l.Height
	if l.Shape != render3d.AreaShapeDisk {
		return math3d.Clamp(a, -halfW, halfW), math3d.Clamp(b, -halfH, halfH)
	}
	x, y := a/halfW, b/halfH
	if q := x*x + y*y; q > 1 {
		s := float32(1 / math.Sqrt(float64(q)))
		return a * s, b * s
	}
	return a, b
}

// areaLightAxes returns an area light's unit emitting direction and its unit width axis made orthogonal to it, falling back to a fixed perpendicular axis when right is zero or parallel to dir, as render3d's area lights do.
func areaLightAxes(dir, right math3d.Vec3) (unitDir, unitRight math3d.Vec3) {
	if dir.LenSq() <= 1e-12 {
		unitDir = math3d.Vec3{Y: -1}
	} else {
		unitDir = dir.Norm()
	}
	var perp math3d.Vec3
	if right.LenSq() > 1e-12 {
		r := right.Norm()
		perp = r.Sub(unitDir.Scale(r.Dot(unitDir)))
	}
	if perp.LenSq() <= 1e-12 {
		ref := math3d.Vec3{Y: 1}
		if math.Abs(float64(unitDir.Y)) > 0.9 {
			ref = math3d.Vec3{Z: -1}
		}
		perp = ref.Cross(unitDir)
	}
	return unitDir, perp.Norm()
}

// pickEmissive draws three random numbers and picks a point q on an emissive triangle, choosing the triangle in proportion to its emitted flux; b1 and b2 are q's barycentric weights of the triangle's second and third corners.
func (rt *rayTracer) pickEmissive(rng *texelRNG) (et emissiveTri, tri *bvhTriangle, q math3d.Vec3, b1, b2 float32) {
	u := rng.float32()
	// Binary search CDF.
	lo, hi := 0, len(rt.emissives)-1
	for lo < hi {
		mid := (lo + hi) >> 1
		if rt.emissives[mid].cdf < u {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	et = rt.emissives[lo]
	tri = rt.triangle(et.triIdx)
	if rt.motion != nil && tri.area > 0 {
		et.pdfA *= rt.motion.emitterScale(tri)
	}

	// Uniform point on emissive triangle.
	su0 := float32(math.Sqrt(float64(rng.float32())))
	b0 := 1 - su0
	b1 = rng.float32() * su0
	b2 = 1 - b0 - b1
	q = tri.v0.Add(tri.e1.Scale(b1)).Add(tri.e2.Scale(b2))
	return et, tri, q, b1, b2
}

func (rt *rayTracer) sampleDirectEmissive(pos, n, fn math3d.Vec3, bias float32, edge *terminator, rng *texelRNG) (math3d.Vec3, math3d.Vec3) {
	et, tri, q, b1, b2 := rt.pickEmissive(rng)

	delta := q.Sub(pos)
	distSq := delta.LenSq()
	if distSq < 1e-6 {
		return math3d.Vec3Zero(), math3d.Vec3Zero()
	}
	dist := float32(math.Sqrt(float64(distSq)))
	lDir := delta.Scale(1 / dist)

	cosSurf := n.Dot(lDir)
	if cosSurf <= 0 {
		return math3d.Vec3Zero(), math3d.Vec3Zero()
	}
	cosEmit := tri.faceNormal.Dot(lDir.Scale(-1))
	if tri.doubleSided {
		cosEmit = float32(math.Abs(float64(cosEmit)))
	}
	if cosEmit <= 0 {
		return math3d.Vec3Zero(), math3d.Vec3Zero()
	}

	if maxT := tri.emitterReach(dist, bias); maxT > closeBias(bias) && edge.blocked(rt.bvh, pos, n, fn, lDir, bias, maxT) {
		return math3d.Vec3Zero(), math3d.Vec3Zero()
	}

	geom := (cosSurf * cosEmit) / max(distSq, 1e-4)
	weight := geom * invPi / max(et.pdfA, 1e-12)
	return clampRadiance(rt.emissionOn(tri, b1, b2).Scale(weight)), lDir
}

func (rt *rayTracer) evalAO(pos, n, fn math3d.Vec3, bias float32, rng *texelRNG) float32 {
	count := rt.opts.AOSamples
	if count <= 0 {
		return 1
	}
	origin := pos.Add(fn.Scale(bias))
	unoccluded := 0
	for range count {
		d := sampleCosineHemisphere(n, rng.float32(), rng.float32())
		if d.Dot(fn) <= 0 {
			d = sampleCosineHemisphere(fn, rng.float32(), rng.float32())
		}
		if !rt.bvh.Occluded(Ray{Origin: origin, Dir: d}, closeBias(bias), rt.opts.AORadius) {
			unoccluded++
		}
	}
	return float32(unoccluded) / float32(count)
}

func sampleCosineHemisphere(n math3d.Vec3, u1, u2 float32) math3d.Vec3 {
	r := float32(math.Sqrt(float64(max(u1, 0))))
	phi := 2 * math.Pi * float64(u2)
	lx := r * float32(math.Cos(phi))
	ly := r * float32(math.Sin(phi))
	lz := float32(math.Sqrt(float64(max(1-u1, 0))))
	t, b := orthonormalBasis(n)
	d := t.Scale(lx).Add(b.Scale(ly)).Add(n.Scale(lz))
	if l := d.Len(); l > 1e-8 {
		return d.Scale(1 / l)
	}
	return n
}

func mulVec3(a, b math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: a.X * b.X, Y: a.Y * b.Y, Z: a.Z * b.Z}
}

func clampRadiance(c math3d.Vec3) math3d.Vec3 {
	return clampRadianceMax(c, maxSampleClamp)
}

func clampRadianceMax(c math3d.Vec3, limit float32) math3d.Vec3 {
	return math3d.Vec3{
		X: min(max(c.X, 0), limit),
		Y: min(max(c.Y, 0), limit),
		Z: min(max(c.Z, 0), limit),
	}
}
