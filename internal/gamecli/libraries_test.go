package gamecli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

// rowsOf returns the whitespace-separated cells of each line of a table game library list printed.
func rowsOf(out string) [][]string {
	var rows [][]string
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		rows = append(rows, strings.Fields(line))
	}
	return rows
}

func TestLibraryReadsTheProjectsLibraries(t *testing.T) {
	dir := t.TempDir()
	studio := filepath.Join(dir, "libs", "studio")
	// The studio library holds its own copy of the shared library's dungeon-tiles, so that name is ambiguous, and a ward-art pack only it lists.
	if err := os.CopyFS(filepath.Join(studio, "packs", "dungeon-tiles"), os.DirFS(filepath.Join(repoLibrary, "packs", "dungeon-tiles"))); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, filepath.Join(studio, "packs", "ward-art"), map[string]string{
		"pack.yaml": "version: 1\nname: ward-art\nkind: asset\npackVersion: 1.0.0\ndescription: Ward sprites.\nlicense: CC0-1.0\nfiles:\n  - ward.txt\n",
		"ward.txt":  "ward\n",
	})
	digest := func(name string) string {
		t.Helper()
		p, err := library.ReadPack(os.DirFS(filepath.Join(studio, "packs", name)), ".")
		if err != nil {
			t.Fatal(err)
		}
		return p.Digest()
	}
	writeFiles(t, studio, map[string]string{library.IndexFileName: "version: 2\npacks:\n" +
		"  - {name: dungeon-tiles, kind: asset, packVersion: 1.0.0, description: The studio's stone tiles., license: CC0-1.0, source: packs/dungeon-tiles, sha256: " + digest("dungeon-tiles") + "}\n" +
		"  - {name: ward-art, kind: asset, packVersion: 1.0.0, description: Ward sprites., license: CC0-1.0, source: packs/ward-art, sha256: " + digest("ward-art") + "}\n",
	})
	writeFiles(t, dir, map[string]string{project.FileName: libraryProject + "libraries:\n  - libs/studio\n"})
	studioIndex := filepath.Join(studio, library.IndexFileName)
	sharedIndex := filepath.Join(repoLibrary, library.IndexFileName)

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"library", "-project", dir, "list", "tiles"}, a); code != 0 {
		t.Fatalf("list: exit %d (stderr: %s)", code, stderr)
	}
	rows := rowsOf(stdout.String())
	if len(rows) != 3 || !slices.Equal(rows[0], strings.Fields("PACK KIND VERSION INSTALLED REVIEW PUBLISHER DESCRIPTION LIBRARY")) ||
		rows[1][0] != "dungeon-tiles" || rows[1][len(rows[1])-1] != sharedIndex ||
		rows[2][0] != "dungeon-tiles" || rows[2][len(rows[2])-1] != studioIndex {
		t.Fatalf("list tiles =\n%s", stdout)
	}

	// A name more than one library lists, named after one only the studio lists, refuses the whole install, so ward-art is not installed either.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"library", "-project", dir, "install", "ward-art", "dungeon-tiles"}, a); code != 1 || !strings.Contains(stderr.String(), `pack "dungeon-tiles" is listed by 2 libraries`) {
		t.Fatalf("install ward-art and an ambiguous pack: exit %d, stderr %q", code, stderr)
	}
	if f, err := project.ReadFS(os.DirFS(dir)); err != nil || f.FindPack("ward-art") != nil {
		t.Fatalf("a refused install recorded ward-art: %v", err)
	}

	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"library", "-project", dir, "install", "ward-art"}, a); code != 0 || !strings.Contains(stdout.String(), "installed ward-art 1.0.0") {
		t.Fatalf("install ward-art: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	a, _, stderr = newTestApp(t)
	if code := run([]string{"library", "-project", dir, "install", "dungeon-tiles"}, a); code != 1 ||
		!strings.Contains(stderr.String(), `pack "dungeon-tiles" is listed by 2 libraries`) || !strings.Contains(stderr.String(), "-index "+sharedIndex) {
		t.Fatalf("install an ambiguous pack: exit %d, stderr %q", code, stderr)
	}
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"library", "-project", dir, "-index", studioIndex, "install", "dungeon-tiles"}, a); code != 0 || !strings.Contains(stdout.String(), "installed dungeon-tiles") {
		t.Fatalf("install dungeon-tiles with -index: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	// With -index, only that library is read, and the table has no LIBRARY column.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"library", "-project", dir, "-index", studio, "list"}, a); code != 0 {
		t.Fatalf("list -index: exit %d (stderr: %s)", code, stderr)
	}
	if rows := rowsOf(stdout.String()); len(rows) != 3 || slices.Contains(rows[0], "LIBRARY") {
		t.Fatalf("list -index =\n%s", stdout)
	}
}

func TestPluginAddResolvesANameThroughTheLibraries(t *testing.T) {
	const manifestYAML = "manifestVersion: 1\nname: healthkit\nmodule: example.com/healthkit\nengine: \">=0.3.0 <1.0.0\"\napi: 1\nentries:\n  runtime: example.com/healthkit\n"
	healthDir := writeFakePluginModule(t, manifestYAML, map[string]string{"healthkit.go": "package healthkit\n"})
	sum := sha256.Sum256([]byte(manifestYAML))
	goodSum := hex.EncodeToString(sum[:])
	const otherSum = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	entry := func(name, sha string) string {
		return "version: 2\nplugins:\n  - {name: " + name + ", module: example.com/healthkit, version: 0.2.0, engine: '>=0.3.0 <1.0.0', description: Health component., license: MIT, manifestSHA256: " + sha + "}\n"
	}

	// setup writes a project whose game.yaml lists the library holding index and whose go.mod requires what goMod adds, and a go command that adds healthkit.
	setup := func(t *testing.T, index, goMod string) (string, *app, *[]string) {
		t.Helper()
		dir := writePluginTestProject(t, "version: 2\nname: Clinic\nid: dev.example.clinic\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nlibraries:\n  - libs\n")
		writeFiles(t, dir, map[string]string{"libs/" + library.IndexFileName: index, "go.mod": "module example.com/mygame\n\ngo 1.27.0\n" + goMod})
		mods := []goModule{{Path: "example.com/mygame", Main: true, Dir: dir}, {Path: gameModule, Version: "v0.4.0"}}
		a, _, _ := newTestApp(t)
		var gets []string
		a.goRun = stubPluginGo(&mods, func(spec string) error {
			gets = append(gets, spec)
			mods = append(mods, goModule{Path: "example.com/healthkit", Version: "v0.2.0", Dir: healthDir})
			return nil
		})
		return dir, a, &gets
	}
	runApp := func(a *app, args ...string) (int, string, string) {
		var stdout, stderr strings.Builder
		a.stdout, a.stderr = &stdout, &stderr
		code := run(args, a)
		return code, stdout.String(), stderr.String()
	}

	dir, a, gets := setup(t, entry("healthkit", goodSum), "")
	code, stdout, stderr := runApp(a, "plugin", "-project", dir, "add", "healthkit")
	if code != 0 {
		t.Fatalf("add healthkit: exit %d (stderr: %s)", code, stderr)
	}
	if !slices.Equal(*gets, []string{"example.com/healthkit@v0.2.0"}) {
		t.Errorf("go get %v, want the version the library lists", *gets)
	}
	if want := "healthkit is example.com/healthkit@v0.2.0 in " + filepath.Join(dir, "libs", library.IndexFileName); !strings.Contains(stdout, want) || !strings.Contains(stdout, "added plugin healthkit") {
		t.Errorf("stdout %q, want %q and the plugin added", stdout, want)
	}
	f, err := project.ReadFS(os.DirFS(dir))
	if err != nil || f.FindPlugin("healthkit") == nil {
		t.Fatalf("game.yaml after add: %v, %+v", err, f)
	}

	// A plugin.yaml whose digest is not the listed one is refused, and game.yaml is left as it was.
	dir, a, _ = setup(t, entry("healthkit", otherSum), "")
	before, _ := os.ReadFile(filepath.Join(dir, project.FileName))
	code, _, stderr = runApp(a, "plugin", "-project", dir, "add", "healthkit")
	if code != 1 || !strings.Contains(stderr, "manifestSHA256 "+otherSum) || !strings.Contains(stderr, goodSum) {
		t.Fatalf("add with a wrong digest: exit %d, stderr %q", code, stderr)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, project.FileName)); string(after) != string(before) {
		t.Fatalf("a refused add changed game.yaml:\n%s", after)
	}

	// The fetched plugin.yaml must name the plugin as the library does.
	dir, a, _ = setup(t, entry("health", goodSum), "")
	if code, _, stderr := runApp(a, "plugin", "-project", dir, "add", "health"); code != 1 || !strings.Contains(stderr, `names plugin "healthkit"`) {
		t.Fatalf("add a plugin listed under another name: exit %d, stderr %q", code, stderr)
	}

	// go.mod already requiring a newer version is not downgraded.
	dir, a, gets = setup(t, entry("healthkit", goodSum), "\nrequire example.com/healthkit v0.3.0\n")
	if code, _, stderr := runApp(a, "plugin", "-project", dir, "add", "healthkit"); code != 1 || !strings.Contains(stderr, "newer than the 0.2.0") || len(*gets) != 0 {
		t.Fatalf("add over a newer go.mod requirement: exit %d, stderr %q, go get %v", code, stderr, *gets)
	}

	// A name two libraries list must be picked with -index.
	dir, a, gets = setup(t, entry("healthkit", goodSum), "")
	writeFiles(t, dir, map[string]string{
		project.FileName:                "version: 2\nname: Clinic\nid: dev.example.clinic\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nlibraries:\n  - libs\n  - more\n",
		"more/" + library.IndexFileName: entry("healthkit", otherSum),
	})
	if code, _, stderr := runApp(a, "plugin", "-project", dir, "add", "healthkit"); code != 1 || !strings.Contains(stderr, `plugin "healthkit" is listed by 2 libraries`) || len(*gets) != 0 {
		t.Fatalf("add an ambiguous plugin: exit %d, stderr %q", code, stderr)
	}
	if code, _, stderr := runApp(a, "plugin", "-project", dir, "-index", filepath.Join(dir, "libs"), "add", "healthkit"); code != 0 {
		t.Fatalf("add with -index: exit %d, stderr %q", code, stderr)
	}

	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"add", "healthkit@v0.3.0"}, 2, "give the plugin's module path with @v0.3.0"},
		{[]string{"add", "Health"}, 2, "neither a Go module path nor a plugin name"},
		{[]string{"add", "nothing"}, 1, `no plugin "nothing"`},
		{[]string{"-index", "libs", "add", "example.com/healthkit"}, 2, "-index is for adding a plugin by its name"},
		{[]string{"-index", "libs", "list"}, 2, "-index is for add"},
	} {
		dir, a, _ := setup(t, entry("healthkit", goodSum), "")
		if code, _, stderr := runApp(a, append([]string{"plugin", "-project", dir}, c.args...)...); code != c.code || !strings.Contains(stderr, c.want) {
			t.Errorf("plugin %q: exit %d, stderr %q; want exit %d and %q", c.args, code, stderr, c.code, c.want)
		}
	}
}
