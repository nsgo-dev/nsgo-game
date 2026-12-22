# Agent Note: Voxel worlds name their materials and carry block colors

Status: implemented

## Problem

A `*.voxel.yaml` world said which blocks exist and how they behave, but not what they look like (#4155). `BlockDoc.MaterialID` only grouped faces into `SubMesh` ranges, nothing linked it to a material file, `ChunkMesh.Colors` carried only light and ambient occlusion, and `Emissive` was a level without a color. Every game kept its own side table from material ID to material, and tools that author voxel color (MagicaVoxel, Goxel, Kiln's `kiln voxelize`, which writes `<world>.materials/<id>.material.yaml`) lost a block's own color whenever several colors shared one material to keep draw calls down.

## Decision

- `WorldDoc.Materials` is an optional list of `{id, path}`: `path` names a `*.material.yaml` resource file relative to the world file's directory, as Tiled and LDtk write their paths and as Kiln lays out its output. `Validate` refuses duplicate IDs, backslashes, absolute paths, URIs and paths that are not material files, and, once a world lists materials, a palette block whose `materialId` is not among them. `WorldConfig.Materials` / `World.Materials` carry the list through `FromDoc` and `ToDoc`, so a load and save round-trip keeps it byte for byte.
- `voxel.LoadFS(fsys, name)` loads a world and refuses one whose material files do not exist, with a `*loaderr.Error` at the `materials[i].path` line; `voxel.ResolveMaterialPath` turns a written path into a path in the file system. pkg/voxel never parses the material files: it is a CPU geometry package (`cpuGeometryPackages` in `internal/repocheck`), and `pkg/resource` links `nsgo/gpu` and `nsgo/audio`. The game loads each resolved path with `resource.Library.Material` (or `scenemodel.Assets.Material`) and draws each `SubMesh` with the material of its `MaterialID`.
- `BlockDoc.Color` / `BlockDef.Color` is an optional opaque CSS color in sRGB, parsed with `core.ParseColor` and stored as written so the file round-trips. The registry keeps it in linear RGB, and meshing multiplies it into every vertex of the block's faces: into the light and AO color with `Lighting`, into the AO grey with only `AmbientOcclusion`, or alone. The same holds for non-cube shapes (`meshNonCubeBlocks` tints the vertices each shape emitted) and for LOD skirts, which copy their parent corners' colors. The block ID is already part of the greedy key, so colors never change the geometry.
- Colored light is the RGB block light of [Voxel multi-LOD, palette storage, RGB lighting and shapes](2026-12-21-voxel-lod-palette-rgb-shapes-4395.md) (`emissiveRGB`): with `Lighting`, the block color multiplies the vertex color `CombineLightColorRGB` gives, so the issue's proposed `emissiveColor` is not added.
- Every new path is gated on `Registry.anyColor`, so a world without block colors meshes with the same code, the same vertex colors and the same `Colors == nil` without `Lighting` as before.
- `refs.Scan` records `materials[].path` as `FieldVoxelMaterial` references relative to the world file (`KindVoxel`), so `game mv` rewrites them; `assetcheck` parses every voxel world and checks each material file exists, parses, and has textures that decode, and `game check` reports a missing one at the line that names it.

## Alternatives considered

- **Inline material documents in `materials`**, the issue's other option: `WorldDoc` would have to hold a `resource.Material`, which pkg/voxel cannot import, or an untyped YAML node, which escapes schema validation and unknown-field refusal. Material files also stay editable in the editor's material panel and shareable between worlds. Not implemented.
- **Paths relative to the project root**, as scenes and terrains write them: Kiln writes the world and its `.materials` folder side by side without knowing the project root, and a world moved with its folder keeps working. `refs` already supports file-relative references (`Ref.FromFile`) for Tiled, LDtk and glTF.
- **A separate `emissiveColor` per emitter**, found at mesh time by climbing the scalar light level to its source: the first version of this change did that, but #4395 landed propagated RGB channels (`emissiveRGB`) first, and two ways to color one light would disagree where they overlap. Dropped in favor of `emissiveRGB`.

## Consequences

- A world file now says what it looks like: a loader needs no game-specific table from material ID to material, and many colored blocks share one material and one draw call. Materials meant for colored blocks need `vertexColors: true`.
- Worlds without block colors pay only one boolean check per emitted face.
- Rendering stays with the game: there is no scene object that draws a voxel world, so "without game code" means without a convention-specific side table, not without the mesh upload.

## Verification

- `go tool nsgo test ./pkg/voxel`: `TestWorldMaterialsAndColorsRoundTrip`, `TestValidateMaterialsAndColors`, `TestLoadFSResolvesMaterialFiles`, `TestBlockColorsShareOneSubMesh` (two colors, one `materialId`, one submesh, differing vertex colors), `TestBlockColorsKeepGeometryAndUncoloredWorldsUnchanged`, `TestBlockColorsMultiplyRGBBlockLight` and `TestBlockColorsOnShapesAndLOD`; the conformance test round-trips `testdata/palette.voxel.yaml`.
- `go tool nsgo test ./pkg/tooling/refs ./pkg/tooling/assetcheck`: `TestScanAndPlanMoveVoxelWorldMaterials`, `TestVoxelWorldCleanProject` and `TestVoxelWorldBrokenFilesReportFileAndLine`.
