### Added

- `spatial`, `spatial/index`: added deterministic `QueryRay`, `QueryRayFirst`, `QuerySegment`, and `QueryConvex` (exact 2D SAT) queries to `Hash`, `Quadtree`, and `DynamicBVH`, plus `RayHit[ID]` (#4358).
- `spatial`, `spatial/index`: added zero-allocation `Quadtree.QueryPairs` emitting every overlapping unordered pair once in deterministic order (#4358).
- `spatial`, `spatial/index`: exported generic `DynamicBVH[ID]` with scale-adaptive fat AABBs, SAH insertion, AVL rotations, and the full query and pair-generation suite for mixed-scale and unbounded 2D worlds (#4358).
