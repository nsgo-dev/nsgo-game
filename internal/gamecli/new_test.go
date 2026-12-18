package gamecli

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/scenemerge"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"go.yaml.in/yaml/v3"
)

// stubGo replaces runGo for the test with one that records each call's directory and arguments and returns err.
func stubGo(t *testing.T, err error) *[][]string {
	t.Helper()
	var calls [][]string
	saved := runGo
	runGo = func(dir string, _, _ io.Writer, args ...string) error {
		calls = append(calls, append([]string{dir}, args...))
		return err
	}
	t.Cleanup(func() { runGo = saved })
	return &calls
}

// starterNames are the files game new writes from the starter, in the order it writes them.
func starterNames(t *testing.T) []string {
	t.Helper()
	var names []string
	err := fs.WalkDir(projectTemplates[0].files, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, strings.TrimSuffix(name, ".tmpl"))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// readYAML decodes the YAML file at path into a map.
func readYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return m
}

// checkProjectFile checks that the project in dir has a game.yaml naming the game name with id, in the form game project fmt writes, and that its nsgo.yaml agrees with it, as the starter's own TestProjectFileIsValidAndCanonical does.
func checkProjectFile(t *testing.T, dir, name, id string) {
	t.Helper()
	f, err := project.Check(os.DirFS(dir))
	if err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	if f.Name != name || f.ID != id {
		t.Errorf("%s: game.yaml names %q with id %q, want %q, %q", dir, f.Name, f.ID, name, id)
	}
	src, err := os.ReadFile(filepath.Join(dir, project.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if canonical, err := project.Encode(f); err != nil || !bytes.Equal(canonical, src) {
		t.Errorf("%s: game.yaml is not canonical (%v):\n%s", dir, err, canonical)
	}
}

func TestNewCreatesStarter(t *testing.T) {
	calls := stubGo(t, nil)
	dir := filepath.Join(t.TempDir(), "mygame")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"new", "-version", "v1.2.3", dir}, a); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}

	names := starterNames(t)
	for _, want := range []string{".gitattributes", ".gitignore", ciWorkflowPath, "go.mod", "go.sum", "game.yaml", "nsgo.yaml", "main.go", "game.go", "game_test.go", "README.md"} {
		if !slices.Contains(names, want) {
			t.Errorf("starter has no %s: %q", want, names)
		}
	}
	var listed []string
	for _, name := range names {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
		listed = append(listed, path)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod.tmpl")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("go.mod.tmpl was copied: %v", err)
	}
	want := strings.Join(listed, "\n") + "\n\ncd " + shellWord(dir, runtime.GOOS) + " && go tool nsgo dev\nAfter git init, run: go tool game merge -setup\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}

	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(mod), "module mygame\n") || strings.Contains(string(mod), "{{") {
		t.Errorf("go.mod:\n%s", mod)
	}
	cfg := readYAML(t, filepath.Join(dir, "nsgo.yaml"))
	if cfg["name"] != "mygame" || cfg["id"] != "dev.nsgo.mygame" || cfg["game"] != true {
		t.Errorf("nsgo.yaml = %v", cfg)
	}
	checkProjectFile(t, dir, "mygame", "dev.nsgo.mygame")

	// Every other file is the starter's, byte for byte.
	for _, name := range []string{"game.go", "go.sum", ".gitignore", ciWorkflowPath} {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		src, err := fs.ReadFile(projectTemplates[0].files, name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, src) {
			t.Errorf("%s differs from the starter's", name)
		}
	}

	wantCalls := [][]string{
		{dir, "get", "-tool", "github.com/nsgo-dev/nsgo-game/cmd/game@v1.2.3"},
		{dir, "mod", "tidy"},
	}
	if !slices.EqualFunc(*calls, wantCalls, slices.Equal) {
		t.Errorf("go calls = %q, want %q", *calls, wantCalls)
	}
}

func TestNewLFS(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		lfs  bool
	}{
		{"without -lfs", []string{"new"}, false},
		{"with -lfs", []string{"new", "-lfs"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubGo(t, nil)
			dir := filepath.Join(t.TempDir(), "mygame")
			a, _, stderr := newTestApp(t)
			if code := run(append(tc.args, dir), a); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			attrs, err := os.ReadFile(filepath.Join(dir, ".gitattributes"))
			if err != nil {
				t.Fatal(err)
			}
			s := string(attrs)
			if got := strings.Contains(s, "\n*.png filter=lfs diff=lfs merge=lfs -text\n") || strings.HasPrefix(s, "*.png filter=lfs"); got != tc.lfs {
				t.Errorf("-lfs = %v, but *.png LFS rule enabled = %v:\n%s", tc.lfs, got, s)
			}
			if got := strings.Contains(s, "#*.png filter=lfs diff=lfs merge=lfs -text\n"); got == tc.lfs {
				t.Errorf("-lfs = %v, but *.png LFS rule commented = %v:\n%s", tc.lfs, got, s)
			}
			if want := tc.lfs; strings.Contains(s, "# game new -lfs enabled the rules below") != want {
				t.Errorf("-lfs = %v, but the header does not say the rules are enabled:\n%s", tc.lfs, s)
			}
			if tc.lfs && s != scenemerge.LFSEnabledGitAttributesContent() {
				t.Errorf(".gitattributes with -lfs:\n%s\nwant:\n%s", s, scenemerge.LFSEnabledGitAttributesContent())
			}
			if !tc.lfs && s != scenemerge.GitAttributesContent {
				t.Errorf(".gitattributes without -lfs:\n%s\nwant:\n%s", s, scenemerge.GitAttributesContent)
			}
			if bytes.ContainsRune(attrs, '\r') {
				t.Error(".gitattributes contains CR bytes; use LF line endings")
			}
			ci, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(ciWorkflowPath)))
			if err != nil {
				t.Fatal(err)
			}
			checkouts, lfsCheckouts := strings.Count(string(ci), "actions/checkout@"), strings.Count(string(ci), ciCheckoutStep+"          lfs: true\n")
			if checkouts == 0 {
				t.Fatalf("%s has no checkout step:\n%s", ciWorkflowPath, ci)
			}
			if want := map[bool]int{true: checkouts, false: 0}[tc.lfs]; lfsCheckouts != want {
				t.Errorf("-lfs = %v, but %d of %d checkout steps fetch LFS content, want %d:\n%s", tc.lfs, lfsCheckouts, checkouts, want, ci)
			}
			if strings.Contains(stderr.String(), "lfs: true") {
				t.Errorf("stderr warns about an unrecognized checkout step:\n%s", stderr)
			}
		})
	}
}

// TestEnableCIWorkflowLFSUnknownCheckout checks that enableCIWorkflowLFS reports a checkout step it does not recognize, such as one in a workflow copied with -from, instead of leaving it fetching pointers silently.
func TestEnableCIWorkflowLFSUnknownCheckout(t *testing.T) {
	custom := "jobs:\n  build:\n    steps:\n      - uses: actions/checkout@v4\n"
	files := []projectFile{{name: ciWorkflowPath, content: []byte(defaultCIWorkflowContent() + custom)}}
	if !enableCIWorkflowLFS(files) {
		t.Error("enableCIWorkflowLFS did not report the unrecognized checkout step")
	}
	if got := strings.Count(string(files[0].content), "lfs: true"); got != strings.Count(defaultCIWorkflowContent(), ciCheckoutStep) {
		t.Errorf("enableCIWorkflowLFS enabled LFS on %d checkout steps:\n%s", got, files[0].content)
	}
	if enableCIWorkflowLFS([]projectFile{{name: project.FileName, content: []byte("version: 1\n")}}) {
		t.Error("enableCIWorkflowLFS reported a checkout step in a project without a workflow")
	}
}

// TestEnableProjectLFSAddsDefaultFile checks that -lfs still enables Git LFS in a copied project that has no .gitattributes, by adding the default one with the rules active.
func TestEnableProjectLFSAddsDefaultFile(t *testing.T) {
	files := []projectFile{{name: project.FileName, content: []byte("version: 1\n")}}
	enableProjectLFS(&files)
	i := slices.IndexFunc(files, func(f projectFile) bool { return !f.dir && f.name == ".gitattributes" })
	if i < 0 {
		t.Fatal("enableProjectLFS added no .gitattributes")
	}
	if got, want := string(files[i].content), scenemerge.LFSEnabledGitAttributesContent(); got != want {
		t.Errorf(".gitattributes:\n%s\nwant:\n%s", got, want)
	}
}

func TestNewNameAndModule(t *testing.T) {
	cases := []struct {
		dir, name, module      string
		wantName, wantID, want string
	}{
		{"rocks", "Space Rocks", "example.com/rocks", "Space Rocks", "dev.nsgo.spacerocks", "example.com/rocks"},
		{"Space Rocks", "", "", "Space Rocks", "dev.nsgo.spacerocks", "space-rocks"},
		{"2048.clone", "", "", "clone", "dev.nsgo.clone", "clone"},
		{"my_game", "", "github.com/me/my_game.v2", "my_game", "dev.nsgo.mygame", "github.com/me/my_game.v2"},
		// A name YAML would read as a boolean is quoted so that it stays a string.
		{"yes", "True", "", "True", "dev.nsgo.true", "true"},
		// A standard-library name needs a module path of its own.
		{"time", "", "example.com/time", "time", "dev.nsgo.time", "example.com/time"},
	}
	for _, tc := range cases {
		stubGo(t, nil)
		dir := filepath.Join(t.TempDir(), tc.dir)
		args := []string{"new"}
		if tc.name != "" {
			args = append(args, "-name", tc.name)
		}
		if tc.module != "" {
			args = append(args, "-module", tc.module)
		}
		a, _, stderr := newTestApp(t)
		if code := run(append(args, dir), a); code != 0 {
			t.Fatalf("%q exit %d: %s", args, code, stderr)
		}
		cfg := readYAML(t, filepath.Join(dir, "nsgo.yaml"))
		if cfg["name"] != tc.wantName || cfg["id"] != tc.wantID {
			t.Errorf("%s: name %#v, id %#v, want %q, %q", tc.dir, cfg["name"], cfg["id"], tc.wantName, tc.wantID)
		}
		checkProjectFile(t, dir, tc.wantName, tc.wantID)
		mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		if first, _, _ := strings.Cut(string(mod), "\n"); first != "module "+tc.want {
			t.Errorf("%s: go.mod starts %q, want module %s", tc.dir, first, tc.want)
		}
	}
}

func TestNewKeepsNsgoYAMLComments(t *testing.T) {
	stubGo(t, nil)
	dir := filepath.Join(t.TempDir(), "mygame")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"new", dir}, a); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got, err := os.ReadFile(filepath.Join(dir, "nsgo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := fs.ReadFile(projectTemplates[0].files, "nsgo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	gotLines, srcLines := strings.Split(string(got), "\n"), strings.Split(string(src), "\n")
	if len(gotLines) != len(srcLines) {
		t.Fatalf("nsgo.yaml has %d lines, the starter's %d", len(gotLines), len(srcLines))
	}
	for i := range gotLines {
		if gotLines[i] != srcLines[i] && !strings.HasPrefix(srcLines[i], "name: ") && !strings.HasPrefix(srcLines[i], "id: ") {
			t.Errorf("line %d = %q, want the starter's %q", i+1, gotLines[i], srcLines[i])
		}
	}
}

func TestNewDefaultVersion(t *testing.T) {
	calls := stubGo(t, nil)
	dir := filepath.Join(t.TempDir(), "mygame")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"new", dir}, a); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if want := gameTool + "@" + toolVersion(); (*calls)[0][3] != want {
		t.Errorf("go get %s, want %s", (*calls)[0][3], want)
	}
}

func TestNewRefusesExistingFiles(t *testing.T) {
	calls := stubGo(t, nil)
	dir := t.TempDir()
	mine := []byte("package main // mine\n")
	if err := os.WriteFile(filepath.Join(dir, "game.go"), mine, 0o644); err != nil {
		t.Fatal(err)
	}
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"new", "-name", "Mine", dir}, a); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := filepath.Join(dir, "game.go") + " exists"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("wrote files beside game.go: %v", entries)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "game.go")); !bytes.Equal(got, mine) {
		t.Errorf("game.go changed to %q", got)
	}
	if len(*calls) != 0 || stdout.Len() != 0 {
		t.Errorf("ran go %q, wrote %q", *calls, stdout)
	}
}

// writeSourceProject writes the starter, rendered for the game Old Game in module, into a new directory with the extra files, and returns the directory.
func writeSourceProject(t *testing.T, module string, extra map[string]string) string {
	t.Helper()
	src := t.TempDir()
	data, err := projectData(src, "Old Game", module)
	if err != nil {
		t.Fatal(err)
	}
	files, err := renderProject(projectTemplates[0].files, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeProject(src, files); err != nil {
		t.Fatal(err)
	}
	for name, content := range extra {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

func TestNewFromDirectoryRenamesModuleRecordsOriginAndSkipsMachineFiles(t *testing.T) {
	calls := stubGo(t, nil)
	src := writeSourceProject(t, "example.com/oldgame", map[string]string{
		"sub/sub.go":           "package sub\n",
		"extra.go":             "package main\n\nimport (\n\t_ \"example.com/oldgame/sub\"\n\t_ \"example.com/oldgamex\"\n)\n",
		".git/config":          "[core]\n",
		".nsgo/state.yaml":     "open: []\n",
		".env.local":           "TOKEN=secret\n",
		"go.work":              "go 1.27.3\n",
		"dist/game.app":        "binary",
		"release.keystore":     "key",
		"keystore.properties":  "storePassword=secret\n",
		"ios/dist.p12":         "key",
		"notes.tmp":            "scratch",
		"levels/dist/one.yaml": "kept: true\n",
	})
	goMod, err := os.ReadFile(filepath.Join(src, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	goMod = append(goMod, "\nreplace github.com/nsgo-dev/nsgo-game => ../..\n\nreplace (\n\texample.com/kept => example.com/fork v1.0.0\n\texample.com/local => ./local\n)\n"...)
	if err := os.WriteFile(filepath.Join(src, "go.mod"), goMod, 0o644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "copied")
	a, _, stderr := newTestApp(t)
	if err := createProject(createProjectOptions{dir: dst, from: src, name: "Copied", module: "example.com/copied", version: "v1.2.3"}, a.stdout, a.stderr); err != nil {
		t.Fatalf("createProject = %v (%s)", err, stderr)
	}
	for _, name := range []string{".git", ".nsgo", ".env.local", "go.work", "dist", "release.keystore", "keystore.properties", "ios/dist.p12", "notes.tmp"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(name))); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("copied %s: %v", name, err)
		}
	}
	for _, name := range []string{"sub/sub.go", "levels/dist/one.yaml", "README.md", "go.sum"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(name))); err != nil {
			t.Errorf("did not copy %s: %v", name, err)
		}
	}
	gotMod, err := os.ReadFile(filepath.Join(dst, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(gotMod), "module example.com/copied\n") || strings.Contains(string(gotMod), "oldgame") || strings.Contains(string(gotMod), "../..") || strings.Contains(string(gotMod), "./local") {
		t.Errorf("go.mod still names the source's module or local replacements:\n%s", gotMod)
	}
	if !strings.Contains(string(gotMod), "example.com/kept => example.com/fork v1.0.0") {
		t.Errorf("go.mod lost a module replacement:\n%s", gotMod)
	}
	extra, err := os.ReadFile(filepath.Join(dst, "extra.go"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "package main\n\nimport (\n\t_ \"example.com/copied/sub\"\n\t_ \"example.com/oldgamex\"\n)\n"; string(extra) != want {
		t.Errorf("extra.go =\n%s\nwant\n%s", extra, want)
	}
	checkProjectFile(t, dst, "Copied", "dev.nsgo.copied")
	f, err := project.ReadFS(os.DirFS(dst))
	if err != nil {
		t.Fatal(err)
	}
	if f.Origin == nil || f.Origin.Kind != "directory" || f.Origin.Source != "example.com/oldgame" || len(f.Origin.Digest) != 64 {
		t.Errorf("origin = %+v, want directory origin with digest", f.Origin)
	}
	if want := [][]string{{dst, "get", "-tool", gameTool + "@v1.2.3"}, {dst, "mod", "tidy"}}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("ran go %q, want %q", *calls, want)
	}
}

func TestNewFromOriginKind(t *testing.T) {
	stubGo(t, nil)
	for _, tc := range []struct {
		module string
		extra  map[string]string
		want   project.Origin
	}{
		{gameModule + "/examples/caverun", nil, project.Origin{Kind: "example", Source: gameModule + "/examples/caverun"}},
		{"example.com/pack", map[string]string{"pack.yaml": "version: 1\n"}, project.Origin{Kind: "pack", Source: "example.com/pack"}},
	} {
		src := writeSourceProject(t, tc.module, tc.extra)
		dst := filepath.Join(t.TempDir(), "copied")
		a, _, stderr := newTestApp(t)
		if err := createProject(createProjectOptions{dir: dst, from: src, version: "v1.2.3"}, a.stdout, a.stderr); err != nil {
			t.Fatalf("%s: createProject = %v (%s)", tc.module, err, stderr)
		}
		f, err := project.ReadFS(os.DirFS(dst))
		if err != nil {
			t.Fatal(err)
		}
		if f.Origin == nil || f.Origin.Kind != tc.want.Kind || f.Origin.Source != tc.want.Source || len(f.Origin.Digest) != 64 {
			t.Errorf("%s: origin = %+v, want %+v", tc.module, f.Origin, tc.want)
		}
	}
}

func TestNewFromRefusesWithoutWriting(t *testing.T) {
	calls := stubGo(t, nil)
	noGame := writeSourceProject(t, "example.com/old", nil)
	if err := os.Remove(filepath.Join(noGame, project.FileName)); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{noGame: "no game.yaml"}
	if runtime.GOOS != "windows" {
		linked := writeSourceProject(t, "example.com/old", nil)
		if err := os.Symlink("/etc/hosts", filepath.Join(linked, "hosts")); err != nil {
			t.Fatal(err)
		}
		cases[linked] = "hosts is not a regular file or directory"
	}
	for src, want := range cases {
		dst := filepath.Join(t.TempDir(), "copied")
		a, _, _ := newTestApp(t)
		err := createProject(createProjectOptions{dir: dst, from: src, version: "v1.2.3"}, a.stdout, a.stderr)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("createProject from %s = %v, want %q", src, err, want)
		}
		if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("refused copy wrote %s: %v", dst, err)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("ran go %q", *calls)
	}
}

func TestNewTemplateRecordsOrigin(t *testing.T) {
	stubGo(t, nil)
	dst := filepath.Join(t.TempDir(), "mine")
	a, _, stderr := newTestApp(t)
	if err := createProject(createProjectOptions{dir: dst, template: "cards2d", version: "v1.2.3"}, a.stdout, a.stderr); err != nil {
		t.Fatalf("createProject = %v (%s)", err, stderr)
	}
	f, err := project.ReadFS(os.DirFS(dst))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(projectTemplates, func(t projectTemplate) bool { return t.name == "cards2d" })
	if want := (project.Origin{Kind: "template", Source: projectTemplates[i].module, Path: "cards2d"}); f.Origin == nil || !reflect.DeepEqual(*f.Origin, want) {
		t.Errorf("origin = %+v, want %+v", f.Origin, want)
	}
}

func TestNewCIFlag(t *testing.T) {
	t.Run("ci=none omits workflow and empty .github directory", func(t *testing.T) {
		stubGo(t, nil)
		dir := filepath.Join(t.TempDir(), "noci")
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"new", "-ci=none", "-version", "v1.2.3", dir}, a); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		if _, err := os.Stat(filepath.Join(dir, ".github")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf(".github exists with -ci=none: %v", err)
		}
		if strings.Contains(stdout.String(), "ci.yml") {
			t.Errorf("stdout mentions ci.yml with -ci=none:\n%s", stdout)
		}
	})

	t.Run("from source without workflow adds workflow unless ci=none", func(t *testing.T) {
		stubGo(t, nil)
		src := writeSourceProject(t, "example.com/oldgame", nil)
		if err := os.RemoveAll(filepath.Join(src, ".github")); err != nil {
			t.Fatal(err)
		}

		dstWithCI := filepath.Join(t.TempDir(), "withci")
		a, _, stderr := newTestApp(t)
		if code := run([]string{"new", "-from", src, "-version", "v1.2.3", dstWithCI}, a); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		got, err := os.ReadFile(filepath.Join(dstWithCI, filepath.FromSlash(ciWorkflowPath)))
		if err != nil {
			t.Fatalf("read ci.yml: %v", err)
		}
		if string(got) != defaultCIWorkflowContent() {
			t.Errorf("ci.yml differs from defaultCIWorkflowContent()")
		}

		dstNoCI := filepath.Join(t.TempDir(), "noci")
		a, _, stderr = newTestApp(t)
		if code := run([]string{"new", "-from", src, "-ci=none", "-version", "v1.2.3", dstNoCI}, a); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		if _, err := os.Stat(filepath.Join(dstNoCI, ".github")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf(".github exists with -ci=none: %v", err)
		}
	})

	t.Run("from source with extra .github file keeps it under ci=none", func(t *testing.T) {
		stubGo(t, nil)
		src := writeSourceProject(t, "example.com/oldgame", map[string]string{
			".github/CODEOWNERS": "* @studio\n",
		})
		dst := filepath.Join(t.TempDir(), "keepowners")
		a, _, stderr := newTestApp(t)
		if code := run([]string{"new", "-from", src, "-ci=none", "-version", "v1.2.3", dst}, a); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(ciWorkflowPath))); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ci.yml exists with -ci=none: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dst, ".github", "workflows")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("empty .github/workflows exists with -ci=none: %v", err)
		}
		if got, err := os.ReadFile(filepath.Join(dst, ".github", "CODEOWNERS")); err != nil || string(got) != "* @studio\n" {
			t.Errorf(".github/CODEOWNERS = %q, %v", got, err)
		}
	})
}

func TestNewIntoEmptyDirectory(t *testing.T) {
	stubGo(t, nil)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "My Game"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"new", filepath.Join(dir, "My Game")}, a); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if cfg := readYAML(t, filepath.Join(dir, "My Game", "nsgo.yaml")); cfg["name"] != "My Game" {
		t.Errorf("name = %v", cfg["name"])
	}
	// The closing hint quotes the directory, so it can be pasted into a shell.
	if want := "\ncd " + shellWord(filepath.Join(dir, "My Game"), runtime.GOOS) + " && go tool nsgo dev\nAfter git init, run: go tool game merge -setup\n"; !strings.HasSuffix(stdout.String(), want) || !strings.ContainsAny(want, `'"`) {
		t.Errorf("stdout = %q, want it to end with %q", stdout, want)
	}
}

func TestNewReportsGoFailure(t *testing.T) {
	stubGo(t, errors.New("exit status 1"))
	dir := filepath.Join(t.TempDir(), "mygame")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"new", dir}, a); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := "game new: go get -tool " + gameTool + "@"; !strings.HasPrefix(stderr.String(), want) || !strings.Contains(stderr.String(), "in "+dir+": exit status 1") || !strings.Contains(stderr.String(), " && go mod tidy there") {
		t.Errorf("stderr = %q", stderr)
	}
	// The files stay, so the go command can be run there again.
	if _, err := os.Stat(filepath.Join(dir, "nsgo.yaml")); err != nil {
		t.Error(err)
	}
}

func TestNewReportsGoModTidyFailure(t *testing.T) {
	var calls [][]string
	saved := runGo
	runGo = func(_ string, _, _ io.Writer, args ...string) error {
		calls = append(calls, args)
		if args[0] == "mod" {
			return errors.New("exit status 1")
		}
		return nil
	}
	t.Cleanup(func() { runGo = saved })
	dir := filepath.Join(t.TempDir(), "mygame")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"new", "-version", "v1.2.3", dir}, a); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	// go get has succeeded, so only go mod tidy is left to run.
	if want := "game new: go mod tidy in " + dir + ": exit status 1; the project's files are written, so run go mod tidy there once it can succeed\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	if len(calls) != 2 {
		t.Errorf("go calls = %q", calls)
	}
}

func TestShellWord(t *testing.T) {
	cases := []struct {
		s, goos, want string
	}{
		{"mygame", "darwin", "mygame"},
		{"/home/me/games/my-game_2.0", "linux", "/home/me/games/my-game_2.0"},
		{"/Users/me/My Game", "darwin", "'/Users/me/My Game'"},
		{"it's", "linux", `'it'\''s'`},
		{"a$b", "linux", "'a$b'"},
		{"", "linux", "''"},
		{`C:\Users\me\mygame`, "windows", `C:\Users\me\mygame`},
		{`C:\Users\me\My Game`, "windows", `"C:\Users\me\My Game"`},
		{`C:\mygame`, "linux", `'C:\mygame'`},
	}
	for _, tc := range cases {
		if got := shellWord(tc.s, tc.goos); got != tc.want {
			t.Errorf("shellWord(%q, %q) = %s, want %s", tc.s, tc.goos, got, tc.want)
		}
	}
}

func TestNewUsageErrors(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"new"}, "game new: a directory is required"},
		{[]string{"new", "a", "b"}, `game new: unexpected arguments ["b"]`},
		{[]string{"new", "-template", "rpg", "a"}, `game new: no template "rpg"; use starter`},
		{[]string{"new", "-name", "9lives", "a"}, `game new: -name "9lives" is not a game name`},
		{[]string{"new", "-name", "a/b", "a"}, `game new: -name "a/b" is not a game name`},
		{[]string{"new", filepath.Join(dir, "2048")}, `game new: cannot name a game after "2048"; give one with -name`},
		{[]string{"new", "-module", "example.com/my game", "a"}, `game new: -module "example.com/my game": element "my game" holds ' '`},
		{[]string{"new", "-module", "example.com/x\nreplace y => ../y", "a"}, `game new: -module`},
		{[]string{"new", "-module", "-x", "a"}, `game new: -module "-x": starts with -`},
		{[]string{"new", "-module", "example.com//x", "a"}, "has an empty path element"},
		{[]string{"new", "-module", "example.com/.x", "a"}, "starts or ends with a dot"},
		{[]string{"new", "-version", "v1 v2", "a"}, `game new: -version "v1 v2" is not a module version`},
		{[]string{"new", "-version", "-u", "a"}, `game new: -version "-u" is not a module version`},
		{[]string{"new", "-ci", "gitlab", "a"}, `game new: -ci "gitlab" is not supported; use github or none`},
		{[]string{"new", "-from", "src", "-template", "starter", "a"}, "game new: -from and -template are mutually exclusive"},
		{[]string{"new", "-from", filepath.Join(dir, "missing"), "a"}, "must name a project directory"},
		// A main module named after a standard-library package cannot build.
		{[]string{"new", filepath.Join(dir, "time")}, `game new: module path "time" is a standard-library package, so the project could not build; give another with -module, such as example.com/time`},
		{[]string{"new", "-name", "Image", "a"}, `game new: module path "image" is a standard-library package`},
		{[]string{"new", "-module", "encoding/json", "a"}, `game new: module path "encoding/json" is a standard-library package`},
	}
	for _, tc := range cases {
		calls := stubGo(t, nil)
		a, stdout, stderr := newTestApp(t)
		if code := run(tc.args, a); code != 2 {
			t.Errorf("%q exit %d, want 2", tc.args, code)
		}
		if !strings.Contains(stderr.String(), tc.want) || !strings.Contains(stderr.String(), "usage: game new [flags] <dir>") {
			t.Errorf("%q stderr = %q, want %q and the usage", tc.args, stderr, tc.want)
		}
		if stdout.Len() != 0 || len(*calls) != 0 {
			t.Errorf("%q wrote %q and ran go %q", tc.args, stdout, *calls)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("usage errors wrote %v", entries)
	}
}

func TestBuildVersion(t *testing.T) {
	game := func(version string, replace *debug.Module) *debug.Module {
		return &debug.Module{Path: gameModule, Version: version, Replace: replace}
	}
	other := debug.Module{Path: "example.com/mygame", Version: "(devel)"}
	cases := []struct {
		name string
		info debug.BuildInfo
		want string
	}{
		{"go run @version", debug.BuildInfo{Main: *game("v0.4.0", nil)}, "v0.4.0"},
		{"pseudo-version", debug.BuildInfo{Main: *game("v0.0.0-20261124000000-0123456789ab", nil)}, "v0.0.0-20261124000000-0123456789ab"},
		{"checkout", debug.BuildInfo{Main: *game("(devel)", nil)}, devVersion},
		{"modified checkout", debug.BuildInfo{Main: *game("v0.4.1-0.20261124000000-0123456789ab+dirty", nil)}, devVersion},
		{"no version", debug.BuildInfo{Main: *game("", nil)}, devVersion},
		{"go tool game", debug.BuildInfo{Main: other, Deps: []*debug.Module{{Path: "github.com/nsgo-dev/nsgo", Version: "v0.3.0"}, game("v0.4.0", nil)}}, "v0.4.0"},
		{"replaced", debug.BuildInfo{Main: other, Deps: []*debug.Module{game("v0.4.0", &debug.Module{Path: "../game"})}}, devVersion},
		{"absent", debug.BuildInfo{Main: other}, devVersion},
	}
	for _, tc := range cases {
		if got := buildVersion(&tc.info); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSetYAMLScalar(t *testing.T) {
	src := "# name: in a comment\nname: Old # keep\nnames: [a]\nid: x\nnested:\n  name: inner\n"
	got, err := setYAMLScalar([]byte(src), "name", "New Name")
	if err != nil {
		t.Fatal(err)
	}
	if want := "# name: in a comment\nname: New Name\nnames: [a]\nid: x\nnested:\n  name: inner\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, err := setYAMLScalar([]byte("id: x"), "id", "null"); err != nil || string(got) != `id: "null"` {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := setYAMLScalar([]byte("name: a\nname: b\n"), "name", "c"); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("duplicate key: %v", err)
	}
	if _, err := setYAMLScalar([]byte("title: a\n"), "name", "c"); err == nil || !strings.Contains(err.Error(), "no top-level name") {
		t.Errorf("missing key: %v", err)
	}
}

func TestRenderProject(t *testing.T) {
	data := newData{Name: "Rocks", ID: "dev.nsgo.rocks", Module: "example.com/rocks", Slug: "rocks"}
	src := fstest.MapFS{
		"go.mod.tmpl":          {Data: []byte("module {{.Module}}\n")},
		"nsgo.yaml":            {Data: []byte("name: {{.Slug}}\nid: placeholder\n")},
		"main.go":              {Data: []byte("// Command {{.Slug}}.\npackage main\n")},
		"levels/one.yaml.tmpl": {Data: []byte("title: {{.Name}}\n")},
		"levels/raw.txt":       {Data: []byte("{{.NotRendered}}\n")},
	}
	files, err := renderProject(src, data)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	var order []string
	for _, f := range files {
		order = append(order, f.name)
		if !f.dir {
			got[f.name] = string(f.content)
		}
	}
	want := map[string]string{
		"go.mod":          "module example.com/rocks\n",
		"nsgo.yaml":       "name: Rocks\nid: dev.nsgo.rocks\n",
		"main.go":         "// Command rocks.\npackage main\n",
		"levels/one.yaml": "title: Rocks\n",
		"levels/raw.txt":  "{{.NotRendered}}\n",
	}
	for name, content := range want {
		if got[name] != content {
			t.Errorf("%s = %q, want %q", name, got[name], content)
		}
	}
	if i := slices.Index(order, "levels"); i < 0 || i > slices.Index(order, "levels/one.yaml") {
		t.Errorf("levels does not come before its files: %q", order)
	}

	for _, bad := range []struct {
		name string
		fs   fstest.MapFS
		want string
	}{
		{"missing key", fstest.MapFS{"go.mod.tmpl": {Data: []byte("module {{.Nope}}\n")}, "nsgo.yaml": {Data: []byte("name: a\nid: b\n")}, "main.go": {}}, "Nope"},
		{"no go.mod", fstest.MapFS{"nsgo.yaml": {Data: []byte("name: a\nid: b\n")}, "main.go": {}}, "no go.mod"},
		{"no main.go", fstest.MapFS{"go.mod": {}, "nsgo.yaml": {Data: []byte("name: a\nid: b\n")}}, "no main.go"},
		{"no id", fstest.MapFS{"go.mod": {}, "nsgo.yaml": {Data: []byte("name: a\n")}, "main.go": {}}, "nsgo.yaml: no top-level id"},
		{"two go.mod", fstest.MapFS{"go.mod": {}, "go.mod.tmpl": {}, "nsgo.yaml": {Data: []byte("name: a\nid: b\n")}, "main.go": {}}, "go.mod comes from two template files"},
	} {
		if _, err := renderProject(bad.fs, data); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%s: %v, want %q", bad.name, err, bad.want)
		}
	}
}

func TestWriteProjectCreatesDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	files := []projectFile{{name: "levels", dir: true}, {name: "levels/one.yaml", content: []byte("x: 1\n")}, {name: "main.go", content: []byte("package main\n")}}
	if err := writeProject(dir, files); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "levels", "one.yaml")); err != nil || string(got) != "x: 1\n" {
		t.Errorf("levels/one.yaml = %q, %v", got, err)
	}
	// A directory that is already there is used; a file that is there stops the whole write.
	if err := os.Remove(filepath.Join(dir, "levels", "one.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := writeProject(dir, files); err == nil || !strings.Contains(err.Error(), "main.go exists") {
		t.Errorf("rewrite: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "levels", "one.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("wrote levels/one.yaml before finding main.go: %v", err)
	}
}

// TestNewProjectBuildsAndPassesItsTests creates a project from each template, points it at this checkout of the game module in place of the go get game new runs, which needs the network, then builds it, runs the game tool it adds and runs its tests with the nsgo tool it already has, all offline from the module cache.
func TestNewProjectBuildsAndPassesItsTests(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a project")
	}
	gameDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tmpl := range projectTemplates {
		t.Run(tmpl.name, func(t *testing.T) {
			stubGo(t, nil)
			dir := filepath.Join(t.TempDir(), "mygame")
			a, _, stderr := newTestApp(t)
			if code := run([]string{"new", "-template", tmpl.name, "-module", "example.com/mygame", dir}, a); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}

			env := append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -mod=mod"))
			goCmd := func(args ...string) string {
				t.Helper()
				cmd := exec.Command("go", args...)
				cmd.Dir, cmd.Env = dir, env
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
				}
				return string(out)
			}
			goCmd("mod", "edit", "-replace="+gameModule+"="+gameDir, replaceLauncherAssets(gameDir), "-tool="+gameTool)
			// Pointing the generated project at this checkout of game replaces the network go get -tool, so bring over this checkout's go.sum entries and resolve gameTool's indirect requirements with -mod=mod (unlike go mod tidy, go list does not walk unrelated test dependencies of nsgo).
			mergeGoSum(t, filepath.Join(dir, "go.sum"), filepath.Join(gameDir, "go.sum"))
			// Resolving gameTool rewrites go.mod, which loads the go.mod of every module the template requires, and a template may require one this checkout's build never loads. Download what the module cache lacks, as go get -tool would have; with a warm cache this reads only the cache.
			download := exec.Command("go", "mod", "download")
			download.Dir, download.Env = dir, append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -mod=mod"))
			if out, err := download.CombinedOutput(); err != nil {
				t.Fatalf("go mod download: %v\n%s", err, out)
			}
			goCmd("list", gameTool)
			exe := filepath.Join(t.TempDir(), "mygame")
			if runtime.GOOS == "windows" {
				exe += ".exe"
			}
			goCmd("build", "-o", exe, ".")
			if out := goCmd("tool", "game", "help"); !strings.Contains(out, "\n  new ") {
				t.Errorf("go tool game help:\n%s", out)
			}
			goCmd("tool", "nsgo", "test", "./...")
		})
	}
}

// replaceLauncherAssets returns the go mod edit flag pointing the nested launcherassets module at this checkout so offline tests that run `go tool game` do not look it up via GOPROXY.
func replaceLauncherAssets(gameDir string) string {
	return "-replace=" + gameModule + "/pkg/launcher/launcherassets=" + filepath.Join(gameDir, "pkg", "launcher", "launcherassets")
}

// mergeGoSum appends lines from src that are not already in dst so an offline test that replaces github.com/nsgo-dev/nsgo-game with the local checkout has checksums for dependencies added since the template's pinned release.
func mergeGoSum(t *testing.T, dst, src string) {
	t.Helper()
	dstBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	srcBytes, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]struct{})
	for line := range strings.SplitSeq(string(dstBytes), "\n") {
		if line != "" {
			seen[line] = struct{}{}
		}
	}
	var out bytes.Buffer
	out.Write(dstBytes)
	if len(dstBytes) > 0 && dstBytes[len(dstBytes)-1] != '\n' {
		out.WriteByte('\n')
	}
	for line := range strings.SplitSeq(string(srcBytes), "\n") {
		if line == "" {
			continue
		}
		if _, ok := seen[line]; ok {
			continue
		}
		seen[line] = struct{}{}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	if err := os.WriteFile(dst, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
