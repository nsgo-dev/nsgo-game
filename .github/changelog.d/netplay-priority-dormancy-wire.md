### Added

- `netplay`: add per-entity `SetPriority`, `SetPriorityFunc`, `SetUpdateFrequency`, `SetTickRate`, and `Dormancy` (`DormancyActive`/`DormancyDormant`/`DormancyFlush` via `SetDormancy`, `SetDormant`, `FlushDormancy`) on `ServerWorld` with priority-accumulator partial delta packing under `SetPeerBudget`, `PartialSnapshotsSent`/`EntitiesDeferred` stats, and zero per-tick snapshot cloning or diffing for dormant entities (#4410).
- `netplay`: add `GridInterest3D` (`PeerView3D`, uniform 3D cell grid, `MaxDistance`, `ConeHalfAngle`, `CloseRadius`, `Position`, and `Priority`) and optional `Position` / `Priority` helpers on 2D `GridInterest` (#4410).
- `netplay/wire`: add smallest-three quaternion compression (`QuantizeQuat`, `DequantizeQuat`, `QuatBitWidth`, `DefaultQuatBits`, `MaxQuatBits`) (#4410).
- `netplay/worldsync`: add `ReplicatorConfig.TransformExtractor` (`Position3D`, `EntityPosition`), dormancy/priority pass-throughs, bit-packed multi-scalar quantized layout codecs via `wire.BitWriter`, 4–5-byte smallest-three `"quat"` layout compression, and `WireFormatV2` ordinal-indexed component frames verified by `SchemaHash` (#4410).
