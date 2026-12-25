---
title: anim3d
description: 播放、混合和重定向骨骼动画，支持 IK、根运动和状态图。
group: 3D 与实时渲染
order: 102
---

`game/anim3d` 提供运行在 `gameloop.Loop` 固定步长上的 3D 骨骼动画系统：glTF 2.0 节点与蒙皮动画播放（`Player`、`ClipFromGLTF`）、带平滑交叉淡化的姿态状态机、支持脚步相位同步的 1D/2D 混合空间、骨骼遮罩分层与叠加片段、定时与区间动画事件、双人配对动画（`PairPlayer`）、双骨骼/FABRIK 反向动力学（IK），以及根骨骼运动（root motion）的提取与扭曲。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/anim3d"
```

所有骨骼变换均遵循 [math3d](math3d.md) 的右手 Y 轴向上约定。

## 播放 glTF 动画

从已加载的 `*gltf.Document` 创建 `Player`，在 `gameloop.Loop.Update` 固定步长中推进平移、旋转、缩放与变形目标（morph target）权重轨道，且不会修改共享的文档对象；多个 `Player` 实例可各自以不同片段或时间独立播放同一份 `*gltf.Document`：

```go
player, err := anim3d.NewPlayer(doc)
if err != nil {
	return err
}
if err := player.PlayByName("Walk"); err != nil {
	return err
}

// 在 gameloop.Loop.Update 中：
player.Step(dt)
player.ApplyToScene(scene)            // 可选：按名称同步到 scene3d.Scene 节点
joints, err := player.SkinMatrices(0) // 计算蒙皮渲染用的关节矩阵
_ = joints
```

`Player` 直接按 glTF 轨道求值 `STEP`、`LINEAR`（四元数最短路径球面线性插值）与 `CUBICSPLINE`（带归一化旋转的 Hermite 样条）三种插值模式，并保留未被动画驱动的矩阵节点（例如 COLLADA 导出的 `Z_UP` 根节点）。支持 `Play`、`PlayByName`、`Crossfade`、`CrossfadeByName`、`Pause`、`Stop`、`Seek`、`SetLoop`、`SetLoopMode`、`LoopMode`、`SetSpeed`（支持负值倒放；当 `Loop` 为 `false` 且速度为负时，`Play` 与 `Crossfade` 从片段的 `Duration` 起倒放至 `0`，播放中在被钳制的端点处翻转速度正负号时会跳到另一端）、`Time`、`Duration`、`Playing`、`LocalTransforms`、`WorldTransforms`、`MorphWeights`、`PointerPose`、`RestPointerPose`、`PointerValue`、`SkinMatrices`、`SkinMatricesForNode`、`ApplyToScene` 与 `ApplyToNodes`，并通过 `Update` 和 `Pose` 实现 `PoseSampler`。

`KHR_animation_pointer` 轨道（`gltf.Animation.Pointers`）会与 TRS 和变形目标轨道一并求值，且不修改共享的 `*gltf.Document`：`Player.PointerPose()` 返回当前求值出的 `[]gltf.PointerSample`（交叉淡化时缺失轨道平滑过渡到文档静息值，`Stop` 时恢复静息值），`Player.PointerValue(pointer)` 读取单个 JSON Pointer，`ClipFromGLTF` 会在 `Clip.Pointers` 中保留指针轨道（指向节点 `translation`、`rotation`、`scale` 与 `weights` 的指针同时驱动 `Pose.Joints` 与 `Pose.Morphs`，与 `Player` 一致；指向节点 `KHR_node_visibility` `visible` 的指针是布尔值，在关键帧之间阶跃采样，静息值为节点加载时的可见性），使 `StateMachine`、`BlendSpace1D`/`2D`、`LayerStack` 和 `ModifierStack` 全程传递 `Pose.Pointers`（`Pose.PointerSamples()`）。通过 `(*scenemodel.Model).ApplyPointers` 或 `(*scenemodel.Built).ApplyPointers` 即可将采样结果应用到实时材质、UV 变换、光源、相机与节点。

`SkinMatrices(skinIndex)` 按 glTF 2.0 规范以蒙皮网格节点的世界变换逆矩阵归一化关节矩阵（`inverse(worldMatrix[meshNode]) * worldMatrix[joint] * inverseBindMatrix[i]`），因此即使骨架位于带旋转的根节点之下，绑定姿态下的关节矩阵也严格为单位矩阵。

如需将 glTF 动画接入 `StateMachine`、`BlendSpace1D`、`BlendSpace2D`、`LayerStack` 或根骨骼运动提取，可使用 `ClipFromGLTF` 或 `ClipsFromGLTF` 转换为 `*Clip`。被动画驱动的节点上未设轨道的 TRS 分量会保留其绑定姿态值以维持骨骼偏移，未被驱动的节点不加入 `Tracks` 以配合骨骼遮罩分层，glTF `extras`（`events` 或 `nsgo_events`）中的定时事件也会自动挂载——非对象 `extras` 与无关字段会被忽略，而格式错误的事件条目会返回标明动画索引的 `*loaderr.Error`。

当动画图的首层为覆盖层时，未设关键帧的关节沿用模型绑定姿势，纯表情状态也能保持骨骼偏移。

绑定 glTF 模型的动画图使用 Player 采样器处理关节的 STEP 和 CUBICSPLINE 通道。独立调用 `ClipFromGLTF` 仍提取可编辑关键帧，位移和缩放采用线性插值，旋转采用球面插值。

`Pose.Morphs[node].Weights` 按 glTF 目标顺序提供形态权重。片段采样保留权重的 STEP、LINEAR 和 CUBICSPLINE 插值。状态过渡中，缺少通道的一侧使用节点或网格默认权重。叠加层缺少通道时保留底层表情。遮罩使用网格节点索引。将新的动画图姿势应用到模型时，对不再出现在稀疏映射中的节点恢复默认值。

## 片段、状态机与混合空间

创建 `StateMachine`，每个状态可绑定单个 `*Clip`、`*BlendSpace1D`（如按速度混合待机 -> 行走 -> 奔跑）、`*BlendSpace2D`（多方向平移）或任意自定义 `PoseSampler`：

```go
// 移动类片段需要循环，所以设置 Loop；混合空间中 Loop 为 false 的片段只播放一遍并停在最后一帧。
idleClip.Loop, walkClip.Loop, runClip.Loop = true, true, true

loco := anim3d.NewBlendSpace1D(
	anim3d.BlendSample1D{Param: 0.0, Clip: idleClip},
	anim3d.BlendSample1D{Param: 2.0, Clip: walkClip, FootPhaseOffset: 0.0},
	anim3d.BlendSample1D{Param: 6.0, Clip: runClip, FootPhaseOffset: 0.0},
)
loco.ParamName = "speed"

sm := anim3d.NewStateMachine("locomotion")
sm.AddState(anim3d.State{Name: "locomotion", Blend1D: loco, ParamName: "speed"})
sm.AddState(anim3d.State{Name: "jump", Clip: jumpClip})
sm.AddTransition(anim3d.Transition{
	From:          "locomotion",
	To:            "jump",
	BlendDuration: 120 * time.Millisecond,
	When:          func() bool { return sm.Param("airborne") > 0.5 },
})

// 在 gameloop.Loop.Update 中：
sm.SetParam("speed", moveSpeed)
pose := sm.Update(dt)
_ = pose
```

`BlendSpace1D` 与 `BlendSpace2D` 会按加权周期速度推进共享归一化相位（`[0, 1)`），并结合每个样本的 `FootPhaseOffset` 对齐步态，在混合不同长度的动画片段时消除滑步。

片段 `Loop: true` 的样本随共享相位循环；`Loop: false` 的片段自混合空间上次 `Reset` 起只播放一遍，随后停在最后一帧，其事件也只触发一次。参数相同（或二维坐标相同）的多个样本平分该位置的权重，不会有样本被遮蔽。

`StateMachine.Update(0)` 视为暂停：返回当前姿态，既不推进时间也不触发条件过渡。`Speed` 为负的状态倒放，并按倒放顺序触发经过的事件：进入非循环片段状态（`Loop: false`）且 `Speed` 为负时，会从 `Duration` 开始倒放至 `0`（循环片段仍从 `0` 开始向后回绕）；在被钳制的端点处以相反正负号的 `Speed` 替换当前非循环片段状态时，会跳到另一端继续播放。交叉淡化的两个状态共用同一个混合空间或采样器时，每步只推进一次。

## 骨骼遮罩层与叠加片段

使用 `LayerStack` 和 `BoneMask` 将基础移动动画与上半身瞄准或叠加后坐力/呼吸动画合成：

```go
upperMask := anim3d.NewBoneMask(jointCount, 0)
upperMask.SetBranch(jointParents, spineJoint, 1.0)

stack := anim3d.NewLayerStack(jointCount)
stack.AddLayer(anim3d.AnimLayer{Name: "base", Mode: anim3d.LayerOverride, Weight: 1, Sampler: sm})
stack.AddLayer(anim3d.AnimLayer{Name: "aim", Mode: anim3d.LayerOverride, Weight: 0.9, Mask: upperMask, Clip: aimClip, Loop: true})
stack.AddLayer(anim3d.AnimLayer{Name: "recoil", Mode: anim3d.LayerAdditive, Weight: 0.6, Mask: upperMask, Clip: recoilClip, ReferencePose: &idleRef})

finalPose := stack.Update(dt)
_ = finalPose
```

层播放 `Clip` 时，只有片段有轨道的关节参与混合：覆盖层不改动其余关节，保持下层的姿态；叠加层对其余关节不叠加任何增量。同样，`BlendPosesMasked` 会保留覆盖姿态中缺少的基础关节，`MakeAdditivePose` 对这些关节给出单位增量。

需要手动混合姿态时，可直接调用 `BlendPoses`、`BlendPosesWeighted`、`BlendPosesMasked`、`MakeAdditivePose` 与 `ApplyAdditivePose`。

### 片段工具与往返循环

- **`LoopMode`（`LoopOnce`、`LoopRepeat`、`LoopPingPong`）**：设置 `Clip.LoopMode` 或调用 `Player.SetLoopMode` 可单次播放、循环或往返播放（`0 -> Duration -> 0`），同时保持与 `Loop bool` 的向后兼容（`Clip.EffectiveLoopMode` 优先取 `LoopMode`，未设置时回退到 `Loop`）。`CollectClipEventsWithMode` 与 `EventDispatcher` 在往返折返处按当前播放方向触发事件，且不会在 `0` 或 `Duration` 重复触发。
- **`Subclip(clip, name, startSec, endSec)`**：将 TRS、变形目标、`KHR_animation_pointer` 轨道（含精确的 Hermite `CUBICSPLINE` 切线细分）以及片段事件裁剪到 `[0, endSec - startSec]`，并在 `startSec` 与 `endSec` 处插入精确插值的边界关键帧。
- **`MakeClipAdditive(clip, refTime, refClip...)`**：相对 `refTime` 处的参考姿态（提供 `refClip[0]` 时取其采样，否则取 `clip` 自身）将片段转换为叠加增量，旋转按 `q_delta = q(t) * q_ref^-1` 计算，经 `ApplyAdditivePose` 或 `LayerAdditive` 叠加后可精确还原原始姿态。

## 动画帧事件

通过 `clip.AddEvent` 在片段上标记定时 `ClipEvent`（`Time`、`Duration`、`Name`、`Payload`、`Data`），或从 glTF `extras`（`LoadEventsFromGLTFExtras`）及带版本号的 JSON 伴随文件（`LoadEventsSidecar` / `MarshalEventsSidecar`）加载：

```go
walkClip.AddEvent(anim3d.ClipEvent{Time: 0.25, Name: "footstep", Payload: "left"})
sm.SetEventWeightThreshold(0.5) // 过滤淡出中低权重状态的事件
sm.OnEvent(func(ev anim3d.FiredEvent) {
	if ev.Event.Name == "footstep" {
		playFootstepSFX(ev.Event.Payload)
	}
})
```

`Duration` 为正的事件是区间通知，例如攻击判定框或运动扭曲窗口，覆盖 `Time` 到 `Time + Duration`（截断到片段末尾）。播放时它以两条边触发：进入区间时 `FiredEvent.Phase` 为 `EventBegin`，离开时为 `EventEnd`；无论跨过循环边界还是一步跨度多大，每一轮各触发一次；倒放时（包括 `LoopPingPong` 每个周期的反向半程）从区间末尾进入。瞬时事件以 `EventInstant` 触发。`CollectClipEventEdges` 返回一步跨过的所有边，`CollectClipEvents` 则只在进入时报告每个事件一次。

`StateMachine` 成对投递区间通知。状态在已开始的区间内停止播放时（瞬时切换、被打断的交叉淡化，或其淡出结束），状态机立即以 `Weight` 0 触发 `EventEnd`；低于 `SetEventWeightThreshold` 时到达的 `EventEnd` 也照常触发。若 `EventBegin` 未被投递（状态从区间中途开始，或进入区间时低于阈值），对应的 `EventEnd` 会被丢弃。

`LoadEventsSidecar` 要求带版本号的 `{"version": 2, "clips": {...}}` 外层结构（`EventsSidecarVersion`；没有 `duration` 的版本 1 文件仍可读取），并对缺失或不支持的版本、负的 `duration`、未知或拼写错误的字段、重复键以及尾随数据返回带行号与字段路径的 `*loaderr.Error`。`LoadEventsFromGLTFExtras` 与 `ClipFromGLTF` 会忽略缺失、`null` 或非对象的 `extras` 以及其中的无关字段；当 `events` 或 `nsgo_events` 存在但格式错误时，会返回标明 `animations[i].extras...` 的 `*loaderr.Error`。

交叉淡化期间，每个状态以本步落在淡化区间内那一段中点处的淡化权重触发事件，因此完成淡化的那一步仍会触发淡出状态的事件。

也可每帧调用 `sm.DrainEvents()` 拉取事件，或用 `EventDispatcher` 驱动独立片段。

## 双人配对动画

握手、拥抱、擒拿、摔投和托举由两段等长片段同时播放，第二个角色站在相对第一个角色的固定偏移处。在配对的每个 glTF 动画的 `extras.nsgo_pair` 中标记，与其事件并列：

```json
{"name": "handshake_a", "extras": {"nsgo_pair": {"role": "a", "partner": "handshake_b", "offset": {"translation": [0, 0, -1.2], "rotation": [0, 1, 0, 0]}}}}
```

`role` 为 `"a"` 或 `"b"`，`partner` 是另一段片段的名称，`offset` 是第 0 帧时 B 的根相对 A 的根的变换：`translation` 默认为零，`rotation` 是加载时归一化的四元数 `[x, y, z, w]`，默认为单位旋转。偏移可写在任一片段上或两段都写；两段都写时须在 1e-4 内一致。`ClipFromGLTF` 将其读入 `Clip.Pair`，`LoadPairsFromGLTFExtras` 读取整个文档；两者都会对未知或重复的键、缺失的 role 或 partner、长度错误的数组以及零长度旋转返回带位置的 `*loaderr.Error`。`Retarget` 保留片段的配对信息，偏移不变。

`Library.Pair`（传入任一片段名）或 `NewClipPair` 会检查两段片段互为 partner、角色相反且长度相同（误差在一毫秒内），再由 `PairPlayer` 播放：

```go
pair, err := clips.Pair("handshake_a")
if err != nil {
	return err
}
pp, err := anim3d.NewPairPlayer(pair)
if err != nil {
	return err
}
if err := pp.BindPlayers(heroPlayer, guardPlayer); err != nil {
	return err
}
pp.EventsB().OnEvent(func(ev anim3d.FiredEvent) { guardReact(ev.Event.Name) })
pp.Start(heroTransform)
guardTransform = pp.WorldB()
```

`Start` 将 B 放在 A 的变换乘以偏移处，并在同一步启动两段片段；`StartFrom(worldA, fromB, steps)` 则在 `steps` 次更新内把 B 平滑移到该处。`Update(dt)` 用同一时钟推进两段片段，因此 `SetSpeed`、`Pause`、`Resume` 和 `Seek` 都保持两者锁定；每段片段的事件在越过它的那一步向各自的分发器（`EventsA`、`EventsB`）各触发一次，同一帧上制作的接触事件会同时触发。区间事件与状态机一样成对触发 `EventBegin` 和 `EventEnd`：在区间内调用 `Start` 或 `Seek` 会以权重 0 结束该区间。绑定的 `Player` 会被暂停并定位到配对的时间；未绑定时读取 `PoseA` 与 `PoseB`。除非调用 `SetLoop(true)`，配对不循环。

## 反向动力学（IK）与根骨骼运动

- **双骨骼 IK**（手臂/腿部）：`newMid, newEnd, rootRot, midRot := anim3d.SolveTwoBoneIK(hip, knee, ankle, footTarget, kneePole)` 精确解析铰链弯曲并朝向极向量 `pole`。若其中一根骨骼长度为零，则仅用另一根骨骼对准目标。
- **FABRIK**（脊柱、尾巴、触手等任意关节链）：`solved := anim3d.SolveFABRIK(jointPositions, target, 10, 0.001)`。
- **CCD**（面向世界坐标点链的循环坐标下降）：`solved := anim3d.SolveCCD(jointPositions, target, 10, 0.001)`。
- **样条 IK**（沿曲线摆放的尾巴、绳索、蛇与线缆）：`fitted := anim3d.SolveSplineIK(jointPositions, curve, distance)` 把根关节放在 `curve` 上弧长为 `distance` 处。`curve` 可以是任何 `anim3d.SplineIKCurve`（`Length`、`PointAtDistance`、`TangentAtDistance`、`Closed`，每个 `math3d.Curve3D` 都具备）。之后每个关节都放在曲线上更靠后的位置，即与前一个关节直线距离等于该段骨骼静止长度的第一个点，与 Blender 的 Spline IK 相同，因此骨骼长度始终不变。在开放曲线的起点之前或终点之后，链条沿该处切线直线延伸；闭合曲线会绕回，若骨骼长于闭合曲线所能容纳的距离，则保持骨骼长度并指向该圈上最远的点。它只返回位置，关节的转动由调用者处理，过场动画的 `splineik` 轨道就是这样做的。曲线为 nil 或长度为零、距离非有限、或关节少于两个时，返回输入的副本。
- **根骨骼运动（Root Motion）**：从动画片段提取每帧位移与偏航旋转增量，从采样姿态中剥离根位移以避免双重移动，再应用到角色世界变换：

```go
opts := anim3d.RootMotionOptions{RootJoint: 0, ExtractYawOnly: true, StripRootXZ: true, StripRootRot: true}
rm := anim3d.ExtractRootMotion(attackClip, prevTime, currTime, opts)
pose = anim3d.StripRootMotion(pose, opts)
characterTransform = anim3d.ApplyRootMotion(characterTransform, rm)
```

翻越、攀上平台、攀爬和突进这类障碍各不相同的动作，可用 `WarpRootMotion` 代替 `ApplyRootMotion`：它在 `MotionWarp` 窗口内弯折根骨骼运动，让角色在窗口结束时正好到达 `Target`，与 Unreal 的 Motion Warping 和 Unity 的 `MatchTarget` 相同。`Components` 选择 `WarpHorizontal`（X 与 Z）、`WarpVertical`（Y）和 `WarpYaw`；每一步按其原始运动占窗口内剩余运动的比例承担剩余的修正量，因此片段的节奏不变；窗口外和未选中的分量完全按原始运动移动。只有正向播放经过窗口时才会扭曲，`LoopPingPong` 周期的反向半程按原始运动移动：

```go
start, end := vaultWindow.Span() // 区间 ClipEvent
warp := anim3d.MotionWarp{Start: start, End: end, Target: ledgeTransform, Components: anim3d.WarpAll}
characterTransform = anim3d.WarpRootMotion(vaultClip, prevTime, currTime, characterTransform, warp, opts)
```

跨过循环片段末尾的一步，无论以回绕后的时间（`currTime < prevTime`）还是单调递增的时间传入，都会在每个循环边界处切开，各段旋转按播放顺序组合，因此一大步让角色转过的角度与边界两侧的几个小步依次应用完全一致，同时俯仰和偏航的片段也是如此。`DeltaPos` 以片段根骨骼的父空间度量，各段直接相加。

`anim3d.BoneMap` 在模型旁保存版本化的映射，把骨骼配置中的角色对应到模型的骨骼：内置的 `humanoid` 或 `quadruped` 配置（`BuiltinBoneProfile`），或由映射自己列出角色及其父角色的自定义配置。它的 `Chains` 从根到梢列出尾巴、翅膀、耳朵等额外的链。`GuessBoneMap` 根据常见名称提出映射，例如 Mixamo 的 `mixamorig:LeftHand`、`mixamorig:LeftUpLeg`，游戏常用的 `pelvis`、`thigh_l`、`forearm_r`，或带侧别后缀的 `hand_l`、`Hand.R`；它不会把角色映射到另一侧的骨骼，优先选择与角色同名的骨骼，并报告无法映射、需要复核的角色；`GuessProfileBoneMap` 对任意配置做同样的事，并收集配置中的链（例如四足配置的 `Tail` 收集 `tail_01`、`tail_02`）。映射通过严格 YAML 往返。

`anim3d.Retarget(clip, srcRig, dstRig, srcMap, dstMap, opts)` 借助同一配置的两份骨骼映射，把在一套骨架上制作的片段放到另一套骨架上播放，于是一个片段包（Mixamo 下载的动画、只含动画的 GLB）可以驱动骨骼名称、顺序、静止姿态和比例都不同的角色。每根已映射的骨骼先把自己的静止朝向转到源骨骼静止时所指的方向，再以与源骨骼相同的模型空间旋转离开静止朝向，因此 T 姿态的片段在 A 姿态骨架上仍是 T 姿态；根运动跟随配置的第一个角色（内置配置中为 Hips，自定义配置中为列出的第一个角色），其位移按两套骨架静止时该角色的高度之比缩放，这不需要脚部骨骼，因此两套骨架都被视为站在 Y = 0 上。两份映射都包含的链无论骨骼数量多少都会传递：目标链的每根骨骼取源链在相同静止长度比例处的旋转，因此三节的尾巴可以驱动五节的尾巴；锁骨这类只有一根骨骼的链沿骨骼指向其最远的子骨骼，即使两套骨架静止时角度不同，它也会抬到源骨骼所在的方向。只传递两份映射都包含的角色和链，两者都不属于的骨骼保持静止变换；映射到骨架中不存在的骨骼时返回同时包装 `ErrRetarget` 与 `ErrSourceBoneMap` 或 `ErrTargetBoneMap` 的错误。根角色是可选的：两份映射未同时包含它时，上半身骨架或带手臂链的道具仍会接收其他角色，`RetargetWithReport` 返回的 `RetargetReport` 会说明跳过了根运动，并列出传递的角色、链和根运动缩放。`RetargetOptions.FrameRate` 以固定帧率重新采样，而不是沿用源关键帧时间；`RetargetOptions.Sampler` 通过 `RetargetSampler`（`RetargetSamplerFunc` 可把函数适配为它）为源骨架摆姿，例如定位到各个时刻的非循环 `Player`，从而让 STEP 与 CUBICSPLINE 片段按精确值重定向，而不是当作线性关键帧。由多个蒙皮网格组装的模型（例如身体与绑定在同一组关节上的服装），可用 `NewRigAllSkins(doc)` 在所有蒙皮的关节上构建一套骨架；两个蒙皮把同一骨骼名给了不同节点时会以 `ErrSkinBoneConflict` 拒绝。

`anim3d.Library` 从任意多个 glTF 文件收集命名片段（`AddGLTF`、`Add`），并按名称解析（`Clip`），供 `StateMachine` 的状态或 `BuildGraphWithLibrary` 使用：动画图中引用的片段名若模型自身没有该动画，就在库中查找。`Library.Retarget` 把整个片段包转换到另一套骨架：

```go
var pack anim3d.Library
if err := pack.AddGLTF(locomotionDoc); err != nil {
	return err
}
clips, err := pack.Retarget(packRig, heroRig, &packMap, &heroMap, anim3d.RetargetOptions{})
if err != nil {
	return err
}
graph, err := anim3d.BuildGraphWithLibrary(ag, heroDoc, clips)
```

### 加载 BVH 动作捕捉文件

`anim3d.LoadBVH(r)` 与 `anim3d.LoadBVHFS(fsys, path)`（以及支持 `BVHOptions{Scale, ClipName}` 的 `LoadBVHWithOptions` / `LoadBVHFSWithOptions`）可直接解析 Biovision Hierarchy（`.bvh`）动作捕捉文件，返回 `*Rig` 与 `*Clip`，无需经由 Blender 中转转换：

```go
bvhRig, bvhClip, err := anim3d.LoadBVHFSWithOptions(fsys, "mocap/walk.bvh", anim3d.BVHOptions{Scale: 0.01})
if err != nil {
	return err
}
bvhMap, _ := anim3d.GuessBoneMap(bvhRig.BoneNames())
heroClip, err := anim3d.Retarget(bvhClip, bvhRig, heroRig, &bvhMap, &heroMap, anim3d.RetargetOptions{})
```

每个 `ROOT` 与 `JOINT` 按深度优先顺序生成带 `OFFSET` 静息变换（按 `Scale` 缩放，默认 `1`）的 `Rig` 骨骼，`End Site` 末端仅做语法校验而不生成空关节或空轨道。当某个 `ROOT` 的 `OFFSET.Y == 0` 且其静息后代（含 `End Site`）延伸到 `Y = 0` 以下时——即 CMU、Mixamo 与 Blender BVH 中 `MOTION` 存储地面空间骨盆高度的通用约定——`LoadBVH` 会将该根骨骼的静息高度落到 `Y = 0` 地面上（`RestTransform(root).Pos.Y = -minY`），同时仍把 `MOTION` 位移通道叠加到文件原始 `OFFSET` 上，使 `Retarget` 计算出准确的站立 `RootScale` 并保持双脚贴地。任意 `CHANNELS` 顺序（`ZXY`、`ZYX`、`XYZ`、`YXZ`、`YZX`、`XZY`、部分通道及 6 通道子骨骼）均严格按声明顺序以局部内旋合成 `math3d.Quat` 关键帧，并在相邻帧之间保持最短弧半球连续性。`LoadBVHFS` 默认使用去掉扩展名的文件名作为 `Clip.Name`，可直接接入 `Library`、`StateMachine` 与 `Retarget`。格式错误、截断或超限输入会返回包装 `ErrBVH` 的 `*loaderr.Error`。

### 弹簧骨骼

使用确定性、每帧零分配的固定步长 Verlet 积分（`anim3d.NewSpringBones`），或直接从 glTF/VRM 模型的 `VRMC_springBone` 1.0 扩展加载（`anim3d.SpringBonesFromGLTF`），在动画与 IK 之后模拟头发、尾巴、耳朵、披风与软性饰品的次级运动：

```go
rig, err := anim3d.NewRig(doc, 0)
if err != nil {
	return err
}
springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
	Root: "Hair1", Tip: "Hair5",
	Stiffness: 0.8, Drag: 0.4, Gravity: math3d.Vec3{Y: -1}, Radius: 0.02,
})
springs.AddCollider(anim3d.SphereCollider{Bone: "Head", Offset: math3d.Vec3{Y: 0.08}, Radius: 0.11})
springs.SetWind(math3d.Vec3{X: 0.5})

// 在动画与 IK 之后执行：
pose = springs.Apply(pose, modelWorld, dtSec)
springs.Reset() // 传送时清除累积速度
```

- **逐关节调参和铰链轴约束**：可设置链级默认参数（`Stiffness`、`Drag`、`Gravity`、`Radius`、`RotationAxis`），也可通过 `SpringChain.Joints` 覆写单个关节（或直接提供有序 `Joints` 列表）。设置 `RotationAxis` 会把关节约束为仅绕该局部轴铰链摆动；设置 `Center` 会改在该中心骨骼空间而非世界空间内积分。
- **碰撞体与碰撞组**：通过 `AddCollider` 或 `AddColliderGroup` 将 `SphereCollider`、`CapsuleCollider` 或 `PlaneCollider` 挂到命名骨骼上。`Group` 为空的碰撞体对所有链生效，命名组仅对在 `ColliderGroups` 中声明该组的链生效。`SphereCollider.Inside` 与 `CapsuleCollider.Inside` 可将关节限制在碰撞体内部（对应 `VRMC_springBone_extended_collider`）。
- **直接读取 `VRMC_springBone`**：`anim3d.SpringBonesFromGLTF(doc)` 无需中间转换即可读取 glTF `VRMC_springBone`（`specVersion: "1.0"`）中的弹簧链、关节、中心节点、碰撞体（含 `VRMC_springBone_extended_collider` 平面与内部体积）与碰撞组；遇到不支持的扩展版本（包括旧版 VRM 0.x）时会返回清晰错误。
- **修改器栈与零每步分配**：`springs.Modifier()` 可将 `*SpringBones` 接入 `ModifierStack`（支持 `SetInfluence` 与 `ModifierStack.Reset`）。所有姿态缓冲、正运动学矩阵、碰撞体与链段状态均在构造期预分配，确保 `Apply` 与 `ModifierStack.ApplyStep` 每步零堆分配。

对于在过场动画中编写的场景对象链，请使用 [“弹簧轨道（3D）”](cutscene.md#弹簧轨道3d) 中记录的 `kind: spring` 轨道。它复用刚度、阻尼、重力、风力与碰撞体概念；glTF 皮肤修改器仍是独立路径。

### VRM 1.0 人形映射、表情与视线追踪

对于携带 `VRMC_vrm`（`specVersion: "1.0"`）的 `.vrm` / glTF 文档，`anim3d` 提供无 GPU 依赖的无头虚拟形象辅助能力：

- **人形重定向（`BoneMapFromVRM`、`VRMHumanBoneNode`）**：直接从 `doc.VRM.Humanoid.HumanBones` 构建 `ProfileHumanoid` 类型的 `BoneMap`（省略 `chest` 时自动用 `upperChest` 回退映射到 `Chest`），使任意 BVH 或 glTF 动画片段都能直接接入 `anim3d.Retarget` 与 `anim3d.Library`。
- **表情求值（`NewVRMExpressionState`）**：维护预设与自定义表情权重（`SetWeight`、`Weight`、`Reset`），按 VRM 1.0 规范执行 `IsBinary` 二值阈值（`>= 0.5 -> 1`）、`overrideBlink` / `overrideLookAt` / `overrideMouth` 的 `block` 与 `blend` 抑制规则，以及累加变形目标权重、材质颜色绑定与纹理变换绑定，输出 `VRMExpressionResult`。
- **视线追踪（`NewVRMLookAtEvaluator`）**：将世界空间目标相对头部骨骼 `OffsetFromHeadBone` 转换到头部局部偏航/俯仰角，经 VRM 1.0 非对称水平内/外侧与垂直上/下范围曲线映射后，按 `type: "bone"` 输出左右眼骨骼增量四元数，或按 `type: "expression"` 输出 `lookLeft`/`lookRight`/`lookUp`/`lookDown` 表情权重，并遵循 `VRMExpressionResult.LookAtOverrideScale` 缩放。

### 修改器栈

从已加载的 `*gltf.Document`（`anim3d.NewRig(doc, skinIndex)`，或用 `anim3d.NewRigAllSkins(doc)` 覆盖所有蒙皮的关节）或显式骨骼层级（`anim3d.NewRigFromBones(bones)`）构建 `Rig`，再通过 `anim3d.NewModifierStack(rig, modifiers...)` 按骨骼名称编排动画后姿态修正：

```go
rig, err := anim3d.NewRig(doc, 0)
if err != nil {
	return err
}
stack := anim3d.NewModifierStack(rig,
	&anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6, Smooth: 8},
	&anim3d.TwoBoneIK{Root: "UpperLeg.L", Mid: "LowerLeg.L", Tip: "Foot.L", PoleBone: "Knee.L"},
	&anim3d.ChainIK{
		Root:   "Spine",
		Tip:    "Hand.R",
		Solver: anim3d.CCD,
		Limits: []anim3d.JointLimit{{Bone: "Forearm.R", MinAngle: 0, MaxAngle: 2.6}},
	},
	&anim3d.FootPlacement{
		Foot: "Foot.R",
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			return groundHit(from, to)
		},
	},
)
stack.SetTarget("Head", targetWorld)
stack.SetInfluence(1, 0.5)
pose = stack.Apply(pose, modelWorld) // 或 stack.ApplyStep(pose, modelWorld, dtSec)
```

- **有序、确定性且每帧零分配**：`ModifierStack` 在构造阶段预分配输出姿态、混合快照、正运动学矩阵和各修改器求解缓冲，因此 `Apply` / `ApplyStep` 运行期零堆分配。返回的 `Pose` 复用栈内部切片，在下一次 `Apply` 调用前有效（需跨帧保留时调用 `pose.Clone()`），且不修改输入姿态。
- **逐修改器权重（`SetInfluence`）**：权重为 `0` 时跳过修改器并原样保留输入姿态，`1` 时完全应用修正，介于两者之间时位移与缩放线性插值、旋转按最短路径 slerp 混合。
- **内置修改器（保持骨骼扭转）**：
  - `LookAt`：将 `Bone` 的局部 `Forward` 轴对准 `SetTarget` 设置的世界目标，在 `MaxYaw` 与 `MaxPitch` 范围内钳制且不引入额外滚转，支持指数平滑（`Smooth`）与传送重置（`Reset`）。
  - `TwoBoneIK`：对 `Root -> Mid -> Tip` 链执行 `SolveTwoBoneIK`（由 `PoleBone` 或 `SetPoleTarget` 控制弯曲平面），并将世界旋转增量转换回保留扭转的局部关节旋转。
  - `ChainIK`：使用 `FABRIK`（默认）或 `CCD` 求解任意祖先到后代链（`Root .. Tip`），并相对静息姿态强制执行 `JointLimit`（`Axis` 为零时限制锥角范围，指定 `Axis` 时作为纯铰链限制）。
  - `FootPlacement`：通过调用方传入的 `Ray` 回调投射世界射线（独立于 `physics3d`），升降骨盆（`Pelvis` 或自动从腿部根骨骼推断）以适配台阶和斜坡，用双骨骼 IK 落脚并按地面法线对齐脚部朝向（受 `MaxFootTilt` 限制）。
  - 自定义修改器可实现 `Modifier` 接口或使用 `PoseModifierFunc` 适配函数。

## 动画图文件（`*.animgraph.yaml`）

以带版本号的 YAML（`type: animgraph`、`version: 1`、`resource.AnimGraph`）编写多层 3D 动画图，并通过 `anim3d.LoadGraph`（或 `ParseGraph` / `BuildGraph`）绑定到已加载的 `*gltf.Document`：

```yaml
type: animgraph
version: 1
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: airborne
    type: bool
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
                - at: 6
                  clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
      mode: override
```

```go
g, err := anim3d.LoadGraph(lib, "anims/hero.animgraph.yaml", doc)
if err != nil {
	return err
}
g.SetFloat("speed", moveSpeed) // 或 g.SetFloat("parameters/locomotion/blend_position", moveSpeed)
g.SetBool("airborne", isAirborne)
g.Trigger("attack")
pose := g.Update(dt)
g.Travel("jump")
_ = pose
```

- **带文件与行号的严格校验**：未知字段、不存在的 glTF 动画名、遮罩中未知或不属于蒙皮的骨骼名、无效条件表达式以及未声明或类型不匹配的参数都会返回 `*loaderr.Error`，指明文件路径、行号、列号与字段路径。`game check`（`pkg/tooling/assetcheck`）也会对照引用的 `model` 对项目中的每个 `*.animgraph.yaml` 执行同样校验。
- **条件表达式与参数路径**：过渡的 `when` 条件复用 `animclip.CompileCondition` 对照声明的 `float`、`bool`、`trigger` 参数编译。参数既可按声明名称（`speed`、`attack`）设置，也可按路径（`parameters/speed`、`parameters/<state>/blend_position`、`parameters/<state>/blend_position.x`、`parameters/<state>/blend_position.y`、`parameters/<node>/time_scale`、`parameters/<node>/time_seek`、`parameters/<layer>/weight`、`parameters/<layer>/add_amount`、`parameters/<layer>/blend_amount`、`parameters/<layer>/fire`）寻址。
- **退出时间**：过渡的 `exitTime`（Go 中为 `Transition.ExitTime`）让过渡等到源状态自进入起播完其剪辑或混合周期的这一比例后才生效，因此 `exitTime: 0.9` 的 `attack` 到 `locomotion` 无需改参数即可返回，非循环状态上的 `exitTime: 1` 等剪辑播完，`2.5` 等到第三次循环过半。同时设置 `when` 时两者须同时满足，由此实现连招窗口：`exitTime: 0.6` 且 `when: attack` 的 `attack1` 到 `attack2` 只在 60% 之后才响应触发器。`StateMachine.NormalizedTime` 返回与之比较的值。既无 `when` 也无 `exitTime` 的过渡只由 `Travel` 使用。
- **按骨骼名称配置遮罩**：`mask.branch` 通过 glTF 蒙皮（文档无蒙皮时回退到节点树）按骨骼名称解析起始关节及其全部后代；`mask.bones` 可按骨骼名称覆写单个关节权重。
- **层节点与时间修改器**：层支持 `machine`（状态支持 `clip`、`blend1d`、`blend2d`、`speed`、`loop`、`timeScale`、`timeSeek` 以及 `*` 通配过渡）、`oneShot`、`clip`、`blend1d`、`blend2d`、`blend`（按 `weight` 或浮点 `param` 混合两个片段）与 `add`（按名称引用叠加片段，可选以 `ref` 片段第 0 帧为参考姿态，由 `amount` 或浮点 `param` 控制强度）。状态片段、混合空间、`clip`、`add` 与 `blend` 默认循环，设 `loop: false` 可单次播放；`oneShot` 始终只播一遍并自动淡出恢复。
- **独立节点与 `Travel`**：同类运行时节点也可直接在 Go 中组合使用：`OneShot`（按 `FadeIn` / `FadeOut` 淡入淡出并在播完后自动回到 `Base` 或在 `LayerStack` 中归零）、`TimeScale`（`Scale: 0` 暂停）、`TimeSeek`、`AddNode` 与 `BlendNode`；`StateMachine.Travel`（以及 `Graph.Travel` / `Graph.TravelLayer`）会沿已注册过渡的最短路径逐跳交叉淡化到目标状态，并在到达前暂停冲突的自动条件过渡。
- **可选 `modifiers` 节**：在顶层 `modifiers:` 下按骨骼名称声明动画后 `lookAt`、`twoBoneIK`、`chainIK`（`solver: fabrik` 或 `ccd`，支持 `limits`）、`footPlacement` 以及 `springBones`（可手工列出 `chains` / `colliders` / `wind`，也可设 `fromGLTF: true` 导入 `VRMC_springBone`）修改器，每个修改器支持固定 `influence` 或浮点参数 `influenceParam`。`LoadGraph` / `ParseGraph`（及 `game check`）会校验每个修改器的骨骼名称与链层级并报告文件与行号；运行时通过 `g.SetModifierTarget` 设置目标、`g.SetFootPlacementRay` 挂载射线回调、`g.SetSpringWind` 设置风力，再调用 `pose = g.ApplyModifiers(pose, modelWorld, dt)`。
