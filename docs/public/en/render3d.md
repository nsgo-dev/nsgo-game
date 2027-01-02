---
title: render3d
description: Draw PBR meshes with lights, shadows, sky, fog, particles and post-processing.
group: 3D & Real-Time
order: 97
---

`game/render3d` provides mesh buffers, textures and samplers, metallic-roughness PBR materials, directional, spot and point light shadow maps, camera uniforms, offscreen render-to-texture cameras and multi-viewport split-screen rendering, distance and height fog, and an HDR render target with a tone-mapping pass for the NSGo GPU view alongside the GPU-agnostic, zero-steady-state-allocation CPU 3D render pipeline and developer tools: frustum culling, opaque/transparent draw sorting, automatic instancing, LOD selection with hysteresis, camera-facing billboards and 3D ribbon trails, 3D debug wireframes and transform gizmos, frame profiling, and mobile/desktop GPU budgets.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/render3d"
```

All matrices, bounding boxes, rays, and frustums follow [math3d](math3d.md) conventions. To composite 2D sprite batches and screen-space layers over a 3D `gpu.View`, see [`Overlay3D` in `game/scene`](scene.md#2d-layers-over-a-3d-view-overlay3d).

## Frustum culling, draw sorting, instancing, and LOD (`Queue`)

Reuse a `Queue` across frames and pass your frame's `[]DrawItem` into `Queue.Build(viewProj, camPos, items)`:

```go
queue := &render3d.Queue{
	LODHysteresis: 0.1, // 10% deadband prevents LOD popping at thresholds
}

plan := queue.Build(cam.ViewProj(), cam.Pos, drawItems)

// 1. Submit instanced opaque batches (contiguous Mat4 transform slices):
for _, batch := range plan.Batches {
	submitInstanced(batch.PipelineID, batch.MaterialID, batch.MeshID, batch.Transforms)
}
// 2. Submit transparent draws strictly back-to-front:
for _, draw := range plan.Transparent {
	submitDraw(draw)
}
```

In one allocation-free steady-state pass, `Queue.Build` performs:

1. **Frustum culling**: extracts six planes via `math3d.FrustumFromMat4NO` and skips off-screen `WorldBounds`. The `[-1, 1]` form is exact for OpenGL-style projections (`math3d.PerspectiveNO`, `math3d.OrthoNO`) and conservative for `[0, 1]` ones, so one queue serves both; `Queue.FrustumNO` is kept for source compatibility and ignored.
2. **Occlusion culling** (optional): when `Queue.Occluder` is set, frustum-visible items whose `WorldBounds` fail `OcclusionBuffer.TestAABB` are skipped and counted in `RenderStats.Occluded`. See [Occlusion culling](#occlusion-culling-occlusionbuffer).
3. **LOD selection with hysteresis & Bayer cross-fade**: evaluates each item's `LODs` (`[]LODLevel`, finest to coarsest) using distance and `ProjectScreenRatio`, remembering the prior LOD per `DrawItem.ID` (`SelectLOD`); an item whose selected level is `Hidden` is culled, or draws only the other level's share while cross-fading, and one hidden at level 0 casts no shadow. Call `queue.ResetLODHistory()` on camera cuts. Set `Queue.LODCrossFade` or per-level `LODLevel.CrossFade` in `(0, 0.5]` to enable `SelectLODCrossFade`, emitting two adjacent `ResolvedDraw`s inside transition bands with complementary weights `(1 - t, InvertDither: false)` and `(t, InvertDither: true)` so overlapping opaque meshes partition every 4x4 Bayer cell with zero holes.
4. **Opaque sorting & instancing**: orders `BlendOpaque` and `BlendAlphaMask` items by ascending `DrawItem.RenderOrder` (propagated from `scene3d.Node.RenderOrder`), then `(PipelineID, MaterialID, MeshID, Blend, front-to-back view depth)` to minimize state switches and early-Z overdraw, then groups adjacent matching items within the same `RenderOrder` into `InstanceBatch`es (unless `DisableInstancing` is set).
5. **Transparent sorting**: places `BlendAlphaBlend` draws into `plan.Transparent`, ordered by ascending `DrawItem.RenderOrder` and then strictly back-to-front by view depth. Both sorts are stable, so draws whose keys tie keep their submission order from frame to frame.
6. **Custom sort hooks**: assign `Queue.OpaqueSort` or `Queue.TransparentSort` (`func(a, b ResolvedDraw) int`, matching `slices.SortFunc` and `DefaultOpaqueSort` / `DefaultTransparentSort`) to replace either comparator with zero steady-state allocations. `scenemodel.Renderer` exposes `SetOpaqueSort` and `SetTransparentSort` for its internal queue.

## Occlusion culling (`OcclusionBuffer`)

`OcclusionBuffer` is a small CPU depth buffer with a max-Z pyramid. Rasterize large static occluders (walls, floors, buildings) into it once per view, then let the queue skip items hidden behind them. It never culls a visible item: a box that crosses the near plane, or one tested against a view other than the one rasterized, is always reported visible.

```go
occ := render3d.NewOcclusionBuffer(0, 0) // 128x72 by default
walls := []render3d.Occluder{
	render3d.NewBoxOccluder(wallBounds, wallTransform),
	render3d.NewQuadOccluder(a, b, c, d, true),
	render3d.OccluderFromMesh(vertices, indices, transform),
}

// Every frame, with the same viewProj the queue uses:
occ.Clear()
occ.Rasterize(viewProj, walls...)
occ.BuildPyramid()
plan := queue.BuildWithOcclusion(viewProj, camPos, drawItems, occ)
```

Set `OcclusionBuffer.DepthNO` for an OpenGL-style `[-1, 1]` projection so the near plane matches. Occluders must be opaque and closed or double-sided; only meshes that fully hide what is behind them belong here.

## Camera uniform on the GPU (`CameraBuffer`)

`CameraBuffer` keeps one camera's uniform buffer on an NSGo `gpu.Device`, with the bind group layout and bind group that expose it to vertex and fragment shaders at `CameraGroup` (group 0). `CameraWGSL` declares the matching block, so a 3D shader prepends it and places vertices with `camera.view_proj`:

```wgsl
struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
```

`CameraUniform` is the block's data (`NewCameraUniform(cam)` fills it from a `scene3d.Camera`) and `Encode` writes its `CameraUniformSize` (208) bytes without allocating. Create the buffer once the device is ready, upload the frame's camera before recording draws, and list `Layout()` at `CameraGroup` in every 3D pipeline's `Layouts`:

```go
camBuf, err := render3d.NewCameraBuffer(cx, dev)
// ...
layouts := []*gpu.BindGroupLayout{render3d.CameraGroup: camBuf.Layout()}
pipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{Layouts: layouts /* shaders, vertex buffers, depth */})

// Each frame, in gameloop.Loop.Draw:
camBuf.WriteCamera(&drawn)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
```

The reference tests render the same scene headless through `gpu.NewSoftwareRenderer` with a perspective and an orthographic camera orbiting on `gameloop.Loop`, and compare each frame with `render3d/testdata/golden/camera_perspective.png` and `camera_orthographic.png`; `UPDATE_GOLDEN=1` rewrites them.

## Directional, point and spot lights in PBR shading (`LightRig`, `GPULightBuffer`)

`LightRig` holds a scene's linear-RGB lighting: an `AmbientLight`, an optional `HemisphereLight` (two-color sky/ground fill), up to `MaxDirectionalLights` (4) `DirectionalLight`s, up to `MaxPointLights` (16) `PointLight`s, and up to `MaxSpotLights` (8) `SpotLight`s. One pass shades all of them together, so a scene can mix a sun, sky/ground fill, lamps and a flashlight.

- **`DirectionalLight`**: parallel rays travelling along `Direction` (for example `{Y: -1}` shines straight down onto a `+Y` surface; normalized when shaded or packed), with linear `Color` and `Intensity`.
- **`PointLight`**: omnidirectional emitter at `Position` with linear `Color`, `Intensity`, and optional cutoff `Range`. When `Range > 0`, distance falloff uses the glTF `KHR_lights_punctual` smooth windowing curve `max(min(1 - (d/Range)^4, 1), 0)^2 / max(d^2, 1e-4)` so contribution reaches zero smoothly at `Range`; `Range == 0` uses pure clamped inverse-square `1 / max(d^2, 1e-4)` (`PointLightAttenuation`).
- **`SpotLight`**: a glTF `KHR_lights_punctual` cone at `Position` pointing along `Direction` (normalized when shaded or packed), with linear `Color`, `Intensity` and `Range` falloff exactly as for a `PointLight`, multiplied by the angular falloff between the half-angles `InnerConeAngle` and `OuterConeAngle` (radians, `0 <= inner < outer <= pi/2`): full intensity inside the inner cone, `clamp(cos(angle) * angleScale + angleOffset, 0, 1)^2` between the cones, and zero outside the outer cone or behind the light (`SpotConeAttenuation`, with `angleScale` and `angleOffset` from `SpotLight.ConeScaleOffset`, and `SpotLight.Attenuation` for the combined distance and cone factor). `Validate` refuses a zero outer cone, an outer cone past `pi/2` and an inner cone that is not smaller than the outer one.
- **`AmbientLight`**: uniform isotropic linear fill applied as `Ambient.Color * Ambient.Intensity * BaseColor`.
- **`HemisphereLight`**: two-color sky/ground ambient fill along `Up` (defaults to `+Y` when zero-length), evaluated identically on GPU and CPU as `mix(GroundColor, SkyColor, 0.5 * dot(N, up) + 0.5) * Intensity * BaseColor * ao`. Available via `LightRig.Hemisphere`, `sceneformat`'s `environment.hemisphere` or `light.kind: hemisphere`.
- **`BlackbodyColor(kelvin)`**: the linear-sRGB tint (Rec. 709 primaries, D65 white) of a Planckian radiator at `kelvin`, normalized so its largest channel is exactly 1, for multiplying into a light's `Color` to set it by color temperature. It integrates Planck's law against the CIE 1931 2-degree color matching functions, converts XYZ to linear sRGB and clamps negative channels to 0, so below about 2000 K blue is 0; 2700 K is a warm tungsten orange, 6500 K is close to white and 10000 K and above are blue. `kelvin` is clamped to [1000, 40000] (NaN gives 1000), and the result is deterministic. Scene lights use it for `light.temperature`.
- **`SpecularCut`**: the share, from 0 to 1, of its specular and clear coat reflections that a directional, point, spot, area or `ClusterLight` leaves out; scene lights set it as `light.specular`, 1 by default, so `specular: 0` is a cut of 1. Such a light lights the diffuse, sheen and subsurface parts of surfaces and casts shadows as before but adds no highlight, for a light placed inside a lamp, screen or fire whose glowing mesh wet or polished surfaces reflect already, or for a fill light. [Path-traced cameras](#path-traced-camera-renders) follow it on the CPU and the GPU, and then neither a mirror nor glass shows the shape of a light with a `radius` or `size`. Lightmaps, which hold no highlights, and the scattering of light in fur and volumes do not change.

`GPULightBuffer` uploads a validated `LightRig` into a 2480-byte (`LightUniformSize`), 16-byte-aligned std140/WGSL uniform buffer bound at `LightGroup` (group 1), scoped to `*core.Scope` with optional `LightBufferOptions.Retained` survival across GPU device loss:

```go
rig := render3d.LightRig{
	Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.16, Y: 0.22, Z: 0.32}, Intensity: 0.22},
	Directional: []render3d.DirectionalLight{
		{Direction: math3d.Vec3{X: 0.55, Y: -0.8, Z: -0.45}, Color: math3d.Vec3{X: 1, Y: 0.96, Z: 0.9}, Intensity: 2.6},
	},
	Point: []render3d.PointLight{
		{Position: math3d.Vec3{X: 1.6, Y: 1.15, Z: 1.5}, Color: math3d.Vec3{X: 0.25, Y: 0.72, Z: 1}, Intensity: 9, Range: 6.5},
	},
	Spot: []render3d.SpotLight{
		{
			Position: math3d.Vec3{X: -1.8, Y: 3.6, Z: 1.2}, Direction: math3d.Vec3{X: 0.7, Y: -3.6, Z: -1.1},
			Color: math3d.Vec3{X: 1, Y: 0.72, Z: 0.38}, Intensity: 28, Range: 9,
			InnerConeAngle: math3d.DegToRad(14), OuterConeAngle: math3d.DegToRad(26),
		},
	},
}

lightBuf, err := render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{Label: "scene", Retained: true})
drawBuf, err := render3d.NewPBRDrawBuffer(cx, dev, nil, render3d.NewPBRDrawUniform(model, render3d.PBRMaterial{
	BaseColor: math3d.Vec3{X: 0.82, Y: 0.14, Z: 0.12},
	Metallic:  0.0,
	Roughness: 0.22,
}), true)
pipe, err := render3d.NewLitPBRPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)

// Each frame:
_ = lightBuf.Update(frame.Device(), rig)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)
```

Custom 3D shaders can prepend `CameraWGSL + LightWGSL` to read `@group(1) @binding(0) var<uniform> lights: LightRigUniform` and call the portable WGSL helpers `point_light_attenuation`, `spot_cone_attenuation`, `pbr_brdf`, `shade_pbr`, and `linear_to_srgb`. `LitPBRWGSL` combines them with `MeshVertexLayout` and a per-draw `PBRDrawUniform` at `PBRDrawGroup` (group 2).

For more local lights than the rig holds, or for rectangular area lights (`AreaLight` / `ClusterLightArea`), bind a `ClusteredLightSystem` at `LightGroup` instead of a `GPULightBuffer`: it uploads the same rig and adds any number of clustered point, spot and rectangular area lights, shaded with the same BRDF ([Clustered forward lighting](#clustered-forward-lighting-clusteredlightsystem-clustergrid)).

The shading model follows glTF 2.0 metallic-roughness PBR (dielectric `F0 = 0.04`, Schlick Fresnel, Trowbridge-Reitz GGX normal distribution, height-correlated Smith-GGX visibility, energy-conserving Lambertian diffuse, perceptual roughness floored at `0.045`, and IEC 61966-2-1 linear-to-sRGB output). `EvaluatePBR`, `ShadePoint`, `PointLightAttenuation`, `SpotConeAttenuation`, and `LinearToSRGB` implement the exact same equations on the CPU; `LightRig.AppendUniformData` and `LightUniforms.Encode` pack the uniform block without allocating. Reference tests verify GPU output pixel-for-pixel against CPU `ShadePoint`, exercise both full and WebGL 2 / GLES 3.0 (`nsgotest.NoGPUCompute`) profiles plus `Retained` device loss, and compare lit scenes against `render3d/testdata/golden/lights_pbr_scene.png`, `lights_point_falloff.png` and `spot_lights_scene.png`.

## Distance and height fog (`Fog`, `GPUFogBuffer`)

`Fog` configures distance fog (`FogOff`, `FogLinear`, `FogExp`, `FogExp2`), analytical exponential height fog along the view ray (`HeightEnabled`, `HeightBase`, `HeightFalloff`, `HeightDensity`), or both. `Color` is linear RGB (`math3d.Vec3`) and `MaxOpacity` caps the final blend factor in `(0, 1]` (zero means `1.0`). With both kinds enabled, their transmittances multiply:

```text
factor = clamp(1 - (1 - f_dist) * (1 - f_height), 0, MaxOpacity)
```

Height fog integrates the vertical extinction `HeightDensity * exp(-HeightFalloff * (y - HeightBase))` analytically along the segment from the ray's start to the surface, switching to a four-term Taylor expansion near horizontal rays, so grazing and vertical rays stay smooth and a high camera looking down never overflows.

`GPUFogBuffer` holds the 48-byte `FogUniforms` block (`FogUniformSize`) with optional `Retained` survival across device loss. Both lit pipelines take it:

- **Lights**: `NewLitPBRFogPipeline` compiles `LitPBRFogWGSL`, the `LitPBRWGSL` lighting above with the fog buffer at `FogGroup` (group 3) after the camera, lights and per-draw groups. `GPUFogBuffer.Bind` binds it there.
- **Materials**: set `MaterialPipelineOptions.FogLayout` and `NewMaterialPipeline` compiles `MaterialFogWGSL` with the fog buffer at `MaterialFogGroup` (group 2), after the camera and material groups. Fog blends the linear radiance before the material shader's tone mapping, so the fog color is tone-mapped with the scene.
- **Material shadows** (#3687): set `MaterialPipelineOptions.ShadowLayout` to a `DirectionalShadowMap.Layout()` and bind `DirectionalShadowMap.BindGroup()` at `MaterialShadowGroup` (group 2), and a textured `GPUMaterial` receives the shadow map's shadow: the shader's key light takes the shadow's light direction (the reverse of `DirectionalShadowConfig.Direction`), keeps `DefaultMaterialLight`'s color and hemisphere ambient, and its direct term is multiplied by `sample_directional_shadow`. A shadow strength of 0 draws as the unshadowed pipeline. Fog, skinning and the shadow share group 2, so `ShadowLayout` cannot be combined with `FogLayout` or `SkinLayout`; it works with `VertexColors`, `LinearOutput` and `SampleCount`. Material shaders have no model matrix, so draw casters into the shadow map with the model that puts them where the material pass draws them.

```go
fog := render3d.Fog{
	Mode:          render3d.FogExp,
	Color:         math3d.Vec3{X: 0.62, Y: 0.72, Z: 0.86},
	Density:       0.03,
	MaxOpacity:    0.9,
	HeightEnabled: true,
	HeightBase:    2,
	HeightFalloff: 0.25,
	HeightDensity: 0.05,
}
fogBuf, err := render3d.NewGPUFogBuffer(cx, dev, fog, render3d.FogBufferOptions{Label: "fog", Retained: true})
pipe, err := render3d.NewLitPBRFogPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), fogBuf.Layout(), gpu.FormatDepth24Plus)
matPipe, err := render3d.NewMaterialPipeline(cx, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	FogLayout:   fogBuf.Layout(),
})

// Each frame:
_ = fogBuf.Update(frame.Device(), fog)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
fogBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)

pass.SetPipeline(matPipe)
pass.SetBindGroup(render3d.MaterialFogGroup, fogBuf.BindGroup())
gpuMat.Bind(pass)
gltfMesh.Draw(pass)
```

The view ray starts at the eye for a perspective camera. For an orthographic camera it starts on the camera's plane, at the point the surface projects from, so fog grows with the distance from that plane rather than from the camera's position. `FogCameraWGSL`'s `fog_camera_pos(world_pos)` computes that start point in shaders, and `FogCameraPos(cameraUniform, worldPos)` computes the same point on the CPU.

- **CPU reference**: `Fog.Factor(camPos, worldPos)` and `Fog.Apply(color, camPos, worldPos)` evaluate the shader's formulas, with `camPos` the ray's start from `FogCameraPos`. `Fog.Validate` rejects non-finite or out-of-range fields with `ErrInvalidFog`, and `Fog.Sanitized` replaces them with safe defaults. `AppendFogUniforms` packs the block without allocating.
- **Custom shaders**: prepend `FogWGSL` for the `Fog` struct, `fog_factor(cam_pos, world_pos, fog)` and `apply_fog(color, cam_pos, world_pos, fog)`, then `FogBindingWGSL` (group 3) or `MaterialFogBindingWGSL` (group 2) for the binding, and `FogCameraWGSL` after `CameraWGSL` for the ray start. `FogWGSL` declares no binding of its own, so a shader can also embed `Fog` in its own uniform block.

Reference tests check rendered pixels against `ShadePoint` and `EvaluateMaterial` blended by `Fog.Apply` on the software GPU and in `nsgotest` (`full` and `nsgotest.NoGPUCompute` profiles), cover orthographic cameras, `Update`, `Retained` device loss and scope disposal, and compare against `render3d/testdata/golden/fog_linear_distances.png` and `fog_height.png`.

## Skybox and image-based lighting (`Cubemap`, `SkyboxPipeline`, `GPUIBLBuffer`)

`render3d` provides 6-face cubemaps (`Cubemap`, `GPUCubemap`), a fullscreen-triangle background skybox (`SkyboxPipeline`), and split-sum image-based lighting (`IrradianceSH`, `PrefilterEnvironment`, `GenerateBRDFLUT`, `EnvBRDFApprox`, `GPUIBLBuffer`, `IBLWGSL`, `LitPBRIBLWGSL`) that run on every NSGo GPU backend, including WebGL 2 and OpenGL ES 3.0 (`NoGPUCompute`).

Build a `Cubemap` from six faces (`CubemapFromImages`), an equirectangular panorama (`CubemapFromEquirectangular`; pass `srgb = true` for a typical PNG or JPEG), or a procedural three-band sky (`GradientSkyCubemap`), then bake diffuse L2 spherical harmonic irradiance and a GGX-prefiltered specular mip chain on the CPU before uploading:

```go
env, err := render3d.GradientSkyCubemap(zenith, horizon, ground, 64)
sh, err := render3d.ComputeIrradianceSH(env)
prefilter, err := render3d.PrefilterEnvironment(env, render3d.PrefilterOptions{
	BaseSize:    64,
	MipLevels:   5,
	SampleCount: 64,
})

skyCube, err := render3d.UploadCubemap(cx, dev, env, render3d.CubemapUpload{Label: "sky", Retained: true})
prefCube, err := render3d.UploadCubemap(cx, dev, prefilter, render3d.CubemapUpload{Label: "ibl", Retained: true})

skyPipe, err := render3d.NewSkyboxPipeline(cx, dev, render3d.SkyboxPipelineDesc{
	ColorFormat: dev.SurfaceFormat(),
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true,
})
skyGroup, err := skyPipe.BindCubemap(cx, skyCube)

iblBuf, err := render3d.NewGPUIBLBuffer(cx, dev, prefCube, render3d.NewIBLUniform(sh, prefCube, 1.0), render3d.IBLBufferOptions{Label: "ibl", Retained: true})
pipe, err := render3d.NewLitPBRIBLPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), iblBuf.Layout(), gpu.FormatDepth24Plus)

// Each frame: draw opaque lit meshes with the IBL buffer at IBLGroup (group 3), then the skybox, which skips the pixels they cover:
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
iblBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)
skyPipe.WriteCamera(cam)
skyPipe.Draw(pass, skyGroup)
```

- **Depth and translation**: `NewSkyboxUniform` strips camera translation so the sky stays infinitely distant as the viewer moves. `SkyboxWGSL` draws one fullscreen triangle from `@builtin(vertex_index)` with no vertex buffer, at depth `1.0`, the far plane, with `CompareLessEqual` and `DepthWrite: false`, so drawn after opaque geometry it shades only uncovered pixels and paints over nothing nearer than the far plane.
- **Lit PBR with environment lighting**: `LitPBRIBLWGSL` is `LitPBRWGSL` plus `evaluate_ibl`: it adds diffuse spherical harmonic irradiance and prefiltered specular to the direct lighting before encoding to sRGB. Set the `LightRig`'s ambient light to zero when the environment supplies the ambient term. IBL and fog both use bind group 3 (`IBLGroup` and `FogGroup`), the last of the four groups every backend guarantees, so a lit pipeline has one or the other.
- **Custom shaders**: prepend `IBLWGSL` (group 3) or `IBLWGSLForGroup(group)` and call `evaluate_ibl(normal, view_dir, base_color, metallic, roughness, ao)`. Diffuse lighting evaluates the 9 pre-convolved L2 coefficients (`evaluate_irradiance_sh`), and specular lighting samples the prefiltered cubemap at `roughness * ibl.max_lod` scaled by Karis's analytical `env_brdf_approx` (`EnvBRDFApprox`). Shaders that prefer a 2D lookup texture can bake the split-sum GGX table with `GenerateBRDFLUT` or `GenerateBRDFLUTWithSamples`.
- **Buffer, validation and memory**: `GPUIBLBuffer` follows `GPULightBuffer` and `GPUFogBuffer`: `Update(dev, u)` writes new parameters, `Bind` sets it at `IBLGroup`, and `ByteSize` reports its uniform buffer for `RenderStats`, while `GPUCubemap.ByteSize` reports each cubemap. `IBLUniform.Validate` refuses non-finite spherical harmonic coefficients and non-finite or negative intensity or max LOD with `ErrInvalidIBL`.
- **High dynamic range environments and `.hdr` / `.exr` / UltraHDR loading (`HDRCubemap`, `UploadCubemapHDR`)**: `Cubemap` stores 8 bits per channel (`RGBA8Unorm` or `RGBA8UnormSRGB`), clamping radiance above 1. For physically based highlights above 1.0, use `HDRCubemap`, which stores linear `float32` RGB faces and mips: decode a Radiance `.hdr` (RGBE), scanline OpenEXR `.exr`, or ISO 21496-1 / Adobe GainMap UltraHDR JPEG equirectangular panorama directly with `CubemapFromHDR` (or `DecodeHDR` / `EncodeHDR` / `DecodeEXR` / `DecodeUltraHDR` / `DecodeUltraHDRBytes` / `DecodeUltraHDRWithOptions` + `CubemapFromHDREquirectangular`; `DecodeHDR` recognizes OpenEXR by its magic number and UltraHDR GainMap JPEGs by JPEG SOI, while `IsUltraHDR` probes for a gain-map container without decoding pixels; `DecodeEXR` reads HALF or FLOAT `R`, `G`, `B` channels with NONE, RLE, ZIPS, ZIP or PIZ compression and names any other feature it refuses; `DecodeUltraHDR` parses XMP `hdrgm:*` scalar/`rdf:Seq` or ISO/TS 21496-1 APP2 binary metadata and extracts the secondary gain-map JPEG via MPF or container directory to reconstruct linear HDR radiance), convert a float DDS container (`DDSImage.ToHDRImage` / `DDSImage.ToHDRCubemap`), generate a procedural HDR sky with `GradientSkyHDRCubemap` or `ProceduralSkyHDRCubemap` (`ProceduralSky`: configurable `Top`/`Horizon`/`Ground` colors, `Curve`, `Rotation` and an additive HDR sun disk toward `-SunDir`), or promote an LDR cubemap with `HDRCubemapFromCubemap`. Bake HDR diffuse irradiance and prefiltered specular with `ComputeIrradianceSHHDR` and `PrefilterEnvironmentHDR`, then upload with `UploadCubemapHDR`, which produces a `GPUCubemap` in `gpu.FormatRGBA16Float` (clamping above `65504` to stay finite in half-float, and falling back to `RGBA8Unorm` only if the device lacks `FormatRGBA16Float`). Draw HDR scenes and skyboxes into an `HDRTarget` resolved by `ToneMapPass` (for example `ToneMapNeutral`), or set `SkyboxPipelineDesc.ToneMap` (`SkyboxToneMapWGSL`) to apply Reinhard + gamma 2.2 when drawing an HDR skybox directly to an LDR surface.
- **Textured glTF PBR materials with IBL (`NewMaterialIBLPipeline`, `MaterialIBLWGSL`)**: `NewMaterialIBLPipeline` pairs `CameraGroup` (group 0), a textured glTF `GPUMaterial` at `MaterialGroup` (group 1 — base color, metallic-roughness, tangent-space normal, occlusion, and emissive maps, plus alpha masking/blending and double-sided normal flipping), and a `GPUIBLBuffer` at `MaterialIBLGroup` (group 2). Set `MaterialIBLPipelineOptions.LinearOutput` (`MaterialIBLLinearWGSL`) to write unclamped linear radiance into an `HDRTarget` for `ToneMapPass`; `EvaluateMaterialIBL` is the matching pure-Go CPU reference.
- **CPU reference and device loss**: `EvaluateIBL` and `EvaluateIBLHDR` match `evaluate_ibl` on the CPU, `ShadePoint` plus `EvaluateIBL` matches `LitPBRIBLWGSL`, and `EvaluateMaterialIBL` matches `MaterialIBLWGSL`. With `Retained: true` on `CubemapUpload`, `SkyboxPipelineDesc`, `IBLBufferOptions`, and `MaterialIBLPipelineOptions`, NSGo restores textures, samplers, pipelines and uniform buffers after a device loss; call `SkyboxPipeline.SetDevice(dev)` in `OnReady` and pass the new device to `GPUIBLBuffer.Update`.
- **Runtime skybox & environment controls (`IrradianceSH.Rotate`, `GroundedSkyboxParams`)**: `SkyboxUniform` adds `BackgroundBlurriness` (`[0, 1]`, mapped smoothly across cubemap mip levels via `EffectiveLOD`), `BackgroundIntensity` (independent backdrop radiance scale leaving PBR IBL lighting untouched), runtime `Rotation` (inverse-rotated on the GPU alongside `IBLUniform.Rotation` and `ProbeIBLUniform.SkyRotation`, with exact L2 Wigner-D spherical-harmonic rotation in `IrradianceSH.Rotate(q)` so skybox, specular IBL, and diffuse irradiance rotate coherently at 60 FPS with zero cubemap allocations), and optional `GroundedSkyboxParams{Height, Radius, Center}` (CPU reference `ProjectGroundedSkyboxDirection`), which intersects lower-hemisphere rays (`dir.y < 0`) against `y = Center.Y` and re-projects onto the capture dome at `(Center.X, Center.Y + Height, Center.Z)` with perspective/orthographic and `ReversedZ` support. `sceneformat` exposes `environment.backgroundBlurriness`, `environment.backgroundIntensity`, and `environment.sky.groundProjection`, wired to `scenemodel.Renderer`'s `SetBackgroundBlurriness`, `SetBackgroundIntensity`, `SetEnvironmentRotation`, `SetSkyboxRotation`, and `SetGroundedSkybox`.
- **Reference renders**: headless software-GPU tests compare a skybox behind a mesh and 2x2 metallic/roughness spheres with `render3d/testdata/golden/skybox_scene.png` and `ibl_spheres.png`, and render the Khronos `DamagedHelmet` (`render3d/testdata/damagedhelmet/reference_ibl.png`, skipped when the CC-BY-NC-4.0 fixture directory is absent) with all five glTF PBR maps under an `.hdr`-decoded `FormatRGBA16Float` HDR environment and skybox resolved through `ToneMapNeutral` (`UPDATE_GOLDEN=1` rewrites them), verifying measurably brighter specular highlights than an LDR-clamped environment, CPU reference parity, far-plane visibility, retained device-loss recovery, and both the full and `nsgotest.NoGPUCompute` profiles.

## Reflection probes and light probes (`ReflectionProbeSet`, `LightProbeVolume`, `GPUProbeIBLBuffer`)

`render3d` extends its IBL pipeline with spatially varying local reflections and interpolated diffuse indirect lighting built directly on `Cubemap`, `GPUCubemap`, `PrefilterEnvironment`, and `IrradianceSH` — plugging into `LitPBRWGSL` at `IBLGroup` (group 3) so metallic, roughness, emissive, `LightRig` direct lights, inverse-transpose normal matrices, and sRGB output work in one pass across every backend including WebGL 2 and OpenGL ES 3.0 (`NoGPUCompute`).

```go
var probes render3d.ReflectionProbeSet
room := &render3d.ReflectionProbe{
	ID:            "hall",
	Position:      math3d.Vec3{X: 0, Y: 1.5, Z: 0},
	BoxMin:        math3d.Vec3{X: -6, Y: 0, Z: -6},
	BoxMax:        math3d.Vec3{X: 6, Y: 4, Z: 6},
	BlendDistance: 1.5,
	BoxProjection: true,
}
probes.Add(room)

// Bake on load or on request (runtime-only; re-baking closes any previous GPUCubemap):
render3d.BakeReflectionProbeGPU(cx, dev, room, render3d.ProbeBakeOptions{
	Size:       64,
	ClearColor: core.RGB(0x101824),
	SRGB:       false, // RGBA8Unorm target; set true for RGBA8UnormSRGB
	Prefilter:  render3d.PrefilterOptions{BaseSize: 64, MipLevels: 5, SampleCount: 64},
}, func(pass *gpu.RenderPass, face gpu.CubeFace, faceCam render3d.CameraUniform) {
	camBuf.Write(faceCam)
	drawStaticRoom(pass)
}, func(err error) {
	// Invoked asynchronously on the engine goroutine once all six face readbacks finish.
})

// Bake a 3D light probe grid of IrradianceSH for dynamic objects:
grid, _ := render3d.NewLightProbeGrid(roomBounds, 4, 2, 4)
_ = grid.Bake(16, sampleRoomRadiance)
lightProbes := &render3d.LightProbeVolume{Grid: grid, FallbackSH: skySH}

// Bind per-object probe IBL at IBLGroup (group 3) alongside LitPBRWGSL:
probeIBL, _ := render3d.NewGPUProbeIBLBuffer(cx, dev, render3d.ProbeIBLBufferOptions{Label: "hero-ibl"})
pipe, _ := render3d.NewLitPBRProbeIBLPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), probeIBL.Layout(), gpu.FormatDepth24Plus)

// Each frame for a moving object:
_ = probeIBL.UpdateForPoint(dev, heroPos, &probes, lightProbes, skyPrefCube, 1.0)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
probeIBL.Bind(pass)
heroMesh.Draw(pass)
```

- **Local reflection selection, parallax and blending**: `ReflectionProbeSet.SelectReflectionProbes` picks up to two ready (enabled, baked, non-dirty) probes covering a world position by `Priority`, smoothstep `Influence` (over `BlendDistance`, using an axis-aligned box for `ReflectionProbeBox` or the inscribed sphere/ellipsoid for `ReflectionProbeSphere`), and volume, returning normalized `(Weight0, Weight1, SkyWeight)` summing to 1. Probes with `BoxProjection: true` apply `BoxProjectDirection` (`box_project_dir` in WGSL) for boxes or `SphereProjectDirection` (`sphere_project_dir` in WGSL) for spheres to correct reflections against `[BoxMin, BoxMax]`. Unbaked, dirty, or disabled probes are skipped during selection, and any missing probe or `nil` sky binds a 1x1 black `(0, 0, 0, 255)` fallback cubemap so CPU `EvaluateProbeIBL` and GPU `LitPBRProbeIBLWGSL` match identically. Scene files (`version: 4`) author cubemap probes via `reflectionProbe` (with `shape: box | sphere` and capture `clipNear` / `clipFar`) and real-time planar mirrors via `planarReflectionProbe` (`size`, `clipOffset`, `resolutionScale`, `intensity`, `roughness`, `fresnelPower`, `tint`, `baseColor`, `opacity`), which `scenemodel.Renderer` captures and renders through `PlanarReflectionPass`.
- **Light probes (`LightProbe`, `LightProbeGrid`, `LightProbeVolume`, `TetrahedralProbeVolume`)**: store `IrradianceSH` coefficients (baked via `ComputeIrradianceSH` or `ComputeIrradianceSHFromFunc` and combined with `Add`, `Scale`, `Lerp`). `LightProbeGrid.Sample` interpolates trilinearly and `LightProbeVolume.SampleLightProbes` blends scattered `LightProbe` points (with optional finite `Radius`) smoothly over the grid or `FallbackSH`. For irregular probe placement (dense at doorways/interiors, sparse outdoors), `NewTetrahedralProbeVolume` / `BuildTetrahedralProbeVolume` runs pure-Go 3D Bowyer-Watson Delaunay tetrahedralization with a spatial seed grid for O(1) tetrahedral walk queries (`Query`, `SampleSH`, `SampleSHWithNormal`, `SampleIrradiance`), C0-continuous barycentric L2 SH interpolation inside the convex hull, C0-continuous closest-point projection outside the hull, wall-validity and normal-biased thin-wall anti-leak weighting, and strict versioned YAML round-trip persistence (`SaveYAML`, `LoadTetrahedralProbeVolumeYAML`, `LoadTetrahedralProbeVolumeFS`, `TetrahedralProbeVolumeDoc`); `scenemodel.TetrahedralProbeSet` and `SampleDynamicObjectLightProbes` bridge runtime dynamic-object sampling alongside `Built.SampleLightProbes`. All probe types validate counts, indices, and non-finite coordinates without panicking.
- **Asynchronous GPU baking and target formats**: `BakeReflectionProbeGPU` renders the six faces with `ProbeFaceCamera` into temporary `FormatRGBA8Unorm` (when `SRGB` is false) or `FormatRGBA8UnormSRGB` (when `SRGB` is true) plus `FormatDepth24Plus` offscreen render targets, reads back all six faces asynchronously via `gpu.Device.ReadTexture`, flips rows to canonical cubemap orientation, prefilters roughness mips with `PrefilterEnvironment`, uploads via `UploadCubemap`, closes any previous `probe.GPUCubemap`, and invokes `onDone` on the engine goroutine. `BakeReflectionProbe` provides the matching CPU sampler bake.
- **Runtime-only bakes**: reflection probe cubemaps and light probe SH data are runtime-only caches generated on load or on request rather than persisted in text scene files.
- **Baked cubemap files**: `EncodeCubemapHDR` / `DecodeCubemapHDR` keep an `HDRCubemap`'s base level as a Radiance strip, and `EncodeCubemapKTX2` / `DecodeCubemapKTX2` keep its whole mip chain as an RGBA16F or RGBA32F KTX2 cubemap. A scene's `reflectionProbe.cubemap` takes either: `scenemodel` prefilters a `.hdr` probe when it loads, with the defaults `scenemodel.PrefilterReflectionProbe` applies so an offline baker can write the same chain, and takes a `.ktx2` probe's mips as its roughness levels as they are.
- **Custom shaders and HDR**: prepend `ProbeIBLWGSL` (`IBLGroup`) or `ProbeIBLWGSLForGroup(group)` and call `evaluate_probe_ibl(world_pos, normal, view_dir, base_color, metallic, roughness, ao)`. Share one `ProbeIBLBindGroupLayout` across multiple per-object `GPUProbeIBLBuffer` instances via `ProbeIBLBufferOptions.Layout`, and use `NewLitPBRProbeIBLPipelineWithOptions` with `LinearOutput: true` for `HDRTarget`. `ShadePoint` plus `EvaluateProbeIBL` (followed by `LinearToSRGB`) is the exact CPU reference for `LitPBRProbeIBLWGSL`.

## Mesh buffers (`Mesh`, `GPUMesh`)

A `Mesh` is triangle-list geometry on the CPU: `Positions` (required), `Normals` and `UVs` (each empty or one per position) and `Indices` (empty for a non-indexed mesh). The fields have the same types as a glTF primitive's `Positions`, `Normals`, `TexCoords0` and `Indices`, and front faces wind counter-clockwise as in glTF and [math3d](math3d.md). `UploadMesh` validates the mesh and creates its vertex buffer and, when indexed, its index buffer on the [NSGo GPU view](https://github.com/nsgo-dev/nsgo/blob/main/docs/architecture/gpu.md)'s `gpu.Device`. The buffers belong to the scope you pass and are released when it is disposed or when you call `GPUMesh.Close`:

```go
gpu.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady: func(dev *gpu.Device) {
		if mesh == nil { // OnReady runs again after a device loss; NSGo has already restored the retained buffers
			mesh, err = render3d.UploadMesh(cx, dev, render3d.Mesh{
				Positions: prim.Positions,
				Normals:   prim.Normals,
				UVs:       prim.TexCoords0,
				Indices:   prim.Indices,
			}, render3d.MeshUpload{Label: "crate", Retained: true})
		}
		pipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
			Vertex:        gpu.ShaderStage{Module: shader, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: shader, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
			DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
			Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
		})
	},
	OnFrame: func(frame *gpu.Frame) {
		pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
		pass.SetPipeline(pipe)
		mesh.Draw(pass) // or mesh.Bind(pass) and your own DrawIndexedInstanced
		pass.End()
		frame.Submit()
	},
})
```

Every mesh uses one interleaved little-endian layout of 32 bytes per vertex, so one pipeline draws any of them; a missing normal or UV is written as zeros:

| Attribute | `@location` | Format | Offset |
| --- | --- | --- | --- |
| position | 0 (`MeshPositionLocation`) | `float32x3` | 0 |
| normal | 1 (`MeshNormalLocation`) | `float32x3` | 12 |
| UV | 2 (`MeshUVLocation`) | `float32x2` | 24 |

Indices are written as `uint16` while the mesh has at most 65,535 vertices and as `uint32` beyond that, so the index 0xFFFF, which WebGL 2 always treats as a primitive restart, is never used in a `uint16` buffer; index data is zero-padded to a multiple of four bytes as WebGPU requires. Only formats that every GPU view backend accepts are used: Metal on macOS and iOS, Direct3D 11 on Windows, OpenGL 3.3 on Linux, WebGPU or WebGL 2 on the web and OpenGL ES 3.0 on Android. The package's tests draw meshes on the software device of headless `nsgotest`, with both the full capabilities and those of the WebGL 2 and OpenGL ES 3.0 backends (`nsgotest.NoGPUCompute`); drawing on each hardware backend is not yet covered by an automated test.

- `Mesh.Validate` rejects an empty mesh, attribute counts that do not match the positions, non-finite values, partial triangles, out-of-range indices and malformed `Groups` (negative `MaterialIndex`, non-triangle-aligned `Start`/`Count`, or range past the element count); every error wraps `ErrInvalidMesh`, and `UploadMesh` creates nothing for an invalid mesh.
- `Mesh` is `mesh3d.Mesh` from `pkg/mesh3d`, which also holds normal, tangent, subdivision and CPU geometry utilities (`MergeMeshes`, `WeldVertices`, `Transform`, `Center`, `BoundingSphere`, `ToNonIndexed`, `FlipWinding`—preserving `UV2s`, `Colors`, `LinearColors`, `Tangents`, `ExtraUVs`, `ExtraColors`, `Custom` and `Groups`, with `render3d.MergeMeshes` and `render3d.MeshGroup` re-exported for convenience) and links no GPU or audio code, so a baker or server that only builds meshes imports `mesh3d` instead of `render3d`. `MeshIndexFormat` returns the index width `Mesh.AppendIndexData` writes, which `Mesh.Uses32BitIndices` reports.
- `Mesh.Groups` (and `ColoredMesh.Groups`) partitions one buffer into per-material sub-ranges without splitting vertex/index buffers. `GPUMesh` and `GPUColoredMesh` expose defensive-copied `Groups()`, sub-range `DrawRange(pass, first, count)` (clamping `count` cleanly), `DrawGroup(pass, groupIdx)`, `DrawRangeInstanced(pass, first, count, instanceCount)` and `DrawGroupInstanced(pass, groupIdx, instanceCount)`.
- `Mesh.AppendVertexData` and `Mesh.AppendIndexData` write the buffer bytes into a slice you own without allocating when it has capacity, for streaming geometry through `Device.WriteBuffer` or a ring buffer. They do not validate: call `Mesh.Validate` first, since the bytes written for an invalid mesh are unspecified.
- `MeshUpload.Retained` keeps a CPU copy so NSGo recreates the buffers after a device loss and the same `GPUMesh` draws again, so upload a retained mesh only once, as in the example; leave it off when `OnReady` uploads the meshes again.
- `GPUMesh.Draw` and `GPUMesh.Bind` record nothing for a mesh that is not `Valid` (nil after a failed upload, closed, its scope disposed, or not retained across a device loss), so it never draws with buffers an earlier mesh left bound.
- `GPUMesh.Bounds` is the object-space box to transform into `DrawItem.WorldBounds`, and `GPUMesh.ByteSize` the GPU memory for `RenderStats` and budgets.

## Textures and samplers (`GPUTexture`, `GPUSampler`)

`UploadTexture` uploads any Go `image.Image` (including non-zero-origin sub-images) to a `gpu.Device` as a scope-owned `GPUTexture`, converting it to straight-alpha RGBA8 (`PixelBufferFromImageRGBA8`; `*image.NRGBA` bytes are copied verbatim even when alpha is zero so packed data maps stay intact). `UploadTexturePixels` uploads raw `PixelBuffer` bytes in `FormatRGBA8Unorm`, `FormatRGBA8UnormSRGB`, `FormatRG8Unorm`, `FormatR8Unorm`, or a float format (see below), with optional `Stride` row padding:

```go
texLayout, err := render3d.TextureBindingLayout(cx, dev)
albedo, err := render3d.UploadTexture(cx, dev, img, render3d.TextureUpload{
	Label:    "crate-albedo",
	SRGB:     true, // color maps decode sRGB to linear on sample; leave false for normal/ORM data maps
	Mipmaps:  true, // CPU area-weighted box chain (in linear light for sRGB) uploaded per level
	Retained: true, // survives device loss alongside retained samplers
})
samp, err := render3d.NewGPUSampler(cx, dev, render3d.SamplerLinearRepeat())
bg, err := render3d.BindTexture(cx, dev, texLayout, albedo, samp)

// In OnFrame, alongside CameraGroup (group 0):
pass.SetBindGroup(1, bg)
mesh.Draw(pass)
```

- **Mipmaps**: setting `TextureUpload.Mipmaps` builds a CPU area-weighted box mipmap chain (in linear light when `SRGB` is true, avoiding dark halos) and uploads every level via `Device.WriteTextureMip`; cap the level count with `TextureUpload.MaxMipLevels`. Setting `TextureUpload.GPUMipmaps` allocates a mipmap chain with `TextureRenderAttachment` usage and delegates generation to `Device.GenerateMipmaps` when `Features.MipmapGeneration` is available (falling back to CPU downsampling on full upload/update and a GPU fullscreen 2×2 downsample pass on `GPUTexture.UpdateRegion` and `GPUTexture.GenerateMipmaps`). For pre-filtered or custom mip chains (such as normal-renormalized mips), `UploadTextureMips` validates mip progression against `gpu.MipSize` and uploads every caller-supplied `PixelBuffer` verbatim. For an alpha-tested texture, set `TextureUpload.AlphaCoverageCutoff` (`MaskCoverageCutoff` gives it for a material) so every CPU-built level's alpha is scaled until the share of its bilinearly filtered alpha passing the cutoff matches level 0's, keeping thin cutout features such as leaves and fences from vanishing with distance; it builds the chain on the CPU even with `GPUMipmaps`, and `UploadGLTFMaterials`, `UploadGLTFUnlitMaterial` and `scenemodel` set it for the base color of `MASK` materials.
- **KTX2 textures**: `LoadKTX2` uploads a 2D KTX2 file such as `game assets` and `game tex` write, with every mip level it holds, in its sRGB or linear format (or forced sRGB/linear via `KTX2Upload.ColorSpace`: `KTX2ColorSpaceAuto`, `KTX2ColorSpaceSRGB`, `KTX2ColorSpaceLinear`), and returns the sampler to draw it with: `KTX2Upload.Sampler` with its filters set from the file's `game.filter` key (`KTX2FilterKey`), which the `filter` of the image's [import settings sidecar](cli.md#import-settings-beside-each-asset) writes, so `nearest` draws pixel art sharp and `linear` blends. BasisLZ, Zstandard and ZLIB supercompressed levels are decompressed first. BC1, BC3, BC7, ETC2 RGB8 and RGBA8, and ASTC 4x4 levels (including multi-partition, dual-plane and BISE-coded blocks written by `astcenc`) are uploaded compressed where `Device.SupportsCompressedFormat` allows and decoded to RGBA8 on the CPU elsewhere. BC4, BC5, EAC R11 and EAC RG11 levels, which hold one or two linear channels and have no NSGo GPU format, are always decoded to RGBA8 on the CPU, with red (and green for BC5 and EAC RG11) as stored, the other color channels 0 and alpha 255; render3d's materials read a normal map's blue as z, so a two-channel normal map needs a custom shader that rebuilds z. The texture therefore loads on every backend, with three limits that keep a small file from exhausting memory: a Zstandard or ZLIB file whose levels inflate to more than 256 MiB in total, such as a full 16384x16384 BC7 mip chain, does not load; the CPU never decodes a level larger than 8192x8192, whose RGBA image would exceed 256 MiB, or transcodes a texture to levels totalling more than 256 MiB, such as a full 8192x8192 mip chain in RGBA8; so a texture past those sizes loads only where its own block format is supported, and a UASTC, BasisLZ/ETC1S, BC4, BC5 or EAC one, which is always transcoded or decoded, does not load; `KTX2Sampler` applies the filter to sampler options without a device. A KTX2 2D texture array (`layerCount` > 1, as `ktx2.EncodeArray`, an image sidecar's `array` and `ktx create --layers` write) loads only with `KTX2Upload.Array`, which uploads it as a `gpu.Dim2DArray` texture (`GPUTexture.IsArray`, `GPUTexture.Layers`) for a shader that declares a `texture_2d_array` and samples a layer by index; material slots, which sample `texture_2d`, refuse it. A file that is not such a texture, or names an unknown filter, returns an error wrapping `ErrInvalidTexture`:

  ```go
  data, err := fs.ReadFile(assets, "albedo.ktx2")
  albedo, opts, err := render3d.LoadKTX2(cx, dev, data, render3d.KTX2Upload{Label: "albedo", Retained: true, Sampler: render3d.SamplerLinearRepeat()})
  samp, err := render3d.NewGPUSampler(cx, dev, opts)
  ```

- **Basis Universal (UASTC and BasisLZ/ETC1S)**: `LoadKTX2` takes both UASTC 4x4 (high-quality) and BasisLZ/ETC1S (`basisu`'s default mode, including alpha slices) KTX2 files, and transcodes them directly to the best block format the device supports: BC7, then BC1 for an opaque texture, BC3, ETC2 RGB8 or RGBA8, then ASTC 4x4. It decodes to RGBA8 when the device has none of them, when the base level's width or height is not a multiple of 4, or when `KTX2Upload.ForceRGBA8` is set. Direct block-to-block transcoding avoids decoding to RGBA and re-encoding (UASTC to ASTC 4x4 and ETC1S to ETC2 RGB are bit-exact lossless; UASTC to BC7 maps all 19 UASTC modes directly to BC7 modes 1/2/3/5/6/7): on an Apple M4 Pro, a 1024×1024 UASTC level takes about 3–4 ms to BC7, BC3, or ASTC 4x4 and ~10 ms to ETC2 natively (~9–12 ms to BC7/BC3/ASTC and ~30 ms to ETC2 on `js/wasm` in Node, `BenchmarkTranscodeUASTC` in `ktx2`), and four times as long at 2048×2048. BC1 without alpha (`VK_FORMAT_BC1_RGB_*`) is refused, because an RGBA BC1 upload would draw its punch-through texels transparent. To spread transcoding of large or many textures across several frames on single-threaded targets such as `js/wasm` without freezing the loading bar, use `ktx2.Texture.NewTranscoder` (`Transcoder.Step(budget)`), `render3d.StartLoadKTX2` (`KTX2Loader.Step(budget)`), or pass `render3d.StartLoadKTX2` to `assets.Group.AddStepped`; `ktx2.Texture.TranscodeLevel` also remains available for per-mip scheduling.

- **DDS textures and cubemaps**: `DecodeDDS` and `DecodeDDSBytes` read DX9 (`DDS_HEADER`) and DX10 (`DDS_HEADER_DXT10`) containers for 2D textures, partial or full mip chains, and complete 6-face cubemaps across `RGBA8`, `BGRA8`, `R8`, `RG8`, `RGBA16F`, `RGBA32F`, `BC1` (`DXT1`), `BC2` (`DXT3`), `BC3` (`DXT5`), `BC4`, `BC5`, `BC6H` (`BC6H_UF16` and `BC6H_SF16`), and `BC7` (and their sRGB variants). `UploadDDS` / `LoadDDSTexture` / `LoadDDSFromBytes` upload 2D DDS images as `*GPUTexture` and `UploadDDSCubemap` / `LoadDDSCubeTexture` / `LoadDDSCubeFromBytes` upload cubemaps as `*GPUCubemap` (`DDSUpload.ColorSpace` overrides DX9 transfer functions, `DDSUpload.ForceRGBA8` forces CPU decoding to RGBA8, clamping HDR formats to [0, 1] without tonemapping): BC1/BC3/BC7 with 4-aligned base dimensions and float HDR formats upload natively when the device supports them, while unsupported formats decode on the CPU (reusing `pkg/ktx2` block decoders for BC1/BC3/BC7, `R8Unorm` for BC4, and `RG8Unorm` for BC5). BC6H always decodes on the CPU to `RGBA16Float`, keeping signed and above-1 values, so a BC6H environment map or cubemap keeps its HDR range. `DDSImage.DecodeRGBA`, `ToHDRImage`, `ToCubemap`, and `ToHDRCubemap` expose CPU readback and IBL conversion.
- **TGA images**: `DecodeTGA` and `DecodeTGABytes` decode uncompressed and RLE-encoded color-mapped, true-color, and grayscale Targa (`.tga`) images (8/15/16/24/32-bit, all four origin orientations) into straight-alpha `*image.NRGBA`; `LoadTGATexture` and `LoadTGAFromBytes` decode and upload directly to a `*GPUTexture`.
- **Data textures above 8 bits**: vertex animation textures, heightmaps, flow maps and lookup tables that need more than 256 levels, or values below 0 or above 1, upload as `FormatRGBA16Float`, `FormatR32Float` or `FormatRGBA32Float` `PixelBuffer`s. `PixelBufferFromImage` keeps a 16-bit image's precision (`*image.NRGBA64` and `*image.RGBA64` become RGBA32Float, `*image.Gray16` R32Float in the red channel) and a `FloatImage`, such as `DecodeEXRImage` returns for an OpenEXR file, unchanged; other images stay RGBA8. `UploadTexture` keeps 8 bits unless `TextureUpload.Precision` is `TexturePrecisionHalf` (RGBA16Float on every backend) or `TexturePrecisionFloat`. A device whose samplers cannot read a float format (`Device.SupportsFormatUsage` with `FormatUsageSampled|FormatUsageFilterable`; `Device.SupportsFormat` is also true where shaders only read it with `textureLoad`) gets RGBA16Float instead, and RGBA8 where it lacks that too, with mipmaps averaged in float and `GPUTexture.RequestedFormat` reporting what the upload asked for. Float textures cannot be sRGB or projector cookies.
- **Dynamic updates**: `GPUTexture.UpdateImage` and `GPUTexture.UpdatePixels` replace full-texture texels in place (regenerating mipmaps when enabled). `GPUTexture.UpdateRegion` and `GPUTexture.UpdateSubImage` upload a bounds-checked sub-rectangle into mip 0 via `Device.WriteTextureRegion` without disturbing surrounding texels (automatically regenerating mipmaps when `GPUMipmaps` was enabled, or leaving higher mips untouched so batched or custom-mip callers can call `GPUTexture.GenerateMipmaps`, `GPUTexture.GenerateMipmapsPass`, or `GPUTexture.UpdateMip`). Inside live `gpu.View` `OnFrame` callbacks, use `GPUTexture.UpdateRegionPass`, `GPUTexture.UpdateSubImagePass`, and `GPUTexture.GenerateMipmapsPass` so shader-fallback mip generation records onto the active `*gpu.Frame` or `*gpu.Encoder` without submitting a standalone command buffer. `GPUTexture.UpdateMip` replaces a single mip level in place.
- **External textures**: `WrapGPUTexture` wraps any live, sampled `Dim2D` or `Dim2DArray` `*gpu.Texture` (such as a `Device.ImportTexture` video plane, compute storage texture, or external render pass output) in a non-owning `*GPUTexture` (`Owned() == false`, matching `RenderTexture.GPUTexture()` and `FramebufferSnapshot.Texture()`) that binds cleanly to `GPUMaterial`, `CustomMaterial`, and `BindTexture`. Calling `Close()` detaches the wrapper without closing the caller's underlying `*gpu.Texture` or altering `Resources()` totals.
- **3D volume & 2D array textures (`GPUTexture3D`, `GPUTexture2DArray`)**: `UploadTexture3D` allocates and uploads a scope-owned `gpu.Dim3D` volume texture (`Texture3DDesc`, supporting `RGBA8Unorm`, `RGBA8UnormSRGB`, `RGBA16Float`, `RGBA32Float`, `R8Unorm`, `R32Float`, and other uncompressed formats, explicit 3D mip chains down to `max(1, dim>>mip)`, `Retained` restoration, and exact `Resources()` accounting), with `UpdateBox` for bounds-checked 3D sub-box updates and `WrapGPUTexture3D` for non-owning handles. `UploadTexture2DArray` allocates and uploads a scope-owned `gpu.Dim2DArray` texture (`Texture2DArrayDesc` via packed `Data`, per-layer `LayerData`, or per-layer `LayerMips`), with `UpdateLayer`, `UpdateLayerRect`, and `WrapGPUTexture2DArray`. Both return `gpu.ErrUnsupported` for a format the device's samplers cannot read. `Uploader.QueueRawTexture` streams `gpu.Dim3D` slices (`OriginZ`, `Depth`, `RowsPerImage`, 3D mip math) and `gpu.Dim2DArray` layers within its per-frame byte budget.
- **OpenVDB sparse volumes (`OpenVDBFile`, `OpenVDBGrid`)**: `LoadOpenVDB`, `LoadOpenVDBBytes`, and `LoadOpenVDBFS` decode OpenVDB (`.vdb`, file versions 221–225) archives in pure Go with zero cgo (header, typed metadata dictionary safely skipping unknown types, grid descriptors with instancing, `AffineMap`/`UnitaryMap`/`ScaleMap`/`UniformScaleMap`/`TranslationMap`/`ScaleTranslateMap`/`UniformScaleTranslateMap`/`NonlinearFrustumMap` index-to-world transforms, and `5-4-3` sparse trees for `float`, `half`, `double`, `vec3s`, `vec3d`, `bool`, `mask`, `int32`, and `int64` grids with uncompressed, zlib, active-mask, and pure-Go Blosc LZ4/zlib/byte-shuffle/bit-shuffle compression; unsupported Blosc codecs return `ErrInvalidOpenVDB`). A grid of any other tree type, such as point data, is listed with its name, metadata and transform but an empty `ValueType` and no voxels. Each `OpenVDBGrid` exposes `Bounds()`, `Background()`, `Transform()`, `ActiveVoxelCount()`, `Value(i, j, k)`, `ValueVec3(i, j, k)`, `IsActive(i, j, k)`, and `Stats()`, the iterators `ActiveVoxels()` and `ActiveTiles()` for converting it at a cost that follows its active voxels, plus densification helpers (`DensifyFloat32`, `DensifyVec3`, `DensifyR16F`, `DensifyFogVolumeDensityGrid`, `DensifyTexture3DDesc`, and `UploadOpenVDBTexture3D`) targeting `UploadTexture3D` (`FormatR8Unorm`, `FormatR32Float`, `FormatRGBA16Float`, `FormatRGBA32Float`) and `FogVolumeDensityGrid`. Without a `Format`, `UploadOpenVDBTexture3D` uploads a scalar grid as R32Float, or as RGBA16Float where the device's samplers cannot read R32Float.
- **Sampler presets and validation**: `SamplerLinearRepeat()`, `SamplerLinearClamp()`, `SamplerLinearMirror()`, `SamplerNearestRepeat()`, `SamplerNearestClamp()`, and `SamplerDepthCompare(compare)` return customizable `SamplerOptions` (supporting `Compare` for hardware comparison samplers). `SamplerOptions.Validate` rejects invalid filter/address/compare modes, non-finite or inverted LOD bounds, and `MaxAnisotropy > 1` with non-linear filters (matching WebGPU's validation rule) with errors wrapping `ErrInvalidSampler`. `DepthTextureBindingLayout` and `BindDepthTexture` bind single-sampled depth textures (`RenderTexture.DepthGPUTexture`) with either a nearest sampler or a comparison sampler.
- **Lifecycle and memory**: `GPUTexture.ByteSize` sums every uploaded mip level for `RenderStats.TextureBytes` and `Budget` checks. Both `GPUTexture` and `GPUSampler` are released when their owning `core.Scope` is disposed or earlier via `Close()`, and `Valid()` reports whether they belong to a live device.
- **Reference renders**: `render3d`'s tests verify textured meshes, filtering, wrapping, sRGB/linear sampling, and mipmaps against golden reference PNGs (`render3d/testdata/golden/textured_mesh_scene.png` and `textured_filtering_wrapping.png`) as well as headless `gpu.View` tests on both the full and `nsgotest.NoGPUCompute` (WebGL 2 / GLES 3.0) profiles; `UPDATE_GOLDEN=1` rewrites the reference images.

### Morph target meshes (`MorphMesh`, `GPUMorphMesh`)

`MorphMesh` pairs a base `Mesh` with per-vertex `MorphTarget` position, normal, tangent, UV (`TexCoords`) and linear color (`Colors`) deltas (matching `gltf.MorphTarget`) and optional initial `Weights`. `GPUMorphMesh` blends UV set 0 into its vertex buffer; `MorphTexCoords` and `MorphColors` blend any set for callers that keep their own buffers, and morphed colors are clamped to [0, 1]. `UploadMorphMesh` validates the base mesh, targets, and weights (wrapping `ErrInvalidMesh` on malformed data) and creates a `GPUMorphMesh` backed by the same 32-byte `MeshVertexLayout` vertex buffer and optional index buffer as `GPUMesh`, so any existing 3D pipeline draws it without shader changes on every backend—including WebGL 2 and OpenGL ES 3.0 without compute shaders:

```go
morph, err := render3d.UploadMorphMesh(cx, dev, render3d.MorphMesh{
	Base: render3d.Mesh{
		Positions: prim.Positions,
		Normals:   prim.Normals,
		UVs:       prim.TexCoords0,
		Indices:   prim.Indices,
	},
	Targets: targets,
	Weights: gltf.ResolveWeights(doc, nodeIdx),
}, render3d.MeshUpload{Label: "character", Retained: true})

// Each frame before recording draws:
if sampled, ok := gltf.SampleMorphWeights(anim, nodeIdx, animTime, weights); ok {
	weights = sampled
}
_ = morph.SetWeights(weights) // marks dirty only when a weight actually changes
morph.Update(dev)             // blends on CPU and calls dev.WriteBuffer only when dirty
morph.Draw(pass)
```

- **Dirty tracking**: `SetWeights` compares against active weights and marks the mesh dirty only when at least one weight changes; `Update` skips both CPU blending and `Device.WriteBuffer` when clean.
- **Live object-space bounds**: `GPUMorphMesh.Bounds` evaluates pending CPU blends on demand (caching the result so `Update` does not blend twice) and keeps the underlying `GPUMesh.Bounds` in sync for frustum culling.
- **Tangents**: the vertex layout has no tangent, so `GPUMorphMesh.Tangents` returns the base `Tangents` morphed for the current weights by `MorphTangents`, which adds the weighted tangent deltas to xyz, keeps W, and re-orthonormalises against the morphed normal, for a normal-mapped pipeline that keeps its own tangent buffer.
- **Device-loss restore**: with `MeshUpload.Retained`, NSGo recreates the vertex buffer with the last uploaded morphed bytes after a device loss; if `SetWeights` is called while the device is lost, the mesh stays `Dirty` so the first `Update` after restore uploads the pending pose.
- **GPU vertex-shader morph targets, combined morph + skinning, and instanced morph weights** (#4293): `NewGPUMorphTable` packs immutable per-vertex position, optional normal, optional `MorphTarget.Tangents`, and optional UV set 0 `MorphTarget.TexCoords` deltas (read by `morph_uv` in WGSL) into a 2D `FormatRGBA32Float` texture (2D row-wrapped for arbitrary vertex and 52+ ARKit target counts, read via WGSL `textureLoad` without vertex storage buffers or linear float filtering) paired with a dynamic-offset 528-byte active-weight uniform ring buffer (`MaxActiveMorphTargets = 64`, `BeginFrame()` resets cursors and flushes retired growth rings). Weight updates upload only the compact uniform slot with zero vertex-buffer re-uploads and match CPU `EvalMorphVertex` / `EvalMorphVertexTangent`. `NewGPUMorphSkinGroup` combines `GPUSkinPalette` and `GPUMorphTable` into one bind group (`MorphSkinWGSL`, `MorphSkinBindGroupLayout`) so morph deltas evaluate before skeletal skinning (glTF 2.0 order) within the 4-bind-group limit across `NewGPUMorphMeshPipeline`, `NewLitPBRMorphPipeline`, `NewGPUMorphSkinnedPipeline`, `NewLitPBRMorphSkinnedPipeline`, and directional shadow caster passes (`NewMorphShadowPipeline`, `NewMorphSkinnedShadowPipeline`, `DirectionalShadowMap.DrawMorphCaster`, `DrawMorphSkinnedCaster`), with `scenemodel.NewPartGPUMorphSkin` bridging `Drawable` parts directly. `NewInstancedMorphMesh` / `NewInstancedMorphMeshShared` pack per-instance morph weights into a ring-suballocated 2D `FormatRGBA32Float` texture alongside per-instance transforms (`InstancedMeshLayout`) to draw distinct per-instance morph poses in a single instanced draw call (`NewInstancedMorphMeshPipeline`, `NewLitPBRInstancedMorphPipeline`, `NewInstancedMorphShadowPipeline`, `DirectionalShadowMap.DrawInstancedMorphCaster`). `FormatRGBA32Float` textures need `dev.SupportsFormat(gpu.FormatRGBA32Float)`, which NSGo reports on every native backend; where it is false these constructors and `scenemodel.NewPartGPUMorphSkin` return `gpu.ErrUnsupported`, so fall back to the CPU `GPUMorphMesh` there.

## GPU skinning (`SkinnedMesh`, `GPUSkinnedMesh`, `GPUSkinPalette`)

`SkinnedMesh` extends `Mesh` with per-vertex glTF skinning attributes (`Joints [][4]uint16` and `Weights []math3d.Vec4`) and optional `JointCount`, and shares `Mesh`'s optional CPU per-vertex attributes (`Colors []core.Color`, `LinearColors []math3d.Vec4`, `Tangents []math3d.Vec4`, and `UV2s []math3d.Vec2`, each empty or one finite entry per position). `SkinnedMeshFromGLTF` and `SkinnedMeshesFromGLTFNode` extract and validate triangle primitives from a loaded `gltf.Document` (forwarding `Tangents`, `TexCoords1` as `UV2s`, `TEXCOORD_2` and up as `ExtraUVs`, `COLOR_0` as `LinearColors` and `COLOR_1` and up as `ExtraColors`), checking joint bounds and normalizing each vertex's four weights so they sum to 1 (falling back to `(1, 0, 0, 0)` when all four weights are zero). A vertex with more than four influences across the primitive's `JOINTS_n` / `WEIGHTS_n` sets keeps its four largest (`MaxSkinInfluences`), as `GLTFSkinInfluences` selects them: one joint's weights in several slots add up, ties keep set and slot order, and a vertex whose later sets carry no weight keeps `JOINTS_0` / `WEIGHTS_0` as written. `GLTFSkinInfluences` also returns the share of the vertex's weight dropped, and `GLTFSkinInfluenceLoss` sums it over a primitive as a `SkinInfluenceLoss` (vertices affected and largest share dropped). `UploadSkinnedMesh` uploads the interleaved 64-byte vertex buffer (positions, normals, UVs, joints, and weights only; optional `Colors`, `LinearColors`, `Tangents`, and `UV2s` are validated but ignored on upload) and optional index buffer (`uint16` up to 65,535 vertices, `uint32` beyond) as a scope-owned `GPUSkinnedMesh` with optional `Retained` device-loss restoration.

Every skinned mesh shares one interleaved little-endian layout (`SkinnedVertexLayout`), extending `MeshVertexLayout` at locations 0..2:

| Attribute | `@location` | Format | Offset |
| --- | --- | --- | --- |
| position | 0 (`SkinnedPositionLocation`) | `float32x3` | 0 |
| normal | 1 (`SkinnedNormalLocation`) | `float32x3` | 12 |
| UV | 2 (`SkinnedUVLocation`) | `float32x2` | 24 |
| joints | 3 (`SkinnedJointsLocation`) | `uint32x4` | 32 |
| weights | 4 (`SkinnedWeightsLocation`) | `float32x4` | 48 |

`GPUSkinPalette` stores up to `MaxSkinJoints` (128) joint matrices in a portable uniform buffer (`SkinUniformSize` = 8,192 bytes, fitting comfortably below WebGL 2 and OpenGL ES 3.0's 16 KiB `MAX_UNIFORM_BLOCK_SIZE` minimum). Unused joint slots are padded with identity matrices. `AppendJointMatrices` and `SkinJointMatrices` / `SkinJointMatricesWithTransform` (which compute glTF 2.0 `jointNode.WorldMatrix * InverseBindMatrices[i]` from `doc.Nodes[].WorldMatrix`) reuse caller storage with zero allocations.

Three pipelines draw a `GPUSkinnedMesh`, each binding the palette at its own group, because WebGPU and WebGL 2 guarantee only four bind groups and the lit and material pipelines already use groups 0 to 2:

| Pipeline | Shader | Palette group | Not combinable with |
| --- | --- | --- | --- |
| `NewSkinnedMeshPipeline` (unlit, colored by normal) | `SkinnedMeshWGSL` | `SkinGroup` (1) | |
| `NewLitPBRPipelineWithOptions` with `LitPBRPipelineOptions.SkinLayout` (scene lights) | `LitPBRSkinnedWGSL` | `LitPBRSkinGroup` (3) | `FogLayout`, `IBLLayout`, `ShadowLayout`, `SpotShadowLayout`, `PointShadowLayout` |
| `NewMaterialPipeline` with `MaterialPipelineOptions.SkinLayout` (glTF material with textures) | `MaterialSkinnedWGSL` | `MaterialSkinGroup` (2) | `FogLayout` |

`SkinWGSL` declares the uniform block at group 1 and the portable `skin_position` / `skin_normal` vertex helpers matching CPU `SkinVertex`, for custom shaders that bind nothing else at group 1.

Joint matrices come in two conventions. `SkinJointMatrices` returns world-space joints, so the skinned vertex is already in world space. anim3d's `Player.SkinMatricesForNode` returns mesh-local joints, `inverse(meshWorld) * jointWorld * IBM`, and the Player keeps its own world matrices instead of writing `doc.Nodes`. Upload mesh-local joints with `GPUSkinPalette.UpdateWithTransform` and the mesh node's world matrix (`Player.WorldTransform`), or pass that matrix as the lit PBR draw's model; otherwise the mesh node's own transform (CesiumMan's Z-up rotation) is lost. A lit CesiumMan animated by anim3d:

```go
doc, _ := gltf.LoadFS(assetsFS, "CesiumMan.gltf")
const meshNode = 2
skinnedMeshes, _ := render3d.SkinnedMeshesFromGLTFNode(doc, meshNode)
player, _ := anim3d.NewPlayer(doc)
_ = player.Play(0)

// In gpu.View OnReady:
camBuf, _ := render3d.NewCameraBuffer(cx, dev)
lights, _ := render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{})
draw, _ := render3d.NewPBRDrawBuffer(cx, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), true)
palette, _ := render3d.NewGPUSkinPalette(cx, dev, render3d.SkinPaletteOptions{Label: "hero", Retained: true})
gpuMesh, _ := render3d.UploadSkinnedMesh(cx, dev, skinnedMeshes[0], render3d.MeshUpload{Label: "hero", Retained: true})
pipe, _ := render3d.NewLitPBRPipelineWithOptions(cx, dev, camBuf.Layout(), lights.Layout(), draw.Layout(), render3d.LitPBRPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	SkinLayout:  palette.Layout(),
})

// Each frame:
player.Step(dt)
joints, _ := player.SkinMatricesForNode(meshNode) // mesh-local
_ = palette.Update(frame.Device(), joints)
draw.Write(frame.Device(), render3d.NewPBRDrawUniform(player.WorldTransform(meshNode), mat))
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lights.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, draw.BindGroup())
pass.SetBindGroup(render3d.LitPBRSkinGroup, palette.BindGroup())
gpuMesh.Draw(pass)
```

Without anim3d, pose the document with `doc.Animations[i].Apply(doc, t)` and `doc.ComputeWorldMatrices()`, then call `palette.UpdateFromGLTF(dev, doc, skinIndex)` (zero allocations) and draw with an identity model.

- **Bounds**: `SkinnedMesh.Bounds` and `GPUSkinnedMesh.Bounds` cover the unskinned positions in the mesh's own space, not the drawn mesh. For culling and camera framing use `SkinnedBounds(gpuMesh.Bounds(), joints)`, the union of that box under every joint matrix, which contains the skinned mesh in any pose.
- **Scalable bone-texture GPU skinning, full PBR/shadow/fog/IBL/tangent parity, and instanced skinned crowds** (#4292): `SkinnedMesh.Validate`, `SkinnedMeshFromGLTF`, and `SkinJointMatricesWithTransform` accept up to `MaxBoneTextureJoints` (4,096) joints while `GPUSkinPalette` retains its 128-joint (`MaxSkinJoints`) uniform buffer for backward compatibility. `NewGPUBoneTexture` packs 4 `FormatRGBA32Float` texels per `mat4x4<f32>` into a 2D row-wrapped texture sampled via WGSL `textureLoad` (portable across backends where `dev.SupportsFormat(gpu.FormatRGBA32Float)` is true—including WebGPU, Metal, Vulkan, WebGL 2, GLES 3.0 with float textures, and the software GPU without compute or vertex storage buffers—with automatic CPU skinning fallback when `FormatRGBA32Float` is unavailable) paired with a dynamic-offset uniform ring and row suballocation (`BeginFrame()` resets cursors and flushes retired growth allocations). `UploadFullSkinnedMesh` uploads an immutable 104-byte `FullSkinnedVertexLayout` (`GPUFullSkinnedMesh`) carrying positions, normals, UVs, joints, weights, tangents (`.w` handedness preserved and flipped on negative-determinant bone/model transforms), linear RGBA vertex colors, and UV2s. `NewGPUScalableSkinDraw` (Group 2: `PBRDrawUniform` + `GPUBoneTexture` + optional tangent-space normal map) and `NewGPUScalableSkinEnv` (Group 3: combined Fog + DirectionalShadow + IBL) resolve the Group 3 collision within WebGPU's 4-bind-group ceiling across `NewScalableSkinnedMeshPipeline`, `NewLitPBRScalableSkinnedPipeline`, and depth-only shadow pipelines (`NewScalableSkinnedShadowPipeline`, `NewLocalScalableSkinnedShadowPipeline`, `NewCascadedScalableSkinnedShadowPipeline` with `DrawScalableSkinnedCaster` on `DirectionalShadowMap`, `CascadedShadowMap`, `SpotShadowAtlas`, and `PointShadowMap`). `NewInstancedSkinnedMesh` / `NewInstancedSkinnedMeshShared` (`MultiSkinnedMesh`, `SkinnedInstanceLayout`) pack per-instance or shared skeleton poses (`SetInstances`, `SetInstancesWithSharedPoses`) into a shared `GPUBoneTexture` and draw animated character crowds in one instanced draw call (`NewInstancedSkinnedMeshPipeline`, `NewLitPBRInstancedSkinnedPipeline`, `NewInstancedSkinnedShadowPipeline`, `DirectionalShadowMap.DrawInstancedSkinnedCaster`). `scenemodel.Renderer` uses GPU bone-texture skinning by default for standard skinned meshes (both `<= 128` and `> 128` joints) across main Lit PBR + shadows + fog + IBL + normal maps + vertex colors + shadow passes with zero per-frame full vertex-buffer re-uploads (`SkinVertexUploadCount() == 0`), while preserving `Drawable.PosedMesh` CPU readback and CPU fallback (`RendererOptions.DisableGPUSkinning`, CPU `MeshCollider` sync, or devices lacking `FormatRGBA32Float`).
- **Weights**: weights are divided by their largest component before they are summed, so large finite weights normalize instead of overflowing.
- **Tests**: CesiumMan and RiggedSimple are drawn on the full and `nsgotest.NoGPUCompute` (WebGL 2 / GLES 3.0) profiles and compared with CPU `SkinVertex` renders; CesiumMan's bind pose is checked against the mesh node's world matrix, and the lit and material pipelines are checked with both joint conventions.

## Metallic-roughness materials (`Material`, `MaterialDefaults`, `GPUMaterial`)

`Material` (aliased as `MetallicRoughnessMaterial`) represents a glTF 2.0 metallic-roughness PBR surface with base color (`BaseColorFactor`, `BaseColorTexture`), metallic-roughness (`MetallicFactor`, `RoughnessFactor`, `MetallicRoughnessTexture` using the glTF G = roughness, B = metallic channel packing), tangent-space normal mapping (`NormalTexture`, `NormalScale`), ambient occlusion (`OcclusionTexture`, `OcclusionStrength`), emissive (`EmissiveFactor`, `EmissiveTexture`), alpha modes (`AlphaOpaque`, `AlphaMask` with `AlphaCutoff`, `AlphaBlend`), and `DoubleSided` back-face normal flipping.

Create one shared `MaterialDefaults` per `gpu.Device` to own the `MaterialGroup` (group 1) bind group layout (plus the unlit one, `UnlitLayout`, described under [Unlit materials and vertex colors](#unlit-materials-and-vertex-colors-unlitmaterial-coloredmesh)), default linear-repeat sampler, and 1×1 fallback textures (white sRGB for missing base color, white linear for missing metallic-roughness/occlusion, flat `(128, 128, 255, 255)` for missing normal maps, and black for missing emissive maps). Because every `GPUMaterial` binds those fallbacks for omitted slots, all materials share one bind group layout with zero pipeline permutations:

```go
defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})
pipe, err := render3d.NewMaterialPipeline(cx, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	AlphaMode:   render3d.AlphaOpaque,
})

mat := render3d.DefaultMaterial()
mat.BaseColorFactor = [4]float32{0.95, 0.78, 0.34, 1}
mat.MetallicFactor = 1.0
mat.RoughnessFactor = 1.0
mat.MetallicRoughnessTexture = mrTex // G = roughness, B = metallic
mat.NormalTexture = normalTex        // tangent-space normal map (+X right, +Y up, +Z out)

gpuMat, err := render3d.NewGPUMaterial(cx, dev, defaults, mat, render3d.MaterialUpload{
	Label:    "brushed-gold",
	Retained: true,
})

// In OnFrame, alongside CameraGroup (group 0):
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
gpuMat.Bind(pass) // binds at MaterialGroup (group 1)
mesh.Draw(pass)
```

- **Zero-allocation uniform encoding and dynamic updates**: `MaterialUniforms.AppendUniformData` and `Encode` write the 16-byte-aligned 64-byte uniform block (`MaterialUniformSize`) with zero allocations when capacity is available. `GPUMaterial.Update(dev, m)` updates scalar factors and flags in place without recreating the bind group; passing `dev` explicitly lets retained materials stay updatable after a device loss and restore.
- **Portable normal mapping and Cook-Torrance GGX shading**: `MaterialWGSL` (built from `CameraWGSL` + `MaterialBindingsWGSL`) derives an API-independent tangent frame from screen-space `dpdx`/`dpdy` derivatives (Cramer's rule across Metal, D3D11, OpenGL, WebGPU, WebGL 2, and GLES 3.0) and falls back to a deterministic orthonormal frame when derivatives or UVs are degenerate, so standard 32-byte `MeshVertexLayout` meshes get accurate normal mapping without extra vertex attributes.
- **Vertex colors (`COLOR_0`) on metallic-roughness & lit PBR pipelines**: set `MaterialPipelineOptions.VertexColors: true` (compiles `MaterialColoredWGSL`, or its fog / linear-output variant) or `LitPBRPipelineOptions.VertexColors: true` (compiles `LitPBRColoredWGSL`, or its fog, IBL, shadow, spot/point shadow, CSM, or linear-output variant) to draw a `GPUColoredMesh` (`ColoredVertexLayout`, `@location(3)` linear RGBA). Per glTF 2.0 §3.7.2.1, the shader multiplies `base_color` (RGB and alpha) by the linear vertex color before `AlphaMask` cutoff and PBR shading. `VertexColors` cannot be combined with `SkinLayout` (`SkinnedVertexLayout` has no vertex color attribute).
- **CPU reference and golden tests**: `EvaluateMaterial` (with `MaterialEvalInput.VertexColor` and `HasVertexColor`, defaulting to `[1, 1, 1, 1]` when unset) implements the exact same Cook-Torrance GGX BRDF, hemisphere ambient, normal perturbation, alpha cutoff, and Reinhard + sRGB tone mapping in pure Go; `PBRMaterial.WithVertexColor` folds a linear vertex color into `PBRMaterial` for `ShadePoint` / `EvaluatePBR` / `EvaluateIBL`. `render3d`'s tests verify GPU pixel readback directly against `EvaluateMaterial` and `ShadePoint`, render the Khronos `VertexColorTest` sample end-to-end, compare golden reference renders (`pbr_metallic_roughness_ramp.png` and `pbr_textured_normal_maps.png`), and check `gpu.View` execution on both the full and `nsgotest.NoGPUCompute` (WebGL 2 / GLES 3.0) profiles; `UPDATE_GOLDEN=1` rewrites the golden PNGs.

### glTF 2.0 materials and textures (`UploadGLTFMaterials`, `GLTFMaterialSet`)

`UploadGLTFMaterials` maps every material, texture, image, and sampler in a loaded `*gltf.Document` onto `render3d`'s `Material`, `GPUMaterial`, `GPUTexture`, and `GPUSampler` types:

```go
doc, err := gltf.LoadFS(assetsFS, "DamagedHelmet.gltf")
matSet, err := render3d.UploadGLTFMaterials(cx, dev, defaults, doc, render3d.GLTFMaterialUpload{
	Label:    "DamagedHelmet",
	Retained: true, // recovers uploaded textures, samplers, and materials across device loss
})
defer matSet.Close()

// Resolve per-primitive material (with optional KHR_materials_variants support and -1 default fallback):
gpuMat := matSet.MaterialForVariant(prim, "NightOps") // or matSet.MaterialForPrimitive(prim, -1)
gpuMat.Bind(pass)
gpuMesh.Draw(pass)
```

- **Automatic color-space separation & deduplication**: `baseColorTexture` and `emissiveTexture` upload with `SRGB: true` (`FormatRGBA8UnormSRGB`), while `metallicRoughnessTexture`, `normalTexture`, and `occlusionTexture` upload as linear (`FormatRGBA8Unorm`). Referenced glTF images are decoded once per image index and deduplicated on the GPU by `(imageIndex, sRGB)`, so packed ORM maps shared between `occlusionTexture` and `metallicRoughnessTexture` (or shared across multiple materials) upload only once; if the same image is used as both a color map and a data map, each color space receives its own GPU texture.
- **glTF 2.0 samplers & mipmaps**: `SamplerOptionsFromGLTF` maps all six glTF filter modes and three wrap modes (`Repeat`, `ClampToEdge`, `MirroredRepeat`), defaulting omitted wrap modes to `AddressRepeat` (required by assets whose UVs wrap outside `[0, 1]`, such as `DamagedHelmet`'s `V ∈ [1, 2]`) and omitted filters to trilinear filtering with CPU-generated mipmaps. A texture without a sampler gets the same glTF default sampler as an empty sampler object. The non-mipmapped `NEAREST` and `LINEAR` min filters clamp the level of detail to the base level, so they stay sharp when the same image is also uploaded with mips for another sampler. `GLTFMaterialUpload.MaxAnisotropy` applies anisotropy only to all-linear samplers so nearest samplers stay WebGPU-valid; `DisableMipmaps` turns off mip chains when desired.
- **Extensions, metadata & default material**: `GLTFMaterialSet` always uploads a glTF 2.0 default material returned by `DefaultMaterial()` and `Material(-1)` for unassigned primitives. `KHR_materials_emissive_strength` is folded into `EmissiveFactor`, and a negative `normalTexture.scale` flips the normal map's X and Y as the specification allows. `Info(i)` / `InfoForVariant(prim, name)` expose `GLTFMaterialInfo` with the `KHR_materials_unlit` flag (`Unlit`) and per-slot `GLTFTextureSlot` UV metadata (`EffectiveTexCoord`, `Transform` for `KHR_texture_transform`).
- **What `MaterialWGSL` does not draw**: the shader lights every material and samples every texture with the mesh's `TEXCOORD_0` and no transform. Unlit materials, texture transforms and other UV sets are recorded but not applied, so such assets draw wrong unless you handle them. `GLTFMaterialInfo.Unsupported()` lists these cases for a material and `GLTFTextureSlot.NeedsUVBake()` reports a slot that needs its UVs baked into the mesh (for example with `Document.TransformTexCoords`) or a custom shader.
- **Khronos reference verification**: `render3d`'s tests render the Khronos `DamagedHelmet` sample and check it against the asset's own base color image: a probe texture reads back the UV of every pixel, and the render must match the decoded JPEG under glTF's UV origin, sRGB color and channel order far better than under a flipped V, a linear upload or swapped channels. The tests also compare the render with `render3d/testdata/damagedhelmet/reference.png` to catch regressions and verify `gpu.View` parity across both the full and `nsgotest.NoGPUCompute` (WebGL 2 / GLES 3.0) profiles as well as `Retained` device-loss restoration. The model is licensed CC-BY-NC-4.0, so its directory is a separate module that is left out of the published `github.com/nsgo-dev/nsgo-game` module, and these tests skip when it is absent.

### Extended PBR materials: emissive strength, clearcoat, and transmission (`GPUExtendedMaterial`, `TransmissionBackground`)

`Material` also carries fields for `KHR_materials_clearcoat` (`ClearcoatFactor`, `ClearcoatRoughnessFactor`, `ClearcoatTexture`, `ClearcoatSampler`, `ClearcoatRoughnessTexture`, `ClearcoatRoughnessSampler`, `ClearcoatNormalTexture`, `ClearcoatNormalSampler`, `ClearcoatNormalScale`), `KHR_materials_transmission` (`TransmissionFactor`, `TransmissionTexture`, `TransmissionSampler`), and dielectric index of refraction (`IOR`, defaulting to `DefaultMaterialIOR = 1.5`), while `KHR_materials_emissive_strength` folds directly into HDR `EmissiveFactor` values (`> 1.0`, rendered cleanly into an `HDRTarget` with `LinearOutput: true`, `BloomPass`, and `ToneMapPass`).

Plain `GPUMaterial` and `MaterialDefaults` keep their lean 11-binding layout unchanged for ordinary metallic-roughness assets. For surfaces that use clearcoat, transmission, or custom IOR, use `ExtendedMaterialDefaults`, `GPUExtendedMaterial` (or `UploadGLTFExtendedMaterials`), and `NewExtendedMaterialPipeline`:

```go
extDefs, err := render3d.NewExtendedMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})
transBG, err := render3d.NewTransmissionBackground(cx, dev, render3d.TransmissionBackgroundOptions{
	Retained: true,
	SRGB:     true, // true when sampling an sRGB-encoded RGBA8Unorm opaque pass; false for HDRTarget
})
pipe, err := render3d.NewExtendedMaterialPipeline(cx, dev, camBuf.Layout(), extDefs.Layout(), render3d.ExtendedMaterialPipelineOptions{
	DepthFormat:        gpu.FormatDepth24Plus,
	LightLayout:        lightBuf.Layout(), // optional LightRig at ExtendedLightGroup (2)
	TransmissionLayout: transBG.Layout(),  // optional per-frame background at TransmissionBackgroundGroup (3)
})

// Upload glTF materials (base PBR + clearcoat + transmission + emissiveStrength + IOR):
matSet, err := render3d.UploadGLTFExtendedMaterials(cx, dev, extDefs, doc, render3d.GLTFMaterialUpload{
	Label:    "Sunglasses",
	Retained: true,
})

// Each frame: render opaque scene to opaqueRT, update the single per-frame TransmissionBackground, then draw transmissive draws:
_ = transBG.SetTexture(dev, opaqueRT.Color, true) // or transBG.SetDynamicResolution(dev, dynTarget, nil, 0, 0, true)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
pass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
transBG.Bind(pass) // @group(3) TransmissionBackgroundGroup (or BindAt(..., MaterialTransmissionBackgroundGroup) without LightLayout)
matSet.ExtendedMaterial(prim.Material).Bind(pass) // @group(1) MaterialGroup
mesh.Draw(pass)
```

- **UV-aligned clearcoat normal mapping**: `ExtendedMaterialBindingsWGSL` reuses the same Cramer's-rule `dpdx`/`dpdy` cotangent-frame normal perturbation helper (with deterministic orthonormal fallback) on the geometric normal for `ClearcoatNormalTexture` independently of the base `NormalTexture`, honoring positive and negative `ClearcoatNormalScale`.
- **Per-frame transmission background and dynamic resolution**: `TransmissionBackground` keeps the opaque scene color texture out of per-material bind groups so resizing the swapchain or scaling a `DynamicResolutionTarget` updates only one pass-level bind group. Screen UVs are derived from `frag_pos.xy / vec2<f32>(textureDimensions(transmission_bg_tex))`, scaled and half-texel clamped by `SetViewport` / `SetDynamicResolution` so unused padding texels never bleed.
- **CPU parity and Khronos golden tests**: `EvaluateMaterial`, `EvaluatePBR`, `ShadePoint`, and `ShadePointWithBackground` evaluate clearcoat, transmission, and IOR on the CPU to match the GPU shaders. Tests verify GPU-vs-CPU parity, `DynamicResolutionTarget` resizes across 0.5×–1.0× scales, `gpu.View` execution on both full and `nsgotest.NoGPUCompute` (WebGL 2 / GLES 3.0) profiles, `Retained` device-loss restoration, and golden renders of the Khronos `EmissiveStrengthTest` (`khronos_emissive_strength.png`), `TextureTransformMultiTest` clearcoat panels (`khronos_clearcoat.png`), and `SunglassesKhronos` (`khronos_transmission.png`).

## Unlit materials and vertex colors (`UnlitMaterial`, `ColoredMesh`)

`ColoredMesh` and `GPUColoredMesh` extend `MeshVertexLayout` (locations 0–2) with a linear RGBA vertex color attribute at `@location(3)` (`ColoredVertexLayout`, stride 48 bytes) for glTF `COLOR_0`. When `Colors` is empty, `AppendVertexData` writes linear opaque white `(1, 1, 1, 1)` per vertex so colored and uncolored meshes share one pipeline. `ColoredMeshFromGLTF` extracts triangle primitives from a `gltf.Document` including `COLOR_0` (expanding VEC3 RGB to alpha `1.0`) and `KHR_texture_transform` UVs on `baseColorTexture`.

`UnlitMaterial`, `GPUUnlitMaterial`, `UnlitWGSL`, and `NewUnlitPipeline` implement glTF `KHR_materials_unlit` surfaces unaffected by scene lighting (`baseColorFactor * baseColorTexture * vertexColor` in linear space, followed by alpha handling and IEC 61966-2-1 linear-to-sRGB encoding). They share the metallic-roughness types where the two overlap: `AlphaMode`, `MaterialGroup` (group 1), `MaterialUpload`, `GLTFMaterialUpload`, `SamplerOptionsFromGLTF`, and the per-device `MaterialDefaults`, which also owns the unlit bind group layout (`MaterialDefaults.UnlitLayout`):

```go
defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})

cm, err := render3d.ColoredMeshFromGLTF(doc, 0, 0)
gpuMesh, err := render3d.UploadColoredMesh(cx, dev, cm, render3d.MeshUpload{Label: "sign", Retained: true})

gpuMat, err := render3d.UploadGLTFUnlitMaterial(cx, dev, defaults, doc, 0, render3d.GLTFMaterialUpload{
	Label:    "sign-unlit",
	Retained: true,
})
pipe, err := render3d.NewUnlitPipeline(cx, dev, camBuf.Layout(), defaults.UnlitLayout(), render3d.UnlitPipelineOptions{
	AlphaMode:   gpuMat.Material().AlphaMode,
	DoubleSided: gpuMat.Material().DoubleSided,
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true,
})

// In OnFrame:
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
gpuMat.Bind(pass) // binds @group(1) (MaterialGroup)
gpuMesh.Draw(pass)
```

- **Fallback texture and sampler**: when `UnlitMaterial.BaseColorTexture` or `BaseColorSampler` is nil, `NewGPUUnlitMaterial` binds the shared `MaterialDefaults.WhiteSRGB()` texture and `MaterialDefaults.Sampler()`, so textureless unlit materials allocate nothing beyond their 32-byte uniform buffer.
- **Alpha modes and culling**: `AlphaOpaque` forces output alpha to `1.0` with depth writes enabled; `AlphaMask` discards fragments with combined alpha `< AlphaCutoff` (default `0.5`) and outputs `1.0`; `AlphaBlend` enables straight-alpha blending (`gpu.BlendAlpha`) with depth writes disabled. `DoubleSided` switches culling from `gpu.CullBack` to `gpu.CullNone`. `BaseColorFactor` must lie in `[0, 1]`, as for `Material`.
- **Target color space and CPU parity**: `NewUnlitPipeline` selects `fs_main` (linear-to-sRGB in shader) for non-sRGB targets such as `FormatRGBA8Unorm`, and `fs_linear` (linear output) for sRGB targets (`ColorFormat.IsSRGB()`, where the hardware encodes on write) or when `LinearOutput` is set for an `HDRTarget`. `NewMaterialPipeline` and the lit PBR pipelines always encode in the shader and do not switch on an sRGB format, so when unlit and PBR draws share a pass, give them a non-sRGB target. `EvaluateUnlit` provides the matching pure-Go CPU reference (`Linear`, `SRGB`, `Discarded`, `RGBA8()`, `BlendOver()`).
- **Vertex colors in both unlit and PBR pipelines**: `ColoredVertexLayout` and `GPUColoredMesh` work with `NewUnlitPipeline`, with `NewMaterialPipeline` when `MaterialPipelineOptions.VertexColors` is set (`MaterialColoredWGSL`), and with `NewLitPBRPipelineWithOptions` when `LitPBRPipelineOptions.VertexColors` is set (`LitPBRColoredWGSL` and its fog, IBL, shadow, and CSM variants). Without `VertexColors`, the metallic-roughness and lit PBR pipelines keep `MeshVertexLayout` unchanged.
- **Zero-allocation uniform updates and device-loss recovery**: `AppendUnlitUniforms` writes the 32-byte uniform block with zero allocations when given capacity; `GPUUnlitMaterial.Update(dev, mat)` updates parameters in place without caching a `*gpu.Device` pointer, so materials created with `Retained: true` survive device loss and remain updatable after restoration. NSGo restores a bind group layout only when a restored bind group uses it, so `MaterialDefaults.UnlitLayout()` comes back only while a retained `GPUUnlitMaterial` exists; `MaterialDefaults.Valid` does not cover it.
- **glTF helpers**: `UnlitMaterialFromGLTF` validates that a glTF material declares `KHR_materials_unlit` (returning `ErrInvalidUnlitMaterial` otherwise). `UploadGLTFUnlitMaterial` and `UploadGLTFMaterials` upload embedded or external `baseColorTexture` and PBR map images (routing `KHR_texture_basisu` KTX2 textures through `LoadKTX2` with sRGB for base color/emissive and linear for data maps, and PNG/JPEG/WebP through `UploadTexture`) with samplers from `SamplerOptionsFromGLTF` (so a non-mipmapped `minFilter` stays on level 0 even when mipmaps exist) and apply `GLTFMaterialUpload`'s mipmap, anisotropy and `Retained` options. A `baseColorTexture` with no supported image source returns `ErrInvalidUnlitMaterial` instead of drawing white.
- **Reference renders**: `render3d`'s tests draw the Khronos `UnlitTest` sample end to end (loader, `ColoredMeshFromGLTF`, `UploadGLTFUnlitMaterial`, `NewUnlitPipeline`) and require every covered pixel to be the sample's flat `#FF7F00` or `#007FFF`, compare a multi-mode unlit + vertex-color scene against `render3d/testdata/golden/unlit_vertex_colors_scene.png`, and verify `gpu.View` pixel parity against `EvaluateUnlit` on both the full and `nsgotest.NoGPUCompute` (WebGL 2 / GLES 3.0) profiles.

## Toon shading (`ToonMaterial`, `ToonRenderer`)

`ToonMaterial` and `ToonRenderer` draw cel/toon shading: quantized diffuse light bands (or a 1D color ramp texture), hard stepped Blinn-Phong highlights, Fresnel rim light, and inverted-hull outlines. The shaders (`ToonWGSL`, `ToonOutlineWGSL`) use only vertex and fragment stages, so they run on WebGPU, Metal, Vulkan, Direct3D 11, OpenGL 3.3, OpenGL ES 3.0, WebGL 2, and NSGo's software renderer:

```go
defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})
renderer, err := render3d.NewToonRenderer(cx, dev, render3d.ToonRendererOptions{
	CameraLayout: camBuf.Layout(),
	DepthFormat:  gpu.FormatDepth24Plus,
	Retained:     true,
})
spec := render3d.DefaultToonMaterial()
spec.BaseColorFactor = [4]float32{0.94, 0.34, 0.24, 1}
spec.OutlineWidth = 0.045
heroMat, err := renderer.NewMaterial(cx, dev, defaults, spec, "hero")

// Hard-edged meshes (boxes, low-poly props) need shared corner normals for a closed outline:
boxOutlineCPU, err := render3d.SmoothOutlineNormals(boxMesh)
boxOutline, err := render3d.UploadMesh(cx, dev, boxOutlineCPU, render3d.MeshUpload{Label: "box-outline"})

// In OnFrame, inside a render pass with a depth attachment:
light, err := render3d.ToonLightFromRig(rig) // or render3d.DefaultToonLight()
err = renderer.Draw(dev, pass, camBuf.BindGroup(), light,
	render3d.ToonDraw{Mesh: sphereMesh, Material: heroMat, Transform: sphereXform},
	render3d.ToonDraw{Mesh: boxGPU, OutlineMesh: boxOutline, Material: boxMat, Transform: boxXform},
)
```

- **Bands and ramps**: `Bands` selects 2 to 8 diffuse steps (`0` means `3`), blending from `ShadowColor` to fully lit across `N·L`; `BandSmoothness` in `[0, 0.5]` softens the band edges (`0` gives hard steps). A `RampTexture`, sampled at `u = clamp(N·L, 0, 1)`, replaces the bands with an artist-drawn color ramp; without its own `RampSampler` the material creates a linear-clamp sampler so the ramp's ends do not wrap.
- **Highlights**: `SpecularColor`, `SpecularPower` (`0` means `32`), `SpecularThreshold`, and `SpecularSmoothness` add a stepped Blinn-Phong highlight on lit surfaces; `RimColor`, `RimThreshold`, and `RimSmoothness` add a Fresnel rim based on `1 - N·V`.
- **Lights**: `ToonLight` holds one `DirectionalLight` key light, whose `N·L` is banded, and an `AmbientLight` fill, with the same conventions as a `LightRig`: `Direction` is the way the rays travel, a zero direction is an error, intensity `0` turns a light off, and errors wrap `ErrInvalidLight`. `ToonLightFromRig` takes the first directional light and the ambient fill of a scene's rig; point lights are not used.
- **Bind groups**: `CameraGroup` (0), `ToonMaterialGroup` (1, the same slot as `MaterialGroup`) and `ToonSceneGroup` (2, the per-draw model matrix and the key light, with a dynamic offset in `ToonRenderer`), plus `ToonSkinGroup` (3) for the joint palette of the skinned pipelines.
- **Materials**: `NewGPUToonMaterial` and `ToonRenderer.NewMaterial` take a shared `MaterialDefaults` and bind its white textures and sampler for omitted ones, as `NewGPUMaterial` does. `GPUToonMaterial.Update` rewrites the uniform block without allocating but cannot swap textures or samplers.
- **Outlines**: the outline pipeline (`NewToonOutlinePipeline`, `gpu.CullFront`) pushes back faces out along their normals by `OutlineWidth` and fills them with `OutlineColor`; an outline alpha of `0` or a width of `0` turns it off. The width is in world units, or with `OutlineClipSpace` in NDC y units, which gives `OutlineWidth × viewport height / 2` pixels in every direction at every distance as long as the camera's aspect ratio matches the viewport's. `SmoothOutlineNormals` averages the normals of vertices at the same position (coordinates equal after rounding to 1e-5), each corner weighted by its angle, and returns an error wrapping `ErrInvalidMesh` for an invalid mesh.
- **Drawing**: `ToonRenderer.Draw` draws the outlines first and the cel-shaded surfaces second, opaque and with depth writes. It can run any number of times before a submission, into one pass or several: each call writes its per-draw uniforms after the slots earlier calls of the frame used. Inside a `gpu.Frame` the slots rewind on their own when `dev.FrameIndex()` advances; code that submits with `dev.Submit` directly calls `ToonRenderer.Begin` once per frame (at most `MaxToonDrawsPerFrame` draws between two calls). `Draw` returns a `gpu.Error` for a nil or closed renderer, device, pass, or camera bind group. For blended toon surfaces, build pipelines with `NewToonPipeline` and `NewToonOutlinePipeline` and a `ToonPipelineOptions.Blend`.
- **Skinned characters** (#3636): with `ToonRendererOptions.SkinLayout` set to a `GPUSkinPalette.Layout()`, `NewToonRenderer` also builds the skinned pipelines (`ToonSkinnedWGSL`, `ToonSkinnedOutlineWGSL`), and `ToonRenderer.DrawSkinned` draws `ToonSkinnedDraw{Mesh, OutlineMesh, Palette, Material, Transform}` values: a `GPUSkinnedMesh` with its `GPUSkinPalette` bound at `ToonSkinGroup` (3), the last of the four bind groups WebGPU and WebGL 2 guarantee. The vertex stages skin each position and normal, apply `Transform`, and then band, highlight, rim-light and extrude the outline exactly as the static shaders do, so the outline follows the pose in world and clip space. As with lit PBR skinning, use an identity `Transform` with `SkinJointMatrices` (world-space joints), or the mesh node's world matrix with mesh-local joints such as anim3d's `Player.SkinMatricesForNode`. `Draw` and `DrawSkinned` share the frame's uniform slots and can be mixed; `DrawSkinned` returns a `gpu.Error` on a renderer built without `SkinLayout`. `NewToonPipeline` and `NewToonOutlinePipeline` take the same `ToonPipelineOptions.SkinLayout`. A face SDF shadow mode is not part of this yet.
- **VRM 1.0 MToon extensions**: `ToonMaterial` also supports `ShadeMultiplyTexture`, `ShadingShift` / `ShadingShiftTexture` / `ShadingShiftTextureScale`, `MatcapFactor` / `MatcapTexture` (view-space spherical lookup), `RimMultiplyTexture`, `GIEqualizationFactor` / `UniformGI`, `RenderQueueOffset` (stable draw sort order inside `ToonRenderer.Draw` and `DrawSkinned`), and deterministic UV animation (`UVAnimationMaskTexture` blue channel, `UVAnimationScrollX`, `UVAnimationScrollY`, `UVAnimationRotation`, `UVAnimationTime`). All new fields default to zero-cost backward-compatible behavior when omitted.
- **CPU reference and tests**: `EvaluateToon` and `ToonQuantizeBand` evaluate `ToonWGSL` in Go. `render3d`'s tests compare a multi-object scene with `render3d/testdata/golden/toon_scene.png` (`UPDATE_GOLDEN=1` rewrites it), draw in a headless `gpu.View` on both the full and `nsgotest.NoGPUCompute` profiles, restore a `Retained` renderer after a device loss, draw twice before one submission, and measure the clip-space outline on a wide viewport.

## Custom shader materials (`CustomMaterial`)

`NewCustomMaterial` compiles a custom 3D material written in **WGSL** (`ShaderWGSL`) or **Kage** (`ShaderKage`) with declared, strongly-typed parameters (`ShaderParamDesc`) onto an NSGo `gpu.Device`, managing its std140 uniform buffer, `@group(1)` bind group (`CustomMaterialGroup`, the same slot as `MaterialGroup`), 1×1 fallback textures, and render pipeline inside the owning `core.Scope`. Where `GPUMaterial` and `MaterialBindingsWGSL` give a custom shader the fixed glTF metallic-roughness bindings, `CustomMaterial` lets the shader declare its own parameters and textures:

```go
mat, err := render3d.NewCustomMaterial(cx, dev, render3d.CustomShaderDesc{
	Label:        "hologram",
	Language:     render3d.ShaderWGSL, // or render3d.ShaderKage
	CameraLayout: camBuf.Layout(),     // binds CameraWGSL at @group(0); omit for clip-space shaders
	DrawLayout:   draw.Layout(),       // optional PBRDrawBuffer at @group(2) for a per-draw model matrix
	DepthFormat:  gpu.FormatDepth24Plus,
	Cull:         gpu.CullBack,
	Retained:     true,                // survives GPU device loss and restore
	Params: []render3d.ShaderParamDesc{
		{Name: "intensity", Kind: render3d.ParamFloat, Default: float32(1.0)},
		{Name: "light_dir", Kind: render3d.ParamVec3, Default: math3d.Vec3{X: 0.4, Y: 0.85, Z: 0.35}},
		{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0xf0c878)},
		{Name: "albedo", Kind: render3d.ParamTexture},
	},
	Source: myWGSLSource,
})

// Update parameters at runtime and flush dirty bytes before drawing:
_ = mat.SetFloat("intensity", 1.5)
_ = mat.SetColor("tint", core.RGB(0x55d0ff))
_ = mat.SetTexture("albedo", tex, samp) // nil tex restores 1x1 fallback; nil samp uses default linear-repeat
_ = mat.Sync(dev)                       // 0 allocations when unchanged

// In OnFrame:
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
pass.SetBindGroup(render3d.PBRDrawGroup, draw.BindGroup())
mat.Draw(pass, mesh) // sets pipeline, binds @group(1), and draws mesh
```

- **Declared parameter types and std140 layout**: `ParamFloat` (`f32`), `ParamVec2` (`vec2<f32>`), `ParamVec3` (`vec3<f32>`), `ParamVec4` / `ParamColor` (`vec4<f32>`), `ParamInt` (`i32`), `ParamBool` (`u32`, `0`/`1` for portable uniform structs), `ParamMat3` (`mat3x3<f32>`, 16-byte aligned with 16-byte column stride, 48 bytes total in std140), `ParamMat4` (`mat4x4<f32>`, 64 bytes), `ParamTexture` (`texture_2d<f32>` + `<name>_sampler`), `ParamTexture3D` (`texture_3d<f32>`, WGSL only, gated on `Device.SupportsTexture3D`), `ParamTexture2DArray` (`texture_2d_array<f32>`, WGSL only), `ParamTextureCube` (`texture_cube<f32>`, WGSL only), `ParamDepthTexture` (`texture_depth_2d`, WGSL only; defaults to a non-filtering nearest `sampler`, or emits `sampler_comparison` when `ShaderParamDesc.Compare` is non-zero / not `CompareUndefined`), and `ParamStorageBuffer` (read-only `var<storage, read>`, WGSL only, up to `MaxCustomStorageBuffers` = 8 per stage, gated on `gpu.Features.StorageBuffers`, default element type `array<vec4<f32>>` or custom `ShaderParamDesc.StorageType`). Non-texture/non-storage parameters are packed automatically in declared order with WGSL/std140 alignment (`ComputeUniformLayout`, `ParamOffset`, `UniformSize`) at `@group(1) @binding(0)` (`material`), followed by each texture/sampler pair (`ParamBinding`) and storage buffer (`ParamStorageBinding`). Unset texture slots receive automatic 1×1(×1/×6) fallback textures (opaque white by default for color/3D/array/cube textures, customizable via `ShaderParamDesc.Default`, and a 1×1 `FormatDepth32Float` fallback for `ParamDepthTexture`), and unset storage buffers bind a zero-initialized 64-byte read-only fallback buffer.
- **WGSL and Kage shaders**: `ShaderWGSL` prepends `CameraWGSL` when `CameraLayout` is set and the source declares nothing in `@group(0)`, and prepends the generated `MaterialParams` / texture bindings unless `ManualBindings: true` (then the source declares `@group(1)` itself). `ShaderKage` parses Kage `var <Name> float|vec2|vec3|vec4|mat3|mat4|int|bool` declarations, helper functions, and `func Surface(uv vec2, normal vec3, worldPos vec3) vec4` (or `func Fragment(dst vec4, pos vec2) vec4`) and translates them into portable WGSL supporting `sample(<tex>, uv)` and `image0At(uv)`. `Prelude` adds the caller's WGSL after the generated declarations; the Kage builtin `sceneDecals(worldPos, normal, rgb)` calls the `scene_decals_draw` a `Prelude` declares, passing `pbr_draw.visibility`, so it needs `DrawLayout` too (`scenemodel` supplies both for [scene decals](scenemodel.md#custom-shader-materials)). Unlike 2D Kage, `Fragment`'s `pos` is the mesh's normalized UV rather than a texel position, `dst` is the fragment's framebuffer position, and `imageNAt` samples with the texture's sampler (linear-repeat by default), so it wraps instead of returning transparent outside the image. NSGo refuses WGSL operators that need parentheses, as browsers do: write `(a && b) || c` and `(x * k) ^ y`, not `a && b || c` or `x * k ^ y`, and `select((a < b), c > d, e)`, as an unparenthesized `<` and `>` in one argument list read as a template.
- **Placement and lights**: without `DrawLayout`, the Kage vertex stage passes positions and normals through unchanged, so `worldPos` and `normal` are in object space and the mesh draws where its vertices are. Set `DrawLayout` to a `PBRDrawBuffer`'s layout and bind its bind group at `PBRDrawGroup` (group 2): a Kage shader then transforms positions by the `PBRDrawUniform` model matrix and normals by its normal matrix, so `worldPos` and `normal` are in world space, while a WGSL shader declares the block itself as `LitPBRWGSL` does. `ExtraLayout` adds group 3 for bindings the shader declares, such as a `GPULightBuffer` declared with `LightWGSLForGroup(3)` (`LightWGSL` uses group 1, which holds the material) or a `DirectionalShadowMap` with `ShadowWGSL`; it requires `DrawLayout`. `Bind` and `Draw` bind only group 1, so the caller binds groups 0, 2 and 3.
- **Vertex inputs and shadow entries** (WGSL only, with `MeshVertexLayout` and no `InstanceLayouts`): `VertexInputs` declares extra mesh attributes read at `@location(3)` onward, in order, from a second vertex buffer at `VertexInputSlot`: `uv1` (`vec2<f32>`, `Mesh.UV2s`), `color0` (`vec4<f32>`, linear `LinearColors` or decoded `Colors`, white when absent), `joints0` (`vec4<u32>`), `weights0` (`vec4<f32>`) and `custom:_NAME` (`vec4<f32>` from `Mesh.Custom`), at most `MaxVertexInputs`. `UploadVertexInputs` builds that buffer from a `VertexInputSource` and `DrawWithInputs` (on the material or an instance) draws with it; `Draw` records nothing for such a material. A `@vertex` entry named by `ShadowEntry`, or one named `vs_shadow` when it is empty, replaces the depth shader when a `DirectionalShadowMap`, `CascadedShadowMap`, `VSMShadowMap`, `SpotShadowMap`, `SpotShadowAtlas`, `PointShadowMap` or `PointShadowAtlas` draws a `CustomCaster` through `DrawCustomCaster`: `camera` then holds the light (`view_proj` its view-projection, `eye` the direction toward a directional light or the position of a local one), `frame` holds the caster's `FrameBuffer` for a `Frame` material, group 1 holds the material's or the caster's instance's parameters, and the caller binds groups 2 and 3 as in the main pass, so a vertex-displaced surface casts its displaced shadow. Textures become visible to the vertex stage when either is declared.
- **Texture and storage-buffer swaps**: `Sync` keeps the bind groups of the 8 most recently bound texture/sampler/storage-buffer combinations, so alternating between a few resources (a flipbook, ping-pong render targets, or compute outputs) reuses them without allocating; evicted bind groups are retired safely and closed on `BeginFrame` or `Close` rather than mid-encoder.
- **Frame time and per-object values**: with `Frame: true`, group 0 also holds the `frame` uniform at `@binding(1)` (`FrameBinding`): `FrameWGSL` declares `frame.time` and `frame.delta` in seconds and the frame counter `frame.frame`, and is prepended after `CameraWGSL` when the WGSL or Kage source reads a field of `frame`. `NewFrameBuffer` builds that group around a `CameraBuffer` and `FrameBuffer.Write` updates it each frame; pass `FrameBuffer.Layout()` as `CameraLayout` and bind `FrameBuffer.BindGroup()` at `CameraGroup`. `NewInstance` returns a `CustomMaterialInstance` holding its own copy of the uniform values, with the same setters and `ApplyMap` (textures and storage buffers stay the material's), so objects sharing one pipeline draw with different values through `Sync` and `Draw` on their instances.
- **Strict validation and cross-backend checks**: Typed setters (`SetFloat`, `SetVec2`, `SetVec3`, `SetVec4`, `SetColor`, `SetInt`, `SetBool`, `SetMat3`, `SetMat4`, `SetTexture`, `SetTexture3D`, `SetTexture3DWithSampler`, `SetTexture2DArray`, `SetTexture2DArrayWithSampler`, `SetTextureCube`, `SetTextureCubeWithSampler`, `SetDepthTexture`, `SetDepthTextureWithSampler`, `SetRawDepthTexture`, `SetRawDepthTextureWithSampler`, `SetStorageBuffer`) and atomic `ApplyMap` reject unknown parameter names, type mismatches, non-finite values (`NaN`/`Inf`), non-depth textures or mismatched comparison samplers on `ParamDepthTexture`, buffers missing `gpu.UsageStorage`, and out-of-range values against optional `Min`/`Max` bounds with `*CustomMaterialError`, which matches both `ErrInvalidCustomMaterial` and `ErrInvalidMaterial` (and `gpu.ErrUnsupported` when `ParamStorageBuffer` or `ParamTexture3D` is requested on a device without support). Its `Line` is the source line, also for WGSL errors in code translated from Kage. `ApplyMap` binds a texture with the slot's default sampler (or the cubemap's own sampler for `ParamTextureCube`). `CompileCheck` / `CompileCheckDesc` verifies shader lowering and cross-backend pipeline compilation across MSL, HLSL, GLSL 3.30, GLSL ES 3.00 (WebGL 2 / Android), and WGSL without an active `gpu.View`. `ByteSize` reports the uniform buffer, fallback textures, and fallback storage buffer for `RenderStats` and `Budget`.
- **Custom vertex layouts and multi-stream instancing**: set `CustomShaderDesc.VertexLayout` to override slot 0 (for example `ColoredVertexLayout` or a custom `StepVertex` layout) and `CustomShaderDesc.InstanceLayouts` to declare one or more `InstanceStreamLayout` slots at `1..N`. `CustomShaderDesc.Validate` and `NewCustomMaterial` reject duplicate `@location` collisions across slot 0 and all instance streams, misaligned offsets, invalid strides, and limit overflows (`ErrInvalidCustomMaterial` / `ErrInvalidInstanceAttribute`). Draw with `DrawInstanced`, `DrawColoredInstanced`, `DrawInstancedGeometry`, `DrawInstancedGeometryRange`, or `BindInstanced`.
- **Multiple Render Targets (`ColorTargets`)**: set `CustomShaderDesc.ColorTargets` (`[]gpu.ColorTargetState`, up to `dev.Limits().MaxColorAttachments`, mutually exclusive with `ColorFormat`/`Blend`) on `ShaderWGSL` materials whose fragment entry point returns a struct with `@location(0)`, `@location(1)`, `@location(2)`, etc., with independent per-target `Format`, `Blend`, and `WriteMask` (zero defaults to `gpu.ColorWriteAll`; `ShaderKage` supports at most one color target). `CompileCheckDesc` verifies cross-backend MRT lowering, and `ColorTargets()` / `ColorTargetCount()` inspect the compiled targets. Pass `rt.ColorTargets()` directly from an MRT `RenderTexture` and bind its outputs into subsequent passes via `SetTexture(name, rt.ColorGPUTexture(i), samp)`.
- **Scene-wide override material (`scenemodel.Renderer.SetOverrideMaterial`)**: pass a caller-owned `*CustomMaterial` (compiled with `CameraLayout: r.CameraLayout()` and `DrawLayout: r.DrawLayout()`) to `scenemodel.Renderer.SetOverrideMaterial` to draw every planned opaque, transmissive, and transparent scene mesh with that shader while keeping frustum/layer culling, LODs, morphs, CPU-synced skinning, and world transforms (bypassing automatic batch instancing). Call `SetOverrideMaterial(nil)` to restore normal shading.
- **Reference renders**: `render3d`'s tests verify both WGSL and Kage custom materials against golden reference PNGs (`render3d/testdata/golden/custom_material_wgsl.png` and `custom_material_kage.png`), the shaders NSGo translates them to for all five backends, headless `gpu.View` rendering on both `full` and `nsgotest.NoGPUCompute` (WebGL 2 / GLES 3.0) profiles, `Retained` device-loss restoration, and zero-allocation steady-state updates; `UPDATE_GOLDEN=1` rewrites the reference images.

## Built-in PBR shader hooks (`PBRShaderHooks` / `HookedPBRMaterial`)

`NewHookedPBRMaterial` (or `Material.WithHooks`) extends the built-in glTF 2.0 metallic-roughness PBR shader with structured WGSL `VertexHook` and `SurfaceHook` snippets plus typed custom parameters (`[]ShaderParamDesc`, including `ParamMat3`, `ParamMat4`, `ParamTexture`, and `ParamStorageBuffer`) without rewriting lighting, shadows, IBL, clearcoat, sheen, SSAO, fog, or tone mapping:

```go
mat, err := baseMat.WithHooks(cx, dev, defaults, render3d.PBRShaderHooks{
	VertexHook: `
pos.y = pos.y + sin(pos.x * 2.0 + time) * params.wave_amp;
`,
	SurfaceHook: `
if (uv.x < params.dissolve) { discard; }
if (world_pos.y > params.snow_height) {
	base_color = vec3<f32>(0.92, 0.95, 1.0);
	roughness = 0.85;
}
`,
	ShadowAlphaTest: true,
	Params: []render3d.ShaderParamDesc{
		{Name: "wave_amp", Kind: render3d.ParamFloat, Default: float32(0.1)},
		{Name: "dissolve", Kind: render3d.ParamFloat, Default: float32(0.0)},
		{Name: "snow_height", Kind: render3d.ParamFloat, Default: float32(2.0)},
	},
}, render3d.HookedPBRMaterialOptions{
	Label:           "snow-dissolve",
	CameraLayout:    camBuf.Layout(),
	LightLayout:     clustered.Layout(),
	ClusteredLights: true,
	CSMLayout:       csm.Layout(),
	InlineFog:       true,
	EnableSSAO:      true,
	InlineIBL:       true,
	ToneMap:         render3d.ToneMapACES,
	DepthFormat:     gpu.FormatDepth32Float,
	Retained:        true,
})
```

- **Hook contract and deformed shadow casting**: `HookedPBRMaterial` targets standard (`GPUMesh`) and vertex-colored (`GPUColoredMesh`, via `VertexColors: true`) meshes (it does not target GPU skinning or multi-stream instancing; use `CustomMaterial` for instanced custom shaders). `VertexHook` runs before MVP and shadow-map projection with mutable `pos`, `world_pos`, `normal`, `world_normal`, `tangent`, and `uv` (plus read-only `time` and `params`). `DrawShadowCaster`, `DrawDirectionalShadowCaster`, `DrawCSMCaster`, `DrawSpotShadowCaster`, `DrawSpotShadowAtlasCaster`, and `DrawPointShadowCaster` (plus their `DrawColored*` counterparts) execute the same `VertexHook` (and `SurfaceHook` `discard` when `ShadowAlphaTest` is true) so vertex-displaced or dissolved meshes automatically cast matching deformed/cutout shadows.
- **Surface hook and full PBR stack**: `SurfaceHook` runs after texture sampling and normal perturbation with mutable `base_color`, `alpha`, `metallic`, `roughness`, `normal`, `emissive`, `ao`, `clearcoat`, `clearcoat_roughness`, `sheen_color`, and `sheen_roughness` (and may `discard`), directly before built-in direct/clustered lighting, directional/CSM/spot/point shadows, SSAO (`EnableSSAO` + `SetSSAOTexture`), IBL (`InlineIBL` + `SetIBL`, `IBLLayout`, or `ProbeIBLLayout`), clearcoat/sheen (`SetSheen`), fog (`InlineFog` + `SetFog` or `FogLayout`), and tone mapping (`ToneMapNone`, `ToneMapReinhard`, `ToneMapACES`, or `LinearOutput`).
- **Dynamic-offset rings and validation**: Built-in PBR uniforms, custom parameters, and shadow caster transforms each use a dynamic-offset uniform ring buffer aligned to `max(256, dev.Limits().MinUniformBufferAlignment)` with deferred retirement on `BeginFrame` / `Close`, keeping multi-draw updates within one encoder isolated. `CompileCheckPBRHooks` and `CompileCheckHookedPBRMaterial` validate both the forward and shadow caster pipelines across all five shader backends without an active `gpu.View`, returning `*PBRHookError` (matching `ErrInvalidPBRHook` and `ErrInvalidMaterial`) with stage and source-line diagnostics.

## Budgeted async GPU uploads (`Uploader`)

`Uploader` runs the decoding and CPU packing of meshes, textures and raw GPU payloads on background worker goroutines, and `Uploader.Step`, called once per frame, writes the results to the `gpu.Device` in chunks within a per-frame byte budget, so loading a large 3D model does not stall a frame:

```go
gpu.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady: func(dev *gpu.Device) {
		uploader = render3d.NewUploader(cx, dev, render3d.UploaderOptions{
			BytesPerFrame: 2 * 1024 * 1024, // 2 MiB per frame (default 4 MiB)
			ChunkBytes:    256 * 1024,      // 256 KiB per write
			Workers:       2,               // background decode goroutines
		})

		meshHandle = uploader.QueueMesh(ctx, render3d.PriorityHigh, func(ctx context.Context) (render3d.Mesh, error) {
			return loadAndDecodeMesh(ctx, "hero.glb")
		}, func(g *render3d.GPUMesh, err error) {
			if err == nil {
				heroMesh = g
			}
		}, render3d.MeshUpload{Label: "hero", Retained: true})

		texHandle = uploader.QueueTexture(ctx, render3d.PriorityNormal, func(ctx context.Context) (image.Image, error) {
			return decodeTexturePNG(ctx, "hero_albedo.png")
		}, func(tex *render3d.GPUTexture, err error) {
			if err == nil {
				heroAlbedo, _ = render3d.BindTexture(cx, dev, texLayout, tex, sampler)
			}
		}, render3d.TextureUpload{Label: "hero_albedo", SRGB: true, Mipmaps: true, Retained: true})
	},
	OnFrame: func(frame *gpu.Frame) {
		stats := uploader.Step() // writes at most BytesPerFrame on the engine goroutine
		_ = stats
		// draw with whichever meshes and textures are ready...
	},
})
```

- **Drop-in for the synchronous uploads**: `QueueMesh` takes the same `MeshUpload` options as `UploadMesh` and delivers a `GPUMesh` (and `QueueColoredMesh` does the same for `ColoredMesh` and `GPUColoredMesh`); `QueueTexture` and `QueueTexturePixels` take the same `TextureUpload` options as `UploadTexture` and `UploadTexturePixels` and deliver a `GPUTexture` with the same texels, the same straight-alpha conversion at `TextureUpload.Precision` and the same mip chain (box-filtered in linear light for sRGB), so it works with `BindTexture` and counts in `GPUTexture.ByteSize`. Each `Queue*` call also takes an `UploadPriority`.
- **Decode off-thread, upload on the engine goroutine**: decode callbacks, mesh validation and packing, image conversion and mip generation run on the workers. GPU resource creation, the chunked writes (`WriteBuffer`, `WriteTextureRegion`, `WriteTexture`) and the `onReady` callbacks run on the goroutine that calls `Step`. Errors a `Queue*` call can report at once (a nil decode function, a closed uploader, a full queue) call `onReady` before the call returns, on the caller's goroutine.
- **Per-frame byte budget**: `UploaderOptions.BytesPerFrame` (default `DefaultUploadBytesPerFrame`, 4 MiB) and `ChunkBytes` (default `DefaultUploadChunkBytes`, 256 KiB) cap the bytes written per `Step`, and `SetBytesPerFrame` and `SetChunkBytes` change them at runtime, for example raising the budget on a loading screen and lowering it during play. The budget bounds the upload work in each frame; it is not a time limit. Buffers split at 4-byte aligned offsets; uncompressed textures split by mip level, row band and, when a row exceeds the remaining budget, part of a row; block-compressed textures split by block row. `MaxDecodedBytes` limits what decoded uploads that wait for `Step` may hold: the workers pause while it is reached.
- **Raw buffers and textures**: `QueueRawBuffer` streams custom vertex, storage or uniform buffers (`RawBufferUpload`), and `QueueRawTexture` streams pre-encoded or block-compressed mip chains, array layers and cube faces (`RawTextureUpload`, `TextureMipData`) and delivers the `gpu.Texture`.
- **Priority and cancellation**: `PriorityHigh`, `PriorityNormal` and `PriorityLow` order both the decode and the upload queue (FIFO within a priority), so a high-priority asset preempts a low-priority one that is partway through its upload at the next chunk. Each `Queue*` call returns an `*UploadHandle` whose `State()`, `Progress()`, `Err()`, `Done()` and `Cancel()` are safe from any goroutine.
- **Lifecycle**: passing a `*core.Scope` to `NewUploader` closes the uploader when the scope is disposed. `Close` cancels pending decodes, joins every worker goroutine, releases partially uploaded GPU resources and calls the `onReady` of each unfinished upload with `ErrUploaderClosed`; call it on the goroutine that calls `Step`, as scope disposal does. Pass `nil` in headless tests and call `Close` yourself. `UploaderOptions.MaxPending` bounds the unfinished uploads, failing further ones with `ErrUploadQueueFull`.

## HDR rendering, tone mapping, and gamma (`HDRTarget`, `ToneMapPass`)

Render the scene's linear radiance into an `HDRTarget` (`gpu.FormatRGBA16Float`, falling back to `gpu.FormatRGBA8Unorm` on devices where `SupportsHDR(dev)` is false), then resolve it to the display with `ToneMapPass`. render3d's own shaders tone-map and encode to sRGB by default, so draw into the HDR target with their linear output mode: `LitPBRPipelineOptions.LinearOutput` for lit PBR (with or without fog or IBL, through `NewLitPBRPipelineWithOptions`) and `MaterialPipelineOptions.LinearOutput` for materials. Without it the image is tone-mapped and gamma-encoded twice and the HDR target only stores values already clamped to `[0, 1]`. For a scene file, `scenemodel.PostTarget` wires the target, the tone map pass and the environment's color adjustments and LUT together ([scenemodel](scenemodel.md#hdr-post-target-and-color-grading)).

```go
var (
	hdr      *render3d.HDRTarget
	pipe     *gpu.Pipeline
	tonePass *render3d.ToneMapPass
	setupErr error
)

gpu.View(cx, gpu.ViewProps{
	OnReady: func(dev *gpu.Device) {
		if tonePass != nil {
			tonePass.SetDevice(dev) // retained resources come back in place after a device loss
			return
		}
		w, h := dev.SurfaceSize()
		hdr, setupErr = render3d.NewHDRTarget(cx, dev, render3d.HDRTargetDesc{
			Label:       "scene-hdr",
			Width:       uint32(w),
			Height:      uint32(h),
			DepthFormat: gpu.FormatDepth24Plus,
			Retained:    true,
		})
		if setupErr != nil {
			return
		}
		pipe, setupErr = render3d.NewLitPBRPipelineWithOptions(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
			ColorFormat:  hdr.Format(),
			DepthFormat:  gpu.FormatDepth24Plus,
			LinearOutput: true,
		})
		if setupErr != nil {
			return
		}
		tonePass, setupErr = render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{
			Label:        "tonemap",
			TargetFormat: dev.SurfaceFormat(),
			Retained:     true,
		})
	},
	OnFrame: func(frame *gpu.Frame) {
		if setupErr != nil || tonePass == nil {
			return
		}
		w, h := frame.Size()
		if err := hdr.Resize(frame.Device(), uint32(w), uint32(h)); err != nil {
			return
		}

		// 1. Render the scene in linear HDR radiance (values above 1.0 are kept):
		scenePass := frame.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0x0a0e18), 1))
		scenePass.SetPipeline(pipe)
		scenePass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(scenePass)
		scenePass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		mesh.Draw(scenePass)
		scenePass.End()

		// 2. Tone-map and encode to sRGB onto the swapchain:
		opts := render3d.DefaultToneMapOptions()
		opts.Operator = render3d.ToneMapAgX
		opts.Exposure = render3d.ExposureFromEV(0.5)
		displayPass := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "tonemap"})
		err := tonePass.DrawTarget(displayPass, frame.Device(), hdr, opts)
		displayPass.End()
		if err != nil {
			return
		}
		frame.Submit()
	},
})
```

`ToneMapOptions.Operator` chooses the highlight compression curve:

| Operator | Curve | Best for |
| --- | --- | --- |
| `ToneMapNone` | Linear clamp to `[0, 1]` | Debugging linear inputs |
| `ToneMapReinhard` | Per-channel `c / (1 + c)` | Simple soft highlight roll-off |
| `ToneMapACES` (`DefaultToneMapOptions`) | Narkowicz ACES filmic fit | High-contrast cinematic look |
| `ToneMapNeutral` | Khronos PBR Neutral | Faithful mid-tone hues and PBR asset viewing |
| `ToneMapAgX` | Troy Sobotka AgX default look | Smooth highlight desaturation without hue skew |

- **Exposure**: `ToneMapOptions.Exposure` is a linear multiplier; derive it from photographic stops with `ExposureFromEV(ev)` (`0 -> 1.0`, `+1 -> 2.0`, `-1 -> 0.5`, clamped to `[-126, 126]` stops so it is always positive). Exposure `0` renders black, so a fade to black can interpolate it down to `0`; negative, NaN and infinite values count as `1.0`. Start from `DefaultToneMapOptions()` so the field's zero value does not leave the image black.
- **Gamma and sRGB**: when `ToneMapOptions.Gamma <= 0` (the default) and `LinearOutput` is false, `ToneMapPass` applies the exact IEC 61966-2-1 linear-to-sRGB transfer function (`LinearToSRGBChannel` / `LinearToSRGB` on the CPU, with `SRGBToLinearChannel` / `SRGBToLinear` as their inverse); a positive `Gamma` (such as `2.2`) applies `pow(c, 1/Gamma)`. When `ToneMapPassDesc.TargetFormat.IsSRGB()` is true, the pass writes linear tone-mapped RGB so the sRGB framebuffer encodes it once, without double gamma. A material drawn with `LinearOutput` and resolved with `ToneMapReinhard` and `Gamma: 2.2` looks the same as the material pipeline's own output.
- **Overflow**: an `RGBA16Float` target stores values above 65504, such as strong specular highlights, as `+Inf`. The pass clamps exposed radiance to `[0, 65504]` and maps NaN to `0` before the curve (`ApplyToneMap` does the same), so blown highlights stay white instead of turning black.
- **Dynamic resolution**: create the `DynamicResolutionTarget` with an HDR `ColorFormat` (`PreferredHDRFormat(dev)`), draw the scene with `Begin3D`, and call `ToneMapPass.DrawDynamicResolution` in place of `Upscale`. It tone-maps only the scaled sub-viewport and upscales it with the pass's sampler in the same draw; the sharpen filter is not applied.
- **One set of options per submission**: each `ToneMapPass` has one uniform buffer, and buffer writes are applied before the submission's commands, so every draw one pass records into a frame uses the options of its last `Draw`. To tone-map several views with different options in one frame (split screen, a picture-in-picture camera), create one `ToneMapPass` per view.
- **Wide-gamut and HDR display color management (`ColorSpace`)**: `ToneMapOptions.OutputColorSpace` defaults to `ColorSpaceAuto`, which adapts to `gpu.Device.SurfaceColorSpace()` (`ColorSpaceFromGPU`) and the render target format (`ResolveOutputColorSpace` / `ResolveColorSpace`), or selects an explicit target space: `ColorSpaceSRGB`, `ColorSpaceLinearSRGB`, `ColorSpaceDisplayP3`, `ColorSpaceLinearDisplayP3`, `ColorSpaceExtendedLinearSRGB` (scRGB linear Rec.709 where `1.0` is the SDR reference white, as `gpu.ColorSpaceExtendedLinearSRGB` defines it, preserving values `> 1.0` and wide-gamut negative channels), `ColorSpaceHDR10PQ` (BT.2020 primaries + SMPTE ST 2084 PQ OETF normalized to `10000 nits`), or `ColorSpaceHDR10HLG` (BT.2020 primaries + ARIB STD-B67 HLG OETF). `PaperWhiteNits` (default `DefaultPaperWhiteNits = 203`) and `MaxLuminanceNits` (default `DefaultMaxLuminanceNits = 1000`) control HDR highlight roll-off (`MaxLuminanceNits / PaperWhiteNits`) instead of clipping highlights to SDR `1.0`. On hardware sRGB targets (`TargetFormat.IsSRGB()`), `ColorSpaceSRGB` and `ColorSpaceDisplayP3` emit linear light in their target primaries so hardware applies sRGB transfer exactly once without double gamma. Gamut matrices (`LinearSRGBToDisplayP3`, `DisplayP3ToLinearSRGB`, `LinearSRGBToRec2020`, `Rec2020ToLinearSRGB`) and transfer helpers (`LinearToPQChannel` / `LinearToPQ`, `PQToLinearChannel` / `PQToLinear`, `LinearToHLGChannel` / `LinearToHLG`, `HLGToLinearChannel` / `HLGToLinear`) share exact CPU and WGSL parity. In `PostComposer`, an automatic tone map followed by display-referred passes (FXAA, lens, `ShaderPass`) writes SDR sRGB to the intermediate and the composer encodes the final write for the HDR destination, so highlights above paper white survive only when the tone map is the last color pass.
- **Allocations and device loss**: `AppendToneMapUniforms` encodes the `ToneMapUniformSize` (160-byte) uniform block without allocating, and the pass reuses its bind group while the source texture stays the same; each draw still uploads the block with `gpu.Device.WriteBuffer`, which copies it. With `Retained: true` on `HDRTargetDesc` and `ToneMapPassDesc`, NSGo recreates the textures, sampler, uniform buffer, layout and pipeline after a device loss, and the pass rebuilds its bind group on the next draw.
- **CPU reference and portability**: `ApplyToneMap` mirrors `ToneMapWGSL` on the CPU. `ToneMapWGSL` avoids the `exp` and `log2` builtins (AgX uses a range-reduced polynomial `log2`), because NSGo v0.3.0's software GPU returns 0 for them, and runs on both the full GPU profile and `nsgotest.NoGPUCompute` (WebGL 2 / OpenGL ES 3.0).
- **Reference renders**: the tests draw a scene through the lit PBR pipeline's linear output mode, with emissive boxes and highlights well above 1.0, and compare it with `render3d/testdata/golden/tonemap_aces.png`, `tonemap_agx.png` and `tonemap_neutral.png`; `UPDATE_GOLDEN=1` rewrites them. Other tests check the lit PBR and material linear modes against `ShadePoint` and `EvaluateMaterial` through `ApplyToneMap`.

## Anti-aliasing (`MSAATarget`, `FXAAPass`)

`render3d` supports hardware multisample anti-aliasing (MSAA) where the GPU device offers it and a full-screen FXAA 3.11 post-processing pass for single-sampled paths, post-FX chains, or devices without MSAA:

| Mode (`AAMode`) | Behavior |
| --- | --- |
| `AANone` | Single-sampled (`1x`), no post-processing. |
| `AAFXAA` | Single-sampled render into an offscreen target followed by `FXAAPass`. |
| `AAMSAA2x` | Requests `2x` MSAA; `ClampSampleCount` promotes it to `4x` when `Features.MSAA4x` is true (WebGPU and NSGo expose `1x` and `4x` sample counts) and falls back to `1x` otherwise. |
| `AAMSAA4x` | Requests `4x` MSAA; resolves to `4x` when `Features.MSAA4x` is true and falls back to `1x` otherwise. |
| `AASMAA` | Single-sampled render into an offscreen target followed by 3-pass `SMAAPass` (`"smaa"` in `sceneformat`). |
| `AATAA` | Single-sampled Halton-jittered render followed by `TAAPass` (`"taa"` in `sceneformat`) with velocity reprojection and YCoCg variance clipping. |

`MSAATarget` wraps an offscreen color (and optional depth) `gpu.RenderTarget` whose sample count is clamped via `ClampSampleCount`. Call `Resize` on viewport size changes (redundant calls at the same dimensions are zero-allocation no-ops), pass `ColorAttachment` / `DepthStencilAttachment` (or `RenderPassDesc`) into `BeginRenderPass`, and read the single-sampled result from `OutputTexture` (the resolved texture when multisampled, or the color texture when single-sampled):

```go
target, err := render3d.NewMSAATarget(cx, dev, render3d.MSAATargetDesc{
	Label:       "scene",
	Width:       uint32(w),
	Height:      uint32(h),
	ColorFormat: gpu.FormatRGBA8Unorm,
	DepthFormat: gpu.FormatDepth24Plus,
	SampleCount: mode.SampleCount(), // clamped automatically via ClampSampleCount
	Retained:    true,
})
// In OnFrame:
desc, err := target.RenderPassDesc(clearColor, 1.0)
if err != nil {
	return // the target is closed or its device is lost
}
pass := frame.BeginRenderPass(desc)
// ... draw with a pipeline using SampleCount: target.SampleCount() ...
pass.End()
resolved := target.OutputTexture()
```

When MSAA is multisampled, `ColorAttachment` sets `ResolveTarget` to the resolve texture and `StoreOp` to `gpu.StoreDiscard` so tile GPUs avoid writing back the transient multisample buffer; when clamped to `1x`, it stores directly into the color texture with `gpu.StoreStore`. `ColorAttachment` and `RenderPassDesc` return an error for a closed target or a lost device rather than an attachment with a nil texture, which NSGo would draw into the view's swapchain.

- **Depth**: the depth attachment is transient by default: it is cleared at the start of the pass and discarded at the end (and so is the stencil of a depth-stencil format). Set `KeepDepth: true` on `MSAATargetDesc` to store it, so later passes can read `DepthTexture()`; the depth texture of a `4x` target is multisampled.
- **Built-in pipelines in an MSAA target** (#3687): `LitPBRPipelineOptions`, `MaterialPipelineOptions`, `ExtendedMaterialPipelineOptions` and `ToonPipelineOptions` take a `SampleCount`, resolved with `ClampSampleCount` (0 and 1 stay single-sampled), so the built-in lit PBR, material, extended material and toon pipelines draw into a 4x `MSAATarget` or `HDRTarget` (`UnlitPipelineOptions` already had one). Pass the target's `SampleCount()`; a pipeline whose sample count differs from the pass's attachments has its draws skipped with an error.
- **Sample count across devices**: the target keeps the requested sample count, and `Resize` clamps it against the current device, reallocating even at the same size when the clamped count changes. After `SetDevice` to a device with different MSAA support, call `Resize`, compare `SampleCount()` with its previous value, and rebuild the pipelines built with the old count.

For post-process anti-aliasing, `FXAAPass` compiles `FXAAWGSL` (a bufferless full-screen triangle FXAA 3.11 Quality shader using only `textureSampleLevel(..., 0.0)`, so it runs without compute shaders on both full and `NoGPUCompute` / WebGL 2 / OpenGL ES 3.0 profiles) and keeps one bind group per source texture, so steady-state draws do not allocate. The shader reads the texel size from the source with `textureDimensions`, so one pass can filter sources of different sizes in the same frame:

```go
fxaa, err := render3d.NewFXAAPass(cx, dev, render3d.FXAAPassDesc{
	TargetFormat: dev.SurfaceFormat(),
	Options:      render3d.DefaultFXAAOptions(),
	Retained:     true,
})
// Inside a single-sampled render pass (e.g. swapchain) or via fxaa.Encode(enc, src, dst):
err = fxaa.Draw(swapchainPass, target.OutputTexture())
```

- `FXAAOptions` tunes `SubpixelQuality` (default `0.75`, set `DisableSubpixel: true` for edge-only smoothing), `EdgeThreshold` (default `0.166`), and `EdgeThresholdMin` (default `0.0833`); non-finite or out-of-range fields are sanitized via `Sanitize()`.
- **One set of options per submission**: the options are one uniform block, and buffer writes are applied before the submission's commands, so every draw one `FXAAPass` records into a frame uses the options of its last draw. To filter several views with different options in one frame, create one `FXAAPass` per option set.
- `ApplyFXAA(src, opts)` runs the matching pure-Go CPU FXAA 3.11 reference on an `*image.RGBA`, leaving flat interiors below the contrast threshold untouched while smoothing diagonal edges.
- If a `Retained` `MSAATarget` or `FXAAPass` survives a device loss, call `SetDevice(dev)` in `OnReady` / `OnDeviceRestored` so subsequent `Resize` or uniform/bind-group updates target the restored device.
- **Color space**: FXAA's thresholds are tuned for perceptual, gamma-encoded luma, and `ApplyFXAA` works on the stored bytes. Feed the pass a non-sRGB source holding gamma-encoded (for example tone-mapped LDR) color, and draw into a target of the same kind. An sRGB source is sampled as linear values, so edge detection no longer matches `ApplyFXAA`, and a gamma-encoded source drawn into an sRGB target is encoded twice. `TargetFormat` defaults to `dev.SurfaceFormat()`, which is sRGB on some platforms, so set it explicitly.
- **SMAA (`SMAAPass`, `SMAAConfig`, `AASMAA`)** (#4284): executes 3-pass Subpixel Morphological Anti-Aliasing (luma or color edge detection with local contrast adaptation, blending weights via deterministically precomputed pure-Go Area `160x560` RG8 and Search `66x33` R8 LUT textures, and neighborhood blending). Supports `SMAAQualityLow`/`Medium`/`High`/`Ultra`, `SMAAEdgeLuma`/`SMAAEdgeColor`, alpha preservation, single-gamma hardware sRGB targets, and direct `PostPass` integration in `PostComposer`, smoothing diagonal edges while preserving high-frequency texture detail better than `FXAAPass`.
- **Screen-space velocity, TAA, motion blur, and afterimage (`VelocityPass`, `HaltonJitter`, `TAAPass`, `MotionBlurPass`, `AfterimagePass`)** (#4280): `VelocityPass` generates `(currUV - prevUV)` motion vectors in `FormatRGBA16Float` (or bias/scale-encoded `FormatRGBA8Unorm` fallback decoded by `DecodeVelocityRGBA8`) via per-object geometry draws (`RecordObjects`) or full-screen homogeneous depth reprojection (`ComputeCameraVelocity`, supporting standard-Z, finite/infinite reversed-Z with `Far = +Inf`, and orthographic projections). `TAAPass` (`AATAA` / `"taa"`) pairs `HaltonJitter` with ping-pong history accumulation, 3×3 closest-depth velocity dilation, YCoCg variance clipping in tone-compressed HDR space, 5-tap Catmull-Rom or bilinear history filtering, depth-range disocclusion and reactive-mask rejection, and optional output-only CAS sharpening. `MotionBlurPass` runs a symmetric directional velocity gather with McGuire soft-Z bilateral foreground/background weighting (respecting `scene3d.Camera.MotionBlur` via `ApplyCamera` and falling back to camera depth reprojection when no velocity texture is supplied). `AfterimagePass` maintains exponential persistence trails (`max(src, damp * prev)` or `mix`) with `Reset()`, `Resize()`, and zero steady-state heap allocations; all three post passes implement `PostPass` for `PostComposer`.
- **Reference renders**: the software-renderer tests compare the scene with `aa_baseline.png`, `aa_msaa4x.png`, and `aa_fxaa.png` under `render3d/testdata/golden/` (`UPDATE_GOLDEN=1` rewrites them) and check `FXAAPass` against `ApplyFXAA`. On both the full and `NoGPUCompute` profiles, the tests check the MSAA output against the software renderer's reference render and the `FXAAPass` output against `ApplyFXAA`.

## Directional light shadows (`DirectionalShadowMap`, `DirectionalShadowConfig`)

`DirectionalShadowMap` manages an offscreen `FormatDepth32Float` shadow map render target, a depth-only caster pipeline (`ShadowDepthWGSL`) with a dynamic-offset caster transform buffer, a 96-byte `ShadowUniforms` buffer, and both nearest (hard) and linear (PCF) comparison samplers on an NSGo `gpu.Device`. `ShadowWGSL` declares the matching bindings at `ShadowGroup` (group 3, after `CameraGroup`, `LightGroup` and `PBRDrawGroup`) together with a portable `sample_directional_shadow(world_pos, world_normal)` helper. `NewLitPBRShadowPipeline` (or `LitPBRPipelineOptions.ShadowLayout`) builds the lit PBR pipeline with the shadow (`LitPBRShadowWGSL`): it shades a `LightRig` exactly like `LitPBRWGSL` and multiplies the rig's first directional light, `Directional[0]`, by the shadow, leaving the other lights, ambient and emission unshadowed. Group 3 is also where fog, IBL and skinning go, so a lit PBR pipeline takes one of them.

```go
sm, err := render3d.NewDirectionalShadowMap(cx, dev, render3d.ShadowMapOptions{
	Resolution:          1024,
	PCFKernel:           render3d.ShadowFilterPCF3x3, // or ShadowFilterHard
	DepthBias:           2,
	DepthBiasSlopeScale: 2.0,
	CullMode:            gpu.CullBack,
	Retained:            true, // survives GPU device loss automatically
})
litPipe, err := render3d.NewLitPBRShadowPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), sm.Layout(), gpu.FormatDepth24Plus)

// Each frame in OnFrame(frame *gpu.Frame):
dev := frame.Device()
cfg := render3d.DefaultDirectionalShadowConfig()
cfg.Direction = rig.Directional[0].Direction // the light the shadow attenuates
cfg.Strength = 1
if !preset.Shadows { // quality.Preset from the quality package
	cfg.Strength = 0 // the shader then skips the shadow map
}
_, err = sm.UpdateBounds(dev, cfg, sceneBounds) // fits the orthographic frustum, texel-snapped

// 1. Depth-only shadow pass (nil while the device is lost or after Close):
if preset.Shadows {
	if shadowPass := sm.BeginShadowPass(dev, frame); shadowPass != nil {
		sm.DrawCaster(shadowPass, pillarMesh, pillarModel)
		sm.DrawCaster(shadowPass, crateMesh, crateModel)
		shadowPass.End()
	}
}

// 2. Main lit pass:
mainPass := frame.BeginRenderPass(gpu.RenderPassDesc{})
mainPass.SetPipeline(litPipe)
mainPass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mainPass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
mainPass.SetBindGroup(render3d.ShadowGroup, sm.BindGroup())
mainPass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
floorMesh.Draw(mainPass)
mainPass.End()
```

- **Framing and texel snapping**: `DirectionalShadowConfig.LightViewProj()` builds an orthographic frustum `OrthoSize` wide and `DepthRange` deep, centred on `Target` (which sits at depth 0.5). `FitBounds(lightDir, sceneBounds)` encloses an `AABB`, extending toward the light by `CasterPadding`. With `TexelSnap: true` the shadow map's texel grid stays fixed in world space: the frustum is sized from the bounds' bounding sphere, rounded up to a coarse step, so the texel size does not change as the bounds move or the light turns, and the light-space center snaps to whole texels, so moving the framing (for example `UpdateBounds` following the camera) shifts static shadows by whole texels and their edges do not shimmer. Without `TexelSnap`, `FitBounds` hugs the bounds' light-space extent for the most texels per world unit, at the cost of shimmering when the bounds move.
- **Fitted size reporting**: `DirectionalShadowConfig.FitExtent(lightDir, sceneBounds)` returns the world-space width used by `FitBounds`; divide it by `Resolution` to get the world units per shadow texel without decoding the projection matrix.
- **Hard 1-tap vs 3x3 PCF filtering**: `ShadowFilterHard` uses a nearest comparison sampler with a single `textureSampleCompareLevel` tap; `ShadowFilterPCF3x3` averages 9 comparison taps with a linear comparison sampler (combining hardware 2x2 PCF per tap with a 3x3 neighborhood) for soft penumbras. Switching `PCFKernel` via `WriteUniforms`, `Update`, or `UpdateBounds` swaps `BindGroup()` dynamically without allocating or recreating GPU resources.
- **Acne control and portability**: `DepthBias` (slope-scaled in the shader by `1 + 2*(1 - NdotL)`), world-space `NormalBias`, and hardware rasterizer bias (`ShadowMapOptions.DepthBias` / `DepthBiasSlopeScale`) suppress shadow acne across flat and grazing surfaces. Custom shaders can prepend `ShadowWGSL` (or `ShadowWGSLForGroup(n)` when group 3 holds something else) and call `sample_directional_shadow(world_pos, world_normal)`; `LightWGSL`'s `shade_pbr_shadowed` takes that visibility for directional light 0. No compute shaders or storage buffers are used, so directional shadows run on every NSGo target including WebGL 2 and OpenGL ES 3.0.
- **Quality presets**: to honour `quality.Preset.Shadows`, skip the shadow pass and set `Strength` to 0 when it is off, as in the example; with `Strength` 0 the shader returns full visibility without sampling the map.
- **Zero-allocation uniforms and CPU reference**: `AppendShadowUniforms` and `ShadowUniforms.Encode` pack the 96-byte uniform block with zero heap allocations; a NaN or infinite matrix or `Strength` disables the shadow, non-finite biases become 0 and an unknown `PCFKernel` is treated as `ShadowFilterHard`, so uniforms built by hand cannot put NaN on screen. `EvaluateDirectionalShadow` is the matching pure-Go CPU reference over a `ShadowDepthGrid` (decoded from GPU depth readback via `ShadowDepthGridFromBytes`), and `ShadePointShadowed` is the CPU reference of the shadowed lighting. `render3d`'s tests check every open floor pixel of hard and 3x3 PCF renders, penumbras included, against these references, check where the shadow falls by projecting a caster along the light, and compare the renders with golden PNGs (`render3d/testdata/golden/shadow_directional_hard.png` and `shadow_directional_pcf.png`) on both `gpu.View` profiles (`full` and `nsgotest.NoGPUCompute`), across `Retained` device-loss restoration, and through scope disposal.

## Render-to-texture cameras and multiple viewports (`RenderTexture`, `ViewportRenderer`)

`RenderTexture` allocates a scope-owned offscreen `gpu.RenderTarget` (color, optional depth/stencil, and optional 4x MSAA with automatic resolve) whose sampleable color output is exposed directly as a `*GPUTexture` via `RenderTexture.GPUTexture()`. Pass that handle to `BindTexture` (or any material texture slot) so mirrors, minimaps, security monitors, and portals render from a secondary camera and appear as textures on 3D geometry in the main pass:

```go
rt, err := render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
	Label:       "mirror",
	Width:       256,
	Height:      256,
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true, // survives device loss alongside retained samplers and bind groups
})
mirrorBG, err := render3d.BindTexture(cx, dev, texLayout, rt.GPUTexture(), samp)
```

`ViewportRenderer` orchestrates frames with any mix of offscreen `RenderTexture` cameras and multiple viewports on the main surface (side-by-side split screen, stacked split screen, 4-player quad split, or overlapping picture-in-picture overlays):

```go
renderer, err := render3d.NewViewportRenderer(cx, dev) // list renderer.CameraLayout() at CameraGroup

halves := render3d.SplitScreenHorizontal(2) // left [0..0.5], right [0.5..1]
views := []render3d.CameraView{
	{Name: "mirror", Camera: mirrorCam, Target: rt, LayerMask: layerWorld, ClearColor: core.RGB(0x182030)},
	{Name: "player1", Camera: p1Cam, Viewport: halves[0], LayerMask: layerWorld | layerMirror, ClearColor: core.RGB(0x0c1018)},
	{Name: "player2", Camera: p2Cam, Viewport: halves[1], LayerMask: layerWorld | layerMirror},
}

err = renderer.RenderFrame(frame, render3d.SurfaceDesc{HasDepth: true}, views, func(ctx render3d.ViewportContext) {
	visible = render3d.FilterLayeredItems(sceneItems, ctx.LayerMask, visible[:0])
	plan := queue.Build(ctx.Uniform.ViewProj, ctx.Camera.Pos, visible)
	// ctx.Pass already has SetViewport, SetScissor, and CameraGroup bound for this view.
	drawPlan(ctx.Pass, plan)
})
```

- **Execution order**: `ViewportRenderer` always renders offscreen views (`Target != nil`) before main-surface views (`Target == nil`), ordering each phase stably by ascending `CameraView.Priority` (`OrderCameraViews`), so offscreen textures are up to date before any main-pass material samples them.
- **Per-view camera uniforms & aspect ratio**: each active view gets its own retained uniform buffer slot at `CameraGroup` uploaded before pass recording so multiple views in one `gpu.Frame` or `gpu.Encoder` never clobber each other's matrices. Unless `CameraView.PreserveAspect` is set, a per-view copy of `Camera` adjusts `Projection.Aspect` to the resolved `PixelViewport` without mutating the caller's `*scene3d.Camera`. The slots are reused by every call, so call `RenderFrame` or `RenderEncoder` at most once per submitted frame or command buffer, and use a separate `ViewportRenderer` for each call that shares one submission.
- **Per-camera layer masks**: `CameraView.LayerMask` matches `scene3d.Node.Layer` bitmasks (zero defaults to `scene3d.LayerAll`). `LayerMatches`, `FilterLayeredItems`, and `FilterNodesByLayer` filter `LayeredDrawItem` and `*scene3d.Node` slices with zero steady-state allocations when reusing the destination buffer. In those functions, as in `scene3d.Decal.LayerMask`, a zero mask matches nothing, so pass `ViewportContext.LayerMask` (already the effective mask); set `CameraView.Disabled` for a camera that renders nothing. `FilterNodesByLayer` tests the layer only and keeps hidden or disabled nodes.
- **Split-screen seams, decoupled scissor, & clear/depth/stencil controls**: `SplitScreenHorizontal` (`SplitScreenSideBySide`), `SplitScreenVertical` (`SplitScreenStacked`), `SplitScreenQuad`, and `ViewportFromPixels` construct normalized `[0, 1]` `ViewportRect` values. `ViewportRect.Resolve` rounds both edges independently so adjacent split-screen viewports tile with zero pixel gaps or overlap, and `PixelViewport.Apply` sets both `SetViewport` and `SetScissor` so geometry never bleeds across seams (`ApplyViewport`, `ApplyScissor`, and `ApplyWithScissor` control them independently). Set `CameraView.Scissor` (`*ViewportRect`, resolved via `ViewportRect.ResolveScissor` into `ViewportContext.Scissor`) to clip independently of `Viewport`; out-of-bounds rects clamp to `[0, W] x [0, H]`, and empty intersections skip draws safely without passing invalid rects to the GPU. `PixelViewport` is in physical pixels; `PixelViewport.Bounds(pixelsPerPoint)` divides by the surface's content scale (its pixel width over the view's width in points) to give the logical-point `core.Bounds` that `DebugDraw.Flush`, `Gizmo.DrawGizmo` and `BillboardRenderer.Draw` take. Consecutive views on the same target share one GPU render pass, and only the view that opens a pass clears it, so a later view in that pass ignores its own `ClearColor` (draw a full-viewport quad for a distinct background). Set `CameraView.HasClearColor: true` to clear explicitly to transparent black (`core.Color(0)`) instead of falling back to `SurfaceDesc.ClearColor`, and set `HasClearDepth: true` (or use a `ReversedZ` camera, which auto-defaults clear depth to `0.0`) to clear depth to `0.0`. `CameraView.LoadDepth`, `LoadStencil`, and `ClearStencil` control initial depth/stencil load and clear values, while `ResetDepth` and `ResetStencil` start a continuation pass preserving color and the non-reset depth/stencil aspect. A view that returns to an offscreen target after views on another target loads color, depth, and stencil unless `ResetDepth` or `ResetStencil` is set. For `scenemodel.Renderer.RecordScene` and `CaptureFrame`, call `SetViewportRect` / `ClearViewportRect` and `SetScissorRect` / `ClearScissorRect` for split-screen and picture-in-picture rendering (note that screen-space effects such as clustered local lights, SSAO, and SSR assume a `(0, 0)` origin, so full-featured lit split-screen views should render via `RenderTexture` or `ViewportRenderer`).
- **Mipmaps and array layers**: set `RenderTextureDesc.MipLevels` (or `GenerateMipmaps: true` for a full chain) to eliminate minification shimmering on in-world monitors, mirrors, and portals, and set `Layers > 1` for a `gpu.Dim2DArray` target (such as cascaded or layered passes). Target individual levels and layers with `PassDescFor(mip, layer, ...)` / `BeginPassFor` (which omit full-resolution depth attachments on `mip > 0`), sample with `RenderTexture.Sampler(dev)` (`MipmapFilter: gpu.FilterLinear` by default, customizable via `RenderTextureDesc.Sampler`), and populate mip levels via `RenderTexture.GenerateMipmaps(dev)` (using `gpu.Device.GenerateMipmaps` when `Features.MipmapGeneration` is supported, or a pass-ordered fullscreen 2x2 box-downsample shader fallback otherwise) or mid-encoder via `RenderTexture.GenerateMipmapsPass(dev, target)`.
- **GPU pixel readback (`ReadPixels`)**: call `RenderTexture.ReadPixels(dev, ...)` (straight-alpha `*image.NRGBA`) or `RenderTexture.ReadPixelsFloat32(dev, ...)` (unclamped RGBA `float32` preserving HDR values `> 1.0` and `< 0.0` on `FormatRGBA16Float`/`FormatRGBA32Float`) with an optional `ReadPixelsRegion` selecting `(X, Y, Width, Height, MipLevel, ArrayLayer)`. Use `ReadPixelsAsync` and `ReadPixelsFloat32Async` on asynchronous GPU devices (pipelined renderers, `gpu.HardwareRenderer`, or live `gpu.View`).
- **Mid-frame color snapshots (`FramebufferSnapshot`, `CopyColorPass`)**: `NewFramebufferSnapshot` records a pass-ordered fullscreen blit inside the active `gpu.Encoder` or `gpu.Frame` (`Capture`, `CaptureRenderTexture`, `CapturePassDesc`), working around `gpu.Encoder.CopyTextureToTexture` running before render passes (`nsgo-dev/nsgo#3286`), so later passes in the same encoder can sample `snap.Texture()` for refraction, distortion, or feedback effects (with optional `Scale`, `Filter`, and `GenerateMipmaps`, automatic reallocation on size/format change, and monotonic `Generation()`). `NewCopyColorPass` (`Copy`, `CopySubresource`) exposes the underlying pass-ordered blit for copying any sampleable 2D or 2D-array subresource into a caller-owned render target.
- **Multiple Render Targets (MRT)**: set `RenderTextureDesc.ColorAttachments` (`[]RenderAttachmentDesc{Label, Format, Sampler}`, up to `dev.Limits().MaxColorAttachments`, mutually exclusive with `ColorFormat`) to allocate mixed-format multi-attachment targets (such as `RGBA16Float` + `RGBA8Unorm` + `R32Float`) with optional depth/stencil and 4x MSAA per-attachment resolve. Inspect and bind attachments with `ColorCount()`, `ColorTextureAt(i)`, `ColorAttachmentTexture(i)`, `ColorGPUTexture(i)` (non-owning handle safe to pass to `CustomMaterial.SetTexture` or `BindTexture`), `ColorFormatAt(i)`, `ColorSampler(dev, i)` (`gpu.ErrUnsupported` where the device's samplers cannot read the attachment's format), and `ColorTargets()`. Build multi-attachment passes with `ClearPassDesc` / `ClearPassDescFor` / `BeginClearPass` (defaulting omitted clear colors to transparent black) or continuation passes with `LoadPassDesc` / `LoadPassDescFor` / `BeginLoadPass`. Every attachment (including MSAA and resolve textures) is tracked in `Resources()` and reallocated transactionally on `Resize`; call `BeginFrame()` once per frame to release any textures retired by a mid-encoder `Resize`.
- **Depth-only targets and sampleable depth (`DepthOnly`, `DepthGPUTexture`)**: set `RenderTextureDesc.DepthOnly: true` (rejecting color attachments, MSAA, mipmaps, and layers > 1, and defaulting `DepthFormat` to `gpu.FormatDepth32Float`) to allocate only a single-sampled sampleable depth attachment for shadow maps, depth prepasses, or water/fog/refraction shaders. Both depth-only and single-sampled color+depth `RenderTexture`s expose `DepthGPUTexture()` (a borrowed non-owning `*GPUTexture` matching `ColorGPUTexture(i)`) and `DepthSampler(dev)` (defaulting to `SamplerNearestClamp()`, since non-comparison `texture_depth_2d` reads require non-filtering samplers) ready for `CustomMaterial.SetDepthTexture` or `BindDepthTexture`.
- **Resize & device loss**: `RenderTexture.Resize` is a no-op when dimensions match and swaps atomically on change, incrementing `Generation()` so callers know when to rebind `BindTexture` bind groups. With `Retained: true`, `RenderTexture` and `ViewportRenderer` restore automatically after GPU device loss and are released with their owning `core.Scope` or `Close()`.

```go
mipRT, err := render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
	Label:           "monitor",
	Width:           256,
	Height:          256,
	GenerateMipmaps: true,
})
snap, err := render3d.NewFramebufferSnapshot(cx, dev, render3d.FramebufferSnapshotOptions{
	Label: "refraction-bg",
})
// Inside one gpu.Encoder: capture mid-frame color before transparent/refraction draws:
err = snap.CaptureRenderTexture(enc, mipRT)
// After submitting mip 0, generate mips and read back a sub-rectangle:
err = mipRT.GenerateMipmaps(dev)
pixels, err := mipRT.ReadPixels(dev, render3d.ReadPixelsRegion{X: 0, Y: 0, Width: 64, Height: 64})
```

## 3D debug draw and transform gizmos

`DebugDraw` projects 3D wireframes with near-plane clipping directly into an NSGo `*core.Drawing` overlay:

```go
var dbg render3d.DebugDraw
dbg.Grid(math3d.Vec3Zero(), 10, 20, core.RGBA(0x788296, 0.4))
dbg.AABB(enemyBounds, core.RGB(0xff5050))
dbg.Sphere(alertCenter, 4, core.RGB(0xffc83c), 24)
dbg.Axes(selectedPos, 1.5)
dbg.Flush(d, cam.ViewProj(), viewportBounds)
dbg.Clear()
```

For level editors and inspectors, `Gizmo` handles translate, rotate, and scale axes (`GizmoTranslate`, `GizmoRotate`, `GizmoScale`):

```go
var gizmo render3d.Gizmo
axis, _ := gizmo.PickAxis(ray, objPos, gizmoScale, render3d.GizmoTranslate)
if axis != render3d.AxisNone {
	delta := gizmo.DragTranslate(objPos, axis, startRay, currentRay, 0.25) // 0.25m snap
	objPos = objPos.Add(delta)
}
gizmo.DrawGizmo(d, cam.ViewProj(), viewportBounds, objPos, gizmoScale, render3d.GizmoTranslate, axis)
```

Debug lines and gizmos clip at the near plane of a `[0, 1]` depth projection, which `math3d.Perspective` and `math3d.Ortho` produce. For an OpenGL-style `[-1, 1]` projection set `DebugDraw.DepthNO` and `Gizmo.DepthNO`, or call `ProjectSegmentNO`, so the near half of its depth range is not hidden. Set `Gizmo.Orientation` for local-space handles (identity or zero keeps world axes), set `Gizmo.ViewDir` to add the view-aligned outer rotate ring (`AxisScreen`), use `GizmoCameraScale(cam, pos, fraction)` to keep handles at a constant viewport fraction across camera distances and projections, and call `DrawTransformControls` to render a `scene3d.TransformControls` directly. Planar translate and scale handles (`AxisXY`, `AxisXZ`, `AxisYZ`) are drawn as the exact squares that `PickAxis` tests. `DrawGizmo` allocates nothing; to read the segments yourself without allocating, reuse a slice with `gizmo.AppendSegments(buf[:0], objPos, gizmoScale, mode)`.

### 3D inspection helpers, GPU depth-tested debug lines, infinite grid, and `ViewHelper`

`DebugDraw` includes zero-steady-state-allocation inspection primitives that ignore degenerate or non-finite inputs cleanly:

- **Geometry**: `Arrow(origin, dir, length, headLength, headRadius, color)`, `OBB(center, halfExtents, rotation, color)`, `Plane(origin, normal, size, color)`, `PolarGrid(center, radius, radials, circles, color)`.
- **Lights, probes, and cameras**: `DirectionalLight`, `SpotLight` (inner/outer cones and range rings), `PointLight`, `RectAreaLight` (rectangle frame and emission normal arrow), `ReflectionProbe` (capture origin marker and parallax AABB), and `CameraFrustum` (near-plane emphasis and camera-up triangle for both forward-Z and reversed-Z projections, alongside `Frustum`).
- **Rigs and meshes**: `Skeleton(worldJointMatrices, parents, color)` / `SkeletonFrom(src, color)` (tapered bone octahedra and joint ticks), `VertexNormals(mesh, worldMat, length, color)` (inverse-transpose normal matrix for non-uniform scale), and `VertexTangents(mesh, worldMat, length, color)`.

To render `DebugDraw` lines directly inside a `gpu.RenderPass` with scene depth testing, use `DebugLineRenderer`:

```go
dbgGPU, err := render3d.NewDebugLineRenderer(cx, dev, camBuf.Layout(), render3d.DebugLineRendererOptions{
	ColorFormat: dev.SurfaceFormat(),
	DepthFormat: gpu.FormatDepth24Plus,
	DepthMode:   render3d.DebugDepthXRay, // occluded segments dimmed to XRayAlpha (default 0.28)
	ReversedZ:   cam.Projection.ReversedZ,
})
// Per frame inside the 3D render pass:
dbgGPU.SetViewport(viewW, viewH) // the view's size in points, the unit of DebugLine.Width
_ = dbgGPU.Upload(&dbg)
_ = dbgGPU.Draw(pass, camBuf.BindGroup())
```

`DebugDepthTest` occludes hidden segments against the scene depth buffer, `DebugDepthXRay` draws visible segments at full brightness and occluded segments at `XRayAlpha`, and `DebugDepthAlways` disables depth occlusion. Pipelines are cached per `(ColorFormat, DepthFormat, SampleCount, ReversedZ, DepthMode)` combination and released by `Close()`.

Line widths are measured in the viewport's units. Without a viewport the renderer uses the surface's current size at each draw, which is in physical pixels, so a HiDPI view passes its size in points to match `DebugDraw.Flush`.

`InfiniteGrid` renders an analytical `fwidth` anti-aliased infinite XZ ground plane inside a `gpu.RenderPass` with major/minor subdivisions, highlighted X/Z axes, smooth horizon distance and grazing-angle fade, and exact clip-space depth testing for forward-Z and reversed-Z depth buffers:

```go
grid, err := render3d.NewInfiniteGrid(cx, dev, camBuf.Layout(), render3d.InfiniteGridOptions{
	MinorStep:   1,
	MajorEvery:  10,
	FadeStart:   25,
	FadeEnd:     100,
	ReversedZ:   cam.Projection.ReversedZ,
	ColorFormat: dev.SurfaceFormat(),
	DepthFormat: gpu.FormatDepth24Plus,
})
grid.Draw(pass, camBuf.BindGroup())
```

`ViewHelper` draws an interactive corner orientation triad (`+X/-X/+Y/-Y/+Z/-Z`) into `*core.Drawing` sorted back-to-front by view depth, hit-tests pointer positions front-to-back, and snaps or slerps a camera smoothly to any cardinal orientation (`TargetRotation`, `TargetForwardUp`, `StartSnap`, `Update`):

```go
vh := render3d.NewViewHelper(render3d.ViewHelperConfig{Size: 96, Margin: 12, Corner: render3d.ViewHelperTopRight})
vh.Draw(d, cam.Rot, viewportBounds)
if axis := vh.HitTest(pointerX, pointerY); axis != render3d.ViewAxisNone {
	vh.StartSnap(cam.Rot, axis, 0.25)
}
if vh.Animating() {
	cam.Rot, _ = vh.Update(dt)
}
```

## Billboards and ribbon trails

A `Billboard` is a quad that turns toward the camera, and a `Trail` is a ribbon through a moving object's recent positions that twists about its centerline to face the viewer. Both take a `CameraBasis`, the camera's position and unit axes, built from matrices or filled from a `scene3d.Camera`:

```go
basis, _ := render3d.NewCameraBasis(cam.ViewMatrix(), cam.ProjMatrix())
// or: render3d.CameraBasis{Pos: cam.Pos, Right: cam.Right(), Up: cam.Up(), Forward: cam.Forward(), Orthographic: cam.Projection.Kind == scene3d.ProjectionOrthographic}
```

`Billboard.Mode` picks how the quad turns:

| Mode | Faces | Use for |
| --- | --- | --- |
| `BillboardViewPlane` (default) | the view plane, along the camera's right and up | particles, sprites, impostors |
| `BillboardViewPoint` | the camera's position, rolled by the camera's up | large quads near the screen edge |
| `BillboardAxial` | the camera, rotating only about `Axis` (+Y when zero) | trees, grass, flames, beams |
| `BillboardFixed` | a fixed world-space plane (`Orientation` on GPU batches, +Z on `Billboard`) | signs, decals, world-oriented sprites |

The view-plane and view-point modes face the camera at every angle, including looking straight up and down; an axial quad faces it as far as its axis allows and turns edge-on when the camera looks along the axis. `Pivot` places the quad relative to `Center` (`{Y: -0.5}` stands it on its bottom edge) and `Rotation` rolls it counter-clockwise on screen.

```go
smoke := render3d.Billboard{Center: pos, Width: 1, Height: 1, Rotation: spin, Color: core.RGBA(0xc8c8c8, 0.6)}
tree := render3d.Billboard{Center: base, Width: 2, Height: 4, Pivot: math3d.Vec2{Y: -0.5}, Mode: render3d.BillboardAxial, Texture: treeImage}

quad, ok := smoke.Quad(basis)                                   // corners BL, BR, TR, TL, counter-clockwise toward the camera
item := quad.DrawItem(render3d.DrawItem{ID: 7, MeshID: unitQuad}) // Transform maps the unit quad; Blend defaults to BlendAlphaBlend
```

For depth-tested GPU rendering of billboards, sprites, 3D labels, and trails, use `GPUBillboardBatch`, `Sprite3D`, `AnimatedSprite3D`, `Label3D` / `GPUSDFTextBatch`, and `TrailRenderer` below. The 2D canvas `BillboardRenderer` stays available for `*core.Drawing` overlays (drawing back to front with near-plane clipping and affine texture mapping, skipping textured quads that cross the near plane):

```go
var billboards render3d.BillboardRenderer // reuse across frames
billboards.Draw(d, []render3d.Billboard{smoke, tree}, basis, cam.ViewProj(), viewportBounds)
```

`Trail` mirrors the point-recording, lifetime, width and color options of `particles.Trail` in world units and reuses its `particles.Curve` and `particles.ColorCurve` for width and color from head (`u = 0`) to tail (`u = 1`). Call `AddPoint` with the object's position each frame. Each point's edge runs along `tangent × toCamera`, and a trail heading straight at the camera keeps its previous edge direction instead of collapsing. Use `TrailRenderer` (`TrailBlendAlpha` or `TrailBlendAdditive`, optional `Texture` and `Sampler`, depth-tested by default with `NoDepthTest` opt-out) to upload `Trail.Build`'s strip into a dynamic GPU vertex buffer with perspective-correct near-plane clipping, or `Trail.Draw` for 2D canvas overlays:

```go
sword := render3d.NewTrail(render3d.TrailConfig{
	Width:         0.3,
	Lifetime:      250 * time.Millisecond,
	WidthCurve:    particles.Curve{{T: 0, Value: 1}, {T: 1, Value: 0}},
	ColorGradient: particles.ColorCurve{{T: 0, Color: core.RGB(0xffe080)}, {T: 1, Color: core.RGBA(0xff5000, 0)}},
})

// In Update:
sword.AddPoint(bladeTip)
sword.Update(dt)

// GPU depth-tested ribbon (supports optional texture and near-plane crossing):
_ = trailRenderer.UploadTrail(sword, basis)
trailRenderer.Draw(pass, camBuf.BindGroup())

// Or 2D canvas overlay:
sword.Draw(d, basis, cam.ViewProj(), viewportBounds)
```

`Build` and `TrailRenderer.AppendTrail` reuse their storage and do not allocate in steady state; `Bounds` and `DrawItem` give the transparent queue a camera-independent box for sorting.

## Render stats, GPU timing, and GPU budgets

`plan.Stats` (`RenderStats`) reports exact culled/visible counts, draw calls, instanced batches, triangles, vertices, material/pipeline switches, GPU memory, and optional per-pass GPU durations (`GPUMs` and `Passes []PassTime`). Add `ParticleStats(emitters...)` to count the 3D particles drawn outside the plan (`Particles`, of which `GPUParticles` simulate in compute shaders) with their draws, triangles and vertices ([particles](particles.md)).

Measure per-pass GPU execution time alongside CPU frame time with `GPUTimer`:

```go
timer, err := render3d.NewGPUTimer(cx, dev)
if errors.Is(err, gpu.ErrUnsupported) {
	// Device has no GPU timestamp queries; continue without GPU timing.
	timer = nil
}
// Each frame:
timer.BeginFrame()
pass := frame.BeginRenderPass(gpu.RenderPassDesc{
	TimestampQuery: timer.Pass("opaque"),
})
// ...
pass.End()
frame.Submit()
for _, pt := range timer.Last() {
	log.Printf("gpu pass %s: %.2f ms (frame %d)", pt.Label, pt.Ms(), pt.Frame)
}
```

`NewGPUTimer` returns `gpu.ErrUnsupported` when `dev.Capabilities().TimestampQueries` is false. Calling `Pass(label)` on a nil timer returns `nil`, so callers do not need conditional branches around render pass descriptors. Repeated uses of the same label in one frame (such as multiple shadow passes) are aggregated under that label, and once labels and pass counts warm up, `BeginFrame`, `Pass`, `Last`, and `TotalDuration` perform zero heap allocations per frame. Call `PostStack3D.SetGPUTimer(timer)` to automatically label active post-processing stages (`"post.ssao"`, `"post.ssr"`, `"post.dof"`, `"post.bloom"`, `"post.anime"`, or `"post.blit"`).

Track rolling frame timing with `NewFrameProfiler(120)` (`Record`, `AverageFrameTime`, `P95FrameTime`, `FPS`, `PeakDrawCalls`, `PeakTriangles`) and assert budgets in dev builds or tests with `CheckBudget`:

| Preset | MaxDrawCalls | MaxTriangles | MaxVertices | MaxMaterialSwitches | MaxPipelineSwitches | MaxTextureBytes | MaxBufferBytes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `MobileBudget()` | 150 | 150,000 | 300,000 | 60 | 32 | 128 MiB | 64 MiB |
| `DesktopBudget()` | 2,000 | 2,000,000 | 4,000,000 | 500 | 200 | 1 GiB | 512 MiB |

These budgets are estimates rather than measurements from one fixed device. Validate a target phone with `RenderStats` and `FrameProfiler` using the scene and workload you ship, then set your project's own ceilings from the measurements.

```go
if violations := render3d.CheckBudget(plan.Stats, render3d.MobileBudget()); len(violations) > 0 {
	for _, v := range violations {
		log.Println("budget exceeded:", v)
	}
}
```

## Hot-reloading shaders and materials

Run the game with [`go tool game dev`](cli.md#dev) and attach `hotreload.ShaderReloader` and `hotreload.MaterialReloader` (from `github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload`) to `hotreload.NewDevWatcher` so edited WGSL (`.wgsl`), Kage (`.kage`), and material YAML (`.material.yaml`, `.mat.yaml`, `.material.yml`, `.mat.yml`) files reload within a second without restarting:

```go
w := hotreload.NewDevWatcher(cx) // nil outside game dev and in release builds
dir := hotreload.DevAssetsDir()

shaders := hotreload.NewShaderReloader(cx, dev,
	hotreload.WithShaderDir(dir),
	hotreload.WithOnShaderError(func(re hotreload.ReloadError) {
		log.Printf("shader error (%s): %v", re.Name, re)
	}),
)
materials := hotreload.NewMaterialReloader(cx, shaders,
	hotreload.WithMaterialDir(dir),
	hotreload.WithOnMaterialError(func(re hotreload.ReloadError) {
		log.Printf("material error (%s): %v", re.Name, re)
	}),
)
w.WatchMaterials(materials) // watches both material YAML and referenced .wgsl/.kage shaders

_, _, err := materials.Register("crystal", "materials/crystal.material.yaml", buildPipeline)
```

Every reload compiles a candidate `*gpu.ShaderModule` and builds a candidate `*gpu.Pipeline` before swapping:

- **Safe fallback on errors**: if a shader edit fails to compile, misses an entry point, or fails pipeline creation — or if a material YAML has invalid syntax, an unknown field, or an out-of-range value — the previous working shader, material, and `*gpu.Pipeline` remain active without crashing. The failure is recorded as a `ReloadError` (unwrapping to `*loaderr.Error` with file, line, and column when reported) accessible via `LastError` and `Errors`, and clears automatically once a subsequent save compiles cleanly. When debouncing is enabled, `Watcher` also gives 0-byte reads extra time to settle so editors that save by truncating before writing do not emit a spurious empty-source error, while a file that genuinely stays empty still reports it.
- **Shader-to-material dependencies**: editing a shader referenced by one or more materials automatically rebuilds and swaps every dependent material's pipeline, closing replaced pipelines cleanly.
- **Text material format (`MaterialDef`)**: a versioned YAML document (`version: 1`, refusing unknown fields and round-tripping deterministically via `ParseMaterial` / `EncodeMaterial`) declaring `shader` (or split `vertexShader` / `fragmentShader`), entry points (`vertexEntry`, `fragmentEntry`), GPU render state (`blend`, `cull`, `frontFace`, `depthWrite`, `depthCompare`, applied via `ApplyToPipelineDesc`), and typed uniform parameters (`scalars`, `vec2`, `vec3`, `vec4`, `colors`, `textures`). For shared 2D/PBR `resource.Material` files (`type: material`), use `w.WatchResources` ([resource](resources.md#reloading-on-edit)).
- **Direct shader watching**: for standalone pipelines without material YAML, use `ShaderReloader.RegisterPipeline` with `w.WatchShaders(shaders)`, or `w.WatchShader(relPath, onReload)` for a single `.wgsl` or `.kage` file.
- **Release builds**: under `-tags release`, `NewDevWatcher` returns nil and `WatchShader`, `WatchShaders`, and `WatchMaterials` compile to no-ops while `ShaderReloader` and `MaterialReloader` continue serving initial loads.

## Dynamic resolution scaling (`DynamicResolutionScaler`, `DynamicResolutionTarget`)

`DynamicResolutionScaler` adapts a linear 3D render scale in `[MinScale, MaxScale]` (default `[0.5, 1.0]`) to hold `TargetFrameTime` (default ~16.67 ms for 60 FPS), and `DynamicResolutionTarget` renders the 3D scene into a scaled sub-viewport of an offscreen `gpu.RenderTarget` and upscales it onto the native surface while keeping 2D HUD overlays at full native resolution:

```go
target, err := render3d.NewDynamicResolutionTarget(cx, dev, render3d.DynamicResolutionTargetOptions{
	TimingLabel: "world-3d",
	Config: render3d.DynamicResolutionConfig{
		TargetFrameTime: time.Second / 60,
		MinScale:        0.5,
		MaxScale:        1.0,
		Filter:          render3d.DynamicResolutionTAAU, // or Bilinear / Nearest / Sharpen / EASU
		RCASSharpness:   0.25,                           // optional 5-tap RCAS sharpening for EASU/TAAU
	},
})

// In gpu.ViewProps.OnFrame (with scene.Overlay3D mounted over gpu.View for a native-res HUD):
w, h := frame.Size()
target.BeginFrame()
target.ApplyJitterForSize(cam, frameIndex, w, h) // Halton sub-pixel jitter scaled for TAAU
camBuf.WriteCamera(cam)
pass3d, err := target.Begin3D(frame, w, h, core.RGB(0x10141c))
pass3d.SetPipeline(scenePipe)
pass3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mesh.Draw(pass3d)
pass3d.End()

_ = target.UpscaleTemporal(frame, nil, w, h, render3d.TemporalUpscaleInput{Camera: cam})
frame.Submit()
target.RecordPassTimings(frame.PassTimings()) // or target.RecordFrameTime(gpuDuration)
```

- **Proportional fill-rate controller with hysteresis**: because fragment work scales with `scale²`, `DynamicResolutionScaler.RecordFrameTime` smooths GPU timings with an EMA (`SmoothingAlpha`), ignores loading/resume spikes above `HitchLimit`, holds steady inside `±Deadband`, steps down promptly on overload (`CooldownDown`, `StepDown`), and recovers smoothly under sustained headroom (`CooldownUp`, `StepUp`). Use `SetFixedScale`, `ClearFixedScale`, `SetEnabled`, and `SetScaleBounds` (for example capping `MaxScale` to `quality.Preset.ResolutionScale`) to override or bound adaptation.
- **Zero-reallocation sub-viewport scaling**: `DynamicResolutionTarget` allocates its offscreen color+depth `gpu.RenderTarget` at native capacity and sets `SetViewport` and `SetScissor` to `[0, 0, scaledW, scaledH]` on each `Begin3D` call, so scale changes never churn GPU textures. `Upscale` and `UpscaleTemporal` clamp every sample strictly inside the active sub-rectangle so unused padding texels never bleed into edges. Set `KeepDepth: true` (automatically enabled for `DynamicResolutionTAAU`) to store the sub-resolution depth attachment for `DepthTexture()` and temporal reprojection, and `ReversedZ: true` for reversed-Z `[1, 0]` depth.
- **Native-resolution HUD**: mount [`scene.Overlay3D`](scene.md#2d-layers-over-a-3d-view-overlay3d) over `gpu.View` so 2D HUD layers draw in a crisp 1:1 native `core.Canvas`, record a follow-up `gpu.LoadLoad` native HUD pass after `Upscale`/`UpscaleTemporal`, or call `UpscaleIntoPass` inside a single native color pass for single-pass filters (`Bilinear`, `Nearest`, `Sharpen`, `EASU`).
- **Upscale filters, EASU, and TAAU**: switch via `SetFilter`, `SetSharpness`, and `SetRCASSharpness` across `DynamicResolutionBilinear`, `DynamicResolutionNearest`, `DynamicResolutionSharpen`, `DynamicResolutionEASU` (12-tap oriented elliptical Lanczos-2 edge-directed spatial upscaling with min/max deringing), and `DynamicResolutionTAAU` (FSR2-style temporal super-resolution with 3×3 foreground-dilated closest velocity from an optional `Velocity` texture or `PrevViewProj` fallback, 5-tap Catmull-Rom history resampling, 3×3 YCoCg variance clipping, depth disocclusion and optional `Reactive` mask rejection, 12-tap EASU cold-start fallback, and optional 5-tap RCAS sharpening). Use `HaltonJitter2D`, `JitterPhaseCount`, `JitterOffset` / `ApplyJitter`, `MipLODBias()` (`log2(scale)` below native, `0` at native), `ResetHistory()`, and `BeginFrame()` to drive sub-pixel temporal convergence without ghosting across motion or dynamic scale changes.

## Baked lightmaps (`LightmapMesh`, `LightmapRenderer`)

`LightmapMesh` and `GPULightmapMesh` add a dedicated secondary UV channel (`UV1`, matching glTF `TEXCOORD_1`) alongside primary material UVs (`UV0`, `TEXCOORD_0`) in a 40-byte interleaved vertex layout (`LightmapVertexLayout`, `LightmapVertex`). When `UV1` is empty, `UploadLightmapMesh` falls back cleanly to `UV0` and reports `GPULightmapMesh.UsedUV0Fallback()`. In `game/gltf`, `Document.MaterialLightmap` extracts baked lightmap bindings from `MOZ_lightmap`, `EXT_lightmap`, or `extras.lightmap` (including `KHR_texture_transform` / atlas `uvScale` and `uvOffset`), and `Document.LightmapTexCoords` / `PrimitiveLightmapUVs` resolve `TEXCOORD_1` with `TEXCOORD_0` fallback.

```go
lmRef, err := doc.MaterialLightmap(prim.Material)
lmUVs, _, err := doc.LightmapTexCoords(prim, lmRef)

lmMesh, err := render3d.UploadLightmapMesh(cx, dev, render3d.LightmapMeshFromAttributes(
	prim.Positions, prim.Normals, prim.TexCoords0, lmUVs, prim.Indices,
), render3d.MeshUpload{Label: "room", Retained: true})

renderer, err := render3d.NewLightmapRenderer(cx, dev, camBuf.Layout(), render3d.LightmapRendererOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true,
})

// Each frame inside OnFrame:
renderer.BeginFrame()
camBuf.WriteCamera(cam)
mat := render3d.DefaultLightmapMaterial()
mat.BaseColorTexture = albedoTex
mat.Lightmap = lightmapTex // RGBM / RGBD: upload with TextureUpload{SRGB: false}
mat.Encoding, err = render3d.ParseLightmapEncoding(lmRef.Encoding) // "" is LightmapLinear
mat.Intensity = lmRef.Intensity
mat.RGBMMaxRange = lmRef.RGBMMaxRange // 0 uses DefaultRGBMMaxRange
mat.SetUVTransform(render3d.UVTransform{Scale: lmRef.UVScale, Offset: lmRef.UVOffset})
mat.DirectLight = &rig.Directional[0] // optional: a LightRig light, Direction is the travel direction
_ = renderer.Draw(pass, camBuf, lmMesh, worldMat, mat)
```

- **HDR and LDR encodings**: supports linear 8-bit or float16 HDR textures (`LightmapLinear`, with `UploadLightmapRGBA16F` for float16 upload), sRGB LDR textures (`LightmapSRGB`, avoiding double-decode when uploaded with `TextureUpload{SRGB: true}`), and 8-bit packed HDR formats (`LightmapRGBM` via `EncodeRGBM` / `EncodeRGBMImage` and `LightmapRGBD` via `EncodeRGBD` / `EncodeRGBDImage`) for full WebGL 2 and mobile compatibility.
- **Shared lightmap atlases**: set `LightmapMaterial.UVScale` and `UVOffset` (or `SetUVTransform`) so multiple meshes sample distinct sub-rectangles of one baked lightmap atlas within a single render pass using dynamic uniform offsets.
- **Fallback and dynamic light blend**: leave `LightmapMaterial.Lightmap` nil to shade with `AmbientFallback`, and optionally set `LightmapMaterial.DirectLight` to a `*DirectionalLight` (the same type as a `LightRig`'s, with `Direction` the way the light travels) to add its Lambertian N·L term to the baked irradiance. Normals go through the normal matrix, so non-uniformly scaled level geometry is lit correctly. `Intensity` 0 means no baked light; `DefaultLightmapMaterial` sets 1.
- **Output encoding**: the shader encodes its linear result to sRGB, as `LitPBRWGSL` and the material pipeline do, so lightmapped geometry and PBR-lit props drawn into the same pass match. For an sRGB color format (`LightmapRendererOptions.ColorFormat` or the surface format) the encode is left to the hardware.
- **Atlas transform**: `LightmapRef.UVScale` / `UVOffset` are the authoritative atlas transform; `LightmapRef.Texture` carries no scale or offset, so do not also apply it with `TransformTexCoords`. See [Baked lightmaps](3d-models-blender.md#baked-lightmaps) for where the values come from.
- **Texture streaming**: `BeginFrame` drops cached bind groups of lightmap and albedo textures that have been closed, so streaming levels or hot-reloading lightmaps does not grow the cache.
- **Scope**: `LightmapRenderer` is a standalone Lambertian path, albedo times (baked irradiance plus one optional `DirectionalLight`). It has no metallic-roughness, normal, occlusion, or emissive maps and does not read a `LightRig`.

### PBR lightmap path (`GPUPBRLightmap`, `NewPBRLightmapPipeline`, `UploadGLTFPBRLightmaps`)

To keep full glTF 2.0 metallic-roughness PBR materials (base color, metallic-roughness, normal, occlusion, emissive, alpha modes, double-sided faces) and dynamic `LightRig` lighting (directional, point, and spot lights) on baked geometry, use `NewPBRLightmapPipeline` together with `GPUMaterial` and `GPUPBRLightmap`:

```go
matSet, err := render3d.UploadGLTFMaterials(cx, dev, defaults, doc, render3d.GLTFMaterialUpload{Retained: true})
lmSet, err := render3d.UploadGLTFPBRLightmaps(cx, dev, doc, render3d.GLTFPBRLightmapUpload{Retained: true})
lmMeshData, err := render3d.LightmapMeshFromGLTF(doc, prim)
lmMesh, err := render3d.UploadLightmapMesh(cx, dev, lmMeshData, render3d.MeshUpload{Retained: true})

pipe, err := render3d.NewPBRLightmapPipeline(
	cx, dev,
	camBuf.Layout(), lightBuf.Layout(), defaults.Layout(), lmSet.Layout(),
	render3d.PBRLightmapPipelineOptions{DepthFormat: gpu.FormatDepth24Plus, Retained: true},
)

// Inside OnFrame:
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, matSet.Material(prim.Material).BindGroup())
lmSet.Lightmap(prim.Material).Bind(pass) // or a per-node instance from lmSet.NewInstance(...)
lmMesh.Draw(pass)
```

- **Bind groups & vertex layout**: reuses `LightmapVertexLayout` (40 bytes: `Position`, `Normal`, `UV0`, `UV1`) — or `ColoredLightmapVertexLayout` (56 bytes adding linear RGBA `COLOR_0` at `@location(4)`) with `UploadColoredLightmapMesh` and `PBRLightmapPipelineOptions.VertexColors: true` (`PBRLightmapColoredWGSL`) — with `CameraGroup` (0), `LightGroup` (1, `GPULightBuffer`), `PBRLightmapMaterialGroup` (2, `GPUMaterial` from `NewGPUMaterial` or `UploadGLTFMaterials`), and `PBRLightmapGroup` (3, `GPUPBRLightmap` carrying model/normal matrices, atlas `UVTransform`, `LightmapEncoding`, `Intensity`, `RGBMMaxRange`, directional/shadowmask parameters, the primary lightmap texture/sampler at bindings 1–2, linear L1 directional lightmap at binding 7, and linear 4-channel shadowmask at binding 8). `PBRLightmapPipelineOptions.ReversedZ` selects reversed `[1, 0]` depth testing.
- **Directional lightmaps, shadowmasks, and shading equation**: decoded irradiance replaces the ambient / indirect diffuse term as `(1 - metallic) * baseColor * decodedLightmap * intensity * dirMod * occlusion` (so `LightRig.Ambient` is not double-counted). When `PBRLightmap.DirectionalLightmap` (linear `RGBA8Unorm`, `RGB = dir*0.5+0.5`, `A = coherence`) is bound, `dirMod` applies energy-conserving coherence-weighted Half-Lambert normal-map modulation (`mix(1, hl(N, domDir)/max(hl(geomN, domDir), 0.125), coherence)`) plus an optional dominant-direction GGX specular lobe (`DirectionalSpecular`, disabled by `DisableDirectionalSpecular`). When `PBRLightmap.Shadowmask` (linear `RGBA8Unorm`) and `ShadowmaskChannels` are bound, each mixed light's real-time Cook-Torrance GGX direct term is attenuated by its baked shadowmask channel (`min(realtimeShadow, bakedShadowmask)` when combined with dynamic shadows). `PBRLightmapSpecularIBLWGSL` adds specular-only reflection-probe/sky IBL without double-counting diffuse SH IBL. `EvaluatePBRLightmap` is the CPU reference.
- **glTF integration**: `UploadGLTFPBRLightmaps` reads `MOZ_lightmap`, `EXT_lightmap`, and `extras.lightmap` (including `KHR_texture_transform`, `scaleOffset`, `uvScale`, `uvOffset`, `intensity`, `encoding`, `rgbmMaxRange`), deduplicates lightmap textures/samplers, and returns a `GLTFPBRLightmapSet` matching `GLTFMaterialSet` (use `NewInstance` for multiple nodes sharing one material at different transforms).

### When to use `LightmapRenderer` vs the PBR lightmap path

- **Use `LightmapRenderer`** for lightweight static architecture, low-end/mobile fill-rate budgets, or diffuse-only baked geometry that only needs an albedo texture (`UV0`), a baked lightmap (`UV1`), and at most one dynamic Lambertian directional sun light — it binds only 2 textures per draw and handles per-frame dynamic uniform ring offsets automatically via `BeginFrame` / `Draw`.
- **Use the PBR lightmap path (`NewPBRLightmapPipeline` + `GPUPBRLightmap`)** whenever baked geometry also needs metallic-roughness maps, tangent-space normal maps, ambient occlusion maps, emissive maps, alpha masking/blending, double-sided surfaces, HDR `LinearOutput`, or dynamic directional/point/spot specular and diffuse lighting from a `LightRig` in a single pipeline.

### Baking scene lightmaps (`render3d/lightbake` and `game bake lightmaps`)

To bake lightmaps directly from a scene YAML file without a round trip through Blender, mark static geometry with `lightmap: {static: true, texelScale: 1}`, mark lights with `bake: static` (direct + indirect baked), `bake: mixed` (indirect bounce baked into lightmaps + up to 4 static occlusion channels baked into a linear `RGBA8` shadowmask atlas while keeping the light active in real time), `dynamic` (real-time only), or `off` (excluded from bakes), and run:

```sh
go tool game bake lightmaps scenes/level.scene.yaml
```

The offline pure-Go baker in `github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake` (never imported by game runtimes) runs four stages:

1. **UV2 unwrap and packing**: meshes lacking `TEXCOORD_1` are segmented into non-overlapping planar-projected charts (using an adaptive UV-space spatial hash so chart growth scales near-linearly on dense smooth meshes) and packed into lightmap atlas(es) with configurable texel padding (`-padding`). Existing glTF `TEXCOORD_1` channels are reused unless forced; generated UV2s are written as a glTF-style little-endian `float32x2` `.uv2.bin` buffer beside the scene.
2. **Deterministic multithreaded CPU path tracing**: builds a binned-SAH BVH over all visible static geometry and integrates direct light from `bake: static` lights (area lights from one random point on the light's rectangle or ellipse per sample, narrowed by their `spread`, point and spot lights with a `radius` from one random direction toward a sphere of that size, directional lights with an `angle` from one random direction inside a cone of that angular diameter so their shadows are soft and sun shadows grow softer with distance from the occluder while rasterized shadow maps ignore `angle`, spot lights with a `projector` cookie evaluated with `render3d.EvaluateSpotCookie`'s projection and `Up` roll rules, and point lights with a cubemap or `.ies` `projector` evaluated as `render3d.EvaluatePointCookie` does), configurable indirect bounces (`-bounces`), sky light, emissive surfaces, ambient occlusion, and optional L1 spherical-harmonic directional maps (`-directional`). Each texel derives its SplitMix64 seed from `(seed, atlas, y, x)` so output is bit-for-bit deterministic across worker counts.
3. **Edge-stopping denoise and dilation**: applies a chart- and normal-aware à-trous wavelet (`-denoise atrous`) or bilateral (`-denoise bilateral`) filter before dilating valid texels outward across chart seams to prevent bilinear border bleeding.
4. **Sidecar, shadowmask, and light probe output**: writes RGBM PNG (`-format rgbm`) or Radiance `.hdr` (`-format hdr`) atlases, optional directional (`*_dir.png`) and 4-channel linear `RGBA8` shadowmask (`*_shadowmask.png` via `lightbake.BakeShadowmask`) atlases with `shadowmaskPath` / `shadowmaskLights` metadata, a `LightProbeGrid` (`*.probes.yaml`) for dynamic objects, and a versioned YAML sidecar (`<scene>.lightmaps.yaml`, see [Baked lightmap sidecars](formats.md#baked-lightmap-sidecars)) recording `sceneHash` (`sceneformat.LightmapSceneHash`). `game check` validates every reference and reports a stale sidecar whenever the scene's lighting or static geometry changes.

At run time, `scenemodel.Build` (via `SceneDoc.Lightmaps`) or `scenemodel.BuildWith` (auto-discovering `<scene>.lightmaps.yaml` from `BuildOptions.ScenePath`, plus glTF `MOZ_lightmap` / `EXT_lightmap` / `extras.lightmap`) attaches the baked lightmaps, directional lightmaps, shadowmasks, and probe grid. `scenemodel.Renderer` draws lightmapped static parts with directional normal-map relief, mixed shadowmask + real-time CSM/directional shadow blending (`min(realtimeShadow, bakedShadowmask)` fading smoothly to baked shadowmask beyond cascade range), and reflection-probe/sky specular IBL parity without double-counting diffuse IBL, skipping `bake: static` lights on those parts while lighting dynamic objects with dynamic/mixed lights and the baked `LightProbeGrid`.

| Before (`direct point light only`) | After (`game bake lightmaps`) |
| --- | --- |
| ![Room before lightmap baking](../../screenshots/render3d-lightmaps/before.png) | ![Room after lightmap baking with baked shadows, red/green color bleed, and probe-lit dynamic orb](../../screenshots/render3d-lightmaps/after.png) |

## Path-traced camera renders

`lightbake.RenderCamera` path-traces a camera's view of a built scene with the same deterministic pure-Go tracer the lightmap baker uses, as an offline reference render beside the rasterizer, and `lightbake.RenderCameraImage` tone-maps the result into an `*image.RGBA`. Both are experimental. `game render -renderer pathtrace` runs them from the command line (see [Render a 3D scene](cli.md#render-a-3d-scene)).

```go
built, _ := scenemodel.Build(doc, scene3d.NewNode(""), assets)
cam, _ := built.ActiveCamera(16.0 / 9.0)
img, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{Width: 640, Height: 360, Samples: 64, Seed: 1})
```

The camera is any `*scene3d.Camera`, such as `scenemodel.Camera.SceneCamera` or `Built.ActiveCamera` returns; perspective and orthographic projections both work, and so do panoramas (see below). Unlike `BakeScene`, the render needs no `lightmap` blocks or UV2: it takes every visible, enabled drawable and every visible, enabled light whatever its `bake` mode, which only controls lightmap baking, plus the environment's sky and emissive surfaces. Area lights are sampled at a random point of their rectangle or ellipse with a shadow ray per sample, so they cast soft shadows, the reference for the rasterizer's shadowed area lights, with the rasterizer's intensity convention (`radiance = intensity / area`); the emitter itself is not visible to camera rays, as in the rasterizer. A directional light with an `angle` aims each shadow ray at a random direction inside its cone, as the baker does. A point or spot light with a `radius` is a glowing sphere of radiance `intensity / (pi * radius^2)`, sampled over the cone it fills, so its shadows soften with distance from the occluder while an open surface receives the light it would without a radius; the range window, spot cone and cookie are still evaluated from the center, and like an area light the sphere shows in reflections and refractions but not to camera rays. An area light's `spread` limits each point of it to a cone around the light's normal without changing the brightness inside, so narrowing it shrinks the lit area and lowers the total power. `radius: 0` and `spread: 180` render bit-for-bit as lights without them. Spot and point lights with a `projector` cookie multiply their radiance (across direct lighting, indirect bounces, lightmap and probe bakes, and caustic photon emission) by the linear RGB cookie, using `render3d.EvaluateSpotCookie`'s projection and `Up` roll rules for spot lights and `render3d.EvaluatePointCookie`'s cubemap lookup in the light node's rotated frame for point lights; scenes without projectors render bit-for-bit as before. A light kind the tracer cannot evaluate fails the render instead of being left out. The sky lights the render only as the rasterizer's image-based lighting does, scaled by `iblIntensity`, so a `color`, `gradient` or `procedural` sky without one adds no light but still shows behind the scene; `BakeScene` lights with the whole sky either way, since a lightmap replaces the ambient and image-based light at run time.

- **Shading**: surfaces use the rasterizer's metallic-roughness model. Lights and emissive surfaces are shaded with `render3d.EvaluatePBR` (diffuse weighted by 1 − F, GGX specular with Schlick Fresnel and height-correlated Smith visibility, the `clearcoat` layer and the `sheen` layer), and `subsurface` with the rasterizer's per-light weight, so a surface under one light matches the rasterizer's shading of it. A thin `subsurface` (`radius: 0`) passes its share of the diffuse light to the surface's other side, and a solid one spreads it around the terminator by `radius` times the RMS curvature of the triangle's vertex normals, as the rasterizer's wrap and `ShadePoint` at that `PBRMaterial.Curvature` do, where shadow rays reach the light: the solid mesh itself blocks most light from below its surface, which the rasterizer's wrap lights when the light casts no shadow. Where the vertex normals round a triangle off, light counts as above the surface when it is above the interpolated normal, even if it is below the flat triangle; its ray then starts from the rounded surface the vertex normals describe, so the shadow line of a low-polygon mesh does not follow the triangles, and is let through only if nothing stands between the triangle and that point, so none leaks through a wall. A material with `sheen` or `subsurface` shades a normal map with the bent normal rather than microfacet normal mapping. Each hit samples its next direction from the diffuse (which also covers sheen), specular, clearcoat, transmission or subsurface lobe in proportion to the light each carries, GGX by its visible normals, and weights lights and emissive surfaces that direction reaches against light sampling by the power heuristic. `transmission` refracts through the surface with `ior` and its roughness, tinted by the base color as in the rasterizer; the mesh is treated as the boundary of a solid, which rays leave through its back faces with exact Fresnel reflection and total internal reflection. `KHR_materials_specular` (`Material.Specular`, `SpecularTexture` and `SpecularColorTexture`, populated from `scenemodel.Material` and glTF) scales and tints dielectric reflection while conserving base diffuse and transmitted energy (defaults of factor 1 and white render bit-for-bit as before). `KHR_materials_iridescence` (`Material.Iridescence`, `IridescenceTexture` and `IridescenceThicknessTexture`, populated from `scenemodel.Material` and glTF) adds Belcour & Barla (2017) thin-film Airy interference over dielectric and metallic bases, attenuating diffuse and transmitted energy by the film's strongest channel (factor 0 or thickness 0 renders bit-for-bit as before). `KHR_materials_dispersion` (`Material.Dispersion`, populated from `scenemodel.Material` and glTF) splits the light a transmissive material refracts into its colors, caustics included, and adds color noise that needs more samples. `Bounces` (default `3`) counts the directions sampled after the first hit, and a glass sphere needs two to be seen through. `DirectOnly` traces no interreflection but still counts the environment as direct light, as Cycles does: one direction sampled at the first hit adds the ambient term and the sky's image-based lighting if it escapes, so occluded surfaces stay dark. A primary ray that hits nothing returns the sky without the environment's ambient term, and light gathered after a diffuse bounce is clamped as in bakes unless `ClampDirect` or `ClampIndirect` says otherwise.
- **Light paths**: as in Cycles, `DiffuseBounces`, `GlossyBounces` and `TransmissionBounces` cap each kind of bounce within the total `Bounces` (`0` uses `Bounces`, and a larger value is an error), so `Bounces: 24, DiffuseBounces: 2, GlossyBounces: 4, TransmissionBounces: 24` sees through ten closed panes, two refractions each, while diffuse paths stay short. Rays pass through cutout and blended surfaces without spending `Bounces`; `TransparentBounces` limits how many (`0` is unlimited), for shadow rays too. `ClampDirect` and `ClampIndirect` cap the luminance of each contribution of direct and of interreflected light (`0` keeps the defaults, `+Inf` removes them), and `FilterGlossy` (try `1`) widens glossy lobes after a diffuse or rough bounce; these trade energy or sharpness for fewer fireflies. `DisableReflectiveCaustics` and `DisableRefractiveCaustics` drop glossy reflections and refractions met after a diffuse bounce, leaving photon `Caustics` alone.
- **Textures and alpha**: the base color, metallic-roughness, normal, emissive, occlusion, transmission, specular and iridescence maps are read at UV0 through the material's `uv` transform, or by the rasterizer's box projection for a `triplanar` material, each with its texture's sampler: bilinear or nearest by the magnification filter (`filter: nearest` or a glTF `magFilter`), and repeat, clamp-to-edge (`repeat: false`) or mirrored repeat per axis; mipmaps are not needed, since many samples per pixel average a minified texture. Base color alpha is straight, not premultiplied, and KTX2 textures are decoded from their base level, failing the render with the texture's name when one cannot be. The base color and alpha are multiplied by glTF `COLOR_0` vertex colors wherever the rasterizer draws them; the normal map uses the mesh tangents the rasterizer draws it with. A mapped normal's specular, clearcoat and transmission lobes are shaded by microfacet-based normal mapping (Schüssler et al. 2017): the surface becomes a microsurface of the mapped facet and a mirror facet standing perpendicular to the surface, which sends back above the surface the light a tilted lobe would reflect below it, so bumpy metal keeps its reflections and its brightness at every roughness instead of turning black or darker where the map tilts. Its diffuse lobe shades with the mapped normal bent toward the geometric normal until the view's reflection clears the surface (Cycles' correction), which keeps the relief the rasterizer draws, since on the microsurface a diffuse facet receives the same light whichever way it leans, but still loses the part of its cosine lobe below the surface, a few percent of a rough dielectric's brightness where the map tilts steeply; so does every lobe of a normal tilted almost 90° from the geometric one. Surfaces without a normal map render bit for bit as before; occlusion dims light arriving along sampled directions (the sky and bounced light) but not lights or emissive surfaces sampled directly, as the rasterizer applies it to ambient and image-based light only. Camera and shadow rays pass through an `alpha: cutout` surface below its cutoff and through a blended or `hash` surface with probability 1 − alpha, so cut-out foliage casts cut-out shadows and blended surfaces cast partial ones. An `unlit` surface shows its base color (texture and vertex color included) plus emission to camera rays and specular reflections and refractions, still casts shadows, and lights nothing around it, as in the rasterizer. The base color is multiplied by the object's `tint`, `selfModulate` and the `modulate` of it and its ancestors, as the rasterizer multiplies it, in `BakeScene` too. A material with `blend: lighter`, `multiply` or `screen` composites over what lies behind it as the rasterizer blends it, adding its color times its alpha, multiplying by its color, or lightening by it; like the rasterizer's blended parts it casts no shadow, and bakes see through it.
- **Poses**: skinned and morphed meshes are traced in the pose the rasterizer draws when the render starts (`scenemodel.Drawable.PosedMesh`), so pose them first, with `Skin.ApplyPose` from an `anim3d` clip, cutscene seeking or `Drawable.SetMorphWeights`, to path-trace a frame of an animation. A part mirrored by a negative scale or by its skin's joints keeps its outside as the front face, as the rasterizer draws it (`Drawable.PartMirrored`), and `BakeScene` bakes a mirrored part from the outside too.
- **Terrains and decals**: terrains are traced at full detail, not at the rasterizer's level of detail, and each hit is shaded by `render3d.EvaluateTerrainMaterial` from the splat, layer, height-blend and slope-triplanar samples the terrain shader reads, so terrains cast and receive shadows and bounce their color. Foliage instances are traced at the draw distance and density the rasterizer uses from the camera, but not culled to the view, so instances outside it still cast shadows. A decal blends its color and normal map into the surface it lands on, weighted by its alpha, before that surface is lit, on the receivers the rasterizer picks: never the decal's own object, only layers in its mask, only inside its box, and never a terrain. The rasterizer composites decals over the lit surface without lighting them, so a decal's brightness can differ between the two renders.
- **Labels, sprites and fur**: labels and sprites are traced as unlit quads turned toward the camera as the rasterizer turns them (facing it, about their axis, or fixed), at the sprite frame for the scene time and in the object's tint, modulate and alpha. Each composites over what lies behind it by its alpha and casts no shadow, as the rasterizer blends billboards and leaves them out of its shadow pass. A label's distance-field glyphs are shaded into one image, with the rasterizer's coverage and outline, at twice the atlas resolution. Fur is traced as the strand ribbons the rasterizer turns toward the camera, colored from root to tip, and shaded and lit only through each strand's root normal as the rasterizer is, never flipped toward the camera or replaced by the ribbon's face. A strand whose root faces away from the camera gets no direct light in the trace, while the rasterizer, which clamps N·V for such a normal, lights it from the lights its root faces. It casts shadows as `castShadow` says: `off` fur casts none, and `only` fur shows nowhere but in its shadow, as the rasterizer draws it into its shadow passes and not its main pass. This holds for lights and emissive surfaces reached by bounced rays as well as by shadow rays. Dense fur comes out somewhat darker than in the rasterizer, whose shadow map misses most of the strands' shadows on each other.
- **Ray visibility, holdouts and shadow catchers**: an object's scene fields `rayVisibility`, `holdout` and `shadowCatcher` (see [scenemodel](scenemodel.md)) apply to the path tracer alone, terrain foliage included. A ray passes through an object hidden from its kind; `castShadow: "off"` hides a drawable from shadow rays and `castShadow: only` from all others. Area lights and emissive surfaces are blocked only by what blocks shadow rays, in reflections too, so an object hidden from `glossy` rays alone still darkens a lamp seen behind it in a mirror. With `Hardware`, rays of a kind some object is hidden from are traced on the CPU, as is the light on a shadow catcher.
- **Alpha**: when a rendered object is a holdout or a shadow catcher, `CameraImage.Alpha` holds each pixel's coverage, `Pix` is premultiplied by it, and `RenderCameraImage` returns a premultiplied `image.RGBA`. Holdouts and the sky behind the scene are transparent. A shadow catcher is black with an alpha of one minus the ratio of its light, by luminance, with the other objects to its light with only shadow catchers and the light of emissive objects in the scene, so composited over a photograph it darkens the ground as the objects would; light they add to it is dropped.
- **Bakes stay diffuse**: `BakeScene` and `Bake` still integrate only diffuse light, treating a metal or glass surface as its diffuse albedo `(1 − metallic) × baseColor`. They read the base color, emission and alpha as the camera render does: bounce light takes the base color texture through its sampler, `uv` transform or triplanar projection with vertex colors, emissive surfaces light through their emissive maps, KTX2 textures are decoded, and light passes through cut-out and blended surfaces, so foliage cards and grates cast cut-out shadows. A lightmap stores the irradiance the runtime multiplies by that albedo, which does not depend on the viewer, while specular reflection and refraction do, and the runtime adds the specular term from its own lights and image-based lighting.
- **Pixel filter**: each pixel averages its samples with a one-pixel box by default. `CameraRenderOptions.Filter` selects `PixelFilterGaussian` or `PixelFilterBlackmanHarris` instead, which alias less on thin geometry and high-contrast edges, and `FilterWidth` (0.01 to 10 pixels) scales the filter as Cycles does: a box covers one width, a Gaussian has a standard deviation of a quarter of it, and Blackman-Harris spans twice it. 0 uses 1 for the box and 1.5, Blender's default, for the others. Every sample keeps the same weight, so the filters work with adaptive sampling, sample plans, depth of field and the `Hardware` options; replay a `CameraSamplePlan` with the filter that recorded it.
- **Sampler**: `CameraRenderOptions.Sampler` selects how camera paths are sampled. The default `CameraSamplerIndependent` draws independent random numbers; `CameraSamplerSobol` draws the pixel, lens, light and BSDF samples, and whether a path passes each alpha-blended surface, from an Owen-scrambled Sobol sequence, which gives less noise at equal samples per pixel, most of all under broad lights and skies and with a power of two for `Samples`. A small bright feature that only a few samples find gains little. Both converge to the same image and work with adaptive sampling, sample plans, depth of field and the `Hardware` options; replay a `CameraSamplePlan` with the sampler that recorded it. Caustic photons always use independent numbers.
- **Aperture**: `CameraRenderOptions.Aperture` shapes the lens opening `DepthOfField` blurs with, and so the bokeh. `Blades` (0 for round, or at least 3) makes it a regular polygon with the same area as the round opening, `BladeRotation` turns the polygon counterclockwise in radians, and `Ratio` (height over width, 0.01 to 100, 0 for 1) squeezes the width as an anamorphic lens does, so 2 gives bokeh twice as tall as wide. It works with every other option, including the `Hardware` ones, and is an error without `DepthOfField`. The rasterizer's depth of field stays round.
- **Scene cameras**: `opts.ApplySceneCamera(c, cam, pose)` sets `Panorama`, `DepthOfField`, `Aperture` and `Shutter` from what a scene file gives the camera `c` (`panorama`, `dof` with `blades` and `bladeRotation`, and `motionBlur`; see [Path-traced camera optics](scenemodel.md#path-traced-camera-optics)), for a render from `cam := c.SceneCamera(aspect)`. Set `Width` and `Height` first. `pose` moves the scene to a time in frames from the one being rendered and returns the camera then; a nil `pose` leaves motion blur out.
- **Panoramas**: `CameraRenderOptions.Panorama` renders a panorama from the position and orientation of a perspective camera, whose field of view, aspect ratio and lens shift then do not apply. `Kind` selects `PanoramaEquirectangular` (`LongitudeMin`/`LongitudeMax`, `LatitudeMin`/`LatitudeMax`, by default the whole sphere), `PanoramaFisheyeEquidistant` (`FieldOfView`), `PanoramaFisheyeEquisolid` (`FocalLength` and `SensorSize` in millimeters), `PanoramaFisheyePolynomial` (`Polynomial`, the coefficients of a measured lens, Blender's negated), `PanoramaMirrorBall` (not flipped left to right, unlike a photograph of a real ball) or `PanoramaCylindrical` (longitudes, and `HeightMin`/`HeightMax` on a cylinder of radius 1). Angles are in radians from the view direction, right and up positive. To use an equirectangular render as an environment, point the camera along +X with +Y up, which is the layout `CubemapFromHDREquirectangular` reads. Fisheye and mirror-ball images are circles: `CameraImage.Alpha` holds the coverage of each pixel, 0 outside, and the tone-mapped image is transparent there. `DepthOfField` works with the fisheye and cylindrical kinds, measuring the focus distance along each ray, and is an error with the other two; every other option, the `Hardware` ones included, works with all of them.
- **Several views**: `lightbake.PrepareCameraScene(built)` returns a `*CameraScene` whose `Render(cam, opts)` gives `RenderCamera`'s result while the posed meshes, the decoded textures and the structure rays are traced through carry over from one render to the next. Every option may differ between renders except `Shutter`, which only `RenderCamera` takes. After a change to the scene, call `Update(built)`: lights and the environment alone cost next to nothing, and a moved or deformed mesh or a changed material builds the ray structure again but keeps the textures. Labels, sprites and fur that turn to the camera, terrain foliage chosen by distance, and displaced meshes diced for the camera make each view prepare the meshes again. A ray-query device keeps its copy of all this and the compiled shaders from one render to the next as well. `Prepare(cam, opts)` has it compile the shaders for a later render before you need them; under Vulkan the driver compiles the shaders of several pictures at the same time. With `CameraRenderOptions.AnyMaterial` scenes of unlike materials share their shaders, so a look that is new needs no compile. `Close` releases it; call it before you close the device.
- **Motion blur**: `CameraRenderOptions.Shutter` (`*CameraShutter{Open, Close, Steps, Pose}`) blurs what moves between the times `Open` and `Close`. `RenderCamera` calls `Pose` at `Steps` even times from one to the other (default 3, 2 to 129); it moves the scene there, by script, animation clip or skin pose, and returns the camera, or nil to keep the one given. Each sample then sees the camera, lights, decals and meshes at a moment of its own, shadows and bounced light included, so a moving object leaves a smooth streak, and the render takes about as long for any number of poses. Between two poses nodes turn by the shortest rotation while positions, scales and deformed vertices move in straight lines, so take enough poses that nothing turns by half a turn between two of them. Materials and the sky stay as at the first pose, and what a visibility or sprite frame change switches does so halfway between two poses. The scene is left in the last pose. A shutter always renders on the CPU, whatever the `Hardware` options and `GPUDevice` say, and is an error together with `Caustics`; every other option works with it. A mesh with a displacement map may move and turn but not deform, which is an error, and is diced for its place at the first pose. Fur blurs as ribbons, but fur traced as fibers with `Hair` must stand still, and so must the fog and smoke that `Volumes` traces, or the render is an error. `PassDepth` is measured from the camera at each sample's moment.
- **Output**: `RenderCamera` returns the averaged linear radiance per pixel in a `CameraImage`; `RenderCameraImage` applies `built.Environment.ToneMap` (exposure, tone-mapping operator and color adjustments) through `render3d.ApplyToneMap`.
- **Light and data passes**: `CameraRenderOptions.Passes` selects buffers to record in `CameraImage.Passes` without changing `Pix`. The light passes `PassDiffuse`, `PassGlossy` and `PassTransmission` split light by the lobe of the first surface into `Direct`, `Indirect` and `Color`, and `(Direct + Indirect) × Color` of the three plus `Emission` and `Environment` is `Pix`. The data passes hold depth along the camera's axis, world normal, position, UV, albedo, and object and material index of the first surface, averaged over the samples that reach one, whose share is `Coverage`; an index is the one most samples saw. Surfaces composited over what lies behind them, holdouts and shadow catchers have no data.
- **Denoiser guides**: `PassDenoise` records in `CameraImage.Passes.Denoise` what a denoiser needs, averaged over the same samples as `Pix`: the diffuse light apart from the rest, the variance of each, the colors those two are tinted by, and the normal and distance of the surface. All describe the first surface that is not a smooth mirror or clear glass, so a reflection or what lies behind a pane is described rather than the mirror. It is the one pass that ray-query devices which trace whole paths record too.
- **Light groups**: `CameraRenderOptions.LightGroups` records the light of the scene objects each `CameraLightGroup` names, and of the environment, in `Passes.LightGroups`, and that of all other sources in `Passes.Ungrouped`; they add up to `Pix`, so lights can be rebalanced after rendering. Light passes and light groups are an error with `HardwareShading`; data passes work with every option. `RenderCameraImage` accepts neither.
- **Light and shadow linking**: a light's `lightMask` and `shadowMask` are matched against the objects' `layers` as in the rasterizer. A surface outside the light mask gets nothing from the light directly, does not show it in reflections and focuses no caustic from it, but still receives the light other surfaces bounce. A mesh outside the shadow mask does not block the light, though the light still lights it; glass left out this way lets the light through unchanged, counted once. `BakeScene` ignores both masks. With the `Hardware` and `gpu.RayQuery` options, shadow rays toward a light whose shadow mask leaves out a mesh are traced on the CPU, and such a light turns `HardwareShading` off for the render.
- **Many-light sampling (light tree)**: when a scene has more than 8 active local lights (point, spot, and area lights), `RenderCamera` builds a spatial and orientation-cone light tree BVH (Conty Estevez and Kulla 2018) and importance-samples one local light per shading point using its power, bounds, orientation cone, surface normal, and `lightMask`, weighting BSDF-hit emitters with the matching selection probability for unbiased MIS while keeping directional lights and the environment outside the tree. Scenes with 8 or fewer local lights, and ray-query devices that trace whole paths, take every light at the first surfaces of a path. Where a path goes on from a rough surface and the scene has 6 or more point and spot lights without a radius, they trace one shadow ray for one of these, picked by what each would send on if nothing stood before it, which costs hardly any noise and saves most of the shadow rays.
- **Environment sampling**: `CameraRenderOptions.EnvironmentSampling` also samples the sky as a light. Every surface a path goes on from traces one more shadow ray toward the brighter parts of the HDR cubemap or gradient, weighted against its sampled direction by the power heuristic, so a small bright sun in an HDRI casts clean shadows at tens of samples per pixel instead of fireflies. It changes the noise, not the light, with one exception: the clamp on light gathered after a diffuse bounce, which darkens a strong sun without the option, no longer applies to what the first surface receives straight from the sky, and takes less from what later surfaces do. A sky as bright in every direction renders bit-for-bit as without it. For rooms lit through windows, put an area light with `portal: true` over each opening, its front facing the room: surfaces in front of a portal then look for the sky only through portals, which helps an even sky too. Light through an unmarked opening still counts, by sampled directions alone. The option works with every other one; with `HardwareShading` the sky is shaded on the CPU, and the sky's light through glass still comes from refracted rays alone, so its caustics stay noisy.
- **Solid and thin glass**: a transmissive material refracts light into the solid its mesh bounds when the material is single-sided or the mesh, all its materials together, is closed, whatever its double-sided flag says, since Blender exports glass double-sided. Double-sided glass on a mesh with a border, such as a single sheet, is thin-walled: it has no inside, so light bends at each crossing as it does into glass and never back out. So is a double-sided material whose `KHR_materials_volume` or `volume` block has a thickness of 0 (`lightbake.Material.ThinWalled`), even on a closed mesh. Inside a solid, light is absorbed by the attenuation distance and color of that volume over the way it travels, on every device; thin walls absorb nothing.
- **Transmissive shadows and caustics**: `CameraRenderOptions.TransmissiveShadows` accumulates RGB transmittance along direct-light shadow rays crossing transmissive surfaces—exact dielectric Fresnel `1 − F(cos θ, ior)`, base-color and transmission-texture tinting, and optional Beer-Lambert volume absorption (`Material.AttenuationDistance`, `Material.AttenuationColor`)—instead of treating glass as an opaque blocker. `CameraRenderOptions.Caustics` (`*CausticsOptions{Photons, GatherRadius, MaxBounces}`) enables a deterministic caustic photon map seeded from `Seed` (byte-identical for any `Workers`) that traces L-S+-D paths from punctual lights (point, spot and directional) through specular transmissive and reflective targets onto diffuse receivers using a flux-conserving Epanechnikov kernel; when both are enabled, punctual lights shadowed by caustic-eligible refractive surfaces are transported by the caustic map rather than straight-line shadow transmittance so transmitted energy is not double-counted. A light with a `radius` is not in the caustic map: like an area light, its caustics come from the traced paths that reach it. With `TransmissiveShadows`, lights with a `radius`, area lights and emissive surfaces light what lies behind glass straight through it.
- **Path guiding**: `CameraRenderOptions.PathGuiding` (`*PathGuidingOptions{Probability, TrainingSamples}`) lowers the noise of scenes lit indirectly through a small part of the directions, such as a room lit through a door gap. `TrainingSamples` per pixel (a quarter of `Samples` by default) are traced first to learn how much light arrives from each direction in each region of the scene, and are left out of the image; a bounce off a diffuse or rough surface then follows what was learned with a chance of up to `Probability` (0.5 by default), less in regions where training found that it does not lower the noise. The mean is the same as without guiding, except that the clamps on bright indirect light cut a different share of it. It adds time where light sampling already finds the light, so leave it off for open, directly lit scenes. It cannot be combined with `DirectOnly`, and with `Hardware` or `GPUDevice` the training runs on the CPU.
- **Random-walk subsurface scattering**: `CameraRenderOptions.RandomWalkSubsurface` (`*RandomWalkSubsurfaceOptions{MaxSteps, Anisotropy}`) opts into volumetric random-walk subsurface scattering inside closed solid meshes (`!DoubleSided`, `Subsurface.Amount > 0`) while keeping the default wrapped surface lobe bit-identical when nil. Per-channel mean free path is taken from `Material.SubsurfaceRadius` or `Subsurface.Radius × Subsurface.Color` (both scaled by `ThicknessTexture`), target diffuse reflectance (`BaseColor`) maps to Henyey-Greenstein single-scattering albedo via van de Hulst's inverse and the similarity relation for anisotropy `g` (`Material.SubsurfaceAnisotropy` or `RandomWalkSubsurfaceOptions.Anisotropy`), free-flight distances use balance-heuristic spectral channel MIS with Russian roulette and same-mesh boundary detection, and direct lighting plus caustics are evaluated on boundary exit with deterministic per-sample RNG (byte-identical across `Workers`).
- **Bevels and occlusion tints**: a material's [`bevel`](resources.md) block (`lightbake.Material.BevelRadius`) rounds the shading normal near the edges of its object, averaging the normals that short probe rays find within the radius over all parts of that object (each foliage instance of a terrain is its own), and its `ambientOcclusion` block (`AORadius`, `AOStrength`, `AOColor`) mixes the base color toward a color by the share of cosine-weighted rays that nearby geometry blocks. Both act at every hit the path shades, on caustic photons and with every option, on the GPU as on the CPU, and leave surfaces out of their reach bit-identical. Unlit surfaces ignore them, bakes and the rasterizer do too, and a straight shadow ray through glass takes the tint but, as with normal maps, not the bevel.
- **Determinism**: each sample seeds its RNG from `(Seed, x, y, sample)` and the image is split into fixed tiles, and caustic photon emission chunks are indexed deterministically from `Seed`, so the bytes are the same for any `Workers` value and on every run with the same `Seed`, and a different `Seed` changes only the noise.
- **Displacement**: a mesh whose material has a [`displacement`](resources.md#3d-material-maps-and-modes) map, or glTF's `KHR_materials_displacement`, is diced and displaced before anything is traced, so its silhouette, self-shadowing, reflections and shading normals follow the relief on the CPU and on the GPU paths alike. `CameraRenderOptions.Displacement` (`*DisplacementOptions`) sets the longest edge: `PixelEdge` pixels (default 1), measured as if the surface faced the camera and growing up to `OffscreenScale` times (default 4) outside the view, or `EdgeLength` world units everywhere. `SubdivisionLevels` first smooths the control mesh by Loop subdivision. `MaxTriangles` (default 2,097,152) bounds the diced triangles of the whole render: when it is too few, the longest edges are split first. `CameraImage.Displacement` reports the triangles, the longest edge left and whether the budget cut the dicing short. Decals land on the displaced surface, while fur grows from the undisplaced one; `heightMap` parallax is not traced.
- **Hair**: `CameraRenderOptions.Hair` (`*HairOptions`) traces fur as fibers instead of the rasterizer's ribbons, so it glows when lit from behind, shows a primary highlight and a colored secondary one, and shades itself. `Shape` is `HairRound`, tubes along the strands' smoothed curves, or `HairRibbon`, flat ribbons turned toward each ray. Fibers scatter light by the model of Chiang et al. 2016, which Cycles' Principled Hair uses. Their color is the fur's `rootColor` and `tipColor`, or that of the pigments `Melanin` (about 0.3 blond, 1.3 brown, 8 black) and `Pheomelanin` when either is set. `Roughness` and `AzimuthalRoughness` (default 0.3), `IOR` (1.55) and `CuticleTilt` (2 degrees, given in radians) shape the highlights. Much of the color of light fur is light scattered between strands, so raise `Bounces` well above the default 3 for it. A scene with fur then renders on the CPU even when GPU options are set, fails with `Passes` or `LightGroups`, which do not record fibers, and with fur that is a shadow catcher, and fur gathers no caustics. Fibers honor their fur's `rayVisibility` and `holdout` as ribbons do.
- **Volumes**: `CameraRenderOptions.Volumes` (`*VolumeOptions`) traces light through [fog volumes](#local-fog-volumes) and [smoke domains](#smoke-and-fire-domains), which are left out otherwise. They dim what lies behind them, shade surfaces and themselves, scatter light up to `Bounces` times (default 8, counted apart from the surface bounces; dense white clouds need more), and glow. Seek smoke with `Built.SeekTime` before rendering. A volume's density is extinction per world unit and its color the light each scattering keeps. Scattering conserves energy as surfaces do, so sunlight scattered once is 4π times dimmer than in the rasterizer, whose phase function is 1 for isotropic fog. Fire and glowing fog light surfaces through bounced rays, which need `CameraRenderOptions.Bounces` and are absent with `DirectOnly`. Volumes dim caustic photons without scattering them, and point, spot and directional lights reach a volume through glass only with `TransmissiveShadows`. A scene with volumes then renders on the CPU even when GPU options are set, and `Passes` and `LightGroups`, which do not record the light volumes scatter, are an error with it. The environment's fog is not one of them; see the next item.
- **Environment fog**: `CameraRenderOptions.Fog` draws the environment's distance and height fog as the rasterizer does, blending what the camera sees of each surface toward the fog's color by `render3d.Fog.Factor`. The sky, labels, sprites and `noFog` materials stay clear, and glass shows the fog of what lies behind it. The fog dims no light, casts no shadow and does not show in reflections. `Passes` and `LightGroups` count its light as the environment's.
- **Occlusion maps**: occlusion textures dim sky light and bounced light as the rasterizer's do. `CameraRenderOptions.IgnoreOcclusionMaps` leaves them out, as the traced paths find the same shadows in the geometry and a baked map darkens its creases twice.
- **Back faces**: single-sided materials are culled as in the rasterizer. `CameraRenderOptions.IgnoreCulling` and, for bakes, `Options.IgnoreCulling` trace them from both sides instead, as Cycles does with Blender's Backface Culling; emissive ones then light both sides. `CameraRenderOptions.CullCamera` on top keeps the back faces out of the camera's own sight, so the picture still shows what the rasterizer draws while layers of open surfaces, such as shells of fur, shade each other. Glass and random-walk subsurface scattering still take their meshes for closed solids.
- **Not modeled**: `anisotropy`, `rim`, `backlight`, scene-document volume absorption properties, the environment's LUT, particle emitters and denoising.
- **Standalone BVH, batched GPU ray queries, and `gpu.RayQuery` baking**: `lightbake.NewBVH(positions, indices)` builds the same binned-SAH BVH over plain double-sided triangles (skipping degenerate triangles while keeping input triangle indices in `Hit.TriIdx`), and `(*BVH).TraceBatch(hw, rays, tMin, tMax, anyHit, out)` runs closest-hit or any-hit batches over the shared threaded GPU traversal (recording misses as `Hit{TriIdx: -1}` and tiling batches within device texture and storage-buffer limits) or falls back to matching CPU traversal when `hw` is nil. Setting `Options.GPUDevice` / `Options.Hardware` (or `CameraRenderOptions.GPUDevice` / `HardwareRayQuery`) accelerates `Bake`, `BakeLightProbeGrid`, `BakeTetrahedralProbes`, and `RenderCamera` with native `gpu.RayQuery` (`BLAS`/`TLAS` + WGSL `enable wgpu_ray_query;` compute shaders, supporting textured diffuse/emissive materials with UV transforms and samplers, vertex colors, triplanar projection, `AlphaMask` cutouts, spot projector cookies, and lights with a finite `radius` or a narrowed `spread`) whenever `dev.SupportsRayQuery()` and `dev.SupportsCompute()` are true, transparently falling back to the CPU path otherwise (with `Stats.Device` and `Stats.FallbackReason` reporting the backend used); bakes also use the CPU for non-effect `AlphaBlend` materials or point cubemap projector cookies. In `RenderCamera`, the shader traces whole paths without a host round trip per bounce: it draws every material property and map of the PBR material (normal maps, clearcoat, sheen, anisotropy, specular, thin films, transmission with absorption, diffuse subsurface), alpha blending and cutouts, depth of field, adaptive sampling, the Sobol sampler, environment sampling with its portals, light clamps, glossy filtering, light masks, and objects hidden from some kinds of rays. Fog, volumes, hair, motion blur, panoramas, pixel filters, passes and light groups, light linking over more than 31 kinds of layers, bounce limits by kind and caustic switches, path guiding, caustics, transmissive shadows, dispersion, random-walk subsurface, shader-graph, terrain, decal, bevel and effect-blend materials, holdouts and shadow catchers, and point-light cookies need the CPU, and `CameraImage.FallbackReason` names the first of them found, `CameraImage.Fallback` also the scene object that needs it. `CameraRenderOptions.OnHost` hears of a render on the CPU before its first ray, with the reason, and then about once a second how much of it is done. Such a scene sends the device its rays one bounce at a time and shades on the CPU, or with `CameraRenderOptions.HardwareWholePaths` stays on the CPU altogether, which is faster unless the scene is far slower to trace than to shade. `BakeTetrahedralProbes` measures single-sided wall-backface hit fractions, relocates probes away from nearby or enclosing walls within `MaxVirtualOffset`, records wall-avoidance normals and per-probe `Validity` weights, and returns a Delaunay `*render3d.TetrahedralProbeVolume`.

## Point and spot light shadows (`SpotShadowMap`, `SpotShadowAtlas`, `PointShadowMap`)

`SpotShadowMap` shadows the first spot light (`rig.Spot[0]`), `SpotShadowAtlas` shadows up to `MaxShadowedSpotLights` (4) spot lights across a 2×2 depth atlas (both in `LightRig.Spot` via `LightRig.SpotShadowTiles` and in clustered local lists via `ClusterLight.ShadowTile`), and `PointShadowMap` shadows the first point light (`rig.Point[0]`) of a `LightRig`. They render depth-only `FormatDepth32Float` maps from the rig's own `SpotLight` and `PointLight`, and the lit PBR pipelines multiply each shadowed light's contribution by its shadow visibility, so a shadowed light is shaded exactly like the same light in `LitPBRWGSL` (Cook-Torrance GGX, energy-conserving Lambert, `PointLightAttenuation`, glTF cone falloff). Everything runs on every NSGo backend, the WebGL 2 / OpenGL ES 3.0 profile (`nsgotest.NoGPUCompute`) and the software renderer included:

```go
spot, err := render3d.NewSpotShadowMap(cx, dev, render3d.DefaultSpotShadowConfig())
litPipe, err := render3d.NewLitPBRSpotShadowPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBufs[0].Layout(), spot.Layout(), gpu.FormatDepth24Plus)

// Each frame in OnFrame:
_ = spot.Update(dev, rig.Spot[0]) // the light the shadow attenuates
if sp := spot.BeginShadowPass(dev, frame); sp != nil {
	spot.DrawCaster(sp, pillarMesh, pillarModel) // false when the pass is full
	sp.End()
}

mp := frame.BeginRenderPass(gpu.RenderPassDesc{ /* color + depth */ })
mp.SetPipeline(litPipe)
mp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mp.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
mp.SetBindGroup(render3d.LocalShadowGroup, spot.BindGroup())
for i, mesh := range meshes {
	mp.SetBindGroup(render3d.PBRDrawGroup, drawBufs[i].BindGroup()) // per-draw model matrix and material
	mesh.Draw(mp)
}
mp.End()
```

For a point light, update from `rig.Point[0]`, draw with `NewLitPBRPointShadowPipeline`, and render the cube faces:

```go
_ = point.Update(dev, rig.Point[0])
for face := range gpu.CubeFace(render3d.PointShadowFaceCount) {
	if fp := point.BeginFacePass(dev, frame, face); fp != nil {
		point.DrawCaster(fp, blockerMesh, blockerModel)
		fp.End()
	}
}
```

- **Spot projection**: a square `[0, 1]`-depth perspective from the light's `Position` along its `Direction` with a field of view of `2 * OuterConeAngle` (`SpotShadowViewProj`). The far plane is the light's `Range`, or `SpotShadowConfig.Far` (default `DefaultLocalShadowFar`, 50) for a light with `Range` 0; `Near` defaults to 0.1. A cone wider than `MaxSpotShadowConeAngle` (just under 90°) cannot be projected and `Update` returns `ErrInvalidLocalShadow`.
- **Area light tiles**: `NewAreaShadowAtlasTile` projects an `AreaLight` from its center along `Direction` over twice `ShadowConeAngle` (`AreaShadowViewProj`, default `DefaultAreaShadowConeAngle`, 60°) and records the rectangle's size at the near plane, and `NewSpotShadowAtlasTile` builds a spot tile, so `UpdateUniform` can fill the atlas with both. An area tile is filtered with percentage-closer soft shadows that use comparison taps only, so it runs wherever the spot atlas does: a blocker search at the receiver's depth and three depths between it and the light estimates how far occluders sit from the receiver, and sizes a 6×6 filter to the penumbra the rectangle throws from there, comparing each tap against the receiver's plane and jittering the grid per shadow texel. One depth map from the rectangle's center cannot tell which part of the light a receiver sees, so surfaces facing away from the center and thin occluders under lights many times their width differ most from a path trace.
- **Spot atlas (`SpotShadowAtlas`)**: packs up to `MaxShadowedSpotLights` (4) perspective spot tiles into one `(2 * Resolution) × (2 * Resolution)` 2D `FormatDepth32Float` atlas (`SpotShadowConfig.AtlasSize()`). Call `atlas.Update(dev, spots)` (or `UpdateUniform` to override per-tile biases), record casters per tile between `atlas.BeginTilePass(dev, target, tile)` and `pass.End()` (tile 0 clears the atlas with `LoadClear`; tiles 1..3 keep prior tiles with `LoadLoad`, each clamped by viewport and scissor), and draw with `NewLitPBRSpotShadowAtlasPipeline` (`LitPBRPipelineOptions.SpotShadowAtlasLayout`) or `SpotShadowAtlasWGSL` / `SpotShadowAtlasWGSLForGroup`. `sample_spot_shadow_tile` and `sample_spot_shadow_atlas` use only `textureSampleCompareLevel` with per-tile UV clamping (`0.51 / tileRes`). `LightRig.SpotShadowTiles` optionally maps each `rig.Spot[i]` to a tile index in `0..3` or `-1` (nil defaults slots `0..3` to tiles `0..3`), and `ClusterLight.ShadowTile` (default `-1`) lets shadowed spot and area lights in `ClusteredLightSystem` (both storage-buffer clustered and uniform-buffer fallback paths) sample their atlas tile via `shade_pbr_clustered_layered_spots`.
- **Point atlas (`PointShadowMap`, `PointShadowAtlas`)**: `PointShadowMap` packs one point light's six 90° cube faces into a `(3 * FaceResolution) × (2 * FaceResolution)` 2D depth atlas, and `PointShadowAtlas` generalizes this to up to `MaxShadowedPointLights` (4) simultaneous point lights packed into one 2D depth texture (`1` light → `3×2`, `2` → `6×2`, `3..4` → `6×4` via `PointShadowConfig.PointAtlasSize()`, zero extra texture bindings). Call `atlas.Update(dev, points)` (or `UpdateUniform`), record casters between `atlas.BeginTileFacePass(dev, target, tile, face)` and `pass.End()` (tile 0, face 0 clears the atlas; subsequent passes load), and sample via `PointShadowAtlasWGSL` / `NewLitPBRPointShadowAtlasPipeline` (`LightRig.PointShadowTiles` and `ClusterLight.ShadowTile` for `ClusterLightPoint`).
- **Casters**: `DrawCaster` writes each caster's `(lightViewProj, model)` into its own 256-byte dynamic-offset slot, so many casters draw in one pass. `MaxCasters` (default 256, at most `MaxLocalShadowCasters`) applies per spot pass, per spot atlas tile, and per point `(tile, face)`; each tile or face has its own slots, so tiles and faces can be refreshed in any order. `DrawCaster` returns false when the pass, tile, or face is full or `Update` has not run yet.
- **Soft filtering, VSM, and tinted transmissive shadows (#4270)**:
  - `ShadowFilter` (`DirectionalShadowConfig.PCFKernel`, `CSMConfig.Filter`) and `LocalShadowFilter` (`SpotShadowConfig.Filter`, `PointShadowConfig.Filter`) support `Hard`, `PCF3x3`, `PCFSoft` (16-tap rotated Vogel disk with interleaved gradient noise for banding-free wide softness), `PCSS` (contact-hardening penumbra driven by `DirectionalLight.Angle` or local `LightRadius`), and `VSM`.
  - `VSMShadowMap` (`NewVSMShadowMap`, `VSMShadowWGSL`, `NewLitPBRVSMShadowPipeline`) renders depth moments `(z, z²)` into a portable `FormatRGBA16Float` target, applies a separable 9-tap Gaussian blur via `RecordBlur(dev, target)`, and evaluates Chebyshev's upper bound with configurable `MinVariance` and `LightBleedReduction` (`EvaluateVSMShadow` CPU reference).
  - `TransmissiveShadowMap` (`NewTransmissiveShadowMap`, `TransmissiveShadowWGSL`, `TransmissiveShadowWGSLAt`) renders an optional RGB transmittance + minimum-depth shadow pass (`FormatRGBA16Float`, multiplicative RGB blend + `BlendMin` alpha depth, zero extra samplers via `textureLoad`) for transmissive (`Transmission > 0`) and colored transparent casters so direct lighting multiplies by `vec3<f32>` transmittance when enabled (`sceneformat.ShadowSettings.Colored` / `scenemodel.RendererOptions.ColoredShadows`), with zero overhead when disabled.
- **Bind group 3**: `LocalShadowGroup` is `ShadowGroup` (3), the group the directional shadow, VSM, fog, IBL and skinning also use, so a lit PBR pipeline takes one of them (`LitPBRPipelineOptions.SpotShadowLayout`, `SpotShadowAtlasLayout`, `PointShadowLayout`, `PointShadowAtlasLayout`, or `VSMShadowLayout`). A custom shader that needs several, or group 3 for something else, places the bindings with `*WGSLForGroup` and scales its lights with `shade_pbr_layered_shadows_ao` / `shade_pbr_visibility_spots` from `LightWGSL`.
- **Device loss and CPU references**: with `Retained: true` the depth/moment/transmittance targets, samplers, buffers, bind groups and pipelines come back after a device loss. `EvaluateSpotShadow`, `EvaluateSpotShadowTile`, `EvaluateSpotShadowAtlas`, `EvaluatePointShadow`, `EvaluatePointShadowTile`, `EvaluatePointShadowAtlas`, `EvaluateVSMShadow`, `EvaluateTransmissiveShadow` and `PointShadowSelectFace` mirror the WGSL, and `ShadePointVisibility` / `ShadePointLayered` (with `LightVisibility.PointTiles`, `SpotTiles`, `Directional0Tint`) and `ShadeClusteredPointVisibility` reproduce the lit pixel.

## Cascaded shadow maps (`CascadedShadowMap`, `CSMConfig`)

`CascadedShadowMap` shadows the first directional light of a `LightRig` (`rig.Directional[0]`) with up to four cascades (`MaxCascades`), so shadows stay sharp near the camera and still reach the horizon. It is the large-scene alternative to `DirectionalShadowMap`: the lit PBR pipelines shade the rig exactly like `LitPBRWGSL` and multiply that one light by the cascaded shadow, leaving the other lights, ambient and emission unshadowed. Everything runs on every NSGo backend, the WebGL 2 / OpenGL ES 3.0 profile (`nsgotest.NoGPUCompute`) and the software renderer included:

```go
cfg := render3d.DefaultCSMConfig() // 4 cascades, 1024 texels each, 3x3 PCF, texel snapping
cfg.MaxShadowDistance = 80
cfg.Retained = true
csm, err := render3d.NewCascadedShadowMap(cx, dev, cfg)
litPipe, err := render3d.NewLitPBRCSMPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBufs[0].Layout(), csm.Layout(), gpu.FormatDepth24Plus)

// Each frame in OnFrame(frame *gpu.Frame):
shadowFrame := render3d.FitCascadesFromCamera(cam, rig.Directional[0].Direction, csm.Config()) // the light the cascades shadow
_ = csm.Update(dev, shadowFrame)
for i := range csm.CascadeCount() {
	if pass := csm.BeginCascadePass(frame, i); pass != nil {
		for j, mesh := range casterMeshes {
			csm.DrawCaster(pass, mesh, casterModels[j]) // false once MaxCasters distinct models are taken
		}
		pass.End()
	}
}

mp := frame.BeginRenderPass(gpu.RenderPassDesc{ /* color + depth */ })
mp.SetPipeline(litPipe)
mp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mp.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
mp.SetBindGroup(render3d.CSMGroup, csm.BindGroup())
for i, mesh := range meshes {
	mp.SetBindGroup(render3d.PBRDrawGroup, drawBufs[i].BindGroup())
	mesh.Draw(mp)
}
mp.End()
```

- **Splits (`ComputeCSMSplits`)**: `[near, min(far, MaxShadowDistance)]` is divided with the practical split scheme, blending logarithmic and uniform splits by `SplitLambda` (default 0.75).
- **Fitting (`FitCascades`, `FitCascadesFromCamera`)**: each cascade's slice of the camera frustum is cut along the projection's own near and far planes, so perspective and orthographic cameras both work. `FitCascadesFromCamera` uses the near and far planes `Camera.ProjMatrix` uses; shadows start at view depth 0.1 when an orthographic camera's near plane is at or behind it. With `TexelSnap` (the default) each cascade is sized from a bounding sphere and snapped to whole texels, so shadow edges do not shimmer as the camera moves or turns. `CasterPadding` pulls each cascade's near plane toward the light so casters outside the view still cast into it. Fitting and `CSMFrame.EncodeUniforms` allocate nothing.
- **One 2D depth atlas**: the cascades are tiles of one `FormatDepth32Float` texture (1x1 for one cascade, 2x1 for two, 2x2 for three or four), so no depth texture arrays are needed. `Update` refuses, with `ErrInvalidCSM`, a frame fitted with another cascade count, resolution or filter than the atlas, because its tiles, texel size and filter would not match the atlas and its sampler. The first `BeginCascadePass` after `Update`, whichever cascade it draws, clears the whole atlas; render every cascade after each `Update`, in any order.
- **Casters**: `DrawCaster` writes each distinct model matrix into its own 256-byte dynamic-offset slot once per frame and reuses it in the other cascades, so `MaxCasters` (default 256) counts distinct models between two `Update` calls, not draws. When the slots run out it draws nothing and returns false. `DrawCasterGroup` draws with caller-owned transforms instead.
- **Filtering and blending**: `ShadowFilterHard` (one nearest comparison tap) or `ShadowFilterPCF3x3` (nine linear taps clamped inside the cascade's tile), the same `ShadowFilter` the single directional shadow map uses. `PCFSpacing` sets the distance in texels between the nine taps (0 means 1, adjacent texels), so an edge blurs over about `2 * PCFSpacing + 1` texels; it must be finite and non-negative, may change every frame, and above about 2 the taps can show as steps. `CascadeBlendRange` cross-fades into the next cascade over that fraction of each cascade and fades the last one out toward `MaxShadowDistance`; `DebugCascades` tints surfaces by cascade (red, green, blue, yellow).
- **Bind group 3**: `CSMGroup` is `ShadowGroup` (3), so a lit PBR pipeline takes the cascaded shadow map instead of the directional, spot or point shadow, fog, IBL or skinning (`LitPBRPipelineOptions.CSMLayout`). Custom shaders prepend `CameraWGSL` and `CSMWGSL` (or `CSMWGSLForGroup(n)` when group 3 holds something else, or `CSMWGSLAt(group, baseBinding)` to pack CSM alongside material textures inside one bind group within WebGPU's 4-group limit) and pass `sample_csm_shadow(world_pos, world_normal)` to `shade_pbr_shadowed` from `LightWGSL`.
- **Device loss and CPU references**: with `Retained: true` the atlas, sampler, buffers, bind groups and depth pipeline come back after a device loss. `EvaluateCSMShadow` mirrors the WGSL over an atlas read back with `ReadCSMDepthAtlas` / `ReadCSMDepthAtlasAsync`, and `ShadePointShadowed` with that visibility, times `CSMFrame.DebugTint`, reproduces the lit pixel; the tests compare them with the GPU on both profiles and with the golden render `render3d/testdata/golden/csm_large_scene.png` (`UPDATE_GOLDEN=1` rewrites it).

## 3D post-processing (`PostStack3D`, `BloomPass`, `SSAOPass`, `DepthOfFieldPass`)

`PostStack3D` composes screen-space ambient occlusion (`SSAOPass`), depth-aware disc bokeh Depth of Field (`DepthOfFieldPass`), and HDR Bloom (`BloomPass`) over an offscreen 3D color+depth `gpu.RenderTarget` (`FormatRGBA16Float` + `FormatDepth32Float` by default) and writes the final image to the swapchain or a chosen destination texture:

```go
stack, err := render3d.NewPostStack3D(cx, dev, render3d.PostStack3DOptions{
	Width:        uint32(w),
	Height:       uint32(h),
	OutputFormat: dev.SurfaceFormat(),
	Retained:     true,
	EnableSSAO:   true,
	SSAO:         render3d.SSAOConfigFromCamera(cam),
	EnableDoF:    true,
	DoF:          render3d.DepthOfFieldConfigFromCamera(cam, 5.0, 2.0, 5.0),
	EnableBloom:  true,
	Bloom:        render3d.DefaultBloomConfig(),
})

// In OnFrame:
pass := stack.BeginScenePass(frame, core.RGB(0x0c1018))
// ... draw 3D meshes into stack.SceneTarget() ...
pass.End()
_ = stack.ApplyScene(frame.Device(), frame, nil) // SSAO -> Depth of Field -> Bloom -> swapchain
frame.Submit()

// When the view resizes (or the camera zooms), refresh the projection SSAO and DoF depend on:
_ = stack.Resize(dev, uint32(w), uint32(h))
cam.SetViewport(float32(w), float32(h))
_ = stack.SetCamera(cam)
```

- **Composable order and standalone passes**: `PostStack3D` runs enabled stages in fixed order — **SSAO -> SSR -> Depth of Field -> Bloom -> Anime** — routing intermediate results through ping-pong offscreen targets and writing the final stage directly in `OutputFormat` (or blitting cleanly when all stages are disabled). `SetSSAO`, `SetSSR`, `SetDepthOfField`, `SetBloom`, and `SetAnime` (`SetAnimeGBuffer`) toggle a stage; a zero config keeps its current settings, so `stack.SetSSAO(false, render3d.SSAOConfig{})` only turns SSAO off. Each pass (`SSAOPass`, `SSRPass`, `DepthOfFieldPass`, `BloomPass`, `AnimePostPass`) can also be constructed and applied standalone against any caller-owned `gpu.Texture` color and depth attachments via `RenderPassRecorder` (satisfied by both `*gpu.Frame` and `*gpu.Encoder`).
- **Formats and destinations**: `ColorFormat` (scene and intermediate targets) is `FormatRGBA16Float` (default), `FormatRGBA8Unorm`, `FormatRGBA8UnormSRGB`, `FormatBGRA8Unorm` or `FormatBGRA8UnormSRGB`: four filterable channels, because Depth of Field stores its Circle of Confusion in alpha. A nil destination writes to the swapchain in `OutputFormat`; a destination texture must be in `ColorFormat` or `OutputFormat`, and the last stage draws with the pipeline built for that format. Every input and destination must have the pass or stack size, and the destination cannot also be an input; otherwise `Apply` returns `ErrInvalidPostProcess`.
- **Camera projection**: `SSAOConfigFromCamera` captures `cam.ProjMatrix()` and `DepthOfFieldConfigFromCamera` reads the near and far planes and projection kind from that matrix, so the defaults `scene3d.Projection` fills in for zero fields (and an orthographic near plane at or behind the camera) match the depth buffer. Both are captured once; call `PostStack3D.SetCamera` (or `SetConfig` on a standalone pass) whenever the projection changes. With a zero `ProjMatrix`, SSAO falls back to a 60° perspective at the pass aspect ratio with the config's `Near` and `Far`.
- **SSAO (`SSAOConfig`, `SSAOPass`)**: reconstructs view-space positions and edge-preserving normals from the 3D depth buffer, evaluates a deterministic 4–16-sample hemisphere kernel with stratified 4×4 tangent rotation, applies an optional depth-aware bilateral blur (`BlurRadius`, `DepthThreshold`), and multiplies ambient occlusion into the scene color (`AOTexture` exposes the AO map for inspection). Setting `HalfRes: true` computes raw AO and bilateral blur at half resolution (cutting pixel work by 4× on high-DPI targets) and upsamples via 2×2 depth-aware bilateral filtering during composite to eliminate dark edge halos across depth discontinuities; changing `HalfRes` through `SetConfig` takes effect on the next `Resize`, `ComputeAO`, or `Apply`.
- **GTAO (`GTAOConfig`, `GTAOPass`)** (#4284): implements normal-aware Ground Truth Ambient Occlusion (cosine-weighted horizon-angle integration over configurable `SliceCount` and `StepsPerSlice`, with optional view-space normal texture input to eliminate depth-derivative faceting and automatic depth-reconstructed normal fallback). Supports standard-Z, finite and infinite `ReversedZ` (`Far = +Inf`), Jimenez `MultiBounce` colored AO approximation, depth/normal joint bilateral denoise and half-resolution upsampling (`HalfRes: true`), and direct `PostPass` integration in `PostComposer`.
- **Depth of Field (`DepthOfFieldConfig`, `DepthOfFieldPass`)**: linearizes perspective or orthographic `[0, 1]` depth to compute a signed Circle of Confusion around `FocusDistance` ± `FocusRange`, then gathers an 18-tap two-ring disc bokeh blur that prevents blurred background pixels from bleeding across sharp in-focus silhouettes. A positive `LensBlur` swaps the ramp for a thin lens, whose radius `LensBlur * |d - FocusDistance| / d` of the target height grows toward `LensBlur` behind the focus and is capped at `LensBlur` in front of it, nearer than half of `FocusDistance`; `FocusRange` and `MaxBlurRadius` are then unused, and `lightbake` calibrates its sampled aperture to the same radius at infinity.
- **Bloom (`BloomConfig`, `BloomPass`)**: extracts bright LDR or HDR (`> 1.0`) pixels with a quadratic `Threshold` / `SoftKnee` curve, runs either `BloomModeGaussian` (`BlurPasses` separable 9-tap Gaussian horizontal and vertical passes, optionally at half resolution via `HalfRes`) or `BloomModePyramid` (`DefaultPyramidBloomConfig`: progressive 13-tap Jimenez downsample across `MipLevels` 1/2..1/32+ with optional `KarisAverage` firefly suppression on mip 0 and 3×3 tent-filter `FilterRadius` upsample), supports optional selective bloom masking via `MaskTexture` / `SetMaskTexture` / `ApplyWithMask`, and composites the glow additively with `Intensity`.
- **Portability, lifecycle, and reference renders**: every pass uses fragment-only portable WGSL with explicit `textureSampleLevel` and algebraic/precomputed weights (no compute shaders or `exp`/`log2` instructions), running on both full and `nsgotest.NoGPUCompute` (WebGL 2 / OpenGL ES 3.0) profiles, supporting `Resize(dev, w, h)` and `Retained` device-loss recovery. Golden reference renders (`render3d/testdata/golden/post3d_bloom.png`, `post3d_ssao.png`, `post3d_dof.png`, and `post3d_combined.png`) verify each pass and the combined stack; `UPDATE_GOLDEN=1` rewrites them.

## Clustered forward lighting (`ClusteredLightSystem`, `ClusterGrid`)

A `LightRig` shades at most 16 point and 8 spot lights. For scenes with hundreds of local lights, `ClusteredLightSystem` takes the place of `GPULightBuffer` at `LightGroup`: it uploads the same `LightRig` (ambient, directional, and the rig's own point and spot lights) at binding 0, and bins any number of extra local lights (`ClusterLight`) into a 3D grid of screen tiles × logarithmic depth slices (default `16 × 9 × 24`, up to `512` visible lights and `64` per cluster). Each fragment then shades only the lights in its own cluster, with the same Cook-Torrance BRDF and glTF `KHR_lights_punctual` falloff as `shade_pbr`, so clustered and rig lights look identical. Because cluster assignment runs on the CPU, only fragment storage buffers (`Features.StorageBuffers` and `Limits.MaxStorageBufferBindingSize`) are required — compute shaders are not needed, so Apple Metal devices use the full clustered path. On targets without storage buffers (WebGL 2, OpenGL ES 3.0, Linux `GtkGLArea`, and headless tests using `nsgotest.NoGPUCompute`) it falls back to one uniform buffer holding the `FallbackMaxLights` (default `16`) most important visible lights:

```go
sys, err := render3d.NewClusteredLightSystem(cx, dev, render3d.DefaultClusterConfig())
pipe, err := render3d.NewClusteredLitPBRPipeline(cx, dev, camBuf.Layout(), sys, drawBuf.Layout(), gpu.FormatDepth24Plus)

// Convert scene lights once; a Range of 0 (unbounded) gets a derived cutoff range.
local := make([]render3d.ClusterLight, 0, len(lamps))
for _, l := range lamps {
	cl, err := render3d.ClusterLightFromPoint(l)
	if err != nil {
		return err
	}
	local = append(local, cl)
}

// Each frame, before recording draws:
camBuf.WriteCamera(cam)
stats, err := sys.UpdateCamera(frame.Device(), cam, viewW, viewH, rig, local)

pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
sys.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)
```

- **Lights**: `ClusterLight` is a point (`ClusterLightPoint`), spot (`ClusterLightSpot`) or area (`ClusterLightArea`: rect, disk, tube, or sphere; optionally `TwoSided`) record whose `Range` must be positive, because clustering needs a bounding sphere. `ClusterLightFromPoint`, `ClusterLightFromSpot` and `ClusterLightFromArea` convert a `PointLight`, `SpotLight` or `AreaLight` (or build directly with `NewPointClusterLight`, `NewSpotClusterLight`, `NewAreaClusterLight`) and, for `Range == 0`, derive the distance at which `Intensity * max(Color) / d^2` falls to `ClusterRangeCutoff` (1/256). `Update` returns an error wrapping `ErrInvalidClusterLight` for a light that fails `Validate` (including `Range == 0`) or `ErrInvalidLight` for a malformed rig, instead of dropping it. `EvaluateLightAttenuation` reuses `PointLightAttenuation` and `SpotConeAttenuation` for punctual lights.
- **Area lights (`AreaLight`, `ClusterLightArea`)**: supports four real-time shapes (`AreaShapeRect`, `AreaShapeDisk`, `AreaShapeTube`, `AreaShapeSphere`), `TwoSided` emission for planar emitters, and textured `Projector` cookies (`ClusterLight.Projector` / `LightDoc.Projector`). `Intensity` uses the same total luminous quantity as a `PointLight`, spread uniformly across `Shape.Area(Width, Height)`. Rectangles and disks evaluate Heitz et al. Linearly Transformed Cosines (LTC) via a 16×16 lookup table embedded inside the existing `ClusterParams` / `FallbackLightUniform` buffer (zero extra texture bindings; horizon-clipped polygon integration for `AreaShapeRect`, exact 3×3 dual-cone analytical elliptical disk integration for `AreaShapeDisk`); tubes (`Width` length along `Right`, `Height` diameter) and spheres (`Width` diameter) evaluate analytical diffuse integrals plus Karis representative-point specular with roughness energy normalization. When `Projector` is set, the mipmapped cookie atlas is sampled at projected local `(u, v)` with roughness/distance-driven mip filtering, while unprojected area lights stay on the fast path. Shadows come from the spot shadow atlas (see [Point and spot light shadows](#point-and-spot-light-shadows-spotshadowmap-spotshadowatlas-pointshadowmap)); lightmap baking goes through `lightbake`.
- **Viewport size**: `viewW` and `viewH` must be the size of the area the pass renders, starting at its origin, because the shader finds a fragment's tile from `@builtin(position)`. Under a `DynamicResolutionTarget`, pass `ScaledSize()`, not the native size.
- **Shaders**: `NewClusteredLitPBRPipeline` compiles `ClusteredLitWGSL` or `ClusteredFallbackWGSL` (whichever matches `sys.WGSL()`), the `LitPBRWGSL` module with `shade_pbr_clustered` in place of `shade_pbr`, writing sRGB. Custom shaders prepend `CameraWGSL` and `sys.BindingsWGSL()` (`ClusteredBindingsWGSL` or `ClusteredFallbackBindingsWGSL`, both of which include `LightWGSL`) and call `shade_pbr_clustered(world_pos, normal, view_dir, base_color, metallic, roughness, frag_pos)`, which has the same signature on both paths.
- **CPU clustering (`ClusterGrid`)**: view-space cluster AABBs are cached by `(proj, near, far)` and reused across camera motion. `AssignLights` culls off-frustum lights, computes tight screen-tile and depth-slice bounds, tests sphere-vs-AABB (plus conservative cone-vs-AABB rejection for spot lights), and packs `Offsets` and `LightIndices` with zero steady-state allocations. Lights beyond `MaxLights`, and lights beyond `MaxLightsPerCluster` in one cell, are dropped in input order (`TruncatedLights`, `TruncatedClusters`), so put important lights first when a scene can exceed either cap.
- **Fallback selection**: `SelectFallbackLights` drops lights whose bounding sphere is outside the view frustum, then ranks the rest by power, range and distance to the camera. In fallback mode `CulledLights` counts lights outside the frustum or without power, and `TruncatedLights` the visible lights the cap left out.
- **Depth-slice lookup**: the shader finds a fragment's depth slice with a 6-step binary search over a uniform split-depth table rather than `log2` and `exp`, because NSGo v0.3.0's software GPU renderer evaluates those builtins to zero.
- **CPU reference**: `ShadeClusteredPoint` is `ShadePoint` plus every clustered light, and `ShadeClusteredGridPoint` uses only the lights of the fragment's cluster, exactly as the GPU does. Tests compare GPU pixels against them on the full and `NoGPUCompute` profiles, including a 256-light scene.
- **Limits**: `Validate` caps `MaxLights` at `MaxClusterLights` (65,536), keeps `MaxLightsPerCluster` at or below `MaxLights`, and caps index slots (`TilesX * TilesY * SlicesZ * MaxLightsPerCluster`) at `MaxClusterIndexEntries`; `NewClusteredLightSystem` returns `ErrInvalidClusterConfig` when a storage buffer would exceed the device's `MaxStorageBufferBindingSize`.
- **Desktop GPU performance**: measured on a MacBook Pro (Apple M4 Pro, Metal 4, macOS arm64, `2560 × 1440` drawable, 120 Hz display) with 256 animated clustered point lights (~250 visible, ~475 active clusters): sustained `120.0 fps` on the clustered storage-buffer path, with CPU cluster assignment and buffer upload taking ~145 µs/frame.
- **Lifecycle**: set `ClusterConfig.Retained` to restore buffers across GPU device loss; `ByteSize()` reports GPU buffer bytes for `RenderStats` and budgets, and `Close()` releases resources eagerly.

## Splat-map terrain materials (`TerrainMaterial`, `GPUTerrainMaterial`)

Render multi-layer heightmap terrain ([world3d](world3d.md)) blending up to 8 PBR layers from 1 or 2 RGBA weight (splat) maps with per-layer UV tiling, optional height-based contrast blending, optional slope-driven triplanar projection on steep cliffs, and full scene lighting plus shadows:

```go
gpuTerrain, err := render3d.NewGPUTerrainMaterial(cx, dev, render3d.TerrainMaterial{
	Layers:              layers, // 1..8 TerrainLayer values (albedo, normal, metallic-roughness, height, UVScale, HeightBias)
	SplatMap0:           splatImg0,
	SplatMap1:           splatImg1, // optional for <= 4 layers
	HeightBlendContrast: 0.65,
	Triplanar:           render3d.DefaultTerrainTriplanar(),
}, render3d.TerrainMaterialUpload{Label: "alpine", Mipmaps: true, Retained: true})

pipe, err := render3d.NewTerrainMaterialPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), gpuTerrain.Layout(), render3d.TerrainPipelineOptions{
	DepthFormat:  gpu.FormatDepth24Plus,
	ShadowLayout: shadowMap.Layout(), // or CSMLayout / FogLayout at group 3
})

pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
gpuTerrain.Bind(pass) // TerrainMaterialGroup (group 2)
pass.SetBindGroup(render3d.ShadowGroup, shadowMap.BindGroup())
terrainMesh.Draw(pass)
```

- **Texture-array layout**: `GPUTerrainMaterial` packs layer albedo (sRGB), tangent-space normal, and height/roughness/metallic maps into three `gpu.Dim2DArray` textures (`TerrainAlbedoArrayBinding`, `TerrainNormalArrayBinding`, `TerrainMRHeightArrayBinding`) plus the two RGBA splat maps and two optional macro variation textures (`TerrainMacroAlbedoBinding`, `TerrainMacroNormalBinding`) at `TerrainMaterialGroup` (group 2). Total fragment texture bindings stay at 7 (8 with shadows), well within WebGL 2 / GLES 3 limits with zero pipeline permutations across 1–8 layers.
- **Stochastic anti-tiling & distance macro blending**: set `TerrainLayer.StochasticAntiTiling` (and optional `StochasticScale`) for 3-tap hex-grid hash-rotated/offset sampling with explicit analytically rotated gradients (`textureSampleGrad`) and tangent-space normal un-rotation that breaks visible grid repetition. Set `TerrainMaterial.Macro` (`DefaultTerrainMacro()`) to cross-fade per-layer UVs to coarser `MacroUVScale` over `[StartDistance, EndDistance]` (`EvaluateTerrainMacroFactor`) and optionally modulate the surface with terrain-wide `VariationAlbedoImage` and `VariationNormalImage`.
- **Lighting, shadows, fog, and HDR**: `NewTerrainMaterialPipeline` compiles `TerrainMaterialWGSL`, `TerrainMaterialShadowWGSL` (`ShadowLayout`), `TerrainMaterialCSMWGSL` (`CSMLayout`), or `TerrainMaterialFogWGSL` (`FogLayout`), plus `LinearOutput` variants for `HDRTarget` / `ToneMapPass`.
- **Live updates & CPU reference**: call `UpdateUniforms` to tweak transforms, blend contrast, triplanar/macro settings, or per-layer factors/tiling without reallocating textures, `UpdateSplatMaps` to upload repainted splat maps in place, and `EvaluateTerrainMaterial` (with `SampleMaterialTextures: true` for direct image/stochastic/macro evaluation) as the pure-Go CPU reference matching the WGSL shader.
- **Loading directly from `*.terrain.yaml`**: `TerrainMaterialFromDoc(fsys, doc)` decodes either packed RGBA `splatMaps` or per-layer grayscale `weightMap` PNGs, resolves optional `resource.Material` files, per-layer `stochastic` / `macroUVScale` flags, and `macro` variation textures alongside explicit PBR overrides, and validates a `TerrainMaterial` ready for `NewGPUTerrainMaterial`; `MeshFromTerrainMesh` converts `world3d.TerrainMesh` chunks directly into `render3d.Mesh` geometry.

## Depth-tested GPU billboards, Sprite3D, AnimatedSprite3D, and Label3D

`BillboardBatch`, `GPUBillboardBatch`, and `NewBillboardPipeline` draw camera-facing and fixed-plane quads through the 3D depth buffer in a single instanced draw call (`BillboardQuadVertexLayout` at slot 0, `BillboardInstanceVertexLayout` at slot 1). Orientation (`BillboardViewPlane`, `BillboardViewPoint`, `BillboardAxial` with `Axis`, and `BillboardFixed` with `Orientation`), `Pivot`, `Rotation`, UV flipping (`FlipH`, `FlipV`), and constant screen size (`FixedSize`) all run in the vertex shader (`BillboardWGSL` or `BillboardLitWGSL`):

- **Alpha modes & queue routing**: `BillboardCutout` (discard below `AlphaCutoff`), `BillboardHash` (deterministic screen-space dither discard), and two-pass `OpaquePrePass` (opaque depth-writing core pass + depth-tested translucent fringe pass) write depth and route through `Queue` as `BlendAlphaMask` alongside opaque draws; `BillboardBlend` routes as `BlendAlphaBlend` and can be depth- and priority-sorted via `GPUBillboardBatch.UploadSorted`.
- **Lighting & depth controls**: set `Shaded: true` in `BillboardPipelineOptions` and bind a `GPULightBuffer` at group 2 to shade billboards, sprites, and labels with the scene's `LightRig`. Depth testing is enabled by default (`NoDepthTest: true` opts out for always-on-top markers); `DoubleSided: true` disables back-face culling.
- **Zero steady-state allocations**: `GPUBillboardBatch.Stage`, `StageSorted`, `AppendBillboardGPUData`, and `Sprite3D.AppendInstance` reuse internal buffers with zero allocations even at 5,000 billboards. `AppendBillboardData` remains available for compact 64-byte record packing.

`Sprite3D` converts a GPU texture, frame grid (`HFrames`, `VFrames`, `FrameIndex`), pixel sub-rectangle (`Region`), or trimmed `sprite.Atlas` frame (`Atlas`, `FrameName`, or `Frame`) with `PixelSize` (default `0.01`), centering (`Uncentered` opt-out), pixel `Offset`, `FlipH`/`FlipV`, and all shared billboard/alpha/depth/lighting flags into a `BillboardInstance` via `Instance()` or `AppendInstance(dst)`. `AnimatedSprite3D` wraps a `Sprite3D` and drives its frame from `animclip` flipbook clips (`animclip.FromFrames`, `animclip.FromAsepriteTag`, `animclip.FromSpriteAnimation`) with `AddClip`, `Play`, `PlayClip`, `Seek`, `Update`, and `OnEvent`:

```go
anim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{
	Texture:   sheetTex,
	Atlas:     atlas,
	Position:  pos,
	PixelSize: 0.02,
	AlphaMode: render3d.BillboardCutout,
})
anim.AddClip("walk", walkClip)
_ = anim.Play("walk")
anim.Update(dt)
instances = anim.AppendInstance(instances[:0])
_ = batch.Upload(instances)
```

`Label3D`, `GPUSDFTextAtlas`, `GPUSDFTextBatch`, and `NewSDFTextPipeline` render `text.SDFFont` labels (`FieldSDF`, `FieldPSDF`, `FieldMSDF`, `FieldMTSDF`) directly in 3D with screen-space derivative antialiasing, outlines, drop shadows, `ScreenSize` / `FixedSize` constant screen height, optional `LightRig` shading, and depth testing. `Label3D.AppendQuads` delegates to `text.SDFFont.AppendWorldQuads`, and `NewGPUSDFTextAtlas` uploads `font.PageImage(page)` as a linear non-sRGB GPU texture with a linear clamp sampler.

```go
atlas, _ := render3d.NewGPUSDFTextAtlas(cx, dev, sdfFont, 0, render3d.GPUSDFTextAtlasOptions{})
textPipe, _ := render3d.NewSDFTextPipeline(cx, dev, camBuf.Layout(), atlas.Layout(), nil, render3d.SDFTextPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	AlphaMode:   render3d.BillboardBlend,
})
quads = label.AppendQuads(quads[:0], cam)
_ = textBatch.UploadQuads(quads, render3d.SDFTextUploadOptions{ViewportHeight: float32(viewportH)})
pass.SetPipeline(textPipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
atlas.Bind(pass)
textBatch.Draw(pass)
```

## Code-built mesh attributes

`Mesh` and `SkinnedMesh` accept optional per-vertex `Colors` (8-bit packed sRGB), `LinearColors` (linear RGBA `[]math3d.Vec4`, matching glTF `COLOR_0` and `scenemodel.Part.VertexColors`), `ExtraColors` (`ExtraColors[i]` is glTF `COLOR_(i+1)`), `Tangents`, a second UV set, `UV2s`, and further sets in `ExtraUVs` (`ExtraUVs[i]` is glTF `TEXCOORD_(i+2)`); `Validate` checks that each is empty or has one finite entry per position, and `GenerateNormals` and `SplitMeshSpatialXZ` carry `ExtraUVs` and `ExtraColors` while `Subdivide` and `SimplifyMesh` drop them. `Mesh.Custom` holds application-specific per-vertex attributes (`VertexAttribute`, 1 to 4 or 16 (`MAT4`) float, `unorm8` or `unorm16` components per vertex) under names starting with an underscore, the form glTF gives them; the draw paths ignore them, `GenerateNormals` and `SplitMeshSpatialXZ` carry them, and `Subdivide` and `SimplifyMesh` interpolate them like `LinearColors`, keeping their seams. `Mesh.Faces` optionally holds the polygons the triangles were split from: the corner count of each face, face `f` being the next `Faces[f]-2` triangles. `FacesValid` reports whether they take exactly the mesh's triangles. `MergeMeshes`, `GenerateNormals`, the tangent generators, `WeldVertices`, `Transform` and deformations that cut nothing keep `Faces`; every operation that splits, drops or reorders triangles clears it, and code that replaces `Indices` must do the same. `GenerateNormals(smooth, angle)` computes normals from triangle winding: when `smooth` is false it unrolls each triangle into unshared corner vertices with its face normal, and when `smooth` is true it welds positions to average area-weighted face normals within `angle` radians (splitting vertices at sharper creases while keeping UV seams and other per-vertex attributes intact; `angle == 0` or `angle >= pi` smooths without crease splitting). `GenerateMikkTSpaceTangents()` builds per-vertex MikkTSpace tangents with glTF's handedness in `W`, the tangent space glTF specifies for primitives without `TANGENT` and the one bakers write normal maps in, so a baked normal map shades without seams; `scenemodel` gives normal-mapped parts these. For quad-native or per-corner baking, `mesh3d.GenerateMikkTSpaceCorners` and `mesh3d.GenerateMikkTSpaceCornersWithThreshold` evaluate MikkTSpace directly on triangles and quads with a configurable angular threshold and return one tangent per face corner in input order. `GenerateTangents()` is a faster tangent along increasing U that is not MikkTSpace, with its bitangent along increasing V. `SimplifyMesh(m, opts)` (and `SimplifySkinnedMesh` for `SkinnedMesh`) simplifies triangle geometry using deterministic Garland–Heckbert quadric error metric edge collapse to `SimplifyOptions.Ratio` or `TargetTriangles` (partitioning dense meshes into deterministic spatial clusters decimated in parallel across available CPU cores before a global seam pass, with bit-identical output regardless of `GOMAXPROCS`), stopping early when `MaxError` would be exceeded, counting how far the texture given by the UVs slides across the surface like surface error, while preserving UV/normal/color/linear-color/tangent/custom-attribute seams, open borders (or locking every open-border vertex in place when `LockBorder` is true), winding orientation, interpolated attributes (including `Colors`, `UV2s`, and `LinearColors` interpolated directly in linear floating-point space without 8-bit quantization), regenerated tangents (or interpolated tangents with preserved handedness `W` when UVs are absent), and surviving skin weights. Where only features are left to take, or where a small one costs less than the smooth surface around it, simplification also collapses the corners of hard-edged parts and UV charts, each side keeping its own normal, UV and colors, and drops the thin sides of an open band back to the hard edge that bounds them, so small boxes, rivets and bands reach low ratios too; a separate closed part never goes below 4 triangles. The upload layouts are unchanged: `UploadMesh` still writes positions, normals and UVs only, and `UploadSkinnedMesh` writes positions, normals, UVs, joints and weights only.

`Subdivide(levels)` returns a copy smoothed by 1 to 3 rounds of Loop subdivision, each multiplying the triangle count by 4. It welds positions first, so a flat-shaded mesh whose faces have their own vertices (the `box` primitive) subdivides as one connected surface and rounds off. An edge with exactly two triangles uses Loop's interior rules; any other edge (an open border, an unhealed CSG seam, a non-manifold edge) is a crease that follows the boundary rules, and a vertex where the border turns by more than 45 degrees stays put, so a `plane` keeps its corners and straight outline. UVs, `UV2s`, `Colors` and `LinearColors` are interpolated within each input triangle (with `LinearColors` interpolated directly in linear floating-point space without 8-bit quantization), so UV and color seams stay where they are, normals are smooth across the welded surface, and tangents are regenerated when the input had them. Triangle `i` of the result lies in input triangle `i / 4^levels`, so per-triangle data such as material IDs carries over by that division. The output is deterministic. A result above `MaxSubdivideTriangles` (524288) is refused with an error wrapping `ErrSubdivideTooLarge` before anything is allocated.

`SubdivideSkinned(m, levels)` runs the same Loop subdivision on a `SkinnedMesh` (1 to `MaxSubdivideLevels` rounds, preserving `JointCount`, and producing the geometry, smooth normals, `UVs`, `UV2s`, `Colors`, `LinearColors`, regenerated `Tangents` and parent-triangle ordering that `Mesh.Subdivide` produces for the same mesh) while interpolating joint indices and weights across the welded topological vertices with the same Loop stencils as positions (beta weights on interior vertices, 3/4–1/8–1/8 on smooth creases, fixed at corners and non-manifold junctions, 3/8–3/8–1/8–1/8 on interior edges, and 1/2–1/2 on boundary edges). Coincident vertices split on UV or normal seams share one welded vertex and receive bit-identical `Joints` and `Weights`, so deformed seams stay watertight. At each step duplicate joints are merged, the top four influences are kept in descending weight order (breaking ties by ascending joint index), weights are normalized via `NormalizeSkinWeights`, and zero-weight slots use joint index `0`. The output is deterministic and validates against `ErrInvalidMesh`, `ErrInvalidSkin`, and `ErrSubdivideTooLarge`.

`MeshSurfaceSampler` (aliased from `pkg/mesh3d`, constructed via `NewMeshSurfaceSampler`, `NewMeshSurfaceSamplerWithOptions`, or `NewColoredMeshSurfaceSampler`) precomputes an O(log T) area-weighted cumulative distribution over indexed or non-indexed triangles, optionally modulated by per-vertex `MeshSurfaceSamplerOptions.Weights` or a 1-component `Mesh.Custom` `WeightAttribute` (`area * avgVertexWeight`; zero-weight and degenerate zero-area triangles are excluded). `Sample(rng)`, `SampleWith(uTri, u1, u2)`, and `SampleN(seed, n)` deterministically return `MeshSurfaceSample{Pos, SmoothNormal, FaceNormal, UV, Color, TriangleIndex, Barycentric}` with exact barycentric interpolation of smooth vertex normals (falling back to `FaceNormal` when absent or degenerate), primary `UVs`, and linear RGBA vertex colors (from `LinearColors`, sRGB-decoded `Colors`, or opaque white when absent); `particles.MeshSurface3D` delegates to the same sampler.

`SliceMesh`, `TwistMesh`, `BendMesh`, `TaperMesh`, `DeformAlongCurve`, and `TessellateMesh` transform CPU `Mesh` values into fresh copies without mutating input slices, preserving and interpolating all attributes (`Normals`, `UVs`, `UV2s`, `ExtraUVs`, `Tangents`, `Colors`, `LinearColors`, `ExtraColors`, and `Custom`). `TwistMesh`, `BendMesh`, and `TaperMesh` slice into up to `MaxDeformSlices` (256, default `DefaultDeformSlices` = 16) bands along `DeformAxis` (`DeformAxisX`/`DeformAxisY`/`DeformAxisZ`), apply optional `Limits` and `Bounds`, and transform normals via the inverse-transpose Jacobian cofactor while re-orthogonalizing tangents (`scenemodel`'s YAML `deform` delegates to them). `DeformAlongCurve(m, curve, opts)` maps a mesh along any open or closed `math3d.Curve3D` (`CatmullRom3D`, `CubicBezier3D`, etc.) using arc-length parameterization and Rotation-Minimizing Frames (avoiding Frenet flips at inflection points and closing holonomy twist on closed loops), with configurable `Axis`, `Up`, `Offset`, `Scale`, `FitToCurve`, `Twist`, `Bank`, `OutOfRange` (`CurveOutOfRangeExtend`/`Clamp`/`Wrap`), and `Slices`. `TessellateMesh(m, maxEdgeLength, maxIterations)` (and `TessellateMeshWithOptions` with `MaxTriangles`, defaulting to `DefaultMaxTessellateTriangles`) flatly subdivides edges exceeding `maxEdgeLength` using conformal 1-/2-/3-edge midpoint patterns without Loop corner smoothing, preserving flat planes, sharp corners, and UV/normal seams without T-junction cracks.

## Render pass timing ledger

Replaced by NSGo timestamp-query timing in `GPUTimer`; see [Render stats, GPU timing, and GPU budgets](#render-stats-gpu-timing-and-gpu-budgets).

## Persistent pipeline cache and pre-warming

Call `render3d.AttachPipelineCache(cx, dev)` once after the device is created (or `render3d.AttachPipelineCacheWithOptions(cx, dev, dir, opts)` with `PipelineCacheOptions{MaxDiskBytes, VersionPrefix, PruneObsoleteVersions}` to namespace cache subdirectories per shader/app version and enforce LRU oldest-first disk caps without touching in-flight temporary files; `render3d.PrunePipelineCache(dir, opts)` runs the same bounded pruning on demand). Native targets store compiled artifacts under `cx.CacheDir()/pipelines`; web targets use an in-memory cache because browsers have no app cache directory. The GPU cache is versioned by the shader and pipeline descriptors, so changing either creates a new entry while retaining unrelated entries. Inspect `cache.CacheStats()` when diagnosing first-use shader hitches.

To eliminate first-sighting pipeline compilation stutters when dynamically spawned prefabs, 3D particles, billboards, outlines, or transmissive materials first enter the camera frustum (#4438):

- **Deterministic YAML variant manifest (`*.pipelines.yaml`)**: `render3d.PipelineManifest` (`version: 1`, `KnownFields(true)`, structured `*loaderr.Error` diagnostics via `ParsePipelineManifest`, `LoadPipelineManifest`, `LoadPipelineManifestFS`, `EncodePipelineManifest`, `SavePipelineManifest`) records canonical `PipelineVariant` keys (`Kind`, `Shading`, `VertexAttributes`, `MaterialFeatures`, `Blend`, `Cull`, `FrontFace`, `DepthWrite`, `DepthCompare`, `ReversedZ`, `SampleCount`, `ColorFormat`, `DepthFormat`, `LinearOutput`) with deterministic sorting and deduplication (`Add`, `Merge`, `Sort`).
- **Recording and static derivation**: call `r.RecordPipelineManifest()` / `r.PipelineManifest()` on `scenemodel.Renderer` during automated playtests to capture every compiled pipeline variant, or call `scenemodel.DerivePipelineManifest(scenes, prefabs, materials, opts)` (or `go tool game assets pipelines -in . -out scenes/game.pipelines.yaml`) to derive required variants statically from scenes, prefabs, `.material.yaml` files, and 3D particle emitters. `go tool game check` validates every `*.pipelines.yaml` file in the project.
- **Frame-budgeted pre-warming (`PipelinePrewarmer`)**: construct `pw := r.NewPrewarmer(manifest)` and advance it on a loading screen with `compiled, total, done := pw.Step(8 * time.Millisecond)` (monitoring `Progress()`, `Err()`, and `CacheStats()`). Each `Step` warms variants directly into `Renderer`'s own pipeline caches within the frame budget (always advancing at least one variant per call) so subsequent gameplay frames trigger zero new `PipelineCacheStats.Compilations` and release cleanly on `Renderer.Close()`.

## Instanced meshes and MultiMesh

`InstanceBuffer` stores a growable instance-step vertex buffer. Each 84-byte record contains a column-major model matrix, an RGBA8 color and four custom float values. Fill it with `Write(transforms, colors, custom)`, update only a modified sub-range in place with `UpdateRange(first, transforms, colors, custom)` (writing only `uint64(first)*InstanceStride`), and draw a prefix with `GPUMesh.DrawInstanced(pass, instances, first, count)`. Use `InstancedMeshLayout` at vertex slot 1 beside `MeshVertexLayout` at slot 0. Empty color and custom slices use white and zero defaults, uploads reuse scratch storage in steady state, and buffer growth defers retiring the replaced GPU buffer until `BeginFrame()` or `Close()`.

`MultiMesh` groups a mesh, transforms, optional per-instance colors, custom values, per-instance `Visible` flags (defaulting to visible when omitted or shorter than `Transforms`), and a visible prefix. `Bounds(localBounds)` computes the union world-space AABB across visible finite instances, `CullFrustum(frustum, localBounds, outIndices)` performs zero-allocation per-instance frustum culling, and `WriteMultiMesh` uploads the visible instances into an `InstanceBuffer`. `DefaultInstanceStreamLayout` exposes the same 84-byte layout as an `InstanceStreamLayout`.

### Dynamic multi-geometry batching (`BatchedMesh`) and `scenemodel` automatic batch instancing

When a scene contains many distinct moving, recolored, or toggleable geometries sharing one material and vertex layout (`MeshVertexLayout` + `InstancedMeshLayout`), `NewBatchedMesh` packs heterogeneous geometries into shared growable vertex and index arenas paired with a dynamic `InstanceBuffer` (#4288):

- **Dynamic geometry arenas**: `AddGeometry`, `SetGeometryAt` (updating in place when the replacement fits or relocating cleanly otherwise), and `DeleteGeometry` (reclaiming arena spans via a coalescing free list and invalidating referencing instances) manage indexed and non-indexed meshes in either `gpu.IndexUint16` (with 4-byte-aligned spans and automatic promotion to `gpu.IndexUint32` when a geometry exceeds 65,535 vertices) or `gpu.IndexUint32` arenas without rebuilding unaffected geometries.
- **Per-instance updates & zero-alloc frustum culling**: `AddInstance`, `DeleteInstance`, `SetMatrixAt`, `SetColorAt`, `SetCustomAt`, `SetVisibleAt`, and `Bounds` maintain dynamic per-instance state. `Prepare(frustum)` / `CullFrustum(frustum)` frustum-culls visible active instances using transformed geometry AABBs (skipping hidden, deleted, and non-finite entries), compacts surviving instances grouped by geometry and winding sign (front-CCW before negative-determinant front-CW) with zero steady-state allocations, and emits one `DrawIndexedInstanced` call per visible geometry via `DrawPrepared` / `Draw` (or `DrawPreparedWithPipelines` / `DrawWithPipelines` for back-face-culled mirrored instances). Call `BeginFrame()` once per frame to release buffers retired by arena or instance-buffer growth.
- **Automatic `RenderPlan.Batches` instancing in `scenemodel.Renderer`**: `Renderer.DrawOpaque` automatically submits eligible multi-instance `RenderPlan.Batches` (matching mesh, material textures/uniforms, winding sign, blend/cull/depth state, and non-skinned/non-custom constraints) through a shared `InstanceBuffer` and `GPUMesh.DrawInstanced` across `ShadingLit`, `ShadingUnlit`, `ShadingDepth`, and `ShadingNormal` while preserving per-object `ShadingObjectID`. Inspect `Renderer.OpaqueBatchStats()`, call `Renderer.BeginFrame()` to flush retired growth buffers, or toggle batching with `Renderer.SetDisableBatchInstancing`.

### Custom per-instance vertex attributes (`InstancedAttributeBuffer`, `InstancedBufferGeometry`)

For instanced meshes that need arbitrary typed per-instance attributes beyond the fixed 84-byte `InstanceStride`—or that want to split static attributes (such as `mat4x4` transforms) from per-frame dynamic attributes (such as UV sub-rects, animation phases, or palette IDs)—define one or more `InstanceStreamLayout`s (`PackInstanceStreamLayout`, `Mat4InstanceAttributes`, `CombineVertexLayouts`), allocate an independent `InstancedAttributeBuffer` per stream, and pair them with a `GPUMesh` or `GPUColoredMesh` via `InstancedBufferGeometry`:

- **Dirty-range partial uploads & zero-alloc steady state**: `SetData`, `SetCount`, `UpdateRange`, `SetElement`, and typed setters (`SetFloat32`, `SetVec2`, `SetVec3`, `SetVec4`, `SetUint32`, `SetSint32`, `SetColor`, `SetMat4`, plus `*Slice` bulk writers) track a byte dirty window on the CPU mirror. `Upload(dev)` performs zero GPU writes when clean and writes only the dirty sub-range via `Device.WriteBuffer` when unchanged streams stay untouched.
- **Deferred retirement & same-encoder safety**: growing a buffer or re-uploading after `Bind` in the same command encoder allocates the replacement buffer transactionally inside an owned child `core.Scope` and defers closing the old buffer until `BeginFrame()` or `Close()`, preventing mid-encoder destruction or clobbering of earlier draws. All buffers are tracked in `render3d.Resources()` under owner `"instanced_attr"`.
- **Strict validation**: `Validate` / `CombineVertexLayouts` reject invalid formats, zero/unaligned/oversized (`> 2048`) strides, unaligned or out-of-stride offsets, duplicate `@location` slots across mesh and instance streams, and vertex buffer (`MaxVertexBuffers`) or attribute (`MaxVertexAttributes`) overflows with `ErrInvalidInstanceAttribute`. `InstancedBufferGeometry.Draw` and `CustomMaterial.DrawInstanced` / `DrawInstancedGeometry` also reject mismatched stream counts (unless an explicit `DrawCount` `<= min(stream.Count())` is set without `StrictCount`).

## Advanced PBR feature contract

`render3d.Material.Features` carries optional rim, backlight, anisotropy (`Strength`, `Rotation`, and optional `FlowMap`/`FlowSampler`), detail, height/parallax, distance fade, proximity fade, alpha hash, stencil outline/x-ray, and physical optical extension (`Volume`, `Specular`, `Iridescence`, `Dispersion`) settings. `MaterialFeatures.Validate` rejects invalid ranges, non-finite values and stale GPU handles, while the zero value keeps every feature disabled.

Rim, backlight and anisotropy (scalar `Strength` and tangent-plane `Rotation`; flow maps remain unshaded) are implemented in `MaterialFeaturesWGSL`, `ClusteredFeaturesWGSL` (both storage-buffer and uniform-fallback paths) and the 32-byte `MaterialFeatureUniform`, compiled into separate pipeline variants only for materials that enable them so default materials keep `PBRDrawUniformSize` (208 bytes) and the base shader unchanged. `EvaluatePBR` and `ShadePoint*` implement the matching CPU reference through `PBRMaterial.Rim`, `Backlight`, `Anisotropy` and `Tangent` (with `FallbackTangent` and `AnisotropyTangent` matching the shader's tangent-frame derivation). Sheen and subsurface have their own 48-byte `MaterialLobeUniform` (`SheenFeature`, `SubsurfaceFeature`), shaded by the `_lobes` variants of those functions (`pbr_brdf_features_lobes`, `shade_pbr_features_lobes_layered_spots_ao` and their clustered counterparts), which the unsuffixed functions call with both lobes off, and on the CPU by `PBRMaterial.Sheen` and `Subsurface`, with `PBRMaterial.Curvature` standing in for the surface curvature the shader estimates from screen-space derivatives to widen a solid subsurface's wrap (`0` is flat, `UnknownCurvature` gives the fixed half wrap). Area lights add both lobes from the rectangle's center in the clustered `_lobes` functions, and `ProbeIBLLobesWGSL` (`evaluate_probe_ibl_lobes`, CPU reference `EvaluateProbeIBLLobes`) adds them to probe image-based light, gathering a thin surface's subsurface from behind it.

Physical PBR optical extensions (`VolumeFeature` for `KHR_materials_volume` Beer-Lambert transmittance and screen-space IOR refraction offset, `SpecularFeature` for `KHR_materials_specular` dielectric F0/F90 modulation and energy-conserving diffuse weighting, `IridescenceFeature` for Belcour & Barla 2017 `KHR_materials_iridescence` thin-film interference across 100–400 nm, and `DispersionFeature` for `KHR_materials_dispersion` 3-tap RGB refractive sampling) are packed in the 64-byte `MaterialOpticalUniform` and shaded lazily via opt-in `OpticalMaterialDefaults`, `GPUOpticalMaterial`, `NewOpticalMaterialPipeline`, and `OpticalBRDFWGSL` (keeping standard PBR pipelines unchanged and staying within WebGPU's 16 sampled textures and 16 samplers per stage limit). `BeerLambertAttenuation`, `RefractionUVOffset`, `DispersionIORs`, `DielectricSpecularF0F90`, `EvalIridescence`, `EvaluateOpticalPBR`, and `EvaluateOpticalMaterial` provide matching pure-Go CPU references. In `scenemodel`, transmissive surfaces automatically apply `Material.Volume` (`ThicknessFactor`, `ThicknessTexture`, `AttenuationDistance`, `AttenuationColor`) and screen-space IOR refraction, and `OpticalMaterialFromScene` bridges scene materials to `GPUOpticalMaterial`. The remaining blocks—detail, height/parallax, distance fade, proximity fade, alpha hash and stencil—are still validated contracts only: no shader reads those features yet.

`TintMaskFeature` (`Features.TintMask`) recolours the base color by an RGBA mask and four linear colors before alpha testing and lighting, multiplying it by the product over the regions of `1 + mask × (color − 1)` (`ApplyTintMask`, `apply_tint_mask` in `TintMaskWGSL`), so white colors leave it bit-identical. Unlike the blocks above it is shaded by `GPUMaterial` in every shader built from `MaterialBindingsWGSL`, at `MaterialGroup` bindings 11–13 with the colors in their own `MaterialTintUniformSize` buffer, which `GPUMaterial.Update` rewrites without rebuilding the bind group; `EvaluateMaterial` applies it to `TintMaskSample`, and `GPUExtendedMaterial` ignores it.

## Local fog volumes

`render3d.FogVolume` describes an analytic box (`FogBox`), ellipsoid (`FogEllipsoid`) or cylinder (`FogCylinder`) spanning `[-0.5, 0.5]^3` in local space (so `Transform` scale reads directly in meters) with `Density`, linear `Color` and `Emission`, `HeightFalloff`, `EdgeFade`, and Henyey-Greenstein `Anisotropy` in `[-1, 1]`. `Validate` refuses unknown shapes, negative or non-finite controls, and singular transforms; `Sanitized` canonicalizes invalid inputs; `IntersectRay`, `EvaluateRay`, `EvaluateRayShadowed`, `EvaluateRayWithShadowGrid` and `FogVolumePhaseHG` provide the pure-Go CPU reference.

`render3d.FogVolumePass` draws up to `MaxVolumes` (default `DefaultMaxFogVolumes` = 64, cap `MaxFogVolumes` = 256) volumes as back faces (`gpu.CullFront`) in a color-only pass after opaque geometry, with the opaque scene depth bound as `texture_depth_2d` (compatible with WebGL 2, OpenGL ES 3.0 and `nsgotest.NoGPUCompute` — no compute shaders, storage buffers, or 3D textures). Each fragment analytically intersects the pixel's view ray with the shape, clips the segment at the near plane (for cameras inside a volume) and opaque depth, integrates constant or exponential-height density in closed form with 4-point Gauss-Legendre surface-distance `EdgeFade`, evaluates ambient plus first directional light scattering with Henyey-Greenstein phase and optional directional shadow-map sampling (`ShadowSamples` in `[0, 8]` for light shafts), and blends premultiplied `(Color * light + Emission) * (1 - T)` over the scene using `gpu.BlendPremultipliedAlpha`. Global `render3d.Fog` stays unchanged and local volumes compose on top. Call `Stage` / `Prepare` (which frustum-culls and sorts back-to-front via `Queue`) or `PrepareSlots` (for back-to-front interleaving with transparent draws in a caller's `Queue`), then `Draw`, `DrawRange`, or `Apply`. Steady-state `Stage` makes zero heap allocations, and zero-volume frames take a no-op fast path.

```go
fvPass, _ := render3d.NewFogVolumePass(cx, dev, render3d.FogVolumePassOptions{
	ColorFormat:   gpu.FormatRGBA16Float,
	ShadowSamples: 4, // 0 for fast path; up to 8 for directional light shafts
})
if _, err := fvPass.Prepare(dev, cam, float32(w), float32(h), lights, dirShadow, volumes); err == nil {
	_ = fvPass.Apply(dev, frame, hdr.ColorTexture(), hdr.DepthTexture())
}
```

In version 4 YAML scenes, attach `fogVolume` to any 3D object (sized by `scaleX`/`scaleY`/`scaleZ`):

```yaml
- id: swamp-mist
  x: 0
  y: 1.05
  posZ: -2.6
  scaleX: 11.5
  scaleY: 2.1
  scaleZ: 8.5
  fogVolume:
    shape: box          # box | ellipsoid | cylinder
    density: 0.36
    color: '#88b4c8'
    emission: '#0a1c26'
    heightFalloff: 0.75
    edgeFade: 0.22
    anisotropy: 0.35
```

`scenemodel.Build` links each `fogVolume` to its `scene3d.Node` in `Built.FogVolumes` (queryable via `Built.ActiveFogVolumes`), and `scenemodel.Renderer` automatically sorts visible volumes back-to-front with transparent geometry through `render3d.Queue` and renders them inside `RecordScene` (or explicitly via `DrawFogVolumes` / `RecordFogVolumes`), with zero GPU overhead when a scene has no fog volumes.

To render externally authored or baked 3D density fields (such as OpenVDB `.vdb` volumes or raw/compressed voxel grids), set `densityGrid` (with optional `temperatureGrid`, `flameGrid`, and `fire` for `FogVolumeFire` emission) on `fogVolume`:

```yaml
- id: baked-plume
  scaleX: 4
  scaleY: 6
  scaleZ: 4
  fogVolume:
    density: 1.4
    color: '#b8c4d0'
    densityGrid:
      path: volumes/campfire.vdb   # or raw_f32 / raw_u16 / raw_u8 (+ gzip/zlib) with resolution: [X, Y, Z]
      grid: density                # optional for .vdb; defaults to "density" or first scalar grid
    flameGrid:
      path: volumes/campfire.vdb
      grid: flame
    fire:
      ignition: 0.15
      intensity: 2.2
```

`densityGrid` maps the 3D grid onto the object's local `[-0.5, 0.5]^3` box (`shape` must be omitted or `box`). For `.vdb` files, `temperatureGrid` and `flameGrid` are densified over `densityGrid`'s active bounds so fire aligns voxel-for-voxel with density; when both are present, their per-voxel maximum drives `FogVolumeFire`. `scenemodel.Build` loads the grid(s) through `BytesResolver` into `FogVolume.DensityGrid` (failing on missing or malformed grids), and `scenemodel.Renderer` uploads each grid once to a `gpu.Dim3D` `FormatRGBA16Float` texture and draws it through `FogVolumePass`'s density-texture path (requiring `Device.SupportsTexture3D()`). `refs` and `assetcheck` track and validate all referenced grid files.

| Before (global fog only) | After (local box, ellipsoid and cylinder fog volumes) |
| --- | --- |
| ![Courtyard before local fog volumes](../../screenshots/fog-volumes/before.png) | ![Courtyard with local fog volumes](../../screenshots/fog-volumes/after.png) |

## Smoke and fire domains

`pkg/fluid3d` simulates 3D gas (smoke and fire) domains in pure Go on a fixed-resolution MAC staggered grid using Stam's stable-fluids method: volumetric sphere, box or caller-supplied cell-mask flow sources that add density at a rate or hold their cells at a set density and temperature regardless of step size, density and heat buoyancy, vorticity confinement, semi-Lagrangian advection of velocity, density and temperature, fixed-iteration red-black Gauss-Seidel pressure projection (24 iterations), implicit density dissipation and temperature cooling, and closed or open domain walls.

- **Determinism & parallel CPU (`Domain.Workers`)**: every multiply-add product uses explicit `float32(...)` rounding barriers so `arm64`, `amd64`, and `wasm` produce bit-identical density, temperature and velocity grids with no FMA drift; Z-slab parallelism has zero cross-worker floating-point reductions so `Config.Workers` / `Domain.Workers` (0 = auto, 1 = single-threaded, >1 = explicit parallel Z-slabs) and any `GOMAXPROCS` yield identical hashes; and source curl perturbation hashes `(seed, substep, source, i, j, k)` with SplitMix64. In unit tests, a closed domain with zero dissipation and no sources conserves total density within 5% over 24 steps, and projected velocity divergence stays below `0.15 s⁻¹`.
- **Opt-in GPU compute (`game/pkg/fluid3d/gpufluid`)**: `gpufluid.NewGPUDomain` runs advection, volumetric source injection (up to 16 `SourceSphere`, `SourceBox` and `SourceMask` sources per step, with the CPU's seeded per-cell jitter when vorticity is on), buoyancy, vorticity confinement, red-black Gauss-Seidel pressure projection, scalar decay/combustion, and directional Beer-Lambert transmittance (up to `min(max(NX, NY, NZ), 64)` march steps) in WGSL compute passes on the same staggered MAC grid and discrete equations as `fluid3d.Domain` (after 30 steps, within 3e-6 of the CPU peak per voxel on Apple and AMD GPUs and identical on the software renderer), packing `FormatRGBA16Float` voxels and updating a `gpu.Dim3D` `Texture()` via `CopyBufferToTexture` with zero per-frame CPU readbacks. When `dev == nil` or compute shaders / 3D textures are unavailable, it falls back seamlessly to CPU `fluid3d.Domain`; `Reset(enc)` clears both simulation state and `Texture()`, and `Close()` is idempotent. Between steps, `ReadGrids` copies the cell-centered density, temperature, fuel, flame and velocity grids back (about 28 bytes per cell, waiting for the queued steps) and `WriteGrid(enc, field, data)` replaces one of them, for caches, statistics, baked emitter fields or custom forces. `ReadGridFields` reads only the grids it names (4 bytes per cell each), `AddGrid` and `WriteGridMax` stamp density, temperature, fuel or flame without a readback, and `ReadFaceVelocities` and `WriteFaceVelocity` move the staggered velocities unaveraged, so a round trip is bit-identical. `fluid3d.Source.NoJitter` turns the seeded jitter off for one source on both solvers. Keeping GPU compute in `gpufluid` preserves `pkg/fluid3d` (and CPU geometry packages importing it such as `pkg/mesh3d`) free of `nsgo/gpu`.
- **Obstacles & two-way coupling**: `Config.Obstacles` voxelizes static solids (`ObstacleBox`, `ObstacleSphere`, `ObstacleCapsule`, `ObstacleFunc`, `NewObstacleMesh`), and `Domain.SetDynamicObstacles` updates moving solids per step (`MovingObstacle` / `RigidObstacle` transferring `v + omega x r` onto MAC solid faces). Solid interiors hold zero density, temperature, fuel, and flame while scalar advection clips rays and masks solid corners to prevent leakage across walls. `physics3d.FluidBodyCoupler` (`SyncSmoke` / `ApplySmokeForces` / `StepSmoke`, or `scenemodel.SmokeDomain.CouplePhysics`) couples rigid bodies as moving obstacles and applies aerodynamic drag from gas flow.
- **Combustion**: a `Config.ReactionSpeed` above zero gives the domain fuel and flame grids (`Domain.Fuel`, `Domain.Flame`), fed by `Source.Fuel`. Fuel advects with the smoke and burns at `ReactionSpeed` per second wherever the temperature is at or above `Ignition`, each burnt unit adding `FlameSmoke` density and `FlameHeat` temperature, so the heat drives buoyancy and keeps the burning front lit. The flame is the fraction of the maximum burn each cell reached in the last substep, so it covers only the burning front and goes out with the fuel, leaving smoke behind. Fuel that cools below `Ignition` stays unburnt. Domains with `ReactionSpeed` zero allocate neither grid and step bit-identically to before.
- **Rendering**: `render3d.FogVolume.DensityVolume` (`*render3d.FogVolumeDensity`) switches a volume in `FogVolumePass` from closed-form analytic integration to a lazily compiled 48-step (`FogVolumeDensitySteps`) trilinear ray-march variant sampling a `gpu.Dim3D` `FormatRGBA16Float` volume texture (`R` = density, `G` = temperature, `B` = CPU-precomputed O(N) causal directional light transmittance for self-shadowing, `A` = 1). The shader reuses the analytic pass's scene depth clipping, Henyey-Greenstein phase and directional shadow-map sampling, and adds temperature-driven fire emission from a 2–8 stop linear RGB ramp above `ignition`. Pure-Go `FogVolume.EvaluateRay` mirrors the GPU ray marcher. Scenes with no smoke domains allocate no 3D textures and never compile the density ray-march pipeline; the analytic path and its WGSL remain unchanged.
- **Scene format & seeking**: version 4 scenes attach `smokeDomain` to any 3D object (sized by `scaleX`/`scaleY`/`scaleZ`), referencing other scene objects, in any document order, as flow sources so cutscene `actor` tracks can move emitters between steps. `fire.reactionSpeed`, `flameSmoke` and `flameHeat` with a source's `fuel` turn on combustion, a source with `mode: replace` holds its cells at `density` and `temperature`, and `pressureIterations` sets the pressure solve. `scenemodel.Build` populates `Built.SmokeDomains`; `SmokeDomain.SeekTime(t)` and `Built.SeekTime(t)` advance at the domain's fixed `stepRate`, checkpointing every 12 steps so seeking backwards restores the nearest checkpoint (or step 0) and produces grids byte-identical to playing straight to `t`. Hidden or disabled domains do not step. `scenemodel.Renderer` uploads a domain's 3D texture only when the domain stepped or the directional light direction changed since the last frame, and `NewRenderer` returns a clear error when a scene has a smoke domain on a device where `Device.SupportsTexture3D()` is false. `scenemodel.RenderImage` accepts `RenderImageOptions.Time` to seek domains before rendering.
- **Limits & CPU budget**: `resolution` (longest-axis cells) is in `[4, 128]` (default `32`), total cells `NX * NY * NZ` are capped at `1,048,576` (`2^20`), `stepRate` is in `(0, 240]` Hz (default `24`), `substeps` is in `[1, 16]` (default `1`), `emissionRamp` holds `2..8` CSS colors, and seeks are capped at `100,000` steps. On a `64^3` (262,144-cell) domain, `BenchmarkDomainStep64` measures ~89.7 ms per step (12-core/24-thread Ryzen 9 3900X).

```yaml
- id: fire-source
  y: 0.15
  scaleX: 0.5
  scaleY: 0.3
  scaleZ: 0.5
- id: plume
  y: 1.5
  scaleX: 2
  scaleY: 3
  scaleZ: 2
  smokeDomain:
    resolution: 64          # 4..128 (longest axis; total cells <= 1,048,576)
    stepRate: 24            # fixed Hz, (0, 240]
    substeps: 1             # 1..16
    seed: 7
    boundary: open          # open | closed
    buoyancy: 1.0
    heatBuoyancy: 2.0
    vorticity: 0.3
    dissipation: 0.2
    cooling: 1.5
    pressureIterations: 24  # 1..128
    density: 4
    color: '#9a9a9a'
    anisotropy: 0.0         # [-1, 1]
    fire:
      ignition: 0.6
      emissionRamp: ['#000000', '#ff5a10', '#ffd27a']
    sources:
      - object: fire-source
        shape: sphere       # sphere | box
        mode: add           # add (rate per second) | replace (holds density)
        rate: 2
        temperature: 1
        velocity: [0, 0.5, 0]
```

| Before (ground and light only) | After (simulated campfire smoke and fire domain at 2.0 s) |
| --- | --- |
| ![Campfire scene before smokeDomain](../../screenshots/smoke-domains/before.png) | ![Campfire scene with simulated smoke and fire at 2.0 s](../../screenshots/smoke-domains/after.png) |

## Liquid domains

`fluid3d.LiquidDomain` simulates liquid for pours, splashes, rivers, waterfalls and filling containers with the FLIP method: particles carry the liquid and its velocity, and each step transfers them to a MAC grid that adds gravity, optional continuum surface tension (`SurfaceTension`), optional vorticity confinement (`Vorticity`), and implicit uniform or spatially varying viscosity (`Viscosity` / `ViscosityField`), solves pressure with a free surface (zero pressure in air and on open walls, no-penetration flow on solid walls and moving obstacles) by MIC(0)-preconditioned conjugate gradients, and returns the grid's change to the particles, blended with the grid velocity by `PICBlend`. The pressure solve also expands cells packed denser than they were seeded and contracts sparse cells away from the surface, so the liquid keeps its volume. Coordinates are domain-local meters with the domain spanning `[-Size/2, Size/2]`.

- **Obstacles & moving solids**: `LiquidConfig.Obstacles` takes static signed distances (`ObstacleBox`, `ObstacleSphere`, `ObstacleCapsule`, `ObstacleFunc`) or closed triangle meshes (`NewObstacleMesh`), sampled once on the grid nodes. `LiquidDomain.SetDynamicObstacles` updates moving solids per step, transferring `MovingObstacle.VelocityAt` (`RigidObstacle`: `v + omega x r`) onto solid MAC faces and pushing penetrated liquid particles out along the SDF gradient with the obstacle's normal velocity.
- **Two-way rigid-body coupling (`physics3d.FluidBodyCoupler`)**: `physics3d.NewFluidBodyCoupler` rasterizes dynamic, kinematic, and static `physics3d.Body` shapes (`Sphere`, `Box`/OBB, `Capsule`, `Cylinder`, `ConvexHull`, `Compound`) as moving `fluid3d` obstacles and integrates displaced liquid volume, Archimedes buoyancy, linear/angular hydrodynamic drag, and current push back onto dynamic rigid bodies (`SyncLiquid`, `ApplyLiquidForces`, `StepLiquid`), deterministically and with automatic sleeping-body wake-up.
- **Open boundaries & sources**: `LiquidConfig.Boundaries` configures each of the six outer walls (`FaceMinX..FaceMaxZ`) independently as `BoundaryClosed` (default) or `BoundaryOpen` (zero-Dirichlet atmospheric pressure, draining exiting liquid and whitewater particles cleanly). `Fill` seeds `ParticlesPerAxis`³ jittered particles per cell inside a sphere or box; passed to `Step`, the same `LiquidSource` is an inflow that tops its cells up and drives the liquid there at its velocity until `MaxParticles` is reached.
- **Secondary whitewater**: enabling `LiquidConfig.Whitewater` (`WhitewaterConfig`) deterministically emits bounded `WhitewaterParticle` foam, spray, and bubbles in high-speed cresting or high-vorticity regions (`Whitewater()` / `WhitewaterCount()`), advecting spray ballistically under gravity, foam along the free surface with `FoamDrag`, and bubbles upward with `BubbleBuoyancy`, expiring particles by `Lifetime` and including them in `Snapshot` / `Restore` / `Hash`.
- **Declarative scene format (`liquidDomain`)**: version 4 scenes attach `liquidDomain` (`sceneformat.LiquidDomainDoc`) to 3D objects; `scenemodel.BuildLiquidDomains` constructs runtime `*scenemodel.LiquidDomain` instances supporting `fill`/`inflow` source nodes, scene obstacle nodes, checkpointed `SeekTime`, and `CouplePhysics(world)`.
- **Surface**: `SurfaceSDF` writes a signed distance at the cell centers from the particles (Zhu and Bridson's averaged-particle surface), for drawing or baking a mesh, and `SurfaceVolume` measures the volume it encloses. In unit tests, a dam break in a closed box keeps every particle, and its surface volume stays within 5% of the start over 2 seconds. Pass a `*fluid3d.LiquidDomain` to `mesh3d.MarchingCubes.ExtractLiquidSurface` (or `ExtractLiquidSurfaceInto`) to turn `SurfaceSDF` into a closed, watertight `mesh3d.Mesh` enclosing the particles.
- **Determinism & parallel CPU (`LiquidDomain.Workers`)**: setting `LiquidConfig.Workers` or `LiquidDomain.Workers` above 1 accelerates particle-to-grid transfer with a deterministic 3-color Z-slice bucketed scatter (preserving canonical ascending particle addition order with zero atomic floats), parallelizes extrapolation, gravity, viscosity, PCG matrix-vector products, fixed-tile inner products, gradient projection, grid-to-particle transfer, RK2 advection, and `SurfaceSDF`, producing bit-identical particles, `Hash`, and `SurfaceSDF` across `Workers=1` and `Workers>1` regardless of `GOMAXPROCS`. `Snapshot` and `Restore` checkpoint the particles for seeking. Each substep splits further when a particle would cross more than one cell, up to 8 times.
- **Opt-in GPU compute (`game/pkg/fluid3d/gpufluid`)**: `gpufluid.NewGPULiquidDomain` runs WGSL compute FLIP/PIC particle-to-grid transfer (fixed-point clamped to `[-64, 64]` m/s per axis), gravity, two-layer free-surface velocity extrapolation, Jacobi pressure projection, RK2 particle advection with obstacle SDF push-out, and 3D signed-distance packing directly into a `gpu.Dim3D` `FormatRGBA16Float` `Texture()` (`R` = SDF, `G` = occupancy) via `CopyBufferToTexture` with zero per-frame CPU readbacks. Seed particles with `Fill`; per-step `LiquidSource` inflows return `gpu.ErrUnsupported` on the GPU path, and implicit viscosity / adaptive CFL splitting run on CPU `fluid3d.LiquidDomain` only. It falls back seamlessly to CPU `fluid3d.LiquidDomain` when compute shaders or 3D textures are unavailable; `Reset(enc)` clears both particles and `Texture()`, and `Close()` is idempotent.

### Marching Cubes isosurface extraction (`mesh3d.MarchingCubes`, `mesh3d.MetaballField`)

`mesh3d.MarchingCubes` extracts watertight, counter-clockwise `mesh3d.Mesh` surfaces from arbitrary 3D scalar fields (`i + nx*(j + ny*k)` layout over a `math3d.AABB`) using unambiguous Montani-Scateni-Scopigno (1994) lookup tables with strictly interior cell diagonals and layer-streaming edge deduplication. Reusing a `MarchingCubes` instance and destination `mesh3d.Mesh` via `ExtractInto` or `ExtractLiquidSurfaceInto` runs with zero steady-state heap allocations:

```go
var (
	field  mesh3d.MetaballField
	mc     mesh3d.MarchingCubes
	isoBuf mesh3d.Mesh
	vals   []float32
)
bounds := math3d.AABB{Min: math3d.Vec3{X: -1.5, Y: -1.5, Z: -1.5}, Max: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}}

field.Reset()
field.AddBall(math3d.Vec3{X: -0.35}, 0.4, 1)
field.AddBall(math3d.Vec3{X: 0.35}, 0.4, 1)
vals, err = field.Evaluate(24, 24, 24, bounds, vals)
err = mc.ExtractInto(&isoBuf, 24, 24, 24, vals, bounds, mesh3d.MarchingCubesOptions{
	IsoLevel:      1,
	InsideGreater: true,
	GenerateUVs:   true,
})
```

- **Sign conventions & shading**: default `InsideGreater: false` treats values `< IsoLevel` as inside (SDF convention, matching `|p| - r` and `fluid3d.LiquidDomain.SurfaceSDF`); `InsideGreater: true` treats values `> IsoLevel` as inside (metaball density convention). Smooth central-difference gradient normals (with one-sided boundary differences and area-weighted face fallback on zero gradients) are emitted on indexed vertices by default; set `FlatNormals: true` for non-indexed flat-shaded faces, `GenerateUVs: true` for triplanar `[0, 1]` UVs, and `Colors` (`[]math3d.Vec4`) for interpolated `Mesh.LinearColors`.
- **Metaball & implicit field builder**: `mesh3d.MetaballField` provides `Reset`, `AddBall`, `AddCapsule`, `AddBox`, `AddPlane` / `AddPlaneX` / `AddPlaneY` / `AddPlaneZ`, `Evaluate`, and `EvaluateWithColors` with negative-strength carving and zero steady-state allocations.
- **Liquid surface meshing**: `MarchingCubes.ExtractLiquidSurface` and `ExtractLiquidSurfaceInto` sample `fluid3d.LiquidDomain.SurfaceSDF`, pad the six outer faces by one exterior layer so liquid pressing against domain walls closes cleanly at `[-Size/2, Size/2]`, and output a closed watertight `mesh3d.Mesh`.

## Scene light shadow and projector settings

Scene lights can carry `shadow.bias`, `normalBias`, `opacity` (in `[0, 1]`), `softness`, `cascades` (in `[0, 4]`) and `maxDistance`, plus `fade.begin`, `fade.length`, `fade.shadow` and a `projector` cookie texture on spot and point lights, given as a slash-separated path from the project root. Point and spot light intensity uses a smoothstep fade from `begin` over `length` world units from the active camera. A zero `length` cuts off at `begin`, and `shadow` controls when the shadow fades, defaulting to `begin` and never outliving the light. Directional lights reject `fade`. The parser rejects projectors on directional and area lights. Parsing refuses a value that is negative, not finite or out of range, and names the field at fault. `scenemodel.Renderer` reads `bias`, `normalBias`, `opacity`, `softness` (as the PCF tap spacing), `cascades` (through `CascadedShadowMap`), `maxDistance`, `fade` and `projector` ([Scene model](scenemodel.md#shadow-settings)).

`SpotLight.Projector` (and `ClusterLight.Projector` for clustered spot lights) attaches a 2D sRGB `*GPUTexture` cookie that is linear-sampled and clamped to edge, with optional `SpotLight.Up` / `ClusterLight.Up` orienting the cookie around `Direction` (right is `Direction × Up`, top follows `Up` projected perpendicular to `Direction`; zero, non-finite, or collinear `Up` falls back to `(0, 1, 0)` or `(0, 0, 1)` when `|unitDir.Y| > 0.99`, matching `SpotShadowViewProj`, while cone attenuation and shadow maps ignore `Up`). `PointLight.Projector` (and `ClusterLight.Projector` on `ClusterLightPoint`) attaches a cubemap cookie in a single-image `6x1` or `1x6` strip (`+X, -X, +Y, -Y, +Z, -Z`), `4x3` horizontal cross, or `3x4` vertical cross layout (or uploaded via `UploadPointCookieCubemap`, `UploadPointCookieFaces`, or `UploadPointCookieIES` for ANSI/IESNA LM-63 `.ies` photometric profiles; `scenemodel.Build` also accepts `.ies` paths directly on point lights), oriented in world space by `PointLight.Rotation` / `ClusterLight.Rotation` (zero defaults to identity). Upload projector textures with `TextureUpload.Projector` set, which keeps a CPU copy of the base level for atlas packing and the CPU reference; light validation refuses a projector uploaded without it (or with non-cubemap dimensions on a point light), and other textures keep no such copy. `GPULightBuffer` and `ClusteredLightSystem` pack up to `MaxSpotLights` (8) distinct spot cookies into a shared 4×2 sRGB atlas texture (`DefaultCookieTileSize` 256, configurable via `LightBufferOptions.CookieTileSize` and `ClusterConfig.CookieTileSize` as a power of two in `[MinCookieTileSize, MaxCookieTileSize]`) and lazily extend the same atlas with up to `MaxPointCookieSlots` (8) 6×1 cubemap cookie rows when point projectors are active, caching packed tiles across frames so repeated updates do not re-upload unchanged textures. Exceeding either distinct-cookie cap returns an error wrapping `ErrInvalidLight`. In WGSL (`LightWGSL` and clustered helpers), `sample_spot_cookie` projects `world_pos` with `SpotCookieViewProj` (square FOV of `2 * OuterConeAngle`, oriented by `Up`), and `sample_point_cookie` rotates `normalize(world_pos - light_pos)` by the point light's inverse world rotation into canonical cubemap face UV coordinates, mapping `[0, 1]` UV into each tile's half-texel-inset atlas rect so bilinear filtering never bleeds across face seams and multiplying linear radiance by the sampled RGB (leaving unprojected lights bit-for-bit unchanged). `EvaluateSpotCookie`, `EvaluatePointCookie`, `ShadePoint` and `ShadeClusteredPoint` provide the matching CPU reference.

## Scene post-processing settings

Environment documents can set `glow`, `ssao` (`radius`, `intensity` in `[0, 4]`, `samples` `0` or in `[4, 16]`) and `antialiasing` (`none`, `fxaa`, `msaa2x`, `msaa4x`), and camera documents `dof.focusDistance`, `focusRange`, `maxBlur`, `fStop` and `focusObject`. Parsing refuses negative, non-finite and out-of-range values and unknown antialiasing modes with field-path errors. `scenemodel.Build` resolves `glow` into `Environment.Bloom` and `Environment.HasBloom` (omitted `intensity`, `threshold`, `softKnee` and zero `radius` take `DefaultBloomConfig`'s values, explicit `0` on `intensity`, `threshold` and `softKnee` is preserved, and `Environment.ForQuality` disables bloom on presets where `quality.Preset.AllowBloom()` is false, such as `quality.Low`). When `Environment.HasBloom` is set (and `RendererOptions.LinearOutput` is false), `scenemodel.Renderer.RecordScene`, `scenemodel.PostTarget` and `scenemodel.RenderImage` draw the scene into an HDR target, run `BloomPass` on the resolved HDR color, and tone-map once through `ToneMapPass` (supporting MSAA and local fog volumes; scenes without `glow` keep the single-pass path unchanged). A material file's `emissive` color is at most 1.0 per channel, so a plain `emissive` surface needs `threshold <= 1`; HDR emission above 1.0 comes from `emissiveMap.strength > 1` or glTF `KHR_materials_emissive_strength` ([Scene model](scenemodel.md#glow-and-bloom)). `scenemodel.Build` resolves `environment.ssao` into `Built.Environment.SSAO` / `HasSSAO` (starting from `DefaultSSAOConfig`, disabled by `Environment.ForQuality` when `preset.Effects` is false), and `scenemodel.Renderer.RecordDepthPrepass` renders an opaque depth prepass (honoring alpha-mask cutouts, alpha-hash dithering, face culling and depth-write state) and runs `SSAOPass.ComputeAO` so lit fragments darken only ambient light and probe/sky IBL (called automatically by `scenemodel.RenderImage`; custom render loops opt in by calling `RecordDepthPrepass`, [Scene model](scenemodel.md#screen-space-ambient-occlusion-ssao)). `scenemodel.RenderImage` applies the selected camera's depth of field when its `dof.maxBlur` or `dof.fStop` is above 0: it stores the scene's depth as `FormatDepth32Float` and runs `DepthOfFieldPass` single-sampled, before bloom and the tone map on its HDR path. `maxBlur` is an output-pixel radius, omitted `focusDistance` and `focusRange` use `DefaultDepthOfFieldConfig`'s 5 and 2, and depth of field with MSAA is refused. `scenemodel.Camera.DepthOfField` and `Built.ActiveDepthOfField` resolve the config for a caller that records its own passes ([Scene model](scenemodel.md#depth-of-field)). `scenemodel` resolves `antialiasing` into `Built.Environment.Antialiasing`, and the caller creates the matching target and passes its sample count as `RendererOptions.SampleCount` ([Scene model](scenemodel.md)).

## Color grading, LUTs, auto exposure and SSR

`ToneMapPass` and `ApplyToneMap` apply optional `ColorAdjust` grading: linear-space CAT02 LMS white balance (`Temperature` and `Tint` in `[-1, 1]`, `WhiteBalanceLMSCoeffs`, `ColorAdjust.ApplyLinear`) before tone mapping, and post-tone-map `Brightness`, `Contrast`, 3-way `Lift` (`[-1, 1]`), `Gamma` (`[-1, 1]`), `Gain` (`[-1, 4]`), `HueShift` (degrees in `[-180, 180]`), `Saturation`, `LUT`, and `LUTStrength` (`ColorAdjust.Apply`) after the tone-mapping operator. Leaving `ColorAdjust` at its zero value is an exact identity no-op (`Temperature`, `Tint`, `Lift`, `Gamma`, `Gain`, and `HueShift` are all zero-neutral); set `Enabled: true` (or start from `DefaultColorAdjust()`) when passing explicit zero values such as `Saturation: 0` for grayscale. Because NSGo does not expose 3D textures yet (nsgo-dev/nsgo#2655), LUTs are uploaded as horizontal 2D strips (`N` slices of `N×N`, total width `N×N` and height `N`, uploaded as linear `FormatRGBA8Unorm` with no mipmaps via `UploadLUTImage` or `UploadCubeLUT`) and sampled with manual trilinear slice interpolation in `ToneMapWGSL`. `ParseCubeLUT` / `LoadCubeLUT` read Adobe `.cube` text 3D LUTs (`LUT_3D_SIZE` in `[2, 65]`, `DOMAIN_MIN`, `DOMAIN_MAX`, `TITLE`, `#` comments), and `Parse3DLLUT` / `Load3DLLUT` / `Load3DLLUTFS` read Autodesk/Lustre `.3dl` text 3D LUTs (`17^3`, `33^3`, `65^3`, and general `N^3`, supporting `#` comments, optional `3DMESH` / `Mesh <inPower> <outBits>` headers, optional 1D input shaper lines, 10/12/16-bit integer scaling, and blue-fastest to red-fastest axis transposition into `*CubeLUT`); both convert to a 2D strip via `CubeLUT.StripImage`, which resamples cubes larger than `MaxLUTStripSize` (64) down to 64 points so the strip stays within a 4096-texel texture width on WebGL 2 and OpenGL ES 3.0; strip images taller than 64 are refused (`IdentityLUT(size)` leaves rendered output unchanged within `1/255`).

`AutoExposurePass` measures scene log-average luminance using a fragment-only `64×64 -> 1×1` power-of-two mip chain (no compute shaders or WGSL `log2`/`exp2` builtins, so it runs identically on WebGL 2, OpenGL ES 3.0, and `nsgotest.NoGPUCompute`) and adapts exposure over time (`MinEV`, `MaxEV`, `Speed`, `Scale`) in a GPU-resident `1×1` ping-pong `FormatRGBA8Unorm` target (`AutoExposurePass.Apply`). Passing the pass in `ToneMapOptions.AutoExposure` applies the adapted exposure directly on the GPU with zero steady-state heap allocations and no CPU readback stall; `ReadState` / `ReadStateAsync` decode the `1×1` state when a HUD or test needs the numeric EV, and `Reset` / `ResetToEV` jump or seed adaptation on scene cuts.

`SSRPass` (also integrated as stage 2 of `PostStack3D`, between `SSAO` and `DepthOfField`, with `GPUTimer` label `"post.ssr"`) runs a fragment-only view-space ray march with strided primary steps and binary-search refinement against the scene depth buffer (`MaxSteps`, `BinarySteps`, `Stride`, `MaxDistance`, `DepthTolerance`, `FadeIn`, `FadeOut`, `RoughnessCutoff`, `Intensity`, `HalfRes`, `RoughnessBlur`). It reconstructs view-space normals from depth by default or reads an optional view-space normal+roughness target (`ApplyWithNormals` / `PostStack3D.SetSSRNormalTexture`), skipping surfaces at or above `RoughnessCutoff` and falling back cleanly to the scene color and reflection probes on ray misses or screen edges. Setting `HalfRes: true` evaluates ray marching into a half-resolution premultiplied reflection target and bilinearly composites over the full-resolution scene at 1/4 ray-march cost, and setting `RoughnessBlur > 0` enables a 6-tap screen-space anisotropic GGX glossy lobe scaled by hit distance and surface roughness.

### Composable post-processing pipeline (`PostComposer`, `PostPass`, `ShaderPass`, `LensPass`)

`PostComposer` provides an extensible, ordered 3D post-processing pipeline over the `PostPass` interface (`Name`, `Enabled`, `SetEnabled`, `RequiredInputs`, `Resize`, `Execute`, `Close`) with lazy HDR (`FormatRGBA16Float`) and LDR (`FormatRGBA8Unorm`) ping-pong targets, lazy previous-frame history (`PostInputPrevColor`, allocated and copied only when an enabled pass requests it), per-pass `GPUTimer` and `FrameCapture` hooks, dynamic pass mutation (`AddPass`, `InsertPass`, `RemovePass`, `RemovePassByName`, `MovePass`, `Clear`), and built-in adapters (`SSAOPostPass`, `SSRPostPass`, `DepthOfFieldPostPass`, `BloomPostPass`, `AnimeComposerPass`, `AutoExposurePostPass`, `ToneMapPostPass`, `FXAAPostPass`):

- **Custom WGSL fullscreen passes (`ShaderPass`)**: accepts either a concise `FragmentBody` wrapped with `PostShaderHeaderWGSL` (Group 0 built-in `post_frame` camera/screen/timing uniforms plus `src_color`, `depth_tex`, `normal_tex`, `velocity_tex`, and `prev_color`; Group 1 custom `params` uniform block and optional `ExtraTextures`) or a complete WGSL `Source`. Dynamic-offset uniform ring buffers (`SetUniforms`, `SetUniformFloat4`, `WriteUniforms`, `SetShaderPassParams[T]`, reset in `BeginFrame`) isolate multiple draws within one encoder and avoid steady-state allocations, and pipelines are cached per target format so a `ShaderPass` can be placed or moved before or after `ToneMapPostPass`.
- **Native GPU lens effects (`LensPass`, `LensConfig`)**: fuses Brown-Conrady radial barrel/pincushion distortion, radial chromatic aberration, smooth vignette, and deterministic integer-safe film grain into a single portable WGSL pass matching `pkg/postfx` reference output (handling hardware sRGB targets without double gamma). `scenemodel.PostTarget` and `scenemodel.ImageRenderer` route Bloom, AutoExposure, ToneMap, Depth of Field, and `Environment.Lens` through `PostComposer` (`PostTarget.Composer`, `PostTarget.Execute`, `PostTarget.HasLens`, `ImageRenderer.SetLensFrame`) without per-frame pass recreation.

Environment documents (`version: 4`) declare `adjustments` (`brightness`, `contrast`, `saturation`, `temperature`, `tint`, `lift`, `gamma`, `gain`, `hueShift`, `lut`, `lutStrength`), `autoExposure` (`enabled`, `minEV`, `maxEV`, `speed`, `scale`), and `ssr` (`enabled`, `maxSteps`, `fadeIn`, `fadeOut`, `depthTolerance`, `roughnessCutoff`). `scenemodel.Build` resolves them onto `Environment` (loading `.cube`, `.3dl`, and strip-image LUTs through `LUTResolver` / `Assets`), `refs` tracks and rewrites `environment.adjustments.lut`, `assetcheck` validates referenced `.cube`, `.3dl`, and strip LUT files, and `Environment.ForQuality(preset)` disables SSR and auto exposure on `quality.Low` (matching `quality.Preset.AllowSSR` and `AllowAutoExposure`). An `autoExposure` block that leaves out both `minEV` and `maxEV` adapts over `[-4, 4]`, and `ssr.maxSteps` must be `0` or in `[4, 128]`. `scenemodel` draws `environment.adjustments` and LUTs through `scenemodel.PostTarget`, and draws `environment.ssr` through `scenemodel.Renderer.RecordPost` (used automatically by `scenemodel.RenderImage` and the editor 3D viewport) with a depth-tested view-space normal+roughness pass over opaque surfaces; SSR requires a single-sampled renderer (`SampleCount` / `MSAA` of 1) and runs on display-encoded color on the default direct path or in linear HDR before tone mapping when paired with `LinearOutput` and `PostTarget` ([Scene model](scenemodel.md#screen-space-reflections)). `scenemodel.PostTarget` applies `environment.autoExposure` before the tone map, with `RenderImage` converging each frame and a `Renderer` adapting over `AdvanceAutoExposure` time ([Scene model](scenemodel.md#auto-exposure)).

| Before (fixed ACES tone mapping, no SSR or grading) | After (SSR on a glossy floor, auto exposure and `.cube` LUT grading) |
| --- | --- |
| ![Glossy floor scene with fixed ACES tone mapping](../../screenshots/render3d-grading-ssr/before.png) | ![The same scene with screen-space reflections, auto exposure and LUT color grading](../../screenshots/render3d-grading-ssr/after.png) |

| Before (full-res 1-tap mirror SSR, `HalfRes: false`, `RoughnessBlur: 0`) | After (half-res premultiplied SSR + anisotropic GGX glossy lobe, `HalfRes: true`, `RoughnessBlur: 0.95`) |
| --- | --- |
| ![Wet pavement scene with sharp single-tap mirror SSR](../../screenshots/render3d-ssr-halfres-aniso/before.png) | ![The same wet pavement scene with half-resolution premultiplied SSR and anisotropic GGX roughness blur](../../screenshots/render3d-ssr-halfres-aniso/after.png) |

## Procedural and physical skies

Sky documents accept `procedural` and `physical` kinds besides `color`, `gradient` and `hdr`, with `top` (a CSS color, defaulting to `"#3d6194"`, refused on other kinds), `horizon` and `ground` (accepted on `gradient` and `procedural`, defaulting to `"#a8b8c7"` and `"#2b2b2e"`), `horizonCurve` (default `0.15`), `rotation`, `update` (`automatic`, `incremental`, `everyFrame`), `radianceSize` (in `[16, 2048]`), `sunDiskScale` and, on `physical` skies only, `atmosphere`. For `hdr`, `radianceSize` controls the visible cubemap face size; when omitted, the renderer derives it from one quarter of the panorama width and clamps it to `[16, 1024]`. `rotation` is three radians in fixed X, Y, Z order, composed as `Rz * Ry * Rx`. `scenemodel` applies it while baking gradient, HDR, procedural and physical cubemaps by sampling the source through the inverse rotation, so the skybox, irradiance and specular prefilter turn together; `lightbake` turns its analytic gradient sky by the same rotation and samples the baked `SkyCubemap` for `hdr`, `procedural` and `physical` skies, so baked lightmaps and probes match. Color skies are direction-invariant. Parsing refuses unknown update modes, out-of-range sizes and negative or non-finite values.

`scenemodel.Build` bakes a `procedural` sky once, after it builds the scene's objects, with `render3d.ProceduralSkyHDRCubemap` (`radianceSize` when set, `128` otherwise). Each texel direction is rotated by the inverse of `rotation`, then blended from `horizon` toward `top` (upper hemisphere) or `ground` (lower hemisphere) with weight `clamp(1 - pow(1 - |d.y|, 1/horizonCurve), 0, 1)`. When `sunDiskScale > 0` and the scene has a visible, enabled directional light, an additive HDR sun disk (linear light color including `temperature`, multiplied by intensity, angular radius `1.5° * sunDiskScale` clamped to `pi` with a smooth outer rim, clipped at the horizon) is baked toward `-SunDir`, opposite the light's world `-Z` at build time; moving the light later does not re-bake the sky. Image-based lighting follows the gradient rules: `iblIntensity` defaults to `0`, and setting a positive `iblIntensity` computes diffuse spherical harmonics and specular prefiltering from the baked cubemap (capped at 128 pixels per face for IBL when `radianceSize > 128`).

`scenemodel.Build` bakes a `physical` sky once, after it builds the scene's objects, with `render3d.PhysicalSkyHDRCubemap`: a deterministic CPU integral of single Rayleigh scattering and Mie scattering (Henyey-Greenstein phase), with optional ozone absorption. By default it is Earth's sky (sea-level Rayleigh coefficients with an 8 km scale height, Mie scattering of 21e-6 per meter with a 1.2 km scale height and g = 0.76, no ozone) seen from 1 m above a 6360 km planet under a 60 km atmosphere. An `atmosphere` block changes any of these, keeping Earth's value for each field it omits: `planetRadius`, `atmosphereHeight` and `observerAltitude` in meters, `rayleighScattering` and `ozoneAbsorption` as linear RGB coefficients per meter, `mieScattering` per meter, `rayleighScaleHeight` and `mieScaleHeight` in meters, and `mieG`. Lengths must be finite and positive, coefficients finite and non-negative, and `mieG` in (-1, 1); the ozone layer peaks at 5/12 of `atmosphereHeight` and thins to nothing a quarter of it above and below. As `observerAltitude` grows the zenith darkens and the planet's horizon dips below the horizontal, with the lit limb of the atmosphere between them; above `atmosphereHeight` the sky is black space over that limb. The sun is the first visible, enabled directional light: it shines from the direction opposite the one the light points in, with the light's color times its intensity; a scene without one gets a white sun of intensity 1, 45 degrees above the horizon toward -Z. The result becomes `Environment.SkyCubemap`, which the renderer draws as the skybox and the lightmap baker samples, and, unless `iblIntensity` is 0, the source of image-based lighting; `iblIntensity` defaults to 1 for physical skies as for `hdr` skies. `radianceSize` sets the cubemap's face size (32 when 0), `rotation` turns the whole sky, sun included, in radians about X, Y and Z in the order of an object's `rotX`, `rotY` and `rotZ`, and `sunDiskScale` draws a limb-darkened sun disk, 0 hiding it and 1 drawing the real 0.53 degree disk. The ground below the horizon has a grey albedo of 0.2, lit by the sun and by the zenith sky above the point below the observer, except where the sun is so far below the ground's own horizon that the atmosphere above it is in the planet's shadow. `top` and `horizonCurve` belong to the procedural sky and the bake ignores them, as it ignores `update`: moving the sun after the build does not re-bake the sky. With single scattering only, the sky is darker than a photograph exposed for sunlit surfaces would show, and it goes black once the sun sets.

| Noon | Sunset |
| --- | --- |
| ![The #3228 repro scene under a physical sky at noon](../../screenshots/render3d-physical-sky/noon.png) | ![The same scene with the sun just above the horizon](../../screenshots/render3d-physical-sky/sunset.png) |

## GPU debug groups, frame capture and live resources

Every `render3d` pass and draw group pushes labeled NSGo GPU debug groups (`PushDebugGroup`/`PopDebugGroup`) so Xcode, RenderDoc and WebGPU captures identify shadow passes, skybox, opaque/transparent geometry, viewports and post-processing stages without runtime overhead in release builds.

Attach a `*render3d.FrameCapture` to `ViewportRenderer.SetFrameCapture`, `PostStack3D.SetFrameCapture`, or `scenemodel.Renderer.SetFrameCapture` (or call `scenemodel.Renderer.CaptureFrame`) to capture a single frame pass by pass and draw by draw:

- `FrameCapture.Arm(FrameCaptureOptions{MaxDraws: k})` records every pass (`CapturedPass`) and draw (`CapturedDraw`: object ID/name, mesh, material, shader, keywords, pipeline key, blend and depth state, instance count, triangles) and stops issuing draws after `k` ("draw up to here") when `k > 0`.
- `FrameCapture.FinishFrame(dev)` reads back reduced-size target PNG thumbnails via `Device.ReadTexture` (converting color, HDR float16 and depth32 targets cleanly) and snapshots `render3d.Resources()`.
- `render3d.Resources()` returns all live GPU textures, buffers, and pipelines (`GPUResourceTexture`, `GPUResourceBuffer`, `GPUResourcePipeline`) sorted deterministically by `Bytes` descending with `Label`, `Kind`, `Bytes`, `Format` and `Owner`. `render3d.ResourceSummary()` returns O(1), zero-allocation `GPUResourceSummary` live counts (`TextureCount`, `BufferCount`, `PipelineCount`) and byte totals matching `ResourceSummaryFromList(Resources())` and `ResourceTotals()`; `Queue.Build` and `Queue.BuildWithOcclusion` populate `RenderStats.TextureCount`, `BufferCount`, `PipelineCount`, and (when no manual override is set) `TextureBytes` and `BufferBytes` from the same live counters.
- Under `-tags release`, `FrameCapture` compiles to zero-cost no-ops (`FrameCaptureEnabled() == false`). See [gamedebug](gamedebug.md) for the Editor Profiler Frame Debug tab and `game_frame_capture` MCP tool.

## Per-object shadow modes, light cull masks, visibility ranges and on-screen tracking

`DrawItem` carries per-object `Shadow` (`ShadowOn`, `ShadowOff`, `ShadowDoubleSided`, `ShadowOnly`), `Layer` (bitmask, zero defaults to `scene3d.LayerDefault`), `ExtraCullMargin`, `SkipOcclusion`, and `Visibility` (`VisibilityRange`):

- **Shadow casting modes**: `Queue.Build` skips `ShadowOnly` items in the main color pass while `Queue.BuildShadowCasters(lightViewProj, shadowMask, items)` and `ShouldCastShadow(item, shadowMask)` include `ShadowOn`, `ShadowDoubleSided`, and `ShadowOnly` casters matching the light's `ShadowMask`. `DirectionalShadowMap`, `SpotShadowMap`, and `PointShadowMap` expose `DrawCasterWithMode(pass, mesh, model, mode)`, which switches to a double-sided (`gpu.CullNone`) shadow pipeline for `ShadowDoubleSided`, skips `ShadowOff`, and draws a caster whose `model` has a negative determinant with clockwise front faces. `DrawCasterWithWinding(pass, mesh, model, mode, mirrored)` on those maps and `SpotShadowAtlas` takes that winding from `mirrored` instead, for a caster whose vertices carry a mirror its `model` does not show, such as a mesh skinned on the CPU with a mirroring joint.
- **Cut-out casters**: `DrawCutoutCaster` on `DirectionalShadowMap`, `CascadedShadowMap`, `SpotShadowMap`, `SpotShadowAtlas` and `PointShadowMap` draws an alpha-masked or alpha-hashed caster whose holes let light through, as the main pass shows them. `ShadowCutout` carries its base color texture and sampler, alpha, cutoff, hash, UV transform (its rotation included) and triplanar mapping; a `*GPUColoredMesh` caster also multiplies by its vertex alpha. Hashing is evaluated per shadow map texel, so the pattern stays fixed to the light and a hashed caster at alpha 0.5 lets about half of the light through. The pipeline that samples the texture is created on a map's first cutout caster; `DrawCaster` keeps the vertex-only pipeline for opaque casters.
- **Light and shadow cull masks**: `DirectionalLight`, `PointLight`, `SpotLight`, and `ClusterLight` carry `LightMask` (and `ShadowMask` on rig lights); zero defaults to `scene3d.LayerAll` for backward compatibility. `LightUniforms`, `ClusterLightGPU`, `PBRDrawUniform`, and `Material` pack masks and draw layers as `u32` bitmasks tested in `LitPBRWGSL`, clustered/shadow/extended material shaders, and the CPU references (`ShadePointLayered`, `ShadeClusteredPointLayered`).
- **Visibility ranges with hysteresis and screen-door fade**: `VisibilityRange{Begin, End, BeginMargin, EndMargin, Fade}` culls objects by camera distance in `Queue.BuildWithOcclusion` (the zero value is unrestricted; `Validate` refuses negative, non-finite, or `End < Begin` bounds, and `Evaluate` safely culls non-finite distances). With `VisibilityFadeDisabled`, `BeginMargin` and `EndMargin` act as hysteresis deadbands for items with a non-zero `ID`; with `VisibilityFadeSelf` or `VisibilityFadeDependencies`, `ResolvedDraw.Fade` ramps smoothly and fragment shaders apply a 4x4 Bayer screen-door dither (`VisibilityDitherThreshold`, `VisibilityDitherKeep`, `VisibilityDitherKeepInverted`) while keeping opaque draw sorting and depth writes intact. Setting `InvertDither` on `ResolvedDraw`, `PBRDrawUniform`, or `Material` sets bit 31 (`0x80000000`) of `visibility.y` to evaluate the exact complementary Bayer threshold for hole-free LOD cross-fades (composing cleanly with `VisibilityRange` fades without pixel overlap); `ResolvedDraw.LODSecondary` marks the second draw of such a cross-fade. For HLOD hand-offs, `VisibilityRange.LinkedTo(parent)` gives an object the proxy replaces an end band equal to the proxy's begin band, `DrawItem.VisibilityOrigins` measures those bands from the proxy's bounds centre, and a `VisibilityFadeDependencies` item fading in over its begin band gets `InvertDither`, so it keeps exactly the pixels the item fading out drops. Custom WGSL materials apply the same dither by calling `visibility_dither_discard(pbr_draw.visibility.y & 65535u, pbr_draw.visibility.y, in.clip.xy)` (`VisibilityDitherWGSL`, prepended when the source does not declare it); Kage materials with a `DrawLayout` apply it automatically.
- **On-screen visibility tracking**: `Queue.Visible(id)` queries whether an item survived the latest build, and `VisibilityTracker` diffs visible IDs across frames (`UpdatePlan`, `UpdateIDs`, `Entered`, `Exited`, `Visible`, and re-entrancy-safe `Dispatch`) with zero steady-state allocations.

## Large-scene spatial batching (`SplitMeshSpatialXZ`, `StaticDepthGrid`, `StaticShadowGrid`, `VisibleByScreenRatio`)

- **Spatial mesh chunking**: `SplitMeshSpatialXZ(mesh, localMin, localMax, cellSize, minTris)` partitions large merged city/terrain meshes into deterministic per-cell `SpatialMeshChunk` meshes with tight AABBs and preserved optional vertex attributes (`Normals`, `UVs`, `Colors`, `Tangents`, `UV2s`) so frustum culling skips off-screen geometry without mutating small meshes.
- **Merged static shadow cells**: `BuildStaticShadowGrid(cx, dev, sources, cellSize, retained)` pre-merges static shadow casters into deterministic world-space XZ depth-only cells (`StaticShadowGrid`) that `DrawCascade` frustum-culls and submits with identity transforms (zero per-frame uniform writes); call `Close` to release the cell GPU buffers.
- **Merged static depth cells**: `BuildStaticDepthGrid(cx, dev, sources, opts)` bakes `StaticDepthSource` meshes (`Mesh`, `World`; a zero `World` is treated as identity) into the same position-only world-space XZ cells for any depth-only pass, such as a depth prepass or a custom shadow map. `StaticDepthGridOptions` sets `Label` (the cell mesh debug-label prefix), `CellSize` (`<= 0` means 64), `Retained`, `MinTriangleArea` (skips world-space triangles smaller than this area, for example bevels and trim that add nothing to depth), and `WorldBounds` (keeps only triangles whose centroid lies inside the AABB; an empty AABB keeps everything). `StaticDepthGrid.ForEachVisible(viewProj, frustumNO, fn)` frustum-culls the cells and calls `fn` with each visible `StaticDepthCell` (`Mesh`, `TriCount`, `WorldMin`, `WorldMax`); pass `frustumNO` true for a `[-1, 1]` clip-Z projection (`PerspectiveNO`, `OrthoNO`) and false for `[0, 1]`. Cells for which `fn` returns true count toward the returned draws and triangles. `CellCount`, `TriCount`, `Valid` and `Close` complete the grid. `FilterStaticDepthSources(sources, filter)` turns `StaticBatchSource` entries into depth sources, keeping those that have every `RequireFlags` bit, no `ExcludeFlags` bit, a `Pipeline` outside the `ExcludePipelines` bitmask (`1 << pipeline`), and a world-space AABB diagonal of at least `MinBoundsDiag`. `StaticShadowGrid` is a thin wrapper over a `StaticDepthGrid` whose `DrawCascade` submits the visible cells to a `CascadedShadowMap`.
- **Projected-size distance culling**: `VisibleByScreenRatio(center, radius, eye, minRatio, minDist)` provides lightweight screen-size distance culling for small props and foliage.

## Emissive mesh spatial light clustering and budget selection

When night or indoor scenes author lamps, lanterns, signs, and lit windows as self-emissive static meshes rather than explicit point-light nodes, `ExtractEmissiveClusterLights` and `EmissiveLightSelector` convert them into standard `ClusterLight` emitters for `ClusteredLightSystem`:

- **Area-weighted 3D voxel clustering**: `ExtractEmissiveClusterLights(sources, opts)` filters `EmissiveMeshSource` inputs by Rec.709 linear `MinLuminance`, merges triangles per `(Category, gx, gy, gz)` cell (`CellSize`, optional `CellSizeY`) in deterministic order, shifts directional emitter centroids outward by `NormalOffset` along the area-weighted surface normal (leaving double-sided signs and omnidirectional lanterns centered when opposing normals cancel), and derives point-light color, area-scaled intensity (`[MinIntensity, MaxIntensity]`), `Range` (`[MinRange, MaxRange]`), and `Pinned` status.
- **Per-frame importance budgeting**: `EmissiveLightSelector.Select(dst, clusters, params)` (or the one-shot `SelectBudgetedClusterLights`) applies `GlobalScale` and per-category `CategoryScale` multipliers (muting categories `<= 0`, such as daytime building circuits), culls unpinned clusters beyond `MaxDistance`, preserves `Pinned` hero landmark emitters ahead of nearby clutter, boosts nearby emitters within `NearBoostDistance`, and selects the top `MaxLights` `ClusterLight` entries with zero steady-state heap allocations.

## Static world mega-buffer batching, material palette and multi-stage culling

For large static 3D environments with thousands of unique meshes across hundreds of PBR materials (where hardware instancing cannot merge distinct shapes or materials), `BuildStaticMegaBatch` and `StaticMaterialPalette` collapse per-mesh buffer binds and per-draw uniform updates into shared mega-buffer pages:

- **36-byte world-space vertices and 64 KiB material palette**: `StaticBatchVertexLayout` (`StaticBatchVertexInWGSL`) stores pre-transformed world position, world unit normal, UV, and a `float32` `mat_slot` index. `NewStaticMaterialPalette` (`StaticPaletteWGSLAt`) packs up to `MaxStaticPaletteSlots` (`1024`) 64-byte PBR entries (`StaticPaletteSlot`, updatable via `Update` and `UpdateSlot`) into a single 64 KiB uniform buffer compatible with every backend.
- **Screen-invariant coplanar multi-material depth layering**: `Material.DepthLayer`, `UnlitMaterial.DepthLayer`, `PBRMaterial.DepthLayer` (`PBRDrawUniform.DepthLayer`), and `StaticPaletteSlot.DepthLayer` (in `[-MaxDepthLayer, MaxDepthLayer]`, i.e. `[-16, 16]`; `0` disables) resolve Z-fighting between distinct materials authored on the exact same plane (such as road markings over asphalt, or stone cladding and window mullions over structural columns) without displacing vertex XYZ or splitting pipelines and static batches. Built-in `LitPBR*`, `ClusteredLit*`, `Material*`, `MaterialIBL*`, `MaterialSkinned*`, `ExtendedMaterial*`, `PBRLightmap*`, and `UnlitWGSL` vertex stages apply the bias automatically, and a vertex outside the depth range (in front of the near plane or past the far plane) is left unbiased so it is clipped exactly as unlayered geometry; custom shaders (including `StaticMegaBatch` pipelines reading `static_palette_depth_layer(entry)` alongside `static_palette_ior(entry)`) prepend `DepthLayerWGSL` and call `apply_depth_layer(clip, camera.proj, layer)`, matching CPU `ApplyDepthLayer(clip, proj, layer)` (`ClampDepthLayer`) across perspective and orthographic projections with zero XY screen shift.
- **Spatial XZ bucketing and 64 MiB mega-pages**: `BuildStaticMegaBatch` transforms positions and normals to world space, flips triangle winding when `det(World) < 0` so `CullBack` pipelines remain watertight, and merges triangles by `(Pipeline, Textures, NoSplit, CellZ, CellX, Category, Flags)` into `DefaultStaticMegaPageBytes` (`64 MiB`) pages (`StaticMegaPage`). Setting `NoSplit: true` on a `StaticBatchSource` keeps that source unsplit in one draw range, while `StaticBatchDraw.Draw(pass, &lastVB, &lastIB)` skips redundant VB/IB binds across consecutive draws on the same page.
- **Zero-allocation multi-stage culling**: `StaticMegaBatch.FilterVisible` evaluates view-frustum culling, per-category point-to-AABB distance cutoffs (`AABBDistanceSq` against `CategoryMaxDist`), projected screen-size ratio culling (`MinScreenRatio`, `MinScreenDist`, and optional `MaxScreenCullRadius`), and `OcclusionBuffer.TestAABB` software Hi-Z occlusion, writing surviving draw indices per `StaticPipelineKind` into a reusable `StaticVisibleSet` (`StaticFlagPinned` exempts landmarks from distance, screen-size, and occlusion culling; `StaticFlagSkipOcclusion` skips Hi-Z on wide ground receivers).

## Gouache background brushwork, dual-track cel shading, and rostrum film post-processing (`AnimeSurfaceWGSL`, `AnimeGBufferTarget`, `AnimePostPass`)

Alongside `scenemodel`'s per-object toon material and inverted-hull outlines, `render3d` provides a scene-scale stylized pipeline inspired by 1980s Japanese animation background art and cel photography:

```go
wallTag := render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheArch, 1.0)
celTag := render3d.PackAnimeCustomTag(render3d.AnimeKindCelSubject, 0.0)
_, _ = wallTag, celTag

gbuf, err := render3d.NewAnimeGBufferTarget(cx, dev, render3d.AnimeGBufferTargetOptions{
	Label:       "scene.anime_gbuf",
	Width:       uint32(w),
	Height:      uint32(h),
	DepthFormat: gpu.FormatDepth32Float,
})
var gbufLayouts []*gpu.BindGroupLayout
gbufPipe, err := render3d.NewAnimeStaticGBufferPipeline(
	cx, dev, render3d.PBRDrawGroup, 0,
	render3d.AnimeStaticGBufferPipelineOptions{
		Label:       "scene.anime_gbuf_opaque",
		Layouts:     gbufLayouts,
		CullMode:    gpu.CullBack,
		DepthFormat: gpu.FormatDepth32Float,
	},
)
_ = gbufPipe

if gp := gbuf.BeginPass(frame); gp != nil {
	gp.End()
}
animeCfg := render3d.AnimePostConfigFromCamera(cam)
animeCfg.NightFactor = 0.0
animeCfg.HazeInkColor = math3d.Vec3{X: 0.72, Y: 0.82, Z: 0.95}
_ = stack.SetAnime(true, animeCfg)
stack.SetAnimeGBuffer(gbuf.ColorTexture(), gbuf.DepthTexture())
```

- **Dual-track `AnimeMaterialKind` and zero-binding `AnimeSurfaceWGSL`**: `PackAnimeCustomTag(kind, subTag)` (`UnpackAnimeCustomTag`) packs five material tracks (`AnimeKindGouacheArch`, `AnimeKindGouacheGround`, `AnimeKindGouacheFoliage`, `AnimeKindCelSubject`, `AnimeKindLuminous`) alongside a caller sub-tag in `[0, 8)` inside `StaticPaletteSlot.CustomTag` without increasing `StaticPaletteSlotSize` (`64 B`). `AnimeSurfaceWGSL` declares zero `@group` bindings so custom forward, clustered, CSM, or `StaticMegaBatch` shaders can concatenate it freely: gouache tracks synthesize dominant-axis triplanar flat-brush streaks (`AnimeWorldUV`), paper tooth, rain-wash stains, foliage dabs, feathered cerulean/violet shadow terminators, and layered aerial haze (`AnimeApplyLayeredHaze`), while `AnimeKindCelSubject` shades crisp derivative-antialiased 3-band cel flats, specular highlight bands, and binary rims, sharing posterized local light pools (`AnimePosterizeLightPool`), twin diagonal glass reflection bands (`AnimeGlassBands`), and soft-shoulder tone mapping (`AnimeTonemapSRGB`). `EvaluateAnimeSurface(in, env)` mirrors the WGSL shader on the CPU.
- **1x `RGBA8Unorm` style G-Buffer (`AnimeGBufferTarget`, `NewAnimeStaticGBufferPipeline`)**: `AnimeGBufferTarget` manages a 1x full-resolution `RGBA8Unorm` (world geometric normal `n * 0.5 + 0.5` in RGB, style class `AnimeGBufClassSky`..`AnimeGBufClassLuminous` in alpha) + depth render target. Callers render `StaticMegaBatch` geometry through `NewAnimeStaticGBufferPipeline` (`AnimeStaticGBufferWGSLAt`, honoring `StaticPaletteSlot.DepthLayer`) or custom alpha-masked / emissive G-Buffer shaders using `AnimeGBufferHelpersWGSL` (`eval_anime_gbuf_class`, `encode_anime_gbuf`).
- **Planar-invariant `1/z` ink and 1980s rostrum film halation (`AnimePostPass`, `AnimePostConfig`)**: `AnimePostPass` (stage 5 of `PostStack3D`, `GPUTimer` label `"post.anime"`) converts perspective `[0, 1]` depth to linear inverse view depth `1/z` (or linear depth `z` under orthographic projections), eliminating false Laplacian stripes across flat tilted streets and facades while drawing delicate colored-pencil strokes on gouache backgrounds, crisp charcoal/sepia cel ink on `AnimeKindCelSubject` silhouettes and 3D creases, atmospheric dissolution toward `HazeInkColor` up to `MaxInkDistance`, and automatic ink suppression on `AnimeKindLuminous` fixtures (`Apply` runs a depth-only scanline-collinearity fallback when no G-Buffer is bound; `ApplyWithGBuffer` / `PostStack3D.SetAnimeGBuffer` enables full 5-class styling). Separable half-resolution 9-tap Gaussian + tilted 8-tap cross-starburst passes feed the rostrum stand composite (`HalationIntensity`, `StarburstIntensity`, `StandSoftness`, `ChromaticWarmth`, `FilmShadowLift`, `Vignette`, `NightFactor`), wrapping warm amber-to-crimson 35mm film-base halation and Pro-Mist diffusion into surrounding shadows without blowing out light cores or introducing temporal UV shimmer.

## Stereoscopic composite pass (`StereoCompositePass`, `StereoCompositeMode`)

`StereoCompositePass` (`NewStereoCompositePass`, `StereoCompositeWGSL`) combines left-eye and right-eye single-sampled color textures into one target in four modes (`StereoSideBySide`, `StereoOverUnder`, `StereoAnaglyphRedCyan`, `StereoAnaglyphDubois`). Use `Draw(pass, left, right)` inside a caller-owned render pass or `Encode(enc, left, right, dst)` to open and close a single-attachment pass automatically, `SetMode` to switch layouts, and `Close()` to release GPU resources idempotently. Match the eye textures' color space (linear vs sRGB) to `StereoCompositePassDesc.TargetFormat` so colors are neither double-encoded nor decoded twice.

## General-purpose GPGPU compute and ping-pong runner (`GPGPURunner`, `ComputePass`)

`GPGPURunner` (`NewGPGPURunner`, `GPGPURunnerDesc`, `ComputePass`) orchestrates named ping-pong storage buffers (`GPGPUVarBuffer`), float/RGBA8 2D textures (`GPGPUVarTexture2D` in `FormatRGBA16Float`, `FormatRGBA32Float`, `FormatR32Float`, or `FormatRGBA8Unorm`), 3D volume grids (`GPGPUVarTexture3D`), typed 16-byte-aligned uniform blocks (`GPGPUUniformDesc`, `SetUniform`, `SetUniformBytes`), and dependency-ordered compute kernels inside a single `gpu.Encoder` (`Step`, `StepCount`, `RunPass`):

```go
runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
	Label: "sim.wave",
	Variables: []render3d.GPGPUVariableDesc{
		{Name: "vel", Kind: render3d.GPGPUVarTexture2D, Width: 128, Height: 128, Format: gpu.FormatRGBA16Float},
		{Name: "height", Kind: render3d.GPGPUVarTexture2D, Width: 128, Height: 128, Format: gpu.FormatRGBA16Float},
	},
	Uniforms: []render3d.GPGPUUniformDesc{{Name: "params", Size: 16}},
	Passes: []render3d.ComputePassDesc{
		{
			Name:          "vel",
			WGSL:          "/* @compute fn cs_main ... */",
			FragmentWGSL:  "/* @fragment fn fs_main(in: GPGPUVertexOut) -> @location(0) vec4<f32> ... */",
			WorkgroupSize: [3]uint32{8, 8, 1},
			Bindings: []render3d.GPGPUBinding{
				{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
				{Binding: 1, Name: "vel", Access: render3d.GPGPUBindRead},
				{Binding: 2, Name: "height", Access: render3d.GPGPUBindRead},
				{Binding: 3, Name: "vel", Access: render3d.GPGPUBindWrite},
			},
		},
		{
			Name:          "height",
			WGSL:          "/* @compute fn cs_main ... */",
			FragmentWGSL:  "/* @fragment fn fs_main(in: GPGPUVertexOut) -> @location(0) vec4<f32> ... */",
			WorkgroupSize: [3]uint32{8, 8, 1},
			Dependencies:  []string{"vel"},
			Bindings: []render3d.GPGPUBinding{
				{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
				{Binding: 1, Name: "height", Access: render3d.GPGPUBindRead},
				{Binding: 2, Name: "vel", Access: render3d.GPGPUBindRead},
				{Binding: 3, Name: "height", Access: render3d.GPGPUBindWrite},
			},
		},
	},
})
if err == nil {
	defer func() { _ = runner.Close() }()
	enc := dev.BeginEncoder()
	_ = runner.Step(enc)
	_ = runner.CurrentTexture("height")
}
```

- **Dependency ordering, dynamic uniforms, and per-pass ping-pong swap**: Passes are validated and topologically sorted in deterministic declaration order (`PassOrder`), rejecting missing dependencies, cycles, same-pass buffer/texture read+write aliasing, and passes exceeding `MaxGPGPUStorageBuffers` (8) or `MaxGPGPUStorageTextures` (4). Uniform blocks use dynamic-offset slots (`GPGPUUniformDesc.MaxUpdatesPerEncoder`, default `DefaultGPGPUUniformSlots = 16`, optional `BeginFrame`) so multiple `SetUniform` / `SetUniformBytes` updates inside one `gpu.Encoder` never clobber earlier passes. Written ping-pong variables flip immediately after each pass so downstream passes in the same `Step` read fresh outputs.
- **2D fragment-shader fallback and float32 samplers**: On compute-free targets (`!dev.SupportsCompute()`, such as WebGL 2 / GLES 3.0) or when `ForceFragmentFallback` is set, 2D texture passes automatically render fullscreen triangles via `FragmentWGSL` (auto-prepending `GPGPUFullscreenVertexWGSL` when no `@vertex` entry point is declared outside WGSL comments) into ping-pong `TextureRenderAttachment` targets behind the same `CurrentTexture` API. Float32 formats (`FormatR32Float`, `FormatRGBA32Float`) default to `SamplerNearestClamp()` and reject `FilterLinear`. Where the device's samplers cannot read them at all, such as WebGPU without `float32-filterable`, a pass that binds one together with a sampler returns `gpu.ErrUnsupported`: read it with `textureLoad` in a pass without a sampler, or use `FormatRGBA16Float`.
- **3D volume staging, borrowed handles, and scope-safe lifecycle**: `GPGPUVarTexture3D` simulates in 256-byte-row-aligned ping-pong storage buffers (`VolumeLayout`) and copies written slices into a sampleable `gpu.Dim3D` `GPUTexture` via `Encoder.CopyBufferToTexture` with zero CPU readbacks. `CurrentTexture(name)` and `CurrentBuffer(name)` return borrowed runner-owned handles (do not call `Close()` on them; re-fetch after `Resize`) that plug directly into `Material`, `CustomMaterial`, and vertex/instance bindings. All allocated buffers and textures are tracked in `Resources()` under owner `"gpgpu"`, updated in place via child scopes on `Resize(width, height)` with zero scope-cleanup leaks, and released idempotently on `Close()` or owning `core.Scope` disposal.

## Screen-space selective object outline pass (`SelectionOutlinePass` / `OutlinePass`)

`SelectionOutlinePass` (aliased as `OutlinePass`) renders screen-space silhouettes around arbitrary runtime-selected 3D objects with distinct visible (`VisibleEdgeColor`) and depth-occluded X-ray (`HiddenEdgeColor`, suppressed when alpha is `0`) colors, configurable pixel width (`EdgeThickness` clamped to `[0.5, 32]`), optional soft radial outer halo (`EdgeGlow` in `[0, 2]`), and optional sinusoidal pulse modulation (`PulsePeriod`, `PulseTime`).

- **Built-in mask pass (`RenderMask`, `BeginMaskPass` + `DrawItem`)**: renders static (`GPUMesh`), open/non-watertight and flat double-sided planes (`CullNone`), alpha-masked (`AlphaTexture` + `AlphaCutoff`), GPU-skinned (`GPUSkinnedMesh` + `GPUSkinPalette`), and instanced (`InstanceBuffer`) meshes into an internal `RGBA8Unorm` mask (`R` = selected, `G` = visible, `B` = occluded) using additive saturated blending against `sceneDepth` so front faces win over back faces under both standard-Z `[0, 1]` and reversed-Z `[1, 0]`.
- **External mask and object-ID workflows**: `ApplyWithMask` / `PrepareWithMask` consume an external single-sampled color mask texture directly (binary or `R/G/B` visible/occluded encoded), `ApplyWithMaskDepth` / `PrepareWithMaskDepth` classify visible vs occluded pixels by comparing an external `maskDepth` against `sceneDepth`, and `ApplyWithObjectID` / `PrepareWithObjectID` select up to `MaxSelectionOutlineIDs` (64) 24-bit RGB `core.Color` entries from a linear UNORM or sRGB object-ID texture such as `scenemodel.ShadingObjectID`.
- **Jump Flood distance field and compositing**: relative-offset `RGBA16Float` Jump Flood passes compute exact Euclidean distances in pixel units (fragment-only, compatible with WebGL 2, OpenGL ES 3.0, and `nsgotest.NoGPUCompute`), keeping object interiors untouched while rendering crisp rounded corners. Use `Apply` to composite over single-sampled `sceneColor` into `dst` (or the swapchain when `dst == nil`), or `Prepare*` + `Composite` (`CompositeToOutput`) to alpha-blend directly onto an open color-only render pass (supporting `SampleCount` 1, 2, or 4) without copying the scene color. Steady-state frames perform zero GPU pipeline or render-target allocations; canonical camera/skin layouts share one mask pipeline set across multiple cameras and skin palettes; dynamic-offset uniform rings and deferred bind-group retirement keep multiple draws in one encoder isolated; `Resize` isolates replaceable targets in child scopes; and `Close()` or owning `*core.Scope` disposal releases all tracked `Resources()` entries idempotently.
## Planar reflections and real-time water (`PlanarReflectionPass` / `Reflector`, `WaterPass`)

`PlanarReflectionPass` (aliased as `Reflector`, `NewPlanarReflectionPass`) manages a resolution-scaled offscreen reflection `RenderTexture` (`Scale` in `(0, 1]`, e.g. `0.5` for half-res), a reflected `*CameraBuffer` with Lengyel oblique near-plane clipping (supporting both standard `[0, 1]` and `ReversedZ` `[1, 0]` depth), and a built-in projective reflector pipeline:

- **Reflection pass and winding (`BeginReflectionPass`, `ReflectionCullMode`)**: `BeginReflectionPass(rec, mainCam, plane, clearColor)` reflects `mainCam` across `plane` via `scene3d.Camera.ReflectAcrossPlane` (returning `active == false` when the camera lies on or behind `plane`), applies optional `ClipBias`, uploads the oblique-clipped reflected camera to `CameraBuffer()`, and opens the offscreen pass. Because `det(View) == -1` inverts triangle winding, draw reflected scene geometry using `ReflectionCullMode()` (`gpu.CullFront`) while keeping main-pass pipelines and shadow cascades untouched; geometry behind `plane` is clipped by the oblique near plane.
- **Projective mirror surfaces (`DrawReflector`, `ReflectorOptions`)**: samples `ReflectionTexture()` with screen-space projective UVs aligned with top-left texture coordinates, supporting optional tangent-space `NormalMap` UV distortion (`Distortion`), `Tint`, `BaseColor`, `Reflectivity`, `Roughness` softening with `RoughnessFade`, and Schlick Fresnel (`FresnelPower`, `FresnelF0`). Dynamic-offset uniform slots isolate multiple reflectors in one encoder, `Resize` reallocates the scaled target in a child scope, and `Close()` / `*core.Scope` disposal releases all tracked `Resources()` entries idempotently.
- **Real-time water surface (`WaterPass`, `WaterOptions`)**: `NewWaterPass` + `DrawWater(pass, cam, mesh, worldMat, opts)` combines planar reflections (`ReflectionTexture`, falling back to an analytical `SkyColor` / `HorizonColor` gradient when nil), Beer-Lambert depth absorption (`ShallowColor`, `DeepColor`, `AbsorptionDepth`) and normal-distorted underwater refraction (`SceneColor` from `FramebufferSnapshot` + `SceneDepth` with above-water bleed clamping and standard/reversed-Z linear depth reconstruction), Schlick Fresnel (`FresnelF0` default `0.02`, `FresnelPower`), animated dual-scrolling ripples backed by a built-in seamless procedural normal map (or custom `NormalMap`), GGX sun specular (`SunDir`, `SunColor`, `SunIntensity`, `Roughness`), and depth-based shoreline foam (`FoamDepth`, `FoamColor`, `FoamIntensity`). Leaving `WaterPassOptions.DepthFormat` zero runs in a color-only pass with manual `SceneDepth` foreground occlusion (avoiding depth-attachment/sampled-depth aliasing across all backends, including WebGL 2, OpenGL ES 3.0, and `nsgotest.NoGPUCompute`).

## Video textures and 360-degree equirectangular skybox (`VideoTexture`, `EquirectangularSkyboxPipeline`)

`VideoTexture` (`NewVideoTexture`, `VideoTextureOptions`) streams decoded frames from a pure-Go `VideoFrameSource` (`FrameSequenceSource`, `CallbackFrameSource`, or custom decoders) into a bindable 3D `*GPUTexture` for PBR materials, in-world screens, billboards, and 360-degree video skyboxes, with `Play`, `Pause`, `Stop`, `Seek`, `SetLoop`/`Loop`, `SetPlaybackRate`/`PlaybackRate`, `State`, `CurrentTime`, and `UploadedFrames` transport controls.

- **Formats, GPU YUV conversion, and external zero-copy import**: accepts tight or strided `VideoFrameRGBA8`, planar 4:2:0 `VideoFrameI420` (R8 Y/U/V), semi-planar `VideoFrameNV12` (R8 Y + RG8 UV), and `VideoFrameExternal` (`*gpu.Texture` handles such as `ImportExternalTexture` over `gpu.Device.ImportTexture`). Single-plane external frames wrap zero-copy via `WrapGPUTexture` without copying pixels or inflating `Resources()`; CPU or external NV12/I420 frames convert on the GPU via `VideoYUVNV12WGSL` / `VideoYUVI420WGSL` supporting ITU-R `VideoColorBT709` and `VideoColorBT601` in `VideoRangeLimited` or `VideoRangeFull` into display-encoded UNORM (`FormatRGBA8Unorm`) or sRGB (`FormatRGBA8UnormSRGB`, decoded to linear light on sample, matching `VideoYUVToRGB`) output textures.
- **Upload-on-new-frame cadence, in-frame updates, mipmaps, and lifecycle**: `Update(dt)` (standalone) and `UpdatePass(target, dt)` (pass-ordered onto an active `*gpu.Frame` or `*gpu.Encoder` without calling `dev.Submit`) deduplicate consecutive frames by `Sequence` / `PTS` / handle / color metadata so paused or same-frame ticks perform zero GPU uploads. Enabling `VideoTextureOptions.Mipmaps` builds and refreshes a GPU mip chain via `GPUTexture.GenerateMipmapsPass` / `UpdateRegionPass` on every new owned frame. Resolution changes and repeated same-target `UpdatePass` uploads isolate replacement targets in child scopes and bump `Generation()` (signaling callers to rebind materials), retiring mid-encoder resources safely on `BeginFrame()` or `Close()`, `SetDevice(dev)` rebinds `Retained` resources after device loss, and `Close()` or owning `*core.Scope` disposal releases every owned GPU object and `Resources()` entry idempotently.
- **360-degree equirectangular video skybox (`EquirectangularSkyboxPipeline`)**: compiles `EquirectangularSkyboxWGSL` (or `EquirectangularSkyboxToneMapWGSL` when `SkyboxPipelineDesc.ToneMap` is true, with optional `ReversedZ`) to sample any 2D equirectangular `*GPUTexture` directly as an infinitely distant skybox without CPU cubemap projection, sharing `SkyboxUniform`, `WriteCamera`, and `Draw(pass, group)` conventions with `SkyboxPipeline`.

## 3D world-space lens flares (`Lensflare`, `LensflarePass`)

`LensflarePass` (`NewLensflarePass`, `LensflareWGSL`) renders 3D world-space point-light (`NewPointLensflare`) and infinitely distant directional sun (`NewSunLensflare`) lens flares with multi-tap scene depth-buffer occlusion and additive optical ghost sprites (`LensflareElement{Texture, Shape, Size, Distance, Color, Rotation, RotateToCenter}`) across hardware and software GPU backends without hardware occlusion queries:

- **Axis placement & procedural sprites**: `ProjectLensflare` projects world positions or infinite directions (`viewProj * vec4(dir, 0)`, invariant to camera translation) to NDC, UV, pixel coordinates, `[0, 1]` source depth, and smooth viewport-border `EdgeFade`. Elements sit along the light-to-screen-center line at `lightNDC * (1 - Distance)` (`LensflareElementNDC`, `LensflareElementScreen`: `0` at the source, `1` at viewport center, `2` mirrored across center). Leave `LensflareElement.Texture` nil to use lazily uploaded deterministic procedural presets (`LensflareShapeGlow`, `LensflareShapeRing`, `LensflareShapeHex`, `LensflareShapeStarburst`, also available on CPU via `LensflareTextureImage` and assembled by `DefaultLensflareElements`).
- **Depth-buffer aperture occlusion**: each draw samples `sceneDepth` across a symmetric 13-tap disk of pixel radius `ApertureRadius` (default `DefaultLensflareApertureRadius` = 10 px; `< 0` collapses to a single center tap; `sceneDepth == nil` renders at full visibility) to produce smooth `[0, 1]` partial occlusion in both forward-Z (`[0, 1]`) and reversed-Z (`[1, 0]`) buffers. Use `Encode(enc, dstColor, sceneDepth, cam, flares...)` (or `EncodeWithViewProj`) to open a color-only `LoadLoad` pass automatically so `sceneDepth` is never simultaneously bound as a depth attachment, or `Draw` / `DrawWithViewProj` inside a caller-owned pass.
- **Multi-flare batching & lifecycle**: dynamic-offset uniform slots isolate multiple flares and elements drawn in the same encoder; call `BeginFrame()` once per frame to reset slots and flush retired growth/cache resources, and `Close()` to release and untrack all GPU allocations from `render3d.Resources()`.

## Octahedral impostors (`BakeImpostor`, `ImpostorRenderer`, `LODGroup`)

Octahedral impostors bake any `Mesh` or multi-part PBR model into packed NxN orthographic view atlases and draw thousands of distant trees, rocks, and props in one instanced draw call (2 triangles per instance):

- **Pure-Go octahedral baker (`BakeImpostor`, `BakeImpostorMesh`)**: captures hemi-octahedral (`ImpostorHemiOctahedral`, upper hemisphere `y >= 0`) or full-octahedral (`ImpostorFullOctahedral`, full sphere) `GridSize x GridSize` views tightly fitted to the object-space bounding sphere into sRGB `Albedo` (with per-cell RGB alpha-edge dilation preventing dark bilinear fringes), linear `NormalDepth` (object-space unit normals in RGB and linear orthographic depth in A), and linear `Material` (roughness, metallic, ambient occlusion). `OctahedralEncode`, `OctahedralDecode`, `OctahedralBarycentric`, and `OctahedralViewBasis` mirror the WGSL runtime math identically.
- **Instanced WGSL renderer (`GPUImpostorAtlas`, `ImpostorRenderer`, `ImpostorWGSL`)**: draws arbitrary instance counts (including 10,000+ instances) in a single `DrawIndexedInstanced` call per atlas batch. The fragment shader maps instance-local view direction onto the 3 nearest octahedral grid cells, applies depth-parallax UV offset per view, blends albedo, coverage, normals, and PBR roughness/metallic/AO across the 3 views, shades with up to 4 directional lights, ambient/hemisphere/IBL lighting, and scene `Fog`, and supports complementary 4x4 Bayer screen-door dithering (`Fade` + `DitherInvert`) for hole-free LOD cross-fades. Dynamic-offset frame uniforms and deferred buffer retirement keep multi-camera draws and dynamic instance buffer growth inside one encoder isolated with zero `Resources()` leaks on `Close()` or `*core.Scope` disposal.
- **LOD tier selection (`LODGroup`, `ImpostorLODTier`)**: pairs ordered `LODLevel` slices with an optional distant `ImpostorLODTier` (`StartDistance`, `CrossFadeWidth`, `MaxDistance`, `FadeOutWidth`, `MaxScreenRatio`) so `LODGroup.Select` resolves near 3D meshes, complementary Bayer cross-fade weights, and pure impostor ranges cleanly.

## Declarative shader graph (`ShaderGraph`, `NodeMaterial`)

`ShaderGraph` (`NewShaderGraph`, `ParseShaderGraph`, `EncodeShaderGraph`, `LoadShaderGraphFS`) builds strongly typed PBR (`ShaderOutputPBR`) and unlit (`ShaderOutputUnlit`) materials from pure-Go or versioned `*.shadergraph.yaml` node graphs (`ShaderGraphVersion = 1`, schema `https://nsgo.games/schemas/shadergraph.v1.json`) and compiles them deterministically to portable WGSL for `NodeMaterial`:

```go
g := render3d.NewShaderGraph("snow-sway", render3d.ShaderOutputPBR)
g.AddParam(render3d.ShaderParam{Name: "rockColor", Type: render3d.SocketVec3, Default: render3d.ShaderFloatList{0.18, 0.14, 0.1}})
g.AddParam(render3d.ShaderParam{Name: "snowColor", Type: render3d.SocketVec3, Default: render3d.ShaderFloatList{0.92, 0.95, 1}})
g.AddNode(render3d.ShaderNode{ID: "wpos", Kind: render3d.NodeWorldPosition})
g.AddNode(render3d.ShaderNode{ID: "split", Kind: render3d.NodeSplit})
g.AddNode(render3d.ShaderNode{ID: "mask", Kind: render3d.NodeSmoothstep, Inputs: map[string]render3d.ShaderFloatList{"edge0": {0}, "edge1": {0.4}}})
g.AddNode(render3d.ShaderNode{ID: "rock", Kind: render3d.NodeParam, Param: "rockColor"})
g.AddNode(render3d.ShaderNode{ID: "snow", Kind: render3d.NodeParam, Param: "snowColor"})
g.AddNode(render3d.ShaderNode{ID: "mix", Kind: render3d.NodeMix})
g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})
g.Connect("wpos", "out", "split", "in").
	Connect("split", "y", "mask", "x").
	Connect("rock", "out", "mix", "a").
	Connect("snow", "out", "mix", "b").
	Connect("mask", "out", "mix", "t").
	Connect("mix", "out", "out", "albedo")

nodeMat, err := render3d.NewNodeMaterial(cx, dev, g, render3d.NodeMaterialOptions{
	CameraLayout: camBuf.Layout(),
	DepthFormat:  gpu.FormatDepth24Plus,
})
if err == nil {
	defer func() { _ = nodeMat.Close() }()
	_ = nodeMat.SetTime(0.5)
	_ = nodeMat.SetParam("snowColor", math3d.Vec3{X: 0.95, Y: 0.97, Z: 1})
	_ = nodeMat.UpdateUniforms(dev)
}
```

- **Typed sockets and node primitives**: nine socket types (`SocketFloat`, `SocketVec2`, `SocketVec3`, `SocketVec4`, `SocketColor`, `SocketBool`, `SocketTexture2D`, `SocketSampler`, `SocketMat4`), runtime parameters (`NodeParam`), scene/geometry inputs (`NodeTime`, `NodeWorldPosition`, `NodeViewPosition`, `NodeObjectPosition`, `NodeGeneratedUV`, `NodeWorldNormal`, `NodeViewNormal`, `NodeUV`, `NodeVertexColor`, `NodeVertexAttribute`, `NodeObjectRandom`, `NodeCameraPosition`, `NodeViewDirection`, `NodeFrontFacing`), math/trig (`NodeAdd`..`NodeAtan2`, `NodeMix`/`NodeLerp`, `NodeRemap`), vector/matrix ops (`NodeSplit`, `NodeCombine`, `NodeSwizzle`, `NodeDot`, `NodeCross`, `NodeLength`, `NodeDistance`, `NodeNormalize`, `NodeReflect`, `NodeTransformPoint`, `NodeTransformDir`), procedural shading (`NodeFresnel`, `NodeNoise2D` value/gradient/simplex, `NodeNoise3D` value/gradient, `NodeFBM`, `NodeSampleTexture2D`, `NodeTriplanarSample`, `NodeUVTransform`, `NodeSelect`/`NodeBranch`, `NodeCompare`), and PBR (`albedo`/`baseColor`, `metallic`, `roughness`, `normal` — world-space normal, normalized automatically — `emissive`, `opacity`, `clearcoat`, `clearcoatRoughness`, `ao`, `vertexOffset`) or Unlit (`color`, `opacity`, `vertexOffset`) outputs. `ShaderGraphEvaluator` evaluates the same validated IR on the CPU for path tracing (`lightbake.RenderCamera`).
- **Static validation and deterministic WGSL**: `Validate` and `CompileWithOptions` reject type mismatches, cycles, unknown node kinds, missing/duplicate node IDs, dangling or duplicate input sockets, non-finite constants/defaults, and fragment-only nodes (`NodeFrontFacing`) feeding `vertexOffset` with structured `*ShaderGraphError` diagnostics before touching GPU pipelines. Uniforms pack deterministically in descending-alignment std140 order, vertex texture reads emit `textureSampleLevel`, and `CompileCheckShaderGraph` verifies cross-backend pipeline lowering headlessly.
- **Full PBR scene integration and zero-leak lifecycle**: `NodeMaterial` plugs into `CameraBuffer` (`@group(0)`), owns its `@group(1)` dynamic-offset uniform ring buffer, 1x1 fallback textures, and LRU-cached bind groups (with deferred retirement on `BeginFrame()` so multi-draw encoders never clobber uniforms or close in-flight bind groups), and connects up to two external scene layouts at `@group(2)` and `@group(3)` (`LightLayout` / `ClusteredLightSystem`, `ShadowLayout`, `CSMLayout`, `IBLLayout`, `ProbeIBLLayout`, `FogLayout`, or `DrawLayout`), plus built-in `SetModelMatrix` and `InlineFog` (`SetFog`) when combining lights, shadows/IBL, and fog within four bind groups. `SetParam`, `SetTime`, and `UpdateUniforms` update GPU state without recompiling WGSL, and `Close()` or owning `*core.Scope` disposal releases all `Resources()` entries under `"node_material"` idempotently.

## 3D world-space interactive UI panels (`WorldUIPanel` / `UIQuad3D`)

`WorldUIPanel` (aliased as `UIQuad3D`, created via `NewWorldUIPanel` / `NewUIQuad3D`) renders a live `*gameui.Root` (type-identical to `*gamewidget.Root`) or custom `core.Drawing` callback onto an offscreen sRGB `*GPUTexture` mapped onto a 3D flat quad or curved cylindrical panel with depth testing and 3D ray-to-2D UI interaction:

```go
panel, err := render3d.NewWorldUIPanel(cx, dev, render3d.WorldUIPanelOptions{
	Label:        "terminal",
	Root:         gameui.NewRoot(&gameui.Button{Text: "Launch", Height: 48}),
	PixelWidth:   320,
	PixelHeight:  200,
	WorldWidth:   2.0,
	WorldHeight:  1.25,
	Pos:          math3d.Vec3{X: 0, Y: 1.5, Z: -3},
	Lighting:     render3d.WorldUIPanelUnlit,
	DepthFormat:  gpu.FormatDepth32Float,
	CameraLayout: camBuf.Layout(),
})
if err == nil {
	defer func() { _ = panel.Close() }()
	_ = panel.Sync()
}
```

- **Dirty-flag offscreen rendering and zero idle uploads**: `Sync` (outside a render pass) and `SyncPass` (pass-ordered onto `*gpu.Frame` or `*gpu.Encoder` via `GPUTexture.UpdateRegionPass`, or `UpdatePixels` when CPU `Mipmaps` are enabled, without calling `dev.Submit`) rasterize and upload only when dirty (initial sync, input state changes, `Step(dt)` visual updates, `Resize`, or explicit `MarkDirty()`). Static idle frames perform 0 redraws and 0 GPU uploads (`RedrawCount()`, `UploadCount()`), and moving `SetPose`, `SetTransform`, or an attached `scene3d.Node` (`SetNode`) advances a dynamic-offset uniform ring slot (`BeginFrame()` resets the cursor) so multiple draws or cameras in one encoder never clobber uniforms or destroy in-flight pipelines.
- **Flat, curved cylindrical, and lit/emissive surfaces**: set `CylinderRadius` (> 0, concave cockpit/VR HUD) or signed `Curvature` (+ concave, − convex) with `Segments` to bend the panel horizontally; choose `WorldUIPanelUnlit`, `WorldUIPanelPBR`, or `WorldUIPanelEmissive` (`EmissiveStrength`, `Roughness`, `Metallic`, `Tint`, `AlphaMode`, `DoubleSided`, `DepthLayer`, `DisableDepthTest`, `ReversedZ`, `LinearOutput`, with proper tone mapping on both sRGB and non-sRGB SDR targets); draw with `Draw(pass, camBuf)` or share one `NewWorldUIPanelPipeline` via `DrawWithPipeline`, or read `Texture()` / `Material()` / `UnlitMaterial()` for custom shaders.
- **3D ray-to-2D interaction and scope-safe lifecycle**: `HitTest`, `HitTestMax`, `ScreenRayHit`, and `PickWorldUIPanel` map 3D rays onto exact logical 2D UI coordinates `[0..PixelWidth, 0..PixelHeight]` (with front/back-face culling when `!DoubleSided` and occlusion distance `maxT`), while `OnRayMove`, `OnRayDown`, `OnRayUp`, `OnRayCancel`, `OnPointerLeave`, `OnRayWheel`, `OnRayTouch`, and `SetFocused` / `OnKeyDown` forward hover, click, captured drag (continuing across flat or curved panel edges until release), scroll, touch, and keyboard input into the live `gameui` tree. `Resize`, `SetWorldSize`, `SetCurvature`, and `EnsurePipeline` isolate replacement GPU objects in `Scope.Run`-protected child scopes with deferred retirement on `BeginFrame()`, and `Close()` or owning `*core.Scope` disposal releases every `Resources()` entry under `"world_ui_panel"` idempotently.

## GPU Hi-Z occlusion culling and indirect draw submission (`HiZPyramid`, `GPUCuller`)

For large instanced scenes (`MultiMesh`) and dynamic scene occluders without manually authored CPU `Occluder` geometry, `render3d` provides a GPU Hi-Z depth pyramid, a compute frustum/Hi-Z occlusion culler with transparent CPU fallback, and indirect draw helpers on `GPUMesh` (#4307):

- **Conservative Hi-Z depth pyramid (`HiZPyramid`)**: builds a `gpu.FormatR32Float` mip chain from a single-sampled `sceneDepth` (`texture_depth_2d`) via `HiZPyramid.Build(target, sceneDepth)` without submitting commands. Forward-Z `[0, 1]` reduces conservatively with `max`, and `ReversedZ: true` (`[1, 0]`) reduces with `min`; odd parent dimensions automatically include the extra 3rd column and/or row so visible silhouettes are never falsely occluded. Runs on WGSL compute shaders when `dev.SupportsCompute()` and storage textures are available, falling back automatically to fullscreen fragment passes (`ForceFragmentFallback` or `nsgotest.NoGPUCompute`) using `textureLoad` (never linear filtering on float32).
- **Compute frustum/Hi-Z culler (`GPUCuller`)**: `CullBounds`, `CullMultiMesh`, and `CullInstances` test world-space AABBs against the 6 frustum planes of `ViewProj` (forward-Z, finite reversed-Z, and infinite reversed-Z `Far = +Inf`) and optionally a matching `HiZPyramid` (marking any near-plane-intersecting box conservatively visible and selecting the tightest `<= 2x2` Hi-Z mip footprint with `DepthBias`). Visible indices and 84-byte `InstanceStride` records compact via `atomicAdd` into output arenas and write 20-byte `DrawIndexedIndirect` or 16-byte `DrawIndirect` arguments with zero CPU readbacks (and transparent CPU fallback writing the same GPU buffers when `!dev.SupportsCompute()` or `ForceCPUFallback` is set). Call `BeginFrame()` once per frame to reset per-frame arena cursors and flush retired growth resources; multiple batches and cameras can be culled in one encoder without clobbering.
- **Indirect draw submission**: `GPUMesh.DrawIndirect`, `GPUMesh.DrawIndexedIndirect`, `GPUMesh.DrawInstancedIndirect`, `GPUCullResult.Draw`, and `MultiMesh.DrawCulled` validate live meshes, indexed vs. non-indexed matching, and 4-byte-aligned indirect buffer offsets before recording `pass.DrawIndirect` / `pass.DrawIndexedIndirect`. All GPU allocations are tracked in `render3d.Resources()` under `"hiz"` and `"gpu_culler"` and released idempotently on `Close()` or owning `*core.Scope` disposal.

## Automated HLOD proxy baker (`ClusterHLODObjects`, `BakeHLODCluster`, `HLODProxy`)

Automated hierarchical LOD (HLOD) baking collapses clusters of static opaque multi-material meshes into one decimated proxy mesh, one packed PBR texture atlas, and one single-draw `.glb` asset in pure Go (headless and WebAssembly safe, deterministic across runs):

- **Spatial clustering (`ClusterHLODObjects`, `HLODClusterOptions`)**: groups static opaque `HLODSourceObject` records via either uniform 3D grid cells (`HLODClusterGrid`, `CellSize`) or greedy agglomerative bounding-volume merges (`HLODClusterHierarchical`, `MaxClusterRadius`), skipping `Dynamic`, `Transparent`, `Skinned`, `Hidden`, and all-`AlphaBlend` objects while enforcing `MinClusterObjects`, `MinDrawCalls`, and optional `MaxClusterObjects` subdivision in canonical sorted order.
- **Cluster-local merge, QEM decimation, and UV packing (`BakeHLODCluster`, `HLODBakeOptions`)**: transforms source parts into cluster-local space centered at the cluster AABB center (flipping triangle winding and transforming normals via cofactor inverse-transpose for negative-determinant mirrored transforms), decimates the merged geometry to `TargetTriangles` or `ReductionRatio` via `SimplifyMesh` (preserving silhouettes and open borders), unwraps non-overlapping planar UV charts (`ChartAngleDegrees`) packed deterministically into `[0, 1]^2` with `GutterPixels` margins, and generates MikkTSpace tangents.
- **BVH-accelerated PBR atlas re-baking and `.glb` export (`HLODProxy.EncodeGLB` / `WriteGLB`)**: projects each proxy texel onto the high-detail source triangles via a bidirectional cage raycast and normal-aligned closest-point BVH fallback, baking sRGB `Albedo`, MikkTSpace tangent-space `Normal`, glTF `MetallicRoughness` (`G` = roughness, `B` = metallic), `Occlusion` (combining source AO with optional deterministic Fibonacci-hemisphere `SelfOcclusionSamples`), and optional HDR `Emissive` (`EmissiveStrength`, omitted when zero emission), followed by morphological UV gutter dilation to prevent mip-level seam fringes. `EncodeGLB` / `WriteGLB` writes a deterministic 1-mesh, 1-primitive, 1-material glTF 2.0 `.glb` with embedded PNG maps (and `KHR_materials_emissive_strength` when `EmissiveStrength > 1`).

## Real-time SSGI and progressive lightmaps (`SSGIPass`, `ProgressiveLightMap`)

`SSGIPass` (`NewSSGIPass`, `SSGIOptions`, `SSGIInput`) and `ProgressiveLightMap` (`NewProgressiveLightMap`, `ProgressiveLightMapOptions`, `ProgressiveLightConfig`) provide two real-time, fragment-only indirect global illumination workflows that run across WebGPU, Metal, Vulkan, OpenGL ES 3.0, and the software GPU without requiring compute shaders:

- **Screen-Space Global Illumination (`SSGIPass`)**: traces cosine-weighted hemisphere rays (`RayCount` 2..16, `MaxSteps` 4..64, `BinarySteps` 0..8, `MaxDistance`, `Thickness`, `BounceClamp`) against linear/HDR `SceneColor` and `Depth` (supporting both standard-Z `[0, 1]` and reversed-Z `[1, 0]`) using optional view-space (`SSGINormalView`) or world-space (`SSGINormalWorld`) normals or sky-aware depth-derivative normal reconstruction when `Normal` is nil. Spatiotemporal reprojection blends frames (`TemporalAlpha`) via an optional 2D `Velocity` buffer or automatic `PrevViewProj` camera reprojection with 3x3 neighborhood variance clamping, NaN/Inf scrubbing, and depth/normal disocclusion rejection, followed by `DenoisePasses` edge-preserving à-trous spatial filter passes at full or half resolution (`HalfResolution`). Read `Output()` directly or add it onto a scene target (with optional albedo modulation) via `Composite` / `CompositeWithScale`; call `BeginFrame()` per submitted frame, `ResetHistory()` on camera cuts, and `Resize` cleanly with deferred target retirement and zero steady-state heap allocations.
- **Interactive progressive UV2 lightmap accumulation (`ProgressiveLightMap`)**: incrementally refines a ping-pong `FormatRGBA16Float` (or, where the device's samplers can read it, `FormatRGBA32Float`) UV2 lightmap across frames via `Step` / `Accumulate`. Each sample renders casters into a jittered Reflective Shadow Map (depth + emitted/direct/previous-bounce flux + scene-relative world position + world normal) and a deterministic low-discrepancy sky/ground sphere depth map, then rasterizes static `GPULightmapMesh` receivers in UV2 space with an exact `1 / N` running average combining soft-shadowed directional light (`LightSpread`), soft sky/ground hemisphere AO, and multi-bounce VPL color bleeding (`BounceIntensity`, `VPLSamples`), plus optional `DilationPasses` UV-gutter seam padding into a stable output texture. `SetLight` and automatic scene-hash detection reset accumulation whenever lights or meshes move, `MaxSamples` turns `Step` into a zero-cost no-op once `Converged()`, and `Texture()` / `GPUTexture()` remain stable from initialization so `PBRLightmap` and `LightmapRenderer` can bind them once before the first `Step`, with zero `Resources()` / `ResourceSummary()` leaks on `Close()` or `*core.Scope` disposal.

## Portable shader-based Virtual Texturing (`VirtualTextureCache` / `RuntimeVirtualTexture`)

`VirtualTextureCache` (SVT), `VirtualTextureFeedbackPass`, and `RuntimeVirtualTexture` (RVT) implement portable shader-based virtual texturing across all NSGo GPU backends without hardware sparse-texture extensions or compute shaders:

```go
cache, err := render3d.NewVirtualTextureCache(cx, dev, render3d.VirtualTextureOptions{
	TileSize:           128,
	BorderPixels:       2,
	CacheCols:          4,
	CacheRows:          4,
	MaxUploadsPerFrame: 8,
})
if err == nil {
	defer func() { _ = cache.Close() }()
	vtID, _ := cache.RegisterVirtualTexture(prov.Desc("world"), prov)
	fb, _ := render3d.NewVirtualTextureFeedbackPass(cx, dev, render3d.VirtualTextureFeedbackOptions{
		Width:        128,
		Height:       72,
		CameraLayout: camBuf.Layout(),
	})
	defer func() { _ = fb.Close() }()
	// Per frame: record fb.BeginPass / fb.DrawMesh, submit encoder, then
	// fb.ScheduleReadback() and fb.FeedCache(cache, 8) before main pass draws.
	_ = vtID
}
```

- **Bounded physical page cache and zero-black-square fallback**: `VirtualTextureCache` allocates a fixed-size RGBA8/sRGB physical atlas (`CacheCols × CacheRows` slots of `(TileSize + 2*BorderPixels)²` texels for seamless bilinear filtering across tile boundaries) and a compact multi-mip `RGBA8Unorm` indirection page table per registered virtual texture (up to `MaxVirtualTextures = 255`). Every registered virtual texture permanently pins its coarsest 1×1 root tile and propagates the finest resident ancestor top-down through non-resident page-table entries, guaranteeing zero black squares while higher-resolution tiles stream in via `Device.WriteTextureRegion` and least-recently-used non-pinned slots are evicted cleanly. Stale pending requests expire automatically across frames (and can be flushed on camera cuts with `ClearPending`), while newer-frame requests always outrank older frames.
- **Low-resolution GPU visibility feedback and async readback**: `VirtualTextureFeedbackPass` renders visible surfaces at reduced resolution with `VirtualTextureFeedbackWGSL` (scaling X and Y UV derivatives independently for arbitrary viewport aspect ratios and supporting `ReversedZ` depth testing), encoding `(textureID, tileX, tileY, mip)` into ring-buffered `RGBA8Unorm` targets without calling `dev.Submit` during pass recording (returning `ErrFeedbackBusy` when all ring slots are in flight and discarding stale out-of-order callbacks). `ScheduleReadback`, `ConsumeFeedback` (`DecodeFeedbackPixels`), and `FeedCache` deduplicate, weight, and sort page requests for budgeted `ProcessUploads`. Feedback pixels carry no cache identity and every cache numbers its textures from 1, so one feedback pass serves one cache: draws for a second cache in the same pass are refused, a readback goes only to the cache it was recorded for, and an SVT cache and each `RuntimeVirtualTexture` need their own feedback pass. `VirtualTextureSampleWGSL` / `NewVirtualTextureSamplePipeline` (with `ReversedZ`, `SampleCount`, and automatic sRGB-target single-gamma handling) perform single-lookup virtual sampling using portable derivative-based mip selection.
- **On-demand Runtime Virtual Texturing for terrain and decals (`RuntimeVirtualTexture`)**: caches multi-layer `TerrainMaterial` splat blends (up to `MaxTerrainLayers = 8`) plus sorted, rotated world-space `RVTDecal`s (`DefaultRVTDecal`) into synchronized sRGB albedo and linear tangent-normal/roughness/metallic physical atlases sharing one indirection page table. `DrawFeedbackMesh`, `RequestWorldRect`, and `ProcessBakes` bake only demanded world-space tiles on demand; `AddDecal`, `UpdateDecal`, `RemoveDecal`, `SetTerrainMaterial`, and `InvalidateWorldRect` mark only overlapping resident tiles (including border gutters) dirty for in-place re-bake; and `SampleRVTWGSL` / `NewRVTSamplePipeline` (with `ReversedZ`, `SampleCount`, continuous world-XZ sloped-terrain tangent normals, and automatic sRGB-target handling) shade terrain surfaces in one virtual lookup. Dynamic-offset uniform rings reset on `BeginFrame()` with deferred retirement, and `Close()` or owning `*core.Scope` disposal releases every `"virtual_texture"` entry in `Resources()` idempotently.

## Real-time hardware ray tracing via `RayQuery` (`RayTracingScene`, `RTShadowPass`, `RTReflectionPass`, `RTAOPass`, `SVGFDenoiser`)

On devices where `dev.SupportsRayQuery()` is available (including NSGo's software BVH ray-query backend and hardware Metal/Vulkan/D3D12 devices), `render3d` and `scenemodel` provide inline WGSL `wgpu_ray_query` passes with automatic raster fallback (#4396):

- **Acceleration-structure scene (`RayTracingScene` and `scenemodel.RayTracingBridge`)**: caches static (`AccelBuildPreferFastTrace`) and dynamic (`AccelBuildAllowUpdate` + `UpdateBLASMesh`/`MarkBLASDirty` → `RefitBLAS`) per-mesh `gpu.BLAS` entries, packs a per-frame `gpu.TLAS` with 3×4 row-major world transforms, 24-bit `CustomIndex` pointing to per-instance PBR/emissive/alpha-mask metadata, and 8-bit `Mask` mapped from `LayerMask`/`ShadowMask` (`RTLayerMaskToRayMask`), and refits in place (`RefitTLAS`) whenever transforms update without changing topology. `scenemodel.RayTracingBridge` synchronizes `scenemodel.Built` / `Drawable` scenes directly and drops cleanly into raster-fallback mode when `SupportsRayTracing(dev)` is false.
- **RayQuery passes (`RTShadowPass`, `RTReflectionPass`, `RTAOPass`)**:
  - `RTShadowPass` traces crisp and soft shadows for up to four directional (angular-diameter sun), point, spot, and rectangular/disk area lights with `AlphaMask` cutout confirmation via `rayQueryGetCandidateIntersection` + `rayQueryConfirmIntersection`, `ShadowMode` (`ShadowOff`, `ShadowDoubleSided`, `ShadowOnly`), and both forward-Z and `ReversedZ` depth buffers.
  - `RTReflectionPass` traces GGX importance-sampled glossy reflections against the `TLAS`, capturing off-screen and back-facing geometry missed by `SSRPass`, with sky/horizon/ground miss fallback, roughness cutoff, and firefly clamping.
  - `RTAOPass` traces world-space cosine-hemisphere ambient occlusion with configurable `Radius`, `Bias`, `SamplesPerPixel`, `Intensity`, `Power`, and distance `Falloff`.
- **Spatiotemporal denoiser (`SVGFDenoiser`) and automatic raster fallback (`RayTracingPipeline`)**: `SVGFDenoiser` pairs temporal reprojection (via optional 2D `Velocity` buffer or `PrevViewProj * InvViewProj` with `PrevCameraPos` depth validation, depth/normal disocclusion rejection, and clamped 1st/2nd luminance moments) with a multi-iteration variance-guided à-trous wavelet filter (`step = 1, 2, 4, ...`), writing denoised RGB and filtered luminance variance in `Output()` (`.rgb` and `.a`; allocate one denoiser per eye/view). Individual RT constructors return `ErrRayQueryUnsupported` when `RayQuery` is unavailable; `RayTracingPipeline` and `scenemodel.RayTracingBridge` probe `SupportsRayTracing(dev)` automatically and route via `RunOrFallback` to raster CSM, `SSRPass`, and `SSAOPass`. All GPU resources are tracked under `"raytrace"` in `render3d.Resources()` with dynamic-offset uniform rings and deferred retirement on `BeginFrame()` / `Close()`.

## 3D pixel-art rendering and stylized post passes (`PixelatedPass`, `HalftonePass`, `DotScreenPass`, `GlitchPass`)

For retro 3D pixel-art pipelines and print/glitch post-processing inside `PostComposer` or standalone encoders, `render3d` provides a texel-snapped low-resolution edge-shading pass and three WGSL stylized `PostPass` stages (#4310):

- **3D pixel-art pipeline (`PixelatedPass` / `RenderPixelatedPass`)**: allocates integer-divided low-resolution color (`RGBA8Unorm` or `RGBA16Float`), depth (`Depth32Float`, supporting standard-Z, finite `ReversedZ`, infinite `ReversedZ` with `Far = +Inf`, and negative orthographic `Near`), and optional view-space normal targets (`lowW = max(1, displayW / PixelSize)`, `lowH = max(1, displayH / PixelSize)`). Pair `BeginColorPass` / `BeginNormalPass` and `Composite` (or `PostComposer` execution via `Execute`) with `SnapOrthoCameraToTexels`, `SnapPerspectiveCameraToTexels`, `TexelSnappedCamera`, `TexelSnappedCameraAt`, and `TexelSnappedView` to eliminate sub-pixel edge crawling ("pixel swimming") while optionally scrolling the display quad by the returned fractional sub-texel offset (`SetSubTexelOffset`). `DepthEdgeStrength` darkens outer foreground silhouettes (rejecting smooth tilted planes), `NormalEdgeStrength` highlights convex 1-texel normal creases (suppressing concave corners, preserving smooth G-buffer normals, and reconstructing view-space normals from depth when `EnableNormalTarget` is false), and final upscaling uses crisp `FilterNearest` with single-gamma sRGB swapchain handling.
- **Stylized `PostPass` stages (`HalftonePass`, `DotScreenPass`, `GlitchPass`)**:
  - `HalftonePass` (`HalftoneConfig`) renders rotated RGB, 4-channel subtractive CMYK rosette, or monochrome `Greyscale` halftone screens with `HalftoneDot`, `HalftoneEllipse`, `HalftoneLine`, and `HalftoneSquare` primitives, deterministic per-cell `Scatter`, and `Linear` / `Multiply` / `Add` / `Lighter` / `Darker` blending.
  - `DotScreenPass` (`DotScreenConfig`) renders a classic angled monochrome halftone dot screen (`Center`, `Angle`, `Scale`, `Intensity`).
  - `GlitchPass` (`GlitchConfig`) applies deterministic seeded horizontal block displacement, RGB chromatic channel separation, and scanline/static noise modulation with `Trigger` and `Wild` burst modes (`UseContextFrame` tracks `PostContext.FrameIndex` and `Camera.Time`).
- **Lifecycle and zero steady-state allocations**: all four passes implement `PostPass` (`PostColorSpaceInherit`, working before or after `ToneMapPass` and targeting `FormatRGBA8UnormSRGB` without double-gamma), expose standalone `Apply` helpers, use dynamic-offset uniform rings reset in `BeginFrame()`, perform transactional `Resize` / `SetPixelSize` with deferred retirement, and track all GPU allocations under `"post_pixelated"`, `"post_halftone"`, `"post_dot_screen"`, and `"post_glitch"` in `render3d.Resources()` with zero leaks on `Close()` or owning `*core.Scope` disposal.

## GPU 3D lines, edge/wireframe extraction, and glTF line primitives (`LineMesh`, `LinePipeline`, `FatLinePipeline`)

For depth-tested 3D CAD schematics, wireframes, paths, laser beams, and glTF curve assets, `render3d` provides retained GPU line buffers, two portable GPU line pipelines, and mesh edge/wireframe extractors, integrated directly into `scenemodel` (#4256):

- **Line geometry (`LineMesh`, `GPULineMesh`)**: supports `LineModeSegments` (`TopologyLineList`), `LineModeStrip` (`TopologyLineStrip`), and `LineModeLoop` (closed polyline with exact closing-segment arc length), with required `Positions`, optional sRGB `Colors` or linear `LinearColors`, optional cumulative arc-length `Distances` (populated by `ComputeLineDistances()`), and optional `Indices`. `UploadLineMesh` uploads both 1 px vertex/index buffers and a 64-byte-per-segment instance buffer (`FatLineInstanceStride`) tracked in `render3d.Resources()` under `"lines"` with `Retained` device-loss support.
- **1 px `LinePipeline` and portable screen-space `FatLinePipeline`**:
  - `LinePipeline` draws depth-tested 1 px hardware lines (`TopologyLineList` / `TopologyLineStrip`) with standard-Z and `ReversedZ` depth testing, per-vertex linear color interpolation, tint & opacity, optional alpha cutoff/blending, single-gamma `targetFormat.IsSRGB()` handling, and cumulative arc-length dashing (`DashSize`, `GapSize`, `DashOffset`, `DashScale`).
  - `FatLinePipeline` expands each segment instance into a screen-space quad in the vertex shader (portable across WebGPU, Metal, Vulkan, D3D12, GLES3, and `SoftwareRenderer`) with clip-space near-plane clipping before perspective divide, zero-length segment guards, constant pixel width (`WorldUnits: false`) or perspective world-unit width (`WorldUnits: true`), SDF anti-aliased edges, `LineCapRound` / `LineCapButt` / `LineCapSquare` caps (round caps form clean joins at shared vertices), and perspective-correct 3D arc-length dashes. Both pipelines use dynamic-offset uniform rings with deferred retirement on `BeginFrame()` / `Close()`.
- **Mesh extraction and glTF integration**: `ExtractEdges(m, creaseAngle)` welds coincident vertex positions across split normals and emits boundary, crease (`angle > creaseAngle`), and non-manifold edges (yielding exact 12 edges on a 24-vertex cube at 15 degrees without coplanar face diagonals); `ExtractWireframe(m)` emits deduplicated unique triangle edges. `scenemodel.Build` ingests glTF `ModeLines`, `ModeLineStrip`, and `ModeLineLoop` primitives into `Built.Lines`, and `scenemodel.Renderer` draws them depth-tested with node transforms, visibility, viewport/scissor clipping, and `AlphaMode`.

## MatCap, portable wireframe, and per-material Normal/Depth shading (`MatcapPipeline`, `WireframePipeline`)

For zero-light sculpting/stylized previews, portable cross-backend wireframes without hardware `PolygonModeLine`, and per-object Normal/Depth inspection inside a lit scene (#4267):

- **Spherical MatCap shading (`MatcapMaterial`, `MatcapPipeline`)**: maps perspective-accurate view-space normals to a spherical MatCap texture (`Texture`, falling back to an internal 1×1 white texture when nil) via an orthonormal view-ray basis with a pole guard (`|viewDir.y| > 0.999`) matching Three.js `MeshMatcapMaterial`, multiplied by linear RGBA `Color` tint/opacity with `AlphaOpaque` / `AlphaMask` / `AlphaBlend` modes, optional tangent-space `NormalMap` perturbation (`NormalScale`, `DrawWithTangents` / `UploadMatcapTangents`), and `front_facing` normal flipping when `DoubleSided`. Exported CPU reference helpers (`EvaluateMatcapUV`, `PerturbMatcapNormal`, `ShadeMatcapCPU`) match the WGSL math for deterministic verification.
- **Portable barycentric wireframe (`WireframeMaterial`, `WireframePipeline`, `BuildWireframeMesh`, `UploadWireframeMesh`)**: expands any indexed or non-indexed `Mesh` into per-corner barycentric triangles (`WireframeVertexLayout`) and smooths edges in the fragment shader via `fwidth(bary)` with an automatic barycentric fallback when screen-space derivatives are zero (such as `gpu.NewSoftwareRenderer`). Supports `LineWidth` (pixels), `Color` (edge RGBA), optional `FillColor` / `FillOpacity` (`0` = transparent wireframe-only discarding interior pixels; `> 0` = filled interior plus crisp wireframe edges), `DoubleSided`, `DepthWrite`, `NoDepthTest`, standard-Z and `ReversedZ`, and single-gamma output on sRGB targets.
- **Per-material shading overrides in `scenemodel.Material`**: set `Shading` to `MaterialShadingMatcap` (with `Matcap` or `MatcapImage`), `MaterialShadingNormal`, or `MaterialShadingDepth`, or set `Wireframe: true` (`WireframeColor`, `WireframeWidth`) on any part in a lit scene to shade it independently of surrounding PBR objects. `scenemodel.Renderer` lazily caches per-material pipelines keyed on target format (`colorFormatFor`), MSAA sample count (`sampleCountFor`), HDR/bloom linear output, blend, culling, and depth state, forwards `BeginFrame()` to all cached MatCap and wireframe pipelines, honors `SetViewportRect`/`SetScissorRect`, `RenderOrder`, `SkipFrustumCull`, and `LayerMask`, and releases all GPU resources cleanly in `Close()`.


## GPU-native cubemap capture, GPU PMREM, and studio IBL (`CubeRenderTarget`, `CubeCamera`, `GPUPMREMGenerator`, `StudioEnvironmentHDRCubemap`)

For real-time environment reflections, dynamic time-of-day IBL, and zero-asset PBR look-dev without CPU readback stalls, `render3d` and `scenemodel` provide GPU-native cubemap rendering, fragment-shader GGX PMREM prefiltering, and a procedural studio environment (#4268):

- **GPU cubemap target and 6-face camera (`CubeRenderTarget`, `CubeCamera`)**: `CubeRenderTarget` allocates a 6-layer `gpu.DimCube` color texture (`FormatRGBA16Float`, `FormatRGBA8Unorm`, or `FormatRGBA8UnormSRGB`, with configurable `MipLevels`) plus an optional shared square depth attachment (`Depth24Plus`, `Depth24PlusStencil8`, or `Depth32Float`, supporting both forward-Z and `ReversedZ`), rendering directly into each cubemap `ArrayLayer` / `MipLevel` inside a single command encoder with zero `ReadTexture` stalls. `GPUCubemap()` exposes a non-owning `*GPUCubemap` view for `SkyboxPipeline`, `GPUIBLBuffer`, `ProbeIBLUniform`, and `GPUPMREMGenerator` whose `Close()` is a safe no-op. `CubeCamera` manages the six 90-degree face matrices matching `ProbeFaceViewProj` (preserving `FrontCCW` + `CullBack` winding with a GPU-native lossless vertical flip into each cubemap layer on capture), supporting both full 6-face capture (`Update` / `CaptureAll`) and 1-face-per-frame amortization (`UpdateNextFace` / `CaptureFaces`).
- **Portable GPU PMREM prefiltering (`GPUPMREMGenerator`)**: executes a fragment-shader Karis GGX importance-sampling pass across every `(face, mip)` slice via `gpu.ColorAttachment{MipLevel, ArrayLayer}` (compatible with compute-free WebGL 2 / GLES 3.0, Metal, Vulkan, D3D12, WebGPU, and software backends), backed by a growable dynamic-offset uniform ring buffer reset in `BeginFrame()`. Supports full prefiltering (`Prefilter`), single-slice prefiltering (`PrefilterSlice`), amortized incremental sweeps (`PrefilterNext`), in-place source updates (`UpdateGPUCubemapHDR`), and lightweight L2 SH irradiance helpers (`IrradianceSHFromFaceAverages`, `ReadIrradianceSH`). In `scenemodel`, `SkyDoc.Update` (`"automatic"`, `"incremental"`, `"everyFrame"`) drives live GPU PMREM updates via `Renderer.RecordSkyIBL` (called automatically by `Renderer.RecordScene`), and `scenemodel.BakeReflectionProbeGPU` bakes and prefilters local reflection probes on the GPU with zero `ReadTexture` stalls.
- **Procedural studio softbox environment (`StudioEnvironmentHDRCubemap`, `sky.kind: studio`)**: ray-intersects an enclosed neutral cyclorama room with an overhead warm-white key softbox, warm side key panel, cool fill panel, and back rim strip to generate a deterministic, asset-free HDR cubemap (`StudioEnvironmentHDRCubemapRotated` for rotated setups), exposed in scene YAML as `sky.kind: studio` (defaulting `iblIntensity` to `1`). All GPU allocations are tracked in `render3d.Resources()` under `"cube_rt"` and `"gpu_pmrem"` with deferred retirement on `Resize` / `BeginFrame()` and zero leaks on `Close()` or owning `*core.Scope` disposal.

## 3D point clouds and glTF `ModePoints` (`PointCloud`, `PointsMaterial`, `PointsPipeline`)

For LiDAR scans, photogrammetry, starfields, scientific plots, and glTF/PCD/PLY `ModePoints` assets, `render3d` provides compact GPU point-cloud buffers and a portable camera-aligned quad-expansion pipeline integrated directly into `scenemodel` (#4257):

- **Point dataset and GPU buffer (`PointCloud`, `GPUPointCloud`)**: stores required `Positions` with optional sRGB `Colors` or linear `LinearColors` and optional per-point `Sizes` multipliers, plus `Bounds()` and `Validate()`. `UploadPointCloud` packs each point into 32 bytes (`PointCloudStride`) tracked in `render3d.Resources()` under `"point_cloud"` with `Retained` device-loss support; `GPUPointCloud.Update` writes in place when the new point count fits within capacity and reallocates on growth.
- **Shading, sizing, and pipelines (`PointsMaterial`, `PointsPipeline`)**: expands each point via an instanced 4-vertex camera-aligned quad (portable across WebGPU, Metal, Vulkan, D3D12, GLES3, and `SoftwareRenderer`) supporting constant pixel size (`SizeAttenuation: false`) and perspective world-space sizing (`SizeAttenuation: true`), per-point color/size multiplication, crisp or soft-edged `CircleDisc` cutouts, textured `AlphaOpaque` / `AlphaMask` (`AlphaCutoff`) / `AlphaBlend` sprites, standard-Z and `ReversedZ` depth testing, single-gamma `colorFmt.IsSRGB()` handling, dynamic-offset uniform rings with `BeginFrame()` deferred retirement, and an automatic 1 px `gpu.TopologyPointList` fast path when unattenuated, untextured, non-circular, and `Size <= 1`.
- **glTF `ModePoints` integration**: `scenemodel.Build` ingests glTF `ModePoints` primitives (`POSITION`, optional VEC3/VEC4 `COLOR_0`, optional scalar `_RADIUS` or `_SIZE`, indices, `BaseColor`, `BaseColorTexture`, `AlphaMode`, and `AlphaCutoff`) into `Built.PointClouds`, and `scenemodel.Renderer` draws them depth-tested with node transforms, visibility, dynamic `Add`/`Remove`, and `BeginFrame()`/`Close()` lifecycle management. `_RADIUS` (Blender / headless-kiln convention, taking precedence over `_SIZE`) stores object-space point radii converted to diameters (`2 * radius`) in `Cloud.Sizes` with `Size: 1` and `SizeAttenuation: true`; `_SIZE` stores per-point multipliers applied to `DefaultPointSize` with `SizeAttenuation: false`. Non-finite or negative values clamp to `0`, and non-scalar accessors or count mismatches with `POSITION` fail the build (#4868).

## Per-slot UV transforms, `TEXCOORD_1`, and surface maps (`MaterialSlotUVs`, `SurfaceMapRenderer`)

For glTF assets with rotated or per-slot `KHR_texture_transform` channels, dual UV sets (`TEXCOORD_0` / `TEXCOORD_1`), and extended surface maps, `render3d` extends `UVTransform` and `Material` with a lazy-variant GPU pipeline and CPU reference evaluator wired into `scenemodel` (#4265):

- **Extended `UVTransform` and per-slot `SlotUVs`**: `UVTransform` adds `Rotation` (radians, glTF `KHR_texture_transform` counter-clockwise convention in top-left UV space) and `Center` (pivot, defaulting to `(0, 0)`), with `TransformUV`, `Affine2x3` (`T(Offset) * T(Center) * R(Rotation) * S(Scale) * T(-Center)`), `Matrix3`, `UVTransformFromGLTF`, and `TextureUV` (`Transform` + `UVSet` `0` or `1`). `Material.SlotUVs` (`MaterialSlotUVs`) configures independent transforms and UV channels for BaseColor, MetallicRoughness, Normal, Occlusion, Emissive, Alpha, Bump, Displacement, Detail, and FlowMap slots without mutating `Mesh.UVs`; `UploadUV2Buffer` uploads `Mesh.UV2s` into a secondary vertex buffer (`UV2VertexLayout`).
- **Surface maps and lazy WGSL variants (`SurfaceMapRenderer`, `SurfaceMapWGSL`, `EvaluateSurfaceMaterial`)**: supports separate grayscale `AlphaMap` (multiplied into final alpha independently of `BaseColorTexture.A` for `AlphaMask` and `AlphaBlend`), screen-space derivative `BumpMap` + `BumpScale` (Mikkelsen surface-gradient perturbation via `dpdx`/`dpdy`, guarded against zero derivatives), vertex-stage `DisplacementMap` + `DisplacementScale` + `DisplacementBias` (sampled via `textureSampleLevel(..., 0.0)` along `localNormal` before MVP projection), `DetailFeature` (`Albedo`, RNM `Normal`, `Mask`, `UVSet`, `Blend`, `DetailNormalScale`), `AnisotropyFeature.FlowMap` (RG `[0, 1] -> [-1, 1]` tangent-plane rotation), and per-material `EnvMap` + `EnvMapRotation` (`EnvMapRotationY`) + `EnvMapIntensity` overriding scene IBL. Shaders compile lazily per active `SurfaceMapFeatureFlags` bitmask (staying within 16 textures/samplers per stage and `< 65,536` WGSL bytes) with dynamic-offset uniform rings, deferred retirement on `BeginFrame()` / `Close()`, single-gamma `targetFormat.IsSRGB()` handling, Standard-Z and `ReversedZ`, and `Retained` recovery; `DisplaceVertex`, `PerturbBumpNormal`, `BlendDetailAlbedo`, `BlendDetailNormalRNM`, `ApplyFlowMapTangent`, and `EvaluateSurfaceMaterial` provide exact CPU parity.
- **`scenemodel` glTF & renderer integration**: `scenemodel.Build` preserves per-slot `KHR_texture_transform` and `TEXCOORD_0` / `TEXCOORD_1` directly on `scenemodel.Material.SlotUVs` and `Mesh.UV2s` without destructive UV baking, and those of the extension maps (clear coat, transmission, thickness, sheen, subsurface, specular, iridescence and anisotropy) on `scenemodel.Material.LobeUVs`. `scenemodel.Renderer` samples each map at its own UV set and through its own transform on the standard path, with shadows, lobes, decals and SSAO, through shader variants it compiles the first time a material needs them; a skinned part with such maps is skinned on the CPU. Only a lit part with an extended surface map takes the surface-map path. A material whose maps read a set above `TEXCOORD_1` gets the sets it reads as the mesh's first two, `Mesh.UVs` and `Mesh.UV2s`, and the others after them; of three or more distinct sets, the maps off those two read the first.

## Arbitrary world-space clipping planes (`ClipPlane`, `ClipPlanes`, `GPUClipPlanes`)

For architectural cutaways, CAD cross-sections, medical/interior inspection, and portal slicing without modifying mesh geometry, `render3d` and `scenemodel` support up to `MaxClipPlanes` (8) arbitrary world-space clipping planes (#4263):

- **Plane math, union/intersection modes, and CPU parity (`ClipPlane`, `ClipPlanes`)**: each `ClipPlane` (`Normal`, `Distance`, constructed via `NewClipPlane` or `ClipPlaneFromPointNormal`) discards fragments satisfying `dot(worldPos, Normal) + Distance < 0` and keeps boundary points (`== 0`). `ClipPlanes` supports union mode (`Intersection: false`, default: discard if any active plane clips) and intersection mode (`Intersection: true`: discard only if all active planes clip), sanitizing zero-length/non-finite normals and truncating beyond 8 planes (`Sanitized`, `ShouldClip`, `EvaluateMaterial`, `EvaluateOpticalMaterial`, `EvaluateUnlitAt`).
- **`render3d` pipelines and shadow clipping (`GPUClipPlanes`, `ShadowCutout`)**: `NewGPUClipPlanes` uploads a 144-byte `ClipPlanesUniform` bound via `ClipPlanesLayout` on `MaterialPipelineOptions`, `ExtendedMaterialPipelineOptions`, `OpticalMaterialPipelineOptions`, `LitPBRPipelineOptions`, `UnlitPipelineOptions`, and `ToonPipelineOptions` with zero extra shader variants when `ClipPlanesLayout` is nil. Setting `ClipPlanes` / `SecondaryClipPlanes` on `ShadowCutout` clips directional, cascaded, spot, spot-atlas, and point shadow casters in the fragment stage (`DrawCutoutCaster`), while unclipped casters stay on the vertex-only depth path.
- **Global and per-material clipping in `scenemodel.Renderer`**: call `Renderer.SetClipPlanes` (`ClipPlanes`, applied on the next `Prepare` / `PrepareScene`) for global world-space planes and optionally set `Material.ClipPlanes` on individual parts; both sets evaluate independently so global intersection and local union rules compose cleanly across PBR, extended/feature PBR, unlit, toon, MToon, transmissive, GPU-skinned, inverted-hull outline, SSAO depth prepass, SSR G-buffer, and auxiliary (`ShadingNormal`/`ShadingDepth`/`ShadingObjectID`) passes without adding any sampled textures or samplers. Clipped shader variants and per-part clip uniform buffers are created lazily only when clipping is active (zero overhead when inactive); setting `ClipShadows: true` routes static and CPU-skinned clipped shadow casters through the cutout shadow pass so light enters sliced interiors, while `ClipShadows: false` retains full unclipped shadows. Baked-lightmap parts, `MaterialShadingMatcap`, `Wireframe: true`, custom `.wgsl`/`.kage` shaders, terrain/foliage, and GPU-skinned shadow casters are not clipped.

## Shadow catcher, per-object `ReceiveShadow`, and orthographic ground `ContactShadows`

For AR/3D-over-2D compositing, stylized props, and IBL-only studio turntables without directional lights, `render3d`, `sceneformat`, and `scenemodel` provide per-object shadow-reception opt-out, a transparent shadow-catcher material, and an orthographic ground contact-shadow pass (#4269):

- **Per-object `ReceiveShadow` toggle (`NoReceiveShadow`, `ObjectDoc.ReceiveShadow`)**: opt-out bit `VisibilityNoReceiveShadowBit` (`1 << 18`) in `PBRDrawUniform.visibility.y` and `MaterialUniforms`, exposed on `PBRMaterial`, `PBRDrawUniform`, `Material`, `DrawItem`, `scenemodel.Material`/`Part`/`Drawable`, and `sceneformat.ObjectDoc.ReceiveShadow *bool` (v4 YAML `receiveShadow`, defaulting to `true` with lossless round-trip and 3-way merge). Setting `NoReceiveShadow: true` (or `receiveShadow: false`) skips directional/CSM, spot, and point shadow-map evaluation on mesh drawables while keeping direct lighting, IBL, and shadow casting independent (terrain chunks always receive shadows).
- **Transparent shadow catcher (`ShadowCatcherMaterial`, `ShadowCatcherPipeline`, `ShadowCatcherWGSL`)**: outputs `vec4(ShadowColor, (1 - combinedVisibility) * ShadowOpacity)` from any active combination of directional/CSM, spot/spot-atlas, and point shadow maps — alpha `0` in fully lit regions and smoothly darkened in shadows over transparent or skybox backdrops. Set `scenemodel.Material.ShadowCatcher: true` (with `ShadowColor` and `ShadowOpacity`) to use it directly inside `scenemodel.Renderer`.
- **Orthographic ground contact shadows (`ContactShadowPass`, `ContactShadowConfig`)**: renders an upward-looking orthographic depth map within `Far` above `Center.Y`, converts depth to height-attenuated shadow alpha (`Darkness`), applies a separable Gaussian blur ping-pong pass (`Blur`), and projects a soft alpha-blended ground quad (`Opacity`, `Color`, `DepthBias`) into the main pass. Supports both one-shot/framed static bakes (`Static: true` / `Frames`, refreshed via `Invalidate` / `Bake`) and dynamic per-frame updates, integrated into `scenemodel.Renderer` via `SetContactShadows`, `InvalidateContactShadows`, `BakeContactShadows`, `RecordContactShadows`, and `DrawContactShadows`. All GPU resources use dynamic-offset uniform rings reset in `BeginFrame()`, deferred retirement, and zero leaks on `Close()`.

## Per-material pipeline and render state (`PipelineRenderState`, `StencilState`, `BlendPreset`)

For portals, non-rectangular mirrors, X-ray cutaway masks, shadow volumes, hardware decal depth biasing, premultiplied/subtractive VFX, low-poly flat shading, and exact-color surfaces unaffected by fog or tone mapping, `render3d`, `scenemodel`, and `resource` expose full per-material pipeline and shading state (#4262):

- **Reusable `render3d.PipelineRenderState`**: configures `ColorWriteMask` / `NoColorWrite` (zero defaults to `gpu.ColorWriteAll`; `NoColorWrite` or `gpu.ColorWriteNone` disables all color writes), `Blend *gpu.BlendState` or `BlendPreset` (`Normal`, `Add`, `Multiply`, `Screen`, `PremultipliedAlpha`, `Subtractive`) + `BlendConstant`, `DepthCompare`, `DepthWrite`, hardware `DepthBias` / `DepthBiasSlopeScale` / `DepthBiasClamp`, and full `StencilState` (`Front`, `Back`, `ReadMask`, `WriteMask`, `Reference`). Wired into `MaterialPipelineOptions`, `ExtendedMaterialPipelineOptions`, `LitPBRPipelineOptions`, `CustomShaderDesc` (automatically emitting `SetStencilReference` / `SetBlendConstant` in `CustomMaterial.Bind`), and `scenemodel.Material` (lazily caching specialized pipelines on first use with zero extra compilation when default, and releasing all cached pipelines in `Renderer.Close()`). `StencilFeature.MaskRenderState` and `StencilFeature.PassRenderState` wire `StencilOutline` and `StencilXRay` directly into `PipelineRenderState`.
- **Per-material shading flags (`NoFog`, `NoToneMap`, `FlatShading`, `Dithering`)**: exposed on `render3d.Material`, `render3d.PBRMaterial` / `PBRDrawUniform`, `scenemodel.Material`, and `resource.Material` YAML (`noFog`, `noToneMap`, `flatShading`, `dithering`). `NoFog` skips `apply_fog`, `NoToneMap` skips tone mapping while preserving exact sRGB/linear encoding, `FlatShading` derives geometric face normals from `dpdx`/`dpdy(world_pos)` with a safe fallback when derivatives are degenerate, and `Dithering` applies 8-bit Interleaved Gradient Noise output debanding.

