//go:build !release

package gameloop

import (
	"github.com/nsgo-dev/nsgo-game/internal/webmcpbridge"
	"github.com/nsgo-dev/nsgo/core"
)

// attachWebBridge registers the fallback Play-mode MCP tools for this loop in a js/wasm web build; it returns the unregister function and does nothing on other targets or release builds.
func (l *Loop) attachWebBridge(cx *core.Scope) func() {
	if l == nil || cx == nil {
		return func() {}
	}
	return webmcpbridge.RegisterLoop(cx.Post, webmcpbridge.LoopControl{
		Paused:         func() bool { return l.Paused },
		SetPaused:      l.SetPaused,
		TimeScale:      l.EffectiveTimeScale,
		SetTimeScale:   l.SetTimeScale,
		StepSeconds:    func() float64 { return l.StepDuration().Seconds() },
		StepRate:       l.StepRate,
		Steps:          l.Steps,
		ElapsedSeconds: l.ElapsedSeconds,
		StepNow:        l.StepNow,
	})
}
