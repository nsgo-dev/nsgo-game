---
title: Gameplay tags
description: Name states and categories with hierarchical gameplay tags.
group: UI & Gameplay
order: 64
---

`pkg/tags` provides a project-wide hierarchical gameplay tag registry in versioned YAML, compact interned `Tag` IDs resolved once at load, reference-counted sorted `Container`s with parent matching, and nestable `{all, any, none}` queries evaluated with zero heap allocations.

## Registry

A game declares its shared vocabulary in `tags.yaml` at the project root, or points `game.yaml` at another YAML file with `tags.file`:

```yaml
tags:
  file: data/tags.yaml
```

`tags.Parse` reads a registry file, validates it, and compiles its interned tag index (the full example is on [File Formats](formats.md#gameplay-tags)). `tags.NewRegistry` builds a compiled registry in Go. `tags.Encode` writes only explicitly declared tags sorted by name so load-and-save round trips are deterministic and lossless. Unknown fields, trailing YAML documents, a missing or unsupported version, and invalid or repeated names are refused with a `*loaderr.Error` naming the line and field.

| Field | Type | Meaning |
| --- | --- | --- |
| `version` | int | Always `1` |
| `tags[].name` | string | Dot-separated segments, each starting with an ASCII letter followed by ASCII letters, digits, `_` or `-`, such as `status.debuff.stun`; each segment names a child of the tag before it |
| `tags[].description` | string, optional | What the tag means |

Parents are implied automatically: declaring `status.debuff.stun` also interns `status.debuff` and `status` in the registry without writing synthetic entries when saving.

- `Registry.Lookup(name)` / `Registry.MustLookup(name)` resolves a declared tag or implied parent once at load into an interned `Tag`.
- `Registry.Has(name)` reports whether `name` is declared or an implied parent; `Registry.HasDeclared(name)` checks explicit entries only.
- `Registry.Nearest(name)` returns the closest registered tag name for typo suggestions.
- `Tag.Matches(parent)` tests hierarchy in O(1) with zero allocations: `status.debuff.stun` matches `status.debuff` and `status`, while `status.debuff` does not match `status.debuff.stun`.

## Containers and reference counts

A `Container` (`tags.NewContainer(reg)`) stores an entity's active `Tag`s in a sorted set with a reference count for each, so two sources granting the same tag (such as two overlapping stun effects) do not cancel each other's grant:

- `Add(tag)` / `AddCount(tag, n)` increments the reference count; `Remove(tag)` decrements it and deletes the tag when the count hits 0; `RemoveAll(tag)` drops all references; `Count(tag)` returns the current count.
- `Has(tag)` matches `tag` or any descendant of `tag` in O(log n) with zero allocations.
- `HasExact(tag)` matches only `tag` itself.
- `HasAny(tags...)` and `HasAll(tags...)` test multiple tags with parent matching and zero allocations.

## Tag queries

Queries are written in YAML as `{all: [...], any: [...], none: [...]}` where every list item is either a tag name string or a nested query mapping:

```yaml
all:
  - status.debuff
  - any:
      - ability.fire
      - ability.ice
none:
  - all:
      - status.immune
      - status.shield
```

- `tags.ParseQueryDoc` and `tags.EncodeQueryDoc` parse and write standalone YAML queries strictly (refusing unknown fields, duplicate keys, invalid names, trailing documents, and nesting deeper than `MaxQueryDepth`).
- `Registry.CompileQuery(doc)` and `Registry.ParseQuery(data)` resolve every tag once into an interned `Query`, refusing undeclared tags with a `*loaderr.Error` carrying the field path (such as `all[1].any[0]`) and a nearest-name suggestion.
- `Query.Match(container)` evaluates flat and nested queries with parent matching and zero heap allocations.

## Checking and refactoring tags

When a project has `tags.yaml` at its root (or `tags.file` in `game.yaml`):

- `game check` validates the registry and checks every tag used across inventory catalogs (`items[].tags`), card boards (`slots[].accepts`), presentation cues (`cues[].tag`), stats effects (`effects[].tags`, `effects[].grantTags`, `effects[].require`, `effects[].ongoing`, `effects[].immuneTo`), ability sets (`abilities[].tags`, `abilities[].requires`, `abilities[].blockedBy`, `abilities[].cancels`), and standalone tag query files. An undeclared tag fails `game check` with its file, line, `loaderr` field path, and nearest-name suggestion.
- `game mv -tag <old> <new>` renames a tag (and its descendants when `<old>` is a parent prefix) in place across the tag registry and gameplay YAML files while preserving comments and formatting.

## Adoption in gameplay packages

`pkg/inventory` (`ItemDef.Tags`), `pkg/cards` (`Card.Tags`, `Slot.Accepts`), and `pkg/ai` (`CoverPoint.Tags`, `CoverPointGenerator.RequiredTag`) adopt hierarchical parent matching behind their existing string fields so existing YAML files keep loading unchanged. `HasTag` matches a tag or any child under it, while `HasExactTag` matches literally. `inventory.ItemDef.TagContainer`, `inventory.Catalog.ValidateTags`, and `cards.Card.TagContainer` resolve tags against a compiled `*tags.Registry`.
