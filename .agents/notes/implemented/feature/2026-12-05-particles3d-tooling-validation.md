# Agent Note: Validate and rewrite scene particles3d resources

Status: implemented

## Problem

Scene files could name a `particles3d.file`, but asset checking only validated 2D particle resources and reference scanning ignored the 3D path. A malformed resource therefore passed `game check`, and moving the resource left scene and prefab paths stale.

## Decision

`pkg/tooling/assetcheck` parses every scene object's `particles3d.file` with `particles.UnmarshalConfig3DYAML` after resolving it through the existing project-relative file checks. Parse failures are reported against the scene field so the author can fix the reference. `pkg/tooling/refs` records the same field as `FieldParticles3D` in scenes, overrides, prefabs, and nested objects, allowing `game mv` to rewrite it in place.

## Alternatives considered

- **Validate only by filename and defer parsing to `scenemodel.Build`** — This keeps checks fast, but malformed resources would still be accepted by `game check`. Rejected because asset checking must catch broken scene dependencies before runtime.
- **Reuse `FieldParticles` for both particle formats** — This avoids a new field constant, but makes diagnostics and reference consumers unable to distinguish 2D and 3D resources. Rejected in favor of an explicit field name.

## Consequences

The tooling now catches invalid 3D emitter YAML and preserves scene, prefab, override, and nested-object references during file moves. Runtime construction and rendering remain outside this slice and can consume the validated resource later.

## Verification

- `go test ./pkg/tooling/assetcheck ./pkg/tooling/refs`
- Added tests for valid and invalid scene references, including field-line diagnostics and `PlanMove` rewriting.
