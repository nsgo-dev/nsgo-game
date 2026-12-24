package launcher_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
)

func newTestLauncher(t *testing.T, cfgPath string) *launcher.Launcher {
	t.Helper()
	fixedNow := time.Date(2026, 12, 8, 19, 30, 0, 0, time.UTC)
	return launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: true,
		Hooks: launcher.Hooks{
			Now:            func() time.Time { return fixedNow },
			RevealPath:     func(string) error { return nil },
			OpenURL:        func(string) error { return nil },
			CopyClipboard:  func(string) error { return nil },
			OpenEditor:     func(string, string, func(launcher.LogLevel, string), func(error)) error { return nil },
			RunAppDev:      func(string, string, string, func(launcher.LogLevel, string), func(error)) error { return nil },
			StopProcess:    func(string) error { return nil },
			RunAppCheck:    func(string, func(launcher.LogLevel, string)) error { return nil },
			BuildProject:   func(launcher.BuildRequest, func(launcher.LogLevel, string)) error { return nil },
			PublishProject: func(launcher.PublishRequest, func(launcher.LogLevel, string)) error { return nil },
			InstallEngine: func(rel launcher.AvailableRelease, engineDir string, _ func(launcher.LogLevel, string)) (launcher.EngineInstall, error) {
				return launcher.EngineInstall{ID: rel.Version, Channel: "Stable", Version: rel.Version, Path: engineDir + "/" + rel.Version}, nil
			},
			RemoveEngine: func(launcher.EngineInstall) error { return nil },
			SwitchEngine: func(string, launcher.EngineInstall, func(launcher.LogLevel, string)) error { return nil },
			CheckCompatibility: func(string, string, func(launcher.LogLevel, string)) (launcher.CompatLevel, string, error) {
				return launcher.CompatOK, "ok", nil
			},
			RunKiln:     func([]string, func(launcher.LogLevel, string)) error { return nil },
			RunCommand:  func(string, string, []string, func(launcher.LogLevel, string)) error { return nil },
			RunGameTool: func(string, []string, func(launcher.LogLevel, string)) error { return nil },
			CheckUpdate: func() (string, error) { return "v0.4.2", nil },
			ClearCache:  func(func(launcher.LogLevel, string)) (int64, error) { return 610 * 1024 * 1024, nil },
			LaunchGame:  func(launcher.LibraryGame, func(launcher.LogLevel, string), func(error)) error { return nil },
			RunDoctor: func(logf func(launcher.LogLevel, string)) error {
				logf(launcher.LogInfo, "go1.27.4 ok")
				return nil
			},
		},
	})
}

func TestConfigSaveLoadRoundTripAndPersistence(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	l := newTestLauncher(t, cfgPath)
	l.SetLanguage(launcher.LanguageEN)
	l.SetUpdateChannel(launcher.ChannelRC)
	l.ToggleSettingSwitch("autostart")
	l.ToggleWizConnect()
	l.StartEditProfile()
	l.SetProfileDraft("Aoi")
	l.SaveProfile()

	loaded, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Language != launcher.LanguageEN {
		t.Errorf("Language = %q, want en", loaded.Language)
	}
	if loaded.UpdateChannel != launcher.ChannelRC {
		t.Errorf("UpdateChannel = %q, want rc", loaded.UpdateChannel)
	}
	if !loaded.AutoStart {
		t.Errorf("AutoStart = false, want true")
	}
	if !loaded.WizConnected {
		t.Errorf("WizConnected = false, want true")
	}
	if loaded.ProfileName != "Aoi" {
		t.Errorf("ProfileName = %q, want Aoi", loaded.ProfileName)
	}

	// Reloading into a new Launcher restores saved settings.
	l2 := newTestLauncher(t, cfgPath)
	if l2.Language() != launcher.LanguageEN || l2.Config().ProfileName != "Aoi" {
		t.Fatalf("reloaded launcher mismatch: lang=%q profile=%q", l2.Language(), l2.Config().ProfileName)
	}
}

func TestInspectProjectDirRealFiles(t *testing.T) {
	dir := t.TempDir()
	gameYAML := "version: 2\nname: Sky Forge\nid: dev.nsgo.skyforge\nappVersion: 0.4.2\n"
	goMod := "module example.com/skyforge\n\ngo 1.27.4\n\nrequire (\n\tgithub.com/nsgo-dev/nsgo v0.5.0\n\tgithub.com/nsgo-dev/nsgo-game v0.3.2\n)\n"
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}

	insp, err := launcher.InspectProjectDir(dir)
	if err != nil {
		t.Fatalf("InspectProjectDir: %v", err)
	}
	if !insp.HasGameYAML || insp.Name != "Sky Forge" || insp.Version != "0.4.2" {
		t.Fatalf("unexpected game.yaml metadata: %+v", insp)
	}
	if insp.EngineVer != "v0.5.0" || insp.SDKVer != "Game v0.3.2" || insp.EngineFrom != "go.mod" {
		t.Fatalf("unexpected go.mod metadata: %+v", insp)
	}
}

func TestProjectCreateImportBuildSwitchAndPublish(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	var createdReq launcher.CreateProjectRequest
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: true,
		Hooks: launcher.Hooks{
			Now: func() time.Time { return time.Date(2026, 12, 8, 20, 15, 0, 0, time.UTC) },
			CreateProject: func(req launcher.CreateProjectRequest) (string, error) {
				createdReq = req
				return filepath.Join(t.TempDir(), req.Name), nil
			},
			OpenEditor:     func(string, string, func(launcher.LogLevel, string), func(error)) error { return nil },
			BuildProject:   func(launcher.BuildRequest, func(launcher.LogLevel, string)) error { return nil },
			PublishProject: func(launcher.PublishRequest, func(launcher.LogLevel, string)) error { return nil },
			SwitchEngine:   func(string, launcher.EngineInstall, func(launcher.LogLevel, string)) error { return nil },
		},
	})

	// Validation rejections
	l.OpenNewProject("platformer2d")
	l.SetNewProjectName("")
	if err := l.CreateProject(); err == nil {
		t.Fatal("expected empty name to fail")
	}
	l.SetNewProjectName("bad/name!")
	if err := l.CreateProject(); err == nil {
		t.Fatal("expected invalid chars to fail")
	}
	l.SetNewProjectName("星环学院")
	if err := l.CreateProject(); err == nil {
		t.Fatal("expected duplicate project name to fail")
	}

	// Valid project creation
	l.SetNewProjectName("star-hopper")
	if err := l.CreateProject(); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if createdReq.TemplateID != "platformer2d" || createdReq.Name != "star-hopper" {
		t.Fatalf("unexpected CreateProjectRequest: %+v", createdReq)
	}
	if l.View() != launcher.ViewProject {
		t.Fatalf("expected ViewProject after creation, got %q", l.View())
	}
	sel := l.SelectedProject()
	if sel.Name != "star-hopper" {
		t.Fatalf("selected project = %q, want star-hopper", sel.Name)
	}

	// Build project target and check log + history
	l.StartBuild(sel.ID, launcher.TargetWeb)
	if !l.ShowLog() {
		t.Fatal("expected build log drawer to open on StartBuild")
	}
	selAfter := l.SelectedProject()
	if len(selAfter.History) == 0 || !selAfter.History[0].OK {
		t.Fatalf("expected successful build in history, got %+v", selAfter.History)
	}

	// Switch project engine (compatible & incompatible)
	l.SwitchProjectEngine("orbit", "v0.3.4")
	if !strings.Contains(l.Toast(), "不能降到") {
		t.Fatalf("expected downgrade refusal toast, got %q", l.Toast())
	}
	l.SwitchProjectEngine("sandial", "v0.5.0")
	for _, p := range l.Projects() {
		if p.ID == "sandial" && p.Engine != "v0.5.0" {
			t.Fatalf("sandial engine = %q, want v0.5.0", p.Engine)
		}
	}

	// Import project
	l.OpenImport()
	l.ConfirmImport()
	foundCave := false
	for _, p := range l.Projects() {
		if p.Name == "Cave Run" {
			foundCave = true
		}
	}
	if !foundCave {
		t.Fatal("expected Cave Run to be imported into projects")
	}

	// Publish project to Local Game Library
	l.OpenPublish(sel.ID)
	l.SetPublishVersion("0.2.0")
	l.ConfirmPublish()
	if l.View() != launcher.ViewLibrary || l.LibraryTab() != "mine" || l.JustPublished() != "star-hopper" {
		t.Fatalf("unexpected post-publish state: view=%q tab=%q justPub=%q", l.View(), l.LibraryTab(), l.JustPublished())
	}
}

func TestEnginesKilnDemosTemplatesDocsLibraryProfileSettings(t *testing.T) {
	l := newTestLauncher(t, "")

	// Engines: add local, set default, install available, two-step remove, beta watch
	initialEngCount := len(l.Engines())
	l.AddLocalEngine()
	if len(l.Engines()) != initialEngCount+1 {
		t.Fatalf("expected local engine added")
	}
	l.SetEngineChannel(launcher.ChannelStable)
	avail := l.AvailableReleases(launcher.ChannelStable)
	for _, r := range avail {
		if r.Version == "v0.4.0" {
			l.InstallRelease(r)
		}
	}
	if !l.IsEngineInstalled("v0.4.0") {
		t.Fatal("expected v0.4.0 to be installed")
	}
	l.RemoveEngine("local") // first click asks confirmation
	if l.ConfirmingRemoveEngineID() != "local" {
		t.Fatal("expected first remove click to request confirmation")
	}
	l.RemoveEngine("local") // second click removes
	if l.LocalEngineAdded() {
		t.Fatal("expected local engine removed on second click")
	}
	l.RecheckCompatibility()
	if !l.RecheckedCompatibility() {
		t.Fatal("expected compatibility recheck state")
	}
	l.ToggleBetaWatch()
	if !l.BetaWatched() {
		t.Fatal("expected beta watch toggled on")
	}

	// Kiln: outliner isolation, shading, orbit, skeleton, timeline, material, fix, outputs
	l.SelectKilnNode("wheel_rear")
	ks := l.Kiln()
	if ks.IsolateKey != "wheel_rear" || !strings.Contains(ks.CommandText, "-isolate wheel_rear") {
		t.Fatalf("unexpected kiln isolate state: %+v", ks)
	}
	l.ExitKilnIsolate()
	l.SetKilnShading("normal")
	if l.Kiln().Shading != "normal" {
		t.Fatal("expected normal shading")
	}
	l.StepKilnOrbit(30)
	if l.Kiln().Camera != "orbit" || l.Kiln().Azimuth != 90 {
		t.Fatalf("unexpected kiln orbit: cam=%s az=%d", l.Kiln().Camera, l.Kiln().Azimuth)
	}
	l.ToggleKilnSkeleton()
	if !l.Kiln().Skeleton {
		t.Fatal("expected skeleton toggled on")
	}
	l.SetKilnFrame(14)
	if l.Kiln().Frame != 14 {
		t.Fatalf("expected frame 14, got %d", l.Kiln().Frame)
	}
	l.SelectKilnMaterial("steel")
	if l.Kiln().SelectedMat.ID != "steel" {
		t.Fatal("expected steel material selected")
	}
	l.FixKilnShadowIssue()
	if !l.Kiln().CheckFixed {
		t.Fatal("expected shadow check fixed")
	}
	l.RunKilnInit("character")
	l.RunKilnOutput("export")
	foundExportDone := false
	for _, o := range l.Kiln().Outputs {
		if o.ID == "export" && o.Done {
			foundExportDone = true
		}
	}
	if !foundExportDone {
		t.Fatal("expected export output marked done")
	}

	// Demos
	l.SetDemoCategory("3D")
	if got := l.FilteredDemos(); len(got) != 2 || got[0].ID != "lantern3d" || got[1].ID != "showcase3d" {
		t.Fatalf("expected 2 3D demos (lantern3d, showcase3d), got %+v", got)
	}
	l.OpenDemo("cryptquest", 1)
	l.ToggleDemoPause()
	l.ToggleDemoFullscreen()
	demo, seg, paused, full, ok := l.OpenDemoDetail()
	if !ok || demo.ID != "cryptquest" || seg != 1 || !paused || !full {
		t.Fatalf("unexpected demo detail state: ok=%v id=%s seg=%d paused=%v full=%v", ok, demo.ID, seg, paused, full)
	}

	// Templates (27 game templates + 11 NSGo App templates)
	if len(l.GameTemplates()) != 27 {
		t.Fatalf("GameTemplates = %d, want 27", len(l.GameTemplates()))
	}
	if len(l.AppTemplates()) != 11 {
		t.Fatalf("AppTemplates = %d, want 11", len(l.AppTemplates()))
	}
	if len(l.AllTemplates()) != 38 {
		t.Fatalf("AllTemplates = %d, want 38", len(l.AllTemplates()))
	}
	l.SetTemplateCategory("app")
	if got := l.FilteredTemplates(); len(got) != 11 {
		t.Fatalf("NSGo App templates = %d, want 11", len(got))
	}
	l.SetTemplateCategory("3d")
	if got := l.FilteredTemplates(); len(got) != 3 {
		t.Fatalf("3D templates = %d, want 3", len(got))
	}

	// Docs
	l.SelectDoc("寻路")
	doc, _, _ := l.CurrentDoc()
	if doc.File != "pathfind.md" {
		t.Fatalf("doc.File = %q, want pathfind.md", doc.File)
	}
	l.CopySnippet("c1", "go tool nsgo dev")
	if l.CopiedTarget() != "c1" {
		t.Fatal("expected c1 copied")
	}

	// Library & Downloads & Favorites
	l.TriggerGameAction("Starburst") // dl -> paused
	l.TriggerGameAction("Starburst") // paused -> dl
	l.StepDownloads(40)              // 62 + 40 >= 100 -> installed
	for _, g := range l.AllGames() {
		if g.Title == "Starburst" && g.State != launcher.GameInstalled {
			t.Fatalf("expected Starburst installed after StepDownloads, got %q", g.State)
		}
	}
	l.ToggleFavorite("SlideGem")
	l.SetLibraryTab("fav")
	foundSlide := false
	for _, g := range l.FilteredGames() {
		if g.Title == "SlideGem" {
			foundSlide = true
		}
	}
	if !foundSlide {
		t.Fatal("expected SlideGem in favorites tab")
	}

	// Command palette & doctor & sign-in
	l.OpenCommandPalette()
	l.SetCommandQuery("doctor")
	items := l.CommandItems()
	if len(items) == 0 {
		t.Fatal("expected doctor command match")
	}
	items[0].Run()
	if !l.ShowLog() {
		t.Fatal("expected doctor command to open build log drawer")
	}

	l.ToggleSignIn()
	if l.SignedIn() {
		t.Fatal("expected signed out")
	}
	l.SetSignEmail("not-an-email")
	if err := l.SignInWithEmail(); err == nil {
		t.Fatal("expected invalid email error")
	}
	l.SetSignEmail("dev@nsgo.dev")
	if err := l.SignInWithEmail(); err != nil || !l.SignedIn() {
		t.Fatalf("expected valid email sign-in to succeed: %v", err)
	}
}

func TestNSGoAppInspectionWorkspaceAndLifecycle(t *testing.T) {
	// 1. Inspect a real standalone NSGo App directory (nsgo.yaml without game.yaml).
	appDir := t.TempDir()
	nsgoYAML := "name: Pocket Desk\nid: dev.nsgo.pocketdesk\nversion: 0.2.3\ndev:\n  target: web\nbuild:\n  targets: [macos_arm64, web, ios_simulator]\n"
	goMod := "module example.com/pocketdesk\n\ngo 1.27\n\nrequire github.com/nsgo-dev/nsgo v0.5.0\n"
	if err := os.WriteFile(filepath.Join(appDir, "nsgo.yaml"), []byte(nsgoYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	insp, err := launcher.InspectProjectDir(appDir)
	if err != nil {
		t.Fatalf("InspectProjectDir(app): %v", err)
	}
	if insp.Kind != launcher.ProjectKindApp || !insp.HasNSGoYAML || insp.HasGameYAML {
		t.Fatalf("expected ProjectKindApp, got %+v", insp)
	}
	if insp.Name != "Pocket Desk" || insp.AppID != "dev.nsgo.pocketdesk" || insp.Version != "0.2.3" || insp.DevTarget != "web" {
		t.Fatalf("unexpected nsgo.yaml metadata: %+v", insp)
	}
	if len(insp.Targets) != 3 {
		t.Fatalf("expected 3 mapped targets (mac/web/ios), got %v", insp.Targets)
	}

	// Every target nsgo dev -target accepts is kept, the same table game dev reads.
	if err := os.WriteFile(filepath.Join(appDir, "nsgo.yaml"), []byte(strings.Replace(nsgoYAML, "target: web", "target: tvos_simulator", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if insp, err := launcher.InspectProjectDir(appDir); err != nil || insp.DevTarget != "tvos_simulator" {
		t.Fatalf("tvos_simulator dev target: %+v, %v", insp, err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "nsgo.yaml"), []byte(nsgoYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Workspace filtering, dev preview, check, dev target, and creating/importing NSGo Apps.
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	var devCalls, checkCalls int
	var createdReq launcher.CreateProjectRequest
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: true,
		Hooks: launcher.Hooks{
			Now: func() time.Time { return time.Date(2026, 12, 8, 23, 0, 0, 0, time.UTC) },
			CreateProject: func(req launcher.CreateProjectRequest) (string, error) {
				createdReq = req
				return filepath.Join(t.TempDir(), req.Name), nil
			},
			RunAppDev: func(id, dir, target string, logf func(launcher.LogLevel, string), _ func(error)) error {
				devCalls++
				logf(launcher.LogInfo, "nsgo dev started on "+target)
				return nil
			},
			StopProcess: func(string) error { return nil },
			RunAppCheck: func(dir string, logf func(launcher.LogLevel, string)) error {
				checkCalls++
				logf(launcher.LogSuccess, "vetted ok")
				return nil
			},
		},
	})

	l.SetWorkspaceFilter("app")
	apps := l.FilteredProjects()
	if len(apps) < 2 {
		t.Fatalf("expected seeded NSGo Apps, got %d", len(apps))
	}
	for _, a := range apps {
		if a.Kind != launcher.ProjectKindApp {
			t.Fatalf("filter=app returned non-app %+v", a)
		}
	}

	// Dev target switcher, dev toggle, and check.
	l.SetProjectDevTarget("nsgo-notes", "web")
	l.ToggleAppDev("nsgo-notes")
	l.RunAppCheck("nsgo-notes")
	if devCalls != 1 || checkCalls != 1 {
		t.Fatalf("expected devCalls=1 checkCalls=1, got %d %d", devCalls, checkCalls)
	}
	l.ToggleAppDev("nsgo-notes") // stop

	// Import the real NSGo App directory.
	l.SetImportPath(appDir)
	l.ConfirmImport()
	foundImported := false
	for _, p := range l.Projects() {
		if p.Name == "Pocket Desk" && p.Kind == launcher.ProjectKindApp && p.AppID == "dev.nsgo.pocketdesk" {
			foundImported = true
		}
	}
	if !foundImported {
		t.Fatal("expected imported NSGo App Pocket Desk in workspace")
	}

	// Create a new NSGo App via the New App modal.
	l.OpenNewApp("nsgo-desktop")
	if l.NewProjectKind() != launcher.ProjectKindApp {
		t.Fatalf("expected NewProjectKind=app, got %q", l.NewProjectKind())
	}
	l.SetNewProjectName("studio-console")
	l.SetNewProjectAppID("dev.nsgo.studioconsole")
	if cmd := l.NewProjectCommand(); cmd != "go run github.com/nsgo-dev/nsgo/cmd/nsgo@latest init -template desktop studio-console" {
		t.Fatalf("unexpected NewProjectCommand: %q", cmd)
	}
	if err := l.CreateProject(); err != nil {
		t.Fatalf("CreateProject(app): %v", err)
	}
	if createdReq.Kind != launcher.ProjectKindApp || createdReq.AppID != "dev.nsgo.studioconsole" {
		t.Fatalf("unexpected CreateProjectRequest: %+v", createdReq)
	}

	// Verify persisted launcher.yaml cleanly reloads the NSGo App entry.
	loaded, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	foundSavedApp := false
	for _, sp := range loaded.Projects {
		if sp.Name == "studio-console" && sp.Kind == launcher.ProjectKindApp && sp.AppID == "dev.nsgo.studioconsole" {
			foundSavedApp = true
		}
	}
	if !foundSavedApp {
		t.Fatalf("expected studio-console persisted as ProjectKindApp in launcher.yaml: %+v", loaded.Projects)
	}
}

func TestEnginesForChannelAndUpdateChannelSwitch(t *testing.T) {
	l := launcher.New(launcher.Options{SeedDefaults: true})

	// Seeded defaults include Stable (v0.5.0, v0.3.4) and Nightly (n1207, n1202), with UpdateChannel=stable by default.
	stableOnly := l.EnginesForChannel()
	if len(stableOnly) == 0 {
		t.Fatal("expected stable engines")
	}
	for _, e := range stableOnly {
		if e.Channel == "Nightly" {
			t.Fatalf("stable channel must not list nightly engine %+v", e)
		}
	}

	// Switching to Nightly exposes Nightly engines and allows setting one as default.
	l.SetUpdateChannel(launcher.ChannelNightly)
	withNightly := l.EnginesForChannel()
	hasNightly := false
	for _, e := range withNightly {
		if e.Channel == "Nightly" {
			hasNightly = true
		}
	}
	if !hasNightly {
		t.Fatal("expected nightly engines when UpdateChannel=nightly")
	}
	l.SetDefaultEngine("n1207")
	if l.DefaultEngineID() != "n1207" {
		t.Fatalf("expected default engine n1207, got %q", l.DefaultEngineID())
	}

	// Switching back to Stable automatically moves DefaultEngine off Nightly onto Stable.
	l.SetUpdateChannel(launcher.ChannelStable)
	if l.DefaultEngineID() == "n1207" {
		t.Fatal("expected switching UpdateChannel to stable to move default off nightly")
	}
	for _, e := range l.EnginesForChannel() {
		if e.Channel == "Nightly" {
			t.Fatalf("expected no nightly engines after switching back to stable, got %+v", e)
		}
	}
}

func TestThemeModePersistenceAndValidation(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), launcher.ConfigFileName)
	l := launcher.New(launcher.Options{ConfigPath: cfgPath, SeedDefaults: true})
	if got := l.Theme(); got != launcher.ThemeDark {
		t.Fatalf("default theme = %q, want %q", got, launcher.ThemeDark)
	}
	l.SetTheme(launcher.ThemeLight)
	if got := l.Theme(); got != launcher.ThemeLight {
		t.Fatalf("after SetTheme(light) = %q, want light", got)
	}
	reloaded, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if reloaded.Theme != launcher.ThemeLight {
		t.Fatalf("persisted theme = %q, want light", reloaded.Theme)
	}
	l.SetTheme(launcher.ThemeSystem)
	if got := l.Theme(); got != launcher.ThemeSystem {
		t.Fatalf("after SetTheme(system) = %q, want system", got)
	}
	l.ToggleTheme(false)
	if got := l.Theme(); got != launcher.ThemeDark {
		t.Fatalf("after ToggleTheme(false) = %q, want dark", got)
	}
	if _, err := launcher.ParseConfig([]byte("version: 1\ntheme: neon\n")); err == nil {
		t.Fatal("expected ParseConfig to reject unsupported theme")
	}
}

func TestWorkspaceModeIsolationAndPersistence(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), launcher.ConfigFileName)
	l := launcher.New(launcher.Options{ConfigPath: cfgPath, SeedDefaults: true})
	if got := l.Mode(); got != launcher.ModeGame {
		t.Fatalf("default seeded mode = %q, want %q", got, launcher.ModeGame)
	}
	for _, p := range l.ModeProjects() {
		if p.Kind.Effective() != launcher.ProjectKindGame {
			t.Fatalf("Game mode leaked non-game project: %+v", p)
		}
	}
	if got := len(l.ModeTemplates()); got != 27 {
		t.Fatalf("Game mode templates = %d, want 27", got)
	}

	// Switch to App mode from a game-only view and verify clean redirect & isolation.
	l.Navigate(launcher.ViewKiln)
	l.SetPluginsTab("marketplace")
	l.SetMode(launcher.ModeApp)
	if got := l.Mode(); got != launcher.ModeApp {
		t.Fatalf("after SetMode(app) = %q, want app", got)
	}
	if got := l.View(); got != launcher.ViewHome {
		t.Fatalf("expected redirect from Kiln to home in App mode, got %q", got)
	}
	if got := l.PluginsTab(); got != "installed" {
		t.Fatalf("expected pluginsTab reset to installed in App mode, got %q", got)
	}
	appProjs := l.ModeProjects()
	if len(appProjs) == 0 {
		t.Fatal("expected seeded NSGo App projects in App mode")
	}
	for _, p := range appProjs {
		if p.Kind.Effective() != launcher.ProjectKindApp {
			t.Fatalf("App mode leaked non-app project: %+v", p)
		}
	}
	if got := len(l.ModeTemplates()); got != 11 {
		t.Fatalf("App mode templates = %d, want 11", got)
	}
	l.SetTemplateCategory("tsx")
	if got := len(l.FilteredModeTemplates()); got != 5 {
		t.Fatalf("App mode TSX templates = %d, want 5", got)
	}
	l.SetTemplateCategory("all")
	if got := len(l.ModeDocArticles()); got == 0 {
		t.Fatal("expected built-in NSGo App docs in App mode")
	}
	for _, rel := range l.AvailableReleasesFor(launcher.ChannelRC, "NSGo") {
		if rel.Component != "NSGo" {
			t.Fatalf("AvailableReleasesFor(NSGo) leaked %+v", rel)
		}
	}

	reloaded, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if reloaded.Mode != launcher.ModeApp {
		t.Fatalf("persisted mode = %q, want app", reloaded.Mode)
	}
	if _, err := launcher.ParseConfig([]byte("version: 1\nmode: hybrid\n")); err == nil {
		t.Fatal("expected ParseConfig to reject unsupported mode")
	}
}

// tempHomeWithoutGoTelemetry points HOME, USERPROFILE and the user config directory at a new t.TempDir and turns Go telemetry off in it, returning the directory. It makes the directory's subdirectories writable again before the TempDir cleanup removes them.
//
// launcher.New runs the go command (`go env GOMODCACHE` while discovering engines). With telemetry in its default local mode, a go command whose telemetry directory is new acquires the daily upload token and starts a detached sidecar (`go ** telemetry **`) that keeps writing under <user config dir>/go/telemetry after New returns, racing the TempDir cleanup ("directory not empty"). Telemetry mode off stops both the counter files and the sidecar.
//
// With GOPATH unset the go command keeps its module cache in $HOME/go/pkg/mod, here inside the TempDir, and makes the directories it extracts there read-only, so the TempDir cleanup cannot delete their files ("permission denied"). A go command whose GOFIPS140 names a snapshot (Red Hat's Go defaults to v1.26.0) extracts golang.org/fips140 there on every run, `go env` included; GOFLAGS=-modcacherw does not help, as `go env` ignores the flag. The cleanup does what `go clean -modcache` does first: it restores write permission on every directory.
func tempHomeWithoutGoTelemetry(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(func() {
		err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			return os.Chmod(path, 0o755)
		})
		if err != nil {
			t.Errorf("making %s writable for its cleanup: %v", home, err)
		}
	})
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	telemetryDir := filepath.Join(cfgDir, "go", "telemetry")
	if err := os.MkdirAll(telemetryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(telemetryDir, "mode"), []byte("off"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestInspectMonorepoGoWorkResolvesNSGoAppSubdir(t *testing.T) {
	// Saved project paths under the home directory are stored as ~/..., so the monorepo lives under a home of the test's own: where the system temp directory is itself under the real home (Windows' %LOCALAPPDATA%\Temp), the healed path would otherwise depend on the machine.
	home := tempHomeWithoutGoTelemetry(t)
	root := filepath.Join(home, "kaji")
	appDir := filepath.Join(root, "apps", "kaji")
	cliDir := filepath.Join(root, "apps", "cli")
	if err := os.MkdirAll(filepath.Join(appDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte("go 1.27.4\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	iconFile := filepath.Join(appDir, "assets", "Icon.png")
	if err := os.WriteFile(iconFile, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "nsgo.yaml"), []byte("name: Kaji\nid: dev.yldm.kaji\nversion: 0.1.0\nicon:\n  png: assets/Icon.png\ndev:\n  target: native\nbuild:\n  targets: [macos_arm64, web]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "go.mod"), []byte("module example.com/kaji/apps/kaji\n\ngo 1.27.4\n\nrequire github.com/nsgo-dev/nsgo v0.5.1-nightly.20261204.0.20261205101539-b8165d74ba68\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	insp, err := launcher.InspectProjectDir(root)
	if err != nil {
		t.Fatalf("InspectProjectDir(monorepo root): %v", err)
	}
	if insp.Dir != appDir {
		t.Fatalf("resolved Dir = %q, want %q", insp.Dir, appDir)
	}
	if insp.IconPath != iconFile {
		t.Fatalf("IconPath = %q, want %q", insp.IconPath, iconFile)
	}
	if insp.Kind != launcher.ProjectKindApp || !insp.HasNSGoYAML {
		t.Fatalf("expected NSGo App, got kind=%q hasNSGo=%v", insp.Kind, insp.HasNSGoYAML)
	}
	if insp.Name != "Kaji" || insp.AppID != "dev.yldm.kaji" {
		t.Fatalf("unexpected app metadata: name=%q appID=%q", insp.Name, insp.AppID)
	}
	if !strings.HasPrefix(insp.EngineVer, "v0.5.1-nightly.20261204") {
		t.Fatalf("unexpected EngineVer = %q", insp.EngineVer)
	}

	// Verify previously saved monorepo root in launcher.yaml auto-heals on load.
	cfgPath := filepath.Join(t.TempDir(), launcher.ConfigFileName)
	staleCfg := &launcher.Config{
		Version: launcher.ConfigVersion,
		Projects: []launcher.SavedProject{
			{ID: "kaji", Kind: launcher.ProjectKindGame, Name: "kaji", Path: root, Engine: "v0.5.0"},
		},
	}
	if err := launcher.SaveConfig(cfgPath, staleCfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	l := launcher.New(launcher.Options{ConfigPath: cfgPath})
	projs := l.Projects()
	if len(projs) != 1 {
		t.Fatalf("expected 1 project, got %d", len(projs))
	}
	if projs[0].Kind != launcher.ProjectKindApp || projs[0].Name != "Kaji" || projs[0].AppID != "dev.yldm.kaji" {
		t.Fatalf("expected auto-healed NSGo App project, got %+v", projs[0])
	}
	if want := "~/kaji/apps/kaji"; projs[0].Path != want {
		t.Fatalf("expected auto-healed path %q, got %q", want, projs[0].Path)
	}
}
