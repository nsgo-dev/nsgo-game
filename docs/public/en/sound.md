---
title: sound
description: Play effects and music through buses, with crossfades, positions and audio effects.
group: Core Concepts
order: 23
---

`game/sound` layers a persistent volume `Mixer`, voice-limited sound `Effect`s, crossfading `Music`, and automatic background muting on top of NSGo's `audio` package.

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)
```

All `Mixer`, `Effect` and `Music` methods run on the engine's goroutine, just like `audio`'s methods. From any other goroutine, dispatch through `cx.Post`. Ship audio files under `resources/` as **WAV**, **AAC (`.m4a`)** or **MP3**, or as **Ogg Vorbis**, **Ogg Opus**, **FLAC**, or extended **WAV** that `sound` decodes itself ([Streaming codecs](#streaming-codecs)).

## Mixer and persistent volumes

A `Mixer` holds one master volume and a volume for every group name your game uses (for example `"effects"`, `"music"` and `"ui"`). Every volume is in `[0, 1]` and defaults to `1`.

```go
mixer := sound.NewMixer(cx, "sound")
```

`NewMixer(cx, key)` stores values in `cx.Storage()` (`core.Storage`) under:

- `<key>.master`
- `<key>.group.<group>`

Volumes persist automatically across app launches. Passing values outside `[0, 1]` clamps them (and `NaN` resets to `1`). If storage is full, `SetMaster` and `SetVolume` return `*core.StorageFullError` and keep the previous volume.

`SetDefaultMaster` and `SetDefaultVolume(group, v)` set the volume a mixer has until the player sets one, such as a bus volume from the [project file](project.md). They keep nothing in storage, so a volume the player set wins; set them before the game reads volumes.

### Reactive settings UI

`Master()` and `Volume(group)` read from `core.Storage`, so calling them inside a reactive view function subscribes that view to volume changes automatically:

```go
core.Text{
	ContentFunc: func() string {
		return fmt.Sprintf("Music: %.0f%%", mixer.Volume("music")*100)
	},
}
```

### How volume changes take effect

- **Effects**: each playback uses `voice.Volume * mixer.Volume(group) * mixer.Master()`. A voice's own volume runs up to `4`, so a cue can stand out of its group; group and master volumes stay within `0`–`1`. Volume changes apply at once to effects already playing, through each playback's `audio.Playback`, and to those started afterwards. A playback whose group or master volume reaches `0` plays on in silence and is heard again when the volume comes back.
- **Music**: active tracks update live at `mixer.Volume(group) * mixer.Master()`, pausing when the effective gain reaches `0` and resuming from the same position when raised above `0`.

## Effect and voice limits

Short sounds (under 8 MiB encoded and 5 seconds decoded) are decoded into memory once with `audio.LoadSound`, then wrapped in a mixer `Effect`:

```go
var hit *sound.Effect
audio.LoadSound(cx, audio.Source{URI: "asset:sounds/hit.wav"}, func(s *audio.Sound, err error) {
	if err != nil {
		return
	}
	hit = mixer.Effect(s, "effects", 4)
})
```

The third argument (`limit`) caps how many overlapping playbacks of that sound may run at once (`0` means no per-effect cap, still bounded by the platform's 32 concurrent sound voices). This prevents rapid bursts — such as coins or footsteps — from starving every other sound.

- `Play(v audio.Voice) bool` starts a playback and reports whether it asked for one. It returns `false` when effective gain is `0` (including a voice with `Muted` set) or the app is in the background, and `true` otherwise, even where the playback ends at once because the backend could not start it. When `Limit` playbacks are still playing, it stops the oldest of them to make room, so the newest are heard; playbacks that end on their own free their place without stopping another, and one that never started leaves them playing. A backend that cannot address playbacks plays the voice as it started, outside the limit and later volume changes; every NSGo backend with audio can.
- `PlayHandle(v audio.Voice) *sound.Playback` (and `PlayHandleWith` with `PlayOptions`) starts a playback as `Play` does and returns a handle to that one playback: `Stop`, `SetVolume` and `SetRate` act on it alone, such as one looping fuse per bomb, while its volume still follows the group, master, pause and ducking. Where `Play` would return `false` the handle is already ended. `Cue.PlayHandle` does the same for the cue's next variant.
- `Stop()` stops every playback of that sound (and any other `*audio.Sound` sharing the same source).
- Close the underlying `*audio.Sound` when you no longer need it, or let `cx`'s scope disposal free it.

```go
if hit != nil {
	hit.Play(audio.Voice{Volume: 0.9, Rate: 1.05})
}
```

## Concurrency groups, priority, retrigger time, and ducking

Beyond a single `Effect.Limit`, `Mixer` supports named concurrency groups shared across multiple `Effect`s and `Cue`s, a global voice budget with cross-group priority stealing, minimum retrigger intervals, steal fade-outs, older-voice group ducking, and bus ducking:

```go
mixer.SetMaxVoices(28) // default: sound.DefaultMaxVoices (30, below the platform's 32)
mixer.SetConcurrencyGroup("impacts", sound.ConcurrencyGroup{
	Max:       4,
	Resolve:   sound.ResolveQuietest, // ResolveRefuse (default), ResolveOldest, ResolveFarthest, ResolveQuietest, ResolveLowestPriority
	Scope:     sound.ScopeGlobal,     // ScopeGlobal (default) or ScopeOwner
	Retrigger: 40 * time.Millisecond,
	StealFade: 30 * time.Millisecond,
	Duck:      sound.DuckEnvelope{Amount: 0.25, Attack: 20 * time.Millisecond, Release: 150 * time.Millisecond},
})
mixer.SetBusDucking(sound.BusDuckRule{
	Bus:     "music",
	By:      "dialogue",
	Amount:  0.4, // lowers music by 40% (to 0.6x) while dialogue plays
	Attack:  100 * time.Millisecond,
	Release: 500 * time.Millisecond,
})

hit.Concurrency = "impacts"
hit.Priority = 10
hit.PlayWith(audio.Voice{Volume: 0.9}, sound.PlayOptions{Owner: enemyID})
```

- **Shared concurrency groups**: set `Effect.Concurrency` (or `CueOptions.Concurrency` / `PlayOptions.Concurrency`) to assign many different sounds to one registered group. When `Max` active voices are already playing in the group, `Resolve` decides what happens: `ResolveRefuse` drops the new sound, `ResolveOldest` stops the oldest active voice, `ResolveFarthest` stops the farthest positional voice (or refuses if the new sound is farther), `ResolveQuietest` stops the quietest audible voice (or refuses if the new sound is quieter), and `ResolveLowestPriority` stops the lowest-priority voice (breaking ties by oldest, or refusing if the new sound has strictly lower priority).
- **Owner scope**: with `Scope: sound.ScopeOwner`, `Max`, `Retrigger`, and `Duck` apply independently per `PlayOptions.Owner` (any comparable value such as an entity ID, string, or pointer) through `Effect.PlayWith`, `PlayAtWith`, `PlayAt3DWith`, `Play3DWith`, and the matching `Cue` methods.
- **Retrigger time**: `Retrigger` rejects new starts in the group (or owner) arriving sooner than the cooldown after the last accepted start, without stopping voices already playing.
- **Steal fade-out**: when `StealFade > 0`, voices stolen by a concurrency group are removed from active voice counts immediately and smoothly ramped to silence over `StealFade` before stopping.
- **Group ducking**: `ConcurrencyGroup.Duck` lowers older active voices in the same concurrency scope as newer voices start (scaling each older voice by `(1 - Amount)^newer`), ramping in over `Attack` and recovering over `Release` automatically as newer voices finish.
- **Bus ducking**: `SetBusDucking` / `AddBusDucking` lowers `Bus` by `Amount` (in `[0, 1]`, where `0.4` yields `0.6x` gain and `1` silences while keeping `Music` playheads advancing) whenever any `Effect` or `Music` plays on bus `By` (or in concurrency group `By`), with smooth `Attack` and `Release` envelopes. Multiple rules targeting the same bus stack multiplicatively.
- **Global voice budget and priority**: `Mixer` caps total active voices at `MaxVoices()` (`DefaultMaxVoices`, `30`, by default) and steals the lowest-priority active voice across all groups (ties broken by oldest), refusing strictly lower-priority sounds so bursts of minor effects never cut important dialogue or player cues.
- **Project configuration and validation**: declare `audio.maxVoices`, `audio.concurrency`, and `audio.duck` in [`game.yaml`](project.md) and install them with `File.ConfigureMixer(mixer)`. `go tool game check` validates `concurrency:` names referenced by `*.sound.yaml` files against `game.yaml`.
- **Debug readout**: call `mixer.DebugSnapshot()` — or pass `Sound: mixer` to [`gamedebug.Options`](gamedebug.md) and [`mcp.Config`](mcp.md) (`game_sound_readout`) — to inspect active and fading voice counts, global budget, per-group counts and counters (`refused`, `stolen`, `retriggered`), and live bus duck gains.

## Bus effect chains

`mixer.SetGroupEffects(group, ...)` gives a group a DSP chain of bus effects, run in order, and `mixer.GroupEffects(group)` reads it back. The list is `sound.LowPass`, `sound.HighPass`, `sound.BandPass`, `sound.Notch`, `sound.PeakingEQ`, `sound.EQ`, `sound.LowShelf`, `sound.HighShelf`, `sound.Delay`, `sound.Reverb`, `sound.Convolution`, `sound.Chorus`, `sound.Phaser`, `sound.Distortion`, `sound.PitchShift`, `sound.Panner`, `sound.StereoWidth`, `sound.Binaural`, `sound.Compressor`, `sound.Limiter`, `sound.Gain` and `sound.Bitcrush`.
 A project's `game.yaml` `audio.buses` `effects` install the same chains through [`project.File.ConfigureMixer`](project.md).

The families split by what they do to a bus:

- **Filters** are 2nd-order RBJ biquads: `LowPass` and `HighPass` keep one side, `BandPass` and `Notch` work around one frequency, `PeakingEQ`, `LowShelf` and `HighShelf` change a band by dB, and `EQ` applies a list of bands in order (`EQBandPeaking`, `EQBandLowShelf` or `EQBandHighShelf`), so one entry shapes several frequencies. `Q` defaults to Butterworth when it is not positive.
- **Dynamics** are `Compressor` (threshold, ratio, attack and release), `SidechainCompressor` (the same detector keyed from another bus in `SoftwareMixer`), `Limiter` (a sample ceiling clipper) and `LookaheadLimiter` (a true-peak-safe 5ms lookahead limiter with exponential `releaseMs`).
- **Modulation and drive**: `Chorus` reads a wet copy from a delay sweeping around 20ms by `depthMs` at `rateHz`, `Phaser` sweeps four all-pass stages between 400 Hz and 1600 Hz with feedback and a dry/wet mix, `Distortion` drives a sample by dB and shapes it with `DistortionClip`, `DistortionTanh` or `DistortionFold`, and `PitchShift` retunes by semitones with overlapping 40ms Hann grains, so the duration and the timing of the buffer stay the same.
- **Rooms**: `Reverb` is a Freeverb-style comb and allpass reverb, so its rooms differ mostly in tail length. `Convolution(ir, wet)` reverberates with a recorded or baked impulse response instead, such as the per-room IR `kiln acoustics -ir` writes: `sound.LoadImpulseResponse(fsys, path)` or `DecodeImpulseResponse` reads a mono or stereo 8-, 16-, 24- or 32-bit PCM or 32- or 64-bit float WAV of up to 10 s. The IR is resampled to the mixer's rate and scaled to unit energy, and a stereo IR convolves each channel with its own side. Uniformly partitioned FFT convolution delays the wet signal by `ConvolutionPartitionFrames` (256 frames, 5.3 ms at 48 kHz) and keeps the cost of every block the same: through a 2 s stereo IR at 48 kHz, one 256-frame block takes 0.21 to 0.26 ms on one core of an Apple-silicon Mac Studio, 4 to 5% of the block's length (`BenchmarkConvolutionBlock`). Once a bus's input has been silent for longer than the IR, its tail has rung out and the blocks skip the transforms until sound returns.
- **Placement**: `Panner` moves a stereo signal between the channels with an equal-power law (`pan` -1 to 1, and a mono stream is unchanged), `StereoWidth` narrows a stereo signal to mono at 0 and widens it at 2, and `Binaural` spatializes a stereo signal at a fixed azimuth (`-180..180°`) and elevation (`-90..90°`) using the built-in pure-Go HRTF dataset.

Every built-in effect implements both `BusEffect` (stateless in-place `ProcessSamples`, returning samples unchanged for unusable parameters such as NaN) and `StatefulBusEffect` (zero-allocation per-block `EffectInstance.Process` for `SoftwareMixer`).

The chain applies where a source is still in memory before it reaches the player:

- `Music.Play(src, fade)` (and `PlayLooped`, `PlaySections`, `PlayWithIntro`) runs src through the music's group chain when src holds in-memory 16-bit PCM WAV or Ogg Vorbis data, and plays the result.
- `mixer.LoadEffect(src, group, limit, done)` loads src through its group chain the same way, then wraps it as `mixer.Effect` does. The effect owns the sound it loaded, which no caller holds, so call the effect's `Close` when done with it to let that sound go.
- `mixer.ProcessSource(group, src)` exposes the same processing on its own; the editor's bus audition uses it.

Any other source — a URI, or in-memory MP3, AAC or non-PCM WAV data — cannot be processed this way and plays without the chain, with one log line per group saying its effects were skipped for it. `mixer.Effect(s, group, limit)` on an already decoded `*audio.Sound` plays without the chain too: it applies at load time, so load through `LoadEffect` to hear it. Processing whole buffers as they load is the interim pipeline; live effects on every playing voice, covering every format, are a planned follow-up.

## Positional effects in 2D

A `Listener2D` hears effects placed in the world from where the 2D camera looks: an effect to the left of the camera plays panned left, one to the right panned right, and both play quieter the further they are.

```go
listener := sound.Listener2D{
	Position: math2d.V2(cam.X, cam.Y),
	Rotation: cam.Rotation,
	Near:     64,  // full volume up to 64 world units away
	Far:      640, // silent from 640 away
	Rolloff:  sound.RolloffInverse,
}
hit.PlayAt(listener, math2d.V2(enemy.X, enemy.Y), audio.Voice{Volume: 0.9})
```

- `Position` and `Rotation` follow the camera, such as `tilemap.Camera`'s `X`, `Y` and `Rotation`, so left and right are the view's even when the camera turns. Distances are in world units; the camera's zoom does not change them.
- `Gain(pos)` is `1` within `Near`, `0` at `Far` and beyond (default `FarMode: sound.FarModeCull`), and falls between them by `Rolloff`: `RolloffLinear` (the default) in a straight line, `RolloffInverse` shaped by `RolloffFactor` (default `1`) rescaled to reach `0` at `Far`, and `RolloffExponential` shaped by `RolloffFactor` (default `2`) rescaled to reach `0` at `Far`. Setting `FarMode: sound.FarModeClamp` on `Listener2D` or `Spatial2DOptions` clamps distance at `Far` instead so sources beyond `Far` keep playing at the unrescaled attenuation reached at `Far`. A `Far` that is not greater than `Near`, infinite or `NaN` turns attenuation off.
- `Pan(pos)` is the effect's offset across the view divided by `PanWidth`, clamped to `[-1, 1]` and multiplied by `PanningStrength` in `[0, 1]` (default `1`; set `HasPanningStrength: true, PanningStrength: 0` for centered mono panning, or a fraction such as `0.5` to prevent harsh hard-panning on off-screen sounds). A `PanWidth` of `0` takes `Far`. An effect straight above or below the camera plays centered.
- `Spatialize(pos, opts)` / `Spatialize2D` and `VoiceWithOptions(pos, v, opts)` evaluate per-source `Spatial2DOptions` overrides (`Near`, `Far`, `Rolloff`, `RolloffFactor`, `PanWidth`, `PanningStrength`) and 2D directional cones (`SourceForward`, `InnerConeAngle`, `OuterConeAngle`, `OuterGain`).
- `PlayAt(l, pos, v)` plays a fire-and-forget voice with `v.Volume * l.Gain(pos)` and `v.Pan` replaced by `l.Pan(pos)`. It returns `false` and plays nothing beyond `Far`, so silent effects never take a voice or count against `Limit`.
- `Play2D(l, pos, v)` (and `Play2DWith` / `Play2DOptions`) returns a live `*Playback2D` handle whose position (`SetPosition`), velocity (`SetVelocity`), spatial options (`SetOptions`), Doppler flag (`SetDoppler`), distance low-pass cutoff (`SetFarCutoffHz`), and 2D occlusion (`SetOcclusion(factor, cutoffHz)`) can be updated while playing. Calling `Mixer.SetListener2D(l)` refreshes every active `Playback2D`'s volume, live stereo pan (`audio.Playback.SetPan`), Doppler rate, and effective low-pass cutoff (`min` positive cutoff across distance and occlusion) immediately on software-mixed voices.
- `Cue.PlayAt(l, pos)` and `Cue.Play2D(l, pos)` pick the cue's next variant and play it at `pos` with its variant volume and pitch.
- `Voice(pos, v)` returns the voice `PlayAt` would play with, for playing an `audio.Sound` directly. Where the effect is silent it sets `Muted`, since `audio` plays a volume of `0` at full volume.
- The camera's rotation only turns the pan; distance ignores it, and an infinite or `NaN` `Rotation` counts as `0`.

## Positional effects in 3D

`Listener3D` hears effects placed in a right-handed Y-up 3D world (`+X` right, `+Y` up, `-Z` forward — matching `math3d` and `scene3d.Camera`). Because `sound.Vec3` shares the exact field layout of `math3d.Vec3`, convert camera vectors directly with `sound.Vec3(...)`:

```go
listener := sound.Listener3D{
	Position: sound.Vec3(cam.Pos),
	Velocity: sound.Vec3(camVel),
	Forward:  sound.Vec3(cam.Forward()),
	Up:       sound.Vec3(cam.Up()),
	Near:     2,
	Far:      40,
	Rolloff:  sound.RolloffInverse,
}
mixer.SetListener3D(listener)

// Fire-and-forget 3D effect (mirrors Effect.PlayAt):
hit.PlayAt3D(listener, sound.Vec3(enemyPos), audio.Voice{Volume: 0.9})

// Live 3D playback with live pan, Doppler pitch shift, and distance low-pass:
engine := loopSFX.Play3D(sound.Vec3(shipPos), audio.Voice{Loop: true}, sound.Spatial3DOptions{
	Doppler:     true,
	Velocity:    sound.Vec3(shipVel),
	FarCutoffHz: 800,
})
engine.SetPosition(sound.Vec3(nextShipPos))
engine.SetVelocity(sound.Vec3(nextShipVel))
```

- **Distance attenuation**: `Gain(pos)` is `1` within `Near`, `0` at `Far` and beyond (default `FarMode: sound.FarModeCull`), and falls between them by `Rolloff` (`RolloffLinear`, `RolloffInverse`, or `RolloffExponential`, shaped by optional `RolloffFactor`). Setting `FarMode: sound.FarModeClamp` on `Listener3D` or `Spatial3DOptions` clamps distance at `Far` instead so sources beyond `Far` stay audible at the unrescaled attenuation reached at `Far`. A `Far` not greater than `Near`, infinite, or `NaN` turns distance attenuation off.
- **Rear head-shadow attenuation**: sounds behind the listener (`dot(dir, forward) < 0`) interpolate linearly from `1` at the lateral plane down to `RearGain` directly behind (`DefaultRearGain`, `0.7`, when `RearGain` is zero, negative, or `NaN`; set `RearGain: 1` to disable). An effect behind the camera is therefore quieter than an equidistant effect in front while remaining panned to its left or right side.
- **Live stereo pan**: `Pan(pos)` projects the unit direction from the listener to the source onto the listener's right axis (`dot(dir, right)`), clamped to `[-1, 1]`. Sounds at the listener, directly ahead, directly behind, directly overhead/underfoot, or with `NaN` coordinates play centered (`0`). Set a positive finite `PanWidth` to use linear lateral-offset panning like `Listener2D`. Moving either the listener (`Mixer.SetListener3D`) or the source (`Playback3D.SetPosition` / `SetOptions`) updates both volume and stereo pan live through `audio.Playback.SetVolume` and `audio.Playback.SetPan`.
- **Opt-in Doppler pitch shift**: set `Doppler: true` on `Spatial3DOptions` / `Spatial2DOptions` (or `doppler: true` in a `.sound.yaml` resource) and supply `Listener3D.Velocity` / `Playback3D.SetVelocity` (or 2D equivalents). The Doppler pitch ratio `(c + k*vL) / (c + k*vS)` uses `SpeedOfSound` (default `DefaultSpeedOfSound`, `343`) and `DopplerScale` (default `1`), clamped safely to `[MinDopplerRatio, MaxDopplerRatio]` (`[0.5, 2.0]`) and guarded against `NaN`, infinities, zero distance, and supersonic approaching speeds, while the final voice rate (base rate times Doppler ratio) is clamped to `audio.Voice.Rate`'s `[0.25, 4.0]` bounds. When `Doppler` is `false`, velocity changes never alter playback rate.
- **Distance low-pass (`farCutoffHz`)**: set `FarCutoffHz` on `Spatial3DOptions` / `Spatial2DOptions` (or `spatial.farCutoffHz` in `.sound.yaml`) to compute a logarithmically interpolated low-pass cutoff between `Near` (bypassed, `0`) and `Far` (`farCutoffHz`) via `DistanceCutoffHz` and `Playback3D.CutoffHz()` / `Playback2D.CutoffHz()`. On real-time software-mixed voices (`NewRealtimeMixer` / `Mixer.EnableSoftwareOutput`), `Mixer.SetListener3D`, `Playback3D.SetPosition`, and `Playback3D.SetOptions` apply this cutoff live in real time; on hardware `audio.Playback` voices (which have no per-voice filter), route PCM through `SoftwareMixer.NewVoice()` / `SoftwareVoice.SetCutoffHz` and `SoftwareMixer.MixVoice` for click-free, zero-allocation distance filtering.
- **Directional source cones & overrides**: pass `Spatial3DOptions` to `Listener3D.Spatialize`, `Spatialize3D`, `Listener3D.VoiceWithOptions`, `Effect.Play3D`, or `Cue.Play3D` to add a directional emission cone (`SourceForward`, `InnerConeAngle`, `OuterConeAngle`, `OuterGain`), per-source `PanningModel` (`PanningEqualPower` zero value inheriting `Listener3D.SpatialMode` / `Mixer.SpatialMode`, or `PanningHRTF` to opt a single source into HRTF), or per-source `Near`/`Far`/`Rolloff`/`RolloffFactor` overrides.
- **Binaural HRTF & headphone mode**: set `SpatialMode: sound.SpatialModeHRTF` on `Listener3D`, set `PanningModel: sound.PanningHRTF` on `Spatial3DOptions` or `SoftwareVoice.SetPanningModel` (`PanningEqualPower` on `SoftwareVoice` selects equal-power stereo directly), or call `Mixer.SetHeadphoneMode(true)` / `Mixer.SetSpatialMode(sound.SpatialModeHRTF)` (and the matching methods on `SoftwareMixer` and `SoftwareVoice`, or stand-alone `BinauralVoice` with `DefaultHRTFDataset` / `NewHRTFDataset`) to render software-mixed 3D voices with Woodworth-Schlosberg fractional-delay ITD, frequency-dependent head-shadow ILD, front/back pinna shading, elevation cues, and click-free filter crossfading (`testing.AllocsPerRun == 0`). When HRTF actively processes a software voice, the flat `DefaultRearGain` multiplier is skipped because the HRIR models rear attenuation directly; hardware playback and mono mode keep `DefaultRearGain`.
- **3D acoustic occlusion, portals, and early reflections**: create an `AcousticEngine` backed by `acoustics3d.NewPhysics3DOccluder(world, layerMask, materialLookup)` (`pkg/sound/acoustics3d`) or a custom `AcousticOccluder`, register `Zone`s and `AcousticPortal` doorway apertures (`SetPortalOpenness`), install it on `Mixer.SetAcoustics`, and advance it each frame with `Mixer.StepAcoustics(dt)` (or `SoundScene3D.EnablePhysicsAcoustics` for scene-authored `soundPortal`, `acousticMaterial`, `soundZone.absorption`, and `soundZone.earlyReflections` fields). Solid walls smoothly attenuate direct gain and low-pass `CutoffHz` according to `AcousticMaterial` with configurable `SampleRays`, `SourceRadius`, `UpdateInterval`, and round-robin `RaycastBudget`; same-room obstacles apply obstruction while preserving wet reverb sends; open `AcousticPortal`s route behind-wall sources through the shortest open doorway path and shift apparent 3D pan toward the opening; and `EarlyReflectionBank` / `EarlyReflections` renders 4–8 lock-free, zero-allocation filtered delay taps driven by nearby ray hits or `Zone` shoebox dimensions.
- **Pose helpers & cues**: `Listener3D.SetPose(pos, forward, up)`, `Listener3D.LookAt(target, up)`, and `Listener3D.Direction(pos)` update orientation and inspect listener-relative azimuth/elevation (`Spatial3D.AzimuthDeg`, `Spatial3D.ElevationDeg`). `Cue.PlayAt3D` and `Cue.Play3D` position randomized sound cues in 3D.

## Sound zones

`sound.Zone` defines a 2D or 3D spatial region (`RectZone`, `CircleZone`, `BoxZone`, `SphereZone`, or a custom `ZoneShape`) that activates a mixer bus and/or drives an auxiliary reverb send on a `SoftwareMixer` while the listener is inside it, fading smoothly over `Fade` on enter and exit:

```go
zones := mixer.SetZones("outdoor",
	sound.Zone{
		Name:       "cave",
		Shape:      sound.BoxZone{Min: sound.V3(10, -5, -5), Max: sound.V3(30, 5, 5)},
		Bus:        "cave",
		ReverbSend: 0.8,                  // auxiliary send level in [0, 1]
		Fade:       500 * time.Millisecond,
		Priority:   1,
	},
)

// Each frame:
activeBus := mixer.StepZones3D(sound.Vec3(cam.Pos), dt)
zones.ApplySoftware(swMixer, "cave") // smoothly ramps cave -> reverb send amount
```

- **Non-destructive bus crossfading**: `Mixer.SetZones`, `StepZones2D`, `StepZones3D`, and `ZoneRouter.ApplyMixer` crossfade active zone buses via transient gain multipliers without overwriting persisted player volumes in `core.Storage`.
- **Auxiliary reverb sends**: `SoftwareMixer.SetBusSend(bus, sendBus, amount)` routes post-effect audio from `bus` into `sendBus` (default `DefaultReverbSendBus`, `"reverb"`), skipping self-sends to prevent feedback loops. `ZoneRouter.ApplySoftware` updates send amounts smoothly over each zone's `Fade` duration.
- **One convolution bus per room**: give each room's zone its own `SendBus` and put a `Convolution` of that room's IR on it, so walking from one room into another fades one room's send out and the next one's in, while the first room's tail rings out. The real-time `Mixer` ramps every changed send across one render block, so a send that moves with a zone's fade does not click.
- **Overlapping zones and safety**: when multiple zones contain the listener, higher `Priority` wins (ties break by registration order). Stepping is deterministic on fixed `dt` and treats `NaN` listener coordinates as outside every zone.

## Mono audio and left/right balance

Players with hearing in one ear can miss sounds panned to the other side. `Mixer` supports mono voice panning and a stereo left/right balance offset across every effect it plays (`Effect.Play`, `Effect.PlayAt`, `Effect.PlayAt3D`, `Effect.Play3D`, and `Cue` variants):

```go
mixer.SetMono(true)      // center every voice to pan 0, keeping distance/rear/cone attenuation
mixer.FollowSystemMono() // return to following the platform's mono audio switch
mixer.SetBalance(-0.3)   // shift stereo panning left by 0.3 when mono is off (clamped to [-1, 1])
```

- **Mono mode**: when `mixer.Mono()` is `true`, every voice the mixer starts or updates uses pan `0` while keeping distance, rear head-shadow, and source-cone attenuation unchanged, and binaural HRTF processing (`BinauralVoice`, `SoftwareVoice`, `SoftwareMixer`, and `Mixer`) is cleanly bypassed with smooth crossfading so summing to mono never introduces comb-filtering coloration. `Mixer` also forwards mono toggles to `audio.SetMonoOutput`. `Listener2D.Pan`, `Listener3D.Pan`, and `Playback3D.Pan()` still report the listener's geometric direction, so directional captions (`a11y.CaptionTrack.ShowSFXAt`) keep the direction the sound would have had.
- **Left/right balance**: `SetBalance(float32)` sets an offset in `[-1, 1]` (`-1` full left, `0` centered, `+1` full right; out-of-range values clamp and `NaN` resets to `0`). When mono is off, each voice adds `Balance()` to its pan and clamps to `[-1, 1]`. While mono is on, every voice plays at pan `0` and the configured balance is retained for when mono is turned off.
- **Platform switch and settings**: `NewMixer` follows the platform's mono audio switch until `SetMono` is called, and `FollowSystemMono()` restores follow-system mode. Persist mono, balance, and headphone HRTF preferences in `save.AudioSettings` (`Mono *bool`, `nil` to follow system; `Balance float64` in `[-1, 1]`; `HeadphoneMode bool`), which `save.Apply` applies to `SettingsTargets.Sound` and `gameui.SettingsMenu`'s Audio tab exposes as **Mono Audio** and **Balance** rows.
- **Stereo assets**: while mono is on, the mixer also turns on `audio.SetMonoOutput`, which mixes stereo audio files (such as stereo music or ambience tracks) down to mono; it turns it off again only if it turned it on.

## Music and crossfades

`mixer.Music(group)` plays streaming tracks through `audio.Player`, one active track at a time, with smooth crossfades:

```go
music := mixer.Music("music")
music.Loop = true
music.Play(audio.Source{URI: "asset:music/overworld.m4a"}, 2*time.Second)
```

- `Loop`: when `true`, tracks started by subsequent `Play` calls loop at their end.
- `Play(src, fade)`: starts the new track at once, muted, and fades it in over `fade` while fading all currently playing tracks out on display frames (`core.Scope.Animate`), closing faded-out players once they reach silence. When `fade <= 0`, it switches immediately. Starting another `Play` mid-crossfade smoothly fades out the incoming track from its current level.
- `Stop(fade)`: fades active music out over `fade` and closes its players (`fade <= 0` stops immediately).
- A `src` holding in-memory 16-bit PCM WAV or Ogg Vorbis data is processed through the group's [bus effect chain](#bus-effect-chains) before playing; any other source plays as it is.

### Intro and loop music

Most game music plays an intro once and then loops the main body indefinitely.

**Recommended: single file with `PlayLooped`**

Keep intro and loop in one audio file and pass the loop point's timestamp to `PlayLooped(src, loopStart, fade)`:

```go
music.PlayLooped(
	audio.Source{URI: "asset:music/boss.m4a"},
	12*time.Second, // intro plays 0s..12s once, then 12s..end repeats
	time.Second,
)
```

`PlayLooped` creates a single `audio.Player` with `audio.PlayerOptions.LoopStart`, so the loop return runs inside the native player with no handoff gap or click across platforms. It always loops regardless of `music.Loop` (without changing `music.Loop` for later `Play` calls), crossfades and pauses like `Play`, processes in-memory 16-bit PCM WAV and Ogg Vorbis sources through the group's bus effect chain, loops the full track when `loopStart <= 0` (or `>= duration`), and stops the music over `fade` if `src` is empty.

When the loop is authored into the file, such as the `loop` of a sound's import settings, which `game assets` writes into the WAV's `smpl` chunk, play it with `PlayAuthoredLoop(src, fade)` and keep the loop point out of code. It reads the first forward loop of the in-memory WAV's `smpl` chunk (`sound.WAVLoop` returns it as times), plays without the frames after a loop end that comes before the end of the file, and loops the whole track when `src` has no such loop. AAC and MP3 files carry no loop points, so for them `game assets` records the loop in the generated asset manifest, and `PlayAuthoredLoop` finds it for a source given by URI or by the manifest's embedded bytes, as an interactive clip without a region of its own does; `sound.AuthoredLoop(path)` returns it. A WAV given by URI loops whole, since its bytes are not read:

```go
music.PlayAuthoredLoop(audio.Source{Data: bossWAV}, time.Second)
```

An AAC or MP3 file ends in padding its encoder adds, so looping at the file's end leaves a short silence at every pass. `PlayLoopedRange(src, loopStart, loopEnd, fade)` returns to `loopStart` at `loopEnd`, the musical end, through `audio.PlayerOptions.LoopEnd`; a `loopEnd <= 0`, at or before the loop start, or at or past the track's end loops at the track's end as `PlayLooped` does.

**Split files with `PlaySections` / `PlayWithIntro`**

When intro and loop arrive as two separate files that cannot be combined into one asset, use `PlaySections(intro, loop, fade)` or `PlayWithIntro(sound.SectionedTrack{Intro, Loop}, fade)`:

```go
music.PlayWithIntro(sound.SectionedTrack{
	Intro: audio.Source{URI: "asset:music/boss_intro.m4a"},
	Loop:  audio.Source{URI: "asset:music/boss_loop.m4a"},
}, time.Second)
```

- `PlaySections` plays `intro` once without looping, preloads `loop` with looping enabled, and schedules `loop` slightly ahead of `intro`'s reported duration using `OnProgress` (falling back to `OnEnd` when duration is unknown) while letting `intro` finish its remaining samples.
- Stopping or starting another track during the intro cancels `loop` so it never plays.
- If `intro` is empty, `loop` plays directly with looping enabled; if `loop` is empty, `intro` plays once without looping; if both are empty, `PlaySections` stops the music over `fade`.
- Because two-file playback coordinates two separate `audio.Player` instances across engine turns, it may still leave a slight seam or overlap under load or on the web. Prefer a single file with `PlayLooped` whenever you control the asset.

### Web autoplay and gesture unlock

On the web, browsers refuse audio playback (`audio.NotAllowed`) until the page has received a user gesture. You can still call `music.Play` (or `PlayLooped` / `PlaySections`) during setup as on native targets:

- When a music player fails with `audio.NotAllowed`, the track stays current at position `0` with its group volume, crossfade level, loop settings and any armed intro handoff intact, and `music.Blocked()` reports `true`. Other failures (such as a decode error) still end the track.
- The mixer calls `Unblock()` itself as soon as the platform allows audio (`audio.OnAllowed`). Assign `actions.Mixer = mixer` on [`input.Actions`](input.md) as well so a press, touch or key press retries after an interruption, and call `mixer.Unblock()` from any standalone press handler (such as a HUD button) that does not route through `input.Actions`.
- `music.Blocked()` is reactive, so reading it inside a view lets you show a "Tap for sound" hint that disappears as soon as playback unblocks:

```go
core.Show{
	When: music.Blocked,
	Then: func(*core.Scope) core.Node {
		return core.Text{Content: "Tap for sound"}
	},
}
```

## Pausing with the game

`mixer.SetPaused(true)` pauses gameplay audio when a pause menu opens, and `mixer.SetPaused(false)` resumes it when the menu closes:

- **Gameplay groups** (any group not marked exempt): playing `Effect`s are silenced through their `audio.Playback` without stopping, new `Effect.Play` calls return `false`, and `Music` pauses at its current position. On resume, effects still playing return to their volume and music continues from where it paused. Because NSGo v0.3.0's `audio.Playback` provides volume, rate and stop controls without a playhead pause command, short one-shot effects finish silently if the pause lasts longer than their remaining duration, while looping effects and `Music` (`audio.Player`) resume right where they left off.
- **Exempt groups**: call `mixer.SetPauseExempt("ui", true)` so pause-menu clicks or menu music keep playing while `mixer.Paused()` is `true`. `mixer.PauseExempt(group)` reports whether a group is exempt, and toggling exemption while paused applies immediately.
- **Loop sync**: pair `mixer.SetPaused` with [`gameloop.Loop.OnPause`](loop.md#pausing-and-syncing-subsystems) so gameplay sounds pause and resume automatically whenever `loop.SetPaused` or `loop.Paused` changes:

```go
mixer.SetPauseExempt("ui", true)
loop := &gameloop.Loop{
	Rate:    60,
	OnPause: mixer.SetPaused,
	Update:  stepWorld,
	Draw:    renderWorld,
}
loop.Run(cx)
```

## Background muting

`NewMixer` watches `cx.Env().Lifecycle()` on the same condition as `gameloop.Loop.Run`, so backgrounding pauses and resumes audio in sync with the loop:

- When the app enters **`core.LifecycleBackground`** (minimized, hidden or covered on desktop; backgrounded on iOS or Android), the mixer silences every playing effect (including pause-exempt groups such as `"ui"`), drops new `Effect.Play` calls, and pauses all music.
- When the window returns to **`core.LifecycleActive`** or **`core.LifecycleInactive`** (visible, even unfocused on desktop), pause-exempt groups resume at once, while gameplay groups resume only if `mixer.Paused()` is `false` — returning from the background while the pause menu is still open keeps gameplay sounds silenced and gameplay music paused at its position until the menu closes.

## Suspending for a cutscene

`mixer.Suspend()` silences the mixer the same way the background does, until the `resume` function it returns is called: effects playing are silenced, new `Effect.Play` calls play nothing, and music pauses and later plays on from where it stopped. Holds nest, so the mixer plays again only once every `Suspend` has been resumed; calling one `resume` twice does nothing. `mixer.Suspended()` reports whether a hold is left.

```go
resume := mixer.Suspend()
// ... something else has the speakers ...
resume()
```

[cutscene](cutscene.md)'s `Player` suspends the mixer while a video plays.

## Streaming codecs

`sound` includes pure-Go, zero-cgo streaming decoders implementing `AudioStream` (interoperable with `nsgo/audio/sequence.Reader`): `NewWAVStream` (8/16/24/32-bit integer PCM and 32-bit IEEE float, including `WAVE_FORMAT_EXTENSIBLE`), `NewFLACStream`, `NewOpusStream` (Ogg Opus at 48 kHz with pre-skip, output gain, and granule trimming), and `NewOggStream` (Ogg Vorbis). `OpenStream` sniffs the container header automatically; `DecodeWAV`, `DecodePCM`, `DecodeFLAC`, `DecodeOpus`, `DecodeOgg`, and `DecodeAudio` decode whole buffers.

- **Bounded-memory `StreamTrack` & anti-aliased resampling**: `NewStreamTrack` wraps any `AudioStream` with a configurable 16–64 KiB lookahead ring buffer, a Blackman-Harris windowed-sinc resampler that attenuates Nyquist aliases during downsampling, and sample-accurate `LoopStart`/`LoopEnd` wrap-around.
- **Sample-locked multi-stem streaming**: `NewMultiStemStream` advances multiple `AudioStream`s on one sample clock with lock-free per-stem `SetStemVolume` smoothing and atomic `SeekFrame`. Use `Music.PlayStream` / `PlayStreamLooped` / `PlayStems` or `InteractiveOptions.OpenStream` (with `EnableSoftwareOutput`) to stream long layered adaptive music in bounded RAM without falling back to `audio.Player`.
- **Fallback**: without software output, in-memory Ogg Vorbis, Ogg Opus, and FLAC data in `audio.Source.Data` are transcoded to 16-bit WAV for the platform player and run through the group's bus effect chain. Playback folds more than two channels to stereo. `go tool game audio` and `game assets` accept `.ogg` input too.
- **Leaving decoders out**: every app that uses `Mixer` links the FLAC, Ogg Opus and Ogg Vorbis decoders, about 490 KB of a Brotli-compressed web build. One that does not ship a format drops its decoder with the build tag `nsgo_noflac`, `nsgo_noopus` or `nsgo_novorbis`, as in `release_tags: [release, nsgo_noflac, nsgo_noopus, nsgo_novorbis]` under `build` in `nsgo.yaml`. A source in a format left out then goes to the platform decoder unchanged, so it still plays where the platform reads it, and `OpenStream`, `NewFLACStream`, `NewOpusStream`, `NewOggStream` and the `Decode` functions return an error wrapping `ErrUnsupportedFormat` and `audio.NotSupported`.

## Testing with nsgotest

Enable virtual audio in `nsgotest` with `nsgotest.Environment(core.Environment{Audio: true})` and configure decoded durations on `app.AudioDurations` to test voice limits, crossfades, persistence and background muting deterministically:

```go
package mygame_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestMixerCrossfadeAndMute(t *testing.T) {
	var mixer *sound.Mixer
	var music *sound.Music

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "sound")
		music = mixer.Music("music")
		music.Loop = true
		return core.View{}
	},
		nsgotest.Environment(core.Environment{Audio: true}),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{
				"asset:a.m4a": time.Minute,
				"asset:b.m4a": time.Minute,
			}
		},
	)

	mixer.SetVolume("music", 0.5)
	music.Play(audio.Source{URI: "asset:a.m4a"}, 0)
	music.Play(audio.Source{URI: "asset:b.m4a"}, time.Second)
	app.Advance(1100 * time.Millisecond)

	if !app.Players[0].Closed || !app.Players[1].Playing {
		t.Fatalf("expected track A closed and track B playing")
	}

	app.SetEnvironment(core.Environment{Audio: true, Lifecycle: core.LifecycleBackground})
	app.Settle()
	if app.Players[1].Playing {
		t.Fatal("expected music paused in background")
	}
}
```

## Captions for positional sounds

Attach `sound.Caption` (`Key` into an `l10n` table or literal fallback, `Kind`: `sound.CaptionSFX`, `sound.CaptionImportant`, `sound.CaptionMusic`, or `sound.CaptionChatter`, and `MinInterval`) to an `Effect.Caption`, `CueOptions.Caption` / `Cue.SetCaption`, or `caption:` in a `*.sound.yaml` resource (`resource.Sound.Caption`), then connect the mixer once with `a11y.BindSoundCaptions` (which installs `Mixer.SetCaptionHandler`):

```go
_, unbind := a11y.BindSoundCaptions(mixer, captions, a11y.SoundCaptionOptions{
	Localizer: localizer,
})
defer unbind()

door.Caption = sound.Caption{
	Key:         "sfx.door_creak",
	Kind:        sound.CaptionSFX,
	MinInterval: 300 * time.Millisecond,
}
```

Every `PlayAt`, `PlayAt3D`, `Play3D` (and their `With` and `Cue` forms) reports a `sound.CaptionEvent` carrying the pre-mono stereo `Pan`, 3D `Front` (`Spatial3D.Front`, `+1` ahead to `-1` behind), screen-space bearing `Angle`, and audible `Loudness` so `CaptionsView` and `SoundIndicatorView` match what the listener hears. Plain `Play` also reports captioned effects with `Positional: false` and `Pan: 0`.

For a per-effect callback without a mixer-wide handler, `Effect.SetCaption(label, callback)` calls `callback` with `label` and the listener pan on positional plays (`PlayAt`, `PlayAt3D`, `Play3D`, and their `With` and `Cue` forms) and pairs directly with `a11y.CaptionEmitter.Emit`:

```go
emitter := a11y.NewCaptionEmitter(captions)
door.SetCaption("Door creaks", func(label string, pan float32) {
	emitter.Emit(label, a11y.CaptionSFX, pan, 0)
})
```

Animation resources can now carry timed `sounds` and nested `clips` keys, while events may include scalar `args` for gameplay callbacks.

### Scene emitters and zones

Scene objects can reference a `sound` resource with autoplay, looping, distance culling, far-cutoff filtering and Doppler intent. A `soundZone` record names the bus and fade/reverb-send values for listener transitions.

### Sound resources

`resource.Sound` files (`*.sound.yaml`) define bus, voice limit, deterministic variant mode, pitch and volume ranges, weighted source clips, optional 3D attenuation, and an optional `caption` (`key`, `kind: sfx | important | music | chatter`, `minInterval`) convertible to `sound.Caption` via `SoundCaption.SoundCaption()`. `animclip` sound keys and scene sound emitters apply that caption themselves; a caption set on the played `Effect` or `Cue` takes precedence.

`limit` caps the voices of the whole sound, all variants together: with that many playing, the next stops the oldest. `mode` is `randomNoRepeat` (the default), `random` or `sequential`, and `seed` fixes the variant, pitch and volume sequence; without it, each cue built from the file plays a sequence of its own. `Sound.LoadCue(mixer, open, seed, done)` loads every variant through `mixer.LoadEffect` into the sound's bus (`effects` when unset) and hands `done` the cue, which owns the effects until its `Close`. `Sound.NewCue(seed)` builds the same cue without loading, for callers that load variants themselves and attach each with `Cue.SetEffect`, as animation clip sound keys do. In Go, `CueOptions.Limit` sets the same shared limit on any cue, `Cue.JoinLimit` counts another effect towards it, and `CueOptions.Sequential` picks clips in order; each effect's own `Limit` still applies.

### Adaptive music resources

`resource.Music` files (`*.music.yaml`) define an adaptive piece's `bpm`, `beatsPerBar`, named `clips` (each with either a single `source` or synchronized `stems`, optional `loop`, and optional `next`), a `transitions` table (`from`, `to`, `at: immediate | beat | bar | clipEnd`, `enter: start | sameTime | sameBar`, `fadeOut`, `fadeIn`, and optional filler stinger `via`), `stingers` played over the music (`clip`, `at: immediate | beat | bar`), and an optional `playlist` (`order: linear | sequential | shuffle`, `crossfade`, `seed`). Sources and stems are project-relative paths validated by `resource.Parse`, checked for existence by `game check`, and rewritten in place by `game mv` and `game index`.

Pass a loaded `*resource.Music` (or a `sound.MusicPiece`) directly to `Mixer.Interactive` or `Mixer.InteractiveWith`:

```go
func startAdaptiveMusic(mixer *sound.Mixer, lib *resource.Library) (*sound.InteractiveMusic, error) {
	piece, err := lib.Music("music/level1.music.yaml")
	if err != nil {
		return nil, err
	}
	im := mixer.Interactive("music", piece)
	if err := im.Play("explore"); err != nil {
		return nil, err
	}
	im.SetStemVolume("combat", 1, 0) // mute lead stem until intensity rises
	im.OnBeat(func(beat int) {
		_ = beat
	})
	_ = im.SwitchTo("combat") // waits for the next bar (playing any configured via stinger once)
	return im, nil
}
```

Where `audio.CanSchedule` is true and clip sources fit within the engine's `audio.SoundLimits`, `InteractiveMusic` schedules switches, `via` stingers, and lockstep stems on `audio.Now` with `audio.Voice.StartAt` so transitions land on the exact beat/bar and every stem starts on the same sample time. Where `audio.CanSchedule` is false (or a long track exceeds `SoundLimits`), playback falls back seamlessly to `audio.Player` on the nearest engine frame and participates in `Blocked()` / `Mixer.Unblock()`. Use `FadeStemVolume` to crossfade individual stems smoothly, `PlayPlaylist` / `SetPlaylistSeed` for deterministic sequential or seeded-shuffle playlists with crossfade (no immediate repeats across cycles), and `SetTiming` (or `InteractiveOptions.Timing`) to supply a variable-tempo/variable-meter `*rhythm.Timing`. See [`examples/adaptivemusic`](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/adaptivemusic) for a runnable scene switching exploration and combat music.

A clip with `loop: true` can repeat a region: with `loopStart` and `loopEnd` (seconds; `loopEnd` defaults to the clip's end), the first pass plays from the clip's start to `loopEnd` and every later one from `loopStart`, so an intro is heard once without a clip of its own. Every stem gets the same region. Without either field, a clip whose first source is an in-memory WAV with an authored loop repeats that loop, as `PlayAuthoredLoop` does. `Beat` and `Bar` count on through the loop, while `at: beat | bar | clipEnd` and `enter: sameTime | sameBar` follow the position inside the region.

A transition's `enter` (`MusicTransition.Enter`) says where the destination starts: `start` (the default) from its beginning, `sameTime` at the position the outgoing clip has reached modulo the destination's length, and `sameBar` at the same bar modulo the destination's whole bars, on the whole beat reached within it, so intensity levels that share a bar grid continue the phrase instead of restarting it. Through `via`, the position keeps running under the filler. `audio.Voice` cannot start a sound partway, so a destination entered anywhere but its start plays through `audio.Player`, every stem seeked to the same position and started together on the nearest engine frame; one that lands on its loop point is still scheduled on the exact sample.

`Stinger(clip, at)` plays a non-looping clip once over the current music on the next beat or bar (or at once), scheduled on the exact beat where `audio.CanSchedule` is true. The music keeps playing at its level, and `Beat`, `OnBeat`, `OnBar` and pending transitions are untouched. An empty `at` takes the clip's `stingers` entry, or the next beat. A stinger waits with the beat clock while it is paused, and `Stop`, `Play` and `PlayPlaylist` stop it.

Pausing (`SetPaused`, backgrounding, `Suspend`, or a group volume of 0) treats the two playback paths differently. A clip played through `audio.Player` pauses at its position, and its beat clock, queued transitions, `next` handoffs and playlist advance freeze with it and pick up where they stopped on resume. A scheduled clip cannot pause, because `audio.Playback` has no pause or seek, so it plays on in silence the way effects do: its beat clock, queued transitions, stinger handoffs and playlist advance keep running in step with the silent audio, and on resume the music is heard from where the audio has reached, not from where it was paused. `OnBeat` and `OnBar` callbacks are not delivered while the group is silenced; beats that pass in silence are skipped rather than replayed on resume.

### Blend containers

A blend container plays looping layers crossfaded and pitched by a game parameter, what FMOD and Wwise call a parameter sheet or blend container: engine loops recorded at RPM steps, wind by speed, rain by intensity or crowd by excitement. `Mixer.Blend` plays a `sound.Blend`, a `*resource.SoundBlend` from a [`soundBlend` resource](resources.md#soundblend), or a Kiln engine loop set read with `resource.ParseKilnEngine`. A [`vehicle3d`](vehicle3d.md) car with a `transmission` drives it by its engine RPM and throttle:

```go
func startEngineSound(mixer *sound.Mixer, lib *resource.Library, world *physics3d.World, car *vehicle3d.Vehicle) (*gameloop.Loop, error) {
	blend, err := lib.SoundBlend("sounds/engine/v8.soundblend.yaml")
	if err != nil {
		return nil, err
	}
	engine, err := mixer.Blend("engine", blend, sound.BlendOptions{})
	if err != nil {
		return nil, err
	}
	engine.Play(300 * time.Millisecond)
	var load float32 // the throttle eased so a full swing takes 0.1 seconds
	return &gameloop.Loop{Update: func(dt time.Duration) {
		car.Step(world, dt)
		world.Step(dt)
		throttle := car.Input().Throttle
		if throttle < 0 {
			throttle = -throttle
		}
		step := float32(10 * dt.Seconds())
		load += min(max(throttle-load, -step), step)
		engine.SetParameter(car.EngineRPM())
		engine.SetCrossfade(load)
	}}, nil
}
```

Every layer starts looping in one batch, on the same `audio.Now` time where `audio.CanSchedule` is true, and plays for as long as the blend does, so moving the parameter never starts or stops a sound: it only sets each layer's volume along the crossfade curve (`equalPower` by default, or `linear`) and, with `pitch`, its playback rate `parameter / value`. Rates are held to `[BlendMinRate, BlendMaxRate]` (`0.5` to `2`), so a loop set must be dense enough for each loop's range to stay within it. `SetCrossfade` fades a second set in by a second axis, such as on-load loops by throttle. Feed both values that move smoothly from frame to frame, as `Vehicle.EngineRPM` does; a throttle input can jump from 0 to 1 in one frame, so ease it first, as above.

`Play(fade)` and `Stop(fade)` fade the whole blend in and out. Group volume, ducking, sound zones and bus effects apply as to any sound of the group, and a silenced group (pause, background, `Suspend`, volume 0) pauses and resumes every layer in one batch, keeping them in lockstep. Each layer must fit `audio.SoundLimits` (5 seconds decoded by default); `OnError` receives a `*sound.BlendError` for a layer that cannot load, and the other layers play on.

### Dynamics effects

`sound.Compressor(thresholdDB, ratio, attackMs, releaseMs)` is a feed-forward peak compressor: above the threshold, each channel's level rises only 1/`ratio` dB per input dB, following peaks over `attackMs` and recovering over `releaseMs`. `sound.SidechainCompressor(thresholdDB, ratio, attackMs, releaseMs, sidechain)` keys the detector from another bus in `SoftwareMixer` so music can duck under dialogue. `sound.Limiter(ceilingDB)` clips every sample to the ceiling, and `sound.LookaheadLimiter(ceilingDB, releaseMs)` runs a true-peak-safe 5ms lookahead limiter with smooth release over `releaseMs`. Both `busLayout` resources (`compressor.sidechain`, `limiter.releaseMs`) and `game.yaml`'s `audio.buses` support them, refusing missing sidechain buses and sidechain cycles at load time.

### Opt-in software mixer

`NewSoftwareMixer` provides a deterministic interleaved-float mixer for stateful effects implementing `StatefulBusEffect`, which includes every built-in bus effect with zero heap allocations per audio block. Each bus owns effect instances so filters, delays, envelopes, lookahead limiters and modulation LFOs retain state across blocks. `MixBuses(dst, inputs)` evaluates buses in deterministic topological sidechain order (key buses before keyed buses) and clears taps for silent buses so sidechain compressors release smoothly; `ResetSidechain()` resets taps between manual `Mix` calls. The existing native mixer remains the default path.

### Custom plugin bus effects

Plugins can register custom `sound.BusEffect` constructors under namespaced `<plugin>.<name>` identifiers with `sound.RegisterEffect` (or declaratively through `gameplugin.Plugin.BusEffects` and `gameplugin.Install`):

```go
func registerCustomEffects() error {
	return sound.RegisterEffect("dynakit.compressor", func(params map[string]any) (sound.BusEffect, error) {
		threshold, _ := params["thresholdDb"].(float64)
		ratio, _ := params["ratio"].(float64)
		return sound.Compressor(threshold, ratio, 5, 100), nil
	})
}
```

Registered effects can be configured under the `custom` arm in both `busLayout` resource files and `game.yaml`'s `audio.buses`:

```yaml
effects:
  - lowPass: {cutoffHz: 800}
  - custom:
      type: dynakit.compressor
      params: {thresholdDb: -18, ratio: 4}
```

Both `resource.Parse` and `project.Parse` validate `custom` entries by calling `sound.BuildEffect` (which invokes the registered `EffectFactory`), so missing plugins name the plugin prefix and invalid parameters fail at load time with their field path. Encoding writes `params` keys in sorted byte order for deterministic round-trips.

### Real-time spectrum, waveform, loudness, and viseme analysis

`sound.NewAnalyser(opts)` (with `DefaultAnalyserOptions()`) provides a lightweight Web Audio `AnalyserNode`-style pure-Go radix-2 FFT tap (`FFTSize` 32–16384, default 2048; `WindowHann`, `WindowBlackman`, or `WindowRect`; `Smoothing` in `[0, 1)` applied once per `HopSize` frames, default `FFTSize/4`, so its time constant does not depend on block size; `MinDB`/`MaxDB` range). It implements `BusEffect`, `StatefulBusEffect`, and `EffectInstance` as a bit-transparent pass-through tap attachable to any `SoftwareMixer` bus or `SoftwareVoice` (`SoftwareVoice.SetAnalyser`), and also accepts direct `Push` / `PushMono` calls with zero per-block heap allocations. Readers on engine or UI goroutines pull race-free, zero-allocation snapshots via `FrequencyData(dst)` (normalized `[0, 1]`), `FrequencyDataDB(dst)` (dBFS floored at `MinDB`), `TimeDomainData(dst)` (chronological mono waveform), `AverageFrequency()`, `BandEnergy(minHz, maxHz)`, `RMS()`, and `Peak()`.

For integrated broadcast loudness, onset detection, and lip-sync, `sound.NewAnalyzer(opts)` creates a zero-allocation, non-destructive audio tap that implements `BusEffect`, `StatefulBusEffect`, and `EffectInstance` (and attaches per voice with `SoftwareVoice.SetAnalyzer`). Audio samples pass through unmodified while analysis snapshots publish wait-free into a pre-allocated triple buffer for race-free reads via `Analyzer.Snapshot` or zero-allocation `Analyzer.SnapshotInto`:

- **Spectrum and onset detection**: Hann-windowed pure-Go radix-2 FFT (`FFTSize` 256–4096), Parseval-normalized logarithmic band energies (`Bands`, `BandEdgesHz`), and adaptive half-wave spectral-flux onset detection (`Onset`, `OnsetFlux`, `OnsetCount`).
- **Loudness and peak metering**: per-channel sliding-window RMS (`ChannelRMSDB`, `RMSDB`), 4x oversampled Lanczos-4 true peak (`ChannelPeakDB`, `TruePeakDB`), and arbitrary-sample-rate ITU-R BS.1770 K-weighted momentary (400 ms) and short-term (3 s) LUFS (`MomentaryLUFS`, `ShortTermLUFS`).
- **Viseme estimation and offline precomputation**: `AnalyzerSnapshot.Visemes` exposes smoothed weights for the 15 standard visemes (`sil`, `PP`, `FF`, `TH`, `DD`, `kk`, `CH`, `SS`, `nn`, `RR`, `aa`, `E`, `ih`, `oh`, `ou`), continuous `JawOpen`, speech `Envelope`, and `Dominant`. `sound.AnalyzeVisemes(pcm, sampleRate, channels, fps)` (plus `AnalyzePCMVisemes` and `AnalyzeWAVVisemes`) deterministically precomputes a random-access `VisemeTrack` whose `Sample(at)` drives cutscene seeking and visual novel portraits.
