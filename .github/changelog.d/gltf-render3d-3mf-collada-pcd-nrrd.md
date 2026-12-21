### Added

- `game/gltf`: pure-Go 3MF (`.3mf`), Collada (`.dae`), and PCD (`.pcd`) importers (`Load3MF`, `LoadCollada`, `LoadPCD`, their `Bytes`/`FS` variants, and `LoadModelFS` dispatch) with XXE/zip-bomb/LZF/cycle guards (#4316).
- `game/render3d`: pure-Go PCD point cloud (`PCDCloud`, `LoadPCD`, `PCDCloudFromGLTF`) and NRRD 3D scalar volume (`NRRDVolume`, `LoadNRRD`, `UploadNRRDTexture3D`) loaders (#4316).
