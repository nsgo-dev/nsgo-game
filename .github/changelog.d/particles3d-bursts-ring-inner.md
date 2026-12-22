### Added

- `game/particles`: 3D emitters and `particles3d` files schedule bursts with `Emitter3DConfig.Bursts` (`bursts`, including `countMax` and `probability`), fired by `Step` on the CPU and GPU simulators and restarted by `Emitter3D.RestartBursts` or by `scenemodel.Built.StartEmitter` on a stopped emitter, and `RingThick3D` (`innerRadius`) emits over an annulus or disc (#4115).
