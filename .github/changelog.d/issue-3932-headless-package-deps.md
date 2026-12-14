### Added

- `game/pkg/quality/qualityview`: NSGo `core`/`gpu` adapter helpers (`DeviceFromEnv`, `DeviceFromView`, `ScaleSize`, `ImageSampling`, `CanvasSampling`) moved out of `pkg/quality` so headless builds link `pkg/quality` without NSGo (#3932).
- `game/pkg/physics3d/physics3ddebug`: NSGo `core.Drawing` debug overlay (`DebugStyle`, `DefaultDebugStyle`, `Project`, `DrawLine3D`, `DrawLine3DZO`, `DrawShape`, `DrawBody`, `DrawCharacter`, `DrawContact`, `DrawWorld`, `DrawRaycast`, `DrawSoftWorld`, no-ops under `-tags release`) moved out of `pkg/physics3d` (#3932).
- `game/pkg/world3d/tilemapstream`: `Streamer`, `Config`, and `New` bridging `world3d.ChunkStreamer` onto chunked `tilemap.TileLayer`s, moved out of `pkg/world3d` so `pkg/world3d` no longer pulls in `pkg/tilemap` or NSGo (#3932).
- `game/pkg/save/savepart`: NSGo-free `Part`, `StagedPart`, `Resetter`, `FuncPart`, and `StagedFuncPart` structurally compatible with `save.Game`, enabling headless gameplay packages to implement save parts without linking `pkg/save` or NSGo (#3932).

### Changed

- `game/pkg/quality`: decoupled from `nsgo/core` and `nsgo/gpu`; migrate `quality.DeviceFromEnv`, `quality.DeviceFromView`, `Preset.ScaleSize`, and `core.ImageSampling` conversions to `game/pkg/quality/qualityview`, and use `quality.OS`, `quality.Idiom`, `quality.OSVersion`, `quality.GPUCapabilities`, and `quality.Sampling` (#3932).
- `game/pkg/physics3d`: decoupled from `nsgo/core`; migrate `DebugStyle`, `DefaultDebugStyle`, `Project`, and `Draw*` calls to `game/pkg/physics3d/physics3ddebug` (#3932).
- `game/pkg/world3d`: decoupled from `pkg/tilemap` and NSGo; migrate `world3d.TilemapStreamer`, `world3d.TilemapStreamerConfig`, and `world3d.NewTilemapStreamer` to `tilemapstream.Streamer`, `tilemapstream.Config`, and `tilemapstream.New` in `game/pkg/world3d/tilemapstream` (#3932).
- `game/pkg/stats`: `Sheet.SavePart` now returns `savepart.Part` (structurally satisfying `save.Part`, `save.StagedPart`, and `save.Resetter`) so `pkg/stats` links no NSGo packages (#3932).
- `game/pkg/inventory`: `Container.SavePart`, `Container.SavePartContent`, `Equipment.SavePart`, `Equipment.SavePartContent`, and `Queue.SavePart` now return `savepart.Part` (structurally satisfying `save.Part`, `save.StagedPart`, and `save.Resetter`) so `pkg/inventory` links no NSGo packages (#3932).
- `game/pkg/ability`: `Caster.SavePart` now returns `savepart.Part` so `pkg/ability` links no NSGo packages (#3932).
