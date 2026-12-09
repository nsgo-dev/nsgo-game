### Added

- `game/render3d/lightbake`: `Material.Samplers` (`TextureSamplers`) carries each texture's sampler, and `RenderCamera` reads every map through it: bilinear or nearest by magnification filter, and repeat, clamp-to-edge or mirrored repeat per axis, as the rasterizer does (#3802).

### Fixed

- `game/render3d/lightbake`: `RenderCamera` samples the base color texture with straight alpha instead of premultiplying it, so cutout edges and blended texels are no longer darkened, and decodes KTX2 textures instead of rendering them untextured, failing with the texture's name when one cannot be decoded (#3802).
