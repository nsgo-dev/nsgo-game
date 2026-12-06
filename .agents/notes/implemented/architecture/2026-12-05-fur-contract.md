# Agent Note: Static fur scene contract

Status: implemented

## Problem

A scene file cannot give a mesh fur, hair or grass-like strands (#3271). Agents that write scenes as text either fake fur with a noise texture or hand-place hundreds of thin cylinders, and the second makes scene files nobody can review in a diff. Building and drawing strands touches `scenemodel.Build`, `scenemodel.Renderer` and `render3d`, which many other changes edit at the same time, so the work lands in steps, starting with the file format.

## Decision

`ObjectDoc.Fur` (`fur:` in YAML) is a `FurDoc` with `count` (1..200000, required), `seed`, `length` (meters, > 0, required), `lengthVariation`, `rootWidth`, `tipWidth`, `rootColor`, `tipColor`, `segments` (1..16, 4 when omitted), `droop` and `normalJitter` (each 0..1). It is a version 2 field: Validate refuses it in a version 1 scene, and `tools/gameschema` leaves it out of the version 1 schema. `FurDoc` carries no version of its own; the scene's version gates it, as it gates every other component.

Validate refuses `fur` on an object that names neither `mesh` nor `model`, checks every range and both colors (`#rrggbb` or `#rrggbbaa`, like `modulate`), and reports each failure with the field's path. The mesh/model rule runs in `checkModelRefs`, on whole objects only, because an override may set `fur` alone on an instanced object whose mesh comes from another file.

Fur is a version 2 field, so the editor raises a version 1 scene to the current version when an object with fur, or with a descendant that has fur, is placed, pasted or written through an override, as it does for `occluder` and `particles`; otherwise the edit would succeed and the scene could no longer be saved.

`ObjectOverride.Fur` replaces an instanced object's fur whole, as `decal` does. Resolve, Clone, the three-way Merge and the object and override equality checks all carry the field, so a merge of one side's fur change keeps it and two objects that differ only in fur are not equal.

`scenemodel.Build` does not create strands from `fur` yet; the field's doc comment and the scene model docs say so, as they do for `decal`, `particles3d` and the other recorded-only components.

## Alternatives considered

- A `version` field inside `FurDoc`: the first draft of this change had one. The issue's example has none, every other component relies on the scene's version, and a second version number would have to be kept in step with the scene's for no gain.
- Fur in `components:` as free-form data: it would have no schema, no field paths in errors, and no stable keys for editors and review.
- Landing the format, Build and renderer in one change: it touches the files sibling changes edit most, and the format is useful on its own to tools that write and check scenes.

## Consequences

Scene authors and tools can write, validate, override, merge and review fur now, and the strand generator and renderer can be built against a fixed, validated contract. Until they land, a scene with `fur:` loads without error and draws no strands, which the docs state. Every new `ObjectDoc` and `ObjectOverride` field still has to be added by hand to resolve, clone, merge and equality; this change follows that pattern rather than changing it.
