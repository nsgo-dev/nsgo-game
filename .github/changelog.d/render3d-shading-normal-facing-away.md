### Fixed

- `render3d`, `scenemodel`: a normal-mapped or interpolated shading normal that faces away from the camera keeps its direct light, with N·V clamped instead of the BRDF returning zero, so baked LODs no longer show dark wedges at grazing angles, in the GPU shaders and `EvaluatePBR` alike (#4121).
