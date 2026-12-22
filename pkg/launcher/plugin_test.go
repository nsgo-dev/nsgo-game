package launcher_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
	"github.com/nsgo-dev/nsgo/core"
)

func TestPluginManifestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*launcher.PluginManifest]{
		Decode:       launcher.ParsePluginManifest,
		Encode:       launcher.MarshalPluginManifest,
		Files:        []string{"testdata/launcher-plugin.yaml", "testdata/launcher-plugin-en.yaml"},
		Doc:          "launcher#plugin",
		VersionField: "manifestVersion",
	})
}

func TestParsePluginManifestLoadErrors(t *testing.T) {
	t.Run("empty document", func(t *testing.T) {
		_, err := launcher.ParsePluginManifest([]byte("   \n"))
		loaderrtest.Expect(t, err, "", 1)
	})
	t.Run("missing manifestVersion", func(t *testing.T) {
		data := []byte("id: foo\nname: Foo\napi: 1\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.Expect(t, err, "", 1)
	})
	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("manifestVersion: 99\nid: foo\nname: Foo\napi: 1\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "manifestVersion")
	})
	t.Run("invalid id", func(t *testing.T) {
		data := []byte("manifestVersion: 1\nid: Bad_ID\nname: Foo\napi: 1\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "id")
	})
	t.Run("unsupported api", func(t *testing.T) {
		data := []byte("manifestVersion: 1\nid: foo\nname: Foo\napi: 2\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "api")
	})
	t.Run("unknown permission", func(t *testing.T) {
		data := []byte("manifestVersion: 1\nid: foo\nname: Foo\napi: 1\npermissions:\n  - root.everything\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "permissions[0]")
	})
	t.Run("invalid setting type", func(t *testing.T) {
		data := []byte("manifestVersion: 1\nid: foo\nname: Foo\napi: 1\nsettings:\n  - key: k\n    label: K\n    type: number\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "settings[0].type")
	})
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("manifestVersion: 1\nid: foo\nname: Foo\napi: 1\nbogus: true\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.Expect(t, err, "", 5)
	})
	t.Run("duplicate key", func(t *testing.T) {
		data := []byte("manifestVersion: 1\nid: foo\nid: bar\nname: Foo\napi: 1\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.Expect(t, err, "", 3)
	})
	t.Run("trailing document", func(t *testing.T) {
		data := []byte("manifestVersion: 1\nid: foo\nname: Foo\napi: 1\n---\nmanifestVersion: 1\n")
		_, err := launcher.ParsePluginManifest(data)
		loaderrtest.Expect(t, err, "", 1)
	})
}

func TestPluginRegistrationLifecycleConsentAndPersistence(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: true,
		Hooks: launcher.Hooks{
			Now: func() time.Time { return time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC) },
		},
	})

	// Built-in plugins are registered and opt-in (disabled by default so the sidebar stays clean).
	rec, ok := l.PluginByID("git-workbench")
	if !ok || rec.Enabled {
		t.Fatalf("expected built-in git-workbench plugin disabled by default, got ok=%v enabled=%v", ok, rec.Enabled)
	}
	if len(l.PluginViews()) != 0 {
		t.Fatalf("expected no sidebar extension views before enabling plugins, got %d", len(l.PluginViews()))
	}
	if err := l.SetPluginEnabled("git-workbench", true); err != nil {
		t.Fatalf("SetPluginEnabled(git-workbench, true) failed: %v", err)
	}
	if len(l.PluginViews()) == 0 || len(l.PluginStatusItems()) == 0 || len(l.PluginProjectActions()) == 0 {
		t.Fatalf("expected active git-workbench contributions after enabling (views=%d status=%d actions=%d)",
			len(l.PluginViews()), len(l.PluginStatusItems()), len(l.PluginProjectActions()))
	}

	// API mismatch is rejected cleanly.
	if err := l.RegisterPlugin(launcher.Plugin{ID: "bad-api", Name: "Bad API", API: 99}); !errors.Is(err, launcher.ErrPluginAPIMismatch) {
		t.Fatalf("expected ErrPluginAPIMismatch, got %v", err)
	}

	// Duplicate ID is rejected cleanly.
	if err := l.RegisterPlugin(launcher.Plugin{ID: "git-workbench", Name: "Dup", API: launcher.PluginAPIVersion}); !errors.Is(err, launcher.ErrPluginDuplicate) {
		t.Fatalf("expected ErrPluginDuplicate, got %v", err)
	}

	// Contribution conflict is rejected atomically.
	if err := l.RegisterPlugin(launcher.Plugin{
		ID:   "cmd-conflict",
		Name: "Conflict",
		API:  launcher.PluginAPIVersion,
		Commands: []launcher.PluginCommand{
			{ID: "git-workbench.fetch-all", Title: "Dup Cmd", Run: func(*launcher.Launcher) {}},
		},
	}); !errors.Is(err, launcher.ErrPluginConflict) {
		t.Fatalf("expected ErrPluginConflict, got %v", err)
	}

	// Register a custom Go plugin with consent, settings, view, command, and event hooks.
	var enabledCount, disabledCount int
	var events []launcher.EventKind
	if err := l.RegisterPlugin(launcher.Plugin{
		ID:             "telemetry-panel",
		Name:           "Telemetry Panel",
		Description:    "Live event telemetry",
		Version:        "0.2.0",
		API:            launcher.PluginAPIVersion,
		RequireConsent: true,
		Permissions:    []launcher.PluginPermission{launcher.PermProjectsRead, launcher.PermUINav},
		Settings: []launcher.PluginSettingField{
			{Key: "mode", Label: "Mode", Type: launcher.SettingSelect, Default: "compact", Options: []string{"compact", "verbose"}},
			{Key: "enabledLog", Label: "Log", Type: launcher.SettingBool, Default: "true"},
		},
		Views: []launcher.PluginView{
			{ID: "telemetry.view", Title: "Telemetry", Render: func(*core.Scope, *launcher.Launcher) core.Node {
				return core.Text{Content: "telemetry"}
			}},
		},
		Commands: []launcher.PluginCommand{
			{ID: "telemetry.ping", Title: "Telemetry Ping", Subtitle: "telemetry", Run: func(l *launcher.Launcher) {
				l.Flash("telemetry-pong")
			}},
		},
		OnEnable:  func(*launcher.Launcher) error { enabledCount++; return nil },
		OnDisable: func(*launcher.Launcher) { disabledCount++ },
		OnEvent:   func(_ *launcher.Launcher, ev launcher.Event) { events = append(events, ev.Kind) },
	}); err != nil {
		t.Fatalf("RegisterPlugin: %v", err)
	}

	// Enabling before consent fails with ErrPluginConsentRequired.
	if err := l.SetPluginEnabled("telemetry-panel", true); !errors.Is(err, launcher.ErrPluginConsentRequired) {
		t.Fatalf("expected ErrPluginConsentRequired before approval, got %v", err)
	}
	if len(l.PluginProblems()) == 0 {
		t.Fatal("expected PluginProblems to report pending consent")
	}

	// Approving consent enables the plugin and invokes OnEnable.
	if err := l.ApprovePluginConsent("telemetry-panel"); err != nil {
		t.Fatalf("ApprovePluginConsent: %v", err)
	}
	if enabledCount != 1 {
		t.Fatalf("OnEnable calls = %d, want 1", enabledCount)
	}

	// Opening the custom plugin view and switching projects fires lifecycle events.
	l.OpenPluginView("telemetry.view")
	if l.View() != launcher.ViewPluginHost {
		t.Fatalf("view = %q, want %q", l.View(), launcher.ViewPluginHost)
	}
	l.OpenProjectDetail("orbit")
	if len(events) < 2 {
		t.Fatalf("expected plugin OnEvent callbacks, got %v", events)
	}

	// Command palette includes the enabled plugin's command.
	foundCmd := false
	for _, item := range l.CommandItems() {
		if item.Label == "Telemetry Ping" {
			foundCmd = true
			item.Run()
		}
	}
	if !foundCmd || l.Toast() != "telemetry-pong" {
		t.Fatalf("expected Telemetry Ping command in palette, found=%v toast=%q", foundCmd, l.Toast())
	}

	// Setting validation and persistence in launcher.yaml.
	if err := l.SetPluginSetting("telemetry-panel", "mode", "invalid"); err == nil {
		t.Fatal("expected invalid select option to fail")
	}
	if err := l.SetPluginSetting("telemetry-panel", "mode", "verbose"); err != nil {
		t.Fatalf("SetPluginSetting: %v", err)
	}
	if got := l.PluginSetting("telemetry-panel", "mode"); got != "verbose" {
		t.Fatalf("PluginSetting = %q, want verbose", got)
	}

	// Disabling invokes OnDisable.
	if err := l.SetPluginEnabled("telemetry-panel", false); err != nil {
		t.Fatalf("SetPluginEnabled(false): %v", err)
	}
	if disabledCount != 1 {
		t.Fatalf("OnDisable calls = %d, want 1", disabledCount)
	}

	// Verify launcher.yaml round-trips cleanly with persisted plugin state.
	loaded, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	foundSaved := false
	for _, sp := range loaded.Plugins {
		if sp.ID == "telemetry-panel" {
			foundSaved = true
			if !sp.ConsentApproved || sp.Enabled || sp.Settings["mode"] != "verbose" {
				t.Fatalf("unexpected saved plugin record: %+v", sp)
			}
		}
	}
	if !foundSaved {
		t.Fatalf("expected telemetry-panel persisted in launcher.yaml: %+v", loaded.Plugins)
	}
}

func TestPluginLocalDiscoveryCatalogAndProjectPlugins(t *testing.T) {
	pluginsRoot := t.TempDir()
	localDir := filepath.Join(pluginsRoot, "custom-deploy")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/launcher-plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, launcher.PluginManifestFileName), fixture, 0o644); err != nil {
		t.Fatal(err)
	}

	// Also place a Go gameplugin plugin.yaml in a sibling folder.
	gamePluginDir := filepath.Join(pluginsRoot, "healthkit")
	if err := os.MkdirAll(gamePluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gamePluginYAML := "manifestVersion: 1\nname: healthkit\nmodule: example.com/healthkit\ndescription: Health plugin\nengine: '>=0.4.0'\napi: 1\nentries:\n  runtime: example.com/healthkit\n"
	if err := os.WriteFile(filepath.Join(gamePluginDir, "plugin.yaml"), []byte(gamePluginYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	l := launcher.New(launcher.Options{
		PluginsDir:   pluginsRoot,
		SeedDefaults: true,
	})

	// Both local plugins should be discovered.
	if _, ok := l.PluginByID("custom-deploy"); !ok {
		t.Fatal("expected custom-deploy discovered from PluginsDir")
	}
	if _, ok := l.PluginByID("healthkit"); !ok {
		t.Fatal("expected healthkit plugin.yaml discovered from PluginsDir")
	}

	// Approve consent on custom-deploy and verify its command & project action work.
	if err := l.ApprovePluginConsent("custom-deploy"); err != nil {
		t.Fatalf("ApprovePluginConsent(custom-deploy): %v", err)
	}
	hasAction := false
	for _, act := range l.PluginProjectActions() {
		if act.ID == "custom-deploy.deploy" {
			hasAction = true
			act.Run(l, l.SelectedProject())
		}
	}
	if !hasAction {
		t.Fatal("expected custom-deploy.deploy project action after enabling")
	}

	// Install catalog template pack plugin and verify extra templates appear.
	beforeTpl := len(l.AllTemplates())
	if _, err := l.InstallCatalogPlugin("arcade-templates"); err != nil {
		t.Fatalf("InstallCatalogPlugin: %v", err)
	}
	if len(l.AllTemplates()) != beforeTpl+2 {
		t.Fatalf("expected +2 templates from arcade-templates, before=%d after=%d", beforeTpl, len(l.AllTemplates()))
	}

	// Uninstalling removes the templates cleanly.
	if err := l.UninstallPlugin("arcade-templates"); err != nil {
		t.Fatalf("UninstallPlugin: %v", err)
	}
	if len(l.AllTemplates()) != beforeTpl {
		t.Fatalf("expected templates restored after uninstall, got %d want %d", len(l.AllTemplates()), beforeTpl)
	}
}

func TestKilnBlenderSyncWorkflowAndErrorHandling(t *testing.T) {
	setupProject := func(t *testing.T, createScript bool, blendFiles []string) (string, string) {
		t.Helper()
		root := t.TempDir()
		scriptPath := filepath.Join(root, "tools", "blender", "export_glb.py")
		if createScript {
			if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(scriptPath, []byte("# stub export_glb.py\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, rel := range blendFiles {
			full := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("BLENDER"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root, scriptPath
	}

	type cmdCall struct {
		dir  string
		name string
		args []string
	}

	runExportCmd := func(t *testing.T, l *launcher.Launcher, proj launcher.Project) {
		t.Helper()
		for _, act := range l.PluginProjectActions() {
			if act.ID == "kiln-blender-sync.sync" {
				act.Run(l, proj)
				return
			}
		}
		t.Fatal("expected kiln-blender-sync.sync project action")
	}

	t.Run("exports blend files in order then runs game check", func(t *testing.T) {
		projDir, scriptPath := setupProject(t, true, []string{"art/crate.blend", "art/chars/hero.blend"})
		var calls []cmdCall
		var gameCalls [][]string

		l := launcher.New(launcher.Options{
			ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
			SeedDefaults: false,
			Hooks: launcher.Hooks{
				RunCommand: func(dir, name string, args []string, logf func(launcher.LogLevel, string)) error {
					calls = append(calls, cmdCall{dir: dir, name: name, args: slices.Clone(args)})
					return nil
				},
				RunGameTool: func(dir string, args []string, logf func(launcher.LogLevel, string)) error {
					gameCalls = append(gameCalls, slices.Clone(args))
					return nil
				},
			},
		})
		if _, err := l.InstallCatalogPlugin("kiln-blender-sync"); err != nil {
			t.Fatalf("InstallCatalogPlugin: %v", err)
		}
		if err := l.SetPluginSetting("kiln-blender-sync", "materialYAML", "true"); err != nil {
			t.Fatalf("SetPluginSetting(materialYAML): %v", err)
		}
		if err := l.SetPluginSetting("kiln-blender-sync", "importYAML", "true"); err != nil {
			t.Fatalf("SetPluginSetting(importYAML): %v", err)
		}

		// Verify command palette also exposes the export command.
		foundPaletteCmd := false
		for _, item := range l.CommandItems() {
			if strings.Contains(item.Label, "Blender") {
				foundPaletteCmd = true
				break
			}
		}
		if !foundPaletteCmd {
			t.Fatal("expected kiln-blender-sync command in command palette")
		}

		runExportCmd(t, l, launcher.Project{ID: "demo", Name: "Demo", Path: projDir})

		if len(calls) != 2 {
			t.Fatalf("blender calls = %d, want 2: %+v", len(calls), calls)
		}
		wantFirst := []string{
			"--background", filepath.Join(projDir, "art", "chars", "hero.blend"),
			"--python", scriptPath,
			"--",
			"--output", filepath.Join(projDir, "resources", "models", "chars", "hero.glb"),
			"--material-yaml",
			"--import-yaml",
		}
		if calls[0].name != "blender" || !slices.Equal(calls[0].args, wantFirst) {
			t.Fatalf("call[0] = (%q, %v), want (%q, %v)", calls[0].name, calls[0].args, "blender", wantFirst)
		}
		wantSecond := []string{
			"--background", filepath.Join(projDir, "art", "crate.blend"),
			"--python", scriptPath,
			"--",
			"--output", filepath.Join(projDir, "resources", "models", "crate.glb"),
			"--material-yaml",
			"--import-yaml",
		}
		if calls[1].name != "blender" || !slices.Equal(calls[1].args, wantSecond) {
			t.Fatalf("call[1] = (%q, %v), want (%q, %v)", calls[1].name, calls[1].args, "blender", wantSecond)
		}
		if len(gameCalls) != 1 || !slices.Equal(gameCalls[0], []string{"check"}) {
			t.Fatalf("gameCalls = %v, want [[check]]", gameCalls)
		}
	})

	t.Run("stops before game check when blender fails", func(t *testing.T) {
		projDir, _ := setupProject(t, true, []string{"art/crate.blend"})
		gameCalled := false
		l := launcher.New(launcher.Options{
			ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
			SeedDefaults: false,
			Hooks: launcher.Hooks{
				RunCommand: func(dir, name string, args []string, logf func(launcher.LogLevel, string)) error {
					return errors.New("exit status 1: blender binary not found")
				},
				RunGameTool: func(dir string, args []string, logf func(launcher.LogLevel, string)) error {
					gameCalled = true
					return nil
				},
			},
		})
		if _, err := l.InstallCatalogPlugin("kiln-blender-sync"); err != nil {
			t.Fatalf("InstallCatalogPlugin: %v", err)
		}
		runExportCmd(t, l, launcher.Project{ID: "demo", Name: "Demo", Path: projDir})
		if gameCalled {
			t.Fatal("expected game check to be skipped when blender export fails")
		}
		if !strings.Contains(l.Toast(), "blender binary not found") {
			t.Fatalf("expected error in toast, got %q", l.Toast())
		}
	})

	t.Run("reports missing configured export script cleanly", func(t *testing.T) {
		projDir, _ := setupProject(t, false, []string{"art/crate.blend"})
		blenderCalled := false
		l := launcher.New(launcher.Options{
			ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
			SeedDefaults: false,
			Hooks: launcher.Hooks{
				RunCommand: func(dir, name string, args []string, logf func(launcher.LogLevel, string)) error {
					blenderCalled = true
					return nil
				},
				RunGameTool: func(dir string, args []string, logf func(launcher.LogLevel, string)) error {
					return nil
				},
			},
		})
		if _, err := l.InstallCatalogPlugin("kiln-blender-sync"); err != nil {
			t.Fatalf("InstallCatalogPlugin: %v", err)
		}
		if err := l.SetPluginSetting("kiln-blender-sync", "exportScript", "missing/export_glb.py"); err != nil {
			t.Fatal(err)
		}
		runExportCmd(t, l, launcher.Project{ID: "demo", Name: "Demo", Path: projDir})
		if blenderCalled {
			t.Fatal("expected blender not to be invoked when export script is missing")
		}
		if !strings.Contains(l.Toast(), "exportScript") {
			t.Fatalf("expected missing exportScript message in toast, got %q", l.Toast())
		}
	})

	t.Run("reports missing blend files cleanly", func(t *testing.T) {
		projDir, _ := setupProject(t, true, nil)
		blenderCalled := false
		l := launcher.New(launcher.Options{
			ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
			SeedDefaults: false,
			Hooks: launcher.Hooks{
				RunCommand: func(dir, name string, args []string, logf func(launcher.LogLevel, string)) error {
					blenderCalled = true
					return nil
				},
				RunGameTool: func(dir string, args []string, logf func(launcher.LogLevel, string)) error {
					return nil
				},
			},
		})
		if _, err := l.InstallCatalogPlugin("kiln-blender-sync"); err != nil {
			t.Fatalf("InstallCatalogPlugin: %v", err)
		}
		runExportCmd(t, l, launcher.Project{ID: "demo", Name: "Demo", Path: projDir})
		if blenderCalled {
			t.Fatal("expected blender not to be invoked when no .blend files exist")
		}
		if !strings.Contains(l.Toast(), ".blend") {
			t.Fatalf("expected missing .blend error in toast, got %q", l.Toast())
		}
	})

	t.Run("expands tilde paths and discovers export script via RepoDir", func(t *testing.T) {
		fakeHome := t.TempDir()
		t.Setenv("HOME", fakeHome)
		t.Setenv("USERPROFILE", fakeHome)

		projAbs := filepath.Join(fakeHome, "mygame")
		if err := os.MkdirAll(filepath.Join(projAbs, "art"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projAbs, "art", "prop.blend"), []byte("BLENDER"), 0o644); err != nil {
			t.Fatal(err)
		}

		repoAbs := filepath.Join(fakeHome, "nsgo-repo")
		scriptAbs := filepath.Join(repoAbs, "tools", "blender", "export_glb.py")
		if err := os.MkdirAll(filepath.Dir(scriptAbs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(scriptAbs, []byte("# stub\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var gotDir, gotBin string
		var gotArgs []string
		l := launcher.New(launcher.Options{
			ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
			RepoDir:      "~/nsgo-repo",
			SeedDefaults: false,
			Hooks: launcher.Hooks{
				RunCommand: func(dir, name string, args []string, logf func(launcher.LogLevel, string)) error {
					gotDir, gotBin, gotArgs = dir, name, slices.Clone(args)
					return nil
				},
				RunGameTool: func(dir string, args []string, logf func(launcher.LogLevel, string)) error {
					return nil
				},
			},
		})
		if _, err := l.InstallCatalogPlugin("kiln-blender-sync"); err != nil {
			t.Fatalf("InstallCatalogPlugin: %v", err)
		}
		if err := l.SetPluginSetting("kiln-blender-sync", "blenderBin", "~/bin/blender"); err != nil {
			t.Fatal(err)
		}

		runExportCmd(t, l, launcher.Project{ID: "tilde", Name: "Tilde", Path: "~/mygame"})

		if gotDir != projAbs {
			t.Fatalf("run dir = %q, want expanded %q", gotDir, projAbs)
		}
		if gotBin != filepath.Join(fakeHome, "bin", "blender") {
			t.Fatalf("blender bin = %q, want expanded %q", gotBin, filepath.Join(fakeHome, "bin", "blender"))
		}
		if !slices.Contains(gotArgs, scriptAbs) {
			t.Fatalf("expected script path %q from RepoDir in args %v", scriptAbs, gotArgs)
		}
	})

	t.Run("rejects sourceDir and outputDir escaping project directory", func(t *testing.T) {
		projDir, _ := setupProject(t, true, []string{"art/crate.blend"})
		for _, tc := range []struct {
			key string
			val string
		}{
			{"sourceDir", "../outside"},
			{"outputDir", "../../escape"},
		} {
			blenderCalled := false
			l := launcher.New(launcher.Options{
				ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
				SeedDefaults: false,
				Hooks: launcher.Hooks{
					RunCommand: func(dir, name string, args []string, logf func(launcher.LogLevel, string)) error {
						blenderCalled = true
						return nil
					},
					RunGameTool: func(dir string, args []string, logf func(launcher.LogLevel, string)) error {
						return nil
					},
				},
			})
			if _, err := l.InstallCatalogPlugin("kiln-blender-sync"); err != nil {
				t.Fatalf("InstallCatalogPlugin: %v", err)
			}
			if err := l.SetPluginSetting("kiln-blender-sync", tc.key, tc.val); err != nil {
				t.Fatal(err)
			}
			runExportCmd(t, l, launcher.Project{ID: "demo", Name: "Demo", Path: projDir})
			if blenderCalled {
				t.Fatalf("expected %s=%q traversal to be rejected before running blender", tc.key, tc.val)
			}
			if !strings.Contains(l.Toast(), "escapes") {
				t.Fatalf("expected traversal error in toast for %s=%q, got %q", tc.key, tc.val, l.Toast())
			}
		}
	})
}
