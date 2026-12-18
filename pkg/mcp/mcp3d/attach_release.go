//go:build release

package mcp3d

import "github.com/nsgo-dev/nsgo-game/pkg/mcp"

// Attach is a compile-time no-op in release builds so 3D MCP inspection tools
// are omitted from shipped binaries.
func Attach(_ *mcp.Bridge, _ Config) error {
	return nil
}
