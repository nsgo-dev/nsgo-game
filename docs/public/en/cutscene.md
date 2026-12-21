---
title: cutscene
description: Play videos, or direct cameras, actors and sound on a timeline you can seek.
group: 3D & Real-Time
order: 107
---

`game/cutscene` plays both pre-rendered video cutscenes and in-engine timeline cutscenes in a game, in a scene or between scenes. Video cutscenes play in NSGo's own video view (`core.Video`) over the game's view while pausing `Loop` and `Mixer`. Timeline cutscenes run deterministically on `gameloop.Loop` fixed steps against a 2D `sceneformat.BuiltScene` / `sceneformat.SceneDoc` or a 3D `scenemodel.Built` / `scene3d.Node` scene (`TimelineTarget.Scene3D`), driving camera, actor, skeletal animation state (`anim3d`), localized dialogue, sound effect, music, signal marker, activation, animation-clip, control (nested cutscenes and particles), and game-registered custom tracks. Both kinds are skippable and call the game back when they end.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/cutscene"
```

## Cutscene files

A cutscene is a `Cutscene`, written in YAML as either version 1 (video only, `cutscene.MinVersion`) or version 2 (video or timeline, `cutscene.CurrentVersion`). Published JSON Schemas live at `https://nsgo.games/schemas/cutscene.v1.json` and `https://nsgo.games/schemas/cutscene.v2.json`.

### Video cutscenes (version 1 and 2)

```yaml
version: 1
source: asset:cutscenes/intro.mp4
group: cutscenes
skippable: true
skipAfter: 1.5s
fit: cover
```

| Key | Meaning |
| --- | --- |
| `version` | `1` (`cutscene.MinVersion`) or `2` (`cutscene.CurrentVersion`). |
| `kind` | Optional in version 2: `video` (default when `source` is set) or `timeline`. Forbidden in version 1. |
| `source` | The video: an `asset:` path in the app's resources, a project-relative path or a URL, as `core.Video` takes. Required for video cutscenes. |
| `group` | The mixer group whose volume, times the master volume, the video plays at. Left out: the master volume alone. |
| `skippable` | Whether the player can skip it. Left out: `false`. |
| `skipAfter` | How far into the cutscene a skippable cutscene must play before a skip works, written as Go writes durations (`500ms`, `2s`), so a press meant for the game just before it does not skip it at once. Left out: from the start. |
| `fit` | How the picture fits the screen: `contain` (the default, with bars), `cover` (cropped) or `stretch` (distorted). |
| `transparent` | Leave the screen behind the picture clear rather than black, so the game shows in the bars and through a video with an alpha channel where the platform keeps it. |

### Timeline cutscenes (version 2)

A version 2 timeline cutscene (`*.cutscene.yaml`) sets `kind: timeline`, `length` and ordered `tracks` of clips, each with a `start`, `duration` and optional `easing` (the accepted names follow the example):

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 12s
skippable: true
skipAfter: 1s
tracks:
  - id: camera
    name: Camera
    kind: camera
    clips:
      - id: cam1
        start: 0s
        duration: 1.6s
        easing: hold
        action: hold
        target: door
      - id: cam2
        start: 1.6s
        duration: 2.4s
        easing: easeInOut
        action: pan
        target: knight
      - id: cam3
        start: 4s
        duration: 8s
        action: follow
        target: knight
  - id: knight
    name: Knight
    kind: actor
    target: knight
    clips:
      - id: kn1
        start: 1s
        duration: 2.4s
        easing: easeOut
        action: walk
        fromX: 60
        toX: 220
        state: run
      - id: kn2
        start: 3.4s
        duration: 4.6s
        action: state
        state: idle
  - id: slime
    name: slime_01
    kind: actor
    target: slime_01
    clips:
      - id: sl1
        start: 6s
        duration: 800ms
        easing: easeIn
        action: drop
        fromY: -40
        toY: 276
      - id: sl2
        start: 6.8s
        duration: 5.2s
        action: patrol
        fromX: 420
        toX: 520
        speed: 40
  - id: dialogue
    name: Dialogue
    kind: dialogue
    clips:
      - id: dl1
        start: 3.6s
        duration: 2.4s
        line: intro.knight.01
  - id: sfx
    name: Sound
    kind: sound
    group: sfx
    clips:
      - id: sx1
        start: 200ms
        duration: 600ms
        source: audio/door_slam.wav
  - id: music
    name: Music
    kind: music
    group: music
    clips:
      - id: mu1
        start: 2s
        duration: 10s
        source: audio/cellar_theme.ogg
        fadeIn: 2s
```

Clip easing is `linear` (the default), `easeIn`, `easeOut`, `easeInOut` or `hold`, or any named key interp from [curve](resources.md#curve) except `bezier`, which needs key handles a clip does not have: `smooth`, `step` (the same as `hold`), and `sine`, `quad`, `cubic`, `quart`, `quint`, `expo`, `circ`, `back`, `bounce` or `elastic` with `_in`, `_out` or `_in_out`, such as `back_out` or `bounce_out`. `back_*` and `elastic_*` overshoot: positions, rotations, yaw, the orbit angle and the 2D camera's `x`/`y` move past the end value (or behind the start) mid-clip and settle on it at the clip's end. Where an overshoot would be invalid it is held back: `dolly` and `move3d` with `path` stay between the path's start and end, a 3D camera `move` keeps its field of view between 1 and 179 degrees (or the authored values, if they lie outside that), a `move3d` scale component does not drop below zero (or below a negative endpoint), the 2D camera's `zoom` stays between its start and end values, and blend weights stay in [0, 1].

| Track kind | Track fields | Clip actions & fields |
| --- | --- | --- |
| `camera` (2D) | `id`, `name`, `kind`, `clips` | `action: hold` (`target` or `toX`/`toY`, optional `offsetX`/`offsetY`, `zoom`), `action: pan` (`target` or `toX`/`toY`, optional `fromX`/`fromY`, `offsetX`/`offsetY`, `zoom`, `easing`), `action: follow` (`target`, optional `offsetX`/`offsetY`, `zoom`). |
| `camera` (3D, scene v4+) | `id`, `name`, `kind`, `clips` | `action: shot` (`pos` plus `target` with optional `offset`, `lookAt` or `euler` degrees, optional `fov` or `focalLength`), `action: move` (`fromPos`/`toPos`, `fromLookAt`/`toLookAt`, `fromEuler`/`toEuler` or `target`+`offset`, optional `fromFov`/`fov` or `fromFocalLength`/`focalLength`, `easing`), `action: orbit` (`target`+`offset` or `lookAt`, `radius`, `endAngle`, optional `startAngle`, `height`, `fov` or `focalLength`, `easing`), `action: dolly` (`path` naming a `Path3D` object, optional `target`+`offset` or `lookAt`, `orient: level|tangent` when following the tangent, `fov` or `focalLength`, `easing`), `action: useCamera` (`target` naming a 3D camera object, or a glTF model's camera by the ID `scenemodel` gives it, `<model-object>/<camera-name>` or `<model-object>/#<node-index>` (see [scenemodel](scenemodel.md)), optional `fov` or `focalLength`), `action: shake` (optional `posAmplitude`, `rotAmplitude`, `frequency`, `decay`, `strength`, `seed`, `easing`; adds a seeded offset to the pose of the other camera clips). Clips using `focalLength` also accept optional `sensorWidth` (default 36), `sensorHeight` (default 24) and `sensorFit` (`auto`, `horizontal` or `vertical`, default `auto`). Top-level `blendOut` smoothly blends back to the gameplay camera with `scene3d.Camera.Lerp` over `[length - blendOut, length]`. |
| `actor` (2D & 3D) | `id`, `name`, `kind`, `target` (scene object ID), `clips` | 2D: `action: walk` (`toX`/`toY`, optional `fromX`/`fromY`, `state`, `easing`), `action: drop` (`toY`, optional `fromY`/`fromX`/`toX`, `state`, `easing`), `action: patrol` (`toX`/`toY`, optional `fromX`/`fromY`, `speed`, `state`, `easing`). 3D (scene v4+): `action: move3d` (`toPos` with optional `fromPos`, or `path` naming a `Path3D` object; path clips accept `orient: yaw|level|tangent` and default to `yaw`; optional `fromYaw`/`toYaw` in degrees, or `toRot` with optional `fromRot` as `[x, y, z]` degrees applied like the scene's `rotX`/`rotY`/`rotZ` and slerped; optional `toScale` with optional `fromScale` as `[x, y, z]`; `state`, `crossfade`, `easing`; at least one of `toPos`, `path`, `toYaw`, `toRot` or `toScale`). Both 2D & 3D: `action: state` (`state`, optional `crossfade` duration for `anim3d`). |
| `dialogue` | `id`, `name`, `kind`, `clips` | `line` (required l10n key — text lives in the localization tables, never inline), optional `speaker`. |
| `sound` | `id`, `name`, `kind`, optional `group` (default `sfx`), `clips` | `source` (audio path or URI), optional `group`, `volume` (`[0, 1]`). |
| `music` | `id`, `name`, `kind`, optional `group` (default `music`), `clips` | `source`, optional `group`, `volume` (`[0, 1]`), `fadeIn`, `fadeOut`, `loop`. |
| `signal` | `id`, `name`, `kind`, `markers` | Markers with `at`, `name`, optional scalar `args` (deterministic key order), and optional `onSkip` (`ignore` default, or `fire`). |
| `activation` | `id`, `name`, `kind`, `target` (scene object ID), `clips` | Timing-only clips (`start`, `duration`); target object is visible only during clips (in a 3D scene, the target's `scene3d.Node.Visible`). |
| `animation` | `id`, `name`, `kind`, `target` (scene object ID), `clips` | `animation` (path to a `resource.Animation` file), optional `speed`, `clipOffset`, `loop`, `easeIn`, `easeOut`, `easing`, `blend` (`replace` by default or `add`) and `hold` (when false, pre-clip values are restored after the clip). `speed` advances resource seconds per timeline second, `clipOffset` selects the resource time at the clip start, and `loop` wraps the mapped time. Additive clips apply numeric offsets over the pose below, including `light.intensity`, `light.range`, `light.innerCone`, `light.outerCone` and `morph.<target>`, and treat `1` as the identity for scale keys. Frame, color (including `light.color`), flip and boolean tracks cannot be additive. In a 3D scene, `x`, `y`, `posZ`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY` and `scaleZ` also move the target's `scene3d.Node`, `light.intensity`, `light.range`, `light.innerCone`, `light.outerCone` and `light.color` drive its light, `morph.<targetName>` (or `morph.<index>`) drives its model's morph target weights, and on a 3D camera object `camera.fov`, `camera.orthoHeight`, `camera.near` and `camera.far` key its lens, which a camera-track clip's `fov` overrides for that clip's pose. Numeric `keys`, discrete `frames` (`sprite.frame`) and RGBA `colors` (`tint`, `FieldColor` components, `light.color`, `material.baseColor`, `material.emissive`) are sampled, and in a 3D scene `alpha`, `material.baseColor`, `material.opacity`, `material.metallic`, `material.roughness`, `material.emissive`, `material.emissiveStrength`, `material.uvOffsetX`, `material.uvOffsetY`, `material.uvScaleX`, `material.uvScaleY` and `material.uvRotation` drive the target's built `scenemodel.Part.Material` values. |
| `control` | `id`, `name`, `kind`, optional `target`, `clips` | Exactly one of `cutscene` (nested timeline cutscene path, guarded against cycles and capped at `MaxNestingDepth`), `particles` (2D particle definition path, optional clip `target`, `offsetX`, `offsetY`) or `particles3d` (3D timelines only: version 1 3D particle emitter definition path, optional clip `target` and local-space `offset: [x, y, z]`; `offsetX`/`offsetY` are refused). |
| `ik` (3D, scene v4+) | `id`, `name`, `kind`, `upper`, `lower`, `end` or `chain` (scene object IDs, each the child of the one before), optional `limits` (with `upper`, `lower` and `end` only), `solver`, `iterations`, `tolerance` (with `chain` only), `clips` | Exactly one of `target` (scene object ID) or `targetPos` (`[x, y, z]` world point), `pole` (`[x, y, z]` world point) or `poleTarget` (scene object ID), one of them required with `upper`, `lower` and `end`, at most one with `chain`, optional `easeIn`, `easeOut`, `easing`. A `chain` uses FABRIK by default or `solver: ccd`; `iterations` is 1..64 and `tolerance` is a non-negative world distance. See Two-bone IK tracks (3D) and IK chains below. |
| `stretch` (3D, scene v4+) | `id`, `name`, `kind`, `object` (scene object ID), optional `axis` (`x`, `y` default, `z`, `-x`, `-y`, `-z`), `volume` (`xz` default, `x`, `z`, `none`), `restLength`, `clips` | Exactly one of `target` (scene object ID) or `targetPos` (`[x, y, z]` world point), optional `bulge` (default `1`), `easeIn`, `easeOut`, `easing`. See Stretch tracks (3D) below. |
| `driver` | `id`, `name`, `kind`, `target` (scene object ID), `property`, `expr`, optional `vars`, `clips` | Timing clips with optional `easeIn`, `easeOut`, `easing` and `hold`. Each frame the expression sets the target channel, blended over its undriven value by the clip's ease weight. |
| `aim` (3D, scene v4+) | `id`, `name`, `kind`, `target` (scene object ID), `clips` | Exactly one of `target` and `targetPos`, optional `offset`, `axis: full|yaw`, `easeIn`, `easeOut`, `easing`; turns the object's local -Z axis toward the target. |
| `splineik` (3D, scene v4+) | `id`, `name`, `kind`, `chain` (two or more scene object IDs, root first, each the child of the one before), `clips` | `path` (`Path3D` scene object ID), optional `distance`, `toDistance` (arc lengths in scene units), `easeIn`, `easeOut`, `easing`. See Spline IK tracks (3D) below. |
| `ragdoll` (3D, scene v4+) | `id`, `name`, `kind`, `target` (scene object ID at the root of the ragdoll), `clips` | Optional `velocity` (`[x, y, z]` initial linear velocity in m/s), `easeIn`, `easeOut`, `easing`, `hold`. Format only for now; see below. |
| `copy` (3D, scene v4+) | `id`, `name`, `kind`, `target` (constrained scene object ID), `clips` | `target` (source scene object ID), at least one of `location`, `rotation`, `scale` (distinct lowercase letters from `xyz`), optional `mix` (`replace` default, or `add`), `offset` (`[x, y, z]`, only with `location`), `influence` in `(0, 1]`, `easeIn`, `easeOut`, `easing`. See Copy tracks (3D) below. |
| `parent` (3D, scene v4+) | `id`, `name`, `kind`, `target` (scene object ID of the child being carried), `clips` | `parent` (scene object ID the child follows), optional `keepWorld` (default `true`; with `false`, optional `pos` `[x, y, z]` local offset and `euler` `[pitch, yaw, roll]` degrees), optional `hold` (keep the world pose at release). See Parent tracks (3D) below. |
| `spring` (3D, scene v4+) | `id`, `name`, `kind`, `root`, `tip` (scene object IDs, `tip` below `root`), `spring`, `clips` | `spring` holds non-negative `stiffness` and `radius`, `drag` in `[0, 1]`, optional `gravity` and `wind`, and optional sphere `colliders` on other scene objects (`object`, `radius`, `offset`); clips take optional `easeIn`, `easeOut`, `easing`. See Spring tracks (3D) below. |
| `simulation` (3D, scene v4+) | `id`, `name`, `kind`, `clips` (no `target`; clips may not overlap) | `start`, `duration` (at most `60s`), optional `hold` (defaults to `true`: keeps the final simulated pose after the clip; `false` returns to the initial snapshot pose). Replays `Scene3DTarget.Physics` at 60 Hz. See Rigid-body simulation tracks (3D) below. |
| `<namespace>.<name>` | `id`, `name`, `kind`, optional `target`, `clips` | Registered via `cutscene.RegisterTrackKind(spec)`; clip parameters live under `custom:` (deterministic key order) with optional `easeIn`, `easeOut`, `easing` and `hold`. |

An `aim` track turns a scene object's local -Z axis toward a moving scene object or world point on every `Update` and `Seek`. `axis: yaw` turns only around +Y, preserving pitch and roll. Aim tracks require 3D scene objects and reject the object itself or a descendant as a target.

A `kind: ragdoll` track is reserved for handing the object tree under `target` to a ragdoll simulation during each clip, starting it with the optional `velocity`. Only the file format exists so far: `Parse` and `Encode` read and write it, and `Parse` refuses a missing or blank `target`, a clip-level `target`, fields of other track kinds, a non-finite `velocity`, `velocity` on any other track kind, and a ragdoll track in a cutscene that uses 2D actions. `NewTimelinePlayer` refuses every ragdoll track until the simulation lands (#3270); against a 2D scene or one older than version 4 it reports that mismatch instead.

A `driver` track sets one channel of its `target` from a number-valued `pkg/expr` expression, such as `property: rotZ` with `expr: "-cart.x / 0.5"`. `property` is one of `x`, `y`, `posZ`, `originX`, `originY`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, `scaleZ`, `alpha`, or `<component>.<field>`. `vars` maps identifier-safe aliases to `<objectID>.<channel>` references, for object IDs such as `front-hub` that an expression cannot name directly. The aliases `t`, `local`, `self` and `pi` are reserved. `Parse` refuses a driver track without `target`, `property` or `expr`, with an unknown property, with a syntax error in `expr` (the error names the column), with a malformed `vars` entry, or with `markers`. It also refuses clip fields that belong to another track kind, and `property`, `expr` or `vars` on any other track kind.

The expression reads `t` (timeline time in seconds), `local` (clip-local time in seconds, the clip's duration while a held clip holds), `self` (the target channel's value before this driver runs, so `self + 0.1 * sin(t * 6)` layers noise over keys), `pi`, every scene object's channels as `<objectID>.<channel>` (with the same channel names as `property`, and `<objectID>.<component>.<field>` for a numeric component field), and each `vars` alias. Beside the `pkg/expr` builtins (`floor`, `round`, `abs`, `min`, `max`, `clamp`) it may call `sin`, `cos`, `tan`, `atan2`, `sqrt`, `pow`, `lerp(from, to, u)` and `mod`, which is floored, unlike `%`. All are pure float64, so a seek stays deterministic.

`NewTimelinePlayer` binds every driver against the scene and refuses, with a `TimelineFieldError` at the track field, a `target` or object the scene lacks, an unknown channel or a channel the object does not have (such as a missing component field), a bare name that is none of the above, a non-number expression, a light or camera parameter (`light.*`, `camera.*`), and a dependency cycle between drivers (A reads what B writes while B reads what A writes, directly or through others); the cycle error names the tracks on it. `game check` makes the same checks against the cutscene's scene, except whether a component field exists.

Each `Update` and `Seek` runs the drivers after actor, animation and activation tracks and before control, camera and (in 3D) parent, `copy`, `aim`, `ik`, `splineik` and `spring` tracks, so in 3D a camera target or `ik` goal a driver moves is seen in the same frame. A 2D camera `follow` clip reads its target's `actor` track rather than the scene object, so it does not follow a position that a driver (or an `animation` clip) writes; `ActorPosition` does report the driven position. Drivers run in dependency order (one that reads `a.x` runs after the one that writes `a.x`), and in file order otherwise; reading the channel a driver writes itself is the value before it runs, not a dependency. A driver writes through the same path as an animation clip, including the 3D `scene3d.Node` and preserving signed and unsigned integer types on numeric `<component>.<field>` channels (clamping unsigned channels at `0`), and its target is restored from its snapshot at the start of every frame, so `Seek(t)` equals stepping to `t`, a clip without `hold` leaves the channel at its undriven value after it ends, and `Reset` restores the object. A runtime evaluation error, such as `1 / (t - t)` or `sqrt` of a negative number, leaves the channel at its undriven value for that frame and is reported once per track, until `Reset`, through `TimelineTarget.OnDriverError`.

### 3D timeline cutscenes (version 4+ scenes)

A 3D timeline cutscene uses the same `version: 2` format (`cutscene.v2.json`), referencing a version 4+ 3D scene, with 3D camera actions (`shot`, `move`, `orbit`, `dolly`, `useCamera`, `shake`), 3D actor motion (`move3d`), skeletal animation states (`state` with `crossfade`), and an optional top-level `blendOut`:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/keep.scene.yaml
length: 6s
blendOut: 800ms
skippable: true
tracks:
  - id: camera
    kind: camera
    clips:
      - id: open
        start: 0s
        duration: 2s
        action: shot
        target: hero
        pos: [0, 4, 12]
        offset: [0, 1.2, 0]
        fov: 52
      - id: sweep
        start: 2s
        duration: 4s
        easing: easeInOut
        action: dolly
        target: hero
        offset: [0, 1.2, 0]
        fov: 55
        path: cam_path
  - id: hero
    kind: actor
    target: hero
    clips:
      - id: approach
        start: 0s
        duration: 3s
        easing: easeOut
        action: move3d
        fromPos: [0, 0, 6]
        toPos: [0, 0, 0]
        state: run
        crossfade: 200ms
      - id: idle
        start: 3s
        duration: 3s
        action: state
        state: idle
        crossfade: 200ms
```

`cutscene.Parse(data)` reads both versions strictly, refusing unknown keys, a second YAML document, unsupported versions, timeline fields in version 1, mixing video and timeline fields, mixing 2D-only and 3D-only actions in one cutscene, overlapping clips on non-sound tracks (unless a custom track sets `AllowOverlap`), unregistered custom track kinds (naming the kind and namespace prefix), non-finite numbers and negative or non-string durations. `cutscene.Encode(c)` writes canonical 2-space YAML (prefixing version 2 files with `SchemaCommentV2` and keeping version 1 output unchanged) so files round-trip byte for byte. A cutscene constructed in code may leave `Version` at 0.

3D camera clips (`shot`, `move`, `orbit`, `dolly`, `useCamera`) accept `focalLength` (mm) in place of `fov`, together with optional `sensorWidth` (default 36), `sensorHeight` (default 24) and `sensorFit` (`auto`, `horizontal` or `vertical`, default `auto`). `move` clips also accept `fromFocalLength` in place of `fromFov`, and may set `focalLength` alone to animate only the lens. `auto` applies `sensorWidth` to the larger viewport dimension (horizontal fit when `aspect >= 1`, vertical fit using `sensorWidth` when `aspect < 1`), matching Blender's sensor-fit rule. Lens fields resolve against the output aspect ratio, sensor fields require `focalLength`, and `focalLength`/`fromFocalLength` are mutually exclusive with `fov`/`fromFov`.

### IK chains

A `chain` form extends an IK track to three or more direct-child scene objects from root to tip, and cannot be combined with `upper`, `lower` and `end`. The tip keeps its local rotation and is placed on the goal while every earlier joint is turned, in the space of the root's parent as the two-bone form solves. FABRIK is the default solver, and CCD is selected with `solver: ccd`; `iterations` defaults to 10 and `tolerance`, the world distance at which the solver stops, to 0.0001 (under a non-uniformly scaled ancestor it is measured along the ancestor's most scaled axis). Every joint but the last two must scale its three axes alike, because turning a joint below a non-uniformly scaled one would shear the segments; ancestors of the root may have any scale. `pole` or `poleTarget` is optional on chain clips: when set, each interior joint is turned after the solve about the line through its two neighbours toward the pole, so the chain bends to the pole's side; without it the chain bends the way its start pose bends. Each frame restores every chain joint but the tip to its `NewTimelinePlayer` rotation before solving, and `easeIn`, `easeOut` and `easing` slerp each joint from that rotation to the solved one, so seeking and stepped playback give the same pose. `NewTimelinePlayer` and `game check` refuse a missing chain object, a joint that is not the direct child of the one before, a non-uniform scale where it is not allowed, and a clip `target` or `poleTarget` at or below the root, with the `tracks[i].chain[k]` field path, or `tracks[i].clips[c].target` or `tracks[i].clips[c].poleTarget` for the clip's objects. `limits` apply to the two-bone form only, and `cutscene.Parse` refuses them on a chain track at `tracks[i].limits`. A `splineik` track also names its joints in `chain`, but lays them along a path rather than reaching a goal; see Spline IK tracks (3D) below.

```yaml
- id: tail
  kind: ik
  chain: [tail_1, tail_2, tail_3, tail_tip]
  solver: fabrik
  iterations: 12
  tolerance: 0.001
  clips:
    - start: 0s
      duration: 2s
      targetPos: [1, 1.2, 0]
      pole: [0, 2, 1]
```

### Seeded camera shake (3D)

A 3D camera clip with `action: shake` adds a deterministic, decaying offset to the pose the other camera clips produce, for impacts, landings and handheld shots. It is a pure function of clip-local time and the seed, so `Seek(t)` gives the same pose whatever order frames are seeked or stepped in, and a headless renderer that poses each frame with `Seek` sees the same shake as a full playback.

```yaml
  - id: impact
    kind: camera
    clips:
      - id: hit
        start: 600ms
        duration: 800ms
        action: shake
        posAmplitude: [0.3, 0.3, 0.1]
        rotAmplitude: [1.5, 1.5, 2]
        frequency: 18
        decay: 1.25
        seed: 7
```

| Field | Meaning | Default |
| --- | --- | --- |
| `posAmplitude` | World-space position amplitude `[x, y, z]`, non-negative | `camera.DefaultImpulseProfile()`'s |
| `rotAmplitude` | Pitch, yaw and roll amplitude in degrees, non-negative | `camera.DefaultImpulseProfile()`'s |
| `frequency` | Noise frequency in cycles per second, positive | 18 |
| `decay` | Strength lost per second, non-negative; `0` keeps the strength constant | 2.5 |
| `strength` | Initial strength, non-negative; amplitudes scale with its square | 1 |
| `seed` | Selects the noise pattern; `0` uses a fixed default | 0 |
| `easing` | Fades the shake out over the clip: the offset is multiplied by `1 - easing(u)` for `u` from 0 at the clip's start to 1 at its end, so `linear` fades evenly, `easeOut` leaves a smooth tail and `hold` keeps full strength until the end | `linear` |

At `local` seconds into the clip the strength is `strength - decay * local`; once it reaches zero the clip adds nothing. The noise channels and seeding are `camera.SampleImpulse`, the sampler `Director` impulses use, so the same profile and seed shake the same way in both. The position offset is added in world space and the rotation offset is applied as a local pitch, yaw and roll after the base rotation.

Shake clips are evaluated after every pose clip, on any camera track, so a shake track listed before the pose track still shakes it, and overlapping shake clips on different tracks add up. Outside `[start, start + duration)` a shake clip contributes nothing. A shake clip is not a pose clip: a timeline whose only camera clips are shakes shakes the scene camera, and `blendOut` blends from the shaken pose. When `TimelineTarget.Director` is set, the offset is multiplied by `Director.ImpulseScale()` (its `ImpulseGain` times `ReducedMotionImpulseScale` while reduced motion is on), so the reduced-motion setting turns cutscene shake down as it does Director impulses.

`Parse` refuses pose fields (`pos`, `lookAt`, `euler`, `target`, `offset`, `fov`, `path`, ...) on a shake clip, shake fields on every other action and track kind, `frequency <= 0`, negative `decay`, `strength` or amplitude components, non-finite values, and `shake` in a 2D cutscene.

### Model node-path IDs (3D)

In a 3D scene, every track or clip field that accepts a scene object ID (`target`, `upper`, `lower`, `end`, `chain`, `root`, `tip`, `object`, `parent`, `spring.colliders[].object`, driver `vars`, and inner animation track `target`) also accepts a glTF model node path:

- `<objectID>/<nodeName>` — the unique built glTF node named `<nodeName>` inside the `model:` object `<objectID>` (for example `hero/Thigh`, `hero/Shin`, `hero/Foot`, or `squad_1/hero/Thigh` for an instanced scene object).
- `<objectID>/#<nodeIndex>` — the built glTF node at zero-based glTF node index `<nodeIndex>` (for example `hero/#3`), required when a node is unnamed or shares a name with another built node in the model.

A name works in a path only when it reads back as its node, so `scenemodel.Built.NodePath` and `Model.NodeID` write a node as `<objectID>/<nodeName>` only when its trimmed name is not empty, does not start with `#` (a node named `#3` is not node 3), has no `/`, and no other built node of the model has it; every other node they write as `<objectID>/#<nodeIndex>`.

`TimelinePlayer` resolves node paths by default through `scenemodel.Built.Node` (with `Scene3DTarget.Node` still taking precedence when provided). Posing joint nodes inside a skinned glTF model with `ik`, `aim`, `copy`, `parent`, `splineik`, `spring`, `stretch`, `driver` or `animation` tracks updates their `scene3d.Node.Local` transforms in place so the skinned mesh follows on the next draw. Resource `animation:` tracks on a node path animate its local transform channels (`x`, `y`, `posZ`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, `scaleZ`); `gltfClip:` remains on the model object itself. `Parse` refuses malformed paths with leading or trailing `/` or blank segments, and `game check` validates node paths, parent-child chains, cycles and uniform-scale rules against the model, reporting unknown nodes with the path and the nearest existing node names (or `#<index>` alternatives when a name is duplicated).

### Two-bone IK tracks (3D)

A `kind: ik` track poses a chain of three 3D nodes — either scene objects or glTF model joints named with `<objectID>/<nodeName>` / `<objectID>/#<nodeIndex>` — each the direct child of the one before, so that the last one reaches a goal: a rider's leg following a pedal, an arm reaching for a lever, a foot staying planted while the hip moves. It solves through `anim3d.SolveTwoBoneIK`, and when posing joints of a skinned glTF `model:` object, the skinned mesh follows automatically.

```yaml
- id: right_leg
  kind: ik
  upper: hip_r       # joint objects, each the child of the one before
  lower: knee_r
  end: ankle_r
  limits:            # optional: hinge (with axis) or swing cone (without axis), degrees from rest
    - {joint: knee_r, axis: [1, 0, 0], min: 0, max: 150}
    - {joint: hip_r, max: 100}
  clips:
    - id: pedal
      start: 0s
      duration: 2s
      target: pedal_r_foot      # a scene object ID, or
      # targetPos: [x, y, z]    # a world point
      pole: [0.6, 0.8, 0.1]     # world point the knee bends towards, or
      # poleTarget: knee_r_pole # a scene object ID, read every frame
      easeIn: 200ms             # optional blend, as on animation clips
      easeOut: 200ms
```

- Each clip names exactly one goal, `target` (a scene object whose current world position is used) or `targetPos` (a world point), and exactly one pole the middle joint bends towards: `pole`, a fixed world point, or `poleTarget`, a scene object whose current world position is read every frame like `target`'s. A fixed pole only suits a rig that stays where the cutscene was authored; once the rig walks past it the knee flips to the other side, so a moving character parents a pole object under its hips or root and names it in `poleTarget`. `easeIn`, `easeOut` and `easing` blend the solved rotations over the ones the joints would otherwise have, as on animation clips; `hold` is not accepted.
- The track is solved after actor, animation and activation tracks on every `Update` and `Seek`, so it turns `upper` and `lower` from wherever those tracks left them and follows a target or a chain ancestor that they move in the same frame. Several `ik` tracks are solved in file order, before camera tracks.
- The solve writes only the local rotations of `upper` and `lower` (on their `scene3d.Node` and on their scene object); `end` keeps its own rotation. For the whole cutscene, not only during clips, the local rotations of `upper` and `lower` are reset to their values at `NewTimelinePlayer` at the start of every frame, before the other tracks and the solve run, so a rotation the game sets on them during playback is overwritten; their position and scale are left alone. Between and outside clips the joints keep the rotation the other tracks give. Each frame is solved from that pose, so `Seek(t)` gives the same pose as stepping to `t`, and `Reset` restores the joints. Inside a nested cutscene (a `control` clip) the nested player poses only while the parent is inside the clip's window, so there `Seek` and stepping can leave different poses before and after the window, as for the nested cutscene's other tracks.
- An optional track-level `limits` list constrains `upper` and `lower`, at most one entry per joint, each measured from the joint's local rotation at `NewTimelinePlayer`. An entry with `axis` is a hinge: `{joint: knee, axis: [1, 0, 0], min: 0, max: 150}` keeps the rotation about the non-zero local `axis` within `min` to `max` degrees (`-180 <= min <= max <= 180`, `min` defaults to -180) and removes any rotation off it. An entry without `axis` is a swing cone: `{joint: hip, max: 100}` keeps the joint's total rotation within `max` degrees (`0 < max <= 180`) and takes no `min`. When a track has `limits`, the solver clamps the analytic two-bone result and runs a fixed number of deterministic constrained CCD sweeps over `lower` and `upper` (clamping after each step through `anim3d.ClampJointLimit`) before `easeIn` and `easeOut` blend the result. A goal reachable within the limits puts `end` on it (falling back to the reflected pole or hinge interior if the clip's `pole` lies on the forbidden side), and an unreachable goal brings `end` closer than clamping the analytic solve alone while preserving bone lengths. Tracks without `limits` run the analytic solve unchanged.
- A goal within reach puts `end` on it, where the scene is drawn; one out of reach points the chain straight at it, fully stretched (within any `limits`). Bone lengths never change. The chain is solved in the space of `upper`'s parent with the matrices the scene is drawn with, so ancestors may have any scale, non-uniform included, and `lower` and `end` may too; `upper` itself must scale every axis alike. An actor or animation track that scales `upper` unevenly during playback is not caught and leaves `end` off the goal.
- `ik` tracks are 3D only, like `move3d`. `Parse` refuses a track without `upper`, `lower` or `end`, with a repeated joint or a track-level `target`, and a clip without exactly one of `target` and `targetPos` or of `pole` and `poleTarget` (at most one of the latter on a `chain` track), or with a non-finite point. It also refuses a limit whose `joint` is not the track's `upper` or `lower` or repeats another limit's, an `axis` that is zero or not finite, a missing or non-finite `max`, a hinge angle outside the ranges above, and `min` on a cone, and `limits` on any other kind of track. `NewTimelinePlayer` and `game check` refuse an object the scene does not have, a chain whose joints are not each the child of the one before, an `upper` with non-uniform scale, and a `target` or `poleTarget` that is part of the chain or below it.

### Spline IK tracks (3D)

A `kind: splineik` track lays a chain of 3D nodes of any length (scene objects or glTF model joints via `<objectID>/<nodeName>` / `<objectID>/#<nodeIndex>`) along a `Path3D`, each the direct child of the one before: a tail, a tentacle, a spine, a rope or a snake. Sliding the chain along the path gives crawling and slithering motion through `anim3d.SolveSplineIK`.

```yaml
- id: tail
  kind: splineik
  chain: [t0, t1, t2, t3]   # root first, each the child of the one before
  clips:
    - id: slither
      start: 0s
      duration: 2s
      path: tail_curve      # a Path3D scene object ID
      distance: 0           # arc length where the root sits, default 0
      toDistance: 0.8       # optional: where the root is at the end of the clip
      easeIn: 200ms         # optional blend, as on ik clips
```

- The root sits at arc length `distance` along `path`, in scene units; with `toDistance` it moves there over the clip, following `easing`. Each next joint is placed on the path further along, at the first point whose straight-line distance from the previous joint is the bone's rest length, so bone lengths never change. Before the start or past the end of an open path the chain continues straight along the path's tangent there; a closed path wraps. `easeIn`, `easeOut` and `easing` blend the solved pose over the one the joints would otherwise have; `hold` is not accepted.
- The solve writes the root's local position and the local rotation of every joint but the tip, which keeps its own rotation; each rotation is the smallest turn that lays its bone along the path. They are reset to their values at `NewTimelinePlayer` at the start of every frame, so `Seek(t)` gives the same pose as stepping to `t` and `Reset` restores the chain, as for `ik` tracks. The track is solved after actor, animation, activation, aim and `ik` tracks, in file order, and before camera tracks, so a chain ancestor that an actor track moves in the same frame is followed.
- The path is read once, at its pose when `NewTimelinePlayer` runs, as for `dolly` and `move3d`; its points' `tilt` does not roll the chain. Every joint but the tip must scale every axis alike; ancestors may have any scale, though a non-uniformly scaled ancestor stretches the bones away from the path.
- `splineik` tracks are 3D only. `Parse` refuses a `chain` of fewer than two objects or with a blank or repeated entry, `chain` on other track kinds, `target`, `upper`, `lower` or `end` on a `splineik` track, a clip without `path`, a non-finite `distance` or `toDistance`, `distance` or `toDistance` on other track kinds, and any field of another track kind on a clip, such as `offset`. `NewTimelinePlayer` and `game check` refuse a chain object the scene does not have, a joint that is not the direct child of the one before, a joint other than the tip with non-uniform scale, and a `path` that is not a `Path3D` object, at `tracks[i].chain[k]` and `tracks[i].clips[j].path`.

### Copy tracks (3D)

A `kind: copy` track makes a 3D scene object copy another object's world location, rotation and/or scale on the axes each clip lists, with blended influence (like Blender's Copy Location, Copy Rotation and Copy Scale constraints): a lantern riding on a moving cart, a shadow blob following a character only on X/Z, a passenger inheriting a vehicle's heading without its pitch, or a prop scaling with another prop. The track's `target` is the constrained object; each clip's `target` is the source object.

```yaml
- id: lamp_rides_cart
  kind: copy
  target: lamp              # the object being constrained
  clips:
    - id: ride
      start: 1s
      duration: 3s
      target: cart          # source object whose world transform is copied
      location: xyz         # axes to copy; omitted = channel not copied
      rotation: "y"         # quote y, which YAML 1.1 tools read as a boolean; "xyz" copies the full rotation
      scale: ""             # not copied
      mix: replace          # "replace" (default) or "add"
      offset: [0, 1.5, 0]   # optional world offset added on the listed location axes
      influence: 1          # optional constant weight in (0, 1], default 1
      easeIn: 500ms         # optional blend in and out, as on animation and ik clips
      easeOut: 500ms
```

- Each frame, copies are read in world space from the source object's current world matrix and written into the constrained object's parent space through the inverse parent world matrix (updating both the `scene3d.Node` and the scene object), so parented objects and parented sources both work. Only the listed axes are written; unlisted axes keep what earlier tracks left, and `offset` components on unlisted `location` axes have no effect.
- `location` copies world position; `rotation: xyz` (in any letter order) copies the full world rotation as a quaternion, while a subset decomposes world rotation into the scene's fixed-axis X, Y, Z Euler angles (`rotX`/`rotY`/`rotZ`, selecting the smaller-norm branch so yaw stays continuous past ±90°) and copies only those axes; `scale` copies world scale per axis. Rotation and scale are skipped on a frame whose world or parent-relative matrix cannot be decomposed into translation, rotation and scale (for example under a sheared non-uniformly scaled ancestor).
- `mix: add` adds the source's world location (plus `offset` on listed axes) and partial Euler rotation angles to the object's own pose, composes full `xyz` rotation (`src * own`), and multiplies scale per listed axis (treating `1` as the identity, like additive animation clips).
- The effective weight is `influence` times the clip's ease weight (`easeIn`, `easeOut`, `easing`); location and scale lerp and rotation slerps from the pose earlier tracks left toward the copied value. `hold` is not accepted.
- Evaluated in `applyPose3D` after actor, animation, activation and `parent` tracks in one file-ordered pass shared with `aim` tracks, and before `ik`, `splineik` and camera tracks, so chained `copy` tracks resolve in file order and `aim`, `ik` and camera tracks see the constrained object's copied transform in the same frame.
- For the whole cutscene, the channels (`location`, `rotation`, `scale`) a `copy` track writes on its object are reset to their values at `NewTimelinePlayer` at the start of every frame, like `ik` joints, so `Seek(t)` matches stepping to `t`; outside clips the object keeps what earlier tracks give, and `Reset` restores the scene-file transform.
- `copy` tracks are 3D only. `Parse` refuses a missing track `target` or clip `target`, a source equal to the constrained object, clips with all three of `location`, `rotation` and `scale` empty, invalid or repeated axis letters, an unknown `mix`, a non-finite or out-of-range `influence`, `offset` without `location`, `hold`, and foreign clip fields. `NewTimelinePlayer` and `game check` refuse a 2D or pre-v4 scene, a missing constrained object or source object, and a source that is the constrained object or one of its descendants, with field paths.

### Parent tracks (3D)

A `kind: parent` track attaches a 3D scene object (`target`, the child) to another scene object (`parent`) for each clip's span without modifying the scene document tree: pick up, carry, hand over and drop props.

```yaml
- id: carry_cup
  kind: parent
  target: cup               # scene object ID of the child being carried
  clips:
    - id: held
      start: 1s
      duration: 1s
      parent: hand          # scene object ID the child follows during the clip
      keepWorld: true       # optional, default true: capture offset at clip start
      hold: true            # optional: keep the world pose at release after the clip
    - id: snap_to_socket
      start: 2.5s
      duration: 1s
      parent: hand_b
      keepWorld: false      # snap to parent's origin plus optional pos and euler
      pos: [0, -0.3, 0]     # optional local offset [x, y, z] (keepWorld: false only)
      euler: [0, 90, 0]     # optional local rotation [pitch, yaw, roll] degrees (keepWorld: false only)
```

- With `keepWorld: true` (the default when omitted), the child's world pose is continuous at the clip's start: the player captures `offset = parentWorld(start)⁻¹ · childWorld(start)` from the timeline poses evaluated at `start` (not from playback history), and computes `world = parentWorld(t) · offset` on every frame. With `keepWorld: false`, the child snaps to `parent`'s origin plus the optional `pos` (`[x, y, z]`) and `euler` (`[pitch, yaw, roll]` degrees), keeping the child's local scale.
- Without `hold`, the child returns to the pose its other tracks (or authored scene transform) give it once the clip ends. With `hold: true`, the child stays at the world pose it had at the clip's last instant until a later clip on the track takes over. `Reset` restores the authored pose.
- The scene graph's authored parenting is never mutated: each frame the player solves `local = authoredParent⁻¹ · world` on the drawn matrices (as `scene3d.Node.SetParent` does) and writes the local transform to both the `scene3d.Node` and the `ObjectDoc`. Every frame starts from the `NewTimelinePlayer` snapshot so `Seek(t)` matches stepping to `t` forward, backward and across `hold` or handoff boundaries.
- Parent tracks run after actor, animation, activation and driver tracks and before `copy`, `aim`, `ik`, `splineik`, `spring` and camera tracks, in file order. A parent moved by `move3d`, an `animation` clip or an earlier `parent` track in the same frame is followed, and a `copy`, `aim`, `ik` or camera clip targeting the carried object follows its live pose.
- `parent` tracks are 3D only. `Parse` refuses a missing or blank track `target`, a clip without `parent`, overlapping clips on one track, `pos` or `euler` with `keepWorld: true` (or omitted), non-finite `pos`/`euler`, foreign clip fields, and a `parent` track in a 2D cutscene. `NewTimelinePlayer` and `game check` refuse a `target` or `parent` missing from the scene and any cycle (`parent` is `target` or below it, or simultaneous parent tracks form a cycle), at `tracks[i].target` and `tracks[i].clips[j].parent`. `NewTimelinePlayer` also refuses a singular or shearing parent whose world matrix cannot be decomposed in the child's authored parent space.
### Spring tracks (3D)

A `kind: spring` track gives a parent chain of scene objects (a tail, antenna, ponytail, hanging sign or cable made of primitives, CSG parts or models parented joint to joint) secondary motion: the chain lags behind its parent when the parent moves, swings on after it stops and settles, without keying a single joint. It runs `anim3d.SpringBones` on the chain, so stiffness, drag, gravity, wind and colliders mean what they do there. The physical parameters live on the track and the clips give the windows in which the simulation runs:

```yaml
- id: tail
  kind: spring
  root: tail0          # first joint; its local rotation is simulated
  tip: tail3           # a descendant of root; gives the last segment's end, its own rotation is left alone
  spring:
    stiffness: 1.5     # >= 0, pull back toward the pose the other tracks give
    drag: 0.4          # [0, 1]
    gravity: [0, -1, 0]
    radius: 0.05       # joint hit radius against colliders, >= 0
    wind: [0.3, 0, 0]  # optional
    colliders:         # optional spheres on other scene objects
      - {object: body, radius: 0.55, offset: [0, 0, 0]}
  clips:
    - id: sway
      start: 0s
      duration: 4s
      easeIn: 200ms    # optional blend over the unsimulated pose, as on ik clips
      easeOut: 200ms
```

- The simulated pose at time `t` depends only on `t`: at the start of the active clip the simulation is reset to rest in the chain's pose, then it advances in fixed 1/60 s steps up to `t`, each step reading the world matrix of `root`'s parent, the chain's local transforms and the collider objects' world matrices as actor, animation, parent, copy, aim, ik and splineik tracks leave them at that step's time (without raising any callback). The rotations at `t` are the state after the last whole step applied to the chain's pose at `t`. Stepping forward with `Update` only runs the new steps; a `Seek` to an earlier time or into another clip simulates again from the clip's start, so `Seek(t)` gives the same pose as stepping to `t` at any frame rate, and seeking to the end of a long clip costs one step per 1/60 s of it.
- Spring tracks are evaluated in file order after ik and splineik tracks and before camera tracks, so cameras see the simulated chain. Each one reads the pose the other kinds of track give and not the output of other spring tracks, so a chain under another spring chain does not follow it.
- The track writes only the local rotations of `root` to the joint before `tip` (on their `scene3d.Node` and on their scene object); positions, scale and `tip`'s rotation are left alone, so bone lengths never change. For the whole cutscene, those rotations are reset to their values at `NewTimelinePlayer` at the start of every frame, as for ik joints. `easeIn`, `easeOut` and `easing` blend the simulated rotations over the unsimulated ones; outside clips nothing is written and the joints keep the pose the other tracks give.
- A collider is a sphere centered at `offset` in its object's local space, with `radius` scaled by the object's world scale; it follows the object as other tracks move it. Joint centers stay outside each collider.
- `spring` tracks are 3D only. `Parse` refuses a track without `root`, `tip` or `spring`, with `root` equal to `tip` or a track-level `target`, a negative `stiffness` or `radius`, a `drag` outside [0, 1], a non-finite vector, a collider without `object`, and clips with `hold` or fields of other kinds. `NewTimelinePlayer` and `game check` refuse objects the scene does not have, a `tip` that is not below `root`, a joint from `root` to the one before `tip` with non-uniform scale, and a collider object that is part of the chain.

### Rigid-body simulation tracks (3D)

A `kind: simulation` track replays a deterministic `physics3d.World` from an initial snapshot to the timeline time, so tumbling crates, falling debris and other rigid-body motion stay a pure function of time under both `Update` and arbitrary out-of-order `Seek`.

```yaml
- id: sim
  name: Simulation
  kind: simulation
  clips:
    - id: fall
      start: 500ms
      duration: 2.5s
      hold: true   # default true; set hold: false to restore the initial pose after the clip
```

- **Target binding (`Scene3DTarget.Physics` and `PhysicsBodies`)**: pass the `*physics3d.World` in `Scene3DTarget.Physics` and map scene object IDs to `*physics3d.Body` in `Scene3DTarget.PhysicsBodies` (for example from `scenemodel.BuildPhysics`). When `Physics` is nil, `NewTimelinePlayer` fails with an error naming the simulation track (`tracks[i].kind`). `NewTimelinePlayer` calls `World.Save()` once to record the initial snapshot.
- **60 Hz fixed step and 60 s cap**: each clip runs in clip-local time (`t = 0` at `start` is the initial snapshot). At clip-local time `s`, the target step count is `floor(s / (1/60 s))` whole steps of `1/60 s` (no partial remainder step), capped at 3600 steps (60 s). `Parse` refuses clip durations above `60s`, overlapping clips on the same track, a track-level `target`, and any clip field other than `start`, `duration`, `hold`, `id` and `label`.
- **Snapshot cache**: while advancing forward, the player caches `World.Save()` snapshots every 30 steps (0.5 s, bounded memory per clip). Forward playback steps from the current step; backward seeks and out-of-order jumps restore the nearest cached snapshot at or before the target step and replay from there, keeping random `Seek` O(30) steps per frame and bit-identical (`World.Checksum()`) to stepped playback.
- **Pose write-back, `hold`, `Reset` and `Skip`**: after each evaluation, every bound body's `Pos` and `Rot` are written to its `scene3d.Node` (resolved via `Scene3DTarget.Node` or `Built.Objects`) and scene object doc while leaving scale untouched. Before a clip starts, the initial snapshot pose is applied. After a clip ends, `hold: true` (the default) keeps the final simulated pose; `hold: false` returns to the initial snapshot pose. `Reset` restores the initial snapshot and `Skip` evaluates the final pose at `length`.
- **Evaluation order and kinematic bodies**: simulation tracks run **first** on every frame, before `actor`, `animation`, `activation`, `driver`, `parent`, `copy`, `aim`, `ik`, `splineik`, `spring` and `camera` tracks. An actor, animation, constraint or IK clip driving the same object in the same frame overwrites the physics pose after simulation runs. Bound bodies with `Kinematic: true` read their world `Pos` and `Rot` from those tracks (actors, animations, drivers, parent, copy, aim, IK and spline IK) at each fixed simulation step before `World.Step` runs, and their `Vel` and `AngVel` are set to the motion since the previous step, so animated kinematic movers deterministically push dynamic bodies and pass on their speed, as `scenemodel.Physics` does. At a clip's first step the previous pose is the one the tracks give at the clip start, not the body's initial pose.
- **Multiple simulation tracks**: tracks share one physics world. When more than one track is active or holding, the player keeps the state with the greatest clip-local fixed-step count, using document order (later track wins) as the deterministic tie-break, so a later short or held track cannot mask an earlier longer simulation.
- **`simulation` tracks are 3D only**: `Parse` rejects mixing them with 2D actions, `NewTimelinePlayer` and `game check` reject 2D or pre-v4 scenes, and `game check` warns when the referenced scene has no `body3d` objects.

### Ragdoll tracks (3D)

A `kind: ragdoll` track simulates a 3D scene-object bone hierarchy rooted at `target` (an object carrying the built-in `ragdoll3d` component) with `physics3d.BuildRagdoll`, writing simulated bone poses back to each bone's `scene3d.Node` and `ObjectDoc` local transform so `scenemodel.Renderer` draws the collapse directly.

```yaml
- id: collapse
  kind: ragdoll
  target: hips                # scene object ID carrying ragdoll3d
  clips:
    - start: 1s
      duration: 3s
      easeIn: 150ms           # optional blend in from animated pose
      easeOut: 0s             # optional blend back to other tracks' pose
      velocity: [0, 0, -1.5]  # optional initial linear velocity (m/s) added to every bone
      hold: true              # keep final simulated pose after the clip ends
```

- At clip start, the player samples the bones' world pose as earlier tracks left it at that timestamp, builds a fresh `physics3d.World` containing the scene's static 3D collision (`collider3d` objects whose `body3d` is `static` or absent, plus `Built.CSGColliders`, each at its live pose, so a floor an earlier track moved is where the track left it), spawns the ragdoll with `physics3d.BuildRagdoll`, syncs the starting pose with `SyncFromPose`, switches to `RagdollBlended`, and adds `velocity` (when set) to every bone body. Gravity and solver iterations come from `Scene3DTarget.PhysicsSettings` when supplied (for example from `project.File.PhysicsSettings()`), otherwise from `physics3d.NewWorld` defaults. When the ragdoll cannot be built at a clip's start, for example because a static collider's physics material or mesh fails to resolve, the bones keep the pose earlier tracks give for as long as that clip is active, the player does not retry the build on every frame, and the error is reported once per track, until `Reset`, through `TimelineTarget.OnRagdollError`.
- Simulation advances in deterministic fixed 1/60 s steps from clip start, capped at 60 s per clip. `Seek` resumes forward from the cached step and resets and replays when seeking backwards, so `Seek` to any timestamp produces bit-identical bone transforms regardless of seek order and matches stepping forward with `Update`.
- `easeIn` blends smoothly from the animated pose with no pop at clip start; `easeOut` blends back toward the pose earlier tracks give; `hold: true` (when `easeOut` is 0) keeps the final simulated pose after the clip ends; without `hold`, the bones return to the other tracks' pose; `Reset` restores the scene-file transforms.
- Ragdoll tracks evaluate after `simulation`, `actor`, `animation`, `activation`, `driver` and `parent` tracks and before `copy`, `aim`, `ik`, `splineik`, `spring` and camera tracks, so a camera `target` clip on a ragdoll bone (such as `head`) and an `ik` track on a ragdoll bone see the simulated pose in the same frame.
- `ragdoll` tracks are 3D only. `Parse` refuses a missing `target`, a second `ragdoll` track on the same `target`, overlapping clips, `velocity` on any other track kind, non-finite `velocity` components, and mixing with 2D actions. `NewTimelinePlayer` and `game check` refuse a missing or non-`ragdoll3d` `target`, non-uniform scale on any included bone, and a `ragdollBone3d` outside a `ragdoll3d` hierarchy, carrying exact field paths and locations.

### Per-object transform limits

Scene objects (and `overrides` entries) may declare a `limits` map (`x`, `y`, `posZ`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, `scaleZ`) with optional `{min, max}` bounds in parent local space (radians for rotations; see [Scene](scene.md#per-object-transform-limits)).

- **Evaluation order**: `TimelinePlayer` enforces object `limits` on every `Update` and `Seek` as the last pose step, before cameras evaluate. In 3D that runs after `simulation`, actors (`move3d`), animations, activations, `driver`, `parent`, `ragdoll`, `copy`, `aim`, `ik`, `splineik`, and `spring` tracks, and before 3D camera tracks. In 2D it runs after actors, animations, activations, and `driver` tracks, and before 2D camera tracks.
- **Document, node and camera parity**: clamping updates both the `ObjectDoc` fields and the live `scene3d.Node.Local` (or 2D `BuiltObject` via `Sync`), so `Seek(t)` and stepped `Update` to `t` produce identical clamped values, and any camera track targeting a limited object frames the clamped position.
- **3D rotation clamping**: rotation limits apply to the document's Euler angles (`rotX`, `rotY`, `rotZ`, in radians) after quaternion writes (`simulation`, `move3d`, `parent`, `ragdoll`, `copy`, `aim`, `ik`, `splineik`, `spring`) decompose back into Euler angles, and `scene3d.Node.Local.Rot` is then rebuilt from the clamped angles.
- **Interaction with `ik` tracks**: object `limits` run after `ik` tracks solve and nothing re-solves afterwards, so clamping an `ik` joint (`upper` or `lower`) can leave `end` off its goal — matching Blender's constraint stack order. For joint hinge or swing-cone constraints evaluated inside the `ik` solve itself, use the `ik` track's `limits` list above.
- **Difference from the 2D `bound` behavior**: the 2D `bound` component constrains an object's 2D position to the scene or camera view rectangle during gameplay `BuiltScene.Step` updates, whereas `limits` enforces per-object local ranges on position, rotation, and scale in both 2D and 3D scenes at build time and after cutscene posing.

### Stretch tracks (3D)

A `kind: stretch` track points a 3D scene object's local axis at a moving target object or world point and scales it to span the distance, preserving volume on the perpendicular axes: a piston rod or hydraulic arm between two moving parts, a tether or laser beam, a compressing spring, or a squash-and-stretch limb. The object's origin is the fixed end; place the visible geometry offset along `axis` (for example, a unit box child at `y: 0.5` under a pivot) so the object stretches cleanly from its origin to the target.

```yaml
- id: piston
  kind: stretch
  object: rod_pivot           # scene object ID (its origin is the fixed end)
  axis: y                     # optional local axis: x, y (default), z, -x, -y or -z
  volume: xz                  # optional: xz (default), x, z or none
  # restLength: 1.0           # optional positive rest length; default: initial distance to first clip's goal
  clips:
    - id: follow
      start: 0s
      duration: 2s
      target: crank_pin       # a scene object ID, or
      # targetPos: [x, y, z]  # a world point
      bulge: 1                # optional volume variation exponent, default 1
      easeIn: 200ms           # optional blend, as on ik clips
      easeOut: 200ms
```

- Each frame, in the space of `object`'s parent (so a parent with non-identity rotation and non-uniform scale still lands the drawn far end on the goal), the solve turns `object` by the shortest swing that maps its local `axis` onto the direction to the goal (keeping twist about `axis`) and scales `axis` to `rest * (d / restLength)`, where `d` is the current distance in parent space and `rest` is `object`'s scale along `axis` at `NewTimelinePlayer`.
- With `ratio = d / restLength`, `volume: xz` (default) multiplies both axes perpendicular to `axis` by `(1 / ratio)^(bulge / 2)`; `volume: x` multiplies the first perpendicular axis (X for `y`/`-y`/`z`/`-z`, Y for `x`/`-x`) by `(1 / ratio)^bulge`; `volume: z` multiplies the second perpendicular axis (Z for `y`/`-y`/`x`/`-x`, Y for `z`/`-z`) by `(1 / ratio)^bulge`; `volume: none` leaves perpendicular axes untouched. A zero distance or zero `restLength` leaves `object` as earlier tracks left it.
- When `restLength` is omitted, `NewTimelinePlayer` captures the initial distance in parent space from `object`'s origin to the first clip's goal, so `Seek(t)` in any order produces the same pose as stepping forward. An explicit `restLength` must be finite and positive.
- The solve writes only `object`'s local rotation and scale (on both its `scene3d.Node` and its scene object), blended over what earlier tracks left by `easeIn`, `easeOut` and `easing` (rotation slerped, scale lerped); `hold` is not accepted. At the start of every frame, `object`'s local rotation and scale are reset to their values at `NewTimelinePlayer` before earlier tracks run; outside clips `object` keeps what earlier tracks give, and `Reset` restores its scene-file rotation and scale.
- `stretch` tracks run in file order after actor, animation, activation, `driver`, `parent`, `copy` and `aim` tracks and before `ik`, `splineik`, `spring` and camera tracks, so a camera targeting a child of the stretched object, a `spring` chain or an `ik` chain whose goal is that child sees the stretched pose in the same frame.
- `stretch` tracks are 3D only. `Parse` refuses a missing or blank `object`, a track-level `target`, an unknown `axis` or `volume`, a non-finite or non-positive `restLength`, `object`/`axis`/`volume`/`restLength` on other track kinds, a clip without exactly one of `target` or `targetPos`, a non-finite `targetPos` or `bulge`, `bulge` on other track kinds, `hold` or foreign clip fields, mixing with 2D actions, and an `object` that is also a posed joint (`upper`, `lower` or a non-tip `chain` entry) of an `ik` track in the same cutscene. `NewTimelinePlayer` and `game check` refuse a 2D or pre-v4 scene, an `object` or clip `target` the scene does not have, and a clip `target` that is `object` or one of its descendants.

### Signal markers, activation, animation, control and custom tracks

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 6s
skippable: true
tracks:
  - id: signals
    kind: signal
    markers:
      - at: 1.5s
        name: gate_open
        args:
          gate: north
          loud: true
        onSkip: fire
  - id: door_vis
    kind: activation
    target: door
    clips:
      - start: 1.5s
        duration: 4.5s
  - id: knight_wave
    kind: animation
    target: knight
    clips:
      - start: 2s
        duration: 2.5s
        animation: anims/knight_wave.anim.yaml
        easeIn: 250ms
        easeOut: 250ms
        hold: false
  - id: fx
    kind: control
    target: door
    clips:
      - start: 1.5s
        duration: 2s
        particles: particles/sparks.particles.yaml
      - start: 3.5s
        duration: 2.5s
        cutscene: cutscenes/door_reveal.cutscene.yaml
```

- **Signals (`kind: signal`)**: `TimelineTarget.OnSignal(name, args)` fires once in global timeline order when `Update` crosses each marker. `Seek` never fires signals. When the player skips (`TimelinePlayer.Skip` or `Player.Skip`), any unfired markers marked `onSkip: fire` (including inside nested cutscenes) fire in timeline order so world-state changes still apply; `Stop` does not fire them.
- **Activation (`kind: activation`)**: the target object is visible only while playback lies inside a clip on the track, restoring its initial alpha on `Reset`. In a 3D scene the track also sets the target's `scene3d.Node.Visible`, and `Reset` restores the node's initial visibility. Set `TimelineTarget.OnActivation(target, active)` or query `tl.ObjectActive(target)` to mirror visibility on non-sprite nodes.
- **Animation (`kind: animation`)**: plays an authored `resource.Animation` (loaded through `TimelineTarget.LoadAnimation` or `TimelineTarget.FS`). The resource time is `clipOffset + local * speed`, with `speed` defaulting to 1 and `clipOffset` to 0. The mapped time wraps when `loop: true` or the resource has `loop: true`, and otherwise clamps to the resource length. `easeIn` / `easeOut` blend weights use clip-local time. `blend: replace` is the default. `blend: add` applies numeric values as offsets over the pose below, while scale uses `current * (1 + weight * (value - 1))`. The numeric light channels `light.intensity`, `light.range`, `light.innerCone` and `light.outerCone` and `morph.<target>` weights are additive too, with lights still kept valid for their kind after every clip has applied. Frame, color (including `light.color`), flip and boolean tracks are refused on additive clips, with an error on the clip's `blend`. Numeric `keys`, discrete `frames` (`sprite.frame`) and RGBA `colors` are sampled; colors (`tint`, `FieldColor` components, `light.color`, `material.baseColor` and `material.emissive`) blend in linear light. Object properties, including `tint`, morph weights and 3D part materials, are restored after the clip unless `hold: true`. In a 3D scene a `tint` track writes `ObjectDoc.Tint`, which `scenemodel.Renderer` multiplies into the base color of the parts the object draws on the next `PrepareScene` (see [scenemodel](scenemodel.md)). In a 3D scene (`TimelineTarget.Scene3D`) the transform properties also drive the target's `scene3d.Node`, resolved through `Scene3DTarget.Node` or `Built.Node` (covering both `Built.Objects` and `<objectID>/<nodeName>` / `<objectID>/#<nodeIndex>` glTF model node paths): `x`, `y` and `posZ` set its local position, `scaleX`, `scaleY` and `scaleZ` its local scale, and `rotX`, `rotY` and `rotZ` (radians) rebuild its local rotation as `Rz * Ry * Rx` from the object's rotation fields, so an axis no clip animates keeps the scene's value. On an object with a 3D camera, `camera.fov` (degrees, perspective only), `camera.orthoHeight` (orthographic only), `camera.near` and `camera.far` key the lens in both `ObjectDoc.Camera` and the built `scenemodel.Camera.Doc`, so `SceneCamera`, `useCamera` and, when the timeline starts from the scene's current camera rather than `GameplayCamera`, `Camera3D` show it. Sampled values are clamped to a valid projection (`far` stays above `near`), restored after the clip unless `hold: true`, and applied before camera tracks, whose clip-level `fov` overrides them for that clip's pose. On an additive clip (`blend: add`) the keys are offsets added to the lens, so they only need to be finite, and the sum is clamped the same way. `NewTimelinePlayer` refuses any other `camera.*` property on such an object, a property its projection lacks, and keys out of range; an object without a 3D camera keeps the generic behavior for a `camera` component map. On an object with a `light`, `light.intensity`, `light.range`, `light.innerCone` and `light.outerCone` (degrees) and the color track `light.color` drive both the object's `sceneformat.LightDoc` and, in a 3D scene, the built `scenemodel.Light.Doc` the renderer reads; values are kept valid for the light's kind, colors blend in linear light, and the scene's light is restored like the transform (see the animation section of [formats](formats.md)). On an object with a morphed `model`, `morph.<targetName>` (with `morph.<index>` as a decimal index fallback) drives `scenemodel.Drawable.SetMorphWeights` across every matching drawable under the object during `Seek` and `Update`, restoring the authored weights when the clip ends or on `Reset`; the `morph.` prefix is reserved (it never falls through to component fields), and `NewTimelinePlayer` returns a `TimelineFieldError` if a target name matches no morph target or collides with a component named `morph`. A node with no object in the scene document takes its starting values from its local transform. On a 3D object with built geometry (`scenemodel.Built.Drawables`), `material.baseColor` (`colors`), `material.opacity` (`0` to `1`), `material.metallic` (`0` to `1`), `material.roughness` (`0` to `1`), `material.emissive` (`colors`), `material.emissiveStrength` (`>= 0`), `material.uvOffsetX`, `material.uvOffsetY`, `material.uvScaleX`, `material.uvScaleY` (the `UVTransform` offset and scale), `material.uvRotation` (radians) and `alpha` (`0` to `1`) drive every `scenemodel.Part.Material` belonging to that object (including lightmapped parts) and the own material of each coarser LOD level (`PartLOD.Material`), without affecting other objects that share the same material file; opacity, `alpha` and `material.baseColor`'s alpha multiply `BaseColor.W`, switching an opaque part to `render3d.AlphaBlend` while effective alpha is below `1` and restoring its built `AlphaMode` and surface values when restored. On an additive clip the numeric material keys are offsets that only need to be finite, and the sums are clamped to the same ranges. `NewTimelinePlayer` refuses a `material.*` track in a 2D scene and on a 3D object without built parts, such as a camera or a light, with an error on the clip's `animation`. Component properties change only the `sceneformat.ObjectDoc`.
  - `gltfClip:` (mutually exclusive with `animation:`) plays a named animation clip stored inside the target's scene-file glTF model instead of a resource. The track target must be a `model:` object in `Scene3DTarget.Built` (`Built.Models[target]`). `clipOffset`, `speed` and `loop` work as for a resource: at every `Update` and `Seek` the player samples the glTF clip purely from `clipOffset + (at - start) * speed`, wrapping inside the glTF clip duration when `loop: true` and clamping otherwise. It blends from each touched glTF node's rest transform by the ease weight (and between overlapping tracks by their weights), and restores the rest transform when no clip is active unless `hold: true` keeps the final pose. `blend: add` is refused on a `gltfClip:` clip. A missing `Scene3DTarget.Built`, a non-model target or an unknown clip name fails at `NewTimelinePlayer` with field path `tracks[i].clips[j].gltfClip`, and the unknown-name error lists the model's available clip names. Embedded weights animate the corresponding drawables. Overlapping tracks share their influence by normalized weight. Below full influence the remaining contribution comes from resource morph tracks or the initial drawable weights. Reset restores the initial weights.
  - `gltfSource:` plays `gltfClip` from another glTF or GLB file, such as an animation-only clip pack authored on a different skeleton, retargeted with `anim3d.Retarget` onto the joints of all the target model's skins, so a body and garments bound to the same joints move together; the source is sampled through a `Player`, so STEP keys hold until the next key and CUBICSPLINE curves are followed at 60 samples a second. It requires `sourceBoneMap:` and `boneMap:`, the humanoid bone maps of the source file's skeleton and of the target model, all paths relative to `TimelineTarget.FS`. `NewTimelinePlayer` loads and retargets the clip once and fails on the field at fault (`gltfSource`, `gltfClip`, `sourceBoneMap`, `boneMap`); `game check` reports the same problems with their lines, and `refs` moves the files with their references.
- **Control (`kind: control`)**: plays a nested timeline cutscene (`cutscene:`), a deterministic 2D particle definition (`particles:`) or, in a 3D timeline, a version 1 3D particle emitter definition (`particles3d:`), time-synced with full `Seek` support. Nested cutscenes enforce static and runtime cycle detection plus `cutscene.MaxNestingDepth`. Seeking before a nested clip restores its initial pose, and seeking after the clip evaluates its final pose before stopping it, so scrubbing matches stepped playback. For 2D clips, call `tl.DrawParticles(d)` or inspect `tl.ActiveParticleEmitters()`. A 2D particle clip inherits its target's atlas before resolving `frameNames` and `flipbook.frameNames`, invokes `TimelineTarget.OnControlParticles` on activation before stepping (re-resolving frames if the hook binds a different atlas), places its emitter using the target's world transform (both position and rotation, via `BuiltObject.World` or the composed `ObjectDoc` parent chain), and advances whole fixed 60 Hz ticks incrementally without replaying on non-60 Hz updates (replaying from zero only on activation or backward `Seek`). For `particles3d:` clips (loaded via `TimelineTarget.LoadParticles3D` or `TimelineTarget.FS`, with `TimelineTarget.OnControlParticles3D` for enter/exit callbacks), the player always runs a CPU `particles.Emitter3D` regardless of the definition's `simulation` field (a `gpu` definition with `fallbackMaxParticles`, when set, in place of `maxParticles`) and steps whole fixed 60 Hz ticks incrementally so `Seek` replays bit-for-bit deterministically (seed `0` becomes `1`). Optional `target` and `offset: [x, y, z]` compose with the target node's `WorldTransform()` in the target's local space (or place the emitter at `offset` in world space when no target is set); `offsetX` and `offsetY` are refused on `particles3d` clips, and `offset` is refused on `cutscene` and 2D `particles` clips. Pass `tl.ActiveParticleEmitters3D()` (which includes active nested cutscenes) to `scenemodel.Renderer.SetParticles3D(...)` before `PrepareScene` / `RecordScene` (or `Draw` / `CaptureFrame`) to render them depth-tested without depth writes after transparent geometry (depth-sorted back-to-front together with built-in scene emitters) and count them in `RenderStats`.
- **Game-registered track kinds (`cutscene.RegisterTrackKind`)**: register a namespaced kind such as `"mygame.lights"` with a `TrackKindSpec` whose `New(ctx)` factory validates `ctx.Clip.Custom` at `Parse`/`Validate` time and returns a `TrackEvaluator` (`Evaluate(t, weight)`, plus optional `TrackResetter`). Files naming an unregistered namespaced kind fail with an error identifying the kind and its namespace.

```go
err := cutscene.RegisterTrackKind(cutscene.TrackKindSpec{
	Kind:  "mygame.lights",
	Label: "Lights",
	New: func(ctx cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) {
		intensity, _ := ctx.Clip.Custom["intensity"].(float64)
		return cutscene.TrackEvaluatorFunc(func(t time.Duration, weight float64) {
			setStageLight(intensity * weight)
		}), nil
	},
})
```

## Playing a timeline cutscene

`NewTimelinePlayer(c, target)` runs a timeline cutscene deterministically on `gameloop.Loop`'s fixed steps against a 2D `*sceneformat.BuiltScene` / `*sceneformat.SceneDoc` or a 3D `*cutscene.Scene3DTarget` (`scenemodel.Built`, `scenemodel.Renderer`, custom `scene3d.Node` lookup, `anim3d.StateMachine` / `anim3d.Graph`, and `GameplayCamera` for `blendOut`), resolving dialogue line IDs through an `*l10n.Catalog` and triggering sound/music cues:

Every refusal from `NewTimelinePlayer` carries the path of the field at fault, such as `tracks[i].target`, `tracks[i].clips[j].cutscene` for a nested cutscene, `tracks[i].kind`, `tracks[i].upper` for an ik chain or `tracks[i].clips[j].custom.<field>` for a custom track's factory. Use `errors.As` with `*cutscene.TimelineFieldError` or `*loaderr.Error` to recover the path without parsing the message; `errors.Is` still sees the underlying cause, such as `fs.ErrNotExist` for a missing nested file.

```go
tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
	Scene:   builtScene,
	Catalog: catalog,
	Locale:  "en",
	Mixer:   mixer,
	OnActorState: func(actorID, state string) { setAnim(actorID, state) },
	OnSound:      func(clip cutscene.Clip, group string, vol float32) { playSFX(clip.Source, group, vol) },
	OnDone:       func(r cutscene.Result) { resumeGameplay() },
})
if err != nil {
	return err
}
tl.Play()

// Inside gameloop.Loop.Update:
tl.Update(dt)
```

For 3D scenes, pass `TimelineTarget.Scene3D` and read the evaluated 3D camera with `tl.Camera3D()` (or `player.Camera3D()` when playing through `Player`):

```go
tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
	Scene3D: &cutscene.Scene3DTarget{
		Built:          built3D,
		Renderer:       renderer3D,
		Aspect:         aspect,
		StateMachine:   func(id string) *anim3d.StateMachine { return machines[id] },
		GameplayCamera: func() scene3d.Camera { return gameplayCam },
	},
})
if err != nil {
	return err
}
tl.Play()
if cam, ok := tl.Camera3D(); ok {
	_, _ = renderer3D.Prepare(&cam, lights)
}
```

`tl.Seek(at)` scrubs directly to any timestamp in `[0, Length]` and evaluates actor, camera (including `blendOut`) and dialogue states purely without firing sound, music or completion callbacks, matching stepped `Update` results identically. `tl.Skip()` snaps actors and camera deterministically to their final `Length` state (completing `blendOut`) while reporting the skip position in `Result.Position`. `tl.Reset()` rewinds to time 0 and restores initial actor transforms, animation states and camera poses.

A `move3d` clip writes a 3D actor's position, rotation and scale. A path clip defaults to `orient: yaw`, which turns the actor's current rotation around +Y so authored pitch and roll survive. `orient: level` aligns local -Z to the full 3D path tangent with world up and `orient: tangent` follows the path's rotation-minimizing frame and authored point tilt. These orientation modes replace yaw and rotation fields on the clip. `toRot` keys the full rotation instead: it is slerped from `fromRot` (or the actor's current rotation) and the actor keeps it through later clips that key no rotation. `toScale` is interpolated per axis from `fromScale` (or the current scale). Each clip starts from the pose the previous clip on the track ends at, so seeking gives the same transform as stepping. When the scene doc is the target, `rotY` takes the yaw while `rotX` and `rotZ` keep their authored values, and a keyed rotation or scale writes `rotX`/`rotY`/`rotZ` or `scaleX`/`scaleY`/`scaleZ` so `sceneformat.ObjectLocalTransform3D` reproduces it.

A 3D `state` clip, and the `state` of a `move3d` clip, switches the actor's `anim3d.StateMachine`, or its `anim3d.Graph` layer that has the state, when `StateMachine` or `Graph` resolves the actor. `NewTimelinePlayer` refuses a state its machine or graph does not define, and a state for an actor neither resolves unless `OnActorState` plays it, so the clip cannot silently do nothing. Scene-file models get no state machine from `scenemodel`; play their glTF clips with an `animation` track instead.

To wire the same skip keys, press-to-skip, back handling, `CanSkip()`, reactive `Dialogue()` and between-scene transitions (`TimelineScene`) as video cutscenes, play through `Player`:

```go
_, err := player.PlayTimeline(c, cutscene.TimelineTarget{Scene: builtScene, Catalog: catalog}, func(r cutscene.Result) {
	resumeGameplay()
})
// Inside gameloop.Loop.Update:
player.Step(dt)
```

Unlike video cutscenes, `PlayTimeline` leaves `Options.Loop` and `Options.Mixer` running so the scene continues drawing and playing cutscene audio while `Player.View()` captures skip input.

## Validation with `game check` and `tooling/refs`

`game check` (package `tooling/assetcheck`) validates every `*.cutscene.yaml` / `*.cutscene.yml` file in a project:

- Parses and validates the cutscene schema.
- Verifies that `scene` (when set) and every project-relative video, audio, animation, nested cutscene or particle file exists and parses cleanly.
- Verifies that every actor, camera, activation, animation, control and custom track `target` (and `path` on `dolly` / `move3d`) names an object in the referenced scene (including inherited and instanced scenes), that `useCamera` targets a 3D camera object or a model camera by its exact ID (a node path such as `body/#0` that reaches a camera whose ID is `body/ShotCam` is reported with the ID to use), and that `dolly` / `move3d` `path` names a `Path3D` object.
- Refuses 2D-only actions (`hold`, `pan`, `follow`, `walk`, `drop`, `patrol`) in a 3D scene and 3D-only actions (`shot`, `move`, `orbit`, `dolly`, `useCamera`, `shake`, `move3d`) in a 2D or pre-v4 scene, naming the clip.
- Verifies that an `ik` track runs against a v4+ 3D scene, that its `upper`, `lower`, `end` and clip `target` objects exist, that each joint is the direct child of the one before, and that no clip `target` is part of the chain or below it.
- Verifies that a `splineik` track runs against a v4+ 3D scene, that its `chain` objects exist, that each is the direct child of the one before, that every joint but the tip scales every axis alike, and that each clip `path` names a `Path3D` object.
- Verifies that a `copy` track runs against a v4+ 3D scene, that its track `target` and each clip `target` exist, and that no clip `target` is the constrained object or one of its descendants.
- Verifies that a `parent` track runs against a v4+ 3D scene, that its `target` and each clip's `parent` exist, and that no clip creates a parenting cycle (either against the scene hierarchy or across simultaneous `parent` tracks).
- Verifies that a `spring` track runs against a v4+ 3D scene, that its `root`, `tip` and every collider `object` exist, that `tip` lies below `root`, that every joint from `root` to the one before `tip` scales every axis alike, and that no collider object is part of the chain.
- Verifies that a `simulation` track runs against a v4+ 3D scene and warns when the scene has no `body3d` objects.
- Verifies that a `ragdoll` track runs against a v4+ 3D scene and that its `target` exists and carries a `ragdoll3d` component (while scene checks also validate `ragdoll3d` / `ragdollBone3d` fields, physics layer names, uniform bone scale, and `ragdollBone3d` hierarchy membership with file, line and column).
- Detects recursive nested cutscene cycles and nesting beyond `cutscene.MaxNestingDepth`.
- Verifies that every dialogue clip `line` ID exists in the project's YAML localization string tables (`l10n.ParseYAML`), reporting missing IDs with file and line.

`tooling/refs` (`game mv` and `game index`) tracks `scene`, project-relative video `source`, timeline audio `source`, animation `animation`, nested `cutscene`, and `particles` paths in `*.cutscene.yaml` files so moving an asset rewrites cutscene references in place. It also lists every scene object ID a cutscene names (track and clip `target`, clip `path`, an `ik` track's `upper`, `lower`, `end` and each `limits` entry's `joint`, a `splineik` track's `chain`, a `spring` track's `root`, `tip` and each collider's `object`, and a `parent` clip's `parent`) with its file, line and column in `Project.CutsceneObjects`.

## Playing a video cutscene

Make one `Player` for the game and mount its `View` over the game's view, as the last child of the view that holds the canvas:

```go
loop := &gameloop.Loop{Update: update, Draw: draw}
loop.Run(cx)
mixer := sound.NewMixer(cx, "sound")
player := cutscene.NewPlayer(cx, cutscene.Options{Loop: loop, Mixer: mixer})

return core.View{Class: "flex-1", Children: []core.Node{
	core.Canvas{Class: "flex-1" /* ... */},
	player.View(),
}}
```

`View` shows nothing while no cutscene plays. `player.Play(c, done)` plays one, from a game's `Update` or anywhere else on the engine's goroutine:

```go
if bossDoorOpened {
	player.Play(bossIntro, func(r cutscene.Result) {
		startBossFight()
	})
}
```

While it plays:

- `Options.Loop` is paused (`Loop.SetPaused`), so `Update` stops and `Draw` goes on under the video. When the cutscene ends the loop is set back as it was, so one the game had paused stays paused.
- `Options.Mixer` is suspended (`Mixer.Suspend`, see [sound](sound.md)): effects stop and music pauses, then plays on from there.
- The display is kept awake, and the video pauses while the app is in the background and plays on as it returns.

`done` receives a `Result`: its `Reason` (`Finished`, `Skipped`, `Stopped` or `Failed`), the `Position` the video reached as the platform last reported it, and for `Failed` the platform's `*core.MediaError` in `Err`. The loop and the mixer are back by the time `done` runs, so it can switch scenes or play the next cutscene. `Play` returns an error, and plays nothing, for a cutscene with no source, an unknown fit or a negative `skipAfter`; playing a cutscene while another plays stops the first, whose `done` is told `Stopped`. If that `done` plays a cutscene of its own, that one plays instead, and `Play` returns `cutscene.ErrReplaced`, playing nothing and never calling its own `done`. `Stop` ends the one playing, skippable or not. Disposing the player's scope stops a cutscene without calling `done`, and still sets the loop and the mixer back.

## Between scenes

`player.Scene(c, done)` makes a cutscene a [scene](scene.md) of its own: it plays as the scene enters, and `done` switches on from it.

```go
intro, err := player.Scene(c, func(cutscene.Result) {
	scenes.Switch(level1, scene.Crossfade(500*time.Millisecond))
})
if err != nil {
	return err
}
scenes.Switch(intro, nil)
```

Leaving the scene some other way before the cutscene ends stops it without calling `done`. That holds when switching from one cutscene scene to another of the same player with a transition too, although the new scene enters before the old one exits.

## Skipping

A `skippable` cutscene is skipped, once it has played to `skipAfter`, by:

- a press on the video;
- a skip key, `Enter` or `Space` unless `Options.SkipKeys` names others (an empty slice for none);
- back: `Escape`, the back button or gesture, or the browser's back;
- `player.Skip()`, for a game that reads its own input.

Back is taken while any cutscene plays, so it does not navigate the game away under the video; on one that cannot be skipped it does nothing. `player.CanSkip()` reports whether a skip works now and, read in a view, updates it as that changes, so a game can show its own skip prompt over the video:

```go
core.Show{When: player.CanSkip, Then: func(*core.Scope) core.Node {
	return core.Text{Class: "absolute bottom-6 right-6 text-white", Content: "Skip ›"}
}}
```

When the platform pauses the video itself, for a call or headphones unplugged, a press or a skip key plays it on rather than skipping it. It stays paused until then, also when the window loses or regains focus; only returning from the background plays it on by itself.

## Audio routing

The platform's player decodes the video and plays its sound, which does not go through the game's mixer:

- The mixer's master volume times the cutscene's `group` volume sets how loud the video plays, and follows a settings menu as it changes; a volume of 0 mutes it.
- The mixer's bus effects (`EffectChain`) and anything else that processes samples do not apply to it.
- Nothing the game draws can go between the video's picture and the screen; only NSGo views over `player.View()` show on top of it.

Drawing decoded frames into the game, with the sound in the mixer, needs a frame-decoding API NSGo does not have yet.

## Testing with nsgotest

`nsgotest` reports what a platform's player would: `app.Play` loads the video, `app.Progress` plays it to a position (and to its end at its duration), `app.PauseVideo` and `app.PlayVideo` pause and play it as the platform does, and `app.Report` sends an `EventError`. The video's test ID is `cutscene`, or `Options.TestID`.

```go
app.Play("id:cutscene", core.VideoInfo{Duration: 3 * time.Second})
app.Progress("id:cutscene", 3*time.Second, 3*time.Second) // done gets Finished
```

## Exporting a 3D timeline cutscene to GLB

`cutscene.SampleGLTFAnimation(player, built, fps)` samples a 3D `TimelinePlayer` at a fixed frame rate (`fps` in `1..240`) and returns a `scenemodel.GLBAnimation` that `scenemodel.ExportGLB` embeds, through `ExportOptions.Animations`, into a deterministic `.glb` file with the scene's skins and textures:

```go
anim, err := cutscene.SampleGLTFAnimation(tl, built3D, 30)
if err != nil {
	return err
}
var buf bytes.Buffer
err = scenemodel.ExportGLB(built3D, &buf, scenemodel.ExportOptions{
	Animations: []scenemodel.GLBAnimation{anim},
	Cameras:    true,
})
```

- **Sampled LINEAR model**: `SampleGLTFAnimation` seeks the player to `k/fps` for `k = 0..ceil(Length*fps)` (clamping the final sample to `Length`) and writes a single shared `float32` keyframe time track. Because it samples `TimelinePlayer.Seek` directly, any track that poses `scene3d.Node.Local` — `move3d` actor clips, 3D `animation` tracks (`x`/`y`/`posZ`/`rotX..Z`/`scaleX..Z`), `aim`, `ik` and `splineik` tracks, and nested `control` cutscenes — exports deterministically without track-specific encoder logic.
- **Per-node TRS channels**: for every node under `Built.Layers` whose `Local` transform changes during the cutscene, only the changing paths emit `LINEAR` channels (`translation` as `VEC3`, `rotation` as unit `VEC4` quaternions, `scale` as `VEC3`). Consecutive rotation keyframes are sign-flipped whenever their dot product is negative so `LINEAR` slerp always takes the shortest arc across the quaternion double cover. Untouched nodes emit no channels.
- **Morph weights**: for every drawable whose `Drawable.MorphWeights` change during the cutscene, such as through `morph.<target>` animation tracks, a `weights` channel on the drawable's node holds its sampled weights, which `ExportGLB` writes beside the mesh's morph targets.
- **Camera clips (`cutscene_camera`)**: when the cutscene contains camera clips, the evaluated `TimelinePlayer.Camera3D()` pose at each sample is exported on an extra root node named `cutscene_camera` with a perspective or orthographic glTF camera (looking down `-Z`, matching `scene3d.Camera`) and `translation`/`rotation` channels.
- **Non-destructive sampling**: after sampling finishes, `TimelinePlayer.Reset()` is called and every `Built` node's `Local` transform is restored to its value before sampling.
- **Tracks and properties not exported**: glTF node channels carry only translation, rotation, scale and morph weights, so these are omitted from the exported animation: `material.*`, `alpha`, `light.*`, `camera.*` lens keys and other component properties on `animation` and `driver` tracks; activation/visibility (`kind: activation`); animated camera FOV or projection; `anim3d` states played by actor clips; dialogue, sound and music tracks; and particle and custom `control` clips. `GLBAnimation.Skipped` lists each dropped track, including those of nested cutscenes, once per object and property or track kind as `animation_channel` entries, and `ExportGLB` adds them to `ExportReport.Skipped`, so a tool can warn that the exported clip differs from the cutscene.
- **Signal markers as clip events**: the markers of `signal` tracks, nested cutscenes' included, become `GLBAnimation.Events` at their time from the cutscene's start, with `args` as the event's `data`, and `ExportGLB` writes them to the animation's `extras.nsgo_events`, so `anim3d.ClipFromGLTF` on the exported GLB fires the same events at the same times. A nested cutscene's markers after the end of its clip never fire and are left out; `id` and `onSkip` are not exported.
- **CLI**: run `go tool game export glb <scene.yaml> --cutscene <file.cutscene.yaml> --fps 30 -o <out.glb>` to write a scene and sampled timeline cutscene directly to `.glb` ([CLI](cli.md#export)).

## Captions for dialogue

`cutscene.NewCaptionBridge(player, captions)` mirrors the timeline's active dialogue line into an `a11y.CaptionTrack`, so cutscene lines get the player's caption settings in `CaptionsView`. Call its `Update` after `Player.Step` on each fixed update. It shows each line once with its speaker, and dismisses the caption when the dialogue clip ends or the next line replaces it, so the caption lasts as long as the clip and a replayed line shows again. Visual novels and branching dialogue runners have matching bridges in `vn.NewCaptionBridge` ([vn](vn.md#captions-for-dialogue)) and `a11y.NewDialogueCaptionBridge` ([dialogue](dialogue.md#captions-for-dialogue)).

## Automatic voice lip-sync

A `sound` track (or individual `sound` clip) may set an optional `target` naming a scene object. When `TimelineTarget` supplies precomputed `VisemeTracks`, a `LoadVisemes` callback, or readable WAV files in `FS`, `TimelinePlayer` drives 3D morph targets automatically through [`scenemodel.LipSyncBinder`](scenemodel.md#lip-sync-morph-binder) (or explicit binders in `TimelineTarget.LipSync` configured by `LipSyncOptions`) during both live `Update` and deterministic `Seek`, while also invoking `TimelineTarget.OnVisemes` for 2D portraits or custom rigs. When no precomputed track is available for an active voice clip, `TimelineTarget.VoiceAnalyzer` streams live viseme weights during `Update`.
