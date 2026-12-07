### Added

- `pkg/render3d`: `SubdivideSkinned` runs deterministic Loop subdivision on a `SkinnedMesh`, interpolating joint indices and weights across welded topological vertices with the top four influences merged, sorted, and normalized so UV and normal seams stay identically weighted and watertight under deformation (#3602).
