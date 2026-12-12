# Agent Note: spatial.Hash lists a cell's items in the order they entered it

Status: implemented

## Problem

The flat open-addressed epoch hash in `pkg/spatial` (a235e542e, first released in v0.4.0) pushed each new node at the head of its cell's list, so `Query`, `QueryPoint`, `QueryCircle` and `QueryPairs` walked a cell newest first. The bucket slices it replaced appended, so earlier versions walked a cell in insertion order. The docs only promised "deterministic cell order", so the change shipped silently, and simulations that consume query results in order (first hit wins, target selection, collision resolution) played out differently after upgrading; orbit-academy-game's balance tests failed until it rebuilt its hashes from the highest index down (nsgo-dev/orbit-academy-game#70) (#3923).

## Decision

Within a cell, `Hash` lists items in the order they entered that cell: Insert order, with an item that `Update` moves to other cells appended after the items already there, and `Remove` keeping the order of the rest. The `Hash` doc comment states this together with the row-major cell order, and each query method points to it.

- `Hash.cellTail` is a `[]int32` parallel to `cellTable` holding each slot's last node; `addToCells` appends at it, `removeFromCells` moves it back to the previous node when it unlinks the last one, and `rehashCellTable` carries it to the new slot. Only Insert, Update, Remove and rehash touch it, so the query path reads the same 16-byte `cellSlot` as before and Clear stays O(1).
- `TestHashWithinCellOrderIsEntryOrder` pins the order through insert, removal of the head, middle and tail, in-place and cell-changing updates, table rehashes and Clear, for all four query methods.
- `Nearest` and `KNearest` already break distance ties by `spatialEntry.order`, so their results do not depend on the cell order.

## Alternatives considered

### Keep newest first and document it

It costs nothing at runtime, but it keeps the v0.4.0 break that games written against earlier versions and their replays did not expect, and newest first is the less obvious contract.

### A `tail` field in `cellSlot`

The simplest change, but the slot grows from 16 to 24 bytes and every cell lookup in a query touches more memory: `HashQuery1000` measured about 9% slower than the parallel array.

### A circular list whose slot stores the last node

It keeps the slot at 16 bytes without a second array, but every walk needs an extra end check and an extra load to reach the first node; `HashQuery1000` measured about 17% and `Nearest2000/hash` about 11% slower than the original.

## Consequences

- Games that consume query results in order behave as they did before v0.4.0 again, and differently from v0.4.0 through v0.5.4. The bucket slices before v0.4.0 swap-removed, so after a `Remove` they moved a cell's last item into the gap; the order now stays put, which matches them only for hashes rebuilt or filled without removals. Workarounds that reversed insertion to recover the old order, such as orbit-academy-game#70, reverse it again and must be removed.
- Insert and Remove touch one more `int32` per cell, and each rehash allocates one more array; steady-state frames still allocate nothing.
- `Nearest2000/hash` measures about 7% slower with unchanged query code, because candidates now arrive oldest first in each cell.
