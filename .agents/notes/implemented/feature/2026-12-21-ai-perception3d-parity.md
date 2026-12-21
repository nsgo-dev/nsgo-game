# Agent Note: 3D perception parity with vertical FOV, acoustic occlusion, multi-point LOS, damage/touch, prediction, and squad sharing

Status: implemented

## Problem

AI perception in `pkg/ai`, `pkg/ai/internal/sense`, and `pkg/ai/perception3d` had four gaps for 3D stealth and tactical games (#4388), extending the initial perception architecture in [ai-perception](./2026-11-25-ai-perception.md):

1. `ai.SightConfig` and `sense.Sight.inView` only supported a symmetric circular cone, so agents could not separate horizontal yaw FOV from vertical pitch bounds (e.g., 120° horizontal × 60° vertical) and could not reject targets directly overhead or below inside a wide horizontal cone.
2. `sense.hear` checked Euclidean distance only, with no wall occlusion or material attenuation hook.
3. `perception3d.PhysicsLineOfSight` cast a single ray to `Target.Pos` without observer/target collider exclusions or multi-point target probes (head, chest, feet) over waist-high cover.
4. `ai.Sense` only had `SenseSight` and `SenseHearing`—lacking incoming damage (`SenseDamage`), physical contact/proximity (`SenseTouch`), last-known-position velocity extrapolation (`Memory.PredictedPos`), and squad alert propagation (`ShareStimuli`).

## Decision

All six capabilities live in the shared float64 `pkg/ai/internal/sense` engine and are surfaced through additive APIs on Stable `pkg/ai` and Experimental `pkg/ai/perception3d`, preserving existing signatures and zero-value behavior.

### Separate horizontal and vertical FOV

- `ai.SightConfig.VerticalHalfAngle` (ignored in 2D) switches `sense.Sight.inView` from a symmetric dot-product cone (`VerticalHalfAngle == 0`) to separate azimuth-elevation bounds when positive (`VerticalHalfAngle < 0` or `NaN` disables the primary cone).
- `perception3d.Perception.Up` defines the agent's local up hint (defaulting to `+Y`). Per step, `sense.BuildBasis` builds a deterministic orthonormal frame `(fwd, right, orthoUp)` with a collinearity fallback when `Forward` is parallel to `Up`, avoiding gimbal singularities and avoiding trig/sqrt calls per target (`y² <= dsq * sin²(vHalf)` and `z² >= (z²+x²) * cos²(hHalf)`).

### Acoustic occlusion and attenuation

- `SoundOcclusion` on `perception3d.System` and `ai.PerceptionSystem` returns a transmission factor clamped to `[0, 1]` (non-finite or non-positive blocks the sound). `sense.hear` short-circuits on unoccluded `dist > reach` before calling the hook, then scales `reach *= trans`.
- `perception3d.PhysicsSoundOcclusion` and `PhysicsSoundOcclusionWithConfig` cast `physics3d.World.RaycastLayer` and multiply per-hit (or `HitTransmission`-callback) attenuation factors while optionally ignoring trigger bodies and excluded body IDs.

### Multi-point LOS and self/target body exclusion

- `perception3d.PhysicsLineOfSight(w, layers)` keeps its signature intact (adding nil-world safety) so callers such as `pkg/ai/tactical3d` stay compatible.
- `Target.SampleOffsets` (falling back to `System.SampleOffsets`) probes multiple world-space offsets relative to `Target.Pos`: the spatial hash expands query radii by `maxOffsetLen`, FOV checks succeed if any probe is in view, and LOS checks probe only in-view offsets until the first unobstructed hit while counting one budget unit per `(agent, target)` pair.
- `Perception.BodyID`, `Target.BodyID`, `LOSQuery`, `LineOfSightContext`, and `PhysicsLineOfSightContext` pass observer/target body IDs to `physics3d.World.RaycastFirstLayerFilter` so observer and target colliders are excluded even when all bodies share one physics layer; `PhysicsLineOfSightWithOptions` provides static body exclusions and offsets on a plain `LineOfSight`.

### Damage, touch, velocity prediction, and squad sharing

- `ai.SenseDamage` / `ai.SenseTouch`, `DamageConfig` / `TouchConfig`, and `PostDamage` / `PostTouch` follow the same deterministic per-step ordering and "sight always wins over non-visual senses" invariant as hearing. Zero `DamageConfig` accepts positive hostile damage at strength 1; zero `TouchConfig` accepts targeted (`Observer == Self`) hostile touches while disabling broadcast proximity until `TouchConfig.Range > 0`.
- `Memory.PredictedPos(horizon time.Duration)` extrapolates `Pos + Vel * (max(Age, 0) + max(horizon, 0)).Seconds()` in float64, guarding zero/non-finite velocity and float32 overflow by returning `Pos`.
- `ShareStimuli` and `ShareStimuliFrom` take `ai.ShareConfig` (configurable `Radius`, `Delay`, `StrengthScale`, `MinStrength`, `OnlyVisible`, `Attitudes`, and optional `*ai.Squad`). Outbound shares are snapshotted across all senders before any receiver is mutated so a single call never cascades across multiple hops; both immediate and delayed shares preserve source age (including transit time) and compare scaled base strength on equal-age identical memories to prevent echo loops, base inflation, and stale overwrites; delayed shares advance in `Engine.Step` and are dropped on `Remove`.

## Alternatives considered

- **Pyramidal frustum (`|y| <= z * tan(vHalf)`) instead of azimuth-elevation bounds** — Strongest argument: matches a perspective camera's flat near/far projection planes. Rejected because `tan(vHalf)` and `z > 0` break down for wide horizontal FOVs (`HalfAngle >= π/2`, e.g., 200°–240° stealth vision cones), whereas azimuth-elevation (`y² <= dsq * sin²(vHalf)`) handles every `HalfAngle` up to `π` with zero divisions or square roots.
- **Changing `perception3d.LineOfSight` / `PhysicsLineOfSight` signature in place** — Strongest argument: one LOS callback type instead of `LineOfSight` plus `LineOfSightContext`. Rejected because `pkg/ai/tactical3d.LOSFunc` aliases `func(from, to math3d.Vec3) bool` specifically so `perception3d.PhysicsLineOfSight` plugs directly into `tactical3d.LOSTest.LOS` without a wrapper or importing `perception3d`; keeping `LineOfSight` intact and adding `LineOfSightContext` preserves that zero-conversion contract.
- **Counting each multi-point sample ray as a separate `Budget` unit** — Strongest argument: bounds raw raycasts strictly by `Budget`. Rejected because splitting one target's probes across multiple steps breaks the `(agent, target)` round-robin key cursor and the `Candidates == Checks + Deferred` invariant; callers choose a small fixed probe count (typically 2–3 points: feet/chest/head).
- **Resetting receiver `Age` to 0 on every immediate `ShareStimuli`** — Strongest argument: simpler state update matching hearing/damage. Rejected because calling `ShareStimuli` every tick in a game loop would bounce stale memories back and forth between squadmates and prevent them from ever reaching `ForgetAfter`.

## Consequences

- **Benefits**: 3D agents support realistic asymmetric horizontal/vertical frustums, wall-muffled footsteps, peeking over waist-high cover with same-layer colliders, instant damage/touch reactions, fleeing-target extrapolation, and deterministic delayed squad alerts; 2D `ai.PerceptionSystem` gains parity on occlusion, damage, touch, prediction, and squad sharing.
- **Costs and known limits**: Multi-point `SampleOffsets` multiply worst-case rays per budgeted candidate by `len(SampleOffsets)` when all probes are blocked. `PhysicsSoundOcclusion` treats each `RaycastLayer` hit as an attenuation event and does not model wave diffraction around corners (revisit if portal/navmesh acoustic propagation is added). `PredictedPos` is linear ballistic extrapolation and does not clamp against navmesh or physics geometry.

## Verification

- `pkg/ai/perception3d/perception3d_test.go`: `TestSeparateVerticalFOV` (asymmetric frustum, overhead/below rejection, wide horizontal FOV, rolled `Up`, gimbal lock, invalid values), `TestAcousticOcclusionAndAttenuation` (multi-wall `PhysicsSoundOcclusion`, trigger ignoring, per-material `HitTransmission`, `ExcludeBodies`, NaN/out-of-range clamping), `TestMultiPointLOSAndBodyExclusions` (waist-high cover peeking with same-layer observer/target colliders, full cover rejection, spatial grid + offsets, `PhysicsLineOfSightWithOptions`, nil-world safety), `TestDamageAndTouchSenses`, `TestMemoryPredictedPos`, `TestShareStimuliImmediateDelayedAndSquad`, and `TestParityFeaturesDeterminism`.
- `pkg/ai/perception_test.go`: `TestPerceptionDamageTouchPredictedPosOcclusionAndShare` verifies 2D parity and `VerticalHalfAngle` isolation.
- Run `go tool nsgo check ./pkg/ai/...`, `go tool nsgo test ./pkg/ai/... ./pkg/tooling/gamedebug/categories -- -race`, `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./pkg/ai/...`, `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, and the note verification scripts.
