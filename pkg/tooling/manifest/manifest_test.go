package manifest_test

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/manifest"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanDeterminismClassificationAndCollisions(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		"hero.png",
		"hero.jpg",
		"jump.wav",
		"music/theme.m4a",
		"maps/level_1.tmj",
		"data/sprites.json",
		"ui/2x/play-btn.png",
		"a-b.txt",
		"a_b.txt",
		".DS_Store",
		".hidden/secret.png",
		"hero.png.import.yaml",
	}
	for _, f := range files {
		writeTestFile(t, filepath.Join(dir, filepath.FromSlash(f)), "x")
	}

	entries, err := manifest.Scan(dir, manifest.DefaultOptions())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	// 9 visible files; dotfiles, dotdirs and import settings sidecars are skipped.
	if len(entries) != 9 {
		t.Fatalf("got %d entries, want 9: %+v", len(entries), entries)
	}

	byPath := make(map[string]manifest.Entry, len(entries))
	for i, e := range entries {
		if i > 0 && entries[i-1].Path >= e.Path {
			t.Errorf("entries not sorted: %q >= %q", entries[i-1].Path, e.Path)
		}
		if !token.IsIdentifier(e.Ident) || token.IsKeyword(e.Ident) {
			t.Errorf("invalid Go identifier %q for %q", e.Ident, e.Path)
		}
		byPath[e.Path] = e
	}

	wants := map[string]struct {
		ident string
		kind  manifest.Kind
		uri   string
	}{
		"hero.jpg":           {"ImageHeroJpg", manifest.KindImage, "asset:hero.jpg"},
		"hero.png":           {"ImageHeroPng", manifest.KindImage, "asset:hero.png"},
		"jump.wav":           {"SoundJump", manifest.KindAudio, "asset:jump.wav"},
		"music/theme.m4a":    {"SoundMusicTheme", manifest.KindAudio, "asset:music/theme.m4a"},
		"maps/level_1.tmj":   {"MapMapsLevel1", manifest.KindMap, "asset:maps/level_1.tmj"},
		"data/sprites.json":  {"AssetDataSprites", manifest.KindOther, "asset:data/sprites.json"},
		"ui/2x/play-btn.png": {"ImageUi2xPlayBtn", manifest.KindImage, "asset:ui/2x/play-btn.png"},
		"a-b.txt":            {"AssetABTxt", manifest.KindOther, "asset:a-b.txt"},
		"a_b.txt":            {"AssetABTxt2", manifest.KindOther, "asset:a_b.txt"},
	}
	for p, want := range wants {
		got, ok := byPath[p]
		if !ok {
			t.Fatalf("missing entry %q", p)
		}
		if got.Ident != want.ident || got.Kind != want.kind || got.URI != want.uri || got.Size != 1 {
			t.Errorf("entry %q = %+v, want ident=%q kind=%v uri=%q size=1", p, got, want.ident, want.kind, want.uri)
		}
	}
}

func TestGenerateParsesAndIsFormatted(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		opts  manifest.Options
	}{
		{
			name:  "empty",
			files: nil,
			opts:  manifest.DefaultOptions(),
		},
		{
			name:  "image only",
			files: []string{"hero.png"},
			opts:  manifest.DefaultOptions(),
		},
		{
			name:  "audio only",
			files: []string{"jump.wav"},
			opts:  manifest.DefaultOptions(),
		},
		{
			name:  "data only",
			files: []string{"level1.tmj", "atlas.json"},
			opts:  manifest.DefaultOptions(),
		},
		{
			name:  "mixed custom pkg",
			files: []string{"hero.png", "jump.wav", "level1.tmj", "atlas.json"},
			opts:  manifest.Options{Package: "gameassets", Prefix: "asset:"},
		},
		{
			name:  "embed mode",
			files: []string{"hero.png", "jump.wav", "level1.tmj", "atlas.json"},
			opts:  manifest.Options{Package: "assets", Embed: true, EmbedDir: "files"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range tc.files {
				writeTestFile(t, filepath.Join(dir, filepath.FromSlash(f)), "data")
			}
			src, err := manifest.Generate(dir, tc.opts)
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "manifest_gen.go", src, parser.ParseComments)
			if err != nil {
				t.Fatalf("parser.ParseFile failed: %v\n%s", err, src)
			}
			wantPkg := tc.opts.Package
			if wantPkg == "" {
				wantPkg = "assets"
			}
			if file.Name.Name != wantPkg {
				t.Errorf("package = %q, want %q", file.Name.Name, wantPkg)
			}
			reformatted, err := format.Source(src)
			if err != nil {
				t.Fatalf("format.Source: %v", err)
			}
			if !bytes.Equal(src, reformatted) {
				t.Errorf("generated output is not gofmt-formatted:\ngot:\n%s\nwant:\n%s", src, reformatted)
			}
		})
	}
}

func prepareTestModule(t *testing.T) string {
	t.Helper()
	goMod, err := os.ReadFile(filepath.Join("..", "..", "..", "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	goSum, err := os.ReadFile(filepath.Join("..", "..", "..", "go.sum"))
	if err != nil {
		t.Fatalf("read go.sum: %v", err)
	}

	root := t.TempDir()
	var lines []string
	inToolBlock := false
	for _, line := range strings.Split(string(goMod), "\n") {
		trimmed := strings.TrimSpace(line)
		// The tool directives, single lines or a block, can name packages of the module being renamed, so they are left out.
		switch {
		case inToolBlock:
			inToolBlock = trimmed != ")"
			continue
		case trimmed == "tool (":
			inToolBlock = true
			continue
		case strings.HasPrefix(trimmed, "tool "):
			continue
		case strings.HasPrefix(trimmed, "module "):
			lines = append(lines, "module example.com/manifestcheck")
			continue
		}
		lines = append(lines, line)
	}
	writeTestFile(t, filepath.Join(root, "go.mod"), strings.Join(lines, "\n"))
	writeTestFile(t, filepath.Join(root, "go.sum"), string(goSum))
	return root
}

func runGoCmd(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(slices.Clone(os.Environ()), "GOWORK=off", "GOPROXY=off")
	return cmd.CombinedOutput()
}

func TestGeneratedManifestCompilesAndFailsWhenAssetRemoved(t *testing.T) {
	prepareModule := prepareTestModule
	goBuild := func(dir string) ([]byte, error) {
		return runGoCmd(dir, "build", "./...")
	}

	t.Run("uri mode compile check and removal failure", func(t *testing.T) {
		root := prepareModule(t)
		assetsDir := filepath.Join(root, "assets")
		writeTestFile(t, filepath.Join(assetsDir, "hero.png"), "png-bytes")
		writeTestFile(t, filepath.Join(assetsDir, "jump.wav"), "wav-bytes")
		writeTestFile(t, filepath.Join(assetsDir, "level1.tmj"), `{"type":"map"}`)
		writeTestFile(t, filepath.Join(assetsDir, "sprites.json"), `{"frames":{}}`)

		outFile := filepath.Join(root, "genassets", "manifest_gen.go")
		opts := manifest.DefaultOptions()
		opts.Package = "genassets"
		if err := manifest.WriteFile(assetsDir, outFile, opts); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		consumer := `package main

import (
	"example.com/manifestcheck/genassets"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	_ core.ImageSource = genassets.ImageHero
	_ audio.Source     = genassets.SoundJump
	_ string           = genassets.MapLevel1
	_ string           = genassets.AssetSprites
	_ []string         = genassets.All
	_ map[string]int64 = genassets.Sizes
)

func main() {}
`
		writeTestFile(t, filepath.Join(root, "main.go"), consumer)

		if out, err := goBuild(root); err != nil {
			t.Fatalf("go build failed with all assets present: %v\n%s", err, out)
		}

		// Remove jump.wav and regenerate the manifest: consumer must fail to compile.
		if err := os.Remove(filepath.Join(assetsDir, "jump.wav")); err != nil {
			t.Fatal(err)
		}
		if err := manifest.WriteFile(assetsDir, outFile, opts); err != nil {
			t.Fatalf("regenerate WriteFile: %v", err)
		}
		out, err := goBuild(root)
		if err == nil {
			t.Fatalf("expected go build to fail after removing jump.wav, but it succeeded")
		}
		if !strings.Contains(string(out), "SoundJump") {
			t.Fatalf("expected compile error mentioning SoundJump, got:\n%s", out)
		}
	})

	t.Run("embed mode compile check and removal failure", func(t *testing.T) {
		root := prepareModule(t)
		assetsDir := filepath.Join(root, "assets")
		writeTestFile(t, filepath.Join(assetsDir, "hero.png"), "png-bytes")
		writeTestFile(t, filepath.Join(assetsDir, "jump.wav"), "wav-bytes")
		writeTestFile(t, filepath.Join(assetsDir, "level1.tmj"), `{"type":"map"}`)

		outFile := filepath.Join(assetsDir, "manifest_gen.go")
		opts := manifest.Options{Package: "assets", Embed: true}
		if err := manifest.WriteFile(assetsDir, outFile, opts); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		// Regenerating inside the same directory must ignore manifest_gen.go and remain byte-identical.
		first, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		second, err := manifest.Generate(assetsDir, opts)
		if err != nil {
			t.Fatalf("second Generate: %v", err)
		}
		if !bytes.Equal(first, second) {
			t.Fatalf("regenerating inside assets dir was not idempotent:\nfirst:\n%s\nsecond:\n%s", first, second)
		}

		consumer := `package main

import (
	"example.com/manifestcheck/assets"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	_ core.ImageSource = assets.ImageHero
	_ audio.Source     = assets.SoundJump
	_ []byte           = assets.MapLevel1
	_ []string         = assets.All
	_ map[string]int64 = assets.Sizes
)

func main() {}
`
		writeTestFile(t, filepath.Join(root, "main.go"), consumer)

		if out, err := goBuild(root); err != nil {
			t.Fatalf("go build failed in embed mode: %v\n%s", err, out)
		}

		// Removing an embedded asset fails the build immediately.
		if err := os.Remove(filepath.Join(assetsDir, "hero.png")); err != nil {
			t.Fatal(err)
		}
		if _, err := goBuild(root); err == nil {
			t.Fatalf("expected go build to fail after deleting embedded hero.png")
		}
	})
}

func TestVerify(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "hero.png"), "png")
	writeTestFile(t, filepath.Join(dir, "sfx", "jump.wav"), "wav")

	if err := manifest.Verify(dir, []string{"asset:hero.png", "sfx/jump.wav"}); err != nil {
		t.Fatalf("Verify valid refs: %v", err)
	}
	if err := manifest.Verify(dir, nil); err != nil {
		t.Fatalf("Verify empty refs: %v", err)
	}

	err := manifest.Verify(dir, []string{"asset:hero.png", "asset:missing.png", "sfx/gone.wav"})
	if err == nil || !strings.Contains(err.Error(), "missing.png") || !strings.Contains(err.Error(), "gone.wav") {
		t.Fatalf("Verify missing refs err = %v, want both missing files reported", err)
	}

	for _, bad := range []string{"", "asset:", "../escape.png", "asset:../escape.png", "/etc/passwd", "sfx"} {
		if err := manifest.Verify(dir, []string{bad}); err == nil {
			t.Errorf("Verify(%q) succeeded, want error", bad)
		}
	}
}

func TestManifestSizesAreRecordedDeterministically(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "small.txt"), "hi")
	writeTestFile(t, filepath.Join(dir, "big.bin"), strings.Repeat("a", 4096))
	writeTestFile(t, filepath.Join(dir, "empty.dat"), "")

	entries, err := manifest.Scan(dir, manifest.DefaultOptions())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	gotSizes := map[string]int64{}
	for _, e := range entries {
		gotSizes[e.URI] = e.Size
	}
	wantSizes := map[string]int64{
		"asset:small.txt": 2,
		"asset:big.bin":   4096,
		"asset:empty.dat": 0,
	}
	for uri, want := range wantSizes {
		if gotSizes[uri] != want {
			t.Errorf("size[%q] = %d, want %d", uri, gotSizes[uri], want)
		}
	}

	src1, err := manifest.Generate(dir, manifest.DefaultOptions())
	if err != nil {
		t.Fatalf("Generate 1: %v", err)
	}
	src2, err := manifest.Generate(dir, manifest.DefaultOptions())
	if err != nil {
		t.Fatalf("Generate 2: %v", err)
	}
	if !bytes.Equal(src1, src2) {
		t.Fatalf("Generate was not deterministic")
	}
	for _, want := range []string{
		`"asset:big.bin":`,
		`4096,`,
		`"asset:empty.dat":`,
		`0,`,
		`"asset:small.txt":`,
		`2,`,
	} {
		if !strings.Contains(string(src1), want) {
			t.Errorf("generated manifest missing %q:\n%s", want, src1)
		}
	}
}

func TestManifestErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := manifest.Generate(dir, manifest.Options{Package: "123bad"}); err == nil {
		t.Error("expected error for invalid package name")
	}
	if _, err := manifest.Generate(dir, manifest.Options{Package: "func"}); err == nil {
		t.Error("expected error for Go keyword package name")
	}
	if _, err := manifest.Generate(dir, manifest.Options{Embed: true, EmbedDir: "../outside"}); err == nil {
		t.Error("expected error for escaping EmbedDir")
	}
	if _, err := manifest.Scan(filepath.Join(dir, "nonexistent"), manifest.DefaultOptions()); err == nil {
		t.Error("expected error for nonexistent directory")
	}
}

func TestEmbedGlobMetacharactersCompileAndMatchExactBytes(t *testing.T) {
	t.Run("brackets beside plain siblings", func(t *testing.T) {
		root := prepareTestModule(t)
		assetsDir := filepath.Join(root, "assets")
		files := map[string]string{
			"hero[1].txt":        "bracket-1",
			"hero1.txt":          "plain-1",
			"hero[a-z].txt":      "range-az",
			"heroa.txt":          "plain-a",
			"only[1].txt":        "only-bracket",
			"open[.txt":          "open-bracket",
			"close].txt":         "close-bracket",
			"empty[].txt":        "empty-brackets",
			"neg[^1].txt":        "negated-bracket",
			"dir[0]/tile[1].txt": "nested-bracket",
			"dir0/tile1.txt":     "nested-plain",
			"space [1].txt":      "space-bracket",
			"space 1.txt":        "space-plain",
			"hero[1].png":        "png-bracket",
			"hero1.png":          "png-plain",
		}
		for rel, content := range files {
			writeTestFile(t, filepath.Join(assetsDir, filepath.FromSlash(rel)), content)
		}

		opts := manifest.Options{Package: "assets", Embed: true}
		entries, err := manifest.Scan(assetsDir, opts)
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		if len(entries) != len(files) {
			t.Fatalf("got %d entries, want %d", len(entries), len(files))
		}
		outFile := filepath.Join(assetsDir, "manifest_gen.go")
		if err := manifest.WriteFile(assetsDir, outFile, opts); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		var checks strings.Builder
		for _, e := range entries {
			want, ok := files[e.Path]
			if !ok {
				t.Fatalf("unexpected entry %q", e.Path)
			}
			expr := "assets." + e.Ident
			if e.Kind == manifest.KindImage || e.Kind == manifest.KindAudio {
				expr += ".Data"
			}
			fmt.Fprintf(&checks, "\tcheck(%q, %s, %q)\n", e.Path, expr, want)
		}

		consumer := fmt.Sprintf(`package main

import (
	"fmt"
	"os"

	"example.com/manifestcheck/assets"
)

func check(name string, got []byte, want string) {
	if string(got) != want {
		fmt.Fprintf(os.Stderr, "%%s: got %%q, want %%q\n", name, string(got), want)
		os.Exit(1)
	}
}

func main() {
%s}
`, checks.String())
		writeTestFile(t, filepath.Join(root, "main.go"), consumer)

		if out, err := runGoCmd(root, "run", "."); err != nil {
			t.Fatalf("go run failed: %v\n%s", err, out)
		}
	})

	t.Run("embed dir with brackets beside plain dir", func(t *testing.T) {
		root := prepareTestModule(t)
		writeTestFile(t, filepath.Join(root, "pkg", "files1", "hero2.txt"), "wrong-dir-plain")
		writeTestFile(t, filepath.Join(root, "pkg", "files[1]", "hero[2].txt"), "right-dir-bracket")
		writeTestFile(t, filepath.Join(root, "pkg", "files[1]", "hero2.txt"), "right-dir-plain")

		assetsDir := filepath.Join(root, "pkg", "files[1]")
		opts := manifest.Options{Package: "pkg", Embed: true, EmbedDir: "files[1]"}
		entries, err := manifest.Scan(assetsDir, opts)
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		outFile := filepath.Join(root, "pkg", "manifest_gen.go")
		if err := manifest.WriteFile(assetsDir, outFile, opts); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		wantByPath := map[string]string{
			"hero[2].txt": "right-dir-bracket",
			"hero2.txt":   "right-dir-plain",
		}
		var checks strings.Builder
		for _, e := range entries {
			fmt.Fprintf(&checks, "\tcheck(%q, pkg.%s, %q)\n", e.Path, e.Ident, wantByPath[e.Path])
		}

		consumer := fmt.Sprintf(`package main

import (
	"fmt"
	"os"

	"example.com/manifestcheck/pkg"
)

func check(name string, got []byte, want string) {
	if string(got) != want {
		fmt.Fprintf(os.Stderr, "%%s: got %%q, want %%q\n", name, string(got), want)
		os.Exit(1)
	}
}

func main() {
%s}
`, checks.String())
		writeTestFile(t, filepath.Join(root, "main.go"), consumer)

		if out, err := runGoCmd(root, "run", "."); err != nil {
			t.Fatalf("go run with EmbedDir failed: %v\n%s", err, out)
		}
	})
}

func TestScanEmbedRejectsUnembeddableNames(t *testing.T) {
	cases := []struct {
		name     string
		rel      string
		unixOnly bool
	}{
		{name: "star wildcard", rel: "c*d.txt", unixOnly: true},
		{name: "question wildcard", rel: "a?b.txt", unixOnly: true},
		{name: "nested star wildcard", rel: "sub/c*d.txt", unixOnly: true},
		{name: "colon", rel: "a:b.txt", unixOnly: true},
		{name: "double quote", rel: `a"b.txt`, unixOnly: true},
		{name: "single quote", rel: "a'b.txt"},
		{name: "semicolon", rel: "a;b.txt"},
		{name: "trailing dot", rel: "trailing.", unixOnly: true},
		{name: "windows reserved device", rel: "CON.txt", unixOnly: true},
		{name: "non-letter unicode emoji", rel: "icon🎮.png"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unixOnly && runtime.GOOS == "windows" {
				t.Skip("filesystem disallows filename on Windows")
			}
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, filepath.FromSlash(tc.rel)), "data")

			// URI mode still accepts the asset without error.
			if _, err := manifest.Scan(dir, manifest.DefaultOptions()); err != nil {
				t.Fatalf("Scan in URI mode failed for %q: %v", tc.rel, err)
			}

			// Embed mode must fail with an error naming the asset.
			embedOpts := manifest.Options{Package: "assets", Embed: true}
			wantQuoted := strconv.Quote(tc.rel)
			if _, err := manifest.Scan(dir, embedOpts); err == nil {
				t.Fatalf("Scan in Embed mode succeeded for %q, want error", tc.rel)
			} else if !strings.Contains(err.Error(), wantQuoted) {
				t.Errorf("Scan error = %q, want it to name %s", err.Error(), wantQuoted)
			}
			if _, err := manifest.Generate(dir, embedOpts); err == nil {
				t.Fatalf("Generate in Embed mode succeeded for %q, want error", tc.rel)
			} else if !strings.Contains(err.Error(), wantQuoted) {
				t.Errorf("Generate error = %q, want it to name %s", err.Error(), wantQuoted)
			}
		})
	}

	t.Run("invalid EmbedDir in Embed mode", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "hero.png"), "png")
		for _, badDir := range []string{"bad*dir", "a?b", "CON", ".git", "dir;1"} {
			opts := manifest.Options{Package: "assets", Embed: true, EmbedDir: badDir}
			if _, err := manifest.Scan(dir, opts); err == nil {
				t.Errorf("Scan with EmbedDir=%q succeeded, want error", badDir)
			} else if !strings.Contains(err.Error(), badDir) {
				t.Errorf("Scan error = %q, want it to name %q", err.Error(), badDir)
			}
		}
	})
}

// generatedConst returns the value of the string constant name declared in the generated source src.
func generatedConst(t *testing.T, src []byte, name string) (string, bool) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "manifest_gen.go", src, 0)
	if err != nil {
		t.Fatalf("generated source does not parse: %v\n%s", err, src)
	}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, id := range vs.Names {
				if id.Name != name {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok {
					t.Fatalf("%s is not a literal", name)
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				return v, true
			}
		}
	}
	return "", false
}

func TestGenerateEmbedsTheGroupsManifest(t *testing.T) {
	for _, tt := range []struct{ name, groups string }{
		{"raw literal", "# yaml-language-server: $schema=https://nsgo.games/schemas/assets-groups.v1.json\nversion: 1\ngroups:\n  - name: level1\n    include: [levels/1/**]\n    labels: [level1]\n"},
		{"backquote in a comment", "# the `level1` group\nversion: 1\ngroups:\n  - name: level1\n    include: [levels/1/*]\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "levels", "1", "map.tmj"), "{}")
			writeTestFile(t, filepath.Join(dir, "groups.yaml"), tt.groups)
			src, err := manifest.Generate(dir, manifest.DefaultOptions())
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := generatedConst(t, src, "GroupsYAML"); !ok || got != tt.groups {
				t.Fatalf("GroupsYAML = %q (declared %v), want the file unchanged", got, ok)
			}
			entries, err := manifest.Scan(dir, manifest.DefaultOptions())
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Path != "levels/1/map.tmj" {
				t.Fatalf("entries = %+v, want only the map: the groups manifest is not an asset", entries)
			}
		})
	}

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "hero.png"), "png")
	src, err := manifest.Generate(dir, manifest.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := generatedConst(t, src, "GroupsYAML"); ok {
		t.Fatal("a folder without groups.yaml declared GroupsYAML")
	}
}

func TestGenerateRefusesAGroupsGlobThatMatchesNoAsset(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "levels", "1", "map.tmj"), "{}")
	writeTestFile(t, filepath.Join(dir, "levels", "2", "map.tmj"), "{}")
	writeTestFile(t, filepath.Join(dir, "groups.yaml"), "version: 1\ngroups:\n  - name: level1\n    include: [levels/1/*]\n  - name: level3\n    include: [levels/3/*]\n")
	_, err := manifest.Generate(dir, manifest.DefaultOptions())
	if err == nil || !strings.Contains(err.Error(), `group "level3" include glob "levels/3/*" matches no built asset`) || !strings.Contains(err.Error(), "groups.yaml:6") {
		t.Fatalf("err = %v, want the level3 glob located at groups.yaml:6", err)
	}

	// A filter that drops level2's files makes its glob match nothing too, since the generated All list no longer holds them.
	writeTestFile(t, filepath.Join(dir, "groups.yaml"), "version: 1\ngroups:\n  - name: level1\n    include: [levels/1/*]\n  - name: level2\n    include: [levels/2/*]\n")
	if _, err := manifest.Generate(dir, manifest.DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	_, err = manifest.GenerateFilter(dir, manifest.DefaultOptions(), func(rel string) bool { return !strings.HasPrefix(rel, "levels/2/") })
	if err == nil || !strings.Contains(err.Error(), `group "level2"`) {
		t.Fatalf("filtered err = %v", err)
	}

	writeTestFile(t, filepath.Join(dir, "groups.yaml"), "version: 1\ngroups: []\n")
	if _, err := manifest.Generate(dir, manifest.DefaultOptions()); err == nil || !strings.Contains(err.Error(), "groups.yaml") {
		t.Fatalf("invalid manifest err = %v", err)
	}
}

func TestGenerateChecksTheGroupsManifestAgainstTheAddressesAllLists(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "ui", "button.png"), "png")
	opts := manifest.DefaultOptions()
	opts.Prefix = "asset:gfx/"
	// LoadGroupsFileURIs(f, All) sees asset:gfx/ui/button.png, so a glob written against the scanned folder would match nothing at run time.
	writeTestFile(t, filepath.Join(dir, "groups.yaml"), "version: 1\ngroups:\n  - name: ui\n    include: [ui/*.png]\n")
	if _, err := manifest.Generate(dir, opts); err == nil || !strings.Contains(err.Error(), `include glob "ui/*.png" matches no built asset`) {
		t.Fatalf("err = %v, want the glob checked against asset:gfx/ addresses", err)
	}
	writeTestFile(t, filepath.Join(dir, "groups.yaml"), "version: 1\ngroups:\n  - name: ui\n    include: [gfx/ui/*.png]\n")
	if _, err := manifest.Generate(dir, opts); err != nil {
		t.Fatal(err)
	}
	opts.Prefix = "https://cdn.example/"
	if _, err := manifest.Generate(dir, opts); err == nil || !strings.Contains(err.Error(), `"https://cdn.example/ui/button.png"`) {
		t.Fatalf("err = %v, want a refused non-asset: URI", err)
	}
}
