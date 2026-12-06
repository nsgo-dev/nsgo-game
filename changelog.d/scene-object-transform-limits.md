### Added

- `game/sceneformat`, `game/scenemodel`, `game/cutscene`: added per-object transform `limits` (`x`, `y`, `posZ`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, `scaleZ`) with optional `{min, max}` bounds on `ObjectDoc` and `ObjectOverride`, clamped at build time (`sceneformat.Build`, `sceneformat.BuildNodes3D`, `scenemodel.Build`) and enforced after all cutscene pose tracks (`actor`, `animation`, `activation`, `driver`, `parent`, `copy`, `aim`, `ik`, `splineik`, `spring`) and before cameras on both `Update` and `Seek` (#3255).
