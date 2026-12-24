---
title: scene
description: World and screen layers, hit testing, scene stacks and transitions.
group: Core Concepts
order: 20
---

`game/scene` composes ordered world- and screen-space layers, hit-tests sprites and custom drawables in view coordinates, and manages scene lifecycles, overlay stacks, and animated transitions.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/scene"
```

## Scene, layers, and drawables

A `Scene` holds a shared `*tilemap.Camera` and a slice of `*Layer` values drawn in stable ascending `Order`. Each layer operates in either `SpaceWorld` (drawn under `Scene.Camera`) or `SpaceScreen` (drawn directly in view space for HUD elements):

```go
sc := scene.NewScene(cam)

terrain := sc.AddLayer(scene.NewLayer("terrain", scene.SpaceWorld, 0))
terrain.AddTilemap(levelMap)

actors := sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 10))
actors.AddBatch(actorBatch)

hud := sc.AddLayer(scene.NewLayer("hud", scene.SpaceScreen, 100))
hud.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
	drawMinimap(d)
}))
```

- **Items**: a layer accepts `AddTilemap`, `AddTileLayer`, `AddBatch`, `AddDrawable`, or an explicit `AddItem(scene.Item{...})`. Items inside a layer draw in stable ascending `Z`.
- **Parallax, autoscroll, scroll limits, repeat & `FollowViewport`**: `SpaceWorld` layers support `ParallaxX` / `ParallaxY` scroll factors (0 pins a layer against camera translation, 0.5 scrolls at half speed, 1.0 matches the camera, >1.0 scrolls faster for foregrounds; start with `scene.NewParallaxLayer` or `Layer.SetParallax`), `OffsetX` / `OffsetY`, continuous drift via `AutoscrollX` / `AutoscrollY` (advanced by `Layer.Step(dt)` and `Scene.Update(dt)` and wrapped cleanly into `[0, RepeatWidth)` / `[0, RepeatHeight)` when repeat is enabled), seamless tiling via `RepeatX` / `RepeatY` with `RepeatWidth` / `RepeatHeight`, camera zoom/rotation decoupling via `IgnoreCameraZoom` and `IgnoreCameraRotation`, and optional per-axis scroll clamp bounds via `LimitBeginX`/`LimitBeginY` and `LimitEndX`/`LimitEndY` (`nil` = unbounded). `SpaceScreen` layers can set `FollowViewport: true` with `FollowViewportScale` (default `1`) to track camera translation, zoom (unless `IgnoreCameraZoom`), and rotation (unless `IgnoreCameraRotation`) consistently across `Draw` and `HitTest`. YAML scenes (`game/sceneformat`) expose `parallaxX`, `parallaxY`, `autoscrollX`, `autoscrollY`, `repeatX`, `repeatY`, `repeatWidth`, `repeatHeight`, `ignoreCameraZoom`, `ignoreCameraRotation`, `limitBeginX`, `limitBeginY`, `limitEndX`, `limitEndY`, `followViewport`, and `followViewportScale` with identical camera semantics ([Editor & Scene Format](editor.md)).
- **Layer tint, opacity, transform & whole-scene tint**: `Layer.Tint` and `Layer.Opacity` (via `NewLayer`, `NewParallaxLayer`, or `Layer.SetOpacity`; zero on a struct literal defaults to opaque `1`) multiply the color and alpha of every sprite, tilemap, and custom drawable in the layer, while `Scene.Tint` multiplies every layer in the scene at once (for night tints or world damage flashes). `Layer.Scale` (via `Layer.SetScale`, defaulting to `1` on struct literals) and `Layer.Rotation` (clockwise radians) transform layer content and invert identically in `HitTest`. Captured on macOS (tinted clouds layer plus inherited object `modulate` vs non-inherited `selfModulate`): [before](../../screenshots/scene-modulate/before.png), [after](../../screenshots/scene-modulate/after.png).
- **Visibility layers & multi-scene split-screen (`SplitScreen`)**: set `Layer.VisibilityLayers` (a 32-bit bitmask, `0` = visible in all viewports) and match it against `Scene.CullMask` or per-viewport `SplitViewport.CullMask` so player-specific markers or minimap layers draw and hit-test only in matching split-screen viewports. Each `SplitViewport` can also set an independent `Scene *Scene` (routed through `Draw`, `HitTest`, `HitTestAll`, `DispatchPress`, and `DispatchTouch`), a per-viewport `DrawLit func(d *core.Drawing, mask uint32)` lighting callback, and an isolated per-viewport `Shader core.ShaderPaint` without leaking clip, transform, shader, or camera state to sibling viewports. Declare human-readable names under `visibilityLayers` in `game.yaml` and reference them from YAML scenes via `visibilityLayers`.
- **Layer mask, blend & filter stacks (`Layer.Mask`, `Layer.Blend`, `Layer.Filters`)**: set `Layer.Mask` (`*sprite.Mask`, including geometric, `PathMask`, `AlphaMask`, and `Inverse` cutout masks) to clip an entire layer's drawing and `HitTest` in layer coordinates, set `Layer.Blend` (`core.CompositeOp`) to composite the layer with any W3C blend mode (both directly and under `Layer.Isolate` / `Layer.CacheAsTexture`), or attach a `*sprite.FilterStack` (`DropShadowFilter`, `GlowFilter`, `BlurFilter`, `ColorMatrixFilter`, `ChainFilter`) to composite the entire layer into one reusable padded offscreen canvas and apply the filter stack once, so overlapping sprites isolate cleanly without double-shadowing each other and filter overflow never clips. Call `Layer.DisposeFilters()` when tearing down the layer; `-tags nsgo_noshader` degrades cleanly without shader ops.
- **Offscreen subtree compositing (`CanvasGroup`, `Layer.Isolate`, `clipChildren`)**: wrap overlapping sprites, tilemaps, or custom drawables in a `scene.CanvasGroup` (or set `Layer.Isolate = true`) to render the subtree at full internal opacity into a bounded per-frame `core.OffscreenCanvas` and composite once with `Alpha`, `Tint`, `Blend` (`core.CompositeOp`), optional `ColorMatrix`, or custom `Shader` (`*core.ShaderPaint` via `Drawing.SetShader`), eliminating double-blended overlaps. YAML scenes expose `ObjectDoc.CanvasGroup` (`canvasGroup`), `LayerDoc.Isolate` (`isolate`), and Godot-style `ObjectDoc.ClipChildren` (`clipChildren: disabled | only | andDraw`): `"only"` clips descendant subtrees to the parent's non-transparent alpha via `core.OffscreenCanvas` + `CompositeDestinationIn` without drawing the parent itself, and `"andDraw"` draws the parent behind the clipped child subtree (with matching `HitTest` clipping and nesting support).
- **Retained texture baking (`CachedGroup`, `Layer.CacheAsTexture`)**: bake static 2D subtrees once into a retained `*core.OffscreenImage` (when a `*core.Scope` is provided, or a retained `core.OffscreenCanvas` fallback when nil) and blit the cached texture across frames without re-invoking subtree draw callbacks until `Invalidate()` / `Layer.InvalidateCache()` is called or bounds, scale, DPI, or `ContentVersion` change. Release cached surfaces with `CachedGroup.Release()` / `Close()`, `Layer.ReleaseCache()`, `Scene.ReleaseCaches()`, or `BuiltScene.Close()`. YAML scenes expose `LayerDoc.CacheAsTexture` (`cacheAsTexture`) and `CanvasGroupDoc.CacheAsTexture` (`cacheAsTexture`).
- **Mid-frame screen snapshots (`BackBufferCopy`)**: place a `scene.BackBufferCopy` (`BackBufferCopyViewport`, `BackBufferCopyRect`, or `BackBufferCopyDisabled`) at any Z position in a layer (or `ObjectDoc.BackBufferCopy` in YAML) to snapshot all prior drawing into a bounded per-frame `core.OffscreenCanvas`, blit it seamlessly back to the target, and expose the captured `core.ImageSource` via `BackBufferCopy.Image()` (or `BuiltScene.BackBufferImage(objectID)` / `BuiltObject.BackBufferImage()`) to subsequent `DrawShader` drawables in the same frame while keeping foreground layers and HUD crisp on top.
- **Offscreen 2D `SubViewport` (render texture)**: use `scene.NewSubViewport(w, h)` (or `scene.NewSubViewportWithScope(cx, w, h)` to tie a retained `*core.OffscreenImage` to a child scope of `cx`) to render arbitrary drawings (`Render`), scenes (`RenderScene`), or 2D-lit scenes (`RenderSceneLit`) into an offscreen surface with configurable `Scale`, `ClearColor` (including transparent `0`), `Filter` (`SubViewportFilterLinear` vs `SubViewportFilterNearest`), `UpdateMode` (`SubViewportUpdateAlways`, `SubViewportUpdateWhenDirty`, `SubViewportUpdateOnce`, `SubViewportUpdateDisabled`), and optional `Shader`. Bind the result anywhere with `ImageSource()`, blit it with `Draw(d, dstBounds)`, map parent pointer points into viewport or world coordinates with `ToLocal` / `ToWorld`, resize with `Resize(w, h)`, and release early with `Close()`.
- **Y-sorting (`DepthSort = scene.SortY`)**: sorts sprites, custom `Drawable`s, and tiles from any `tilemap.TileLayer` with `YSort: true` in one stable painter's-order list by ascending Y (with optional `SortKey` / `SpriteSortKey` overrides and per-tile `sort_origin_y` offsets), preserving `Batch.Shader`, `Batch.ColorMatrix`, `Batch.ReduceFlashes`, and whole-batch `Batch.Filters` isolation. Non-Y-sorted tilemap layers before Y-sorted layers draw behind sprites, and trailing non-Y-sorted layers (such as roofs) draw above them; use `AddTileLayer(m, layer)` to bind a single tile layer to a specific scene layer. YAML scenes (`game/sceneformat`) support `topLevel` (transform-independent children that keep parent lifetime, visibility, and data layers), `zAsRelative` (propagating `BuiltObject.WorldZ`), layer and subtree `ySort` / `ySortOrigin` (interleaving `BuiltLayer.Map` Y-sort tile rows with matching reverse-order `BuiltScene.HitTest`), and the built-in `remote_transform2d` component for cycle-safe selective cross-layer transform syncing.
- **`Drawable`**: wraps custom `Draw`, `Update`, `Hit`, `OnPress`, and `OnTouch` hooks with its own `Z` and `Visible` flag. Its zero value has `Visible: false`; start with `scene.NewDrawable(fn)`.
- **`Scene.Update(dt)`** advances `Camera`, layer autoscroll (`Layer.Step`), tilemaps, and custom drawables in layer order; **`Scene.Draw(d)`** draws every visible layer matching `Scene.CullMask` while preserving `d`'s transform and paint state.
- **2D camera follow rig and trauma shake**: pair `Scene.Camera` with `tilemap.CameraRig` for drag margins (`DeadZone` / `DragMargins`), velocity look-ahead, target offset, separate position/rotation/zoom smoothing, and smoothed bounds transitions, and call `Camera.AddTrauma` for additive noise-based offset and roll shake ([tilemap](tilemap.md#follow-rig-camerarig)). YAML scenes can author these settings under `camera.follow` and `camera.shake` and instantiate them via `BuiltScene.NewCamera()` and `BuiltScene.NewCameraRig(cam)`.

## Hit testing and input dispatch

`Scene.HitTest(p)` tests view-space point `p` in reverse draw order (highest `Layer.Order`, then highest item/sprite `Z`), converting `p` via `Camera.ViewToWorld` on `SpaceWorld` layers and testing `p` directly on `SpaceScreen` layers:

```go
if hit, ok := sc.HitTest(ev.Position); ok {
	if hit.Sprite != nil {
		selectUnit(hit.Sprite, hit.Point)
	}
}
```

Use `HitTestAll(p)` to retrieve every overlapping target from topmost to bottommost.

### Custom hit shapes and callbacks

By default, sprites hit-test against their transformed untrimmed frame bounds (`SpriteContains` / `SpriteToLocal`). Override hit geometry or attach direct press/touch handlers with `SetSpriteHit` (and remove with `ClearSpriteHit`):

```go
sc.SetSpriteHit(&coinSprite, scene.HitOptions{
	Hit: scene.SpriteLocalHit(&coinSprite, scene.CircleHit(core.Point{X: 8, Y: 8}, 7)),
	OnPress: func(hit scene.HitResult, ev core.PressEvent) {
		collectCoin()
	},
})
```

Built-in `HitFunc` helpers: `RectHit(bounds)`, `CircleHit(center, radius)`, `PolygonHit(vertices...)`, `SpriteLocalHit(sp, local)`, `AlphaHit(atlas, sp, alphaThreshold)`, and `AlphaHitAffine(atlas, frame, world, alphaThreshold)`. `SpriteToLocal` and `AlphaHit` invert the sprite's full 2D affine transform including trim offsets, origins, rotation, scale, `SkewX`/`SkewY`, and sprite/frame flips (`alphaThreshold == 0` defaults to `1`). Set `HitOptions{Ignore: true}` or `EventMode: scene.EventNone` to exclude decorative items from hit testing; `EventPassive` skips the item itself while allowing descendant subtrees in `BuiltScene` to receive events.

Route view events directly to the topmost interactive hit target with `sc.DispatchPress(ev)` and `sc.DispatchTouch(ev)` (decorative non-interactive and `EventNone`/`EventPassive` items pass through; when a target sets `OnPress` without `OnTouch`, `DispatchTouch` falls back to `OnPress` on `TouchStart`).

### Stateful pointer lifecycle, capture, and cursors

Create `d := sc.NewPointerDispatcher()` (or `built.PointerDispatcher()` on a `*sceneformat.BuiltScene`) for multi-pointer `PointerDown`, `PointerUp`, `PointerMove`, `PointerEnter`, `PointerLeave`, `PointerCancel`, and `PointerWheel` dispatch with `EventMode` (`EventAuto`, `EventPassive`, `EventNone`), pointer capture (`Capture(pointerID, target)`, `ReleaseCapture(pointerID)`), `StopPropagation()` / `StopImmediatePropagation()`, and resolved hover/drag `Cursor() core.Cursor`:

- **Hover & drag capture**: moving across overlapping targets fires exact `PointerEnter`/`PointerLeave` transitions (including when a hovered target hides or switches to `EventNone`). Calling `Capture(pointerID, target)` routes subsequent move, up, and cancel events directly to `target` even while dragging off-target, auto-releasing on `PointerUp`/`PointerCancel` and reconciling hover at the release position.
- **Hierarchy propagation & exact picking in `sceneformat.BuiltScene`**: `BuiltScene.HitTest` / `HitTestAll` pick retained `graphics2d` shapes (including holes and strokes), concave/multi-hole/inverted `polygon2d` meshes, open/closed/dashed `line2d` strokes (including width curves and end caps, excluding alpha-0 `antialiased` fringes), `Sprite.Frame.Shapes`, optional alpha-threshold picking (`HitMode` / `AlphaHitThreshold`), flipped sprites around non-centered origins, and `RepeatX`/`RepeatY` layers. `BuiltScene.PointerDispatcher()` propagates events in `capture -> target -> bubble` order along `BuiltObject.Parent` chains with ancestor-aware `PointerEnter`/`PointerLeave` and inherited `Cursor` hints.

## Manager, stacks, and transitions

`Manager` owns a stack of `*Controller` scenes under a parent `*core.Scope`. Every entered scene receives its own child `*core.Scope` in `Enter(cx)`, so loops, signals, timers, and audio created under `cx` are automatically disposed when the scene exits:

```go
mgr := scene.NewManager(cx)

play := &scene.Controller{
	Scene: gameScene,
	Enter: func(scx *core.Scope) {
		// Resources owned by this scene's child scope
		startLevelMusic(scx)
	},
	Pause:  func() { pauseSimulation() },
	Resume: func() { resumeSimulation() },
	Exit:   func() { cleanupLevel() },
	Update: func(dt time.Duration) {
		gameScene.Update(dt)
	},
}

pauseMenu := &scene.Controller{
	Scene:       pauseScene,
	Transparent: true, // draws the paused scene underneath
}

mgr.Switch(play, scene.Fade(400*time.Millisecond, core.RGB(0x000000)))
// Push an overlay with or without a transition (keeping play alive underneath):
mgr.PushWithTransition(pauseMenu, scene.Slide(250*time.Millisecond, scene.DirectionUp))
// Pop with a transition to exit pauseMenu and resume play on completion:
mgr.PopWithTransition(scene.Slide(250*time.Millisecond, scene.DirectionDown))
```

### Transitions

Pass a `*Transition` to `mgr.Switch(next, tr)`, `mgr.Reload(tr)`, `mgr.PushWithTransition(next, tr)`, or `mgr.PopWithTransition(tr)`:

| Helper | Visual behavior |
| --- | --- |
| `Fade(d, color)` | Fades outgoing scene to `color` over the first half, then reveals incoming scene over the second half (crossfades when `color` is transparent/0). |
| `Crossfade(d)` | Crossfades directly from outgoing to incoming scene over `d`. |
| `Wipe(d, dir)` | Clips scenes along an edge moving in `DirectionLeft`, `DirectionRight`, `DirectionUp`, or `DirectionDown`. |
| `Slide(d, dir)` | Slides the incoming scene in along `dir` over a stationary outgoing scene (and on `PopWithTransition`, slides the popped overlay out along `dir` over the stationary underlying scene). |
| `Push(d, dir)` | Slides both outgoing and incoming scenes simultaneously along `dir` (room-scroll style). |
| `Iris(d, center, out)` | Circular iris wipe opening outward (`out: true`) or closing inward (`out: false`) around `center` (normalized `[0, 1]` or canvas-space points) reaching the farthest corner. |
| `ClockWipe(d, startAngle)` | Radial angular sweep across `2π` clockwise from `startAngle` radians. |
| `Dissolve(d, maskImage, feather)` | Luma/gradient wipe (when `maskImage` is non-nil) or deterministic seeded noise dissolve over offscreen scene captures with soft edge width `feather` in `[0, 1]`; falls back to crossfade under `-tags nsgo_noshader`. |
| `ShaderTransition(d, program, uniforms)` | Captures outgoing (`image0`) and incoming (`image1`) scenes into reusable offscreen inputs and shades with a custom Kage `*core.ShaderProgram` (auto-populating `Progress` when declared); falls back to crossfade when `program` is nil. |
| `CustomTransition(d, draw)` | Calls your custom draw function with eased `progress` in `[0, 1]` plus `drawOld` and `drawNew`. |

Set `tr.Curve` to any `core.Curve` easing function. While a transition runs (`mgr.Transitioning()`), the incoming scene enters immediately while outgoing scenes stay alive to render until completion, then exit and dispose their child scopes (`PopWithTransition` resumes the underlying scene once the popped overlay finishes exiting; on an empty or single-scene stack `PopWithTransition` is a safe no-op).

Drive the manager from your `gameloop.Loop` and `core.Canvas`:

```go
// In Loop.Update:
mgr.Update(dt)

// In Canvas.Draw (automatically subscribes to scene changes & transitions):
mgr.Draw(d, size, alpha.Get())
```

### Background scene loading (`SwitchWhenLoaded`) and `Reload`

To load a level scene file and all of its dependencies in the background before switching, register the scene on an `assets.Group` with `AddScene` and call `mgr.SwitchWhenLoaded`:

```go
levelGroup := assetsMgr.Group("level2").
	AddScene("level2", "scenes/level2.scene.yaml", nil)

mgr.OnLoadError = func(err error) { showLoadError(err) }
mgr.LoadingView = func(cx *core.Scope, g scene.Loader) core.Node {
	return assets.LoadingScreen{Manager: assetsMgr, Group: g.Name(), Title: "Loading level…"}
}

mgr.SwitchWhenLoaded(levelGroup, func() *scene.Controller {
	built, _ := levelGroup.Scene("level2")
	return newLevelController(built)
}, scene.Fade(250*time.Millisecond, core.RGB(0x000000)))
```

`SwitchWhenLoaded` keeps the current scene running (and mounts `Manager.LoadingView` in `Manager.View` when set) until `levelGroup` finishes loading, then calls `next` on the engine goroutine and switches with `transition`. Reactive accessors `mgr.Loading()`, `mgr.LoadingGroup()`, and `mgr.LoadErr()` let custom overlays observe the load state. If loading fails, `OnLoadError` runs and the current scene stays active; if `Switch`, `Push`, `PushWithTransition`, `Pop`, `PopWithTransition`, `Reload`, another `SwitchWhenLoaded`, or `ReleaseGroup` runs before loading finishes, the pending switch is cancelled.

Call `mgr.Reload(transition)` to restart the active top controller: it exits the top controller (disposing its child `*core.Scope`) and re-enters it in a fresh child scope, optionally across a transition, without disturbing any scenes underneath it on the stack.

To inspect every resource a YAML scene file needs (including instanced and inherited scenes, tilemaps, tilesets, chunk folders, images, atlases, materials, 2D and 3D particle emitters, particle effects and the emitter files they name, models, sounds, and skeletal rigs) in deterministic sorted order, call `sceneformat.Dependencies(doc, scenes)` or run `go tool game deps <scene>`. For 3D scenes built with [`game/scenemodel`](scenemodel.md), material files may reference `.ktx2` textures and glTF models may use `KHR_texture_basisu` so textures upload compressed through `render3d.LoadKTX2` instead of CPU-decoding PNG or JPEG.

## 2D layers over a 3D view (`Overlay3D`)

`Overlay3D` renders 2D screen-space layers (`SpaceScreen`), standalone `*sprite.Batch`es, and custom draw callbacks in a transparent `core.Canvas` stacked directly over a 3D `gpu.View` (and beneath any native NSGo HUD views in `gpu.ViewProps.Children`):

```go
ov := scene.NewOverlay3D(cx)
ov.Scene = hudScene      // draws visible SpaceScreen layers (SpaceWorld layers are skipped)
ov.AddLayer(crosshair)   // extra 2D layers merged by stable ascending Layer.Order
ov.AddBatch(markerBatch) // standalone sprite batches drawn over the layers
ov.Viewport = &screen.Viewport{Width: 320, Height: 180, Mode: screen.ModeFit}

// Mount directly over a 3D gpu.View:
return ov.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady:     onReady,
	OnFrame:     onFrame,
	Children:    nativeHUDViews, // rendered above the 2D overlay canvas
})
```

- **Draw order**: visible `SpaceScreen` layers from `Scene` and visible `Layers` merge in stable ascending `Layer.Order`, followed by `Batches` in slice order and `OnDraw` (wrapped in `Save`/`Restore`). Set `Overlay3D.Backdrop` (for example `backdropOverlay.Node` from `game/gameui`) to mount non-blocking backdrop blur views between the 3D `gpu.View` and the 2D overlay canvas. Call `Scene.DrawScreenLayers(d)` directly if you manage your own canvas.
- **Transparency & virtual viewports**: the overlay canvas has no background fill so transparent regions reveal the 3D scene underneath and semi-transparent sprites alpha-blend over it. When `Viewport` is set with a zero `BarColor`, letterbox and pillarbox margins stay transparent instead of painting opaque black bars over the 3D view; set `BarColor` explicitly (such as `core.RGB(0x000000)`) to draw bars.
- **Pointer pass-through & hit testing**: by default the overlay canvas sets `core.PointerEventsNone` so clicks and touches pass straight through to the 3D `gpu.View`. Set `Interactive: true` (or `OnPress`) to handle pointer events directly on the overlay canvas, or call `ov.HitTest`, `ov.HitTestAll`, `ov.DispatchPress`, and `ov.DispatchTouch` manually with the view size.
- **3D-to-2D projection**: map a 3D world position through a column-major view-projection matrix (such as `cam.ViewProj()` from `game/scene3d`) into 2D overlay coordinates with `scene.ProjectToOverlay(cam.ViewProj(), p.X, p.Y, p.Z, viewW, viewH)` (or `ov.Project(cam.ViewProj(), p.X, p.Y, p.Z, windowSize)` to convert into `ov.Viewport`'s virtual coordinates) so 2D health bars, reticles, and markers track 3D objects accurately. Call `ov.Invalidate()` (or `ov.SetHidden(bool)`) whenever dynamic 2D overlay state changes.
## Native HUD over a 3D view (`HUD3D`)

`HUD3D` composes native NSGo views (`ui.Button`, `ui.Card`, `ui.Badge`, `ui.Progress`, `ui.Switch`, `core.Text`, and custom `core.View` trees) over a 3D `gpu.View` with automatic safe-area insets, reactive visibility toggling, and mouse/touch pass-through:

```go
hud := scene.NewHUD3D(cx)
hud.Padding = core.All(12)

// Decorative readout: mouse and touch pass straight through to the 3D scene.
hud.AddPassThrough(scene.HUDTopLeft, ui.Badge{Text: "HP 100"})

// Interactive controls anchored to safe-area corners:
hud.AddAt(scene.HUDTopRight, ui.Button{
	Text:    "Pause",
	OnPress: togglePause,
})
hud.AddAt(scene.HUDBottomRight, ui.Button{
	Text:    "Jump",
	OnPress: triggerJump,
})

// Mount directly over a 3D gpu.View:
return hud.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady:     onReady,
	OnFrame:     onFrame,
	OnPress:     pick3DObject,
})
```

- **Mouse and touch pass-through**: the HUD overlay container uses `core.PointerEventsBoxNone` so interactive HUD controls handle clicks and touches directly while open regions pass mouse and touch events unobstructed to the 3D view underneath. Mark decorative elements (such as crosshairs or score readouts) with `AddPassThrough` (or `HUDSlot{PassThrough: true}`) to apply `core.PointerEventsNone`. That also removes every view inside the slot from hit testing, so a button placed with `AddPassThrough` never receives a click or tap: add interactive controls with `AddAt`. An `AddAt` slot (other than `HUDFull`) absorbs the mouse buttons and touches that land on it, stopping `OnTouch` from bubbling, so a viewport that holds the HUD layer and orbits from `OnMouseDown` or `OnTouch` never hears input meant only for a HUD control. A touch event that also moves, lifts or puts down a finger outside the slot (iOS reports every finger that moved in a frame in one event) still reaches the viewport, so holding a HUD button never hides another finger's orbit drag; read the fingers you own from `ev.Touches` by ID.
- **Anchors & custom layouts**: place widgets with `AddAt` / `AddPassThrough` / `AddSlot` at any of the 9 safe-area anchors (`HUDTopLeft`, `HUDTopCenter`, `HUDTopRight`, `HUDCenterLeft`, `HUDCenter`, `HUDCenterRight`, `HUDBottomLeft`, `HUDBottomCenter`, `HUDBottomRight`) or `HUDFull`, or add custom pass-through containers directly with `Add` / `Children`.
- **Safe-area insets**: `core.EnvSafeArea` padding is applied automatically (combined with `HUD3D.Padding`) so HUD controls stay clear of notches, status bars, and home indicators and adapt reactively on rotation. Set `IgnoreSafeArea: true` or call `hud.SetSafeArea(false)` to disable it.
- **Visibility toggle**: call `hud.SetHidden(true)`, `hud.SetVisible(false)`, or `hud.Toggle()` to hide the HUD (`core.DisplayNone` + `core.PointerEventsNone`) without remounting HUD state; while hidden, all clicks and touches reach the 3D view.
- **Composing with 3D input wrappers or 2D overlays**: use `hud.Wrap(cx, view3D)` to Z-stack the HUD as a sibling over any already-built 3D view (for example a `gpu.View` wrapped in a `core.View` handling `OnMouseDown`, `OnMouseMove`, and `OnTouch` for 3D camera orbit), or mount `hud.Layer(cx)` directly inside `gpu.ViewProps.Children` above a 2D overlay canvas.

## Switching between 2D and 3D scenes

`Manager.View(opts)` mounts a reactive view host that switches seamlessly between 2D canvas scenes (`Controller.Scene` / `Controller.Draw`) and 3D or native view scenes (`Controller.View`, such as `gpu.View` or `Overlay3D.View`) while every scene shares the same `*input.Actions` and the same `*sound.Mixer`:

```go
mgr := scene.NewManager(cx)
actions.WatchKeys(cx) // keys reach Actions whether or not the stage holds focus
mgr.Actions = actions // set before mgr.View: attached to the persistent stage view, survives 2D <-> 3D switches
mixer := sound.NewMixer(cx, "game.sound") // on the Manager's scope, not a scene's, so music plays on across switches
mixer.Music("music").Play(theme, 0) // started once here, so no scene owns it

var overworld2D, dungeon3D *scene.Controller
overworld2D = &scene.Controller{
	Scene: mapScene,
	Update: func(dt time.Duration) {
		if mgr.Actions.JustPressed("enter_3d") {
			mgr.Switch(dungeon3D, scene.Fade(400*time.Millisecond, core.RGB(0x000000)))
		}
	},
}
dungeon3D = &scene.Controller{
	View: func(scx *core.Scope) core.Node {
		return ov.View(scx, gpu.ViewProps{
			Style:       core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady:     onReady,
			OnFrame:     onFrame,
		})
	},
	Update: func(dt time.Duration) {
		if mgr.Actions.JustPressed("exit_3d") {
			mgr.Switch(overworld2D, scene.Fade(400*time.Millisecond, core.RGB(0x000000)))
		}
	},
}

mgr.Switch(overworld2D, nil)
return mgr.View(scene.HostOptions{
	Alpha:    func() float64 { _ = frameTick.Get(); return alpha },
	Viewport: &viewport,
	Children: persistentHUD,
})
```

- **Stable GPU view mounting**: each entered scene receives a unique instance ID rendered via `core.Each`. Mounted 3D `gpu.View` surfaces and GPU pipelines stay alive across transition frames and across `Push`/`PushWithTransition`/`Pop`/`PopWithTransition` of 2D overlays (transparent or opaque), and unmount cleanly when the scene exits.
- **View scope**: the `cx` passed to `Controller.View` is the mounted row's scope, not the scope `Enter` receives. When a scene leaves, `Exit` runs and `Enter`'s scope is disposed first, then the row and everything created under `View`'s `cx` are unmounted in the same `Switch`, `Pop`, or transition step, so no frame or `OnFrame` callback runs in between. Create the state a 3D view reads every frame in `View` or on the Manager's scope.
- **Transitions across 2D ↔ 3D**: between pure 2D scenes, `Wipe`, `Slide`, `Push`, `Iris`, `ClockWipe`, `Dissolve`, `ShaderTransition`, and `CustomTransition` render through the top overlay canvas for exact pixel parity with `Manager.Draw`. Across a `Controller.View` boundary, `Fade(d, color)` fades through `color` on the overlay canvas; `Crossfade(d)` animates wrapper `Opacity`; `Slide(d, dir)` and `Push(d, dir)` animate wrapper translation transforms without resizing GPU surfaces; `Wipe`, `Iris`, `ClockWipe`, `Dissolve`, and `ShaderTransition` fall back to smooth wrapper `Opacity` crossfade; and `CustomTransition` (or a built-in transition whose `Draw` you replaced) draws overlay effects above the active view. A `Transition` with a nil `Draw` shows the incoming scene for its whole `Duration`, as `Manager.Draw` does.
- **Shared input**: `Manager.View` attaches `Manager.Actions` to its persistent stage view when `View` is called, so set `Actions` first. Key events reach the stage only while it holds focus: pass `HostOptions.Ref` and call its `Focus()` once mounted (focus and pointer lock then survive every switch), or call `Actions.WatchKeys` as above. `Switch`, `Push`, `PushWithTransition`, `Pop`, and `PopWithTransition` call `Actions.Reset()` by default so transient press edges and held keys do not leak into the next scene while all bindings, axes, and pointer lock stay intact (set `Manager.KeepInputOnSwitch = true` to preserve held inputs across transitions).
- **Shared sound**: the Manager needs no mixer of its own. A `sound.Mixer` created on the Manager's scope (or an ancestor of it) is not disposed when scenes exit, so background music plays on and SFX groups stay live across every 2D ↔ 3D switch while each scene reaches the mixer through its own closures. A mixer created under a scene's `Enter` scope stops with that scene.
- **2D overlays & invalidation**: pushing a `Transparent: true` 2D controller over a 3D scene keeps the 3D view visible underneath while pausing its `Update` and setting `PointerEventsNone` on the paused layer. When `HostOptions.Viewport` is set, transparent pushed 2D overlays treat a zero `BarColor` as `core.Transparent` so margins do not obscure the 3D scene. Call `mgr.Invalidate()` to redraw mounted 2D canvases on demand without remounting 3D views.
- **Accessibility**: the transition overlay canvas is hidden from assistive technology. The canvases 2D scenes draw on are images without a label, which audits such as axe report; when other views describe the game, set `HostOptions.CanvasElementsHidden` to hide them too (`aria-hidden` on the web), which leaves `HostOptions.Children` and the views of `Controller.View` scenes accessible.

For a complete runnable game that switches between a 2D courtyard overworld (`scene.Scene` + `sprite.Batch`) and a 3D glTF shrine (`gpu.View`), pushes a transparent 2D pause overlay over the 3D view, and shares one `*input.Actions` and `*sound.Mixer` across transitions, see [`examples/lantern3d`](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/lantern3d).

## Rendering a scene file headless

`SceneDoc.Has3D()` reports whether a scene needs the 3D path: a version 4 or later scene with an `environment`, or with any object that sets a camera, light, mesh, model, grid map, terrain, CSG shape, 3D path, `posZ`, a rotation or `scaleZ`. `sceneformat`'s virtual camera director decides with it too, so a tool that asks it stays in step when a 3D field is added.

`sceneformat.RenderBuilt(built, width, height)` renders a built 2D scene into an `*image.RGBA` without a window or GPU, as store captures do: a scene with a virtual size is scaled uniformly to fit and centered, letterboxed over its `backgroundColor` (`#10141f` when it sets none), and rasterized by [`softraster`](softraster.md), which links neither `testing` nor the MCP server.

```go
src, err := os.ReadFile("scenes/title.scene.yaml")
if err != nil {
	return err
}
doc, err := sceneformat.Parse(src)
if err != nil || doc.Has3D() {
	return err // 3D scenes render through scenemodel
}
built, err := sceneformat.Build(doc, assets)
if err != nil {
	return err
}
img, err := sceneformat.RenderBuilt(built, 1280, 720)
```

## Physics in scene files

Scenes authored in YAML with [`game/sceneformat`](editor.md#built-in-physics-components-817) can declare 2D (`body2d`, `collider2d`, `trigger2d`, `joint2d`) and 3D (`body3d`, `collider3d`, `trigger3d`, `joint3d`) physics components directly on objects, using named collision layers from [`game.yaml`](project.md). Pass a built scene to `sceneformat.BuildPhysics` to instantiate its `physics.World`, `physics.RigidWorld`, and `physics3d.World` and step them each fixed tick alongside your scene.

## 2D lighting in scene files

YAML scenes can also set `ambientColor`, a `lighting2d` block (`mode`, `bufferScale`, `lightComposite`), and attach built-in `light2d` (with optional `textureOffsetX`/`textureOffsetY` and layer/Z range bounds) and `occluder2d` components (rect, polygon, open polyline, or tilemap collision, with `cullMode` and `closed`). `sceneformat.Build` constructs `BuiltScene.Lights2D` (`*lights2d.Scene`) automatically so `BuiltScene.Draw` renders the same 2D lights and shadows in the game and in the editor's lighting preview ([`game/editor`](editor.md#built-in-2d-lighting-and-occluder-components-887)). For Go-authored `scene.Scene` graphs, `Scene.DrawLitRange` partitions world layers by layer order and optional ascending item Z slices so per-light depth bounds isolate cleanly.

## 2D navigation regions in scene files

YAML scenes can declare walkable and obstacle `navregion2d` polygons directly on objects, optionally subtracting solid tilemap collision geometry (`subtractTileCollision: true`). `sceneformat.Build` bakes them via [`game/pathfind/navbake`](navbake.md) into `BuiltScene.NavBake2D` (`*navbake.Mesh`) and `BuiltScene.NavMesh2D` (`*pathfind.NavMesh`), so the editor's 2D NavMesh overlay and **Test Path** tool produce the exact same path as the game ([`game/editor`](editor.md#built-in-2d-navigation-region-components-888)).

## Particle effects in scene files

An object's `particles` block names exactly one of `file`, a versioned particle emitter file, and `effect`, a versioned [particle effect file](particles.md#effect-files) that plays several emitters with their delays, durations and quality levels. An optional `atlas` resolves the frame names of every emitter, and `params` sets an effect's declared parameters for that object:

```yaml
objects:
  - id: blast
    x: 120
    y: 80
    particles:
      effect: fx/explosion.effect.yaml
      atlas: fx
      params:
        tint: "#ff8800ff"
        rate: 120
```

`sceneformat.Build` and `BuiltScene.Instantiate` build a live `particles.EffectPlayer` on `BuiltObject.Effect`, apply the parameters in name order, and start it at the object's world position; `BuiltScene.Update` steps it and `BuiltScene.Draw` draws it in Z order through `EffectPlayer.Tint`, so the object's and layer's modulate and alpha fade its particles and trails as they do a single emitter, and `BuiltObject.Sync` follows a moved or re-modulated object. A 2D emitter file's `x`, `y` and `rotation` are an offset in the object's frame, whether the object names the file directly or through an effect. `BuiltScene.SetParticleQuality` passes the game's current quality level to every built player, including ones instantiated later, so each emitter's `minQuality` decides whether it plays. A parameter a scene sets that the effect does not declare, a missing file-backed emitter, and an atlas missing a frame are all problems `game check` reports.

## Sound emitters and sound zones in scene files

Objects in 2D and 3D YAML scenes can place ambient or moving sound emitters via the built-in `sound` component (`sceneformat.RegisterSoundComponent`) or the `sound` object field, and define spatial audio bus regions via `soundZone`:

```yaml
layers:
  - name: world
    objects:
      - id: waterfall
        x: 120
        y: 40
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            near: 20
            far: 300
            farCutoffHz: 800
            doppler: true
      - id: cave
        x: 500
        y: 0
        soundZone:
          bus: cave
          fade: 0.5
          reverbSend: 0.8
          radius: 120
```

- **2D runtime**: implement `sceneformat.SoundResolver` (such as `sceneformat.SoundMap`) on the resolver passed to `sceneformat.Build` (or call `BuiltScene.BindSounds`). `BuiltScene.SoundEmitters` holds the live `*sceneformat.SoundEmitter2D` handles (propagating `.sound.yaml` and `SoundEmitterDoc` / `components.sound` directional cones from object rotation, `rolloff`, `rolloffFactor`, `panWidth`, and `panningStrength`) and `BuiltScene.SoundZones` holds the `*sound.ZoneRouter`. Call `BuiltScene.UpdateSounds(listener, dt)` (or set `BuiltScene.SoundMixer` and call `BuiltScene.Update(dt)`) each tick.
- **Declarative `audio_listener2d` & listener velocity**: attach the built-in `audio_listener2d` component (`sceneformat.RegisterAudioListener2DComponent`: `current`, `near`, `far`, `rolloff`, `rolloffFactor`, `panWidth`, `panningStrength`, `dopplerScale`, `speedOfSound`) to a player or target object instead of tracking the camera; switch at runtime with `BuiltScene.SetCurrentAudioListener2D`. When no `audio_listener2d` is `current`, `BuiltScene.Update` falls back to `BuiltScene.Camera` and computes frame-to-frame `Listener2D.Velocity` automatically for both listener types (suppressing spikes on the first frame or listener switches) so moving listeners trigger accurate 2D Doppler pitch shifts.
- **2D occlusion & muffling**: set `BuiltScene.SoundOcclusion2D` to a custom callback or use `sceneformat.PhysicsSoundOcclusion2D(world, cfg)` (over `physics.World.RaycastLayer`) or `sceneformat.Lights2DSoundOcclusion2D(built.Lights2D, cfg)` (over built-in `occluder2d` components) to attenuate and low-pass filter obstructed 2D emitters live (unless `disableOcclusion: true` is set on the emitter).
- **3D runtime**: after `sceneformat.BuildNodes3D`, call `sceneformat.BuildSoundEmitters3D(doc, nodes, resolver)` to build a `*sceneformat.SoundScene3D` and attach each `*sceneformat.SoundEmitter3D` to its `*scene3d.Node` under `scene3d.AttachmentSoundEmitter` (and zones under `scene3d.AttachmentSoundZone`). Calling `SoundScene3D.Update(listener3D, dt)` tracks moving 3D nodes, live pan, Doppler velocity, distance cutoff, and 3D zones.
- **Default bus and sends**: outside every zone only the scene's top-level `soundZoneDefaultBus` stays at full weight, and every zone's `bus` fades to silence. When zones share a bus with gameplay sounds (such as `effects`, for room reverb), set `soundZoneDefaultBus` to that bus so the sounds play dry outside the zones and only the zones' `reverbSend` fades in and out. `reverbSend` and `sendBus` are mixed only in software, on a `sound.SoftwareMixer` (`BuiltScene.SoundSoftware`, `SoundScene3D.Software`) or a `sound.Mixer` after `EnableSoftwareOutput`.
- **Distance culling and clamping (`farMode`)**: with `farMode: cull` (the default), emitters outside `far` stop playback and hold zero active voices, restarting automatically when the listener returns within range; with `farMode: clamp`, emitters beyond `far` keep playing at the attenuation reached at `far`.
- **Validation and refactoring**: `go tool game check` (`assetcheck`) verifies every emitter's `sound` path exists and parses `.sound.yaml` resources with exact file and line diagnostics, and `refs.PlanMove` rewrites emitter paths when sound files are moved.

## On-screen notifiers in scene files

An object's built-in `on_screen` component watches a rectangle in the object's local space against the camera views and reports when it enters or leaves the screen:

```yaml
objects:
  - id: torch
    x: 100
    y: 50
    particles: {file: fx/fire.particles.yaml, atlas: fx}
    components:
      on_screen:
        x: -16          # watched rectangle in local space (defaults to a 16x16 at the origin)
        y: -16
        width: 32
        height: 32
        margin: 32      # hysteresis band: exited fires only after leaving a view by more than this
        subtree: true   # optional: also pause/resume matching targets on all descendants
        pause: [particles]   # parts paused while off-screen: particles, skeleton, behaviors, controllers, path_follow, sound, physics
connections:
  - {from: torch, event: on_screen.entered, to: hud, handler: show_torch}
  - {from: torch, event: on_screen.exited, to: hud, handler: hide_torch}
```

`sceneformat.Build` collects the notifiers into `BuiltScene.Notifiers` and `BuiltScene.Update` steps them against the scene's camera view (its virtual viewport through `BuiltScene.Camera`): `entered` fires when the rectangle starts overlapping a view (or the first update sees it inside one), and `exited` fires when it stops overlapping every view, `margin` included. A rotated or scaled object rectangle is covered by the axis-aligned rectangle holding its corners, and a rotated or zoomed camera's visible bounds are computed the same way, so the tests stay cheap rectangles. The events go through the scene's `connections`: set `BuiltScene.ScreenSignals` to the `Signals` `Connect` made, and the wired handlers run as the notifier flips. An object is on screen when any view sees it, so a split-screen game passes every viewport's camera to `BuiltScene.UpdateWithViews(dt, views...)`. Parts named in `pause` (`particles`, `skeleton`, `behaviors`, `controllers`, `path_follow`, `sound`, `physics`) are paused while off-screen and resume cleanly without losing state when back in view (or when a holding notifier is freed); set `subtree: true` to govern the object and every descendant, including nested notifiers without double-pausing.

Games that do not use scene files get the same behavior from `scene.ScreenNotifier`, a Go value with a world `Rect`, a `Margin`, `OnEnter` and `OnExit` callbacks and a `Step(views ...*tilemap.Camera)` method to call once per update.

## Motion behaviors in scene files

Objects in YAML scenes can attach any of ten built-in 2D motion behavior components — each with a `version: 1` field and optional `enabled: true` toggle — and step them deterministically on the fixed loop with `BuiltScene.Step(dt)` (or `BuiltScene.StepWithViews(dt, views...)` for multi-camera `"view"` bounds):

```yaml
components:
  bullet: {version: 1, speed: 240, acceleration: 0, gravity: 0, angle: 90, setAngle: true, bounceOffSolids: false}
  sine: {version: 1, property: y, period: 1.5, magnitude: 6, wave: sine, phase: 0}
  rotate: {version: 1, speed: 180, acceleration: 0}
  orbit: {version: 1, target: "", radius: 32, speed: 90}
  move_to: {version: 1, maxSpeed: 120, acceleration: 0, stopOnSolids: false}
  wrap: {version: 1, mode: scene}
  bound: {version: 1, mode: edge}
  destroy_outside: {version: 1, margin: 64}
  fade: {version: 1, fadeIn: 0, wait: 1, fadeOut: 0.5, destroy: true}
  flash: {version: 1, on: 0.05, off: 0.05}
```

- **Registration & schema**: register all ten on a `*sceneformat.ComponentRegistry` via `sceneformat.RegisterBehaviorComponents(reg)` (or `sceneformat.BehaviorComponentRegistry()`). They are built into the editor's inspector, Play-in-Editor, and published scene JSON Schemas.
- **Physics solids & freeing**: `bullet.bounceOffSolids` and `move_to.stopOnSolids` query the scene's 2D physics bodies and solid tilemap flags automatically once `sceneformat.BuildPhysics` has built a `PhysicsScene` (stored on `BuiltScene.Physics`). `destroy_outside` and `fade` (`destroy: true`) remove objects and their descendants via `BuiltScene.Free(id)` (also destroying live ECS entities when connected with `SpawnConnected`).
- **Events & handlers**: set `BuiltScene.Signals` to the `*sceneformat.Signals` returned by `Connect(doc, reg, built)` so scenes can wire `bullet.bounced`, `move_to.arrived`, `wrap.wrapped`, `destroy_outside.destroyed`, `fade.finished`, and `flash.finished` directly to handlers (`setSpeed`, `setAngle`, `start`, `stop`, `moveTo`, `flash`) with no Go glue code.
- **Go helpers**: Games that drive objects from Go without scene files get the exact same rate-independent, `detmath`-backed math from `github.com/nsgo-dev/nsgo-game/pkg/motion` (`motion.Bullet`, `motion.Sine`, `motion.Rotate`, `motion.Orbit`, `motion.MoveTo`, `motion.Wrap`, `motion.Bound`, `motion.DestroyOutside`, `motion.Fade`, and `motion.Flash`).

## Per-object transform limits

Any object (or `ObjectOverride`) in a 2D or 3D YAML scene can declare an optional `limits` map to clamp its local transform properties to `[min, max]` bounds:

```yaml
objects:
  - id: door
    rotY: 0
    limits:
      x: {min: -2, max: 2}
      rotY: {min: 0, max: 1.92}
      scaleX: {min: 0.5}
```

- **Supported keys**: `x`, `y`, `posZ`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, and `scaleZ`. Each entry takes optional `min` and `max` numbers; omitting either leaves that side unbounded, and `{}` clears an inherited limit on that property in an `overrides` entry. Unknown keys, non-finite bounds, and `min > max` are refused by `sceneformat.Parse`, `sceneformat.Validate`, and `game check` with the offending field path.
- **Units and coordinate space**: bounds use the same units and space as the object's transform fields — the parent's local coordinate space (layer space for top-level objects), and radians for rotations (`rotation`, `rotX`, `rotY`, `rotZ`).
- **Build and runtime enforcement**: `sceneformat.Build`, `BuiltObject.Sync`, `sceneformat.BuildNodes3D`, and `scenemodel.Build` clamp authored transforms against `limits` without mutating the source `SceneDoc`. During timeline cutscenes, `cutscene.TimelinePlayer` enforces `limits` on both `Update` and `Seek` after all pose tracks (`actor`, `animation`, `activation`, `driver`, `parent`, `copy`, `aim`, `ik`, `splineik`, and `spring` in 3D; `actor`, `animation`, `activation`, and `driver` in 2D) and before cameras ([Cutscene](cutscene.md#per-object-transform-limits)).
- **Difference from the 2D `bound` behavior**: the built-in `bound` motion behavior clamps a 2D object's position to the scene or camera view rectangle during `BuiltScene.Step` gameplay updates. `limits` is declarative per-object range clamping across position, rotation, and scale in both 2D and 3D scenes, enforced at build time and after cutscene posing.

## Spawning scene components into ECS

A `sceneformat.ComponentType` can declare an optional `Spawn func(w *entities.World, e entities.Entity, fields map[string]any) error` factory that turns a YAML component into typed ECS state in `game/entities` ([Entities](entities.md#spawning-from-yaml-scenes)). Pass the registry to `sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{Components: reg})` (or to `sceneformat.SpawnConnected`, which forwards its registry automatically). Every component is validated and resolved with its registered defaults before the first entity is spawned; entities spawn in depth-first document order and each object's components run in sorted component-name order. If any `Spawn` returns an error, all entities created so far are destroyed and the error names the layer, object ID and component. `SpawnEntities(doc, world)` remains equivalent to `SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{})`.

Each registered `sceneformat.Field` (and handler parameter) may also carry a presentation-only `Editor` hint (`"name"` or `"name:arg"`, such as `"multiline"`, `"color"`, `"angle"`, `"asset:.png,.atlas.yaml"`, `"object"`, or a plugin drawer like `"health.bar"`). `ComponentRegistry.Register` refuses spaces, control characters, and an empty drawer name before `:`, while leaving the YAML value on disk, runtime validation, `Spawn`, and generated schemas unchanged ([Editor](editor.md#component-types)).

## Runtime scene instancing

`BuiltScene.Instantiate(doc, resolver, opts)` instances a saved YAML scene file into a running `BuiltScene` at run time under `opts.Layer` (and optionally parented under `opts.Parent`) at local position `(opts.X, opts.Y)`, and `BuiltScene.Free(id)` removes an object and all of its descendants again:

- **Prefixing & document sync**: `Instantiate` creates a root object with ID `opts.Prefix` (or a unique `<base>#<n>` derived from `opts.Source`, `doc.Name`, or `"instance"` when `opts.Prefix` is empty) and prefixes every instanced object and connection as `<prefix>/<id>`, matching static `ObjectDoc.Scene` resolution. It appends the objects and prefixed connections to `BuiltScene.Doc` as well so `Encode`, MCP scene inspection, and the editor's remote tree stay in sync, rebinding `*ObjectDoc` pointers if backing slices grow or shift.
- **Validation, cycles & atomicity**: `doc` is validated and resolved (refusing tilemaps, static/recursive scene cycles, nesting deeper than `MaxSceneNesting`, asset errors, colliding IDs, or failing `ComponentType.Spawn` / connection checks) before mutating the scene; on error nothing changes.
- **All runtime systems**: instanced objects join the same systems as built ones — sprites insert into `BuiltLayer.Batches` in exact Z order (splitting batches when atlases interleave), `tiling_sprite` and `nineslice` components join `BuiltLayer.TilingSprites` and `BuiltLayer.NineSlices` in Z order (see [sprite](sprite.md#scene-components-tiling_sprite-and-nineslice)), emitters and skeletal rigs join layer updates, object `groups` join `BuiltScene.InGroup` (and `BuiltObject.Find` resolves relative child paths like `"body/sprite"` across instanced prefixes), 2D/3D colliders/bodies/triggers register with `BuiltScene.Physics`, `light2d` and `occluder2d` join `BuiltScene.Lights2D`, `navregion2d` and `nav_link` update `BuiltScene.NavBake2D` and `BuiltScene.NavMesh2D`, `on_screen` notifiers and motion behaviors join `Update`/`Step`, optional `opts.World` entities spawn parented under `opts.Parent`'s entity with `entities.Groups` and `ComponentType.Spawn`, and optional `opts.Signals` wires connections in place via `Signals.Add` without dropping queued events or once-connection state for other objects.
- **Clean & deferred teardown**: `BuiltScene.Free(id)` detaches the object and its descendants from every system above in the same step (calling `Signals.Remove` and destroying spawned ECS entities bottom-up) and is idempotent on double-free. Calling `Free` during `BuiltScene.Update`, `BuiltScene.Step`, or `PhysicsScene.Step` marks the subtree dead immediately and defers structural teardown to the end of the step; outside those loops, `QueueFree` and `FlushFree` provide explicit deferred teardown.
- **Zero-allocation pooling**: for high-rate spawning (such as bullets or enemies at 1000+ instances/sec), `BuiltScene.NewInstancePool(doc, resolver, opts)` pre-compiles the prefab once (`Prewarm`, `Spawn(x, y)`, `Free(inst)`) so steady-state spawning and freeing across sprites, 2D physics, 2D lights, ECS entities, and internal signal connections allocates nothing per step after warm-up.

## Partitioning a large scene into cells and data layers

Large open-area scenes can stay one editable source YAML file while streaming into memory in spatial cells and toggling story or environment groups at run time:

```yaml
partition:
  cellSize: 256
  loadRadius: 1
  unloadRadius: 2
  maxObjectsPerCell: 64
  grids:
    - name: far
      cellSize: 1024
      loadRadius: 2
      unloadRadius: 3
dataLayers:
  - name: quest_act2
    state: unloaded
  - name: night_props
    state: active
    parent: quest_act2
  - name: editor_notes
    editorOnly: true
layers:
  - name: world
    objects:
      - id: player_spawn
        x: 120
        y: 120
        alwaysLoaded: true
      - id: long_bridge
        x: 512
        y: 256
        grid: far
      - id: lantern_1
        x: 180
        y: 140
        dataLayers: [night_props]
```

- **Schema and bounds-based assignment**: `partition:` declares square cells (`cellSize > 0`, `unloadRadius >= loadRadius > 0`, optional `plane: xy | xz` defaulting to `xy`, optional extra coarse `grids`, and optional `maxObjectsPerCell` budget). Objects are assigned by the combined world bounds of each top-level object and its children (keeping children in their parent's cell): an object larger than its grid's `cellSize` automatically promotes to the finest coarser grid that fits it, or to `alwaysLoaded` if larger than every grid. On `xz`, a `model:` object's bounds are its model's geometry, which `game partition`, `game release` and `game check` load from the project (a run-time `PartitionScene` call loads it through `PartitionOptions.Resolver`, or places the object by its pivot without one). `editorOnly: true` data layers (and child layers under them) are stripped from build output.
- **Deterministic build output**: `go tool game partition <scene.yaml>` (also run automatically by `go tool game release` for scenes that declare `partition:`) runs `sceneformat.PartitionScene` and writes deterministic per-cell scene fragments and `partition.manifest.yaml` into `.game/partition/<scene>` (build output, never committed). `game release` does not copy that directory into the shipped game: a game that streams from files writes the fragments where its build embeds them (`go tool game partition -out assets/partition/world scenes/world.scene.yaml`, then `StreamerConfig.FS` and `ManifestPath`), or partitions at run time with `sceneformat.PartitionScene` and passes the result as `StreamerConfig.Result`. `go tool game check` reports objects referencing undeclared data layers, cells exceeding `maxObjectsPerCell`, and `connections` crossing cells unless their target is `alwaysLoaded` with exact file and line diagnostics.
- **Runtime `sceneformat.Streamer`**: streams cells around any number of `sceneformat.StreamingSource`s (`X`, `Y`, `Z`, `RadiusScale`, `Priority`, `Wait`), reusing `world3d.ChunkStreamer` for background reads (2D `xy` or 3D `xz`). Load order is deterministic: highest `Priority`, then shortest distance to the nearest covering source, then grid and cell coordinate. Unloading uses `unloadRadius >= loadRadius` hysteresis so boundary sources never thrash. Separate `MaxReadsPerFrame` and `MaxInstancesPerFrame` budgets cap background reads and game-thread instancing; a large cell stages across frames and commits atomically when ready. When a `Wait: true` source sits in a cell still loading, `Streamer.Waiting()` and `Streamer.PendingWaitCells()` report it so the game can pause motion. A cell that fails to read or instance is reported through `OnError` as a `*sceneformat.CellError` naming the cell's fragment file, whose `FieldError` paths lead into that fragment, and does not keep `Waiting()` true; a failed read is retried on the next `Update`, a failed instancing after the cell unloads and loads again. Cross-cell connections whose target is unloaded skip cleanly and report a warning via `OnWarning`. For large 3D worlds, pass a shared `*world3d.FloatingOrigin` via `StreamerConfig.FloatingOrigin` (or `SetFloatingOrigin`) and call `Streamer.ShiftOrigin(delta)` on origin rebases so newly committed and already-loaded cell roots stay aligned in local coordinates while snapshots stay in canonical world coordinates.
- **Runtime data layers and persistent state**: `BuiltScene.SetDataLayer(name, state)` switches any declared layer between `unloaded` (not instanced), `loaded` (instanced in `BuiltScene.Objects` with `BuiltObject.Active() == false`, neither simulated nor drawn), and `active` (live). A layer's effective state is the lower of its own state and its parent's, and an object exists only when its cell and all of its layers allow. Changed object state (moved positions, modified component fields such as an opened chest, switches, or destroyed objects) is tracked by stable object ID, re-applied on cell reload, and exported/restored as plain-text YAML or JSON via `Streamer.Snapshot`, `Streamer.Restore`, `EncodeStreamStateYAML`, and `EncodeStreamStateJSON`. See `examples/streamworld` for a runnable 2D example streaming an 8×8 world within an active object budget.
- **Multi-file World Layers / Sub-Levels**: set optional `file:` on a `dataLayers` entry (such as `levels/level_lighting.layer.yaml` or `levels/level_geo.scene.yaml`) to compose peer sub-level files in shared world space without ID prefixing. `sceneformat.Resolve` merges their layers, objects (tagged with that data layer), and connections while rejecting cycles and duplicate object IDs; `BuiltScene.SetDataLayer`, `scenemodel.Built.SetDataLayer`, and `Streamer.SetDataLayer` load, pause, and unload file-backed sub-levels at run time; `PartitionScene` strips `editorOnly` sub-levels; and the editor's World Layers panel writes only modified sub-level files on save, leaving untouched sub-levels and the persistent root file unchanged.

## Input behavior components

Objects in YAML scenes can attach any of eight built-in input-driven controller components — each with a `version: 1` field and optional `enabled: true` toggle — and step them deterministically on the fixed loop with `BuiltScene.Step(dt)` alongside the ten motion behaviors:

```yaml
components:
  platform: {version: 1, config: data/player.platformer.yaml, left: move_left, right: move_right, jump: jump}
  eight_direction: {version: 1, maxSpeed: 120, acceleration: 800, deceleration: 1000, directions: 8, setAngle: false, axis: move}
  tile_movement: {version: 1, tileSize: 16, speed: 8, axis: move, tilemapLayer: ground}
  car: {version: 1, maxSpeed: 200, acceleration: 300, steerSpeed: 180, drift: 0.2, axis: move}
  drag_drop: {version: 1, axes: both}
  turret: {version: 1, range: 160, rotateSpeed: 180, fireRate: 2, targets: [enemies]}
  line_of_sight: {version: 1, range: 200, coneOfView: 90, obstacles: solids, targets: [players]}
  path_agent: {version: 1, maxSpeed: 80, radius: 6, avoidanceEnabled: true, rotateObject: true}
```

- **Registration & schema**: register all eight on a `*sceneformat.ComponentRegistry` via `sceneformat.RegisterInputBehaviorComponents(reg)` (or `sceneformat.InputBehaviorComponentRegistry()`; `sceneformat.InputBehaviorComponent(name)` and `sceneformat.InputBehaviorComponentNames()` inspect them individually). They are built into the editor's inspector, Play-in-Editor, and published scene JSON Schemas.
- **Input & pointer wiring**: assign `*input.Actions`, `*replay.Player`, `*replay.Recorder`, or any `sceneformat.ActionInput` to `BuiltScene.Input` (Play-in-Editor wires its active input automatically). `axis` reads a named 2D vector (`VectorInput`), `<axis>_x`/`<axis>_y` axes, or `<axis>_left`/`_right`/`_up`/`_down` actions. For `drag_drop`, update `BuiltScene.Pointer` directly or call `BuiltScene.SetPointer(x, y, pressed)`.
- **Physics, tilemaps, groups & navmesh**: `platform` wraps `platformer.Controller` over the `physics.CharacterBody` `BuildPhysics` creates in `PhysicsScene.CharacterBodies2D` (loading optional `.platformer.yaml` via `PlatformerConfigResolver` or `FileResolver`) and matches `platformer.Controller` step for step. `tile_movement` steps whole cells and stops on solid tiles in `tilemapLayer` (or all scene tilemap layers). `turret` acquires live objects from scene `groups` (`BuiltScene.InGroup`). `line_of_sight` checks range, `coneOfView`, and `ai.PhysicsLineOfSight` against solid bodies, solid tiles, or a named physics layer. `path_agent` registers `pathfind.NavAgent` instances into a `BuiltScene`-owned `*ai.NavCrowd` (`BuiltScene.NavCrowd2D()`) over `BuiltScene.NavMesh2D` or `BuiltScene.TiledNavMesh2D` (automatically migrating when dynamic `nav_obstacle2d` components lazily initialize `TiledNavMesh2D`, and feeding avoidance-enabled `nav_obstacle2d` shapes as static ORCA segments), with optional `radius`, `maxAcceleration`, `stoppingDistance`, `arrivalRadius`, `avoidanceEnabled`, `avoidanceLayer`, `avoidanceMask`, `avoidancePriority`, `stationary`, `includeFlags`, `excludeFlags`, `areaCosts`, and `areaEnterCosts`. In a 3D scene it wraps `pathfind3d.NavAgent` on `BuiltScene.NavMesh3D` instead (set it from the scene's `navMesh` file with `navbake3d.LoadFS`, and `BuiltScene.NavFilter3D` from its `File.NavFilter` so agents follow the area costs and exclusions it names, under any `areaCosts` of their own; the avoidance fields have no effect there) and patrols the `path3d` that `follow` names, once or with `loop: true`.
- **Events & handlers**: set `BuiltScene.Signals` to wire `platform.jumped`, `platform.landed`, `tile_movement.arrived`, `drag_drop.picked`, `drag_drop.dropped`, `turret.shoot`, `line_of_sight.seen`, `line_of_sight.lost`, `path_agent.arrived`, `path_agent.unreachable`, `path_agent.link_entered`, `path_agent.waypoint`, and `path_agent.finished` directly to handlers (`simulateControl`, `setEnabled`, `moveTo`, `follow`, `stop`, `setAvoidance`, `setStationary`, `drop`, `clearTarget`).
- **Typed Go accessors & Snapshot/Restore**: read live state via `PlatformState`, `EightDirectionState`, `TileMovementState`, `CarState`, `DragDropState`, `TurretState`, `LineOfSightState`, `PathAgentState`, plus `IsOnFloor`, `IsMoving`, and `HasTarget`, and drive controllers programmatically via `SimulateControl`, `SetControllerEnabled`, `PathAgentMoveTo`, `PathAgentMoveTo3D`, `PathAgentFollow`, `PathAgentStop`, `PathAgentSetAvoidance`, `PathAgentSetStationary`, `DropDrag`, and `ClearTurretTarget`. `BuiltScene.Snapshot()` and `BuiltScene.Restore(snap)` save and restore all controller states (including `platformer.Controller` timers) atomically as plain-text YAML/JSON-serializable structs (`ControllerSnapshot`, version 1).

### Input-driven movement

Runtime Go code that does not use `BuiltScene.Step` can also call `StepEightDirection` directly with `EightDirectionState` and `EightDirectionConfig` to apply the same fixed-step 4- or 8-direction quantization, acceleration, and deceleration.

## Automatic envelope skinning in scene files

Version 4 YAML scenes support an optional `skin` block on 3D objects that declare `mesh`, `model` (optionally narrowed with `modelMesh` or `modelNode`), or a root `csg` primitive/combiner:

```yaml
- id: hip
  "y": 1
  children:
    - id: knee
      "y": -0.38
      children:
        - id: ankle
          "y": -0.38
- id: leg
  "y": 0.62
  scaleX: 0.08
  scaleY: 0.4
  scaleZ: 0.08
  mesh: capsule
  skin:
    joints: [hip, knee, ankle]
    radius: 0.12
    subdivisions: 16
```

- **Fields**: `joints` lists 1 to 128 (`sceneformat.MaxSkinJoints`) unique scene object IDs in chain order; optional `radius` sets the envelope falloff distance in meters (`0` chooses a radius automatically from the mesh's rest bounds); optional `subdivisions` inserts 0 to 256 (`sceneformat.MaxSkinSubdivisions`) extra rings along a skinned built-in primitive's Y axis (`0` defaults to 16 extra rings on `capsule` and `cylinder`).
- **Validation and instancing**: `sceneformat.Parse` / `Validate` and `go tool game check` require scene version 4+, forbid combining `skin` with `gridMap`, `terrain` or a CSG child inside a combiner (and `scenemodel.Build` / `go tool game check` refuse a `model`, `modelMesh` or `modelNode` that already defines a glTF skin), reject empty, duplicate, unknown, self, or descendant joint IDs, and reject negative or non-finite parameters with located `*sceneformat.FieldError` paths. When a scene containing a skinned rig is instanced via `scene:`, `sceneformat.Resolve` automatically prefixes joint IDs belonging to that instance.
- **Runtime deformation**: `scenemodel.Build` bakes the skinned object's rest transform into world space, computes deterministic bone-segment envelope weights and inverse bind matrices into `Built.Skins`, and `scenemodel.Renderer` deforms the mesh, shadows, culling bounds and picking bounds on every `Prepare` / `PrepareScene` — see [`scenemodel`](scenemodel.md#automatic-envelope-skinning).

## Render settings in scene files

YAML scene files accept an optional top-level `render` block (`SceneDoc.Render`, `*sceneformat.RenderDoc`) carrying default output settings for headless renderers and DCC imports:

```yaml
render:
  resolution: [1920, 1080]
  pixelAspect: 2
  fps: 24
  frameRange: [1, 250]
```

- **Fields**: `resolution` is `[width, height]` in positive pixels; `pixelAspect` is the finite positive pixel width-to-height ratio (defaults to `1` for square pixels); `fps` is the finite positive frame rate; `frameRange` is an optional inclusive `[start, end]` frame range (`start <= end`). Unknown fields are rejected; `Clone` deep-copies `render`, `Resolve` inherits `render` from the base scene and replaces the block when overridden, and 3-way `Merge` merges each field individually.
- **Headless defaults**: `scenemodel.RenderImage`, `scenemodel.NewImageRenderer`, and `go tool game render` default to `render.resolution` and `render.pixelAspect` (`EffectiveAspect = width * pixelAspect / height`) when no explicit `Width`/`Height`, `PixelAspect`, or `-size` override is given.

## Default glTF animations in scene files

A 3D object with `model` accepts the built-in `gltfAnimation` component (`sceneformat.GLTFAnimationComponentName`) to name one or more glTF animation clips that pose the model at build time and advance in play mode:

```yaml
- id: hero
  model: models/hero.glb
  components:
    gltfAnimation:
      clip: [Idle, FaceBlink]
      loop: true
      speed: 1
      autoPlay: true
      startTime: 0
```

- **Fields**: `clip` (required on scene objects) accepts either a single clip name (`Idle`) or a non-empty list of unique clip names (`[Idle, FaceBlink]`) played together; `loop` wraps each clip at its end (defaults to `true`); `speed` is a finite `float32`-range playback speed multiplier (defaults to `1`, negative plays in reverse); `autoPlay` starts playback automatically in play mode (defaults to `true`); `startTime` sets the initial clip time in seconds (`>= 0`, defaults to `0`, or each clip's duration when omitted with `loop: false` and `speed < 0`). Unknown fields, null/empty/duplicate clip names, non-finite or out-of-range values, and negative `startTime` are refused.
- **Evaluation and validation**: `scenemodel.Build` validates every named clip against the loaded glTF model (failing with the list of available clip names when unknown), evaluates the clips on the model's skins, node transforms, morph weights, and animation pointers at `startTime` so still renders immediately show the initial pose, and keeps untouched targets intact so clips driving different targets (such as a skeleton clip plus a face morph clip) compose cleanly. Advance playback with `Built.StepAnimations(dt)` (called automatically in 3D editor play mode) or seek deterministically with `Built.SeekTime(t)`.

## Per-node light and shadow masks on models

Version 4 YAML scenes accept an optional `nodeMasks` map (`ObjectDoc.NodeMasks`, `map[string]sceneformat.NodeMasksDoc`) on model objects (with `model`, not `modelMesh`) to assign independent 32-bit 3D light and shadow render-layer bitmasks per glTF node without splitting an animated model into separate scene objects:

```yaml
- id: character
  model: models/character.glb
  layers: 1
  nodeMasks:
    Head:
      lightMask: 2
      shadowMask: 4
    Hair:
      shadowMask: 8
```

- **Inheritance**: each field (`lightMask`, `shadowMask`) is inherited independently by descendant glTF nodes, falling back to the object's `layers` (or layer 1 when `0`) when unset; camera visibility continues to follow `layers`.
- **Validation and overrides**: requires scene version 4+ and `model` (incompatible with `modelMesh`), rejects unknown fields, empty node names, empty entries, and `0` masks, and fails `scenemodel.Build` with a `*sceneformat.FieldError` when a key names no node in the model. In an `ObjectOverride`, `nodeMasks` replaces the whole map and `{}` clears it.

## Full-precision linear 3D light colors

3D lights (`LightDoc`) and `environment.hemisphere` (`HemisphereDoc`) keep CSS `color` / `skyColor` / `groundColor` strings for hand-authored scenes, and also accept full-precision `float32` linear RGB colors without 8-bit sRGB quantization:

- **Linear tuple fields**: `light.colorLinear: [r, g, b]` (mutually exclusive with `color`), `light.groundColorLinear: [r, g, b]` on `hemisphere` lights (mutually exclusive with `groundColor`), and `environment.hemisphere.skyColorLinear` / `groundColorLinear` (mutually exclusive with `skyColor` / `groundColor`). Each channel must be finite and non-negative, and YAML sequences must have length 3.
- **CSS `color(srgb-linear r g b)`**: light and hemisphere CSS color strings also parse `color(srgb-linear ...)` directly to `float32` linear channels, preserving precision through `scenemodel`, `lightbake`, and glTF `KHR_lights_punctual` exports.

## Per-scene 3D physics settings

YAML scene files accept an optional top-level `physics3d` block (`SceneDoc.Physics3D`, `*sceneformat.Physics3DDoc`) to override project-wide 3D physics defaults from `game.yaml` per level or imported scene:

```yaml
physics3d:
  gravity: [0, -1.62, 0]
  solverIterations: 12
  substeps: 6
  fixedStep: 0.016666668
```

- **Fields**: `gravity` is a 3-element finite vector `[x, y, z]` in units per second squared (`[0, 0, 0]` explicitly enables zero gravity); `solverIterations` and `substeps` are positive integers overriding `physics3d.World.SolverIterations` and `Substeps`; `fixedStep` is a finite positive duration in seconds overriding `scenemodel.Physics.SeekTo`'s fixed step. Unknown fields and non-3-element gravity lists are rejected; `Clone` deep-copies `physics3d`, `Resolve` inherits `physics3d` from the base scene and replaces the block when overridden, and 3-way `Merge` merges each field individually.
- **Precedence**: `sceneformat.BuildPhysics`, `sceneformat.BuildPhysics3D`, and `scenemodel.BuildPhysics` apply each set field on `physics3d` over `game.yaml`'s `physics.gravity3D` / `physics.solverIterations3D` (`PhysicsSettings`) and engine defaults, while omitted fields fall back to `game.yaml` and then engine defaults. `sceneformat.Build` and `scenemodel.Build` also apply `physics3d.gravity` to 3D particle emitters' world gravity (overriding `game.yaml`, while `scenemodel.BuildOptions.WorldGravity3D` still takes precedence when set).
