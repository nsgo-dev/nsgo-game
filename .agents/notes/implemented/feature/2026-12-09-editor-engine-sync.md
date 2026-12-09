# Agent Note: Synchronize the scene editor with v4 engine features, 3D GPU post-processing, and in-editor baking

Status: implemented

## Problem

The NSGo Game Editor (`pkg/editor`, `pkg/editor/editorcmd`, `apps/editor`, `internal/gamecli`) drifted behind the current engine (`sceneformat` v4, `scenemodel`, `resource.Material`, `cutscene` v2, `render3d/lightbake`, `project` v2):

- Standalone launches via `apps/editor` started on a non-maximized window, kept the demo physics component registry when switching into real projects (causing unknown-component failures), and rendered an empty black canvas in Demo Room because `DemoAtlasMap()` left image pixels nil.
- Opening a 3D scene left `ViewMode` on 2D instead of switching to 3D, and the 3D GPU viewport drew directly via `RecordDraw` instead of `RecordDepthPrepass` + `RecordScene`, dropping SSAO, HDR Bloom/Glow, AutoExposure, SSR depth, and volumetric fog/smoke passes.
- `usesScene3DFeatures`, `isEmptyObjectOverride`, `cloneResolvedObjectOverride`, `cloneMaterial`, and cutscene clip/track cloning missed newer v4 fields, risking silent data loss on edit/undo/override.
- Environment, Light, Camera, Material, and Object inspectors lacked UI for physical/procedural sky, height fog, post-processing (Glow/SSAO/SSR/AutoExposure/Adjustments/Lens), focal-length/DOF cameras, light shadows/temperature/projector, toon/clearcoat/sheen/anisotropy/subsurface/shader materials, CSG/FogVolume/SmokeDomain/Decal/Label3D/Sprite3D/Particles3D/Fur/Path3D/Sound/SoundZone objects, and in-editor 3D baking/rendering/GLB export.
- Cutscene editor lacked 3D scene preview and the 10 newer `TrackKind` variants (`ik`, `aim`, `splineik`, `ragdoll`, `copy`, `driver`, `parent`, `spring`, `simulation`, `stretch`).
- Built-in dock panel titles, collision modes, and several prompts were hardcoded in English; File Browser / Quick Open (`OpenProjectFile`) omitted terrain, data tables, animation clips, tilesets, particles, rooms, rigs, and grid maps; external disk watching did not reload open `.material.yaml` or `.cutscene.yaml` files.

## Decision

Bring the editor up to full parity with the current engine in one cohesive architecture pass:

- **Session & Window Lifecycle**: `editorcmd.Show` starts maximized (`nsgo.WindowMaximized()`) with `1440x900` default and `1024x640` minimum constraints, wires `DefaultRecentProjectsPath`, tracks `demoComponents` so `OpenProject` drops the demo-only registry cleanly, generates real RGBA pixel art in `DemoAtlasMap()`, and automatically switches `ViewMode = ViewMode3D` when opening any 3D scene (`sceneDocIs3D` in `OpenProject`, `OpenFile`, `OpenScene`, and `OpenYAML`).
- **Data Integrity**: Delegate `cloneResolvedObjectOverride` to `ObjectDoc.Clone()`, expand `usesScene3DFeatures` and `isEmptyObjectOverride` for all v4 fields, deep-clone `resource.Material` and `cutscene.Track`/`Clip` slices and pointer fields, register `navlink`/`coverpoint`/`sound` built-in components, and fix `AddSceneRailObject("trigger")` to emit `trigger3d`/`trigger2d`.
- **3D GPU Viewport & Creation**: Upgrade `viewport3d_gpu.go` to `RecordDepthPrepass` + `RecordScene` with `FormatDepth32Float` depth; complete `scene3DAssets` (`LUT`, `LightmapSidecar`, `Shader`, `Bytes`) and `lookKey3D` hashing; add `Normal`/`Depth`/`ObjectID` shading modes, grid toggle, isometric camera preset, 3D wireframes (`Decal`, `FogVolume`, `SmokeDomain`, `Path3D`, `Sound`, `SoundZone`), and full 3D object creation commands (`Mesh`, `CSG`, `FogVolume`, `SmokeDomain`, `Decal`, `Label3D`, `Path3D`, `Sound`, `SoundZone`, all 4 light kinds, 3D camera).
- **Inspectors, Materials, Cutscene, and 3D Bake/Export**: Expose all v4 Environment/Light/Camera/Material/Object fields with undoable edits (`EditObjectDoc`, `SetLayerAppearance`, `SetLayerAutoscroll`, `SetProjectWindowFullscreen`); wire 3D cutscene preview, all 10 new `TrackKind`s, and undoable track/clip add/delete; add a first-class dockable `PanelBakeExport3D` (`bake3d`) invoking real `lightbake.BakeScene`, `scenemodel.BakeCSG`, `scenemodel.EncodeGLB`, and `lightbake.RenderCameraImage` / `scenemodel.RenderImage`.
- **i18n, File Workflows & Start Screen**: Localize all 24 built-in dock panel titles (`panel.*` in canonical `en.yaml`/`zh.yaml`), collision modes, and remaining strings; unify File Browser and `OpenProjectFile` across all project file types; classify `.obj`/`.stl` as `AssetImportModel`; reload clean externally edited `.material.yaml` and `.cutscene.yaml` in `PollDiskChanges`; complete Start Screen swatches for all 27 templates and add a curated `StartExamples` sidebar section auto-discovered when running inside the repository.

## Alternatives considered

- **Wrapping `kiln` CLI subprocesses for in-editor baking/rendering** — avoids linking `lightbake` into `pkg/editor`. Rejected because `pkg/render3d/lightbake` and `pkg/scenemodel` are already in the same Go module; calling them directly works in standalone `NSGo Game Editor.app` bundles without requiring `kiln` on `PATH` and supports undoable scene mutations (`Doc.Lightmaps`, CSG-to-GLB replacement) directly in memory.
- **Keeping `OpenYAML` on `ViewMode2D` and only auto-switching in `OpenFile`/`OpenProject`** — avoids surprising callers that open snippets in 2D. Rejected because `sceneDocIs3D` only returns true when 3D scene fields (`environment`, `lightmaps`, 3D lights/cameras/meshes/CSG/models) are present, so 2D scenes are completely unaffected while every 3D entry point behaves consistently.
- **Leaving dock panel titles English-only to avoid touching `LayoutFile` keys** — zero risk to saved layouts. Rejected because `LayoutFile` persists stable panel keys (`scene_tree`, `inspector`, `bake3d`), never display titles, so translating `panelTitle()` and `Panels()` via `e.T(spec.titleKey)` localizes the UI and menus without breaking any layout file or English test assertion.

## Consequences

- **Benefits**: Standalone `apps/editor` and `game editor` now launch maximized into a fully localized dark/light experience, render real 3D scenes with full HDR/Bloom/SSAO/Fog/Sky parity, edit all v4 scene/material/cutscene features with undo/redo, and bake lightmaps/CSG, render path-traced stills, and export GLB directly inside the editor.
- **Costs and known limits**: Adding `PanelBakeExport3D` adds one dock panel key (`bake3d`) and ~240 localized strings across `en.yaml` and `zh.yaml` kept canonical by `TestLocaleCatalogsComplete`. Heavy path-trace renders or high-resolution lightmap bakes run synchronously when invoked; moving long bake jobs onto a cancellable background task with a progress bar is a natural follow-up.

## Verification

- `go tool nsgo check ./pkg/editor/...`, `go tool nsgo check ./internal/gamecli`, and `go tool nsgo check ./apps/editor` pass with zero warnings.
- `pkg/editor/editor_sync_test.go` verifies demo atlases, project-switch registry cleanup, 3D auto-view-mode, all new 3D creation/editing commands, real raster & path-trace still renders, GLB export, CSG bake + undo, lightmap bake, cutscene new tracks/clips, layer appearance/autoscroll, fullscreen project setting, Chinese dock panel titles, `.obj`/`.stl` import classification, and material external disk reload.
- `EDITOR_SYNC_SHOTS=1 go tool nsgo test -target macos -screenshots ... -run TestEditorSyncVisualMacOS ./pkg/editor` visually verified Dark/Light Chinese Start Screen, live GPU rendering of `examples/showcase3d/assets/square.scene.yaml` with the Environment panel, the 3D Bake/Render/Export panel, and the v4 Material Editor on macOS.
- `bun run verify-notes` validates this note.
