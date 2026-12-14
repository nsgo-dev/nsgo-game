# Agent Note: Targeted slot addition and merge veto in inventory.Container

Status: implemented

## Problem

`inventory.Container.Add` and `AddWithData` always top up every existing stack of the same item and `StackData` in slot order before filling empty slots. Games that keep per-stack metadata outside `StackData` (such as soulbound or tradable flags stored in a parallel slice or table) cannot prevent `Add` from merging incompatible stacks together, nor place an incoming stack directly into a chosen slot without allocating a one-slot scratch container and calling `SplitTo` (#3910).

## Decision

`pkg/inventory/container.go` adds two complementary surfaces while leaving `Add`, `AddWithData`, `AddAll`, `AddAllWithData`, `Room` and `RoomWithData` unchanged in signature and behavior:

- `Container.AddAt(slot int, item string, count int, data StackData) (remaining int, err error)` validates the slot index, item, count and per-stack data (applying declared defaults), then places up to `MaxStack` into `slot` alone without reading or modifying any other slot. An empty slot takes `min(count, max)`; a slot holding the same item and equal resolved `Data` tops up by `min(count, max-s.Count)` and returns `(count, nil)` when already full; a slot holding a different item or different `Data` returns `(count, ErrSlotOccupied)` leaving the container unchanged.
- `AddOptions{Data StackData, CanMerge func(slot int, existing Stack) bool}` configures `Container.AddWithOptions`, `Container.AddAllWithOptions` and `Container.RoomWithOptions`. `CanMerge` runs only on non-empty slots whose item and resolved `Data` already match and whose count is below `MaxStack`, receiving a cloned `Stack` so mutations inside the predicate cannot corrupt stored `StackData`. Returning `false` skips merging into that slot; remaining items continue trying later compatible slots and then empty slots.
- `AddAllWithOptions` evaluates `CanMerge` at most once per compatible non-full slot before committing any mutation, preserving all-or-nothing atomicity and agreeing with `RoomWithOptions`. When `CanMerge` is `nil`, the existing zero-allocation fast path runs unchanged.

## Alternatives considered

- Adding a `TargetSlot *int` or negative-sentinel `Slot int` field to `AddOptions` instead of `AddAt`: rejected because Go's zero value `0` is a valid slot index, making a struct field either error-prone or pointer-allocated, and because single-slot placement needs `ErrSlotOccupied` reporting when the target holds an incompatible stack rather than silently spilling or returning zero-error overflow.
- Passing `CanMerge` as a variadic functional option (`Add(item, count, ...AddOption)`): rejected because changing `Add`'s signature or adding closure options diverges from the repository's plain `*Options` struct convention and risks allocating on the hot `Add` path.
- Calling `CanMerge` on empty slots as well to block slot placement: rejected because the issue's scope is vetoing merges into existing stacks; callers that need explicit slot selection use `AddAt`.

## Consequences

- **Benefits**: Callers can place stacks into exact slots without scratch containers, prevent merges based on external per-stack state, and query exact capacity (`RoomWithOptions`) or perform atomic additions (`AddAllWithOptions`) under the same merge predicate. Existing `Add*` and `Room*` callers see zero behavior or allocation changes.
- **Costs**: `Container` gains one options type and four methods (`AddAt`, `AddWithOptions`, `AddAllWithOptions`, `RoomWithOptions`). `AddAllWithOptions` allocates a small slot-index slice only when `CanMerge` is non-nil and at least one compatible stack accepts merging.
- **Testing**: `TestAddAtPlacesIntoTargetSlotOnly`, `TestAddAtWithStackData`, `TestAddWithOptionsCanMergeVeto`, `TestAddWithOptionsCanMergeContract`, and `TestAddAllWithOptionsAndRoomWithOptions` in `pkg/inventory/container_test.go` cover slot isolation, `StackData` defaults and aliasing, error atomicity, `CanMerge` invocation filtering and single-evaluation in `AddAllWithOptions`, and `RoomWithOptions` agreement.
