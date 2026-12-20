# Agent Note: Asset Format Lists and Validators in internal/assetformat

Status: implemented

## Problem

`pkg/importsettings` parses per-asset import sidecars, yet it imported `pkg/project`, the `game.yaml` model, only for the `TextureFormats`, `ModelTextureFormats`, `AudioFormats` and `Platforms` lists and six font and model validators. `pkg/project` imports `sceneformat`, physics, sprite, tilemap, sound, `gameplugin/manifest` and `online/eos`, so every program that builds scenes with `pkg/scenemodel` (which reads model LOD sidecars through `importsettings`) also linked the `game.yaml` model, Epic Online Services and the stdlib `net` package, and was rebuilt and retested on every change to them (#4180).

## Decision

The lists, `MaxFontSize`, the validators `ValidateFontSize`, `ValidateFontChars`, `ValidateFontCharsFrom`, `ValidateFontCharsFile`, `ValidateModelScale`, `ValidateModelTextureFormat`, and the asset path checks `ValidateFile` and `ValidatePath` live in the stdlib-only root package `internal/assetformat`. `pkg/importsettings` imports it instead of `pkg/project`.

`pkg/project` keeps every exported name by forwarding: the lists are vars that share `assetformat`'s slices, `MaxFontSize` is a const of the same value, and each validator is a one-line wrapper with the same signature and error text. Its unexported `validateAssetFile` and `validateAssetPath` forward too, so a `game.yaml` path and a sidecar path are checked by one implementation.

### Dependency rule

- `pkg/importsettings` must never import `pkg/project`. A sidecar format is a leaf; `game.yaml` integration sits above it.
- A value both formats validate belongs in `internal/assetformat`, which imports only the standard library.
- `pkg/importsettings`' `TestDependenciesExcludeProject` runs `go list -deps` on `importsettings` and `scenemodel` and fails when either reaches `pkg/project` or `pkg/online/eos`.

## Alternatives considered

- **Exporting the helpers from a new public package such as `pkg/assetformat`**: lets third-party tools share the lists. Rejected because both packages already export the names their users need (`project.TextureFormats` and so on), and a public package would add API to keep stable for no new capability.
- **Copying the lists and validators into `pkg/importsettings`**: no new package. Rejected because the two copies of the format lists and error text would drift, and the issue's whole point is that sidecars and `game.yaml` targets validate the same way.

## Consequences

- **Benefits**: `go list -deps ./pkg/importsettings` drops from 71 module packages to 3, and `pkg/scenemodel` no longer links `pkg/project`, `pkg/online/eos`, `pkg/gameplugin/manifest`, `internal/projectwalk`, `internal/semver` or `net`. Sidecar and `game.yaml` validation share one source.
- **Costs**: `project.TextureFormats` and the other lists alias `assetformat`'s slices, as they aliased their own before, so a caller that mutates one mutates the sidecar check too; nothing in the module does. Doc comments in `pkg/importsettings` still name `project.TextureFormats` and `project.Platforms`, the public spelling readers know.
