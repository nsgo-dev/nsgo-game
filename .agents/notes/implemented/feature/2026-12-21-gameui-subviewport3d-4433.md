# Agent Note: Embedded live 3D SubViewport3D widget in gameui and scenemodel

Status: implemented

## Problem

`pkg/gameui` previously had no bounded 3D viewport widget or `*.screen.yaml` node type: `scene.Overlay3D` only stacked a full-screen 2D canvas over a full-screen `gpu.View`, `scenemodel.ImageRenderer` only produced standalone CPU snapshots, and `pkg/editor/viewport3d_gpu.go` coupled hardware 3D viewport rendering directly to `*Editor`. Games building RPG character/equipment screens, 3D weapon inspection modals, animated 3D portraits, or orthographic 3D minimaps could not embed layout-participating, alpha-composited, interactive 3D sub-viewports inside `Panel`/`HBox`/`VBox`/`Grid`/`Scroll`/`Tabs` containers.

## Decision

### Package boundary and cycle avoidance (`pkg/gameui/gamewidget` and `pkg/scenemodel`)

- `pkg/scenemodel` and `pkg/render3d` already depend transitively on `pkg/gameui/gamewidget` through `pkg/resource`, while `pkg/math3d`, `pkg/scene3d`, and `nsgo/gpu` have no dependency on `pkg/gameui` or `pkg/resource`.
- `pkg/gameui/gamewidget` therefore owns the `SubViewport3D` widget, `SubViewport3DOrbit` camera/minimap math, `SubViewport3DOverlay`, and the narrow `SubViewport3DRenderer` (`RenderRGBA`) and optional `SubViewport3DGPURenderer` (`RenderGPU`) backend interfaces, keeping `gamewidget` headless-safe (`TestHeadlessPackagesExcludeDesktopAndUI`) and acyclic.
- `pkg/scenemodel/subviewport3d.go` implements both interfaces on one reusable `*scenemodel.SubViewport3DRenderer` (constructed from `*scenemodel.Built` or `*scene3d.Scene` + `[]*Drawable`, with optional `render3d.LightRig` override via `RenderImageOptions.Lights` or `DefaultSubViewport3DLights()` fallback) and supplies `scenemodel.ScreenViewports3D` for `ScreenBuildOptions.Viewports3D`, matching `resource.ScreenThemes` and `animclip.ScreenAnimations`.

### Dual rendering modes behind one widget API (`subviewport3d.go`, `root.go`, `layers.go`)

- **Hardware GPU mode (`SubViewport3DGPU`, or `SubViewport3DAuto` with `SubViewport3DOverlay`)**: mirrors [backdrop blur host sync](2026-12-21-gameui-backdrop-blur-glass.md) by walking visible widgets in `Root.AppendSubViewports3D` and `Layers.AppendSubViewports3D` with accumulated `Viewport` scaling, `KeyboardOffset`, `Transform`, and `Scroll` clip rects. `SubViewport3DOverlay.Sync` reconciles bounded `PointerEventsNone` `gpu.View` nodes with zero steady-state allocations, unmounting and marking suspended any viewport that becomes `Hidden`, zero-sized, or clipped away, and falling back to software under `SubViewport3DAuto` if `gpu.ErrUnsupported` fires or the overlay is disabled.
- **Offscreen / software fallback (`SubViewport3DSoftware`, or `SubViewport3DAuto` without GPU)**: renders through `SubViewport3DRenderer.RenderRGBA` into a versioned `core.ImageSource` sized to DPR-scaled physical pixels (aspect-preserving clamp at `MaxRenderSize`), compositing premultiplied transparent alpha over UI panels and frames. `Root.drawWidget` propagates the accumulated active clip rect so software viewports scrolled outside `Scroll` bounds suspend and skip rendering completely. `SubViewport3DUpdateOnDemand` caches frames across draws; `SubViewport3DUpdateAlways` and `RefreshRate` pace continuous updates via `Root.Update(dt)`.

### Input non-leakage, minimap preset, and `*.screen.yaml` schema (`screen_viewport3d.go`, `screen_format.go`)

- `SubViewport3D` implements `PointerHandler` (`OnPointer`), `NavHandler` (`OnNav`), and `OnWheel`. `Root` captures pointer drags on `SubViewport3D` (cancelling outer `Scroll`/`ScrollList` drags), dispatches wheel events to `SubViewport3D` before ancestor `Scroll` containers, and routes focused gamepad/keyboard directional and LB/RB zoom actions through `OnNav` before focus traversal or outer `Tabs` switching.
- `SubViewport3DPresetMinimap` (`UseMinimapPreset`, `NewMinimapCamera`) constructs a top-down orthographic camera looking along `-Y` with a yaw-rotated horizontal up vector `(-sin(yaw), 0, -cos(yaw))`, preventing gimbal singularity while supporting heading-up minimaps and orthographic zoom.
- `NodeViewport3D` (`type: viewport3d`) adds `scene`, `camera` (`ScreenCamera3DDoc`), `renderMode`, `updateMode`, `refreshRate`, `interaction`, `transparentBackground`, and `msaa` to `ScreenNodeDoc` and v2 `ScreenNodeOverride`, with strict unknown-field refusal, type-scoped validation, positive-field AST checks, deterministic canonical YAML encoding, and published `screen.v1.json` / `screen.v2.json` schemas.

## Alternatives considered

- **Import `pkg/scenemodel` directly inside `pkg/gameui/gamewidget`**: This would allow `SubViewport3D` to hold a concrete `*scenemodel.Built` field directly, avoiding a backend interface. Rejected because `pkg/scenemodel` and `pkg/render3d` import `pkg/resource`, which imports `pkg/gameui/gamewidget`, creating an immediate Go import cycle and pulling glTF/physics/audio loaders into every 2D UI-only app.
- **Mount `SubViewport3D` as a `CustomWidget` without first-class `Root` and `*.screen.yaml` support**: Reusing `Custom` would avoid edits to `Root`, `Layers`, and `screen_format.go`. Rejected because `Custom` lacks wheel-event dispatch (`dispatchWheelAt`), clip-driven draw suspension, `SubViewport3DOverlay` host synchronization, and declarative `viewport3d` schema validation in `*.screen.yaml`.
- **Use a single `SubViewport3D` mode backed only by software `ImageRenderer`**: Software-only rendering would avoid `SubViewport3DOverlay` and `gpu.View` lifecycle management. Rejected because live high-DPR 3D character inspection and animated portraits in desktop/mobile games require hardware GPU acceleration while headless tests and single-canvas UIs still need the deterministic software path.

## Consequences

- **Benefits**: Games gain layout-participating, alpha-composited, DPR-aware live 3D sub-viewports across hardware GPU and headless software paths behind one widget API, with non-leaking turntable/orbit/zoom controls, orthographic minimaps, automatic hidden/clipped suspension, zero-allocation steady-state host sync, and validated `*.screen.yaml` authoring.
- **Costs**: Callers using hardware GPU mode must mount `SubViewport3DOverlay.Node(cx)` in their view tree and attach it to `Root.SubViewport3DOverlay` or `Layers.SubViewport3DOverlay`. `pkg/gameui/forward.go`, `screen.v1.json`, and `screen.v2.json` expand to expose the new widget, overlay, and schema fields.
