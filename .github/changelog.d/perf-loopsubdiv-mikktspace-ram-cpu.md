### Changed

- `mesh3d`, `internal/loopsubdiv`: reduce working-set memory, GC-churn allocations, and CPU cost in Loop subdivision and MikkTSpace tangent generation by eliminating intermediate midpoint attribute buffers, shrinking per-edge/per-triangle/per-group structs, using a stack-compact skin accumulator, replacing recursive group assignment with iterative fan walks, adding an exact O(k) default-threshold subgroup fast path, and caching one tightly bounded scratch slot across GC cycles.
