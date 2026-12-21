# Agent Note: `flow`, `dialogue` and `quest` save parts without `pkg/save`, and `savepart` promoted to stable

Status: implemented

## Problem

[Headless gameplay packages decoupled from NSGo](2026-12-14-headless-gameplay-packages-nsgo-free.md) gave `stats`, `inventory` and `ability` NSGo-free `SavePart` methods by returning `savepart.Part`, and told server code to use NSGo-free peers of stable packages that take NSGo types. The gameplay packages above them had no such peer (issue #4194): `pkg/flow` (`Machine.SavePart`, `EventRunner.SavePart`), `pkg/dialogue` (`Runner.SavePart`) and `pkg/quest` (`Log.SavePart`, `Log.SavePartContent`) returned `save.Part` built with `save.StagedFuncPart`, so they imported `pkg/save`, which links `nsgo/core` and, through `pkg/sound`, `nsgo/audio`. `pkg/battle` and `pkg/quest` import `pkg/flow`, so all four packages linked 21 NSGo packages, and a server running state machines, event pages, quests, dialogue state or battles linked the UI runtime.

`flow` and `dialogue` are stable, so their `SavePart` return types cannot change without a deprecation cycle, and a stable package may import only stable packages, which `pkg/save/savepart` was not.

## Decision

The change is the first of two stages.

- `pkg/save/savepart` is stable. Its API mirrors the stable `save.Part`, `StagedPart`, `Resetter`, `FuncPart` and `StagedFuncPart` with identical method sets, and it imports only `encoding/json`. Promoting it lets the stable `flow` and `dialogue` import it.
- `flow.Machine.Part`, `flow.EventRunner.Part` and `dialogue.Runner.Part` return a `savepart.Part` built with `savepart.StagedFuncPart` and the snapshot, validate and reset closures `SavePart` used. `SavePart` keeps its `save.Part` signature, returns `Part()` (a `savepart.Part` value satisfies `save.Part` structurally), and carries a `Deprecated:` notice. In-repo callers and the guides register `Part`.
- `quest` is experimental, so `Log.SavePart` and `Log.SavePartContent` return `savepart.Part` directly and `pkg/quest/save.go` no longer imports `pkg/save`, the same change the earlier note made for `inventory`.
- `internal/repocheck/headless_deps_test.go` guards `./pkg/expr`, `./pkg/loot` and `./pkg/rpgdata`, which were NSGo-free but unguarded.

Stage 2 (issue #4255), after at least one minor release as `docs/public/en/stability.md` requires, removes the deprecated `flow` and `dialogue` `SavePart` methods. Neither package then imports `pkg/save`, and `./pkg/flow`, `./pkg/dialogue`, `./pkg/quest` and `./pkg/battle` join `headlessPackages`. Until then those four packages still link NSGo through the deprecated methods, and `docs/public/en/gameserver.md` says so.

## Alternatives considered

- **Change `flow` and `dialogue` `SavePart` to return `savepart.Part` now, as `inventory` did** — It removes the NSGo link in one step, and most callers, which pass the result straight to `save.Game.Register`, compile unchanged. It is rejected because both packages are stable: a method value of type `func() save.Part` or an interface such as `interface{ SavePart() save.Part }` breaks, and `tools/apidiffcheck` rejects an incompatible change to a stable package whose old form was not deprecated in the previous release.
- **Make `save.Part` and its companions aliases of the `savepart` types** — It would let `pkg/save` drop its adapter duplicates. It is rejected for this issue because it does not remove the dependency: `flow` and `dialogue` name `save.Part` in their `SavePart` signatures, so they import `pkg/save` regardless of what that type resolves to, and apidiff compares named types by package path, so the switch is not provably compatible.
- **Make `save.FuncPart` and `save.StagedFuncPart` delegate to `savepart`** — It removes the adapter code duplicated in `pkg/save/game.go`. It is left out because it changes nothing about which packages link NSGo and changes `pkg/save`'s panic messages, so it belongs to its own change.

## Consequences

- **Benefits**: game code can register `flow`, `dialogue` and `quest` state with `save.Game` through APIs that survive stage 2, `quest/save.go` no longer imports `pkg/save`, and `expr`, `loot` and `rpgdata` cannot regain an NSGo dependency unnoticed.
- **Costs and known limits**: `pkg/flow`, `pkg/dialogue`, `pkg/quest` and `pkg/battle` still link NSGo until stage 2 removes the deprecated methods. `savepart` is now bound by the stable policy, so its API can only grow. The methods have two names during the deprecation window. A change to the closures must be made once, in `Part`, because `SavePart` only forwards to it.

## Verification

`go list -deps ./pkg/expr ./pkg/loot ./pkg/rpgdata ./pkg/save/savepart | grep -c 'nsgo-dev/nsgo/'` prints 0, and `TestHeadlessPackagesDoNotDependOnNSGo` enforces it. `TestStabilityTable` accepts `flow` and `dialogue` importing the stable `savepart`. `TestMachinePartRoundTripsThroughGame` and `TestRunnerPartRoundTripsThroughGame` round-trip both `Part` and the deprecated `SavePart` through `save.Game`, including the reset on a slot without the part. After stage 2, `go list -deps ./pkg/battle ./pkg/quest ./pkg/flow ./pkg/dialogue | grep -c 'nsgo-dev/nsgo/'` must print 0.
