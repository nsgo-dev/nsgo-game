# Agent Note: Fur grooming (comb, gravity, density and length masks, clumps) and a strand-only visibility range

Status: implemented

## Problem

Strand fur from [Static fur and hair strands scattered on scene meshes](./2026-12-06-scenemodel-static-fur-3271.md) grew every strand along the surface normal, bent only by `normalJitter` and `droop` toward the object's own -Y, and took its object's `visibilityRange`. A groomed pelt (a direction, a bald patch, short fur on the face and long fur on the back, tufts) could not be described, a rotated object drooped sideways, and a game could not stop drawing the strands at a distance while keeping the mesh, which Kiln's `kiln fur` worked around by drawing the base mesh twice (#4174). The `FurDoc` doc comment still said `Build` did not create strands.

## Decision

`sceneformat.FurDoc` (scene version 2 and newer) gains value-typed fields so it stays `comparable` for `mergePtr[FurDoc]` and `ptrEqual`, and every new field is omitted from encoded YAML when unset:

- `comb` (`FurComb`, a `[3]float32` with `IsZero` so yaml.v3's `omitempty` drops `[0, 0, 0]`, written in flow style) and `combSpace` (`object` default, or `tangent`). Only the part of the comb tangent to the surface leans a strand: the growth direction is `normalize(n + tangential(comb))`, so the vector's length is its strength (`[1, 0, 0]` is 45 degrees), matching Kiln's `-comb`. In `tangent` space x and y run along the triangle's UV tangent and bitangent, each made perpendicular to the root normal; a triangle with degenerate UVs keeps the normal. `normalJitter` now tilts around the combed direction.
- `gravity` in `[0, 1]`: the same `t^2` parabola as `droop`, toward the scene's -Y expressed in the fur node's local space by `furSceneDown`, which walks the node's ancestors and undoes each rotation (conjugate quaternion) and scale in float64 with every product explicitly rounded.
- `densityMap` and `lengthMap` (`FurMaskDoc{image, channel}`): an image channel `r|g|b|a` sampled bilinearly at the root's first UV with repeat, as stored with no color conversion, or `vertex.r|g|b|a` of `Part.VertexColors` / `Mesh.LinearColors` interpolated at the root. Density is rejection sampling: one extra `Float32` draw per strand, taken only when a density map is set, keeps it with the sampled probability, so `count` is what an all-white map keeps. Length multiplies the strand length; a strand whose value is 0 is dropped.
- `clump` (`FurClumpDoc{count, strength}`): the first `count` emitted strands are guides, found for every other strand by a k-d tree over guide roots with ties broken toward the lower index; point `k` moves toward the guide's point `k` by `strength * t`.
- `visibilityRange` (`VisibilityRangeDoc` by value, version 4 like the object's field): non-zero replaces the object's range for the strands only in `Fur.VisibilityRange`, which `Renderer` already evaluates per fur. `{fade: disabled}` alone is the explicit "always draw" value.

`validateFur` takes the scene version (threaded through `validateScene3DAttachments`) so overrides and objects both refuse `fur.visibilityRange` before version 4; the object-level range checks move into the shared `validateVisibilityRange`. `LightmapSceneHash` hashes each grooming field only when set, leaving every existing digest unchanged, and skips the fur's visibility range, which bakes ignore. The JSON schemas pick the fields up through `tools/gameschema`; its name-based version 4 filter already drops `FurDoc.VisibilityRange` from `scene.v2.json` and `scene.v3.json`. `sceneformat.Dependencies` lists the mask images as `image` dependencies, because `pkg/assets` preloads only listed images and its scene resolvers refuse any other image path.

In `scenemodel`, `buildObjectFurs` (now in `fur.go`) resolves the masks once per object through the `ImageResolver` and returns errors located at `fur.densityMap.image`, `fur.lengthMap.image`, or the field that needs UVs or vertex colors a mesh part lacks. Array copies share one `StrandSet` unless `gravity` is set, since each copy may face another way.

## Determinism

Ungroomed fur keeps its exact random draw sequence and float operations, so the cross-architecture hashes in `TestBuildFurDeterministicHash` and the golden renders are unchanged. Every new computation is FMA-free: float32 products are wrapped in conversions, float64 bilinear and distance arithmetic rounds each product, and the k-d tree's answer does not depend on traversal order.

## Alternatives considered

- **Pointer fields (`*[3]float32`, `*VisibilityRangeDoc`, `*FurMaskDoc`)** would give presence detection, as `ObjectDoc.VisibilityRange` has, but `ptrEqual[FurDoc]` compares the struct with `==`, so two identical files parsed separately would compare unequal and every three-way merge touching fur would report a false conflict unless a dedicated deep merge were written. Value types keep the existing merge, clone and equality code correct; the cost is that an all-zero visibility range means "inherit", so the explicit "no range" is spelled `{fade: disabled}`.
- **A separate `combStrength` field** would make the lean amount explicit, but Kiln already maps its groom with the comb vector's length as strength, and an extra field adds a default to explain without adding any expressible groom.
- **`comb: tangent` as a string alternative to the vector**, as the issue sketched, needs a custom YAML unmarshaler and a `oneOf` schema, which `sceneformat` and `tools/gameschema` have no precedent for; `combSpace: tangent` keeps one vector field and also allows combing along V or any angle in UV space.
- **Weighting the area CDF by density** would keep exactly `count` strands, but a texture varies inside a triangle, so it would still need per-root rejection, and it would change the draws of fur without masks.
- **A uniform grid for clump lookups** is simpler than a k-d tree, but density masks can leave large empty regions where grid searches expand over many empty cells; the tree's cost does not depend on how the guides are spread.

## Consequences

- Grooms from Kiln's `kiln fur` map onto `FurDoc` without the two-object LOD workaround, and the strands can stop at a distance while the mesh draws.
- `FurDoc` is merged whole by `mergePtr`, so a groom changed on both sides of a merge is one conflict on `fur`, as before.
- Image masks are decoded to one `uint16` per texel at build time; a 4096x4096 mask holds 32 MB while the object builds.
- `gravity` is fixed at build time: moving or rotating the node later moves the strands rigidly, as for every other static fur input.
- Dynamics, guide curves and anisotropic hair shading remain out of scope.
