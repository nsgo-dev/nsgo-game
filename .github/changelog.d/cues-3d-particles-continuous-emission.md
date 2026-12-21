### Added

- `game/cues/cuefx`: a cue's `particles.file` may name a 3D emitter (`.particles3d.yaml`) or an effect with `emitters3d`, spawned at `Config.ResolveAttach3D` and listed by `Runner.ForEachEmitter3D` (#4164).
- `game/cues`: `particles.duration` makes a `once` cue emit at its rate and bursts for that long, `rate × duration` particles, and an effect emitter's own `duration` does the same when it is unset (#4164).
- `game/cues/cuefx`: `Config.Camera` turns shake cues into `camera.Director` impulses, and `Runner.SpriteFlash` and `FlashComposite` draw a flash as the composite the format defines (#4164).

### Changed

- `game/cues`: `shake.amplitude` is the peak camera displacement per axis in points for 2D cameras and metres for 3D cameras, and a flash is an sRGB lerp of the sprite toward its color that keeps pixel alpha (#4164).
- `game/tooling/assetcheck`: `game check` checks cue particles that name a `.particles3d.yaml` file or an effect with only `emitters3d` as 3D instead of reporting them as broken 2D emitters (#4164).
