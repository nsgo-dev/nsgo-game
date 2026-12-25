### Fixed

- `pkg/scenemodel`: `Built.AppendDrawItems` gives a morphed part without a skin the bounds of its morphed shape, so a `render3d.Queue` no longer culls it by its rest bounds (#5151).
