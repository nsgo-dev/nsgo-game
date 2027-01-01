# Agent Note: The RayQuery Camera Shader Is Written for the Driver's Compiler

Status: implemented

## Problem

The camera shader that traces whole paths took AMD's Windows driver 12 to 78 s to compile for Vulkan on a Radeon RX 6900 XT, again for every combination of `rqCameraFeatures`, and a program that renders a model, its coverage and a test ray compiles three of them (#5332). Translation from WGSL takes 10 ms and the driver's cache hides the rest from a second run, so nothing in the code shows the cost.

The driver inlines every call before it optimizes. [Following the CPU path tracer function by function](../feature/2026-12-30-lightbake-rayquery-camera-material-model.md) had put the lobes and their densities into the shader once per kind of light and once for the path's own direction, with up to 13 ray queries among them. A ray query also holds some 55 of the 256 vector registers while it traces, and where the vertex, the lobes and the path were alive at the same time they ran out. The driver then spills to memory and compiles the whole shader again, two or three times: that is the step from 15 s to 78 s.

## Decision

`rayquery_camera_wgsl.go` keeps the CPU's names and results and has one copy of everything large.

- **`cam_gather` is one loop over every source of light and the path's own direction.** Each turn draws its numbers and a direction of its own, and all share one call of `cam_eval_cos` and `cam_pdf`. It traces nothing.
- **The rays wait in workgroup memory (`cam_rays`) and `cam_trace_rays` traces them** after the vertex is no longer needed, from one place. A ray is packed into 24 bytes, because the driver keeps its traversal stacks in the same memory and runs fewer invocations the more the shader takes: 3 or 4 rays cost nothing, 5 some 6 % of the samples and 6 or 8 a fifth.
- **Lights that bring more rays than wait** (`moreRays`) make the vertex bring the rest when it is shaded again. `manyRays` and `moreRays` are features, since the state for it costs a plain scene 13 % of its samples.
- **A vertex holds little and derives the rest** (`cam_f0`, `cam_coat`, `cam_tangent_facet`), to stay within the registers. The sums of the denoising guides are in registers too, which gives a chest under one sun 14 % more samples than sums in the film, except where a scene has both normal maps and layered materials: there they would make the driver spill (`CAM_SUMS_IN_FILM`).
- **`TestRayQueryCameraShaderHasOneCopy` counts the copies** that inlining makes of the large functions, as no test can time another machine's driver.

## Alternatives considered

- **Separate pipelines for tracing and shading (a wavefront on the device)**: each would be small, but the queues between them have to hold every path in video memory and the passes are bound by their slowest path. One shader reached the goal without them.
- **Uniform values instead of constants for rarely changed switches**: fewer variants to compile, but each carries the registers of all features, and running out of them is what costs most.
- **A private array for the waiting rays**: the driver first tries to keep it in registers, runs out and compiles again.
- **An inner loop around shading and tracing for the lights that do not fit**: it kept the vertex's registers for every scene, and the variant with normal maps, layers and glass spilled again.

## Consequences

- First compiles on that card, before and after, on a machine whose processor was mostly busy with other work: 14 to 18 s and 3.7 to 4.7 s plain, 12 to 17 s and 3.8 to 5.2 s with sky sampling, denoising guides and the Sobol sampler, 14 to 22 s and 4.2 to 6.2 s with normal maps as well, 26 to 35 s and 4.0 to 6.0 s with layered materials, 38 to 55 s and 5.6 to 8.5 s with normal maps, layers and glass, 58 to 78 s and 6.9 to 10.3 s with nearly every feature. The last two stay above 5 s because their code is still twice as long. NSGo's WGSL compiler passes branches on constants that are false on to the driver; a trial that decides them there takes another quarter to a third off the ordinary combinations.
- That card takes 1 to 22 % more samples a second than before in scenes with up to four lights. With nine lights and a sky it takes 6 % fewer on a textured creature and 17 % fewer on an untextured chest, whose vertices are shaded twice. On an Apple GPU, which has no such compile times, the chest loses 14 %, a scene without guides and one of nine lights 10 %, and a textured tortoise 3 %.
- A light, lobe or kind of ray added later belongs in the loop of `cam_gather`; calling `cam_eval_cos`, `cam_pdf` or a ray query from a second place brings the seconds back.
- `cam_gather` only ends because a turn that shades again always has room for what its first light brings, so there are never fewer than 3 waiting rays, or a dispatch would never end and the system would reset the GPU.
