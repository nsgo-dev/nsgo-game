package gamecli

import (
	"errors"
	"flag"
	"fmt"
	"go/build"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// mvCommand moves a file or directory of a project and rewrites every reference to it, as refs.PlanMove plans, renames a localization text key with -text-key, or renames a gameplay tag with -tag.
var mvCommand = &command{
	name:    "mv",
	args:    "<from> <to>",
	summary: "Move or rename a file, directory, text key (-text-key), or gameplay tag (-tag) and rewrite every reference to it, keeping the project index up to date",
	define:  defineMv,
	complete: map[string]completion{
		"": filePaths,
	},
}

// indexCommand assigns uids, follows files moved without the tools and writes the project index, as refs.PlanIndex plans.
var indexCommand = &command{
	name:    "index",
	args:    "[dir]",
	summary: "Give every scene and resource file a uid, point references at files moved without the tools, and write the project index",
	define:  defineIndex,
	complete: map[string]completion{
		"": filePaths,
	},
}

func defineMv(a *app, fs *flag.FlagSet) func() error {
	inArg := inFlag(fs, "", "project directory (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod)")
	dryRun := fs.Bool("dry-run", false, "print what would change without changing anything")
	textKey := fs.Bool("text-key", false, "rename a localization text key across screen files, YAML string tables, and registered data tables instead of moving a file")
	tagFlag := fs.Bool("tag", false, "rename a gameplay tag across the tag registry and YAML files instead of moving a file")

	return func() error {
		if *textKey && *tagFlag {
			return usagef("specify at most one of -text-key or -tag")
		}
		if fs.NArg() != 2 {
			if *textKey {
				return usagef("expected the old text key and new text key, got %d arguments", fs.NArg())
			}
			if *tagFlag {
				return usagef("expected the old tag and new tag, got %d arguments", fs.NArg())
			}
			return usagef("expected a file to move and where to move it, got %d arguments", fs.NArg())
		}
		dir, err := projectDir(*inArg)
		if err != nil {
			return err
		}
		if *textKey {
			root, inProject := editorcmd.ProjectRoot(dir)
			if inProject {
				run, ok, err := projectEditor(root)
				if err != nil {
					return err
				}
				if ok {
					return runOwnEditorRenameTextKey(a, root, run, dir, *dryRun, fs.Arg(0), fs.Arg(1))
				}
				if p, err := build.ImportDir(filepath.Join(root, "cmd", "editor"), 0); err == nil && p.Name == "main" {
					fmt.Fprintf(a.stderr, "mv: %s does not use package editorcmd, so it may not support -rename-text-key; renaming in screens and localization tables only without registered data tables\n", filepath.Join(root, "cmd", "editor"))
				}
			}
			plan, err := refs.PlanRenameTextKey(os.DirFS(dir), fs.Arg(0), fs.Arg(1))
			if err != nil {
				return err
			}
			return finishPlan(a.stdout, dir, plan, *dryRun)
		}
		if *tagFlag {
			plan, err := refs.PlanRenameTag(os.DirFS(dir), fs.Arg(0), fs.Arg(1))
			if err != nil {
				return err
			}
			return finishPlan(a.stdout, dir, plan, *dryRun)
		}
		from, err := projectPath(dir, fs.Arg(0))
		if err != nil {
			return err
		}
		to, err := projectPath(dir, fs.Arg(1))
		if err != nil {
			return err
		}
		plan, err := refs.PlanMove(os.DirFS(dir), from, to)
		if err != nil {
			return err
		}
		return finishPlan(a.stdout, dir, plan, *dryRun)
	}
}

func defineIndex(a *app, fs *flag.FlagSet) func() error {
	inArg := inFlag(fs, "", "project directory (alternative to the positional argument; defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod)")
	dryRun := fs.Bool("dry-run", false, "print what would change without changing anything")
	check := fs.Bool("check", false, "print what would change and fail when the index is out of date")
	rebuild := fs.Bool("rebuild", false, "treat an unparsable game.index.yaml (such as one with Git conflict markers) as absent and rebuild it from the project tree")

	return func() error {
		in := strings.TrimSpace(*inArg)
		switch {
		case in != "" && fs.NArg() > 0:
			return usagef("specify either -in or a positional directory, not both")
		case fs.NArg() > 1:
			return usagef("expected at most one directory, got %d", fs.NArg())
		case fs.NArg() == 1:
			in = fs.Arg(0)
		}
		dir, err := projectDir(in)
		if err != nil {
			return err
		}
		plan, err := refs.PlanIndex(os.DirFS(dir), refs.IndexOptions{Rebuild: *rebuild})
		if err != nil {
			return err
		}
		if plan.Empty() {
			fmt.Fprintln(a.stdout, "the index is up to date")
			return nil
		}
		if *check {
			if err := finishPlan(a.stdout, dir, plan, true); err != nil {
				return err
			}
			return errors.New("index is out of date; run game index")
		}
		return finishPlan(a.stdout, dir, plan, *dryRun)
	}
}

// finishPlan prints what plan changes in dir, naming files from the working directory, and makes the changes unless dryRun is set.
func finishPlan(w io.Writer, dir string, plan *refs.Plan, dryRun bool) error {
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
	for _, m := range plan.Moves {
		fmt.Fprintf(w, "move %s to %s\n", name(m.From), name(m.To))
	}
	for _, r := range plan.Updated {
		fmt.Fprintf(w, "%s:%d: update %s %q\n", name(r.File), r.Line, r.Field, r.Value)
	}
	for _, r := range plan.UpdatedTextKeys {
		fmt.Fprintf(w, "%s:%d: update %s %q\n", name(r.File), r.Line, r.Field, r.Key)
	}
	for _, r := range plan.UpdatedTags {
		fmt.Fprintf(w, "%s:%d: update %s %q\n", name(r.File), r.Line, r.Field, r.Tag)
	}
	for _, p := range plan.Assigned {
		fmt.Fprintf(w, "%s: add a uid\n", name(p))
	}
	for _, wr := range plan.Writes {
		fmt.Fprintf(w, "write %s\n", name(wr.Path))
	}
	if dryRun {
		return nil
	}
	return plan.Apply(dir)
}

// runOwnEditorRenameTextKey runs the project in root's own editor command with -rename-text-key on dir so registered data table `textkey` columns are rewritten alongside screens and YAML string tables.
func runOwnEditorRenameTextKey(a *app, root string, run []string, dir string, dryRun bool, from, to string) error {
	target := dir
	if filepath.Clean(target) == "." {
		target = "."
	} else {
		abs, err := filepath.Abs(target)
		if err != nil {
			return err
		}
		target = abs
	}
	cmd := append(slices.Clone(run), "-rename-text-key", target)
	if dryRun {
		cmd = append(cmd, "-dry-run")
	}
	cmd = append(cmd, "--", from, to)
	if err := a.goRun(root, cmd, a.stdout, a.stderr); err != nil {
		return fmt.Errorf("the project's editor (go %s in %s): %w", strings.Join(run, " "), root, err)
	}
	return nil
}

// projectDir returns in, when given, after checking it is a directory, or else the nearest directory at or above the working directory that holds game.yaml, nsgo.yaml or go.mod, or the working directory itself when none does.
func projectDir(in string) (string, error) {
	if in != "" {
		info, err := os.Stat(in)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s is not a directory", in)
		}
		return in, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for d := wd; ; {
		for _, marker := range []string{project.FileName, project.NSGoFileName, "go.mod"} {
			if _, err := os.Stat(filepath.Join(d, marker)); err == nil {
				return relToWD(wd, d), nil
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ".", nil
		}
		d = parent
	}
}

// relToWD returns dir relative to the working directory wd when it is wd or above it, so messages name files the way the person typed them.
func relToWD(wd, dir string) string {
	if rel, err := filepath.Rel(wd, dir); err == nil {
		return rel
	}
	return dir
}

// projectPath returns arg, a path from the working directory, as a slash-separated path from the project directory dir, or an error when it lies outside dir.
func projectPath(dir, arg string) (string, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absDir, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New(arg + " is not inside the project directory " + dir)
	}
	return filepath.ToSlash(rel), nil
}
