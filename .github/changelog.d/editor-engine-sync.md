### Added

- `editor`: synchronized the scene editor with v4 engine features, including a dockable 3D Bake, Render & Export panel (lightmap baking via `lightbake.BakeScene`, CSG-to-GLB baking, offline software-raster and CPU path-trace still previews, and glTF/GLB scene export), full v4 Environment/Light/Camera/Material/Object inspectors, 3D creation commands (`Mesh`, `CSG`, `FogVolume`, `SmokeDomain`, `Decal`, `Label3D`, `Path3D`, `Sound`, `SoundZone`, all four light kinds, 3D camera), `Normal`/`Depth`/`ObjectID` 3D shading modes, isometric camera preset, 3D Cutscene preview with all 10 newer track kinds and undoable track/clip editing, layer tint/opacity/autoscroll controls, window fullscreen project setting, curated Start Screen examples, and full zh/en localization of all 24 built-in dock panel titles.

### Changed

- `editor`: desktop launches through `editorcmd.Show` and standalone `apps/editor` now start maximized (`nsgo.WindowMaximized()`) with `1440×900` default and `1024×640` minimum constraints, automatically switch to 3D viewport mode when opening 3D scenes, render the 3D GPU viewport through `RecordDepthPrepass` + `RecordScene` (enabling SSAO, HDR Bloom/Glow, AutoExposure, SSR depth, and volumetric fog/smoke), unify File Browser and Quick Open across all project file formats, classify `.obj`/`.stl` assets as 3D models, and reload clean externally edited `.material.yaml` and `.cutscene.yaml` files automatically.

### Fixed

- `editor`: cleared the demo-only physics component registry when switching from Demo Room into a real project, populated real pixel-art atlases in `DemoAtlasMap()`, fixed v4 field tracking and deep cloning in `usesScene3DFeatures`, `isEmptyObjectOverride`, `cloneResolvedObjectOverride`, `cloneMaterial`, and cutscene track/clip cloning, fixed `AddSceneRailObject("trigger")` to insert `trigger3d`/`trigger2d`, registered `navlink`/`coverpoint`/`sound` built-in components, and fixed 32-bit float display precision in Environment, Material, and Object inspectors.
