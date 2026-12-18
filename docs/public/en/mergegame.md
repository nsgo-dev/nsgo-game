---
title: Merge games
description: A merge board with chains, generators, orders and energy.
group: UI & Gameplay
order: 92
---

`pkg/mergegame` holds the data and rules of a merge game: chains of tiers that two equal items merge up, generators that spend energy and a charge to drop an item picked by weight, orders that pay coins and XP for items on the board, and a board with locked cells, a sell with an undo, and a state the game saves after every move. It draws nothing; a game's view drives it from drags and taps. The [merge2d template](template-merge2d.md) is a complete game built on it.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/mergegame"
```

> **Stability**: `pkg/mergegame` is experimental; see [API stability](stability.md).

## Data

A game keeps its chains, generators and orders in three versioned YAML files, such as `data/chains.yaml`, `data/generators.yaml` and `data/orders.yaml`, which [File formats](formats.md#merge-chains) describes. Load each with `Parse`, `ParseGenerators` and `ParseOrders`, then call `Generators.Check(chains)` and `Orders.Check(chains)` so a generator, output or order that names a tier no chain has fails at load with its field and line, not in play.

`Document.Next(chain, tier)` returns the tier two equal items merge into, and `Document.Tier` returns a tier and its sell value. `Orders.Offered(level)` returns the orders a player of that level may get.

## The board

`NewBoard(width, height)` makes a board of empty, unlocked cells, `Cell{X, Y}` counted from the top left. `Lock` and `Unlock` close and open cells, as reaching a level opens a region; a locked cell holds no item and takes none.

- `Move(chains, from, to)` is a drag: onto an empty cell the item moves, onto an equal item below its chain's last tier the two merge into the next tier on `to`, and onto any other item the two swap. It returns `Moved`, `Merged` or `Swapped` with the item now on `to`.
- `Sell(chains, cell)` removes an item and returns its tier's value. `UndoSell` puts the last sold item back, on its cell or the free cell nearest to it, and returns the value to take back. Only the last sale can be undone, once.
- `CanFill(order)` and `Fill(order)` check and take an order's items, row by row from the top left; `Fill` changes nothing when an item is missing. The game pays the order's coins and XP.
- `FreeCellNear(cell)` returns the free cell nearest to a cell, the same one for the same board.

## Generators and energy

Energy and a generator's charges refill while the game is closed, so both are `idle.Meter`s ([Idle games](idle.md)): the player's energy is one meter, and `Generator.Meter()` makes a full meter for each generator on the board, which holds `charges` taps and regains one every `recharge`.

`Board.Tap(cell, generator, energy, charges, rng, now)` checks that the cell holds the generator, that the board has a free cell and that energy and a charge are there, then spends both, picks an output by weight with the `random.Stream` and places it on the free cell nearest to the generator. A tap that cannot happen spends nothing and returns `ErrNotGenerator`, `ErrBoardFull`, `ErrNoEnergy` or `ErrNoCharge`.

## Saving

Save after every move, tap, sale and fill: `EncodeBoard(board.State())` writes the board as YAML, with its cells row by row so the same board saves the same bytes, and `ParseBoard` then `RestoreBoard` bring it back. Save the meters beside it with `idle.Meter.State`, and the stream with `random.Stream.State`, in the same slot ([Save games](save.md)). On restore, `BoardState.Check(chains)` finds items that a change to the chains removed.
