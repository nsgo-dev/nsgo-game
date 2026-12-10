---
title: Saves, Data & Accessibility
description: Keep player progress, tune the game from tables, translate it and make it accessible.
group: Core Concepts
order: 29
---

Save the player's progress in a versioned slot. The same code works on every target, including the web:

```go
type Progress struct {
	Level int `json:"level"`
	Coins int `json:"coins"`
}

store := save.NewStorageStore(cx.Storage(), "mygame", save.WithVersion(1))
if err := store.Save("slot1", Progress{Level: 3, Coins: 120}); err != nil {
	return err
}
```

When the shape of the save changes, raise the version and add a migration, so old saves keep loading.

## Keep numbers out of the code

Write enemies, items and prices as rows of a YAML table and load them into a Go struct:

```yaml
version: 1
rows:
  - id: goblin
    hp: 45
    speed: 3.5
  - id: dragon
    hp: 1200
    speed: 6.25
```

A wrong value is reported with its file, row and column.

## Read next

| Guide | What it covers |
| --- | --- |
| [save](save.md) | Versioned save slots with migrations, backups and autosaves. |
| [datatable](datatable.md) | Load typed tables from YAML, CSV or JSON, with references and errors by cell. |
| [text](text.md) | Draw bitmap, SDF and platform text inside the game view. |
| [l10n](l10n.md) | Translate text with plurals, fonts for each script, right-to-left layout and localized assets. |
| [Accessibility Guide](accessibility-guide.md) | Wire a player's accessibility settings end to end and check them before a release. |
| [a11y](a11y.md) | Captions, color-blind palettes, high contrast, assist modes and focus navigation. |
