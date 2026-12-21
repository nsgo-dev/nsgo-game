---
title: Input & Audio
description: Read every input device through named actions and mix effects and music.
group: Core Concepts
order: 21
---

Name what the player does, then bind keys, touches and controller buttons to the name. The game reads the name and works on every device.

```go
actions := input.NewActions()
actions.Bind("left", input.Key("left"), input.KeyCode("KeyA"), input.GamepadButton(gamepad.ButtonDPadLeft))
actions.Bind("right", input.Key("right"), input.KeyCode("KeyD"), input.GamepadButton(gamepad.ButtonDPadRight))
actions.Bind("jump", input.Key("space"), input.MouseButton(core.MouseButtonLeft))
actions.BindAxis("move", "left", "right")
```

Attach the actions to the game's view, call `actions.Step()` at the start of each `Update`, then read them:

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

The same actions can be written in the [project file](project.md), where the editor and players' key bindings use them.

## Play sound

A `Mixer` keeps a master volume and one for each group you name, and remembers what the player chose:

```go
mixer := sound.NewMixer(cx, "sound")
_ = mixer.SetVolume("music", 0.6)
```

Ship sounds in `resources/` as WAV, AAC (`.m4a`) or MP3, or as Ogg Vorbis that [sound](sound.md#ogg-vorbis) decodes itself.

## Read next

| Guide | What it covers |
| --- | --- |
| [input](input.md) | Named actions and axes for keyboard, mouse, touch and controllers, with rebinding and on-screen controls. |
| [sound](sound.md) | Play effects and music through buses, with crossfades, positions and audio effects. |
