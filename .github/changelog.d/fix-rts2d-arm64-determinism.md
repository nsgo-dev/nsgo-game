### Fixed

- `game/math2d`, `game/rts`, `game/fog`: the vector, rectangle, circle and affine helpers, crowd steering, flow fields, formations and fog cell lookups no longer let the arm64 compiler fuse a multiply and an add into one instruction, so an RTS simulation built on them steps to the same state on arm64 as on amd64, and the `rts2d` template's skirmish no longer ends in a loss on Apple silicon where its playthrough test expects a win (#3662).
- `game/ai`, `game/pathfind`: utility scores and the A*, HPA* and jump point search costs and heuristics round the same way on arm64 as on amd64 (#3662).
