package render3d_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// grazingView is issue #4121's camera: 10 degrees above a +Y surface, looking along -Z.
var grazingView = math3d.Vec3{Y: float32(math.Sin(10 * math.Pi / 180)), Z: float32(math.Cos(10 * math.Pi / 180))}

// awayNormal is a normal-mapped shading normal on that surface tilted 20 degrees away from the camera, 100 degrees from grazingView, as the far slope of a baked bump is.
var awayNormal = math3d.Vec3{Y: float32(math.Cos(20 * math.Pi / 180)), Z: -float32(math.Sin(20 * math.Pi / 180))}

// TestEvaluatePBRShadingNormalFacingAwayKeepsDirectLight checks that a shading normal facing away from the viewer but toward the light keeps its direct light, with N·V clamped rather than the whole BRDF zeroed (#4121), while a light below the normal still adds nothing.
func TestEvaluatePBRShadingNormalFacingAwayKeepsDirectLight(t *testing.T) {
	if d := awayNormal.Dot(grazingView); !(d < -0.17 && d > -0.18) {
		t.Fatalf("awayNormal·grazingView = %v, want cos(100°)", d)
	}
	lights := []math3d.Vec3{{Y: 1}, math3d.Vec3{X: 0.4, Y: 0.8, Z: -0.45}.Norm()}
	matte := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 0.8}
	for name, mat := range map[string]render3d.PBRMaterial{
		"matte":     matte,
		"metal":     {BaseColor: math3d.Vec3{X: 1, Y: 0.76, Z: 0.33}, Metallic: 1, Roughness: 0.3},
		"clearcoat": {BaseColor: math3d.Vec3{X: 0.6, Y: 0.1, Z: 0.1}, Roughness: 0.5, Clearcoat: 1, ClearcoatRoughness: 0.2},
		"rim+sheen": {BaseColor: math3d.Vec3{X: 0.5, Y: 0.2, Z: 0.3}, Roughness: 0.7, Rim: render3d.RimFeature{Amount: 0.5, Tint: 0.3}, Sheen: render3d.SheenFeature{Color: [3]float32{1, 0.8, 0.9}, Roughness: 0.4}},
	} {
		for _, l := range lights {
			got := render3d.EvaluatePBR(awayNormal, grazingView, l, mat)
			if !finite3(got) || !(got.X > 0) || !(got.Y > 0) || !(got.Z > 0) {
				t.Errorf("%s: EvaluatePBR(normal facing away from the view, l=%v) = %v, want finite direct light in every channel", name, l, got)
			}
		}
	}
	// Lambert under Schlick Fresnel keeps most of a rough dielectric's diffuse.
	if got, lambert := render3d.EvaluatePBR(awayNormal, grazingView, lights[0], matte), matte.BaseColor.X/math.Pi; !(got.X >= 0.8*lambert) {
		t.Errorf("matte normal facing away from the view = %v, want about Lambert %v", got.X, lambert)
	}
	if got := render3d.EvaluatePBR(awayNormal, grazingView, math3d.Vec3{Y: -1}, matte); got != math3d.Vec3Zero() {
		t.Errorf("light below the normal = %v, want zero", got)
	}
}

// TestAreaLightShadingNormalFacingAwayKeepsDirectLight checks that an area light also lights a shading normal facing away from the viewer (#4121).
func TestAreaLightShadingNormalFacingAwayKeepsDirectLight(t *testing.T) {
	area := render3d.NewAreaClusterLight(math3d.Vec3{Y: 3}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3{X: 1, Y: 1, Z: 1}, 20, 40, 0.5, 0.5)
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 0.8}
	for name, m := range map[string]render3d.PBRMaterial{
		"plain":      mat,
		"subsurface": {BaseColor: mat.BaseColor, Roughness: mat.Roughness, Subsurface: render3d.SubsurfaceFeature{Amount: 0.3, Color: [3]float32{1, 0.5, 0.4}, Radius: 0.05}},
	} {
		got := render3d.ShadeClusteredPoint(math3d.Vec3{}, awayNormal, grazingView, m, render3d.LightRig{}, []render3d.ClusterLight{area})
		if !finite3(got) || !(got.X > 0.01) {
			t.Errorf("%s: area light on a normal facing away from the view = %v, want direct light", name, got)
		}
	}
}

// TestPBRBRDFWGSLMatchesCPUForShadingNormalFacingAway evaluates pbr_brdf, pbr_brdf_clearcoat and pbr_brdf_optical on the software device for normals facing toward and away from a grazing viewer and compares each with EvaluatePBR, so the rasterizer and the CPU reference agree on the clamped N·V (#4121).
func TestPBRBRDFWGSLMatchesCPUForShadingNormalFacingAway(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats([]float32{-1, -1, 3, -1, -1, 3})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vb.Close() })
	vec := func(v math3d.Vec3) string { return fmt.Sprintf("vec3<f32>(%g, %g, %g)", v.X, v.Y, v.Z) }
	l := math3d.Vec3{X: 0.3, Y: 0.9, Z: 0.2}.Norm()
	normals := map[string]math3d.Vec3{"facing": {Y: 1}, "away": awayNormal}
	cases := []struct {
		name string
		mat  render3d.PBRMaterial
		call func(n math3d.Vec3) string
	}{
		{"matte", render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.7, Y: 0.5, Z: 0.3}, Roughness: 0.8}, func(n math3d.Vec3) string {
			return fmt.Sprintf("pbr_brdf(%s, %s, %s, vec3<f32>(0.7, 0.5, 0.3), 0.0, 0.8)", vec(n), vec(grazingView), vec(l))
		}},
		{"metal", render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.9, Y: 0.7, Z: 0.4}, Metallic: 1, Roughness: 0.6}, func(n math3d.Vec3) string {
			return fmt.Sprintf("pbr_brdf(%s, %s, %s, vec3<f32>(0.9, 0.7, 0.4), 1.0, 0.6)", vec(n), vec(grazingView), vec(l))
		}},
		{"clearcoat", render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.6, Y: 0.2, Z: 0.2}, Roughness: 0.7, Clearcoat: 1, ClearcoatRoughness: 0.6}, func(n math3d.Vec3) string {
			return fmt.Sprintf("pbr_brdf_clearcoat(%s, %s, %s, %s, vec3<f32>(0.6, 0.2, 0.2), 0.0, 0.7, 1.0, 0.6)", vec(n), vec(n), vec(grazingView), vec(l))
		}},
		{"rim+sheen", render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.5, Y: 0.2, Z: 0.3}, Roughness: 0.7, Rim: render3d.RimFeature{Amount: 0.5, Tint: 0.3}, Sheen: render3d.SheenFeature{Color: [3]float32{0.6, 0.5, 0.55}, Roughness: 0.5}}, func(n math3d.Vec3) string {
			return fmt.Sprintf("pbr_brdf_optical(%s, vec3<f32>(1.0, 0.0, 0.0), %s, %s, vec3<f32>(0.5, 0.2, 0.3), 0.0, 0.7, 0.5, 0.3, 0.0, vec4<f32>(0.6, 0.5, 0.55, 0.5), 0.0, 0.04, 0.0)", vec(n), vec(grazingView), vec(l))
		}},
	}
	for _, tc := range cases {
		for side, n := range normals {
			want := render3d.EvaluatePBR(n, grazingView, l, tc.mat)
			if !(want.X > 0) || !(want.X < 1) || !(want.Y < 1) || !(want.Z < 1) {
				t.Fatalf("%s %s: EvaluatePBR = %v, want inside (0, 1) so the 8-bit target holds it", tc.name, side, want)
			}
			src := render3d.PBRReflectWGSL + render3d.MaterialBRDFWGSL + fmt.Sprintf(`
@vertex
fn vs_main(@location(0) p: vec2<f32>) -> @builtin(position) vec4<f32> {
	return vec4<f32>(p, 0.0, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(clamp(%s, vec3<f32>(0.0), vec3<f32>(1.0)), 1.0);
}
`, tc.call(n))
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
			got := sr.Image().RGBAAt(0, 0)
			for i, ch := range []struct {
				g uint8
				w float32
			}{{got.R, want.X}, {got.G, want.Y}, {got.B, want.Z}} {
				if d := math.Abs(float64(ch.g) - math.Round(float64(ch.w)*255)); !(d <= 1) {
					t.Errorf("%s %s channel %d: WGSL wrote %d, want EvaluatePBR %v", tc.name, side, i, ch.g, ch.w)
				}
			}
		}
	}
}
