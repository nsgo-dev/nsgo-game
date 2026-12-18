// Package templateresidue compares a project whose game.yaml records an origin of kind template against a bundled template and returns advisory warnings for files and metadata that are still unchanged.
package templateresidue

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
)

// Template describes one bundled project template that a project's origin may refer to.
type Template struct {
	// Name is the template's name (origin.path), such as "cards2d".
	Name string
	// Module is the template's Go module path (origin.source), such as "github.com/nsgo-dev/nsgo-game/template/cards2d".
	Module string
	// Files holds the template's files at its root; nil disables residue comparison for this template.
	Files fs.FS
}

// Resolve finds the template in templates that o names: by path, or by module when path is empty.
// When o.Source names a template's Module, any recorded o.Path must agree with that template's Name.
func Resolve(o *project.Origin, templates []Template) (Template, bool) {
	if o == nil || o.Kind != "template" {
		return Template{}, false
	}
	var byPath Template
	for _, t := range templates {
		if t.Module != "" && o.Source == t.Module {
			if o.Path != "" && o.Path != t.Name {
				return Template{}, false
			}
			return t, true
		}
		if t.Name != "" && o.Path == t.Name {
			byPath = t
		}
	}
	return byPath, byPath.Name != ""
}

// Kind returns the origin.keep category a template file counts toward ("rules" or "data"),
// or "" for a file the comparison leaves out: files game new renders from the project's name and module,
// project and build settings, the game brief, the template manifest, editor debug configuration under .vscode,
// CI workflows under .github, tests, playtest recordings and touch layouts.
func Kind(name string) string {
	base := path.Base(name)
	if strings.HasPrefix(name, ".vscode/") || strings.HasPrefix(name, ".github/") {
		return ""
	}
	switch {
	case strings.HasSuffix(base, ".tmpl"), base == "main.go", base == project.FileName, base == project.NSGoFileName, base == "game.index.yaml", base == "playtest.yaml", base == project.BriefFileName, base == templatemeta.File, strings.HasSuffix(base, ".touch.yaml"):
		return ""
	case strings.HasSuffix(base, ".go"):
		if strings.HasSuffix(base, "_test.go") {
			return ""
		}
		return "rules"
	}
	switch path.Ext(base) {
	case ".yaml", ".yml", ".json", ".csv", ".yarn":
		return "data"
	}
	return ""
}

// Check returns advisory warnings for a project in fsys whose game.yaml records an origin of kind template
// matching an entry in templates with non-nil Files: rule and data files still byte-identical to the template's,
// a name or window title still the template's, and a README.md or CREDITS.md still the template's.
// origin.keep leaves out the categories it names. A directory without a readable game.yaml, or with an origin
// of another kind or an unresolved or conflicting template, gets none.
func Check(fsys fs.FS, templates []Template) []assetcheck.Problem {
	if len(templates) == 0 {
		return nil
	}
	data, err := fs.ReadFile(fsys, project.FileName)
	if err != nil {
		return nil
	}
	f, err := project.Parse(data)
	if err != nil {
		return nil
	}
	t, ok := Resolve(f.Origin, templates)
	if !ok || t.Files == nil {
		return nil
	}
	keep := func(kind string) bool { return slices.Contains(f.Origin.Keep, kind) }
	same := func(name string) bool {
		want, err := fs.ReadFile(t.Files, name)
		if err != nil {
			return false
		}
		got, err := fs.ReadFile(fsys, name)
		return err == nil && bytes.Equal(got, want)
	}
	line := func(field string) int {
		l, _ := loaderr.FindField(data, field)
		return l
	}
	var out []assetcheck.Problem
	var unchanged []string
	_ = fs.WalkDir(t.Files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if kind := Kind(name); kind != "" && !keep(kind) && same(name) {
			unchanged = append(unchanged, name)
		}
		return nil
	})
	if len(unchanged) > 0 {
		word := "files"
		if len(unchanged) == 1 {
			word = "file"
		}
		out = append(out, assetcheck.Problem{
			File:    project.FileName,
			Line:    line("origin"),
			Message: fmt.Sprintf("%d rule and data %s still equal template %q: %s; change them, or add rules or data to origin.keep for a deliberate copy", len(unchanged), word, t.Name, strings.Join(unchanged, ", ")),
		})
	}
	if !keep("name") {
		if tmplData, err := fs.ReadFile(t.Files, project.FileName); err == nil {
			if tmpl, err := project.Parse(tmplData); err == nil {
				if f.Name == tmpl.Name {
					out = append(out, assetcheck.Problem{
						File:    project.FileName,
						Line:    line("name"),
						Message: fmt.Sprintf("name %q is still template %q's; name the game, or add name to origin.keep", f.Name, t.Name),
					})
				}
				if tmpl.Window.Title != "" && f.Window.Title == tmpl.Window.Title {
					out = append(out, assetcheck.Problem{
						File:    project.FileName,
						Line:    line("window.title"),
						Message: fmt.Sprintf("window title %q is still template %q's; retitle the window, or add name to origin.keep", f.Window.Title, t.Name),
					})
				}
			}
		}
	}
	for _, doc := range []struct{ file, kind string }{{"README.md", "readme"}, {"CREDITS.md", "credits"}} {
		if !keep(doc.kind) && same(doc.file) {
			out = append(out, assetcheck.Problem{
				File:    doc.file,
				Message: fmt.Sprintf("%s is still template %q's; rewrite it for this game, or add %s to origin.keep", doc.file, t.Name, doc.kind),
			})
		}
	}
	return out
}
