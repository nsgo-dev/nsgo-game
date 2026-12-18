package editorcmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
)

func TestBuildInfoRoundTripsAsStableJSON(t *testing.T) {
	// The directories must be absolute on the host, so they sit under a temporary directory rather than a Unix path, which Windows does not take as absolute.
	project := filepath.Join(t.TempDir(), "cave")
	output := filepath.Join(project, "dist")
	info := editor.BuildInfo{ProjectDir: project, Platform: "ios", Targets: []string{"ios"}, OutputDir: output, Channel: "store", DryRun: true}
	data, err := editorcmd.MarshalBuildInfo(info)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"version\": 1,\n  \"projectDir\": " + jsonString(t, project) + ",\n  \"platform\": \"ios\",\n  \"targets\": [\n    \"ios\"\n  ],\n  \"outputDir\": " + jsonString(t, output) + ",\n  \"channel\": \"store\",\n  \"dryRun\": true\n}\n"
	if string(data) != want {
		t.Fatalf("MarshalBuildInfo =\n%s\nwant\n%s", data, want)
	}
	got, err := editorcmd.ParseBuildInfo(data)
	if err != nil || !reflect.DeepEqual(got, info) {
		t.Fatalf("ParseBuildInfo = %+v, %v; want %+v", got, err, info)
	}
	again, err := editorcmd.MarshalBuildInfo(got)
	if err != nil || !bytes.Equal(again, data) {
		t.Fatalf("a round trip changed the file:\n%s", again)
	}
	p, o := jsonString(t, project), jsonString(t, output)
	for _, bad := range []string{
		`{"version": 1, "projectDir": ` + p + `, "targets": [], "outputDir": ` + o + `, "extra": 1}`,
		`{"version": 2, "projectDir": ` + p + `, "targets": [], "outputDir": ` + o + `}`,
		`{"version": 1, "projectDir": "p", "targets": [], "outputDir": ` + o + `}`,
		`{"version": 1, "projectDir": ` + p + `, "targets": []}`,
		`{"version": 1, "projectDir": ` + p + `, "targets": [], "outputDir": ` + o + `} {}`,
	} {
		if _, err := editorcmd.ParseBuildInfo([]byte(bad)); err == nil {
			t.Errorf("ParseBuildInfo(%s) accepted it", bad)
		}
	}
}

// TestBuildInfoExamplesOnFormatsPage loads the build info examples of the File Formats page with ParseBuildInfo.
func TestBuildInfoExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "editor/editorcmd", "json") {
		data := ex.Data
		if runtime.GOOS == "windows" {
			// The examples use Unix paths, which Windows takes as absolute only on a volume.
			data = bytes.ReplaceAll(data, []byte(`": "/`), []byte(`": "`+filepath.VolumeName(os.TempDir())+`/`))
		}
		if _, err := editorcmd.ParseBuildInfo(data); err != nil {
			t.Errorf("%s:%d: the example does not load: %v", ex.Page, ex.Line, err)
		}
	}
}

// jsonString is s as a JSON string literal.
func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// writeBuildInfo writes info as a build info file and returns its path.
func writeBuildInfo(t *testing.T, info editor.BuildInfo) string {
	t.Helper()
	data, err := editorcmd.MarshalBuildInfo(info)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "build-info.json")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunBuildHookRunsTheProjectsHooksWithoutAWindow(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"game.yaml":              gameYAML + "plugins:\n  - name: levels\n    module: example.com/levels\n  - name: ghost\n    module: example.com/ghost\n  - name: strip\n    module: example.com/strip\n",
		"scenes/room.scene.yaml": "version: 2\nname: Room\nlayers: []\n",
	})
	var calls []string
	var got []editor.BuildInfo
	levels := editor.Plugin{Name: "levels", Module: "example.com/levels", API: gameplugin.APIVersion, BuildHooks: editor.BuildHooks{
		Before: func(_ context.Context, b editor.BuildInfo) error {
			calls = append(calls, "levels:before")
			got = append(got, b)
			return b.WriteFile("data/levels.yaml", []byte("version: 1\n"))
		},
	}}
	strip := editor.Plugin{Name: "strip", Module: "example.com/strip", API: gameplugin.APIVersion, BuildHooks: editor.BuildHooks{
		Before: func(context.Context, editor.BuildInfo) error {
			calls = append(calls, "strip:before")
			return nil
		},
		After: func(_ context.Context, _ editor.BuildInfo, artifacts []editor.BuildArtifact) error {
			calls = append(calls, "strip:after")
			return errors.New("debug symbols left in " + filepath.Base(artifacts[0].Path))
		},
	}}
	out := filepath.Join(dir, "dist")
	if err := os.MkdirAll(filepath.Join(out, "cave-web"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := func(stdout *bytes.Buffer) editorcmd.Options {
		return editorcmd.Options{Plugins: []editor.Plugin{levels, strip}, Stdout: stdout}
	}
	noWindow := func(*editor.Editor) { t.Error("shown") }
	info := editor.BuildInfo{ProjectDir: dir, Platform: "web", Targets: []string{"web"}, OutputDir: out, Channel: "direct"}

	var stdout, stderr bytes.Buffer
	if err := editorcmd.Run([]string{"-build-hook", "before", "-build-info", writeBuildInfo(t, info)}, opts(&stdout), &stderr, noWindow); err != nil {
		t.Fatalf("-build-hook before = %v (stderr %s)", err, &stderr)
	}
	if stdout.String() != "build hooks before: levels, strip\n" {
		t.Fatalf("stdout = %q", &stdout)
	}
	if !strings.Contains(stderr.String(), "plugin ghost is not on") {
		t.Fatalf("stderr %q does not report the missing ghost plugin", &stderr)
	}
	if !reflect.DeepEqual(calls, []string{"levels:before", "strip:before"}) || !reflect.DeepEqual(got[0], info) {
		t.Fatalf("calls %q with %+v", calls, got)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "data", "levels.yaml")); err != nil || string(data) != "version: 1\n" {
		t.Fatalf("levels.yaml = %q, %v", data, err)
	}

	stdout.Reset()
	calls = nil
	err := editorcmd.Run([]string{"-build-hook", "after", "-build-info", writeBuildInfo(t, info)}, opts(&stdout), &stderr, noWindow)
	if err == nil || !strings.Contains(err.Error(), "plugin strip: build hook after: debug symbols left in cave-web") {
		t.Fatalf("-build-hook after = %v, want the hook's error naming strip", err)
	}
	if stdout.String() != "build hooks after: strip\n" || !reflect.DeepEqual(calls, []string{"strip:after"}) {
		t.Fatalf("stdout %q, calls %q", &stdout, calls)
	}

	// A dry run lists the hooks and passes DryRun on, so WriteFile writes nothing.
	if err := os.Remove(filepath.Join(dir, "data", "levels.yaml")); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	got = nil
	dry := info
	dry.DryRun = true
	if err := editorcmd.Run([]string{"-build-hook", "before", "-build-info", writeBuildInfo(t, dry)}, opts(&stdout), &stderr, noWindow); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "build hooks before (dry run): levels, strip\n" || !got[0].DryRun {
		t.Fatalf("dry run stdout %q, info %+v", &stdout, got)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "levels.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a dry run wrote levels.yaml: %v", err)
	}

	// RequirePlugins refuses to run hooks without every listed plugin.
	o := opts(&stdout)
	o.RequirePlugins = true
	if err := editorcmd.Run([]string{"-build-hook", "before", "-build-info", writeBuildInfo(t, info)}, o, &stderr, noWindow); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("RequirePlugins = %v, want an error naming ghost", err)
	}
}

func TestRunBuildHookWithoutHooksSaysNone(t *testing.T) {
	dir := writeProject(t, map[string]string{"game.yaml": gameYAML, "scenes/room.scene.yaml": "version: 2\nname: Room\nlayers: []\n"})
	var stdout, stderr bytes.Buffer
	info := editor.BuildInfo{ProjectDir: dir, OutputDir: filepath.Join(dir, "dist")}
	if err := editorcmd.Run([]string{"-build-hook", "after", "-build-info", writeBuildInfo(t, info)}, editorcmd.Options{Stdout: &stdout}, &stderr, nil); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "build hooks after: none\n" {
		t.Fatalf("stdout = %q", &stdout)
	}
}

func TestRunBuildHookUsageErrors(t *testing.T) {
	info := writeBuildInfo(t, editor.BuildInfo{ProjectDir: t.TempDir(), OutputDir: t.TempDir()})
	for _, args := range [][]string{
		{"-build-hook", "before"},
		{"-build-info", info},
		{"-build-hook", "during", "-build-info", info},
		{"-build-hook", "before", "-build-info", info, "extra"},
		{"-build-hook", "before", "-build-info", info, "-schema"},
	} {
		var stderr bytes.Buffer
		err := editorcmd.Run(args, editorcmd.Options{}, &stderr, func(*editor.Editor) { t.Error("shown") })
		if err == nil || !strings.Contains(stderr.String(), "usage: editor") {
			t.Errorf("Run(%q) = %v, stderr %q; want a usage error", args, err, &stderr)
		}
	}
}
