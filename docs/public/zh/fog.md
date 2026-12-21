---
title: fog
description: 为每个队伍隐藏和揭开网格。
group: 界面与玩法
order: 78
---

`game/fog` 为策略、战术、潜行与动作游戏在正交、等距、交错等距与六边形瓦片网格以及基于 `lights2d.Occluder` 墙体的连续二维世界上追踪战争迷雾，支持定向视野锥、地形高度遮挡、硬边多边形绘制、软边羽化与时间插值迷雾遮罩以及带版本号的 JSON 存档快照。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/fog"
```

## 队伍、视野源与状态

`Fog` 覆盖一张格子网格。每个队伍（`fog.Team`，任意 `int`）通过自己的视野源观察：单位、建筑或守卫，每个视野源有一个格子和以格为单位的半径。对每个队伍而言，一个格子处于三种 `State` 之一：

| 状态 | 含义 | 绘制方式 |
| --- | --- | --- |
| `Unseen` | 队伍从未见过这个格子。 | `Style.Unseen`，默认不透明黑色 |
| `Explored` | 队伍以前见过这个格子，但此刻看不到。 | `Style.Explored`，默认半透明黑色 |
| `Visible` | 队伍的某个视野源此刻能看到这个格子。 | 不遮盖 |

```go
f := fog.NewFromTilemap(level, tilemap.TileSolid) // 墙挡住视线
scout := f.AddSource(fog.Source{Team: player, Col: 4, Row: 6, Radius: 7})
f.Update()
```

- `NewFromTilemap(m, mask)` 复制地图的网格尺寸、瓦片尺寸与投影配置（`Orientation`、`StaggerAxis`、`StaggerIndex`、`HexSideLength`），并把瓦片标志包含 `mask` 任一位的格子设为不透明。`New(width, height, tileWidth, tileHeight)` 从空的正交网格开始（尺寸为负、恰好一边尺寸为零或超过 `MaxCells` 个格子时会 panic）；若不从地图创建非正交迷雾，可直接设置 `Orientation` 与交错字段，之后用 `SetOpaque` 修改单个格子，例如门被打开时。
- 在正交与等距网格上，距视野源 `dx` 列、`dy` 行的格子在 `dx*dx+dy*dy <= Radius*Radius+Radius` 时处于范围内（交错等距网格在底层菱形晶格上使用相同圆盘判定）；在六边形网格上，距视野源的 `HexDistance` 不超过 `Radius` 的格子处于范围内。半径 0 只能看到视野源自己所在的格子，位于网格之外的视野源什么也看不到。
- 不透明格子通过使用精确整数斜率的对称阴影投射（正交/等距/交错等距为四象限，六边形为六扇区轴坐标）阻挡视线：地面格子 A 能看到地面格子 B，当且仅当 B 能看到 A，且结果从不受浮点舍入影响，因此锁步对局中的每个客户端算出的迷雾完全相同。视线到达的不透明格子本身是可见的，所以墙会显示在视野边缘。
- 同一队伍的视野源共享视野；其他队伍的视野源不会为它揭开任何格子。

## 定向视野锥与地形高度遮挡

`Source` 在正交、等距、交错等距与六边形网格上均支持可选的定向视野锥与地形高度视线规则：

```go
f.SetElevationRect(4, 0, 1, 8, 2) // 高度为 2 的山脊阻挡其后的低地视线
guard := f.AddSource(fog.Source{
	Team:      player,
	Col:       2,
	Row:       4,
	Radius:    7,
	Angle:     0,           // 朝向 +X（弧度；pi/2 为 +Y）
	Spread:    math.Pi / 2, // 90 度视野锥；<= 0 或 >= 2*pi 表示 360 度圆盘
	Elevation: 2,           // 叠加在 Fog.Elevation(Col, Row) 上的高度偏移
})
_ = guard
f.Update()
```

- 当 `0 < Spread < 2*pi` 时，视野源仅揭开 `[Angle - Spread/2, Angle + Spread/2]` 角度范围内（自动处理跨越 `±pi` 的环绕）的格子及自身所在格子，同时在视野锥内保持完全对称的障碍阴影投射。在等距、交错等距与六边形地图上，视野锥角度与投影后的世界坐标方向一致。
- `SetElevation(col, row, h)` 与 `SetElevationRect(col, row, w, h, elev)` 设置每格地形高度（默认为 0，可用 `Elevation(col, row)` 读取）。视野源的有效观察高度为 `f.Elevation(s.Col, s.Row) + s.Elevation`：高度严格大于该值的格子会阻挡其后的视线，从而实现高地俯瞰低地、低地被高崖遮挡。与不透明墙体一致，视线到达的高崖格子本身仍可见。

## 随单位移动更新

在固定步长中移动视野源，并在读取或绘制迷雾前调用一次 `Update`：

```go
loop.Update = func(dt time.Duration) {
	moveUnits(dt)
	for _, u := range units {
		f.MoveTo(u.Vision, u.Pos) // 或 f.Move(id, col, row)
	}
	f.Update()
}
```

- `Update` 只重算自上次调用以来视野源或不透明格子发生变化的队伍，把它们看到的格子加入已探索格子，并报告是否有任何队伍的迷雾发生变化。
- `SetSource` 一次性修改视野源的队伍、格子或半径；单位死亡时用 `RemoveSource` 移除它，队伍保留已探索的格子。
- `State`、`Visible` 和 `Explored` 按格子查询，`VisibleAt(team, p)` 按世界坐标点查询，例如把迷雾中的敌方单位隐藏起来。`CellAt(p)` 依据 `TileWidth`、`TileHeight` 与投影配置（`Orientation`、`StaggerAxis`、`StaggerIndex`、`HexSideLength`）把世界坐标点换算成格子，与 `tilemap.Tilemap.WorldToTile` 一致。
- `Explore`、`ExploreRect` 和 `ExploreAll` 把格子标记为已探索但不使其可见（侦察报告或揭示的地标），`Forget` 清除队伍已探索的格子中此刻看不到的部分，`ExploredCount` 统计已探索格子数。
- 队伍的可见或已探索格子每次变化时，`Revision(team)` 都会增长，加载迷雾时每个队伍也都会得到新的修订号，因此小地图或缓存的迷雾图像只在内容不同时才重绘。修订号来自程序中所有迷雾共用的一个计数器，所以替换另一份迷雾而加载的迷雾（即使经由 `save.Store.Load`）也绝不会重复缓存已经见过的修订号。

## 在地图上方绘制

在瓦片地图和单位之后、以相同的相机变换绘制迷雾：

```go
d.Save()
cam.Apply(d)
level.Draw(d, cam)
drawUnits(d)
f.Draw(d, player, cam, fog.DefaultStyle())
d.Restore()
```

`Draw` 在未见格子上填充一条路径、在已探索格子上填充另一条路径，可见格子保持不遮盖：正交网格按横向连续矩形段绘制，等距与交错等距网格绘制与瓦片对齐的菱形多边形，六边形网格绘制与 `tilemap.Tilemap` 投影一致的尖顶或平顶六边形。与 `Tilemap.Draw` 一样，它只用相机跳过 `cam.VisibleBounds()` 之外的格子，相机为 nil 时绘制整张网格。`Style` 中透明度为 0 的颜色会让对应格子不被遮盖，例如没有地形记忆的游戏可用 `fog.Style{Unseen: core.RGB(0x000000)}`。

### 软边羽化与时间插值遮罩

`FogMask` 为每个队伍维护一张预乘 RGBA `core.ImageSource`，通过 `Step(dt)` 在 `Unseen`、`Explored` 与 `Visible` 之间平滑过渡（支持指数过渡 `FadeExponential` 与线性过渡 `FadeLinear`），并可选通过可分离高斯模糊（`BlurRadius`）羽化边缘：

```go
mask := fog.NewFogMask(f, fog.MaskOptions{
	FadeMode:   fog.FadeExponential,
	FadeSpeed:  8,
	BlurRadius: 2,
	Scale:      4,
})
mask.Step(dt.Seconds())
f.DrawSoft(d, player, cam, mask)
```

- `Step(dt)` 与 `StepTeam(team, dt)` 会安全忽略非正数、`NaN` 与无穷大 `dt`，并在大步长时干净地收敛到目标状态；`Snap()` 与 `SnapTeam(team)` 立即对齐当前状态（例如读档后）。
- `FogMask` 会自动跟踪所绑定 `Fog` 的网格尺寸与投影字段（当 `UnmarshalJSON` 加载不同尺寸的网格或投影字段在运行时修改时自动调整尺寸并重新烘焙）。在等距、交错等距与六边形投影地图上，遮罩尺寸按投影世界边界的瓦片单位计算且每瓦片至少采样 4 像素，确保每个瓦片都有内部像素覆盖。
- `ImageSource(team)` 直接返回缓存纹理，`SetStyle` 更新配色而不重置过渡进度，`VisibilityAt` / `ExploredAt` 返回每格平滑后的 `[0, 1]` 系数，`DrawSoft` 会忽略 nil 参数或属于其他 `Fog` 实例的遮罩。

## 连续世界空间迷雾（`WorldFog`）

对于使用任意多边形或线段墙体的非网格 2D 世界，`WorldFog` 基于 `lights2d.VisibilityPolygon` 与 `[]lights2d.Occluder` 计算连续可见多边形，并在与世界对齐的遮罩纹理中维护已探索与当前可见区域：

```go
wf := fog.NewWorldFog(
	core.Bounds{Size: core.Size{Width: 640, Height: 360}},
	fog.WorldFogOptions{Resolution: 1, BlurRadius: 2},
)
wf.SetOccluders([]lights2d.Occluder{
	lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 200, Y: 100}, Size: core.Size{Width: 20, Height: 120}}),
})
wf.AddSource(fog.WorldSource{Team: player, X: 120, Y: 160, Radius: 180, Angle: 0, Spread: math.Pi / 2})
wf.Update()
wf.Step(dt.Seconds())
wf.Draw(d, player, cam)
```

- `StateAt(team, x, y)`、`VisibleAt` 与 `ExploredAt` 在 `Update()` 后立即按世界坐标查询状态。
- `ResetExplored(team)` 与 `ResetAllExplored()` 清除已探索记忆但保留当前视野源可见的区域（与 `Fog.Forget` 一致）；`ExploreAll(team)` 将整个区域标记为已探索。
- 无效或非正尺寸的边界会返回非激活的 `WorldFog`（查询返回 `Unseen`，`Draw` 不产生绘制操作）；超大边界或分辨率会自动限制在 `MaxMaskDim` 与 `MaxMaskPixels` 以内，避免内存溢出。

## 存档

`Fog` 序列化为带版本号的 JSON 文本，因此可以放进游戏自身的状态里存入 `save.Store` 的存档槽：

```go
type saved struct {
	Units []unitSave `json:"units"` // 每个单位保存自己的 fog.SourceID
	Fog   *fog.Fog   `json:"fog"`
}

store.Save("slot1", saved{Units: units, Fog: f})

var s saved
store.Load("slot1", &s) // s.Fog 看到的和已探索的与 f 完全相同
```

```json
{"version":2,"width":3,"height":2,"tileWidth":8,"tileHeight":8,"opaque":[".#.","..."],"nextSource":2,"sources":[{"id":1,"team":2,"col":2,"row":1,"radius":1},{"id":2,"team":1,"col":0,"row":0,"radius":0}],"teams":[{"team":1,"explored":["#..","..."]},{"team":2,"explored":[".##",".##"]}]}
```

- 快照（`FormatVersion = 2`；版本 1 快照继续兼容可读）包含网格和瓦片尺寸、可选的投影字段（`orientation`、`staggerAxis`、`staggerIndex`、`hexSideLength`，正交网格省略）、不透明格子、可选的每格高度数组 `elevation`（全为 0 时省略）、带 ID 与可选 `angle`/`spread`/`elevation` 字段的视野源，以及每个队伍以 `.` 和 `#` 组成的行表示的已探索格子。可见格子不存储：加载时根据视野源、地形高度和不透明格子重新计算。
- 同一份迷雾总是写出相同的字节：字段顺序固定，视野源按 ID 排列，队伍按升序排列，不含时间戳。加载后再保存不会改变任何内容。
- 加载保留视野源 ID 和下一个待分配的 ID，因此单位存下的 `fog.SourceID` 仍能移动它的视野源。
- 加载会拒绝未知字段、缺失的版本号、更新的版本（`ErrFutureVersion`）、版本 1 快照中出现 v2 字段（`elevation` 或视野源 `angle`/`spread`/`elevation`）、与网格尺寸不一致的行、负数 `spread`、顺序错误或重复的视野源与队伍、ID 为 0 或大于 `nextSource` 的视野源、所属队伍没有已探索网格的视野源、大于 `MaxCells` 的网格，以及恰好一边尺寸为零的网格；其他错误都包装 `ErrInvalidSnapshot`，被拒绝的快照不会改变迷雾。
