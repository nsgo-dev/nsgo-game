### Added

- `game/pkg/physics3d`: `CharacterController` adds `CanResize`/`TryResize` clearance checks, `Mass`, `MaxPushForce`, contact-point wall pushing and dynamic `GroundBody` downward weight loading, `SubmergedFraction`/`InFluid`/`FluidVelocity` reporting, configurable `UpDirection`, independent `FloorSnapLength`, `FloorStopOnSlope`/`FloorConstantSpeed`/`SlideOnCeiling` toggles, `SlideCollision` / `MoveResult.SlideCollisions`, and broadphase-backed `collectOverlaps` (#4376).

### Changed

- `game/pkg/physics3d`: `MoveResult` now includes `SlideCollisions []SlideCollision` (making `MoveResult` non-comparable), and `NewCharacterController` initializes `UpDirection` to `(0, 1, 0)`, `FloorSnapLength` to `0.35`, and `FloorStopOnSlope`/`FloorConstantSpeed`/`SlideOnCeiling` to `true` (#4376).
- `game/pkg/physics3d`: `NewCharacterController` leaves `Mass` at `0`, so a default character gets no fluid buoyancy, puts no weight on dynamic `GroundBody` floors, and pushes only through `PushForce`; set `Mass` to enable buoyancy, ground weight and mass-aware pushing (#4476, #4491).

### Fixed

- `game/pkg/physics3d`: `CharacterController.Move` now passes `CharacterController.Mass` into `evaluateShapeAreasForCharacter` and integrates `BuoyancyAccel` so characters with a positive `Mass` receive real Archimedes buoyancy in fluid `AreaSettings` triggers, and `resolveMatchedAreas3D` reports `FluidVelocity` even when `FluidLinearDrag` is zero (#4376).
