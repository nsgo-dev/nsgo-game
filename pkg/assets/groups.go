package assets

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// GroupsVersion is the current asset groups manifest version.
const GroupsVersion = 1

// GroupsSchemaURL is where the JSON Schema of version 1 asset groups manifests is published.
const GroupsSchemaURL = "https://nsgo.games/schemas/assets-groups.v1.json"

// GroupsFileName is the name of the asset groups manifest at the root of a project's assets folder.
const GroupsFileName = "groups.yaml"

// GroupsSchemaComment is the first line EncodeGroups writes, which points YAML editors at GroupsSchemaURL.
const GroupsSchemaComment = "# yaml-language-server: $schema=" + GroupsSchemaURL

// GroupsFile is the versioned manifest of asset groups and their labels, as a project's assets/groups.yaml holds it.
type GroupsFile struct {
	// Version is the format version and must be GroupsVersion.
	Version int `yaml:"version" schema:"required,const=1"`
	// Groups lists at least one group, each with a unique name.
	Groups []AssetGroupSpec `yaml:"groups" schema:"required,minItems=1"`
}

// AssetGroupSpec names one group and its relative include and exclude globs.
type AssetGroupSpec struct {
	// Name is the group's non-empty name without surrounding spaces, unique within the manifest.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Include lists at least one clean, relative slash-separated glob of the assets the group holds.
	Include []string `yaml:"include,omitempty,flow" schema:"required,minItems=1"`
	// Exclude lists clean, relative slash-separated globs of assets left out of what Include selects.
	Exclude []string `yaml:"exclude,omitempty,flow"`
	// Labels lists the logical sets the group belongs to, each non-empty, without surrounding spaces and listed once.
	Labels []string `yaml:"labels,omitempty,flow"`
}

// ParseGroups decodes and validates a version 1 asset groups manifest.
func ParseGroups(data []byte) (*GroupsFile, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", "write version: 1 and at least one group", "assets: empty groups manifest")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f GroupsFile
	if err := dec.Decode(&f); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("assets: decode groups: %w", err), "", data, "write a version 1 asset groups manifest")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the groups manifest", "assets: unexpected trailing YAML document")
		}
		return nil, loaderr.Locate(fmt.Errorf("assets: decode groups: %w", err), "", data, "keep one YAML document in the groups manifest")
	}
	if err := validateGroups(&f); err != nil {
		return nil, loaderr.Locate(err, "", data, "write a valid asset groups manifest")
	}
	return &f, nil
}

// EncodeGroups validates f and writes deterministic two-space YAML after GroupsSchemaComment.
func EncodeGroups(f *GroupsFile) ([]byte, error) {
	if err := validateGroups(f); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(GroupsSchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("assets: encode groups: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("assets: encode groups: %w", err)
	}
	return buf.Bytes(), nil
}

// Expand returns, for each group of f in manifest order, the sorted paths out of paths that the group holds: those at least one of its include globs matches and none of its exclude globs matches. paths are clean, relative, slash-separated paths inside the assets folder, such as ui/button.png; a path listed twice counts once. A glob matches path elements with path.Match, and a ** element matches any number of folders, so ui/**/*.png selects every PNG under ui.
//
// Expand fails, naming the group, when an include or exclude glob matches none of paths, which usually means an asset was renamed or removed, or when a group's exclude globs leave out everything its include globs select.
func (f *GroupsFile) Expand(paths []string) ([][]string, error) {
	if err := validateGroups(f); err != nil {
		return nil, err
	}
	for _, p := range paths {
		if !fs.ValidPath(p) || p == "." {
			return nil, fmt.Errorf("assets: asset path %q is not a clean relative slash-separated path", p)
		}
	}
	paths = slices.Compact(slices.Sorted(slices.Values(paths)))
	out := make([][]string, len(f.Groups))
	for i := range f.Groups {
		g := &f.Groups[i]
		base := loaderr.Path("groups", i)
		includeHit := make([]bool, len(g.Include))
		excludeHit := make([]bool, len(g.Exclude))
		for _, p := range paths {
			included := false
			for j, pattern := range g.Include {
				if matchGlob(pattern, p) {
					includeHit[j] = true
					included = true
				}
			}
			excluded := false
			for j, pattern := range g.Exclude {
				if matchGlob(pattern, p) {
					excludeHit[j] = true
					excluded = true
				}
			}
			if included && !excluded {
				out[i] = append(out[i], p)
			}
		}
		for _, field := range []struct {
			name     string
			patterns []string
			hit      []bool
		}{{"include", g.Include, includeHit}, {"exclude", g.Exclude, excludeHit}} {
			for j, hit := range field.hit {
				if !hit {
					return nil, loaderr.Errorf(loaderr.Join(loaderr.Join(base, field.name), j), "fix the glob to match a built asset, or remove it", "assets: group %q %s glob %q matches no built asset", g.Name, field.name, field.patterns[j])
				}
			}
		}
		if len(out[i]) == 0 {
			return nil, loaderr.Errorf(loaderr.Join(base, "exclude"), "narrow the exclude globs so the group keeps at least one asset", "assets: group %q holds no asset: its exclude globs leave out everything its include globs select", g.Name)
		}
	}
	return out, nil
}

// matchGlob reports whether the slash-separated pattern matches name element by element: each element matches with path.Match, and a ** element matches zero or more elements.
func matchGlob(pattern, name string) bool {
	segs := strings.Split(name, "/")
	// matched[j] reports whether the pattern elements seen so far match segs[:j].
	matched := make([]bool, len(segs)+1)
	next := make([]bool, len(segs)+1)
	matched[0] = true
	for elem := range strings.SplitSeq(pattern, "/") {
		clear(next)
		for j := range next {
			if elem == "**" {
				next[j] = matched[j] || j > 0 && next[j-1]
				continue
			}
			if j > 0 && matched[j-1] {
				ok, _ := path.Match(elem, segs[j-1])
				next[j] = ok
			}
		}
		matched, next = next, matched
	}
	return matched[len(segs)]
}

func validateGroups(f *GroupsFile) error {
	if f == nil {
		return loaderr.Errorf("", "write a groups manifest", "assets: nil groups manifest")
	}
	if f.Version != GroupsVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", GroupsVersion), "assets: unsupported groups version %d", f.Version)
	}
	if len(f.Groups) == 0 {
		return loaderr.Errorf("groups", "add at least one group", "assets: groups manifest has no groups")
	}
	seen := make(map[string]bool, len(f.Groups))
	for i := range f.Groups {
		g := &f.Groups[i]
		base := loaderr.Path("groups", i)
		if !trimmedName(g.Name) {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give the group a non-empty name without surrounding spaces", "assets: group name %q is empty or has surrounding spaces", g.Name)
		}
		if seen[g.Name] {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give each group a unique name", "assets: duplicate group %q", g.Name)
		}
		seen[g.Name] = true
		if len(g.Include) == 0 {
			return loaderr.Errorf(loaderr.Join(base, "include"), "add at least one include glob", "assets: group %q has no include globs", g.Name)
		}
		for _, field := range []struct {
			name string
			list []string
		}{{"include", g.Include}, {"exclude", g.Exclude}} {
			for j, pattern := range field.list {
				p := loaderr.Join(loaderr.Join(base, field.name), j)
				if !relativeGlob(pattern) {
					return loaderr.Errorf(p, "write a clean relative slash-separated glob inside the assets folder, such as ui/*.png", "assets: group %q has invalid %s glob %q", g.Name, field.name, pattern)
				}
				if _, err := path.Match(pattern, "asset"); err != nil {
					return loaderr.Errorf(p, "write a valid path glob", "assets: group %q has malformed glob %q: %v", g.Name, pattern, err)
				}
			}
		}
		labels := make(map[string]bool, len(g.Labels))
		for j, label := range g.Labels {
			p := loaderr.Join(loaderr.Join(base, "labels"), j)
			if !trimmedName(label) {
				return loaderr.Errorf(p, "write a non-empty label without surrounding spaces", "assets: group %q has label %q, which is empty or has surrounding spaces", g.Name, label)
			}
			if labels[label] {
				return loaderr.Errorf(p, "list each label once", "assets: group %q repeats label %q", g.Name, label)
			}
			labels[label] = true
		}
	}
	return nil
}

// trimmedName reports whether s is non-empty and has no surrounding spaces, so a name or label matches what a game asks for byte for byte.
func trimmedName(s string) bool { return s != "" && strings.TrimSpace(s) == s }

// relativeGlob reports whether pattern is a clean slash-separated glob that stays inside the assets folder: not absolute, not on a Windows volume, without . or .. elements, repeated or trailing slashes, which a clean asset path never has to match.
func relativeGlob(pattern string) bool {
	if pattern == "" || pattern == "." || path.IsAbs(pattern) || path.Clean(pattern) != pattern {
		return false
	}
	if pattern == ".." || strings.HasPrefix(pattern, "../") || strings.HasPrefix(pattern, `\\`) {
		return false
	}
	// A UNC prefix, refused above, or a drive letter such as C: makes the glob absolute on Windows.
	return len(pattern) < 2 || pattern[1] != ':'
}
