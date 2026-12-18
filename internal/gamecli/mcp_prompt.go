package gamecli

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

// mcpPromptHosts lists the agents `game mcp prompt -host` accepts, in the order its usage error names them.
var mcpPromptHosts = []string{"claude", "codex", "other"}

// mcpSetupPrompt returns the setup prompt `game mcp prompt` prints for host (claude, codex or other; empty means other); the text lives on editor.AgentSetupPrompt so the editor's Connect dialog copies the same steps.
func mcpSetupPrompt(host string) (string, error) {
	if host == "" {
		host = "other"
	}
	if !slices.Contains(mcpPromptHosts, host) {
		return "", usagef("unknown host %q (expected %s)", host, strings.Join(mcpPromptHosts, ", "))
	}
	return editor.AgentSetupPrompt(host)
}
