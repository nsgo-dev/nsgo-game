# Agent Note: Per-model-node 3D light and shadow masks (`ObjectDoc.NodeMasks`)

Status: implemented

## Problem

3D light and shadow linking in `nsgo-game` matches each light's `LightMask` and `ShadowMask` against a drawable's 32-bit render layer (`ObjectDoc.Layers` / `scene3d.Node.Layer`, see [render3d shadow modes and light masks](2026-12-02-render3d-shadow-cull-visibility-1370.md) and [lightbake light and shadow linking](2026-12-22-lightbake-light-shadow-linking-4614.md)). Because a model object could only carry one `layers` value for all of its glTF nodes, importers expressing Blender light/shadow linking had to split a model into one scene object per root node and drop animations targeting the single model (#4864).

## Decision

Add `ObjectDoc.NodeMasks` (`map[string]NodeMasksDoc`, YAML key `nodeMasks`, scene version 4) and `ObjectOverride.NodeMasks` (`*map[string]NodeMasksDoc`) in `pkg/sceneformat`, keyed by glTF node name, where each `NodeMasksDoc` carries optional non-zero `LightMask *uint32` and `ShadowMask *uint32`.

- **Independent descendant inheritance**: during `scenemodel.Build`, `gltfObject` propagates `(lightMask, shadowMask)` top-down across the glTF node tree (including ancestors above `modelNode` when `modelNode` is set). Each mask field inherits independently from its nearest ancestor that sets it, falling back to the object's `layers` (or `scene3d.LayerDefault = 1` when `0`) when unset.
- **Separation from camera visibility**: `scenemodel.Drawable`, `render3d.DrawItem`, `render3d.ResolvedDraw`, and `lightbake.StaticMesh` carry optional `LightMask` and `ShadowMask` fields (0 falling back to `Layer`). Camera culling (`Queue.Build*`) and decal receivers continue to use `Layer`, direct lighting uniforms (`drawUniform`, instanced draws, batch instancing compatibility) use `EffectiveLightLayer()`, and shadow passes (`Queue.BuildShadowCasters`, `ShouldCastShadow`, `lightbake` `lightLinks`) use `EffectiveShadowLayer()`.
- **Strict validation and lossless round-trip**: `sceneformat.Validate` gates `nodeMasks` on version 4+, requires `model`, forbids combining it with `modelMesh`, refuses unknown fields (`KnownFields(true)`), empty node names, empty entries (`{}`), and `0` masks (preventing silent fallback to layer 1 in shaders where `0u` means `LayerDefault`). `scenemodel.Build` reports any key that names no node in the model as a `*sceneformat.FieldError` at `nodeMasks.<name>`. Scenes without `nodeMasks` serialize byte-identically to before.

## Alternatives considered

- **Reusing `scene3d.Node.Layer` per glTF node**: rejected because a single 32-bit bitmask cannot express independent light-linking and shadow-linking layers on the same node, and changing `Node.Layer` would also affect camera visibility culling (`Camera.LayerMask` / `Renderer.SetLayerMask`).
- **Allowing `0` as "unlit" / "casts no shadows" in `NodeMasksDoc`**: rejected because all 3D WGSL shaders (`light_mask_matches` in `pkg/render3d/light.go` and peers) and `render3d.EffectiveLayer` map `0` to `scene3d.LayerDefault` (`1`), while `LightDoc.LightMask == 0` means `LayerAll`. Rejecting `0` in `nodeMasks` avoids a silent semantic mismatch without altering every 3D shader's uniform contract.

## Consequences

- **Benefits**: a single animated glTF model can carry per-node light and shadow linking across the rasterizer (static, skinned, instanced, and shadow passes) and `lightbake.RenderCamera` without splitting the model or losing its animation tracks. Existing scenes without `nodeMasks` have zero overhead and byte-identical YAML and rendering.
- **Editor**: `pkg/editor` treats `nodeMasks` as a version 4 feature, keeps a `nodeMasks`-only override (`isEmptyObjectOverride`), records `nodeMasks` edits of inherited objects in their override (an empty map clears them), and hashes `ObjectDoc.NodeMasks` into `lookKey3D` so the viewport rebuilds the model, since masks are applied at build time and nothing syncs them in place.
- **Costs**: `DrawItem`, `ResolvedDraw`, `Drawable`, and `lightbake.StaticMesh` each gain two `uint32` fields, and opaque batch instancing splits batches whose `EffectiveLightLayer()` differs.
