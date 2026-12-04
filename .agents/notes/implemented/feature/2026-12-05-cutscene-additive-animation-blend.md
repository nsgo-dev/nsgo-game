# Agent Note: Additive animation clips in timelines

Status: implemented

## Problem

Timeline animation clips previously replaced keyed object channels after applying their ease weight. Reusable bob, sway, and offset animations therefore overwrote a base pose and had to be baked into separate resources.

## Decision

Animation clips expose `blend: replace|add`, with `replace` remaining the default. Additive numeric channels accumulate `weight * value` over the current pose. Scale channels use one as their identity and multiply by `1 + weight * (value - 1)`. Alpha keeps the existing [0, 1] clamp. Additive clips reject discrete frame tracks, flip channels, and boolean component fields during timeline construction. Timeline evaluation continues in file order after restoring the initial snapshot, so additive clips compose deterministically and `hold` retains their final delta.

The field is accepted only on animation clips and is represented in the generated cutscene schema. The runtime validation reports the clip's `blend` field for unsupported discrete keys.

## Alternatives considered

Keeping replacement-only clips would preserve the old surface but require authors to duplicate base motion for every layered effect. Treating scale as an additive offset would make a value of zero ambiguous and would not provide an identity key, so multiplicative composition follows the existing skeletal additive-pose convention.

## Consequences

Authors can layer numeric scene animation clips over actor and earlier animation tracks without baking combinations. Existing files and replace clips retain their behavior. Discrete and boolean properties remain explicit replacement operations, and additive component fields depend on their existing numeric representation.
