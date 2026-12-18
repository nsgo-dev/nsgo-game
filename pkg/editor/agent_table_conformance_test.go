package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

func TestAgentDefinitionsFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*editor.AgentDefinitionsFile]{
		Doc:    "editor#agents",
		Decode: editor.ParseAgentDefinitions,
		Encode: editor.EncodeAgentDefinitions,
		Files:  []string{"testdata/agents.yaml"},
	})
}
