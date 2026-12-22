package assets

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrManagerDisposed is the error a Handle reports when it was acquired from a Manager whose scope had already been disposed.
var ErrManagerDisposed = errors.New("assets: manager disposed")

type entryState uint8

const (
	entryLoading entryState = iota
	entryLoaded
	entryFailed
	entryClosed
)

// cacheKey identifies one shared asset: its kind, its resolved address, and for custom assets the Go type it parses into, since two parsers of the same file into different types are different assets.
type cacheKey struct {
	kind assetKind
	id   string
	typ  reflect.Type
}

// cacheEntry is one asset in the Manager's cache, shared by every Handle that holds a reference to it. It lives on the engine goroutine.
type cacheEntry struct {
	m      *Manager
	key    cacheKey
	shared bool
	refs   int
	state  entryState
	value  any
	err    error
	close  func(any)
	cancel context.CancelFunc

	waiters []func()

	doneSig *core.Signal[bool]
	errSig  *core.Signal[error]
}

// assetCache holds the Manager's reference-counted assets: shared entries by key, and every live entry, shared or not, so disposal closes them all.
type assetCache struct {
	byKey map[cacheKey]*cacheEntry
	live  map[*cacheEntry]struct{}
}

func (c *assetCache) dispose() {
	live := c.live
	c.byKey = nil
	c.live = nil
	for e := range live {
		e.closeValue()
		if e.cancel != nil {
			e.cancel()
		}
		e.waiters = nil
	}
}

// Handle is one reference to an asset in a Manager's cache. Every Acquire call for the same asset shares a single load and a single loaded value, and the value is closed (a sound's Close, a custom asset's release) once the last handle holding it is released or the Manager's scope is disposed.
//
// Done and Err are backed by core.Signal, so reading them in a reactive computation subscribes to the load finishing. Handle methods run on the engine goroutine, as Manager's do.
type Handle[T any] struct {
	e        *cacheEntry
	released bool
}

// Value returns the loaded asset, or T's zero value while the asset is loading, after it failed, or once the handle is released. Read in a reactive computation, it subscribes to the load finishing.
func (h *Handle[T]) Value() T {
	var zero T
	if !h.Done() {
		return zero
	}
	v, _ := h.e.value.(T)
	return v
}

// Done reports whether the asset loaded without error and the handle still holds it. Read in a reactive computation, it subscribes to updates.
func (h *Handle[T]) Done() bool {
	if h == nil || h.e == nil || h.released {
		return false
	}
	return h.e.doneSig.Get() && h.e.state == entryLoaded
}

// Err returns the error that stopped the asset's load, ErrManagerDisposed for a handle acquired from a disposed Manager, or nil. Read in a reactive computation, it subscribes to updates.
func (h *Handle[T]) Err() error {
	if h == nil || h.released {
		return nil
	}
	if h.e == nil {
		return ErrManagerDisposed
	}
	return h.e.errSig.Get()
}

// Release drops the handle's reference. When it was the last reference, a load still in flight is cancelled, and a loaded value is closed. The handle's done callback never runs after Release. Releasing twice is a no-op.
func (h *Handle[T]) Release() {
	if h == nil || h.released {
		return
	}
	h.released = true
	if h.e != nil {
		h.e.release()
	}
}

// AcquireAtlas returns a handle to the atlas jsonURI describes over img, loading it as LoadAtlas does unless the Manager already holds it. Atlases are shared by their resolved JSON URI, their image source (URI, Scales, Variants, Version and Size) and the atlas scale in effect; an image with inline Data, Pixels or Offscreen content is never shared. done, when non-nil, runs on the engine goroutine after AcquireAtlas returns, once the atlas is ready or failed, unless the handle is released first.
func (m *Manager) AcquireAtlas(jsonURI string, img core.ImageSource, done func(*sprite.Atlas, error)) *Handle[*sprite.Atlas] {
	if m.isDisposed() {
		return &Handle[*sprite.Atlas]{}
	}
	resolvedJSON := m.resolveURI(jsonURI)
	resolvedImg := m.resolveImageSource(img)
	key := cacheKey{kind: kindAtlas}
	shareable := resolvedImg.URI != "" && len(resolvedImg.Data) == 0 && resolvedImg.Pixels == nil && resolvedImg.Offscreen == nil
	if shareable {
		// The atlas keeps the image source it was loaded with (Atlas.Image), so every field of it that a caller can set apart from the inline content is part of the identity. fmt prints maps with sorted keys, so Variants formats the same every time.
		key.id = fmt.Sprintf("%s\x00%s\x00%v\x00%v\x00%d\x00%v\x00%v", resolvedJSON, resolvedImg.URI, resolvedImg.Scales, resolvedImg.Variants, resolvedImg.Version, resolvedImg.Size, m.effectiveAtlasScale())
	}
	return acquire(m, key, shareable, nil, done, func(ctx context.Context, finish func(any, error)) {
		m.loadAtlas(ctx, jsonURI, img, func(a *sprite.Atlas, err error) { finish(a, err) })
	})
}

// AcquireSound returns a handle to the sound src decodes to, loading it as LoadSound does unless the Manager already holds it. Sounds are shared by their resolved URI; a source with inline Data is never shared. The sound is closed once the last handle is released, so holders must not Close it themselves. done, when non-nil, runs on the engine goroutine after AcquireSound returns, once the sound is ready or failed, unless the handle is released first.
func (m *Manager) AcquireSound(src audio.Source, done func(*audio.Sound, error)) *Handle[*audio.Sound] {
	if m.isDisposed() {
		return &Handle[*audio.Sound]{}
	}
	resolved := m.resolveSoundSource(src)
	shareable := resolved.URI != "" && len(resolved.Data) == 0
	key := cacheKey{kind: kindSound}
	if shareable {
		key.id = resolved.URI
	}
	closeSound := func(v any) {
		if s, ok := v.(*audio.Sound); ok && s != nil {
			s.Close()
		}
	}
	return acquire(m, key, shareable, closeSound, done, func(_ context.Context, finish func(any, error)) {
		m.LoadSound(src, func(s *audio.Sound, err error) {
			if err != nil {
				finish(nil, err)
				return
			}
			finish(s, nil)
		})
	})
}

// AcquireBytes returns a handle to the bytes uri reads to, loading them as LoadBytes does unless the Manager already holds them. Every holder shares one slice, which must not be modified. done, when non-nil, runs on the engine goroutine after AcquireBytes returns, once the bytes are read or failed, unless the handle is released first.
func (m *Manager) AcquireBytes(uri string, done func([]byte, error)) *Handle[[]byte] {
	if m.isDisposed() {
		return &Handle[[]byte]{}
	}
	return m.acquireBytes(uri, done, func(ctx context.Context, finish func(any, error)) {
		m.loadBytes(ctx, uri, func(b []byte, err error) {
			if err != nil {
				finish(nil, err)
				return
			}
			finish(b, nil)
		})
	})
}

// acquireBytes takes a reference to the bytes uri reads to under the key every holder of them shares, AcquireBytes callers and manifest groups alike, starting the read through start when no holder has.
func (m *Manager) acquireBytes(uri string, done func([]byte, error), start func(ctx context.Context, finish func(any, error))) *Handle[[]byte] {
	return acquire(m, cacheKey{kind: kindBytes, id: m.resolveURI(uri)}, true, nil, done, start)
}

// AcquireCustom returns a handle to the value load parses uri into, loading it as Manager.LoadCustom does unless m already holds it. Custom assets are shared by their resolved URI and T: every Acquire of the same file into the same type gets the value the first one parsed, whichever load it passed. release, when non-nil, runs on the value once the last handle is released, the Manager's scope is disposed, or a load finishes after every handle was released. done, when non-nil, runs on the engine goroutine after AcquireCustom returns, once the value is ready or failed, unless the handle is released first.
func AcquireCustom[T any](m *Manager, uri string, load func(ctx context.Context, data []byte) (T, error), release func(T), done func(T, error)) *Handle[T] {
	if m.isDisposed() {
		return &Handle[T]{}
	}
	key := cacheKey{kind: kindCustom, id: m.resolveURI(uri), typ: reflect.TypeFor[T]()}
	var closeFn func(any)
	if release != nil {
		closeFn = func(v any) {
			if t, ok := v.(T); ok {
				release(t)
			}
		}
	}
	var loader CustomLoader
	if load != nil {
		loader = func(ctx context.Context, data []byte) (any, error) { return load(ctx, data) }
	} else {
		loader = func(_ context.Context, data []byte) (any, error) {
			v, ok := any(data).(T)
			if !ok {
				return nil, fmt.Errorf("assets: AcquireCustom %q: a nil load reads only []byte, not %v", uri, reflect.TypeFor[T]())
			}
			return v, nil
		}
	}
	return acquire(m, key, true, closeFn, done, func(ctx context.Context, finish func(any, error)) {
		m.loadCustom(ctx, uri, loader, closeFn, finish)
	})
}

// acquire takes a reference to the entry for key, starting its load through start when no shared entry exists. start's finish runs on the engine goroutine.
func acquire[T any](m *Manager, key cacheKey, shared bool, closeFn func(any), done func(T, error), start func(ctx context.Context, finish func(any, error))) *Handle[T] {
	e := (*cacheEntry)(nil)
	if shared {
		e = m.cache.byKey[key]
	}
	if e == nil {
		e = m.newEntry(key, shared, closeFn)
		ctx, cancel := context.WithCancel(m.ctx)
		e.cancel = cancel
		entry := e
		start(ctx, func(v any, err error) { entry.finish(v, err) })
	}
	e.refs++
	h := &Handle[T]{e: e}
	if done != nil {
		notify := func() {
			if h.released {
				return
			}
			var v T
			if e.state == entryLoaded {
				v, _ = e.value.(T)
			}
			done(v, e.err)
		}
		if e.state == entryLoading {
			e.waiters = append(e.waiters, notify)
		} else {
			m.postWithCleanup(nil, notify)
		}
	}
	return h
}

func (m *Manager) newEntry(key cacheKey, shared bool, closeFn func(any)) *cacheEntry {
	e := &cacheEntry{m: m, key: key, shared: shared, close: closeFn}
	m.cx.Run(func() {
		e.doneSig = core.NewSignal(m.cx, false)
		e.errSig = core.NewSignalFunc[error](m.cx, nil, func(a, b error) bool { return a == nil && b == nil })
	})
	if m.cache.live == nil {
		m.cache.live = map[*cacheEntry]struct{}{}
	}
	m.cache.live[e] = struct{}{}
	if shared {
		if m.cache.byKey == nil {
			m.cache.byKey = map[cacheKey]*cacheEntry{}
		}
		m.cache.byKey[key] = e
	}
	return e
}

// finish records the load's result. A result arriving after every handle was released, or after disposal, is closed instead.
func (e *cacheEntry) finish(v any, err error) {
	if e.state != entryLoading {
		if err == nil && v != nil && e.close != nil {
			e.close(v)
		}
		return
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	if err != nil {
		e.state = entryFailed
		e.err = err
		e.unshare()
	} else {
		e.state = entryLoaded
		e.value = v
	}
	waiters := e.waiters
	e.waiters = nil
	if !e.m.isDisposed() {
		e.m.cx.Batch(func() {
			e.errSig.Set(err)
			e.doneSig.Set(err == nil)
		})
	}
	for _, fn := range waiters {
		if e.m.isDisposed() {
			return
		}
		fn()
	}
}

// release drops one reference and closes the entry with the last one.
func (e *cacheEntry) release() {
	if e.refs > 0 {
		e.refs--
	}
	if e.refs > 0 || e.state == entryClosed {
		return
	}
	e.unshare()
	delete(e.m.cache.live, e)
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.closeValue()
	e.waiters = nil
}

// unshare removes the entry from the shared index so the next Acquire of its key starts a fresh load.
func (e *cacheEntry) unshare() {
	if e.shared && e.m.cache.byKey[e.key] == e {
		delete(e.m.cache.byKey, e.key)
	}
}

func (e *cacheEntry) closeValue() {
	loaded := e.state == entryLoaded
	e.state = entryClosed
	v := e.value
	e.value = nil
	if loaded && v != nil && e.close != nil {
		e.close(v)
	}
}
