---
title: physics2d 模板
description: 带堆叠物、绳索和铰链的弹弓游戏。
group: 项目模板
order: 173
---

`physics2d` 是 Topple Yard，一个横屏的 2D 物理解谜游戏：拉动弹弓把球射向木头、石头和玻璃搭成的结构，扯断支撑它们的绳索和铰链，在一关的发射次数内清除所有目标。用它创建项目：

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template physics2d mygame
```

也可以用 NSGo 自己的命令：`nsgo init -template github.com/nsgo-dev/nsgo-game/template/physics2d -module example.com/mygame mygame`。其他模板见[模板](templates.md)。

## 它展示了什么

- **基于 [`physics`](physics2d-rigid.md) 的刚体世界。** 每一关都是一个 `physics.RigidWorld`，由静态地面上的方块、楔形和球组成，由固定步长的 `gameloop.Loop` 按世界的子步数推进；舞台静止且没有输入时循环会空闲，手机屏幕可以熄灭。弹丸是用 `ApplyImpulse` 发射的 `NewRigidCircle`，飞行时作为 `Bullet` 做连续碰撞检测，满力发射也会停在薄木块前，而不会穿过去。
- **按冲击和受力破坏。** 接触开始时的速度（`ContactEvent.ApproachSpeed`）超过材质的破坏速度，方块就会碎裂；距离关节（绳索）或转动关节（铰链）的反作用力超过 `BreakForce` 时会断开，通过 `JointBreakEvents` 读取。目标被打碎或被撞出场地即算清除。
- **弹道预览。** 从弹兜出发的点状弧线用世界自身的重力和子步数推演，在击中物体之前与球的实际轨迹重合。
- **带版本号的 YAML 数据。** `physics.yaml` 定义场地、弹弓、弹丸和四种材质的密度、摩擦、弹性、破坏速度与分值；`levels.yaml` 定义两组共十二关，每关有发射次数、星级标准、物体和关节。两个文件都拒绝未知字段，并保持编码器写出的规范形式。
- **星级与进度。** 清除所有目标即过关；发射次数用完、场地静止后仍有目标则失败。星级按过关所用的发射次数计算；每关的最高星级用 [`save.Store`](save.md) 保存，每次过关解锁下一关。
- **特效。** 碎裂的物体和断开的关节会迸出渐隐的碎片，结算卡片用 `tween` 让分数递增、星星逐个弹出。
- **全部输入方式。** 手指或鼠标向后拖动弹兜、松开即发射；键盘和手柄每次调整一度角度或百分之一力度，按住会连续调整，并通过 [`game.yaml`](project.md) 中绑定的动作发射。选关界面、计数和结算都是 NSGo 原生控件，覆盖在不使用图片文件、用 `core.Canvas` 绘制的场地上，提供英文和简体中文。根作用域在手机上请求横屏方向。

| | 键盘 | 手柄 | 触屏和鼠标 |
| --- | --- | --- | --- |
| 抬高或压低角度 | 上、下、W、S | 方向键、左摇杆 | 向下或向上拖动弹兜 |
| 减小或增大力度 | 左、右、A、D | 方向键、左摇杆 | 拖近或拖远弹兜 |
| 发射 | Enter、空格 | South | 松开弹兜 |
| 重新开始 | R | North | 重新开始 |
| 返回选关 | Escape | East | 选关 |

## 文件组织

| 文件 | 内容 |
| --- | --- |
| `physics.yaml`、`tuning.go` | 场地、弹弓、弹丸和材质，以及它们的检查。 |
| `levels.yaml`、`levels.go` | 关卡组和关卡，以及它们的检查。 |
| `sim.go` | `Sim`，即正在进行的一关：世界、发射、破坏、场地何时静止、结果和弹道预览。 |
| `game.go` | 固定步长循环，用拖动、按键和手柄瞄准，界面切换和特效。 |
| `draw.go`、`ui.go` | 画布上的场地，以及选关、计数、按钮和结算。 |
| `progress.go`、`notice.go`、`strings/` | 保存的星级、游戏文案，以及存档无法读取或写入时的提示。 |
| `game_test.go` | 用触屏、鼠标、手柄和键盘过关与失败，在过关途中扯断绳索，以及重启后星级仍在。 |
| `sim_test.go` | 每关无人操作时都能静止、每次获胜的发射都会静止、回放两次得到相同校验和、关节断开、失败、满力发射不穿透，以及预览与飞行轨迹一致。 |
| `playtest.yaml`、`playtest_test.go` | `puzzle-solver` 机器人，检查每关都能在发射次数和三星次数内过关，并且每次发射后场地都在静止步数内停下。 |
| `data_test.go`、`project_test.go` | 数据文件及其拒绝的情况，以及项目文件。 |

## 修改它

- **关卡。** 在 `levels.yaml` 中增改关卡，模板的 README 说明了每个字段。关卡在首次发射前就有物体碎裂或无法静止时，`TestLevelsSettleUntouched` 会失败；机器人的瞄准无法在发射次数和 `stars.three` 内过关时，`TestPlaytest` 会失败。
- **物理。** 编辑 `physics.yaml`：重力和子步数、弹弓的发射速度和拉伸长度、每种材质的破坏速度和分值。新增材质需要在 `draw.go` 的 `materialColors` 中加一种颜色。
- **手感。** `sim.go` 中的 `ballLinearDamping` 和 `ballAngularDamping` 决定滚动的球多快停下，`calmSpeed` 和 `calmTime` 决定场地何时算作静止。
- **外观。** `draw.go` 设置颜色，以及每种物体、关节、弹弓和碎片的画法。

## 保存进度

Topple Yard 会保存每关获得的最高星级。如果进度由更新版本的游戏写入，或无法恢复，游戏会保留原有存档，仍可在本次游玩中继续闯关，并在选关和闯关时显示提示。写入失败时，本次获得的星级会保留到游戏关闭；若存储空间已满，请先腾出空间，再选择**重试保存**。**存档详情**可查看槽位错误、游戏版本和构建号，还可复制这些信息供技术支持使用。
