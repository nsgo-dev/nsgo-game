package editor_test

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

func TestEditorSettingsFormatConformance(t *testing.T) {
	decode, encode := editor.ParseEditorSettings, editor.EncodeEditorSettings
	if runtime.GOOS == "windows" {
		// The reference pages show a Unix project folder, /home/you/games/dungeon-run, which is not an absolute path on Windows, so the settings refuse it there. Give it a drive while loading and take the drive off again while saving, so the example still checks that settings with an absolute project folder load and save to the same bytes.
		unix, windows := []byte("project: /"), []byte("project: C:/")
		decode = func(data []byte) (*editor.EditorSettings, error) {
			return editor.ParseEditorSettings(bytes.ReplaceAll(data, unix, windows))
		}
		encode = func(s *editor.EditorSettings) ([]byte, error) {
			data, err := editor.EncodeEditorSettings(s)
			return bytes.ReplaceAll(data, windows, unix), err
		}
	}
	formattest.Run(t, formattest.Format[*editor.EditorSettings]{
		Doc:        "editor#settings",
		Decode:     decode,
		Encode:     encode,
		Files:      []string{"testdata/settings.yaml", "testdata/settings_v2.yaml"},
		MaxVersion: editor.SettingsCurrentVersion,
	})
}
