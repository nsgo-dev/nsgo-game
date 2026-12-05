### Added

- `pkg/render3d/lightbake`: experimental `RenderCamera` and `RenderCameraImage` path-trace a `*scene3d.Camera`'s view of a built scene (perspective or orthographic) as an offline reference render beside the rasterizer, using every visible drawable and every light whose `bake` is not `off`, with output that is identical for any worker count (#3244).
- `game render`: `-renderer pathtrace` renders through that path tracer, with `-spp`, `-bounces` and `-seed`; `-renderer raster` stays the default (#3244).
