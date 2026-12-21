### Added

- `game/sound`: 2D positional audio adds directional cones (`SourceForward`, `InnerConeAngle`, `OuterConeAngle`, `OuterGain`), `RolloffFactor`, `PanningStrength`, per-source `PanWidth`, `Listener2D.Spatialize` / `Spatialize2D` / `VoiceWithOptions`, and live `Playback2D.SetOcclusion(factor, cutoffHz)` attenuation and low-pass filtering (#4357).
- `game/sceneformat`: `SoundEmitter2D` wires `.sound.yaml` and `SoundEmitterDoc` / `components.sound` 2D cones, rolloff, and panning settings, adds `BuiltScene.SoundOcclusion2D` with `PhysicsSoundOcclusion2D` and `Lights2DSoundOcclusion2D` helpers, adds the built-in schema-validated `audio_listener2d` component, and tracks frame-to-frame `Listener2D.Velocity` automatically in `BuiltScene.Update` for 2D Doppler (#4357).
