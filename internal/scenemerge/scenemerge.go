// Package scenemerge inspects and configures the NSGo Git merge and diff drivers
// (nsgo-scene, nsgo-index, and nsgo-yaml) shared by the game CLI and the scene editor.
package scenemerge

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// DriverName is the gitattributes merge and diff driver identifier for NSGo scene files.
	DriverName = "nsgo-scene"
	// DriverTitle is the human-readable description written to Git config for nsgo-scene.
	DriverTitle = "NSGo scene merge driver"
	// DriverCommand is the command Git invokes for nsgo-scene with ancestor (%O), current (%A), other (%B), and path (%P).
	DriverCommand = "go tool game merge %O %A %B %P"
	// DiffDriverTitle is the human-readable description of the diff driver written to Git config.
	DiffDriverTitle = "NSGo scene diff driver"
	// DiffDriverCommand is the command Git invokes with path, old file, old hex, old mode, new file, new hex and new mode, printing the object-level summary and then the plain text diff. Git appends its seven arguments to the configured command; the inner shell receives them as $0 through $6, so the path is $0, the old file $1 and the new file $4, and none reach the CLI as extra arguments.
	DiffDriverCommand = `sh -c 'go tool game diff -old "$1" -new "$4" -path "$0" -patch'`

	// IndexDriverName is the gitattributes merge driver identifier for game.index.yaml.
	IndexDriverName = "nsgo-index"
	// IndexDriverTitle is the human-readable description written to Git config for nsgo-index.
	IndexDriverTitle = "NSGo project index merge driver"
	// IndexDriverCommand is the command Git invokes for nsgo-index.
	IndexDriverCommand = "go tool game merge -driver index %O %A %B %P"

	// YAMLDriverName is the gitattributes merge driver identifier for canonical keyed YAML files.
	YAMLDriverName = "nsgo-yaml"
	// YAMLDriverTitle is the human-readable description written to Git config for nsgo-yaml.
	YAMLDriverTitle = "NSGo keyed YAML merge driver"
	// YAMLDriverCommand is the command Git invokes for nsgo-yaml.
	YAMLDriverCommand = "go tool game merge -driver yaml %O %A %B %P"

	// defaultLineEndingHeader sets LF line endings for text files in .gitattributes so canonical YAML checks and project indexes agree across operating systems.
	defaultLineEndingHeader = "# Keep text files on LF line endings across operating systems so canonical YAML\n# checks and project indexes agree regardless of Git's core.autocrlf setting.\n* text=auto eol=lf\n"
	// defaultBinaryHeader introduces the binary media rules in .gitattributes.
	defaultBinaryHeader = "# Keep binary media untouched by line-ending conversion.\n"
	// defaultSceneMergeHeader introduces the scene merge driver rules in .gitattributes.
	defaultSceneMergeHeader = "# Merge NSGo scene files object by object instead of line by line.\n# Enable the drivers once per clone with: go tool game merge -setup\n"
	// defaultIndexMergeHeader introduces the project index merge driver rule in .gitattributes.
	defaultIndexMergeHeader = "# Merge the project index by path without line conflicts.\n"
	// defaultYAMLMergeHeader introduces the keyed YAML merge driver rules in .gitattributes.
	defaultYAMLMergeHeader = "# Merge NSGo keyed YAML files structurally instead of line by line.\n"
	// defaultSceneDiffHeader introduces the object-level diff driver rules in .gitattributes.
	defaultSceneDiffHeader = "# Show scene, prefab and data table changes object by object in git diff and git log -p.\n# Enable the drivers once per clone with: go tool game merge -setup\n"
	// defaultLFSHeader introduces the commented Git LFS rules in .gitattributes.
	defaultLFSHeader = "# Git LFS: large binary media and source art live outside Git's own history.\n# Run git lfs install, then remove the leading '#' from the rules below to track them.\n# Rules marked lockable can be locked with git lfs lock <path> before editing.\n"
	// lfsCommentInstruction is replaced when game new -lfs enables the rules.
	lfsCommentInstruction   = "# Run git lfs install, then remove the leading '#' from the rules below to track them."
	lfsEnabledInstruction   = "# game new -lfs enabled the rules below; run git lfs install once per clone to fetch and store them."
	defaultLFSHeaderEnabled = "# Git LFS: large binary media and source art live outside Git's own history.\n" + lfsEnabledInstruction + "\n# Rules marked lockable can be locked with git lfs lock <path> before editing.\n"
)

// DriverSpec describes one NSGo Git merge driver configured by game merge -setup.
type DriverSpec struct {
	Name    string
	Title   string
	Command string
}

// AllDrivers lists every NSGo merge driver registered in Git config by ConfigureDriver.
var AllDrivers = []DriverSpec{
	{Name: DriverName, Title: DriverTitle, Command: DriverCommand},
	{Name: IndexDriverName, Title: IndexDriverTitle, Command: IndexDriverCommand},
	{Name: YAMLDriverName, Title: YAMLDriverTitle, Command: YAMLDriverCommand},
}

// BinaryMediaPatterns are the binary media file extensions the engine loads,
// marked binary in .gitattributes so Git never alters their bytes.
var BinaryMediaPatterns = []string{
	"*.png",
	"*.jpg",
	"*.jpeg",
	"*.webp",
	"*.gif",
	"*.bmp",
	"*.ktx2",
	"*.dds",
	"*.hdr",
	"*.pic",
	"*.wav",
	"*.ogg",
	"*.mp3",
	"*.m4a",
	"*.aac",
	"*.flac",
	"*.opus",
	"*.mp4",
	"*.webm",
	"*.ttf",
	"*.otf",
	"*.woff",
	"*.woff2",
	"*.glb",
	"*.bin",
}

// DiffPatterns are the file patterns whose object-level summary the nsgo-scene Git diff driver prints.
var DiffPatterns = []string{
	"*.scene.yaml",
	"*.scene.yml",
	"*.prefab.yaml",
	"*.prefab.yml",
	"*.table.yaml",
	"*.table.yml",
}

// KeyedYAMLPatterns are the canonical keyed YAML path patterns routed to merge=nsgo-yaml
// in .gitattributes by templates and game merge -setup.
var KeyedYAMLPatterns = []string{
	"game.yaml",
	"*.prefab.yaml",
	"*.prefab.yml",
	"*.screen.yaml",
	"*.screen.yml",
	"*.states.yaml",
	"*.states.yml",
	"*.cutscene.yaml",
	"*.cutscene.yml",
	"*.material.yaml",
	"*.material.yml",
	"*.tileset.yaml",
	"*.tileset.yml",
	"*.table.yaml",
	"*.table.yml",
	"*.strings.yaml",
	"*.strings.yml",
	"data/**/*.yaml",
	"data/**/*.yml",
	"locales/**/*.yaml",
	"locales/**/*.yml",
	"strings/**/*.yaml",
	"strings/**/*.yml",
}

// LockableSourcePatterns are the source-art and long-audio extensions the LFS block marks lockable: files two artists cannot edit at once, such as layered art, 3D authoring files, and long audio.
var LockableSourcePatterns = []string{
	"*.psd",
	"*.psb",
	"*.aseprite",
	"*.ase",
	"*.blend",
	"*.blend1",
	"*.fbx",
	"*.obj",
	"*.max",
	"*.ma",
	"*.mb",
	"*.c4d",
	"*.kra",
	"*.xcf",
	"*.clip",
	"*.fla",
	"*.aup3",
	"*.wav",
}

// GitAttributesContent is the default .gitattributes written by templates and game merge -setup.
var GitAttributesContent = buildDefaultGitAttributes(false)

// LFSEnabledGitAttributesContent is GitAttributesContent with its Git LFS rules enabled.
func LFSEnabledGitAttributesContent() string { return buildDefaultGitAttributes(true) }

func buildDefaultGitAttributes(lfsEnabled bool) string {
	var b strings.Builder
	b.WriteString(defaultLineEndingHeader)
	b.WriteByte('\n')
	b.WriteString(defaultBinaryHeader)
	for _, pat := range BinaryMediaPatterns {
		b.WriteString(pat)
		b.WriteString(" binary\n")
	}
	b.WriteByte('\n')
	if lfsEnabled {
		b.WriteString(defaultLFSHeaderEnabled)
		b.WriteString(lfsRules(false))
	} else {
		b.WriteString(defaultLFSHeader)
		b.WriteString(lfsRules(true))
	}
	b.WriteByte('\n')
	b.WriteString(defaultSceneMergeHeader)
	b.WriteString("*.scene.yaml merge=" + DriverName + "\n")
	b.WriteString("*.scene.yml merge=" + DriverName + "\n")
	b.WriteByte('\n')
	b.WriteString(defaultIndexMergeHeader)
	b.WriteString("game.index.yaml merge=" + IndexDriverName + "\n")
	b.WriteByte('\n')
	b.WriteString(defaultYAMLMergeHeader)
	for _, pat := range KeyedYAMLPatterns {
		b.WriteString(pat)
		b.WriteString(" merge=" + YAMLDriverName + "\n")
	}
	b.WriteByte('\n')
	b.WriteString(defaultSceneDiffHeader)
	for _, pat := range DiffPatterns {
		b.WriteString(pat)
		b.WriteString(" diff=" + DriverName + "\n")
	}
	return b.String()
}

// lfsRules returns the Git LFS rules for BinaryMediaPatterns and LockableSourcePatterns, the source-art ones marked lockable, each commented out when commented is set so a project records the rules without moving its media until its team enables LFS.
func lfsRules(commented bool) string {
	var b strings.Builder
	for _, pat := range BinaryMediaPatterns {
		b.WriteString(lfsRuleWithComment(pat, slices.Contains(LockableSourcePatterns, pat), commented))
	}
	for _, pat := range LockableSourcePatterns {
		if !slices.Contains(BinaryMediaPatterns, pat) {
			b.WriteString(lfsRuleWithComment(pat, true, commented))
		}
	}
	return b.String()
}

func lfsRuleWithComment(pat string, lockable, commented bool) string {
	rule := pat + " filter=lfs diff=lfs merge=lfs -text"
	if lockable {
		rule += " lockable"
	}
	if commented {
		rule = "#" + rule
	}
	return rule + "\n"
}

// EnableGitAttributesLFS enables the commented Git LFS block in content.
func EnableGitAttributesLFS(content []byte) ([]byte, bool) {
	var out bytes.Buffer
	changed, haveLFS := false, false
	for _, line := range strings.SplitAfter(string(content), "\n") {
		body := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		trimmed := strings.TrimSpace(body)
		switch {
		case trimmed == lfsCommentInstruction:
			body, changed = lfsEnabledInstruction, true
		case strings.HasPrefix(trimmed, "#") && slices.Contains(strings.Fields(strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))), "filter=lfs"):
			if i := strings.Index(body, "#"); i >= 0 {
				body = body[:i] + body[i+1:]
			}
			changed, haveLFS = true, true
		case trimmed != "" && slices.Contains(strings.Fields(trimmed), "filter=lfs"):
			haveLFS = true
		}
		out.WriteString(body)
		if strings.HasSuffix(line, "\n") {
			out.WriteByte('\n')
		}
	}
	if haveLFS {
		return out.Bytes(), changed
	}
	buf := out.Bytes()
	if len(bytes.TrimSpace(buf)) > 0 && !bytes.HasSuffix(buf, []byte("\n\n")) {
		if !bytes.HasSuffix(buf, []byte("\n")) {
			buf = append(buf, '\n')
		}
		buf = append(buf, '\n')
	}
	buf = append(buf, defaultLFSHeaderEnabled...)
	buf = append(buf, lfsRules(false)...)
	return buf, true
}

// GitRunner executes git with args in dir and returns its trimmed combined output.
type GitRunner func(dir string, args ...string) (string, error)

// DriverStatus reports how the NSGo Git merge and diff drivers are configured for a directory.
type DriverStatus struct {
	// InRepo is true when dir lies inside a Git work tree.
	InRepo bool
	// RepoRoot is the top-level directory reported by git rev-parse --show-toplevel.
	RepoRoot string
	// AttributesConfigured is true when .gitattributes (or Git's effective attributes) routes files to at least one NSGo merge driver.
	AttributesConfigured bool
	// AttributesPath is the .gitattributes file that names NSGo merge drivers, if found on disk.
	AttributesPath string
	// DriverConfigured is true when every referenced NSGo merge driver (or merge.nsgo-scene.driver when none are referenced) is configured.
	DriverConfigured bool
	// DriverCommand is the configured value of merge.nsgo-scene.driver when set.
	DriverCommand string
	// DiffAttributesConfigured is true when .gitattributes (or Git's effective attributes) routes files to diff=nsgo-scene.
	DiffAttributesConfigured bool
	// DiffAttributesPath is the .gitattributes file that names diff=nsgo-scene, if found on disk.
	DiffAttributesPath string
	// DiffConfigured is true when Git config defines a non-empty diff.nsgo-scene.command.
	DiffConfigured bool
	// DiffCommand is the configured value of diff.nsgo-scene.command.
	DiffCommand string
	// ReferencedDrivers lists the sorted NSGo merge driver names active in .gitattributes (subset of nsgo-index, nsgo-scene, nsgo-yaml).
	ReferencedDrivers []string
	// MissingDrivers lists the sorted referenced NSGo merge drivers that lack a configured merge.<name>.driver entry in Git config.
	MissingDrivers []string
	// ConfiguredDrivers maps each configured NSGo merge driver name to its Git config command.
	ConfiguredDrivers map[string]string
}

// NeedsSetup reports whether the directory is in a Git repository whose attributes
// name at least one NSGo merge driver without a matching merge.<name>.driver configuration.
func (s DriverStatus) NeedsSetup() bool {
	if !s.InRepo || !s.AttributesConfigured {
		return false
	}
	if len(s.MissingDrivers) > 0 {
		return true
	}
	return !s.DriverConfigured
}

// NeedsDiffSetup reports whether the directory is in a Git repository whose attributes
// name diff=nsgo-scene without a configured diff.nsgo-scene.command.
func (s DriverStatus) NeedsDiffSetup() bool {
	return s.InRepo && s.DiffAttributesConfigured && !s.DiffConfigured
}

func defaultGitRunner(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func runnerOrDefault(runGit GitRunner) GitRunner {
	if runGit != nil {
		return runGit
	}
	return defaultGitRunner
}

// RepoRoot returns the top-level directory of the Git repository containing dir, or empty if dir is not in a Git work tree.
func RepoRoot(dir string, runGit GitRunner) (string, error) {
	run := runnerOrDefault(runGit)
	out, err := run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Check inspects dir's Git repository, .gitattributes chain, and effective Git config
// for the NSGo merge drivers (nsgo-scene, nsgo-index, nsgo-yaml).
func Check(dir string, runGit GitRunner) (DriverStatus, error) {
	run := runnerOrDefault(runGit)
	root, err := RepoRoot(dir, run)
	if err != nil || root == "" {
		return DriverStatus{}, nil
	}
	status := DriverStatus{
		InRepo:            true,
		RepoRoot:          root,
		ConfiguredDrivers: make(map[string]string),
	}
	refDrivers, attrPath := detectGitAttributes(dir, root, run)
	status.ReferencedDrivers = refDrivers
	status.AttributesConfigured = len(refDrivers) > 0
	status.AttributesPath = attrPath
	status.DiffAttributesConfigured, status.DiffAttributesPath = detectDiffAttributes(dir, root, run)

	if out, err := run(dir, "config", "--get-regexp", `^(merge\.nsgo-(scene|index|yaml)\.driver|diff\.nsgo-scene\.command)$`); err == nil {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			key, val, ok := strings.Cut(line, " ")
			if !ok {
				continue
			}
			val = strings.TrimSpace(val)
			if val == "" {
				continue
			}
			if key == "diff."+DriverName+".command" {
				status.DiffConfigured = true
				status.DiffCommand = val
				continue
			}
			for _, drv := range AllDrivers {
				if key == "merge."+drv.Name+".driver" {
					status.ConfiguredDrivers[drv.Name] = val
					break
				}
			}
		}
	}
	if cmd, ok := status.ConfiguredDrivers[DriverName]; ok {
		status.DriverCommand = cmd
	}

	for _, name := range refDrivers {
		if _, ok := status.ConfiguredDrivers[name]; !ok {
			status.MissingDrivers = append(status.MissingDrivers, name)
		}
	}
	slices.Sort(status.MissingDrivers)

	if len(refDrivers) > 0 {
		status.DriverConfigured = len(status.MissingDrivers) == 0
	} else {
		status.DriverConfigured = status.DriverCommand != ""
	}
	return status, nil
}

// ConfigureDriver writes merge.<driver>.name and merge.<driver>.driver for every NSGo
// merge driver (nsgo-scene, nsgo-index, nsgo-yaml) and diff.nsgo-scene.command into the
// local Git repository containing dir.
func ConfigureDriver(dir string, runGit GitRunner) error {
	run := runnerOrDefault(runGit)
	if out, err := run(dir, "rev-parse", "--show-toplevel"); err != nil {
		if out != "" {
			return fmt.Errorf("git rev-parse in %s: %w (%s); run git init first", dir, err, out)
		}
		return fmt.Errorf("git rev-parse in %s: %w; run git init first", dir, err)
	}
	for _, drv := range AllDrivers {
		for _, kv := range [][2]string{
			{"merge." + drv.Name + ".name", drv.Title},
			{"merge." + drv.Name + ".driver", drv.Command},
		} {
			if out, err := run(dir, "config", kv[0], kv[1]); err != nil {
				if out != "" {
					return fmt.Errorf("git config %s: %w (%s)", kv[0], err, out)
				}
				return fmt.Errorf("git config %s: %w", kv[0], err)
			}
		}
	}
	if out, err := run(dir, "config", "diff."+DriverName+".command", DiffDriverCommand); err != nil {
		if out != "" {
			return fmt.Errorf("git config diff.%s.command: %w (%s)", DriverName, err, out)
		}
		return fmt.Errorf("git config diff.%s.command: %w", DriverName, err)
	}
	return nil
}

// EnsureGitAttributes ensures path contains * text=auto eol=lf (before any
// pattern-specific rules), binary rules for media extensions, a commented Git
// LFS block, merge=nsgo-scene rules for scene files, merge=nsgo-index for
// game.index.yaml, merge=nsgo-yaml rules for keyed YAML files, and
// diff=nsgo-scene rules for scenes, prefab documents and data tables without
// duplicating existing entries.
func EnsureGitAttributes(path string) (bool, error) {
	existing, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if err := os.WriteFile(path, []byte(GitAttributesContent), 0o644); err != nil {
				return false, err
			}
			return true, nil
		}
		return false, err
	}

	haveLF := false
	haveLFS := false
	haveBinary := make(map[string]bool, len(BinaryMediaPatterns))
	haveSceneYAML, haveSceneYML := false, false
	haveIndex := false
	haveYAML := make(map[string]bool, len(KeyedYAMLPatterns))
	haveDiff := make(map[string]bool, len(DiffPatterns))
	for _, raw := range strings.Split(string(existing), "\n") {
		line := strings.TrimSpace(raw)
		commented := strings.HasPrefix(line, "#")
		if commented {
			line = strings.TrimSpace(strings.TrimPrefix(line, "#"))
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pat := fields[0]
		attrs := fields[1:]
		if slices.Contains(attrs, "filter=lfs") {
			haveLFS = true
		}
		if commented {
			continue
		}
		if pat == "*" && slices.Contains(attrs, "eol=lf") {
			haveLF = true
		}
		if slices.Contains(attrs, "binary") || slices.Contains(attrs, "-text") {
			haveBinary[pat] = true
		}
		if slices.Contains(attrs, "merge="+DriverName) {
			switch pat {
			case "*.scene.yaml":
				haveSceneYAML = true
			case "*.scene.yml":
				haveSceneYML = true
			}
		}
		if slices.Contains(attrs, "diff="+DriverName) {
			haveDiff[pat] = true
		}
		if pat == "game.index.yaml" && slices.Contains(attrs, "merge="+IndexDriverName) {
			haveIndex = true
		}
		if slices.Contains(attrs, "merge="+YAMLDriverName) {
			haveYAML[pat] = true
		}
	}

	var missingBinary []string
	for _, pat := range BinaryMediaPatterns {
		if !haveBinary[pat] {
			missingBinary = append(missingBinary, pat)
		}
	}
	var missingYAML []string
	for _, pat := range KeyedYAMLPatterns {
		if !haveYAML[pat] {
			missingYAML = append(missingYAML, pat)
		}
	}
	var missingDiff []string
	for _, pat := range DiffPatterns {
		if !haveDiff[pat] {
			missingDiff = append(missingDiff, pat)
		}
	}
	if haveLF && haveLFS && len(missingBinary) == 0 && haveSceneYAML && haveSceneYML && haveIndex && len(missingYAML) == 0 && len(missingDiff) == 0 {
		return false, nil
	}

	var buf bytes.Buffer
	if !haveLF {
		buf.WriteString(defaultLineEndingHeader)
		if len(bytes.TrimSpace(existing)) > 0 {
			buf.WriteByte('\n')
		}
	}
	buf.Write(existing)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		buf.WriteByte('\n')
	}
	if len(missingBinary) > 0 {
		if buf.Len() > 0 && !bytes.HasSuffix(buf.Bytes(), []byte("\n\n")) {
			buf.WriteByte('\n')
		}
		if len(missingBinary) == len(BinaryMediaPatterns) {
			buf.WriteString(defaultBinaryHeader)
		}
		for _, pat := range missingBinary {
			buf.WriteString(pat)
			buf.WriteString(" binary\n")
		}
	}
	if !haveLFS {
		if buf.Len() > 0 && !bytes.HasSuffix(buf.Bytes(), []byte("\n\n")) {
			buf.WriteByte('\n')
		}
		buf.WriteString(defaultLFSHeader)
		buf.WriteString(lfsRules(true))
	}
	if !haveSceneYAML || !haveSceneYML {
		if buf.Len() > 0 && !bytes.HasSuffix(buf.Bytes(), []byte("\n\n")) {
			buf.WriteByte('\n')
		}
		if !haveSceneYAML && !haveSceneYML {
			buf.WriteString(defaultSceneMergeHeader)
		}
		if !haveSceneYAML {
			buf.WriteString("*.scene.yaml merge=" + DriverName + "\n")
		}
		if !haveSceneYML {
			buf.WriteString("*.scene.yml merge=" + DriverName + "\n")
		}
	}
	if !haveIndex {
		if buf.Len() > 0 && !bytes.HasSuffix(buf.Bytes(), []byte("\n\n")) {
			buf.WriteByte('\n')
		}
		buf.WriteString(defaultIndexMergeHeader)
		buf.WriteString("game.index.yaml merge=" + IndexDriverName + "\n")
	}
	if len(missingYAML) > 0 {
		if buf.Len() > 0 && !bytes.HasSuffix(buf.Bytes(), []byte("\n\n")) {
			buf.WriteByte('\n')
		}
		if len(missingYAML) == len(KeyedYAMLPatterns) {
			buf.WriteString(defaultYAMLMergeHeader)
		}
		for _, pat := range missingYAML {
			buf.WriteString(pat)
			buf.WriteString(" merge=" + YAMLDriverName + "\n")
		}
	}
	if len(missingDiff) > 0 {
		if buf.Len() > 0 && !bytes.HasSuffix(buf.Bytes(), []byte("\n\n")) {
			buf.WriteByte('\n')
		}
		if len(missingDiff) == len(DiffPatterns) {
			buf.WriteString(defaultSceneDiffHeader)
		}
		for _, pat := range missingDiff {
			buf.WriteString(pat)
			buf.WriteString(" diff=" + DriverName + "\n")
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func isKnownDriver(name string) bool {
	return name == DriverName || name == IndexDriverName || name == YAMLDriverName
}

// detectGitAttributes reports which NSGo merge drivers are active via .gitattributes in dir
// or its ancestors up to repoRoot (or Git's effective attributes, such as .git/info/attributes),
// along with the deepest matching .gitattributes path on disk.
func detectGitAttributes(dir, repoRoot string, runGit GitRunner) ([]string, string) {
	dirs := ancestorChain(dir, repoRoot)

	// Track each pattern's effective merge attribute from repoRoot down to dir so child files
	// and later lines override earlier entries for the same pattern.
	patternDriver := make(map[string]string)
	patternFile := make(map[string]string)
	for _, d := range dirs {
		attrPath := filepath.Join(d, ".gitattributes")
		data, err := os.ReadFile(attrPath)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			fields := strings.Fields(trimmed)
			if len(fields) < 2 {
				continue
			}
			pat := fields[0]
			for _, attr := range fields[1:] {
				switch {
				case strings.HasPrefix(attr, "merge=") && isKnownDriver(strings.TrimPrefix(attr, "merge=")):
					drv := strings.TrimPrefix(attr, "merge=")
					patternDriver[pat] = drv
					patternFile[pat] = attrPath
				case attr == "-merge" || attr == "!merge" || attr == "merge" || strings.HasPrefix(attr, "merge="):
					patternDriver[pat] = ""
					delete(patternFile, pat)
				}
			}
		}
	}

	driverPatterns := make(map[string][]string)
	var allMatchedPatterns []string
	for pat, drv := range patternDriver {
		if isKnownDriver(drv) {
			driverPatterns[drv] = append(driverPatterns[drv], pat)
			allMatchedPatterns = append(allMatchedPatterns, pat)
		}
	}
	slices.Sort(allMatchedPatterns)

	// Ask Git directly for root-level probes so .git/info/attributes, global attributes,
	// and cross-pattern overrides (such as "*.yaml -merge") are respected when git supports it.
	probeMatched, probeOverridden := probeGitCheckAttr(dir, runGit)

	activeSet := make(map[string]bool)
	for drv := range probeMatched {
		activeSet[drv] = true
	}
	for drv, pats := range driverPatterns {
		if activeSet[drv] {
			continue
		}
		if probeOverridden[drv] {
			// Root-level default patterns for drv were explicitly unset or reassigned.
			// Keep active only if a more specific scoped pattern still names drv.
			if hasScopedPattern(drv, pats) {
				activeSet[drv] = true
			}
			continue
		}
		activeSet[drv] = true
	}

	if len(activeSet) == 0 {
		return nil, ""
	}
	active := make([]string, 0, len(activeSet))
	for drv := range activeSet {
		active = append(active, drv)
	}
	slices.Sort(active)

	attrPath := ""
	if len(allMatchedPatterns) > 0 {
		attrPath = deepestAttrPath(allMatchedPatterns, patternFile)
	}
	return active, attrPath
}

func hasScopedPattern(drv string, pats []string) bool {
	defaultPats := map[string]bool{}
	switch drv {
	case DriverName:
		defaultPats["*.scene.yaml"] = true
		defaultPats["*.scene.yml"] = true
	case IndexDriverName:
		defaultPats["game.index.yaml"] = true
	case YAMLDriverName:
		for _, p := range KeyedYAMLPatterns {
			defaultPats[p] = true
		}
	}
	for _, pat := range pats {
		if !defaultPats[pat] {
			return true
		}
	}
	return false
}

// detectDiffAttributes reports whether .gitattributes in dir or its ancestors up to repoRoot
// (or Git's effective attributes, such as .git/info/attributes) routes scene, prefab or data
// table files to diff=nsgo-scene.
func detectDiffAttributes(dir, repoRoot string, runGit GitRunner) (bool, string) {
	matched := ""
	for _, d := range ancestorChain(dir, repoRoot) {
		attrPath := filepath.Join(d, ".gitattributes")
		data, err := os.ReadFile(attrPath)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			fields := strings.Fields(trimmed)
			if len(fields) < 2 {
				continue
			}
			for _, attr := range fields[1:] {
				switch {
				case attr == "diff="+DriverName:
					matched = attrPath
				case attr == "-diff" || attr == "!diff" || attr == "diff" || strings.HasPrefix(attr, "diff="):
					matched = ""
				}
			}
		}
	}
	// Ask Git directly so .git/info/attributes, global attributes and cross-pattern
	// overrides (such as "*.yaml -diff") are respected when git supports it.
	out, err := runGit(dir, "check-attr", "diff", "--", ".nsgo-scene-probe.scene.yaml", ".nsgo-scene-probe.prefab.yaml", ".nsgo-scene-probe.table.yaml")
	if err == nil && out != "" {
		for _, line := range strings.Split(out, "\n") {
			idx := strings.LastIndex(line, ": diff: ")
			if idx < 0 {
				continue
			}
			if strings.TrimSpace(line[idx+len(": diff: "):]) == DriverName {
				return true, matched
			}
		}
	}
	return matched != "", matched
}

func deepestAttrPath(patterns []string, patternFile map[string]string) string {
	best := ""
	for _, pat := range patterns {
		p := patternFile[pat]
		if len(p) > len(best) || (len(p) == len(best) && p < best) {
			best = p
		}
	}
	return best
}

func probeGitCheckAttr(dir string, runGit GitRunner) (matched map[string]bool, overridden map[string]bool) {
	matched = make(map[string]bool)
	overridden = make(map[string]bool)

	type probeGroup struct {
		driver string
		files  []string
	}
	groups := []probeGroup{
		{DriverName, []string{".nsgo-scene-probe.scene.yaml", ".nsgo-scene-probe.scene.yml"}},
		{IndexDriverName, []string{"game.index.yaml"}},
		{YAMLDriverName, []string{
			"game.yaml",
			".nsgo-probe.prefab.yaml",
			".nsgo-probe.screen.yaml",
			"data/.nsgo-probe.yaml",
			"locales/.nsgo-probe.yaml",
		}},
	}
	args := []string{"check-attr", "merge", "--"}
	fileToDriver := make(map[string]string)
	for _, g := range groups {
		for _, f := range g.files {
			args = append(args, f)
			fileToDriver[f] = g.driver
		}
	}
	out, err := runGit(dir, args...)
	if err != nil || out == "" {
		return matched, overridden
	}

	parsedCount := make(map[string]int)
	overrideCount := make(map[string]int)
	for _, line := range strings.Split(out, "\n") {
		idx := strings.LastIndex(line, ": merge: ")
		if idx < 0 {
			continue
		}
		file := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+len(": merge: "):])
		if isKnownDriver(val) {
			matched[val] = true
		}
		drv, ok := fileToDriver[file]
		if !ok {
			continue
		}
		parsedCount[drv]++
		if val != drv && val != "unspecified" {
			overrideCount[drv]++
		}
	}
	for drv, n := range parsedCount {
		if !matched[drv] && n > 0 && overrideCount[drv] == n {
			overridden[drv] = true
		}
	}
	return matched, overridden
}

// ancestorChain returns directories from repoRoot down to dir (inclusive),
// resolving symlinks so macOS /var vs /private/var differences do not prevent matching.
func ancestorChain(dir, repoRoot string) []string {
	realDir := canonicalPath(dir)
	realRoot := canonicalPath(repoRoot)
	if realDir == "" {
		return nil
	}
	if realRoot == "" {
		return []string{realDir}
	}
	rel, err := filepath.Rel(realRoot, realDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return []string{realDir}
	}
	if rel == "." {
		return []string{realRoot}
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	chain := make([]string, 0, len(parts)+1)
	cur := realRoot
	chain = append(chain, cur)
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		cur = filepath.Join(cur, p)
		chain = append(chain, cur)
	}
	return chain
}

func canonicalPath(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return eval
	}
	return abs
}
