package gamecli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"text/template"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/internal/scenemerge"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	"go.yaml.in/yaml/v3"
)

// newCommand creates a game project from a template, or lists the templates.
var newCommand = &command{
	name:    "new",
	args:    "<dir>",
	summary: "Create a game project in a directory from a template, with its go.mod requiring the game layer and the game and nsgo tools",
	define:  defineNew,
	complete: map[string]completion{
		"template": oneOf(templateNames()...),
		"from":     filePaths,
		"ci":       oneOf(ciModes...),
		"":         filePaths,
	},
}

const (
	// gameModule is the game layer's module, which a new project requires.
	gameModule = "github.com/nsgo-dev/nsgo-game"
	// gameTool is this command's package, which a new project adds as a tool.
	gameTool = gameModule + "/cmd/game"
)

// runGo runs the go command with args in dir, writing its output to stdout and stderr. A test replaces it to keep go from reaching the network.
var runGo = func(dir string, stdout, stderr io.Writer, args ...string) error {
	cmd := gotoolchain.Command(args...)
	// The project is a module of its own, even when created inside a workspace that does not use it.
	cmd.Dir, cmd.Env = dir, gotoolchain.EnvWith(os.Environ(), "GOWORK=off")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
}

// isStdPackage reports whether path is a standard-library package of the go command that game new runs. A test can replace it.
var isStdPackage = func(path string) (bool, error) {
	cmd := gotoolchain.Command("list", "-e", "-f", "{{.Standard}}", "--", path)
	// Outside any module and workspace, so only the standard library can provide path.
	cmd.Dir, cmd.Env = os.TempDir(), gotoolchain.EnvWith(os.Environ(), "GOWORK=off", "GO111MODULE=on")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("go list %s: %w: %s", path, err, bytes.TrimSpace(stderr.Bytes()))
	}
	return strings.TrimSpace(string(out)) == "true", nil
}

// newData is what a template's rendered files can use, the same fields nsgo init -template offers.
type newData struct {
	// Name is the game's display name, written to the name of nsgo.yaml and game.yaml.
	Name string
	// ID is the app identifier, written to the id of nsgo.yaml and game.yaml.
	ID string
	// Module is the module path written to go.mod.
	Module string
	// Slug is Name in lower case with its words joined by -.
	Slug string
}

var (
	appNamePattern = &lazyRegexp{pattern: `^[A-Za-z][A-Za-z0-9 _-]*$`}
	nonAlnum       = &lazyRegexp{pattern: `[^A-Za-z0-9]+`}
	notNameChars   = &lazyRegexp{pattern: `[^A-Za-z0-9 _-]+`}
)

func defineNew(a *app, fs *flag.FlagSet) func() error {
	names := templateNames()
	list := fs.Bool("list", false, "list the templates, each with a line describing it, instead of creating a project")
	listJSON := fs.Bool("json", false, "with -list, print the template manifests as a JSON array instead")
	name := fs.String("name", "", "the game's display name in game.yaml and nsgo.yaml: letters, digits, spaces, - and _ (default: the directory's name)")
	module := fs.String("module", "", "the module path in go.mod (default: the name in lower case with its words joined by -)")
	tmpl := fs.String("template", projectTemplates[0].name, "the template to start from: "+strings.Join(names, ", ")+"; -list describes each")
	from := fs.String("from", "", "copy the game project in this directory, such as an example, an existing project or a template pack, instead of starting from -template; machine-local files are left out")
	lfs := fs.Bool("lfs", false, "enable the Git LFS rules in the new project's .gitattributes, which templates carry commented out, so large media and source art are tracked by Git LFS, and make the generated CI workflow check out with LFS content")
	version := fs.String("version", "", "the version of "+gameModule+" to require, such as v0.4.0, a commit or latest (default: this command's own version, or main for a development build)")
	ci := fs.String("ci", "github", "continuous integration workflow to write: github (writes .github/workflows/ci.yml) or none")

	return func() error {
		if *list {
			if fs.NArg() > 0 {
				return usagef("-list takes no directory")
			}
			return writeTemplateList(a.stdout, a.stderr, projectTemplates, *listJSON)
		}
		if *listJSON {
			return usagef("-json takes -list")
		}
		if fs.NArg() == 0 {
			return usagef("a directory is required")
		}
		if *from != "" {
			templateSet := false
			fs.Visit(func(f *flag.Flag) { templateSet = templateSet || f.Name == "template" })
			if templateSet {
				return usagef("-from and -template are mutually exclusive")
			}
		}
		if fs.NArg() > 1 {
			return usagef("unexpected arguments %q", fs.Args()[1:])
		}
		return createProject(createProjectOptions{
			dir:      fs.Arg(0),
			name:     *name,
			module:   *module,
			template: *tmpl,
			from:     *from,
			lfs:      *lfs,
			version:  *version,
			ci:       *ci,
		}, a.stdout, a.stderr)
	}
}

type createProjectOptions struct {
	dir      string
	name     string
	module   string
	template string
	from     string
	lfs      bool
	version  string
	ci       string
}

// createProject scaffolds a game project into opts.dir from `game new`'s template registry, or, with opts.from, by copying a source directory, records where it came from in game.yaml's origin,
// runs `go get -tool` and `go mod tidy`, and writes progress and command output to stdout and stderr.
// Shared by `game new` and the scene editor's Start Screen.
func createProject(opts createProjectOptions, stdout, stderr io.Writer) error {
	data, err := projectData(opts.dir, opts.name, opts.module)
	if err != nil {
		return err
	}
	v := opts.version
	if v == "" {
		v = toolVersion()
	} else if strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == '@' }) || strings.HasPrefix(v, "-") {
		return usagef("-version %q is not a module version", v)
	}
	ciMode := opts.ci
	if ciMode == "" {
		ciMode = "github"
	}
	if !slices.Contains(ciModes, ciMode) {
		return usagef("-ci %q is not supported; use %s", ciMode, strings.Join(ciModes, " or "))
	}

	var files []projectFile
	var origin project.Origin
	if opts.from != "" {
		if files, origin, err = copySource(opts.from, data); err != nil {
			return err
		}
	} else {
		names := templateNames()
		tmplName := opts.template
		if tmplName == "" {
			tmplName = projectTemplates[0].name
		}
		i := slices.IndexFunc(projectTemplates, func(t projectTemplate) bool { return t.name == tmplName })
		if i < 0 {
			return usagef("no template %q; use %s", tmplName, strings.Join(names, ", "))
		}
		if files, err = renderProject(projectTemplates[i].files, data); err != nil {
			return fmt.Errorf("template %s: %w", tmplName, err)
		}
		origin = project.Origin{Kind: "template", Source: projectTemplates[i].module, Path: tmplName}
	}
	if ciMode == "none" {
		files = stripCIWorkflow(files)
	} else {
		files = ensureCIWorkflow(files)
	}
	if err := setOrigin(files, origin); err != nil {
		return err
	}
	if opts.lfs {
		enableProjectLFS(&files)
		if enableCIWorkflowLFS(files) {
			fmt.Fprintf(stderr, "game new: warning: %s has a checkout step game new does not recognize; add `lfs: true` to it so CI fetches Git LFS content\n", ciWorkflowPath)
		}
	}
	if err := writeProject(opts.dir, files); err != nil {
		return err
	}
	for _, f := range files {
		if !f.dir {
			fmt.Fprintln(stdout, filepath.Join(opts.dir, f.name))
		}
	}
	steps := [][]string{{"get", "-tool", gameTool + "@" + v}, {"mod", "tidy"}}
	for i, args := range steps {
		if err := runGo(opts.dir, stdout, stderr, args...); err != nil {
			rest := make([]string, len(steps)-i)
			for j, r := range steps[i:] {
				rest[j] = "go " + strings.Join(r, " ")
			}
			return fmt.Errorf("go %s in %s: %w; the project's files are written, so run %s there once it can succeed", strings.Join(args, " "), opts.dir, err, strings.Join(rest, " && "))
		}
	}
	// If the new directory lies inside a Git repository (including a parent repo or monorepo),
	// register the scene merge driver in its local config; otherwise tell the author how to enable it after git init.
	inGitRepo := false
	if root, err := runGit(opts.dir, "rev-parse", "--show-toplevel"); err == nil && root != "" {
		inGitRepo = true
		if err := configureGitMergeDriver(opts.dir); err != nil {
			fmt.Fprintf(stderr, "game new: warning: could not configure git scene merge driver: %v\n", err)
		}
	}
	fmt.Fprintf(stdout, "\ncd %s && go tool nsgo dev\n", shellWord(opts.dir, runtime.GOOS))
	if !inGitRepo {
		fmt.Fprintln(stdout, "After git init, run: go tool game merge -setup")
	}
	return nil
}

// enableProjectLFS enables the Git LFS rules of the new project's .gitattributes, as game new -lfs asks, and writes the default .gitattributes with the rules enabled when the project has none.
func enableProjectLFS(files *[]projectFile) {
	i := slices.IndexFunc(*files, func(f projectFile) bool { return !f.dir && f.name == ".gitattributes" })
	if i < 0 {
		*files = append(*files, projectFile{name: ".gitattributes", content: []byte(scenemerge.LFSEnabledGitAttributesContent())})
		return
	}
	(*files)[i].content, _ = scenemerge.EnableGitAttributesLFS((*files)[i].content)
}

// copySource returns the files of the project directory from, rendered for data as copySourceFiles describes, and the origin that records it: kind pack for a directory with a pack.yaml, example for a module under this repository's examples, and directory otherwise, with the source's module path (its directory's name when its go.mod has none) as the source. The path as given is not recorded, since it is specific to this machine.
func copySource(from string, data newData) ([]projectFile, project.Origin, error) {
	abs, err := filepath.Abs(from)
	if err != nil {
		return nil, project.Origin{}, err
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return nil, project.Origin{}, usagef("-from %q must name a project directory", from)
	}
	files, oldModule, err := copySourceFiles(os.DirFS(abs), data)
	if err != nil {
		return nil, project.Origin{}, fmt.Errorf("-from %s: %w", from, err)
	}
	origin := project.Origin{Kind: "directory", Source: oldModule}
	if oldModule == "" {
		origin.Source = filepath.Base(abs)
	}
	switch {
	case slices.ContainsFunc(files, func(f projectFile) bool { return f.name == "pack.yaml" }):
		origin.Kind = "pack"
	case strings.HasPrefix(oldModule, gameModule+"/examples/"):
		origin.Kind = "example"
	}
	contents := make(map[string][]byte)
	for _, f := range files {
		if !f.dir {
			contents[f.name] = f.content
		}
	}
	origin.Digest = library.Digest(contents)
	return files, origin, nil
}

// excludedFromCopy reports whether game new -from leaves out the file or directory name (slash-separated, relative to the source) as state of the source's machine rather than part of the project: version control and editor state (.git, .nsgo, .DS_Store), environment files (.env*), workspace files (go.work, go.work.sum), dependency and build output (node_modules, dist), temporary and local files (*.tmp, *.local), and signing material and keys (*.pem, *.key, *.p8, *.p12, *.pfx, *.jks, *.keystore, *.mobileprovision, keystore.properties, id_rsa*, id_ed25519*).
func excludedFromCopy(name string) bool {
	base := strings.ToLower(path.Base(name))
	switch base {
	case ".git", ".nsgo", ".ds_store", "node_modules", "go.work", "go.work.sum", "keystore.properties":
		return true
	case "dist":
		return name == base
	}
	if strings.HasPrefix(base, ".env") || strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") {
		return true
	}
	for _, ext := range []string{".tmp", ".local", ".pem", ".key", ".p8", ".p12", ".pfx", ".jks", ".keystore", ".mobileprovision"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	return false
}

// copySourceFiles returns the files of the project directory src for a new project with data, directories before what they hold, and the module path the source's go.mod declared ("" when it has none or renders it from go.mod.tmpl). It leaves out what excludedFromCopy names, refuses symbolic links and other irregular files, renders a file ending in .tmpl with text/template and drops the suffix, as renderProject does, sets the name and id of nsgo.yaml and game.yaml to data's, rewrites go.mod for data's module without the replace directives that point at local directories, and rewrites the imports of the old module's packages in .go files. The source must hold go.mod (or go.mod.tmpl), nsgo.yaml and game.yaml.
func copySourceFiles(src fs.FS, data newData) ([]projectFile, string, error) {
	var files []projectFile
	seen := map[string]bool{}
	goModTemplate := false
	err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		goModTemplate = goModTemplate || name == "go.mod.tmpl"
		if excludedFromCopy(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file or directory; game new copies neither symbolic links nor special files", name)
		}
		f := projectFile{name: name, dir: d.IsDir()}
		if !f.dir {
			content, err := fs.ReadFile(src, name)
			if err != nil {
				return err
			}
			var marked bool
			f.name, marked = strings.CutSuffix(name, ".tmpl")
			if marked {
				t, err := template.New(name).Option("missingkey=error").Parse(string(content))
				if err != nil {
					return err
				}
				var b bytes.Buffer
				if err := t.Execute(&b, data); err != nil {
					return err
				}
				content = b.Bytes()
			}
			if f.name == "nsgo.yaml" || f.name == project.FileName {
				for _, kv := range [][2]string{{"name", data.Name}, {"id", data.ID}} {
					if content, err = setYAMLScalar(content, kv[0], kv[1]); err != nil {
						return fmt.Errorf("%s: %w", f.name, err)
					}
				}
			}
			f.content = content
		}
		if seen[f.name] {
			return fmt.Errorf("%s comes from two source files", f.name)
		}
		seen[f.name] = true
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	for _, need := range []string{"go.mod", "nsgo.yaml", project.FileName} {
		if !seen[need] {
			return nil, "", fmt.Errorf("no %s; -from copies a game project", need)
		}
	}
	var oldModule string
	for i := range files {
		if files[i].name == "go.mod" {
			files[i].content, oldModule = rewriteGoMod(files[i].content, data.Module)
		}
	}
	// A go.mod rendered from go.mod.tmpl already names the new module; the source has none of its own.
	if goModTemplate {
		oldModule = ""
	}
	if oldModule != "" && oldModule != data.Module {
		for i := range files {
			if !files[i].dir && strings.HasSuffix(files[i].name, ".go") {
				files[i].content = rewriteImports(files[i].content, oldModule, data.Module)
			}
		}
	}
	return files, oldModule, nil
}

// rewriteGoMod returns the go.mod src with its module directive set to module and without the replace directives whose target is a local directory (one starting with ./, ../ or /, or a Windows drive or UNC path), which would point at the wrong place from the new project; it also returns the module path src declared, "" when it has none.
func rewriteGoMod(src []byte, module string) ([]byte, string) {
	var out []string
	var old string
	inReplace := false
	for line := range strings.SplitAfterSeq(string(src), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case old == "" && strings.HasPrefix(trimmed, "module "):
			old = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "module")), `"`)
			out = append(out, "module "+module+"\n")
			continue
		case trimmed == "replace (":
			inReplace = true
		case inReplace && trimmed == ")":
			inReplace = false
		case inReplace && localReplace(trimmed), strings.HasPrefix(trimmed, "replace ") && localReplace(strings.TrimPrefix(trimmed, "replace ")):
			continue
		}
		out = append(out, line)
	}
	return []byte(strings.Join(out, "")), old
}

// localReplace reports whether the replace directive body spec, "old [version] => new [version]", replaces a module with a directory.
func localReplace(spec string) bool {
	_, target, ok := strings.Cut(spec, "=>")
	if !ok {
		return false
	}
	target = strings.TrimSpace(target)
	return strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || target == "." || target == ".." ||
		strings.HasPrefix(target, "/") || strings.HasPrefix(target, `.\`) || strings.HasPrefix(target, `..\`) || strings.HasPrefix(target, `\\`) ||
		len(target) >= 3 && target[1] == ':' && (target[2] == '\\' || target[2] == '/')
}

// rewriteImports returns the Go source src with every quoted import path of module old or one of its packages changed to the same path under module new.
func rewriteImports(src []byte, old, new string) []byte {
	src = bytes.ReplaceAll(src, []byte(`"`+old+`"`), []byte(`"`+new+`"`))
	return bytes.ReplaceAll(src, []byte(`"`+old+`/`), []byte(`"`+new+`/`))
}

// setOrigin records origin in the game.yaml among files, rewriting it in the canonical form project.Encode writes. A template without a game.yaml is left as it is.
func setOrigin(files []projectFile, origin project.Origin) error {
	i := slices.IndexFunc(files, func(f projectFile) bool { return !f.dir && f.name == project.FileName })
	if i < 0 {
		return nil
	}
	doc, err := project.Parse(files[i].content)
	if err != nil {
		return loaderr.WithFile(err, project.FileName)
	}
	doc.Origin = &origin
	out, err := project.Encode(doc)
	if err != nil {
		return err
	}
	files[i].content = out
	return nil
}

// shellWord returns s as one word for a shell on goos: as it is when it holds only characters a shell takes literally, and otherwise in single quotes for a POSIX shell or in double quotes on Windows, where cmd and PowerShell both take them and \ separates paths.
func shellWord(s, goos string) string {
	literal := "-_./+,:=@%"
	if goos == "windows" {
		literal += `\`
	}
	if s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune(literal, r))
	}) {
		return s
	}
	if goos == "windows" {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// projectData returns what a template renders for a project in dir, naming it after the directory and deriving its module from the name where name and module are empty.
func projectData(dir, name, module string) (newData, error) {
	if name == "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return newData{}, err
		}
		base := filepath.Base(abs)
		name = strings.TrimLeft(strings.Trim(notNameChars.ReplaceAllString(base, "-"), " _-"), "0123456789 _-")
		if name == "" {
			return newData{}, usagef("cannot name a game after %q; give one with -name", base)
		}
	} else if !appNamePattern.MatchString(name) {
		return newData{}, usagef("-name %q is not a game name; use letters, digits, spaces, - and _, starting with a letter", name)
	}
	slug := strings.Trim(strings.ToLower(nonAlnum.ReplaceAllString(name, "-")), "-")
	if module == "" {
		module = slug
	} else if err := checkModulePath(module); err != nil {
		return newData{}, usagef("-module %q: %v", module, err)
	}
	// A main module whose path is a standard-library package's, such as time, cannot build: go reports an ambiguous import of that package. Only a path whose first element has no dot can be one.
	if first, _, _ := strings.Cut(module, "/"); !strings.Contains(first, ".") {
		std, err := isStdPackage(module)
		if err != nil {
			return newData{}, err
		}
		if std {
			return newData{}, usagef("module path %q is a standard-library package, so the project could not build; give another with -module, such as example.com/%s", module, module)
		}
	}
	return newData{
		Name:   name,
		ID:     "dev.nsgo." + strings.ToLower(nonAlnum.ReplaceAllString(name, "")),
		Module: module,
		Slug:   slug,
	}, nil
}

// checkModulePath reports whether path is a module path go.mod can hold: slash-separated elements of ASCII letters, digits and - . _ ~, none empty or starting or ending with a dot, and not starting with -.
func checkModulePath(path string) error {
	if strings.HasPrefix(path, "-") {
		return errors.New("starts with -")
	}
	for elem := range strings.SplitSeq(path, "/") {
		if elem == "" {
			return errors.New("has an empty path element")
		}
		if strings.HasPrefix(elem, ".") || strings.HasSuffix(elem, ".") {
			return fmt.Errorf("element %q starts or ends with a dot", elem)
		}
		for _, r := range elem {
			if !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune("-._~", r)) {
				return fmt.Errorf("element %q holds %q; use ASCII letters, digits and - . _ ~", elem, r)
			}
		}
	}
	return nil
}

// devVersion is the version a new project requires when this command has no version of its own, such as a build from a local checkout: the main branch, which is never older than the templates a checkout of it embeds. The latest release can be older than them and fail to build against the NSGo version they require (nsgo-dev/nsgo-game#2609).
const devVersion = "main"

// toolVersion is the version of the game module this command was built from, which a new project then requires, or devVersion when it was built from a local checkout and so has no version another module can require.
func toolVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return devVersion
	}
	return buildVersion(info)
}

// buildVersion returns the version of the game module that info records, as the main module (go run …@version, go install) or a dependency (go tool game in another module), or devVersion when it has none or it is replaced or modified.
func buildVersion(info *debug.BuildInfo) string {
	m := &info.Main
	if m.Path != gameModule {
		i := slices.IndexFunc(info.Deps, func(d *debug.Module) bool { return d.Path == gameModule })
		if i < 0 {
			return devVersion
		}
		m = info.Deps[i]
	}
	if m.Replace != nil || m.Version == "" || m.Version == "(devel)" || strings.HasSuffix(m.Version, "+dirty") {
		return devVersion
	}
	return m.Version
}

// projectFile is a file or directory of a new project.
type projectFile struct {
	// name is its slash-separated path in the project.
	name string
	// dir is whether it is a directory.
	dir bool
	// content is a file's content.
	content []byte
}

// renderProject returns the project files of template src rendered with data, directories before what they hold: a file ending in .tmpl, nsgo.yaml and main.go are rendered with text/template, failing on a missing key, and lose .tmpl, and the name and id of nsgo.yaml and, when the template has one, game.yaml are then set to data's.
func renderProject(src fs.FS, data newData) ([]projectFile, error) {
	var files []projectFile
	seen := map[string]bool{}
	err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		f := projectFile{name: name, dir: d.IsDir()}
		if !f.dir {
			content, err := fs.ReadFile(src, name)
			if err != nil {
				return err
			}
			var marked bool
			f.name, marked = strings.CutSuffix(name, ".tmpl")
			if marked || f.name == "nsgo.yaml" || f.name == "main.go" {
				t, err := template.New(name).Option("missingkey=error").Parse(string(content))
				if err != nil {
					return err
				}
				var b bytes.Buffer
				if err := t.Execute(&b, data); err != nil {
					return err
				}
				content = b.Bytes()
			}
			// game.yaml, the project file, holds the name and id that nsgo.yaml repeats, and project.Check refuses the pair when they differ.
			if f.name == "nsgo.yaml" || f.name == project.FileName {
				for _, kv := range [][2]string{{"name", data.Name}, {"id", data.ID}} {
					if content, err = setYAMLScalar(content, kv[0], kv[1]); err != nil {
						return fmt.Errorf("%s: %w", f.name, err)
					}
				}
			}
			f.content = content
		}
		if seen[f.name] {
			return fmt.Errorf("%s comes from two template files", f.name)
		}
		seen[f.name] = true
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, need := range []string{"go.mod", "nsgo.yaml", "main.go"} {
		if !seen[need] {
			return nil, fmt.Errorf("no %s", need)
		}
	}
	return files, nil
}

// setYAMLScalar replaces the value of the top-level key in the YAML document src, which must appear once as "key: value" on a line of its own, with value written as a YAML string, quoted where a bare one would read as something else, and leaves every other line, comments included, as it is.
func setYAMLScalar(src []byte, key, value string) ([]byte, error) {
	lines := bytes.SplitAfter(src, []byte("\n"))
	at := -1
	for i, line := range lines {
		if bytes.HasPrefix(line, []byte(key+":")) {
			if at >= 0 {
				return nil, fmt.Errorf("%s appears twice", key)
			}
			at = i
		}
	}
	if at < 0 {
		return nil, fmt.Errorf("no top-level %s", key)
	}
	scalar, err := yaml.Marshal(value)
	if err != nil {
		return nil, err
	}
	end := ""
	if bytes.HasSuffix(lines[at], []byte("\n")) {
		end = "\n"
	}
	lines[at] = []byte(key + ": " + strings.TrimSuffix(string(scalar), "\n") + end)
	return bytes.Join(lines, nil), nil
}

// writeProject writes files into dir, creating it if needed. It writes nothing when any of the files already exists there, and removes what it wrote when it fails partway.
func writeProject(dir string, files []projectFile) (err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	for _, f := range files {
		info, err := root.Lstat(f.name)
		switch {
		case err == nil && !(f.dir && info.IsDir()):
			return fmt.Errorf("%s exists", filepath.Join(dir, f.name))
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		}
	}
	var created []string
	defer func() {
		if err != nil {
			for _, name := range slices.Backward(created) {
				err = errors.Join(err, root.Remove(name))
			}
		}
	}()
	for _, f := range files {
		if f.dir {
			if err := root.Mkdir(f.name, 0o755); err != nil {
				if errors.Is(err, fs.ErrExist) {
					continue
				}
				return err
			}
		} else if err := createFile(root, f.name, f.content); err != nil {
			return err
		}
		created = append(created, f.name)
	}
	return nil
}

// createFile writes content to a new file called name in root, failing if one is already there, and removes the file again when writing fails.
func createFile(root *os.Root, name string, content []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(content)
	if err := errors.Join(werr, f.Close()); err != nil {
		return errors.Join(err, root.Remove(name))
	}
	return nil
}
