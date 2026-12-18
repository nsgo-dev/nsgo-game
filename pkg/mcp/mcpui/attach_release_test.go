//go:build release

package mcpui_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcpui"
)

func TestReleaseAttachIsNoOp(t *testing.T) {
	b := mcp.New(mcp.Config{})
	before := len(b.Tools())
	if err := mcpui.Attach(b, mcpui.Config{}); err != nil {
		t.Fatalf("release Attach: %v", err)
	}
	if after := len(b.Tools()); after != before {
		t.Fatalf("release Attach registered %d tools, want 0", after-before)
	}
}
