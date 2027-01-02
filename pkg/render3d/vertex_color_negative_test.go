package render3d_test

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestVertexColorBelowZeroShadesAsBlack draws quads whose vertex colors are below zero, as MSAA extrapolates them at a pixel's center outside the triangle, and wants the picture of a black quad rather than a darker one.
func TestVertexColorBelowZeroShadesAsBlack(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)
	rig := render3d.LightRig{
		Ambient:     render3d.AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2}},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The glow is what a negative base color takes light away from.
	glow := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}, Alpha: 1, Roughness: 0.6, Emissive: glow,
	}), false)
	if err != nil {
		t.Fatal(err)
	}
	lit, err := render3d.NewLitPBRPipelineWithOptions(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, VertexColors: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defs, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mat := render3d.DefaultMaterial()
	mat.MetallicFactor, mat.RoughnessFactor = 0, 0.6
	mat.EmissiveFactor = [3]float32{glow.X, glow.Y, glow.Z}
	gpuMat, err := render3d.NewGPUMaterial(nil, dev, defs, mat, render3d.MaterialUpload{})
	if err != nil {
		t.Fatal(err)
	}
	material, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defs.Layout(), render3d.MaterialPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, AlphaMode: render3d.AlphaOpaque, VertexColors: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		pipe *gpu.Pipeline
		bind func(*gpu.RenderPass)
	}{
		{"lit", lit, func(p *gpu.RenderPass) {
			lightBuf.Bind(p)
			p.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		}},
		{"material", material, func(p *gpu.RenderPass) { gpuMat.Bind(p) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			draw := func(v float32) *image.RGBA {
				vc := math3d.Vec4{X: v, Y: v, Z: v, W: 1}
				mesh, err := render3d.UploadColoredMesh(nil, dev, pbrVertexColorQuad(math3d.Vec3Zero(), 0.8, 0.8, []math3d.Vec4{vc, vc, vc, vc}), render3d.MeshUpload{})
				if err != nil {
					t.Fatal(err)
				}
				enc := dev.BeginEncoder()
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x080c12)}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
				})
				pass.SetPipeline(c.pipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				c.bind(pass)
				mesh.Draw(pass)
				pass.End()
				return pbrVertexColorSubmitAndImage(t, sr, dev, enc)
			}
			black, below, white := draw(0), draw(-1), draw(1)
			at := black.PixOffset(size/2, size/2)
			if black.Pix[at] < 64 || white.Pix[at] <= black.Pix[at] {
				t.Fatalf("center is %d in black and %d in white, want a glow with the color on top", black.Pix[at], white.Pix[at])
			}
			if !bytes.Equal(below.Pix, black.Pix) {
				t.Errorf("a vertex color of -1 shades %v at the center, want %v as for 0", below.Pix[at:at+3], black.Pix[at:at+3])
			}
		})
	}
}

// TestFragmentShadersClampVertexColor reads the shaders' sources for a product with the interpolated vertex color that is not clamped at zero, since most of them write colors a test can only see below zero in an HDR target.
func TestFragmentShadersClampVertexColor(t *testing.T) {
	product := regexp.MustCompile(`(mat|material|draw)\.\w*color\w*(\.rgb|\.a)?( \* \w+(\.a)?)* \* in\.color|vcol\w* = in\.color|vertex_color = in\.color`)
	for _, line := range []string{"let base = pbr_draw.base_color * texel * in.color;", "(pbr_draw.base_color.rgb * in.color.rgb),", "let sg_stage_vcolor = in.color;"} {
		if !product.MatchString(line) {
			t.Fatalf("the pattern misses %q", line)
		}
	}
	for _, dir := range []string{".", "../scenemodel"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no sources in %s: %v", dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(src), "\n") {
				if product.MatchString(line) {
					t.Errorf("%s:%d: clamp the vertex color, max(in.color, vec4<f32>(0.0)): %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}
