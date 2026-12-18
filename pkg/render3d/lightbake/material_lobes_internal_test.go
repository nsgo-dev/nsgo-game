package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// TestRenderCameraSheenAndSubsurfaceMatchShadePoint checks a plane under one directional light, seen at an angle by an orthographic camera, against render3d.ShadePoint for sheen, a thin subsurface and a solid one, with the light above the plane and, for subsurface, below it: through the back of the thin plane, while the flat solid one has no curvature to wrap the light past its terminator by and stays dark.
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
		dark  bool
	}{
		{"brushed", Material{BaseColor: base, Roughness: 0.5, Anisotropy: render3d.AnisotropyFeature{Strength: 0.85, Rotation: 0.8}}, 0.55, false},
		{"sheen", Material{BaseColor: base, Roughness: 0.7, Sheen: sheen}, 1.1, false},
		{"thin subsurface front", Material{BaseColor: base, Roughness: 0.7, Subsurface: thin}, 0.6, false},
		{"thin subsurface back", Material{BaseColor: base, Roughness: 0.7, Subsurface: thin}, 2.4, false},
		{"solid subsurface front", Material{BaseColor: base, Roughness: 0.7, Subsurface: solid}, 0.6, false},
		{"solid subsurface past terminator", Material{BaseColor: base, Roughness: 0.7, Subsurface: solid}, 1.8, true},
		{"sheen and subsurface", Material{BaseColor: base, Roughness: 0.5, Clearcoat: 0.5, Sheen: sheen, Subsurface: solid}, 0.9, false},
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
			want := flatShadePoint(view, pbr, toLight, intensity)
			if tc.dark {
				for i, c := range img.Pix {
					if c.Len() > 1e-6 {
						t.Fatalf("pixel %d = %v, want dark", i, c)
					}
				}
				return
			}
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

// flatShadePoint returns render3d.ShadePoint at a point of the plane z = 0 seen from v under one directional light of the given intensity arriving from toLight, as RenderCamera shades the flat plane: ShadePoint knows no curvature and wraps a solid subsurface by a fixed width, which the plane's zero curvature replaces by no wrap.
func flatShadePoint(v math3d.Vec3, pbr render3d.PBRMaterial, toLight math3d.Vec3, intensity float32) math3d.Vec3 {
	n := math3d.Vec3{Z: 1}
	rig := render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}}}
	want := render3d.ShadePoint(math3d.Vec3{}, n, v, pbr, rig)
	fixed := render3d.SubsurfaceWrap(pbr.Subsurface.Radius, -1)
	if fixed < 0 {
		return want
	}
	ss := newSurface(&Material{BaseColor: pbr.BaseColor, Metallic: pbr.Metallic, Transmission: pbr.Transmission, Subsurface: pbr.Subsurface}, pbr.BaseColor, n.Dot(v)).ss
	ndotl := n.Dot(toLight.Norm())
	return want.Add(ss.Scale((subsurfaceTerm(ndotl, 0) - subsurfaceTerm(ndotl, fixed)) * intensity * invPi))
}

// bentQuad is cameraQuad(h) with its normals tilted by tilt radians toward -X along its left edge and +X along its right one, the normals of a surface curved about the Y axis.
func bentQuad(h, tilt float32) render3d.Mesh {
	q := cameraQuad(h)
	s, c := float32(math.Sin(float64(tilt))), float32(math.Cos(float64(tilt)))
	l, r := math3d.Vec3{X: -s, Z: c}, math3d.Vec3{X: s, Z: c}
	q.Normals = []math3d.Vec3{l, r, r, l}
	return q
}

// TestTriangleCurvature checks that a triangle's curvature is about 1/R where its vertex normals sample a sphere of radius R, and 0 for a flat-shaded one.
func TestTriangleCurvature(t *testing.T) {
	const radius = 2
	p := [3]math3d.Vec3{math3d.Vec3{X: 0.1, Y: 0, Z: 1}.Norm(), math3d.Vec3{X: -0.05, Y: 0.08, Z: 1}.Norm(), math3d.Vec3{X: -0.05, Y: -0.08, Z: 1}.Norm()}
	tri := bvhTriangle{v0: p[0].Scale(radius), e1: p[1].Sub(p[0]).Scale(radius), e2: p[2].Sub(p[0]).Scale(radius), n0: p[0], n1: p[1], n2: p[2]}
	if got := tri.curvature(); math.Abs(float64(got)-1.0/radius) > 1e-3 {
		t.Errorf("sphere curvature = %v, want %v", got, 1.0/radius)
	}
	tri.n0, tri.n1, tri.n2 = p[0], p[0], p[0]
	if got := tri.curvature(); got != 0 {
		t.Errorf("flat-shaded curvature = %v, want 0", got)
	}
	// A cylinder of radius R gives 1/(R*sqrt(2)) for both triangles of a quad, whatever its height segments, as the rasterizer's estimate does when the cylinder faces the camera.
	const sides = 32
	want := 1 / (radius * math.Sqrt2)
	for _, heightSegments := range []int{1, 8} {
		h := float32(2) / float32(heightSegments)
		at := func(side int, y float32) (math3d.Vec3, math3d.Vec3) {
			a := 2 * math.Pi * float64(side) / sides
			n := math3d.Vec3{X: float32(math.Cos(a)), Z: float32(math.Sin(a))}
			return n.Scale(radius).Add(math3d.Vec3{Y: y}), n
		}
		p00, n0 := at(0, 0)
		p10, n1 := at(1, 0)
		p01, _ := at(0, h)
		p11, _ := at(1, h)
		for i, q := range [2][3]math3d.Vec3{{p00, p10, p11}, {p00, p11, p01}} {
			nq := [2][3]math3d.Vec3{{n0, n1, n1}, {n0, n1, n0}}[i]
			tri := bvhTriangle{v0: q[0], e1: q[1].Sub(q[0]), e2: q[2].Sub(q[0]), n0: nq[0], n1: nq[1], n2: nq[2]}
			if got := tri.curvature(); math.Abs(float64(got)-want) > 1e-3 {
				t.Errorf("cylinder with %d height segments, triangle %d: curvature = %v, want %v", heightSegments, i, got, want)
			}
		}
	}
}

// TestRenderCameraSolidSubsurfaceWrapsByCurvature checks that a solid subsurface wraps light past the terminator by its radius times the curvature of the surface: a surface curved about Y, lit from just behind its middle, stays dark there with a small radius and lights up with a large one, matching render3d.ShadePoint with the wrap render3d.SubsurfaceWrap gives, while a flat one stays dark at any radius.
func TestRenderCameraSolidSubsurfaceWrapsByCurvature(t *testing.T) {
	const intensity, tilt = 3, 0.8
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 0.02, 1, 0.1, 100)
	toLight := math3d.Vec3{X: -0.95, Z: -0.3}.Norm()
	bent := bentQuad(4, tilt)
	var tri bvhTriangle
	tri.e1, tri.e2 = bent.Positions[1].Sub(bent.Positions[0]), bent.Positions[2].Sub(bent.Positions[0])
	tri.n0, tri.n1, tri.n2 = bent.Normals[0], bent.Normals[1], bent.Normals[2]
	k := tri.curvature()
	for _, tc := range []struct {
		name   string
		mesh   render3d.Mesh
		radius float32
		lit    bool
	}{
		{"flat", cameraQuad(4), 50, false},
		{"curved small radius", bent, 0.5, false},
		{"curved large radius", bent, 5, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mat := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.7, Subsurface: render3d.SubsurfaceFeature{Amount: 0.8, Color: [3]float32{1, 0.5, 0.3}, Radius: tc.radius}}
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "surface", Mesh: tc.mesh, World: math3d.Mat4Identity(), Material: mat}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 2, Height: 2, Samples: 4, DirectOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			c := img.Pix[0]
			if !tc.lit {
				if c.Len() > 1e-6 {
					t.Fatalf("pixel = %v, want dark", c)
				}
				return
			}
			wrap := render3d.SubsurfaceWrap(tc.radius, k)
			if wrap <= 0.3 {
				t.Fatalf("curvature %v gives radius %v a wrap of only %v", k, tc.radius, wrap)
			}
			// The pixels lie within 0.01 of the middle, where the normal is +Z: ShadePoint's fixed wrap there differs from SubsurfaceWrap's, so correct it as flatShadePoint corrects the plane's.
			v := math3d.Vec3{Z: 1}
			pbr := render3d.PBRMaterial{BaseColor: mat.BaseColor, Roughness: mat.Roughness, Subsurface: mat.Subsurface}
			ss := newSurface(&mat, mat.BaseColor, 1).ss
			ndotl := toLight.Z
			want := flatShadePoint(v, pbr, toLight, intensity).Add(ss.Scale(subsurfaceTerm(ndotl, wrap) * intensity * invPi))
			if !(want.X > 1e-3) || relErr(c.X, want.X) > 0.02 || relErr(c.Y, want.Y) > 0.02 || relErr(c.Z, want.Z) > 0.02 {
				t.Fatalf("pixel = %v, want %v (wrap %v)", c, want, wrap)
			}
		})
	}
}
