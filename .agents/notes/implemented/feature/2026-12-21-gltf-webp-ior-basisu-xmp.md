# Agent Note: glTF EXT_texture_webp, KHR_materials_ior required, KHR_texture_basisu/clearcoat-map/transform GLB round-trips, and KHR_xmp_json_ld

Status: implemented

## Problem

Five glTF 2.0 extension and round-trip gaps remained across `pkg/gltf` and `pkg/scenemodel` (#4297):

1. `EXT_texture_webp` was ignored in `Texture` and rejected in `extensionsRequired` even though `golang.org/x/image/webp` was already in `go.mod`, forcing `pkg/gltf/compressed_test.go` to strip `EXT_texture_webp` from `SunglassesKhronos.gltf`.
2. `KHR_materials_ior` was already parsed by `Material.IOR()`, `render3d`, and `scenemodel`, but missing from `gltf.Load`'s `extensionsRequired` switch.
3. `scenemodel.ExportGLB` skipped every `Texture.KTX2` texture via `ktx2_texture` instead of embedding validated KTX2 bytes with `mimeType: "image/ktx2"` and `KHR_texture_basisu`.
4. `scenemodel.Material`, `Build`, `Renderer`, and `ExportGLB` carried only scalar clearcoat factors (dropping `clearcoatTexture`, `clearcoatRoughnessTexture`, and `clearcoatNormalTexture`), and `exportGLTFTextureTransform` emitted only `offset` and `scale`, omitting `rotation` and `texCoord`.
5. `KHR_xmp_json_ld` metadata packets were only preserved as untyped raw JSON maps without packet validation or per-entity lookup.

## Decision

- **`EXT_texture_webp` and `KHR_materials_ior`**: `pkg/gltf/material.go` and `pkg/scenemodel/assets.go` register `_ "golang.org/x/image/webp"` for pure-Go WebP decoding. `gltf.Texture` adds `WebPSource` (`-1` when unset), `Texture.ImageIndex()` resolves `BasisSource -> WebPSource -> Source`, malformed `EXT_texture_webp` payloads fail with `*loaderr.Error`, and `gltf.Load` accepts `ExtTextureWebP`, `"KHR_materials_ior"`, and `ExtXMPJSONLD` in `extensionsRequired`.
- **`KHR_xmp_json_ld`**: `pkg/gltf/xmp.go` parses root `extensions.KHR_xmp_json_ld.packets` into `Document.XMPPackets` (`[]XMPPacket`), validates non-empty packet arrays and `@context` string maps, preserves `Extensions` on `Asset`, `Scene`, `Mesh`, `Image`, and `Animation` alongside `Node` and `Material`, validates entity packet indices during `Load`, and exposes typed resolution via `AssetXMP`, `SceneXMP`, `NodeXMP`, `MeshXMP`, `MaterialXMP`, `ImageXMP`, and `AnimationXMP`.
- **`KHR_texture_basisu` in `ExportGLB`**: `glbExporter.exportTexture` validates `Texture.KTX2.Bytes` with `ktx2.DecodeHeader`, embeds raw KTX2 bytes into a 4-byte-aligned bufferView with `mimeType: "image/ktx2"`, deduplicates by pointer and SHA-256, omits `texture.source`, writes `extensions.KHR_texture_basisu.source`, and records `KHR_texture_basisu` in both `extensionsUsed` and `extensionsRequired`. Standalone KTX2 `RoughnessTexture` maps decode via `ktx2.DecodeRGBA` before channel-packing into metallic-roughness PNG.
- **Clearcoat maps and `KHR_texture_transform`**: `scenemodel.Material` adds `ClearcoatTexture`, `ClearcoatRoughnessTexture`, `ClearcoatNormalTexture`, `ClearcoatNormalScale`, `UVRotation`, and `UVTexCoord`. `Build` populates the three clearcoat maps and coat normal scale from `gltf.Material.Clearcoat`. `Renderer` lazily compiles clearcoat-mapped lit pipeline variants (`pkg/scenemodel/clearcoatmaps.go`) packing all three linear clearcoat maps into one 2-layer `FormatRGBA8Unorm` `texture_2d_array<f32>` plus a 16-byte parameter uniform so the lit fragment stage stays within WebGPU's 16 sampled texture limit and materials without clearcoat maps pay zero cost. `ExportGLB` writes all three clearcoat maps and emits `offset`, `rotation` and `scale` in `KHR_texture_transform`. The UV set is the core `texCoord` of the texture reference, never the extension's override, so a viewer without the extension reads the right set and a file that only selects a set does not name the extension (#5172).

Related notes: [ExportGLB writes clearcoat and IOR](2026-12-12-export-glb-clearcoat-ior-3902.md), [glTF Basis Universal texture source preservation](../../implemented/architecture/2026-11-29-gltf-basisu-1484.md).

## Alternatives considered

- **Adding `Rotation` and `TexCoord` to `render3d.UVTransform`**: `render3d.UVTransform` is shared with lightmap atlases and GPU uniform layouts that pack exactly four floats (`scale`, `offset`). Keeping `UVRotation` and `UVTexCoord` as value fields on `scenemodel.Material` avoids bloating lightmap uniforms while keeping `scenemodel.Material` comparable and preserving zero-value compatibility.
- **Binding three separate 2D textures for clearcoat maps in `scenemodel.Renderer`**: adding three sampled textures alongside the base PBR maps, normal/height maps, shadows, SSAO, and lit decals would push the lit fragment stage past WebGPU's 16 sampled textures per stage limit. Packing clearcoat factor/roughness and clearcoat normal into a single 2-layer linear `texture_2d_array` mirrors `lobemaps.go` and uses only one texture slot.
- **Leaving `KHR_texture_basisu` out of `extensionsRequired` in `ExportGLB`**: KTX2 textures exported from `Texture.KTX2` have no PNG/JPEG fallback `source`, so glTF 2.0 viewers that do not support `KHR_texture_basisu` cannot load the texture; declaring it in both `extensionsUsed` and `extensionsRequired` matches the spec and `pkg/tooling/assetbuild`.

## Consequences

- **Benefits**: `SunglassesKhronos/glTF-Draco/SunglassesKhronos.gltf` loads and decodes WebP textures natively without stripping `extensionsRequired`; assets requiring `KHR_materials_ior` load cleanly; `ExportGLB` losslessly round-trips KTX2 textures, all three clearcoat maps, and full `KHR_texture_transform` fields; `Renderer` shades clearcoat factor, roughness, and normal maps; and callers gain validated typed access to `KHR_xmp_json_ld` metadata across all spec-defined glTF entities.
- **Costs and known limits**: hand-constructed `gltf.Texture` literals in Go code must set `WebPSource: -1` (just like `BasisSource: -1`) when `Source` is non-zero; `ExportGLB` now rejects corrupt `Texture.KTX2.Bytes` with an error instead of silently skipping them; and clearcoat maps in `Renderer` remain mutually exclusive with `HasFeatures()` (rim/backlight/anisotropy/sheen/subsurface), matching `Renderer`'s existing scalar clearcoat shading boundary.
