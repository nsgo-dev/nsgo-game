# Agent Note: Draw line2d and polygon2d with layer tint and object modulate, keep explicit transparent black, and refuse over-long lists

Status: implemented

## Problem

`line2d` and `polygon2d` scene objects (#4245) differed from every other 2D drawable in three ways. `drawMesh2DObject` (`pkg/sceneformat/mesh2d.go`) applied the object's `WorldAlpha`, its material opacity and the layer's alpha, but not the layer's `tintRGB`, which the layer pass hands to sprites, skeletons, tiling sprites and nine-slices, nor the object's `WorldModulate` (`modulate` and `selfModulate`). `core.ParseColor("#00000000")` returns 0, which `sprite.Line` and `sprite.Polygon` document as opaque white, so an explicit transparent color, gradient stop or vertex color drew white. A `Line` with more than 1024 `WidthCurve` or `Gradient` stops, or a mesh over the 16384-point cap, built an empty mesh and drew nothing with no error.

## Decision

- `sprite.Line` and `sprite.Polygon` gain `Tint`, with `Sprite.Tint` semantics: it multiplies every vertex color's channels, alpha included; zero and opaque white leave the mesh unchanged; any other tint with alpha 0 draws nothing. `Draw` applies it into a per-mesh scratch slice (`tintMeshVertices`) after the cached mesh is built and before the mask and blend paths, so `Tint` is never part of the cache key and changing it every frame never rebuilds; `Vertices` keeps returning the untinted mesh, so hit-testing is unaffected.
- `drawMesh2DObject` takes the layer's `tintRGB`, `alpha` and `tinted` and a pointer to the mesh's `Tint`; every layer pass (`modulate.go`, `ysort.go`, `compositing.go`) calls it. `meshModulate` composes the draw alpha as `WorldAlpha * layerAlpha * WorldModulate.alpha * material opacity` and the tint as the mesh's own `Tint` times `WorldModulate`'s RGB times the layer tint, the same order `drawTilingSpriteWithModulate` uses, sets `Tint` for the draw and restores it afterwards, so a `Tint` the game set on `BuiltObject.Line` survives. The alpha still goes through `Drawing.SetAlpha` inside `Save`/`Restore`.
- The document layer, not the sprite API, resolves the zero-color ambiguity: `parseMeshColor` maps a parsed 0 to `core.Transparent` with `core.SetColor`, NSGo's own convention for "set to transparent black", after `csscolor.Parse` has refused deferred colors. `sprite` keeps "zero draws opaque white" for Go callers and documents `core.Transparent` on `Line.Color`, `ColorStop`, `Polygon.Color` and `Polygon.VertexColors`.
- The stop cap rises to `MaxLineStops = MaxMeshPoints = 16384`, now exported. Stops are consumed by forward cursors and binary search, so one stop per point costs the same order as the points themselves, and a hand-drawn stroke that writes per-point width and color draws without resampling. `validateMesh2DResolvedFields` refuses `points`, `uv`, `vertexColors`, `widthCurve` or `gradient` lists over those caps with a `*ComponentError` whose `Field` names the list. It runs in both component validation (`ValidateComponents`, `ParseWith` with a registry) and `ExtractLine2D`/`ExtractPolygon2D`, so editors and linters report the error and `Build` fails instead of drawing nothing.

## Alternatives considered

- **Rewrite the mesh's `Color`, `Gradient` and `VertexColors` with the layer tint each frame**: every change invalidates the mesh cache, so a fading layer would retriangulate every line and polygon every frame.
- **Make the sprite API treat a zero color as transparent black**: it breaks every Go caller that leaves `Color` unset and relies on the documented white, and `core.Transparent` already exists for exactly this.
- **Resample over-long stop lists at load**: silently changes what the author wrote; with the cap at one stop per point the remaining refusal only affects lists the mesh could not draw anyway.
- **Check the list sizes only in `ExtractLine2D`/`ExtractPolygon2D`**: `Build` would fail but `ValidateComponents` would pass the same document, so an editor would accept a scene the runtime refuses.
- **Ignore the object's `WorldModulate` as before and apply only the layer modulate**: the issue asks meshes to behave as sprites do, and sprites, skeletons, tiling sprites and nine-slices all honor the object modulate.

## Consequences

- `BuiltScene.Draw` gives meshes the same layer opacity, layer tint and object modulate as sprites; scenes that set `modulate` on a `line2d` or `polygon2d` object now see it.
- `TestMesh2DHonorsLayerOpacityTintAndObjectModulate`, `TestMesh2DTransparentBlackStaysTransparent` and `TestMesh2DLongStopListsDrawOrFailWithFieldError` render through `gametest.RenderOps` or call `Build` and `ValidateComponents`; `pkg/sprite`'s internal tests cover `Tint` (no rebuild, alpha-0 tint, untinted values), `core.Transparent` vertex colors and the 2000-stop line.
- The field docs in the component schemas are unchanged, so the published `scene.v*.json` schemas need no regeneration; the limits live on the exported constants and the validation error.
