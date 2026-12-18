package editor_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
)

// hookRecorder records the build hooks that run, from any goroutine.
type hookRecorder struct {
	mu    sync.Mutex
	calls []string
	infos []editor.BuildInfo
	arts  [][]editor.BuildArtifact
}

func (r *hookRecorder) add(call string, info editor.BuildInfo, arts []editor.BuildArtifact) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
	r.infos = append(r.infos, info)
	r.arts = append(r.arts, arts)
}

func (r *hookRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// hookPlugin returns a plugin named name whose build hooks record their calls in r, and fail with failBefore or failAfter when set.
func hookPlugin(name string, r *hookRecorder, failBefore, failAfter error) editor.Plugin {
	return editor.Plugin{
		Name:   name,
		Module: "example.com/" + name,
		API:    gameplugin.APIVersion,
		BuildHooks: editor.BuildHooks{
			Before: func(_ context.Context, b editor.BuildInfo) error {
				r.add(name+":before", b, nil)
				return failBefore
			},
			After: func(_ context.Context, b editor.BuildInfo, artifacts []editor.BuildArtifact) error {
				r.add(name+":after", b, artifacts)
				return failAfter
			},
		},
	}
}

// openHookEditor returns an editor with plugins registered on the project in dir.
func openHookEditor(t *testing.T, dir string, plugins ...editor.Plugin) *editor.Editor {
	t.Helper()
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plugins {
		if err := ed.RegisterPlugin(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	return ed
}

func TestRunBuildHooksRunsThePluginsThatAreOnInProjectOrder(t *testing.T) {
	dir := writePluginProject(t, "beta", "plain", "alpha")
	var r hookRecorder
	ed := openHookEditor(t, dir,
		hookPlugin("alpha", &r, nil, nil),
		hookPlugin("beta", &r, nil, nil),
		editor.Plugin{Name: "plain", Module: "example.com/plain", API: gameplugin.APIVersion},
		// Registered but not listed by the project, so off.
		hookPlugin("unlisted", &r, nil, nil),
	)
	if got, want := ed.BuildHookPlugins(editor.BuildHookBefore), []string{"beta", "alpha"}; !slices.Equal(got, want) {
		t.Fatalf("BuildHookPlugins(before) = %q, want %q", got, want)
	}
	out := filepath.Join(dir, "dist")
	if err := os.MkdirAll(filepath.Join(out, "game-web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "CREDITS.md"), []byte("# Credits\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := editor.BuildInfo{ProjectDir: dir, Platform: "web", Targets: []string{"web"}, OutputDir: out, Channel: "direct"}
	ran, err := ed.RunBuildHooks(context.Background(), editor.BuildHookBefore, info)
	if err != nil || !slices.Equal(ran, []string{"beta", "alpha"}) {
		t.Fatalf("RunBuildHooks(before) = %q, %v", ran, err)
	}
	if _, err := ed.RunBuildHooks(context.Background(), editor.BuildHookAfter, info); err != nil {
		t.Fatal(err)
	}
	if got, want := r.got(), []string{"beta:before", "alpha:before", "beta:after", "alpha:after"}; !slices.Equal(got, want) {
		t.Fatalf("hooks ran %q, want %q", got, want)
	}
	if b := r.infos[0]; b.ProjectDir != dir || b.Platform != "web" || b.OutputDir != out || b.Channel != "direct" || !slices.Equal(b.Targets, []string{"web"}) {
		t.Fatalf("Before got %+v", b)
	}
	wantArts := []editor.BuildArtifact{{Path: filepath.Join(out, "CREDITS.md")}, {Path: filepath.Join(out, "game-web"), Dir: true}}
	if got := r.arts[2]; !slices.Equal(got, wantArts) {
		t.Fatalf("After artifacts = %+v, want %+v", got, wantArts)
	}
	if _, err := ed.RunBuildHooks(context.Background(), "during", info); err == nil {
		t.Fatal("RunBuildHooks accepted an unknown phase")
	}
}

func TestRunBuildHooksStopsAtTheFirstFailureAndNamesThePlugin(t *testing.T) {
	dir := writePluginProject(t, "alpha", "beta")
	var r hookRecorder
	boom := errors.New("missing level data")
	ed := openHookEditor(t, dir, hookPlugin("alpha", &r, boom, nil), hookPlugin("beta", &r, nil, nil))
	ran, err := ed.RunBuildHooks(context.Background(), editor.BuildHookBefore, editor.BuildInfo{ProjectDir: dir, OutputDir: filepath.Join(dir, "dist")})
	var he *editor.BuildHookError
	if !errors.As(err, &he) || he.Plugin != "alpha" || he.Phase != editor.BuildHookBefore || !errors.Is(err, boom) {
		t.Fatalf("RunBuildHooks = %v, want a BuildHookError for alpha wrapping %v", err, boom)
	}
	if !strings.Contains(err.Error(), "plugin alpha: build hook before: missing level data") {
		t.Fatalf("error %q does not name the plugin and phase", err)
	}
	if !slices.Equal(ran, []string{"alpha"}) || !slices.Equal(r.got(), []string{"alpha:before"}) {
		t.Fatalf("ran %q, calls %q; want only alpha", ran, r.got())
	}
}

func TestBuildInfoWriteFileKeepsToTheProjectAndOutput(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "game")
	out := filepath.Join(root, "out")
	outside := filepath.Join(root, "elsewhere")
	for _, d := range []string{proj, out, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b := editor.BuildInfo{ProjectDir: proj, OutputDir: out}
	png := []byte{0x89, 'P', 'N', 'G', 0, 0, 0, 0}

	for _, tc := range []struct {
		name string
		data []byte
		at   string
	}{
		{"data/levels.yaml", []byte("version: 1\n"), filepath.Join(proj, "data", "levels.yaml")},
		{filepath.Join(out, "web", "notes.txt"), []byte("ok\n"), filepath.Join(out, "web", "notes.txt")},
		{"icons/badge.png", png, filepath.Join(proj, "icons", "badge.png")},
	} {
		if err := b.WriteFile(tc.name, tc.data); err != nil {
			t.Fatalf("WriteFile(%s) = %v", tc.name, err)
		}
		if got, err := os.ReadFile(tc.at); err != nil || string(got) != string(tc.data) {
			t.Fatalf("%s holds %q, %v", tc.at, got, err)
		}
	}

	if err := os.Symlink(outside, filepath.Join(proj, "link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../elsewhere/x.yaml", filepath.Join(outside, "x.yaml"), "link/x.yaml", ".", ""} {
		if err := b.WriteFile(name, []byte("x\n")); !errors.Is(err, editor.ErrBuildHookPath) {
			t.Errorf("WriteFile(%q) = %v, want ErrBuildHookPath", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "x.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused write reached %s: %v", outside, err)
	}
	for _, data := range [][]byte{png, {0xff, 0xfe, 'a'}} {
		if err := b.WriteFile("cache/blob.dat", data); !errors.Is(err, editor.ErrBuildHookBinary) {
			t.Errorf("WriteFile(blob.dat, %q) = %v, want ErrBuildHookBinary", data, err)
		}
	}

	dry := b
	dry.DryRun = true
	if err := dry.WriteFile("dry.yaml", []byte("x: 1\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(proj, "dry.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a dry run wrote dry.yaml: %v", err)
	}
	if err := dry.WriteFile("../elsewhere/y.yaml", []byte("x\n")); !errors.Is(err, editor.ErrBuildHookPath) {
		t.Fatalf("a dry run accepted a path outside: %v", err)
	}
}

// hookReleaseProject writes a release project listing plugins and building the web preset.
func hookReleaseProject(t *testing.T, plugins ...string) string {
	t.Helper()
	extra := "plugins:\n"
	for _, p := range plugins {
		extra += "  - name: " + p + "\n    module: example.com/" + p + "\n"
	}
	return writeBuildReleaseProject(t, extra+"export:\n  output: dist\n  presets:\n    - platform: web\n")
}

func stepIDs(steps []editor.BuildStep) []editor.BuildStepID {
	ids := make([]editor.BuildStepID, len(steps))
	for i, s := range steps {
		ids[i] = s.ID
	}
	return ids
}

func TestBuildReleaseRunsPluginHooksAroundTheBuiltInSteps(t *testing.T) {
	dir := hookReleaseProject(t, "beta", "alpha")
	var r hookRecorder
	beforeOnly := hookPlugin("alpha", &r, nil, nil)
	beforeOnly.BuildHooks.After = nil
	ed := openHookEditor(t, dir, beforeOnly, hookPlugin("beta", &r, nil, nil))
	ed.ReleaseStepRunner = func(_ context.Context, req editor.ReleaseStepRequest, _, _ io.Writer) error {
		r.add(string(req.StepID), editor.BuildInfo{}, nil)
		return nil
	}
	if err := ed.OpenBuildReleaseScreen(); err != nil {
		t.Fatal(err)
	}
	want := []editor.BuildStepID{
		editor.BuildStepCheck, editor.BuildStepPluginsBefore, editor.BuildStepCompile, editor.BuildStepPack,
		editor.BuildStepSign, editor.BuildStepSmokePlaytest, editor.BuildStepMeasure, editor.BuildStepPluginsAfter,
	}
	if got := stepIDs(ed.BuildReleaseSnapshot().Presets[0].Steps); !slices.Equal(got, want) {
		t.Fatalf("steps = %q, want %q", got, want)
	}
	if err := ed.StartReleaseBuild(editor.BuildReleaseOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseBuild(); err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{"check", "beta:before", "alpha:before", "compile", "pack", "sign", "smoke_playtest", "measure", "beta:after"}
	if got := r.got(); !slices.Equal(got, wantCalls) {
		t.Fatalf("ran %q, want %q", got, wantCalls)
	}
	for _, b := range r.infos[1:3] {
		if !b.DryRun || b.Platform != "web" || b.ProjectDir != dir || b.OutputDir != filepath.Join(dir, "dist") || !slices.Equal(b.Targets, []string{"web"}) {
			t.Fatalf("Before got %+v, want a dry run of web into dist", b)
		}
	}
	snap := ed.BuildReleaseSnapshot().Presets[0]
	if snap.Status != editor.BuildPresetDone {
		t.Fatalf("preset %s, want done", snap.Status)
	}
	before := snap.Steps[1]
	if before.Detail != "beta, alpha" || !slices.Equal(before.Commands, []string{"plugin beta: build hook before (dry run)", "plugin alpha: build hook before (dry run)"}) {
		t.Fatalf("plugins step = %+v", before)
	}
}

func TestBuildReleaseFailsOnAPluginHookAndNamesIt(t *testing.T) {
	dir := hookReleaseProject(t, "alpha")
	var r hookRecorder
	ed := openHookEditor(t, dir, hookPlugin("alpha", &r, errors.New("levels.yaml is stale"), nil))
	ed.ReleaseStepRunner = func(_ context.Context, req editor.ReleaseStepRequest, _, _ io.Writer) error {
		r.add(string(req.StepID), editor.BuildInfo{}, nil)
		return nil
	}
	if err := ed.OpenBuildReleaseScreen(); err != nil {
		t.Fatal(err)
	}
	if err := ed.StartReleaseBuild(editor.BuildReleaseOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	err := ed.WaitReleaseBuild()
	if err == nil || !strings.Contains(err.Error(), "plugin alpha: build hook before: levels.yaml is stale") {
		t.Fatalf("WaitReleaseBuild = %v, want the hook's error naming alpha", err)
	}
	if got := r.got(); !slices.Equal(got, []string{"check", "alpha:before"}) {
		t.Fatalf("ran %q; compile ran after a failed hook", got)
	}
	p := ed.BuildReleaseSnapshot().Presets[0]
	if p.Status != editor.BuildPresetFailed || p.Failure == nil || p.Failure.StepID != editor.BuildStepPluginsBefore || !strings.Contains(p.Failure.Headline, "alpha") {
		t.Fatalf("preset %s, failure %+v", p.Status, p.Failure)
	}
}

func TestBuildReleaseWithoutPluginHooksHasNoPluginSteps(t *testing.T) {
	dir := hookReleaseProject(t, "plain")
	ed := openHookEditor(t, dir, editor.Plugin{Name: "plain", Module: "example.com/plain", API: gameplugin.APIVersion})
	if err := ed.OpenBuildReleaseScreen(); err != nil {
		t.Fatal(err)
	}
	want := []editor.BuildStepID{editor.BuildStepCheck, editor.BuildStepCompile, editor.BuildStepPack, editor.BuildStepSign, editor.BuildStepSmokePlaytest, editor.BuildStepMeasure}
	if got := stepIDs(ed.BuildReleaseSnapshot().Presets[0].Steps); !slices.Equal(got, want) {
		t.Fatalf("steps = %q, want %q", got, want)
	}
}
