// Package diaglog is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package diaglog writes the editor's bounded, redacted diagnostics logs and packages them into a diagnostics zip.
//
// A [Writer] keeps one stream (such as "editor", "agent", "mcp", "build" or "game") as JSON lines in <dir>/<stream>.log, rotated by size into <stream>.log.1, <stream>.log.2 and so on. Every line passes through a [Redactor] before it is written, and [Export] runs the files through it again before it zips them with a versioned manifest.yaml.
package diaglog

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// DefaultMaxBytes is the size at which a stream's current file is rotated when NewWriter is given no size.
const DefaultMaxBytes int64 = 4 << 20

// DefaultMaxFiles is how many files of one stream are kept, the current file included, when NewWriter is given no count.
const DefaultMaxFiles = 3

// MaxLineBytes is the longest message a Writer keeps; a longer one is cut there and marked with TruncatedMark.
const MaxLineBytes = 64 << 10

// TruncatedMark ends a message that was cut at MaxLineBytes.
const TruncatedMark = "<truncated>"

// ManifestVersion is the manifest.yaml schema version Export writes and ParseManifest reads.
const ManifestVersion = 1

// ManifestName is the manifest's file name inside the diagnostics zip.
const ManifestName = "manifest.yaml"

const fixManifest = "write manifest.yaml as version: 1 YAML with the fields Export writes"

// redactedMark is what Redact and RedactSecrets replace the Redactor's secrets with.
const redactedMark = "<redacted>"

// Redaction patterns, compiled lazily on first Redact call so importing diaglog pays zero regex init cost.
var (
	redactPatternsOnce sync.Once
	pemPattern         *regexp.Regexp
	bearerPattern      *regexp.Regexp
	headerPattern      *regexp.Regexp
	envPattern         *regexp.Regexp
	apiKeyPattern      *regexp.Regexp
	urlPattern         *regexp.Regexp
	emailPattern       *regexp.Regexp
)

func ensureRedactPatterns() {
	redactPatternsOnce.Do(func() {
		pemPattern = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`)
		bearerPattern = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]+`)
		headerPattern = regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|cookie|set-cookie)(\s*[:=]\s*)[^\r\n"]+`)
		envPattern = regexp.MustCompile(`\b([A-Z_][A-Z0-9_]*(?:KEY|SECRET|TOKEN|PASSWORD)[A-Z0-9_]*)=[^\s"]+`)
		apiKeyPattern = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35})`)
		urlPattern = regexp.MustCompile(`\b(https?|wss?)://([^\s/?#"'<>]+)[^\s"'<>]*`)
		emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	})
}

// Redactor removes secrets and machine-local identifiers from diagnostics text.
type Redactor struct {
	// Home, Project and Data are the user's home directory, the open project's root and the editor's data directory, replaced by <home>, <project> and <data>. The longest is replaced first, so a project inside the home directory becomes <project>, not <home>/....
	Home, Project, Data string
	// Secrets are exact values the editor holds, such as the built-in agent's API key, each replaced by <redacted>.
	Secrets []string
}

// RedactSecrets returns s with only the Redactor's exact secrets replaced by <redacted>, leaving the patterns Redact applies untouched. It backs UI paths that must keep URLs and header shapes intact, such as store uploads whose printed URLs are parsed again, while sharing the same secret list.
func (r Redactor) RedactSecrets(s string) string {
	for _, secret := range r.Secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, redactedMark)
		}
	}
	return s
}

// Redact returns s with the Redactor's paths and secrets replaced, then PEM private keys, bearer tokens, Authorization and Cookie header values, environment values whose names contain KEY, SECRET, TOKEN or PASSWORD, common API-key prefixes and email addresses masked, and every http, https, ws and wss URL reduced to its scheme and host. Redacting its own output changes nothing.
func (r Redactor) Redact(s string) string {
	for _, secret := range r.Secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "<redacted>")
		}
	}
	ensureRedactPatterns()
	s = replacePaths(s, [][2]string{{r.Project, "<project>"}, {r.Data, "<data>"}, {r.Home, "<home>"}})
	s = pemPattern.ReplaceAllString(s, "<redacted-private-key>")
	s = bearerPattern.ReplaceAllString(s, "${1}<redacted>")
	s = headerPattern.ReplaceAllString(s, "${1}${2}<redacted>")
	s = envPattern.ReplaceAllString(s, "${1}=<redacted>")
	s = apiKeyPattern.ReplaceAllString(s, "<redacted-key>")
	s = urlPattern.ReplaceAllStringFunc(s, func(v string) string {
		m := urlPattern.FindStringSubmatch(v)
		host := m[2]
		if i := strings.LastIndex(host, "@"); i >= 0 {
			host = host[i+1:]
		}
		return m[1] + "://" + host
	})
	return emailPattern.ReplaceAllString(s, "<redacted-email>")
}

// replacePaths replaces each non-empty path in paths (a path and its placeholder) in its native, slash and JSON-escaped forms, longest first; of equal lengths, the earlier path in paths wins.
func replacePaths(s string, paths [][2]string) string {
	type pair struct{ from, to string }
	var pairs []pair
	for _, path := range paths {
		p, to := strings.TrimRight(path[0], `/\`), path[1]
		if p == "" {
			continue
		}
		forms := []string{p, filepath.ToSlash(p), strings.ReplaceAll(p, `\`, `/`), strings.ReplaceAll(p, `\`, `\\`)}
		for _, f := range forms {
			pairs = append(pairs, pair{f, to})
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return len(pairs[i].from) > len(pairs[j].from) })
	for _, p := range pairs {
		s = strings.ReplaceAll(s, p.from, p.to)
	}
	return s
}

// record is one line of a stream's file.
type record struct {
	Time   string `json:"time"`
	Stream string `json:"stream"`
	Msg    string `json:"msg"`
}

// Writer writes one stream's redacted lines and rotates its files by size. It is safe for concurrent use, and each line is written whole.
type Writer struct {
	mu       sync.Mutex
	dir      string
	stream   string
	maxBytes int64
	maxFiles int
	redactor Redactor
	now      func() time.Time
	file     *os.File
	size     int64
	partial  []byte
	dropping bool
}

// NewWriter returns a Writer for stream in dir, creating dir. A maxBytes or maxFiles of 0 or less uses DefaultMaxBytes or DefaultMaxFiles. The current file is opened on the first write, appending to what an earlier run left.
func NewWriter(dir, stream string, redactor Redactor, maxBytes int64, maxFiles int) (*Writer, error) {
	if stream == "" || strings.ContainsAny(stream, `/\`) {
		return nil, fmt.Errorf("diaglog: invalid stream name %q", stream)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Writer{dir: dir, stream: stream, maxBytes: maxBytes, maxFiles: maxFiles, redactor: redactor, now: time.Now}, nil
}

// Close writes any unfinished line Write holds and closes the current file.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var err error
	if len(w.partial) > 0 {
		err = w.writeLocked(string(w.partial))
		w.partial = nil
	}
	if w.file != nil {
		err = errors.Join(err, w.file.Close())
		w.file = nil
	}
	return err
}

// WriteLine redacts line, cuts it at MaxLineBytes and writes it as one JSON record, rotating the stream's files first when the record would take the current file past its size.
func (w *Writer) WriteLine(line string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeLocked(line)
}

// Write implements io.Writer for a child process's stdout or stderr: it splits p on newlines and writes each line with WriteLine, holding an unfinished line until the next Write or Close. A line longer than MaxLineBytes is cut there and the rest of it up to the next newline is dropped.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !w.dropping {
			w.partial = append(w.partial, chunk...)
		}
		if i < 0 {
			if !w.dropping && len(w.partial) > MaxLineBytes {
				if err := w.writeLocked(string(w.partial)); err != nil {
					return n, err
				}
				w.partial = w.partial[:0]
				w.dropping = true
			}
			break
		}
		if !w.dropping {
			line := strings.TrimSuffix(string(w.partial), "\r")
			w.partial = w.partial[:0]
			if err := w.writeLocked(line); err != nil {
				return n, err
			}
		}
		w.dropping = false
		p = p[i+1:]
	}
	return n, nil
}

func (w *Writer) writeLocked(line string) error {
	line = truncate(w.redactor.Redact(line))
	data, err := json.Marshal(record{Time: w.now().UTC().Format(time.RFC3339Nano), Stream: w.stream, Msg: line})
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if w.file == nil {
		if err := w.open(); err != nil {
			return err
		}
	}
	if w.size > 0 && w.size+int64(len(data)) > w.maxBytes {
		if err := w.rotate(); err != nil {
			return err
		}
	}
	n, err := w.file.Write(data)
	w.size += int64(n)
	return err
}

// truncate cuts s at MaxLineBytes on a rune boundary and marks it.
func truncate(s string) string {
	if len(s) <= MaxLineBytes {
		return s
	}
	cut := MaxLineBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + TruncatedMark
}

func (w *Writer) base() string { return filepath.Join(w.dir, w.stream+".log") }

func (w *Writer) open() error {
	f, err := os.OpenFile(w.base(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.file, w.size = f, st.Size()
	return nil
}

// rotate closes the current file and shifts <stream>.log to .1, .1 to .2 and so on, dropping the file past maxFiles, then opens a new current file.
func (w *Writer) rotate() error {
	if err := w.file.Close(); err != nil {
		return err
	}
	w.file = nil
	base := w.base()
	name := func(i int) string {
		if i == 0 {
			return base
		}
		return base + "." + strconv.Itoa(i)
	}
	if err := os.Remove(name(w.maxFiles - 1)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i := w.maxFiles - 2; i >= 0; i-- {
		if err := os.Rename(name(i), name(i+1)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return w.open()
}

// Manifest describes a diagnostics zip; Export writes it as manifest.yaml.
type Manifest struct {
	// Version must equal ManifestVersion.
	Version int `yaml:"version"`
	// EditorVersion is the editor's module version, empty when the build has none.
	EditorVersion string `yaml:"editorVersion,omitempty"`
	// GoVersion is the Go toolchain the editor was built with.
	GoVersion string `yaml:"goVersion,omitempty"`
	// NSGoVersion is the NSGo module version the editor was built with.
	NSGoVersion string `yaml:"nsgoVersion,omitempty"`
	// OS and Arch are the editor's GOOS and GOARCH.
	OS   string `yaml:"os"`
	Arch string `yaml:"arch"`
	// ProjectVersion is the version field of the open project's game.yaml, 0 when no project is open.
	ProjectVersion int `yaml:"projectVersion,omitempty"`
	// Entries are the log files in the zip, sorted by name; Export fills them in.
	Entries []Entry `yaml:"entries"`
}

// Entry is one log file in a diagnostics zip: its name in the zip and its size in bytes after redaction.
type Entry struct {
	Name string `yaml:"name"`
	Size int64  `yaml:"size"`
}

// EncodeManifest returns m as manifest.yaml, refusing a version other than ManifestVersion.
func EncodeManifest(m Manifest) ([]byte, error) {
	if m.Version != ManifestVersion {
		return nil, fmt.Errorf("diaglog: unsupported manifest version %d (want %d)", m.Version, ManifestVersion)
	}
	if m.Entries == nil {
		m.Entries = []Entry{}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return nil, fmt.Errorf("diaglog: encode manifest: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("diaglog: encode manifest: %w", err)
	}
	return buf.Bytes(), nil
}

// ParseManifest reads a manifest.yaml, refusing unknown fields, a second document and a version other than ManifestVersion with a *loaderr.Error.
func ParseManifest(data []byte) (Manifest, error) {
	m, err := parseManifest(data)
	if err != nil {
		return Manifest{}, loaderr.Locate(err, "", data, fixManifest)
	}
	return m, nil
}

func parseManifest(data []byte) (Manifest, error) {
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return m, loaderr.Errorf("", fixManifest, "diaglog: empty manifest")
		}
		return m, fmt.Errorf("diaglog: decode manifest: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return m, loaderr.Errorf("", "keep one YAML document in manifest.yaml; remove the trailing --- document", "diaglog: unexpected trailing YAML document")
		}
		return m, fmt.Errorf("diaglog: decode manifest: %w", err)
	}
	if m.Version != ManifestVersion {
		return m, loaderr.Errorf("version", fmt.Sprintf("set version to %d", ManifestVersion), "diaglog: unsupported manifest version %d (want %d)", m.Version, ManifestVersion)
	}
	if m.Entries == nil {
		m.Entries = []Entry{}
	}
	return m, nil
}

// isLogFile reports whether name is a stream's current or rotated file, such as editor.log or editor.log.2.
func isLogFile(name string) bool {
	i := strings.LastIndex(name, ".log")
	if i <= 0 {
		return false
	}
	rest := name[i+len(".log"):]
	if rest == "" {
		return true
	}
	if rest[0] != '.' {
		return false
	}
	_, err := strconv.Atoi(rest[1:])
	return err == nil
}

// Export writes a diagnostics zip to w: manifest.yaml, with m's Entries replaced by the files it holds, then each stream file in logDir, run through redactor again. A missing logDir exports no files.
func Export(logDir string, w io.Writer, m Manifest, redactor Redactor) error {
	dirEntries, err := os.ReadDir(logDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	type file struct {
		name string
		data string
	}
	var files []file
	for _, de := range dirEntries {
		if !de.Type().IsRegular() || !isLogFile(de.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(logDir, de.Name()))
		if err != nil {
			return err
		}
		files = append(files, file{name: de.Name(), data: redactor.Redact(string(raw))})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	m.Entries = make([]Entry, 0, len(files))
	for _, f := range files {
		m.Entries = append(m.Entries, Entry{Name: f.name, Size: int64(len(f.data))})
	}
	manifest, err := EncodeManifest(m)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	entry, err := zw.Create(ManifestName)
	if err != nil {
		return err
	}
	if _, err := entry.Write(manifest); err != nil {
		return err
	}
	for _, f := range files {
		entry, err := zw.Create(f.name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(entry, f.data); err != nil {
			return err
		}
	}
	return zw.Close()
}
