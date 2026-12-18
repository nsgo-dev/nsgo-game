---
title: 合并游戏
description: 带合成链、生成器、订单和体力的合成棋盘。
group: 界面与玩法
order: 92
---

`pkg/mergegame` 提供合并游戏的数据与规则：两个相同物品合成下一层级的合成链；消耗体力和一次充能、按权重掉落物品的生成器；用棋盘上的物品换取金币和经验的订单；以及带锁定格子、出售与撤销出售、并在每一步后保存状态的棋盘。它不负责绘制，由游戏的视图根据拖拽和点击来驱动。[merge2d 模板](template-merge2d.md)是基于它的完整游戏。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/mergegame"
```

> **稳定性**：`pkg/mergegame` 处于实验阶段；见[API 稳定性](stability.md)。

## 数据

游戏把合成链、生成器和订单放在三个带版本号的 YAML 文件中，如 `data/chains.yaml`、`data/generators.yaml` 和 `data/orders.yaml`，格式见[文件格式](formats.md#合成链)。分别用 `Parse`、`ParseGenerators` 和 `ParseOrders` 加载，再调用 `Generators.Check(chains)` 与 `Orders.Check(chains)`：生成器、产出或订单引用了不存在的层级时，加载阶段就会报出字段和行号，而不是在游戏中才出错。

`Document.Next(chain, tier)` 返回两个相同物品合成后的层级，`Document.Tier` 返回层级及其出售价值。`Orders.Offered(level)` 返回该等级玩家可接的订单。

## 棋盘

`NewBoard(width, height)` 创建全部为空且未锁定的棋盘，`Cell{X, Y}` 从左上角起计。`Lock` 与 `Unlock` 关闭和开放格子，例如升级时开放一片区域；锁定的格子不放物品，也不接收物品。

- `Move(chains, from, to)` 即一次拖拽：拖到空格子上是移动；拖到相同且未到链末层级的物品上，两者在 `to` 合成下一层级；拖到其他物品上则互换。返回 `Moved`、`Merged` 或 `Swapped`，以及 `to` 上现在的物品。
- `Sell(chains, cell)` 移除物品并返回其层级的价值。`UndoSell` 把最后售出的物品放回原格，原格被占时放到离它最近的空格，并返回要收回的价值。只能撤销最后一次出售，且只能撤销一次。
- `CanFill(order)` 与 `Fill(order)` 检查并取走订单所需物品，从左上角起逐行选取；缺少任何物品时 `Fill` 不做改动。金币和经验由游戏发放。
- `FreeCellNear(cell)` 返回离某格最近的空格，同一棋盘总是返回同一格。

## 生成器与体力

体力和生成器的充能在游戏关闭期间也会恢复，因此两者都是 `idle.Meter`（见[放置游戏](idle.md)）：玩家的体力是一个计量器，`Generator.Meter()` 为棋盘上的每个生成器创建一个满的计量器，最多存 `charges` 次点击，每隔 `recharge` 恢复一次。

`Board.Tap(cell, generator, energy, charges, rng, now)` 先检查格子上是该生成器、棋盘有空格、体力和充能足够，再扣除两者，用 `random.Stream` 按权重选出一个产出，放到离生成器最近的空格。无法点击时不扣除任何东西，并返回 `ErrNotGenerator`、`ErrBoardFull`、`ErrNoEnergy` 或 `ErrNoCharge`。

## 保存

每次移动、点击、出售和交付订单后都保存：`EncodeBoard(board.State())` 把棋盘写成 YAML，格子按行排列，同一棋盘总是写出相同字节；`ParseBoard` 再 `RestoreBoard` 即可恢复。在同一存档槽中用 `idle.Meter.State` 保存计量器，用 `random.Stream.State` 保存随机流（见[存档](save.md)）。恢复时，`BoardState.Check(chains)` 能找出因合成链修改而不再存在的物品。
