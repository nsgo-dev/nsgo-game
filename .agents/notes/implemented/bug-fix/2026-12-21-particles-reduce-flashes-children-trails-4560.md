# Agent Note: Apply ReduceFlashes to 3D sub-emitter children and to particle trails

Status: implemented

## Problem

`ReduceFlashes` on `Emitter3D` capped the parent's particles at `ReducedFlashAlpha` and desaturated saturated red, but two parts of a 3D effect skipped it (#4560). `ensureChildEmitter3D` (`pkg/particles/emitter3d.go`) built each sub-emitter child from the rule's `Emitter3DConfig`, which has no `ReduceFlashes`, and each child's `Step` read only its own nil field, so `atStart`/`atEnd`/`atCollision`/`constant` sparks kept full opacity and pure red. `AppendTrailVertices` colored trail vertices straight from `Trail3DConfig.evaluateAt`, and `Emitter.Draw` drew 2D trails through `Trail.Draw` with no check either, so trails on capped particles still drew opaque red.

## Decision

- `Emitter3D` gains an unexported `inheritedReduceFlashes`. `reduceFlashesFunc` returns the emitter's own `ReduceFlashes`, or the inherited one when that is nil, and `reducingFlashes` evaluates it; `Step`, `Burst`, scheduled `Bursts` (`fireScheduledBursts`), `emitBatchWithParams` and `AppendTrailVertices` read `reducingFlashes`, so a child whose config schedules repeating bursts is rate-limited by the parent's func too. The parent writes its effective func into each child in `ensureChildEmitter3D`, before stepping children in `stepWithBudget`, and before recursing in `AppendTrailVertices`, so grandchildren follow and a func replaced after children exist (as `SimulatedEmitter3D.SetReduceFlashes` does) reaches them on the next step or trail build. A child whose own `ReduceFlashes` is set keeps it, and its children follow the child.
- `reduceFlashColor` (`pkg/particles/reduce_flashes.go`) desaturates through `flashcolor.DesaturateRed` and caps the alpha byte at `floor(ReducedFlashAlpha*255)`; trails carry opacity only in the color's alpha byte, so this is the trail equivalent of the particle treatment. `appendRibbon` and `appendTube` take a `reduceFlashes` flag and apply it to every vertex color, live and fading trails alike. `Trail.Draw` delegates to an unexported `draw(d, reduceFlashes)` that applies it to the solid color and every per-point color, and `Emitter.Draw` passes its own `ReduceFlashes` there.
- Tests in `pkg/particles/reduce_flashes_test.go` cover child and grandchild particles with the func on, off, and overridden by a child; a child's own scheduled bursts under the parent's func; the same through `SimulatedEmitter3D.SetReduceFlashes`, including replacing it with nil; ribbon, child tube and fading 3D trail vertices; and solid and gradient 2D emitter trails. Each fails without the fix.

## Alternatives considered

- **Copy the parent's func into the child's exported `ReduceFlashes`, as the 2D `triggerSubEmitters` does**: a child would keep a stale func after the parent's is replaced or cleared, and an inherited func could not be told apart from one the game set on the child, so the child could not follow later changes without overriding the game's choice.
- **Desaturate the trail config's color and curve keys once**: interpolating desaturated keys differs from desaturating interpolated colors, and the config would have to be rebuilt whenever the func's answer changes; per-vertex treatment matches what particles get.
- **Give the standalone `Trail` its own `ReduceFlashes`**: a `Trail` outside an emitter has no owner to follow; that is a separate API decision, so only emitter-owned trails changed.

## Consequences

- Everything an emitter draws under `ReduceFlashes` (particles, children at any depth, and trails) stays within `ReducedFlashAlpha` and free of saturated red.
- 3D sub-emitter triggers are still not burst-rate-limited, unlike 2D child bursts; `ReduceFlashes` documents rate limiting for `Burst` calls and scheduled `Bursts` only, and per-particle `constant` emission is not a burst.
