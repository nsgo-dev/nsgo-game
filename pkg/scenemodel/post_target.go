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

// PostTarget renders a Built scene through a linear HDR intermediate and routes its
// post-processing stages (bloom, auto exposure, tone mapping / color grading / LUT,
// native GPU lens effects, and any caller-inserted custom render3d.ShaderPass stages)
// through a unified [render3d.PostComposer].
//
// Create the Renderer with RendererOptions.LinearOutput set, ColorFormat set to ColorFormat
// and DepthFormat set to DepthFormat, record the scene with Renderer.RecordScene (or DrawSky
// and Draw) into a pass begun from RenderPassDesc, then call BeginFrame + Execute (or the
// individual ApplyBloom / ApplyAutoExposure / Resolve helpers) to execute the pipeline into
// the display target. Its GPU resources belong to the scope given to NewPostTarget, or are
// released by Close.
type PostTarget struct {
	dev      *gpu.Device
	label    string
	retained bool
	hdr      *render3d.HDRTarget
	composer *render3d.PostComposer

	bloom       *render3d.BloomPass
	bloomPass   *render3d.BloomPostPass
	bloomOut    *gpu.RenderTarget // lazily allocated only if legacy ApplyBloom is called
	autoExp     *render3d.AutoExposurePass
	autoExpPass *render3d.AutoExposurePostPass
	tonemap     *render3d.ToneMapPass
	tonemapPass *render3d.ToneMapPostPass
	lens        *render3d.LensPass
	lut         *render3d.GPUTexture
	opts        render3d.ToneMapOptions
	// env is the built scene's environment, whose ToneMap.Exposure Resolve, ResolveTexture and Execute read each frame so a game can animate exposure.
	env *Environment

	colors [1]gpu.ColorAttachment
	depth  gpu.DepthStencilAttachment
}

// NewPostTarget creates the HDR color and depth target and a unified [render3d.PostComposer]
// containing optional Bloom, AutoExposure, ToneMap (with LUT and color adjustments), and
// native GPU Lens passes for built on dev, scoped to cx (nil for resources Close releases).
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
	p := &PostTarget{dev: dev, label: label, retained: opts.Retained, opts: built.Environment.ToneMap, env: &built.Environment}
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
	hdrFmt := p.hdr.Format()
	if p.composer, err = render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        label + ".composer",
		Width:        w,
		Height:       h,
		HDRFormat:    hdrFmt,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: opts.TargetFormat,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("scenemodel: post target composer: %w", err)
	}
	if built.Environment.HasBloom {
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
		p.bloomPass = render3d.NewBloomPostPass(p.bloom)
		if err := p.composer.AddPass(p.bloomPass); err != nil {
			_ = p.bloom.Close()
			p.bloom = nil
			p.bloomPass = nil
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target bloom stage: %w", err)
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
		p.autoExpPass = render3d.NewAutoExposurePostPass(p.autoExp)
		if err := p.composer.AddPass(p.autoExpPass); err != nil {
			_ = p.autoExp.Close()
			p.autoExp = nil
			p.autoExpPass = nil
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target auto exposure stage: %w", err)
		}
	}
	if img := built.Environment.LUTImage; img != nil {
		if p.lut, err = render3d.UploadLUTImage(nil, dev, img, opts.Retained); err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target LUT %q: %w", built.Environment.LUTPath, err)
		}
		p.opts.Adjust.LUT = p.lut
	}
	if p.tonemap, err = render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{
		Label:        label + ".tonemap",
		TargetFormat: opts.TargetFormat,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("scenemodel: post target tone map: %w", err)
	}
	p.tonemapPass = render3d.NewToneMapPostPass(p.tonemap, p.opts)
	if err := p.composer.AddPass(p.tonemapPass); err != nil {
		_ = p.tonemap.Close()
		p.tonemap = nil
		p.tonemapPass = nil
		_ = p.Close()
		return nil, fmt.Errorf("scenemodel: post target tone map stage: %w", err)
	}
	if built.Environment.HasLens {
		if p.lens, err = render3d.NewLensPass(nil, dev, render3d.LensPassOptions{
			Label:        label + ".lens",
			TargetFormat: opts.TargetFormat,
			Retained:     opts.Retained,
			Config:       built.Environment.LensConfig(0),
		}); err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target lens: %w", err)
		}
		if err := p.composer.AddPass(p.lens); err != nil {
			_ = p.lens.Close()
			p.lens = nil
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target lens stage: %w", err)
		}
	}
	if cx != nil {
		cx.Run(func() {
			cx.Cleanup(func() {
				_ = p.Close()
			})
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

// ToneMap returns the options Resolve, ResolveTexture and the composer's tone map stage apply: the environment's operator and color adjustments as NewPostTarget found them, its exposure as Built.Environment.ToneMap.Exposure holds it now, the uploaded LUT in Adjust.LUT and, when HasAutoExposure is true, the auto exposure pass in AutoExposure.
func (p *PostTarget) ToneMap() render3d.ToneMapOptions {
	opts := p.opts
	if p.env != nil {
		opts.Exposure = p.env.ToneMap.Exposure
	}
	return opts
}

// syncToneMapExposure copies the environment's current exposure into the composer's tone map stage, so Execute and ExecuteInputs follow a game that animates Built.Environment.ToneMap.Exposure the way Resolve does.
func (p *PostTarget) syncToneMapExposure() {
	if p.tonemapPass == nil || p.env == nil {
		return
	}
	if opts := p.tonemapPass.Options(); opts.Exposure != p.env.ToneMap.Exposure {
		opts.Exposure = p.env.ToneMap.Exposure
		p.tonemapPass.SetOptions(opts)
	}
}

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

// Composer returns the unified [render3d.PostComposer] managing all post-processing stages
// (Bloom, AutoExposure, ToneMap, native GPU Lens, and any caller-inserted custom ShaderPass stages).
func (p *PostTarget) Composer() *render3d.PostComposer {
	if p == nil {
		return nil
	}
	return p.composer
}

// HasLens reports whether p owns a native GPU [render3d.LensPass] for the scene's environment.lens.
func (p *PostTarget) HasLens() bool {
	return p != nil && p.lens != nil
}

// Lens returns the underlying native GPU [render3d.LensPass], or nil when HasLens is false.
func (p *PostTarget) Lens() *render3d.LensPass {
	if p == nil {
		return nil
	}
	return p.lens
}

// SetLensFrame updates the film grain frame index on p's [render3d.LensPass] (wrapped modulo 2^24)
// with zero allocations. No-op when HasLens is false.
func (p *PostTarget) SetLensFrame(frame int) {
	if p != nil && p.lens != nil {
		p.lens.SetGrainFrame(frame)
	}
}

// BeginFrame resets dynamic uniform rings and releases retired GPU resources on p's [render3d.PostComposer].
func (p *PostTarget) BeginFrame() {
	if p != nil && p.composer != nil {
		p.composer.BeginFrame()
	}
}

// Execute runs the full unified [render3d.PostComposer] pass list (including Bloom, AutoExposure,
// ToneMap, native GPU Lens, and any custom passes added to Composer()) on src (defaulting to
// HDRTarget().ColorTexture()) and depth (defaulting to DepthTexture()), writing into dst
// (or the swapchain when dst is nil) with zero steady-state allocations.
func (p *PostTarget) Execute(rec render3d.RenderPassRecorder, src, depth, dst *gpu.Texture, dt float32) error {
	if p == nil || p.hdr == nil || p.composer == nil {
		return errors.New("scenemodel: post target: closed")
	}
	if p.bloomPass != nil && p.bloom.Config().Intensity <= 0 {
		p.bloomPass.SetEnabled(false)
	}
	p.syncToneMapExposure()
	if src == nil {
		src = p.hdr.ColorTexture()
	}
	if depth == nil && p.hdr.SampleCount() <= 1 {
		depth = p.hdr.DepthTexture()
	}
	return p.composer.Execute(p.dev, rec, render3d.PostFrameInputs{
		SceneColor: src,
		Depth:      depth,
		DstColor:   dst,
		DeltaTime:  dt,
	})
}

// ExecuteInputs runs p's unified [render3d.PostComposer] with full [render3d.PostFrameInputs]
// (defaulting SceneColor and single-sampled Depth to p's HDRTarget attachments when nil).
func (p *PostTarget) ExecuteInputs(rec render3d.RenderPassRecorder, inputs render3d.PostFrameInputs) error {
	if p == nil || p.hdr == nil || p.composer == nil {
		return errors.New("scenemodel: post target: closed")
	}
	if p.bloomPass != nil && p.bloom.Config().Intensity <= 0 {
		p.bloomPass.SetEnabled(false)
	}
	p.syncToneMapExposure()
	if inputs.SceneColor == nil {
		inputs.SceneColor = p.hdr.ColorTexture()
	}
	if inputs.Depth == nil && p.hdr.SampleCount() <= 1 {
		inputs.Depth = p.hdr.DepthTexture()
	}
	return p.composer.Execute(p.dev, rec, inputs)
}

// HasBloom reports whether p owns an active render3d.BloomPass for the scene's environment.glow.
func (p *PostTarget) HasBloom() bool {
	return p != nil && p.bloom != nil
}

// ApplyBloom runs the bloom pass on src (or HDRTarget().ColorTexture() when src is nil) into a dedicated HDR texture and returns the texture to pass to ResolveTexture. When HasBloom is false, it returns src (or HDRTarget().ColorTexture()) unchanged.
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
	if p.bloomOut == nil || !p.bloomOut.Valid() || p.bloomOut.Width != p.hdr.Width() || p.bloomOut.Height != p.hdr.Height() {
		nextOut, err := p.dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       p.label + ".bloom.out",
			Width:       p.hdr.Width(),
			Height:      p.hdr.Height(),
			ColorFormat: p.hdr.Format(),
			Retained:    p.retained,
		})
		if err != nil {
			return nil, fmt.Errorf("scenemodel: post target bloom output: %w", err)
		}
		if p.bloomOut != nil {
			_ = p.bloomOut.Close()
		}
		p.bloomOut = nextOut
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
	return p.tonemap.DrawTarget(pass, p.dev, p.hdr, p.ToneMap())
}

// ResolveTexture is Resolve for src instead of the HDR target's own color, for a pass such as bloom or depth of field that wrote the scene's linear color into another texture in ColorFormat and of the target's size.
func (p *PostTarget) ResolveTexture(pass *gpu.RenderPass, src *gpu.Texture) error {
	if p == nil || p.tonemap == nil || p.hdr == nil {
		return errors.New("scenemodel: post target: closed")
	}
	return p.tonemap.Draw(pass, p.dev, src, p.ToneMap())
}

// Resize recreates the HDR target and resizes p's [render3d.PostComposer] and all registered passes at width x height when the size changed.
func (p *PostTarget) Resize(width, height int) error {
	if p == nil || p.hdr == nil {
		return errors.New("scenemodel: post target: closed")
	}
	w, h, err := postTargetSize(width, height)
	if err != nil {
		return err
	}
	if p.hdr.Width() == w && p.hdr.Height() == h && p.hdr.Valid() &&
		(p.composer == nil || (p.composer.Width() == w && p.composer.Height() == h && p.composer.Valid())) &&
		(p.bloomOut == nil || (p.bloomOut.Width == w && p.bloomOut.Height == h && p.bloomOut.Valid())) {
		return nil
	}
	if err := p.hdr.Resize(nil, w, h); err != nil {
		return err
	}
	if p.composer != nil {
		if err := p.composer.Resize(p.dev, w, h); err != nil {
			return err
		}
	}
	if p.bloomOut != nil {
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
		_ = p.bloomOut.Close()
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
	if p.composer != nil {
		err = errors.Join(err, p.composer.Close())
		p.composer = nil
	}
	// Close any passes that were detached from the composer or never added.
	if p.lens != nil {
		err = errors.Join(err, p.lens.Close())
		p.lens = nil
	}
	if p.tonemap != nil {
		err = errors.Join(err, p.tonemap.Close())
		p.tonemap = nil
		p.tonemapPass = nil
	}
	if p.lut != nil {
		err = errors.Join(err, p.lut.Close())
		p.lut = nil
	}
	if p.autoExp != nil {
		err = errors.Join(err, p.autoExp.Close())
		p.autoExp = nil
		p.autoExpPass = nil
		p.opts.AutoExposure = nil
	}
	if p.bloom != nil {
		err = errors.Join(err, p.bloom.Close())
		p.bloom = nil
		p.bloomPass = nil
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
