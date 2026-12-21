### Added

- `anim3d`: the humanoid bone profile has optional `UpperChest`, shoulder, toe, jaw, eye and finger roles (`HumanoidOptionalBones`), and `GuessBoneMap` maps them from Mixamo, Unreal, Rigify and VRoid bone names (#4236).

### Fixed

- `anim3d`: `Retarget` corrects one-bone chains for the rigs' rest poses, so a clavicle or toe that rests at another angle follows the source instead of keeping the difference, and a humanoid head and hand no longer aim at the jaw, eyes or thumb (#4236).
