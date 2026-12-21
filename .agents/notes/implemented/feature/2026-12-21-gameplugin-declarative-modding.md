# Agent Note: Declarative modding contributions on gameplugin.Plugin

Status: implemented

## Problem

`pkg/gameplugin` provides deterministic, atomic, conflict-checked declarative registration for components, ECS systems, snapshot codecs, pixel effects, data table row types, console commands, resource kinds, and sound bus effects, but `gameplugin.Plugin` and `gameplugin.Host` had no integration with `pkg/modding.Surface`. Games installing Go gameplay plugins had to duplicate and wire each plugin's `HostCapability`, `ModModule`, `EventSpec`, `PrefabSpec`, and `StateKeySpec` entries manually into their modding `Surface` for `Surface.ManagerOptions` and `modding.WriteSDK`.

At the same time, `pkg/gameplugin` is linked into release builds of games that do not use modding, and `TestReleaseBuildsLinkNoTestingOrNetworkStack` in `internal/repocheck/release_deps_test.go` enforces that release builds of `pkg/gameplugin` (native and WebAssembly) never transitively depend on `net/http` or `crypto/tls` (see [gamedebug-release-deps-4185](../../implemented/architecture/2026-12-21-gamedebug-release-deps-4185.md)). Importing `pkg/modding` directly from `pkg/gameplugin` would pull `nsgo-tsx/pkg/tsx` (`net/http`, `crypto/tls`, `moejs`), `nsgo-tsx/pkg/bundler` (`esbuild`), and `pkg/online/steamworks` into every plugin host binary.

## Decision

Extract the pure, stdlib-only declarative modding spec types into `pkg/modding/modsurface`, re-export them from `pkg/modding` as Go type aliases, and wire `gameplugin.Host.ModSurface` through a narrow `gameplugin.ModSurface` interface implemented by `*modding.Surface`.

### Package boundary and type identity

- `pkg/modding/modsurface` defines `HostCapability`, `ModModule`, `FieldSpec`, `EventSpec`, `PrefabSpec`, `StateKeySpec`, `Names`, `Contributions`, and their structural validators (`ValidHostCapability`, `ValidateModuleName`, `ValidateFields`, `ValidateModModule`, `ValidateEventSpec`, `ValidatePrefabSpec`, `ValidateStateKeySpec`) with only Go standard-library imports.
- `pkg/modding` re-exports all six spec structs as Go type aliases (`type HostCapability = modsurface.HostCapability`, etc.), so plugin authors write `[]modding.HostCapability`, `[]modding.ModModule`, `[]modding.EventSpec`, `[]modding.PrefabSpec`, and `[]modding.StateKeySpec` directly on `gameplugin.Plugin` with exact compile-time type identity and zero conversions.
- `gameplugin.Host.ModSurface` has interface type `gameplugin.ModSurface` (`ModSurfaceNames() modsurface.Names` and `StageModContributions(modsurface.Contributions) (func(), error)`), following the same interface-decoupling pattern used by `gameplugin.Host.Console`. `*modding.Surface` implements `gameplugin.ModSurface`, so callers pass `&surface` directly while games without modding leave `Host.ModSurface` nil and link none of `pkg/modding`.
- `tools/gameschema` merges `pkg/modding/modsurface` doc comments into the `modkit.v1.json` schema generation (`docPkgs`), keeping the published schema descriptions unchanged; `generateDocs` also writes each `docPkgs` package under its own key in `pkg/jsonschema/schemadocs/docs.json`, which stays exact per package, so a program without the source tree can describe the aliased fields too.

### Pre-flight validation, atomicity, and merge order

- In `gameplugin.Install` Phase 1, every plugin's `ModCapabilities`, `ModModules`, `ModEvents`, `ModPrefabs`, and `ModState` are structurally validated in plugin argument order and slice declaration order. Any duplicate capability, module (checked against the live bindings in `Surface.HostModules`; a declarative `Surface.Modules` spec without a binding is not taken, so a plugin `ModModule` of the same name becomes its binding, the same pairing a host gets by setting `Surface.HostModules` directly; `Surface.Validate` refuses a binding whose capability set differs from its spec's or whose `Funcs` miss a spec export, so the published modkit matches what the Manager enforces), event, prefab, or state key within a plugin, across plugins in the batch, or against pre-existing `Host.ModSurface` entries fails immediately with `gameplugin.ErrConflict` before mutating any registry.
- When `Host.ModSurface` is non-nil (including checking for typed-nil pointers) and the batch has at least one modding contribution, `Install` verifies that every contributed `ModModule`'s required capability or capabilities exist in the union of pre-existing `Host.ModSurface` capabilities and the batch's `ModCapabilities`, then calls `Host.ModSurface.StageModContributions(plan)`.
- `(*modding.Surface).StageModContributions` defensively clones nested slices and maps, appends contributions to a staged copy of the surface, and validates the combined surface with `Surface.Validate()` (supplying a temporary `Game` title only on the validation copy if the host left `Surface.Game` empty).
- The returned commit closure runs in Phase 3, strictly after Phase 2 (`commitGlobals` for process-global `pixelfx`, `resource`, and `sound` registries) succeeds and before Phase 4 (`Plugin.Install` escape-hatch hooks). Any failure in Phase 1 or Phase 2 leaves `Host.ModSurface` and every other host or global registry untouched.
- When `Host.ModSurface` is nil, modding contributions are cleanly skipped (without requiring host-owned capabilities referenced by a plugin's `ModModules` to be declared) so games without modding need no extra wiring.

Related notes: [plugin-resource-kinds-and-bus-effects](../../implemented/architecture/2026-12-01-plugin-resource-kinds-and-bus-effects.md), [gamedebug-release-deps-4185](../../implemented/architecture/2026-12-21-gamedebug-release-deps-4185.md), [modding-host-modules](../../implemented/feature/2026-11-27-modding-host-modules.md), [mod-author-kit-1542](../../implemented/feature/2026-12-02-mod-author-kit-1542.md).

## Alternatives considered

- **Import `pkg/modding` directly from `pkg/gameplugin` with `Host.ModSurface *modding.Surface`**: Keeps everything in one package with no `modsurface` subpackage or interface, and allows reading `host.ModSurface` struct fields directly without a type assertion. Rejected because `pkg/modding` imports `nsgo-tsx/pkg/tsx` (`net/http`, `crypto/tls`, `moejs`), `nsgo-tsx/pkg/bundler` (`esbuild`), and `pkg/online/steamworks`, which breaks `TestReleaseBuildsLinkNoTestingOrNetworkStack` and bloats release binaries of games that use `pkg/gameplugin` without modding.
- **Move declarative modding registration to a separate `pkg/gameplugin/modplugin` package (like `pkg/gameplugin/devplugin`)**: Avoids touching `pkg/modding` or `pkg/gameplugin.Plugin`, keeping `pkg/gameplugin` untouched. Rejected because issue #4430 specifically calls for declarative modding fields on `gameplugin.Plugin` and `Host.ModSurface` on `gameplugin.Host` so a single plugin definition and single `gameplugin.Install` call atomically coordinate components, systems, and modding surfaces together.
- **Duplicate the five spec structs inside `pkg/gameplugin` instead of aliasing from `pkg/modding/modsurface`**: Avoids adding a subpackage under `pkg/modding`. Rejected because plugin authors would have to convert between `gameplugin.ModEvent` and `modding.EventSpec` (and likewise for capabilities, modules, prefabs, and state keys), diverging from `pkg/modding`'s types.

## Consequences

- **Benefits**: Go gameplay plugins declaratively contribute capabilities, host TSX modules, events, prefabs, and state keys alongside components and systems in one atomic `gameplugin.Install` call; `Surface.ManagerOptions` and `modding.WriteSDK` automatically pick up every installed plugin's bindings and `.d.ts` declarations; release builds of `pkg/gameplugin` keep zero dependency on `pkg/modding`, `nsgo-tsx`, `net/http`, and `crypto/tls`.
- **Costs and constraints**: `pkg/modding/modsurface` is a new experimental subpackage tracked in `stability.md`; callers that inspect concrete `*modding.Surface` fields through `host.ModSurface` (rather than holding their original `&surface` pointer) need a type assertion, matching `host.Console`.
