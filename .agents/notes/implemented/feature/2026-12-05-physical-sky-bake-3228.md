# Agent Note: Physical sky bake at build time

Status: implemented

## Problem

`kind: physical` skies parsed and validated (see [Procedural and physical sky scene settings](../architecture/2026-11-29-sky-settings-1390.md)), but `scenemodel` drew nothing for them: the sky switch in `buildEnvironment` handled only color, gradient and HDR skies, so `Environment.SkyCubemap` stayed nil, no image-based lighting was computed and the scene rendered on the caller's clear color. Agents that author outdoor scenes as text and render them headless had no text-only way to get a sky that matches the scene's sun (#3228).

## Decision

`scenemodel.Build` bakes a physical sky once, on the CPU, after it has built the scene's objects, with `render3d.PhysicalSkyHDRCubemap`. The bake runs after the object walk rather than inside `buildEnvironment` because the sun is the first visible, enabled directional light in `Built.Lights`, and lights exist only once their objects are built. The sun shines from the direction opposite the light's forward axis, with the light's linear color times its intensity; a scene without a directional light gets a white sun of intensity 1, 45 degrees above the horizon toward -Z. Light directions are read in the scene's own frame, before the layers move under the caller's parent, so a failed bake leaves the parent untouched like every other build error.

The cubemap becomes `Environment.SkyCubemap`, which the renderer already draws as the skybox and which `lightbake` now samples as sky light, as it does for HDR skies. When the effective IBL intensity is above 0, `computeEnvIBL` turns it into spherical-harmonic irradiance and a prefiltered specular cubemap, like the gradient and HDR cases. `EnvironmentDoc.EffectiveIBLIntensity` defaults to 1 for physical skies as well as HDR skies, so an unset `iblIntensity` means the sky lights the scene; an explicit 0 still turns it off. The default only changed together with the bake: alone it would have switched on IBL that nothing produced and marked every physical-sky lightmap stale for no change in lighting.

The fields the bake reads are `rotation` (radians about X, Y and Z, composed Rz * Ry * Rx like an object's `rotX`, `rotY` and `rotZ`, turning the whole sky including the sun disk), `radianceSize` (the face size, 32 when 0, as for HDR skies) and `sunDiskScale` (0 hides the disk, 1 draws the real one). `top`, `horizonCurve` and `update` stay recorded only: the first two belong to the procedural sky and the bake runs once, so moving the sun later does not re-bake.

## Scattering model

`PhysicalSkyHDRCubemap` integrates single scattering, deterministic to the bit for fixed inputs. The planet, atmosphere and observer values below are `EarthAtmosphere()`, the default of a field [Configurable physical sky atmosphere](2026-12-21-physical-sky-atmosphere-4123.md) adds:

- Planet radius 6360 km, atmosphere top 6420 km, observer 1 m above the ground.
- Rayleigh scattering at sea level (5.802, 13.558, 33.1) x 1e-6 per meter for linear red, green and blue, scale height 8 km, phase 3/(16 pi) (1 + mu^2).
- Mie scattering 21e-6 per meter with extinction 21e-6 / 0.9, scale height 1.2 km, Henyey-Greenstein phase with g = 0.76.
- 16 view-ray and 8 light-ray samples, spaced by the square of the sample index so they crowd near the ray's start where the air is densest. Uniform spacing missed the thin Mie layer and was up to 22% below the reference integral at the zenith.
- The radiance is evaluated on a sky-view table of 64 elevations per hemisphere by 64 azimuths around the sun, spaced by the square of the index to resolve the horizon and the Mie forward peak, and bilinearly looked up per texel. The scattering cost is therefore fixed (about 8,000 integrals) whatever `radianceSize` is, and a 2048 face costs only the per-texel lookup.
- Rays that meet the ground end on a Lambertian ground of albedo `GroundColor` (0.2 grey from `scenemodel`), lit by the transmitted sun and by the sky approximated as pi times the zenith radiance seen from 1 m above the ground below the observer, then attenuated along the view ray.
- The sun disk has an angular radius of 0.2665 degrees times `SunDiskScale`, linear limb darkening with u = 0.6, and radiance 100 times `SunColor` times the view-ray transmittance. When the disk is smaller than a texel, its energy goes to the texel containing the sun instead, so it stays the brightest texel at every face size. The disk's total energy is under 1% of `SunColor`, so it adds a visible highlight to reflections without doubling the directional light that already lights the scene.

## Alternatives considered

- Land only the `EffectiveIBLIntensity` default first, as the first version of this pull request did. Its strongest argument is a small, reviewable change. Rejected because with no bake it switched on image-based lighting that nothing computed, told the editor and the lightmap hash that the lighting had changed when it had not, and would have closed #3228 with physical skies still drawing nothing.
- Evaluate the scattering integral for every texel directly. It is the simplest code and has no interpolation error, but its cost grows with the face size: a 2048 face would run about 25 million integrals of 128 density samples each at build time. The table keeps the cost fixed and stays within 6% of a 512 by 128 sample reference.
- A physically normalized sun disk, whose radiance is the sun's irradiance divided by the disk's solid angle. It is what a path tracer wants, but `computeEnvIBL` would then add the sun's full irradiance to the diffuse spherical harmonics a second time, unshadowed, on top of the directional light.
- Multiple scattering (as in Hillaire's sky-view method). It makes a brighter, more photographic daytime sky and a lit twilight, but needs extra precomputed tables; single scattering is what #3228 asked for and is the base those tables would build on.

## Consequences

- A physical sky draws, lights the scene through IBL by default and contributes sky light to baked lightmaps. Scenes with `kind: physical` and no explicit `iblIntensity` now render and bake differently, and the lightmap hash, which includes the effective IBL intensity, marks their old lightmaps stale.
- Building such a scene costs one table bake (a few hundred milliseconds on the race-enabled test build) plus `computeEnvIBL`.
- With single scattering only, the daytime sky is darker relative to sunlit surfaces than a photograph exposed for them would show, and it goes black when the sun sets. Moving the sun at run time, the `incremental` and `everyFrame` update modes and the procedural sky remain follow-ups.
- Tests: `pkg/render3d/physical_sky_test.go` covers the color behavior, the sun disk, determinism, rotation and invalid input; `physical_sky_internal_test.go` checks the bake against an independent high-sample integral within 6% at fixed directions and sun elevations; `pkg/scenemodel/physical_sky_test.go` covers the build path and renders golden images at noon and sunset under `testdata/golden/`.
