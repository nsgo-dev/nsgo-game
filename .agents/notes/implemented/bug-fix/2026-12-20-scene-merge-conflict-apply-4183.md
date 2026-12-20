# Agent Note: scene merge conflict field paths are applied beside the merger

Status: implemented

## Problem

`sceneformat.Merge` reports each scene-scope conflict by a field path and keeps Ours in the merged document. The editor's merge screen applied a person's choice with its own switch over those paths in `applyNonObjectResolution` (`pkg/editor/merge_conflict.go`), and that switch had drifted from the merger: `lightmaps`, `parameters`, `parameterValues.<key>`, `partition` and `dataLayers.<name>` matched no case, so choosing Theirs on them wrote Mine to disk without an error (#4183). The rule-based agent suggestion copied object fields through a second hand-written list, `applyConflictingFieldFrom`, with the same drift on newer `ObjectDoc` fields.

## Decision

`pkg/sceneformat/merge_apply.go` owns applying a conflict. `ApplyConflictField(dst, src, c)` copies the value at a scene-scope `c.Field` from `src` into `dst`; `ApplyObjectConflictField(dst, src, field)` does the same for an object. Both walk the path by YAML field name with reflection, so a field Merge learns to compare is applied by the same name it is reported under, with no list to update. Map entries match by key, preferring the longest dotted key either side holds; a nil pointer on either side copies the whole value at that level; a value absent from `src` is removed from `dst`; copies share no memory with `src`. `dataLayers.<name>` is matched by name in the slice. Scene paths must start with one of the roots in `sceneConflictRoots`, so a path such as `layers` or `parameters.0` is an error rather than a silent copy, and a `ConflictValidation` conflict is an error because it has no side to copy.

The editor's `scene` case calls `ApplyConflictField` per conflict, skips validation conflicts (FinishMerge validates the result), and returns the error from `BuildResultDoc`, which FinishMerge shows as `VerifyErr`. The agent suggestion uses `ApplyObjectConflictField` and records Mine for a field it cannot copy, since the suggested object starts from the merged object, which already holds Mine.

## Alternatives considered

- **Add the missing cases to the editor switch**: it fixes the five paths but keeps two lists that must change together, which is how they drifted.
- **A hand-written switch in sceneformat**: it moves the list next to the merger but still needs an entry for every leaf of `EnvironmentDoc`, `CameraDoc` and `ObjectDoc`; the YAML names already are that list.

## Consequences

- `TestApplyConflictFieldTakesTheirs` in `pkg/sceneformat/merge_apply_test.go` merges a conflict on each scene path family and checks Theirs survives and validates; `TestApplyObjectConflictFieldKnowsEveryField` fails when an `ObjectDoc` field has no YAML name. `TestMergeConflictSceneTheirsKeepsPartitionAndLightmaps` in `pkg/editor/merge_conflict_scene_fields_test.go` covers the editor path.
- Layer, tilemap, layer override, override and connection scopes still use their own copiers in `pkg/editor/merge_conflict.go`.
