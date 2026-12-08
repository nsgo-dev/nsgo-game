//go:build !js && !wasm

package launcher_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/launcher"
)

func TestRealPlatformCodesMatchNSGoBuildTargets(t *testing.T) {
	if got := launcher.PlatformCode(launcher.TargetMacOS); got != "macos_arm64" {
		t.Fatalf("TargetMacOS code = %q, want macos_arm64", got)
	}
	if got := launcher.PlatformCode(launcher.TargetIOS); got != "ios" {
		t.Fatalf("TargetIOS code = %q, want ios", got)
	}
	if got := launcher.PlatformCode(launcher.TargetWindows); got != "windows_x64" {
		t.Fatalf("TargetWindows code = %q, want windows_x64", got)
	}
	if got := launcher.PlatformCode(launcher.TargetLinux); got != "linux_x64" {
		t.Fatalf("TargetLinux code = %q, want linux_x64", got)
	}
	if got := launcher.PlatformCode(launcher.TargetWeb); got != "web" {
		t.Fatalf("TargetWeb code = %q, want web", got)
	}
	if got := launcher.PlatformCode(launcher.TargetAndroid); got != "android_arm64" {
		t.Fatalf("TargetAndroid code = %q, want android_arm64", got)
	}
}

func TestRealDiscoverInstalledEnginesFromGOMODCACHE(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
	})
	defer l.Close()

	// Real mode must NOT seed fake demo projects when launcher.yaml is empty.
	if got := len(l.Projects()); got != 0 {
		t.Fatalf("real non-seeded launcher should start with 0 projects, got %d", got)
	}
	// Real mode discovers actual NSGo versions present in GOMODCACHE (this repo requires github.com/nsgo-dev/nsgo).
	engines := l.Engines()
	if len(engines) == 0 {
		t.Fatal("expected at least one real NSGo version discovered from GOMODCACHE")
	}
	for _, e := range engines {
		if strings.HasPrefix(e.Path, "~/sdk/nsgo/v0.") {
			t.Fatalf("unexpected mocked engine path in real discovery: %+v", e)
		}
		if e.Version == "" || e.Path == "" {
			t.Fatalf("discovered engine missing version/path: %+v", e)
		}
	}
	// Host build target probing must detect Go web/cross-compilation support.
	if !l.EngineTargetInstalled(launcher.TargetWeb) {
		t.Fatal("expected real host probe to report TargetWeb available when Go is installed")
	}
	if runtime.GOOS == "darwin" && !l.EngineTargetInstalled(launcher.TargetMacOS) {
		t.Fatal("expected real host probe to report TargetMacOS available on macOS")
	}
}

func TestRealInspectAddAndRemoveLocalEngineCheckout(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
	})
	defer l.Close()

	// A non-NSGo directory must be rejected.
	notNSGo := t.TempDir()
	if err := os.WriteFile(filepath.Join(notNSGo, "go.mod"), []byte("module example.com/other\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.AddLocalEnginePath(notNSGo); err == nil {
		t.Fatal("expected non-NSGo directory to be rejected by InspectLocalEngine")
	}

	// A real local NSGo checkout directory with go.mod + git commit must be accepted.
	localNSGo := t.TempDir()
	if err := os.WriteFile(filepath.Join(localNSGo, "go.mod"), []byte("module github.com/nsgo-dev/nsgo\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", localNSGo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("add", "go.mod")
	runGit("commit", "-m", "init nsgo")

	if err := l.AddLocalEnginePath(localNSGo); err != nil {
		t.Fatalf("AddLocalEnginePath failed: %v", err)
	}
	var added *launcher.EngineInstall
	for _, e := range l.Engines() {
		if e.IsLocal && strings.HasPrefix(e.Version, "main@") {
			cp := e
			added = &cp
			break
		}
	}
	if added == nil {
		t.Fatalf("expected real local engine with main@<sha>, got %+v", l.Engines())
	}

	// Verify persisted to launcher.yaml.
	cfg, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.LocalEngines) != 1 {
		t.Fatalf("expected 1 persisted localEngine, got %v", cfg.LocalEngines)
	}

	// Two-step remove unregisters the local checkout WITHOUT deleting the source repo on disk.
	l.RemoveEngine(added.ID)
	l.RemoveEngine(added.ID)
	if _, err := os.Stat(filepath.Join(localNSGo, "go.mod")); err != nil {
		t.Fatalf("RemoveEngine must never delete local source repo on disk: %v", err)
	}
}

func TestRealBuildEditorPublishDevKilnFailHonestlyWithoutMocks(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	// Pre-populate launcher.yaml with a project pointing to a missing directory.
	cfg := launcher.DefaultConfig()
	cfg.Projects = []launcher.SavedProject{{
		ID:      "ghost",
		Kind:    launcher.ProjectKindGame,
		Name:    "Ghost Game",
		Path:    missingDir,
		Engine:  "v0.5.0",
		Version: "0.1.0",
		Targets: []launcher.TargetPlatform{launcher.TargetWeb},
	}}
	if err := launcher.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
	})
	defer l.Close()

	// 1. Build must fail honestly — NEVER pretend ok = true.
	l.StartBuild("ghost", launcher.TargetWeb)
	proj := l.SelectedProject()
	if proj.BuildStatus != launcher.BuildFailed {
		t.Fatalf("BuildStatus = %q, want BuildFailed when directory is missing", proj.BuildStatus)
	}
	if len(proj.History) == 0 || proj.History[0].OK {
		t.Fatalf("expected failed build record in history, got %+v", proj.History)
	}

	// 2. OpenProjectInEditor must fail honestly — NEVER pretend EditorOpened = true.
	l.OpenProjectInEditor("ghost")
	if l.SelectedProject().EditorOpened {
		t.Fatal("EditorOpened must remain false when project directory does not exist")
	}

	// 3. ToggleAppDev must fail honestly — NEVER pretend DevRunning = true.
	l.ToggleAppDev("ghost")
	if l.SelectedProject().DevRunning {
		t.Fatal("DevRunning must remain false when project directory does not exist")
	}

	// 4. ConfirmPublish must fail honestly — NEVER falsely add to library.
	l.OpenPublish("ghost")
	l.ConfirmPublish()
	if l.JustPublished() == "Ghost Game" {
		t.Fatal("ConfirmPublish must not mark project published when release build fails")
	}

	// 5. RunKilnOutput when kiln is missing must fail honestly — NEVER pretend Done = true.
	if _, err := exec.LookPath("kiln"); err != nil {
		l.RunKilnOutput("png")
		for _, out := range l.Kiln().Outputs {
			if out.ID == "png" && out.Done {
				t.Fatal("Kiln output must not pretend Done=true when kiln CLI is unavailable")
			}
		}
	}
}

func TestRealSwitchEngineWritesReplaceToProjectGoMod(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")

	// Create a minimal real local NSGo checkout.
	localNSGo := t.TempDir()
	if err := os.WriteFile(filepath.Join(localNSGo, "go.mod"), []byte("module github.com/nsgo-dev/nsgo\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create a real Go project with go.mod + game.yaml.
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "game.yaml"), []byte("version: 2\nname: Real Switch\nid: dev.nsgo.realswitch\nappVersion: 0.1.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "go.mod"), []byte("module example.com/realswitch\n\ngo 1.27\n\nrequire github.com/nsgo-dev/nsgo v0.5.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		RepoDir:      projDir,
		SeedDefaults: false,
	})
	defer l.Close()

	// Real non-seeded mode auto-discovers RepoDir when it contains game.yaml.
	projs := l.Projects()
	if len(projs) != 1 || projs[0].Name != "Real Switch" {
		t.Fatalf("expected auto-discovered project Real Switch, got %+v", projs)
	}
	if err := l.AddLocalEnginePath(localNSGo); err != nil {
		t.Fatalf("AddLocalEnginePath: %v", err)
	}
	var localVer string
	for _, e := range l.Engines() {
		if e.IsLocal {
			localVer = e.Version
			break
		}
	}
	if localVer == "" {
		t.Fatal("expected local engine version")
	}

	// Switch the real project's go.mod to use the local NSGo checkout via real `go mod edit -replace` + `go mod tidy`.
	l.SwitchProjectEngine(projs[0].ID, localVer)

	rawMod, err := os.ReadFile(filepath.Join(projDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawMod), "replace github.com/nsgo-dev/nsgo =>") {
		t.Fatalf("expected go.mod to contain real replace directive after SwitchProjectEngine, got:\n%s", string(rawMod))
	}
	if l.SelectedProject().Engine != localVer {
		t.Fatalf("project engine = %q, want %q", l.SelectedProject().Engine, localVer)
	}
}

func TestRealManagedProcessStartAndStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sleep subprocess test")
	}
	// Create a real executable script masquerading as the `game` binary that sleeps until terminated.
	binDir := t.TempDir()
	fakeGameBin := filepath.Join(binDir, "game")
	script := "#!/bin/sh\necho \"editor-started:$1:$2\"\nsleep 30\n"
	if err := os.WriteFile(fakeGameBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "game.yaml"), []byte("version: 2\nname: Proc Test\nid: dev.nsgo.proctest\nappVersion: 0.1.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	l := launcher.New(launcher.Options{
		RepoDir:      projDir,
		GameBinary:   fakeGameBin,
		SeedDefaults: false,
	})
	defer l.Close()

	proj := l.SelectedProject()
	l.OpenProjectInEditor(proj.ID)
	if !l.SelectedProject().EditorOpened {
		t.Fatalf("expected EditorOpened=true after launching real subprocess; toast=%q logs=%+v", l.Toast(), l.Logs())
	}

	// Wait briefly for stdout from the real subprocess to stream into the build log drawer.
	deadline := time.Now().Add(3 * time.Second)
	sawOutput := false
	for time.Now().Before(deadline) {
		for _, entry := range l.Logs() {
			if strings.Contains(entry.Text, "editor-started:editor:"+projDir) {
				sawOutput = true
				break
			}
		}
		if sawOutput {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !sawOutput {
		t.Fatalf("expected real subprocess stdout in logs, got %+v", l.Logs())
	}

	// Stop the real subprocess and verify EditorOpened flips back to false.
	l.StopProjectEditor(proj.ID)
	if l.SelectedProject().EditorOpened {
		t.Fatal("expected EditorOpened=false after StopProjectEditor")
	}
}
