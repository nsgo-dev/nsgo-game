package editor

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/diaglog"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrNoDiagnosticsDestination is returned by ExportDiagnostics when the editor has no window to show the save dialog in; WriteDiagnostics writes the same zip to any io.Writer.
var ErrNoDiagnosticsDestination = errors.New("editor: no window to save diagnostics from")

// DiagnosticsDataDirName is the editor's directory under the user cache directory; its logs subdirectory holds the diagnostics logs.
const DiagnosticsDataDirName = "nsgo-game-editor"

// DefaultDiagnosticsLogDir returns <UserCacheDir>/nsgo-game-editor/logs, where the editor keeps its diagnostics logs.
func DefaultDiagnosticsLogDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, DiagnosticsDataDirName, "logs"), nil
}

// diagnosticsLogDir is DiagnosticsLogDir when set, else DefaultDiagnosticsLogDir.
func (e *Editor) diagnosticsLogDir() (string, error) {
	if e.DiagnosticsLogDir != "" {
		return e.DiagnosticsLogDir, nil
	}
	return DefaultDiagnosticsLogDir()
}

// DiagnosticsFileName is the name Export Diagnostics suggests for a zip written at now: nsgo-game-editor-diagnostics-<UTC date and time>.zip.
func DiagnosticsFileName(now time.Time) string {
	return "nsgo-game-editor-diagnostics-" + now.UTC().Format("20060102T150405Z") + ".zip"
}

// DiagnosticsRedactor returns the redactor the editor applies to its diagnostics: the user's home directory, the open project's root and the editor's data directory become placeholders, and the built-in agent's API key, when the first-run screen, the editor's secret store or an explicitly set Keychain holds one, is masked as an exact value.
func (e *Editor) DiagnosticsRedactor() diaglog.Redactor {
	var r diaglog.Redactor
	if e.ProjectPath != "" {
		r.Project = filepath.Dir(e.ProjectPath)
	}
	if home, err := os.UserHomeDir(); err == nil {
		r.Home = home
	}
	if dir, err := e.diagnosticsLogDir(); err == nil {
		r.Data = filepath.Dir(dir)
	}
	if key := strings.TrimSpace(e.FirstRunAPIKey()); key != "" {
		r.Secrets = append(r.Secrets, key)
	}
	activeAcc := e.ActiveBuiltInAPIKeyAccount()
	accounts := []string{DefaultAgentAPIKeyAccount}
	if activeAcc != DefaultAgentAPIKeyAccount {
		accounts = append(accounts, activeAcc)
	}
	if store := e.agentSecretsStore(); store != nil {
		for _, acc := range accounts {
			if key, ok, err := store.Get(agentSecretStoreAccount(acc)); err == nil && ok && strings.TrimSpace(key) != "" {
				r.Secrets = append(r.Secrets, strings.TrimSpace(key))
			}
		}
	} else if e.Keychain != nil {
		for _, acc := range accounts {
			if key, err := e.Keychain.Get(AgentKeychainServiceName, acc); err == nil && strings.TrimSpace(key) != "" {
				r.Secrets = append(r.Secrets, strings.TrimSpace(key))
			}
		}
	}
	return r
}

// diagnosticsManifest describes this editor build, its platform and the open project's game.yaml version.
func (e *Editor) diagnosticsManifest() diaglog.Manifest {
	m := diaglog.Manifest{Version: diaglog.ManifestVersion, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			switch dep.Path {
			case "github.com/nsgo-dev/nsgo-game":
				m.EditorVersion = dep.Version
			case "github.com/nsgo-dev/nsgo":
				m.NSGoVersion = dep.Version
			}
		}
		if info.Main.Path == "github.com/nsgo-dev/nsgo-game" {
			m.EditorVersion = info.Main.Version
		}
	}
	if e.Project != nil {
		m.ProjectVersion = e.Project.Version
	}
	return m
}

// WriteDiagnostics writes the diagnostics zip to w: the rotated logs in the diagnostics log directory, run through DiagnosticsRedactor again, and a manifest.yaml describing the editor, its platform and the files.
func (e *Editor) WriteDiagnostics(w io.Writer) error {
	dir, err := e.diagnosticsLogDir()
	if err != nil {
		return err
	}
	return diaglog.Export(dir, w, e.diagnosticsManifest(), e.DiagnosticsRedactor())
}

// ExportDiagnostics builds the diagnostics zip and opens the system's save dialog for it, reporting the saved path or the failure in the status bar. Nothing is uploaded. Without a window to show the dialog in, it returns ErrNoDiagnosticsDestination.
func (e *Editor) ExportDiagnostics() error {
	var buf bytes.Buffer
	if err := e.WriteDiagnostics(&buf); err != nil {
		e.reportStatusError(e.T("diagnostics.exportFailed", l10n.Param("error", err.Error())))
		return err
	}
	scope := e.scope
	if scope == nil || scope.Disposed() {
		return ErrNoDiagnosticsDestination
	}
	scope.SaveFile(core.SaveOptions{
		Name: DiagnosticsFileName(time.Now()),
		MIME: "application/zip",
		Data: buf.Bytes(),
	}, func(saved bool, path string, err error) {
		if err != nil {
			e.reportStatusError(e.T("diagnostics.exportFailed", l10n.Param("error", err.Error())))
			return
		}
		if !saved {
			return
		}
		e.Status = e.T("diagnostics.exported", l10n.Param("path", path))
		e.notify()
	})
	return nil
}
