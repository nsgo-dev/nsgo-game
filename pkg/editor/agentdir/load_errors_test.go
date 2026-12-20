package agentdir_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/agentdir"
)

func TestDecodeCacheLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nagents:\n  - name: codex\n    path: /bin/codex\n    signIn: unknown\n    shell: zsh\n    checked: 2026-11-29T10:00:00Z\n")
		_, err := agentdir.DecodeCache(data)
		loaderrtest.Expect(t, err, "", 6)
	})
	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("agents: []\nversion: 2\n")
		_, err := agentdir.DecodeCache(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
	t.Run("unknown sign-in state", func(t *testing.T) {
		data := []byte("version: 1\nagents:\n  - name: codex\n    path: /bin/codex\n    signIn: maybe\n    checked: 2026-11-29T10:00:00Z\n")
		_, err := agentdir.DecodeCache(data)
		loaderrtest.ExpectField(t, err, "", data, "signIn")
	})
	t.Run("model id with shell metacharacters", func(t *testing.T) {
		data := []byte("version: 1\nagents:\n  - name: codex\n    path: /bin/codex\n    signIn: unknown\n    models:\n      - id: \"gpt; touch pwned\"\n    checked: 2026-11-29T10:00:00Z\n")
		_, err := agentdir.DecodeCache(data)
		loaderrtest.ExpectField(t, err, "", data, "id")
	})
	t.Run("model id that reads as a flag", func(t *testing.T) {
		data := []byte("version: 1\nagents:\n  - name: codex\n    path: /bin/codex\n    signIn: unknown\n    models:\n      - id: \"--dangerously-skip-permissions\"\n    checked: 2026-11-29T10:00:00Z\n")
		_, err := agentdir.DecodeCache(data)
		loaderrtest.ExpectField(t, err, "", data, "id")
	})
	t.Run("effort level that reads as a flag", func(t *testing.T) {
		data := []byte("version: 1\nagents:\n  - name: codex\n    path: /bin/codex\n    signIn: unknown\n    models:\n      - id: gpt-5\n        effort:\n          - \"-x\"\n    checked: 2026-11-29T10:00:00Z\n")
		_, err := agentdir.DecodeCache(data)
		loaderrtest.ExpectField(t, err, "", data, "effort")
	})
	t.Run("effort level over the length limit", func(t *testing.T) {
		data := []byte("version: 1\nagents:\n  - name: codex\n    path: /bin/codex\n    signIn: unknown\n    models:\n      - id: gpt-5\n        effort:\n          - " + strings.Repeat("x", 129) + "\n    checked: 2026-11-29T10:00:00Z\n")
		_, err := agentdir.DecodeCache(data)
		loaderrtest.ExpectField(t, err, "", data, "effort")
	})
	t.Run("second document", func(t *testing.T) {
		_, err := agentdir.DecodeCache([]byte("version: 1\n---\nversion: 1\n"))
		loaderrtest.Expect(t, err, "", 2)
	})
}
