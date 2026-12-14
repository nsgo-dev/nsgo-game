package main

import (
	"bufio"
	"bytes"
	"fmt"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// windowsScope is what Test (Windows) tests on a pull request: Root, the package patterns of the root module it passes to go tool nsgo test, and Tools, the patterns of the tools module, relative to tools/. Either is empty when the change can affect none of its packages on Windows.
type windowsScope struct {
	Root, Tools []string
}

// windowsAll is the whole Windows suite: every package of the root and tools modules.
var windowsAll = windowsScope{Root: []string{"./..."}, Tools: []string{"./..."}}

// windowsLayout is what selectWindows reads: the repository's directories, the directories each tested package's test binary loads (deps, keyed by the tested package's directory), and facing, which reports whether a changed Go file is Windows-facing (windowsFacingSource).
type windowsLayout struct {
	layout
	facing func(file string) bool
}

// windowsFacingImports are the packages through which Go code behaves differently on Windows: the file system (separators, drive letters, case, open files that cannot be removed or renamed over, permissions), processes and their executables' .exe suffix, signals, users, sockets and runtime.GOOS; and NSGo's packages backed by the system: the GPU (Direct3D on Windows, where pkg/scenemodel's and pkg/render3d's hardware tests compile every shader), audio, gamepads, the desktop and the updater. golang.org/x/sys/ is matched as a prefix.
var windowsFacingImports = []string{
	"net",
	"os",
	"os/exec",
	"os/signal",
	"os/user",
	"path/filepath",
	"runtime",
	"syscall",
	"github.com/nsgo-dev/nsgo/audio",
	"github.com/nsgo-dev/nsgo/base/dock",
	"github.com/nsgo-dev/nsgo/base/dragdrop",
	"github.com/nsgo-dev/nsgo/desktop",
	"github.com/nsgo-dev/nsgo/gamepad",
	"github.com/nsgo-dev/nsgo/gpu",
	"github.com/nsgo-dev/nsgo/updater",
}

// selectWindows returns the packages of the root and tools modules that Test (Windows) tests for a pull request changing paths. Test (Linux) runs both modules' whole suites on every such pull request, so on Windows a pull request only has to run what can fail on Windows alone, and that takes code whose behavior differs there: a Go file that is built for Windows but not Linux or the other way round, or that imports one of windowsFacingImports, at the base or the head (windowsFacingSource). So documentation, other workflows, a Go file that is not Windows-facing and a file that is not Go (data, assets, embedded files, read by the same code on both systems) select nothing; the files in allExamplePaths (the toolchain, every dependency and NSGo's version, and the CI workflow that defines the job), internal/ciscope/, .github/ outside .github/workflows/, and a file belonging to the root module as a whole select everything; a Windows-facing Go file selects every tested package whose test binary loads its package, and a nested module's go.mod or go.sum every tested package that loads anything in that module. load is called only when a change needs the package graph.
func selectWindows(paths []string, load func() (windowsLayout, error)) (windowsScope, error) {
	var owners []string
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		switch {
		case p == "" || isDoc(p):
			// The light lane's tests read documentation on Linux, and their reading does not depend on the system.
		case slices.Contains(allExamplePaths, p) || strings.HasPrefix(p, "internal/ciscope/"):
			return windowsAll, nil
		case strings.HasPrefix(p, ".github/workflows/"):
			// Another workflow's file cannot change what Test (Windows) runs.
		case strings.HasPrefix(p, ".github/"):
			return windowsAll, nil
		default:
			owners = append(owners, p)
		}
	}
	scope := windowsScope{Root: []string{}, Tools: []string{}}
	if len(owners) == 0 {
		return scope, nil
	}
	l, err := load()
	if err != nil {
		return windowsScope{}, err
	}
	var placed []owner
	for _, p := range owners {
		o := ownerOf(p, l.layout)
		switch {
		case o.module && o.dir == ".":
			return windowsAll, nil
		case o.module:
			placed = append(placed, o)
		case strings.HasSuffix(p, ".go") && l.facing(p):
			placed = append(placed, o)
		}
	}
	tested := make([]string, 0, len(l.deps))
	for dir := range l.deps {
		tested = append(tested, dir)
	}
	slices.Sort(tested)
	for _, dir := range tested {
		if !slices.ContainsFunc(placed, func(o owner) bool { return loads(l.deps[dir], o) }) {
			continue
		}
		switch rest, inTools := strings.CutPrefix(dir, "tools/"); {
		case inTools:
			scope.Tools = append(scope.Tools, "./"+rest)
		case dir == "tools":
			scope.Tools = append(scope.Tools, ".")
		case dir == ".":
			scope.Root = append(scope.Root, ".")
		default:
			scope.Root = append(scope.Root, "./"+dir)
		}
	}
	return scope, nil
}

// windowsFacingSource reports whether the Go file name with content src is Windows-facing: Go builds it for exactly one of windows/amd64 and linux/amd64 (by its name or its build constraints), or it imports one of windowsFacingImports. A file that does not parse counts as Windows-facing.
func windowsFacingSource(name string, src []byte) bool {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		return true
	}
	for _, im := range f.Imports {
		p := strings.Trim(im.Path.Value, "\"`")
		if slices.Contains(windowsFacingImports, p) || strings.HasPrefix(p, "golang.org/x/sys/") {
			return true
		}
	}
	return builtFor("windows", name, src) != builtFor("linux", name, src)
}

// builtFor reports whether Go builds the file name with content src for goos/amd64 with no build tags.
func builtFor(goos, name string, src []byte) bool {
	ctxt := build.Default
	ctxt.GOOS, ctxt.GOARCH, ctxt.CgoEnabled, ctxt.BuildTags = goos, "amd64", false, nil
	ctxt.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
	ok, err := ctxt.MatchFile(".", path.Base(name))
	return err != nil || ok
}

// loadWindowsLayout reads the repository's Go and go.mod directories at mergeBase and HEAD, lists every package of the root and tools modules with its tests for windows/amd64, as go tool nsgo test builds them on the Windows runner (cgo off, no tags), from the root of the go.work workspace, and judges a changed Go file by its copies at mergeBase and HEAD.
func loadWindowsLayout(mergeBase string) (windowsLayout, error) {
	l, err := loadDirs(mergeBase)
	if err != nil {
		return windowsLayout{}, err
	}
	root, err := os.Getwd()
	if err != nil {
		return windowsLayout{}, err
	}
	cmd := exec.Command("go", "list", "-deps", "-test", "-f", "{{.ImportPath}}\t{{.Dir}}\t{{.DepOnly}}\t{{join .Deps \" \"}}", "./...", "./tools/...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return windowsLayout{}, fmt.Errorf("go list for windows/amd64: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	type pkg struct {
		dir  string
		deps []string
	}
	dirOf := map[string]string{}
	var tested []pkg
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 0, 1<<20), 1<<26)
	for sc.Scan() {
		fields := strings.SplitN(sc.Text(), "\t", 4)
		if len(fields) != 4 {
			return windowsLayout{}, fmt.Errorf("go list for windows/amd64: unexpected line %q", sc.Text())
		}
		rel, err := filepath.Rel(root, fields[1])
		if fields[1] == "" || err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		rel = filepath.ToSlash(rel)
		dirOf[fields[0]] = rel
		// -deps marks the packages listed only as dependencies; the patterns' packages, their test variants and their test mains are the tested ones.
		if fields[2] == "false" {
			tested = append(tested, pkg{dir: rel, deps: strings.Fields(fields[3])})
		}
	}
	if err := sc.Err(); err != nil {
		return windowsLayout{}, err
	}
	for _, p := range tested {
		if l.deps[p.dir] == nil {
			l.deps[p.dir] = map[string]bool{p.dir: true}
		}
		for _, d := range p.deps {
			if dir, ok := dirOf[d]; ok {
				l.deps[p.dir][dir] = true
			}
		}
	}
	facing := func(file string) bool {
		for _, rev := range []string{mergeBase, "HEAD"} {
			if src, err := git("show", rev+":"+file); err == nil && windowsFacingSource(file, []byte(src)) {
				return true
			}
		}
		return false
	}
	return windowsLayout{layout: l, facing: facing}, nil
}
