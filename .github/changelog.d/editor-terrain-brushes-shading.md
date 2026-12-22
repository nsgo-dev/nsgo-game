### Added

- `pkg/editor`: add `Ramp`, `Terrace`, `Noise`, `Erosion`, `Stamp`, and `Hole` 3D terrain sculpt brushes with deterministic sculpting, hole-mask persistence, and coalesced single-step undo/redo (#4408).
- `pkg/editor`: add direct 3D foliage and prop scatter brush (`ScatterBrush3D`) supporting painting and erasing explicit terrain foliage instances and surface-aligned 3D scene props onto both terrain and arbitrary 3D meshes (#4408).
- `pkg/editor`: add `Overdraw`, `UV Checker`, `Lightmap Texel Density`, and `CSM Cascades` diagnostic shading modes to the 3D viewport with isolated GPU pipelines and zero-leak cleanup (#4408).
