---
title: Level progression
description: Level packs with unlock rules, stars and player progress.
group: UI & Gameplay
order: 73
---

`pkg/progression` defines versioned level-pack manifests, named-metric star thresholds (higher or lower is better), pack and level unlock rules (`after`, `stars`, `owned`, `from`), persistent best-result tracking keyed by stable level IDs, commutative cloud-save merging, and `save.Store` persistence. `pkg/gameui` builds on this data model with `gameui.LevelSelect`, a virtualized level-select widget backed by `gameui.ScrollList`.

## Level-pack manifest

A multi-pack manifest (`ManifestVersion = 1`, schema `https://nsgo.games/schemas/progression.v1.json`) declares ordered packs with unique pack IDs, localized display names (`name` map by locale code and optional `nameKey`), unlock rules, and ordered levels with unique level IDs across the manifest:

```yaml
version: 1
packs:
  - id: meadow
    name:
      en: Meadow
      zh: 草地
    levels:
      - id: meadow-1
        name:
          en: First Light
          zh: 初光
        file: levels/meadow-1.yaml
        stars:
          metric: moves
          direction: lower
          two: 5
          three: 3
      - id: meadow-2
        name:
          en: Detour
          zh: 绕路
        file: levels/meadow-2.yaml
        stars:
          metric: score
          direction: higher
          one: 500
          two: 1200
          three: 2500
        unlock:
          after: [meadow-1]
  - id: cavern
    name:
      en: Starlight Cavern
      zh: 星光洞穴
    unlock:
      after: [meadow]
      stars: 4
      owned: pack-cavern
      from: "2026-12-01"
    levels:
      - id: cavern-1
        file: levels/cavern-1.yaml
```

`progression.ParseManifest` refuses unknown fields, duplicate keys, a second YAML document, unsupported versions, empty packs, duplicate IDs across packs and levels, out-of-order star thresholds, unknown `after` IDs, invalid `from` timestamps, and circular `unlock.after` dependencies with a `*loaderr.Error` naming the field. `progression.EncodeManifest` validates and writes deterministic 2-space YAML that round-trips byte-identically.

### Star thresholds

`StarThresholds` evaluates a numeric metric (`float64`) into `0–3` stars via `Evaluate(value)`:

- **`direction: higher`** (default): `one <= two <= three`. Reaching `three` earns 3 stars; `two` earns 2; when `one` is set, values below `one` earn 0 stars (a failed/unwon attempt). When `one` is omitted, any completed run earns at least 1 star.
- **`direction: lower`**: `three <= two <= one`. Values at or below `three` earn 3 stars; at or below `two` earn 2; when `one` is set, values above `one` earn 0 stars.

### Unlock rules

An `UnlockRule` on a `LevelPack` or `LevelSpec` requires every specified field to pass; a level is unlocked only when both its containing pack and the level itself pass `Progress.Unlocked(id, ctx)`:

- `after`: level IDs (at least 1 star earned) or pack IDs (every level in the pack has at least 1 star).
- `stars`: minimum total stars earned across the active manifest.
- `owned`: entitlement ID checked against `UnlockContext.Owned[id]`.
- `from`: UTC date (`YYYY-MM-DD`) or RFC 3339 timestamp compared against `UnlockContext.Now` (a zero `Now` keeps time-gated content locked so evaluation never reads the system clock implicitly).

## Progress, saves, and cloud merge

`progression.Progress` stores best results keyed by stable level IDs (`ProgressVersion = 1`), so reordering, adding, or temporarily removing levels in a manifest never loses or scrambles player saves. Unknown level IDs loaded from disk or merged from another device are preserved on save and merge while manifest totals (`TotalStars`, `PackTotals`, `Next`) ignore them until a manifest declares them again.

```go
package main

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

func main() {
	manifest, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: meadow
    levels:
      - id: meadow-1
        stars: {metric: moves, direction: lower, two: 5, three: 3}
      - id: meadow-2
        unlock: {after: [meadow-1]}
`))
	if err != nil {
		panic(err)
	}

	local := progression.NewProgress(manifest)
	local.Record("meadow-1", progression.Result{Value: progression.Metric(3)})

	cloud := progression.NewProgress(manifest)
	cloud.Record("meadow-1", progression.Result{Value: progression.Metric(5)})
	cloud.Record("meadow-2", progression.Result{Stars: 2})

	merged := progression.Merge(local, cloud, manifest)
	ctx := progression.UnlockContext{Now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	next, hasNext := merged.Next(ctx)
	fmt.Println(merged.Stars("meadow-1"), merged.TotalStars(), hasNext, next.ID)
}
```

Use `progression.SaveProgress(store, slot, progress)` and `progression.LoadProgress(store, slot)` to persist `Progress` through `save.Store` as versioned JSON.

## Level select widget

`gameui.LevelSelect` wraps `gameui.ScrollList` to render a virtualized grid or scrolling map of `gameui.LevelSelectItem` tiles with `LevelLocked`, `LevelCurrent`, and `LevelDone` states, drawn star ratings, and optional best-result readouts:

- `gameui.LevelSelectItems(manifest, packID, progress, ctx, locale)` and `(*gameui.LevelSelect).SetPack(...)` build items directly from a `progression.Manifest` and `progression.Progress`.
- `(*gameui.LevelSelect).JumpToCurrent(...)` scrolls straight to the next unplayed unlocked level (`LevelCurrent`).
- Tapping or activating a `LevelLocked` tile never invokes `OnSelect`.

## Simple single-pack format

For small single-pack unlock lists without pack metadata, star thresholds, or per-level files, `progression.Parse`, `progression.Encode`, and `Pack.Unlocked(id, stars)` continue to support the minimal `Pack` schema (`FormatVersion = 1`, schema `https://nsgo.games/schemas/progression-pack.v1.json`):

```yaml
version: 1
levels:
  - id: meadow-1
    stars: 3
  - id: meadow-2
    stars: 3
    unlockAt: 2
```

> Migrating `template/puzzle2d` onto `progression.Manifest`, `progression.Progress`, and `gameui.LevelSelect` is deferred to a follow-up template pin bump once this package version is on `main`.
