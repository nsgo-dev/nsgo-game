# Agent Note: glTF collider builders move to `physics3d/physics3dgltf`

Status: implemented

## Problem

`pkg/physics3d/gltf_colliders.go` was the only non-test file in `pkg/physics3d` that imported `pkg/gltf`. That one import took `go list -deps ./pkg/physics3d` to 135 packages, including `pkg/gltf`, its internal Draco and meshopt decoders, `internal/glb`, `pkg/lfs`, `image/png`, `image/jpeg`, `go.yaml.in/yaml/v3`, `github.com/hschendel/stl` and `github.com/udhos/gwob`. `pkg/world3d`, `pkg/vehicle3d` and `pkg/pathfind3d` read no models themselves, yet linked all of it through physics3d, against the ARCHITECTURE.md rule that an app that does not import a package links none of it (#4187).

## Decision

- `pkg/physics3d/physics3dgltf` (experimental) holds the glTF adapter, next to `physics3ddebug`. It uses only exported physics3d API and copies the trivial `abs32` and `clamp32` helpers.
- The names drop the redundant prefix: `NewTriMeshFromPrimitive`, `NewTriMeshFromMesh`, `NewTriMeshFromNode`, `ColliderOptions`, `Colliders` (with `AddToWorld` and `RemoveFromWorld`), `BuildColliders`, `BodyShapeOptions`, `BodyShape`, `BuildBodyShape`. The method `World.AddGLTFColliders(doc, opts)` becomes the function `AddColliders(w, doc, opts)`, since a method cannot be declared on `physics3d.World` from another package.
- Behavior is unchanged apart from the error prefix of an out-of-range scene index, now `physics3dgltf:`.
- `pkg/sceneformat` imports `physics3dgltf` for model colliders; the csg and gamecli tests call `physics3dgltf.BuildColliders`.
- `TestMergeBoxesGreedy3D`, which never used glTF, stays in `pkg/physics3d` as `box_merge_test.go`. `convex_test.go` keeps its test-only `pkg/gltf` import, which does not enter `go list -deps`.
- `internal/repocheck`'s `TestPhysics3DDoesNotDependOnGLTF` fails when `./pkg/physics3d`, `./pkg/world3d`, `./pkg/vehicle3d` or `./pkg/pathfind3d` depend on `pkg/gltf`, `hschendel/stl` or `udhos/gwob` again.

## Alternatives considered

- **Keep the old names as deprecated forwarders in physics3d**: a caller would not have to change, but any forwarder keeps the `pkg/gltf` import in physics3d, which is the whole problem. physics3d is experimental, so the move ships with a changelog entry instead of a deprecation cycle.
- **Hide the builders behind a build tag**: `go list -deps` and default builds would still link the loaders, and the API would vary with tags.
- **Keep the `GLTF` prefix in the subpackage**: callers would only change the import, but `physics3dgltf.BuildGLTFColliders` stutters; the issue asked for the shorter names.

## Consequences

- `go list -deps ./pkg/physics3d` drops from 135 to 79 packages, none of them a model, image or YAML decoder, and `pkg/world3d`, `pkg/vehicle3d` and `pkg/pathfind3d` no longer list `pkg/gltf`.
- Experimental callers of the glTF builders import `physics3dgltf` and rename their calls; scene files with model colliders load and simulate as before.
