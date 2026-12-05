# Agent Note: Reserve the 3D copy cutscene track format

Status: implemented

## Problem

Issue #3247 asks for a built-in `copy` track that makes a 3D scene object copy another object's world location, rotation or scale on chosen axes, blended by influence and ease weights. The file format and its evaluation are separable: tools that write and review cutscene YAML (the editor, `tooling/refs`, the JSON Schema, agents) need the format fixed and strictly checked before the player learns to evaluate it, and a format that the parser accepts loosely is hard to tighten later without breaking files.

## Decision

`copy` is a built-in track kind (`TrackCopy`, listed in `builtinTrackKinds`, so `IsBuiltinTrackKind`, `TrackKinds`, the editor and custom-kind registration treat it as built-in). The track's `target` names the constrained object; each clip's `target` names the source. Clips carry `location`, `rotation` and `scale` (each empty or distinct letters from `xyz`, at least one non-empty), `mix` (`replace` or `add`), `offset` (only with `location`), `influence` (finite, in (0, 1]) and `easeIn`/`easeOut`/`easing`.

`Parse` refuses, with field paths: a copy track without `target` or in a cutscene that uses 2D actions (`checkCopyTrack`, the same `seen2D`/`seen3D` rule as `ik` and `aim`); a clip without `target`, whose `target` is the track's own object, without a channel, with a repeated or unknown axis, an unknown `mix`, an out-of-range or non-finite `influence`, `offset` without `location`, `hold`, or any field of another track kind (`checkCopyClip`). `hasCopyClipFields` is ORed into every other built-in and custom clip checker, so `location`, `rotation`, `scale`, `mix` and `influence` are refused off copy clips.

Until the player evaluates copy tracks, `NewTimelinePlayer` refuses a cutscene that has one with a `tracks[i].kind` field error, and `game check` reports the track, so a cutscene never plays silently without its constraint. Checks that need the scene (objects exist, are 3D, the source is not a descendant of the constrained object) belong with the evaluation and land with it.

## Alternatives considered

- Accept copy tracks in the player and ignore them until evaluation lands. It lets the editor preview such cutscenes today, but a headless renderer would draw the constrained object in the wrong place with no error, which is worse than a clear refusal.
- Land the format together with the evaluation in one change. That is what #3247 ultimately needs, but the evaluation (world-to-parent mapping, Euler subsets, file-ordered pass shared with `aim`) is large and reviewed separately; fixing the contract first lets that work build on a settled format.
- Require axis letters in canonical `xyz` order. It would make files slightly more uniform, but #3247 specifies distinct letters in any order and `Encode` writes the string as authored, so round trips stay byte-stable either way.

## Consequences

The copy track format is stable and strictly checked, and the JSON Schema lists the new fields. The cost is a temporary state in which a valid file cannot be played or pass `game check`; the evaluation change must remove the refusal in `newTimelinePlayer` and the `TrackCopy` problem in `pkg/tooling/assetcheck/cutscene.go`, and add the scene-dependent checks there and in `NewTimelinePlayer`.
