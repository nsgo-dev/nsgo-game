### Changed

- `game/pkg/render3d/lightbake`: `RenderCamera` refracts through double-sided glass whose mesh is closed, as Blender exports it, where it drew a thin shell; a sheet with a border stays thin-walled, and so does a mesh with a volume thickness of 0 or `Material.ThinWalled` (#5280).
