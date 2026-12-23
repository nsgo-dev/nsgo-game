# Agent Note: KHR_animation_pointer channels on sheen, specular, anisotropy and iridescence

Status: implemented

## Problem

`anim3d` sampled any `KHR_animation_pointer` channel, but `readMaterialPointer` (`pkg/anim3d/pointer.go`) knew no property of `KHR_materials_sheen`, `KHR_materials_specular`, `KHR_materials_anisotropy` or `KHR_materials_iridescence`, so their rest values fell back to zeros, and `scenemodel.Model.ApplyPointers` ignored the samples, so the live `Material` never changed. `ExportGLB` writes all four extensions and Kiln converts Blender material animation to such channels, so a valid file played static (#5002).

## Decision

1. **The ten properties the `KHR_animation_pointer` spec lists for these extensions are read and applied**: `sheenColorFactor` (VEC3), `sheenRoughnessFactor`, `specularFactor`, `specularColorFactor` (VEC3), `anisotropyStrength`, `anisotropyRotation`, `iridescenceFactor`, `iridescenceIor`, `iridescenceThicknessMinimum` and `iridescenceThicknessMaximum`. `readMaterialLobePointer` (`pkg/anim3d/pointer.go`) and `applyMaterialLobePointer` (`pkg/scenemodel/pointer.go`) each own them, reached from the existing material switch through the `extensions/KHR_materials_` prefix after the emissive strength, IOR, transmission and clearcoat cases, which stay first.
2. **A material without the extension rests at the extension's defaults** (sheen black and 0, specular 1 and white, anisotropy 0 and 0, iridescence 0, IOR 1.3, thickness 100 to 400 nm), as glTF draws it, so a crossfade or `Stop` returns to what the file shows rather than to zero.
3. **The live material takes values clamped to the ranges `pkg/gltf` enforces on load**: unit range for colors and factors, `specularColorFactor` 0 or more, `iridescenceIor` 1 or more, thicknesses 0 or more, rotation unclamped. When a sample reaches a material whose `Specular` is not `Enabled` or whose `Iridescence` is the zero value, the field first takes the extension's defaults, so the properties the clip leaves alone keep glTF's values instead of zero and the extension is enabled.
4. `gltf.Document.SetPointer` stays unchanged: it already omits clearcoat, transmission and IOR, and the runtime path never mutates the shared document.

## Alternatives considered

### Per-material pointer state, as emissive keeps

Rejected because each of these properties maps to one `Material` field with no product between two pointers (emissive combines factor and strength), so writing the field directly composes partial updates already.

### Leave `Specular.Enabled` and an empty `Iridescence` as they are on materials without the extension

Rejected because `Enabled == false` makes every consumer ignore the animated factor, and an iridescence with a 0 nm maximum thickness is not what glTF draws for a film whose thickness the clip does not set.

## Consequences

- **Benefits**: the values reach `scenemodel.Material.Sheen`, `Specular`, `Anisotropy` and `Iridescence`, which `ExportGLB` and `lightbake`'s path tracer read, and anim3d blends, layers and stops these channels around the file's own values.
- **Costs**: `Renderer` does not draw `Specular` or `Iridescence`, and it uploads sheen and anisotropy in the material's feature uniform once, when the material is first acquired, so the rasterized frame does not follow these channels yet; a material without any feature at build time also stays off the feature pipeline.
- **Verification**: `TestPlayerMaterialExtensionPointers` (`pkg/anim3d`) loads a glTF built as JSON and checks each channel at 0, 0.5 and 2 s and its rest value after `Stop` on a material with and without the extensions. `TestApplyPointersMaterialExtensions` (`pkg/scenemodel`) plays the same kind of file through `anim3d.Player` into `Built.ApplyPointers` and checks the live `Material` fields, the defaults a bare material takes, clamping, and the return to document values; `TestApplyPointersMaterialExtensionsRejectWrongShapes` checks that a wrong component count changes nothing. The existing pointer tests are unchanged. Related: `2026-12-21-anim3d-pointer-bindanimclip-utils-4291.md` introduced the pointer pipeline these properties join.
