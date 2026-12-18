package diaglog_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/diaglog"
)

// Redact removes machine-local paths, held secrets and URL query strings from a line before it reaches a diagnostics log or the export zip.
func ExampleRedactor_Redact() {
	r := diaglog.Redactor{
		Home:    "/Users/" + "ada",
		Secrets: []string{"stored-agent-key"},
	}
	fmt.Println(r.Redact("agent key stored-agent-key read /Users/" + "ada/game/level_01.yaml from https://api.example.com/v1?token=abc"))
	// Output: agent key <redacted> read <home>/game/level_01.yaml from https://api.example.com
}
