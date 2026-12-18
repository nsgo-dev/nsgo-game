package render3d_test

import (
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestApplyDepthLayerPreservesNearFarClipping checks that a layered vertex outside the [0, w] depth range is returned unchanged, so it is still clipped by the near or far plane exactly like an unlayered vertex.
func TestApplyDepthLayerPreservesNearFarClipping(t *testing.T) {
	proj := math3d.Perspective(math3d.DegToRad(60), 1, 0.1, 100)
	inFrontOfNear := proj.MulVec4(math3d.Vec4{Z: -0.05, W: 1})
	if !(inFrontOfNear.W > 0 && inFrontOfNear.Z < 0) {
		t.Fatalf("test setup: point 0.05 in front of the eye has clip %v, want 0 < w and z < 0", inFrontOfNear)
	}
	pastFar := proj.MulVec4(math3d.Vec4{Z: -150, W: 1})
	if !(pastFar.Z > pastFar.W) {
		t.Fatalf("test setup: point past the far plane has clip %v, want z > w", pastFar)
	}
	for _, layer := range []float32{-render3d.MaxDepthLayer, -1, 1, 2, render3d.MaxDepthLayer} {
		if got := render3d.ApplyDepthLayer(inFrontOfNear, proj, layer); got != inFrontOfNear {
			t.Errorf("layer %v: vertex in front of the near plane = %v, want unchanged %v", layer, got, inFrontOfNear)
		}
		if got := render3d.ApplyDepthLayer(pastFar, proj, layer); got != pastFar {
			t.Errorf("layer %v: vertex past the far plane = %v, want unchanged %v", layer, got, pastFar)
		}
	}
}

// depthLayerHelper returns the `fn <name>(...) { ... }` WGSL function declared in src with its name rewritten to apply_depth_layer, or "" when src does not declare it.
func depthLayerHelper(src, name string) string {
	start := strings.Index(src, "fn "+name+"(")
	if start < 0 {
		return ""
	}
	end := strings.Index(src[start:], "\n}\n")
	if end < 0 {
		return ""
	}
	return strings.Replace(src[start:start+end+3], "fn "+name+"(", "fn apply_depth_layer(", 1)
}

// TestDepthLayerWGSLCopiesStayInSync checks that every built-in shader's private copy of the depth layer helper is identical to [render3d.DepthLayerWGSL] and that each vertex stage promised to honor DepthLayer passes its clip position through the helper instead of writing camera.view_proj directly.
func TestDepthLayerWGSLCopiesStayInSync(t *testing.T) {
	want := render3d.DepthLayerWGSL
	if !strings.Contains(want, "clip.z < 0.0 || clip.z > clip.w") {
		t.Fatalf("DepthLayerWGSL no longer skips vertices outside [0, w] in depth:\n%s", want)
	}
	shaders := []struct {
		name, src, helper string
	}{
		{"LitPBRWGSL", render3d.LitPBRWGSL, "pbr_apply_depth_layer"},
		{"LitPBRColoredWGSL", render3d.LitPBRColoredWGSL, "pbr_apply_depth_layer"},
		{"LitPBRSkinnedWGSL", render3d.LitPBRSkinnedWGSL, "pbr_apply_depth_layer"},
		{"LitPBRFogWGSL", render3d.LitPBRFogWGSL, "pbr_apply_depth_layer"},
		{"ClusteredLitWGSL", render3d.ClusteredLitWGSL, "pbr_apply_depth_layer"},
		{"ClusteredFallbackWGSL", render3d.ClusteredFallbackWGSL, "pbr_apply_depth_layer"},
		{"MaterialWGSL", render3d.MaterialWGSL, "mat_apply_depth_layer"},
		{"MaterialColoredWGSL", render3d.MaterialColoredWGSL, "mat_apply_depth_layer"},
		{"MaterialSkinnedWGSL", render3d.MaterialSkinnedWGSL, "mat_apply_depth_layer"},
		{"ExtendedMaterialWGSL", render3d.ExtendedMaterialWGSL, "mat_apply_depth_layer"},
		{"PBRLightmapWGSL", render3d.PBRLightmapWGSL(), "mat_apply_depth_layer"},
		{"PBRLightmapColoredWGSL", render3d.PBRLightmapColoredWGSL(), "mat_apply_depth_layer"},
		{"UnlitWGSL", render3d.UnlitWGSL, "unlit_apply_depth_layer"},
	}
	for _, s := range shaders {
		got := depthLayerHelper(s.src, s.helper)
		if got != want {
			t.Errorf("%s: %s differs from DepthLayerWGSL:\ngot:\n%s\nwant:\n%s", s.name, s.helper, got, want)
		}
		if !strings.Contains(s.src, s.helper+"(camera.view_proj") {
			t.Errorf("%s: vertex stage does not pass camera.view_proj * position through %s", s.name, s.helper)
		}
		for _, plain := range []string{"out.clip = camera.view_proj", "out.clip_pos = camera.view_proj"} {
			if strings.Contains(s.src, plain) {
				t.Errorf("%s: vertex stage writes %q without the depth layer bias", s.name, plain)
			}
		}
	}
}

// TestCoplanarDepthLayerSkinnedAndExtendedPipelines renders a DepthLayer=1 overlay after a coplanar DepthLayer=0 base through the skinned Material pipeline and the ExtendedMaterial pipeline, and checks that a layered quad between the eye and the near plane is still clipped.
func TestCoplanarDepthLayerSkinnedAndExtendedPipelines(t *testing.T) {
	const size = 48
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	eye := math3d.Vec3{Z: 4}
	view := math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(50), 1.0, 0.5, 200.0)
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	camBuf.Write(render3d.CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      math3d.Vec4{X: eye.X, Y: eye.Y, Z: eye.Z, W: 1},
	})

	render := func(draw func(pass *gpu.RenderPass)) color.RGBA {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1.0},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return sr.Image().RGBAAt(size/2, size/2)
	}
	material := func(rgba [4]float32, layer float32) render3d.Material {
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = rgba
		m.MetallicFactor = 0
		m.RoughnessFactor = 1
		m.DepthLayer = layer
		return m
	}

	t.Run("MaterialSkinned", func(t *testing.T) {
		defs, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
		if err != nil {
			t.Fatalf("NewMaterialDefaults: %v", err)
		}
		t.Cleanup(func() { _ = defs.Close() })
		palette := newPalette(t, dev)
		if err := palette.Update(dev, []math3d.Mat4{math3d.Mat4Identity()}); err != nil {
			t.Fatalf("palette.Update: %v", err)
		}
		pipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defs.Layout(), render3d.MaterialPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
			SkinLayout:  palette.Layout(),
		})
		if err != nil {
			t.Fatalf("NewMaterialPipeline(SkinLayout): %v", err)
		}
		t.Cleanup(func() { _ = pipe.Close() })

		skinnedQuad := func(z float32) *render3d.GPUSkinnedMesh {
			q := staticQuadXY(z, 2.0)
			sm := render3d.SkinnedMesh{
				Positions:  q.Positions,
				Normals:    q.Normals,
				UVs:        q.UVs,
				Joints:     make([][4]uint16, len(q.Positions)),
				Weights:    []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
				Indices:    q.Indices,
				JointCount: 1,
			}
			g, err := render3d.UploadSkinnedMesh(nil, dev, sm, render3d.MeshUpload{})
			if err != nil {
				t.Fatalf("UploadSkinnedMesh: %v", err)
			}
			t.Cleanup(func() { _ = g.Close() })
			return g
		}
		coplanar := skinnedQuad(0)
		nearQuad := skinnedQuad(3.7) // 0.3 in front of the eye, inside the 0.5 near plane.

		gpuMat := func(m render3d.Material) *render3d.GPUMaterial {
			g, err := render3d.NewGPUMaterial(nil, dev, defs, m, render3d.MaterialUpload{})
			if err != nil {
				t.Fatalf("NewGPUMaterial: %v", err)
			}
			t.Cleanup(func() { _ = g.Close() })
			return g
		}
		base := gpuMat(material([4]float32{1, 0, 0, 1}, 0))
		overlay := gpuMat(material([4]float32{0, 0, 1, 1}, 1))

		c := render(func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.MaterialSkinGroup, palette.BindGroup())
			base.Bind(pass)
			coplanar.Draw(pass)
			overlay.Bind(pass)
			coplanar.Draw(pass)
		})
		if !(c.B > c.R*2 && c.B > 100) {
			t.Fatalf("skinned Material DepthLayer=1 did not win over DepthLayer=0: pixel = %v", c)
		}

		c = render(func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.MaterialSkinGroup, palette.BindGroup())
			overlay.Bind(pass)
			nearQuad.Draw(pass)
		})
		if c.R > 8 || c.G > 8 || c.B > 8 {
			t.Fatalf("layered quad in front of the near plane was rasterized instead of clipped: pixel = %v", c)
		}
	})

	t.Run("ExtendedMaterial", func(t *testing.T) {
		extDefs, err := render3d.NewExtendedMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
		if err != nil {
			t.Fatalf("NewExtendedMaterialDefaults: %v", err)
		}
		t.Cleanup(func() { _ = extDefs.Close() })
		pipe, err := render3d.NewExtendedMaterialPipeline(nil, dev, camBuf.Layout(), extDefs.Layout(), render3d.ExtendedMaterialPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewExtendedMaterialPipeline: %v", err)
		}
		t.Cleanup(func() { _ = pipe.Close() })

		mesh := func(z float32) *render3d.GPUMesh {
			g, err := render3d.UploadMesh(nil, dev, staticQuadXY(z, 2.0), render3d.MeshUpload{})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			t.Cleanup(func() { _ = g.Close() })
			return g
		}
		coplanar := mesh(0)
		nearQuad := mesh(3.7)

		extMat := func(m render3d.Material) *render3d.GPUExtendedMaterial {
			g, err := render3d.NewGPUExtendedMaterial(nil, dev, extDefs, m, render3d.MaterialUpload{})
			if err != nil {
				t.Fatalf("NewGPUExtendedMaterial: %v", err)
			}
			t.Cleanup(func() { _ = g.Close() })
			return g
		}
		base := extMat(material([4]float32{1, 0, 0, 1}, 0))
		overlay := extMat(material([4]float32{0, 0, 1, 1}, 1))

		c := render(func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			base.Bind(pass)
			coplanar.Draw(pass)
			overlay.Bind(pass)
			coplanar.Draw(pass)
		})
		if !(c.B > c.R*2 && c.B > 100) {
			t.Fatalf("ExtendedMaterial DepthLayer=1 did not win over DepthLayer=0: pixel = %v", c)
		}

		c = render(func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			overlay.Bind(pass)
			nearQuad.Draw(pass)
		})
		if c.R > 8 || c.G > 8 || c.B > 8 {
			t.Fatalf("layered quad in front of the near plane was rasterized instead of clipped: pixel = %v", c)
		}
	})
}
