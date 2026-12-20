// Package netdebug is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package netdebug feeds netplay traffic into the gamedebug overlay: NetMonitor wraps a netplay.Transport and builds the gamedebug.NetSnapshot the network inspector panel shows, and MonitorNet, MonitorNetBandwidth and MonitorRollback register netplay counters on a gamedebug.Monitors registry.
//
// It is separate from pkg/tooling/gamedebug so that games which never use netplay, and the release builds of every game, do not link netplay and the WebTransport, QUIC and TLS stack it brings in. Under -tags release, NewNetMonitor returns a zero-cost no-op stub whose Wrap returns the transport unchanged, and the monitor helpers register nothing.
package netdebug
