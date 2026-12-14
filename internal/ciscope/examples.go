package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// allExamplePaths are files every example's CI run reads in a way no package graph shows: the root module and workspace files (the toolchain version, every dependency and the nsgo tool's version), and the CI workflow itself.
var allExamplePaths = []string{
	".github/workflows/ci.yml",
	"go.mod",
	"go.sum",
	"go.work",
	"go.work.sum",
}

// exampleExtraRoots are packages outside an example's module that the CI workflow builds or tests in that example's steps, so a change to anything they load runs the example as well: the game command, which checks every example's data and builds Cave Run's web bundle and mod kit and Field Medic's release build, and the packages the release build tag step tests with -tags release. Keep it in step with .github/workflows/ci.yml; what nightly.yml runs (NetArena's load test, Cave Run's Steam depots, the smoke runs) runs for every example each night.
var exampleExtraRoots = map[string][]string{
	"caverun":    {"cmd/game"},
	"fieldmedic": {"cmd/game", "pkg/physics", "pkg/physics3d", "pkg/tooling/devstate", "pkg/tooling/gamedebug", "pkg/tooling/hotreload"},
}

// depTargets are the platforms the CI workflow builds, tests or checks the examples for, as nsgo sets GOOS, GOARCH and CGO_ENABLED for them; each is loaded with and without the release tag, the only build tag the repository's files use besides platforms.
var depTargets = []struct{ goos, goarch, cgo string }{
	{"linux", "amd64", "0"},
	{"darwin", "arm64", "0"},
	{"windows", "amd64", "0"},
	{"android", "arm64", "0"},
	{"ios", "arm64", "1"},
	{"js", "wasm", "0"},
}

// layout is what selectExamples reads from the repository: the directories holding Go files or a go.mod at either end of the change, and for each example every repository directory its jobs load a package from.
type layout struct {
	goDirs, modDirs map[string]bool
	deps            map[string]map[string]bool
}

// owner is where a changed file belongs: the package in dir, or, when module is set, the module rooted at dir as a whole.
type owner struct {
	dir    string
	module bool
}

// selectExamples returns, sorted, the examples among names that a change to paths can affect. Documentation selects none and a file under examples/<name>/ selects that example; any other file belongs to a package (the nearest directory up from it holding Go files, outside testdata and directories Go ignores) or, for a go.mod or go.sum or a file in a module with no package above it, to a module, and selects every example whose jobs load that package or anything in that module. A file it cannot place, and the files in allExamplePaths, select every example. load is called only when a change needs the package graph.
func selectExamples(paths, names []string, load func() (layout, error)) ([]string, error) {
	selected := map[string]bool{}
	var owners []owner
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		switch {
		case p == "" || isDoc(p) || slices.Contains(fullDocs, p):
			// The examples' tests read no documentation; the CI workflow's light lane runs the tests that do.
		case slices.Contains(allExamplePaths, p) || strings.HasPrefix(p, "internal/ciscope/"):
			return names, nil
		case strings.HasPrefix(p, ".github/workflows/"):
			// Another workflow's file cannot change what the CI workflow runs for the examples.
		case strings.HasPrefix(p, ".github/"):
			return names, nil
		case strings.HasPrefix(p, "examples/"):
			name, _, inDir := strings.Cut(strings.TrimPrefix(p, "examples/"), "/")
			if !inDir || !slices.Contains(names, name) {
				return names, nil
			}
			selected[name] = true
		default:
			owners = append(owners, owner{dir: p})
		}
	}
	if len(owners) > 0 {
		l, err := load()
		if err != nil {
			return nil, err
		}
		for _, o := range owners {
			o = ownerOf(o.dir, l)
			if o.module && o.dir == "." {
				return names, nil
			}
			for _, name := range names {
				if loads(l.deps[name], o) {
					selected[name] = true
				}
			}
		}
	}
	out := []string{}
	for _, name := range names {
		if selected[name] {
			out = append(out, name)
		}
	}
	return out, nil
}

// ownerOf returns the package or module the file p belongs to in l.
func ownerOf(p string, l layout) owner {
	dir := path.Dir(p)
	// Go builds nothing from testdata or a directory whose name begins with . or _, so a file there is an input of the package above it.
	ignored := false
	parts := strings.Split(dir, "/")
	for i, part := range parts {
		if part == "testdata" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
			dir, ignored = path.Join(parts[:i]...), true
			if dir == "" {
				dir = "."
			}
			break
		}
	}
	if !ignored {
		if base := path.Base(p); base == "go.mod" || base == "go.sum" {
			return owner{dir: dir, module: true}
		}
	}
	for {
		if l.goDirs[dir] {
			return owner{dir: dir}
		}
		if l.modDirs[dir] || dir == "." {
			return owner{dir: dir, module: true}
		}
		dir = path.Dir(dir)
	}
}

// loads reports whether deps, the directories an example's jobs load packages from, include o's package or anything in o's module.
func loads(deps map[string]bool, o owner) bool {
	if !o.module {
		return deps[o.dir]
	}
	for d := range deps {
		if d == o.dir || strings.HasPrefix(d, o.dir+"/") {
			return true
		}
	}
	return false
}

// exampleModules returns, sorted, the names of the directories under examples/ that hold a go.mod.
func exampleModules() ([]string, error) {
	mods, err := filepath.Glob("examples/*/go.mod")
	if err != nil {
		return nil, err
	}
	if len(mods) == 0 {
		return nil, errors.New("ciscope: no examples/*/go.mod; run it from the repository root")
	}
	var names []string
	for _, m := range mods {
		names = append(names, filepath.Base(filepath.Dir(m)))
	}
	slices.Sort(names)
	return names, nil
}

// loadDirs returns a layout holding the repository's directories with Go files and with a go.mod at mergeBase and HEAD, and no deps yet.
func loadDirs(mergeBase string) (layout, error) {
	l := layout{goDirs: map[string]bool{}, modDirs: map[string]bool{}, deps: map[string]map[string]bool{}}
	for _, rev := range []string{mergeBase, "HEAD"} {
		out, err := git("ls-tree", "-r", "--name-only", "-z", rev)
		if err != nil {
			return layout{}, err
		}
		for _, f := range strings.Split(out, "\x00") {
			switch {
			case strings.HasSuffix(f, ".go"):
				l.goDirs[path.Dir(f)] = true
			case path.Base(f) == "go.mod":
				l.modDirs[path.Dir(f)] = true
			}
		}
	}
	return l, nil
}

// loadLayout reads the repository's Go and go.mod directories at mergeBase and HEAD, and lists every example's packages, with their tests, and exampleExtraRoots with go list from the root of the go.work workspace for every target in depTargets.
func loadLayout(mergeBase string, names []string) (layout, error) {
	l, err := loadDirs(mergeBase)
	if err != nil {
		return layout{}, err
	}
	root, err := os.Getwd()
	if err != nil {
		return layout{}, err
	}
	patterns := []string{}
	for _, name := range names {
		l.deps[name] = map[string]bool{}
		patterns = append(patterns, "./examples/"+name+"/...")
	}
	extraOf := map[string][]string{}
	for name, dirs := range exampleExtraRoots {
		if !slices.Contains(names, name) {
			continue
		}
		for _, d := range dirs {
			if _, listed := extraOf[d]; !listed {
				patterns = append(patterns, "./"+d)
			}
			extraOf[d] = append(extraOf[d], name)
		}
	}
	// The targets load independently, so they run at once and their results are merged afterwards.
	type result struct {
		deps map[string]map[string]bool
		err  error
	}
	results := make(chan result)
	runs := 0
	for _, t := range depTargets {
		for _, tags := range []string{"", "release"} {
			runs++
			go func() {
				deps, err := listDeps(root, t.goos, t.goarch, t.cgo, tags, patterns, names, extraOf)
				results <- result{deps, err}
			}()
		}
	}
	var errs []error
	for range runs {
		r := <-results
		if r.err != nil {
			errs = append(errs, r.err)
			continue
		}
		for name, dirs := range r.deps {
			for d := range dirs {
				l.deps[name][d] = true
			}
		}
	}
	if len(errs) > 0 {
		return layout{}, errors.Join(errs...)
	}
	return l, nil
}

// listDeps runs go list -deps -test over patterns for one target and returns, for each example, the repository directories of the packages that root it (those in its module and its exampleExtraRoots) and of everything they load.
func listDeps(root, goos, goarch, cgo, tags string, patterns, names []string, extraOf map[string][]string) (map[string]map[string]bool, error) {
	args := []string{"list", "-deps", "-test", "-f", "{{.ImportPath}}\t{{.Dir}}\t{{join .Deps \" \"}}"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	cmd := exec.Command("go", append(args, patterns...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED="+cgo)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list for %s/%s (tags %q): %w: %s", goos, goarch, tags, err, strings.TrimSpace(stderr.String()))
	}
	type pkg struct {
		dir  string
		deps []string
	}
	dirOf := map[string]string{}
	var pkgs []pkg
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 0, 1<<20), 1<<26)
	for sc.Scan() {
		fields := strings.SplitN(sc.Text(), "\t", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("go list for %s/%s: unexpected line %q", goos, goarch, sc.Text())
		}
		rel, err := filepath.Rel(root, fields[1])
		if fields[1] == "" || err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		rel = filepath.ToSlash(rel)
		dirOf[fields[0]] = rel
		pkgs = append(pkgs, pkg{dir: rel, deps: strings.Fields(fields[2])})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	deps := map[string]map[string]bool{}
	for _, p := range pkgs {
		var roots []string
		if rest, ok := strings.CutPrefix(p.dir, "examples/"); ok {
			name, _, _ := strings.Cut(rest, "/")
			if slices.Contains(names, name) {
				roots = append(roots, name)
			}
		}
		roots = append(roots, extraOf[p.dir]...)
		for _, name := range roots {
			if deps[name] == nil {
				deps[name] = map[string]bool{}
			}
			deps[name][p.dir] = true
			for _, d := range p.deps {
				if dir, ok := dirOf[d]; ok {
					deps[name][dir] = true
				}
			}
		}
	}
	return deps, nil
}
