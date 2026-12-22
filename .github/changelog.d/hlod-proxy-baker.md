### Added

- `game/render3d`, `game/scenemodel`: add automated pure-Go HLOD proxy generation (`ClusterHLODObjects`, `BakeHLODCluster`, `HLODProxy.EncodeGLB`, `BakeSceneHLOD`) with spatial clustering, cluster-local merge, QEM decimation, deterministic UV chart packing, BVH-accelerated PBR atlas re-baking, single-draw `.glb` export, and `VisibilityFadeDependencies` wiring (#4399).
