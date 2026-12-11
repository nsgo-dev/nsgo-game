# Agent Note: Per-frame flips in sprite atlases

Status: implemented

## Problem

Sprite bakers render one side of a left-right symmetric character (E, NE, SE) and reuse those pixels for the other side (W, NW, SW). `sprite.Frame` could not say that a frame draws its picture mirrored, so a game playing a mirrored tag had to know which tags are mirrors and set `Sprite.FlipX` itself, and mirror the pivot by hand (#3871).

## Decision

`Frame` has `FlipX` and `FlipY`, which `LoadAtlas` reads from each TexturePacker or Aseprite frame entry's `flipX` and `flipY`. Every other field of a flipped frame, and of its JSON entry (`frame`, `spriteSourceSize`, `sourceSize`, `pivot`, `shapes`, `points`, slice keys), describes the stored, unmirrored picture, so a mirrored entry is a copy of its source's with the flag added and the two share one rectangle.

- **A frame flip is the frame mirrored about the sprite's origin.** `Sprite.Transform` mirrors the picture and the origin in the untrimmed box (`OriginX` becomes `Width - OriginX`), which is exactly a negative scale. The origin is in stored-picture coordinates, so `NewSprite` keeps setting it to the stored pivot, and a scene object whose origin comes from its document, and which swaps frames while it plays a tag, lands its mirrored frames on the mirrored pivot without knowing they are mirrored. Shapes, points and bounds follow through `Transform`, as they already did for `Sprite.FlipX`.
- **`Sprite.FlipX` and `FlipY` mirror on top.** They keep their meaning, mirroring the picture alone with the origin fixed in the box, and the effective picture flip is the XOR of the sprite's and the frame's, so a game that sets `Sprite.FlipX` on a flipped frame draws the stored picture unmirrored.
- **Unflipped frames are untouched.** `Transform` takes its existing unmirrored path whenever neither the sprite nor the frame flips, and the flipped arithmetic is the same as before for a sprite flip, so atlases without the fields draw the same operations.
- `gamedebug`'s sprite-bounds overlay uses `Sprite.Transform` instead of a copy of its arithmetic, so it follows frame flips too.
- `spatial.SpriteBounds` (which `CullSprites` and the culler use) and `scene.SpriteToLocal` (which `SpriteContains`, `SpriteLocalHit`, `Scene.HitTest` and 3D overlay picking use) keep their own copies of the placement matrix, for `detmath`'s deterministic sines and float64 inversion, and apply the same rule: mirror the origin by the frame's flip and flip the picture by the XOR of the two. Without it a flipped frame culls and hit-tests on the unmirrored side of its pivot.

## Alternatives considered

- **Store the mirrored pivot, shapes and points in the entry, as Kiln's `-mirror` atlas did**: the loader would only flip pixels, but the entry would no longer be a copy of its source's, and the pivot would sit in box coordinates while shapes and points sit in the picture, which is the mix that made the workaround easy to get wrong.
- **Mirror the pivot once in `NewSprite` and keep the origin in box coordinates**: no change to `Transform`'s meaning of `OriginX`, but every path that swaps a sprite's frame and keeps its origin (scene objects, `animclip`, cutscenes) would draw mirrored frames about the unmirrored pivot.
- **Have a frame flip and a sprite flip cancel completely, origin included**: closer to "draws it unflipped" in every respect, but `Sprite.FlipX` would then mean different things on flipped and unflipped frames.

## Consequences

- **Benefits**: a baked 8-direction sheet needs pixels for five directions, and `LoadAtlas` plays the other three mirrored with no game code.
- **Costs and known limits**: code that reads `Frame.PivotX`, `Frame.Points` or `Frame.Shapes` directly, instead of through `Sprite.Transform`, `PointWorld`, `ShapesWorld` or `Bounds`, gets stored-picture coordinates and must mirror them itself on a flipped frame. `scenemodel` 3D billboards, which draw grid frames rather than atlas frames, do not read the flag.

## Verification

- `go tool nsgo test ./pkg/sprite` runs `TestLoadAtlasReadsPerFrameFlips`, `TestAFlippedFrameDrawsMirroredWithItsPivotShapesAndPoints` (a `walk_W` tag sharing `walk_E`'s rectangle draws the mirrored operations, points, shapes and bounds, and `Sprite.FlipX` on it draws the stored picture) and `TestAFrameFlipComposesWithTheSpritesFlipAndRotation`; the existing batch and transform tests pin unflipped atlases. `TestSpriteBoundsFollowsTheFramesFlip` (`pkg/spatial`), `TestSpriteHitFollowsTheFramesFlip` (`pkg/scene`) and `TestDrawBatchBoundsFollowsTheFramesFlip` (`pkg/tooling/gamedebug`) check that culling, hit testing and the bounds overlay agree with `Sprite.Transform` on flipped frames.
