package migrate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Format is one text format the registry upgrades: which files hold it, its current version, the steps that lead there from older versions, and how to write a document in canonical form.
type Format struct {
	// Name identifies the format in output and in Registry.Plan's targets, such as "scene". Names are unique within a registry.
	Name string
	// Match reports whether the file at name, a slash-separated path relative to the walked directory such as "scenes/level_01.scene.yaml", holds this format.
	Match func(name string) bool
	// VersionKey names the top-level YAML key holding the schema version. When empty, it defaults to "version".
	VersionKey string
	// Current is the version the format's package writes today, and the default target of a migration.
	Current int
	// MinReadable is the oldest version Canonical accepts directly. When 0, it defaults to MinVersion. Set it to the oldest version the package still reads when an older version was dropped (such as replay version 1), so a file pinned at that version with -to is still validated by dry-running its upgrade steps in memory.
	MinReadable int
	// Steps upgrade a document one version at a time. Sorted by From, each starts where the previous one ends and the last ends at Current, so every version from the first step's From to Current can be upgraded. A format with no steps reads only Current.
	Steps []Step
	// Unpack, when non-nil, converts raw file bytes into YAML text before the registry reads its version and runs Steps, such as decompressing a retired gzip-compressed version 1 replay.
	Unpack func(name string, data []byte) ([]byte, error)
	// TargetName, when non-nil, returns the slash-separated destination path when migrating name from version from to version to renames the file, such as foo.replay.json to foo.replay.yaml. Returning "" keeps name.
	TargetName func(name string, from, to int) string
	// Canonical parses a document with the format's own parser, which validates it, and encodes it again in canonical form. It receives the upgraded document, whose version field is already the target's.
	Canonical func(data []byte) ([]byte, error)
}

// Step upgrades a document of a format from version From to version To.
type Step struct {
	// From is the version the step reads.
	From int
	// To is the version the step writes; the registry sets the document's version field to To after Apply returns.
	To int
	// Apply changes the decoded document in place: renames and moves fields, fills new required ones and drops removed ones. A nil Apply changes nothing but the version, for a version that only added optional fields.
	Apply func(f *File) error
}

// File is the document a Step upgrades.
type File struct {
	// Name is the file's name as passed to Registry.Migrate, such as "game.yaml" or "scenes/level_01.scene.yaml".
	Name string
	// Root is the document's top-level mapping node.
	Root *yaml.Node
}

// Get returns the value node of key in the root mapping, or nil when it is absent.
func (f *File) Get(key string) *yaml.Node {
	if i := f.index(key); i >= 0 {
		return f.Root.Content[i+1]
	}
	return nil
}

// Delete removes key and its value from the root mapping, if present.
func (f *File) Delete(key string) {
	if i := f.index(key); i >= 0 {
		f.Root.Content = slices.Delete(f.Root.Content, i, i+2)
	}
}

// Set replaces the value of key in the root mapping, or appends key with value at the end when it is absent.
func (f *File) Set(key string, value *yaml.Node) {
	if i := f.index(key); i >= 0 {
		f.Root.Content[i+1] = value
		return
	}
	f.Root.Content = append(f.Root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

func (f *File) index(key string) int {
	for i := 0; i+1 < len(f.Root.Content); i += 2 {
		if f.Root.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// MinVersion returns the oldest version f can be upgraded from: the first step's From, or Current when f has no steps.
func (f Format) MinVersion() int {
	if len(f.Steps) == 0 {
		return f.Current
	}
	return f.Steps[0].From
}

func (f Format) versionKey() string {
	if f.VersionKey == "" {
		return "version"
	}
	return f.VersionKey
}

func (f Format) minReadable() int {
	if f.MinReadable == 0 {
		return f.MinVersion()
	}
	return f.MinReadable
}

// Registry is a validated set of formats, in the order they were registered.
type Registry struct {
	formats []Format
}

// NewRegistry returns a registry holding formats, refusing any that Register refuses.
func NewRegistry(formats ...Format) (*Registry, error) {
	r := &Registry{}
	for _, f := range formats {
		if err := r.Register(f); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Register adds f. It refuses an empty or duplicate name, a missing Match or Canonical, a Current below 1, a MinReadable outside [MinVersion, Current], and steps that do not form one chain of increasing versions ending at Current.
func (r *Registry) Register(f Format) error {
	if f.Name == "" {
		return errors.New("migrate: format has no name")
	}
	if r.index(f.Name) >= 0 {
		return fmt.Errorf("migrate: format %q is registered twice", f.Name)
	}
	if f.Match == nil || f.Canonical == nil {
		return fmt.Errorf("migrate: format %q needs Match and Canonical", f.Name)
	}
	if f.Current < 1 {
		return fmt.Errorf("migrate: format %q has current version %d, want 1 or more", f.Name, f.Current)
	}
	steps := slices.Clone(f.Steps)
	slices.SortFunc(steps, func(a, b Step) int { return a.From - b.From })
	for i, s := range steps {
		if s.From < 1 || s.To <= s.From {
			return fmt.Errorf("migrate: format %q has a step from version %d to %d, want 1 <= from < to", f.Name, s.From, s.To)
		}
		if i > 0 && steps[i-1].To != s.From {
			return fmt.Errorf("migrate: format %q has no single step chain: the step to version %d is followed by one from version %d", f.Name, steps[i-1].To, s.From)
		}
	}
	if n := len(steps); n > 0 && steps[n-1].To != f.Current {
		return fmt.Errorf("migrate: format %q steps end at version %d, not at its current version %d", f.Name, steps[n-1].To, f.Current)
	}
	f.Steps = steps
	if f.MinReadable != 0 && (f.MinReadable < f.MinVersion() || f.MinReadable > f.Current) {
		return fmt.Errorf("migrate: format %q has MinReadable %d outside [%d, %d]", f.Name, f.MinReadable, f.MinVersion(), f.Current)
	}
	r.formats = append(r.formats, f)
	return nil
}

// Formats returns the registered formats in registration order.
func (r *Registry) Formats() []Format { return slices.Clone(r.formats) }

// Lookup returns the format registered as name.
func (r *Registry) Lookup(name string) (Format, bool) {
	if i := r.index(name); i >= 0 {
		return r.formats[i], true
	}
	return Format{}, false
}

// Match returns the first registered format whose Match accepts name, a slash-separated path.
func (r *Registry) Match(name string) (Format, bool) {
	for _, f := range r.formats {
		if f.Match(name) {
			return f, true
		}
	}
	return Format{}, false
}

func (r *Registry) index(name string) int {
	return slices.IndexFunc(r.formats, func(f Format) bool { return f.Name == name })
}

// CheckTargets refuses targets, a map from format name to the version to upgrade to, that name a format the registry does not hold or a version that is not the format's MinVersion, Current or the end of one of its steps.
func (r *Registry) CheckTargets(targets map[string]int) error {
	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		f, ok := r.Lookup(name)
		if !ok {
			return fmt.Errorf("migrate: unknown format %q (known: %s)", name, strings.Join(r.names(), ", "))
		}
		if to := targets[name]; !f.reaches(to) {
			return fmt.Errorf("migrate: format %q cannot be upgraded to version %d (versions %d to %d)", name, to, f.MinVersion(), f.Current)
		}
	}
	return nil
}

func (r *Registry) names() []string {
	out := make([]string, len(r.formats))
	for i, f := range r.formats {
		out[i] = f.Name
	}
	return out
}

func (f Format) reaches(v int) bool {
	if v == f.MinVersion() {
		return true
	}
	return slices.ContainsFunc(f.Steps, func(s Step) bool { return s.To == v })
}

// Result is what migrating one file did, or would do.
type Result struct {
	// Name is the file's name, as passed to Migrate or relative to the directory Plan walked.
	Name string
	// TargetName is the slash-separated path the migrated file should be written to; it equals Name unless the format renames the file on upgrade (such as foo.replay.json to foo.replay.yaml).
	TargetName string
	// Format is the name of the file's format.
	Format string
	// From is the version the file was at.
	From int
	// To is the version the file is at after migrating; it equals From when Changed is false.
	To int
	// Changed reports whether the file was behind its target and Data differs from what was read.
	Changed bool
	// Data is the migrated file, or the file as read when Changed is false.
	Data []byte
}

// Migrate upgrades data, the file at name, to its format's target version: targets[format name] when set, Current otherwise. A file at or above its target is returned unchanged once Canonical accepts it; one newer than Current, older than the format's MinVersion, or that Canonical refuses before or after upgrading, is an error. targets must pass CheckTargets.
func (r *Registry) Migrate(name string, data []byte, targets map[string]int) (Result, error) {
	f, ok := r.Match(name)
	if !ok {
		return Result{}, fmt.Errorf("%s: no registered format matches this file", name)
	}
	if err := r.CheckTargets(targets); err != nil {
		return Result{}, err
	}
	to, ok := targets[f.Name]
	if !ok {
		to = f.Current
	}
	res, err := f.migrate(name, data, to)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", name, err)
	}
	return res, nil
}

func (f Format) migrate(name string, data []byte, to int) (Result, error) {
	raw := data
	if f.Unpack != nil {
		var err error
		raw, err = f.Unpack(name, data)
		if err != nil {
			return Result{}, err
		}
	}
	doc, err := decodeOne(raw)
	if err != nil {
		return Result{}, err
	}
	vkey := f.versionKey()
	root := doc.Content[0]
	file := &File{Name: name, Root: root}
	vnode := file.Get(vkey)
	if vnode == nil {
		return Result{}, fmt.Errorf("%s file has no %s field", f.Name, vkey)
	}
	from, err := intValue(vnode)
	if err != nil {
		return Result{}, fmt.Errorf("%s %s: %w", f.Name, vkey, err)
	}
	res := Result{Name: name, TargetName: name, Format: f.Name, From: from, To: from, Data: data}
	switch {
	case from > f.Current:
		return Result{}, fmt.Errorf("%s version %d is newer than this engine's version %d; upgrade the engine", f.Name, from, f.Current)
	case from < f.MinVersion():
		return Result{}, fmt.Errorf("%s version %d can no longer be upgraded; the oldest version with an upgrade step is %d", f.Name, from, f.MinVersion())
	case from >= to:
		// The file is not rewritten, but it is still checked by the format's parser, so -check and a real run fail on a file that would not load.
		if from >= f.minReadable() {
			if _, err := f.Canonical(data); err != nil {
				return Result{}, fmt.Errorf("%s version %d: %w", f.Name, from, err)
			}
		} else {
			// A dropped version pinned with -to cannot be parsed by Canonical directly; dry-run its steps to Current to validate it without modifying the file.
			if _, err := f.applySteps(doc, file, from, f.Current); err != nil {
				return Result{}, fmt.Errorf("%s version %d: %w", f.Name, from, err)
			}
		}
		return res, nil
	}
	out, err := f.applySteps(doc, file, from, to)
	if err != nil {
		return Result{}, err
	}
	res.To, res.Changed, res.Data = to, true, out
	if f.TargetName != nil {
		if dest := f.TargetName(name, from, to); dest != "" {
			if !fs.ValidPath(dest) {
				return Result{}, fmt.Errorf("%s target path %q is not a valid relative path", f.Name, dest)
			}
			res.TargetName = dest
		}
	}
	return res, nil
}

func (f Format) applySteps(doc *yaml.Node, file *File, from, to int) ([]byte, error) {
	vkey := f.versionKey()
	for _, s := range f.Steps {
		if s.From < from || s.To > to {
			continue
		}
		if s.Apply != nil {
			if err := s.Apply(file); err != nil {
				return nil, fmt.Errorf("%s version %d to %d: %w", f.Name, s.From, s.To, err)
			}
		}
		if file.Root == nil || file.Root.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s version %d to %d left the document without a top-level mapping", f.Name, s.From, s.To)
		}
		file.Set(vkey, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(s.To)})
	}
	doc.Content[0] = file.Root
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode %s: %w", f.Name, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encode %s: %w", f.Name, err)
	}
	out, err := f.Canonical(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("%s version %d after upgrading from version %d: %w", f.Name, to, from, err)
	}
	return out, nil
}

// decodeOne decodes data as exactly one YAML document whose top level is a mapping.
func decodeOne(data []byte) (*yaml.Node, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("empty file")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("more than one YAML document")
		}
		return nil, fmt.Errorf("decode: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the top level is not a YAML mapping")
	}
	return &doc, nil
}

func intValue(n *yaml.Node) (int, error) {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" {
		return 0, fmt.Errorf("%q is not an integer", n.Value)
	}
	v, err := strconv.Atoi(n.Value)
	if err != nil {
		return 0, fmt.Errorf("%q is not a decimal integer", n.Value)
	}
	return v, nil
}

// Plan migrates every file under fsys that a registered format matches, as Migrate does, and returns the results in path order. It skips directories whose names start with "." or "_" and testdata directories, as `game index` does. A file that fails does not stop the walk: Plan returns the results of the others with an error joining every failure, so a caller can report them all and write nothing.
func (r *Registry) Plan(fsys fs.FS, targets map[string]int) ([]Result, error) {
	if err := r.CheckTargets(targets); err != nil {
		return nil, err
	}
	var results []Result
	var errs []error
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && skipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if _, ok := r.Match(name); !ok {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		res, err := r.Migrate(name, data, targets)
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		results = append(results, res)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Refuse renames whose destination already exists in fsys or collides with another migrated file.
	claimed := make(map[string]string)
	for _, res := range results {
		if !res.Changed || res.TargetName == res.Name {
			continue
		}
		if prev, dup := claimed[res.TargetName]; dup {
			errs = append(errs, fmt.Errorf("%s: cannot rename to %s: %s also migrates to %s", res.Name, res.TargetName, prev, res.TargetName))
			continue
		}
		claimed[res.TargetName] = res.Name
		if _, statErr := fs.Stat(fsys, res.TargetName); statErr == nil {
			errs = append(errs, fmt.Errorf("%s: cannot rename to %s: destination already exists", res.Name, res.TargetName))
		}
	}
	return results, errors.Join(errs...)
}

// skipDir matches the directories `game index` skips (pkg/tooling/refs).
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata"
}
