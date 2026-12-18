---
title: 性能
description: 引擎热点路径的速度，以及如何测量。
group: 构建与发布
order: 157
---

2026-12-08 合并的四轮优化，让游戏的启动时间从 462 ms 降到约 26 ms，实测的 40 条热点路径快了 1.1× 到 646×。本页所有数字都在同一台机器上测得，对比的是每一轮合并前后的 main。

四轮分别是 [#3625](https://github.com/nsgo-dev/nsgo-game/pull/3625)（15 个核心包的 CPU 与内存分配）、[#3626](https://github.com/nsgo-dev/nsgo-game/pull/3626)（冷启动与峰值内存）、[#3631](https://github.com/nsgo-dev/nsgo-game/pull/3631)（运行时、内存、启动与体积）和 [#3633](https://github.com/nsgo-dev/nsgo-game/pull/3633)（编解码、模拟、网络与工具链）。

## 冷启动

用 `-ldflags="-s -w"` 构建 `cmd/game`，在每个位置运行 7 次 `game version`，并用 `GODEBUG=inittrace=1` 记录每个包的 `init` 开销。堆大小和分配次数不受机器负载影响；实际耗时会受影响，所以表中取中位数。

![每一轮之后 cmd/game 的冷启动](../../screenshots/performance/startup.png)

| main 的位置 | `game version` 实际耗时 | 全部包的 init：耗时 / 堆 / 分配次数 | NSGo Game 包的 init：堆 / 分配次数 | strip 后的二进制 |
|---|---:|---:|---:|---:|
| 优化前（`4fdae66`） | 462 ms | 510.3 ms / 293.4 MB / 7,911,969 | 286.35 MB / 7,838,799 | 137.53 MB |
| #3625 之后 | 456 ms | 419.9 ms / 293.4 MB / 7,912,864 | 286.36 MB / 7,839,726 | 137.79 MB |
| #3626 之后 | 27 ms | 13.3 ms / 9.6 MB / 94,110 | 2.48 MB / 20,948 | 137.88 MB |
| 其他提交（`1a60f96`） | 27 ms | 13.6 ms / 9.6 MB / 94,110 | 2.48 MB / 20,950 | 137.88 MB |
| #3631 之后 | 26 ms | 12.6 ms / 8.7 MB / 88,806 | 1.65 MB / 15,661 | 136.62 MB |
| #3633 之后 | 26 ms | 12.5 ms / 8.7 MB / 88,671 | 1.57 MB / 15,506 | 136.77 MB |

几乎全部收益来自 #3626：它把内嵌模板清单的解析、模板展示图的校验、编辑器语言包的加载和 `ktx2` 查找表的构建，从包初始化挪到了第一次使用时，NSGo Game 自身各包在 init 时分配的堆从 286 MB 降到 2.5 MB。#3631 和 #3633 又去掉了剩下的大部分，主要是把正则表达式的编译和查找表的构建推迟到第一次使用。四轮下来，二进制体积的变化不到 1%。

## Benchmark

每个 benchmark 都用 `-cpu=1`，新旧代码交替各跑三次，表中取最快的一次。#3631 新增的 benchmark 在它之前并不存在，所以对比的是 #3631 合并前后的 main；其余的对比的是 #3625 之前和 #3633 之后的 main。

![四轮优化前后每个 benchmark 的提升](../../screenshots/performance/benchmarks.png)

| Benchmark | Pull request | 优化前 | 优化后 | 提升 |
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

单核数字低估了分散到多个 goroutine 上的那部分工作。在 12 核机器上，`ktx2` 的 `TranscodeUASTC/rgba8/2048` 从 26 ms 降到 2.8 ms（9.3×），单核下是 2.0×；`render3d` 和 `render3d/lightbake` 里基于图像的光照烘焙也是同样的情况。每次调用消耗的 CPU 时间只按单核的倍数下降。

## 自己测量

在同一台机器上先后测两个提交，多跑几次取最快的一次：机器繁忙只会让结果变慢，不会变快。

```sh
git worktree add ../before 4fdae66571
go tool nsgo test ./pkg/physics3d -- -run '^$' -bench '^BenchmarkWorldSleeping$' -benchmem -cpu 1 -count 3
(cd ../before && go tool nsgo test ./pkg/physics3d -- -run '^$' -bench '^BenchmarkWorldSleeping$' -benchmem -cpu 1 -count 3)
```

启动部分：在两个提交上分别构建 `./cmd/game`，运行 `GODEBUG=inittrace=1 ./game version`。
