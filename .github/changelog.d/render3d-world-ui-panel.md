### Added

- `game/render3d`, `game/gameui`: add `WorldUIPanel` / `UIQuad3D` for 3D world-space interactive diegetic UI surfaces with dirty-flag offscreen rasterization (0 redraws/uploads on idle frames), flat quad and curved cylindrical geometry, unlit/PBR/emissive shading, standard-Z and reversed-Z depth occlusion, and 3D ray-to-2D pointer, drag-capture, scroll, touch, and keyboard forwarding (#4311).
