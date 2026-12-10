---
title: 农场规则
description: 季节，以及浇水后生长的作物。
group: 界面与玩法
order: 89
---

`pkg/farming` 为农场和生活模拟项目提供确定性规则。`Calendar` 根据显式时长推进版本化季节，在达到配置的天数后进入下一个季节。`CropKind` 和 `Crop` 表示分阶段生长，只有调用 `WateredDay` 才会推进，因此未浇水的日子不会让作物悄悄成熟。两个 API 都不调用 `time.Now`，存档、回放和无头测试可以保持可重复。
