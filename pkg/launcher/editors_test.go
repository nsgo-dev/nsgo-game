//go:build !js && !wasm

package launcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestInspectMacOSEditorBundleAndFetchReleases(t *testing.T) {
	tmp := t.TempDir()
	appPath := filepath.Join(tmp, "NSGo Game Editor.app")
	if err := os.MkdirAll(filepath.Join(appPath, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>CFBundleExecutable</key><string>NSGo Game Editor</string>
	<key>CFBundleShortVersionString</key><string>0.3.0</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(appPath, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(appPath, "Contents", "MacOS", "NSGo Game Editor")
	if err := os.WriteFile(binPath, []byte{0xcf, 0xfa, 0xed, 0xfe}, 0o755); err != nil {
		t.Fatal(err)
	}

	ed, ok := inspectMacOSEditorBundle(appPath, "system:"+appPath, "system", "")
	if !ok {
		t.Fatalf("expected inspectMacOSEditorBundle to succeed")
	}
	if ed.Version != "v0.3.0" || ed.Executable != binPath || ed.Source != "system" {
		t.Fatalf("unexpected inspected editor: %+v", ed)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/nsgo-dev/nsgo-game/releases":
			_, _ = w.Write([]byte(`[
				{
					"tag_name": "v0.3.0",
					"html_url": "https://github.com/nsgo-dev/nsgo-game/releases/tag/v0.3.0",
					"assets": [
						{"name": "appcast-macos_arm64.xml", "size": 500, "browser_download_url": "https://example.invalid/appcast.xml"},
						{"name": "nsgo-game-editor-0.3.0-macos-arm64.dmg", "size": 81000000, "browser_download_url": "https://example.invalid/editor-0.3.0.dmg"},
						{"name": "nsgo-game-editor-0.3.0-macos-arm64.dmg.sha256", "size": 90, "browser_download_url": "https://example.invalid/editor-0.3.0.dmg.sha256"},
						{"name": "nsgo-game-editor-0.3.0-windows-x64-setup.exe", "size": 64000000, "browser_download_url": "https://example.invalid/editor-0.3.0.exe"}
					]
				}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rels, err := fetchEditorReleasesFromAPI(context.Background(), srv.URL, "darwin", "arm64")
	if err != nil {
		t.Fatalf("fetchEditorReleasesFromAPI failed: %v", err)
	}
	if len(rels) != 1 || rels[0].Tag != "v0.3.0" || rels[0].Asset == nil || rels[0].Asset.Name != "nsgo-game-editor-0.3.0-macos-arm64.dmg" {
		t.Fatalf("unexpected editor releases: %+v", rels)
	}
}

func TestLauncherEditorManagementLifecycleAndDefaultRouting(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "launcher.yaml")
	projDir := filepath.Join(tmp, "mygame")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var launchedExec, launchedDir string
	removedID := ""
	managed := []EditorInstall{
		{ID: "system:/Applications/NSGo Game Editor.app", Version: "v0.3.0", Source: "system", Path: "/Applications/NSGo Game Editor.app", Executable: "/Applications/NSGo Game Editor.app/Contents/MacOS/NSGo Game Editor"},
		{ID: "builtin", Version: "builtin", Source: "builtin", Path: "NSGo Launcher"},
	}

	l := New(Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
		Hooks: Hooks{
			DiscoverEditors: func(engineDir, gameBin string) []EditorInstall {
				out := make([]EditorInstall, len(managed))
				copy(out, managed)
				return out
			},
			FetchEditorReleases: func() ([]EditorRelease, error) {
				return []EditorRelease{
					{
						Tag:     "v0.3.0",
						Version: "0.3.0",
						Asset:   &CommunityReleaseAsset{Name: "nsgo-game-editor-0.3.0-macos-arm64.dmg", Size: 80 << 20, DownloadURL: "https://example.invalid/0.3.0.dmg"},
					},
					{
						Tag:     "v0.2.2",
						Version: "0.2.2",
						Asset:   &CommunityReleaseAsset{Name: "nsgo-game-editor-0.2.2-macos-arm64.dmg", Size: 76 << 20, DownloadURL: "https://example.invalid/0.2.2.dmg"},
					},
				}, nil
			},
			InstallEditorRelease: func(rel EditorRelease, engineDir string, onProgress func(EditorDownloadProgress), logf func(LogLevel, string)) (EditorInstall, error) {
				if onProgress != nil {
					onProgress(EditorDownloadProgress{Tag: rel.Tag, Percent: 50, Stage: "downloading"})
					onProgress(EditorDownloadProgress{Tag: rel.Tag, Percent: 99, Stage: "installing"})
				}
				ed := EditorInstall{
					ID:         "managed:" + rel.Tag,
					Version:    rel.Tag,
					Source:     "managed",
					Path:       "~/NSGo/engines/editors/" + rel.Tag + "/NSGo Game Editor.app",
					Executable: filepath.Join(tmp, "editor-"+rel.Tag),
				}
				managed = append([]EditorInstall{ed}, managed...)
				return ed, nil
			},
			RemoveEditor: func(ed EditorInstall, engineDir string) error {
				removedID = ed.ID
				kept := managed[:0]
				for _, m := range managed {
					if m.ID != ed.ID {
						kept = append(kept, m)
					}
				}
				managed = kept
				return nil
			},
			LaunchEditorExecutable: func(id, execPath, projectDir string, logf func(LogLevel, string), onExit func(error)) error {
				launchedExec = execPath
				launchedDir = projectDir
				return nil
			},
		},
	})
	defer l.Close()

	l.mu.Lock()
	l.projects = append(l.projects, Project{ID: "p1", Kind: ProjectKindGame, Name: "Lantern", Path: projDir, Engine: "v0.5.0"})
	l.mu.Unlock()

	l.SetMode(ModeGame)
	l.Navigate(ViewEngine)
	l.SetEngineTab("editor")

	st := l.Editors()
	if st.DefaultID != "system:/Applications/NSGo Game Editor.app" {
		t.Fatalf("expected system standalone editor as default when installed, got %q", st.DefaultID)
	}
	if len(st.Releases) != 2 {
		t.Fatalf("expected 2 editor releases, got %d", len(st.Releases))
	}

	// Install v0.2.2 -> becomes managed default
	l.InstallEditorRelease("v0.2.2")
	st = l.Editors()
	if st.DefaultID != "managed:v0.2.2" || !l.IsEditorVersionInstalled("v0.2.2") {
		t.Fatalf("expected managed:v0.2.2 installed and default, got %+v", st)
	}

	// Opening a game project uses the active Default Editor executable directly!
	l.OpenProjectInEditor("p1")
	if launchedExec != filepath.Join(tmp, "editor-v0.2.2") || launchedDir != projDir {
		t.Fatalf("expected OpenProjectInEditor to launch managed editor %s on %s, got exec=%q dir=%q", filepath.Join(tmp, "editor-v0.2.2"), projDir, launchedExec, launchedDir)
	}

	// Default editor persists cleanly in launcher.yaml.
	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if reloaded.DefaultEditor != "managed:v0.2.2" {
		t.Fatalf("expected persisted defaultEditor=managed:v0.2.2, got %q", reloaded.DefaultEditor)
	}

	// Switch back to system editor and remove managed v0.2.2.
	l.SetDefaultEditor("system:/Applications/NSGo Game Editor.app")
	l.RemoveEditor("managed:v0.2.2")
	if removedID != "managed:v0.2.2" {
		t.Fatalf("expected managed:v0.2.2 removed, got %q", removedID)
	}
}

func TestEditorManagerLiveMacOSVisualAcceptance(t *testing.T) {
	outDir := os.Getenv("EDITOR_VISUAL_OUT")
	if outDir == "" {
		t.Skip("set EDITOR_VISUAL_OUT to capture live macOS Editor Manager screenshots")
	}
	l := New(Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: false,
		AsyncHooks:   true,
	})
	defer l.Close()
	l.SetMode(ModeGame)
	l.SetTheme(ThemeDark)
	l.Navigate(ViewEngine)
	l.SetEngineTab("editor")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return LauncherView(cx, l)
	}, nsgotest.Size(1440, 900))
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if len(l.Editors().Releases) > 0 && !l.Editors().Loading {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	app.Settle()
	time.Sleep(400 * time.Millisecond)
	app.Screenshot(filepath.Join(outDir, "01-editor-manager-dark"))

	l.SetTheme(ThemeLight)
	app.Settle()
	time.Sleep(400 * time.Millisecond)
	app.Screenshot(filepath.Join(outDir, "02-editor-manager-light"))
}
