### Added

- `pkg/particles`, `pkg/scenemodel`: add HDR/emissive `intensity` and `intensityCurve` multipliers for 3D emitters and trails, `multiply`/`opaque` blends, `alphaCutoff`, `depthWrite` with opaque-stage rendering, `horizontal`/`fixed`/`velocity` billboards, `stretchMin`/`stretchMax` clamps, and `sort`/`sortPriority` controls (#4575).
- `pkg/particles`, `pkg/editor`: add 2D `drawOrder` (`oldestFirst`/`youngestFirst`) in config, runtime, and the 2D particle editor panel (#4575).

### Fixed

- `pkg/particles`, `pkg/sceneformat`: sort 2D emitters by ascending `Z` in `System.Draw` and `EffectPlayer.Draw`, and sort each 2D effect slot at `object z + slot z` in scenes so effect emitters interleave with sprites (#4575).
