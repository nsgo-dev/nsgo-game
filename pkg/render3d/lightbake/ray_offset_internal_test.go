package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// contactScene is a slab with a lid 1% of its size above it and a ball on top, lit by one soft point light and a dim sky, with a camera looking at them. Everything in it, light included, scales with size.
func contactScene(t *testing.T, size float32) (*Scene, *scene3d.Camera) {
	t.Helper()
	ball, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	place := func(x, y, z float32) math3d.Mat4 {
		return math3d.Scale(math3d.Vec3{X: size, Y: size, Z: size}).Mul(math3d.Translate(math3d.Vec3{X: x, Y: y, Z: z}))
	}
	at := func(x, y, z float32) math3d.Vec3 { return math3d.Vec3{X: x, Y: y, Z: z}.Scale(size) }
	white := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 0.6}
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: makeQuadMesh(4, 4), World: place(0, 0, 0), Material: white},
			{Object: "slab", Mesh: makeBoxMesh(0.5, 0.1, 0.35), World: place(0, 0.12, 0), Material: white},
			{Object: "lid", Mesh: makeBoxMesh(0.5, 0.04, 0.35), World: place(0, 0.27, 0), Material: white},
			{Object: "ball", Mesh: ball, World: place(0, 0.46, 0).Mul(math3d.Scale(math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3})), Material: white},
		},
		Lights: []StaticLight{{Kind: LightPoint, Position: at(1.5, 1.8, 1.4), Radius: 0.05 * size, Color: math3d.Vec3One(), Intensity: 12 * size * size}},
		Sky:    Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3{X: 0.1, Y: 0.15, Z: 0.25}, Horizon: math3d.Vec3{X: 0.2, Y: 0.25, Z: 0.3}, Ground: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}},
	}
	cam := scene3d.NewPerspectiveCamera(at(0, 0.8, 2.6), math3d.DegToRad(30), 1.5, 0.1*size, 50*size)
	cam.LookAt(at(0, 0.25, 0), math3d.Vec3Up())
	return scene, cam
}

// offsetDevices returns the CPU and the ray-query device to test, the software one only where there is no other.
func offsetDevices(t *testing.T) map[string]func(*CameraRenderOptions) {
	t.Helper()
	devices := parityDevices(t)
	if devices["hardware"] != nil {
		delete(devices, "software")
	}
	devices["cpu"] = func(*CameraRenderOptions) {}
	return devices
}

// smallSizes are the sizes in metres that have to give what 1 m gives: a hand, a ring and a watch part.
var smallSizes = []float32{0.1, 0.02, 0.005}

func formatSize(size float32) string {
	return map[float32]string{0.005: "5 mm", 0.02: "2 cm", 0.1: "10 cm", 1: "1 m", 100: "100 m"}[size]
}

// checkSameLight fails unless got, the light of a scene scaled down, is that of the scene at 1 m, want. Both draw the same random numbers, so only the samples that rounding sends to the other side of an edge may differ.
func checkSameLight(t *testing.T, name string, got, want []math3d.Vec3) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d values, want %d", name, len(got), len(want))
		return
	}
	var sum, diff float64
	off := 0
	for i := range want {
		w, d := want[i].Len(), got[i].Sub(want[i]).Len()
		if !(d <= 0.05*w+0.005) {
			off++
		}
		sum += float64(w)
		diff += float64(d)
	}
	t.Logf("%s: mean difference %.3f%%, %d of %d values off", name, 100*diff/sum, off, len(want))
	if !(diff <= 0.005*sum) || off > len(want)/100 {
		t.Errorf("%s: mean difference %.3f%% of the light at 1 m, %d of %d values off", name, 100*diff/sum, off, len(want))
	}
}

// TestSmallSceneRendersLikeLargeOne renders contactScene at every size on the CPU and on ray-query devices: a ray that leaves its surface by a distance of its own opens the seam under the lid, rings the ball with light and frays its rim.
func TestSmallSceneRendersLikeLargeOne(t *testing.T) {
	devices := offsetDevices(t)
	for name, use := range devices {
		render := func(size float32) []math3d.Vec3 {
			opts := CameraRenderOptions{Width: 48, Height: 32, Samples: 4, Bounces: 2, Seed: 5}
			use(&opts)
			scene, cam := contactScene(t, size)
			img, err := renderSceneCamera(scene, cam, opts)
			if err != nil {
				t.Fatal(err)
			}
			if name != "cpu" && img.FallbackReason != "" {
				t.Fatalf("%s: falls back: %s", name, img.FallbackReason)
			}
			return img.Pix
		}
		want := render(1)
		for _, size := range smallSizes {
			checkSameLight(t, name+" "+formatSize(size), render(size), want)
		}
	}
}

// TestSmallSceneBakesLikeLargeOne is TestSmallSceneRendersLikeLargeOne for lightmaps and light probes.
func TestSmallSceneBakesLikeLargeOne(t *testing.T) {
	devices := offsetDevices(t)
	for name, use := range devices {
		var dev CameraRenderOptions
		use(&dev)
		bake := func(size float32) (texels, probes []math3d.Vec3) {
			scene, _ := contactScene(t, size)
			// Probes hold a point light closer than half a metre at that distance, so a sun lights the scene.
			scene.Lights = []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.6, Y: -0.7, Z: -0.5}.Norm(), Color: math3d.Vec3One(), Intensity: 2}}
			scene.Meshes[0].Mesh = makeQuadMesh(1, 1)
			opts := Options{Resolution: 64, TexelsPerUnit: 14 / size, Padding: 1, Samples: 8, Bounces: 2, Denoise: DenoiseNone, Seed: 3, ProbeSamples: 64, GPUDevice: dev.GPUDevice, GPUWaiter: dev.GPUWaiter, Hardware: dev.Hardware}
			res, err := Bake(scene, opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range res.Atlases {
				for i, ok := range a.Valid {
					if ok {
						texels = append(texels, a.Irradiance[i])
					}
				}
			}
			bvh, _, err := buildSceneBVH(scene)
			if err != nil {
				t.Fatal(err)
			}
			// The lowest probes lie in the seam under the lid.
			box := math3d.AABB{Min: math3d.Vec3{X: -0.45, Y: 0.225, Z: -0.3}.Scale(size), Max: math3d.Vec3{X: 0.45, Y: 0.8, Z: 0.3}.Scale(size)}
			grid, err := BakeLightProbeGrid(bvh, scene, box, [3]int{3, 2, 3}, opts)
			if err != nil {
				t.Fatal(err)
			}
			for i := range grid.Probes {
				for _, d := range []math3d.Vec3{{X: 1}, {Y: 1}, {Y: -1}, {Z: -1}} {
					e := grid.Probes[i].Evaluate(d)
					probes = append(probes, math3d.Vec3{X: e[0], Y: e[1], Z: e[2]})
				}
			}
			return texels, probes
		}
		texels, probes := bake(1)
		for _, size := range smallSizes {
			gotTexels, gotProbes := bake(size)
			checkSameLight(t, name+" lightmap "+formatSize(size), gotTexels, texels)
			checkSameLight(t, name+" probes "+formatSize(size), gotProbes, probes)
		}
	}
}

// flatNormals gives every triangle of m corners of its own and no normals, so that light sampled over the hemisphere above its face never points into m.
func flatNormals(m render3d.Mesh) render3d.Mesh {
	var out render3d.Mesh
	for _, i := range m.Indices {
		out.Positions = append(out.Positions, m.Positions[i])
	}
	return out
}

// TestNoSelfShadow looks at a convex body under an even sky. Nothing hides the sky from any point of it, so it looks as it does when it casts no shadow, which draws the same random numbers, and a ray that meets the surface it leaves darkens its pixel.
func TestNoSelfShadow(t *testing.T) {
	ball, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	ball = flatNormals(ball)
	plane := makeQuadMesh(1, 1)
	tilt := math3d.RotateZ(0.4).Mul(math3d.RotateX(0.3))
	devices := offsetDevices(t)
	for _, c := range []struct {
		name string
		mesh render3d.Mesh
		from math3d.Vec3 // the camera, in sizes
	}{
		{"flat", plane, math3d.Vec3{X: 0.3, Y: 2, Z: 1}},
		{"grazing", plane, tilt.TransformPoint(math3d.Vec3{X: 0.3, Y: 0.04, Z: 2})},
		{"curved", ball, math3d.Vec3{X: 0.3, Y: 0.8, Z: 1.4}},
		{"curved from afar", ball, math3d.Vec3{X: 3, Y: 8, Z: 14}},
	} {
		for _, p := range []struct {
			size float32
			at   math3d.Vec3
		}{
			{0.005, math3d.Vec3{}},
			{1, math3d.Vec3{}},
			{100, math3d.Vec3{}},
			{1, math3d.Vec3{X: 70, Y: 30, Z: -65}},
			{0.005, math3d.Vec3{X: 0.7, Y: 0.3, Z: -0.65}},
		} {
			mat := grey
			mat.DoubleSided = true
			world := math3d.Translate(p.at).Mul(math3d.Scale(math3d.Vec3{X: p.size, Y: p.size, Z: p.size})).Mul(tilt)
			open := mat
			open.shadow = render3d.ShadowOff
			sceneOf := func(mat Material) *Scene {
				return &Scene{
					Meshes: []StaticMesh{{Object: c.name, Mesh: c.mesh, World: world, Material: mat}},
					Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
				}
			}
			eye := c.from.Scale(p.size)
			dist := eye.Len()
			fov := 2 * float32(math.Atan(float64(0.6*p.size/dist)))
			cam := scene3d.NewPerspectiveCamera(p.at.Add(eye), fov, 1.5, 0.01*dist, 10*dist)
			cam.LookAt(p.at, math3d.Vec3Up())
			for name, use := range devices {
				opts := CameraRenderOptions{Width: 24, Height: 16, Samples: 8, DirectOnly: true, Seed: 9}
				use(&opts)
				img, err := renderSceneCamera(sceneOf(mat), cam, opts)
				if err != nil {
					t.Fatal(err)
				}
				lit, err := renderSceneCamera(sceneOf(open), cam, opts)
				if err != nil {
					t.Fatal(err)
				}
				seen, dark := 0, 0
				for i, px := range img.Pix {
					if lit.Pix[i].Y < 0.999 {
						seen++
					}
					if px.Y < lit.Pix[i].Y-0.5*grey.BaseColor.Y/float32(opts.Samples) { // half of what one sample adds
						dark++
					}
				}
				// One in some ten thousand camera rays of the CPU slips between two triangles of the ball and sees its dark inside.
				if dark > 1 || seen < len(img.Pix)/20 {
					t.Errorf("%s, %s at %v on %s: %d of the %d pixels on it shadow themselves", c.name, formatSize(p.size), p.at, name, dark, seen)
				}
			}
		}
	}
}
