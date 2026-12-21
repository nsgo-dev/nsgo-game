---
title: 建造网格
description: 按足迹和规则在方形、六边形或等距网格上放置建筑。
group: 界面与玩法
order: 75
---

`game/placement` 放置占据多个格子的物体，例如建筑、塔、围栏、洒水器和家具：足迹由格子遮罩、枢轴和允许的旋转组成，从带版本的 YAML 加载；在方格或六边形格上记录占用；按物体下方和周围格子的标签判断能否放置，标签可从瓦片地图和 3D 网格地图读取；确认前在指针或手指下预览物体的虚影；变更可撤销；已放置的物体保存为确定性的 YAML 列表。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/placement"
```

## 足迹

足迹文档列出游戏在一种网格上放置的形状：

```yaml
version: 1
lattice: square
footprints:
  - name: farmhouse
    mask:
      - xx
      - x.
    rotations: [0, 1, 2, 3]
    requires: [soil]
    forbids: [water]
    adjacent: [road]
    entrances:
      - cell: {x: 0, "y": 2}
        requires: [path]
```

- `lattice` 为 `square` 或 `hex`。方格是正交和等距瓦片地图的列与行，也是 3D 网格地图的 X 与 Z 格；等距地图就是画成菱形的方格。六边形格使用轴向坐标，`x` 为 q，`y` 为 r。
- `mask` 由等长的行组成：`x` 表示占据该格，`.` 表示空格。不要用 `#`，它在 YAML 里开始一段注释。
- `pivot` 是遮罩中的一格（按列和行），物体放置时它落在目标格上，旋转也绕它进行；默认为左上角的格子，不要求被占据。
- `rotations` 是物体允许的顺时针旋转：方格上为 0 到 3 个四分之一圈，六边形格上为 0 到 5 个六分之一圈，按升序排列。省略时只允许 0。
- `requires` 是每个被占格子都必须有的标签，`forbids` 是任何被占格子都不能有的标签，`adjacent` 中的每个标签都必须出现在物体旁边的至少一个格子上：方格指共享一条边的四个格子，六边形格指周围的六个格子。
- `entrances` 是物体旁边的特定格子，每个都必须带有它 `requires` 中的标签，例如门前的小路。入口的 `cell` 与 `pivot` 一样按遮罩的列和行计，必须是遮罩未占据、且紧挨某个被占格子的格子：`{x: 0, "y": 2}` 就在 farmhouse 最下一行的正下方。入口随物体一起旋转，所以 `adjacent` 在任意一侧有路即可通过，而门背对小路的 farmhouse 会被拒绝。

`placement.Parse` 读取文档，`placement.Encode` 写出文档；未知字段、缺失或不支持的版本以及上述每条规则的违反都会被拒绝，并返回指明字段的 `*loaderr.Error`。格式说明见[文件格式](formats.md#建造足迹)。

## 地形

网格通过 `Terrain` 查询哪些格子存在以及每格有哪些标签：

```go
type Terrain interface {
	Contains(c placement.Cell) bool
	HasTag(c placement.Cell, tag string) bool
}
```

`tileterrain.Terrain` 从瓦片地图读取地形，`gridmapterrain.Terrain` 从 3D 网格地图读取；`placement.Area` 是保存在内存中的地形，提供 `Add`、`AddRect`、`Untag` 和 `Delete`。需要自己的标签（例如玩家修好的道路旁边）的游戏可以嵌入其中之一并重写 `HasTag`。带有 `Lattice()` 方法的地形（两个适配器都有）必须与文档的格子类型一致，否则 `NewGrid` 会拒绝它。

### 瓦片地图

`game/pkg/placement/tileterrain` 把网格放在[瓦片地图](tilemap.md)上：

```go
terrain := &tileterrain.Terrain{
	Map:   m,
	Flags: map[string]tilemap.TileFlags{"buildable": flagBuildable},
	Data:  []string{"terrain", "road"},
}
grid, err := placement.NewGrid[string](doc, terrain)
if err != nil {
	return err
}
cell := terrain.CellAt(cam.ScreenToWorld(pointer))
center := terrain.Center(cell)
```

- 某个地面图层在格子上有瓦片时，该格子就在地图上：地面图层是 `Layers` 列出索引的瓦片图层，留空时是全部瓦片图层。
- `Flags` 把瓦片标志作为标签：格子的标志（`FlagsAt`，包括 `SetCellFlags` 的覆盖）含有 `flagBuildable` 的某一位时，格子带有 `buildable`。
- `Data` 指定图块集中带类型的自定义数据层：`bool` 层在地面瓦片的值为 true 时给格子打上该层自己的名字，`string` 层给格子打上它的值，例如 `terrain` 层中的 `soil` 或 `water`。
- 正交和等距地图是方格，格子就是瓦片的列和行。交错地图是按偏移行或列索引的等距地图，因此 `Cell(col, row)` 和 `Tile(cell)` 在它的瓦片与菱形的列和行之间转换，足迹在后者中可以整体旋转。六边形地图是轴向坐标的六边形格，经由地图的 `OffsetToAxial` 和 `AxialToOffset` 转换。
- `CellAt(point)` 把世界坐标中的点对齐到它下方的格子，`Center(cell)` 返回格子在世界坐标中的中心，用于绘制。

### 3D 网格地图

`game/pkg/placement/gridmapterrain` 把网格放在 [3D 网格地图](world3d.md)的一层地面上：格子 `(x, y)` 是地图的格子 `(x, Floor, y)`，地面在格子上有网格瓦片时该格子就在地图上，`Tags` 按名字给每种网格瓦片指定标签。

```go
terrain := &gridmapterrain.Terrain{Map: gm, Floor: 0, Tags: map[string][]string{"grass": {"soil"}, "path": {"road"}}}
cell, ok := terrain.CellOnRay(pointerRay)
if ok && grid.Place("barn-1", "barn", cell, rotation) == nil {
	gm.SetCell(world3d.GridCoord{X: cell.X, Y: 1, Z: cell.Y}, barnTile, gridmapterrain.Orientation(rotation))
}
```

`CellOnRay` 返回一条射线（例如相机穿过指针的射线）与地面顶面（`Surface()`）相交处的格子，`CellAt` 返回包含某个世界坐标点的那一列格子，`Center` 返回格子顶面的中心。`Orientation(rotation)` 是让网格从上方看顺时针旋转的网格地图朝向，与足迹的旋转方向一致。

## 放置物体

`placement.NewGrid[ID](doc, terrain)` 返回一个空网格，其中物体的形状取自该文档。`ID` 可以是游戏选择的任意有序类型，例如字符串或实体编号。

```go
grid, err := placement.NewGrid[string](doc, &area)
if err != nil {
	return err
}
res := grid.CanPlace("farmhouse", placement.Cell{X: 3, Y: 2}, 1)
for _, c := range res.Cells {
	drawGhostCell(c, res.Blocked(c))
}
if res.OK() {
	err = grid.Place("house-1", "farmhouse", placement.Cell{X: 3, Y: 2}, 1)
}
```

- `CanPlace(footprint, cell, rotation)` 返回 `Result`：`Cells` 是物体将占据的格子，`Entrances` 是它按足迹顺序排列的入口格子，`Problems` 是被拒绝的全部原因。问题包括格子在地形之外（`Outside`）、已被其他物体占据（`Occupied`）、缺少必需标签（`MissingTag`）或带有禁止标签（`ForbiddenTag`），入口格子在地形之外或缺少入口要求的标签（`EntranceMissingTag`），以及针对整个物体的缺少相邻标签（`NotAdjacent`）、足迹不允许的旋转（`RotationNotAllowed`）或未知足迹。`Blocked(c)` 报告是否有问题拒绝了格子 `c` 本身（被占格子或入口格子），预览可据此把它画成红色、其余画成绿色。
- 旋转可以是任意整数，按网格的旋转步数取模，因此旋转按钮可以一直加一。
- `CanMove(id, cell, rotation)` 检查移动；物体离开的格子不会阻挡它。
- `Place`、`Move` 和 `Remove` 修改网格。被拒绝的放置或移动返回带有 `Result` 的 `*RefusedError`；ID 已存在时返回 `ErrDuplicateID`，ID 不存在时返回 `ErrUnknownID`。
- `At(cell)`、`Get(id)`、`Cells(id)`、返回已旋转入口格子以便寻路到门口的 `Entrances(id)`、`Len()` 和按 ID 顺序遍历物体的 `All()` 用于读取网格。

## 虚影

`Ghost` 是玩家正在放置或移动、尚未确认的物体。`grid.Ghost(id, footprint, cell, rotation)` 为新物体创建虚影，`grid.GhostOf(id)` 创建移动已放置物体的虚影，该物体自身的格子不会阻挡它。在应用它的变更之前，虚影不会修改网格。

```go
ghost := grid.Ghost("house-2", "farmhouse", terrain.CellAt(cam.ScreenToWorld(screenCenter)), 0)

res := ghost.Check()
for _, c := range res.Cells {
	drawGhostCell(terrain.Center(c), res.Blocked(c))
}

change, err := ghost.Confirm()
if err == nil {
	history.Do(change)
}
```

- `Check()` 按网格的当前状态检查虚影，用于把每个格子画成绿色或红色，并且只在 `OK()` 时启用确认按钮。
- 使用鼠标时，`Hover(cell)` 把枢轴放到指针下方的格子上，点击即确认。
- 使用触摸时，落在虚影某个格子上的手指会抓住它（`Grab(cell)` 返回 true），`Drag(cell)` 按手指抓住的格子移动它，物体不会跳到手指下方；`Drop()` 让它停在原处，由确认按钮放置。落在虚影之外的触摸（`Grab` 返回 false）交给视图处理，用于平移地图或用 `Set` 把虚影移到那里。
- `Rotate(1)` 转到足迹允许的下一个旋转，`Rotate(-1)` 转到上一个。
- `Confirm()` 返回放置或移动该物体的变更但不应用它，交给撤销历史的 `Do` 或变更的 `Apply`；放不下时返回 `*RefusedError`；新物体的 ID 已被放置时返回 `ErrDuplicateID`，`Check()` 不报告这种情况。

## 撤销

`PlanPlace`、`PlanMove` 和 `PlanRemove` 检查一项变更并把它作为 `Change[ID]` 返回，但不应用它。`Change` 是 [undo](undo.md) 的一个操作，因此撤销历史可以应用、撤销和重做它：

```go
history := undo.New[*placement.Grid[string], placement.Change[string]](grid)
change, err := grid.PlanMove("house-1", placement.Cell{X: 4, Y: 2}, 0)
if err != nil {
	return err
}
history.Do(change)
history.Undo()
```

## 保存

`grid.Layout()` 以 `Layout` 返回已放置的物体，`placement.EncodeLayout` 按 ID 升序写出，因此同一个网格总是保存出相同的字节：

```yaml
version: 1
objects:
  - id: house-1
    footprint: farmhouse
    at: {x: 3, "y": 2}
    rotation: 1
```

`placement.ParseLayout[ID]` 读回布局，`grid.Load(layout)` 恢复它，并按足迹、地形和排在前面的物体检查每个物体；任何物体被拒绝时都不做任何修改，错误中会指明该物体。格式说明见[文件格式](formats.md#建造布局)。

## 在模板中使用

[towerdefense2d](template-towerdefense2d.md) 模板将 `placement.Grid`、`placement.Ghost` 和 `tileterrain.Terrain` 与瓦片地图的可建造标志结合使用；[rts2d](template-rts2d.md) 模板使用 `placement.Grid` 和 `placement.Ghost` 管理 3×3 总部以及 2×2 兵营的触屏拖动确认建造。
