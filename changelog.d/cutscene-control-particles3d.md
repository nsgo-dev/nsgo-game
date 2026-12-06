### Added

- `game/cutscene`: support `particles3d` clips (with optional `target` and local-space `offset: [x, y, z]`) on 3D timeline `control` tracks, with `TimelineTarget.LoadParticles3D`, `TimelineTarget.OnControlParticles3D`, deterministic CPU replay across `Seek`, and `TimelinePlayer.ActiveParticleEmitters3D` including active nested cutscenes (#3266).
- `game/scenemodel`: add `Renderer.SetParticles3D` to draw external 3D particle emitters after transparent geometry in `Draw`, `DrawTransparent`, `RecordScene` and `CaptureFrame` (depth-tested without depth writes, sorted back-to-front by depth together with built-in scene emitters, using each emitter's blend mode), count drawn particles in `RenderStats`, and release particle GPU buffers in `Close` (#3266).
- `game/tooling/refs`, `game/tooling/assetcheck`: index, validate and rewrite `particles3d` references on cutscene control tracks for `game index`, `game mv` and `game check`, and add `particles3d` to `cutscene.v2.json` (#3266).
