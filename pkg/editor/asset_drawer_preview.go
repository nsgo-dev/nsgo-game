package editor

import (
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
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
)

// assetLivePreviewState caches interactive turntable / particle scrub state and a reused
// software GPU renderer for the Assets-mode right-panel preview.
type assetLivePreviewState struct {
	// Turntable orbit state for 3D models, PBR materials, and 3D particles.
	orbitInit  bool
	yaw        float32
	pitch      float32
	turntable  bool
	orbitStop  func()
	livePath   string
	liveKey    string
	liveImg    *image.RGBA
	sr         *gpu.SoftwareRenderer
	modelKey   string
	modelBuilt *scenemodel.Built
	modelBBox  math3d.AABB
	matKey     string
	matVal     resource.Material
	matOK      bool

	// Particle scrub/playback state for 2D & 3D particles.
	particlePath string
	particle3D   bool
	particleTime time.Duration
	particleDur  time.Duration
	cfg2D        particles.Config
	cfg2DOK      bool
	cfg3D        particles.Emitter3DConfig
	cfg3DOK      bool
	cfgKey       string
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
func (e *Editor) OrbitAssetPreview(dyaw, dpitch float32) {
	if e == nil || !isFiniteFloat32(dyaw) || !isFiniteFloat32(dpitch) {
		return
	}
	e.ensureAssetPreviewOrbitDefaults()
	e.assetDrawer.live.yaw += dyaw
	p := e.assetDrawer.live.pitch + dpitch
	const maxPitch = float32(math.Pi/2 - 0.08)
	if p > maxPitch {
		p = maxPitch
	}
	if p < -maxPitch {
		p = -maxPitch
	}
	e.assetDrawer.live.pitch = p
	e.assetDrawer.live.liveKey = ""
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
	e.assetDrawer.live.liveKey = ""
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
	e.assetDrawer.live.liveKey = ""
	if e.assetDrawer.previewPlaying {
		e.assetDrawer.previewPlaying = false
		e.stopAssetPreviewLoop()
	}
	e.assetDrawer.previewRev++
	e.notify()
}

// StepAssetParticlePreview advances (or rewinds) the selected particle preview by dt, wrapping around.
func (e *Editor) StepAssetParticlePreview(dt time.Duration) {
	if e == nil {
		return
	}
	dur := e.AssetParticlePreviewDuration()
	next := e.assetDrawer.live.particleTime + dt
	for next < 0 {
		next += dur
	}
	if next > dur {
		next %= dur
	}
	e.assetDrawer.live.particleTime = next
	e.assetDrawer.live.liveKey = ""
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
	lp.livePath = ""
	lp.liveKey = ""
	lp.liveImg = nil
	lp.particlePath = ""
	lp.particleTime = 0
	lp.particleDur = defaultAssetParticleLoopDur
}

func (e *Editor) closeAssetLivePreview() {
	if e == nil {
		return
	}
	e.stopAssetTurntableLoop()
	lp := &e.assetDrawer.live
	if lp.sr != nil {
		lp.sr.Close()
		lp.sr = nil
	}
	lp.livePath = ""
	lp.liveKey = ""
	lp.liveImg = nil
	lp.modelKey = ""
	lp.modelBuilt = nil
	lp.matKey = ""
	lp.matOK = false
	lp.cfgKey = ""
	lp.cfg2DOK = false
	lp.cfg3DOK = false
	lp.turntable = false
}

// AssetLivePreviewImage renders (and caches) an interactive live preview image for the selected
// 3D model, PBR material, or 2D/3D particle emitter in Assets mode. It returns nil for non-interactive
// asset kinds or when the selected asset is missing or invalid.
func (e *Editor) AssetLivePreviewImage() *image.RGBA {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return nil
	}
	snap := e.AssetDrawerSnapshot()
	if snap.Selected == nil || snap.Selected.Missing {
		return nil
	}
	sel := snap.Selected
	switch sel.Kind {
	case AssetKindModels:
		return e.renderAssetLiveModel(sel.Path)
	case AssetKindMaterials:
		return e.renderAssetLiveMaterial(sel.Path)
	case AssetKindParticles:
		return e.renderAssetLiveParticles(sel.Path)
	default:
		return nil
	}
}

func (e *Editor) ensureLivePreviewSR() *gpu.SoftwareRenderer {
	if e.assetDrawer.live.sr == nil {
		e.assetDrawer.live.sr = gpu.NewSoftwareRenderer(assetLivePreviewSize, assetLivePreviewSize, viewport3DDepthFormat)
	}
	return e.assetDrawer.live.sr
}

func (e *Editor) renderAssetLiveModel(rel string) *image.RGBA {
	e.ensureAssetPreviewOrbitDefaults()
	lp := &e.assetDrawer.live
	yaw, pitch := lp.yaw, lp.pitch
	renderKey := fmt.Sprintf("model\x00%s\x00%s\x00%d\x00%d\x00%.4f\x00%.4f", e.ProjectPath, rel, e.filesRev, e.assetsRev, yaw, pitch)
	if lp.liveKey == renderKey && lp.liveImg != nil {
		return lp.liveImg
	}

	buildKey := fmt.Sprintf("%s\x00%s\x00%d\x00%d", e.ProjectPath, rel, e.filesRev, e.assetsRev)
	if lp.modelKey != buildKey || lp.modelBuilt == nil {
		m := ModelEntry{Path: rel}
		if err := m.valid(); err != nil {
			return nil
		}
		root := filepath.Dir(e.ProjectPath)
		if _, err := thumbcache.VerifyWithinRoot(root, rel); err != nil {
			return nil
		}
		assets := scene3DAssets{
			models:   e.ModelResolver,
			resolver: e.Resolver,
			files:    scenemodel.NewAssets(newConfinedProjectDirFS(root)),
		}
		built, bounds, err := buildModelWith3D(m, assets)
		if err != nil || bounds.Empty() {
			return nil
		}
		lp.modelKey = buildKey
		lp.modelBuilt = built
		lp.modelBBox = bounds
	}

	sr := e.ensureLivePreviewSR()
	c := lp.modelBBox.Center()
	ext := lp.modelBBox.Size()
	radius := math.Max(0.5*math.Sqrt(float64(ext.X*ext.X+ext.Y*ext.Y+ext.Z*ext.Z)), 1e-3)
	fov := math.Pi / 4
	dist := radius / math.Sin(fov/2) * 1.08
	near := math.Max(dist-radius*1.6, dist*1e-3)
	far := dist + radius*1.6
	cam := thumbcache.OrbitCamera([3]float32{c.X, c.Y, c.Z}, yaw, pitch, float32(dist), float32(near), float32(far), 1)

	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, lp.modelBuilt, scenemodel.RendererOptions{
		Label:       "editor.asset.liveModel",
		DepthFormat: viewport3DDepthFormat,
	})
	if err != nil {
		return nil
	}
	defer func() { _ = r.Close() }()
	if _, err := r.Prepare(cam, thumbcache.DefaultLights()); err != nil {
		return nil
	}
	enc := dev.BeginEncoder()
	if err := r.RecordTransmissionBackground(enc, core.Color(0), noSky); err != nil {
		return nil
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "editor.asset.liveModel",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.Color(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if sr.LastError() != nil {
		return nil
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	lp.livePath = rel
	lp.liveKey = renderKey
	lp.liveImg = out
	return out
}

func (e *Editor) renderAssetLiveMaterial(rel string) *image.RGBA {
	e.ensureAssetPreviewOrbitDefaults()
	lp := &e.assetDrawer.live
	yaw, pitch := lp.yaw, lp.pitch
	renderKey := fmt.Sprintf("mat\x00%s\x00%s\x00%d\x00%d\x00%.4f\x00%.4f", e.ProjectPath, rel, e.filesRev, e.assetsRev, yaw, pitch)
	if lp.liveKey == renderKey && lp.liveImg != nil {
		return lp.liveImg
	}

	root := filepath.Dir(e.ProjectPath)
	matKey := fmt.Sprintf("%s\x00%s\x00%d\x00%d", e.ProjectPath, rel, e.filesRev, e.assetsRev)
	if lp.matKey != matKey || !lp.matOK {
		abs, err := thumbcache.VerifyWithinRoot(root, rel)
		if err != nil {
			return nil
		}
		raw, err := readFileLimited(abs, 4<<20)
		if err != nil {
			return nil
		}
		mat, err := resource.ParseAs[*resource.Material](raw)
		if err != nil || mat == nil {
			return nil
		}
		lp.matKey = matKey
		lp.matVal = *mat
		lp.matOK = true
	}

	sr := e.ensureLivePreviewSR()
	img, err := thumbcache.RenderMaterialBallWithSR(sr, assetLivePreviewSize, root, lp.matVal, yaw, pitch)
	if err != nil || img == nil {
		return nil
	}
	lp.livePath = rel
	lp.liveKey = renderKey
	lp.liveImg = img
	return img
}

func (e *Editor) renderAssetLiveParticles(rel string) *image.RGBA {
	e.ensureAssetPreviewOrbitDefaults()
	lp := &e.assetDrawer.live
	is3D := isParticles3DFilePath(rel)
	cfgKey := fmt.Sprintf("pt\x00%s\x00%s\x00%d\x00%d", e.ProjectPath, rel, e.filesRev, e.assetsRev)
	if lp.cfgKey != cfgKey {
		root := filepath.Dir(e.ProjectPath)
		abs, err := thumbcache.VerifyWithinRoot(root, rel)
		if err != nil {
			return nil
		}
		raw, err := readFileLimited(abs, 4<<20)
		if err != nil {
			return nil
		}
		lp.cfgKey = cfgKey
		lp.particlePath = rel
		lp.particle3D = is3D
		lp.cfg2DOK = false
		lp.cfg3DOK = false
		if is3D {
			cfg, err := particles.UnmarshalConfig3DYAML(raw)
			if err != nil {
				return nil
			}
			lp.cfg3D = cfg
			lp.cfg3DOK = true
			mid := thumbcache.MidLifetime3D(cfg)
			lp.particleDur = max(defaultAssetParticleLoopDur, mid*3)
			if lp.particleTime == 0 {
				lp.particleTime = mid
			}
		} else {
			cfg, err := particles.UnmarshalConfigYAML(raw)
			if err != nil {
				return nil
			}
			lp.cfg2D = cfg
			lp.cfg2DOK = true
			mid := thumbcache.MidLifetime2D(cfg)
			lp.particleDur = max(defaultAssetParticleLoopDur, mid*3)
			if lp.particleTime == 0 {
				lp.particleTime = mid
			}
		}
	}

	renderKey := fmt.Sprintf("pt\x00%s\x00%d\x00%.4f\x00%.4f", cfgKey, lp.particleTime, lp.yaw, lp.pitch)
	if lp.liveKey == renderKey && lp.liveImg != nil {
		return lp.liveImg
	}

	var img *image.RGBA
	if is3D && lp.cfg3DOK {
		img = thumbcache.RenderParticles3DAt(lp.cfg3D, lp.particleTime, lp.yaw, lp.pitch, assetLivePreviewSize)
	} else if !is3D && lp.cfg2DOK {
		img = thumbcache.RenderParticles2DAt(lp.cfg2D, lp.particleTime, assetLivePreviewSize)
	} else {
		return nil
	}
	lp.livePath = rel
	lp.liveKey = renderKey
	lp.liveImg = img
	return img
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
