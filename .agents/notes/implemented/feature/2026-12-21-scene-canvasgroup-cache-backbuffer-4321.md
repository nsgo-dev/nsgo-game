# Agent Note: CanvasGroup Offscreen Subtree Compositing, CacheAsTexture, and Mid-Frame BackBufferCopy

Status: implemented

## Problem

2D scenes in `pkg/scene` and `pkg/sceneformat` lacked three foundational compositing primitives (#4321):

1. No `CanvasGroup` / `Layer.Isolate` subtree isolation: `pkg/scene/modulate.go` and `pkg/sceneformat/modulate.go` multiplied parent opacity and tint onto each child sprite individually, producing double-blended overlap artifacts whenever semi-transparent parts intersected.
2. No `CacheAsTexture` retained subtree baking: static layered vector art and dense static props re-recorded and re-rasterized every frame instead of baking once into a retained `core.OffscreenImage`.
3. No mid-frame `BackBufferCopy`: `pkg/postfx` only operates at the end of a full canvas pass, preventing in-world refraction, water distortion, or frosted-glass shaders from sampling layers drawn behind them while foreground and HUD layers render crisply on top.

## Decision

### Disjoint top-4-bit offscreen ID prefixes

Building on the namespace established in [Per-sprite/per-batch GPU shaders, GPU Effect path, ColorMatrix wiring, and composable 2D FilterStack](2026-12-21-sprite-scene-gpu-shaders-filters-4333.md), all new offscreen canvas IDs occupy bit 63 (`0x8..0xB << 60`), preserving the top 4 bits on every allocation without XOR-flipping:

- `pkg/scene` `CanvasGroup` / `Layer.Isolate` / `CachedGroup` fallback: `1 << 63` (`0x8 << 60`)
- `pkg/scene` `BackBufferCopy`: `(1 << 63) | (1 << 60)` (`0x9 << 60`)
- `pkg/sceneformat` `CanvasGroup` / `BuiltLayer.Isolate` / `CacheAsTexture` fallback: `(1 << 63) | (1 << 61)` (`0xA << 60`)
- `pkg/sceneformat` `BackBufferCopy`: `(1 << 63) | (1 << 61) | (1 << 60)` (`0xB << 60`)

All offscreen dimensions clamp to `4096x4096` and enforce a `1 << 24` pixel area ceiling (matching NSGo's platform `maxOffscreenPixels`), guarding non-finite, zero, and negative inputs as safe no-ops.

### `CanvasGroup` and `Layer.Isolate` (`pkg/scene`, `pkg/sceneformat`)

- `scene.CanvasGroup` (added as `Item.CanvasGroup` and convertible via `Drawable()`) and `Layer.Isolate` capture their subtree at full internal opacity into a bounded per-frame `core.OffscreenCanvas`, then composite once onto the parent `core.Drawing` with combined `Alpha`, `Tint`, `Blend` (`core.CompositeOp`), optional `*sprite.ColorMatrix` (via `ColorMatrix.Paint()` + `Drawing.SetShader`), or custom `*core.ShaderPaint` (via `Drawing.SetShader`, binding the captured group texture as `image0`). Repeated draws in one `core.Drawing` allocate distinct per-frame slots, auto-bounds probing reuses probed subtrees across nested groups, and cycle/depth guards prevent stack overflow on self-referential groups.
- In `pkg/sceneformat`, `ObjectDoc.CanvasGroup` (`*CanvasGroupDoc`) acts as an isolation boundary in `BuiltObject.computeAppearance`: the object composes any non-isolated ancestor alpha/modulate with its own `Alpha`/`Modulate`/`CanvasGroup.Alpha`/`CanvasGroup.Tint` onto `bo.cgAlpha`/`bo.cgModulate` (treating explicit transparent `#00000000` tint/modulate as hidden) while passing `WorldAlpha = 1` and `inheritedModulate = opaqueWhite` to its subtree so `modulate.go` never double-multiplies group opacity onto children. `buildObject`, `buildSubtreeObject`, `Instantiate`, `Free`, and data-layer transitions maintain `bo.cgDrawables`/`bo.cgDrawItems`, keep subtree skeletons in `bl.Skeletons` for `BuiltScene.Update`, and invalidate affected caches.
- `LayerDoc.Isolate` / `BuiltLayer.Isolate` isolates an entire YAML layer at full internal opacity before applying scene/layer modulation once.

### `CachedGroup` and `CacheAsTexture` (`pkg/scene`, `pkg/sceneformat`)

- `scene.CachedGroup` and `Layer.CacheAsTexture` (plus `LayerDoc.CacheAsTexture`, `CanvasGroupDoc.CacheAsTexture`, `BuiltLayer.CacheAsTexture`, `BuiltScene.CacheScope`, and `BuiltScene.Close`) wrap `*core.OffscreenImage` when a `*core.Scope` is provided (via `Scope.Run` + `Scope.NewOffscreenImage`, with automatic `Resize` DPI tracking and `Release()` on cleanup). When `Scope == nil`, they retain a cached `*core.OffscreenCanvas` with identical single-record caching, dirty invalidation, and idempotent `Release()`/`Close()` semantics.
- `Layer.CacheAsTexture` bakes content in layer-local coordinates (before camera/parallax/TRS transforms) so panning or zooming `Scene.Camera` does not invalidate the cached texture, preserves `DepthSort`/`SortKey`/`SpriteSortKey`/`SortFunc`, enforces HiDPI pixel budgets when `Scope != nil && Scale == 0`, and releases recursively from `Scene.ReleaseCaches()`.

### Mid-frame `BackBufferCopy` (`pkg/scene`, `pkg/sceneformat`)

- `scene.BackBufferCopy` (`BackBufferCopyDisabled`, `BackBufferCopyRect`, `BackBufferCopyViewport`) and `ObjectDoc.BackBufferCopy` partition `Scene.Draw`, `Scene.DrawLit`, `Scene.DrawLitRange`, and `BuiltScene.Draw` (with or without `Lights2D`) into segments only when at least one visible drawable layer contains an active `BackBufferCopy` (zero overhead on the fast path), supporting `RepeatX`/`RepeatY`, `HasAltZ`, and sprite `CullMask` suppression.
- Prior layers and items draw into an offscreen segment buffer, snapshot into a per-instance offscreen slot (preserving pixels outside `Rect` without double-blending in `BackBufferCopyRect` mode by chaining through a viewport pass-through offscreen or op replay), expose the captured `core.ImageSource` via `BackBufferCopy.Image()` / `BuiltScene.BackBufferImage(objectID)` / `BuiltObject.BackBufferImage()` (and optional `OnCapture` / `OnBackBufferCapture` callbacks), and blit once onto the target so subsequent `DrawShader` drawables (including runtime hooks attached via `BuiltScene.SetObjectDraw`) sample the snapshot while foreground and HUD layers draw crisply on top.
- Multiple `BackBufferCopy` nodes in one frame allocate distinct IDs per instance and per-frame use index, chaining snapshots without cycle or overwrite.

### YAML schema, inheritance, merge, and partitioning

- `LayerDoc` / `LayerOverride` add `isolate` and `cacheAsTexture`; `ObjectDoc` / `ObjectOverride` add `canvasGroup` and `backBufferCopy`. All fields wire through `Validate`, `Clone`, `Resolve`, `Merge`, `ApplyObjectConflictField` (matched automatically by YAML field tags), `PartitionScene`, and generated JSON schemas (`tools/gameschema`).

## Alternatives considered

### Mutating the caller's `*core.Drawing` in-place during `BackBufferCopy`

Extracting recorded ops out of the caller's `*core.Drawing` mid-draw would avoid segment routing in `Scene.Draw` / `BuiltScene.Draw`. Rejected because `core.Drawing` carries unexported save/restore stacks, shader state, text font-family tracking, and pooled lease counters (`driver.Drawing.lease`), so mutating or moving buffers out of `d` risks corrupting pooled drawings or losing text/shader state. Segmenting the draw loop only when active `BackBufferCopy` markers exist preserves zero overhead on ordinary scenes and keeps `core.Drawing` immutable once recorded.

### Requiring a non-nil `*core.Scope` for `CacheAsTexture`

Mandating a `*core.Scope` would simplify `CachedGroup` to a thin wrapper over `*core.OffscreenImage`. Rejected because headless tests (`nsgotest.Render`), standalone `Scene.Draw` callers, and `sceneformat.Build` do not always own an active `*core.Scope`. Supporting `*core.OffscreenImage` when `Scope != nil` and a retained `*core.OffscreenCanvas` with identical invalidation/release semantics when `Scope == nil` makes `CacheAsTexture` work everywhere while still using platform-managed `ItemReleaseOffscreen` lifecycle when a `Scope` is present.

### Baking `Layer.CacheAsTexture` in screen space

Capturing a `SpaceWorld` layer in view coordinates (like `Layer.Filters`) would unify bounds calculation. Rejected because any camera pan or zoom would shift pixels every frame and force a full cache re-bake, defeating `CacheAsTexture`. Baking in layer-local space keeps camera movement free of cache invalidations.

## Consequences

- **Benefits**: Eliminates double-alpha overlap artifacts on multi-part characters and layers, turns static 2D subtrees into single cached texture blits across frames and camera pans, and enables mid-frame refraction/distortion shaders without affecting HUD overlays in both `pkg/scene` and `pkg/sceneformat`.
- **Costs**: `BackBufferCopyRect` on sized viewports uses a viewport pass-through offscreen canvas plus a sub-rect offscreen wrapper so prior content draws once and pixels outside `Rect` never double-blend. Scenes without `BackBufferCopy`, `CanvasGroup`, `Isolate`, or `CacheAsTexture` pay zero extra allocations or offscreen passes.
- **Verification**: Pixel-readback and unit tests in `pkg/scene/compositing_test.go` and `pkg/sceneformat/compositing_test.go` under `-race` verify uniform overlap alpha, single-invocation caching across repeated draws, mid-frame shader sampling with crisp HUD overlays, disjoint offscreen ID prefixes, YAML round-trip/validation/resolve/merge/conflict-apply/partitioning, WASM build, `staticcheck`, `tools/gameschema`, `tools/changelog`, `internal/repocheck`, and agent-note verification scripts.
