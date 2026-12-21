# Agent Note: Skinned normal-mapped parts skin their tangents

Status: implemented

## Problem

`Renderer.poseSkinnedPart` (`pkg/scenemodel/renderer_skin.go`) skinned a part's positions and normals with `skinMesh` and rewrote the interleaved vertex buffers (`sm.gpu`, `sm.colored`, `sm.outlineGPU`), whose `render3d.MeshVertexLayout` has no tangent. A normal-mapped part draws its tangents from a separate per-vertex buffer, `sharedMesh.tangents` at vertex slot 1 (`normalMapTangentLayoutAt`), which `acquireMesh` uploads once from the bind-pose mesh. Nothing rewrote that buffer for a skinned part, so once a joint moved the normal map was lit with the bind pose's tangent frame while the normal followed the pose: the perturbation pointed the wrong way and the lighting from the map was wrong.

## Decision

- `skinTangents` (`pkg/scenemodel/skin.go`) skins a mesh's tangents next to `skinMesh`: each tangent's xyz goes through the vertex's blended joint matrix, the weighted sum of the joints' linear parts that `render3d.SkinVertex` moves the normal with, is made orthogonal to the skinned normal and normalized. W keeps its handedness and is negated where that blended matrix has a negative determinant, because a mirroring map flips `cross(N, T)` against the transformed bitangent. This is the same rule the shader applies with `det_sign` for a mirrored model matrix and `envelope_skin.go` applies when it bakes a mirrored part, but per vertex, because the joint matrices of a node-space skin never reach the shader's model matrix. An exact identity pose copies the rest tangents, as `skinMesh` does.
- `partSkinState` keeps the skinned tangents (`tan`) and tracks `tangentsWritten`/`tangentsDirty` the way it tracks the colored and outline buffers. When the pose changes, or a different tangent buffer appears, `poseSkinnedPart` encodes them with `appendTangentData` (the 16-byte vec4 layout `encodeTangents` uploads) into the shared `verts` scratch and writes `sm.tangents`. The interleaved buffers keep their layout, since tangents never live in them.
- Morph targets carry no tangent deltas (`render3d.MorphTarget` holds positions and normals only). For a skinned part with morph targets and a normal map, `poseSkinnedPart` regenerates the tangents of the CPU-blended shape with `withNormalMapTangents` before skinning, as `updateMorphAuxBuffers` does for an unskinned morphed part, and keeps the rest tangents if generation fails.

## Alternatives considered

- Interleave tangents into the skinned part's vertex buffer: this would let one write cover every attribute, but every lit, colored, feature and shadow pipeline reads `MeshVertexLayout` or `ColoredVertexLayout` at slot 0 with tangents at slot 1, so a skinned-only layout would double the pipeline matrix for one part kind.
- Flip W once per part from the first joint's determinant, the way `partSkinState.mirrored` decides winding for a `WorldSpace` skin: this is cheaper, but it is wrong for a vertex weighted to a different joint, and the per-vertex blended determinant costs only a few multiplies on a path that already runs only when the joints move.
- Regenerate tangents from the skinned geometry with `GenerateTangents` every pose: this needs no blending, but it allocates and walks triangles on every pose change, throws away authored glTF `TANGENT` data, and gives a different frame from skinning the rest frame.

## Consequences

- A posed, normal-mapped skinned part shades like the same geometry posed rigidly. Posing costs one extra pass over the tangents and one 16-byte-per-vertex buffer write, only for parts whose material samples a normal or height map (`needsTangents`, so tangents a glTF part keeps without one are not skinned, #4101) and only on frames whose joints or morph weights changed. Output stays deterministic: the blend is a fixed sequence of float32 operations.
- A node-space (glTF) skin whose joint mirrors still draws with reversed winding, because `partMirrored` consults `partSkinState.mirrored` only for `WorldSpace` skins, so a double-sided material shades it as a back face. The tangent handedness is correct for the vertex data; the winding is a separate issue.
- Testing: `TestSkinTangentsFollowTheJoints` checks a quarter turn, a mirror and the identity pose directly. `TestSkinnedNormalMapFollowsTheJoint` renders a normal-mapped quad posed by its joint (a quarter turn about its facing axis and a tilt about an oblique axis) and requires it to match the same quad posed rigidly; with the bind-pose tangents, 784 and 675 pixels differed by more than 3.
- Related: [CPU skinning in scenemodel](../feature/2026-12-05-scenemodel-skinning-3192.md), [skinned vertex colors](../feature/2026-12-07-scenemodel-skinned-vertex-colors-3600.md).
