### Added

- `sceneformat`, `scenemodel`: `visibilityRange.parent` links an object to the HLOD proxy that replaces it, so the proxy and every object it replaces switch at one distance measured from the proxy's bounds and exactly one of them is drawn outside the fade band (#4086).
- `render3d`: `VisibilityRange.LinkedTo`, `DrawItem.VisibilityOrigins` and `VisibilityRange.EvaluateBands` derive and measure an HLOD hand-off, and a `fade: dependencies` item fading in gets `ResolvedDraw.InvertDither`, so it fills exactly the pixels the item fading out drops; `ResolvedDraw.LODSecondary` marks the second draw of an LOD cross-fade (#4086).
- `render3d`: custom WGSL materials apply the visibility fade by calling `visibility_dither_discard` (`VisibilityDitherWGSL`), which is prepended when the shader does not declare it, and Kage materials with a `DrawLayout` apply it automatically (#4086).
