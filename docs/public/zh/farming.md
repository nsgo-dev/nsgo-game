---
title: 农场规则
description: 浇水后生长的作物。
group: 界面与玩法
order: 89
---

`pkg/farming` 为农场和生活模拟项目提供确定性作物规则。`CropKind` 和 `Crop` 表示分阶段生长，只有调用 `WateredDay` 才会推进，因此未浇水的日子不会让作物悄悄成熟；它不调用 `time.Now`，存档、回放和无头测试可以保持可重复。

日期时钟、季节和日历文件由 [`gametime`](gametime.md) 提供：在 `gametime.Clock` 的换日回调（例如 `Clock.Every(1, ...)`）里调用 `WateredDay`。
