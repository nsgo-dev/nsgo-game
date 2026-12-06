# 测试游戏

NSGo 的测试使用与游戏相同的固定步长和无头路径。单元测试检查规则或系统，`nsgotest` 驱动循环和视图，回放测试保护完整输入运行，`gametest` 黄金测试保护像素。让每项测试保持确定性，这样开发机和 CI 中的失败都能重现。

## 按行为选择测试

| 行为 | 入口 | 比较内容 |
| --- | --- | --- |
| 组件系统或规则 | 普通 Go 测试 | 固定 `dt` 后的组件值和事件 |
| 输入、菜单和循环 | `nsgotest.Start` | 视图状态、回调和 `core.DrawOp` |
| 完整玩家运行 | `replay.LoadFile`、`replay.AssertEndState` | `.replay.yaml` 的确定性最终状态 |
| 精确 2D 绘制 | `gametest.RenderOps`、`AssertGolden` | 黄金 PNG 和差异图 |
| 精灵位置或批处理 | `gametest.ImageDraws`、`AssertSameImages` | 图像矩形、变换、透明度和裁剪 |
| 无 GPU 的 3D 渲染 | `gpu.NewSoftwareRenderer`、`nsgotest` | CPU 参考值和黄金 PNG |
| 长运行或智能体行为 | `go tool game playtest` | 报告、指标、目标和录像 |
| 整个世界状态 | `statedump.Run`、`statedump.Diff` | 确定性 YAML 转储 |

## 用固定步长测试世界逻辑

直接创建世界，用与 `game.Loop` 相同的固定 `dt` 调用系统，为每个随机流设置种子，并断言需要保护的状态：

```go
func TestDamageSystem(t *testing.T) {
	world := entities.NewWorld()
	player := world.Spawn()
	enemy := world.Spawn()
	entities.Set(world, player, Health{HP: 10})
	entities.Set(world, enemy, ContactDamage{Amount: 3})

	DamageSystem(world, time.Second/60)

	health, _ := entities.Get[Health](world, player)
	if got := health.HP; got != 7 {
		t.Fatalf("health = %d, want 7", got)
	}
}
```

过程化行为使用固定种子的 `random.Stream`。见[确定性](determinism.md)，其中说明了如何避免 map 遍历、浮点计算和 goroutine 改变模拟结果。

## 用 `nsgotest` 测试循环和输入

`nsgotest` 挂载根节点而不打开窗口。`Start` 接收根构造函数，`Advance` 推进测试时钟并运行显示帧，`Find` 按 `TestID` 或文本查找视图：

```go
func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestMenuOpens(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Size(360, 640))
	app.Advance(time.Second / 60)
	app.Find("text:Play")
	ops := app.Find("game-canvas").Ops
	_ = ops
}
```

通过同一个 `input.Actions` 驱动输入。`Trigger` 注入一个固定步长的按下事件，`Step` 推进边沿状态。触摸、鼠标和手柄快照使用 [input](input.md) 的辅助函数，完整示例见[教程](tutorial.md)。

## 测试绘制结果

`nsgotest` 的画布记录 `core.DrawOp`，画布视图的 `Drawing` 保存最近一帧的绘制。把这个 drawing 交给 `gametest.RenderOps` 做确定性软件渲染，再和 `testdata/golden/` 中的黄金 PNG 比较：

```go
func TestHUDGolden(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Size(320, 180))
	app.Advance(time.Second / 60)
	drawing := app.Find("game-canvas").Drawing
	frame := gametest.RenderOps(320, 180, drawing)
	gametest.AssertGolden(t, "hud", frame)
}
```

像素不匹配时，黄金文件旁会留下 `<name>.got.png` 和 `<name>.diff.png`。差异图把相同像素变暗，并用洋红色标出变化像素。CI 可设置 `GOLDEN_DIFF_DIR` 上传失败图像。只有检查过渲染变化后才更新黄金：

```sh
go tool nsgo test ./path/to/game -update-golden
UPDATE_GOLDEN=1 go tool nsgo test ./path/to/game
```

如果要测试精灵位置而不是精确像素，用 `gametest.ImageDraws(drawing)` 和 `AssertSameImages`。它们同时读取 `DrawImageFrom` 和 `DrawAtlas`，比较源矩形、变换后的角点、透明度、混合、着色、采样和裁剪。`AssertOpsGolden` 适合直接从绘制操作开始的测试。完整 API 见 [gametest](gametest.md)。

## 用回放测试输入运行

用 `replay.NewRecorder` 记录运行，把结果保存为可读的 `.replay.yaml` 并提交到 `testdata/`。实时游玩、录制和回放使用同一个 `replay.ActionSource` 更新函数：

```go
func TestBossReplay(t *testing.T) {
	rec, err := replay.LoadFile("testdata/boss-bug.replay.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := SimState{Score: 1200, Cleared: true}
	replay.AssertEndState(t, rec, want, nil, func(seed uint64, src replay.ActionSource) (func(time.Duration), func() SimState) {
		sim := newGameSim(seed)
		return func(dt time.Duration) { sim.Step(src, dt) }, func() SimState { return sim.Snapshot() }
	})
}
```

运行 `go tool game replay` 播放指定目录的每个录像，并运行名称包含 `Replay` 的测试。编辑录像和诊断步长不一致见 [replay](replay.md)，最终状态过大时见 [statedump](statedump.md)。

## 没有 GPU 时测试特效和 3D

有 CPU 参考实现的特效可不依赖窗口或 GPU 测试。构造输入帧，调用 `postfx.Chain.Reference` 或效果的 `Reference` 函数，再用 `gametest.AssertGolden` 比较结果。[postfx](postfx.md) 介绍参考路径和 uniform。

3D 参考测试使用软件渲染器和 CPU 方程。`render3d` 比较 `EvaluateMaterial`、`ShadePoint` 等函数与 GPU 输出和黄金 PNG。使用 `nsgotest.NoGPUCompute` 可同时覆盖 WebGL 2、OpenGL ES 3.0 和完整软件设备，见 [render3d](render3d.md)。

## 智能体、长运行和状态转储

在 `playtest.yaml` 描述带种子的无头运行，添加调用 `playtest.RunTest` 的 `playtest_test.go`。指标记录事件、计数器、计时器和结果。`go tool game playtest` 写出确定性的 `playtest.report.yaml` 与每次运行的 `.replay.yaml`，失败的智能体运行可以变成回放回归测试。见 [playtest](playtest.md)。

需要整个世界的测试可用 `statedump.Run` 运行录像，用 `statedump.Diff` 比较规范 YAML。转储包含已注册实体组件、场景状态和游戏自有值，比二进制快照更适合审查。

## 在本地和 CI 中运行

使用 NSGo 包装器运行测试：

```sh
go tool nsgo test ./pkg/gametest
go tool nsgo test ./...
go tool nsgo check
```

包装器提供仓库要求的构建标签、链接器设置和目标检查。CI 在 GitHub 的 Ubuntu 与 macOS runner 上运行 Go 测试，并检查示例和模板。录像与黄金 PNG 应保持小型、确定性并提交到仓库，正常测试不要重新生成黄金图像。

新逻辑先写单元测试，玩家路径再加循环或回放测试，影响渲染时再加黄金或结构化绘制测试。包指南提供 API 细节：[gametest](gametest.md)、[replay](replay.md)、[playtest](playtest.md)、[statedump](statedump.md) 和[确定性](determinism.md)。

### trimpath 下的测试路径

仓库的 fixture 测试和示例资源生成器根据文档规定的工作目录解析路径，因此可安全地使用 `-trimpath` 运行（包括 `go test -trimpath ./pkg/pixelfx/...`）；只有确实缺少嵌套参考模块时，pixelfx 奇偶测试才会跳过。
