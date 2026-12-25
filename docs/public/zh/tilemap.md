---
title: tilemap
description: 加载 Tiled 和 LDtk 地图，让相机跟随玩家，并查询瓦片。
group: 2D 游戏
order: 41
---

`game/tilemap` 负责带视锥裁剪的正交、等距、交错与六边形瓦片地图绘制、Tiled `.tmx`/`.tmj` 地图（含内嵌或外部 `.tsx`/`.tsj` 图块集）、YAML 图块集（`*.tileset.yaml`）与动画瓦片加载、瓦片碰撞标志与射线查询，以及支持平滑跟随、边界限制和屏幕震动的 2D 相机。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/tilemap"
```

## Camera

`Camera` 将世界坐标映射到尺寸为 `Width × Height` 点、以 `(X, Y)` 为中心的视图中，按 `Zoom`（`<= 0` 视为 `1`）缩放，并按顺时针弧度 `Rotation` 旋转：

```go
bounds := m.WorldBounds()
cam := &tilemap.Camera{
	Width:  320,
	Height: 180,
	Zoom:   1,
	Bounds: &bounds,
}
```

### 跟随、边界限制与震动

在 `gameloop.Loop.Update` 中推进相机跟随与震动：

```go
// 按指数平滑跟随玩家（smoothing <= 0 表示直接对齐）
cam.Follow(playerPos, 8, dt)

// 推进当前屏幕震动
cam.Update(dt)

// 受击时触发确定性的屏幕震动
if tookDamage {
	cam.Shake(6, 250*time.Millisecond)
}
```

- `Clamp()` 在设置了 `Bounds` 时把 `VisibleBounds()` 限制在世界边界内；如果地图在某条轴上比视图还小，相机会在该轴居中。`Follow` 会自动调用 `Clamp`。
- `Shake(intensity, duration)` 按 `ShakeSeed` 生成确定性偏移并在 `duration` 内二次衰减归零（传入非正参数会取消当前震动）。可通过 `ShakeOffset()` 读取当前偏移。
- **创伤震动（Trauma shake）**：调用 `cam.AddTrauma(amount)`（多次受击累加并限制在 `[0, 1]`）以 `ShakeSeed` 为种子，按 `trauma²` 驱动平滑确定性噪声位移与滚转角，并由 `Camera.ShakeProfile`（`MaxOffset`、`MaxRoll`、`Frequency`、`Decay`，零值使用 `DefaultShakeProfile()`）配置。`cam.Update(dt)` 按 `Decay` 线性衰减直至精确归零；可通过 `Trauma()`、`ShakeOffset()` 和 `ShakeRoll()` 读取状态，或用 `SetTrauma(0)` 立即清零。
- 使用 `WorldToView(p)` 和 `ViewToWorld(p)` 在世界与视图坐标间换算，使用 `VisibleBounds()` 获取当前可见世界矩形。
- **锚点缩放、缩放插值与像素对齐**：调用 `cam.ZoomAt(viewPoint, newZoom)` 或 `cam.ZoomBy(viewPoint, factor)` 可在缩放与旋转下保持 `viewPoint` 下方的世界坐标点不变（设置 `Bounds` 时自动约束边界）。将 `cam.BeginStep()` / `cam.ResetInterpolation()` 与 `cam.InterpolatedPose(alpha)`、`cam.InterpolatedZoom(alpha)` 搭配使用，即可在固定步长之间平滑插值相机位姿与缩放。设置 `cam.PixelSnap = true` 会将 `Apply`、`WorldToView`、`ViewToWorld` 与 `VisibleBounds` 的视图平移对齐到整数点，并可通过 `cam.SubpixelOffset()` 读取 `[-0.5, 0.5]` 区间内的亚像素余量。

### 跟随支架（`CameraRig`）

当平台跳跃或俯视角相机需要拖拽边距（死区）、速度前瞻、目标偏移、独立的位置/旋转/缩放平滑，或边界变更时的平滑过渡时，可用 `CameraRig` 驱动 `*Camera`：

```go
rig := &tilemap.CameraRig{
	Camera:        cam,
	Offset:        core.Point{Y: -16},
	DeadZone:      tilemap.DragMargins(0.1, 0.15, 0.1, 0.2), // 或居中的 core.Bounds{Size: core.Size{Width: 0.2, Height: 0.2}}
	LookAhead:     core.Point{X: 0.25},
	MaxLookAhead:  48,
	PositionSpeed: 8,
	ZoomSpeed:     4,
	LimitSpeed:    6,
}

// 出生或切镜时立即对齐：
rig.Snap(playerPos, 0)

// 在 gameloop.Loop.Update 中每固定步推进（零堆分配）：
rig.Step(playerPos, playerVel, playerRot, dt)
cam.Update(dt)
```

- `DeadZone` 按视图尺寸比例定义死区（`Origin` 为零时居中，或用 `DragMargins(left, right, top, bottom)` 定义非对称边距）：目标在死区内的细小移动不会晃动相机。
- `LookAhead` 按 `targetVel` 提前偏移（欧氏长度受 `MaxLookAhead` 上限约束），目标停下后平滑回中。
- `PositionSpeed`、`RotationSpeed`（`FollowRotation` 为 `true` 时沿跨 `±π` 最短弧旋转）、`ZoomSpeed`（向 `rig.SetZoom(z)` 平滑过渡）和 `LimitSpeed`（`cam.Bounds` 变化时平滑过渡边界）均采用帧率无关的指数平滑（`<= 0` 表示立即对齐）。简单的指数追随仍可继续使用原有的 `Camera.Follow`。

### 双指平移与捏合

`ApplyPinchPan` 在单个步长内应用 `input.GestureRecognizer` 的双指状态：按两指间距的变化缩放，并移动相机，使两指中点下方的世界坐标点保持不动。

```go
g.Update(dt) // 游戏的 input.GestureRecognizer
if cam.ApplyPinchPan(g) && cam.Bounds != nil {
	cam.Clamp() // ApplyPinchPan 不会自动限制边界
}
```

它返回是否有两根手指按下；否则不做任何事。它接收的 `TwoFingerGesture` 接口只要求 `Pan`、`PinchCenter` 与 `PinchStepScale`，因此回放或测试无需真实触摸也能驱动相机。屏幕震动偏移不参与该计算。

### 绘制时应用相机

用 `d.Save()` / `d.Restore()` 包裹世界空间绘制，在绘制地图和世界精灵前调用 `cam.Apply(d)`：

```go
d.Save()
cam.Apply(d)
m.Draw(d, cam)
actorsBatch.Draw(d)
d.Restore()
```

把 `cam` 传给 `m.Draw(d, cam)` 或 `m.DrawLayer(d, layer, cam)` 后，只会遍历与 `cam.VisibleBounds()` 相交的行列。

## 加载 Tiled 地图

`LoadTiled` 会根据输入字节自动识别并解析 Tiled XML（`.tmx`）与 JSON（`.tmj`）地图到同一个 `*Tilemap`。它支持内嵌及外部 `.tsx`/`.tsj` 网格图块集与图片集合图块集（包含逐瓦片图片、可选子矩形、`tileoffset`、`objectalignment`，以及 `.tmx` 引用 `.tsj` 或 `.tmj` 引用 `.tsx` 的跨格式组合），支持有限图层与无限地图分块的 CSV、XML `<tile>` 以及 base64 瓦片数据（未压缩、`zlib` 与 `gzip`），同时支持地图 `backgroundcolor`、`renderorder`（在正交稠密、稀疏分块与静态缓存瓦片层绘制中均生效）与 `parallaxoriginx`/`parallaxoriginy`、图像层、嵌套图层组、图层着色 `tintcolor`（嵌套组间通道相乘）、Tiled Wang 地形集（`.tmj`/`.tsj` 与 `.tmx`/`.tsx` 中的 `wangsets`）与逐瓦片概率、GID 翻转位（`FlipHorizontal`、`FlipVertical`、`FlipDiagonal`）、对象层（包含遵循 `draworder` 的可绘制图块对象、作为数据加载的文本对象以及外部 `.tx`/`.tj` 对象模板）、带类型的自定义属性、动画瓦片，以及在 Tiled 碰撞编辑器中为瓦片绘制的碰撞形状。对于 `zstd` 压缩，加载器会返回带有文件、行号与修复提示的 `*loaderr.Error` 明确拒绝。

```go
//go:embed resources/maps/*.tmx resources/maps/*.tsx resources/maps/*.tx
var mapFS embed.FS

raw, err := mapFS.ReadFile("resources/maps/level1.tmx")
if err != nil {
	return err
}

m, err := tilemap.LoadTiled(raw, tilemap.TilesetLoader{
	LoadTileset: func(source string) ([]byte, error) {
		return mapFS.ReadFile("resources/maps/" + source)
	},
	LoadTemplate: func(source string) ([]byte, error) {
		return mapFS.ReadFile("resources/maps/" + source)
	},
	LoadImage: func(imagePath string) (core.ImageSource, error) {
		return core.Src("asset:maps/" + path.Base(imagePath)), nil
	},
})
if err != nil {
	return err
}
```

当 `LoadTileset` 为 nil 时，沿用 `TilesetLoader.LoadJSON` 的旧调用方仍可同时加载 `.tsj` 与 `.tsx` 外部图块集。

### 图片集合图块集、图块对象、对象模板与文本对象

- **图片集合图块集**：带有逐瓦片 `<image>` 的图块集会加载到 `Tileset.TileImages`（`map[uint32]TileImage`，以 0 起始的本地瓦片 ID 为键），保留每个瓦片自身的宽高和可选子矩形（`X`、`Y`、`Width`、`Height`），路径相对外部图块集目录解析。`Tileset.TileOffsetX`/`TileOffsetY` 会作用于瓦片层与图块对象绘制；`Tileset.ObjectAlignment`（`ObjectAlignmentUnspecified`、`TopLeft`、`Top`、`TopRight`、`Left`、`Center`、`Right`、`BottomLeft`、`Bottom`、`BottomRight`）控制图块对象的锚点（正交/交错/六边形地图默认 `BottomLeft`，等距地图默认 `Bottom`）。
- **绘制图块对象与图层着色**：`m.Draw(d, cam)` 会按 Tiled 的原始图层顺序穿插绘制瓦片层、图像层与对象层，通过 `m.DrawObjectLayer(d, layer, cam)` 绘制每个可见的 `ObjectTile`，完整应用图层可见性、不透明度、`TintColor`、偏移、视差、`DrawOrder`（默认 `"topdown"` 按 `Y` 升序稳定排序且不原地修改 `Objects`，`"index"` 保持切片顺序）、对象尺寸、顺时针旋转 `Rotation`、GID 翻转位、`tileoffset`、`objectalignment` 以及相机视锥裁剪。设置 `TileLayer.TintColor`、`ImageLayer.TintColor` 或 `ObjectLayer.TintColor` 后，绘制时会对该层像素乘以对应着色（同时设置 `Tinted: true` 与 `TintColor: 0` 可区分全透明 `#00000000` 与未着色）。
- **图层视差**：`TileLayer`、`ImageLayer` 和 `ObjectLayer` 上的 `ParallaxX` 与 `ParallaxY` 默认值为 `1`（随世界相机等速滚动）；`0` 将图层固定在屏幕上不随相机平移，`0` 到 `1` 之间适合远景慢速滚动，大于 `1` 适合前景加速滚动。图层组的视差因子会与子图层相乘（父层或子层任一为 `0` 都会使子层固定在屏幕上），`EncodeTiled` 会写出所有非 `1` 的视差因子（包括 `0`）。`LoadTiled`、`LoadLDtk`、`NewTileLayer`、`NewChunkedTileLayer`、`NewImageLayer` 与 `NewObjectLayer` 均会初始化 `ParallaxX: 1, ParallaxY: 1, HasParallax: true`；对于未设置 `HasParallax` 的手工结构体字面量，零值视差因子默认按 `1` 处理（将 `HasParallax` 设为 `true` 即可把某轴固定为 `0`）。`LoadTiled` 会把地图的 `parallaxoriginx`/`parallaxoriginy` 读入 `Tilemap.ParallaxOrigin`（视差图层与地图对齐的位置），`EncodeTiled` 会把它写回。
- **对象模板（`.tx` / `.tj`）**：当对象引用外部模板时，`LoadTiled` 通过 `TilesetLoader.LoadTemplate` 读取并按路径缓存模板，将模板的字段、几何形状与自定义属性和对象实例上的覆盖值合并，并把模板引用的图块集 GID 重映射到地图图块集中（若与地图已有外部图块集规范路径一致则直接复用）。
- **文本对象**：Tiled 的 `<text>` / `"text"` 对象会以 `Shape == ObjectText` 和 `Object.Text`（`*TextObject`，包含 `Text`、`FontFamily`、`PixelSize`、`Wrap`、`Color`、`Bold`、`Italic`、`Underline`、`Strikeout`、`Kerning`、`HAlign`、`VAlign`）作为结构化数据加载，供游戏侧自行排版绘制。
- **带类型的瓦片碰撞对象**：在 Tiled 瓦片碰撞编辑器中绘制并设置了 `type` / `class` 名称的碰撞对象（`.tmj`/`.tsj` 与 `.tmx`/`.tsx` 均支持），除了照常进入 `Tileset.Shapes` 以兼容既有调用方外，还会按该名称写入 `Tileset.PhysicsLayers` 与 `Tileset.TilePhysics`（支持可选对象属性 `oneWay`、`velocityX`、`velocityY`、`angularVelocity`、`friction`、`restitution` 和 `material`）。

### 用代码构建瓦片地图

对于程序化生成或测试，可以用 `NewGridTileset` 或 `NewAtlasTileset` 创建图块集，再直接填充 `Tilemap`：

```go
ts := tilemap.NewGridTileset(1, core.Src("asset:tiles.png"), 16, 16, 8, 64)
m := tilemap.New(40, 20, 16, 16, ts)
ground := tilemap.NewTileLayer("ground", 40, 20, nil)
m.Layers = append(m.Layers, ground)
m.SetTile(0, 5, 19, 1) // 图层 0，第 5 列第 19 行 -> GID 1
```

通过 `m.Layer("ground")` 和 `m.ObjectLayer("spawns")` 按名称查找图层与对象层。地图、图层、图块集、瓦片（`m.TileProperties(gid)`）和对象上的自定义属性都可通过 `Properties` 的类型化方法（`Bool`、`Int`、`Float`、`String`、`Color`、`File`、`ObjectID`、`Has`）读取。`m.TileClass(gid)` 返回瓦片的 Tiled 类（`class`，或 Tiled 1.10 及 1.9 之前的 `type`），`EncodeTiled` 会把它写回；`m.TileTags(gid)` 返回瓦片的 LDtk 枚举标签（已排序），没有标签时以其 Tiled 类作为唯一标签；`m.TileRawData(gid)` 返回瓦片的 LDtk `customData` 字符串。多边形与折线对象可通过 `obj.WorldPoints()` 获取叠加了 `(obj.X, obj.Y)` 的世界坐标顶点。

作为碰撞几何绘制的对象可用 `obj.PhysicsShape()` 转为 [physics](physics.md) 形状；`layer.PhysicsBodies()` 为每个对象返回一个静态 `physics.Body`，已按图层偏移移动，并以对象 ID 为 `ID`、对象类型为 `Tag`、对象本身为 `UserData`。隐藏的对象同样计入，因为碰撞图层通常是隐藏的：

| Tiled 对象 | 形状 |
| --- | --- |
| 矩形 | `Box`，旋转后为 `Polygon` |
| 椭圆 | 正圆为 `Circle`，否则为内接的 8 顶点 `Polygon` |
| 多边形 | 凸且不超过 8 个顶点时为 `Polygon`，否则为沿轮廓闭合的 `Chain` |
| 折线 | 两个点为 `Segment`，否则为开放的 `Chain` |
| 点、图块 | 无 |

```go
for _, ground := range m.ObjectLayer("collision").PhysicsBodies() {
	rigid.AddBody(physics.NewStaticRigidBody(ground.Shape))
}
```

不存在的图层不返回任何物体。与对象本身一样，这些物体位于地图的局部坐标中；对于用 `Origin` 放置的地图，用 `ground.Shape.Translated(float32(m.Origin.X), float32(m.Origin.Y))` 移动每个形状。

## Tiled Wang 集与多地形自动拼接

`LoadTiled` 会从内嵌 `.tmj`/`.tmx` 和外部 `.tsj`/`.tsx` 图块集中解析 Tiled `wangsets`（`corner`、`edge` 与 `mixed`）到 `Tileset.WangSets`，包含每个地形颜色（`WangColor`：`Name`、`Color`、`Tile`、`Probability`、`Class`、`Properties`）、每个瓦片按顺时针排列的 8 槽 `WangID`（`[Top, TopRight, Right, BottomRight, Bottom, BottomLeft, Left, TopLeft]`）以及逐瓦片概率权重（`Tileset.TileProbabilities` / `Tileset.TileProbability`）。

使用 `m.SetTerrain` 与 `m.SetTerrainRect` 可按 Tiled 地形画笔语义绘制草地、泥土、水域与悬崖等多地形过渡，统一支持正交与等距地图以及稠密与稀疏分块图层：

```go
ws := m.WangSet("Terrains") // 或 ts.WangSet("Terrains") / ts.WangSetAt(0)
grass, _ := ws.ColorIndex("Grass")
dirt, _ := ws.ColorIndex("Dirt")
water, _ := ws.ColorIndex("Water")

rng := random.New(42)
m.SetTerrainRect(0, 0, 0, m.Width, m.Height, ws, grass, rng)
m.SetTerrain(0, 4, 3, ws, dirt, rng)
m.SetTerrainRect(0, 6, 2, 3, 3, ws, water, rng)
```

- **角点、边线与混合集合**：`WangCorner` 匹配四个角点，`WangEdge` 匹配四条边，`WangMixed` 同时匹配全部八个槽位。共享边或角发生变化的邻格会自动更新，并支持多跳过渡（例如在没有草地直连水域的图块集中向草地绘制水域时，自动生成一圈泥土岸线过渡）。
- **确定性按概率选型**：当多个瓦片并列最佳匹配时，`SetTerrain` 与 `SetTerrainRect` 会通过 `*random.Stream`（或任意 `TerrainRand`）按瓦片概率加权抽取（相同种子始终选出完全一致的变体）；传入 `rng == nil` 时确定性地选择本地 `TileID` 最小的瓦片。
- **代码定义的位掩码拼接**：`AutotileSet`、`ApplyAutotile`、`SetAutotile`、`ApplyAutotileRect` 与 `ReconcileChunkAutotile`（及地形封装 `ApplyTerrainRect`、`ReconcileChunkTerrain`）用于 4 位（16 瓦片）、8 位角点门控（47 瓦片）与 4 位四角（16 瓦片，`AutotileCorner`）单地形自动拼接，并支持分块流式加载/卸载时的 O(chunkSize) 跨分块接缝对缝。`AutotileSet.Edge = AutotileEdgeExtend` 把有界图层边界外的单元格视为该地形。在交错和六边形地图上，位掩码使用与 Tiled 地形画笔相同的邻格，由 `Tilemap.AutotileNeighbors` 列出；这类地图的掩码用 `Tilemap.AutotileMask` 计算。`ApplyCornerAutotile`（具名地形用 `ApplyTerrainCorners`）按一个说明哪些角点属于该地形的函数绘制四角地形，与 Tiled 的角点 Wang 画笔一致，因此单个角点或只有一个角点宽的线能保持原形；`TerrainCorner` 从已绘制的瓦片读回角点。`ApplyAutotile` 则从持有地形的单元格推导角点。

## YAML 图块集

YAML 图块集（`*.tileset.yaml`，`TilesetDoc`）只说明一次每个瓦片是什么，使用它的地图只负责放置瓦片。场景文件可在分层网格或单层内联瓦片地图中放置它的瓦片（[编辑器与场景格式](editor.md#瓦片地图tilemaps)）。它的瓦片要么从网格图片中切出（`image`、`columns`、`tileCount`，以及可选的 `spacing` 和 `margin`），要么取自精灵图集的帧（`atlas`，以及按局部 ID 顺序排列的 `frames`）。瓦片的局部 ID 是它在网格中从左上角起逐行计数的序号，或在 `frames` 中的序号，从 0 开始。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v1.json
version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
terrains:
  - name: rock
    mode: cardinal
tiles:
  - id: 0
    solid: true
    terrain: rock
  - id: 1
    solid: true
    properties:
      friction: 0.5
    terrain: rock
    neighbors: [east]
  - id: 2
    shapes:
      - kind: polygon
        points: [[0, 16], [16, 0], [16, 16]]
  - id: 4
    animation:
      - tile: 4
        duration: 200ms
      - tile: 5
        duration: 200ms
```

`tiles` 按 ID 升序列出除图片外还带有其他信息的瓦片：

| 字段 | 含义 |
| --- | --- |
| `name` | 可选的可读瓦片名称，用于检查器与编辑器显示 |
| `solid`、`oneWay`、`flags` | `TileSolid`、`TileOneWay` 以及游戏自定义的其他 `TileFlags` 位，用 `SetFlags` 设置到该瓦片上；`*Tilemap` 实现了 `physics.TileGrid` 与 `physics.TileGridOrigin`，因此标记为 `solid` 的瓦片可直接通过 `physics.MoveAndSlide` 参与碰撞 |
| `weight` | 可选的非负变体权重，加载到 `Tileset.TileProbabilities` |
| `properties` | 自定义属性，每个值为布尔、整数、数字或字符串，即 `TileProperties` 返回的内容；图块集本身也有 `properties` |
| `data`（`version: 2`） | 按顶层 `customData` 中声明的名称索引的类型化自定义数据（`int`、`float`、`bool`、`string`，可选 `enum` 与 `default`）；加载时严格校验并返回带字段路径的 `*loaderr.Error` |
| `ySortOriginY`（`version: 2`） | 可选的垂直 Y 轴排序原点偏移（单位：点，相对于单元格底边），用于启用 Y-sort 时的深度排序 |
| `alternatives`（`version: 2`） | 按 `alt`（>= 1）升序排列的备选瓦片变体，每项可配置 `flipH`、`flipV`、`flipD`、`tint`（`#rrggbb` 或 `#rrggbbaa`）、`z`、`ySortOriginY`、`textureOriginX`/`textureOriginY`、`weight`（非负，省略默认 `1`，`0` 从加权抽取中排除）、自定义 `data` 覆盖与碰撞 `shapes` 覆盖 |
| `shapes` | 瓦片坐标中的碰撞形状：`rect` 和 `ellipse` 由 `x`、`y`、`width`、`height` 给出，`polygon`（至少 3 个点）和 `polyline`（至少 2 个点）由 `points` 给出，均可带 `name`、`type` 和 `properties`；它们与 Tiled 碰撞编辑器画出的形状一样载入 `Tileset.Shapes`，供 [tileshape](tileshape.md) 使用 |
| `physics`（`version: 2`） | 按顶层 `physicsLayers` 中声明的名称索引的逐物理层碰撞映射：每项包含 `shapes`、可选 `oneWay`、用于传送带或旋转瓦片的恒定表面速度（`velocityX`、`velocityY`、`angularVelocity`），以及可覆盖物理层默认值的可选 `material` 路径 |
| `navigation`（`version: 2`） | 按顶层 `navigationLayers` 中声明的名称索引的逐导航层可行走 `polygon`（瓦片坐标下至少 3 个点），或 `polygons`，即多个彼此分开的多边形（例如带栏杆的桥上的两条走道），及可选 `area`、`flags` 覆盖，供 [`navbake.FromTilemapLayers`](navbake.md#从-tilemap-烘焙) 消费 |
| `animation` | 由 `tile` 和正的 `duration`（如 `150ms`）组成的帧，`Update` 循环播放 |
| `animationSpeed`（`version: 2`） | 可选的非负动画播放速度倍率（省略默认 `1.0`，`0` 初始暂停） |
| `animationMode`（`version: 2`） | 可选的动画相位模式：`default`（所有单元格同步播放）或 `random_start`（按 `(col, row)` 确定性错开起始相位） |
| `terrain`, `neighbors` | 瓦片所属的 `terrains` 中的地形集，以及同一地形的单元格与它相邻的方向（`north`、`east`、`south`、`west`，`blob` 地形还可以有 `northeast`、`southeast`、`southwest`、`northwest`）；角方向只有在它两侧的边方向都列出时才能列出（`northeast` 需要 `north` 和 `east`），因为只有两侧的边都匹配时角才会匹配。`corner` 地形只列出位于地形内部的角 |

版本 2 图块集（`version: 2`，Schema 为 `https://nsgo.games/schemas/tileset.v2.json`）在顶层新增了 `physicsLayers`（`name`、`layer`、`mask`、默认 `material`）、`navigationLayers`（`name`、`flags`）、类型化自定义数据层 `customData`（`name`、`type`、可选 `enum` 与 `default`）以及场景瓦片 `scenes`（`id`、`scene`、可选 `displayFrame`、`align`、`offsetX`/`offsetY`、`overrides`），并在逐瓦片定义中新增 `data`、`ySortOriginY` 与 `alternatives`。既有版本 1 图块集保持完全兼容并拒绝版本 2 字段。仅声明 `scenes` 的版本 2 图块集可以省略 `image` 与 `atlas`。

- **类型化自定义数据**：`m.CustomDataLayers()`、`m.CustomDataLayer(name)`、`m.TileData(gid, name)`（以及类型化查询 `TileDataInt`、`TileDataFloat`、`TileDataBool`、`TileDataString`）、`m.TileCellData(cell, name)` 与 `m.TileDataAt(layerIndex, col, row, name)` 依次解析备选瓦片覆盖、基础瓦片 `data` 与层声明的 `default`。无类型的 `properties` 仍保留用于自由扩展字段。
- **备选瓦片**：通过 `m.SetTileAlt(layerIndex, col, row, gid, alt)` 或 `m.SetTileCell`（或在场景瓦片层行文本中使用 `12a1` / `12hva1`）放置备选瓦片，或通过 `ts.PickWeightedAlt(localID, rng)` 与 `ts.PickWeightedTile(localID, rng)` 按权重确定性抽取变体（遵循基础瓦片 `TileProbability` 与备选瓦片 `Probability`，排除权重 `0`，兼容 `*random.Stream` / `TerrainRand`）。绘制时按 D4 群合成备选翻转与单元格翻转，将备选 `tint` 与图层着色及场景 `modulate` 相乘，按 `textureOriginX`/`textureOriginY` 偏移绘制位置，按 `z` 排序（在 `sceneformat` 中通过 `m.HasAltZ()` / `m.DistinctZs()` / `m.DrawZ` 与同层对象交错），并在 Y-sort 时生效 `ySortOriginY`（`m.TileCellSortOriginY`、`m.TileCellShapes`）。
- **场景瓦片**：`m.SceneTile(gid)` 与 `m.HasSceneTiles()` 用于查询已声明的场景瓦片（含可选对齐 `align`：`topLeft`/`center`/`bottomCenter`、`offsetX`/`offsetY` 及逐对象 `overrides`）；`m.OnTileChange(fn)` 在 `SetTile`、`SetTileAlt`、`SetTileCell`、`SetPattern`、`FillRect`、`PutChunk` 或 `RemoveChunk` 改动单元格时通知监听者。经由 `sceneformat.Build` 或 `BuildWithPersistence` 构建时，场景瓦片会以 `<layer>/<col>_<row>` 作为 ID 实例化为瓦片层的子对象，应用对齐、偏移、覆盖及 `TileAlternative` 的着色/Z/翻转/偏移，使其组件、2D 光照与连接生效；运行时 `Tilemap.SetTile`/`SetTileAlt` 会动态更新对应实例，配置 `BuiltScene.Persistence`（及 `BuiltScene.CaptureSceneTileState`）即可在 `RemoveChunk`/`PutChunk` 分块流式卸载与重载间保留 `save.ObjectState`。
- **物理层与导航层**：调用 `m.AddTilesetDoc(doc, firstGID, assets)` 构建图块集时，可通过 `TilesetAssets.LayerMask` 将命名物理层/掩码解析为 `physics.LayerMask` 位掩码，通过 `TilesetAssets.PhysicsMaterial` 将材质路径解析为 `TileMaterial` 的摩擦与弹性值。运行时，`m.PhysicsLayers()`、`m.PhysicsLayer(name)`、`m.TilePhysics(gid, layer)`、`m.NavigationLayers()`、`m.NavigationLayer(name)` 与 `m.TileNavigation(gid, layer)` 会返回已按 GID 翻转位变换后的形状、多边形与表面速度。

地形的 `mode` 为 `cardinal` 时匹配四条边上的邻居（16 个瓦片，`Autotile4`），为 `blob` 时在角两侧的边都匹配时也匹配该角（47 个瓦片，`Autotile8`），为 `corner`（`version: 2`）时与 Tiled 的角 Wang 集和 Godot 的 match-corners 模式一样匹配单元格的四个角（16 个瓦片，`AutotileCorner`）；共享某个角的另外三个单元格也属于该地形时，这个角位于地形内部。`edge: extend`（`version: 2`）把地图边界外的单元格视为同一地形，使延伸到边界的地形在边界上仍使用内部瓦片；默认值 `empty` 则在边界上使用边缘瓦片。可选字段 `default` 指定当邻居掩码未映射任何瓦片时使用的局部瓦片 ID；省略时，不列任何邻居（掩码 `0`）的那个瓦片为默认瓦片。同一地形的两个瓦片不能列出相同的邻居。

`ParseTileset` 拒绝未知字段以及违反上述任何规则的文件，返回指向出错行的 `*loaderr.Error`；`EncodeTileset` 写出规范形式，因此加载再保存图块集不会改变任何字节；`LoadTilesetFS` 从 `fs.FS` 读取图块集。`m.AddTilesetDoc(doc, firstGID, assets)` 把它构建成 `m` 中 GID 从 `firstGID` 开始的 `Tileset`，通过 `TilesetAssets.Image`（为 nil 时为 `core.ImageSource{URI: path}`）解析图片或通过 `TilesetAssets.Atlas` 解析图集，并把瓦片的标志设置到地图上：

```go
doc, err := tilemap.LoadTilesetFS(os.DirFS(projectDir), "tilesets/cave.tileset.yaml")
if err != nil {
	return err
}
m := tilemap.New(40, 23, 16, 16)
if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
	return err
}
// 用 rock 地形自动铺设一个图层，或绘制单个地形格并更新邻居。
m.ApplyTerrain(0, "rock")
m.SetTerrainTile(0, 4, 3, "rock", true)
```

每个地形成为 `Tileset.Terrains` 中的一个 `Terrain`（也可通过 `doc.Terrain(name, firstGID)` 直接从 `TilesetDoc` 构建），它的 `Autotile` 把邻居掩码映射到 GID，供 `ApplyAutotile` 和 `SetAutotile` 使用，`Contains` 判断一个瓦片是否属于它。`ApplyTerrain` 和 `SetTerrainTile` 按名称查找地形并直接执行 `ApplyAutotile` / `SetAutotile`。`ValidTerrainMask`、`ToggleTerrainMask`、`TerrainMaskNeighbors` 和 `TerrainNeighborsMask` 在保持 4 位和 8 位角门控规则的前提下转换和编辑邻居掩码。`TilesetFrame(doc, atlas, id)` 给出瓦片在图片中的位置，编辑器的调色板就用它显示瓦片。

## 瓦片图样

`TilePattern` 是可复用的稀疏多格瓦片印章（`Width`、`Height`、`Cells`），在稠密与稀疏分块图层上均完整保留原始 GID、D4 翻转位与 `Alt` 编号：

- **捕获与盖印**：`m.CopyRect(layerIndex, col, row, w, h)` 按指定 `w × h` 边框复制矩形区域，`m.CopyPattern(layerIndex, cells)` 复制任意 `[col, row]` 坐标集合并归一化到 `(0, 0)`，`m.SetPattern(layerIndex, originCol, originRow, pat)` 仅写入 `pat` 中包含的单元格（保留稀疏空隙不变），同时触发 `OnTileChange`、递增 `TileRevision` 并失效受影响的静态缓存。
- **D4 变换**：`pat.FlipH()`、`pat.FlipV()`、`pat.RotateCW()` 与 `pat.RotateCCW()` 返回新的变换后图样，同时按 D4 群合成单元格坐标 `(X, Y)` 与逐瓦片 `FlipMask` 翻转位（`FlipHorizontal`、`FlipVertical`、`FlipDiagonal`）。
- **确定性 YAML**：`EncodePatternYAML` 与 `DecodePatternYAML` 以带版本号（`PatternFormatVersion = 1`）并经 Schema 校验的 `*.pattern.yaml` 文档（`TilePatternDoc`，Schema 为 `https://nsgo.games/schemas/tilepattern.v1.json`）读写图样，按规范行主序 `(y, x)` 排列单元格。

```go
pat := m.CopyRect(0, 2, 1, 3, 2)
m.SetPattern(0, 8, 4, pat.RotateCW().FlipH())
```

## 动画瓦片

Tiled 与 YAML 瓦片动画会加载到 `Tileset.Animations`（以 0 起始的本地瓦片 ID 为键）。在每个 `gameloop.Loop.Update` 步长调用 `m.Update(dt)` 即可推进全部动画瓦片：

```go
m.Update(dt)
```

也可以直接挂载或控制 `TileAnimation`：

- `SpeedScale` 缩放 `dt`（为兼容零值结构体，`0` 按 `1.0×` 播放），`Paused` 暂停推进而不重置位置，`RandomStart` 按单元格 `(col, row)` 坐标在 `[0, Duration())` 内确定性错开相位，在正交、分块、投影与 Y-sort 绘制路径中均为零稳态分配。
- `Duration()` 返回单周期总时长，`Seek(t)` 可跳转到任意回绕位置（暂停时同样生效），`TileIDAt(offset)` 返回当前位置偏移 `offset` 处的本地瓦片 ID。
- 在 `version: 2` YAML 图块集中，可与 `animation` 一并配置可选字段 `animationSpeed`（`0` 初始暂停）和 `animationMode`（`default` 或 `random_start`）。

## 瓦片与精灵的 Y 轴排序

在任意 `TileLayer` 上开启逐层 Y 轴排序（设置 `layer.YSort = true`、调用 `m.SetLayerYSort(index, true)`，或在 Tiled 图层自定义属性中设置布尔属性 `y_sort`、`ysort`、`ySort`、`y-sort`），即可让树木、墙体、石柱等高大瓦片按纵深与场景精灵和自定义绘制项穿插绘制：

```go
m.Layer("trees").YSort = true

// 可选：将树瓦片的排序基线从底边上移到树干底部。
// 等价于在 Tiled 中为该瓦片设置浮点/整数自定义属性 "sort_origin_y" = -8。
m.SetTileSortOriginY(treeGID, -8)

world := sc.AddLayer(scene.NewLayer("world", scene.SpaceWorld, 0))
world.DepthSort = scene.SortY
world.AddTilemap(m)
world.AddBatch(actorsBatch)
```

- **默认排序基线**：每个可见瓦片默认按其世界坐标底边（`offY + tileOriginY + TileHeight`）参与排序，统一支持正交、等距（isometric）、交错（staggered）和六边形地图，并与脚底锚点的角色精灵（`OriginY = height`）自然对齐。
- **逐瓦片排序原点**：在 Tiled 中为瓦片添加自定义属性 `sort_origin_y`（常量 `tilemap.PropSortOriginY`，同时兼容别名 `y_sort_origin` 与 `ysort_origin`），或在代码中调用 `m.SetTileSortOriginY(gid, offsetY)`，即可垂直偏移该瓦片的排序线（负值向上移至树干或等距菱形中心，正值向下移）。可通过 `m.TileSortOriginY(gid)` 读取。
- **图层顺序与裁剪**：在 `scene.SortY` 图层中，首个 Y 排序图层之前的普通图层绘制在精灵后方（仍享受 `CacheStaticLayer` 静态缓存），Y 排序图层中的可见瓦片逐个与精灵、自定义 `Drawable` 穿插排序，位于其后的普通图层（如屋顶、高空树冠）则绘制在前方。完整支持相机视锥裁剪（含高大瓦片与图集帧）、动画瓦片、翻转位及图层不透明度。
- **自定义绘制循环**：如需脱离 `scene` 自行穿插绘制，可使用 `m.AppendYSortTiles(dst[:0], layer, cam)`、`tilemap.SortYSortTiles(tiles)` 与 `tilemap.YSortDrawer`（或 `YSortTile.Draw(d)`），复用缓冲切片在预热后实现 `tilemap` 侧每帧零堆分配。

## 瓦片标志、区域查询与射线检测

为全局瓦片 ID 或单个地图格子设置碰撞与玩法 `TileFlags`（`TileSolid`、`TileOneWay` 或自定义位标志）：

```go
m.SetFlags(1, tilemap.TileSolid)
m.SetFlags(2, tilemap.TileOneWay)

// 覆盖单个格子（例如运行时被破坏的墙体）
m.SetCellFlags(10, 6, 0)
// 之后恢复该格子的瓦片 ID 默认标志
m.ClearCellFlags(10, 6)
```

网格查询方法：

- `FlagsAt(col, row)` 返回该格在所有图层上合并后的 `TileFlags`（若存在单格覆盖则返回覆盖值）。
- `TilesInRect(r, mask)` 按行主序返回所有与 `r` 重叠且满足 `mask`（`mask == 0` 表示任意非空瓦片）的 `[]TileHit`，遵循 `Orientation` 与 `Origin`（正交地图采用半开矩形，等距与交错地图采用菱形，六边形地图采用六边形）。
- `Raycast(from, to, mask)` 沿线段 `from -> to` 返回命中的第一个 `RaycastHit`（包含 `Col`、`Row`、`TileID`、`Flags`、`Point`、`Normal` 以及 `[0, 1]` 范围内的比例 `T`），遵循 `Orientation` 与 `Origin`。

```go
if hit, ok := m.Raycast(enemyEye, playerPos, tilemap.TileSolid); ok {
	// 视线被 hit.Point 处、法线为 hit.Normal 的瓦片阻挡
	_ = hit
}
```

## 等距、交错等距与六边形地图

设置 `Orientation`（`OrientationOrthogonal`、`OrientationIsometric`、`OrientationStaggered` 或 `OrientationHexagonal`）以及 `StaggerAxis`（`StaggerY` / `StaggerX`）、`StaggerIndex`（`StaggerOdd` / `StaggerEven`）与 `HexSideLength`，即可投影并绘制菱形等距、交错等距以及尖顶/平顶六边形地图：

- `TileOrigin(col, row)` 与 `TileToWorld(col, row)` 返回格子在世界空间中的包围盒原点与中心点，`WorldToTile(p)` 将格内任意世界坐标还原回 `(col, row)`，`TilesInRect`、`Raycast`、`ChunkStream` 与 `world3d/tilemapstream.Streamer` 也统一遵循当前投影与 `Origin`。
- `HexNeighbors(col, row)` 与 `HexDistance(c1, r1, c2, r2)` 针对两种交错轴与奇偶偏移计算精确的 6 邻格与立方距离；`OffsetToAxial(col, row)` 与 `AxialToOffset(q, r)` 在瓦片索引所用的偏移坐标与轴向坐标（如 [placement](placement.md) 的六边形格子）之间转换格子。
- 需要在这类投影地图上做寻路或战术移动范围查询时，可将 `pathfind.TopologyFromTilemap(m)` 传入 [`game/pathfind`](pathfind.md#六边形与交错等距拓扑)（`AStar.Topology`、`AStar.MovementRange`、`ReachableCells`），或用 `pathfind.NewHexGrid(m)` 直接包装六边形地图供 [`pathfind.GraphSearch`](pathfind.md#通用图搜索六边形适配器与航点图) 使用（含范围内每格的最短路径重建）。
- 需要在等距、交错等距与六边形地图上做视线计算与对齐瓦片轮廓的战争迷雾绘制时，可用 `fog.NewFromTilemap(m, tilemap.TileSolid)` 构建 [`game/fog`](fog.md)。

## 稀疏分块图层与流式加载

对于无边界的 2D 沙盒或开放世界地图（支持负坐标与任意大坐标），可在 `NewInfinite(tileWidth, tileHeight, tilesets...)` 中使用 `NewChunkedTileLayer(name, chunkSize)` 创建稀疏分块 `TileLayer`。分块尺寸为 `[MinChunkSize, MaxChunkSize]` 内的 2 的幂（默认 `DefaultChunkSize = 16`），通过无分支位运算（`TileToChunk`）统一映射正负坐标：

```go
m := tilemap.NewInfinite(16, 16, ts)
m.Layers = []tilemap.TileLayer{
	tilemap.NewChunkedTileLayer("world", tilemap.DefaultChunkSize),
}
m.SetFlags(1, tilemap.TileSolid)

// 任意正负坐标均沿用完全一致的读写、查询与绘制 API：
m.SetTile(0, -17, -16, 1)
gid := m.TileAt(0, -17, -16)
hits := m.TilesInRect(rect, tilemap.TileSolid)
rayHit, ok := m.Raycast(from, to, tilemap.TileSolid)
```

- **无限 Tiled 地图**：`LoadTiled` 会将无限 `.tmj` 图层（`"infinite": true` 或包含 `"chunks"`）直接加载为稀疏分块 `TileLayer`，保留原始负分块坐标，不再平铺为巨型稠密数组。
- **逐分块静态缓存与脏标记**：通过 `SetTile` 或 `FillRect` 修改瓦片时，仅将受影响的分块标记为 `Dirty` 和 `Modified`，不会使其他分块缓存失效。使用 `m.CacheStaticChunk(layerIndex, coord, images)` 烘焙单个静态分块，或使用 `m.CacheDirtyChunks(layerIndex, images)` 仅重烘脏分块；通过 `ChunkCache`、`InvalidateChunkCache`、`ClearChunkCache`、`layer.DirtyChunks()` 与 `layer.ModifiedChunks()` 检查或失效单个分块。
- **确定性纯文本分块持久化**：`Chunk.ToDoc()` / `ChunkFromDoc` 以及 `EncodeChunkYAML` / `DecodeChunkYAML`（或 `EncodeChunkJSON` / `DecodeChunkJSON`）以带版本号（`ChunkFormatVersion = 1`）的游程编码 YAML 或 JSON 读写分块，完整保留含翻转位在内的 32 位 GID 以及稀疏逐分块备选瓦片 ID（`Chunk.Alts` / 可选 `ChunkDoc.Alts`），且加载与保存按字节完全一致。内置存储提供 `NewMemoryChunkStore()` 与 `NewDirChunkStore(dir, format)`（写出 `chunk_<x>_<y>.yaml` 或 `.json`，即 `ChunkFileName(coord, format)` 返回的文件名）。
- **有界流式加载**：
  - 使用 `tilemap.NewChunkStream(tilemap.ChunkStreamConfig{...})` 进行同步 2D 流式加载，支持 `Generator` 生成回调、`LoadRadius`/`UnloadRadius` 滞回卸载（之后可用 `SetRadius` 修改）、`MaxLoadsPerUpdate` 每帧预算，以及通过 `ChunkStore` 自动保存和恢复已修改分块。
  - YAML 场景无需 Go 代码即可为每个瓦片图层流式载入一个文件夹的分块文件：给分层瓦片地图加上 `chunks` 块（[流式网格](editor.md#瓦片地图tilemaps)）。
  - 如需基于 `world3d.ChunkStreamer` 的多线程后台分块加载，可使用 `game/pkg/world3d/tilemapstream` 中的 `tilemapstream.New(tilemapstream.Config{...})`，获得后台工作协程、过时任务取消、每帧集成预算及修改分块的 YAML/JSON 持久化能力，同时保持 `pkg/world3d` 不依赖 `tilemap` 与 NSGo。

```go
store := tilemap.NewDirChunkStore(saveDir, tilemap.ChunkFormatYAML)
stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
	Map:          m,
	LayerIndex:   0,
	LoadRadius:   2,
	UnloadRadius: 3,
	Format:       tilemap.ChunkFormatYAML,
	Store:        store,
	Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
		// 按 coord 生成程序化地形...
		return nil
	},
})
defer stream.Close()

// 在更新循环中推进流式加载：
stream.Update(playerPos)
```

## 多关卡世界（LDtk 与 Tiled `.world`）

使用 `Tilemap.Origin`、LDtk 世界布局、Tiled `.world` 文件以及基于区域的 `WorldStream`，可以将多张瓦片地图直接安放在同一个世界坐标系中：

- **世界原点（`Tilemap.Origin`）**：每个 `Tilemap` 都带有 `Origin core.Point`（零值 `(0, 0)` 保持零开销向后兼容）。`Draw`、`DrawLayer`、`DrawImageLayer`、`CacheStaticLayer`、`AppendYSortTiles`、`WorldBounds`、`TileOrigin`、`TileToWorld`、`WorldToTile`、`TilesInRect` 与 `Raycast` 均统一遵循 `Origin`；`fog.NewFromTilemap`（`fog.Fog.Origin`）与 `physics.TileGridOrigin` 亦然：`*Tilemap` 与 `*WorldStream` 均通过 `TileFlags.PhysicsFlags()` 直接实现 `physics.TileGrid`（`TileSize`、`GridSize`、`TileFlagsAt`）和 `physics.TileGridOrigin`（`GridOrigin`）。
- **LDtk 多关卡世界、外部关卡文件、背景、视差、实体 IID 与 IntGrid 标志映射**：`LoadLDtk` 与 `LoadLDtkAll` 在 `Free` 和 `GridVania` 布局下按关卡的 `(worldX, worldY)` 填充 `Origin`（`LinearHorizontal` 和 `LinearVertical` 布局下的关卡保持 `(0, 0)`）；同时从 `bgColor`/`__bgColor`/`defaultLevelBgColor` 解析 `Tilemap.BackgroundColor`，从 `bgRelPath` 与 `__bgPos` 生成位于底层的 `ImageLayer`（支持 `ImageLayer.SourceX`/`SourceY`/`SourceWidth`/`SourceHeight` 源图裁剪矩形、缩放与偏移），将 `defs.layers` 的 `parallaxFactorX`/`parallaxFactorY` 映射为图层 `ParallaxX`/`ParallaxY`（`1 - factor`，通过 `Tilemap.ParallaxOrigin` 以关卡中心为视差基准；`parallaxScaling` 保留在图层 `Properties` 中，不参与绘制），在 `TileLayer.TileAlphas`（`TileLayer.TileAlphaAt`）中保留逐瓦片透明度（`a`），将实体 `iid` 写入 `Object.IID`，将 `EntityRef` / `Array<EntityRef>` 字段解码为强类型值（`Properties.EntityRef` / `Properties.EntityRefs`，并可通过 `Tilemap.ObjectByIID`、`LevelWorld.LevelByIID` 与 `WorldStream.ObjectByIID` 解析跨实体与跨关卡引用），从 `__neighbours` 解析邻接列表 `Neighbours`（`[]LevelNeighbour`，包含 `Identifier`、`IID`、`UID` 以及方向 `n`/`s`/`e`/`w`/`ne`/`nw`/`se`/`sw`/`o`/`<`/`>`），并在映射 IntGrid 数值时识别 LDtk 的 `intGridValuesGroups`。使用 `LoadLDtkWith`、`LoadLDtkAllWith`、`LoadLDtkWorldWith` 配合 `LDtkOptions`（包括用于 `externalLevels: true` 项目读取 `.ldtkl` 外部关卡文件的 `LoadExternalLevel`，由 `sceneformat.Build` 通过 `FileResolver` 自动接入；以及来自 [`game.yaml`](project.md) 中 `physics.ldtkIntGrid` 的 `IntGridFlags`/`IntGridValueFlags` / `project.File.LDtkOptions`），可按需加载独立关卡文件并把 IntGrid 标识符、分组名称或数值映射为指定 `TileFlags`（包括将装饰性格子显式映射为 `0`）。每个 IntGrid 图层还会以 `IntGridLayer` 形式保存在 `Tilemap.IntGrids` 中，使用该图层自己的网格尺寸与偏移，包含逐格的 `Values`，以及给出每个数值的标识符、分组与颜色的 `Defs`（包括不产生任何标志的数值）；可通过 `Tilemap.IntGrid(name)`、`Tilemap.IntGridAt(layer, col, row)` 与 `IntGridLayer.Value(identifier)` 读取。`Tilemap.LayerStack()` 按关卡中的叠放顺序自下而上列出全部瓦片、图片、对象与 IntGrid 图层；带自动图层瓦片的 IntGrid 图层紧挨在由这些瓦片生成的瓦片图层之前。`LoadLDtkWorld(data, worldIdentifier, resolveImage)` 返回按需延迟加载的 `*LevelWorld`，同时支持单世界与多世界 `.ldtk` 项目以及 `Free`、`GridVania`、`LinearHorizontal` 和 `LinearVertical` 四种布局，线性布局的关卡从 `(0, 0)` 起连续排布。每个 LDtk 网格图层（`Tiles`、`AutoLayer`、`IntGrid`）都必须具有正的有效宽高，且单层单元格数上限为 `16,777,216`（16 Mi 格，约 64 MiB GID，与 Tiled 单层上限一致）；`IntGrid` 图层的 `intGridCsv` 长度不得超过 `__cWid * __cHei`；单次 `LoadLDtk` 或 `LoadLDtkAll` 调用的稠密格总分配上限（含堆叠瓦片生成的附加图层与 IntGrid 数值网格）为 `67,108,864` 格（64 Mi 格，约 256 MiB）；非法尺寸会返回指向出错字段的 `*loaderr.Error`。各图层可以使用不同的 `__gridSize`：地图格子尺寸取绘制瓦片的图层中最细的网格，定义中带自动图层图块集的 `IntGrid` 图层也算在内（没有这类图层的关卡取最细的 `IntGrid` 网格），地图宽高按关卡像素尺寸计算；较粗的瓦片图层把每块瓦片放在其覆盖区域左下角的地图格子里；每个 `IntGrid` 格子按图层的 `__pxTotalOffsetX`/`__pxTotalOffsetY` 平移后（不比地图网格细的图层会把偏移取整到最近的地图格子），为它覆盖到的每个地图格子设置标志，因此半尺寸的碰撞图层会合并进瓦片格子；网格尺寸既不是地图网格整数倍、也不能整除地图网格的网格图层，会返回指向其 `__gridSize` 的 `*loaderr.Error`。`LoadLDtk` 或 `LoadLDtkWith` 在含有关卡的项目中找不到指定的关卡标识符时，返回的 `*loaderr.Error` 可用 `errors.Is` 匹配 `tilemap.ErrLevelNotFound`。
- **LDtk 单元格堆叠瓦片与实体枢轴**：当 LDtk 的 `Tiles`、`AutoLayer` 或 `IntGrid` 自动图层在同一单元格放置多个瓦片时，加载器会按 LDtk 的绘制顺序额外生成名为 `<layer>#2`、`<layer>#3`、… 的 `TileLayer`（继承 `<layer>` 的偏移、不透明度与可见性），确保底层瓦片不被后续叠加瓦片覆盖。LDtk 实体会读取 `__pivot`（缺失时回退到 `defs.entities` 的 `pivotX`/`pivotY`，均缺失时默认为 `(0, 0)`），把以枢轴为基准的 `px` 换算为左上角坐标 `Object.X`/`Object.Y`（`px - pivot*size`），使实体矩形及 `PhysicsShape`/`PhysicsBodies` 与视觉边界一致，同时将归一化锚点保留在 `Object.PivotX` 与 `Object.PivotY` 中（通过 `(o.X + o.PivotX*o.Width, o.Y + o.PivotY*o.Height)` 可还原原始 `px`）。
- **Tiled `.world` 文件**：`ParseTiledWorld(data)` 解析 Tiled `.world` JSON 文件，同时支持显式 `maps` 列表（`fileName`、`x`、`y` 与可选 `width`/`height`）和正则 `patterns`（`regexp`、`multiplierX`、`multiplierY`、`offsetX`、`offsetY`、`mapWidth`、`mapHeight`），并在 JSON 或正则非法时返回带行号、字段与修复建议的 `*loaderr.Error`。`TiledWorld.Resolve(fileNames)` 以确定性顺序展开正则匹配并跳过显式已列出的地图；`LoadTiledWorld(data, loader)` 构建按需加载的 `*LevelWorld`，在省略 `width`/`height` 时自动读取 `.tmj` JSON 或 `.tmx` XML 地图头以确定边界，并将每张加载出的地图的 `Origin` 设为 `.world` 中的世界坐标。
- **按区域流式加载关卡（`WorldStream`）**：只加载与相机或查询矩形（外扩 `LoadMargin`）重叠的关卡，并卸载超出 `UnloadMargin` 滞回范围的关卡，按确定性世界顺序触发 `OnEnter`/`OnLeave` 并返回 `[]WorldStreamEvent`。`WorldStream` 还提供无缝多关卡绘制 `Draw`、`UpdateAnimations`、`LevelAt`、`FlagsAtWorld`、`TilesInRect`、`Raycast`，并直接实现 `physics.TileGrid` + `physics.TileGridOrigin`（`TileSize`、`GridSize`、`GridOrigin`、`TileFlagsAt`、`GridFlagsAt`），使 `physics.Body` 或 `physics.CharacterBody` 可以无卡顿地跨关卡接缝行走。

```go
world, err := tilemap.LoadLDtkWorld(ldtkBytes, "", func(relPath string) core.ImageSource {
	return core.Src("asset:" + relPath)
})
if err != nil {
	return err
}

stream := tilemap.NewWorldStream(tilemap.WorldStreamConfig{
	World:        world,
	LoadMargin:   64,
	UnloadMargin: 128,
	OnEnter: func(lvl *tilemap.WorldLevel, m *tilemap.Tilemap) {
		// 为 lvl.ID 生成实体或初始化战争迷雾...
	},
	OnLeave: func(lvl *tilemap.WorldLevel, m *tilemap.Tilemap) {
		// 清理属于 lvl.ID 的实体...
	},
})
defer stream.Close()

// 在更新循环中：
stream.UpdateCamera(cam)
stream.UpdateAnimations(dt)

// 在绘制循环中（cam.Apply(d) 之后）：
stream.Draw(d, cam)
```

## 碰撞形状、往返编码与变更跟踪

在 Tiled 碰撞编辑器（`.tmj`、`.tsj`、`.tmx` 或 `.tsx`）中为每个瓦片编写的碰撞对象组会原样保留在 `Tileset.TileCollisions`（`map[uint32]*ObjectLayer`，以本地瓦片 ID 为键，可通过 `m.TileCollisionGroup(gid)` 查询）中，其中的矩形、多边形、椭圆和折线同时会读入 `Tileset.Shapes` 作为位于瓦片自身坐标系中的 `TileShape`：椭圆近似为 `EllipseShapeSegments` 个点，对象的旋转会被应用。`m.TileShapes(gid)` 返回放置后的瓦片按其 GID 翻转位翻转、旋转后的形状，与 `DrawLayer` 绘制该瓦片的变换相同；`m.TileBox(gid)` 返回形状所在瓦片的尺寸。`EncodeTiled(m)` 写出确定性的 Tiled JSON（`.tmj`）文档，经 `LoadTiled` 往返加载与保存后完整保留图块集、Wang 地形集（含 `Class` 与概率）、图层（含 `ObjectLayer.DrawOrder`）、地图 `BackgroundColor`、`RenderOrder`、`ParallaxOrigin`、属性、动画与逐瓦片碰撞对象组。

`*Tilemap` 直接满足 `physics.TileGrid` 与 `physics.TileGridOrigin`（`TileSize`、`GridSize`、`GridOrigin`、`TileFlagsAt`），因此无需适配器即可直接传给 `physics.MoveAndSlide(body, m, dt)`、`physics.World{Tiles: m}` 和 `physics.RigidWorld{Tiles: m}`。

`m.TileRevision()` 与 `m.TileChangesSince(rev, fn)` 除了瓦片修改，也跟踪碰撞标志的修改：`SetCellFlags` 与 `ClearCellFlags` 会记录它们修改的格子，而 `SetFlags` 可能改变显示该瓦片的所有格子，因此会要求调用方完整重建。没有改变任何内容的调用不会记录。`m.Flags(gid)` 返回设置在瓦片 ID 上的标志，`m.CellFlags(col, row)` 返回单格覆盖（如果有）。

[tileshape](tileshape.md) 基于这两者：它的 `View` 同样是 `physics.TileGrid`，从瓦片形状推导斜坡，并把实心格子与非整格瓦片形状合并为 `Boxes`、`StaticShapes`、`Outline` 和光照遮挡体，在每次变化后只重建附近的部分。

普通正交、投影和分块图层可以调用 `Tilemap.SetAtlasBatching(true)`，将同一图集纹理中兼容的图块收集为 `DrawAtlas` 批次。默认行为保留原有操作顺序。带色调和翻转的图块会在不兼容批次处刷新；动画图块则使用当前帧的源矩形参与批处理。

## 虚拟相机（`camera.Director`）

当 2D 游戏需要在 `CameraRig`、Boss 房固定机位、`tween.BezierPath` 轨道机位与多目标群组取景之间平滑切换时，可通过 `game/camera` 的 `NewDirector2D` 驱动 `*tilemap.Camera`：

- **2D 虚拟相机类型**：自由组合 `camera.NewRig2D`（包装 `*tilemap.CameraRig`）、`camera.NewFixed2D`、`camera.NewDolly2D`（沿 `*tween.BezierPath` 匀速行进或跟随目标）、`camera.NewGroup2D`（按权重、边距与 `[MinZoom, MaxZoom]` 框选多个目标）以及 `camera.NewFunc2D`。
- **边界与减弱动态效脉冲**：设置 `Director.Bounds2D`（或单机位 `Bounds2D`）将未震动前的 2D 位姿钳位在关卡 `Bounds` 内，并通过 `dir.Impulse(&camera.ImpulseSource{Profile: camera.DefaultImpulseProfile2D()}, strength)` 触发混合后可叠加震动（自动遵守 `a11y.Assist` 与 `core.Scope` 的减弱动态效设置）。
- **单机位房间约束**：为机位设置 `Confiner2D`，在混合之前把整个视野限制在矩形（`Bounds`）或凸多边形（`NewPolygonConfiner2D`）内，房间门口的过渡会从一个房间的取景直接移到下一个房间的取景。
- **场景集成**：在 `.scene.yaml` 中编写 `"vcam"` 与 `"vcam_trigger"` 组件并通过 `BuiltScene.BuildVCamDirector` 构建，即可在玩家进入触发区域时自动切换相机优先级；`vcam` 的 `confiner` 指定一个对象，由它的 `polygon2d`、`collider2d` 或 `trigger2d` 方框，或缩放后的方块限制该机位的视野。

```go
cam2d := &tilemap.Camera{Width: 640, Height: 360, Zoom: 1}
dir2d := camera.NewDirector2D(cam2d)
dir2d.DefaultBlend = camera.BlendDef{Duration: 350 * time.Millisecond, Style: camera.BlendEaseInOut}

rig2d := &tilemap.CameraRig{Camera: &tilemap.Camera{Width: 640, Height: 360, Zoom: 1.6}}
vFollow := camera.NewRig2D("follow", rig2d)
vFollow.Rig2DPosFn = func() core.Point { return core.Point{X: 160, Y: 220} }

vGroup2d := camera.NewGroup2D("arena",
	camera.GroupTarget2D{Pos: core.Point{X: 160, Y: 220}, Weight: 1, Radius: 24},
	camera.GroupTarget2D{Pos: core.Point{X: 620, Y: 180}, Weight: 1, Radius: 24},
)
dir2d.Add(vFollow, 10)
dir2d.Add(vGroup2d, 5)
dir2d.Snap()

dir2d.SetPriority(vGroup2d, 20)
dir2d.Step(16 * time.Millisecond)
```

![Director 混合前由 Rig2D 单目标跟随的 2D 画面](../../screenshots/virtual-cameras/platformer2d-before.png)

![Director 混合到 Group2D 同时框选主角与目标的 2D 画面](../../screenshots/virtual-cameras/platformer2d-after.png)
