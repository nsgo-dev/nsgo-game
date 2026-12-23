---
title: procgen
description: 用种子生成地牢、洞穴和瓦片图案。
group: 2D 游戏
order: 57
---

`github.com/nsgo-dev/nsgo-game/pkg/procgen` 在瓦片网格上生成 2D 关卡，提供四种生成器：以走廊相连的 BSP 房间、元胞自动机洞穴、基于 YAML 规则文件的波函数坍缩，以及在地牢布局图上拼接手工房间模板。

每个生成器都接收一个 [`random.Stream`](determinism.md)，所有随机数都取自它，所以相同的种子与配置在任何操作系统和架构上都生成逐格相同的关卡。BSP、Cave 与 GenerateRooms 的可行走格子总是构成一个 4 连通区域；WFC 也是如此，除非设置了 `AllowDisconnected` 或其规则没有可行走瓦片。

## Grid

`Grid` 是 `Width` × `Height` 个 `uint32` 值，按行存放在 `Cells` 中。BSP 与 Cave 写入 `procgen.Wall`（0）和 `procgen.Floor`（1）；WFC 写入每格瓦片在规则集中的索引。

```go
g.At(x, y)            // 网格外返回 Wall
g.Set(x, y, procgen.Floor)
g.Fill(procgen.Rect{X: 2, Y: 2, W: 5, H: 3}, procgen.Floor)
fmt.Print(g)          // '#' 为 Wall，'.' 为 Floor，更大的值为 'a'...
```

`Regions(passable)` 对 `passable` 接受的格子做洪水填充，按从大到小返回各 4 连通区域。`Connected(passable)` 报告区域是否至多一个。BSP 与 Cave 的关卡用 `procgen.IsFloor`，WFC 的关卡用 `rules.Walkable`；游戏修改关卡后也可以再跑一次同样的检查。

`Paint` 把网格复制到 [tilemap](tilemap.md) 的某一层，并把每个值映射为瓦片 GID：

```go
m := tilemap.New(g.Width, g.Height, 16, 16, tileset)
m.Layers = append(m.Layers, tilemap.TileLayer{Name: "ground", Visible: true})
g.Paint(m, 0, 0, 0, func(v uint32) uint32 {
	if v == procgen.Floor {
		return floorGID
	}
	return wallGID
})
```

## BSP 房间

`BSP` 把关卡切分为若干分区，在每个叶子分区放一个房间，再用 L 形走廊经由最近的一对房间连接兄弟分区，因此每个房间都可到达。

```go
streams := random.NewStreams(runSeed)
d, err := procgen.BSP(streams.Stream("floor-3"), procgen.BSPConfig{
	Width:  80,
	Height: 50,
	Loops:  3, // 额外的走廊，让关卡带环路
})
// d.Grid、d.Rooms（以 Rect 表示的房间）、d.Corridors（From、To、Path）
```

| 字段 | 默认值 | 含义 |
| --- | --- | --- |
| `MinLeaf` | 10 | 分区的最小边长；分区的某条边不小于它的两倍时继续切分 |
| `MinRoom` | 4 | 房间的最小边长 |
| `MaxRoom` | 0 | 房间的最大边长；0 表示房间可占满分区 |
| `Padding` | 1 | 房间与分区边缘之间的墙格数，保证房间不会相互合并 |
| `Loops` | 0 | 在随机房间之间额外加的走廊数 |

关卡最外一圈始终是墙。出生点可放在 `d.Rooms[0]`，出口放在离它最远的房间。

## 元胞自动机洞穴

`Cave` 先按 `WallChance` 把关卡内部随机填成墙，再平滑 `Steps` 次：8 个邻居中至少 `WallAt` 个是墙的格子变为墙，至多 `FloorAt` 个是墙的格子变为地面。剩下的若干洞穴随后合成一个：

- 默认只保留最大的洞穴，其余填成墙。
- 设置 `Join` 时，每个不少于 `MinRegion` 格的洞穴都沿穿过岩石的最短路径打通到最大的洞穴。

```go
g, err := procgen.Cave(random.New(seed), procgen.CaveConfig{
	Width:     64,
	Height:    40,
	Join:      true,
	MinRegion: 6,
})
if errors.Is(err, procgen.ErrNoFloor) {
	// 噪声被平滑成了整块岩石，换下一个种子
}
```

默认值为 `WallChance` 0.45、`Steps` 5、`WallAt` 5、`FloorAt` 3。只有 `WallAt` 也未设置时 `FloorAt` 才取默认值；设置了 `WallAt` 后，`FloorAt` 为 0 表示只有没有墙邻居的格子才变为地面。

格子数超过 `procgen.MaxCells`（2^24）或某条边超过 `procgen.MaxSide` 的关卡，每个生成器都会拒绝，返回包装了 `ErrInvalidConfig` 的错误。

## 波函数坍缩

`WFC` 用简单瓦片模型填充网格：把剩余瓦片最少的格子按权重坍缩为一个瓦片，再把相邻规则传播给邻居；遇到矛盾时重新开始，至多 `Attempts` 次（默认 20），之后返回 `ErrNoSolution`。

瓦片及其规则写在 YAML 文件里：

```yaml
version: 1
tiles:
  - name: floor
    weight: 6
    walkable: true
  - name: pillar
    weight: 1
  - name: water
    weight: 2
neighbors:
  - {left: floor, right: floor}
  - {left: floor, right: pillar}
  - {left: pillar, right: floor}
  - {up: floor, down: floor}
  - {up: floor, down: pillar}
  - {up: pillar, down: floor}
  # ...
```

- `version` 必须为 1，未知字段会被拒绝。
- 每个瓦片有唯一的 `name` 和正数 `weight`（相对出现频率），所有权重之和必须是有限数；`walkable` 标记连通约束要连起来的瓦片。
- `neighbors` 的每一项允许一个有序对：`left` 紧挨在 `right` 左边，或 `up` 紧挨在 `down` 上方。未列出的组合一律禁止，所以对称规则要把两种顺序都写上。

```go
rules, err := procgen.ParseRules(data)
g, err := procgen.WFC(random.New(seed), procgen.WFCConfig{Width: 32, Height: 24, Rules: rules})
// g.At(x, y) 是 rules.Tiles 的索引
```

坍缩过程中，路径约束保持可行走瓦片连通：已无法到达可行走区域的格子会去掉其可行走瓦片，而一旦失去就会把可行走区域分开的格子会去掉其他瓦片。因此 WFC 返回的关卡至少有一个可行走格子，并能通过 `Connected(rules.Walkable)`。设置 `AllowDisconnected` 可关闭该约束。

`Fixed` 在求解前固定格子：每个格子列出它可取的瓦片，所以 `{X: 0, Y: 5}: {"door"}` 会在左边缘放一个入口。`Border` 以同样方式限制所有边缘格子，所以 `Border: []string{"wall"}` 会把关卡封闭起来；边缘格子上的固定会替换那里的边界瓦片，所以下面的例子在四周是墙的关卡上开出一扇门。这些限制在第一次坍缩前就沿规则传播，所以 WFC 返回的每个关卡都满足它们，周围也符合规则；没有关卡能满足的限制返回 `ErrNoSolution`。

```go
cfg := procgen.WFCConfig{Width: 32, Height: 24, Rules: rules, Border: []string{"wall"}, Fixed: map[procgen.Point][]string{{X: 16, Y: 0}: {"door"}}}
```

每次坍缩都会重新扫描网格，开启约束时还要重新搜索可行走区域，所以一次求解的开销大约是格子数的平方：32 × 24 需要几十毫秒，64 × 64 约一秒，128 × 128 则超过十秒。因此 `WFC` 至多接受 `procgen.MaxWFCCells`（64 × 64）个格子；更大的地图请用较小的块拼成，或改用 BSP 或 Cave。

`EncodeRules` 以固定的字段顺序把规则集写回 YAML，瓦片与 neighbors 保持原有顺序，所以解析再编码它写出的文件会逐字节还原。

## 基于地牢图的房间模板

`GenerateRooms` 根据生成的 `LayoutGraph`（包含起点、终点、分支、环路以及锁与钥匙的递进关系）拼接手工设计的房间模板，生成肉鸽风格地牢关卡。

房间模板写在带版本号的 YAML 文件中：

```yaml
version: 1
rooms:
  - id: entry
    weight: 1
    tags:
      - start
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
      - side: east
        offset: 2
      - side: west
        offset: 2
    tiles:
      - '###.###'
      - '#.....#'
      - '.......'
      - '#.....#'
      - '###.###'
  - id: boss_vault
    tags:
      - goal
    width: 7
    height: 5
    source: rooms/boss_vault.tmj
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
```

- `version` 必须为 1（`RoomTemplatesVersion`），未知字段会被拒绝。
- 每个房间有唯一的 `id`、可选的正数权重 `weight`（默认 1）、可选标签 `tags`（如 `start`、`goal`、`key`、`combat`）、可选的 `allowRotate`（允许按 90° 顺时针旋转）以及至少一个门洞 `doors`（`side` 为 `north`/`south`/`east`/`west`，从 0 开始的 `offset`，可选 `width` 默认为 1，可选 `channel` 限制只有同频道的门洞能对接）。
- 每个房间必须二选一地指定内联 ASCII `tiles`（`#` 表示 `Wall`，`.` 表示 `Floor`，`a`..`z` 映射为 `2..27`）或外部文件引用 `source`（如 `.tmj` 瓦片地图或场景文件）及 `width`、`height`。
- `ParseRoomTemplates` 与 `EncodeRoomTemplates` 会校验并按固定字段顺序以 2 空格缩进做无损往返编码。

### 布局图与锁/钥匙递进

可以用 `GenerateGraph` 单独生成 `LayoutGraph`，或用 `GenerateRooms` 一步完成构图与摆放：

| 字段（`GraphConfig`） | 默认值 | 含义 |
| --- | --- | --- |
| `CriticalPath` | 5 | 从 `Start` 到 `Goal` 的主路径房间数（至少为 2） |
| `Branches` | 0 | 从主路径与已有分支延伸出的支路房间数 |
| `BranchMaxDepth` | 2 | 单条支路的最大延伸深度 |
| `Loops` | 0 | 在同一锁层级内额外添加的目标环路边数 |
| `Locks` | 0 | 放置在主路径上的锁/钥匙对数量（必须小于 `CriticalPath`） |
| `MaxDegree` | 4 | 单个房间最多连接的通道数 |

锁将地牢划分为 `0..Locks` 递进层级。每把锁的钥匙都放在严格早于该锁的层级中，而环路只连接同一层级（且生成树奇偶性相反，保证偶长环）的房间。`graph.VerifyLocks()` 验证从 `Start` 出发无需越过某把锁即可拿到对应的钥匙，且拿到钥匙后可到达 `Goal`。

### 自由拼接与 Spelunky 风格房间网格模式

```go
templates, err := procgen.ParseRoomTemplates(data)
lvl, err := procgen.GenerateRooms(random.New(seed), procgen.RoomsConfig{
	Templates: templates,
	Mode:      procgen.PlacementGrid, // 或 procgen.PlacementStitch（默认）
	GridCols:  4,
	GridRows:  4,
	Graph: procgen.GraphConfig{
		CriticalPath: 6,
		Branches:     4,
		Loops:        2,
		Locks:        2,
	},
})
// lvl.Grid（满足 Connected）、lvl.Rooms（TemplateID、Source、Bounds、GridSlot、Rotation、Role、KeyID）、
// lvl.Doors（FromRoom、ToRoom、Cells、LockID）、lvl.Graph
```

- `PlacementStitch`（默认）通过对齐匹配的门洞自由拼接不同尺寸的房间且不重叠，并在同层级对齐门洞处闭合环路；若一次尝试受阻则从 `random.Stream` 确定性重试，最多 `Attempts` 次（默认 50），失败时返回 `ErrNoLayout`。
- `PlacementGrid` 将等尺寸模板摆放在 `GridCols × GridRows` 的粗粒度房间格中（均为 0 时自动估算尺寸），类似 Spelunky 从第 0 行向下展开并让所有图边对齐相邻槽位。
- `PlaceRooms` 支持将已有的 `LayoutGraph` 按上述任一模式摆放。
- 对于通过 `source` 引用 `.tmj` 或场景文件的模板，可传入 `ResolveGrid` 回调（配合 `procgen.GridFromTilemap` 与 `tilemap.LoadTiled`）把瓦片写入 `Grid`；未提供 `ResolveGrid` 时会自动生成带外墙与地面内部的默认占位。未使用的门洞会被 `Wall` 封闭，已连接的门洞会被打开，保证 `Grid.Connected` 始终成立。

## 程序化放置

放置文件（`*.placement.yaml`）是一串有序的步骤。每个步骤写出一个以其 `id` 命名的点集：采样步骤在区域、形状或瓦片地图图层上采样，过滤步骤从 `input` 指定的某个先前步骤的点集中保留一部分点。任何步骤都可以旋转、缩放和抖动自己的点；带 `prefab` 或带权重 `spawn` 列表的步骤会把它的点加入结果，两者都没有的步骤只供后续步骤读取：

```yaml
version: 1
seed: 42
steps:
  - id: road
    sampler: shape
    count: 10
    minDistance: 3
    shapes:
      - polygon: [[0, 9], [40, 9], [40, 11], [0, 11]]
    prefab: lamp
  - id: scatter
    sampler: poisson
    minDistance: 2.5
  - id: off-road
    filter: distanceTo
    input: scatter
    to: road
    minDistance: 3
  - id: wild
    filter: subtract
    input: off-road
    shapes:
      - circle: {x: 30, "y": 25, radius: 6}
  - id: trees
    filter: density
    input: wild
    density: 0.8
    noiseFrequency: 0.1
    rotation: [0, 360]
    scale: [0.8, 1.2]
    jitter: 0.4
    spawn:
      - prefab: oak
        weight: 3
      - prefab: pine
```

| 步骤 | 读取字段 | 作用 |
| --- | --- | --- |
| `sampler: grid` | `spacing`、`count` | 在坐标为整数 `spacing`（默认 1）整数倍的每个格子上放一个点；`count` 为正数时随机保留这么多个 |
| `sampler: poisson` | `minDistance` | 用彼此距离不小于 `minDistance` 的点填满区域 |
| `sampler: shape` | `shapes`、`count`、`minDistance` | 在 `shapes` 的并集内随机放 `count` 个点，可选地保持不小于 `minDistance` 的间距；形状放满时会少于 `count` |
| `sampler: tiles` | `layer`、`tiles`、`count` | 在瓦片地图的瓦片图层 `layer` 中，每个放着 `tiles` 所列全局瓦片 ID 之一（`tiles` 为空时为任意瓦片）的格子上放一个点；忽略翻转标志，`count` 为正数时随机保留这么多个 |
| `sampler: surface` | `density`、`spacing`、`minDistance`、`count`、`foliageSeed`、`densityMap` | 在地形高度图的 XZ 范围内按候选密度 `density`（每平方单位）、平均间距 `spacing` 或泊松最小间距 `minDistance`（三选一）散布点，并填充每个点的 `Height` 与 `Normal`；设置 `foliageSeed`（仅限 density 或 spacing，且不能设 `rotation`）时，按 `world3d.Scatter` 对同一种子植被层的方式放置、旋转和缩放这些点，并可用 `densityMap` 稀疏化 |
| `sampler: path` | `path`、`spacing`、`offset`、`count` | 沿具名 `tween.BezierPath`（例如场景中的 `path2d` 对象）按等弧长 `spacing` 采样，并沿路径法线横向偏移 `offset`（正值向右、负值向左） |
| `filter: density` | `input`、`density`、`densityMap`、`noiseFrequency` | 以概率 `density` 保留每个点；设置 `densityMap` 时再乘以具名灰度密度图的值，设置 `noiseFrequency` 时再乘以映射到 0–1 的带种子 simplex 噪声 |
| `filter: distanceTo` | `input`、`to`、`minDistance`、`maxDistance` | 保留到 `to` 中最近点的距离不小于 `minDistance` 且不大于 `maxDistance` 的点 |
| `filter: subtract` | `input`、`shapes` | 去掉落在任一 `shapes` 内的点 |
| `filter: attribute` | `input`、`layer`、`attribute`、`values` | 保留所在格子在瓦片图层 `layer` 中的瓦片、其自定义数据 `attribute` 等于 `values` 之一的点；数字按数值比较 |
| `filter: slope` | `input`、`minSlope`、`maxSlope` | 保留地形表面坡度（角度，范围 `[0, 90]`）落在 `minSlope` 与 `maxSlope` 之间的点；落在高度图外的点会被去掉 |
| `filter: height` | `input`、`minHeight`、`maxHeight` | 保留地形海拔落在 `minHeight` 与 `maxHeight` 之间的点（支持负数）；落在高度图外的点会被去掉 |

- `version` 必须为 1（`PlacementVersion`）。未知字段、步骤的采样器或过滤器不读取的字段，以及不是先前步骤的 `input` 或 `to` 都会被拒绝。
- 形状是 `circle`（`x`、`y`、`radius`）或至少三个 `[x, y]` 顶点的 `polygon`，按奇偶规则判断内部。坐标与距离以格（2D）或世界 XZ 单位（传入地形高度图时，`Y` 存放世界 Z、`Height` 存放世界 Y）表示。grid 与 poisson 步骤在传给 `Points` 的区域上采样；tiles 步骤读取其瓦片图层（无限地图的分块图层从 `StartX`、`StartY` 开始）；surface 步骤在地形高度图的 XZ 范围上采样；path 步骤沿具名 `BezierPath` 采样；shape 步骤在形状所在的位置采样。
- 变换字段对任何步骤均有效：`rotation` 与 `scale` 是逐点抽取的 `[min, max]` 范围（分别为角度和正的缩放系数），`jitter` 把每个点在该半径的圆内随机偏移，`alignToNormal`（`[0, 1]`）在提供高度图时把每个点的朝上向量从竖直 `+Y`（0）插值对齐到地形表面法线（1），`tilt` 是 `[0, 180]` 内以度为单位的 `[min, max]` 范围，让每个点的朝上轴绕一条方向随机的水平轴倾斜（相对对齐后的朝上向量），`heightOffset` 是以世界单位计的 `[min, max]` 范围，加到每个点的地形高度上（负值表示下沉）。`PlacementPoint.Euler3D()` 可将 `Rotation`、`Tilt`、`TiltAxis` 与 `Normal` 转换为与 `sceneformat.ObjectDoc` 一致的固定轴 `Rz * Ry * Rx` 欧拉角，3D 场景运行器把每个对象放在 `Height + HeightOffset` 处。
- 生成字段对任何步骤均有效（`prefab`、`mesh`、`tile`、`spawn` 至多设置其一）：`prefab` 生成预制体或实例化 `*.scene.yaml`，`mesh` 生成内置基础几何体或 glTF 模型路径，`tile` 生成不带翻转标志的全局瓦片 ID，`spawn` 为带权重列表，每项指定 `prefab`、`mesh` 或 `tile` 之一（`weight` 默认为 1）。
- 每个步骤按自己的 `id` 从 `seed` 派生独立的 `random.Stream`，采样器直接从这个流取数，密度、噪声、变换、倾斜、高度偏移和生成再各自从它派生子流（无缝步骤中按每个点的世界锚点逐点派生），所有乘加算术避免融合乘加，因此增加、删除或调整步骤顺序不会移动其他步骤的点，给步骤加上变换或生成列表不会移动它的点，同一文件和输入在 amd64 与 arm64 上都能得到逐位相同的点。

### 地形、路径、植被与流式区块

同一个文件可以组合路径、地形高度图、坡度/高度/密度图过滤、法线对齐以及网格或瓦片生成：

```yaml
version: 1
seed: 19
steps:
  - id: road-posts
    sampler: path
    path: road
    spacing: 4
    offset: 1.5
    prefab: post
  - id: ground
    sampler: surface
    density: 0.25
  - id: mid-band
    filter: height
    input: ground
    minHeight: 1.5
    maxHeight: 8.5
  - id: gentle
    filter: slope
    input: mid-band
    maxSlope: 30
  - id: trees
    filter: density
    input: gentle
    density: 0.9
    densityMap: forest
    rotation: [0, 360]
    scale: [0.8, 1.3]
    alignToNormal: 0.6
    spawn:
      - mesh: models/pine.glb
        weight: 3
      - mesh: models/oak.glb
```

```go
p, err := procgen.ParsePlacement(data)
points, err := p.Points(procgen.PlacementInput{
	Width:     m.Width,
	Height:    m.Height,
	Tilemap:   m,
	Heightmap: hm,
	Paths:     map[string]*tween.BezierPath{"road": roadPath},
})
```

- **按区块运行时流式生成**：调用 `p.PointsForCell(in, procgen.PlacementCell{X, Y, MinX, MinY, MaxX, MaxY})` 或 `sceneformat.RunPlacementForCell(p, in, part, key, opts)`，即可针对流式分区的单个区块确定性地运行同一份放置文件，边界采用半开区间不重复、结果不依赖其他区块的加载状态。无缝步骤（采样器为不带 `count` 的 `grid`、`poisson`、`tiles`、`surface`（不带 `foliageSeed`）或 `path`，以及只读取这类步骤的过滤器）不论区块大小都得到同一个世界：每个点在一个世界锚点上采样（格点或瓦片格、世界对齐的 poisson 分块或 16 单位 surface 分块、路径采样序号），锚点既是点的名字也是其随机数的种子，poisson 间距跨区块边界仍然成立，每个步骤都会在区块之外按下游 `distanceTo` 过滤器与 `jitter` 的作用范围多算一圈。`Points` 把它的区域当作同一个世界的窗口，因此铺满该区域的各区块返回与它相同的点和 ID。`shape` 步骤和带 `count` 的步骤在每个区块内单独采样。
- **场景命令行与编辑器预览**：运行 `go tool game placement run <placement.yaml> <scene.yaml>`（或 `sceneformat.ApplyPlacement`）自动提取场景中的瓦片地图、`path2d` 路径和地形，把游戏没有传入的每个 `densityMap` 当作放置文件旁的灰度 PNG 读入（`sceneformat.ResolvePlacementDensityMaps`，`RunPlacementForCell` 与编辑器预览也会调用），并将生成的对象写入带明确标记的生成分组（`groups: [placement_generated]`、`properties: {generated: true}`），重复运行时幂等替换且不影响手摆对象。在编辑器中，`OpenPlacementPreview` / `SetPlacementPreview` 会在 2D 与 3D 视口绘制预览点与法线标记，在磁盘上的放置文件变更或编辑场景路径/地形时自动重跑，并通过 `ApplyPlacementPreview` 将生成分组纳入撤销栈写入场景。
- **植被文件兼容**：现有 `*.foliage.yaml` 文件继续通过 `world3d.ParseFoliage` 与 `world3d.Scatter` 正常工作；`procgen.PlacementFromFoliage(doc)` 可将 `world3d.FoliageDoc` 转换为等价的 `Placement` 管线（以各层自身种子作为 `foliageSeed` 的 `surface` 采样器、可选的 `slope`/`height` 过滤器、`alignToNormal` 与网格生成），其点就是 `world3d.Scatter` 为各层放置的实例；层的密度图以层名提供在 `PlacementInput.DensityMaps` 或 `Heightmap.FoliageDensity` 中。

`Points` 按步骤顺序返回生成步骤的点，每个步骤内部先按 Y 再按 X 排序，ID 形如 `trees@4,8`（无缝步骤的点，在任何运行中都以其世界锚点命名）或 `trees-0`（其他步骤的点，在区块 (1, 2) 的 `PointsForCell` 运行中为 `trees@1,2-0`）。放置文件无效或缺少/不匹配所需输入（瓦片地图、图层、属性、高度图、密度图或路径）时，它会返回一个指明步骤字段的错误。`ParsePlacement` 与 `EncodePlacement` 以规范的 2 空格缩进 YAML 逐字节往返。

## 种子

从本局的种子为每个关卡派生一个具名流，这样重新生成某一层不会改变其他层：

```go
streams := random.NewStreams(runSeed)
cave, _ := procgen.Cave(streams.Stream("cave-1"), caveCfg)
```

生成器会推进传入的流。要重新生成同一个关卡，传入一个相同种子的新流，或在生成前保存流的 `State()`，之后用 `SetState` 恢复。
