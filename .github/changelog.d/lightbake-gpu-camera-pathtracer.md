### Changed

- `pkg/render3d/lightbake`: accelerate GPU `RayQuery` `RenderCamera` with a full GPU compute PBR path tracer for eligible scenes and a sharded, double-buffered 64k-ray wavefront fallback across `Workers` for host-only shading features (#4843).
