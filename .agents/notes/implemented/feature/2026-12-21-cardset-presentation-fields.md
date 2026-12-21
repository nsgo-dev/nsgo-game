# Agent Note: Card-set art, rules text, flavour text and attributes

Status: implemented

## Problem

A card set in `pkg/cards/deck` defined only what the rules read (`id`, `cost`, `type`, `effects` and the rest of [the card-set format](../architecture/2026-12-03-card-deck-format-1522.md)), and the parser refuses unknown fields, so a game or a tool that draws card faces had to keep a second file keyed by card id for the art, the rules text, the flavour text and attributes such as faction or artist, and keep the two in sync by hand (#4145). Rules text synthesised from `effects` cannot carry the wording a designer tunes.

## Decision

`Definition` has four optional presentation fields that `Deck`'s rules never read, all in version 1 of the format because a version 1 file without them loads and saves unchanged:

- `art` is an image path relative to the card set's directory. `Validate` requires a clean, relative, slash-separated path (leading `../` allowed); it cannot check the file exists because `ParseCardSet` has bytes and no file system. `LoadCardSetFS(fsys, name)` parses and then stats every art path joined with `path.Dir(name)`, refusing a missing file, a directory or a path that leaves `fsys` as a `loaderr.Error` at `cards[i].art` with the file's name and line. `Definition.ArtPath(setName)` gives games the same resolution.
- `text` is a display string or a localization key, as `name` is. Its placeholders name effect arguments: `{name}` is the first effect that has that argument, `{N.name}` effect N counted from 1, and `{{`/`}}` are literal braces, the same escape `pkg/l10n` messages use. `Validate` runs the formatter on every text, so a placeholder that names no argument, a list or a map, a styled placeholder or an unmatched brace is a located load error at `cards[i].text`. A localization key has no braces and always passes.
- `flavor` is a display string or a localization key, with no placeholders.
- `attrs` is a `map[string]string` of game-defined attributes; only an empty name is refused. yaml.v3 writes map keys sorted, so the encoding stays deterministic.

`Definition.FormatText` fills a display string; `Definition.TextArgs` returns the same values so a game that localizes `text` passes them to its catalog as `l10n.Param`s, where styled and plural forms belong. `pkg/cards/deck` does not import `pkg/l10n`, which links `nsgo/core` and `golang.org/x/text`.

## Alternatives considered

- Placeholders qualified by operation, such as `{damage.amount}`, read well but cannot tell two effects of the same operation apart, which "Deal 6 damage, then 3" needs; the effect index can, and the bare name covers the common single-effect card.
- Formatting `text` with `pkg/l10n` would give display strings plural and number styles, but would make the deck package, and every program that reads a card set, link the UI core and the CLDR tables for a feature the game's own catalog already provides.
- Checking art existence in `ParseCardSet` through a package-level file system or an option would hide the file system the path is resolved against; a separate `LoadCardSetFS` names it, as `LoadTilesetFS` and the other `*FS` loaders do.
- Bumping the format to version 2 was not needed: the fields are optional and old files round-trip byte for byte.

## Consequences

Card faces, Kiln's card-face renderer and games read art, text and attributes from the card set itself, and a typo in a placeholder or an art path fails at load time with a line. The cost is a placeholder syntax owned by this package that only covers `{name}`; anything richer must go through localization. `ParseCardSet` alone still accepts art that does not exist, so callers that have the file system should load through `LoadCardSetFS`.

The `cards2d` template is unchanged: it is a suit-ladder solitaire whose 36 cards are generated from `rules.yaml` and drawn by code, with no card set, no images and no per-card text table to replace.
