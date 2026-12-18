//go:build !js && !wasm

package launcher_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestLauncherRealModeAcceptance exercises the launcher in real desktop mode (SeedDefaults: false, no mocked discovery/git/scene hooks) and captures native screenshots of every major real-mode view for visual acceptance. Only the kiln hooks are stubbed, so the result does not depend on whether the host has the kiln CLI installed; the stub checks the argv RunKilnInit sends against kiln's `init [-template <kind>] [dir]` interface.
func TestLauncherRealModeAcceptance(t *testing.T) {
	ws := t.TempDir()

	// Create a real NSGo Game project with game.yaml, go.mod, git repo, and a real scene.v2 file.
	gameDir := filepath.Join(ws, "lantern-quest")
	if err := os.MkdirAll(filepath.Join(gameDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "game.yaml"), []byte("version: 2\nname: Lantern Quest\nid: dev.nsgo.lanternquest\nappVersion: 0.2.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "go.mod"), []byte("module example.com/lanternquest\n\ngo 1.27\n\nrequire github.com/nsgo-dev/nsgo v0.5.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "assets", "shrine.glb"), []byte("glTF"), 0o644); err != nil {
		t.Fatal(err)
	}
	sceneFile := filepath.Join(gameDir, "assets", "shrine.scene.yaml")
	if err := os.WriteFile(sceneFile, []byte(`version: 2
name: Lantern Shrine
virtualWidth: 640
virtualHeight: 360
layers:
  - name: courtyard
    space: world
    objects:
      - id: shrine_diorama
        name: Shrine Diorama
        model: assets/shrine.glb
      - id: lantern_west
        name: West Lantern
        x: 120
        "y": 90
        components:
          light:
            radius: 180
      - id: lantern_east
        name: East Lantern
        x: 420
        "y": 110
        components:
          light:
            radius: 180
`), 0o644); err != nil {
		t.Fatal(err)
	}
	gitInit := func(dir string) {
		for _, args := range [][]string{
			{"init", "-b", "main"},
			{"add", "."},
			{"commit", "-m", "initial commit"},
		} {
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=Tester",
				"GIT_AUTHOR_EMAIL=tester@example.com",
				"GIT_COMMITTER_NAME=Tester",
				"GIT_COMMITTER_EMAIL=tester@example.com",
			)
			_ = cmd.Run()
		}
	}
	gitInit(gameDir)

	// Create a real standalone NSGo App with nsgo.yaml + go.mod.
	appDir := filepath.Join(ws, "field-notes")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "nsgo.yaml"), []byte("name: Field Notes\nid: dev.nsgo.fieldnotes\nversion: 0.4.0\ndev:\n  target: native\nbuild:\n  targets: [macos_arm64, web]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "go.mod"), []byte("module example.com/fieldnotes\n\ngo 1.27\n\nrequire github.com/nsgo-dev/nsgo v0.5.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitInit(appDir)

	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	var kilnInitArgs []string
	fakeKiln := func(args []string, logf func(launcher.LogLevel, string)) error {
		if len(args) == 0 || args[0] != "init" {
			return fmt.Errorf("unexpected kiln command %q", args)
		}
		kilnInitArgs = append([]string(nil), args...)
		if len(args) != 4 || args[1] != "-template" {
			return fmt.Errorf("kiln init takes [-template <kind>] [dir], got %q", args[1:])
		}
		dir := args[3]
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, args[2]+".scene.yaml"), []byte("version: 4\nname: Fake\nlayers:\n  - name: studio\n    objects:\n      - id: root\n        mesh: box\n"), 0o644)
	}
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
		Hooks: launcher.Hooks{
			FindKiln: func() string { return "" },
			RunKiln:  fakeKiln,
		},
	})
	defer l.Close()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return launcher.LauncherView(cx, l)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:    core.OSMacOS,
		Idiom: core.IdiomDesktop,
		Dark:  true,
	}))
	app.Settle()

	// 1. Real empty-start Workspace
	app.Screenshot("acceptance/01-real-home-empty")

	// 2. Real Import Project modal inspecting real game project
	l.OpenImport()
	l.SetImportPath(gameDir)
	app.Settle()
	app.Screenshot("acceptance/02-real-import-game")
	l.ConfirmImport()
	app.Settle()

	// Also import real standalone NSGo App
	l.OpenImport()
	l.SetImportPath(appDir)
	app.Settle()
	l.ConfirmImport()
	app.Settle()
	app.Screenshot("acceptance/03-real-home-populated")

	// 3. Real Game Project Detail
	projs := l.Projects()
	if len(projs) < 2 {
		t.Fatalf("expected 2 imported projects, got %d", len(projs))
	}
	l.OpenProjectDetail(projs[0].ID)
	app.Settle()
	app.Screenshot("acceptance/04-real-project-detail")

	// 4. Real Engines view (real GOMODCACHE engines + host toolchains + prioritized matrix)
	l.Navigate(launcher.ViewEngine)
	app.Settle()
	app.Screenshot("acceptance/05-real-engine")

	// 5. Real Add Local Engine modal + New Project modal
	l.OpenAddLocalEngine()
	app.Settle()
	app.Screenshot("acceptance/06-real-add-local-engine")
	l.CloseAddLocalEngine()
	app.Settle()

	l.OpenNewProject("starter")
	app.Settle()
	app.Screenshot("acceptance/07-real-new-project")
	l.CloseNewProject()
	app.Settle()

	// 6. Real Git Workbench custom plugin view (enabled on demand)
	_ = l.SetPluginEnabled("git-workbench", true)
	l.RefreshGitStatuses()
	l.OpenPluginView("git-workbench.overview")
	app.Settle()
	app.Screenshot("acceptance/08-real-git-workbench")

	// 7. Real Kiln view: empty state first (with CLI banner if kiln is absent), then real `RunKilnInit` + open log + long toast, then loaded scene.v2!
	l.Navigate(launcher.ViewKiln)
	app.Settle()
	app.Screenshot("acceptance/09-real-kiln-empty")

	// Actually click "New Asset -> character" in real mode and verify it scaffolds and loads a real scene!
	l.RunKilnInit("character")
	app.Settle()
	if !l.Kiln().HasScene {
		t.Fatalf("expected RunKilnInit(character) to create and load a real scene.yaml in real mode (kiln argv %q)", kilnInitArgs)
	}
	if len(kilnInitArgs) != 4 || kilnInitArgs[2] != "character" || !filepath.IsAbs(kilnInitArgs[3]) || !strings.HasSuffix(kilnInitArgs[3], filepath.Join("assets", "character")) {
		t.Fatalf("kiln init argv = %q, want [init -template character <project>/assets/character]", kilnInitArgs)
	}
	l.Flash("这是一条用于验收测试的超长错误提示信息：用于验证 Toast 在打开构建日志抽屉时自动换行且不会超出右侧窗口边界")
	app.Settle()
	app.Screenshot("acceptance/10-real-kiln-init-and-toast")
	l.ToggleLog() // close log drawer
	l.ClearToast()

	if err := l.OpenKilnScene(sceneFile); err != nil {
		t.Fatalf("OpenKilnScene: %v", err)
	}
	app.Settle()
	app.Screenshot("acceptance/11-real-kiln-loaded")

	// 8. Real Library (shows real workspace game), Settings Account & About
	l.Navigate(launcher.ViewLibrary)
	app.Settle()
	app.Screenshot("acceptance/12-real-library")

	l.OpenAccountSettings()
	app.Settle()
	app.Screenshot("acceptance/13-real-settings-account")

	l.SetSettingsSection("about")
	app.Settle()
	app.Screenshot("acceptance/14-real-settings-about")
}
