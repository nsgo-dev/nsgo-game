# Agent Note: Resolve 3D particle mesh shapes when a definition loads

Status: implemented

## Problem

A 3D emitter definition can declare `shape: {kind: mesh, meshPath: ...}`, but loading it built `MeshShape3D(meshPath, nil)` and nothing ever resolved the path (#4135). With no `MeshSurface3D`, sampling a spawn position fails on every particle, so an emitter loaded from a file emitted nothing useful, with no error at load and no warning at run time. A shape built in code with `MeshShape3D(path, surf)` saved fine and came back dead, and a `MeshSurface(surf)` shape saved as `kind: mesh` with no path at all.

## Decision

A mesh shape's surface is loaded when its definition loads, through a resolver the caller passes, and a shape that cannot get a surface fails the load instead of loading dead. This extends [3D particle features](../feature/2026-12-02-particles3d-features.md), which introduced `MeshSurface3D` and `MeshShape3D`.

- `pkg/particles`: `Config3DOptions.ResolveMeshSurface func(path string) (*MeshSurface3D, error)` is taken by `UnmarshalConfig3DYAMLWith`, `UnmarshalConfig3DJSONWith`, `LoadConfig3DFileWith` and `LoadConfig3DFSWith`. After parsing, `resolveMeshShapes3D` walks the top-level shape and every sub-emitter config and gives each mesh shape that has a `meshPath` and no surface the resolved surface, keeping the shape's `emitFrom`, `offset`, `rotation` and `scale`. A nil resolver, a resolver error, or a surface with no triangles returns a `*loaderr.Error` at that shape's `meshPath` field (for example `subEmitters[0].config.shape.meshPath`) whose message quotes the path. The existing entry points (`UnmarshalConfig3DYAML`, `UnmarshalConfig3DJSON`, `LoadConfig3DFile`, `LoadConfig3DFS`) call the `With` forms with no resolver, so they refuse mesh shapes.
- The format itself: `kind: mesh` without `meshPath` is refused at load, and `MarshalConfig3DYAML` / `MarshalConfig3DJSON` (and effect marshalling, which goes through the same `config3DToDoc`) refuse a mesh shape without a path, so a saved file always names the mesh it emits from.
- Effects: `UnmarshalEffectYAML` keeps parsing an inline 3D config's mesh shape as path only, and `NewEffectPlayer` resolves it on the player's clone through the new `EffectFiles.MeshSurface3D`, failing with the same field-located error when it cannot. File-backed 3D emitters already load through `EffectFiles.Particle3D`, which the caller supplies.
- `pkg/gltf`: `Document.DrawableTriangles` returns the default scene's drawable nodes as one world-space indexed triangle list (strips and fans expanded, winding reversed under mirrored transforms so face normals stay outward). Every loader below turns a model into a surface with `particles.NewMeshSurface3D(doc.DrawableTriangles())`.
- Default resolvers in the loaders that read project files: `scenemodel.Assets.Particles3D` (through the exported `Assets.ParticleMeshSurface`, which reads the model with `Assets.Model`), `sceneformat.Build` for 3D files and inline effect configs (through `ModelResolver` or `FileResolver`, cached per build), `cutscene.TimelinePlayer`'s `FS` fallback, `game assets pipelines` (through the same `Assets` it hands to `DerivePipelineManifest`), and `pkg/tooling/assetcheck` for scene, effect and cutscene references, which resolves `meshPath` against the definition's project root so `game check` reports a missing or unloadable model at the reference.

## Path semantics

`meshPath` is project-relative, as `schema3d.go` documents it, not relative to the definition file. Every default resolver reads it from the project root its loader already uses (`Assets`' file system, the scene resolver, `TimelineTarget.FS`, assetcheck's `projectRoot`).

## Alternatives considered

- **Resolve inside `pkg/particles` with a built-in glTF reader**: `LoadConfig3DFS` could read `meshPath` from the same `fs.FS` with no option. Rejected because `pkg/particles` would then import `pkg/gltf` (with its Draco and meshopt decoders) and link it into every 2D-only game, against the independent-packages rule in `ARCHITECTURE.md`.
- **Keep the plain loaders lenient and only add the `With` forms**: no existing caller changes behavior. Rejected because the plain loaders are what silently produced dead emitters; the issue's acceptance requires an error naming the path when there is no resolver.
- **Resolve effect inline configs in `UnmarshalEffectYAML` (an `UnmarshalEffectYAMLWith`)**: symmetric with configs. Rejected because effect parsers such as `cuefx` and asset checks only read 2D emitters or validate structure and have no model loader; failing them on a 3D mesh they never play would be a regression. `NewEffectPlayer` is where an effect's emitters are built, so the surface is resolved there.
- **Put the glTF-to-surface helper in `pkg/render3d` next to `EmitFromMesh`**: `render3d` already bridges glTF and particles. Rejected because `sceneformat` and `assetcheck` would have to import `render3d` for it; a `gltf.Document` method needs no new imports in any caller.

## Consequences

- **Benefits**: a mesh emitter loaded from a file, a scene, an effect or a cutscene emits from the model's surface; a missing model, a model without triangles, or a missing resolver is reported at load (and by `game check`) with the path and the line of `meshPath`; save/load of a `MeshShape3D(path, surf)` emitter round-trips.
- **Costs**: code that loads mesh-shape definitions with the plain loaders now gets an error and must pass a resolver; saving a path-less mesh shape now fails. `sceneformat.Build`'s internal `buildObject` takes one more loader argument.
- **Verification**: `pkg/particles/mesh_shape_load_test.go` (resolution, shape transform kept, sub-emitters, error fields and lines, save/load round trip, effect inline configs), `pkg/gltf/drawable_triangles_test.go`, `pkg/scenemodel/particles3d_mesh_test.go`, `pkg/sceneformat/particles_mesh_test.go`, `TestControlParticles3DMeshShapeLoadsModelFromFS` in `pkg/cutscene`, `TestCheckParticles3DMeshShapeModel` in `pkg/tooling/assetcheck`, and `TestAssetsPipelinesLoadsParticleMeshShapeModel` in `internal/gamecli`. Editor thumbnails and live previews still use the plain loader, so a mesh-shape definition shows no preview there instead of an empty emitter.
