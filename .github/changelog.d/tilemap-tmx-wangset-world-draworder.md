### Added

- `pkg/tilemap`: parse `<wangsets>` (`<wangset>`, `<wangcolor>`, `<wangtile>`) and per-tile `probability` from Tiled `.tmx`/`.tsx` XML matching `.tmj`/`.tsj` JSON (#4341).
- `pkg/tilemap`: support peeking XML `<map>` headers in `LoadTiledWorld` for `.world` files referencing `.tmx` maps without explicit `width`/`height` (#4341).
- `pkg/tilemap`: parse, honor, and `EncodeTiled`-round-trip `Tilemap.BackgroundColor`, `Tilemap.RenderOrder` (in orthogonal dense, chunked, and statically cached tile layers), `ObjectLayer.DrawOrder` (`"topdown"` stable Y-sort vs `"index"` in `DrawObjectLayer`), `WangSet.Class`, `WangColor.Class`, and `WangTile.Probability` (#4341).
- `pkg/sceneformat`: wire `TilesetLoader.LoadTemplate` (and safe `joinProjectRelPath` resolution) across `Build`, `Dependencies`, and `ExtractPlacementInput` so Tiled maps referencing `.tx`/`.tj` object templates load and preload cleanly (#4341).
