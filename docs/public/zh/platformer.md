---
title: platformer
description: 支持土狼时间、跳跃缓冲、墙面动作、冲刺、单向平台下落、斜坡和移动平台的角色。
group: 2D 游戏
order: 51
---

`github.com/nsgo-dev/nsgo-game/pkg/platformer` 把 [`physics.CharacterBody`](physics.md) 变成平台跳跃角色，提供土狼时间、跳跃缓冲、可变跳跃高度、贴墙下滑、蹬墙跳、空中跳跃、两向/四向/八向冲刺，以及穿过单向平台下落。每个辅助功能的时长都是 YAML 配置里的可调参数。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/platformer"
```

坐标与 `physics` 一致：X 向右增大，Y 向下增大。速度单位是点每秒，一律写正数，方向由控制器决定。

## Controller

```go
body := physics.NewCharacterBody(physics.NewBoxBody(32, 200, 12, 16))
ctl, err := platformer.NewController(body, platformer.DefaultConfig())
if err != nil { ... }

loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		r := ctl.Step(platformer.Input{
			Move:        float32(actions.Axis("move")),
			MoveY:       float32(actions.Axis("move_y")),
			JumpPressed: actions.JustPressed("jump"),
			JumpHeld:    actions.Pressed("jump"),
			DashPressed: actions.JustPressed("dash"),
		}, grid, slopes, platforms, dt)
		if r.Jump != platformer.JumpNone {
			playJumpSound()
		}
		showWallSlide(r.WallSliding)
	},
}
```

`Step` 每个固定步长调用一次。它读取身体上一次 `Move` 留下的接触状态（`Grounded`、`OnLeftWall`、`OnRightWall`），根据 `Input` 和配置设置速度，再用 `CharacterBody.Move` 移动身体，所以斜坡、单向瓦片和移动平台的行为与直接使用身体时相同。如果需要同时与世界中的静态/运动学物体（例如门、方块与 `Body.OneWay` 单向物体）以及静态 `RigidBody` 碰撞体碰撞，可以调用 `StepWorld(in, world, slopes, platforms, dt)`（或设置 `body.World = world`）。`StepResult` 报告 `MoveResult`、本步开始的跳跃（`JumpGround`、`JumpWall`、`JumpAir` 或 `JumpNone`）、是否截短了跳跃（`JumpCut`）、是否在贴墙下滑（`WallSliding`）、是否忽略了水平输入（`InputLocked`）、身体可以从哪面墙起跳（`WallSide`，-1 为左，1 为右，0 为无），是否开始或处于冲刺中（`DashStarted`、`Dashing`，以及以单位向量表示的 `DashDir`），以及是否开始或处于穿过单向平台的下落中（`DropStarted`、`Dropping`）。

`Input.MoveY` 是纵轴，与 Y 一样向下为正。`(Move, MoveY)` 在八个 45 度方向中最接近下、左下或右下时算按住下，所以要先对摇杆做死区处理。

对于瓦片地图，把 [`tileshape.View`](tileshape.md) 作为 `grid`，把它的 `Slopes()`（或身体附近的 `AppendSlopesIn`）作为 `slopes` 传入：角色就能走过在 Tiled 碰撞编辑器中绘制的斜坡、2:1 与半高瓦片，无需手工放置线段。

`Reset` 清空所有计时、取消进行中的冲刺或下落（并清除下落设置的 `Body.OneWayDrop`）并恢复空中动作（例如重生之后）；`SetConfig` 在游戏运行中替换可调参数（`AirJumps` 增加时会把新解锁的次数加到剩余次数里，减少时会截断）；`Snapshot()` / `Restore(snap)` 则以纯文本 YAML/JSON 可序列化结构（`ControllerSnapshot`）保存与恢复全部内部计时窗口、跳跃状态、剩余空中跳跃次数、空中冲刺状态、朝向、冲刺计时器与方向，以及下落状态。若快照中的剩余空中跳跃次数超过控制器配置的 `AirJumps`，或包含进行中的冲刺但控制器未配置 `dash_speed` 与 `dash_time`，`Restore` 会拒绝该快照。

## 计时

所有时长都按步长时间计量。事件在发生的那一步打开一个窗口，之后的步只要距离那一步不足窗口时长，窗口就保持打开。在固定 `dt` 下，时长 `D` 覆盖 `ceil(D/dt)` 步（含事件所在的那一步），时长为 0 时只覆盖那一步。例如 100 Hz 下 `coyote_time: 50ms`：在最后一次着地之后第 1 到第 4 步按下跳跃仍然算地面起跳，第 5 步按下则不算。`gameloop.Loop` 传入的 `dt` 是截断到整纳秒的 `time.Second/Rate`，所以每一步留有 1ns 的余量：在默认的 60 Hz 下，`coyote_time: 100ms` 覆盖 6 步而不是 7 步。

| 辅助功能 | 窗口何时开始 | 配置项 |
| --- | --- | --- |
| 土狼时间 | 身体在地面上 | `coyote_time` |
| 跳跃缓冲 | 按下跳跃 | `jump_buffer` |
| 贴墙土狼时间 | 身体在空中碰到墙 | `wall_coyote_time` |
| 蹬墙跳锁定 | 蹬墙跳开始 | `wall_jump_lock` |
| 冲刺 | 冲刺开始 | `dash_time` |
| 冲刺冷却 | 冲刺开始 | `dash_cooldown` |

- **土狼时间与跳跃缓冲**：某一步里如果还有缓冲着的按键，且身体在地面上或仍在土狼时间内，就会起跳。所以落地前不久按下会在落地时起跳，跑出平台边缘后不久按下也仍能起跳。起跳会关闭这两个窗口，一次按键只跳一次。已经在空中上升的身体（例如被弹簧弹起）不能使用土狼时间，所以按下跳跃不会把这次上抛换成更弱的地面起跳。
- **可变跳跃高度**：控制器发起的跳跃在上升途中，某一步跳跃键是松开的，且向上速度大于 `jump_cut_min_speed`，就把向上速度乘以 `jump_cut`，只乘一次。在同一步内按下又松开的轻点得到最低的跳跃。游戏自己设置的上抛（例如弹簧）不会被截短：身体的 `VY` 与上一次 `Step` 留下的不同时，控制器发起的跳跃就结束了。
- **贴墙下滑**：贴着墙下落并朝墙推动时，下落速度上限为 `wall_slide_speed`。接触状态来自上一步的 `Move`，只有身体朝墙移动时才会报告碰到墙。
- **蹬墙跳**：在空中碰到墙时，或离开墙不足 `wall_coyote_time` 时，缓冲着的按键会以背离墙的 `wall_jump_speed_x` 和向上的 `wall_jump_speed_y` 起跳。两种跳跃都可行时地面起跳优先。之后的 `wall_jump_lock` 内忽略水平输入，所以按住朝墙的方向不会抵消蹬离的速度。
- **空中跳跃**：在空中且地面起跳与蹬墙跳都不适用时，新按下的跳跃键会消耗一次 `air_jumps` 额外跳跃（`JumpAir`），以向上的 `air_jump_speed` 起跳（`air_jump_speed` 为 0 时沿用 `jump_speed`）。空中跳跃同样支持可变跳跃高度（`jump_cut`），次数会在落地或触墙时重置。
- **冲刺**：在未处于 `dash_cooldown` 且站在地面上或仍持有单次空中冲刺时按下冲刺键，会沿朝向以 `dash_speed` 和 `VY = 0` 水平移动（忽略重力与常规水平输入），持续 `dash_time`，撞墙时提前结束。冲刺结束时水平速度降到 `run_speed`（`run_speed` 为 0 时归零）。空中冲刺会在落地或触墙时重置；从地面发起的冲刺不会消耗空中冲刺。`dash_directions: four` 时冲刺沿输入偏向更多的轴（相等时取水平），`eight` 时沿输入最接近的 45 度方向，总速度都是 `dash_speed`；输入为空时仍朝向冲刺。竖直或斜向冲刺沿途撞到天花板或地面也会提前结束，向上的冲刺结束时向上速度最多保留 `jump_speed`（`jump_speed` 为 0 时归零）。
- **穿过单向平台**：站在单向瓦片、`Body.OneWay` 物体或单向移动平台上时，按住下并按下跳跃（或跳跃仍在缓冲中）会设置 `Body.OneWayDrop` 穿过它下落（`DropStarted`）。下落持续到身体比原来站立处低一个自身高度为止，所以更低处可以站立的单向平台仍会接住它；落地或不再下落时也会结束，之后控制器清除 `Body.OneWayDrop`。脚下不是单向平台时，同样的按键在这一步正常起跳。`drop_through: down` 只按下就下落（这一步按下跳跃则改为起跳），`drop_through: none` 把 `Body.OneWayDrop` 留给游戏自己处理。

把 `wall_slide_speed` 或 `wall_jump_speed_y` 设为 0 会关闭对应功能，`air_jumps: 0` 关闭空中跳跃，`dash_speed` 或 `dash_time` 任一为 0 会关闭冲刺，`jump_cut: 1` 关闭可变跳跃高度，`run_speed: 0` 让游戏自己控制水平速度。

## 配置文件

`Config` 是带版本号的 YAML 文档。`ParseConfig` 拒绝未知字段、缺失或不支持的 `version`、负数或非有限值、大于 1 的 `jump_cut`、`four` 与 `eight` 以外的 `dash_directions`、`down` 与 `none` 以外的 `drop_through` 以及多余的文档；时长写成 Go 的时长字符串。`EncodeConfig` 写出规范形式：所有字段按固定顺序，时长写成 Go 的时长字符串，数字写成最短形式（可选能力字段 `air_jumps`、`air_jump_speed`、`dash_speed`、`dash_time`、`dash_cooldown`、`dash_directions` 和 `drop_through` 为 0 或默认值时省略，因此未设置它们的配置会保持完全相同的字节）。编码解析得到的配置会得到这种形式，规范形式再解析、编码一次逐字节相同；手写的文件如果带注释、键的顺序不同或省略了字段，会被改写成规范形式。`DefaultConfig()` 如下：

```yaml
version: 1
coyote_time: 100ms
jump_buffer: 100ms
jump_speed: 284
jump_cut: 0.55
jump_cut_min_speed: 110
gravity: 720
max_fall_speed: 320
run_speed: 98
ground_accel: 960
ground_decel: 1150
air_accel: 680
wall_slide_speed: 60
wall_coyote_time: 80ms
wall_jump_speed_x: 150
wall_jump_speed_y: 260
wall_jump_lock: 150ms
```

`ground_accel` 和 `air_accel` 让水平速度趋向 `move * run_speed`，`ground_decel` 在地面上没有输入时减速；设为 0 会立即达到目标速度。`max_fall_speed: 0` 表示下落速度不设上限。

## 场景组件

场景对象可以直接附加内置的 `platform` 组件（`version: 1`），指定可选的 `config` 路径（`.platformer.yaml`，省略时使用 `platformer.DefaultConfig()`）与输入动作名称（`left`、`right`、`jump`）：

```yaml
components:
  platform: {version: 1, config: data/player.platformer.yaml, left: move_left, right: move_right, jump: jump}
```

可通过 `sceneformat.RegisterInputBehaviorComponents` 注册该组件（已默认内置于编辑器检查器、Play-in-Editor 与场景 JSON Schema）。`sceneformat.BuildPhysics` 会在 `PhysicsScene.CharacterBodies2D` 中创建该对象的 `physics.CharacterBody`，`BuiltScene.Step(dt)` 读取 `BuiltScene.Input`（或 `platform.simulateControl`）逐帧步进 `platformer.Controller`，发出 `platform.jumped` 与 `platform.landed` 事件，通过 `BuiltScene.PlatformState` / `BuiltScene.IsOnFloor` 暴露强类型状态，并随 `BuiltScene.Snapshot` / `BuiltScene.Restore` 保存与恢复所有计时器。
