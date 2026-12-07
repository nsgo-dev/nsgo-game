### Added

- `render3d`: `ExtractEmissiveClusterLights`, `SelectBudgetedClusterLights`, and `EmissiveLightSelector` cluster static self-emissive triangle meshes into deterministic, area-weighted `ClusterLight` point emitters with outward normal offsets and zero-allocation per-frame distance/category budget selection for `ClusteredLightSystem`.
