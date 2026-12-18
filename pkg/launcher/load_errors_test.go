package launcher_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
)

func TestParseConfigLoadErrors(t *testing.T) {
	t.Run("empty document", func(t *testing.T) {
		_, err := launcher.ParseConfig([]byte("   \n"))
		loaderrtest.Expect(t, err, "", 1)
	})

	t.Run("missing version", func(t *testing.T) {
		data := []byte("language: en\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 1)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextraField: true\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("duplicate key", func(t *testing.T) {
		data := []byte("version: 1\nlanguage: en\nlanguage: zh-CN\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 3)
	})

	t.Run("trailing document", func(t *testing.T) {
		data := []byte("version: 1\n---\nversion: 1\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 1)
	})

	t.Run("invalid language", func(t *testing.T) {
		data := []byte("version: 1\nlanguage: fr-FR\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "language")
	})

	t.Run("invalid channel", func(t *testing.T) {
		data := []byte("version: 1\nupdateChannel: canary\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "updateChannel")
	})

	t.Run("invalid default target", func(t *testing.T) {
		data := []byte("version: 1\ndefaultTargets:\n  - web\n  - console\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "defaultTargets[1]")
	})

	t.Run("duplicate project id", func(t *testing.T) {
		data := []byte("version: 1\nprojects:\n  - id: a\n    name: A\n    path: ~/a\n    engine: v0.5.0\n  - id: a\n    name: B\n    path: ~/b\n    engine: v0.5.0\n")
		_, err := launcher.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "projects[1].id")
	})
}
