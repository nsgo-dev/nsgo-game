# Agent Note: Sprite atlas polygon meshes and rotated frames

Status: implemented

## Problem

`sprite.LoadAtlas` refused any TexturePacker frame with `rotated: true` and ignored the `vertices`, `verticesUV` and `triangles` that TexturePacker's Polygon algorithm writes (#4122). A polygon-packed sheet overlaps frame rectangles, so drawing the rectangle showed slivers of neighbouring frames, and a game had to export rectangle-only, unrotated atlases that waste 20–40% of the page on irregular sprites.

## Decision

- **Frame model**: `Frame.Rotated` marks a frame stored a quarter turn clockwise; `W` and `H` stay the upright picture's size, as TexturePacker's `frame.w` and `frame.h` are, and `Frame.Rect()` returns the stored part, `H` wide and `W` high. `Frame.Mesh` (`*FrameMesh`) holds `Vertices` in untrimmed frame points, `UV` in atlas image points and `Triangles` as index triples. A rotated mesh needs no extra handling: TexturePacker's `verticesUV` already point into the turned part. Copies of a frame share the mesh, which is read-only.
- **Loader**: `LoadAtlas` divides mesh vertices and UVs by `meta.scale` like every other pixel value, and refuses a partial mesh (fewer than 3 vertices, a `verticesUV` count that differs from `vertices`, no triangles, a non-pair vertex or an index outside the vertices) with a `loaderr` field path.
- **Rectangles**: a rotated frame draws its stored part through the sprite transform composed with `Frame.unrotate`, which takes the part's top right to the picture's top left. It still joins `DrawAtlas` runs, since a quarter turn keeps an even-scale rotation an even-scale rotation. `NineSlice` and `TilingSprite` draw each rotated patch or tile through the same mapping (`drawNineSliceImage` with the frame). `Frame.SubRect` keeps `Rotated` and points `X`, `Y` at the sub-rectangle's turned part, and clips a `Mesh` to the sub-rectangle with Sutherland–Hodgman, interpolating UVs.
- **Meshes**: a sprite with a mesh frame draws with `DrawVertices`, its vertices transformed on the CPU and its tint in the vertex color. Consecutive mesh sprites with the default blend, no mask, no active effect or filter and the same effective `ShaderPaint` (`Batch.Shader`, `Sprite.Shader` or a GPU `ColorMatrix`) share one `DrawVertices`, whatever their mirror, scale or tint; a shader change splits the run and counts as `shaderChange`. Opacity splits runs exactly as `DrawAtlas` runs do: a faded run draws at drawing alpha 1 with each sprite's `Alpha` in its vertex colors. `DrawCounter` counts these runs in `MeshCalls` and `MeshSprites`; a run of one counts as a lone single draw.
- **Effects**: `Effect.Apply` and per-sprite effects read the picture upright. For a rotated or mesh frame, `uprightPixels` copies it into a per-slot buffer, turning a rotated part back and keeping only pixel centres that a mesh triangle covers, so outlines and dissolves see the same pixels as the unrotated, unmeshed picture and never see neighbours. The cache key adds the rotation, the mesh pointer and the mesh's offset. The GPU effect shader reads the frame's stored rectangle, so rotated and mesh frames always take the CPU path (or, on a URI-only atlas, the flash-as-tint fallback), and `EffectShader` returns an error for them.
- **Skeletal meshes**: `skeletal` maps attachment UVs into a rotated frame's turned part. A skeletal mesh on a polygon-packed frame still samples its own attachment triangles, not the frame's mesh.

## Alternatives considered

- **Draw rotated frames through `DrawVertices` as a two-triangle mesh**: one code path for both features, but every rotated rectangle would leave the `DrawAtlas` runs that rectangle atlases batch into, and NSGo's `DrawAtlas` already takes a full affine per sprite.
- **Draw each mesh sprite on its own**: simpler, but a polygon-packed atlas makes every sprite a mesh, so a batch of a thousand foliage sprites would become a thousand submissions instead of one.
- **Rotate or unmesh the atlas at load time into a new image**: every draw path would stay rectangle-only, but it needs CPU-readable pixels (URI-only atlases have none), doubles the page's memory and undoes the area polygon packing saves.
- **Apply effects to the stored rectangle and clip the result to the mesh**: no extra copy, but outlines would trace neighbours' slivers and stop at the mesh's hull, and a rotated frame's dissolve and custom hooks would see a turned picture.

## Consequences

- **Benefits**: TexturePacker's default rotation and Polygon algorithm work unchanged; rectangle atlases record the same operations as before, since only rotated or mesh frames take the new paths.
- **Costs and known limits**: a mesh sprite costs a CPU transform per vertex each frame. Packages outside `sprite` and `skeletal` that draw a frame's `X`, `Y`, `W`, `H` directly with `DrawImageFrom` (tilemap tiles, rich-text icons, editor previews) draw a rotated frame's stored part turned and a mesh frame's whole rectangle. `NineSlice` and `TilingSprite` use a mesh frame's whole rectangle. On a URI-only atlas a rotated or mesh sprite's effect degrades to the flash-as-tint fallback instead of the GPU shader. An effect's upright copy of a mesh frame samples the nearest texel, so a mesh whose UVs scale the picture renders effects slightly differently from the GPU's sampling.

## Verification

- `go tool nsgo test ./pkg/sprite` runs `TestLoadAtlasReadsRotatedFramesAndPolygonMeshes`, the mesh cases of `TestLoadAtlasRefusesWhatItCannotDraw`, `TestARotatedFrameDrawsAsTheSamePicturePackedUpright` (rectangle and mesh frames, packed upright and rotated, drawn moved, scaled, turned, mirrored, faded, tinted, unevenly scaled, blended and with an outline effect, render identical pixels with `gametest.RenderOps` and none of the sheet around the frame), `TestARotatedFrameAppliesEffectsToItsUprightPicture`, `TestARotatedOrMeshFrameDrawsItsEffectFromUprightPixels` (no shader op), `TestARotatedNineSliceDrawsAsTheSameFramePackedUpright` (stretch modes and tint too), `TestARotatedFrameTilesAsTheSameFramePackedUpright`, `TestASubRectOfARotatedOrMeshFrameDrawsAsTheSamePartPackedUpright`, `TestEffectShaderRefusesARotatedOrMeshFrame`, `TestAPolygonPackedFrameDrawsNoneOfItsNeighbours` (two triangles sharing one rectangle; the rectangle draw shows the neighbour, the mesh draw never does, plain, scaled, blended or with an effect) and `TestMeshSpritesBatchIntoOneDrawVertices`. The existing `sameOps` and pixel tests pin rectangle atlases' operations.
- `go tool nsgo test ./pkg/skeletal` runs `TestMeshUVsOfARotatedFrameSampleTheSamePicturePixels`.
