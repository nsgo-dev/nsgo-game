---
title: 存档、数据与无障碍
description: 保存玩家进度，用表格调整数值，翻译游戏并做好无障碍。
group: 核心概念
order: 29
---

把玩家进度保存在带版本的存档槽中。同一段代码在包括 Web 在内的所有目标平台上都能用：

```go
type Progress struct {
	Level int `json:"level"`
	Coins int `json:"coins"`
}

store := save.NewStorageStore(cx.Storage(), "mygame", save.WithVersion(1))
if err := store.Save("slot1", Progress{Level: 3, Coins: 120}); err != nil {
	return err
}
```

存档结构变化时，提高版本号并添加迁移，旧存档就能继续加载。

## 把数值移出代码

把敌人、道具和价格写成 YAML 表格的行，再加载到 Go 结构体：

```yaml
version: 1
rows:
  - id: goblin
    hp: 45
    speed: 3.5
  - id: dragon
    hp: 1200
    speed: 6.25
```

写错的值会连同文件、行和列一起报告。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [save](save.md) | 带版本的存档槽，支持迁移、备份和自动存档。 |
| [datatable](datatable.md) | 从 YAML、CSV 或 JSON 加载类型化表格，支持引用和精确到单元格的错误。 |
| [text](text.md) | 在游戏视图中绘制位图字体、SDF 字体和平台文字。 |
| [l10n](l10n.md) | 翻译文字，处理复数、各文字的字体、从右到左排版和本地化资源。 |
| [无障碍指南](accessibility-guide.md) | 端到端接入玩家的无障碍设置，并在发布前核查。 |
| [a11y](a11y.md) | 字幕、色盲配色、高对比度、辅助模式和焦点导航。 |
