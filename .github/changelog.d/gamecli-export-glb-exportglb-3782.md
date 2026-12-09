### Changed

- `game export glb` writes through `scenemodel.ExportGLB` with cameras, so the asset keeps textures, skins, morph targets and the morph `weights` channels a `--cutscene` animates, and it prints each item the export leaves out, such as a `material.*` track, to stderr as `export glb: skipped <kind> <target>: <detail>` while still exiting 0 (#3782).
