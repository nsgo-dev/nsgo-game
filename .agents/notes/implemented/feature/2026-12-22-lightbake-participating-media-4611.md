# Agent Note: Participating media in lightbake.RenderCamera

Status: implemented

## Problem

`RenderCamera` left out fog volumes and smoke domains without saying so: no extinction, no scattering, no shadows on the ground and no light from fire, although reference renders are most wanted where the rasterizer's single-scattering march is least accurate (#4611).

## Decision

- **`CameraRenderOptions.Volumes` opts in**; nil, or a scene without volumes, takes no new branch that draws a random number or changes a value, so output stays byte-identical. The option belongs to the render, like `Hair`: scene files already say everything about the media.
- **The rasterizer's volume rules are shared, not copied**: `render3d.FogVolume.Medium` exposes the shapes, falloff, fade, grid interpolation and fire ramp that `EvaluateRay` integrates, and `scenemodel.SmokeDomain.MediumVolume` gives the grid without filling the light cache the renderer owns, so concurrent traces only read the scene.
- **Extinction is gray**, one number for all channels, so a distance is drawn without spectral weighting. Constant and height-decaying extinction is inverted and integrated exactly; faded edges and grids use delta tracking for distances and ratio tracking for transmittance, against one majorant per volume.
- **Overlapping volumes each draw a collision and the nearest wins**, which is distributed as in a medium with the summed extinction, so every volume keeps its own method.
- **A collision ends the segment** before anything beyond it is counted: emitters, surface and sky are attenuated on average, and light sampling multiplies by a transmittance estimate, so both sides of multiple importance sampling estimate the same integral with the weights they had.
- **Fire is integrated along the segment up to the drawn collision**, at evenly spaced points under one random shift. It radiates per world unit whatever the smoke's density, as in the rasterizer, so collisions alone would miss clear flames.
- **A particle is lit by the code that lights hair** (`scatterLight`): both scatter to every side and have no surface to offset from.
- **Volume scatterings have their own budget** and do not use up surface bounces; light scattered up to `Bounces` times is complete. `DirectOnly` scatters once.
- **Scattering is normalized to conserve energy.** The rasterizer's phase function is 1 for isotropic fog, which makes its sunlit fog 4 pi times brighter; keeping that would break the white furnace and the weights against emissive surfaces.
- **Other options**: adaptive sampling, sample plans, filters, depth of field, hair, displacement and random-walk subsurface work unchanged. GPU options fall back to the CPU, since their shaders cast shadow rays through empty space. A particle samples lights as a hair fiber does, the light tree picking one per particle and weighing the ones its phase-sampled ray reaches by the particle's context; it is lit on the default layer for light links and sends diffuse rays for ray flags, and its scatterings count only against the volume budget. `Passes` and `LightGroups` do not record light scattered in volumes, so they are an error with volumes to trace. Caustic photons are dimmed by the volumes they cross, from the sun on, but not scattered, and volumes gather none, as hair does not.

## Alternatives considered

- **Environment fog as an unbounded homogeneous medium**: its transmittance to a sun or a sky at infinity is zero, so it would black out every outdoor scene, and linear and squared-exponential falloffs measure distance from the camera, which no medium can. `CameraRenderOptions.Fog` composites it over the view instead ([note](2026-12-24-lightbake-environment-fog-5022.md)).
- **Sampling points in fires as light sources**: less noise from small distant fires, but surfaces, microsurfaces, hair and particles would each need another light-sampling branch. Sampled directions already give the right mean.
- **Marching the grid cell by cell**: exact optical depth, but it visits every cell of mostly empty domains and does not generalize to faded edges.
- **Failing when volumes meet a GPU option**: it would cost callers a render over a speed preference.

## Consequences

- Fire and glowing fog light surfaces only through bounces, so not at a path's last surface nor with `DirectOnly`.
- Tinted glass filled with a volume absorbs along the way to each particle, but not the light of a fire inside the solid itself.
- A point light inside fog is noisy close to it, since distances are drawn by extinction alone.
- A volume without a closed form is tracked as if its longest path had an optical depth of at most ten thousand, which bounds the steps and is opaque all the same.
- `volumes_internal_test.go` and `volumes_test.go` cover the acceptance items: transmittance against numeric integration, the white furnace, analytic single scattering, light sampling against phase sampling, shadows, firelight, caustics, and determinism with every option above.
