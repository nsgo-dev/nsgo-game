package gamecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/migrate"
)

// migrateCommand upgrades every file of a project that a format of pkg/tooling/migrate matches (game.yaml, scenes, cutscenes, replays, screens, tilesets, import/source sidecars and mod.yaml) to the version the engine writes, as migrate.Registry.Plan plans.
var migrateCommand = &command{
	name:        "migrate",
	args:        "[dir | file]",
	summary:     "Upgrade project files (game.yaml, scenes, cutscenes, replays, screens, tilesets, sidecars and mod.yaml) to the format versions this engine writes",
	define:      defineMigrate,
	prepareArgs: hoistFlags(map[string]bool{"check": false, "dry-run": false, "in": true, "to": true}),
	complete: map[string]completion{
		"": filePaths,
	},
}

func defineMigrate(a *app, fs *flag.FlagSet) func() error {
	inArg := inFlag(fs, "", "project directory or file (alternative to the positional argument; defaults to the current directory)")
	check := fs.Bool("check", false, "exit 1 if any file is behind its target version, without modifying anything")
	dryRun := fs.Bool("dry-run", false, "print the files that would be migrated without modifying them")
	targets := map[string]int{}
	fs.Func("to", "upgrade a format only as far as `format=version`, such as scene=3, instead of to its current version; repeat it for more formats", func(s string) error {
		name, v, ok := strings.Cut(s, "=")
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if !ok || strings.TrimSpace(name) == "" || err != nil {
			return fmt.Errorf("want format=version, such as scene=3, got %q", s)
		}
		targets[strings.TrimSpace(name)] = n
		return nil
	})

	return func() error {
		if *check && *dryRun {
			return usagef("-check and -dry-run cannot be combined")
		}
		target := strings.TrimSpace(*inArg)
		switch {
		case target != "" && fs.NArg() > 0:
			return usagef("specify either -in or a positional path, not both")
		case fs.NArg() > 1:
			return usagef("expected at most one project directory or file, got %d", fs.NArg())
		case fs.NArg() == 1:
			target = fs.Arg(0)
		case target == "":
			target = "."
		}
		info, err := os.Stat(target)
		if err != nil {
			return err
		}
		root, single := target, ""
		if !info.IsDir() {
			root, single = filepath.Dir(target), filepath.Base(target)
		}
		reg, err := migrate.Builtin(func(name, plugin string) (string, error) {
			return resolveMigratedPluginModule(a, filepath.Join(root, filepath.Dir(filepath.FromSlash(name))), plugin)
		})
		if err != nil {
			return err
		}
		if err := reg.CheckTargets(targets); err != nil {
			return usagef("-to: %v", err)
		}

		var results []migrate.Result
		if single != "" {
			data, err := os.ReadFile(target)
			if err != nil {
				return err
			}
			res, err := reg.Migrate(single, data, targets)
			if err != nil {
				if root != "." {
					return fmt.Errorf("in %s: %w", root, err)
				}
				return err
			}
			if res.Changed && res.TargetName != "" && res.TargetName != res.Name {
				dest := filepath.Join(root, filepath.FromSlash(res.TargetName))
				if _, statErr := os.Stat(dest); statErr == nil {
					return fmt.Errorf("%s: cannot rename to %s: destination already exists", filepath.Join(root, filepath.FromSlash(res.Name)), dest)
				}
			}
			results = []migrate.Result{res}
		} else {
			results, err = reg.Plan(os.DirFS(root), targets)
			if err != nil {
				if root != "." {
					return fmt.Errorf("in %s, fix these first; nothing was migrated:\n%w", root, err)
				}
				return fmt.Errorf("fix these first; nothing was migrated:\n%w", err)
			}
		}
		return finishMigrate(a.stdout, root, single != "", results, *check, *dryRun)
	}
}

// finishMigrate reports results, the plan for the files under root, and writes the changed ones unless check or dryRun is set. In check mode it fails when any file is behind.
func finishMigrate(w io.Writer, root string, single bool, results []migrate.Result, check, dryRun bool) error {
	srcPath := func(r migrate.Result) string { return filepath.Join(root, filepath.FromSlash(r.Name)) }
	destPath := func(r migrate.Result) string {
		if r.TargetName != "" && r.TargetName != r.Name {
			return filepath.Join(root, filepath.FromSlash(r.TargetName))
		}
		return srcPath(r)
	}
	label := func(r migrate.Result) string {
		src, dst := srcPath(r), destPath(r)
		if dst != src {
			return src + " -> " + dst
		}
		return src
	}
	var behind []string
	changed := 0
	for _, r := range results {
		if !r.Changed {
			continue
		}
		changed++
		step := fmt.Sprintf("%s version %d to %d", r.Format, r.From, r.To)
		switch {
		case check:
			behind = append(behind, fmt.Sprintf("  %s: %s version %d is behind version %d", label(r), r.Format, r.From, r.To))
		case dryRun:
			fmt.Fprintf(w, "would migrate %s: %s\n", label(r), step)
		default:
			src, dst := srcPath(r), destPath(r)
			if err := writeMigratedFile(src, dst, r.Data); err != nil {
				return err
			}
			fmt.Fprintf(w, "migrated %s: %s\n", label(r), step)
		}
	}
	if check {
		if len(behind) > 0 {
			return fmt.Errorf("%d file(s) need migration (run 'game migrate'):\n%s", len(behind), strings.Join(behind, "\n"))
		}
		return nil
	}
	if single {
		if r := results[0]; !r.Changed {
			fmt.Fprintf(w, "%s is already at %s version %d\n", srcPath(r), r.Format, r.From)
		}
		return nil
	}
	upToDate := len(results) - changed
	switch {
	case len(results) == 0:
		fmt.Fprintf(w, "no files to migrate in %s\n", root)
	case dryRun:
		fmt.Fprintf(w, "%d file(s) would be migrated, %d up to date\n", changed, upToDate)
	default:
		fmt.Fprintf(w, "%d file(s) migrated, %d up to date\n", changed, upToDate)
	}
	return nil
}

// writeMigratedFile writes content atomically to dst, preserving src's file permissions, and removes src when dst differs from src.
func writeMigratedFile(src, dst string, content []byte) (err error) {
	if dst == src {
		return replaceFile(src, content)
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+"-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp.Name()))
		}
	}()
	_, werr := tmp.Write(content)
	if err := errors.Join(werr, tmp.Chmod(info.Mode().Perm()), tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// hoistFlags moves recognized flags written after positional arguments (such as `game plugin sync -check` or `game migrate dir -check`) in front of them so flag.FlagSet parses them cleanly. Unknown flags and anything after `--` are left in place.
func hoistFlags(takesValue map[string]bool) func([]string) []string {
	return func(args []string) []string {
		var flags, rest []string
		for i := 0; i < len(args); i++ {
			arg := args[i]
			if arg == "--" {
				rest = append(rest, args[i:]...)
				break
			}
			if !strings.HasPrefix(arg, "-") || arg == "-" {
				rest = append(rest, arg)
				continue
			}
			trimmed := strings.TrimLeft(arg, "-")
			name, _, hasEq := strings.Cut(trimmed, "=")
			needsVal, ok := takesValue[name]
			if !ok {
				rest = append(rest, arg)
				continue
			}
			flags = append(flags, arg)
			if needsVal && !hasEq && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
		return append(flags, rest...)
	}
}

// goModule matches the JSON objects emitted by `go list -m -json all`.
type goModule struct {
	Path    string    `json:"Path"`
	Version string    `json:"Version"`
	Main    bool      `json:"Main"`
	Dir     string    `json:"Dir"`
	Replace *goModule `json:"Replace"`
}

func (m goModule) effectiveDir() string {
	if m.Dir != "" {
		return m.Dir
	}
	if m.Replace != nil && m.Replace.Dir != "" {
		return m.Replace.Dir
	}
	return ""
}

func (m goModule) effectiveVersion() string {
	if m.Main {
		return "(local)"
	}
	if m.Replace != nil {
		if m.Replace.Version == "" {
			return "(devel)"
		}
		return m.Replace.Version
	}
	return m.Version
}

// readGoModPath parses the `module` directive from dir/go.mod, returning "" if absent.
func readGoModPath(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				return strings.Trim(fields[0], `"`)
			}
		}
	}
	return ""
}

// listGoModules runs `go list -m -json all` in dir and decodes every module entry.
func listGoModules(a *app, dir string) ([]goModule, error) {
	var stdout, stderr bytes.Buffer
	if err := a.goRun(dir, []string{"list", "-m", "-json", "all"}, &stdout, &stderr); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("go list -m -json all: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("go list -m -json all: %w", err)
	}
	dec := json.NewDecoder(&stdout)
	var mods []goModule
	for {
		var m goModule
		err := dec.Decode(&m)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse go list -m -json output: %w", err)
		}
		mods = append(mods, m)
	}
	return mods, nil
}

// resolveMigratedPluginModule finds the Go module path for a v1 editor.plugins name:
// first by checking plugin.yaml in every imported module from go.mod, then falling back
// to the project's own module path (hand-wired plugin).
func resolveMigratedPluginModule(a *app, dir, pluginName string) (string, error) {
	mainMod := readGoModPath(dir)
	absDir, _ := filepath.Abs(dir)
	if mods, err := listGoModules(a, dir); err == nil {
		if mainMod == "" {
			for _, mod := range mods {
				if mod.Main && absDir != "" && sameCleanPath(mod.effectiveDir(), absDir) {
					mainMod = mod.Path
					break
				}
			}
			if mainMod == "" {
				for _, mod := range mods {
					if mod.Main {
						mainMod = mod.Path
						break
					}
				}
			}
		}
		for _, mod := range mods {
			if mod.Path == mainMod {
				continue
			}
			modDir := mod.effectiveDir()
			if modDir == "" {
				continue
			}
			m, err := manifest.ParseFS(os.DirFS(modDir), ".")
			if err != nil {
				continue
			}
			if m.Name == pluginName {
				return m.Module, nil
			}
		}
	}
	if mainMod == "" {
		return "", fmt.Errorf("no go.mod found in %s to determine module path for hand-wired plugin %q", dir, pluginName)
	}
	return mainMod, nil
}

func sameCleanPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
