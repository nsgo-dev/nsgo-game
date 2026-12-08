### Added

- `cutscene`: `kind: spring` timeline tracks give a chain of 3D scene objects (from `root` to `tip`) secondary motion with stiffness, drag, gravity, wind and sphere colliders on other scene objects; the simulation runs in fixed 1/60 s steps from each clip's start, so `Seek(t)` matches stepping at any frame rate, and clip `easeIn`/`easeOut` blend it over the unsimulated pose; `game check` refuses missing chain or collider objects, a `tip` not below `root`, non-uniformly scaled joints and colliders inside the chain, and `tooling/refs` lists the objects a spring track names (#3261).
