package lightbake

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// MaxCameraImageSize is the largest width or height RenderCamera accepts.
	MaxCameraImageSize = 16384
	// MaxCameraSamples is the largest samples-per-pixel count RenderCamera accepts.
	MaxCameraSamples = 1 << 16
	// MaxCameraBounces is the largest indirect bounce count RenderCamera accepts.
	MaxCameraBounces = 64

	cameraTileSize = 16
)

// CameraRenderOptions configures [RenderCamera] and [RenderCameraImage].
type CameraRenderOptions struct {
	// Width and Height are the output size in pixels; both are required and at most MaxCameraImageSize.
	Width, Height int
	// Samples is the number of jittered primary rays per pixel (default 64, at most MaxCameraSamples).
	Samples int
	// Bounces is the number of directions sampled after the first hit (default 3, at most MaxCameraBounces); seeing through a glass sphere takes two. Set DirectOnly to trace no indirect light.
	Bounces int
	// DirectOnly skips interreflection: each hit is lit by lights, emissive surfaces and the environment (its ambient term and image-based lighting), the environment through one direction sampled from the surface that counts only if it escapes the scene.
	DirectOnly bool
	// DiffuseBounces, GlossyBounces and TransmissionBounces cap the directions of each type within Bounces, which still caps the whole path; 0 uses Bounces, and a larger value than Bounces is an error. Diffuse covers the sheen and subsurface lobes, glossy the specular and clearcoat reflections and those inside a transmissive solid, and transmission each surface a refraction crosses, so a closed pane takes two. A lobe with no bounces left still reflects the light that reaches it directly.
	DiffuseBounces, GlossyBounces, TransmissionBounces int
	// TransparentBounces caps the alpha-masked cutouts and alpha-blended surfaces one path passes through, its shadow rays included (at most MaxCameraTransparentBounces); 0 is unlimited. They never count as Bounces. The path ends, and a light is shadowed, at the first surface beyond the limit. Additive, multiply and screen blends, labels and sprites are composited and not counted.
	TransparentBounces int
	// ClampDirect caps the luminance of each contribution of direct light to a sample, that is of light that scattered at most once on its way to the camera, emitters and sky in plain view included; 0 leaves it to the default below, which limits only emitters and sky a diffuse direction reaches. ClampIndirect caps the light that scattered more often, photon caustics included; 0 keeps the default limit of 16 per channel after a diffuse bounce, and an infinite value removes it. Light sampled from emissive surfaces also has a fixed limit of 32 per channel before the path's throughput applies.
	ClampDirect, ClampIndirect float32
	// FilterGlossy widens the glossy lobes a path meets after a diffuse or rough bounce, blurring the reflections that cause fireflies, as Cycles' Filter Glossy does: larger values widen after sharper bounces, up to a GGX alpha of 0.5 (1 is a good start, 0 disables). What the camera sees directly or in smooth surfaces stays sharp.
	FilterGlossy float32
	// DisableReflectiveCaustics drops glossy reflections, and DisableRefractiveCaustics refractions, from paths that have already scattered diffusely, light sampling included. Photon caustics are configured by Caustics alone, and straight shadow rays by TransmissiveShadows.
	DisableReflectiveCaustics, DisableRefractiveCaustics bool
	// Seed is the deterministic RNG seed (default 1); a different seed changes the noise.
	Seed uint64
	// Workers sets the parallel worker goroutine count; <= 0 uses runtime.GOMAXPROCS(0). The output does not depend on it.
	Workers int
	// DepthOfField enables sampled lens rays. Nil leaves the pinhole camera unchanged.
	DepthOfField *render3d.DepthOfFieldConfig
	// Aperture shapes the lens opening of DepthOfField, and with it the bokeh; the zero value is round. It works with every other option, the Hardware ones included.
	Aperture CameraAperture
	// Hardware runs primary and bounce BVH traversal on a caller-owned headless GPU. Alpha rejection remains on the host.
	Hardware *gpu.HardwareRenderer
	// HardwareShadows also sends light visibility and emitter queries to Hardware, except those of a light whose shadow mask leaves out a mesh, which stay on the CPU. Extra synchronization may cost more than CPU visibility on small scenes.
	HardwareShadows bool
	// HardwareShading batches direct light and shadow queries for compatible metallic-roughness surfaces when HardwareShadows is enabled and no light's shadow mask leaves out a mesh. Lighting is returned in half precision. A scene with a material whose Specular is not the default, or that has a thin film (Iridescence), shades on the CPU, still tracing on the GPU.
	HardwareShading bool
	// GPUDevice optionally enables native gpu.RayQuery (BLAS/TLAS + compute shader) ray traversal in RenderCamera
	// when GPUDevice.SupportsRayQuery() and GPUDevice.SupportsCompute() are true, falling back to CPU otherwise.
	GPUDevice *gpu.Device
	// GPUWaiter optionally pumps asynchronous GPU readbacks for GPUDevice (for example *gpu.SoftwareRenderer
	// or *gpu.HardwareRenderer); nil calls GPUDevice.WaitIdle().
	GPUWaiter GPUWaiter
	// HardwareRayQuery routes Hardware through the native gpu.RayQuery (BLAS/TLAS) compute backend instead of
	// the fragment-shader BVH path when Hardware.Device().SupportsRayQuery() and SupportsCompute() are true.
	HardwareRayQuery bool
	// HardwareWholePaths uses the ray-query device of GPUDevice or HardwareRayQuery only for scenes whose whole paths it can trace, and renders the rest, and any scene the device fails on, on the CPU like a render without a device, with [CameraImage].FallbackReason saying why. Without it such scenes send the device their rays one bounce at a time and shade on the CPU, which costs more than tracing them there too unless the scene is far slower to trace than to shade.
	HardwareWholePaths bool
	// AdaptiveError enables early stopping when the estimated standard error of each linear RGB channel is below this fraction of its mean (0 disables, up to 1). Samples remains a hard cap. Rare highlights can be missed.
	AdaptiveError float64
	// SamplePlan replays the per-pixel counts of a previous render. Keep the seed, camera, pixel filter, sampler and dimensions identical for paired passes. Mutually exclusive with AdaptiveError.
	SamplePlan *CameraSamplePlan
	// TransmissiveShadows accumulates RGB transmittance through transmissive surfaces along direct-light shadow rays instead of treating them as opaque blockers. When Caustics is also enabled, punctual lights shadowed by caustic-eligible refractive surfaces are carried by the caustic map rather than straight-line shadow transmittance to avoid double-counting. The light of area lights, lights with a radius and emissive surfaces then reaches a surface straight through glass too, not by the paths that refract to them.
	TransmissiveShadows bool
	// Caustics configures deterministic caustic photon mapping from punctual lights (point, spot and directional). Point and spot lights with a radius emit no photons: like area lights, their caustics come from paths that reach them, or with TransmissiveShadows their light through glass comes from its straight shadow rays. Nil disables caustics.
	Caustics *CausticsOptions
	// RandomWalkSubsurface enables opt-in volumetric random-walk subsurface scattering inside closed meshes with Subsurface.Amount > 0 and a positive mean free path. Nil keeps the default wrapped surface lobe so renders remain byte-identical to rasterizer parity.
	RandomWalkSubsurface *RandomWalkSubsurfaceOptions
	// Displacement sets how meshes with a displacement map (see Material.DisplacementTexture) are diced before they are displaced. Nil dices them adaptively to DefaultDicePixels; scenes without such a map render the same whatever it says. Dicing happens before anything is traced, so every other option, GPU tracing included, sees the displaced triangles.
	Displacement *DisplacementOptions
	// Filter is the pixel reconstruction filter (default PixelFilterBox). Primary rays are drawn in proportion to it, so every sample keeps equal weight with every other option, the Hardware ones included.
	Filter PixelFilter
	// FilterWidth is the nominal width of Filter in pixels, as in Cycles, within MinCameraFilterWidth..MaxCameraFilterWidth; 0 uses 1 for PixelFilterBox and 1.5 for the others.
	FilterWidth float64
	// Sampler selects the numbers camera paths are sampled with (default CameraSamplerIndependent). Both samplers work with every other option and converge to the same image. Caustics photons always use the independent stream.
	Sampler CameraSampler
	// Passes selects the light and data passes to record in CameraImage.Passes; 0 records none. They come from the paths of the image, whose Pix they do not change, and work with every option but HardwareShading, which returns the light of all lobes and lights summed and so is an error with light passes or LightGroups.
	Passes CameraPasses
	// LightGroups splits the light by its source into one buffer per group in CameraImage.Passes, with or without Passes.
	LightGroups *CameraLightGroups
	// Panorama renders an equirectangular, fisheye, mirror-ball or cylindrical image instead of the camera's projection; the zero value keeps the projection. It works with every other option, the Hardware ones included, but DepthOfField needs a fisheye or cylindrical kind.
	Panorama CameraPanorama
	// Hair traces fur as round fibers with a hair scattering model instead of as the rasterizer's ribbons. Nil keeps the ribbons, and scenes without fur render the same whatever it says. A render that traces fibers runs on the CPU and ignores Hardware and GPUDevice, whose shaders know only triangles, and is an error with Passes or LightGroups, which do not record it, and with fur that is a shadow catcher; every other option applies to it, and fibers honor their fur's other ray flags as ribbons do.
	Hair *HairOptions
	// IgnoreOcclusionMaps leaves out the materials' occlusion textures. They stand for the shadows that a rasterizer's sky light lacks; the traced paths find those in the geometry, so a map baked from the same geometry darkens its creases twice, to black where the map is. By default the textures dim sky light and bounced light as the rasterizer's do, which keeps the occlusion of detail that only a map holds.
	IgnoreOcclusionMaps bool
	// PathGuiding learns where light comes from before rendering and sends part of the bounces there, which lowers the noise of scenes lit indirectly. Nil disables it. It works with every option but DirectOnly: training runs on the CPU when Hardware or GPUDevice is set, adaptive sampling and sample plans count only the image's samples, and shadow catchers and light a random walk brings out of a surface are sampled as without it.
	PathGuiding *PathGuidingOptions
	// Volumes traces light through the scene's fog volumes and smoke domains, simulated to where [scenemodel.Built.SeekTime] left them. Nil leaves them out, and scenes without any render the same whatever it says. A render that traces volumes runs on the CPU and ignores Hardware and GPUDevice, whose shaders cannot follow a path through them, and is an error with Passes or LightGroups, which do not record it; every other option applies to it. The light of fire and glowing fog reaches surfaces along sampled directions only, so it needs Bounces and is missing with DirectOnly; caustic photons are dimmed by the volumes they cross but not scattered by them; and point, spot and directional lights reach a volume through glass only with TransmissiveShadows. The environment's fog is not a volume and stays out of the render.
	Volumes *VolumeOptions
	// Fog draws the environment's distance and height fog as the rasterizer does: it blends what the camera sees of a surface toward the fog's color by [render3d.Fog.Factor]. The sky, labels, sprites and materials with NoFog stay clear, glass shows the fog of what lies behind it, and blended surfaces each have the fog of their own distance. It is no participating medium: light that has scattered crosses no fog, so the fog dims no light, casts no shadow and does not show in reflections. Passes and LightGroups count its light as the environment's, holdouts and shadow catchers have none, and fog that Shutter's Pose changes is drawn as the last pose leaves it. False, or a scene without fog, renders as before.
	Fog bool
	// Shutter blurs what moves while it is open; nil renders the scene as it is. It works with every other option but Caustics, which is an error, as are a displaced mesh that deforms, fur that Hair traces as fibers and that moves, and fog or smoke that Volumes traces and that changes. Hardware and GPUDevice are not used then, since only the CPU traces motion.
	Shutter *CameraShutter
	// EnvironmentSampling also samples the sky as a light: at every surface a path goes on from, one more shadow ray looks for the brighter parts of the sky, weighted against the directions sampled from the surface by the power heuristic. A sky with a small bright sun then lights with far less noise, at the cost of the extra ray; the light itself does not change, except that the clamp on light gathered after a diffuse bounce, which darkens a strong sun without this option, no longer applies to what the first surface receives straight from the sky and takes less from what later ones do. A sky as bright in every direction gains nothing and renders as without it, unless the scene has portals (see [StaticLight].Portal). It works with every other option, the Hardware ones included; HardwareShading leaves the sky's shading to the CPU. Refracted rays still find the sky by chance, so its caustics stay noisy.
	EnvironmentSampling bool
	// IgnoreCulling traces single-sided materials from both sides, as Cycles does with Blender's Backface Culling, which only its rasterizers follow; the rasterizer here still culls them. Emissive ones then light both sides. Glass and random-walk subsurface scattering still take their meshes for closed solids.
	IgnoreCulling bool
	// CullCamera, with IgnoreCulling, keeps what the camera sees culled: its own rays, straight through blended and masked surfaces included, pass the back faces of single-sided materials, as the rasterizer draws them, while those faces still stop and reflect the light of every other ray. Layers of open single-sided surfaces, such as shells of fur, then shade each other as in a shadow map. Without IgnoreCulling it changes nothing.
	CullCamera bool
	// AnyMaterial traces on a ray-query device with a shader that can shade every material, where a scene otherwise gets one with only the parts it needs. Scenes of unlike materials then share their shaders, which a driver can take seconds to compile, and each is traced a little slower. The image differs by rounding at most. It changes nothing without such a device.
	AnyMaterial bool
	// OnHost hears of a render that traces on the CPU: before its first ray, which is when it is known that a device with HardwareWholePaths does not trace the scene and why, about once a second while it runs, and at its end. A render on a device, one that sends a device its rays and a [CameraScene.Prepare] do not call it. Calls come from the render's goroutines, one at a time, and the render waits for each. It does not change the image.
	OnHost func(CameraHostProgress)
}

func (o CameraRenderOptions) normalized() (CameraRenderOptions, error) {
	if err := o.validateFilter(); err != nil {
		return o, err
	}
	if err := o.validateSampler(); err != nil {
		return o, err
	}
	if o.DepthOfField != nil {
		if err := o.DepthOfField.Validate(); err != nil {
			return o, err
		}
	}
	if err := o.validateAperture(); err != nil {
		return o, err
	}
	if err := o.validatePanorama(); err != nil {
		return o, err
	}
	if err := o.normalizeShutter(); err != nil {
		return o, err
	}
	if o.Caustics != nil {
		if err := o.Caustics.Validate(); err != nil {
			return o, err
		}
	}
	if o.RandomWalkSubsurface != nil {
		rw, err := o.RandomWalkSubsurface.normalized()
		if err != nil {
			return o, err
		}
		o.RandomWalkSubsurface = &rw
	}
	if _, err := o.Displacement.normalized(); err != nil {
		return o, err
	}
	if o.Hair != nil {
		if _, err := o.Hair.model(); err != nil {
			return o, err
		}
	}
	if o.Volumes != nil {
		volumes, err := o.Volumes.normalized()
		if err != nil {
			return o, err
		}
		o.Volumes = &volumes
	}
	if o.Width <= 0 || o.Height <= 0 || o.Width > MaxCameraImageSize || o.Height > MaxCameraImageSize {
		return o, fmt.Errorf("lightbake: camera image size %dx%d must be within 1..%d", o.Width, o.Height, MaxCameraImageSize)
	}
	if o.Samples < 0 || o.Samples > MaxCameraSamples {
		return o, fmt.Errorf("lightbake: camera samples %d must be within 0..%d (0 uses the default)", o.Samples, MaxCameraSamples)
	}
	if o.Samples == 0 {
		o.Samples = 64
	}
	if !(o.AdaptiveError >= 0 && o.AdaptiveError <= 1) {
		return o, errors.New("lightbake: adaptive error must be within 0..1")
	}
	if plan := o.SamplePlan; plan != nil {
		if o.AdaptiveError != 0 {
			return o, errors.New("lightbake: cannot combine adaptive sampling with a sample plan")
		}
		if plan.Width != o.Width || plan.Height != o.Height || len(plan.Counts) != o.Width*o.Height {
			return o, errors.New("lightbake: sample plan dimensions do not match the camera")
		}
		for i, n := range plan.Counts {
			if n == 0 || n > uint32(o.Samples) {
				return o, fmt.Errorf("lightbake: sample plan pixel %d has %d samples outside 1..%d", i, n, o.Samples)
			}
		}
	}
	if o.Bounces < 0 || o.Bounces > MaxCameraBounces {
		return o, fmt.Errorf("lightbake: camera bounces %d must be within 0..%d (0 uses the default)", o.Bounces, MaxCameraBounces)
	}
	if o.Bounces == 0 {
		o.Bounces = 3
	}
	if err := o.validateLightPaths(); err != nil {
		return o, err
	}
	if err := o.validatePasses(); err != nil {
		return o, err
	}
	if err := o.validatePathGuiding(); err != nil {
		return o, err
	}
	if o.DirectOnly {
		o.Bounces = 0
	}
	if o.Seed == 0 {
		o.Seed = 1
	}
	if o.Workers <= 0 {
		o.Workers = runtime.GOMAXPROCS(0)
	}
	return o, nil
}

// CameraSamplePlan stores sample counts in row-major order, top row first. Treat the plan as read-only during rendering.
type CameraSamplePlan struct {
	Width, Height int
	Counts        []uint32
}

// CameraImage is the linear HDR radiance [RenderCamera] produces.
type CameraImage struct {
	// HardwareReadbacks counts completed GPU query batches. HardwareLightSamples counts light samples combined by the GPU shading pass.
	HardwareReadbacks    int
	HardwareLightSamples uint64
	// FallbackReason explains why a render given a ray-query device (GPUDevice, or Hardware with HardwareRayQuery) did not trace whole paths on it, and is empty when it did, when none was given, and with HardwareWholePaths when the scene has nothing but its sky. Such a render shades on the CPU, and traces its rays there too with HardwareWholePaths.
	FallbackReason string
	// Fallback is FallbackReason in parts, with the scene object behind it.
	Fallback      CameraFallback
	Width, Height int
	// Pix holds linear RGB radiance per pixel in row-major order, top row first.
	Pix []math3d.Vec3
	// Alpha holds the coverage of each pixel, in the order of Pix, when a drawn object is a holdout or a shadow catcher or CameraRenderOptions.Panorama is a fisheye or mirror ball, whose image is a circle, and is nil otherwise. Pix is then premultiplied by it, so an image is composited as Pix + (1 - Alpha) * background: holdouts, the sky behind the scene and the area outside the image circle are 0, and a shadow catcher is black with the share of its light that the other objects take away.
	Alpha []float32
	// SamplePlan is nil for fixed sampling. Replay renders share the caller's plan.
	SamplePlan *CameraSamplePlan
	// Passes holds what CameraRenderOptions.Passes and LightGroups asked for, and is nil when they asked for nothing.
	Passes *CameraPassImages
	// Displacement reports the dicing of displaced meshes.
	Displacement DisplacementStats
}

// fellBack records why the render is not traced on the device it was given.
func (img *CameraImage) fellBack(why CameraFallback) {
	img.Fallback, img.FallbackReason = why, why.Reason
}

// At returns the linear radiance of pixel (x, y), with (0, 0) at the top left.
func (img *CameraImage) At(x, y int) math3d.Vec3 {
	return img.Pix[y*img.Width+x]
}

// ToneMap converts img into display-referred 8-bit RGBA with [render3d.ApplyToneMap] and opts. With Alpha set the colors are tone-mapped as at full coverage and premultiplied again, as image.RGBA stores them.
func (img *CameraImage) ToneMap(opts render3d.ToneMapOptions) *image.RGBA {
	if img == nil || img.Width <= 0 || img.Height <= 0 {
		return image.NewRGBA(image.Rectangle{})
	}
	out := image.NewRGBA(image.Rect(0, 0, img.Width, img.Height))
	parallelRows(img.Height, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := range img.Width {
				if img.Alpha != nil {
					a := img.Alpha[y*img.Width+x]
					c := toneMapPremultiplied(img.At(x, y), a, opts)
					out.SetRGBA(x, y, color.RGBA{R: unorm8(c.X), G: unorm8(c.Y), B: unorm8(c.Z), A: unorm8(a)})
					continue
				}
				c := render3d.ApplyToneMap(img.At(x, y), opts)
				out.SetRGBA(x, y, color.RGBA{R: unorm8(c.X), G: unorm8(c.Y), B: unorm8(c.Z), A: 255})
			}
		}
	})
	return out
}

func unorm8(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

// RenderCamera path-traces cam's view of built and returns the linear HDR radiance per pixel. It is experimental.
//
// Every visible, enabled drawable takes part regardless of `lightmap.static`, and every visible, enabled light whatever its `bake` mode, which only selects lightmap-baking treatment, area lights included (sampled with a shadow ray per sample, so their shadows are soft, and limited to their [StaticLight].Spread), point and spot lights with a [StaticLight].Radius sampled as glowing spheres of the same total light, which reflected and refracted rays also see, and spot light projector cookies evaluated with [render3d.EvaluateSpotCookie]'s projection and roll rules; a light kind the tracer cannot evaluate is an error. A light's lightMask and shadowMask are matched against the render layers (see [StaticLight].LightMask): a light reaches only the surfaces on its light mask's layers, whether by light sampling, a sampled ray that reaches its shape or a caustic, and only meshes on its shadow mask's layers block it on the way. Emissive surfaces light the scene, and so does the sky, scaled by built.Environment.IBLIntensity as the rasterizer's image-based lighting is, so a sky without image-based lighting lights nothing but still shows behind the scene. Sampled directions find the sky by chance, unless [CameraRenderOptions.EnvironmentSampling] also samples it as a light, through the portals among the area lights where there are any (see [StaticLight].Portal). Surfaces are shaded with the rasterizer's metallic-roughness BSDF: lights through [render3d.EvaluatePBR] (diffuse, GGX specular, clearcoat and sheen) and the rasterizer's per-light subsurface weight (see [Material].Subsurface), and Bounces further directions importance-sampled from those lobes (DirectOnly samples one, which gathers only the environment if it escapes) or refracted through transmissive surfaces with their IOR, with multiple importance sampling against the lights. A primary ray that hits nothing returns the sky without the environment's ambient term. Base color, metallic-roughness, normal, emissive, occlusion, transmission, specular, iridescence, sheen, subsurface and thickness textures are sampled at UV0 through the material's UV transform, or by its triplanar projection, each with its sampler's wrapping and magnification filter and with straight alpha, KTX2 textures decoded from their base level (one that cannot be decoded fails the render), the base color and alpha are multiplied by the vertex colors the rasterizer draws, a normal-mapped normal on a material without sheen or subsurface shades the specular, clearcoat and transmission lobes by microfacet-based normal mapping (Schüssler et al. 2017), so they reflect nothing below the surface and lose no energy there, and the diffuse lobe with the normal bent toward the geometric normal until the view's reflection clears the surface (Cycles' ensure_valid_reflection), which keeps the rasterizer's relief but still loses the part of its cosine lobe below the surface (a few percent of a rough dielectric's brightness where the map tilts steeply), and rays pass through alpha-masked surfaces below the cutoff and through blended ones with probability 1 - alpha. An unlit surface shows its textured, vertex-colored base color plus emission to the rays that see it directly or by specular reflection or refraction, and lights nothing. Base colors are multiplied by the object color the rasterizer applies (see [scenemodel.Drawable.ObjectColor]), and lighter, multiply and screen blends composite over what lies behind them and cast no shadow. An instanced drawable ([scenemodel.Drawable.Instances]) is traced once per instance, tinted by its instance color as the rasterizer tints it. Skinned and morphed meshes are traced in the pose the rasterizer draws now (see [scenemodel.Drawable.PosedMesh]): pose them, for example with [scenemodel.Skin.ApplyPose] and [scenemodel.Drawable.SetMorphWeights], before rendering. A part mirrored by a negative scale or by its skin's joints (see [scenemodel.Drawable.PartMirrored]) keeps its outside as the front face, as the rasterizer draws it. Terrains are traced at full detail and shaded per hit by [render3d.EvaluateTerrainMaterial] from the samples the terrain shader reads, with the foliage instances the rasterizer draws within their draw distance of cam, including those outside the view, which still cast shadows. Decals blend their color and normal map into the lit surface of each receiver the rasterizer picks, terrains never among them, weighted by their alpha; the rasterizer draws decals unlit, so a decal's shading can differ between the two. Labels and sprites are traced as unlit quads turned toward cam as the rasterizer turns them, composited over what lies behind them by their alpha and casting no shadow, as the rasterizer blends billboards and leaves them out of its shadow pass, each label's distance-field glyphs shaded into one image with the rasterizer's coverage and outline; fur is traced as the strand ribbons the rasterizer turns toward cam, colored from root to tip, shaded and lit only through each strand's root normal as the rasterizer is (a strand whose root faces away from cam gets no direct light, where the rasterizer clamps N·V and still lights it from the lights its root faces), and casting shadows as its castShadow says, fur whose castShadow is only showing nowhere but in its shadow, for lights and emissive surfaces a bounced ray reaches as for shadow rays. Setting [CameraRenderOptions.Hair] traces fur as fibers instead, round or as ribbons turned toward each ray, that reflect, transmit and absorb light by the hair model of Chiang et al. 2016 from every side. Setting [CameraRenderOptions.TransmissiveShadows] accumulates RGB transmittance through transmissive surfaces along direct-light shadow rays (exact dielectric Fresnel 1 - F, base-color tint and optional Beer-Lambert volume absorption from [Material.AttenuationDistance] and [Material.AttenuationColor]), setting [CameraRenderOptions.Caustics] enables a deterministic caustic photon map tracing L-S+-D paths from punctual lights (point, spot and directional, but not those with a radius, whose caustics the traced paths carry) through specular transmissive and reflective surfaces onto diffuse receivers without double-counting straight-line shadow transmittance, and setting [CameraRenderOptions.RandomWalkSubsurface] enables volumetric random-walk subsurface scattering inside closed meshes with per-channel mean free path (from [Material.SubsurfaceRadius] or Subsurface.Radius * Subsurface.Color), single-scattering albedo matched to target diffuse reflectance, and Henyey-Greenstein phase anisotropy ([Material.SubsurfaceAnisotropy] or [RandomWalkSubsurfaceOptions.Anisotropy]). Bounces of each kind and passes through alpha surfaces can be limited separately, direct and interreflected light clamped, and glossy lobes and caustics softened or dropped after a diffuse bounce, as with Cycles' Light Paths settings (see [CameraRenderOptions]). A material's bevel (see [Material].BevelRadius) rounds the shading normal near the object's edges, and its ambient occlusion input (see [Material].AORadius) tints the base color where geometry is near, both by short rays traced at every hit the path shades, bounces and caustic photons included, with every other option and on the GPU as on the CPU; unlit surfaces ignore both, and straight shadow rays through glass take the tint but not the bevel, as they ignore normal maps. A drawable whose castShadow is off lets shadow rays through, and one whose castShadow is only shows nowhere but in its shadow. An object's rayVisibility hides it from chosen kinds of rays, its holdout flag cuts it out of the image, and its shadowCatcher flag keeps nothing of it but the shadows on it (see [scenemodel.RayFlags]); either of the last two gives the image an alpha channel (see [CameraImage].Alpha). They work with every option: rays that need them are traced on the CPU when Hardware is set, adaptive sampling also waits for the alpha to settle, photons see an object as shadow rays do, and light a random walk brings out of a surface leaves by diffuse rays. Passes and LightGroups also record the image's light by lobe and by light source, and depth, normals and other data of the first surface, in [CameraImage].Passes, without changing the image. The tracer shades KHR_materials_specular's strength and tint (see [Material].Specular, populated from [scenemodel.Material].Specular and its textures) and KHR_materials_iridescence's thin film (see [Material].Iridescence, populated from [scenemodel.Material].Iridescence and its textures), and splits refracted light into its colors by KHR_materials_dispersion (see [Material].Dispersion, populated from [scenemodel.Material].Dispersion), caustics included. Meshes whose material has a displacement map (a material file's displacement block or glTF's KHR_materials_displacement) are diced and displaced before tracing, as [CameraRenderOptions.Displacement] says and [CameraImage].Displacement reports, so their silhouettes, self-shadowing and contact shadows follow the relief; parallax height maps (a material file's heightMap) shift no texture here. Setting [CameraRenderOptions.PathGuiding] learns from training samples where light comes from and sends part of the bounces off diffuse and rough surfaces there, which changes the noise but, apart from how much the clamps cut, not the mean. Setting [CameraRenderOptions.Volumes] traces light through the scene's fog volumes and smoke domains as participating media, with multiple scattering, volumetric shadows and the light of fire; without it they are left out. Setting [CameraRenderOptions.Fog] lays the environment's fog over the view as the rasterizer does; it is no medium, because it fills all space, where a medium would leave no light of the sun or the sky, and its linear and squared falloffs depend on the distance to the camera, which no medium's do. Rim and backlight, the environment's LUT, particle emitters and denoising are not modeled.
//
// cam comes from [scenemodel.Camera.SceneCamera] or [scenemodel.Built.ActiveCamera]; perspective and orthographic projections both work, and opts.Panorama replaces the projection of a perspective camera with an equirectangular, fisheye, mirror-ball or cylindrical panorama, toward whose eye point labels and sprites that face the view plane turn. Each pixel averages its samples with the reconstruction filter opts.Filter selects, a one-pixel box by default, and draws them with the sampler opts.Sampler selects: independent random numbers by default, or an Owen-scrambled Sobol sequence. opts.DepthOfField blurs with a thin lens, whose opening opts.Aperture makes polygonal or anamorphic. opts.Shutter blurs what moves while it is open, giving every camera path its own moment. The CPU output is identical for any opts.Workers.
func RenderCamera(built *scenemodel.Built, cam *scene3d.Camera, opts CameraRenderOptions) (*CameraImage, error) {
	if built == nil {
		return nil, errors.New("lightbake: nil built scene")
	}
	if cam == nil {
		return nil, errors.New("lightbake: nil camera")
	}
	if err := opts.checkLightGroups(built); err != nil {
		return nil, err
	}
	if opts.Shutter != nil {
		scene, first, err := shutterScene(built, cam, opts)
		if err != nil {
			return nil, err
		}
		opts.addFog(scene, built)
		return renderSceneCamera(scene, first, opts)
	}
	scene := &CameraScene{caches: newCameraCaches()}
	if err := scene.Update(built); err != nil {
		return nil, err
	}
	return scene.render(cam, opts, nil)
}

// addFog gives scene the environment's fog if o asks for it.
func (o *CameraRenderOptions) addFog(scene *Scene, built *scenemodel.Built) {
	if o.Fog && built.Environment.HasFog {
		fog := built.Environment.Fog
		scene.fog = &fog
	}
}

// RenderCameraImage tone-maps [RenderCamera]'s result with built.Environment.ToneMap (exposure, operator and color adjustments) through [render3d.ApplyToneMap]. It returns the image alone, so passes and light groups are an error. It is experimental.
func RenderCameraImage(built *scenemodel.Built, cam *scene3d.Camera, opts CameraRenderOptions) (*image.RGBA, error) {
	if opts.Passes != 0 || len(opts.lightGroups()) > 0 {
		return nil, errors.New("lightbake: RenderCameraImage cannot return camera passes or light groups; use RenderCamera")
	}
	img, err := RenderCamera(built, cam, opts)
	if err != nil {
		return nil, err
	}
	return img.ToneMap(built.Environment.ToneMap), nil
}

// cameraScene collects every visible, enabled drawable and every visible, enabled light whatever its bake mode, without the lightmap filters BakeScene applies. It fails on a light kind the tracer cannot evaluate rather than render without it.
func cameraScene(built *scenemodel.Built, cam *scene3d.Camera, caches *cameraCaches) (*Scene, error) {
	scene, err := cameraSceneOfAnyView(built, caches)
	if err != nil {
		return nil, err
	}
	return scene, cameraTerrains(scene, built, cam, caches)
}

// cameraSceneOfAnyView is cameraScene without the terrains, whose foliage and shading depend on where the camera is.
func cameraSceneOfAnyView(built *scenemodel.Built, caches *cameraCaches) (*Scene, error) {
	scene := &Scene{Sky: buildBakeSky(&built.Environment)}
	// The rasterizer lights with the sky only through image-based lighting, scaled by Environment.IBLIntensity (0 for color, gradient and procedural skies unless iblIntensity is set), so the sky lights the render by the same factor while its background stays visible.
	skyLighting := built.Environment.IBLIntensity
	scene.Sky.Lighting = &skyLighting
	partCounters := make(map[string]int)
	decals := cameraDecals(built, caches.textures)
	scene.decals = decals
	for _, d := range built.Drawables {
		if d == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() || d.LODLevel() > 0 {
			continue
		}
		onto := decalsOn(decals, d)
		for pi := range d.Parts {
			p := &d.Parts[pi]
			partIdx := partCounters[d.Object]
			partCounters[d.Object] = partIdx + 1
			// The pose the rasterizer draws: morph weights and skin joints as they are now.
			mesh, world := d.PosedMesh(pi)
			mesh = caches.freeze(mesh, &p.Mesh)
			mat := partMaterial(p)
			if p.Material.ShaderGraph != nil {
				if err := buildShaderGraphMaterial(p, d, built, caches.ktx2, &mat); err != nil {
					return nil, fmt.Errorf("lightbake: object %q part %d: %w", d.Object, partIdx, err)
				}
			}
			applyObjectColor(&mat, d)
			if err := decodeKTX2Textures(&mat, p, caches.ktx2); err != nil {
				return nil, fmt.Errorf("lightbake: object %q part %d: %w", d.Object, partIdx, err)
			}
			if mat.VertexColors && len(p.VertexColors) == len(mesh.Positions) {
				mesh.LinearColors = p.VertexColors
			}
			sm := StaticMesh{
				Object:     d.Object,
				Part:       partIdx,
				Mesh:       mesh,
				World:      world,
				Material:   mat,
				Layer:      d.Node.Layer,
				LightMask:  d.LightMask,
				ShadowMask: d.ShadowMask,
				// A skin whose joints mirror the part puts the mirror in the posed vertices, where world's determinant cannot see it.
				skinMirrored: d.PartMirrored(pi) != (world.Mat3().Det() < 0),
				decals:       onto,
				rays:         drawableRays(d),
				material:     int(p.MaterialID) + 1,
				source:       meshSource{owner: d, part: pi},
			}
			if d.Instances == nil {
				scene.Meshes = append(scene.Meshes, sm)
				continue
			}
			// The rasterizer draws an instanced part once per instance, at the node's world matrix times the instance's, with its base color and alpha multiplied by the instance's color; an instanced drawable is never skinned.
			for i := range d.Instances.Transforms {
				im := sm
				im.World = world.Mul(d.Instances.Matrix(i))
				im.skinMirrored = false
				if c, ok := d.Instances.Color(i); ok {
					im.Material.BaseColor = math3d.Vec3{X: mat.BaseColor.X * c.X, Y: mat.BaseColor.Y * c.Y, Z: mat.BaseColor.Z * c.Z}
					im.Material.Alpha = mat.Alpha * c.W
				}
				scene.Meshes = append(scene.Meshes, im)
			}
		}
	}
	for _, l := range built.Lights {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		sl, ok, err := staticLightFromScene(l, caches.ktx2)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("lightbake: light %q: kind %q is not supported by RenderCamera", l.Object, l.Doc.Kind)
		}
		sl.object = l.Object
		scene.Lights = append(scene.Lights, sl)
		scene.lightSources = append(scene.lightSources, lightSource{l, l.Node.WorldTransform().Rot.Norm()})
	}
	return scene, nil
}

// renderSceneCamera path-traces cam's view of scene; see [RenderCamera].
func renderSceneCamera(scene *Scene, cam *scene3d.Camera, opts CameraRenderOptions) (*CameraImage, error) {
	return renderKeptCamera(scene, cam, opts, nil)
}

// renderKeptCamera is renderSceneCamera with what kept holds of earlier renders, which it adds to. A nil kept holds nothing.
func renderKeptCamera(scene *Scene, cam *scene3d.Camera, opts CameraRenderOptions, kept *keptCamera) (*CameraImage, error) {
	if cam == nil {
		return nil, errors.New("lightbake: nil camera")
	}
	// Asked before a shutter, hair or volumes, which only the CPU traces, take the device away.
	wholePaths := opts.HardwareWholePaths && (opts.GPUDevice != nil || opts.Hardware != nil)
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if err := opts.Panorama.checkCamera(cam); err != nil {
		return nil, err
	}
	if err := validateLights(scene.Lights); err != nil {
		return nil, err
	}
	invVP, ok := cam.ViewProj().Inverse()
	if !ok {
		return nil, errors.New("lightbake: camera view-projection matrix is not invertible")
	}
	preparing := kept != nil && kept.device.preparing
	if preparing && !deviceMayTraceAlone(scene, &opts) {
		return nil, nil
	}
	var pano *panoramaCamera
	if opts.Panorama.Kind != PanoramaNone {
		pano = newPanoramaCamera(cam, opts)
	}
	geo, err := kept.geometryOf(scene, cam, pano, &opts)
	if err != nil {
		return nil, err
	}
	scene = geo.sceneWith(scene)
	materials, tris, bvh := geo.materials, geo.tris, geo.bvh
	if !deviceMayTraceAlone(scene, &opts) {
		geo.readyHost()
	}
	if bvh.curves != nil {
		if opts.Passes != 0 || len(opts.lightGroups()) > 0 {
			return nil, errors.New("lightbake: Passes and LightGroups do not record hair traced as fibers; render it without Hair")
		}
		// The GPU traversals know only triangles.
		opts.Hardware, opts.GPUDevice = nil, nil
	}
	var media *mediaSet
	if opts.Volumes != nil {
		if media, err = newMediaSet(scene.volumes, *opts.Volumes); err != nil {
			return nil, err
		}
		if media != nil {
			if opts.Passes != 0 || len(opts.lightGroups()) > 0 {
				return nil, errors.New("lightbake: Passes and LightGroups do not record light scattered in volumes; render it without Volumes")
			}
			// The GPU shaders cast shadow rays through empty space.
			opts.Hardware, opts.GPUDevice = nil, nil
		}
	}
	camPos := cam.Pos
	viewMat := cam.ViewMatrix()
	if bvh.alpha != nil {
		bvh.alpha.camPos = camPos
		bvh.alpha.viewMat = viewMat
		bvh.alpha.hasViewMat = true
	}
	rt := &rayTracer{
		bvh:                     bvh,
		unready:                 geo.readyHost,
		device:                  kept.onDevice(),
		tris:                    tris,
		maps:                    bvh.maps,
		triData:                 bvh.triData,
		materials:               materials,
		lights:                  scene.Lights,
		spotCookies:             buildSpotCookies(scene.Lights),
		sky:                     &scene.Sky,
		emissives:               geo.emissives,
		totalEmissiveFlux:       geo.totalEmissiveFlux,
		hasTransmissive:         geo.hasTransmissive,
		transmissiveShadows:     opts.TransmissiveShadows,
		randomWalkSubsurface:    opts.RandomWalkSubsurface,
		hasRandomWalkSubsurface: opts.RandomWalkSubsurface != nil && geo.subsurface,
		meshBounds:              geo.meshBounds,
		pixelFilter:             newPixelFilterSampler(opts.Filter, opts.FilterWidth),
		bevelGroups:             geo.bevelGroups,
		passes:                  newPassFilm(scene, cam, &opts),
		links:                   newLightLinks(scene),
		specularCuts:            cutsSpecular(scene.Lights),
		cameraPos:               camPos,
		viewMatrix:              viewMat,
		hasViewMatrix:           true,
		media:                   media,
		scene:                   scene,
		fog:                     newCameraFog(scene.fog, cam),
		motion:                  newTracerMotion(scene.motion, tris, bvh),
	}
	rt.lightTree = rt.motion.lightTree(scene.Lights, rt.links)
	rt.picks = rt.picksLamps()
	rt.paths = rt.newLightPaths(&opts)
	if opts.EnvironmentSampling {
		rt.skies = kept.skyDistributions()
		rt.environment = newEnvironmentSampler(rt)
	}
	if rt.vis, err = rt.newVisibility(scene); err != nil {
		return nil, err
	}
	if opts.Caustics != nil {
		rt.causticMap = rt.buildCausticMap(opts.Caustics, opts.Seed, opts.Workers)
	}
	if rt.vis != nil && rt.vis.with != nil {
		rt.vis.addCatchersOnly(rt, &opts)
	}

	lens := newCameraLens(cam, invVP, opts)
	w, h := opts.Width, opts.Height
	if opts.AdaptiveError > 0 {
		opts.SamplePlan = &CameraSamplePlan{Width: w, Height: h, Counts: make([]uint32, w*h)}
	}
	out := &CameraImage{Width: w, Height: h, SamplePlan: opts.SamplePlan, Displacement: geo.displacement, Pix: make([]math3d.Vec3, w*h), Passes: rt.passes.images()}
	if rt.vis != nil && rt.vis.film {
		// The film's alpha also counts the samples outside a panorama's image circle as clear, so the panorama does not write its own.
		out.Alpha = make([]float32, w*h)
		rt.vis.alpha = out.Alpha
	} else if p := lens.panorama; p != nil && p.Kind.circular() {
		out.Alpha = make([]float32, w*h)
		p.alpha = out.Alpha
	}
	if opts.PathGuiding != nil {
		rt.guide = rt.learnGuide(invVP, opts, &lens)
	}
	if dev, wait, lastErr, ok := opts.rayQueryDevice(); ok {
		if done, err := rt.renderCameraRayQuery(out, invVP, opts, &lens, dev, wait, lastErr); err != nil || done {
			return out, err
		}
		if preparing {
			return nil, nil
		}
	} else if wholePaths {
		if out.fellBack(rt.rayQueryCameraFallback(opts, &lens)); out.FallbackReason == "" {
			const lacks = "the GPU has no ray queries or compute shaders"
			out.fellBack(CameraFallback{Reason: lacks, Feature: lacks})
		}
	} else if opts.Hardware != nil {
		return out, rt.renderHardware(out, invVP, opts, &lens)
	}
	progress := newHostProgress(opts.OnHost, out.Fallback, w*h)
	rt.readyHost()
	tilesX := (w + cameraTileSize - 1) / cameraTileSize
	tilesY := (h + cameraTileSize - 1) / cameraTileSize
	tileCh := make(chan int, tilesX*tilesY)
	for i := range tilesX * tilesY {
		tileCh <- i
	}
	close(tileCh)

	var wg sync.WaitGroup
	workers := min(opts.Workers, tilesX*tilesY)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			rt := rt.forWorker().recording()
			for tile := range tileCh {
				x0 := (tile % tilesX) * cameraTileSize
				y0 := (tile / tilesX) * cameraTileSize
				for y := y0; y < min(y0+cameraTileSize, h); y++ {
					for x := x0; x < min(x0+cameraTileSize, w); x++ {
						out.Pix[y*w+x] = rt.renderPixel(invVP, x, y, opts, &lens, nil)
					}
					progress.add(min(x0+cameraTileSize, w) - x0)
				}
			}
		}()
	}
	wg.Wait()
	return out, nil
}

// deviceMayTraceAlone reports whether a render with opts may find everything it needs on its ray-query device, so that what only the host's tracing needs, a BVH and decoded textures, can wait until the device turns out not to do. A scene that needs them before its first pixel gets them right away.
func deviceMayTraceAlone(scene *Scene, opts *CameraRenderOptions) bool {
	if _, _, _, ok := opts.rayQueryDevice(); !ok {
		return false
	}
	if opts.Caustics != nil || opts.PathGuiding != nil || opts.Hair != nil || opts.Volumes != nil || opts.Passes&^PassDenoise != 0 || opts.LightGroups != nil || scene.motion != nil {
		return false
	}
	for i := range scene.Meshes {
		if scene.Meshes[i].rays.ShadowCatcher {
			return false
		}
	}
	return true
}

// readyHost does what rt still lacks to trace on the host.
func (rt *rayTracer) readyHost() {
	if rt.unready != nil {
		rt.unready()
		rt.unready = nil
	}
}

// cameraVariance tracks Welford moments in linear light. Test each channel so a noisy saturated highlight cannot hide behind a stable luminance.
type cameraVariance struct {
	mean, m2 [3]float64
	stable   bool
}

func (v *cameraVariance) converged(c math3d.Vec3, n int, target float64) bool {
	for i, x := range [...]float32{c.X, c.Y, c.Z} {
		d := float64(x) - v.mean[i]
		v.mean[i] += d / float64(n)
		v.m2[i] += d * (float64(x) - v.mean[i])
	}
	// Require two consecutive checks eight samples apart, starting at 16. A small absolute floor avoids division by zero in shadows.
	if n < 16 || n%8 != 0 {
		return false
	}
	for i, mean := range v.mean {
		limit := target * max(math.Abs(mean), 1e-4)
		if !(v.m2[i] <= limit*limit*float64(n)*float64(n-1)) {
			v.stable = false
			return false
		}
	}
	previous := v.stable
	v.stable = true
	return previous
}

// renderPixel averages up to opts.Samples primary rays jittered around pixel (x, y) by the pixel filter; each sample's numbers depend only on the sampler, the seed, the pixel and the sample index.
func (rt *rayTracer) renderPixel(invVP math3d.Mat4, x, y int, opts CameraRenderOptions, lens *cameraLens, query *rayQuery) math3d.Vec3 {
	var shadows *rayQuery
	if opts.HardwareShadows {
		shadows = query
	}
	if rt.vis != nil {
		query = rt.viewQuery(query, shadows, opts.TransparentBounces)
		shadows = query
	}
	if opts.TransparentBounces > 0 && rt.bvh.alpha != nil {
		query = rt.budgetQuery(query, shadows, opts.TransparentBounces)
		shadows = query
	}
	var sum math3d.Vec3
	fw, fh := float32(opts.Width), float32(opts.Height)
	count := opts.Samples
	pixel := y*opts.Width + x
	if opts.SamplePlan != nil && opts.AdaptiveError == 0 {
		count = int(opts.SamplePlan.Counts[pixel])
	}
	var variance cameraVariance
	coverage := newPanoramaCoverage(lens.panorama)
	for s := range count {
		rng := newCameraRNG(opts.Sampler, opts.Seed, x, y, s)
		if rt.motion != nil {
			invVP, lens = rt.moveTo(shutterTime(opts.Seed, x, y, s), invVP, lens, &opts)
		}
		u, v := rng.float32(), rng.float32()
		sx, sy := float32(x)+u, float32(y)+v
		if f := rt.pixelFilter; f != nil {
			sx, sy = float32(x)+0.5+f.offset(u), float32(y)+0.5+f.offset(v)
		}
		var ray Ray
		seen := true
		if lens.panorama != nil {
			ray, seen = lens.panorama.sample(sx, sy, &rng)
		} else {
			ndcX := 2*sx/fw - 1
			ndcY := 1 - 2*sy/fh
			nearPt := invVP.TransformPoint(math3d.Vec3{X: ndcX, Y: ndcY, Z: 0})
			farPt := invVP.TransformPoint(math3d.Vec3{X: ndcX, Y: ndcY, Z: 1})
			dir := farPt.Sub(nearPt)
			l := dir.Len()
			if !(l > 0) || !isFinite32(l) {
				continue
			}
			ray = Ray{Origin: nearPt, Dir: dir.Scale(1 / l)}
			if lens.enabled {
				rng.open(setLens, 2)
				ray = lens.sample(ray, &rng)
			}
		}
		query.restart()
		rt.rec.restart()
		var sample math3d.Vec3
		if seen {
			sample = rt.cameraRadiance(ray, opts.Bounces, opts.DirectOnly, &rng, query, shadows)
		} else {
			// A sample outside the image circle sees nothing, like a ray that leaves the scene.
			query.opensSky(math3d.Vec3One())
		}
		sum = sum.Add(sample)
		if rt.guide != nil {
			rt.guide.finish(sample)
		}
		settled := coverage.add(seen, s+1, opts.AdaptiveError)
		if opts.AdaptiveError > 0 {
			filmed := query.filmConverged(s+1, opts.AdaptiveError)
			if variance.converged(sample, s+1, opts.AdaptiveError) && filmed && settled {
				count = s + 1
				break
			}
		}
	}
	if opts.AdaptiveError > 0 {
		opts.SamplePlan.Counts[pixel] = uint32(count)
	}
	query.writeAlpha(pixel, count)
	rt.rec.resolve(pixel, count)
	coverage.write(pixel, count)
	return sum.Scale(1 / float32(count))
}

// cameraRadiance returns the radiance arriving at the camera along primary ray r. At each of up to bounces+1 surface hits it adds the surface's emission and next-event estimates of the lights and emissive surfaces through the reflection lobes render3d.EvaluatePBR shades, then samples the next direction from those lobes or, on a transmissive surface, refracts. Emitters a sampled direction reaches are weighted against light sampling by the power heuristic, the sky ends the path, weighted likewise where rt.environment samples it as a light, and contributions after a diffuse bounce are clamped like bakes unless rt.paths sets other limits. With environment set (DirectOnly, bounces 0), the first hit also gathers the environment along one sampled direction that escapes the scene.
func (rt *rayTracer) cameraRadiance(r Ray, bounces int, environment bool, rng *texelRNG, query, shadows *rayQuery) math3d.Vec3 {
	var radiance math3d.Vec3
	throughput := math3d.Vec3One()
	// bsdfPdf is the solid-angle density of the direction r was sampled in, for weighting emitters it reaches; 0 means light sampling could not have produced it (a camera ray or a refraction), so they count in full.
	var bsdfPdf float32
	// vertex is the point environmentLight last sampled the sky from. A portal's density there is what r's share of the sky is weighed against, and r.Origin, moved off the surface, can lie on the other side of the portal's plane.
	var vertex math3d.Vec3
	diffused := false
	// blurred marks a path that has left a surface in a direction many others share its light with, where it takes one of the lamps rather than all (see lampPick).
	blurred := false
	// shadowed marks a path that has done nothing but refract since a surface sampled its direction at a density: with TransmissiveShadows the lights with an extent and the emissive surfaces were already sought straight through the same glass, by that surface's shadow rays and along the sampled direction (see emittersThroughGlass). A reflection inside the glass, which no shadow ray follows, clears it.
	shadowed := false
	// segment is the ray the last scattering sampled, and passed the distance r has already covered along it through effect surfaces, so that shaped lights are seen from the point whose light sampling they are weighted against.
	var segment Ray
	var passed float32
	// wave is the wavelength a dispersive material has narrowed the path to, if one has.
	var wave wavelength
	// haired marks a path that has scattered in hair or in a volume, after which unlit surfaces light nothing, as after a diffuse bounce.
	haired := false
	// emittersFound marks a sampled ray whose emitters were gathered along it as shadow rays see the scene (see emittersAlong), so neither the effect surfaces it composites through nor the surface it reaches add them again.
	emittersFound := query.lightsOnly()
	// fromSurface marks a shadow catcher's own render, which starts at the surface the camera's ray reached: the volumes on the way there were crossed already.
	fromSurface := query.lightsOnly()
	link := linkPath{links: rt.links, cuts: rt.specularCuts}
	// lightCtx holds the light-tree query context of the vertex that sampled the current ray, so BSDF-hit emitters use the exact selection probability directLight used there.
	var lightCtx lightTreeContext
	// layers counts the effect surfaces the path has composited through without scattering.
	layers := 0
	// mediumBounces counts the path's scatterings in volumes.
	mediumBounces := 0
	// msBuf holds the current vertex's microsurface, if it is normal-mapped.
	var msBuf microsurface
	// ps tracks the light-path settings, nil when they are all at their defaults, and interreflected tells ClampDirect and ClampIndirect apart: whether the light now added scatters more than once on its way to the camera.
	var ps *pathState
	if rt.paths != nil {
		ps = &pathState{lightPaths: rt.paths, minPdf: float32(math.Inf(1))}
	}
	interreflected := false
	// veiled marks a path that is still the camera's view, having met nothing but glass it refracted through and surfaces it passed, while fog lies over the view. fogged is the fog's share at the surface the path is at, and veil what it leaves of that surface's light.
	veiled := rt.fog != nil && !query.lightsOnly()
	var fogged float32
	veil := float32(1)
	add := func(c math3d.Vec3) {
		c = mulVec3(throughput, c)
		if veiled {
			c = c.Scale(veil)
		}
		if ps != nil {
			c = ps.clamp(c, interreflected, diffused)
		} else if diffused {
			c = clampRadianceMax(c, maxIndirectClamp)
		}
		radiance = radiance.Add(c)
		rt.rec.added(c, interreflected)
	}
	// addFog adds the light c of the fog itself, which is neither under the fog nor reflected.
	addFog := func(c math3d.Vec3) {
		if c == (math3d.Vec3{}) {
			return
		}
		was, inter := veil, interreflected
		veil, interreflected = 1, false
		rt.rec.sky()
		add(c)
		veil, interreflected = was, inter
	}
	// unveil ends the view at that surface: its light goes on under the fog.
	unveil := func() {
		if veiled {
			throughput = throughput.Scale(veil)
			veiled, veil = false, 1
		}
	}
	for depth := 0; ; depth++ {
		rng.nextVertex()
		r.cover = rng.cover()
		interreflected = depth > 1
		var hit Hit
		var ok bool
		if query != nil {
			hit, ok = query.trace(r, r.start, math.MaxFloat32, pathRay)
		} else {
			hit, ok = rt.bvh.Intersect(r, r.start, float32(math.Inf(1)))
		}
		stopped := query.stopped()
		// far is where a volume stops the path, at a particle of vol: what lies beyond is not reached, which on average attenuates it by the volumes' transmittance.
		far := float32(math.Inf(1))
		var vol *medium
		if rt.media != nil && !(depth == 0 && fromSurface) {
			if ok && !rt.bvh.shadowFlagged {
				far = hit.T
			}
			far, vol = rt.media.collide(r, far, rng)
			if ok && hit.T <= far {
				vol = nil
				add(rt.media.fire(r, hit.T, rng))
			} else {
				add(rt.media.fire(r, far, rng))
			}
		}
		// Area lights are invisible to camera rays, as in the rasterizer, but show in reflections and refractions.
		if depth > 0 && !emittersFound {
			straight := bsdfPdf > 0 && rt.transmissiveShadows && rt.hasTransmissive
			if passed == 0 && rt.links != nil {
				link.leave(r.Dir, bsdfPdf, rt.transmissiveShadows && shadowed)
			}
			if passed == 0 && rt.links != nil && !straight {
				add(rt.lightsPast(r, far, bsdfPdf, &link, &lightCtx))
			}
			if straight {
				// Shadow rays pass straight through glass, where the path refracts, so the emitters a sampled direction is weighed against light sampling for are sought straight along it as well. The path then adds none of them until a surface samples its direction again.
				if passed == 0 {
					area, emitted := rt.emittersThroughGlass(r, bsdfPdf, shadows, &link, &lightCtx, rng)
					add(area)
					add(emitted)
				}
				emittersFound = true
			} else if bsdfPdf > 0 && rt.bvh.shadowFlagged {
				// Fur whose castShadow is off or only, and objects hidden from some kinds of rays, are seen differently by path rays and shadow rays. The emitters a sampled direction reaches are weighted against directLight's light sampling, so they must be the ones its shadow rays find unoccluded, or the two estimates would disagree and off fur would still shade what lies behind it while only fur let through much of its shadow. The path itself goes on to what the camera sees.
				area, emitted := rt.emittersAlong(r, far, bsdfPdf, shadows, &link, &lightCtx)
				add(area)
				add(emitted)
				emittersFound = true
			} else {
				tMax := far
				if ok && vol == nil {
					tMax = hit.T
				}
				if passed == 0 {
					segment = r
				}
				if rt.links != nil || !(rt.transmissiveShadows && shadowed) {
					// With links, link.skips tells which lights were sought through the glass.
					add(rt.areaLightsAlong(r, tMax, bsdfPdf, &link, &lightCtx))
					add(rt.shapedLightsAlong(segment, passed, passed+tMax, bsdfPdf, &link, &lightCtx))
				}
			}
		}
		if vol != nil {
			if ok && !stopped && hit.curve == 0 {
				// A volume can fill a tinted glass solid, which then absorbs along the way to the particle as it does along the way to its surface.
				if mat, tri := &rt.materials[hit.MatIdx], rt.triangle(hit.TriIdx); mat.Transmission > 0 && mat.AttenuationDistance > 0 && !mat.DoubleSided && tri.faceNormal.Dot(r.Dir) > 0 {
					throughput = mulVec3(throughput, volumeAbsorption(mat, far))
				}
			}
			pos := r.Origin.Add(r.Dir.Scale(far))
			vertex = pos
			ctx := lightTreeContext{pos: pos, layer: rt.mediumLayer()}
			next, pdf, ok := rt.scatterInMedium(vol, r, mediumBounces, environment, &throughput, add, rng, shadows, &ctx)
			if !ok {
				break
			}
			// Scatterings in volumes have a budget of their own, so the path keeps its surface bounces.
			mediumBounces++
			bounces++
			haired, emittersFound, veiled = true, false, false
			// The new ray is sampled at a density and starts its own segment. The particle takes light from every side, on the default layer for light linking, and sends diffuse rays for the ray flags.
			passed, shadowed = 0, false
			if rt.links != nil {
				link.scatterFiber(ctx.layer, r.Dir.Scale(-1))
			}
			link.scattersWhole()
			lightCtx = ctx
			query.leaves(true, next.Dir, next.Dir)
			r, bsdfPdf = next, pdf
			continue
		}
		if stopped {
			break
		}
		if !ok {
			if depth == 0 {
				if query.opensSky(throughput) {
					break
				}
				rt.rec.sky()
				if layers > 0 || ps != nil || rt.media != nil {
					add(rt.sky.background(r.Dir))
					break
				}
				seen := rt.sky.background(r.Dir)
				rt.rec.added(seen, false)
				return seen
			}
			rt.rec.sky()
			sky := rt.sky.eval(r.Dir)
			if rt.environment != nil && passed == 0 {
				// Beyond an effect surface light sampling finds no sky, so the ray keeps all of it.
				sky = sky.Scale(rt.environment.weight(vertex, r.Dir, bsdfPdf))
				// Light sampling at the first surface is not clamped, so its other half must not be either.
				diffused = diffused && depth > 1
			}
			add(sky)
			break
		}
		if hit.curve != 0 {
			if depth == 0 && query.filmFiber(&hit, throughput) {
				break
			}
			emittersFound = false
			haired = true
			hv := rt.hairAt(r, &hit)
			if veiled {
				fogged = rt.fogAt(hv.pos, &Material{})
				veil = 1 - fogged
				addFog(rt.fog.Color.Scale(fogged))
			}
			add(rt.scatterLight(hv.lightContext(), hv.eval, hv.ray, depth < bounces, rng, shadows))
			if rt.environment != nil && (depth < bounces || environment) {
				vertex = hv.pos
				interreflected = depth > 0
				add(rt.environmentHair(&hv, depth >= bounces, diffused, ps, rng, shadows))
			}
			if depth >= bounces && !(environment && rt.sky.lightsSurfaces()) {
				break
			}
			next, w, pdf, ok := hv.sample(rng)
			if !ok {
				break
			}
			throughput = mulVec3(throughput, w)
			if depth >= bounces {
				if !shadows.occluded(rt.bvh, next, next.start, float32(math.Inf(1))) {
					add(rt.throughMedia(rt.sky.eval(next.Dir).Scale(rt.environment.weight(hv.pos, next.Dir, pdf)), next, float32(math.Inf(1)), rng))
				}
				break
			}
			if throughput.X < 1e-4 && throughput.Y < 1e-4 && throughput.Z < 1e-4 && (rt.guide == nil || rt.guide.spent(throughput)) {
				break
			}
			// The fiber scatters glossily, toward the viewer's side of it or through it, for the ray flags and the light-path limits; the new ray starts its own segment, sampled at a density.
			passed, shadowed = 0, false
			unveil()
			fn := hv.front.vec3()
			if rt.links != nil {
				link.scatterFiber(hv.layer, fn)
			}
			link.scattersWhole()
			lightCtx = hv.lightContext()
			query.leaves(false, next.Dir, fn)
			if ps != nil {
				kind := scatterKind(false, next.Dir, fn)
				if !ps.advance(kind, diffused, pdf) {
					if kind != transmissionBounce {
						if rt.links != nil {
							link.leave(next.Dir, pdf, false)
						}
						area, emitted := rt.exhaustedEmitters(next, pdf, shadows, &link, &lightCtx, rng)
						add(area)
						add(emitted)
					}
					break
				}
			}
			r, bsdfPdf = next, pdf
			continue
		}
		mat := &rt.materials[hit.MatIdx]
		tri := rt.triangle(hit.TriIdx)
		if tri.effect {
			// A lighter, multiply or screen surface composites over what the ray reaches beyond it, as the rasterizer blends it over what it drew beneath; the ray goes on without scattering or counting a bounce.
			layers++
			if layers > maxEffectLayers {
				break
			}
			if depth == 0 && query.filmEffect(&hit, &throughput) {
				// A holdout or an unseen shadow catcher; the ray goes on.
			} else if !(mat.Unlit && (diffused || haired)) {
				// An unlit one is seen as an emitter is; a lit one scatters the light once more.
				interreflected = depth > 1 || (depth > 0 && !mat.Unlit)
				rt.compositeEffect(&hit, tri, r, rng, &throughput, add, addFog, veiled, shadows, ps, diffused)
			}
			r = Ray{Origin: offsetToward(hit.Pos, hit.FaceNormal, r.Dir, hit.bias), Dir: r.Dir, start: closeBias(hit.bias)}
			passed += hit.T
			depth--
			continue
		}
		// The path scatters here, so the next ray is newly sampled.
		counted := emittersFound
		emittersFound = false
		if depth == 0 && query.filmSurface(&hit, r, throughput, bounces, environment, rng) {
			break
		}
		passed = 0
		if veiled {
			fogged = rt.fogAt(hit.Pos, mat)
			veil = 1 - fogged
			if !(mat.Transmission > 0) || mat.Unlit {
				addFog(rt.fog.Color.Scale(fogged))
			}
		}
		if mat.Unlit {
			// An unlit surface shows its color whatever lights it and ends the path. It lights nothing, as in the rasterizer: it is left out of the emissive table, and a path that has scattered diffusely gathers nothing from it.
			rt.rec.unlit(rt, &hit, tri)
			if !diffused && !haired {
				rt.rec.shows(rt, &hit, tri)
				if mat.ShaderGraph != nil {
					add(rt.evalShaderGraph(&hit, tri, r).Albedo)
				} else {
					add(rt.unlitRadiance(&hit, tri))
				}
			}
			break
		}
		backFace := dotRounded(tri.faceNormal, r.Dir) > 0
		if rt.links != nil {
			link.scatter(&hit, backFace && mat.Transmission > 0 && !mat.DoubleSided)
		}
		if !counted && mat.Emissive != (math3d.Vec3{}) && (!backFace || mat.DoubleSided) && !(rt.transmissiveShadows && shadowed) {
			tc := rt.hitTexCoord(&hit, tri)
			e := rt.emission(hit.MatIdx, &tc)
			rt.rec.emits(rt, hit.MatIdx, &tc)
			if depth == 0 || bsdfPdf == 0 {
				add(e)
			} else {
				add(e.Scale(powerHeuristic(bsdfPdf, rt.emissiveHitPdf(tri, mat, r.Dir, hit.T))))
			}
		}
		v := r.Dir.Scale(-1)
		n, fn := hit.Normal, hit.FaceNormal
		if mat.strand {
			// The rasterizer shades a fur ribbon through its strand's root normal alone, never flipping it toward the viewer or replacing it with the ribbon's face, and light reaches a strand from whichever side that root normal faces; a root facing away from v gets no direct light here, where the rasterizer clamps n·v (#4121). Intersect flipped the normal for a ribbon hit from behind; undo that.
			if backFace {
				n = n.Scale(-1)
			}
			fn = n
		} else if dotRounded(n, v) <= 0 {
			n = fn
		}
		// geomN is the shading normal before bevels and normal maps, which caustic photons are matched by.
		geomN := n
		if mat.BevelRadius > 0 {
			n = rt.bevelShadingNormal(&hit, tri, r, n, v)
		}
		if mat.Transmission > 0 && backFace && !mat.DoubleSided {
			// Inside a transmissive solid: a smooth or rough dielectric boundary back out, reflecting by exact Fresnel (all of it under total internal reflection).
			if mat.AttenuationDistance > 0 {
				throughput = mulVec3(throughput, volumeAbsorption(mat, hit.T))
			}
			rt.rec.inside(rt, &hit, tri, dotRounded(n, v), throughput)
			if depth >= bounces {
				if veiled {
					addFog(rt.fog.Color.Scale(fogged))
				}
				break
			}
			alpha := ggxAlpha(mat.Roughness)
			if ps != nil {
				alpha = max(alpha, ps.alphaFloor)
			}
			if veiled {
				var through float32
				if ps == nil || ps.available(transmissionBounce, diffused) {
					ior := effectiveIOR(mat.IOR)
					if mat.Dispersion > 0 && wave != 0 {
						ior = mat.iorAt(float64(wave))
					}
					spec := rt.specularLayerAt(&hit, tri)
					through = leavesGlass(&spec, n, fn, v, alpha, ior, rng)
				}
				addFog(rt.fog.Color.Scale(fogged * (1 - through)))
			}
			rng.open(setBSDF, 2)
			h := sampleGGXVisibleNormal(n, v, alpha, rng.float32(), rng.float32())
			ior := effectiveIOR(mat.IOR)
			if mat.Dispersion > 0 {
				// The wavelength decides whether this is total internal reflection, so it is drawn before the ray picks a side.
				var tint math3d.Vec3
				ior, tint = wave.disperse(mat, rng)
				throughput = mulVec3(throughput, tint)
			}
			var l math3d.Vec3
			rng.open(setFresnel, 1)
			spec := rt.specularLayerAt(&hit, tri)
			if reflects, tint := spec.boundary(v.Dot(h), 1/ior, ior); rng.float32() < reflects {
				l = reflectDir(v, h)
				if l.Dot(fn) <= 0 {
					break
				}
				throughput = mulVec3(throughput, tint)
				r = Ray{Origin: hit.Pos.Add(fn.Scale(hit.bias)), Dir: l, start: closeBias(hit.bias)}
				shadowed = false
				unveil()
			} else {
				t, ok := refractDir(v, h, ior)
				if !ok || t.Dot(fn) >= 0 {
					break
				}
				l = t
				r = Ray{Origin: hit.Pos.Sub(fn.Scale(hit.bias)), Dir: l, start: closeBias(hit.bias)}
				shadowed = shadowed || bsdfPdf > 0
			}
			query.leavesSolid(l, fn)
			rt.rec.leavesSolid(l, fn)
			if ps != nil && !ps.leaveSolid(n, v, l, alpha, ior, diffused) {
				break
			}
			throughput = throughput.Scale(smithG1Rounded(float32(math.Abs(float64(dotRounded(n, l)))), alpha))
			bsdfPdf = 0
			veil = 1
			continue
		}

		sp := rt.shade(&hit, tri, r, geomN)
		// emittersThroughGlass leaves out what a shader graph emits, but a shadow catcher's own light never includes it.
		if (!counted || rt.transmissiveShadows && rt.hasTransmissive && !(depth == 0 && query.lightsOnly())) && sp.hasEmissive && sp.emissive != (math3d.Vec3{}) && (!backFace || mat.DoubleSided) {
			add(sp.emissive)
		}
		if mat.occludesBase() {
			sp.base = rt.occludedBase(&hit, r, geomN, fn, sp.base, shadows)
		}
		sp.applyBevel(r, geomN, n)
		sm := mat
		if mat.Anisotropy.Strength != 0 || sp.metallic != mat.Metallic || sp.roughness != mat.Roughness || sp.clearcoat != mat.Clearcoat || sp.clearcoatRoughness != mat.ClearcoatRoughness || sp.transmission != mat.Transmission || sp.specular != mat.Specular || sp.iridescence != mat.Iridescence || sp.sheen != mat.Sheen || sp.subsurface != mat.Subsurface || sp.curvature != 0 {
			textured := *mat
			textured.tangent = rt.hitTangent(&hit)
			textured.curvature = sp.curvature
			textured.Metallic, textured.Roughness, textured.Transmission = sp.metallic, sp.roughness, sp.transmission
			textured.Clearcoat, textured.ClearcoatRoughness = sp.clearcoat, sp.clearcoatRoughness
			textured.Sheen, textured.Subsurface = sp.sheen, sp.subsurface
			textured.Specular, textured.Iridescence = sp.specular, sp.iridescence
			sm = &textured
		}
		// matte drops the glossy reflections of a surface that would only show them as a caustic.
		matte := false
		if ps != nil {
			sm = ps.widen(sm)
			matte = diffused && ps.noReflective
		}
		// A normal map's normal shades the glossy lobes through a microsurface of the perturbed facet and a tangent facet under n, so light sampling, BSDF sampling and MIS keep the energy a tilted normal's lobe would send below the triangle; the diffuse lobe shades with the normal bent until it reflects v above the triangle, as does every lobe of a normal too steep for the microsurface. Unperturbed normals stay as they were.
		edge := rt.terminatorAt(&hit, tri, geomN)
		var ms *microsurface
		if sp.n != n {
			if m, ok := newMicrosurface(sm, sp.base, n, fn, sp.n, v); ok && !matte {
				msBuf = m
				msBuf.bias = hit.bias
				msBuf.edge = edge
				ms = &msBuf
			} else {
				n = ensureValidReflection(fn, v, sp.n)
			}
		}
		useRandomWalk := false
		if rt.randomWalkSubsurface != nil && !(backFace && mat.unculled) {
			_, useRandomWalk = subsurfaceMFP(sm, &sp)
		}
		s := newSurfaceWithSubsurface(sm, sp.base, dotRounded(n, v), useRandomWalk)
		s.layer, s.bias, s.edge = link.layer, hit.bias, edge
		if matte {
			s.dropGlossy()
		}
		last := depth >= bounces || (ps != nil && ps.exhausted(&s, diffused))
		rt.rec.surface(&hit, &sp, &s, dotRounded(n, v), throughput, last)
		interreflected = depth > 0
		if veiled && mat.Transmission > 0 {
			// What shows through the glass brings the fog of its own distance, so the fog in front covers the rest: at the last vertex all but the sky it gathers, and everything when no refraction may follow.
			next, through := entersGlass(&s, &hit, n, fn, v, effectiveIOR(mat.IOR), rng)
			if last && through != (math3d.Vec3{}) && (!environment || !rt.sky.lightsSurfaces() || shadows.hidesSky(rt.bvh, next, false, fn)) {
				through = math3d.Vec3{}
			}
			if !last && ps != nil && !ps.available(transmissionBounce, diffused) {
				through = math3d.Vec3{}
			}
			addFog(mulVec3(rt.fog.Color, math3d.Vec3One().Sub(through)).Scale(fogged))
		}
		if rt.guide != nil {
			rt.guide.arrive(hit.Pos, &s, ms, last)
		}
		// The last vertex samples no further direction, so light sampling there carries the whole estimate, a microsurface's random walk included.
		lightCtx = makeLightTreeContext(hit.Pos, n, fn, &s, ms)
		add(rt.directLight(hit.Pos, n, fn, v, &s, ms, !last, blurred, rng, shadows))
		if rt.environment != nil && (!last || environment) {
			vertex = hit.Pos
			add(rt.environmentLight(hit.Pos, n, fn, v, &s, ms, sp.occlusion, last, ps.closed(last, diffused), rng, shadows))
		}
		if rt.causticMap != nil && (s.pDiffuse > 0 || (s.pSub > 0 && !s.randomWalkSub)) {
			interreflected = true
			add(rt.causticMap.gather(hit.Pos, geomN, n, fn, v, &s, ms))
			interreflected = depth > 0
		}
		rng.open(setBSDF, 3)
		if last {
			if s.randomWalkSub && s.ssEntry > 0 && s.pSub > 0 {
				rng.open(setBSDF, 2)
				if exit := rt.walkSubsurface(&hit, sm, &sp, geomN, n, fn, rng.float32(), rng.float32(), rng); exit.ok {
					rng.nextVertex()
					walkT := mulVec3(throughput, exit.weight.Scale(s.ssEntry))
					if isFiniteVec3(walkT) && (walkT.X >= 1e-4 || walkT.Y >= 1e-4 || walkT.Z >= 1e-4) {
						exitSurf := surface{lambertExit: true, pDiffuse: 1, layer: link.layer, bias: exit.bias, edge: exit.edge}
						addWalk := func(c math3d.Vec3, indirect bool) {
							c = mulVec3(walkT, c)
							if veiled {
								c = c.Scale(veil)
							}
							if ps != nil {
								c = ps.clamp(c, interreflected, diffused || indirect)
							} else if diffused || indirect {
								c = clampRadianceMax(c, maxIndirectClamp)
							}
							radiance = radiance.Add(c)
							rt.rec.added(c, interreflected)
						}
						addWalk(rt.directLight(exit.pos, exit.n, exit.fn, exit.n, &exitSurf, nil, false, blurred, rng, shadows), false)
						if rt.causticMap != nil {
							interreflected = true
							addWalk(rt.causticMap.gather(exit.pos, exit.geomN, exit.n, exit.fn, exit.n, &exitSurf, nil), false)
							interreflected = depth > 0
						}
						if environment && rt.sky.lightsSurfaces() {
							if rt.environment != nil {
								addWalk(rt.environmentLight(exit.pos, exit.n, exit.fn, exit.n, &exitSurf, nil, sp.occlusion, true, 0, rng, shadows), false)
							}
							rng.open(setBSDF, 2)
							exitDir := sampleCosineHemisphere(exit.n, rng.float32(), rng.float32())
							next := Ray{Origin: exit.pos.Add(exit.fn.Scale(exit.bias)), Dir: exitDir, start: closeBias(exit.bias)}
							if exitSurf.edge.over(exit.n, exit.fn, exitDir) && exitSurf.settle(rt.bvh, exit.pos, exit.n, exit.fn, &next) && !shadows.hidesSky(rt.bvh, next, true, exit.fn) {
								rt.rec.skyDiffused()
								w := rt.environment.weight(exit.pos, exitDir, exit.n.Dot(exitDir)*invPi)
								addWalk(rt.throughMedia(rt.sky.eval(exitDir).Scale(sp.occlusion*w), next, float32(math.Inf(1)), rng), rt.environment == nil)
							}
						}
					}
				}
				if environment && rt.sky.lightsSurfaces() {
					if rem := s.pDiffuse + s.pSpec + s.pCoat + s.pTrans; rem > 0 {
						rng.nextVertex()
						rng.open(setBSDF, 3)
						u := rng.float32() * rem
						u1, u2 := rng.float32(), rng.float32()
						if u < s.pTrans {
							h := sampleGGXVisibleNormal(n, v, s.alpha, u1, u2)
							ior := effectiveIOR(mat.IOR)
							if mat.Dispersion > 0 {
								var tint math3d.Vec3
								ior, tint = wave.disperse(mat, rng)
								throughput = mulVec3(throughput, tint)
							}
							if t, ok := refractDir(v, h, 1/ior); ok && t.Dot(fn) < 0 {
								next := Ray{Origin: hit.Pos.Sub(fn.Scale(hit.bias)), Dir: t, start: closeBias(hit.bias)}
								if !shadows.hidesSky(rt.bvh, next, false, fn) {
									w := s.transmissionWeight(v, h).Scale(smithG1Rounded(-n.Dot(t), s.alpha) / s.pTrans * rem)
									throughput = mulVec3(throughput, w)
									rt.rec.carries(transmissionPass)
									veil = 1
									rt.rec.sky()
									add(rt.throughMedia(rt.sky.eval(next.Dir), next, float32(math.Inf(1)), rng))
								}
							}
						} else {
							l, diffuse := s.sampleReflect(n, v, u-s.pTrans, u1, u2)
							if ndotl := n.Dot(l); ndotl > 0 && s.edge.over(n, fn, l) {
								if pdf := s.pdfReflect(n, v, l); pdf > 0 {
									next := Ray{Origin: hit.Pos.Add(fn.Scale(hit.bias)), Dir: l, start: closeBias(hit.bias)}
									out := s.edge.facing(n, fn, l)
									if s.settle(rt.bvh, hit.Pos, n, fn, &next) && !shadows.hidesSky(rt.bvh, next, diffuse, out) {
										throughput = mulVec3(throughput, s.evalReflect(n, v, l).Scale(ndotl/pdf*rem*sp.occlusion))
										diffused = diffused || (diffuse && rt.environment == nil)
										rt.rec.leaves(&s, nil, n, out, v, next.Dir, diffuse, false)
										rt.rec.sky()
										add(rt.throughMedia(rt.sky.eval(next.Dir).Scale(rt.environment.weight(hit.Pos, next.Dir, pdf/rem)), next, float32(math.Inf(1)), rng))
									}
								}
							}
						}
					}
				}
				break
			}
			if environment && rt.sky.lightsSurfaces() {
				// DirectOnly still counts the environment as direct light: one direction sampled from the lobes gathers the ambient term and the sky's image-based lighting if it escapes, and nothing if it hits geometry. Lights and emissive surfaces are never reached this way, so only the sky is weighted against light sampling, with EnvironmentSampling.
				if next, w, pdf, diffuse, refracted, ok := rt.scatterDispersed(&s, ms, &hit, mat, wave, n, fn, v, sp.occlusion, rng); ok && s.settle(rt.bvh, hit.Pos, n, fn, &next) {
					out := s.edge.facing(n, fn, next.Dir)
					if !shadows.hidesSky(rt.bvh, next, diffuse, out) {
						throughput = mulVec3(throughput, w)
						diffused = diffused || (diffuse && rt.environment == nil)
						rt.rec.leaves(&s, ms, n, out, v, next.Dir, diffuse, refracted)
						if pdf == 0 && next.Dir.Dot(out) < 0 {
							veil = 1
						}
						rt.rec.sky()
						add(rt.throughMedia(rt.sky.eval(next.Dir).Scale(rt.environment.weight(hit.Pos, next.Dir, pdf)), next, float32(math.Inf(1)), rng))
					}
				}
			}
			break
		}
		// lobeDiffuse is whether this vertex, not the path before it, scatters diffusely.
		var lobeDiffuse bool
		// walked is whether the path left the surface by a random walk under it.
		walked := false
		shadowed = shadowed || bsdfPdf > 0
		if rt.guide != nil && rt.guide.follows(throughput, rng) {
			next, w, pdf, diffuse, ok := rt.guide.sample(hit.Pos, n, fn, v, &s, ms, sp.occlusion, rng)
			if !ok || !s.settle(rt.bvh, hit.Pos, n, fn, &next) {
				break
			}
			throughput = mulVec3(throughput, w)
			r = next
			bsdfPdf = pdf
			diffused, lobeDiffuse = diffused || diffuse, diffuse
		} else if ms != nil {
			next, w, pdf, diffuse, ok := ms.sampleDispersed(&wave, mat, hit.Pos, fn, sp.occlusion, rng)
			if !ok || !s.settle(rt.bvh, hit.Pos, n, fn, &next) {
				break
			}
			throughput = mulVec3(throughput, w)
			r = next
			bsdfPdf = pdf
			diffused, lobeDiffuse = diffused || diffuse, diffuse
		} else if u, u1, u2 := rng.float32(), rng.float32(), rng.float32(); u < s.pTrans {
			// Refract into the surface through a GGX microfacet normal seen from v.
			h := sampleGGXVisibleNormal(n, v, s.alpha, u1, u2)
			ior := effectiveIOR(mat.IOR)
			if mat.Dispersion > 0 {
				var tint math3d.Vec3
				ior, tint = wave.disperse(mat, rng)
				throughput = mulVec3(throughput, tint)
			}
			t, ok := refractDir(v, h, 1/ior)
			if !ok || t.Dot(fn) >= 0 {
				break
			}
			w := s.transmissionWeight(v, h).Scale(smithG1Rounded(-n.Dot(t), s.alpha) / s.pTrans)
			throughput = mulVec3(throughput, w)
			r = Ray{Origin: hit.Pos.Sub(fn.Scale(hit.bias)), Dir: t, start: closeBias(hit.bias)}
			bsdfPdf = 0
		} else if s.randomWalkSub && s.pSub > 0 && u < s.pTrans+s.pSub {
			exit := rt.walkSubsurface(&hit, sm, &sp, geomN, n, fn, u1, u2, rng)
			if !exit.ok {
				break
			}
			throughput = mulVec3(throughput, exit.weight.Scale(s.ssEntry/s.pSub))
			if rt.guide != nil {
				throughput = rt.guide.walks(throughput)
			}
			if !isFiniteVec3(throughput) || (throughput.X < 1e-4 && throughput.Y < 1e-4 && throughput.Z < 1e-4 && (rt.guide == nil || rt.guide.spent(throughput))) {
				break
			}
			rng.nextVertex()
			exitSurf := surface{lambertExit: true, pDiffuse: 1, layer: link.layer, bias: exit.bias, edge: exit.edge}
			rt.rec.carries(diffusePass)
			walked = true
			lightCtx = makeLightTreeContext(exit.pos, exit.n, exit.fn, &exitSurf, nil)
			add(rt.directLight(exit.pos, exit.n, exit.fn, exit.n, &exitSurf, nil, true, blurred, rng, shadows))
			if rt.environment != nil {
				vertex = exit.pos
				add(rt.environmentLight(exit.pos, exit.n, exit.fn, exit.n, &exitSurf, nil, sp.occlusion, false, ps.closed(false, diffused), rng, shadows))
			}
			if rt.causticMap != nil {
				interreflected = true
				add(rt.causticMap.gather(exit.pos, exit.geomN, exit.n, exit.fn, exit.n, &exitSurf, nil))
				interreflected = depth > 0
			}
			rng.open(setBSDF, 2)
			exitDir := sampleCosineHemisphere(exit.n, rng.float32(), rng.float32())
			if !exitSurf.edge.over(exit.n, exit.fn, exitDir) {
				break
			}
			pdf := exit.n.Dot(exitDir) * invPi
			if !(pdf > 0) {
				break
			}
			throughput = throughput.Scale(sp.occlusion)
			r = Ray{Origin: exit.pos.Add(exit.fn.Scale(exit.bias)), Dir: exitDir, start: closeBias(exit.bias)}
			if !exitSurf.settle(rt.bvh, exit.pos, exit.n, exit.fn, &r) {
				break
			}
			bsdfPdf = pdf
			diffused, lobeDiffuse = true, true
		} else if s.pSub > 0 && !s.randomWalkSub {
			next, w, pdf, diffuse, ok := s.scatterSub(hit.Pos, n, fn, v, sp.occlusion, u-s.pTrans, u1, u2)
			if !ok || !s.settle(rt.bvh, hit.Pos, n, fn, &next) {
				break
			}
			throughput = mulVec3(throughput, w)
			r = next
			bsdfPdf = pdf
			diffused, lobeDiffuse = diffused || diffuse, diffuse
		} else {
			uReflect := u - s.pTrans
			if s.randomWalkSub {
				uReflect -= s.pSub
			}
			l, diffuse := s.sampleReflect(n, v, uReflect, u1, u2)
			ndotl := n.Dot(l)
			if ndotl <= 0 || !s.edge.over(n, fn, l) {
				break
			}
			pdf := s.pdfReflect(n, v, l)
			if !(pdf > 0) {
				break
			}
			throughput = mulVec3(throughput, s.evalReflect(n, v, l).Scale(ndotl/pdf*sp.occlusion))
			r = Ray{Origin: hit.Pos.Add(fn.Scale(hit.bias)), Dir: l, start: closeBias(hit.bias)}
			if !s.settle(rt.bvh, hit.Pos, n, fn, &r) {
				break
			}
			bsdfPdf = pdf
			diffused, lobeDiffuse = diffused || diffuse, diffuse
		}
		// Only a refraction goes on below the surface at no density; a microsurface's later bounces reflect at none.
		out := s.edge.facing(n, fn, r.Dir)
		shadowed = shadowed && bsdfPdf == 0 && r.Dir.Dot(out) < 0
		if walked {
			link.scattersWhole()
		} else {
			link.bounce(&s, ms, n, out, v, r.Dir, bsdfPdf, lobeDiffuse)
		}
		if veiled && bsdfPdf == 0 && r.Dir.Dot(out) < 0 {
			veil = 1
		} else {
			unveil()
		}
		blurred = blurred || (bsdfPdf > 0 && bsdfPdf < sharpPdf)
		if rt.guide != nil {
			throughput, bsdfPdf = rt.guide.leaves(r.Dir, n, bsdfPdf, throughput, radiance)
		}
		if throughput.X < 1e-4 && throughput.Y < 1e-4 && throughput.Z < 1e-4 && (rt.guide == nil || rt.guide.spent(throughput)) {
			break
		}
		query.leaves(lobeDiffuse, r.Dir, out)
		rt.rec.leaves(&s, ms, n, out, v, r.Dir, lobeDiffuse, bsdfPdf == 0)
		if ps != nil {
			kind := scatterKind(lobeDiffuse, r.Dir, out)
			lobePdf := bsdfPdf
			if rt.guide != nil {
				// The glossy filter judges the lobes, not how often the guide proposes a direction.
				lobePdf = rt.guide.lobes
			}
			if !ps.advance(kind, diffused, scatterPdf(kind, &s, ms, n, v, r.Dir, mat.IOR, lobePdf)) {
				if kind != transmissionBounce {
					if rt.links != nil {
						link.leave(r.Dir, bsdfPdf, false)
					}
					area, emitted := rt.exhaustedEmitters(r, bsdfPdf, shadows, &link, &lightCtx, rng)
					add(area)
					add(emitted)
				}
				break
			}
		}
	}
	return radiance
}

// maxEffectLayers bounds how many effect surfaces one camera path composites through.
const maxEffectLayers = 64

// compositeEffect blends effect surface hit, on triangle tri, into the path through add and throughput: its color is the unlit color plus emission for an unlit material, and otherwise the lights and emissive surfaces it reflects toward the ray plus its emission. A lighter blend adds that color times its alpha, a multiply blend multiplies the throughput by it, and a screen blend adds it and multiplies the throughput by one minus it, as the rasterizer's blend states combine a fragment with what is beneath. With veiled set the camera sees it through the fog, which mixes into that color and goes through addFog.
func (rt *rayTracer) compositeEffect(hit *Hit, tri *bvhTriangle, r Ray, rng *texelRNG, throughput *math3d.Vec3, add, addFog func(math3d.Vec3), veiled bool, query *rayQuery, ps *pathState, diffused bool) {
	mat := &rt.materials[hit.MatIdx]
	tc := rt.hitTexCoord(hit, tri)
	var c math3d.Vec3
	if mat.Unlit {
		c = rt.texturedBase(hit, tri, &tc).Add(rt.emission(hit.MatIdx, &tc))
		rt.rec.shows(rt, hit, tri)
	} else {
		v := r.Dir.Scale(-1)
		n, fn := hit.Normal, hit.FaceNormal
		if n.Dot(v) <= 0 {
			n = fn
		}
		sp := rt.shade(hit, tri, r, n)
		if mat.occludesBase() {
			sp.base = rt.occludedBase(hit, r, n, fn, sp.base, query)
		}
		if mat.BevelRadius > 0 {
			sp.applyBevel(r, n, rt.bevelShadingNormal(hit, tri, r, n, v))
		}
		sm := *mat
		sm.tangent = rt.hitTangent(hit)
		sm.Metallic, sm.Roughness, sm.Transmission = sp.metallic, sp.roughness, sp.transmission
		sm.Sheen, sm.Subsurface, sm.curvature = sp.sheen, sp.subsurface, sp.curvature
		if ps != nil {
			sm = *ps.widen(&sm)
		}
		sm.Specular, sm.Iridescence = sp.specular, sp.iridescence
		s := newSurface(&sm, sp.base, sp.n.Dot(v))
		s.layer, s.bias, s.edge = rt.links.layer(hit.MatIdx), hit.bias, rt.terminatorAt(hit, tri, n)
		if diffused && ps != nil && ps.noReflective {
			s.dropGlossy()
		}
		c = rt.directLight(hit.Pos, sp.n, fn, v, &s, nil, false, false, rng, query).Add(rt.emission(hit.MatIdx, &tc))
		rt.rec.emits(rt, hit.MatIdx, &tc)
		rt.rec.effect(rt, hit, tri, &tc, &s, sp.n.Dot(v), *throughput)
	}
	var fog math3d.Vec3
	if veiled {
		k := rt.fogAt(hit.Pos, mat)
		c, fog = c.Scale(1-k), rt.fog.Color.Scale(k)
	}
	if mat.overlay {
		// A label or sprite: over blending by its alpha.
		a := mat.Alpha
		if cm := rt.mapsFor(hit.MatIdx); cm != nil {
			a = cm.opacity(&tc, cm.vertexColor(&rt.triData, tri.origIdx, 1-hit.U-hit.V, hit.U, hit.V).W)
		}
		a = math3d.Clamp(a, 0, 1)
		add(c.Scale(a))
		*throughput = throughput.Scale(1 - a)
		return
	}
	switch mat.Blend {
	case scenemodel.MaterialBlendAdd:
		a := mat.Alpha
		if cm := rt.mapsFor(hit.MatIdx); cm != nil {
			a = cm.opacity(&tc, cm.vertexColor(&rt.triData, tri.origIdx, 1-hit.U-hit.V, hit.U, hit.V).W)
		}
		add(c.Scale(math3d.Clamp(a, 0, 1)))
		addFog(fog.Scale(math3d.Clamp(a, 0, 1)))
	case scenemodel.MaterialBlendMultiply:
		rt.rec.discard()
		*throughput = mulVec3(*throughput, c.Add(fog))
	case scenemodel.MaterialBlendScreen:
		add(c)
		addFog(fog)
		c = c.Add(fog)
		*throughput = mulVec3(*throughput, math3d.Vec3{X: max(1-c.X, 0), Y: max(1-c.Y, 0), Z: max(1-c.Z, 0)})
	}
}

// scatter samples the direction a path leaves a front-face hit in, from ms when the hit is normal-mapped and otherwise from s's lobes, as cameraRadiance's bounce does inline (moving that copy here changes how the compiler fuses its arithmetic, and so the bits of every render): refracted through a GGX microfacet normal with probability pTrans, otherwise reflected. It returns the ray, the throughput weight (occlusion scales reflected light), the solid-angle density it was drawn with (0 for a refraction, and for a microsurface's walk that has none) and whether the lobe was diffuse; it reports false when the direction does not leave the surface on the sampled side.
func (rt *rayTracer) scatter(s *surface, ms *microsurface, hit *Hit, mat *Material, n, fn, v math3d.Vec3, occlusion float32, rng *texelRNG) (Ray, math3d.Vec3, float32, bool, bool) {
	if ms != nil {
		next, w, pdf, diffuse, ok := ms.sample(hit.Pos, fn, mat.IOR, occlusion, rng)
		return next, w, pdf, diffuse, ok
	}
	u := rng.float32()
	u1, u2 := rng.float32(), rng.float32()
	if u < s.pTrans {
		// Refract into the surface through a GGX microfacet normal seen from v.
		h := sampleGGXVisibleNormal(n, v, s.alpha, u1, u2)
		t, ok := refractDir(v, h, 1/effectiveIOR(mat.IOR))
		if !ok || t.Dot(fn) >= 0 {
			return Ray{}, math3d.Vec3{}, 0, false, false
		}
		w := s.transmissionWeight(v, h).Scale(smithG1(-n.Dot(t), s.alpha) / s.pTrans)
		return Ray{Origin: hit.Pos.Sub(fn.Scale(hit.bias)), Dir: t, start: closeBias(hit.bias)}, w, 0, false, true
	}
	if s.pSub > 0 {
		next, w, pdf, diffuse, ok := s.scatterSub(hit.Pos, n, fn, v, occlusion, u-s.pTrans, u1, u2)
		return next, w, pdf, diffuse, ok
	}
	l, diffuse := s.sampleReflect(n, v, u-s.pTrans, u1, u2)
	ndotl := n.Dot(l)
	if ndotl <= 0 || !s.edge.over(n, fn, l) {
		return Ray{}, math3d.Vec3{}, 0, false, false
	}
	pdf := s.pdfReflect(n, v, l)
	if !(pdf > 0) {
		return Ray{}, math3d.Vec3{}, 0, false, false
	}
	return Ray{Origin: hit.Pos.Add(fn.Scale(hit.bias)), Dir: l, start: closeBias(hit.bias)}, s.evalReflect(n, v, l).Scale(ndotl / pdf * occlusion), pdf, diffuse, true
}

// directLight returns the radiance toward v that the lights and emissive surfaces reflect at pos through s's reflection lobes, or through microsurface ms when it is not nil (n is then the unperturbed normal), whose random walk it adds for punctual lights and, when mis is not set, for every light, since no continued path reaches those: punctual lights exactly, or with blurred one of the lamps if there are enough of them (see lampPick), and one sample of each area light and of the emissive surfaces, weighted against BSDF sampling by the power heuristic when mis is set (the path goes on from pos).
func (rt *rayTracer) directLight(pos, n, fn, v math3d.Vec3, s *surface, ms *microsurface, mis, blurred bool, rng *texelRNG, query *rayQuery) math3d.Vec3 {
	weight := func(lightPdf, bsdfPdf float32, l math3d.Vec3) float32 {
		if !mis {
			return 1
		}
		if rt.guide != nil {
			bsdfPdf = rt.guide.mixed(bsdfPdf, l)
		}
		return powerHeuristic(lightPdf, bsdfPdf)
	}
	// msEval returns ms's BSDF times l's cosine. For a light no continued path can reach (full), it adds walkEvalCos over one random walk, drawn the first time a light needs it, since sample's walk is the only other estimate of the glossy light that reflects downward off wp first.
	var walkBuf [maxMicrosurfaceBounces]walkVertex
	var walk []walkVertex
	walked := false
	msEval := func(l math3d.Vec3, full bool) math3d.Vec3 {
		f := ms.evalCos(l)
		if !full {
			return f
		}
		if !walked {
			walk, walked = walkBuf[:ms.walk(rng, &walkBuf)], true
		}
		return f.Add(ms.walkEvalCos(walk, l))
	}
	outside := func(l math3d.Vec3) bool { return s.edge.over(n, fn, l) }
	// lit returns the cosine of l to n, or with ms to the larger of n and the diffuse lobe's normal, whichever lets a lobe catch it.
	lit := func(l math3d.Vec3) float32 {
		if ms != nil {
			return max(n.Dot(l), ms.nd.Dot(l))
		}
		return n.Dot(l)
	}
	// sub marks a surface with a wrapped/thin subsurface lobe, which also catches light from below it (see surface.evalCos); its lobes are evaluated with the cosine included and its shadow rays leave from the side the light is on. Random-walk subsurface is evaluated volumetrically instead.
	sub := ms == nil && s.pSub > 0 && !s.randomWalkSub
	var out math3d.Vec3
	origin := pos.Add(fn.Scale(s.bias))
	var batch *directBatch
	if query != nil && query.batch != nil {
		batch = query.batch
		batch.lights = batch.lights[:0]
		batch.origin, batch.n, batch.v, batch.mat, batch.start = origin, n, v, s.pbr, closeBias(s.bias)
		batch.mapped = ms != nil
		batch.extended = batch.mapped || needsOpticalBRDF(s.pbr)
		if batch.mapped {
			if batch.micro == nil {
				batch.micro = new(microLighting)
			}
			m := batch.micro
			m.wp, m.wt, m.nd, m.vt = ms.wp, ms.wt, ms.nd, ms.vt
			m.cosP, m.tanP, m.share = ms.cosP, ms.tanP, ms.lambdaP
			m.pending = false
		}
		batch.sub = sub
		if batch.extended && !batch.mapped {
			batch.fn, batch.back, batch.ss, batch.wrap = fn, pos.Sub(fn.Scale(s.bias)), s.ss, s.ssWrap
		}
	}
	// Generate a candidate walk on a copy of the stream. Only a visible full-light sample consumes it. Resolve pending visibility before the next area draw so blocked lights cannot shift the random sequence.
	flush := func() {
		if batch == nil || len(batch.lights) == 0 {
			return
		}
		var candidate texelRNG
		if ms != nil {
			m := batch.micro
			m.count = 0
			if m.pending {
				if walked {
					m.count = copy(m.vertices[:], walk)
				} else {
					candidate = *rng
					m.count = ms.walk(&candidate, &m.vertices)
				}
			}
		}
		query.trace(Ray{}, -2, 0, lightingRay)
		if ms != nil {
			m := batch.micro
			if m.retry {
				batch.result = math3d.Vec3{}
				for _, sample := range batch.lights {
					if !rt.bvh.Occluded(Ray{Origin: origin, Dir: sample.dir}, closeBias(s.bias), sample.limit) {
						batch.result = batch.result.Add(mulVec3(msEval(sample.dir, sample.full), sample.weight))
					}
				}
			} else if !walked && m.consumed {
				*rng = candidate
				walk = m.vertices[:m.count]
				walked = true
			}
			m.pending = false
		}
		out = out.Add(batch.result)
		batch.lights = batch.lights[:0]
	}
	// reaches returns the cosine a light from l is weighed by, and whether some lobe catches it.
	reaches := func(l math3d.Vec3) (float32, bool) {
		if sub && batch != nil {
			// Do not evaluate the full BRDF on the CPU just to reject directions outside the lobes.
			cosine, side := n.Dot(l), fn.Dot(l)
			return 1, (cosine > 0 && outside(l)) || (s.ssWrap >= 0 && cosine > -s.ssWrap) || (s.ssWrap < 0 && cosine < 0 && side < 0)
		}
		if sub {
			return 1, s.evalCos(n, fn, v, l) != (math3d.Vec3{})
		}
		ndotl := lit(l)
		return ndotl, ndotl > 0 && outside(l)
	}
	// packs reports whether the batch can take a light from l: one whose shadow ray leaves the triangle, on the side that tells the shader which lobes catch it, and keeps its highlight. The others are traced and shaded here.
	packs := func(l math3d.Vec3, lifted bool, light *StaticLight) bool {
		if batch == nil {
			return false
		}
		if !lifted && light.SpecularCut == 0 && !(sub && s.edge.curved && n.Dot(l) > 0 && outside(l) != (l.Dot(fn) > 0)) {
			return true
		}
		if ms != nil && !walked && batch.micro.pending {
			flush()
		}
		return false
	}
	// uncut returns what l's SpecularCut leaves of f, the light s scatters from direction dir.
	uncut := func(f math3d.Vec3, l *StaticLight, dir math3d.Vec3) math3d.Vec3 {
		switch {
		case l.SpecularCut == 0:
			return f
		case ms != nil:
			return mulVec3(f, uncutShare(l.SpecularCut, ms.diffuseShare(f, dir)))
		}
		return mulVec3(f, uncutShare(l.SpecularCut, s.diffuseShare(n, fn, v, dir)))
	}
	evalLight := func(i int, pmf float32) {
		if !rt.links.illuminates(i, s.layer) {
			return
		}
		l := &rt.lights[i]
		if l.hasExtent() {
			if ms != nil && batch != nil && !walked && batch.micro.pending {
				flush()
			}
			rng.open(setLight+sampleSet(i), 2)
			as, ok := rt.sampleExtentLight(i, pos, rng)
			if !ok {
				return
			}
			ndotl, ok := reaches(as.toLight)
			if !ok {
				return
			}
			shadow, limit, lifted, ok := s.shadowRay(rt.bvh, pos, n, fn, as.toLight, shadowReach(as.dist, s.bias))
			if !ok {
				return
			}
			if packs(as.toLight, lifted, l) {
				lightPdf := as.distSq / (as.area * as.cosEmit)
				if pmf != 1 {
					lightPdf *= pmf
				}
				var pdf float32
				if ms != nil {
					pdf = ms.pdf(as.toLight)
					ndotl = 1
				} else if sub {
					pdf = s.pdf(n, v, as.toLight)
				} else {
					pdf = s.pdfReflect(n, v, as.toLight)
				}
				k := l.Intensity * as.window * ndotl * as.cosEmit / max(as.distSq, 1e-4) * weight(lightPdf, pdf, as.toLight)
				if pmf != 1 {
					k /= pmf
				}
				lc := l.Color.Scale(k)
				if as.tinted {
					lc = mulVec3(lc, as.tint)
				}
				batch.add(as.toLight, limit, lc, ms != nil && !mis)
				return
			}
			vis, lit := rt.shadowVisibility(query, shadow, shadow.start, limit, false, i, rng)
			if !lit {
				return
			}
			// Point density 1 / area turns into solid angle as d^2 / (area * cos(emitter)), and radiance is Intensity / area, so area cancels.
			lightPdf := as.distSq / (as.area * as.cosEmit)
			if pmf != 1 {
				lightPdf *= pmf
			}
			var f math3d.Vec3
			var bsdfPdf float32
			if ms != nil {
				f, bsdfPdf, ndotl = msEval(as.toLight, !mis), ms.pdf(as.toLight), 1
			} else if sub {
				bsdfPdf, f = s.pdf(n, v, as.toLight), s.evalCos(n, fn, v, as.toLight)
			} else {
				bsdfPdf, f = s.pdfReflect(n, v, as.toLight), s.evalReflect(n, v, as.toLight)
			}
			f = uncut(f, l, as.toLight)
			w := weight(lightPdf, bsdfPdf, as.toLight)
			k := l.Intensity * as.window * ndotl * as.cosEmit / max(as.distSq, 1e-4) * w
			if pmf != 1 {
				k /= pmf
			}
			lc := l.Color.Scale(k)
			if as.tinted {
				lc = mulVec3(lc, as.tint)
			}
			if vis != math3d.Vec3One() {
				lc = mulVec3(lc, vis)
			}
			out = out.Add(mulVec3(f, lc))
			rt.rec.sampled(i, f, lc, l.SpecularCut, n, fn, v, as.toLight, s, ms)
			return
		}
		toLight, atten, maxT, ok := punctualLight(l, pos, s.bias)
		if l.Kind == LightDirectional && l.Angle > 0 {
			if ms != nil && batch != nil && !walked && batch.micro.pending {
				flush()
			}
			rng.open(setLight+sampleSet(i), 2)
			toLight, ok = sampleSunLight(l, rng)
			atten, maxT = 1, float32(math.Inf(1))
		}
		if !ok {
			return
		}
		ndotl, ok := reaches(toLight)
		if !ok {
			return
		}
		cookie, hasCookie := rt.evalSpotCookie(i, pos)
		if hasCookie && !(cookie.X > 0 || cookie.Y > 0 || cookie.Z > 0) {
			return
		}
		shadow, maxT, lifted, ok := s.shadowRay(rt.bvh, pos, n, fn, toLight, maxT)
		if !ok {
			return
		}
		if packs(toLight, lifted, l) {
			if ms != nil {
				ndotl = 1
			}
			scale := l.Intensity * atten * ndotl
			if pmf != 1 {
				scale /= pmf
			}
			w := l.Color.Scale(scale)
			if hasCookie {
				w = mulVec3(w, cookie)
			}
			batch.add(toLight, maxT, w, ms != nil)
			return
		}
		vis, lit := rt.shadowVisibility(query, shadow, shadow.start, maxT, true, i, rng)
		if !lit {
			return
		}
		var f math3d.Vec3
		if ms != nil {
			// No sampled direction ever hits a punctual light, so it takes the walk's share too.
			f, ndotl = msEval(toLight, true), 1
		} else if sub {
			f = s.evalCos(n, fn, v, toLight)
		} else {
			f = s.evalReflect(n, v, toLight)
		}
		f = uncut(f, l, toLight)
		scale := l.Intensity * atten * ndotl
		if pmf != 1 {
			scale /= pmf
		}
		lc := l.Color.Scale(scale)
		if hasCookie {
			lc = mulVec3(lc, cookie)
		}
		if vis != math3d.Vec3One() {
			lc = mulVec3(lc, vis)
		}
		out = out.Add(mulVec3(f, lc))
		rt.rec.sampled(i, f, lc, l.SpecularCut, n, fn, v, toLight, s, ms)
	}
	// lampGives returns what lamp i would bring from here if nothing stood before it, or 0 for another light and a lamp out of reach.
	lampGives := func(i int) float32 {
		l := &rt.lights[i]
		if !l.isLamp() || !rt.links.illuminates(i, s.layer) {
			return 0
		}
		toLight, atten, _, ok := punctualLight(l, pos, s.bias)
		if !ok {
			return 0
		}
		ndotl, ok := reaches(toLight)
		if !ok {
			return 0
		}
		var f math3d.Vec3
		switch {
		case ms != nil:
			f, ndotl = ms.evalCos(toLight), 1
		case sub:
			f = s.evalCos(n, fn, v, toLight)
		default:
			f = s.evalReflect(n, v, toLight)
		}
		f = uncut(f, l, toLight)
		if ms != nil {
			// The walk of evalLight can bring a little where this brings nothing.
			f = f.Add(math3d.Vec3{X: 1e-4, Y: 1e-4, Z: 1e-4})
		}
		brings := mulVec3(f, l.Color.Scale(l.Intensity*atten*ndotl))
		if cookie, ok := rt.evalSpotCookie(i, pos); ok {
			brings = mulVec3(brings, cookie)
		}
		return max(brings.X, brings.Y, brings.Z)
	}
	if rt.lightTree != nil {
		for _, i := range rt.lightTree.distant {
			evalLight(i, 1)
		}
		if ms != nil && batch != nil && !walked && batch.micro.pending {
			flush()
		}
		ctx := makeLightTreeContext(pos, n, fn, s, ms)
		rng.open(setLightTree, 1)
		if i, pmf, ok := rt.lightTree.sample(&ctx, rng.float32()); ok {
			evalLight(i, pmf)
		}
	} else {
		picked, pmf := -1, float32(1)
		pick := blurred && rt.picks
		if pick {
			rng.open(setLightTree, 1)
			lamps := newLampPick(rng.float32())
			for i := range rt.lights {
				if gives := lampGives(i); gives > 0 {
					lamps.offer(i, gives)
				}
			}
			if lamps.lamp >= 0 {
				picked, pmf = lamps.lamp, lamps.pmf()
			}
		}
		for i := range rt.lights {
			switch {
			case !pick || !rt.lights[i].isLamp():
				evalLight(i, 1)
			case i == picked:
				evalLight(i, pmf)
			}
		}
	}
	flush()
	if len(rt.emissives) > 0 {
		rng.open(setEmissive, 3)
		et, tri, q, b1, b2 := rt.pickEmissive(rng)
		delta := q.Sub(pos)
		distSq := delta.LenSq()
		if distSq < 1e-6 {
			return out
		}
		dist := float32(math.Sqrt(float64(distSq)))
		lDir := delta.Scale(1 / dist)
		ndotl, ok := reaches(lDir)
		cosEmit := -tri.faceNormal.Dot(lDir)
		if tri.doubleSided {
			cosEmit = float32(math.Abs(float64(cosEmit)))
		}
		if !ok || cosEmit <= 0 {
			return out
		}
		vis := math3d.Vec3One()
		if maxT := tri.emitterReach(dist, s.bias); maxT > 0 {
			shadow, maxT, _, lit := s.shadowRay(rt.bvh, pos, n, fn, lDir, maxT)
			if !lit {
				return out
			}
			vis, lit = rt.shadowVisibility(query, shadow, shadow.start, maxT, false, -1, rng)
			if !lit || rt.ownBody(shadow, maxT, tri.matIdx) {
				return out
			}
		}
		pdfA := max(et.pdfA, 1e-12)
		lightPdf := pdfA * distSq / cosEmit
		var f math3d.Vec3
		var bsdfPdf float32
		if ms != nil {
			f, bsdfPdf, ndotl = msEval(lDir, !mis), ms.pdf(lDir), 1
		} else if sub {
			bsdfPdf, f = s.pdf(n, v, lDir), s.evalCos(n, fn, v, lDir)
		} else {
			bsdfPdf, f = s.pdfReflect(n, v, lDir), s.evalReflect(n, v, lDir)
		}
		if tri.hidden != 0 {
			f = seenLobes(f, tri.hidden, n, v, lDir, s, ms, sub)
		}
		w := weight(lightPdf, bsdfPdf, lDir)
		k := ndotl * cosEmit / max(distSq, 1e-4) / pdfA * w
		em := rt.emissionOn(tri, b1, b2).Scale(k)
		if vis != math3d.Vec3One() {
			em = mulVec3(em, vis)
		}
		out = out.Add(clampRadiance(mulVec3(f, em)))
		rt.rec.sampledEmitter(tri, f, em, n, fn, v, lDir, s, ms)
	}
	return out
}

// emissiveHitPdf returns the solid-angle density with which directLight would have sampled the point at distance t along dir on emissive triangle tri.
func (rt *rayTracer) emissiveHitPdf(tri *bvhTriangle, mat *Material, dir math3d.Vec3, t float32) float32 {
	if rt.totalEmissiveFlux <= 0 {
		return 0
	}
	lum := luminance(mat.Emissive)
	if !(lum > 1e-6) || !(tri.area > 1e-8) {
		return 0
	}
	cosEmit := float32(math.Abs(float64(tri.faceNormal.Dot(dir))))
	if cosEmit <= 1e-6 {
		return 0
	}
	if rt.motion != nil {
		lum *= rt.motion.emitterScale(tri)
	}
	return lum / rt.totalEmissiveFlux * t * t / cosEmit
}

// emittersAlong returns the radiance of the area lights and of the emissive surface that sampled ray r reaches before far as shadow rays see the scene (see BVH.intersectShadow), each weighted against directLight's sampling of them by the power heuristic with bsdfPdf, the density r was sampled with.
func (rt *rayTracer) emittersAlong(r Ray, far, bsdfPdf float32, query *rayQuery, link *linkPath, lightCtx *lightTreeContext) (area, emitted math3d.Vec3) {
	if query.seen() != 0 {
		return rt.seenEmitters(r, far, bsdfPdf, query, link, lightCtx)
	}
	var hit Hit
	var ok bool
	if query != nil {
		hit, ok = query.trace(r, r.start, min(far, math.MaxFloat32), emitterRay)
	} else {
		hit, ok = rt.bvh.intersectShadow(r, r.start, far)
	}
	tMax := far
	if ok {
		tMax = hit.T
	}
	area = rt.areaLightsAlong(r, tMax, bsdfPdf, link, lightCtx).Add(rt.shapedLightsAlong(r, 0, tMax, bsdfPdf, link, lightCtx))
	if !ok || query.stopped() || hit.curve != 0 {
		return area, emitted
	}
	mat := &rt.materials[hit.MatIdx]
	tri := rt.triangle(hit.TriIdx)
	if mat.Unlit || mat.Emissive == (math3d.Vec3{}) || (tri.faceNormal.Dot(r.Dir) > 0 && !mat.DoubleSided) {
		return area, emitted
	}
	tc := rt.hitTexCoord(&hit, tri)
	rt.rec.reachesEmitter(hit.MatIdx, math3d.Vec3One(), math3d.Vec3One())
	return area, rt.emission(hit.MatIdx, &tc).Scale(powerHeuristic(bsdfPdf, rt.emissiveHitPdf(tri, mat, r.Dir, hit.T)))
}

// areaLightAlong evaluates a single full-spread area light along r before tMax, weighted by MIS with selection probability pmf.
func areaLightAlong(l *StaticLight, r Ray, tMax, bsdfPdf, pmf float32) (math3d.Vec3, float32) {
	dir, right := areaLightAxes(l.Direction, l.Right)
	cosEmit := -dir.Dot(r.Dir)
	if cosEmit <= 1e-6 {
		return math3d.Vec3{}, 0
	}
	t := l.Position.Sub(r.Origin).Dot(dir) / dir.Dot(r.Dir)
	if !(t > 0) || t >= tMax {
		return math3d.Vec3{}, 0
	}
	p := r.Origin.Add(r.Dir.Scale(t))
	rel := p.Sub(l.Position)
	up := right.Cross(dir)
	if !l.areaContains(rel.Dot(right), rel.Dot(up)) {
		return math3d.Vec3{}, 0
	}
	window := float32(1)
	if l.Range > 0 {
		// The rasterizer's window at the closest point of the shape to the shaded point, which is where the ray started.
		o := r.Origin.Sub(l.Position)
		cu, cv := l.areaClosest(o.Dot(right), o.Dot(up))
		closest := l.Position.Add(right.Scale(cu)).Add(up.Scale(cv))
		ratio := closest.Sub(r.Origin).Len() / l.Range
		ratio2 := ratio * ratio
		w := math3d.Clamp(1-ratio2*ratio2, 0, 1)
		window = w * w
	}
	w := float32(1)
	if bsdfPdf > 0 {
		w = powerHeuristic(bsdfPdf, t*t/(l.areaSize()*cosEmit)*pmf)
	}
	k := l.Intensity / l.areaSize() * window * w
	return l.Color.Scale(k), k
}

// areaLightsAlong returns the radiance of the area lights with the full Spread whose emitting face ray r reaches before tMax and link does not skip, weighted against directLight's sampling of them by the power heuristic when bsdfPdf is the density r was sampled with.
func (rt *rayTracer) areaLightsAlong(r Ray, tMax, bsdfPdf float32, link *linkPath, lightCtx *lightTreeContext) math3d.Vec3 {
	var out math3d.Vec3
	if rt.lightTree != nil && !rt.lightTree.hasExtentLights {
		return out
	}
	for i := range rt.lights {
		l := &rt.lights[i]
		if l.Kind != LightArea || l.narrowed() || l.Intensity <= 0 || !(l.Width > 0) || !(l.Height > 0) || link.skips(i, l) {
			continue
		}
		pmf := float32(1)
		if bsdfPdf > 0 {
			pmf = rt.lightTreePMF(i, lightCtx)
		}
		c, k := areaLightAlong(l, r, tMax, bsdfPdf, pmf)
		if k > 0 {
			out = out.Add(link.cut(c, l))
			rt.rec.reaches(i, link.cut(l.Color, l), k)
		}
	}
	return out
}

// cameraLens measures pixel steps in the actual projection, including asymmetric crops. Each sampled ray meets its pinhole ray on the focus plane.
type cameraLens struct {
	enabled              bool
	eye, forward, dx, dy math3d.Vec3
	focus                float32
	polygon              lensPolygon
	// panorama makes the rays of a panoramic camera, lens included, in place of all of the above.
	panorama *panoramaCamera
}

func newCameraLens(cam *scene3d.Camera, inv math3d.Mat4, opts CameraRenderOptions) cameraLens {
	if opts.Panorama.Kind != PanoramaNone {
		return cameraLens{panorama: newPanoramaCamera(cam, opts)}
	}
	d := opts.DepthOfField
	if d == nil || (d.MaxBlurRadius == 0 && d.LensBlur == 0) {
		return cameraLens{}
	}
	fwd := cam.Forward()
	center := inv.TransformPoint(math3d.Vec3{})
	near := center.Sub(cam.Pos).Dot(fwd)
	if d.FocusDistance <= near {
		return cameraLens{}
	}
	// Calibrate the aperture so a subject one focus range behind the focal plane has the authored blur radius.
	scale := d.MaxBlurRadius * (d.FocusDistance - near) / d.FocusRange
	if d.LensBlur > 0 && cam.Projection.Kind == scene3d.ProjectionPerspective {
		// A thin lens: calibrate the aperture so a subject at infinity blurs by LensBlur of the frame height.
		scale = d.LensBlur * float32(opts.Height) * (d.FocusDistance - near) / near
	} else if cam.Projection.Kind == scene3d.ProjectionPerspective {
		scale *= (d.FocusDistance + d.FocusRange) / near
	}
	lens := cameraLens{enabled: true, eye: cam.Pos, forward: fwd, focus: d.FocusDistance,
		dx: inv.TransformPoint(math3d.Vec3{X: 1}).Sub(center).Scale(2 * scale / float32(opts.Width)),
		dy: inv.TransformPoint(math3d.Vec3{Y: 1}).Sub(center).Scale(2 * scale / float32(opts.Height))}
	opts.Aperture.apply(&lens)
	return lens
}

func (l *cameraLens) sample(r Ray, rng *texelRNG) Ray {
	dist := (l.focus - r.Origin.Sub(l.eye).Dot(l.forward)) / r.Dir.Dot(l.forward)
	radius := float32(math.Sqrt(float64(rng.float32())))
	s, c := l.polygon.rim(float64(rng.float32()))
	offset := l.dx.Scale(radius * float32(c)).Add(l.dy.Scale(radius * float32(s)))
	return Ray{Origin: r.Origin.Add(offset), Dir: r.Dir.Scale(dist).Sub(offset).Norm()}
}
