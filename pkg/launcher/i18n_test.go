package launcher_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// chineseRunes returns the Han characters and CJK punctuation in s, the marks of a string that bypassed tr.
func chineseRunes(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF5E) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// newEnglishLauncher builds a launcher in real (non-seeded) mode with English selected and the built-in plugins registered, so every visible string comes from the launcher, its plugins or user input written in English, never from Chinese sample fixtures.
func newEnglishLauncher(t *testing.T, buildErr *error) *launcher.Launcher {
	t.Helper()
	return newEnglishLauncherWithPlugins(t, buildErr, "")
}

// newEnglishLauncherWithPlugins is newEnglishLauncher with pluginsDir scanned for local plugins when it is not empty.
func newEnglishLauncherWithPlugins(t *testing.T, buildErr *error, pluginsDir string) *launcher.Launcher {
	t.Helper()
	dir := t.TempDir()
	cfg := launcher.DefaultConfig()
	cfg.Language = launcher.LanguageEN
	cfg.EngineDir = filepath.Join(dir, "engines")
	cfg.GamesDir = filepath.Join(dir, "games")
	cfg.PinnedProjects = nil
	cfg.FavoriteGames = nil
	cfgPath := filepath.Join(dir, "launcher.yaml")
	if err := launcher.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	fixedNow := time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC)
	return launcher.New(launcher.Options{
		ConfigPath: cfgPath,
		PluginsDir: pluginsDir,
		Hooks: launcher.Hooks{
			Now: func() time.Time { return fixedNow },
			DiscoverEngines: func(string, []string) (launcher.EngineDiscovery, error) {
				return launcher.EngineDiscovery{Engines: []launcher.EngineInstall{{ID: "v0.5.0", Channel: "Stable", Version: "v0.5.0", Path: filepath.Join(dir, "engines", "v0.5.0")}}}, nil
			},
			CreateProject: func(req launcher.CreateProjectRequest) (string, error) {
				return filepath.Join(dir, "code", req.Name), nil
			},
			BuildProject: func(_ launcher.BuildRequest, logf func(launcher.LogLevel, string)) error {
				logf(launcher.LogInfo, "go vet ./... ok")
				return *buildErr
			},
			InspectGit:     func(string) launcher.GitRepoStatus { return launcher.GitRepoStatus{IsRepo: true, Branch: "main"} },
			DetectIdentity: func() launcher.LocalIdentity { return launcher.LocalIdentity{} },
			CheckUpdate:    func() (string, error) { return "v0.4.2", nil },
			RevealPath:     func(string) error { return nil },
			OpenURL:        func(string) error { return nil },
			CopyClipboard:  func(string) error { return nil },
			OpenEditor:     func(string, string, func(launcher.LogLevel, string), func(error)) error { return nil },
			RunAppCheck:    func(string, func(launcher.LogLevel, string)) error { return nil },
			StopProcess:    func(string) error { return nil },
			ClearCache:     func(func(launcher.LogLevel, string)) (int64, error) { return 0, nil },
			RunDoctor:      func(func(launcher.LogLevel, string)) error { return nil },
		},
	})
}

// TestEnglishUIHasNoChinese renders the main views and dialogs with English selected and fails on any Han character in their visible text, the toasts of common actions included.
func TestEnglishUIHasNoChinese(t *testing.T) {
	var buildErr error
	l := newEnglishLauncher(t, &buildErr)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return launcher.LauncherView(cx, l)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: true}))

	checkScreen := func(name string) {
		t.Helper()
		app.Settle()
		for _, txt := range app.Texts() {
			if han := chineseRunes(txt); han != "" {
				t.Errorf("%s: visible text %q contains Chinese %q", name, txt, han)
			}
		}
	}
	mustShow := func(screen, selector string) {
		t.Helper()
		if !app.Exists(selector) {
			t.Fatalf("%s: expected %s on screen", screen, selector)
		}
	}
	checkToast := func(action string) {
		t.Helper()
		toast := l.Toast()
		if toast == "" {
			t.Errorf("%s: expected a toast", action)
			return
		}
		if han := chineseRunes(toast); han != "" {
			t.Errorf("%s: toast %q contains Chinese %q", action, toast, han)
		}
		checkScreen(action)
		mustShow(action, "id:launcher-toast")
	}

	checkScreen("home (empty workspace)")
	mustShow("home (empty workspace)", "id:view-home")

	// New project dialog, its validation toasts, and creation.
	l.OpenNewProject("")
	checkScreen("new project dialog")
	mustShow("new project dialog", "id:np-tpl-starter")
	l.SetNewProjectName("")
	_ = l.CreateProject()
	checkToast("create project without a name")
	l.SetNewProjectName("bad/name!")
	_ = l.CreateProject()
	checkToast("create project with an invalid name")
	l.SetNewProjectName("star-hopper")
	if err := l.CreateProject(); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	checkToast("create project")
	checkScreen("project detail (new)")
	mustShow("project detail (new)", "id:view-project")

	l.OpenNewProject("")
	l.SetNewProjectName("star-hopper")
	_ = l.CreateProject()
	checkToast("create project with a duplicate name")
	l.CloseNewProject()

	// Build: success, then failure, with the build log drawer open and the status bar summary.
	sel := l.SelectedProject()
	l.StartBuild(sel.ID, launcher.TargetWeb)
	checkToast("build succeeds")
	if text, _ := l.LastBuildSummary(); chineseRunes(text) != "" {
		t.Errorf("status bar after a successful build: %q", text)
	}
	checkScreen("project detail with build log")
	mustShow("project detail with build log", "id:status-log-drawer")
	mustShow("project detail with build log", "id:status-last-build")
	buildErr = errors.New("compile error")
	l.StartBuild(sel.ID, launcher.TargetWeb)
	checkToast("build fails")
	if text, _ := l.LastBuildSummary(); chineseRunes(text) != "" {
		t.Errorf("status bar after a failed build: %q", text)
	}
	checkScreen("project detail after a failed build")

	l.Navigate(launcher.ViewHome)
	checkScreen("home")
	mustShow("home", "id:view-home")
	l.Navigate(launcher.ViewTemplates)
	checkScreen("templates")
	mustShow("templates", "id:view-templates")

	// Every template the new-project dialog lists is labeled in English.
	for _, tpl := range l.AllTemplates() {
		l.OpenNewProject(tpl.ID)
		checkScreen("new project dialog for " + tpl.ID)
		mustShow("new project dialog for "+tpl.ID, "id:np-tpl-"+tpl.ID)
		l.CloseNewProject()
	}

	l.StartEditProfile()
	l.SetProfileDraft("Aoi")
	l.SaveProfile()
	checkToast("save profile")
	l.ClearCache()
	checkToast("clear cache")

	// Built-in plugins: the sidebar view, the project actions, the command palette, the plugin list and the plugin settings. Built-in plugins are opt-in, so the test enables the ones whose contributions it checks.
	for _, id := range []string{"git-workbench", "steam-packager"} {
		if err := l.SetPluginEnabled(id, true); err != nil {
			t.Fatalf("SetPluginEnabled(%s): %v", id, err)
		}
		checkToast("enable built-in plugin " + id)
	}
	for _, cp := range l.CatalogPlugins() {
		if _, err := l.InstallCatalogPlugin(cp.ID); err != nil {
			t.Fatalf("InstallCatalogPlugin(%s): %v", cp.ID, err)
		}
		checkToast("install catalog plugin " + cp.ID)
	}
	l.Navigate(launcher.ViewHome)
	checkScreen("home with plugins")
	mustShow("home with plugins", "id:nav-plugin-view-git-workbench.overview")
	l.OpenPluginView("git-workbench.overview")
	checkScreen("git workbench view")
	mustShow("git workbench view", "id:view-plugin-host")
	l.OpenProjectDetail(sel.ID)
	checkScreen("project detail with plugin actions")
	for _, act := range l.PluginProjectActions() {
		mustShow("project detail with plugin actions", "id:proj-plugin-act-"+act.ID)
	}
	l.OpenCommandPalette()
	checkScreen("command palette")
	mustShow("command palette", "id:modal-command-palette")
	for _, item := range l.CommandItems() {
		if han := chineseRunes(item.Group + item.Label + item.Hint); han != "" {
			t.Errorf("command palette entry %q / %q / %q contains Chinese %q", item.Group, item.Label, item.Hint, han)
		}
	}
	l.CloseCommandPalette()
	l.Navigate(launcher.ViewPlugins)
	for _, tab := range []string{"installed", "catalog", "project"} {
		l.SetPluginsTab(tab)
		checkScreen("plugins tab " + tab)
	}
	l.SetPluginsTab("installed")
	for _, rec := range l.Plugins() {
		if len(rec.Settings) == 0 {
			continue
		}
		l.TogglePluginSettingsDrawer(rec.ID)
		checkScreen("plugin settings of " + rec.ID)
		mustShow("plugin settings of "+rec.ID, "id:plugin-settings-panel-"+rec.ID)
		l.TogglePluginSettingsDrawer(rec.ID)
	}
}

// writePluginManifest writes a launcher-plugin.yaml with the given content into dir/id.
func writePluginManifest(t *testing.T, dir, id, content string) {
	t.Helper()
	sub := filepath.Join(dir, id)
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, launcher.PluginManifestFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestManifestPluginEnglishText checks that a manifest plugin's English text replaces its default text in the English UI, and that a manifest without English text shows its default text.
func TestManifestPluginEnglishText(t *testing.T) {
	pluginsDir := t.TempDir()
	withEN, err := os.ReadFile("testdata/launcher-plugin-en.yaml")
	if err != nil {
		t.Fatal(err)
	}
	writePluginManifest(t, pluginsDir, "custom-deploy", string(withEN))
	writePluginManifest(t, pluginsDir, "plain-tool", "manifestVersion: 1\nid: plain-tool\nname: 普通工具\ndescription: 没有英文文本的插件\napi: 1\ncommands:\n  - id: run\n    title: 运行普通工具\nprojectActions:\n  - id: go\n    label: 普通操作\nsettings:\n  - key: mode\n    label: 模式\n    type: string\n")

	var buildErr error
	l := newEnglishLauncherWithPlugins(t, &buildErr, pluginsDir)
	if err := l.ApprovePluginConsent("custom-deploy"); err != nil {
		t.Fatalf("ApprovePluginConsent(custom-deploy): %v", err)
	}
	if err := l.SetPluginEnabled("plain-tool", true); err != nil {
		t.Fatalf("SetPluginEnabled(plain-tool): %v", err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return launcher.LauncherView(cx, l)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: true}))

	visible := func() string {
		app.Settle()
		return strings.Join(app.Texts(), "\n")
	}
	expect := func(screen string, want, unwanted []string) {
		t.Helper()
		got := visible()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: expected %q on screen", screen, w)
			}
		}
		for _, u := range unwanted {
			if strings.Contains(got, u) {
				t.Errorf("%s: unexpected %q on screen", screen, u)
			}
		}
	}

	l.Navigate(launcher.ViewPlugins)
	l.TogglePluginSettingsDrawer("custom-deploy")
	expect("plugin list in English", []string{"Custom Deploy", "Deploy game builds to a custom staging server", "Endpoint URL", "Staging upload endpoint", "发布渠道", "普通工具", "没有英文文本的插件"}, []string{"自定义部署", "上传地址"})
	l.TogglePluginSettingsDrawer("plain-tool")
	expect("fallback plugin settings", []string{"模式"}, nil)

	l.OpenCommandPalette()
	expect("command palette in English", []string{"Upload Staging Build", "Plugin · custom-deploy", "运行普通工具"}, []string{"上传预发布构建"})
	for _, item := range l.CommandItems() {
		if item.Label == "Upload Staging Build" {
			item.Run()
		}
	}
	if got, want := l.Toast(), "Custom Deploy: staging upload"; got != want {
		t.Errorf("command toast = %q, want %q", got, want)
	}
	l.CloseCommandPalette()

	l.OpenNewProject("")
	l.SetNewProjectName("star-hopper")
	if err := l.CreateProject(); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	expect("project actions in English", []string{"Deploy Staging", "普通操作"}, []string{"部署到预发布"})

	l.SetLanguage(launcher.LanguageZH)
	l.Navigate(launcher.ViewPlugins)
	l.TogglePluginSettingsDrawer("custom-deploy")
	expect("plugin list in Chinese", []string{"自定义部署", "上传地址"}, []string{"Custom Deploy"})
}
