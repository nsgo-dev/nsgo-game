# Agent Note: ExportGLB writes clearcoat and IOR and reports dropped material properties

Status: implemented

## Problem

`scenemodel.ExportGLB` wrote base PBR factors, emissive strength, unlit and transmission, but not the clearcoat and index of refraction `Renderer` shades with, and it recorded neither these nor the other material settings glTF has no place for (toon, outline, rim, backlight, anisotropy and so on) in `ExportReport.Skipped`. Tools handing the `.glb` to other engines could not tell their users the file looks different from the render, and Kiln compared materials itself to warn (#3902).

## Decision

- `exportMaterial` writes `KHR_materials_clearcoat` (`clearcoatFactor`, `clearcoatRoughnessFactor`) when `Material.Clearcoat` is above 0, and `KHR_materials_ior` when `Material.EffectiveIOR()` is not glTF's default 1.5, so a material file's `ior: 0` and a glTF model's default IOR write nothing and existing goldens keep their bytes. `Build` already reads both extensions, so the values round-trip.
- `validateExportMaterial` refuses a clearcoat or coat roughness outside [0, 1] and an IOR that is neither 0 nor at least 1, which `gltf.Load` would reject on re-import.
- Every other `Material` setting `Renderer` draws and glTF cannot carry is a row in `droppedMaterialProperties` (`export_glb.go`): a material file key (`shading: toon`, `outline`, `rim`, `backlight`, `anisotropy`, `heightMap`, `uv.triplanar`, `alpha.hash`, `blend`, `cull: front`, `depth.write`, `depth.test`) and a predicate. A material that sets one gets `ExportSkipped{Kind: "material_property", Target: <exported material name>, Detail: <key>}`. A new material property adds a row until the exporter writes it, and a property the exporter learns to write leaves the table.
- A predicate fires only where `Renderer` would draw the setting: toon only on lit, non-transmissive parts without a custom shader; rim, backlight, anisotropy and parallax also not on toon parts (and parallax not on triplanar ones), as their `Material` field docs say. Custom shader materials stay one `shader_material` entry.
- Clearcoat textures (`clearcoatTexture`, `clearcoatRoughnessTexture`, `clearcoatNormalTexture`) were later added in [glTF WebP, IOR, BasisU, clearcoat maps, and XMP](2026-12-21-gltf-webp-ior-basisu-xmp.md).
- Anisotropy later left the table when the exporter learned to write `KHR_materials_anisotropy` in [glTF specular, anisotropy, iridescence and dispersion](2026-12-21-gltf-specular-anisotropy-iridescence-dispersion-4088.md).

## Alternatives considered

- **Report only the properties the issue lists (toon, outline, rim, backlight, anisotropy)**: a smaller table, but triplanar mapping, alpha hashing, blend modes, front culling, depth overrides and parallax also change how the exported file looks in another viewer, and the issue asks for every property the exporter cannot represent.
- **Write unsupported settings into material `extras`**: keeps the data in the file, but no viewer reads it and it would change every existing golden; Kiln already writes its own toon extras where it needs them.
- **A public helper listing a material's dropped properties**: lets callers ask without exporting, but the report already answers per export and the table would become API.

## Consequences

- **Benefits**: clearcoat and IOR survive `ExportGLB` and `Build` of the result; callers get one `material_property` entry per dropped setting and exported material, so Kiln can drop its own material comparison.
- **Costs and known limits**: materials whose clearcoat or IOR is out of range, which a material file already refuses, now fail export instead of exporting silently without them. Clearcoat textures from glTF models are now preserved per [glTF WebP, IOR, BasisU, clearcoat maps, and XMP](2026-12-21-gltf-webp-ior-basisu-xmp.md).

## Verification

- `go tool nsgo test ./pkg/scenemodel -- -run ExportGLB`: `TestExportGLBClearcoatIORRoundTrip` (material files with clearcoat 1 / 0.05 and IOR 1.33 re-import with the same values; toon and rim reported), `TestExportGLBReportsDroppedMaterialProperties` (one row per key, none where `Renderer` would not draw it), `TestExportGLBRejectsInvalidClearcoatAndIOR`, and the existing export goldens, unchanged.
- Related: [ExportGLB animations, cameras and materials](2026-12-09-export-glb-animations-cameras-materials-3693.md), [clearcoat shading](2026-12-06-scenemodel-clearcoat-shading-3223.md), [parallax height maps](2026-12-11-material-height-parallax-3872.md).
