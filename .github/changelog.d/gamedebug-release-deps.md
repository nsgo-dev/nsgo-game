### Changed

- `game/pkg/tooling/gamedebug`: `NetMonitor`, `NewNetMonitor`, `MonitorNet`, `MonitorNetBandwidth` and `MonitorRollback` moved to the new `game/pkg/tooling/gamedebug/netdebug` package (#4185).
- `game/pkg/tooling/gamedebug`: the network snapshot types use gamedebug's own `NetChannel`, `NetPeer`, `NetCaptureDirection`, `NetLinkStats` and `NetInboxStats` instead of netplay's (#4185).
- `game/pkg/tooling/gamedebug`: `AssertZeroAllocs` takes a `gamedebug.TB`, which `*testing.T`, `*testing.B` and `testing.TB` satisfy (#4185).
- `game/pkg/replay`: `Run` and `AssertEndState` take a `replay.TB`, which `*testing.T`, `*testing.B` and `testing.TB` satisfy (#4185).
- `game/pkg/gameplugin`: `Host.Console` is a `gameplugin.Console` interface, which `*gamedebug.Console` implements through its new `HasCommand` method (#4185).

### Fixed

- `game/pkg/tooling/gamedebug`, `game/pkg/gameplugin`, `game/pkg/mcp`: release builds, including the starter template's, no longer link the `testing` package, netplay, or its WebTransport, QUIC and TLS stack (#4185).
