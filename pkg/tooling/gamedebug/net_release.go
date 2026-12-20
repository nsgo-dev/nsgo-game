//go:build release

package gamedebug

// SetNet is a no-op in release builds.
func (*Overlay) SetNet(NetSnapshot) {}

// ClearNet is a no-op in release builds.
func (*Overlay) ClearNet() {}

// RefreshNet is a no-op in release builds.
func (*Overlay) RefreshNet() {}

// NetSnapshot always returns the zero NetSnapshot in release builds.
func (*Overlay) NetSnapshot() NetSnapshot { return NetSnapshot{} }
