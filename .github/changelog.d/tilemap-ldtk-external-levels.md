### Added

- `tilemap`: LDtk projects with external level files (`.ldtkl`) load through `LDtkOptions.LoadExternalLevel` (#4339, #4471).
- `sceneformat`: `Build` and `Dependencies` read an LDtk project's `.ldtkl` files next to it and report their errors by project path (#4339, #4471).
- `game check`: LDtk external level files and the levels of every world are checked, with a malformed `.ldtkl` reported at its own line (#4339, #4488).
- `tilemap`: LDtk level backgrounds load as a cropped and scaled bottom `ImageLayer`, with `Tilemap.BackgroundColor` from `bgColor` (#4339, #4471).
- `tilemap`: LDtk layer parallax factors load onto layer parallax, measured from the level center through `Tilemap.ParallaxOrigin` (#4339, #4471, #4488).
- `tilemap`: Tiled `parallaxoriginx` and `parallaxoriginy` load into and encode from `Tilemap.ParallaxOrigin` (#4339).
- `tilemap`: LDtk entity IIDs load into `Object.IID`, resolved by `Tilemap.ObjectByIID`, `LevelWorld.LevelByIID` and `WorldStream.ObjectByIID` (#4339, #4471).
- `tilemap`: LDtk per-tile alpha loads into `TileLayer.TileAlphas`, read with `TileLayer.TileAlphaAt` (#4339, #4471).
- `tilemap`: `LoadLDtkWorld` places `LinearHorizontal` and `LinearVertical` levels end to end from `(0, 0)` (#4339, #4471, #4488).

### Changed

- `tilemap`: LDtk `EntityRef` and `Array<EntityRef>` field values decode to `EntityRef` and `[]EntityRef` instead of `map[string]any` and `[]any`; read them with `Properties.EntityRef` and `Properties.EntityRefs` (#4339, #4471).
