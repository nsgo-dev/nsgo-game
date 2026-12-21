---
title: animclip
description: Keyframe any property of a scene object, and switch clips with a state machine.
group: 2D Games
order: 39
---

`game/animclip` plays animation clips, the [resource files](resources.md#animation) of type `animation`, on scene objects: any registered property keyed on a timeline. The [editor](editor.md#animation-editor) keys clips with the same package, so a clip plays the same in the game as in the editor's preview.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/animclip"
```

## Properties

A track's `property` is written as in the scene file:

- an object field: `x`, `y`, `rotation`, `scaleX`, `scaleY`, `alpha` (0 to 1), `visible` (`PropertyVisible`, boolean), `tint` (`PropertyTint`, RGBA sprite tint color), `originX`, `originY`, `flipX`, `flipY`, `sprite.frame` (`PropertySpriteFrame`, discrete atlas frame names stepping without interpolation), `posZ`, `rotX`, `rotY`, `rotZ`, `scaleZ`, the 3D material surface and UV properties `material.baseColor` (`PropertyMaterialBaseColor`, `KindColor`, sRGB CSS color whose alpha multiplies the base alpha), `material.opacity` (`PropertyMaterialOpacity`, 0 to 1), `material.metallic` (`PropertyMaterialMetallic`, 0 to 1), `material.roughness` (`PropertyMaterialRoughness`, 0 to 1), `material.emissive` (`PropertyMaterialEmissive`, `KindColor`, sRGB CSS color), `material.emissiveStrength` (`PropertyMaterialEmissiveStrength`, 0 or more), `material.uvOffsetX`, `material.uvOffsetY`, `material.uvScaleX`, `material.uvScaleY`, and `material.uvRotation` (radians), the 3D light properties `light.color` (`KindColor`), `light.intensity` (`>= 0`), `light.range` (`>= 0`), `light.innerCone` (degrees), and `light.outerCone` (degrees), and the 3D camera properties `camera.fov` (degrees), `camera.orthoHeight`, `camera.near`, and `camera.far` (`ObjectProperties` lists them with their documentation);
- a registered component field, written `component.field` and split at the first dot, such as `body.speed` or `aura.glow`. Built-in dotted properties (`sprite.frame`, `material.*`, `light.*`, `camera.*`, and dynamic `morph.<target>`) resolve before registered components without a registry, except that a built-in `light.*` or `camera.*` name stays the field of a registered `light` or `camera` component that has it. The field must be registered in a `sceneformat.ComponentRegistry` (see [Component types](editor.md#component-types)) as a `FieldFloat`, `FieldInt`, `FieldBool`, or `FieldColor`; a plain string component field has no number or color to key.

`Properties(reg)` returns every keyable property, the object fields first, and `Lookup(reg, name)` resolves one. A property's `Kind` says how a keyed value is written: a float as it is, an int rounded to the nearest whole number, a bool as true from 0.5 up, `KindFrame` (`sprite.frame`) as a discrete atlas frame name (`Property.GetFrame`, `Property.SetFrame`, `Property.CheckFrame`), and `KindColor` (`tint`, `material.baseColor`, `material.emissive`, `light.color`, or `FieldColor`) as an interpolated RGBA color (`Property.Color`, `Property.GetColor`, `Property.SetColor`, `Property.CheckColor`). `Property.IsMaterial()`, `Property.IsLight()`, `Property.IsCamera()`, and `Property.IsMorph()` classify built-in 3D properties. Numeric values are clamped to the field's range.

`Check(clip, reg)` checks a whole clip: every property must resolve, `sprite.frame` tracks must hold non-empty `frames` keys, `KindColor` tracks must hold valid CSS `colors` keys, and numeric tracks must hold `keys` whose values their property can take (0 or 1 for a bool, a whole number for an int, and inside the field's range). `CheckClips(clip, clipPath, reg, clips)` (and `CheckClipsProps`) additionally resolves nested clips in `clip.Clips` through a `ClipResolver`, refusing missing clips, cycles (such as `A -> A` or `A -> B -> A`), and nesting deeper than `MaxNestedClipDepth`. A track's `target` is the ID of another object in the scene, and an empty target is the object the clip plays on.

## Flipbook clips

Three helpers build a `sprite.frame` clip directly from a sprite atlas:

- `FromAsepriteTag(atlas, tag)` converts an Aseprite frame tag from `atlas.Animations` into a clip matching the tag's frame sequence (direction and repeat count), exact millisecond durations and loop flag.
- `FromSpriteAnimation(name, anim)` does the same for any `sprite.Animation`, turning any frame `Event` names into clip events at each frame's start time.
- `FromFrames(name, frames, fps, loop)` builds a clip stepping through an ordered slice of atlas frame names at a fixed frame rate `fps`.

## Playing a clip

```go
lib := resource.NewLibrary(os.DirFS("."))
clip, err := resource.LoadAs[*resource.Animation](lib, "anims/hop.animation.yaml")
if err != nil {
	return err
}
player, err := animclip.NewPlayer(clip, components, animclip.BindScene(built, "hero"))
if err != nil {
	return err // an unknown property, a bad key, or a target the scene does not have
}
player.OnEvent = func(name string) {
	if name == "land" {
		mixer.Play(landSound)
	}
}
player.Play()

// Inside gameloop.Loop.Update:
player.Update(dt)
```

`NewPlayer` turns the clip into a `tween.Timeline`, one tween per pair of neighboring keys eased by the first key's `interp` (`linear`, `smooth`, `step`, `bezier` with per-key `in`/`out` control-point handles, or any named ease on `resource.Interp` such as `back_out`, `expo_out`, `bounce_out`, or `elastic_out`), so playback runs on the same deterministic clock as every other [timeline](tween.md). `NewPlayerProps(clip, props, bind)` and `CheckProps(clip, props)` validate and play clips against an explicit property slice (such as `ScreenProperties()`) instead of a scene component registry. A track holds its first key's value before it and its last key's value after it by default. Numeric tracks can set `extrapolate` to `linear`, `cycle`, `cycleOffset`, or `pingPong`, or each side separately with `extrapolateBefore`, `extrapolateAfter`, `cyclesBefore` and `cyclesAfter`, matching `Animation.Sample`. A numeric track with a [`noise`](resources.md#animation) block becomes one tween over the whole clip that adds the seeded noise at each clip time, so it moves before its first key and after its last and matches `Animation.Sample` and `Track.Eval`. The player writes nothing until the first `Seek` or `Update`.

- `Play`, `Pause` and `Restart` start, stop and replay it; `Done` reports a clip that does not loop at its end, once no queued clips remain and every nested clip it started that does not loop has finished too.
- `Seek(at)` writes every track's value at `at` without firing events, sounds, or nested clips. A looping clip wraps a time before `0` or past `Length` into `[0, Length)` and shows its end at exactly `Length`, so a playhead dragged to the end shows the last keys; one that does not loop clamps `at`.
- `OnEvent` is called with the name of each clip event playback crosses, in playback order; `OnEventArgs` (`SetOnEventArgs`) additionally receives a shallow copy of the event's scalar argument map (or `nil` when empty).
- `WithMixer(mixer)` (paired with `WithSoundFS`, `WithSoundResolver`, or `WithAudioSource`, plus optional `OnSound`) plays timed `sounds` keys through `sound.Mixer` during `Update` and never during `Seek`. Each variant loads once and is reused; a key's optional `volume` (`>= 0`, with `0` silencing playback) and `pitch` (`> 0`) multiply the sound resource's picked volume and rate (held to the `0.5` to `2` rate range `audio.Voice` takes), and optional `offset` (`>= 0` seconds) skips into in-memory 16-bit PCM WAV sources and caches the trimmed effect per `(variant, offset)` (falling back to offset `0` for non-WAV or URI-only sources). `Close` releases the loaded sounds (including any offset-trimmed effects); call it when the player is no longer used, such as before replacing it.
- `WithRootMotion(target)` enables 2D root-motion delta extraction on `target`'s `x`, `y`, and `rotation` tracks: `Update`, `Seek`, `Restart`, and `RestoreBaseline` stop overwriting those three properties directly (other tracks on `target` such as `scaleX`, `alpha`, `tint`, and `sprite.frame` still apply), and `Update` accumulates step-size-independent `(dx, dy, dRot)` deltas across forward, reverse, looping, nested clip, and queued playback without wrap or seek spikes. Read deltas with `ConsumeRootMotion()` (or `PeekRootMotion()`), inspect with `RootMotionTarget()`, and disable with `ClearRootMotion()`. An empty `target` matches empty-target tracks; when bound with `BindScene` or `BindDoc`, passing the bound `self` ID matches them too.
- `resource.Track.Capture` (`capture: true` on numeric or color tracks) reads the target's live runtime property value at first start (`Play`, initial `Seek`, `Restart`, nested clip trigger, or queue handoff) and interpolates from that value at time `0` into key `0` at `key[0].Time` using key `0`'s `interp` (when `key[0].Time == 0`, key `0` applies immediately). Built-in binders (`BindScene`, `BindDoc`, `BindScreen`) supply live readers automatically; custom binders can attach one with `WithGetter(Getter)` (falling back to key `0` when absent). `CaptureBaseline()` snapshots live runtime values for all animated tracks on the active clip and `RestoreBaseline()` writes them back (`HasBaseline` reports whether a snapshot is held), skipping `x`/`y`/`rotation` on the root-motion target while `WithRootMotion` is active.
- `WithClips(resolver)` (and optional `WithClipPath(path)`) spawns sub-players on each nested `clips` key's `target` with step-size-independent timing and runtime cycle/depth guards. A nested clip keeps playing after its parent clip ends. Each key keeps at most one sub-player: when the key fires again (as on every pass of a looping parent), it replaces the one it started before. A looping nested clip plays until then, or until the parent seeks, restarts or moves to a queued clip, and does not hold back `Done`.
- `SetSpeed(speed)` scales playback speed: negative values play backwards and cross events in reverse order, `0` freezes advancement without pausing, and `NaN`/infinite values are ignored.
- `Queue(clip)` validates and binds a clip immediately and appends it to a FIFO queue (`QueueLen`, `ClearQueue`) so each clip plays automatically after the preceding non-looping clip ends.
- `SetLoop` overrides the clip's `loop` for one player.
- Key times and values are widened from the file's float32 by their shortest decimal (`KeyValue`, `Seconds`), so a key written `0.1` sits at exactly 100ms and plays the value 0.1.

The player reads the clip once; to play a clip edited or reloaded by `Library.Reload`, make a new player.

## Binding

A `Binder` connects each track to what it drives. It receives the track's target and resolved `Property` and returns the function that writes the value, which arrives already rounded and clamped for the property; an error fails `NewPlayer`, so a clip that names a missing object is refused before it plays.

- `BindDoc(doc, self)` writes into the objects of a `sceneformat.SceneDoc`, refusing a `sprite.frame` track on an object without a sprite, validating `light.*` / `camera.*` compatibility against the object's light or camera definition, and refusing 3D `material.*` properties (naming the property) because a scene document has no built 3D parts to write them to.
- `BindScene(built, self)` writes into the objects of a `sceneformat.BuiltScene` and syncs each object it writes (`BuiltObject.Sync`), so the next `Draw` shows the object and its children at their new world transform, sprite frame and alpha, multiplied by the material's opacity as `Build` does. For a `sprite.frame` track, binding checks up front that the target object has a sprite and that its atlas holds every keyed frame name. Binding refuses 3D `material.*`, `light.*`, and `camera.*` properties (naming the property) instead of skipping them; use `scenemodel.BindAnimClip(built3D, self)` for standalone 3D playback on `*scenemodel.Built`, `cutscene.TimelinePlayer` with `TimelineTarget.Scene3D`, or a custom `Binder`. A track's target may be a nested child object's ID.
- `ScreenProperties()` and `BindScreen(screen)` drive `gameui.BuiltScreen` nodes by node ID over `x`, `y`, `scaleX`, `scaleY`, `rotation`, `alpha`, and `visible` with `NewPlayerProps`. Pass `ScreenAnimations(clips)` to `gameui.ScreenBuildOptions.Animations` (or call `BindScreenAnimations(screen, clips)`) to load every clip named in a `*.screen.yaml` file's `animations` map so `screen.Play(name)` plays them and forwards clip events to `screen.OnEvent`.

Component fields are written into the object's `components` mapping as `float64`, `int` or `bool`, creating the component's mapping when the object has none, so code that reads them with `ComponentRegistry.Resolve` sees the animated value. A custom `Binder` receives `Property.Frames` on `KindFrame` tracks and maps keyed indices to frame names with `p.Frame(v)`:

```go
bind := func(target string, p animclip.Property) (func(float64), error) {
	e := world.Find(target)
	if e == nil {
		return nil, fmt.Errorf("no entity %q", target)
	}
	switch p.Name {
	case "x":
		return func(v float64) { e.Pos.X = float32(v) }, nil
	case animclip.PropertySpriteFrame:
		return func(v float64) { e.Frame = p.Frame(v) }, nil
	case "body.speed":
		return func(v float64) { e.Speed = v }, nil
	}
	return nil, fmt.Errorf("entity cannot play %s", p.Name)
}
```

## Sprite state machines

A sprite state machine lives in a `*.states.yaml` file (version 1, schema [`states.v1.json`](schemas.md#published-schemas)): named `states` pointing at `*.animation.yaml` clips, typed `parameters` (`float`, `bool`, `trigger`), an `entry` state, and ordered `transitions` guarded by `when` expressions and/or `onEnd: true`. Wildcard `from: '*'` transitions (such as a `hurt` interrupt) are checked from any state other than the target.

Attach the built-in `animator` component (`sceneformat.AnimatorComponentName`) to an object in a scene file:

```yaml
components:
  animator:
    states: anim/knight.states.yaml
    startClip: idle
```

Play it on `gameloop.Loop`'s fixed steps with `animclip.NewAnimator` (or `animclip.NewStateMachine` with a custom `Binder`):

```go
lib := resource.NewLibrary(os.DirFS("."))
sm, err := animclip.NewAnimator(built, "knight", animclip.FSStates{FS: os.DirFS(".")}, lib, components)
if err != nil {
	return err
}
sm.OnTransition = func(from, to string) { /* ... */ }
sm.OnEvent = func(state, event string) { /* ... */ }

// Inside gameloop.Loop.Update(dt):
sm.SetFloat("move.x", vx)
sm.SetFloat("velocity.y", vy)
sm.SetBool("on_floor", onFloor)
if jumpPressed {
	sm.Trigger("jump")
}
sm.Update(dt)
```

- **Condition expressions**: `when` supports `||`/`or`, `&&`/`and`, `!`/`not`, `|param|` / `abs(param)`, unary `-`, and comparisons (`==`, `!=`, `<`, `<=`, `>`, `>=`, `≤`, `≥`). Expressions are parsed and type-checked against `parameters` at load time (`ParseStateMachine`).
- **Triggers**: `Trigger(name)` arms a trigger parameter; it is automatically consumed when a transition referencing it fires or cleared at the end of the fixed step (`Update`).
- **Scripted input and testing**: `InputDriver` maps project `input.Actions` (such as `move_left`, `move_right`, `jump`, `attack`, `hurt`) into locomotion parameters (`move.x`, `velocity.y`, `on_floor`, `jump`, `attack`, `hurt`), and `SimulateStateMachine` drives a state machine deterministically across fixed steps to report visited states, transition trace, and stuck states.
- **Validation and references**: `game check` (`tooling/assetcheck`) validates every `*.states.yaml` file and `animator` component, refusing transitions to missing states, unknown clip files, and parameters no transition reads, with exact file and line numbers. `tooling/refs` follows both `animator.states` and `states[].clip` paths when moving files.

### Scene connections

The built-in `animator` component (`sceneformat.RegisterAnimatorComponent` / `sceneformat.AnimatorComponentRegistry`) declares two events and two handlers backed at run time:

| Member | Kind | Arguments / Payload | Description |
| --- | --- | --- | --- |
| `animator.stateChanged` | Event | `sceneformat.AnimatorStateChangedEvent{ObjectID, From, To}` | Emitted once each time the state machine switches to a different state (by transition or `SetState`). |
| `animator.clipEvent` | Event | `sceneformat.AnimatorClipEvent{ObjectID, State, Name}` | Emitted once each time the active state's clip crosses a named cue event during `Update`. |
| `animator.setState` | Handler | `state` (`string`) | Switches the target object's state machine directly to `state` via `SetState`. |
| `animator.trigger` | Handler | `name` (`string`) | Pulses the named trigger parameter on the target object's state machine via `Trigger`. |

Connect a state machine to a scene's `sceneformat.Signals` with `animclip.Connect`:

```go
sig, err := sceneformat.Connect(built.Doc, components, built)
if err != nil {
	return err
}
if err := animclip.Connect(sm, sig, "knight"); err != nil {
	return err
}
```

`animclip.Connect` binds `sm` on `sig` (`sig.BindAnimator`) so `animator.setState` and `animator.trigger` handlers drive it, and emits `animator.stateChanged` and `animator.clipEvent` through `sig` alongside any `OnTransition` / `OnEvent` callbacks. `NewAnimator` also registers `sm` on `built` (`BuiltScene.SetAnimator`, implementing `sceneformat.AnimatorProvider`), so passing `built` as the context to `sceneformat.Connect` lets `animator.setState` and `animator.trigger` drive it even before calling `animclip.Connect`.

State machine resources support `blend1d` and `blend2d` blend spaces (`discrete` nearest-sample switching with hysteresis and phase synchronization, or `blend` linear/barycentric numeric and color blending), `states` nested sub-machines (resolved via `StatesResolver` with cycle detection and exit propagation via `NewStateMachineWithOptions`, `NewAnimator`, or `SimulateStateMachine`), transition `priority` (descending), `switch` (`immediate`, `sync`, `atEnd`) and `xfade` crossfade durations (blending numeric and color tracks linearly while switching discrete frames at midpoint), concurrent `layers` (`replace` or `additive` blend modes with static or parameter-driven weights and optional property/target filters), and 2D root-motion extraction (`WithRootMotion`, `ClearRootMotion`, `RootMotionTarget`, `ConsumeRootMotion`, `PeekRootMotion`, or `StateMachineOptions.RootMotion` / `RootMotionTarget` to suppress frame-0 transform writes during construction) that blends deltas smoothly across crossfades, blend spaces, nested sub-machines, and overlay layers without overwriting `x`, `y`, or `rotation`. Validation requires each state to choose exactly one of `clip`, `blend1d`, `blend2d` or `states`; blend-space axes and layer `weightParam` must name declared `float` parameters, samples must have finite coordinates and clips, and `switch` must be `immediate`, `sync` or `atEnd` with a finite non-negative `xfade`.
