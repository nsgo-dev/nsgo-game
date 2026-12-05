package gamecli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// diffRepoFiles is the project the diff tests compare between HEAD~1 and HEAD.
var diffRepoBase = map[string]string{
	"scenes/level_01.scene.yaml": `version: 2
name: Level One
virtualWidth: 640
virtualHeight: 360
layers:
  - name: actors
    space: world
    objects:
      - id: door
        name: Door
        prefab: prefabs/door.prefab.yaml
        x: 120
        y: 80
        components:
          health:
            max: 2
      - id: enemy_1
        name: Enemy 1
        scene: scenes/enemy.scene.yaml
        x: 200
        y: 100
        overrides:
          body:
            x: 4
      - id: holder_a
        children:
          - id: gem
            sprite:
              atlas: props
              frame: gem
      - id: holder_b
  - name: props
    space: world
    objects:
      - id: crate
        sprite:
          atlas: props
          frame: crate
        x: 40
`,
	"prefabs/slime.prefab.yaml": `version: 1
name: slime
components:
  health:
    max: 2
`,
	"data/enemies.yaml": `version: 1
rows:
  - id: goblin
    name: Cave Goblin
    hp: 45
  - id: dragon
    name: Ancient Wyrm
    hp: 1200
  - id: golem
    name: Stone Golem
    hp: 300
`,
	"scenes/old_room.scene.yaml": `version: 2
uid: scene00000001
name: Old Room
layers:
  - name: world
    objects:
      - id: old_a
        sprite:
          atlas: tiles
          frame: floor
      - id: old_b
        sprite:
          atlas: tiles
          frame: wall
      - id: old_c
        sprite:
          atlas: tiles
          frame: door
      - id: old_d
        sprite:
          atlas: tiles
          frame: chest
      - id: old_e
        sprite:
          atlas: tiles
          frame: stairs
      - id: old_f
        sprite:
          atlas: tiles
          frame: torch
`,
	"game.index.yaml": `version: 1
files:
  - path: scenes/old_room.scene.yaml
    uid: scene00000001
`,
	"notes.md": "one\n",
}

var diffRepoHead = map[string]string{
	"scenes/level_01.scene.yaml": `version: 2
name: Level One Revised
virtualWidth: 800
virtualHeight: 360
layers:
  - name: actors
    space: world
    objects:
      - id: enemy_1
        name: Enemy 1
        scene: scenes/enemy_v2.scene.yaml
        x: 200
        y: 100
        overrides:
          body:
            x: 9
      - id: holder_a
        children:
          - id: guard
            name: Guard
      - id: holder_b
        children:
          - id: gem
            sprite:
              atlas: props
              frame: gem
  - name: props
    space: world
    objects:
      - id: door
        name: Door
        prefab: prefabs/door.prefab.yaml
        x: 140
        y: 80
        components:
          health:
            max: 5
`,
	"prefabs/slime.prefab.yaml": `version: 1
inherits: prefabs/base.prefab.yaml
name: slime_blue
components:
  health:
    max: 3
  patrol:
    speed: 24
`,
	"data/enemies.yaml": `version: 1
rows:
  - id: goblin
    name: Cave Goblin
    hp: 60
    speed: 3
  - id: slime
    name: Slime
    hp: 20
  - id: golem
    name: Stone Golem
    hp: 300
`,
	"scenes/new_room.scene.yaml": `version: 2
uid: scene00000001
name: New Room
virtualWidth: 320
virtualHeight: 180
layers:
  - name: world
    space: screen
    objects:
      - id: new_a
        x: 10
      - id: new_b
        y: 20
      - id: new_c
        rotation: 1
      - id: new_d
        z: 2
      - id: new_e
        alpha: 0.5
      - id: new_f
        flipX: true
`,
	"game.index.yaml": `version: 1
files:
  - path: scenes/new_room.scene.yaml
    uid: scene00000001
`,
	"notes.md": "two\n",
}

// requireDiffGit skips a test when git is not on PATH.
func requireDiffGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
}

// gitRun runs git in dir and fails the test when it fails.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// writeDiffFiles writes files into dir, creating their directories.
func writeDiffFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// setupDiffRepo creates a Git repository with the base files committed and then the head files committed.
func setupDiffRepo(t *testing.T) string {
	t.Helper()
	requireDiffGit(t)
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	gitRun(t, dir, "config", "user.email", "diff@example.com")
	gitRun(t, dir, "config", "user.name", "Diff Test")
	gitRun(t, dir, "config", "commit.gpgsign", "false")
	writeDiffFiles(t, dir, diffRepoBase)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	writeDiffFiles(t, dir, diffRepoHead)
	if err := os.Remove(filepath.Join(dir, "scenes", "old_room.scene.yaml")); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "head")
	return dir
}

// diffGoldenPath returns the path of a golden file beside this test, relative to the working directory, which go test sets to the package directory.
func diffGoldenPath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join("testdata", "diff", name)
}

func TestDiffRevisionReportGolden(t *testing.T) {
	dir := setupDiffRepo(t)

	// The rename the report must find comes from the scene file's uid, not Git's similarity detection.
	status := gitRun(t, dir, "diff", "--name-status", "-M", "HEAD~1", "HEAD", "--", "scenes/old_room.scene.yaml", "scenes/new_room.scene.yaml")
	if strings.Contains(status, "R") {
		t.Fatalf("fixture's Git detected the rename itself; make the two files less alike:\n%s", status)
	}

	for _, format := range []string{"text", "markdown", "yaml"} {
		t.Run(format, func(t *testing.T) {
			a, stdout, stderr := newTestApp(t)
			if code := run([]string{"diff", "-in", dir, "-format", format, "HEAD~1..HEAD"}, a); code != 0 {
				t.Fatalf("game diff exit %d: %s", code, stderr)
			}
			got := stdout.String()
			path := diffGoldenPath(t, "scene-prefab-table."+format+".golden")
			if *update {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to write it)", err)
			}
			if got != string(want) {
				t.Errorf("game diff -format %s =\n%s\nwant\n%s", format, got, want)
			}
		})
	}
}

func TestDiffCheckNoChangesAndBadRevision(t *testing.T) {
	dir := setupDiffRepo(t)

	a, stdout, _ := newTestApp(t)
	if code := run([]string{"diff", "-in", dir, "HEAD..HEAD"}, a); code != 0 {
		t.Fatalf("HEAD..HEAD exit %d, want 0", code)
	}
	if stdout.String() != "" {
		t.Fatalf("HEAD..HEAD wrote %q, want nothing", stdout.String())
	}

	a, _, stderr := newTestApp(t)
	if code := run([]string{"diff", "-in", dir, "-check", "HEAD~1..HEAD"}, a); code != 1 {
		t.Fatalf("-check with changes exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "found changes") {
		t.Fatalf("-check stderr = %q, want found changes", stderr.String())
	}

	a, _, stderr = newTestApp(t)
	if code := run([]string{"diff", "-in", dir, "nope..HEAD"}, a); code != 1 {
		t.Fatalf("bad revision exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "game diff:") {
		t.Fatalf("bad revision stderr = %q", stderr.String())
	}

	a, _, stderr = newTestApp(t)
	if code := run([]string{"diff", "-in", dir, "-format", "xml"}, a); code != 2 {
		t.Fatalf("bad format exit %d, want 2: %s", code, stderr)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"diff", "-in", dir, "-old", "one"}, a); code != 2 {
		t.Fatalf("-old without -new exit %d, want 2: %s", code, stderr)
	}

	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"diff", "-in", dir, "HEAD~1..HEAD", "--", filepath.Join(dir, "data")}, a); code != 0 {
		t.Fatalf("pathspec exit %d: %s", code, stderr)
	}
	if out := stdout.String(); !strings.Contains(out, "data/enemies.yaml") || strings.Contains(out, "scenes/level_01.scene.yaml") {
		t.Fatalf("pathspec output =\n%s\nwant only data/enemies.yaml", out)
	}
}

func TestDiffFilePairPatch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.scene.yaml")
	newPath := filepath.Join(dir, "new.scene.yaml")
	oldBody := "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: crate\n        x: 10\n"
	newBody := "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: crate\n        x: 20\n        y: 5\n"
	if err := os.WriteFile(oldPath, []byte(oldBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte(newBody), 0o644); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"diff", "-old", oldPath, "-new", newPath, "-path", "scenes/level.scene.yaml", "-patch"}, a); code != 0 {
		t.Fatalf("file pair -patch exit %d: %s", code, stderr)
	}
	out := stdout.String()
	for _, want := range []string{
		"scenes/level.scene.yaml\n",
		"      ~ x: 10 → 20\n",
		"diff --git a/scenes/level.scene.yaml b/scenes/level.scene.yaml",
		"--- a/scenes/level.scene.yaml",
		"+++ b/scenes/level.scene.yaml",
		"@@",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("file pair -patch output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, oldPath) || strings.Contains(out, newPath) {
		t.Errorf("file pair -patch output names the temporary files:\n%s", out)
	}
}

func TestDiffFilePairPatchRequiresFilePair(t *testing.T) {
	a, _, stderr := newTestApp(t)
	if code := run([]string{"diff", "-patch"}, a); code != 2 {
		t.Fatalf("diff -patch without -old/-new exit %d, want 2: %s", code, stderr)
	}
}

func TestDiffFilePairForGitDifftool(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.scene.yaml")
	newPath := filepath.Join(dir, "new.scene.yaml")
	oldBody := "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: crate\n        x: 10\n"
	newBody := "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: crate\n        x: 20\n        y: 5\n"
	if err := os.WriteFile(oldPath, []byte(oldBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte(newBody), 0o644); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"diff", "-old", oldPath, "-new", newPath, "-path", "scenes/level.scene.yaml"}, a); code != 0 {
		t.Fatalf("file pair exit %d: %s", code, stderr)
	}
	out := stdout.String()
	for _, want := range []string{"scenes/level.scene.yaml\n", "  scene\n", "    object crate layer world\n", "      ~ x: 10 → 20\n", "      + y: 5\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("file pair output lacks %q:\n%s", want, out)
		}
	}
}
