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
	if got := len(launched.AllTemplates()); got != len(projectTemplates) {
		t.Errorf("templates count = %d, want %d from gamecli registry", got, len(projectTemplates))
	}

	// Creating a project through the wired gamecli hook scaffolds a real project on disk.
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
