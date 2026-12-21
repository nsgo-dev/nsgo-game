package editor

import (
	"errors"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ModelThumbnailSize is the width and height in pixels of the thumbnails ModelThumbnail renders.
const ModelThumbnailSize = thumbcache.DefaultSize

// modelThumb is a rendered thumbnail, or why it could not be rendered (fallback path when no project directory is open and a custom ModelResolver serves a model path).
type modelThumb struct {
	img *image.RGBA
	err error
}

// modelThumbJob is a fallback job for custom in-memory ModelResolver entries without a project directory on disk.
type modelThumbJob struct {
	key    string
	gen    uint64
	built  *scenemodel.Built
	bounds math3d.AABB
	post   func(func())
}

// modelThumbs manages thumbnail-ready UI subscriptions and the fallback worker for resolver-only models.
type modelThumbs struct {
	mu           sync.Mutex
	key          string
	gen          uint64
	done         map[string]modelThumb
	queued       map[string]bool
	jobs         []modelThumbJob
	running      bool
	worker       sync.WaitGroup
	nextListener uint64
	listeners    map[uint64]func()
}

// subscribe registers fn to run on the UI goroutine whenever any thumbnail finishes rendering, and returns an unsubscribe function.
func (t *modelThumbs) subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	t.mu.Lock()
	t.nextListener++
	id := t.nextListener
	if t.listeners == nil {
		t.listeners = make(map[uint64]func())
	}
	t.listeners[id] = fn
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		delete(t.listeners, id)
		t.mu.Unlock()
	}
}

func (t *modelThumbs) notifyReady() {
	t.mu.Lock()
	ids := make([]uint64, 0, len(t.listeners))
	for id := range t.listeners {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	fns := make([]func(), 0, len(ids))
	for _, id := range ids {
		fns = append(fns, t.listeners[id])
	}
	t.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (e *Editor) setThumbPost(cx *core.Scope) {
	if e == nil {
		return
	}
	e.thumbPostMu.Lock()
	if cx != nil {
		e.thumbPost = cx.Post
	} else {
		e.thumbPost = nil
	}
	e.thumbPostMu.Unlock()
}

func (e *Editor) getThumbPost() func(func()) {
	if e == nil {
		return nil
	}
	e.thumbPostMu.Lock()
	p := e.thumbPost
	e.thumbPostMu.Unlock()
	return p
}

// ensureThumbCache lazily initializes (or switches) the project's off-thread thumbnail service.
func (e *Editor) ensureThumbCache() *thumbcache.Service {
	if e == nil {
		return nil
	}
	root := ""
	cacheDir := ""
	if e.ProjectPath != "" {
		root = filepath.Dir(e.ProjectPath)
		cacheDir = filepath.Join(root, ".nsgo", "cache", "thumbs")
	}
	if e.thumbCache != nil && e.thumbCacheRoot == root {
		return e.thumbCache
	}
	if e.thumbCache != nil {
		_ = e.thumbCache.Close()
		e.thumbCache = nil
	}
	e.thumbCacheRoot = root
	e.thumbCache = thumbcache.New(thumbcache.Config{
		ProjectRoot: root,
		CacheDir:    cacheDir,
		Size:        ModelThumbnailSize,
		OnReady: func(string) {
			e.thumbReadyRev.Add(1)
			if post := e.getThumbPost(); post != nil {
				post(func() {
					e.assetDrawer.drawerRev++
					e.assetDrawer.cacheKey = ""
					e.thumbs.notifyReady()
					e.notify()
				})
			}
		},
	})
	return e.thumbCache
}

// closeThumbCache stops all background thumbnail workers and flushes the persistent disk manifest.
func (e *Editor) closeThumbCache() {
	if e == nil {
		return
	}
	if e.thumbCache != nil {
		_ = e.thumbCache.Close()
		e.thumbCache = nil
		e.thumbCacheRoot = ""
	}
}

// reloadThumbCache marks in-memory thumbnails for background content-hash revalidation
// while preserving the disk cache so unchanged assets incur zero software-GPU re-renders.
func (e *Editor) reloadThumbCache() {
	if e == nil {
		return
	}
	if e.thumbCache != nil {
		e.thumbCache.MarkAllStale()
	}
	e.assetDrawer.drawerRev++
	e.assetDrawer.cacheKey = ""
}

// ThumbnailCacheStats returns cumulative hit, render, error, and eviction counters for the
// editor's off-thread thumbnail service.
func (e *Editor) ThumbnailCacheStats() thumbcache.Stats {
	if e == nil || e.thumbCache == nil {
		return thumbcache.Stats{}
	}
	return e.thumbCache.Stats()
}

// WaitAssetThumbnails blocks until all queued asset and model thumbnails have finished
// decoding or rendering offscreen.
func (e *Editor) WaitAssetThumbnails() {
	if e == nil {
		return
	}
	if e.thumbCache != nil {
		e.thumbCache.Wait()
	}
	e.thumbs.worker.Wait()
}

// ModelThumbnail returns a framed square thumbnail of m rendered off the UI goroutine on a
// worker-reused software GPU and persisted in the project's content-hashed disk cache
// (.nsgo/cache/thumbs/). On a cache miss it queues the work asynchronously and returns (nil, nil),
// redrawing subscribers when ready.
func (e *Editor) ModelThumbnail(m ModelEntry) (*image.RGBA, error) {
	if e == nil {
		return nil, errors.New("editor: nil editor")
	}
	if err := m.valid(); err != nil {
		return nil, err
	}

	// Built-in primitives and project-backed models always go through the unified off-thread thumbcache.
	if m.Mesh != "" || e.ProjectPath != "" {
		svc := e.ensureThumbCache()
		var req thumbcache.Request
		if m.Mesh != "" {
			req = thumbcache.Request{Mesh: m.Mesh, Kind: thumbcache.KindMesh}
		} else {
			req = thumbcache.Request{Path: m.Path, Kind: thumbcache.KindModel}
		}
		res, ok := svc.Lookup(req)
		if !ok {
			return nil, nil
		}
		return res.Image, res.Err
	}

	// Fallback for standalone custom ModelResolver without a project directory on disk.
	return e.resolverOnlyModelThumbnail(m)
}

func (e *Editor) resolverOnlyModelThumbnail(m ModelEntry) (*image.RGBA, error) {
	t := &e.thumbs
	key := e.ProjectPath + "\x00" + strconv.FormatUint(e.assetsRev, 10)
	t.mu.Lock()
	if t.key != key || t.done == nil {
		t.key, t.gen = key, t.gen+1
		t.done, t.queued, t.jobs = make(map[string]modelThumb), make(map[string]bool), nil
	}
	if th, ok := t.done[m.Key()]; ok {
		t.mu.Unlock()
		return th.img, th.err
	}
	if t.queued[m.Key()] {
		t.mu.Unlock()
		return nil, nil
	}
	gen := t.gen
	t.mu.Unlock()

	assets := scene3DAssets{models: e.ModelResolver, resolver: e.Resolver}
	built, bounds, err := buildModelWith3D(m, assets)
	if err == nil && bounds.Empty() {
		err = fmt.Errorf("editor: %s draws no geometry", m.Key())
	}
	post := e.getThumbPost()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.gen != gen {
		return nil, nil
	}
	if err != nil {
		t.done[m.Key()] = modelThumb{err: err}
		return nil, err
	}
	t.queued[m.Key()] = true
	t.jobs = append(t.jobs, modelThumbJob{key: m.Key(), gen: gen, built: built, bounds: bounds, post: post})
	if !t.running {
		t.running = true
		t.worker.Add(1)
		go e.renderModelThumbs()
	}
	return nil, nil
}

// renderModelThumbs renders fallback resolver-only thumbnails reusing one SoftwareRenderer per batch.
func (e *Editor) renderModelThumbs() {
	t := &e.thumbs
	defer t.worker.Done()
	sr := gpu.NewSoftwareRenderer(ModelThumbnailSize, ModelThumbnailSize, viewport3DDepthFormat)
	defer sr.Close()
	for {
		t.mu.Lock()
		if len(t.jobs) == 0 {
			t.running = false
			t.mu.Unlock()
			return
		}
		job := t.jobs[0]
		t.jobs = t.jobs[1:]
		t.mu.Unlock()

		img, err := renderModelThumbnailWithSR(sr, job.built, job.bounds)
		t.mu.Lock()
		if job.gen == t.gen {
			t.done[job.key] = modelThumb{img: img, err: err}
			delete(t.queued, job.key)
		}
		t.mu.Unlock()
		if job.post != nil {
			job.post(func() {
				t.notifyReady()
			})
		}
	}
}

// WaitModelThumbnails blocks until all model thumbnails queued so far have finished rendering offscreen.
func (e *Editor) WaitModelThumbnails() {
	e.WaitAssetThumbnails()
}

// waitModelThumbnails blocks until the thumbnails queued so far are rendered.
func (e *Editor) waitModelThumbnails() {
	e.WaitAssetThumbnails()
}

// thumbnailCamera3D returns an orbit camera that frames bounds from the default view's direction, with clip planes around them.
func thumbnailCamera3D(bounds math3d.AABB) OrbitCamera3D {
	c := bounds.Center()
	ext := bounds.Size()
	radius := math.Max(0.5*math.Sqrt(float64(ext.X*ext.X+ext.Y*ext.Y+ext.Z*ext.Z)), 1e-3)
	fov := math.Pi / 4
	dist := radius / math.Sin(fov/2) * 1.05
	cam := DefaultOrbitCamera3D()
	cam.Target = [3]float32{c.X, c.Y, c.Z}
	cam.FOV = float32(fov)
	cam.Distance = float32(dist)
	cam.Near = float32(math.Max(dist-radius*1.5, dist*1e-3))
	cam.Far = float32(dist + radius*1.5)
	return cam
}

// renderModelThumbnailWithSR draws built into a fresh RGBA image using a reused SoftwareRenderer.
func renderModelThumbnailWithSR(sr *gpu.SoftwareRenderer, built *scenemodel.Built, bounds math3d.AABB) (*image.RGBA, error) {
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "editor.thumbnail", DepthFormat: viewport3DDepthFormat})
	if err != nil {
		return nil, fmt.Errorf("editor: thumbnail: %w", err)
	}
	defer func() { _ = r.Close() }()
	cam := thumbnailCamera3D(bounds).SceneCamera(ModelThumbnailSize, ModelThumbnailSize)
	if _, err := r.Prepare(cam, DefaultLights3D()); err != nil {
		return nil, fmt.Errorf("editor: thumbnail: %w", err)
	}
	enc := dev.BeginEncoder()
	if err := r.RecordTransmissionBackground(enc, core.Color(0), noSky); err != nil {
		return nil, fmt.Errorf("editor: thumbnail: %w", err)
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "editor.thumbnail",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.Color(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		return nil, fmt.Errorf("editor: thumbnail: %w", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, nil
}
