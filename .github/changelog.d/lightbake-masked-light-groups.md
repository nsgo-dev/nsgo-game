### Fixed

- `render3d/lightbake`: `RenderCamera`'s light groups hold all the light of area lights and lights with a radius whose `shadowMask` leaves out a mesh, so they add up to the image again (#5021).
