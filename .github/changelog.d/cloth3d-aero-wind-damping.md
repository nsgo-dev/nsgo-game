### Added

- `game/physics3d`: `SoftWorld.AeroSurfaces` gives triangle surfaces wind with drag, lift and seeded turbulence from the air velocity relative to each triangle, `Particle.Damping` adds per-particle damping, `SoftWorld.Elapsed` tracks simulated time, and `ClothGrid.Triangles` lists a cloth's triangles (#4229).
- `game/sceneformat`, `game/scenemodel`: `cloth3d` gains `drag`, `lift`, `turbulence`, `turbulenceFrequency`, `seed` and `damping`, so flags flutter in wind, sheets facing the wind catch more of it than sheets edge-on, and each sheet settles at its own rate; scenes without them simulate unchanged (#4229).
