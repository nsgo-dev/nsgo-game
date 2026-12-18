package remote

import "github.com/nsgo-dev/nsgo-game/pkg/assets"

// Waiters reports how many loads are waiting on m's in-flight remote fetch of
// the content with the given SHA-256, or 0 when none is in flight, so tests can
// wait for every load to join a shared fetch before acting on it.
func Waiters(m *assets.Manager, sha256 string) int {
	if m == nil {
		return 0
	}
	rl, ok := m.RemoteLoader().(*remoteLoader)
	if !ok || rl == nil {
		return 0
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if call := rl.inFlight[sha256]; call != nil {
		return call.waiters
	}
	return 0
}
