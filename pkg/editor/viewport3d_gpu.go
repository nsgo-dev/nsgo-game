package editor

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// viewport3DDepthFormat is the depth buffer of the 3D viewport's GPU view, which its passes draw the scene's geometry and the sky against.
const viewport3DDepthFormat = gpu.FormatDepth32Float

// The gradient sky drawn behind the scene when the editor has no Lights3D, as display colors: a blue zenith, a pale horizon and a dark ground.
var (
	skyZenith3D  = [3]float32{0.24, 0.38, 0.58}
	skyHorizon3D = [3]float32{0.66, 0.72, 0.78}
	skyGround3D  = [3]float32{0.17, 0.17, 0.18}
)

// DefaultLights3D returns the lights the 3D viewport draws the scene's geometry with when the editor has no Lights3D: a cool ambient fill like the sky's and a warm key light from above, to the front and right of the default camera.
func DefaultLights3D() render3d.LightRig {
	return render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.32, Y: 0.36, Z: 0.42}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.45, Y: -0.8, Z: -0.4},
			Color:     math3d.Vec3{X: 1, Y: 0.95, Z: 0.86},
			Intensity: 3,
		}},
	}
}

// SceneCamera returns c as a scene3d.Camera for a viewport w by h, with the same eye, view direction, projection (perspective, or orthographic with OrthoHeight) and clip planes that Project and ScreenRay use, which the 3D viewport draws the scene's geometry through.
func (c OrbitCamera3D) SceneCamera(w, h float32) *scene3d.Camera {
	_, fov, near, far := c.effectiveParams()
	aspect := float32(1)
	if w > 0 && h > 0 {
		aspect = w / h
	}
	eye := c.Eye()
	pos := math3d.Vec3{X: eye[0], Y: eye[1], Z: eye[2]}
	var cam *scene3d.Camera
	if c.Orthographic {
		cam = scene3d.NewOrthographicCamera(pos, c.OrthoHeight(), aspect, float32(near), float32(far))
	} else {
		cam = scene3d.NewPerspectiveCamera(pos, float32(fov), aspect, float32(near), float32(far))
	}
	// The camera's own up, not the world's, so a view straight down or up still has one.
	_, up, _ := c.Basis()
	cam.LookAt(math3d.Vec3{X: c.Target[0], Y: c.Target[1], Z: c.Target[2]}, math3d.Vec3{X: up[0], Y: up[1], Z: up[2]})
	return cam
}

// Viewport3DOnGPU reports whether the 3D viewport's GPU view drew the scene's geometry the last frame, so the canvas over it draws only the overlays (DrawViewport3D). It is false on a target without GPU support, before the GPU view's first frame, after a device loss and when it cannot draw, and the canvas then draws the whole wireframe view.
func (e *Editor) Viewport3DOnGPU() bool {
	return e != nil && e.gpu3D
}

// Viewport3DError returns why the 3D viewport cannot show the scene's geometry, or nil: the scene's 3D build failed (Scene3D), such as on a model that does not load, or any active 3D GPU pane failed to draw it.
func (e *Editor) Viewport3DError() error {
	if e == nil {
		return nil
	}
	if e.s3d.err != nil {
		return e.s3d.err
	}
	if e.gpu3DErr != nil {
		return e.gpu3DErr
	}
	count := e.Viewport3DPaneCount()
	for i := 0; i < count; i++ {
		if e.panes3D[i].gpu3DErr != nil {
			return e.panes3D[i].gpu3DErr
		}
	}
	return nil
}

// setViewport3DGPU records whether the GPU view draws the scene and, when it does not, why, telling the listeners when that changes so the canvas switches between the overlay and the whole wireframe view.
func (e *Editor) setViewport3DGPU(on bool, err error) {
	if e.gpu3D == on && sameError(e.gpu3DErr, err) {
		return
	}
	e.gpu3D, e.gpu3DErr = on, err
	e.notify()
}

// sameError reports whether a and b are both nil or say the same thing, so an error repeated every frame tells the listeners once.
func sameError(a, b error) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Error() == b.Error()
}

// renderPassEncoder is what the 3D viewport records its pass into: a gpu.Frame in the GPU view, a gpu.Encoder offscreen.
type renderPassEncoder interface {
	BeginRenderPass(desc gpu.RenderPassDesc) *gpu.RenderPass
}

// viewport3DRenderer draws the editor's 3D build (Scene3D) on a gpu.Device with scenemodel.Renderer: the sky, then the geometry. It uploads the geometry again only when the build changes, and records a frame only when the editor, the size or the build changed since the last one it recorded. Use it from the engine goroutine, like the device.
type viewport3DRenderer struct {
	ed     *Editor
	dev    *gpu.Device
	pane   int
	closed bool

	sky      *render3d.SkyboxPipeline
	skyCube  *render3d.GPUCubemap
	skyGroup *gpu.BindGroup

	// scene draws the build of generation gen.
	scene *scenemodel.Renderer
	gen   uint64

	// diag holds the lazily initialized diagnostic shading pipelines (Overdraw, UVChecker, LightmapTexelDensity, CSMCascades).
	diag *viewport3DDiagRenderer

	// ssrRT holds the offscreen single-sampled color and depth attachments when scene.HasSSR() is true.
	ssrRT  *gpu.RenderTarget
	ssrRTW int
	ssrRTH int

	// drawn is what the last recorded frame showed.
	drawn    viewport3DFrame
	hasDrawn bool
	// failed is the last frame that could not be recorded and failErr why, nil when the last try did not fail. A frame that would fail the same way is not tried again, uploading the whole build on every display frame, until the editor, the size or the build changes.
	failed  viewport3DFrame
	failErr error
}

// viewport3DFrame is what decides a frame's pixels: the editor's revision, the surface's size, the build's generation, the pane's camera, and the diagnostic lightmap texel target.
type viewport3DFrame struct {
	rev         uint64
	w, h        int
	gen         uint64
	cam         OrbitCamera3D
	texelTarget float32
}

// newViewport3DRenderer creates the sky on dev; the scene's geometry uploads on the first render.
func newViewport3DRenderer(ed *Editor, dev *gpu.Device) (*viewport3DRenderer, error) {
	return newViewport3DPaneRenderer(ed, dev, 0)
}

func newViewport3DPaneRenderer(ed *Editor, dev *gpu.Device, pane int) (*viewport3DRenderer, error) {
	r := &viewport3DRenderer{ed: ed, dev: dev, pane: pane}
	if ed != nil {
		ed.gpuRenderers3D++
	}
	var err error
	if r.sky, err = render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{Label: "editor.viewport3d.sky", DepthFormat: viewport3DDepthFormat}); err != nil {
		_ = r.close()
		return nil, fmt.Errorf("editor: 3D viewport sky: %w", err)
	}
	cube, err := render3d.GradientSkyCubemap(skyZenith3D, skyHorizon3D, skyGround3D, 16)
	if err == nil {
		r.skyCube, err = render3d.UploadCubemap(nil, dev, cube, render3d.CubemapUpload{Label: "editor.viewport3d.sky"})
	}
	if err == nil {
		r.skyGroup, err = r.sky.BindCubemap(nil, r.skyCube)
	}
	if err != nil {
		_ = r.close()
		return nil, fmt.Errorf("editor: 3D viewport sky: %w", err)
	}
	return r, nil
}

// render records the 3D viewport, w by h pixels, into enc and reports whether it recorded anything: nothing when the frame would show what the last one did. On an error it records nothing, and it returns the same error without trying again until the editor's revision, the size or the build changes.
func (r *viewport3DRenderer) render(enc renderPassEncoder, w, h int) (bool, error) {
	ed := r.ed
	s := ed.scene3D()
	texelTarget := ed.LightmapTexelTarget3D
	if !finite32(texelTarget) || texelTarget <= 0 {
		texelTarget = DefaultLightmapTexelTarget3D
	}
	frame := viewport3DFrame{rev: ed.revision, w: w, h: h, gen: s.gen, cam: ed.Viewport3DPaneCamera(r.pane), texelTarget: texelTarget}
	if r.failErr != nil && frame == r.failed {
		return false, r.failErr
	}
	r.failErr = nil
	if r.hasDrawn && frame == r.drawn {
		return false, nil
	}
	fail := func(err error) (bool, error) {
		r.failed, r.failErr = frame, fmt.Errorf("editor: 3D viewport: %w", err)
		return false, r.failErr
	}
	if r.scene != nil && r.gen != s.gen {
		_ = r.scene.Close()
		r.scene = nil
	}
	if r.scene == nil && s.built != nil {
		scene, err := scenemodel.NewRenderer(nil, r.dev, s.built, scenemodel.RendererOptions{Label: "editor.viewport3d", DepthFormat: viewport3DDepthFormat})
		if err != nil {
			return fail(err)
		}
		r.scene, r.gen = scene, s.gen
	}
	cam := ed.effectiveCamera3DForPane(r.pane, float32(w), float32(h))
	if ed.Shading3D.isDiagnostic() {
		if r.diag == nil {
			diag, err := newViewport3DDiagRenderer(r.dev)
			if err != nil {
				return fail(err)
			}
			r.diag = diag
		}
		if err := r.diag.render(ed, enc, s.built, s.gen, cam, w, h, ed.Shading3D); err != nil {
			return fail(err)
		}
		r.drawn, r.hasDrawn = frame, true
		return true, nil
	}
	useSceneLighting := ed.Lights3D == nil && s.built != nil && s.built.HasSceneLighting()
	lights, defaultSky := DefaultLights3D(), true
	if ed.Lights3D != nil {
		lights, defaultSky = *ed.Lights3D, false
	} else if useSceneLighting {
		defaultSky = false
	}
	if r.scene != nil {
		shading := scenemodel.ShadingLit
		switch ed.Shading3D {
		case Shading3DUnlit:
			shading = scenemodel.ShadingUnlit
		case Shading3DNormal:
			shading = scenemodel.ShadingNormal
		case Shading3DDepth:
			shading = scenemodel.ShadingDepth
		case Shading3DObjectID:
			shading = scenemodel.ShadingObjectID
		}
		if err := r.scene.SetShading(shading); err != nil {
			return fail(err)
		}
		r.scene.SetViewport(float32(w), float32(h))
		var stats render3d.RenderStats
		var err error
		if useSceneLighting {
			if _, err = r.scene.PrepareScene(cam); err != nil {
				return fail(err)
			}
			if err := r.scene.RecordDepthPrepass(enc); err != nil {
				return fail(err)
			}
			stats = r.scene.Plan().Stats
		} else {
			if stats, err = r.scene.Prepare(cam, lights); err != nil {
				return fail(err)
			}
		}
		if r.pane == 0 {
			ed.vp3d.gpuStats = stats
			ed.vp3d.gpuStatsValid = true
			ed.vp3d.gpuStatsGen = s.gen
			ed.vp3d.gpuStatsRev = ed.revision
		}
	} else if r.pane == 0 {
		ed.vp3d.gpuStatsValid = false
		ed.vp3d.gpuStats = render3d.RenderStats{}
	}
	auxiliaryShading := ed.Shading3D == Shading3DNormal || ed.Shading3D == Shading3DDepth || ed.Shading3D == Shading3DObjectID
	if defaultSky && !auxiliaryShading {
		r.sky.WriteCamera(cam)
	}
	clearColor := ed.background3D()
	if r.scene != nil && (useSceneLighting || auxiliaryShading) {
		clearColor = r.scene.ClearColor(clearColor)
	}
	if useSceneLighting && r.scene != nil {
		if r.scene.HasSSR() && !auxiliaryShading && ed.Shading3D != Shading3DUnlit && w > 0 && h > 0 {
			if err := r.ensureSSRTarget(w, h); err != nil {
				return fail(err)
			}
			r.scene.RecordScene(enc, gpu.RenderPassDesc{
				Label:            "editor.viewport3d.ssr.scene",
				ColorAttachments: []gpu.ColorAttachment{{Texture: r.ssrRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
				DepthStencil:     &gpu.DepthStencilAttachment{Texture: r.ssrRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
			})
			if err := r.scene.RecordPost(enc, r.ssrRT.Color, r.ssrRT.Depth, nil); err != nil {
				return fail(err)
			}
		} else {
			r.scene.RecordScene(enc, gpu.RenderPassDesc{
				Label:            "editor.viewport3d",
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
		}
	} else {
		// Default editor lighting path (scene has no scene lighting/environment).
		drawSky := noSky
		if defaultSky && !auxiliaryShading {
			drawSky = func(pass *gpu.RenderPass) { r.sky.Draw(pass, r.skyGroup) }
		}
		if r.scene != nil && !auxiliaryShading {
			if err := r.scene.RecordTransmissionBackground(enc, clearColor, drawSky); err != nil {
				return fail(err)
			}
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "editor.viewport3d",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		if defaultSky && !auxiliaryShading {
			r.sky.Draw(pass, r.skyGroup)
		}
		if r.scene != nil {
			r.scene.Draw(pass)
		}
		pass.End()
	}
	r.drawn, r.hasDrawn = frame, true
	return true, nil
}

// noSky draws no sky, for the scenemodel.Renderer.RecordTransmissionBackground of a pass that draws none.
func noSky(*gpu.RenderPass) {}

func (r *viewport3DRenderer) ensureSSRTarget(w, h int) error {
	if r.ssrRT != nil && r.ssrRT.Color.Valid() && r.ssrRT.Depth.Valid() && r.ssrRTW == w && r.ssrRTH == h {
		return nil
	}
	colorFmt := r.dev.SurfaceFormat()
	if colorFmt == gpu.FormatUndefined {
		colorFmt = gpu.FormatRGBA8Unorm
	}
	rt, err := r.dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "editor.viewport3d.ssr",
		Width:       uint32(w),
		Height:      uint32(h),
		ColorFormat: colorFmt,
		DepthFormat: viewport3DDepthFormat,
	})
	if err != nil {
		return fmt.Errorf("ssr target: %w", err)
	}
	if r.ssrRT != nil {
		_ = r.ssrRT.Close()
	}
	r.ssrRT, r.ssrRTW, r.ssrRTH = rt, w, h
	return nil
}

// close releases r's GPU resources. It is safe to call more than once.
func (r *viewport3DRenderer) close() error {
	if r == nil {
		return nil
	}
	if !r.closed {
		r.closed = true
		if r.ed != nil && r.ed.gpuRenderers3D > 0 {
			r.ed.gpuRenderers3D--
		}
	}
	var err error
	if r.diag != nil {
		err = errors.Join(err, r.diag.close())
		r.diag = nil
	}
	if r.ssrRT != nil {
		err = errors.Join(err, r.ssrRT.Close())
		r.ssrRT, r.ssrRTW, r.ssrRTH = nil, 0, 0
	}
	if r.scene != nil {
		err = errors.Join(err, r.scene.Close())
		r.scene = nil
	}
	if r.skyGroup != nil {
		err = errors.Join(err, r.skyGroup.Close())
		r.skyGroup = nil
	}
	if r.skyCube != nil {
		err = errors.Join(err, r.skyCube.Close())
		r.skyCube = nil
	}
	if r.sky != nil {
		err = errors.Join(err, r.sky.Close())
		r.sky = nil
	}
	r.hasDrawn, r.failErr = false, nil
	if r.ed != nil && r.pane == 0 {
		r.ed.vp3d.gpuStatsValid = false
		r.ed.vp3d.gpuStats = render3d.RenderStats{}
	}
	return err
}

// viewport3DView is the 3D viewport's GPU view: it draws the scene's geometry with a viewport3DRenderer and shows overlay, the canvas of grid, boxes and gizmo, over it. On a target without GPU support it is a plain view holding overlay, which then draws the whole wireframe view.
func viewport3DView(cx *core.Scope, ed *Editor, overlay core.Node) core.Node {
	return viewport3DPaneGPUView(cx, ed, 0, "editor-viewport-3d", overlay)
}

func viewport3DPaneGPUView(cx *core.Scope, ed *Editor, pane int, testID string, overlay core.Node) core.Node {
	var r *viewport3DRenderer
	drop := func(err error) {
		_ = r.close()
		r = nil
		ed.setViewport3DPaneGPU(pane, false, err)
	}
	cx.Cleanup(func() { drop(nil) })
	return gpu.View(cx, gpu.ViewProps{
		TestID:      testID,
		Label:       "3D Scene Viewport",
		DepthFormat: viewport3DDepthFormat,
		Style:       core.Style{FlexGrow: 1},
		Children:    []core.Node{overlay},
		OnReady: func(dev *gpu.Device) {
			_ = r.close()
			var err error
			if r, err = newViewport3DPaneRenderer(ed, dev, pane); err != nil {
				drop(err)
			}
		},
		OnFrame: func(f *gpu.Frame) {
			if r == nil {
				return
			}
			prevStats := ed.vp3d.gpuStats
			prevStatsValid := ed.vp3d.gpuStatsValid
			w, h := f.Size()
			drew, err := r.render(f, w, h)
			if err != nil {
				before := ed.revision
				ed.setViewport3DPaneGPU(pane, false, err)
				if ed.revision == before+1 {
					// Reporting the error changes nothing the failed frame would draw, so it does not count as a change to try the frame again for.
					r.failed.rev = ed.revision
				}
				return
			}
			if drew {
				before := ed.revision
				ed.setViewport3DPaneGPU(pane, true, nil)
				if ed.revision == before && pane == 0 && ed.ShowRenderStats && (ed.vp3d.gpuStatsValid != prevStatsValid ||
					ed.vp3d.gpuStats.TotalDrawCalls != prevStats.TotalDrawCalls ||
					ed.vp3d.gpuStats.VisibleItems != prevStats.VisibleItems ||
					ed.vp3d.gpuStats.TotalItems != prevStats.TotalItems ||
					ed.vp3d.gpuStats.Occluded != prevStats.Occluded ||
					ed.vp3d.gpuStats.Triangles != prevStats.Triangles ||
					ed.vp3d.gpuStats.Vertices != prevStats.Vertices) {
					ed.notify()
				}
				if ed.revision == before+1 {
					// Telling the canvas or stats badge about the frame just drawn changes nothing the GPU pass would draw.
					r.drawn.rev = ed.revision
					if ed.vp3d.gpuStatsValid && ed.vp3d.gpuStatsRev == before {
						ed.vp3d.gpuStatsRev = ed.revision
					}
				}
			}
		},
		OnDeviceLost: func(gpu.DeviceLostEvent) { drop(nil) },
		OnError: func(err gpu.Error) {
			if err.Code == gpu.ErrUnsupported {
				drop(nil)
				return
			}
			ed.setViewport3DPaneGPU(pane, ed.paneOnGPU3D(pane), err)
		},
	})
}
