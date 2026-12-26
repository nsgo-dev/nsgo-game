package gamecli

import (
	"context"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/internal/templateart"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

// editorCommand opens the scene editor on a game's project, as its directory or its game.yaml, which opens the project and its main scene, or on a YAML scene file, which inside a project opens that project too, or on the Start Screen when nothing is named. It also controls a running editor over its local MCP socket via status, tools, call, resources and read subcommands.
var editorCommand = &command{
	name:        "editor",
	args:        "[project-dir | game.yaml | scene.yaml] [clip.animation.yaml [object-id]] | status | tools [filter] | call <tool> [args-json] | resources | read <uri>",
	summary:     "Open the scene editor, or inspect and control a running editor over its local socket (status, tools, call, resources, read)",
	define:      defineEditor,
	prepareArgs: hoistFlags(map[string]bool{"library": true, "project": true, "json": false, "file": true, "timeout": true}),
	complete: map[string]completion{
		"library": filePaths,
		"project": filePaths,
		"file":    filePaths,
		"":        filePaths,
	},
}

func defineEditor(a *app, fs *flag.FlagSet) func() error {
	lib := fs.String("library", "", "show the library panel, which installs packs into the open project, for this library index: an https URL such as "+library.DefaultIndex+", an index file, or a directory holding index.yaml")
	proj := fs.String("project", ".", "for status, tools, call, resources and read: the project directory, a directory inside it, or its game.yaml")
	asJSON := fs.Bool("json", false, "for status, tools, call, resources and read: write JSON output to stdout")
	argsFile := fs.String("file", "", "for call: read JSON object arguments from this file, or - for stdin")
	timeout := fs.Duration("timeout", 30*time.Second, "for status, tools, call, resources and read: timeout for connecting to and calling the running editor (0 disables)")
	return func() error {
		args := fs.Args()
		if len(args) > 0 && isEditorRemoteVerb(args[0]) {
			if *lib != "" {
				return usagef("-library is only for opening the editor, not `editor %s`", args[0])
			}
			return runEditorRemote(a, args[0], args[1:], editorRemoteOptions{
				project: *proj,
				asJSON:  *asJSON,
				file:    *argsFile,
				timeout: *timeout,
			})
		}
		var remoteOnly []string
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "project", "json", "file", "timeout":
				remoteOnly = append(remoteOnly, "-"+f.Name)
			}
		})
		if len(remoteOnly) > 0 {
			return usagef("%s only apply to editor status, tools, call, resources or read", strings.Join(remoteOnly, ", "))
		}
		if len(args) > 3 {
			return usagef("expected at most a project or scene file, a clip file and an object ID, got %d arguments", len(args))
		}
		var ed *editor.Editor
		root, inProject := "", false
		if len(args) > 0 {
			root, inProject = editorcmd.ProjectRoot(args[0])
		}
		switch {
		case inProject:
			run, ok, err := projectEditor(root)
			if err != nil {
				return err
			}
			if ok {
				return runOwnEditor(a, root, run, *lib, args)
			}
			if p, err := build.ImportDir(filepath.Join(root, "cmd", "editor"), 0); err == nil && p.Name == "main" {
				fmt.Fprintf(a.stderr, "editor: %s does not use package editorcmd, so it may not take game editor's arguments; game editor opens the project itself instead. Run that command with go run ./cmd/editor\n", filepath.Join(root, "cmd", "editor"))
			}
			// Without an editor of its own, a project's components are free-form, since only the game's Go code registers their types.
			if ed, err = editorcmd.New(editorcmd.Options{Library: *lib}); err != nil {
				return err
			}
		default:
			var err error
			if ed, err = newDemoEditor(); err != nil {
				return err
			}
			ed.ProjectAssets = true
			if len(args) > 0 {
				// A scene outside any project names the files it uses, such as a layered tilemap's YAML tileset or a Tiled or LDtk source, by their paths from its own directory, and draws the demo's atlases.
				root := filepath.Dir(args[0])
				if info, err := os.Stat(args[0]); err == nil && info.IsDir() {
					root = args[0]
				}
				atlases, _ := ed.Resolver.(sceneformat.AtlasMap)
				ed.Resolver = sceneformat.FSAssets{FS: os.DirFS(root), Atlases: atlases}
			}
			if *lib != "" {
				if ed.Library, err = library.Open(context.Background(), *lib); err != nil {
					return err
				}
			}
		}
		configureEditorStartScreen(ed, a)
		if len(args) == 0 {
			ed.SetStartScreenOpen(true)
		} else if err := editorcmd.Open(ed, args); err != nil {
			return err
		}
		a.launch(ed)
		return nil
	}
}

// gameEditorTag is the build tag that builds a project's package as its editor command, as `game generate editor` writes it.
const gameEditorTag = "gameeditor"

// configureEditorStartScreen populates ed's Start Screen template list from `game new`'s template registry,
// connects project creation to `game new`, and loads the per-user recent projects file.
func configureEditorStartScreen(ed *editor.Editor, a *app) {
	ed.SetMinGoVersion(templateMinGoVersion())
	ed.SetProjectTemplates(editorTemplatesFromRegistry())
	if examples := discoverStartExamples(); len(examples) > 0 {
		ed.SetStartExamples(examples)
	}
	ed.CreateProject = func(_ context.Context, req editor.CreateProjectRequest, stdout, stderr io.Writer) error {
		return createProject(createProjectOptions{
			dir:      req.TargetDir(),
			name:     req.Name,
			module:   req.Module,
			template: req.Template,
		}, stdout, stderr)
	}
	recentPath := ""
	if a != nil {
		recentPath = a.recentProjectsPath
	}
	if recentPath == "" {
		if p, err := editor.DefaultRecentProjectsPath(); err == nil {
			recentPath = p
		}
	}
	if recentPath != "" {
		_ = ed.SetRecentProjectsPath(recentPath)
	}
	errOut := io.Writer(os.Stderr)
	if a != nil && a.stderr != nil {
		errOut = a.stderr
	}
	layoutPath := ""
	if a != nil {
		layoutPath = a.layoutPath
	}
	if layoutPath == "" {
		if p, err := editor.DefaultLayoutPath(); err != nil {
			fmt.Fprintf(errOut, "editor layout: %v\n", err)
		} else {
			layoutPath = p
		}
	}
	if layoutPath != "" {
		if err := ed.SetLayoutPath(layoutPath); err != nil {
			fmt.Fprintf(errOut, "editor layout: %v\n", err)
		}
	}
}

// editorTemplatesFromRegistry builds the Start Screen template cards directly from `game new`'s projectTemplates registry and the templates' manifests, leaving out a template whose manifest does not load, as game new -list does.
func editorTemplatesFromRegistry() []editor.ProjectTemplate {
	ok, _ := listedTemplates(projectTemplates)
	out := make([]editor.ProjectTemplate, len(ok))
	for i, t := range ok {
		m := t.manifest
		cover := t.cover
		if art, hasArt := templateart.Cover(t.name); hasArt {
			cover = art
		}
		out[i] = editor.ProjectTemplate{
			Name:             t.name,
			Title:            m.TitleFor("en"),
			LocalizedTitle:   maps.Clone(m.Title),
			Summary:          m.SummaryFor("en"),
			LocalizedSummary: maps.Clone(m.Summary),
			Cover:            cover,
			Dimension:        m.Dimension,
			Genre:            m.Genre,
			Orientation:      m.Orientation,
			Inputs:           slices.Clone(m.Inputs),
			PlayersMin:       m.Players.Min,
			PlayersMax:       m.Players.Max,
			Default:          t.name == projectTemplates[0].name,
			Module:           t.module,
			Files:            t.files,
		}
	}
	return out
}

// editorcmdPath is the import path of package editorcmd, whose command line game editor runs a project's editor command with.
const editorcmdPath = "github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"

// projectEditor returns the go command's arguments that run the editor command of the project in root, and false when it has none, and an error only when a Go file that would hold it does not parse: the main package in cmd/editor that imports package editorcmd, so it takes the command line game editor passes on, as Field Medic's does, or the project's own main package built with the gameeditor tag, when that tag swaps its main function for one, as `game generate editor` writes it.
func projectEditor(root string) ([]string, bool, error) {
	if p, err := build.ImportDir(filepath.Join(root, "cmd", "editor"), 0); err == nil && p.Name == "main" && slices.Contains(p.Imports, editorcmdPath) {
		return []string{"run", "./cmd/editor"}, true, nil
	}
	plain, err := build.ImportDir(root, 0)
	if err != nil {
		// Without a Go package of its own that the go command can build, the project has no editor command there, and game editor opens it itself.
		return nil, false, nil
	}
	ctx := build.Default
	ctx.BuildTags = append(slices.Clone(ctx.BuildTags), gameEditorTag)
	tagged, err := ctx.ImportDir(root, 0)
	if err != nil || tagged.Name != "main" {
		return nil, false, nil
	}
	fset := token.NewFileSet()
	for _, name := range tagged.GoFiles {
		if slices.Contains(plain.GoFiles, name) {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(root, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, false, err
		}
		if declaresMain(f) {
			return []string{"run", "-tags", gameEditorTag, "."}, true, nil
		}
	}
	return nil, false, nil
}

// declaresMain reports whether f declares a main function.
func declaresMain(f *ast.File) bool {
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == "main" {
			return true
		}
	}
	return false
}

// runOwnEditor runs the project in root's own editor command, whose go command arguments run are, on args, the editor command's arguments, whose scene and clip paths are made absolute since the command runs in root, after -library lib when lib is set.
func runOwnEditor(a *app, root string, run []string, lib string, args []string) error {
	cmd := slices.Clone(run)
	if lib != "" {
		if !strings.Contains(lib, "://") {
			abs, err := filepath.Abs(lib)
			if err != nil {
				return err
			}
			lib = abs
		}
		cmd = append(cmd, "-library", lib)
	}
	for i, arg := range args {
		// The scene and clip are paths, made absolute; the object ID is not a path and passes through as it is.
		if i < 2 {
			abs, err := filepath.Abs(arg)
			if err != nil {
				return err
			}
			arg = abs
		}
		cmd = append(cmd, arg)
	}
	if err := a.goRun(root, cmd, a.stdout, a.stderr); err != nil {
		return fmt.Errorf("the project's editor (go %s in %s): %w", strings.Join(run, " "), root, err)
	}
	return nil
}

// runGoIn runs the go command with args in dir, with the terminal's standard input, for the editor command a project has of its own.
func runGoIn(dir string, args []string, stdout, stderr io.Writer) error {
	cmd := gotoolchain.Command(args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	return cmd.Run()
}

// newDemoEditor returns an editor on the built-in demo room, also used to open a scene outside any project with the demo's atlases and physics components.
func newDemoEditor() (*editor.Editor, error) {
	return editor.NewDemo()
}

// discoverStartExamples locates curated repository examples (such as showcase3d and lantern3d) when the editor is launched from inside a checkout of nsgo-dev/nsgo-game.
func discoverStartExamples() []editor.StartExample {
	roots := []string{}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		roots = append(roots, cwd)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		roots = append(roots, filepath.Dir(exe))
	}
	var examplesDir string
	for _, start := range roots {
		for cur := start; ; {
			cand := filepath.Join(cur, "examples")
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				if _, err := os.Stat(filepath.Join(cand, "showcase3d", "assets", "square.scene.yaml")); err == nil {
					examplesDir = cand
					break
				}
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
		if examplesDir != "" {
			break
		}
	}
	if examplesDir == "" {
		return nil
	}
	candidates := []struct {
		id    string
		title string
		badge string
		rel   string
	}{
		{"showcase3d", "Showcase 3D", "3D", filepath.Join("showcase3d", "assets", "square.scene.yaml")},
		{"lantern3d", "Lantern Shrine 3D", "3D", filepath.Join("lantern3d", "assets", "shrine.scene.yaml")},
		{"fieldmedic", "Field Medic", "2D", "fieldmedic"},
	}
	var out []editor.StartExample
	for _, c := range candidates {
		full := filepath.Join(examplesDir, c.rel)
		if _, err := os.Stat(full); err == nil {
			out = append(out, editor.StartExample{
				ID:    c.id,
				Title: c.title,
				Badge: c.badge,
				Path:  full,
			})
		}
	}
	return out
}
