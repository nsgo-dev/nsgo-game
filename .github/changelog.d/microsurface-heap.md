### Changed

- `pkg/render3d/lightbake`: a camera path no longer allocates memory, which takes about a third off `RenderCamera`'s time on many cores (#5339).
