# Agent Note: Sheen and subsurface from material files and glTF

Status: implemented

## Problem

Velvet, feathers, fur, skin, wax and fruit read as plastic: material files, `scenemodel.Material` and the forward renderer had no sheen or subsurface inputs, and glTF assets lost `KHR_materials_sheen`, `KHR_materials_diffuse_transmission` and `KHR_materials_volume` on import (#3903).

## Decision

- **Format**: `sheen: {color, strength, roughness}` (white, 1 and 0.5 when unset; the strength mirrors Blender's sheen weight) and `subsurface: {amount, color, radius}` (white when unset; `radius` in scene units, 0 for a thin surface). Both are refused alongside `shader`, cloned, and merged field by field on hot reload like `backlight`.
- **Uniform**: `render3d.MaterialLobeUniform` (48 bytes) is separate from `MaterialFeatureUniform`, whose size constant stays 32 so the change is additive. `scenemodel` binds the two back to back as one 80-byte `SceneMaterialFeatures` block in the existing feature variant, so a part with sheen or subsurface takes the rim/backlight/anisotropy pipelines and default parts keep `ShaderWGSL` and `PBRDrawUniform`.
- **WGSL**: `MaterialFeaturesWGSL` and `ClusteredFeaturesWGSL` gain `_lobes` variants taking `sheen`, `subsurface` and `ss_wrap`; the unsuffixed functions now call them with both lobes off, so other includers keep their signatures. `scenemodel` strips the unsuffixed wrappers. Backlight and subsurface share one per-light `material_extra_diffuse` term; with both lobes zero they add nothing, and the rim, backlight and anisotropy goldens did not move.
- **Sheen**: the glTF Charlie distribution with Neubelt (Ashikhmin) visibility, and the base layer scaled by `1 - max(sheenColor) * max(E(N·V), E(N·L))`, with `E` three.js's curve fit of the Charlie albedo. Ambient light gets `E(N·V)` of sheen.
- **Subsurface**: `amount` of the diffuse is taken from Lambert and returned tinted by `color` per light: through the back of a thin surface (`radius: 0`) as glTF diffuse transmission, or by energy-conserving wrap `max(N·L + w, 0) / (1 + w)^2` with a fixed `w = 0.5` on a solid one. Ambient keeps its energy, tinted by `1 - amount + amount * color`.
- **Image-based and area light**: `evaluate_probe_ibl_lobes` (`EvaluateProbeIBLLobes`) treats probe IBL as the ambient term is treated, with the SH irradiance in place of the ambient color: sheen scales the result by `1 - max(sheen) * E(N·V)` and adds `sheen * E(N·V) * irradiance / pi`, and subsurface moves `amount` of the diffuse into a tinted term that reads the irradiance at `-N` for a thin surface, so leaves catch the sky behind them. An area light keeps its exact form factor and representative-point specular for the base, with its base color scaled by `1 - amount * (1 - metallic)` (exact for dielectrics), and adds sheen and subsurface as light from the rectangle's center over its solid angle `area * cos / d^2`, which lets a thin surface catch an area light behind it; that is approximate for a light large or near against its distance, where the clipped form factor would differ. The two functions take the normal-mapped feature variants past 64 KiB, which NSGo v0.6.0 compiles since pipeline shaders may reach 256 KiB (nsgo#3308).
- **glTF import**: sheen color and roughness factors become `Sheen`; diffuse transmission factor and color become `Subsurface`, whose `Radius` is the volume's `attenuationDistance` when the volume has thickness (its `thicknessFactor` when the distance is the unbounded default) and 0 otherwise. The extensions' textures are parsed into `gltf.Material` but not sampled.
- **glTF export**: `ExportGLB` writes `KHR_materials_sheen` and `KHR_materials_diffuse_transmission`, and for a solid subsurface also `KHR_materials_volume` with `thicknessFactor` and `attenuationDistance` both the radius, the form import reads back as that radius.
- **Path tracer**: `lightbake.Material` carries `Sheen` and `Subsurface` (left off transmissive and toon parts, as the rasterizer leaves them). Sheen comes through `render3d.EvaluatePBR` and is sampled with the diffuse lobe. Subsurface is a lobe of its own with the rasterizer's per-light weight; `subsurfaceTerm / pi` integrates to 1 over the sphere for both the thin back-face cosine and the solid wrap, so it is also the lobe's sampling density, and light sampling, BSDF sampling and MIS weigh the subsurface and reflection lobes together where a solid wrap overlaps them. Shadow rays and sampled rays leave from the side of the surface their direction is on. Normal-mapped sheen and subsurface materials shade with the bent normal instead of the microsurface, which splits only the diffuse and glossy lobes.

## Alternatives considered

- **Scale the wrap by `radius` times curvature from `dpdx`/`dpdy` of the normal**: the physically meaningful use of `radius` (pre-integrated scattering wraps by scatter distance over curvature radius), and it was implemented first. NSGo's software rasterizer evaluates derivatives as zero (nsgo#2334), so software and hardware renders would differ; a curvature vertex attribute would touch every mesh path for one optional lobe.
- **Grow `MaterialFeatureUniform` to 80 bytes**: one struct and one encoder, but changing `MaterialFeatureUniformSize` is an incompatible API change for `apidiff`.
- **Change the existing WGSL function signatures**: no wrappers to strip, but every shader that includes `MaterialFeaturesWGSL` outside this repository would stop compiling.

## Consequences

- **Benefits**: the GlamVelvetSofa fabric and any Blender export with sheen or diffuse transmission import their values; a material file can match Blender's sheen weight and subsurface weight directly.
- **Costs and known limits**: `radius` only switches thin against solid in both renderers. In the path tracer the solid mesh blocks the shadow rays toward light below its surface, so the wrap past the terminator shows only where the raster pass's light casts no shadow. Sheen, diffuse transmission and thickness textures are not sampled; those are tracked on #3903.

## Verification

- `go tool nsgo test ./pkg/scenemodel -- -run 'Sheen|Subsurface|MaterialFeature'`: goldens `material_sheen` and `material_subsurface` on the GPU view (full and NoGPUCompute) with CPU `ShadePoint` parity, the software renderer differing from the plain material, and the existing rim, backlight and anisotropy goldens unchanged.
- `go tool nsgo test ./pkg/render3d ./pkg/resource ./pkg/gltf ./pkg/sceneformat` and `go run ./tools/gameschema -check`.
- `go tool nsgo test ./pkg/render3d/lightbake -- -run 'SheenAndSubsurface|SubsurfaceScatter|MaterialsMatchRasterizer'`: direct light on a plane matches `render3d.ShadePoint` within 1e-4 for sheen and for thin and solid subsurface lit from above and below, the subsurface lobe's sampling integrates the same light as `evalCos` over the sphere, and sheen and solid subsurface spheres match the rasterizer within 1%.
- `TestExportGLBSheenAndSubsurfaceRoundTrip`: the solid subsurface rebuilds with its radius.
- `go tool nsgo test ./pkg/render3d -- -run 'ProbeIBLLobes|ClusterLightLobes'`: `evaluate_probe_ibl_lobes` on the software GPU matches `EvaluateProbeIBLLobes` within 2/255 for each lobe, and the clustered CPU reference shades a point light's lobes as `ShadePoint` does.
- `go tool nsgo test ./pkg/scenemodel -- -run MaterialLobesUnderAreaLightAndIBL`: sheen, solid and thin subsurface spheres under an area light in front or behind match `ShadeClusteredPoint` on the GPU view (full and NoGPUCompute), and each lobe changes a sphere under image-based light alone.
