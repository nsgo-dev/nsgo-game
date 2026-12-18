---
title: platformer2d 模板
description: 关卡可在编辑器中打开的横版平台游戏。
group: 项目模板
order: 169
---

`platformer2d` 是一个小型横版平台跳跃游戏：提灯人在灯笼山的三个房间里奔跑跳跃，收集火花，点亮一盏灯作为重生点，抵达信标即获胜。尖刺和深坑会让玩家失去一条命，命用完这一局就输了。它基于 [`platformer`](platformer.md)、[`physics`](physics.md)、[`tilemap`](tilemap.md)、[`rooms`](rooms.md)、[`input`](input.md)、[`sprite`](sprite.md) 和 [`screen`](screen.md) 构建，图块是一张图片，玩家由代码绘制。

关卡就是场景文件 `scenes/level1.scene.yaml`，也是 `game.yaml` 自动加载的主场景。因此由模板创建的项目在[编辑器](editor.md)中会直接打开这个场景，图块可以绘制，对象可以选中，游戏运行的就是场景里的内容。

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template platformer2d mygame
cd mygame
go tool nsgo dev
go tool game playtest
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/platformer2d` 会写出同样的项目，见[项目模板](templates.md)。

## 它展示了什么

- 基于 `physics.CharacterBody` 的 [`platformer.Controller`](platformer.md)：可变高度跳跃、土狼时间、跳跃缓冲、单向平台、贴墙下滑和蹬墙跳，全部由 `data/player.yaml` 调校。
- [场景文件](editor.md)中的关卡：一个用 [YAML 图块集](tilemap.md)绘制的图块层，图块集说明哪些图块是实心、单向和伤害图块；玩家、火花、灯和信标作为对象放置。它们构建为用于碰撞的 `physics.Grid`、用于绘制的 `tilemap.Tilemap`，以及尖刺、火花、灯和信标的 `physics.Trigger` 感应区。
- 来自 `data/rooms.yaml`、各有相机边界的房间：[`rooms.Director`](rooms.md) 把相机从一个房间滑到下一个房间，玩家等相机停稳后再继续。
- `game.yaml` 里的一份输入映射覆盖键盘和手柄，用 `Project.BindInput` 绑定，并配合来自 `controls.touch.yaml` 的 `input.TouchControls`，在视图坐标的安全区内绘制屏幕触控控件。
- 按整数倍缩放的 320×180 虚拟屏幕，画布上方是原生 HUD 和一局结束时的面板，在手机上请求横屏方向（`cx.RequestOrientation(core.OrientationLandscape)`）。
- 测试分别用键盘、手柄和双指触屏把关卡玩到获胜，一直撞向尖刺直到输掉，并检查规则、控制器的时序、关卡场景以及每个数据文件都是规范格式。

## 操作

| | 键盘 | 手柄 | 触屏 |
| --- | --- | --- | --- |
| 奔跑 | 左右方向键、A 和 D | 左摇杆、方向键 | 左下角的方向盘（手指可在左右之间滑动） |
| 跳跃（按住跳得更高） | 空格、上方向键、W | 下方按键 | 右下角的 JUMP 按钮 |
| 暂停和继续 | Escape 或 P | Start | HUD 中的 Pause 按钮 |
| 一局结束后再来一局 | R、回车 | Start | “Play again”按钮 |

屏幕触控控件在手机和平板上一开始就会显示，在桌面上默认隐藏直到屏幕被触摸，再次按下键盘或使用手柄时会重新隐藏。

正在使用的手柄断开且没有其他已连接的手柄时，游戏会暂停并显示本地化重连提示。可以重新连接原手柄、按下另一只手柄的任意按键，或按下键盘上的任意键。提示关闭后，手动暂停仍会保留。重连文案位于 `strings/`。

窗口失去焦点或应用进入后台时游戏也会暂停，暂停菜单会一直保留到按下 Resume。

## 组织方式

| 文件 | 内容 |
| --- | --- |
| `game.yaml` | 项目文件：窗口、虚拟屏幕、输入映射和导出预设。 |
| `controls.touch.yaml` | 屏幕触控布局：左下角方向盘和右下角跳跃按钮，由 `input.TouchControls` 读取。 |
| `scenes/level1.scene.yaml` | 关卡：图块、带有一局开始时命数的玩家、火花、灯和信标。 |
| `tilesets/terrain.tileset.yaml`、`tilesets/terrain.png` | 图块以及每个图块的作用。 |
| `CREDITS.md` | 每张图片的作者和许可证。 |
| `data/rooms.yaml` | 以世界坐标表示的房间，以及进入房间时的相机过渡，格式见 [`rooms`](rooms.md#房间地图)。 |
| `data/player.yaml` | 控制器的调校参数，格式见 [`platformer`](platformer.md)。 |
| `level.go` | 从场景读出一局所用的关卡网格，并检查它。 |
| `world.go` | 关卡的一局：碰撞网格、玩家、感应区、命数、检查点、终点和房间，每个固定步长推进一次，不涉及设备和绘制。 |
| `game.go` | 根组件、固定步长循环、输入采样、HUD 和一局结束时的面板。 |
| `draw.go`、`art.go` | 绘制一局，以及由代码绘制的玩家帧。 |
| `playtest.yaml`、`playtest_test.go` | [`platformer-runner`](playtest.md) 自动化试玩配置与由 `go tool game playtest` 驱动的 `TestPlaytest` 适配器。 |
| `*_test.go` | 通关测试、规则、控制器时序、关卡场景和数据文件。 |

关卡场景有一个带图块地图的层 `terrain`，其中的 `ground` 图块层按局部 ID 放置图块集里的图块；另有一个放置对象的 `actors` 层：

```yaml
version: 2
name: Lantern Hills
layers:
  - name: terrain
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 70
      height: 12
      tilesetFile: tilesets/terrain.tileset.yaml
      tileLayers:
        - name: ground
          rows:
            - 0 . . . . . . 3 3 . . .
            - 1 0 0 0 0 0 0 0 0 0 0 0
  - name: actors
    objects:
      - id: player_spawn
        x: 32
        "y": 144
        properties:
          kind: player
          lives: 3
```

| `terrain.tileset.yaml` 中的图块 | 作用 |
| --- | --- |
| `solid: true`（草地、泥土） | 地面，各个方向都是实心 |
| `oneWay: true`（平台） | 可以从下方跳上去的平台 |
| `hurt: true` 属性（尖刺） | 失去一条命 |
| 其他图块 | 只绘制 |

| 对象 `kind` | 含义 |
| --- | --- |
| `player` | 玩家出发的位置，恰好一个；它的 `lives` 属性是一局开始时的命数，范围 1 到 9 |
| `spark` | 要收集的火花 |
| `checkpoint` | 检查点的灯 |
| `goal` | 终点信标，恰好一个 |

对象位于其 `x`、`y` 所在的图块中，该图块不能有实心、单向或伤害图块，也不能有其他对象；玩家和每个检查点下方都要有实心或单向图块。玩家的 `x` 是碰撞盒的左边缘。场景的 `name` 会显示在一局结束时的面板上。`levelFromScene` 会拒绝违反这些规则的场景，并指出出错的对象或图块；测试会检查场景和图块集是 `sceneformat.Encode` 和 `tilemap.EncodeTileset` 写出的规范格式，并能通过 [`game check`](cli.md#check)。

## 在哪里修改

- **新关卡**：在编辑器中打开项目（`go tool game editor`），在 `ground` 图块层上绘制图块，在 `actors` 层上移动或添加对象，并让 `data/rooms.yaml` 覆盖每一列；`TestLevelSceneIsCanonical`、`TestProjectPassesAssetCheck` 和 `TestRoomsCoverTheLevel` 会指出问题所在。通关测试会在玩家前方遇到尖刺、深坑和墙时起跳，路线如果需要更多操作，就要修改 `game_test.go` 里的 `obstacleAhead`。
- **跳跃手感**：`data/player.yaml`。更长的 `coyote_time` 或 `jump_buffer` 能容忍按晚了或按早了，`wall_jump_speed_y: 0` 关闭蹬墙跳。
- **新图块**：把它画进 `tilesets/terrain.png`，增大图块集里的 `columns` 和 `tileCount`，并在那里标记 `solid`、`oneWay` 或 `hurt`。新的规则种类需要在图块集里加一个属性，在 `levelFromScene` 里加一个分支，在 `newWorld` 里加一个分支决定它的作用。
- **敌人和移动平台**：给每个对象一个 `physics.Body`，在 `world.step` 里移动它，把移动平台传给 `Controller.Step`，再加一个设置 `hurt` 的感应区。
- **操作**：键盘和手柄在 `game.yaml` 的 `input` 部分，屏幕触控控件在 `controls.touch.yaml`。
- **美术**：重画 `tilesets/terrain.png`，并在 `newPlayerAtlas` 里用 `sprite.LoadAtlas` 加载图集；然后运行 `go tool game index` 并更新 `CREDITS.md`。
- **声音**：用 `game.yaml` 里 `audio` 部分配置的 `sound.Mixer`。
