---
title: vehicle3d
description: 带悬挂和轮胎的车辆，以及检查点、圈速和幽灵回放。
group: 3D 与实时渲染
order: 104
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
```

基于 [`physics3d`](physics3d.md) 世界的射线与扫掠形状车辆：车轮碰撞（射线、球体或圆柱）、带防倾杆的弹簧阻尼悬挂、逐表面摩擦、滑移曲线轮胎、阿克曼与随速转向、空气下压力和车辆控制器，以及竞速用的检查点、圈速与幽灵回放。

## 模型

一辆 `Vehicle` 由一个动态 `physics3d.Body`（车身，其 `Pos` 即质心）和一组车轮组成。车轮没有自己的刚体：每个固定步长里，`Vehicle.Step` 从每个车轮的挂点沿车身向下的轴投射一条射线（或按 `WheelCast` 扫掠车轮球体或随转向旋转的圆柱），因此每个车轮只花一次查询，扫掠模式还能平顺爬过低矮路肩并跨过窄缝。

对每个着地的车轮，一步会：

1. **悬挂**：把查询压缩量换算成弹簧阻尼力 `Stiffness * 压缩量 - Damping * 伸长速度`，在已配置的 `AntiRollBars` 左右轮间传递抗侧倾载荷，只推不拉并受 `MaxForce` 限制，在挂点处把车身向上推。
2. **轮胎**：设置了 `SurfaceResolver` 时，用它返回的摩擦缩放、滚动阻力和材质编号调整轮胎摩擦，计算纵向与横向冲量，并限制在摩擦圆或滑移曲线摩擦椭圆（`TireCurve`）内。每个车轮都会报告 `Sliding`、`SlipRatio`、`SlipAngle`、`SkidIntensity` 以及命中的地面碰撞体（`Ground`、`GroundTriMesh`、`GroundHeightfield`、`GroundVoxel` 与 `MaterialIndex`）。
3. **反作用**：把相反的冲量施加到车轮下方的动态刚体上，所以车能推动箱子，或压动驶过的平台。

每个车轮的轮胎冲量都从同一个车身状态算出，算完后再统一施加，因此结果与车轮顺序无关，左右对称的车会直线行驶。随后空气阻力（`Drag * 速度²`）和可选空气下压力（沿车身向下轴的 `Downforce * 前向速度²`）作用在车身上，再由 `World.Step` 积分。

车辆在局部空间朝向 `-Z`，`+X` 向右，`+Y` 向上，与[从 Blender 导入 3D 模型](3d-models-blender.md)的约定一致。

## 驾驶车辆

```go
world := physics3d.NewWorld()
world.AddBody(physics3d.NewStaticBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 200, Y: 1, Z: 200}}),
	physics3d.Vec3{Y: -1},
))
car, err := vehicle3d.New(world, vehicle3d.ReferenceConfig(), physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
if err != nil { ... }

controls := vehicle3d.DefaultControls()
loop := &gameloop.Loop{Update: func(dt time.Duration) {
	actions.Step()
	car.SetInput(controls.Read(actions))
	car.Step(world, dt)
	world.Step(dt)
}}
```

每个固定步长调用一次 `Vehicle.Step`，放在 `World.Step` 之前。`Input` 包含 `Throttle`（`[-1, 1]`，负值倒车）、`Brake`（`[0, 1]`）、`Steer`（`[-1, 1]`，正值向右转）和 `Handbrake`；`SetInput` 会把每个轴限制在范围内并把 NaN 当作 0，输入在再次设置前一直有效。转向按 `SteerRate` 逐步逼近请求的角度，引擎力在 `MaxSpeed` 时衰减到零。

`Controls` 指定车辆读取的轴和动作（默认为 `"throttle"`、`"brake"`、`"steer"` 和 `"handbrake"`），所以同一份代码既能用实时的 `*input.Actions` 驾驶，也能在录制时读 `replay.Recorder`、回放时读 `replay.Player`。

读取车辆状态：

- `Speed()` 是沿 `Forward()` 的带符号速度，倒车时为负；`Up()` 是车身的向上轴，可用于检测翻车。
- `Grounded()` 统计着地的车轮数，每个 `Wheels[i]` 报告 `Contact`、`ContactPoint`、`ContactNormal`、`Ground`、`GroundTriMesh`、`GroundHeightfield`、`GroundVoxel`、`MaterialIndex`、`SuspensionLength`、`SuspensionForce`、`SteerAngle`、`SpinSpeed`、`SpinAngle`、`Sliding`、`SlipRatio`、`SlipAngle`、`SkidIntensity` 和 `DriveImpulse`。
- 在 `Vehicle` 上设置 `SurfaceResolver`，即可根据 `SurfaceHit`（刚体、静态碰撞体、接触点、法线与碰撞体摩擦）返回逐接触点的 `SurfaceProperties`（`FrictionScale`、`RollingResistance`、`MaterialIndex`）；未设置时，地面碰撞体摩擦不影响轮胎抓地力。把它设为 `DefaultSurfaceProperties`（或在自定义解析函数中调用它），即可按以 physics3d 默认值归一化的碰撞体摩擦（`0.5 -> 1.0`）缩放抓地力。
- `WheelTransform(i)` 返回第 `i` 个车轮在世界空间中的中心和朝向（含转向与滚动），用于绘制车轮网格，网格的轮轴是其局部 X 轴。
- `Reset(pos, rot)` 把车瞬移到新位置、停下并清空车轮、传动系统、辅助系统与控制器状态，例如在检查点重生。
- `Config()` 返回车辆调校的副本。调校在车辆的整个生命周期内固定不变，每个 `Wheels[i].Config` 也只是供读取的副本；要换一套调校驾驶，请新建一个 `Vehicle`。
- 配置可选子系统后，`Gear()`、`EngineRPM()`、`Clutch()`、`Shifting()`、`SetGear(g)`、`ShiftUp()` 与 `ShiftDown()` 用于读写变速箱状态；`Assists()` 报告 ABS/TCS/ESC 介入状态；`TrackSpeeds()` 返回左右耦合履带的角速度；`LeanAngle()` 与 `TargetLeanAngle()` 报告摩托车倾角。

`RayMask` 选择车轮射线检测的层；触发器刚体和车身自身总会被跳过，所以检查点不会把车托起来。静止的车会像其他刚体一样休眠，`SetInput` 给出油门、刹车、转向或手刹时再唤醒。持续踩住油门会让车保持唤醒，例如顶着墙时；持续踩刹车或拉手刹则允许它休眠。

## 车辆文件

车辆调校是一个 `Config`，以带版本号的 YAML 编写。`ParseConfig` 解码并校验，拒绝未知字段和多余的文档；`EncodeConfig` 写出确定性的 2 空格缩进 YAML，`ParseConfig` 读回后不变。长度单位为米，质量为千克，力为牛顿，角度为度；位置在车身空间中，相对于质心。

```yaml
version: 1
name: reference
mass: 1200
chassisHalfExtents: [0.9, 0.3, 2]
chassisOffset: [0, 0.2, 0]
engineForce: 6000
reverseForce: 3000
maxSpeed: 40
maxReverseSpeed: 8
brakeForce: 12000
handbrakeGrip: 0.4
maxSteerAngle: 30
steerRate: 120
drag: 0.4
rollingResistance: 0.015
rollInfluence: 0.1
angularDamping: 0.5
wheels:
  - name: front-left
    anchor: [-0.8, -0.1, -1.3]
    radius: 0.35
    restLength: 0.3
    stiffness: 30000
    damping: 4000
    maxForce: 20000
    friction: 1.2
    steer: true
    brake: true
  # 后面依次是 front-right、rear-left 和 rear-right；后轮不设 steer，而设 drive 和 handbrake。
```

| 字段 | 含义 |
| --- | --- |
| `mass`、`chassisHalfExtents` | 车身质量和碰撞盒半尺寸，均 `> 0` |
| `chassisOffset` | 碰撞盒相对质心的偏移；Y 为正时质心在盒内更低，车更稳 |
| `engineForce`、`reverseForce` | 全油门、静止时的总驱动力，平均分给各驱动轮 |
| `maxSpeed`、`maxReverseSpeed` | 驱动力衰减到零时的速度（m/s） |
| `brakeForce` | 全刹车时的总制动力，平均分给各制动轮 |
| `handbrakeGrip` | 拉手刹时手刹轮的横向抓地力，`[0, 1]`，越低越容易侧滑 |
| `maxSteerAngle`、`steerRate` | 最大转向角（`[0, 80]` 度）和转向轮的转动速度（度每秒） |
| `ackermann`、`highSpeedSteerFactor`、`steerCurve` | 可选阿克曼转向混合系数（`[0, 1]`，内侧轮转角大于外侧轮）、随速线性衰减因子（`(0, 1]`），或按速度严格递增的 `[speed, scale]` 曲线（优先级高于 `highSpeedSteerFactor`） |
| `drag`、`downforce`、`rollingResistance` | 空气阻力系数（`Drag * 速度²`）、可选空气下压力系数（`Downforce * 前向速度²`），以及占每个车轮载荷比例的滚动阻力 |
| `rollInfluence` | 横向轮胎力使车身侧倾的程度，`[0, 1]`：0 作用在质心高度，1 作用在接地点 |
| `angularDamping` | 车身的 `physics3d.Body.AngularDamping` |
| `wheelCast` | 可选车轮扫掠几何：`"ray"`（默认）、`"sphere"` 或 `"cylinder"` |
| `wheels` | 1 到 32 个车轮，名称唯一，顺序固定 |
| `anchor`、`radius`、`width`、`restLength` | 悬挂顶部位置、车轮半径、用于 `"cylinder"` 模式的胎宽（`0` 默认为 `0.6 * radius`，非零值须 `>= 0.001`）和无载荷时的悬挂长度 |
| `stiffness`、`damping`、`maxForce` | 弹簧刚度（N/m）、阻尼（N·s/m）和可选的力上限（0 表示不设上限） |
| `friction` | 轮胎摩擦系数：决定轮胎抓地力上限，设置了 `SurfaceResolver` 时按其逐接触点缩放 |
| `steer`、`drive`、`brake`、`handbrake` | 车轮接收哪些输入 |
| `antiRollBars` | 可选车桥防倾杆（`leftWheel`、`rightWheel`、`stiffness`），按左右压缩差传递抗侧倾载荷，不增硬左右对称颠簸；与 `motorcycle` 互斥 |
| `tireCurve` | 可选纵/横向滑移曲线轮胎模型（`longitudinalPeakSlip`、`longitudinalPeakGrip`、`longitudinalSlideSlip`、`longitudinalSlideGrip`、`lateralPeakSlipAngle`、`lateralPeakGrip`、`lateralSlideSlipAngle`、`lateralSlideGrip`），在峰值滑移与动滑动平台间平滑过渡抓地力；与 `track` 互斥 |
| `differentials` | 可选车桥/中央差速器（`leftWheel`、`rightWheel`、`torqueSplit`、`limitedSlipRatio`、`locked`）：`<= 1` 为开放式差速器，`> 1` 为对应扭矩分配比的限滑差速器（LSD），`locked` 为锁止差速器 |
| `transmission` | 可选多挡变速箱（`mode`：`"auto"`/`"manual"`、`gearRatios`、`reverseRatio`、`finalDrive`、`minRPM`、`maxRPM`、`shiftUpRPM`、`shiftDownRPM`、`shiftUpSpeed`、`shiftDownSpeed`、`shiftTime`、`shiftCooldown`、`torqueCurve`、`peakTorque`、`efficiency`） |
| `assists` | 可选电子驾驶辅助（`abs`、`tcs`、`esc`），基于车轮滑移和车身偏航角速度介入 |
| `track` | 可选履带（坦克）控制器（`leftWheels`、`rightWheels`、`turnTorqueScale`、`pivotSpeedThreshold`、`trackInertia`、`lateralGripScale`），支持耦合履带速度与原地差速转向；与 `motorcycle`、`differentials`、`assists` 和 `tireCurve` 互斥 |
| `motorcycle` | 可选两轮摩托车控制器（`maxLeanAngle`、`leanSpring`、`leanDamping`、`leanSmoothing`、`counterSteerSpeed`、`counterSteerGain`、`minSteerFactor`），要求恰好配置 2 个车轮，提供 PD 侧倾稳定与逆向转向；与 `track` 和 `antiRollBars` 互斥 |

`ReferenceConfig()` 返回参考车：一辆 1200 kg 的后驱两厢车，加速约 0.5 g，刹车约 1 g，极速 40 m/s。对应文件是 `vehicle3d/testdata/reference_car.yaml`。

## 比赛与圈数

一场比赛是一组有序的检查点触发器。`AddCheckpoint` 向世界添加一个轴对齐的静态触发器刚体，`AddCheckpointAt` 可指定朝向以使门框准确横跨斜向直道，`NewRace` 按指定圈数跟踪各车手依次通过它们：

```go
gate := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 7, Y: 2, Z: 0.5}})
angled := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, math.Pi/4)
race, err := vehicle3d.NewRace(3,
	vehicle3d.AddCheckpoint(world, gate, start),
	vehicle3d.AddCheckpointAt(world, gate, sector1, angled),
	vehicle3d.AddCheckpoint(world, gate, sector2),
)
world.OnTrigger = race.Observe
racer := race.AddRacer(car.Body, "player")
race.OnLap = func(ev vehicle3d.LapEvent) { ... }

// 每个固定步长：
race.Tick()
car.Step(world, dt)
world.Step(dt)
```

检查点 0 是起点/终点线，并且每个检查点都必须是不同的触发器刚体：赛道若两次经过同一位置（例如 8 字形赛道的交叉点），每次经过都需要一个触发器。车手的第一圈从加入时的那一步开始；必须依次进入检查点 1、2……再进入检查点 0 才算完成一圈，进入其他检查点会被忽略，所以抄近路不算数。时间以固定步数计：每步在 `World.Step` 之前调用一次 `Tick`，乘以步长即得实际时间。

每个 `Racer` 报告 `Laps`、`Next`、`LastLap`、`BestLap`、`Finished` 和 `FinishStep`；每完成一圈，`OnLap` 都会收到一个 `LapEvent`，其中注明这圈是否为该车手的最快圈、是否为最后一圈。`Standings()` 给出名次：已完赛的按完赛步数排，其余按完成圈数和通过的检查点数排，并列时按加入顺序。`Observe` 会忽略不是进入检查点的事件，所以可以接在其他触发器处理函数之后。

## 赛道文件

赛道的检查点门框、可选默认圈数和可选 AI 竞速线可以保存为带版本号的 YAML `Track`（`version: 1`，JSON Schema 为 `https://nsgo.games/schemas/vehicle3d-track.v1.json`）。`ParseTrack` 解码并校验文档，拒绝未知字段、多余文档、显式 `laps: 0` 以及退化或显式零四元数；`EncodeTrack` 和 `(*Track).Encode` 写出带 `TrackSchemaComment` 首行的确定性 2 空格缩进 YAML，`ParseTrack` 读回后不变。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/vehicle3d-track.v1.json
version: 1
name: stadium
laps: 2
checkpoints:
  - name: start-finish
    center: [0, 1, 10]
    halfExtents: [7, 2, 0.5]
  - name: far-hairpin
    center: [15, 1, -35]
    halfExtents: [7, 2, 0.5]
    rotation: [0, 0.70710677, 0, 0.70710677]
racingLine:
  - position: [0, 0, 20]
    targetSpeed: 22
  - position: [15, 0, -35]
    targetSpeed: 13
```

| 字段 | 含义 |
| --- | --- |
| `name` | 可选赛道名称 |
| `laps` | 可选默认圈数（显式写出时须 `>= 1`；省略时 `NewRaceFromTrack` 默认为 `1`） |
| `checkpoints` | 2 到 256 个有序盒状触发门框；索引 0 为起点/终点线 |
| `checkpoints[].name` | 可选门框名称 |
| `checkpoints[].center`、`halfExtents` | 门框中心 `[x, y, z]` 与正的盒体半尺寸 `[hx, hy, hz]`（单位：米） |
| `checkpoints[].rotation` | 可选朝向四元数 `[x, y, z, w]`（省略时默认为单位四元数 `[0, 0, 0, 1]`） |
| `racingLine` | 可选有序 AI 路点（最多 16384 个），每项含世界坐标 `position` `[x, y, z]`（米）及可选目标速度 `targetSpeed`（m/s，`>= 0`） |

`NewRaceFromTrack` 先校验 `Track`，再通过 `(*Track).AddToWorld`（底层调用 `AddCheckpointAt`）向世界生成带旋转的盒状触发器，并返回按 `track.Laps`（省略时为 `1`）配置的 `Race`：

```go
track, err := vehicle3d.ParseTrack(data)
if err != nil { ... }
race, err := vehicle3d.NewRaceFromTrack(world, track)
if err != nil { ... }
world.OnTrigger = race.Observe
```

如需覆盖圈数或直接获取触发器刚体，可调用 `cps := track.AddToWorld(world)`，再把 `cps...` 传给 `NewRace`。

## 幽灵

`Ghost` 是一圈的录像：每隔 `Interval` 步采样一次车身姿态，回放时作为半透明的对手。它只是姿态数据，所以回放不需要物理模拟。

```go
rec := &vehicle3d.GhostRecorder{Interval: 2}
// 加入车手时，记录第一圈的第一帧：
rec.Record(car.Body.Pos, car.Body.Rot)
race.OnLap = func(ev vehicle3d.LapEvent) {
	rec.Finish(car.Body.Pos, car.Body.Rot) // 终点线，即使落在两次采样之间
	if ev.Best {
		best = rec.Ghost(60, ev.Steps)
	}
	rec.Reset()
}
// 每次 World.Step 之后：
rec.Record(car.Body.Pos, car.Body.Rot)

// 绘制幽灵，配合 gameloop.Loop 的绘制插值系数：
pos, rot := best.Pose(float64(step) + alpha)
```

第 `i` 帧位于第 `i * Interval` 步，但设置了 `LapSteps` 时最后一帧位于第 `LapSteps` 步，所以即使一圈的步数不是 `Interval` 的倍数，`Finish` 也能让幽灵恰好结束在终点线上。`Pose` 在帧之间对位置做线性插值、对朝向做球面插值，超出录像范围的步数会钳制到第一帧或最后一帧。

和本仓库的其他文件一样，幽灵是文本：`EncodeGhost` 写出带版本号的 YAML，每帧的位置和旋转各占一行流式写法，`ParseGhost` 读回后不变，并拒绝未知字段、超过 `MaxGhostFrames` 帧（216000，即 60 Hz 下一小时的帧数），以及不落在最后一帧之前最后一个 `interval` 内的 `lapSteps`。

```yaml
version: 1
rate: 60
interval: 2
lapSteps: 812
frames:
  - p: [0, 0.62, 14]
    r: [0, 0, 0, 1]
  - p: [0, 0.62, 13.98]
    r: [0, 0, 0, 1]
  # ……还有 405 帧，最后一帧位于第 812 步
```

若要精确重现一次驾驶（例如用于缺陷报告），应改为录制车辆的输入：`replay.NewRecorder(actions, seed, rate, controls.Actions(), controls.Axes())`，再通过 `replay.Player` 回放到 `Controls.Read`。

## 确定性

`Vehicle.Step` 不使用 map、系统时钟或随机数，并按 `Config` 顺序遍历车轮，`physics3d` 也按固定顺序步进，因此在同一平台上，相同的 `Config`、起始姿态和每步 `Input` 在同一个世界里会得到逐位相同的姿态、圈速和幽灵。本包的验收测试让参考车在测试赛道（两条 40 m 直道由 15 m 半径的发夹弯相连，并有一条减速带）上跑两圈，并检查两次运行的终态逐位相同；另一个测试用 `replay` 录制这次驾驶，让录像经过文件格式往返，再回放到新的世界中，得到相同的终态。

## 限制

- 车身只作为一个盒子参与碰撞；可通过 `chassisHalfExtents`、`chassisOffset`、`rollInfluence`、`antiRollBars` 和 `angularDamping` 调整操控。
- 不配置 `tireCurve` 时轮胎使用平直摩擦圆，配置 `tireCurve` 后启用峰值到滑移衰减曲线；不配置 `transmission` 时引擎为随速度衰减的力，配置 `transmission` 后启用多挡扭矩曲线。
- 与 `physics3d` 的射线和形状扫掠一样，车轮查询会逐个检测世界中的刚体；大型静态场景应放进三角网格、高度场或体素碰撞体。
