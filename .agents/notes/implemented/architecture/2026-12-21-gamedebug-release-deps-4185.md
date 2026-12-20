# Agent Note: Release builds of gamedebug, gameplugin and mcp link no testing or netplay

Status: implemented

## Problem

Games keep `pkg/tooling/gamedebug` and `pkg/mcp` wired in and rely on `-tags release` to strip them, yet the release stubs still linked heavy packages (#4185). `gc_release.go` imported `testing` for the no-op `AssertZeroAllocs(testing.TB, …)`. `types.go` named `netplay.Channel`, `PeerID`, `LinkStats`, `CaptureDirection` and `InboxStats` in the network snapshot types, and the release stubs of `NetMonitor` and `MonitorNet`/`MonitorRollback` took netplay values, so every release build linked the root `netplay` package and, through its WebTransport transport, `quic-go`, `http3`, `crypto/tls` and `net/http`. `pkg/gameplugin` imported `gamedebug` for `Host.Console *gamedebug.Console`, so the runtime plugin host linked all of it too. `pkg/replay`'s `Run` and `AssertEndState` took `testing.TB`, a second `testing` path into `pkg/mcp`'s release stub and the starter template.

## Decision

- `gamedebug` never imports netplay. The snapshot types use gamedebug's own `NetChannel` (with the same `String` names as `netplay.Channel`), `NetPeer`, `NetPeerBroadcast`, `NetCaptureDirection`, `NetLinkStats` and `NetInboxStats`. The last two copy their netplay counterparts field for field, so a plain type conversion translates them and a new netplay field fails to compile until gamedebug copies it.
- `pkg/tooling/gamedebug/netdebug` holds everything that must take netplay values: `NetMonitor`, `NewNetMonitor`, `MonitorNet`, `MonitorNetBandwidth` and `MonitorRollback`, with a `release` stub like gamedebug's. It registers monitors through the public `Monitors.Add` and the `MonitorName*` constants that stay in gamedebug. The overlay's network inspector panel (`Options.Net`, `SetNet`, `ClearNet`) stays in gamedebug and reads only the local types.
- `gamedebug.AssertZeroAllocs` takes `gamedebug.TB` (`Helper`, `Fatalf`) and `replay.Run`/`AssertEndState` take `replay.TB` (`Helper`, `Fatal`, `Fatalf`); `*testing.T`, `*testing.B` and `testing.TB` satisfy both, so callers are unchanged.
- `gameplugin.Host.Console` is the interface `gameplugin.Console` (`RegisterCommand`, `HasCommand`). `*gamedebug.Console` gains `HasCommand` in both builds, true for exactly the names `Commands` lists, and Install's conflict pre-flight asks it instead of copying `Commands()`.
- `internal/repocheck`'s `TestReleaseBuildsLinkNoTestingOrNetworkStack` runs `go list -json -tags release` natively and for js/wasm on `./pkg/tooling/gamedebug`, `./pkg/gameplugin`, `./pkg/mcp` and `template/template`, and fails on `testing`, `crypto/tls`, `net/http`, `pkg/online/netplay` or any `github.com/quic-go/` package in `Deps`.
- The versus2d template and its `internal/gamecli/_templates` copy register the four rollback monitors with `Monitors.Add` and the `MonitorName*` constants instead of calling `netdebug.MonitorRollback`: CI builds each template with `GOWORK=off` against the `game` release its `go.mod.tmpl` pins, which has no `netdebug`, and the constants and `Add` exist in both.

## Alternatives considered

- Keep `NetMonitor` in gamedebug with local parameter types and convert at the call site: `Wrap` has to return a `netplay.Transport`, so the type that wraps a transport cannot live in a package that must not import netplay.
- Split WebTransport out of the root `netplay` package: it would help every netplay importer, not only debug tooling, but release builds would still link the rest of netplay for types they never use, and it is a much wider change to a networking package.
- Move `AssertZeroAllocs` and the replay helpers into `*test` packages, as `random/randomtest` did for a stable package: these packages are Experimental, the local interface keeps every caller compiling unchanged, and a `*test` package would still leave the old names to deprecate.

## Consequences

- Release builds of the overlay, the MCP bridge, the plugin host and the starter template drop `testing`, netplay and its QUIC, HTTP/3 and TLS stack, which shrinks web and mini-game binaries and removes `testing`'s flag registration at startup; CI keeps it that way.
- Games that monitor netplay import `netdebug` and replace `gamedebug.NewNetMonitor`/`MonitorNet`/`MonitorNetBandwidth`/`MonitorRollback` with the `netdebug` names. Code that read `NetPeerStats.Link` or `NetSnapshot.Inbox` as netplay types now gets gamedebug's copies, with the same fields.
- `NetChannel.String` duplicates `netplay.Channel.String`; a netdebug test compares both over every byte value.
- `gameplugin.Host.Console` accepts any console with the two methods, and tests that call other `*gamedebug.Console` methods through it need a type assertion.
- The versus2d template can call `netdebug.MonitorRollback` once its `go.mod.tmpl` pins a release that has `netdebug`.
