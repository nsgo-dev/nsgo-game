package lightbake

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// probeTracer returns a tracer over meshes that holds what the bevel and occlusion probes read.
func probeTracer(t *testing.T, meshes ...StaticMesh) *rayTracer {
	t.Helper()
	rt := &rayTracer{bevelGroups: bevelGroups(meshes)}
	for i := range meshes {
		m := meshes[i].Material
		if err := m.normalizeSurfaceProbes(); err != nil {
			t.Fatal(err)
		}
		rt.materials = append(rt.materials, m)
		forEachWorldTriangle(meshes[i].Mesh, meshes[i].World, false, func(_ int, _ [3]uint32, tri bvhTriangle) {
			tri.matIdx, tri.doubleSided, tri.effect, tri.origIdx = i, m.DoubleSided, m.isEffect(), len(rt.tris)
			rt.tris = append(rt.tris, tri)
		})
	}
	rt.bvh = buildBVH(rt.tris)
	return rt
}

// renderProbes renders scene and fails the test on an error.
func renderProbes(t *testing.T, scene *Scene, cam *scene3d.Camera, o CameraRenderOptions) *CameraImage {
	t.Helper()
	img, err := renderSceneCamera(scene, cam, o)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestBevelSumMatchesKernelIntegral checks bevelSum near a box's edge against the integral it estimates, computed on a grid: the kernel-weighted area of the face the hit is on along that face's normal plus that of the neighbouring face along its own, in units of the kernel's integral over a plane. The box is turned so that no probe axis lines up with the neighbouring face, which exercises the weights between axes.
func TestBevelSumMatchesKernelIntegral(t *testing.T) {
	const radius, samples = 0.2, 200000
	turn := math3d.RotateX(0.4).Mul(math3d.RotateY(0.7)).Mul(math3d.RotateZ(1.1))
	rt := probeTracer(t, StaticMesh{Object: "box", Mesh: closedBoxMesh(1, 1, 1), World: turn, Material: Material{BevelRadius: radius}})
	up, side := turn.TransformDir(math3d.Vec3{Y: 1}), turn.TransformDir(math3d.Vec3{X: 1})
	for _, d := range []float64{0, 0.02, 0.07, 0.15} {
		// Points of the top face lie at (x, t) from the hit with x < d, and points of the side face at (d, depth s, t).
		const steps = 400
		h := 2 * radius / steps
		var top, wall, plane float64
		for i := range steps {
			a := -radius + (float64(i)+0.5)*h
			for j := range steps {
				b := -radius + (float64(j)+0.5)*h
				k := float64(bevelKernel(float32(math.Hypot(a, b)), radius)) * h * h
				plane += k
				if a < d {
					top += k
				}
				if a > 0 {
					wall += float64(bevelKernel(float32(math.Sqrt(d*d+a*a+b*b)), radius)) * h * h
				}
			}
		}
		pos := turn.TransformPoint(math3d.Vec3{X: float32(1 - d), Y: 1, Z: 0.1})
		hit, ok := rt.bvh.Intersect(Ray{Origin: pos.Add(up).Sub(side.Scale(1e-4)), Dir: up.Scale(-1)}, 0, 10)
		if !ok {
			t.Fatal("the ray misses the box")
		}
		rng := newTexelRNG(1, 2, 3, 4)
		sum, bent := rt.bevelSum(&hit, radius, samples, up, &rng)
		if !bent {
			t.Fatalf("distance %v: no probe reached the neighbouring face", d)
		}
		if got, want := float64(sum.Dot(up)), top/plane; !(math.Abs(got-want) <= 0.01) {
			t.Errorf("distance %v: weight of the hit face = %.4f, want %.4f", d, got, want)
		}
		if got, want := float64(sum.Dot(side)), wall/plane; !(math.Abs(got-want) <= 0.01) {
			t.Errorf("distance %v: weight of the neighbouring face = %.4f, want %.4f", d, got, want)
		}
	}
}

// TestBevelNormalLeavesFlatSurfacesAlone checks that a hit farther than the radius from any edge keeps exactly its own normal, that a double-sided surface seen from behind is rounded on the side it is seen from, and that only the parts of the same object take part.
func TestBevelNormalLeavesFlatSurfacesAlone(t *testing.T) {
	const radius = 0.2
	normalAt := func(rt *rayTracer, r Ray) (math3d.Vec3, Hit) {
		t.Helper()
		hit, ok := rt.bvh.Intersect(r, 0, 10)
		if !ok {
			t.Fatal("the ray misses")
		}
		return rt.bevelNormal(&hit, &rt.tris[hit.TriIdx], r, hit.Normal), hit
	}
	mat := Material{BevelRadius: radius, BevelSamples: 64}
	box := probeTracer(t, StaticMesh{Mesh: closedBoxMesh(1, 1, 1), World: math3d.Mat4Identity(), Material: mat})
	if n, hit := normalAt(box, Ray{Origin: math3d.Vec3{X: 0.7, Y: 0.1, Z: 3}, Dir: math3d.Vec3{Z: -1}}); n != hit.Normal {
		t.Errorf("normal away from edges = %v, want the hit's %v", n, hit.Normal)
	}
	if n, _ := normalAt(box, Ray{Origin: math3d.Vec3{X: 0.999, Y: 0.1, Z: 3}, Dir: math3d.Vec3{Z: -1}}); !(math.Abs(float64(n.X-n.Z)) <= 0.15) || !(n.Z >= 0.6) {
		t.Errorf("normal at an edge = %v, want about halfway between +X and +Z", n)
	}

	// Two quads meeting at a right angle along x = 0, seen from behind the first: outward normals +Z and +X, so the back of the corner rounds toward -Z and -X.
	sheet := mat
	sheet.DoubleSided = true
	floor := math3d.Translate(math3d.Vec3{X: 1})
	wall := math3d.Translate(math3d.Vec3{Z: 1}).Mul(math3d.RotateY(math.Pi / 2))
	corner := func(a, b string) *rayTracer {
		return probeTracer(t, StaticMesh{Object: a, Mesh: cameraQuad(1), World: floor, Material: sheet}, StaticMesh{Object: b, Part: 1, Mesh: cameraQuad(1), World: wall, Material: sheet})
	}
	behind := Ray{Origin: math3d.Vec3{X: 0.002, Y: 0.1, Z: -3}, Dir: math3d.Vec3{Z: 1}}
	if n, _ := normalAt(corner("a", "a"), behind); !(n.X <= -0.5) || !(n.Z <= -0.5) {
		t.Errorf("normal behind the corner of one object = %v, want between -X and -Z", n)
	}
	for _, names := range [][2]string{{"a", "b"}, {"", ""}} {
		if n, hit := normalAt(corner(names[0], names[1]), behind); n != hit.Normal {
			t.Errorf("objects %q: normal = %v, want the hit's %v", names, n, hit.Normal)
		}
	}
}

// TestBevelRoundsBlendedSurfacesAndInstancesAlone checks which surfaces of one object name round into each other at a right-angled corner: a blended effect surface rounds with others like it but not with opaque ones, foliage instances of one terrain keep to themselves and round over their own parts, and labels never take part.
func TestBevelRoundsBlendedSurfacesAndInstancesAlone(t *testing.T) {
	solid := Material{BevelRadius: 0.2, BevelSamples: 64, DoubleSided: true}
	glow := solid
	glow.AlphaMode, glow.Blend = render3d.AlphaBlend, scenemodel.MaterialBlendAdd
	label := Material{DoubleSided: true, Unlit: true, overlay: true}
	for _, tc := range []struct {
		name                        string
		floor, wall                 Material
		floorInstance, wallInstance int
		rounds                      bool
	}{
		{"two effect surfaces", glow, glow, 0, 0, true},
		{"an effect surface beside an opaque one", glow, solid, 0, 0, false},
		{"an opaque surface beside an effect one", solid, glow, 0, 0, false},
		{"an effect surface beside a label", glow, label, 0, 0, false},
		{"two parts of one instance", solid, solid, 3, 3, true},
		{"two instances", solid, solid, 1, 2, false},
		{"an instance and its terrain", solid, solid, 1, 0, false},
	} {
		rt := probeTracer(t,
			StaticMesh{Object: "a", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: 1}), Material: tc.floor, instance: tc.floorInstance},
			StaticMesh{Object: "a", Part: 1, Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{Z: 1}).Mul(math3d.RotateY(math.Pi / 2)), Material: tc.wall, instance: tc.wallInstance})
		r := Ray{Origin: math3d.Vec3{X: 0.002, Y: 0.1, Z: -3}, Dir: math3d.Vec3{Z: 1}}
		hit, ok := rt.bvh.Intersect(r, 0, 10)
		if !ok {
			t.Fatal("the ray misses")
		}
		n := rt.bevelNormal(&hit, &rt.tris[hit.TriIdx], r, hit.Normal)
		if tc.rounds && (!(n.X <= -0.5) || !(n.Z <= -0.5)) {
			t.Errorf("%s: normal = %v, want between -X and -Z", tc.name, n)
		}
		if !tc.rounds && n != hit.Normal {
			t.Errorf("%s: normal = %v, want the hit's %v", tc.name, n, hit.Normal)
		}
	}
}

// TestCameraSceneSeparatesFoliageForBevels checks that RenderCamera's scene gives every foliage instance of a terrain its own object for bevel probes, whichever layer it is in, apart from the ground they stand on.
func TestCameraSceneSeparatesFoliageForBevels(t *testing.T) {
	var flat bytes.Buffer
	if err := png.Encode(&flat, image.NewGray16(image.Rect(0, 0, 9, 9))); err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - {id: ground, terrain: worlds/flat.terrain.yaml}\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(fstest.MapFS{
		"materials/crate.material.yaml": {Data: []byte("type: material\nversion: 1\nbevel: {radius: 0.1}\n")},
		"worlds/height.png":             {Data: flat.Bytes()},
		"worlds/flat.terrain.yaml": {Data: []byte(`version: 1
name: Flat
cellSize: 1
heightScale: 1
origin: [-4, 0, -4]
heightmap: worlds/height.png
layers:
  - {name: grass, color: [0.2, 0.6, 0.15]}
foliage:
  - {name: crates, mesh: box, material: materials/crate.material.yaml, spacing: 2, baseMaxDistance: 60, seed: 1, instances: [{position: [0, 0], scale: 1}]}
  - {name: stones, mesh: box, material: materials/crate.material.yaml, spacing: 4, baseMaxDistance: 60, seed: 2}
`)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	scene, err := cameraScene(built, frontCamera(), newCameraCaches())
	if err != nil {
		t.Fatal(err)
	}
	if len(scene.Meshes) < 6 {
		t.Fatalf("the scene has %d meshes, want the terrain and several crates and stones", len(scene.Meshes))
	}
	seen := map[int]bool{}
	for i, g := range bevelGroups(scene.Meshes) {
		if scene.Meshes[i].Object != "ground" {
			t.Fatalf("mesh %d belongs to %q", i, scene.Meshes[i].Object)
		}
		if seen[g] {
			t.Fatalf("mesh %d shares bevel group %d with another instance or the terrain", i, g)
		}
		seen[g] = true
	}
	if len(seen) != len(scene.Meshes) {
		t.Fatalf("%d bevel groups for %d meshes", len(seen), len(scene.Meshes))
	}
}

// TestRotateBetween checks the rotation that carries mapped normals onto a bevelled normal.
func TestRotateBetween(t *testing.T) {
	a, b := math3d.Vec3{X: 0.2, Y: 0.9, Z: 0.1}.Norm(), math3d.Vec3{X: -0.5, Y: 0.3, Z: 0.7}.Norm()
	v := math3d.Vec3{X: 0.6, Y: 0.6, Z: -0.4}.Norm()
	if got := rotateBetween(a, a, b); !(got.Sub(b).Len() <= 1e-5) {
		t.Errorf("a turned to %v, want %v", got, b)
	}
	got := rotateBetween(v, a, b)
	if !(math.Abs(float64(got.Dot(b)-v.Dot(a))) <= 1e-5) {
		t.Errorf("the rotation changed the angle to the axis: %v, want %v", got.Dot(b), v.Dot(a))
	}
	if back := rotateBetween(got, b, a); !(back.Sub(v).Len() <= 1e-5) {
		t.Errorf("rotating back gives %v, want %v", back, v)
	}
	if got := rotateBetween(v, a, a.Scale(-1)); got != a.Scale(-1) {
		t.Errorf("opposite axes give %v, want the target axis", got)
	}
}

// bevelCube is a metal cube turned so that one vertical edge points at a camera on +Z, whose faces reflect the sun behind the camera sideways: only a normal between the two faces' sends it back.
func bevelCube(radius float32) *Scene {
	return &Scene{
		Meshes: []StaticMesh{{Object: "cube", Mesh: closedBoxMesh(0.5, 0.5, 0.5), World: math3d.RotateY(math.Pi / 4), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.3, BevelRadius: radius, BevelSamples: 32}}},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 3}},
	}
}

// TestRenderCameraBevelHighlightsEdges is the first acceptance item of #4630: a sharp cube shows no highlight along its edge, a bevelled one does, and the highlight is as wide as the radius says. The profile across the edge depends only on distance over radius, so its integral doubles with the radius.
func TestRenderCameraBevelHighlightsEdges(t *testing.T) {
	const w, h = 128, 8
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 0.025, w/h, 0.1, 100)
	profile := func(radius float32) (columns [w]float64) {
		img := renderProbes(t, bevelCube(radius), cam, CameraRenderOptions{Width: w, Height: h, Samples: 24, DirectOnly: true})
		for i, c := range img.Pix {
			columns[i%w] += float64(c.X) / h
		}
		return columns
	}
	sharp := profile(0)
	excess := func(columns [w]float64) (sum float64) {
		for i := range columns {
			sum += columns[i] - sharp[i]
		}
		return sum
	}
	if peak := slices.Max(sharp[:]); !(peak <= 0.2) {
		t.Fatalf("the sharp cube reaches %v, want its faces dark", peak)
	}
	narrow, wide := profile(0.05), profile(0.1)
	for name, p := range map[string][w]float64{"0.05": narrow, "0.1": wide} {
		if edge := (p[w/2-1] + p[w/2]) / 2; !(edge >= 10*slices.Max(sharp[:])) || !(edge >= 1) {
			t.Errorf("radius %s: the edge reaches %v, want a highlight over the sharp faces' %v", name, edge, slices.Max(sharp[:]))
		}
		if !(p[0] <= p[w/2]/2) {
			t.Errorf("radius %s: the highlight does not fall off: %v at the image border, %v at the edge", name, p[0], p[w/2])
		}
	}
	if ratio := excess(wide) / excess(narrow); !(math.Abs(ratio-2) <= 0.2) {
		t.Errorf("doubling the radius scales the highlight by %.3f, want 2", ratio)
	}
}

// TestRenderCameraBevelKeepsGeometry checks that a bevel changes pixels of the bevelled cube only: the background around its silhouette and its shadow on the floor keep their exact values. Repainting the cube marks the pixels it covers, since DirectOnly gathers no light bounced off it.
func TestRenderCameraBevelKeepsGeometry(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 1.5, Z: 3}, math3d.DegToRad(50), 4.0/3.0, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	o := CameraRenderOptions{Width: 64, Height: 48, Samples: 4, DirectOnly: true}
	render := func(m Material) []math3d.Vec3 {
		s := bevelCube(0)
		s.Meshes[0].Material = m
		s.Meshes = append(s.Meshes, StaticMesh{Object: "floor", Mesh: cameraQuad(1.2), World: math3d.Translate(math3d.Vec3{Y: -0.5}).Mul(math3d.RotateX(-math.Pi / 2)), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}})
		s.Lights[0].Direction = math3d.Vec3{X: -1, Y: -2, Z: 0.5}
		s.Sky = Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8}}
		return renderProbes(t, s, cam, o).Pix
	}
	sharp := render(Material{BaseColor: math3d.Vec3One(), Roughness: 0.5})
	painted := render(Material{BaseColor: math3d.Vec3{X: 0.5}, Roughness: 0.5})
	bevelled := render(Material{BaseColor: math3d.Vec3One(), Roughness: 0.5, BevelRadius: 0.05})
	changed := 0
	for i := range sharp {
		if bevelled[i] == sharp[i] {
			continue
		}
		changed++
		if painted[i] == sharp[i] {
			t.Fatalf("pixel (%d, %d) shows no cube but the bevel changed it from %v to %v", i%o.Width, i/o.Width, sharp[i], bevelled[i])
		}
	}
	if changed == 0 {
		t.Fatal("the bevel changed nothing")
	}
}

// stairScene is a stair step: a lower tread at y = 0 for x < 0, a riser at x = 0 facing -X and an upper tread at y = 0.5, lit by a sun every surface sees unshadowed.
func stairScene(m Material) *Scene {
	quad := func(a, b, c, d, n math3d.Vec3) render3d.Mesh {
		return render3d.Mesh{Positions: []math3d.Vec3{a, b, c, d}, Normals: []math3d.Vec3{n, n, n, n}, Indices: []uint32{0, 1, 2, 0, 2, 3}}
	}
	const z = 4
	up, left := math3d.Vec3{Y: 1}, math3d.Vec3{X: -1}
	part := func(i int, mesh render3d.Mesh) StaticMesh {
		return StaticMesh{Object: "stair", Part: i, Mesh: mesh, World: math3d.Mat4Identity(), Material: m}
	}
	return &Scene{
		Meshes: []StaticMesh{
			part(0, quad(math3d.Vec3{X: -4, Z: z}, math3d.Vec3{Z: z}, math3d.Vec3{Z: -z}, math3d.Vec3{X: -4, Z: -z}, up)),
			part(1, quad(math3d.Vec3{Z: z}, math3d.Vec3{Y: 0.5, Z: z}, math3d.Vec3{Y: 0.5, Z: -z}, math3d.Vec3{Z: -z}, left)),
			part(2, quad(math3d.Vec3{Y: 0.5, Z: z}, math3d.Vec3{X: 4, Y: 0.5, Z: z}, math3d.Vec3{X: 4, Y: 0.5, Z: -z}, math3d.Vec3{Y: 0.5, Z: -z}, up)),
		},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: 1, Y: -2, Z: 0.3}, Color: math3d.Vec3One(), Intensity: 3}},
	}
}

// TestRenderCameraMaterialAODarkensInnerCorners is the second acceptance item of #4630. Straight above the stair, the lower tread at distance d from the riser loses the share of its cosine-weighted hemisphere the riser covers within the radius, (acos c - c sqrt(1 - c^2)) / pi for c = d / radius, and every pixel farther than the radius, or on the upper tread, keeps its exact value.
func TestRenderCameraMaterialAODarkensInnerCorners(t *testing.T) {
	const w, h, size = 64, 32, 1.0
	const radius, strength = 0.4, 0.75
	base := math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.4}
	o := CameraRenderOptions{Width: w, Height: h, Samples: 64, DirectOnly: true}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 5}, size/2, float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	plainMat := Material{BaseColor: base, Metallic: 0, Roughness: 1}
	plain := renderProbes(t, stairScene(plainMat), cam, o)
	scale := float32(w) / 2
	xAt := func(px int) float32 { return (float32(px) + 0.5 - scale) / scale * worldHalfWidth(t, cam) }
	dark := plainMat
	dark.AORadius, dark.AOStrength = radius, strength
	occluded := renderProbes(t, stairScene(dark), cam, o)
	checked, untouched := 0, 0
	for px := range w {
		x := xAt(px)
		halfPixel := worldHalfWidth(t, cam) / scale / 2
		if !(x <= halfPixel) || !(x >= -radius-halfPixel) {
			for py := range h {
				if occluded.At(px, py) != plain.At(px, py) {
					t.Fatalf("pixel (%d, %d) at x = %v changed from %v to %v, want it untouched", px, py, x, plain.At(px, py), occluded.At(px, py))
				}
			}
			untouched++
			continue
		}
		if x > -halfPixel {
			continue
		}
		var got, was float64
		for py := range h {
			got += float64(occluded.At(px, py).X)
			was += float64(plain.At(px, py).X)
		}
		c := min(float64(-x)/radius, 1)
		want := 1 - strength*(math.Acos(c)-c*math.Sqrt(1-c*c))/math.Pi
		// The specular share of the white light does not darken with the base color; 1/32 of the reflectance covers it and the noise.
		if ratio := got / was; !(math.Abs(ratio-want) <= 0.035) {
			t.Errorf("x = %.3f: occlusion leaves %.3f of the tread, want %.3f", x, ratio, want)
		}
		checked++
	}
	if checked < 8 || untouched < 16 {
		t.Fatalf("checked %d occluded and %d untouched columns, want more", checked, untouched)
	}

	// Masking toward a color instead of black tints the corner and never the open tread.
	mask := dark
	mask.AOColor = math3d.Vec3{X: 0.1, Y: 0.6, Z: 0.1}
	masked := renderProbes(t, stairScene(mask), cam, o)
	corner := 0
	for px := range w {
		if x := xAt(px); x < 0 && x > -0.06 {
			corner = px
			break
		}
	}
	a, b := plain.At(corner, h/2), masked.At(corner, h/2)
	if !(b.X < 0.9*a.X) || !(relErr(b.Y, a.Y) <= 0.02) {
		t.Errorf("masked corner = %v over %v, want red lost and green kept", b, a)
	}
}

// worldHalfWidth returns half the width orthographic camera cam sees.
func worldHalfWidth(t *testing.T, cam *scene3d.Camera) float32 {
	t.Helper()
	inv, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("camera inverse")
	}
	return inv.TransformPoint(math3d.Vec3{X: 1}).Sub(inv.TransformPoint(math3d.Vec3{})).Len()
}

// probedCorner is cornerScene with a bevelled box, a bevelled glass box and a normal-mapped one, all with occlusion inputs, so probes run at every kind of vertex.
func probedCorner() *Scene {
	s := cornerScene()
	for i := range 2 {
		m := &s.Meshes[i].Material
		m.AORadius, m.AOStrength = 0.4, 0.8
	}
	// A flat tilt of the normal along the tangent.
	tilt := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	tilt.SetNRGBA(0, 0, color.NRGBA{R: 180, G: 128, B: 240, A: 255})
	box := closedBoxMesh(0.25, 0.25, 0.25)
	add := func(name string, x, y, z float32, m Material) {
		m.BevelRadius, m.AORadius, m.AOStrength, m.AOColor = 0.08, 0.3, 1, math3d.Vec3{X: 0.2, Y: 0.1}
		s.Meshes = append(s.Meshes, StaticMesh{Object: name, Mesh: box, World: math3d.Translate(math3d.Vec3{X: x, Y: y, Z: z}).Mul(math3d.RotateY(0.5)), Material: m})
	}
	add("coated", 0.9, 0.25, 0.3, Material{BaseColor: math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.8}, Roughness: 0.4, Clearcoat: 1, ClearcoatRoughness: 0.1})
	add("block", -0.4, 0.85, 0.2, Material{BaseColor: math3d.Vec3One(), Roughness: 0.05, Transmission: 1, IOR: 1.5})
	add("wax", 0.4, 0.25, 1.2, Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.4}, Roughness: 0.6, Subsurface: render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.1}})
	add("bumpy", 0.2, 0.85, 0.2, Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.7, Z: 0.3}, Metallic: 1, Roughness: 0.3, NormalTexture: tilt, NormalScale: 1})
	return s
}

func TestRenderCameraSurfaceProbesAreDeterministic(t *testing.T) {
	o := CameraRenderOptions{Width: 40, Height: 30, Samples: 4, Bounces: 3, Seed: 7, Caustics: &CausticsOptions{Photons: 20000}, TransmissiveShadows: true, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}
	o.Workers = 1
	one := renderProbes(t, probedCorner(), cornerCamera(), o)
	assertAllPixelsFiniteNonNegative(t, one)
	o.Workers = 8
	assertImagesBitIdentical(t, one, renderProbes(t, probedCorner(), cornerCamera(), o))

	o.Samples, o.AdaptiveError = 32, 0.1
	adaptive := renderProbes(t, probedCorner(), cornerCamera(), o)
	o.AdaptiveError, o.SamplePlan = 0, adaptive.SamplePlan
	assertImagesBitIdentical(t, adaptive, renderProbes(t, probedCorner(), cornerCamera(), o))
}

// TestRenderCameraSurfaceProbesOffByDefault checks that spelling out the defaults, or turning either input off by one of its fields, renders the bits of materials that never mention them, and that the default sample counts are the documented ones.
func TestRenderCameraSurfaceProbesOffByDefault(t *testing.T) {
	o := CameraRenderOptions{Width: 40, Height: 30, Samples: 4, Bounces: 2}
	with := func(edit func(*Material)) *CameraImage {
		s := cornerScene()
		for i := range s.Meshes {
			edit(&s.Meshes[i].Material)
		}
		return renderProbes(t, s, cornerCamera(), o)
	}
	plain := with(func(*Material) {})
	assertImagesBitIdentical(t, plain, with(func(m *Material) {
		m.BevelRadius, m.BevelSamples = 0, DefaultBevelSamples
		m.AORadius, m.AOStrength, m.AOSamples, m.AOColor = 0, 0, DefaultMaterialAOSamples, math3d.Vec3{}
	}))
	assertImagesBitIdentical(t, plain, with(func(m *Material) { m.AOStrength, m.AOColor = 1, math3d.Vec3One() }))
	assertImagesBitIdentical(t, plain, with(func(m *Material) { m.AORadius = 1 }))

	implicit := with(func(m *Material) { m.BevelRadius, m.AORadius, m.AOStrength = 0.1, 0.5, 1 })
	assertImagesBitIdentical(t, implicit, with(func(m *Material) {
		m.BevelRadius, m.BevelSamples = 0.1, DefaultBevelSamples
		m.AORadius, m.AOStrength, m.AOSamples = 0.5, 1, DefaultMaterialAOSamples
	}))
	if slices.Equal(plain.Pix, implicit.Pix) {
		t.Fatal("the inputs changed nothing when on")
	}
}

func TestRenderCameraRefusesInvalidSurfaceProbes(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for name, tc := range map[string]struct {
		m    Material
		want string
	}{
		"negative bevel":       {Material{BevelRadius: -0.1}, "bevel radius"},
		"NaN bevel":            {Material{BevelRadius: nan}, "bevel radius"},
		"negative samples":     {Material{BevelSamples: -1}, "bevel samples"},
		"too many samples":     {Material{BevelSamples: MaxBevelSamples + 1}, "bevel samples"},
		"infinite AO radius":   {Material{AORadius: inf}, "ambient occlusion radius"},
		"AO strength over 1":   {Material{AOStrength: 1.1}, "ambient occlusion strength"},
		"NaN AO strength":      {Material{AOStrength: nan}, "ambient occlusion strength"},
		"too many AO samples":  {Material{AOSamples: MaxMaterialAOSamples + 1}, "ambient occlusion samples"},
		"negative AO color":    {Material{AOColor: math3d.Vec3{Y: -1}}, "ambient occlusion color"},
		"negative AO samples":  {Material{AOSamples: -1}, "ambient occlusion samples"},
		"negative AO radius":   {Material{AORadius: -1}, "ambient occlusion radius"},
		"infinite bevel":       {Material{BevelRadius: inf}, "bevel radius"},
		"infinite AO color":    {Material{AOColor: math3d.Vec3{Z: inf}}, "ambient occlusion color"},
		"negative AO strength": {Material{AOStrength: -0.5}, "ambient occlusion strength"},
	} {
		scene := &Scene{Meshes: []StaticMesh{{Object: "panel", Part: 2, Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: tc.m}}}
		_, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1})
		if err == nil || !strings.HasPrefix(err.Error(), `lightbake: object "panel" part 2: `+tc.want) {
			t.Errorf("%s: err = %v, want one about the %s", name, err, tc.want)
		}
	}
}

// TestRenderCameraBevelConservesEnergy puts a white metal box, bevelled over most of its faces, in a uniform white sky: a bevelled normal may lose the light it would reflect below the face, as any interpolated normal does, but must never add any, and a rough enough radius must not leave black pixels.
func TestRenderCameraBevelConservesEnergy(t *testing.T) {
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "box", Mesh: closedBoxMesh(0.5, 0.5, 0.5), World: math3d.RotateY(0.6).Mul(math3d.RotateX(0.4)), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.2, BevelRadius: 0.3}}},
		Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
	}
	img := renderProbes(t, scene, frontCamera(), CameraRenderOptions{Width: 24, Height: 24, Samples: 64, Bounces: 4})
	for i, c := range img.Pix {
		if !(c.X > 0.6 && c.X < 1.02) {
			t.Fatalf("pixel (%d, %d) = %v, want a white furnace's 1, less what the face hides", i%24, i/24, c)
		}
	}
}

// TestCameraGPUSurfaceProbes checks that every GPU mode renders bevels and occlusion inputs as the CPU does: the probes run on the host or through the shared visibility queries, and the GPU lighting pass receives the normal and base color they produce.
func TestCameraGPUSurfaceProbes(t *testing.T) {
	hw := openTestGPU(t)
	o := CameraRenderOptions{Width: 40, Height: 30, Samples: 4, Bounces: 2}
	cpu := renderProbes(t, probedCorner(), cornerCamera(), o)
	o.Hardware = hw
	for _, mode := range []struct {
		name             string
		shadows, shading bool
	}{{"trace", false, false}, {"shadows", true, false}, {"shading", true, true}} {
		t.Run(mode.name, func(t *testing.T) {
			o := o
			o.HardwareShadows, o.HardwareShading = mode.shadows, mode.shading
			img := renderProbes(t, probedCorner(), cornerCamera(), o)
			var total, delta float32
			for i, c := range cpu.Pix {
				total += c.Len()
				delta += c.Sub(img.Pix[i]).Len()
			}
			if !(total > 0 && delta < 0.005*total) {
				t.Fatalf("radiance difference %v over %v", delta, total)
			}
			if mode.shading && img.HardwareLightSamples == 0 {
				t.Fatal("the GPU lighting pass did not run")
			}
		})
	}
}

// TestRayQuerySurfaceProbes checks that rendering through gpu.RayQuery, on a software device here, keeps bevels and occlusion inputs: occlusion rays go through the device and bevel probes stay on the host.
func TestRayQuerySurfaceProbes(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 1}
	cpu := renderProbes(t, probedCorner(), cornerCamera(), o)
	o.GPUDevice, o.GPUWaiter = sr.Device(), sr
	img := renderProbes(t, probedCorner(), cornerCamera(), o)
	if img.HardwareReadbacks == 0 {
		t.Fatal("the render did not use the device")
	}
	var total, delta float32
	for i, c := range cpu.Pix {
		total += c.Len()
		delta += c.Sub(img.Pix[i]).Len()
	}
	if !(total > 0 && delta < 0.01*total) {
		t.Fatalf("radiance difference %v over %v", delta, total)
	}
}

// TestSurfaceProbesReachCausticPhotons checks the photons a mirror box throws on the floor beside it: the occlusion input, which sees that floor from the box's side, dims them, and a bevel spreads them without adding any energy.
func TestSurfaceProbesReachCausticPhotons(t *testing.T) {
	const size = 40
	beside := func(m Material) (pixels []math3d.Vec3, sum float32) {
		m.BaseColor, m.Metallic, m.Roughness = math3d.Vec3One(), 1, 0.05
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "box", Mesh: closedBoxMesh(0.25, 0.25, 0.25), World: math3d.Translate(math3d.Vec3{Y: 0.25}), Material: m},
				{Object: "floor", Mesh: cameraQuad(3), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -1, Y: -1}, Color: math3d.Vec3One(), Intensity: 3}},
		}
		img := renderProbes(t, scene, topDownFloorCamera(5, 1), CameraRenderOptions{Width: size, Height: size, Samples: 4, DirectOnly: true, Caustics: &CausticsOptions{Photons: 20000}})
		for y := range size {
			for x := size * 7 / 10; x < size; x++ {
				pixels = append(pixels, img.At(x, y))
				sum += img.At(x, y).X
			}
		}
		return pixels, sum
	}
	plain, total := beside(Material{})
	if _, dimmed := beside(Material{AORadius: 1, AOStrength: 1}); !(dimmed < 0.97*total) {
		t.Errorf("occluded mirror leaves %v on the floor of %v, want less", dimmed, total)
	}
	spread, bevelled := beside(Material{BevelRadius: 0.1})
	if slices.Equal(spread, plain) || !(bevelled < 1.02*total) {
		t.Errorf("bevelled mirror leaves %v on the floor of %v, want a different pattern and no added energy", bevelled, total)
	}
}

// TestBevelRoundsRandomWalkExits checks that light leaving a random subsurface walk near an edge leaves by the bevelled normal, while an exit out of the bevel's reach keeps its smooth normal and every exit keeps the smooth one for matching caustic photons.
func TestBevelRoundsRandomWalkExits(t *testing.T) {
	const half, radius = 0.5, 0.1
	mat := Material{BaseColor: math3d.Vec3One(), Roughness: 1, BevelRadius: radius, BevelSamples: 16, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.05}}
	rt := probeTracer(t, StaticMesh{Object: "wax", Mesh: closedBoxMesh(half, half, half), World: math3d.Mat4Identity(), Material: mat})
	hit, ok := rt.bvh.Intersect(Ray{Origin: math3d.Vec3{X: half - radius, Z: 3}, Dir: math3d.Vec3{Z: -1}}, 0, 10)
	if !ok {
		t.Fatal("the ray misses")
	}
	sp := shadingPoint{n: hit.Normal, base: math3d.Vec3One(), subsurface: mat.Subsurface, thicknessScale: 1}
	rng := newTexelRNG(1, 2, 3, 4)
	rounded, flat := 0, 0
	for range 2000 {
		exit := rt.walkSubsurface(&hit, &rt.materials[0], &sp, hit.Normal, hit.Normal, hit.FaceNormal, rng.float32(), rng.float32(), &rng)
		if !exit.ok {
			continue
		}
		if !(exit.geomN.Dot(exit.fn) >= 1-1e-5) {
			t.Fatalf("exit at %v matches photons by %v, want its face's %v", exit.pos, exit.geomN, exit.fn)
		}
		// The two larger coordinates of a point on the box say how far the nearest edge is.
		c := []float64{math.Abs(float64(exit.pos.X)), math.Abs(float64(exit.pos.Y)), math.Abs(float64(exit.pos.Z))}
		if slices.ContainsFunc(c, math.IsNaN) {
			t.Fatalf("exit at %v has a NaN coordinate", exit.pos)
		}
		slices.Sort(c)
		switch edge := half - c[1]; {
		case edge > radius+1e-4:
			if exit.n != exit.geomN {
				t.Fatalf("exit %v from an edge leaves by %v, want %v", edge, exit.n, exit.geomN)
			}
			flat++
		case edge < radius/4:
			if exit.n.Dot(exit.fn) < 0.98 {
				rounded++
			}
		}
	}
	if rounded < 50 || flat < 50 {
		t.Fatalf("%d rounded and %d flat exits, want plenty of both", rounded, flat)
	}
}

// TestShadowTransmittanceTakesOcclusionTint checks that a straight shadow ray through a glass pane is tinted where a wall stands next to the pane and is not where nothing is near.
func TestShadowTransmittanceTakesOcclusionTint(t *testing.T) {
	glass := Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, DoubleSided: true}
	tinted := glass
	tinted.AORadius, tinted.AOStrength, tinted.AOSamples, tinted.AOColor = 0.5, 1, 64, math3d.Vec3{Y: 1}
	wall := StaticMesh{Object: "wall", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{X: 1}).Mul(math3d.RotateY(math.Pi / 2)), Material: Material{BaseColor: math3d.Vec3One(), DoubleSided: true}}
	through := func(m Material, x float32) math3d.Vec3 {
		rt := probeTracer(t, StaticMesh{Object: "pane", Mesh: cameraQuad(2), World: math3d.Mat4Identity(), Material: m}, wall)
		rt.hasTransmissive = true
		return rt.shadowTransmittance(Ray{Origin: math3d.Vec3{X: x, Y: 0.1, Z: 1}, Dir: math3d.Vec3{Z: -1}}, shadowTMin, 2, false, -1)
	}
	if a, b := through(glass, 0.2), through(tinted, 0.2); a != b || !(a.X > 0.9) {
		t.Errorf("transmittance away from the wall = %v, want the clear pane's %v", b, a)
	}
	a, b := through(glass, 0.98), through(tinted, 0.98)
	if !(b.X < 0.7*a.X && b.X > 0.3*a.X) || !(relErr(b.Y, a.Y) <= 1e-4) {
		t.Errorf("transmittance next to the wall = %v over %v, want about half the red and blue and all the green", b, a)
	}
}
