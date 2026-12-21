# Agent Note: model import clip metadata

Status: implemented

## Problem

Model animation loops, clip slices and material substitutions were scattered across code instead of reviewable sidecar metadata.

## Decision

Add typed `ModelClip`/`ModelSlice`, FPS, material map and skipped-node fields to `importsettings.Model`. `Validate` lists each source animation once, gives every produced clip a unique non-empty name, refuses `name` or `loop` on a clip that has slices (each slice sets its own), and requires slices with `end` after `start` (both frames included) in ascending order without overlap; material paths stay inside the project and skipped nodes are listed once. `game assets` applies `FPS`, `Clips`, and `SkipNodes` when packing GLBs (see [per-platform overrides, model transforms, parallel builds, and pruning](../feature/2026-12-21-assetbuild-targets-model-jobs-prune-4416.md)); `scenemodel` does not remap `Materials` yet (`#4233`).

## Consequences

Import tooling and editors have a stable contract for per-clip and per-material settings without changing existing model defaults.

## Alternatives considered

- Keep settings in Go call sites, which hides them from asset review.
- Re-export every model variant, which duplicates source assets.
