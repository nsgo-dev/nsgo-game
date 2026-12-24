package render3d

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// specularLayerCase is one material and layer the specular-layer tests shade on the GPU and with the CPU references.
type specularLayerCase struct {
	name  string
	mat   PBRMaterial
	layer SpecularLayer
}

func specularLayerCases() []specularLayerCase {
	plastic := PBRMaterial{BaseColor: math3d.Vec3{X: 0.7, Y: 0.25, Z: 0.2}, Roughness: 0.35, IOR: 1.5}
	gold := PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 0.78, Z: 0.34}, Metallic: 1, Roughness: 0.3, IOR: 1.5}
	coated := plastic
	coated.Clearcoat, coated.ClearcoatRoughness = 0.8, 0.2
	velvet := PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.5, Y: 0.6, Z: 0.7}, Roughness: 0.5, IOR: 1.45,
		Rim:        RimFeature{Amount: 0.4, Tint: 0.5},
		Sheen:      SheenFeature{Color: [3]float32{0.6, 0.5, 0.7}, Roughness: 0.4},
		Subsurface: SubsurfaceFeature{Amount: 0.3, Color: [3]float32{1, 0.5, 0.3}},
	}
	tinted := SpecularLayer{SpecularFactor: 0.6, SpecularColor: [3]float32{1, 0.4, 2}}
	film := DefaultSpecularLayer()
	film.IridescenceFactor, film.IridescenceIOR, film.IridescenceThickness = 1, 1.3, 400
	return []specularLayerCase{
		{"default dielectric", plastic, DefaultSpecularLayer()},
		{"default metal", gold, DefaultSpecularLayer()},
		{"no specular", plastic, SpecularLayer{SpecularColor: [3]float32{1, 1, 1}}},
		{"tinted", plastic, tinted},
		{"film dielectric", plastic, film},
		{"film metal", gold, SpecularLayer{SpecularFactor: 1, SpecularColor: [3]float32{1, 1, 1}, IridescenceFactor: 0.7, IridescenceIOR: 1.8, IridescenceThickness: 250}},
		{"thin film", plastic, SpecularLayer{SpecularFactor: 1, SpecularColor: [3]float32{1, 1, 1}, IridescenceFactor: 1, IridescenceIOR: 1.3, IridescenceThickness: 0.01}},
		{"coated tint and film", coated, SpecularLayer{SpecularFactor: 0.8, SpecularColor: [3]float32{0.5, 1, 1}, IridescenceFactor: 0.5, IridescenceIOR: 1.4, IridescenceThickness: 600}},
		{"velvet film", velvet, SpecularLayer{SpecularFactor: 1, SpecularColor: [3]float32{1, 1, 1}, IridescenceFactor: 0.6, IridescenceIOR: 1.9, IridescenceThickness: 520}},
	}
}

// specularLayerCallWGSL returns the WGSL specular_layer call resolving c's layer at n·v = ndotv with coat normal coatN.
func specularLayerCallWGSL(c specularLayerCase, ndotv, coatN string) string {
	l := c.layer.sanitized()
	return fmt.Sprintf("specular_layer(vec3<f32>(%g, %g, %g), %g, %g, %g, %g, %g, %s, %s, %g, %g)",
		l.SpecularColor[0], l.SpecularColor[1], l.SpecularColor[2], l.SpecularFactor, dielectricF0FromIOR(c.mat.IOR),
		l.IridescenceFactor, l.IridescenceIOR, l.IridescenceThickness, ndotv, coatN, c.mat.Clearcoat, c.mat.ClearcoatRoughness)
}

// specularLayerLobesWGSL returns c's sheen and subsurface vectors as SceneMaterialFeatures carries them.
func specularLayerLobesWGSL(c specularLayerCase) (sheen, subsurface string, radius float32) {
	var u [MaterialLobeUniformSize]byte
	MaterialLobeUniform{Sheen: c.mat.Sheen, Subsurface: c.mat.Subsurface}.Encode(u[:])
	f := func(off int) float32 {
		return math.Float32frombits(uint32(u[off]) | uint32(u[off+1])<<8 | uint32(u[off+2])<<16 | uint32(u[off+3])<<24)
	}
	return fmt.Sprintf("vec4<f32>(%g, %g, %g, %g)", f(0), f(4), f(8), f(12)), fmt.Sprintf("vec4<f32>(%g, %g, %g, %g)", f(16), f(20), f(24), f(28)), f(32)
}

// TestSpecularLayerWGSLMatchesCPU evaluates pbr_brdf_specular_layer in a fragment shader for each case at two light and view pairs and checks the result, scaled to fill the 8-bit target, against EvaluatePBRSpecularLayer.
func TestSpecularLayerWGSLMatchesCPU(t *testing.T) {
	const w, h = 4, 4
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	n := math3d.Vec3{Z: 1}
	geoms := []struct{ v, l math3d.Vec3 }{
		{math3d.Vec3{X: 0.3, Y: 0.1, Z: 1}.Norm(), math3d.Vec3{X: -0.4, Y: 0.2, Z: 1}.Norm()},
		{math3d.Vec3{X: 0.85, Z: 0.5}.Norm(), math3d.Vec3{X: -0.6, Y: -0.3, Z: 0.7}.Norm()},
	}
	for _, c := range specularLayerCases() {
		for gi, g := range geoms {
			t.Run(fmt.Sprintf("%s/%d", c.name, gi), func(t *testing.T) {
				want := EvaluatePBRSpecularLayer(n, g.v, g.l, c.mat, c.layer)
				peak := maxChannel3(want)
				if !(peak > 0) {
					t.Fatalf("EvaluatePBRSpecularLayer = %v, want light", want)
				}
				scale := 0.9 / peak
				sheen, ss, _ := specularLayerLobesWGSL(c)
				vec := func(v math3d.Vec3) string { return fmt.Sprintf("vec3<f32>(%g, %g, %g)", v.X, v.Y, v.Z) }
				call := fmt.Sprintf("pbr_brdf_specular_layer(%s, vec3<f32>(1.0, 0.0, 0.0), %s, %s, %s, %g, %g, %g, %g, 0.0, %s, %s.w, %s)",
					vec(n), vec(g.v), vec(g.l), vec(c.mat.BaseColor), c.mat.Metallic, c.mat.Roughness, c.mat.Rim.Amount, c.mat.Rim.Tint, sheen, ss,
					specularLayerCallWGSL(c, fmt.Sprintf("%g", max(n.Dot(g.v), 1e-4)), vec(n)))
				src := PBRReflectWGSL + MaterialBRDFWGSL + SpecularLayerWGSL + `
@vertex
fn vs_main(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	let p = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u));
	return vec4<f32>(p * 2.0 - vec2<f32>(1.0), 0.0, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(` + call + fmt.Sprintf(" * %g, 1.0);\n}\n", scale)
				got := renderSpecularLayerProbe(t, sr, src)
				for i, pair := range [3][2]float32{{float32(got.R), want.X}, {float32(got.G), want.Y}, {float32(got.B), want.Z}} {
					if d := math.Abs(float64(pair[0]) - math.Round(float64(pair[1]*scale)*255)); !(d <= 2) {
						t.Fatalf("channel %d: GPU pixel %v (scale %g), CPU EvaluatePBRSpecularLayer %v", i, got, scale, want)
					}
				}
			})
		}
	}
}

func solidTestFace(size int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

func renderSpecularLayerProbe(t *testing.T, sr *gpu.SoftwareRenderer, src string) color.RGBA {
	t.Helper()
	dev := sr.Device()
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer pipe.Close()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	pass.SetPipeline(pipe)
	pass.Draw(3, 0)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()
	return img.RGBAAt(img.Bounds().Dx()/2, img.Bounds().Dy()/2)
}

// TestProbeIBLSpecularLayerWGSLMatchesCPU draws a quad facing the camera with evaluate_probe_ibl_specular_layer in place of the probe IBL of LitPBRProbeIBLWGSL, under colored irradiance and a solid prefiltered sky, and checks the center pixel against EvaluateProbeIBLSpecularLayer for each case.
func TestProbeIBLSpecularLayerWGSLMatchesCPU(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)
	lightBuf, err := NewLightBuffer(nil, dev, LightRig{}, LightBufferOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })
	probeIBL, err := NewGPUProbeIBLBuffer(nil, dev, ProbeIBLBufferOptions{Label: "speclayer"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = probeIBL.Close() })
	var sh IrradianceSH
	sh.Coeff[0] = [3]float32{0.4 / 0.28209479, 0.35 / 0.28209479, 0.3 / 0.28209479}
	sh.Coeff[2] = [3]float32{0.2 / 0.48860251, 0.1 / 0.48860251, -0.1 / 0.48860251}
	sky := &Cubemap{}
	for f := range ProbeCubeFaceCount {
		sky.Faces[f] = solidTestFace(8, color.RGBA{R: 150, G: 130, B: 110, A: 255})
	}
	skyPref, err := PrefilterEnvironment(sky, PrefilterOptions{BaseSize: 8, MipLevels: 3, SampleCount: 16})
	if err != nil {
		t.Fatal(err)
	}
	skyGPU, err := UploadCubemap(nil, dev, skyPref, CubemapUpload{Label: "speclayer-sky"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = skyGPU.Close() })
	if err := probeIBL.UpdateBlend(dev, sh, ProbeBlendResult{}, skyGPU, 1); err != nil {
		t.Fatal(err)
	}
	quad, err := UploadMesh(nil, dev, Mesh{
		Positions: []math3d.Vec3{{X: -3, Y: -3}, {X: 3, Y: -3}, {X: 3, Y: 3}, {X: -3, Y: 3}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{Y: 1}, {X: 1, Y: 1}, {X: 1}, {}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}, MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	const call = "evaluate_probe_ibl_clearcoat(in.world_pos, shade_n, shade_n, view_dir, pbr_draw.base_color.rgb, pbr_draw.pbr_params.x, pbr_draw.pbr_params.y, 1.0, pbr_draw.ext_params.x, pbr_draw.ext_params.y)"
	if !strings.Contains(LitPBRProbeIBLWGSL, call) {
		t.Fatalf("LitPBRProbeIBLWGSL no longer calls %s", call)
	}
	for _, c := range specularLayerCases() {
		t.Run(c.name, func(t *testing.T) {
			// The draw uniform carries no clearcoat, so only the layer's coat reaches the specular-layer IBL.
			drawMat := c.mat
			drawMat.Clearcoat, drawMat.ClearcoatRoughness = 0, 0
			drawBuf, err := NewPBRDrawBuffer(nil, dev, nil, NewPBRDrawUniform(math3d.Mat4Identity(), drawMat), false)
			if err != nil {
				t.Fatal(err)
			}
			defer drawBuf.Close()
			sheen, ss, radius := specularLayerLobesWGSL(c)
			layerCall := fmt.Sprintf("evaluate_probe_ibl_specular_layer(in.world_pos, shade_n, view_dir, pbr_draw.base_color.rgb, pbr_draw.pbr_params.x, pbr_draw.pbr_params.y, 1.0, %s, %s, material_subsurface_wrap(%g), %s)",
				sheen, ss, radius, specularLayerCallWGSL(c, "max(dot(shade_n, view_dir), 1e-4)", "shade_n"))
			src := strings.Replace(LitPBRProbeIBLWGSL, call, layerCall, 1) + MaterialFeaturesWGSL + SpecularLayerWGSL + ProbeIBLSpecularLayerWGSL
			layouts := make([]*gpu.BindGroupLayout, IBLGroup+1)
			layouts[CameraGroup], layouts[LightGroup], layouts[PBRDrawGroup], layouts[IBLGroup] = camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), probeIBL.Layout()
			pipe, err := newLitPBRPipeline(nil, dev, "speclayer-ibl", src, layouts, MeshVertexLayout(), dev.SurfaceFormat(), gpu.FormatDepth24Plus, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer pipe.Close()
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			pass.SetPipeline(pipe)
			pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
			lightBuf.Bind(pass)
			pass.SetBindGroup(PBRDrawGroup, drawBuf.BindGroup())
			probeIBL.Bind(pass)
			quad.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			got := sr.Image().RGBAAt(w/2, h/2)
			want := EvaluateProbeIBLSpecularLayer(sh, ProbeBlendResult{}, skyPref, 1, math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, c.mat, 1, c.layer)
			srgb := LinearToSRGB(math3d.Vec3{X: want[0], Y: want[1], Z: want[2]})
			for i, pair := range [3][2]float32{{float32(got.R), srgb.X}, {float32(got.G), srgb.Y}, {float32(got.B), srgb.Z}} {
				if d := math.Abs(float64(pair[0]) - math.Round(float64(math3d.Clamp(pair[1], 0, 1))*255)); !(d <= 2) {
					t.Fatalf("channel %d: GPU pixel %v, CPU EvaluateProbeIBLSpecularLayer %v (sRGB %v)", i, got, want, srgb)
				}
			}
		})
	}
}

// TestSpecularLayerDefaultsMatchIOR checks that the default layer shades as the IOR alone does, directly and under image-based light, and that each input changes the result.
func TestSpecularLayerDefaultsMatchIOR(t *testing.T) {
	n := math3d.Vec3{Z: 1}
	v := math3d.Vec3{X: 0.4, Z: 1}.Norm()
	l := math3d.Vec3{X: -0.3, Y: 0.5, Z: 1}.Norm()
	var sh IrradianceSH
	sh.Coeff[0] = [3]float32{1.4, 1.2, 1}
	for _, mat := range []PBRMaterial{
		{BaseColor: math3d.Vec3{X: 0.7, Y: 0.3, Z: 0.2}, Roughness: 0.4},
		{BaseColor: math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}, Metallic: 1, Roughness: 0.25},
		{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.6}, Metallic: 0.5, Roughness: 0.6, IOR: 1.5, Clearcoat: 0.7, ClearcoatRoughness: 0.3},
	} {
		got := EvaluatePBRSpecularLayer(n, v, l, mat, DefaultSpecularLayer())
		if want := EvaluatePBR(n, v, l, mat); !got.ApproxEqual(want, 1e-5) {
			t.Fatalf("%+v: EvaluatePBRSpecularLayer(default) = %v, EvaluatePBR %v", mat, got, want)
		}
		if mat.Clearcoat > 0 {
			continue
		}
		gotIBL := EvaluateProbeIBLSpecularLayer(sh, ProbeBlendResult{}, nil, 1, math3d.Vec3Zero(), n, v, mat, 1, DefaultSpecularLayer())
		wantIBL := EvaluateProbeIBL(sh, ProbeBlendResult{}, nil, 1, math3d.Vec3Zero(), n, v, [3]float32{mat.BaseColor.X, mat.BaseColor.Y, mat.BaseColor.Z}, mat.Metallic, mat.Roughness, 1)
		for i := range gotIBL {
			if !(math.Abs(float64(gotIBL[i]-wantIBL[i])) <= 1e-5) {
				t.Fatalf("%+v: EvaluateProbeIBLSpecularLayer(default) = %v, EvaluateProbeIBL %v", mat, gotIBL, wantIBL)
			}
		}
	}
	// A film thinner than its IOR's fade-in barely changes the reflection; every other layer changes it.
	for _, c := range specularLayerCases()[2:] {
		base := EvaluatePBRSpecularLayer(n, v, l, c.mat, DefaultSpecularLayer())
		if got := EvaluatePBRSpecularLayer(n, v, l, c.mat, c.layer); got.ApproxEqual(base, 1e-4) && c.name != "thin film" {
			t.Fatalf("%s: layer %+v shades as the default does (%v)", c.name, c.layer, got)
		}
	}
}

// TestSpecularLayerUniformEncode checks the uniform's layout and clamping.
func TestSpecularLayerUniformEncode(t *testing.T) {
	var buf [SpecularLayerUniformSize + 4]byte
	out := SpecularLayerUniform{
		Layer:        SpecularLayer{SpecularFactor: 2, SpecularColor: [3]float32{0.5, float32(math.NaN()), -1}, IridescenceFactor: 0.5, IridescenceIOR: 0.5, IridescenceThickness: 300},
		ThicknessMin: 400,
		IOR:          2,
	}.Encode(buf[:])
	if len(out) != SpecularLayerUniformSize {
		t.Fatalf("Encode returned %d bytes, want %d", len(out), SpecularLayerUniformSize)
	}
	f := func(i int) float32 {
		return math.Float32frombits(uint32(out[4*i]) | uint32(out[4*i+1])<<8 | uint32(out[4*i+2])<<16 | uint32(out[4*i+3])<<24)
	}
	// A minimum above the thickness stays: glTF lets an inverted range invert the thickness map.
	want := []float32{0.5, 0, 0, 1, 0.5, 1, 400, 300, dielectricF0FromIOR(2), 0, 0, 0}
	for i, w := range want {
		if got := f(i); !(math.Abs(float64(got-w)) <= 1e-6) {
			t.Fatalf("float %d = %v, want %v (all %v)", i, got, w, out)
		}
	}
}
