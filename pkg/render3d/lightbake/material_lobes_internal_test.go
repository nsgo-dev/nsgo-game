package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

// TestRenderCameraSheenAndSubsurfaceMatchShadePoint checks a plane under one directional light, seen at an angle by an orthographic camera, against render3d.ShadePoint for sheen, a thin subsurface and a solid one, with the light above the plane and, for subsurface, below it: through the back of the thin plane and just past the solid one's terminator.
func TestRenderCameraSheenAndSubsurfaceMatchShadePoint(t *testing.T) {
	const intensity = 3
	view := math3d.Vec3{X: 0.5, Y: 0.3, Z: 1}.Norm()
	cam := scene3d.NewOrthographicCamera(view.Scale(5), 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	base := math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.3}
	sheen := render3d.SheenFeature{Color: [3]float32{0.9, 0.7, 0.8}, Roughness: 0.4}
	thin := render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.4, 0.2}}
	solid := render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.05}
	for _, tc := range []struct {
		name  string
		mat   Material
		theta float64
	}{
		{"brushed", Material{BaseColor: base, Roughness: 0.5, Anisotropy: render3d.AnisotropyFeature{Strength: 0.85, Rotation: 0.8}}, 0.55},
		{"sheen", Material{BaseColor: base, Roughness: 0.7, Sheen: sheen}, 1.1},
		{"thin subsurface front", Material{BaseColor: base, Roughness: 0.7, Subsurface: thin}, 0.6},
		{"thin subsurface back", Material{BaseColor: base, Roughness: 0.7, Subsurface: thin}, 2.4},
		{"solid subsurface front", Material{BaseColor: base, Roughness: 0.7, Subsurface: solid}, 0.6},
		{"solid subsurface past terminator", Material{BaseColor: base, Roughness: 0.7, Subsurface: solid}, 1.8},
		{"sheen and subsurface", Material{BaseColor: base, Roughness: 0.5, Clearcoat: 0.5, Sheen: sheen, Subsurface: solid}, 0.9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toLight := math3d.Vec3{X: -float32(math.Sin(tc.theta)), Z: float32(math.Cos(tc.theta))}
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: tc.mat}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 4, Height: 4, Samples: 4, DirectOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			pbr := render3d.PBRMaterial{BaseColor: tc.mat.BaseColor, Roughness: tc.mat.Roughness, Clearcoat: tc.mat.Clearcoat, Sheen: tc.mat.Sheen, Subsurface: tc.mat.Subsurface, Anisotropy: tc.mat.Anisotropy}
			rig := render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}}}
			want := render3d.ShadePoint(math3d.Vec3{}, math3d.Vec3{Z: 1}, view, pbr, rig)
			if !(want.X > 1e-3) {
				t.Fatalf("ShadePoint = %v, want a lit surface", want)
			}
			for i, c := range img.Pix {
				if relErr(c.X, want.X) > 1e-4 || relErr(c.Y, want.Y) > 1e-4 || relErr(c.Z, want.Z) > 1e-4 {
					t.Fatalf("pixel %d = %v, want ShadePoint's %v", i, c, want)
				}
			}
		})
	}
}

// TestSubsurfaceScatterMatchesEvalCos checks that the directions scatterSub draws, weighted as it weights them, integrate the same light as evalCos integrated over the sphere by uniform sampling, for a thin and a solid subsurface with sheen: sampleAll, pdf and evalCos agree.
func TestSubsurfaceScatterMatchesEvalCos(t *testing.T) {
	n, fn := math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}
	v := math3d.Vec3{X: 0.6, Z: 0.8}
	for name, ss := range map[string]render3d.SubsurfaceFeature{
		"thin":  {Amount: 0.7, Color: [3]float32{1, 0.5, 0.3}},
		"solid": {Amount: 0.7, Color: [3]float32{1, 0.5, 0.3}, Radius: 0.1},
	} {
		t.Run(name, func(t *testing.T) {
			m := Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.7, Z: 0.5}, Roughness: 0.5, Sheen: render3d.SheenFeature{Color: [3]float32{0.5, 0.5, 0.5}, Roughness: 0.5}, Subsurface: ss}
			s := newSurface(&m, m.BaseColor, n.Dot(v))
			if !(s.pSub > 0) {
				t.Fatalf("pSub = %v, want the subsurface lobe sampled", s.pSub)
			}
			const samples = 400000
			rng := newTexelRNG(1, 2, 3, 4)
			var sampled, uniform math3d.Vec3
			for range samples {
				u := rng.float32() * (s.pSub + s.pDiffuse + s.pSpec + s.pCoat)
				if _, w, _, _, ok := s.scatterSub(math3d.Vec3{}, n, fn, v, 1, u, rng.float32(), rng.float32()); ok {
					sampled = sampled.Add(w)
				}
				// A uniform direction on the sphere, density 1 / (4 pi).
				z := 1 - 2*rng.float32()
				r := float32(math.Sqrt(float64(max(1-z*z, 0))))
				phi := 2 * math.Pi * float64(rng.float32())
				l := math3d.Vec3{X: r * float32(math.Cos(phi)), Y: r * float32(math.Sin(phi)), Z: z}
				uniform = uniform.Add(s.evalCos(n, fn, v, l).Scale(4 * math.Pi))
			}
			sampled, uniform = sampled.Scale(1.0/samples), uniform.Scale(1.0/samples)
			if relErr(sampled.X, uniform.X) > 0.02 || relErr(sampled.Y, uniform.Y) > 0.02 || relErr(sampled.Z, uniform.Z) > 0.02 {
				t.Fatalf("importance-sampled albedo %v, uniformly sampled %v, want within 2%%", sampled, uniform)
			}
		})
	}
}
