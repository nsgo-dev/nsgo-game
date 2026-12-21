---
title: 农场规则
description: 浇水后生长的作物。
group: 界面与玩法
order: 89
---

`pkg/farming` 为农场和生活模拟项目提供确定性作物规则。`CropKind` 和 `Crop` 表示分阶段生长，只有调用 `WateredDay` 才会推进，因此未浇水的日子不会让作物悄悄成熟；它不调用 `time.Now`，存档、回放和无头测试可以保持可重复。

日期时钟、季节和日历文件由 [`gametime`](gametime.md) 提供：在 `gametime.Clock` 的换日回调（例如 `Clock.Every(1, ...)`）里调用 `WateredDay`。

设计者可以在带版本号的作物文件里声明作物种类，而不必写 Go 代码：用 `farming.ParseCrops` 或 `farming.LoadCropsFS` 读取（格式见[文件格式](formats.md#作物)），用 `CropBook.Kind` 按 ID 查找种类；`game check` 会校验 `*.crops.yaml` 文件，以及开头注释指向作物 schema 的任意 YAML 文件。每种作物可以在 `frames` 里为每个阶段各指定一个精灵帧，`Crop.Frame(kind)` 返回作物当前阶段的帧，绘制生长过程无需自己写映射代码。`witheredFrame`、`seasons`（由 `CropKind.GrowsIn` 读取）、`regrows` 和 `yield` 是供游戏自己的枯萎与收获规则使用的数据，`WateredDay` 不读取它们。`CropKind` 带有键名相同的 `yaml` 和 `json` 标签，资源工具输出的 JSON 可以直接解码进去。
