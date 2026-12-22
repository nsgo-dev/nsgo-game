### Fixed

- `pkg/scenemodel`: `Renderer` accepts a `Built` after `BuildSoftBodies`, redraws `softBody3d` parts as `SoftBodyBridge.Step` deforms them, and uploads a new mesh when a cloth tears (#4764).
- `pkg/physics3d`: `SoftWorld.Step` looks up rigid-body pose history in constant time and prunes it in linear time, and `TearBrokenConstraints` returns after one pass over `Distances` when nothing new broke (#4764).
- `pkg/physics3d/gpuxpbd`: the CPU fallback no longer tears `BreakStretch`/`MaxForce` constraints, matching the GPU path (#4764).
