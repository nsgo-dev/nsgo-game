package templateresidue_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/templateresidue"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestCheckReportsRulesDataNameWindowTitleReadmeAndCredits(t *testing.T) {
	tmplFiles := fstest.MapFS{
		project.FileName:           {Data: []byte("version: 2\nname: Sample Game\nid: dev.example.sample\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n  title: Sample Window\n")},
		"rules.go":                 {Data: []byte("package main\n")},
		"rules_test.go":            {Data: []byte("package main\n")},
		"main.go":                  {Data: []byte("package main\n")},
		"data/tune.yaml":           {Data: []byte("speed: 1\n")},
		"README.md":                {Data: []byte("# Sample Game\n")},
		"CREDITS.md":               {Data: []byte("# Credits\n")},
		".vscode/launch.json":      {Data: []byte("{}\n")},
		".github/workflows/ci.yml": {Data: []byte("name: CI\n")},
	}
	tmpls := []templateresidue.Template{
		{Name: "sample", Module: "github.com/nsgo-dev/nsgo-game/template/sample", Files: tmplFiles},
		{Name: "other", Module: "github.com/nsgo-dev/nsgo-game/template/other", Files: fstest.MapFS{}},
	}

	proj := fstest.MapFS{
		project.FileName:           {Data: []byte("version: 2\nname: Sample Game\nid: dev.example.mygame\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n  title: Sample Window\norigin:\n  kind: template\n  source: github.com/nsgo-dev/nsgo-game/template/sample\n  path: sample\n")},
		"rules.go":                 {Data: []byte("package main\n")},
		"rules_test.go":            {Data: []byte("package main\n")},
		"main.go":                  {Data: []byte("package main\n")},
		"data/tune.yaml":           {Data: []byte("speed: 1\n")},
		"README.md":                {Data: []byte("# Sample Game\n")},
		"CREDITS.md":               {Data: []byte("# Credits\n")},
		".vscode/launch.json":      {Data: []byte("{}\n")},
		".github/workflows/ci.yml": {Data: []byte("name: CI\n")},
	}

	got := templateresidue.Check(proj, tmpls)
	if len(got) != 5 {
		t.Fatalf("got %d warnings (%+v), want 5 (rules+data, name, window.title, README, CREDITS)", len(got), got)
	}
	if got[0].File != project.FileName || got[0].Line != 9 || !strings.Contains(got[0].Message, "2 rule and data files") || !strings.Contains(got[0].Message, "data/tune.yaml, rules.go") {
		t.Errorf("warning[0] = %+v", got[0])
	}
	if got[1].File != project.FileName || got[1].Line != 2 || !strings.Contains(got[1].Message, `name "Sample Game"`) {
		t.Errorf("warning[1] = %+v", got[1])
	}
	if got[2].File != project.FileName || got[2].Line != 8 || !strings.Contains(got[2].Message, `window title "Sample Window"`) {
		t.Errorf("warning[2] = %+v", got[2])
	}
	if got[3].File != "README.md" || got[3].Line != 0 || !strings.Contains(got[3].Message, "README.md") {
		t.Errorf("warning[3] = %+v", got[3])
	}
	if got[4].File != "CREDITS.md" || got[4].Line != 0 || !strings.Contains(got[4].Message, "CREDITS.md") {
		t.Errorf("warning[4] = %+v", got[4])
	}

	// origin.keep suppresses each named category.
	proj[project.FileName] = &fstest.MapFile{Data: []byte("version: 2\nname: Sample Game\nid: dev.example.mygame\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n  title: Sample Window\norigin:\n  kind: template\n  source: github.com/nsgo-dev/nsgo-game/template/sample\n  path: sample\n  keep: [rules, data, name, readme, credits]\n")}
	if afterKeep := templateresidue.Check(proj, tmpls); len(afterKeep) != 0 {
		t.Fatalf("with all categories kept, got %+v, want none", afterKeep)
	}

	// Conflicting source module and path produce no warnings.
	proj[project.FileName] = &fstest.MapFile{Data: []byte("version: 2\nname: Sample Game\nid: dev.example.mygame\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\norigin:\n  kind: template\n  source: github.com/nsgo-dev/nsgo-game/template/other\n  path: sample\n")}
	if conflict := templateresidue.Check(proj, tmpls); len(conflict) != 0 {
		t.Fatalf("conflicting origin got %+v, want none", conflict)
	}

	// A template without Files produces no warnings and never panics.
	noFiles := []templateresidue.Template{{Name: "sample", Module: "github.com/nsgo-dev/nsgo-game/template/sample"}}
	proj[project.FileName] = &fstest.MapFile{Data: []byte("version: 2\nname: Sample Game\nid: dev.example.mygame\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\norigin:\n  kind: template\n  source: github.com/nsgo-dev/nsgo-game/template/sample\n  path: sample\n")}
	if got := templateresidue.Check(proj, noFiles); len(got) != 0 {
		t.Fatalf("nil Files template got %+v, want none", got)
	}

	// Resolve matches by source alone when path is omitted.
	if resolved, ok := templateresidue.Resolve(&project.Origin{Kind: "template", Source: "github.com/nsgo-dev/nsgo-game/template/sample"}, tmpls); !ok || resolved.Name != "sample" {
		t.Fatalf("Resolve(source-only) = %+v, %v", resolved, ok)
	}

	// Kind excludes non-rule/non-data files.
	excluded := []string{"main.go", "foo_test.go", "go.mod.tmpl", "game.yaml", "nsgo.yaml", "game.index.yaml", "playtest.yaml", "brief.yaml", "template.yaml", "hud.touch.yaml", ".vscode/launch.json", ".github/workflows/ci.yml", "README.md"}
	for _, f := range excluded {
		if k := templateresidue.Kind(f); k != "" {
			t.Errorf("Kind(%q) = %q, want empty", f, k)
		}
	}
	if !slices.Equal([]string{templateresidue.Kind("rules.go"), templateresidue.Kind("data/level.yaml")}, []string{"rules", "data"}) {
		t.Errorf("Kind unexpected for rules.go / data/level.yaml")
	}
}
