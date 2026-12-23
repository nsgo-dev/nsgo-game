# Agent Note: Keep Stack and Fan cards inside their slot

Status: implemented

## Problem

`pkg/cards` promises that a `Layout` arranges a slot's cards inside the slot's rectangle, and hit testing, drop targets and anything drawn for the slot rely on it (#4253). `Stack.Arrange` always put the first card at the slot's top-left corner and added `Offset` per card, so a negative offset, which the documented deck uses, climbed above the slot. `Fan.Arrange` centered card centers within `area.W - card.X` and then rotated the end cards by up to `Arc/2` and dropped them by `Sag` without reserving room for either, so a full hand's rotated corners and sagging ends left the slot's sides and bottom. Kiln's `kiln cardtable` had to flip stack offsets and enlarge hand zones to compensate.

## Decision

- `Stack` anchors its first card per axis at the edge opposite the offset: the left and top edges for a zero or positive component, the right or bottom edge for a negative one. A pile of up to `Depth` cards (all of them when `Depth` is 0) stays inside the slot whenever that many offsets plus a card fit it. A slot exactly one card in size places the first card where it did before.
- `Fan` reserves, on each side, the largest half width a card's bounding box reaches at any tilt up to `Arc/2` (half the diagonal once the tilt passes the angle at which the diagonal lies horizontal), so the room for card centers is `area.W/2` minus that, and the step still shrinks to fit it. With `Arc` 0 the reservation is `card.X/2`, the old value, so an untilted fan lays out exactly as before.
- `Fan` cuts `Sag` to `area.H` minus the tallest tilted card's height, keeping its sign, and centers the row on the drop it actually reaches for this `n` (`y0 = center - sag*end²/2`, where `end` is the end cards' distance from the middle relative to the half width). A single card, or any hand whose ends do not drop, stays at the slot's center; a full hand's middle card sits `Sag/2` above it.
- A package function `Bounds(layout, area, card, n)` returns the union of the arranged cards' rotated bounding boxes. It is a function over `Layout` rather than an interface method so custom layouts get it without implementing anything and existing implementations do not break.
- The documented deck slot grows from 88 to 92 points tall, in both the Go and the YAML example of `cards.md`, so its eight visible offsets of half a point fit; the `BoardDoc` example discard pile in `format.go` grows to 91 for its six.

## Alternatives considered

- **Document that stack offsets must be non-negative**: the issue offered it, but a deck growing upward is the natural picture and the `BoardDoc` format already accepts negative offsets, so the layout should handle them.
- **Compress a stack's offset when the pile overflows the slot, as the fan compresses its step**: it would change where existing piles put their cards (a solitaire column sized to its first cards would suddenly squeeze) and the issue only asks that a pile that fits stays inside; sizing the slot, with `Bounds` to help, remains the caller's choice.
- **Reserve the horizontal room from the tilt the current hand reaches instead of `Arc/2`**: the tilt depends on the room, so solving it needs iteration, and the room would change with every card added, shifting the whole hand as it grows.
- **Add `Bounds` to the `Layout` interface**: breaks every game's own layout for a helper that `Arrange` already makes computable.

## Consequences

- `TestLayoutsKeepRotatedCornersInsideTheSlot` checks every card's four rotated corners against the slot for stacks growing in all four directions, fans with positive, negative, wide and oversized arcs and sags, and the documented deck and hand, for each `n` up to the slot's capacity; it fails on the old code for both stacks and fans.
- A fanned hand with `Arc` set now spreads slightly less and tilts slightly more for the same slot, and a hand with `Sag` sits a little higher; games that sized slots to the old overflow see their hands pulled inside.
- A slot narrower than a tilted card keeps every fan card upright at its center, and one shorter than a tilted card drops none; neither can hold the hand inside, and `Bounds` reports the overflow.
