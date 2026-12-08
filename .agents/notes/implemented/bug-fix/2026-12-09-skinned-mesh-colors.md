# Agent Note: Skinned mesh operations keep vertex colors, UV2s and tangents

Status: implemented

## Problem

`render3d.SubdivideSkinned` (`pkg/render3d/subdivide.go`) built its Loop surface from a `Mesh` holding only positions, normals, UVs and indices, and `loopSurface.skinnedMesh` copied back only those, so a subdivided skinned mesh lost its `Colors`, `UV2s` and `Tangents` while `Mesh.Subdivide` kept them for the same geometry. `render3d.SkinnedMesh` (`pkg/render3d/skin.go`) had no `LinearColors`, so glTF `COLOR_0`, which `scenemodel` keeps as `Mesh.LinearColors`, could not reach `SimplifySkinnedMesh` or `SubdivideSkinned` at all: `SkinnedMeshFromGLTF` and `scenemodel.Skin.PartSkinnedMesh` dropped it.

## Decision

- `SkinnedMesh` gains `LinearColors []math3d.Vec4`, validated like `Mesh.LinearColors` (empty or one finite entry per position) and ignored on upload, as `Colors` is. `SkinnedMeshFromGLTF` fills it from `COLOR_0` and `PartSkinnedMesh` from the part's `Mesh.LinearColors`.
- `SubdivideSkinned` hands `UV2s`, `Colors` and `LinearColors` to the same `loopSurface` that `Mesh.Subdivide` uses, so they interpolate linearly per triangle corner and keep their seams, and `skinnedMesh` returns them. When the input has tangents and UVs, the result's tangents are regenerated with `Mesh.GenerateTangents` on the subdivided positions, normals, UVs and indices, which is what `Mesh.Subdivide` does; so every attribute of the result equals `Mesh.Subdivide`'s for the same mesh.
- `SimplifySkinnedMesh` passes `LinearColors` to `simplifyCore`, which already interpolates them in float64 for `SimplifyMesh`, and returns them.

## Alternatives considered

- Interpolate the input tangents through the subdivision and re-orthogonalise them against the new normals: this keeps authored tangents closer, but `Mesh.Subdivide` regenerates them, and a skinned and an unskinned copy of one mesh would then shade differently after subdivision.
- Loop-weight the colors on the welded vertices like the skin weights: this smooths colors across seams, which is wrong for color and UV seams, and `Mesh.Subdivide` interpolates per corner.

## Consequences

- A skinned glTF part with `COLOR_0` keeps its colors through `SimplifySkinnedMesh` and `SubdivideSkinned`. Code that compared a `SkinnedMeshFromGLTF` result field by field sees the new `LinearColors`.
- As in `Mesh.Subdivide`, tangents of a mesh without UVs are not carried by `SubdivideSkinned`, because there is nothing to regenerate them from; `SimplifySkinnedMesh` interpolates them in that case.
- Testing: `TestSubdivideSkinnedCarriesColorsUV2sAndTangentsLikeSubdivide` subdivides a split box with per-face colors, sub-8-bit and HDR linear colors, UV2s and tangents at levels 1 to 3 and requires every attribute to equal `Mesh.Subdivide`'s; `TestSubdivideSkinnedLinearColorsWithoutUVs` checks a mesh whose only attribute is `LinearColors`; `TestSimplifySkinnedMeshCarriesLinearColors` requires `SimplifySkinnedMesh` to match `SimplifyMesh`'s linear colors under uniform skinning. All three fail before this change. `TestSkinnedMeshFromGLTFValidation` and `TestSkinnedMeshValidateAndErrors` cover `COLOR_0` and invalid linear colors.
- Related: [skinned Loop subdivision](../feature/2026-12-07-subdivide-skinned-3602.md).
