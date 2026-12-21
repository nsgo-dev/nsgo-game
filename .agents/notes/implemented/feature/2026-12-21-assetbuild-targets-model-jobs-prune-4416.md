# Agent Note: Per-platform image overrides, model node/clip transforms, parallel asset builds, and unused-asset pruning

Status: implemented

## Problem

Four asset-pipeline contracts were only partially wired:

1. `importsettings.Image.MaxSize` and `Image.Targets` were parsed and validated, but `assetbuild.Builder` had no `Platform` field and ignored both during texture and model packing; `releaseplan` never rebuilt platform-specific textures per preset.
2. `importsettings.Model.SkipNodes`, `Model.Clips`, and `Model.FPS` were parsed and validated (see [model import clip metadata](../architecture/2026-11-29-model-import-clips-1430.md)), but `assetbuild`'s GLB packer never pruned nodes, sliced/renamed clips, or resampled keyframes.
3. `assetbuild.Builder.Build` executed every independent target sequentially with no concurrency control.
4. `refs.Project.UnreferencedAssets()` was only surfaced in the editor asset drawer, leaving no CLI check (`game check`) or opt-in release pruning (`game release`) for dead assets.

## Decision

Wire all four capabilities across `pkg/importsettings`, `pkg/tooling/assetbuild`, `internal/releaseplan`, and `internal/gamecli` (keeping `Model.Materials` out of scope for `#4233`):

- **Per-platform image overrides & `MaxSize` downscaling**:
  - `(*importsettings.Image).ForPlatform(platform)` resolves `Targets[platform]` over base `Filter`, `Format`, `MaxSize`, `Mipmaps`, and `SRGB` (nil-safe, no `pkg/project` dependency).
  - `assetbuild.Builder.Platform` validates against `project.Platforms` and flows into `Builder.texture` and `Builder.model` (for external images when `TextureFormat` is set). Both include resolved `MaxSize` and `Platform` in the target's incremental cache key so switching platforms invalidates and separates cache entries cleanly.
  - `downscaleMaxSize` preserves aspect ratio without ever upscaling, using a deterministic pure-Go area-weighted box filter (alpha-premultiplied in linear light when `srgb` is true to prevent transparent fringe bleeding, and independent per-channel geometric averaging when `srgb` is false to preserve packed linear data maps).
  - `game assets` adds `-platform` (defaulting to `-preset`'s platform when `-preset` is set; refused with a clear error when combined with delegated `dataTables` targets). `releaseplan.Build` splits multi-platform presets when any texture or model image sidecar defines `image.targets`, and `PreparePresetBuild` snapshots only the overridden texture/model outputs, runs `(*assetbuild.Builder).BuildPlatformOverrides` against the full `assets` config (preserving full reader ownership for dual atlas+texture images and avoiding mutations or stale-target pruning on the shared build cache), and restores them on cleanup.
- **Model `SkipNodes`, `Clips`, and `FPS` in `packGLB`**:
  - `modelSettings` keys `Platform`, `FPS`, `Clips`, and `SkipNodes` into the build cache.
  - `pruneSkippedNodes` removes matching nodes and their descendants before scaling, remaps every node index in `scenes`, `nodes.children`, `skins` (`joints`/`skeleton`), `MSFT_lod`, `VRMC_springBone`, `animations.channels`, and `KHR_animation_pointer` `/nodes/<idx>/...` pointers, drops skins unused by surviving nodes, and refuses skipping a joint still referenced by a kept skin.
  - `processModelAnimations` validates source clip names and `fps > 0` for slices, slices frame ranges `[Start, End]` rebased to `t = 0`, resamples channels and pointers at `FPS` using `gltf`'s samplers (preserving `STEP` interpolation and quaternion hemisphere continuity), writes `extras.loop` when `Loop != nil`, appends float32 `bufferViews`/`accessors` (with `min`/`max` on input time accessors), and verifies every packed GLB via `gltf.Load(glb, nil)`.
- **Parallel asset builds (`Builder.Jobs`)**:
  - `Builder.Jobs` defaults to sequential (`<= 1`) so existing library callers preserve fail-fast partial-build semantics; `game assets -jobs` defaults to `runtime.GOMAXPROCS(0)` when `0`.
  - Independent Phase 1 targets (atlases, textures, audio, fonts, models, data tables) run in a bounded worker pool with a pointer-held `toolMemo` mutex guarding audio encoder tool memoization (keeping `Builder` safe to copy by value), followed by a deterministic sequential commit pass (`removeStale`, `extraPages`, `extraDataTables`, duplicate output checks, `Report.Targets`, `cache.Targets`, and declaration-order `errors.Join` aggregation) before `Manifest` and `Remote`. Outputs, reports, and cache YAML are byte-for-byte identical between `Jobs: 1` and `Jobs: N`.
- **Unused-asset check and opt-in release pruning**:
  - `game check -unused` (with repeatable/comma-separated `-keep` globs validated via `project.ValidateAssetPattern`) reports unreferenced assets from `refs.Project.UnreferencedAssets()` as problems.
  - `game release -prune-unused` (with `-keep`, wired through `releaseplan.Options.PruneUnused`/`Keep`) computes `Plan.PrunedAssets` / `PresetBuild.PrunedAssets`, excludes shipped pruned paths from generated manifests, asset delivery measurements/caps, and staged `resources/` during `nsgo build`, restoring them on cleanup.

## Alternatives considered

- **Separate cache files per platform (`.game/assets-cache-<platform>.yaml`)**: Avoids invalidating one cache entry when switching platforms, but adds unmanaged dotfiles and diverges from `project.Assets.CachePath()`. Keying `Platform` and `MaxSize` into the existing single cache entry keeps `assets.cache` schema version 1 unchanged and guarantees rebuilding whenever the workspace's on-disk target switches platform.
- **Defaulting `Builder.Jobs == 0` to `GOMAXPROCS` inside `assetbuild`**: Faster for direct library callers, but breaks fail-fast partial-build ordering (`TestFailureKeepsWhatWasBuilt`) when a caller uses a zero-value `Builder{}`. Keeping `Builder.Jobs <= 1` sequential while defaulting `game assets -jobs 0` to `runtime.GOMAXPROCS(0)` preserves library compatibility and gives CLI users parallel builds by default.
- **Adding `keepUnused` to `game.yaml` instead of CLI `-keep`**: Would require schema version/field edits in `pkg/project` alongside unrelated PRs; a repeatable/comma-separated `-keep` flag mirrors `-target` and `-set` idioms in `internal/gamecli` and works identically on both `game check -unused` and `game release -prune-unused`.

## Consequences

- **Benefits**: Single-source image and model sidecars now drive real per-platform texture compression/resizing, GLB node pruning, and clip slicing/resampling; multi-target asset builds scale across cores with deterministic byte-identical outputs; teams can audit dead assets in CI (`game check -unused`) and omit them from shipped bundles (`game release -prune-unused -keep ...`).
- **Costs**: `PreparePresetBuild` briefly mutates platform-overridden texture/model outputs (and stages pruned `resources/` files) during `nsgo build`, relying on `cleanup()` restoration as existing preset staging already does. `Model.Materials` remapping remains deferred to `#4233`.
