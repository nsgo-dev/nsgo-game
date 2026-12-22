//go:build release

package gamedebug

// CloneNetSnapshot returns the zero NetSnapshot in release builds.
func CloneNetSnapshot(NetSnapshot) NetSnapshot { return NetSnapshot{} }

// SetNet is a no-op in release builds.
func (*Overlay) SetNet(NetSnapshot) {}

// ClearNet is a no-op in release builds.
func (*Overlay) ClearNet() {}

// RefreshNet is a no-op in release builds.
func (*Overlay) RefreshNet() {}

// HasNet always returns false in release builds.
func (*Overlay) HasNet() bool { return false }

// NetSnapshot always returns the zero NetSnapshot in release builds.
func (*Overlay) NetSnapshot() NetSnapshot { return NetSnapshot{} }
