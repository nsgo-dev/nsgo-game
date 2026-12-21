# Agent Note: Real-time backdrop blur and frosted-glass surfaces in gameui and scene

Status: implemented

## Problem

`pkg/gameui` previously rendered HUD panels, themed `StyleBox` frames, and modal `Layers` with opaque or semi-transparent flat fills and shaders inside a `core.Canvas`, never exposing NSGo's native real-time backdrop filter and glass pipeline (`core.Style.BackdropFilters`, `core.Style.BackdropMaterial`, and `core.Style.GlassEffect`) behind HUD surfaces or modal menus. Games built with 2D canvases or 3D `scene.Overlay3D` views had no way to frost gameplay beneath HUD cards or smoothly animate modal background blur without breaking pointer pass-through, virtual-viewport scaling, or zero-allocation steady-state frames.

## Decision

### `BackdropEffect` and `BackdropOverlay` (`pkg/gameui/gamewidget/backdrop.go`, `pkg/scene/overlay3d.go`)

- `BackdropEffect` (`BlurRadius`, `Saturation`, `Tint`, `Material core.BackdropMaterial`, `GlassEffect`, `Disabled`) attaches to `Panel`, `StyleBox`, `VBox`, `HBox`, `Grid`, `Flow`, `AspectBox`, `Scroll`, `Tabs`, `Button`, `ColorRect`, `ScreenCanvas`, `MenuOptions.Backdrop`, `LayerOptions.Backdrop`, and `*.screen.yaml` nodes (`ScreenBackdropDoc`).
- `BackdropOverlay` mirrors `AnchorOverlay` in mounting a `PointerEventsNone` absolute `core.View` behind the `gameui` `core.Canvas` and above a 2D game canvas or 3D `gpu.View`. `scene.Overlay3D` adds a decoupled `Backdrop func(*core.Scope) core.Node` hook mounted between the 3D `gpu.View` and `Overlay3D.Canvas`, which accepts `BackdropOverlay.Node` directly without introducing a dependency from stable `pkg/scene` to experimental `pkg/gameui`.
- `Root.AppendBackdrops` and `Layers.AppendBackdrops` walk visible widgets in paint order using a 2D affine matrix (`Transform`, `Viewport` scaling/offsets, `KeyboardOffset`) and ancestor clip rectangles (`Scroll`), switching on concrete container types instead of allocating `ChildWidgets()` slices and caching stable per-widget IDs in `Root.backdropIDs`. `BackdropOverlay.Sync` compares collected `[]BackdropRegion` slices against its last synced slice and returns immediately with zero allocations when geometry and effects are unchanged.
- Each synced region maps to a clip wrapper view (`Overflow: core.Hidden` when clipped) containing a native `core.View` applying `core.Blur`, `core.Saturate`, `BackdropMaterial`, `GlassEffect` (`core.GlassRegular`), `CornerRadius`/`CornerRadii`, `Background` (`Tint`), `Transform.Rotate` (converted from radians to degrees), and `Opacity`.

### Modal layer stacking and animation (`pkg/gameui/gamewidget/layers.go`)

- `LayerOptions.Backdrop` blurs gameplay beneath modal layers, emitting its full-window region right before that layer's widgets so base HUD panels, modal backdrops, and modal cards stack in exact draw order.
- `Layer.BackdropFactor()` tracks `OpenClip`/`CloseClip` progress (supporting `*tween.Timeline` and `*animclip.Player`) or `LayerOptions.BackdropFade` when no clip is configured, including smooth mid-open reversal on close. `BackdropEffect.Scaled(factor)` scales `BlurRadius` and interpolates `Saturation` toward 1 while keeping `Tint` unscaled so `BackdropRegion.Opacity` applies alpha once without double-attenuation.

### Single-canvas fallback and `*.screen.yaml` schema (`backdrop_fallback.go`, `screen_backdrop.go`)

- `BackdropFallback` provides an optional cached downsampled 3-pass separable box blur with Rec.709 saturation adjustment for single-canvas compositions or targets without native backdrop filters. When `BackdropOverlay` is attached, canvas drawing skips fallback blur and `Tint` fills so native glass owns the surface; when neither native overlay nor a `BackdropFallback` source image is supplied, surfaces degrade cleanly to `BackdropEffect.Tint` (suppressing opaque default panel fills).
- `ScreenBackdropDoc` (`blurRadius`, `saturation`, `tint`, `material`, `glassEffect`) is validated strictly in `ValidateScreen` (refusing unknown fields, unsupported node types, empty `backdrop: {}`, negative numbers, invalid CSS colors, and unknown material names), supported in v2 fragment `overrides:`, and reflected into published `screen.v1.json` / `screen.v2.json` schemas.

## Alternatives considered

- **Import `pkg/gameui` inside `pkg/scene` to embed `*gameui.BackdropOverlay` directly on `Overlay3D`**: Embedding the concrete type would save callers passing `ov.Backdrop = overlay.Node`, but `pkg/scene` is `Stable` while `pkg/gameui` is `Experimental` (`TestStabilityTable` and architecture boundaries prohibit stable packages depending on experimental ones). A `func(*core.Scope) core.Node` slot keeps `pkg/scene` independent and accepts `BackdropOverlay.Node` with zero boilerplate.
- **Render real-time blur inside the `gameui` `core.Canvas` via Kage shaders**: A canvas shader only sees pixels already drawn inside that single `core.Canvas`, not the underlying 2D game canvas or 3D `gpu.View` compositor layer underneath. Native `BackdropOverlay` views leverage platform compositor blur (CoreAnimation / Material / RenderEffect / CSS `backdrop-filter`) directly over live 2D and 3D surfaces, while `BackdropFallback` covers single-canvas and no-compositor targets.
- **Walk containers through the `Container.ChildWidgets()` interface during backdrop collection**: `Panel.ChildWidgets()` and `ScreenCanvas.ChildWidgets()` allocate a new slice on every call, breaking zero-allocation steady-state sync. Switching on concrete container types in `collectWidgetBackdrops` avoids per-frame allocations while still falling back to `ChildWidgets()` for user `CustomContainer` widgets.

## Consequences

- **Benefits**: HUD panels, themed `StyleBox` frames, `*.screen.yaml` layouts, and modal `Layers` gain native compositor frosted glass over 2D and 3D views with smooth modal open/close animation, zero steady-state allocations, software separable-blur fallback, clean tint degradation, and full `nsgo_noshader` compatibility.
- **Costs**: `BackdropOverlay` requires callers using native compositor blur to mount `overlay.Node(cx)` between the gameplay view and the `gameui` canvas (or assign `Overlay3D.Backdrop`). `pkg/gameui/forward.go`, `screen.v1.json`, and `screen.v2.json` expand to expose the backdrop types and YAML schema fields.
