### Added

- `online/gameserver`: schedule game callbacks on the `Host` goroutine via `Host.Do`, `Host.Call`, and `Host.OnDrain` serialized after disconnect sweeps, and expose loop liveness through `Host.LastDrain`, `Host.Alive`, `WithHostReadiness`, `HostCollector`, and automatic `Runner.Health` metrics (#3907).
