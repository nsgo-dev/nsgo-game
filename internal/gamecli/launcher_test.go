package gamecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/launcher"
)

func TestLauncherCommandFlagsAndRegistry(t *testing.T) {
	var launched *launcher.Launcher
	var out, errBuf bytes.Buffer
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")

	code := run([]string{"launcher", "-view", "engine", "-config", cfgPath}, &app{
		stdout:         &out,
		stderr:         &errBuf,
		launchLauncher: func(l *launcher.Launcher) { launched = l },
	})
	if code != 0 {
		t.Fatalf("game launcher exited %d: %s", code, errBuf.String())
	}
	if launched == nil {
		t.Fatal("expected launchLauncher hook to be called")
	}
	if launched.View() != launcher.ViewEngine {
		t.Errorf("initial view = %q, want engine", launched.View())
	}
	if got := len(launched.GameTemplates()); got != len(projectTemplates) {
		t.Errorf("game templates count = %d, want %d from gamecli registry", got, len(projectTemplates))
	}
	if got := len(launched.AppTemplates()); got != len(launcher.DefaultAppTemplates()) {
		t.Errorf("app templates count = %d, want %d", got, len(launcher.DefaultAppTemplates()))
	}

	// Creating a project through the wired gamecli hook scaffolds a real game project on disk.
	parentDir := t.TempDir()
	launched.OpenNewProject("starter")
	launched.SetNewProjectName("hello-launcher")
	launched.SetNewProjectPath(parentDir)
	launched.ToggleNewProjectGit() // disable git init in unit test
	if err := launched.CreateProject(); err != nil {
		t.Fatalf("CreateProject via gamecli hook: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parentDir, "hello-launcher", "game.yaml")); err != nil {
		t.Fatalf("expected scaffolded game.yaml: %v", err)
	}

	// Creating a standalone NSGo App scaffolds nsgo.yaml, go.mod, and main.go on disk.
	launched.OpenNewApp("nsgo-desktop")
	launched.SetNewProjectName("hello-nsgo-app")
	launched.SetNewProjectAppID("dev.example.hellonsgoapp")
	launched.SetNewProjectPath(parentDir)
	if err := launched.CreateProject(); err != nil {
		t.Fatalf("CreateProject(app) via gamecli hook: %v", err)
	}
	for _, f := range []string{"nsgo.yaml", "go.mod", "main.go"} {
		if _, err := os.Stat(filepath.Join(parentDir, "hello-nsgo-app", f)); err != nil {
			t.Fatalf("expected scaffolded NSGo App file %s: %v", f, err)
		}
	}
}

func TestLauncherCommandRejectsBadViewAndExtraArgs(t *testing.T) {
	var errBuf bytes.Buffer
	code := run([]string{"launcher", "-view", "bogus"}, &app{
		stdout: &bytes.Buffer{},
		stderr: &errBuf,
	})
	if code != 2 || !strings.Contains(errBuf.String(), "unknown -view") {
		t.Fatalf("got code=%d err=%q, want 2 with unknown -view", code, errBuf.String())
	}

	errBuf.Reset()
	code = run([]string{"launcher", "extra-arg"}, &app{
		stdout: &bytes.Buffer{},
		stderr: &errBuf,
	})
	if code != 2 {
		t.Fatalf("got code=%d err=%q, want 2 for positional argument", code, errBuf.String())
	}
}
