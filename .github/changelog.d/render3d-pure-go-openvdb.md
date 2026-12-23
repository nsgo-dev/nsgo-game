### Added

- `pkg/render3d`: pure-Go OpenVDB (`.vdb`) sparse volume reader (`LoadOpenVDB`, `LoadOpenVDBBytes`, `LoadOpenVDBFS`, `OpenVDBGrid`) with Blosc/zlib/active-mask decompression, transform decoding, and 3D texture / `FogVolumeDensityGrid` densification helpers (#4791).
