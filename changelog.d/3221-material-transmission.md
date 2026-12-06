### Added

- `game/resource`: material files accept optional `transmission` (`0` to `1`) and `ior` (`0` for the default `1.5`, otherwise a finite number of at least `1`) fields, validated on load (#3221).
- `game/scenemodel`: `Material`, `MaterialFromFile`, glTF `KHR_materials_transmission` / `KHR_materials_ior`, `Renderer.HasTransmission`, `Renderer.DrawTransmissive`, `Renderer.RecordTransmissionBackground`, `RecordScene`, `CaptureFrame` and `RenderImage` now draw lit transmissive glass surfaces after opaque and before blended geometry, showing the opaque scene behind them, using `render3d.TransmissionBackground` and dielectric Fresnel shading matching `render3d.ShadePointWithBackground`; the editor viewport, model previews and thumbnails, probe baking and the mcp3d screenshot show the scene through them too (#3221).

### Fixed

- `game/scenemodel`: `RecordScene`, when it splits the frame into passes (a GPU timer, a frame capture, a transmissive part or a local fog volume), stores the color of every pass a later pass loads, so a multisampled attachment whose store op discards its samples keeps the sky and opaque parts.
