# Agent Note: materialOverlay lays a material file's shading over a model's own materials

Status: implemented

## Problem

An object's `material` replaces every material of its `model` or `gridMap` (`gltfObject.override`), textures included. Cel shading, toon controls, outlines and rims live only in material files, so a textured glTF character could be toon shaded and outlined only by losing its textures, and the workaround was baking every color into vertex colors under one white toon material.

## Decision

`ObjectDoc.MaterialOverlay` (`materialOverlay: true`, overridable through `ObjectOverride.MaterialOverlay`, scene version 4) keeps each glTF material the object's model or grid map would draw without `material`, and lays the material file's shading over it (`overlayShading`):

- From the file: `Shading`, `Toon`, the outline (`OutlineColor`, `OutlineWidth`, `OutlineScreen`) and `Rim`; `Unlit` when either the file or the glTF material is unlit.
- From the model: everything else, base color, textures and their UV sets and transforms, metallic, roughness, alpha, culling, emissive and baked lightmaps.

Each overlaid material gets its own ID through `materialKey.overlay`, one per glTF material and file (and per object with `localMaterial`), so it never shares a GPU material with the model's plain materials or the file's own, and export names it after the glTF material. `sceneformat.Validate` requires `material` and a `model` or `gridMap`, as the primitive's surface is the material file itself.

## Alternatives considered

- A key in the material file, such as `overlay: true`: one file could restyle every model it names, but the same file would then mean a surface on a primitive and a modifier on a model, and the object-level flag follows `localMaterial`, which already changes how an object applies its `material`.
- Overlaying every field the file sets: the file's base color and roughness, always present after `MaterialFromFile`, would repaint the model, which is what `material` alone already does.
- Multiplying the file's base color into the model's, as `tint` does: kept separate, since `tint` and `modulate` already do that.

## Consequences

- A textured model keeps its textures under cel shading, the toon controls, outlines and rims; `backlight` and `anisotropy` stay the model's (glTF has neither), and the file's other fields are ignored.
- Testing: `TestMaterialOverlayKeepsModelMaterials` checks the crate fixture's wood and brass keep their surfaces and textures and take the file's toon, outline and rim with distinct material IDs, also with `localMaterial`; `TestMaterialOverlayRendersModelTexturesToonShaded` renders it against the `material_overlay` golden and checks the planks' colors survive where replacing paints them magenta; `TestMaterialOverlayValidation` checks the field errors.
