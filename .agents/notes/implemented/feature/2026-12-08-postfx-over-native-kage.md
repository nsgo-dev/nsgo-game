# Agent Note: Native Kage and auxiliary textures in postfx Over and OverScreen

Status: implemented

## Problem

While [2026-12-06-postfx-over-wgsl-builtins.md](2026-12-06-postfx-over-wgsl-builtins.md) enabled non-textured built-in `postfx` effects in `Over` and `OverScreen` via a hand-maintained WGSL emitter (`pkg/postfx/wgsl.go`), chains containing custom Kage effects or textured effects (`PaletteSwap`, `PaletteRamp`) remained inert passthroughs because NSGo's `core.ShaderEffect` and `core.ScreenEffect` accepted WGSL only and lacked auxiliary texture slots (`nsgo-dev/nsgo#2686`). Maintaining a parallel WGSL emitter for every built-in effect also risked silent drift from the canonical Kage programs and CPU `Reference` implementations.

## Decision

Upgrade `github.com/nsgo-dev/nsgo` to `v0.5.1-nightly.20261207.0.20261207135028-00d727866701` (which lands `nsgo-dev/nsgo#2686`), retire `pkg/postfx/wgsl.go`, and run `Chain.Program()` directly on `core.ShaderEffect` and `core.ScreenEffect`:

- `Over.Render` and `OverScreen.Render` pass `Chain.Program()` (compiled Kage) whenever `Chain != nil && Chain.Len() > 0`, keeping `Program: nil` for nil or empty chains so passthrough subtrees avoid allocating an offscreen picture.
- `Chain.EffectImages(perEffect)` returns the packed auxiliary texture slice (`image1`–`image3` in chain order, or `nil` when the chain has no textured effects) with the same validation and panic behavior as `Chain.Images`; `Chain.Images` delegates to `EffectImages`. Because NSGo binds `image0At`/`image0Size` to the captured children or surface and maps `ShaderEffect.Images`/`ScreenEffect.Images` to `image1At`–`image3At`, every `postfx.Chain` runs unmodified across `View`, `Over`, and `OverScreen`.
- `Over` and `OverScreen` gain `Textures []core.ImageSource`, `TexturesFunc func() []core.ImageSource`, and `OnError func(error)` fields matching `postfx.View` and NSGo's effect nodes.
- Because NSGo at `00d727866701` also includes `nsgo-dev/nsgo#3157` (splitting `github.com/nsgo-dev/nsgo/tsx` out to `github.com/nsgo-dev/nsgo-tsx`), the nine TSX import sites in `pkg/modding`, `pkg/editor/scriptplugin`, and `pkg/tooling/library` migrate to `github.com/nsgo-dev/nsgo-tsx`, `pkg/online/admin/console` is regenerated via `go generate`, and `tools`, `examples/*`, all templates (`template/*/template` and `internal/gamecli/_templates/projects/*`), and `skills/nsgo-game/SKILL.md` move to the same NSGo pin.

## Alternatives considered

- **Keep `pkg/postfx/wgsl.go` as a fast path for built-in non-textured chains and use Kage only for custom/textured chains**: rejected because NSGo translates both Kage and WGSL through the same `shaderir` pipeline into identical backend fragment shaders, while keeping `wgsl.go` preserved ~500 lines of duplicated shader code, forced an extra premultiply/unpremultiply roundtrip in WGSL, and required an extra lazy `core.CompileWGSL` pass at render time.
- **Name the override fields `Images`/`ImagesFunc` on `Over` and `OverScreen`**: rejected because `postfx.View` already established `Textures`/`TexturesFunc` for per-effect override slices indexed by chain position (distinct from packed `image0`..`image3` shader slots); keeping `Textures`/`TexturesFunc` makes switching between `View`, `Over`, and `OverScreen` uniform.

## Consequences

- Every `postfx.Chain` (built-in non-textured, `PaletteSwap`, `PaletteRamp`, custom Kage, and mixed multi-pass chains) now executes in `Over` and `OverScreen` on macOS, iOS, Windows, Linux, Android, and Web using one compiled Kage program, eliminating `pkg/postfx/wgsl.go` and the lazy WGSL cache fields on `Chain`.
- `Over` and `OverScreen` tests now verify both mounted shader metadata (`Role`, `WGSL == false`, `Pictures`, `Overflow`, `Lanes`, `Images`) and end-to-end GPU pixel parity against `Chain.ReferenceWithTextures` on targets with `nsgotest.Render`.
- Upgrading to NSGo `00d727866701` adds `github.com/nsgo-dev/nsgo-tsx` to the root module and requires downstream callers of `game` to build against NSGo at or after `00d727866701`. Project templates keep their existing `github.com/nsgo-dev/game` pin until the next template repin commit, so `template/*/template/go.mod.tmpl` is tidied with `-e` (as in [2026-12-05-nsgo-main-moejs-upgrade.md](../process/2026-12-05-nsgo-main-moejs-upgrade.md)).
