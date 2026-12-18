package assets

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/resourcelib"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

type resourceSpecData struct {
	lib *resource.Library
}

type resourceEntry struct {
	res  resource.Resource
	lib  *resource.Library
	path string
}

type groupResourceState struct {
	g         *Group
	resources map[string]resourceEntry
}

func (g *Group) ensureResourceState() *groupResourceState {
	if st, ok := g.resource.(*groupResourceState); ok && st != nil {
		return st
	}
	st := &groupResourceState{g: g}
	g.resource = st
	return st
}

// AddResource registers a YAML resource file (built-in or plugin-registered via
// resource.RegisterKind) to be read and parsed off the engine goroutine as part
// of the group.
//
// When lib is non-nil, Load stores the parsed value in lib on the engine
// goroutine (or reuses the value already cached there) and retains it;
// Group.Release releases it so lib drops the path once no group retains it and
// no direct Library.Load holds it. When lib is nil, the parsed resource is kept
// on the group alone until Release.
func (g *Group) AddResource(name, path string, lib *resource.Library) *Group {
	g.ensureResourceState()
	return g.addSpec(assetSpec{
		name:         name,
		kind:         kindResource,
		uri:          path,
		resourceData: resourceSpecData{lib: lib},
	})
}

// GroupResource returns the loaded resource named name from g as T, reporting
// false when the group is nil, the asset is not loaded, or it holds another
// resource type.
func GroupResource[T resource.Resource](g *Group, name string) (T, bool) {
	var zero T
	if g == nil {
		return zero, false
	}
	st, ok := g.resource.(*groupResourceState)
	if !ok || st == nil {
		return zero, false
	}
	entry, ok := st.resources[name]
	if !ok || entry.res == nil {
		return zero, false
	}
	v, ok := entry.res.(T)
	if !ok {
		return zero, false
	}
	return v, true
}

func (s *groupResourceState) get(name string) (any, bool) {
	entry, ok := s.resources[name]
	if !ok || entry.res == nil {
		return nil, false
	}
	return entry.res, true
}

func (s *groupResourceState) loaded(name string) bool {
	entry, ok := s.resources[name]
	return ok && entry.res != nil
}

func (s *groupResourceState) resetOnLoad(retrying bool) {
	if !retrying {
		s.resources = map[string]resourceEntry{}
		return
	}
	if s.resources == nil {
		s.resources = map[string]resourceEntry{}
	}
}

func (s *groupResourceState) releaseSpec(name string) {
	if entry, ok := s.resources[name]; ok {
		if entry.lib != nil {
			entry.lib.Release(entry.path)
		}
		delete(s.resources, name)
	}
}

func (s *groupResourceState) releaseAll() {
	for _, entry := range s.resources {
		if entry.lib != nil {
			entry.lib.Release(entry.path)
		}
	}
	s.resources = nil
}

func resourceRelPath(uri string) string {
	rel := strings.TrimPrefix(uri, "asset:")
	return strings.TrimPrefix(rel, "/")
}

func (s *groupResourceState) startResource(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), spec assetSpec) {
	g := s.g
	sd, _ := spec.resourceData.(resourceSpecData)
	relPath := resourceRelPath(spec.uri)

	if sd.lib != nil && resourcelib.RetainExisting != nil {
		if existing, ok := resourcelib.RetainExisting(sd.lib, relPath); ok {
			res := existing.(resource.Resource)
			lib := sd.lib
			release := func() { lib.Release(relPath) }
			g.m.postWithCleanup(release, func() {
				if !g.isActive(gen) {
					release()
					return
				}
				s.resources[spec.name] = resourceEntry{res: res, lib: lib, path: relPath}
				g.rawBytes[spec.name] = 0
				g.completeItem(gen, spec.name)
			})
			return
		}
	}

	hasReader := g.hasGroupReader()
	go func() {
		if err := loadCtx.Err(); err != nil {
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.failLoad(gen, fmt.Errorf("assets: resource %q: %w", spec.name, err))
			})
			return
		}

		data, err := readResourceBytes(loadCtx, g, gen, readFn, hasReader, spec, sd.lib, relPath)
		if err != nil {
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.failLoad(gen, fmt.Errorf("assets: resource %q: read %q: %w", spec.name, spec.uri, err))
			})
			return
		}

		parsed, err := resource.Parse(data)
		if err != nil {
			perr := loaderr.WithFile(err, spec.uri)
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.failLoad(gen, fmt.Errorf("assets: resource %q: %w", spec.name, perr))
			})
			return
		}

		rawLen := int64(len(data))
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			res := parsed
			if sd.lib != nil {
				canonical, serr := resourcelib.StoreRetain(sd.lib, relPath, parsed, data)
				if serr != nil {
					g.failLoad(gen, fmt.Errorf("assets: resource %q: %w", spec.name, serr))
					return
				}
				res = canonical.(resource.Resource)
			}
			s.resources[spec.name] = resourceEntry{res: res, lib: sd.lib, path: relPath}
			g.rawBytes[spec.name] = rawLen
			g.m.trackResourceMemory(g, spec, rawLen)
			g.completeItem(gen, spec.name)
		})
	}()
}

func readResourceBytes(
	ctx context.Context,
	g *Group,
	gen uint64,
	readFn func(context.Context, string) ([]byte, error),
	hasReader bool,
	spec assetSpec,
	lib *resource.Library,
	relPath string,
) ([]byte, error) {
	if hasReader {
		data, err := g.readSpecBytes(ctx, gen, readFn, spec.name, spec.uri, 0)
		if err == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) && lib != nil && resourcelib.ReadFile != nil {
			if ldata, hasFS, lerr := resourcelib.ReadFile(lib, relPath); hasFS && lerr == nil {
				return ldata, nil
			}
		}
		return nil, err
	}
	if lib != nil && resourcelib.ReadFile != nil {
		data, hasFS, err := resourcelib.ReadFile(lib, relPath)
		if hasFS {
			if err == nil {
				return data, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, fs.ErrNotExist) {
				if gdata, gerr := g.readSpecBytes(ctx, gen, readFn, spec.name, spec.uri, 0); gerr == nil {
					return gdata, nil
				}
			}
			return nil, err
		}
	}
	return g.readSpecBytes(ctx, gen, readFn, spec.name, spec.uri, 0)
}
