### Fixed

- `render3d`: `SimplifyMesh` takes vertices that differ only by float rounding for one, so a box of separately placed faces no longer loses its corners while its edges stay full of vertices (#5202).
