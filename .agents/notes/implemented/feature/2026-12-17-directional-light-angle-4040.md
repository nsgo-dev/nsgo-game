# Agent Note: Angular diameter for directional lights in traced shadows

Status: implemented

## Problem

A directional light had no angular size: the scene light doc, `render3d.DirectionalLight` and `lightbake.StaticLight` carried a direction only, and the lightmap tracer and `RenderCamera` traced one shadow ray toward it. Baked and path-traced sun shadows were therefore razor sharp at every distance, unlike Blender's Sun lamp (Angle, 0.526 degrees by default), whose shadows are sharp at contact and soft far from the occluder (#4040). `shadow.softness` cannot stand in: it is a fixed filter width in shadow-map texels.

## Decision

Scene lights of kind `directional` take `angle`, the full angular diameter in degrees in [0, 180], refused on other kinds. `lightbake.StaticLight.Angle` and `render3d.DirectionalLight.Angle` carry it in radians; the rasterizer ignores it.

In `pkg/render3d/lightbake`, `punctualLight` declines a directional light with `Angle > 0`, so `evalDirectLights`, which runs once per texel outside the sample loop, skips it. `sampleAreaLights`, which already runs once per sample, per path vertex and per probe bounce, handles it instead: `sampleSunLight` draws two numbers from the texel's stream and picks a direction uniformly by solid angle inside the cone, and one shadow ray is traced along it. `RenderCamera`'s direct lighting takes the same direction in its punctual branch, flushing a pending batch first as it does for area lights so the random sequence matches the unbatched path. The sun stays a delta-like light: no BSDF-sampled ray is weighted against it, which is accurate for small angles.

`angle: 0` and an absent field draw no extra random numbers and take the old code path, so lightmaps bake byte-identical, and `LightmapSceneHash` writes the angle only when it is non-zero, so existing bakes stay current. Probes keep the cone's axis for their direct SH term.

## Alternatives considered

- **Several shadow rays toward the cone inside `evalDirectLights`**: keeps the light out of the per-sample loop, but its sample count would be a second knob next to `Samples`, and the indirect path and probe bounces would still see a sharp sun.
- **Approximating with PCSS in the rasterizer as well**: the issue allows it, but it needs a blocker search pass in every shadow shader for a setting that only matters to bakes and previews today; left for a separate issue.

## Consequences

- **Benefits**: Blender-style soft sun shadows in lightmap bakes and `RenderCamera` renders; scenes without `angle` are untouched.
- **Costs**: a soft sun costs one shadow ray per sample rather than one per texel, and its shadows carry Monte Carlo noise at low sample counts. Rasterized shadows ignore the angle.
- **Testing**: `TestBakeSunAnglePenumbraGrowsWithDistance` bakes a wall on a floor and checks the 10-90% penumbra is texel-sharp at angle 0 and about two thirds of `distance * 2 * tan(angle / 2)` at 0.5, 1.5 and 3 m with angle 8; `TestBakeSunAngleDeterministic` bakes twice with one seed; `TestRenderCameraSunAngleSoftensShadowEdge` covers the camera path; the `sceneformat` tests cover parsing, validation, the hash and merging.
