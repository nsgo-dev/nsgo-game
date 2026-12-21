### Added

- `game/sound`: pure-Go Ogg Vorbis decoding: `DecodeOgg`, `NewOggStream` for bounded-memory decoding, software-output music that streams `.ogg` tracks, `LoadEffect` of Ogg effects, and Ogg transcoded to WAV for platform players that cannot read it (#4132).
- `game/tooling/audioconv`: `DecodeOgg`, content-sniffing `Decode` and `ReadFile`, and `ConvertFile` reading Ogg Vorbis input, so `game audio`, `game assets` audio targets and the editor's `asset_read` accept `.ogg` files (#4132).
