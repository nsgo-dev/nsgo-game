# Agent Note: scenemodel shaders declare every function before its first call

Status: implemented

## Problem

The toon specular change (48d81af, #3914) made `sm_toon_band` call `sm_toon_shadow`, declared after it in `toonLightingWGSL`. WGSL allows calling a later function, and the software device and `gpu.CompileWGSL` accept it, but the MSL NSGo generates for Metal does not forward-declare functions (nsgo-dev/nsgo#4252), so every toon pipeline failed to compile on the macOS hardware device and each toon draw failed with "a render pass sets pipeline N, which does not exist". CI only compiles scenemodel shaders with `gpu.CompileWGSL` and draws them on the software device, so nothing caught it (#3940).

## Decision

Every shader Renderer compiles declares each function before the first function that calls it, whatever the backends accept, and two tests hold this:

- `TestShaderFunctionsAreDeclaredBeforeUse` assembles every variant `sceneShaderVariants` lists (each shading's part, unlit material, terrain and foliage shader, normal-mapped, feature, normal-mapped feature, lobe-mapped feature, toon and transmissive shaders, lightmaps, outlines, depth prepasses and the sky, for both light paths and outputs, with and without vertex colors, and the lit decal variant of each that has one) and fails on any call `wgslLaterCalls` finds to a function declared after its caller. The scan is a regular expression over the source with comments stripped: it splits the source at `fn name(` declarations and looks for `name(` of a later declaration in each function. It runs everywhere in about a second.
- `TestToonAndFeaturePipelinesCompileOnHardware` creates pipeline group 0's toon and feature pipelines for every shader variant on `gpu.NewHardwareRenderer` and fails on the error the device reports on `WaitIdle`, and skips where there is no hardware device. It catches any compile error a backend's shader translation finds, not only ordering. It makes one group because the other groups only change pipeline state, and Metal compiles each pipeline separately: all 16 groups took about four minutes on an M-series Mac, group 0 about ten seconds.

`sm_toon_shadow` now sits above `sm_toon_band`.

## Alternatives considered

### Wait for nsgo-dev/nsgo#4252

NSGo forward-declaring functions in MSL fixes the whole class for every backend, but Kiln and any other downstream rendering toon materials on a Mac stay broken until it ships, and a later NSGo regression would break them again unnoticed. The ordering rule and its test cost nothing and keep working after #4252 lands.

### Only the hardware test

It checks what actually matters on each backend, but it skips on runners without a GPU device, and the hosted Linux and Windows runners may not translate shaders the way Metal does. The source scan fails on every runner.

## Consequences

- A shader edit that calls a later-declared function fails `TestShaderFunctionsAreDeclaredBeforeUse` before it reaches a Mac.
- `sceneShaderVariants` must grow with any new shader variant Renderer compiles; a variant left out is not checked.
- The scan does not parse WGSL: a later function's name followed by `(` inside a function counts as a call, so a local or member of the same name would be a false positive, which renaming resolves.
