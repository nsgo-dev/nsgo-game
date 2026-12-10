---
title: Tap2D 模板
description: 面向手机和网页的一触式无尽游戏。
group: 项目模板
order: 167
---

Tap2D 是面向手机、网页门户和小游戏容器的竖屏一触式无尽游戏。玩家点击让角色在车道之间移动，躲开不断靠近的障碍物。每次操作通过 `input.Haptics` 播放触觉反馈，本地化的游戏结束界面提供即时重试以及可选的 `liveops.Ads` 激励续关与频控插屏广告钩子，最高分通过 `save.Store` 跨会话保存。

## 展示内容

- 全屏场地接收触控和鼠标按下且不重复触发，`input.Actions` 把同一个点击绑定到空格、回车和手柄南键。
- `input.Haptics` 在每次点击时播放轻触觉反馈，游戏结束时播放失败反馈，激励续关成功后播放成功反馈。
- `gameloop.Loop` 以固定频率推进确定性的对局规则。
- `resources/data/difficulty.yaml` 用严格的带版本 YAML 保存速度、分数增幅、障碍间距和宽度（拒绝未知字段、非有限数值和多余文档）。
- 本地化的游戏结束界面（`strings/`）提供即时重试，并在接入广告宿主时通过 `liveops.Ads` 提供激励续关钩子（未接入时安全无操作），仅在 `liveops.AdRewarded` 时恢复对局，并在重试时执行插屏频控上限。
- `save.Store` 在会话之间保存最高分。
- 无头 `nsgotest` 通关测试覆盖触控、鼠标和空格键玩到游戏结束并重试、触觉反馈、激励续关与频控插屏广告、难度校验、障碍移动和画布输出。

## 保存最高分

如果最高分存档由更新版本的游戏写入，或无法恢复，Tap2D 会保留原有存档，并在本次游玩中记录新分数。更新游戏后即可打开较新版本的存档。

写入失败时，选择**重试保存**可写入当前最高分。如果提示存储空间已满，请先腾出空间。打开**存档详情**可复制槽位错误、游戏版本和构建号，供技术支持使用。中英文提示文案位于 `strings/`。

在 `template/tap2d/template` 中运行 `go tool nsgo dev`，或运行 `go tool nsgo test ./...`。可以把 `game.go` 中的程序化矩形替换为游戏美术，并在 `tapOptions` 中传入 `liveops.AdHost`（例如网页门户或小游戏广告宿主）以启用激励续关和频控重试插屏广告。

## 性能与 CI 预算

Tap2D 保持 gameplay 资源组很小，并使用程序化矩形，因此重试不会重新加载场景或再次下载资源。在模板模块中运行 `go tool nsgo test -run '^$' -bench '^BenchmarkRunStep$' ./...` 执行固定步基准。无头回归测试 `TestRetryIsPlayableOnTheNextFixedFrame` 会在游戏结束后推进一个 60 Hz 固定步，并验证再次点击立即得到一分。

每晚 CI 会通过 `go tool game size` 强制检查发布版 WebAssembly 体积预算（[`tools/benchmarks/tap2d-web-budget.json`](../../../tools/benchmarks/tap2d-web-budget.json)），并通过 `tools/startupcheck` 强制检查慢速 4G 下的 Web 首帧与首次可玩时间预算（[`tools/benchmarks/tap2d-startup-budget.json`](../../../tools/benchmarks/tap2d-startup-budget.json)）。具体任务与命令见[包体积预算](package-size-budgets.md)。
