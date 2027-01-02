package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// facetedMesh returns mesh with a normal of its own for every triangle.
func facetedMesh(mesh render3d.Mesh) render3d.Mesh {
	var out render3d.Mesh
	for i := 0; i < len(mesh.Indices); i += 3 {
		a, b, c := mesh.Positions[mesh.Indices[i]], mesh.Positions[mesh.Indices[i+1]], mesh.Positions[mesh.Indices[i+2]]
		n := b.Sub(a).Cross(c.Sub(a)).Norm()
		at := uint32(len(out.Positions))
		out.Positions = append(out.Positions, a, b, c)
		out.Normals = append(out.Normals, n, n, n)
		out.Indices = append(out.Indices, at, at+1, at+2)
	}
	return out
}

// roundedBox is a closed box whose corners share the averaged normals of a smooth-shaded cube, the farthest vertex normals stray from their faces on a common model. inward turns it inside out.
func roundedBox(half float32, inward bool) render3d.Mesh {
	mesh := closedBoxMesh(half, half, half)
	for i, p := range mesh.Positions {
		mesh.Normals[i] = p.Norm()
		if inward {
			mesh.Normals[i] = p.Norm().Scale(-1)
		}
	}
	if inward {
		for i := 0; i < len(mesh.Indices); i += 3 {
			mesh.Indices[i], mesh.Indices[i+1] = mesh.Indices[i+1], mesh.Indices[i]
		}
	}
	return mesh
}

func terminatorCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(32), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

// sideSun lights the sphere at the origin from the side, so its terminator crosses the picture.
func sideSun() StaticLight {
	return StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{X: -1, Y: -0.5, Z: -0.1}.Norm(), Color: math3d.Vec3One(), Intensity: 3}
}

// TestSmoothTerminatorShowsNoFacets checks that every point of a coarse smooth-shaded sphere is lit as its interpolated normal says, however its triangle faces: nothing a convex sphere stands for shades itself.
func TestSmoothTerminatorShowsNoFacets(t *testing.T) {
	mat := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.6}
	rt := probeTracer(t, StaticMesh{Object: "ball", Mesh: smoothUVSphere(1, 16, 8), World: math3d.Mat4Identity(), Material: mat})
	for name, light := range map[string]StaticLight{
		"sun":   sideSun(),
		"point": {Kind: LightPoint, Position: math3d.Vec3{X: 2, Y: 1, Z: 0.3}, Color: math3d.Vec3One(), Intensity: 8},
		"area":  {Kind: LightArea, Position: math3d.Vec3{X: 2, Y: 1, Z: 0.3}, Direction: math3d.Vec3{X: -2, Y: -1, Z: -0.3}, Right: math3d.Vec3{Z: 1}, Width: 0.01, Height: 0.01, Color: math3d.Vec3One(), Intensity: 8},
	} {
		t.Run(name, func(t *testing.T) {
			rt.lights = []StaticLight{light}
			rng := newTexelRNG(1, 2, 3, 4)
			below, wrong := 0, 0
			for i := range 200 * 200 {
				r := Ray{Origin: math3d.Vec3{X: (float32(i%200)+0.5)/100 - 1, Y: (float32(i/200)+0.5)/100 - 1, Z: 4}, Dir: math3d.Vec3{Z: -1}}
				hit, ok := rt.bvh.Intersect(r, 0, 10)
				v := r.Dir.Scale(-1)
				if !ok || hit.Normal.Dot(v) <= 0.02 {
					continue
				}
				s := newSurface(&mat, mat.BaseColor, hit.Normal.Dot(v))
				s.bias, s.edge = hit.bias, rt.terminatorAt(&hit, rt.triangle(hit.TriIdx), hit.Normal)
				l := light.Direction.Scale(-1)
				irradiance := light.Intensity
				if light.Kind != LightDirectional {
					d := light.Position.Sub(hit.Pos)
					l = d.Norm()
					irradiance /= d.LenSq()
				}
				if light.Kind == LightArea {
					irradiance *= -light.Direction.Norm().Dot(l)
				}
				// The hundredth of a radian around the exact terminator is dark to the eye, and an area light spreads over it, so near it a share of the light's own strength may be missing.
				if c := hit.Normal.Dot(l); c > 0.01 {
					want := s.evalReflect(hit.Normal, v, l).Scale(c * irradiance)
					got := rt.directLight(hit.Pos, hit.Normal, hit.FaceNormal, v, &s, nil, false, false, &rng, nil)
					if hit.FaceNormal.Dot(l) <= 0 {
						below++
					}
					if !(got.Sub(want).Len() <= 0.02*want.Len()+0.002*irradiance) {
						wrong++
						if wrong <= 3 {
							t.Errorf("at %v with n.l %.3f and face.l %.3f: %v, want %v", hit.Pos, c, hit.FaceNormal.Dot(l), got, want)
						}
					}
				}
			}
			if below < 100 || wrong > 0 {
				t.Errorf("%d points lit from below their face, want at least 100; %d wrong", below, wrong)
			}
		})
	}
}

// TestSmoothTerminatorMatchesFineSphere checks that a coarse smooth-shaded sphere is as bright as a fine one, under one sun and under an even sky: the mean over the pixels it covers, which are fewer as its outline is a polygon.
func TestSmoothTerminatorMatchesFineSphere(t *testing.T) {
	brightness := func(mesh render3d.Mesh, sky float32, unlit bool) float64 {
		t.Helper()
		scene := &Scene{Meshes: []StaticMesh{{Object: "ball", Mesh: mesh, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One().Scale(0.8), Roughness: 0.8, Unlit: unlit}}}, Lights: []StaticLight{sideSun()}}
		if sky > 0 {
			scene.Lights = nil
			scene.Sky = Sky{Ambient: math3d.Vec3One().Scale(sky)}
		}
		img, err := renderSceneCamera(scene, terminatorCamera(), CameraRenderOptions{Width: 64, Height: 64, Samples: 36, Bounces: 2, Seed: 5})
		if err != nil {
			t.Fatal(err)
		}
		var sum float64
		for _, p := range img.Pix {
			sum += float64(p.Y)
		}
		return sum
	}
	coarse, fine := smoothUVSphere(1, 16, 8), smoothUVSphere(1, 256, 128)
	coarseArea, fineArea := brightness(coarse, 0, true), brightness(fine, 0, true)
	for name, sky := range map[string]float32{"sun": 0, "sky": 1} {
		a, b := brightness(coarse, sky, false)/coarseArea, brightness(fine, sky, false)/fineArea
		t.Logf("%s: coarse %.4f, fine %.4f, ratio %.4f", name, a, b, a/b)
		if !(math.Abs(a/b-1) <= 0.02) {
			t.Errorf("%s: a sphere of 16 by 8 is %.4f times as bright as one of 256 by 128, want within 2%%", name, a/b)
		}
	}
}

// TestTerminatorSamplingMatchesEvalCos checks that at a point whose face leans away from its interpolated normal the sampled directions, weighted as they are, bring the light evalCos integrates to over the sphere, for every way a path leaves: light sampling and BSDF sampling cover the same directions.
func TestTerminatorSamplingMatchesEvalCos(t *testing.T) {
	n, fn := math3d.Vec3{Z: 1}, math3d.Vec3{X: 0.5, Z: 0.866}.Norm()
	v := math3d.Vec3{X: 0.5, Y: 0.3, Z: 0.8}.Norm()
	white := math3d.Vec3{X: 0.9, Y: 0.7, Z: 0.5}
	for name, m := range map[string]Material{
		"diffuse and glossy": {BaseColor: white, Roughness: 0.5, Clearcoat: 0.5, ClearcoatRoughness: 0.6},
		"thin subsurface":    {BaseColor: white, Roughness: 0.6, Subsurface: render3d.SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 0.5, 0.3}}},
		"solid subsurface":   {BaseColor: white, Roughness: 0.6, Subsurface: render3d.SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 0.5, 0.3}, Radius: 0.1}},
		"normal-mapped":      {BaseColor: white, Roughness: 0.6},
	} {
		t.Run(name, func(t *testing.T) {
			edge := terminator{ng: n, curved: true}
			s := newSurface(&m, m.BaseColor, n.Dot(v))
			s.edge = edge
			var ms *microsurface
			if name == "normal-mapped" {
				made, ok := newMicrosurface(&m, m.BaseColor, n, fn, math3d.Vec3{X: -0.3, Y: 0.2, Z: 0.9}.Norm(), v)
				if !ok {
					t.Fatal("no microsurface")
				}
				ms = &made
				ms.edge = edge
			}
			rt := &rayTracer{materials: []Material{m}}
			const samples = 400000
			rng := newTexelRNG(1, 2, 3, 4)
			var sampled, uniform math3d.Vec3
			below := 0
			for range samples {
				if next, w, pdf, _, ok := rt.scatter(&s, ms, &Hit{}, &m, n, fn, v, 1, &rng); ok && pdf > 0 {
					sampled = sampled.Add(w)
					if next.Dir.Dot(fn) < 0 && next.Dir.Dot(n) > 0 {
						below++
					}
				}
				z := 1 - 2*rng.float32()
				r := float32(math.Sqrt(float64(max(1-z*z, 0))))
				phi := 2 * math.Pi * float64(rng.float32())
				l := math3d.Vec3{X: r * float32(math.Cos(phi)), Y: r * float32(math.Sin(phi)), Z: z}
				f := s.evalCos(n, fn, v, l)
				if ms != nil {
					f = ms.evalCos(l)
				}
				uniform = uniform.Add(f.Scale(4 * math.Pi))
			}
			sampled, uniform = sampled.Scale(1.0/samples), uniform.Scale(1.0/samples)
			if below < samples/100 {
				t.Errorf("%d directions between the face and the normal, want some", below)
			}
			if !(relErr(sampled.X, uniform.X) <= 0.02) || !(relErr(sampled.Y, uniform.Y) <= 0.02) || !(relErr(sampled.Z, uniform.Z) <= 0.02) {
				t.Errorf("sampled albedo %v, integral of evalCos %v, want within 2%%", sampled, uniform)
			}
		})
	}
}

// TestTerminatorLeaksNoLight looks for light where none may come: inside a closed box that is smooth-shaded as a ball, with light and sky outside, from either kind of wall, and on the front of a thin sheet lit from behind.
func TestTerminatorLeaksNoLight(t *testing.T) {
	inside := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.1, Y: -0.2, Z: 0.9}, math3d.DegToRad(90), 1, 0.01, 50)
	inside.LookAt(math3d.Vec3{X: -0.3, Z: -0.4}, math3d.Vec3Up())
	outside := []StaticLight{
		sideSun(),
		{Kind: LightDirectional, Direction: math3d.Vec3{X: 0.2, Y: -0.05, Z: 1}.Norm(), Color: math3d.Vec3One(), Intensity: 100},
		{Kind: LightPoint, Position: math3d.Vec3{X: 1.02, Y: 0.9, Z: 0.9}, Color: math3d.Vec3One(), Intensity: 100},
		{Kind: LightArea, Position: math3d.Vec3{Y: 1.1}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 3, Height: 3, Color: math3d.Vec3One(), Intensity: 100},
	}
	white := Material{BaseColor: math3d.Vec3One(), Roughness: 0.5}
	both := white
	both.DoubleSided = true
	bent := bentQuad(1, 0.8)
	for name, c := range map[string]struct {
		mesh   StaticMesh
		cam    *scene3d.Camera
		lights []StaticLight
		sky    float32
	}{
		"double-sided box": {StaticMesh{Object: "box", Mesh: roundedBox(1, false), Material: both}, inside, outside, 10},
		"inward box":       {StaticMesh{Object: "box", Mesh: roundedBox(1, true), Material: both}, inside, outside, 10},
		// The light comes from behind at every angle the splayed normals of the sheet can see; the camera sees its middle.
		"sheet": {StaticMesh{Object: "sheet", Mesh: bent, Material: both}, scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 0.8, 1, 0.1, 100), []StaticLight{
			{Kind: LightDirectional, Direction: math3d.Vec3{X: -1, Z: 0.5}.Norm(), Color: math3d.Vec3One(), Intensity: 100},
			{Kind: LightDirectional, Direction: math3d.Vec3{X: 1, Z: 0.9}.Norm(), Color: math3d.Vec3One(), Intensity: 100},
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			c.mesh.World = math3d.Mat4Identity()
			scene := &Scene{Meshes: []StaticMesh{c.mesh}, Lights: c.lights, Sky: Sky{Ambient: math3d.Vec3One().Scale(c.sky)}}
			for _, bounces := range []int{0, 3} {
				img, err := renderSceneCamera(scene, c.cam, CameraRenderOptions{Width: 32, Height: 32, Samples: 16, Bounces: bounces, Seed: 5})
				if err != nil {
					t.Fatal(err)
				}
				lit := 0
				for _, p := range img.Pix {
					if p != (math3d.Vec3{}) {
						lit++
					}
				}
				if lit > 0 {
					t.Errorf("%d bounces: %d of %d pixels are lit, want none", bounces, lit, len(img.Pix))
				}
			}
		})
	}
}

// TestTerminatorStaysBehindAWall puts a coarse smooth ball in a closed shell so close around it that the rounded surface the ball stands for reaches through it. No light from outside may reach the ball, in a picture or a bake.
func TestTerminatorStaysBehindAWall(t *testing.T) {
	mat := Material{BaseColor: math3d.Vec3One(), Roughness: 0.6}
	wall := mat
	wall.DoubleSided = true
	ball := smoothUVSphere(1, 8, 4)
	rt := probeTracer(t,
		StaticMesh{Object: "ball", Mesh: ball, World: math3d.Mat4Identity(), Material: mat},
		StaticMesh{Object: "shell", Mesh: ball, World: math3d.Scale(math3d.Vec3One().Scale(1.01)), Material: wall},
	)
	sun := sideSun()
	l := sun.Direction.Scale(-1)
	rt.lights = []StaticLight{sun}
	rng := newTexelRNG(1, 2, 3, 4)
	through := 0
	for i := range 100 * 100 {
		r := Ray{Origin: math3d.Vec3{X: (float32(i%100)+0.5)/50 - 1, Y: (float32(i/100)+0.5)/50 - 1, Z: 4}, Dir: math3d.Vec3{Z: -1}}
		shell, ok := rt.bvh.Intersect(r, 0, 10)
		if !ok {
			continue
		}
		hit, ok := rt.bvh.Intersect(r, shell.T+0.001, 10)
		v := r.Dir.Scale(-1)
		if !ok || rt.materials[hit.MatIdx].DoubleSided || hit.Normal.Dot(v) <= 0.02 {
			continue
		}
		edge := rt.terminatorAt(&hit, rt.triangle(hit.TriIdx), hit.Normal)
		if edge.lift.Len() > 0.03 && hit.Normal.Dot(l) > 0 && hit.FaceNormal.Dot(l) < 0.05 {
			through++
		}
		s := newSurface(&mat, mat.BaseColor, hit.Normal.Dot(v))
		s.bias, s.edge = hit.bias, edge
		if got := rt.directLight(hit.Pos, hit.Normal, hit.FaceNormal, v, &s, nil, false, false, &rng, nil); got != (math3d.Vec3{}) {
			t.Fatalf("camera: %v at %v, want no light", got, hit.Pos)
		}
		if got, _, _ := rt.evalDirectLights(hit.Pos, hit.Normal, hit.FaceNormal, hit.bias, &edge); got != (math3d.Vec3{}) {
			t.Fatalf("bake: %v at %v, want no light", got, hit.Pos)
		}
	}
	if through < 20 {
		t.Errorf("%d points whose rounded surface lies past the shell and faces the sun, want at least 20", through)
	}
}

// TestFlatShadedMeshHasNoTerminator checks that a triangle whose vertex normals are its face normal, or a quantized copy of it, keeps every ray where it always started.
func TestFlatShadedMeshHasNoTerminator(t *testing.T) {
	mesh := facetedMesh(smoothUVSphere(1, 16, 8))
	for i, n := range mesh.Normals {
		q := func(v float32) float32 { return float32(math.Round(float64(v)*127)) / 127 }
		if i%2 == 0 {
			mesh.Normals[i] = math3d.Vec3{X: q(n.X), Y: q(n.Y), Z: q(n.Z)}
		}
	}
	rt := probeTracer(t, StaticMesh{Object: "ball", Mesh: mesh, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One()}})
	for i := range 1000 {
		r := Ray{Origin: math3d.Vec3{X: float32(i%40)/20 - 1, Y: float32(i/40)/12.5 - 1, Z: 4}, Dir: math3d.Vec3{Z: -1}}
		if hit, ok := rt.bvh.Intersect(r, 0, 10); ok {
			if e := rt.terminatorAt(&hit, rt.triangle(hit.TriIdx), hit.Normal); e.curved || e.lift != (math3d.Vec3{}) {
				t.Fatalf("at %v: %+v, want a flat triangle", hit.Pos, e)
			}
		}
	}
}

// TestSmoothTerminatorOnGPU holds the picture of a coarse sphere, plain and with every lobe that changes its light's side, to the CPU's on the ray-query shader and the wavefront tracer.
func TestSmoothTerminatorOnGPU(t *testing.T) {
	scene := func(m Material) *Scene {
		return &Scene{Meshes: []StaticMesh{{Object: "ball", Mesh: tangentSphere(1, 12, 6), World: math3d.Mat4Identity(), Material: m}}, Lights: []StaticLight{
			sideSun(),
			{Kind: LightPoint, Position: math3d.Vec3{X: -2, Y: -1, Z: 0.3}, Color: math3d.Vec3{X: 0.2, Y: 0.4, Z: 1}, Intensity: 8},
			{Kind: LightArea, Position: math3d.Vec3{Y: 2.5}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 4},
		}, Sky: Sky{Ambient: math3d.Vec3One().Scale(0.2)}}
	}
	skin := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.6}
	wax := skin
	wax.Subsurface = render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.5, 0.4}, Radius: 0.05}
	mapped := skin
	mapped.NormalTexture, mapped.NormalScale = uvTestMap(), 0.6
	hw, hwErr := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if hwErr == nil {
		defer hw.Close()
		if d := hw.Device(); !d.Features().StorageBuffers || !d.SupportsFormat(gpu.FormatRGBA16Float) {
			hwErr = gpu.ErrUnsupported
		}
	}
	devices := parityDevices(t)
	for name, m := range map[string]Material{"skin": skin, "wax": wax, "mapped": mapped} {
		t.Run(name, func(t *testing.T) {
			opts := CameraRenderOptions{Width: 24, Height: 24, Samples: 32, Bounces: 2, Seed: 11}
			render := func(o CameraRenderOptions) *CameraImage {
				t.Helper()
				img, err := renderSceneCamera(scene(m), terminatorCamera(), o)
				if err != nil {
					t.Fatal(err)
				}
				return img
			}
			cpu := render(opts)
			other := opts
			other.Seed = 911
			second := render(other)
			for device, use := range devices {
				o := opts
				o.Seed = 77
				use(&o)
				img := render(o)
				if img.FallbackReason != "" {
					t.Fatalf("%s: falls back: %s", device, img.FallbackReason)
				}
				var s softLightNoise
				for i, c := range cpu.Pix {
					s.add(float64(c.Y), float64(second.Pix[i].Y), float64(img.Pix[i].Y))
				}
				s.check(t, device)
			}
			if hwErr != nil {
				return
			}
			for _, shading := range []bool{false, true} {
				o := opts
				o.Hardware, o.HardwareShadows, o.HardwareShading = hw, true, shading
				img := render(o)
				for i, c := range cpu.Pix {
					if d := c.Sub(img.Pix[i]).Len(); !(d <= 0.005*c.Len()+0.001) {
						t.Fatalf("wavefront, shading %t, pixel %d: %v, want the CPU's %v", shading, i, img.Pix[i], c)
					}
				}
			}
		})
	}
}

// TestSmoothTerminatorInLightmaps checks that a baked point of a coarse smooth sphere takes a sun's light as its normal says, in the irradiance and in the shadow mask, and that the ray-query bake agrees.
func TestSmoothTerminatorInLightmaps(t *testing.T) {
	sun := sideSun()
	toLight := sun.Direction.Scale(-1)
	scene := &Scene{Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(1, 12, 6), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One().Scale(0.8)}}}, Lights: []StaticLight{sun}}
	opts := Options{Resolution: 128, TexelsPerUnit: 6, Padding: 1, Samples: 4, Bounces: 1, Denoise: DenoiseNone, Seed: 42}
	cpu, err := Bake(scene, opts)
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	opts.GPUDevice, opts.GPUWaiter = sr.Device(), sr
	device, err := Bake(scene, opts)
	if err != nil {
		t.Fatal(err)
	}
	if device.Stats.FallbackReason != "" {
		t.Fatalf("falls back: %s", device.Stats.FallbackReason)
	}
	for i, c := range cpu.Atlases[0].Irradiance {
		if d := device.Atlases[0].Irradiance[i]; !(c.Sub(d).Len() <= 0.01) {
			t.Fatalf("texel %d: %v on the device, want the CPU's %v", i, d, c)
		}
	}
	rt := probeTracer(t, scene.Meshes[0])
	rt.lights = scene.Lights
	below := 0
	for i := range rt.tris {
		tri := &rt.tris[i]
		for _, b := range [][2]float32{{0.33, 0.33}, {0.5, 0.45}, {0.1, 0.1}, {0.05, 0.6}} {
			u, v := b[0], b[1]
			n := tri.n0.Scale(1 - u - v).Add(tri.n1.Scale(u)).Add(tri.n2.Scale(v)).Norm()
			p := tri.v0.Add(tri.e1.Scale(u)).Add(tri.e2.Scale(v))
			edge := tri.newTerminator(p, n, tri.faceNormal, u, v)
			ts := texelSample{worldPos: p, normal: n, faceNormal: tri.faceNormal, bias: tri.rayBias(0), lift: edge.lift, curved: edge.curved}
			c := n.Dot(toLight)
			if c <= 0.01 {
				continue
			}
			if tri.faceNormal.Dot(toLight) <= 0 {
				below++
			}
			got, _, _ := rt.evalDirectLights(p, n, tri.faceNormal, ts.bias, &edge)
			if want := sun.Intensity * c * invPi; !(relErr(got.Y, want) <= 1e-3) {
				t.Errorf("irradiance %v at %v, want %v", got.Y, p, want)
			}
			rng := newTexelRNG(1, 2, 3, 4)
			if vis := traceMixedLightVisibility(rt.bvh, &ts, &sun, 1, &rng); vis != 1 {
				t.Errorf("shadow mask %v at %v, want 1", vis, p)
			}
		}
	}
	if below == 0 {
		t.Error("no point lit from below its face")
	}
}
