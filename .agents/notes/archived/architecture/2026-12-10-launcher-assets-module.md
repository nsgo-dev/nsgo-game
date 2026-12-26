# Agent Note: Launcher assets in a required data module

Status: implemented
Archived: 2026-12-27

## Problem

`pkg/launcher` embedded its gallery covers and Kiln example scenes from `pkg/launcher/assets`: about 10.7 MB of JPEGs, glTF models and textures in the root module zip. With them the zip reached about 48 MB against the 41 MB budget, and `TestRootModuleZipFitsBudget` failed on main.

The same tree also carried Khronos' DamagedHelmet, which is CC-BY-NC-4.0 and which the [DamagedHelmet note](../feature/2026-11-25-render3d-ibl-hdr-damaged-helmet.md) keeps out of the Apache-2.0 root module, and CC-BY-4.0 models with no attribution.

## Decision

The files live in `pkg/launcher/launcherassets`, a nested module (`github.com/nsgo-dev/game/pkg/launcher/launcherassets`) that embeds them and returns them from `FS()`. The root module requires it at a pseudo-version of a main commit, so `pkg/launcher`, and every binary built from it, still carries the files and works offline, while the root module zip leaves them out. `go.work` lists the module, so a checkout builds against the files on disk.

- **Updating the files** takes two pull requests: one changes `pkg/launcher/launcherassets` and merges; the next moves the root `go.mod` (and `tools/go.mod`, which builds `pkg/launcher` through `tools/gameschema`) to that merge commit's pseudo-version with `GOWORK=off go get` and `go mod tidy`. Until the second lands, `GOWORK=off` builds and downloaded copies of the root module use the previous files.
- **No tag**: a pseudo-version resolves an untagged subdirectory module, so a root release never needs a `pkg/launcher/launcherassets/vX.Y.Z` tag.
- **Licenses**: every third-party model directory keeps its upstream `LICENSE.md`, and the module's `CREDITS.md` names the author, license, source and changes of every model under `kiln/models`; `TestKilnExampleModelsAreCredited` in `pkg/launcher` fails when a model lacks either. Only models whose license allows commercial redistribution belong here, which is why the `scifi-helmet` example (CC0-1.0 SciFi Helmet) replaces the DamagedHelmet one.

## Alternatives considered

1. **Raise the zip budget**: one line and no new module. Rejected because every download of the root module, including users who never run the launcher, would keep paying for the launcher's art, and the CC-BY-NC-4.0 helmet would stay in an Apache-2.0 module.
2. **Fetch the art at run time**: the smallest modules. Rejected because the launcher must work offline, and the Kiln examples materialize real files for the `kiln` CLI.
3. **A test-only stub module like `pkg/render3d/testdata/damagedhelmet`**: no `require`, no two-step updates. Rejected because the launcher reads the files at run time, not only in tests, so a downloaded root module must be able to build them in.

## Consequences

- Measured on main at 3ba4ed21c, the root module zip drops from 48,058,090 bytes in 8,137 files to 37,721,881 bytes in 7,941 files, under the budget in `tools/benchmarks/module-zip-budget.json` ([Root module zip exclusions](2026-11-29-module-zip-exclusions.md)).
- Building `pkg/launcher` from a downloaded root module also downloads the launcherassets module, about 12 MB zipped.
- Changing the launcher's art costs two pull requests, and the root `go.mod` lags the files on main until the second merges.
