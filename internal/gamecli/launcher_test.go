package gamecli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
	"golang.org/x/mod/modfile"
)

func TestLauncherCommandFlagsAndRegistry(t *testing.T) {
	stubGo(t, nil)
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

	// Creating a standalone NSGo App scaffolds nsgo.yaml, go.mod, and main.go on disk, then runs `go mod tidy` through the PrepareProject hook once the project is registered.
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

// TestLauncherTidyFailureKeepsCreatedApp checks that a failing `go mod tidy` (offline, proxy down) does not fail the creation: the app stays on disk and in the project list.
func TestLauncherTidyFailureKeepsCreatedApp(t *testing.T) {
	var out, errBuf bytes.Buffer
	var launched *launcher.Launcher
	code := run([]string{"launcher", "-config", filepath.Join(t.TempDir(), "launcher.yaml")}, &app{
		stdout: &out,
		stderr: &errBuf,
		runTool: func(dir, name string, args []string, _, stderr io.Writer) error {
			if name == "go" {
				fmt.Fprintln(stderr, "dial tcp: lookup proxy.golang.org: no such host")
				return errors.New("exit status 1")
			}
			return nil
		},
		launchLauncher: func(l *launcher.Launcher) { launched = l },
	})
	if code != 0 || launched == nil {
		t.Fatalf("launcher run failed: code=%d err=%s", code, errBuf.String())
	}
	parentDir := t.TempDir()
	launched.OpenNewApp("nsgo-desktop")
	launched.SetNewProjectName("offline-app")
	launched.SetNewProjectPath(parentDir)
	launched.ToggleNewProjectGit()
	if err := launched.CreateProject(); err != nil {
		t.Fatalf("CreateProject with failing tidy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parentDir, "offline-app", "go.mod")); err != nil {
		t.Fatalf("expected scaffolded go.mod: %v", err)
	}
	found := false
	for _, p := range launched.Projects() {
		if p.Name == "offline-app" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected the app in the project list after a tidy failure")
	}
}

// TestScaffoldNSGoAppEngineRequire checks the go.mod engine line for a released, a local and an empty engine selection.
func TestScaffoldNSGoAppEngineRequire(t *testing.T) {
	local := t.TempDir()
	for _, tc := range []struct {
		name, engine, path string
		want               []string
		absent             string
	}{
		{name: "semver", engine: "v0.6.1", want: []string{"require github.com/nsgo-dev/nsgo v0.6.1"}, absent: "replace"},
		{name: "empty", engine: "", want: []string{"require github.com/nsgo-dev/nsgo v0.5.0"}, absent: "replace"},
		{name: "local", engine: "main@abc1234", path: local, want: []string{"require github.com/nsgo-dev/nsgo v0.5.0", "replace github.com/nsgo-dev/nsgo => " + filepath.ToSlash(local)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app")
			if err := scaffoldNSGoApp(dir, launcher.CreateProjectRequest{Kind: launcher.ProjectKindApp, Name: "app", Engine: tc.engine, EnginePath: tc.path}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			mf, err := modfile.Parse("go.mod", data, nil)
			if err != nil {
				t.Fatalf("go.mod does not parse: %v\n%s", err, data)
			}
			if mf.Module == nil {
				t.Fatalf("go.mod has no module line:\n%s", data)
			}
			for _, w := range tc.want {
				if !strings.Contains(string(data), w) {
					t.Errorf("go.mod missing %q:\n%s", w, data)
				}
			}
			if tc.absent != "" && strings.Contains(string(data), tc.absent) {
				t.Errorf("go.mod has unexpected %q:\n%s", tc.absent, data)
			}
		})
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
