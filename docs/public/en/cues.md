---
title: cues
description: Play particles, sounds and shakes in answer to gameplay events.
group: UI & Gameplay
order: 67
---

`github.com/nsgo-dev/nsgo-game/pkg/cues` keeps gameplay presentation mappings in a versioned YAML file, so gameplay code names a cue tag and never an asset. The package owns deterministic parsing and cue lifecycle bookkeeping with no rendering or audio dependency, so headless simulations and dedicated servers can link `pkg/cues` without pulling client media code.

For client-side execution (subscribing to `ability.Caster` and `stats.Sheet`, pooling `particles.Emitter` instances, tracking looping sounds, camera shake and sprite flash), use `github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx`.

```yaml
version: 1
cues:
  - tag: cue.hit.fire
    once: true
    particles:
      file: fx/hit.yaml
      attach: chest
      offset:
        x: 0.5
        "y": -1
      duration: 300ms
    sound:
      file: sfx/hit.yaml
    shake:
      amplitude: 0.5
      duration: 100ms
    flash:
      color: '#ff8800'
      duration: 50ms
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/burning.yaml
    sound:
      file: sfx/burning.yaml
      loop: true
    animation: burning
```

Each cue has a unique dotted `tag`, sets `once`, `whileActive` or both, and names at least one handler: `particles` (an effect or emitter file, an optional attach point and offset), `sound` (a `.sound.yaml` or audio file, optionally looping), `shake` (a non-negative amplitude and a duration), `flash` (a color and a duration on the target sprite) or `animation` (an animation state). `cues.Parse` refuses unknown fields, duplicate keys, trailing documents and invalid handlers with a `*loaderr.Error` naming the field, and `cues.Encode` writes the set back unchanged. The format is listed on [File Formats](formats.md) with schema `https://nsgo.games/schemas/cues.v1.json`.

`particles.file` names a 2D emitter (`.particles.yaml`), a 3D emitter (`.particles3d.yaml`) or an effect (`.effect.yaml`), whose `emitters` spawn at the target's 2D attach point and `emitters3d` at its 3D one. A `once` cue plays scheduled bursts, or one burst of `round(rate × 0.15)` particles from a continuous emitter, unless `particles.duration` (or else the effect emitter's own `duration`) says how long to emit: the emitter then emits its rate and bursts for that long, `rate × duration` particles in all. `shake.amplitude` is the peak camera displacement along each axis, in points for a 2D camera and metres for a 3D camera, fading to zero over `duration`. A flash moves each sRGB channel of the sprite's pixels toward `color` by a strength that starts at the color's alpha and falls linearly to zero over `duration`, keeping each pixel's alpha.

Name cues in version 2 ability sets (`cues: [cue.hit.fire]` on an ability) and stats files (`cue: cue.status.burning` on an effect). Running `game check` validates cue files (`cues.yaml` / `*.cues.yaml`), checks cue tags across cues, abilities and stats against `tags.yaml`, and verifies that referenced particle and sound asset paths exist and parse.

## Playing cues

`NewPlayer` validates the set and builds a client-side dispatcher. `Dispatch` (or `DispatchAll`) takes an `Event`:

- `EventExecuted` fires a `once` cue. A one-shot is keyed by tag, target, instance and simulation step, so dispatching the same event again while re-simulating after a rollback does not play it twice. `Forget` drops the records of steps a rollback can no longer return to.
- `EventAdded` starts a `whileActive` cue on a target, and is ignored while the cue is already active there. `EventRemoved` stops it, calling `Hooks.Stop` once.

After a rollback, keep dispatching the re-simulated events, then call `Reconcile` with the while-active cues of the corrected present state. Cues missing from that state stop, ordered by tag and then target, and newly present cues start in input order; a cue active before and after the rollback keeps playing without a restart. `Reset` stops every active cue and clears the one-shot records. `IsActive` and `Active` inspect active cues.

`Hooks` callbacks receive the parsed handler and the original event. The package imports no sound, rendering or scene code, so a headless server can parse cue files without constructing a player.

## Client cue runner (`cuefx`)

`github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx` wires a `cues.Player` to live client presentation while keeping server builds free of particle, sprite and audio code:

- `cuefx.NewRunner(set, cfg)` constructs a runner with an embedded `cues.Player`, a pooled `particles.Emitter` and `particles.Emitter3D` cache (loading `.particles.yaml`, `.particles3d.yaml` and `.effect.yaml` files from `Config.FS`, or `Config.LoadParticles` and `Config.LoadParticles3D`), sound start/stop callbacks (`Config.PlaySound`), attach-point tracking (`Config.ResolveAttach`, `Config.ResolveAttach3D`), deterministic camera shake (`ShakeOffset`, a `camera.Director` impulse through `Config.Camera`, `Config.OnShake`), sprite flash tracking (`FlashState`, `SpriteFlash` for a `sprite.Effect`, `FlashComposite`, `Config.OnFlash`) and animation callbacks (`Config.OnAnimation` / `Config.OnAnimationStop`).
- `Runner.WatchCaster(caster, target)` and `Runner.WatchSheet(sheet, target)` subscribe to `ability.Caster` and `stats.Sheet` events (preserving any existing callbacks) and register them so `Runner.Reconcile(step)` reconciles all watched casters and sheets in one call after rollback.
- `Runner.Update(dt)` updates active, one-shot and draining emitters (returning finished emitters to the pool), decays camera shake and fades active target flashes. `Runner.Draw(d)` draws 2D emitters with an atlas, or `Runner.ForEachEmitter` iterates live 2D emitters for custom drawing; `Runner.ForEachEmitter3D` iterates 3D emitters for a 3D scene to upload and draw.
