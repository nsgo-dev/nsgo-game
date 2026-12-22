### Added

- `pkg/render3d`: add 3D pixel-art `PixelatedPass` (`RenderPixelatedPass`) with integer-divided low-resolution color/depth/optional view-normal targets, `SnapOrthoCameraToTexels` / `SnapPerspectiveCameraToTexels` / `TexelSnappedView` / `TexelSnappedCamera` texel-snapping helpers, depth-silhouette darkening, convex normal-crease highlighting, and crisp nearest-neighbor upscaling, plus `PostComposer`-compatible WGSL `HalftonePass`, `DotScreenPass`, and `GlitchPass` stylized post passes (#4310).
