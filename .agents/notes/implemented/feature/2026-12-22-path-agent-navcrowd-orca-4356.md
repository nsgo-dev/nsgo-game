# Agent Note: Upgrade 2D path_agent with ai.NavCrowd ORCA local avoidance, navigation filters/costs, and link/unreachable events

Status: implemented

## Problem

Although `pkg/ai` already provides deterministic 2D RVO2/ORCA crowd simulation (`ai.NavCrowd`, [2D and 3D NavCrowd](2026-12-01-navmesh-crowd-orca.md)) and `pkg/sceneformat` provides dynamic `TiledNavMesh2D` and `nav_obstacle2d` ([2D scene dynamic nav_obstacle2d and EnterCost](2026-12-22-nav-obstacle2d-enter-cost-4355.md)), the built-in 2D `path_agent` controller ([input-driven controller components](2026-12-02-scene-controller-behaviors-1752.md)) still created an isolated `pathfind.NavAgent` per object with hardcoded `Radius: 0.5`, `Filter: nil`, and `OnLink: nil`, stepped each agent independently, only attached to `NavMesh2D`, and exposed only `arrived`. Multiple `path_agent` units walked through one another, ignored avoidance-enabled `nav_obstacle2d` components and `TiledNavMesh2D`, could not filter terrain areas or flags, and emitted no events on unreachable goals or `nav_link` crossings (issue #4356).

## Decision

Manage all active 2D `path_agent` instances on a `BuiltScene` through a single scene-owned `*ai.NavCrowd` (`BuiltScene.NavCrowd2D()`) stepped once per frame inside `stepControllers`, extending `pkg/ai/navcrowd.go` minimally for mixed-avoidance crowds and adding crowd orchestration in `pkg/sceneformat/path_agent_crowd.go`.

### `pkg/ai.NavCrowd` extensions

- **`NavCrowdAgentOptions.DisableAvoidance`**: lets agents with `avoidanceEnabled: false` remain inside `NavCrowd`'s budgeted `NavAgentGroup` while excluding them from the ORCA neighbor spatial hash, boundary extraction, and post-move surface separation, preserving zero steady-state heap allocations per step.
- **Stationary velocity hold**: when `NavCrowdAgentOptions.Stationary` is true (and the agent is not mid-link), `NavCrowd.Step` zeros the agent's velocity immediately so toggling `setStationary(true)` mid-walk halts without deceleration drift.
- **`InvalidateBoundaries` / `InvalidateAgentBoundary`**: forces local navmesh boundary re-collection on the next step even if a newly attached mesh (`SetMesh` / `SetTiledMesh`) happens to share the previous mesh's `Revision()`.

### `PathAgentComponent` schema, validation, and runtime contracts

- **Backwards-compatible optional fields**: `maxAcceleration`, `radius`, `stoppingDistance`, `arrivalRadius`, `avoidanceEnabled` (default `false` so existing scenes keep identical non-avoiding movement), `avoidanceLayer`, `avoidanceMask`, `avoidancePriority`, `stationary`, `includeFlags`, `excludeFlags`, `areaCosts`, and `areaEnterCosts`.
- **Navigation filter semantics**: when any filter/cost field is set, `NavFilter` starts from `pathfind.DefaultNavFilter()` so `NavFlagDisabled` stays excluded, overrides `IncludeFlags` when `includeFlags != 0`, ORs `excludeFlags` into `ExcludeFlags`, and resolves `areaCosts` / `areaEnterCosts` keys from either decimal area IDs (`"0"`..`"255"`) or canonical area names (`default`, `road`, `grass`, `mud`, `water`, `door`, `hazard`, `jump`, `climb`, `teleport`). Duplicate area mappings, negative/non-finite numbers, float32 overflows, out-of-range uint32 bitmasks, and unknown fields are rejected in both `ComponentRegistry` (`ParseWith` with line/column) and `Build` / `Instantiate` / `NewInstancePool` (wrapped in `*FieldError` with exact YAML path).
- **Single-crowd stepping and mesh tracking**: `stepControllers` runs locomotion controllers (1–4), then calls `stepPathAgents(dt)` once to reconcile membership, sync external object movement, update static ORCA segments from active avoidance-enabled `nav_obstacle2d` objects (box, circle, and margin-inflated polygon), call `s.navCrowd2D.Step(dt)`, sync transforms/physics, and emit events before running sensing controllers (6–7). `ensureAgent` prefers `BuiltScene.TiledNavMesh2D` over `BuiltScene.NavMesh2D` and migrates existing agents automatically via `SetTiledMesh` + `InvalidateAgentBoundary` if a `nav_obstacle2d` lazily initializes `TiledNavMesh2D`.
- **Events & handlers**:
  - `path_agent.unreachable` (`PathAgentUnreachableEvent`) fires once per unreachable request (including immediate off-mesh rejection in `SetTarget` and mid-walk dynamic obstacle closure), suppressing per-frame spam and repeated identical `moveTo` calls until the target or mesh revision changes or the agent becomes reachable again.
  - `path_agent.link_entered` (`PathAgentLinkEnteredEvent` with `ObjectID`, `LinkID`, `Area`, `Flags`, `UserData`, `Start`, `End`, `OffMesh`) is queued from `NavAgentConfig.OnLink` (catching both multi-step and single-step links) and emitted after `NavCrowd.Step` completes so user handlers cannot mutate the crowd mid-step.
  - `path_agent.setAvoidance(enabled)` and `path_agent.setStationary(stationary)` handlers plus `BuiltScene.PathAgentSetAvoidance` and `BuiltScene.PathAgentSetStationary` update crowd options live.
- **Lifecycle**: `Free` / `freeNow`, `InstancePool.Free`, `enabled: false` / `setEnabled(false)` (including `on_screen` connections), and inactive `DataLayer` objects (`!bo.Active()`) detach agents from `s.navCrowd2D` so inactive or freed objects never ghost-block live agents; `InstancePool` compiles and recycles `path_agent` prefabs cleanly.

Related notes: [2D and 3D NavCrowd](2026-12-01-navmesh-crowd-orca.md), [input-driven controller components](2026-12-02-scene-controller-behaviors-1752.md), [2D scene dynamic nav_obstacle2d and EnterCost](2026-12-22-nav-obstacle2d-enter-cost-4355.md).

## Alternatives considered

- **Running `avoidanceEnabled: false` agents outside `NavCrowd` via per-agent `NavAgent.Step`**: would avoid adding `DisableAvoidance` to `ai.NavCrowdAgentOptions`, but would split scene agents across two stepping/replanning paths and bypass shared budgeted replanning when a scene mixes avoiding and non-avoiding agents. Adding `DisableAvoidance` keeps one crowd and one `Step` path while maintaining zero allocations.
- **Polling `agent.TraversingLink()` after `NavCrowd.Step` instead of wiring `NavAgentConfig.OnLink`**: simpler at first glance, but misses short or high-speed off-mesh links (such as teleporters) that both start and finish within a single fixed step. Queueing events inside `OnLink` and flushing them after `NavCrowd.Step` catches every crossing without mid-step re-entrancy.
- **Emitting `unreachable` only on `prevState != NavAgentUnreachable` transitions inside `stepPathAgents`**: misses targets rejected synchronously inside `NavAgent.SetTarget` (off-mesh or filtered-out destinations), where `prevState` is already `NavAgentUnreachable` before the next `Step`. Tracking `unreachableEmitted` plus target/mesh revision handles both synchronous and replan-time unreachability without spamming.

## Consequences

- **Benefits**: 2D scenes gain full ORCA crowd avoidance, layer/mask/priority/stationary controls, static avoidance against `nav_obstacle2d`, per-agent navmesh filtering and area/entry costs, link traversal notifications, non-spamming unreachable events, lazy `TiledNavMesh2D` migration, and pooled `path_agent` lifecycles with full JSON Schema validation and backwards compatibility.
- **Costs**: `BuiltScene` carries a lazily allocated `*ai.NavCrowd` and small reusable scratch slices when `path_agent` components exist; scenes with `path_agent` + `nav_obstacle2d` rebuild static obstacle segment slices from tracked obstacles before each crowd step (O(active obstacles)).
- **Verification**: Verified via `pkg/ai/navcrowd_test.go`, `pkg/sceneformat/path_agent_crowd_test.go`, `pkg/sceneformat/controller_behaviors_test.go`, `go tool nsgo check`, `go tool nsgo test -- -race`, `go run ./tools/gameschema -check`, and `GOOS=js GOARCH=wasm go build`.
