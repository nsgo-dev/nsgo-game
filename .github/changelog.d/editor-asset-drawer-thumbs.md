### Added

- `game/pkg/editor/thumbcache`: off-UI-thread thumbnail service with a bounded worker pool (reusing one `gpu.SoftwareRenderer` per worker), project-root confinement, and a content- and dependency-hashed disk cache under `.nsgo/cache/thumbs/` with atomic writes and LRU eviction (#4435).
- `game/pkg/editor`: unified Asset Drawer kinds (`Models`, `Materials`, `VFX`, `Prefabs`), off-thread thumbnails for `.glb`/`.gltf`, `*.material.yaml`, `*.particles.yaml`/`*.particles3d.yaml`, `*.prefab.yaml`, `.aseprite`, `.ktx2`, and `.webp` files, drag-to-3D-viewport placement (`DropAssetAt3D`), and right-panel interactive turntable orbit and particle play/scrub previews (#4435).

### Changed

- `game/pkg/editor`: `ModelThumbnail` renders `128×128` thumbnails through the shared disk-cached `thumbcache.Service` instead of loading glTF files synchronously on the UI goroutine, avoiding software-GPU re-renders across project reopen and `ReloadAssets` when files are unchanged (#4435).
