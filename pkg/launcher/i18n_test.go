package launcher_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/nsgo-dev/game/pkg/launcher"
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

// newEnglishLauncher builds a launcher in real (non-seeded) mode with English selected, so every visible string comes from the launcher itself or from user input written in English, never from Chinese sample fixtures.
func newEnglishLauncher(t *testing.T, buildErr *error) *launcher.Launcher {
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
		// The bundled plugins label their views and actions with fixed strings that have no English form yet, so they stay out of this check.
		DisableBuiltinPlugins: true,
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
}
