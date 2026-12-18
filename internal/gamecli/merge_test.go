package gamecli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/scenemerge"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func writeSceneFile(t *testing.T, path string, doc *sceneformat.SceneDoc) {
	t.Helper()
	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode(%s): %v", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func sampleMergeBase() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version:       2,
		Name:          "Level 1",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Order: 10,
				Objects: []sceneformat.ObjectDoc{
					{ID: "knight", X: 400, Y: 222, Z: 10},
					{ID: "door", X: 584, Y: 260},
				},
			},
		},
	}
}

func TestMergeCleanInPlaceAndOut(t *testing.T) {
	dir := t.TempDir()
	base := sampleMergeBase()
	ours := sampleMergeBase()
	ours.Layers[0].Objects[0].X = 420
	theirs := sampleMergeBase()
	theirs.Layers[0].Objects[1].X = 600

	baseFile := filepath.Join(dir, "base.scene.yaml")
	oursFile := filepath.Join(dir, "ours.scene.yaml")
	theirsFile := filepath.Join(dir, "theirs.scene.yaml")
	outFile := filepath.Join(dir, "merged.scene.yaml")
	writeSceneFile(t, baseFile, base)
	writeSceneFile(t, oursFile, ours)
	writeSceneFile(t, theirsFile, theirs)

	// With -out: ours stays untouched, merged scene is written to outFile.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"merge", "-out", outFile, baseFile, oursFile, theirsFile, "scenes/level_01.scene.yaml"}, a); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse merged: %v", err)
	}
	if merged.Layers[0].Objects[0].X != 420 || merged.Layers[0].Objects[1].X != 600 {
		t.Errorf("merged positions = (%v, %v), want (420, 600)", merged.Layers[0].Objects[0].X, merged.Layers[0].Objects[1].X)
	}

	// Without -out: overwrites ours in place (as Git expects).
	a, _, stderr = newTestApp(t)
	if code := run([]string{"merge", baseFile, oursFile, theirsFile, "scenes/level_01.scene.yaml"}, a); code != 0 {
		t.Fatalf("in-place exit %d: %s", code, stderr)
	}
	inPlace, err := os.ReadFile(oursFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(inPlace, raw) {
		t.Errorf("in-place output differs from -out:\n%s\nvs\n%s", inPlace, raw)
	}
}

func TestMergeConflictWritesValidConflictYAMLAndExits1(t *testing.T) {
	dir := t.TempDir()
	base := sampleMergeBase()
	ours := sampleMergeBase()
	ours.Layers[0].Objects[1].X = 560
	theirs := sampleMergeBase()
	theirs.Layers[0].Objects[1].X = 600

	baseFile := filepath.Join(dir, "base.scene.yaml")
	oursFile := filepath.Join(dir, "ours.scene.yaml")
	theirsFile := filepath.Join(dir, "theirs.scene.yaml")
	writeSceneFile(t, baseFile, base)
	writeSceneFile(t, oursFile, ours)
	writeSceneFile(t, theirsFile, theirs)

	a, _, stderr := newTestApp(t)
	if code := run([]string{"merge", baseFile, oursFile, theirsFile, "scenes/level_01.scene.yaml"}, a); code != 1 {
		t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "1 merge conflict(s)") {
		t.Errorf("stderr = %q, want conflict summary", stderr)
	}

	raw, err := os.ReadFile(oursFile)
	if err != nil {
		t.Fatal(err)
	}
	cdoc, err := sceneformat.ParseConflict(raw)
	if err != nil {
		t.Fatalf("ParseConflict: %v\n%s", err, raw)
	}
	if cdoc.Path != "scenes/level_01.scene.yaml" || len(cdoc.Conflicts) != 1 {
		t.Fatalf("conflict doc = %+v", cdoc)
	}
	c := cdoc.Conflicts[0]
	if c.Object != "door" || c.Field != "x" || c.Base != 584 || c.Ours != 560 || c.Theirs != 600 {
		t.Errorf("conflict = %+v", c)
	}
	// Conflict YAML must not accidentally parse as a valid scene.
	if _, err := sceneformat.Parse(raw); err == nil {
		t.Error("conflict YAML unexpectedly parsed as a valid SceneDoc")
	}
}

func TestMergeConflictOutPreservesOurs(t *testing.T) {
	dir := t.TempDir()
	base := sampleMergeBase()
	ours := sampleMergeBase()
	ours.Layers[0].Objects[1].X = 560
	theirs := sampleMergeBase()
	theirs.Layers[0].Objects[1].X = 600

	baseFile := filepath.Join(dir, "base.scene.yaml")
	oursFile := filepath.Join(dir, "ours.scene.yaml")
	theirsFile := filepath.Join(dir, "theirs.scene.yaml")
	conflictFile := filepath.Join(dir, "conflict.yaml")
	writeSceneFile(t, baseFile, base)
	writeSceneFile(t, oursFile, ours)
	writeSceneFile(t, theirsFile, theirs)
	oursBefore, _ := os.ReadFile(oursFile)

	a, _, _ := newTestApp(t)
	if code := run([]string{"merge", "-conflict-out", conflictFile, baseFile, oursFile, theirsFile}, a); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	oursAfter, _ := os.ReadFile(oursFile)
	if !bytes.Equal(oursBefore, oursAfter) {
		t.Error("-conflict-out modified ours file")
	}
	raw, err := os.ReadFile(conflictFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.ParseConflict(raw); err != nil {
		t.Fatalf("ParseConflict(%s): %v", conflictFile, err)
	}
}

func TestMergeEmptyBaseAddAdd(t *testing.T) {
	dir := t.TempDir()
	baseFile := filepath.Join(dir, "base.scene.yaml")
	if err := os.WriteFile(baseFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ours := &sceneformat.SceneDoc{
		Version: 2, Name: "New",
		Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "a"}}}},
	}
	theirs := &sceneformat.SceneDoc{
		Version: 2, Name: "New",
		Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "b"}}}},
	}
	oursFile := filepath.Join(dir, "ours.scene.yaml")
	theirsFile := filepath.Join(dir, "theirs.scene.yaml")
	writeSceneFile(t, oursFile, ours)
	writeSceneFile(t, theirsFile, theirs)

	a, _, stderr := newTestApp(t)
	if code := run([]string{"merge", baseFile, oursFile, theirsFile}, a); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	raw, err := os.ReadFile(oursFile)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(doc.Layers[0].Objects) != 2 {
		t.Errorf("got %d objects, want 2", len(doc.Layers[0].Objects))
	}
}

func TestMergeIndependentVersionUpgradesExits0(t *testing.T) {
	t.Run("base_v1_ours_v2_theirs_v4", func(t *testing.T) {
		dir := t.TempDir()
		base := &sceneformat.SceneDoc{
			Version: 1,
			Layers: []sceneformat.LayerDoc{
				{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "a", X: 0, Y: 0},
					},
				},
			},
		}
		ours := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{
				{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "a", X: 5, Y: 0},
						{ID: "crate", Model: "models/crate.glb"},
					},
				},
			},
		}
		theirs := &sceneformat.SceneDoc{
			Version: 4,
			Environment: &sceneformat.EnvironmentDoc{
				Tonemapping: sceneformat.TonemapACES,
			},
			Layers: []sceneformat.LayerDoc{
				{
					Name:      "main",
					ParallaxX: sceneformat.Float32(0.5),
					Objects: []sceneformat.ObjectDoc{
						{ID: "a", X: 0, Y: 7},
					},
				},
			},
		}

		baseFile := filepath.Join(dir, "base.scene.yaml")
		oursFile := filepath.Join(dir, "ours.scene.yaml")
		theirsFile := filepath.Join(dir, "theirs.scene.yaml")
		writeSceneFile(t, baseFile, base)
		writeSceneFile(t, oursFile, ours)
		writeSceneFile(t, theirsFile, theirs)

		a, _, stderr := newTestApp(t)
		if code := run([]string{"merge", baseFile, oursFile, theirsFile, "scenes/level_01.scene.yaml"}, a); code != 0 {
			t.Fatalf("exit %d, want 0 (stderr: %s)", code, stderr)
		}
		raw, err := os.ReadFile(oursFile)
		if err != nil {
			t.Fatal(err)
		}
		merged, err := sceneformat.Parse(raw)
		if err != nil {
			t.Fatalf("Parse merged: %v\n%s", err, raw)
		}
		if merged.Version != 4 {
			t.Errorf("merged version = %d, want 4", merged.Version)
		}
		if got := merged.Layers[0].Objects[0]; got.ID != "a" || got.X != 5 || got.Y != 7 {
			t.Errorf("object a = %+v, want id=a x=5 y=7", got)
		}
		if len(merged.Layers[0].Objects) != 2 || merged.Layers[0].Objects[1].ID != "crate" {
			t.Errorf("merged objects = %+v, want a and crate", merged.Layers[0].Objects)
		}
		if merged.Layers[0].ParallaxX == nil || *merged.Layers[0].ParallaxX != 0.5 {
			t.Errorf("parallaxX = %v, want 0.5", merged.Layers[0].ParallaxX)
		}
		if merged.Environment == nil || merged.Environment.Tonemapping != sceneformat.TonemapACES {
			t.Errorf("environment = %+v, want tonemapping=aces", merged.Environment)
		}
	})

	t.Run("empty_base_v1_and_v4", func(t *testing.T) {
		dir := t.TempDir()
		baseFile := filepath.Join(dir, "base.scene.yaml")
		if err := os.WriteFile(baseFile, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		ours := &sceneformat.SceneDoc{
			Version: 1,
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "a"}}}},
		}
		theirs := &sceneformat.SceneDoc{
			Version: 4,
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "b"}}}},
		}
		oursFile := filepath.Join(dir, "ours.scene.yaml")
		theirsFile := filepath.Join(dir, "theirs.scene.yaml")
		writeSceneFile(t, oursFile, ours)
		writeSceneFile(t, theirsFile, theirs)

		a, _, stderr := newTestApp(t)
		if code := run([]string{"merge", baseFile, oursFile, theirsFile}, a); code != 0 {
			t.Fatalf("exit %d, want 0 (stderr: %s)", code, stderr)
		}
		raw, err := os.ReadFile(oursFile)
		if err != nil {
			t.Fatal(err)
		}
		merged, err := sceneformat.Parse(raw)
		if err != nil {
			t.Fatalf("Parse merged: %v", err)
		}
		if merged.Version != 4 {
			t.Errorf("merged version = %d, want 4", merged.Version)
		}
		if len(merged.Layers[0].Objects) != 2 {
			t.Errorf("got %d objects, want 2", len(merged.Layers[0].Objects))
		}
	})
}

func TestMergeUsageErrors(t *testing.T) {
	cases := [][]string{
		{"merge"},
		{"merge", "a", "b"},
		{"merge", "a", "b", "c", "d", "e"},
		{"merge", "-setup", "-out", "x"},
		{"merge", "-setup", "-conflict-out", "x"},
		{"merge", "-setup", "a", "b"},
		{"merge", "-check", "-out", "x"},
		{"merge", "-check", "-conflict-out", "x"},
		{"merge", "-check", "a", "b"},
		{"merge", "-setup", "-check"},
		{"merge", "-driver", "bogus", "a", "b", "c"},
		{"merge", "-setup", "-driver", "index"},
		{"merge", "-check", "-driver", "yaml"},
	}
	for _, args := range cases {
		a, stdout, stderr := newTestApp(t)
		if code := run(args, a); code != 2 {
			t.Errorf("%q exit %d, want 2 (stderr: %s)", args, code, stderr)
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), "usage: game merge") {
			t.Errorf("%q stdout=%q stderr=%q", args, stdout, stderr)
		}
	}
}

func TestMergeSetupAndNewInGitRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}

	gitCmd := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	t.Run("setup_idempotent", func(t *testing.T) {
		dir := t.TempDir()
		gitCmd(dir, "init")

		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"merge", "-setup", dir}, a); code != 0 {
			t.Fatalf("merge -setup exit %d: %s", code, stderr)
		}
		if !strings.Contains(stdout.String(), "configured git merge.nsgo-scene.driver") {
			t.Errorf("stdout = %q", stdout)
		}
		if got := gitCmd(dir, "config", "--local", "merge.nsgo-scene.driver"); got != sceneMergeDriverCmd {
			t.Errorf("driver = %q, want %q", got, sceneMergeDriverCmd)
		}
		if got := gitCmd(dir, "config", "--local", "diff.nsgo-scene.command"); got != scenemerge.DiffDriverCommand {
			t.Errorf("diff driver = %q, want %q", got, scenemerge.DiffDriverCommand)
		}
		attrs, err := os.ReadFile(filepath.Join(dir, ".gitattributes"))
		if err != nil {
			t.Fatal(err)
		}
		if string(attrs) != defaultGitAttributesContent() {
			t.Errorf(".gitattributes:\n%s\nwant:\n%s", attrs, defaultGitAttributesContent())
		}

		// Second run does not duplicate lines.
		a, _, stderr = newTestApp(t)
		if code := run([]string{"merge", "-setup", dir}, a); code != 0 {
			t.Fatalf("second merge -setup exit %d: %s", code, stderr)
		}
		attrs2, _ := os.ReadFile(filepath.Join(dir, ".gitattributes"))
		if !bytes.Equal(attrs, attrs2) {
			t.Errorf("second -setup changed .gitattributes:\n%s", attrs2)
		}

		// Verify Git itself resolves LF for YAML, nsgo-scene merge for scenes, and binary (-text) for media.
		if got := gitCmd(dir, "check-attr", "text", "eol", "merge", "--", "game.yaml"); !strings.Contains(got, "text: auto") || !strings.Contains(got, "eol: lf") {
			t.Errorf("git check-attr game.yaml:\n%s", got)
		}
		if got := gitCmd(dir, "check-attr", "text", "eol", "merge", "--", "scenes/level.scene.yaml"); !strings.Contains(got, "text: auto") || !strings.Contains(got, "eol: lf") || !strings.Contains(got, "merge: nsgo-scene") {
			t.Errorf("git check-attr scenes/level.scene.yaml:\n%s", got)
		}
		if got := gitCmd(dir, "check-attr", "diff", "--", "scenes/level.scene.yaml", "art/hero.prefab.yaml", "data/units.table.yaml"); strings.Count(got, "diff: nsgo-scene") != 3 {
			t.Errorf("git check-attr diff for scene, prefab and table files:\n%s", got)
		}
		if got := gitCmd(dir, "check-attr", "text", "diff", "merge", "--", "art/hero.png"); !strings.Contains(got, "text: unset") || !strings.Contains(got, "diff: unset") || !strings.Contains(got, "merge: unset") {
			t.Errorf("git check-attr art/hero.png:\n%s", got)
		}
	})

	t.Run("setup_upgrades_legacy_gitattributes", func(t *testing.T) {
		dir := t.TempDir()
		gitCmd(dir, "init")
		legacy := "# Merge NSGo scene files object by object instead of line by line.\n# Enable the driver once per clone with: go tool game merge -setup\n*.scene.yaml merge=nsgo-scene\n*.scene.yml merge=nsgo-scene\n"
		attrPath := filepath.Join(dir, ".gitattributes")
		if err := os.WriteFile(attrPath, []byte(legacy), 0o644); err != nil {
			t.Fatal(err)
		}

		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"merge", "-setup", dir}, a); code != 0 {
			t.Fatalf("merge -setup exit %d: %s", code, stderr)
		}
		if !strings.Contains(stdout.String(), "updated ") {
			t.Errorf("stdout = %q, want updated message", stdout)
		}
		attrs, err := os.ReadFile(attrPath)
		if err != nil {
			t.Fatal(err)
		}
		s := string(attrs)
		if strings.Count(s, "*.scene.yaml merge=nsgo-scene") != 1 || strings.Count(s, "*.scene.yml merge=nsgo-scene") != 1 {
			t.Errorf("scene merge rules duplicated:\n%s", s)
		}
		lfIdx := strings.Index(s, "* text=auto eol=lf")
		pngIdx := strings.Index(s, "*.png binary")
		if lfIdx < 0 || pngIdx < 0 || lfIdx > pngIdx {
			t.Errorf("expected * text=auto eol=lf before *.png binary:\n%s", s)
		}
		for _, pat := range binaryMediaPatterns {
			if !strings.Contains(s, pat+" binary\n") {
				t.Errorf(".gitattributes missing %s binary", pat)
			}
		}

		// Idempotent on second run.
		a, stdout, stderr = newTestApp(t)
		if code := run([]string{"merge", "-setup", dir}, a); code != 0 {
			t.Fatalf("second merge -setup exit %d: %s", code, stderr)
		}
		if strings.Contains(stdout.String(), "updated ") {
			t.Errorf("second -setup unexpectedly updated .gitattributes: %q", stdout)
		}
		attrs2, _ := os.ReadFile(attrPath)
		if !bytes.Equal(attrs, attrs2) {
			t.Errorf("second -setup changed .gitattributes:\n%s", attrs2)
		}
	})

	t.Run("setup_preserves_custom_precedence", func(t *testing.T) {
		dir := t.TempDir()
		gitCmd(dir, "init")
		custom := "*.png binary\n*.bat text eol=crlf\n"
		attrPath := filepath.Join(dir, ".gitattributes")
		if err := os.WriteFile(attrPath, []byte(custom), 0o644); err != nil {
			t.Fatal(err)
		}

		a, _, stderr := newTestApp(t)
		if code := run([]string{"merge", "-setup", dir}, a); code != 0 {
			t.Fatalf("merge -setup exit %d: %s", code, stderr)
		}
		attrs, err := os.ReadFile(attrPath)
		if err != nil {
			t.Fatal(err)
		}
		s := string(attrs)
		if strings.Count(s, "*.png binary") != 1 {
			t.Errorf("*.png binary duplicated:\n%s", s)
		}
		// Custom *.bat eol=crlf and *.png binary must still override * text=auto eol=lf.
		if got := gitCmd(dir, "check-attr", "eol", "--", "run.bat"); !strings.Contains(got, "eol: crlf") {
			t.Errorf("git check-attr run.bat:\n%s", got)
		}
		if got := gitCmd(dir, "check-attr", "text", "--", "hero.png"); !strings.Contains(got, "text: unset") {
			t.Errorf("git check-attr hero.png:\n%s", got)
		}
		if got := gitCmd(dir, "check-attr", "eol", "--", "game.yaml"); !strings.Contains(got, "eol: lf") {
			t.Errorf("git check-attr game.yaml:\n%s", got)
		}
	})

	t.Run("new_in_git_repo_configures_driver", func(t *testing.T) {
		stubGo(t, nil)
		dir := filepath.Join(t.TempDir(), "mygame")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		gitCmd(dir, "init")

		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"new", dir}, a); code != 0 {
			t.Fatalf("game new exit %d: %s", code, stderr)
		}
		if strings.Contains(stdout.String(), "After git init") {
			t.Errorf("unexpected git init hint when already in repo:\n%s", stdout)
		}
		if got := gitCmd(dir, "config", "--local", "merge.nsgo-scene.driver"); got != sceneMergeDriverCmd {
			t.Errorf("game new did not configure merge driver: got %q, want %q", got, sceneMergeDriverCmd)
		}
		attrs, err := os.ReadFile(filepath.Join(dir, ".gitattributes"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(attrs), "*.scene.yaml merge=nsgo-scene") {
			t.Errorf(".gitattributes missing merge rule:\n%s", attrs)
		}
	})

	t.Run("new_in_parent_git_repo_configures_driver", func(t *testing.T) {
		stubGo(t, nil)
		repo := t.TempDir()
		gitCmd(repo, "init")
		dir := filepath.Join(repo, "games", "mygame")

		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"new", dir}, a); code != 0 {
			t.Fatalf("game new in parent repo exit %d: %s", code, stderr)
		}
		if strings.Contains(stdout.String(), "After git init") {
			t.Errorf("unexpected git init hint inside parent repo:\n%s", stdout)
		}
		if got := gitCmd(repo, "config", "--local", "merge.nsgo-scene.driver"); got != sceneMergeDriverCmd {
			t.Errorf("parent repo merge driver = %q, want %q", got, sceneMergeDriverCmd)
		}
		if got := gitCmd(repo, "config", "--local", "merge.nsgo-scene.name"); got != sceneMergeDriverTitle {
			t.Errorf("parent repo merge driver name = %q, want %q", got, sceneMergeDriverTitle)
		}

		// -check passes immediately in the nested project.
		a, stdout, stderr = newTestApp(t)
		if code := run([]string{"merge", "-check", dir}, a); code != 0 {
			t.Fatalf("merge -check exit %d: %s", code, stderr)
		}
		if !strings.Contains(stdout.String(), "merge.nsgo-scene.driver is configured") {
			t.Errorf("stdout = %q", stdout)
		}
	})

	t.Run("check_fails_without_driver_and_passes_after_setup", func(t *testing.T) {
		dir := t.TempDir()
		gitCmd(dir, "init")
		if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte(defaultGitAttributesContent()), 0o644); err != nil {
			t.Fatal(err)
		}

		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"merge", "-check", dir}, a); code != 1 {
			t.Fatalf("merge -check without config exit %d, want 1 (stdout=%q stderr=%q)", code, stdout, stderr)
		}
		if !strings.Contains(stderr.String(), "merge.nsgo-scene.driver") || !strings.Contains(stderr.String(), "merge.nsgo-index.driver") || !strings.Contains(stderr.String(), "merge.nsgo-yaml.driver") || !strings.Contains(stderr.String(), "go tool game merge -setup") {
			t.Errorf("stderr = %q, want missing-driver message with setup command", stderr)
		}

		a, _, stderr = newTestApp(t)
		if code := run([]string{"merge", "-setup", dir}, a); code != 0 {
			t.Fatalf("merge -setup exit %d: %s", code, stderr)
		}

		a, stdout, stderr = newTestApp(t)
		if code := run([]string{"merge", "-check", dir}, a); code != 0 {
			t.Fatalf("merge -check after setup exit %d: %s", code, stderr)
		}
		if !strings.Contains(stdout.String(), sceneMergeDriverCmd) {
			t.Errorf("stdout = %q, want driver command", stdout)
		}
	})

	t.Run("check_passes_when_no_gitattributes_and_fails_outside_git", func(t *testing.T) {
		repo := t.TempDir()
		gitCmd(repo, "init")
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"merge", "-check", repo}, a); code != 0 {
			t.Fatalf("merge -check without .gitattributes exit %d: %s", code, stderr)
		}
		if !strings.Contains(stdout.String(), "no .gitattributes rule") {
			t.Errorf("stdout = %q", stdout)
		}

		nonGit := t.TempDir()
		a, _, stderr = newTestApp(t)
		if code := run([]string{"merge", "-check", nonGit}, a); code != 1 {
			t.Fatalf("merge -check outside git exit %d, want 1 (stderr=%q)", code, stderr)
		}
		if !strings.Contains(stderr.String(), "not inside a Git repository") {
			t.Errorf("stderr = %q", stderr)
		}
	})
}

// TestDiffDriverEndToEndWithGit builds the game binary, configures it as a real
// Git diff driver, and checks that git diff and git log -p --ext-diff print the
// object-level summary above the plain text diff.
func TestDiffDriverEndToEndWithGit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds cmd/game binary and runs git diff")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}

	bin := filepath.Join(t.TempDir(), "game")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	buildCmd := exec.Command("go", "build", "-o", bin, "../../cmd/game")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build cmd/game: %v\n%s", err, out)
	}

	repo := t.TempDir()
	gitRun := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	mustGit := func(args ...string) string {
		t.Helper()
		out, err := gitRun(args...)
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return out
	}

	mustGit("init", "-b", "main")
	diffCmd := "sh -c '" + shellWord(filepath.ToSlash(bin), "linux") + ` diff -old "$1" -new "$4" -path "$0" -patch'`
	mustGit("config", "diff.nsgo-scene.command", diffCmd)
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte(defaultGitAttributesContent()), 0o644); err != nil {
		t.Fatal(err)
	}
	sceneRel := "scenes/level_01.scene.yaml"
	sceneAbs := filepath.Join(repo, filepath.FromSlash(sceneRel))
	writeSceneFile(t, sceneAbs, sampleMergeBase())
	mustGit("add", ".gitattributes", sceneRel)
	mustGit("commit", "-m", "base scene")

	moved := sampleMergeBase()
	moved.Layers[0].Objects[0].X = 420
	writeSceneFile(t, sceneAbs, moved)
	diffOut := mustGit("diff", "--", sceneRel)
	assertSummaryAbovePatch(t, diffOut, sceneRel)

	mustGit("add", sceneRel)
	mustGit("commit", "-m", "move knight")
	logOut := mustGit("log", "-p", "--ext-diff", "-1", "--", sceneRel)
	assertSummaryAbovePatch(t, logOut, sceneRel)
}

// assertSummaryAbovePatch checks that out holds the object-level summary of a moved
// scene object before the plain unified diff for sceneRel.
func assertSummaryAbovePatch(t *testing.T, out, sceneRel string) {
	t.Helper()
	summary := "object knight"
	if !strings.Contains(out, summary) || !strings.Contains(out, "x: 400 → 420") {
		t.Fatalf("diff driver output lacks the object summary:\n%s", out)
	}
	for _, want := range []string{"--- a/" + sceneRel, "+++ b/" + sceneRel, "@@"} {
		if !strings.Contains(out, want) {
			t.Fatalf("diff driver output lacks plain text diff line %q:\n%s", want, out)
		}
	}
	if strings.Index(out, summary) > strings.Index(out, "@@") {
		t.Fatalf("object summary appears below the text diff:\n%s", out)
	}
	if strings.Contains(out, "/tmp/") || strings.Contains(out, "git-blob") {
		t.Fatalf("diff driver output names Git's temporary files:\n%s", out)
	}
}

// TestMergeEndToEndWithGit builds the game binary, configures it as a real Git
// merge driver in a temporary repository, and runs real `git merge` commands
// for both a clean two-branch object merge and a conflicting single-field merge.
func TestMergeEndToEndWithGit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds cmd/game binary and runs git merge")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}

	bin := filepath.Join(t.TempDir(), "game")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	buildCmd := exec.Command("go", "build", "-o", bin, "../../cmd/game")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build cmd/game: %v\n%s", err, out)
	}

	repo := t.TempDir()
	gitRun := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	mustGit := func(args ...string) string {
		t.Helper()
		out, err := gitRun(args...)
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return out
	}

	mustGit("init", "-b", "main")
	mustGit("config", "merge.nsgo-scene.name", sceneMergeDriverTitle)
	driverCmd := shellWord(filepath.ToSlash(bin), "linux") + " merge %O %A %B %P"
	mustGit("config", "merge.nsgo-scene.driver", driverCmd)

	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte(defaultGitAttributesContent()), 0o644); err != nil {
		t.Fatal(err)
	}
	sceneRel := filepath.Join("scenes", "level_01.scene.yaml")
	sceneAbs := filepath.Join(repo, sceneRel)
	writeSceneFile(t, sceneAbs, sampleMergeBase())
	mustGit("add", ".gitattributes", sceneRel)
	mustGit("commit", "-m", "base scene")

	// Scenario 1: Two branches move different objects -> clean merge with both moves kept.
	mustGit("checkout", "-b", "branch-a")
	docA := sampleMergeBase()
	docA.Layers[0].Objects[0].X = 420
	writeSceneFile(t, sceneAbs, docA)
	mustGit("commit", "-am", "move knight")

	mustGit("checkout", "main")
	mustGit("checkout", "-b", "branch-b")
	docB := sampleMergeBase()
	docB.Layers[0].Objects[1].X = 600
	writeSceneFile(t, sceneAbs, docB)
	mustGit("commit", "-am", "move door")

	mustGit("checkout", "branch-a")
	mustGit("merge", "--no-edit", "branch-b")

	rawMerged, err := os.ReadFile(sceneAbs)
	if err != nil {
		t.Fatal(err)
	}
	mergedDoc, err := sceneformat.Parse(rawMerged)
	if err != nil {
		t.Fatalf("Parse git-merged scene: %v\n%s", err, rawMerged)
	}
	if mergedDoc.Layers[0].Objects[0].X != 420 || mergedDoc.Layers[0].Objects[1].X != 600 {
		t.Errorf("merged positions = (%v, %v), want (420, 600)", mergedDoc.Layers[0].Objects[0].X, mergedDoc.Layers[0].Objects[1].X)
	}

	// Scenario 2: Both branches change door.x differently -> git marks unmerged and leaves ConflictDoc YAML.
	mustGit("checkout", "main")
	mustGit("checkout", "-b", "conflict-a")
	docCA := sampleMergeBase()
	docCA.Layers[0].Objects[1].X = 560
	writeSceneFile(t, sceneAbs, docCA)
	mustGit("commit", "-am", "door to 560")

	mustGit("checkout", "main")
	mustGit("checkout", "-b", "conflict-b")
	docCB := sampleMergeBase()
	docCB.Layers[0].Objects[1].X = 600
	writeSceneFile(t, sceneAbs, docCB)
	mustGit("commit", "-am", "door to 600")

	mustGit("checkout", "conflict-a")
	if out, err := gitRun("merge", "--no-edit", "conflict-b"); err == nil {
		t.Fatalf("expected git merge conflict, succeeded:\n%s", out)
	}
	status := mustGit("status", "--porcelain")
	if !strings.Contains(status, "UU scenes/level_01.scene.yaml") {
		t.Errorf("git status = %q, want UU scenes/level_01.scene.yaml", status)
	}
	conflictRaw, err := os.ReadFile(sceneAbs)
	if err != nil {
		t.Fatal(err)
	}
	cdoc, err := sceneformat.ParseConflict(conflictRaw)
	if err != nil {
		t.Fatalf("ParseConflict after git merge: %v\n%s", err, conflictRaw)
	}
	if cdoc.Path != "scenes/level_01.scene.yaml" || len(cdoc.Conflicts) != 1 {
		t.Fatalf("conflict doc = %+v", cdoc)
	}
	c := cdoc.Conflicts[0]
	if c.Object != "door" || c.Field != "x" || c.Base != 584 || c.Ours != 560 || c.Theirs != 600 {
		t.Errorf("conflict = %+v, want door.x (584, 560, 600)", c)
	}
}

func TestMergeIndexAndKeyedYAMLEndToEndWithGit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds cmd/game binary and runs git merge")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}

	bin := filepath.Join(t.TempDir(), "game")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	buildCmd := exec.Command("go", "build", "-o", bin, "../../cmd/game")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build cmd/game: %v\n%s", err, out)
	}

	repo := t.TempDir()
	gitRun := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	mustGit := func(args ...string) string {
		t.Helper()
		out, err := gitRun(args...)
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return out
	}
	writeText := func(rel, body string) {
		t.Helper()
		abs := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustGit("init", "-b", "main")
	binWord := shellWord(filepath.ToSlash(bin), "linux")
	mustGit("config", "merge."+scenemerge.DriverName+".name", scenemerge.DriverTitle)
	mustGit("config", "merge."+scenemerge.DriverName+".driver", binWord+" merge %O %A %B %P")
	mustGit("config", "merge."+scenemerge.IndexDriverName+".name", scenemerge.IndexDriverTitle)
	mustGit("config", "merge."+scenemerge.IndexDriverName+".driver", binWord+" merge -driver index %O %A %B %P")
	mustGit("config", "merge."+scenemerge.YAMLDriverName+".name", scenemerge.YAMLDriverTitle)
	mustGit("config", "merge."+scenemerge.YAMLDriverName+".driver", binWord+" merge -driver yaml %O %A %B %P")

	writeText(".gitattributes", defaultGitAttributesContent())
	writeText("game.yaml", "version: 1\nname: MergeDemo\nid: dev.nsgo.mergedemo\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")
	writeText("scenes/a.scene.yaml", "version: 2\nuid: abcdefghjkmnp\nlayers:\n  - name: main\n    objects: []\n")
	writeText("scenes/z.scene.yaml", "version: 2\nuid: bcdefghjkmnpq\nlayers:\n  - name: main\n    objects: []\n")
	writeText("data/weapons.yaml", "version: 1\nrows:\n  - id: sword\n    damage: 12\n    cooldown: 400ms\n  - id: bow\n    damage: 8\n    cooldown: 1s\n")
	writeText("locales/en.yaml", "# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json\nversion: 1\nlocale: en\nstrings:\n  hud.score: 'Score: {score}'\n  menu.play: Play\n")
	writeText("prefabs/slime.prefab.yaml", "version: 1\nuid: efghjkmnpqrst\nname: slime\ncomponents:\n  patrol:\n    speed: 32\n    turn_pause: 0.4\n")

	// Generate initial game.index.yaml via game index.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"index", "-in", repo}, a); code != 0 {
		t.Fatalf("initial game index exit %d: %s", code, stderr)
	}
	mustGit("add", ".")
	mustGit("commit", "-m", "base")

	// Branch A adds neighbouring scene b.scene.yaml, row axe, string menu.options, and prefab component jump.
	mustGit("checkout", "-b", "branch-a")
	writeText("scenes/b.scene.yaml", "version: 2\nuid: cdefghjkmnpqr\nlayers:\n  - name: main\n    objects: []\n")
	writeText("data/weapons.yaml", "version: 1\nrows:\n  - id: sword\n    damage: 12\n    cooldown: 400ms\n  - id: axe\n    damage: 18\n    cooldown: 700ms\n  - id: bow\n    damage: 8\n    cooldown: 1s\n")
	writeText("locales/en.yaml", "# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json\nversion: 1\nlocale: en\nstrings:\n  hud.score: 'Score: {score}'\n  menu.options: Options\n  menu.play: Play\n")
	writeText("prefabs/slime.prefab.yaml", "version: 1\nuid: efghjkmnpqrst\nname: slime\ncomponents:\n  jump:\n    height: 48\n  patrol:\n    speed: 32\n    turn_pause: 0.4\n")
	a, _, stderr = newTestApp(t)
	if code := run([]string{"index", "-in", repo}, a); code != 0 {
		t.Fatalf("branch-a game index exit %d: %s", code, stderr)
	}
	mustGit("add", ".")
	mustGit("commit", "-m", "branch-a additions")

	// Branch B adds neighbouring scene c.scene.yaml, row staff, string menu.quit, and prefab component sound.
	mustGit("checkout", "main")
	mustGit("checkout", "-b", "branch-b")
	writeText("scenes/c.scene.yaml", "version: 2\nuid: defghjkmnpqrs\nlayers:\n  - name: main\n    objects: []\n")
	writeText("data/weapons.yaml", "version: 1\nrows:\n  - id: sword\n    damage: 12\n    cooldown: 400ms\n  - id: staff\n    damage: 10\n    cooldown: 500ms\n  - id: bow\n    damage: 8\n    cooldown: 1s\n")
	writeText("locales/en.yaml", "# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json\nversion: 1\nlocale: en\nstrings:\n  hud.score: 'Score: {score}'\n  menu.play: Play\n  menu.quit: Quit\n")
	writeText("prefabs/slime.prefab.yaml", "version: 1\nuid: efghjkmnpqrst\nname: slime\ncomponents:\n  patrol:\n    speed: 32\n    turn_pause: 0.4\n  sound:\n    hop: audio/hop.ogg\n")
	a, _, stderr = newTestApp(t)
	if code := run([]string{"index", "-in", repo}, a); code != 0 {
		t.Fatalf("branch-b game index exit %d: %s", code, stderr)
	}
	mustGit("add", ".")
	mustGit("commit", "-m", "branch-b additions")

	// Real git merge of branch-b into branch-a must succeed cleanly across index, data table, string table, and prefab!
	mustGit("checkout", "branch-a")
	mustGit("merge", "--no-edit", "branch-b")

	// Verify game.index.yaml merged cleanly and game index is now a no-op.
	idxBytes, err := os.ReadFile(filepath.Join(repo, refs.IndexFileName))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := refs.ParseIndex(idxBytes)
	if err != nil {
		t.Fatalf("ParseIndex after git merge: %v\n%s", err, idxBytes)
	}
	for _, wantPath := range []string{"scenes/a.scene.yaml", "scenes/b.scene.yaml", "scenes/c.scene.yaml", "scenes/z.scene.yaml"} {
		if _, ok := ix.Lookup(wantPath); !ok {
			t.Errorf("merged index missing %s:\n%s", wantPath, idxBytes)
		}
	}
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"index", "-in", repo}, a); code != 0 {
		t.Fatalf("post-merge game index exit %d: %s", code, stderr)
	}
	if stdout.String() != "the index is up to date\n" {
		t.Errorf("post-merge game index stdout = %q, want up to date", stdout)
	}

	// Verify data/weapons.yaml merged all 4 rows cleanly.
	weaponsBytes, err := os.ReadFile(filepath.Join(repo, "data", "weapons.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wdoc, err := datatable.ParseDocument("data/weapons.yaml", weaponsBytes)
	if err != nil {
		t.Fatalf("ParseDocument weapons: %v\n%s", err, weaponsBytes)
	}
	if wdoc.RowCount() != 4 {
		t.Errorf("merged weapons RowCount = %d, want 4\n%s", wdoc.RowCount(), weaponsBytes)
	}

	// Verify locales/en.yaml merged both keys cleanly.
	locBytes, err := os.ReadFile(filepath.Join(repo, "locales", "en.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := l10n.ParseYAML(locBytes)
	if err != nil {
		t.Fatalf("l10n.ParseYAML: %v\n%s", err, locBytes)
	}
	if st.Strings["menu.options"] != "Options" || st.Strings["menu.quit"] != "Quit" {
		t.Errorf("merged strings = %#v", st.Strings)
	}

	// Verify prefabs/slime.prefab.yaml merged both components cleanly.
	prefabBytes, err := os.ReadFile(filepath.Join(repo, "prefabs", "slime.prefab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prefabBytes), "height: 48") || !strings.Contains(string(prefabBytes), "hop: audio/hop.ogg") {
		t.Errorf("merged prefab missing components:\n%s", prefabBytes)
	}

	// Same-field edit in data/weapons.yaml produces a ConflictDoc report and marks the path unmerged.
	mustGit("checkout", "main")
	mustGit("checkout", "-b", "dt-conflict-a")
	writeText("data/weapons.yaml", "version: 1\nrows:\n  - id: sword\n    damage: 15\n    cooldown: 400ms\n  - id: bow\n    damage: 8\n    cooldown: 1s\n")
	mustGit("commit", "-am", "sword damage 15")

	mustGit("checkout", "main")
	mustGit("checkout", "-b", "dt-conflict-b")
	writeText("data/weapons.yaml", "version: 1\nrows:\n  - id: sword\n    damage: 20\n    cooldown: 400ms\n  - id: bow\n    damage: 8\n    cooldown: 1s\n")
	mustGit("commit", "-am", "sword damage 20")

	mustGit("checkout", "dt-conflict-a")
	if out, err := gitRun("merge", "--no-edit", "dt-conflict-b"); err == nil {
		t.Fatalf("expected git merge conflict on data/weapons.yaml, succeeded:\n%s", out)
	}
	conflictRaw, err := os.ReadFile(filepath.Join(repo, "data", "weapons.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cdoc, err := sceneformat.ParseConflict(conflictRaw)
	if err != nil {
		t.Fatalf("ParseConflict on data/weapons.yaml: %v\n%s", err, conflictRaw)
	}
	if cdoc.Path != "data/weapons.yaml" || len(cdoc.Conflicts) != 1 {
		t.Fatalf("conflict doc = %+v", cdoc)
	}
	if c := cdoc.Conflicts[0]; c.Scope != "item" || c.Target != "rows[sword]" || c.Field != "damage" || c.Base != 12 || c.Ours != 15 || c.Theirs != 20 {
		t.Errorf("conflict = %+v", c)
	}
}
