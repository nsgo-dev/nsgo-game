package diaglog_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/diaglog"
)

func TestParseManifestLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nos: linux\narch: amd64\nentries: []\nuploadedTo: example\n")
		_, err := diaglog.ParseManifest(data)
		loaderrtest.Expect(t, err, "", 5)
	})

	t.Run("unknown entry field", func(t *testing.T) {
		data := []byte("version: 1\nos: linux\narch: amd64\nentries:\n  - name: editor.log\n    size: 10\n    sha: abc\n")
		_, err := diaglog.ParseManifest(data)
		loaderrtest.Expect(t, err, "", 7)
	})

	t.Run("future version", func(t *testing.T) {
		data := []byte("version: 2\nos: linux\narch: amd64\nentries: []\n")
		_, err := diaglog.ParseManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
}
