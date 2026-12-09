package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// RenderImageOptions configures RenderImage and NewImageRenderer.
type RenderImageOptions struct {
	Width, Height int
	CameraID      string
	Shading       Shading
	// MSAA is the number of samples per pixel, 1 or 4. 0 takes the count the antialiasing mode asks for (4 for msaa2x and msaa4x, which the software device promotes to its 4x, and 1 otherwise), or 1 when the scene has screen-space reflections or a depth of field camera, which need single-sampled targets.
	MSAA int
	// Antialiasing overrides the scene's environment.antialiasing: "none", "fxaa", "msaa2x" or "msaa4x". Empty takes the scene's mode. fxaa runs render3d.ApplyFXAA over the tone-mapped frame before screen effects (with Region, its pixels at the region's border read the region's edge instead of the pixels past it); the msaa modes set the sample count when MSAA is 0.
	Antialiasing string
	// TransparentBackground clears the frame to transparent black (0, 0, 0, 0) instead of the sky or background color and skips drawing the sky, so pixels with no geometry have alpha 0 for compositing (Blender's Film > Transparent). The color channels are straight, not premultiplied: an opaque surface keeps alpha 1 and its colors, and the tone map, FXAA and screen effects carry alpha through unchanged. Refraction through transmissive materials sees the transparent background too.
	TransparentBackground bool
	// HDR renders the scene into a linear HDR target and resolves it with a PostTarget, which applies environment.glow bloom, color adjustments and LUT. RenderImage and NewImageRenderer take this path by themselves when the scene's environment needs a tone map pass (Environment.RequiresToneMapPass, including environment.adjustments and environment.glow) or declares fog volumes / smoke domains; without one it stays within 2/255 per channel of the default in-shader tone map. It needs ShadingLit.
	HDR bool
	// Time optionally seeks any simulated smoke domains in the scene to this timeline time before rendering.
	Time time.Duration
	// Region renders only this rectangle of the Width x Height frame, in its pixels, like Blender's render region with "Crop to Render Region". The returned image has bounds image.Rect(0, 0, Region.Dx(), Region.Dy()) and its pixels match the same rectangle of the full render: the camera keeps the full frame's aspect, level of detail and shadows are chosen for the full frame, and only the region's pixels are rasterized. The zero value renders the whole frame; any other rectangle must be non-empty and lie inside the frame.
	Region image.Rectangle
}

// normalize fills in the defaults and resolves a zero Region to the whole frame.
func (opts *RenderImageOptions) normalize() error {
	if opts.Width <= 0 {
		opts.Width = 1280
	}
	if opts.Height <= 0 {
		opts.Height = 720
	}
	if opts.MSAA < 0 {
		opts.MSAA = 1
	}
	if _, ok := imageAAModes[opts.Antialiasing]; !ok {
		return fmt.Errorf("scenemodel: render antialiasing %q is not none, fxaa, msaa2x or msaa4x", opts.Antialiasing)
	}
	frame := image.Rect(0, 0, opts.Width, opts.Height)
	if opts.Region == (image.Rectangle{}) {
		opts.Region = frame
	} else if opts.Region.Empty() || !opts.Region.In(frame) {
		return fmt.Errorf("scenemodel: render region %v is empty or outside the %dx%d frame", opts.Region, opts.Width, opts.Height)
	}
	return nil
}

// imageAAModes maps RenderImageOptions.Antialiasing to its mode; "" takes the scene's.
var imageAAModes = map[string]render3d.AAMode{"": render3d.AANone, "none": render3d.AANone, "fxaa": render3d.AAFXAA, "msaa2x": render3d.AAMSAA2x, "msaa4x": render3d.AAMSAA4x}

// RenderImage builds a scene and renders one deterministic frame with the software GPU.
// The scene must contain a visible 3D camera unless CameraID names one explicitly.
func RenderImage(doc *sceneformat.SceneDoc, assets ModelResolver, opts RenderImageOptions) (*image.RGBA, error) {
	if doc == nil {
		return nil, errors.New("scenemodel: nil scene")
	}
	if err := opts.normalize(); err != nil {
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

// ImageRenderer renders one already-built scene repeatedly into software images. It owns the software device, the scene Renderer and, on the HDR path, the PostTarget, so a caller rendering a frame sequence builds the scene and its GPU resources once and changes node poses or the camera between frames. Each frame is drawn exactly as RenderImage draws it, including Region, screen-space reflections and, through RenderSceneCamera, the camera's depth of field.
type ImageRenderer struct {
	sr    *gpu.SoftwareRenderer
	post  *PostTarget
	r     *Renderer
	built *Built
	opts  RenderImageOptions
	// width and height are the software target's size, the size of opts.Region.
	width, height int
	depthFormat   gpu.TextureFormat
	// aa is the antialiasing mode in effect: opts.Antialiasing, or the scene's.
	aa render3d.AAMode
	// stats are the render statistics of the last frame Render or RenderSceneCamera drew.
	stats render3d.RenderStats
}

// NewImageRenderer creates a reusable software renderer for built. It takes the HDR path when opts.HDR is set or when the scene's environment needs a tone map pass or declares fog volumes / smoke domains and opts.Shading is ShadingLit, as RenderImage does. The caller must Close it.
func NewImageRenderer(built *Built, opts RenderImageOptions) (*ImageRenderer, error) {
	if built == nil {
		return nil, errors.New("scenemodel: nil built scene")
	}
	if err := opts.normalize(); err != nil {
		return nil, err
	}
	if opts.Time > 0 {
		built.SeekTime(opts.Time)
	}
	hasVolumes := len(built.FogVolumes) > 0 || len(built.SmokeDomains) > 0
	aa := built.Environment.Antialiasing
	if opts.Antialiasing != "" {
		aa = imageAAModes[opts.Antialiasing]
	}
	if opts.MSAA == 0 {
		opts.MSAA = 1
		// The software device takes 1 or 4 samples, as render3d.ClampSampleCount gives on a device with 4x MSAA; SSR and depth of field read single-sampled targets.
		if aa.SampleCount() > 1 && !(built.Environment.HasSSR && opts.Shading == ShadingLit) && !anyCameraHasDOF(built) {
			opts.MSAA = 4
		}
	}
	// render3d.SSRPass reads single-sampled color and depth textures, which the image renderer does not resolve from MSAA attachments, so refuse the combination SSR cannot support.
	if built.Environment.HasSSR && opts.MSAA > 1 {
		return nil, errors.New("scenemodel: SSR requires MSAA=1")
	}
	ir := &ImageRenderer{built: built, opts: opts, width: opts.Region.Dx(), height: opts.Region.Dy(), depthFormat: gpu.FormatDepth24Plus, aa: aa}
	// Depth of field, SSR, fog volumes, and smoke domains sample the depth buffer, which needs a Depth32Float target. The format is fixed for the renderer's lifetime, so it is chosen for any camera object that may be drawn with depth of field.
	if (built.Environment.HasSSR && opts.Shading == ShadingLit) || anyCameraHasDOF(built) || hasVolumes {
		ir.depthFormat = gpu.FormatDepth32Float
	}
	var err error
	if opts.HDR || ((built.Environment.RequiresToneMapPass() || hasVolumes) && opts.Shading == ShadingLit) {
		err = ir.initHDR()
	} else {
		err = ir.initDirect()
	}
	if err != nil {
		ir.Close()
		return nil, err
	}
	ir.r.SetViewport(float32(ir.width), float32(ir.height))
	ir.r.hideSky = opts.TransparentBackground
	return ir, nil
}

// clearColor is the color the frame clears to: transparent black with TransparentBackground, else the renderer's background (the sky color of a sky: color scene).
func (ir *ImageRenderer) clearColor() core.Color {
	if ir.opts.TransparentBackground {
		return core.Color(0)
	}
	return ir.r.ClearColor(core.RGB(0x000000))
}

func anyCameraHasDOF(built *Built) bool {
	for _, c := range built.Cameras {
		if _, ok := c.DepthOfField(nil, 1); ok {
			return true
		}
	}
	return false
}

func (ir *ImageRenderer) initDirect() error {
	opts := ir.opts
	ir.sr = gpu.NewSoftwareRendererWithConfig(ir.width, ir.height, gpu.FormatRGBA8Unorm, ir.depthFormat, opts.MSAA)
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
	ir.sr = gpu.NewSoftwareRendererWithConfig(ir.width, ir.height, gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, 1)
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

// Close releases the renderer, the post target and the software device.
func (ir *ImageRenderer) Close() {
	if ir == nil {
		return
	}
	if ir.r != nil {
		ir.r.Close()
		ir.r = nil
	}
	if ir.post != nil {
		ir.post.Close()
		ir.post = nil
	}
	if ir.sr != nil {
		ir.sr.Close()
		ir.sr = nil
	}
}

func imageCameraObject(built *Built, cameraID string) (*Camera, error) {
	if cameraID != "" {
		for _, c := range built.Cameras {
			if c != nil && c.Object == cameraID {
				return c, nil
			}
		}
		return nil, errors.New("scenemodel: camera not found: " + cameraID)
	}
	c, ok := built.ActiveCameraObject()
	if !ok {
		return nil, errors.New("scenemodel: scene has no active camera")
	}
	return c, nil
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
	cam := c.SceneCamera(float32(ir.opts.Width) / float32(ir.opts.Height))
	dof, hasDOF := c.DepthOfField(cam, 1)
	out, _, err := ir.render(cam, dof, hasDOF, false)
	return out, err
}

// Render draws the built scene's current pose from cam, such as a camera a timeline posed, and returns a copy of the frame. cam is not a scene camera object, so no depth of field applies; use RenderSceneCamera for the scene's own camera. cam is not modified.
func (ir *ImageRenderer) Render(cam *scene3d.Camera) (*image.RGBA, error) {
	if ir == nil || ir.r == nil {
		return nil, errors.New("scenemodel: image renderer is closed")
	}
	if cam == nil {
		return nil, errors.New("scenemodel: nil camera")
	}
	out, _, err := ir.render(cam, render3d.DepthOfFieldConfig{}, false, false)
	return out, err
}

// LinearImage is a linear-light RGBA frame with one float32 per channel, row-major and top row first, as RenderLinear reads it back.
type LinearImage struct {
	Width, Height int
	// Pix holds four values per pixel: linear red, green and blue, which may exceed 1, and alpha.
	Pix []float32
}

// At returns the red, green, blue and alpha of pixel (x, y).
func (img *LinearImage) At(x, y int) (r, g, b, a float32) {
	i := (y*img.Width + x) * 4
	return img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]
}

// RenderLinear draws the built scene's current pose from cam as Render does and returns the frame's linear HDR color before the tone map: the scene after screen-space reflections and bloom, before exposure, the tone map operator, color adjustments, the LUT, FXAA and screen effects. Passing each pixel through render3d.ApplyToneMapWithLUT with ToneMap gives the RGBA8 frame Render returns, within the rounding of the 16-bit float target. It needs the HDR path (RenderImageOptions.HDR, or a scene whose environment takes it); on the direct path the scene draws straight into an 8-bit display-referred target and RenderLinear returns an error. Alpha follows TransparentBackground as in Render.
func (ir *ImageRenderer) RenderLinear(cam *scene3d.Camera) (*LinearImage, error) {
	if ir == nil || ir.r == nil {
		return nil, errors.New("scenemodel: image renderer is closed")
	}
	if cam == nil {
		return nil, errors.New("scenemodel: nil camera")
	}
	if ir.post == nil {
		return nil, errors.New("scenemodel: RenderLinear needs the HDR path; set RenderImageOptions.HDR")
	}
	_, lin, err := ir.render(cam, render3d.DepthOfFieldConfig{}, false, true)
	return lin, err
}

// ToneMap returns the tone map, exposure and color adjustments the HDR path applies to the linear frame RenderLinear returns, with its LUT in Adjust.LUT, and false on the direct path.
func (ir *ImageRenderer) ToneMap() (render3d.ToneMapOptions, bool) {
	if ir == nil || ir.post == nil {
		return render3d.ToneMapOptions{}, false
	}
	return ir.post.ToneMap(), true
}

// render draws one frame from cam. With wantLinear it reads back the HDR path's linear color instead of the display image.
func (ir *ImageRenderer) render(cam *scene3d.Camera, dof render3d.DepthOfFieldConfig, hasDOF, wantLinear bool) (*image.RGBA, *LinearImage, error) {
	// Blurring would blend neighboring depth, normal or object ID values into ones no surface has, so the auxiliary passes keep one exact value per pixel without the camera's depth of field.
	if ir.opts.Shading.auxiliary() {
		hasDOF = false
	}
	if hasDOF && ir.opts.MSAA > 1 {
		return nil, nil, errors.New("scenemodel: depth of field requires MSAA 1")
	}
	if frame := image.Rect(0, 0, ir.opts.Width, ir.opts.Height); ir.opts.Region != frame {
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
	stats, err := ir.r.PrepareScene(cam)
	if err != nil {
		return nil, nil, err
	}
	ir.stats = stats
	dev := ir.sr.Device()
	enc := dev.BeginEncoder()
	// Per-frame passes and targets close only after the encoder is submitted and the device has finished with them.
	var closers []func() error
	defer func() {
		for _, c := range closers {
			_ = c()
		}
	}()
	var linear *gpu.Texture
	if ir.post != nil {
		linear, closers, err = ir.recordHDR(enc, dof, hasDOF)
	} else {
		closers, err = ir.recordDirect(enc, dof, hasDOF)
	}
	if err != nil {
		return nil, nil, err
	}
	dev.Submit(enc.Finish())
	ir.sr.WaitIdle()
	if err := ir.sr.LastError(); err != nil {
		return nil, nil, err
	}
	if wantLinear {
		lin, err := ir.readLinear(linear)
		return nil, lin, err
	}
	src := ir.sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	if ir.opts.Shading.auxiliary() {
		return out, nil, nil
	}
	if ir.aa.UsesFXAA() {
		out = render3d.ApplyFXAA(out, render3d.FXAAOptions{})
	}
	out, err = ir.applyScreenEffects(out)
	return out, nil, err
}

// readLinear reads tex, the HDR path's linear color in the post target's color format, back into a LinearImage.
func (ir *ImageRenderer) readLinear(tex *gpu.Texture) (*LinearImage, error) {
	if tex == nil {
		return nil, errors.New("scenemodel: no linear target to read")
	}
	var data []byte
	var readErr error
	done := false
	ir.sr.Device().ReadTexture(tex, gpu.TextureRegion{Width: uint32(ir.width), Height: uint32(ir.height)}, func(b []byte, err error) {
		data, readErr, done = b, err, true
	})
	ir.sr.WaitIdle()
	if readErr != nil {
		return nil, readErr
	}
	if !done {
		return nil, errors.New("scenemodel: linear readback did not complete")
	}
	n := ir.width * ir.height
	img := &LinearImage{Width: ir.width, Height: ir.height, Pix: make([]float32, n*4)}
	switch ir.post.ColorFormat() {
	case gpu.FormatRGBA16Float:
		if len(data) < n*8 {
			return nil, fmt.Errorf("scenemodel: linear readback returned %d bytes for %d pixels", len(data), n)
		}
		for i := range img.Pix {
			img.Pix[i] = float16ToFloat32(binary.LittleEndian.Uint16(data[i*2:]))
		}
	case gpu.FormatRGBA8Unorm:
		if len(data) < n*4 {
			return nil, fmt.Errorf("scenemodel: linear readback returned %d bytes for %d pixels", len(data), n)
		}
		for i := range img.Pix {
			img.Pix[i] = float32(data[i]) / 255
		}
	default:
		return nil, fmt.Errorf("scenemodel: cannot read back linear color format %v", ir.post.ColorFormat())
	}
	return img, nil
}

// float16ToFloat32 decodes an IEEE 754 half-precision value.
func float16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := int32(h>>10) & 0x1f
	mant := uint32(h) & 0x3ff
	switch {
	case exp == 0 && mant == 0:
		return math.Float32frombits(sign)
	case exp == 0:
		// Subnormal: normalize the mantissa.
		e := int32(-14)
		for mant&0x400 == 0 {
			mant <<= 1
			e--
		}
		mant &= 0x3ff
		return math.Float32frombits(sign | uint32(e+127)<<23 | mant<<13)
	case exp == 31:
		return math.Float32frombits(sign | 0xff<<23 | mant<<13)
	}
	return math.Float32frombits(sign | uint32(exp-15+127)<<23 | mant<<13)
}

// LastStats returns the render statistics, such as culled and visible items, draw calls and triangles, of the frame the last Render, RenderSceneCamera or RenderLinear call drew, as Renderer.PrepareScene returned them. It is the zero value before the first frame.
func (ir *ImageRenderer) LastStats() render3d.RenderStats {
	if ir == nil {
		return render3d.RenderStats{}
	}
	return ir.stats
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

// recordDirect records a frame drawn straight into the RGBA8 software swapchain, with SSR and/or depth of field when the scene asks for them.
func (ir *ImageRenderer) recordDirect(enc *gpu.Encoder, dof render3d.DepthOfFieldConfig, hasDOF bool) (closers []func() error, err error) {
	r, dev := ir.r, ir.sr.Device()
	width, height := ir.width, ir.height
	hasSSR := ir.built.Environment.HasSSR && ir.opts.Shading == ShadingLit
	if hasSSR {
		sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "scenemodel.render_image.ssr.scene",
			Width:       uint32(width),
			Height:      uint32(height),
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: ir.depthFormat,
		})
		if err != nil {
			return closers, err
		}
		closers = append(closers, sceneRT.Close)
		if err := r.RecordDepthPrepass(enc); err != nil {
			return closers, err
		}
		r.RecordScene(enc, gpu.RenderPassDesc{
			Label:            "scenemodel.render_image.scene",
			ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: ir.clearColor()}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		if !hasDOF {
			return closers, r.RecordPost(enc, sceneRT.Color, sceneRT.Depth, nil)
		}
		ssrRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "scenemodel.render_image.ssr.out",
			Width:       uint32(width),
			Height:      uint32(height),
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			return closers, err
		}
		closers = append(closers, ssrRT.Close)
		if err := r.RecordPost(enc, sceneRT.Color, sceneRT.Depth, ssrRT.Color); err != nil {
			return closers, err
		}
		dofPass, err := render3d.NewDepthOfFieldPass(nil, dev, render3d.DepthOfFieldPassOptions{
			Label:        "scenemodel.render_image.dof",
			Width:        uint32(width),
			Height:       uint32(height),
			ColorFormat:  gpu.FormatRGBA8Unorm,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config:       dof,
		})
		if err != nil {
			return closers, err
		}
		closers = append(closers, dofPass.Close)
		return closers, dofPass.Apply(dev, enc, ssrRT.Color, sceneRT.Depth, nil)
	}
	var post *render3d.PostStack3D
	if hasDOF {
		post, err = render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
			Width: uint32(width), Height: uint32(height),
			ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
			OutputFormat: gpu.FormatRGBA8Unorm, EnableDoF: true, DoF: dof,
		})
		if err != nil {
			return closers, err
		}
		closers = append(closers, post.Close)
	}
	// Same order as the editor viewport: the shadow maps are recorded before the main pass samples them, and a `sky: color` scene clears to its sky color.
	r.RecordShadows(enc)
	if err := r.RecordDepthPrepass(enc); err != nil {
		return closers, err
	}
	if err := r.RecordTransmissionBackground(enc, ir.clearColor(), nil); err != nil {
		return closers, err
	}
	var pass *gpu.RenderPass
	if post != nil {
		pass = post.BeginScenePass(enc, ir.clearColor())
	} else {
		pass = enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: ir.clearColor()}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
	}
	if pass == nil {
		return closers, errors.New("scenemodel: failed to begin render pass")
	}
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	if post != nil {
		return closers, post.ApplyScene(dev, enc, nil)
	}
	return closers, nil
}

// recordHDR records a frame into the PostTarget's linear HDR target, runs SSR, depth of field and/or bloom there, then tone-maps and grades it into the RGBA8 software swapchain. linear is the texture the tone map reads: the scene's linear color after those passes.
func (ir *ImageRenderer) recordHDR(enc *gpu.Encoder, dof render3d.DepthOfFieldConfig, hasDOF bool) (linear *gpu.Texture, closers []func() error, err error) {
	r, post, dev := ir.r, ir.post, ir.sr.Device()
	if err := r.RecordDepthPrepass(enc); err != nil {
		return nil, closers, err
	}
	r.RecordScene(enc, post.RenderPassDesc(ir.clearColor()))
	color := post.HDRTarget().ColorTexture()
	w, h := post.HDRTarget().Width(), post.HDRTarget().Height()
	if r.HasSSR() {
		ssrOut, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "scenemodel.render_image.ssr.out", Width: w, Height: h, ColorFormat: post.ColorFormat()})
		if err != nil {
			return nil, closers, err
		}
		closers = append(closers, ssrOut.Close)
		if err := r.RecordPost(enc, color, post.DepthTexture(), ssrOut.Color); err != nil {
			return nil, closers, err
		}
		color = ssrOut.Color
	}
	if hasDOF {
		dofPass, err := render3d.NewDepthOfFieldPass(nil, dev, render3d.DepthOfFieldPassOptions{Label: "scenemodel.render_image.dof", Width: w, Height: h, ColorFormat: post.ColorFormat(), OutputFormat: post.ColorFormat(), Config: dof})
		if err != nil {
			return nil, closers, err
		}
		closers = append(closers, dofPass.Close)
		blurred, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "scenemodel.render_image.dof.out", Width: w, Height: h, ColorFormat: post.ColorFormat()})
		if err != nil {
			return nil, closers, err
		}
		closers = append(closers, blurred.Close)
		if err := dofPass.Apply(dev, enc, color, post.DepthTexture(), blurred.Color); err != nil {
			return nil, closers, err
		}
		color = blurred.Color
	}
	if post.HasBloom() {
		color, err = post.ApplyBloom(enc, color)
		if err != nil {
			return nil, closers, err
		}
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if pass == nil {
		return nil, closers, errors.New("scenemodel: failed to begin render pass")
	}
	if err := post.ResolveTexture(pass, color); err != nil {
		pass.End()
		return nil, closers, err
	}
	pass.End()
	return color, closers, nil
}
