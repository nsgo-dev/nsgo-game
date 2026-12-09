### Added

- `game/cutscene`: `ik` clips take `poleTarget`, a scene object whose current world position is the pole each frame, so a knee or elbow pole parented under a walking character no longer flips the joint once the rig moves past a fixed `pole`; `Parse`, `NewTimelinePlayer`, `game check`, the cutscene schema and `refs.Project.CutsceneObjects` cover it (#3766).
