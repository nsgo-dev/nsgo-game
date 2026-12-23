# Agent Note: material files take emissiveStrength like KHR_materials_emissive_strength

Status: implemented

## Problem

A material file's `emissive` is a CSS color, so its channels stop at 1, and the only way to make a `.material.yaml` glow brighter was `emissiveMap.strength`, which needs a texture (#4249). glTF models already had an unbounded multiplier through `KHR_materials_emissive_strength`, so the same lit window or neon sign could be authored in a `.glb` but not in a material file without shipping a 1x1 white PNG next to it, and the docs did not say that the map's strength multiplies the color.

## Decision

- `resource.Material.EmissiveStrength *float32` (`emissiveStrength`, nil is 1, read through `EffectiveEmissiveStrength`) multiplies `emissive` and the emission map's output. Validation refuses a negative or non-finite value with a `loaderr` on `emissiveStrength`, and a shader material may not set it, like `emissive`. The resource schema bounds it at `minimum: 0` to match.
- `scenemodel.MaterialFromFile` scales the linear emissive color by it, so every consumer of the built `Material.Emissive` (the lit and unlit passes, bloom, emissive cluster lights, lightbake, GLB export) sees the same value a glTF material with that factor and strength would give. With an `emissiveMap` and no emissive color, the strength makes the map glow white times the strength, the same fallback `emissiveMap.strength` already had; both strengths multiply when both are set.
- Export needs no new code: `ExportGLB` already writes `KHR_materials_emissive_strength` when a channel of `Material.Emissive` exceeds 1, and building that GLB back folds the extension into `Emissive`, so the file's emission round-trips.
- Copies and hot reload carry the field: `resource.Clone`, the editor's material clone, `clearBuiltinShading` when a material takes a custom shader, and `sceneformat`'s local-material clone, equality and three-way merge.

## Alternatives considered

- **Allowing `emissive` colors above 1 (an HDR color syntax)**: it would move away from the CSS colors every other color field uses and from glTF's split of factor and strength, which exporters and DCC tools map one-to-one.
- **Making a bare `emissiveMap` glow white without any strength**: it would change how existing files with a map and no emissive color draw; the white fallback stays tied to an explicit strength.
- **Writing a separate glTF extension value on export instead of folding the strength into `Material.Emissive`**: the runtime material has no strength field, and adding one would split one quantity between two fields that every renderer path would have to multiply again.

## Consequences

- Tools such as kiln can drop the dummy emission map and write `emissive` with `emissiveStrength` directly.
- The editor's material inspector does not show the field yet; it keeps a file's value and clears it when the material switches to a custom shader.
- Animation keys on `material.emissiveStrength` multiply the built emission, which already includes the file's strength.

## Verification

- `go tool nsgo test ./pkg/resource`: `TestMaterialMapsRefuseNonFiniteControls` refuses negative, NaN and infinite `emissiveStrength` on that field, `TestShaderMaterialRefusesMixedAndInvalidParams` refuses it with a shader, `TestMaterialEmissiveStrengthRoundTripAndDefault` round-trips 2.5, keeps an explicit 0 and defaults to 1, and `TestCloneEveryBuiltinKindAndPluginKind` checks the copy is deep.
- `go tool nsgo test ./pkg/scenemodel`: `TestMaterialEmissiveStrengthScalesEmission` builds `#ffd28a` at 2.5 times the plain color, 0 as none, a map with no color as white times 2.5 and both strengths multiplied; `TestExportGLBMaterialEmissiveStrengthRoundTrip` finds `KHR_materials_emissive_strength` 2.5 in the export and the same emission after building it back; `TestRendererGlowMaterialEmissiveStrengthMatchesGLTF` blooms the orb past a 1.5 threshold the plain color stays under and renders it within 3 per channel of the exported glTF.
- `go tool nsgo test ./pkg/sceneformat`: `TestLocalMaterialHotReloadMergesPBRFactors` picks up a reloaded `emissiveStrength` on an unmodified local material.
