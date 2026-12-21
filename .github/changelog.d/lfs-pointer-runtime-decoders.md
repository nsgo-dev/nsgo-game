### Added

- `pkg/lfs`: `ContentErrorFile` returns the unfetched-pointer error with `File` naming the file (#4157).

### Fixed

- `pkg/assets`, `pkg/scenemodel`, `pkg/tooling/audioconv`: a sound, image or atlas page whose file is an unfetched Git LFS pointer fails with a `loaderr.Error` naming the file and the `git lfs pull` fix instead of a decode error (#4157).
