package editor

import (
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	assetLivePreviewSize        = 160
	defaultAssetOrbitYaw        = float32(0.58)
	defaultAssetOrbitPitch      = float32(0.38)
	defaultAssetParticleLoopDur = 2 * time.Second
	maxLivePreviewYAMLBytes     = 4 << 20
)

type livePreviewJob struct {
	key          string
	projectRoot  string
	rel          string
	kind         AssetDrawerKind
	filesRev     uint64
	assetsRev    uint64
	yaw          float32
	pitch        float32
	particleTime time.Duration
	gen          uint64
}

// assetLivePreviewState holds interactive turntable / particle scrub UI state and manages
// a dedicated latest-wins background worker that performs all file I/O and software-GPU
// rendering off the UI goroutine.
type assetLivePreviewState struct {
	// UI-goroutine interactive state.
	orbitInit    bool
	yaw          float32
	pitch        float32
	turntable    bool
	orbitStop    func()
	particleTime time.Duration
	particleDur  time.Duration
	particleInit string

	// Worker-synchronized rendering state (protected by mu).
	mu          sync.Mutex
	cond        *sync.Cond
	idleCond    *sync.Cond
	gen         uint64
	resetCache  bool
	pending     *livePreviewJob
	inFlight    bool
	running     bool
	stop        bool
	renderedKey string
	renderedPth string
	renderedImg *image.RGBA
	wg          sync.WaitGroup

	// Atomic revision bumped when a background live preview frame finishes.
	readyRev atomic.Uint64
}

// livePreviewWorkerCache belongs exclusively to the live preview worker goroutine (no lock needed).
type livePreviewWorkerCache struct {
	sr          *gpu.SoftwareRenderer
	modelKey    string
	modelBuilt  *scenemodel.Built
	modelBBox   math3d.AABB
	modelRend   *scenemodel.Renderer
	matKey      string
	matBuilt    *scenemodel.Built
	matRend     *scenemodel.Renderer
	matUnlit    bool
	particleKey string
	cfg2D       particles.Config
	cfg2DOK     bool
	cfg3D       particles.Emitter3DConfig
	cfg3DOK     bool
}

func (c *livePreviewWorkerCache) clearRenderers() {
	if c.modelRend != nil {
		_ = c.modelRend.Close()
		c.modelRend = nil
	}
	if c.matRend != nil {
		_ = c.matRend.Close()
		c.matRend = nil
	}
	c.modelKey = ""
	c.modelBuilt = nil
	c.matKey = ""
	c.matBuilt = nil
	c.matUnlit = false
	c.particleKey = ""
	c.cfg2DOK = false
	c.cfg3DOK = false
}

func (c *livePreviewWorkerCache) closeAll() {
	c.clearRenderers()
	if c.sr != nil {
		c.sr.Close()
		c.sr = nil
	}
}

func (c *livePreviewWorkerCache) ensureSR() *gpu.SoftwareRenderer {
	if c.sr == nil {
		c.sr = gpu.NewSoftwareRenderer(assetLivePreviewSize, assetLivePreviewSize, viewport3DDepthFormat)
	}
	return c.sr
}

func (e *Editor) ensureAssetPreviewOrbitDefaults() {
	if !e.assetDrawer.live.orbitInit {
		e.assetDrawer.live.yaw = defaultAssetOrbitYaw
		e.assetDrawer.live.pitch = defaultAssetOrbitPitch
		e.assetDrawer.live.orbitInit = true
	}
}

// AssetPreviewOrbit returns the current turntable orbit (yaw, pitch) in radians for the
// selected asset's right-panel 3D preview.
func (e *Editor) AssetPreviewOrbit() (yaw, pitch float32) {
	if e == nil {
		return defaultAssetOrbitYaw, defaultAssetOrbitPitch
	}
	e.ensureAssetPreviewOrbitDefaults()
	return e.assetDrawer.live.yaw, e.assetDrawer.live.pitch
}

// OrbitAssetPreview adjusts the right-panel 3D turntable camera by (dyaw, dpitch) radians.
// Non-finite or zero deltas are ignored without triggering a notification.
func (e *Editor) OrbitAssetPreview(dyaw, dpitch float32) {
	if e == nil || !isFiniteFloat32(dyaw) || !isFiniteFloat32(dpitch) || (dyaw == 0 && dpitch == 0) {
		return
	}
	e.ensureAssetPreviewOrbitDefaults()
	rawYaw := float64(e.assetDrawer.live.yaw) + float64(dyaw)
	wrappedYaw := float32(math.Remainder(rawYaw, 2*math.Pi))
	if !isFiniteFloat32(wrappedYaw) {
		return
	}
	p := e.assetDrawer.live.pitch + dpitch
	const maxPitch = float32(math.Pi/2 - 0.08)
	if p > maxPitch {
		p = maxPitch
	}
	if p < -maxPitch {
		p = -maxPitch
	}
	if wrappedYaw == e.assetDrawer.live.yaw && p == e.assetDrawer.live.pitch {
		return
	}
	e.assetDrawer.live.yaw = wrappedYaw
	e.assetDrawer.live.pitch = p
	e.assetDrawer.previewRev++
	e.notify()
}

// ResetAssetPreviewOrbit restores the default 3/4 orbit angle and disables auto-turntable.
func (e *Editor) ResetAssetPreviewOrbit() {
	if e == nil {
		return
	}
	e.stopAssetTurntableLoop()
	e.assetDrawer.live.turntable = false
	e.assetDrawer.live.yaw = defaultAssetOrbitYaw
	e.assetDrawer.live.pitch = defaultAssetOrbitPitch
	e.assetDrawer.live.orbitInit = true
	e.assetDrawer.previewRev++
	e.notify()
}

// AssetPreviewTurntable reports whether automatic turntable rotation is active in Assets mode.
func (e *Editor) AssetPreviewTurntable() bool {
	return e != nil && e.assetDrawer.live.turntable
}

// SetAssetPreviewTurntable toggles automatic turntable orbit rotation for the selected model or material.
func (e *Editor) SetAssetPreviewTurntable(on bool) {
	if e == nil || e.assetDrawer.live.turntable == on {
		return
	}
	e.ensureAssetPreviewOrbitDefaults()
	e.assetDrawer.live.turntable = on
	if on {
		e.startAssetTurntableLoop()
	} else {
		e.stopAssetTurntableLoop()
	}
	e.assetDrawer.previewRev++
	e.notify()
}

func (e *Editor) startAssetTurntableLoop() {
	e.stopAssetTurntableLoop()
	if e.scope == nil {
		return
	}
	loop := &gameloop.Loop{
		Rate: e.PlayRate,
		Update: func(dt time.Duration) {
			if !e.assetDrawer.live.turntable || e.assetDrawer.mode != LeftRailAssets {
				e.stopAssetTurntableLoop()
				return
			}
			// Gentle 0.7 rad/s turntable spin.
			e.OrbitAssetPreview(float32(dt.Seconds())*0.7, 0)
		},
	}
	var stop func()
	e.scope.Run(func() {
		stop = loop.Run(e.scope)
	})
	e.assetDrawer.live.orbitStop = stop
}

func (e *Editor) stopAssetTurntableLoop() {
	if e == nil {
		return
	}
	if e.assetDrawer.live.orbitStop != nil {
		e.assetDrawer.live.orbitStop()
		e.assetDrawer.live.orbitStop = nil
	}
}

// AssetParticlePreviewTime returns the current scrub timestamp for a selected particle emitter.
func (e *Editor) AssetParticlePreviewTime() time.Duration {
	if e == nil {
		return 0
	}
	return e.assetDrawer.live.particleTime
}

// AssetParticlePreviewDuration returns the total scrub window for the selected particle emitter.
func (e *Editor) AssetParticlePreviewDuration() time.Duration {
	if e == nil || e.assetDrawer.live.particleDur <= 0 {
		return defaultAssetParticleLoopDur
	}
	return e.assetDrawer.live.particleDur
}

// SetAssetParticlePreviewTime scrubs the selected particle emitter preview to t and pauses playback.
func (e *Editor) SetAssetParticlePreviewTime(t time.Duration) {
	if e == nil {
		return
	}
	dur := e.AssetParticlePreviewDuration()
	if t < 0 {
		t = 0
	}
	if t > dur {
		t = dur
	}
	e.assetDrawer.live.particleTime = t
	if e.assetDrawer.previewPlaying {
		e.assetDrawer.previewPlaying = false
		e.stopAssetPreviewLoop()
	}
	e.assetDrawer.previewRev++
	e.notify()
}

// StepAssetParticlePreview advances (or rewinds) the selected particle preview by dt in O(1),
// wrapping safely into [0, dur) without int64 overflow even for extreme dt values.
func (e *Editor) StepAssetParticlePreview(dt time.Duration) {
	if e == nil {
		return
	}
	dur := e.AssetParticlePreviewDuration()
	if dur <= 0 {
		dur = defaultAssetParticleLoopDur
	}
	// Reduce dt modulo dur first so adding cur cannot overflow int64 (even for dt == math.MinInt64).
	cur := e.assetDrawer.live.particleTime % dur
	if cur < 0 {
		cur += dur
	}
	rem := dt % dur
	next := (cur + rem) % dur
	if next < 0 {
		next += dur
	}
	e.assetDrawer.live.particleTime = next
	e.assetDrawer.previewRev++
	e.notify()
}

func (e *Editor) resetAssetLivePreviewSelection() {
	if e == nil {
		return
	}
	e.stopAssetTurntableLoop()
	lp := &e.assetDrawer.live
	lp.turntable = false
	lp.yaw = defaultAssetOrbitYaw
	lp.pitch = defaultAssetOrbitPitch
	lp.orbitInit = true
	lp.particleTime = 0
	lp.particleDur = defaultAssetParticleLoopDur
	lp.particleInit = ""

	lp.mu.Lock()
	lp.gen++
	lp.resetCache = true
	lp.pending = nil
	lp.renderedKey = ""
	lp.renderedPth = ""
	lp.renderedImg = nil
	if lp.cond != nil {
		lp.cond.Signal()
	}
	lp.mu.Unlock()
}

func (e *Editor) closeAssetLivePreview() {
	if e == nil {
		return
	}
	e.stopAssetTurntableLoop()
	lp := &e.assetDrawer.live
	lp.turntable = false

	lp.mu.Lock()
	lp.gen++
	lp.stop = true
	lp.pending = nil
	lp.renderedKey = ""
	lp.renderedPth = ""
	lp.renderedImg = nil
	if lp.cond != nil {
		lp.cond.Broadcast()
	}
	if lp.idleCond != nil {
		lp.idleCond.Broadcast()
	}
	lp.mu.Unlock()

	lp.wg.Wait()

	lp.mu.Lock()
	lp.stop = false
	lp.mu.Unlock()
}

// WaitAssetLivePreview blocks until any pending or in-flight right-panel live preview render completes.
func (e *Editor) WaitAssetLivePreview() {
	if e == nil {
		return
	}
	lp := &e.assetDrawer.live
	lp.mu.Lock()
	for lp.running && !lp.stop && (lp.pending != nil || lp.inFlight) {
		lp.idleCond.Wait()
	}
	lp.mu.Unlock()
}

// AssetLivePreviewImage returns the latest rendered interactive live preview image for the
// selected 3D model, PBR material, or 2D/3D particle emitter without blocking the UI goroutine.
// When the requested camera angle or particle timestamp has not been rendered yet, it coalesces
// a latest-wins background render job and returns the most recent frame for the same asset (or
// nil while the first frame renders, so the caller falls back to the cached thumbnail).
func (e *Editor) AssetLivePreviewImage() *image.RGBA {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return nil
	}
	snap := e.AssetDrawerSnapshot()
	if snap.Selected == nil || snap.Selected.Missing {
		return nil
	}
	sel := snap.Selected
	if !isAssetLiveInteractive(*sel) {
		return nil
	}
	e.ensureAssetPreviewOrbitDefaults()

	lp := &e.assetDrawer.live
	if sel.Kind == AssetKindParticles && lp.particleInit != sel.Path {
		lp.particleInit = sel.Path
		if lp.particleTime == 0 {
			lp.particleTime = 500 * time.Millisecond
		}
	}

	root := filepath.Dir(e.ProjectPath)
	yaw, pitch := lp.yaw, lp.pitch
	ptTime := lp.particleTime
	jobKey := fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d\x00%.4f\x00%.4f\x00%d",
		sel.Kind, root, sel.Path, e.filesRev, e.assetsRev, yaw, pitch, ptTime)

	lp.mu.Lock()
	if lp.renderedKey == jobKey && lp.renderedImg != nil {
		img := lp.renderedImg
		lp.mu.Unlock()
		return img
	}
	if lp.cond == nil {
		lp.cond = sync.NewCond(&lp.mu)
		lp.idleCond = sync.NewCond(&lp.mu)
	}
	if !lp.stop {
		job := livePreviewJob{
			key:          jobKey,
			projectRoot:  root,
			rel:          sel.Path,
			kind:         sel.Kind,
			filesRev:     e.filesRev,
			assetsRev:    e.assetsRev,
			yaw:          yaw,
			pitch:        pitch,
			particleTime: ptTime,
			gen:          lp.gen,
		}
		lp.pending = &job
		if !lp.running {
			lp.running = true
			lp.wg.Add(1)
			go e.livePreviewWorkerLoop()
		}
		lp.cond.Signal()
	}
	var fallback *image.RGBA
	if lp.renderedPth == sel.Path {
		fallback = lp.renderedImg
	}
	lp.mu.Unlock()
	return fallback
}

func (e *Editor) livePreviewWorkerLoop() {
	lp := &e.assetDrawer.live
	defer lp.wg.Done()
	var cache livePreviewWorkerCache
	defer cache.closeAll()

	for {
		lp.mu.Lock()
		for !lp.stop && lp.pending == nil && !lp.resetCache {
			lp.cond.Wait()
		}
		if lp.stop {
			lp.running = false
			lp.inFlight = false
			lp.idleCond.Broadcast()
			lp.mu.Unlock()
			return
		}
		needReset := lp.resetCache
		lp.resetCache = false
		job := lp.pending
		lp.pending = nil
		if job != nil {
			lp.inFlight = true
		}
		lp.mu.Unlock()

		if needReset {
			cache.clearRenderers()
		}
		if job == nil {
			continue
		}

		img := renderLivePreviewJobSafe(job, &cache)

		notify := false
		lp.mu.Lock()
		if !lp.stop && job.gen == lp.gen && img != nil {
			lp.renderedKey = job.key
			lp.renderedPth = job.rel
			lp.renderedImg = img
			notify = true
		}
		lp.mu.Unlock()

		if notify {
			// readyRev alone versions the finished frame: only the preview's image layer follows it, so the controls beside it stay mounted.
			lp.readyRev.Add(1)
			if post := e.getThumbPost(); post != nil {
				post(e.notify)
			}
		}

		// The job stays in flight until its frame is reported, so WaitAssetLivePreview returns only once the frame has been posted.
		lp.mu.Lock()
		lp.inFlight = false
		if lp.pending == nil {
			lp.idleCond.Broadcast()
		}
		lp.mu.Unlock()
	}
}

func renderLivePreviewJobSafe(job *livePreviewJob, cache *livePreviewWorkerCache) (out *image.RGBA) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	switch job.kind {
	case AssetKindModels:
		return renderLiveModelOffThread(job, cache)
	case AssetKindMaterials:
		return renderLiveMaterialOffThread(job, cache)
	case AssetKindParticles:
		return renderLiveParticlesOffThread(job, cache)
	default:
		return nil
	}
}

func renderLiveModelOffThread(job *livePreviewJob, cache *livePreviewWorkerCache) *image.RGBA {
	m := ModelEntry{Path: job.rel}
	if err := m.valid(); err != nil {
		return nil
	}
	if _, err := thumbcache.VerifyWithinRoot(job.projectRoot, job.rel); err != nil {
		return nil
	}
	sr := cache.ensureSR()
	buildKey := fmt.Sprintf("%s\x00%s\x00%d\x00%d", job.projectRoot, job.rel, job.filesRev, job.assetsRev)
	if cache.modelKey != buildKey || cache.modelRend == nil {
		if cache.modelRend != nil {
			_ = cache.modelRend.Close()
			cache.modelRend = nil
		}
		assets := scene3DAssets{
			files: scenemodel.NewAssets(newConfinedProjectDirFS(job.projectRoot)),
		}
		built, bounds, err := buildModelWith3D(m, assets)
		if err != nil || bounds.Empty() {
			cache.modelKey = ""
			cache.modelBuilt = nil
			return nil
		}
		rend, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
			Label:       "editor.asset.liveModel",
			DepthFormat: viewport3DDepthFormat,
		})
		if err != nil {
			cache.modelKey = ""
			cache.modelBuilt = nil
			return nil
		}
		cache.modelKey = buildKey
		cache.modelBuilt = built
		cache.modelBBox = bounds
		cache.modelRend = rend
	}

	c := cache.modelBBox.Center()
	ext := cache.modelBBox.Size()
	radius := math.Max(0.5*math.Sqrt(float64(ext.X*ext.X+ext.Y*ext.Y+ext.Z*ext.Z)), 1e-3)
	fov := math.Pi / 4
	dist := radius / math.Sin(fov/2) * 1.08
	near := math.Max(dist-radius*1.6, dist*1e-3)
	far := dist + radius*1.6
	cam := thumbcache.OrbitCamera([3]float32{c.X, c.Y, c.Z}, job.yaw, job.pitch, float32(dist), float32(near), float32(far), 1)

	dev := sr.Device()
	if _, err := cache.modelRend.Prepare(cam, thumbcache.DefaultLights()); err != nil {
		return nil
	}
	enc := dev.BeginEncoder()
	if err := cache.modelRend.RecordTransmissionBackground(enc, core.Color(0), noSky); err != nil {
		return nil
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "editor.asset.liveModel",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.Color(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	cache.modelRend.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if sr.LastError() != nil {
		return nil
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func renderLiveMaterialOffThread(job *livePreviewJob, cache *livePreviewWorkerCache) *image.RGBA {
	abs, err := thumbcache.VerifyWithinRoot(job.projectRoot, job.rel)
	if err != nil {
		return nil
	}
	sr := cache.ensureSR()
	matKey := fmt.Sprintf("%s\x00%s\x00%d\x00%d", job.projectRoot, job.rel, job.filesRev, job.assetsRev)
	if cache.matKey != matKey || cache.matRend == nil {
		if cache.matRend != nil {
			_ = cache.matRend.Close()
			cache.matRend = nil
		}
		raw, err := readFileLimited(abs, maxLivePreviewYAMLBytes)
		if err != nil {
			cache.matKey = ""
			return nil
		}
		mat, err := resource.ParseAs[*resource.Material](raw)
		if err != nil || mat == nil {
			cache.matKey = ""
			return nil
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "preview",
				Objects: []sceneformat.ObjectDoc{{
					ID:       "ball",
					Mesh:     sceneformat.MeshSphere,
					Material: materialPreviewPath,
				}},
			}},
		}
		world := scene3d.NewScene()
		assets := materialPreviewAssets{
			mat:    *mat,
			assets: scene3DAssets{files: scenemodel.NewAssets(newConfinedProjectDirFS(job.projectRoot))},
		}
		built, err := scenemodel.Build(doc, world.Root(), assets)
		if err != nil {
			cache.matKey = ""
			return nil
		}
		rend, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
			Label:       "editor.asset.liveMaterial",
			DepthFormat: viewport3DDepthFormat,
		})
		if err != nil {
			cache.matKey = ""
			return nil
		}
		if mat.Unlit {
			if err := rend.SetShading(scenemodel.ShadingUnlit); err != nil {
				_ = rend.Close()
				cache.matKey = ""
				return nil
			}
		}
		cache.matKey = matKey
		cache.matBuilt = built
		cache.matRend = rend
		cache.matUnlit = mat.Unlit
	}

	cam := thumbcache.OrbitCamera([3]float32{0, 0, 0}, job.yaw, job.pitch, 1.95, 0.1, 20, 1)
	dev := sr.Device()
	if _, err := cache.matRend.Prepare(cam, thumbcache.DefaultLights()); err != nil {
		return nil
	}
	enc := dev.BeginEncoder()
	if err := cache.matRend.RecordTransmissionBackground(enc, core.Color(0), noSky); err != nil {
		return nil
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "editor.asset.liveMaterial",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.Color(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	cache.matRend.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if sr.LastError() != nil {
		return nil
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func renderLiveParticlesOffThread(job *livePreviewJob, cache *livePreviewWorkerCache) *image.RGBA {
	is3D := isParticles3DFilePath(job.rel)
	cfgKey := fmt.Sprintf("pt\x00%s\x00%s\x00%d\x00%d", job.projectRoot, job.rel, job.filesRev, job.assetsRev)
	if cache.particleKey != cfgKey {
		abs, err := thumbcache.VerifyWithinRoot(job.projectRoot, job.rel)
		if err != nil {
			return nil
		}
		raw, err := readFileLimited(abs, maxLivePreviewYAMLBytes)
		if err != nil {
			return nil
		}
		cache.particleKey = cfgKey
		cache.cfg2DOK = false
		cache.cfg3DOK = false
		if is3D {
			cfg, err := thumbcache.ParseParticles3D(job.projectRoot, raw)
			if err != nil {
				return nil
			}
			cache.cfg3D = cfg
			cache.cfg3DOK = true
		} else {
			cfg, err := particles.UnmarshalConfigYAML(raw)
			if err != nil {
				return nil
			}
			cache.cfg2D = cfg
			cache.cfg2DOK = true
		}
	}
	if is3D && cache.cfg3DOK {
		return thumbcache.RenderParticles3DAt(cache.cfg3D, job.particleTime, job.yaw, job.pitch, assetLivePreviewSize)
	}
	if !is3D && cache.cfg2DOK {
		return thumbcache.RenderParticles2DAt(cache.cfg2D, job.particleTime, assetLivePreviewSize)
	}
	return nil
}

func isParticles3DFilePath(rel string) bool {
	lower := strings.ToLower(strings.TrimSpace(rel))
	return strings.HasSuffix(lower, ".particles3d.yaml") || strings.HasSuffix(lower, ".particles3d.yml")
}

func isPrefabFilePath(rel string) bool {
	lower := strings.ToLower(strings.TrimSpace(rel))
	return strings.HasSuffix(lower, ".prefab.yaml") || strings.HasSuffix(lower, ".prefab.yml")
}

// isDrawerExtraAssetPath matches previewable project assets not covered by refs.IsAssetPath
// (PBR materials, 2D/3D particle emitters, prefabs, and OBJ/STL 3D meshes).
func isDrawerExtraAssetPath(rel string) bool {
	if isMaterialFile(rel) || isParticleFilePath(rel) || isParticles3DFilePath(rel) || isPrefabFilePath(rel) {
		return true
	}
	return sceneformat.IsModelPath(rel)
}

// isAssetLiveInteractive reports whether item supports interactive turntable/scrub preview in the right panel.
func isAssetLiveInteractive(it AssetDrawerItem) bool {
	if it.Missing {
		return false
	}
	switch it.Kind {
	case AssetKindModels, AssetKindMaterials, AssetKindParticles:
		return true
	default:
		return false
	}
}
