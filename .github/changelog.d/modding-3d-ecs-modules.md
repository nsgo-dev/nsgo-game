### Added

- `game/entities`: `World.QueryCodec(with, without)` dynamically queries live entities by registered component codec name in deterministic dense order with zero reflection and `ErrUnknownCodec` validation (#4427).
- `game/modding/modstd`: opt-in capability-gated standard TSX mod modules (`game/ecs`, `game/scene3d`, `game/physics3d`, `game/anim3d`, `game/material`, `game/ai`) with TypeScript declaration export via `modding.WriteModAPIDTS` and full 2D `game.spawn` compatibility (#4427).
