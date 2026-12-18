package gamecli

import (
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/nsgo-dev/nsgo-game/internal/templateresidue"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// residueTemplates returns the embedded project templates in the form internal/templateresidue expects.
func residueTemplates() []templateresidue.Template {
	out := make([]templateresidue.Template, len(projectTemplates))
	for i, t := range projectTemplates {
		out[i] = templateresidue.Template{Name: t.name, Module: t.module, Files: t.files}
	}
	return out
}

// originTemplate resolves an origin by path, or by module when the path is empty.
// When Source names an embedded template's module, any path must agree.
func originTemplate(o *project.Origin) (projectTemplate, bool) {
	resolved, ok := templateresidue.Resolve(o, residueTemplates())
	if !ok {
		return projectTemplate{}, false
	}
	for _, t := range projectTemplates {
		if t.name == resolved.Name {
			return t, true
		}
	}
	return projectTemplate{}, false
}

// printTemplateResidue prints each of warnings to standard error as "file:line: warning: message", with the file named from the working directory as game check names a problem's.
func printTemplateResidue(a *app, dir string, warnings []assetcheck.Problem) {
	for _, w := range warnings {
		w.File = filepath.Join(dir, filepath.FromSlash(w.File))
		fmt.Fprintln(a.stderr, w.Location()+": warning: "+w.Message)
	}
}

// templateResidue returns advisory warnings for a project whose game.yaml records an origin of kind template that this CLI embeds: the rule and data files still byte-identical to the template's, a name or window title still the template's, and a README.md or CREDITS.md still the template's. origin.keep leaves out the categories it names. A directory without a readable game.yaml, or with an origin of another kind, gets none.
func templateResidue(fsys fs.FS) []assetcheck.Problem {
	return templateresidue.Check(fsys, residueTemplates())
}
