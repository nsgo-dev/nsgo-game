package gamecli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
	"go.yaml.in/yaml/v3"
)

// diffCommand summarizes scene, prefab and data table changes object by object between two revisions, or between two files for Git difftool.
var diffCommand = &command{
	name:    "diff",
	args:    "[<rev>[..<rev>]] [paths]",
	summary: "Summarize scene, prefab and data table changes object by object between two revisions, or between two files for git difftool",
	define:  defineDiff,
	complete: map[string]completion{
		"": filePaths,
	},
}

// diffFile is the object-level summary of one changed file.
type diffFile struct {
	// Path is the file's slash-separated path at the new side, or at the old side when it was removed.
	Path string
	// OldPath is where the file was before it was renamed, and "" otherwise.
	OldPath string
	// Kind is "scene", "prefab", "data table", "yaml", "text" or "binary".
	Kind string
	// Status is "added", "removed", "changed" or "renamed".
	Status string
	// Note explains a file whose bytes changed without a structural change.
	Note string
	// Err is why the file could not be compared structurally, and "" when it was.
	Err string
	// Fields are the changed scene-level or prefab-level fields.
	Fields []diffField
	// Objects are the changed objects of a scene.
	Objects []diffObject
	// Rows are the changed rows of a data table.
	Rows []diffRow
}

// diffField is one changed field with its value on each side; nil means the field is absent.
type diffField struct {
	Path   string
	Before *string
	After  *string
}

// diffObject is one added, removed or changed scene object.
type diffObject struct {
	ID        string
	Name      string
	Kind      string
	Layer     string
	OldLayer  string
	Parent    string
	OldParent string
	Fields    []diffField
}

// diffRow is one added, removed or changed data table row.
type diffRow struct {
	Key   string
	Kind  string
	Cells []diffCell
}

// diffCell is one changed data table cell.
type diffCell struct {
	Column string
	Before *string
	After  *string
}

// diffReport is what game diff compared and what it found.
type diffReport struct {
	// Base is the revision on the old side, or "" when two files were compared directly.
	Base string
	// Head is the revision on the new side, or "worktree" when the new side is the working tree, or "" when two files were compared directly.
	Head string
	// Files are the changed files in path order.
	Files []diffFile
}

// defineDiff adds the diff command's flags and returns what runs once they are parsed.
func defineDiff(a *app, fs *flag.FlagSet) func() error {
	inArg := inFlag(fs, "", "project directory holding game.yaml, nsgo.yaml or go.mod (defaults to the nearest one at or above the working directory)")
	format := fs.String("format", "text", "output format: text, markdown or yaml")
	oldFile := fs.String("old", "", "compare this file, for git difftool or a Git diff driver, instead of revisions (requires -new)")
	newFile := fs.String("new", "", "compare against this file, for git difftool or a Git diff driver, instead of revisions (requires -old)")
	pathLabel := fs.String("path", "", "project path to name the file compared with -old and -new (default: the -new path)")
	patch := fs.Bool("patch", false, "with -old and -new, print the plain text diff after the summary")
	check := fs.Bool("check", false, "exit with 1 when there are changes")

	return func() error {
		switch *format {
		case "text", "markdown", "yaml":
		default:
			return usagef("unknown format %q (want text, markdown or yaml)", *format)
		}
		if (*oldFile == "") != (*newFile == "") {
			return usagef("-old and -new must be given together")
		}
		if *patch && *oldFile == "" {
			return usagef("-patch requires -old and -new")
		}
		if *patch && *format != "text" {
			return usagef("-patch requires -format text")
		}
		var report *diffReport
		var err error
		if *oldFile != "" {
			if fs.NArg() > 0 {
				return usagef("expected no arguments with -old and -new; name the comparison with -path")
			}
			report, err = buildFilePairReport(*oldFile, *newFile, *pathLabel)
		} else {
			dir, dirErr := projectDir(*inArg)
			if dirErr != nil {
				return dirErr
			}
			report, err = buildRevisionReport(dir, fs.Args())
		}
		if err != nil {
			return err
		}
		if err := writeDiffReport(a.stdout, report, *format); err != nil {
			return err
		}
		if *patch {
			if err := writeFilePatch(a.stdout, *oldFile, *newFile, *pathLabel); err != nil {
				return err
			}
		}
		if failed := diffFailedFiles(report); failed > 0 {
			return fmt.Errorf("%d file(s) could not be compared", failed)
		}
		if *check && len(report.Files) > 0 {
			return errors.New("found changes")
		}
		return nil
	}
}

// diffFailedFiles returns how many files report a comparison error.
func diffFailedFiles(report *diffReport) int {
	n := 0
	for _, f := range report.Files {
		if f.Err != "" {
			n++
		}
	}
	return n
}

// buildFilePairReport compares the files at oldPath and newPath directly, for Git difftool. An empty side is treated as an added or removed file, as Git passes /dev/null for one.
func buildFilePairReport(oldPath, newPath, label string) (*diffReport, error) {
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		return nil, err
	}
	newData, err := os.ReadFile(newPath)
	if err != nil {
		return nil, err
	}
	if label == "" {
		label = filepath.ToSlash(newPath)
	}
	oldPresent := len(oldData) > 0
	newPresent := len(newData) > 0
	status := "changed"
	switch {
	case !oldPresent && !newPresent:
		return &diffReport{}, nil
	case !oldPresent:
		status = "added"
	case !newPresent:
		status = "removed"
	}
	file := diffOneFile(label, "", status, nilIfAbsent(oldData, oldPresent), nilIfAbsent(newData, newPresent))
	return &diffReport{Files: []diffFile{file}}, nil
}

func nilIfAbsent(data []byte, present bool) []byte {
	if !present {
		return nil
	}
	return data
}

// writeFilePatch writes the plain unified diff of oldPath and newPath after the object-level summary, as the Git diff driver shows it. Git's temporary paths are replaced with path so the output names the project file.
func writeFilePatch(w io.Writer, oldPath, newPath, path string) error {
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		return err
	}
	newData, err := os.ReadFile(newPath)
	if err != nil {
		return err
	}
	if path == "" {
		path = filepath.ToSlash(newPath)
	}
	if bytes.Equal(oldData, newData) {
		return nil
	}
	cmd := exec.Command("git", "-c", "core.quotepath=false", "--no-pager", "diff", "--no-color", "--no-ext-diff", "--no-index", "--", oldPath, newPath)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return fmt.Errorf("game diff: plain text diff: %w", err)
		}
	}
	oldPresent, newPresent := len(oldData) > 0, len(newData) > 0
	oldName, newName := "a/"+path, "b/"+path
	if !oldPresent {
		oldName = "/dev/null"
	}
	if !newPresent {
		newName = "/dev/null"
	}
	var b strings.Builder
	inHeader := true
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		if inHeader {
			switch {
			case strings.HasPrefix(line, "diff --git "):
				fmt.Fprintf(&b, "diff --git a/%s b/%s\n", path, path)
				continue
			case strings.HasPrefix(line, "--- "):
				fmt.Fprintf(&b, "--- %s\n", oldName)
				continue
			case strings.HasPrefix(line, "+++ "):
				fmt.Fprintf(&b, "+++ %s\n", newName)
				continue
			case strings.HasPrefix(line, "Binary files "):
				fmt.Fprintf(&b, "Binary files %s and %s differ\n", oldName, newName)
				continue
			case strings.HasPrefix(line, "@@"):
				inHeader = false
			}
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// gitChange is one entry of git diff --name-status.
type gitChange struct {
	// status is the first letter of Git's status: M, A, D, R, C, T, U or X.
	status byte
	// oldPath is the path before the change, and newPath after it; for a status other than R or C they are the same.
	oldPath string
	newPath string
}

// loadedChange is a gitChange with the file contents its status says exist on each side.
type loadedChange struct {
	change  gitChange
	oldData []byte
	newData []byte
	err     error
}

// buildRevisionReport compares the files Git reports changed between base and head (or the working tree), pairing renames by Git's rename detection and by stable document uids.
func buildRevisionReport(dir string, args []string) (*diffReport, error) {
	projectAbs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	projectAbs = resolveSymlinks(projectAbs)
	rootOut, err := gitIn(projectAbs, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("game diff needs a Git repository: %w", err)
	}
	repoRoot := resolveSymlinks(strings.TrimSpace(string(rootOut)))
	prefix := ""
	if rel, relErr := filepath.Rel(repoRoot, projectAbs); relErr == nil && rel != "." && rel != "" {
		prefix = filepath.ToSlash(rel) + "/"
	}

	base, head, rawPaths, err := parseDiffRange(repoRoot, args)
	if err != nil {
		return nil, err
	}
	paths, err := repoRelPaths(repoRoot, rawPaths)
	if err != nil {
		return nil, err
	}
	report := &diffReport{Base: base, Head: head}
	if head == "" {
		report.Head = "worktree"
	}

	changes, err := gitFileChanges(repoRoot, base, head, paths)
	if err != nil {
		return nil, err
	}
	loaded := make([]loadedChange, 0, len(changes))
	for _, c := range changes {
		loaded = append(loaded, loadGitChange(repoRoot, base, head, c))
	}

	oldIndex := readRevisionIndex(repoRoot, base, prefix, false, projectAbs)
	newIndex := readRevisionIndex(repoRoot, head, prefix, head == "", projectAbs)

	added := make([]int, 0, len(loaded))
	for i, l := range loaded {
		if l.err == nil && (l.change.status == 'A' || l.change.status == 'C') {
			added = append(added, i)
		}
	}
	slices.SortFunc(added, func(a, b int) int { return strings.Compare(loaded[a].change.newPath, loaded[b].change.newPath) })
	addedByUID := map[string][]int{}
	for _, i := range added {
		uid := pathUID(newIndex, loaded[i].change.newPath, loaded[i].newData)
		if uid != "" {
			addedByUID[uid] = append(addedByUID[uid], i)
		}
	}
	pairedAdded := make([]bool, len(loaded))
	var files []diffFile

	for _, l := range loaded {
		if l.err != nil {
			files = append(files, diffFile{Path: l.change.newPath, Kind: diffKind(l.change.newPath), Status: "changed", Err: l.err.Error()})
			continue
		}
		status := l.change.status
		switch status {
		case 'R':
			if l.change.newPath != l.change.oldPath {
				files = append(files, diffOneFile(l.change.newPath, l.change.oldPath, "renamed", l.oldData, l.newData))
			}
		case 'A', 'C':
			// Paired by uid below when a deleted file holds the same uid.
		case 'U':
			files = append(files, diffFile{Path: l.change.newPath, Kind: diffKind(l.change.newPath), Status: "changed", Err: "unmerged path"})
		case 'D':
			files = append(files, diffOneFile(l.change.oldPath, "", "removed", l.oldData, nil))
		default:
			files = append(files, diffOneFile(l.change.newPath, "", "changed", l.oldData, l.newData))
		}
	}

	// Pair deleted files with added files that carry the same stable uid, following a rename Git's similarity detection missed.
	deleted := make([]int, 0, len(loaded))
	for i, l := range loaded {
		if l.err == nil && l.change.status == 'D' {
			deleted = append(deleted, i)
		}
	}
	slices.SortFunc(deleted, func(a, b int) int { return strings.Compare(loaded[a].change.oldPath, loaded[b].change.oldPath) })
	for _, i := range deleted {
		uid := pathUID(oldIndex, loaded[i].change.oldPath, loaded[i].oldData)
		if uid == "" {
			continue
		}
		matched := -1
		for _, j := range addedByUID[uid] {
			if !pairedAdded[j] {
				matched = j
				break
			}
		}
		if matched < 0 {
			continue
		}
		pairedAdded[matched] = true
		files = append(files, diffOneFile(loaded[matched].change.newPath, loaded[i].change.oldPath, "renamed", loaded[i].oldData, loaded[matched].newData))
		// The deleted entry was already added as removed above; drop it.
		files = removeDiffFile(files, loaded[i].change.oldPath, "removed")
	}

	for _, i := range added {
		if pairedAdded[i] {
			continue
		}
		files = append(files, diffOneFile(loaded[i].change.newPath, "", "added", nil, loaded[i].newData))
	}

	if head == "" {
		untracked, err := gitUntrackedFiles(repoRoot, paths)
		if err != nil {
			return nil, err
		}
		for _, path := range untracked {
			data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(path)))
			if err != nil {
				return nil, err
			}
			files = append(files, diffOneFile(path, "", "added", nil, data))
		}
	}

	slices.SortFunc(files, func(a, b diffFile) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.OldPath, b.OldPath)
	})
	report.Files = files
	return report, nil
}

// removeDiffFile drops the file entry for path with status from files, if present.
func removeDiffFile(files []diffFile, path, status string) []diffFile {
	for i := range files {
		if files[i].Path == path && files[i].Status == status {
			return append(files[:i], files[i+1:]...)
		}
	}
	return files
}

// loadGitChange reads the sides of c that its status says exist.
func loadGitChange(repoRoot, base, head string, c gitChange) loadedChange {
	out := loadedChange{change: c}
	switch c.status {
	case 'A', 'C':
		out.newData, out.err = readNewSide(repoRoot, head, c.newPath)
	case 'D':
		out.oldData, out.err = readOldSide(repoRoot, base, c.oldPath)
	case 'R', 'M', 'T':
		out.oldData, out.err = readOldSide(repoRoot, base, c.oldPath)
		if out.err != nil {
			return out
		}
		out.newData, out.err = readNewSide(repoRoot, head, c.newPath)
	case 'U':
		out.err = errors.New("unmerged path")
	default:
		out.err = fmt.Errorf("unsupported Git status %q", string(c.status))
	}
	return out
}

func readOldSide(repoRoot, base, path string) ([]byte, error) {
	return gitIn(repoRoot, "show", base+":"+path)
}

func readNewSide(repoRoot, head, path string) ([]byte, error) {
	if head == "" {
		return os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(path)))
	}
	return gitIn(repoRoot, "show", head+":"+path)
}

// pathUID returns the stable uid the project index or the file's own header gives path, or "".
func pathUID(index map[string]string, path string, data []byte) string {
	if uid := index[path]; uid != "" {
		return uid
	}
	return documentUID(data)
}

// documentUID returns the uid in the top-level header of data, a scene, resource or prefab YAML document, or "".
func documentUID(data []byte) string {
	var head struct {
		UID string `yaml:"uid"`
	}
	if len(data) == 0 || yaml.Unmarshal(data, &head) != nil {
		return ""
	}
	if !resource.ValidUID(head.UID) {
		return ""
	}
	return head.UID
}

// readRevisionIndex reads the project index at rev from the file projectPrefix + game.index.yaml, or from disk when rev is "" (the working tree), and returns its path to uid mapping.
func readRevisionIndex(repoRoot, rev, projectPrefix string, worktree bool, projectAbs string) map[string]string {
	out := map[string]string{}
	indexPath := projectPrefix + refs.IndexFileName
	var data []byte
	var err error
	if worktree {
		data, err = os.ReadFile(filepath.Join(projectAbs, refs.IndexFileName))
	} else {
		data, err = gitIn(repoRoot, "show", rev+":"+indexPath)
	}
	if err != nil {
		return out
	}
	index, err := refs.ParseIndex(data)
	if err != nil {
		return out
	}
	for _, entry := range index.Files {
		if entry.UID != "" {
			out[projectPrefix+entry.Path] = entry.UID
		}
	}
	return out
}

// parseDiffRange parses the revision arguments of game diff: A..B, A, or nothing for HEAD against the working tree. A first argument that names a commit is a revision; any other arguments are paths, and a leading -- before the paths is dropped.
func parseDiffRange(repoRoot string, args []string) (base, head string, paths []string, err error) {
	base, head, paths = "HEAD", "", args
	if len(args) > 0 && strings.Contains(args[0], "...") {
		return "", "", nil, usagef("%q uses three dots; game diff compares two revisions with two dots, such as origin/main..HEAD", args[0])
	}
	if len(args) > 0 && strings.Contains(args[0], "..") {
		parts := strings.SplitN(args[0], "..", 2)
		base = parts[0]
		if base == "" {
			base = "HEAD"
		}
		head = parts[1]
		paths = args[1:]
	} else if len(args) > 0 && verifyCommit(repoRoot, args[0]) == nil {
		base = args[0]
		paths = args[1:]
	}
	if len(paths) > 0 && paths[0] == "--" {
		paths = paths[1:]
	}
	if err := verifyCommit(repoRoot, base); err != nil {
		return "", "", nil, err
	}
	if head != "" {
		if err := verifyCommit(repoRoot, head); err != nil {
			return "", "", nil, err
		}
	}
	return base, head, paths, nil
}

// verifyCommit reports whether rev names a commit in the repository at repoRoot.
func verifyCommit(repoRoot, rev string) error {
	_, err := gitIn(repoRoot, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	return err
}

// resolveSymlinks returns path with its symbolic links resolved, or path itself when it does not exist or cannot be resolved.
func resolveSymlinks(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// repoRelPaths returns the pathspecs, converted from paths relative to the working directory to slash-separated paths relative to repoRoot. Git pathspec magic is passed through unchanged.
func repoRelPaths(repoRoot string, args []string) ([]string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(args))
	for _, arg := range args {
		if strings.HasPrefix(arg, ":") {
			out = append(out, arg)
			continue
		}
		abs := arg
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(wd, abs)
		}
		abs = resolveSymlinks(abs)
		rel, err := filepath.Rel(repoRoot, abs)
		if err != nil {
			return nil, err
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s is outside the Git repository %s", arg, repoRoot)
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out, nil
}

// gitFileChanges returns what Git reports changed between base and head, or between base and the working tree when head is "".
func gitFileChanges(repoRoot, base, head string, paths []string) ([]gitChange, error) {
	args := []string{"diff", "--name-status", "-z", "-M"}
	if head == "" {
		args = append(args, base)
	} else {
		args = append(args, base, head)
	}
	args = append(args, "--")
	args = append(args, paths...)
	out, err := gitIn(repoRoot, args...)
	if err != nil {
		return nil, err
	}
	return parseGitNameStatus(out)
}

// parseGitNameStatus parses git diff --name-status -z output.
func parseGitNameStatus(out []byte) ([]gitChange, error) {
	fields := bytes.Split(out, []byte{0})
	var changes []gitChange
	for i := 0; i < len(fields); {
		status := strings.TrimSpace(string(fields[i]))
		i++
		if status == "" {
			continue
		}
		switch status[0] {
		case 'R', 'C':
			if i+1 >= len(fields) {
				return nil, errors.New("git diff --name-status output is truncated")
			}
			changes = append(changes, gitChange{status: status[0], oldPath: string(fields[i]), newPath: string(fields[i+1])})
			i += 2
		default:
			if i >= len(fields) {
				return nil, errors.New("git diff --name-status output is truncated")
			}
			path := string(fields[i])
			i++
			changes = append(changes, gitChange{status: status[0], oldPath: path, newPath: path})
		}
	}
	return changes, nil
}

// gitUntrackedFiles returns the untracked files under paths, which git diff does not list.
func gitUntrackedFiles(repoRoot string, paths []string) ([]string, error) {
	args := []string{"ls-files", "-z", "--others", "--exclude-standard", "--"}
	args = append(args, paths...)
	out, err := gitIn(repoRoot, args...)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, field := range bytes.Split(out, []byte{0}) {
		if len(field) > 0 {
			files = append(files, string(field))
		}
	}
	return files, nil
}

// gitIn runs git with args in dir and returns its standard output.
func gitIn(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// diffOneFile summarizes one file's change. oldData or newData is nil on an added or removed side.
func diffOneFile(path, oldPath, status string, oldData, newData []byte) diffFile {
	file := diffFile{Path: path, OldPath: oldPath, Kind: diffKind(path), Status: status}
	if status == "changed" && bytes.Equal(oldData, newData) {
		file.Note = "no content changes"
		return file
	}
	if file.Kind == "text" && (isBinaryData(oldData) || isBinaryData(newData)) {
		file.Kind = "binary"
		return file
	}
	if file.Kind == "text" {
		return file
	}
	if file.Kind == "scene" {
		oldDoc, err := parseDiffScene(path, oldData)
		if err != nil {
			file.Err = err.Error()
			return file
		}
		newDoc, err := parseDiffScene(path, newData)
		if err != nil {
			file.Err = err.Error()
			return file
		}
		file.Fields = diffSceneFields(oldDoc, newDoc)
		file.Objects = diffObjects(oldDoc, newDoc)
		if len(file.Fields) == 0 && len(file.Objects) == 0 && !bytes.Equal(oldData, newData) {
			file.Note = "no object-level changes"
		}
		return file
	}
	if file.Kind == "prefab" {
		fields, err := sceneformat.DiffYAMLFields(oldData, newData)
		if err != nil {
			file.Err = err.Error()
			return file
		}
		file.Fields = convertDiffFields(fields)
		if len(file.Fields) == 0 && !bytes.Equal(oldData, newData) {
			file.Note = "no field-level changes"
		}
		return file
	}
	// A YAML file may be a canonical data table whatever its name, so every YAML file is tried as one before its plain fields are compared.
	if file.Kind == "yaml" || file.Kind == "data table" {
		rows, isTable, err := diffDataTable(path, oldData, newData)
		if isTable {
			file.Kind = "data table"
			file.Rows = rows
			if len(rows) == 0 && !bytes.Equal(oldData, newData) {
				file.Note = "no row-level changes"
			}
			return file
		}
		if file.Kind == "data table" {
			file.Err = err.Error()
			return file
		}
		fields, yerr := sceneformat.DiffYAMLFields(oldData, newData)
		if yerr != nil {
			file.Err = yerr.Error()
			return file
		}
		file.Fields = convertDiffFields(fields)
		if len(file.Fields) == 0 && !bytes.Equal(oldData, newData) {
			file.Note = "no field-level changes"
		}
	}
	return file
}

// diffKind classifies path by its name.
func diffKind(path string) string {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".scene.yaml") || strings.HasSuffix(lower, ".scene.yml"):
		return "scene"
	case strings.HasSuffix(lower, ".prefab.yaml") || strings.HasSuffix(lower, ".prefab.yml"):
		return "prefab"
	case strings.HasSuffix(lower, ".table.yaml") || strings.HasSuffix(lower, ".table.yml"):
		return "data table"
	case strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml"):
		return "yaml"
	default:
		return "text"
	}
}

// parseDiffScene parses data as a scene document, or returns nil for an absent side.
func parseDiffScene(path string, data []byte) (*sceneformat.SceneDoc, error) {
	if data == nil {
		return nil, nil
	}
	return sceneformat.ParseWith(data, sceneformat.ParseOptions{File: path})
}

// diffDataTable tries to read both sides as untyped data table documents and compare them row by row. isTable is false when either present side is not a data table, with the parse error that says why.
func diffDataTable(path string, oldData, newData []byte) (rows []diffRow, isTable bool, err error) {
	var before, after *datatable.Document
	if oldData != nil {
		before, err = datatable.ParseDocument(path, oldData)
		if err != nil {
			return nil, false, err
		}
	}
	if newData != nil {
		after, err = datatable.ParseDocument(path, newData)
		if err != nil {
			return nil, false, err
		}
	}
	for _, change := range datatable.DiffDocuments(before, after) {
		row := diffRow{Key: change.Key, Kind: diffRowChangeKind(change.Kind)}
		for _, cell := range change.Cells {
			row.Cells = append(row.Cells, diffCell{Column: cell.Column, Before: cell.Before, After: cell.After})
		}
		rows = append(rows, row)
	}
	return rows, true, nil
}

// diffRowChangeKind names an added, removed or changed data table row as the report prints it.
func diffRowChangeKind(kind datatable.RowChangeKind) string {
	switch kind {
	case datatable.RowAdded:
		return "added"
	case datatable.RowRemoved:
		return "removed"
	default:
		return "changed"
	}
}

// diffSceneFields converts scene-level field changes, or nil when both scenes are nil.
func diffSceneFields(before, after *sceneformat.SceneDoc) []diffField {
	if before == nil && after == nil {
		return nil
	}
	return convertDiffFields(sceneformat.DiffSceneFields(before, after))
}

// diffObjects converts object changes, including objects only one side has.
func diffObjects(before, after *sceneformat.SceneDoc) []diffObject {
	if before == nil && after == nil {
		return nil
	}
	var out []diffObject
	for _, detail := range sceneformat.DiffObjectDetails(before, after) {
		obj := diffObject{
			ID:        detail.ID,
			Name:      detail.Name,
			Kind:      diffChangeKind(detail.Kind),
			Layer:     detail.Layer,
			OldLayer:  detail.OldLayer,
			Parent:    detail.Parent,
			OldParent: detail.OldParent,
		}
		for _, field := range detail.Fields {
			obj.Fields = append(obj.Fields, diffField{Path: field.Path, Before: field.Before, After: field.After})
		}
		out = append(out, obj)
	}
	return out
}

// convertDiffFields copies sceneformat's field changes.
func convertDiffFields(fields []sceneformat.FieldChange) []diffField {
	if len(fields) == 0 {
		return nil
	}
	out := make([]diffField, len(fields))
	for i, field := range fields {
		out[i] = diffField{Path: field.Path, Before: field.Before, After: field.After}
	}
	return out
}

// diffChangeKind names an added, removed or changed entry as the report prints it.
func diffChangeKind(kind sceneformat.ObjectChangeKind) string {
	switch kind {
	case sceneformat.ObjectAdded:
		return "added"
	case sceneformat.ObjectRemoved:
		return "removed"
	default:
		return "changed"
	}
}

// isBinaryData reports whether data starts like a binary file, with a NUL byte in its first 8000 bytes.
func isBinaryData(data []byte) bool {
	if len(data) > 8000 {
		data = data[:8000]
	}
	return bytes.IndexByte(data, 0) >= 0
}
