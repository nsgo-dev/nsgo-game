# Agent Note: Normal map tangents come from the untransformed UV set

Status: implemented

## Problem

A normal map whose UVs are turned by `KHR_texture_transform` was lit from another direction on the surface-map pipeline than on the standard one. The surface-map shaders turned vertex tangents back by the normal slot's matrix, or derived tangents from the transformed UVs, while the standard shaders and the path tracer use the mesh's tangents as they are and only mirror them for a negative scale (#5171).

## Decision

- **Tangents belong to the UV set, not to the transform.** glTF computes missing tangents from the texture coordinates of the normal texture, and an authored `TANGENT` cannot know the transform. Both surface-map shaders (`scenemodel` and `render3d.SurfaceMapRenderer`) now use vertex tangents unturned and take derivatives of the raw set, as Blender's Normal Map node takes them from the UV map it names.
- **A negative scale still mirrors.** The standard shaders reverse the tangent for a negative U scale and the bitangent for a negative V scale. `TextureUV.EncodeRows` stores the two signs in the fourth value of its second row, which was 0, because a matrix alone does not tell two negative scales from a half turn.
- **Tangents on the second set.** `scenemodel` generates tangents for the set the normal map reads ([path tracer UVs](2026-12-25-lightbake-texture-uv-sets-5169.md)), so its shader now uses them there too. `render3d.SurfaceMapRenderer` cannot know which set a caller's tangent buffer is for and keeps to derivatives on set 1.

## Alternatives considered

- **Turn the tangents on the standard pipelines and in the path tracer instead**: both paths would agree as well, and a relief that is turned with its map would keep its bumps upright. It departs from glTF's text and Blender, and changes far more existing renders.

## Consequences

- Renders of parts on the surface-map pipeline with a turned normal map change.
- Detail normals without a normal map still take their tangents from the detail UVs after their transform.
- Testing: `surface_maps_tangents_test.go` lights a normal map of one color under several transforms, with and without a tangent buffer, and `normal_tangents_paths_test.go` compares the two pipelines on both UV sets.
