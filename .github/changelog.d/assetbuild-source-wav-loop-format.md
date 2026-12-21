### Fixed

- `tooling/assetbuild`: an audio target that converts a WAV with a `smpl` loop to AAC or MP3 fails with an error naming the source and suggesting `format: wav` in its sidecar, instead of dropping the loop silently (#4248).
