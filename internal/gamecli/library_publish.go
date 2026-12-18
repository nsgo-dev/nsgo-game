package gamecli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/semver"
	pluginmanifest "github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	gosemver "golang.org/x/mod/semver"
)

// libraryPublishOptions holds the parsed flags and target directory for `game library publish <dir>`.
type libraryPublishOptions struct {
	index          string
	targetDir      string
	version        string
	versionSet     bool
	source         string
	sourceSet      bool
	tags           string
	tagsSet        bool
	authors        string
	authorsSet     bool
	homepage       string
	homepageSet    bool
	icon           string
	iconSet        bool
	screenshots    string
	screenshotsSet bool
	openPR         bool
}

// runToolIn runs bin with args in dir, writing its output to stdout and stderr.
func runToolIn(dir, bin string, args []string, stdout, stderr io.Writer) error {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// libraryPublish validates a pack directory (via pack.yaml) or a Go plugin module directory (via plugin.yaml and go.mod), computes its digest, writes the new or updated entry to the local index deterministically, prints the unified diff, and optionally opens a pull request with gh when opts.openPR is true.
func libraryPublish(a *app, opts libraryPublishOptions) error {
	info, err := os.Stat(opts.targetDir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return usagef("%s is not a directory", opts.targetDir)
	}

	hasPack, err := statExists(filepath.Join(opts.targetDir, library.ManifestFileName))
	if err != nil {
		return err
	}
	hasPlugin, err := statExists(filepath.Join(opts.targetDir, pluginmanifest.FileName))
	if err != nil {
		return err
	}
	if hasPack && hasPlugin {
		return fmt.Errorf("%s holds both %s and %s; publish a pack or a plugin directory, not both", opts.targetDir, library.ManifestFileName, pluginmanifest.FileName)
	}
	if !hasPack && !hasPlugin {
		return fmt.Errorf("%s has neither %s nor %s", opts.targetDir, library.ManifestFileName, pluginmanifest.FileName)
	}

	indexArg := opts.index
	if indexArg == "" {
		defaultLocal := filepath.Join("library", library.IndexFileName)
		ok, err := statExists(defaultLocal)
		if err != nil {
			return err
		}
		if !ok {
			return usagef("publish needs -index, the local index file or directory to update")
		}
		indexArg = defaultLocal
	}
	indexFile, beforeBytes, idx, err := readIndexFileWithBytes(indexArg)
	if err != nil {
		return err
	}

	var res *library.PublishResult
	if hasPack {
		if opts.versionSet {
			return usagef("-version is for publishing a plugin; a pack's version comes from %s", library.ManifestFileName)
		}
		source := opts.source
		if !opts.sourceSet {
			rel, ok, err := relativePackSource(filepath.Dir(indexFile), opts.targetDir)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("pack directory %s is outside %s; move it inside the library or set -source", opts.targetDir, filepath.Dir(indexFile))
			}
			source = rel
		}
		pOpts := library.PublishPackOptions{Source: source}
		if opts.tagsSet {
			v := splitCSVFlag(opts.tags)
			pOpts.Tags = &v
		}
		if opts.authorsSet {
			v := splitCSVFlag(opts.authors)
			pOpts.Authors = &v
		}
		if opts.homepageSet {
			v := opts.homepage
			pOpts.Homepage = &v
		}
		if opts.iconSet {
			v := opts.icon
			pOpts.Icon = &v
		}
		if opts.screenshotsSet {
			v := splitCSVFlag(opts.screenshots)
			pOpts.Screenshots = &v
		}
		res, err = library.PublishPack(idx, os.DirFS(opts.targetDir), ".", pOpts)
		if err != nil {
			return err
		}
	} else {
		if opts.sourceSet {
			return usagef("-source is for publishing a pack; a plugin's module path comes from %s", pluginmanifest.FileName)
		}
		ver := opts.version
		if !opts.versionSet {
			detected, err := detectPluginGitVersion(a, opts.targetDir)
			if err != nil {
				return fmt.Errorf("plugin version is required: pass -version (such as -version 1.2.0) or tag HEAD with v<version> (%w)", err)
			}
			ver = detected
		}
		pOpts := library.PublishPluginOptions{Version: ver}
		if opts.tagsSet {
			v := splitCSVFlag(opts.tags)
			pOpts.Tags = &v
		}
		if opts.authorsSet {
			v := splitCSVFlag(opts.authors)
			pOpts.Authors = &v
		}
		if opts.homepageSet {
			v := opts.homepage
			pOpts.Homepage = &v
		}
		if opts.iconSet {
			v := opts.icon
			pOpts.Icon = &v
		}
		if opts.screenshotsSet {
			v := splitCSVFlag(opts.screenshots)
			pOpts.Screenshots = &v
		}
		res, err = library.PublishPlugin(idx, os.DirFS(opts.targetDir), ".", pOpts)
		if err != nil {
			return err
		}
	}

	if bytes.Equal(beforeBytes, res.Encoded) {
		if opts.openPR {
			return fmt.Errorf("no changes to %s; nothing to open a pull request for", indexFile)
		}
		fmt.Fprintf(a.stdout, "no changes to %s\n", indexFile)
		return nil
	}

	if err := replaceFile(indexFile, res.Encoded); err != nil {
		return err
	}
	if res.SignatureCleared {
		fmt.Fprintf(a.stderr, "note: cleared existing signature on %s because its kind, version or digest changed; re-sign with game library sign\n", res.Name)
	}

	label := diffFileLabel(indexFile)
	fmt.Fprint(a.stdout, unifiedDiff(label, string(beforeBytes), string(res.Encoded)))

	if opts.openPR {
		return publishOpenPR(a, indexFile, opts.targetDir, res)
	}
	return nil
}

// readIndexFileWithBytes reads the local index at index, returning its resolved file path, raw bytes and parsed Index.
func readIndexFileWithBytes(index string) (string, []byte, *library.Index, error) {
	if strings.HasPrefix(index, "https://") || strings.HasPrefix(index, "http://") {
		return "", nil, nil, usagef("-index must be a local index file or directory to change it, not %s", index)
	}
	file := index
	if info, err := os.Stat(index); err == nil && info.IsDir() {
		file = filepath.Join(index, library.IndexFileName)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", nil, nil, err
	}
	idx, err := library.ParseIndex(data)
	if err != nil {
		return "", nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	return file, data, idx, nil
}

// statExists reports whether p exists on disk.
func statExists(p string) (bool, error) {
	_, err := os.Stat(p)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// canonicalPath resolves p to an absolute path and follows symlinks when p exists, so macOS /var and /private/var compare cleanly.
func canonicalPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}

// relativePackSource returns packDir's slash-separated path relative to indexDir if packDir lies strictly inside indexDir.
func relativePackSource(indexDir, packDir string) (string, bool, error) {
	base, err := canonicalPath(indexDir)
	if err != nil {
		return "", false, err
	}
	target, err := canonicalPath(packDir)
	if err != nil {
		return "", false, err
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return "", false, nil
	}
	relSlash := filepath.ToSlash(rel)
	if relSlash == "." || relSlash == ".." || strings.HasPrefix(relSlash, "../") {
		return "", false, nil
	}
	return relSlash, true, nil
}

// splitCSVFlag splits a comma-separated flag value into trimmed items, returning nil for an empty or whitespace-only string.
func splitCSVFlag(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

// detectPluginGitVersion reads exact v<semver> git tags pointing at HEAD in dir and returns the highest semantic version without its leading v.
func detectPluginGitVersion(a *app, dir string) (string, error) {
	if a.runTool == nil {
		return "", errors.New("git is unavailable")
	}
	var stdout, stderr bytes.Buffer
	if err := a.runTool(dir, "git", []string{"tag", "--points-at", "HEAD"}, &stdout, &stderr); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("git tag: %s", msg)
		}
		return "", err
	}
	var best string
	for line := range strings.SplitSeq(stdout.String(), "\n") {
		tag := strings.TrimSpace(line)
		if !strings.HasPrefix(tag, "v") {
			continue
		}
		trimmed := strings.TrimPrefix(tag, "v")
		if _, err := semver.Parse(trimmed); err != nil {
			continue
		}
		if !gosemver.IsValid(tag) {
			continue
		}
		if best == "" || gosemver.Compare(tag, best) > 0 {
			best = tag
		}
	}
	if best == "" {
		return "", errors.New("no v<semver> tag points at HEAD")
	}
	return strings.TrimPrefix(best, "v"), nil
}

// diffFileLabel returns a stable slash-separated file label for the unified diff header.
func diffFileLabel(indexFile string) string {
	if !filepath.IsAbs(indexFile) {
		return filepath.ToSlash(filepath.Clean(indexFile))
	}
	return filepath.Base(indexFile)
}

// publishOpenPR stages the updated index (and the pack directory if it lives inside the repository), creates a branch when on the default branch, commits, pushes and opens a pull request with gh.
func publishOpenPR(a *app, indexFile, targetDir string, res *library.PublishResult) error {
	if a.runTool == nil {
		return errors.New("cannot run git/gh")
	}
	runGit := func(dir string, args ...string) (string, error) {
		var stdout, stderr bytes.Buffer
		if err := a.runTool(dir, "git", args, &stdout, &stderr); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg != "" {
				return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, msg)
			}
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return strings.TrimSpace(stdout.String()), nil
	}

	gitRoot, err := runGit(filepath.Dir(indexFile), "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	staged, err := runGit(gitRoot, "diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	if staged != "" {
		return fmt.Errorf("git repository %s already has staged changes; commit or unstage them before publishing with -pr", gitRoot)
	}

	branch, err := runGit(gitRoot, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	if branch == "main" || branch == "master" || branch == "HEAD" {
		branch = fmt.Sprintf("library/publish-%s-%s-%s", res.Kind, res.Name, sanitizeBranchPart(res.Version))
		if _, err := runGit(gitRoot, "checkout", "-b", branch); err != nil {
			return err
		}
	}

	canonRoot, err := canonicalPath(gitRoot)
	if err != nil {
		return err
	}
	canonIndex, err := canonicalPath(indexFile)
	if err != nil {
		return err
	}
	indexRel, err := filepath.Rel(canonRoot, canonIndex)
	if err != nil {
		return err
	}
	stagePaths := []string{filepath.ToSlash(indexRel)}
	if res.Kind == "pack" {
		if packRel, ok, err := relativePackSource(canonRoot, targetDir); err == nil && ok {
			stagePaths = append(stagePaths, packRel)
		}
	}
	addArgs := append([]string{"add", "--"}, stagePaths...)
	if _, err := runGit(gitRoot, addArgs...); err != nil {
		return err
	}

	var title string
	if res.Updated {
		title = fmt.Sprintf("feat(library): update %s %s to %s", res.Kind, res.Name, res.Version)
	} else {
		title = fmt.Sprintf("feat(library): add %s %s %s", res.Kind, res.Name, res.Version)
	}
	if _, err := runGit(gitRoot, "commit", "-m", title); err != nil {
		return err
	}
	if _, err := runGit(gitRoot, "push", "-u", "origin", branch); err != nil {
		return err
	}

	var body string
	if res.Kind == "pack" {
		body = fmt.Sprintf("Publish pack `%s` %s.\n\n- Source: `%s`\n- SHA-256: `%s`\n", res.Name, res.Version, res.Target, res.Digest)
	} else {
		body = fmt.Sprintf("Publish plugin `%s` %s.\n\n- Module: `%s`\n- Manifest SHA-256: `%s`\n", res.Name, res.Version, res.Target, res.Digest)
	}
	var ghErr bytes.Buffer
	if err := a.runTool(gitRoot, "gh", []string{"pr", "create", "--title", title, "--body", body}, a.stdout, &ghErr); err != nil {
		msg := strings.TrimSpace(ghErr.String())
		if msg != "" {
			return fmt.Errorf("gh pr create: %w: %s", err, msg)
		}
		return fmt.Errorf("gh pr create: %w", err)
	}
	return nil
}

// sanitizeBranchPart replaces characters that are invalid in a git branch name (such as '+') with '-'.
func sanitizeBranchPart(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
}

type diffOpKind byte

const (
	diffEqual  diffOpKind = ' '
	diffDelete diffOpKind = '-'
	diffInsert diffOpKind = '+'
)

type diffOp struct {
	kind diffOpKind
	line string
}

// unifiedDiff computes a standard unified diff with 3 lines of context between before and after for label. It returns "" when before == after.
func unifiedDiff(label, before, after string) string {
	if before == after {
		return ""
	}
	a := splitDiffLines(before)
	b := splitDiffLines(after)
	ops := myersDiffLines(a, b)

	const contextLines = 3
	type span struct{ start, end int }
	var hunks []span
	for i := 0; i < len(ops); i++ {
		if ops[i].kind == diffEqual {
			continue
		}
		j := i + 1
		for j < len(ops) && ops[j].kind != diffEqual {
			j++
		}
		s := span{start: max(0, i-contextLines), end: min(len(ops), j+contextLines)}
		if len(hunks) > 0 && s.start <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = s.end
		} else {
			hunks = append(hunks, s)
		}
		i = j - 1
	}
	if len(hunks) == 0 {
		return ""
	}

	// Precompute 1-based old/new line positions before each op.
	oldPos := make([]int, len(ops)+1)
	newPos := make([]int, len(ops)+1)
	oLine, nLine := 1, 1
	for i, op := range ops {
		oldPos[i] = oLine
		newPos[i] = nLine
		switch op.kind {
		case diffEqual:
			oLine++
			nLine++
		case diffDelete:
			oLine++
		case diffInsert:
			nLine++
		}
	}
	oldPos[len(ops)] = oLine
	newPos[len(ops)] = nLine

	var buf strings.Builder
	fmt.Fprintf(&buf, "--- a/%s\n+++ b/%s\n", label, label)
	for _, h := range hunks {
		oCount, nCount := 0, 0
		for _, op := range ops[h.start:h.end] {
			switch op.kind {
			case diffEqual:
				oCount++
				nCount++
			case diffDelete:
				oCount++
			case diffInsert:
				nCount++
			}
		}
		oStart := oldPos[h.start]
		if oCount == 0 {
			oStart--
		}
		nStart := newPos[h.start]
		if nCount == 0 {
			nStart--
		}
		fmt.Fprintf(&buf, "@@ -%s +%s @@\n", formatHunkRange(oStart, oCount), formatHunkRange(nStart, nCount))
		for _, op := range ops[h.start:h.end] {
			buf.WriteByte(byte(op.kind))
			buf.WriteString(op.line)
			buf.WriteByte('\n')
		}
	}
	return buf.String()
}

func formatHunkRange(start, count int) string {
	if count == 1 {
		return strconv.Itoa(start)
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(count)
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// myersDiffLines computes a minimal line edit script transforming a into b using Myers' O(ND) algorithm.
func myersDiffLines(a, b []string) []diffOp {
	n, m := len(a), len(b)
	maxD := n + m
	offset := maxD
	v := make([]int, 2*maxD+1)
	trace := make([][]int, 0, min(maxD+1, 64))

	foundD := -1
	for d := 0; d <= maxD; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				foundD = d
				break
			}
		}
		snap := make([]int, 2*d+1)
		copy(snap, v[offset-d:offset+d+1])
		trace = append(trace, snap)
		if foundD >= 0 {
			break
		}
	}

	var ops []diffOp
	x, y := n, m
	for d := foundD; d > 0; d-- {
		prev := trace[d-1]
		k := x - y
		var prevK int
		if k == -d || (k != d && prev[k-1+(d-1)] < prev[k+1+(d-1)]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := prev[prevK+(d-1)]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			ops = append(ops, diffOp{kind: diffEqual, line: a[x-1]})
			x--
			y--
		}
		if x == prevX {
			ops = append(ops, diffOp{kind: diffInsert, line: b[y-1]})
			y--
		} else {
			ops = append(ops, diffOp{kind: diffDelete, line: a[x-1]})
			x--
		}
	}
	for x > 0 && y > 0 {
		ops = append(ops, diffOp{kind: diffEqual, line: a[x-1]})
		x--
		y--
	}
	slices.Reverse(ops)
	return ops
}
