package gamecli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
)

const hookGameYAML = "version: 2\nplugins:\n  - name: levels\n    module: example.com/levels\nexport:\n  output: dist\n  presets:\n    - platform: web\n"

// newHookGameDir returns a release project listing the levels plugin, with a cmd/editor command when withEditor is set.
func newHookGameDir(t *testing.T, withEditor bool) string {
	t.Helper()
	dir := newGameDir(t, hookGameYAML)
	if withEditor {
		writeFiles(t, dir, map[string]string{
			"cmd/editor/main.go": "package main\n\nimport \"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd\"\n\nfunc main() { editorcmd.Main(editorcmd.Options{}) }\n",
		})
	}
	return dir
}

// hookCall is one run of the project's editor command with -build-hook.
type hookCall struct {
	dir   string
	run   []string
	phase string
	info  editor.BuildInfo
	file  string
}

// recordHooks makes a run the project's editor command by recording each -build-hook call, with the build info file it was given, printing a listing as the command does, and failing with fail for the phase failPhase.
func recordHooks(t *testing.T, a *app, failPhase string, fail error) *[]hookCall {
	t.Helper()
	var calls []hookCall
	a.goRun = func(dir string, args []string, stdout, _ io.Writer) error {
		i := slices.Index(args, "-build-hook")
		if i < 0 || i+3 >= len(args) || args[i+2] != "-build-info" {
			t.Errorf("go %q ran in %s, want -build-hook and -build-info", args, dir)
			return nil
		}
		data, err := os.ReadFile(args[i+3])
		if err != nil {
			t.Fatal(err)
		}
		info, err := editorcmd.ParseBuildInfo(data)
		if err != nil {
			t.Fatalf("build info %s: %v", data, err)
		}
		phase := args[i+1]
		calls = append(calls, hookCall{dir: dir, run: slices.Clone(args[:i]), phase: phase, info: info, file: args[i+3]})
		if phase == failPhase {
			return fail
		}
		fmt.Fprintf(stdout, "build hooks %s: levels\n", phase)
		return nil
	}
	return &calls
}

func TestReleaseRunsPluginBuildHooksAroundNSGoBuild(t *testing.T) {
	dir := newHookGameDir(t, true)
	builds := recordNSGo(t, nil)
	a, stdout, stderr := newTestApp(t)
	hooks := recordHooks(t, a, "", nil)
	var order []string
	nsgo := runNSGo
	runNSGo = func(args, env []string, out, errOut io.Writer) error {
		order = append(order, fmt.Sprintf("nsgo after %d hooks", len(*hooks)))
		return nsgo(args, env, out, errOut)
	}
	if code := run([]string{"release", "-channel", "direct", dir}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if len(*builds) != 1 || !slices.Equal(order, []string{"nsgo after 1 hooks"}) {
		t.Fatalf("nsgo build ran %q in order %q, want once between the hooks", *builds, order)
	}
	want := editor.BuildInfo{ProjectDir: dir, Platform: "web", Targets: []string{"web"}, OutputDir: filepath.Join(dir, "dist"), Channel: "direct"}
	if len(*hooks) != 2 {
		t.Fatalf("ran hooks %+v, want before and after", *hooks)
	}
	for i, phase := range []string{"before", "after"} {
		c := (*hooks)[i]
		if c.phase != phase || c.dir != dir || !slices.Equal(c.run, []string{"run", "./cmd/editor"}) || !reflect.DeepEqual(c.info, want) {
			t.Errorf("hook %d = %+v, want %s with %+v", i, c, phase, want)
		}
	}
	if !strings.Contains(stdout.String(), "build hooks before: levels\n") || !strings.HasSuffix(stdout.String(), "build hooks after: levels\n") {
		t.Errorf("stdout = %q", stdout)
	}
	for _, c := range *hooks {
		if _, err := os.Stat(c.file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("left the build info file %s behind: %v", c.file, err)
		}
	}
}

func TestReleaseDryRunListsPluginBuildHooks(t *testing.T) {
	dir := newHookGameDir(t, true)
	builds := recordNSGo(t, errors.New("ran"))
	a, stdout, stderr := newTestApp(t)
	hooks := recordHooks(t, a, "", nil)
	if code := run([]string{"release", "-dry-run", dir}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if len(*builds) != 0 {
		t.Fatalf("-dry-run ran nsgo build %q", *builds)
	}
	if len(*hooks) != 2 || !(*hooks)[0].info.DryRun || !(*hooks)[1].info.DryRun {
		t.Fatalf("hooks = %+v, want before and after as dry runs", *hooks)
	}
	command := "GOFLAGS=-tags=release go -C " + shellQuote([]string{dir}) + " tool nsgo build -release -target web -output dist\n"
	if want := "build hooks before: levels\n" + command + "build hooks after: levels\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
}

func TestReleaseStopsOnAFailedPluginBuildHook(t *testing.T) {
	dir := newHookGameDir(t, true)
	builds := recordNSGo(t, nil)
	a, _, stderr := newTestApp(t)
	hooks := recordHooks(t, a, "before", errors.New("exit status 1"))
	if code := run([]string{"release", dir}, a); code != 1 {
		t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if len(*builds) != 0 || len(*hooks) != 1 {
		t.Fatalf("after a failed before hook, nsgo build ran %q and hooks %+v", *builds, *hooks)
	}
	if !strings.Contains(stderr.String(), "plugin build hooks before (go run ./cmd/editor in "+dir+")") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestReleaseSkipsPluginBuildHooksWithoutAnEditorCommand(t *testing.T) {
	dir := newHookGameDir(t, false)
	builds := recordNSGo(t, nil)
	// newTestApp's goRun fails the test if anything runs the editor command.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"release", dir}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if len(*builds) != 1 {
		t.Fatalf("nsgo build ran %q", *builds)
	}
	if !strings.Contains(stderr.String(), "skipped the build hooks of plugins levels") {
		t.Fatalf("stderr %q does not note the skipped hooks", stderr)
	}
}

func TestReleasePluginNamesReadsBothVersions(t *testing.T) {
	for _, tc := range []struct {
		yaml string
		want []string
	}{
		{"", nil},
		{"version: 2\n", nil},
		{"version: 2\nplugins:\n  - name: b\n    module: example.com/b\n  - name: a\n    module: example.com/a\n", []string{"b", "a"}},
		{"version: 1\neditor:\n  plugins: [health, terrain]\n", []string{"health", "terrain"}},
	} {
		got, err := releasePluginNames(newGameDir(t, tc.yaml))
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("releasePluginNames(%q) = %q, %v; want %q", tc.yaml, got, err, tc.want)
		}
	}
}
