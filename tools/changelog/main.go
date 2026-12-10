// Command changelog keeps CHANGELOG.md's Unreleased section in fragments: each pull request adds a file to changelog.d instead of a line in the section, so pull requests do not conflict with each other there, and a release folds the fragments into CHANGELOG.md.
//
//	go run ./tools/changelog check
//	go run ./tools/changelog collect
//	go run ./tools/changelog release [-date YYYY-MM-DD] X.Y.Z
//	go run ./tools/changelog verify-release X.Y.Z
//	go run ./tools/changelog notes [-max N] [-link URL] X.Y.Z
//	go run ./tools/changelog bump X.Y.Z
//
// check validates the fragments; collect moves their bullets to the end of the matching "### Kind" subsections of Unreleased and deletes them; release collects them and turns Unreleased into the version's section above a fresh one. verify-release fails unless a tag of the version would ship everything it records: no fragment left in changelog.d, an empty Unreleased and a non-empty section for the version. notes prints the version's section, as release.yml publishes it, shortened to whole subsections and a link to the full section when it is longer than -max characters. bump rewrites the repository's release version files (README.md, .github/readme/README.*.md, apps/editor/nsgo.yaml, apps/launcher/nsgo.yaml, and template go.mod.tmpl pins) to X.Y.Z. It works on the repository the current directory is in.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	changelogFile = "CHANGELOG.md"
	fragmentDir   = ".github/changelog.d"
	// readme explains the directory to contributors; it is not a fragment and keeps the directory in Git when no fragment is left.
	readme            = "README.md"
	unreleasedHeading = "## Unreleased"
)

// kinds are Keep a Changelog's types, in the order CHANGELOG.md lists their subsections.
var kinds = []string{"Added", "Changed", "Deprecated", "Removed", "Fixed", "Security"}

var (
	fragmentName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*\.md$`)
	versionRE    = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
)

// fragment is one file of changelog.d: its bullets by kind, each a whole line starting with "- ".
type fragment struct {
	name    string
	bullets [][]string
}

func main() {
	root, err := repoRoot()
	if err == nil {
		err = run(root, os.Args[1:], time.Now())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// repoRoot is the nearest directory up from the current one that holds CHANGELOG.md.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, changelogFile)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s in this directory or above it", changelogFile)
		}
		dir = parent
	}
}

func usage() error {
	return errors.New("usage: changelog check | collect | release [-date YYYY-MM-DD] X.Y.Z | verify-release X.Y.Z | notes [-max N] [-link URL] X.Y.Z | bump X.Y.Z")
}

func run(root string, args []string, now time.Time) error {
	if len(args) == 0 {
		return usage()
	}
	switch cmd, rest := args[0], args[1:]; cmd {
	case "check":
		if len(rest) != 0 {
			return usage()
		}
		frags, err := readFragments(root)
		if err != nil {
			return err
		}
		fmt.Printf("%d changelog fragments\n", len(frags))
		return nil
	case "collect":
		if len(rest) != 0 {
			return usage()
		}
		n, err := collect(root)
		if err != nil {
			return err
		}
		fmt.Printf("collected %d fragments into %s\n", n, changelogFile)
		return nil
	case "release":
		fs := flag.NewFlagSet("release", flag.ContinueOnError)
		date := fs.String("date", now.UTC().Format(time.DateOnly), "the release's date")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return usage()
		}
		return release(root, fs.Arg(0), *date)
	case "verify-release":
		if len(rest) != 1 {
			return usage()
		}
		if err := verifyRelease(root, rest[0]); err != nil {
			return err
		}
		fmt.Printf("%s is ready to release %s\n", changelogFile, rest[0])
		return nil
	case "notes":
		fs := flag.NewFlagSet("notes", flag.ContinueOnError)
		limit := fs.Int("max", 0, "the most characters to print, or 0 for no limit")
		link := fs.String("link", "", "the URL of CHANGELOG.md that a shortened section links to")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return usage()
		}
		data, err := os.ReadFile(filepath.Join(root, changelogFile))
		if err != nil {
			return err
		}
		out, err := notes(string(data), fs.Arg(0), *limit, *link)
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "bump":
		if len(rest) != 1 {
			return usage()
		}
		return bump(root, rest[0])
	}
	return usage()
}

type versionRewrite struct {
	path string
	fn   func(string) (string, int)
}

type plannedWrite struct {
	path string
	data []byte
}

var (
	readmeVersionRE   = regexp.MustCompile("(?m)^(\\|\\s*`)v[0-9]+\\.[0-9]+\\.[0-9]+(?:-[0-9A-Za-z.-]+)?(\\s*`\\s*\\|)")
	manifestVersionRE = regexp.MustCompile(`(?m)^(version:[ \t]*)[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?([ \t]*\r?)$`)
	moduleVersionRE   = regexp.MustCompile(`(github\.com/nsgo-dev/game\s+)v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?`)
)

func replaceMatches(text string, re *regexp.Regexp, replacement func(string) string) (string, int) {
	count := 0
	out := re.ReplaceAllStringFunc(text, func(match string) string {
		count++
		return replacement(match)
	})
	return out, count
}

func rewriteReadmeVersion(version string) func(string) (string, int) {
	return func(s string) (string, int) {
		return replaceMatches(s, readmeVersionRE, func(m string) string {
			return readmeVersionRE.ReplaceAllString(m, "${1}v"+version+"${2}")
		})
	}
}

func replaceVersionFiles(root, version string) (int, error) {
	// docs/en/index.md and docs/zh/index.md follow main without a hardcoded release number (#1557),
	// and the website names the latest release from the repository's Git tags (apps/website/plugins/release.ts).
	entries := []versionRewrite{
		{path: "README.md", fn: rewriteReadmeVersion(version)},
	}
	for _, manifest := range []string{"apps/editor/nsgo.yaml", "apps/launcher/nsgo.yaml"} {
		entries = append(entries, versionRewrite{path: manifest, fn: func(s string) (string, int) {
			return replaceMatches(s, manifestVersionRE, func(m string) string {
				return manifestVersionRE.ReplaceAllString(m, "${1}"+version+"${2}")
			})
		}})
	}

	readmeDir := filepath.Join(".github", "readme")
	readmeEntries, err := os.ReadDir(filepath.Join(root, readmeDir))
	if err != nil {
		return 0, err
	}
	localizedCount := 0
	for _, e := range readmeEntries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "README") || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		entries = append(entries, versionRewrite{
			path: filepath.Join(readmeDir, e.Name()),
			fn:   rewriteReadmeVersion(version),
		})
		localizedCount++
	}
	if localizedCount == 0 {
		return 0, fmt.Errorf("%s has no localized README files to bump", filepath.ToSlash(readmeDir))
	}

	templateRoots := []string{
		"template",
		filepath.Join("internal", "gamecli", "_templates"),
	}
	for _, dir := range templateRoots {
		found := 0
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || d.Name() != "go.mod.tmpl" {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			entries = append(entries, versionRewrite{
				path: rel,
				fn: func(s string) (string, int) {
					return replaceMatches(s, moduleVersionRE, func(m string) string {
						return moduleVersionRE.ReplaceAllString(m, "${1}v"+version)
					})
				},
			})
			found++
			return nil
		})
		if err != nil {
			return 0, err
		}
		if found == 0 {
			return 0, fmt.Errorf("%s has no go.mod.tmpl files to bump", filepath.ToSlash(dir))
		}
	}

	// Plan every rewrite before writing so a failure leaves the working tree untouched.
	writes := make([]plannedWrite, 0, len(entries))
	for _, entry := range entries {
		pw, err := planVersionRewrite(root, entry, version)
		if err != nil {
			return 0, err
		}
		writes = append(writes, pw)
	}
	for _, pw := range writes {
		if err := os.WriteFile(pw.path, pw.data, 0o644); err != nil {
			return 0, err
		}
	}
	return len(writes), nil
}

func planVersionRewrite(root string, entry versionRewrite, version string) (plannedWrite, error) {
	path := filepath.Join(root, entry.path)
	data, err := os.ReadFile(path)
	if err != nil {
		return plannedWrite{}, err
	}
	out, matches := entry.fn(string(data))
	if matches == 0 {
		return plannedWrite{}, fmt.Errorf("%s has no release version to bump to %s", filepath.ToSlash(entry.path), version)
	}
	if out == string(data) {
		return plannedWrite{}, fmt.Errorf("%s already has release version %s", filepath.ToSlash(entry.path), version)
	}
	return plannedWrite{path: path, data: []byte(out)}, nil
}

func bump(root, version string) error {
	if !versionRE.MatchString(version) {
		return fmt.Errorf("version %q is not X.Y.Z or X.Y.Z-suffix", version)
	}
	count, err := replaceVersionFiles(root, version)
	if err != nil {
		return err
	}
	fmt.Printf("bumped %d version files to %s\n", count, version)
	return nil
}

func kindIndex(name string) int {
	return slices.IndexFunc(kinds, func(k string) bool { return strings.EqualFold(k, name) })
}

// parseFragment reads a fragment: "### Kind" headings, each followed by one-line bullets.
func parseFragment(name string, data []byte) (fragment, error) {
	f := fragment{name: name, bullets: make([][]string, len(kinds))}
	kind, count := -1, 0
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, " \t\r")
		switch {
		case line == "":
		case strings.HasPrefix(line, "#"):
			title, ok := strings.CutPrefix(line, "### ")
			kind = kindIndex(strings.TrimSpace(title))
			if !ok || kind < 0 {
				return f, fmt.Errorf("%s:%d: a heading is ### and one of %s", name, i+1, strings.Join(kinds, ", "))
			}
		case strings.HasPrefix(line, "- ") && strings.TrimSpace(line[2:]) != "":
			if kind < 0 {
				return f, fmt.Errorf("%s:%d: a bullet goes under a ### heading naming its type", name, i+1)
			}
			f.bullets[kind] = append(f.bullets[kind], line)
			count++
		default:
			return f, fmt.Errorf("%s:%d: a fragment holds only ### headings and one-line \"- \" bullets", name, i+1)
		}
	}
	if count == 0 {
		return f, fmt.Errorf("%s: no bullets", name)
	}
	return f, nil
}

// readFragments reads changelog.d in name order, reporting every invalid file at once.
func readFragments(root string) ([]fragment, error) {
	entries, err := os.ReadDir(filepath.Join(root, fragmentDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var frags []fragment
	var errs []error
	for _, e := range entries {
		name := e.Name()
		if name == readme {
			continue
		}
		if e.IsDir() || !fragmentName.MatchString(name) {
			errs = append(errs, fmt.Errorf("%s/%s: a fragment is a file named in kebab case ending in .md, such as keep-keys-held-through-reset.md", fragmentDir, name))
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, fragmentDir, name))
		if err != nil {
			return nil, err
		}
		f, err := parseFragment(fragmentDir+"/"+name, data)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		frags = append(frags, f)
	}
	return frags, errors.Join(errs...)
}

// unreleased splits a changelog around its Unreleased section's body: what comes before and including the heading, the body's lines, and the next section on.
func unreleased(text string) (head string, body []string, tail string, err error) {
	lines := strings.SplitAfter(text, "\n")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.TrimRight(l, " \t\r\n") == unreleasedHeading })
	if start < 0 {
		return "", nil, "", fmt.Errorf("%s has no %q heading", changelogFile, unreleasedHeading)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}
	for _, l := range lines[start+1 : end] {
		body = append(body, strings.TrimRight(l, "\r\n"))
	}
	return strings.Join(lines[:start+1], ""), body, strings.Join(lines[end:], ""), nil
}

// subsections splits Unreleased's body into its "### Kind" subsections' bullet lines, keeping every other line of a subsection as it is. A line before the first subsection, or a subsection that names no kind, is refused, as a fold could not keep it in place.
func subsections(body []string) ([][]string, error) {
	subs := make([][]string, len(kinds))
	kind := -1
	for _, l := range body {
		if title, ok := strings.CutPrefix(l, "### "); ok {
			kind = kindIndex(strings.TrimSpace(title))
			if kind < 0 {
				return nil, fmt.Errorf("%s's Unreleased has a %q subsection; use one of %s", changelogFile, l, strings.Join(kinds, ", "))
			}
			continue
		}
		if kind < 0 {
			if strings.TrimSpace(l) != "" {
				return nil, fmt.Errorf("%s's Unreleased has %q before its first ### subsection", changelogFile, l)
			}
			continue
		}
		subs[kind] = append(subs[kind], l)
	}
	for k := range subs {
		subs[k] = trimBlank(subs[k])
	}
	return subs, nil
}

func trimBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// render writes a heading, its subsections in kind order with a blank line around each, and the rest of the file.
func render(head string, subs [][]string, tail string) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(head, "\r\n"))
	b.WriteString("\n")
	for k, lines := range subs {
		if len(lines) == 0 {
			continue
		}
		b.WriteString("\n### " + kinds[k] + "\n\n")
		b.WriteString(strings.Join(lines, "\n"))
		b.WriteString("\n")
	}
	if tail != "" {
		b.WriteString("\n")
	}
	b.WriteString(tail)
	return b.String()
}

// fold appends the fragments' bullets to the end of their kinds' subsections of Unreleased, by fragment name, creating a subsection a kind lacks.
func fold(text string, frags []fragment) (string, error) {
	head, body, tail, err := unreleased(text)
	if err != nil {
		return "", err
	}
	subs, err := subsections(body)
	if err != nil {
		return "", err
	}
	for k := range kinds {
		for _, f := range frags {
			subs[k] = append(subs[k], f.bullets[k]...)
		}
	}
	return render(head, subs, tail), nil
}

// collect folds changelog.d into CHANGELOG.md, writing the changelog before deleting any fragment.
func collect(root string) (int, error) {
	frags, err := readFragments(root)
	if err != nil {
		return 0, err
	}
	path := filepath.Join(root, changelogFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text, err := fold(string(data), frags)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return 0, err
	}
	for _, f := range frags {
		if err := os.Remove(filepath.Join(root, f.name)); err != nil {
			return 0, err
		}
	}
	return len(frags), nil
}

// cut turns Unreleased into the version's section, "## [X.Y.Z] - date" as release.yml reads it, above a fresh, empty Unreleased.
func cut(text, version, date string) (string, error) {
	if !versionRE.MatchString(version) {
		return "", fmt.Errorf("version %q is not X.Y.Z or X.Y.Z-suffix", version)
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return "", fmt.Errorf("date %q is not YYYY-MM-DD", date)
	}
	heading := "## [" + version + "]"
	for _, l := range strings.Split(text, "\n") {
		if l == heading || strings.HasPrefix(l, heading+" ") {
			return "", fmt.Errorf("%s already has a %s section", changelogFile, heading)
		}
	}
	head, body, tail, err := unreleased(text)
	if err != nil {
		return "", err
	}
	subs, err := subsections(body)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(subs, func(lines []string) bool { return len(lines) > 0 }) {
		return "", fmt.Errorf("%s's Unreleased section is empty: nothing to release", changelogFile)
	}
	return render(head, make([][]string, len(kinds)), render(heading+" - "+date, subs, tail)), nil
}

func release(root, version, date string) error {
	path := filepath.Join(root, changelogFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Cut a copy first, so a bad version or an existing section leaves the fragments in place.
	frags, err := readFragments(root)
	if err != nil {
		return err
	}
	folded, err := fold(string(data), frags)
	if err != nil {
		return err
	}
	if _, err := cut(folded, version, date); err != nil {
		return err
	}
	n, err := collect(root)
	if err != nil {
		return err
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return err
	}
	text, err := cut(string(data), version, date)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Printf("collected %d fragments and wrote the %s section of %s; review it, then merge it and tag v%s\n", n, version, changelogFile, version)
	return nil
}

// verifyRelease reports every reason a tag of version would ship notes that are not in its section: fragments still in changelog.d, lines in Unreleased, or no section for the version.
func verifyRelease(root, version string) error {
	version = strings.TrimPrefix(version, "v")
	if !versionRE.MatchString(version) {
		return fmt.Errorf("version %q is not X.Y.Z or X.Y.Z-suffix", version)
	}
	var errs []error
	frags, err := readFragments(root)
	if err != nil {
		errs = append(errs, err)
	}
	if len(frags) > 0 {
		names := make([]string, len(frags))
		for i, f := range frags {
			names[i] = f.name
		}
		errs = append(errs, fmt.Errorf("%s still holds %d fragments, which this release would not mention (%s); run go run ./tools/changelog release %s before tagging", fragmentDir, len(frags), strings.Join(names, ", "), version))
	}
	data, err := os.ReadFile(filepath.Join(root, changelogFile))
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	text := string(data)
	if _, body, _, err := unreleased(text); err != nil {
		errs = append(errs, err)
	} else if slices.ContainsFunc(body, func(l string) bool {
		return strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "#")
	}) {
		errs = append(errs, fmt.Errorf("%s's Unreleased section is not empty, so this release would not mention what it lists", changelogFile))
	}
	if _, _, err := section(text, version); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// section finds the version's section, under a heading whose first word is X.Y.Z, vX.Y.Z or either in brackets, and returns its heading's text and its body without leading and trailing blank lines. The body ends at the next "## " heading or at the link reference definitions at the end of the file.
func section(text, version string) (heading string, body []string, err error) {
	version = strings.TrimPrefix(version, "v")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	start := -1
	for i, l := range lines {
		title, ok := strings.CutPrefix(l, "## ")
		if !ok {
			continue
		}
		title = strings.TrimSpace(title)
		token, _, _ := strings.Cut(title, " ")
		if len(token) >= 2 && token[0] == '[' && token[len(token)-1] == ']' {
			token = token[1 : len(token)-1]
		}
		if token == version || token == "v"+version {
			heading, start = title, i
			break
		}
	}
	if start < 0 {
		return "", nil, fmt.Errorf("%s has no section for %s (a heading such as \"## [%s] - YYYY-MM-DD\")", changelogFile, version, version)
	}
	for _, l := range lines[start+1:] {
		if strings.HasPrefix(l, "## ") || linkDefinition.MatchString(l) {
			break
		}
		body = append(body, l)
	}
	body = trimBlank(body)
	if len(body) == 0 {
		return "", nil, fmt.Errorf("%s's section for %s is empty", changelogFile, version)
	}
	return heading, body, nil
}

var linkDefinition = regexp.MustCompile(`^\[[^\]]+\]:\s+`)

// shortenOrder is the order notes keeps a long section's subsections whole in: the ones an upgrading user must read first, then Fixed, then Added, which is the longest. A subsection under another name comes last.
var shortenOrder = []string{"Deprecated", "Removed", "Changed", "Security", "Fixed", "Added"}

// notes renders the version's section for a release body. A section longer than limit characters (a limit of 0 has none) keeps its lines before the first subsection and as many whole subsections as fit, in shortenOrder; each other subsection keeps its heading and a line that counts its entries and points to the full section at link, so nothing is cut partway through a list.
func notes(text, version string, limit int, link string) (string, error) {
	heading, body, err := section(text, version)
	if err != nil {
		return "", err
	}
	full := strings.Join(body, "\n") + "\n"
	if limit <= 0 || utf8.RuneCountInString(full) <= limit {
		return full, nil
	}
	if link == "" {
		return "", fmt.Errorf("%s's section for %s is %d characters, over %d, and shortening it needs -link", changelogFile, version, utf8.RuneCountInString(full), limit)
	}
	target := link + "#" + anchor(heading)

	// Split the body into what precedes the first subsection and the subsections, each a heading and its lines.
	type sub struct {
		title  string
		lines  []string
		whole  bool
		cost   int
		stub   string
		amount int
	}
	var preamble []string
	var subs []*sub
	for _, l := range body {
		if title, ok := strings.CutPrefix(l, "### "); ok {
			subs = append(subs, &sub{title: strings.TrimSpace(title)})
			continue
		}
		if len(subs) == 0 {
			preamble = append(preamble, l)
			continue
		}
		subs[len(subs)-1].lines = append(subs[len(subs)-1].lines, l)
	}
	render := func() string {
		var b strings.Builder
		if p := trimBlank(preamble); len(p) > 0 {
			b.WriteString(strings.Join(p, "\n") + "\n\n")
		}
		for _, s := range subs {
			b.WriteString("### " + s.title + "\n\n")
			if s.whole {
				b.WriteString(strings.Join(trimBlank(s.lines), "\n") + "\n\n")
			} else {
				b.WriteString(s.stub + "\n\n")
			}
		}
		fmt.Fprintf(&b, "---\n\nThese notes leave out the entries of some subsections to fit GitHub's limit on a release body; the full notes are in [CHANGELOG.md](%s).\n", target)
		return b.String()
	}
	for _, s := range subs {
		for _, l := range s.lines {
			if strings.HasPrefix(l, "- ") {
				s.amount++
			}
		}
		s.stub = fmt.Sprintf("_%d entries, listed in the [full notes](%s)._", s.amount, target)
		s.cost = utf8.RuneCountInString(strings.Join(trimBlank(s.lines), "\n")) - utf8.RuneCountInString(s.stub)
	}
	rank := func(s *sub) int {
		if i := slices.Index(shortenOrder, s.title); i >= 0 {
			return i
		}
		return len(shortenOrder)
	}
	order := slices.Clone(subs)
	slices.SortStableFunc(order, func(a, b *sub) int { return rank(a) - rank(b) })
	used := utf8.RuneCountInString(render())
	if used > limit {
		return "", fmt.Errorf("%s's section for %s does not fit in %d characters even without its entries", changelogFile, version, limit)
	}
	for _, s := range order {
		if used+s.cost <= limit {
			s.whole = true
			used += s.cost
		}
	}
	return render(), nil
}

// anchor is the fragment GitHub links a Markdown heading to: lower case, spaces as hyphens, and every character but letters, digits, hyphens and underscores dropped.
func anchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}
