# Agent Note: Day-night 3D adapters move from `gametime` to `gametime/daynight3d`

Status: implemented

## Problem

`pkg/gametime` is the dimension-agnostic game clock (calendar, schedules, timed events, day-night gradients), yet `daynight.go` imported `pkg/render3d` for two methods only, `DayNightSample.Apply3D` and `DayNightSample.ApplyLightRig` (issue #4178). Every program that imported `gametime` therefore linked the 3D renderer, the 3D scene graph and NSGo's GPU package: `go list -deps ./pkg/gametime` listed 289 packages. The scaffolded farm2d template imports `gametime` only for `Clock`, and that was its sole path to `render3d`. Every `render3d` change also rebuilt and retested `gametime`, and #4160 plans more 3D day-night fields that would deepen the coupling.

## Decision

- **New package `pkg/gametime/daynight3d`** holds the adapters as free functions, `ApplyDirectional(s gametime.DayNightSample, light *render3d.DirectionalLight)` and `ApplyLightRig(s gametime.DayNightSample, rig *render3d.LightRig)`, following the `mcp`/`mcp3d` split. They keep the old behaviour exactly: nil lights and rigs are no-ops, a non-finite or near-zero direction becomes `(0, -1, 0)`, and non-finite or negative colors and intensities become 0. `ApplyLightRig` still appends one directional light to an empty rig and touches only the first.
- **Helpers are duplicated, not exported**: `safeNonNeg`, `safeNormVec3` and the `1e-8` minimum squared direction length are copied as unexported helpers, because `gametime.Sample` still needs its own copies and exporting them would add API that only exists for the split.
- **`Apply2D` stays in `gametime`**: `lights2d` adds only `nsgo/core`, which `gametime` already uses for `core.Color`.
- **Field comments describe values**: `DayNightSample` and `DayNightStop` comments no longer name `render3d` types; the type comment points to `daynight3d`.
- **Guard**: `pkg/gametime/deps_test.go` (`TestDependenciesExclude3D`) fails when `go list -deps` for `gametime` contains `pkg/render3d`, `pkg/gametime/daynight3d` or `github.com/nsgo-dev/nsgo/gpu`.
- Any 3D scene helper from #4160 belongs in `daynight3d`.

## Alternatives considered

- **Keep the methods and deprecate them first** — Rejected because the methods are what links `render3d`; a deprecated method still pulls the import in. `gametime` is Experimental, so removing them in a minor release with a changelog entry is allowed, and no package, template or example in the repository calls them.
- **Hide the adapters behind a build tag** — Rejected because `go list -deps` and the API docs use default tags, and a tag would make the 3D adapters invisible to the users who need them.
- **Export the sanitising helpers from `gametime`** — Rejected; it would widen `gametime`'s API for three small functions.

## Consequences

- **Benefits**: `go list -deps ./pkg/gametime` drops from 289 to 187 packages and lists neither `render3d` nor `nsgo/gpu`, so 2D games, headless simulations and servers that use the calendar link no 3D code, and `render3d` changes no longer rebuild `gametime`.
- **Costs and known limits**: callers of `sample.Apply3D(&light)` and `sample.ApplyLightRig(&rig)` must import `daynight3d` and call `daynight3d.ApplyDirectional(sample, &light)` and `daynight3d.ApplyLightRig(sample, &rig)`. The helpers exist twice and must change together if the clamping rules change.

## Verification

`go list -deps ./pkg/gametime` contains no `render3d` or `nsgo/gpu`. `go tool nsgo test ./pkg/gametime/...` passes `TestDependenciesExclude3D`, the moved adapter cases in `daynight3d_test.go` (every 15 minutes across the cycle, bad hours, non-finite and negative sample fields, extra rig lights, nil no-ops) and `ExampleApplyLightRig`. `go tool nsgo test ./internal/repocheck/...` passes the stability table, skill package list and doc sample checks for the updated guides.
