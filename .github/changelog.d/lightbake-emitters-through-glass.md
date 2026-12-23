### Fixed

- `render3d/lightbake`: `RenderCamera` with `TransmissiveShadows` counts area lights and emissive surfaces seen through glass once instead of twice, and with `Volumes` counts lights with a radius seen through a volume once (#5020).
