### Added

- `game/sound`: `Music.PlayAuthoredLoop` plays the loop authored into a WAV's `smpl` chunk, such as an import target's `loop`, including a loop end before the end of the file, and `WAVLoop` returns that loop as times (#4151).

### Fixed

- `game/sound`: the software mixer rounds `PlayLooped`'s loop start to the nearest frame instead of truncating it, so a start computed from a frame no longer loops one frame early (#4151).
