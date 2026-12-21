// Package thumbcache is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package thumbcache renders and disk-caches square asset thumbnails off the UI goroutine
// for the scene editor's Asset Drawer and 3D model browsers. It supports 3D models
// (.glb, .gltf, .obj, .stl, and built-in mesh primitives), PBR materials (*.material.yaml),
// 2D and 3D particle emitters (*.particles.yaml, *.particles3d.yaml), prefabs (*.prefab.yaml),
// and images/textures (.png, .jpg, .jpeg, .gif, .bmp, .webp, .ktx2, .aseprite/.ase).
//
// All file I/O, decoding, and software-GPU rendering execute on a bounded worker pool that
// reuses one gpu.SoftwareRenderer per worker. Rendered PNGs are persisted in a content- and
// dependency-hashed disk cache with atomic writes and LRU byte-budget eviction so reopening
// a project or reloading unchanged assets performs zero redundant software-GPU renders.
package thumbcache
