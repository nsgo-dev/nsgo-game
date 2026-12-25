//go:build !js && !wasm

package launcher

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestScaffoldKilnSceneAssetIsAValidScene(t *testing.T) {
	dir := t.TempDir()
	path, err := scaffoldKilnSceneAsset(dir, "character")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.Parse(data); err != nil {
		t.Fatalf("sceneformat rejects the scaffold: %v\n%s", err, data)
	}
	nodes, _, issues, err := loadKilnSceneWithChecks(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("scaffold has issues: %v", issues)
	}
	var kinds []string
	for _, n := range nodes {
		if n.Depth == 2 {
			kinds = append(kinds, n.Kind)
		}
	}
	if want := []string{"camera", "light", "mesh"}; !slices.Equal(kinds, want) {
		t.Fatalf("object kinds = %v, want %v", kinds, want)
	}
}

func TestScaffoldKilnSceneAssetKeepsAnExistingScene(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "character.scene.yaml")
	const edited = "version: 4\nname: Hand Edited\n"
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := scaffoldKilnSceneAsset(dir, "character"); err == nil {
		t.Fatal("expected an error for an existing scene")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != edited {
		t.Fatalf("existing scene was replaced:\n%s", data)
	}
}

func TestParseKilnInitArgs(t *testing.T) {
	for _, tc := range []struct {
		args            []string
		wantKind, wantD string
	}{
		{nil, "character", filepath.Join("assets", "character")},
		{[]string{"-template", "prop", "/p/assets/prop"}, "prop", "/p/assets/prop"},
		{[]string{"--template=scene"}, "scene", filepath.Join("assets", "scene")},
		{[]string{"-force", "/x", "-template", "sculpt"}, "sculpt", "/x"},
	} {
		kind, dir := parseKilnInitArgs(tc.args)
		if kind != tc.wantKind || dir != tc.wantD {
			t.Errorf("parseKilnInitArgs(%q) = %q, %q; want %q, %q", tc.args, kind, dir, tc.wantKind, tc.wantD)
		}
	}
}

func TestRunKilnWithInitFallbackUsesKilnArgv(t *testing.T) {
	target := filepath.Join(t.TempDir(), "assets", "prop")
	if err := runKilnWith("", "", []string{"init", "-template", "prop", target}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "prop.scene.yaml")); err != nil {
		t.Fatalf("expected prop.scene.yaml in the target dir: %v", err)
	}
}

// writeArgvScript writes a shell script that prints its working directory and each argument, one per line.
func writeArgvScript(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell script as a stand-in binary")
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"pwd=$(pwd -P)\"\nfor a in \"$@\"; do echo \"arg=$a\"; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func collectLog(lines *[]string) func(LogLevel, string) {
	return func(_ LogLevel, s string) { *lines = append(*lines, s) }
}

func TestRunKilnWithPassesAnAbsoluteScenePath(t *testing.T) {
	ws := t.TempDir()
	bin := writeArgvScript(t, ws, "kiln")
	if err := os.MkdirAll(filepath.Join(ws, "proj", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	scene := filepath.Join(ws, "proj", "assets", "a.scene.yaml")
	if err := os.WriteFile(scene, []byte("version: 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
	var lines []string
	if err := runKilnWith(bin, "", []string{"render", filepath.Join("proj", "assets", "a.scene.yaml")}, collectLog(&lines)); err != nil {
		t.Fatal(err)
	}
	want := "arg=" + scene
	if !slices.Contains(lines, want) {
		t.Fatalf("kiln output %q does not contain %q", lines, want)
	}
}

func TestRunKilnWithGameFallbackRunsInProjectRoot(t *testing.T) {
	ws := t.TempDir()
	gameBin := writeArgvScript(t, ws, "game")
	root := filepath.Join(ws, "proj")
	levels := filepath.Join(root, "assets", "levels")
	if err := os.MkdirAll(levels, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "game.yaml"), []byte("version: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scene := filepath.Join(levels, "a.scene.yaml")
	if err := os.WriteFile(scene, []byte("version: 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"bake", scene}, {"export", scene}, {"render", scene}} {
		var lines []string
		if err := runKilnWith("", gameBin, args, collectLog(&lines)); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !slices.Contains(lines, "pwd="+realRoot) {
			t.Errorf("%s fallback ran outside the project root: %q", args[0], lines)
		}
		if !slices.Contains(lines, "arg="+scene) {
			t.Errorf("%s fallback did not get the absolute scene path: %q", args[0], lines)
		}
	}
}

func TestLoadKilnSceneResolvesModelsFromProjectRoot(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"models", filepath.Join("assets", "levels")} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "game.yaml"), []byte("version: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "models", "crate.glb"), []byte("glTF"), 0o644); err != nil {
		t.Fatal(err)
	}
	scene := filepath.Join(root, "assets", "levels", "a.scene.yaml")
	write := func(model string) []string {
		t.Helper()
		doc := "version: 2\nlayers:\n  - name: l\n    objects:\n      - id: crate\n        model: " + model + "\n"
		if err := os.WriteFile(scene, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, issues, err := loadKilnSceneWithChecks(scene)
		if err != nil {
			t.Fatal(err)
		}
		return issues
	}
	if issues := write("models/crate.glb"); len(issues) != 0 {
		t.Fatalf("model under the project root reported missing: %v", issues)
	}
	// A model beside the scene is not where the engine looks for it.
	if err := os.WriteFile(filepath.Join(root, "assets", "levels", "side.glb"), []byte("glTF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if issues := write("side.glb"); len(issues) != 1 || !strings.HasPrefix(issues[0], "missing-model:") {
		t.Fatalf("model beside the scene should be reported missing, got %v", issues)
	}
}

func TestShortEngineVersion(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"v0.5.0", "v0.5.0"},
		{"main@93838ce", "main@93838ce"},
		{"fix/launcher-acceptance-defects@abc1234", "fix/launcher-acceptance-defects@abc1234"},
		{"feature/launcher-real-mode-fixes@abc1234", "feature/launcher-real-mode-fixes@abc1234"},
		{"v0.5.1-nightly.20261208.0.20261208141945-f98798a613eb", "v0.5.1-nightly.20261208 (f98798a)"},
		{"v0.5.1-0.20261208141945-f98798a613eb", "v0.5.1-20261208 (f98798a)"},
		{"v0.0.0-20261114123456-abcdef123456", "v0.0.0-20261114 (abcdef1)"},
		{"v0.5.1-rc.10.0.20261208141945-f98798a613eb", "v0.5.1-rc.10 (f98798a)"},
		{"v2.0.0-20261114123456-abcdef123456+incompatible", "v2.0.0-20261114 (abcdef1)"},
	} {
		if got := shortEngineVersion(tc.in); got != tc.want {
			t.Errorf("shortEngineVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func engineIDs(es []EngineInstall) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.ID
	}
	return out
}

func TestSelectPriorityEngines(t *testing.T) {
	engines := []EngineInstall{
		{ID: "n1", Channel: "Nightly", Version: "v0.0.0-20261208000000-aaaaaaaaaaaa"},
		{ID: "n2", Channel: "Nightly", Version: "v0.0.0-20261207000000-bbbbbbbbbbbb"},
		{ID: "beta", Channel: "Beta", Version: "v0.6.0-beta.1"},
		{ID: "local", Channel: "Local", Version: "main@abc1234", IsLocal: true},
		{ID: "s1", Channel: "Stable", Version: "v0.5.0"},
		{ID: "s2", Channel: "Stable", Version: "v0.4.0"},
	}
	if got, want := engineIDs(selectPriorityEngines(engines, "n2", 4)), []string{"n2", "s1", "s2", "local"}; !slices.Equal(got, want) {
		t.Fatalf("selectPriorityEngines = %v, want %v", got, want)
	}
	if got, want := engineIDs(selectPriorityEngines(engines, "", 10)), []string{"s1", "s2", "local", "beta", "n1", "n2"}; !slices.Equal(got, want) {
		t.Fatalf("selectPriorityEngines = %v, want %v", got, want)
	}
	if got := selectPriorityEngines(engines, "", 0); got != nil {
		t.Fatalf("limit 0 = %v, want nil", got)
	}
}

func TestSortEnginesByChannel(t *testing.T) {
	engines := []EngineInstall{
		{ID: "n", Channel: "Nightly", Version: "v0.0.0-20261208000000-aaaaaaaaaaaa"},
		{ID: "local", Channel: "Local", Version: "main@abc1234", IsLocal: true},
		{ID: "rc", Channel: "RC", Version: "v0.6.0-rc.1"},
		{ID: "s-old", Channel: "Stable", Version: "v0.4.0"},
		{ID: "s-new", Channel: "Stable", Version: "v0.5.0"},
	}
	sortEnginesByChannel(engines)
	if got, want := engineIDs(engines), []string{"s-new", "s-old", "rc", "local", "n"}; !slices.Equal(got, want) {
		t.Fatalf("sortEnginesByChannel = %v, want %v", got, want)
	}
}

func TestClassifyVersionChannel(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want ReleaseChannel
	}{
		{"v0.5.0", ChannelStable},
		{"v0.0.0-20261114123456-abcdef123456", ChannelNightly},
		{"v0.5.1-0.20261208141945-f98798a613eb", ChannelNightly},
		{"v0.5.1-nightly.20261208", ChannelNightly},
		{"v0.6.0-rc.1", ChannelRC},
		{"v0.6.0-beta.2", ChannelBeta},
	} {
		if got := classifyVersionChannel(tc.in); got != tc.want {
			t.Errorf("classifyVersionChannel(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// lodAlternateGLTF is a model of one triangle whose node Body has an MSFT_lod alternate with a child, Decals_LOD1, 50 to the right, which is drawn at level 1 only.
const lodAlternateGLTF = `{
  "asset": {"version": "2.0"}, "scene": 0, "scenes": [{"nodes": [0]}], "extensionsUsed": ["MSFT_lod"],
  "nodes": [
    {"name": "Body", "mesh": 0, "extensions": {"MSFT_lod": {"ids": [1]}}},
    {"name": "Body_LOD1", "mesh": 0, "children": [2]},
    {"name": "Decals_LOD1", "mesh": 0, "translation": [50, 0, 0]}
  ],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]}],
  "bufferViews": [{"buffer": 0, "byteLength": 36}],
  "buffers": [{"byteLength": 36, "uri": "data:application/octet-stream;base64,AAAAAAAAAAAAAAAAAACAPwAAAAAAAAAAAAAAAAAAgD8AAAAA"}]
}`

func TestKilnSceneCountsLeaveOutCoarserLODNodes(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{
		"models/body.gltf": lodAlternateGLTF,
		"body.scene.yaml":  "version: 4\nname: Body\nlayers:\n  - name: main\n    objects:\n      - id: body\n        model: models/body.gltf\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s3d, err := loadKilnScene3D(filepath.Join(dir, "body.scene.yaml"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(s3d.built.Drawables); n != 2 || s3d.meshCount != 1 || s3d.triCount != 1 {
		t.Fatalf("%d drawables counted as %d meshes with %d triangles, want 2 with the finest level's one mesh and triangle", n, s3d.meshCount, s3d.triCount)
	}
}
