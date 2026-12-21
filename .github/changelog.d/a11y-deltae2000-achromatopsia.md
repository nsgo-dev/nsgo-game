### Added

- `game/a11y`: `DeltaE2000` measures perceptual color difference (CIEDE2000 in CIELAB D65), and `VisionAchromatopsia` simulates monochromacy in `Simulate`, `SimulateAt`, `ColorVisionSimulation` and `ParseColorVision`, with `postfx.ColorVisionAchromatopsia` for whole-frame simulation (#4154).
- `game/gametest`: `AssertColorDistinguishableDeltaE` and `AssertRegionsDistinguishableDeltaE` compare simulated colors with CIEDE2000 against `DefaultMinDeltaE`, next to the unchanged sRGB-distance helpers (#4154).
