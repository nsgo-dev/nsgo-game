### Fixed

- `render3d`: a release build of a game that imports `render3d`, directly or through `physics3d`, compiles again; the half-float decoding OpenEXR panoramas need was only in development builds.
- `game/online/netplay`: a `RollbackSession` no longer fails with `ErrRollbackWindowExceeded` when a peer it stalled on starts sending again; the inputs that peer repeats for ticks already confirmed are taken as duplicates rather than as mispredictions to roll back past `MaxRollback`.
