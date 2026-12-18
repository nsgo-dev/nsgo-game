package launcher_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) {
	nsgotest.Main(m)
}

func saveShot(t *testing.T, app *nsgotest.App, name string) {
	t.Helper()
	app.Screenshot("launcher/" + name)
}

// TestLauncherUIAllViewsAndOverlays exercises every view, filter, modal, popover,
// and keyboard shortcut of the NSGo Game Launcher at the 1440x900 desktop viewport.
func TestLauncherUIAllViewsAndOverlays(t *testing.T) {
	fixedNow := time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC)
	var copiedText string
	l := launcher.New(launcher.Options{
		SeedDefaults: true,
		Hooks: launcher.Hooks{
			Now:            func() time.Time { return fixedNow },
			RevealPath:     func(string) error { return nil },
			OpenURL:        func(string) error { return nil },
			CopyClipboard:  func(text string) error { copiedText = text; return nil },
			OpenEditor:     func(string, string, func(launcher.LogLevel, string), func(error)) error { return nil },
			RunAppDev:      func(string, string, string, func(launcher.LogLevel, string), func(error)) error { return nil },
			StopProcess:    func(string) error { return nil },
			RunAppCheck:    func(string, func(launcher.LogLevel, string)) error { return nil },
			BuildProject:   func(launcher.BuildRequest, func(launcher.LogLevel, string)) error { return nil },
			PublishProject: func(launcher.PublishRequest, func(launcher.LogLevel, string)) error { return nil },
			RunKiln:        func([]string, func(launcher.LogLevel, string)) error { return nil },
			RunCommand:     func(string, string, []string, func(launcher.LogLevel, string)) error { return nil },
			RunGameTool:    func(string, []string, func(launcher.LogLevel, string)) error { return nil },
			CheckUpdate:    func() (string, error) { return "v0.4.2", nil },
			LaunchGame:     func(launcher.LibraryGame, func(launcher.LogLevel, string), func(error)) error { return nil },
			RunDoctor: func(logf func(launcher.LogLevel, string)) error {
				logf(launcher.LogInfo, "go1.27.4 ok")
				return nil
			},
		},
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return launcher.LauncherView(cx, l)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:    core.OSMacOS,
		Idiom: core.IdiomDesktop,
		Dark:  true,
	}))
	app.Settle()

	// 1. Home (Game mode default -> switch to pure NSGo App mode -> inspect App detail -> switch back to Game mode)
	if !app.Exists("id:view-home") || !app.Exists("id:launcher-sidebar") || !app.Exists("id:launcher-status-bar") {
		t.Fatal("expected home workspace, sidebar, and status bar on initial launch")
	}
	if !app.Exists("id:home-project-row-orbit") || app.Exists("id:home-project-row-nsgo-notes") {
		t.Fatal("expected Game mode workspace to isolate Game rows from NSGo Apps")
	}
	saveShot(t, app, "01-home")
	app.Press("id:mode-switch-app")
	app.Settle()
	if !app.Exists("id:home-project-row-nsgo-notes") || app.Exists("id:home-project-row-orbit") {
		t.Fatal("expected App mode workspace to isolate NSGo App rows")
	}
	if app.Exists("id:nav-kiln") || app.Exists("id:nav-demos") || app.Exists("id:nav-library") || app.Exists("id:status-dl-btn") {
		t.Fatal("expected App mode to hide game-only navigation and downloads status")
	}
	app.Press("id:home-project-detail-nsgo-notes")
	app.Settle()
	if !app.Exists("id:proj-app-dev") || !app.Exists("id:proj-app-check") {
		t.Fatal("expected NSGo App detail actions (nsgo dev / nsgo check)")
	}
	saveShot(t, app, "19-nsgo-app-detail")
	app.Press("id:proj-back-home")
	app.Settle()
	app.Press("id:mode-switch-game")
	app.Settle()
	if !app.Exists("id:nav-kiln") || !app.Exists("id:nav-library") {
		t.Fatal("expected Game mode to restore game studio navigation")
	}

	// 2. Project Detail via pinned sidebar project
	app.Press("id:nav-pin-orbit")
	app.Settle()
	if !app.Exists("id:view-project") {
		t.Fatal("expected project detail view when clicking pinned project")
	}
	saveShot(t, app, "02-project-detail")

	// 3. Engines view + channel dropdown + uninstall confirmation modal
	app.Press("id:nav-engine")
	app.Settle()
	if !app.Exists("id:view-engine") || !app.Exists("id:engine-channel-select") {
		t.Fatal("expected engine management view with channel select")
	}
	l.SetEngineChannel(launcher.ChannelBeta)
	app.Settle()
	if !app.Exists("id:engine-beta-empty") {
		t.Fatal("expected beta empty state")
	}
	l.SetEngineChannel(launcher.ChannelStable)
	app.Settle()
	app.Press("id:engine-remove-n1207")
	app.Settle()
	if !app.Exists("id:modal-confirm-remove-engine") {
		t.Fatal("expected engine uninstall confirmation modal")
	}
	app.Press("id:engine-remove-cancel")
	app.Settle()
	if app.Exists("id:modal-confirm-remove-engine") {
		t.Fatal("expected engine uninstall modal to close on cancel")
	}
	saveShot(t, app, "03-engine")

	// 4. Kiln 3D Modeling workspace (lit, skeleton, isolate, shadow fix)
	app.Press("id:nav-kiln")
	app.Settle()
	if !app.Exists("id:view-kiln") {
		t.Fatal("expected kiln modeling view")
	}
	saveShot(t, app, "04-kiln")
	app.Press("id:kiln-node-bike")
	app.Settle()
	if !app.Exists("id:kiln-exit-isolate") {
		t.Fatal("expected isolate exit button when selecting bike")
	}
	app.Press("id:kiln-exit-isolate")
	app.Press("id:kiln-fix-shadow")
	app.Settle()
	if !app.Exists("id:kiln-check-passed") {
		t.Fatal("expected kiln check passed message after shadow fix")
	}
	// Close build log drawer opened by the Kiln run before proceeding to other screenshots.
	if app.Exists("id:status-log-drawer") {
		app.Press("id:status-log-toggle")
		app.Settle()
	}

	// 5. Examples Grid + Demo Detail Walkthrough
	app.Press("id:nav-demos")
	app.Settle()
	if !app.Exists("id:view-demos") {
		t.Fatal("expected demos grid view")
	}
	saveShot(t, app, "05-demos")
	app.Press("id:demo-open-cryptquest")
	app.Settle()
	if !app.Exists("id:view-demo-detail") {
		t.Fatal("expected demo detail view")
	}
	saveShot(t, app, "06-demo-detail")

	// 6. Templates catalog
	app.Press("id:nav-templates")
	app.Settle()
	if !app.Exists("id:view-templates") {
		t.Fatal("expected templates catalog view")
	}
	saveShot(t, app, "07-templates")

	// 7. Offline Docs reader
	app.Press("id:nav-docs")
	app.Settle()
	if !app.Exists("id:view-docs") || !app.Exists("id:doc-article-quickstart") {
		t.Fatal("expected offline docs view on quickstart article")
	}
	saveShot(t, app, "08-docs")

	// 8. Game Library + Game Detail
	app.Press("id:nav-library")
	app.Settle()
	if !app.Exists("id:view-library") {
		t.Fatal("expected game library view")
	}
	saveShot(t, app, "09-library")
	app.Press("id:lib-cover-starburst")
	app.Settle()
	if !app.Exists("id:view-game-detail") {
		t.Fatal("expected game detail view")
	}
	saveShot(t, app, "10-game-detail")

	// 9. Plugins view (Installed + Settings drawer + Catalog + Custom Plugin View + Install modal)
	app.Press("id:nav-plugins")
	app.Settle()
	if !app.Exists("id:view-plugins") {
		t.Fatal("expected plugins management view")
	}
	app.Press("id:plugin-settings-btn-git-workbench")
	app.Settle()
	if !app.Exists("id:plugin-settings-panel-git-workbench") {
		t.Fatal("expected inline settings panel for git-workbench")
	}
	saveShot(t, app, "16-plugins-installed")

	app.Press("id:plugins-tab-catalog")
	app.Settle()
	if !app.Exists("id:plugins-catalog-grid") {
		t.Fatal("expected plugins catalog grid")
	}
	saveShot(t, app, "17-plugins-catalog")

	if err := l.SetPluginEnabled("git-workbench", true); err != nil {
		t.Fatalf("enable git-workbench: %v", err)
	}
	app.Settle()
	app.Press("id:nav-plugin-view-git-workbench.overview")
	app.Settle()
	if !app.Exists("id:view-plugin-host") || !app.Exists("id:plugin-view-git-workbench") {
		t.Fatal("expected custom plugin host view for git-workbench")
	}
	saveShot(t, app, "18-plugin-custom-view")

	// 10. Profile view
	app.Press("id:nav-profile")
	app.Settle()
	if !app.Exists("id:view-profile") {
		t.Fatal("expected profile view")
	}
	saveShot(t, app, "11-profile")

	// 10. Settings view (hides main sidebar)
	app.Press("id:nav-settings")
	app.Settle()
	if !app.Exists("id:view-settings") {
		t.Fatal("expected settings view")
	}
	if app.Exists("id:launcher-sidebar") {
		t.Fatal("expected main sidebar to hide while in settings view")
	}
	saveShot(t, app, "12-settings")
	app.Press("id:settings-back")
	app.Settle()
	if !app.Exists("id:launcher-sidebar") {
		t.Fatal("expected main sidebar to return after leaving settings")
	}

	// 11. Command Palette + New Project modal + Build Log drawer + Downloads popover
	app.Press("id:nav-home")
	app.Settle()
	app.Press("id:header-cmd-trigger")
	app.Settle()
	if !app.Exists("id:modal-command-palette") {
		t.Fatal("expected command palette modal")
	}
	saveShot(t, app, "13-command-palette")
	app.Press("id:cmd-close-btn")
	app.Settle()

	app.Press("id:home-new-btn")
	app.Settle()
	if !app.Exists("id:modal-new-project") {
		t.Fatal("expected new project modal")
	}
	saveShot(t, app, "14-new-project")
	app.Press("id:np-kind-app")
	app.Settle()
	if !app.Exists("id:np-appid-input") {
		t.Fatal("expected Bundle ID input when switching New modal to NSGo App")
	}
	saveShot(t, app, "20-new-nsgo-app")
	app.Press("id:np-cancel-btn")
	app.Settle()

	if !app.Exists("id:status-log-drawer") {
		app.Press("id:status-log-toggle")
	}
	app.Press("id:status-dl-btn")
	app.Settle()
	if !app.Exists("id:status-log-drawer") || !app.Exists("id:popover-downloads") {
		t.Fatal("expected build log drawer and downloads popover")
	}
	if !app.Exists("id:status-log-copy") {
		t.Fatal("expected copy button in build log drawer")
	}
	app.Press("id:status-log-copy")
	app.Settle()
	if copiedText == "" || copiedText != l.LogsText() {
		t.Fatalf("expected build log copy button to copy full logs (%q), got %q", l.LogsText(), copiedText)
	}
	saveShot(t, app, "15-log-and-downloads")
}

func TestLauncherLightThemeVisualAcceptance(t *testing.T) {
	fixedNow := time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC)
	l := launcher.New(launcher.Options{
		SeedDefaults: true,
		Hooks:        launcher.Hooks{Now: func() time.Time { return fixedNow }},
	})
	l.SetTheme(launcher.ThemeLight)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return launcher.LauncherView(cx, l)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	if !app.Exists("id:header-theme-btn") {
		t.Fatal("expected header theme toggle button")
	}
	saveShot(t, app, "light-01-home")

	app.Press("id:nav-engine")
	app.Settle()
	saveShot(t, app, "light-02-engine")

	app.Press("id:nav-templates")
	app.Settle()
	saveShot(t, app, "light-03-templates")

	app.Press("id:nav-settings")
	app.Settle()
	if !app.Exists("id:settings-theme-light") || !app.Exists("id:settings-theme-dark") || !app.Exists("id:settings-theme-system") {
		t.Fatal("expected light/dark/system theme buttons in general settings")
	}
	saveShot(t, app, "light-04-settings")

	// Toggle back to dark via header button and verify state flips.
	app.Press("id:header-theme-btn")
	app.Settle()
	if l.Theme() != launcher.ThemeDark {
		t.Fatalf("expected header theme toggle to switch light -> dark, got %q", l.Theme())
	}
}
