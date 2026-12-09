### Fixed

- `scenemodel`: `ExportGLB` writes a mesh's second UV set (`render3d.Mesh.UV2s`, such as a glTF model's `TEXCOORD_1` lightmap unwrap) as `TEXCOORD_1` instead of dropping it, and reports a second UV set on a mesh without a first one as `texcoord_1` in `ExportReport.Skipped` (#3763).
