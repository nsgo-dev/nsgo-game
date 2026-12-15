// Privacy rules shared by the repository scan (TestNoPrivateFindings) and the release package scan (internal/pkgscan): the file names, personal paths and credential shapes the repository refuses to carry.
package repocheck

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// PrivacyExemptionsPath is the versioned list of reviewed privacy findings that are safe to keep, relative to the repository root.
const PrivacyExemptionsPath = "internal/repocheck/testdata/privacy-exemptions.yaml"

// Exemption allows the findings in one tracked file: only those whose matched text contains Pattern, or every finding in the file when Pattern is empty.
type Exemption struct {
	Path    string `yaml:"path"`
	Pattern string `yaml:"pattern,omitempty"`
	Reason  string `yaml:"reason"`
}

// Exemptions is the document stored at privacyExemptionsPath.
type Exemptions struct {
	Version int         `yaml:"version"`
	Entries []Exemption `yaml:"entries"`
}

// Finding is one rule hit in one tracked file. A hit in a binary file has no line: Binary is set and Offset is the byte offset of the match.
type Finding struct {
	Path   string
	Line   int
	Rule   string
	Match  string
	Binary bool
	Offset int
}

func (f Finding) String() string {
	if f.Binary {
		return fmt.Sprintf("%s: byte %d: %s %q", f.Path, f.Offset, f.Rule, f.Match)
	}
	return fmt.Sprintf("%s:%d: %s %q", f.Path, f.Line, f.Rule, f.Match)
}

type secretRule struct {
	name    string
	pattern *regexp.Regexp
	// hints are literals at least one of which every match contains; the pattern runs only over text that holds one. Most patterns start with \b, which leaves Go's regexp no literal prefix to skip ahead to, so without hints every rule steps its matcher through every byte of every tracked file: TestNoPrivateFindings took 80 seconds, and over 14 minutes under the race detector.
	hints []string
	// fold marks a case-insensitive pattern: its hints are lower case and are looked for in the case-folded text.
	fold bool
}

// mayMatch reports whether text, or folded (its case-folded form, for a fold rule), holds one of the rule's hints.
func (r secretRule) mayMatch(text, folded []byte) bool {
	if r.fold {
		return containsAny(folded, r.hints)
	}
	return containsAny(text, r.hints)
}

func containsAny(text []byte, hints []string) bool {
	for _, h := range hints {
		if bytes.Contains(text, []byte(h)) {
			return true
		}
	}
	return false
}

// foldCase maps text so that every string a case-insensitive pattern matches as a lower-case ASCII word appears in it as that word: upper-casing first takes the long s (U+017F) to S, lower-casing then takes S and the Kelvin sign (U+212A) to s and k, the other members of their case-folding orbits.
func foldCase(text []byte) []byte {
	return bytes.ToLower(bytes.ToUpper(text))
}

var (
	privacyRulesOnce sync.Once
	privateFileName  *regexp.Regexp
	personalPath     *regexp.Regexp
	// personalPathHints are literals every personalPath match contains: "/Users/" and the Windows forms hold "Users".
	personalPathHints = []string{"Users", "/home/"}
	secretRules       []secretRule
)

func initPrivacyRules() {
	privacyRulesOnce.Do(func() {
		// privateFileName matches the base names of files that hold credentials or machine-local state.
		privateFileName = regexp.MustCompile(`(?i)^(?:\.env(?:\..+)?|\.npmrc|\.pypirc|\.netrc|\.git-credentials|id_(?:rsa|dsa|ecdsa|ed25519)|.+\.(?:pem|key|p8|p12|pfx|jks|keystore|mobileprovision)|\.DS_Store)$`)
		// personalPath matches a home directory on macOS, Linux or Windows; group 1 is the path up to and including the separator after the user name, group 2 the user name. It does not match after a letter, digit or dot, so a URL path such as example.com/home/docs/ is not a home directory.
		personalPath = regexp.MustCompile(`(?m)(?:^|[^A-Za-z0-9_.-])((?:/(?:Users|home)/|[A-Za-z]:(?:\\\\|\\|/)Users(?:\\\\|\\|/))([A-Za-z0-9._-]+)(?:/|\\))`)
		// secretRules match credential formats with a recognisable shape, so a hit is very likely a real key rather than a word in prose.
		secretRules = []secretRule{
			{name: "AWS access key", pattern: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), hints: []string{"AKIA", "ASIA"}},
			{name: "GitHub token", pattern: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})`), hints: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}},
			{name: "Anthropic API key", pattern: regexp.MustCompile(`\bsk-ant-(?:api|admin)\d{2}-[A-Za-z0-9_-]{80,}`), hints: []string{"sk-ant-"}},
			{name: "OpenAI API key", pattern: regexp.MustCompile(`\bsk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{20,}T3BlbkFJ[A-Za-z0-9_-]{20,}`), hints: []string{"T3BlbkFJ"}},
			{name: "Slack token", pattern: regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`), hints: []string{"xox"}},
			{name: "Google API key", pattern: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), hints: []string{"AIza"}},
			{name: "Stripe live key", pattern: regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{24,}`), hints: []string{"_live_"}},
			// A key block counts only with a body that looks like base64, so tests that build "BEGIN PRIVATE KEY" around a short fake body do not fire.
			{name: "private key block", pattern: regexp.MustCompile(`-----BEGIN (?:[A-Z]+ )*PRIVATE KEY-----(?:\r?\n|\\r?\\n)[A-Za-z0-9+/=]{40,}`), hints: []string{"PRIVATE KEY-----"}},
			{name: "secret assignment", pattern: regexp.MustCompile(`(?im)(?:^|[^A-Za-z0-9])(?:api[_-]?key|access[_-]?key|secret|token|password|passwd)["']?\s*[:=]\s*["'][A-Za-z0-9+/_=]{32,}["']`), hints: []string{"key", "secret", "token", "passw"}, fold: true},
		}
	})
}

func isPlaceholderUser(u string) bool {
	switch u {
	case "you", "your-name", "yourname", "user", "username", "me",
		"name", "test", "example", "someone", "runner", "Shared":
		return true
	}
	return false
}

// ParsePrivacyExemptions decodes and validates an exemptions document: version 1, unknown fields refused, every entry with a clean relative path and a reason, sorted by path and pattern without duplicates.
func ParsePrivacyExemptions(data []byte) (Exemptions, error) {
	var x Exemptions
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&x); err != nil {
		return x, fmt.Errorf("privacy exemptions: %w", err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return x, errors.New("privacy exemptions: want exactly one YAML document")
	}
	if x.Version != 1 {
		return x, fmt.Errorf("privacy exemptions: version %d, want 1", x.Version)
	}
	for i, e := range x.Entries {
		if !fs.ValidPath(e.Path) || e.Path == "." {
			return x, fmt.Errorf("privacy exemptions: entry %d: path %q is not a clean repository-relative path", i, e.Path)
		}
		if strings.TrimSpace(e.Reason) == "" {
			return x, fmt.Errorf("privacy exemptions: entry %d (%s): reason is required", i, e.Path)
		}
		if i > 0 {
			prev := x.Entries[i-1]
			switch c := cmp.Or(cmp.Compare(prev.Path, e.Path), cmp.Compare(prev.Pattern, e.Pattern)); {
			case c == 0:
				return x, fmt.Errorf("privacy exemptions: entry %d (%s): duplicate path and pattern", i, e.Path)
			case c > 0:
				return x, fmt.Errorf("privacy exemptions: entry %d (%s): entries must be sorted by path, then pattern", i, e.Path)
			}
		}
	}
	return x, nil
}

// EncodePrivacyExemptions writes the document in the committed layout, so a parse and encode round trip reproduces the file.
func EncodePrivacyExemptions(x Exemptions) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(x); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ScanPrivacy applies the file name, personal path and secret rules to the named files of fsys, as the repository scan does. Symbolic links, directories (such as submodules), missing files and binary files (any NUL byte) are skipped.
func ScanPrivacy(fsys fs.FS, names []string) ([]Finding, error) {
	return scanPrivacy(fsys, names, nil)
}

// Coverage counts how ScanShippedFiles scanned a package's files, so its caller can say what each rule saw: Text files got every rule, Binary files only the secret rules (ScanBinary), and Links only the personal path rule over their targets (ScanLinkTarget).
type Coverage struct {
	Text, Binary, Links int
}

// ScanShippedFiles applies the rules to the named files of a package's contents, which, unlike the repository, are mostly binary. It does what ScanPrivacy does and also runs the secret rules over the printable bytes of binary files (ScanBinary) and the personal path rule over the targets of symbolic links (ScanLinkTarget), and it counts how each file was scanned.
func ScanShippedFiles(fsys fs.FS, names []string) ([]Finding, Coverage, error) {
	var c Coverage
	findings, err := scanPrivacy(fsys, names, &c)
	return findings, c, err
}

// scanPrivacy is ScanPrivacy when shipped is nil and ScanShippedFiles, counting into shipped, otherwise.
func scanPrivacy(fsys fs.FS, names []string, shipped *Coverage) ([]Finding, error) {
	initPrivacyRules()
	var out []Finding
	for _, name := range names {
		if base := path.Base(name); privateFileName.MatchString(base) {
			out = append(out, Finding{Path: name, Rule: "private file", Match: base})
			continue
		}
		info, err := fs.Lstat(fsys, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if shipped != nil && info.Mode()&fs.ModeSymlink != 0 {
			target, err := fs.ReadLink(fsys, name)
			if err != nil {
				return nil, err
			}
			shipped.Links++
			out = append(out, ScanLinkTarget(name, target)...)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		switch {
		case bytes.IndexByte(data, 0) < 0:
			if shipped != nil {
				shipped.Text++
			}
			out = append(out, ScanText(name, data)...)
		case shipped != nil:
			shipped.Binary++
			out = append(out, ScanBinary(name, data)...)
		}
	}
	return out, nil
}

// ScanText applies the personal path and secret rules to the text of the file name.
func ScanText(name string, text []byte) []Finding {
	initPrivacyRules()
	var out []Finding
	lineAt := func(i int) int { return bytes.Count(text[:i], []byte("\n")) + 1 }
	if containsAny(text, personalPathHints) {
		for _, m := range personalPath.FindAllSubmatchIndex(text, -1) {
			if isPlaceholderUser(string(text[m[4]:m[5]])) {
				continue
			}
			out = append(out, Finding{Path: name, Line: lineAt(m[2]), Rule: "personal path", Match: string(text[m[2]:m[3]])})
		}
	}
	folded := foldCase(text)
	for _, r := range secretRules {
		if !r.mayMatch(text, folded) {
			continue
		}
		for _, m := range r.pattern.FindAllIndex(text, -1) {
			out = append(out, Finding{Path: name, Line: lineAt(m[0]), Rule: r.name, Match: string(text[m[0]:m[1]])})
		}
	}
	return out
}

// ScanBinary applies the secret rules to the printable runs of a binary file, as strings(1) would list them: every byte outside printable ASCII, tab, line feed and carriage return separates runs. The personal path rule is not applied, because a compiled binary can carry build paths that are not private data, and the release builds use -trimpath so their own paths do not appear.
func ScanBinary(name string, data []byte) []Finding {
	initPrivacyRules()
	printable := make([]byte, len(data))
	for i, c := range data {
		if (c >= 0x20 && c < 0x7f) || c == '\t' || c == '\n' || c == '\r' {
			printable[i] = c
		} else {
			printable[i] = '\n'
		}
	}
	var out []Finding
	folded := foldCase(printable)
	for _, r := range secretRules {
		if !r.mayMatch(printable, folded) {
			continue
		}
		for _, m := range r.pattern.FindAllIndex(printable, -1) {
			out = append(out, Finding{Path: name, Rule: r.name, Match: string(printable[m[0]:m[1]]), Binary: true, Offset: m[0]})
		}
	}
	return out
}

// ScanLinkTarget applies the personal path rule to the target of the symbolic or hard link name, so a link into a build machine's home directory is reported even though the link itself is never followed.
func ScanLinkTarget(name, target string) []Finding {
	initPrivacyRules()
	// The trailing separator lets a link to the home directory itself, such as /home/alice, match.
	padded := target + "/"
	var out []Finding
	for _, m := range personalPath.FindAllStringSubmatchIndex(padded, -1) {
		if isPlaceholderUser(padded[m[4]:m[5]]) {
			continue
		}
		out = append(out, Finding{Path: name, Rule: "personal path in link target", Match: target})
	}
	return out
}

// ApplyPrivacyExemptions drops the exempted findings and returns the rest, with the entries that exempted nothing.
func ApplyPrivacyExemptions(findings []Finding, x Exemptions) (kept []Finding, unused []Exemption) {
	used := make([]bool, len(x.Entries))
	for _, f := range findings {
		exempt := false
		for i, e := range x.Entries {
			if e.Path == f.Path && (e.Pattern == "" || strings.Contains(f.Match, e.Pattern)) {
				used[i], exempt = true, true
			}
		}
		if !exempt {
			kept = append(kept, f)
		}
	}
	for i, e := range x.Entries {
		if !used[i] {
			unused = append(unused, e)
		}
	}
	return kept, unused
}
