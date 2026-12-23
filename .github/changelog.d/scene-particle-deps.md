### Fixed

- `game/sceneformat`, `game/assets`: `sceneformat.Dependencies` reports `particles3d.file` under the new `particles3d` kind and `particles.effect` under the new `effect` kind, plus the 2D and 3D emitter files an effect names, so `Group.AddScene` loads scenes with 3D particles or particle effects without decoding 3D files as 2D emitters and `Manager.Reload` rebuilds them when any of those files changes (#4562).
