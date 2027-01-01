# Agent Note: Code every game links without using it

Status: implemented

## Problem

A link that no import list shows made every game's release larger. `sprite.Batch.Draw` came to draw color matrices and effects on the GPU, which made `core.CompileShader` reachable from any game that draws a sprite: NSGo's Kage compiler, with the `go/parser` and `go/ast` it reads Kage with, stayed in the binary only to compile sources this module already knew. A game also had no way to leave code out of a web or download build: `game release` ignored the `build.release_tags` of `nsgo.yaml`, which `nsgo build` adds by itself only for store and Steam builds, so the tags that drop a decoder did nothing there.

## Decision

- The shaders this module ships live as `shaders/*.kage` beside the package that draws them, with the `.nsgoir` that `go tool nsgo shader` compiles from each (`go generate` rebuilds them). The package embeds the IR and loads it with `core.LoadShaderIR` on first use. They now also draw under `nsgo_nokage`, which leaves only the compiler out.
- `game release` passes `-release` to `nsgo build`, so `build.release_tags` holds for every target and channel. Cave Run, whose audio is all WAV, builds its releases with `nsgo_noflac`, `nsgo_noopus` and `nsgo_novorbis`, as the sound guide tells such games to.
- `pkg/postfx` keeps compiling at run time: a chain fuses effects, the game's own among them, into a program that does not exist before the game runs.

`internal/repocheck` holds the shaders to this: `TestBuiltInShadersArePrecompiled` and `TestPrecompiledShadersAreCurrent`.

## Alternatives considered

- Have games build with `nsgo_nokage`. A game that compiles its own Kage would lose it, and the default build would stay large.
- Raise the budgets. This growth bought nothing a player uses.
- Call the WebP decoder that `pkg/gltf` and `pkg/particles` import only where they decode. The decoder registers itself with package `image` when its package starts, so the import alone links it.

## Consequences

An NSGo release that changes the shader IR's format or the compiler's output fails `TestPrecompiledShadersAreCurrent` until `go generate` runs again. A new built-in shader needs its `.kage` and `.nsgoir` files instead of a string constant.

Related: [per-sprite effects](../feature/2026-11-24-sprite-per-sprite-effects.md), [HUD shader presets](../feature/2026-12-21-gameui-gpu-shader-materials.md), [decoder size tags](../feature/2026-12-26-sound-decoder-size-tags-5188.md).
