### Changed

- `pkg/text`, `pkg/tooling/texseam`, `pkg/proctex`, `pkg/sprite`, `pkg/tilemap`, `pkg/scene`: replace O(W·H·R²) SDF/blur/outline loops with O(W·H) separable EDT/box-blur algorithms, add direct pixel-slice fast paths and 4096-entry sRGB LUTs, batch consecutive same-atlas Y-sort sprite runs with zero per-frame allocations, and skip sorting already-ordered sprite batches.
- `pkg/jsonschema`, `pkg/modding`, `pkg/tooling/atlaspack`: eliminate reflection and happy-path JSON Pointer allocations in schema validation, pre-index mod overlay paths for O(1) misses and zero-alloc `Manager.Step`, and accelerate MaxRects pruning and ear-clip triangulation.
- `pkg/ai`, `pkg/spatial`, `pkg/skeletal`, `pkg/pathfind`, `pkg/pathfind3d`, `pkg/render3d`, `pkg/scenemodel`, `pkg/anim3d`, `pkg/cutscene`, `pkg/pixelfx`: add spatial indexing for perception and ORCA obstacles, flat epoch-cleared broadphase hashing, zero-alloc corridor repair, parallel LUT-based IBL/BRDF/probe/lightmap baking, cached WGSL shader modules with lazy `scenemodel` pipelines, cached `anim3d` scene bindings with lazy crossfade buffers, and shared substep spring sampling.
- `pkg/online/netplay`: ring-buffer rollback snapshots and inputs for zero steady-state allocations, and add reflection-free offset codecs and typed interpolation tracks in `worldsync`.
- `pkg/l10n`, `pkg/editor`, `internal/releaseplan`, `internal/scenemerge`, `pkg/online/liveops/schedule`: compact `l10n` scalar entries (176 B → 32 B) with lazy Chinese locale loading, downsample asset drawer thumbnails to 128×128, short-circuit idle disk-watch hashes via `os.Stat`, optimize command lookup and shortcut signature building, defer package-init regexes/SVG/theme/LUT setup, remove `pkg/placeholder` from `store_readiness`, exclude macOS from embedded `time/tzdata`, losslessly recompress bundled template PNGs, and exclude `.agents/` from the root module zip.

### Fixed

- `pkg/render3d`: guard `candidateHeap.init` against empty heaps during mesh simplification.
