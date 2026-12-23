# Agent Note: 2D sub-emitter seeds, trail tint and burst-only children

Status: implemented

## Problem

Issue #4565 found three runtime defects in the 2D `Emitter` of `pkg/particles`:

- `ensureChildEmitter` gave a zero-seed child a seed derived from the parent's seed and the rule index, but `Emitter.ReloadConfig` reloaded each live child with the raw sub-config, resetting its `Seed` to 0. `EffectPlayer.Play` (`Reset` then `ReloadConfig`), `cuefx` pooled emitters and hot reload followed by `Reset` then replayed different child particles, and sibling children shared seed 0.
- `Emitter.Draw` tinted trails by rewriting `DrawFillColor` and `DrawStrokeColor` ops after the fact, which missed the stops of `DrawFillGradient` ops from gradient trails and the alpha of textured trails. Scene effect objects were drawn with no modulate at all, and `EffectPlayer` had no tint.
- A sub-emitter child was stepped with `Update`, so a child config with `Rate` or `Bursts` kept emitting at the last trigger point after its parents died. The 3D `Emitter3D` children behaved the same way.

## Decision

- **One seed derivation (`pkg/particles/space.go`, `format.go`)**: `Emitter.childConfig(idx, cfg)` clones a sub-config and replaces a zero `Seed` with `parent.Seed ^ (idx+1) * pcgStream`. `ensureChildEmitter` and `ReloadConfig` both use it, so a reload keeps the derived seed and a parent seed change re-derives child seeds.
- **Trails take the tint while drawing (`pkg/particles/trail.go`, `particles.go`)**: the public `Trail.Draw` calls an unexported `draw(d, tint)` that multiplies the tint into the solid fill color and into every per-vertex color before segments are built, so gradient stops, fill colors and the alpha derived for textured segments all carry it. `Emitter.Draw` passes its `Tint` (or 0 when untinted) and no longer rewrites ops after drawing. Textured segments take only the tint's alpha, as they take only the alpha of their own colors.
- **`EffectPlayer.Tint` (`pkg/particles/effect_player.go`)**: an exported field with `Emitter.Tint` semantics. `Draw` multiplies it into each 2D emitter's own `Tint` for that draw and restores the emitter's value afterwards.
- **Scene effects take modulate (`pkg/sceneformat/build.go`, `modulate.go`)**: `BuiltObject.particleTint` turns world modulate, alpha and visibility into a particle tint shared by `syncEmitterAppearance` and the new `syncEffectAppearance`, which runs at build, in `Sync` and in `syncMaterial`, so a hot-reloaded material opacity reaches effects as it does emitters. `drawEffectWithModulate` mirrors `drawEmitterWithModulate` for layer tint and opacity, both through `modulateParticleTint`, in every layer draw path (plain, interleaved map, per-Z for Z-ranged 2D lights, compositing, Y-sort and built draw items), keeping the object's material blend that `drawEffectWithMaterialBlend` used to apply, which it replaces.
- **Burst-only children (`pkg/particles/particles.go`, `emitter3d.go`)**: parents step children with emission off (`update(dt, false)` in 2D, `stepWithBudget(dt, budget, false)` in 3D). A child's own `Rate` and `Bursts` never fire; triggered bursts, aging, collisions, death triggers and a 3D child's `constant` sub-emitters still run. This makes the rate limit #4560 put on a 3D child's scheduled bursts under the parent's `ReduceFlashes` unreachable, so its test now asserts those bursts never fire and its changelog fragment no longer claims the limit. `SubEmitterRule` and `SubEmitterRule3D` document it.

## Alternatives considered

- **Keep the child's current seed on reload, as `Emitter3D.ReloadConfig` does** — the smallest change and already proven in 3D. Rejected for 2D because a parent seed change would leave children on seeds derived from the old parent seed, so a reseeded effect would not match a freshly built one; deriving in one helper keeps both paths identical.
- **Wrap the trail ops in `SetAlpha` and post-multiply gradient stops** — keeps `Trail` untouched. Rejected because `SetAlpha` replaces rather than multiplies the global alpha, so it would clobber the alpha textured segments already set, and rewriting gradient pointers after the fact repeats the fragile op-scanning that caused the bug.
- **Refuse `rate` and `bursts` inside `subEmitters[].config` at load time** — makes the restriction explicit to authors. Rejected because existing files and Go callers that set them would stop loading, while ignoring them matches the documented "spawns a burst" contract and still lets an author reuse a looping emitter config as a child.

## Consequences

- **Benefits**: `Reset` plus `ReloadConfig` and a repeated `EffectPlayer.Play` replay bit-identical child particles; sibling zero-seed children differ; scene fades and modulate reach gradient and textured trails and whole effect objects; a sub-emitter can never turn into an endless fountain at a stale position.
- **Costs and known limits**: a textured trail cannot take the tint's RGB, because `core.Drawing.DrawImageIn` has no per-image tint; drawing it through tinted `DrawVertices` would lift that. A child config's `Rate` and `Bursts` are silently ignored rather than reported; if authors are confused by that, add a `game check` warning. Related: [local-space sub-emitter anchors](2026-11-28-particles-subemitter-local-space-anchor.md).

## Verification

`pkg/particles/emitter2d_runtime_test.go` covers seed replay through `ReloadConfig` and `EffectPlayer.Play`, burst-only children in 2D and 3D, tint on gradient and textured trails, and `EffectPlayer.Tint`; `TestParticlesEffectObjectTakesObjectAndLayerModulate` in `pkg/sceneformat/particles_test.go` covers scene modulate on an effect object, unlit and through a Z-ranged 2D light.
