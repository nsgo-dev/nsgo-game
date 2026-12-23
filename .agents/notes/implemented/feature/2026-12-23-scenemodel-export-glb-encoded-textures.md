# Agent Note: Preserve imported encoded texture bytes in scenemodel.ExportGLB

Status: implemented

## Problem

`scenemodel.Texture` stored only decoded `image.Image` pixels (or KTX2 bytes), so `scenemodel.ExportGLB` re-encoded every non-KTX2 texture as PNG. Round-tripping a GLB, FBX, OBJ, or material-file scene inflated JPEG and WebP textures into much larger PNGs, changed image hashes on untouched assets, and forced downstream tools (such as kiln's `.blend` exporter) to patch exported GLBs afterward (#4820).

## Decision

- `scenemodel.Texture` carries an optional `Encoded *EncodedImage` (`Bytes []byte`, `MimeType string`) alongside `Image`.
- Importers populate `Encoded` only when decoding a texture without modifying its pixels:
  - `decodeGLTFTexture` (`pkg/scenemodel/build.go`) decodes via `doc.ImageBytes` + `image.Decode` (covering glTF, GLB, FBX, and OBJ models loaded through `gltf.LoadModelFS`).
  - `Assets.Image` and `Assets.loadTextureData` (`pkg/scenemodel/assets.go`) decode standalone files via `decodeImageBytes` and cache the `*EncodedImage` alongside the decoded `image.Image`.
  - Channel-packed, procedural, and composed textures (`composeMetallicRoughness`, `roughnessAsMetallicRoughness`, `proctex`, HLOD atlases) leave `Encoded` nil.
- Importers record a non-allocating `maphash` fingerprint (`sourceImageHash`) of the decoded `Texture.Image` when attaching `Encoded`.
- `ExportGLB` (`pkg/scenemodel/export_glb.go`) checks `exportableEncodedImage(tex)` before PNG encoding:
  - Normalizes `MimeType` to `image/png`, `image/jpeg`, or `image/webp` (rejecting any other MIME type).
  - Verifies `Encoded.Bytes` via `image.DecodeConfig` so its actual format matches `MimeType` and, when `Image` is non-nil, its dimensions match `Image.Bounds()`.
  - When `hasSourceImageHash` is set, recomputes `textureImageFingerprint(tex.Image)` and falls back to PNG re-encoding if pixels were replaced or mutated in place.
  - Writes `image/png` and `image/jpeg` natively via `texture.source`, and `image/webp` via `EXT_texture_webp` (declaring `EXT_texture_webp` in both `extensionsUsed` and `extensionsRequired`, matching `pkg/gltf`).
  - Deduplicates images by `(mime, sha256(bytes))` so identical bytes with the same MIME share one bufferView and image index deterministically.

## Alternatives considered

- **Require callers to call a setter or clear `Encoded` manually after any pixel edit.** Simpler at export time, but fragile because `Texture.Image` is an exported field; callers that resize or mutate `tex.Image` directly would silently export stale bytes. Combining dimension checks with an in-place pixel fingerprint catches both replacement and in-place mutation without breaking the existing `Texture` API.
- **Re-encode WebP as PNG instead of writing `EXT_texture_webp`.** Avoids adding a required extension to exported GLBs, but defeats byte transparency and size preservation for WebP inputs that `pkg/gltf` already loads and emits via `EXT_texture_webp`.

## Consequences

- **Benefits**: Untouched PNG, JPEG, and WebP textures round-trip byte-for-byte with their original MIME types and deterministic output; callers like `.blend` importers can attach `Texture.Encoded` directly without post-patching GLBs; resized, channel-packed, or mutated textures automatically re-encode as PNG.
- **Costs**: `Assets` retains raw encoded bytes alongside decoded `image.Image` in its cache for standalone PNG/JPEG/WebP files, and `ExportGLB` runs `image.DecodeConfig` plus a pixel hash check on imported textures with `Encoded` set.
- **Verification**: `pkg/scenemodel/export_glb_encoded_textures_test.go` covers glTF/GLB and standalone-file round-trips for JPEG, uncompressed PNG, and WebP (`EXT_texture_webp`), channel-packed re-encoding, resized and in-place mutated fallback to PNG, non-canonical `image/jpg` normalization, unsupported MIME fallback, and deterministic repeated export.
