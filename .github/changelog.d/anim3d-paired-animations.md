### Added

- `anim3d`: paired two-character animations: glTF `extras.nsgo_pair` (role, partner, root offset) read by `ClipFromGLTF` into `Clip.Pair` and by `LoadPairsFromGLTFExtras`, `NewClipPair` and `Library.Pair` to validate a pair, and `PairPlayer` to place B at A's transform times the offset (or blend it in with `StartFrom`), keep both clips and any bound `Player`s on one clock through speed changes, pauses and seeks, and fire each clip's events to its own character on the same step (#4252).
