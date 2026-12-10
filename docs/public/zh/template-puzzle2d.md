---
title: puzzle2d 模板
description: 带 YAML 关卡、撤销和星级的滑行解谜。
group: 项目模板
order: 168
---

火花一直滑行到被墙挡住为止，并点亮途经的每一盏灯；在步数用完之前点亮一关的所有灯即过关，滑进虚空或步数用完时仍有灯未亮则失败。由于 HUD、棋盘和底部操作栏纵向堆叠，根作用域在手机上请求竖屏方向（`cx.RequestOrientation(core.OrientationPortrait)`）。这个模板展示解谜游戏如何成长：规则在 `board.go` 中，每一步都是 `undo.History` 的一个操作，可以精确地撤销和重做；关卡在 `levels.yaml` 中，这是一个带版本号、拒绝未知字段并有规范形式的 YAML 文件，由 `levels.go` 读写；输入映射在 `game.yaml` 中，绑定到 `input.Actions`，滑动手势来自 `input.GestureRecognizer`；移动由固定步长 `gameloop.Loop` 上的 `tween` 播放动画；每关的星级用 `save` 保存。要修改游戏，可以在 `levels.yaml` 中增改关卡，测试会检查每一关都能在标准步数内完成；运行 `go tool game playtest` 可通过 `playtest.yaml` 与 `playtest_test.go` 验证可解性、难度顺序、意外捷径和超出标准步数；在 `game.yaml` 中重新绑定操作；在 `board.go` 中添加新的格子类型并在 `draw.go` 中绘制它。模板的 README 列出了全部操作、关卡格式和每个文件。

## 保存进度

Spark Slide 会保存每关获得的最高星级。如果进度由更新版本的游戏写入，或无法恢复，游戏会保留原有存档，仍可在本次游玩中继续闯关。提示会在选关和闯关时持续显示。更新游戏后即可打开较新版本的存档。

写入失败时，本次获得的星级会保留到游戏关闭。若存储空间已满，请先腾出空间，再选择**重试保存**，写入当前进度。打开**存档详情**可查看槽位错误、游戏版本和构建号，还可复制这些信息供技术支持使用。中英文提示文案位于 `strings/`。
