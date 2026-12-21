### Added

- `sound`: per-source `PanningModel` (`PanningEqualPower` default, `PanningHRTF`) on `Spatial3DOptions` and `SoftwareVoice.SetPanningModel` / `PanningModel`, wired into live `Playback3D` and `Mixer.SetListener3D` with accurate software-vs-hardware distance low-pass documentation and non-finite biquad input hardening (#4295).
