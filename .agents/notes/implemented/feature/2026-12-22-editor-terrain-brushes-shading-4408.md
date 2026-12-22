# Agent Note: Advanced 3D Terrain Brushes, 3D Scatter Brush, and Viewport Diagnostic Shading Modes

Status: implemented

## Problem

The 3D editor (`pkg/editor`) supported basic terrain height sculpting (`Raise`, `Lower`, `Smooth`, `Flatten`, `SetHeight`, `PaintLayer`, `PaintFoliage` density grids) and six shading modes (`Lit`, `Unlit`, `Wireframe`, `Normal`, `Depth`, `ObjectID`), leaving three gaps for open-world authoring and performance auditing (#4408):

1. Authors lacked natural landscape sculpting brushes (`Ramp`, `Terrace`, `Noise`, `Erosion`, custom alpha `Stamp`, and per-cell `Hole` paint/restore pairing with `world3d.Heightmap.SetHole`).
2. `TerrainBrushPaintFoliage` painted only coarse density-map grids and could not place or erase individual explicit instances onto terrains (`world3d.FoliageLayerDoc.Instances`) or arbitrary 3D scene meshes with spacing, slope, normal-alignment, scale, and yaw controls.
3. The 3D viewport had no diagnostic shading modes for auditing fragment overdraw, UV0 distortion/seams, UV2/lightmap texel density, or Cascaded Shadow Map split bands.

## Decision

Keep all new brush logic, scatter tooling, and diagnostic GPU rendering self-contained inside `pkg/editor` without modifying `pkg/render3d`, `pkg/scenemodel`, `pkg/world3d`, or `pkg/sceneformat`:

- **Advanced terrain brushes (`pkg/editor/terrain.go`, `pkg/editor/terrain_brushes_advanced.go`, `pkg/editor/terrain_ui.go`)**:
  - Append `TerrainBrushRamp`, `TerrainBrushTerrace`, `TerrainBrushNoise`, `TerrainBrushErosion`, `TerrainBrushStamp`, and `TerrainBrushHole` to `TerrainBrushMode`, validating and clamping all brush parameters on `SetTerrainBrush` and rejecting non-finite coordinates.
  - Implement deterministic hash-based 2D FBM noise, snapshotted thermal + hydraulic erosion (zero scan-order bias), bilinear custom/preset alpha stamps (`LoadTerrainStampImage`, `GenerateTerrainStampPreset`), two-point `Ramp` (interactive drag preview and explicit `SetTerrainRampStart` / `ApplyTerrainRamp`), and per-cell `Hole` painting/restoration wired directly to `world3d.Heightmap.SetHole` with `HoleMap` PNG saving and raw-heightmap raycast fallback when `HoleErase` is active.
  - Coalesce every stroke into one `terrainStrokeCmd` in `Editor.History` (including `holeDelta` records) with zero-delta early-out and clean cancellation on `Escape`, `Save`, `Undo`/`Redo`, `Play`, `OpenProject`, `OpenDemo`, and tab switches.

- **Direct 3D foliage/prop scatter brush (`pkg/editor/scatter3d.go`, `pkg/editor/viewport3d_ui.go`, `pkg/editor/viewport3d.go`)**:
  - Add `ScatterBrush3D` (`ScatterBrushOff`, `ScatterBrushPaint`, `ScatterBrushErase`) targeting either explicit terrain foliage (`world3d.FoliageLayerDoc.Instances` with live `scenemodel.Terrain.RebuildFoliage` sync) or 3D scene prop `ObjectDoc`s tagged `scatter3d` when hitting arbitrary 3D scene meshes (or when `ScatterTargetProp` / explicit prop assets are configured).
  - Raycast candidate disks along the hit surface tangent frame against `scene3d` mesh colliders and standalone terrains while skipping hidden/locked objects and previously scattered props, enforcing `MinSpacing`, `MinSlope`/`MaxSlope`, `AlignToNormal`, `ScaleMin..Max`, `YawMin..Max`, and deterministic coordinate+seed PRNG placement.
  - Coalesce paint and erase strokes into single undoable `History` commands (`scatter3DFoliageCmd` / `scatter3DPropCmd`) with zero-delta early-out and matching lifecycle cancellation hooks.

- **Diagnostic 3D viewport shading modes (`pkg/editor/viewport3d_diagnostics.go`, `pkg/editor/viewport3d_gpu.go`, `pkg/editor/state.go`)**:
  - Append `Shading3DOverdraw`, `Shading3DUVChecker`, `Shading3DLightmapTexelDensity`, and `Shading3DCSMCascades` to `Shading3D`.
  - Keep a lazily created `viewport3DDiagRenderer` owned by `viewport3DRenderer` that uploads a unified 48-byte diagnostic vertex layout (`pos`, `normal`, `uv0`, `uv2`, `aux` carrying CPU triangle texels-per-meter fallback and lightmap resolution) for visible drawables and terrains.
  - Render `Overdraw` in two passes (additive `BlendOne + BlendOne` accumulation with depth writes disabled into an offscreen RGBA8 target, resolved by a fullscreen triangle through a 6-stop cold-to-hot heatmap palette); render `UVChecker`, `LightmapTexelDensity` (`fwidth(uv2) / fwidth(world_pos)` with CPU area fallback when derivatives are zero), and `CSMCascades` (using `render3d.FitCascadesFromCamera`) in single depth-tested passes.
  - Use a two-stage retirement queue (`pendingRetire` -> `readyToClose`) so replaced GPU buffers, bind groups, and offscreen targets are never closed mid-encoder, and release all diagnostic resources cleanly on `viewport3DRenderer.close()`.

## Alternatives considered

- **Extend `scenemodel.Renderer` with four new `scenemodel.Shading` enum values and shaders**: Reuses `scenemodel`'s internal mesh upload cache and draw list directly, avoiding a second diagnostic vertex buffer upload when diagnostic modes are active. Rejected because diagnostic editor visualizations are editor-only tools that should not expand runtime `scenemodel` shader variants or risk hitting the 64 KiB WGSL source limit across all game builds.
- **Single-pass additive RGB overdraw without an offscreen resolve target**: Avoids allocating an offscreen `RenderTarget` for `Shading3DOverdraw`. Rejected because raw additive RGB addition saturates linearly along a single hue vector rather than mapping exact fragment layer counts (`0, 1, 2, 3, 4, 5+`) cleanly across a readable cold-to-hot heatmap palette.
- **Store arbitrary-mesh scattered instances inside `world3d.FoliageLayerDoc.Instances`**: Keeps all scattered items in one slice. Rejected because `FoliageInstanceDoc` stores 2D `[x, z]` coordinates whose `Y` elevation is sampled from a terrain heightmap and cannot represent arbitrary 3D mesh surfaces, overhangs, or tilted normals without changing `world3d`'s published v1 YAML schema.

## Consequences

- **Benefits**:
  - Zero changes to runtime packages (`render3d`, `scenemodel`, `world3d`, `sceneformat`), keeping game binaries unaffected.
  - Switching between any diagnostic shading mode and `Shading3DLit` leaves `scenemodel.Renderer`'s lit pipeline state untouched and restores pixel-identical `Lit` output with zero GPU resource leaks.
  - All 6 advanced terrain brushes and the 3D scatter brush are deterministic, coalesced per stroke in `Editor.History`, and covered by unit and software-GPU tests.
- **Costs**:
  - Activating a diagnostic shading mode lazily uploads a diagnostic vertex buffer copy of visible scene meshes and terrain geometry once per scene generation (and terrain edit revision), adding transient GPU memory only while a diagnostic mode is used in the editor.
  - `viewport3DDiagRenderer` draws static/rigid meshes and terrains using each node's current `WorldMatrix()`; skinned vertex deformation and custom vertex-displacement shaders are visualized in their rest/node pose during diagnostic passes.
