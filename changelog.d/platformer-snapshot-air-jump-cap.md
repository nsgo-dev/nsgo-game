### Fixed

- `pkg/platformer`: `Controller.Restore` refuses snapshots whose remaining air jumps exceed the receiving controller's configured `AirJumps`, preventing forged saves from granting extra jumps.
