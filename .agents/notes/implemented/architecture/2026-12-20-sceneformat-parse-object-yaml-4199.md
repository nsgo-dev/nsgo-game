# Agent Note: sceneformat.ParseObjectYAML is the one parser for a single object's YAML

Status: implemented

## Problem

Three editor surfaces take one scene object as YAML: a merge conflict's Custom resolution and an agent's merge suggestion (`parseCustomObjectYAML` in `pkg/editor/merge_conflict.go`), a review hand edit (`parseReviewObjectYAML` in `pkg/editor/review_conflicts.go`), and Paste object YAML (`parseObjectYAML` in `pkg/editor/context_menu.go`). Each decoded the `ObjectDoc` with its own code (#4199). Merge only re-encoded the node and decoded it with `KnownFields(true)`, then validated the merged scene with `sceneformat.Validate`, which checks no component registry or physics layers, so a misspelled component field or an unknown collision layer was written into the merged scene file and refused at the next load. Paste refused the `- id: door` form that merge and review accepted, and review checked components only when a registry was set and the object had components.

## Decision

`sceneformat.ParseObjectYAML(data, opts)` (`pkg/sceneformat/object_snippet.go`) is the single parser. It takes a mapping or a one-item sequence, refuses a second document, decodes with unknown fields and duplicate keys refused, validates the object and its children with `validateObjects` at `CurrentVersion`, and, when `opts` sets them, checks components (`checkObjectNodes`, `validateObjectComponents`), physics layers and visibility layers with the same per-object functions `ParseWith` uses. Errors are `*loaderr.Error` or `*ComponentError` with lines and fields relative to the snippet: the checks run on the snippet's own nodes, and a mapping snippet's `[0]` field prefix is dropped.

Checks that need the rest of a scene must stay out of it: references to other objects (FieldObject fields get nil object ids), skins, smoke domains, camera focus, data layer and partition grid names (`checkRefs` false), and a second current camera. The scene the object goes into checks them. An object may leave out `id`; it is validated under an unused placeholder and returned with `ID` empty, so each caller applies its own rule. `ParseObjectYAMLWithChildren(data, children, opts)` is the same parser for an object whose YAML leaves out the children it keeps: when the snippet gives no children, it is checked and returned with a deep copy of `children`, so the per-object rules that look at children (a CSG combiner needs one, a CSG primitive may have none) see the object as the scene will hold it.

The editor callers keep only their context rules. Merge and review show an object's YAML without its children (`initialCustomYAMLForItem`, `encodeReviewObjectYAML`) and parse it with `ParseObjectYAMLWithChildren` and the merged or base object's children; `ParseObjectYAML` alone would refuse an unchanged CSG combiner for having no child. Merge pins and fills the conflicting object's id; review keeps the expected id, the tab, fold and syntax one-step fixes, and maps the error line onto the scene with `reviewObjectYAMLError`; Paste tries the whole-scene form first and names an id-less object from `name`. They all pass `Editor.objectParseOptions()`, the component registry and physics layers `parseSceneFile` opens scenes with. Merge validates the dry-run of a Custom edit, an agent's suggested object and the finished merge with `validateSceneWith`, which runs `sceneformat.Validate` and then `ParseWith` on the encoded scene with those options.

## Alternatives considered

- **Wrap the snippet in a minimal `SceneDoc` and call `ParseWith`**, as Paste did: it reuses every check, but the lines and fields point into the wrapper, and the wrapper's scene-level checks refuse valid objects that name other objects of the real scene (a FieldObject target, a data layer).
- **Add a `ValidateWith(doc, opts)` beside `Validate`**: it would avoid encoding the merged scene, but the node walks that locate component and layer errors need YAML nodes, so it would either duplicate them for decoded documents or give unlocated errors; merges are rare enough that one encode costs nothing.

## Consequences

- Merge Custom, agent merge suggestions, review hand edits and Paste accept and refuse the same object text, and a merge can no longer write a scene that its next load refuses for components or physics layers. `TestParseObjectYAML*` in `pkg/sceneformat/object_snippet_test.go` and the tests in `pkg/editor/object_yaml_snippet_test.go` cover the snippet forms, the refusals and each surface.
- Paste no longer checks component object references against the pasted object alone; they were refused there even when they named objects of the open scene.
- Review hand edits are checked at `CurrentVersion` rather than the scene's version; the dry-run of the whole scene still applies the scene's version gates.
- `FinishMerge` now refuses a merged scene whose connections or components the project's registry rejects, as opening that scene already did.
