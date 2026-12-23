### Changed

- `pkg/render3d/lightbake`: GPU `RayQuery` lightmap and probe bakes now evaluate textured diffuse/emissive materials (with per-material UV transforms, wrap/filter modes, and sRGB decoding), vertex colors, object-space triplanar projection, and spot light projector cookies directly on GPU without falling back to CPU, and report the tracing backend in `Stats.Device` / `Stats.FallbackReason` (#4844).
