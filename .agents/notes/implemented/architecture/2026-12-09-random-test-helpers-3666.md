# Agent Note: random's assertion helpers move to random/randomtest

Status: implemented

## Problem

`pkg/random/determinism.go` defines `AssertDeterministic` and `AssertDeterministicSteps`, which take a `testing.TB`, so package `random` imports `testing`. `random` is imported by `pathfind`, `ai`, `resource`, `procgen` and `pathfind3d`, and through them by `sceneformat`, so every program that loads a scene links `testing` and its package state. A headless renderer built on `sceneformat` (#3655) cannot keep `testing` out of `go list -deps` (#3666). `random` is the only package on that path importing `testing`.

## Decision

- `pkg/random/randomtest` holds `AssertDeterministic` and `AssertDeterministicSteps` with the same signatures and failure messages. They call `random.CompareRuns` and `random.CheckSteps`, which, with `CheckStepsRuns` and `Mismatch`, stay in `random` because they need no `testing`.
- `random` is a stable package, so its two helpers follow the deprecation policy in `docs/en/stability.md`: this release keeps them, unchanged, with a `Deprecated:` paragraph naming the `randomtest` replacement. They keep their own code because `randomtest` imports `random`, so `random` cannot call it.
- The next minor release removes them from `random`, which drops `random`'s `testing` import, and adds a test that `go list -deps` of `./pkg/random` and `./pkg/sceneformat`, natively and for js/wasm, holds no `testing` or `testing/...` package, in the style of `softraster`'s `TestDependenciesExcludeTestingAndMCP`. That test cannot pass before the removal.
- The module's own tests and the tutorial call `randomtest`. The project templates in `template/` and their copies in `internal/gamecli/_templates` call `random.CheckSteps` and `random.CompareRuns` and fail with the same messages themselves: CI also builds a game from each template against the `game` release its `go.mod.tmpl` pins, which has no `randomtest`, and after the removal the in-repository runs will have no `random.AssertDeterministic`.
- Test-only helpers that need `testing.TB` go in a `*test` package next to the package they test, as `save/savetest` and the `storetest` packages already do.

## Alternatives considered

- Remove the two functions from `random` now: `random` stops importing `testing` a release earlier, which is what #3655 wants, but it breaks a stable package without a deprecation release, which the stability policy forbids and the apidiff check reports as disallowed.
- Replace `testing.TB` in the signatures with a local interface holding `Helper` and `Fatalf`: callers passing `*testing.T` would still compile, but it is still an incompatible signature change for apidiff and a second, odd-looking way to take a test handle.

## Consequences

- Until the next minor release, a program that imports `random` or `sceneformat` still links `testing`; #3666 stays open until the removal lands.
- Existing callers of `random.AssertDeterministic` keep compiling for one release, and gopls and staticcheck point them at `randomtest`.
- The templates spell out the four-line `CheckSteps` / `CompareRuns` check instead of one helper call. They can move to `randomtest` once a release that has it is what `go.mod.tmpl` pins.
