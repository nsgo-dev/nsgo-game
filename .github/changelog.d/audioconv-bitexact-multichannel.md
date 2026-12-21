### Added

- `game/pkg/tooling/audioconv`: WAV files of up to 64 channels decode, keep their `WAVE_FORMAT_EXTENSIBLE` speaker mask in `Buffer.ChannelMask`, and downmix with the ITU-R BS.775 gains for 5.1 and 7.1 (#4131).

### Fixed

- `game/pkg/tooling/audioconv`: a 16-bit WAV decoded and encoded again keeps every sample, as `EncodeWAV` now quantizes on `DecodeWAV`'s 32768 scale (#4131).
