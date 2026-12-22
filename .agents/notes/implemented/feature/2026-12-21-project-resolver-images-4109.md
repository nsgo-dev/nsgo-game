# Agent Note: project.Resolver loads tile images

Status: implemented

## Problem

`project.Resolver`, which the editor and `game deps` build a project's scenes with, read files but did not implement `sceneformat.ImageResolver`, so every image of a YAML tileset, Tiled or LDtk map built through it was a bare `core.ImageSource{URI: path}` (#4109). The software rasterizer draws only in-memory images and counts URI ones in `Skipped.Images`, so headless renders of a project scene (MCP screenshots, golden tests, Kiln) drew tilemaps empty unless each caller wrapped the resolver itself.

## Decision

- **Image**: `Resolver.Image(p)` returns `core.ImageSource{URI: p, Data: bytes}` from the project file system. Keeping `URI` lets Tiled and LDtk encoders write the path back unchanged. `softraster` already decodes `Data`, so the second proposal in the issue needs no change.
- **Missing files**: a path that is not valid in an `fs.FS`, or names no file, gives `{URI: p}` with no error, as a resolver without `Image` does, so a missing image draws nothing instead of failing `Build` in the editor; `game check` reports it. Other read errors, such as a directory, are returned.
- **Cache**: each path's bytes are kept with the file's size and modification time and returned as the same slice while both match, until `Refresh`. The editor's tileset grid and inspector call `Image` per tile per render, and its tileset editor hashes `Data` by pointer, so a fresh read per call would hit the disk and change the hash every frame; the stat check still shows an image re-saved by an external tool without waiting for `Refresh`, which the editor runs only when its project tree or assets change.
- **Tile palette**: the editor's `TilePalette` cache, which kept `FileResolver` bytes across calls, now caches what either the `ImageResolver` or the `FileResolver` branch returns, so a `project.Resolver` with `Image` keeps the no-read-per-call behavior.

## Alternatives considered

- **Read on every call, as `ReadFile` does**: simplest, but the editor's per-tile `Image` calls would read each image from disk every render and give the GPU new bytes each time.
- **Cache until `Refresh` only, as atlases are**: no stat per call, but an image re-saved outside the editor would stay stale in the scene view, which it did not before because the editor's live resolver read the file on each build.
- **Return an error for a missing image**: matches the runtime's preload resolver, but a scene with one missing tile image would stop building in the editor, where it built and drew without that image before.

## Consequences

- **Benefits**: `sceneformat.RenderBuilt` and `softraster.Rasterize` draw the tiles of a scene built through `project.Resolver` with `Skipped.Images == 0`; Kiln and other callers can drop their `Image` wrappers. Runtime builds use `pkg/assets`' own resolver and are unchanged.
- **Costs and known limits**: a `Resolver` keeps every image it has loaded in memory until `Refresh`. A file rewritten with the same size and modification time, which a coarse-mtime file system allows within one tick, is served stale until `Refresh`. Line2d, polygon2d and light2d textures built through a `project.Resolver` now carry bytes as well, and a missing tiling_sprite or nineslice image, which failed `Build` through `ReadFile`, now draws nothing as it already did through the editor's live resolver.

## Verification

- `go tool nsgo test ./pkg/project/ -- -run 'TestResolverImage'`: a YAML tileset, a Tiled `.tmx` and an LDtk map built through `project.NewResolver` and rasterized draw their tile color with `Skipped.Images == 0`; `Image` returns the same bytes for an unchanged file, re-reads after a modification-time change and after `Refresh`, returns a bare URI for missing, outside and absolute paths, and an error for a directory.
- `go tool nsgo test ./pkg/editor/`: the tile palette still reads its image once across repeated calls and again after `filesRev` changes (`TestTilePaletteCachesDiskReadsAndReviewCachesPerimeters`).
