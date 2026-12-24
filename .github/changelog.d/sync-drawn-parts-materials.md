### Changed

- `scenemodel`: `Renderer` compares post-build material feature changes only for the parts a view or planar reflection draws, so an unchanged frame costs per drawn part rather than per part, and a culled part picks up its change on the first frame it is drawn (#5041).
