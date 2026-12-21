# Agent Note: scenemodel draws label3d and sprite3d objects

Status: implemented

## Problem

Scene files accepted `label3d` and `sprite3d` records and `pkg/render3d` had `Label3D` and `Sprite3D`, but `scenemodel.Build` ignored the records, so a world-space label or billboard sprite in a scene rendered as nothing, in games and in headless renders. The format left open what a label's `font` file is, how large text and sprites are when `size` or `pixelSize` is 0, which way an empty `billboard` faces, and what drives a sprite sheet's `fps`.

## Decision

`Build` records each label as a `*scenemodel.Label3D` (`Built.Labels3D`) with a ready `*text.SDFFont`, and each sprite as a `*scenemodel.Sprite3D` (`Built.Sprites3D`) with its `*Texture` (`pkg/scenemodel/billboards3d.go`). `Renderer` gives every handle the GPU resources (`setupHandleBillboards` in `pkg/scenemodel/renderer_billboards3d.go`), lays out the visible ones in `prepareBillboards` each `Prepare`, and draws them through `drawBlended`, which interleaves them with the alpha-blended parts by the same clip-space sort depth `render3d.Queue` gives those parts; the fog-volume path of `RecordScene` draws them run by run the same way. With no labels or sprites, `drawBlended` is `drawList`, so other scenes record the same commands as before.

- **Fonts**: a `.ttf` or `.otf` file (Go Regular when empty) is rasterized through `text.NewDynamicSDFFont` at 64 pixels per em with an 8-pixel spread into 512x512 bounded pages (`EnsureString` warms the label's characters and returns its `*text.SDFFont` view; see [dynamic SDF font and SDF rich text](2026-12-21-text-dynamic-sdf-richtext-4360.md)). `.json` and `.fnt` files load as prebuilt SDF fonts. The scene format's other font field, the CSG `text` shape's, is also a `.ttf` / `.otf` path, so authors use one kind of file for both.
- **Defaults**: label em height 0.25 world units (`DefaultLabel3DSize`), outline 0.1 em (`Label3DOutlineWidth`), sprite `pixelSize` render3d's 0.01, empty `billboard` is `enabled`, matching `render3d.Sprite3D`'s zero value. Labels and sprites are unlit, double-sided and alpha-blended without depth writes.
- **Color and animation**: color is read from the live `ObjectDoc`s (`modulate` up the tree, `selfModulate`, `tint`, `alpha`) like `objectColor` does for parts, and the transform, visibility and layer from the node, so cutscene animation and activation tracks work unchanged. A sprite's frame is `floor(Time * fps)` modulo the grid's cells (narrowed by `range`, `loop` and view directions as [sprite3d clips and view directions](./2026-12-21-sprite3d-clips-view-directions-4127.md) describes), and `Built.SeekTime` sets `Time`, so `RenderImageOptions.Time` renders a given frame.

## Alternatives considered

- **Put labels and sprites into `render3d.Queue` as draw items** — they would sort with the parts for free, but the queue's items index the renderer's meshes, materials and pipeline IDs, which a billboard instance buffer and an SDF atlas do not have; merging at draw time with the same depth key keeps the queue unchanged.
- **Draw them after all transparent parts, as particles are** — simpler, but a transparent pane in front of a sprite would no longer tint it, which the issue asks for.
- **Require prebuilt SDF fonts only** — no rasterization in `Build`, but agents and authors seldom have msdf-atlas-gen output, and an empty `font` would have no default to fall back on.

## Consequences

- **Benefits**: scene files draw their labels and sprites in games, the editor and headless renders; scenes without them render byte-identically.
- **Costs and known limits**: label text and font are read at `Build`, so editing them needs a rebuild (color, transform and visibility do not). A generated font holds only the label's characters. Ordering is per object center, so a label or sprite that intersects a transparent part can sort wrongly across it, as two intersecting transparent parts do. Fog volumes interleave with them only at run boundaries. `game check` and `game mv` do not yet treat `label3d.font` as a reference, as they do not for the CSG `font`.

## Verification

`pkg/scenemodel/billboards3d_test.go`: `TestLabelSprite3DGoldenRender` (golden `testdata/golden/label3d_sprite3d.png` through `RenderImage`, sprite partly behind an opaque wall), `TestLabelSprite3DHiddenRenderByteIdentical` (hidden or masked-out records render byte-identically to the scene without them), `TestSprite3DOccludedAndSortedWithTransparentParts` (opaque occlusion, a transparent pane in front tints, behind does not), `TestLabelSprite3DFollowNodesAndDocuments` (node movement, live `modulate`, `SeekTime` frames), `TestLabelSprite3DBillboardModes` and `TestLabel3DFontErrors`. `pkg/cutscene/timeline3d_billboards_test.go` drives a sprite's `x` and `tint` and a label's activation through a timeline.
