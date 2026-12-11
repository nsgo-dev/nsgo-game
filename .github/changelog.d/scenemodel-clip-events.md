### Added

- `game/scenemodel`: `GLBAnimation.Events` writes a clip's timed events to the glTF animation's `extras.nsgo_events`, where `anim3d.ClipFromGLTF` reads them back (#3874).
- `game/cutscene`: `SampleGLTFAnimation` exports the markers of signal tracks, nested cutscenes' included, as clip events instead of skipping the tracks (#3874).
