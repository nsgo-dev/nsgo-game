### Fixed

- `game/cutscene`: `gltfClip` clips with `gltfSource` retarget onto the joints of every skin of the target model, so garments bound by a second skin follow, and sample the source through a `Player`, so STEP keys hold until the next key and CUBICSPLINE curves are followed (#3834).
- `game/anim3d`: `NewRigAllSkins` reports a bone name two skins give to different nodes with `ErrSkinBoneConflict` instead of an out-of-range skin index error (#3834).
