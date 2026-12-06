# Agent Note: Merge template with chains, generators, orders and a board saved after every move

Status: implemented

## Problem

`pkg/mergegame` held the merge chains, generators, orders and board rules (see `2026-11-29-mergegame-format.md`), but no project put them together into a game: a board view with drag and drop, energy and generator charges shown as live timers, an order bar, a level curve that opens the board, and a save that survives the app closing at any moment, including mid-drag (#1527).

## Decision

The `template/merge2d` module is Market Garden. Its rules come entirely from `pkg/mergegame`; the template adds the view, the input, the level curve and the save.

- **Data**: `data/chains.yaml`, `data/generators.yaml` and `data/orders.yaml` are the package's formats, three product chains of eight tiers plus two generator chains of two tiers (basket and hamper, mill and bakery). Generators are ordinary chain items, so a second basket merges into a hamper. The board size, the energy meter, the hold area's slot count (`hold: 4`), the starting items and the level curve are `data/levels.yaml`, a template-local strict format (`ParseLevels`, `EncodeLevels`) like match3's `economy.yaml`: each level names its total XP, the rectangles it opens, and the energy and items it gives. `loadGameData` checks all four against each other at startup and `TestDataFilesAreCanonical` keeps each in its encoder's form.
- **Reward items go on the cells the level opens**: `Levels.Validate` refuses a level with more items than opened cells, so a level-up never needs a free cell elsewhere and never loses a reward on a full board.
- **Hold area and charges**: the game keeps four off-board storage slots (`garden.hold`) and one `idle.Meter` per generator cell or held generator. `garden.move` carries the meter on a move, swaps meters on a swap and drops both on a merge; `garden.stash` and `garden.retrieve` carry a generator's meter into and out of the hold area so held generators keep recharging while closed; `reconcileCharges` gives any board generator without a meter a full one and drops meters on cells without a generator. The same reconcile repairs a save after the data changes.
- **A drag never touches the board until it drops**: pointer input is `core.View.OnTouch` only (the desktops report the primary mouse button as finger 0), the held item is drawn under the finger, and `Board.Move` runs on release. `game.Loop.OnLeave` drops any drag or cursor hold and saves, so closing mid-drag restores the item on its cell; every move, tap, hold, sale and delivery saves immediately.
- **The save is one `save.Store` slot** (version 2, migrating version 1 saves with `save.WithMigration`) holding the board as `mergegame.EncodeBoard` YAML text, the charge meters by cell (sorted row-major), the hold slots (sorted by index, with each held generator's meter), the energy `MeterState`, the drop stream's `random.State`, XP, coins and the order bar. Level is derived from XP; on restore the regions of reached levels are opened again, and `gardenStore.Load` advances energy, board generator and held generator meters to `now`.
- **The order bar** cycles through `Orders.Offered(level)` in file order from a saved cursor, skipping orders already shown, so the same play gives the same orders.
- **New games use a fixed seed** (`newGameSeed`), so the tests and two new games drop the same items for the same taps.
- **Gallery cover**: `store/capture.yaml` and `gallery_test.go` (`//go:build gallery`) reproduce `store/media/gallery-720x1280.png` by growing the portrait window by the native chrome height so `board-canvas` is exactly 720×1280; `screenshot_test.go` provides full-window target screenshots under `nsgo test -target`.
- The game pins the `game` pseudo-version of main that holds `mergegame`'s Fill fix; that version writes `game.yaml` version 2, so this template's project file is version 2 where the older templates still carry version 1 against their older pins.

## Alternatives considered

### Put the level curve in `pkg/mergegame`

A curve with region unlocks would serve other merge games, but its shape (rectangles, rewards on opened cells, energy grants) is a design choice of this game. Kept template-local until a second game wants the same thing.

### Put the hold area in `pkg/mergegame`

Adding hold slots to `mergegame.Board` would force `template/merge2d/template/go.mod.tmpl` to wait for a newly published `github.com/nsgo-dev/game` pseudo-version before standalone `GOWORK=off` template CI passes, and hold-slot layout and generator-meter rules belong with the template's `garden` state anyway. Kept template-local with `saveVersion = 2` and a v1 migration.

### Start board as a `mergegame` board-state file

`data/board.yaml` in the board format would reuse a parser, but the locked cells would repeat the level curve's regions and could disagree with them. The start items live in `data/levels.yaml`, and the locks are derived from the curve.

### Mouse through `OnMouseDown`/`OnMouseUp`

The desktops report the primary button both as mouse events and as finger 0 of `OnTouch`; handling both would double every click. Touch events alone cover touchscreens, the mouse and the web.

## Consequences

The repository has a complete merge game template (`github.com/nsgo-dev/game/template/merge2d`) with chains, generators, orders, levels, a hold area, versioned saves with migration, and a CI-verified deterministic gallery cover. Items and generators are procedural shapes with no sound, so a production game supplies art and audio, and wires `pkg/online/liveops` (`CloudSyncer`, `schedule`, `RemoteConfig`, and `Ads` once `nsgo-dev/nsgo#2672` / #1739 lands) when adding live services. Verification: `go tool nsgo test ./template/merge2d/template` plays merges, orders, energy run-out and refill across a simulated absence by both touch and the mouse, generator recharge on the board and in hold, hold stash/retrieve, level-ups, sell and undo, save-after-every-move, v1-to-v2 save migration, and mid-drag close across touch, mouse, keyboard and controller; `go tool nsgo test ./template/merge2d/template -- -tags gallery -run '^TestGalleryCover$'` verifies the gallery cover.
