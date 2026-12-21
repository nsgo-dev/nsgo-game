### Added

- `game/lights2d`: add one-sided occluder `CullMode` (`CullDisabled`, `CullClockwise`, `CullCounterClockwise`), open polyline occluders (`Occluder.Open`, `PolylineOccluder`), `Light.TextureOffset`, and optional `RangeLayerMin`/`RangeLayerMax`/`RangeZMin`/`RangeZMax` bounds with `RangeFilter`, `DrawMaskRange`, `EvaluateAtRange`, and `WithRange` (#4334).
- `game/scene`: add `LitRange` and `Scene.DrawLitRange` to partition lit world layers by layer order and optional ascending Z slices without breaking `DrawLit` (#4334).
- `game/sceneformat`: add `SceneDoc.Lighting2D` (`mode`, `bufferScale`, `lightComposite`), `occluder2d` `cullMode`/`closed`/`shape: polyline`, `light2d` `textureOffsetX`/`textureOffsetY` and layer/Z range fields, and `BuiltScene.DrawLayersLitRange` (#4334).
