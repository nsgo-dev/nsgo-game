package render3d

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestProbeIBLLobesWGSLMatchesCPU draws a quad facing the camera with evaluate_probe_ibl_lobes in place of the probe IBL of LitPBRProbeIBLWGSL, under irradiance that is bright above the quad's front and colored behind it, and checks the center pixel against EvaluateProbeIBLLobes for no lobes, sheen, thin and solid subsurface, and both.
func TestProbeIBLLobesWGSLMatchesCPU(t *testing.T) {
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
	mat := PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.7}
	drawBuf, err := NewPBRDrawBuffer(nil, dev, nil, NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = drawBuf.Close() })
	probeIBL, err := NewGPUProbeIBLBuffer(nil, dev, ProbeIBLBufferOptions{Label: "lobes"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = probeIBL.Close() })
	// Irradiance 0.5 everywhere plus 0.3 toward +Z (the quad's front) in white, and a tint that is stronger toward -Z.
	var sh IrradianceSH
	sh.Coeff[0] = [3]float32{0.5 / 0.28209479, 0.45 / 0.28209479, 0.4 / 0.28209479}
	sh.Coeff[2] = [3]float32{0.3 / 0.48860251, 0.1 / 0.48860251, -0.2 / 0.48860251}
	if err := probeIBL.UpdateBlend(dev, sh, ProbeBlendResult{}, nil, 1); err != nil {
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

	const call = "evaluate_probe_ibl_clearcoat(in.world_pos, in.world_normal, in.world_normal, view_dir, pbr_draw.base_color.rgb, pbr_draw.pbr_params.x, pbr_draw.pbr_params.y, 1.0, pbr_draw.ext_params.x, pbr_draw.ext_params.y)"
	if !strings.Contains(LitPBRProbeIBLWGSL, call) {
		t.Fatalf("LitPBRProbeIBLWGSL no longer calls %s", call)
	}
	sheen := SheenFeature{Color: [3]float32{0.9, 0.7, 0.8}, Roughness: 0.4}
	thin := SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 0.4, 0.2}}
	solid := SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.1}
	for _, tc := range []struct {
		name  string
		lobes MaterialLobeUniform
	}{
		{"none", MaterialLobeUniform{}},
		{"sheen", MaterialLobeUniform{Sheen: sheen}},
		{"thin", MaterialLobeUniform{Subsurface: thin}},
		{"solid", MaterialLobeUniform{Subsurface: solid}},
		{"sheen and thin", MaterialLobeUniform{Sheen: sheen, Subsurface: thin}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var u [MaterialLobeUniformSize]byte
			tc.lobes.Encode(u[:])
			f := func(off int) float32 {
				return math.Float32frombits(uint32(u[off]) | uint32(u[off+1])<<8 | uint32(u[off+2])<<16 | uint32(u[off+3])<<24)
			}
			lobesCall := fmt.Sprintf("evaluate_probe_ibl_lobes(in.world_pos, in.world_normal, view_dir, pbr_draw.base_color.rgb, pbr_draw.pbr_params.x, pbr_draw.pbr_params.y, 1.0, vec4<f32>(%g, %g, %g, %g), vec4<f32>(%g, %g, %g, %g), material_subsurface_wrap(%g))",
				f(0), f(4), f(8), f(12), f(16), f(20), f(24), f(28), f(32))
			src := strings.Replace(LitPBRProbeIBLWGSL, call, lobesCall, 1) + MaterialFeaturesWGSL + ProbeIBLLobesWGSL
			layouts := make([]*gpu.BindGroupLayout, IBLGroup+1)
			layouts[CameraGroup], layouts[LightGroup], layouts[PBRDrawGroup], layouts[IBLGroup] = camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), probeIBL.Layout()
			pipe, err := newLitPBRPipeline(nil, dev, "lobes-ibl", src, layouts, MeshVertexLayout(), dev.SurfaceFormat(), gpu.FormatDepth24Plus, 1)
			if err != nil {
				t.Fatal(err)
			}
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
			want := EvaluateProbeIBLLobes(sh, ProbeBlendResult{}, nil, 1, math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, [3]float32{mat.BaseColor.X, mat.BaseColor.Y, mat.BaseColor.Z}, mat.Metallic, mat.Roughness, 1, tc.lobes)
			srgb := LinearToSRGB(math3d.Vec3{X: want[0], Y: want[1], Z: want[2]})
			for i, pair := range [3][2]float32{{float32(got.R), srgb.X}, {float32(got.G), srgb.Y}, {float32(got.B), srgb.Z}} {
				if d := math.Abs(float64(pair[0]) - math.Round(float64(math3d.Clamp(pair[1], 0, 1))*255)); d > 2 {
					t.Fatalf("channel %d: GPU pixel %v, CPU EvaluateProbeIBLLobes %v (sRGB %v)", i, got, want, srgb)
				}
			}
		})
	}
	// The lobes change the light: a thin surface gathers the tinted light behind it, which differs from the solid one's.
	none := EvaluateProbeIBLLobes(sh, ProbeBlendResult{}, nil, 1, math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, [3]float32{0.8, 0.6, 0.5}, 0, 0.7, 1, MaterialLobeUniform{})
	thinOut := EvaluateProbeIBLLobes(sh, ProbeBlendResult{}, nil, 1, math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, [3]float32{0.8, 0.6, 0.5}, 0, 0.7, 1, MaterialLobeUniform{Subsurface: thin})
	solidOut := EvaluateProbeIBLLobes(sh, ProbeBlendResult{}, nil, 1, math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, [3]float32{0.8, 0.6, 0.5}, 0, 0.7, 1, MaterialLobeUniform{Subsurface: solid})
	if none == thinOut || thinOut == solidOut || none == solidOut {
		t.Fatalf("IBL none %v, thin %v, solid %v: want the lobes to change it", none, thinOut, solidOut)
	}
	if none != EvaluateProbeIBL(sh, ProbeBlendResult{}, nil, 1, math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, [3]float32{0.8, 0.6, 0.5}, 0, 0.7, 1) {
		t.Fatal("EvaluateProbeIBLLobes without lobes differs from EvaluateProbeIBL")
	}
}

// TestClusterLightLobesMatchShadePoint checks the CPU reference of the clustered feature shading: a point light shades sheen and subsurface as ShadePoint shades an equal point light, a thin surface catching it from behind; and an area light without lobes shades as areaLightRadiance, while with a thin subsurface it lights the surface from behind.
func TestClusterLightLobesMatchShadePoint(t *testing.T) {
	n, v := math3d.Vec3{Z: 1}, math3d.Vec3{X: 0.3, Z: 1}.Norm()
	base := PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.6}
	withLobes := base
	withLobes.Sheen = SheenFeature{Color: [3]float32{0.9, 0.7, 0.8}, Roughness: 0.4}
	withLobes.Subsurface = SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.4, 0.2}}
	for _, pos := range []math3d.Vec3{{X: 1, Y: 0.5, Z: 2}, {X: 0.5, Y: 0.2, Z: -2}} {
		pl := PointLight{Position: pos, Color: math3d.Vec3{X: 1, Y: 0.9, Z: 0.8}, Intensity: 6, Range: 10}
		cl, err := ClusterLightFromPoint(pl)
		if err != nil {
			t.Fatal(err)
		}
		got := ShadeClusteredPoint(math3d.Vec3Zero(), n, v, withLobes, LightRig{}, []ClusterLight{cl})
		want := ShadePoint(math3d.Vec3Zero(), n, v, withLobes, LightRig{Point: []PointLight{pl}})
		if !got.ApproxEqual(want, 1e-5) || !(want.X > 0) {
			t.Fatalf("light at %v: clustered %v, ShadePoint %v", pos, got, want)
		}
	}
	area := NewAreaClusterLight(math3d.Vec3{Z: -1.5}, math3d.Vec3{Z: 1}, math3d.Vec3{X: 1}, math3d.Vec3One(), 8, 10, 1, 0.6)
	if got, want := clusterLightRadiance(area, math3d.Vec3Zero(), n, v, base), areaLightRadiance(area, math3d.Vec3Zero(), n, v, base); got != want {
		t.Fatalf("area light without lobes = %v, want areaLightRadiance's %v", got, want)
	}
	if back := clusterLightRadiance(area, math3d.Vec3Zero(), n, v, withLobes); !(back.X > 0) {
		t.Fatalf("area light behind a thin subsurface = %v, want it to light the surface", back)
	}
}
