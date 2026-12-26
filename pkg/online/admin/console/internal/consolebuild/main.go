// Command consolebuild builds the operator console, the NSGo web app in pkg/online/admin/console/internal/web, and writes the files the console package embeds to pkg/online/admin/console/dist: the site nsgo build -target web writes, with its WebAssembly module kept only gzipped. It also writes pkg/online/admin/console/dist.inputs, the inputs the build was made from: the Go version, the version of every module the app links, and a hash of every file but tests in the directories of the repository's packages it links and under the app's directory; and then the build itself, the SHA-256 of every file it wrote to dist. With -check it builds nothing and fails when the sources' inputs differ from dist.inputs, or when dist is not the build dist.inputs records: a file missing (the page, the gzipped WebAssembly module or any other), one more, or one whose bytes differ. CI runs the check.
//
// The check compares inputs rather than rebuilding and comparing bytes because an NSGo web build is not the same on every host: the license notices it links name the Go standard library's license files by paths that follow the GOROOT layout (a Homebrew Go adds libexec/), and the notices file's name in the module differs between hosts.
//
// Run it through go generate ./pkg/online/admin/console or go run ./pkg/online/admin/console/internal/consolebuild [-check], from anywhere in the repository. The build runs with GOFLAGS cleared, so a GOFLAGS of the caller's (such as -gcflags) cannot change the module's bytes.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	appDir     = "pkg/online/admin/console/internal/web"
	distDir    = "pkg/online/admin/console/dist"
	inputsFile = "pkg/online/admin/console/dist.inputs"
	module     = "github.com/nsgo-dev/nsgo-game"
)

func main() {
	check := flag.Bool("check", false, "compare the sources' inputs with "+inputsFile+" instead of building")
	flag.Parse()
	if err := run(*check); err != nil {
		fmt.Fprintln(os.Stderr, "consolebuild:", err)
		os.Exit(1)
	}
}

func run(check bool) error {
	if err := chdirRoot(); err != nil {
		return err
	}
	want, err := inputs()
	if err != nil {
		return err
	}
	if check {
		have, err := os.ReadFile(inputsFile)
		if err != nil {
			return err
		}
		sources, built := splitBuilt(have)
		if !bytes.Equal(sources, want) {
			return fmt.Errorf("%s was built from other sources than these; run go generate ./pkg/online/admin/console and commit %s and %s:\n%s", distDir, distDir, inputsFile, lineDiff(string(sources), string(want)))
		}
		return checkBuild(distDir, built)
	}
	tmp, err := os.MkdirTemp("", "consolebuild-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	cmd := exec.Command("go", "tool", "nsgo", "build", "-target", "web", "-output", tmp, "./"+appDir)
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("nsgo build: %w", err)
	}
	site, err := findSite(tmp)
	if err != nil {
		return err
	}
	built, err := embedded(site)
	if err != nil {
		return err
	}
	if err := complete(built); err != nil {
		return err
	}
	if err := os.RemoveAll(distDir); err != nil {
		return err
	}
	for name, data := range built {
		p := filepath.Join(distDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	// The build regenerates the app's message catalog, so the inputs are read again after it.
	if want, err = inputs(); err != nil {
		return err
	}
	return os.WriteFile(inputsFile, append(want, builtLines(built)...), 0o644)
}

// builtPrefix starts each line of dist.inputs that records a file of the build.
const builtPrefix = "built "

// builtLines lists files, the build's files by their slash-separated paths under dist, one "built <name> <SHA-256>" line each in the order of the names.
func builtLines(files map[string][]byte) []byte {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(files)) {
		sum := sha256.Sum256(files[name])
		b.WriteString(builtPrefix + name + " " + hex.EncodeToString(sum[:]) + "\n")
	}
	return []byte(b.String())
}

// splitBuilt splits dist.inputs into the lines of the sources' inputs and the lines that record the build.
func splitBuilt(data []byte) (sources, built []byte) {
	for line := range strings.SplitAfterSeq(string(data), "\n") {
		if strings.HasPrefix(line, builtPrefix) {
			built = append(built, line...)
		} else {
			sources = append(sources, line...)
		}
	}
	return sources, built
}

// checkBuild reports an error unless dir holds exactly the build that built, the "built" lines of dist.inputs, records, and that build is complete.
func checkBuild(dir string, built []byte) error {
	files, err := readDir(dir)
	if err != nil {
		return fmt.Errorf("%s: %w; run go generate ./pkg/online/admin/console and commit it (git add -f %s if a global excludes file lists dist/)", dir, err, dir)
	}
	if err := complete(files); err != nil {
		return err
	}
	if got := builtLines(files); !bytes.Equal(got, built) {
		return fmt.Errorf("%s is not the build %s records; run go generate ./pkg/online/admin/console and commit both:\n%s", dir, inputsFile, lineDiff(string(built), string(got)))
	}
	return nil
}

// goNotice matches the heading of the build's license notices that names the Go the module was compiled with, from the VERSION file of its GOROOT.
var goNotice = regexp.MustCompile(`(?m)^Go runtime and standard library \((.+)\)$`)

// upstreamGo matches the version of a Go release from go.dev; a distribution's patched Go adds to it, such as "go1.27.5 (Red Hat 1.27.5-1.0.1.el9_9)".
var upstreamGo = regexp.MustCompile(`^go\d+(\.\d+)+((rc|beta)\d+)?$`)

// complete reports an error unless files, the build's files by their paths under dist, hold what package console serves, the page and the gzipped WebAssembly module, and an upstream Go compiled that module. Red Hat's Go reads /proc/sys/crypto/fips_enabled as a program starts and exits when that fails, as it always does in a browser, so a console it compiled leaves the page blank.
func complete(files map[string][]byte) error {
	if _, ok := files["index.html"]; !ok {
		return errors.New(distDir + " has no index.html; run go generate ./pkg/online/admin/console")
	}
	module, compiler := false, ""
	for name, data := range files {
		if strings.HasSuffix(name, ".wasm.gz") {
			module = true
		}
		if strings.HasPrefix(name, "THIRD_PARTY_NOTICES.") {
			if m := goNotice.FindSubmatch(data); m != nil {
				compiler = string(m[1])
			}
		}
	}
	if !module {
		return errors.New(distDir + " has no gzipped WebAssembly module; run go generate ./pkg/online/admin/console")
	}
	if compiler == "" {
		return errors.New("the build's THIRD_PARTY_NOTICES file does not name the Go that compiled it")
	}
	if !upstreamGo.MatchString(compiler) {
		return fmt.Errorf("the build was compiled with %s, not a Go release from go.dev, and may not start in a browser; run go generate ./pkg/online/admin/console with an upstream Go, such as with GOTOOLCHAIN set to go and the version in go.mod", compiler)
	}
	return nil
}

// inputs lists what the console's build is made from, one line each in a fixed order: the Go version go.mod names, every module the app links with its version, and the SHA-256 of every file but tests in the directories of the repository's packages it links and under the app's directory.
func inputs() ([]byte, error) {
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		return nil, err
	}
	var lines []string
	for line := range strings.SplitSeq(string(gomod), "\n") {
		if strings.HasPrefix(line, "go ") || strings.HasPrefix(line, "toolchain ") {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{.Path}} {{.Version}}{{end}}|{{.Dir}}", "./"+appDir)
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOOS=js", "GOARCH=wasm")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w\n%s", err, stderr.Bytes())
	}
	modules := map[string]bool{}
	dirs := map[string]bool{appDir: true}
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		mod, dir, _ := strings.Cut(line, "|")
		switch {
		case mod == "":
		case strings.HasPrefix(mod, module+" "):
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				return nil, err
			}
			dirs[filepath.ToSlash(rel)] = true
		default:
			modules["module "+mod] = true
		}
	}
	lines = append(lines, slices.Sorted(maps.Keys(modules))...)
	files := map[string]bool{}
	for dir := range dirs {
		err := filepath.WalkDir(filepath.FromSlash(dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				// The app's own tree is hashed whole; another package's directory only at its top.
				if p != filepath.FromSlash(dir) && (dir != appDir || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, "_test.go") {
				files[filepath.ToSlash(p)] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data, err := os.ReadFile(filepath.FromSlash(name))
		if err != nil {
			return nil, err
		}
		// Line endings are normalized, so a Windows checkout lists the same inputs.
		sum := sha256.Sum256(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
		lines = append(lines, "file "+name+" "+hex.EncodeToString(sum[:]))
	}
	return []byte("# The inputs of the embedded console build in dist/, written by internal/consolebuild.\n" + strings.Join(lines, "\n") + "\n"), nil
}

// lineDiff lists the lines only one of have and want holds.
func lineDiff(have, want string) string {
	in := func(s string) map[string]bool {
		m := map[string]bool{}
		for l := range strings.SplitSeq(s, "\n") {
			m[l] = true
		}
		return m
	}
	h, w := in(have), in(want)
	var out []string
	for l := range w {
		if !h[l] && l != "" {
			out = append(out, "  + "+l)
		}
	}
	for l := range h {
		if !w[l] && l != "" {
			out = append(out, "  - "+l)
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// chdirRoot changes to the repository root: the nearest directory, from the working one up, that holds the console's sources.
func chdirRoot() error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, appDir, "nsgo.yaml")); err == nil {
			return os.Chdir(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return errors.New("run inside the repository: no parent directory holds " + appDir)
		}
		dir = parent
	}
}

// findSite returns the directory under root that holds the built site's nsgo.json.
func findSite(root string) (string, error) {
	var site string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == "nsgo.json" && site == "" {
			site = filepath.Dir(p)
		}
		return nil
	})
	if err == nil && site == "" {
		err = errors.New("the build wrote no nsgo.json")
	}
	return site, err
}

// embedded reads the site's files the console embeds: every file but the raw and Brotli copies of the WebAssembly module, which a gzipped copy replaces.
func embedded(site string) (map[string][]byte, error) {
	files, err := readDir(site)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for name, data := range files {
		switch {
		case strings.HasSuffix(name, ".wasm"):
			if _, ok := files[name+".gz"]; !ok {
				return nil, fmt.Errorf("the build wrote %s without a gzipped copy", name)
			}
		case strings.HasSuffix(name, ".br"), strings.HasSuffix(name, ".zip"):
		default:
			out[name] = data
		}
	}
	return out, nil
}

// readDir reads every file under dir by its slash-separated path relative to dir.
func readDir(dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	return out, err
}
