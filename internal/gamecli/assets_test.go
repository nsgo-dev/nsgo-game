package gamecli

import (
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"golang.org/x/image/font/gofont/goregular"
)

// assetsProjectHead is the identity and window every game.yaml carries, which the assets tests extend.
const assetsProjectHead = "version: 2\nname: Test Game\nid: dev.example.test\nappVersion: 0.1.0\nwindow: {width: 320, height: 240}\n"

// newAssetsProject writes a game.yaml declaring one atlas and the manifest of its output folder, with the atlas's one image, and returns the game.yaml path.
func newAssetsProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "art/ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeDot(t, filepath.Join(root, "art/ui/dot.png"), color.NRGBA{R: 255, A: 255})
	yaml := assetsProjectHead + "assets:\n  atlases:\n    - name: ui\n      in: art/ui\n      out: assets\n  manifest:\n    in: assets\n    out: gen/assets_gen.go\n"
	path := filepath.Join(root, "game.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeDot(t *testing.T, name string, c color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	img.SetNRGBA(2, 2, c)
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAssetsBuildsThenDoesNothing(t *testing.T) {
	project := newAssetsProject(t)

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", project}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if want := "built atlas assets/ui\nbuilt manifest gen/assets_gen.go\n2 built, 0 up to date\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}

	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"assets", "-in", project}, a); code != 0 {
		t.Fatalf("second run exit %d (stderr: %s)", code, stderr)
	}
	if want := "0 built, 2 up to date\n"; stdout.String() != want {
		t.Fatalf("second run stdout = %q, want %q", stdout, want)
	}

	a, stdout, _ = newTestApp(t)
	if code := run([]string{"assets", "-in", project, "-check"}, a); code != 0 {
		t.Fatalf("check of a current project exit %d", code)
	}
	if want := "2 up to date\n"; stdout.String() != want {
		t.Fatalf("check stdout = %q, want %q", stdout, want)
	}

	a, stdout, _ = newTestApp(t)
	if code := run([]string{"assets", "-in", project, "-force"}, a); code != 0 {
		t.Fatalf("force exit %d", code)
	}
	if !strings.HasSuffix(stdout.String(), "2 built, 0 up to date\n") {
		t.Fatalf("force stdout = %q", stdout)
	}
}

func TestAssetsCheckFailsWhenStale(t *testing.T) {
	project := newAssetsProject(t)
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", project}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	writeDot(t, filepath.Join(filepath.Dir(project), "art/ui/dot.png"), color.NRGBA{G: 255, A: 255})

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", project, "-check"}, a); code != 1 {
		t.Fatalf("check of a stale project exit %d, want 1", code)
	}
	if stdout.String() != "stale atlas assets/ui\n" {
		t.Fatalf("stdout = %q", stdout)
	}
	if want := "game assets: 1 of 2 targets are out of date; rerun game assets\n"; stderr.String() != want {
		t.Fatalf("stderr = %q, want %q", stderr, want)
	}
}

func TestAssetsCheckPassesWithoutCache(t *testing.T) {
	project := newAssetsProject(t)
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", project}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if err := os.RemoveAll(filepath.Join(filepath.Dir(project), ".game")); err != nil {
		t.Fatal(err)
	}
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", project, "-check"}, a); code != 0 {
		t.Fatalf("check without the cache exit %d (stderr: %s)", code, stderr)
	}
	if want := "2 up to date\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
}

func TestAssetsDefaultsToGameYAMLHere(t *testing.T) {
	project := newAssetsProject(t)
	t.Chdir(filepath.Dir(project))
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets"}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if !strings.HasSuffix(stdout.String(), "2 built, 0 up to date\n") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAssetsErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"force with check", []string{"-force", "-check"}, 2, "game assets: -force and -check are mutually exclusive"},
		{"stray argument", []string{"extra"}, 2, "game assets: unexpected arguments"},
		{"empty -in", []string{"-in", ""}, 2, "game assets: -in is required"},
		{"missing file", []string{"-in", filepath.Join(t.TempDir(), "game.yaml")}, 1, "game assets: open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			if code := run(append([]string{"assets"}, tc.args...), a); code != tc.code {
				t.Fatalf("exit %d, want %d (stderr: %s)", code, tc.code, stderr)
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr, tc.want)
			}
		})
	}

	project := filepath.Join(t.TempDir(), "game.yaml")
	if err := os.WriteFile(project, []byte(assetsProjectHead+"assets:\n  atlases:\n    - name: ui\n      in: missing\n      out: assets\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", project}, a); code != 1 {
		t.Fatalf("missing input exit %d, want 1", code)
	}
	if !strings.HasPrefix(stderr.String(), "game assets: assetbuild: atlas assets/ui: ") {
		t.Fatalf("stderr = %q, want the target named", stderr)
	}
}

func TestAssetsRefusesProjectsWithoutAssets(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"no assets section", assetsProjectHead, "has no assets section"},
		{"invalid project file", "version: 2\nassets: {}\n", "project: "},
		{"misspelt assets field", assetsProjectHead + "assets:\n  atlas: []\n", `unknown field "atlas"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "game.yaml")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatal(err)
			}
			a, _, stderr := newTestApp(t)
			if code := run([]string{"assets", "-in", path}, a); code != 1 {
				t.Fatalf("exit %d, want 1 (stderr: %s)", code, stderr)
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr, tc.want)
			}
		})
	}
}

// fullGameYAML has an export section, which game release reads, an autoload section naming the main scene the editor opens, and an assets section, which game assets reads.
const fullGameYAML = assetsProjectHead + `autoload:
  mainScene: room
  scenes:
    - name: room
      path: scenes/room.yaml
export:
  output: build/release
  presets:
    - platform: web
assets:
  atlases:
    - name: ui
      in: art/ui
      out: assets
  manifest:
    in: assets
    out: gen/assets_gen.go
`

// TestOneGameYAMLServesReleaseEditorAndAssets checks that a game.yaml with export, editor and assets settings is accepted by game release, the editor and game assets alike, and that saving it from the editor keeps the assets section.
func TestOneGameYAMLServesReleaseEditorAndAssets(t *testing.T) {
	dir := newGameDir(t, fullGameYAML)
	if err := os.MkdirAll(filepath.Join(dir, "art/ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeDot(t, filepath.Join(dir, "art/ui/dot.png"), color.NRGBA{R: 255, A: 255})
	// game release lists the atlas's image in the credits file, so it needs a credit.
	if err := os.WriteFile(filepath.Join(dir, "art/ui/dot.png.import.yaml"), []byte("version: 1\ncredit: {author: Ana, license: CC0-1.0}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes/room.yaml"), []byte("version: 1\nname: room\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gameYAML := filepath.Join(dir, "game.yaml")

	calls := recordNSGo(t, nil)
	a, _, stderr := newTestApp(t)
	if code := run([]string{"release", dir}, a); code != 0 {
		t.Fatalf("release exit %d (stderr: %s)", code, stderr)
	}
	want := [][]string{{"-C", dir, "tool", "nsgo", "build", "-release", "-target", "web", "-output", filepath.FromSlash("build/release")}}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("release ran %q, want %q", *calls, want)
	}

	ed, err := newDemoEditor()
	if err != nil {
		t.Fatal(err)
	}
	if err := editorcmd.Open(ed, []string{gameYAML}); err != nil {
		t.Fatalf("editor: %v", err)
	}
	if ed.Project.Assets == nil || len(ed.Project.Assets.Atlases) != 1 || ed.Project.Export == nil {
		t.Fatalf("editor opened assets %+v and export %+v", ed.Project.Assets, ed.Project.Export)
	}
	if err := ed.EditProject("rename", func(f *project.File) { f.Window.Title = "Renamed" }); err != nil {
		t.Fatal(err)
	}
	if err := ed.SaveProject(); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(gameYAML)
	if err != nil {
		t.Fatal(err)
	}
	if f, err := project.Parse(saved); err != nil || f.Window.Title != "Renamed" || !reflect.DeepEqual(f.Assets, ed.Project.Assets) {
		t.Fatalf("the editor saved %s (%v)", saved, err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", gameYAML}, a); code != 0 {
		t.Fatalf("assets exit %d (stderr: %s)", code, stderr)
	}
	if got := stdout.String(); !strings.HasSuffix(got, "2 built, 0 up to date\n") {
		t.Fatalf("assets stdout = %q", got)
	}
}

// TestAssetsRereadsAnEditedSidecar holds issue #487's acceptance: changing a setting in the import settings sidecar beside an image changes the imported asset on the next game assets run.
func TestAssetsRereadsAnEditedSidecar(t *testing.T) {
	project := newAssetsProject(t)
	root := filepath.Dir(project)
	sidecar := filepath.Join(root, "art/ui/dot.png.import.yaml")
	frames := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, "assets/ui.json"))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, name := range []string{`"dot.png"`, `"dot_0.png"`, `"dot_1.png"`, `"dot_3.png"`} {
			if strings.Contains(string(data), name) {
				names = append(names, name)
			}
		}
		return strings.Join(names, " ")
	}
	runAssets := func(want string) {
		t.Helper()
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"assets", "-in", project}, a); code != 0 {
			t.Fatalf("exit %d (stderr: %s)", code, stderr)
		}
		if stdout.String() != want {
			t.Fatalf("stdout = %q, want %q", stdout, want)
		}
	}

	runAssets("built atlas assets/ui\nbuilt manifest gen/assets_gen.go\n2 built, 0 up to date\n")
	if got := frames(); got != `"dot.png"` {
		t.Fatalf("frames without a sidecar: %s", got)
	}
	if err := os.WriteFile(sidecar, []byte("version: 1\nimage:\n  slice: {width: 4, height: 4}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runAssets("built atlas assets/ui\nbuilt manifest gen/assets_gen.go\n2 built, 0 up to date\n")
	if got := frames(); got != `"dot_0.png" "dot_1.png" "dot_3.png"` {
		t.Fatalf("frames after slicing into 4x4 cells: %s", got)
	}
	if err := os.WriteFile(sidecar, []byte("version: 1\nimage:\n  slice: {width: 4, height: 4, count: 2}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runAssets("built atlas assets/ui\nbuilt manifest gen/assets_gen.go\n2 built, 0 up to date\n")
	if got := frames(); got != `"dot_0.png" "dot_1.png"` {
		t.Fatalf("frames after editing the count to 2: %s", got)
	}
	runAssets("0 built, 2 up to date\n")
}

func TestAssetsResourcesWritesToResourcesDirAndEmitsURIs(t *testing.T) {
	projectPath := newAssetsProject(t)
	root := filepath.Dir(projectPath)
	raw, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, append(raw, "    embed: true\n"...), 0o644); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath, "-resources"}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if want := "built atlas resources/ui\nbuilt manifest gen/assets_gen.go\n2 built, 0 up to date\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
	for _, p := range []string{"resources/ui.png", "resources/ui.json", "gen/assets_gen.go"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
	}
	manifestSrc, err := os.ReadFile(filepath.Join(root, "gen/assets_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(manifestSrc), "//go:embed") || !strings.Contains(string(manifestSrc), `"asset:ui.png"`) {
		t.Fatalf("unexpected manifest:\n%s", manifestSrc)
	}

	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath, "-resources", "-check"}, a); code != 0 {
		t.Fatalf("-resources -check exit %d (stderr: %s)", code, stderr)
	}
	if want := "2 up to date\n"; stdout.String() != want {
		t.Fatalf("-resources -check stdout = %q, want %q", stdout, want)
	}
}

func TestAssetsFontPrintsMissingGlyphWarning(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "fonts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "l10n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fonts/go.ttf"), goregular.TTF, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "l10n/zh-Hans.yaml"), []byte("version: 1\nlocale: zh-Hans\nstrings:\n  score: \"Score 得分：{score}\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(root, "game.yaml")
	cfg := assetsProjectHead + "assets:\n  fonts:\n    - in: fonts/go.ttf\n      out: assets/fonts/ui-zh.fnt\n      size: 16\n      charsFrom:\n        - l10n/zh-Hans.yaml\n"
	if err := os.WriteFile(projectPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "built font assets/fonts/ui-zh.fnt\n") {
		t.Fatalf("stdout = %q, want built font line", stdout)
	}
	if !strings.Contains(stderr.String(), "warning: font assets/fonts/ui-zh.fnt:") || !strings.Contains(stderr.String(), "得") {
		t.Fatalf("stderr = %q, want missing glyph warning for 得", stderr)
	}
}
func TestAssetsDataTablesDelegatesToProjectEditor(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data/drops.yaml"), []byte("version: 1\nrows: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gameYAML := filepath.Join(root, "game.yaml")
	cfg := assetsProjectHead + "assets:\n  dataTables:\n    - in: data\n      out: build/client/data\n      side: client\n"
	if err := os.WriteFile(gameYAML, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without a project editor command, game assets fails clearly.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", gameYAML}, a); code != 1 || !strings.Contains(stderr.String(), "dataTables targets require a project editor command") {
		t.Fatalf("without project editor: exit %d, stderr = %q", code, stderr.String())
	}

	// With cmd/editor importing editorcmd, game assets delegates with -assets and flags.
	if err := os.MkdirAll(filepath.Join(root, "cmd", "editor"), 0o755); err != nil {
		t.Fatal(err)
	}
	editorSrc := "package main\nimport \"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd\"\nfunc main() { editorcmd.Main(editorcmd.Options{}) }\n"
	if err := os.WriteFile(filepath.Join(root, "cmd", "editor", "main.go"), []byte(editorSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	var gotDir string
	var gotArgs []string
	a.goRun = func(d string, args []string, out, _ io.Writer) error {
		gotDir, gotArgs = d, args
		_, err := io.WriteString(out, "built datatable build/client/data\n1 built, 0 up to date\n")
		return err
	}
	if code := run([]string{"assets", "-in", gameYAML, "-check", "-resources"}, a); code != 0 {
		t.Fatalf("delegated exit %d (stderr: %s)", code, stderr.String())
	}
	wantArgs := []string{"run", "./cmd/editor", "-assets", gameYAML, "-assets-check", "-resources"}
	if gotDir != root || !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("goRun(%q, %q), want (%q, %q)", gotDir, gotArgs, root, wantArgs)
	}
	if !strings.Contains(stdout.String(), "built datatable build/client/data") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestAssetsPresetFiltersManifest(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"assets/levels/act1/intro.tmj",
		"assets/levels/act2/boss.tmj",
	} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	projectPath := filepath.Join(root, "game.yaml")
	cfg := assetsProjectHead + `export:
  presets:
    - name: steam-demo
      platform: macos
      exclude: [assets/levels/act2/**]
assets:
  manifest:
    in: assets
    out: gen/assets_gen.go
    package: genassets
    embed: true
`
	if err := os.WriteFile(projectPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath, "-preset", "steam-demo"}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	src, err := os.ReadFile(filepath.Join(root, "gen", "assets_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "levels/act1/intro.tmj") || strings.Contains(string(src), "act2") {
		t.Fatalf("unexpected filtered manifest:\n%s", src)
	}
}

func TestAssetsReportsPluginOwnedSources(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "art/sprites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Minimal valid PNG in atlas input so the atlas target builds cleanly.
	writeDot(t, filepath.Join(root, "art/sprites/hero.png"), color.NRGBA{R: 255, A: 255})
	// Plugin-owned source inside the atlas folder AND in a separate folder.
	if err := os.WriteFile(filepath.Join(root, "art/sprites/hero.skel.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "art/sprites/hero.skel.json.import.yaml"), []byte("version: 2\nplugin:\n  importer: skelkit.skeleton\n  settings:\n    scale: 0.5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scripts/intro.ink"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scripts/intro.ink.import.yaml"), []byte("version: 2\nplugin:\n  importer: inky.script\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(root, "game.yaml")
	cfg := assetsProjectHead + "assets:\n  atlases:\n    - name: sprites\n      in: art/sprites\n      out: assets/atlases\n"
	if err := os.WriteFile(projectPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	out := stdout.String()
	for _, want := range []string{
		"built atlas assets/atlases/sprites\n",
		"plugin skelkit.skeleton art/sprites/hero.skel.json\n",
		"plugin inky.script scripts/intro.ink\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("stdout =\n%s\nwant %q", out, want)
		}
	}
}

func TestAssetsWritesResourcesCreditsYAMLUnlessBeside(t *testing.T) {
	projectPath := newAssetsProject(t)
	root := filepath.Dir(projectPath)
	sidecar := "version: 2\ncredit:\n  author: Kenney\n  license: CC0-1.0\n  source: https://kenney.nl\n  notice: Public domain.\n"
	if err := os.WriteFile(filepath.Join(root, "art/ui/dot.png.import.yaml"), []byte(sidecar), 0o644); err != nil {
		t.Fatal(err)
	}

	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	resCredits := filepath.Join(root, "resources", "credits.yaml")
	raw, err := os.ReadFile(resCredits)
	if err != nil {
		t.Fatalf("expected resources/credits.yaml to be written: %v", err)
	}
	cf, err := gameui.ParseCreditsFile(raw)
	if err != nil {
		t.Fatalf("ParseCreditsFile: %v", err)
	}
	if cf.Title != "Test Game" || cf.AppVersion != "0.1.0" || len(cf.Entries) != 1 || cf.Entries[0].Name != "art/ui/dot.png" || cf.Entries[0].Author != "Kenney" || cf.Entries[0].License != "CC0-1.0" || cf.Entries[0].Source != "https://kenney.nl" || cf.Entries[0].Notice != "Public domain." {
		t.Fatalf("unexpected credits file: %+v", cf)
	}

	// Building with -resources writes resources/credits.yaml and keeps the generated manifest up to date for -check.
	if err := os.Remove(resCredits); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath, "-resources"}, a); code != 0 {
		t.Fatalf("-resources exit %d (stderr: %s)", code, stderr)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath, "-resources", "-check"}, a); code != 0 {
		t.Fatalf("-resources -check after build exit %d (stderr: %s)", code, stderr)
	}

	// With export.credits: beside, game assets leaves resources/credits.yaml unwritten.
	if err := os.Remove(resCredits); err != nil {
		t.Fatal(err)
	}
	besideCfg := assetsProjectHead + "export:\n  credits: beside\nassets:\n  atlases:\n    - name: ui\n      in: art/ui\n      out: assets\n  manifest:\n    in: assets\n    out: gen/assets_gen.go\n"
	if err := os.WriteFile(projectPath, []byte(besideCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "-in", projectPath}, a); code != 0 {
		t.Fatalf("beside exit %d (stderr: %s)", code, stderr)
	}
	if _, err := os.Stat(resCredits); !os.IsNotExist(err) {
		t.Fatalf("expected no resources/credits.yaml with export.credits: beside, stat err = %v", err)
	}
}
