// Package editorcmd is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package editorcmd is the scene editor's command line, which `go tool game editor` runs and which a game's own editor command runs with the game's component types and editor plugins built in. `game generate editor` writes such a command into a project: a main function built with the gameeditor tag that calls Main with the project's Components and plugins, so its scenes' components are checked against their registered types. `go tool game editor <dir>` runs that command when the project has one.
//
// An editor command opens a project, as its directory or its game.yaml, which opens its main scene, or a scene file, which inside a project opens that project too, and optionally an animation clip on one of the scene's objects. The editor New returns sets editor.Editor.ProjectAssets, so an open project's scenes draw its own atlases, its atlases fill the asset browser and its scene files can be placed as instances (project.Resolver).
package editorcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/scriptplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
	"github.com/nsgo-dev/nsgo/core"
)

// Usage is the arguments an editor command takes after its flags.
const Usage = "[project-dir | game.yaml | scene.yaml] [clip.animation.yaml [object-id]]"

// Options are what an editor command builds its editor with.
type Options struct {
	// Components are the component types the scenes' objects may set, which the editor checks every component and field against and lists in the inspector, together with the built-in 2D and 3D physics components (sceneformat.RegisterPhysicsComponents) the registry does not register itself; nil leaves components free-form.
	Components *sceneformat.ComponentRegistry
	// DataTables binds YAML file patterns to the Go row types used by the table grid, -check, -rename-text-key, and -assets.
	DataTables *datatable.Registry
	// Custom registers custom screen widget builders by kind (ScreenBuildOptions.Custom) so -check reports unregistered custom screen node kinds.
	Custom map[string]func(gameui.ScreenNodeDoc) gameui.CustomWidget
	// Plugins are the editor plugins built into the command, which a project turns on under plugins: in its game.yaml.
	Plugins []editor.Plugin
	// AppName is the editor's name in its window title (editor.Editor.AppName); empty means the editor's default.
	AppName string
	// Library is the library index the library panel installs packs from (editor.Editor.Library), as library.Open takes it: an https URL, an index file or a directory holding index.yaml; empty hides the panel.
	Library string
	// WindowWidth and WindowHeight are the size, in points, of the window Run shows the editor in; zero for either means the default, 1120 by 680.
	WindowWidth, WindowHeight core.Points
	// RequirePlugins makes Run refuse a project with any editor plugin problem reported by editor.Editor.PluginProblems (missing plugins, API mismatches, unsatisfied engine constraints, or extension conflicts), for a command that should not edit the project's scenes without them.
	RequirePlugins bool
	// Stdout is where -schema, -check, -rename-text-key, and -assets write their standard output; nil uses os.Stdout.
	Stdout io.Writer
}

// New returns an editor on an empty scene with opts' component types, table row types, plugins, name and library, and ProjectAssets set, so the project Open opens supplies the scenes' assets. A scene opened outside any project resolves no atlases.
func New(opts Options) (*editor.Editor, error) {
	// A scene opened outside any project resolves no atlases; one inside a project gets the project's (ProjectAssets).
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		return nil, err
	}
	ed.ProjectAssets = true
	ed.AppName = opts.AppName
	ed.WireDefaultAgentDrafters()
	components, err := withPhysicsComponents(opts.Components)
	if err != nil {
		return nil, err
	}
	if err := ed.SetComponentRegistry(components); err != nil {
		return nil, err
	}
	if err := ed.SetDataTableRegistry(opts.DataTables); err != nil {
		return nil, err
	}
	for _, p := range opts.Plugins {
		if err := ed.RegisterPlugin(p); err != nil {
			if errors.Is(err, editor.ErrPluginAPIMismatch) || errors.Is(err, editor.ErrPluginEngineUnsatisfied) {
				continue
			}
			return nil, err
		}
	}
	if opts.Library != "" {
		if ed.Library, err = library.Open(context.Background(), opts.Library); err != nil {
			return nil, err
		}
	}
	return ed, nil
}

// withPhysicsComponents returns a copy of reg that also registers each built-in physics component (sceneformat.PhysicsComponentRegistry) reg lacks, so a game's registry, which game generate starts empty, still opens scenes with physics bodies and colliders as the built-in editor does; a type reg registers under a physics component's name is kept. It returns nil for a nil reg and leaves reg unchanged.
func withPhysicsComponents(reg *sceneformat.ComponentRegistry) (*sceneformat.ComponentRegistry, error) {
	if reg == nil {
		return nil, nil
	}
	out := sceneformat.NewComponentRegistry()
	for _, t := range reg.Types() {
		if err := out.Register(t); err != nil {
			return nil, err
		}
	}
	for _, t := range sceneformat.PhysicsComponentRegistry().Types() {
		if _, ok := out.Lookup(t.Name); ok {
			continue
		}
		if err := out.Register(t); err != nil {
			return nil, err
		}
	}
	if _, ok := out.Lookup(sceneformat.SkeletalComponentName); !ok {
		if err := sceneformat.RegisterSkeletalComponent(out); err != nil {
			return nil, err
		}
	}
	if _, ok := out.Lookup(sceneformat.TimerComponentName); !ok {
		if err := sceneformat.RegisterTimerComponent(out); err != nil {
			return nil, err
		}
	}
	for _, t := range sceneformat.BehaviorComponentRegistry().Types() {
		if _, ok := out.Lookup(t.Name); ok {
			continue
		}
		if err := out.Register(t); err != nil {
			return nil, err
		}
	}
	for _, t := range sceneformat.InputBehaviorComponentRegistry().Types() {
		if _, ok := out.Lookup(t.Name); ok {
			continue
		}
		if err := out.Register(t); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// writeSchema writes the deterministic draft-07 scene JSON Schema for reg (after adding built-in physics and skeletal components) to w.
func writeSchema(w io.Writer, reg *sceneformat.ComponentRegistry) error {
	components, err := withPhysicsComponents(reg)
	if err != nil {
		return err
	}
	s, err := sceneformat.SceneSchema(components)
	if err != nil {
		return err
	}
	data, err := s.Marshal()
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// Open opens in ed what an editor command's arguments name, as Usage gives them. args[0] is a project, as its directory or its game.yaml, which opens the project and its main scene (editor.Editor.OpenProject), or a scene file, which opens with the project whose directory holds it, when one does (editor.Editor.OpenProjectScene, which sets ScenePath), and on its own otherwise (editor.Editor.OpenFile). args[1] is an animation clip file the animation panel opens on the object named by args[2], or on the scene's first object; that object is selected, so when the clip file does not exist yet the toolbar's Animate button starts a clip on it, and the panel's Save Clip button writes the clip to args[1]. No arguments open nothing.
func Open(ed *editor.Editor, args []string) error {
	if len(args) > 3 {
		return fmt.Errorf("expected at most a project or scene file, a clip file and an object ID, got %d arguments", len(args))
	}
	if len(args) == 0 {
		return nil
	}
	if err := openPath(ed, args[0]); err != nil {
		return fmt.Errorf("open %s: %w", args[0], err)
	}
	if len(args) < 2 {
		return nil
	}
	clipPath := args[1]
	target := firstObjectID(ed.Doc)
	if len(args) > 2 {
		target = args[2]
	}
	if target == "" {
		return fmt.Errorf("open clip %s: %s has no object to play it on", clipPath, args[0])
	}
	if !ed.SelectObject(target) {
		return fmt.Errorf("open clip %s: %s has no object %q", clipPath, args[0], target)
	}
	if _, err := os.Stat(clipPath); err == nil {
		if err := ed.OpenClipFile(clipPath, target); err != nil {
			return fmt.Errorf("open clip %s: %w", clipPath, err)
		}
	}
	ed.OnSaveClip = func(data []byte) error { return os.WriteFile(clipPath, data, 0o644) }
	return nil
}

// openPath opens p in ed: a project, as a directory or its game.yaml, or else a scene file, with the project it lies in when there is one.
func openPath(ed *editor.Editor, p string) error {
	if IsProject(p) {
		return ed.OpenProject(p)
	}
	if root, ok := ProjectRoot(p); ok {
		return ed.OpenProjectScene(root, p)
	}
	return ed.OpenFile(p)
}

// IsProject reports whether p names a project rather than a scene file: a directory, or a file named game.yaml.
func IsProject(p string) bool {
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return true
	}
	return filepath.Base(p) == project.FileName
}

// ProjectRoot returns the directory of the project p belongs to, and false when it belongs to none: p itself for a directory holding a game.yaml, the directory of a game.yaml, and for any other file the nearest directory above it that holds a game.yaml, unless a directory nearer the file holds an nsgo.yaml or a go.mod, which makes that directory the file's root as game check finds it. For a file, the directory it returns is absolute.
func ProjectRoot(p string) (string, bool) {
	if IsProject(p) {
		dir := p
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			dir = filepath.Dir(p)
		}
		_, err := os.Stat(filepath.Join(dir, project.FileName))
		return dir, err == nil
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	// The walk stops at the first directory holding game.yaml, nsgo.yaml or go.mod, the root game check and the project index find for the file, so a file in a Go module or NSGo app of its own never opens with a project further up.
	for dir := filepath.Dir(abs); ; dir = filepath.Dir(dir) {
		if isFile(filepath.Join(dir, project.FileName)) {
			return dir, true
		}
		if isFile(filepath.Join(dir, project.NSGoFileName)) || isFile(filepath.Join(dir, "go.mod")) || filepath.Dir(dir) == dir {
			return "", false
		}
	}
}

// isFile reports whether p is a file that exists.
func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// firstObjectID returns the ID of the first object in doc's layers, or "".
func firstObjectID(doc *sceneformat.SceneDoc) string {
	if doc == nil {
		return ""
	}
	for _, layer := range doc.Layers {
		for _, o := range layer.Objects {
			if o.ID != "" {
				return o.ID
			}
		}
	}
	return ""
}

// Default window size, in points, Show opens the editor at.
const (
	DefaultWindowWidth  = 1440
	DefaultWindowHeight = 900
)

// Show shows ed in the scene editor's window, DefaultWindowWidth by DefaultWindowHeight, serving its MCP server for go tool game mcp (Serve), and returns once it closes.
func Show(ed *editor.Editor) {
	show(ed, DefaultWindowWidth, DefaultWindowHeight)
}

// show is Show in a window width by height points.
func show(ed *editor.Editor, width, height core.Points) {
	if ed != nil && ed.SettingsPath == "" {
		if err := ed.LoadUserSettings(); err != nil {
			fmt.Fprintf(os.Stderr, "editor settings: %v\n", err)
		}
	}
	if ed != nil && ed.LayoutPath == "" {
		if p, err := editor.DefaultLayoutPath(); err != nil {
			fmt.Fprintf(os.Stderr, "editor layout: %v\n", err)
		} else if err := ed.SetLayoutPath(p); err != nil {
			fmt.Fprintf(os.Stderr, "editor layout: %v\n", err)
		}
	}
	if ed != nil && ed.RecentProjectsPath == "" {
		if p, err := editor.DefaultRecentProjectsPath(); err == nil {
			_ = ed.SetRecentProjectsPath(p)
		}
	}
	nsgo.Run(func(cx *core.Scope) core.Node {
		Serve(cx, ed, os.Stderr)
		AttachScriptPlugins(cx, ed, os.Stderr)
		// EditorView titles the window after the open scene.
		return editor.EditorView(cx, ed)
	}, nsgo.WindowSize(width, height), nsgo.WindowConstraints(core.WindowConstraints{
		MinWidth:  1024,
		MinHeight: 640,
	}), nsgo.WindowMaximized())
}

// AttachScriptPlugins loads and watches the open project's TSX script plugins under editor/plugins/ (and follows project switches) with per-user capability consent enforced, until cx is cleaned up. Load and reload errors are reported on stderr while the editor keeps running.
func AttachScriptPlugins(cx *core.Scope, ed *editor.Editor, stderr io.Writer) *scriptplugin.Attachment {
	return scriptplugin.Attach(cx, ed, scriptplugin.AttachOptions{
		Options: scriptplugin.Options{RequireConsent: true},
		OnError: func(err error) {
			if stderr != nil {
				fmt.Fprintf(stderr, "editor: %v\n", err)
			}
		},
	})
}

// Serve serves ed's MCP server (package editormcp) on the endpoint of the project ed has open, and of each project it opens later, until cx is cleaned up, and offers its tools to nsgo mcp under go tool nsgo dev -automation, so an agent reaches a game's own editor as it reaches go tool game editor. An endpoint it cannot open, as when another editor has the project open, is reported on stderr; the editor works without it.
func Serve(cx *core.Scope, ed *editor.Editor, stderr io.Writer) *editormcp.Server {
	s := editormcp.New(ed, editormcp.Options{Run: cx.Post})
	if err := s.Open(); err != nil {
		fmt.Fprintf(stderr, "editor: agents cannot reach this editor: %v\n", err)
	}
	if err := s.RegisterAutomation(cx); err != nil {
		fmt.Fprintf(stderr, "editor: %v\n", err)
	}
	cx.Cleanup(func() { _ = s.Close() })
	return s
}

// checkDir checks a directory and writes the summary to stdout when clean.
func checkDir(dir string, opts Options, stdout, stderr io.Writer) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	components, err := withPhysicsComponents(opts.Components)
	if err != nil {
		return err
	}
	files := os.DirFS(dir)
	report, err := assetcheck.CheckWith(files, assetcheck.Options{Components: components, Custom: opts.Custom})
	if err != nil {
		return err
	}
	for _, p := range report.Problems {
		p.File = filepath.Join(dir, filepath.FromSlash(p.File))
		fmt.Fprintln(stderr, p)
	}
	for _, w := range report.Warnings {
		w.File = filepath.Join(dir, filepath.FromSlash(w.File))
		fmt.Fprintln(stderr, w.Location()+": warning: "+w.Message)
	}
	tableFS := files
	if data, err := os.ReadFile(filepath.Join(dir, project.FileName)); err == nil {
		if proj, err := project.Parse(data); err == nil && proj.Assets != nil && len(proj.Assets.DataTables) > 0 {
			skip := make([]string, 0, len(proj.Assets.DataTables))
			for _, dt := range proj.Assets.DataTables {
				if out := path.Clean(dt.Out); out != "" && out != "." {
					skip = append(skip, out)
				}
			}
			if len(skip) > 0 {
				tableFS = &skipDirsFS{base: files, dirs: skip}
			}
		}
	}
	tableProblems := opts.DataTables.CheckFS(tableFS)
	for _, p := range tableProblems {
		problem := assetcheck.Problem{
			File: filepath.Join(dir, filepath.FromSlash(p.File)),
			Line: p.Line, Column: p.Column, Message: p.Message,
		}
		fmt.Fprintf(stderr, "%s: %s\n", problem.Location(), problem.Message)
	}
	switch n := len(report.Problems) + len(tableProblems); n {
	case 0:
	case 1:
		return errors.New("1 problem")
	default:
		return fmt.Errorf("%d problems", n)
	}
	fmt.Fprintln(stdout, report.Summary())
	return nil
}

// renameTextKeyDir plans and optionally applies a localization text-key rename across screens, YAML string tables, and registered data table `textkey` columns under dir.
func renameTextKeyDir(dir, from, to string, dryRun bool, opts Options, stdout io.Writer) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	plan, err := refs.PlanRenameTextKeyWith(os.DirFS(dir), from, to, refs.ScanOptions{DataTables: opts.DataTables})
	if err != nil {
		return err
	}
	wd, wdErr := os.Getwd()
	name := func(p string) string {
		n := filepath.Join(dir, filepath.FromSlash(p))
		if abs, err := filepath.Abs(n); err == nil && wdErr == nil {
			if rel, err := filepath.Rel(wd, abs); err == nil && !filepath.IsAbs(dir) {
				return rel
			}
		}
		return n
	}
	for _, r := range plan.UpdatedTextKeys {
		fmt.Fprintf(stdout, "%s:%d: update %s %q\n", name(r.File), r.Line, r.Field, r.Key)
	}
	for _, wr := range plan.Writes {
		fmt.Fprintf(stdout, "write %s\n", name(wr.Path))
	}
	if dryRun {
		return nil
	}
	return plan.Apply(dir)
}

// skipDirsFS wraps an fs.FS and hides the listed slash-separated relative directory prefixes
// so CheckFS skips generated dataTables outputs and validates only canonical source tables.
type skipDirsFS struct {
	base fs.FS
	dirs []string
}

func (s *skipDirsFS) hidden(name string) bool {
	clean := path.Clean(name)
	for _, d := range s.dirs {
		if clean == d || strings.HasPrefix(clean, d+"/") {
			return true
		}
	}
	return false
}

func (s *skipDirsFS) Open(name string) (fs.File, error) {
	if s.hidden(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return s.base.Open(name)
}

func (s *skipDirsFS) Stat(name string) (fs.FileInfo, error) {
	if s.hidden(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	return fs.Stat(s.base, name)
}

func (s *skipDirsFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if s.hidden(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	entries, err := fs.ReadDir(s.base, name)
	if err != nil {
		return nil, err
	}
	out := make([]fs.DirEntry, 0, len(entries))
	for _, e := range entries {
		child := e.Name()
		if name != "." && name != "" {
			child = path.Join(name, child)
		}
		if s.hidden(child) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

const gameModulePath = "github.com/nsgo-dev/nsgo-game"

func assetsToolVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	if bi.Main.Path == gameModulePath {
		return bi.Main.Version
	}
	for _, d := range bi.Deps {
		if d.Path == gameModulePath {
			if d.Replace != nil {
				return d.Replace.Path + "@" + d.Replace.Version
			}
			return d.Version
		}
	}
	return ""
}

// buildAssets builds the asset targets declared in game.yaml at inPath using opts.DataTables
// for dataTables targets, matching `go tool game assets`'s output and exit behavior.
func buildAssets(inPath string, force, check, resources bool, opts Options, stdout, stderr io.Writer) error {
	data, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	f, err := project.Parse(data)
	if err != nil {
		return loaderr.WithFile(err, inPath)
	}
	if f.Assets == nil {
		return fmt.Errorf("%s has no assets section", inPath)
	}
	b := &assetbuild.Builder{
		Root:       filepath.Dir(inPath),
		Version:    assetsToolVersion(),
		Force:      force,
		Check:      check,
		DataTables: opts.DataTables,
	}
	if resources {
		b.ResourcesDir = "resources"
	}
	r, err := b.Build(context.Background(), f.Assets)
	if r != nil {
		for _, t := range r.Targets {
			if t.Status != assetbuild.UpToDate {
				fmt.Fprintf(stdout, "%s %s\n", t.Status, t.ID)
				if t.Loop != nil {
					fmt.Fprintf(stdout, "  loop %v to %v goes into the manifest\n", t.Loop.Start, t.Loop.End)
				}
			}
			for _, w := range t.Warnings {
				fmt.Fprintf(stderr, "warning: %s: %s\n", t.ID, w)
			}
		}
		for _, ps := range r.PluginSources {
			fmt.Fprintf(stdout, "plugin %s %s\n", ps.Importer, ps.Path)
		}
	}
	if err != nil {
		return err
	}
	if check {
		if n := r.Count(assetbuild.Stale); n > 0 {
			return fmt.Errorf("%d of %d targets are out of date; rerun game assets", n, len(r.Targets))
		}
		fmt.Fprintf(stdout, "%d up to date\n", len(r.Targets))
		return nil
	}
	fmt.Fprintf(stdout, "%d built, %d up to date\n", r.Count(assetbuild.Built), r.Count(assetbuild.UpToDate))
	return nil
}

// errUsage marks an error in an editor command's command line.
var errUsage = errors.New("usage")

// Run is an editor command run with args, its command line after the program's name: it parses the -library, -schema, -check, -rename-text-key, -dry-run, -assets, -force, -assets-check, -resources, -build-hook and -build-info flags and the arguments Usage gives. With -schema it writes the project's scene JSON Schema (using opts.Components after adding built-in physics and skeletal components) to opts.Stdout (or os.Stdout) and returns without opening a window. With -check dir it checks the scenes and assets under dir with assetcheck.CheckWith using opts.Components (after adding built-in physics and skeletal components) and checks tables matching opts.DataTables, printing problems to stderr and the summary to opts.Stdout (or os.Stdout) without opening a window. With -rename-text-key dir [-dry-run] from to it plans renaming a localization text key across screens, YAML string tables, and `textkey` columns of tables matching opts.DataTables, printing the plan to opts.Stdout (or os.Stdout) and applying it unless -dry-run is set, without opening a window. With -assets game.yaml [-force | -assets-check] [-resources] it builds (or checks) the asset targets declared in game.yaml using opts.DataTables for dataTables targets, without opening a window. With -build-hook before|after -build-info file it opens the project the JSON build info file (ParseBuildInfo) names, lists the plugins that are on and set that build hook on opts.Stdout (or os.Stdout), and runs them in plugins: order (editor.Editor.RunBuildHooks), as game release does around nsgo build, without opening a window; a hook's error names its plugin. Otherwise it builds the editor with New, opens the arguments with Open, or the project in the working directory without any, refuses a project listing plugins the editor lacks when opts.RequirePlugins is set, and shows the editor with launch, or when launch is nil as Show does, in a window of opts.WindowWidth by opts.WindowHeight. Usage and flag errors are reported on stderr and wrap a usage error that Main exits 2 for.
func Run(args []string, opts Options, stderr io.Writer, launch func(*editor.Editor)) error {
	fs := flag.NewFlagSet("editor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "usage: editor [-library index] [-schema] [-check dir] [-rename-text-key dir [-dry-run] from to] [-assets game.yaml [-force | -assets-check] [-resources]] [-build-hook before|after -build-info file.json] %s\n", Usage)
		fs.PrintDefaults()
	}
	lib := fs.String("library", opts.Library, "show the library panel, which installs packs into the open project, for this library index: an https URL such as "+library.DefaultIndex+", an index file, or a directory holding index.yaml")
	schemaFlag := fs.Bool("schema", false, "write the project's scene JSON Schema to stdout and exit without opening a window")
	checkPath := fs.String("check", "", "check assets under `dir` with the project's component and data table registries and exit without opening a window")
	renameTextKeyPath := fs.String("rename-text-key", "", "rename a localization text key under `dir` across screens, string tables, and registered data tables and exit without opening a window")
	dryRunFlag := fs.Bool("dry-run", false, "print what -rename-text-key would change without changing anything")
	assetsPath := fs.String("assets", "", "build asset targets declared in `game.yaml` using the project's data table registry and exit without opening a window")
	forceFlag := fs.Bool("force", false, "rebuild every asset target when -assets is set, even those the cache says are up to date")
	assetsCheckFlag := fs.Bool("assets-check", false, "check whether asset targets are up to date when -assets is set without writing anything")
	resourcesFlag := fs.Bool("resources", false, "write asset outputs into resources/ when -assets is set")
	buildHookFlag := fs.String("build-hook", "", "run the open project's plugin build hooks of `phase`, before or after, for the build -build-info describes, and exit without opening a window")
	buildInfoFlag := fs.String("build-info", "", "the JSON `file` describing the build -build-hook runs around, as game release writes it")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	modeCount := 0
	if *schemaFlag {
		modeCount++
	}
	if *checkPath != "" {
		modeCount++
	}
	if *renameTextKeyPath != "" {
		modeCount++
	}
	if *assetsPath != "" {
		modeCount++
	}
	if *buildHookFlag != "" {
		modeCount++
	}
	if modeCount > 1 {
		err := errors.New("-schema, -check, -rename-text-key, -assets, and -build-hook cannot be used together")
		fmt.Fprintf(stderr, "editor: %v\n", err)
		fs.Usage()
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if *dryRunFlag && *renameTextKeyPath == "" {
		err := errors.New("-dry-run requires -rename-text-key")
		fmt.Fprintf(stderr, "editor: %v\n", err)
		fs.Usage()
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if (*forceFlag || *assetsCheckFlag || *resourcesFlag) && *assetsPath == "" {
		err := errors.New("-force, -assets-check, and -resources require -assets")
		fmt.Fprintf(stderr, "editor: %v\n", err)
		fs.Usage()
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if *forceFlag && *assetsCheckFlag {
		err := errors.New("-force and -assets-check cannot be used together")
		fmt.Fprintf(stderr, "editor: %v\n", err)
		fs.Usage()
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if (*buildHookFlag == "") != (*buildInfoFlag == "") {
		err := errors.New("-build-hook and -build-info must be used together")
		fmt.Fprintf(stderr, "editor: %v\n", err)
		fs.Usage()
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if *buildHookFlag != "" {
		phase := editor.BuildHookPhase(*buildHookFlag)
		var err error
		switch {
		case !phase.Valid():
			err = fmt.Errorf("-build-hook %q must be before or after", *buildHookFlag)
		case fs.NArg() > 0:
			err = fmt.Errorf("-build-hook takes no arguments, got %d", fs.NArg())
		}
		if err != nil {
			fmt.Fprintf(stderr, "editor: %v\n", err)
			fs.Usage()
			return fmt.Errorf("%w: %w", errUsage, err)
		}
		out := opts.Stdout
		if out == nil {
			out = os.Stdout
		}
		return runBuildHooks(phase, *buildInfoFlag, opts, out, stderr)
	}
	if *schemaFlag {
		if fs.NArg() > 0 {
			err := fmt.Errorf("-schema takes no arguments, got %d", fs.NArg())
			fmt.Fprintf(stderr, "editor: %v\n", err)
			fs.Usage()
			return fmt.Errorf("%w: %w", errUsage, err)
		}
		out := opts.Stdout
		if out == nil {
			out = os.Stdout
		}
		return writeSchema(out, opts.Components)
	}
	if *checkPath != "" {
		if fs.NArg() > 0 {
			err := fmt.Errorf("-check takes no extra arguments, got %d", fs.NArg())
			fmt.Fprintf(stderr, "editor: %v\n", err)
			fs.Usage()
			return fmt.Errorf("%w: %w", errUsage, err)
		}
		out := opts.Stdout
		if out == nil {
			out = os.Stdout
		}
		return checkDir(*checkPath, opts, out, stderr)
	}
	if *renameTextKeyPath != "" {
		if fs.NArg() != 2 {
			err := fmt.Errorf("-rename-text-key expects the old text key and new text key, got %d arguments", fs.NArg())
			fmt.Fprintf(stderr, "editor: %v\n", err)
			fs.Usage()
			return fmt.Errorf("%w: %w", errUsage, err)
		}
		out := opts.Stdout
		if out == nil {
			out = os.Stdout
		}
		return renameTextKeyDir(*renameTextKeyPath, fs.Arg(0), fs.Arg(1), *dryRunFlag, opts, out)
	}
	if *assetsPath != "" {
		if fs.NArg() > 0 {
			err := fmt.Errorf("-assets takes no extra arguments, got %d", fs.NArg())
			fmt.Fprintf(stderr, "editor: %v\n", err)
			fs.Usage()
			return fmt.Errorf("%w: %w", errUsage, err)
		}
		out := opts.Stdout
		if out == nil {
			out = os.Stdout
		}
		return buildAssets(*assetsPath, *forceFlag, *assetsCheckFlag, *resourcesFlag, opts, out, stderr)
	}
	if fs.NArg() > 3 {
		err := fmt.Errorf("expected at most a project or scene file, a clip file and an object ID, got %d arguments", fs.NArg())
		fmt.Fprintf(stderr, "editor: %v\n", err)
		fs.Usage()
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	opts.Library = *lib
	ed, err := New(opts)
	if err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		rest = []string{"."}
	}
	if err := Open(ed, rest); err != nil {
		return err
	}
	if opts.RequirePlugins {
		projectDir := ""
		if ed.ProjectPath != "" {
			projectDir = filepath.Dir(ed.ProjectPath)
		}
		var problems []editor.PluginProblem
		for _, p := range ed.PluginProblems() {
			if p.Kind == editor.PluginProblemMissing && p.Module == "" && scriptplugin.HasProjectPlugin(projectDir, p.Name) {
				continue
			}
			problems = append(problems, p)
		}
		if len(problems) > 0 {
			parts := make([]string, len(problems))
			for i, p := range problems {
				parts[i] = p.String()
			}
			return fmt.Errorf("%s has editor plugin problems: %s", ed.ProjectPath, strings.Join(parts, "; "))
		}
	}
	if launch == nil {
		w, h := opts.WindowWidth, opts.WindowHeight
		if w <= 0 || h <= 0 {
			w, h = DefaultWindowWidth, DefaultWindowHeight
		}
		launch = func(ed *editor.Editor) { show(ed, w, h) }
	}
	launch(ed)
	return nil
}

// Main is a game's editor command: it runs Run with the process's arguments and opts, and exits with status 2 for a usage error and 1 for any other, after printing it.
func Main(opts Options) {
	err := Run(os.Args[1:], opts, os.Stderr, nil)
	switch {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
		os.Exit(0)
	case errors.Is(err, errUsage):
		os.Exit(2)
	default:
		fmt.Fprintf(os.Stderr, "editor: %v\n", err)
		os.Exit(1)
	}
}
