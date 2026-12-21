### Added

- `render3d`: `PhysicalSky.Atmosphere` and `EarthAtmosphere` set the physical sky's planet radius, atmosphere height, observer altitude, Rayleigh and Mie scattering, scale heights, Mie `g` and optional ozone absorption; a nil atmosphere bakes the same bytes as before, and an observer above the atmosphere sees the planet under its lit limb against black space (#4123).
- `sceneformat`, `scenemodel`: a `physical` sky's `atmosphere` block carries the same fields, each defaulting to Earth's, validated with a field path and baked by `Build` (#4123).
