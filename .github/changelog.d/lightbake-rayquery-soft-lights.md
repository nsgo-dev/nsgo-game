### Added

- `pkg/render3d/lightbake`: lightmap and probe bakes with point and spot lights of finite `Radius` and area lights with a narrowed `Spread` run on the ray-query device instead of falling back to the CPU (#5278).
