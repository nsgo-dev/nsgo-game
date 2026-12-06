package scenemodel

import (
	"errors"
	"fmt"
	"image"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// RenderImageOptions configures RenderImage.
type RenderImageOptions struct {
	Width, Height int
	CameraID      string
	Shading       Shading
	MSAA          int
	// HDR renders the scene into a linear HDR target and resolves it with a PostTarget, which applies the environment's color adjustments and LUT. RenderImage takes this path by itself when the scene sets environment.adjustments; without adjustments it stays within 2/255 per channel of the default in-shader tone map. It needs ShadingLit.
	HDR bool
	// Region renders only this rectangle of the Width x Height frame, in its pixels, like Blender's render region with "Crop to Render Region". The returned image has bounds image.Rect(0, 0, Region.Dx(), Region.Dy()) and its pixels match the same rectangle of the full render: the camera keeps the full frame's aspect, level of detail and shadows are chosen for the full frame, and only the region's pixels are rasterized. The zero value renders the whole frame; any other rectangle must be non-empty and lie inside the frame.
	Region image.Rectangle
}

// RenderImage builds a scene and renders one deterministic frame with the software GPU.
// The scene must contain a visible 3D camera unless CameraID names one explicitly.
func RenderImage(doc *sceneformat.SceneDoc, assets ModelResolver, opts RenderImageOptions) (*image.RGBA, error) {
	if doc == nil {
		return nil, errors.New("scenemodel: nil scene")
	}
	if opts.Width <= 0 {
		opts.Width = 1280
	}
	if opts.Height <= 0 {
		opts.Height = 720
	}
	if opts.MSAA <= 0 {
		opts.MSAA = 1
	}
	frame := image.Rect(0, 0, opts.Width, opts.Height)
	if opts.Region == (image.Rectangle{}) {
		opts.Region = frame
	} else if opts.Region.Empty() || !opts.Region.In(frame) {
		return nil, fmt.Errorf("scenemodel: render region %v is empty or outside the %dx%d frame", opts.Region, opts.Width, opts.Height)
	}
	scene := scene3d.NewScene()
	built, err := Build(doc, scene.Root(), assets)
	if err != nil {
		return nil, err
	}
	// render3d.SSRPass reads single-sampled color and depth textures, which RenderImage does not resolve from MSAA attachments, so refuse the combination SSR cannot support.
	if built.Environment.HasSSR && opts.MSAA > 1 {
		return nil, errors.New("scenemodel: SSR requires MSAA=1")
	}
	var cam *scene3d.Camera
	var cameraDoc *Camera
	if opts.CameraID != "" {
		for _, c := range built.Cameras {
			if c != nil && c.Object == opts.CameraID {
				cameraDoc = c
				cam = c.SceneCamera(float32(opts.Width) / float32(opts.Height))
				break
			}
		}
		if cam == nil {
			return nil, errors.New("scenemodel: camera not found: " + opts.CameraID)
		}
	} else {
		var ok bool
		cameraDoc, ok = built.ActiveCameraObject()
		if !ok {
			return nil, errors.New("scenemodel: scene has no active camera")
		}
		cam = cameraDoc.SceneCamera(float32(opts.Width) / float32(opts.Height))
	}
	if opts.Region != frame {
		w, h := float32(opts.Width), float32(opts.Height)
		cam.Projection.Region = scene3d.ProjectionRegion{
			MinX: float32(opts.Region.Min.X) / w,
			MinY: float32(opts.Region.Min.Y) / h,
			MaxX: float32(opts.Region.Max.X) / w,
			MaxY: float32(opts.Region.Max.Y) / h,
		}
	}
	// The software target and every viewport below are the region's size; the camera above keeps the full frame's aspect.
	width, height := opts.Region.Dx(), opts.Region.Dy()
	var dof render3d.DepthOfFieldConfig
	hasDOF := false
	if cameraDoc != nil {
		dof, hasDOF = cameraDoc.DepthOfField(cam, 1)
	}
	if hasDOF && opts.MSAA > 1 {
		return nil, errors.New("scenemodel: depth of field requires MSAA 1")
	}
	if opts.HDR || (built.Environment.RequiresToneMapPass() && opts.Shading == ShadingLit) {
		return renderImageHDR(built, cam, width, height, dof, hasDOF, opts)
	}
	hasSSR := built.Environment.HasSSR && opts.Shading == ShadingLit
	depthFormat := gpu.FormatDepth24Plus
	if hasDOF || hasSSR {
		depthFormat = gpu.FormatDepth32Float
	}
	sr := gpu.NewSoftwareRendererWithConfig(width, height, gpu.FormatRGBA8Unorm, depthFormat, opts.MSAA)
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: depthFormat, SampleCount: opts.MSAA})
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// A pipeline whose sample count differs from the pass's draws nothing, so refuse rather than write an empty frame.
	if got := r.SampleCount(); got != opts.MSAA {
		return nil, fmt.Errorf("scenemodel: renderer uses %d samples per pixel, want %d", got, opts.MSAA)
	}
	if err := r.SetShading(opts.Shading); err != nil {
		return nil, err
	}
	r.SetViewport(float32(width), float32(height))
	if _, err := r.PrepareScene(cam); err != nil {
		return nil, err
	}
	dev := sr.Device()
	enc := dev.BeginEncoder()
	if hasSSR {
		sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "scenemodel.render_image.ssr.scene",
			Width:       uint32(width),
			Height:      uint32(height),
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: depthFormat,
		})
		if err != nil {
			return nil, err
		}
		defer sceneRT.Close()
		r.RecordScene(enc, gpu.RenderPassDesc{
			Label:            "scenemodel.render_image.scene",
			ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		if hasDOF {
			ssrRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "scenemodel.render_image.ssr.out",
				Width:       uint32(width),
				Height:      uint32(height),
				ColorFormat: gpu.FormatRGBA8Unorm,
			})
			if err != nil {
				return nil, err
			}
			defer ssrRT.Close()
			if err := r.RecordPost(enc, sceneRT.Color, sceneRT.Depth, ssrRT.Color); err != nil {
				return nil, err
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
				return nil, err
			}
			defer dofPass.Close()
			if err := dofPass.Apply(dev, enc, ssrRT.Color, sceneRT.Depth, nil); err != nil {
				return nil, err
			}
		} else {
			if err := r.RecordPost(enc, sceneRT.Color, sceneRT.Depth, nil); err != nil {
				return nil, err
			}
		}
	} else {
		var post *render3d.PostStack3D
		if hasDOF {
			post, err = render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
				Width: uint32(width), Height: uint32(height),
				ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
				OutputFormat: gpu.FormatRGBA8Unorm, EnableDoF: true, DoF: dof,
			})
			if err != nil {
				return nil, err
			}
			defer post.Close()
		}
		// Same order as the editor viewport: the shadow maps are recorded before the main pass samples them, and a `sky: color` scene clears to its sky color.
		r.RecordShadows(enc)
		var pass *gpu.RenderPass
		if post != nil {
			pass = post.BeginScenePass(enc, r.ClearColor(core.RGB(0x000000)))
		} else {
			pass = enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
		}
		if pass == nil {
			return nil, errors.New("scenemodel: failed to begin render pass")
		}
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		if post != nil {
			if err := post.ApplyScene(dev, enc, nil); err != nil {
				return nil, err
			}
		}
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		return nil, err
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, nil
}

// renderImageHDR is RenderImage through a PostTarget: the scene is recorded into a linear HDR target of width x height, then tone-mapped and graded into the RGBA8 software swapchain. When environment.ssr or hasDOF is set, the target stores Depth32Float and runs SSR and/or depth of field in linear HDR before the tone map reads it.
func renderImageHDR(built *Built, cam *scene3d.Camera, width, height int, dof render3d.DepthOfFieldConfig, hasDOF bool, opts RenderImageOptions) (*image.RGBA, error) {
	// Unlit shading writes display colors, which a second tone map would distort.
	if opts.Shading != ShadingLit {
		return nil, fmt.Errorf("scenemodel: HDR rendering needs lit shading, not %s", opts.Shading)
	}
	sr := gpu.NewSoftwareRendererWithConfig(width, height, gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, 1)
	defer sr.Close()
	dev := sr.Device()
	hasSSR := built.Environment.HasSSR
	depthFormat := gpu.FormatDepth24Plus
	if hasDOF || hasSSR {
		depthFormat = gpu.FormatDepth32Float
	}
	post, err := NewPostTarget(nil, dev, built, PostTargetOptions{Width: width, Height: height, SampleCount: opts.MSAA, TargetFormat: gpu.FormatRGBA8Unorm, DepthFormat: depthFormat})
	if err != nil {
		return nil, err
	}
	defer post.Close()
	if got := post.SampleCount(); got != opts.MSAA {
		return nil, fmt.Errorf("scenemodel: HDR target uses %d samples per pixel, want %d", got, opts.MSAA)
	}
	r, err := NewRenderer(nil, dev, built, RendererOptions{ColorFormat: post.ColorFormat(), DepthFormat: post.DepthFormat(), SampleCount: opts.MSAA, LinearOutput: true})
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if got := r.SampleCount(); got != opts.MSAA {
		return nil, fmt.Errorf("scenemodel: renderer uses %d samples per pixel, want %d", got, opts.MSAA)
	}
	r.SetViewport(float32(width), float32(height))
	if _, err := r.PrepareScene(cam); err != nil {
		return nil, err
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
	color := post.HDRTarget().ColorTexture()
	w, h := post.HDRTarget().Width(), post.HDRTarget().Height()
	if r.HasSSR() {
		ssrOut, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "scenemodel.render_image.ssr.out", Width: w, Height: h, ColorFormat: post.ColorFormat()})
		if err != nil {
			return nil, err
		}
		defer ssrOut.Close()
		if err := r.RecordPost(enc, color, post.DepthTexture(), ssrOut.Color); err != nil {
			return nil, err
		}
		color = ssrOut.Color
	}
	if hasDOF {
		dofPass, err := render3d.NewDepthOfFieldPass(nil, dev, render3d.DepthOfFieldPassOptions{Label: "scenemodel.render_image.dof", Width: w, Height: h, ColorFormat: post.ColorFormat(), OutputFormat: post.ColorFormat(), Config: dof})
		if err != nil {
			return nil, err
		}
		defer dofPass.Close()
		blurred, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "scenemodel.render_image.dof.out", Width: w, Height: h, ColorFormat: post.ColorFormat()})
		if err != nil {
			return nil, err
		}
		defer blurred.Close()
		if err := dofPass.Apply(dev, enc, color, post.DepthTexture(), blurred.Color); err != nil {
			return nil, err
		}
		color = blurred.Color
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if pass == nil {
		return nil, errors.New("scenemodel: failed to begin render pass")
	}
	if err := post.ResolveTexture(pass, color); err != nil {
		pass.End()
		return nil, err
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		return nil, err
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, nil
}
