---
title: particles
description: Emit deterministic 2D and 3D particles from YAML.
group: 2D Games
order: 44
---

`game/particles` provides deterministic, seeded particle emitters for both 2D (`Emitter`, batched into a single `core.Drawing.DrawVertices` call per emitter) and 3D (`Emitter3D` + `GPUParticles3D`, drawn in a single instanced `gpu.View` draw call).

```go
import "github.com/nsgo-dev/nsgo-game/pkg/particles"
```

Two emitters configured with the same fields and `Seed` and stepped with identical `dt` produce bit-for-bit identical particles and draw operations.

## Configuring an Emitter

Configure an `Emitter` with an `Atlas`, one or more `Frames`, spawn shape, motion parameters, and lifetime curves:

```go
fire := &particles.Emitter{
	Atlas:        fxAtlas,
	Frames:       []sprite.Frame{fxAtlas.Frames["spark_0"], fxAtlas.Frames["spark_1"]},
	X:            160,
	Y:            120,
	Shape:        particles.Circle(6),
	Rate:         45, // particles per second
	MaxParticles: 128,
	LifetimeMin:  300 * time.Millisecond,
	LifetimeMax:  700 * time.Millisecond,
	SpeedMin:     20,
	SpeedMax:     65,
	AngleMin:     -math.Pi*0.75,
	AngleMax:     -math.Pi*0.25,
	GravityY:     -30, // rise upward
	SizeCurve: particles.FloatCurve{
		{T: 0, Value: 0.6},
		{T: 0.3, Value: 1.2},
		{T: 1, Value: 0},
	},
	AlphaCurve: particles.FloatCurve{
		{T: 0, Value: 1},
		{T: 1, Value: 0},
	},
	Seed: 42,
	Z:    20,
}
```

Step the emitter in `gameloop.Loop.Update` and draw it in `core.Canvas.Draw`:

```go
// In Loop.Update:
fire.Update(dt)

// In Canvas.Draw:
fire.Draw(d)
```

- `MaxParticles` defaults to `256` when `<= 0`.
- `LifetimeMin` and `LifetimeMax` default to `1s` when both are `0`.
- `AngleMin` and `AngleMax` are in radians clockwise from `+X`.
- `InitialRotationMin`/`Max` and `RotationSpeedMin`/`Max` control starting angle and angular velocity in radians / radians per second.
- `GravityX` and `GravityY` are world-space: a rotated `SpaceLocal` emitter's particles still fall the same way.

## Emission shapes

`Emitter.Shape` determines where new particles spawn relative to `(X, Y)`:

| Shape | Spawn distribution |
| --- | --- |
| `Point()` | Exactly at `(X, Y)` (the zero value of `Shape`). |
| `Circle(radius)` | Uniformly over a disk of `radius` centered on `(X, Y)`. |
| `Ring(radius)` | Uniformly on the circumference of a circle of `radius`. |
| `Annulus(innerRadius, outerRadius)` | Uniformly by area between `innerRadius` and `outerRadius` (`Circle(outerRadius)` when `innerRadius <= 0`). |
| `Rect(width, height)` | Uniformly inside a `width × height` rectangle centered on `(X, Y)`; call `.Outline()` for length-weighted perimeter emission. |
| `Line(length)` | Uniformly along a horizontal segment of `length` centered on `(X, Y)` (rotated by `Emitter.Rotation` or `Shape.Rotation`). |
| `Points(points)` / `PointsWithNormals(points, normals)` | Uniformly picks from explicit local 2D positions (and optional outward normals for radial angle mode). |
| `ImageMask(img, alphaThreshold)` / `ImageMaskOutline(img, alphaThreshold)` / `ImageMaskFromFS(fsys, path, alphaThreshold, outline)` | Bakes opaque pixels (`alpha >= alphaThreshold`, 0 defaults to 0.5) or boundary pixels of a PNG/JPEG/WebP image into a deterministic centered point list. |

`Circle`, `Ring` and `Annulus` accept `.Arc(radians)` in `(0, 2π]` measured from local `+X`. Every 2D `Shape` also supports local `Offset`, `Rotation` (radians, clockwise on screen), and `Scale` (zero means `(1, 1)`), applied before `Emitter.Rotation` and `(X, Y)` to spawn positions and shape outward directions only. Set `Emitter.AngleMode` to `AngleModeRadial` (`angleMode: radial`) to add `[AngleMin, AngleMax]` as an offset from the shape's outward radial direction at each spawn position. Inspect a `Shape` with `Kind()` (`"point"`, `"circle"`, `"ring"`, `"rect"`, `"line"`, `"points"`, `"image"`), `Radius()`, `InnerRadius()`, `Width()`, `Height()`, `Length()`, `ArcAngle()`, `Points()`, `PointNormals()`, `ImagePath()`, `AlphaThreshold()`, `IsOutline()`, and `MaskPoints()`. `WithInnerRadius(r)` returns a circle or ring with a new inner radius and keeps its kind, as a YAML `circle` with `innerRadius` loads.

## Lifetime curves

Curves evaluate a particle's normalized age `t = Age / Lifetime` in `[0, 1]` between stops ordered by `T`:

- **`SizeCurve` (`FloatCurve`)**: uniform sprite scale over life (empty = `1`), optionally paired with `ScaleMin`/`ScaleMax` (2D per-particle scale multiplier) and `SizeCurveMax` ("random between two curves").
- **`AlphaCurve` (`FloatCurve`)**: opacity over life (empty = `1`), optionally paired with `AlphaCurveMax`.
- **`RotationCurve` (`FloatCurve`)**: additive rotation in radians over life (empty = `0`), optionally paired with `RotationCurveMax`.
- **`ColorCurve` (`ColorCurve`)**: RGBA interpolation stored on `Particle.Color` (empty = opaque white). `Draw` tints each particle's sprite by the color's RGB, and multiplies its alpha channel with `AlphaCurve`. Optional `StartColor` (`ColorCurve`) samples a random gradient point once at spawn and multiplies it component-wise with `ColorCurve` (2D) or `Color`/`ColorCurve` (3D).
- **Per-stop easing (`Ease CurveEase`)**: each `FloatStop` and `ColorStop` accepts optional `Ease` (`EaseLinear` default, `EaseStep`, `EaseSmooth`, `EaseIn`, `EaseOut`; YAML `ease: linear|step|smooth|easeIn|easeOut`) applied to the segment starting at that stop.
- **Rate over time (`RateCurve`, `RateCurveDuration`)**: when both are set on 2D `Emitter` or 3D `Emitter3D` / `GPUEmitter3D`, effective emission rate is `Rate * max(0, RateCurve.At(elapsed / RateCurveDuration))`, holding the last stop after `RateCurveDuration` and multiplying any `"rate"` effect binding.

```go
glow := particles.ColorCurve{
	{T: 0, Color: core.RGBA(0xffd166, 1)},
	{T: 1, Color: core.RGBA(0xef476f, 0)},
}
```

## Bursts, inspection, and reset

For one-shot impacts (explosions, coin pickups, dust puffs), leave `Rate: 0` and call `Burst(count)`:

```go
sparks.X, sparks.Y = hit.X, hit.Y
sparks.Burst(24) // emits immediately, stopping at MaxParticles
```

For timed or repeating bursts, configure `Bursts` (`[]Burst`, YAML key `bursts`) with `Time` (delay from start/reset), `Count` (minimum particles per trigger), optional `CountMax` (uniform inclusive integer range `[Count, CountMax]`), `Cycles` (`0` or `1` for one-shot, `> 1` for a fixed repeat count, `< 0` to repeat indefinitely), `Interval` (time between cycles), and optional `Probability` (`0` or `1` always fires; `(0, 1)` rolls once per firing, with skipped firings still counting toward `Cycles`). `Update(dt)` fires due bursts deterministically, `ReloadConfig` updates burst schedules without clearing live particles, and `Clear()` / `Reset()` reset the schedule clock.

Set `Overflow` (`overflow: drop|killOldest`) to control capacity behavior at `MaxParticles`: `OverflowDrop` (default) drops new spawns while full, whereas `OverflowKillOldest` silently evicts the oldest live particles to make room without firing death events or death sub-emitters. For gameplay-driven spawns without moving the emitter, call `Emitter.Emit(count, EmitParams{...})` (or `Emitter3D.Emit` / `GPUEmitter3D.Emit` / `SimulatedEmitter3D.Emit` with `EmitParams3D`) to override position (`HasPosition`), velocity (`HasVelocity`), `Color`, `Size`, or `Lifetime` per call while respecting `Shape`, `MaxParticles`/`Overflow`, hierarchy budgets, and `ReduceFlashes`.

For strobe-like emitters, wire `Emitter.ReduceFlashes` (or `Emitter3D.ReduceFlashes`) to `assist.ReduceFlashes`: while it reports true, scheduled and manual bursts are rate-limited to at most `MaxReducedBurstsPerSecond` (3) per rolling simulated second, particle and trail opacity is capped at `ReducedFlashAlpha` (0.25), and saturated-red particle and trail colors (`R/(R+G+B) >= 0.8`) are desaturated to gray of equal relative luminance. Child sub-emitters, nested ones included, inherit `ReduceFlashes` unless they set their own.

Other methods on `*Emitter`:

- `Count()`: number of currently live particles.
- `Particles()`: live `[]Particle` slice in spawn order (backed by internal storage; copy if retaining a snapshot).
- `Clear()`: removes live particles and resets the fractional emission accumulator without resetting the PRNG.
- `Reset()`: clears live particles and re-seeds the PRNG from `Seed` for exact replay.

## Emitter definitions in YAML

An emitter's configuration can live in a YAML file that people and tools edit and review as text. The keys are the `Config` field names in lower camel case, `version: 1` comes first, and fields left at their zero value are omitted. A few are always written even at their default: `space` and `shape`, a sub-emitter's `trigger` and `config` (whose `space` and `shape` are written too), and `collision.mode` when a `collision` block is present:

```yaml
version: 1
x: 160
y: 120
space: world
shape:
  kind: circle
  radius: 6
rate: 45
maxParticles: 128
lifetimeMin: 300ms
lifetimeMax: 700ms
gravityY: -30
sizeCurve:
  - t: 0
    value: 0.6
  - t: 1
    value: 0
colorCurve:
  - t: 0
    color: "#ffd166ff"
  - t: 1
    color: "#ef476f00"
seed: 42
frameNames:
  - spark_0
  - spark_1
subEmitters:
  - trigger: death
    burstCount: 6
    config:
      space: world
      shape:
        kind: ring
        radius: 8
      lifetimeMin: 100ms
      lifetimeMax: 200ms
```

```go
cfg, err := particles.LoadConfigFS(assets, "fx/fire.yaml")
if err != nil {
	return err
}
fire := &particles.Emitter{Atlas: fxAtlas}
fire.ReloadConfig(cfg) // frameNames resolve against fire.Atlas
```

- `LoadConfigFile`, `LoadConfigFS` and `UnmarshalConfigYAML` read a definition; `SaveConfigFile` and `MarshalConfigYAML` write one.
- Saving is deterministic: keys keep a fixed order, indentation is two spaces, and a definition loaded and saved again comes back byte for byte when it is already in that form.
- Loading refuses a `version` other than `FormatVersion` or one inside a sub-emitter's `config`, sub-emitter nesting deeper than 4 levels, unknown keys, duplicate keys, a key with no value, a second YAML document, a fraction in an integer field such as `maxParticles: 12.7`, negative `maxParticles`/`rate`/`lifetimeMin`/`lifetimeMax`/`bursts[].count`/`bursts[].countMax`/`subEmitters[].burstCount`/`trail.maxPoints`, values above the package ceilings (`MaxParticlesLimit` = 100,000 for 2D/CPU `maxParticles`, bursts, and sub-emitter counts; `MaxRateLimit` = 100,000 for `rate`; `MaxTrailPointsLimit` = 512 for `trail.maxPoints`), and a shape size that does not apply to its kind, such as `width` on a `circle`. Leaving `maxParticles` at `0` keeps the 256 default, omitting `rate` disables continuous emission, and runtime storage grows geometrically on demand up to `maxParticles`.
- Durations are strings in Go's `time.Duration` form, such as `500ms` or `1m30s`; a bare number is refused because its unit would be ambiguous.
- Colors are quoted `"#rrggbb"` (opaque) or `"#rrggbbaa"` strings. Quote them: an unquoted `#` starts a YAML comment, and loading reports the key as having no value.
- `shape.kind` is `point`, `circle`, `ring`, `rect`, `line`, `points` or `image` (`circle` and `ring` accept optional `innerRadius` and `arc` in `(0, 2π]`, `rect` accepts `emitFrom: volume|outline`, `line` takes `length`, `points` takes non-empty `points` and optional matching `normals`, `image` takes a relative `path`, optional `alphaThreshold` in `[0, 1]` and `outline`, and every shape accepts local `offset`, `rotation` and `scale`); `angleMode` is `fixed` (default) or `radial`; `space` is `world` or `local`; `blend` is `alpha` (default), `additive`, `multiply` or `screen`; `drawOrder` is `oldestFirst` (default, newest on top) or `youngestFirst` (oldest on top); `z` orders emitters in stable ascending `Z` order in `System.Draw`, `EffectPlayer.Draw`, and scenes (where each effect slot sorts as its own drawable at `object z + slot z`, interleaving with sprites); `collision.mode` is `none`, `stop`, `bounce`, `stick` or `kill`, with optional `lifetimeLoss` in `[0, 1]`, `minKillSpeed` (>= 0), and `colliders` (`plane` with `point: [x, y]` and non-zero `normal: [nx, ny]`, `rect` with `x`/`y`/`width`/`height`, or `circle` with `x`/`y`/`radius`, decoded into a `MultiCollider`); a sub-emitter's `trigger` is `birth`, `death` or `collision`. `LoadConfigFile` and `LoadConfigFS` resolve and bake `kind: image` masks automatically (or call `Config.ResolveImageMasks(fsys)` after `UnmarshalConfigYAML`).
- In a sub-emitter's `config`, `space: world` spawns child particles directly in world coordinates at the trigger point, while `space: local` anchors each child burst's local frame at its own trigger point so later triggers never drag already-live children, and rotates inherited parent velocity into that local frame.
- A sub-emitter's child emits only the bursts its parent triggers, so `rate` and `bursts` in its `config` are ignored, in 2D and 3D. A `seed` of 0 in its `config` derives the child's seed from the parent's `seed` and the rule's position, so siblings differ and `Reset`, `ReloadConfig` and `EffectPlayer.Play` replay the same child particles.
- Setting `Collision.Collider` from Go replaces the loaded collider (wrap both in `MultiCollider` to combine); `ReloadConfig` installs file `colliders` when present, preserves a runtime-set `Collider` when the reloaded config defines none, and clears a previously file-loaded collider when removed from the file. In a scene (`ObjectDoc.Particles`), `collision: {tilemap: <layer>}` binds the emitter or effect to that layer's solid tiles via a `TileGridCollider` during `Build`; the layer must be an orthogonal tilemap with square tiles. A trail texture is saved by its URI (`trail.textureURI`).
- `MarshalConfigJSON` and `UnmarshalConfigJSON` encode the same schema as JSON for programs that exchange definitions as JSON; files people write are YAML.
- Its JSON Schema is published at `https://nsgo.games/schemas/particles.v1.json` (`particles.SchemaURL`; see [Schemas for YAML files](schemas.md)). Emitter files (`*.particles.yaml` / `*.emitter.yaml`) can also be authored interactively with live preview in the [Particle emitter editor](editor.md#particle-emitter-editor-883) and placed directly on objects in version 2 scenes (`ObjectDoc.Particles`).

### Hot reload

`HotConfig` keeps a definition and pushes changes to bound emitters without resetting live particles, the PRNG, attachments or runtime colliders. `ReloadBytes` takes the bytes a watcher such as `tooling/hotreload` delivers, and `ReloadHook` suits watchers that pass a path; a definition that fails to load returns an error and leaves the current one in place.

```go
hot, err := particles.LoadHotConfigFile("fx/fire.yaml")
if err != nil {
	return err
}
hot.Bind(fire)
watcher.Watch("fx/fire.yaml", func(data []byte) {
	if err := hot.ReloadBytes(data); err != nil {
		log.Printf("fx/fire.yaml: %v", err)
	}
})
```

From a background goroutine, call `StageBytes` and apply the staged definition on the game loop with `Flush`.

## Effect files

An effect file groups several emitters that play as one effect, such as the flash, sparks and smoke of an explosion, and declares the typed parameters the game sets on it. `UnmarshalEffectYAML` reads one into an `Effect` and `MarshalEffectYAML` writes it back, with the same deterministic saving as emitter definitions (parameters sorted by name):

```yaml
version: 1
emitters:
  - config:
      space: world
      shape:
        kind: circle
        radius: 6
      rate: 45
      lifetimeMin: 300ms
      lifetimeMax: 700ms
    duration: 200ms
  - file: fx/sparks.particles.yaml
    offsetX: 4
    offsetY: -2
    delay: 50ms
    minQuality: medium
params:
  speed:
    type: float
    float: 1.5
  tint:
    type: color
    color: "#ff8800ff"
```

- Effect-level lifecycle fields are optional and zero by default: `loop` restarts the timeline after `duration` (defaulting to the longest emitter window), `delay` waits before starting emitters, `prewarm` simulates deterministically in `DefaultPrewarmStep` increments on `Play` (with `OnEvent` suppressed), `speedScale` scales simulation `dt` (`0` uses `1`), and `onFinished` (`none`, `disable`, `hide`, `destroy`) sets the default scene stop action. Standalone 2D and 3D emitter files also accept `prewarm`.
- Each emitter has exactly one of `file`, a slash-separated path of an emitter definition relative to the asset root, and `config`, an inline definition in the emitter file schema without its `version`.
- `offsetX` and `offsetY` move the emitter from the effect's origin, `delay` is when it starts after the effect does, `duration` is how long it emits (zero for as long as the effect plays), and `minQuality` is the lowest quality level it plays at (`low`, `medium` or `high`; omitted for every level). `delay` and `duration` are duration strings and may not be negative.
- A parameter's `type` is `float`, `int`, `color` or `vec2`, and its default sits under the key of that type: a number, an integer, a quoted `"#rrggbb"` or `"#rrggbbaa"` color, or a list of two numbers. A value under another type's key, a missing value, and a value that is not finite are refused.
- `Effect.SetParam(name, value)` sets a declared parameter to a `float64` or `float32`, an `int`, a `core.Color`, or a `[2]float32`, and refuses an undeclared name or a value of the wrong type without changing the parameter. `Effect.Validate` reports what `MarshalEffectYAML` would refuse.

### Playing an effect

`particles.NewEffectPlayer` builds the live emitters of an effect from its inline configs and its `file` emitters, which it loads through `particles.EffectFiles` (`Particle2D` for emitter files and `Particle3D` for 3D emitter files). `Play(x, y)` starts it at a world position, `SetTransform` moves and rotates it (turning every 2D and 3D emitter's position and offsets about the effect's origin, and each 3D emitter's orientation about Z), `Update` steps it from the game's fixed step, and `Draw` draws its 2D emitters into a `core.Drawing`, multiplied by `EffectPlayer.Tint` on top of each emitter's own `Tint`, trails included. Each emitter starts at its `delay`; it stops emitting at `delay + duration`, or when `Stop` is called for a zero duration, and its live particles keep ageing after emission ends. Once every emission window has ended (or `Stop` was called) and `TotalCount()` (2D plus 3D particles and sub-emitters) and trails reach zero, `Playing()` turns `false`, `Finished()` turns `true`, and `OnFinished` fires once per `Play`. `StopAndClear()` / `Clear()` kill all live 2D, 3D, sub-emitter and trail state in the same frame; `SetPaused`, `SetSpeedScale`, `Seek(t, step)` and `Simulate(d, step)` control simulation time on `EffectPlayer`, `Emitter` and `Emitter3D` (which also expose `Active()` and `IsEmitting()`). `SetQuality(level)` compares every emitter's `minQuality` against a `quality.Level`; a player starts at `High`, so every emitter plays until the game says otherwise.

`Effect.SetParam` (or `SetParamValue` for a YAML-decoded number, quoted color or list) changes a parameter, and the player applies the change on its next `Update`. Any numeric or color field of an inline config may be written as `{param: name}` or `{param: name, scale: k}`, including the emitter's `offsetX`, `offsetY` (and `offsetZ` in 3D) and fields inside curves, bursts, collision and trail settings:

```yaml
version: 1
emitters:
  - config:
      rate: {param: rate, scale: 0.5}
      speedMin: {param: speed}
      colorCurve:
        - t: 0
          color: {param: tint}
    offsetX: {param: offset}
params:
  rate:
    type: float
    float: 90
  speed:
    type: float
    float: 40
  tint:
    type: color
    color: "#ff8800ff"
  offset:
    type: float
    float: 6
```

A binding's parameter must have the field's type: a `float` parameter for a numeric field (including 3D `attractors`, `turbulence`, `colliders`, `trail` and `subEmitters` fields, with `trail.lifetime` in seconds), an `int` parameter for a whole-number field such as `maxParticles`, a `vec2` parameter for a two-number vector field such as `shape.offset` or `shape.scale`, and a `color` parameter for a color field. A float, int or vec2 binding may carry a `scale` that multiplies the value, and an int result is rounded. A binding to an undeclared parameter, or to a field of another type, is refused when the file loads, so `game check` reports it. A binding to a shape size must match the shape kind that declares it: a `circle` or `ring` takes `radius` and `innerRadius`, a `rect` takes `width` and `height`, a `line` takes `length`, and a `point` takes no size, so a size of another kind is refused rather than silently changing the shape.

### Particle events

An emitter can report its particle deaths and collisions to the game. Opt in per emitter and cap the rate per second:

```yaml
emitters:
  - config:
      # ...
      collision:
        enabled: true
        mode: kill
    events:
      death: true
      collision: true
      maxPerSecond: 30
```

`EffectPlayer.OnEvent(func(particles.Event))` then receives each permitted event with its `Kind` (`EventDeath` or `EventCollision`), the emitting index in `Emitters` (`Emitter`), the world position `X`, `Y` and velocity `VX`, `VY`. `maxPerSecond` counts per emitter in one-second windows; zero reports every event. A collision under `mode: kill` reports both the collision and the death, as the two things that happened.

### Culling

`EffectPlayer.SetCull(particles.EffectCull{View: cam.VisibleBounds(), Viewer: core.Point{X: cam.X, Y: cam.Y}, MaxDistance: 600})` culls the effect by a camera's world rectangle, by distance from a viewer point, or both. A culled player does not step, so its particles and elapsed time freeze and it resumes where it stopped; `Culled` reports the current decision, and `Draw` skips a culled effect as well. The effect's bounds cover what it draws: each 2D particle's frame at its size, velocity stretch and rotation, every trail point at the trail's width, and every live 3D particle at its size and stretched length, so a long streak or a plume away from the origin keeps the effect stepping while any of it is in view.

### 3D emitters and scenes

The file holds 3D emitters in a second list, `emitters3d`, with the same keys: `file` names a 3D emitter definition, `config` is an inline 3D emitter definition without its `version`, and `offsetX`, `offsetY`, `offsetZ`, `delay`, `duration` and `minQuality` behave as in 2D. A player steps them, positions them with `SetTransform3D` and exposes them through `Emitters3D`; 3D scene objects can place an effect directly with `particles3d: {effect: ..., params: ...}` for `scenemodel.Renderer` to draw every slot's billboard, mesh and trail passes, and `cuefx` plays effect files through `EffectPlayer` honoring `delay`, `duration`, `minQuality` and per-cue `params`. 3D emitters report no particle events.

A scene object can play a whole effect and set its parameters per object:

```yaml
- id: blast
  x: 120
  y: 80
  particles:
    effect: fx/explosion.effect.yaml
    atlas: fx
    params:
      tint: "#ff8800ff"
      rate: 120
```

`sceneformat.Build` and `BuiltScene.Instantiate` build an `EffectPlayer` for the object, apply its parameters in name order, start it at the object's world position (unless `autostart: false`, which waits for `start` / `particles.start` or `BuiltScene.StartParticles`), and `BuiltScene.Update` steps it while `BuiltScene.Draw` draws it in Z order, tinted by the object's modulate and alpha and the layer's tint and opacity as an emitter file is. A 2D emitter file's `x`, `y` and `rotation` are an offset in the object's frame whether the object names the file directly or through an effect, so the file lands in the same place either way. Particles objects expose built-in `start`, `stop` and `restart` handlers and a `finished` (`particles.finished`) signal; `onFinished` (`none`, `disable`, `hide`, `destroy`) on `particles` or `particles3d` recycles the object automatically when it finishes. An `on_screen` component's `particles` pause entry pauses the whole effect. `BuiltScene.SetParticleQuality(level)` passes the game's quality level to every built player, including ones instantiated later, and `BuiltObject.Sync` keeps the effect at a moving object's transform. `game check` reports an effect file that does not parse, a missing file-backed emitter, a parameter a scene sets that the effect does not declare, and an atlas that misses a frame.

## Performance

`Emitter.Draw` writes all live visible particles into a reusable `[]core.CanvasVertex` buffer and submits them in a single `Drawing.DrawVertices` call per emitter (wrapped in `Save`/`SetComposite`/`Restore` when `Blend != core.CompositeSourceOver`). Per-particle `ColorCurve` tinting, opacity, rotation, non-uniform `VelocityStretch`, flipbook UV frames, and blend modes all stay in that single draw call with zero steady-state heap allocations per frame.

`examples/fountain` is the stress scene for this: four seeded fountains topped up to 5000 live particles after every fixed step, all rotating and fading. Run it with NSGo's performance monitor and read the FPS line at the top right, with the window visible (a covered window pauses `gameloop.Loop`):

```sh
cd examples/fountain
go tool nsgo dev -fps
```

The up and down arrow keys move the particle count by 1000 (from 1000 to 20000) to find where a machine drops below its display rate, and `R` restarts the scene from its seed.

Three benchmarks track the CPU side of a frame:

```sh
# Draw 10,000 tinted, additive, velocity-stretched particles in 1 DrawVertices op (0 allocs/op)
go tool nsgo test ./pkg/particles -- -run '^$' -bench Emitter10kTintedAdditiveStretchedDraw
# One Update and one Draw of 5000 tinted particles in 1 DrawVertices op (0 allocs/op)
go tool nsgo test ./pkg/particles -- -run '^$' -bench Emitter5000UpdateDraw
# One step and one draw of the fountain scene's 5000 particles (1 DrawVertices op per emitter)
cd examples/fountain && go tool nsgo test -run '^$' -bench Scene5000 .
```

Both `Emitter10kTintedAdditiveStretchedDraw` and `Emitter5000UpdateDraw` run with `0 B/op` and `0 allocs/op` in steady state (around 1.0–1.2 ms/frame on Apple Silicon for stepping and building the vertex buffer). That measures only the CPU side of advancing particles and recording `DrawVertices`; GPU rasterization and presentation depend on the target device ([nsgo-dev/nsgo-game#85](https://github.com/nsgo-dev/nsgo-game/issues/85)).

## 3D GPU-friendly particles

`Emitter3D` shares the 2D emitter model (`Rate`, `RateCurve`/`RateCurveDuration`, `MaxParticles`, `Overflow`, `LifetimeMin`/`Max`, `SpeedMin`/`Max`, `SizeCurve`/`SizeCurveMax`, `AlphaCurve`/`AlphaCurveMax`, `RotationCurve`/`RotationCurveMax`, `ColorCurve`, `StartColor`, `SimulationSpace`, `Seed`, `Burst`, `Emit`, scheduled `Bursts` (YAML key `bursts`, fired by `Step` on both simulators), `Clear`, `Reset`) and adds 3D shapes, per-axis `SizeScaleMin`/`SizeScaleMax` for non-square billboards and non-uniform mesh particles, 3D gravity (world-space, also for `SpaceLocal`), linear drag, spread, billboard orientation modes, back-to-front depth sorting, and packed instanced GPU upload for `gpu.View`.

```go
sparks := particles.NewEmitter3D(particles.Emitter3DConfig{
	Position:     math3d.Vec3{Y: 1},
	Direction:    math3d.Vec3Up(),
	Shape:        particles.Cone(0.3, 0.4),
	Billboard:    particles.BillboardStretched,
	Blend:        particles.BlendAdditive,
	Rate:         4000,
	MaxParticles: 10000,
	LifetimeMin:  600 * time.Millisecond,
	LifetimeMax:  1400 * time.Millisecond,
	SpeedMin:     3,
	SpeedMax:     9,
	Spread:       0.2,
	Drag:         0.5,
	Gravity:      math3d.Vec3{Y: -9.8},
	SizeMin:      0.05,
	SizeMax:      0.15,
	ColorCurve: particles.ColorCurve{
		{T: 0, Color: core.RGBA(0xffd166, 1)},
		{T: 1, Color: core.RGBA(0xef476f, 0)},
	},
	Seed: 280,
})
```

### 3D emission shapes

`Emitter3D.Shape` (`Shape3D`) places spawned particles relative to `Position`. The built-in shapes use the emitter's `(side, Direction, forward)` frame; points and mesh surfaces keep their own coordinates and normals, so changing `Direction` does not move them:

| Shape | Spawn distribution |
| --- | --- |
| `Point3D()` | Exactly at `Position` (the zero value of `Shape3D`). |
| `Sphere(radius)` | Uniformly throughout a sphere of `radius`; call `.Shell()`, `.Thickness(f)` (`f` in `[0, 1]`, 0 = surface shell, 1 = full volume), or `.Arc(radians)` in `(0, 2π]`. |
| `Hemisphere(radius)` | Uniformly throughout the upper hemisphere along `Direction`; supports `.Shell()`, `.Thickness(f)`, and `.Arc(radians)`. |
| `Box(width, height, depth)` | Uniformly inside a `width × height × depth` box centered on `Position`; call `.EmitSurface()` (`emitFrom: surface`) for area-weighted faces or `.Edges()` (`emitFrom: edges`) for length-weighted edges. |
| `Cone(radius, angle)` | Base disk (`Base`, default), frustum `Volume()`, or lateral `EmitSurface()` with optional `.Length(l)` and `.Arc(radians)` in `(0, 2π]`. |
| `Ring3D(radius)` | Uniformly on a circle of `radius` perpendicular to `Direction`; supports `.Arc(radians)`. |
| `RingThick3D(radius, inner)` | Uniformly over the annulus between `inner` and `radius` (YAML `innerRadius`); `inner` 0 fills a disc; supports `.Arc(radians)`. |
| `Points3D(points)` / `PointsWithNormals3D(points, normals)` | Uniformly picks from explicit local positions (and optional emission normals). |
| `PointCloud3D(pc)` / `PointCacheShape3D(path, pc)` | Uniformly picks from a `PointCache`'s positions; each point's normal sets the direction, its color multiplies the particle's color and alpha over its whole life like a `StartColor` sample (an `EmitParams3D.Color` override replaces it), on `GPUEmitter3D` too, and its UV is reported as `Particle3D.PointUV`. `ParsePointCache` reads Unity VFX Graph `.pcache` files (ascii and binary). |
| `MeshSurface(surf)` / `MeshShape3D(path, surf)` / `EmitFromTriangles(pos, idx)` / `render3d.EmitFromMesh(mesh)` | Area-weighted uniform sampling across triangle surfaces along outward face normals, or interpolated vertex normals for a `NewMeshSurface3DWithNormals` surface; empty or degenerate meshes safely fall back to the origin. |

Every `Shape3D` supports local `Offset`, `Rotation` (quaternion), and `Scale` (zero means `(1, 1, 1)`), applied before `Emitter3D.Rotation` and `Position` to spawn positions and shape directions without altering `Emitter3D.Direction`. Set `DirectionMode` to `DirectionModeShapeNormal` (`directionMode: shapeNormal`) to emit along the shape's outward normal/radial direction, `Spherize` (`[0, 1]`) to blend toward the outward spherical direction from the shape center (`0` reproduces legacy output bit for bit), and `RandomizeDirection` (`[0, 1]`) to blend with uniform random 3D directions. All 3D shape modes, transforms, arcs, and direction modes also work on `GPUEmitter3D`.

Inspect a `Shape3D` with `Kind()` (a `Shape3DKind` such as `Shape3DCone`, whose `String()` is the serialized `kind`), `Radius()`, `InnerRadius()` (with whether a `RingThick3D` set one), `Angle()`, `Width()`, `Height()`, `Depth()`, `ConeLength()`, `ArcAngle()`, `ThicknessValue()`, `Points()`, `PointNormals()`, `PointColors()`, `PointUVs()`, `PointCachePath()`, `MeshPath()`, and `Surface()`.

### 3D forces, velocity curves, attractors, and turbulence

- **Gravity multiplier and velocity curves**: `GravityScale` (and optional `GravityScaleCurve`) adds a multiple of project `physics.gravity3D` (or `Emitter3D.SetWorldGravity`) to `Gravity`; `VelocityOverLifetime` (`x`/`y`/`z` curves in `world` or `local` space) adds a per-axis velocity offset, `SpeedModifier` scales movement speed, `LimitVelocity` (`speed`, `dampen` in `[0, 1]`) caps speed, and `DragQuadratic` (`dv/dt = -k v²`, with optional `DragMultipliedBySize`) adds quadratic drag. `OrbitVelocity` rotates particles around `Direction` via Rodrigues rotation, `RadialAccel` accelerates away from (or toward) the emitter origin, `TangentialAccel` accelerates perpendicular to radial direction and `Direction`, and `Damping` reduces speed linearly without reversing.
- **Attractors (`Attractors []Attractor3D`)**: `SphereAttractor3D`, `BoxAttractor3D`, and `VectorFieldAttractor3D` (grid `VectorField3D` or runtime `VectorFieldFn`, which `Step` may call from several goroutines at once on an emitter with many live particles, so it must be safe for concurrent use) with `Strength` (positive attracts, negative repels), `Attenuation` falloff exponent, and `Directionality` blend toward `Direction` (default `-Z`). A rotated vector field samples in its own frame about `Position`, with or without a `Size`. `Tightness` (0 to 1) makes a vector field set velocity instead of accelerating: each step closes that fraction of the gap to the field velocity (sample × `Strength`) per 1/60 s, so `1` locks particles to the field and particles outside it keep their velocity.
- **Turbulence (`Turbulence Turbulence3D`)**: deterministic seeded divergence-free 3D curl of quintic value noise (`Strength`, `Scale`, `Speed`, `Seed`), with optional fractal `Octaves` (`1..8`), `OctaveScale` (default `2`), `OctaveMultiplier` (default `0.5`), and directional `Scroll` (`x`, `y`, `z`, replacing the fixed phase drift when set).

### 3D collisions and sub-emitters

- **Collisions (`Colliders []Collider3D`, `CollisionRadius`)**: swept collision against `PlaneCollider3D`, `BoxCollider3D` (axis-aligned or rotated), `SphereCollider3D`, `SDFCollider3D` / `SDFGridCollider3D`, `HeightFieldCollider3D` (satisfied directly by `*world3d.Heightmap` or serializable `*HeightGrid3D`), and `RaycastCollider3D` (for `physics3d` raycasts) with `Bounce`, `Friction`, and `Kill`. An SDF collider's `Position`, `Rotation` and uniform `Scale` place its grid or function in the world, so an SDF baked in object space follows its object.
- **Field files**: a `vectorField` or `sdf` grid may set `file`, a slash-separated path from the project root, instead of listing `vectors` or `distances`. The file has no header: `sizeX*sizeY*sizeZ` samples in X-major order (X, Y, Z per vector) as little-endian `float32`, or `float16` with `encoding: float16`. `LoadConfig3DFS`, `LoadConfig3DFile`, scenes, cutscenes, effects and cues load it, and the asset check reports a missing or malformed one; code that decodes the YAML itself calls `LoadFieldFiles3D`. `VectorField3D.MarshalBinary` and `SDFGrid3D.MarshalBinary` write it.
- **Sub-emitters (`SubEmitters []SubEmitterRule3D`)**: spawn child 3D emitters on `SubEmitterAtStart` (`atStart`), `SubEmitterAtEnd` (`atEnd`), `SubEmitterAtCollision` (`atCollision`), or continuously while parent particles live via `SubEmitterConstant` (`constant`, at `Frequency` Hz), with `Amount` and `InheritVelocity`. Recursion is capped at depth 4 and total live particles across the hierarchy are bounded by `MaxTotalParticles` (or a safe default budget). `SpaceLocal` sub-emitters anchor each trigger burst at its own trigger point. `TotalCount()` returns own + recursive child particles, and `AppendInstances` / `AppendFlipbookInstances` / `AppendMeshInstances` / `AppendTrailVertices` include child sub-emitters automatically, in one buffer for one draw with the parent's blend and layout. A child has its own `Blend` and `Flipbook`, so draw each emitter of a hierarchy on its own with `SortOwnByDepth` and `AppendOwnInstances` / `AppendOwnFlipbookInstances`; the `scenemodel` renderer does this for scene and `SetParticles3D` emitters.
- **Runtime callbacks**: `ReloadConfig` keeps a collider's `SDFFunc`, `HeightField` and `Raycast`, an attractor's `VectorFieldFn` and a mesh shape's surface when the reloaded entry at the same index has the same kind and none of its own, so callbacks installed through `EffectPlayer.Emitters3D()` survive `Play` and parameter changes.

### 3D ribbon & tube trails, flipbook atlases, and mesh particles

- **3D Trails (`Trail *Trail3DConfig`, `AttachTrail3D`, `DetachTrail3D`)**: per-particle bounded-history trails in `Trail3DRibbon` (camera-facing strip) or `Trail3DTube` (parallel-transport cylindrical mesh with `RadialSegments`). Expired particles, `DetachTrail3D` and a `ReloadConfig` without a trail move active trails into a fading list, where each keeps the style and `Lifetime` it had until its points expire. Pack all trails into 36-byte `Trail3DVertexStride` vertices (matching `render3d.TrailVertexStride`) via `AppendTrailVertices` and draw in one call with `NewTrail3DPipeline` and `GPUParticleTrails3D`.
- **Flipbook textures (`Flipbook Flipbook3D`)**: animate grid atlases with `Columns` (HFrames), `Rows` (VFrames), `FPS` (0 stretches all frames over each particle's lifetime), `Offset`, `Loop`, and deterministic `RandomStart`. Enable `Flipbook: true` on `ParticlePipelineOptions` and `GPUParticles3DOptions` (56-byte `ParticleFlipbookInstanceStride` with `ParticleFlipbookTexturedWGSL`).
- **Mesh particles**: draw each particle as an instanced 3D mesh with `AngularVelocityMin`/`Max` or `AlignToVelocity` orientation. `AppendMeshInstances` writes the 84-byte `ParticleMeshInstanceStride` layout matching `render3d.InstanceStride` byte for byte—use either `particles.NewGPUMeshParticles3D` + `particles.NewMeshParticlePipeline`, or `render3d.UploadParticleInstances(instBuf, emitter)` + `gpuMesh.DrawInstanced(pass, instBuf)`.

### Billboard modes, HDR color, blending, depth write, and sorting

- **`BillboardSpherical`** (default): camera-facing quads parallel to the view plane, supporting per-particle roll (`InitialRotationMin`/`Max`, `RotationSpeedMin`/`Max`, `RotationCurve`).
- **`BillboardCylindrical`**: quads locked to `Emitter3D.Axis` (defaults to `+Y`), rotating only around that axis toward the camera.
- **`BillboardStretched`**: quads aligned and stretched along each particle's velocity vector (`length = size + speed * StretchFactor`, defaulting `StretchFactor` to `0.05`s), optionally clamped by `StretchMin` / `StretchMax` (`stretchMin` / `stretchMax`) as multiples of quad size.
- **`BillboardHorizontal`** (`billboard: horizontal`): quads lying in the world plane normal to `Axis` (defaults to `+Y`, i.e. the world XZ plane) with per-particle roll regardless of camera angle.
- **`BillboardFixed`** (`billboard: fixed`): quads facing `Axis` (defaults to `+Z`, rotated by `Emitter3D.Rotation` in `SpaceLocal`) with per-particle roll.
- **`BillboardVelocity`** (`billboard: velocity`): quads aligned with each particle's velocity vector while facing the camera, without stretching length.
- **HDR / emissive color**: `Emitter3D.Intensity` (`intensity:`, default `1`) and `IntensityCurve` (`intensityCurve:` over normalized age) — and the same fields on `Trail3DConfig` — multiply particle RGB in the shader while keeping packed color 8-bit. Values above `1` reach HDR / `LinearOutput` targets unclamped (driving scene bloom) and clamp on LDR targets.
- **Blend modes, alpha-clip, and depth write**: `BlendAlpha` (`alpha`, default), `BlendAdditive` (`additive`), `BlendPremultiplied` (`premultiplied`), `BlendMultiply` (`multiply`, `gpu.BlendMultiply()`), and `BlendOpaque` (`opaque`, `gpu.BlendOpaque()`). `Color`, `ColorCurve` and `AlphaCurve` are straight alpha in every mode, and the particle, mesh and trail shaders multiply RGB by alpha for `BlendPremultiplied`. Setting `AlphaCutoff` (`alphaCutoff:` in `(0, 1]`, `0` = off) discards fragments below the cutoff. `DepthWrite` (`depthWrite:`) defaults to `true` for `opaque` and alpha-clipped emitters and `false` otherwise; opaque and alpha-clipped emitters draw in `scenemodel`'s opaque stage rather than the transparent stage.
- **Sort modes and priority**: `Sort` (`sort: depth | oldestFirst | youngestFirst | none`, defaulting to `depth` for alpha/premultiplied/multiply and `none` for additive/opaque) controls per-particle order via `e.SortParticles(camPos, camForward)` (`oldestFirst` / `youngestFirst` preserve spawn order across swap-removals). `SortPriority` (`sortPriority:`) biases emitter draw order in `scenemodel` before origin depth (higher draws later / on top).

### Instanced GPU rendering (`GPUParticles3D`)

`GPUParticles3D` owns a 4-vertex unit quad buffer (`StepVertex`) and a growable 40-byte-per-instance buffer (`StepInstance`: `center: vec3<f32>`, `right: vec3<f32>`, `up: vec3<f32>`, `color: unorm8x4`), drawing up to tens of thousands of particles in a single `DrawIndexedInstanced` call. It requires no compute shaders or storage buffers, so it runs identically on WebGL 2 / OpenGL ES 3.0 as well as Metal, Vulkan, D3D11, and WebGPU.

`ParticleWGSL`, `ParticleSoftCircleWGSL`, and `ParticleTexturedWGSL` all bind the standard 3D camera uniform (`view`, `proj`, `view_proj`, `eye`) at `@group(0) @binding(0)`, matching `render3d.CameraBuffer`. They take instance colors as sRGB and textures as linear (upload color textures in an sRGB format), shade in linear light, and encode the output to sRGB unless `ParticlePipelineOptions.LinearOutput` is set for a linear HDR target or `ColorFormat` is an sRGB format:

```go
// In gpu.View OnReady:
pipe, err := particles.NewParticlePipeline(cx, dev, particles.ParticlePipelineOptions{
	CameraLayout: camBuf.Layout(),
	DepthFormat:  gpu.FormatDepth24Plus,
	Blend:        sparks.Blend,
	SoftCircle:   true,
})
gpuParticles, err := particles.NewGPUParticles3D(cx, dev, particles.GPUParticles3DOptions{
	Capacity: sparks.MaxParticles,
})

// In fixed Update:
sparks.Step(dt)

// In gpu.View OnFrame:
if sparks.Blend != particles.BlendAdditive {
	sparks.SortByDepth(cam.Pos, cam.Forward())
}
_ = gpuParticles.Upload(sparks, cam.Right(), cam.Up())
pass.SetPipeline(pipe)
pass.SetBindGroup(0, camBuf.BindGroup())
gpuParticles.Draw(pass) // 1 DrawIndexedInstanced call for all live particles
```

### 3D emitter definitions in YAML

`Emitter3DConfig` uses the same versioned YAML (and JSON) conventions as 2D `Config`: `LoadConfig3DFile`, `LoadConfig3DFS`, `UnmarshalConfig3DYAML`, `SaveConfig3DFile`, `MarshalConfig3DYAML`, `UnmarshalConfig3DJSON`, and `MarshalConfig3DJSON`. Saving is deterministic with fixed key order, and loading refuses unknown fields, missing/wrong `version`, nested `version` keys inside sub-emitters, excessive sub-emitter depth (> 4), null values, non-finite floats, negative counts/rates/lifetimes/radii/FPS, counts or rates above the exported ceilings (`MaxParticlesLimit` = 100,000 for CPU `maxParticles`, `fallbackMaxParticles`, `maxTotalParticles`, and sub-emitter `amount`; `MaxGPUParticlesLimit` = 1,000,000 for `simulation: gpu` `maxParticles`; `MaxRateLimit` = 100,000 for `rate` and sub-emitter `frequency`; `MaxTrailPointsLimit` = 512 for `trail.maxPoints`), shape parameters that do not apply to `shape.kind`, and collider/attractor payloads (`sdf`, `heightGrid`, `vectorField`) that do not match their `kind`. Each 3D collider accepts `mode` (`bounce` default, `stop`, `stick` or `kill`; legacy `kill: true` remains accepted), `lifetimeLoss` in `[0, 1]`, and `minKillSpeed` (>= 0). Both `Emitter3D` slices and `scenemodel` GPU instance buffers grow geometrically on demand rather than allocating the full `maxParticles` cap up front. Its JSON Schema is published at `https://nsgo.games/schemas/particles3d.v1.json` (`particles.Schema3DURL`; see [Schemas for YAML files](schemas.md)).

A `points` shape lists `points` with optional `normals`, `colors` (quoted hex) and `uvs` (`{u, v}`), each as long as `points`, or names a `.pcache` file with `pointCache`, a slash-separated path relative to the asset root, and saves back as that reference. `LoadConfig3DFS` loads the cache from the same file system and `LoadConfig3DFile` from the working directory; after `UnmarshalConfig3DYAML`, call `ResolvePointCaches3D` with a reader of the assets, as `scenemodel`, `sceneformat`, cutscene timelines and `EffectPlayer` (through `EffectFiles.ReadFile`) do. A cache that is missing or does not parse fails the load, and `game check`, at the `shape.pointCache` line.

A `mesh` shape is saved as its `meshPath`, so build it with `MeshShape3D(path, surf)`; one without a path cannot be saved. Loading it needs the surface: pass `Config3DOptions.ResolveMeshSurface` to `UnmarshalConfig3DYAMLWith`, `UnmarshalConfig3DJSONWith`, `LoadConfig3DFileWith` or `LoadConfig3DFSWith`, and `EffectFiles.MeshSurface3D` to `NewEffectPlayer` for an effect's inline 3D configs. `scenemodel.Assets.ParticleMeshSurface` reads it from the model `meshPath` names, as scene builds, cutscene timelines and `game check` do. Without a resolver, or when the model is missing or has no triangles, loading fails with an error that names the path.

### 3D emitters in cutscene timelines

A 3D timeline cutscene's `control` track can reference a version 1 3D emitter definition via `particles3d:` (with optional `target` and local-space `offset: [x, y, z]`; see [Cutscenes](cutscene.md)). Because timeline scrubbing (`Seek`) requires exact, order-independent replay, `cutscene.TimelinePlayer` always builds and steps a CPU `particles.Emitter3D` at fixed 60 Hz steps regardless of the definition's `simulation:` field, promoting seed `0` to `1`. Pass `tl.ActiveParticleEmitters3D()` to `scenemodel.Renderer.SetParticles3D(...)` so `PrepareScene`, `RecordScene`, `CaptureFrame` and `Draw` render them after transparent geometry (depth-tested, no depth write, blend mode from the emitter) and include them in `RenderStats`. External emitters are sorted back-to-front by camera depth together with built-in scene emitters, preserving submission order for equal depths. Emitters set after `PrepareScene` are uploaded by the next draw call; if that upload fails, the emitter whose upload failed and those after it in the list are not drawn (the ones before it still are), `CaptureFrame` returns the error, and otherwise the next `Prepare` or `PrepareScene` returns it.

### 3D 10k particle benchmarks

`Emitter3D` stores particles in dense structure-of-arrays slices with swap-remove expiration and reusable radix-sort scratch buffers:

```sh
go tool nsgo test ./pkg/particles -- -run '^$' -bench BenchmarkEmitter3D10k
```

On Apple Silicon (10,000 active particles, `0 B/op`, `0 allocs/op` across every benchmark):

- `BenchmarkEmitter3D10kStepAndPack`: ~0.45 ms/frame (additive / unsorted path).
- `BenchmarkEmitter3D10kStepSortAndPack`: ~0.58 ms/frame (alpha-blended path with back-to-front radix sort).
- `BenchmarkEmitter3D10kWithCollision`: ~0.43 ms/frame (plane collision with bounce & friction).
- `BenchmarkEmitter3D10kWithAttractors`: ~0.29 ms/frame (sphere attractor with attenuation).
- `BenchmarkEmitter3D10kWithTurbulence`: ~0.48 ms/frame (seeded 3D curl-of-value-noise turbulence).
- `BenchmarkEmitter3D10kWithVelocityCurves`: ~2.02 ms/frame (orbit, radial, tangential, and damping curves).
- `BenchmarkEmitter3D10kWithFlipbookAndMesh`: ~1.73 ms/frame (flipbook frames + 84-byte instanced mesh matrices).

Every 10k feature path fits well within a 16.6 ms (60 fps) desktop frame budget with zero steady-state allocations.

### GPU simulation for large 3D effects

A 3D definition with `simulation: gpu` steps and packs its particles in compute shaders, so an effect of hundreds of thousands of particles costs the engine goroutine little more than emitting the new ones. On a device without compute (WebGL 2, OpenGL ES 3.0), and in scenes, effects and cutscene timelines, which always simulate on the CPU, the same file runs on the CPU with `fallbackMaxParticles`, when set, in place of `maxParticles`, and at most `MaxParticlesLimit` particles (the configuration `CPUConfig3D` returns):

```yaml
version: 1
simulation: gpu
maxParticles: 200000
fallbackMaxParticles: 8000
rate: 100000
lifetimeMin: 1.5s
lifetimeMax: 2.5s
shape:
  kind: box
  width: 40
  height: 1
  depth: 40
gravity:
  y: -9.8
blend: additive
```

`NewSimulatedEmitter3D` picks the simulator from the definition and the device, so games switch by data:

```go
// In gpu.View OnReady:
rain, err := particles.NewSimulatedEmitter3D(cx, dev, cfg, particles.SimulatedEmitter3DOptions{})

// In fixed Update:
rain.Step(dt)

// In gpu.View OnFrame, before the render pass that draws it:
var cp *gpu.ComputePass
if rain.OnGPU() {
	cp = frame.BeginComputePass()
}
_ = rain.Prepare(cp, cam.Pos, cam.Forward(), cam.Right(), cam.Up())
if cp != nil {
	cp.End()
}
pass.SetPipeline(pipe) // from NewParticlePipeline, as above
pass.SetBindGroup(0, camBuf.BindGroup())
rain.Draw(pass)
```

`Step`, `Advance`, `Burst`, `Emit`, `Count`, `Active`, `Clear` and `Reset` behave on both simulators as on `Emitter3D`; on the CPU, `Count` and `Active` include sub-emitter particles. On the CPU, `Draw` records one instanced quad draw: a `flipbook` definition draws flipbook instances, for which `Flipbook()` reports true and the pipeline needs `ParticlePipelineOptions.Flipbook`, and `trail` or `mesh` and `trail` `drawPasses` are refused, naming the field. The GPU path, `GPUEmitter3D`:

- Emits on the CPU from the same seeded PCG stream as `Emitter3D`, so a particle's spawn position, velocity, lifetime, size, per-axis `SizeScale`, `StartColor`, curve interpolation factor and rotation match the CPU path, and uploads only the new particles; the GPU ages, integrates, expires and packs every slot, and the CPU never reads particle data back.
- Runs the 3D definition's emission (`RateCurve`, `OverflowKillOldest`, `Emit`), motion, size, per-axis scale, color, `StartColor`, alpha and rotation fields, their min/max curves and per-stop easing, `space: local`, all billboard modes and `ReduceFlashes`.
- Has no per-particle reads (`Particle`, `Particles`): `CPU()` returns nil.
- Sorts alpha-blended and premultiplied effects back to front in compute shaders, a bitonic sort run by `Prepare` from `camPos` along `camForward`, as the CPU path's `SortByDepth` does; additive effects skip sorting and instead compact live slots in slot order with a prefix sum in compute shaders. The sort pads `maxParticles` to a power of two, n, and runs log2(n)·(log2(n)+1)/2 dispatches a frame (171 at 200,000 particles), whereas additive compaction takes only ceil(log2(`maxParticles`)) dispatches (18 at 200,000), so prefer `blend: additive` for the largest effects, where order does not matter.
- Compacts live instances to the front of the instance buffer and writes the 20-byte `DrawIndexedIndirect` argument buffer on the GPU, then draws only live particles in one `DrawIndexedIndirect` call with no CPU readback.
- Queues each `Step` until `Prepare` records it, so call `Prepare` every frame the emitter steps, also while it is off screen and `Draw` is skipped.
- Is visual only: GPU results differ in the last bits between vendors, so keep it out of replay state checks. Cutscene timeline `particles3d:` clips always simulate on the CPU `Emitter3D` regardless of `simulation: gpu` so `Seek` replays deterministically.
- Refuses, naming the field (`ValidateGPUConfig3D`), instead of falling back: a `maxParticles` the device cannot hold or, for a sorted effect, sort, and the fields only the CPU simulator runs, `maxTotalParticles`, `gravityScale`, `gravityScaleCurve`, `velocityOverLifetime`, `speedModifier`, `limitVelocity`, `dragQuadratic`, `dragMultipliedBySize`, `orbitVelocity`, `radialAccel`, `tangentialAccel`, `damping`, `angularVelocityMin`, `angularVelocityMax`, `alignToVelocity`, `flipbook`, `colliders`, `attractors`, `turbulence`, `trail`, `subEmitters` and `drawPasses`; set `simulation: cpu` for effects that use them. Loading and saving (`UnmarshalConfig3DYAML`, `MarshalConfig3DYAML`) and `NewSimulatedEmitter3D` on every device refuse those fields in a `gpu` definition too, so whether a file loads never depends on the device.

```sh
go tool nsgo test ./pkg/particles -- -run '^$' -bench 200k
```

`render3d.ParticleStats(emitters...)` reports what the emitters add to a frame, to combine with a plan's stats through `RenderStats.Add`: live particles in `Particles`, those simulated in compute shaders also in `GPUParticles`, and one transparent draw per emitter that draws, with two triangles and four vertices per live instance drawn (via `DrawIndexedIndirect` on the GPU or `DrawIndexedInstanced` on the CPU). `RenderStats.Summary` prints them as `particles=N (gpu=M)`, and the MCP bridge's `game_perf_readout` as `particles` and `gpu_particles`.

For the 200,000-particle effect above, stepping and packing on the CPU (`BenchmarkEmitter3D200kStepAndPack`) takes about 35 ms a frame on a Ryzen 9 3900X, while the CPU's share of the GPU path (`BenchmarkGPUEmitter3D200kStep`) takes about 0.8 ms, with no allocations.

| Before (CPU simulator / fallback without compute) | After (GPU compute simulator, `simulation: gpu`) |
| --- | --- |
| ![3D ember fountain simulated on the CPU path](../../screenshots/particles3d-gpu-sim/before.png) | ![The same 3D ember fountain simulated and depth-sorted in compute shaders](../../screenshots/particles3d-gpu-sim/after.png) |

## Damping, radial and tangential forces

A 2D emitter can damp its particles and push them around its position, as Godot's `CPUParticles2D` does. Each force is a range, from which every particle picks one value at spawn from the emitter's seed, as with `speedMin` and `speedMax`; all are zero by default, which leaves an emitter as it was:

- `gravityScale` (`Emitter.GravityScale`): multiplies project `physics.gravity2D` (or `WorldGravityX`/`WorldGravityY`) and adds it to `gravityX`/`gravityY`; bindable in effects.
- `dampingMin`, `dampingMax` (`dampingCurve`): linear speed drop per second; `dampingCurve` multiplies the per-particle spawn value over lifetime. `dragQuadratic` (`dv/dt = -k v²`) and `dragMultipliedBySize` add speed-squared drag.
- `radialAccelMin`/`Max` (`radialAccelCurve`), `tangentialAccelMin`/`Max` (`tangentialAccelCurve`), and `orbitVelocityMin`/`Max` (`orbitVelocityCurve`, in turns per second clockwise around the emitter origin).
- `velocityOverLifetime` (`x`, `y` curves in `world` or `local` space), `speedCurve`, and `limitVelocity` (`speed`, `dampen` in `[0, 1]`).

The emitter's position is `X`, `Y` in world space and the local origin in local space (`space: local`).

```yaml
dampingMin: 20
dampingMax: 40
radialAccelMin: -60
radialAccelMax: -30
tangentialAccelMin: 80
tangentialAccelMax: 120
```

## 2D force fields, curl turbulence, flipbooks, velocity stretch, and blend modes

2D emitters also support world-space force fields, divergence-free curl-noise turbulence, animated flipbooks, velocity-aligned stretch, and canvas blend modes—all deterministic under fixed `Seed` and `dt`, round-tripping through YAML/JSON, and bindable in `Effect` files:

- **Force fields (`Attractors []Attractor2D`)**: `PointAttractor2D` (positive attracts, negative repels, with `Attenuation` and optional `Directionality`), `VortexAttractor2D` (clockwise/counter-clockwise swirl with optional inward `RadialStrength`), `BoxWindAttractor2D` (oriented rectangular wind along `DirectionX`/`DirectionY`), and `VectorFieldAttractor2D` (bilinear `VectorField2D` grid or runtime `VectorFieldFn` callback).
- **Curl-noise turbulence (`Turbulence Turbulence2D`)**: deterministic seeded divergence-free 2D curl of quintic value noise (`Strength`, `Scale`, `Speed`, `Seed`), with optional fractal `Octaves` (`1..8`), `OctaveScale` (default `2`), `OctaveMultiplier` (default `0.5`), and directional `Scroll` (`x`, `y`).
- **Animated flipbooks (`Flipbook Flipbook2D`)**: either grid-atlas slicing (`Columns`, `Rows`) or sequential playback through `Flipbook.Frames` / `Emitter.Frames` (`Enabled: true` or `FPS > 0`), supporting FPS or lifetime-mapped progression, `Offset`, `Loop`, and deterministic `RandomStart`.
- **Velocity-aligned stretch (`AlignToVelocity`, `VelocityStretch`, `StretchMin`, `StretchMax`)**: aligns each particle's rotation to `atan2(VY, VX)` and stretches local X by `1 + speed * VelocityStretch`, clamped to `[StretchMin, StretchMax]`.
- **Blend modes (`Blend core.CompositeOp`)**: `alpha` (`core.CompositeSourceOver`), `additive` (`core.CompositeLighter`), `multiply` (`core.CompositeMultiply`), and `screen` (`core.CompositeScreen`).

## 3D visibility bounds, frustum culling, fire-and-forget spawns, and bone/socket attachment

- **3D visibility bounds and frustum culling**: `Emitter3D.Bounds()` returns a conservative world-space `math3d.AABB` enclosing all live particles (including billboard size and velocity stretch), trails, and child sub-emitters, updated during `Step`/`Advance`/`Emit` without a second pass. Optional fixed emitter-local `bounds: {center, size}` (`Emitter3DConfig.Bounds` / `Emitter3D.FixedBounds`) replaces dynamic bounds with the emitter-transformed box, and `Particles3DRef.cullMargin` pads bounds on every side before culling. `scenemodel.Renderer` skips depth sorting, GPU upload, and drawing for any scene, spawned, or `SetParticles3D` emitter whose bounds miss the camera frustum. Setting `Particles3DRef.offscreen: pause` (default `simulate`) also pauses `StepParticles` while off-screen without changing particle counts or PRNG state.
- **Fire-and-forget 3D spawns**: `scenemodel.Renderer.SpawnParticles3D(ref, at)` and `SpawnParticles3DAttached(ref, node, offset, follow)` load `.particles3d.yaml` assets through the scene's resolver, pool emitters and GPU instance buffers per definition, step them in `Renderer.StepParticles` (or `Built.StepParticles`), and automatically recycle each spawn once emission ends and no particles, trails, or sub-emitters remain alive. The returned `ParticleHandle` exposes `Stop()`, `StopAndClear()`, and `Alive()`.
- **Bone/socket attachment and follow rules**: in 3D scenes, `Particles3DRef.attach` targets `<objectID>`, `<objectID>/<gltfNode>`, `<objectID>/#<index>`, or a socket (`<objectID>/<socket>` or `<path>@<socket>`) with `follow: {position: true, rotation: true, scale: false}`. Setting `follow.scale: true` scales emission shape offsets and particle sizes by the target's scale; `follow.rotation: false` keeps emission world-aligned while the target rotates. In 2D scenes, `ParticlesRef.attach: {object, bone}` attaches an emitter or effect to a `skeletal` object's bone (`Skeleton.WorldBone`) with the same `follow` switches. Unknown objects, bones, or sockets fail validation or build with a `*sceneformat.FieldError` path.
