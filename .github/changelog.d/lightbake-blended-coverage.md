### Fixed

- `render3d/lightbake`: with `CameraSamplerSobol` what is seen through a blended surface such as a window pane no longer stays speckled, even after denoising, because each pixel's samples now pass the surface in even shares instead of by independent chance (#5359).
