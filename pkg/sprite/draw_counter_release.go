//go:build release

package sprite

// Reset is a no-op in release builds.
func (*DrawCounter) Reset() {}

// Atlas is a no-op in release builds.
func (*DrawCounter) Atlas(int) {}

// Mesh is a no-op in release builds.
func (*DrawCounter) Mesh(int) {}

// Single is a no-op in release builds.
func (*DrawCounter) Single(string) {}

// Layer is a no-op in release builds.
func (*DrawCounter) Layer() {}

// Break is a no-op in release builds.
func (*DrawCounter) Break(string) {}

// DrawCalls always returns 0 in release builds.
func (*DrawCounter) DrawCalls() int { return 0 }

// Sprites always returns 0 in release builds.
func (*DrawCounter) Sprites() int { return 0 }

// Batches always returns 0 in release builds.
func (*DrawCounter) Batches() int { return 0 }

func (*Batch) recordSingleBreak(*Sprite) {}
func (*Batch) recordSingleReason(string) {}
func (*Batch) recordAlphaChange()        {}
func (*Batch) recordShaderChange()       {}
func (*Batch) recordLone()               {}
func (*Batch) recordAtlas(int)           {}
func (*Batch) recordMesh(int)            {}
