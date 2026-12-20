### Fixed

- `physics3d`: `SoftWorld`, convex hull building and heightfields built from images give the same results on arm64 as on amd64, and arm64 CI disassembles `physics3d` and `vehicle3d` to keep fused multiply-adds out (#4189).
