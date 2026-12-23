# Agent Note: `Batch.Alpha` fades a sprite batch as a group

Status: implemented

## Problem

`Sprite.Alpha` replaces the drawing's alpha when it is below 1 and keeps it at full opacity, so `Drawing.SetAlpha` around `Batch.Draw` fades the opaque sprites of a group and leaves the faded ones at their own `Alpha`: during a fade-out the translucent parts of a composite character end up more opaque than the opaque parts (#4760). `scene.Layer.Opacity` multiplies into every sprite, but a batch drawn outside a scene had nothing equivalent.

## Decision

`sprite.Batch` has an `Alpha float32` that `Draw` multiplies into each sprite's `Alpha`. Its zero value, like 1 and above, leaves the sprites' own `Alpha`; a negative or non-finite value draws nothing, as `GraphicsFill.Alpha` and `GraphicsStroke.Alpha` treat theirs.

While `Batch.Alpha` is below 1, `Draw` draws a copy of each sprite with the multiplied `Alpha` from a scratch slice on the batch (`fadedSprites`), sized to every sprite before the first copy so the pointers a `DrawAtlas` run keeps (`Batch.lone`) stay valid until it is flushed, and cleared after the draw so it holds no `Effect`, `Mask` or `Filters` pointers between frames. `Batch.Sprites` and the sprites themselves are never written. Every drawing path (atlas runs, lone sprites, effects, color matrices, filters) reads the copy's `Alpha`, so none of them needs an extra parameter. At the default `Alpha` no copy is made.

The `Sprite.Alpha` and `Batch.Draw` doc comments and the `docs/public/{en,zh}/sprite.md` Batch section point to `Batch.Alpha` for fading a group.

## Alternatives considered

### Multiply the drawing's alpha into faded runs instead of resetting it to 1

This makes `Drawing.SetAlpha` around `Batch.Draw` fade every sprite alike with no new field. Rejected because "`Alpha` replaces the drawing's alpha" is documented behaviour that existing callers, the `drawEach` parity tests and the DrawAtlas color note ([drawatlas color affine](../bug-fix/2026-12-09-drawatlas-color-affine-3745.md)) rely on.

### Multiply into the sprites in place and restore them after the draw, as `scene` does

`pkg/scene` modulates batch sprites this way ([scene modulate](2026-12-02-scene-modulate-visibility-layers-1368.md)) and it needs no scratch storage. Rejected for `Batch` because `Draw` would then write caller-owned sprites, which a panic inside a custom effect hook would leave faded, and which another goroutine reading sprite state during the draw would see change.

### Thread the batch alpha through every draw path as a parameter

Avoids copying sprites. Rejected because `Alpha` is read in the atlas run, `drawVisibleShaded`, the CPU and GPU effect paths, effect shader uniforms and the filtered-sprite path; a parameter on each would be easy to miss in one of them, while a copy covers them all.

## Consequences

- **Benefits**: a batch fades as a group with one field, matching Pixi's `Container.alpha` and Godot's `modulate` for ported code; opaque and faded sprites now share one `DrawAtlas` run while `Batch.Alpha` is below 1, since both are faded.
- **Costs**: a faded batch copies each sprite once per draw into a slice the batch keeps, and that slice keeps its capacity for the batch's largest sprite count.
- **Verification**: `pkg/sprite/batch_alpha_test.go` renders opaque and 0.9 sprites, alone (a run of one and a tinted sprite drawn on its own), in runs and mixed, at `Batch.Alpha` 0.5 (alphas 128 and 115), checks that `Draw` leaves every sprite's `Alpha` unchanged, and checks the zero, 1, above-1, infinite (drawing nothing), negative and NaN values.
