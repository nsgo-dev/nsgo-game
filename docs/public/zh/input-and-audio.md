---
title: 输入与音频
description: 用具名动作读取各种输入设备，并混合音效与音乐。
group: 核心概念
order: 21
---

先给玩家的操作命名，再把按键、触控和手柄按钮绑定到这个名字。游戏只读取名字，就能在每种设备上工作。

```go
actions := input.NewActions()
actions.Bind("left", input.Key("left"), input.KeyCode("KeyA"), input.GamepadButton(gamepad.ButtonDPadLeft))
actions.Bind("right", input.Key("right"), input.KeyCode("KeyD"), input.GamepadButton(gamepad.ButtonDPadRight))
actions.Bind("jump", input.Key("space"), input.MouseButton(core.MouseButtonLeft))
actions.BindAxis("move", "left", "right")
```

把动作接到游戏视图上，在每次 `Update` 开头调用 `actions.Step()`，然后读取：

```go
actions.Attach(&view)

loop.Update = func(dt time.Duration) {
	actions.Step()
	hero.X += float32(actions.Axis("move")) * 98 * float32(dt.Seconds())
	if actions.JustPressed("jump") {
		jump.Play(audio.Voice{Volume: 0.8})
	}
}
```

同样的动作也可以写在[项目文件](project.md)中，供编辑器和玩家改键使用。

## 播放声音

`Mixer` 保存主音量和你命名的每个分组的音量，并记住玩家的选择：

```go
mixer := sound.NewMixer(cx, "sound")
_ = mixer.SetVolume("music", 0.6)
```

声音文件放在 `resources/` 中，格式为 WAV、AAC（`.m4a`）或 MP3，也可以是由 [sound](sound.md#ogg-vorbis) 自行解码的 Ogg Vorbis。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [input](input.md) | 键盘、鼠标、触控和手柄的具名动作与轴，支持改键和屏幕控件。 |
| [sound](sound.md) | 通过总线播放音效和音乐，支持淡入淡出、定位和音频效果。 |
