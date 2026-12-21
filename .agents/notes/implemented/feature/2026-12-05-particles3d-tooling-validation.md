# Agent Note: Validate and rewrite scene particles3d resources

Status: implemented

## Problem

Scene files could name a `particles3d.file`, but asset checking only validated 2D particle resources and reference scanning ignored the 3D path. A malformed resource therefore passed `game check`, and moving the resource left scene and prefab paths stale.

## Decision

`pkg/tooling/assetcheck` parses every scene object's `particles3d.file`, nested children included, with `particles.UnmarshalConfig3DYAMLWith` after resolving it through the existing project-relative file checks; a mesh shape's `meshPath` must name a model under the project root that loads and holds triangles ([mesh path resolution](../bug-fix/2026-12-21-particles3d-mesh-path-resolution-4135.md)). Parse failures are reported against the scene field so the author can fix the reference. `pkg/tooling/refs` records the same field as `FieldParticles3D` in scenes, scene-level and object-level overrides, prefabs, and nested objects, allowing `game mv` to rewrite it in place.

The editor's move follow-up in `pkg/editor/refs.go` (`moveScenePaths` and `moveOverrides`) moves `ObjectDoc.Particles3D.File` and `ObjectOverride.Particles3D.File` too. Once refs rewrites a field on disk, the editor must apply the same rewrite to open scene tabs and their saved snapshots, otherwise the tab keeps the old path, still counts as clean, and its next save writes the stale path back. Every field refs learns to rewrite needs the matching case there.

## Alternatives considered

- **Validate only by filename and defer parsing to `scenemodel.Build`** — This keeps checks fast, but malformed resources would still be accepted by `game check`. Rejected because asset checking must catch broken scene dependencies before runtime.
- **Reuse `FieldParticles` for both particle formats** — This avoids a new field constant, but makes diagnostics and reference consumers unable to distinguish 2D and 3D resources. Rejected in favor of an explicit field name.
- **Leave the editor to reload open scenes from disk after a move** — This would pick up every field refs rewrites without per-field code, but it discards unsaved edits and undo history in open tabs. Rejected; the editor keeps mirroring refs field by field, as it does for 2D particles.

## Consequences

The tooling now catches invalid 3D emitter YAML and preserves scene, prefab, override, and nested-object references during file moves, from the command line and from the editor. Runtime construction (#3320) consumes the validated resource separately; the docs keep the tooling paragraph apart from the runtime paragraph so the two slices do not edit the same text.

## Verification

- `go tool nsgo test ./pkg/tooling/assetcheck/... ./pkg/tooling/refs/... ./pkg/editor/...`
- `TestParticles3DRefsInPrefabsOverridesAndChildren` checks the ref line and the `PlanMove` rewrite for a prefab, a scene override, an object override and a nested child; `TestCheckReportsMissingNestedParticles3DAtReference` checks a nested child's diagnostic line; `TestMoveFileRewritesParticles3D` checks that an open scene's object and override follow an editor move and that saving it keeps the new path.
