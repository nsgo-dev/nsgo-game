# Coming from Godot

A map from Godot 4's scenes, nodes, resources, signals, input map, physics and export to this layer, with the page that covers each one.

The biggest change is where a game lives. In Godot you assemble scenes in the editor and attach GDScript to nodes; here a game is Go code inside an NSGo component, and its scenes, prefabs and settings are YAML text files that you write by hand or save from the [editor](editor.md). Godot's habit of keeping scenes and resources as text (`.tscn`, `.tres`) carries over: every file you write is text you can read and diff in review.

## At a glance

| Godot | Here | Guide |
| --- | --- | --- |
| `_physics_process(delta)`, physics ticks per second | `game.Loop.Update(dt)` with a fixed `dt`, `Loop.Rate` | [Loop](loop.md) |
| `_process(delta)` | `game.Loop.Draw(alpha)` and the `core.Canvas` it redraws | [Loop](loop.md) |
| `Node.process_mode` (`PAUSABLE`, `WHEN_PAUSED`, `ALWAYS`, `DISABLED`), `Engine.time_scale`, `create_timer(..., process_always, ignore_time_scale)` | `Loop.PausedUpdate` / `Loop.RealUpdate`, `Loop.TimeScale`, `entities.Mode` (`ProcessPausable`, `ProcessWhenPaused`, `ProcessAlways`), `Scheduler.StepPaused`, `Scheduler.SetEnabled`, and `flow.Timers.AfterOn(flow.ClockReal, ...)` with `UpdateReal` | [Loop](loop.md#running-updates-while-paused-or-ignoring-time-scale-pausedupdate-realupdate), [Entities](entities.md#systems-and-update-order), [flow](flow.md#game-clock-and-real-clock-timers) |
| `.tscn` scene, `PackedScene` | YAML scene document (`sceneformat`) built into layers | [Editor & Scene Format](editor.md) |
| `@export var target: Node`, `@export var scene: PackedScene`, `@export var res: Resource`, `@export var tint: Color` | Typed `sceneformat.Field` kinds (`FieldObject`, `FieldScene`, `FieldResource` with `ResourceKind`, `FieldColor`): validated by `game check`, rewritten on rename/move by `refs` and the editor, and resolved to `ObjectRef` (with `entities.Entity` at spawn) and a CSS color string | [Editor & Scene Format](editor.md#component-types) |
| `get_tree().change_scene_to_file()` | `scene.Manager.Switch` with a transition | [scene](scene.md) |
| `Node2D` tree, `CanvasLayer` | `scene.Scene` layers in world or screen space (with `Tint`, `Opacity`, `Scale`, `Rotation`, `AutoscrollX`/`AutoscrollY`, and `VisibilityLayers`) | [scene](scene.md) |
| `CanvasItem.modulate`, `self_modulate`, `visible`, `visibility_layer`, `CanvasModulate`, `Viewport.canvas_cull_mask`, `Parallax2D.autoscroll` | Scene `modulate`, object `modulate`/`selfModulate`/`visible`/`visibilityLayers` (`BuiltObject.WorldModulate`, `WorldVisible`), layer `tint`/`opacity`/`autoscrollX`/`autoscrollY`/`scale`/`rotation`/`visibilityLayers`, `Scene.Tint`/`CullMask`, and `SplitViewport.CullMask` | [scene](scene.md), [Editor & Scene Format](editor.md) |
| `TileSetScenesCollectionSource`, alternative tiles (`TileData` flip/modulate/z_index/y_sort_origin/texture_origin), custom data layers | Version 2 YAML tileset `scenes` (instanced as `<layer>/<col>_<row>` objects on `Build` and synced by `Tilemap.SetTile`), tile `alternatives` (`12a1` cell suffix with flip, `tint`, `z`, `ySortOriginY`, `textureOriginX`/`Y`), and typed `customData` (`int`/`float`/`bool`/`string` with `enum`/`default`) | [tilemap](tilemap.md#yaml-tilesets), [Editor & Scene Format](editor.md) |
| `PointLight2D`, `DirectionalLight2D`, `LightOccluder2D`, `CanvasItem.light_mask`, `range_item_cull_mask`, `shadow_color`, `shadow_filter`, `CanvasTexture.normal_texture` | `lights2d.Scene` (`Overlay` by default, opt-in `Multiply` light buffer), `Light` (`Texture`, `TextureScale`, `Blend`, `ShadowColor`, `ShadowSoftness`, `Height`, `ItemMask`, `ShadowMask`), `DirectionalLight`, `Occluder.LightMask`, `scene.Layer.LightMask` / `Scene.DrawLit`, GPU Kage `NormalMapShader` / `NormalSprite`, and built-in `light2d` v2 / `occluder2d` scene components | [lights2d](lights2d.md), [Editor & Scene Format](editor.md) |
| `Line2D` | `sprite.Line` (or built-in `line2d` scene component) with width curve, gradient, tiled/stretched texture, joints, caps, and closed loops | [sprite](sprite.md#textured-polylines-and-polygons) |
| `Polygon2D` | `sprite.Polygon` (or built-in `polygon2d` scene component) with concave ear-clipping triangulation, vertex colors, explicit or offset/rotated/scaled tiled UVs, and inverted fills | [sprite](sprite.md#textured-polylines-and-polygons) |
| `Camera2D` (drag margins, offset, smoothing, `ignore_rotation`, `limit_smoothed`, shake) | `tilemap.Camera` + `tilemap.CameraRig` (`Offset`, `DeadZone`/`DragMargins`, `LookAhead`, `PositionSpeed`, `RotationSpeed`, `ZoomSpeed`, `LimitSpeed`, `FollowRotation`, `AddTrauma`) and `camera.follow` / `camera.shake` in scene YAML | [tilemap](tilemap.md#follow-rig-camerarig), [scene](scene.md) |
| `VisibleOnScreenNotifier2D`, `VisibleOnScreenEnabler2D` | A scene object's built-in `on_screen` component (`entered`/`exited` events, `pause` list), or `scene.ScreenNotifier` in Go | [scene](scene.md#on-screen-notifiers-in-scene-files) |
| `VisibleOnScreenNotifier3D`, `GeometryInstance3D` (`cast_shadow`, `layers`, `visibility_range_*`, `extra_cull_margin`), `Light3D.light_cull_mask` | `scene3d.VisibleOnScreenNotifier3D`, `render3d.VisibilityTracker` / `Queue.Visible`, `DrawItem.Shadow` / `Layer` / `Visibility` / `ExtraCullMargin`, `LightMask` / `ShadowMask`, and scene v4 `castShadow` / `layers` / `visibilityRange` / `lightMask` / `shadowMask` | [3D rendering](render3d.md#per-object-shadow-modes-light-cull-masks-visibility-ranges-and-on-screen-tracking), [scene3d](scene3d.md#on-screen-visibility-notifier-visibleonscreennotifier3d), [scenemodel](scenemodel.md) |
| `Node3D` tree, groups | `scene3d.Node` tree (`FindByTag`, `FindByName`); scene object `groups` (`BuiltScene.InGroup`, `World.InGroup`/`FirstInGroup`/`AddToGroup`/`RemoveFromGroup`, and `BuildNodes3D` node tags) | [scene3d](scene3d.md), [Entities](entities.md#groups), [Editor & Scene Format](editor.md) |
| `get_node("Body/Sprite")`, `move_child`, `get_index`, `is_ancestor_of` | `BuiltObject.Find("body/sprite")` (or `"Body/Sprite"`), `Hierarchy2D.MoveChild`, `Index`, `EachDescendant`, and `IsAncestor` | [Entities](entities.md#2d-transform-hierarchy), [Editor & Scene Format](editor.md) |
| `CSGCombiner3D`, `CSGBox3D`, `CSGSphere3D`, `CSGCylinder3D`, `CSGTorus3D`, `CSGPolygon3D`, `CSGMesh3D` | `pkg/world3d/csg` booleans and polygon Depth/Spin/Path extrusion, scene `csg` combiners evaluated and hash-cached by `scenemodel.Build` with `TriMeshCollider` collision and `go tool game bake csg` to `.glb` | [World 3D](world3d.md#csg-blockouts-world3dcsg) |
| `LightmapGI`, `LightmapGIData` | `game bake lightmaps <scene.yaml>` (`pkg/render3d/lightbake`), `*.lightmaps.yaml` sidecars, object `lightmap: {static, texelScale}`, light `bake: static\|dynamic\|off`, and `scenemodel` PBR lightmap rendering | [3D rendering](render3d.md) |
| `Control`, `TextureProgressBar` | [gameui](gameui.md) widgets; `gameui.Custom` wraps external `CustomWidget` implementations, `gameui.CustomContainer` builds custom multi-child layouts, and `gameui.ImageProgress` fills an under/progress/over image stack directionally or radially | [gameui](gameui.md) |
| `Theme`, theme type variations | `gameui.Theme.Styles` with a `WidgetStyle` per widget type and state and named variations picked by a widget's `Variation`, `Panel.Theme` for a subtree, `styleBoxes`, `types` and `variations` in `theme` resource files, and a screen file's `theme` with a node's `variation` | [gameui](gameui.md#theme-styles) |
| `StyleBoxFlat`, `StyleBoxTexture`, `StyleBoxLine` | `gameui.StyleBox` of kind `StyleBoxFlat` (per-side border, per-corner radius, shadow, expand margins), `StyleBoxImage` (a `NineSlice`) or `StyleBoxLine` | [gameui](gameui.md#theme-styles) |
| `GridContainer`, `FlowContainer`, `AspectRatioContainer`, `ScrollContainer`, `TabContainer` | `gameui.Grid`, `gameui.Flow`, `gameui.AspectBox`, `gameui.Scroll`, and `gameui.Tabs` in Go or `grid`, `flow`, `aspect_box`, `scroll`, and `tabs` nodes in `*.screen.yaml` | [gameui](gameui.md#grid-flow-aspect-ratio-scroll-and-tab-containers) |
| `OptionButton` | `gameui.Dropdown` showing the selected `MenuItem` (icon + label) and opening a safe-area-placed popup or `MenuSheet` on `Layers` with keyboard, gamepad, pointer and touch support | [gameui](gameui.md#dropdown-and-popup-menus) |
| `PopupMenu` | `gameui.Menu` opened via `Layers.OpenMenu` (`MenuAt`, `MenuAtPoint`, `MenuSheet`) or widget `OnContextMenu` (right-click / touch long-press), supporting icons, separators, disabled entries, checkboxes, radios, type-ahead and nested submenus | [gameui](gameui.md#dropdown-and-popup-menus) |
| `MenuButton` | `gameui.MenuButton` opening an attached `gameui.Menu` popup anchored to the button | [gameui](gameui.md#dropdown-and-popup-menus) |
| `LineEdit` | `gameui.TextField` (or `text_field` in `*.screen.yaml`) backed by a hidden native NSGo input via `Root.AttachInput`, with IME composition, `MaxLength`, `Filter`, `Secret`, undo, clipboard and `OnScreenKeyboard` | [gameui](gameui.md#text-fields-ime-clipboard-and-on-screen-keyboard) |
| `TextEdit` | `gameui.TextArea` for multi-line notes reusing the same `Root.AttachInput` native bridge | [gameui](gameui.md#text-fields-ime-clipboard-and-on-screen-keyboard) |
| `LabelSettings` | `resource.LabelStyle` (`type: labelStyle` YAML resource) shared via `resource.Library.LabelStyle`, applying font, size, color and `text.TextEffects` (`Outline`, `Shadow`, `Underline`, `Strike`) to labels and platform text | [resource](resources.md#labelstyle), [text](text.md#text-effects) |
| `DisplayServer` clipboard, virtual keyboard & IME (`clipboard_get`/`set`, `virtual_keyboard_show`/`hide`/`get_height`, `window_set_ime_position`) | `core.Scope.ReadClipboard`/`SetClipboard`/`ReadClipboardItems`/`WriteClipboardItems`/`DismissKeyboard`, `core.Env.KeyboardHeight`, and `gameui.Root.AttachInput` (`IMEBounds`, `KeyboardOffset`, `DismissKeyboard`, `OnScreenKeyboard`) | [gameui](gameui.md#text-fields-ime-clipboard-and-on-screen-keyboard) |
| `Decal`, `GPUParticles3D`, `Sprite3D`, `Label3D`, `Path3D` | Scene object `decal`, `particles3d`, `sprite3d`, `label3d` and `path3d` records | [3D scenes](scene3d.md) |
| `GPUParticles3D` | `particles.Emitter3D` + `GPUParticles3D` (quads & flipbooks), `GPUMeshParticles3D` / `render3d.UploadParticleInstances` (arbitrary mesh draw passes), and `GPUParticleTrails3D` (ribbon or tube trails) | [particles](particles.md#3d-gpu-friendly-particles) |
| `ParticleProcessMaterial` | `particles.Emitter3DConfig` (`*.particles3d.yaml`): 3D shapes (`Points3D`, `EmitFromTriangles` / `render3d.EmitFromMesh`), `OrbitVelocity`/`RadialAccel`/`TangentialAccel`/`Damping` curves, `Colliders` (plane, box, sphere, SDF, heightfield, raycast), `Attractors` (sphere, box, vector field), seeded curl `Turbulence`, `Flipbook`, `Trail`, and `SubEmitters` (`atStart`, `atEnd`, `atCollision`, `constant`) | [particles](particles.md#3d-gpu-friendly-particles) |
| Instantiating a scene at run time (`PackedScene.instantiate()`) | `BuiltScene.Instantiate` (or `BuiltScene.NewInstancePool` for zero-alloc steady-state spawning), `entities.Prefab`, or a scene object's `scene` / `prefab` field; for 3D drawables, `scenemodel.BuildPrefab` / `BuildObject` + `Renderer.Add` (shared GPU meshes and textures) | [Scenes](scene.md#runtime-scene-instancing), [Entities](entities.md), [scenemodel](scenemodel.md#spawning-and-removing-3d-objects-at-run-time) |
| `queue_free()`, `call_deferred()`, `_enter_tree()` / `_exit_tree()` | `BuiltScene.Free` / `QueueFree` (deferred automatically during `Update`/`Step`/`PhysicsScene.Step`), `world.Commands()` (`Destroy`, `Spawn`, `Defer`, `SetLater`, `RemoveLater`, applied by `ApplyCommands` / `Scheduler.Step` / `FlushAfter`), and lifecycle hooks (`OnSpawn`, `OnDestroy`, `OnAdd`, `OnRemove`); for 3D scene drawables, `scenemodel.Renderer.Remove(handle)` + `parent.RemoveChild(node)` | [Scenes](scene.md#runtime-scene-instancing), [Entities](entities.md#deferred-commands), [scenemodel](scenemodel.md#spawning-and-removing-3d-objects-at-run-time) |
| `Sprite3D` | `render3d.Sprite3D` emitting depth-tested `BillboardBatch` / `GPUBillboardBatch` instances with frame grid, region or `sprite.Atlas` frames, `PixelSize`, centering, offset, flips, cutout/pre-pass/hash alpha, `Shaded`, `NoDepthTest` and `FixedSize` | [3D rendering](render3d.md#depth-tested-gpu-billboards-sprite3d-animatedsprite3d-and-label3d) |
| `AnimatedSprite3D` | `render3d.AnimatedSprite3D` driving `Sprite3D` from `animclip` flipbook clips (`FromFrames`, `FromAsepriteTag`, `FromSpriteAnimation`) with `Play`, `Seek`, `Update` and `OnEvent` | [3D rendering](render3d.md#depth-tested-gpu-billboards-sprite3d-animatedsprite3d-and-label3d) |
| `Label3D` | `render3d.Label3D`, `GPUSDFTextAtlas` and `GPUSDFTextBatch` backed by `text.SDFFont.AppendWorldQuads` for depth-tested SDF/MSDF/MTSDF text with outlines, shadows, fixed screen size and optional `LightRig` shading | [3D rendering](render3d.md#depth-tested-gpu-billboards-sprite3d-animatedsprite3d-and-label3d), [text](text.md#text-in-3d-world-space) |
| `FogVolume` | Analytic fragment-only `render3d.FogVolume` + `render3d.FogVolumePass` (box, ellipsoid, cylinder with density, color, emission, height falloff, edge fade, Henyey-Greenstein anisotropy and optional directional shadow shafts) and scene object `fogVolume`, running on WebGL 2 / GLES 3.0 without compute shaders; Godot's froxel volumetric grid, 3D density textures and GI injection are out of scope | [3D rendering](render3d.md#local-fog-volumes) |
| `Resource`, `.tres`, `ResourceLoader` (`duplicate(true)`, `resource_local_to_scene`, `load_threaded_request`) | YAML resource files in a `resource.Library` (`Release`/`Retain` to drop unused files), `resource.Clone` for per-object copies, `localMaterial: true` on scene objects, and `assets.Group.AddResource` + `assets.GroupResource` for background loading into a library; images and sounds under `resources/` | [resource](resources.md), [assets](assets.md) |
| `ProceduralSkyMaterial`, `PhysicalSkyMaterial`, sky rotation | `sceneformat.SkyDoc` procedural/physical kinds and update fields; gradient and HDR rotation is rendered by `scenemodel` | [3D rendering](render3d.md) |
| Environment color adjustment, LUT, auto exposure and SSR | `render3d.ColorAdjust` (with 2D strip & `.cube` LUTs via `ParseCubeLUT` / `UploadCubeLUT`), `render3d.AutoExposurePass`, `render3d.SSRPass` in `PostStack3D`, `EnvironmentDoc.adjustments`/`autoExposure`/`ssr`, and `Environment.ForQuality` (`quality.Low` disables SSR and auto exposure) | [3D rendering](render3d.md#color-grading-luts-auto-exposure-and-ssr) |
| `Environment`, `CameraAttributesPractical`, `Compositor` | Environment glow/SSAO/AA and camera `dof` settings in scene files | [3D rendering](render3d.md) |
| Signals, `connect`, `emit` | `flow.Bus` with `Subscribe` and `Publish`; `core.Signal` for UI state | [flow](flow.md) |
| Light shadows, cascades, softness, fade and projectors | `sceneformat.LightDoc.shadow`, `fade` and `projector` fields | [3D rendering](render3d.md) |
| `ShaderMaterial`, `ShaderInclude`, global uniforms | `resource.Material.shader`, typed `params`, and future global shader parameter bindings | [Resources](resources.md), [3D rendering](render3d.md) |
| Advanced `BaseMaterial3D` effects (`rim`, anisotropy, detail, height, fade, stencil) | `render3d.Material.Features` with validated optional feature blocks | [3D rendering](render3d.md) |
| `StandardMaterial3D` maps and alpha/cull/depth modes | `resource.Material` texture-map, `alpha`, `cull`, `depth`, `uv` and `shading` fields | [Resources](resources.md) |
| `MultiMesh`, `MultiMeshInstance3D` | `render3d.MultiMesh`, `InstanceBuffer` and `GPUMesh.DrawInstanced` | [3D rendering](render3d.md) |
| `[connection]` in a `.tscn` | A scene file's `connections`, run by `sceneformat.Connect` and `Signals.Emit`, or deferred, as `CONNECT_DEFERRED` does, with `Signals.Enqueue` and `Flush`; `SpawnConnected` binds them to entities, and `Signals.Listen` subscribes from Go at run time, as `Signal.connect` does | [Editor & Scene Format](editor.md#connections-490) |
| `Timer` node, `await` on a signal | `flow.Timers`, `flow.Seq` and `flow.Wait` in Go; the built-in `timer` component in a scene, emitting `timeout` into its connections on `Signals.Update` | [flow](flow.md), [Editor & Scene Format](editor.md#built-in-timer-component-1362) |
| `Tween` | `tween.Tween`, `tween.Timeline` | [tween](tween.md) |
| `Path2D`, `Curve2D`, `PathFollow2D` | `tween.BezierPath` (`NewBezierPath`, `ClosestDistance`, `ClosestPoint`, `EvenPoints`), `tween.PathFollower` (`HOffset`, `VOffset`, `SeekDistance`), and scene components `path2d` and `path_follow2d` stepped by `BuiltScene.Update` | [tween](tween.md#curves-bézier-paths-and-followers), [Editor & Scene Format](editor.md#built-in-2d-path-and-follower-components-1372) |
| `RandomNumberGenerator` (`randf`, `randi_range`, `randfn`, `rand_weighted`) | `random.Stream` (`Float64`, `IntRange`, `Normal`, `WeightedIndex`), seeded and forked per purpose | [Determinism](determinism.md) |
| Input Map, `Input.is_action_just_pressed` | `input.Actions`, `JustPressed` | [input](input.md) |
| `CharacterBody2D.move_and_slide()` | `World.MoveAndSlide` / `MoveAndSlideWith` against bodies, shapes, tiles and static rigid bodies (`physics.MoveAndSlide` for tiles alone; `platformer.Controller.StepWorld` for platformers) | [physics](physics.md), [platformer](platformer.md) |
| `RigidBody2D`, joints | `physics.RigidWorld`, `RigidBody`, joints | [2D Rigid Bodies](physics2d-rigid.md) |
| `CharacterBody3D`, `RigidBody3D` | `physics3d.CharacterController`, `physics3d.World` | [physics3d](physics3d.md) |
| `UndoRedo` (`MergeMode`, `max_steps`, `get_version`, saved version) | `undo.History` with `DoMerge` and `EndMerge`, `Limit`, `Version`, `MarkSaved` and `Dirty` | [undo](undo.md) |
| `Performance` monitors, `add_custom_monitor()`, Profiler Monitors tab | `gamedebug.Monitors` (`Overlay.Monitors()`), built-in `MonitorEntities`/`MonitorParticles`/`MonitorPhysics`/`MonitorPhysics3D`/`MonitorNet`, Profiler panel **Monitors** tab, and MCP `game_perf_monitor` | [gamedebug](gamedebug.md#named-monitors), [Editor](editor.md#profiler-panel-and-frame-time-strip-912) |
| `Expression` (`parse`, `execute`) | `expr.Parse` / `expr.ParseVars` and `Expr.Eval`, shared by `dialogue`, `gamedebug.Console` and `datatable` | [Expressions](expr.md) |
| `TranslationServer.format_number`, `get_percent_sign` | `l10n.FormatNumber`, `FormatInteger`, `FormatPercent`, `FormatCompact`, `FormatList`, `FormatDuration`, and `{name, style[, option]}` placeholders in string tables | [l10n](l10n.md#locale-aware-formatting) |
| `TranslationServer.get_language_name`, `get_locale_name` | `l10n.LanguageName` and `l10n.LanguageNameIn` (also used by `gameui.SettingsMenu` to fill empty `SettingsLocale.Label` values) | [l10n](l10n.md#locale-aware-formatting) |
| CSV / gettext `.po` translation import, `.pot` generation | `l10n.ExportTablesCSV` / `ImportTablesCSV`, `ExportPO` / `ImportPO` / `ExportPOT`, `go tool game l10n export\|import\|keys`, and the Localization panel's Import/Export preview | [l10n](l10n.md#csv-and-gettext-popot-exchange), [Command Line](cli.md#l10n) |
| Export presets, export templates | `nsgo.yaml` and `go tool nsgo build` | [Building and Shipping](shipping.md) |
| Movie Maker mode (`--write-movie`) | `go tool game dev -movie out/ -fps 60` and `gamedebug.RecordMovie` (PNG sequence + `movie.yaml` + optional `audio.wav` for `ffmpeg`) | [gamedebug](gamedebug.md#deterministic-movie-frames) |
| `EditorPlugin`, editor addons | An `editor.Plugin` compiled into the game's own editor command | [Editor plugins](editor.md#editor-plugins-492-898) |

## Scenes

A Godot scene is a saved node tree you instance or switch to. Here the two jobs are split:

- **What a scene contains** is a YAML document with `version: 1`: a camera, tilemaps and ordered layers of placed objects, each with a transform, a sprite and free-form `components` and `properties` (the role of exported variables). `sceneformat.Parse` reads it and refuses unknown fields; `sceneformat.Build` turns it into layers ready to draw; `sceneformat.Dependencies` (or `go tool game deps <scene>`) lists every asset and sub-scene it depends on. See [Editor & Scene Format](editor.md).
- **Which scene runs** is `scene.Manager`, which holds a stack of `scene.Controller` values. `Switch` replaces the current scene with a `Fade`, `Crossfade` or `Wipe` transition, `SwitchWhenLoaded` pairs with `assets.Group.AddScene` and `assets.LoadingScreen` for threaded background loading (the role of `ResourceLoader.load_threaded_request` + `change_scene_to_packed`), `Reload` restarts the active top controller (like `reload_current_scene`), `Push` lays a pause menu over it and `Pop` returns. See [scene](scene.md).

`Controller.Enter` receives a child `*core.Scope` of its own. Loops, timers, sounds and signals made on it are disposed when the scene exits, which covers what `_ready`, `_exit_tree` and `queue_free` do for a scene's own objects.

Autoloads have a place in `game.yaml`: its `autoload` section lists the scenes and resources to load at startup and names the main scene, and `LoadAutoloads` reads and validates them all before the first frame (see [Reading it in a game](project.md#reading-it-in-a-game)). Any other singleton is a plain Go value: make it once in the root component and pass it to the scenes that need it.

## Nodes

There is no single node class that everything inherits from. Pick the piece that fits:

- **2D drawing**: a `scene.Scene` holds layers; a layer in `SpaceWorld` draws under the scene's camera (like `Node2D` under a `Camera2D`) and a layer in `SpaceScreen` draws in view space (like a `CanvasLayer`). Layers hold tilemaps, sprite batches and `scene.Drawable` values with their own `Draw`, `Update` and hit-test hooks. See [scene](scene.md), [sprite](sprite.md) and [tilemap](tilemap.md).
- **3D hierarchy**: `scene3d.Node` has a parent, children, a local transform, tags (Godot's groups, found with `FindByTag`), named sockets for attachments and typed values set with `SetAttachment`. See [scene3d](scene3d.md).
- **Game objects with behaviour**: instead of a script per node, keep data in components on an `entities.World` and write systems that run in a declared order each fixed step. `Prefab` stamps the same components onto new entities, as instancing a small scene does; `world.Commands()` defers spawns, destroys (`queue_free()`) and component edits until `ApplyCommands` (or the end of `Scheduler.Step`, or after a `FlushAfter()` system), and `OnSpawn`/`OnDestroy`/`OnAdd`/`OnRemove` hooks take the place of `_enter_tree()` and `_exit_tree()` for releasing resources. See [Entities](entities.md).
- **HUD and menus**: Godot's `Control` nodes become ordinary NSGo views layered over the canvas, or [gameui](gameui.md) widgets drawn inside it.

2D coordinates match Godot's: X right, Y down, rotation clockwise in radians. 3D matches too: right-handed, Y up, `-Z` forward, one unit a metre (see [math3d](math3d.md) and [3D Models from Blender](3d-models-blender.md)).

## Resources

Godot's `.tres` resources map to [resource](resources.md) files: one YAML document each, with a `type` and `version` header, for materials, curves, gradients, animation clips, UI themes, sound bus layouts and physics materials. A `resource.Library` loads them from an `fs.FS` by path and keeps one value per path, as `ResourceLoader` caches a loaded resource. Call `resource.Clone` when one object needs its own mutable copy (`Resource.duplicate(true)`), or set `localMaterial: true` on a scene object (`resource_local_to_scene`) so `sceneformat.Build` clones its material while `SyncMaterials` still hot-reloads unmodified fields. Call `Library.Release` to evict unused files from the cache, or preload resource files in the background with `assets.Group.AddResource` and `assets.GroupResource`, which retain each loaded path in the library and release it when the group is released.

Images and sounds the game loads at runtime go in `resources/` and are opened by `"asset:<path>"` URIs, such as `core.Src("asset:hero.png")`, on every target. Data that `assets.Manager` reads itself, such as atlas JSON, raw bytes and your own parsed files, comes from the file system you give it: embed it with `//go:embed` and pass `assets.NewManager(cx, assets.WithFS(fsys))`, or pass `WithReadAsset` for custom storage. Without either, the manager reads an `assets/` directory relative to the working directory, which works only for desktop runs from the project root. `assets.Manager` loads atlases, sounds, images, bytes and your own parsed files in named groups off the engine goroutine, reports progress as signals for a loading screen and releases a group when its scene ends. See [assets](assets.md).

Files are read in the form the tool that made them writes, with no import step between them and the game, except where `game assets` builds them: it packs atlases, encodes KTX2 textures, converts sounds, bakes fonts into bitmap fonts and packs glTF models into GLB files, and the `.import` files map to its import settings sidecars, YAML files such as `hero.png.import.yaml` beside each image, sound, font or model that hold its compression, filter, sprite sheet slicing, loop points, font size and characters, or model scale ([Command Line](cli.md#assets)). Files the game reads as they are include TexturePacker and Aseprite atlases ([sprite](sprite.md)), Tiled maps ([tilemap](tilemap.md)) and glTF models ([3D Models from Blender](3d-models-blender.md)). For your own `Resource` subclasses, write a YAML or JSON file and decode it into a Go struct, refusing unknown fields as the scene format does.

Saved games take the place of `ConfigFile` and `FileAccess` writes: [save](save.md) keeps versioned JSON slots with migrations and a backup.

## Signals

Godot's signals do two jobs here, each with its own tool:

- **Gameplay events** between systems go through a typed `flow.Bus`. A struct type is the signal; `flow.Subscribe` connects, `flow.Publish` emits at once, `flow.Enqueue` with `Bus.Flush` emits later (Godot's deferred connection) and `flow.SubscribeOnce` is a one-shot connection. Nothing is keyed by a string, so a misspelt event does not compile. See [flow](flow.md).
- **Events of a scene's objects**, such as a door's `opened`, are the events a scene file's `connections` wire; `Signals.Listen` subscribes a Go function to them at run time, on one object or on every object that declares the event, with once and deferred options as `Object.connect` has. See [Editor & Scene Format](editor.md#listening-to-events-from-go).
- **State a view shows**, such as a score in the HUD, is a [`core.Signal`](https://pkg.go.dev/github.com/nsgo-dev/nsgo/core#Signal). A view that reads it re-renders when it changes, without a handler wired by hand.

Waiting with `await` becomes a step sequence: `flow.Seq(flow.Wait(d), flow.Do(fn))` run by a `flow.Runner` each fixed step, with no goroutines. The `Timer` node becomes `flow.Timers.After` and `Every` in Go, or a scene object's built-in `timer` component (`seconds`, `oneShot`, `autostart`), whose `timeout` the scene's connections wire with no code at all. Area callbacks such as `body_entered` are covered under physics below.

## Input map

Godot's Input Map becomes an `input.Actions` value: bind names to inputs, call `Step` once at the start of each fixed update and ask about that step.

| Godot | Here |
| --- | --- |
| Adding an action in Project Settings | `actions.Bind("jump", input.Key("space"), input.GamepadButton(gamepad.ButtonSouth), input.TouchRegion(rect))` |
| `Input.is_action_pressed("jump")` | `actions.Pressed("jump")` |
| `Input.is_action_just_pressed("jump")` | `actions.JustPressed("jump")` |
| `Input.is_action_just_released("jump")` | `actions.JustReleased("jump")` |
| `Input.get_axis("left", "right")` | `actions.BindAxis("move_x", "left", "right")`, then `actions.Axis("move_x")` |
| `TouchScreenButton` | `input.TouchRegion`, or `input.TouchControls` with a YAML `TouchLayout` of on-screen sticks and buttons |
| Saving remapped controls | `actions.Save` and `actions.Load` in `core.Storage` (`Load` merges per name so defaults added later stay bound; `LoadReplace` replaces all) |

Call `actions.Step()` at the start of each fixed update, `actions.WatchKeys(cx)` to read keys anywhere on the window, and `actions.WatchGamepads(cx)` to read controllers. `Key` follows the keyboard layout and `KeyCode` follows physical position. After `TouchControls.BindActions(actions)`, its on-screen controls drive the same actions and axes. See [input](input.md).

## Physics

The 2D physics package works in the same screen space as the drawing and steps on the loop's fixed `dt`.

- **`CharacterBody2D`**: `World.MoveAndSlide(body, dt)` and `World.MoveAndSlideWith(body, dt, opts)` sweep a `Body`'s shape against static and kinematic bodies (including `Body.OneWay` platforms), solid and one-way tiles, and static `RigidBody` colliders, sliding along non-axis-aligned normals and returning `Collisions` plus `OnFloor`, `OnWall` and `OnCeiling` with configurable `UpX`/`UpY`, `FloorMaxAngle` and `MotionFloating` (top-down) mode — matching Godot's `move_and_slide()`, `is_on_floor()`, `get_slide_collision()`, `up_direction` and `motion_mode`. `physics.MoveAndSlide(body, grid, dt)` remains available for tile-only movement, and `CharacterBody.MoveWorld` / `platformer.Controller.StepWorld` add slopes and moving platforms. See [physics](physics.md) and [platformer](platformer.md).
- **`Area2D`**: a `physics.Trigger` added with `World.AddTrigger` calls `OnEnter`, `OnStay` and `OnExit` from `World.StepTriggers`, as `body_entered` and `body_exited` do.
- **`RayCast2D` and `intersect_ray`**: `World.RaycastFirst` and `World.Raycast`; `World.QueryOverlap` and `QueryPoint` cover shape and point queries.
- **Collision layers and masks**: the `Layer` and `Mask` fields (`LayerMask`) on bodies and triggers.
- **`RigidBody2D` and joints**: `physics.RigidWorld` with `RigidBody` boxes and circles; `RevoluteJoint` is a `PinJoint2D`, `SpringJoint` a `DampedSpringJoint2D` and `DistanceJoint` a fixed rod. See [2D Rigid Bodies](physics2d-rigid.md).
- **3D**: `physics3d.CharacterController` walks a capsule over slopes and stairs as `CharacterBody3D` does, and `physics3d.World` steps rigid boxes, spheres and capsules. See [physics3d](physics3d.md).

2D shapes are boxes, circles, convex polygons (up to 8 vertices, optionally rounded), capsules, segments and chains (see [physics](physics.md#polygons-capsules-segments-and-chains)); a concave outline is built from several convex polygons or, for static level edges, a chain. Scene files can place only box and circle colliders so far (#1379). In 3D, bodies are boxes, spheres and capsules, and static level geometry can collide as a triangle mesh or a heightfield: `ConcavePolygonShape3D` maps to `physics3d.TriMeshCollider` added with `World.AddTriMesh`, and `HeightMapShape3D` to `physics3d.HeightfieldCollider` added with `World.AddHeightfield`.

## Debugging

Godot's built-in script debugger maps to the Go toolchain's debugger, [Delve](https://github.com/go-delve/delve), which is stronger than GDScript's: breakpoints, stepping and variable inspection all work, and the game rebuilds and restarts around them. Run `go tool game dev -debug` (or press the editor's **Debug** button, **Mod+Shift+D**) to run the native build under Delve; the printed or status-bar address goes into the `Attach to game` VS Code configuration every template ships in `.vscode/launch.json`, or into a GoLand **Go Remote** configuration, and stays the same across rebuilds so the IDE reconnects after every build. A `file:line` line in the editor's Output panel — every Go stack frame of a panic included — opens the Go file at that line in the external editor. See [Command Line](cli.md#dev) and [Editor](editor.md).

## Export

Export presets become `nsgo.yaml` at the project root: the app's name, identifier, version, icons and the targets to build. There are no export templates to download, because Go cross-compiles; only iOS and signed macOS builds need a Mac with Xcode.

| Godot | Here |
| --- | --- |
| Running the project from the editor | `go tool nsgo dev`, with `-target web`, `ios_simulator` or `android` |
| `export_presets.cfg` | `game.yaml` (`export.presets` with `name`, `platform`, `targets`, `features`, `tags`, `include`/`exclude`, and top-level `overrides`) + `nsgo.yaml` (`icon`, `sign`, `id`, `version`) |
| `OS.has_feature("demo")`, feature-tag overrides | `project.HasFeature("demo")`, `project.Features()`, and `gameProject.For(project.Features())` |
| `godot --export-release "Demo"` | `go tool game release -preset steam-demo` (or `go tool nsgo build`) |
| Export for a store | `go tool game release -channel store` |

`go tool nsgo check -target all` vets the game for every target before a release. See [Building and Shipping](shipping.md), and [Getting Started](getting-started.md) for a first project.

Godot-style 2D particle damping and radial or tangential forces map to the optional fields on `particles.Emitter`.
