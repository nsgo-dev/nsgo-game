---
title: tween
description: Ease numbers, points and colors over time, in sequence or in groups.
group: 2D Games
order: 38
---

`game/tween` animates numbers, points, colors, custom types, timelines, and `tilemap.Camera` moves deterministically on `gameloop.Loop`'s fixed steps using NSGo's `core.Curve` easing functions and named eases.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/tween"
```

## Creating and stepping a Tween

Construct a `*Tween` with `Float32`, `Float64`, `Point`, `Color`, `Angle`, or generic `New[T]`, optionally chain `Delay`, `Repeat`, and `OnComplete`, and step it via `Update(dt)` (or a `Group`):

```go
var group tween.Group

popup := tween.Float32(0, 1, 300*time.Millisecond, core.EaseOut, func(v float32) {
	banner.ScaleX, banner.ScaleY = v, v
}).Delay(100 * time.Millisecond).
	OnComplete(func() { bannerReady = true })

bob := tween.Float32(0, -6, 600*time.Millisecond, core.EaseInOut, func(y float32) {
	coin.Y = baseY + y
}).Repeat(tween.RepeatForever, true) // yoyo forever

group.Add(popup, bob)

// Inside gameloop.Loop.Update:
group.Update(dt) // finished tweens are removed automatically
```

- **Easing**: a zero `core.Curve` defaults to `core.Linear`.
- **`Repeat(count, yoyo)`**: runs `count` extra passes after the first (`0` plays once; `tween.RepeatForever` or any negative value repeats forever). When `yoyo` is `true`, alternating passes run back from `to` to `from`.
- **Seeking and resetting**: `tw.Seek(at)` jumps to timestamp `at` and applies that exact value without firing `OnComplete`; `tw.Reset()` rewinds to `0` and clears lazily captured start state (so `To`, `By`, `FromCurrent`, and camera tweens re-read their current starting value on the next run, whereas `Seek(0)` keeps the captured start for deterministic scrubbing). Inspect `tw.Done()` and `tw.Duration()`.
- **Angles**: `tween.Angle(from, to, d, curve, set)` interpolates radian angles along the shortest arc across `±π`.
- **Custom types**: use `tween.New[T](from, to, d, curve, lerp, set)` for vectors, transforms, or domain structs.

## Named eases, and reading the start value late

`tween.Ease` is a plain easing function with a full named set covering the sine, quad, cubic, quart, quint, expo, circ, back, elastic, bounce and spring families, each in the `In`, `Out`, `InOut` and `OutIn` variants (`tween.BackOut`, `tween.ElasticOut`, ...). The names match the `interp` values of resource curve keys, so clips and code share the same eases.

`To`, `By` and `FromCurrent` read the start value lazily when the step actually runs, not when it is built, so a step always starts from whatever an earlier step left behind:

```go
// Pop the scale up, then drift up by 40 points — no start values written down.
pop := tween.Sequence().
	Then(tween.To(&coin.Scale, 1.4, 80*time.Millisecond, tween.BackOut)).
	With(tween.By(&coin.Y, -40, 300*time.Millisecond, tween.QuadOut, nil, nil)).
	Build()
```

- `tween.To(&v, target, d, ease)` animates `*v` to `target`.
- `tween.By(&v, delta, d, ease, add, lerp)` animates `*v` to its value at step start plus `delta`; pass `nil, nil` for the built-in types (`float32`, `float64`, `core.Point`, `core.Color`) and supply `add` and `lerp` for custom types.
- `tween.FromCurrent(get, set, target, d, ease)` reads the start through `get` for values that are not a plain field.
- `To` and `FromCurrent` take an optional `lerp` argument for custom types; without one they hold the start value and snap to the target at the end, matching `New`.
- Rewinding a timeline (or `Reset` on the tween) clears the captured start so the next run reads it again.

## Chaining steps with Sequence

`Sequence` builds a `Timeline` without computing start times by hand: `Then` appends a step after the previous block, `With` runs a step in parallel with the last one, `Wait` inserts an interval, `Call` schedules a callback at the cursor and `Loops` repeats the run:

```go
seq := tween.Sequence().
	Then(tween.To(&coin.Scale, 1.4, 80*time.Millisecond, tween.BackOut)).
	With(tween.By(&coin.Y, -40, 300*time.Millisecond, tween.QuadOut, nil, nil)). // parallel with the last step
	Wait(100 * time.Millisecond).
	Then(tween.FromCurrent(getGlow, setGlow, 0, 200*time.Millisecond, tween.ElasticOut)).
	Call(func() { score.Add(1) }).
	Loops(3)

var group tween.Group
group.AddTimeline(seq.Build())
group.SetSpeed(0.25) // slow motion
group.SetPaused(true)

// Inside gameloop.Loop.Update:
group.Update(dt)
```

- `With` starts at the same time as the last `Then`'s step; the cursor advances to the end of the longer of the parallel steps.
- `Loops(n)`: `n <= 0` wraps forever, `n == 1` plays once, larger `n` wraps `n-1` more times. A looping run replays every step identically, so it stays deterministic.
- `Timeline.SetLoops(n)` does the same on any timeline, and `Timeline.SetSpeed(s)` scales its steps; `Group.SetSpeed` and `Group.SetPaused` scale or freeze every tween, timeline, and spring in the group together (for slow motion or pausing with the game). `Group.Bind(cx)` clears the group when the scope ends.

## Coordinating cutscenes with Timeline

`Timeline` places multiple tweens and callback cues on one deterministic clock with play, pause, reverse, loop, and scrub (`Seek`) support:

```go
tl := tween.NewTimeline().
	Add(0, tween.Float32(0, 1, 400*time.Millisecond, core.EaseOut, setFade)).
	Append(tween.Point(startPos, endPos, 800*time.Millisecond, core.EaseInOut, setPos)).
	Call(600*time.Millisecond, func() { playSfx("whoosh") })

tl.Play()

// Inside gameloop.Loop.Update:
tl.Update(dt)
```

- `Add(at, tw)` places `tw` starting at offset `at`; `Append(tw)` places `tw` at the timeline's current `Duration()`.
- `Call(at, fn)` fires `fn` whenever playback crosses `at` (and never fires during `Seek`).
- Control playback with `Play()`, `Pause()`, `Restart()`, `Reverse(bool)`, `SetLoop(bool)` or `SetLoops(n)` for counted runs, `SetSpeed(s)`, and `Seek(at)` (which places every track — before, during, and after its window — at its exact state at `at`).

## Camera choreography

Built-in camera tween helpers animate a `*tilemap.Camera` directly and clamp to `cam.Bounds` whenever set:

```go
// Pan to a boss arena, zoom in, then smoothly hand back to following the player
intro := tween.NewTimeline().
	Add(0, tween.CameraPan(cam, boss.X, boss.Y, 900*time.Millisecond, core.EaseInOut)).
	Add(200*time.Millisecond, tween.CameraZoom(cam, 1.5, 700*time.Millisecond, core.EaseOut)).
	Append(tween.CameraZoom(cam, 1.0, 500*time.Millisecond, core.EaseInOut)).
	Append(tween.CameraFollowTransition(cam, func() core.Point {
		return player.Pos
	}, 600*time.Millisecond, core.EaseInOut))

intro.Play()
```

Available camera tweens:

| Helper | Animates |
| --- | --- |
| `CameraPan(cam, toX, toY, d, curve)` | `cam.X`, `cam.Y` from start position to `(toX, toY)`. |
| `CameraZoom(cam, toZoom, d, curve)` | `cam.Zoom` (treating `<= 0` as `1`) to `toZoom`. |
| `CameraRotate(cam, toRot, d, curve)` | `cam.Rotation` (in radians) along the shortest arc across `±π` to `toRot`. |
| `CameraMove(cam, toX, toY, toZoom, toRot, d, curve)` | Position, zoom, and shortest-arc rotation simultaneously. |
| `CameraFollowTransition(cam, targetFn, d, curve)` | Blends smoothly from the camera's starting position onto a live moving `targetFn()`, ending directly on `targetFn()`. |

Each camera tween captures the camera's starting position, zoom, or rotation when it first runs. Calling `Reset()` clears that captured start so replaying the tween starts from the camera's current state, whereas `Seek(0)` keeps the captured start so scrubbing and timeline restarts stay deterministic.

## Physics-based springs

For live-retargetable motion (hover scales, weapon recoil, camera lead, cursor followers), `Spring`, `Spring2D`, and `SpringAngle` integrate a closed-form analytical damped harmonic oscillator. Trajectories are unconditionally stable and step-rate independent across underdamped (`ζ < 1`), critically damped (`ζ = 1`), and overdamped (`ζ > 1`) regimes, and calling `SetTarget` mid-flight preserves instantaneous velocity with no C1 discontinuity:

```go
cfg := tween.SpringByFreq(3.0, 0.8) // 3 Hz natural frequency, slightly underdamped
scale := tween.NewSpring32(1, cfg, func(v float32) { button.Scale = v })
pos := tween.NewSpring2D(core.Point{}, cfg, func(p core.Point) { cursor.Pos = p })
aim := tween.NewSpringAngle32(0, cfg, func(rad float32) { turret.Angle = rad })

var group tween.Group
group.AddSpring(scale, pos, aim)

// Retarget or kick at any time without resetting velocity:
scale.SetTarget(1.15)
scale.Impulse(2.0)
aim.SetTarget(-math.Pi + 0.1) // shortest arc across ±π

// Inside gameloop.Loop.Update:
group.Update(dt) // honors SetPaused and SetSpeed
```

- **Configuration**: pass `SpringConfig{Stiffness, Damping, Mass, RestEpsilon, VelEpsilon}` directly or derive it via `SpringByFreq(freqHz, dampingRatio)`. A zero `SpringConfig{}` uses critically damped defaults (`Stiffness: 144`, `Damping: 24`, `Mass: 1`, epsilons `1e-4`); explicit positive `Stiffness` with `Damping: 0` runs as an undamped oscillator without claiming settled while oscillating.
- **Lifecycle**: `NewSpring` / `NewSpring32` (scalar), `NewSpring2D` (`core.Point`), and `NewSpringAngle` / `NewSpringAngle32` (shortest-arc radians across `±π`) start settled at their initial value. `SetTarget` and `Impulse` wake a settled spring and re-arm `OnSettle`; `Snap` teleports to rest immediately and invokes the setter without firing `OnSettle`.
- **Group membership**: unlike one-shot tweens and timelines, springs registered via `Group.AddSpring` stay in the group after settling so future `SetTarget` or `Impulse` calls wake them automatically. Remove them explicitly with `Group.RemoveSpring`, `Group.Clear`, or `Group.Bind(cx)`.

## Curves, Bézier paths, and followers

`game/tween` provides arc-length parameterized 2D curves (`QuadraticBezier`, `CubicBezier`, `NewCatmullRom`, `Polyline`, `CurveFromTiledObject`, and multi-segment `BezierPath`) and a deterministic `PathFollower`:

```go
pts := []tween.BezierPoint{
	{Pos: core.Point{X: 0, Y: 0}, Out: core.Point{X: 40, Y: -20}},
	{Pos: core.Point{X: 120, Y: 0}, In: core.Point{X: -40, Y: -20}, Out: core.Point{X: 40, Y: 20}},
	{Pos: core.Point{X: 240, Y: 0}, In: core.Point{X: -40, Y: 20}},
}
path := tween.NewBezierPath(pts, false) // or NewBezierPathWithInterval(pts, closed, bakeInterval)

// Closest point / offset queries (rail cameras, rejoining patrol routes)
offset := path.ClosestDistance(enemyPos)
nearest := path.ClosestPoint(enemyPos)

// Evenly spaced tessellation for drawing rails or placing collectibles
samples := path.EvenPoints(16)

// Deterministic follower with tangent orientation and lateral/longitudinal offsets
follower := tween.NewPathFollower(path, tween.FollowerOptions{
	Speed:           80,
	Loop:            tween.LoopRepeat, // or LoopNone, LoopPingPong
	OrientToTangent: true,
	HOffset:         12, // across tangent (right-hand normal (-ty, tx))
	VOffset:         0,  // along tangent (tx, ty)
})
follower.SeekDistance(offset)
follower.Update(dt)
```

- **`BezierPoint`**: `In` and `Out` are cubic control handle offsets relative to `Pos`. When `closed` is `true` and at least two points are present, an explicit closing cubic segment connects the last anchor back to the first via `points[last].Out` and `points[0].In`.
- **Baked arc length**: `NewBezierPath` bakes a per-segment cumulative arc-length lookup table using 5-point Gauss-Legendre quadrature (default interval `DefaultBezierBakeInterval = 5` points; override with `NewBezierPathWithInterval`). `PointAtDistance`, `TangentAtDistance`, `NormalAtDistance`, `ClosestDistance`, and `ClosestPoint` run with zero heap allocations.
- **Even spacing**: `EvenPoints(spacing)` tessellates the path into points separated by uniform arc-length intervals at most `spacing` (including both endpoints for open paths and omitting the duplicate seam vertex for closed paths).
- **Follower offsets & seeking**: `FollowerOptions.HOffset` shifts `Position()` laterally across the curve tangent (along the right-hand normal `(-ty, tx)` in Y-down 2D space) and `VOffset` shifts it longitudinally along the tangent `(tx, ty)`, while `Distance()` stays the unshifted arc-length offset. Use `Seek(progress)` for `[0, 1]` ratios or `SeekDistance(dist)` to jump directly to a `ClosestDistance` result. To author paths and followers in `.scene.yaml` files, see [Built-in 2D path and follower components](editor.md#built-in-2d-path-and-follower-components-1372).
