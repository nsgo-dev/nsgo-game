# Agent Note: Live 2D/3D pan, Doppler, distance low-pass, scene emitters and sound zones

Status: implemented

## Problem

Positional audio lacked live 2D playback handles (`Playback2D`), Doppler pitch tracking, per-playback distance low-pass filtering (`farCutoffHz`), runtime execution for placed 2D/3D scene sound emitters (with voice culling beyond `far`), and spatial sound zones that fade bus levels and auxiliary reverb sends when the listener enters or leaves a region. Earlier schema work in [sound-emitters-1402](../architecture/2026-11-29-sound-emitters-1402.md) added `ObjectDoc.Sound` and `ObjectDoc.SoundZone` records, while runtime playback, live pan/Doppler, registered `components.sound` authoring, `assetcheck`, and `refs` tracking remained open.

## Decision

Runtime spatial audio and scene emitters are implemented across `pkg/sound`, `pkg/resource`, `pkg/scene3d`, `pkg/sceneformat`, `pkg/tooling/assetcheck`, and `pkg/tooling/refs` with strictly additive Stable APIs and zero `init()` hooks:

- **Live stereo pan and `Playback2D`**: `setPlaybackPan` calls NSGo's `audio.Playback.SetPan` directly, so both `Playback3D` (`SetPosition`, `SetOptions`, `Mixer.SetListener3D`) and `Playback2D` (`Effect.Play2D` / `Play2DOptions`, `Cue.Play2D`, `Mixer.SetListener2D`) update volume and stereo pan live while honoring `Mixer.SetMono`, `Mixer.SetBalance`, ducking, pause, suspend, and background states.
- **Opt-in Doppler pitch shift**: `Listener2D`/`Listener3D` carry `Velocity`, `SpeedOfSound` (default `343`), and `DopplerScale` (default `1`), while `Spatial2DOptions`/`Spatial3DOptions` and `resource.Sound` expose opt-in `Doppler` (`doppler: true`). `DopplerFactor2D` / `DopplerFactor3D` compute `(c + k*vL) / (c + k*vS)` with radial unit vector from listener to source, guarding non-finite inputs, zero distance, and supersonic approaching velocities and clamping the ratio to `[MinDopplerRatio, MaxDopplerRatio]` (`[0.5, 2.0]`; final voice rate clamping was later widened to `[0.25, 4.0]` in [sound-voice-rate-bounds-4757](../bug-fix/2026-12-23-sound-voice-rate-bounds-4757.md)). When `Doppler` is `false`, velocity changes never alter playback rate.
- **Per-playback distance low-pass (`farCutoffHz`)**: `DistanceCutoffHz` interpolates logarithmically from 20 kHz at `near` (bypassed, `0`) down to `farCutoffHz` at `far` and beyond, exposed on `Playback2D.CutoffHz()` and `Playback3D.CutoffHz()`. `SoftwareVoice` (`SoftwareMixer.NewVoice`, `MixVoice`) updates its RBJ low-pass biquad coefficients in place without clearing filter delay state (`z1`, `z2`), avoiding clicks and allocating zero heap bytes per block.
- **Sound zones and auxiliary sends**: `sound.Zone` pairs a 2D/3D `ZoneShape` (`RectZone`, `CircleZone`, `BoxZone`, `SphereZone`) with `Bus`, `ReverbSend`, optional `SendBus` (default `"reverb"`), `Fade`, and `Priority`. `ZoneRouter` steps deterministically on fixed `dt` (remembering a departing zone's `Fade` on exit back to `DefaultBus` and ignoring `NaN` coordinates). `ZoneRouter.ApplyMixer` drives transient `Mixer.zoneGains` multipliers without overwriting persisted player volumes in `core.Storage`, and `ZoneRouter.ApplySoftware` drives post-effect 1-hop sends via `SoftwareMixer.SetBusSend` (skipping self-sends to prevent feedback cycles).
- **Scene emitters and distance voice culling**: `pkg/sceneformat` registers the built-in `sound` component (`SoundComponentName = "sound"`, `RegisterSoundComponent`, `builtinComponentsSchema`) alongside `ObjectDoc.Sound`, unified by `ExtractSoundEmitter` (refusing objects that set both, refusing unknown component keys, invalid paths, negative ranges, or `near > far`). `BuiltScene` (`SoundEmitters`, `SoundZones`, `UpdateSounds`) and `BuildSoundEmitters3D` (`SoundScene3D`, `scene3d.AttachmentSoundEmitter`, `scene3d.AttachmentSoundZone`) compute emitter velocity from frame-to-frame world position deltas, stop playback and release the handle immediately when `distance >= far` so culled emitters hold zero voices, and automatically restart looping emitters on re-entry. `assetcheck` validates emitter fields, file existence, and `.sound.yaml` resources with file/line diagnostics; `refs` tracks `FieldSound` across `sound.sound` and `components.sound.sound` so `PlanMove` rewrites them losslessly.

## Alternatives considered

### Drive sound-zone crossfades through `Mixer.SetVolume`

Calling `SetVolume` during zone crossfades would write transient fade values into `core.Storage`, corrupting the player's saved bus volume settings across restarts and triggering UI slider jitter. Keeping a separate in-memory `Mixer.zoneGains` map multiplied inside `Mixer.gain` and `Music.apply` keeps persisted player preferences untouched.

### Import `pkg/sound` directly into `pkg/scene3d`

Putting `SoundEmitter3D` inside `pkg/scene3d` would pull `pkg/sound` and `nsgo/audio` into any 3D geometry/scene-graph consumer that does not use audio. Defining only string attachment keys (`AttachmentSoundEmitter`, `AttachmentSoundZone`) in `pkg/scene3d` and building `SoundScene3D` in `pkg/sceneformat` (matching `scenemodel.AttachmentKey`) keeps `pkg/scene3d`'s dependency graph unchanged.

### Clamp Doppler ratio to `[0.25, 4.0]`

NSGo's `audio.Voice.Rate` and `audio.Playback.SetRate` clamp playback rates to `[0.5, 2.0]`. Matching `[MinDopplerRatio, MaxDopplerRatio]` to `[0.5, 2.0]` keeps `Playback2D.Rate()` / `Playback3D.Rate()` exact with the backend playback rate and avoids unexpected saturation differences between platforms.

## Consequences

- Games can author 2D and 3D ambient emitters and audio bus zones directly in scene YAML (via `components.sound`, `sound`, and `soundZone`) with deterministic distance culling, live pan, opt-in Doppler, distance low-pass filtering, and smooth zone crossfades.
- `pkg/sound` keeps zero `init()` hooks and zero breaking API changes (`apidiffcheck` clean), and `pkg/scene3d` adds no new package dependencies.
- Native NSGo playbacks apply live volume, pan, and Doppler rate directly, while per-playback distance low-pass filtering (`farCutoffHz`) and auxiliary reverb sends run through `SoftwareMixer` / `SoftwareVoice` until native per-voice DSP filters exist in NSGo.
