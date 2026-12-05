# Agent Note: Object tint and modulate recolor 3D parts per draw

Status: implemented

## Problem

A scene object's `tint`, `modulate` and `selfModulate` recolored 2D sprites ([scene modulate](2026-12-02-scene-modulate-visibility-layers-1368.md)) but `scenemodel` never read them, so a 3D object could only change color through its own material file. Recoloring meant one material file per color, two objects sharing a material could not differ in color, and an `animclip` track keying `tint` did nothing in 3D (#3214).

## Decision

`drawUniform` multiplies each part's base color by its owning object's color, which `objectColor` computes from the live documents on every `Prepare`:

- The owner is the nearest node at or above `Drawable.Node` whose `UserData` is a `*sceneformat.ObjectDoc`. `BuildNodes3D` and `BuildObject` set that on every object node, and the nodes made for a glTF model's nodes and a grid map's tiles are children of the object node with no `UserData`, so they resolve to their object. Drawables built outside `Build` (editor import previews, tests) without such a node stay untinted.
- The color is the product of `modulate` over the owner and every ancestor object, times the owner's `selfModulate` and `tint`, the same composition `sceneformat` uses for a sprite. It is composed in sRGB floats and converted to linear with `render3d.SRGBToLinearChannel`, as `MaterialFromFile` converts a file's `baseColor`, so a white material tinted `#f2a93a` gives exactly the uniform of a `#f2a93a` material.
- Only RGB counts. The colors' alpha and the object's `alpha` are ignored, because a translucent surface changes blend mode and sort order. Emissive is not multiplied. A white composed color leaves the uniform untouched, so untinted scenes draw bit for bit as before.
- `sceneformat.ObjectDoc` gains `EffectiveModulate` and `EffectiveSelfModulate`, beside `EffectiveTint`, so `scenemodel` parses the hex colors with the same rules as the 2D build.

Because the multiply is in the per-draw uniform, `Part.Material`, `MaterialID` and the GPU material cache are unchanged: tinted objects keep sharing one material.

## Alternatives considered

- Copying the tint into a `Drawable` field when the scene is built (the first version of the change): cheaper per frame, but a write to `ObjectDoc.Tint` or an animation track would not show until a rebuild, and the field was read from the attached node, which for model child nodes and grid tiles has no document.
- Storing the owner node on `Drawable` at `attach` time: avoids the walk up to the owner, but `Drawable`s made outside `Build` would need it too, and the ancestor walk is still needed for inherited `modulate`.
- Cloning a material per color: no renderer change, but it breaks material sharing, which is what the per-instance color exists to keep.

## Consequences

Primitives, glTF models, grid map tiles and CSG results take their object's color in `ShadingLit` and `ShadingUnlit`. Parts drawn through the lit lightmap pipeline use a material uniform shared by `MaterialID` and are not recolored, nor is terrain, which has its own uniform; both are documented. Cutscene timeline `animation` tracks apply only numeric and sprite-frame properties (`applyAnimNumeric` in `pkg/cutscene/timeline_tracks.go`), so they cannot key `tint` yet; that is a cutscene change, outside this one. Each prepared part walks its node's ancestors and parses up to three colors per object on that path, which is small next to the uniform upload it feeds. `pkg/scenemodel/tint_internal_test.go` covers the composition, propagation, model child nodes, parity with a material's `baseColor` and a live write; `pkg/scenemodel/tint_test.go` renders two boxes sharing one material in two colors and a tint written between two frames of one renderer.
