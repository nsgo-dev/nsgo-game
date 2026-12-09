### Added

- `scenemodel`: `ExportGLB` writes a drawable's morph targets as primitive `targets` (`POSITION` and `NORMAL` deltas), its current weights as `mesh.weights` and its target names as `mesh.extras.targetNames`, and writes `weights` animation channels through the new `GLBPathWeights` and `GLBChannel.Weights`; drawables whose targets cannot be written are reported as `morph_targets` (#3762).
- `cutscene`: `SampleGLTFAnimation` samples the morph weights of every drawable they change on, such as through `morph.<target>` tracks, into `weights` channels, so morph animation reaches the exported GLB (#3762).
