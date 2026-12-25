---
title: resource
description: Share materials, curves, gradients, themes and other settings as YAML resource files.
group: Core Concepts
order: 27
---

`game/resource` reads and writes shared resource files: data that several scenes and pieces of code use, kept in a YAML file of its own and referenced by path instead of being repeated. Materials, curves, gradients, animation clips, UI themes, sound bus layouts and physics materials are resource files.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/resource"
```

## The common header

Every resource file is one YAML document that starts with the same fields:

| Field | Description |
| --- | --- |
| `type` | The resource's type: `material`, `curve`, `gradient`, `animation`, `theme`, `busLayout`, `physicsMaterial`, `animgraph`, `sound`, `music`, `labelStyle`, `soundBlend`, or a plugin kind registered with `resource.RegisterKind` in `<plugin>.<name>` form (such as `dialoguekit.graph`). |
| `version` | The schema version. Must be `1`. |
| `uid` | Optional stable ID that stays the same when the file is renamed or moved, 13 characters of `0`-`9` and `a`-`z` without `i`, `l`, `o` and `u`. `go tool game index` writes it; see [Stable references](project.md#stable-references). |

The fields of that type follow. `Parse` reads the header first, refuses an unknown type or a version other than `1` with a message that says so, then decodes the whole document into the matching Go type (`*resource.Material`, `*resource.Curve`, …) and refuses unknown fields, trailing documents and values out of range. `Encode` writes the header first and the other fields in a fixed order, leaving out fields at their defaults, so a file it wrote reads back and encodes to the same bytes and a diff shows only what changed.

A file's name is free; `<name>.<type>.yaml`, such as `stone.material.yaml`, keeps a folder readable.

## Types

### material

How a surface draws. 2D sprites use `opacity` and `blend`; 3D renderers also read the PBR fields.

```yaml
type: material
version: 1
name: Stone
baseColor: '#8a8f99'
texture: textures/stone.png
opacity: 0.75
blend: multiply
roughness: 0.9
```

| Field | Default | Description |
| --- | --- | --- |
| `name` | | Optional display name. |
| `baseColor` | white | A CSS color. |
| `texture` | | A slash-separated image path from the project root. |
| `procedural` | | A base color texture generated from a spec instead of read from an image (see [Procedural textures](#procedural-textures)). It cannot be combined with `texture` or `shader`. |
| `opacity` | `1` | Multiplies the alpha of what draws with the material, from `0` to `1`. |
| `blend` | `sourceOver` | A canvas composite operation in camel case, such as `multiply`, `screen` or `lighter` (`resource.BlendModes`). In 3D, `scenemodel` draws `lighter` (additive), `multiply` and `screen` in the transparent pass and every other mode as alpha blending ([scenemodel](scenemodel.md)). |
| `metallic` | `0` | PBR metalness, from `0` to `1`. |
| `clearcoat` | `0` | Clearcoat layer intensity (`KHR_materials_clearcoat`), from `0` to `1`; `0` disables the coat. |
| `clearcoatRoughness` | `0` | Perceptual roughness of the clearcoat layer, from `0` to `1`. |
| `roughness` | `1` | PBR roughness, from `0` to `1`. |
| `transmission` | `0` | The fraction of light transmitted through the surface, from `0` to `1` (Blender Principled BSDF *Transmission Weight*). |
| `ior` | `0` | The index of refraction; `0` is the default of `1.5`, and any other value is a finite number of at least `1` (Blender Principled BSDF *IOR*). |
| `sheen` | | A sheen layer (`KHR_materials_sheen`) for the grazing glow of velvet, feathers and fur: `color` (a CSS color, default white) times `strength` (`0` to `1`, default `1`), and `roughness` (`0` to `1`, default `0.5`; Blender Principled BSDF *Sheen Tint*, *Weight* and *Roughness*). |
| `subsurface` | | Light scattered under the surface, for skin, wax, fruit and leaves: `amount` (`0` to `1`) of the diffuse light comes back tinted by `color` (a CSS color, default white). `radius` (scene units, default `0`) is how far it travels: `0` is a thin surface that passes the light to its other side (`KHR_materials_diffuse_transmission`), and above `0` a solid one whose scattered light wraps past the edge of the lit side, further where the surface curves more (with `KHR_materials_volume`). |
| `bevel` | | Rounded edges in [path-traced renders](render3d.md#path-traced-camera-renders) (`lightbake.RenderCamera`): `radius` (scene units, default `0`, off) is how far from an edge of the object the shading normal turns toward the neighboring face, so sharp edges catch highlights while geometry and silhouette stay as they are. `samples` (`1` to `128`, default `4`) is the number of probe rays per shaded point. The rasterizer ignores it. |
| `ambientOcclusion` | | Darkened creases in path-traced renders: `radius` (scene units, default `0`, off) is how near geometry must be to occlude a point, and `strength` (`0` to `1`, default `1`) how much of the base color a fully occluded point loses to `color` (a CSS color, default black; another color masks creases with dirt or moss). `samples` (`1` to `128`, default `4`) is the number of rays per shaded point. The rasterizer ignores it. |
| `emissive` | | A CSS color the surface gives off. |
| `emissiveStrength` | `1` | Multiplies `emissive` and the `emissiveMap`'s output, `0` or more, as glTF's `KHR_materials_emissive_strength` does, so a surface glows brighter than `1` and feeds bloom without a texture (Blender Principled BSDF *Emission Strength*). |
| `doubleSided`, `unlit` | `false` | Draw back faces; skip lighting (equivalent to `shading: unlit` in `scenemodel`: draws textured base color plus emissive with fog, exposure and tone mapping, and still casts shadows per `castShadow`). |

### curve

A value keyed over time, such as an easing or a particle's size over its life. Keys are in strictly increasing `time` order, and `interp` is how a key's value moves to the next: `linear` (the default), `step`, `smooth`, `bezier` (cubic Bezier shaped by optional `[dt, dv]` `out` and next-key `in` handles that stay monotonic in time), or a named ease (`sine`, `quad`, `cubic`, `quart`, `quint`, `expo`, `circ`, `back`, `bounce`, `elastic`, each with `_in`, `_out`, or `_in_out`, such as `back_out` or `expo_out`). `resource.Interps()` lists every supported value, `Interp.Eval(t)` evaluates it on `[0, 1]`, and `EvalBezierSegment` evaluates Bezier handles. `resource.Interp` is an alias of `interp.Interp` from `pkg/resource/interp`, which imports only the standard library, so runtime packages such as `camera` can name an easing without linking every resource kind.

```yaml
type: curve
version: 1
name: Jump height
keys:
  - time: 0
    value: 0
    interp: smooth
  - time: 0.5
    value: 1
  - time: 1
    value: 0
```

`Curve.Eval(t)` returns the value at `t`. Set `extrapolate` to `constant` (the default), `linear`, `cycle`, `cycleOffset`, or `pingPong` to continue numeric keys outside their keyed range. `cycleOffset` adds the keyed value delta on each repetition, while `pingPong` alternates direction. `extrapolateBefore` and `extrapolateAfter` set one side in place of `extrapolate`, so a curve can hold before its first key and cycle after its last. `cyclesBefore` and `cyclesAfter` stop a cycling side after that many repetitions and hold the value where the last one ends (`0` repeats forever). `Curve.Extrapolation()` reports the mode in effect on each side. The same fields are available on numeric animation tracks; frame and color tracks keep their end values. A curve's `noise` block is the same as an animation track's, sampled at `t` and added to the keyed value, so a camera shake or flicker stays seeded and resolution-independent. Its method value fits `tween.EaseFunc`.

### gradient

Colors keyed over offsets from `0` to `1`, in non-decreasing order; two stops at one offset make a hard edge.

```yaml
type: gradient
version: 1
stops:
  - offset: 0
    color: '#ffcc66'
  - offset: 1
    color: '#331a4d'
```

`Gradient.At(t)` mixes the colors around `t`, and `Gradient.CoreStops()` returns `core.GradientStop` values for a canvas gradient.

### animation

A clip of property tracks keyed from `0` to `length` seconds. `target` names the object a track drives, the ID of an object in the scene when [animclip](animclip.md) or [cutscene](cutscene.md) plays it (empty is the object the clip plays on), and each target and property pair has one track. A track sets exactly one of numeric `keys` (`time`, `value`, optional `interp`, and optional Bezier `in`/`out` `[dt, dv]` handles), discrete sprite `frames` (`time`, `frame`), or RGBA `colors` (`time`, CSS `color`, optional non-bezier `interp`); numeric and color tracks may set `capture: true` to read the target's live runtime property value at play start and interpolate from it at time `0` into the first key (disallowed on discrete `frames` tracks), and numeric tracks may add a `noise` block with positive `amplitude`, positive `frequency`, optional `seed`, and `octaves` from `0` to `8`. Noise is seeded fractal simplex noise evaluated at clip time and added to the keyed value, with `octaves: 0` meaning one layer. It is pure under `Seek`, and looping clips restart the noise at each loop seam. `frames` steps through atlas frame names without interpolation, used for `sprite.frame` flipbook tracks, and `colors` interpolates RGBA channels for `tint`, `FieldColor` component tracks, `light.color`, `material.baseColor`, and `material.emissive`. Built-in 3D material properties also include numeric `material.opacity` (`0` to `1`), `material.metallic` (`0` to `1`), `material.roughness` (`0` to `1`), `material.emissiveStrength` (`>= 0`), `material.uvOffsetX`, `material.uvOffsetY`, `material.uvScaleX`, `material.uvScaleY`, and `material.uvRotation` (radians), alongside `alpha` (`0` to `1`). `events` are named cues in non-decreasing `time` order with optional scalar-only `args` (`string`, number, or `bool`), `sounds` schedule project-relative sound resources (`time`, `sound`, plus optional `volume >= 0`, `pitch > 0`, and `offset >= 0` seconds), and `clips` start nested animation clips on targets (`time`, optional `target`, `clip`).

3D camera objects accept the numeric properties `camera.fov`, `camera.orthoHeight`, `camera.near` and `camera.far` in animation tracks.

```yaml
type: animation
version: 1
name: Torch flicker
length: 1.5
loop: true
tracks:
  - target: flame
    property: alpha
    keys:
      - time: 0
        value: 1
      - time: 0.75
        value: 0.6
        interp: smooth
      - time: 1.5
        value: 1
  - property: tint
    colors:
      - time: 0
        color: '#ffffff'
      - time: 0.05
        color: '#ff4040'
      - time: 0.2
        color: '#ffffff'
  - property: sprite.frame
    frames:
      - time: 0
        frame: torch_0
      - time: 0.75
        frame: torch_1
events:
  - time: 0.75
    name: flare
    args:
      intensity: 2
sounds:
  - time: 0.75
    sound: sounds/flare.sound.yaml
clips:
  - time: 0.75
    target: embers
    clip: anims/ember_burst.animation.yaml
```

`Animation.Sample(t, set)` wraps or clamps `t` to the clip (`ClipTime`), then applies each numeric track's `extrapolate` mode before calling `set` with its target, property and value; `Animation.SampleFrames(t, set)` does the same for discrete frame tracks (`Track.IsFrameTrack`, `Track.EvalFrame`); and `Animation.SampleColors(t, set)` does the same for color tracks (`Track.IsColorTrack`, `Track.EvalColor`). [animclip](animclip.md) plays a clip on scene objects, with its properties checked against the registered component types, and the [editor's animation panel](editor.md#animation-editor) keys and saves clips.

### theme

A `gameui` theme. Every field is optional, and `Theme.Apply(base)` replaces only the fields the file sets, so a file can restyle a few colors of `gameui.DefaultTheme()`.

```yaml
type: theme
version: 1
colors:
  panelBackground: '#10141c'
  accent: '#f97316'
padding: 10
font:
  family: Inter
  size: 18
  weight: semibold
```

`colors` has one key per `gameui.Theme` color (`panelBackground`, `panelBorder`, `background`, `hover`, `active`, `focusedBorder`, `disabled`, `border`, `text`, `disabledText`, `mutedText`, `accent`, `accentHover`, `accentActive`, `track`). The sizes are `padding`, `cornerRadius`, `borderWidth` and `focusWidth`, and `font.weight` is `light`, `normal`, `medium`, `semibold` or `bold`. Optional default text effects are `outline`, `outlineColor`, `shadow` (`x`, `y`), `shadowColor`, `shadowBlur`, `underline` and `strike`, which `Theme.Apply` writes onto `gameui.Theme.TextEffects`.

`styleBoxes` names frames, `types` gives the `button`, `label`, `panel`, `toggle`, `slider`, `list`, `progress_bar`, `text_field` and `scrollbar` types a look per state (`normal`, `hover`, `pressed`, `disabled`, and `focus`, which takes only `box`), and `variations` names styles that extend a type or another variation through `base`. They become `gameui.Theme.Styles`, resolved as [gameui](gameui.md#theme-styles) describes.

```yaml
styleBoxes:
  button_normal: {kind: flat, fill: '#2b3a2e', border: {width: 2, color: '#5d7a52', bottom: 4}, radius: 6, shadow: {color: '#00000080', size: 2, offset: {y: 3}}}
  button_hover: {kind: flat, fill: '#36493a', border: {width: 2, color: '#86a874'}, radius: 6}
  button_danger: {kind: flat, fill: '#7a2b2b', radius: 6, corners: {bottomLeft: 0}}
  dialog: {kind: image, image: ui/dialog.png, expand: {top: 4, bottom: 4}}
  rule: {kind: line, color: '#5d7a52', thickness: 2}
  bar: {kind: image, image: ui/bar.png}
  bar_fill: {kind: image, image: ui/bar_fill.png}
  grabber: {kind: image, image: ui/grabber.png}
  grabber_hover: {kind: image, image: ui/grabber_hover.png}
types:
  button:
    normal: {box: button_normal, textColor: '#e8f0e0'}
    hover: {box: button_hover}
    pressed: {box: button_hover, offset: {y: 1}}
    disabled: {textColor: '#7a857a'}
    font: {family: Forest Sans, size: 18}
  panel: {normal: {box: dialog}}
  slider:
    parts:
      track: {normal: bar}
      fill: {normal: bar_fill}
      thumb: {normal: grabber, hover: grabber_hover}
  scrollbar: {parts: {track: {normal: bar}, thumb: {normal: grabber}}}
variations:
  danger_button: {base: button, normal: {box: button_danger}}
  title: {base: label, font: {size: 32, weight: bold}}
```

A `flat` box takes `fill`, `border` (`width` and `color`, with `top`, `right`, `bottom` or `left` overriding the width of one side), `radius`, `corners` (`topLeft`, `topRight`, `bottomRight`, `bottomLeft` overriding the radius of one corner) and `shadow` (`color`, `size`, `offset`); an `image` box takes `image`, a project-relative path whose import sidecar gives the nine-slice insets; a `line` box takes `color`, `thickness` and `vertical`. Every kind takes `expand` (`top`, `right`, `bottom`, `left`).

`parts` gives each piece a widget draws besides its frame a style box per state (`normal`, `hover`, `pressed`, `disabled`): `track`, `fill` and `thumb` for `slider`; `track` (the switch track or checkbox square), `knob` (the switch knob) and `check` (drawn over the track while checked) for `toggle`; `fill` for `progress_bar`; `track` and `thumb` for `scrollbar`, which takes only `parts`. Parts resolve and inherit like states, and a part left out keeps the theme's colors.

Loading refuses a field another kind takes, a `box` that names no style box, a type outside `gameui.StyleTypes()`, a variation named after a type, a variation whose bases do not end at a type, and a part its type does not draw. `Theme.ApplyWithImages(base, images)` loads image boxes through `images`, which returns the image's `gameui.NineSlice`; `Theme.Apply` leaves them out. Each type and variation replaces the `base` theme's `Styles` entry of the same name.

A screen file names its theme in `theme` and a node's variation in `variation` ([gameui](gameui.md#themes-and-variations)). `Library.Theme(path)` loads a theme, and `resource.ScreenThemes(lib, base, images)` returns the `gameui.ScreenBuildOptions.Themes` loader that applies it over `base` (or over the screens' default theme when `base` is nil) and watches `lib.Revision()` through `Theme.WithReload`, so already built screens and `Panel.Theme` subtrees restyle automatically on hot reload.

### labelStyle

A reusable text appearance shared across many labels: font family, size, weight, italic, color, `lineHeight` (a multiple of the font's line height), `letterSpacing` (pixels between adjacent characters at `size`; negative tightens), and text effects (`outline`, `outlineColor`, `shadow`, `shadowColor`, `shadowBlur`, `underline`, `strike`).

```yaml
type: labelStyle
version: 1
name: HUD Title
font: Inter
size: 20
weight: bold
lineHeight: 1.25
letterSpacing: 1
color: '#ffffff'
outline: 2
outlineColor: '#000000'
shadow:
  x: 1
  "y": 2
shadowColor: '#00000088'
shadowBlur: 1
underline: true
```

`font` is a font family name, as a theme's is: a system family, or the family of a font file the app registers with `nsgo.Fonts` or `Scope.RegisterFont`. It is not a file path; a path names no family, so the label draws the default font, and `game check` warns when `font` looks like one (it holds a `/` or `\`, or ends in a font file extension such as `.ttf`). `game check` also reports a `*.labelstyle.yaml` file that does not load.

`LabelStyle.Effects()` returns a `text.TextEffects`, `LabelStyle.ApplyLabel(label)` applies the style's set fields to a `*gameui.Label` (spacing as `LineHeightScale` and `LetterSpacing`), and `LabelStyle.PlatformStyle(base)` merges them onto a `text.PlatformStyle`. `Library.LabelStyle(path)` loads and shares one `*LabelStyle` per path so hot-reloading updates every holder in place.

### busLayout

The sound buses a `sound.Mixer` plays through, optional default 3D spatialization mode (`spatialMode`: `stereo` or `hrtf`), and the effect chain on each bus. Each effect entry sets exactly one effect:

- Filters: `lowPass`, `highPass` (`cutoffHz`, `q`), `bandPass`, `notch` (`hz`, `q`), `peakingEq`, `lowShelf`, `highShelf` (`hz`, `gainDb`, `q`) and `eq` (`bands`, each with `hz`, `gainDb`, optional `q` and optional `kind`: `peaking`, `lowShelf` or `highShelf`).
- Dynamics: `compressor` (`thresholdDb`, `ratio` above 1, `attackMs`, `releaseMs`, and optional `sidechain` naming another bus in the layout; missing buses and cycles are refused) and `limiter` (`ceilingDb` and optional `releaseMs` for a lookahead true-peak limiter).
- Drive and movement: `distortion` (`shape` is `clip`, `tanh` or `fold`, plus `driveDb` and `mix`), `panner` (`pan` from -1 to 1), `stereoWidth` (`width` from 0 to 4) and `binaural` (`azimuthDeg` from -180 to 180 and `elevationDeg` from -90 to 90).
- Modulation and tuning: `chorus` (`rateHz`, `depthMs`, `mix`), `phaser` (`rateHz`, `mix`, `feedback` up to 0.9) and `pitchShift` (`semitones` from -48 to 48).
- Utility: `delay` (`seconds`, `feedback`, `wet`), `reverb` (`roomSize`, `damping`, `wet`), `convolution` (`ir`, the impulse response WAV's path from the project root, and `wet`), `gain` (`factor`) and `bitcrush` (`bits`, `downsample`).
- Plugin effects: `custom` (`type` namespaced as `<plugin>.<name>` and registered with `sound.RegisterEffect`, plus optional free-form `params`). Validation calls the registered effect factory so missing plugins or bad parameters fail at load with the field path, and `Encode` writes `params` keys in sorted byte order.

```yaml
type: busLayout
version: 1
buses:
  - name: music
    effects:
      - lowPass:
          cutoffHz: 8000
  - name: effects
    effects:
      - reverb:
          roomSize: 0.5
          wet: 0.2
```

`Library.Load` reads each `convolution`'s impulse response from the library's file system and refuses a layout whose IR is missing or unreadable, with the file, line and `convolution.ir` field; a layout parsed by hand calls `LoadImpulseResponses(fsys)` first. `BusLayout.Apply(mixer)` sets each bus's chain with `SetGroupEffects` and applies `spatialMode` when set; a bus with no effects clears its chain. `BusLayout.ApplySoftware(softwareMixer)` installs the stateful chains (including sidechain compressors, lookahead limiters, and binaural effects) and applies `spatialMode` on a `sound.SoftwareMixer`. Volumes stay the player's own settings.

### music

An adaptive music piece (`*.music.yaml`) with tempo (`bpm`), meter (`beatsPerBar`), named `clips` (single `source` or synchronized `stems`, optional `loop`, with `loopStart` and `loopEnd` in seconds, and `next`), `transitions` (`from` clip name or `"*"`, `to`, `at: immediate | beat | bar | clipEnd`, `enter: start | sameTime | sameBar`, `fadeOut`, `fadeIn`, optional `via` stinger), `stingers` played over the music (`clip` naming a clip without `loop`, default `at: immediate | beat | bar`), and an optional `playlist` (`order: linear | sequential | shuffle`, `crossfade`, `seed`).

```yaml
type: music
version: 1
name: Dungeon
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
    loop: true
  - name: combat
    stems:
      - music/drums.wav
      - music/lead.wav
    loop: true
  - name: sting
    source: music/sting.wav
    next: combat
transitions:
  - from: explore
    to: combat
    at: bar
    enter: sameBar
    fadeOut: 0.5
    via: sting
  - from: '*'
    to: explore
    at: clipEnd
    fadeIn: 1
stingers:
  - clip: sting
    at: beat
```

`Library.Music(path)` loads and shares one `*Music` per path. `*Music` implements `sound.MusicPieceSource` via `Music.MusicPiece()`, so it can be passed directly to `sound.Mixer.Interactive`. Every `source` and `stems` entry is checked by `game check` and rewritten automatically by `game mv` and `game index`.

### soundBlend

Looping layers crossfaded and pitched by a parameter (`*.soundblend.yaml`), played with `sound.Mixer.Blend` ([Sound](sound.md#blend-containers)). `sets` holds one set of `layers`, or two that a second axis (`crossfadeParameter`, such as throttle) fades between. A layer plays its `source` either at full volume at `value`, crossfading with its neighbours by value, or over `range: [min, max]`, fading in over `fadeIn` above `min` and out over `fadeOut` below `max`; a set's layers all have a range or none does. `curve` is `equalPower` (the default) or `linear`, and `pitch: true` plays each layer at rate `parameter / value`, held to `[0.5, 2]`. `parameter` and `crossfadeParameter` only name the axes.

```yaml
type: soundBlend
version: 1
name: v8
parameter: rpm
crossfadeParameter: throttle
pitch: true
sets:
  - name: "off"
    layers:
      - source: sounds/engine/v8-off-01000.wav
        value: 1000
        range: [800, 1958]
        fadeOut: 707
      - source: sounds/engine/v8-off-02449.wav
        value: 2449.49
        range: [1251, 4796]
        fadeIn: 707
  - name: "on"
    layers:
      - source: sounds/engine/v8-on-01000.wav
        value: 1000
        range: [800, 1958]
        fadeOut: 707
      - source: sounds/engine/v8-on-02449.wav
        value: 2449.49
        range: [1251, 4796]
        fadeIn: 707
```

`Library.SoundBlend(path)` loads and shares one `*SoundBlend` per path, which implements `sound.BlendSource`. Every `source` is checked by `game check` and rewritten by `game mv` and `game index`.

`resource.ParseKilnEngine(manifest, dir)` reads the `<name>.engine.yaml` manifest that Kiln's `kiln enginesound` writes and returns the same blend: off-load loops as the first set and on-load loops as the second, each loop at its exact `rpm` over its `minRpm` to `maxRpm`, and each crossfade as the neighbours' `fadeOut` and `fadeIn`. A game can play the manifest directly or write it once as a `soundBlend` file:

```go
func convertKilnEngine(manifest []byte) ([]byte, error) {
	blend, err := resource.ParseKilnEngine(manifest, "sounds/engine")
	if err != nil {
		return nil, err
	}
	return resource.Encode(blend)
}
```

### physicsMaterial

Surface properties of 2D and 3D rigid bodies: `friction`, `restitution` (from `0` to `1`), `linearDamping` and `angularDamping`. 3D bodies also read `staticFriction`, the coefficient that holds a resting contact (a value below `friction` acts as `friction`), and `frictionCombine` and `restitutionCombine` (`average`, `min`, `max` or `multiply`), which choose how two surfaces' coefficients meet; left out, friction takes the geometric mean and restitution the larger value, and when two surfaces ask for different modes `max` wins over `multiply`, `multiply` over `min` and `min` over `average`. `PhysicsMaterial.ApplyTo(body)` sets the fields the file holds on a `physics.RigidBody` and `PhysicsMaterial.ApplyTo3D(body)` sets them on a `physics3d.Body`, leaving unset fields unchanged. `Library.PhysicsMaterial(path)` loads and shares one `*PhysicsMaterial` per path and implements `sceneformat.PhysicsMaterialResolver` for scene physics components.

```yaml
type: physicsMaterial
version: 1
friction: 0.02
restitution: 0.1
```

### animgraph

A 3D animation graph (`*.animgraph.yaml`) describing typed parameters (`float`, `bool`, `trigger`), ordered layers (`machine`, `oneShot`, `clip`, `blend1d`, `blend2d`, `blend`, `add`), optional `timeScale` / `timeSeek` modifiers, and named bone masks (`branch` and per-bone `bones` overrides) targeting a glTF model. Load and run it with `anim3d.LoadGraph(lib, path, doc)` (see [anim3d](anim3d.md)); `Library.AnimGraph(path)` loads the parsed `*AnimGraph` and `Library.Source(path)` returns the raw bytes for file-and-line diagnostics.

```yaml
type: animgraph
version: 1
name: Hero
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: airborne
    type: bool
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
                - at: 6
                  clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
      mode: override
```

## Sharing resources with a Library

A `Library` loads resource files from an `fs.FS` by slash-separated path, such as `materials/stone.material.yaml`, and keeps one value per path: every `Load` of a path returns the same pointer, so every scene and piece of code using the file holds one value.

```go
lib := resource.NewLibrary(os.DirFS("project"))

stone, err := lib.Material("materials/stone.material.yaml")
jump, err := resource.LoadAs[*resource.Curve](lib, "curves/jump.curve.yaml")
```

`Library.Reload(path, data)` parses new contents and copies them into the loaded value in place, so everything holding it sees the edit. A file that no longer parses, or that changed its type, leaves the last good value and returns an error. `Library.Revision()` counts successful reloads, for code that derives values from resources, such as a `gameui.Theme` built with `Theme.Apply`. Call `Reload` on the goroutine that reads resources, usually the engine's.

`Library.Load` reads and parses outside the library lock, so concurrent loads of different paths proceed in parallel while concurrent loads of the same path parse once and share the same pointer. To unload unused files, call `Library.Release(path)`: it drops a directly loaded entry immediately and reports `true` so the next `Load` parses the file again and `Reload` ignores the path until it is loaded again. Asset groups (`assets.Group.AddResource`) load and parse resource files off the engine goroutine, store them in the library on the engine goroutine, and retain them (`Library.Retain`); `Group.Release` calls `Release` so a path is evicted once no group retains it and no direct `Load` holds it.

To tweak a shared resource for one object without changing other holders (such as flashing one enemy's material or adjusting one body's friction), call `resource.Clone(r)`. `Clone` returns a deep copy with no shared slices, maps or nested pointers, keeping `Header.UID` so tools still identify the source file.

## Materials in scenes

A `sceneformat` object references a material file by path with `material`, and can set `localMaterial: true` (`ObjectDoc.LocalMaterial`, also overridable via `ObjectOverride.LocalMaterial`) to give that object its own cloned copy on `Build`:

```yaml
objects:
  - id: wall
    sprite:
      atlas: cave_tiles
      frame: "1"
    material: materials/stone.material.yaml
  - id: enemy
    sprite:
      atlas: actors
      frame: slime
    material: materials/enemy.material.yaml
    localMaterial: true
```

`sceneformat.Build` resolves it through a resolver that implements `sceneformat.MaterialResolver`; a `Library` does, so a resolver can embed one beside the atlases:

```go
type resolver struct {
	sceneformat.AtlasMap
	*resource.Library
}

cave, err := sceneformat.Build(caveDoc, resolver{atlases, lib})
keep, err := sceneformat.Build(keepDoc, resolver{atlases, lib})
```

The object's sprite draws with its own alpha times the material's opacity, and with the material's blend mode. `BuiltScene.Draw` copies the material's current state onto the sprites first (`SyncMaterials`), so when the file is reloaded both scenes draw the edit. For objects with `localMaterial: true`, `SyncMaterials` merges reloaded changes into any fields the object has not modified while keeping per-instance edits intact.

## Reloading on edit

During development, `hotreload.Watcher.WatchResources` watches every `.yaml` and `.yml` file under its directory and passes changed files the library has loaded to `Library.Reload` on the engine goroutine. The watcher's directory must be the library's root, so their paths match:

```go
lib := resource.NewLibrary(os.DirFS(root))
w := hotreload.NewWatcher(cx, root)
w.WatchResources(lib, func(path string, err error) {
	if err != nil {
		log.Printf("reload %s: %v", path, err)
	}
})
```

In release builds (`-tags release`) `WatchResources` does nothing.

### Shader materials

Set `shader` to a project-relative `.wgsl` or `.kage` file—or `shaderGraph` to a declarative `*.shadergraph.yaml` file (mutually exclusive with `shader`)—and use `params.float`, `params.vec2`, `params.vec3`, `params.vec4`, `params.color`, `params.bool` (`shaderGraph` only) and `params.texture` for typed uniform values. A shader or shader-graph material cannot set the built-in surface fields (`texture`, `procedural`, `metallic`, `clearcoat`, `clearcoatRoughness`, `roughness`, `transmission`, `ior`, `emissive`, `emissiveStrength`, `unlit`, the texture maps, `vertexColors`, `depthLayer`, `shading`, `toon`, `outline`, `rim`, `backlight`, `anisotropy`, `specular`, `volume`, `sheen`, `subsurface`, `bevel` and `ambientOcclusion`), and `params` requires `shader` or `shaderGraph`. A `.wgsl` shader material may list `vertexInputs`, the extra vertex attributes its vertex stage reads at `@location(3)` onward in order: `uv1`, `color0`, `joints0`, `weights0` or `custom:_NAME` (an underscore and letters, digits or underscores), each once and at most 8. Each parameter name, which is the uniform's, appears in one map only, numbers must be finite, and maps are written in sorted key order. A texture is uploaded with 8 bits per channel unless `params.texturePrecision` names it with `half` (16-bit floats on every backend) or `float` (32-bit floats where the device has them, half elsewhere), so a 16-bit PNG or an OpenEXR data texture, with its negative and above-1 values, reaches the shader unquantised. A `params.texture` entry is an image path, or `{path: textures/albedo.png, colorSpace: srgb}` to sample the image decoded to linear light; `linear`, the default, samples the stored values, and is the only color space a `params.texturePrecision` texture can have. `scenemodel` loads, compile-checks and draws `shader` materials through `render3d.CustomMaterial` (see [scenemodel](scenemodel.md#custom-shader-materials)) and `shaderGraph` materials through `render3d.NodeMaterial`, while `lightbake.RenderCamera` evaluates the same `ShaderGraph` IR on the CPU.

### Procedural textures

`procedural` describes the material's base color texture in the file itself, so a checker floor, a gradient backdrop or a noisy stone wall needs no image. `scenemodel` generates it while it builds the scene and samples it like a file texture, with the material's `filter`, `repeat` and `uv`.

```yaml
type: material
version: 1
name: Floor
roughness: 0.8
procedural:
  kind: checker
  scale: 8
  colors: ['#d8d8d8', '#3a3a3a']
```

| Field | Default | Description |
| --- | --- | --- |
| `kind` | | `checker`, `gradient` or `noise`. |
| `size` | `256` | Width and height in pixels, a power of two from `16` through `2048`. |
| `scale` | `8` for checker, `4` for noise | Checker: cells per side, a whole number that divides `size`. Noise: the base frequency across the texture, above `0`. Gradient takes no scale. |
| `colors` | | CSS colors in sRGB. Checker takes exactly two; gradient and noise take two through eight stops, spaced evenly along the ramp. |
| `seed` | `0` | Noise only: selects the pattern. |
| `octaves` | `4` | Noise only: the number of noise layers, `1` through `8`. |
| `direction` | `horizontal` | Gradient only: `horizontal`, `vertical` or `radial` (from the center outwards). |

Gradient and noise blend neighboring stops in linear light; alpha blends as written. Noise is fractal simplex noise from `random.NewNoise(seed)`, made to repeat across the texture's edges, so `repeat: true` shows no seam. The same spec gives byte-identical pixels on every platform (`proctex.Generate`), and materials whose specs are the same once defaults are filled in share one texture.

### 3D material maps and modes

Material resources accept optional `normalMap`, `heightMap`, `displacement`, `tintMask`, `ormMap` (or separate `metallicMap` and `roughnessMap`), `emissiveMap`, `alpha`, `cull`, `depth`, `uv`, `filter`, `repeat`, `vertexColors`, `depthLayer`, `shading`, `toon`, `outline`, `rim`, `backlight`, `anisotropy`, `specular`, `volume`, `sheen`, `subsurface`, `bevel` and `ambientOcclusion` fields. Texture paths are project-relative and validated during `resource.Parse`. `rim` takes `amount` and `tint` in `[0, 1]` (0 white, 1 tinted by base color); `backlight` takes a CSS `color` (sRGB converted to linear light) and an optional non-negative `strength` (default 1); `anisotropy` takes `strength` in `[-1, 1]` and a finite `rotation` in radians (rotating the surface tangent direction as `KHR_materials_anisotropy`). `outline` configures an inverted-hull silhouette outline independently of `shading`: `color` is an sRGB CSS color (default `#000000`; alpha 0 disables the outline), `width` is a finite number greater than 0, `space` is `screen` (default, width in pixels at the render target's height) or `world` (width in world units), and `widthVertexChannel` and `widthMap` (`texture` and `channel`, red by default) scale the width per vertex by a channel (`r`, `g`, `b` or `a`) of the vertex colors or of an image, a width of 0 drawing no outline. `scenemodel` maps `clearcoat`, `clearcoatRoughness`, the texture maps, `blend` (`lighter`, `multiply` and `screen`), `alpha.mode`, `alpha.cutoff`, `cull`, `depth`, `filter`, `repeat`, `uv.scale`, `uv.offset`, `uv.triplanar`, `unlit`, `shading: unlit`, `shading: toon`, `toon`, `outline`, `rim`, `backlight`, `anisotropy`, `sheen` and `subsurface` onto the materials it builds and draws (see [scenemodel](scenemodel.md)): `scenemodel.Renderer` samples `normalMap` (with its `scale`, in lit shading through vertex tangents or object-space triplanar blending), `ormMap`, `metallicMap` and `roughnessMap` (composed into one metallic-roughness texture) and `emissiveMap`, shades the clearcoat GGX layer on lit parts under every light kind, area lights included (ignored on lightmapped and transmissive parts; the coat keeps the geometric normal, so `normalMap` does not bend it), shades `rim`, `backlight`, `anisotropy`, `sheen` and `subsurface` in its lit pass, draws `shading: toon` with cel shading (`toon.bands` diffuse steps, 2 to 8 with 0 meaning 3, a Fresnel rim of strength `toon.rim`, `toon.smoothness` from 0 to 0.5 softening each band and cast-shadow edge, `toon.threshold` from -1 up to 1 placing the first band edge at that N·L, unset spacing the edges evenly, `toon.shadowColor`, a CSS color, the share of each light the darkest band and cast shadows keep, `toon.shadowColorKeyOnly`, which keeps that share for the first directional light alone so a back rim light adds nothing to the side it does not reach, and `toon.specular`, a CSS color, a stepped highlight that follows the view, times each light, outside cast shadows, sized by `toon.specularSize` from 0 to 1 (unset meaning 0.5), its edge softened by `toon.specularSmoothness` from 0 to 0.5, and drawn with `toon.specularStrands: true` as a band across hair strands that run along the object's local Y axis, an angel ring, instead of a spot; `toon.faceShadow` shades a face from an authored threshold map instead of its normals, so a nose or lips never break its shadow: `texture` holds in red, for a light on the head's right, the light's angle around the head's up axis, 0 ahead to 1 behind, at which each texel falls into shadow, a light on the left reading it mirrored in U; `forward` and `right` are the head's axes, a glTF character's `[0, 0, 1]` and `[-1, 0, 0]` when unset, in the space of the nearest node named `node`, such as a head bone, or of the object; `smoothness` from 0 to 0.5 softens the edge), and draws `outline` as an inverted-hull pass; the metallic-roughness values multiply `metallic` and `roughness`, so set `metallic` (usually to `1`) for `metallicMap` or `ormMap` to show; `ormMap` cannot be combined with `metallicMap` or `roughnessMap`, which `resource.Parse` rejects. `scenemodel.Renderer` also draws `transmission` and `ior` on lit surfaces, showing the scene behind them ([scenemodel](scenemodel.md)). `vertexColors: true` makes a CSG object draw the glTF `COLOR_0` its `csg.mesh` operands bring in, multiplied into the base color and alpha (other faces are white); a glTF model's `COLOR_0` draws with or without it, and primitive shapes have no vertex colors ([scenemodel](scenemodel.md)). `alpha.mode` accepts `opaque` (ignores alpha and draws opaque even when `opacity` is below 1), `cutout` (discards pixels whose alpha is below `alpha.cutoff`, default `0.5`, on the opaque depth-writing pipeline), `hash` (deterministic screen-space dithered cutout on the opaque depth-writing pipeline) or `blend` (alpha-blends over the backdrop even at `opacity: 1`, so texture alpha blends); when `alpha.mode` is omitted, 3D materials stay opaque unless `baseColor` alpha times `opacity` is below 1, in which case they blend. `alpha.cutoff` is ignored outside `cutout`. `shading` accepts `pbr`, `unlit` or `toon`.

`heightMap` adds parallax occlusion mapping to lit 3D surfaces: its `texture` holds the height in red (white at the surface, black deepest), `scale` is the depth in repeats of the textures it shifts (after `uv.scale`, default `0.05`, and `0` turns it off), and `minLayers` and `maxLayers` (default `8` and `32`, at most `128`) are the steps the view ray is marched in head on and at grazing angles. `scenemodel.Renderer` shifts every texture of the surface, the normal map included, to where the view ray meets the relief, so bricks, cobbles and planks show depth without extra geometry; the silhouette stays flat, and unlit, toon, transmissive, lightmapped and triplanar surfaces ignore it.

`tintMask` recolours regions of a lit 3D surface's base color, for team colors, dyes and paint from one texture: `texture` is an RGBA mask read as linear data, and `colors` lists up to four CSS colors (sRGB converted to linear light, white for an unset one) for its red, green, blue and alpha regions. The base color is multiplied by the product over the regions of `1 + mask × (color − 1)`, so white colors leave it unchanged and a half-set channel applies half its tint; author the base texture greyscale where the mask is set, and leave the fourth color white for a mask without alpha, which reads alpha 1 everywhere. `scenemodel.Renderer` tints before lighting, so normal maps, shadows and image-based light apply as usual, and reads `Material.TintMask.Colors` on every frame, so a game recolours a part at run time without rebuilding it; a tinted part shades no clear coat, and unlit, toon, transmissive and lightmapped surfaces ignore the mask.

`displacement` moves the surface itself, silhouette and shadows included, in path-traced renders ([`lightbake.RenderCamera`](render3d.md)); `scenemodel.Renderer` and lightmap bakes leave the surface undisplaced. `texture` holds the height in red, and each point moves along its smooth normal by `(height − midlevel) × scale` object-space units (`scale` defaults to `0.1` and may be negative, `midlevel` to `0.5`). With `vector: true` red, green and blue move it along the tangent, bitangent and normal instead, which `uv.triplanar` does not allow. A 16-bit PNG avoids the terraces of an 8-bit height map.

`depthLayer` (a finite number in `[-16, 16]`, default `0`) draws a surface that lies on another one, such as a decal, road marking or rug, over it without z-fighting at any camera distance: `scenemodel.Renderer` pulls a positive layer's depth toward the camera by a few depth-buffer units without moving it on screen, as a glTF material's `extras.depthLayer` does ([scenemodel](scenemodel.md)).

Setting `uv.triplanar: true` projects the material's textures in object space along the three axis planes (YZ, XZ and XY) instead of reading mesh UVs, so the pattern stays attached when the object moves or rotates and flows continuously across CSG unions. The three samples blend with normalized `pow(abs(n), 4)` weights from the object-space normal, matching terrain triplanar projection (normal maps blend in object space with Whiteout blending). On each projected plane, `uv.scale` sets repeats per object-space meter (unset `[0, 0]` defaults to `[1, 1]`) and `uv.offset` is added after scaling. Triplanar projection applies across `scenemodel.Renderer`'s lit, linear, unlit, toon, transmissive, auxiliary, SSAO depth-mask, SSR and outline shaders (including their fallback and vertex-colored variants); it is not applied to lightmapped parts, which continue to sample at mesh UVs.

`clearcoatMap` and `clearcoatRoughnessMap` vary the clearcoat intensity (red) and roughness (green) across the surface, `transmissionMap` the transmission (red), and `sheen.colorMap` (RGB) and `sheen.roughnessMap` (alpha) the sheen, each multiplying its factor as the matching glTF texture does; they take `texture` and `repeat` but no `scale` or `strength`, and are filtered as the material's `filter` says. `toon.ramp` is an sRGB image whose U axis replaces the bands: each light's N·L, clamped to 0 to 1 and capped by its filtered shadow, samples the ramp, so `toon.bands`, `toon.threshold` and `toon.shadowColor` are ignored while `toon.smoothness` still softens cast-shadow edges and `toon.faceShadow` still picks the column on a face; `toon.rampRange: full` reads the ramp at N·L × 0.5 + 0.5 instead, so its left half shades the side facing away from the light. `toon.rimColor` (a CSS color, white when unset) tints the `toon.rim` light, whose edge is centered where 1 - N·V = `toon.rimThreshold` (0 to 1, default `0.65`; lower values widen the rim) and is softened by `toon.rimSmoothness` (0 to 0.5, default `0.04`, `0` a hard edge); `toon.rimLightingMix` (0 to 1, default `0`) blends the rim from the same on every side to lit by the ambient and directional lights, dark where none reaches. `repeat` on a texture map replaces the material's `repeat` for that map; clearcoat maps share one sampler, as do the sheen maps, so the first map present in each group decides it.

`textureUV` and `ormMapUV` give `texture` (or `procedural`) and `ormMap` their own `uvSet` (`0`, the default, or `1`, the mesh's `TEXCOORD_1`), `scale`, `offset` and `rotation` (radians, as glTF's `KHR_texture_transform`), and `normalMap` and `emissiveMap` take the same through `uvSet` and a `uv` block; a map whose transform changes nothing takes the material's `uv`. The other maps always follow the material's `uv`, and none of these combine with `uv.triplanar`. A material whose maps read different UVs draws through the surface-map pipeline, with the limits a glTF model's per-texture UVs have there ([render3d](render3d.md)).

`clearcoatNormalMap` bends only the clearcoat layer (`scale` is the normal scale), and `anisotropy.map` holds the highlight direction in red and green and its strength in blue; `ExportGLB` writes it, while `scenemodel.Renderer` does not sample it, as with a glTF model's own. `specular` controls the dielectric reflection as `KHR_materials_specular`: `factor` (0 to 1, default `1`), `color` (a CSS color, white when unset), `map` (alpha multiplies `factor`) and `colorMap` (RGB multiplies `color`). `volume` gives a transmissive surface an interior as `KHR_materials_volume`: `thickness` (mesh units, `0` a thin surface), `thicknessMap` (green multiplies it), and `attenuationColor`, the color white light turns after `attenuationDistance` world units (above 0; unset absorbs nothing).

## Plugin resource kinds

Plugins can register their own resource kinds with `resource.RegisterKind` (or declaratively through `gameplugin.Plugin.ResourceKinds` and `gameplugin.Install`). A registered kind must be namespaced as `<plugin>.<name>` (such as `dialoguekit.graph`), cannot override a built-in kind, and returns a pointer to a struct embedding `resource.Header` with `` `yaml:",inline"` ``:

```go
type DialogueGraph struct {
	resource.Header `yaml:",inline"`
	Entry           string `yaml:"entry"`
}

func (g *DialogueGraph) Kind() resource.Kind { return "dialoguekit.graph" }

func (g *DialogueGraph) Validate() error {
	return g.Header.Validate("dialoguekit.graph")
}

func registerDialogueKind() error {
	return resource.RegisterKind(resource.KindSpec{
		Kind: "dialoguekit.graph",
		New:  func(h resource.Header) resource.Resource { return &DialogueGraph{Header: h} },
	})
}
```

Once registered, `resource.New`, `resource.Parse`, `resource.ParseAs`, `resource.Encode`, `resource.Clone`, `Library.Load`, `resource.LoadAs`, `Library.Reload`, `Library.Retain`, `Library.Release`, and `assets.Group.AddResource` / `assets.GroupResource` all work with the plugin kind using the same strict YAML decoding (unknown fields refused), `version: 1`, and `uid` rules as built-in resources. Opening a file whose `<plugin>.<name>` kind is not registered fails with an error naming both the kind and the missing plugin prefix.
