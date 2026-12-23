# Agent Note: tolerance checks and maxima in numeric tests fail on NaN

Status: implemented

## Problem

Every ordered comparison with NaN is false, so a failure branch written as `if d > tol { t.Errorf(...) }` or `if math.Abs(got-want) > eps { ... }` does not fire when the code under test returns NaN, and an accumulator written as `if v > peak { peak = v }` skips a NaN so it never reaches the later check. A NaN regression in a solver, sampler or shader reference therefore passes the tests that should catch it. #5014 and #5016 fixed the error accumulators (`worst`, `maxErr`, `maxDifference`, `maxSHDiff`); #5017 covers the per-element tolerance checks and the upper bounds on physical quantities (peaks, positions, speeds, overlaps).

## Decision

In the tests of `pkg/render3d` (with `lightbake`), `pkg/physics3d`, `pkg/fluid3d`, `pkg/sound` and `pkg/anim3d`, a float comparison whose truth sends a test into `t.Error`, `t.Fatal` and their variants, or into a returned `fmt.Errorf`, is written so that NaN takes the failing side:

- `a > b` becomes `!(a <= b)` and `a >= b` becomes `!(a < b)`, wherever the comparison is reached from the condition through parentheses, `&&` and `||` only. A comparison under `!` already fails on NaN and is left alone.
- `if v > acc { acc = v }` and `if v < acc { acc = v }` become `acc = max(acc, v)` and `acc = min(acc, v)`, since the builtins propagate NaN. Clamps against a constant (`if x > 1 { x = 1 }`), `else if` arms and the slab intersection in `intersectSegmentAABB`, a reference algorithm whose result depends on skipping NaN, keep their form.

The rewrite was mechanical: a throwaway `go/packages` scan of the test files, with type information so only float operands count, emitted the edits. New tests in these packages follow the same form, and the tests in other packages are not yet converted.

## Alternatives considered

### A shared `withinTol(got, want, tol)` helper

It names the intent, and a NaN-aware helper fixes every caller at once, as `maxDifference` did in #5016. But the sites compare many shapes (vectors, `Dist`, relative errors, one-sided bounds) and each package would grow its own helper; the negated comparison keeps each check readable where it is and needs no new API.

### Explicit `math.IsNaN` guards

They state the reason at the site, but double each condition's length across more than two thousand sites. The negation is already the idiom in about 500 earlier checks.

### Also rewrite lower bounds (`if v < min { t.Fatal }`)

They share the weakness, but many are premise checks (the scene moved at all, a sample is lit) rather than tolerances, #5016 left them out, and #5017 scopes the work to tolerances and maxima; they stay a separate change.

## Consequences

- A NaN or a NaN-producing accumulator in these packages fails the matching tolerance check instead of passing it; no tolerance or test intent changes.
- Nothing enforces the form yet: a repocheck lint would have to type-check every test package to tell float from integer comparisons, and is left to a separate change. A future cleanup that "simplifies" `!(d <= tol)` back to `d > tol` reopens the hole.
- About 4,200 such comparisons remain in other packages (scenemodel, editor, sceneformat, physics, particles and others) and about 2,900 lower-bound comparisons repository-wide.
