# Agent Note: Remove workarounds for NSGo defects fixed at the pinned version

Status: implemented

## Problem

The engine carried code that routed around NSGo defects and gaps: test seams for status-bar immersion and full screen, a hand-rolled mono-audio check, a pointer-lock flag kept beside NSGo's, polynomial `exp`/`log2` helpers in WGSL, functions ordered by hand before their callers, functions stripped from shader modules to fit a size limit, a refused scalar after a `vec3` uniform, shader-graph `vec3` params stored as `vec4`, one compute module per entry point, XOR in place of `~`, per-bind-group child scopes, a bound-slot mask that compacted canvas shader images, an extra device argument to `ViewportRenderer.RenderEncoder`, decoding sRGB ETC2 on the CPU, and unretained material layouts that a device restore dropped. Every one of these NSGo issues is closed, and its fix is in NSGo `d702e1b` and so in the current pin `b854dc2`. Keeping the workarounds kept code paths that no longer matched NSGo's behavior, and their comments stated NSGo limits that are no longer true.

## Decision

Each workaround is removed and the code calls NSGo directly. `gameloop` and `screen` call `mobile.Immersive` and `Scope.SetFullScreen`, and their tests read `nsgotest.App.StatusBar` and `App.Window`. `screen.Video.CanFullScreen` follows `Env.CanFullScreen`. `sound.NewMixer` reads `Env.MonoAudio` and registers `Mixer.Unblock` with `audio.OnAllowed`. `input.Actions.PointerLocked` asks the lock's `core.Ref`. `gamecli` lists export targets from `nsgo/targets`, and `devimage` picks the scale with `core.PickImageScale`.

WGSL uses the `exp`, `exp2` and `log2` built-ins and declares functions in any order. Scene shader modules stay whole, each variant checked against NSGo's 256 KiB limit by `TestEverySceneShaderVariantCompiles`. Custom-material and shader-graph uniforms use WGSL's own layout, so a 4-byte member packs into the last 4 bytes of a `vec3`. NSGo's Metal backend lays buffer `vec3` members out as `packed_float3` (nsgo#2340), so `NodeMaterial.SetVec3` no longer writes a padding word. GPU particles compile one module for the entries that share the simulation bindings and complement sort keys with `~`.

`MaterialDefaults` creates both of its layouts with `Retained` when the defaults are retained, and `Valid` covers the unlit layout. `RenderEncoder` takes the device from `enc.Device()`. `CopyColorPass` and `LensflarePass` create cached bind groups on their own scope, since closing one now removes its cleanup (nsgo#2339). `postfx.Pipeline` passes empty canvas image slots through, which NSGo now draws transparent (nsgo#5276). `LoadKTX2` uploads sRGB ETC2 natively and transcodes Basis textures to it.

The prefix-sum compaction in GPU particles stays: it keeps live particles in slot order, matching `Emitter3D.AppendInstances`, which an atomic append would not. `RenderTexture` keeps its owner scope, because the scope frees a whole target set in one step on resize. `stripWGSLFunctions` keeps the callers whose reason is not a size limit.

## Alternatives considered

- Keep the workarounds as defense in depth. They cost nothing at runtime in most cases, but each one encodes a false statement about NSGo. Several of them also differed from NSGo's real behavior: the hand-rolled full-screen check, the XOR sort key, and stored `vec3` params with a padding word. Tests written against the seams would not catch a regression in NSGo itself.
- Remove the `vec3` refusal but keep shader-graph `vec3` params as `vec4`. That layout is self-consistent and wastes the same 4 bytes. Keeping it, though, would leave two uniform-layout rules in one package for one NSGo behavior, and the reason it was written for is gone.
- Drop every child scope in `render3d` that came from the nsgo#2339 era. Most of them now group resources that are retired together, which is a design reason of their own. Only scopes that held a single bind group are removed.

## Consequences

`ViewportRenderer.RenderEncoder` loses its device parameter, a breaking change for direct callers. Shader-graph uniform buffers are 4 bytes smaller wherever a scalar packs after a `vec3` param, and their compiled WGSL declares `vec3<f32>` members. A custom material may declare a float, int or bool right after a `vec3`. Shader modules and pipelines that were split or trimmed are larger, still inside NSGo's limits. Workarounds for NSGo issues that are still open, and gaps with no fix at the pin (VSync control, `automation` images, mini-game share cards, image pinning in `assets`), are unchanged.
