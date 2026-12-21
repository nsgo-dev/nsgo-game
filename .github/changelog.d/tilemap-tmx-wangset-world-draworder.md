### Added

- `pkg/tilemap`: parse `<wangsets>` (`<wangset>`, `<wangcolor>`, `<wangtile>`) and per-tile `probability` from Tiled `.tmx`/`.tsx` XML matching `.tmj`/`.tsj` JSON (#4341).
- `pkg/tilemap`: support peeking XML `<map>` headers in `LoadTiledWorld` for `.world` files referencing `.tmx` maps without explicit `width`/`height` (#4341).
- `pkg/tilemap`: parse, expose, and `EncodeTiled`-round-trip `Tilemap.BackgroundColor`, `Tilemap.RenderOrder`, `ObjectLayer.DrawOrder` (`"topdown"` stable Y-sort vs `"index"` in `DrawObjectLayer`), `WangSet.Class`, `WangColor.Class`, and `WangTile.Probability` (#4341).
- `pkg/sceneformat`: wire `TilesetLoader.LoadTemplate` in `Build` so Tiled maps referencing `.tx`/`.tj` object templates load safely through `FileResolver` (#4341).
