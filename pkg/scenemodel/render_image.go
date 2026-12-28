package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// RenderImageOptions configures RenderImage and NewImageRenderer.
type RenderImageOptions struct {
	Width, Height int
	// PixelAspect is the width-to-height ratio of one output pixel; 0 defaults to the scene's render.pixelAspect (or 1 for square pixels). Must be finite and non-negative.
	PixelAspect float32
	CameraID    string
	Shading     Shading
	// MSAA is the number of samples per pixel. 0 takes the count from Antialiasing (4 for render3d.AAMSAA2x and render3d.AAMSAA4x, 1 otherwise); any other count overrides it.
	MSAA int
	// HDR renders the scene into a linear HDR target and resolves it with a PostTarget, which applies environment.glow bloom, environment.autoExposure, color adjustments and LUT. RenderImage and NewImageRenderer take this path by themselves when the scene's environment needs a tone map pass (Environment.RequiresToneMapPass, including environment.adjustments, environment.glow and environment.autoExposure) or declares fog volumes / smoke domains; without one it stays within 2/255 per channel of the default in-shader tone map. It needs ShadingLit.
	HDR bool
	// Time optionally seeks the scene to this timeline time before rendering, as Built.SeekTime does: simulated smoke domains, sprite3d animation and the frame.time custom shader materials read.
	Time time.Duration
	// Region renders only this rectangle of the Width x Height frame, in its pixels, like Blender's render region with "Crop to Render Region". The returned image has bounds image.Rect(0, 0, Region.Dx(), Region.Dy()) and its pixels match the same rectangle of the full render: the camera keeps the full frame's aspect, level of detail and shadows are chosen for the full frame, and only the region's pixels are rasterized. With environment.autoExposure, the region takes the exposure of the full frame, which costs one full-frame render per region frame to meter it. The zero value renders the whole frame; any other rectangle must be non-empty and lie inside the frame.
	Region image.Rectangle
	// TransparentBackground clears the frame to transparent black {0, 0, 0, 0} instead of the sky color and does not draw the sky, like Blender's Film > Transparent, so pixels no geometry covers have alpha 0 and opaque geometry has alpha 1. Alpha is kept through the tone map, depth of field, FXAA and the screen effects, and colors are premultiplied by alpha, as image.RGBA defines; bloom can still add glow to pixels whose alpha is 0. It applies in every Shading, replacing the fixed backgrounds of ShadingNormal, ShadingDepth and ShadingObjectID too.
	TransparentBackground bool
	// Antialiasing overrides the scene's environment.antialiasing (Built.Environment.Antialiasing); nil uses the scene's mode. render3d.AAFXAA runs render3d.ApplyFXAA with render3d.DefaultFXAAOptions on the tone-mapped frame, before the screen effects, in every Shading but ShadingDepth, ShadingNormal and ShadingObjectID; FXAA leaves alpha unchanged, and with Region it clamps its samples at the region's edge, so the region's outermost pixels can differ from the same pixels of a full render. render3d.AASMAA runs render3d.SMAAPass with render3d.DefaultSMAAConfig inside PostComposer on the display-referred frame before lens and screen effects, skipping auxiliary shadings. render3d.AATAA applies Halton sub-pixel jitter and runs render3d.TAAPass inside PostComposer (in linear HDR before tone mapping on the HDR path, or before lens effects on the direct path), skipping auxiliary shadings. render3d.AAMSAA2x and render3d.AAMSAA4x render with 4 samples per pixel when MSAA is 0, or with 1 when the scene needs a single-sampled target (environment.ssr, fog volumes, smoke domains or a camera with depth of field).
	Antialiasing *render3d.AAMode
	// Lights optionally overrides the scene's authored 3D lights with an explicit LightRig (using Renderer.Prepare instead of Renderer.PrepareScene). When nil, the scene's own lights and environment apply.
	Lights *render3d.LightRig
	// ClearColor optionally sets the fallback background clear color when TransparentBackground is false and the scene does not define a solid sky color. Zero defaults to opaque black.
	ClearColor core.Color
}

// LinearImage is a frame of linear RGBA values, as ImageRenderer.RenderLinear reads it back: scene-referred radiance before the tone map, which can exceed 1.
type LinearImage struct {
	Width, Height int
	// RGBA holds Width*Height pixels row by row, top row first. Colors are premultiplied by alpha, which is 1 where opaque geometry or the sky was drawn and 0 where TransparentBackground left the background.
	RGBA [][4]float32
}

// At returns the pixel at (x, y), or zero outside the image.
func (m *LinearImage) At(x, y int) [4]float32 {
	if m == nil || x < 0 || y < 0 || x >= m.Width || y >= m.Height {
		return [4]float32{}
	}
	return m.RGBA[y*m.Width+x]
}

// normalize fills in the defaults from render (or 1280x720 with square pixels) and resolves a zero Region to the whole frame.
func (opts *RenderImageOptions) normalize(render *sceneformat.RenderDoc) error {
	if opts.Width <= 0 || opts.Height <= 0 {
		defW, defH := render.EffectiveResolution(1280, 720)
		if opts.Width <= 0 {
			opts.Width = defW
		}
		if opts.Height <= 0 {
			opts.Height = defH
		}
	}
	if math.IsNaN(float64(opts.PixelAspect)) || math.IsInf(float64(opts.PixelAspect), 0) || opts.PixelAspect < 0 {
		return fmt.Errorf("scenemodel: render pixelAspect %v must be finite and non-negative", opts.PixelAspect)
	}
	if opts.PixelAspect == 0 {
		opts.PixelAspect = render.EffectivePixelAspect()
	}
	if opts.MSAA <= 0 {
		opts.MSAA = 1
	}
	frame := image.Rect(0, 0, opts.Width, opts.Height)
	if opts.Region == (image.Rectangle{}) {
		opts.Region = frame
	} else if opts.Region.Empty() || !opts.Region.In(frame) {
		return fmt.Errorf("scenemodel: render region %v is empty or outside the %dx%d frame", opts.Region, opts.Width, opts.Height)
	}
	return nil
}

// RenderImage builds a scene and renders one deterministic frame with the software GPU.
// The scene must contain a visible 3D camera unless CameraID names one explicitly.
func RenderImage(doc *sceneformat.SceneDoc, assets ModelResolver, opts RenderImageOptions) (*image.RGBA, error) {
	if doc == nil {
		return nil, errors.New("scenemodel: nil scene")
	}
	// Validate a copy: NewImageRenderer resolves an MSAA of 0 from the scene's antialiasing, which normalize would replace with 1.
	check := opts
	if err := check.normalize(doc.Render); err != nil {
		return nil, err
	}
	scene := scene3d.NewScene()
	built, err := Build(doc, scene.Root(), assets)
	if err != nil {
		return nil, err
	}
	// Resolve the camera before creating the renderer, so a missing camera is reported as such rather than after the GPU setup.
	if _, err := imageCameraObject(built, opts.CameraID); err != nil {
		return nil, err
	}
	ir, err := NewImageRenderer(built, opts)
	if err != nil {
		return nil, err
	}
	defer ir.Close()
	return ir.RenderSceneCamera()
}

// ImageRenderer renders one already-built scene repeatedly into software images. It owns the software device, the scene Renderer and, on the HDR path, the PostTarget, so a caller rendering a frame sequence builds the scene and its GPU resources once and changes node poses or the camera between frames. Each frame is drawn exactly as RenderImage draws it, including Region, screen-space reflections, TransparentBackground, Antialiasing and, through RenderSceneCamera, the camera's depth of field. LastStats reports what the last frame drew, and RenderLinear reads a frame back before the tone map.
type ImageRenderer struct {
	sr    *gpu.SoftwareRenderer
	post  *PostTarget
	r     *Renderer
	built *Built
	opts  RenderImageOptions
	// width and height are the software target's size, the size of opts.Region.
	width, height int
	depthFormat   gpu.TextureFormat
	// fxaa runs render3d.ApplyFXAA on each tone-mapped frame; smaa runs render3d.SMAAPass and taa runs render3d.TAAPass in PostComposer.
	fxaa     bool
	smaa     bool
	taa      bool
	taaFrame uint64
	// stats is a pointer so ImageRenderer stays comparable: render3d.RenderStats holds a slice.
	stats *render3d.RenderStats
	// meter renders the full frame to meter auto exposure for a Region render, created by the first such frame.
	meter *ImageRenderer
	// seedEV, when hasSeedEV is set, is the full frame's converged EV that the next recordHDR applies instead of metering its own region.
	seedEV    float32
	hasSeedEV bool

	// Persistent post-processing passes & targets reused across frames without per-frame recreation.
	hdrSSRRT       *gpu.RenderTarget
	hdrDoFPass     *render3d.DepthOfFieldPostPass
	hdrTAAPass     *render3d.TAAPass
	hdrFXAAPass    *render3d.FXAAPostPass
	hdrSMAAPass    *render3d.SMAAPass
	hdrLinearOutRT *gpu.RenderTarget
	directSceneRT  *gpu.RenderTarget
	directSSRRT    *gpu.RenderTarget
	directComposer *render3d.PostComposer
	directDoFPass  *render3d.DepthOfFieldPostPass
	directTAAPass  *render3d.TAAPass
	directFXAAPass *render3d.FXAAPostPass
	directSMAAPass *render3d.SMAAPass
	directLensPass *render3d.LensPass
	lensFrame      int
}

// NewImageRenderer creates a reusable software renderer for built. It takes the HDR path when opts.HDR is set or when the scene's environment needs a tone map pass or declares fog volumes / smoke domains and opts.Shading is ShadingLit, as RenderImage does. The caller must Close it.
func NewImageRenderer(built *Built, opts RenderImageOptions) (*ImageRenderer, error) {
	if built == nil {
		return nil, errors.New("scenemodel: nil built scene")
	}
	aa := built.Environment.Antialiasing
	if opts.Antialiasing != nil {
		aa = *opts.Antialiasing
	}
	hasVolumes := len(built.FogVolumes) > 0 || len(built.SmokeDomains) > 0
	// An MSAA mode taken from the antialiasing setting falls back to one sample where SSR, fog volumes, smoke domains or depth of field need a single-sampled target, rather than failing a scene that renders with an explicit MSAA of 1. 2x is promoted to 4x, as render3d.ClampSampleCount does on the software device.
	if opts.MSAA <= 0 && aa.IsMSAA() && !built.Environment.HasSSR && !hasVolumes && !anyCameraHasDOF(built) {
		opts.MSAA = 4
	}
	if err := opts.normalize(built.Render); err != nil {
		return nil, err
	}
	if opts.Time > 0 {
		built.SeekTime(opts.Time)
	}
	// render3d.SSRPass reads single-sampled color and depth textures, which the image renderer does not resolve from MSAA attachments, so refuse the combination SSR cannot support.
	if built.Environment.HasSSR && opts.MSAA > 1 {
		return nil, errors.New("scenemodel: SSR requires MSAA=1")
	}
	ir := &ImageRenderer{built: built, opts: opts, width: opts.Region.Dx(), height: opts.Region.Dy(), depthFormat: gpu.FormatDepth24Plus}
	// Blending neighboring depth, normal or object ID values would make ones no surface has, so FXAA, SMAA and TAA skip the auxiliary shadings.
	ir.fxaa = aa == render3d.AAFXAA && !opts.Shading.auxiliary()
	ir.smaa = aa == render3d.AASMAA && !opts.Shading.auxiliary()
	ir.taa = aa == render3d.AATAA && !opts.Shading.auxiliary()
	// Depth of field, SSR, TAA, fog volumes, and smoke domains sample the depth buffer, which needs a Depth32Float target. The format is fixed for the renderer's lifetime, so it is chosen for any camera object that may be drawn with depth of field.
	if (built.Environment.HasSSR && opts.Shading == ShadingLit) || anyCameraHasDOF(built) || hasVolumes || ir.taa {
		ir.depthFormat = gpu.FormatDepth32Float
	}
	var err error
	if opts.HDR || ((built.Environment.RequiresToneMapPass() || built.Environment.HasLens || hasVolumes) && opts.Shading == ShadingLit) {
		err = ir.initHDR()
	} else {
		err = ir.initDirect()
	}
	if err != nil {
		ir.Close()
		return nil, err
	}
	ir.r.skipSky = opts.TransparentBackground
	ir.r.SetViewport(float32(ir.width), float32(ir.height))
	return ir, nil
}

// clearColor is the color every scene pass clears to: transparent black with TransparentBackground, otherwise the scene's sky color (Renderer.ClearColor), opts.ClearColor, or black.
func (ir *ImageRenderer) clearColor() core.Color {
	if ir.opts.TransparentBackground {
		return core.RGBA(0x000000, 0)
	}
	fallback := ir.opts.ClearColor
	if fallback == 0 {
		fallback = core.RGB(0x000000)
	}
	return ir.r.ClearColor(fallback)
}

// LastStats returns the render3d.RenderStats of the frame the last Render, RenderSceneCamera, RenderLinear or RenderSceneCameraLinear call prepared, as Renderer.PrepareScene returns them for its camera (with Region applied) plus the draws of the SSAO depth prepass: culled and visible items, draw calls, triangles and vertices. It is zero before the first frame.
func (ir *ImageRenderer) LastStats() render3d.RenderStats {
	if ir == nil || ir.stats == nil {
		return render3d.RenderStats{}
	}
	return *ir.stats
}

// anyCameraHasDOF reads the authored dof rather than the current pose, so a focusObject that starts inside an fStop camera's focal length still gets the depth-of-field path for later frames.
func anyCameraHasDOF(built *Built) bool {
	for _, c := range built.Cameras {
		if d := c.Doc.DOF; d != nil && (d.MaxBlur > 0 || d.FStop > 0) {
			return true
		}
	}
	return false
}

func (ir *ImageRenderer) initDirect() error {
	opts := ir.opts
	// When GPU lens post-processing runs on the direct path, the scene draws into a
	// directSceneRT matching opts.MSAA and resolves into a single-sampled texture before
	// PostComposer writes into the single-sampled software swapchain.
	swapSamples := opts.MSAA
	if ir.gpuLensActive() || ir.smaa || ir.taa {
		swapSamples = 1
	}
	ir.sr = gpu.NewSoftwareRendererFromConfig(ir.width, ir.height, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: ir.depthFormat, SampleCount: swapSamples})
	r, err := NewRenderer(nil, ir.sr.Device(), ir.built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: ir.depthFormat, SampleCount: opts.MSAA})
	if err != nil {
		return err
	}
	ir.r = r
	// A pipeline whose sample count differs from the pass's draws nothing, so refuse rather than write an empty frame.
	if got := r.SampleCount(); got != opts.MSAA {
		return fmt.Errorf("scenemodel: renderer uses %d samples per pixel, want %d", got, opts.MSAA)
	}
	return r.SetShading(opts.Shading)
}

// initHDR sets up the PostTarget path: the scene is recorded into a linear HDR target of the region's size, then tone-mapped and graded into the RGBA8 software swapchain. When environment.ssr or a depth of field camera is present, the target stores Depth32Float so SSR and depth of field can run in linear HDR before the tone map reads it.
func (ir *ImageRenderer) initHDR() error {
	opts := ir.opts
	// Unlit shading writes display colors, which a second tone map would distort.
	if opts.Shading != ShadingLit {
		return fmt.Errorf("scenemodel: HDR rendering needs lit shading, not %s", opts.Shading)
	}
	ir.sr = gpu.NewSoftwareRendererFromConfig(ir.width, ir.height, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	dev := ir.sr.Device()
	post, err := NewPostTarget(nil, dev, ir.built, PostTargetOptions{Width: ir.width, Height: ir.height, SampleCount: opts.MSAA, TargetFormat: gpu.FormatRGBA8Unorm, DepthFormat: ir.depthFormat})
	if err != nil {
		return err
	}
	ir.post = post
	if got := post.SampleCount(); got != opts.MSAA {
		return fmt.Errorf("scenemodel: HDR target uses %d samples per pixel, want %d", got, opts.MSAA)
	}
	r, err := NewRenderer(nil, dev, ir.built, RendererOptions{ColorFormat: post.ColorFormat(), DepthFormat: post.DepthFormat(), SampleCount: opts.MSAA, LinearOutput: true})
	if err != nil {
		return err
	}
	ir.r = r
	if got := r.SampleCount(); got != opts.MSAA {
		return fmt.Errorf("scenemodel: renderer uses %d samples per pixel, want %d", got, opts.MSAA)
	}
	return nil
}

// SetLensFrame sets the deterministic film grain frame counter used by native GPU lens effects
// on subsequent Render / RenderSceneCamera calls.
func (ir *ImageRenderer) SetLensFrame(frame int) {
	if ir == nil {
		return
	}
	ir.lensFrame = frame
	if ir.post != nil {
		ir.post.SetLensFrame(frame)
	}
	if ir.directLensPass != nil {
		ir.directLensPass.SetGrainFrame(frame)
	}
}

// PostTarget returns the underlying HDR [PostTarget] (and its [PostTarget.Composer]) when ir runs
// on the HDR path, or nil on the direct path.
func (ir *ImageRenderer) PostTarget() *PostTarget {
	if ir == nil {
		return nil
	}
	return ir.post
}

// Close releases the renderer, the post target, persistent post-processing passes, and the software device.
func (ir *ImageRenderer) Close() {
	if ir == nil {
		return
	}
	if ir.directComposer != nil {
		_ = ir.directComposer.Close()
		ir.directComposer = nil
		ir.directDoFPass = nil
		ir.directTAAPass = nil
		ir.directFXAAPass = nil
		ir.directSMAAPass = nil
		ir.directLensPass = nil
	}
	if ir.directSSRRT != nil {
		_ = ir.directSSRRT.Close()
		ir.directSSRRT = nil
	}
	if ir.directSceneRT != nil {
		_ = ir.directSceneRT.Close()
		ir.directSceneRT = nil
	}
	if ir.hdrLinearOutRT != nil {
		_ = ir.hdrLinearOutRT.Close()
		ir.hdrLinearOutRT = nil
	}
	if ir.hdrSSRRT != nil {
		_ = ir.hdrSSRRT.Close()
		ir.hdrSSRRT = nil
	}
	ir.hdrDoFPass = nil
	ir.hdrTAAPass = nil
	ir.hdrFXAAPass = nil
	ir.hdrSMAAPass = nil
	if ir.r != nil {
		ir.r.Close()
		ir.r = nil
	}
	if ir.post != nil {
		ir.post.Close()
		ir.post = nil
	}
	if ir.meter != nil {
		ir.meter.Close()
		ir.meter = nil
	}
	if ir.sr != nil {
		ir.sr.Close()
		ir.sr = nil
	}
}

// imageCameraObject returns the camera object an image render draws from. It refuses one with a panorama, which a rasterized frame cannot show.
func imageCameraObject(built *Built, cameraID string) (*Camera, error) {
	var c *Camera
	if cameraID != "" {
		i := slices.IndexFunc(built.Cameras, func(c *Camera) bool { return c != nil && c.Object == cameraID })
		if i < 0 {
			return nil, errors.New("scenemodel: camera not found: " + cameraID)
		}
		c = built.Cameras[i]
	} else {
		var ok bool
		if c, ok = built.ActiveCameraObject(); !ok {
			return nil, errors.New("scenemodel: scene has no active camera")
		}
	}
	if p := c.Doc.Panorama; p != nil {
		return nil, fmt.Errorf("scenemodel: camera %q has a %s panorama, which only the path tracer draws (lightbake.RenderCamera, or game render -renderer pathtrace)", c.Object, p.Kind)
	}
	return c, nil
}

// displayAspect returns the camera's effective display aspect ratio, accounting for PixelAspect.
func (ir *ImageRenderer) displayAspect() float32 {
	return float32(ir.opts.Width) * ir.opts.PixelAspect / float32(ir.opts.Height)
}

// RenderSceneCamera draws the built scene's current pose from the camera object the options select, read from the built nodes now: the one named by CameraID, or the scene's active camera. The camera's authored depth of field applies, as in RenderImage, except in ShadingDepth, ShadingNormal and ShadingObjectID.
func (ir *ImageRenderer) RenderSceneCamera() (*image.RGBA, error) {
	if ir == nil || ir.r == nil {
		return nil, errors.New("scenemodel: image renderer is closed")
	}
	c, err := imageCameraObject(ir.built, ir.opts.CameraID)
	if err != nil {
		return nil, err
	}
	cam := c.SceneCamera(ir.displayAspect())
	dof, hasDOF := c.DepthOfField(cam, 1)
	return ir.render(cam, dof, hasDOF)
}

// RenderSceneCameraLinear is RenderSceneCamera that returns the frame as RenderLinear does.
func (ir *ImageRenderer) RenderSceneCameraLinear() (*LinearImage, error) {
	if ir == nil || ir.r == nil {
		return nil, errors.New("scenemodel: image renderer is closed")
	}
	c, err := imageCameraObject(ir.built, ir.opts.CameraID)
	if err != nil {
		return nil, err
	}
	cam := c.SceneCamera(ir.displayAspect())
	dof, hasDOF := c.DepthOfField(cam, 1)
	_, lin, err := ir.draw(cam, dof, hasDOF, true)
	return lin, err
}

// RenderLinear draws the frame Render draws from cam and reads back the linear HDR color the tone map would resolve, after screen-space reflections, depth of field and bloom and before the tone map, color adjustments, LUT, FXAA and screen effects, at the HDR target's precision (16-bit half floats on the software device). Passing it through the scene's tone map (render3d.ApplyToneMap with Built.Environment.ToneMap) gives the frame Render returns, to within rounding, for a scene without a LUT, auto exposure, FXAA or screen effects. It needs the HDR path: set RenderImageOptions.HDR, or use a scene whose environment takes it; on the direct path, which draws display colors straight into an 8-bit target, it returns an error.
func (ir *ImageRenderer) RenderLinear(cam *scene3d.Camera) (*LinearImage, error) {
	if ir == nil || ir.r == nil {
		return nil, errors.New("scenemodel: image renderer is closed")
	}
	if cam == nil {
		return nil, errors.New("scenemodel: nil camera")
	}
	_, lin, err := ir.draw(cam, render3d.DepthOfFieldConfig{}, false, true)
	return lin, err
}

// Render draws the built scene's current pose from cam, such as a camera a timeline posed, and returns a copy of the frame. cam is not a scene camera object, so no depth of field applies; use RenderSceneCamera for the scene's own camera. cam is not modified.
func (ir *ImageRenderer) Render(cam *scene3d.Camera) (*image.RGBA, error) {
	if ir == nil || ir.r == nil {
		return nil, errors.New("scenemodel: image renderer is closed")
	}
	if cam == nil {
		return nil, errors.New("scenemodel: nil camera")
	}
	return ir.render(cam, render3d.DepthOfFieldConfig{}, false)
}

func (ir *ImageRenderer) render(cam *scene3d.Camera, dof render3d.DepthOfFieldConfig, hasDOF bool) (*image.RGBA, error) {
	out, _, err := ir.draw(cam, dof, hasDOF, false)
	return out, err
}

// draw records, submits and reads back one frame: the display image, or with linear the HDR path's color before the tone map.
func (ir *ImageRenderer) draw(cam *scene3d.Camera, dof render3d.DepthOfFieldConfig, hasDOF, linear bool) (*image.RGBA, *LinearImage, error) {
	if linear && ir.post == nil {
		return nil, nil, errors.New("scenemodel: linear readback needs the HDR path; set RenderImageOptions.HDR")
	}
	// Blurring would blend neighboring depth, normal or object ID values into ones no surface has, so the auxiliary passes keep one exact value per pixel without the camera's depth of field.
	if ir.opts.Shading.auxiliary() {
		hasDOF = false
	}
	if hasDOF && ir.opts.MSAA > 1 {
		return nil, nil, errors.New("scenemodel: depth of field requires MSAA 1")
	}
	if frame := image.Rect(0, 0, ir.opts.Width, ir.opts.Height); ir.opts.Region != frame {
		// Auto exposure metered on the region alone would differ from tile to tile, so a region takes the exposure of the full frame.
		if ir.post.HasAutoExposure() {
			ev, err := ir.meterFullFrame(cam, dof, hasDOF)
			if err != nil {
				return nil, nil, err
			}
			ir.seedEV, ir.hasSeedEV = ev, true
		}
		w, h := float32(ir.opts.Width), float32(ir.opts.Height)
		regional := *cam
		regional.Projection.Region = scene3d.ProjectionRegion{
			MinX: float32(ir.opts.Region.Min.X) / w,
			MinY: float32(ir.opts.Region.Min.Y) / h,
			MaxX: float32(ir.opts.Region.Max.X) / w,
			MaxY: float32(ir.opts.Region.Max.Y) / h,
		}
		cam = &regional
	}
	if ir.taa && !linear {
		jittered := *cam
		dx, dy := render3d.HaltonJitter(ir.taaFrame)
		jittered.SetSubPixelJitter(dx, dy, float32(ir.opts.Width), float32(ir.opts.Height))
		cam = &jittered
		ir.taaFrame++
	}
	var stats render3d.RenderStats
	var err error
	if ir.opts.Lights != nil {
		stats, err = ir.r.Prepare(cam, *ir.opts.Lights)
	} else {
		stats, err = ir.r.PrepareScene(cam)
	}
	if err != nil {
		return nil, nil, err
	}
	ir.stats = &stats
	dev := ir.sr.Device()
	enc := dev.BeginEncoder()
	var hdrColor *gpu.Texture
	if ir.post != nil {
		hdrColor, err = ir.recordHDR(enc, cam, dof, hasDOF, linear)
	} else {
		err = ir.recordDirect(enc, cam, dof, hasDOF)
	}
	if err != nil {
		return nil, nil, err
	}
	// The SSAO depth prepass adds its draws to the plan's stats after PrepareScene returned them.
	*ir.stats = ir.r.Plan().Stats
	dev.Submit(enc.Finish())
	if linear {
		lin, err := ir.readLinear(hdrColor)
		return nil, lin, err
	}
	ir.sr.WaitIdle()
	if err := ir.sr.LastError(); err != nil {
		return nil, nil, err
	}
	src := ir.sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	if ir.opts.Shading.auxiliary() {
		return out, nil, nil
	}
	// When GPU LensPass ran on the full frame and FXAA is enabled, FXAAPostPass already
	// executed inside PostComposer before LensPass so film grain and chromatic aberration
	// are not blurred by a post-grain FXAA pass.
	if ir.fxaa && !ir.gpuLensActive() {
		out = render3d.ApplyFXAA(out, render3d.DefaultFXAAOptions())
	}
	if ir.built.Environment.HasLens && ir.isCroppedRegion() {
		out, err = ir.applyRegionLens(out)
		if err != nil {
			return nil, nil, err
		}
	}
	out, err = ir.applyScreenEffects(out)
	return out, nil, err
}

// meterFullFrame renders the whole frame from cam through a full-frame ImageRenderer that shares ir's scene and options and returns its converged auto exposure EV, so a Region render uses the exposure the full render has.
func (ir *ImageRenderer) meterFullFrame(cam *scene3d.Camera, dof render3d.DepthOfFieldConfig, hasDOF bool) (float32, error) {
	if ir.meter == nil {
		opts := ir.opts
		opts.Region = image.Rectangle{}
		// The scene was already sought to opts.Time when ir was created.
		opts.Time = 0
		opts.HDR = true
		meter, err := NewImageRenderer(ir.built, opts)
		if err != nil {
			return 0, fmt.Errorf("scenemodel: auto exposure full-frame meter: %w", err)
		}
		ir.meter = meter
	}
	m := ir.meter
	var prepErr error
	if m.opts.Lights != nil {
		_, prepErr = m.r.Prepare(cam, *m.opts.Lights)
	} else {
		_, prepErr = m.r.PrepareScene(cam)
	}
	if prepErr != nil {
		return 0, prepErr
	}
	dev := m.sr.Device()
	enc := dev.BeginEncoder()
	_, err := m.recordHDR(enc, cam, dof, hasDOF, false)
	if err != nil {
		return 0, err
	}
	dev.Submit(enc.Finish())
	m.sr.WaitIdle()
	if err := m.sr.LastError(); err != nil {
		return 0, err
	}
	st, err := m.post.AutoExposure().ReadState(dev)
	if err != nil {
		return 0, err
	}
	return st.EV, nil
}

// readLinear reads tex, the HDR path's color before the tone map, back from the submitted frame into a LinearImage.
func (ir *ImageRenderer) readLinear(tex *gpu.Texture) (*LinearImage, error) {
	var raw []byte
	var readErr error
	ir.sr.Device().ReadTexture(tex, gpu.TextureRegion{Width: uint32(ir.width), Height: uint32(ir.height)}, func(b []byte, err error) {
		raw, readErr = append([]byte(nil), b...), err
	})
	ir.sr.WaitIdle()
	if err := ir.sr.LastError(); err != nil {
		return nil, err
	}
	if readErr != nil {
		return nil, fmt.Errorf("scenemodel: linear readback: %w", readErr)
	}
	n := ir.width * ir.height
	lin := &LinearImage{Width: ir.width, Height: ir.height, RGBA: make([][4]float32, n)}
	switch format := ir.post.ColorFormat(); format {
	case gpu.FormatRGBA16Float:
		if len(raw) < n*8 {
			return nil, fmt.Errorf("scenemodel: linear readback returned %d bytes, want %d", len(raw), n*8)
		}
		for i := range lin.RGBA {
			for c := range 4 {
				lin.RGBA[i][c] = render3d.HalfToFloat32(binary.LittleEndian.Uint16(raw[i*8+c*2:]))
			}
		}
	case gpu.FormatRGBA8Unorm:
		if len(raw) < n*4 {
			return nil, fmt.Errorf("scenemodel: linear readback returned %d bytes, want %d", len(raw), n*4)
		}
		for i := range lin.RGBA {
			for c := range 4 {
				lin.RGBA[i][c] = float32(raw[i*4+c]) / 255
			}
		}
	default:
		return nil, fmt.Errorf("scenemodel: linear readback of HDR format %v is not supported", format)
	}
	return lin, nil
}

func (ir *ImageRenderer) applyScreenEffects(out *image.RGBA) (*image.RGBA, error) {
	if ir.built == nil || ir.built.Environment.ScreenEffects == nil || ir.built.Environment.ScreenEffects.Len() == 0 {
		return out, nil
	}
	full := image.Rect(0, 0, ir.opts.Width, ir.opts.Height)
	if ir.opts.Region == full {
		return ir.built.ApplyScreenEffects(out)
	}
	// Place the rendered region inside a full-frame canvas so screen-space effects stay centered on the full frame and match the same rectangle of a full render.
	canvas := image.NewRGBA(full)
	r := ir.opts.Region
	for y := range r.Dy() {
		srcRow := out.Pix[y*out.Stride : y*out.Stride+r.Dx()*4]
		dstOff := canvas.PixOffset(r.Min.X, r.Min.Y+y)
		copy(canvas.Pix[dstOff:dstOff+r.Dx()*4], srcRow)
	}
	applied, err := ir.built.ApplyScreenEffects(canvas)
	if err != nil {
		return nil, err
	}
	cropped := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := range r.Dy() {
		srcOff := applied.PixOffset(r.Min.X, r.Min.Y+y)
		dstRow := cropped.Pix[y*cropped.Stride : y*cropped.Stride+r.Dx()*4]
		copy(dstRow, applied.Pix[srcOff:srcOff+r.Dx()*4])
	}
	return cropped, nil
}

// ApplyScreenEffects runs the scene's CPU screen-effect chain on a display-referred frame after tone mapping. A nil scene, nil or empty frame, or a scene without screen effects returns frame unchanged.
func (b *Built) ApplyScreenEffects(frame *image.RGBA) (*image.RGBA, error) {
	if b == nil || b.Environment.ScreenEffects == nil || b.Environment.ScreenEffects.Len() == 0 || frame == nil || frame.Rect.Empty() {
		return frame, nil
	}
	return b.Environment.ScreenEffects.Reference(frame, frame.Rect.Dx(), frame.Rect.Dy(), b.Environment.ScreenEffectUniforms)
}

func (ir *ImageRenderer) isCroppedRegion() bool {
	return ir.opts.Region != image.Rect(0, 0, ir.opts.Width, ir.opts.Height)
}

func (ir *ImageRenderer) gpuLensActive() bool {
	return ir.built != nil && ir.built.Environment.HasLens && !ir.opts.Shading.auxiliary() && !ir.isCroppedRegion()
}

func (ir *ImageRenderer) applyRegionLens(out *image.RGBA) (*image.RGBA, error) {
	if ir.built == nil || !ir.built.Environment.HasLens || !ir.isCroppedRegion() {
		return out, nil
	}
	chain, uniforms := ir.built.Environment.LensChain(ir.lensFrame)
	if chain == nil {
		return out, nil
	}
	// Place the rendered region inside a full-frame canvas so radial lens effects and film grain
	// stay centered on the full frame and match the same rectangle of a full render.
	full := image.Rect(0, 0, ir.opts.Width, ir.opts.Height)
	canvas := image.NewRGBA(full)
	r := ir.opts.Region
	for y := range r.Dy() {
		srcRow := out.Pix[y*out.Stride : y*out.Stride+r.Dx()*4]
		dstOff := canvas.PixOffset(r.Min.X, r.Min.Y+y)
		copy(canvas.Pix[dstOff:dstOff+r.Dx()*4], srcRow)
	}
	applied, err := chain.Reference(canvas, full.Dx(), full.Dy(), uniforms)
	if err != nil {
		return nil, err
	}
	cropped := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := range r.Dy() {
		srcOff := applied.PixOffset(r.Min.X, r.Min.Y+y)
		dstRow := cropped.Pix[y*cropped.Stride : y*cropped.Stride+r.Dx()*4]
		copy(dstRow, applied.Pix[srcOff:srcOff+r.Dx()*4])
	}
	return cropped, nil
}

func (ir *ImageRenderer) ensureDirectSceneTarget(dev *gpu.Device) error {
	if ir.directSceneRT != nil && ir.directSceneRT.Valid() {
		return nil
	}
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "scenemodel.render_image.direct.scene",
		Width:       uint32(ir.width),
		Height:      uint32(ir.height),
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: ir.depthFormat,
		SampleCount: ir.opts.MSAA,
	})
	if err != nil {
		return err
	}
	ir.directSceneRT = rt
	return nil
}

func (ir *ImageRenderer) ensureDirectComposer(dev *gpu.Device) error {
	if ir.directComposer != nil && ir.directComposer.Valid() {
		return nil
	}
	comp, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        "scenemodel.render_image.direct.composer",
		Width:        uint32(ir.width),
		Height:       uint32(ir.height),
		HDRFormat:    gpu.FormatRGBA8Unorm,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		return err
	}
	ir.directComposer = comp
	return nil
}

// recordDirect records a frame drawn straight into the RGBA8 software swapchain, or through
// persistent PostComposer stages when SSR, depth of field, or unlit lens effects are active.
func (ir *ImageRenderer) recordDirect(enc *gpu.Encoder, cam *scene3d.Camera, dof render3d.DepthOfFieldConfig, hasDOF bool) error {
	r, dev := ir.r, ir.sr.Device()
	width, height := ir.width, ir.height
	hasSSR := ir.built.Environment.HasSSR && ir.opts.Shading == ShadingLit
	hasLens := ir.gpuLensActive()
	hasSMAA := ir.smaa
	hasTAA := ir.taa

	if !hasSSR && !hasDOF && !hasLens && !hasSMAA && !hasTAA {
		// Fast path: draw directly into the swapchain with zero offscreen passes.
		r.RecordShadows(enc)
		if err := r.RecordDepthPrepass(enc); err != nil {
			return err
		}
		if err := r.RecordPlanarReflections(enc, ir.clearColor(), nil); err != nil {
			return err
		}
		if err := r.RecordTransmissionBackground(enc, ir.clearColor(), nil); err != nil {
			return err
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: ir.clearColor()}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		if pass == nil {
			return errors.New("scenemodel: failed to begin render pass")
		}
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		return nil
	}

	if err := ir.ensureDirectSceneTarget(dev); err != nil {
		return err
	}
	if err := r.RecordDepthPrepass(enc); err != nil {
		return err
	}
	colorAtt := gpu.ColorAttachment{
		Texture:    ir.directSceneRT.Color,
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: ir.clearColor(),
	}
	if ir.directSceneRT.Resolve != nil {
		colorAtt.ResolveTarget = ir.directSceneRT.Resolve
		colorAtt.StoreOp = gpu.StoreDiscard
	}
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label:            "scenemodel.render_image.scene",
		ColorAttachments: []gpu.ColorAttachment{colorAtt},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: ir.directSceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})

	color := ir.directSceneRT.Color
	if ir.directSceneRT.Resolve != nil {
		color = ir.directSceneRT.Resolve
	}
	var depthTex *gpu.Texture
	if ir.opts.MSAA <= 1 {
		depthTex = ir.directSceneRT.Depth
	}
	if hasSSR {
		if !hasDOF && !hasLens && !hasSMAA && !hasTAA {
			return r.RecordPost(enc, color, depthTex, nil)
		}
		if ir.directSSRRT == nil || !ir.directSSRRT.Valid() {
			rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "scenemodel.render_image.ssr.out",
				Width:       uint32(width),
				Height:      uint32(height),
				ColorFormat: gpu.FormatRGBA8Unorm,
			})
			if err != nil {
				return err
			}
			ir.directSSRRT = rt
		}
		if err := r.RecordPost(enc, color, depthTex, ir.directSSRRT.Color); err != nil {
			return err
		}
		color = ir.directSSRRT.Color
	}

	if err := ir.ensureDirectComposer(dev); err != nil {
		return err
	}
	if hasDOF {
		if ir.directDoFPass == nil {
			dofPass, err := render3d.NewDepthOfFieldPass(nil, dev, render3d.DepthOfFieldPassOptions{
				Label:        "scenemodel.render_image.dof",
				Width:        uint32(width),
				Height:       uint32(height),
				ColorFormat:  gpu.FormatRGBA8Unorm,
				OutputFormat: gpu.FormatRGBA8Unorm,
				Config:       dof,
			})
			if err != nil {
				return err
			}
			ir.directDoFPass = render3d.NewDepthOfFieldPostPass(dofPass)
			if err := ir.directComposer.InsertPass(0, ir.directDoFPass); err != nil {
				_ = dofPass.Close()
				ir.directDoFPass = nil
				return err
			}
		} else if err := ir.directDoFPass.Pass().SetConfig(dof); err != nil {
			return err
		}
		ir.directDoFPass.SetEnabled(true)
	} else if ir.directDoFPass != nil {
		ir.directDoFPass.SetEnabled(false)
	}

	if hasLens {
		if ir.directLensPass == nil {
			lp, err := render3d.NewLensPass(nil, dev, render3d.LensPassOptions{
				Label:        "scenemodel.render_image.lens",
				TargetFormat: gpu.FormatRGBA8Unorm,
				Config:       ir.built.Environment.LensConfig(ir.lensFrame),
			})
			if err != nil {
				return err
			}
			ir.directLensPass = lp
			if err := ir.directComposer.AddPass(lp); err != nil {
				_ = lp.Close()
				ir.directLensPass = nil
				return err
			}
		}
		if ir.fxaa {
			if ir.directFXAAPass == nil {
				fxaaPass, err := render3d.NewFXAAPass(nil, dev, render3d.FXAAPassDesc{
					Label:        "scenemodel.render_image.fxaa",
					TargetFormat: gpu.FormatRGBA8Unorm,
					Options:      render3d.DefaultFXAAOptions(),
				})
				if err != nil {
					return err
				}
				ir.directFXAAPass = render3d.NewFXAAPostPass(fxaaPass)
				insertIdx := composerPassIndex(ir.directComposer, ir.directLensPass)
				if insertIdx < 0 {
					insertIdx = ir.directComposer.Len()
				}
				if err := ir.directComposer.InsertPass(insertIdx, ir.directFXAAPass); err != nil {
					_ = fxaaPass.Close()
					ir.directFXAAPass = nil
					return err
				}
			}
			ir.directFXAAPass.SetEnabled(true)
		} else if ir.directFXAAPass != nil {
			ir.directFXAAPass.SetEnabled(false)
		}
		ir.directLensPass.SetGrainFrame(ir.lensFrame)
		ir.directLensPass.SetEnabled(true)
	} else {
		if ir.directFXAAPass != nil {
			ir.directFXAAPass.SetEnabled(false)
		}
		if ir.directLensPass != nil {
			ir.directLensPass.SetEnabled(false)
		}
	}

	if hasSMAA {
		if ir.directSMAAPass == nil {
			smaaPass, err := render3d.NewSMAAPass(nil, dev, render3d.SMAAPassOptions{
				Label:        "scenemodel.render_image.smaa",
				Width:        uint32(width),
				Height:       uint32(height),
				TargetFormat: gpu.FormatRGBA8Unorm,
				Config:       render3d.DefaultSMAAConfig(),
			})
			if err != nil {
				return err
			}
			insertIdx := composerPassIndex(ir.directComposer, ir.directLensPass)
			if insertIdx < 0 {
				insertIdx = ir.directComposer.Len()
			}
			if err := ir.directComposer.InsertPass(insertIdx, smaaPass); err != nil {
				_ = smaaPass.Close()
				return err
			}
			ir.directSMAAPass = smaaPass
		}
		ir.directSMAAPass.SetEnabled(true)
	} else if ir.directSMAAPass != nil {
		ir.directSMAAPass.SetEnabled(false)
	}

	if hasTAA {
		if ir.directTAAPass == nil {
			taaPass, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
				Label:        "scenemodel.render_image.taa",
				Width:        uint32(width),
				Height:       uint32(height),
				ColorFormat:  gpu.FormatRGBA8Unorm,
				TargetFormat: gpu.FormatRGBA8Unorm,
				Config:       render3d.DefaultTAAConfig(),
			})
			if err != nil {
				return err
			}
			insertIdx := composerPassIndex(ir.directComposer, ir.directLensPass)
			if insertIdx < 0 {
				insertIdx = ir.directComposer.Len()
			}
			if err := ir.directComposer.InsertPass(insertIdx, taaPass); err != nil {
				_ = taaPass.Close()
				return err
			}
			ir.directTAAPass = taaPass
		}
		ir.directTAAPass.SetEnabled(true)
	} else if ir.directTAAPass != nil {
		ir.directTAAPass.SetEnabled(false)
	}

	ir.directComposer.BeginFrame()
	if hasTAA && ir.directTAAPass != nil {
		if err := ir.directTAAPass.ApplyCamera(cam); err != nil {
			return err
		}
	}
	return ir.directComposer.Execute(dev, enc, render3d.PostFrameInputs{
		SceneColor: color,
		Depth:      depthTex,
		DstColor:   nil,
		Camera:     render3d.PostCameraUniformsFromCamera(cam),
		FrameIndex: uint32(ir.lensFrame),
	})
}

func composerPassIndex(c *render3d.PostComposer, target render3d.PostPass) int {
	if c == nil || target == nil {
		return -1
	}
	for i, p := range c.Passes() {
		if p == target {
			return i
		}
	}
	return -1
}

// recordHDR records a frame into the PostTarget's linear HDR target and executes the unified
// PostComposer pass list (SSR -> DoF -> Bloom -> AutoExposure -> ToneMap -> Lens -> swapchain)
// using persistent GPU passes and targets with zero per-frame pass recreation. When linear is
// true, it runs only the pre-tonemap linear HDR stages and returns the linear texture for readback.
func (ir *ImageRenderer) recordHDR(enc *gpu.Encoder, cam *scene3d.Camera, dof render3d.DepthOfFieldConfig, hasDOF, linear bool) (*gpu.Texture, error) {
	r, post, dev := ir.r, ir.post, ir.sr.Device()
	if err := r.RecordDepthPrepass(enc); err != nil {
		return nil, err
	}
	r.RecordScene(enc, post.RenderPassDesc(ir.clearColor()))
	color := post.HDRTarget().ColorTexture()
	w, h := post.HDRTarget().Width(), post.HDRTarget().Height()

	if r.HasSSR() {
		if ir.hdrSSRRT == nil || !ir.hdrSSRRT.Valid() {
			rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "scenemodel.render_image.ssr.out",
				Width:       w,
				Height:      h,
				ColorFormat: post.ColorFormat(),
			})
			if err != nil {
				return nil, err
			}
			ir.hdrSSRRT = rt
		}
		if err := r.RecordPost(enc, color, post.DepthTexture(), ir.hdrSSRRT.Color); err != nil {
			return nil, err
		}
		color = ir.hdrSSRRT.Color
	}

	// Lazily attach a persistent DepthOfFieldPostPass ahead of Bloom / AutoExposure / ToneMap
	// and right after TAA (when enabled) so DoF and Bloom consume temporally antialiased HDR color.
	if hasDOF {
		if ir.hdrDoFPass == nil {
			dofPass, err := render3d.NewDepthOfFieldPass(nil, dev, render3d.DepthOfFieldPassOptions{
				Label:        "scenemodel.render_image.dof",
				Width:        w,
				Height:       h,
				ColorFormat:  post.ColorFormat(),
				OutputFormat: post.ColorFormat(),
				Config:       dof,
			})
			if err != nil {
				return nil, err
			}
			ir.hdrDoFPass = render3d.NewDepthOfFieldPostPass(dofPass)
			insertIdx := 0
			if taaIdx := composerPassIndex(post.Composer(), ir.hdrTAAPass); taaIdx >= 0 {
				insertIdx = taaIdx + 1
			}
			if err := post.Composer().InsertPass(insertIdx, ir.hdrDoFPass); err != nil {
				_ = dofPass.Close()
				ir.hdrDoFPass = nil
				return nil, err
			}
		} else if err := ir.hdrDoFPass.Pass().SetConfig(dof); err != nil {
			return nil, err
		}
		ir.hdrDoFPass.SetEnabled(true)
	} else if ir.hdrDoFPass != nil {
		ir.hdrDoFPass.SetEnabled(false)
	}

	// Keep Bloom disabled inside the composer if its intensity is non-positive, matching ApplyBloom.
	if post.bloomPass != nil {
		post.bloomPass.SetEnabled(post.bloom.Config().Intensity > 0)
	}

	var depthTex *gpu.Texture
	if post.SampleCount() <= 1 {
		depthTex = post.DepthTexture()
	}

	// When both FXAA and full-frame GPU LensPass are active, run FXAA inside PostComposer
	// right before LensPass so film grain and chromatic aberration are not blurred by FXAA.
	gpuLens := ir.gpuLensActive() && post.lens != nil
	if ir.fxaa && gpuLens {
		if ir.hdrFXAAPass == nil {
			fxaaPass, err := render3d.NewFXAAPass(nil, dev, render3d.FXAAPassDesc{
				Label:        "scenemodel.render_image.fxaa",
				TargetFormat: gpu.FormatRGBA8Unorm,
				Options:      render3d.DefaultFXAAOptions(),
			})
			if err != nil {
				return nil, err
			}
			ir.hdrFXAAPass = render3d.NewFXAAPostPass(fxaaPass)
			insertIdx := composerPassIndex(post.Composer(), post.lens)
			if insertIdx < 0 {
				insertIdx = post.Composer().Len()
			}
			if err := post.Composer().InsertPass(insertIdx, ir.hdrFXAAPass); err != nil {
				_ = fxaaPass.Close()
				ir.hdrFXAAPass = nil
				return nil, err
			}
		}
		ir.hdrFXAAPass.SetEnabled(true)
	} else if ir.hdrFXAAPass != nil {
		ir.hdrFXAAPass.SetEnabled(false)
	}

	if ir.smaa {
		if ir.hdrSMAAPass == nil {
			smaaPass, err := render3d.NewSMAAPass(nil, dev, render3d.SMAAPassOptions{
				Label:        "scenemodel.render_image.smaa",
				Width:        w,
				Height:       h,
				TargetFormat: gpu.FormatRGBA8Unorm,
				Config:       render3d.DefaultSMAAConfig(),
			})
			if err != nil {
				return nil, err
			}
			insertIdx := composerPassIndex(post.Composer(), post.lens)
			if insertIdx < 0 {
				insertIdx = post.Composer().Len()
			}
			if err := post.Composer().InsertPass(insertIdx, smaaPass); err != nil {
				_ = smaaPass.Close()
				return nil, err
			}
			ir.hdrSMAAPass = smaaPass
		}
		ir.hdrSMAAPass.SetEnabled(true)
	} else if ir.hdrSMAAPass != nil {
		ir.hdrSMAAPass.SetEnabled(false)
	}

	if ir.taa {
		if ir.hdrTAAPass == nil {
			taaPass, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
				Label:        "scenemodel.render_image.taa",
				Width:        w,
				Height:       h,
				ColorFormat:  post.ColorFormat(),
				TargetFormat: post.ColorFormat(),
				Config:       render3d.DefaultTAAConfig(),
			})
			if err != nil {
				return nil, err
			}
			// Insert at index 0 (right after SSR, ahead of DoF, Bloom, AutoExposure, and ToneMap)
			// so downstream HDR passes consume temporally antialiased radiance.
			if err := post.Composer().InsertPass(0, taaPass); err != nil {
				_ = taaPass.Close()
				return nil, err
			}
			ir.hdrTAAPass = taaPass
		}
		ir.hdrTAAPass.SetEnabled(true)
	} else if ir.hdrTAAPass != nil {
		ir.hdrTAAPass.SetEnabled(false)
	}

	if linear {
		hasPreToneMap := hasDOF || (post.bloomPass != nil && post.bloomPass.Enabled())
		if !hasPreToneMap {
			return color, nil
		}
		if ir.hdrLinearOutRT == nil || !ir.hdrLinearOutRT.Valid() {
			rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "scenemodel.render_image.linear.out",
				Width:       w,
				Height:      h,
				ColorFormat: post.ColorFormat(),
			})
			if err != nil {
				return nil, err
			}
			ir.hdrLinearOutRT = rt
		}
		// Run only pre-tonemap stages into the persistent linear HDR readback target.
		var prevAutoExp, prevToneMap, prevTAA, prevFXAA, prevSMAA, prevLens bool
		if post.autoExpPass != nil {
			prevAutoExp = post.autoExpPass.Enabled()
			post.autoExpPass.SetEnabled(false)
		}
		if post.tonemapPass != nil {
			prevToneMap = post.tonemapPass.Enabled()
			post.tonemapPass.SetEnabled(false)
		}
		if ir.hdrTAAPass != nil {
			prevTAA = ir.hdrTAAPass.Enabled()
			ir.hdrTAAPass.SetEnabled(false)
		}
		if ir.hdrFXAAPass != nil {
			prevFXAA = ir.hdrFXAAPass.Enabled()
			ir.hdrFXAAPass.SetEnabled(false)
		}
		if ir.hdrSMAAPass != nil {
			prevSMAA = ir.hdrSMAAPass.Enabled()
			ir.hdrSMAAPass.SetEnabled(false)
		}
		if post.lens != nil {
			prevLens = post.lens.Enabled()
			post.lens.SetEnabled(false)
		}
		defer func() {
			if post.autoExpPass != nil {
				post.autoExpPass.SetEnabled(prevAutoExp)
			}
			if post.tonemapPass != nil {
				post.tonemapPass.SetEnabled(prevToneMap)
			}
			if ir.hdrTAAPass != nil {
				ir.hdrTAAPass.SetEnabled(prevTAA)
			}
			if ir.hdrFXAAPass != nil {
				ir.hdrFXAAPass.SetEnabled(prevFXAA)
			}
			if ir.hdrSMAAPass != nil {
				ir.hdrSMAAPass.SetEnabled(prevSMAA)
			}
			if post.lens != nil {
				post.lens.SetEnabled(prevLens)
			}
		}()
		post.BeginFrame()
		if err := post.ExecuteInputs(enc, render3d.PostFrameInputs{
			SceneColor:   color,
			Depth:        depthTex,
			DstColor:     ir.hdrLinearOutRT.Color,
			Camera:       render3d.PostCameraUniformsFromCamera(cam),
			LinearOutput: true,
		}); err != nil {
			return nil, err
		}
		return ir.hdrLinearOutRT.Color, nil
	}

	// Each frame is metered on its own, so a frame's exposure does not depend on which frames were rendered before it or in what order. A region applies the full frame's EV: with zero elapsed time, adaptation seeded by ResetToEV stays at that EV.
	if post.autoExpPass != nil {
		if ir.hasSeedEV {
			ir.hasSeedEV = false
			post.AutoExposure().ResetToEV(ir.seedEV)
			post.autoExpPass.SetConverge(false)
		} else {
			post.autoExpPass.SetConverge(true)
		}
	}
	if post.lens != nil {
		post.lens.SetEnabled(gpuLens)
		if gpuLens {
			post.SetLensFrame(ir.lensFrame)
		}
	}
	post.BeginFrame()
	if ir.taa && ir.hdrTAAPass != nil {
		if err := ir.hdrTAAPass.ApplyCamera(cam); err != nil {
			return nil, err
		}
	}
	if err := post.ExecuteInputs(enc, render3d.PostFrameInputs{
		SceneColor: color,
		Depth:      depthTex,
		DstColor:   nil,
		Camera:     render3d.PostCameraUniformsFromCamera(cam),
		DeltaTime:  0,
		FrameIndex: uint32(ir.lensFrame),
	}); err != nil {
		return nil, err
	}
	return color, nil
}
