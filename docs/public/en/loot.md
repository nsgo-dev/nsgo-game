---
title: loot
description: Weighted drop tables with pity, guarantees and nested tables.
group: UI & Gameplay
order: 71
---

`github.com/nsgo-dev/nsgo-game/pkg/loot` rolls nested weighted drop tables with guaranteed drops and pity counters. Every roll draws from a [`random.Stream`](determinism.md), so a seed and a sequence of rolls give the same drops on every platform, in replays and on a dedicated server.

## Tables in YAML

A game's drop tables are a versioned YAML document:

```yaml
version: 1
tables:
  - name: boss
    rolls: {min: 1, max: 3}
    guaranteed:
      - item: gold
        count: {min: 50, max: 120}
    entries:
      - table: common
        weight: 80
      - table: rare
        weight: 19
        count: 2
      - nothing: true
        weight: 1
  - name: common
    entries:
      - item: potion
        weight: 3
      - item: arrow
        weight: 1
        count: 10
  - name: rare
    entries:
      - item: amulet
        weight: 1
```

- `rolls` is how many weighted picks one roll of the table makes (one when omitted). `guaranteed` entries drop every time the table is rolled, before its picks.
- An entry drops an `item`, rolls another `table`, or drops `nothing`; a `nothing` entry's weight sets the chance of a miss. Weights are relative and positive; the chance of an entry is its weight over the table's total.
- `count` is an item's quantity, or how many times a table entry rolls its table. `rolls` and `count` take an integer or a `{min, max}` range drawn uniformly.

`loot.Parse` refuses unknown fields, any version but 1, duplicate names, unknown or cyclic table references, and tables whose worst-case roll would exceed `loot.MaxRollSteps` (65536 steps, where a weighted pick costs one step per entry and pity rule of its table, and every sub-table roll and drop costs one more). `loot.Encode` writes a document back as deterministic YAML: the fields in a fixed order, a range written as an integer when its ends are equal, and text that parses back to an equal document.

## Rolling

```go
doc, err := loot.Parse(data)
if err != nil { ... }
lib, err := loot.New(doc)
if err != nil { ... }

streams := random.NewStreams(worldSeed)
roller := loot.NewRoller(lib, streams.Stream("loot"))

drops, err := roller.Roll("boss") // []loot.Drop{{Item: "gold", Count: 87}, {Item: "potion", Count: 1}, ...}
```

A `Library` is immutable and can be shared; a `Roller` belongs to one player or save and one goroutine. Drops come back in the order they were produced, with nested tables expanded in place. `AppendRoll(dst[:0], name)` reuses a slice and rolls without allocating. `Library.Chances(name)` returns each entry's chance on one pick, for drop-rate screens.

## Pity

A pity rule raises the chance of one of its table's weighted entries after a run of picks without it:

```yaml
  - name: banner
    entries:
      - table: five-star
        weight: 0.6
      - table: four-star
        weight: 5.1
      - item: three-star
        weight: 94.3
    pity:
      - name: five
        table: five-star
        softFrom: 74
        softStep: 6
        guaranteeAt: 90
      - name: four
        table: four-star
        guaranteeAt: 10
```

- `guaranteeAt: 90` forces the target on the 90th pick since it was last picked.
- `softFrom: 74` with `softStep: 6` adds `(n - 74 + 1) * 6` to the target's weight on the n-th pick since it was last picked, from the 74th on. `softFrom` must be below `guaranteeAt` when both are set.
- Each rule keeps a miss counter: the number of picks since its target was last picked, reset whenever the target is picked by chance or by force. `roller.Misses("banner", "five")` reads it for a pity meter.
- When several rules force the same pick, the first one in the list wins and the others keep counting, so the next pick goes to the next rule.
- `roller.AppendRollTrace(dst, trace, name)` rolls exactly as `AppendRoll` does and also appends one `loot.Pick` per weighted pick, nested tables included, in the order the picks happen: the table, the index of the picked entry, and `Forced` with the `Rule` name when a hard rule forced it. Drop-rate simulators, debug overlays and "pity triggered" banners read it without changing the drops.

## Saving

The pity counters and the stream are saved together, so a loaded game continues with the same drops:

```go
type LootSave struct {
	Pity   loot.State   `json:"pity"`
	Stream random.State `json:"stream"`
}

save := LootSave{Pity: roller.State(), Stream: roller.Stream().State()}

// After loading:
stream := random.New(0)
stream.SetState(save.Stream)
roller = loot.NewRoller(lib, stream)
if err := roller.SetState(save.Pity); err != nil { ... }
```

`State` lists only non-zero counters, keyed by table and rule name, and marshals with sorted keys. `SetState` ignores counters for tables or rules the document no longer has, so a save survives edits to the loot file, and refuses negative counters.

## Draft pools

`loot.Drafter` draws `k` distinct weighted choices without replacement from a versioned YAML `Pool`, built on `random.Stream.SampleWeighted`. It handles progression loops where independent table rolls would return duplicates or offer items the player can no longer take:

- **Ranks (`maxRank`)**: options stop appearing once taken `maxRank` times (`0` means unlimited).
- **Finite shared stock (`copies`)**: positive `copies` share a finite pool across draws; effective weight scales with remaining copies, so taking one makes it rarer, depleted options stop appearing, and `Return(id)` returns copies to the pool.
- **Prerequisites and exclusions (`requires`, `excludes`)**: an option with `requires` only appears once every listed option is held at least at its required `rank`; an option with `excludes` stops appearing once any listed option is held at rank 1 or higher.
- **Rarity curves (`levelName`, `rarityCurve`)**: step thresholds sorted by strictly increasing `at` shift the relative weights of rarity tiers as `SetLevel` advances along a named progression axis such as `level` or `wave`.
- **Reroll, banish and lock**: `Offer(k)` returns an `Offer` with `Choices`, `Requested` and `Short` (`true` when fewer than `k` eligible choices remain). `Lock(id)` pins a choice across `Reroll()` and subsequent `Offer` calls until taken or unlocked with `Unlock(id)`; `Banish(id)` permanently removes an option for the run.

`loot.ParsePool` refuses unknown fields, any version but 1, duplicate IDs, unknown or cyclic `requires` references, and unsorted rarity thresholds. `loot.EncodePool` writes canonical 2-space YAML that round-trips byte-identically.

### Survivors level-up

```yaml
version: 1
name: upgrades
options:
  - id: whip
    weight: 40
    maxRank: 5
  - id: hollow-heart
    weight: 30
    maxRank: 1
  - id: garlic
    weight: 30
    maxRank: 5
    excludes:
      - bible
  - id: bible
    weight: 30
    maxRank: 5
    excludes:
      - garlic
  - id: bloody-tear
    weight: 20
    maxRank: 1
    requires:
      - id: whip
        rank: 5
      - id: hollow-heart
        rank: 1
```

```go
pool, err := loot.ParsePool(upgradesYAML)
if err != nil { ... }
drafter, err := loot.NewDrafter(pool, streams.Stream("levelup"))
if err != nil { ... }

offer := drafter.Offer(3) // up to 3 distinct choices; offer.Short is true if < 3 remain
if err := drafter.Banish("garlic"); err != nil { ... }
offer = drafter.Reroll()  // redraws 3 distinct choices without garlic
if err := drafter.Take(offer.Choices[0].ID); err != nil { ... }
```

`bloody-tear` never appears until `whip` reaches rank 5 and `hollow-heart` reaches rank 1, and neither `whip` nor `hollow-heart` is offered again once maxed.

### Auto-battler shop

```yaml
version: 1
name: shop
levelName: level
rarityCurve:
  - at: 1
    weights:
      common: 80
      rare: 20
  - at: 4
    weights:
      common: 50
      epic: 15
      rare: 35
options:
  - id: knight
    weight: 1
    rarity: common
    copies: 22
  - id: archer
    weight: 1
    rarity: common
    copies: 22
  - id: mage
    weight: 1
    rarity: rare
    copies: 14
  - id: dragon
    weight: 1
    rarity: epic
    copies: 10
```

```go
pool, err := loot.ParsePool(shopYAML)
if err != nil { ... }
shop, err := loot.NewDrafter(pool, streams.Stream("shop"))
if err != nil { ... }

shop.SetLevel(4)          // shifts rarity odds to common 50 / rare 35 / epic 15
offer := shop.Offer(5)    // 4 units exist here, so offer.Short is true (4 of 5)
_ = shop.Lock("dragon")   // keeps dragon pinned across Reroll and the next Offer
_ = shop.Take("knight")   // decrements knight stock 22 -> 21, making it rarer
offer = shop.Reroll()     // keeps dragon locked and redraws unlocked slots
_ = shop.Return("knight") // selling returns 1 copy to the shared pool (21 -> 22)
```

### Saving a drafter

`Drafter.State()` returns a JSON- and YAML-marshalable `DrafterState` carrying the `random.Stream` state, progression level, held ranks, remaining stock, banished and locked IDs, and the active offer:

```go
saved := shop.State()

// After loading:
restored, err := loot.NewDrafter(pool, random.New(0))
if err != nil { ... }
if err := restored.SetState(saved); err != nil { ... }
```

`SetState` restores the stream state alongside ranks and stock so replays and loaded runs produce identical offers. Unknown option IDs from older pool files are ignored, and missing finite-copies options default to full stock.

## Distinct weighted offers

`random.Stream.SampleWeighted(weights, k)` selects up to `k` distinct indexes from a weight list without replacement, in draw order. `loot.Drafter` uses it internally, and callers can also call it directly for custom weighted selection on a deterministic `random.Stream`. Zero-weight entries are skipped and fewer than `k` results are returned when the pool runs out.
