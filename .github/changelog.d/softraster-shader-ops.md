### Added

- `game/softraster`: `RenderOpsReport` and `Report.Unshaded` count the ops shaded by a program that `RenderOps` has no CPU version for (#4759).

### Fixed

- `game/softraster`, `game/gametest`: `RenderOps` draws sprites shaded with `sprite` color matrices and effects as their `-tags nsgo_noshader` CPU fallback does instead of unshaded, and `AssertOpsGolden` fails on shaded ops it still cannot draw (#4759).
