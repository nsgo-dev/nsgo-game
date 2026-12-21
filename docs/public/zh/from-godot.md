---
title: 从 Godot 迁移
description: 找到 Godot 场景、节点、信号和资源的对应物。
group: 从其他引擎迁移
order: 193
---

把 Godot 4 的场景、节点、资源、信号、输入映射、物理和导出逐一对应到这个游戏层，并给出讲解每一项的页面。

最大的区别在于游戏写在哪里。在 Godot 里，你在编辑器中搭场景，再给节点挂 GDScript；在这里，游戏是 NSGo 组件里的 Go 代码，场景、预制体和设置都是 YAML 文本文件，可以手写，也可以由[编辑器](editor.md)保存。Godot 把场景和资源存成文本（`.tscn`、`.tres`）的习惯在这里延续：你写的每个文件都是能在评审中阅读和比对差异的文本。

## 速览

| Godot | 这里 | 指南 |
| --- | --- | --- |
| `_physics_process(delta)`、每秒物理帧数 | 固定 `dt` 的 `gameloop.Loop.Update(dt)`、`Loop.Rate` | [Loop](loop.md) |
| `_process(delta)` | `gameloop.Loop.Draw(alpha)` 及它触发重绘的 `core.Canvas` | [Loop](loop.md) |
| `Node.process_mode`（`PAUSABLE`、`WHEN_PAUSED`、`ALWAYS`、`DISABLED`）、`Engine.time_scale`、`create_timer(..., process_always, ignore_time_scale)` | `Loop.PausedUpdate` / `Loop.RealUpdate`、`Loop.TimeScale`、`entities.Mode`（`ProcessPausable`、`ProcessWhenPaused`、`ProcessAlways`）、`Scheduler.StepPaused`、`Scheduler.SetEnabled`，以及带 `UpdateReal` 的 `flow.Timers.AfterOn(flow.ClockReal, ...)` | [Loop](loop.md#暂停时或忽略时间缩放的更新pausedupdaterealupdate)、[实体](entities.md#系统与更新顺序)、[flow](flow.md#游戏时钟与真实时钟-timers) |
| `.tscn` 场景、`PackedScene` | YAML 场景文档（`sceneformat`），构建为图层 | [编辑器与场景格式](editor.md) |
| `@export var target: Node`、`@export var scene: PackedScene`、`@export var res: Resource`、`@export var tint: Color` | 类型化 `sceneformat.Field` 种类（`FieldObject`、`FieldScene`、带 `ResourceKind` 的 `FieldResource`、`FieldColor`）：由 `game check` 校验，由 `refs` 与编辑器在重命名/移动时自动重写，并在运行时解析为 `ObjectRef`（生成时附带 `entities.Entity`）与 CSS 颜色字符串 | [编辑器与场景格式](editor.md#组件类型) |
| `get_tree().change_scene_to_file()` | 带过渡效果的 `scene.Manager.Switch` | [scene](scene.md) |
| `Node2D` 树、`CanvasLayer` | 世界空间或屏幕空间的 `scene.Scene` 图层（支持 `Tint`、`Opacity`、`Scale`、`Rotation`、`AutoscrollX`/`AutoscrollY` 与 `VisibilityLayers`） | [scene](scene.md) |
| `CanvasItem.modulate`、`self_modulate`、`visible`、`visibility_layer`、`CanvasModulate`、`Viewport.canvas_cull_mask`、`Parallax2D.autoscroll` | 场景 `modulate`、对象 `modulate`/`selfModulate`/`visible`/`visibilityLayers`（`BuiltObject.WorldModulate`、`WorldVisible`）、图层 `tint`/`opacity`/`autoscrollX`/`autoscrollY`/`scale`/`rotation`/`visibilityLayers`、`Scene.Tint`/`CullMask` 以及 `SplitViewport.CullMask` | [scene](scene.md)、[编辑器与场景格式](editor.md) |
| `TileSetScenesCollectionSource`、备选瓦片（`TileData` 翻转/着色/z_index/y_sort_origin/texture_origin）、自定义数据层 | 版本 2 YAML 图块集的 `scenes`（`Build` 时实例化为 `<layer>/<col>_<row>` 子对象并由 `Tilemap.SetTile` 同步增删）、瓦片 `alternatives`（`12a1` 单元格后缀，支持翻转、`tint`、`z`、`ySortOriginY`、`textureOriginX`/`Y`）以及类型化 `customData`（`int`/`float`/`bool`/`string`，支持 `enum`/`default`） | [tilemap](tilemap.md#yaml-图块集)、[编辑器与场景格式](editor.md) |
| `PointLight2D`、`DirectionalLight2D`、`LightOccluder2D`、`CanvasItem.light_mask`、`range_item_cull_mask`、`shadow_color`、`shadow_filter`、`CanvasTexture.normal_texture` | `lights2d.Scene`（默认 `Overlay`，可选 `Multiply` 光照缓冲）、`Light`（`Texture`、`TextureScale`、`Blend`、`ShadowColor`、`ShadowSoftness`、`Height`、`ItemMask`、`ShadowMask`）、`DirectionalLight`、`Occluder.LightMask`、`scene.Layer.LightMask` / `Scene.DrawLit`、GPU Kage `NormalMapShader` / `NormalSprite`，以及内置 `light2d` v2 / `occluder2d` 场景组件 | [lights2d](lights2d.md)、[编辑器与场景格式](editor.md) |
| `Line2D` | `sprite.Line`（或内置 `line2d` 场景组件），支持宽度曲线、渐变色、平铺/拉伸纹理、折角、端帽与闭合回路 | [sprite](sprite.md#纹理折线与多边形) |
| `Polygon2D` | `sprite.Polygon`（或内置 `polygon2d` 场景组件），支持凹多边形耳切三角化、逐顶点颜色、显式或平移/旋转/缩放平铺 UV 以及反转填充 | [sprite](sprite.md#纹理折线与多边形) |
| `Camera2D`（拖拽边距、偏移、平滑、`ignore_rotation`、`limit_smoothed`、震动） | `tilemap.Camera` + `tilemap.CameraRig`（`Offset`、`DeadZone`/`DragMargins`、`LookAhead`、`PositionSpeed`、`RotationSpeed`、`ZoomSpeed`、`LimitSpeed`、`FollowRotation`、`AddTrauma`）与场景 YAML 中的 `camera.follow` / `camera.shake` | [tilemap](tilemap.md#跟随支架camerarig)、[scene](scene.md) |
| `VisibleOnScreenNotifier2D`、`VisibleOnScreenEnabler2D` | 场景对象的内置 `on_screen` 组件（`entered`/`exited` 事件与 `pause` 列表），或 Go 中的 `scene.ScreenNotifier` | [scene](scene.md#场景文件中的在屏通知器) |
| `VisibleOnScreenNotifier3D`、`GeometryInstance3D`（`cast_shadow`、`layers`、`visibility_range_*`、`extra_cull_margin`）、`Light3D.light_cull_mask` | `scene3d.VisibleOnScreenNotifier3D`、`render3d.VisibilityTracker` / `Queue.Visible`、`DrawItem.Shadow` / `Layer` / `Visibility` / `ExtraCullMargin`、`LightMask` / `ShadowMask`，以及场景 v4 的 `castShadow` / `layers` / `visibilityRange` / `lightMask` / `shadowMask` | [3D 渲染](render3d.md#逐对象阴影模式光源剔除掩码可见范围与在屏追踪)、[scene3d](scene3d.md#3d-在屏可见性通知器visibleonscreennotifier3d)、[scenemodel](scenemodel.md) |
| `Node3D` 树、分组 | `scene3d.Node` 树（`FindByTag`、`FindByName`）；场景对象 `groups`（`BuiltScene.InGroup`、`World.InGroup`/`FirstInGroup`/`AddToGroup`/`RemoveFromGroup`，以及 `BuildNodes3D` 自动设置的节点标签） | [scene3d](scene3d.md)、[实体](entities.md#分组)、[编辑器与场景格式](editor.md) |
| `get_node("Body/Sprite")`、`move_child`、`get_index`、`is_ancestor_of` | `BuiltObject.Find("body/sprite")`（或 `"Body/Sprite"`）、`Hierarchy2D.MoveChild`、`Index`、`EachDescendant` 与 `IsAncestor` | [实体](entities.md#2d-变换层级)、[编辑器与场景格式](editor.md) |
| `CSGCombiner3D`、`CSGBox3D`、`CSGSphere3D`、`CSGCylinder3D`、`CSGTorus3D`、`CSGPolygon3D`、`CSGMesh3D` | `pkg/world3d/csg` 布尔运算与多边形 Depth/Spin/Path 挤出，由 `scenemodel.Build` 按子树哈希缓存并生成 `TriMeshCollider`，支持 `go tool game bake csg` 烘焙为 `.glb` | [3D 世界](world3d.md#csg-灰盒建模world3dcsg) |
| `LightmapGI`、`LightmapGIData` | `game bake lightmaps <scene.yaml>`（`pkg/render3d/lightbake`）、`*.lightmaps.yaml` 附属文件、对象 `lightmap: {static, texelScale}`、光源 `bake: static\|dynamic\|off` 与 `scenemodel` PBR 光照贴图渲染 | [3D 渲染](render3d.md) |
| `Control`、`TextureProgressBar` | [gameui](gameui.md) 控件；`gameui.Custom` 包装外部 `CustomWidget` 实现，`gameui.CustomContainer` 构建自定义多子控件布局，`gameui.ImageProgress` 用 under/progress/over 三层图像按方向或径向填充进度 | [gameui](gameui.md) |
| `Control.mouse_filter`（`MOUSE_FILTER_STOP`、`PASS`、`IGNORE`） | 每个 `gameui` 控件上的 `PointerFilter`（`PointerDefault`、`PointerStop`、`PointerPass`、`PointerIgnore`；带显式背景的 `Panel` 默认 `PointerStop`）、`EffectivePointerFilter`、`ResolvePointerFilter`，以及 `*.screen.yaml` 每个节点的 `pointerFilter` | [gameui](gameui.md#指针过滤器提示框与拖放) |
| `Control.tooltip_text`、`_make_custom_tooltip()` | 每个 `gameui` 控件上的 `TooltipText`（带主题的默认提示框）与 `Tooltip`（`Content func() Widget`、`Delay`、`TooltipFollowPointer` / `TooltipAnchorWidget`、`Offset`），限制在 `Root.SafeArea` / `SafeInsets` 内并绘制在非模态 `Layers.TooltipLayer` 上，支持桌面悬停、触控长按与手柄聚焦，以及 `*.screen.yaml` 每个节点的 `tooltipKey` | [gameui](gameui.md#指针过滤器提示框与拖放) |
| `Control._get_drag_data()`、`_can_drop_data()`、`_drop_data()`、`set_drag_preview()` | 每个 `gameui` 控件上的 `Drag`（`*gameui.DragSource`，含 `Data`/`DataFunc`、`Slop`、`Preview`、`ReturnDuration` 与生命周期回调）和 `Drop`（`*gameui.DropTarget`，含 `Accept`、`OnDrop`），配合 `WidgetState.DropHover` 高亮、取消返回动画及手柄 `NavConfirm` 拾取放置模式 | [gameui](gameui.md#指针过滤器提示框与拖放) |
| `Theme`、主题类型变体 | `gameui.Theme.Styles`：按控件类型和状态的 `WidgetStyle`，以及由控件 `Variation` 选用的具名变体；`Panel.Theme` 作用于子树；`theme` 资源文件中的 `styleBoxes`、`types` 与 `variations`；对应 `grabber`、`slider`、`fill`、`checked`、`scroll` 等主题项的 `parts`；屏幕文件的 `theme` 与节点的 `variation` | [gameui](gameui.md#主题样式) |
| `StyleBoxFlat`、`StyleBoxTexture`、`StyleBoxLine` | `gameui.StyleBox` 的 `StyleBoxFlat`（逐边边框、逐角圆角、投影、外扩边距）、`StyleBoxImage`（一个 `NineSlice`）或 `StyleBoxLine` | [gameui](gameui.md#主题样式) |
| `GridContainer`、`FlowContainer`、`AspectRatioContainer`、`ScrollContainer`、`TabContainer` | Go 中的 `gameui.Grid`、`gameui.Flow`、`gameui.AspectBox`、`gameui.Scroll`、`gameui.Tabs`，或 `*.screen.yaml` 中的 `grid`、`flow`、`aspect_box`、`scroll`、`tabs` 节点 | [gameui](gameui.md#网格流式宽高比滚动与选项卡容器) |
| `OptionButton` | `gameui.Dropdown`，显示当前选中的 `MenuItem`（图标与文字），并在 `Layers` 上打开适配安全区的弹窗或手机端 `MenuSheet`，支持键盘、手柄、指针与触控 | [gameui](gameui.md#下拉与弹出菜单) |
| `PopupMenu` | 通过 `Layers.OpenMenu`（`MenuAt`、`MenuAtPoint`、`MenuSheet`）或控件 `OnContextMenu`（右键 / 触控长按）打开的 `gameui.Menu`，支持图标、分隔线、禁用项、复选框、单选框、首字母定位与嵌套子菜单 | [gameui](gameui.md#下拉与弹出菜单) |
| `MenuButton` | 锚定在按钮上打开附带 `gameui.Menu` 弹窗的 `gameui.MenuButton` | [gameui](gameui.md#下拉与弹出菜单) |
| `LineEdit` | 由 `Root.AttachInput` 挂载隐藏原生 NSGo 输入框驱动的 `gameui.TextField`（以及 `*.screen.yaml` 中的 `text_field`），支持输入法组合、`MaxLength`、`Filter`、`Secret`、撤销、剪贴板与 `OnScreenKeyboard` | [gameui](gameui.md#文本框输入法剪贴板与屏幕键盘) |
| `TextEdit` | 复用同一套 `Root.AttachInput` 原生输入桥的多行 `gameui.TextArea` | [gameui](gameui.md#文本框输入法剪贴板与屏幕键盘) |
| `LabelSettings` | 通过 `resource.Library.LabelStyle` 共享的 `resource.LabelStyle`（`type: labelStyle` YAML 资源），将字体、字号、颜色与 `text.TextEffects`（描边、投影、下划线、删除线）应用到标签和平台文本 | [resource](resources.md#labelstyle)、[text](text.md#文本效果) |
| `DisplayServer` 剪贴板、虚拟键盘与输入法位置（`clipboard_get`/`set`、`virtual_keyboard_show`/`hide`/`get_height`、`window_set_ime_position`） | `core.Scope.ReadClipboard`/`SetClipboard`/`ReadClipboardItems`/`WriteClipboardItems`/`DismissKeyboard`、`core.Env.KeyboardHeight`，以及 `gameui.Root.AttachInput`（`IMEBounds`、`KeyboardOffset`、`DismissKeyboard`、`OnScreenKeyboard`） | [gameui](gameui.md#文本框输入法剪贴板与屏幕键盘) |
| `Decal`、`GPUParticles3D`、`Sprite3D`、`Label3D`、`Path3D` | 场景对象的 `decal`、`particles3d`、`sprite3d`、`label3d` 与 `path3d` 记录 | [3D 场景](scene3d.md) |
| `GPUParticles3D` | `particles.Emitter3D` + `GPUParticles3D`（公告板与翻页图集）、`GPUMeshParticles3D` / `render3d.UploadParticleInstances`（任意网格绘制通道）以及 `GPUParticleTrails3D`（丝带或管状拖尾） | [particles](particles.md#3d-gpu-友好粒子) |
| `ParticleProcessMaterial` | `particles.Emitter3DConfig`（`*.particles3d.yaml`）：3D 发射形状（`Points3D`、`EmitFromTriangles` / `render3d.EmitFromMesh`）、`OrbitVelocity`/`RadialAccel`/`TangentialAccel`/`Damping` 曲线、`Colliders`（平面、包围盒、球、SDF、高度场、射线回调）、`Attractors`（球、盒、向量场）、确定性旋度 `Turbulence`、`Flipbook`、`Trail` 与 `SubEmitters`（`atStart`、`atEnd`、`atCollision`、`constant`） | [particles](particles.md#3d-gpu-友好粒子) |
| 在运行时实例化场景（`PackedScene.instantiate()`） | `BuiltScene.Instantiate`（高频稳态生成可用 `BuiltScene.NewInstancePool`）、`entities.Prefab`，或场景对象的 `scene` / `prefab` 字段；3D 可绘制对象用 `scenemodel.BuildPrefab` / `BuildObject` 配合 `Renderer.Add`（自动共享 GPU 网格与纹理） | [场景](scene.md#运行时场景实例化)、[实体](entities.md)、[scenemodel](scenemodel.md#运行时动态添加与移除-3d-对象) |
| `queue_free()`、`call_deferred()`、`_enter_tree()` / `_exit_tree()` | `BuiltScene.Free` / `QueueFree`（在 `Update`/`Step`/`PhysicsScene.Step` 期间自动延后到步末执行）、`world.Commands()`（`Destroy`、`Spawn`、`Defer`、`SetLater`、`RemoveLater`，由 `ApplyCommands` / `Scheduler.Step` / `FlushAfter` 应用）与生命周期钩子（`OnSpawn`、`OnDestroy`、`OnAdd`、`OnRemove`）；3D 场景绘制对象调用 `scenemodel.Renderer.Remove(handle)` 与 `parent.RemoveChild(node)` | [场景](scene.md#运行时场景实例化)、[实体](entities.md#延迟命令)、[scenemodel](scenemodel.md#运行时动态添加与移除-3d-对象) |
| `Sprite3D` | `render3d.Sprite3D` 生成深度测试的 `BillboardBatch` / `GPUBillboardBatch` 实例，支持帧网格、区域或 `sprite.Atlas` 帧、`PixelSize`、居中、偏移、翻转、镂空/预通道/哈希透明、`Shaded`、`NoDepthTest` 与 `FixedSize` | [3D 渲染](render3d.md#深度测试-gpu-公告板sprite3danimatedsprite3d-与-label3d) |
| `AnimatedSprite3D` | `render3d.AnimatedSprite3D` 由 `animclip` 翻页剪辑（`FromFrames`、`FromAsepriteTag`、`FromSpriteAnimation`）驱动 `Sprite3D`，支持 `Play`、`Seek`、`Update` 与 `OnEvent` | [3D 渲染](render3d.md#深度测试-gpu-公告板sprite3danimatedsprite3d-与-label3d) |
| `Label3D` | `render3d.Label3D`、`GPUSDFTextAtlas` 与 `GPUSDFTextBatch`，基于 `text.SDFFont.AppendWorldQuads` 实现深度测试的 SDF/MSDF/MTSDF 3D 文本，支持描边、投影、固定屏幕尺寸与可选 `LightRig` 光照 | [3D 渲染](render3d.md#深度测试-gpu-公告板sprite3danimatedsprite3d-与-label3d)、[text](text.md#3d-世界空间中的文字) |
| `FogVolume` | 仅片元解析实现的 `render3d.FogVolume` + `render3d.FogVolumePass`（支持盒体、椭球、圆柱，带密度、颜色、发光、高度衰减、边缘淡化、Henyey-Greenstein 各向异性与可选平行光阴影光束）以及场景对象 `fogVolume`，无需计算着色器即可运行于 WebGL 2 / GLES 3.0；Godot 的 froxel 体积网格、3D 密度纹理与 GI 注入不在范围内 | [3D 渲染](render3d.md#局部雾体积) |
| `Resource`、`.tres`、`ResourceLoader`（`duplicate(true)`、`resource_local_to_scene`、`load_threaded_request`） | 放进 `resource.Library` 的 YAML 资源文件（用 `Release`/`Retain` 卸载未用文件）、按对象深拷贝的 `resource.Clone`、场景对象的 `localMaterial: true`，以及后台加载进库的 `assets.Group.AddResource` 与 `assets.GroupResource`；图像和声音放在 `resources/` 下 | [resource](resources.md)、[assets](assets.md) |
| `ProceduralSkyMaterial`、`PhysicalSkyMaterial`、天空旋转 | `render3d.ProceduralSky` / `ProceduralSkyHDRCubemap`、`render3d.PhysicalSky` / `PhysicalSkyHDRCubemap` 与 `sceneformat.SkyDoc`；`scenemodel` 会对 gradient、HDR、procedural 与 physical 天空应用 `rotation`，并在构建时按场景的方向光烘焙 `procedural`（`top`/`horizon`/`ground`、`horizonCurve`、太阳圆盘及可选 IBL）与 `physical`（Rayleigh/Mie 散射、默认 IBL）天空 | [3D 渲染](render3d.md#程序化与物理天空)、[scenemodel](scenemodel.md#程序化天空) |
| 环境色彩调整、LUT、自动曝光与 SSR | `render3d.ColorAdjust`（通过 `ParseCubeLUT` / `UploadCubeLUT` 支持 2D 条带与 `.cube` LUT）、`render3d.AutoExposurePass`、`PostStack3D` 中的 `render3d.SSRPass`、`EnvironmentDoc.adjustments`/`autoExposure`/`ssr` 及 `Environment.ForQuality`（`quality.Low` 自动关闭 SSR 与自动曝光） | [3D 渲染](render3d.md#色彩分级lut自动曝光与-ssr) |
| `Environment`、`CameraAttributesPractical`、`Compositor` | 场景文件中的环境 glow/SSAO/AA、相机 `dof`，以及通过 `environment.screenEffects` 使用 `CompositorEffect` vignette | [3D 渲染](render3d.md) |
| 信号、`connect`、`emit` | `flow.Bus` 的 `Subscribe` 与 `Publish`；界面状态用 `core.Signal` | [flow](flow.md) |
| 光源阴影、级联、柔化、淡出与投影纹理 | `sceneformat.LightDoc.shadow`、`fade` 与 `projector` 字段；`render3d.SpotLight.Projector`、`render3d.PointLight.Projector` / `ClusterLight.Projector` sRGB 2D 与立方体投影纹理图集（支持 `.ies` LM-63 光度文件），由 `scenemodel.Renderer` 在阴影与集群聚光灯和点光源上着色 | [3D 渲染](render3d.md#场景光源阴影与投影纹理设置)、[场景模型](scenemodel.md#聚光灯与点光源投影纹理cookie) |
| `ShaderMaterial`、`ShaderInclude`、全局 uniform | `resource.Material.shader`、类型化 `params` 与后续全局着色器参数绑定 | [资源](resources.md)、[3D 渲染](render3d.md) |
| `BaseMaterial3D` 高级效果（`rim`、`backlight`、`anisotropy`） | `resource.Material` 的 `rim`、`backlight` 与 `anisotropy` 字段，由 `scenemodel.Renderer` 及 `render3d.MaterialFeaturesWGSL` / `EvaluatePBR` / `ShadePoint` 着色（`detail`、`height`、`fade`、`alpha hash` 与 `stencil` 仍仅为 `render3d.Material.Features` 上的已校验契约） | [资源](resources.md)、[scenemodel](scenemodel.md)、[3D 渲染](render3d.md) |
| `StandardMaterial3D` 贴图、透明度/剔除/深度模式 | `resource.Material` 的贴图、`alpha`、`cull`、`depth`、`uv` 与 `shading` 字段 | [资源](resources.md) |
| `MultiMesh`、`MultiMeshInstance3D` | `render3d.MultiMesh`、`InstanceBuffer` 与 `GPUMesh.DrawInstanced` | [3D 渲染](render3d.md) |
| `.tscn` 里的 `[connection]` | 场景文件的 `connections`，由 `sceneformat.Connect` 与 `Signals.Emit` 运行，或者像 `CONNECT_DEFERRED` 那样用 `Signals.Enqueue` 与 `Flush` 延后运行；`SpawnConnected` 把它们绑定到实体，`Signals.Listen` 则像 `Signal.connect` 那样在运行时从 Go 订阅 | [编辑器与场景格式](editor.md#连接490) |
| `Timer` 节点、`await` 信号 | Go 里的 `flow.Timers`、`flow.Seq` 与 `flow.Wait`；场景中内置的 `timer` 组件，在 `Signals.Update` 上把 `timeout` 发给场景的连接 | [flow](flow.md)、[编辑器与场景格式](editor.md#内置计时器组件1362) |
| `Tween` | `tween.Tween`、`tween.Timeline` | [tween](tween.md) |
| `Path2D`、`Curve2D`、`PathFollow2D` | `tween.BezierPath`（`NewBezierPath`、`ClosestDistance`、`ClosestPoint`、`EvenPoints`）、`tween.PathFollower`（`HOffset`、`VOffset`、`SeekDistance`），以及由 `BuiltScene.Update` 推进的场景组件 `path2d` 和 `path_follow2d` | [tween](tween.md#曲线贝塞尔路径与路径跟随器)、[编辑器与场景格式](editor.md#内置-2d-路径与跟随组件1372) |
| `RandomNumberGenerator`（`randf`、`randi_range`、`randfn`、`rand_weighted`） | 按用途播种和派生的 `random.Stream`（`Float64`、`IntRange`、`Normal`、`WeightedIndex`） | [确定性](determinism.md) |
| 输入映射、`Input.is_action_just_pressed` | `input.Actions`、`JustPressed` | [input](input.md) |
| `CharacterBody2D.move_and_slide()` | 针对物体、形状、瓦片与静态刚体的 `World.MoveAndSlide` / `MoveAndSlideWith`（纯瓦片可用 `physics.MoveAndSlide`，平台跳跃可用 `platformer.Controller.StepWorld`） | [physics](physics.md)、[platformer](platformer.md) |
| `RigidBody2D`、关节 | `physics.RigidWorld`、`RigidBody`、关节 | [2D 刚体](physics2d-rigid.md) |
| `CharacterBody3D`、`RigidBody3D` | `physics3d.CharacterController`、`physics3d.World` | [physics3d](physics3d.md) |
| `UndoRedo`（`MergeMode`、`max_steps`、`get_version`、保存的版本） | `undo.History` 的 `DoMerge` 与 `EndMerge`、`Limit`、`Version`、`MarkSaved` 与 `Dirty` | [undo](undo.md) |
| `Performance` 监视器、`add_custom_monitor()`、分析器 Monitors 标签页 | `gamedebug.Monitors`（`Overlay.Monitors()`）、内置 `MonitorEntities`/`MonitorParticles`/`MonitorPhysics`/`MonitorPhysics3D`、`netdebug.MonitorNet`、分析器面板 **监视器** 标签页与 MCP `game_perf_monitor` | [gamedebug](gamedebug.md#命名监视器)、[编辑器](editor.md#性能分析器面板与帧耗时条912) |
| `Expression`（`parse`、`execute`） | `expr.Parse` / `expr.ParseVars` 与 `Expr.Eval`，由 `dialogue`、`gamedebug.Console` 与 `datatable` 共用 | [表达式](expr.md) |
| `TranslationServer.format_number`、`get_percent_sign` | `l10n.FormatNumber`、`FormatInteger`、`FormatPercent`、`FormatCompact`、`FormatList`、`FormatDuration` 以及字符串表中的 `{name, style[, option]}` 占位符 | [l10n](l10n.md#区域格式化) |
| `TranslationServer.get_language_name`、`get_locale_name` | `l10n.LanguageName` 与 `l10n.LanguageNameIn`（`gameui.SettingsMenu` 亦用其补全空白的 `SettingsLocale.Label`） | [l10n](l10n.md#区域格式化) |
| CSV / gettext `.po` 翻译导入、`.pot` 模板生成 | `l10n.ExportTablesCSV` / `ImportTablesCSV`、`ExportPO` / `ImportPO` / `ExportPOT`、`go tool game l10n export\|import\|keys` 以及本地化面板的导入/导出预览 | [l10n](l10n.md#csv-与-gettext-popot-交换)、[命令行](cli.md#l10n) |
| 导出预设、导出模板 | `nsgo.yaml` 与 `go tool nsgo build` | [构建与发布](shipping.md) |
| 影片录制模式（`--write-movie`） | `go tool game dev -movie out/ -fps 60` 与 `gamedebug.RecordMovie`（PNG 序列 + `movie.yaml` + 可选 `audio.wav`，交由 `ffmpeg` 编码） | [gamedebug](gamedebug.md#确定性影片帧) |
| `EditorPlugin`、编辑器插件（addon） | 编译进游戏自己的编辑器命令的 `editor.Plugin` | [编辑器插件](editor.md#编辑器插件492898) |

## 场景

Godot 的场景是一棵保存下来的节点树，可以实例化，也可以切换过去。这里把这两件事分开：

- **场景里有什么**由一份带 `version: 1` 的 YAML 文档描述：相机、瓦片地图和按顺序排列的图层，图层里放着对象，每个对象有变换、精灵，以及自由格式的 `components` 和 `properties`（承担导出变量的角色）。`sceneformat.Parse` 读取它并拒绝未知字段；`sceneformat.Build` 把它变成可以直接绘制的图层；`sceneformat.Dependencies`（或 `go tool game deps <scene>`）列出它依赖的全部资源和子场景。见[编辑器与场景格式](editor.md)。
- **运行哪个场景**由 `scene.Manager` 决定，它持有一个 `scene.Controller` 栈。`Switch` 用 `Fade`、`Crossfade` 或 `Wipe` 过渡替换当前场景，`SwitchWhenLoaded` 配合 `assets.Group.AddScene` 和 `assets.LoadingScreen` 完成后台加载与切换（对应 `ResourceLoader.load_threaded_request` + `change_scene_to_packed`），`Reload` 重启当前栈顶控制器（对应 `reload_current_scene`），`Push` 在上面叠一个暂停菜单，`Pop` 返回。见 [scene](scene.md)。

`Controller.Enter` 会收到一个自己的子 `*core.Scope`。在它上面创建的循环、计时器、声音和信号会在场景退出时一并释放，这覆盖了 `_ready`、`_exit_tree` 和 `queue_free` 对场景自身对象所做的事。

自动加载（autoload）写在 `game.yaml` 里：它的 `autoload` 部分列出启动时要加载的场景和资源，并指定主场景，`LoadAutoloads` 会在第一帧之前读取并校验全部文件（见[在游戏中读取](project.md#在游戏中读取)）。其他单例就是普通的 Go 值：在根组件里创建一次，再传给需要它的场景。

## 节点

这里没有一个让所有东西都继承的节点类，按需要选用：

- **2D 绘制**：`scene.Scene` 持有图层；`SpaceWorld` 图层在场景相机下绘制（相当于 `Camera2D` 下的 `Node2D`），`SpaceScreen` 图层在视图空间绘制（相当于 `CanvasLayer`）。图层中可以放瓦片地图、精灵批次，以及带自己 `Draw`、`Update` 和命中测试钩子的 `scene.Drawable`。见 [scene](scene.md)、[sprite](sprite.md) 和 [tilemap](tilemap.md)。
- **3D 层级**：`scene3d.Node` 有父节点、子节点、局部变换、标签（即 Godot 的分组，用 `FindByTag` 查找）、用于挂接物体的命名插槽，以及用 `SetAttachment` 设置的类型化数据。见 [scene3d](scene3d.md)。
- **带行为的游戏对象**：不是给每个节点挂脚本，而是把数据放在 `entities.World` 的组件里，再写系统，每个固定步按声明的顺序运行。`Prefab` 把同一组组件盖到新实体上，就像实例化一个小场景；`world.Commands()` 把生成、销毁（`queue_free()`）和组件改动延后到 `ApplyCommands`（或 `Scheduler.Step` 结束时、带 `FlushAfter()` 的系统之后）再执行，`OnSpawn`/`OnDestroy`/`OnAdd`/`OnRemove` 钩子则承担 `_enter_tree()` 和 `_exit_tree()` 的资源释放职责。见[实体](entities.md)。
- **HUD 和菜单**：Godot 的 `Control` 节点在这里是叠在画布上的普通 NSGo 视图，或在画布内绘制的 [gameui](gameui.md) 控件。

2D 坐标与 Godot 一致：X 向右，Y 向下，旋转以弧度计、顺时针为正。3D 也一致：右手系，Y 向上，`-Z` 朝前，一个单位为一米（见 [math3d](math3d.md) 和[从 Blender 导入 3D 模型](3d-models-blender.md)）。

## 资源

Godot 的 `.tres` 资源对应 [resource](resources.md) 文件：每个文件是一个带 `type` 和 `version` 头的 YAML 文档，用于材质、曲线、渐变、动画片段、UI 主题、声音总线布局和物理材质。`resource.Library` 按路径从 `fs.FS` 加载它们，每个路径只保留一个值，就像 `ResourceLoader` 缓存已加载的资源。当单个对象需要自己的可变副本时调用 `resource.Clone`（对应 `Resource.duplicate(true)`），或在场景对象上设置 `localMaterial: true`（对应 `resource_local_to_scene`），让 `sceneformat.Build` 克隆该材质，同时 `SyncMaterials` 仍能热重载未修改的字段。调用 `Library.Release` 可从缓存中卸载不再使用的文件，或者通过 `assets.Group.AddResource` 与 `assets.GroupResource` 在后台预加载资源文件：资源组会在库中持有引用并在释放时归还。

游戏运行时加载的图像和声音放在 `resources/` 下，在所有目标平台上都用 `"asset:<路径>"` URI 打开，例如 `core.Src("asset:hero.png")`。`assets.Manager` 自己读取的数据，例如图集 JSON、原始字节和你自己解析的文件，来自你交给它的文件系统：用 `//go:embed` 嵌入后传入 `assets.NewManager(cx, assets.WithFS(fsys))`，或者用 `WithReadAsset` 接入自定义存储。两者都不传时，它读取相对于工作目录的 `assets/` 目录，只有在项目根目录下运行桌面版时才能用。`assets.Manager` 在引擎 goroutine 之外按命名资源组加载图集、声音、图像、字节和你自己解析的文件，以信号形式报告进度供加载界面使用，并在场景结束时释放资源组。见 [assets](assets.md)。

文件按生成它的工具写出的格式直接读取，游戏与它们之间没有导入步骤，只有 `game assets` 构建的文件例外：它打包图集、编码 KTX2 纹理、转换声音、把字体烘焙为位图字体并把 glTF 模型打包为 GLB 文件，Godot 的 `.import` 文件对应它的导入设置附属文件，即放在每张图片、每个声音、每个字体或每个模型旁边的 YAML 文件（如 `hero.png.import.yaml`），保存压缩格式、过滤方式、精灵表切分、循环点、字号与字符，或模型缩放（见[命令行](cli.md#assets)）。游戏直接读取的文件包括 TexturePacker 和 Aseprite 图集（[sprite](sprite.md)）、Tiled 地图（[tilemap](tilemap.md)）以及 glTF 模型（[从 Blender 导入 3D 模型](3d-models-blender.md)）。你自己的 `Resource` 子类，写成 YAML 或 JSON 文件并解码到 Go 结构体，像场景格式一样拒绝未知字段。

存档取代 `ConfigFile` 和 `FileAccess` 写文件：[save](save.md) 提供带版本的 JSON 存档槽、迁移和备份。

## 信号

Godot 的信号在这里承担的两件事，各有各的工具：

- **系统之间的游戏事件**走类型化的 `flow.Bus`。一个结构体类型就是一个信号；`flow.Subscribe` 相当于连接，`flow.Publish` 立即发出，`flow.Enqueue` 配合 `Bus.Flush` 延后发出（Godot 的延迟连接），`flow.SubscribeOnce` 是一次性连接。没有任何东西以字符串为键，拼错的事件编译不过。见 [flow](flow.md)。
- **场景对象的事件**，例如门的 `opened`，就是场景文件的 `connections` 所连接的事件；`Signals.Listen` 在运行时从 Go 订阅它们，可以监听单个对象或所有声明该事件的对象，并像 `Object.connect` 一样提供一次性与延后选项。见[编辑器与场景格式](editor.md#在-go-中监听事件)。
- **视图显示的状态**，例如 HUD 里的分数，是一个 [`core.Signal`](https://pkg.go.dev/github.com/nsgo-dev/nsgo/core#Signal)。读取它的视图会在它变化时重新渲染，不需要手动接处理函数。

用 `await` 等待变成步进序列：`flow.Seq(flow.Wait(d), flow.Do(fn))` 由 `flow.Runner` 在每个固定步推进，不用 goroutine。`Timer` 节点在 Go 里变成 `flow.Timers.After` 和 `Every`，或者场景对象内置的 `timer` 组件（`seconds`、`oneShot`、`autostart`），它的 `timeout` 由场景的连接接线，完全不用写代码。`body_entered` 之类区域回调见下面的物理一节。

## 输入映射

Godot 的输入映射在这里是一个 `input.Actions` 值：把名字绑定到输入，在每次固定更新开始时调用一次 `Step`，再查询这一步的状态。

| Godot | 这里 |
| --- | --- |
| 在项目设置中添加动作 | `actions.Bind("jump", input.Key("space"), input.GamepadButton(gamepad.ButtonSouth), input.TouchRegion(rect))` |
| `Input.is_action_pressed("jump")` | `actions.Pressed("jump")` |
| `Input.is_action_just_pressed("jump")` | `actions.JustPressed("jump")` |
| `Input.is_action_just_released("jump")` | `actions.JustReleased("jump")` |
| `Input.get_axis("left", "right")` | `actions.BindAxis("move_x", "left", "right")`，然后 `actions.Axis("move_x")` |
| `TouchScreenButton` | `input.TouchRegion`，或使用 YAML `TouchLayout` 描述屏幕摇杆和按钮的 `input.TouchControls` |
| 保存重新映射的按键 | 用 `actions.Save` 和 `actions.Load` 存到 `core.Storage`（`Load` 按名称合并，保留后续版本新增的默认绑定；整份替换用 `LoadReplace`） |

在每次固定更新开始时调用 `actions.Step()`，用 `actions.WatchKeys(cx)` 读取窗口内的按键，用 `actions.WatchGamepads(cx)` 读取手柄。`Key` 跟随键盘布局，`KeyCode` 跟随物理位置。调用 `TouchControls.BindActions(actions)` 后，屏幕控件会驱动相同的动作和轴。见 [input](input.md)。

## 物理

2D 物理包与绘制使用同一个屏幕空间，并按循环的固定 `dt` 推进。

- **`CharacterBody2D`**：`World.MoveAndSlide(body, dt)` 与 `World.MoveAndSlideWith(body, dt, opts)` 按 `Body` 的真实形状对静态与运动学物体（含 `Body.OneWay` 单向平台）、实心与单向瓦片及静态 `RigidBody` 碰撞体做扫掠滑动，支持非轴对齐法线，并返回 `Collisions` 与 `OnFloor`、`OnWall`、`OnCeiling`（可配置 `UpX`/`UpY`、`FloorMaxAngle` 及俯视角 `MotionFloating` 模式），对应 Godot 的 `move_and_slide()`、`is_on_floor()`、`get_slide_collision()`、`up_direction` 与 `motion_mode`。仅与瓦片碰撞时仍可使用 `physics.MoveAndSlide(body, grid, dt)`；需要斜坡与移动平台时使用 `CharacterBody.MoveWorld` 或 `platformer.Controller.StepWorld`。见 [physics](physics.md) 与 [platformer](platformer.md)。
- **`Area2D`**：用 `World.AddTrigger` 加入的 `physics.Trigger` 会在 `World.StepTriggers` 中调用 `OnEnter`、`OnStay` 和 `OnExit`，相当于 `body_entered` 和 `body_exited`。
- **`RayCast2D` 和 `intersect_ray`**：`World.RaycastFirst` 和 `World.Raycast`；形状和点查询用 `World.QueryOverlap` 和 `QueryPoint`。
- **碰撞层与掩码**：物体和触发器上的 `Layer` 与 `Mask` 字段（`LayerMask`）。
- **`RigidBody2D` 与关节**：`physics.RigidWorld` 加上盒形和圆形的 `RigidBody`；`RevoluteJoint` 对应 `PinJoint2D`，`SpringJoint` 对应 `DampedSpringJoint2D`，`DistanceJoint` 是定长杆。见 [2D 刚体](physics2d-rigid.md)。
- **3D**：`physics3d.CharacterController` 像 `CharacterBody3D` 一样让胶囊体走过斜坡和台阶，`physics3d.World` 推进盒体、球体和胶囊体刚体。见 [physics3d](physics3d.md)。

2D 形状有盒形、圆形、凸多边形（最多 8 个顶点，可加圆角）、胶囊、线段和链（见 [physics](physics.md#多边形胶囊体线段与链)）；凹轮廓由多个凸多边形拼成，静态的关卡边缘也可以用链。场景中的 `collider2d` 与 `trigger2d` 组件可以写出与 `CollisionShape2D`、`CollisionPolygon2D` 相同的形状：任意简单轮廓的 `polygon`，由 `BuildPhysics` 拆成多个凸块；`collider2d` 还可以用 `chain` 写开放或闭合的关卡边缘（#4116）。3D 中物体是盒体、球体和胶囊体，静态的关卡几何可以用三角网格或高度场参与碰撞：`ConcavePolygonShape3D` 对应用 `World.AddTriMesh` 加入的 `physics3d.TriMeshCollider`，`HeightMapShape3D` 对应用 `World.AddHeightfield` 加入的 `physics3d.HeightfieldCollider`。

## 调试

Godot 内置的脚本调试器在这里对应 Go 工具链的调试器 [Delve](https://github.com/go-delve/delve)，能力比 GDScript 的更强：断点、单步和变量查看都可用，游戏会围绕它们重新构建并重启。运行 `go tool game dev -debug`（或点击编辑器的 **Debug** 按钮、按 **Mod+Shift+D**）即可让 native 构建运行在 Delve 下；打印出来或状态栏显示的地址填入每个模板自带的 `.vscode/launch.json` 里的 `Attach to game` 配置，或 GoLand 的 **Go Remote** 配置。该地址在多次重新构建之间保持不变，IDE 在每次构建后重新连接即可。编辑器输出面板中的 `file:line` 行——包括 panic 的每一个 Go 调用栈帧——都会在外部编辑器中打开对应的 Go 文件并跳到该行。见[命令行](cli.md#dev)与[编辑器](editor.md)。

## 导出

导出预设变成项目根目录下的 `nsgo.yaml`：应用名称、标识符、版本、图标以及要构建的目标平台。不需要下载导出模板，因为 Go 本身可以交叉编译；只有 iOS 和签名的 macOS 构建需要装有 Xcode 的 Mac。

| Godot | 这里 |
| --- | --- |
| 在编辑器中运行项目 | `go tool nsgo dev`，可加 `-target web`、`ios_simulator` 或 `android` |
| `export_presets.cfg` | `game.yaml`（`export.presets` 中的 `name`、`platform`、`targets`、`features`、`tags`、`include`/`exclude` 与顶层 `overrides`）+ `nsgo.yaml`（`icon`、`sign`、`id`、`version`） |
| `OS.has_feature("demo")`、按特性标签覆盖设置 | `project.HasFeature("demo")`、`project.Features()` 与 `gameProject.For(project.Features())` |
| `godot --export-release "Demo"` | `go tool game release -preset steam-demo`（或 `go tool nsgo build`） |
| 为应用商店导出 | `go tool game release -channel store` |

发布前用 `go tool nsgo check -target all` 针对每个目标平台检查游戏。见[构建与发布](shipping.md)；第一个项目从[快速开始](getting-started.md)入手。

Godot 风格的 2D 粒子阻尼、径向与切向力对应 `particles.Emitter` 的可选字段。
