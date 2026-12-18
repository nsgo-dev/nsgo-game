package gamecli

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// newTemplateProject writes template tmplName into a new directory as game new renders it, named name, with an origin naming the template appended to its game.yaml, and returns the directory.
func newTemplateProject(t *testing.T, tmplName, name string) string {
	t.Helper()
	tmpl, ok := originTemplate(&project.Origin{Kind: "template", Path: tmplName})
	if !ok {
		t.Fatalf("no template %q", tmplName)
	}
	dir := filepath.Join(t.TempDir(), "game")
	data, err := projectData(dir, name, "example.com/game")
	if err != nil {
		t.Fatal(err)
	}
	files, err := renderProject(tmpl.files, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeProject(dir, files); err != nil {
		t.Fatal(err)
	}
	gameYAML := filepath.Join(dir, project.FileName)
	b, err := os.ReadFile(gameYAML)
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, []byte("origin: {kind: template, source: "+tmpl.module+", path: "+tmplName+"}\n")...)
	if err := os.WriteFile(gameYAML, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCheckWarnsAboutTemplateResidueWithoutFailing(t *testing.T) {
	dir := newTemplateProject(t, "cards2d", "Suit Ladders")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("exit %d, want 0 (stderr: %s)", code, stderr)
	}
	gameYAML := filepath.Join(dir, project.FileName)
	b, err := os.ReadFile(gameYAML)
	if err != nil {
		t.Fatal(err)
	}
	originLine, _ := loaderr.FindField(b, "origin")
	nameLine, _ := loaderr.FindField(b, "name")
	ruleAndDataFiles := []string{
		"board.yaml", "game.go", "hud.go", "notice.go", "project.go", "render.go", "rules.go",
		"rules.yaml", "save.go", "settings.go", "store/capture.yaml", "strings/en.yaml", "strings/zh.yaml", "table.go",
	}
	want := []string{
		gameYAML + ":" + strconv.Itoa(originLine) + ": warning: " + strconv.Itoa(len(ruleAndDataFiles)) + ` rule and data files still equal template "cards2d": ` + strings.Join(ruleAndDataFiles, ", ") + "; change them, or add rules or data to origin.keep for a deliberate copy",
		gameYAML + ":" + strconv.Itoa(nameLine) + `: warning: name "Suit Ladders" is still template "cards2d"'s; name the game, or add name to origin.keep`,
		filepath.Join(dir, "README.md") + `: warning: README.md is still template "cards2d"'s; rewrite it for this game, or add readme to origin.keep`,
		filepath.Join(dir, "CREDITS.md") + `: warning: CREDITS.md is still template "cards2d"'s; rewrite it for this game, or add credits to origin.keep`,
		skippedTablesNote,
	}
	if got := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n"); !slices.Equal(got, want) {
		t.Fatalf("stderr =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.HasSuffix(stdout.String(), ": no problems, 4 template residue warnings\n") {
		t.Fatalf("stdout = %q, want the summary to count 4 warnings", stdout)
	}

	// Editing every rule and data file, renaming the game and rewriting the README and CREDITS clears every warning.
	for _, name := range ruleAndDataFiles {
		comment := "// edited\n"
		if filepath.Ext(name) == ".yaml" {
			comment = "# edited\n"
		}
		appendFile(t, filepath.Join(dir, name), comment)
	}
	for _, name := range []string{project.FileName, project.NSGoFileName} {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(b), "name: Suit Ladders", "name: Card Night", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Card Night\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CREDITS.md"), []byte("# Credits\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("after edits: exit %d, want 0 (stderr: %s)", code, stderr)
	}
	if stderr.String() != skippedTablesNote+"\n" || strings.Contains(stdout.String(), "warning") {
		t.Fatalf("after edits: stdout %q, stderr %q, want no warnings", stdout, stderr)
	}
}

func TestTemplateResidueKeepAndOtherOrigins(t *testing.T) {
	tmpl, ok := originTemplate(&project.Origin{Kind: "template", Path: "shmup2d"})
	if !ok {
		t.Fatal("no template shmup2d")
	}
	read := func(name string) []byte {
		b, err := fs.ReadFile(tmpl.files, name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	gameYAML := func(origin string) []byte {
		return []byte("version: 2\nname: Shmup Game\nid: dev.example.bulletgarden\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\norigin: " + origin + "\n")
	}
	files := fstest.MapFS{
		"README.md":       {Data: read("README.md")},
		"CREDITS.md":      {Data: read("CREDITS.md")},
		"data/stage.yaml": {Data: read("data/stage.yaml")},
	}
	messages := func(fsys fstest.MapFS) []string {
		var out []string
		for _, p := range templateResidue(fsys) {
			out = append(out, p.File+": "+p.Message)
		}
		return out
	}

	files[project.FileName] = &fstest.MapFile{Data: gameYAML("{kind: template, source: " + tmpl.module + ", path: shmup2d}")}
	baseline := messages(files)
	if len(baseline) != 4 || !strings.Contains(baseline[0], "1 rule and data file still equal") || !strings.Contains(baseline[0], "data/stage.yaml") || !strings.Contains(baseline[1], `name "Shmup Game"`) || !strings.HasPrefix(baseline[2], "README.md: ") || !strings.HasPrefix(baseline[3], "CREDITS.md: ") {
		t.Fatalf("warnings = %q, want data, name, README and CREDITS", baseline)
	}

	files[project.FileName] = &fstest.MapFile{Data: gameYAML("{kind: template, source: " + tmpl.module + ", keep: [data, readme, credits]}")}
	if got := messages(files); len(got) != 1 || !strings.Contains(got[0], `name "Shmup Game"`) {
		t.Fatalf("with origin.keep and the template named by its module: warnings = %q, want only name", got)
	}

	// Keeping only name leaves file and documentation checks active.
	files[project.FileName] = &fstest.MapFile{Data: gameYAML("{kind: template, source: " + tmpl.module + ", path: shmup2d, keep: [name]}")}
	if got := messages(files); len(got) != 3 || !strings.Contains(got[0], "1 rule and data file still equal") || !strings.HasPrefix(got[1], "README.md: ") || !strings.HasPrefix(got[2], "CREDITS.md: ") {
		t.Fatalf("with origin.keep name: warnings = %q, want file, README and credits warnings without a name warning", got)
	}

	for _, origin := range []string{
		"{kind: template, source: " + tmpl.module + "}",
		"{kind: template, source: github.com/nsgo-dev/nsgo-game, path: shmup2d}",
	} {
		files[project.FileName] = &fstest.MapFile{Data: gameYAML(origin)}
		if got := messages(files); !slices.Equal(got, baseline) {
			t.Fatalf("origin %s: warnings = %q, want %q", origin, got, baseline)
		}
	}
	files[project.FileName] = &fstest.MapFile{Data: gameYAML("{kind: template, source: " + tmpl.module + ", path: unknown}")}
	if got := messages(files); len(got) != 0 {
		t.Fatalf("template origin with mismatched path: warnings = %q, want none", got)
	}

	for _, origin := range []string{
		"{kind: directory, source: ../other}",
		"{kind: template, source: example.com/elsewhere, path: unknown}",
		"{kind: template, source: github.com/nsgo-dev/nsgo-game/template/cards2d, path: shmup2d}",
		"{kind: template, source: github.com/nsgo-dev/nsgo-game/template/visualnovel, path: shmup2d}",
	} {
		files[project.FileName] = &fstest.MapFile{Data: gameYAML(origin)}
		if got := messages(files); len(got) != 0 {
			t.Fatalf("origin %s: warnings = %q, want none", origin, got)
		}
	}
}

func TestOriginRefusesUnknownKeepWithItsLine(t *testing.T) {
	_, err := project.Parse([]byte("version: 2\nname: Game\nid: dev.example.game\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\norigin:\n  kind: template\n  source: github.com/nsgo-dev/nsgo-game/template\n  keep: [readme, wat]\n"))
	var le *loaderr.Error
	if !errors.As(err, &le) {
		t.Fatalf("err = %v, want a *loaderr.Error", err)
	}
	if le.Line != 9 || !strings.Contains(le.Problem, `"wat"`) {
		t.Fatalf("err = %+v, want line 9 naming wat", le)
	}
}

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestGameNewTemplateResidueAppearsInEditorMCPGameCheck(t *testing.T) {
	stubGo(t, nil)
	dir := filepath.Join(t.TempDir(), "suit-ladders")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"new", "-template", "cards2d", "-name", "Suit Ladders", dir}, a); code != 0 {
		t.Fatalf("game new exit %d (stdout: %s, stderr: %s)", code, stdout, stderr)
	}

	ed, err := editorcmd.New(editorcmd.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ed.WaitForProblems()
		_ = ed.Close()
	})
	configureEditorStartScreen(ed, a)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	srv := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = srv.Close() })
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: editormcp.ToolGameCheck, Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("game_check failed: %+v", res.Content)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got editormcp.Check
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Problems) != 4 {
		t.Fatalf("game_check problems = %+v, want 4 template residue warnings", got.Problems)
	}
	var hasRulesData, hasName, hasReadme, hasCredits bool
	for _, p := range got.Problems {
		if p.Severity != "warning" || !strings.HasPrefix(p.Message, "warning: ") {
			t.Errorf("problem %+v missing warning severity/prefix", p)
		}
		switch {
		case p.File == project.FileName && strings.Contains(p.Message, `rule and data files still equal template "cards2d"`):
			hasRulesData = true
			if p.Line <= 0 {
				t.Errorf("rules/data warning missing line: %+v", p)
			}
		case p.File == project.FileName && strings.Contains(p.Message, `name "Suit Ladders" is still template "cards2d"'s`):
			hasName = true
			if p.Line <= 0 {
				t.Errorf("name warning missing line: %+v", p)
			}
		case p.File == "README.md" && strings.Contains(p.Message, `README.md is still template "cards2d"'s`):
			hasReadme = true
		case p.File == "CREDITS.md" && strings.Contains(p.Message, `CREDITS.md is still template "cards2d"'s`):
			hasCredits = true
		}
	}
	if !hasRulesData || !hasName || !hasReadme || !hasCredits {
		t.Fatalf("missing expected warnings (rulesData=%v name=%v readme=%v credits=%v): %+v", hasRulesData, hasName, hasReadme, hasCredits, got.Problems)
	}
}
