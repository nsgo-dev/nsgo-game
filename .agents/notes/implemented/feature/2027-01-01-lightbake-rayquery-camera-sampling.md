# Agent Note: Sobol, Environment Sampling and Light Path Settings in the RayQuery Camera Path Tracer

Status: implemented

## Problem

[The whole-path camera shader](2026-12-30-lightbake-rayquery-camera-material-model.md) knew neither the Sobol sampler nor environment sampling, clamps and `FilterGlossy`, so a render that asked for one went to the CPU. These are the settings that make a picture under a sky or in a studio converge, and a caller had to choose between them and a device several times as fast per sample (#5304).

## Decision

`rayquery_camera_sampling.go` holds the three, each behind a constant of the camera shader as the features of the material model are.

- **Sobol**: the random functions of the shader are replaced by ones that hand out the sets of `sampler.go`, with the same direction numbers and Owen scrambling, each decision of a path on its own set and random numbers after the vertices the sequence covers.
- **Environment sampling**: the sky's distribution lies in the sky's own buffer, the columns in the unused fourth component of its texels and the rows and portals behind them, so it needs no further binding. The weights that combine it with the material's rays are the CPU's.
- **Objects hidden from some kinds of rays** make the light the sky adds differ between the diffuse and the glossy part of a surface, so such scenes split it (`CAM_SPLIT_SKY`) and others do not pay for it.
- **Clamps and `FilterGlossy`** keep the smallest density of the path and the light it has gathered so far in the path's state.

Limits by kind of bounce and the caustic switches still send a render to the CPU; `FallbackReason` names them.

## Alternatives considered

- **Blue-noise or plain Cranley-Patterson rotation of one sequence**: cheaper, but a second sampler with other noise than the CPU's, which the tests could no longer hold to it.

## Consequences

- At 64 samples and 4 bounces the noise of five comparison scenes, as relative RMSE against converged pictures, falls from 17.4 to 15.2 % in a furnished room, 10.3 to 9.4 % on a studio product, 3.3 to 1.9 % on a character, 6.7 to 3.5 % in a landscape (4.0 % without environment sampling) and 67 to 51 % in a room lit by small lamps.
- Environment sampling traces one more shadow ray at each vertex under an uneven sky.
- The shader's random numbers still differ from the CPU's for the same seed, so the pictures have equal noise and not equal pixels.
