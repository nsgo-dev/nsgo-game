### Added

- `game/pkg/tooling/audioconv`: `EncodeWAVBits` writes 8-bit unsigned, 16-, 24- or 32-bit signed PCM WAV, with samples scaled as `DecodeWAV` reads each width so 8-, 24- and 32-bit files round-trip byte for byte and out-of-range samples clamp instead of wrapping; `EncodeWAV` stays 16-bit (#4134).
