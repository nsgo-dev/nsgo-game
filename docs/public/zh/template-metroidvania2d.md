---
title: metroidvania2d 模板
description: 用新能力打开的互通区域，带世界地图。
group: 项目模板
order: 183
---

`metroidvania2d` 是一个小型银河恶魔城游戏：披斗篷的旅人探索苔藓洞窟与余烬深渊两个区域共十二个房间，去点亮心之灯。封印的门和高处的平台需要上升之羽的二段跳，带尖刺的隧道和裂开的墙需要余烬冲刺，所以路线要折返穿过已经去过的房间。存档点把所在房间、能力、拿到的物品和地图状态存进同一个存档，生命值耗尽时回到上一次存档。它基于 [`platformer`](platformer.md)、[`physics`](physics.md)、[`tilemap`](tilemap.md)、[`rooms`](rooms.md)、[`worldmap`](worldmap.md)、[`save`](save.md)、[`input`](input.md) 和 [`screen`](screen.md) 构建。

每个区域是一个场景文件，`scenes/hollow.scene.yaml` 和 `scenes/deep.scene.yaml`，都由 `game.yaml` 自动加载。因此由模板创建的项目在[编辑器](editor.md)中会打开洞窟场景，游戏运行的就是场景里的内容。

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template metroidvania2d mygame
cd mygame
go tool nsgo dev
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/metroidvania2d` 会写出同样的项目，见[项目模板](templates.md)。

## 它展示了什么

- 负责奔跑和跳跃的 [`platformer.Controller`](platformer.md)，由 `data/player.yaml` 调校；`mover.go` 在其上加入空中跳跃和冲刺，由 `data/abilities.yaml` 中的能力开启。贴墙下滑和蹬墙跳是关闭的，否则可以绕过封印门。
- 两个场景里的两个区域，深渊的图块地图用 `offsetX` 放在洞窟旁边，合并成一个 `physics.Grid`、一个 `tilemap.Tilemap` 和一组 `physics.Trigger` 感应区。
- `data/rooms.yaml` 中十二个各有相机边界的房间，由 [`rooms.Director`](rooms.md) 在其间滑动相机；`data/worldmap.yaml` 用同样的房间构建 [`worldmap.Map`](worldmap.md)：HUD 小地图用 `DrawMinimap` 绘制，暂停时用 `DrawWorldMap` 为每个区域绘制世界地图并显示 `Explored` 计数，拾取地图时调用 `RevealArea`。
- 带 `requires` 能力要求的门、冲刺可以撞碎的裂墙，以及恢复生命值并存档的存档点。
- 一个存档槽里的 [`save.Game`](save.md)，玩家所在房间与存档点、能力、物品和地图状态各占一个部分。
- `game.yaml` 里的一份输入映射覆盖键盘和手柄，并配合来自 `controls.touch.yaml` 的 `input.TouchControls`。
- 测试分别用键盘、手柄和触屏走完整条路线，撞上尖刺死亡后回到存档点，存档、重新启动并读档，检查每种能力打开该打开的东西，用 `random.CheckSteps` 检查相同输入得到相同的过程，并检查 `data/rooms.yaml` 和 `data/worldmap.yaml` 描述的是同一组房间。

## 操作

| | 键盘 | 手柄 | 触屏 |
| --- | --- | --- | --- |
| 奔跑 | 左右方向键、A 和 D | 左摇杆、方向键 | 左下角的方向盘 |
| 跳跃（拿到羽毛后可在空中再跳一次） | 空格、上方向键、W | 下方按键 | JUMP 按钮 |
| 冲刺（拿到余烬后） | X | 左方按键、右肩键 | DASH 按钮 |
| 地图与暂停 | Escape、P 或 M | Start | HUD 中的地图按钮 |
| 一局结束后再玩一次 | R、Enter | Start | 再玩一次按钮 |

## 文件组织

| 文件 | 内容 |
| --- | --- |
| `game.yaml` | 项目文件：窗口、虚拟屏幕、输入映射、两个自动加载的场景和导出预设。 |
| `scenes/hollow.scene.yaml`、`scenes/deep.scene.yaml` | 两个区域的图块和对象。 |
| `data/rooms.yaml` | 以世界坐标表示的房间及房间之间的相机过渡，格式见 [`rooms`](rooms.md#房间地图)。 |
| `data/worldmap.yaml` | 同一组房间及其区域、连接和标记，格式见 [`worldmap`](worldmap.md)。 |
| `data/abilities.yaml` | 每种能力、授予它的对象以及它开启的动作。 |
| `data/player.yaml` | 控制器参数，格式见 [`platformer`](platformer.md)。 |
| `data.go`、`abilities.go`、`level.go` | 嵌入、解析场景和数据文件，并检查它们彼此一致。 |
| `mover.go` | 加上能力的空中跳跃和冲刺的控制器。 |
| `world.go` | 一局游戏，每个固定步长推进一次，不关心设备、绘制和存档。 |
| `save.go` | 存档槽及其各个部分。 |
| `game.go` | 根组件、循环、输入、存档与读档、HUD、暂停界面和一局结束时的面板。 |
| `draw.go`、`art.go` | 绘制一局游戏、小地图和世界地图，以及由代码绘制的玩家帧。 |
| `*_test.go` | 通关测试、能力、存档、确定性、场景和数据文件。 |

场景 `actors` 层上的每个对象都有 `kind`：`player`、`save`、`spark`、`ability`（由能力的 `pickup` 指名）、`map`（带要揭示的 `area`）、`gate`（带它 `requires` 的能力和以图块计的 `height`）、`crack` 或 `goal`。每个存档点在 `data/worldmap.yaml` 中都有一个位于其图块中心、类型为 `save` 的标记；缺少时 `TestDataAgree` 会报告。

## 能力

```yaml
version: 1
abilities:
  - id: double_jump
    name: Updraft Feather
    pickup: feather
    enables:
      air_jumps: 1
      air_jump_speed: 270
  - id: dash
    name: Ember Dash
    pickup: ember
    enables:
      dash_speed: 340
      dash_time: 180ms
      dash_cooldown: 450ms
```

玩家持有门所 `requires` 的能力后，门就会打开。能力的名称和提示来自 `strings/` 中的 `ability.<id>` 和 `found.<id>`。

## 存档与删除的房间

存档在玩家部分和地图部分里保存房间 ID。编辑时删除或重命名了某个房间后，提到它的存档会被地图的状态检查拒绝，游戏会显示提示并开始新的一局。要保留这些存档，就在 `save.go` 中提高这些部分的版本号，并注册把旧 ID 换成仍然存在的房间的迁移：

```go
// The cellar was folded into the hall in version 2 of the map and player parts.
func renameRoom(from, to string) save.Migration {
	return func(data json.RawMessage) (json.RawMessage, error) {
		var v map[string]any
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		if v["room"] == from {
			v["room"] = to
		}
		if v["current"] == from {
			v["current"] = to
		}
		visited := renamed(v["visited"], from, to)
		if visited != nil {
			v["visited"] = visited
		}
		if revealed := renamed(v["revealed"], from, to); revealed != nil {
			// A room both visited and revealed is visited.
			revealed = slices.DeleteFunc(revealed, func(id string) bool { return slices.Contains(visited, id) })
			if len(revealed) > 0 {
				v["revealed"] = revealed
			} else {
				delete(v, "revealed")
			}
		}
		return json.Marshal(v)
	}
}

// renamed returns the room IDs in list with from changed to to, sorted and without repeats, as the map's state keeps them, or nil when list is not a list.
func renamed(list any, from, to string) []string {
	items, ok := list.([]any)
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(items))
	for _, id := range items {
		s, _ := id.(string)
		if s == from {
			s = to
		}
		ids = append(ids, s)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

g.Register(partPlayer, 2, save.ValuePart(&slot.Player), save.WithPartMigration(1, renameRoom("a_cellar", "a_hall")))
g.Register(partMap, 2, save.ValuePart(&slot.Map), save.WithPartMigration(1, renameRoom("a_cellar", "a_hall")))
```

`TestRestoreRefusesARemovedRoom` 检查这种拒绝，`TestRoomMigrationKeepsASave` 则用把删除的房间记为玩家所在、已探索或被地图揭示的存档检查这个迁移。
