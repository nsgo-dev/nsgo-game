package scenemodel

import (
	"errors"
	"fmt"
	"image"
	"io/fs"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// DefaultSubViewport3DLights returns a balanced studio LightRig (cool ambient fill + warm key
// directional light + subtle rim directional light) used by SubViewport3DRenderer when a Built
// scene declares no scene lighting of its own and no explicit Lights override is supplied.
func DefaultSubViewport3DLights() render3d.LightRig {
	return render3d.LightRig{
		Ambient: render3d.AmbientLight{
			Color:     math3d.Vec3{X: 0.34, Y: 0.38, Z: 0.44},
			Intensity: 1,
		},
		Directional: []render3d.DirectionalLight{
			{
				Direction: math3d.Vec3{X: -0.45, Y: -0.8, Z: -0.4},
				Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.88},
				Intensity: 2.8,
			},
			{
				Direction: math3d.Vec3{X: 0.6, Y: -0.3, Z: 0.7},
				Color:     math3d.Vec3{X: 0.65, Y: 0.78, Z: 1},
				Intensity: 0.9,
			},
		},
	}
}

// SubViewport3DOptions configures NewSubViewport3DRenderer, NewSceneSubViewport3DRenderer, and ScreenViewports3D.
type SubViewport3DOptions struct {
	// Lights optionally overrides the scene's lighting with an explicit render3d.LightRig.
	// When nil and Built.HasSceneLighting() is true, the scene's authored lights and environment are used;
	// when nil and Built has no scene lighting, DefaultSubViewport3DLights() is used.
	Lights *render3d.LightRig
	// Shading selects the shading mode (default ShadingLit).
	Shading Shading
	// HDR enables the linear HDR PostTarget path on the software ImageRenderer.
	HDR bool
	// Antialiasing optionally overrides Built.Environment.Antialiasing on the software ImageRenderer.
	Antialiasing *render3d.AAMode
	// CameraID optionally selects a named camera inside Built when SubViewport3DRenderConfig.Camera is nil, which a SubViewport3D with Preset SubViewport3DPresetScene (screen camera.preset: scene) requests; empty uses the scene's active camera.
	CameraID string
	// Label optionally labels GPU resources created for hardware sub-viewport rendering.
	Label string
}

type subViewport3DSWKey struct {
	width, height int
	msaa          int
	transparent   bool
	clearColor    core.Color
	shading       Shading
	hdr           bool
	hasLights     bool
	builtGen      uint64
	lightsGen     uint64
}

type subViewport3DGPUKey struct {
	dev      *gpu.Device
	builtGen uint64
	msaa     int
	colorFmt gpu.TextureFormat
	depthFmt gpu.TextureFormat
}

// SubViewport3DRenderer adapts a live *scenemodel.Built (or *scene3d.Scene + []*Drawable) and
// optional render3d.LightRig to gamewidget.SubViewport3D, implementing both
// gamewidget.SubViewport3DRenderer (reusable software ImageRenderer) and
// gamewidget.SubViewport3DGPURenderer (reusable hardware scenemodel.Renderer).
type SubViewport3DRenderer struct {
	mu        sync.Mutex
	built     *Built
	builtGen  uint64
	opts      SubViewport3DOptions
	lightsGen uint64

	sw    *ImageRenderer
	swKey subViewport3DSWKey

	gpuR   *Renderer
	gpuKey subViewport3DGPUKey
	ssrRT  *gpu.RenderTarget
	ssrRTW int
	ssrRTH int
	lastSt render3d.RenderStats
	closed bool
}

var (
	_ gamewidget.SubViewport3DRenderer      = (*SubViewport3DRenderer)(nil)
	_ gamewidget.SubViewport3DGPURenderer   = (*SubViewport3DRenderer)(nil)
	_ gamewidget.SubViewport3DSampleLimiter = (*SubViewport3DRenderer)(nil)
)

func cloneLightRig(src *render3d.LightRig) *render3d.LightRig {
	if src == nil {
		return nil
	}
	cp := *src
	cp.Directional = slices.Clone(src.Directional)
	cp.Point = slices.Clone(src.Point)
	cp.Spot = slices.Clone(src.Spot)
	cp.SpotShadowTiles = slices.Clone(src.SpotShadowTiles)
	cp.PointShadowTiles = slices.Clone(src.PointShadowTiles)
	return &cp
}

// NewSubViewport3DRenderer returns a reusable SubViewport3DRenderer for built and opts.
// Call Close (or SubViewport3D.Close) when finished to release software and GPU resources.
func NewSubViewport3DRenderer(built *Built, opts SubViewport3DOptions) (*SubViewport3DRenderer, error) {
	if built == nil {
		return nil, errors.New("scenemodel: nil built scene")
	}
	opts.Lights = cloneLightRig(opts.Lights)
	return &SubViewport3DRenderer{
		built:    built,
		builtGen: 1,
		opts:     opts,
	}, nil
}

// NewSceneSubViewport3DRenderer wraps a live *scene3d.Scene and drawables into a *Built and
// returns a SubViewport3DRenderer suitable for mounting directly into a gamewidget.SubViewport3D.
func NewSceneSubViewport3DRenderer(scene *scene3d.Scene, drawables []*Drawable, opts SubViewport3DOptions) (*SubViewport3DRenderer, error) {
	if scene == nil {
		return nil, errors.New("scenemodel: nil scene3d.Scene")
	}
	objects := make(map[string]*scene3d.Node, len(drawables))
	for _, d := range drawables {
		if d == nil || d.Node == nil {
			continue
		}
		if d.Node.Parent() == nil && d.Node != scene.Root() {
			_ = scene.Root().AddChild(d.Node)
		}
		if d.Object != "" {
			objects[d.Object] = d.Node
		}
	}
	built := &Built{
		Nodes3D: sceneformat.Nodes3D{
			Objects: objects,
		},
		Drawables: slices.Clone(drawables),
	}
	return NewSubViewport3DRenderer(built, opts)
}

// Built returns the renderer's current *Built scene.
func (r *SubViewport3DRenderer) Built() *Built {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.built
}

// SetBuilt replaces the live *Built scene; cached software and GPU renderers are recreated on the next frame.
func (r *SubViewport3DRenderer) SetBuilt(built *Built) error {
	if r == nil {
		return errors.New("scenemodel: nil SubViewport3DRenderer")
	}
	if built == nil {
		return errors.New("scenemodel: nil built scene")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("scenemodel: SubViewport3DRenderer is closed")
	}
	r.built = built
	r.builtGen++
	if r.sw != nil {
		r.sw.Close()
		r.sw = nil
	}
	r.closeGPULocked()
	return nil
}

// SetLights updates the explicit render3d.LightRig override (passing nil reverts to scene lights or DefaultSubViewport3DLights).
func (r *SubViewport3DRenderer) SetLights(lights *render3d.LightRig) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts.Lights = cloneLightRig(lights)
	r.lightsGen++
	if r.sw != nil {
		r.sw.Close()
		r.sw = nil
	}
}

// LastStats returns the render3d.RenderStats reported by the most recent software or GPU frame.
func (r *SubViewport3DRenderer) LastStats() render3d.RenderStats {
	if r == nil {
		return render3d.RenderStats{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastSt
}

func (r *SubViewport3DRenderer) effectiveLightsLocked() (lights *render3d.LightRig, useScene bool) {
	if r.opts.Lights != nil {
		return r.opts.Lights, false
	}
	if r.built != nil && r.built.HasSceneLighting() {
		return nil, true
	}
	def := DefaultSubViewport3DLights()
	return &def, false
}

// ClampSampleCount returns the effective swapchain and pipeline sample count (1 or 4)
// supported by this renderer for the requested MSAA level. Scenes using SSR, fog volumes,
// smoke domains, or depth of field require a single-sampled target and clamp to 1.
func (r *SubViewport3DRenderer) ClampSampleCount(requested int) int {
	if r == nil {
		return 1
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.clampSampleCountLocked(requested)
}

func (r *SubViewport3DRenderer) clampSampleCountLocked(requested int) int {
	if requested < 2 {
		return 1
	}
	if r.built != nil && (r.built.Environment.HasSSR || len(r.built.FogVolumes) > 0 || len(r.built.SmokeDomains) > 0 || anyCameraHasDOF(r.built)) {
		return 1
	}
	return 4
}

// RenderRGBA renders one software RGBA frame using a reusable ImageRenderer, recreating it only
// when target dimensions, MSAA, transparency, clear color, lighting, or the built scene change.
func (r *SubViewport3DRenderer) RenderRGBA(cfg gamewidget.SubViewport3DRenderConfig) (*image.RGBA, error) {
	if r == nil {
		return nil, errors.New("scenemodel: nil SubViewport3DRenderer")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("scenemodel: SubViewport3DRenderer is closed")
	}
	if r.built == nil {
		return nil, errors.New("scenemodel: nil built scene")
	}
	w, h := cfg.Width, cfg.Height
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("scenemodel: invalid subviewport3d size %dx%d", w, h)
	}
	msaa := r.clampSampleCountLocked(cfg.MSAA)
	lights, _ := r.effectiveLightsLocked()
	clearColor := cfg.ClearColor
	if cfg.TransparentBackground {
		clearColor = 0
	}
	key := subViewport3DSWKey{
		width:       w,
		height:      h,
		msaa:        msaa,
		transparent: cfg.TransparentBackground,
		clearColor:  clearColor,
		shading:     r.opts.Shading,
		hdr:         r.opts.HDR,
		hasLights:   lights != nil,
		builtGen:    r.builtGen,
		lightsGen:   r.lightsGen,
	}
	if r.sw == nil || r.swKey != key {
		if r.sw != nil {
			r.sw.Close()
			r.sw = nil
		}
		ir, err := NewImageRenderer(r.built, RenderImageOptions{
			Width:                 w,
			Height:                h,
			CameraID:              r.opts.CameraID,
			Shading:               r.opts.Shading,
			MSAA:                  msaa,
			HDR:                   r.opts.HDR,
			TransparentBackground: cfg.TransparentBackground,
			Antialiasing:          r.opts.Antialiasing,
			Lights:                lights,
			ClearColor:            clearColor,
		})
		if err != nil {
			return nil, err
		}
		r.sw = ir
		r.swKey = key
	}
	var img *image.RGBA
	var err error
	if cfg.Camera != nil {
		img, err = r.sw.Render(cfg.Camera)
	} else {
		img, err = r.sw.RenderSceneCamera()
	}
	if err != nil {
		return nil, err
	}
	r.lastSt = r.sw.LastStats()
	return img, nil
}

// RenderGPU records one hardware GPU frame into frame on dev using a reusable scenemodel.Renderer.
func (r *SubViewport3DRenderer) RenderGPU(dev *gpu.Device, frame *gpu.Frame, cfg gamewidget.SubViewport3DRenderConfig) error {
	if r == nil {
		return errors.New("scenemodel: nil SubViewport3DRenderer")
	}
	if dev == nil || frame == nil {
		return errors.New("scenemodel: nil GPU device or frame")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("scenemodel: SubViewport3DRenderer is closed")
	}
	if r.built == nil {
		return errors.New("scenemodel: nil built scene")
	}
	w, h := cfg.Width, cfg.Height
	if w <= 0 || h <= 0 {
		w, h = frame.Size()
	}
	if w <= 0 || h <= 0 {
		return nil
	}
	colorFmt := dev.SurfaceFormat()
	if colorFmt == gpu.FormatUndefined {
		colorFmt = gpu.FormatRGBA8Unorm
	}
	depthFmt := gpu.FormatDepth32Float
	// The pipelines draw into the swapchain's own attachment, so they take its resolved sample count rather than cfg.MSAA.
	msaa := dev.SurfaceSampleCount()
	key := subViewport3DGPUKey{
		dev:      dev,
		builtGen: r.builtGen,
		msaa:     msaa,
		colorFmt: colorFmt,
		depthFmt: depthFmt,
	}
	if r.gpuR == nil || r.gpuKey != key {
		r.closeGPULocked()
		label := r.opts.Label
		if label == "" {
			label = "gameui.subviewport3d"
		}
		gr, err := NewRenderer(nil, dev, r.built, RendererOptions{
			Label:       label,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
			SampleCount: msaa,
		})
		if err != nil {
			return err
		}
		if err := gr.SetShading(r.opts.Shading); err != nil {
			_ = gr.Close()
			return err
		}
		r.gpuR = gr
		r.gpuKey = key
	}

	cam := cfg.Camera
	if cam == nil {
		c, err := imageCameraObject(r.built, r.opts.CameraID)
		if err != nil {
			return err
		}
		cam = c.SceneCamera(float32(w) / float32(h))
	}

	r.gpuR.skipSky = cfg.TransparentBackground
	r.gpuR.SetViewport(float32(w), float32(h))

	lights, useScene := r.effectiveLightsLocked()
	var stats render3d.RenderStats
	var err error
	if useScene {
		if _, err = r.gpuR.PrepareScene(cam); err != nil {
			return err
		}
		if err = r.gpuR.RecordDepthPrepass(frame); err != nil {
			return err
		}
		stats = r.gpuR.Plan().Stats
	} else {
		if stats, err = r.gpuR.Prepare(cam, *lights); err != nil {
			return err
		}
	}

	clearColor := cfg.ClearColor
	if cfg.TransparentBackground {
		clearColor = core.RGBA(0x000000, 0)
	} else {
		clearColor = r.gpuR.ClearColor(clearColor)
	}

	aux := r.opts.Shading.auxiliary()
	if useScene && r.gpuR.HasSSR() && !aux && r.opts.Shading != ShadingUnlit {
		if err := r.ensureSSRTargetLocked(dev, colorFmt, depthFmt, w, h); err != nil {
			return err
		}
		r.gpuR.RecordScene(frame, gpu.RenderPassDesc{
			Label:            "gameui.subviewport3d.ssr.scene",
			ColorAttachments: []gpu.ColorAttachment{{Texture: r.ssrRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: r.ssrRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		if err := r.gpuR.RecordPost(frame, r.ssrRT.Color, r.ssrRT.Depth, nil); err != nil {
			return err
		}
	} else if useScene {
		r.gpuR.RecordScene(frame, gpu.RenderPassDesc{
			Label:            "gameui.subviewport3d",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
	} else {
		if !aux {
			if err := r.gpuR.RecordTransmissionBackground(frame, clearColor, nil); err != nil {
				return err
			}
		}
		pass := frame.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "gameui.subviewport3d",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		if pass == nil {
			return errors.New("scenemodel: failed to begin subviewport3d render pass")
		}
		r.gpuR.DrawSky(pass)
		r.gpuR.Draw(pass)
		pass.End()
	}

	r.lastSt = stats
	return nil
}

func (r *SubViewport3DRenderer) ensureSSRTargetLocked(dev *gpu.Device, colorFmt, depthFmt gpu.TextureFormat, w, h int) error {
	if r.ssrRT != nil && r.ssrRT.Color.Valid() && r.ssrRT.Depth.Valid() && r.ssrRTW == w && r.ssrRTH == h {
		return nil
	}
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "gameui.subviewport3d.ssr",
		Width:       uint32(w),
		Height:      uint32(h),
		ColorFormat: colorFmt,
		DepthFormat: depthFmt,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: subviewport3d ssr target: %w", err)
	}
	if r.ssrRT != nil {
		_ = r.ssrRT.Close()
	}
	r.ssrRT, r.ssrRTW, r.ssrRTH = rt, w, h
	return nil
}

func (r *SubViewport3DRenderer) closeGPULocked() {
	if r.ssrRT != nil {
		_ = r.ssrRT.Close()
		r.ssrRT, r.ssrRTW, r.ssrRTH = nil, 0, 0
	}
	if r.gpuR != nil {
		_ = r.gpuR.Close()
		r.gpuR = nil
	}
	r.gpuKey = subViewport3DGPUKey{}
}

// CloseGPU releases hardware GPU resources created by RenderGPU. It is safe to call more than once.
func (r *SubViewport3DRenderer) CloseGPU() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeGPULocked()
}

// Close releases both software ImageRenderer and hardware GPU resources. It is safe to call more than once.
func (r *SubViewport3DRenderer) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sw != nil {
		r.sw.Close()
		r.sw = nil
	}
	r.closeGPULocked()
	r.closed = true
}

// ScreenViewports3D returns a callback suitable for gamewidget.ScreenBuildOptions.Viewports3D
// that loads each viewport3d node's Scene path (*.scene.yaml) from fsys, resolves and builds it
// with models, and returns a reusable *SubViewport3DRenderer. Nodes with an empty Scene path return (nil, nil).
func ScreenViewports3D(fsys fs.FS, models ModelResolver, opts SubViewport3DOptions) func(gamewidget.ScreenNodeDoc) (gamewidget.SubViewport3DRenderer, error) {
	return func(node gamewidget.ScreenNodeDoc) (gamewidget.SubViewport3DRenderer, error) {
		if node.Scene == "" {
			return nil, nil
		}
		if fsys == nil {
			return nil, fmt.Errorf("scenemodel: viewport3d %q requires a file system to load scene %q", node.ID, node.Scene)
		}
		scenes := sceneformat.FSScenes{FS: fsys}
		doc, err := scenes.Scene(node.Scene)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: load scene %q for viewport3d %q: %w", node.Scene, node.ID, err)
		}
		resolved, err := sceneformat.Resolve(doc, scenes)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: resolve scene %q for viewport3d %q: %w", node.Scene, node.ID, err)
		}
		s := scene3d.NewScene()
		built, err := Build(resolved, s.Root(), models)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: build scene %q for viewport3d %q: %w", node.Scene, node.ID, err)
		}
		return NewSubViewport3DRenderer(built, opts)
	}
}
