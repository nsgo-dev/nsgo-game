# Agent Note: Light and shadow linking in RenderCamera

Status: implemented

## Problem

Scene lights carry `lightMask` and `shadowMask`, which the rasterizer matches against render layers, but `RenderCamera` lit and shadowed every surface from every light, so a scene that uses them looked different path traced (#4614).

## Decision

`lightbake.StaticLight` carries `LightMask` and `ShadowMask` and `StaticMesh` carries `Layer`, with the rasterizer's zero values (`render3d.LightMatchesLayer`). `newLightLinks` in `pkg/render3d/lightbake/light_linking.go` resolves them once per render and returns nil when no mask leaves out a mesh; every hook then takes the path it took before, so scenes without masks keep their bytes, random numbers and GPU batches.

- **Which surface a light lights** is the one it reaches directly: the shaded surface for light sampling, the surface a path last scattered from for a sampled ray that reaches an area or sphere light, and the first mesh a caustic photon hits. Light seen through glass is therefore light on the glass, whose own layer decides, except where shadow rays carry it straight through.
- **What blocks a light** is the meshes in its shadow mask. Light sampling sees past the others, so a sampled ray must too, or the power heuristic would lose the share given to a ray that hit an ignored occluder. `lightsPast` looks for such lights once per sampled ray, from the point that sampled it, and `linkPath.skips` keeps the ordinary searches from adding them again.
- **Refracted rays** have no light sampling counterpart and see the scene as it is; looking past occluders would find the same light at both faces of a pane. When a path has only refracted, through glass the light ignores, since a surface whose shadow rays already carried that light, it skips the light, and a caustic photon that did the same stops at the next mesh, which shadow rays or that mesh's own photons light past the glass. Glass outside a shadow mask then passes the light once, not twice.
- **Caustics**: a photon toward a target passes meshes that do not block its light. A light that does not illuminate a glass mesh sends it no photons, and with `TransmissiveShadows` its straight shadow rays pass that glass instead.
- **GPU**: path rays are unaffected. Shadow rays of a light with an effective shadow mask are traced on the CPU, and one such light turns the `HardwareShading` batches off, as transmissive shadows do, because the shader traversal has one shadow flag per triangle. Light masks alone keep the batches, which never receive a skipped light.

Bakes and probes ignore the masks: #4614 covers `RenderCamera`, and a probe has no layer.

## Alternatives considered

- **Giving a light with a shadow mask full weight in light sampling** and never adding it from sampled rays: simpler, but a mirror would show such an area light only as noise, and a refracted ray would still need the rules above.
- **Layer bits in the GPU tree and the RayQuery instance masks**: keeps shadow rays on the GPU, but the instance mask has 8 bits, two of them in use, against 32 layers, and the fragment tree would need another word per triangle for every render.
- **Deciding light through glass by the receiving surface's layer**: closer to intuition for a window, but every path would have to carry the surfaces behind it, and light through several panes would still need a rule for which one counts.

## Consequences

- **Benefits**: rim lights, shadowless fills and occluders a key light ignores render as they do in the rasterizer, with area and sphere lights' reflections linked too.
- **Costs**: with an effective shadow mask, each sampled ray tests those lights apart and traces a shadow ray toward the ones it reaches. Linking is not physical: glass a light ignores both passes it whole and still reflects it.
- **Testing**: `light_linking_internal_test.go` checks each kind of light on two layers, occluders inside and outside the mask, light sampling against combined sampling, glass counted once, caustics, random-walk subsurface, byte-identical defaults, a scene whose masks leave out only a distant mesh against the unlinked render, workers, sample plans and both GPU backends; `light_linking_test.go` compares a scene file with the rasterizer.
