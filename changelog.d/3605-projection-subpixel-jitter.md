### Added

- `pkg/scene3d`: `Projection.Jitter` (full-frame NDC offset, `+X` right, `+Y` up), `ProjectionJitterFromPixels` and `Camera.SetSubPixelJitter` apply deterministic sub-pixel projection jitter for accumulation and temporal antialiasing across perspective and orthographic cameras; `Projection.Matrix` applies `Jitter` before `Region` without touching depth, zero jitter stays bit-for-bit identical, non-finite inputs resolve to 0, and `FullMatrix`/`FullProjMatrix`/`FullViewProj` ignore `Jitter` so shadow cascades and LOD selection stay steady across samples (#3605).
