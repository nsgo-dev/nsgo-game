package render3d_test

import (
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestPBRLightmapPipelineCullAndDepthOptions draws a dark quad in front of a bright one, both facing the camera, and checks that CullFront culls the facing quad, DepthWrite off on the near quad lets the far one cover it, and NoDepthTest draws the far quad over the near one.
func TestPBRLightmapPipelineCullAndDepthOptions(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	camBuf.WriteCamera(pbrLightmapOrthoCamera(1))
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = defaults.Close() })
	lmLayout, err := render3d.PBRLightmapBindGroupLayout(nil, dev)
	if err != nil {
		t.Fatalf("PBRLightmapBindGroupLayout: %v", err)
	}
	t.Cleanup(func() { _ = lmLayout.Close() })
	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })
	matDesc := render3d.DefaultMaterial()
	matDesc.MetallicFactor, matDesc.RoughnessFactor = 0, 1
	mat, err := render3d.NewGPUMaterial(nil, dev, defaults, matDesc, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	t.Cleanup(func() { _ = samp.Close() })

	// lightmapAt returns a lightmap binding of one solid sRGB gray value, its model matrix moving the quad to depth z.
	lightmapAt := func(gray uint8, z float32) *render3d.GPUPBRLightmap {
		tex, err := render3d.UploadTexture(nil, dev, pbrLightmapSolidImage(1, 1, color.NRGBA{R: gray, G: gray, B: gray, A: 255}), render3d.TextureUpload{SRGB: true})
		if err != nil {
			t.Fatalf("UploadTexture: %v", err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		cfg := render3d.DefaultPBRLightmap()
		cfg.Lightmap, cfg.LightmapSampler, cfg.Encoding = tex, samp, render3d.LightmapSRGB
		lm, err := render3d.NewGPUPBRLightmap(nil, dev, cfg, render3d.PBRLightmapOptions{SharedLayout: lmLayout})
		if err != nil {
			t.Fatalf("NewGPUPBRLightmap: %v", err)
		}
		t.Cleanup(func() { _ = lm.Close() })
		if err := lm.SetModel(dev, math3d.Translate(math3d.Vec3{Z: z})); err != nil {
			t.Fatalf("SetModel: %v", err)
		}
		return lm
	}
	near, far := lightmapAt(40, 0.5), lightmapAt(240, -0.5)
	quad, err := render3d.UploadLightmapMesh(nil, dev, pbrLightmapQuad(-1, -1, 1, 1), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadLightmapMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	pipeline := func(opts render3d.PBRLightmapPipelineOptions) *gpu.Pipeline {
		opts.ColorFormat, opts.DepthFormat = gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus
		p, err := render3d.NewPBRLightmapPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), defaults.Layout(), lmLayout, opts)
		if err != nil {
			t.Fatalf("NewPBRLightmapPipeline(%+v): %v", opts, err)
		}
		t.Cleanup(func() { _ = p.Close() })
		return p
	}
	plain := pipeline(render3d.PBRLightmapPipelineOptions{})
	noWrite := false
	// draw records the near quad with nearPipe and then the far one with farPipe, and returns the center pixel's red value.
	draw := func(nearPipe, farPipe *gpu.Pipeline) uint8 {
		img := pbrLightmapRunPass(t, sr, func(p *gpu.RenderPass) {
			p.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			lightBuf.Bind(p)
			p.SetBindGroup(render3d.PBRLightmapMaterialGroup, mat.BindGroup())
			for _, d := range []struct {
				pipe *gpu.Pipeline
				lm   *render3d.GPUPBRLightmap
			}{{nearPipe, near}, {farPipe, far}} {
				if d.pipe == nil {
					continue
				}
				p.SetPipeline(d.pipe)
				d.lm.Bind(p)
				quad.Draw(p)
			}
		})
		return img.RGBAAt(size/2, size/2).R
	}

	dark := draw(plain, plain)
	if bright := draw(nil, plain); bright <= dark+60 {
		t.Fatalf("far quad alone is %d and behind the near one %d, want the near quad to hide the brighter far one", bright, dark)
	}
	if got := draw(pipeline(render3d.PBRLightmapPipelineOptions{CullFront: true}), nil); got != 0 {
		t.Errorf("CullFront drew the camera-facing quad (red %d), want it culled", got)
	}
	if got := draw(pipeline(render3d.PBRLightmapPipelineOptions{CullFront: true, DoubleSided: true}), nil); got != 0 {
		t.Errorf("CullFront with DoubleSided drew the camera-facing quad (red %d), want CullFront to win", got)
	}
	if got := draw(pipeline(render3d.PBRLightmapPipelineOptions{DepthWrite: &noWrite}), plain); got <= dark+60 {
		t.Errorf("near quad without depth writes kept the far quad out (red %d), want the far quad drawn over it", got)
	}
	if got := draw(plain, pipeline(render3d.PBRLightmapPipelineOptions{NoDepthTest: true})); got <= dark+60 {
		t.Errorf("far quad without depth testing stayed hidden (red %d), want it drawn over the near quad", got)
	}
}
