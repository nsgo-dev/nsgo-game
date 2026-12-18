package gamecli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// refsProject is a project whose scene names a material, which has no uid yet.
var refsProject = map[string]string{
	"game.yaml":                     "version: 2\nname: Cave\nid: dev.example.cave\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
	"scenes/cave.scene.yaml":        "version: 2\nlayers:\n  - name: walls\n    objects:\n      - id: wall\n        material: materials/stone.material.yaml\n",
	"materials/stone.material.yaml": "type: material\nversion: 1\nname: Stone\n",
}

// readPath returns the content of the file at name, a path from the working directory.
func readPath(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestIndexMvAndCheck(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, refsProject)
	t.Chdir(filepath.Join(dir, "scenes"))

	// game index, run below the project root, finds the root, gives both files a uid and writes the index.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"index", "-dry-run"}, a); code != 0 {
		t.Fatalf("index -dry-run exit %d (stderr: %s)", code, stderr)
	}
	// The messages name files with the operating system's separator, as the person would type them.
	if want := filepath.FromSlash("../materials/stone.material.yaml: add a uid\ncave.scene.yaml: add a uid\nwrite ../game.index.yaml\nwrite ../materials/stone.material.yaml\nwrite cave.scene.yaml\n"); stdout.String() != want {
		t.Fatalf("index -dry-run stdout = %q, want %q", stdout, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "game.index.yaml")); !os.IsNotExist(err) {
		t.Fatalf("index -dry-run wrote the index: %v", err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"index"}, a); code != 0 {
		t.Fatalf("index exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(readPath(t, filepath.Join(dir, "materials", "stone.material.yaml")), "\nversion: 1\nuid: ") {
		t.Fatalf("material has no uid:\n%s", readPath(t, filepath.Join(dir, "materials", "stone.material.yaml")))
	}
	a, stdout, _ = newTestApp(t)
	if code := run([]string{"index", dir}, a); code != 0 || stdout.String() != "the index is up to date\n" {
		t.Fatalf("second index exit %d, stdout %q", code, stdout)
	}

	// game mv takes paths from the working directory and rewrites the scene.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mv", "../materials/stone.material.yaml", "../materials/rock.material.yaml"}, a); code != 0 {
		t.Fatalf("mv exit %d (stderr: %s)", code, stderr)
	}
	if want := filepath.FromSlash("move ../materials/stone.material.yaml to ../materials/rock.material.yaml\n") + "cave.scene.yaml:7: update material \"materials/stone.material.yaml\"\n" + filepath.FromSlash("write ../game.index.yaml\nwrite cave.scene.yaml\n"); stdout.String() != want {
		t.Fatalf("mv stdout = %q, want %q", stdout, want)
	}
	if got := readPath(t, "cave.scene.yaml"); !strings.HasSuffix(got, "        material: materials/rock.material.yaml\n") {
		t.Fatalf("scene:\n%s", got)
	}

	// A move made without the tools fails game check at the reference, saying where the file went, until game index follows it.
	if err := os.Rename(filepath.Join(dir, "materials", "rock.material.yaml"), filepath.Join(dir, "materials", "granite.material.yaml")); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 1 {
		t.Fatalf("check exit %d, want 1 (stderr: %s)", code, stderr)
	}
	want := filepath.Join(dir, "scenes", "cave.scene.yaml") + `:7: material "materials/rock.material.yaml": not found; it moved to "materials/granite.material.yaml"; run game index to update the reference` + "\n" + skippedTablesNote + "\ngame check: 1 problem\n"
	if stderr.String() != want {
		t.Fatalf("check stderr = %q, want %q", stderr, want)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"index", "-in", dir}, a); code != 0 {
		t.Fatalf("index exit %d (stderr: %s)", code, stderr)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("check after index exit %d (stderr: %s)", code, stderr)
	}
}

func TestIndexCheckFailsWhenIndexNeedsChanges(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, refsProject)
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"index", "-in", dir, "-check"}, a); code != 1 {
		t.Fatalf("index -check exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "game index: index is out of date") || strings.Contains(stderr.String(), "game index: game index:") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "add a uid") || !strings.Contains(stdout.String(), "write ") {
		t.Fatalf("stdout = %q, want repair plan", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "game.index.yaml")); !os.IsNotExist(err) {
		t.Fatalf("index -check wrote the index: %v", err)
	}
}

func TestIndexCheckProblemKinds(t *testing.T) {
	setupIndexed := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"game.yaml":                     "version: 2\nname: Cave\nid: dev.example.cave\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
			"scenes/cave.scene.yaml":        "version: 2\nlayers:\n  - name: walls\n    objects:\n      - id: wall\n        material: materials/stone.material.yaml\n",
			"materials/stone.material.yaml": "type: material\nversion: 1\nname: Stone\ntexture: art/stone.png\n",
			"art/stone.png":                 "png-v1",
		})
		a, _, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir}, a); code != 0 {
			t.Fatalf("initial index exit %d: %s", code, stderr)
		}
		return dir
	}

	t.Run("up to date", func(t *testing.T) {
		dir := setupIndexed(t)
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir, "-check"}, a); code != 0 {
			t.Fatalf("exit %d, want 0 (stderr: %s)", code, stderr)
		}
		if stdout.String() != "the index is up to date\n" || stderr.Len() != 0 {
			t.Fatalf("stdout=%q stderr=%q", stdout, stderr)
		}
	})

	t.Run("missing uid on new file", func(t *testing.T) {
		dir := setupIndexed(t)
		beforeIndex := readPath(t, filepath.Join(dir, "game.index.yaml"))
		newScene := filepath.Join(dir, "scenes", "hall.scene.yaml")
		const hallYAML = "version: 2\nlayers: []\n"
		if err := os.WriteFile(newScene, []byte(hallYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir, "-check"}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
		}
		if !strings.Contains(stdout.String(), filepath.Join("scenes", "hall.scene.yaml")+": add a uid") {
			t.Errorf("stdout = %q, want add a uid for hall.scene.yaml", stdout)
		}
		if !strings.Contains(stderr.String(), "index is out of date") {
			t.Errorf("stderr = %q", stderr)
		}
		if got := readPath(t, newScene); got != hallYAML {
			t.Errorf("index -check modified %s", newScene)
		}
		if got := readPath(t, filepath.Join(dir, "game.index.yaml")); got != beforeIndex {
			t.Error("index -check modified game.index.yaml")
		}
	})

	t.Run("duplicate uid from copied scene", func(t *testing.T) {
		dir := setupIndexed(t)
		beforeIndex := readPath(t, filepath.Join(dir, "game.index.yaml"))
		orig := readPath(t, filepath.Join(dir, "scenes", "cave.scene.yaml"))
		copyPath := filepath.Join(dir, "scenes", "cave_copy.scene.yaml")
		if err := os.WriteFile(copyPath, []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir, "-check"}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
		}
		if !strings.Contains(stdout.String(), filepath.Join("scenes", "cave_copy.scene.yaml")+": add a uid") {
			t.Errorf("stdout = %q, want add a uid for duplicate uid copy", stdout)
		}
		if !strings.Contains(stderr.String(), "index is out of date") {
			t.Errorf("stderr = %q", stderr)
		}
		if got := readPath(t, copyPath); got != orig {
			t.Error("index -check modified copied scene")
		}
		if got := readPath(t, filepath.Join(dir, "game.index.yaml")); got != beforeIndex {
			t.Error("index -check modified game.index.yaml")
		}
	})

	t.Run("moved file without tools leaves stale reference", func(t *testing.T) {
		dir := setupIndexed(t)
		beforeIndex := readPath(t, filepath.Join(dir, "game.index.yaml"))
		beforeScene := readPath(t, filepath.Join(dir, "scenes", "cave.scene.yaml"))
		if err := os.Rename(filepath.Join(dir, "materials", "stone.material.yaml"), filepath.Join(dir, "materials", "granite.material.yaml")); err != nil {
			t.Fatal(err)
		}
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir, "-check"}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
		}
		if !strings.Contains(stdout.String(), `update material "materials/stone.material.yaml"`) {
			t.Errorf("stdout = %q, want stale material reference update", stdout)
		}
		if !strings.Contains(stderr.String(), "index is out of date") {
			t.Errorf("stderr = %q", stderr)
		}
		if got := readPath(t, filepath.Join(dir, "scenes", "cave.scene.yaml")); got != beforeScene {
			t.Error("index -check modified scene")
		}
		if got := readPath(t, filepath.Join(dir, "game.index.yaml")); got != beforeIndex {
			t.Error("index -check modified game.index.yaml")
		}
	})

	t.Run("stale sha256 hash on non-uid file", func(t *testing.T) {
		dir := setupIndexed(t)
		beforeIndex := readPath(t, filepath.Join(dir, "game.index.yaml"))
		if err := os.WriteFile(filepath.Join(dir, "art", "stone.png"), []byte("png-v2-edited"), 0o644); err != nil {
			t.Fatal(err)
		}
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir, "-check"}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
		}
		if !strings.Contains(stdout.String(), "write ") || !strings.Contains(stdout.String(), "game.index.yaml") {
			t.Errorf("stdout = %q, want write game.index.yaml", stdout)
		}
		if !strings.Contains(stderr.String(), "index is out of date") {
			t.Errorf("stderr = %q", stderr)
		}
		if got := readPath(t, filepath.Join(dir, "game.index.yaml")); got != beforeIndex {
			t.Error("index -check modified game.index.yaml")
		}
	})

	t.Run("stale index entry", func(t *testing.T) {
		dir := setupIndexed(t)
		indexPath := filepath.Join(dir, "game.index.yaml")
		stale := readPath(t, indexPath) + "  - path: z/deleted.png\n    sha256: 0000000000000000000000000000000000000000000000000000000000000000\n"
		if err := os.WriteFile(indexPath, []byte(stale), 0o644); err != nil {
			t.Fatal(err)
		}
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir, "-check"}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
		}
		if !strings.Contains(stdout.String(), "game.index.yaml") {
			t.Errorf("stdout = %q, want write game.index.yaml", stdout)
		}
		if !strings.Contains(stderr.String(), "index is out of date") {
			t.Errorf("stderr = %q", stderr)
		}
		if got := readPath(t, indexPath); got != stale {
			t.Error("index -check modified game.index.yaml")
		}
	})

	t.Run("invalid uid fails without modifying files", func(t *testing.T) {
		dir := setupIndexed(t)
		scenePath := filepath.Join(dir, "scenes", "cave.scene.yaml")
		badScene := "version: 2\nuid: not-a-valid-uid\nlayers: []\n"
		if err := os.WriteFile(scenePath, []byte(badScene), 0o644); err != nil {
			t.Fatal(err)
		}
		a, _, stderr := newTestApp(t)
		if code := run([]string{"index", "-in", dir, "-check"}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
		}
		if !strings.Contains(stderr.String(), `uid "not-a-valid-uid" is not a uid`) {
			t.Errorf("stderr = %q, want invalid uid error", stderr)
		}
		if got := readPath(t, scenePath); got != badScene {
			t.Error("index -check modified scene with invalid uid")
		}
	})
}

func TestIndexRebuildRecoversConflictedIndex(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, refsProject)
	conflictIdx := "<<<<<<< HEAD\nversion: 1\nfiles:\n  - path: scenes/a.scene.yaml\n    uid: abcdefghjkmnp\n=======\nversion: 1\nfiles:\n  - path: scenes/b.scene.yaml\n    uid: bcdefghjkmnpq\n>>>>>>> main\n"
	if err := os.WriteFile(filepath.Join(dir, "game.index.yaml"), []byte(conflictIdx), 0o644); err != nil {
		t.Fatal(err)
	}

	// Normal game index refuses the conflicted index.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"index", "-in", dir}, a); code != 1 {
		t.Fatalf("index on conflicted index exit %d, want 1 (stderr: %s)", code, stderr)
	}

	// game index -rebuild treats the conflicted index as absent and rebuilds it cleanly.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"index", "-in", dir, "-rebuild"}, a); code != 0 {
		t.Fatalf("index -rebuild exit %d, want 0 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "game.index.yaml") {
		t.Errorf("index -rebuild stdout = %q, want game.index.yaml write", stdout)
	}

	// Subsequent normal game index is now up to date.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"index", "-in", dir}, a); code != 0 {
		t.Fatalf("second index exit %d (stderr: %s)", code, stderr)
	}
	if stdout.String() != "the index is up to date\n" {
		t.Errorf("second index stdout = %q, want up to date", stdout)
	}
}

func TestMvAndIndexErrors(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, refsProject)
	outside := t.TempDir()
	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"mv", "a"}, 2, "expected a file to move and where to move it, got 1 arguments"},
		{[]string{"mv", "-in", dir, filepath.Join(dir, "game.yaml"), filepath.Join(dir, "x", "game.yaml")}, 1, "game.yaml and game.index.yaml stay at the project root"},
		{[]string{"mv", "-in", dir, filepath.Join(outside, "a.png"), filepath.Join(dir, "a.png")}, 1, "is not inside the project directory"},
		{[]string{"mv", "-in", dir, dir, filepath.Join(dir, "x")}, 1, "is not inside the project directory"},
		{[]string{"mv", "-in", filepath.Join(dir, "game.yaml"), "a", "b"}, 1, "is not a directory"},
		{[]string{"mv", "-in", filepath.Join(dir, "none"), "a", "b"}, 1, "game mv: "},
		{[]string{"index", "-in", dir, dir}, 2, "specify either -in or a positional directory"},
		{[]string{"index", dir, dir}, 2, "expected at most one directory"},
	}
	for _, tc := range cases {
		a, _, stderr := newTestApp(t)
		if code := run(tc.args, a); code != tc.code {
			t.Errorf("%q exit %d, want %d (stderr: %s)", tc.args, code, tc.code, stderr)
		}
		if !strings.Contains(stderr.String(), tc.want) {
			t.Errorf("%q stderr = %q, want %q", tc.args, stderr, tc.want)
		}
	}
}

func TestMvScreenSpriteAndTextKey(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml":               "version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"art/heart.png":           "png",
		"screens/hud.screen.yaml": "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: hearts\n    type: sprite_row\n    sprite: art/heart.png\n  - id: hint\n    type: label\n    textKey: hud.hint\n",
		"locales/en.yaml":         "version: 1\nlocale: en\nstrings:\n  hud.hint: Jump\n",
	})

	// Move sprite file referenced by screen.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mv", "-in", dir, filepath.Join(dir, "art", "heart.png"), filepath.Join(dir, "art", "ui", "heart.png")}, a); code != 0 {
		t.Fatalf("mv sprite exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), `update sprite "art/heart.png"`) {
		t.Fatalf("mv sprite stdout = %q", stdout)
	}
	if got := readPath(t, filepath.Join(dir, "screens", "hud.screen.yaml")); !strings.Contains(got, "sprite: art/ui/heart.png") {
		t.Fatalf("screen not rewritten:\n%s", got)
	}

	// Rename text key across screen + locale table with -text-key.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mv", "-in", dir, "-text-key", "hud.hint", "hud.tip"}, a); code != 0 {
		t.Fatalf("mv -text-key exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), `update text key "hud.hint"`) || !strings.Contains(stdout.String(), `update string key "hud.hint"`) {
		t.Fatalf("mv -text-key stdout = %q", stdout)
	}
	if got := readPath(t, filepath.Join(dir, "screens", "hud.screen.yaml")); !strings.Contains(got, "textKey: hud.tip") {
		t.Fatalf("screen textKey not rewritten:\n%s", got)
	}
	if got := readPath(t, filepath.Join(dir, "locales", "en.yaml")); !strings.Contains(got, "hud.tip: Jump") {
		t.Fatalf("locale string key not rewritten:\n%s", got)
	}
}

func TestMvPackFolderAndRefusal(t *testing.T) {
	dir := t.TempDir()
	const initialGameYAML = `version: 2
name: PackDemo
id: dev.nsgo.packdemo
appVersion: 0.1.0
window:
  width: 640
  height: 360
packs:
  - name: tiles
    kind: asset
    packVersion: 1.0.0
    sha256: 0000000000000000000000000000000000000000000000000000000000000000
    dir: packs/tiles
    files:
      - pack.yaml
      - tiles.png
`
	writeFiles(t, dir, map[string]string{
		"game.yaml":             initialGameYAML,
		"packs/tiles/pack.yaml": "version: 1\n",
		"packs/tiles/tiles.png": "png",
	})

	// Moving a single tracked pack file out is refused before anything changes.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"mv", "-in", dir, filepath.Join(dir, "packs", "tiles", "tiles.png"), filepath.Join(dir, "art", "tiles.png")}, a); code != 1 {
		t.Fatalf("mv tracked pack file exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), `belongs to installed pack "tiles"`) {
		t.Fatalf("stderr = %q", stderr)
	}

	// Dry-run reports the folder move and game.yaml pack dir update without changing disk.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mv", "-in", dir, "-dry-run", filepath.Join(dir, "packs", "tiles"), filepath.Join(dir, "art", "tiles")}, a); code != 0 {
		t.Fatalf("mv -dry-run pack folder exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), `update pack dir "packs/tiles"`) || !strings.Contains(stdout.String(), "write ") {
		t.Fatalf("mv -dry-run stdout = %q", stdout)
	}
	if got := readPath(t, filepath.Join(dir, "game.yaml")); got != initialGameYAML {
		t.Fatalf("dry-run modified game.yaml:\n%s", got)
	}

	// Moving the pack folder rewrites packs[].dir in place and passes game check.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mv", "-in", dir, filepath.Join(dir, "packs", "tiles"), filepath.Join(dir, "art", "tiles")}, a); code != 0 {
		t.Fatalf("mv pack folder exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), `update pack dir "packs/tiles"`) {
		t.Fatalf("mv stdout = %q", stdout)
	}
	if got, want := readPath(t, filepath.Join(dir, "game.yaml")), strings.Replace(initialGameYAML, "dir: packs/tiles", "dir: art/tiles", 1); got != want {
		t.Fatalf("game.yaml:\n%s\nwant:\n%s", got, want)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("check after pack move exit %d (stderr: %s)", code, stderr)
	}
}

func TestMvTextKeyDelegatesToProjectEditorCommand(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml":          "version: 2\nname: Demo\nid: dev.nsgo.demo\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"cmd/editor/main.go": "package main\n\nimport \"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd\"\n\nfunc main() { editorcmd.Main(editorcmd.Options{}) }\n",
	})

	var gotDir string
	var gotArgs []string
	a, stdout, stderr := newTestApp(t)
	a.goRun = func(runDir string, args []string, out, _ io.Writer) error {
		gotDir = runDir
		gotArgs = append([]string(nil), args...)
		_, _ = io.WriteString(out, "delegated rename plan\n")
		return nil
	}

	if code := run([]string{"mv", "-in", dir, "-text-key", "-dry-run", "item.old", "item.new"}, a); code != 0 {
		t.Fatalf("mv -text-key -dry-run exit %d (stderr: %s)", code, stderr)
	}
	if gotDir != dir {
		t.Fatalf("goRun dir = %q, want %q", gotDir, dir)
	}
	wantArgs := []string{"run", "./cmd/editor", "-rename-text-key", dir, "-dry-run", "--", "item.old", "item.new"}
	if strings.Join(gotArgs, "|") != strings.Join(wantArgs, "|") {
		t.Fatalf("goRun args = %q, want %q", gotArgs, wantArgs)
	}
	if stdout.String() != "delegated rename plan\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}

	// Non-editorcmd cmd/editor prints fallback note and renames screen + locale directly.
	dir2 := t.TempDir()
	writeFiles(t, dir2, map[string]string{
		"game.yaml":               "version: 2\nname: Demo\nid: dev.nsgo.demo\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"cmd/editor/main.go":      "package main\n\nfunc main() {}\n",
		"screens/hud.screen.yaml": "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: hint\n    type: label\n    textKey: hud.hint\n",
		"locales/en.yaml":         "version: 1\nlocale: en\nstrings:\n  hud.hint: Jump\n",
	})
	a2, stdout2, stderr2 := newTestApp(t)
	if code := run([]string{"mv", "-in", dir2, "-text-key", "-dry-run", "hud.hint", "hud.tip"}, a2); code != 0 {
		t.Fatalf("fallback mv -text-key exit %d (stderr: %s)", code, stderr2)
	}
	if !strings.Contains(stderr2.String(), "does not use package editorcmd") {
		t.Fatalf("stderr = %q, want editorcmd fallback note", stderr2.String())
	}
	if !strings.Contains(stdout2.String(), `update text key "hud.hint"`) {
		t.Fatalf("stdout = %q", stdout2.String())
	}
}

func TestMoveScreenFragmentAndRenameOverrideTextKey(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml": "version: 2\nname: MenuTest\nid: dev.nsgo.menutest\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"screens/parts/big_button.screen.yaml": `version: 1
designWidth: 200
designHeight: 48
nodes:
  - id: frame
    type: button
    anchor: fill
    width: 180
    height: 44
    background: '#22304a'
  - id: label
    type: label
    anchor: center
    height: 20
    textKey: ui.ok
    textColor: '#ffffff'
`,
		"screens/menu.screen.yaml": `# Menu screen
version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: play
    screen: screens/parts/big_button.screen.yaml
    anchor: bottom_center
    offset:
      "y": 24
    overrides:
      label: {textKey: menu.play}
      frame: {width: 220}
`,
		"locales/en.yaml": "version: 1\nlocale: en\nstrings:\n  ui.ok: OK\n  menu.play: Play\n",
	})

	a, _, stderr := newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("initial check exit %d (stderr: %s)", code, stderr)
	}

	// Move fragment via game mv.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"mv", "-in", dir, filepath.Join(dir, "screens", "parts", "big_button.screen.yaml"), filepath.Join(dir, "screens", "components", "big_button.screen.yaml")}, a); code != 0 {
		t.Fatalf("game mv fragment exit %d (stderr: %s)", code, stderr)
	}
	if got := readPath(t, filepath.Join(dir, "screens", "menu.screen.yaml")); !strings.Contains(got, "screen: screens/components/big_button.screen.yaml") {
		t.Fatalf("menu.screen.yaml did not update screen path:\n%s", got)
	}

	// Rename overridden text key via game mv -text-key.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"mv", "-in", dir, "-text-key", "menu.play", "menu.start"}, a); code != 0 {
		t.Fatalf("game mv -text-key exit %d (stderr: %s)", code, stderr)
	}
	if got := readPath(t, filepath.Join(dir, "screens", "menu.screen.yaml")); !strings.Contains(got, "label: {textKey: menu.start}") {
		t.Fatalf("menu.screen.yaml did not update override textKey:\n%s", got)
	}
	if got := readPath(t, filepath.Join(dir, "locales", "en.yaml")); !strings.Contains(got, "menu.start: Play") {
		t.Fatalf("locales/en.yaml did not update textKey:\n%s", got)
	}

	// Project remains clean under game check.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("check after moves exit %d (stderr: %s)", code, stderr)
	}
}
