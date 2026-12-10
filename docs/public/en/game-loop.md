---
title: Game Loop & Scenes
description: Step the game at a fixed rate, scale it to any window and switch scenes.
group: Core Concepts
order: 17
---

A game is a component that runs a fixed-step loop and draws into one view. `Update` moves the game by the same amount of time every step, and `Draw` asks the view to paint again.

```go
frame := core.NewSignal(cx, 0)
loop := &gameloop.Loop{
	Rate:   60,
	Update: func(dt time.Duration) { world.step(dt) },
	Draw:   func(alpha float64) { frame.Update(func(n int) int { return n + 1 }) },
}
loop.Run(cx)
```

- Change the game only in `Update`, so it plays the same on a 60 Hz and a 120 Hz display and in a test.
- The loop pauses by itself while the app is in the background.

## Draw at one size on every screen

Give the game a virtual resolution and let a `Viewport` scale it to the window:

```go
vp := screen.Viewport{Width: 320, Height: 180, Mode: screen.ModeFit}
view := core.Canvas{
	Draw: func(d *core.Drawing, window core.Size) {
		frame.Get()
		vp.Draw(d, window, func(d *core.Drawing, _ core.Size) { gameScene.Draw(d) })
	},
}
```

## Organize what you draw

A `Scene` draws layers in order. World layers move with the camera; screen layers stay in place:

```go
sc := scene.NewScene(cam)
actors := sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 10))
actors.AddBatch(actorBatch)
```

Keep menus, settings and text fields as ordinary NSGo views above the game view. They bring native text, input methods and screen readers with them.

## Read next

| Guide | What it covers |
| --- | --- |
| [Loop](loop.md) | Run updates at a fixed rate and draw at the display's, with pause, slow motion and headless use. |
| [screen](screen.md) | Fit a virtual resolution to any window, with safe areas, fullscreen and orientation. |
| [scene](scene.md) | World and screen layers, hit testing, scene stacks and transitions. |
