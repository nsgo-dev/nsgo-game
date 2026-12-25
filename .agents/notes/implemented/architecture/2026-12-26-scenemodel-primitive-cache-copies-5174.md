# Agent Note: Instances copy a cached glTF primitive instead of sharing it

Status: implemented

## Problem

`scenemodel.Build` converted a glTF primitive, generated its MikkTSpace tangents and resolved its skin influences again for every instance of a model (#5174). Caching those results is safe for `Build`'s own code, which replaces slices rather than writing into them, but `Part.Mesh`, `Part.VertexColors` and `Part.Skin` are exported fields, and [Built.GeometryChanged](../feature/2026-12-17-scenemodel-geometry-changed-4048.md) invites callers to edit them after `Build`. With one slice behind every instance, tinting one character's `VertexColors` in place would tint every other instance the next time a Renderer uploads them.

## Decision

`builder` caches a primitive's mesh, `PartSkin` and `SkinInfluenceLoss` for the length of one `Build`. The part a result is computed for keeps it; every later part gets a copy (`ownPrimitiveMesh`, `cachedPrimitiveSkin`). The copy covers exactly the slices a part built from scratch owns: vertex colors, tangents, baked UVs, converted strip or fan indices, the custom attribute map, skin influences, and every attribute of a flat-shaded primitive. Slices that alias the `gltf.Document` stay aliased, as they are for a part built without the cache.

A new field that `primitiveMesh` or `withPrimitiveTangents` allocates must be added to `ownPrimitiveMesh`.

## Alternatives considered

1. **Share the cached slices**: the fewest bytes, since N instances hold one copy. Rejected because it turns an in-place edit that worked into one that silently changes other objects, and only callers can see which of their edits are affected.
2. **Copy when `GeometryChanged` is called**: keeps sharing for the parts nobody edits. Rejected because the caller has already written into the shared slice by then.

## Consequences

- The expensive work, tangent generation above all, runs once per primitive and variant, while each further instance costs a memory copy.
- A `Built` holds as much memory per instance as before the cache; only the temporary allocations of repeated conversions are gone.
- `TestGLTFPrimitiveCacheInstancesOwnTheirData` overwrites one instance's data and compares the others with a build of their own.
