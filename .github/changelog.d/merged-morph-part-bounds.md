### Fixed

- `pkg/scenemodel`: `Built.AppendDrawItems`, `Skin.PartWorldBounds` and `Skin.WorldBounds` give a part of an envelope-skinned model merged from meshes with different morph target counts the bounds of its morphed shape, so it is no longer culled by its rest bounds (#5151).
