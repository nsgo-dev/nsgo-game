---
title: 包目录
description: 每个包的导入路径、指南和内容。
group: 参考
order: 200
---

以 `github.com/nsgo-dev/nsgo-game/pkg/<name>` 导入包；应用只链接它导入的包。[API 稳定性](stability.md)说明哪些包稳定，[API 参考](https://nsgo.games/docs/api/)列出全部声明。

| 包 | 导入路径 | 指南 | 内容 |
| --- | --- | --- | --- |
| `gameloop` | `github.com/nsgo-dev/nsgo-game/pkg/gameloop` | [Loop](loop.md) | `Loop`，所有包共用的固定步长循环 |
| `sprite` | `github.com/nsgo-dev/nsgo-game/pkg/sprite` | [sprite](sprite.md) | 图集、帧、动画、精灵，以及绘制到 `Canvas` 中的批次 |
| `sound` | `github.com/nsgo-dev/nsgo-game/pkg/sound` | [sound](sound.md) | `Mixer` 及其音效和音乐 |
| `input` | `github.com/nsgo-dev/nsgo-game/pkg/input` | [input](input.md) | 基于触摸区域、鼠标按键、键盘按键、指针锁定鼠标视角和游戏手柄的命名动作与轴，支持 `core.Storage` 持久化 |
| `tilemap` | `github.com/nsgo-dev/nsgo-game/pkg/tilemap` | [tilemap](tilemap.md) | 2D 相机、视锥裁剪瓦片地图、Tiled `.tmj` 加载、动画瓦片与射线查询 |
| `scene` | `github.com/nsgo-dev/nsgo-game/pkg/scene` | [scene](scene.md) | 世界/屏幕图层、命中测试、场景栈与过渡动画 |
| `sceneformat` | `github.com/nsgo-dev/nsgo-game/pkg/sceneformat` | [场景格式](formats.md#场景) | 带版本的 YAML 场景文档：严格解析与校验、确定性编码，以及构建成可直接绘制的精灵批次 |
| `editor` | `github.com/nsgo-dev/nsgo-game/pkg/editor` | [场景编辑器](editor.md) | 基于 `sceneformat` 的 NSGo 场景编辑器：可撤销的场景、瓦片地图、图层与属性编辑，编辑器内试玩、资源浏览器、插件和项目面板 |
| `launcher` | `github.com/nsgo-dev/nsgo-game/pkg/launcher` | [启动器](launcher.md) | NSGo Game 启动器桌面工作台：项目管理、引擎版本管理、Kiln 3D 建模工作区、示例源码导读、模板目录、离线文档、游戏库与带版本号的 `launcher.yaml` 配置持久化 |
| `editor/theme` | `github.com/nsgo-dev/nsgo-game/pkg/editor/theme` | [设计令牌](editor.md#设计令牌1002) | 编辑器的设计令牌：内嵌的 YAML 主题、深色与浅色调色板、字号、间距、形状与动效常量，以及每套调色板都要满足的 WCAG 2.2 对比度表 |
| `editor/keychain` | `github.com/nsgo-dev/nsgo-game/pkg/editor/keychain` | [构建与发布界面](editor.md#构建与发布界面10481050) | 编辑器的系统密钥存储：以同一个 `Store` 封装 macOS Keychain、Linux Secret Service 与 Windows Credential Manager，并提供测试用的内存实现 `Memory` |
| `editor/thumbcache` | `github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache` | [场景编辑器](editor.md) | 独立于 UI 线程的资源缩略图渲染服务与内容哈希磁盘缓存（`thumbcache.Service`），支持 3D glTF 模型、PBR 材质、2D/3D 粒子、预制体、Aseprite、KTX2、WebP 与位图 |
| `motion` | `github.com/nsgo-dev/nsgo-game/pkg/motion` | [scene](scene.md#场景文件中的运动行为组件) | 步率无关的确定性 2D 运动辅助类型（`Bullet`、`Sine`、`Rotate`、`Orbit`、`MoveTo`、`Wrap`、`Bound`、`DestroyOutside`、`Fade`、`Flash`），与场景行为组件共享数学实现 |
| `physics` | `github.com/nsgo-dev/nsgo-game/pkg/physics` | [physics](physics.md) | `Box`/`Circle` 重叠检测、`MoveAndSlide` 瓦片滑动解析与 `World` 空间查询 |
| `physics3d` | `github.com/nsgo-dev/nsgo-game/pkg/physics3d` | [physics3d](physics3d.md) | 确定性的 3D 碰撞检测、射线检测、刚体动力学、图着色并行 XPBD 布料/软体与运动学角色控制器 |
| `physics3d/gpuxpbd` | `github.com/nsgo-dev/nsgo-game/pkg/physics3d/gpuxpbd` | [physics3d](physics3d.md#绳索布料与软体xpbd) | 可选的 WGSL GPU 计算后端，将高顶点 XPBD 布料与软体直接写入 GPU 顶点缓冲，在不支持计算的设备上自动回退至 CPU |
| `platformer` | `github.com/nsgo-dev/nsgo-game/pkg/platformer` | [platformer](platformer.md) | 基于 `CharacterBody` 的平台跳跃 `Controller`：土狼时间、跳跃缓冲、可变跳跃高度、贴墙下滑与蹬墙跳，参数来自 YAML 配置 |
| `screen` | `github.com/nsgo-dev/nsgo-game/pkg/screen` | [screen](screen.md) | 虚拟分辨率 `Viewport` 缩放、像素对齐、移动端安全区与视频设置 |
| `project` | `github.com/nsgo-dev/nsgo-game/pkg/project` | [项目文件](project.md) | 唯一的项目文件 `game.yaml`：窗口、虚拟分辨率、输入映射、音频总线、自动加载和导出预设，并与 `nsgo.yaml` 保持一致 |
| `tooling/refs` | `github.com/nsgo-dev/nsgo-game/pkg/tooling/refs` | [稳定引用](project.md#稳定引用) | 稳定文件 ID、项目索引，以及改写所有引用的文件移动，供 `game mv`、`game index` 和 `game check` 使用 |
| `assets` | `github.com/nsgo-dev/nsgo-game/pkg/assets` | [assets](assets.md) | 按场景异步加载的资源组、响应式进度与 `LoadingScreen` |
| `resource` | `github.com/nsgo-dev/nsgo-game/pkg/resource` | [resource](resources.md) | 共享 YAML 资源文件（材质、曲线、渐变、动画片段、UI 主题、总线布局、物理材质），以及共享并重载它们的 `Library` |
| `proctex` | `github.com/nsgo-dev/nsgo-game/pkg/proctex` | [resource](resources.md#程序化纹理) | 根据材质文件的 `procedural` 规格生成棋盘格、渐变与可平铺噪声基础色纹理，在所有平台上逐字节一致 |
| `importsettings` | `github.com/nsgo-dev/nsgo-game/pkg/importsettings` | [导入设置旁注文件](formats.md#导入设置旁注文件) | 图片、声音、字体或模型旁边的 `.import.yaml` 旁注文件，说明 `game assets` 如何导入它，并覆盖目标的设置 |
| `ktx2` | `github.com/nsgo-dev/nsgo-game/pkg/ktx2` | [tex](cli.md#tex) | KTX2 纹理与立方体贴图容器的编码与解码、RGBA16F 与 RGBA32F 浮点格式、mipmap 链、Basis Universal ETC1S 与 UASTC 编解码，以及转码为 BC、ETC2、EAC 和 ASTC 块 |
| `loaderr` | `github.com/nsgo-dev/nsgo-game/pkg/loaderr` | [可据以行动的错误](errors.md) | 每个加载器在文件无法使用时返回的错误：文件、行、列、字段、期望的内容以及修复方法 |
| `lfs` | `github.com/nsgo-dev/nsgo-game/pkg/lfs` | [Git LFS 指针](assets.md#git-lfs-指针) | 严格的 Git LFS 指针解析，以及加载器和索引对未获取内容报告的错误 |
| `text` | `github.com/nsgo-dev/nsgo-game/pkg/text` | [text](text.md) | AngelCode BMFont 位图字体、2D 与 3D 世界空间中的有向距离场字体，以及 `DrawPlatform` 平台矢量文本 |
| `placeholder` | `github.com/nsgo-dev/nsgo-game/pkg/placeholder` | [占位素材](placeholder.md) | 用于原型制作的 CC0 素材包：精灵表、图块集与关卡、像素字体、声音和 glTF 模型，附带导入设置旁车文件 |
| `particles` | `github.com/nsgo-dev/nsgo-game/pkg/particles` | [particles](particles.md) | 确定性 2D 粒子发射器 `Emitter`、发射形状、爆发与生命周期曲线 |
| `pixelfx` | `github.com/nsgo-dev/nsgo-game/pkg/pixelfx` | [pixelfx](pixelfx.md) | pixelfx 像素风特效的 Go 移植：画笔、模拟和表演系统，按类别分包的特效（`pixelfx/fire`、`pixelfx/explosions` 等），换色、镜像与精灵表导出 |
| `bullets` | `github.com/nsgo-dev/nsgo-game/pkg/bullets` | [bullets](bullets.md) | 射击游戏弹幕（环形、螺旋、瞄准连发），由 YAML 定义，对象池复用并通过精灵批次绘制 |
| `save` | `github.com/nsgo-dev/nsgo-game/pkg/save` | [save](save.md) | 带版本号的 JSON 存档槽、结构迁移与原子备份恢复 |
| `achievements` | `github.com/nsgo-dev/nsgo-game/pkg/online/achievements` | [achievements](achievements.md) | 在带版本号的 YAML 中声明成就、只增不减并保存在 `core.Storage` 的进度，以及上报到 Game Center 和 Play Games |
| `datatable` | `github.com/nsgo-dev/nsgo-game/pkg/datatable` | [datatable](datatable.md) | 带版本号的 YAML（及 CSV/JSON）类型化数据表，单元格级错误、确定性保存与热重载 |
| `tooling/gamedebug` | `github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug` | [gamedebug](gamedebug.md) | 帧耗时图、碰撞线框、场景检查器及 `-tags release` 零开销裁剪 |
| `mcp` | `github.com/nsgo-dev/nsgo-game/pkg/mcp` | [mcp](mcp.md) | 通过 `nsgo/automation` 注册的 MCP 工具，用于检查运行中的场景、图层、实体与组件 |
| `flow` | `github.com/nsgo-dev/nsgo-game/pkg/flow` | [flow](flow.md) | 游戏时钟 `Timers`、`Machine[S]`、`Seq`/`Parallel`/`Race` 与类型化事件 `Bus` |
| `dialogue` | `github.com/nsgo-dev/nsgo-game/pkg/dialogue` | [dialogue](dialogue.md) | 逐句、逐个选项运行 Yarn Spinner 脚本，支持变量、条件、游戏命令与可存档的 `State` |
| `entities` | `github.com/nsgo-dev/nsgo-game/pkg/entities` | [实体（entities）](entities.md) | 零反射 ECS：带代数的实体、类型化稀疏集组件、零分配查询、有序系统、预制体与 JSON 快照 |
| `expr` | `github.com/nsgo-dev/nsgo-game/pkg/expr` | [表达式（expr）](expr.md) | 确定性表达式语言：数字变量、带类型的游戏函数、带列号的解析期类型检查，以及节点与嵌套深度上限 |
| `stats` | `github.com/nsgo-dev/nsgo-game/pkg/stats` | [stats](stats.md) | 基础属性与来自各来源的 add/mul/override 修饰符，改动即重算，按固定步长计时的修饰符与 YAML 属性文件 |
| `tags` | `github.com/nsgo-dev/nsgo-game/pkg/tags` | [tags](tags.md) | Gameplay 标签：以点分层级命名的严格版本化 YAML 注册表、匹配父子标签的引用计数容器，以及 all/any/none 查询 |
| `tween` | `github.com/nsgo-dev/nsgo-game/pkg/tween` | [tween](tween.md) | 固定步长 `Tween`、`Timeline` 与相机运镜补间 |
| `animclip` | `github.com/nsgo-dev/nsgo-game/pkg/animclip` | [animclip](animclip.md) | 为任何已注册属性打关键帧的动画片段，通过 `tween.Timeline` 在场景对象上播放 |
| `skeletal` | `github.com/nsgo-dev/nsgo-game/pkg/skeletal` | [skeletal](skeletal.md) | 带版本 YAML 格式的 2D 骨骼绑定，可加载、保存、播放动画并通过 `sprite.Batch` 绘制 |
| `cards` | `github.com/nsgo-dev/nsgo-game/pkg/cards` | [cards](cards.md) | 在牌桌槽位间拖放并吸附或弹回，扇形手牌、牌堆、叠放牌列与网格布局，以及 YAML 牌桌文件 |
| `rooms` | `github.com/nsgo-dev/nsgo-game/pkg/rooms` | [rooms](rooms.md) | 房间地图：每个房间独立的相机边界，以及房间之间的切换、滑动或淡入淡出过渡 |
| `ai` | `github.com/nsgo-dev/nsgo-game/pkg/ai` | [ai](ai.md) | 转向行为、ORCA 避障、行为树、效用 AI、GOAP、战术查询与感知 |
| `ai/perception3d` | `github.com/nsgo-dev/nsgo-game/pkg/ai/perception3d` | [ai](ai.md#3d) | 面向 3D 智能体的 `ai` 感知，基于 `math3d.Vec3`，用 `physics3d` 判定视线 |
| `ai/cover3d` | `github.com/nsgo-dev/nsgo-game/pkg/ai/cover3d` | [ai](ai.md#掩体点与自动生成) | 由 `physics3d` 世界的碰撞体在 XZ 平面上生成的 `ai` 掩体点 |
| `ai/smart3d` | `github.com/nsgo-dev/nsgo-game/pkg/ai/smart3d` | [ai](ai.md#智能对象smart-objects) | 基于 `math3d.Vec3` 与 `math3d.Quat` 的 3D 智能对象槽位注册表 |
| `ai/tactical3d` | `github.com/nsgo-dev/nsgo-game/pkg/ai/tactical3d` | [ai](ai.md#3d-战术查询与导航网格影响图) | 基于 `pathfind3d` 的 3D EQS `Query`、3D `PointReservations` 与多层 `NavInfluenceMap` |
| `pathfind` | `github.com/nsgo-dev/nsgo-game/pkg/pathfind` | [pathfind](pathfind.md) | 网格 `AStar`、HPA*、JPS、图与航点搜索、带 `NavAgent` 的 2D `NavMesh`、分块网格与限额寻路队列 |
| `pathfind/navbake` | `github.com/nsgo-dev/nsgo-game/pkg/pathfind/navbake` | [navbake](navbake.md) | 按代理半径从凹障碍物或 tilemap 的实心格烘焙 `pathfind.NavMesh` 多边形，保存为带版本的 YAML，并提供调试叠加绘制 |
| `rts` | `github.com/nsgo-dev/nsgo-game/pkg/rts` | [rts](rts.md) | 流场、带分离的大规模单位群 `Crowd`、YAML 阵型、框选/点选与编队 |
| `procgen` | `github.com/nsgo-dev/nsgo-game/pkg/procgen` | [procgen](procgen.md) | 带种子的 BSP 房间、元胞自动机洞穴与基于 YAML 规则的波函数坍缩，附连通性检查与 tilemap 绘制 |
| `replay` | `github.com/nsgo-dev/nsgo-game/pkg/replay` | [replay](replay.md) | 输入录制/回放（`Recorder`/`Player`）、可编辑的 YAML 录像与确定性测试断言 |
| `statedump` | `github.com/nsgo-dev/nsgo-game/pkg/statedump` | [statedump](statedump.md) | 无窗口运行并转储为确定性 YAML（实体、组件、场景栈、全局值），以及两次运行之间的行 `Diff` |
| `gametest` | `github.com/nsgo-dev/nsgo-game/pkg/gametest` | [gametest](gametest.md) | `core.DrawOp` 确定性软件光栅化、带持久化差异图的黄金 PNG 断言以及 `ImageDraws` 结构化图像校验 |
| `softraster` | `github.com/nsgo-dev/nsgo-game/pkg/softraster` | [softraster](softraster.md) | `core.Drawing` 的确定性 CPU 光栅化器，不依赖 `testing` 或 MCP 服务器 |
| `tooling/playtest` | `github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest` | [自动化试玩](playtest.md) | `playtest.yaml` 机器人、带回放录制的种子化无头运行、按目标评估的指标，以及确定性的 YAML 报告 |
| `cutscene` | `github.com/nsgo-dev/nsgo-game/pkg/cutscene` | [cutscene](cutscene.md) | 覆盖在游戏视图上、可跳过的视频过场动画，可放在场景中或场景之间，以 YAML 文件描述 |
| `rhythm` | `github.com/nsgo-dev/nsgo-game/pkg/rhythm` | [rhythm](rhythm.md) | 支持速度与拍号变化的 YAML 节拍图、基于音频时钟的音乐时钟，以及按设备的音频/画面延迟校准 |
| `undo` | `github.com/nsgo-dev/nsgo-game/pkg/undo` | [undo](undo.md) | 可撤销操作，支持无限撤销、重做与 `Seek`，可保存为 YAML `Log` |
| `fighting` | `github.com/nsgo-dev/nsgo-game/pkg/fighting` | [fighting](fighting.md) | 逐步输入缓冲、小键盘指令输入、蓄力、双击、同时按键与连招，由 YAML 招式表定义 |
| `math2d` | `github.com/nsgo-dev/nsgo-game/pkg/math2d` | [math2d](math2d.md) | 共享 2D `Vec2`、`Rect`、`Circle` 与 `Affine` 值类型及无损 `core` 互转 |
| `random` | `github.com/nsgo-dev/nsgo-game/pkg/random` | [确定性指南](determinism.md#2-按用途使用带种子的-randomstream) | 带种子的跨平台 `Stream`（Xoshiro256**）、程序化噪声，以及验证模拟确定性的辅助函数 |
| `gameui` | `github.com/nsgo-dev/nsgo-game/pkg/gameui` | [gameui](gameui.md) | 画布内盒式布局菜单、虚拟分辨率缩放、空间焦点导航与世界坐标锚定原生视图 |
| `lights2d` | `github.com/nsgo-dev/nsgo-game/pkg/lights2d` | [lights2d](lights2d.md) | 2D 环境暗场、点光源与聚光灯、可见性多边形阴影及法线贴图精灵 |
| `tilemap/tileshape` | `github.com/nsgo-dev/nsgo-game/pkg/tilemap/tileshape` | [tileshape](tileshape.md) | 瓦片地图的碰撞与光照几何：物理 `TileGrid` 视图、由逐瓦片形状生成的斜坡、合并轮廓与 `lights2d` 遮挡体 |
| `postfx` | `github.com/nsgo-dev/nsgo-game/pkg/postfx` | [postfx](postfx.md) | 在一次绘制中串联作用于游戏画面的 Kage 着色器通道、随帧时钟变化的 uniform 及 CPU 参考图 |
| `worldmap` | `github.com/nsgo-dev/nsgo-game/pkg/worldmap` | [worldmap](worldmap.md) | YAML 房间地图、随存档保存的房间发现与标记、当前区域小地图及世界地图 |
| `fog` | `github.com/nsgo-dev/nsgo-game/pkg/fog` | [fog](fog.md) | 按队伍划分的战争迷雾：阴影投射视野源、已探索与可见格子、地图叠加层与 JSON 存档 |
| `quality` | `github.com/nsgo-dev/nsgo-game/pkg/quality` | [quality](quality.md) | 按设备类型与实测帧时间选择低、中、高画质预设，可在设置中覆盖 |
| `sessionstats` | `github.com/nsgo-dev/nsgo-game/pkg/sessionstats` | [sessionstats](sessionstats.md) | 可用于发布构建的会话指标：帧时间百分位、超过两倍间隔的帧数、堆峰值、运行时内存和 GC 暂停，输出版本化的 JSON 或 YAML 摘要；另有可选启用的 JSON Lines 位置玩法事件日志，用于试玩热力图 |
| `a11y` | `github.com/nsgo-dev/nsgo-game/pkg/a11y` | [a11y](a11y.md) | 实时字幕、色盲调色板与 CVD 模拟、持久化辅助选项及屏幕阅读器菜单 |
| `l10n` | `github.com/nsgo-dev/nsgo-game/pkg/l10n` | [l10n](l10n.md) | 支持 CLDR 复数的 JSON 字符串表、脚本 `FontSet`、RTL 视觉排序与多语言资源目录 |
| `mempool` | `github.com/nsgo-dev/nsgo-game/pkg/mempool` | [mempool](mempool.md) | 零分配对象池：`Pool`、带代际 `Handle` 的 `Arena` 与 `SlicePool` |
| `spatial` | `github.com/nsgo-dev/nsgo-game/pkg/spatial` | [spatial](spatial.md) | 以 `Hash` 与 `Quadtree` 做 2D 宽相检测，以 `Cull` 与 `CullBatch` 做视口裁剪 |
| `spatial/index` | `github.com/nsgo-dev/nsgo-game/pkg/spatial/index` | [spatial](spatial.md#无头模拟空间索引) | 不依赖 NSGo UI 的 float64 2D 宽相索引（`Hash` 与 `Quadtree`），提供无头模拟用的确定性查询 |
| `idle` | `github.com/nsgo-dev/nsgo-game/pkg/idle` | [idle](idle.md) | 超出 float64 范围的 `Number`、带上限的离线收益，以及大数字的缩写、科学计数法与本地化格式 |
| `netplay` | `github.com/nsgo-dev/nsgo-game/pkg/online/netplay` | [netplay](netplay.md) | 跨平台 WebSocket/UDP/回环传输、服务端权威增量复制与锁步/回滚同步 |
| `voice` | `github.com/nsgo-dev/nsgo-game/pkg/online/voice` | [voice](voice.md) | 纯 Go 实时 VoIP 语音聊天：可注入 PCM 采集、VAD 与噪声门、IMA-ADPCM/PCM16 编解码、带丢包隐藏的自适应抖动缓冲、频道/距离中继与 2D/3D 空间化 `sound` 播放 |
| `wsclient` | `github.com/nsgo-dev/nsgo-game/pkg/online/wsclient` | [wsclient](wsclient.md) | 连接第三方服务器的朴素 WebSocket 客户端，原生与 Web 平台同一套 API |
| `httpfetch` | `github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch` | [httpfetch](httpfetch.md) | 请求游戏自己的服务器，Web 构建经浏览器 `fetch` 发出，不链接 `net/http` 与 TLS |
| `gameserver` | `github.com/nsgo-dev/nsgo-game/pkg/online/gameserver` | [gameserver](gameserver.md) | 专用服务器无头固定步长 `Runner`：多场比赛独立速率、超时报告与有界信号停止 |
| `audit` | `github.com/nsgo-dev/nsgo-game/pkg/online/audit` | [gameserver](gameserver.md) | 服务器管理事件的只追加 JSON Lines 审计日志：每个 UTC 日一个文件、不阻塞的队列与丢弃计数、按天保留 |
| `servicehealth` | `github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth` | [backend-deploy](backend-deploy.md) | 在线服务的部署端点：`/healthz`、带数据库 ping 的 `/readyz` 和 Prometheus `/metrics`，按路由和状态码统计请求与耗时 |
| `admin` | `github.com/nsgo-dev/nsgo-game/pkg/online/admin` | [admin](admin.md) | 自部署服务的运维人员访问：带角色和 argon2id 密码的 operators.yaml、TOTP、带 CSRF 校验的会话 Cookie 与 admin 持有者令牌，以及每次运维调用的审计记录 |
| `backend` | `github.com/nsgo-dev/nsgo-game/pkg/online/backend` | [backend](backend.md) | 一个可嵌入的 `http.Handler`：把在线服务挂载到各自前缀下，并在 `POST /v1/rpc/{name}` 提供经过认证、编译进服务端的游戏 RPC |
| `accounts` | `github.com/nsgo-dev/nsgo-game/pkg/online/accounts` | [accounts](accounts.md) | 可自行部署的玩家账号：游客升级为邮箱或绑定平台/OAuth 身份、argon2id 密码、SQLite/Postgres 存储，以及游戏服务器离线校验的 Ed25519 令牌 |
| `cloudsave` | `github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave` | [cloudsave](cloudsave.md) | 置于 `liveops.CloudSync` 之后的自部署云存档：经 HTTPS 按账号划分的槽位、把并发保存变成冲突的条件写入、大小上限、可恢复的历史版本，以及 SQLite（`cloudsave/sqlitestore`）和 Postgres（`cloudsave/pgstore`）存储 |
| `leaderboard` | `github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard` | [leaderboard](leaderboard.md) | 在 YAML 里一次性声明排行榜，通过 Game Center 或 Play 游戏服务提交分数并显示原生排行榜 |
| `leaderboard/selfhost` | `github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost` | [leaderboard/selfhost](leaderboard-selfhost.md) | 可自行部署的跨平台排行榜：总榜、日榜和周榜并保留往期，成绩由账号令牌认证、可选由游戏服务器签名，支持前 N 名、我附近和好友查询 |
| `eos` | `github.com/nsgo-dev/nsgo-game/pkg/online/eos` | [eos](epic.md) | 桌面端 Epic Games Store 的 Epic Online Services purego 客户端与可注入 `Driver`：启动器 exchange code 与开发者工具登录、成就、统计、排行榜和富状态 |
| `presence` | `github.com/nsgo-dev/nsgo-game/pkg/online/presence` | [presence](presence.md) | 通过与平台无关的 `Activity` 与 `Manager` 在 Steam（经 purego 调用 `ISteamFriends`）和 Discord（纯 Go 本地 IPC v1）好友列表显示丰富状态 |
| `steam` | `github.com/nsgo-dev/nsgo-game/pkg/online/steam` | [steam](steam-stats.md) | Steam 成就、统计、排行榜分数与富状态的可注入 Steamworks 边界；原生 `Driver` 由游戏提供 |
| `steamworks` | `github.com/nsgo-dev/nsgo-game/pkg/online/steamworks` | [steamworks](steamworks.md) | 进程级唯一的 Steamworks 客户端（purego）：初始化、每帧手动分发回调、Overlay、加入与大厅事件、`+connect` 启动加入、Web API 身份票据、Steam Deck 文本输入和根据 `game.yaml` 生成的 Steam Input 动作，供 `presence` 与 `modding` 共用 |
| `liveops` | `github.com/nsgo-dev/nsgo-game/pkg/online/liveops` | [线上运营](liveops.md) | 与服务商无关的崩溃报告、经同意才收集的分析、`CloudSync` 接口，以及计入存档的应用内购买 |
| `storeverify` | `github.com/nsgo-dev/nsgo-game/pkg/online/storeverify` | [线上运营](liveops.md) | 不依赖 NSGo 的服务端收据校验：Apple App Store StoreKit 2 JWS 与 Notifications V2、Google Play Billing Android Publisher v3 与 Pub/Sub RTDN，以及 Steam `ISteamMicroTxn` |
| `economy` | `github.com/nsgo-dev/nsgo-game/pkg/online/economy` | [economy](economy.md) | 基于 `records.Tx` 的自托管服务端钱包与物品栏服务（`apps/economyd`、`economy/sqlitestore`、`economy/pgstore`）：版本化 `economy.yaml`、幂等发放/消费/兑换、目录兑换、App Store 购买入账与退款撤销、只追加流水账本、运维接口与 `liveops.EconomyClient` |
| `records` | `github.com/nsgo-dev/nsgo-game/pkg/online/records` | [records](records.md) | 按所有者、集合和键存储的服务器权威 JSON 记录：乐观版本、读取权限与全有或全无的事务 |
| `social` | `github.com/nsgo-dev/nsgo-game/pkg/online/social` | [social](social.md) | 服务器端社交核心：好友与屏蔽关系、带角色的群组、可交接队长的队伍，以及带审核与保留期限的聊天频道 |
| `realtime` | `github.com/nsgo-dev/nsgo-game/pkg/online/realtime` | [social](social.md#实时通知) | 鉴权实时 WebSocket、在线状态广播、支持 SQL 存储与 Postgres `LISTEN/NOTIFY` 总线的持久通知收件箱，以及原生与 Web 自动重连客户端 |
| `lan` | `github.com/nsgo-dev/nsgo-game/pkg/online/lan` | [lan](lan.md) | 基于 DNS-SD 的局域网游戏发布与发现（`Advertise`、`Browse`、TXT 实时刷新）、校验后的 `Game` 元数据与 Web 端 `ErrDiscoveryUnavailable` |
| `portmap` | `github.com/nsgo-dev/nsgo-game/pkg/online/portmap` | [portmap](portmap.md) | 玩家自建服务器的路由器端口映射：原生目标依次尝试 PCP、NAT-PMP 与 UPnP IGD v2/v1，支持双层 NAT/CGNAT 检测、后台续租、`Close`/`CloseAll` 清理，Web 端返回 `ErrUnsupported` |
| `antiaddiction` | `github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction` | [在中国大陆发布](shipping-china.md) | 中国大陆未成年人游戏时段、带版本的 YAML 节假日/调休日历、18 位身份证校验、游客试玩策略、按分消费上限与并发安全的 `SpendTracker`（另含纯标准库 NPPA 实名认证与批量上下线上报客户端 `antiaddiction/nppa`） |
| `inventory` | `github.com/nsgo-dev/nsgo-game/pkg/inventory` | [inventory](inventory.md) | YAML 道具定义、可堆叠的格子容器、带类型的装备槽与存档快照 |
| `ability` | `github.com/nsgo-dev/nsgo-game/pkg/ability` | [ability](ability.md) | YAML 技能集与逐步推进的 `Caster`：由输入动作触发的消耗、冷却、充能、施法与引导时间以及条件 |
| `cues` | `github.com/nsgo-dev/nsgo-game/pkg/cues` | [cues](cues.md) | 将玩法标签映射到粒子、声音、镜头震动、精灵闪烁与动画的 YAML 提示文件，以及在回滚后忽略重放的单次提示、协调持续提示的客户端 `Player` |
| `cues/cuefx` | `github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx` | [cues](cues.md#客户端提示运行器cuefx) | 客户端提示表现运行器：订阅 `ability.Caster` 与 `stats.Sheet`、粒子发射器对象池、循环音效管理、镜头震动与精灵闪烁 |
| `quest` | `github.com/nsgo-dev/nsgo-game/pkg/quest` | [quest](quest.md) | YAML 任务书：收集/到达/击败/对话目标、前置任务与奖励，由总线事件推进并以快照存档 |
| `loot` | `github.com/nsgo-dev/nsgo-game/pkg/loot` | [loot](loot.md) | YAML 编写的可嵌套加权掉落表，支持保底掉落与基于种子随机流的硬/软保底计数 |
| `rpgdata` | `github.com/nsgo-dev/nsgo-game/pkg/rpgdata` | [rpgdata](rpgdata.md) | YAML 编写的 RPG 数据库：带等级曲线和习得技能的职业、角色、技能、敌人和敌群，加载时检查引用，并提供线性经验升级 |
| `battle` | `github.com/nsgo-dev/nsgo-game/pkg/battle` | [battle](battle.md) | 队伍与敌群之间的确定性回合制与 ATB 读条战斗：优先级与敏捷排序、带范围与 `expr` 公式的技能和道具、YAML 规则与状态、敌人 AI、`flow.Commands` 敌群事件、战利品与快照 |
| `vn` | `github.com/nsgo-dev/nsgo-game/pkg/vn` | [vn](vn.md) | 视觉小说演出：YAML 角色表的立绘与表情、名牌、打字机文本框、选项、回看记录、自动/快进模式与语音 |
| `modding` | `github.com/nsgo-dev/nsgo-game/pkg/modding` | [modding](modding.md) | 能力沙箱隔离的 TSX `"game"` 模组 API 与 `mod.yaml` 依赖/生命周期管理器 |
| `gameplugin` | `github.com/nsgo-dev/nsgo-game/pkg/gameplugin` | [插件](plugins.md) | 运行时插件契约与确定性安装器：API 版本校验、冲突检测，以及组件、系统、效果、数据表与控制台命令的有序注册 |
| `gameplugin/manifest` | `github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest` | [插件](plugins.md) | Go 插件 `plugin.yaml` 清单的严格解析器、校验器与确定性 YAML 编码器 |
| `math3d` | `github.com/nsgo-dev/nsgo-game/pkg/math3d` | [math3d](math3d.md) | 3D 向量、矩阵、四元数、变换、包围体、射线、视锥体与统一数学约定 |
| `scene3d` | `github.com/nsgo-dev/nsgo-game/pkg/scene3d` | [scene3d](scene3d.md) | 3D 节点树、插槽/附件、动态胖 AABB/SAH BVH、轨道/FPS/第三人称相机与 3D 拾取 |
| `camera` | `github.com/nsgo-dev/nsgo-game/pkg/camera` | [scene3d](scene3d.md#虚拟相机与-director) | 2D 与 3D 虚拟相机：优先级仲裁、可中断过渡（曲线与相机对覆盖）、轨道漫游、群组取景、2D 与 3D 边界约束与随减弱动态效缩放的脉冲震动 |
| `anim3d` | `github.com/nsgo-dev/nsgo-game/pkg/anim3d` | [anim3d](anim3d.md) | 3D 姿态状态机、1D/2D 混合空间、骨骼遮罩与叠加层、帧事件、IK 与根骨骼运动 |
| `world3d` | `github.com/nsgo-dev/nsgo-game/pkg/world3d` | [world3d](world3d.md) | 高度图地形、3D `GridMap`、程序化植被与浮点原点区块流式加载 |
| `pathfind3d` | `github.com/nsgo-dev/nsgo-game/pkg/pathfind3d` | [pathfind3d](pathfind3d.md) | 带区域、离网连接与可复用查询的多层 3D `NavMesh`，`NavAgent` 群组，以及随 `world3d` 区块流式加载、支持动态障碍物的分块网格 |
| `pathfind3d/navbake3d` | `github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d` | [navbake3d](navbake3d.md) | 按代理类型从 glTF、地形、`GridMap` 和物理关卡几何体烘焙导航网格，保存为场景引用的 YAML，附调试绘制和 `game navmesh` |
| `voxel` | `github.com/nsgo-dev/nsgo-game/pkg/voxel` | [voxel](voxel.md) | 分块 3D 体素世界：贪婪网格合并、跨区块剔除与 AO、脏区块局部重建、DDA 射线拾取与 YAML 存档 |
| `mesh3d` | `github.com/nsgo-dev/nsgo-game/pkg/mesh3d` | [render3d](render3d.md) | 3D 几何工具共用的 CPU 三角网格 `Mesh`：校验、顶点与索引编码、法线、切线（MikkTSpace）、Loop 细分、程序化/参数化网格生成器，以及 Marching Cubes 等值面、元球与液体 SDF 网格提取，不依赖 GPU 或音频 |
| `render3d` | `github.com/nsgo-dev/nsgo-game/pkg/render3d` | [render3d](render3d.md) | GPU 网格缓冲、纹理与采样器、相机 uniform、CPU 视锥裁剪、绘制排序、零分配实例化、LOD 滞回、调试线框/手柄、公告板、3D 条带拖尾与 GPU 预算 |
| `fluid3d` | `github.com/nsgo-dev/nsgo-game/pkg/fluid3d` | [render3d](render3d.md#烟雾与火焰域) | 纯 Go 确定性并行 3D 流体（带 `Workers` 的 `Domain` 与 `LiquidDomain`），用于烟雾/火焰与 FLIP 液体模拟（[液体域](render3d.md#液体域)） |
| `fluid3d/gpufluid` | `github.com/nsgo-dev/nsgo-game/pkg/fluid3d/gpufluid` | [render3d](render3d.md#烟雾与火焰域) | 可选 WGSL GPU 计算 3D 烟雾/火焰（`GPUDomain`）与 FLIP 液体（`GPULiquidDomain`）求解器，直接写入 `gpu.Dim3D` 纹理并自动回退至 CPU |
| `scenemodel` | `github.com/nsgo-dev/nsgo-game/pkg/scenemodel` | [scenemodel](scenemodel.md) | 在 3D 中绘制场景文件的对象：内置基本形体和可替换材质的 glTF 模型，构建成带包围盒的 `scene3d` 节点树，并由带光照和纹理的渲染器绘制 |
| `gltf` | `github.com/nsgo-dev/nsgo-game/pkg/gltf` | [从 Blender 导入 3D 模型](3d-models-blender.md) | 纯 Go 的 glTF 2.0 与 GLB 加载器：类型化访问器、节点层级、PBR 材质、蒙皮、变形目标、动画以及 Draco/meshopt 压缩 |
| `jsonschema` | `github.com/nsgo-dev/nsgo-game/pkg/jsonschema` | [YAML 文件的 Schema](schemas.md) | 由 Go 类型生成供编辑器和 AI 工具使用的 JSON Schema、已发布的场景 Schema，以及带 JSON Pointer 路径的校验 |
| `tooling/library` | `github.com/nsgo-dev/nsgo-game/pkg/tooling/library` | [资源与插件库](library.md) | 共享资源、编辑器插件和模板包的 YAML 索引，按摘要校验后安装到项目中，并记录其文件和 `game.yaml` 引用 |
| `framedata` | `github.com/nsgo-dev/nsgo-game/pkg/framedata` | [framedata](framedata.md) | 以 YAML 编写的格斗游戏逐帧攻击框、受击框、硬直与取消窗口，每步确定性解析 |
| `vehicle3d` | `github.com/nsgo-dev/nsgo-game/pkg/vehicle3d` | [vehicle3d](vehicle3d.md) | 基于 `physics3d` 的射线车辆：车轮悬挂、轮胎摩擦与车辆控制器，比赛检查点与圈数，以及 YAML 车辆文件和单圈幽灵 |
| `deck` | `github.com/nsgo-dev/nsgo-game/pkg/cards/deck` | [cards](cards.md) | Cards deck and pile helpers |
| `farming` | `github.com/nsgo-dev/nsgo-game/pkg/farming` | [farming](farming.md) | Deterministic crop growth rules |
| `gametime` | `github.com/nsgo-dev/nsgo-game/pkg/gametime` | [gametime](gametime.md) | 确定性游戏日历时钟、YAML 日程、定时事件、昼夜光照与 flow 变量 |
| `hostbridge` | `github.com/nsgo-dev/nsgo-game/pkg/hostbridge` | [shipping](shipping.md) | Web host embedding bridge |
| `match3` | `github.com/nsgo-dev/nsgo-game/pkg/match3` | [match3](match3.md) | Deterministic match-3 board and level rules |
| `mergegame` | `github.com/nsgo-dev/nsgo-game/pkg/mergegame` | [mergegame](mergegame.md) | Merge chains, generators, orders and a savable merge board |
| `placement` | `github.com/nsgo-dev/nsgo-game/pkg/placement` | [placement](placement.md) | Grid building: footprints with rotations, occupancy on square and hex cells, tag rules, undo and saved layouts |
| `progression` | `github.com/nsgo-dev/nsgo-game/pkg/progression` | [progression](progression.md) | Deterministic progression packs and unlocks |
| `spawn` | `github.com/nsgo-dev/nsgo-game/pkg/spawn` | [spawn](spawn.md) | Deterministic spawn director schedules |
