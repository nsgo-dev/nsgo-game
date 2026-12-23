# Agent Note: Environment importance sampling in RenderCamera

Status: implemented

## Problem

`RenderCamera` found the sky only by the directions it sampled from surfaces, so a small bright sun in an HDRI lit a diffuse surface through rare, huge samples: fireflies, missing shadows, and a mean darkened by the clamp on light gathered after a diffuse bounce (#4612). Rooms lit through a window had the same noise under any sky.

## Decision

`CameraRenderOptions.EnvironmentSampling` is opt-in, and `pkg/render3d/lightbake/environment_sampling.go` holds the feature. Off, `rayTracer.environment` is nil and every hook in `cameraRadiance` leaves the arithmetic and the random numbers as they were.

- **Distribution**: `skyDistribution` tabulates luminance times solid angle on a cube grid, the cubemap's own texels or 32 per face edge for a gradient, as row and column CDFs. Only the excess over the sky's mean counts (MIS compensation, Karlik et al. 2019), so an even sky has no distribution and renders unchanged. The density is read back from the stored CDFs, so it matches what is drawn even where they round.
- **Same light, not more**: the sky is sampled only at vertices a path goes on from. The last vertex never saw the sky, and adding it there would make the option change the image. `DirectOnly` weights its one sampled direction instead. Occlusion maps dim both halves alike.
- **Each direction is covered once**: a density of 0, for refractions and the later bounces of a normal-mapped microsurface, keeps an escaping ray at full weight, as for lights. So does a ray that crossed a lighter, multiply or screen surface, since light sampling treats those as blockers: a shadow ray cannot tint. Glass blocks sky samples even with `TransmissiveShadows`, because refracted rays already carry the sky through it. In scenes with such surfaces or with fur whose shadow differs, sky samples are tested as path rays, except under `DirectOnly`, whose sampled ray is itself a shadow ray.
- **Only what the path could see**: a sampled direction belongs to the lobe that drew it, and that lobe may be out of bounces, barred by a caustic toggle or blind to an object by its ray flags. Light sampling then gives just the share of the other lobes (`seenLobes`), as `directLight` does for emitters, and counts alpha surfaces against what is left of `TransparentBounces` without spending any.
- **Hair, volumes and guiding**: a strand traced as a fiber and a particle in a volume sample the sky with their own scattering function (`environmentScatter`), since the next ray's share of the sky is weighed down whatever it left from. Volumes dim both halves, and with path guiding both use the mixed density (`pathGuide.mixed`).
- **Clamp**: light sampling at the first surface is not clamped, so the escaping ray it is weighted against is not either. A strong sun is therefore brighter, and right, compared with a render without the option. Later bounces stay clamped, but light sampling spreads the sun over many small samples, so the clamp takes less there too.
- **Portals**: an area light with `portal: true` emits nothing. In front of a portal, sampling mixes the sky's distribution and a uniform point on a portal with even odds, rejects directions that miss every portal, and reports a density of 0 for them, so an unmarked window loses no light. Behind every portal the whole sky is searched. Both halves of the weighting measure a portal from the surface itself, not from the ray moved off it: a wall flush with its window has the two on either side of the portal's plane, and would count the sky twice. The rasterizer drops portals in `areaLightAt`, its shadow maps and shadow diagnostics skip them, and bakes see an intensity of 0.
- **Shutter**: portals are lights, so they move with the shutter, and each worker keeps its own list, moved to the moment of its current path. The sky stands still.
- **GPU**: visibility of the sky uses the same queries as lights and paths. The `HardwareShading` batch does not know the sky, so the CPU shades it.

## Alternatives considered

- **On by default**: matches Cycles, but changes the bytes of every existing render and adds a shadow ray per bounce.
- **Sampling the full luminance**: spends samples on the even part of the sky, which sampled directions find with less noise, and turns a noiseless even sky noisy.
- **An equirectangular table**: the sky is already a cubemap by the time it reaches the tracer, and a second projection would blur a one-texel sun across cells.
- **Replacing the sky's distribution by portals**: loses the sun when it shines through a large window.

## Consequences

- **Benefits**: under a one-texel sun, variance at equal samples falls by orders of magnitude, and portals help even skies.
- **Costs**: one more shadow ray per bounce, four bytes per cubemap texel, and a table built per render. Caustics of the sky stay noisy.
- **Testing**: `environment_sampling_internal_test.go` checks densities against drawn samples, the mean against an integral over the sky and against the previous sampler for each kind of surface and occluder, the variance drop, portals, workers, sample plans, defaults and both GPU backends.
