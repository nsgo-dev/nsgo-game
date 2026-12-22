# Agent Note: Per-type bounce limits, clamps, glossy filter and caustic toggles in RenderCamera

Status: implemented

## Problem

`CameraRenderOptions` has one `Bounces` count for every kind of scattering and a fixed clamp after a diffuse bounce (#4623), so a glass-heavy scene pays for long diffuse paths and fireflies have no control. The issue also expects a stack of cutout cards to turn black at the default `Bounces`. It does not: `BVH.intersect` passes through alpha surfaces inside the traversal, without limit and without spending a bounce.

## Decision

The settings live in `pkg/render3d/lightbake/light_paths.go`. `rayTracer.paths` is nil when every setting is at its default, and `cameraRadiance` then runs the code it ran before.

- **Limits**: `Bounces` caps the whole path and each type caps its share, as in Cycles; a type above `Bounces`, or one combined with `DirectOnly`, is an error because it could not take effect. Reflection inside a solid counts as glossy and a subsurface exit as diffuse.
- **Exhausted lobes stay unbiased**: `directLight` gives part of each area light and emissive surface to BSDF-sampled directions through multiple importance sampling. When the sampled lobe has no bounces left, `exhaustedEmitters` still collects those emitters along the ray, and only them, before the path ends. When no lobe may continue, the vertex is treated like one at depth `Bounces`, where light sampling carries everything.
- **`TransparentBounces`**: 0 stays unlimited, since a fallback to `Bounces` would change default renders. A limit wraps the ray queries in `alphaBudget`, which counts crossings on the host for path, emitter and shadow rays with one shared allowance, so both sampling strategies see the same scene. In a scene with shadow flags the emitters along a path segment are gathered by a second ray, which is not charged again for the crossings the path ray already paid. Composited effect surfaces keep `maxEffectLayers`.
- **Clamps**: each term owns its limit. Direct light scattered at most once; emitters hit by the first sampled direction belong to it because light sampling estimates the same integral, and so does an unlit effect surface seen there. The clamp scales by luminance and keeps the hue. Zero keeps the old behavior of that term, and infinity means no limit, because a zero that disables the indirect clamp would change default renders.
- **`FilterGlossy`** follows Cycles: the smallest sampling density along the path sets a GGX alpha floor of `0.5 * sqrt(1 - pdf / FilterGlossy)`, applied to the material before its lobes are built, so evaluation, sampling and densities agree.
- **Caustic toggles** act on any vertex after a diffuse bounce. Dropped reflections also leave light sampling (`surface.dropGlossy`), otherwise the glossy vertex would keep half of the caustic.
- **GPU**: every setting works with `Hardware` and `HardwareShadows`. A `TransparentBounces` limit on a scene with alpha surfaces, and `DisableReflectiveCaustics`, light surfaces on the host instead of through `HardwareShading`, whose shader does neither.
- **Default bits on arm64**: Go fuses multiplications into additions and chooses which product of a sum to fuse from the order of values in the whole function, so an unrelated edit to `cameraRadiance` flipped that choice in the inlined `smithG1` and `Vec3.Dot` and changed the last bits of many renders. `smithG1Rounded` and `dotRounded` fix the choice with an explicit conversion, and helpers that would share products with the caller are marked `//go:noinline`.

## Alternatives considered

- **Give each type its own budget outside `Bounces`**: `TransmissionBounces: 20` alone would then do something, but explicit defaults would lengthen paths, and it departs from the Cycles panel the settings mirror.
- **Weight light sampling by the share of the lobes that may continue**: saves the extra ray of an exhausted lobe, but needs separate weights for a microsurface's closed-form and random-walk parts in every branch of `directLight` and in the lighting shader.
- **A second integrator for non-default settings**: trivially keeps default bits, but duplicates over 300 lines that every other tracer feature would have to edit twice.

## Consequences

- **Benefits**: glass depth, alpha depth and diffuse depth cost separately, and fireflies can be clamped, blurred or dropped at their source.
- **Costs**: limits, clamps, the filter and the toggles lose energy by design. A limited `TransparentBounces` adds a traversal per ray. Light sampled from emissive surfaces keeps its fixed limit of 32 per channel before the path's throughput. With `TransmissiveShadows`, paths that go on through glass still count emitters that light sampling also reached, as before.
- **Testing**: `light_paths_test.go` checks validation, that explicit defaults and an unreachable alpha limit are bit-identical to the zero values, 20 cutout cards, shadow and emitter rays under a limit, ten panes of glass, a room with one diffuse bounce, exhausted lobes against light sampling alone (within 2%), each clamp on its own term, the refraction density against sampling, variance under `FilterGlossy`, both toggles, independence from `Workers` with adaptive sampling and plan replay, and GPU against CPU.
