// Package assets is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package assets loads a game's atlases, sounds, images and custom data
// asynchronously without blocking display frames, organizes them into named
// per-scene groups with reactive progress, releases them when a scene ends,
// and provides a loading screen component.
//
// Asset files are read and parsed off the engine goroutine and delivered back
// through core.Scope.Post so animations and game loops keep ticking while
// assets load. Manager and Group methods are called on the engine's goroutine,
// as core and audio services are.
//
// Keeping decoded atlas images pinned outside NSGo's 64-source canvas cache
// waits on nsgo-dev/nsgo#1127; today, image assets are warmed through
// core.Scope's image loader and dropped for GC when their group is released.
package assets

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// CustomLoader parses raw asset bytes off the engine goroutine into a domain
// value such as a tilemap, bitmap font or JSON table.
type CustomLoader func(ctx context.Context, data []byte) (any, error)

// Stepper advances an incremental asset parse or transcode for up to budget
// per step so single-threaded targets such as js/wasm keep painting while
// loading (for example, ktx2.Transcoder or render3d.KTX2Loader). Step returns
// true once the work has finished or failed, after which Result returns the
// loaded value and any error.
//
// A Stepper may optionally also implement Progress() float64 (returning a
// fraction in [0, 1]) to update Group.Progress smoothly while stepping, and
// Close() error to release partial state if loading is cancelled.
type Stepper interface {
	Step(budget time.Duration) bool
	Result() (any, error)
}

// SteppedLoader constructs an incremental Stepper from the raw bytes read for
// an asset URI. It is called on the engine goroutine so loaders that create GPU
// resources (such as render3d.StartLoadKTX2) can run safely without extra
// synchronization.
type SteppedLoader func(ctx context.Context, data []byte) (Stepper, error)

// DefaultStepBudget is the per-step time budget Group.AddStepped gives each
// incremental loader before yielding back to the event loop.
const DefaultStepBudget = 4 * time.Millisecond

// customSizedLoader parses raw asset bytes and returns the decoded value and its memory size in bytes.
type customSizedLoader func(ctx context.Context, data []byte) (value any, bytes int64, err error)

// Option configures a Manager created by NewManager.
type Option func(*Manager)

// WithReadAsset sets how Manager reads raw bytes for asset URIs off the engine
// goroutine.
func WithReadAsset(fn func(ctx context.Context, uri string) ([]byte, error)) Option {
	return func(m *Manager) { m.ReadAsset = fn }
}

// WithFS sets the file system that the default ReadAsset reads "asset:" URIs
// from, such as an embed.FS or os.DirFS, overriding the app's resources.
func WithFS(fsys fs.FS) Option {
	return func(m *Manager) { m.fs = fsys }
}

// WithOverlay layers fsys ahead of the manager's base asset source (remote,
// ReadAsset, WithFS, or core.Scope.ReadAsset). When a requested asset is not
// present in fsys, Manager falls through to the base source.
func WithOverlay(fsys fs.FS) Option {
	return func(m *Manager) { m.overlay = fsys }
}

// WithSizes provides expected byte sizes keyed by asset URI (such as the Sizes
// map written by `game assets` / `pkg/tooling/manifest`). Group.Progress weights
// sized items by their expected byte size and falls back to item counts for
// items without a size, and Group.BytesLoaded / Group.BytesTotal expose byte
// counts reactively for custom loading views.
func WithSizes(sizes map[string]int64) Option {
	return func(m *Manager) {
		if len(sizes) == 0 {
			return
		}
		if m.sizes == nil {
			m.sizes = make(map[string]int64, len(sizes))
		}
		for uri, sz := range sizes {
			if sz < 0 {
				continue
			}
			m.sizes[normalizeURI(uri)] = sz
		}
	}
}

// WithRetry configures per-item retries with exponential backoff for transient
// network errors during group loads. Passing retries <= 0 disables per-item
// retries; backoff <= 0 uses DefaultItemRetryBackoff. When WithRetry is not
// passed, Manager uses DefaultItemRetries and DefaultItemRetryBackoff.
func WithRetry(retries int, backoff time.Duration) Option {
	return func(m *Manager) {
		if retries < 0 {
			retries = 0
		}
		if backoff <= 0 {
			backoff = DefaultItemRetryBackoff
		}
		m.itemRetries = retries
		m.itemRetryBackoff = backoff
	}
}

// WithStepBudget sets the per-step time budget passed to Stepper.Step for
// assets registered with Group.AddStepped. Passing budget <= 0 passes 0 to
// Step (one work chunk per step). When WithStepBudget is not passed, Manager
// uses DefaultStepBudget.
func WithStepBudget(budget time.Duration) Option {
	return func(m *Manager) {
		if budget < 0 {
			budget = 0
		}
		m.stepBudget = budget
		m.hasStepBudget = true
	}
}

// WithOnReloadError sets the callback invoked on the engine goroutine when a reload fails after Reload, ReloadAsset, or ReloadGroup has returned, so the failure could not be in their error: a sound's asynchronous audio.LoadSound decode. group and name identify the asset (for a scene's sound, name is the path the scene names it by), and the previous asset stays in place.
func WithOnReloadError(fn func(group, name string, err error)) Option {
	return func(m *Manager) { m.onReloadError = fn }
}

// Manager loads game assets asynchronously under a scope, groups them by scene
// with reactive progress, and releases them when a group or the scope ends.
//
// ReadAsset may be replaced before loading starts; when nil, Manager reads
// "asset:" URIs from the FS given to WithFS, or from the app's resources
// through core.Scope.ReadAsset (the same resources/ files images and sounds
// resolve on every target, fetched on demand on the web).
type Manager struct {
	budgetTotal int64
	budgetGroup int64
	// ReadAsset reads raw bytes for uri off the engine goroutine. When nil,
	// Manager falls back to WithFS or the app's resources via core.Scope.ReadAsset.
	ReadAsset func(ctx context.Context, uri string) ([]byte, error)

	cx               *core.Scope
	fs               fs.FS
	overlay          fs.FS
	remote           RemoteLoader
	subpackages      *subpackageLoader
	localeCatalog    LocaleCatalog
	localeResolve    func(string) (string, bool)
	stopLocale       func()
	sizes            map[string]int64
	atlasScaleFn     func() float32
	itemRetries      int
	itemRetryBackoff time.Duration
	stepBudget       time.Duration
	hasStepBudget    bool
	ctx              context.Context
	cancel           context.CancelFunc
	now              func() time.Time

	groups     map[string]*Group
	groupOrder []string
	// labels maps each label of the groups manifests LoadGroupsFile registered to its groups, in manifest order.
	labels map[string][]*Group
	cache  assetCache
	memory memoryState

	// revision counts the Reload calls that replaced an asset; Revision reads it.
	revision *core.Signal[int]
	// onReloadError receives reload failures that happen after Reload, ReloadAsset, or ReloadGroup returned; WithOnReloadError sets it.
	onReloadError func(group, name string, err error)

	// mu protects disposed and pending across worker goroutines and the engine
	// goroutine so late completions never leak resources if cx is disposed
	// between a worker finishing and core.Scope.Post running.
	mu       sync.Mutex
	disposed bool
	pending  map[*pendingResource]struct{}
}

type pendingResource struct {
	close func()
}

// NewManager returns an asset manager owned by cx. When cx is disposed, any
// in-flight loads are cancelled, late completions release their resources
// instead of calling callbacks, and every loaded group is released.
func NewManager(cx *core.Scope, opts ...Option) *Manager {
	ctx, cancel := context.WithCancel(cx.Context())
	m := &Manager{
		cx:               cx,
		itemRetries:      DefaultItemRetries,
		itemRetryBackoff: DefaultItemRetryBackoff,
		ctx:              ctx,
		cancel:           cancel,
		groups:           map[string]*Group{},
		pending:          map[*pendingResource]struct{}{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	cx.Run(func() {
		m.revision = core.NewSignal(cx, 0)
		if m.localeCatalog != nil {
			m.stopLocale = m.localeCatalog.OnReload(func(groups []string, _ string) {
				m.reloadLocaleGroups(groups)
			})
		}
		cx.Cleanup(m.dispose)
	})
	return m
}

// Context returns a context that is cancelled when the Manager's scope is
// disposed.
func (m *Manager) Context() context.Context {
	if m == nil {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	return m.ctx
}

// Post schedules fn to run on the engine goroutine under the Manager's scope.
// If the Manager is already disposed, or is disposed before fn runs, onDisposed
// (when non-nil) is invoked instead so callers can release resources without
// leaking.
func (m *Manager) Post(fn func(), onDisposed func()) {
	if m == nil {
		if onDisposed != nil {
			onDisposed()
		}
		return
	}
	if fn == nil {
		fn = func() {}
	}
	m.postWithCleanup(onDisposed, fn)
}

func (m *Manager) nowTime() time.Time {
	if m != nil && m.now != nil {
		return m.now()
	}
	return time.Now()
}

// Group returns the named asset group, creating it under the manager's scope
// if it does not yet exist.
func (m *Manager) Group(name string) *Group {
	if g, ok := m.groups[name]; ok {
		return g
	}
	g := newGroup(m, name)
	m.groups[name] = g
	m.groupOrder = append(m.groupOrder, name)
	return g
}

// LoadGroup starts loading the named group asynchronously and calls onDone on
// the engine goroutine when loading finishes. Calling LoadGroup on a group that
// is already loaded calls onDone(nil) immediately; calling it while the group
// is loading attaches onDone to the in-flight load. An empty group completes
// immediately with progress 1.
func (m *Manager) LoadGroup(name string, onDone func(error)) {
	m.Group(name).Load(onDone)
}

// SetBudget sets the total and per-group decoded asset memory budgets in bytes.
// A non-positive value disables the corresponding limit. Groups that would
// exceed either limit fail their load with *MemoryBudgetError.
func (m *Manager) SetBudget(total, perGroup int64) {
	if m == nil {
		return
	}
	if total < 0 {
		total = 0
	}
	if perGroup < 0 {
		perGroup = 0
	}
	m.budgetTotal, m.budgetGroup = total, perGroup
}

// Budget returns the configured total and per-group limits in bytes.
func (m *Manager) Budget() (total, perGroup int64) {
	if m == nil {
		return 0, 0
	}
	return m.budgetTotal, m.budgetGroup
}

// Over reports whether the currently loaded groups exceed a configured budget.
func (m *Manager) Over() bool {
	if m == nil {
		return false
	}
	var total int64
	for _, name := range m.groupOrder {
		if g := m.groups[name]; g != nil {
			bytes := g.Stats().Bytes
			total += bytes
			if m.budgetGroup > 0 && bytes > m.budgetGroup {
				return true
			}
		}
	}
	return m.budgetTotal > 0 && total > m.budgetTotal
}

// MemoryPressure releases loaded groups marked evictable until the manager is
// within its configured budget. It returns the number of groups released.
func (m *Manager) MemoryPressure() int {
	if m == nil || !m.Over() {
		return 0
	}
	released := 0
	for _, name := range m.groupOrder {
		g := m.groups[name]
		if g == nil || !g.evictable || g.state != stateLoaded {
			continue
		}
		g.Release()
		released++
		if !m.Over() {
			break
		}
	}
	return released
}

// ReleaseGroup releases every loaded asset in the named group: closes every
// loaded *audio.Sound, invokes custom release hooks, drops atlas, image and
// byte references for GC, cancels any in-flight load for the group, and resets
// progress to 0 so the group can be loaded again later.
//
// Keeping decoded atlas images pinned outside NSGo's 64-source canvas cache
// waits on nsgo-dev/nsgo#1127.
func (m *Manager) ReleaseGroup(name string) {
	if g, ok := m.groups[name]; ok {
		g.Release()
	}
}

// ReleaseAll releases every group registered on the manager.
func (m *Manager) ReleaseAll() {
	for _, name := range m.groupOrder {
		if g, ok := m.groups[name]; ok {
			g.Release()
		}
	}
}

// Atlas returns the loaded atlas named name from the most recently registered
// group that holds it.
func (m *Manager) Atlas(name string) (*sprite.Atlas, bool) {
	for i := len(m.groupOrder) - 1; i >= 0; i-- {
		if g, ok := m.groups[m.groupOrder[i]]; ok {
			if a, found := g.Atlas(name); found {
				return a, true
			}
		}
	}
	return nil, false
}

// Sound returns the loaded sound named name from the most recently registered
// group that holds it.
func (m *Manager) Sound(name string) (*audio.Sound, bool) {
	for i := len(m.groupOrder) - 1; i >= 0; i-- {
		if g, ok := m.groups[m.groupOrder[i]]; ok {
			if s, found := g.Sound(name); found {
				return s, true
			}
		}
	}
	return nil, false
}

// Image returns the loaded image source named name from the most recently
// registered group that holds it.
func (m *Manager) Image(name string) (core.ImageSource, bool) {
	for i := len(m.groupOrder) - 1; i >= 0; i-- {
		if g, ok := m.groups[m.groupOrder[i]]; ok {
			if img, found := g.Image(name); found {
				return img, true
			}
		}
	}
	return core.ImageSource{}, false
}

// Bytes returns the loaded raw bytes named name from the most recently
// registered group that holds it.
func (m *Manager) Bytes(name string) ([]byte, bool) {
	for i := len(m.groupOrder) - 1; i >= 0; i-- {
		if g, ok := m.groups[m.groupOrder[i]]; ok {
			if b, found := g.Bytes(name); found {
				return b, true
			}
		}
	}
	return nil, false
}

// Scene returns the loaded built scene named name from the most recently
// registered group that holds it.
func (m *Manager) Scene(name string) (*sceneformat.BuiltScene, bool) {
	for i := len(m.groupOrder) - 1; i >= 0; i-- {
		if g, ok := m.groups[m.groupOrder[i]]; ok {
			if sc, found := g.Scene(name); found {
				return sc, true
			}
		}
	}
	return nil, false
}

// Get returns the loaded asset named name (custom, scene, atlas, sound, image
// or raw bytes) from the most recently registered group that holds it.
func (m *Manager) Get(name string) (any, bool) {
	for i := len(m.groupOrder) - 1; i >= 0; i-- {
		if g, ok := m.groups[m.groupOrder[i]]; ok {
			if v, found := g.Get(name); found {
				return v, true
			}
		}
	}
	return nil, false
}

// LoadBytes reads uri off the engine goroutine and calls done on the engine
// goroutine with its bytes or error. Nothing runs if the manager's scope is
// disposed before completion.
func (m *Manager) LoadBytes(uri string, done func([]byte, error)) {
	m.loadBytes(m.ctx, uri, done)
}

func (m *Manager) loadBytes(ctx context.Context, uri string, done func([]byte, error)) {
	if m.isDisposed() {
		return
	}
	uri = m.resolveURI(uri)
	readFn := m.readAssetFunc()
	go func() {
		data, err := readFn(ctx, uri)
		if err != nil {
			err = fmt.Errorf("assets: read %q: %w", uri, err)
		}
		m.postWithCleanup(nil, func() {
			if done != nil {
				done(data, err)
			}
		})
	}()
}

// LoadAtlas reads jsonURI and parses it with sprite.LoadAtlas off the engine
// goroutine, and prefetches img through core.Scope.PrefetchImage when img names
// a URI without inline Data or Pixels (in nsgotest, register the URI in
// App.ImageSizes). It calls done on the engine goroutine once ready.
func (m *Manager) LoadAtlas(jsonURI string, img core.ImageSource, done func(*sprite.Atlas, error)) {
	m.loadAtlas(m.ctx, jsonURI, img, done)
}

func (m *Manager) loadAtlas(ctx context.Context, jsonURI string, img core.ImageSource, done func(*sprite.Atlas, error)) {
	if m.isDisposed() {
		return
	}
	jsonURI = m.resolveURI(jsonURI)
	img = m.resolveImageSource(img)
	readFn := m.readAssetFunc()
	ratio := core.Untracked(m.cx, func() float32 { return m.cx.Env().PixelRatio() })
	atlasScale := m.effectiveAtlasScale()
	if variantJSON, variantImg, ok := resolveScaledAtlas(jsonURI, img, atlasScale); ok {
		go func() {
			chosenJSON := variantJSON
			chosenImg := variantImg
			data, err := readFn(ctx, variantJSON)
			if err != nil {
				if ctx.Err() == nil && isNotFoundError(err) {
					chosenJSON = jsonURI
					chosenImg = img
					data, err = readFn(ctx, jsonURI)
				}
				if err != nil {
					m.postWithCleanup(nil, func() {
						if done != nil {
							done(nil, fmt.Errorf("assets: read %q: %w", chosenJSON, err))
						}
					})
					return
				}
			}
			resolvedImg := chosenImg
			remoteImgURI, _, remoteImg := m.resolveRemoteImageURI(chosenImg, ratio)
			if remoteImg {
				imgData, err := m.remote.Fetch(ctx, remoteImgURI, nil)
				if err != nil {
					m.postWithCleanup(nil, func() {
						if done != nil {
							done(nil, fmt.Errorf("assets: atlas %q: read image %q: %w", chosenJSON, remoteImgURI, err))
						}
					})
					return
				}
				resolvedImg.Data = imgData
			}
			atlas, err := sprite.LoadAtlas(resolvedImg, data)
			if err != nil {
				m.postWithCleanup(nil, func() {
					if done != nil {
						done(nil, loaderr.WithFile(err, chosenJSON))
					}
				})
				return
			}
			m.postWithCleanup(nil, func() {
				if !remoteImg && needsPrefetch(chosenImg) {
					m.cx.Run(func() {
						m.cx.PrefetchImage(chosenImg, func(ok bool) {
							if m.isDisposed() {
								return
							}
							if !ok {
								m.explainDecodeFailure(ctx, readFn, chosenImg.Data, imageSourceURI(chosenImg, ratio), func(lfsErr error) {
									if done == nil {
										return
									}
									if lfsErr != nil {
										done(nil, fmt.Errorf("assets: atlas %q: %w", chosenJSON, lfsErr))
										return
									}
									done(nil, fmt.Errorf("assets: atlas %q: failed to prefetch image %q", chosenJSON, chosenImg.URI))
								})
								return
							}
							if done != nil {
								done(atlas, nil)
							}
						})
					})
					return
				}
				if done != nil {
					done(atlas, nil)
				}
			})
		}()
		return
	}
	remoteImgURI, _, remoteImg := m.resolveRemoteImageURI(img, ratio)
	prefetch := needsPrefetch(img) && !remoteImg

	var (
		parsed   *sprite.Atlas
		parsedOK bool
		imgOK    = !prefetch
		finished bool
	)
	deliver := func(err error) {
		if finished || m.isDisposed() {
			return
		}
		if err != nil {
			finished = true
			if done != nil {
				done(nil, err)
			}
			return
		}
		if parsedOK && imgOK {
			finished = true
			if done != nil {
				done(parsed, nil)
			}
		}
	}

	if prefetch {
		m.cx.Run(func() {
			m.cx.PrefetchImage(img, func(ok bool) {
				if !ok {
					m.explainDecodeFailure(ctx, readFn, img.Data, imageSourceURI(img, ratio), func(lfsErr error) {
						if lfsErr != nil {
							deliver(fmt.Errorf("assets: atlas %q: %w", jsonURI, lfsErr))
							return
						}
						deliver(fmt.Errorf("assets: atlas %q: failed to prefetch image %q", jsonURI, img.URI))
					})
					return
				}
				imgOK = true
				deliver(nil)
			})
		})
	}

	go func() {
		resolvedImg := img
		if remoteImg {
			imgData, err := m.remote.Fetch(ctx, remoteImgURI, nil)
			if err != nil {
				m.postWithCleanup(nil, func() {
					deliver(fmt.Errorf("assets: atlas %q: read image %q: %w", jsonURI, remoteImgURI, err))
				})
				return
			}
			resolvedImg.Data = imgData
		}
		data, err := readFn(ctx, jsonURI)
		if err != nil {
			m.postWithCleanup(nil, func() {
				deliver(fmt.Errorf("assets: read %q: %w", jsonURI, err))
			})
			return
		}
		atlas, err := sprite.LoadAtlas(resolvedImg, data)
		if err != nil {
			m.postWithCleanup(nil, func() {
				deliver(loaderr.WithFile(err, jsonURI))
			})
			return
		}
		m.postWithCleanup(nil, func() {
			parsed = atlas
			parsedOK = true
			deliver(nil)
		})
	}()
}

// LoadSound loads src through audio.LoadSound under the manager's scope and
// calls done on the engine goroutine. If the scope is disposed before loading
// completes, any loaded sound is closed and done is not called.
func (m *Manager) LoadSound(src audio.Source, done func(*audio.Sound, error)) {
	if m.isDisposed() {
		return
	}
	src = m.resolveSoundSource(src)
	if len(src.Data) == 0 && src.URI != "" && m.remote != nil {
		if err := m.remote.InitErr(); err != nil {
			m.postWithCleanup(nil, func() {
				if done != nil {
					done(nil, err)
				}
			})
			return
		}
		if m.remote.Has(src.URI) {
			ctx := m.ctx
			uri := src.URI
			go func() {
				data, err := m.remote.Fetch(ctx, uri, nil)
				if err != nil {
					m.postWithCleanup(nil, func() {
						if done != nil {
							done(nil, fmt.Errorf("assets: read %q: %w", uri, err))
						}
					})
					return
				}
				m.postWithCleanup(nil, func() {
					m.loadSoundLocal(audio.Source{Data: data}, uri, done)
				})
			}()
			return
		}
	}
	m.loadSoundLocal(src, src.URI, done)
}

// loadSoundLocal decodes src, whose file is uri, through audio.LoadSound.
func (m *Manager) loadSoundLocal(src audio.Source, uri string, done func(*audio.Sound, error)) {
	m.cx.Run(func() {
		audio.LoadSound(m.cx, src, func(s *audio.Sound, err error) {
			if m.isDisposed() {
				if s != nil {
					s.Close()
				}
				return
			}
			if err != nil && done != nil {
				if s != nil {
					s.Close()
				}
				m.explainDecodeFailure(m.ctx, m.readAssetFunc(), src.Data, uri, func(lfsErr error) {
					if lfsErr != nil {
						err = lfsErr
					}
					done(nil, err)
				})
				return
			}
			if done != nil {
				done(s, err)
			} else if s != nil {
				s.Close()
			}
		})
	})
}

// LoadCustom reads uri and parses it with load off the engine goroutine, then
// calls done on the engine goroutine. If the manager's scope is disposed before
// done runs (or done is nil), closeFn is called on the loaded value so nothing
// leaks.
func (m *Manager) LoadCustom(uri string, load CustomLoader, closeFn func(any), done func(any, error)) {
	m.loadCustom(m.ctx, uri, load, closeFn, done)
}

func (m *Manager) loadCustom(ctx context.Context, uri string, load CustomLoader, closeFn func(any), done func(any, error)) {
	if m.isDisposed() {
		return
	}
	uri = m.resolveURI(uri)
	readFn := m.readAssetFunc()
	go func() {
		data, err := readFn(ctx, uri)
		if err != nil {
			m.postWithCleanup(nil, func() {
				if done != nil {
					done(nil, fmt.Errorf("assets: read %q: %w", uri, err))
				}
			})
			return
		}
		var val any = data
		if load != nil {
			val, err = load(ctx, data)
			if err != nil {
				m.postWithCleanup(nil, func() {
					if done != nil {
						done(nil, fmt.Errorf("assets: custom %q: %w", uri, err))
					}
				})
				return
			}
		}
		var release func()
		if closeFn != nil && val != nil {
			v := val
			release = func() { closeFn(v) }
		}
		m.postWithCleanup(release, func() {
			if done != nil {
				done(val, nil)
				return
			}
			if release != nil {
				release()
			}
		})
	}()
}

func (m *Manager) dispose() {
	m.mu.Lock()
	if m.disposed {
		m.mu.Unlock()
		return
	}
	m.disposed = true
	pending := m.pending
	m.pending = nil
	m.mu.Unlock()

	m.cancel()
	if m.stopLocale != nil {
		m.stopLocale()
		m.stopLocale = nil
	}
	for _, name := range m.groupOrder {
		if g, ok := m.groups[name]; ok {
			g.releaseResources(false)
			g.releaseOwnedFS()
		}
	}
	m.cache.dispose()
	for p := range pending {
		if p.close != nil {
			p.close()
		}
	}
	if m.remote != nil {
		m.remote.Flush()
	}
}

func (m *Manager) isDisposed() bool {
	m.mu.Lock()
	d := m.disposed
	m.mu.Unlock()
	return d
}

// postWithCleanup delivers deliver on the engine goroutine under m.cx. If m is
// disposed before deliver runs, release is called once instead of deliver.
func (m *Manager) postWithCleanup(release func(), deliver func()) {
	var pr *pendingResource
	m.mu.Lock()
	if m.disposed {
		m.mu.Unlock()
		if release != nil {
			release()
		}
		return
	}
	if release != nil {
		pr = &pendingResource{close: release}
		m.pending[pr] = struct{}{}
	}
	m.mu.Unlock()

	m.cx.Post(func() {
		m.mu.Lock()
		if pr != nil {
			if _, ok := m.pending[pr]; !ok {
				m.mu.Unlock()
				return
			}
			delete(m.pending, pr)
		}
		disposed := m.disposed
		m.mu.Unlock()

		if disposed {
			if release != nil {
				release()
			}
			return
		}
		deliver()
	})
}

func (m *Manager) readAssetFunc() func(context.Context, string) ([]byte, error) {
	var localRead func(context.Context, string) ([]byte, error)
	switch {
	case m.ReadAsset != nil:
		localRead = m.ReadAsset
	case m.fs != nil:
		fsys := m.fs
		localRead = func(ctx context.Context, uri string) ([]byte, error) {
			return fsReadAsset(fsys, ctx, uri)
		}
	default:
		localRead = func(ctx context.Context, uri string) ([]byte, error) {
			return m.defaultReadAsset(ctx, uri)
		}
	}
	baseRead := localRead
	if m.remote != nil {
		remote := m.remote
		baseRead = func(ctx context.Context, uri string) ([]byte, error) {
			if err := remote.InitErr(); err != nil {
				return nil, err
			}
			if remote.Has(uri) {
				return remote.Fetch(ctx, uri, nil)
			}
			return localRead(ctx, uri)
		}
	}
	if m.overlay == nil {
		return baseRead
	}
	overlay := m.overlay
	return func(ctx context.Context, uri string) ([]byte, error) {
		if data, ok, err := readOverlayURI(overlay, ctx, uri); err != nil {
			return nil, err
		} else if ok {
			return data, nil
		}
		return baseRead(ctx, uri)
	}
}

func (m *Manager) defaultReadAsset(ctx context.Context, uri string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.HasPrefix(uri, "asset:") {
		return m.readScopeAsset(ctx, uri)
	}
	if p, ok := strings.CutPrefix(uri, "file://"); ok {
		return os.ReadFile(filepath.FromSlash(p))
	}
	return os.ReadFile(uri)
}

// readScopeAsset reads an "asset:" URI from the app's resources through
// core.Scope.ReadAsset, honouring ctx and m.ctx cancellation by disposing the
// temporary child scope so in-flight platform reads (such as browser fetch)
// abort promptly.
func (m *Manager) readScopeAsset(ctx context.Context, uri string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := m.ctx.Err(); err != nil {
		return nil, err
	}
	if m.isDisposed() {
		return nil, context.Canceled
	}
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	var (
		mu       sync.Mutex
		child    *core.Scope
		canceled bool
	)
	m.cx.Post(func() {
		mu.Lock()
		if canceled || m.isDisposed() || ctx.Err() != nil {
			mu.Unlock()
			return
		}
		var sub *core.Scope
		m.cx.Run(func() {
			sub = m.cx.Child()
		})
		child = sub
		mu.Unlock()
		sub.Run(func() {
			sub.ReadAsset(uri, func(data []byte, err error) {
				sub.Dispose()
				ch <- result{data: data, err: err}
			})
		})
	})
	select {
	case r := <-ch:
		return r.data, r.err
	case <-ctx.Done():
		mu.Lock()
		canceled = true
		sub := child
		mu.Unlock()
		if sub != nil {
			m.cx.Post(func() {
				if !sub.Disposed() {
					sub.Dispose()
				}
			})
		}
		return nil, ctx.Err()
	case <-m.ctx.Done():
		return nil, m.ctx.Err()
	}
}

func fsReadAsset(fsys fs.FS, ctx context.Context, uri string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rel, ok := strings.CutPrefix(uri, "asset:"); ok {
		rel = strings.TrimPrefix(rel, "/")
		return fs.ReadFile(fsys, rel)
	}
	if strings.HasPrefix(uri, "file://") {
		// A mounted pack may only read its own files; file:// is about the host.
		return nil, fmt.Errorf("assets: file:// URI %q is not allowed from a mounted pack", uri)
	}
	return fs.ReadFile(fsys, strings.TrimPrefix(uri, "/"))
}

func (m *Manager) expectedURIBytes(uri string) (int64, bool) {
	if m == nil || uri == "" {
		return 0, false
	}
	norm := normalizeURI(uri)
	if len(m.sizes) > 0 {
		if sz, ok := m.sizes[norm]; ok {
			return sz, true
		}
	}
	if m.remote != nil {
		if sz, _, ok := m.remote.Entry(norm); ok {
			return sz, true
		}
	}
	return 0, false
}

func needsPrefetch(img core.ImageSource) bool {
	return img.URI != "" && len(img.Data) == 0 && img.Pixels == nil
}

func (m *Manager) checkBudget(g *Group) error {
	if m == nil || g == nil || (m.budgetTotal <= 0 && m.budgetGroup <= 0) {
		return nil
	}
	groupBytes := g.Stats().Bytes
	var totalBytes int64
	for _, name := range m.groupOrder {
		if other := m.groups[name]; other != nil {
			totalBytes += other.Stats().Bytes
		}
	}
	if m.budgetGroup > 0 && groupBytes > m.budgetGroup || m.budgetTotal > 0 && totalBytes > m.budgetTotal {
		return &MemoryBudgetError{Group: g.name, GroupBytes: groupBytes, TotalBytes: totalBytes, GroupBudget: m.budgetGroup, TotalBudget: m.budgetTotal}
	}
	return nil
}
