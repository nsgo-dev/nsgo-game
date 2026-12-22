package assets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/startuptime"
	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

type assetKind uint8

const (
	kindAtlas assetKind = iota + 1
	kindSound
	kindImage
	kindBytes
	kindCustom
	kindScene
	kindSceneDep
	kindResource
)

type groupState uint8

const (
	stateIdle groupState = iota
	stateLoading
	stateLoaded
	stateFailed
)

type assetSpec struct {
	name          string
	kind          assetKind
	uri           string
	img           core.ImageSource
	sound         audio.Source
	loader        CustomLoader
	sizedLoader   customSizedLoader
	steppedLoader SteppedLoader
	release       func(any)
	generated     bool
	// shared marks raw bytes the group reads through the Manager's cache (Manager.AcquireBytes), so every group holding the same URI shares one read.
	shared       bool
	sceneData    any
	resourceData any
}

// resourceHook decouples AddResource from Group's core load, lookup, stats, and
// release paths so binaries that never call AddResource dead-code-eliminate
// pkg/resource from assets.Group.
type resourceHook interface {
	startResource(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), spec assetSpec)
	get(name string) (any, bool)
	loaded(name string) bool
	resetOnLoad(retrying bool)
	releaseSpec(name string)
	releaseAll()
}

type explicitAssetKey struct {
	group string
	name  string
}

type sceneReloadTask interface {
	fetch(ctx context.Context)
	apply(m *Manager, replacedExplicit map[explicitAssetKey]bool) (replaced bool, asyncSound bool, ignored bool, err error)
	releaseUnused(m *Manager)
}

// sceneHook decouples AddScene from Group's core load, lookup, stats, reload, and
// release paths so binaries that never call AddScene dead-code-eliminate
// sceneformat.Build and its transitive 3D, skeletal, and tilemap packages.
type sceneHook interface {
	startScene(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), ratio, atlasScale float32, spec assetSpec)
	startSceneDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), atlasScale float32, spec assetSpec)
	onItemComplete(gen uint64)
	get(name string) (any, bool)
	sceneLoaded(name string) bool
	resetOnLoad(retrying bool)
	releaseSpec(name string)
	releaseAll()
	matchSceneReload(spec assetSpec, key string, changedExplicit map[explicitAssetKey]bool) (directMatch bool, matchedExplicit []explicitAssetKey)
	planSceneReload(spec assetSpec, readFn func(context.Context, string) ([]byte, error), atlasScale float32, overrideURI string, overrideData []byte, matchKey string, reloadAllDeps, bulk, directMatch bool, triggerExplicit []explicitAssetKey) sceneReloadTask
}

type customEntry struct {
	value   any
	release func(any)
}

// Group is a named collection of assets loaded and released together, typically
// one per scene. Its progress and status methods are backed by core.Signal so
// NSGo views and effects update automatically as assets load or are released.
type Group struct {
	m         *Manager
	name      string
	evictable bool
	// setRefs counts the GroupSets holding the group; the last one to release it releases the group.
	setRefs int
	fs      fs.FS
	ownedFS io.Closer // closer owned by the group when mounted via MountFS

	specs []assetSpec
	index map[string]int

	state               groupState
	gen                 uint64
	loaded              int
	subpkgWeight        float64
	loadStart           time.Time
	loadDuration        time.Duration
	loadCancel          context.CancelFunc
	waiters             []func(error)
	remotePins          []string
	localeReloadPending bool

	atlases        map[string]*sprite.Atlas
	atlasURIs      map[string]string
	sounds         map[string]*audio.Sound
	soundReloadGen map[string]uint64
	retiredSounds  map[string][]*audio.Sound
	images         map[string]core.ImageSource
	bytes          map[string][]byte
	handles        map[string]*Handle[[]byte]
	custom         map[string]customEntry
	scene          sceneHook
	resource       resourceHook
	rawBytes       map[string]int64
	loadedSpecs    map[string]bool

	expectedBytes map[string]int64
	specWeight    map[string]float64
	specProgress  map[string]int64
	specFrac      map[string]float64
	totalWeight   float64
	bytesTotal    int64
	bytesLoaded   int64

	progressSig    *core.Signal[float64]
	loadedSig      *core.Signal[int]
	totalSig       *core.Signal[int]
	bytesLoadedSig *core.Signal[int64]
	bytesTotalSig  *core.Signal[int64]
	doneSig        *core.Signal[bool]
	loadingSig     *core.Signal[bool]
	errSig         *core.Signal[error]
}

func newGroup(m *Manager, name string) *Group {
	g := &Group{
		m:     m,
		name:  name,
		index: map[string]int{},
	}
	m.cx.Run(func() {
		g.progressSig = core.NewSignal(m.cx, float64(0))
		g.loadedSig = core.NewSignal(m.cx, 0)
		g.totalSig = core.NewSignal(m.cx, 0)
		g.bytesLoadedSig = core.NewSignal(m.cx, int64(0))
		g.bytesTotalSig = core.NewSignal(m.cx, int64(0))
		g.doneSig = core.NewSignal(m.cx, false)
		g.loadingSig = core.NewSignal(m.cx, false)
		g.errSig = core.NewSignalFunc[error](m.cx, nil, func(a, b error) bool {
			return a == nil && b == nil
		})
	})
	return g
}

// Name returns the group's name.
func (g *Group) Name() string { return g.name }

// SetEvictable marks the group as eligible for MemoryPressure eviction.
func (g *Group) SetEvictable(evictable bool) *Group {
	if g != nil {
		g.evictable = evictable
	}
	return g
}

// Evictable reports whether MemoryPressure may release this group.
func (g *Group) Evictable() bool { return g != nil && g.evictable }

// SetFS mounts fsys as the primary file system for this group's file-backed assets, such as a downloaded DLC zip archive. When set, asset URIs in this group are read from fsys first and fall back to the Manager's asset reader if a file is not present in fsys.
//
// Replacing a file system mounted via MountFS (such as a DLC pack) closes that previous file system, as Reset does; setting the same file system again keeps it.
func (g *Group) SetFS(fsys fs.FS) *Group {
	if sameFS(g.fs, fsys) {
		return g
	}
	g.m.releaseGroupMemory(g.name)
	g.releaseOwnedFS()
	g.fs = fsys
	return g
}

// MountFS mounts fsys on this group like SetFS and takes ownership of closing
// it (when fsys implements io.Closer) on Reset, SetFS with a different file
// system, a later MountFS, or Manager disposal. pkg/assets/remote's
// DLCManager.FetchGroup uses MountFS so a mounted pack stays open across
// Release/Load cycles and is released once replaced or disposed.
func (g *Group) MountFS(fsys fs.FS) *Group {
	if g == nil {
		return nil
	}
	if sameFS(g.fs, fsys) {
		if c, ok := fsys.(io.Closer); ok {
			g.ownedFS = c
		}
		return g
	}
	g.m.releaseGroupMemory(g.name)
	g.releaseOwnedFS()
	g.fs = fsys
	g.ownedFS, _ = fsys.(io.Closer)
	return g
}

func (g *Group) releaseOwnedFS() {
	if g.ownedFS != nil {
		_ = g.ownedFS.Close()
		g.ownedFS = nil
	}
}

func sameFS(a, b fs.FS) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	if va.Type().Comparable() {
		return va.Interface() == vb.Interface()
	}
	if va.Kind() == reflect.Map {
		return va.Pointer() == vb.Pointer()
	}
	return false
}

// FS returns the file system mounted on this group via SetFS, or nil.
func (g *Group) FS() fs.FS { return g.fs }

// AddAtlas adds a sprite atlas whose JSON is read from jsonURI and parsed with
// sprite.LoadAtlas for img. When img names a URI without inline Data or Pixels,
// Load also prefetches img via core.Scope.PrefetchImage (in nsgotest, register
// the URI in App.ImageSizes).
func (g *Group) AddAtlas(name, jsonURI string, img core.ImageSource) *Group {
	return g.addSpec(assetSpec{
		name: name,
		kind: kindAtlas,
		uri:  jsonURI,
		img:  img,
	})
}

// AddSound adds a short sound decoded through audio.LoadSound.
func (g *Group) AddSound(name string, src audio.Source) *Group {
	return g.addSpec(assetSpec{
		name:  name,
		kind:  kindSound,
		sound: src,
	})
}

// AddImage adds an image source. When src names a URI without inline Data or
// Pixels, Load prefetches it via core.Scope.PrefetchImage (in nsgotest,
// register the URI in App.ImageSizes).
//
// Keeping decoded images pinned outside NSGo's 64-source canvas cache waits on
// nsgo-dev/nsgo#1127.
func (g *Group) AddImage(name string, src core.ImageSource) *Group {
	return g.addSpec(assetSpec{
		name: name,
		kind: kindImage,
		img:  src,
	})
}

// AddBytes adds a raw byte asset read from uri off the engine goroutine.
func (g *Group) AddBytes(name, uri string) *Group {
	return g.addSpec(assetSpec{
		name: name,
		kind: kindBytes,
		uri:  uri,
	})
}

// AddCustom adds an arbitrary asset read from uri and parsed off the engine
// goroutine by parse, such as a tilemap, bitmap font or JSON table. When
// release is non-nil, it is invoked when the group is released or when a late
// load is discarded after release or scope disposal.
func (g *Group) AddCustom(name, uri string, parse func([]byte) (any, error), release func(any)) *Group {
	var loader CustomLoader
	if parse != nil {
		loader = func(_ context.Context, data []byte) (any, error) {
			return parse(data)
		}
	}
	return g.addSpec(assetSpec{
		name:    name,
		kind:    kindCustom,
		uri:     uri,
		loader:  loader,
		release: release,
	})
}

// AddCustomSized is like AddCustom, but parse also returns the decoded value's memory size in bytes for a Manager configured with WithMemoryTracker. A negative size is tracked as 0.
func (g *Group) AddCustomSized(name, uri string, parse func([]byte) (any, int64, error), release func(any)) *Group {
	var loader customSizedLoader
	if parse != nil {
		loader = func(_ context.Context, data []byte) (any, int64, error) { return parse(data) }
	}
	return g.addSpec(assetSpec{name: name, kind: kindCustom, uri: uri, sizedLoader: loader, release: release})
}

// AddCustomLoader is like AddCustom, passing the load's cancellable context to
// load so long parses can stop promptly on Release or scope disposal.
func (g *Group) AddCustomLoader(name, uri string, load CustomLoader, release func(any)) *Group {
	return g.addSpec(assetSpec{
		name:    name,
		kind:    kindCustom,
		uri:     uri,
		loader:  load,
		release: release,
	})
}

// AddStepped adds an asset read from uri whose parsing or transcoding runs
// incrementally across frames through load's [Stepper], yielding back to the
// event loop between time-budgeted steps so single-threaded targets such as
// js/wasm keep painting loading UI. The loaded value is retrieved with
// [Group.Get] (or [Manager.Get]) and released with release when the group
// is released.
func (g *Group) AddStepped(name, uri string, load SteppedLoader, release func(any)) *Group {
	return g.addSpec(assetSpec{
		name:          name,
		kind:          kindCustom,
		uri:           uri,
		steppedLoader: load,
		release:       release,
	})
}

// addSharedBytes adds the raw bytes uri reads to as an asset named uri, read through the Manager's cache so every group holding uri shares one read and the bytes stay loaded until the last holder releases them.
func (g *Group) addSharedBytes(uri string) *Group {
	return g.addSpec(assetSpec{name: uri, kind: kindBytes, uri: uri, shared: true})
}

func (g *Group) addSpec(spec assetSpec) *Group {
	if i, ok := g.index[spec.name]; ok {
		g.specs[i] = spec
		if g.loadedSpecs[spec.name] {
			g.releaseSpecValue(spec.name)
			delete(g.loadedSpecs, spec.name)
			if g.loaded > 0 {
				g.loaded--
			}
		}
	} else {
		g.index[spec.name] = len(g.specs)
		g.specs = append(g.specs, spec)
	}
	if (g.state == stateIdle || g.state == stateFailed) && !g.m.isDisposed() {
		g.totalSig.Set(len(g.specs))
	}
	return g
}

func (g *Group) releaseSpecValue(name string) {
	g.dropSharedHandle(name)
	if s, ok := g.sounds[name]; ok {
		if s != nil {
			s.Close()
		}
		delete(g.sounds, name)
	}
	if g.soundReloadGen != nil {
		g.soundReloadGen[name]++
	}
	for _, s := range g.retiredSounds[name] {
		s.Close()
	}
	delete(g.retiredSounds, name)
	if c, ok := g.custom[name]; ok {
		if c.release != nil && c.value != nil {
			c.release(c.value)
		}
		delete(g.custom, name)
	}
	delete(g.atlases, name)
	delete(g.atlasURIs, name)
	delete(g.images, name)
	delete(g.bytes, name)
	if g.scene != nil {
		g.scene.releaseSpec(name)
	}
	if g.resource != nil {
		g.resource.releaseSpec(name)
	}
	delete(g.rawBytes, name)
}

// Progress returns loading progress in [0, 1], weighted by expected byte sizes
// when available (from WithSizes or a RemoteLoader such as remote.Manifest)
// and falling back to item counts for items without a known size. Read in a
// reactive computation, it subscribes to progress updates.
func (g *Group) Progress() float64 { return g.progressSig.Get() }

// BytesLoaded returns how many known asset bytes in the group have loaded so
// far. Read in a reactive computation, it subscribes to updates.
func (g *Group) BytesLoaded() int64 { return g.bytesLoadedSig.Get() }

// BytesTotal returns the total expected byte size of sized assets in the group
// (from WithSizes or a RemoteLoader such as remote.Manifest), or 0 when no
// expected sizes are known. Read in a reactive computation, it subscribes to
// updates.
func (g *Group) BytesTotal() int64 { return g.bytesTotalSig.Get() }

// Loaded returns how many assets in the group have finished loading. Read in a
// reactive computation, it subscribes to updates.
func (g *Group) Loaded() int { return g.loadedSig.Get() }

// Total returns the number of assets in the group. Read in a reactive
// computation, it subscribes to updates.
func (g *Group) Total() int { return g.totalSig.Get() }

// Done reports whether every asset in the group finished loading without error.
// Read in a reactive computation, it subscribes to updates.
func (g *Group) Done() bool { return g.doneSig.Get() }

// Loading reports whether the group is currently loading. Read in a reactive
// computation, it subscribes to updates.
func (g *Group) Loading() bool { return g.loadingSig.Get() }

// Err returns the error that stopped the group's last load, or nil. Read in a
// reactive computation, it subscribes to updates.
func (g *Group) Err() error { return g.errSig.Get() }

// LoadDuration returns how long the group's most recent completed load took,
// or 0 while the group is unloaded, loading, or failed.
func (g *Group) LoadDuration() time.Duration {
	if g == nil || g.state != stateLoaded {
		return 0
	}
	return g.loadDuration
}

// Atlas returns the loaded atlas named name, if present in the group.
func (g *Group) Atlas(name string) (*sprite.Atlas, bool) {
	a, ok := g.atlases[name]
	return a, ok
}

// Sound returns the loaded sound named name, if present in the group.
func (g *Group) Sound(name string) (*audio.Sound, bool) {
	s, ok := g.sounds[name]
	return s, ok
}

// Image returns the loaded image source named name, if present in the group.
func (g *Group) Image(name string) (core.ImageSource, bool) {
	img, ok := g.images[name]
	return img, ok
}

// Bytes returns the loaded raw bytes named name, if present in the group.
func (g *Group) Bytes(name string) ([]byte, bool) {
	b, ok := g.bytes[name]
	return b, ok
}

// Get returns any loaded asset named name (custom, scene, atlas, sound, image or raw
// bytes), if present in the group.
func (g *Group) Get(name string) (any, bool) {
	if c, ok := g.custom[name]; ok {
		return c.value, true
	}
	if g.scene != nil {
		if sc, ok := g.scene.get(name); ok {
			return sc, true
		}
	}
	if g.resource != nil {
		if res, ok := g.resource.get(name); ok {
			return res, true
		}
	}
	if a, ok := g.atlases[name]; ok {
		return a, true
	}
	if s, ok := g.sounds[name]; ok {
		return s, true
	}
	if img, ok := g.images[name]; ok {
		return img, true
	}
	if b, ok := g.bytes[name]; ok {
		return b, true
	}
	return nil, false
}

// Load starts loading every unloaded asset in the group asynchronously and
// invokes onDone on the engine goroutine once finished.
//
// Load is idempotent: if the group is already loaded, onDone(nil) runs
// immediately; if it is currently loading, onDone is queued onto the active
// load. If a previous load failed, Load keeps items that already loaded and
// retries only the missing ones. An empty group completes immediately with
// progress 1.
func (g *Group) Load(onDone func(error)) {
	if g.m.isDisposed() {
		return
	}
	retrying := false
	switch g.state {
	case stateLoaded:
		if onDone != nil {
			onDone(nil)
		}
		return
	case stateLoading:
		if onDone != nil {
			g.waiters = append(g.waiters, onDone)
		}
		return
	case stateFailed:
		// Keep already-loaded items so retrying only fetches missing ones.
		retrying = true
	}

	total := len(g.specs)
	subpkgName, needsSubpkg := g.m.needsSubpackageLoad(g.name)
	subpkgInitErr := error(nil)
	if g.m.subpackages != nil {
		subpkgInitErr = g.m.subpackages.initErr
	}
	if total == 0 && !needsSubpkg && subpkgInitErr == nil {
		g.state = stateLoaded
		g.loaded = 0
		g.bytesLoaded = 0
		g.bytesTotal = 0
		g.loadDuration = 0
		g.subpkgWeight = 0
		startuptime.MarkFirstGroup(g.name, 0)
		bumpRev := g.localeReloadPending
		g.localeReloadPending = false
		g.m.cx.Batch(func() {
			g.loadedSig.Set(0)
			g.totalSig.Set(0)
			g.bytesLoadedSig.Set(0)
			g.bytesTotalSig.Set(0)
			g.progressSig.Set(1)
			g.loadingSig.Set(false)
			g.doneSig.Set(true)
			g.errSig.Set(nil)
			if bumpRev {
				g.m.revision.Set(g.m.revision.GetUntracked() + 1)
			}
		})
		if onDone != nil {
			onDone(nil)
		}
		return
	}

	g.gen++
	gen := g.gen
	g.state = stateLoading
	g.loadStart = g.m.nowTime()
	g.loadDuration = 0
	g.subpkgWeight = 0
	if onDone != nil {
		g.waiters = append(g.waiters[:0], onDone)
	} else {
		g.waiters = nil
	}
	loadCtx, cancel := context.WithCancel(g.m.ctx)
	g.loadCancel = cancel

	if !retrying {
		g.atlases = map[string]*sprite.Atlas{}
		g.atlasURIs = map[string]string{}
		g.sounds = map[string]*audio.Sound{}
		g.soundReloadGen = nil
		g.images = map[string]core.ImageSource{}
		g.bytes = map[string][]byte{}
		g.custom = map[string]customEntry{}
		g.rawBytes = map[string]int64{}
		g.loadedSpecs = map[string]bool{}
	} else {
		if g.atlases == nil {
			g.atlases = map[string]*sprite.Atlas{}
		}
		if g.atlasURIs == nil {
			g.atlasURIs = map[string]string{}
		}
		if g.sounds == nil {
			g.sounds = map[string]*audio.Sound{}
		}
		if g.images == nil {
			g.images = map[string]core.ImageSource{}
		}
		if g.bytes == nil {
			g.bytes = map[string][]byte{}
		}
		if g.custom == nil {
			g.custom = map[string]customEntry{}
		}
		if g.rawBytes == nil {
			g.rawBytes = map[string]int64{}
		}
		if g.loadedSpecs == nil {
			g.loadedSpecs = map[string]bool{}
		}
	}
	if g.scene != nil {
		g.scene.resetOnLoad(retrying)
	}
	if g.resource != nil {
		g.resource.resetOnLoad(retrying)
	}
	g.specProgress = map[string]int64{}
	g.specFrac = map[string]float64{}

	ratio := core.Untracked(g.m.cx, func() float32 { return g.m.cx.Env().PixelRatio() })
	atlasScale := g.m.effectiveAtlasScale()
	g.prepareWeights(ratio, atlasScale)

	alreadyLoaded := 0
	for _, spec := range g.specs {
		if g.loadedSpecs[spec.name] {
			alreadyLoaded++
		}
	}
	g.loaded = alreadyLoaded
	bytesLoaded, progress := g.computeProgress(false)
	g.bytesLoaded = bytesLoaded

	if g.loaded >= total && !needsSubpkg && subpkgInitErr == nil {
		g.state = stateLoaded
		cancel()
		g.loadCancel = nil
		waiters := g.waiters
		g.waiters = nil
		g.bytesLoaded = g.bytesTotal
		g.m.cx.Batch(func() {
			g.loadedSig.Set(total)
			g.totalSig.Set(total)
			g.bytesLoadedSig.Set(g.bytesTotal)
			g.bytesTotalSig.Set(g.bytesTotal)
			g.progressSig.Set(1)
			g.loadingSig.Set(false)
			g.doneSig.Set(true)
			g.errSig.Set(nil)
		})
		for _, fn := range waiters {
			if g.m.isDisposed() {
				break
			}
			fn(nil)
		}
		return
	}

	g.m.cx.Batch(func() {
		g.loadedSig.Set(g.loaded)
		g.totalSig.Set(total)
		g.bytesLoadedSig.Set(g.bytesLoaded)
		g.bytesTotalSig.Set(g.bytesTotal)
		g.progressSig.Set(progress)
		g.loadingSig.Set(true)
		g.doneSig.Set(false)
		g.errSig.Set(nil)
	})

	if subpkgInitErr != nil {
		g.failLoad(gen, subpkgInitErr)
		return
	}
	if g.m.remote != nil {
		if err := g.m.remote.InitErr(); err != nil {
			g.failLoad(gen, err)
			return
		}
	}

	if !needsSubpkg {
		g.startSpecs(gen, loadCtx, ratio, atlasScale)
		return
	}

	if total == 0 {
		g.subpkgWeight = 1
	} else {
		g.subpkgWeight = g.m.subpackages.weight
	}
	weight := g.subpkgWeight
	go func() {
		err := g.m.subpackages.ensure(loadCtx, subpkgName, func(frac float64) {
			if g.m.isDisposed() {
				return
			}
			g.m.cx.Post(func() {
				if !g.isActive(gen) {
					return
				}
				p := frac * weight
				if p > g.progressSig.GetUntracked() {
					g.progressSig.Set(p)
				}
			})
		})
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, err)
				return
			}
			if total == 0 {
				g.finishEmptySubpackage(gen)
				return
			}
			if weight > g.progressSig.GetUntracked() {
				g.progressSig.Set(weight)
			}
			g.startSpecs(gen, loadCtx, ratio, atlasScale)
		})
	}()
}

func (g *Group) startSpecs(gen uint64, loadCtx context.Context, ratio, atlasScale float32) {
	g.pinRemote(ratio, atlasScale)

	readFn := g.readAssetFunc()
	specs := make([]assetSpec, len(g.specs))
	copy(specs, g.specs)

	for _, spec := range specs {
		if g.loadedSpecs[spec.name] {
			continue
		}
		// A file system mounted on the group, such as a DLC pack, may hold a different file under the same URI, so its bytes are the group's own rather than the Manager's shared copy.
		if spec.shared && g.fs == nil {
			g.startSharedBytes(gen, spec)
			continue
		}
		g.startSpec(gen, loadCtx, readFn, ratio, atlasScale, g.m.resolveSpec(spec))
	}
}

func (g *Group) specExpectedBytes(spec assetSpec, ratio, atlasScale float32) (int64, bool) {
	spec = g.m.resolveSpec(spec)
	imageBytes := func(img core.ImageSource) (int64, bool) {
		if img.Scales != 0 && ratio > 0 {
			picked := core.PickImageScale(img, ratio)
			if picked.URI != "" {
				if sz, ok := g.m.expectedURIBytes(picked.URI); ok {
					return sz, true
				}
			}
		}
		if img.URI != "" {
			if sz, ok := g.m.expectedURIBytes(img.URI); ok {
				return sz, true
			}
		}
		return 0, false
	}
	switch spec.kind {
	case kindBytes, kindCustom, kindScene, kindSceneDep, kindResource:
		return g.m.expectedURIBytes(spec.uri)
	case kindSound:
		if spec.sound.URI != "" {
			return g.m.expectedURIBytes(spec.sound.URI)
		}
		return 0, false
	case kindImage:
		return imageBytes(spec.img)
	case kindAtlas:
		if variantJSON, variantImg, ok := resolveScaledAtlas(spec.uri, spec.img, atlasScale); ok {
			vJSONBytes, hasVJSON := g.m.expectedURIBytes(variantJSON)
			vImgBytes, hasVImg := imageBytes(variantImg)
			if hasVJSON || hasVImg {
				return vJSONBytes + vImgBytes, true
			}
		}
		jsonBytes, hasJSON := g.m.expectedURIBytes(spec.uri)
		imgBytes, hasImg := imageBytes(spec.img)
		if hasJSON || hasImg {
			return jsonBytes + imgBytes, true
		}
		return 0, false
	default:
		return 0, false
	}
}

func (g *Group) prepareWeights(ratio, atlasScale float32) {
	g.expectedBytes = make(map[string]int64, len(g.specs))
	g.specWeight = make(map[string]float64, len(g.specs))
	var knownTotal int64
	sizedCount := 0
	for _, spec := range g.specs {
		if sz, ok := g.specExpectedBytes(spec, ratio, atlasScale); ok && sz > 0 {
			g.expectedBytes[spec.name] = sz
			knownTotal += sz
			sizedCount++
		}
	}
	var totalWeight float64
	if sizedCount > 0 && knownTotal > 0 {
		fallback := float64(knownTotal) / float64(sizedCount)
		if fallback < 1 {
			fallback = 1
		}
		for _, spec := range g.specs {
			if sz, ok := g.expectedBytes[spec.name]; ok && sz > 0 {
				g.specWeight[spec.name] = float64(sz)
			} else {
				g.specWeight[spec.name] = fallback
			}
			totalWeight += g.specWeight[spec.name]
		}
	} else {
		for _, spec := range g.specs {
			g.specWeight[spec.name] = 1
			totalWeight++
		}
	}
	g.totalWeight = totalWeight
	g.bytesTotal = knownTotal
}

func (g *Group) computeProgress(monotonic bool) (int64, float64) {
	var (
		bytesLoaded  int64
		loadedWeight float64
	)
	for _, spec := range g.specs {
		if g.loadedSpecs[spec.name] {
			loadedWeight += g.specWeight[spec.name]
			if exp, ok := g.expectedBytes[spec.name]; ok {
				bytesLoaded += exp
			}
			continue
		}
		if partial := g.specProgress[spec.name]; partial > 0 {
			if exp, ok := g.expectedBytes[spec.name]; ok && exp > 0 {
				clamped := min(partial, exp)
				bytesLoaded += clamped
				loadedWeight += float64(clamped)
			}
		} else if frac := g.specFrac[spec.name]; frac > 0 {
			loadedWeight += g.specWeight[spec.name] * min(frac, 1)
		}
	}
	var progress float64
	switch {
	case len(g.specs) == 0 || g.loaded >= len(g.specs):
		progress = 1
	case g.totalWeight > 0:
		progress = min(max(loadedWeight/g.totalWeight, 0), 1)
	}
	if g.subpkgWeight > 0 {
		progress = g.subpkgWeight + (1-g.subpkgWeight)*progress
	}
	if monotonic {
		if prev := g.bytesLoadedSig.GetUntracked(); bytesLoaded < prev {
			bytesLoaded = prev
		}
		if prev := g.progressSig.GetUntracked(); progress < prev {
			progress = prev
		}
	}
	return bytesLoaded, progress
}

func (g *Group) reportSpecBytes(gen uint64, name string, loaded int64) {
	if loaded <= 0 {
		return
	}
	g.m.postWithCleanup(nil, func() {
		if !g.isActive(gen) || g.loadedSpecs[name] {
			return
		}
		exp, ok := g.expectedBytes[name]
		if !ok || exp <= 0 {
			return
		}
		clamped := min(loaded, exp)
		if clamped <= g.specProgress[name] {
			return
		}
		g.specProgress[name] = clamped
		bytesLoaded, progress := g.computeProgress(true)
		g.bytesLoaded = bytesLoaded
		g.m.cx.Batch(func() {
			g.bytesLoadedSig.Set(bytesLoaded)
			g.progressSig.Set(progress)
		})
	})
}

func (g *Group) reportSpecFraction(gen uint64, name string, frac float64) {
	if !(frac > 0) || !g.isActive(gen) || g.loadedSpecs[name] {
		return
	}
	if frac > 1 {
		frac = 1
	}
	if g.specFrac == nil {
		g.specFrac = map[string]float64{}
	}
	if frac <= g.specFrac[name] {
		return
	}
	g.specFrac[name] = frac
	bytesLoaded, progress := g.computeProgress(true)
	g.bytesLoaded = bytesLoaded
	g.m.cx.Batch(func() {
		g.bytesLoadedSig.Set(bytesLoaded)
		g.progressSig.Set(progress)
	})
}

func (g *Group) finishEmptySubpackage(gen uint64) {
	if !g.isActive(gen) {
		return
	}
	g.state = stateLoaded
	if g.loadCancel != nil {
		g.loadCancel()
		g.loadCancel = nil
	}
	waiters := g.waiters
	g.waiters = nil
	bumpRev := g.localeReloadPending
	g.localeReloadPending = false
	g.m.cx.Batch(func() {
		g.loadedSig.Set(0)
		g.totalSig.Set(0)
		g.bytesLoadedSig.Set(0)
		g.bytesTotalSig.Set(0)
		g.progressSig.Set(1)
		g.loadingSig.Set(false)
		g.doneSig.Set(true)
		g.errSig.Set(nil)
		if bumpRev {
			g.m.revision.Set(g.m.revision.GetUntracked() + 1)
		}
	})
	for _, fn := range waiters {
		if g.m.isDisposed() {
			break
		}
		fn(nil)
	}
}

func (g *Group) pinRemote(ratio, atlasScale float32) {
	if g.m.remote == nil {
		return
	}
	seen := map[string]bool{}
	pinKey := func(key string) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		g.m.remote.Pin(key)
		g.remotePins = append(g.remotePins, key)
	}
	for _, rawSpec := range g.specs {
		spec := g.m.resolveSpec(rawSpec)
		switch spec.kind {
		case kindBytes, kindCustom, kindResource:
			if !g.readsFromPack(spec.uri) {
				if _, key, ok := g.m.remote.Entry(spec.uri); ok {
					pinKey(key)
				}
			}
		case kindAtlas:
			pinnedVariant := false
			if variantJSON, variantImg, ok := resolveScaledAtlas(spec.uri, spec.img, atlasScale); ok {
				if !g.readsFromPack(variantJSON) {
					if _, key, ok := g.m.remote.Entry(variantJSON); ok {
						pinKey(key)
						pinnedVariant = true
					}
				}
				if _, key, ok := g.m.remote.ResolveImageURI(variantImg, ratio); ok {
					pinKey(key)
					pinnedVariant = true
				}
			}
			if !pinnedVariant {
				if !g.readsFromPack(spec.uri) {
					if _, key, ok := g.m.remote.Entry(spec.uri); ok {
						pinKey(key)
					}
				}
				if _, key, ok := g.m.remote.ResolveImageURI(spec.img, ratio); ok {
					pinKey(key)
				}
			}
		case kindImage:
			if _, key, ok := g.m.remote.ResolveImageURI(spec.img, ratio); ok {
				pinKey(key)
			}
		case kindSound:
			if len(spec.sound.Data) == 0 && spec.sound.URI != "" {
				if _, key, ok := g.m.remote.Entry(spec.sound.URI); ok {
					pinKey(key)
				}
			}
		}
	}
}

func (g *Group) unpinRemote() {
	if len(g.remotePins) == 0 {
		return
	}
	if g.m.remote != nil {
		for _, key := range g.remotePins {
			g.m.remote.Unpin(key)
		}
	}
	g.remotePins = nil
}

func (g *Group) readAssetFunc() func(context.Context, string) ([]byte, error) {
	baseRead := g.m.readAssetFunc()
	fsys := g.fs
	if fsys == nil {
		return baseRead
	}
	return func(ctx context.Context, uri string) ([]byte, error) {
		data, err := fsReadAsset(fsys, ctx, uri)
		if err == nil {
			return data, nil
		}
		if errors.Is(err, fs.ErrNotExist) {
			if fallbackData, fallbackErr := baseRead(ctx, uri); fallbackErr == nil {
				return fallbackData, nil
			}
		}
		return nil, err
	}
}

func (g *Group) startSpec(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), ratio, atlasScale float32, spec assetSpec) {
	switch spec.kind {
	case kindAtlas:
		g.startAtlas(gen, loadCtx, readFn, ratio, atlasScale, spec)
	case kindSound:
		g.startSound(gen, loadCtx, readFn, spec)
	case kindImage:
		g.startImage(gen, loadCtx, readFn, ratio, spec)
	case kindBytes:
		g.startBytes(gen, loadCtx, readFn, spec)
	case kindCustom:
		if spec.steppedLoader != nil {
			g.startStepped(gen, loadCtx, readFn, spec)
		} else {
			g.startCustom(gen, loadCtx, readFn, spec)
		}
	case kindScene:
		if g.scene != nil {
			g.scene.startScene(gen, loadCtx, readFn, ratio, atlasScale, spec)
		}
	case kindSceneDep:
		if g.scene != nil {
			g.scene.startSceneDep(gen, loadCtx, readFn, atlasScale, spec)
		}
	case kindResource:
		if g.resource != nil {
			g.resource.startResource(gen, loadCtx, readFn, spec)
		}
	}
}

func (g *Group) hasGroupReader() bool {
	return g.fs != nil || g.m.fs != nil || g.m.ReadAsset != nil || g.m.remote != nil
}

func (g *Group) fetchRemoteWithRetry(ctx context.Context, gen uint64, specName, uri string, offset int64) ([]byte, error) {
	return g.readWithRetry(ctx, uri, func(ctx context.Context, uri string) ([]byte, error) {
		return g.m.remote.Fetch(ctx, uri, func(n int64) {
			g.reportSpecBytes(gen, specName, offset+n)
		})
	})
}

func (g *Group) readSpecBytes(ctx context.Context, gen uint64, readFn func(context.Context, string) ([]byte, error), specName, uri string, offset int64) ([]byte, error) {
	if g.m.remote != nil && !g.readsFromPack(uri) && g.m.remote.Has(uri) {
		return g.fetchRemoteWithRetry(ctx, gen, specName, uri, offset)
	}
	return g.readWithRetry(ctx, uri, readFn)
}

func (g *Group) startAtlas(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), ratio, atlasScale float32, spec assetSpec) {
	if variantJSON, variantImg, ok := resolveScaledAtlas(spec.uri, spec.img, atlasScale); ok {
		go func() {
			chosenJSON := variantJSON
			chosenImg := variantImg
			data, err := g.readSpecBytes(loadCtx, gen, readFn, spec.name, variantJSON, 0)
			if err != nil {
				if loadCtx.Err() == nil && isNotFoundError(err) {
					chosenJSON = spec.uri
					chosenImg = spec.img
					data, err = g.readSpecBytes(loadCtx, gen, readFn, spec.name, spec.uri, 0)
				}
				if err != nil {
					g.m.postWithCleanup(nil, func() {
						if g.isActive(gen) {
							g.failLoad(gen, fmt.Errorf("assets: atlas %q: read %q: %w", spec.name, chosenJSON, err))
						}
					})
					return
				}
			}
			resolvedImg := chosenImg
			remoteImgURI, _, remoteImg := g.m.resolveRemoteImageURI(chosenImg, ratio)
			if remoteImg {
				imgData, err := g.fetchRemoteWithRetry(loadCtx, gen, spec.name, remoteImgURI, int64(len(data)))
				if err != nil {
					g.m.postWithCleanup(nil, func() {
						if g.isActive(gen) {
							g.failLoad(gen, fmt.Errorf("assets: atlas %q: read image %q: %w", spec.name, remoteImgURI, err))
						}
					})
					return
				}
				resolvedImg.Data = imgData
			}
			atlas, err := sprite.LoadAtlas(resolvedImg, data)
			if err != nil {
				g.m.postWithCleanup(nil, func() {
					if g.isActive(gen) {
						g.failLoad(gen, loaderr.WithFile(err, chosenJSON))
					}
				})
				return
			}
			dataLen := int64(len(data))
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				complete := func(imgW, imgH int) {
					if !g.isActive(gen) {
						return
					}
					if atlas.PageWidth <= 0 || atlas.PageHeight <= 0 {
						atlas.PageWidth, atlas.PageHeight = imgW, imgH
					}
					g.atlases[spec.name] = atlas
					g.atlasURIs[spec.name] = chosenJSON
					g.rawBytes[spec.name] = dataLen
					g.m.trackAtlasMemory(g, spec)
					g.completeItem(gen, spec.name)
				}
				if !remoteImg && needsPrefetch(chosenImg) {
					g.m.cx.Run(func() {
						prefetchImage(g.m.cx, chosenImg, func(pixels core.Size, ok bool) {
							if !g.isActive(gen) {
								return
							}
							if !ok {
								g.m.explainDecodeFailure(loadCtx, readFn, chosenImg.Data, imageSourceURI(chosenImg, ratio), func(lfsErr error) {
									if lfsErr != nil {
										g.failLoad(gen, fmt.Errorf("assets: atlas %q: %w", spec.name, lfsErr))
										return
									}
									g.failLoad(gen, fmt.Errorf("assets: atlas %q: failed to prefetch image %q", spec.name, chosenImg.URI))
								})
								return
							}
							complete(int(pixels.Width), int(pixels.Height))
						})
					})
					return
				}
				complete(0, 0)
			})
		}()
		return
	}
	remoteImgURI, _, remoteImg := g.m.resolveRemoteImageURI(spec.img, ratio)
	prefetch := needsPrefetch(spec.img) && !remoteImg
	var (
		parsed              *sprite.Atlas
		parsedLen           int64
		parsedOK            bool
		imgOK               = !prefetch
		imgWidth, imgHeight int
		failed              bool
	)
	finish := func(err error) {
		if failed || !g.isActive(gen) {
			return
		}
		if err != nil {
			failed = true
			g.failLoad(gen, err)
			return
		}
		if parsedOK && imgOK {
			if parsed.PageWidth <= 0 || parsed.PageHeight <= 0 {
				parsed.PageWidth, parsed.PageHeight = imgWidth, imgHeight
			}
			g.atlases[spec.name] = parsed
			g.atlasURIs[spec.name] = spec.uri
			g.rawBytes[spec.name] = parsedLen
			g.m.trackAtlasMemory(g, spec)
			g.completeItem(gen, spec.name)
		}
	}

	if prefetch {
		g.m.cx.Run(func() {
			prefetchImage(g.m.cx, spec.img, func(pixels core.Size, ok bool) {
				if !ok {
					g.m.explainDecodeFailure(loadCtx, readFn, spec.img.Data, imageSourceURI(spec.img, ratio), func(lfsErr error) {
						if lfsErr != nil {
							finish(fmt.Errorf("assets: atlas %q: %w", spec.name, lfsErr))
							return
						}
						finish(fmt.Errorf("assets: atlas %q: failed to prefetch image %q", spec.name, spec.img.URI))
					})
					return
				}
				imgOK = true
				imgWidth, imgHeight = int(pixels.Width), int(pixels.Height)
				finish(nil)
			})
		})
	}

	go func() {
		resolvedImg := spec.img
		var imgOffset int64
		if remoteImg {
			imgData, err := g.fetchRemoteWithRetry(loadCtx, gen, spec.name, remoteImgURI, 0)
			if err != nil {
				g.m.postWithCleanup(nil, func() {
					finish(fmt.Errorf("assets: atlas %q: read image %q: %w", spec.name, remoteImgURI, err))
				})
				return
			}
			resolvedImg.Data = imgData
			imgOffset = int64(len(imgData))
		}
		data, err := g.readSpecBytes(loadCtx, gen, readFn, spec.name, spec.uri, imgOffset)
		if err != nil {
			g.m.postWithCleanup(nil, func() {
				finish(fmt.Errorf("assets: atlas %q: read %q: %w", spec.name, spec.uri, err))
			})
			return
		}
		atlas, err := sprite.LoadAtlas(resolvedImg, data)
		if err != nil {
			g.m.postWithCleanup(nil, func() {
				finish(loaderr.WithFile(err, spec.uri))
			})
			return
		}
		dataLen := int64(len(data))
		g.m.postWithCleanup(nil, func() {
			parsed = atlas
			parsedLen = dataLen
			parsedOK = true
			finish(nil)
		})
	}()
}

func (g *Group) startSound(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), spec assetSpec) {
	if len(spec.sound.Data) == 0 && spec.sound.URI != "" && g.m.remote != nil && g.m.remote.Has(spec.sound.URI) {
		uri := spec.sound.URI
		go func() {
			data, err := g.fetchRemoteWithRetry(loadCtx, gen, spec.name, uri, 0)
			if err != nil {
				g.m.postWithCleanup(nil, func() {
					if !g.isActive(gen) {
						return
					}
					g.failLoad(gen, fmt.Errorf("assets: sound %q: read %q: %w", spec.name, uri, err))
				})
				return
			}
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.loadSoundSpec(gen, loadCtx, readFn, spec.name, uri, audio.Source{Data: data})
			})
		}()
		return
	}
	g.loadSoundSpec(gen, loadCtx, readFn, spec.name, spec.sound.URI, spec.sound)
}

// loadSoundSpec decodes src, whose file is uri, through audio.LoadSound as the group's sound name.
func (g *Group) loadSoundSpec(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), name, uri string, src audio.Source) {
	g.m.cx.Run(func() {
		audio.LoadSound(g.m.cx, src, func(s *audio.Sound, err error) {
			if !g.isActive(gen) {
				if s != nil {
					s.Close()
				}
				return
			}
			if err != nil {
				if s != nil {
					s.Close()
				}
				g.m.explainDecodeFailure(loadCtx, readFn, src.Data, uri, func(lfsErr error) {
					if lfsErr != nil {
						err = lfsErr
					}
					g.failLoad(gen, fmt.Errorf("assets: sound %q: %w", name, err))
				})
				return
			}
			g.sounds[name] = s
			g.m.trackSoundMemory(g, assetSpec{name: name})
			g.completeItem(gen, name)
		})
	})
}

func (g *Group) startImage(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), ratio float32, spec assetSpec) {
	if remoteImgURI, _, ok := g.m.resolveRemoteImageURI(spec.img, ratio); ok {
		go func() {
			data, err := g.fetchRemoteWithRetry(loadCtx, gen, spec.name, remoteImgURI, 0)
			if err != nil {
				g.m.postWithCleanup(nil, func() {
					if !g.isActive(gen) {
						return
					}
					g.failLoad(gen, fmt.Errorf("assets: image %q (%s): %w", spec.name, remoteImgURI, err))
				})
				return
			}
			resolved := spec.img
			resolved.Data = data
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.images[spec.name] = resolved
				g.rawBytes[spec.name] = int64(len(data))
				g.m.trackImageMemory(g, spec, core.Size{})
				g.completeItem(gen, spec.name)
			})
		}()
		return
	}
	if needsPrefetch(spec.img) {
		g.m.cx.Run(func() {
			g.m.cx.ImageSize(spec.img, func(size core.Size, err error) {
				if !g.isActive(gen) {
					return
				}
				if err != nil {
					g.m.explainDecodeFailure(loadCtx, readFn, spec.img.Data, imageSourceURI(spec.img, ratio), func(lfsErr error) {
						if lfsErr != nil {
							g.failLoad(gen, fmt.Errorf("assets: image %q: %w", spec.name, lfsErr))
							return
						}
						g.failLoad(gen, fmt.Errorf("assets: image %q (%s): failed to read size: %w", spec.name, spec.img.URI, err))
					})
					return
				}
				g.images[spec.name] = spec.img
				g.m.trackImageMemory(g, spec, size)
				g.completeItem(gen, spec.name)
			})
		})
		return
	}
	g.m.postWithCleanup(nil, func() {
		if !g.isActive(gen) {
			return
		}
		// Inline bytes are decoded only when drawn, so an unfetched Git LFS pointer embedded in the binary has to be caught here.
		if lfsErr := lfs.ContentErrorFile(spec.img.URI, spec.img.Data); lfsErr != nil {
			g.failLoad(gen, fmt.Errorf("assets: image %q: %w", spec.name, lfsErr))
			return
		}
		g.images[spec.name] = spec.img
		g.m.trackImageMemory(g, spec, core.Size{})
		g.completeItem(gen, spec.name)
	})
}

func (g *Group) startBytes(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), spec assetSpec) {
	go func() {
		data, err := g.readSpecBytes(loadCtx, gen, readFn, spec.name, spec.uri, 0)
		if err != nil {
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.failLoad(gen, fmt.Errorf("assets: read %q: %w", spec.uri, err))
			})
			return
		}
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			g.bytes[spec.name] = data
			g.m.trackBytesMemory(g, spec)
			g.completeItem(gen, spec.name)
		})
	}()
}

// startSharedBytes takes a reference to spec's bytes in the Manager's cache, which reads them with the per-item retry policy unless another holder already has. The group keeps the handle until it releases the asset; a handle left by an earlier load that failed elsewhere is replaced only after the new one holds the entry, so the bytes are not read again.
func (g *Group) startSharedBytes(gen uint64, spec assetSpec) {
	name := spec.name
	var h *Handle[[]byte]
	h = g.m.acquireBytes(spec.uri, func(data []byte, err error) {
		if !g.isActive(gen) || g.handles[name] != h {
			return
		}
		if err != nil {
			g.dropSharedHandle(name)
			g.failLoad(gen, err)
			return
		}
		g.bytes[name] = data
		g.m.trackBytesMemory(g, spec)
		g.completeItem(gen, name)
	}, func(ctx context.Context, finish func(any, error)) {
		// The read follows the Manager's per-item retry policy, as startBytes does, so a transient network error does not fail a manifest group where a group built in code would retry.
		uri := g.m.resolveURI(spec.uri)
		readFn := g.m.readAssetFunc()
		go func() {
			data, err := g.readWithRetry(ctx, uri, readFn)
			g.m.postWithCleanup(nil, func() {
				if err != nil {
					finish(nil, fmt.Errorf("assets: read %q: %w", uri, err))
					return
				}
				finish(data, nil)
			})
		}()
	})
	old := g.handles[name]
	if g.handles == nil {
		g.handles = map[string]*Handle[[]byte]{}
	}
	g.handles[name] = h
	old.Release()
}

// dropSharedHandle releases the group's reference to the shared bytes named name, if it holds one. Reload calls it before replacing the bytes, so the group stops holding the stale shared copy.
func (g *Group) dropSharedHandle(name string) {
	if h, ok := g.handles[name]; ok {
		delete(g.handles, name)
		h.Release()
	}
}

func (m *Manager) effectiveStepBudget() time.Duration {
	if m != nil && m.hasStepBudget {
		return m.stepBudget
	}
	return DefaultStepBudget
}

func (g *Group) startStepped(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), spec assetSpec) {
	budget := g.m.effectiveStepBudget()
	go func() {
		data, err := g.readSpecBytes(loadCtx, gen, readFn, spec.name, spec.uri, 0)
		if err != nil {
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.failLoad(gen, fmt.Errorf("assets: custom %q: read %q: %w", spec.name, spec.uri, err))
			})
			return
		}
		dataLen := int64(len(data))
		var stepper Stepper
		closeStepper := func() {
			if stepper == nil {
				return
			}
			if c, ok := stepper.(interface{ Close() error }); ok {
				_ = c.Close()
			}
			stepper = nil
		}

		var stepFn func()
		stepFn = func() {
			if !g.isActive(gen) {
				closeStepper()
				return
			}
			if stepper == nil {
				s, err := spec.steppedLoader(loadCtx, data)
				if err != nil {
					g.failLoad(gen, fmt.Errorf("assets: custom %q: %w", spec.name, err))
					return
				}
				if s == nil {
					g.failLoad(gen, fmt.Errorf("assets: custom %q: stepped loader returned nil stepper", spec.name))
					return
				}
				stepper = s
			}
			if !stepper.Step(budget) {
				if pr, ok := stepper.(interface{ Progress() float64 }); ok {
					g.reportSpecFraction(gen, spec.name, pr.Progress())
				}
				go func() {
					timer := time.NewTimer(time.Millisecond)
					defer timer.Stop()
					select {
					case <-timer.C:
						g.m.postWithCleanup(closeStepper, stepFn)
					case <-loadCtx.Done():
						g.m.postWithCleanup(closeStepper, func() { closeStepper() })
					}
				}()
				return
			}
			s := stepper
			stepper = nil
			val, err := s.Result()
			if err != nil {
				if c, ok := s.(interface{ Close() error }); ok {
					_ = c.Close()
				}
				g.failLoad(gen, fmt.Errorf("assets: custom %q: %w", spec.name, err))
				return
			}
			if !g.isActive(gen) {
				if spec.release != nil && val != nil {
					spec.release(val)
				}
				return
			}
			g.custom[spec.name] = customEntry{value: val, release: spec.release}
			g.rawBytes[spec.name] = dataLen
			g.m.trackCustomMemory(g, spec, val, dataLen, 0, false)
			g.completeItem(gen, spec.name)
		}

		g.m.postWithCleanup(nil, stepFn)
	}()
}

func (g *Group) startCustom(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), spec assetSpec) {
	go func() {
		data, err := g.readSpecBytes(loadCtx, gen, readFn, spec.name, spec.uri, 0)
		if err != nil {
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.failLoad(gen, fmt.Errorf("assets: custom %q: read %q: %w", spec.name, spec.uri, err))
			})
			return
		}
		var val any = data
		var sizedBytes int64
		if spec.sizedLoader != nil {
			val, sizedBytes, err = spec.sizedLoader(loadCtx, data)
		} else if spec.loader != nil {
			val, err = spec.loader(loadCtx, data)
		}
		if err != nil {
			g.m.postWithCleanup(nil, func() {
				if !g.isActive(gen) {
					return
				}
				g.failLoad(gen, fmt.Errorf("assets: custom %q: %w", spec.name, err))
			})
			return
		}
		var release func()
		if spec.release != nil && val != nil {
			v := val
			release = func() { spec.release(v) }
		}
		dataLen := int64(len(data))
		g.m.postWithCleanup(release, func() {
			if !g.isActive(gen) {
				if release != nil {
					release()
				}
				return
			}
			g.custom[spec.name] = customEntry{value: val, release: spec.release}
			g.rawBytes[spec.name] = dataLen
			g.m.trackCustomMemory(g, spec, val, dataLen, sizedBytes, spec.sizedLoader != nil)
			g.completeItem(gen, spec.name)
		})
	}()
}

func (g *Group) isActive(gen uint64) bool {
	return !g.m.isDisposed() && g.state == stateLoading && g.gen == gen
}

func (g *Group) completeItem(gen uint64, name string) {
	if !g.isActive(gen) {
		return
	}
	if !g.loadedSpecs[name] {
		g.loadedSpecs[name] = true
		g.loaded++
	}
	delete(g.specProgress, name)
	delete(g.specFrac, name)
	total := g.totalSig.GetUntracked()
	if err := g.m.checkBudget(g); err != nil {
		g.failLoad(gen, err)
		return
	}
	if g.loaded >= total {
		g.state = stateLoaded
		if dur := g.m.nowTime().Sub(g.loadStart); dur > 0 {
			g.loadDuration = dur
		} else {
			g.loadDuration = 0
		}
		startuptime.MarkFirstGroup(g.name, g.loadDuration)
		if g.loadCancel != nil {
			g.loadCancel()
			g.loadCancel = nil
		}
		waiters := g.waiters
		g.waiters = nil
		g.bytesLoaded = g.bytesTotal
		bumpRev := g.localeReloadPending
		g.localeReloadPending = false
		g.m.cx.Batch(func() {
			g.loadedSig.Set(total)
			g.bytesLoadedSig.Set(g.bytesTotal)
			g.progressSig.Set(1)
			g.loadingSig.Set(false)
			g.doneSig.Set(true)
			g.errSig.Set(nil)
			if bumpRev {
				g.m.revision.Set(g.m.revision.GetUntracked() + 1)
			}
		})
		for _, fn := range waiters {
			if g.m.isDisposed() {
				break
			}
			fn(nil)
		}
		return
	}
	bytesLoaded, progress := g.computeProgress(true)
	g.bytesLoaded = bytesLoaded
	g.m.cx.Batch(func() {
		g.loadedSig.Set(g.loaded)
		g.bytesLoadedSig.Set(bytesLoaded)
		g.progressSig.Set(progress)
	})
	if g.scene != nil {
		g.scene.onItemComplete(gen)
	}
}

func (g *Group) failLoad(gen uint64, err error) {
	if !g.isActive(gen) {
		return
	}
	g.gen++
	if g.loadCancel != nil {
		g.loadCancel()
		g.loadCancel = nil
	}
	waiters := g.waiters
	g.waiters = nil
	g.unpinRemote()
	g.specProgress = nil
	g.specFrac = nil
	g.loadDuration = 0
	g.subpkgWeight = 0
	g.localeReloadPending = false

	var budgetErr *MemoryBudgetError
	if errors.As(err, &budgetErr) {
		g.m.releaseGroupMemory(g.name)
		g.releaseLoadedValues()
		g.stripGeneratedSpecs()
		g.loadedSpecs = nil
		g.loaded = 0
		g.bytesLoaded = 0
		g.state = stateFailed
		g.m.cx.Batch(func() {
			g.loadedSig.Set(0)
			g.totalSig.Set(len(g.specs))
			g.bytesLoadedSig.Set(0)
			g.progressSig.Set(0)
			g.loadingSig.Set(false)
			g.doneSig.Set(false)
			g.errSig.Set(err)
		})
	} else {
		// Keep already-loaded items so retrying via Load only fetches missing ones.
		bytesLoaded, progress := g.computeProgress(false)
		g.bytesLoaded = bytesLoaded
		g.state = stateFailed
		g.m.cx.Batch(func() {
			g.loadedSig.Set(g.loaded)
			g.bytesLoadedSig.Set(bytesLoaded)
			g.progressSig.Set(progress)
			g.loadingSig.Set(false)
			g.doneSig.Set(false)
			g.errSig.Set(err)
		})
	}
	for _, fn := range waiters {
		if g.m.isDisposed() {
			break
		}
		fn(err)
	}
}

// Reset drops the group's asset specs and loaded resources, cancels any in-flight load, and leaves the group idle so a new asset set (such as a freshly mounted DLC pack) can be registered into it. It also unmounts the group's file system, releasing a pack DLCManager.FetchGroup mounted. Concurrent mounts of the same group must be serialized by the caller.
func (g *Group) Reset() {
	if g == nil {
		return
	}
	g.releaseResources(!g.m.isDisposed())
	g.specs = nil
	g.index = make(map[string]int)
	g.releaseOwnedFS()
	g.fs = nil
	if !g.m.isDisposed() {
		g.m.cx.Batch(func() { g.totalSig.Set(0) })
	}
}

// Release closes every loaded *audio.Sound in the group (ignoring already-closed sounds), invokes custom release hooks, drops all atlas, image and byte references for GC, cancels any in-flight load, and resets progress to 0 so the group can be loaded again later. It keeps the group's specs and mounted file system, so a DLC pack stays mounted for the next Load.
//
// Keeping decoded atlas images pinned outside NSGo's 64-source canvas cache
// waits on nsgo-dev/nsgo#1127.
func (g *Group) Release() {
	g.releaseResources(!g.m.isDisposed())
}

func (g *Group) releaseResources(updateSignals bool) {
	g.m.releaseGroupMemory(g.name)
	g.gen++
	if g.loadCancel != nil {
		g.loadCancel()
		g.loadCancel = nil
	}
	g.waiters = nil
	g.unpinRemote()
	g.releaseLoadedValues()
	g.stripGeneratedSpecs()
	g.loadedSpecs = nil
	g.expectedBytes = nil
	g.specWeight = nil
	g.specProgress = nil
	g.specFrac = nil
	g.totalWeight = 0
	g.bytesLoaded = 0
	g.bytesTotal = 0
	g.state = stateIdle
	g.loaded = 0
	g.loadDuration = 0
	g.subpkgWeight = 0
	g.localeReloadPending = false
	if updateSignals {
		g.m.cx.Batch(func() {
			g.loadedSig.Set(0)
			g.totalSig.Set(len(g.specs))
			g.bytesLoadedSig.Set(0)
			g.bytesTotalSig.Set(0)
			g.progressSig.Set(0)
			g.loadingSig.Set(false)
			g.doneSig.Set(false)
			g.errSig.Set(nil)
		})
	}
}

func (g *Group) releaseLoadedValues() {
	for _, s := range g.sounds {
		if s != nil {
			s.Close()
		}
	}
	for _, retired := range g.retiredSounds {
		for _, s := range retired {
			s.Close()
		}
	}
	g.retiredSounds = nil
	for _, c := range g.custom {
		if c.release != nil && c.value != nil {
			c.release(c.value)
		}
	}
	g.atlases = nil
	g.atlasURIs = nil
	g.sounds = nil
	g.soundReloadGen = nil
	g.images = nil
	g.bytes = nil
	for _, h := range g.handles {
		h.Release()
	}
	g.handles = nil
	g.custom = nil
	if g.scene != nil {
		g.scene.releaseAll()
	}
	if g.resource != nil {
		g.resource.releaseAll()
	}
	g.rawBytes = nil
}

func (g *Group) stripGeneratedSpecs() {
	if len(g.specs) == 0 {
		return
	}
	kept := g.specs[:0]
	for _, spec := range g.specs {
		if !spec.generated {
			kept = append(kept, spec)
		}
	}
	// Zero trailing slots so GC can reclaim dropped specs.
	for i := len(kept); i < len(g.specs); i++ {
		g.specs[i] = assetSpec{}
	}
	g.specs = kept
	g.index = make(map[string]int, len(g.specs))
	for i, spec := range g.specs {
		g.index[spec.name] = i
	}
}
