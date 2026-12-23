### Added

- `pkg/sound`: pure-Go streaming decoders (`AudioStream`, `WAVStream` for 8/16/24/32-bit int and 32-bit float WAV, `FLACStream`, `OpusStream`, `OpenStream`), bounded 16–64 KiB `StreamTrack` with band-limited windowed-sinc resampling and sample-accurate `LoopStart`/`LoopEnd` looping, and sample-locked `MultiStemStream` integration in `Music` and `InteractiveMusic` (#4423).
