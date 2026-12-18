---
title: Performance
description: How fast the engine's hot paths are, and how that is measured.
group: Build & Release
order: 157
---

Four optimization rounds merged on 2026-12-08 made a game start in about 26 ms instead of 462 ms and sped up 40 measured hot paths by 1.1× to 646×. Every number on this page was measured on one machine by comparing main just before a round with main just after it.

The rounds are [#3625](https://github.com/nsgo-dev/nsgo-game/pull/3625) (CPU and allocations in 15 core packages), [#3626](https://github.com/nsgo-dev/nsgo-game/pull/3626) (cold start and peak memory), [#3631](https://github.com/nsgo-dev/nsgo-game/pull/3631) (runtime, memory, startup and footprint) and [#3633](https://github.com/nsgo-dev/nsgo-game/pull/3633) (codecs, simulation, networking and tooling).

## Cold start

`cmd/game`, built with `-ldflags="-s -w"`, runs `game version` 7 times at each point, and `GODEBUG=inittrace=1` reports what every package's `init` costs. Heap and allocation counts do not depend on machine load. Wall time does, so the table gives the median.

![Cold start of cmd/game after each round](../../screenshots/performance/startup.png)

| main at | `game version` wall time | All package init: time / heap / allocations | NSGo Game package init: heap / allocations | Stripped binary |
|---|---:|---:|---:|---:|
| Before (`4fdae66`) | 462 ms | 510.3 ms / 293.4 MB / 7,911,969 | 286.35 MB / 7,838,799 | 137.53 MB |
| After #3625 | 456 ms | 419.9 ms / 293.4 MB / 7,912,864 | 286.36 MB / 7,839,726 | 137.79 MB |
| After #3626 | 27 ms | 13.3 ms / 9.6 MB / 94,110 | 2.48 MB / 20,948 | 137.88 MB |
| Other commits (`1a60f96`) | 27 ms | 13.6 ms / 9.6 MB / 94,110 | 2.48 MB / 20,950 | 137.88 MB |
| After #3631 | 26 ms | 12.6 ms / 8.7 MB / 88,806 | 1.65 MB / 15,661 | 136.62 MB |
| After #3633 | 26 ms | 12.5 ms / 8.7 MB / 88,671 | 1.57 MB / 15,506 | 136.77 MB |

Almost all of the gain comes from #3626, which moved the parsing of the embedded template manifests, the validation of the templates' gallery images, editor locale loading and the `ktx2` lookup tables out of package initialization and into their first use: the heap allocated by NSGo Game's own packages at init fell from 286 MB to 2.5 MB. #3631 and #3633 removed most of what was left, mainly by compiling regular expressions and building tables on first use instead of at init. Binary size moved by less than 1% across all four rounds.

## Benchmarks

Each benchmark ran with `-cpu=1`, three times, alternating between the old and new code, and the table keeps the fastest run of each. Benchmarks that #3631 added did not exist before it, so they compare main just before #3631 with main just after it; all the others compare main before #3625 with main after #3633.

![Speedup per benchmark, before and after the four optimization rounds](../../screenshots/performance/benchmarks.png)

| Benchmark | Pull request | Before | After | Speedup |
|---|---|---:|---:|---:|
| `modding` `ContentOverlayOpenMiss` | #3631 | 288.0 µs | 446 ns | 646× |
| `replay` `Encode` | #3633 | 253.6 µs | 622 ns | 408× |
| `tooling/texseam` `HeightBlur` | #3631 | 50.28 ms | 278.8 µs | 180× |
| `particles` `MarshalConfigYAML` | #3633 | 260.3 µs | 2.1 µs | 122× |
| `text` `GenerateSDF` | #3631 | 19.32 ms | 158.9 µs | 122× |
| `proctex` `GenerateGradientHorizontal` | #3631 | 2.20 ms | 20.3 µs | 108× |
| `replay` `Decode` | #3633 | 136.2 µs | 1.7 µs | 81× |
| `online/netplay` `Interest64Peers5000Entities/Unfiltered` | #3625 | 22.10 ms | 319.1 µs | 69× |
| `rhythm` `ParseBeatMap` | #3633 | 4.92 ms | 90.6 µs | 54× |
| `postfx` `BloomReference` | #3625 | 50.24 ms | 941.4 µs | 53× |
| `statedump` `Encode1000Entities` | #3626 | 37.23 ms | 724.6 µs | 51× |
| `online/gameserver` `MatchmakerProperties10K` | #3633 | 758.86 ms | 16.14 ms | 47× |
| `scenemodel` `NewRenderer` | #3631 | 22.52 ms | 550.2 µs | 41× |
| `physics3d` `WorldSleeping` | #3625 | 1.55 ms | 40.0 µs | 39× |
| `render3d` `GenerateBRDFLUTWithSamples` | #3631 | 26.04 ms | 730.3 µs | 36× |
| `tooling/atlaspack` `MaxRectsInsert250` | #3631 | 8.16 ms | 236.2 µs | 35× |
| `online/achievements` `EncodeProgress` | #3633 | 279.9 µs | 10.0 µs | 28× |
| `postfx` `EffectReferences` | #3625 | 15.85 ms | 1.54 ms | 10× |
| `physics` `RigidWorldSleeping` | #3625 | 178.5 µs | 17.7 µs | 10× |
| `lights2d` `Lights2D32Lights200NormalSprites` | #3625 | 16.09 ms | 1.68 ms | 9.6× |
| `tilemap` `ChunkedWalker10000CachedDraw` | #3631 | 285.1 µs | 29.8 µs | 9.6× |
| `render3d` `UploadTextureWithMipmaps` | #3626 | 374.5 µs | 44.6 µs | 8.4× |
| `online/liveops` `CloudSyncUpToDate` | #3633 | 743.8 µs | 98.4 µs | 7.6× |
| `procgen` `WFC64x64` | #3625 | 187.95 ms | 33.35 ms | 5.6× |
| `render3d` `ComputeIrradianceSH` | #3631 | 3.55 ms | 661.6 µs | 5.4× |
| `jsonschema` `Validate` | #3631 | 272.4 µs | 69.7 µs | 3.9× |
| `rts` `WholeFlowField1024` | #3625 | 123.92 ms | 32.72 ms | 3.8× |
| `render3d` `SimplifyMesh100k` | #3625 | 491.55 ms | 157.95 ms | 3.1× |
| `pathfind` `JPS1024` | #3625 | 7.28 ms | 2.41 ms | 3.0× |
| `render3d` `QueueBuildWithLODViewProj` | #3631 | 223.7 µs | 83.5 µs | 2.7× |
| `physics3d` `NewConvexHull` | #3633 | 1.50 ms | 628.7 µs | 2.4× |
| `save` `SaveAsync5MBEngineGoroutine` | #3626 | 10.16 ms | 4.71 ms | 2.2× |
| `sprite` `SpriteEffects/outline1_32x32` | #3631 | 5.7 µs | 2.7 µs | 2.1× |
| `ktx2` `TranscodeUASTC/rgba8/2048` | #3625 | 25.14 ms | 12.87 ms | 2.0× |
| `scene` `SceneYSortBuild100x100` | #3631 | 745.0 µs | 394.1 µs | 1.9× |
| `spatial` `HashQuery1000` | #3631 | 191 ns | 104 ns | 1.8× |
| `physics3d` `World2000Boxes` | #3625 | 35.95 ms | 23.73 ms | 1.5× |
| `world3d` `TerrainLOD4096ColdBuild` | #3626 | 892.0 µs | 680.7 µs | 1.3× |
| `save` `Save5MB` | #3626 | 38.97 ms | 32.56 ms | 1.2× |
| `voxel` `MeshChunkWithLighting` | #3633 | 54.8 µs | 50.2 µs | 1.1× |

Single-core numbers understate the work that the rounds spread across goroutines. On a 12-core machine, `ktx2` `TranscodeUASTC/rgba8/2048` went from 26 ms to 2.8 ms (9.3×) against 2.0× on one core, and the image-based lighting bakes in `render3d` and `render3d/lightbake` gain in the same way. CPU time per call only falls by the single-core factor.

## Measuring it yourself

Compare two commits on the same machine, one after the other, and keep the fastest of several runs, since a busy machine slows runs down but never speeds them up:

```sh
git worktree add ../before 4fdae66571
go tool nsgo test ./pkg/physics3d -- -run '^$' -bench '^BenchmarkWorldSleeping$' -benchmem -cpu 1 -count 3
(cd ../before && go tool nsgo test ./pkg/physics3d -- -run '^$' -bench '^BenchmarkWorldSleeping$' -benchmem -cpu 1 -count 3)
```

For startup, build `./cmd/game` at both commits and run `GODEBUG=inittrace=1 ./game version`.
