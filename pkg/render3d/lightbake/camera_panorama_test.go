package lightbake

import (
	"fmt"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// panoramaCases has one mapping of every kind, none at its defaults.
func panoramaCases() []CameraPanorama {
	return []CameraPanorama{
		{Kind: PanoramaEquirectangular, LongitudeMin: -2, LongitudeMax: 1.5, LatitudeMin: -1, LatitudeMax: 1.2},
		{Kind: PanoramaFisheyeEquidistant, FieldOfView: 4},
		{Kind: PanoramaFisheyeEquisolid, FocalLength: 8, SensorSize: 30, FieldOfView: 3.5},
		{Kind: PanoramaFisheyePolynomial, Polynomial: [5]float64{0, 0.1, 0.001, -2e-5, 1e-6}, SensorSize: 24, FieldOfView: 2.5},
		{Kind: PanoramaMirrorBall},
		{Kind: PanoramaCylindrical, LongitudeMin: -1, LongitudeMax: 2, HeightMin: -0.5, HeightMax: 0.8},
	}
}

func (p CameraPanorama) hasLens() bool { return p.Kind.fisheye() || p.Kind == PanoramaCylindrical }

// eyeCamera is a perspective camera at the origin that looks along forward.
func eyeCamera(forward math3d.Vec3) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, 1, 1, 0.1, 100)
	cam.LookAt(forward, math3d.Vec3Up())
	return cam
}

func renderPanorama(t *testing.T, scene *Scene, cam *scene3d.Camera, o CameraRenderOptions) *CameraImage {
	t.Helper()
	img, err := renderSceneCamera(scene, cam, o)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// cubeFace returns which face of a cube around the eye the direction d meets, and how far from an edge as a fraction of the largest component.
func cubeFace(d math3d.Vec3) (face int, margin float64) {
	v := [3]float64{float64(d.X), float64(d.Y), float64(d.Z)}
	axis := 0
	for i := range v {
		if math.Abs(v[i]) > math.Abs(v[axis]) {
			axis = i
		}
	}
	second := max(math.Abs(v[(axis+1)%3]), math.Abs(v[(axis+2)%3]))
	face = 2 * axis
	if v[axis] < 0 {
		face++
	}
	return face, 1 - second/math.Abs(v[axis])
}

var cubeColors = [6]math3d.Vec3{{X: 1}, {Y: 1}, {Z: 1}, {X: 1, Y: 1}, {X: 1, Z: 1}, {Y: 1, Z: 1}}

// colorCube surrounds the origin with six glowing walls, in the order +X, -X, +Y, -Y, +Z, -Z.
func colorCube() *Scene {
	quad := cameraQuad(1)
	half := float32(math.Pi / 2)
	scene := &Scene{}
	for i, world := range []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: 1}).Mul(math3d.RotateY(half)),
		math3d.Translate(math3d.Vec3{X: -1}).Mul(math3d.RotateY(half)),
		math3d.Translate(math3d.Vec3{Y: 1}).Mul(math3d.RotateX(half)),
		math3d.Translate(math3d.Vec3{Y: -1}).Mul(math3d.RotateX(half)),
		math3d.Translate(math3d.Vec3{Z: 1}),
		math3d.Translate(math3d.Vec3{Z: -1}),
	} {
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: fmt.Sprint("wall ", i), Mesh: quad, World: world, Material: Material{BaseColor: cubeColors[i], Unlit: true, DoubleSided: true}})
	}
	return scene
}

func TestPanoramaEquirectangularCube(t *testing.T) {
	const w, h = 128, 64
	o := CameraRenderOptions{Width: w, Height: h, Samples: 4, DirectOnly: true, Panorama: CameraPanorama{Kind: PanoramaEquirectangular}}
	img := renderPanorama(t, colorCube(), eyeCamera(math3d.Vec3{Z: -1}), o)
	if img.Alpha != nil {
		t.Error("an equirectangular image fills its frame and needs no alpha")
	}
	// The mapping, stated on its own: the middle looks along -Z, longitude grows toward +X and latitude toward +Y.
	predict := func(x, y float64) math3d.Vec3 {
		lon, lat := (x/w-0.5)*2*math.Pi, (0.5-y/h)*math.Pi
		return math3d.Vec3{X: float32(math.Sin(lon) * math.Cos(lat)), Y: float32(math.Sin(lat)), Z: float32(-math.Cos(lon) * math.Cos(lat))}
	}
	checked := 0
	var seen [6]int
	for y := range h {
		for x := range w {
			face, margin := cubeFace(predict(float64(x)+0.5, float64(y)+0.5))
			// Skip the pixels an edge may cross: a pixel spans 0.05 radians.
			if margin < 0.08 {
				continue
			}
			checked++
			seen[face]++
			if got := img.At(x, y); got != cubeColors[face] {
				t.Fatalf("pixel (%d, %d) = %v, want face %d's %v", x, y, got, face, cubeColors[face])
			}
		}
	}
	if checked < w*h*8/10 || slices.Contains(seen[:], 0) {
		t.Errorf("checked %d of %d pixels, by face %v", checked, w*h, seen)
	}
	// The wall behind the camera spans the wrap.
	for y := h/2 - 8; y < h/2+8; y++ {
		if a, b := img.At(0, y), img.At(w-1, y); a != cubeColors[4] || b != a {
			t.Errorf("row %d: the wrap joins %v and %v", y, b, a)
		}
	}

	// Looking along +X, the image is laid out as the engine's own equirectangular loader reads it.
	img = renderPanorama(t, colorCube(), eyeCamera(math3d.Vec3{X: 1}), o)
	hdr := &render3d.HDRImage{Width: w, Height: h}
	for _, c := range img.Pix {
		hdr.RGB = append(hdr.RGB, [3]float32{c.X, c.Y, c.Z})
	}
	cube, err := render3d.CubemapFromHDREquirectangular(hdr, 8)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range cubeColors {
		var d [3]float32
		d[i/2] = float32(1 - 2*(i%2))
		c := sampleHDRCubemapDir(cube, math3d.Vec3{X: d[0], Y: d[1], Z: d[2]})
		if got := (math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}); !(got.Sub(want).Len() <= 1e-3) {
			t.Errorf("the cubemap made from the panorama shows %v along %v, want %v", got, d, want)
		}
	}
}

func TestPanoramaEquirectangularSeam(t *testing.T) {
	const w, h = 64, 32
	// A gradient that varies with longitude all the way around.
	tilt := math3d.RotateX(1.2).Mul(math3d.RotateZ(0.7))
	scene := &Scene{Sky: Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3{X: 1}, Horizon: math3d.Vec3{Y: 1}, Ground: math3d.Vec3{Z: 1}, GradientRotation: &tilt}}
	for _, filter := range []PixelFilter{PixelFilterBox, PixelFilterBlackmanHarris} {
		img := renderPanorama(t, scene, eyeCamera(math3d.Vec3{Z: -1}), CameraRenderOptions{Width: w, Height: h, Samples: 256, Sampler: CameraSamplerSobol, Filter: filter, Panorama: CameraPanorama{Kind: PanoramaEquirectangular}})
		for y := range h {
			var steps [w]float64
			largest := 0.0
			for x := range w {
				steps[x] = float64(img.At((x+1)%w, y).Sub(img.At(x, y)).Len())
				if x < w-1 {
					largest = max(largest, steps[x])
				}
			}
			if wrap := steps[w-1]; !(wrap <= largest*1.05+1e-3) {
				t.Errorf("%v, row %d: the wrap jumps by %v, the largest step within the image is %v", filter, y, wrap, largest)
			}
			if y == h/2 && !(largest >= 0.02) {
				t.Errorf("the sky hardly varies along the horizon: %v", largest)
			}
		}
	}
}

func TestPanoramaFisheyeCircle(t *testing.T) {
	sky := &Scene{Sky: Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.25, Y: 0.5, Z: 1}}}
	const w, h = 64, 48
	for _, c := range []struct {
		p      CameraPanorama
		radius float64
	}{
		{CameraPanorama{Kind: PanoramaFisheyeEquidistant}, h / 2},
		{CameraPanorama{Kind: PanoramaFisheyeEquidistant, FieldOfView: 2 * math.Pi}, h / 2},
		{CameraPanorama{Kind: PanoramaMirrorBall}, h / 2},
		// 90 degrees off the axis falls 2*f*sin(45 degrees) from the middle, and 36 mm are 64 pixels.
		{CameraPanorama{Kind: PanoramaFisheyeEquisolid, FocalLength: 8}, 16 * math.Sqrt2 / 2 * w / 36},
		{CameraPanorama{Kind: PanoramaFisheyePolynomial, FieldOfView: 2, Polynomial: [5]float64{0, 0.1}}, 10.0 * w / 36},
	} {
		img := renderPanorama(t, sky, eyeCamera(math3d.Vec3{Z: -1}), CameraRenderOptions{Width: w, Height: h, Samples: 64, Sampler: CameraSamplerSobol, Panorama: c.p})
		if len(img.Alpha) != w*h {
			t.Fatalf("%v: %d alpha values", c.p.Kind, len(img.Alpha))
		}
		var area float64
		for i, a := range img.Alpha {
			x, y := math.Abs(float64(i%w)+0.5-w/2), math.Abs(float64(i/w)+0.5-h/2)
			area += float64(a)
			if near := math.Hypot(max(x-0.5, 0), max(y-0.5, 0)); !(near <= c.radius+1e-6) && (a != 0 || img.Pix[i] != (math3d.Vec3{})) {
				t.Fatalf("%v: pixel %d outside the circle is %v with alpha %v", c.p.Kind, i, img.Pix[i], a)
			}
			if far := math.Hypot(x+0.5, y+0.5); !(far >= c.radius-1e-6) && a != 1 {
				t.Fatalf("%v: pixel %d inside the circle has alpha %v", c.p.Kind, i, a)
			}
			if d := img.Pix[i].Sub(sky.Sky.SolidColor.Scale(a)).Len(); !(d <= 1e-5) {
				t.Fatalf("%v: pixel %d is %v at alpha %v, want premultiplied sky", c.p.Kind, i, img.Pix[i], a)
			}
		}
		if got := math.Sqrt(area / math.Pi); !(math.Abs(got-c.radius) <= 0.01*c.radius) {
			t.Errorf("%v: circle of radius %v pixels, want %v", c.p.Kind, got, c.radius)
		}

		tone := render3d.ToneMapOptions{Exposure: 1}
		out := img.ToneMap(tone)
		opaque := (&CameraImage{Width: 1, Height: 1, Pix: []math3d.Vec3{sky.Sky.SolidColor}}).ToneMap(tone).RGBAAt(0, 0)
		if got := out.RGBAAt(0, 0); got != (color.RGBA{}) {
			t.Errorf("%v: tone-mapped corner %v, want transparent black", c.p.Kind, got)
		}
		if got := out.RGBAAt(w/2, h/2); got != opaque {
			t.Errorf("%v: tone-mapped middle %v, want %v", c.p.Kind, got, opaque)
		}
		for i, a := range img.Alpha {
			got := out.RGBAAt(i%w, i/w)
			if want := float64(opaque.G) * float64(a); !(math.Abs(float64(got.G)-want) <= 1.01) || got.A != unorm8(a) {
				t.Fatalf("%v: tone-mapped pixel %d is %v at alpha %v, want green %v", c.p.Kind, i, got, a, want)
			}
		}
	}
}

func TestPanoramaFisheyeKeepsRadialLinesStraight(t *testing.T) {
	const size, angle = 64, 0.4
	// A strip through the view axis that reaches almost 90 degrees to both sides.
	strip := &Scene{Meshes: []StaticMesh{{Object: "strip", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{Z: -1}).Mul(math3d.RotateZ(angle)).Mul(math3d.Scale(math3d.Vec3{X: 200, Y: 0.05, Z: 1})), Material: Material{BaseColor: math3d.Vec3One(), Unlit: true, DoubleSided: true}}}}
	img := renderPanorama(t, strip, eyeCamera(math3d.Vec3{Z: -1}), CameraRenderOptions{Width: size, Height: size, Samples: 64, DirectOnly: true, Panorama: CameraPanorama{Kind: PanoramaFisheyeEquidistant, FieldOfView: math.Pi}})
	// Sum the light by position along the line, and its offset across the line over longer runs, which average the pixel grid out.
	s, c := math.Sincos(angle)
	const run = 8
	var light [size]float64
	var runLight, runOffset [size / run]float64
	for i, p := range img.Pix {
		x, y := float64(i%size)+0.5-size/2, size/2-float64(i/size)-0.5
		if p.X == 0 {
			continue
		}
		along, across := x*c+y*s, y*c-x*s
		if !(math.Abs(across) <= 2) {
			t.Fatalf("pixel (%v, %v) is lit %v pixels off the line", x, y, across)
		}
		bin := min(max(int(along+size/2), 0), size-1)
		light[bin] += float64(p.X)
		runLight[bin/run] += float64(p.X)
		runOffset[bin/run] += float64(p.X) * across
	}
	for i := 2; i < size-2; i++ {
		if light[i] == 0 {
			t.Errorf("the line is broken %d pixels from the middle", i-size/2)
		}
	}
	for i, l := range runLight {
		if d := runOffset[i] / l; !(math.Abs(d) < 0.25) {
			t.Errorf("the line is %v pixels off its course in run %d of %d", d, i, len(runLight))
		}
	}
}

// Every mapping sends chosen image points where its formula, worked out by hand, says.
func TestPanoramaDirections(t *testing.T) {
	const w, h = 80, 60
	cam := eyeCamera(math3d.Vec3{X: 1, Y: 0.5, Z: 2})
	cam.Rot = cam.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), 0.3))
	cam.Pos = math3d.Vec3{X: 3, Y: -2, Z: 7}
	// polar is the direction at an angle from the view axis, toward the image direction turned by roll from right to up.
	polar := func(angle, roll float64) [3]float64 {
		return [3]float64{math.Sin(angle) * math.Cos(roll), math.Sin(angle) * math.Sin(roll), math.Cos(angle)}
	}
	at := func(r, roll float64) [2]float64 { return [2]float64{r * math.Cos(roll), r * math.Sin(roll)} }
	const perMM = w / 36.0
	for _, c := range []struct {
		p CameraPanorama
		// at is in pixels right of and above the middle.
		at   [2]float64
		want [3]float64
	}{
		{CameraPanorama{Kind: PanoramaEquirectangular}, [2]float64{w / 4, 0}, [3]float64{1, 0, 0}},
		{CameraPanorama{Kind: PanoramaEquirectangular}, [2]float64{-w / 8, h / 4}, [3]float64{-0.5, math.Sqrt2 / 2, 0.5}},
		{CameraPanorama{Kind: PanoramaEquirectangular, LongitudeMin: 0, LongitudeMax: 1, LatitudeMin: 0.2, LatitudeMax: 0.8}, [2]float64{}, [3]float64{math.Sin(0.5) * math.Cos(0.5), math.Sin(0.5), math.Cos(0.5) * math.Cos(0.5)}},
		// Past the wrap and past the zenith, where wide pixel filters reach.
		{CameraPanorama{Kind: PanoramaEquirectangular}, [2]float64{w * 3 / 4, 0}, [3]float64{-1, 0, 0}},
		{CameraPanorama{Kind: PanoramaEquirectangular}, [2]float64{0, h * 3 / 4}, [3]float64{0, math.Sqrt2 / 2, -math.Sqrt2 / 2}},
		{CameraPanorama{Kind: PanoramaFisheyeEquidistant}, [2]float64{}, [3]float64{0, 0, 1}},
		{CameraPanorama{Kind: PanoramaFisheyeEquidistant}, at(h/4, 0.7), polar(math.Pi/4, 0.7)},
		{CameraPanorama{Kind: PanoramaFisheyeEquidistant, FieldOfView: 5}, at(h/3, 2), polar(5.0/3, 2)},
		{CameraPanorama{Kind: PanoramaFisheyeEquisolid}, at(10.5*perMM, -2), polar(math.Pi/3, -2)},
		{CameraPanorama{Kind: PanoramaFisheyeEquisolid, FocalLength: 5, FieldOfView: 6}, at(5*math.Sqrt2*perMM, 1), polar(math.Pi/2, 1)},
		{CameraPanorama{Kind: PanoramaFisheyePolynomial, Polynomial: [5]float64{0.01, 0.05, 1e-3, 1e-4, 1e-5}}, at(4*perMM, 3), polar(0.01+0.2+0.016+0.0064+0.00256, 3)},
		{CameraPanorama{Kind: PanoramaMirrorBall}, at(h/2*math.Sqrt2/2, 0.4), polar(math.Pi/2, 0.4)},
		{CameraPanorama{Kind: PanoramaMirrorBall}, at(h/4, -0.4), polar(math.Pi/3, -0.4)},
		{CameraPanorama{Kind: PanoramaCylindrical}, [2]float64{w / 4, h / 2}, [3]float64{math.Sqrt2 / 2, math.Sqrt2 / 2, 0}},
		{CameraPanorama{Kind: PanoramaCylindrical, LongitudeMin: -1, LongitudeMax: 0, HeightMin: 0, HeightMax: 1.5}, [2]float64{}, [3]float64{math.Sin(-0.5) * 0.8, 0.6, math.Cos(-0.5) * 0.8}},
	} {
		o, err := CameraRenderOptions{Width: w, Height: h, Panorama: c.p}.normalized()
		if err != nil {
			t.Fatal(err)
		}
		ray, ok := newPanoramaCamera(cam, o).sample(float32(w/2+c.at[0]), float32(h/2-c.at[1]), nil)
		want := cam.Right().Scale(float32(c.want[0])).Add(cam.Up().Scale(float32(c.want[1]))).Add(cam.Forward().Scale(float32(c.want[2])))
		if !ok || !(ray.Dir.Sub(want).Len() <= 2e-6) {
			t.Errorf("%+v at %v: direction %v, %v, want %v", c.p, c.at, ray.Dir, ok, want)
		}
		if d := ray.Origin.Sub(cam.Pos.Add(ray.Dir.Scale(0.1))).Len(); !(d <= 2e-6) {
			t.Errorf("%+v: the ray starts %v away from the near distance", c.p, d)
		}
	}
}

func TestPanoramaRegionAndJitter(t *testing.T) {
	const w, h = 64, 48
	for _, p := range panoramaCases() {
		full := eyeCamera(math3d.Vec3{X: 1, Y: 0.2, Z: -1})
		crop := *full
		crop.Projection.Region = scene3d.ProjectionRegion{MinX: 0.25, MinY: 0.5, MaxX: 0.75, MaxY: 0.75}
		jittered := *full
		jittered.SetSubPixelJitter(0.5, -0.25, w, h)
		camera := func(cam *scene3d.Camera, w, h int) *panoramaCamera {
			o, err := CameraRenderOptions{Width: w, Height: h, Panorama: p}.normalized()
			if err != nil {
				t.Fatal(err)
			}
			return newPanoramaCamera(cam, o)
		}
		a, b, j := camera(full, w, h), camera(&crop, w/2, h/4), camera(&jittered, w, h)
		hits := 0
		for y := range h / 4 {
			for x := range w / 2 {
				sx, sy := float32(x)+0.5, float32(y)+0.5
				want, seen := a.sample(sx+w/4, sy+h/2, nil)
				got, ok := b.sample(sx, sy, nil)
				if ok != seen || !(got.Dir.Sub(want.Dir).Len() <= 1e-6) {
					t.Fatalf("%v: region pixel (%d, %d) looks along %v, the full frame along %v", p.Kind, x, y, got.Dir, want.Dir)
				}
				// The jitter moves the image right by half a pixel and up by a quarter.
				got, ok = j.sample(sx+w/4+0.5, sy+h/2-0.25, nil)
				if ok != seen || !(got.Dir.Sub(want.Dir).Len() <= 1e-6) {
					t.Fatalf("%v: jittered pixel (%d, %d) looks along %v, want %v", p.Kind, x, y, got.Dir, want.Dir)
				}
				if ok {
					hits++
				}
			}
		}
		if hits < 50 {
			t.Errorf("%v: only %d pixels to compare", p.Kind, hits)
		}
	}
}

// Over a small angle every mapping is the perspective one, lens included, so the same random numbers must give the same picture.
func TestPanoramaMatchesPerspectiveAtSmallAngles(t *testing.T) {
	const size, fov = 48, 0.1
	const half = fov / 2
	sphere, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 2, Z: 3}, fov, 1, 0.1, 1000)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	scene := &Scene{}
	ball := func(right, up, depth, radius float32, c math3d.Vec3) {
		at := cam.Pos.Add(cam.Forward().Add(cam.Right().Scale(right)).Add(cam.Up().Scale(up)).Scale(depth))
		d := 2 * radius * depth
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "ball", Mesh: sphere, World: math3d.Translate(at).Mul(math3d.Scale(math3d.Vec3{X: d, Y: d, Z: d})), Material: Material{BaseColor: c, Unlit: true}})
	}
	ball(0.02, 0.01, 20, 0.006, math3d.Vec3{X: 1})
	ball(-0.02, 0.015, 0.6, 0.006, math3d.Vec3{Y: 1})
	ball(-0.005, -0.025, 1, 0.01, math3d.Vec3{Z: 1})
	lensBlur := render3d.DepthOfFieldConfigFromCamera(cam, 1, 1, 1)
	lensBlur.LensBlur = 0.12
	focusRamp := render3d.DepthOfFieldConfigFromCamera(cam, 1, 1, 4)
	tan := math.Tan(half)
	for _, p := range []CameraPanorama{
		{Kind: PanoramaEquirectangular, LongitudeMin: -half, LongitudeMax: half, LatitudeMin: -half, LatitudeMax: half},
		{Kind: PanoramaCylindrical, LongitudeMin: -half, LongitudeMax: half, HeightMin: -tan, HeightMax: tan},
		{Kind: PanoramaFisheyeEquidistant, FieldOfView: fov},
		{Kind: PanoramaFisheyeEquisolid, FocalLength: 360, SensorSize: 36},
		{Kind: PanoramaFisheyePolynomial, Polynomial: [5]float64{0, fov / 36}},
	} {
		for name, dof := range map[string]*render3d.DepthOfFieldConfig{"pinhole": nil, "lens blur": &lensBlur, "focus ramp": &focusRamp} {
			if dof != nil && !p.hasLens() {
				continue
			}
			o := CameraRenderOptions{Width: size, Height: size, Samples: 64, DirectOnly: true, DepthOfField: dof}
			if dof != nil {
				o.Aperture = CameraAperture{Blades: 3, BladeRotation: 0.2, Ratio: 1.5}
			}
			want := renderPanorama(t, scene, cam, o)
			o.Panorama = p
			got := renderPanorama(t, scene, cam, o)
			var total, delta float64
			for i, c := range want.Pix {
				if got.Alpha != nil && got.Alpha[i] < 1 {
					continue
				}
				total += float64(c.Len())
				delta += float64(c.Sub(got.Pix[i]).Len())
			}
			t.Logf("%v, %s: differs by %.4f of the radiance", p.Kind, name, delta/total)
			if !(total > 20) || !(delta <= 0.02*total) {
				t.Errorf("%v, %s: differs by %v of %v from the perspective render", p.Kind, name, delta, total)
			}
		}
	}
}

// All rays of one image point cross at the focus distance along the central ray, from an opening that faces it.
func TestPanoramaLens(t *testing.T) {
	const w, h = 64, 48
	const focus = 4
	dof := render3d.DepthOfFieldConfig{FocusDistance: focus, FocusRange: 1, LensBlur: 0.05, Near: 0.1, Far: 100}
	cam := eyeCamera(math3d.Vec3{X: 1, Y: 0.3, Z: -1})
	for _, p := range panoramaCases() {
		if !p.hasLens() {
			continue
		}
		o := CameraRenderOptions{Width: w, Height: h, Panorama: p}
		pinhole, err := o.normalized()
		if err != nil {
			t.Fatal(err)
		}
		o.DepthOfField, o.Aperture = &dof, CameraAperture{Ratio: 2}
		lens, err := o.normalized()
		if err != nil {
			t.Fatal(err)
		}
		central, blurred := newPanoramaCamera(cam, pinhole), newPanoramaCamera(cam, lens)
		points := 0
		for y := float32(2); y < h; y += 9 {
			for x := float32(2); x < w; x += 9 {
				c, ok := central.sample(x, y, nil)
				if !ok {
					continue
				}
				points++
				at := cam.Pos.Add(c.Dir.Scale(focus))
				var reach float64
				for s := range 64 {
					rng := newCameraRNG(CameraSamplerSobol, 3, 0, 0, s)
					r, ok := blurred.sample(x, y, &rng)
					if !ok {
						t.Fatalf("%v: the lens lost a ray", p.Kind)
					}
					if miss := at.Sub(r.Origin).Cross(r.Dir).Len(); !(miss <= 1e-5) {
						t.Fatalf("%v at (%v, %v): a ray passes %v from the focus", p.Kind, x, y, miss)
					}
					offset := r.Origin.Sub(r.Dir.Scale(0.1)).Sub(cam.Pos)
					if d := math.Abs(float64(offset.Dot(c.Dir))); !(d <= 1e-5) {
						t.Fatalf("%v at (%v, %v): the lens is tilted by %v", p.Kind, x, y, d)
					}
					reach = max(reach, float64(offset.Len()))
				}
				// The ratio leaves the height, so the opening reaches as far as its vertical half axis.
				if want := float64(blurred.lens.dy.Y); !(reach <= want*1.0001) || !(reach >= want*0.8) {
					t.Errorf("%v at (%v, %v): the lens reaches %v, want about %v", p.Kind, x, y, reach, want)
				}
			}
		}
		if points < 15 {
			t.Errorf("%v: only %d points", p.Kind, points)
		}
	}
	p := panoramaCamera{CameraPanorama: CameraPanorama{Kind: PanoramaFisheyeEquidistant}}
	for _, f := range []float64{-1, -1 + 1e-12, -0.999999, 0, 1} {
		r := math.Sqrt(1 - f*f)
		ar, au, af, br, bu, bf := p.lensAxes(r*0.6, r*0.8, f)
		for _, d := range []float64{math.Hypot(math.Hypot(ar, au), af) - 1, math.Hypot(math.Hypot(br, bu), bf) - 1, ar*br + au*bu + af*bf} {
			if !(math.Abs(d) < 1e-5) {
				t.Errorf("forward %v: lens axes (%v %v %v) and (%v %v %v) are not orthonormal", f, ar, au, af, br, bu, bf)
			}
		}
	}
}

func assertAlphaIdentical(t *testing.T, a, b *CameraImage) {
	t.Helper()
	assertImagesBitIdentical(t, a, b)
	if !slices.Equal(a.Alpha, b.Alpha) {
		t.Fatal("alpha differs")
	}
}

func TestPanoramaDeterminismAndDefaults(t *testing.T) {
	dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
	base := CameraRenderOptions{Width: 24, Height: 18, Samples: 24, Bounces: 2, Seed: 5, Workers: 1}
	everything := base
	everything.AdaptiveError = 0.05
	everything.TransmissiveShadows = true
	everything.Caustics = &CausticsOptions{Photons: 4000}
	everything.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{}
	everything.Sampler = CameraSamplerSobol
	everything.Filter = PixelFilterGaussian
	plain := renderPanorama(t, cornerScene(), cornerCamera(), base)
	off := base
	off.Panorama = CameraPanorama{Kind: PanoramaNone}
	assertAlphaIdentical(t, plain, renderPanorama(t, cornerScene(), cornerCamera(), off))
	if plain.Alpha != nil {
		t.Error("a perspective render has alpha")
	}
	for _, p := range panoramaCases() {
		for name, o := range map[string]CameraRenderOptions{"plain": base, "every CPU option": everything} {
			t.Run(p.Kind.String()+"/"+name, func(t *testing.T) {
				o.Panorama = p
				if name != "plain" && p.hasLens() {
					o.DepthOfField, o.Aperture = &dof, CameraAperture{Blades: 5}
				}
				a := renderPanorama(t, cornerScene(), cornerCamera(), o)
				if slices.Equal(a.Pix, plain.Pix) {
					t.Fatal("the panorama had no effect")
				}
				if p.Kind.circular() != (a.Alpha != nil) {
					t.Fatalf("alpha has %d values", len(a.Alpha))
				}
				o.Workers = 7
				b := renderPanorama(t, cornerScene(), cornerCamera(), o)
				assertAlphaIdentical(t, a, b)
				if !(o.AdaptiveError <= 0) {
					if !slices.Equal(a.SamplePlan.Counts, b.SamplePlan.Counts) {
						t.Fatal("worker-dependent sample plan")
					}
					o.AdaptiveError, o.SamplePlan = 0, a.SamplePlan
					assertAlphaIdentical(t, a, renderPanorama(t, cornerScene(), cornerCamera(), o))
				}
			})
		}
	}
	poly := [5]float64{0, 0.09}
	for _, c := range [][2]CameraPanorama{
		{{Kind: PanoramaEquirectangular}, {Kind: PanoramaEquirectangular, LongitudeMin: -math.Pi, LongitudeMax: math.Pi, LatitudeMin: -math.Pi / 2, LatitudeMax: math.Pi / 2}},
		{{Kind: PanoramaFisheyeEquidistant}, {Kind: PanoramaFisheyeEquidistant, FieldOfView: math.Pi}},
		{{Kind: PanoramaFisheyeEquisolid}, {Kind: PanoramaFisheyeEquisolid, FieldOfView: math.Pi, FocalLength: 10.5, SensorSize: 36}},
		{{Kind: PanoramaFisheyePolynomial, Polynomial: poly}, {Kind: PanoramaFisheyePolynomial, Polynomial: poly, FieldOfView: math.Pi, SensorSize: 36}},
		{{Kind: PanoramaCylindrical}, {Kind: PanoramaCylindrical, LongitudeMin: -math.Pi, LongitudeMax: math.Pi, HeightMin: -1, HeightMax: 1}},
	} {
		zero, explicit := base, base
		zero.Samples, explicit.Samples = 2, 2
		zero.Panorama, explicit.Panorama = c[0], c[1]
		assertAlphaIdentical(t, renderPanorama(t, cornerScene(), cornerCamera(), zero), renderPanorama(t, cornerScene(), cornerCamera(), explicit))
	}
}

// The color of a black scene settles at once, but the edge of its circle must still be sampled until its coverage is known.
func TestPanoramaAdaptiveCoverage(t *testing.T) {
	o := CameraRenderOptions{Width: 24, Height: 24, Samples: 256, AdaptiveError: 0.1, Panorama: CameraPanorama{Kind: PanoramaMirrorBall}}
	img := renderPanorama(t, &Scene{}, eyeCamera(math3d.Vec3{Z: -1}), o)
	edge := 0
	for i, a := range img.Alpha {
		n := img.SamplePlan.Counts[i]
		if a == 0 || a == 1 {
			if n > 32 {
				t.Errorf("pixel %d with alpha %v took %d samples", i, a, n)
			}
			continue
		}
		edge++
		if !(a >= 0.6) && n < 40 {
			t.Errorf("edge pixel %d with alpha %v stopped after %d samples", i, a, n)
		}
	}
	if edge < 20 {
		t.Errorf("only %d edge pixels", edge)
	}
}

func TestPanoramaFacesBillboardsToTheEye(t *testing.T) {
	cam := eyeCamera(math3d.Vec3{Z: -1})
	cam.Pos = math3d.Vec3{X: 1, Y: 1, Z: 1}
	p := CameraPanorama{Kind: PanoramaEquirectangular}
	for _, to := range []math3d.Vec3{{X: 3}, {Z: 4}, {Y: 2}, {Y: -2}, {X: 1, Y: 2, Z: -3}} {
		pos := cam.Pos.Add(to)
		right, up, normal := billboardAxes(render3d.BillboardViewPlane, pos, 0, math3d.Vec3{}, math3d.Quat{}, p.facing(cam, pos))
		if d := normal.Add(to.Norm()).Len(); !(d <= 1e-5) || !(math.Abs(float64(right.Cross(up).Dot(normal)-1)) <= 1e-5) {
			t.Errorf("a sprite toward %v has normal %v", to, normal)
		}
	}
	if (CameraPanorama{}).facing(cam, math3d.Vec3{X: 5}) != cam || p.facing(cam, cam.Pos) != cam {
		t.Error("without a panorama, or at the eye, the camera must stay as it is")
	}
}

func TestPanoramaValidation(t *testing.T) {
	persp := eyeCamera(math3d.Vec3{Z: -1})
	dof := render3d.DepthOfFieldConfigFromCamera(persp, 4, 1, 5)
	render := func(cam *scene3d.Camera, d *render3d.DepthOfFieldConfig, p CameraPanorama) error {
		_, err := renderSceneCamera(&Scene{}, cam, CameraRenderOptions{Width: 2, Height: 2, Samples: 1, DepthOfField: d, Panorama: p})
		return err
	}
	deg := math.Pi / 180
	for _, p := range append(panoramaCases(),
		CameraPanorama{},
		CameraPanorama{Kind: PanoramaEquirectangular, LongitudeMin: 200 * deg, LongitudeMax: 560 * deg, LatitudeMin: -90 * deg, LatitudeMax: 90 * deg},
		CameraPanorama{Kind: PanoramaFisheyeEquidistant, FieldOfView: 360 * deg},
	) {
		if err := render(persp, nil, p); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	nan, inf := math.NaN(), math.Inf(1)
	for _, p := range []CameraPanorama{
		{Kind: PanoramaCylindrical + 1},
		{FieldOfView: 1},
		{Kind: PanoramaMirrorBall, FieldOfView: 1},
		{Kind: PanoramaEquirectangular, HeightMax: 1},
		{Kind: PanoramaCylindrical, LatitudeMax: 1},
		{Kind: PanoramaFisheyeEquidistant, LongitudeMax: 1},
		{Kind: PanoramaFisheyeEquidistant, FocalLength: 10},
		{Kind: PanoramaFisheyeEquidistant, SensorSize: 36},
		{Kind: PanoramaFisheyeEquisolid, Polynomial: [5]float64{0, 1}},
		{Kind: PanoramaEquirectangular, LongitudeMin: 1, LongitudeMax: -1},
		{Kind: PanoramaEquirectangular, LongitudeMin: -4, LongitudeMax: 4},
		{Kind: PanoramaEquirectangular, LongitudeMin: nan},
		{Kind: PanoramaEquirectangular, LatitudeMin: 1, LatitudeMax: 1},
		{Kind: PanoramaEquirectangular, LatitudeMax: 2},
		{Kind: PanoramaCylindrical, HeightMin: 1, HeightMax: -1},
		{Kind: PanoramaCylindrical, HeightMax: 2 * MaxCylinderHeight},
		{Kind: PanoramaCylindrical, HeightMax: inf},
		{Kind: PanoramaFisheyeEquidistant, FieldOfView: -1},
		{Kind: PanoramaFisheyeEquidistant, FieldOfView: 7},
		{Kind: PanoramaFisheyeEquidistant, FieldOfView: nan},
		{Kind: PanoramaFisheyeEquisolid, FocalLength: -1},
		{Kind: PanoramaFisheyeEquisolid, SensorSize: -1},
		{Kind: PanoramaFisheyePolynomial},
		{Kind: PanoramaFisheyePolynomial, Polynomial: [5]float64{1}},
		{Kind: PanoramaFisheyePolynomial, Polynomial: [5]float64{0, 1, inf}},
	} {
		if err := render(persp, nil, p); err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") || !strings.Contains(err.Error(), "panorama") {
			t.Errorf("%+v: err = %v, want a lightbake panorama error", p, err)
		}
	}
	for _, p := range panoramaCases() {
		if err := render(persp, &dof, p); (err == nil) != p.hasLens() {
			t.Errorf("%v with depth of field: err = %v", p.Kind, err)
		}
		if err := render(frontCamera(), nil, p); err == nil || !strings.Contains(err.Error(), "perspective camera") {
			t.Errorf("%v with an orthographic camera: err = %v", p.Kind, err)
		}
	}
	if err := render(persp, &dof, CameraPanorama{Kind: PanoramaFisheyePolynomial, Polynomial: [5]float64{0, 0, 0.1}}); err == nil || !strings.Contains(err.Error(), "DepthOfField needs") {
		t.Errorf("depth of field without a linear coefficient: err = %v", err)
	}
	custom := *persp
	custom.Projection.CustomMatrix, custom.Projection.HasCustomMatrix = persp.Projection.Matrix(), true
	if err := render(&custom, nil, CameraPanorama{Kind: PanoramaMirrorBall}); err == nil || !strings.Contains(err.Error(), "custom projection matrix") {
		t.Errorf("custom matrix: err = %v", err)
	}
	for k := PanoramaNone; k <= PanoramaCylindrical+1; k++ {
		if s := k.String(); s == "" || strings.HasPrefix(s, "PanoramaKind(") != (k > PanoramaCylindrical) {
			t.Errorf("kind %d is named %q", k, s)
		}
	}
}

func TestPanoramaGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
	for _, p := range []CameraPanorama{{Kind: PanoramaEquirectangular}, {Kind: PanoramaFisheyeEquidistant}, {Kind: PanoramaCylindrical}} {
		o := CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 2, Panorama: p}
		if p.hasLens() {
			o.DepthOfField = &dof
		}
		cpu := renderPanorama(t, cornerScene(), cornerCamera(), o)
		o.Hardware = hw
		for mode := range 4 {
			// The last mode traces through the native ray query where the adapter has one and as mode 0 does elsewhere.
			o.HardwareShadows, o.HardwareShading, o.HardwareRayQuery = mode == 1 || mode == 2, mode == 2, mode == 3
			img := renderPanorama(t, cornerScene(), cornerCamera(), o)
			var total, delta float32
			for i, c := range cpu.Pix {
				total += c.Len()
				delta += c.Sub(img.Pix[i]).Len()
			}
			t.Logf("%v, GPU mode %d: difference %.5f of the radiance", p.Kind, mode, delta/total)
			if !(delta < 0.005*total) || !slices.Equal(cpu.Alpha, img.Alpha) || img.HardwareReadbacks == 0 {
				t.Errorf("%v, GPU mode %d: differs from the CPU by %v of the radiance after %d readbacks", p.Kind, mode, delta/total, img.HardwareReadbacks)
			}
		}
	}
}
