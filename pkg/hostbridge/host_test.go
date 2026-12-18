package hostbridge_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/hostbridge"
)

func TestEventNamesStable(t *testing.T) {
	names := map[string]string{
		"pause":           hostbridge.EventPause,
		"resume":          hostbridge.EventResume,
		"mute":            hostbridge.EventMute,
		"unmute":          hostbridge.EventUnmute,
		"loadingProgress": hostbridge.EventLoadingProgress,
		"loaded":          hostbridge.EventLoaded,
		"gameplayStart":   hostbridge.EventGameplayStart,
		"gameplayStop":    hostbridge.EventGameplayStop,
	}
	for want, got := range names {
		if got != want {
			t.Fatalf("host event name %q = %q", want, got)
		}
	}
}
