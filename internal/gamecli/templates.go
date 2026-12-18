package gamecli

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
)

// projectsFS holds the project templates game new offers, each under _templates/projects/<name> as a byte-for-byte copy of the template directory of its module in this repository, which TestTemplatesMatchTemplateModules keeps identical.
//
//go:embed all:_templates/projects
var projectsFS embed.FS

const (
	// templateRepo is the module path prefix of every module in this repository.
	templateRepo = "github.com/nsgo-dev/nsgo-game/"
	// templateModuleRoot is the module that publishes the default template, starter, from its template directory; every other template is the module templateModuleRoot/<name>, in the repository directory template/<name>.
	templateModuleRoot = templateRepo + "template"
)

// projectTemplate is a project game new can start from, published as well as a Go module template that nsgo init -template writes.
type projectTemplate struct {
	// name is what -template takes: lower-case letters, digits and -, starting with a letter.
	name string
	// summary is the one line game new -list prints for it.
	summary string
	// module is the Go module whose template directory nsgo init -template writes: templateModuleRoot for starter and templateModuleRoot/<name> for every other template.
	module string
	// files are the project's files: a file ending in .tmpl, nsgo.yaml and main.go are rendered with text/template and newData's fields, as nsgo init -template renders a template module's, and the rest are copied.
	files fs.FS
	// manifest is the template's template.yaml, which gives summary and what the Start Screen and templates_list show.
	manifest templatemeta.Manifest
	// cover is the PNG of the gallery cover the manifest declares, checked by templatemeta.ReadCover, or nil when it declares none.
	cover []byte
	// manifestErr is why template.yaml or the cover it declares could not be read, nil when it was; game new -list and the Start Screen leave such a template out and report it.
	manifestErr error
}

// newProjectTemplate registers the template called name, whose files game new embeds under _templates/projects/<name>. Its manifest and gallery cover are loaded lazily on first listing via ensureProjectTemplatesLoaded so CLI commands that never list templates avoid parsing 27 manifests and decoding 27 cover PNGs at package init time.
func newProjectTemplate(name, module string) projectTemplate {
	return projectTemplate{
		name:   name,
		module: module,
		files:  mustSub(projectsFS, "_templates/projects/"+name),
	}
}

var projectTemplatesLoadOnce sync.Once

// ensureProjectTemplatesLoaded populates manifest, summary, cover, and manifestErr for every registered entry of projectTemplates once on first demand.
func ensureProjectTemplatesLoaded() {
	projectTemplatesLoadOnce.Do(func() {
		for i := range projectTemplates {
			t := projectTemplates[i]
			projectTemplates[i] = loadProjectTemplate(t.name, t.module, t.files)
		}
	})
}

// loadProjectTemplate returns the template called name with its files in files, reading its summary and the rest of its description from the template.yaml there, and the gallery cover that manifest declares.
func loadProjectTemplate(name, module string, files fs.FS) projectTemplate {
	t := projectTemplate{name: name, module: module, files: files}
	raw, err := fs.ReadFile(files, templatemeta.File)
	if err == nil {
		t.manifest, err = templatemeta.Parse(raw)
		err = loaderr.WithFile(err, templatemeta.File)
	}
	if err == nil && t.manifest.ID != name {
		err = fmt.Errorf("%s: id is %q, want the template's name %q", templatemeta.File, t.manifest.ID, name)
	}
	if err == nil {
		t.cover, err = templatemeta.ReadCover(t.manifest, files)
	}
	if err != nil {
		t.manifestErr = fmt.Errorf("template %s: %w", name, err)
		return t
	}
	t.summary = t.manifest.SummaryFor("en")
	return t
}

// listedTemplates returns the templates of tmpls whose manifests load, and an error for each one whose manifest does not.
func listedTemplates(tmpls []projectTemplate) ([]projectTemplate, []error) {
	if len(tmpls) > 0 && len(projectTemplates) > 0 && &tmpls[0] == &projectTemplates[0] {
		ensureProjectTemplatesLoaded()
	}
	var ok []projectTemplate
	var problems []error
	for _, t := range tmpls {
		if t.manifestErr != nil {
			problems = append(problems, t.manifestErr)
			continue
		}
		ok = append(ok, t)
	}
	return ok, problems
}

// projectTemplates are the templates game new offers, the default first and the rest in the order game new -list prints them. Adding a template adds its module under template/<name>, its copy under _templates/projects/<name> and one entry here, as docs/public/en/templates.md describes; CI finds it from its directory.
var projectTemplates = []projectTemplate{
	newProjectTemplate("starter", templateModuleRoot),
	newProjectTemplate("action3d", templateModuleRoot+"/action3d"),
	newProjectTemplate("cards2d", templateModuleRoot+"/cards2d"),
	newProjectTemplate("coop2d", templateModuleRoot+"/coop2d"),
	newProjectTemplate("farm2d", templateModuleRoot+"/farm2d"),
	newProjectTemplate("fighting2d", templateModuleRoot+"/fighting2d"),
	newProjectTemplate("fps3d", templateModuleRoot+"/fps3d"),
	newProjectTemplate("idle", templateModuleRoot+"/idle"),
	newProjectTemplate("league2d", templateModuleRoot+"/league2d"),
	newProjectTemplate("match3", templateModuleRoot+"/match3"),
	newProjectTemplate("merge2d", templateModuleRoot+"/merge2d"),
	newProjectTemplate("metroidvania2d", templateModuleRoot+"/metroidvania2d"),
	newProjectTemplate("tap2d", templateModuleRoot+"/tap2d"),
	newProjectTemplate("physics2d", templateModuleRoot+"/physics2d"),
	newProjectTemplate("platformer2d", templateModuleRoot+"/platformer2d"),
	newProjectTemplate("puzzle2d", templateModuleRoot+"/puzzle2d"),
	newProjectTemplate("racing3d", templateModuleRoot+"/racing3d"),
	newProjectTemplate("rhythm", templateModuleRoot+"/rhythm"),
	newProjectTemplate("roguelike2d", templateModuleRoot+"/roguelike2d"),
	newProjectTemplate("rpg2d", templateModuleRoot+"/rpg2d"),
	newProjectTemplate("rts2d", templateModuleRoot+"/rts2d"),
	newProjectTemplate("shell2d", templateModuleRoot+"/shell2d"),
	newProjectTemplate("shmup2d", templateModuleRoot+"/shmup2d"),
	newProjectTemplate("survivors2d", templateModuleRoot+"/survivors2d"),
	newProjectTemplate("towerdefense2d", templateModuleRoot+"/towerdefense2d"),
	newProjectTemplate("versus2d", templateModuleRoot+"/versus2d"),
	newProjectTemplate("visualnovel", templateModuleRoot+"/visualnovel"),
}

// repoDir returns the slash-separated directory of this repository that holds t's files, the template directory of its module.
func (t projectTemplate) repoDir() string {
	return strings.TrimPrefix(t.module, templateRepo) + "/template"
}

// templateNames returns the names of projectTemplates, in order.
func templateNames() []string {
	names := make([]string, len(projectTemplates))
	for i, t := range projectTemplates {
		names[i] = t.name
	}
	return names
}

// writeTemplateList writes one line per template of tmpls to w, its name, the default (the first) marked, beside its summary, or with asJSON their manifests as one JSON array. A template whose manifest does not load is left out and reported on errw.
func writeTemplateList(w, errw io.Writer, tmpls []projectTemplate, asJSON bool) error {
	ok, problems := listedTemplates(tmpls)
	for _, err := range problems {
		fmt.Fprintf(errw, "game new: %v\n", err)
	}
	if asJSON {
		manifests := make([]templatemeta.Manifest, len(ok))
		for i, t := range ok {
			manifests[i] = t.manifest
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(manifests)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, t := range ok {
		name := t.name
		if len(tmpls) > 0 && t.name == tmpls[0].name {
			name += " (default)"
		}
		fmt.Fprintf(tw, "%s\t%s\n", name, t.summary)
	}
	return tw.Flush()
}

// mustSub returns the subtree of fsys at dir, which is embedded and so always there.
func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

// templateMinGoVersion returns the highest `go` directive version required across all
// embedded project templates' go.mod.tmpl (or go.mod) files, falling back to gotoolchain.DefaultMinVersion.
func templateMinGoVersion() string {
	var versions []string
	for _, t := range projectTemplates {
		for _, name := range []string{"go.mod.tmpl", "go.mod"} {
			data, err := fs.ReadFile(t.files, name)
			if err != nil {
				continue
			}
			if v, ok := gotoolchain.ParseGoModMinVersion(data); ok {
				versions = append(versions, v)
			}
			break
		}
	}
	if maxV := gotoolchain.MaxGoVersion(versions...); maxV != "" {
		return maxV
	}
	return gotoolchain.DefaultMinVersion
}
