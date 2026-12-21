package assets

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
)

// LoadGroupsFile registers one Group per group of f, under the group's name, holding every asset of fsys the group's globs select (see GroupsFile.Expand). It does not load them: Group.Load, Manager.LoadGroup and Manager.LoadLabel do.
//
// fsys is the built assets folder the Manager reads "asset:" URIs from, such as os.DirFS of resources/ or the FS given to WithFS. LoadGroupsFile only lists it, skipping what a generated asset package leaves out (dot-prefixed entries, Go files, import settings and asset source sidecars, and the root groups.yaml); the assets load through the Manager's reader. On a target that cannot list its assets, such as the web, use LoadGroupsFileURIs with the All list of the generated asset package.
//
// Each asset is its raw bytes, named by its address "asset:<path>", which Group.Bytes, Group.Get, GroupSet.Bytes and Manager.Bytes look up. An asset that several groups hold is read once and shared, and stays loaded until the last group holding it is released.
//
// LoadGroupsFile registers nothing and returns an error when f is invalid, a glob matches no asset of fsys, a group would hold no asset, or the Manager already has a group of the same name. It returns ErrManagerDisposed once the Manager's scope is disposed.
func (m *Manager) LoadGroupsFile(f *GroupsFile, fsys fs.FS) error {
	if m.isDisposed() {
		return ErrManagerDisposed
	}
	if fsys == nil {
		return fmt.Errorf("assets: LoadGroupsFile needs the file system of the built assets")
	}
	var paths []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || p == GroupsFileName || strings.EqualFold(path.Ext(name), ".go") || importsettings.IsSidecar(name) || importsettings.IsAssetSource(name) {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		return fmt.Errorf("assets: list built assets: %w", err)
	}
	return m.registerGroups(f, paths)
}

// LoadGroupsFileURIs is LoadGroupsFile for a target that cannot list its assets folder: uris lists the built assets as "asset:" URIs, as the All list of a generated asset package does.
func (m *Manager) LoadGroupsFileURIs(f *GroupsFile, uris []string) error {
	if m.isDisposed() {
		return ErrManagerDisposed
	}
	paths := make([]string, len(uris))
	for i, uri := range uris {
		p, ok := strings.CutPrefix(uri, "asset:")
		if !ok {
			return fmt.Errorf("assets: built asset %q is not an asset: URI", uri)
		}
		paths[i] = p
	}
	return m.registerGroups(f, paths)
}

func (m *Manager) registerGroups(f *GroupsFile, paths []string) error {
	expanded, err := f.Expand(paths)
	if err != nil {
		return err
	}
	for _, g := range f.Groups {
		if _, ok := m.groups[g.Name]; ok {
			return fmt.Errorf("assets: group %q of the groups manifest is already registered", g.Name)
		}
	}
	for i, spec := range f.Groups {
		g := m.Group(spec.Name)
		for _, p := range expanded[i] {
			g.addSharedBytes("asset:" + p)
		}
		for _, label := range spec.Labels {
			if m.labels == nil {
				m.labels = map[string][]*Group{}
			}
			m.labels[label] = append(m.labels[label], g)
		}
	}
	return nil
}

// GroupsByLabel returns the groups LoadGroupsFile registered with label, in manifest order, or nil when none has it.
func (m *Manager) GroupsByLabel(label string) []*Group {
	return slices.Clone(m.labels[label])
}

// GroupSet is the groups one label names, loaded and released together. A group that several sets hold, such as a shared group labelled with two levels, loads once and is released only when the last set holding it is released; an asset that several of the groups hold is read once (see LoadGroupsFile).
//
// Its status methods read the groups' signals, so reading them in a reactive computation subscribes to updates. GroupSet methods run on the engine goroutine, as Manager's do.
type GroupSet struct {
	m        *Manager
	label    string
	groups   []*Group
	err      error
	released bool
}

// LoadLabel loads every group LoadGroupsFile registered with label and returns them as a GroupSet holding each of them until GroupSet.Release. onDone, when non-nil, runs on the engine goroutine once every group finished loading, with the first error any of them reported; it runs at once with an error when no group has label.
func (m *Manager) LoadLabel(label string, onDone func(error)) *GroupSet {
	s := &GroupSet{m: m, label: label}
	switch {
	case m.isDisposed():
		s.err = ErrManagerDisposed
	case len(m.labels[label]) == 0:
		s.err = fmt.Errorf("assets: no group has label %q", label)
	default:
		s.groups = slices.Clone(m.labels[label])
		for _, g := range s.groups {
			g.setRefs++
		}
	}
	s.Load(onDone)
	return s
}

// Label returns the label the set was loaded for.
func (s *GroupSet) Label() string { return s.label }

// Groups returns the set's groups in manifest order, or nil once the set is released.
func (s *GroupSet) Groups() []*Group {
	if s.released {
		return nil
	}
	return slices.Clone(s.groups)
}

// Load loads every group of the set that is not loaded yet, such as one whose earlier load failed, and calls onDone, when non-nil, as LoadLabel does. It does nothing once the set is released.
func (s *GroupSet) Load(onDone func(error)) {
	if s.released {
		return
	}
	if s.err != nil {
		if onDone != nil {
			onDone(s.err)
		}
		return
	}
	pending := len(s.groups)
	var first error
	for _, g := range s.groups {
		g.Load(func(err error) {
			if err != nil && first == nil {
				first = err
			}
			pending--
			if pending == 0 && onDone != nil && !s.released {
				onDone(first)
			}
		})
	}
}

// Progress returns the set's loading progress in [0, 1]: its groups' progress weighted by how many assets each holds. Read in a reactive computation, it subscribes to updates.
func (s *GroupSet) Progress() float64 {
	if s.released || len(s.groups) == 0 {
		return 0
	}
	var sum, weight float64
	for _, g := range s.groups {
		w := float64(max(g.Total(), 1))
		sum += g.Progress() * w
		weight += w
	}
	return min(sum/weight, 1)
}

// Loaded returns how many assets of the set's groups finished loading, counting an asset once per group holding it. Read in a reactive computation, it subscribes to updates.
func (s *GroupSet) Loaded() int {
	n := 0
	if !s.released {
		for _, g := range s.groups {
			n += g.Loaded()
		}
	}
	return n
}

// Total returns how many assets the set's groups hold, counting an asset once per group holding it. Read in a reactive computation, it subscribes to updates.
func (s *GroupSet) Total() int {
	n := 0
	if !s.released {
		for _, g := range s.groups {
			n += g.Total()
		}
	}
	return n
}

// Done reports whether every group of the set finished loading without error and the set is not released. Read in a reactive computation, it subscribes to updates.
func (s *GroupSet) Done() bool {
	if s.released || s.err != nil {
		return false
	}
	done := true
	for _, g := range s.groups {
		// Read every group so a reactive computation subscribes to all of them.
		if !g.Done() {
			done = false
		}
	}
	return done
}

// Loading reports whether any group of the set is loading. Read in a reactive computation, it subscribes to updates.
func (s *GroupSet) Loading() bool {
	loading := false
	if !s.released {
		for _, g := range s.groups {
			if g.Loading() {
				loading = true
			}
		}
	}
	return loading
}

// Err returns ErrManagerDisposed or the unknown-label error LoadLabel met, or else the first error in manifest order that stopped a group's last load, or nil. Read in a reactive computation, it subscribes to updates.
func (s *GroupSet) Err() error {
	if s.released {
		return nil
	}
	if s.err != nil {
		return s.err
	}
	var first error
	for _, g := range s.groups {
		if err := g.Err(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Bytes returns the loaded bytes of the asset at address, such as "asset:ui/button.png", from the first group of the set holding it. Every holder shares the slice, which must not be modified.
func (s *GroupSet) Bytes(address string) ([]byte, bool) {
	if s.released {
		return nil, false
	}
	for _, g := range s.groups {
		if b, ok := g.Bytes(address); ok {
			return b, true
		}
	}
	return nil, false
}

// Release drops the set's hold on its groups and releases each group no other set holds, which drops its references to shared assets. Releasing twice is a no-op.
func (s *GroupSet) Release() {
	if s.released {
		return
	}
	s.released = true
	for _, g := range s.groups {
		if g.setRefs > 0 {
			g.setRefs--
		}
		if g.setRefs == 0 {
			g.Release()
		}
	}
}
