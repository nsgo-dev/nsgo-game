# Agent Note: Draw scene sprites about their atlas frame's pivot

Status: implemented

## Problem

TexturePacker, Aseprite and Kiln atlases carry a pivot per frame, which `sprite.LoadAtlas` turns into `Frame.PivotX` and `Frame.PivotY` and `sprite.NewSprite` uses as the sprite's origin. Scene building then overwrote that origin with the object's `originX`/`originY` (`pkg/sceneformat/build.go`, `buildObject`, and the same in `instance.go` for instanced and pooled objects, and in `BuiltObject.Sync`), so an object that left them unset drew about (0, 0) rather than its frame's pivot. The animation frame setter in `animclip.BindScene` swapped `Sprite.Frame` without touching the origin, so frames with different pivots jittered (#4237).

## Decision

- `ObjectDoc.SpriteOrigin(frame)` is the one rule for the origin a scene sprite draws about: `(OriginX, OriginY)` when either is non-zero or the sprite sets `SpriteRef.IgnorePivot`, and otherwise the frame's pivot. Build, `buildSubtreeObject`, `InstancePool.Spawn` and `Sync` all call it, so every runtime frame change that goes through the document (rules, map events, parameters, cutscenes, `animclip.BindDoc` followed by `Sync`) reapplies the new frame's pivot.
- `BuiltObject.SetSpriteFrame(frame)` sets the document's frame name, the sprite's frame and its origin by the same rule without a full `Sync`; the `sprite.frame` track setter of `animclip.BindScene` calls it on every frame change.
- `SpriteRef.IgnorePivot` (`sprite.ignorePivot`, version 4 only, like every other field added to version 4) keeps a zero origin over a pivoted frame. The format writes `originX: 0` as nothing, so without it a zero origin could not be told from an unset one and would not survive a load and save. It lives on the sprite reference rather than the object because it only matters for a sprite, and the reference is merged, cloned and overridden as one value, so `mergeSprite` gained one field and prefab overrides need no new field.
- Code that measured a sprite from `Doc.OriginX` (motion behavior extents, the synthesized platform collider, the editor's 2D outline, click hit test and drop highlight, and the Pivot Edit Mode drag, which starts from and compensates for the drawn origin so dragging a pivoted sprite's crosshair leaves the sprite where it is) now reads `Sprite.OriginX`, the origin the sprite actually draws about.
- The editor's sprite picker, Problems fixes, asset drawer drop onto an object and MCP `scene_edit` `set sprite` keep `ignorePivot` when they swap the atlas or frame, since none of them can name it.

## Alternatives considered

- **Make `ObjectDoc.OriginX` and `OriginY` pointers**: says "unset" exactly, but ObjectDoc's origin is read and written as a plain float by the editor, cutscene tracks, animclip properties, rules and parameters, and a pointer would change all of them and the override and merge code for a case `ignorePivot` covers.
- **An `origin: pivot` opt-in with today's default**: leaves every scene written for a pivoted atlas, such as Kiln's Aseprite import, wrong until edited by hand, against the issue's acceptance.
- **Treat `originX`/`originY` as an offset added to the pivot**: changes the meaning of every existing scene that sets them.

## Consequences

- Scenes over atlases without pivots draw as before, since their pivots are 0. Objects that leave `originX` and `originY` at 0 over a pivoted atlas move so that the pivot sits at the object's position; that is the fix.
- An object that sets either `originX` or `originY` keeps its own origin through every frame change, so an animation over frames with different pivots still jitters there unless the author removes the override.
- `pkg/sceneformat/sprite_pivot_test.go` covers build, children, instancing, pooling, `Sync`, `SetSpriteFrame`, the overrides, the version check, the round trip and the merge; `TestBindSceneFrameTrackAppliesEachFramePivot` in `pkg/animclip` covers the animator path. 3D sprites (`render3d.AnimatedSprite3D`) keep their own pivot and are unchanged.
