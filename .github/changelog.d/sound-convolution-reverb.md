### Added

- `game/sound`: `Convolution(ir, wet)` reverberates a bus with a recorded or baked impulse response through uniformly partitioned FFT convolution, and `LoadImpulseResponse`/`DecodeImpulseResponse` read mono or stereo PCM or float WAV impulse responses, resampled to the mixer's rate (#4144).
- `game/resource`, `game/project`: `busLayout` files and `game.yaml` `audio.buses` accept a `convolution` effect naming an impulse response file, which `Library.Load`, `LoadImpulseResponses` and `project.Check` read and report at its `convolution.ir` line when missing or unreadable (#4144).

### Fixed

- `game/sound`: the real-time `Mixer` ramps a changed or removed bus send across one render block, so sound-zone send fades no longer click on reverb buses (#4144).
