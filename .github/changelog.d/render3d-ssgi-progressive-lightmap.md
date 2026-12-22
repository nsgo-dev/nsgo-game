### Added

- `render3d`: add `SSGIPass` for real-time screen-space global illumination with hemisphere ray marching, spatiotemporal reprojection/clamping, edge-preserving à-trous denoising, and optional albedo-modulated compositing (#4309).
- `render3d`: add `ProgressiveLightMap` for interactive frame-budgeted GPU UV2 lightmap accumulation with soft jittered shadows, sky hemisphere AO, multi-bounce RSM color bleeding, seam dilation, and automatic scene/light invalidation (#4309).
