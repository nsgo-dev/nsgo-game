---
title: Shell2D 模板
description: 把游戏作为普通 NSGo 应用中的一页。
group: 项目模板
order: 186
---

彗星捕手是一个把游戏作为其中一页的普通 NSGo 应用。主页、设置、统计和制作人员是 `base.Nav` 栈上的 NSGo 页面，由 NSGo 深色主题下的 `ui` 控件组成；“开始”会推入一个单屏的躲避与收集游戏：在场地底部操控飞船，接住落下的星星、躲开彗星，一局持续越久，落得越快。当游戏只是一个更大应用的一部分，或者你已经有一个应用、想往里加一个游戏时，从这个模板开始。

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template shell2d mygame
```

## 演示内容

- 游戏作为 `base.Nav` 的一个路由：它的页面挂载游戏组件，并在页面的作用域上运行 `gameloop.Loop`。
- 被推入的页面覆盖时暂停，回到栈顶时继续，页面离开时停止。
- 未完成的一局保存在存档槽中，在主页以“继续”提供。
- 只有一个设置存储 `save.DefaultSettingsStore`：由 NSGo 的 `ui.Tabs`、`ui.Slider` 和 `ui.Switch` 写入，并通过 `save.SettingsTargets` 应用到游戏的 `sound.Mixer`、`input.Actions`、语言和 `a11y.Assist`。
- 在“操作”标签页为键盘和手柄重新绑定游戏的动作。
- 统计（最高分、已玩局数、总游玩时间）保存在带版本的 `save.Store` 中。
- 以固定步长从种子确定性地运行，由 `random.CheckSteps` 检查。
- 用 `nsgotest` 通过触屏、键盘和手柄完整游玩。

街机游戏的参数在 `data/tuning.yaml`，制作人员页面在 `data/credits.yaml`，默认按键是 `game.yaml` 的输入映射，各页面的文字在 `strings/en.yaml` 和 `strings/zh.yaml`。美术和音效来自[占位素材包](placeholder.md)。

## 游戏页面

`play.go` 中的 `playPage` 在“开始”或“继续”推入路由时构建游戏页面，页面的生命周期就是游戏的生命周期：

- **被覆盖：**推到它上面的页面（例如设置）不会卸载它，因为 `base.Nav` 为每个路由保留一个作用域，窗口也仍在前台，所以循环会继续运行。页面在一个 effect 中把自己在栈中的位置与 `Nav.Depth` 比较，不在栈顶时调用 `Loop.SetPaused(true)`。`Loop.OnPause` 让 `sound.Mixer` 一起暂停，并在恢复时重置输入动作，使暂停期间按住的键不会生效。`Loop.PauseOnLeave` 不适用于这种情况：它针对窗口离开前台，并且按设计是粘滞的。
- **回到栈顶：**同一个 effect 调用 `Loop.SetPaused(false)`，恢复时不会补跑积压的步长。期间修改的设置在修改时就已应用，所以新的音量和按键从第一步起生效。
- **离开：**返回（标题栏按钮、Esc、退格键或手柄东键）弹出路由，页面的作用域随之销毁，`Loop.Run` 也随之停止。作用域上的清理函数，以及应用进入后台时的 `Loop.OnLeave`，会把未完成的一局写入 `run` 槽，主页据此显示“继续”。清理函数还会恢复混音器，这样页面在被覆盖时被销毁（例如在设置页下调用 `Nav.PopToRoot`），下一局也不会没有声音。结束的一局计入统计，并从槽中删除。
- **手柄：**根节点上的 `gamepad.EnableFocusNavigation` 让十字键在页面控件之间移动焦点，南键按下，东键返回。一局进行中且游戏页面在栈顶时，页面持有 `gamepad.CaptureInput`，十字键改为操控飞船；Start 键打开设置，东键通过游戏自己的 `back` 动作离开。

要推入路由，而不是替换栈顶：被替换的页面会被销毁，回来时游戏会从头开始。

## 设置

`app.go` 中的 `shell.change` 是修改设置的唯一途径：它编辑一份副本，通过 `save.Apply` 应用到各个目标（`Sound` 对应混音器，`ApplyBindings` 对应输入动作，`ApplyLocale` 对应文字的 `l10n.Localizer`，`ApplyAccessibility` 对应游戏读取的 `a11y.Assist`），然后保存。游戏通过辅助对象和输入动作读取同一个存储，两者不会出现分歧。静音把混音器的主音量设为 0，而设置里保留取消静音后恢复的音量。

在“操作”标签页按下某个绑定的按钮后，会等待下一个按键或手柄按钮。开始等待时已按住的键（例如按下该按钮的回车或南键）在松开前会被忽略；Esc 会结束等待，而不是离开页面。一个键或按钮绑定到某个动作后，会从其他动作上移除；键盘按键按名称（`key:a`）和按位置（`keycode:KeyA`）都会移除，因为 `game.yaml` 按位置绑定了 A 和 D。

## 把游戏路由加入已有应用

要把游戏加入你自己的应用，复制 `play.go`、`run.go`、`draw.go` 和 `data/tuning.yaml`，并为你的应用提供页面从 `shell` 读取的内容：

1. 在你的 `base.Nav` 中为游戏增加一个路由，用 `Nav.Push` 推入；在 `Stack` 回调中用 `playPage(cx, resume, depth)` 构建页面，并传入回调得到的 `depth`。
2. 一个 `save.DefaultSettingsStore`、一个 `sound.Mixer`、一个按你的输入映射绑定的 `input.Actions`，以及用 `a11y.NewAssistFromSettings` 从该存储创建的 `a11y.Assist`，都在应用根部创建一次，使你自己的设置页写入的正是游戏读取的内容。
3. 一个用于对局存档槽和统计的 `save.Store`；如果你的应用支持手柄，在根部调用 `gamepad.EnableFocusNavigation`。
4. 把游戏的文字加入你的 `l10n.Catalog`。

应用自己的代码（页面、设置控件、导航）用 NSGo 写，游戏的代码（`gameloop.Loop`、`input.Actions`、`sound.Mixer`、对局）放在页面之后：页面就是两者的边界。

## 测试

`app_test.go` 用 `nsgotest` 完整游玩应用：用触屏从主页玩完一局并更新统计；用键盘在对局中打开设置，检查循环在被覆盖时不前进，调低音量并重新绑定“向左移动”，再用新按键操控；用手柄重新绑定到西键，用东键离开，检查循环已停止并继续这一局；以及在同一份存储上重启应用。`run_test.go` 检查规则、其确定性，以及保存的一局能像从未离开一样继续。用 `go tool nsgo test ./...` 运行。
