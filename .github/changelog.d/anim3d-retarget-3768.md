### Added

- `game/anim3d`: `Retarget` plays a clip authored on one rig on another through two humanoid bone maps, compensating for different bone names, order, rest pose and hip height, and `Library` gathers named clips from several glTF files, retargets whole packs and feeds `BuildGraphWithLibrary` (#3768).
- `game/cutscene`: `gltfClip` clips take `gltfSource`, `sourceBoneMap` and `boneMap` to play a clip from another glTF file, such as an animation-only pack, retargeted onto the target model; `Parse`, `NewTimelinePlayer`, `game check`, the cutscene schema and `refs` cover them (#3768).
