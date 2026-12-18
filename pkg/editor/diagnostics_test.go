package editor_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/diaglog"
)

func TestExportDiagnosticsCommandInHelp(t *testing.T) {
	ed := newTestEditor(t)
	for _, lang := range []editor.Language{editor.LanguageEnglish, editor.LanguageChinese} {
		if err := ed.SetLanguage(lang); err != nil {
			t.Fatal(err)
		}
		c, ok := ed.Command(editor.CmdExportDiagnostics)
		if !ok {
			t.Fatalf("lang=%v: %s is not registered", lang, editor.CmdExportDiagnostics)
		}
		if c.Label == "" || strings.HasPrefix(c.Label, "cmd.") || c.Description == "" || strings.HasPrefix(c.Description, "cmd.") {
			t.Fatalf("lang=%v: unlocalized command %+v", lang, c)
		}
		if c.Category != ed.T("cmd.category.help") {
			t.Fatalf("lang=%v: category = %q, want the Help category", lang, c.Category)
		}
	}
	_ = ed.SetLanguage(editor.LanguageEnglish)
	if _, ok := collectMenuItemsByPath(ed.ApplicationMenu())["Help > Export Diagnostics..."]; !ok {
		t.Fatal("Help menu has no Export Diagnostics item")
	}
}

func TestWriteDiagnosticsRedactsChildOutput(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		t.Skip("no home directory to redact")
	}
	const storedKey = "stored-agent-key-0123456789"
	const token = "eyJhbGciOiJIUzI1NiJ9.payload.signature"
	ed := newTestEditor(t)
	ed.DiagnosticsLogDir = t.TempDir()
	ed.AgentSecretStore = editor.NewMemorySecretStore(map[string]string{editor.AgentAPIKeySecretAccount: storedKey})

	// Write the stream unredacted, as a writer from before the key was known would have, so export has to redact it.
	w, err := diaglog.NewWriter(ed.DiagnosticsLogDir, "agent", diaglog.Redactor{}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	child := fmt.Sprintf("reading %s/project/game.yaml\nAuthorization: Bearer %s\nkey %s rejected\n", home, token, storedKey)
	if _, err := io.WriteString(w, child); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := ed.WriteDiagnostics(&buf); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, leak := range []string{home, token, storedKey} {
			if strings.Contains(string(data), leak) {
				t.Fatalf("%s leaks %q:\n%s", f.Name, leak, data)
			}
		}
		if f.Name == diaglog.ManifestName {
			m, err := diaglog.ParseManifest(data)
			if err != nil {
				t.Fatal(err)
			}
			if m.OS == "" || m.Arch == "" || m.GoVersion == "" || len(m.Entries) != 1 || m.Entries[0].Name != "agent.log" {
				t.Fatalf("manifest = %+v", m)
			}
		}
	}
	if strings.Join(names, ",") != "manifest.yaml,agent.log" {
		t.Fatalf("zip entries = %v", names)
	}
}

func TestExportDiagnosticsWithoutWindow(t *testing.T) {
	ed := newTestEditor(t)
	ed.DiagnosticsLogDir = t.TempDir()
	if err := ed.ExportDiagnostics(); !errors.Is(err, editor.ErrNoDiagnosticsDestination) {
		t.Fatalf("ExportDiagnostics() = %v, want ErrNoDiagnosticsDestination", err)
	}
}

func TestDiagnosticsFileName(t *testing.T) {
	at := time.Date(2026, 11, 29, 8, 5, 3, 0, time.FixedZone("JST", 9*3600))
	if got, want := editor.DiagnosticsFileName(at), "nsgo-game-editor-diagnostics-20261128T230503Z.zip"; got != want {
		t.Fatalf("DiagnosticsFileName = %q, want %q", got, want)
	}
}
