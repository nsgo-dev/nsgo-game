package resource

import (
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/resourcelib"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func init() {
	resourcelib.ReadFile = func(lib any, path string) ([]byte, bool, error) {
		l, ok := lib.(*Library)
		if !ok || l == nil {
			return nil, false, nil
		}
		return l.readFile(path)
	}
	resourcelib.RetainExisting = func(lib any, path string) (any, bool) {
		l, ok := lib.(*Library)
		if !ok || l == nil {
			return nil, false
		}
		return l.retainExisting(path)
	}
	resourcelib.StoreRetain = func(lib any, path string, r any, data []byte) (any, error) {
		l, ok := lib.(*Library)
		if !ok || l == nil {
			return nil, fmt.Errorf("resource: nil library")
		}
		res, ok := r.(Resource)
		if !ok || res == nil {
			return nil, fmt.Errorf("resource: nil resource")
		}
		return l.storeRetain(path, res, data)
	}
}

type libraryEntry struct {
	res    Resource
	refs   int
	direct bool
}

type inflightLoad struct {
	done chan struct{}
	res  Resource
	err  error
}

// Library loads resource files from a file system and shares them: every Load of one path returns the same pointer, so the scenes and code that use a resource all see one value, and Reload changes that value in place.
//
// Paths are slash-separated and relative to the file system's root, as fs.ValidPath requires, such as "materials/stone.material.yaml".
//
// Values loaded directly with Load stay cached until Release is called for their path. Asset groups (assets.Group.AddResource) retain each resource they load and release it when the group is released; a path is dropped from the cache once no group retains it and no direct Load holds it.
//
// Load, Retain, Release and Reload are safe to call from any goroutine, but Reload writes the shared value that readers hold, so call it on the goroutine that reads resources, usually the engine's; hotreload.Watcher.WatchResources does.
type Library struct {
	fsys fs.FS

	mu       sync.Mutex
	items    map[string]*libraryEntry
	inflight map[string]*inflightLoad
	raw      map[string][]byte
	revision uint64
}

// NewLibrary returns a Library that reads files from fsys, such as os.DirFS(projectRoot) or an embed.FS.
func NewLibrary(fsys fs.FS) *Library {
	return &Library{
		fsys:     fsys,
		items:    make(map[string]*libraryEntry),
		inflight: make(map[string]*inflightLoad),
		raw:      make(map[string][]byte),
	}
}

// Load returns the resource at path, parsing it on first use and returning the shared value after that.
// Reading and parsing run outside the library lock so concurrent loads of different paths proceed in parallel, while concurrent loads of the same path parse once and share the resulting pointer.
func (l *Library) Load(path string) (Resource, error) {
	if l == nil {
		return nil, fmt.Errorf("resource: nil library")
	}
	if !fs.ValidPath(path) || path == "." {
		return nil, fmt.Errorf("resource: %q is not a slash-separated path relative to the library root", path)
	}
	l.mu.Lock()
	if entry, ok := l.items[path]; ok {
		res := entry.res
		l.mu.Unlock()
		return res, nil
	}
	if call, ok := l.inflight[path]; ok {
		l.mu.Unlock()
		<-call.done
		return call.res, call.err
	}
	fsys := l.fsys
	if fsys == nil {
		l.mu.Unlock()
		return nil, fmt.Errorf("resource: library has no file system to load %q from", path)
	}
	call := &inflightLoad{done: make(chan struct{})}
	if l.inflight == nil {
		l.inflight = make(map[string]*inflightLoad)
	}
	l.inflight[path] = call
	l.mu.Unlock()

	finished := false
	defer func() {
		if finished {
			return
		}
		l.mu.Lock()
		delete(l.inflight, path)
		call.err = fmt.Errorf("resource: load %s: loader panicked", path)
		close(call.done)
		l.mu.Unlock()
	}()

	var (
		r   Resource
		err error
	)
	data, readErr := fs.ReadFile(fsys, path)
	if readErr != nil {
		err = loaderr.Locate(fmt.Errorf("resource: load %s: %w", path, readErr), path, nil, "check that the resource file exists and is readable")
	} else {
		r, err = Parse(data)
		if err != nil {
			err = loaderr.WithFile(err, path)
		} else {
			err = loadDependencies(fsys, r, path, data)
		}
	}

	l.mu.Lock()
	delete(l.inflight, path)
	if err == nil {
		if l.items == nil {
			l.items = make(map[string]*libraryEntry)
		}
		if entry, ok := l.items[path]; ok {
			// Another loader (such as assets.Group.AddResource) stored path while we were parsing; keep the canonical shared pointer and record the direct load hold.
			entry.direct = true
			r = entry.res
			if _, ok := l.raw[path]; !ok {
				l.setRaw(path, data)
			}
		} else {
			l.items[path] = &libraryEntry{res: r, direct: true}
			l.setRaw(path, data)
		}
		call.res = r
	} else {
		call.err = err
	}
	close(call.done)
	finished = true
	l.mu.Unlock()

	return call.res, call.err
}

// Retain increments the reference count for path when it is loaded in l.
// Asset groups use Retain and Release to keep shared resources cached while any group references them. Calling Retain on an unloaded path or nil Library is a no-op.
func (l *Library) Retain(path string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry, ok := l.items[path]; ok {
		entry.refs++
	}
}

// Release drops one reference to path and evicts its cached value once no Retain calls remain and no direct Load holds it.
// It reports whether the cached value was evicted; the next Load of an evicted path reads and parses the file again.
// Calling Release on a path loaded directly with Load (with no outstanding Retain calls) evicts it immediately and returns true.
func (l *Library) Release(path string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.items[path]
	if !ok {
		return false
	}
	if entry.refs > 0 {
		entry.refs--
		if entry.refs > 0 || entry.direct {
			return false
		}
	}
	delete(l.items, path)
	delete(l.raw, path)
	return true
}

func (l *Library) setRaw(path string, data []byte) {
	if l.raw == nil {
		l.raw = make(map[string][]byte)
	}
	l.raw[path] = slices.Clone(data)
}

func (l *Library) readFile(path string) ([]byte, bool, error) {
	if l == nil {
		return nil, false, nil
	}
	if !fs.ValidPath(path) || path == "." {
		return nil, false, fmt.Errorf("resource: %q is not a slash-separated path relative to the library root", path)
	}
	l.mu.Lock()
	fsys := l.fsys
	l.mu.Unlock()
	if fsys == nil {
		return nil, false, nil
	}
	data, err := fs.ReadFile(fsys, path)
	return data, true, err
}

// loadDependencies reads the files a resource parsed from data at path names, such as a bus layout's impulse responses, from fsys, and returns their errors located in data.
func loadDependencies(fsys fs.FS, r Resource, path string, data []byte) error {
	if b, ok := r.(*BusLayout); ok {
		return loaderr.Locate(b.LoadImpulseResponses(fsys), path, data, "")
	}
	return nil
}

func (l *Library) retainExisting(path string) (Resource, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry, ok := l.items[path]; ok {
		entry.refs++
		return entry.res, true
	}
	return nil, false
}

func (l *Library) storeRetain(path string, r Resource, data []byte) (Resource, error) {
	if !fs.ValidPath(path) || path == "." {
		return nil, fmt.Errorf("resource: %q is not a slash-separated path relative to the library root", path)
	}
	l.mu.Lock()
	fsys := l.fsys
	l.mu.Unlock()
	if err := loadDependencies(fsys, r, path, data); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.items == nil {
		l.items = make(map[string]*libraryEntry)
	}
	if entry, ok := l.items[path]; ok {
		entry.refs++
		return entry.res, nil
	}
	l.items[path] = &libraryEntry{res: r, refs: 1}
	l.setRaw(path, data)
	return r, nil
}

// LoadAs loads the resource at path from l and returns it as T, failing when the file holds another type.
func LoadAs[T Resource](l *Library, path string) (T, error) {
	var zero T
	r, err := l.Load(path)
	if err != nil {
		return zero, err
	}
	t, ok := r.(T)
	if !ok {
		return zero, fmt.Errorf("resource: %s is a %s, want %s", path, r.Kind(), kindOf[T]())
	}
	return t, nil
}

// Material loads the material at path. It lets a Library serve as a sceneformat.MaterialResolver.
func (l *Library) Material(path string) (*Material, error) { return LoadAs[*Material](l, path) }

// PhysicsMaterial loads the physics material at path. It lets a Library serve as a sceneformat.PhysicsMaterialResolver.
func (l *Library) PhysicsMaterial(path string) (*PhysicsMaterial, error) {
	return LoadAs[*PhysicsMaterial](l, path)
}

// Animation loads the animation clip at path. It lets a Library serve as an animclip.ClipResolver.
func (l *Library) Animation(path string) (*Animation, error) {
	return LoadAs[*Animation](l, path)
}

// LabelStyle loads the label style at path.
func (l *Library) LabelStyle(path string) (*LabelStyle, error) {
	return LoadAs[*LabelStyle](l, path)
}

// AnimGraph loads the 3D animation graph resource at path.
func (l *Library) AnimGraph(path string) (*AnimGraph, error) {
	return LoadAs[*AnimGraph](l, path)
}

// Theme loads the UI theme at path.
func (l *Library) Theme(path string) (*Theme, error) {
	return LoadAs[*Theme](l, path)
}

// Music loads the adaptive music piece at path.
func (l *Library) Music(path string) (*Music, error) {
	return LoadAs[*Music](l, path)
}

// SoundBlend loads the sound blend at path.
func (l *Library) SoundBlend(path string) (*SoundBlend, error) {
	return LoadAs[*SoundBlend](l, path)
}

// Source returns a copy of the raw YAML bytes last loaded or reloaded for path, or (nil, false) when path has not been loaded. Downstream loaders such as anim3d.LoadGraph use it to locate cross-resource errors at their exact file and line.
func (l *Library) Source(path string) ([]byte, bool) {
	if l == nil {
		return nil, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	data, ok := l.raw[path]
	if !ok {
		return nil, false
	}
	return slices.Clone(data), true
}

// Reload parses data as the new contents of path and, when path is loaded, copies them into the shared value so every holder sees them. It reports whether path was loaded; an unloaded or released path is ignored. On an error, including a file that changed its type, the loaded value is left as it was.
func (l *Library) Reload(path string, data []byte) (bool, error) {
	if l == nil {
		return false, nil
	}
	l.mu.Lock()
	entry, ok := l.items[path]
	var old Resource
	if ok {
		old = entry.res
	}
	l.mu.Unlock()
	if !ok {
		return false, nil
	}
	r, err := Parse(data)
	if err != nil {
		return true, loaderr.WithFile(err, path)
	}
	l.mu.Lock()
	fsys := l.fsys
	l.mu.Unlock()
	if err := loadDependencies(fsys, r, path, data); err != nil {
		return true, err
	}
	if r.Kind() != old.Kind() {
		return true, loaderr.Locate(loaderr.Errorf("type", fmt.Sprintf("keep type: %s when reloading %s", old.Kind(), path), "resource: reload %s: type changed from %s to %s", path, old.Kind(), r.Kind()), path, data, "")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, ok := l.items[path]
	if !ok || cur.res != old {
		return false, nil
	}
	switch dst := old.(type) {
	case *Material:
		*dst = *r.(*Material)
	case *Curve:
		*dst = *r.(*Curve)
	case *Gradient:
		*dst = *r.(*Gradient)
	case *Animation:
		*dst = *r.(*Animation)
	case *Theme:
		*dst = *r.(*Theme)
	case *BusLayout:
		*dst = *r.(*BusLayout)
	case *PhysicsMaterial:
		*dst = *r.(*PhysicsMaterial)
	case *AnimGraph:
		*dst = *r.(*AnimGraph)
	case *Sound:
		*dst = *r.(*Sound)
	case *Music:
		*dst = *r.(*Music)
	case *LabelStyle:
		*dst = *r.(*LabelStyle)
	case *SoundBlend:
		*dst = *r.(*SoundBlend)
	default:
		dstVal := reflect.ValueOf(old)
		srcVal := reflect.ValueOf(r)
		if dstVal.Kind() == reflect.Pointer && srcVal.Kind() == reflect.Pointer && !dstVal.IsNil() && !srcVal.IsNil() && dstVal.Type() == srcVal.Type() {
			dstVal.Elem().Set(srcVal.Elem())
		} else {
			cur.res = r
		}
	}
	if l.raw == nil {
		l.raw = make(map[string][]byte)
	}
	l.raw[path] = slices.Clone(data)
	l.revision++
	return true, nil
}

// Loaded reports whether path has been loaded.
func (l *Library) Loaded(path string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.items[path]
	return ok
}

// Paths returns the loaded paths, sorted.
func (l *Library) Paths() []string {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.items))
	for p := range l.items {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// ReloadFile re-reads path from the library's file system and reloads it in place via Reload. It reports the file's byte size, whether path was loaded in the library, and any read or parse error. An unloaded path returns (0, false, nil). On error, the previously loaded resource stays unchanged.
func (l *Library) ReloadFile(path string) (int64, bool, error) {
	if l == nil {
		return 0, false, nil
	}
	l.mu.Lock()
	_, ok := l.items[path]
	fsys := l.fsys
	l.mu.Unlock()
	if !ok {
		return 0, false, nil
	}
	if fsys == nil {
		return 0, true, fmt.Errorf("resource: library has no file system to reload %q from", path)
	}
	data, err := fs.ReadFile(fsys, path)
	if err != nil {
		return 0, true, loaderr.Locate(fmt.Errorf("resource: reload %s: %w", path, err), path, nil, "check that the resource file exists and is readable")
	}
	loaded, err := l.Reload(path, data)
	return int64(len(data)), loaded, err
}

// Revision counts the successful reloads, so code that derives values from resources, such as a gameui.Theme built with Theme.Apply, can tell when to derive them again.
func (l *Library) Revision() uint64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}
