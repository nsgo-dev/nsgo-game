package agentdir_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/agentdir"
)

// EncodeCache writes the editor's discovered agents as deterministic version 1 YAML; DecodeCache reads it back and validates every model ID before it reaches an agent's command line.
func ExampleEncodeCache() {
	cache := agentdir.Cache{Agents: []agentdir.Info{{
		Name:    "codex",
		Path:    "/usr/local/bin/codex",
		Version: "1.2.3",
		SignIn:  agentdir.SignedIn,
		Models:  []agentdir.Model{{ID: "gpt-5", Label: "GPT-5", Effort: []string{"low", "high"}}},
		Checked: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC),
	}}}

	data, err := agentdir.EncodeCache(cache)
	if err != nil {
		fmt.Println(err)
		return
	}
	decoded, err := agentdir.DecodeCache(data)
	fmt.Println(err, decoded.Version, len(decoded.Agents), decoded.Agents[0].Name, decoded.Agents[0].Models[0].ID)
	// Output: <nil> 1 1 codex gpt-5
}
