# Agent Note: Code-built point clouds and lines name their material ID (#5070)

Status: implemented

## Problem

[Exporting point clouds and lines](2026-12-23-scenemodel-export-glb-points-lines-4867.md) kept a point cloud's or line's material identity in unexported fields that only `Build` set for glTF primitives. A `PointCloudDrawable` or `LineDrawable` built in code could not name one, so `exportExtraMaterial` wrote a new glTF material for every such drawable, and because the extra-primitive mesh signature includes the material index, copies with equal geometry stopped sharing a mesh. Converters such as headless Kiln, which build Blender point clouds, particles and hair curves in code, patched those primitives into the GLB afterwards instead.

## Decision

Both drawables export `MaterialID uint32` and `HasMaterialID bool`, the form `Part.MaterialID` already uses, and `Build` now sets these exported fields instead of the unexported `hasMaterialID` and `materialID`, which are gone. The ID means what `Part.MaterialID` means within one `Built`. With `HasMaterialID` set, `exportExtraMaterial` takes the existing `exportMaterial(id, ...)` path, so every part, point cloud and line of one ID writes one glTF material, the first one exported, and equal geometry with one ID yields one mesh signature and one mesh. `materialKey` and `materialName` stay unexported; a code-built drawable leaves them empty, so its material is named `Material.Name`, else `material_<ID>`, as a code-built part's is. Without `HasMaterialID` the exporter keeps calling `writeMaterial` per drawable, so existing output is byte-identical.

## Alternatives considered

- **A `SetMaterialID` setter that keeps the fields unexported**: rejected because `Part` and `PartVariant` expose `MaterialID` as a field, and a setter would leave callers unable to read the ID `Build` assigned to glTF points and lines, which they need to give a code-built drawable the same material as a loaded one.
- **Deduplicating ID-less materials by content**: rejected because it changes the output of every existing code-built scene, and two drawables that merely look alike are not necessarily meant to share a material in the authoring tool.

## Consequences

- **Benefits**: code-built points and lines share materials with parts and with each other, and instanced copies share meshes, without post-export patching.
- **Costs**: the caller must give every drawable of one ID the same `Material`; the exporter writes whichever it reaches first and does not check the others.
- **Verification**: `pkg/scenemodel/export_glb_points_lines_test.go` `TestExportGLBCodeBuiltMaterialIDSharesMaterialAndMesh` exports two clouds, two lines and a part with ID 3 to one material, one points mesh and one lines mesh; `TestExportGLBCodeBuiltWithoutMaterialIDWritesOwnMaterials` keeps five materials and five meshes without `HasMaterialID`; the existing point/line round-trip tests and export goldens are unchanged.
