# Agent Note: Runtime StateTree compiler and executor

Status: implemented

## Problem

`pkg/ai/statetree.go` already parsed, validated, and canonically encoded version 1 `*.statetree.yaml` documents (`StateTreeDoc`), including `testdata/statetree/boss.statetree.yaml`, as recorded in [YAML AI state trees](2026-11-28-ai-statetree.md). However, no compiler or runtime executor existed anywhere in the repository, so authored state trees could not be stepped, driven by events, embedded in behavior trees, or snapshotted mid-execution.

## Decision

`pkg/ai/statetree_runtime.go` adds `BuildStateTree` and `BuildStateTreeFS`, which validate a `*StateTreeDoc`, seed unset declared blackboard defaults, resolve `${param}` references in enter/transition conditions and task `params`, bind `BTBindings.Actions` factories (passing `Blackboard`, `Stream`, and resolved `BTParams`), and compile a deterministic `*StateTree`.

### Execution contract

- `*StateTree` satisfies `ai.Node` (`Tick(dt)`, `Reset()`) and exposes `SendEvent(name)`, `ActiveStates()`, `Status()`, `Name()`, `Blackboard()`, and `ResetCooldowns()`. All task nodes are adopted into the tree's `btClockState` so `Cooldown` decorators inside tasks advance monotonically even while their owning state is inactive.
- Initial entry on the first `Tick` selects the first root state whose enter conditions pass and whose child hierarchy can be entered; if none can be entered, the tree terminates with `StatusFailure`. Once a tree terminates via `succeed`, `fail`, or failed initial entry, subsequent `Tick` calls return that terminal `Status` until `Reset()`.
- Child selection honors `first` (default), `random` (drawing from `BTBindings.Stream` via `Intn` when multiple eligible children exist, or falling back deterministically to the first eligible child when `Stream` is nil), and `none` (entered only when targeted explicitly). Eligibility checks (`canEnterSubtree`) never consume from `Stream`, so unenterable transitions do not perturb RNG state.
- Active states tick their tasks root-to-leaf each `Tick` while not yet completed; `completeWhen: all` (default) succeeds once every task succeeds and fails as soon as any task fails (resetting remaining running tasks), while `completeWhen: any` completes as soon as any task finishes (resetting remaining running tasks). Already-completed states do not re-tick finished tasks while remaining active (for example during a delayed transition).
- Transitions resolve at most one state change per `Tick`: pending `Delay > 0` countdowns decrement first (becoming ready at 0), then triggers (`completed`, `succeeded`, `failed`, `condition`, `event`) on active states are evaluated (arming new `Delay > 0` entries without resetting already-pending ones). Ready transitions are ordered strictly by `(Priority desc, owning state depth desc, file order asc)` and the first whose target resolves and passes enter conditions executes.
- Shared ancestors are retained without resetting running tasks: given longest common prefix `lcp` between old and new chains and target depth `targetDepth`, `keepLen` is `lcp` when `restart` is false and `min(lcp, targetDepth)` when `restart` is true. States exited from `keepLen` upward reset their tasks and cancel their pending delayed transitions.
- Control targets resolve as: `next` to the owning state's next sibling, `parent` to the owning state's parent (or root re-selection on a root state), and `succeed`/`fail` to tree termination. `SendEvent` queues events consumed at the end of `Tick`.

### Snapshot and restore contract

- `StateTree.Snapshot()` and `StateTree.Restore(StateTreeSnapshot)` mirror [Behavior tree and finite state machine snapshots](2026-11-25-ai-bt-fsm-snapshot.md) (`StateTreeSnapshotVersion = 1`, `ErrInvalidStateTreeSnapshot`), recording lifecycle flags, `Status`, active state chain (with pointer `*Status` completion results so `StatusSuccess == 0` never disappears under `omitempty`), pending delayed transitions, queued events, and per-state task `BehaviorTreeSnapshot`s in deterministic pre-order.
- `Restore` validates lifecycle invariants (including no queued events on finished trees and no empty event names), structural state/task shapes, complete active parent-child chains (refusing chains truncated at an auto-selecting parent), task-status vs completion consistency, and pending delay bounds before transactionally restoring every task's `BehaviorTreeSnapshot` with rollback on failure, leaving `*StateTree` untouched on any error.
- `pkg/ai/bt_snapshot.go` also recognizes embedded `*StateTree` nodes (`kind: "state_tree"`, `BTNodeSnapshot.StateTree *StateTreeSnapshot`) with transactional rollback during `RestoreBehaviorTree`.

## Alternatives considered

### Lowering StateTreeDoc into behavior tree composites (`Selector` / `Parallel` / `Guard`)

Lowering directly into existing BT nodes would reuse `BTInspector` and `BehaviorTreeSnapshot` without a new runtime type. It was rejected because hierarchical state retention across sibling transitions (`phase_one/attack` -> `phase_one/reposition`), `restart: true` vs shared-ancestor retention, step-delayed transitions cancelled on state exit, and `SendEvent` priority arbitration across ancestor depths have fundamentally different execution invariants than BT's stateless root-down re-evaluation; emulating them via BT decorators would obscure transition priority and leak subtle reset bugs.

### Executing transitions immediately inside `SendEvent`

Handling `SendEvent` synchronously on the call site would make `ActiveStates()` update immediately after `SendEvent`. It was rejected because a state tree must arbitrate simultaneous `event`, `condition`, and completion triggers by `(Priority, depth, file order)` within a single deterministic simulation step (for instance `boss.statetree.yaml`'s `hp <= 50` at priority 10 beating `player_fled` at priority 0), and running task resets outside `Tick(dt)` breaks single-step determinism.

### Snapshotting only active states' task nodes

Omitting inactive states' tasks would shrink snapshots for large trees. It was rejected because `Cooldown` decorators inside inactive tasks retain monotonic remaining timers across state exits and `Reset()`, and snapshotting every compiled state's tasks provides strict shape validation parity with `BehaviorTreeSnapshot` so drifted state trees fail loudly on restore.

## Consequences

- **Benefits**: `*.statetree.yaml` documents (including `testdata/statetree/boss.statetree.yaml`) compile and run deterministically through `BTBindings`, interoperate with all existing BT action nodes and `Cooldown` tree clocks, and snapshot/restore mid-run identically to continuous stepping across YAML and JSON.
- **Costs and known limits**: Callers using `select: random` who require identical subsequent draws after restore must also snapshot and restore their caller-owned `*random.Stream` (matching `BehaviorTreeSnapshot`). The AI inspector overlay view for `StateTree` remains separate follow-up work.

## Verification

- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/ai/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/ai/... -- -race`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./internal/repocheck -- -run 'TestNoPrivateFindings|TestStabilityTable|TestFormatPackagesRunConformance'`
- `GOCACHE="$HOME/Library/Caches/go-build" go run ./tools/changelog check`
- `bun .agents/skills/write-notes-like-deepseek/scripts/verify-agent-note-tree.ts && bun .agents/skills/write-notes-like-deepseek/scripts/verify-agent-note-format.ts && bun .agents/skills/write-notes-like-deepseek/scripts/verify-archived-agent-notes.ts`
