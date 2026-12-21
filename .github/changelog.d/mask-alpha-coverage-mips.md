### Added

- `render3d`: `TextureUpload.AlphaCoverageCutoff` builds a mip chain that keeps an alpha-tested texture's coverage at every level, and `MaskCoverageCutoff` gives the cutoff for a material's base color (#4117).

### Fixed

- `render3d`, `scenemodel`: the base color mipmaps of `MASK` (`cutout`) materials preserve alpha-tested coverage, so thin leaves, branches, fences and hair cards no longer thin out and vanish with distance on the CPU and GPU renderers; opaque and blended textures keep byte-identical mips (#4117).
