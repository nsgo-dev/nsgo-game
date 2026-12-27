package remotefile

// Waiters reports how many loads are waiting on l's in-flight fetch of the content with the given SHA-256, or 0 when none is in flight, so tests can wait for every load to join a shared fetch before acting on it.
func Waiters(l *Loader, sha256 string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if call := l.inFlight[sha256]; call != nil {
		return call.waiters
	}
	return 0
}
