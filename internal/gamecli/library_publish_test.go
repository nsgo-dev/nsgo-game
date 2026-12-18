package gamecli

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

var updatePublishGolden = flag.Bool("update-publish-golden", false, "rewrite golden files under testdata/library_publish/")

func checkPublishGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", "library_publish", name)
	if *updatePublishGolden {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update-publish-golden to generate)", p, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s mismatch:\ngot:\n%s\nwant:\n%s", p, got, want)
	}
}

const publishBaseIndex = `# yaml-language-server: $schema=https://nsgo.games/schemas/library.v1.json
version: 1
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: Stone tiles.
    tags: [2d, tiles]
    license: CC0-1.0
    source: packs/dungeon-tiles
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
`

const publishPluginManifest = `manifestVersion: 1
name: healthkit
module: example.com/healthkit
description: Health component, ward panel and admit tool.
license: MIT
authors: [Jane Doe]
repository: https://github.com/example/healthkit
engine: ">=0.4.0 <0.5.0"
api: 1
entries:
  runtime: example.com/healthkit/healthkit
  editor: example.com/healthkit/wardeditor
`

func TestLibraryPublishPackGolden(t *testing.T) {
	libDir := t.TempDir()
	packDir := filepath.Join(libDir, "packs", "arcane-props")
	writeFiles(t, libDir, map[string]string{
		library.IndexFileName: publishBaseIndex,
	})
	writeFiles(t, packDir, map[string]string{
		"pack.yaml": "version: 1\nname: arcane-props\nkind: asset\npackVersion: 1.0.0\ndescription: Arcane runes and braziers.\nlicense: CC0-1.0\nfiles:\n  - runes.txt\n",
		"runes.txt": "runes v1\n",
	})

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"library", "publish", packDir, "-index", libDir, "-tags", "2d, props"}, a); code != 0 {
		t.Fatalf("publish pack exit %d (stderr: %s)", code, stderr)
	}
	gotIndex, err := os.ReadFile(filepath.Join(libDir, library.IndexFileName))
	if err != nil {
		t.Fatal(err)
	}
	checkPublishGolden(t, "pack-index.golden.yaml", gotIndex)
	checkPublishGolden(t, "pack-diff.golden.txt", stdout.Bytes())

	// Running publish again without changes is a no-op.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"library", "-index", libDir, "publish", packDir}, a); code != 0 {
		t.Fatalf("re-publish exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "no changes to ") {
		t.Fatalf("expected no changes message, got %q", stdout.String())
	}
}

func TestLibraryPublishPackDefaultLocalIndexAndSignatureNote(t *testing.T) {
	root := t.TempDir()
	libDir := filepath.Join(root, "library")
	packDir := filepath.Join(libDir, "packs", "arcane-props")
	writeFiles(t, packDir, map[string]string{
		"pack.yaml": "version: 1\nname: arcane-props\nkind: asset\npackVersion: 1.0.0\ndescription: Arcane runes.\nlicense: CC0-1.0\nfiles:\n  - runes.txt\n",
		"runes.txt": "runes v1\n",
	})

	// Build a signed v2 index at library/index.yaml.
	rootKey, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relKey, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	cert, err := library.Certify(rootKey, "example", relKey.Public().(ed25519.PublicKey), now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	res, err := library.PublishPack(&library.Index{
		Version: library.IndexVersion,
		Publishers: []library.Publisher{{
			ID:   "example",
			Root: library.EncodePublicKey(rootKey.Public().(ed25519.PublicKey)),
		}},
	}, os.DirFS(packDir), ".", library.PublishPackOptions{Source: "packs/arcane-props"})
	if err != nil {
		t.Fatal(err)
	}
	if err := library.SignEntry(&res.Index.Packs[0], relKey, cert, now); err != nil {
		t.Fatal(err)
	}
	encoded, err := library.EncodeIndex(res.Index)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, libDir, map[string]string{library.IndexFileName: string(encoded)})

	// Update pack content and run without -index from root: discovers library/index.yaml automatically and clears stale signature with a note.
	writeFiles(t, packDir, map[string]string{
		"pack.yaml": "version: 1\nname: arcane-props\nkind: asset\npackVersion: 1.1.0\ndescription: Arcane runes.\nlicense: CC0-1.0\nfiles:\n  - runes.txt\n",
		"runes.txt": "runes v2\n",
	})
	t.Chdir(root)
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"library", "publish", filepath.Join("library", "packs", "arcane-props")}, a); code != 0 {
		t.Fatalf("publish exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "cleared existing signature on arcane-props") {
		t.Fatalf("expected signature cleared note on stderr, got %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "--- a/library/index.yaml\n+++ b/library/index.yaml\n") {
		t.Fatalf("expected relative diff header, got:\n%s", stdout.String())
	}
}

func TestLibraryPublishPluginGoldenAndAddIntegration(t *testing.T) {
	libDir := t.TempDir()
	pluginDir := t.TempDir()
	writeFiles(t, libDir, map[string]string{library.IndexFileName: publishBaseIndex})
	writeFiles(t, pluginDir, map[string]string{
		"plugin.yaml":            publishPluginManifest,
		"go.mod":                 "module example.com/healthkit\n\ngo 1.27.4\n",
		"healthkit/healthkit.go": "package healthkit\n",
		"wardeditor/plugin.go":   "package wardeditor\n",
	})

	a, stdout, stderr := newTestApp(t)
	args := []string{
		"library", "publish", pluginDir,
		"-index", libDir,
		"-version", "1.2.0",
		"-tags", "gameplay,editor",
		"-icon", "https://example.com/healthkit/icon.png",
		"-screenshots", "https://example.com/healthkit/ward.png",
	}
	if code := run(args, a); code != 0 {
		t.Fatalf("publish plugin exit %d (stderr: %s)", code, stderr)
	}
	gotIndex, err := os.ReadFile(filepath.Join(libDir, library.IndexFileName))
	if err != nil {
		t.Fatal(err)
	}
	checkPublishGolden(t, "plugin-index.golden.yaml", gotIndex)
	checkPublishGolden(t, "plugin-diff.golden.txt", stdout.Bytes())

	// Verify the published entry resolves and passes manifestSHA256 in `game plugin add healthkit`.
	projDir := writePluginTestProject(t, "version: 2\nname: Clinic\nid: dev.example.clinic\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\n")
	writeFiles(t, projDir, map[string]string{"go.mod": "module example.com/clinic\n\ngo 1.27.4\n"})
	mods := []goModule{{Path: "example.com/clinic", Main: true, Dir: projDir}, {Path: gameModule, Version: "v0.4.0"}}
	a, _, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, func(spec string) error {
		if spec != "example.com/healthkit@v1.2.0" {
			t.Errorf("go get spec = %q, want example.com/healthkit@v1.2.0", spec)
		}
		mods = append(mods, goModule{Path: "example.com/healthkit", Version: "v1.2.0", Dir: pluginDir})
		return nil
	})
	if code := run([]string{"plugin", "-project", projDir, "-index", libDir, "add", "healthkit"}, a); code != 0 {
		t.Fatalf("plugin add healthkit exit %d (stderr: %s)", code, stderr)
	}
	if f, err := project.ReadFS(os.DirFS(projDir)); err != nil || f.FindPlugin("healthkit") == nil {
		t.Fatalf("game.yaml after plugin add: %v, %+v", err, f)
	}
}

func TestLibraryPublishPluginDetectsGitTagVersion(t *testing.T) {
	libDir := t.TempDir()
	pluginDir := t.TempDir()
	writeFiles(t, libDir, map[string]string{library.IndexFileName: publishBaseIndex})
	writeFiles(t, pluginDir, map[string]string{
		"plugin.yaml":            publishPluginManifest,
		"go.mod":                 "module example.com/healthkit\n\ngo 1.27.4\n",
		"healthkit/healthkit.go": "package healthkit\n",
		"wardeditor/plugin.go":   "package wardeditor\n",
	})

	a, stdout, stderr := newTestApp(t)
	a.runTool = func(dir, bin string, args []string, out, _ io.Writer) error {
		if bin == "git" && slices.Equal(args, []string{"tag", "--points-at", "HEAD"}) {
			_, _ = io.WriteString(out, "release-notes\nv1.1.0\nv1.2.0\n")
			return nil
		}
		return errors.New("unexpected tool call")
	}
	if code := run([]string{"library", "-index", libDir, "publish", pluginDir}, a); code != 0 {
		t.Fatalf("publish with git tag exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "+    version: 1.2.0\n") {
		t.Fatalf("expected version 1.2.0 from git tag, got:\n%s", stdout.String())
	}
}

func TestLibraryPublishPR(t *testing.T) {
	t.Run("pack inside repo creates branch and opens PR", func(t *testing.T) {
		repo := t.TempDir()
		libDir := filepath.Join(repo, "library")
		packDir := filepath.Join(libDir, "packs", "arcane-props")
		writeFiles(t, libDir, map[string]string{library.IndexFileName: publishBaseIndex})
		writeFiles(t, packDir, map[string]string{
			"pack.yaml": "version: 1\nname: arcane-props\nkind: asset\npackVersion: 1.0.0\ndescription: Arcane runes.\nlicense: CC0-1.0\nfiles:\n  - runes.txt\n",
			"runes.txt": "runes v1\n",
		})

		type call struct {
			dir  string
			bin  string
			args []string
		}
		var calls []call
		a, stdout, stderr := newTestApp(t)
		a.runTool = func(dir, bin string, args []string, out, _ io.Writer) error {
			calls = append(calls, call{dir: dir, bin: bin, args: slices.Clone(args)})
			if bin == "git" {
				switch args[0] {
				case "rev-parse":
					if args[1] == "--show-toplevel" {
						_, _ = io.WriteString(out, repo+"\n")
					} else {
						_, _ = io.WriteString(out, "main\n")
					}
				case "diff":
					// No staged changes.
				}
				return nil
			}
			if bin == "gh" {
				_, _ = io.WriteString(out, "https://github.com/nsgo-dev/nsgo-game/pull/9999\n")
				return nil
			}
			return errors.New("unexpected binary")
		}

		if code := run([]string{"library", "-index", libDir, "publish", packDir, "-pr"}, a); code != 0 {
			t.Fatalf("publish -pr exit %d (stderr: %s)", code, stderr)
		}
		if !strings.Contains(stdout.String(), "https://github.com/nsgo-dev/nsgo-game/pull/9999") {
			t.Fatalf("stdout missing PR URL:\n%s", stdout.String())
		}

		wantSteps := [][]string{
			{"git", "rev-parse", "--show-toplevel"},
			{"git", "diff", "--cached", "--name-only"},
			{"git", "rev-parse", "--abbrev-ref", "HEAD"},
			{"git", "checkout", "-b", "library/publish-pack-arcane-props-1.0.0"},
			{"git", "add", "--", "library/index.yaml", "library/packs/arcane-props"},
			{"git", "commit", "-m", "feat(library): add pack arcane-props 1.0.0"},
			{"git", "push", "-u", "origin", "library/publish-pack-arcane-props-1.0.0"},
		}
		if len(calls) != len(wantSteps)+1 {
			t.Fatalf("got %d tool calls (%+v), want %d", len(calls), calls, len(wantSteps)+1)
		}
		for i, want := range wantSteps {
			got := append([]string{calls[i].bin}, calls[i].args...)
			if !slices.Equal(got, want) {
				t.Errorf("call[%d] = %v, want %v", i, got, want)
			}
		}
		ghCall := calls[len(calls)-1]
		if ghCall.bin != "gh" || len(ghCall.args) < 6 || ghCall.args[0] != "pr" || ghCall.args[1] != "create" || ghCall.args[3] != "feat(library): add pack arcane-props 1.0.0" {
			t.Fatalf("unexpected gh call: %+v", ghCall)
		}
		if !strings.Contains(ghCall.args[5], "packs/arcane-props") || !strings.Contains(ghCall.args[5], "SHA-256:") {
			t.Fatalf("unexpected PR body: %q", ghCall.args[5])
		}
	})

	t.Run("plugin on existing feature branch stages only index", func(t *testing.T) {
		repo := t.TempDir()
		libDir := filepath.Join(repo, "library")
		pluginDir := t.TempDir()
		writeFiles(t, libDir, map[string]string{library.IndexFileName: publishBaseIndex})
		writeFiles(t, pluginDir, map[string]string{
			"plugin.yaml":            publishPluginManifest,
			"go.mod":                 "module example.com/healthkit\n\ngo 1.27.4\n",
			"healthkit/healthkit.go": "package healthkit\n",
			"wardeditor/plugin.go":   "package wardeditor\n",
		})

		var gitAdds [][]string
		var pushedBranch string
		a, stdout, stderr := newTestApp(t)
		a.runTool = func(dir, bin string, args []string, out, _ io.Writer) error {
			if bin == "git" {
				switch args[0] {
				case "rev-parse":
					if args[1] == "--show-toplevel" {
						_, _ = io.WriteString(out, repo+"\n")
					} else {
						_, _ = io.WriteString(out, "feat/my-plugin\n")
					}
				case "add":
					gitAdds = append(gitAdds, slices.Clone(args))
				case "push":
					pushedBranch = args[len(args)-1]
				case "checkout":
					t.Errorf("unexpected git checkout on feature branch: %v", args)
				}
				return nil
			}
			if bin == "gh" {
				_, _ = io.WriteString(out, "https://github.com/nsgo-dev/nsgo-game/pull/10000\n")
				return nil
			}
			return nil
		}

		if code := run([]string{"library", "-index", libDir, "publish", pluginDir, "-version", "1.2.0", "-pr"}, a); code != 0 {
			t.Fatalf("publish plugin -pr exit %d (stderr: %s)", code, stderr)
		}
		if len(gitAdds) != 1 || !slices.Equal(gitAdds[0], []string{"add", "--", "library/index.yaml"}) {
			t.Fatalf("git add = %v, want only library/index.yaml", gitAdds)
		}
		if pushedBranch != "feat/my-plugin" {
			t.Fatalf("pushed branch = %q, want feat/my-plugin", pushedBranch)
		}
		if !strings.Contains(stdout.String(), "https://github.com/nsgo-dev/nsgo-game/pull/10000") {
			t.Fatalf("stdout missing PR URL:\n%s", stdout.String())
		}
	})

	t.Run("refuses -pr when index has no changes or repo has staged changes", func(t *testing.T) {
		repo := t.TempDir()
		libDir := filepath.Join(repo, "library")
		packDir := filepath.Join(libDir, "packs", "arcane-props")
		writeFiles(t, libDir, map[string]string{library.IndexFileName: publishBaseIndex})
		writeFiles(t, packDir, map[string]string{
			"pack.yaml": "version: 1\nname: arcane-props\nkind: asset\npackVersion: 1.0.0\ndescription: Arcane runes.\nlicense: CC0-1.0\nfiles:\n  - runes.txt\n",
			"runes.txt": "runes v1\n",
		})

		// First publish succeeds without -pr.
		a, _, stderr := newTestApp(t)
		if code := run([]string{"library", "-index", libDir, "publish", packDir}, a); code != 0 {
			t.Fatalf("initial publish exit %d (stderr: %s)", code, stderr)
		}
		// Second publish with -pr fails because there are no changes.
		a, _, stderr = newTestApp(t)
		if code := run([]string{"library", "-index", libDir, "publish", packDir, "-pr"}, a); code != 1 || !strings.Contains(stderr.String(), "nothing to open a pull request for") {
			t.Fatalf("no-op -pr exit %d, stderr %q", code, stderr)
		}

		// With a real change, pre-existing staged changes are refused.
		writeFiles(t, packDir, map[string]string{"runes.txt": "runes v2\n"})
		a, _, stderr = newTestApp(t)
		a.runTool = func(dir, bin string, args []string, out, _ io.Writer) error {
			if bin == "git" && args[0] == "rev-parse" {
				_, _ = io.WriteString(out, repo+"\n")
				return nil
			}
			if bin == "git" && args[0] == "diff" {
				_, _ = io.WriteString(out, "unrelated.go\n")
				return nil
			}
			return errors.New("unexpected call")
		}
		if code := run([]string{"library", "-index", libDir, "publish", packDir, "-pr"}, a); code != 1 || !strings.Contains(stderr.String(), "already has staged changes") {
			t.Fatalf("dirty index -pr exit %d, stderr %q", code, stderr)
		}
	})
}

func TestLibraryPublishRefusesInvalidCalls(t *testing.T) {
	libDir := t.TempDir()
	writeFiles(t, libDir, map[string]string{library.IndexFileName: publishBaseIndex})

	emptyDir := t.TempDir()
	bothDir := t.TempDir()
	writeFiles(t, bothDir, map[string]string{
		"pack.yaml":   "version: 1\nname: x\nkind: asset\npackVersion: 1.0.0\ndescription: x\nlicense: MIT\n",
		"plugin.yaml": publishPluginManifest,
	})
	outsidePack := t.TempDir()
	writeFiles(t, outsidePack, map[string]string{
		"pack.yaml": "version: 1\nname: ext\nkind: asset\npackVersion: 1.0.0\ndescription: External pack.\nlicense: MIT\n",
	})
	pluginDir := t.TempDir()
	writeFiles(t, pluginDir, map[string]string{
		"plugin.yaml":            publishPluginManifest,
		"go.mod":                 "module example.com/healthkit\n\ngo 1.27.4\n",
		"healthkit/healthkit.go": "package healthkit\n",
		"wardeditor/plugin.go":   "package wardeditor\n",
	})
	regularFile := filepath.Join(t.TempDir(), "file.txt")
	writeFiles(t, filepath.Dir(regularFile), map[string]string{"file.txt": "hi"})

	// Run from an empty cwd so default library/index.yaml is absent.
	t.Chdir(t.TempDir())

	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no dir", []string{"library", "publish"}, 2, "publish takes one pack or plugin directory"},
		{"two dirs", []string{"library", "publish", emptyDir, bothDir}, 2, "publish takes one pack or plugin directory"},
		{"not a dir", []string{"library", "-index", libDir, "publish", regularFile}, 2, "is not a directory"},
		{"neither manifest", []string{"library", "-index", libDir, "publish", emptyDir}, 1, "has neither pack.yaml nor plugin.yaml"},
		{"both manifests", []string{"library", "-index", libDir, "publish", bothDir}, 1, "holds both pack.yaml and plugin.yaml"},
		{"missing index outside repo", []string{"library", "publish", outsidePack}, 2, "publish needs -index"},
		{"remote index", []string{"library", "-index", "https://example.com/index.yaml", "publish", outsidePack}, 2, "must be a local index file or directory"},
		{"outside pack without source", []string{"library", "-index", libDir, "publish", outsidePack}, 1, "is outside"},
		{"version flag on pack", []string{"library", "-index", libDir, "publish", outsidePack, "-source", "https://example.com/ext", "-version", "1.0.0"}, 2, "-version is for publishing a plugin"},
		{"source flag on plugin", []string{"library", "-index", libDir, "publish", pluginDir, "-version", "1.2.0", "-source", "packs/x"}, 2, "-source is for publishing a pack"},
		{"plugin without version or git tag", []string{"library", "-index", libDir, "publish", pluginDir}, 1, "plugin version is required"},
		{"publish-only flag on list", []string{"library", "list", "-tags", "2d"}, 2, "-tags is for publish"},
		{"pr flag on list", []string{"library", "list", "-pr"}, 2, "-pr is for publish"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			a.runTool = func(dir, bin string, args []string, _, _ io.Writer) error {
				return errors.New("not a git repository")
			}
			if code := run(tc.args, a); code != tc.code || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("%q: exit %d, stderr %q; want exit %d containing %q", tc.args, code, stderr, tc.code, tc.want)
			}
		})
	}
}

func TestUnifiedDiff(t *testing.T) {
	if got := unifiedDiff("index.yaml", "a\nb\n", "a\nb\n"); got != "" {
		t.Fatalf("equal inputs produced diff:\n%s", got)
	}
	before := "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\n"
	after := "line1\nline2-edit\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\nline11\n"
	got := unifiedDiff("library/index.yaml", before, after)
	want := "--- a/library/index.yaml\n" +
		"+++ b/library/index.yaml\n" +
		"@@ -1,5 +1,5 @@\n" +
		" line1\n" +
		"-line2\n" +
		"+line2-edit\n" +
		" line3\n" +
		" line4\n" +
		" line5\n" +
		"@@ -8,3 +8,4 @@\n" +
		" line8\n" +
		" line9\n" +
		" line10\n" +
		"+line11\n"
	if got != want {
		t.Fatalf("unifiedDiff =\n%s\nwant:\n%s", got, want)
	}
}
