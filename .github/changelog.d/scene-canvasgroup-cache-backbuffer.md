### Added

- `game/scene`, `game/sceneformat`: add `CanvasGroup` and `Layer.Isolate` offscreen subtree compositing (`ObjectDoc.CanvasGroup`, `LayerDoc.Isolate`) to eliminate double-blended overlaps with single-pass `Alpha`, `Tint`, `Blend`, `ColorMatrix`, and `Shader` compositing (#4321).
- `game/scene`, `game/sceneformat`: add `CachedGroup` and `Layer.CacheAsTexture` retained texture baking backed by `core.OffscreenImage` (with `Scope == nil` retained fallback, dirty invalidation, and `Close`/`Release` cleanup) (#4321).
- `game/scene`, `game/sceneformat`: add mid-frame `BackBufferCopy` (`ObjectDoc.BackBufferCopy`, `BuiltScene.BackBufferImage`, `BuiltScene.SetObjectDraw`) to snapshot prior drawing in viewport or rect mode for subsequent `DrawShader` passes while keeping later foreground and HUD layers unaffected (#4321).
