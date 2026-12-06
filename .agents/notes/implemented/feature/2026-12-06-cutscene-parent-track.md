# Agent Note: Cutscene parent track

Status: implemented

## Problem

3D timeline cutscenes had no way to attach a scene object to another for a clip's span without mutating the scene document hierarchy, forcing authors to hand-key `move3d` copies that drifted whenever the carrier's motion or animation changed (#3246).

## Decision

A built-in 3D `kind: parent` track names the carried child in `target` and each clip's carrier in `parent`, with optional `keepWorld` (`*bool`, defaulting to `true` so omitted, `true` and `false` round-trip byte for byte), optional `pos` and `euler` (refused unless `keepWorld: false`), and optional `hold`. `parent` and `keepWorld` are refused on every other track kind, and a `parent` clip refuses every field outside its own set.

The scene document tree and `scene3d.Node` parenting are never mutated. Each frame `applyPose` restores every `parent` track target to its `NewTimelinePlayer` snapshot before running actors, animations, activations, then `evalParent` in file order, then `aim`, `ik`, `splineik` and `camera`. For `keepWorld: true`, `NewTimelinePlayer` precomputes each clip's `offset = parentWorld(start)⁻¹ · childWorld(start)` as a `math3d.Mat4` (and each `hold: true` clip's `heldWorld` at clip end) in chronological event order — processing clip ends before clip starts at identical timestamps so back-to-back handoffs capture the released pose — using a side-effect-free transform pass (`poseTransforms3DAt`) that leaves callbacks, lights and initial poses untouched. Storing `offset` as a matrix rather than a decomposed `Transform` avoids spurious shear failures when a rotated, non-uniformly scaled parent chain is itself decomposable, because the parent's scale cancels in `parentWorld(t) · offset`. Writing the result solves `local = authoredParent⁻¹ · desiredWorld` with `Mat4.Decompose` (matching `scene3d.Node.SetParent`) and updates both `scene3d.Node.Local` and `ObjectDoc`.

`NewTimelinePlayer` refuses missing `target` or `parent` objects, authored hierarchy cycles (`parent` is `target` or below it), simultaneous cross-track parent cycles, non-v4/2D scenes, and singular or non-decomposable parent matrices at `tracks[i].target` and `tracks[i].clips[j].parent`. `worldPos3DAt` serves live `worldMatrix3D` positions (and isolated timestamp evaluation for camera `move` / post-clip `shot` endpoints) for any object affected by a `parent` track so camera tracks follow carried props even when the prop also has an `actor` track. `assetcheck` validates v4+ 3D scenes, object existence and both authored and cross-track cycles, and `tooling/refs` lists `parent` as `FieldCutsceneParent` in `Project.CutsceneObjects`.

## Alternatives considered

- Mutating `scene3d.Node` parenting with `SetParent` / `Detach` during playback: changing the live tree alters `scenemodel.Renderer`'s scene graph, breaks `ObjectDoc` round-trip (`Encode`), and complicates `Seek` backwards and `Reset`. Computing the equivalent local transform in the authored parent's space preserves the scene graph and keeps `Reset` and `Encode` untouched.
- Decomposing `offset = parentWorld(start)⁻¹ · childWorld(start)` into a `math3d.Transform`: a non-uniformly scaled, rotated parent produces a sheared inverse offset even though `parentWorld(t) · offset` is orthogonal and decomposable. Keeping `offset` as a `math3d.Mat4` keeps `child.WorldMatrix() == parent.WorldMatrix() · offset` exact under decomposable non-uniform chains.
- Capturing `offset` lazily from playback history on the first frame inside a clip: seeking directly to mid-clip or backwards across clips would differ from stepped playback. Precomputing clip start offsets and `hold` release matrices chronologically at `NewTimelinePlayer` guarantees `Seek(t)` equals stepping to `t` with O(tracks) per-frame work.
- A game-registered custom track (`<namespace>.<name>`): cutscenes using it would not be portable across headless renderers such as kiln-app, and `game check` / `tooling/refs` could not validate object IDs or cycles.

## Verification

`go tool nsgo test ./pkg/cutscene ./pkg/tooling/assetcheck ./pkg/tooling/refs ./tools/gameschema ./internal/repocheck` covers `Parse`/`Encode` byte-for-byte round-trip, every `Parse`, `NewTimelinePlayer` and `assetcheck` refusal with field paths, `keepWorld: true` continuity and exact matrix tracking (including under rotated non-uniformly scaled decomposable parent chains and moving authored parents), `keepWorld: false` snapping with `pos`/`euler`, `hold` vs non-`hold` return to other tracks, back-to-back and delayed handoffs, forward/backward `Seek` matching stepped playback on both `scene3d.Node` and `SceneDoc`, chaining with `move3d`/`animation`/another `parent` track, downstream `aim`/`ik`/camera `shot` following carried objects, `CutsceneObjects` scanning, schema checks, and software GPU golden renders of the #3246 repro at 0.5s, 1.5s and 2.5s.

## Consequences

- Benefits: portable text-authored pick-up, carry, handoff and drop in 3D timelines; exact deterministic `Seek` and `Reset`; zero mutation of the authored scene graph; full `game check`, `tooling/refs` and JSON Schema coverage.
- Costs: `keepWorld` offsets and `hold` release poses reflect cutscene-driven transforms computed at `NewTimelinePlayer`; external game code moving a parent or child before a clip starts does not retroactively re-capture the offset (though live carrier movement during the clip is followed via `parentWorld(t)`).
