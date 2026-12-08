package gamecli

import (
	"bytes"
	"io"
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

	// Creating a standalone NSGo App scaffolds nsgo.yaml, go.mod, and main.go on disk
	// and invokes `go mod tidy` when a tool runner is configured.
	var tidyCalls []string
	var appLaunched *launcher.Launcher
	code = run([]string{"launcher", "-config", filepath.Join(t.TempDir(), "app-launcher.yaml")}, &app{
		stdout: &out,
		stderr: &errBuf,
		runTool: func(dir, name string, args []string, _, _ io.Writer) error {
			tidyCalls = append(tidyCalls, name+" "+strings.Join(args, " "))
			return nil
		},
		launchLauncher: func(l *launcher.Launcher) { appLaunched = l },
	})
	if code != 0 || appLaunched == nil {
		t.Fatalf("second launcher run failed: code=%d err=%s", code, errBuf.String())
	}
	appLaunched.OpenNewApp("nsgo-desktop")
	appLaunched.SetNewProjectName("hello-nsgo-app")
	appLaunched.SetNewProjectAppID("dev.example.hellonsgoapp")
	appLaunched.SetNewProjectPath(parentDir)
	appLaunched.ToggleNewProjectGit() // disable git init in unit test
	if err := appLaunched.CreateProject(); err != nil {
		t.Fatalf("CreateProject(app) via gamecli hook: %v", err)
	}
	for _, f := range []string{"nsgo.yaml", "go.mod", "main.go"} {
		if _, err := os.Stat(filepath.Join(parentDir, "hello-nsgo-app", f)); err != nil {
			t.Fatalf("expected scaffolded NSGo App file %s: %v", f, err)
		}
	}
	if len(tidyCalls) != 1 || tidyCalls[0] != "go mod tidy" {
		t.Fatalf("expected NSGo App creation to run `go mod tidy`, got %v", tidyCalls)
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
