package render3d_test

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestMaterialLobeUniformEncodeAndSanitize(t *testing.T) {
	if render3d.MaterialLobeUniformSize != 48 {
		t.Fatalf("MaterialLobeUniformSize = %d, want 48", render3d.MaterialLobeUniformSize)
	}
	var zero render3d.MaterialLobeUniform
	if zero.Enabled() {
		t.Fatal("zero MaterialLobeUniform reported Enabled")
	}
	u := render3d.MaterialLobeUniform{
		Sheen:      render3d.SheenFeature{Color: [3]float32{0.3, 0.2, 0.1}, Roughness: 0.6},
		Subsurface: render3d.SubsurfaceFeature{Amount: 0.25, Color: [3]float32{1, 0.4, 0.3}, Radius: 0.05},
	}
	if !u.Enabled() {
		t.Fatal("populated MaterialLobeUniform reported !Enabled")
	}
	var buf [render3d.MaterialLobeUniformSize]byte
	got := u.Encode(buf[:])
	f := func(i int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(got[4*i:])) }
	want := []float32{0.3, 0.2, 0.1, 0.6, 1, 0.4, 0.3, 0.25, 0.05, 0, 0, 0}
	for i, w := range want {
		if !(math.Abs(float64(f(i)-w)) <= 1e-6) {
			t.Errorf("lane %d = %v, want %v", i, f(i), w)
		}
	}

	nan := float32(math.NaN())
	bad := render3d.MaterialLobeUniform{
		Sheen:      render3d.SheenFeature{Color: [3]float32{nan, -1, 0.5}, Roughness: float32(math.Inf(1))},
		Subsurface: render3d.SubsurfaceFeature{Amount: 3, Color: [3]float32{nan, 2, -1}, Radius: nan},
	}
	got = bad.Encode(buf[:])
	want = []float32{0, 0, 0.5, 0, 0, 2, 0, 1, 0, 0, 0, 0}
	for i, w := range want {
		if f(i) != w {
			t.Errorf("sanitized lane %d = %v, want %v", i, f(i), w)
		}
	}

	// A disabled lobe encodes as zeros whatever its other fields hold.
	off := render3d.MaterialLobeUniform{
		Sheen:      render3d.SheenFeature{Roughness: 0.4},
		Subsurface: render3d.SubsurfaceFeature{Color: [3]float32{1, 1, 1}, Radius: 1},
	}
	if off.Enabled() {
		t.Fatal("lobes with zero sheen color and zero subsurface amount reported Enabled")
	}
	for i, b := range off.Encode(buf[:]) {
		if b != 0 {
			t.Fatalf("disabled lobes byte %d = %d, want 0", i, b)
		}
	}
}

func TestEvaluatePBRAndShadePointLobes(t *testing.T) {
	n := math3d.Vec3{Z: 1}
	l := math3d.Vec3{Y: 0.4, Z: 0.9165151}.Norm()
	vCenter := math3d.Vec3{Z: 1}
	vEdge := math3d.Vec3{X: 0.96, Z: 0.28}.Norm()
	base := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6}, Roughness: 0.8}

	// Sheen brightens grazing views far more than head-on ones.
	sheen := base
	sheen.Sheen = render3d.SheenFeature{Color: [3]float32{1, 1, 1}, Roughness: 1}
	centerGain := render3d.EvaluatePBR(n, vCenter, l, sheen).X - render3d.EvaluatePBR(n, vCenter, l, base).X
	edgeGain := render3d.EvaluatePBR(n, vEdge, l, sheen).X - render3d.EvaluatePBR(n, vEdge, l, base).X
	if !(edgeGain > 0.04) || !(edgeGain > centerGain) {
		t.Fatalf("sheen gain at the edge %v, head on %v: want a clear gain growing toward grazing", edgeGain, centerGain)
	}

	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -1}, // travels along -X, so it grazes a +Z-facing surface
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3,
		}},
	}
	// The light lies in the surface plane (N·L = 0): Lambert gives nothing, while a solid surface's wrap scatters some of it, tinted. The curvature of a sphere of radius 0.1 wraps a radius of 0.05 by 0.5.
	solid := base
	solid.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 0.3, 0.2}, Radius: 0.05}
	solid.Curvature = 10
	plain := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, base, rig)
	wrapped := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, solid, rig)
	if !(wrapped.X > plain.X+0.02) || !(wrapped.X > wrapped.Y) {
		t.Fatalf("solid subsurface at the terminator = %v, plain %v: want a red-tinted gain", wrapped, plain)
	}

	// A thin surface passes light from behind and none of the wrap.
	behind := render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 3}}}
	thin := base
	thin.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 1, 1}}
	if got := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, base, behind); !(got.Len() <= 1e-6) {
		t.Fatalf("plain surface lit from behind = %v, want 0", got)
	}
	got := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, thin, behind)
	want := 0.5 * 0.6 / 3.14159265 * 3
	if !(math.Abs(float64(got.X)-want) <= 1e-4) {
		t.Fatalf("thin subsurface lit from behind = %v, want %v per channel", got, want)
	}
	if got := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, thin, rig); !(got.Sub(render3d.ShadePoint(math3d.Vec3{}, n, vCenter, base, rig)).Len() <= 1e-6) {
		t.Fatalf("thin subsurface at the terminator = %v, want the plain surface's light", got)
	}

	// Front-lit, subsurface trades Lambert for its tinted share without adding energy.
	front := render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1}}}
	lit := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, base, front)
	for _, m := range []render3d.PBRMaterial{solid, thin} {
		if got := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, m, front); !(got.X <= lit.X+1e-4) {
			t.Fatalf("subsurface %+v front-lit = %v, brighter than plain %v", m.Subsurface, got, lit)
		}
	}
}

func TestMaterialFeaturesWGSLLobesCompileAndKeepWrappers(t *testing.T) {
	for _, name := range []string{
		"fn pbr_brdf_features(", "fn pbr_brdf_features_lobes(",
		"fn shade_pbr_features_layered_spots_ao(", "fn shade_pbr_features_lobes_layered_spots_ao(",
		"fn material_subsurface_wrap(", "fn material_subsurface_wrap_curved(", "fn material_sheen_charlie(", "struct MaterialLobeUniform",
	} {
		if !strings.Contains(render3d.MaterialFeaturesWGSL, name) {
			t.Errorf("MaterialFeaturesWGSL lacks %q", name)
		}
	}
	for _, fallback := range []bool{false, true} {
		src := render3d.ClusteredFeaturesWGSL(fallback)
		for _, name := range []string{"fn shade_pbr_clustered_features_layered_spots_ao(", "fn shade_pbr_clustered_features_lobes_layered_spots_ao(", "fn cluster_light_radiance_features_lobes_shadowed("} {
			if !strings.Contains(src, name) {
				t.Errorf("ClusteredFeaturesWGSL(%v) lacks %q", fallback, name)
			}
		}
	}
	// The helpers alone compile: pow, exp and the wrap stay valid WGSL on every backend.
	src := render3d.MaterialFeaturesWGSL[:strings.Index(render3d.MaterialFeaturesWGSL, "fn material_fallback_tangent(")] + `
@fragment
fn fs_main(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
	let s = material_sheen_charlie(0.5, 0.4, 0.6, 0.3) + material_sheen_albedo(0.2, 0.5);
	let w = material_subsurface_term(-0.2, material_subsurface_wrap(0.05));
	return vec4<f32>(s, w, 0.0, 1.0);
}
`
	if _, err := gpu.CompileWGSL(src); err != nil {
		t.Fatalf("lobe helpers do not compile: %v", err)
	}
}

// TestCPUReferencesWrapSolidSubsurfaceByCurvature checks that ShadePoint and ShadeClusteredPoint wrap a solid subsurface lit from just below its horizon by the wrap SubsurfaceWrap makes of PBRMaterial.Curvature, for directional, point, spot and area lights: a flat surface stays dark, UnknownCurvature shades as the curvature that wraps by the fixed 0.5 does, and more curvature lights the surface more, up to the full wrap.
func TestCPUReferencesWrapSolidSubsurfaceByCurvature(t *testing.T) {
	p, n, v := math3d.Vec3{}, math3d.Vec3{Z: 1}, math3d.Vec3{X: -0.2, Z: 1}.Norm()
	toLight := math3d.Vec3{X: 1, Z: -0.2}.Norm()
	white := math3d.Vec3{X: 1, Y: 1, Z: 1}
	point := render3d.PointLight{Position: toLight.Scale(2), Color: white, Intensity: 8, Range: 10}
	spot := render3d.SpotLight{Position: toLight.Scale(2), Direction: toLight.Scale(-1), Color: white, Intensity: 8, Range: 10, InnerConeAngle: 0.3, OuterConeAngle: 0.5}
	clusterPoint, err := render3d.ClusterLightFromPoint(point)
	if err != nil {
		t.Fatal(err)
	}
	clusterSpot, err := render3d.ClusterLightFromSpot(spot)
	if err != nil {
		t.Fatal(err)
	}
	area := render3d.NewAreaClusterLight(toLight.Scale(2), toLight.Scale(-1), math3d.Vec3{Y: 1}, white, 8, 10, 0.1, 0.1)
	refs := []struct {
		name  string
		shade func(render3d.PBRMaterial) math3d.Vec3
	}{
		{"ShadePoint directional", func(m render3d.PBRMaterial) math3d.Vec3 {
			return render3d.ShadePoint(p, n, v, m, render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: toLight.Scale(-1), Color: white, Intensity: 3}}})
		}},
		{"ShadePoint point", func(m render3d.PBRMaterial) math3d.Vec3 {
			return render3d.ShadePoint(p, n, v, m, render3d.LightRig{Point: []render3d.PointLight{point}})
		}},
		{"ShadePoint spot", func(m render3d.PBRMaterial) math3d.Vec3 {
			return render3d.ShadePoint(p, n, v, m, render3d.LightRig{Spot: []render3d.SpotLight{spot}})
		}},
		{"ShadeClusteredPoint point", func(m render3d.PBRMaterial) math3d.Vec3 {
			return render3d.ShadeClusteredPoint(p, n, v, m, render3d.LightRig{}, []render3d.ClusterLight{clusterPoint})
		}},
		{"ShadeClusteredPoint spot", func(m render3d.PBRMaterial) math3d.Vec3 {
			return render3d.ShadeClusteredPoint(p, n, v, m, render3d.LightRig{}, []render3d.ClusterLight{clusterSpot})
		}},
		{"ShadeClusteredPoint area", func(m render3d.PBRMaterial) math3d.Vec3 {
			return render3d.ShadeClusteredPoint(p, n, v, m, render3d.LightRig{}, []render3d.ClusterLight{area})
		}},
	}
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.7, Subsurface: render3d.SubsurfaceFeature{Amount: 0.8, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.05}}
	at := func(curvature float32) render3d.PBRMaterial {
		m := mat
		m.Curvature = curvature
		return m
	}
	for _, ref := range refs {
		t.Run(ref.name, func(t *testing.T) {
			if got := ref.shade(at(0)); !(got.Len() <= 1e-6) {
				t.Fatalf("flat surface = %v, want dark", got)
			}
			half, unknown := ref.shade(at(10)), ref.shade(at(render3d.UnknownCurvature))
			if !(half.X > 1e-3) || !half.ApproxEqual(unknown, 1e-6) {
				t.Fatalf("curvature 10 (wrap 0.5) = %v, UnknownCurvature = %v: want equal and lit", half, unknown)
			}
			if slight, full := ref.shade(at(5)), ref.shade(at(40)); !(slight.X < half.X) || !(full.X > half.X) {
				t.Fatalf("curvature 5, 10, 40 = %v, %v, %v: want the light growing with the wrap", slight, half, full)
			}
		})
	}
}

// TestSubsurfaceWrapScalesByCurvature checks that a solid subsurface wraps by its radius times the surface curvature up to half-Lambert, falls back to the fixed wrap where the curvature is unknown, and that a thin surface ignores the curvature.
func TestSubsurfaceWrapScalesByCurvature(t *testing.T) {
	nan := float32(math.NaN())
	for _, tc := range []struct{ radius, curvature, want float32 }{
		{0, 5, -1},
		{nan, 5, -1},
		{0.1, 0, 0},
		{0.1, 2, 0.2},
		{0.05, 10, 0.5},
		{0.5, 4, 1},
		{0.1, float32(math.Inf(1)), 1},
		{0.1, -1, 0.5},
		{0.1, nan, 0.5},
	} {
		if got := render3d.SubsurfaceWrap(tc.radius, tc.curvature); !(math.Abs(float64(got-tc.want)) <= 1e-6) {
			t.Errorf("SubsurfaceWrap(%v, %v) = %v, want %v", tc.radius, tc.curvature, got, tc.want)
		}
	}
}

// TestSubsurfaceWrapWGSLMatchesCPU renders material_subsurface_wrap_curved on the software device and compares it with SubsurfaceWrap.
func TestSubsurfaceWrapWGSLMatchesCPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats([]float32{-1, -1, 3, -1, -1, 3})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vb.Close() })
	prelude := render3d.MaterialFeaturesWGSL[:strings.Index(render3d.MaterialFeaturesWGSL, "fn material_fallback_tangent(")]
	for _, tc := range [][2]float32{{0, 3}, {0.1, 0}, {0.1, 3}, {0.05, 30}, {0.2, -1}} {
		src := prelude + fmt.Sprintf(`
@vertex
fn vs_main(@location(0) p: vec2<f32>) -> @builtin(position) vec4<f32> {
	return vec4<f32>(p, 0.0, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	let w = material_subsurface_wrap_curved(%g, %g);
	return vec4<f32>((w + 1.0) * 0.5, 0.0, 0.0, 1.0);
}
`, tc[0], tc[1])
		mod, err := gpu.CompileWGSL(src)
		if err != nil {
			t.Fatalf("CompileWGSL: %v", err)
		}
		pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{{Stride: 8, Attributes: []gpu.VertexAttribute{{Location: 0, Format: gpu.VertexFloat32x2}}}},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
		})
		if err != nil {
			t.Fatalf("CreatePipeline: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
		pass.SetPipeline(pipe)
		pass.SetVertexBuffer(0, vb, 0)
		pass.Draw(3, 0)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		_ = pipe.Close()
		want := render3d.SubsurfaceWrap(tc[0], tc[1])
		if got := sr.Image().RGBAAt(0, 0).R; !(math.Abs(float64(got)-math.Round(float64(want+1)/2*255)) <= 1) {
			t.Errorf("material_subsurface_wrap_curved(%v, %v) wrote %d, want SubsurfaceWrap %v", tc[0], tc[1], got, want)
		}
	}
}
