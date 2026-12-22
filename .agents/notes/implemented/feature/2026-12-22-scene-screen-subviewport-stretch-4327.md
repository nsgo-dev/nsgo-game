# Agent Note: Offscreen 2D SubViewport, Multi-Scene SplitScreen, and Pixel-Art StretchViewport Modes

Status: implemented

## Problem

2D rendering workflows across `pkg/scene` and `pkg/screen` lacked three offscreen and viewport-scaling primitives (#4327):

1. No public 2D `SubViewport` / render texture: games could not render an independent 2D drawing, `Scene`, or 2D-lit `Scene` into a reusable offscreen `core.ImageSource` with explicit update modes, filtering, optional shader compositing, and pointer-to-local coordinate mapping.
2. `scene.SplitScreen` bound every viewport to one `*Scene` passed to `Draw`/`HitTest` and invoked `Scene.Draw` directly, preventing independent per-viewport scenes, per-viewport `DrawLit` lighting passes, or isolated per-viewport shaders.
3. `screen.Viewport` lacked `ModeKeepWidth` / `ModeKeepHeight` aspect modes and only scaled parent drawing operations (`canvas_items` stretch mode), so rotated sprites, diagonal lines, and vector shapes rasterized at display resolution rather than locking to the virtual pixel grid.

## Decision

### Disjoint top-4-bit offscreen ID prefixes (`0xC` and `0xD`)

Extending the namespace established in [CanvasGroup Offscreen Subtree Compositing, CacheAsTexture, and Mid-Frame BackBufferCopy](2026-12-21-scene-canvasgroup-cache-backbuffer-4321.md) (`0x0..0xB << 60`), all new standalone `core.OffscreenCanvas` IDs occupy disjoint top-4-bit prefixes with non-zero lower 60 bits:

- `pkg/scene` `SubViewport` and `SplitViewport.Shader` isolation: `uint64(0xC) << 60`
- `pkg/screen` `StretchViewport`: `uint64(0xD) << 60`

Both enforce the `4096` dimension / `1 << 24` pixel area bounds and reject non-positive or non-finite inputs cleanly.

### Offscreen 2D `scene.SubViewport` (`pkg/scene/subviewport.go`)

- `SubViewport` renders into a standalone `*core.OffscreenCanvas` (prefix `0xC`) when `Scope == nil`, or a retained `*core.OffscreenImage` when `Scope != nil`.
- To avoid accumulating cleanups on the caller's `*core.Scope` across repeated resizes or recreations, `SubViewport` creates one child `ownerScope` on `Scope` (registering `closeFromOwner` inside `ownerScope.Run` so the cleanup attaches to the child scope rather than `Scope`) and a nested `imgScope` for the active `*core.OffscreenImage`. Resizing or recreating disposes the old `imgScope` before allocating the new one, `Close()` is idempotent and disposes `ownerScope` (unlinking from `Scope`), and every entry point checks `Scope.Disposed()` before touching scope APIs.
- `Render` runs synchronously inside the call, capturing the immutable snapshot untracked via `core.Untracked(ownerScope, offImg.Source)` into `cachedSrc` so callers do not subscribe to `offImg.rev` during `Render` and later external invalidations (such as `FontsChanged`) cannot overwrite `ImageSource()` with a blank frame while `pendingDraw` is nil. It applies `ClearColor` when its alpha is non-zero, respects `UpdateMode` (`SubViewportUpdateAlways`, `SubViewportUpdateWhenDirty`, `SubViewportUpdateOnce`, `SubViewportUpdateDisabled`), and tracks `RenderCount()` and `Dirty()`.
- `RenderScene` and `RenderSceneLit` temporarily fit `s.Camera.Width`/`Height` to the viewport's resolved dimensions and restore them via `defer`, keeping `Scene.DrawLit` run isolation sized accurately without mutating the caller's camera.
- `Draw(d, dstBounds)` saves and restores `d` while applying `SetImageSmoothing(Filter != SubViewportFilterNearest)` and optional `Shader`. `ToLocal` and `ToWorld` map parent pointer coordinates into logical `[0..Width, 0..Height]` or world coordinates and reject empty/degenerate bounds, out-of-bounds points, and non-finite inputs.

### Multi-scene, lit, and shaded `scene.SplitScreen` (`pkg/scene/splitscreen.go`)

- `SplitViewport` adds optional `Scene *Scene`, `DrawLit func(d *core.Drawing, mask uint32)`, and `Shader core.ShaderPaint`.
- `SplitScreen.Draw`, `HitTest`, `HitTestAll`, `DispatchPress`, and `DispatchTouch` resolve each viewport's target scene (`v.Scene` if non-nil, else the fallback `s`), save and restore every touched scene's `Camera` and `CullMask` (and `target.Camera.Width`/`Height` when `v.Scene != nil && v.Camera == nil`), wrap `v.DrawLit` in `Save`/`Restore`, and keep zero-field viewports emitting identical ops to the legacy fast path.
- When `v.Shader` is non-zero, `drawViewport` isolates the viewport into a per-slot `0xC`-prefixed `core.OffscreenCanvas` and blits it inside the viewport's clip so shader state never leaks to sibling viewports or dividers.

### `ModeKeepWidth`, `ModeKeepHeight`, and `StretchViewport` (`pkg/screen/screen.go`)

- `ModeKeepWidth` scales uniformly by `window.Width / Width` and adapts `VirtualSize.Height = window.Height / scale`; `ModeKeepHeight` scales uniformly by `window.Height / Height` and adapts `VirtualSize.Width = window.Width / scale`. `Layout`, `ViewToGame`, `GameToView`, and `SafeGameRect` reject non-finite inputs and remain exact inverses across all modes and both stretch modes.
- `Viewport.StretchMode` defaults to `StretchCanvasItems` (direct parent transform, unchanged). `StretchViewport` sizes its `0xD`-prefixed `core.OffscreenCanvas` to exact integer backing pixels (`bufW = Ceil(offW*effScale)/effScale`, `bufH = Ceil(offH*effScale)/effScale`) so `PixelSize()` matches `bufSize * scale` on every platform, clips `d` to the visible rect (`p.clipRect(window)` or `p.Rect` whenever `bufSize` exceeds `VirtualSize`), and blits via `DrawImageIn(src, rx, ry, bufW*ScaleX, bufH*ScaleY)` with `SetImageSmoothing(ViewportSmoothing)` (`false` by default for crisp pixel-art blocks) so every virtual point aligns identically to `GameToView`/`ViewToGame` with no fractional edge drift or transparent overhang seam.
- Because `screen.Viewport` is a value struct, `drawStretchViewport` scans `d.Images` and recursively `offDraw.Images` for the maximum existing `0xD` low-60 slot (`maxSlot + 1`) combined with a monotonic version counter, preventing unbounded offscreen ID growth across frames while keeping both sibling and nested `StretchViewport`s in one drawing disjoint.

## Alternatives considered

### Making `screen.Viewport` a pointer type to hold a cached offscreen ID

Changing `Viewport` methods to pointer receivers would allow storing a per-instance `offID` field directly. Rejected because `screen.Viewport` is a public value type across existing games, docs, and tests (for example `screen.Viewport{...}.Layout(win)`). Indexing per-drawing `0xD` slots from `d.Images` preserves value semantics, prevents GPU texture leaks across frames, and separates multiple viewports drawn into one `core.Drawing`.

### Mutating `SubViewport.UpdateMode` to `SubViewportUpdateDisabled` after `SubViewportUpdateOnce`

Automatically overwriting `v.UpdateMode = SubViewportUpdateDisabled` after one render mirrors Godot's internal mode flag, but surprises Go callers who inspect `UpdateMode` or later call `MarkDirty()` / `Resize()`. Tracking `lastUpdateMode` and gating `SubViewportUpdateOnce` on `!hasRendered || dirty || dimsChanged || lastUpdateMode != SubViewportUpdateOnce` gives one-shot rendering on entry and on explicit re-arming without mutating caller-owned config fields.

### Using `core.Rect` vs `core.Bounds` in `SubViewport`

NSGo's `core` package standardizes on `core.Bounds` (`Origin`, `Size`) across `SplitViewport.Region`, `CanvasGroup.Bounds`, `BackBufferCopy.Rect`, `screen.Placement.Rect`, and `RectHit`, and does not define a `core.Rect` type. Using `core.Bounds` keeps `SubViewport.Draw`, `ToLocal`, and `ToWorld` idiomatic and directly interoperable with `screen` and `scene`.

## Consequences

- **Benefits**: Games gain first-class 2D render textures (`SubViewport`) with safe `*core.Scope` cleanup, multi-scene and 2D-lit split-screen viewports without state leakage, aspect-locked `ModeKeepWidth`/`ModeKeepHeight` layouts, and true pixel-grid-locked `StretchViewport` rendering.
- **Costs**: `SplitViewport` gains three optional fields (`Scene`, `DrawLit`, `Shader`) and `screen.Viewport` gains two (`StretchMode`, `ViewportSmoothing`), all zero-value backward-compatible with zero runtime cost when unused. `StretchViewport` adds one offscreen pass per frame when opted in.
- **Verification**: Unit and pixel-readback tests in `pkg/scene/subviewport_test.go`, `pkg/scene/splitscreen_test.go`, and `pkg/screen/screen_test.go` under `-race` verify `SubViewport` scene/lit rendering, nested display in another `Scene`, all `UpdateMode`s, `FilterNearest`/`FilterLinear`, `ClearColor`, `Shader`, `Resize`, child-scope cleanup and post-disposal safety, `ToLocal`/`ToWorld`, multi-scene and `DrawLit` `SplitScreen` isolation, `ModeKeepWidth`/`ModeKeepHeight` round-trips, and `StretchViewport` 4×4 pixel-block locking on 45° rotated geometry, alongside `nsgo check`, WASM build, `staticcheck`, `changelog check`, `internal/repocheck`, and agent-note verification scripts.
