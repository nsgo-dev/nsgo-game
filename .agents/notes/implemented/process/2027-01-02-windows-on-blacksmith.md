# Agent Note: Test (Windows) on Blacksmith, in parts

Status: implemented

## Problem

`Test (Windows)` was the last job of `ci.yml` on a GitHub-hosted runner, with 4 vCPUs, one of the twenty the organization's repositories share. On `main` it took 63 minutes at the median and up to 112 (2027-01-01), three to five times as long as `Test (Linux)`, so a failure only Windows shows was known more than an hour after a merge. On pull requests, which run only the changed packages' tests ([the affected packages](2026-12-14-windows-tests-affected-packages.md)), it took 7 to 12 minutes and waited for a runner whenever the organization was busy.

## Decision

- **The jobs run on Blacksmith** (`blacksmith-8vcpu-windows-2025`, 4 vCPUs for the tools and examples), like [the Linux and macOS jobs](2027-01-01-linux-and-macos-on-blacksmith.md). `cache.yml` builds and saves the Windows cache there, since GitHub's runners and Blacksmith's do not read each other's, and no longer deletes older ones, which Blacksmith drops by itself.
- **Every package is tested in two jobs side by side**, `Test (Windows, 3D rendering)` for `pkg/render3d`, the packages under it and `pkg/scenemodel`, and `Test (Windows, other packages)` for every other package `go list` prints, so a new package needs no entry.
- **A pull request has one job in place of these two**, `Test (Windows, changed packages)`, which builds the selected packages' tests and runs the changed ones' as before. It is skipped when scope selects no package.
- **`Test (Windows, tools and examples)`** runs the tools module, the template cloned with `core.autocrlf=true` and the selected examples beside them.
- **`Test (Windows)` stands for the parts** and fails unless every one passed; the packages' job may be skipped only when scope selected none.
- `ci.yml` and `cache.yml` no longer read `NSGO_WINDOWS_RUNNER`. `release.yml` still does, and keeps its Windows jobs on GitHub's runners.

Measured on a trial branch with every package, the tools module and the selected examples, on a cache `cache.yml` had just saved (run 53157502846, 2027-01-01):

| Job | Minutes |
|---|---|
| Test (Windows, 3D rendering) | 7.5 |
| Test (Windows, other packages) | 11.2 |
| Test (Windows, tools and examples) | 5.7 |
| From the first job's start to the last one's end | 11.9 |

On one 8 vCPU machine the root module's tests alone took 15.2 minutes, after 6.2 minutes to compile them without a cache (run 53153262448). Both runs had most of the slowest tests' cases side by side ([#5329](https://github.com/nsgo-dev/nsgo-game/pull/5329)).

## Alternatives considered

- **Parts on GitHub's runners**: nothing to pay. Rejected because every push to `main` would hold several of the twenty shared runners, each with half the processors.
- **The `cirun-windows` Spot VM**: outside the shared runners too. Rejected because its image has never run this repository's suite, and a Spot VM can be taken away in the middle of a run.
- **A part of its own for `pkg/editor`**: the longest package, 8 of its part's 11 minutes. Rejected for now because it would save about two minutes of a run only `main` and the nightly run make, for a fourth machine.

## Consequences

- A push to `main` has its Windows result in about 12 minutes instead of 63 to 112.
- `ci.yml` holds none of the shared runners, so other repositories' jobs no longer wait for it.
- Blacksmith's Windows machines have one drive with about 60 GB free, shared by the checkout, the build cache and go test's work directory. The Test step prints the free space before and after.
- Going back means replacing the labels with `windows-2025` here and in `cache.yml`.
