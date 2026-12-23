# Agent Note: Paired two-character animations read from glTF extras and played on one clock

Status: implemented

## Problem

Handshakes, hugs, takedowns and lifts play two clips of one length together, with the second character snapped to a fixed root offset from the first. `anim3d` had no way to describe such a pair or to play it: glTF extras carried only `events` / `nsgo_events`, and the only cross-clip sync was foot-phase sync inside a blend space. Tools that bake pairs (Kiln's `kiln clip pair`) had to write the alignment to a sidecar each game parsed itself, and each game hand-rolled starting both animators on one step (#4252).

## Decision

- `animations[i].extras.nsgo_pair` is `{role, partner, offset: {translation, rotation}}` (`pkg/anim3d/pair.go`). `role` and `partner` are required; `offset` is optional on each clip, and so are its parts (zero translation, identity rotation). The rotation is normalized on load and a zero quaternion is refused. Unknown and repeated keys are refused with a located `*loaderr.Error`, like the events loader; absent and non-object extras are ignored.
- `ClipFromGLTF` reads it into `Clip.Pair` next to `Clip.Events`; `LoadPairsFromGLTFExtras` reads a whole document. Neither checks the partner: a pair's two clips may come from different files, so cross-clip rules live in `NewClipPair`, which `Library.Pair` calls with either clip's name.
- `NewClipPair` requires opposite roles, partners naming each other, positive lengths within 1 ms of each other (exporter rounding), and, when both clips state an offset, offsets equal within 1e-4. Either clip may state it alone; neither means identity. `ClipPair` keeps its fields unexported so a `PairPlayer` never sees an unvalidated pair.
- `PairPlayer` owns one clock for both clips: `Start` / `StartFrom` start both on the same step, `Update` advances by `dt * speed`, and `SetSpeed`, `Pause`, `Resume` and `Seek` act on that clock, so the clips cannot drift. Its length is the longer clip, and each clip samples clamped to its own end.
- Events collect over the pair's clock and length for both clips and go to two dispatchers (`EventsA`, `EventsB`), so an event authored at one time in both clips fires once per character on the same step. They fire after the pose is updated, A's first. Ranged events pair their edges like `StateMachine`: an `EventEnd` whose `EventBegin` was not delivered is dropped, and `Start` / `Seek` end an open range at weight 0, so a hitbox or grab window never stays open after a restart.
- `BindPlayers` drives two glTF `Player`s by pausing them, setting their loop mode to `LoopOnce` (a `Player` loops by default, which would wrap the pair's end back to 0) and seeking them to the pair's time on every Start, Update and Seek. The `Player` keeps its exact STEP / CUBICSPLINE evaluation and skin matrices while its own `Step` stays a no-op.
- `StartFrom(worldA, fromB, steps)` blends B's world transform toward `worldA * offset` over `steps` playing updates (lerp, slerp) and lands on it exactly.
- `Retarget` copies a clip's pairing unchanged; the offset is not rescaled with the root.

## Alternatives considered

- **A pair sidecar file next to the model** — rejected: the issue's point is that tools write the alignment into the glTF next to the events, and a sidecar is what every game had to parse itself before.
- **Require the offset on both clips** — rejected: exporters writing it once would fail to load for no gain; when both write it they must still agree.
- **Validate partners inside `LoadPairsFromGLTFExtras`** — rejected: pairs split across files (two clip packs) would be refused; `NewClipPair` sees both clips wherever they came from.
- **Lock B to A's normalized time (`tB = tA / durA * durB`)** — rejected: with lengths differing by rounding, an event authored at one time in both clips could fire one step apart; one clock in seconds keeps them on the same step.
- **Make each side a `PoseSampler` for a `StateMachine` state** — rejected: two state machines each calling `Update` would advance the shared clock twice per step; the player exposes poses and drives `Player`s instead.

## Consequences

- **Benefits**: exporters write one documented object per animation; games get placement, a locked clock, per-character events and optional blend-in from one type, and `Player`s keep exact glTF evaluation.
- **Costs and known limits**: a bound `Player` is taken over (paused, loop off) until the caller plays it again. Root motion inside the clips plays relative to the placed transforms; extracting it is left to `ExtractRootMotion` per clip. Retargeting characters of different sizes leaves the offset at the source scale. Earlier engine versions ignore `nsgo_pair` as an unrelated extras key.

## Verification

- `pkg/anim3d/pair_test.go`: `TestLoadPairsFromGLTFExtras` (role, partner and offset load intact through both loaders, defaults and normalization), `TestLoadPairsFromGLTFExtrasRefusesMalformed` (field, problem and line for each refusal), `TestNewClipPairValidates`, `TestPairPlayerPlacesAndLocksBothCharacters` (B at `worldA * offset` within 1e-4 by matrix product; pair and both bound `Player`s report the same normalized time on every step through speed changes, a pause, speed 0 and reverse), `TestPairPlayerFiresSharedEventsOnTheSameStep` (once per character, same step, also per loop), `TestPairPlayerPairsRangedEventEdges`, `TestPairPlayerBlendsBIntoPlace`, `TestPairPlayerBindPlayersRefusesMismatch`, `TestRetargetKeepsPairing`.
- `internal/repocheck` `TestFormatsPage` loads the `anim3d#pair` example on the File Formats page and checks an unknown key is refused.
