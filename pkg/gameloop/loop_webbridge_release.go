//go:build release

package gameloop

import "github.com/nsgo-dev/nsgo/core"

// attachWebBridge is a no-op in release builds so shipped web games neither link webmcpbridge nor expose window.__nsgoMCP.
func (l *Loop) attachWebBridge(*core.Scope) func() {
	return func() {}
}
