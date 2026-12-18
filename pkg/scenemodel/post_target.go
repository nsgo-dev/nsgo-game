package scenemodel

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// PostTargetOptions configures NewPostTarget.
type PostTargetOptions struct {
	// Label names the target's textures, pipeline and LUT in GPU capture tools; empty uses "scenemodel.post".
	Label string
	// Width and Height are the HDR target's size in physical pixels. Both must be positive.
	Width, Height int
	// SampleCount is the MSAA sample count of the scene pass (1 or 4); 0 means 1. The HDR target falls back to 1 on a device without 4x MSAA, so compare PostTarget.SampleCount with the count you asked for.
	SampleCount int
	// TargetFormat is the color format of the pass Resolve draws into; gpu.FormatUndefined uses the device's surface format.
	TargetFormat gpu.TextureFormat
	// DepthFormat is the format of the HDR target's depth texture; gpu.FormatUndefined uses gpu.FormatDepth24Plus.
	DepthFormat gpu.TextureFormat
	// Retained opts the target's GPU resources into automatic recreation after a device loss.
	Retained bool
}

// PostTarget renders a Built scene through a linear HDR intermediate, runs render3d.BloomPass when the environment enables glow, meters it with render3d.AutoExposurePass when the environment enables auto exposure, and resolves the result to display with render3d.ToneMapPass, applying the environment's tone mapping operator, exposure and color adjustments (brightness, contrast, saturation and the LUT), which the in-shader tone map of a Renderer drawing straight to the screen leaves out.
//
// Create the Renderer with RendererOptions.LinearOutput set, ColorFormat set to ColorFormat and DepthFormat set to DepthFormat, record the scene with Renderer.RecordScene (or DrawSky and Draw) into a pass begun from RenderPassDesc, optionally call ApplyBloom before the display pass when HasBloom is true, call ApplyAutoExposure or ConvergeAutoExposure on the color the display pass reads when HasAutoExposure is true, then call Resolve (or ResolveTexture with the bloomed texture) inside the pass that draws to the screen. The depth texture is stored by the scene pass, so later passes can sample it. Its GPU resources belong to the scope given to NewPostTarget, or are released by Close.
type PostTarget struct {
	dev      *gpu.Device
	label    string
	retained bool
	hdr      *render3d.HDRTarget
	bloom    *render3d.BloomPass
	bloomOut *gpu.RenderTarget
	tonemap  *render3d.ToneMapPass
	lut      *render3d.GPUTexture
	autoExp  *render3d.AutoExposurePass
	opts     render3d.ToneMapOptions

	colors [1]gpu.ColorAttachment
	depth  gpu.DepthStencilAttachment
}

// NewPostTarget creates the HDR color and depth target, an optional render3d.BloomPass and HDR bloom output target when built.Environment.HasBloom is set, a render3d.AutoExposurePass when built.Environment.HasAutoExposure is set, the tone map pass and, when the environment names a LUT, the uploaded LUT strip for built on dev, scoped to cx (nil for resources Close releases).
func NewPostTarget(cx *core.Scope, dev *gpu.Device, built *Built, opts PostTargetOptions) (*PostTarget, error) {
	if dev == nil {
		return nil, errors.New("scenemodel: post target: nil device")
	}
	if built == nil {
		return nil, errors.New("scenemodel: post target: nil scene")
	}
	w, h, err := postTargetSize(opts.Width, opts.Height)
	if err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "scenemodel.post"
	}
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	p := &PostTarget{dev: dev, label: label, retained: opts.Retained, opts: built.Environment.ToneMap}
	if p.hdr, err = render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
		Label:       label + ".hdr",
		Width:       w,
		Height:      h,
		DepthFormat: depthFormat,
		SampleCount: opts.SampleCount,
		Retained:    opts.Retained,
	}); err != nil {
		return nil, fmt.Errorf("scenemodel: post target: %w", err)
	}
	if built.Environment.HasBloom {
		hdrFmt := p.hdr.Format()
		if p.bloom, err = render3d.NewBloomPass(nil, dev, render3d.BloomPassOptions{
			Label:        label + ".bloom",
			Width:        w,
			Height:       h,
			ColorFormat:  hdrFmt,
			OutputFormat: hdrFmt,
			Retained:     opts.Retained,
			Config:       built.Environment.Bloom,
		}); err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target bloom: %w", err)
		}
		if p.bloomOut, err = dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       label + ".bloom.out",
			Width:       w,
			Height:      h,
			ColorFormat: hdrFmt,
			Retained:    opts.Retained,
		}); err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target bloom output: %w", err)
		}
	}
	if built.Environment.HasAutoExposure {
		if p.autoExp, err = render3d.NewAutoExposurePass(nil, dev, render3d.AutoExposurePassOptions{
			Label:    label + ".autoexp",
			Retained: opts.Retained,
			Config:   built.Environment.AutoExposure,
		}); err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target auto exposure: %w", err)
		}
		p.opts.AutoExposure = p.autoExp
	}
	if p.tonemap, err = render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{
		Label:        label + ".tonemap",
		TargetFormat: opts.TargetFormat,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("scenemodel: post target tone map: %w", err)
	}
	if img := built.Environment.LUTImage; img != nil {
		if p.lut, err = render3d.UploadLUTImage(nil, dev, img, opts.Retained); err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target LUT %q: %w", built.Environment.LUTPath, err)
		}
		p.opts.Adjust.LUT = p.lut
	}
	if cx != nil {
		cx.Cleanup(func() {
			_ = p.Close()
		})
	}
	return p, nil
}

// ColorFormat returns the HDR target's color format, gpu.FormatRGBA16Float, or gpu.FormatRGBA8Unorm on a device without half-float targets. Pass it as RendererOptions.ColorFormat.
func (p *PostTarget) ColorFormat() gpu.TextureFormat { return p.hdr.Format() }

// DepthFormat returns the HDR target's depth format. Pass it as RendererOptions.DepthFormat.
func (p *PostTarget) DepthFormat() gpu.TextureFormat { return p.hdr.DepthFormat() }

// SampleCount returns the HDR target's MSAA sample count. Pass it as RendererOptions.SampleCount.
func (p *PostTarget) SampleCount() int { return p.hdr.SampleCount() }

// HDRTarget returns the linear HDR color and depth target the scene pass draws into.
func (p *PostTarget) HDRTarget() *render3d.HDRTarget { return p.hdr }

// DepthTexture returns the depth texture the scene pass stores, for passes after it to sample. It is multisampled when SampleCount is above 1.
func (p *PostTarget) DepthTexture() *gpu.Texture { return p.hdr.DepthTexture() }

// ToneMap returns the options Resolve applies: the environment's operator, exposure and color adjustments, with the uploaded LUT in Adjust.LUT and, when HasAutoExposure is true, the auto exposure pass in AutoExposure.
func (p *PostTarget) ToneMap() render3d.ToneMapOptions { return p.opts }

// RenderPassDesc returns the scene pass's descriptor: clear the HDR color to clear (Renderer.ClearColor under LinearOutput gives the linear sky color) and the depth to 1, and store both. The returned slices point into p, so it does not allocate; use the descriptor before the next call.
func (p *PostTarget) RenderPassDesc(clear core.Color) gpu.RenderPassDesc {
	p.colors[0] = p.hdr.ColorAttachment(clear)
	p.depth = gpu.DepthStencilAttachment{
		Texture:      p.hdr.DepthTexture(),
		DepthLoadOp:  gpu.LoadClear,
		DepthStoreOp: gpu.StoreStore,
		ClearDepth:   1,
	}
	return gpu.RenderPassDesc{
		Label:            "scenemodel.post.scene",
		ColorAttachments: p.colors[:],
		DepthStencil:     &p.depth,
	}
}

// HasBloom reports whether p owns an active render3d.BloomPass for the scene's environment.glow.
func (p *PostTarget) HasBloom() bool {
	return p != nil && p.bloom != nil && p.bloomOut != nil
}

// ApplyBloom runs the bloom pass on src (or HDRTarget().ColorTexture() when src is nil) into the target's second HDR texture and returns the texture to pass to ResolveTexture. When HasBloom is false, it returns src (or HDRTarget().ColorTexture()) unchanged.
func (p *PostTarget) ApplyBloom(rec render3d.RenderPassRecorder, src *gpu.Texture) (*gpu.Texture, error) {
	if p == nil || p.hdr == nil {
		return nil, errors.New("scenemodel: post target: closed")
	}
	if src == nil {
		src = p.hdr.ColorTexture()
	}
	if !p.HasBloom() || p.bloom.Config().Intensity <= 0 {
		return src, nil
	}
	if err := p.bloom.Apply(p.dev, rec, src, p.bloomOut.Color); err != nil {
		return nil, err
	}
	return p.bloomOut.Color, nil
}

// HasAutoExposure reports whether p owns a render3d.AutoExposurePass for the scene's environment.autoExposure.
func (p *PostTarget) HasAutoExposure() bool {
	return p != nil && p.autoExp != nil
}

// AutoExposure returns the render3d.AutoExposurePass Resolve reads the adapted exposure from, or nil when HasAutoExposure is false. Use it to read the adapted EV (AutoExposurePass.ReadStateAsync) or to seed adaptation (ResetToEV) on a scene cut.
func (p *PostTarget) AutoExposure() *render3d.AutoExposurePass {
	if p == nil {
		return nil
	}
	return p.autoExp
}

// ApplyAutoExposure measures the log-average luminance of src (or HDRTarget().ColorTexture() when src is nil) and moves the adapted exposure toward that frame's target over dt seconds at environment.autoExposure.speed, within its minEV and maxEV. Pass the texture the display pass resolves, after bloom, and the frame's elapsed time; the first call after NewPostTarget (or after ConvergeAutoExposure's reset) snaps to the target instead. Record it before the pass that calls Resolve or ResolveTexture. It does nothing when HasAutoExposure is false, so a frame loop can call it unconditionally.
func (p *PostTarget) ApplyAutoExposure(rec render3d.RenderPassRecorder, src *gpu.Texture, dt float32) error {
	if p == nil || p.hdr == nil {
		return errors.New("scenemodel: post target: closed")
	}
	if p.autoExp == nil {
		return nil
	}
	if src == nil {
		src = p.hdr.ColorTexture()
	}
	return p.autoExp.Apply(p.dev, rec, src, dt)
}

// ConvergeAutoExposure is ApplyAutoExposure without history: it sets the exposure to src's fully adapted target, as though the frame had been on screen long enough for adaptation to finish. A headless or single-frame render calls it so one frame gives a stable result that does not depend on the frames drawn before it; the next ApplyAutoExposure adapts from this exposure.
func (p *PostTarget) ConvergeAutoExposure(rec render3d.RenderPassRecorder, src *gpu.Texture) error {
	if p == nil || p.hdr == nil {
		return errors.New("scenemodel: post target: closed")
	}
	if p.autoExp == nil {
		return nil
	}
	p.autoExp.Reset()
	return p.ApplyAutoExposure(rec, src, 0)
}

// Resolve tone-maps and grades the HDR color into pass, which must target the format given as PostTargetOptions.TargetFormat and be single-sampled, with no depth attachment.
func (p *PostTarget) Resolve(pass *gpu.RenderPass) error {
	if p == nil || p.tonemap == nil || p.hdr == nil {
		return errors.New("scenemodel: post target: closed")
	}
	return p.tonemap.DrawTarget(pass, p.dev, p.hdr, p.opts)
}

// ResolveTexture is Resolve for src instead of the HDR target's own color, for a pass such as bloom or depth of field that wrote the scene's linear color into another texture in ColorFormat and of the target's size.
func (p *PostTarget) ResolveTexture(pass *gpu.RenderPass, src *gpu.Texture) error {
	if p == nil || p.tonemap == nil || p.hdr == nil {
		return errors.New("scenemodel: post target: closed")
	}
	return p.tonemap.Draw(pass, p.dev, src, p.opts)
}

// Resize recreates the HDR target and bloom targets at width x height when the size changed.
func (p *PostTarget) Resize(width, height int) error {
	if p == nil || p.hdr == nil {
		return errors.New("scenemodel: post target: closed")
	}
	w, h, err := postTargetSize(width, height)
	if err != nil {
		return err
	}
	if p.hdr.Width() == w && p.hdr.Height() == h && p.hdr.Valid() &&
		(!p.HasBloom() || (p.bloom.Width() == w && p.bloom.Height() == h && p.bloom.Valid() && p.bloomOut.Valid())) {
		return nil
	}
	if err := p.hdr.Resize(nil, w, h); err != nil {
		return err
	}
	if p.bloom != nil {
		if err := p.bloom.Resize(p.dev, w, h); err != nil {
			return err
		}
		nextOut, err := p.dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       p.label + ".bloom.out",
			Width:       w,
			Height:      h,
			ColorFormat: p.hdr.Format(),
			Retained:    p.retained,
		})
		if err != nil {
			return err
		}
		if p.bloomOut != nil {
			_ = p.bloomOut.Close()
		}
		p.bloomOut = nextOut
	}
	return nil
}

// postTargetSize checks that width and height are positive and fit a texture dimension.
func postTargetSize(width, height int) (uint32, uint32, error) {
	if width <= 0 || height <= 0 {
		return 0, 0, fmt.Errorf("scenemodel: post target: size %dx%d is not positive", width, height)
	}
	// MaxInt32 compiles on 32-bit targets and is far beyond any texture size a device accepts.
	if width > math.MaxInt32 || height > math.MaxInt32 {
		return 0, 0, fmt.Errorf("scenemodel: post target: size %dx%d is too large", width, height)
	}
	return uint32(width), uint32(height), nil
}

// Close releases the target's GPU resources. It is safe to call on nil or more than once.
func (p *PostTarget) Close() error {
	if p == nil {
		return nil
	}
	var err error
	if p.tonemap != nil {
		err = errors.Join(err, p.tonemap.Close())
		p.tonemap = nil
	}
	if p.lut != nil {
		err = errors.Join(err, p.lut.Close())
		p.lut = nil
	}
	if p.autoExp != nil {
		err = errors.Join(err, p.autoExp.Close())
		p.autoExp = nil
		p.opts.AutoExposure = nil
	}
	if p.bloom != nil {
		err = errors.Join(err, p.bloom.Close())
		p.bloom = nil
	}
	if p.bloomOut != nil {
		err = errors.Join(err, p.bloomOut.Close())
		p.bloomOut = nil
	}
	if p.hdr != nil {
		err = errors.Join(err, p.hdr.Close())
		p.hdr = nil
	}
	return err
}
