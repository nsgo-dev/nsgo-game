### Added

- `game/fog`: add directional FOV cones (`Source.Angle`/`Spread`), per-cell terrain elevation blocking (`SetElevation`, `Elevation`, `SetElevationRect`, `Source.Elevation`, snapshot v2 with v1 backward compatibility), soft-edge feathered and temporally interpolated masks (`FogMask`, `DrawSoft`), and continuous world-space polygon fog (`WorldFog`) driven by `lights2d.VisibilityPolygon` (#4336).
