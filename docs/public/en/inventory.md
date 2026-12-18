---
title: inventory
description: Item catalogs, bags, grids, equipment and weight.
group: UI & Gameplay
order: 68
---

`game/inventory` holds gameplay items: item definitions with optional per-stack data fields in versioned YAML, slot-based containers of stacks, typed equipment slots, atomic multi-container exchanges, versioned crafting recipe books, timed crafting queues (fixed-loop or real-time offline via [`game/idle`](idle.md)), and snapshots that round-trip through [`game/save`](save.md).

```go
import "github.com/nsgo-dev/nsgo-game/pkg/inventory"
```

## Item definitions

A game's items live in one YAML file. Every definition has an `id`; the other fields are optional:

```yaml
version: 1
items:
  - id: potion
    name: items.potion.name
    description: items.potion.description
    icon: asset:icons/potion.png
    maxStack: 20
    tags: [consumable, healing]
    stats:
      heal: 25
      price: 12.5
  - id: iron-helm
    name: items.iron-helm.name
    equip: head
    stats:
      armor: 3
  - id: pickaxe
    equip: tool
    data:
      durability:
        min: 0
        max: 100
        default: 100
      label:
        type: string
  - id: gold-ring
    equip: ring
```

| Field | Meaning |
| --- | --- |
| `id` | Unique ID that stacks and saves refer to; no whitespace or control characters. |
| `name`, `description` | Display text or [l10n](l10n.md) keys. |
| `icon` | Asset URI of the item's icon. |
| `maxStack` | How many fit in one slot, from 1 to 2^30; omitted means 1. |
| `equip` | The equipment kind the item fits, such as `head` or `ring`; omitted means it cannot be equipped. |
| `tags` | Unique free-form labels; `ItemDef.HasTag` checks one (supporting hierarchical dot-separated [tags](tags.md)). |
| `stats` | Finite numbers such as damage, armor, weight or price. |
| `data` | Optional per-stack instance field declarations (`type`: `"number"` when omitted or `"string"`, optional finite `min`/`max` for numbers, optional `default`). |

`inventory.Parse(data)` returns a `*Catalog`. A catalog is `version: 1` (`inventory.MinVersion`) with items only, or `version: 2` (`inventory.CurrentVersion`) with the `renamed` and `retired` sections described under [Changing content after release](#changing-content-after-release); a version 1 catalog is written back as version 1, so existing files keep round-tripping byte for byte. `Parse` refuses a missing or unsupported `version`, unknown fields, duplicate IDs or tags, invalid stack sizes, non-finite stats, invalid `data` declarations and trailing YAML documents. `Catalog.Encode` writes deterministic 2-space YAML (definitions in file order, stat and data field names sorted, retired entries in file order) that `Parse` reads back unchanged, so an editor or tool can rewrite the file without noise in review. `inventory.NewCatalog(defs...)` builds a current-version catalog in code with the same checks. A catalog is immutable: `Version`, `Item`, `Items`, `Renamed` and `Retired` return copies.

## Containers and per-stack data

A `Container` is a fixed number of slots; each slot is empty or holds one `Stack{Item, Count, Data}` no larger than the item's `maxStack`.

```go
cat, err := inventory.Parse(itemsYAML)
bag, err := inventory.NewContainer(cat, 24)

left, err := bag.Add("potion", 30) // tops up potion stacks, then fills empty slots; left did not fit
left, err = bag.AddAt(slot, "potion", 5, nil) // places into slot only, never touching other slots
left, err = bag.AddWithOptions("potion", 5, inventory.AddOptions{
	CanMerge: func(i int, _ inventory.Stack) bool { return i != slot }, // skip merging into chosen stacks
})
err = bag.AddAll("iron-helm", 1)    // everything or nothing: ErrFull when it does not fit
err = bag.AddAllWithData("pickaxe", 1, inventory.StackData{
	"durability": inventory.NumberData(37),
	"label":      inventory.StringData("Old Reliable"),
})
err = bag.SetDataField(slot, "durability", inventory.NumberData(36))
err = bag.Remove("potion", 5)       // from the last slot holding potions backwards; ErrNotEnough otherwise
n := bag.Count("potion")
room := bag.Room("potion")
```

Per-stack `Data` holds numeric (`NumberData`) and string (`StringData`) fields declared under `ItemDef.Data`. Undeclared keys, type mismatches, non-finite numbers and out-of-range values are refused with `ErrInvalidData`. Stacks merge only when their `Item` and `Data` are equal; stacks of the same item with different `Data` never merge (a pickaxe at 37 durability and a pickaxe at 100 durability stay separate, and a fish of quality 3 never merges with quality 1). Use `AddAt(slot, item, count, data)` to place into one specific slot without touching any other slot (`ErrSlotOccupied` when the slot holds a different item or different `Data`). When per-stack state lives outside `StackData` (such as soulbound flags), pass `AddOptions{Data, CanMerge}` to `AddWithOptions`, `AddAllWithOptions` and `RoomWithOptions` to veto merging into chosen stacks while keeping default placement for the rest.

Moving items follows the rules players expect from a grid inventory:

| Call | Behavior |
| --- | --- |
| `Move(from, to)` / `MoveTo(from, dst, to)` | Into an empty slot the stack moves with its `Data`; onto the same item with equal `Data` as many as fit merge and the rest stay; onto a different item or different `Data` the stacks swap. |
| `Split(from, to, n)` / `SplitTo(from, dst, to, n)` | Moves `n` items into an empty slot (deep-copying `Data`) or onto the same item with equal `Data` and room for all `n`; `ErrSlotOccupied` otherwise. |
| `Transfer(from, dst)` | Quick-moves a stack into another container preserving its `Data` (merging only with equal-data stacks); what does not fit stays. |
| `RemoveAt(slot, n)` | Takes `n` items out of one slot and returns them with a copy of `Data`. |

`dst` may be another container (a chest, a shop) built from the same catalog; containers from different catalogs return `ErrCatalogMismatch`. Every call that returns an error leaves all containers unchanged.

## Equipment

`Equipment` is a set of named slots, each accepting one kind. Several slots may share a kind:

```go
gear, err := inventory.NewEquipment(cat,
	inventory.EquipSlot{Name: "head", Kind: "head"},
	inventory.EquipSlot{Name: "ring-left", Kind: "ring"},
	inventory.EquipSlot{Name: "ring-right", Kind: "ring"},
)

err = gear.Equip("head", bag, slot) // takes one item (with its Data) from bag[slot]
err = gear.Unequip("head", bag)
item, ok := gear.Equipped("head")
stack, ok := gear.EquippedStack("head")
```

`Equip` checks that the item's `equip` matches the slot's kind (`ErrNotEquippable` otherwise) and takes one item (preserving its per-stack `Data`) from the container slot. An item already equipped goes back to the container with its `Data`: into the same slot when taking the item emptied it, otherwise wherever `AddAllWithData` would put it. When the container has no room for it, `Equip` returns `ErrFull` and nothing changes; `Unequip` does the same. `Equipment.SetData` and `Equipment.SetDataField` update per-stack fields on an equipped item (such as weapon durability).

## Atomic exchanges

`Exchange` runs an all-or-nothing transaction across one or more `From` containers (for example, a backpack and a nearby chest) and `To` containers (defaulting to `From` when omitted):

```go
ex := inventory.Exchange{
	From: []*inventory.Container{bag, chest},
	To:   []*inventory.Container{bag},
	Take: []inventory.Ingredient{
		{Item: "iron-ore", Count: 3},
		{Tag: "item.fuel", Count: 1},
	},
	Give: []inventory.Stack{
		{Item: "iron-bar", Count: 1},
	},
}

plan, err := ex.Plan() // dry-run: reports plan.Missing and plan.Unfit without mutating containers
if err == nil && plan.OK() {
	_, err = ex.Apply() // commits atomically; ErrNotEnough or ErrFull leaves every container unchanged
}
```

Inputs match either a specific `Item` ID or a hierarchical `Tag` (`ItemDef.HasTag`), reserving exact-item inputs before overlapping tag inputs. Set `Exchange.CompareSlots` to prefer specific stacks or slots (for instance, consuming the lowest-durability tool first). When `Apply` fails because outputs do not fit (`ErrFull`) or inputs are short (`ErrNotEnough`), no container is modified and the returned `Plan` reports the exact `Missing` inputs and `Unfit` outputs.

## Crafting recipes

Recipes live in a versioned YAML book (`inventory.RecipeFormatVersion = 1`):

```yaml
version: 1
recipes:
  - id: iron-bar
    name: Iron Bar
    station: station.forge
    time: 5s
    unlock: blueprint.smelting
    inputs:
      - item: iron-ore
        count: 3
      - tag: item.fuel
    outputs:
      - item: iron-bar
```

| Field | Meaning |
| --- | --- |
| `id` | Unique recipe ID within the book. |
| `name`, `description` | Optional display text or [l10n](l10n.md) keys. |
| `station` | Optional station tag checked with `tags.MatchesName` (for example, `station.forge.master` satisfies `station.forge`); omitted means craftable without a station. |
| `time` | Optional Go duration string such as `5s` or `1m30s`; omitted means instant. |
| `unlock` | Optional unlock key checked by the game; omitted means always unlocked. |
| `inputs` | One or more `Ingredient` entries setting either `item` or `tag`, with optional `count` (omitted means 1; explicit `0` is refused). |
| `outputs` | One or more `RecipeOutput` entries with `item`, optional `count` (omitted means 1), and optional per-stack `data`. |

`inventory.ParseRecipes(data)` parses and validates a recipe book (refusing unknown fields, duplicate IDs, explicit zero counts or durations, and trailing YAML documents), and `Book.Encode` writes canonical 2-space YAML that round-trips byte-identically. `Book.ValidateCatalog(cat)` checks all referenced items and output `data` against a `Catalog`, and `Book.ValidateTags(reg)` checks station and input tags against a [`tags.Registry`](tags.md).

Query and apply recipes across one or more containers:

```go
book, err := inventory.ParseRecipes(recipesYAML)
craftable := book.Craftable([]*inventory.Container{bag, chest}, "station.forge")
for _, entry := range craftable {
	_ = entry.Recipe.ID
	_ = entry.Times // exact number of times it can be made given inputs and room
}
plan, err := book.Craft("iron-bar", []*inventory.Container{bag, chest}, []*inventory.Container{bag})
```

Use `Book.CraftableUnlocked(containers, station, unlocked)` to filter out recipes whose `Unlock` key is not yet unlocked, `Book.MaxCrafts` for one recipe's craftable count, `Book.Exchange` to build a customizable `Exchange`, and `inventory.Craft(bag, recipe)` for a simple single-container atomic craft.

## Crafting queue

`Queue` manages timed crafts in FIFO order, consuming inputs atomically on `Enqueue` (recording the exact taken stacks so `Cancel` can refund them atomically) and holding finished orders in `Completed` until `Collect` or `CollectOne` fits them into destination containers:

```go
// Fixed-loop mode: stepped deterministically on the simulation loop.
q, err := inventory.NewQueue(cat, book)
order, _, err := q.Enqueue("iron-bar", bag, chest)
done := q.Step(5 * time.Second)
collected, err := q.Collect(bag)
```

To continue crafting on the wall clock while the app is closed, back the queue with [`idle.Jobs`](idle.md#real-time-jobs):

```go
// Real-time offline mode: driven by idle.Jobs with rewind protection and optional trusted Clock.
rt, err := inventory.NewRealtimeQueue(cat, book, serverClock)
order, _, err := rt.EnqueueAt("iron-bar", now, bag)
// Later, after saving, closing, and reopening the app:
finished := rt.Sync(later)
collected, err := rt.Collect(bag)
```

`Queue.SpeedUp` shortens a pending order (and shifts queued follow-up orders in real-time mode). `Queue.Snapshot` and `Queue.Restore` persist a versioned `QueueState` (`QueueStateVersion = 1`) in deterministic JSON or YAML (including the backing `idle.JobsState` in real-time mode), and `Queue.SavePart()` wires directly into `save.Game`. A real-time queue owns its `idle.Jobs` schedule exclusively: `Sync` collects every finished job in it and `Restore` replaces the whole schedule, so give each queue its own schedule. `Restore` refuses a real-time state whose pending orders have no job in the saved schedule, such as a fixed-loop save.

## Saving

`Container.Snapshot`, `Equipment.Snapshot` and `Queue.Snapshot` return plain JSON-tagged values listing occupied slots and active/completed orders deterministically. Store them in your save data with a `save.Store`, and `Restore` them into a container, equipment or queue built the same way:

```go
type Progress struct {
	Level int                      `json:"level"`
	Bag   inventory.ContainerState `json:"bag"`
	Gear  inventory.EquipmentState `json:"gear"`
	Craft inventory.QueueState     `json:"craft"`
}

err := store.Save("slot1", Progress{Level: 4, Bag: bag.Snapshot(), Gear: gear.Snapshot(), Craft: q.Snapshot()})

var p Progress
if err := store.Load("slot1", &p); err != nil {
	return err
}
if err := bag.Restore(p.Bag); err != nil {
	return err
}
if err := gear.Restore(p.Gear); err != nil {
	return err
}
if err := q.Restore(p.Craft); err != nil {
	return err
}
```

The saved JSON is deterministic (slots without `Data` omit `"data"`):

```json
{"level":4,"bag":{"slots":[{"slot":0,"item":"potion","count":20},{"slot":1,"item":"pickaxe","count":1,"data":{"durability":37}}]},"gear":{"slots":[{"slot":"head","item":"iron-helm"}]}}
```

`Restore` validates the whole snapshot before replacing anything: an unknown item, invalid per-stack data, a count above the item's `maxStack`, an out-of-range or repeated slot, or an item in an equipment slot of the wrong kind returns an error and leaves the container or equipment as it was. When an update renames or removes items, declare them in the catalog and restore with `RestoreContent` (see [Changing content after release](#changing-content-after-release)), or migrate the save with a `save.Migration`.

## Errors

| Error | Meaning |
| --- | --- |
| `ErrUnknownItem` | The catalog does not define the item. |
| `ErrInvalidCount` | A count is not positive, or larger than the stack or the item's `maxStack`. |
| `ErrInvalidData` | Per-stack `Data` names an undeclared field, uses the wrong type, is non-finite, or falls outside `[Min, Max]`. |
| `ErrSlotOutOfRange` | A container slot index is outside `[0, Len)`. |
| `ErrEmptySlot` | The slot holds nothing. |
| `ErrSlotOccupied` | The destination holds a different item or different `Data` (on `SplitTo` or `AddAt`), or lacks room for a split. |
| `ErrFull` | The container has no room for all of the items. |
| `ErrNotEnough` | The container(s) hold fewer of an item or tag than asked. |
| `ErrCatalogMismatch` | The containers, equipment or queue use different catalogs. |
| `ErrUnknownEquipSlot` | The equipment has no slot with that name. |
| `ErrNotEquippable` | The item's kind does not match the equipment slot. |
| `ErrUnknownRecipe` | The recipe book does not define the recipe ID. |
| `ErrWrongStation` | The station tag does not satisfy the recipe's required station. |
| `ErrUnknownOrder` | The crafting queue has no order with that ID. |
| `ErrInvalidQueueState` | A `QueueState` has an unsupported version, malformed duration, unknown field or inconsistent orders. |

Containers, equipment, exchanges, recipe books and fixed-loop queues are deterministic and hold no global state, so the same code runs on a headless [server](gameserver.md). They are not safe for concurrent use.

`inventory.Schema` returns a draft-07 JSON Schema for `items.yaml` (including `data` field declarations, `renamed`, `retired` and refunds), and `inventory.SchemaForVersion` builds the schema of one version, which is published at `https://nsgo.games/schemas/inventory.v1.json` or `inventory.v2.json` (`Catalog.Encode` writes that URL in a `yaml-language-server` comment on the file's first line). `inventory.RecipeSchema` returns the draft-07 JSON Schema for `recipes.yaml` (published at `https://nsgo.games/schemas/recipes.v1.json`), for editor completion and CI validation.

## Changing content after release

A live game renames and retires items between releases, and saves written before the change still name the old IDs. A version 2 catalog declares what happened to them, and `RestoreContent` applies the declarations:

```yaml
version: 2
renamed:
  rusty-sword: copper-sword
retired:
  - id: torch
    replacement: lantern
  - id: old-map
    refund:
      item: coin
      count: 3
items:
  - id: copper-sword
  - id: lantern
  - id: coin
    maxStack: 999
```

`renamed` maps an old item ID to the item that has it now; chains are followed, so `a: b` and `b: c` both end at `c`. `retired` lists items the catalog no longer defines: `replacement` turns their stacks into that item, an entry without one drops them, and `refund` names what the game may grant for each retired unit (`item` must be a current item and `count` defaults to 1). Every old ID must end at an item the catalog defines, `renamed` and `retired` must not overlap, and neither may name a current item or form a cycle; `Parse` refuses each of those with the field at fault.

`Container.RestoreContent` and `Equipment.RestoreContent` restore a snapshot through the catalog's declarations and return a `RestoreReport` with one `RestoreChange` per saved stack the declarations change — a stack whose item was renamed, replaced through a retirement entry, or dropped — and none for stacks left unchanged: its `Slot`, the old ID (`From`), the current ID (`To`, empty when the stack was dropped), and the saved `Count`. When a replacement's `maxStack` is lower than the saved count, the rest goes into slots the save leaves empty, never into a slot another saved stack holds, and the restore fails without changing the container when there are not enough. Valid per-stack `Data` fields declared on the target item are preserved across renames. The game uses the report to grant the declared refunds, show a notice or record analytics. `Catalog.Renamed` and `Catalog.Retired` expose the declarations, with the rename chains resolved.

`Restore` remains strict and refuses such a save. `Container.SavePartContent` and `Equipment.SavePartContent` apply the declarations inside a `save.Game` part and pass each `RestoreReport` to a callback, so a game that restores through the parts handles removed items too; `SavePart` stays strict. `RestoreMigrated` takes the rename map and the dropped IDs directly, for a catalog built in code or a migration policy stored outside the catalog.
