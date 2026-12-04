# Render timeline frames through one reusable scene renderer

`game render` now reuses a built scene, software device, and scene renderer while seeking a timeline for each frame. The old single-image entry point remains a build-and-render wrapper. This avoids rebuilding all models and GPU resources for every frame and keeps single-frame output on the existing path.
