# Agent Note: The ragdoll cutscene track format is reserved before its runtime

Status: implemented

## Problem

#3270 asks for a `ragdoll` timeline track that hands a 3D object tree to a physics simulation and seeks deterministically. The simulation, the `ragdoll3d` scene component and seekable playback are large and land separately. Until the kind is built in, a game could register its own `ragdoll` custom kind with a different clip shape, and files written against it would break when the built-in kind arrives. A reserved kind that loads and then plays as nothing would be worse: a cutscene would pass `Parse` and silently skip the ragdoll.

## Decision

`cutscene.TrackRagdoll` (`"ragdoll"`) is a built-in kind in `builtinTrackKinds`, so `RegisterTrackKind` refuses the name. `Clip.Velocity` (`velocity: [x, y, z]`, flow form, m/s) is the one ragdoll-specific clip field.

`Parse` checks a ragdoll track like the other 3D-only kinds (`checkRagdollTrack`, `checkRagdollClip` in `pkg/cutscene/format.go`):

- The track needs a non-blank `target`, the root of the ragdoll hierarchy.
- It joins the cutscene's 2D/3D dimension check, as `ik`, `aim` and `splineik` do, so a ragdoll track in a cutscene with 2D actions is refused whichever comes first.
- A clip keeps only timing, `velocity`, `easeIn`, `easeOut`, `easing` and `hold`; every field of another kind, including 2D and 3D camera and actor fields, `crossfade`, `targetPos`, `pole`, `axis` and a clip `target`, is refused, and `easeIn + easeOut` must fit the clip.
- `velocity` must be finite and is refused on every other kind: `hasExtendedClipFields` covers camera, actor, dialogue, sound, music and activation clips, and the animation, control, ik, aim, splineik and custom clip checks name it explicitly.

`NewTimelinePlayer` counts a ragdoll track as 3D (`cutsceneHasDimensions`), reports it in the 2D-scene and pre-version-4 errors, and otherwise refuses it with `ragdoll tracks cannot be played yet` until the runtime lands. The published `cutscene.v2.json` schema carries `velocity` and lists the kind.

## Alternatives considered

- **Accept the track in the player and do nothing** — keeps such files playable while the runtime is built, but a cutscene would silently lose its ragdoll beat, the kind of quiet no-op the format rules exist to prevent.
- **Wait and add the kind with the runtime** — no half-finished surface, but leaves the name open to a conflicting custom registration and blocks editor and schema work on the format.
- **Put `velocity` under `custom:`** — no new `Clip` field, but `custom:` belongs to registered kinds and would skip the finite and foreign-field checks built-in kinds get.

## Consequences

- **Benefits**: ragdoll cutscene files have one documented, schema-checked shape now; nothing loads into a player that would ignore it.
- **Costs and known limits**: a ragdoll track cannot be played until #3270's runtime lands, at which point the refusal in `init3D` (`pkg/cutscene/timeline3d.go`) is replaced by the real track. `game check` does not yet verify that `target` exists in the scene or carries a ragdoll.

## Verification

`go tool nsgo test -run Ragdoll ./pkg/cutscene/` covers the round trip of `velocity` in flow form, each refusal above, `velocity` on other kinds, and the player's refusal and 2D-scene error (`pkg/cutscene/ragdoll_format_test.go`).
