### Fixed

- `render3d`: OpenVDB full-float Blosc grids whose empty value buffer carries Blosc's 16-byte header-only chunk, as Blender and Houdini write them, now load (#4998).
