### Added

- `render3d/lightbake`: opt-in volumetric random-walk subsurface scattering in `RenderCamera` (`CameraRenderOptions.RandomWalkSubsurface`, `RandomWalkSubsurfaceOptions`, `Material.SubsurfaceAnisotropy`, `Material.SubsurfaceRadius`) with per-channel mean free paths, van de Hulst / similarity single-scattering albedo mapping, Henyey-Greenstein phase function, balance-heuristic spectral channel MIS, same-mesh boundary walks, and exit next-event estimation while keeping the default wrapped surface lobe byte-identical when disabled (#4452).
