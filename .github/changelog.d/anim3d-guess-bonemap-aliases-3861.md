### Fixed

- `game/anim3d`: `GuessBoneMap` maps Mixamo arms and legs (`LeftArm`, `LeftForeArm`, `LeftUpLeg`, `LeftLeg`), the topmost spine bone as Chest, and game-style names (`pelvis`, `thigh_l`, `shin_l`, `calf_r`, `forearm_l`), and never maps one bone to two roles (#3861).
