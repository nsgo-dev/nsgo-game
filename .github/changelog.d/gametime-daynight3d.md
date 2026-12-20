### Changed

- `game/pkg/gametime`: no longer links `render3d` or NSGo's GPU package; the 3D adapters move to the new `game/pkg/gametime/daynight3d` package, so `DayNightSample.Apply3D(&light)` becomes `daynight3d.ApplyDirectional(sample, &light)` and `DayNightSample.ApplyLightRig(&rig)` becomes `daynight3d.ApplyLightRig(sample, &rig)` (#4178).
