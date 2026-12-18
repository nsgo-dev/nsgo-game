// Command apidiffcheck compares the exported APIs of the module at two
// checkouts. It is intentionally separate from the game module so CI can pin
// the apidiff tool without adding it to the runtime dependency graph.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	apiMovesFormatVer    = 1
	labelBreaking        = "breaking"
	labelAllowedLog      = "allowed by changelog"
	labelAllowedDeprecat = "allowed: deprecated in last release"
)

type packageStatus struct {
	path   string
	status string
}

type apiMove struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

type apiMoveManifest struct {
	Version int       `yaml:"version"`
	Moves   []apiMove `yaml:"moves"`
}

type packageEntry struct {
	path    string
	movedTo string
	status  string
	label   string
	body    string
	changes string
}

func (e packageEntry) heading() string {
	if e.movedTo != "" {
		return fmt.Sprintf("%s -> %s (%s, %s)", e.path, e.movedTo, e.status, e.label)
	}
	return fmt.Sprintf("%s (%s, %s)", e.path, e.status, e.label)
}

func (e packageEntry) summary() string {
	n := countChangeLines(e.changes)
	switch {
	case e.movedTo != "" && n > 0:
		return fmt.Sprintf("moved to `%s` with %d incompatible API change(s)", e.movedTo, n)
	case e.movedTo != "":
		return fmt.Sprintf("moved to `%s`", e.movedTo)
	case n == 0 && e.body != "":
		return strings.TrimSuffix(e.body, ".")
	case n == 1:
		return "1 incompatible API change"
	default:
		return fmt.Sprintf("%d incompatible API changes", n)
	}
}

func countChangeLines(changes string) int {
	n := 0
	for _, line := range strings.Split(changes, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "- ") {
			n++
		}
	}
	return n
}

type compareResult struct {
	report     string
	breaking   bool
	disallowed bool
	entries    []packageEntry
}

func main() {
	base := flag.String("base", "", "base checkout directory")
	head := flag.String("head", ".", "head checkout directory")
	lastRelease := flag.String("last-release", "", "last release tag checkout directory, used to check Deprecated: notices on stable packages")
	tool := flag.String("apidiff", "apidiff", "apidiff executable")
	out := flag.String("out", "", "report file, or stdout when empty")
	githubOutput := flag.String("github-output", "", "file (such as $GITHUB_OUTPUT) to append breaking= and disallowed= outputs to")
	releaseNotes := flag.String("release-notes", "", "release notes Markdown file to insert the API summary into under ### Changed")
	baseLabel := flag.String("base-label", "", "optional label for the base revision in release notes, such as a release tag")
	flag.Parse()
	if strings.TrimSpace(*base) == "" {
		fatal(errors.New("-base is required"))
	}
	baseAbs, err := filepath.Abs(*base)
	if err != nil {
		fatal(err)
	}
	headAbs, err := filepath.Abs(*head)
	if err != nil {
		fatal(err)
	}
	if err := validateDirs(baseAbs, headAbs); err != nil {
		fatal(err)
	}
	lastReleaseAbs := ""
	if strings.TrimSpace(*lastRelease) != "" {
		lastReleaseAbs, err = filepath.Abs(*lastRelease)
		if err != nil {
			fatal(err)
		}
	}
	stabilityPath := func(root string) string {
		p := filepath.Join(root, "docs", "public", "en", "stability.md")
		if _, err := os.Stat(p); err == nil {
			return p
		}
		return filepath.Join(root, "docs", "en", "stability.md")
	}
	basePackages, err := readStability(stabilityPath(baseAbs))
	if err != nil {
		fatal(err)
	}
	headPackages, err := readStability(stabilityPath(headAbs))
	if err != nil {
		fatal(err)
	}
	moves, err := readMoves(filepath.Join(headAbs, "internal", "repocheck", "api-moves.yaml"))
	if err != nil {
		fatal(err)
	}
	res, err := compare(basePackages, headPackages, moves, baseAbs, headAbs, lastReleaseAbs, *tool)
	if err != nil {
		fatal(err)
	}
	if *out == "" {
		fmt.Print(res.report)
	} else if err := os.WriteFile(*out, []byte(res.report), 0o644); err != nil {
		fatal(err)
	}
	if strings.TrimSpace(*releaseNotes) != "" {
		if err := insertIntoReleaseNotes(*releaseNotes, *baseLabel, res); err != nil {
			fatal(err)
		}
	}
	if strings.TrimSpace(*githubOutput) != "" {
		if err := writeGithubOutput(*githubOutput, res); err != nil {
			fatal(err)
		}
	}
	if res.disallowed {
		os.Exit(2)
	}
}

func writeGithubOutput(path string, res compareResult) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("open github output %s: %w", path, err)
	}
	_, werr := fmt.Fprintf(f, "breaking=%t\ndisallowed=%t\n", res.breaking, res.disallowed)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write github output %s: %w", path, werr)
	}
	return nil
}

func validateDirs(base, head string) error {
	if filepath.Clean(base) == filepath.Clean(head) {
		return errors.New("base and head checkouts must be different directories")
	}
	return nil
}

func readStability(file string) ([]packageStatus, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read stability table: %w", err)
	}
	var out []packageStatus
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		fields := strings.Split(line, "|")
		if len(fields) < 4 {
			continue
		}
		pkg := strings.Trim(strings.TrimSpace(fields[1]), "`")
		status := strings.TrimSpace(fields[2])
		if pkg == "" || (status != "Stable" && status != "Experimental") {
			continue
		}
		out = append(out, packageStatus{path: pkg, status: strings.ToLower(status)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, nil
}

func readMoves(file string) (map[string]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read API moves: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var manifest apiMoveManifest
	if err := dec.Decode(&manifest); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("parse API moves: empty document (expected version: 1)")
		}
		return nil, fmt.Errorf("parse API moves: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("parse API moves: unexpected trailing YAML document")
	}
	if manifest.Version != apiMovesFormatVer {
		return nil, fmt.Errorf("parse API moves: unsupported version %d (expected %d)", manifest.Version, apiMovesFormatVer)
	}
	moves := make(map[string]string, len(manifest.Moves))
	for _, move := range manifest.Moves {
		if move.From == "" || move.To == "" {
			return nil, errors.New("API moves require non-empty from and to paths")
		}
		if move.From == move.To {
			return nil, fmt.Errorf("API move %q cannot point to itself", move.From)
		}
		if _, dup := moves[move.From]; dup {
			return nil, fmt.Errorf("duplicate API move for %q", move.From)
		}
		moves[move.From] = move.To
	}
	return moves, nil
}

func compare(basePackages, headPackages []packageStatus, moves map[string]string, base, head, lastRelease, tool string) (compareResult, error) {
	tmp, err := os.MkdirTemp("", "game-apidiff-")
	if err != nil {
		return compareResult{}, err
	}
	defer os.RemoveAll(tmp)
	baseModule, err := rootModulePath(base)
	if err != nil {
		return compareResult{}, err
	}
	headModule, err := rootModulePath(head)
	if err != nil {
		return compareResult{}, err
	}

	statuses := make(map[string]string, len(basePackages)+len(headPackages))
	paths := make(map[string]bool, len(basePackages)+len(headPackages))
	for _, p := range basePackages {
		statuses[p.path] = p.status
		paths[p.path] = true
	}
	for _, p := range headPackages {
		if _, ok := statuses[p.path]; !ok {
			statuses[p.path] = p.status
		}
		paths[p.path] = true
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)

	var res compareResult
	for _, packagePath := range ordered {
		status := statuses[packagePath]
		if !packagePresent(base, packagePath) {
			continue
		}
		headPath := packagePath
		moved := false
		if !packagePresent(head, headPath) {
			if target, ok := moves[packagePath]; ok && packagePresent(head, target) {
				headPath = target
				moved = true
			} else {
				res.breaking = true
				label := labelBreaking
				allowed := false
				if status == "stable" {
					dep, err := packageDeprecatedInRelease(lastRelease, packagePath)
					if err != nil {
						return compareResult{}, err
					}
					if dep {
						allowed = true
						label = labelAllowedDeprecat
					}
				} else if hasChangelog(head, packagePath) {
					allowed = true
					label = labelAllowedLog
				}
				if !allowed {
					res.disallowed = true
				}
				res.entries = append(res.entries, packageEntry{
					path:   packagePath,
					status: status,
					label:  label,
					body:   "Package removed.",
				})
				continue
			}
		}

		importPath := moduleImportPath(baseModule, packagePath)
		headImportPath := moduleImportPath(headModule, headPath)
		baseFile := filepath.Join(tmp, "base-"+safeName(packagePath)+".api")
		headFile := filepath.Join(tmp, "head-"+safeName(headPath)+".api")
		if err := writeExport(tool, base, importPath, baseFile); err != nil {
			return compareResult{}, err
		}
		if err := writeExport(tool, head, headImportPath, headFile); err != nil {
			return compareResult{}, err
		}
		changes, err := incompatibleChanges(tool, baseFile, headFile)
		if err != nil {
			return compareResult{}, err
		}
		changes = dropModuleMoves(changes, baseModule, headModule)
		hasSymbolChanges := strings.TrimSpace(changes) != ""
		if !moved && !hasSymbolChanges {
			continue
		}

		res.breaking = true
		label := labelBreaking
		allowed := false
		if status == "stable" {
			dep := true
			if moved {
				dep, err = packageDeprecatedInRelease(lastRelease, packagePath)
				if err != nil {
					return compareResult{}, err
				}
			}
			if dep && hasSymbolChanges {
				dep, err = allDeprecatedInRelease(lastRelease, packagePath, changes)
				if err != nil {
					return compareResult{}, err
				}
			}
			if dep {
				allowed = true
				label = labelAllowedDeprecat
			}
		} else if hasChangelog(head, packagePath) {
			allowed = true
			label = labelAllowedLog
		}
		if !allowed {
			res.disallowed = true
		}

		entry := packageEntry{
			path:    packagePath,
			status:  status,
			label:   label,
			changes: changes,
		}
		if moved {
			entry.movedTo = headPath
			entry.body = fmt.Sprintf("Package moved from `%s` to `%s`.", packagePath, headPath)
		}
		res.entries = append(res.entries, entry)
	}

	res.report = renderReport(res)
	return res, nil
}

func renderReport(res compareResult) string {
	var b strings.Builder
	b.WriteString("# Exported API comparison\n\n")
	if !res.breaking {
		b.WriteString("No incompatible exported API changes.\n")
		return b.String()
	}
	for _, entry := range res.entries {
		b.WriteString("## ")
		b.WriteString(entry.heading())
		b.WriteString("\n\n")
		if entry.body != "" {
			b.WriteString(entry.body)
			b.WriteString("\n\n")
		}
		if strings.TrimSpace(entry.changes) != "" {
			b.WriteString("```text\n")
			b.WriteString(entry.changes)
			if !strings.HasSuffix(entry.changes, "\n") {
				b.WriteString("\n")
			}
			b.WriteString("```\n\n")
		}
	}
	return b.String()
}

// moduleImportPath is packagePath (game, game/pkg/...) as an import path in the module at modulePath.
func moduleImportPath(modulePath, packagePath string) string {
	if packagePath == "game" {
		return modulePath
	}
	return modulePath + strings.TrimPrefix(packagePath, "game")
}

// dropModuleMoves removes from apidiff's report the changes that only rename baseModule to headModule, such as a parameter whose type moved with the module, so the move from github.com/nsgo-dev/game is not reported as every signature changing.
func dropModuleMoves(changes, baseModule, headModule string) string {
	if baseModule == headModule {
		return changes
	}
	var kept []string
	for _, line := range strings.SplitAfter(changes, "\n") {
		if !onlyModuleMove(strings.TrimRight(line, "\n"), baseModule, headModule) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

// onlyModuleMove reports whether line is "...changed from A to B" where B is A with baseModule renamed to headModule. A and B may hold " to " themselves (a parameter named to), so every split is tried; apidiff cuts long values with "...", so a cut side is compared up to the shorter cut.
func onlyModuleMove(line, baseModule, headModule string) bool {
	_, rest, ok := strings.Cut(line, "changed from ")
	if !ok {
		return false
	}
	for i := 0; ; {
		j := strings.Index(rest[i:], " to ")
		if j < 0 {
			return false
		}
		from := strings.ReplaceAll(rest[:i+j], baseModule, headModule)
		to := rest[i+j+len(" to "):]
		if from == to {
			return true
		}
		fromCut, toCut := strings.HasSuffix(from, "..."), strings.HasSuffix(to, "...")
		if fromCut || toCut {
			f, t := strings.TrimSuffix(from, "..."), strings.TrimSuffix(to, "...")
			n := min(len(f), len(t))
			if n > 0 && f[:n] == t[:n] {
				return true
			}
		}
		i += j + len(" to ")
	}
}

// rootModulePath reads the module path from root's go.mod, so a comparison across the move from github.com/nsgo-dev/game exports each side under its own path.
func rootModulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod names no module", root)
}

func packageDir(root, packagePath string) string {
	if packagePath == "game" {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(packagePath, "game/")))
}

func packagePresent(root, packagePath string) bool {
	entries, err := os.ReadDir(packageDir(root, packagePath))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			return true
		}
	}
	return false
}

// hasChangelog reports whether a changelog.d fragment under root has a bullet under "### Changed" or "### Removed" naming pkg in backticks, by its stability-table path (`game/pkg/editor`), its path without the game/pkg/ prefix (`editor`) or the form the fragments README uses (`game/editor`). CHANGELOG.md does not count: it names every package an earlier release changed, so it would excuse any new break.
func hasChangelog(root, pkg string) bool {
	names := []string{pkg}
	if short, ok := strings.CutPrefix(pkg, "game/pkg/"); ok {
		names = append(names, "pkg/"+short, short, "game/"+short)
	} else if short, ok := strings.CutPrefix(pkg, "game/"); ok {
		names = append(names, short)
	}
	entries, err := os.ReadDir(filepath.Join(root, ".github", "changelog.d"))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == "README.md" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, ".github", "changelog.d", entry.Name()))
		if err != nil {
			continue
		}
		section := ""
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if heading, ok := strings.CutPrefix(line, "### "); ok {
				section = strings.TrimSpace(heading)
				continue
			}
			if (section != "Changed" && section != "Removed") || !strings.HasPrefix(line, "- ") {
				continue
			}
			for _, name := range names {
				if strings.Contains(line, "`"+name+"`") {
					return true
				}
			}
		}
	}
	return false
}

func writeExport(tool, dir, importPath, output string) error {
	cmd := exec.Command(tool, "-w", output, importPath)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if data, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("apidiff export %s in %s: %w\n%s", importPath, dir, err, data)
	}
	return nil
}

func incompatibleChanges(tool, base, head string) (string, error) {
	cmd := exec.Command(tool, "-incompatible", base, head)
	data, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("apidiff compare %s and %s: %w\n%s", base, head, err, data)
	}
	return string(data), nil
}

func safeName(path string) string {
	return strings.NewReplacer("/", "-", "\\", "-", "`", "").Replace(path)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "apidiffcheck:", err)
	os.Exit(1)
}
