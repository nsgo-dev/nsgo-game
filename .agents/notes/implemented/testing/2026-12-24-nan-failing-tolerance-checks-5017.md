# Agent Note: tolerance checks and maxima in numeric tests fail on NaN

Status: implemented

## Problem

Every ordered comparison with NaN is false, so a failure branch written as `if d > tol { t.Errorf(...) }` or `if math.Abs(got-want) > eps { ... }` does not fire when the code under test returns NaN, and an accumulator written as `if v > peak { peak = v }` skips a NaN so it never reaches the later check. A NaN regression in a solver, sampler or shader reference therefore passes the tests that should catch it. #5014 and #5016 fixed the error accumulators (`worst`, `maxErr`, `maxDifference`, `maxSHDiff`); #5017 covers the per-element tolerance checks and the upper bounds on physical quantities (peaks, positions, speeds, overlaps).

## Decision

In the tests of `pkg/render3d` (with `lightbake`), `pkg/physics3d`, `pkg/fluid3d`, `pkg/sound` and `pkg/anim3d`, a float comparison whose truth sends a test into `t.Error`, `t.Fatal` and their variants, or into a returned `fmt.Errorf`, is written so that NaN takes the failing side:

- `a > b` becomes `!(a <= b)` and `a >= b` becomes `!(a < b)`, wherever the comparison is reached from the condition through parentheses, `&&` and `||` only. A comparison under `!` already fails on NaN and is left alone.
- `if v > acc { acc = v }` and `if v < acc { acc = v }` become `acc = max(acc, v)` and `acc = min(acc, v)`, since the builtins propagate NaN. Clamps against a constant (`if x > 1 { x = 1 }`), `else if` arms and the slab intersection in `intersectSegmentAABB`, a reference algorithm whose result depends on skipping NaN, keep their form.

The rewrite was mechanical: a throwaway `go/packages` scan of the test files, with type information so only float operands count, emitted the edits. New tests follow the same form; #5034 converts the other packages and the lower bounds, and [a repocheck lint](2026-12-25-nan-blind-check-lint-5034.md) enforces it.

## Alternatives considered

### A shared `withinTol(got, want, tol)` helper

It names the intent, and a NaN-aware helper fixes every caller at once, as `maxDifference` did in #5016. But the sites compare many shapes (vectors, `Dist`, relative errors, one-sided bounds) and each package would grow its own helper; the negated comparison keeps each check readable where it is and needs no new API.

### Explicit `math.IsNaN` guards

They state the reason at the site, but double each condition's length across more than two thousand sites. The negation is already the idiom in about 500 earlier checks.

### Also rewrite lower bounds (`if v < min { t.Fatal }`)

They share the weakness, but many are premise checks (the scene moved at all, a sample is lit) rather than tolerances, #5016 left them out, and #5017 scopes the work to tolerances and maxima; they stay a separate change.

## Consequences

- A NaN or a NaN-producing accumulator in these packages fails the matching tolerance check instead of passing it; no tolerance or test intent changes.
- `internal/repocheck`'s `TestFloatChecksFailOnNaN` type-checks every test package and fails on a check written without NaN handling; it exempts classifiers (an if whose body does more than fail, or whose else branch fails too), which #5043 and #5055 showed the mechanical rewrite should not have negated.
