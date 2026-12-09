# Agent Note: scan a scene-shaped prefab file as a scene

Status: implemented

## Problem

A `*.prefab.yaml` file may be shaped like a scene (`version`, `inherits`, `environment`, `overrides`, `layers`, ...), and an object's `scene: prefabs/room.prefab.yaml` instances it: `sceneformat.Resolve` loads any path its `SceneResolver` reads as a `SceneDoc`. `pkg/tooling/refs` classifies every `*.prefab.yaml` as `KindPrefab` before it considers that a reference names the file as a scene, and `prefabRefs` reads only `inherits`, top-level object fields and `layers` (nsgo-dev/nsgo-game#3729). The prefab's `overrides` (material, model, reflectionProbe.cubemap, lightProbeGrid.data, ...), `environment.sky.hdr`, `environment.adjustments.lut`, `navMesh`, `lightmaps`, `tilemaps`, `layerOverrides` and `parameters` were not references, and `pkg/tooling/assetcheck` only checked files named `*.scene.yaml` as scenes, so `game check` reported nothing for a missing file there and `game mv` left it broken.

## Decision

- `sceneShaped` in `pkg/tooling/refs/scan.go` calls a prefab document scene-shaped when its `layers` is a sequence (an object's `layers` is a bit mask) or it sets one of `sceneOnlyFields`, the top-level `SceneDoc` fields an `ObjectDoc` does not have.
- A scene-shaped prefab keeps `KindPrefab`, so the editor's usage groups and uid handling do not change, sets the new `File.SceneShaped`, and is scanned with `sceneRefs`; an object-shaped one is scanned with `prefabRefs` as before.
- `assetcheck.Check` adds every `KindPrefab` file with `SceneShaped` to the files it checks with `checkScene`, so it parses and validates as a scene and its references are checked at their lines.
- `docs/en/cli.md` and `docs/zh/cli.md` list such prefab files in the Scenes row of `game check`.

## Alternatives considered

- **Read a prefab as a scene only when a `scene:` reference names it**: matches how other YAML named as a scene is read, but prefab files are read by name in the first pass, so this needs a second read and misses a scene-shaped prefab no scene instances yet, which `game check` should still validate.
- **Give scene-shaped prefabs `KindScene`**: no new field, but the editor groups usages and variants by `KindPrefab`, so it would change what the editor shows.

## Consequences

- **Benefits**: a scene-shaped prefab's references are checked, moved and indexed like a scene's, and an invalid one fails `game check` instead of Resolve.
- **Costs and known limits**: a prefab document that mixes top-level object fields with a scene-only field is scanned only as a scene; no loader reads that mix (`sceneformat.Parse` refuses object fields at the top level). The `game check` scene count now includes scene-shaped prefab files.

## Verification

`TestScenePrefabRefs` (`pkg/tooling/refs/prefab_scene_test.go`) checks `SceneShaped` for a scene-shaped and an object-shaped prefab (whose `layers: 3` is a mask), the field and line of each reference in the scene-shaped one, a missing-file problem at each line, and that moving the probe cubemap and the sky rewrites the prefab. `TestScenePrefabChecked` (`pkg/tooling/assetcheck/prefab_scene_test.go`) runs `assetcheck.Check` on a level instancing the prefab and requires problems at the missing sky, cubemap and material lines, none for an object-shaped prefab, and an invalid sky kind in the prefab reported. Both fail with `sceneShaped` forced to false.
