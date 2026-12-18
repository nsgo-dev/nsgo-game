---
title: 关卡进度
description: 带解锁规则、星级和玩家进度的关卡包。
group: 界面与玩法
order: 73
---

`pkg/progression` 定义了版本化关卡包清单、基于命名指标的双方向星级阈值（越大越好或越小越好）、关卡包与关卡解锁规则（`after`、`stars`、`owned`、`from`）、按稳定关卡 ID 索引的持久最佳成绩、满足交换律的云存档合并，以及通过 `save.Store` 读写的 JSON 存档。`pkg/gameui` 在此基础上提供基于虚拟化列表 `gameui.ScrollList` 构建的选关控件 `gameui.LevelSelect`。

## 关卡包清单

多关卡包清单（`ManifestVersion = 1`，schema `https://nsgo.games/schemas/progression.v1.json`）按顺序声明多个关卡包，包含唯一的包 ID、本地化显示名称（按语言代码索引的 `name` 映射及可选 `nameKey`）、解锁规则，以及在整份清单内 ID 唯一的有序关卡列表：

```yaml
version: 1
packs:
  - id: meadow
    name:
      en: Meadow
      zh: 草地
    levels:
      - id: meadow-1
        name:
          en: First Light
          zh: 初光
        file: levels/meadow-1.yaml
        stars:
          metric: moves
          direction: lower
          two: 5
          three: 3
      - id: meadow-2
        name:
          en: Detour
          zh: 绕路
        file: levels/meadow-2.yaml
        stars:
          metric: score
          direction: higher
          one: 500
          two: 1200
          three: 2500
        unlock:
          after: [meadow-1]
  - id: cavern
    name:
      en: Starlight Cavern
      zh: 星光洞穴
    unlock:
      after: [meadow]
      stars: 4
      owned: pack-cavern
      from: "2026-12-01"
    levels:
      - id: cavern-1
        file: levels/cavern-1.yaml
```

`progression.ParseManifest` 拒绝未知字段、重复键、第二个 YAML 文档、不支持的版本、空关卡包、重复的包或关卡 ID、顺序颠倒的星级阈值、未知的 `after` 引用、无效的 `from` 日期时间以及 `unlock.after` 循环依赖，并返回指明字段的 `*loaderr.Error`。`progression.EncodeManifest` 校验并写出确定性的 2 空格缩进 YAML，往返读写字节一致。

### 星级阈值

`StarThresholds` 通过 `Evaluate(value)` 将数值指标（`float64`）映射为 `0–3` 颗星：

- **`direction: higher`**（默认）：`one <= two <= three`。达到 `three` 得 3 星；达到 `two` 得 2 星；若设置了 `one`，低于 `one` 得 0 星（未达标）。省略 `one` 时，任何通关成绩至少得 1 星。
- **`direction: lower`**：`three <= two <= one`。小于等于 `three` 得 3 星；小于等于 `two` 得 2 星；若设置了 `one`，大于 `one` 得 0 星。

### 解锁规则

`LevelPack` 或 `LevelSpec` 上的 `UnlockRule` 要求所有已声明条件同时满足；只有当关卡所在关卡包及其自身的规则都通过 `Progress.Unlocked(id, ctx)` 时，该关卡才算解锁：

- `after`：前置关卡 ID（至少获得 1 星）或关卡包 ID（包内全部关卡均至少获得 1 星）。
- `stars`：当前清单内累计获得的最低总星数。
- `owned`：必须在 `UnlockContext.Owned[id]` 中存在的权益或内购 ID。
- `from`：UTC 日期（`YYYY-MM-DD`）或 RFC 3339 时间戳，与 `UnlockContext.Now` 比较（零值 `Now` 不会隐式读取系统时钟，时间门控内容保持锁定）。

## 进度、存档与云合并

`progression.Progress` 使用稳定的关卡 ID 保存最佳成绩（`ProgressVersion = 1`），因此在清单中重排、新增或临时移除关卡时不会丢失或错位玩家进度。从本地存档加载或从云端合并得到的未知关卡 ID 会在保存和合并时继续保留，但 `TotalStars`、`PackTotals` 与 `Next` 会忽略它们，直到未来的清单重新包含该 ID。

```go
package main

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

func main() {
	manifest, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: meadow
    levels:
      - id: meadow-1
        stars: {metric: moves, direction: lower, two: 5, three: 3}
      - id: meadow-2
        unlock: {after: [meadow-1]}
`))
	if err != nil {
		panic(err)
	}

	local := progression.NewProgress(manifest)
	local.Record("meadow-1", progression.Result{Value: progression.Metric(3)})

	cloud := progression.NewProgress(manifest)
	cloud.Record("meadow-1", progression.Result{Value: progression.Metric(5)})
	cloud.Record("meadow-2", progression.Result{Stars: 2})

	merged := progression.Merge(local, cloud, manifest)
	ctx := progression.UnlockContext{Now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	next, hasNext := merged.Next(ctx)
	fmt.Println(merged.Stars("meadow-1"), merged.TotalStars(), hasNext, next.ID)
}
```

使用 `progression.SaveProgress(store, slot, progress)` 和 `progression.LoadProgress(store, slot)` 可通过 `save.Store` 将 `Progress` 读写为带版本号的 JSON。

## 选关界面控件

`gameui.LevelSelect` 基于虚拟化列表 `gameui.ScrollList` 渲染 `gameui.LevelSelectItem` 网格或滚动地图，展示 `LevelLocked`（锁定）、`LevelCurrent`（当前可玩）和 `LevelDone`（已通关）三种状态、矢量星级以及可选的最佳成绩文本：

- `gameui.LevelSelectItems(manifest, packID, progress, ctx, locale)` 与 `(*gameui.LevelSelect).SetPack(...)` 可直接从 `progression.Manifest` 与 `progression.Progress` 生成展示项。
- `(*gameui.LevelSelect).JumpToCurrent(...)` 自动滚动到下一个尚未通关的已解锁关卡（`LevelCurrent`）。
- 点击或激活 `LevelLocked` 项不会触发 `OnSelect`。

## 简单单关卡包格式

若只需要最小化的单关卡包解锁列表、无需关卡包元数据、星级阈值或关卡文件引用，可继续使用 `progression.Parse`、`progression.Encode` 与 `Pack.Unlocked(id, stars)` 读写简单 `Pack` 格式（`FormatVersion = 1`，schema `https://nsgo.games/schemas/progression-pack.v1.json`）：

```yaml
version: 1
levels:
  - id: meadow-1
    stars: 3
  - id: meadow-2
    stars: 3
    unlockAt: 2
```

> 将 `template/puzzle2d` 迁移至 `progression.Manifest`、`progression.Progress` 和 `gameui.LevelSelect` 需待本包变更合入 `main` 并更新模板模块固定版本后在后续提交中完成。
