---
title: mcp
description: 让编程智能体检查、步进和驱动运行中的游戏。
group: 工具与工作流
order: 125
---

`game/mcp` 通过 NSGo 的 `github.com/nsgo-dev/nsgo/automation` 包，把运行中游戏的场景、图层、实体、组件、固定步长主循环控制、游戏坐标输入注入、可调参数、调试控制台、已加载资源组以及热重载能力暴露给 MCP 智能体。

NSGo 内置的 `nsgo mcp` 服务器只能看到原生视图，而游戏通常绘制在单个 `Canvas` 或 GPU 视图中。把 `mcp.Bridge` 挂载到 `core.Scope` 上后，它会通过 `automation.Register` 在引擎响应式图上注册游戏专用工具；当应用在 `go tool nsgo dev -automation` 或 `go tool nsgo test` 下运行时，`nsgo mcp` 会自动将这些工具与内置工具一并提供。在 `-tags release` 下（`go tool game release` 会自动附加该标签；当 `nsgo.yaml` 配置了 `build.release_tags: [release]` 时——所有项目模板均已默认配置——`go tool nsgo build -release`、`-channel store` 与 `-channel steam` 也会自动应用），`mcp.Attach` 与 `mcp.New` 会编译为轻量级空操作桥接器，不链接任何工具实现或 Web 桥接代码；游戏代码无需任何条件编译即可照常调用 `mcp.Attach`，同时 `Bridge.Camera`、`Bridge.Camera3D`、`Bridge.WithDrawCamera`、`ReplayController` 与 `LogBuffer` 会继续透传调用方配置的对象。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/mcp"
```

## 挂载桥接器

在引擎 goroutine 上调用 `mcp.Attach`（或先调用 `mcp.New` 再调用 `bridge.Attach`），传入希望智能体检查的子系统。`mcp.Config` 的每个字段都是可选的；注册的工具会一直有效，直到 `cx` 被销毁或调用 `bridge.Detach()`。

如需在不让 `game/mcp` 引入 3D 渲染器依赖的前提下检查 3D 场景、3D 物理或 `gameui` 界面，可以在同一个 `*mcp.Bridge` 上挂接可选子包 `mcp3d.Attach(bridge, mcp3d.Config{...})` 和 `mcpui.Attach(bridge, mcpui.Config{...})`（参见[3D 场景与游戏 UI 子包](#3d-场景与游戏-ui-子包)）。也可以通过 `bridge.RegisterTool` / `bridge.RegisterTools` 注册额外的自定义工具。

```go
bridge, err := mcp.Attach(cx, mcp.Config{
	Scenes:          g.scenes,
	SceneName:       func(c *scene.Controller) string { return g.sceneNames[c] },
	SceneFunc:       func() *scene.Scene { return g.activeScene },
	NamedScenes:     map[string]*scene.Scene{"title": g.titleScene},
	WorldFunc:       func() *entities.World { return g.world },
	EntityName:      func(e entities.Entity) string { return g.names[e] },
	EntityTags:      func(e entities.Entity) []string { return g.tags[e] },
	EntityLayer:     func(e entities.Entity) string { return g.layers[e] },
	Loop:            g.loop,
	RandomStreams:   g.rng,
	Actions:         g.actions,
	Viewport:        &g.viewport,
	ViewSizeFunc:    g.currentViewSize,
	Console:         g.console,
	Overlay:            g.debugOverlay,
	RenderStatsFunc:    g.render3DStats,
	GPUTimingSupported: func() bool { return g.gpuTimer != nil && g.gpuTimer.Supported() },
	Assets:          g.assets,
	Resources:       g.resources,
	Shaders:         g.shaderReloader,
	Materials:       g.materialReloader,
	ReloadAsset:     g.reloadCustomAsset,
	PhysicsFunc:     func() *physics.World { return g.physics },
	ScreenshotDir:   g.screenshotDir,
	ProjectDir:      g.projectDir,
	StateValues:     func() map[string]any { return map[string]any{"score": g.score} },
	Log:             &mcp.LogConfig{},
})
if err != nil {
	return err
}
```

- 如果游戏在重开关卡时会替换 `*scene.Scene`、`*entities.World`、`*gameloop.Loop`、`*gamedebug.Console` 或 `*physics.World`，可以提供 `SceneFunc` / `WorldFunc` / `LoopFunc` / `ConsoleFunc` / `PhysicsFunc`（或调用 `bridge.SetScene` / `bridge.SetWorld` / `bridge.SetLoop` / `bridge.SetConsole` / `bridge.SetPhysics`）。
- 若要启用 `game_loop_seed`，可配置 `Random`（`*random.Stream`）、`RandomStreams`（`*random.Streams`）和/或自定义 `SetSeed` 回调；若都未配置，调用 `game_loop_seed` 会返回明确的可操作错误。
- 如果 `scene.Manager` 的控制器通过自定义 `Controller.Draw` 绘制而没有设置 `Controller.Scene`，`SceneFunc` / `Scene` 会自动作为当前场景的图层来源。
- 未提供 `EntityName` 或 `EntityLayer`（或其返回 `""`）时，若实体带有 [`sceneformat.ObjectRef`](editor.md)，`game/mcp` 会自动回退到其中的 `ID` 和 `Layer`。
- 对于 `game_screenshot`，可以提供 `CaptureFrame`（将诊断叠加层合成到已渲染的 `*image.RGBA` 上）、`DrawFrame`（录制自定义的 `core.Drawing` 绘制指令），或直接由 `game/mcp` 在 `Viewport` / `ViewportFunc`（及可选的 `ScreenshotBackground`）下渲染当前活跃的 `Scenes`/`Scene`。设置 `ScreenshotDir` 后，智能体可以传入相对的 `.png` 路径 `path` 并读取该文件；否则响应会内联返回 `png_base64`，而 MCP 客户端收到的是 JSON 文本，不是图片。

## 检查与编辑组件

已在 [`entities.World`](entities.md) 上通过 `entities.RegisterCodec` 注册的组件会自动支持读取和编辑。此外：

- 内置的 `entities.Transform2D`、`entities.WorldTransform2D` 和 `sceneformat.ObjectRef` 组件在未被同类型或同名注册覆盖时，会自动以 `"transform2d"`、`"world_transform2d"` 和 `"object_ref"` 的名称暴露。其中 `"transform2d"` 和 `"object_ref"` 可直接编辑（编辑 `"transform2d"` 会自动传播 `Hierarchy2D` 脏标记）；`"world_transform2d"` 由层级派生，为只读组件。
- 未写入存档的瞬态运行时组件可以通过 `mcp.RegisterComponent[T](bridge, name)` 或 `mcp.RegisterComponentFunc(bridge, name, read)` 只读暴露，也可以通过 `mcp.RegisterMutableComponent[T](bridge, name)` 或 `mcp.RegisterComponentEditor[T](bridge, name, apply)` 同时支持读取与编辑。`RegisterComponentEditor` 可以为此前同类型的 `RegisterComponent[T]` 注册补上编辑能力，但不能用于 `RegisterComponentFunc` 读取器，因为后者返回的值不一定以 `T` 存储。
- `game_component_set` 使用 `DisallowUnknownFields` 严格解码，拒绝非有限浮点数（`NaN`、`±Inf`）及非法 `null`，默认以补丁模式更新现有字段（保留未传入字段，传入 `"replace": true` 时从零值整块替换），且解码失败时不会留下半修改状态。补丁不会改动它没有修改的字段，包括未导出字段、带 `json:"-"` 标签的字段（如回调和句柄），以及指针、map 和切片的同一性；被修改的字段会得到新分配的值，因此解码出错或编辑器拒绝该值时，存活组件保持原样。对于 codec 组件，解码结果若无法重新编码（例如自定义 `UnmarshalJSON` 产生的 `NaN`），会在写入前被拒绝。
- 组件值默认用 `encoding/json` 序列化；若运行时值包含非有限浮点数（`NaN`、`+Inf`、`-Inf`）、回调函数字段、channel 或循环指针，`game/mcp` 会回退到安全的清洗编码（`"NaN"`、`"+Inf"`、`"-Inf"`、`"<func>"`、`"<chan>"`、`"<cycle>"`），使智能体在状态异常时仍能诊断问题。

```go
if err := mcp.RegisterMutableComponent[AIState](bridge, "ai"); err != nil {
	return err
}
if err := mcp.RegisterComponentEditor[Health](bridge, "health", func(w *entities.World, e entities.Entity, h Health) error {
	if h.HP < 0 {
		return errors.New("hp cannot be negative")
	}
	entities.Set(w, e, h)
	return nil
}); err != nil {
	return err
}
```

## 注册预制体

可以在 `mcp.Config.Prefabs` 或 `*mcp.Bridge` 上注册预制体，供智能体通过 `game_prefabs_list` 发现并用 `game_entity_spawn` 生成：

- `bridge.RegisterPrefab(name, spawn)`（或 `Config.Prefabs`）注册自定义 `mcp.PrefabSpawner`（`func(w *entities.World, overrides map[string]any) (entities.Entity, error)`）。
- `bridge.RegisterEntityPrefab(p)` 按 `p.Name()` 注册 [`*entities.Prefab`](entities.md)。
- `bridge.RegisterScenePrefab(name, doc)` 注册经过校验且自包含的 [`*sceneformat.SceneDoc`](editor.md) 模板，并通过 `sceneformat.SpawnEntities` 实例化。文档必须恰好有一个顶层对象作为生成的根实体，其余对象都应嵌套在它下面。每次生成都会原样附加文档中的 `sceneformat.ObjectRef` ID，因此多次生成的实体拥有相同的对象 ID；除非 `EntityName` 另有返回，`game_entities_list` 也会把它显示为实体名称。

```go
if err := bridge.RegisterEntityPrefab(coinPrefab); err != nil {
	return err
}
if err := bridge.RegisterScenePrefab("turret", turretDoc); err != nil {
	return err
}
```

如果在 `game_entity_spawn` 生成实体后，应用 `parent` 或 `components`、或回读新实体的组件时发生错误，新生成的实体（以及场景预制体的子实体）会自动回滚销毁。`x` 和 `y` 在生成任何实体之前就已校验。

## 已注册的工具

| 工具 | 参数 | 返回内容 |
| --- | --- | --- |
| `game_scenes_list` | `{}` | 活跃场景栈（从栈底到栈顶）、`current` 当前场景名、`stack_depth`、过渡状态与 `progress`、图层数量、相机状态以及未激活的 `NamedScenes`。 |
| `game_layers_list` | `scene`（可选）、`include_hidden`（可选，默认 `true`） | 指定场景（默认当前活跃场景）按绘制顺序排列的图层列表（`draw_index`、切片 `index`、`name`、`space`、`visible`、`order`、实际生效的 `parallax_x`/`parallax_y`、偏移、平铺周期、`depth_sort`，以及 item/batch/sprite/tilemap/drawable 计数）。 |
| `game_entities_list` | `component`、`layer`、`name`（子串）、`tag`、`parent`（引用或 `"root"`）、`include_components`（默认 `false`）、`offset`、`limit` | 按槽位升序排列的存活实体列表，包含 `total`、`returned`、稳定引用 `ref`、`index`、`generation`、元数据、`parent`、`child_count`、排序后的 `components` 名称列表，以及可选内联 `values`。 |
| `game_entity_inspect` | `ref`（必填） | 单个存活实体的完整信息：`ref`、`index`、`generation`、元数据、`parent`、`children` 引用，以及按组件名映射的全部可读组件值。 |
| `game_component_get` | `ref`（必填）、`component`（必填） | 单个存活实体上指定组件的序列化 `value`。 |
| `game_state_dump` | `{}` | 确定性状态转储（`version`、`rate`、`steps`、`game_time_seconds`、`scene`、`entities`、来自 `Config.StateValues` 的 `values` 以及规范 `statedump` `yaml`）。 |
| `game_state_capture` | `name`（必填）、`values`（可选键列表）、`include_yaml`（可选，默认 `false`） | 对世界、场景和 `Config.StateValues`（可按 `values` 过滤）运行 `statedump.Capture`，将规范 YAML 按 `name` 存入有界内存存储（上限为 `MaxStateCaptures` / `MaxStateCaptureTotalBytes`，按 FIFO 淘汰最旧快照），并返回摘要元数据。 |
| `game_state_diff` | `from`（必填）、`to`（可选；省略时与当前实时状态对比）、`paths`（可选过滤路径列表） | 返回 `statedump.Diff` 统一 YAML 行差异、`equal`、`steps_delta`、`scene_changed`、`changed_entities` / `added_entities` / `removed_entities` / `modified_entities` 实体引用、逐实体 `entity_changes` 以及 `value_changes`。 |
| `game_loop_status` | `{}` | 当前循环状态：`paused`、实际生效的 `time_scale`、`step_seconds`、`step_hz`、累计 `steps`、`game_time_seconds` 以及 `seed_configured`。 |
| `game_loop_pause` | `{}` | 暂停主循环（`Loop.SetPaused(true)`），不累积追赶时间，并返回更新后的循环状态。 |
| `game_loop_resume` | `{}` | 恢复主循环（`Loop.SetPaused(false)`），并返回更新后的循环状态。 |
| `game_loop_step` | `count`（可选，默认 `1`，范围 `1..3600`） | 无论主循环是否暂停，立即同步推进 `count` 次固定步长更新（`Loop.StepNow`），返回 `steps_advanced`、`total_steps`、`game_time_seconds`、`delta_seconds` 与 `paused`。在 60 Hz 下步进 60 次会精确推进 `1.0` 秒游戏时间。 |
| `game_loop_time_scale` | `time_scale`（必填，有限且 `>= 0`） | 设置 `Loop.TimeScale`（传 `0` 重置为默认 `1x` 倍速），并返回更新后的循环状态。 |
| `game_loop_seed` | `seed`（必填，无符号 64 位整数） | 为 `Config.Random`、`Config.RandomStreams` 重新设种，并/或调用 `Config.SetSeed`，返回 `{seed}`。 |
| `game_input_action` | `name`（必填）、`mode`（`"press"`、`"release"`、`"tap"`、`"axis"`；省略 `value` 时默认 `"tap"`，仅提供 `value` 时默认 `"axis"`）、`value`（可选，`[-1, 1]` 浮点数，`mode` 为 `"axis"` 时必填） | 向 `input.Actions` 注入动作按住、松开、单步点按或模拟量轴值，并返回该动作当前步快照状态。 |
| `game_input_axis` | `name` + `value`、`axes` 映射（`{name: value}`）和/或 `clear`（`bool`） | 在 `input.Actions` 上设置或清除单个或多个 `[-1, 1]` 模拟量轴值。 |
| `game_input_pointer` | `x`、`y`（必填）、`action`（`"press"`、`"release"`、`"move"`、`"click"`，默认 `"click"`）、`space`（`"game"` 或 `"world"`，默认 `"game"`）、`button`（`"left"`、`"right"`、`"middle"`） | 将坐标经当前场景 `Camera`（当 `space="world"`）和 `screen.Viewport` 映射到视图坐标，转发到 `input.Actions`，执行 `Scene.HitTest` / `Scene.DispatchPress`，调用 `Config.OnPointer`，并返回游戏/视图坐标、`in_viewport` 与命中信息（`hit`、`hit_layer`、`hit_kind`、`hit_frame`、`hit_batch_index`、`hit_sprite_index`、`hit_drawable_index`、`dispatched`）。 |
| `game_input_actions_list` | `{}` | 列出 `input.Actions` 上已配置的动作和轴名称及其当前步状态（`pressed`、`just_pressed`、`just_released`、`binding_count`、`value`、`negative`、`positive`）。 |
| `game_tunables_list` | `prefix`（可选） | 按名称排序的已注册 `gamedebug.Console` 可调参数列表，包含 `type`、当前 `value`、注册时的 `default` 以及数值型的 `min`/`max` 范围。 |
| `game_tunable_get` | `name`（必填） | 单个已注册可调参数的 `name`、`type`、当前 `value`、注册时的 `default` 以及数值型的 `min`/`max` 范围。 |
| `game_tunable_set` | `name`（必填）、`value`（必填）、`clamp`（可选，默认 `false`） | 按严格类型检查与范围校验（或 `clamp: true` 时钳位）更新已注册的可调参数（`float`、`int`、`bool` 或 `string`），返回 `old_value`、生效后的 `value`、元数据与 `clamped` 标记。 |
| `game_vars_list` | `prefix`（可选）、`include_self`（可选，默认 `true`） | 已声明的 `flow.Vars` 全局变量列表（`name`、`kind`、`value`、`default`、`min`、`max`、`doc`）与当前活跃的对象独立变量 `self`。 |
| `game_var_get` | `name`（必填） | 单个已声明 `flow.Vars` 变量的 `name`、`kind`、当前 `value`、`default`、数值型 `min`/`max` 范围与 `doc`。 |
| `game_var_set` | `name`（必填）、`value`（必填）、`clamp`（可选，默认 `false`） | 按严格类型与范围校验（或 `clamp: true` 时钳位）更新已声明的 `flow.Vars` 变量（`bool`、`int`、`float` 或 `string`），返回 `old_value`、生效后的 `value`、元数据与 `clamped` 标记。 |
| `game_console_commands_list` | `include_builtin`（可选，默认 `true`） | 按名称排序的 `gamedebug.Console` 内置命令与自定义命令列表，包含 `help` 说明与 `builtin` 标记。 |
| `game_console_exec` | `command`（必填） | 通过 `gamedebug.Console` 执行一条命令行，返回 `command`、`ok`、`output`、`lines` 以及命令失败时的 `error`。 |
| `game_prefabs_list` | `{}` | 已注册预制体的排序列表（`name` 与 `kind`：`"custom"`、`"entity_prefab"` 或 `"scene"`）。 |
| `game_entity_spawn` | `prefab`、`overrides`、`parent`、`x`、`y`、`components`（均为可选） | 新生成存活实体的稳定引用 `ref`、`index`、`generation`、`prefab`、元数据、`parent`、`children` 及初始 `components` 快照。 |
| `game_entity_destroy` | `ref`（必填）、`policy`（可选：`"cascade"`、`"orphan"`、`"keep_world"` 或 `"reparent"`） | 销毁结果，包含 `ref`、应用于子实体的 `policy`（省略时为层级的默认策略，通常是 `"orphan"`；省略且实体没有子实体时为 `"none"`）与实际销毁实体数 `destroyed`。`"reparent"` 会保持子实体的世界变换。 |
| `game_component_set` | `ref`（必填）、`component`（必填）、`value`（必填）、`replace`（可选，默认 `false`） | 回读自存活实体的更新后组件 `value`；修改会在下一次模拟步进中生效。若写入成功但回读失败，`value` 为 `null`，`read_error` 说明原因，修改依然有效。 |
| `game_component_remove` | `ref`（必填）、`component`（必填） | 报告指定组件是否存在并已从存活实体移除（`removed`）。 |
| `game_replay_status` | `{}` | 当前录制与回放状态（`recording`、`replaying`、`replay_done`、`frames_recorded`、`replay_frame`、`replay_total_frames`）、当前录制/回放名称与元数据，以及排序后的 `saved_recordings`。 |
| `game_replay_record_start` | `name`、`seed`、`actions`、`axes`、`metadata`、`reset`（均可选；配置了 `ResetFunc` 或种子目标时 `reset` 默认 `true`） | 按 `seed` 重置（见下文），然后通过 `replay.Recorder` 以游戏的固定步频开始逐步录制输入，并返回解析后的录制名称、种子、步频、监听列表与元数据。 |
| `game_replay_record_stop` | `name`（可选）、`save_path`（可选，相对于 `ReplayConfig.SaveDir`）、`overwrite`（默认 `false`） | 停止当前录制，将其保存到内存（并可选写入 `SaveDir`），返回摘要与确定性的 v2 YAML 文本（`yaml`）。同名的已存录制或已存在的文件会被拒绝（除非 `overwrite: true`），录制继续进行。 |
| `game_replay_play` | `name` 或 `yaml`（二选一）、`run_to_end`（默认 `false`）、`steps`（`1..3600`）、`reset`（配置了 `ResetFunc` 或种子目标时默认 `true`） | 按录制的种子重置，然后通过 `replay.Player` 开始确定性回放，并可选通过 `StepFunc` 或游戏循环的 `StepNow` 同步推进全部帧（`run_to_end`，录制不超过 `3600` 步）或 `steps` 帧。`rate` 与游戏固定步频不同的录制会被拒绝。 |
| `game_replay_stop` | `{}` | 安全停止当前正在进行的回放，并报告已回放的帧数。 |
| `game_replay_list` | `{}` | 按名称排序列出已存储的录制及其 `frames`、`seed`、`step_rate`、`events`、`actions`、`axes` 与 `metadata`。 |
| `game_perf_readout` | `include_history`（可选，默认 `false`）、`history_limit`（可选）、`include_zones`（可选，默认 `false`）、`zones_limit`（可选） | 与调试浮层数值一致的实时性能读数：`fps`、滑动平均与最近一帧的 `frame_ms`/`update_ms`/`draw_ms`、最小/最大及 p50/p95/p99 帧时间、绘制统计（`draw_calls`、`sprites`、`batches`、`triangles`、`vertices` 及可选的合批中断原因 `draw_breaks`）、每帧堆分配（`allocs_per_frame`、`alloc_bytes_per_frame`、`last_frame_allocs`、`last_frame_alloc_bytes`）、`heap_bytes`、`gc_count`、GC 停顿与卡顿统计、可选的 `render3d` 与 `asset_memory` 明细、命名监视器最新值 `monitors`（`name`、`unit`、`value`、`sample_count`），以及可选的时间序 `history` 与分析器 `zones`。 |
| `game_perf_zones` | `limit`（可选） | 按最近帧耗时降序排列的 `gamedebug.Profiler` 命名计时区间列表（`name`、`last_ms`、`avg_ms`、`max_ms`、`calls`），以及 `recording`、`recorded_frames` 和 `total`。 |
| `game_perf_frame_spans` | `mode`（可选：`"latest"` 或 `"spike"`）、`frame`（可选，已录制的帧编号） | 返回单帧的线程安全快照：嵌套 CPU 计时区间（`name`、`depth`、`start_ns`、`duration_ns`、`self_ns`）与对齐在同一时间轴上的 GPU 通道区间（`name`、`start_ns`、`duration_ns`、`draw_calls`），附带 `frame`、`total_duration_ns` 以及可选帧摘要 `available_frames`。 |
| `game_perf_memory_assets` | `group`、`kind`、`domain`（`"ram"` 或 `"vram"`）、`query`、`sort`（`"bytes"`、`"name"`、`"group"`、`"kind"`）、`desc`（布尔值）、`limit`（均可选） | 返回 `gamedebug.MemoryTracker` 中按确定顺序排列的逐资源内存明细（`group`、`name`、`kind`、`domain` 为 `"ram"`/`"vram"`、`bytes`、`share_pct`），以及 `configured`、`total_bytes`、`total_budget`、`over_budget`、`ram_bytes`、`vram_bytes`、`matched_bytes`、`total_assets` 和 `matched_assets`。 |
| `game_perf_monitor` | `name`（必填）、`limit`（可选） | 读取在 `gamedebug.Monitors` 中注册的单个命名监视器的时间序历史采样与统计摘要（`name`、`unit`、`latest`、`min`、`max`、`avg`、`total_samples`、`samples`）。 |
| `game_perf_reset` | `{}` | 重置累积的 `gamedebug.Overlay` 帧耗时与推送绘制统计、`gamedebug.Profiler` 区间耗时、`gamedebug.GCMonitor` 历史记录以及 `gamedebug.Monitors` 采样历史。通过 `StartRecording` 开始的分析器追踪录制会继续进行，已录制的事件也会保留。 |
| `game_ai_snapshot` | `agent`（可选，按智能体标识筛选） | 返回来自 `Config.AIsFunc`、`Config.AIFunc` 或 `Config.Overlay` 的实时 AI 快照（含 `configured` 与 `agents`），覆盖行为树（活跃路径、节点树及状态、黑板键值）与状态机（当前状态与切换历史）。 |
| `game_net_snapshot` | `recent_limit`（可选，限制返回的近期消息条数） | 返回来自 `Config.NetFunc` 或 `Config.Overlay` 的实时网络遥测：`configured`、`total_tx_bytes_per_sec`、`total_rx_bytes_per_sec`、`inbox`、已连接对等节点 `peers`（`id`、`label`、`state`、`rtt_ms`、`jitter_ms`、`loss_pct`、`tx_bytes_per_sec`、`rx_bytes_per_sec`）、`channels`、`replication` 计数与 `recent` 消息。 |
| `game_profile_cpu` | `seconds`（可选，默认 `5`，上限 `60`）、`top`（可选，`0..200`，默认 `25`）、`path`（可选，位于 `Config.ProfileDir` 下的相对 `.pprof`/`.prof`/`.pb.gz` 路径） | 在不阻塞游戏主循环的前提下异步采样运行中游戏的 CPU 使用情况，配置了 `Config.ProfileDir` 时通过 `os.Root` 写出原始 pprof 文件，并返回按函数聚合的 JSON 摘要（`function`、`file`、`line`、`location`、`flat`、`flat_pct`、`cum`、`cum_pct`）。拒绝并发 CPU 采样、逃逸 `ProfileDir` 的路径以及 `-tags release` 构建，并在 WebAssembly 上明确报告不可用。 |
| `game_profile_heap` | `top`（可选，`0..200`，默认 `25`）、`path`（可选，位于 `Config.ProfileDir` 下的相对 `.pprof`/`.prof`/`.pb.gz` 路径） | 执行 `runtime.GC()` 并捕获 Go 堆 pprof 分析（含在用与分配样本），配置了 `Config.ProfileDir` 时通过 `os.Root` 写出原始 pprof 文件，并返回带 `file:line`、自身/累计字节数以及 `inuse_bytes`/`alloc_bytes` 占比的 JSON 摘要。拒绝逃逸 `ProfileDir` 的路径以及 `-tags release` 构建。 |
| `game_sound_readout` | `{}` | 与调试浮层一致的实时音频发声读数（来自 `Config.Sound`、`Config.SoundFunc` 或 `Overlay.Sound()`）：`active_voices`、`fading_voices`、`max_voices`、各并发分组活跃数与统计（`groups`），以及各总线活跃发声数与闪避增益（`buses`）。 |
| `game_assets_list` | `group`（可选）、`state`（`loaded`/`loading`/`unloaded`/`failed`）、`kind`（可选） | 按确定顺序排列的资源组列表（涵盖 `assets.Manager`、`resource.Library`、`hotreload.ShaderReloader`、`hotreload.MaterialReloader` 与自定义注册资源），包含加载状态、资源键/类型/URI、图集帧数、各组估算内存字节数及 `total_bytes`。 |
| `game_asset_reload` | `key`（资源名、URI 或相对路径）、`group`（可选）、`all`（布尔值，可选） | 就地重载匹配的单个资源（或在 `all: true` 时重载全部已加载资源），返回 `{reloaded, key, group, kind, bytes, duration_ms, revision, items, error}`；未报错但保持不变的条目会带有 `skipped`。解析或编译错误会以结构化结果返回，同时保留原先正常的资源不变。`all: true` 需要配置资源管理器、重载器或已注册资源；`Config.ReloadAsset` 只用于重载单个 key。 |
| `game_assets_reload_group` | `group`（必填） | 就地重载指定资源组内的所有已加载资源，返回逐项结果、重载数 `count`、失败数 `failed`、跳过数 `skipped`、内存字节数、耗时及错误详情，不会导致运行中的游戏崩溃。 |
| `game_screenshot` | `scene`、`width`、`height`、`format`（`"png"`）、`path`、`baseline`、`compare_to`、`tolerance`（`0..255`）、`max_mismatched_pixels`、`max_mismatched_percent`、`diff_path`、`include_diff_image`、`bounds`、`collision_shapes`、`physics`、`grid`、`grid_step`、`camera`、`labels`、`overlays`（`{bounds, collision_shapes, physics, grid, grid_step, camera, labels}`） | 将游戏画面截取为 PNG（返回 `width`、`height`、`format`、`bytes`、`png_base64` 或相对路径 `path`、`overlays_drawn` 汇总，以及软件光栅化器有遗漏时的 `skipped_ops` / `skipped_images`），可选在同一相机与视口变换下叠加像素级对齐的精灵包围盒、2D 物理碰撞形状、参考网格、相机边框和标签，保存内存基线 `baseline` 并/或与命名基线或项目相对 PNG 对比返回 `comparison`（`changed_pixels`、`exact_changed_pixels`、`changed_percent`、`gametest_match`、`within_tolerance`、`changed_bounds`、分区域 `changed_regions` 及可选 `diff_path` / `diff_png_base64`）。 |
| `game_log_read` | `since`（可选游标）、`level`（可选最低级别）、`contains`（可选子串）、`limit`（可选 `1..1000`，默认 `100`） | 从桥接器有界 `slog.Handler` 环形缓冲区读取最近结构化日志，返回 `next_cursor`、`dropped`、`missed`、`has_more`/`truncated`，以及 `pkg/tooling/gamedebug` 记录的最近一次 `last_panic`。 |
| `game_vlog_read` | `entity`、`category`、`from` 和 `to` 都是可选的固定步筛选 | 读取已配置的 `gamedebug.VLog` 条目和形状，供时间线回看。 |
| `game_movie_start` | `dir`（可选，默认 `"movie"`，相对于 `Config.MovieDir` 或 `Config.ScreenshotDir`）、`fps`（可选，须整除循环步频）、`frames`（可选，`0` 表示直到停止）、`seed`、`replay` | 通过 `gamedebug.StartMovie` 开始确定性固定帧率影片录制，暂停循环实时时钟并写入 `frame-000001.png`（配置了 `Config.MovieAudio` 时同时写入 `audio.wav`）。 |
| `game_movie_stop` | `{}` | 停止当前影片录制，写入 `movie.yaml`（及可选 `audio.wav`），恢复循环的暂停状态，并返回录制清单摘要。 |
| `game_entity_at` | `x`、`y`（必填）、`all`（可选布尔，默认 `false`）、`space`（`"view"`、`"game"` 或 `"world"`，默认 `"view"`） | 将窗口/视口坐标经 `screen.Viewport` 与当前生效的 2D/3D 相机映射，自顶向下命中测试活跃 2D 场景图层（屏幕空间 HUD 与世界空间图层）、2D 物理刚体与触发器，以及通过 `scene3d.Pick` / `scene3d.PickAll` 射线拾取 3D 场景，返回 `in_viewport`、映射坐标和由顶到底排序的 `hits`（`ref`、`object_ref`、`layer`、`distance`、`name`、`kind`、`space`、`point_x`/`point_y`/`point_z`）。在 `-tags release` 构建中会被编译剔除。 |
| `game_camera_override` | `enabled`（必填布尔）；2D：`x`、`y`、`zoom`；3D：`position`（`{x, y, z}`）、`yaw`、`pitch`、`fov`（角度） | 在不修改游戏状态的前提下，将桥接器的绘制相机（`Bridge.Camera()`、`Bridge.Camera3D()`、`Bridge.WithDrawCamera(...)`）从游戏自身的 `tilemap.Camera`（`Config.CameraFunc` / `Config.Camera` / `Scene.Camera`）或 `scene3d.Camera`（`Config.Camera3DFunc` / `Config.Camera3D`）分离，使游戏固定步进不受影响；传入 `enabled: false` 或 `Detach` 时精确恢复游戏原相机。在 `-tags release` 构建中会被编译剔除。 |

所有工具都会拒绝未知的参数字段。

## 确定性主循环控制

智能体可以通过暂停循环、设置确定性随机种子、步进精确次数的固定更新并立即检查实体状态来驱动可复现的测试流程：

- `game_loop_step` 在引擎 goroutine 上同步执行 `Update` 并在结束后调用一次 `Draw`，因此紧随其后的 `game_entity_inspect` 或 `game_component_get` 无需等待下一帧显示刷新即可观察到最新状态。
- 模拟游戏时间按固定步率段（`steps / rate`）累计，因此在 60 Hz 下步进 60 次时，`game_time_seconds` 与 `delta_seconds` 精确推进 `1.0` 秒，不产生整数纳秒截断误差。
- `game_loop_step` 将单次调用的步进上限限制在 `MaxLoopSteps`（`3600`，即 60 Hz 下的 1 分钟），防止意外长时间阻塞。

## 输入注入与视口坐标映射

在 `mcp.Config` 中配置 `Actions`、`Viewport` / `ViewportFunc`、`ViewSizeFunc` 或 `OnPointer`（或通过 `bridge.SetActions` / `bridge.SetViewport` 动态更新）后，智能体可以直接使用虚拟游戏坐标驱动游戏，而无需手动计算窗口黑边与缩放偏移：

- **动作与轴注入**：`game_input_action` 驱动 `Actions.Press`、`Actions.Release`、`Actions.Trigger` 和 `Actions.SetAxis`（省略 `value` 时 `mode` 默认 `"tap"`，提供 `value` 且省略 `mode` 时默认 `"axis"`，`"axis"` 模式必填 `value`）；`game_input_axis` 一次设置或清除一个或多个 `[-1, 1]` 模拟量轴。所有注入输入与物理输入一样遵循 `Actions.Step()` 步快照语义，并会在 `Actions.Reset()` 时一并清除。
- **指针坐标管线**：`game_input_pointer` 接收 `"game"` 空间（虚拟画布坐标）或 `"world"` 空间（经当前场景 `Camera.WorldToView` 转换到游戏空间）的 `(x, y)`，随后结合 `ViewSizeFunc`（回退到挂载作用域的 `Env().Window()`，再回退到视口虚拟尺寸）通过 `screen.Viewport.GameToView` 映射到视图坐标。
- **事件派发**：映射后的视图坐标会转发到 `input.Actions`（因此 `Actions.MapPoint = viewport.ViewToGame` 会准确还原游戏坐标并触发 `MouseRegion` 绑定）。当 `in_viewport` 为真时，会在游戏坐标下执行 `Scene.HitTest` 与主按钮 `Scene.DispatchPress`，确保在精灵游戏位置按下即可命中该精灵并触发其 `OnPress` 回调；`Config.OnPointer` 会收到每次注入的 `PointerEvent`（`"click"` 依次派发 `PointerPress` 和 `PointerRelease`）。

## 可调参数与调试控制台

通过 `Config.Console`、`Config.ConsoleFunc` 或 `bridge.SetConsole` 传入 [`*gamedebug.Console`](gamedebug.md)，即可让智能体检查和调整运行中的游戏参数并执行自定义调试命令：

```go
console := gamedebug.NewConsole()
console.RegisterFloat("physics.gravity", 0, 2000, &g.gravity)
console.RegisterInt("player.max_jumps", 1, 5, &g.maxJumps)
console.RegisterBool("player.god_mode", &g.godMode)
console.RegisterString("level.name", &g.levelName)
console.RegisterCommand("spawn", "spawn <kind> [count]", g.handleSpawn)
```

- `game_tunables_list` 与 `game_tunable_get` 直接读取实时值，不会向控制台交互历史或输出日志中写入多余记录。
- `game_tunable_set` 默认严格校验参数注册类型（`float`、`int`、`bool` 或 `string`）及数值 `[min, max]` 范围，校验失败时不修改变量。传入 `"clamp": true` 时会将越界数值钳位到 `[min, max]` 并在响应中标记 `"clamped": true`。
- `game_console_exec` 通过 `gamedebug.Console.Exec` 运行内置命令（`help`、`list`、`get`、`set`、`clear`）与游戏自定义命令，返回 `{command, ok, output, lines, error}`。无效的 MCP 参数或未配置 `Console` 会返回工具级错误；命令本身的执行失败（例如未知命令名或参数无效）则返回 `ok: false` 与对应的 `error` 信息。
## 录制与回放输入

使用 `mcp.NewReplayController` 创建 `*mcp.ReplayController`，将其作为游戏的 [`replay.ActionSource`](replay.md) 传入更新循环，并挂到 `mcp.Config.Replay`：

```go
var ctrl *mcp.ReplayController
ctrl = mcp.NewReplayController(mcp.ReplayConfig{
	Source:   g.actions,
	Actions:  []string{"left", "right", "jump", "dash"},
	Axes:     []string{"move_x"},
	StepRate: 60,
	SeedFunc: func() uint64 { return g.seed },
	ResetFunc: func(seed uint64) error {
		g.actions.Reset()
		g.Reset(seed)
		return nil
	},
	StepFunc: func(dt time.Duration) {
		g.Step(ctrl, dt)
	},
})

bridge, err := mcp.Attach(cx, mcp.Config{
	WorldFunc: func() *entities.World { return g.world },
	Replay:    ctrl,
})
```

- `ReplayController` 实现了 `replay.ActionSource`，游戏逻辑在实时游玩（转发至 `Source`）、录制（`replay.Recorder`）与回放（`replay.Player`）三种模式下完全共用同一套更新循环。`Source` 为必填项。回放期间它仍会被步进，因此恢复实时输入时它的上一步快照是最新的。
- 录制与回放共用同一个重置：先用种子重新设定桥接器的种子目标（`Config.Random`、`Config.RandomStreams`、`Config.SetSeed`，与 `game_loop_seed` 使用的相同），再调用 `ResetFunc(seed)`。只要有可重置的内容，两个工具的 `reset` 都默认为 `true`，因此在游戏中途以默认参数开始的录制也能回放到相同状态。向 `game_replay_record_start` 传 `reset: false` 会从当前状态开始录制，这样的录制只有从同一状态出发才能复现。
- 录制的 `rate` 就是游戏的固定步频：桥接器有游戏循环（`Config.Loop` / `Config.LoopFunc`）时取其 `StepRate()`，否则取 `ReplayConfig.StepRate`（默认 `60`）。`game_replay_play` 会拒绝以其他步频录制的录制，因为每一步的 `dt` 都会不同。
- 通过 `game_replay_record_stop` 结束的录制会按名称存入内存，并返回标准、确定性的 [`game/replay`](replay.md) v2 YAML 文本。若希望智能体同时通过 `save_path` 落盘，可配置 `ReplayConfig.SaveDir`；写入经由 `os.Root` 进行，绝对路径、`..` 与符号链接都无法离开 `SaveDir`。`metadata` 只保存在内存存储中，不属于 YAML，因此保存的文件或内联 `yaml` 回放都不带它。
- `game_replay_play` 支持按已存 `name` 或内联 `yaml` 文本回放，可同步回放（`run_to_end: true` 或 `steps: N`），也可随游戏循环逐帧回放。未设置 `StepFunc` 时，同步回放通过 `Loop.StepNow` 推进桥接器的游戏循环，因此 `game_loop_status` 会计入回放的步数与游戏时间。与 `game_loop_step` 相同，单次调用最多推进 `MaxLoopSteps`（`3600`）步。
- 最后一个录制步之后，下一次 `ctrl.Step()` 是一个收尾回放步，会释放录制结束时仍按住的动作（触发一次 `JustReleased`）；再下一步才恢复实时输入并调用 `OnReplayStop`。

## 性能读数

通过 `Config.Overlay` 传入 [`gamedebug.Overlay`](gamedebug.md)，即可把调试 HUD 显示的帧耗时、绘制统计（`gamedebug.Options.DrawCounter`、`gamedebug.Options.DrawStats` 或 `Overlay.SetDrawStats`）、合批中断原因（`draw_breaks`）、GC 与每帧分配计数（`gamedebug.GCMonitor`）、资源内存（`gamedebug.MemoryTracker`）以及命名计时区间（`gamedebug.Profiler`）以完全一致的数值暴露给智能体。

- `Config.Profiler`、`Config.GC`、`Config.Memory`、`Config.Monitors`、`Config.DrawCounter` 与 `Config.DrawStatsFunc` 既可覆盖 `Config.Overlay` 上的对应组件，也可在不启用浮层时单独使用。
- `Config.RenderStatsFunc` 会在 `render3d` 字段下附加来自 [`render3d.RenderStats`](render3d.md) 的 3D 裁剪、合批、状态切换、GPU 内存、逐通道 GPU 耗时（`gpu_ms`、`passes`）、3D 粒子数（`particles`、`gpu_particles`）与 SSAO 深度预通道在总数中的份额（`depth_prepass_draws`、`depth_prepass_triangles`、`depth_prepass_vertices`）明细；在未配置 2D 绘制统计或浮层 GPU 耗时来源时，还会自动填充顶层的 `draw_calls`、`batches`、`triangles`、`vertices` 与 `gpu_ms`。`game/mcp` 不导入 `game/render3d`，因此挂接桥接器的 2D 游戏不会链接 3D 渲染器。
- `Config.GPUTimingSupported` 上报当前 GPU 设备是否支持时间戳查询（`gpu.Device.Capabilities().TimestampQueries`）；未设置时，只要存在 GPU 通道耗时或帧 GPU 耗时，就会自动推断 `sources.gpu_timing` 为 `true`。
- `game_perf_readout` 始终返回 `sources` 对象，标明哪些遥测来源已启用（`overlay`、`profiler`、`gc`、`memory`、`draw_stats`、`render3d`、`monitors`、`gpu_timing`），并在 `monitors` 字段中列出每个已注册命名监视器的最新值。调用 `game_perf_monitor` 并指定监视器 `name`（以及可选的 `limit`）可获取其时间序采样历史和统计值（`min`、`max`、`avg`、`latest`）。当游戏通过 `Overlay.NoteFrameCause` 或 `Overlay.NoteFrameGPU` 标注帧信息时，`history` 条目会附带可选的 `cause` 字符串与 `gpu_ms` 耗时。
- `game_perf_frame_spans` 直接从 `gamedebug.Profiler` 的实时环形缓冲区读取线程安全的单帧区间快照（无需预先调用 `StartRecording`），支持按最新帧、最慢尖峰帧（`mode: "spike"`）或指定帧号（`frame`）查询。`game_perf_memory_assets` 列出 `gamedebug.MemoryTracker` 中跟踪的每个命名资源，并附带 RAM/VRAM 分类、筛选与排序。
- 通过 `Config.AIFunc`、`Config.AIsFunc` 与 `Config.NetFunc`（或直接注册在 `Config.Overlay` 上）即可经由 `game_ai_snapshot` 暴露实时行为树/状态机/黑板快照，并经由 `game_net_snapshot` 暴露对等节点/通道/复制指标。未配置对应跟踪器时，四个工具均返回带 `configured: false` 的结构化空结果，而非工具级错误。

## 资源检查与热重载

配置 `Config.Assets`（或 `Config.AssetsFunc` / `bridge.SetAssets`）、`Config.Resources`、`Config.Shaders`、`Config.Materials` 和/或 `Config.ReloadAsset`，即可让智能体检查资源内存占用并在不重启游戏的情况下触发热重载：

- **图集就地更新**：在 `assets.Manager` 中按资源名（如 `"hero"`）、完整 URI（`"asset:sprites/hero.json"`）、相对路径（`"sprites/hero.json"`）或图片路径（`"sprites/hero.png"`）重载图集时，会直接就地更新原有的 `*sprite.Atlas` 指针并递增 `assets.Manager.Revision()`，使持有该指针的精灵与读取 `Revision()` 的画布立即刷新。
- **独立资源与图集**：若游戏在 `assets.Manager` 之外维护了独立的 `*sprite.Atlas` 或自定义资源，可通过 `bridge.RegisterAtlas(...)` 或 `bridge.RegisterAsset(mcp.CustomAsset{...})` 注册。
- **安全的错误处理**：遇到语法、Schema 或着色器编译错误时，原有可用的图集、着色器、材质或资源会保持激活状态，工具返回 `reloaded: false` 并在 `error` 字段中附带详细诊断信息。
- **跳过的资源**：没有对应文件的图片和音效（如程序生成的纹理或内联音频字节）无从重载；屏幕不显示的密度对应的文件（如 2x 屏幕上的 1x 文件）即使替换也不会改变画面。这些条目会在 `skipped` 中给出原因（`assets.SkippedNoFile`、`assets.SkippedDensity`），既不计入重载成功，也不计入失败。按组重载时，组的读取器找不到文件的图片或音效同样会被跳过；按 key 单独重载该资源则会返回读取错误。文件音效会通过 `audio.LoadSound` 异步解码并原子替换，解码成功后递增 `Revision`；旧的 `*audio.Sound` 在资源组释放前保持打开，因此正在播放的音效和游戏保留的音效不会被中断。
- **不在引擎 goroutine 上读取**：`Manager.ReloadAsset` 与 `Manager.ReloadGroup` 与 `Group.Load` 一样，在其他 goroutine 上读取文件、解析图集并运行自定义加载器，完成后再在引擎 goroutine 上应用结果。工具调用会等待这些工作完成，因此自定义读取器或加载器不能等待引擎 goroutine；若调用的 context 先结束，则不会替换任何资源，工具返回该 context 的错误。

## 截图与诊断叠加层

`game_screenshot` 会渲染或捕获当前游戏画面，并在与游戏完全一致的 `screen.Viewport` 裁剪/缩放/黑边以及 `tilemap.Camera`（含视差图层与 `SpaceScreen` HUD 图层）变换下合成所请求的叠加层：

- **`bounds`**：为渲染场景中每个可见精灵绘制 1 像素青色（`#00e5ff`）包围盒边框。
- **`collision_shapes` / `physics`**：绘制来自 `Config.Physics` 的 2D 碰撞形状（矩形、多边形、线段与链物体绿色 `#22c55e`，带 `+X` 朝向刻度的圆形与胶囊体天蓝色 `#38bdf8`，触发器粉色 `#f472b6`、实心瓦片琥珀色 `#f59e0b`、单向平台瓦片紫色 `#c084fc`）以及 `Config.RigidPhysics` 中的旋转刚体，并在 `overlays_drawn` 中按 `physics_boxes`、`physics_circles`、`physics_polygons`、`physics_capsules`、`physics_lines`、`physics_triggers` 与 `physics_tiles` 计数。矩形、圆形、触发器与瓦片的配色与 `physics.DefaultDebugStyle()` 及 `mcp.DefaultOverlayStyle()` 一致。
- **`grid`**：按 `grid_step` 或 `overlays.grid_step`（默认 `32` 点）绘制世界空间参考网格。
- **`camera`**：绘制当前活跃相机的可见范围边框与中心十字线（`#facc15`）。
- **`labels`**：为精灵帧名和带标签的物理体绘制紧凑点阵文字标签。
- **`path`**：指定后通过 `os.Root` 将 PNG 写入 `Config.ScreenshotDir` 内的相对 `.png` 路径，绝对路径、`..` 和符号链接都无法离开该目录，并在响应中省略 `png_base64`。未指定时在 JSON 结果中返回 `png_base64`。MCP 客户端收到的这份结果是文本，因此需要智能体查看图片时，优先使用 `path`。
- **`baseline` 与 `compare_to`**：传入 `baseline` 会将 PNG 色彩空间的当前帧按名称存入有界内存基线存储（上限为 `MaxScreenshotBaselines` / `MaxScreenshotBaselineBytes`，满时按 FIFO 淘汰最旧基线）。传入 `compare_to` 可将当前帧与已存基线名或经 `os.Root` 限制在 `Config.ProjectDir`（未配置时回退到 `Config.ScreenshotDir`）内的相对 `.png` 文件对比。返回的 `comparison` 包含 `changed_pixels`、`exact_changed_pixels`、`changed_percent`、`max_channel_diff`、`mean_channel_diff`、`gametest_match`（与 `gametest.DiffImage` 完全一致的精确匹配结果）、`within_tolerance`（结合可选的 `tolerance`、`max_mismatched_pixels` 和 `max_mismatched_percent` 判定；发生 `dimension_mismatch` 时恒为 `false`）、总包围盒 `changed_bounds` 以及最多 32 个 8 连通变化区域 `changed_regions`。传入 `diff_path`（限定在 `Config.ScreenshotDir` 内）或 `include_diff_image: true` 可输出与 `gametest.DiffImage` 风格一致的品红高亮灰度差异图 PNG。

## 状态快照与差异对比

使用 `game_state_capture` 与 `game_state_diff` 可以在单次调用中确认改动、输入或步进带来的全部状态变化：

- `game_state_capture` 对 `World`、`Scenes`、`Loop` 步数及 `Config.StateValues`（可按 `values` 键过滤）运行 [`statedump.Capture`](statedump.md)，并将规范 YAML 按 `name` 保存在内存中（受 `MaxStateCaptures` 数量和 `MaxStateCaptureTotalBytes` 总字节数限制）。
- `game_state_diff` 将 `from` 与 `to`（省略 `to` 时为当前实时状态）对比，返回 `statedump.Diff` 统一差异、`changed_entities`（及 `added_entities`、`removed_entities`、`modified_entities`）、带字段级 `before`/`after` 的 `entity_changes`、`value_changes`、`scene_changed` 与 `steps_delta`。传入 `paths`（如 `["entities"]`、`["entity:0:1.pos"]` 或 `["values.score"]`）可同时过滤 YAML 差异和结构化变更。

## 日志与已恢复 panic 读取

将 `Config.Log` 设为 `&mcp.LogConfig{}` 即可启用 `game_log_read`：

- 在 `Bridge.Attach` 时，桥接器会在 `slog.Default()` 外层安装一个分流（tee）`slog.Handler`，原有日志输出不受影响，同时将记录写入并发安全的有界环形缓冲区（默认容量 `DefaultLogCapacity` = 512 条，满时丢弃最旧记录）。调用 `Bridge.Detach`（或作用域销毁）时自动恢复原先的 `slog.Default()`。
- 使用独立 `*slog.Logger` 的游戏可将预先创建的 `*mcp.LogBuffer`（`mcp.NewLogBuffer(...)`）传入 `Config.Log.Buffer`，或设置 `NoDefault: true` 并自行接入 `bridge.LogBuffer()`。
- `game_log_read` 支持游标续读（将上次返回的 `next_cursor` 传入 `since`；若期间有旧日志被环形缓冲区覆盖会通过 `missed` 报告，分页未读完时返回 `has_more: true`）、尾部读取（省略 `since` 并指定 `limit`）、按最低 `level` 过滤以及对消息、源码位置和结构化属性的大小写不敏感 `contains` 子串过滤。
- 当游戏通过 `gamedebug.Recover`、`gamedebug.RecoverFunc` 或 `gamedebug.RecordPanic` 记录了已恢复的 panic（或配置了 `Config.Log.LastPanic`），`game_log_read` 会在 `last_panic` 中返回该记录（即便未配置 `Config.Log` 也会返回，此时 `configured` 为 `false`）。
- **尺寸与像素比**：未传 `width` 和 `height` 时，截图覆盖 `game_input_pointer` 所映射的视图：依次取 `ViewSizeFunc`、已挂载的窗口、视口的虚拟尺寸、场景相机的尺寸，单位为点，每点一个像素。`CaptureFrame` 的图像被视为以显示器像素比覆盖该视图（400x225 点视图的 800x450 帧即 2x），因此视口像游戏一样按点布局，叠加层再缩放到图像上；宽高比不同的图像按每点一个像素处理。推断出的尺寸与显式尺寸受同样的上限约束（每边 `8192` 像素，总计 `4096x4096` 像素）。
- **`scene`**：用软件光栅化器单独渲染该场景，不使用 `CaptureFrame` 和 `DrawFrame`。若该场景的控制器通过自定义 `Controller.Draw` 绘制而没有 `scene.Scene`，则会拒绝。
- **部分渲染**：软件光栅化器可以绘制矩形、直线、圆弧、二次与三次曲线、填充、描边、矩形裁剪，以及像素在内存中的图像和图集（`ImageSource.Pixels` 或 `Data`，设置了 `Size` 时按图像的点读取）。它会统计未绘制的内容：`skipped_ops` 按操作类型计数（文字、圆角矩形、椭圆、回退为首个颜色的渐变、混合模式、虚线、阴影、网格），`skipped_images` 计数来自 URI、`asset:` 文件或 `Offscreen` 画布的图像。这些内容重要时请提供 `CaptureFrame`。`overlays_drawn.sprite_bounds` 统计图层 `Item.Batch` 中的精灵；`Drawable` 条目或瓦片地图绘制的精灵不会画出包围框。

## 稳定的实体引用

每个存活实体都会获得一个格式为 `"entity:<index>:<generation>"`（例如 `"entity:0:1"`）的代数引用，由 `FormatEntityRef` 格式化并由 `ParseEntityRef` 解析：

- 只要实体保持存活，即使经过多次模拟步进以及周围其他实体的生成与销毁，它的 `ref` 始终保持不变。
- 实体被销毁且其槽位随后被复用时，新实体会获得递增的代数（例如 `"entity:0:2"`）。使用过期的 `"entity:0:1"` 调用 `game_entity_inspect` 或 `game_component_get` 会明确返回 `"not alive"` 错误，绝不会静默读到新实体。

## 使用 `nsgotest` 测试

在测试中，于 `nsgotest.Start` 内挂载桥接器，并在 `app.Post` 内通过 `automation.Call` 调用工具：

```go
var raw json.RawMessage
var callErr error
app.Post(func() {
	raw, callErr = automation.Call(cx, t.Context(), mcp.ToolEntitiesList, nil)
})
app.Settle()
```

## 3D 场景与游戏 UI 子包

两个可选子包通过 `Bridge.RegisterTools` 将 3D 场景、3D 物理与 `gameui` 检查/驱动工具挂接到现有的 `*mcp.Bridge` 上，使 `game/mcp` 保持不导入 `render3d`、`scenemodel`、`anim3d`、`mcp3d` 和 `mcpui`。当 `bridge == nil` 或使用 `-tags release` 构建时，两者的 `Attach` 都是零开销空操作，且不包含任何 `init()` 钩子。

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcpui"
)

if err := mcp3d.Attach(bridge, mcp3d.Config{
	Scene:   g.scene3d,
	Camera:  g.camera3d,
	Physics: g.physics3d,
	Built:   g.level,
}); err != nil {
	return err
}

if err := mcpui.Attach(bridge, mcpui.Config{
	RootFunc: func() *gameui.Root { return g.activeUI },
}); err != nil {
	return err
}
```

### `game/mcp/mcp3d` 工具

`mcp3d.Attach` 可检查运行中的 `*scene3d.Scene`、`*scene3d.Camera`、`*physics3d.World`、`*scenemodel.Built`、可选的 `*world3d.GridMap` 以及自定义 `mcp3d.Provider` 回退：

| 工具 | 参数 | 返回内容 |
| --- | --- | --- |
| `game3d_nodes_list` | `tag`、`name`、`parent`、`visible_only`、`offset`、`limit`（均可选） | 确定性的场景节点列表（`id`、`path`、`name`、`kind`、`parent`、`children`、`tags`、`visible`、`enabled`、`local`/`world` 变换、`boundsMin`/`boundsMax`、`sockets`、`model`、`material`、`meshCount`、`triangleCount`、`materialInfo`），以及 `total` 和 `returned`。 |
| `game3d_node_inspect` | `path`（必填） | 按唯一路径检查单个 3D 场景节点的详细信息（局部/世界变换、包围盒、挂点及挂载子节点、模型、材质摘要、标签、子节点）。 |
| `game3d_camera` | `{}` | 当前 3D 相机的 `position`、`forward`、`up`、`right`、`rotation`、`projection`（`"perspective"` 或 `"orthographic"`）、`fov`（角度）、`orthoHeight`、`aspect`、`near`、`far`，以及全部 6 个朝内的视锥体平面 `frustum`（`left`、`right`、`bottom`、`top`、`near`、`far`）。若桥接器启用了 `game_camera_override`，会自动反映覆盖相机。 |
| `game3d_raycast` | 屏幕点（`x`、`y`，可选 `width`、`height`）或世界射线（`origin`、`direction`），以及可选 `max_distance`、`source`（`"all"`、`"scene3d"`、`"physics3d"`）、`layer_mask`、`all` | 在 `scene3d` 拾取与 `physics3d` 射线检测中按距离排序的最近 `hit`（未命中时省略）与完整 `hits`（`source`、`nodePath`、`nodeId`、`nodeName`、`bodyId`、`bodyTag`、`point`、`normal`、`distance`、`triangleIndex`），以及反投影得到的世界 `ray`。 |
| `game3d_bodies_list` | `tag`、`kind`（`"dynamic"`、`"static"`、`"kinematic"`、`"trigger"`）、`sleeping`、`offset`、`limit`（均可选） | `physics3d` 刚体与触发器列表（`id`、`tag`、`kind`、`position`、`rotation`、`velocity`、`angularVelocity`、`mass`、`sleeping`、`isTrigger`、`layer`、`mask`、`shape` 以及活跃接触 `contacts`），以及 `total`、`returned` 和 `active_contacts`。 |
| `game3d_screenshot` | `width`/`height`（可选成对指定）、`path`（可选，经 `os.Root` 限制在 `ScreenshotDir` 内的相对 `.png` 路径）、`bounds`、`colliders`/`physics`、`frusta`/`cameras`、`grid`、`axes`、`wireframe`（支持顶层或嵌套在 `overlays` 中；未配置 `CaptureFrame` 时默认为 `true`，着色的软件画面上也会叠加，需要干净的着色画面时传 `false`） | 若配置了 `Config.CaptureFrame` 则先抓取画面。配置 `Config.Built` 时通过 `gpu.NewSoftwareRenderer` 与 `scenemodel.Renderer` 渲染确定性的着色画面，否则回退到 `render3d.DebugDraw` 软件线框，并在其上合成请求的包围盒、碰撞体、相机视锥体、网格与坐标轴线框叠加层。返回 `width`、`height`、`format`、`bytes`、`source`（`capture`、`software` 或 `wireframe`）、`path` 或 `png_base64` 以及 `overlays_drawn`。 |

这些工具背后的序列化逻辑已导出，并在包括 `-tags release` 在内的所有构建中编译，因此无头工具（例如用 `scenemodel.Build` 加载场景、没有运行中的游戏也没有桥接器的工具）报告的节点和相机与工具完全一致：`mcp3d.Nodes(scene, built)` 返回与 `game3d_nodes_list` 相同路径的节点，`mcp3d.NodePaths(scene)` 返回每个 `*scene3d.Node` 的路径，`mcp3d.NodeFromScene3D(node, paths, built)` 返回一条 `game3d_node_inspect` 记录，`mcp3d.CameraFromScene3D(camera)` 返回 `game3d_camera` 的报告，相机为 nil 或位置不是有限值时返回错误。

### `game/mcp/mcpui` 工具

`mcpui.Attach` 可检查并驱动运行中的 `*gameui.Root`、`*gameui.BuiltScreen`、`*gameui.SettingsMenu`、可选的 `*gameui.SpatialNavigator` 或自定义 `mcpui.Provider`：

| 工具 | 参数 | 返回内容 |
| --- | --- | --- |
| `game_ui_tree` | `include_hidden`（可选布尔值，默认 `true`） | 按遍历顺序展平的控件树（`path`、`id`、`parent`、`kind`、`label`、虚拟坐标矩形 `x`/`y`/`width`/`height`、映射后的 `gameRect`、`visible`、`enabled`、`focused`、`focusable`、`value`、`checked`、`min`/`max`、`selected`、`items`），覆盖 `Panel`、`VBox`、`HBox`、`Grid`、`ScreenCanvas`、`Button`、`TouchButton`、`Label`、`Toggle`、`Slider`、`ProgressBar`、`ImageProgress`、`List`、`Dropdown`、`MenuButton`、`TextField`、`TextArea` 与 `SettingsMenu`。 |
| `game_ui_activate` | `target`（必填：路径、ID 或唯一标签）、`action`（`{kind, value}`）或顶层 `kind`/`value`（`"press"`/`"click"`、`"toggle"`、`"set"`/`"set_value"`/`"slider"`、`"select"`、`"focus"`） | 直接调用控件自身的处理函数（`OnClick`、`OnChange`、`Slider.SetValue`、`List.Select`、`Dropdown.Select`、`Root.SetFocus`），因此按下 `"Play"` 会执行与点击完全相同的代码。对禁用（`ErrDisabled`）、隐藏（`ErrHidden`）、缺失（`ErrNotFound`）或重名（`ErrAmbiguous`）的目标会清晰报错拒绝。 |

## 把绘制渲染为 PNG

`mcp.RenderPNG(ops, width, height, background)` 用 `game_screenshot` 自行绘制画面时所用的软件光栅化器，把录制好的 `core.Drawing` 的绘制操作渲染成 PNG，并在 `SkippedOps` 和 `SkippedImages` 中报告它略去的内容（文字，以及不是以 `Pixels` 或 `Data` 形式驻留内存的图片）。编辑器的 `viewport_image` 用的就是它，因此在每个平台和无头模式下得到的画面都一样。光栅化器本身是 [`softraster.Rasterize`](softraster.md)；只需要光栅化的程序可以调用 `softraster.RenderRGBA`，不会链接 MCP 服务器。

## 编辑器工具

上面的工具连接的是运行中的游戏。NSGo 游戏编辑器有自己的 MCP 服务器，即 `game/editor/editormcp` 包，智能体通过它读取和编辑编辑器中打开的项目：每次编辑都经过检查器、场景树和视口所用的同一批 `Editor` 方法，因此会立刻出现在场景树和视口中，用户按一次撤销即可撤回。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
```

### 连接智能体

`go tool game editor .` 会在项目自己的本地端点上提供所打开的项目：一个只有当前用户能打开的 Unix 域套接字，以项目路径的哈希命名，位于用户缓存目录下的 `nsgo-game/editor` 中（设置了 `$NSGO_GAME_EDITOR_ENDPOINTS` 时位于该目录）。它从不是网络端口。编辑器打开另一个项目时，端点随之切换；在同一项目上再开一个编辑器，第一个编辑器继续提供服务，第二个会在 stderr 上说明原因。

关闭编辑器时，本地客户端会断开连接，包括仍在连接中的客户端。对于进程内传输，如果服务器在会话就绪前关闭，`editormcp.Server.Connect` 和 `ConnectTask` 会返回 `net.ErrClosed`。

在项目目录中运行一次 `go tool game mcp install`，即可写出 Claude Code（`.mcp.json`）与 Codex（`.codex/config.toml`）自动读取的项目级 MCP 配置：

```sh
go tool game mcp install
```

`go tool game mcp install` 会写入或更新 `nsgo-game-editor` 项，以及当前用户在**设置 › 工具**中启用的每个 MCP 服务器，并删除与那里已禁用服务器同名的项目项。它把每个已启用服务器的命令和参数从当前用户的编辑器设置复制到这些项目文件中，因此提交前请检查文件内容。无关的 MCP 服务器和其他 Codex 配置会保留，现有文件权限也保持不变。安装是幂等的：内容相同的文件逐字节保持不变，命令会打印每个文件是新写入还是未变更。在项目目录之外也可以传入 `-project <dir>`，或手动注册 `go tool game mcp`：

```sh
claude mcp add game-editor -- go tool game mcp
```

`go tool game mcp` 是一个基于标准输入输出的 MCP 服务器，它找到打开了该项目的编辑器，把每次工具调用、资源读取和订阅都转发给它，并将客户端名称与传输方式（例如 `Claude Code over stdio`）上报给编辑器的连接对话框与状态胶囊。它列出编辑器的工具，包括编辑器其他部分添加的工具；编辑器关闭后再次打开时，它会重新连接，因此智能体的会话比编辑器活得更久。没有编辑器打开该项目时，每次调用都返回一个错误，说明这一点以及如何打开项目：``editormcp: no editor has the project open at <root>: open it with `go tool game editor <root>` and try again``。

### 工具

| 工具 | 动作 | 参数 | 作用 |
| --- | --- | --- | --- |
| `scene_read` | read | `file`、`offset`、`limit`、`objects`（均可选） | 以从 1 开始编号的行读取项目中的场景、预制体、数据表或其他文本文件，或 `game.yaml`。编辑器对打开的场景或 `game.yaml` 有未保存的编辑、或待确认智能体回合在内存中暂存了改动时，该文件按编辑器当前持有的内容读取，回复会注明这一点并说明其行号与磁盘上的文件不同；否则，以及其他任何文件，都从磁盘读取，保留注释，行号与 `game_check` 报告的一致。不给 `file` 时读取打开的场景。路径必须相对于项目根目录，且不能离开项目。读取打开的场景并设置 `objects` 时，结构化结果会增加 `objects`：解析后场景中的每个对象，包括场景实例和基础场景带来的对象，每项给出 `origin`（`local`、`instanced` 或 `inherited`）、`sourceScene`（定义实例化或继承对象的场景文件，或本地对象所实例化的场景），以及实例化或继承对象的 `recordsIn`：覆盖写入的文件 `file`、存放该条目的 `overrides` 所属实例 `instance`（继承对象为空，其条目在场景自身的 `overrides` 中）和 `overridesKey`。对其他文件设置 `objects` 会被拒绝。读取打开的场景时，结构化结果还包含 `version`，供 `scene_edit` 和 `object_set_field` 作为 `baseVersion` 传入（见[过期写入与重试](#过期写入与重试)）。`scene_read` 的结构化结果会包含当前打开可复用场景声明的类型化参数（`parameters`）、继承场景传入的参数值（`parameterValues`）以及各场景实例的参数值（`instanceParameters`）；设置 `objects` 时，每个场景实例对象还会携带其已设置的 `parameters` 以及被复用场景声明的 `declaredParameters`。 |
| `scene_edit` | edit | `edits`（必填）、`file`、`label`、`why`、`baseVersion`、`requestId`（可选；每项编辑也可单独带 `why`） | 按顺序把编辑应用到打开的场景（或在智能体回合进行中，在内存中应用到项目中的任意场景或预制体），不写入磁盘。在活跃回合内，这些编辑归入同一个待确认回合，并把 `why` 说明记录到对应的派生变更上；在回合之外则记录为一条标签为 `label` 的普通撤销步骤。改动在保留并保存前一直不落盘。结构化结果包含 `changed`、场景的新 `version` 以及 `changes` 回执。调用中的所有编辑都是无操作时 `changed` 为 false，且不会新增撤销步骤。 |
| `turn_start` | edit | `prompt`、`step`（可选） | 开启一个待确认智能体回合，使随后的 `scene_edit`、`object_set_field` 与 `file_edit` 跨文件编辑合并为同一个可审查回合，并在用户保留时成为单个撤销步骤。 |
| `turn_end` | edit | `summary`、`step`（可选） | 将当前进行中的回合标记为待用户审查状态，附带可选的完成摘要（以及可选的进度步骤），并返回当前派生回合快照。 |
| `turn_status` | read | 无 | 只读返回当前智能体回合的快照：状态（`working`、`pending`、`stopped`、`kept`、`reverted`）、请求提示词、进度步骤、摘要、每个文件的增删行数（`+added`/`−removed`）以及结构化派生的变更列表（含 `kind`、`title`、`detail`、`file`、从 1 开始的 `line`、`why` 与 `reverted`）。刻意不提供用于保留或还原回合的 MCP 工具，决定权始终在用户手中。 |
| `file_edit` | edit | `file`（必填）、`yaml`（必填）、`why`、`label`（可选） | 在活跃智能体回合内校验并在内存中编辑 `game.yaml`、数据表（`data/*.yaml` / `*.table.yaml`）、动画片段（`*.anim.yaml` / `*.clip.yaml`）、预制体（`*.prefab.yaml`）或场景（`*.scene.yaml`），在用户保留并保存前不写入磁盘（强制校验符号链接包含性、“仅限本人”边界、拒绝 `.git/**` 与 2 MiB 单文件上限）。 |
| `selection_get` | read | 无 | 打开的场景、当前图层、选中的对象及其 YAML 行（行号与 `scene_read` 一致）、多选时的全部选中对象列表 `selectedIds`、文件浏览器中选中的文件、当前工具和视图模式。选中的对象带有 `edit`（来源和编辑记录位置）以及与 `scene_read` 相同的 `editable` 能力和拒绝原因。编辑前先读取它。结构化结果还包含 `sceneVersion`，即写入工具作为 `baseVersion` 接受的打开场景版本。 |
| `viewport_image` | read | `scale`（可选，0.25 到 4）、`viewport_overlays`（可选字符串数组） | 视口当前样子的 PNG：通过编辑器视图看到的场景，以及相机框、瓦片网格、选择框与视口叠加层，尺寸为视口的点尺寸乘以 `scale`。省略 `viewport_overlays` 时使用编辑器当前启用的叠加层集合；传入叠加层 ID（`collision_shapes`、`triggers`、`connections`、`patrol_paths`、`navigation`、`camera_bounds`、`labels` 或已启用的插件叠加层 ID）时仅覆盖本次截图，传 `[]` 则不绘制任何叠加层。叠加层文字（如连接箭头上的 `"pulled → open"`）会渲染到 PNG 中；不在内存中的图片会被略去并给出数量。 |
| `asset_read` | read | `paths`（必填，1 到 12 个相对项目根目录的路径）、`maxEdge`（图片可选，128 到 1024，默认 512）、`start`（单个 WAV 或 Ogg 路径可选，单位为秒） | 读取项目中的 PNG、JPEG 或 GIF 图片，合成一张 PNG 联系表返回；也可以读取一个 WAV 或 Ogg Vorbis 文件，返回不超过 15 秒的单声道 16 kHz WAV 预览。图片按行排列在中性灰底的正方形格子中，带标签且只缩小不放大。每个源文件只读取一次，并从该快照计算哈希。路径离开项目、经过符号链接、指向凭据文件或格式不支持时拒绝。“美术与音频文件”不允许离开本机时拒绝调用；“视口画面”开关不影响它。 |
| `asset_generate` | run | `target`、`prompt`，可选 `generator`、`kind`（`images`、`sound`、`textures`、`models`、`animation`、`tiles`）、`count`、`references` | 向已配置的生成器请求候选项，返回候选项 ID、`brief.yaml` 风格检查结果与缩略图预览。遵守“美术与音频文件”隐私开关；选入项目严格仅限本人操作。 |
| `asset_candidates` | read | 可选 `requestId` | 列出当前生成请求、候选项 ID、风格检查结果与推荐状态。遵守“美术与音频文件”隐私开关；选入项目仍仅限本人操作。 |
| `asset_vary` | run | `requestId`、`candidateId` | 请求现有候选项的变体，返回更新后的风格检查与缩略图预览。遵守“美术与音频文件”隐私开关；选入项目仍仅限本人操作。 |
| `asset_recommend` | edit | `requestId`、`candidateId`、`reason` | 为单个候选项标记推荐徽章与理由并显示在生成资源卡片上。绝不会选用或写入任何文件；选入项目严格仅限本人操作。 |
| `game_check` | run | 无 | 运行问题面板的检查（使用编辑器组件注册表的 `assetcheck`，以及 `project.Check`，并包含编辑器中打开且未保存的文档），返回其中的可见问题，每条带文件、从 1 开始的行号、列号（可定位时）和消息。 |
| `game_frame_capture` | read | `max_draws`、`pass`、`include_images`（均可选） | 逐通道与逐绘制调用捕获一帧 3D 渲染，返回每条绘制调用的着色器、材质、管线、混合/深度状态、三角形数、降采样通道目标 PNG 缩略图，以及与 `RenderStats` 字节总计一致的实时 `render3d.Resources()` 列表。传入 `max_draws` 可在第 N 次绘制后停止（"绘制至此处"拖动），传入 `pass` 可只附加指定（从 0 开始）通道的目标图，传入 `include_images` 为 `false` 时省略 PNG 图像内容。 |
| `problem_propose_fix` | read | `problem`（必填）、`explanation`（必填）、`edit`（必填） | 在克隆场景上校验针对实时问题的修复建议，计算精确的 `-`/`+` YAML 差异，并在编辑器的 Agent 面板展示审查卡片（含应用修复、定位查看、忽略与提问）。绝不自动应用修复或修改任何文件——没有任何 MCP 工具会直接应用修复。 |
| `history_list` | read | `author`（`all`、`you`、`agent`）、`limit`（1–500，默认 50）（均可选） | 读取编辑器统一的 History 时间线（按最新优先排列），包含手动编辑、智能体回合、外部 Git 重载与保存点的作者、摘要、详情、涉及文件、时间戳、变更/保留计数、未保存状态以及当前预览条目 ID。 |
| `checkpoint_list` | read | `filter`（`all`、`you`、`agent`；默认 `all`）、`limit`（1–200，默认 50）（均可选） | 按最新优先列出最近的项目历史与保存在 `.nsgo/checkpoints` 中的持久回合检查点，包括每项的操作者、类型、标题、详情、涉及文件，以及是否持久保存和可以还原。 |
| `checkpoint_restore` | edit | `id`（必填） | 把持久检查点记录的每个文件还原到回合前的字节内容，作为一个可撤销步骤；撤销会把该回合放回来。 |
| `review_status` | read | 无 | 返回当前或最近一次逐项智能体回合审核的状态：是否打开或挂起、用户请求文本、轮次状态、按文件统计摘要、每项改动的已读与撤回标记、与开发者手动编辑重叠的冲突及合并选择（`mine`、`agent`、`both`）、审核中就地手改并标注为 `"you"` 的 YAML 字段与代码行（保留后仍供第二轮读取）、当前阻塞项（包含 YAML 解析错误）以及最近一次保留/撤回结果。绝不暴露未发送草稿批注，强制遵守 `SceneAndData` 与 `GoSource` 隐私策略，且保留或撤回始终由开发者决定。 |
| `review_notes_get` | read | 无 | 读取当前智能体回合审核的轮次状态、改动列表以及作者通过 **Send N notes** 或 **Revert and redo with this note** 显式发送的批注（含 `change_id`、`file`、`object`、`field`、`kind`、`note`、`revert_first`）。未发送草稿与发送前移除的批注绝不返回。 |
| `review_redo` | edit | `changes`（必填非空数组，每项含 `change_id` 及可选 `detail`、`x`、`y`、`component`、`fields`、`file_content`、`old_value`、`new_value`、`delta`、`yaml_lines`） | 仅重做当前审核中作者留有批注的改动，在同一回合内推进至 Round 2+ 并以只读方式保留先前轮次。未加批注的改动（以及 `file_content` 中夹带的未批注项）会被原子拒绝；重做项重新标为未读且 Why 更新为 `"Redone from your note: …"`，**Keep** 仍将最新一轮作为单个撤销步骤应用。 |
| `game_playtest` | run | `file`、`run`、`count`、`seeds`、`out`、`recordings`（均可选） | 校验 `playtest.yaml`，无头运行配置好的机器人试玩并按种子录制 `.replay.yaml` 回放，写出 YAML 报告并返回每项指标的值、目标状态（`met` 或 `missed`）以及热力图坐标数据。 |
| `playtest_define` | edit | `metric`（必填）、`file`、`rationale`、`replace`（可选） | 校验提议的试玩指标，生成规范的 `playtest.yaml` 差异并作为待审查提案排队（`Server.PlaytestReviews` / `ApplyPlaytestReview` / `DismissPlaytestReview`），在审查确认前不改写磁盘上的 `playtest.yaml`。 |
| `playtest_report` | edit | `file`、`open`、`read`、`suggestions`、`watchRun`（均可选） | 打开或查看编辑器的试玩报告界面，加载 `playtest.report.yaml` 报告文件，更新 Agent 解读与可执行建议，或在播放模式中打开指定轮次（从 1 开始）已保存的 `.replay.yaml` 回放录制。 |
| `merge_status` | read | `open`、`file`（均可选） | 查看当前逐对象场景冲突会话，或检测打开项目的 Git 仓库中尚未合并的场景文件；传入 `open: true` 时，如果尚未打开会话，则打开 `file` 或检测到的第一个冲突场景。 |
| `merge_resolve` | edit | `id`、`choice`（`agent`、`mine`、`theirs`、`custom`、`unresolved`）、`yaml`、`allAgent`、`focus`、`suggest`（`meta`、`yaml`、`reason`、`deleted`）（均可选） | 聚焦冲突对象、更新智能体的建议、选择解决方式或自定义 YAML，或通过 `allAgent: true` 对所有冲突采用智能体建议。 |
| `merge_finish` | run | 无 | 全部冲突解决后，写入解决后的场景，运行 `game check` 和一次短试玩，并暂存及完成当前 Git 操作（合并时提交，变基/拣选/还原时使用 `--continue`，应用储藏时仅暂存）。 |
| `merge_abort` | run | 无 | 中止当前 Git 合并、变基、拣选、还原或储藏冲突，恢复分支与工作树，并关闭冲突解决器。 |
| `play_frozen_context` | read | `includeImage`（可选，默认 `true`） | 读取冻结的运行模式上下文：截取的视口帧 PNG（`includeImage` 为 `true` 时附上）、作者的问题、已保存或最近 60 秒滚动输入回放（版本 2 YAML）及 `windowStartFrame`、实时实体状态与改动、运行标记（含 `LastMarksThread`）、输出面板检测到的 panic 报告以及当前智能体步进日志。 |
| `play_replay_step` | run | `from_frame`、`to_frame`、`steps`（1–3600，与 `to_frame` 互斥）、`replay_file`（可选项目内 `.replay.yaml` 相对路径）、`note`、`includeImage`（均可选） | 使用已保存或滚动输入回放在 `from_frame..to_frame` 区间内步进运行模式（每次最多 3,600 帧）并始终保持暂停，更新视口智能体徽章（`"agent stepping frames A–B"`）和 Agent 标签页步进日志（`"Stepped frames A–B with game_loop_step…"`），并可选返回结果暂停帧的 PNG。 |
| `play_start` | run | `paused`、`seed`、`replay_file`（均可选） | 在当前打开的场景上启动编辑器内 Play 模式（可通过 `paused: true` 暂停启动、指定确定性 `seed`，或加载 `.replay.yaml` 回放文件）并挂接进程内 `mcp.Bridge`；将运行角标显示为 `"agent playing"`；当回合持有当前活动场景之外的未保存暂存修改时拒绝启动。 |
| `play_stop` | run | 无 | 停止 Play 模式，恢复进入 Play 前的场景快照，并清除 `"agent playing"` 运行角标；当回合持有当前活动场景之外的未保存暂存修改时拒绝停止。 |
| `play_step` | run | `count`（可选，1–3600，默认 1） | 通过 `game_loop_step` 将暂停的 Play 模式推进 `count` 个固定仿真步长，返回步数统计、暂停状态以及中止运行的 panic 报告。 |
| `play_input` | run | `action`（必填）、`event`（必填：`press`、`release`、`tap`、`axis`、`pointer`）、`value`、`x`、`y`、`space`（`game` 或 `world`）、`button`（`left`、`right`、`middle`） | 向实时 Play 会话注入动作按住、松开、点按、`[-1, 1]` 范围的模拟轴 `axis` 或 `game`/`world` 坐标下的 `pointer` 事件；用户本人的 Play 输入（`Editor.PlayInputSource`）始终优先于智能体 `play_input`。 |
| `play_state` | read | `component`、`layer`、`name`、`tag`、`parent`、`offset`、`limit`（均可选） | 读取当前 Play 模式状态：`playing`、`paused`、`step`、`scene`、实时 `loop` 状态（`game_loop_status`）以及按条件过滤后的实体记录（`id`、`name`、`tags`、`x`、`y`、`z`）。 |
| `play_frame` | read | `scale`（`0.25`–`4`，默认 1）、`viewport_overlays`（可选叠加层名称数组或 `[]`） | 截取当前 Play 视口的 PNG 图像；2D 模式下支持与 `viewport_image` 相同的 `viewport_overlays` ID（如 `collision_shapes`、`labels`、`triggers` 等），并遵守**视口图像**隐私开关。 |
| `output_read` | read | `since`（游标）、`level`（`all`、`info`、`error`）、`limit`（1–2000，默认 200） | 读取严格位于游标 `since` 之后、按 `level` 过滤的输出面板条目，返回分页信息（`next_cursor`、`dropped`、`missed`、`has_more`、`truncated`）以及最近一次捕获到的 `panic` 报告。 |
| `visual_log_query` | read | `file`、`entity`、`search`、`category`、`level`、`from_step`、`to_step`（均可选） | 查询编辑器的可视化日志（可先加载项目内相对路径 `.jsonl` 文件），支持按实体、实体名搜索子串、分类、级别（`info`、`warn`、`error`）以及闭区间固定步筛选。 |
| `visual_log_scrub` | read | `step`（必填），`entity`、`category`、`level`、`open`、`includeImage`（均可选） | 将编辑器的可视化日志面板拖动到指定固定步 `step`，在暂停的视口上重绘该步记录的调试形状，并返回匹配的日志条目、形状以及可选的视口 PNG。 |
| `code_review_propose` | code | `files`（必填数组，元素为 `{path, content, delete?, note?}`）、`prompt`、`round`、`summary`、`failure_explanation`、`suspect_file`、`suspect_line`、`play_impact`、`open`（默认 `true`）、`run_checks`（默认 `true`） | 在不触碰磁盘的情况下，将待审 Go 文件（及可选的伴随 YAML/预制体文件）暂存到编辑器的逐文件 Go 代码审查中；若审查已打开则在同一回合内原位推进为 Round 2，并在 UI goroutine 之外针对 Go 构建覆盖层运行 `nsgo check` 与 `nsgo test`。 |
| `code_review_status` | read | 无 | 返回当前 Go 代码审查状态：轮次、待审 YAML 与 Go 文件的行数变化与确认状态、`nsgo check` / `nsgo test` 结果与失败详情、`fixRequested` 标志以及保留后仍等待确认的 Go 文件列表。 |
| `code_review_run_checks` | run | `failure_explanation`、`suspect_file`、`suspect_line`（均可选） | 在不修改磁盘文件的前提下，针对当前待审 Go 构建覆盖层重新运行 `nsgo check` 与 `nsgo test`，并返回更新后的结构化检查与测试状态。 |
| `states_write` | edit | `file`（必填）、`yaml`（必填）、`target`（可选）、`open`（可选，默认 `true`） | 用 `animclip.ParseStateMachine` 校验 `*.states.yaml` 精灵状态机（遇到未知字段、缺失目标状态或无效条件表达式时拒绝且不改动文件），将规范 YAML 写入 `file`，并可选在编辑器的状态机图面板中为 `target` 打开它。 |
| `states_test` | run | `file`（可选）、`durationSeconds`（可选，默认 `8`）、`rate`（可选，默认 `60`）、`script`（可选） | 通过 `animclip.SimulateStateMachine` 在固定步长下用脚本化输入驱动 `*.states.yaml` 状态机，返回状态切换轨迹、访问过的状态、卡死状态检查和摘要（例如 `Played 8 s of scripted input · no stuck states`）。 |
| `cutscene_write` | edit | `file`（必填）、`yaml`（必填）、`prompt`（可选）、`review`（可选）、`open`（可选，默认 `true`） | 使用 `cutscene.Parse` 严格校验 `*.cutscene.yaml` 文件（校验失败时不改动磁盘和编辑器），并在过场时间轴中打开交互式 Before/After 审查而不立即覆盖磁盘文件（仅当显式传入 `review: false` 时直接写出规范 YAML）。 |
| `cutscene_scrub` | read | `file`（可选）、`timeSeconds`（可选）、`view`（可选：`"before"` 或 `"after"`） | 按需打开 `file` 并将过场时间轴播放头拖动到 `timeSeconds`，返回该时刻的相机姿态与标签、角色位置与状态、当前激活的本地化字幕以及审查状态。 |
| `tileset_read` | read | `file`（可选） | 读取当前打开的 YAML 图块集（`*.tileset.yaml`，或相对于项目根的 `file`，未指定时回退到当前图层的 `tilesetFile`），返回规范 YAML 及结构化的瓦片规则（碰撞标志、形状、动画、地形、名称、权重与自定义属性）。 |
| `tileset_edit` | edit | `ops`（必填）、`file`、`save`（可选） | 按顺序把图块集操作（`set_tile` 设置 `name`/`solid`/`oneWay`/`flags`/`weight`/`shapes`/`animation`/`terrain`/`neighbors`，以及 `set_property`、`remove_property`、`add_terrain`、`remove_terrain`）作为一个原子撤销步骤应用到 YAML 图块集；除非传入 `save: true`，否则改动在保存前保持未保存状态。 |
| `tileset_create` | create | `file`（必填）、`name`、`tileWidth`、`tileHeight`、`image`、`columns`、`tileCount`、`spacing`、`margin`、`atlas`、`frames`（可选） | 在打开的项目中从网格图片或精灵图集创建规范的 `*.tileset.yaml` 图块集（拒绝越界路径或覆盖已有文件），并在图块集编辑器中打开。 |
| `rig_create` | create | `file`（必填）、`name`、`atlas`、`place`、`layer`、`x`、`y`（可选） | 在打开的项目中创建规范的 `*.skel.yaml` 2D 骨骼绑定（拒绝越界路径或覆盖已有文件），在骨骼编辑器中打开，并可选在当前场景中放置引用该骨骼的对象。 |
| `gridmap_create` | create | `file`（必填）、`meshLibrary`、`cellSize`、`place`、`layer`、`x`、`y`、`z`（可选） | 在打开的项目中创建规范的 `*.gridmap.yaml` 3D 网格地图（拒绝越界路径或覆盖已有文件），在 3D 网格地图编辑器中打开，并可选在当前场景中放置引用该网格地图的 3D 对象。 |
| `refs_find` | read | `file`、`open`（可选） | 按场景（含实例覆盖计数）、预制体变体（`inherits`）、数据表行与 Go 代码（经 `go/parser` 查找并标记 `notRewritten` 的字符串常量）分组返回预制体、场景或项目文件的全部引用，并可选择在编辑器中打开查找用法界面。 |
| `refactor_rename` | edit | `from`、`to`（必填）、`apply`（可选） | 在编辑器中准备仅改写 YAML 的安全重命名审查，返回精确的 `-`/`+` 行差异与未改写 Go 代码警告，在用户点击 Keep 前不写盘（传入 `apply: true` 时通过 `MoveFile` 作为单个撤销步骤应用）。 |
| `tile_query` | read | `layer`、`tileLayer`、`empty`、`tile`、`tiles`、`tileName`、`tileNames`、`rect`、`minCells`、`diagonal`、`includeCells`（均可选） | 按瓦片 ID、YAML 图块集名称或空单元格查询内联瓦片地图图层中的格子及连通区域/空腔（例如 `"an 11 × 5 pocket at columns 2–12, rows 12–16"`），返回包围盒、格数、摘要与坐标。 |
| `tile_paint` | edit | `layer`、`tileLayer`、`tile`、`tileName`、`flipH`/`flipV`/`flipD`、`weighted`、`seed`、`noAdjacentDuplicates`、`rect`、`rects`、`cells`、`label`、`review`（默认 `true`） | 在内联瓦片地图图层上绘制显式格子、闭合矩形或带固定种子的确定性加权随机瓦片抽取，记录为一次可撤销编辑，并默认纳入当前按区域瓦片审查。 |
| `tile_autotile` | edit | `layer`、`tileLayer`、`terrain`、`rect`、`rects`、`cells`、`place`、`label`、`review`（默认 `true`） | 使用分层瓦片地图的 YAML 图块集地形规则（4 位正交或 8 位角门控）重绘或放置指定区域，记录为一次可撤销编辑，并默认纳入当前瓦片审查。 |
| `tile_erase` | edit | `layer`、`tileLayer`、`rect`、`rects`、`cells`、`label`、`review`（默认 `true`） | 在内联瓦片地图图层上擦除显式格子或闭合矩形，记录为一次可撤销编辑，并默认纳入当前瓦片审查。 |
| `tile_review_status` | read | `view`（可选：`"before"` 或 `"after"`）、`focus`（可选区域 ID） | 返回当前瓦片编辑审查的分组区域（`painted`、`replaced`、`erased`）、格数、包围盒、还原状态、智能体步骤及 Before/After 视图状态；可选切换视图或聚焦某个区域。 |
| `tile_review_revert_region` | edit | `id` 或 `index` | 将当前瓦片审查中的单个区域标记为已还原，并立即更新 2D 视口。 |
| `tile_review_restore_region` | edit | `id` 或 `index` | 恢复当前瓦片审查中已还原的单个区域，并立即更新 2D 视口。 |
| `tile_review_keep` | edit | 无 | 将当前瓦片审查中所有保留区域合并提交为 `History` 中的单个可撤销步骤，并关闭审查。 |
| `tile_review_revert_all` | edit | 无 | 丢弃当前瓦片审查中的所有待确认改动，还原到审查前的瓦片地图并关闭审查。 |
| `object_set_field` | edit | `field`、`value`（必填），`id`、`component`、`property`、`label`、`why`、`baseVersion`、`requestId`（可选） | 通过检查器自身的 `Editor` 方法设置对象 `id` 的单个检查器字段、组件字段（`component`）或自定义属性（`property: true`），在回合之外作为单个撤销步骤。省略 `id` 时见[编辑目标](#编辑目标)。结构化结果包含场景的新 `version`。 |
| `object_locate_yaml` | read | `id`、`open`（均可选） | 返回对象在打开场景中从 1 开始的行号及 YAML 片段，默认使用当前选中对象；`open: true` 还会通过 `Editor.OnOpenFileAtLine` 在对应行打开场景。 |
| `object_copy_yaml` | read | `id`（可选） | 将当前场景中的对象（本地或解析后的继承/实例对象）序列化为规范 `sceneformat` YAML，复制到编辑器剪贴板并显示复制提示。 |
| `object_paste_yaml` | edit | `yaml`、`layer`（可选） | 解析规范 `sceneformat` 对象 YAML（省略 `yaml` 时读取编辑器当前剪贴板，最大 4 MiB），分配全新的唯一 ID 并作为一个撤销步骤放置到 `layer`，结果以 `layer` 报告所放置的图层。省略 `layer` 时见[编辑目标](#编辑目标)。 |
| `object_duplicate` | edit | `id`（可选） | 在同一图层中克隆对象 `id`（及其子项）并分配全新的唯一 ID，作为单个撤销步骤，并以 `sourceId` 报告源对象。省略 `id` 时见[编辑目标](#编辑目标)。 |
| `object_group` | edit | `ids`、`name`（可选） | 新建父分组对象并将对象 `ids` 移入其下，保持世界变换不变，作为单个撤销步骤，并以 `children` 报告这些对象。省略 `ids` 时见[编辑目标](#编辑目标)。 |
| `object_move_under` | edit | `id`、`parent`、`listCandidates`（可选） | 将对象 `id` 重新挂到 `parent` 下（`parent` 为空时移至图层顶层）并保持世界变换不变，作为单个撤销步骤；当 `listCandidates: true` 时仅列出合法候选父级而不修改场景，只有这种情况下 `id` 默认为选中对象。移动时省略 `id` 见[编辑目标](#编辑目标)。 |
| `object_select_same_prefab` | read | `id`（可选） | 选中当前场景中与目标对象共享同一 `prefab` 或实例化 `scene` 引用的全部对象，并返回 `selectedIds`。 |
| `object_visibility` | edit | `id`、`hidden`、`locked`（可选） | 设置本地或解析对象 `id` 的会话级隐藏与/或锁定状态，不修改场景文件。省略 `id` 时见[编辑目标](#编辑目标)。 |
| `object_find_usages` | read | `id`（可选） | 在打开的项目中查找对象的实例化场景、预制体或 ID 的引用与搜索匹配（对场景/预制体路径打开查找用法界面，对普通 ID 打开搜索面板）。 |
| `release_notes_draft` | edit | `markdown`、`kept_reviews`（均可选） | 根据自上一发布标签（无标签时自初始提交）以来的 git 提交、已保留的审查摘要及 `changelog.d` 片段起草面向玩家的 Markdown 发布说明（或直接保存经校验的 `markdown`，上限 256 KiB），并仅原子写入 `game release -release-notes` 读取的同一文件。 |
| `release_publish_status` | read | `destination` | 读取经过校验目标的无凭据发布状态和有序上线步骤，不会上传或确认步骤。 |
| `release_review_uploads` | run | 无 | 打开构建与发布界面的 **Review uploads** 确认对话框，列出每个产物的名称、体积、目标商店（`itch.io`、`Google Play · internal testing`、`TestFlight`）与版本号。绝不启动上传：无论权限配置如何，商店上传始终需要开发者本人显式确认。 |
| `agent_report_step` | read | `text`（必填）、`objects`、`status`（`running` 或 `done`，默认 `done`）（可选） | 在智能体面板报告实时进度步骤，可指出步骤涉及的场景对象 ID，并返回用户在运行中的请求上补充的后续指示。 |
| `agent_turn_get` | read | `turnId`、`includeScene`、`includeImage`（可选） | 读取从 `⌘L` 就地提问框或智能体面板提交的最新（或指定）请求，返回提示词、`skipPlan` 标记、选中对象 ID 与名称、打开场景的路径与 YAML，以及捕获的视口 PNG 图像。 |
| `agent_turn_reply` | edit | `turnId`、`reply`、`status`（可选） | 更新智能体面板对话线程中指定回合的状态（`pending`、`running`、`done`、`stopped`）和/或写入智能体回复文本。 |
| `tasks_list` | read | `include_dismissed`（可选，默认 `false`） | 列出需要确认、运行中、待审查、排队中与失败五个分组中的后台智能体任务（`include_dismissed` 为 `true` 时同时包含已忽略/已完成任务），并返回当前对象持有锁与 `TaskSummary` 徽章计数（`dockBadge = needsYou + readyToReview + failed`）。 |
| `tasks_submit` | edit | `prompt`（必填）、`title`、`mode`（`"queue"` 或 `"parallel"`，默认 `"queue"`）、`scene`（可选） | 向编辑器后台任务列表提交请求：`"queue"` 排在当前运行或待审查回合之后，仅在该回合被保留或还原后启动；`"parallel"` 在并发上限内立即作为独立会话启动，并带有自己的编号叠加层。 |
| `tasks_control` | edit | `action`（必填：`"keep"`、`"revert"`、`"dismiss"`、`"stop"`、`"retry"`、`"open"`、`"focus"`、`"allow"` 或 `"deny"`）、`task_id`、`task_ids`（用于批量忽略） | 控制后台智能体任务：安全还原或停止调用会话自己的任务（还原时保留其他并行/已保留修改）、忽略失败任务、重试任务、聚焦或打开任务对应场景（严格限制在项目根目录内）。保留任务、忽略待审查任务和响应权限请求由用户本人决定：`keep`、`allow` 与 `deny` 一律被拒绝（`ErrTaskDecisionYouOnly`），还原或停止绑定在其他会话上的任务（`revert`、`stop`）、停止待审查任务（`stop`）和忽略待审查任务（`dismiss`）同样被拒绝。 |
| `project_context` | read | 无 | 返回智能体每次请求前读取的共享项目上下文：`brief.yaml`（规范 YAML、解析字段、缺失栏目缺口与结构化试玩目标）与 `AGENTS.md`（纯 Markdown 项目规则与条数），以及待审阅文档变更。 |
| `brief_edit` | edit | `yaml` 或结构化字段（`pitch`、`genre`、`tags`、`platforms`、`artDirection`、`toneAndAudio`、`feel`）、`summary`、`rationale` | 严格校验提议的 `brief.yaml` 修改（未知字段带行号拒绝），并排队为可审查的 `DocReview` 差异卡片，在用户保留前不改动磁盘。 |
| `rules_edit` | edit | `markdown` 或 `appendRule`、`summary`、`rationale` | 为 `AGENTS.md` 提议整段修改或追加单条规则，作为可审查的 `DocReview` 差异卡片排队，在用户保留前不改动磁盘。 |
| `permissions_draft` | read | `request`（可选）、`rules`（必填） | 提交仅限用户审阅的权限草案卡片，默认不勾选任何规则；绝不直接修改 `permissions.yaml`。 |
| `game_delete_file` | delete | `file`（必填）、`reason`（可选） | 在**设置 › 工具**中默认关闭（启用前不会向已连接客户端公布）。启用后在“审查更改”面板中提议删除项目文件并展示行数与场景引用，在用户确认前绝不改动磁盘（拒绝仅限用户文件、符号链接、`.git/**`、`game.yaml`、已打开场景标签页及超过 1 MiB 的文件）。 |
| `datatable_review_propose` | edit | `files`（必填）、`prompt`、`checks`（可选） | 使用 `datatable.ParseDocument`（及已注册的 Go 行类型）校验一个或多个版本 1 YAML 数据表文件，并打开带旧值 → 新值、`Δ%`、单行 Revert/Restore 与可选智能体核验指标的逐行数据表审查界面，在用户点击 Keep 前不修改磁盘。 |
| `datatable_review_checks` | edit | `checks`（必填） | 在当前数据表审查中附上或刷新智能体的具名核验指标（`label`、`value`、`before`、`basis`），并在作者还原、编辑或重排记录后清除 `checksOutOfDate` 标记。 |
| `datatable_review_status` | read | `file`（可选） | 返回当前数据表审查的文件列表、保留/还原/用户编辑计数、当前文件改动记录状态、已附带的核验指标以及 `checksOutOfDate` 是否为真。 |
| `sketch_read` | read | `includeImage`、`scale` | 读取当前或已发送的视口草图标记（画笔、箭头、方框、文本），返回连续编号、精确场景坐标、标签、提示词、确认闸门状态，以及可选的叠加编号标记的视口渲染 PNG。 |
| `sketch_reading` | edit | `summary`、`items`、`assumptions` | 向编辑器提交智能体对已发送草图的复述卡片（`"I read your sketch as: …"`）与假设说明；在草图等待确认期间，`scene_edit` 及其他变更场景的工具会被拦住，直到用户点击 **Go ahead**、**Correct a mark** 或以文字回复。 |
| `plan_propose` | read | `title`、`steps`（必填）；`id`、`turnId`、`prompt`、`summary`、`estimate`、`reason`、`files`、`questions`、`wait`（可选） | 在修改任何场景或文件前提出包含澄清问题（支持预览与虚影/标题联动）、可编辑编号步骤、规划场景树节点与视口紫色虚影的结构化计划；默认等待用户批准（批准执行或直接执行）或停止后返回结构化的 `AgentPlanDecision`（含回答、调整后的数量与备注、移除步骤）。 |
| `plan_step_update` | read | `step`、`status`、`complete`（可选） | 更新已批准计划步骤的执行状态（`pending`、`running`、`done`、`failed`、`skipped`）或结束计划并将步骤完成清单附加到回合审查，同时回报用户是否已按下停止。 |
| `phone_sessions_list` | read | `{}` | 列出连接到编辑器局域网二维码 MCP 桥接的 Play 模式 Web 构建会话，包含服务状态、局域网 URL 与每个已连接手机/浏览器会话的信息。 |
| `phone_call_tool` | run | `tool`（必填）；`session_id`、`arguments`、`timeout_ms`（可选） | 经由 `Editor.CallWebBridgeTool` 向已连接的手机/浏览器会话转发游戏 MCP 工具调用（如 `game_state_dump`、`game_scenes_list`、`game_entities_list`、`game_loop_step`、`game_input_action`、`game_screenshot`），遵循 `permissions.yaml`（`playtests: phone/<tool>`）权限规则与隐私策略。 |
| `skill_get` | read | `file`、`section`（均必填） | 返回编辑器内置的 `nsgo-game` 智能体技能中的一节：`file` 是技能内的路径，例如 `SKILL.md` 或 `references/mcp-tools.md`，`section` 是按原文书写的 Markdown 标题文字。该节一直延续到下一个同级或更高级的标题；围栏代码块里以 `#` 开头的行不算标题。未知文件、未知小节或未知参数一律拒绝。供无法读取 `skill://nsgo-game/...` 资源的客户端使用。 |
| `templates_list` | read | `dimension`、`genre`、`orientation`、`input`、`players`（均可选） | 返回开始界面提供的项目模板，每个都带有取自其 [`template.yaml`](templates.md#模板清单) 的名称、标题、简介、类型、维度、方向、输入方式和玩家数范围，只保留符合所有给定筛选条件的模板：`players` 保留玩家数范围包含该人数的模板。未知参数一律拒绝。 |

编辑器 MCP 服务器注册的每个工具都可在**设置 › 工具**中按电脑独立开关（`Editor.SetMCPToolEnabled`）：关闭后会从服务器公布的工具列表中移除（发送 `tools/list_changed`），被直接调用时返回可读的拒绝原因。**设置 › 用量与隐私**中的四项**允许离开此计算机的内容**开关（场景与数据文件、视口画面、Go 源代码、美术与音频文件）对所有已连接智能体的全部工具调用（包含符号链接解析后的真实路径）与全部资源读取（`editor://scene`、`editor://selection`、`editor://agent/turn`、`editor://brief`、`editor://rules`、`editor://context`）强制生效，只要对应内容类型已关闭即返回拒绝原因。在**设置 › 工具**中配置的其他 MCP 服务器（默认包含经由 `go tool nsgo mcp` 访问运行中游戏的 `nsgo-game`）会通过 `editormcp.InstallWithServers` 自动同步到项目的 `.mcp.json` 与 `.codex/config.toml`，供你自己启动的智能体使用。编辑器从输入框启动 Claude Code 或 Codex 时，会以内联方式传入编辑器服务器与这些服务器，并忽略项目的 `.mcp.json`、`.codex/config.toml`、项目设置与钩子（见编辑器指南中的“本地智能体启动策略”）。

`scene_edit` 接受的编辑，每项是一个带 `op` 的对象：

| `op` | 字段 | 编辑器方法 |
| --- | --- | --- |
| `add` | `object`（写法同场景文件）、`layer`、`parent` | `PlaceObject`，有 `parent` 时再 `ReparentObject` |
| `remove` | `id` | `DeleteObject` |
| `move` | `id`、`x`、`y` | `MoveObject` |
| `set` | `id`、`fields` | 对象的各个设置方法：`id`、`name`、`x`、`y`、`z`、`rotation`、`scaleX`、`scaleY`、`alpha`、`originX`、`originY`、`flipX`、`flipY`、`sprite`、`material`、`particles`、`posZ`、`rotX`、`rotY`、`rotZ`、`scaleZ`、`depth`、`mesh`、`model`、`gridMap`、`occluder`、`light`、`camera` |
| `set` | `id`、`component`、`fields` | 对每个字段调用 `SetComponentField` |
| `add_component` | `id`、`component`、`fields` | `AddComponent`，然后 `SetComponentField` |
| `remove_component` | `id`、`component` | `RemoveComponent` |
| `set_property`、`remove_property` | `id`、`key`、`value` | `SetProperty`、`DeleteProperty` |
| `reparent` | `id`、`parent`、`index` | `ReparentObject` |
| `move_to_layer` | `id`、`layer`、`index` | `MoveObjectToLayer` |
| `set_parameter` | `id`（编辑继承参数或声明默认值时可省略）、`name`、`value`（或 `null` 以还原默认值） | `SetInstanceParameter` / `SetSceneParameterDefault` |
| `promote_parameter` | `id`、`component`?、`property`?、`field`、`name`?、`description`? | `PromoteFieldToParameter` |

`add` 的对象由场景格式自己的读取器配合编辑器的组件注册表读取，因此会像打开文件时那样被拒绝。一次调用中只要有一项编辑被编辑器拒绝，所有编辑都不生效：场景、其撤销历史和磁盘上的文件都保持原样，工具错误会写出文件、编辑序号、对象、组件和字段以及修正方法，例如 `scene_edit: scenes/room.scene.yaml: edit 2 (set) on object "hero" component "body" field "sped": unknown field (registered: friction, layer, solid, speed); use a component and fields the project registers, as the message lists them. Nothing was changed.` 结构化结果以 `editormcp.EditError` 的形式包含同样的信息。

编辑生效后，`scene_edit` 在 `changes` 中为每个 `set`、`move`、`add_component`、`set_property` 或 `remove_property` 编辑涉及的字段报告一条 `editormcp.FieldChange`，并为 `add`、`remove`、`remove_component`、`reparent` 和 `move_to_layer` 报告结构变更，按编辑顺序排列，同一编辑内按字段名排序；`object_set_field` 在 `change` 中报告它设置的那一个字段，并在顶层报告 `changed`。每条记录给出 `object`（编辑前的 ID）、`component` 或 `property`、`field`，以及从解析后的场景读回的编辑前值 `before` 与编辑后值 `after`（JSON 形式，键名与场景文件一致，字段或属性不存在时为 `null`），还有 `changed`：编辑没有改变值时为 false。结构变更使用 `object`、`component`、`parent` 或 `layer` 字段说明记录的过渡。对象来自实例化的场景或当前场景继承的基础场景时，`override` 给出 `origin`（`instanced` 或 `inherited`）、定义该对象的场景 `scene`、引入它的实例 `instance`，以及值所记录到的覆盖键 `key`，这也说明了源场景自己的文件为何没有改变。目前这两个工具只编辑当前场景自己定义的对象，会拒绝实例化或继承对象的 ID，因此在它们接受这类 ID 之前不会出现 `override`。

在智能体回合进行期间（从 `turn_start` 到 `turn_end`，或从编辑器右侧 Agent 面板发起请求），智能体通过 `scene_edit`、`object_set_field` 与 `file_edit` 对场景、预制体、数据表、`game.yaml` 与动画片段所做的全部编辑都会暂存在内存中并归入同一个待确认回合，绝不提前写盘。编辑器通过把每个被改动文件与回合前状态做结构化对比来派生变更（并保留工具调用附带的 `why` 说明），允许用户在待确认期间按单条变更或按整个文件随时还原与恢复；用户点击 **Keep** 时把剩余改动跨全部文件提交为一条标记为 `AuthorAgent` 的撤销步骤，点击 **Revert** 时把每个文件按字节恢复到回合前状态。`turn_status` 会如实报告派生变更以及用户已还原的条目；按设计不存在可由智能体调用的保留或还原回合 MCP 工具。在回合之外，每次 `scene_edit` 或 `object_set_field` 仍是打开场景上的单个普通撤销步骤。

#### 编辑目标

选区是上下文，绝不是写入目标：用户与智能体共用同一个编辑器，智能体工作期间用户的一次点击不能把它的写入改投到别的对象上。`object_set_field`、`object_duplicate`、`object_group`、`object_move_under` 与 `object_visibility` 在为并行任务持有对象之前只解析一次要编辑的对象，持有、写入与报告的都是这同一组对象：

- 给出 `id`（或 `ids`）时，编辑所指定的对象。
- 省略时，若处于打开的智能体回合中（`⌘L`、智能体面板、发送后的排队请求、后台任务或自动化运行），编辑该请求在发送或排队时固定下来的对象，即 `agent_turn_get` 返回的 `selectionIds`，与当前选中了什么无关。后台任务与自动化各自通过任务会话（`NSGO_EDITOR_TASK_ID`）解析自身的固定回合，不会覆盖前台回合。只编辑一个对象的工具遇到固定了多个对象的请求会拒绝，并要求传入 `id`。
- 省略时，若不在回合中，返回修复建议为 `pass id; selection_get shows the selected object` 的 `EditError`，不做任何改动；若回合的请求没有固定任何对象，修复建议改为指向 `agent_turn_get`。
- 固定的对象已不在打开的场景中时，以问题 `the object the request was about was removed or renamed` 拒绝，并建议用 `scene_read` 重新读取场景，与未知 `id` 的错误不同。

`object_paste_yaml` 以同样的方式在持有图层（`layer:<name>`）之前只解析一次目标图层，持有、粘贴与报告（`layer`）的都是这同一个图层：

- 给出 `layer` 时，粘贴到所指定的图层。
- 省略时，若处于打开的智能体回合中且请求固定了对象，粘贴到这些对象所在的图层，与当前选中了什么、哪个图层处于激活状态无关。固定的对象分布在多个图层时会拒绝，并要求传入 `layer`；固定的对象已不在打开的场景中时，以同样的 removed-or-renamed 问题拒绝。
- 否则，若复制得到的场景 YAML（即 `object_copy_yaml` 写出的格式）指明的图层存在于打开的场景中，粘贴到该图层。
- 否则，返回修复建议为 `pass layer; scene_read lists the layers` 的 `EditError`，不做任何改动。绝不回退到选中对象所在的图层或激活图层。

只读的 `object_locate_yaml`、`object_copy_yaml` 与 `object_find_usages` 仍默认使用选中对象，因为它们不会写错地方。

#### 过期写入与重试

智能体依据一段时间前读到的内容写入，客户端也可能重试一个没收到回复的调用。`scene_edit` 和 `object_set_field` 为此接受两个可选参数，不带它们的调用行为不变：

- `baseVersion` 是 `scene_read`（`version`）、`selection_get`（`sceneVersion`）或上一次写入（`version`）报告的打开场景版本：按编辑器保存时的场景内容计算的短哈希，因此选择对象、平移或缩放视图不会改变它，而对场景的任何编辑都会。场景版本不同时，调用会被拒绝，返回问题以 `changed since you read it` 开头并写明当前版本的 `EditError`，且什么都不会应用：场景、撤销历史和文件都保持原样。请重新读取场景，再用新版本重试。`scene_edit` 的 `file` 指向打开场景以外的文件时不接受 `baseVersion`。
- `requestId` 是客户端为一次写入选定的键。以相同 `requestId` 和完全相同的参数重复调用，会返回第一次调用的结果而不再次应用，即使此时其 `baseVersion` 已经过期；相同 `requestId` 搭配不同参数会被拒绝，第一次调用仍在执行时也会被拒绝。失败的调用不保留任何记录，修正后的调用可以沿用它的 `requestId`。服务器运行期间保留最近 256 次此类调用的结果。

当编辑器的自动保存处于失败状态时（例如目标目录只读或磁盘已满），`editormcp` 返回的每次工具结果都会追加一条警告，说明当前更改尚未写入磁盘并附上失败原因（同时在 `_meta` 中附带 `nsgo.dev/editsNotOnDisk`、`nsgo.dev/saveError`、`nsgo.dev/saveWarning`，并在 `Result` / `AutomationResult` 中填充 `SaveWarning`），直到保存成功为止，避免智能体基于未落盘的编辑继续构建。

### 变更流

服务器暴露六个资源：`editor://scene`（编辑器当前持有的打开场景 YAML）、`editor://selection`（`selection_get` 报告的选择内容 JSON）、`editor://agent/turn`（通过 `⌘L` 就地提问框或智能体面板发起的最新请求，包含 `selectionIds`、`scenePath`、`sceneYaml` 与 `skipPlan` 的 JSON 载荷，以及捕获的 `image/png` 视口二进制图像）、`editor://brief`（当前项目的 `brief.yaml` 规范 YAML）、`editor://rules`（当前项目的 `AGENTS.md` 纯 Markdown）以及 `editor://context`（与 `project_context` 一致的综合 JSON 项目上下文），另有[有版本的智能体技能资源](#有版本的智能体技能资源)中所述的技能文件。订阅它们的客户端会在每次变化时收到通知，通知的 `_meta` 说明是谁做的改动：工具调用为 `"nsgo.dev/by": "agent"`，编辑器自身的控件为 `"person"`，编辑器的修订号在 `"nsgo.dev/revision"` 下（`editor://agent/turn` 通知还会附带 `"nsgo.dev/turnId"` 与 `"nsgo.dev/skipPlan"`）。一连串变化可能合并为一条通知。

### 添加工具

工具是一个注册表，编辑器的其他部分通过 `Server.AddTool` 加入，使每个带按钮或快捷键的操作都有对应的工具。`Tool` 有名称、描述、参数的 JSON Schema、`Action`（`ActionRead`、`ActionEdit`、`ActionCreate`、`ActionDelete`、`ActionRun` 或 `ActionCode`，编辑器的权限规则据此判断）、可选的 `Target` 目标解析函数以及处理函数。处理函数运行在服务器的某个 goroutine 上，通过 `Call.Editor` 访问编辑器：它把一个函数交给编辑器的 goroutine 执行并等待完成，因此工具可以等待别处的工作，也可以返回图片。工具列表变化时会通知客户端。

编辑器插件也可以在不导入 `editormcp` 的情况下自动贡献工具：在 `editor.Plugin` 上声明 `AgentTools`（`editor.AgentTool`）、`ContextActions`（`editor.ContextAction`）或在 `PluginCommand` 上设置 `Action`（`editor.AgentAction`，详见[编辑器插件](editor.md#编辑器插件492898)）。每个 `editormcp.Server` 都会订阅编辑器的插件启停生命周期，自动以 `plugin.<plugin>.<name>` 增删启用插件的工具（并在 `Server.RegisterAutomation` 中使用按插件隔离的子作用域），应用与内置工具相同的 **Settings › Tools** 开关（`AgentDelete` 默认关闭）和 `permissions.yaml` 权限规则。

### 权限规则强制执行

在执行任何修改类或运行类工具调用（除 `ActionRead` 之外的所有操作）之前，`editormcp.Server` 都会依据当前项目的 `permissions.yaml`（`editor.PermissionsFile`，文件不存在时默认使用 `Balanced` 方案）自上而下按**首条匹配生效**原则进行判定：

- **`allow`（允许）**：立即执行工具。
- **`ask`（询问）**：若配置了 `Options.OnPermissionAsk` 则调用回调，否则在 `Editor` 上记录待处理请求（`PendingPermissionRequests`）并直接返回带 `decision: "ask"` 的结构化 `*editormcp.PermissionError`，不会执行工具。选择**始终允许**（`PermissionAnswerAllowAlways` / `Editor.ApproveAlwaysPermission`）会在匹配规则之前插入一条 `allow` 规则、保存到 `permissions.yaml`，并显示带 **查看（Show）** 和 **撤销（Undo）** 按钮的 `"Always permission rule saved"` 提示条。
- **`deny`（拒绝）**：在 `Editor` 上记录已拦截步骤（`BlockedPermissions`），返回写明具体规则序号、规则摘要、方案名称及设置跳转路径（如 `"Settings › Permissions · rule 7 of 7"`）的结构化 `*editormcp.PermissionError`，绝不调用底层工具处理函数。

权限强制执行采用默认安全拒绝（fail-closed）原则：`Server.AddTool` 拒绝空白或未识别的 `Action`；当 `permissions.yaml` 解析失败时拒绝所有修改类与运行类调用直至修复；文件路径目标在规则匹配前会相对项目根规范化并解析符号链接（拒绝绝对路径、`..` 越界与符号链接逃逸，并在 macOS/Windows 上按大小写不敏感匹配）；多目标工具（`refactor_rename` 同时校验 `from`、目标路径 `to` 及 `apply: true` 时被改写的引用文件；`merge_finish` 同时校验场景编辑与 `git merge` 运行）按最严格结论（`deny > ask > allow`）生效。

权限规则仅约束编辑器的 MCP 服务器工具；外部智能体直接修改磁盘文件仍会通过编辑器的磁盘监视器提示。

```go
s := editormcp.New(ed, editormcp.Options{Run: cx.Post})
_ = s.AddTool(editormcp.Tool{
	Name:   "scene_name",
	Action: editormcp.ActionRead,
	Handler: func(ctx context.Context, c *editormcp.Call) (*editormcp.Result, error) {
		var name string
		err := c.Editor(ctx, func(ed *editor.Editor) error { name = ed.Doc.Name; return nil })
		return &editormcp.Result{Text: name}, err
	},
})
_ = s.Open()
```

`Options.Run` 把函数交给编辑器的 goroutine（窗口中的编辑器用 `cx.Post`）；不设置时，服务器会通过编辑器统一的无窗口执行器（`Editor.PostOrRunHeadless`）串行调度工具调用与会话通知，与 `Editor.Post`、`Editor.RunHeadless` 共享同一归属并在 `Editor.AttachScope` 时排空，适用于没有窗口驱动的编辑器。在服务器运行期间，测试或脚本若直接操作同一个无 `Scope` 的 `Editor`，必须将编辑器调用包裹在 `Editor.RunHeadless` 中。`Server.Connect` 在任意 MCP 传输上提供一个会话，测试中可配合 `mcp.NewInMemoryTransports` 使用。

### 为什么有自己的服务器

NSGo 的 `automation` 只在 `nsgo dev -automation` 和测试构建中注册应用工具，而 `nsgo mcp` 只能连接 `nsgo dev -automation` 运行的应用；编辑器是普通构建。应用工具的处理函数还会在图 goroutine 上同步运行（nsgo-dev/nsgo#2342），无法在不卡住编辑器的情况下等待项目检查，并且只能返回 JSON，截图只能以 base64 文本而不是图片的形式到达智能体（nsgo-dev/nsgo#2343）。编辑器的服务器使用官方 MCP Go SDK（NSGo 自己的 `nsgo mcp` 也基于它），因此工具可以在编辑器 goroutine 之外等待，`viewport_image` 返回真正的图片。对于在 `go tool nsgo dev -automation` 下运行的编辑器，`Server.RegisterAutomation` 仍会把同样的工具提供给 `nsgo mcp`，每个工具在图 goroutine 上从头运行到尾，返回 PNG 为 base64 的 `AutomationResult`。

## 编辑器 MCP 的仅限用户规则与提议删除（#1015）

在 `pkg/editor/editormcp` 中，编辑器 MCP 服务器在任何权限配置档（`Cautious`、`Balanced`、`Autonomous`）下都会强制执行两条不可绕过的信任边界：

- **仅限用户硬拒绝（`*editormcp.YouOnlyError`）**：所有非只读工具调用（包括内置工具和通过 `Server.AddTool` 注册的自定义工具）在执行处理器之前都会校验显式参数路径、派生目标（含无扩展名 `refactor_rename` 与 `release_notes_draft`）以及当前打开的文档路径，若指向 `permissions.yaml`、`.nsgo/permissions.yaml`、`tools.yaml`、`mcp.yaml`、`models.yaml`、`usage.yaml` 或 `Editor.SettingsPath`，一律拒绝。
- **`permissions_draft`**：提交一份仅限用户权限草案卡片（`Editor.SubmitPermissionsDraft`），默认不勾选任何规则，绝不直接写入 `permissions.yaml`，必须由用户手动勾选并点击应用。
- **`game_delete_file`**：直接拒绝仅限用户文件、符号链接、`.git/**`、`game.yaml`、已打开的场景标签页以及大于 1 MiB 的文件；对普通项目文件，只在审查面板中提议删除并展示行数与场景引用情况（`Editor.ProposeFileDeletion`），绝不直接删除磁盘文件。**全部保留**不会删除待确认文件；经用户确认删除后可通过 `⌘Z` 从检查点逐字节恢复。

## 编辑器 MCP 的实时 Play 工具（#1743）

`pkg/editor/editormcp` 现已注册并实现七个实时 Play 工具（`ToolPlayStart`、`ToolPlayStop`、`ToolPlayStep`、`ToolPlayInput`、`ToolPlayState`、`ToolPlayFrame` 与 `ToolOutputRead`），底层由每次 Play 会话自动构建的进程内 `mcp.Bridge` 提供支持：

- `play_start`（`paused`、`seed`、`replay_file`）、`play_stop`、`play_step`（`count` 范围为 `1..3600`）与 `play_input`（`action`、`event` 为 `press`/`release`/`tap`/`axis`/`pointer`、`value` 在 `[-1, 1]`、`x`、`y`、`space`、`button`）均以 `editor.PermissionActionRun` 检查 `editor.PermissionRunPlaytests` 权限。当进行中或保留状态的回合持有当前活动场景之外的未保存暂存修改（或其他打开文档标签页有未保存修改）时，`play_start` 与 `play_stop` 会拒绝执行，避免 Play 与未落盘修改静默偏离。
- 用户本人的 Play 输入（`Editor.PlayInputSource`）始终优先于智能体 `play_input`：合成输入源一旦检测到用户操作就会抑制并重置智能体持有的按键与轴值；在没有更高优先级任务角标（`Failed`、`Waiting`、`ReadyToReview`）时，Play 模式角标会显示 `"agent playing"`。
- `play_state` 沿用 `game_entities_list` 的 `component`、`layer`、`name`、`tag`、`parent`、`offset`、`limit` 过滤语义并返回 `game_loop_status` 指标；`play_frame` 渲染 Play 视口 PNG，支持 2D 模式下的 `viewport_overlays` 并遵守 `PrivacyViewportImages`；`output_read` 提供单调游标分页与 `level`（`all`、`info`、`error`）过滤及最近一次 `PanicReport`。全部七个工具均受 `PrivacySceneAndData` 隐私开关约束。

## MCP Apps 小组件

当客户端在 `initialize` 能力中通过 `io.modelcontextprotocol/ui` 扩展声明 `text/html;profile=mcp-app` 时，编辑器 MCP 服务器会列出自包含的 `ui://nsgo-game/playtest-report` 和 `ui://nsgo-game/viewport` 资源，以及按结果生成的 `ui://nsgo-game/{+widget}` 资源模板。成功的 `game_playtest`、`playtest_report` 与 `viewport_image` 结果会在 `_meta.ui.resourceUri` 中带上含唯一查询参数的 URI，使主机能把小组件对应到产生它的结果。其他工具继续原样返回普通文本和结构化结果。不支持该能力的客户端看不到这些资源或模板、也无法读取，收到的文本、结构化结果和图像内容与以前相同。`go tool game mcp` 只把这一扩展从它的客户端转发给编辑器。小组件 HTML 不运行脚本、不建立网络连接，只允许内联样式以及 `data:` 和 `blob:` 图像；数据仍在工具结果的文本、结构化内容和图像中。视口隐私设置照常生效：视口图像不允许离开本机时，`viewport_image` 会被拒绝，其结果不指向任何小组件。

## 有版本的智能体技能资源

编辑器服务器和 `go tool game mcp` 代理还会提供其二进制内置的 `nsgo-game` 智能体技能，每个文件一个 `text/markdown` 资源：`skill://nsgo-game/SKILL.md` 与 `skill://nsgo-game/references/<file>`（`packages.md`、`cli-and-formats.md`、`gates.md` 与 `mcp-tools.md`）。代理从自身内置的副本读取，因此在编辑器打开项目之前也能读取。由于它们来自响应工具调用的同一个二进制，描述的就是该版本的工具，并优先于通过 `bunx skills add` 安装的较旧副本。无法读取资源的客户端可调用只读工具 `skill_get`，传入 `file` 和 `section` 中按原文书写的标题。

内置文件清单是确定性的，编辑器与代理共享同一份清单。每个列出的 URI 都带有 `text/markdown` 元数据，并读取该二进制内嵌的原始字节；`skill://nsgo-game/` 之外的路径会被拒绝。

## 发布 MCP 自检

`go tool game mcp selftest -project <dir>` 会以私有的端点目录在项目上启动无范围编辑器，在同一进程中对它运行 `game mcp` 代理，并通过内存中的 MCP 客户端驱动它，因此不需要显示器、网络或模型服务商。它检查每个文档中的工具都已列出（`game_check`、`game_playtest`、`playtest_define`、`scene_edit`、`scene_read`、`selection_get`、`states_test`、`states_write`、`tileset_edit`、`tileset_read` 与 `viewport_image`），调用 `game_check` 和 `scene_read`，完成一次 `scene_edit` 往返（添加一个对象、读回、撤销、再读回未改变的场景），要求 `viewport_image` 返回可解码且非空的 PNG，并在项目有 `playtest.yaml` 时运行一次单局 `game_playtest`。任一检查失败时命令以非零状态退出。`-output` 选择报告路径（默认 `release-check.yaml`），viewport PNG 写在其旁边，名为 `release-check-viewport.png`。

报告是 YAML，包含 `version: 1`、`tag`（运行的 `game` 的模块版本，或 `devel`）、`os`、`template`（项目目录名）、`passed` 和有序的 `checks`。每项检查包含 `name`、`status`（`pass`、`fail`，或缺少场景检查所需的可用场景时的 `skip`）、`duration_ms`，失败时还有 `error`。失败时同样写出报告，包括项目发现和端点设置失败；读回时拒绝未知字段，解码后重新编码得到相同字节。

失败时，命令会把已记录的 MCP 请求和响应写入 `release-check-mcp.txt`，并运行 `game check`，将检查输出和退出状态写入 `release-check-game-check.txt`。这两个文件与 YAML 报告位于同一目录。发布完成后，工作流用已发布的 `game new` 从每个模板创建项目，运行已发布的自检并上传可用的证据文件。
