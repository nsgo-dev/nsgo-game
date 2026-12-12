# Agent Note: Toon face shadow threshold map

Status: implemented

## Problem

`scenemodel`'s toon shader bands N·L, so a face takes its cel shadow from the head mesh's normals: as the light turns, the terminator breaks into islands around the nose, lips and cheeks, the most visible difference between a generated toon character and a hand-made one. Anime pipelines instead shade the face from an authored threshold map, one texel per point holding the light angle at which it falls into shadow (#3946; Kiln can bake one per character).

## Decision

`ToonShading.FaceShadow` (`ToonFaceShadow`: `Map`, `Forward`, `Right`, `Node`, `Smoothness`) and the material file's `toon.faceShadow` (`texture`, `forward`, `right`, `node`, `smoothness`) add the map. When a toon part has one, every light's diffuse band is `toonFaceLit` in `pkg/scenemodel/toon.go` instead of the banded N·L, still capped by the thresholded cast shadow:

- `a` is the light's angle around the head's up axis, from 0 at `Forward` to 1 straight behind: the light direction projected onto the plane `Forward` and `Right` span, so a pitched light shades as its yaw does, and a light along the up axis counts as frontal.
- The map is authored for a light on the head's `Right` side and read at the fragment's UV; a light on the other side reads it at `(1 - u, v)`. A texel is lit where its red value exceeds `a`, smoothstepped across `Smoothness` on each side. Lit takes the brightest band and unlit the darkest, so `ShadowColor` and `ShadowColorKeyOnly` apply unchanged; specular and rim keep using the normal.
- `sceneformat.Dependencies`, `assetcheck` and `refs` (moves and missing assets) track `toon.faceShadow.texture` as they track the other material maps.
- The axes default to a glTF character's (+Z forward, -X right) and are given in the space of the part's node or of `Node`: the first node of that name in the part's node's subtree, then each ancestor's, nearest first, so a skinned face can follow its head bone. The CPU makes `Right` perpendicular to `Forward` and falls back to the defaults when they are degenerate.

### Bindings and draw uniform

No pipeline, layout or binding is added. The toon shader samples only the base color and emissive textures of its material group, so `materialMaps` puts a toon part's face map in the occlusion slot (bindings 4-5), which no shader a toon part draws with reads; lightmapped toon parts build their own material from `OcclusionTexture` and are unaffected. The material resource key includes the slot, so materials that differ only in their face map get bind groups of their own. The shader samples the map twice at the top of `fs_main`, in uniform control flow, whether or not the part has a map.

The parameters ride in the `w` of normal_matrix's first three columns (`drawToonFaceOffsets`), which `TestDrawNormalMatrixFourthColumnIsUnread` already keeps unread, since every shader keeps only `.xyz` of normal_matrix times a direction: forward and right as 12-bit octahedral pairs in integer-valued floats below 2^24, and a flag bit with the smoothness as an 11-bit unorm. The CPU writes world-space axes each frame, from the face node's world matrix, and zeros for toon parts without a map, so they shade as before.

The new WGSL functions (`sm_toon_oct_decode`, `sm_toon_face`) are declared before their callers, as Metal requires (#3940).

## Alternatives considered

- A per-light SDF texture array or several angle maps: Genshin-style single maps with a mirrored read cover the yaw range with one texture, which Kiln can bake.
- A new toon-face pipeline with its own binding: doubles the toon pipeline variants Metal compiles one by one, for a texture slot toon parts already leave unused.
- Head axes from the part's model matrix only: a skinned face's model matrix is the skin root, not the head, so the face would not follow head turns; the named node covers that, and the material file can name it because exported rigs name their bones.
- Resolving `Node` at Build: material files are built before every model node exists for every build path; the renderer resolves it when it registers the part and again when the name changes.

## Consequences

- Toon materials without `faceShadow` render byte-identically; the existing toon goldens are unchanged, and a PBR material ignores the map.
- A toon part with a face map loses its occlusion texture, which toon shading never applied.
- The mirrored read assumes the face's UVs are symmetric about U = 0.5 after the material's UV transform.
- Testing: `TestToonFaceShadowFollowsTheMap` renders a sphere head with a nose bump and a map that reproduces a sphere's terminator for a light at every yaw in 10° steps on the software GPU, and checks that the face shows at most two regions, that every face pixel away from the edge is lit as `toonFaceLit` says, that the lit share shrinks as the light moves behind on either side, and that plain toon shading breaks the shadow around the nose at some yaw; the 60° view is the `toon_face_shadow` golden. `TestToonFaceShadowProjectsAPitchedLight`, `TestToonFaceLit`, `TestToonFaceParams` and `TestToonFaceNode` pin the projection, the reference, the packing and the node lookup, and `TestToonAndFeaturePipelinesCompileOnHardware` compiles the toon shader on Metal.
