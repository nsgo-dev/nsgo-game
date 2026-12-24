# Agent Note: ExportGLB root and asset extras, and a texture's glTF image name

Status: implemented

## Problem

`gltf.Load` keeps a document's root extras and its asset's extras and copyright (`gltf.Document.Extras`, `gltf.Asset.Extras`, `gltf.Asset.Copyright`), but `ExportGLB` had nowhere to write them: after [resource extras and scenes](2026-12-24-glb-extras-multi-scene-4982.md) the root and the asset were the only glTF objects without extras. Headless Kiln patched a dismemberment manifest into the root extras after `ExportGLB` returned. Separately, a texture decoded from a glTF image keeps the image's own name only in the unexported `Texture.gltfImageName`, so Kiln's USD and MaterialX writers parsed it back out of the `image N (name)` debug label (nsgo-dev/nsgo-game#5063).

## Decision

- **Options, not Built fields**: `ExportOptions.Extras`, `AssetExtras` (`json.RawMessage`) and `Copyright` (`string`). They describe the output file, not the scene, and `Build` keeps nothing per document, so a pipeline passes a loaded document's values back. `ExportOptions` was never comparable (it holds slices and a func), so `json.RawMessage` costs no API compatibility, and it matches `GLBScene.Extras` and every `Extras` in `pkg/gltf`.
- **Same rules as `GLBScene.Extras`**: any valid JSON (glTF leaves the type of `extras` open and only recommends an object), checked up front in `build` so a bad value fails before any work; JSON null and empty write nothing (`writesExtras`), so no `"extras": null` reaches the file. No generated keys are merged into them, so `exportExtras` is not needed and the caller's JSON is written as is (compacted by `encoding/json`).
- **Byte identity**: the new JSON fields are `omitempty` and placed last in `exportGLTFAsset` (after `generator`) and `exportGLTFRoot` (after `extensions`), so with the options unset the marshalled JSON is unchanged. `gltf.CompressGLB` re-encodes the root as a `map[string]json.RawMessage`, so the extras survive `Meshopt`.
- **`Texture.SourceName`**: returns `gltfImageName`, the source image's own name, or `""` for an unnamed image and for a texture not decoded from glTF. It stays the source name after a caller replaces `Name`, which then is what `ExportGLB` writes (`textureExportName`); the method reports where the image came from, not the export's choice. It is defined beside `Texture` in `build.go`, away from the export code other changes touch.

## Alternatives considered

- **Keep root and asset extras on `Built`**: Build would carry them through a glTF round trip without caller work, but a scene merges many models and code-built parts, so "the document's extras" has no single source; the issue asks for options.
- **Require extras to be a JSON object**: friendlier to tools that assume key/value pairs, but `GLBScene.Extras` and node extras accept any valid JSON, and the glTF schema does too.
- **Return the export name from `SourceName`**: would follow renames, but then it is `Name` for any renamed or non-glTF texture, which callers already have.

## Consequences

- **Benefits**: Kiln can write its manifest and a unit or provenance in one `ExportGLB` call and read a texture's glTF name without parsing labels.
- **Costs and known limits**: the deprecated `EncodeGLB` does not take the new options; `Build` still drops root and asset extras, so round trips need the caller to pass them.

## Verification

`pkg/scenemodel/export_glb_root_extras_test.go`: `TestExportGLBRootAndAssetExtras` exports `{"a":1}`, `{"unit":"m"}` and a copyright and reads them back through `gltf.Load`, and requires null and empty extras to write the bytes of the export without them, with no root `extras` and only `version` and `generator` in the asset. `TestExportGLBRootExtrasRoundTrip` runs Load, Build and ExportGLB twice, passing the loaded values back, and requires the root extras and the asset to come out as the seed wrote them. `TestExportGLBRootExtrasErrors` covers invalid JSON. `TestTextureSourceName` builds a glTF whose image 0 is `wood` and image 1 is unnamed and checks `SourceName` `"wood"` and `""` against labels `image 0 (wood)` and `image 1`, and `""` for a code-built texture. Every existing golden GLB is unchanged.
