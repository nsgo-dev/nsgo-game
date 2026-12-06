package scenemodel

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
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
	// Camera supplies the projection used to reconstruct view positions for SSAO. When nil, the built scene's active camera supplies it.
	Camera *scene3d.Camera
}

// PostTarget renders a Built scene through a linear HDR intermediate and resolves it to display with render3d.ToneMapPass, applying the environment's tone mapping operator, exposure and color adjustments (brightness, contrast, saturation and the LUT), which the in-shader tone map of a Renderer drawing straight to the screen leaves out.
//
// Create the Renderer with RendererOptions.LinearOutput set, ColorFormat set to ColorFormat and DepthFormat set to DepthFormat, record the scene with Renderer.RecordScene (or DrawSky and Draw) into a pass begun from RenderPassDesc, then call Resolve inside the pass that draws to the screen. The depth texture is stored by the scene pass, so later passes can sample it. Its GPU resources belong to the scope given to NewPostTarget, or are released by Close.
type PostTarget struct {
	dev         *gpu.Device
	hdr         *render3d.HDRTarget
	tonemap     *render3d.ToneMapPass
	lut         *render3d.GPUTexture
	opts        render3d.ToneMapOptions
	ssao        *render3d.PostStack3D
	ssaoRT      *gpu.RenderTarget
	ssaoApplied bool

	colors [1]gpu.ColorAttachment
	depth  gpu.DepthStencilAttachment
}

// NewPostTarget creates the HDR color and depth target, the tone map pass and, when the environment names a LUT, the uploaded LUT strip for built on dev, scoped to cx (nil for resources Close releases).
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
	p := &PostTarget{dev: dev, opts: built.Environment.ToneMap}
	if p.hdr, err = render3d.NewHDRTarget(cx, dev, render3d.HDRTargetDesc{
		Label:       label + ".hdr",
		Width:       w,
		Height:      h,
		DepthFormat: depthFormat,
		SampleCount: opts.SampleCount,
		Retained:    opts.Retained,
	}); err != nil {
		return nil, fmt.Errorf("scenemodel: post target: %w", err)
	}
	if p.tonemap, err = render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{
		Label:        label + ".tonemap",
		TargetFormat: opts.TargetFormat,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("scenemodel: post target tone map: %w", err)
	}
	if built.Environment.HasSSAO {
		if opts.SampleCount > 1 {
			_ = p.Close()
			return nil, errors.New("scenemodel: SSAO requires MSAA=1")
		}
		cfg := built.Environment.SSAO
		if opts.Camera != nil {
			cfg.ProjMatrix = opts.Camera.ProjMatrix()
		} else if camDoc, ok := built.ActiveCameraObject(); ok {
			cfg.ProjMatrix = camDoc.SceneCamera(float32(w) / float32(h)).ProjMatrix()
		}
		p.ssao, err = render3d.NewPostStack3D(cx, dev, render3d.PostStack3DOptions{
			Label: label + ".ssao", Width: w, Height: h,
			ColorFormat: p.hdr.Format(), DepthFormat: p.hdr.DepthFormat(), OutputFormat: p.hdr.Format(),
			Retained: opts.Retained, EnableSSAO: true, SSAO: cfg,
		})
		if err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target SSAO: %w", err)
		}
		p.ssaoRT, err = dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{Label: label + ".ssao.out", Width: w, Height: h, ColorFormat: p.hdr.Format(), Retained: opts.Retained})
		if err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target SSAO output: %w", err)
		}
	}
	if img := built.Environment.LUTImage; img != nil {
		if p.lut, err = render3d.UploadLUTImage(cx, dev, img, opts.Retained); err != nil {
			_ = p.Close()
			return nil, fmt.Errorf("scenemodel: post target LUT %q: %w", built.Environment.LUTPath, err)
		}
		p.opts.Adjust.LUT = p.lut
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

// ColorTexture returns the scene color after ApplyEnvironment, or the HDR scene color when no environment stage is enabled.
func (p *PostTarget) ColorTexture() *gpu.Texture {
	if p != nil && p.ssaoApplied && p.ssaoRT != nil {
		return p.ssaoRT.Color
	}
	if p == nil || p.hdr == nil {
		return nil
	}
	return p.hdr.ColorTexture()
}

// ToneMap returns the options Resolve applies: the environment's operator, exposure and color adjustments, with the uploaded LUT in Adjust.LUT.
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

// ApplyEnvironment records enabled environment post-processing stages, including SSAO. Call it after the scene pass and before Resolve.
func (p *PostTarget) ApplyEnvironment(rec render3d.RenderPassRecorder) error {
	if p == nil || p.ssao == nil {
		return nil
	}
	if err := p.ssao.Apply(p.dev, rec, p.hdr.ColorTexture(), p.hdr.DepthTexture(), p.ssaoRT.Color); err != nil {
		return err
	}
	p.ssaoApplied = true
	return nil
}

// Resolve tone-maps and grades the HDR color into pass, which must target the format given as PostTargetOptions.TargetFormat and be single-sampled, with no depth attachment.
func (p *PostTarget) Resolve(pass *gpu.RenderPass) error {
	if p == nil || p.tonemap == nil {
		return errors.New("scenemodel: post target is not valid")
	}
	if p.ssao != nil && !p.ssaoApplied {
		return errors.New("scenemodel: SSAO was not applied; call ApplyEnvironment before Resolve")
	}
	if p.ssaoRT != nil {
		return p.tonemap.Draw(pass, p.dev, p.ssaoRT.Color, p.opts)
	}
	return p.tonemap.DrawTarget(pass, p.dev, p.hdr, p.opts)
}

// ResolveTexture is Resolve for src instead of the HDR target's own color, for a pass such as depth of field that wrote the scene's linear color into another texture in ColorFormat and of the target's size.
func (p *PostTarget) ResolveTexture(pass *gpu.RenderPass, src *gpu.Texture) error {
	return p.tonemap.Draw(pass, p.dev, src, p.opts)
}

// Resize recreates the HDR target at width x height when the size changed.
func (p *PostTarget) Resize(width, height int) error {
	w, h, err := postTargetSize(width, height)
	if err != nil {
		return err
	}
	if err := p.hdr.Resize(nil, w, h); err != nil {
		return err
	}
	if p.ssao != nil {
		if err := p.ssao.Resize(p.dev, w, h); err != nil {
			return err
		}
		if p.ssaoRT != nil {
			_ = p.ssaoRT.Close()
			p.ssaoRT, err = p.dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "scenemodel.post.ssao.out", Width: w, Height: h, ColorFormat: p.hdr.Format()})
			if err != nil {
				return err
			}
		}
	}
	p.ssaoApplied = false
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
	if p.ssao != nil {
		err = errors.Join(err, p.ssao.Close())
		p.ssao = nil
	}
	if p.ssaoRT != nil {
		err = errors.Join(err, p.ssaoRT.Close())
		p.ssaoRT = nil
	}
	if p.tonemap != nil {
		err = errors.Join(err, p.tonemap.Close())
		p.tonemap = nil
	}
	if p.lut != nil {
		err = errors.Join(err, p.lut.Close())
		p.lut = nil
	}
	if p.hdr != nil {
		err = errors.Join(err, p.hdr.Close())
		p.hdr = nil
	}
	return err
}
