# Agent Note: DrawAtlas callers carry alpha in an 8-bit sprite Color and a 2x3 affine transform

Status: implemented

## Problem

NSGo main (nsgo-dev/nsgo@7f6f9c3) replaced `core.RSXform` and `Drawing.DrawAtlas(img, rects, xforms, alphas)` with `Drawing.DrawAtlas(img, []core.AtlasSprite)`, where each sprite has a 2x3 `core.AtlasTransform` and a multiply `Color` whose zero value is opaque white. The game layer no longer built against NSGo main (issue #3745): `sprite.Batch`, the Y-sorted tilemap drawer, `softraster`'s two atlas paths and `gametest.ImageDraws` all used `RSXform` and the float `AtlasSprite.Alpha`. The issue asks for the same pixels as before.

## Decision

- `RSXform{SCos: c, SSin: s, TX, TY}` becomes `AtlasTransform{A: c, B: s, C: -s, D: c, TX, TY}`, the mapping NSGo's changelog gives. `sprite.Batch` still only batches sprites that are moved, turned and scaled evenly with no tint (`atlasForm` is unchanged apart from its return type), so which sprites go through `DrawAtlas` and how many submissions a frame makes stay the same.
- A full-opacity run keeps the zero `Color`. A faded run, which already draws between `Save().SetAlpha(1)` and `Restore`, gives each sprite `core.RGBA(0xffffff, s.Alpha)`, so its alpha is now quantized to 8 bits. The Y-sorted tilemap drawer keeps setting a run's shared opacity with `SetAlpha` and records the zero `Color`.
- `softraster` multiplies an atlas sprite by its `Color` (zero meaning opaque white) through the same tint path as `DrawTintedImageFrom`, so a white `Color` with alpha `a` is exactly the old `Alpha` multiply at `a/255`, and it applies the full 2x3 matrix.
- `gametest.ImageDraws` folds a white `Color`'s alpha into `ImageDraw.Alpha` (as the old `Alpha` was) and reports any other `Color` as `Tinted`/`Tint`, matching how `DrawTintedImageFrom` records. `AssertSameImages` compares alphas within `0.5/255`, so a `sprite.Batch` drawing still matches the same sprites drawn one by one with `SetAlpha`.
- `editor.FormatShortcut` passes `""` (English) to `core.KeyLabel`'s new `lang` parameter, the labels it produced before.

## Alternatives considered

- **Split a faded run wherever the alpha changes and draw each part with `SetAlpha(alpha)` and the zero `Color`**: keeps float alpha exactly, but a run of sprites with varied alpha (Cave Run's firefly swarm, one `DrawAtlas` today) becomes one submission per sprite, a performance regression that `examples/caverun` tests reject.
- **Draw faded sprites on their own**: same regression, larger.
- **Batch mirrored, unevenly scaled and tinted sprites too, now that `DrawAtlas` takes a full affine matrix and a color**: fewer submissions, but it changes which sprites draw through `DrawAtlas`, the `DrawCounter` reasons, and documented batching behavior; it is a separate change, not part of keeping the build working.

## Consequences

- **Benefits**: the game layer builds against NSGo main, which carries fixes downstream apps need; every existing golden and op-comparison test passes unchanged except where a test spelled out an atlas sprite's alpha.
- **Costs and known limits**: a faded `sprite.Batch` sprite's alpha is 8-bit (at most `0.5/255` from the float), where before the softraster and `gametest` used the float; `AssertSameImages` accepts that difference for every image draw. NSGo main also raises the Go floor to 1.27.5 for the root, tools and example modules; templates keep their pins on the released game layer, and the template `go.mod.tmpl` floors and `gotoolchain.DefaultMinVersion` follow at the next release.

## Verification

`TestABatchDrawsTheSamePictureAsOneDrawPerSprite` and `TestABatchRendersTheSamePixelsAsOneDrawPerSprite` (`pkg/sprite/batch_internal_test.go`) compare batches against one `DrawImageFrom` per sprite; `TestAFadedRunDrawsItsAlphasInPlaceOfTheDrawings` checks a faded run's colors are white at 0.5 and 0.25 alpha and an opaque run's are zero. `TestImageDrawsReadsDrawImageAndDrawAtlasAlike` and `TestRenderOpsDrawsAnAtlasAsItsSeparateImages` (`pkg/gametest/images_test.go`) check a rotated, faded atlas sprite reads and renders like `DrawImageFrom` with `SetAlpha(0.5)`. The sprite, tilemap, softraster, scene and sceneformat goldens are unchanged.
