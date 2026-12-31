package lightbake

import (
	"image"
	"image/color"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// heightImage returns a 16-bit w by h height map of at, which returns heights from 0 to 1 with row 0 at V = 0.
func heightImage(w, h int, at func(x, y int) float64) *image.Gray16 {
	img := image.NewGray16(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetGray16(x, y, color.Gray16{Y: uint16(math.Round(at(x, y) * 65535))})
		}
	}
	return img
}

// checkerImage is an n by n checker with raised corners.
func checkerImage(n int) *image.Gray16 {
	return heightImage(n, n, func(x, y int) float64 { return float64(1 - (x+y)%2) })
}

// lumpyImage is a smooth map that repeats without a seam.
func lumpyImage() *image.Gray16 {
	return heightImage(32, 32, func(x, y int) float64 {
		return 0.5 + 0.25*math.Sin(2*math.Pi*float64(x)/32) + 0.25*math.Cos(4*math.Pi*float64(y)/32)
	})
}

// texelSampler reads a map unfiltered and clamped, so each texel is a flat cell.
var texelSampler = &render3d.SamplerOptions{MagFilter: gpu.FilterNearest, AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge}

// displacedMaterial is a grey material displaced by img at scale, black staying in place.
func displacedMaterial(img image.Image, scale float32) Material {
	return Material{BaseColor: math3d.Vec3One(), Roughness: 1, DisplacementTexture: img, Displacement: render3d.DisplacementFeature{Scale: scale}}
}

// displaceMesh dices and displaces sm alone, seen by cam at 160 by 120.
func displaceMesh(t *testing.T, sm StaticMesh, cam *scene3d.Camera, opts DisplacementOptions) (render3d.Mesh, DisplacementStats) {
	t.Helper()
	out, stats, err := displaceScene(&Scene{Meshes: []StaticMesh{sm}}, cam, nil, 160, 120, &opts)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Meshes[0].Mesh
	if stats.Triangles != len(m.Indices)/3 {
		t.Fatalf("stats report %d triangles for a mesh of %d", stats.Triangles, len(m.Indices)/3)
	}
	return m, stats
}

// openEdges counts the edges of m, matched by exact position, that are not shared by exactly two triangles running opposite ways: 0 for a closed surface without cracks.
func openEdges(m *render3d.Mesh) int {
	type edge [2]math3d.Vec3
	uses := make(map[edge]int)
	for i := 0; i < len(m.Indices); i += 3 {
		for k := range 3 {
			uses[edge{m.Positions[m.Indices[i+k]], m.Positions[m.Indices[i+(k+1)%3]]}]++
		}
	}
	open := 0
	for e, n := range uses {
		if n != 1 || uses[edge{e[1], e[0]}] != 1 {
			open++
		}
	}
	return open
}

// TestDisplacedPlaneMatchesHeightMap checks a plane displaced by a checker height map: every vertex has the height of the map at its UV, and the surface between vertices has the height of its cell wherever it is further than the dicing length from a cell's border.
func TestDisplacedPlaneMatchesHeightMap(t *testing.T) {
	const cells, scale, mid, edge = 8, 0.3, 0.25, 1.0 / 32
	mat := displacedMaterial(checkerImage(cells), scale)
	mat.Displacement.Midlevel = mid
	mat.Samplers.Displacement = texelSampler
	m, stats := displaceMesh(t, StaticMesh{Mesh: cameraQuad(1), Material: mat}, frontCamera(), DisplacementOptions{EdgeLength: edge})
	height := func(u, v float32) float32 {
		x, y := min(int(u*cells), cells-1), min(int(v*cells), cells-1)
		return (float32(1-(x+y)%2) - mid) * scale
	}
	for i, p := range m.Positions {
		uv := m.UVs[i]
		if want := height(uv.X, uv.Y); !(absDiff32(p.Z, want) <= 1e-6) || !(absDiff32(p.X, 2*uv.X-1) <= 1e-6) || !(absDiff32(p.Y, 2*uv.Y-1) <= 1e-6) {
			t.Fatalf("vertex %d at UV %v is at %v, want height %v", i, uv, p, want)
		}
	}
	if stats.Meshes != 1 || stats.SourceTriangles != 2 || stats.BudgetLimited || !(stats.LongestEdge <= edge && stats.LongestEdge > edge/2) {
		t.Fatalf("stats = %+v, want one mesh diced from 2 triangles to edges of at most %v", stats, edge)
	}
	bvh, err := NewBVH(m.Positions, m.Indices)
	if err != nil {
		t.Fatal(err)
	}
	inside := 0
	rng := newTexelRNG(1, 2, 3, 4)
	for range 2000 {
		u, v := rng.float32(), rng.float32()
		border := func(c float32) float32 {
			return absDiff32(c*cells, float32(math.Round(float64(c*cells)))) * 2 / cells
		}
		if border(u) < edge || border(v) < edge {
			continue
		}
		inside++
		hit, ok := bvh.Intersect(Ray{Origin: math3d.Vec3{X: 2*u - 1, Y: 2*v - 1, Z: 5}, Dir: math3d.Vec3{Z: -1}}, 0, 10)
		if want := height(u, v); !ok || !(absDiff32(hit.Pos.Z, want) <= 1e-5) {
			t.Fatalf("surface at UV (%v, %v) is at %v (hit %v), want %v", u, v, hit.Pos.Z, ok, want)
		}
	}
	if inside < 500 {
		t.Fatalf("only %d samples fell inside a cell", inside)
	}
}

func absDiff32(a, b float32) float32 { return float32(math.Abs(float64(a - b))) }

// TestRenderCameraDisplacedCheckerShadowsItself lights a 3 by 3 checker, raised at its corners and center, by a sun at 45 degrees along +X and looks straight down: the raised center throws a shadow as long as it is high across the low cell beside it, and the rest is lit as the flat plane is.
func TestRenderCameraDisplacedCheckerShadowsItself(t *testing.T) {
	const height, w = 0.5, 60
	mat := displacedMaterial(checkerImage(3), height)
	mat.Samplers.Displacement = texelSampler
	flat := mat
	flat.DisplacementTexture = nil
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3, 1, 0.1, 100)
	render := func(mat Material) func(x float32) float32 {
		t.Helper()
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(1.5), Material: mat}},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: 1, Z: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 3}},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: w, Height: w, Samples: 4, DirectOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		return func(x float32) float32 { return img.At(int((x+1.5)/3*w), w/2).X }
	}
	relief, plane := render(mat), render(flat)
	lit := plane(0)
	if !(lit > 0.1) {
		t.Fatalf("flat plane radiance %v, want it lit", lit)
	}
	for _, x := range []float32{-1.2, -0.8, -0.2, 0.2, 1.2, 1.4} {
		if got := relief(x); !(relErr(got, lit) <= 1e-3) {
			t.Errorf("x = %v: radiance %v, want the unshadowed %v", x, got, lit)
		}
	}
	for _, x := range []float32{0.6, 0.75, 0.9} {
		if got := relief(x); got != 0 {
			t.Errorf("x = %v: radiance %v, want the raised cell's shadow", x, got)
		}
		if got := plane(x); !(relErr(got, lit) <= 1e-3) {
			t.Errorf("x = %v: flat plane radiance %v, want %v", x, got, lit)
		}
	}
}

// TestRenderCameraDisplacedSilhouette looks along a plane whose map raises two blocks: the blocks stand out against the sky as high as the map says, where the flat plane has no silhouette at all.
func TestRenderCameraDisplacedSilhouette(t *testing.T) {
	const height, w = 0.5, 50
	blocks := heightImage(5, 3, func(x, y int) float64 {
		if y == 1 && x%2 == 1 {
			return 1
		}
		return 0
	})
	mat := displacedMaterial(blocks, height)
	mat.Samplers.Displacement = texelSampler
	mat.Unlit, mat.DoubleSided = true, true
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: -5}, 5, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: 1})
	covered := func(mat Material) func(x, z float32) bool {
		t.Helper()
		scene := &Scene{Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(2.5), Material: mat}}}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: w, Height: w, Samples: 1})
		if err != nil {
			t.Fatal(err)
		}
		return func(x, z float32) bool { return img.At(int((x+2.5)/5*w), int((2.5-z)/5*w)).X > 0.5 }
	}
	relief := covered(mat)
	mat.DisplacementTexture = nil
	plane := covered(mat)
	for x := float32(-2); x <= 2; x++ {
		block := x == -1 || x == 1
		for _, z := range []float32{0.15, 0.35} {
			if got := relief(x, z); got != block {
				t.Errorf("relief covers (%v, %v) = %v, want %v", x, z, got, block)
			}
			if plane(x, z) {
				t.Errorf("flat plane covers (%v, %v)", x, z)
			}
		}
		if relief(x, 0.7) {
			t.Errorf("relief covers (%v, 0.7), above the map's height", x)
		}
	}
}

// TestAdaptiveDicingFollowsTheView dices a floor receding from the camera: seen face on, its edges measure about the same number of pixels near and far although their world lengths differ many times over, edges across the view measure that on screen too, and the floor beside the view is coarser.
func TestAdaptiveDicingFollowsTheView(t *testing.T) {
	const target, h = 6, 120
	fov := math3d.DegToRad(50)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1}, fov, 4.0/3, 0.1, 100)
	cam.LookAt(math3d.Vec3{Y: 10}, math3d.Vec3{Z: 1})
	m, stats := displaceMesh(t, StaticMesh{Mesh: cameraQuad(30), Material: displacedMaterial(lumpyImage(), 1e-5)}, cam, DisplacementOptions{PixelEdge: target})
	if stats.BudgetLimited || !(stats.LongestEdge <= target) || !(stats.LongestEdge >= target/2) {
		t.Fatalf("stats = %+v, want edges just under %v pixels", stats, target)
	}
	pixelAtUnitDepth := 2 * math.Tan(float64(fov)/2) / h
	vp := cam.ViewProj()
	screen := func(p math3d.Vec3) math3d.Vec2 {
		q := vp.TransformPoint(p)
		return math3d.Vec2{X: q.X * h * 2 / 3, Y: q.Y * h / 2}
	}
	inView := func(p math3d.Vec3) bool {
		if p.Y < 0.2 {
			return false
		}
		q := vp.TransformPoint(p)
		return absDiff32(q.X, 0) < 1 && absDiff32(q.Y, 0) < 1
	}
	type band struct{ faceOn, across, world, n, nAcross float64 }
	bands := make([]band, 3) // depth 2..4, 4..8 and 8..16
	var beside, besideN float64
	for i := 0; i < len(m.Indices); i += 3 {
		for k := range 3 {
			a, b := m.Positions[m.Indices[i+k]], m.Positions[m.Indices[i+(k+1)%3]]
			c := a.Add(b).Scale(0.5)
			world := float64(b.Sub(a).Len())
			pixels := world / (float64(c.Y) * pixelAtUnitDepth)
			j := int(math.Floor(math.Log2(float64(c.Y)))) - 1
			if j < 0 || j >= len(bands) {
				continue
			}
			if !inView(a) || !inView(b) {
				if q := vp.TransformPoint(c); absDiff32(q.X, 0) > 2.5 {
					beside += pixels
					besideN++
				}
				continue
			}
			if !(pixels <= target*1.1) {
				t.Fatalf("edge %v-%v measures %.2f pixels face on, over the %v asked for", a, b, pixels, target)
			}
			bd := &bands[j]
			bd.faceOn, bd.world, bd.n = bd.faceOn+pixels, bd.world+world, bd.n+1
			if absDiff32(a.Y, b.Y) < 0.01*absDiff32(a.X, b.X) {
				bd.across += float64(screen(b).Sub(screen(a)).Len())
				bd.nAcross++
			}
		}
	}
	lo, hi := math.Inf(1), 0.0
	for j, b := range bands {
		if !(b.n >= 100) || !(b.nAcross >= 20) {
			t.Fatalf("band %d has %v edges, %v across the view", j, b.n, b.nAcross)
		}
		mean, across := b.faceOn/b.n, b.across/b.nAcross
		t.Logf("band %d: %.0f edges, face-on mean %.2f px, across-view mean %.2f px, world mean %.4f", j, b.n, mean, across, b.world/b.n)
		if !(across >= target/2.5) || !(across <= target*1.1) {
			t.Errorf("band %d: edges across the view measure %.2f pixels on screen, want about %v", j, across, target)
		}
		lo, hi = min(lo, mean), max(hi, mean)
	}
	if !(hi <= 1.3*lo) {
		t.Errorf("mean edge length varies from %.2f to %.2f pixels with depth, want it roughly constant", lo, hi)
	}
	if near, far := bands[0].world/bands[0].n, bands[2].world/bands[2].n; !(far >= 3*near) {
		t.Errorf("world edge length grows only from %v to %v, want it to follow the depth", near, far)
	}
	if !(besideN >= 20) || !(beside/besideN >= 1.7*hi) {
		t.Errorf("edges beside the view measure %.2f pixels (%v of them), want them clearly coarser than the %.2f in view", beside/besideN, besideN, hi)
	}
}

// TestDicingLeavesNoCracks displaces a box, whose faces have their own normals and UVs, diced uniformly, adaptively from close by, under a tight budget and after subdivision: every edge stays shared by two triangles at exactly the same positions.
func TestDicingLeavesNoCracks(t *testing.T) {
	box, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	flat := box
	flat.Normals = nil
	near := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.8, Y: 0.7, Z: 0.9}, math3d.DegToRad(60), 4.0/3, 0.05, 100)
	near.LookAt(math3d.Vec3{X: 0.5, Y: 0.4, Z: 0.5}, math3d.Vec3Up())
	for _, tc := range []struct {
		name string
		mesh render3d.Mesh
		opts DisplacementOptions
	}{
		{"uniform", box, DisplacementOptions{EdgeLength: 0.07}},
		{"adaptive", box, DisplacementOptions{PixelEdge: 10}},
		{"budget", box, DisplacementOptions{PixelEdge: 2, MaxTriangles: 3000}},
		{"subdivided", box, DisplacementOptions{PixelEdge: 10, SubdivisionLevels: 2}},
		{"no normals", flat, DisplacementOptions{PixelEdge: 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, stats := displaceMesh(t, StaticMesh{Mesh: tc.mesh, Material: displacedMaterial(lumpyImage(), 0.15)}, near, tc.opts)
			if stats.Triangles < 500 {
				t.Fatalf("only %d triangles", stats.Triangles)
			}
			if n := openEdges(&m); n != 0 {
				t.Fatalf("%d of %d triangles' edges are open", n, stats.Triangles)
			}
			for i, n := range m.Normals {
				if !(absDiff32(n.Len(), 1) <= 1e-4) {
					t.Fatalf("normal %d = %v is not unit length", i, n)
				}
			}
		})
	}
}

// TestDicingBudget checks that the triangle count never exceeds the budget, that most of it is used and that the stats say so.
func TestDicingBudget(t *testing.T) {
	sm := StaticMesh{Mesh: cameraQuad(1), Material: displacedMaterial(lumpyImage(), 0.1)}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: -2, Z: 1}, math3d.DegToRad(50), 4.0/3, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: 1})
	_, free := displaceMesh(t, sm, cam, DisplacementOptions{PixelEdge: 2})
	if free.BudgetLimited || free.MaxTriangles != DefaultDisplacedTriangles {
		t.Fatalf("stats = %+v, want an unlimited default budget", free)
	}
	for _, budget := range []int{1, 2, 3, 100, 1234, free.Triangles - 1} {
		_, stats := displaceMesh(t, sm, cam, DisplacementOptions{PixelEdge: 2, MaxTriangles: budget})
		if !stats.BudgetLimited || stats.MaxTriangles != budget || stats.Triangles > max(budget, 2) || !(stats.LongestEdge > 2) {
			t.Errorf("budget %d: stats = %+v", budget, stats)
		}
		if budget >= 100 && stats.Triangles < budget*9/10 {
			t.Errorf("budget %d: only %d triangles", budget, stats.Triangles)
		}
	}
	if _, stats := displaceMesh(t, sm, cam, DisplacementOptions{PixelEdge: 2, MaxTriangles: free.Triangles}); stats != (DisplacementStats{Meshes: 1, SourceTriangles: 2, Triangles: free.Triangles, MaxTriangles: free.Triangles, LongestEdge: free.LongestEdge}) {
		t.Errorf("a budget that just fits: stats = %+v, want %+v", stats, free)
	}
	// A budget that runs out leaves a coarse mesh no coarser than it must for a mesh that is nearly fine enough already.
	fine, _ := displaceMesh(t, sm, cam, DisplacementOptions{EdgeLength: 0.05})
	opts := &DisplacementOptions{EdgeLength: 0.04, MaxTriangles: len(fine.Indices)/3 + 1000}
	far := sm
	far.World = math3d.Translate(math3d.Vec3{X: 5})
	refined := sm
	refined.Mesh = fine
	both, stats, err := displaceScene(&Scene{Meshes: []StaticMesh{refined, far}}, cam, nil, 160, 120, opts)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(both.Meshes[1].Mesh.Indices) / 3; !stats.BudgetLimited || n < 400 {
		t.Errorf("the coarse mesh got %d triangles of a budget with room for 1000: %+v", n, stats)
	}
	// Subdivision is held to the budget too.
	if _, stats := displaceMesh(t, sm, cam, DisplacementOptions{EdgeLength: 10, SubdivisionLevels: 3, MaxTriangles: 40}); !stats.BudgetLimited || stats.Triangles != 32 {
		t.Errorf("subdivision over budget: stats = %+v, want 2 levels, 32 triangles", stats)
	}
}

// TestDisplacementSubdividesControlMesh checks that Loop subdivision rounds the control mesh before it is displaced: a box's surface moves to nearly the same distance from its center everywhere.
func TestDisplacementSubdividesControlMesh(t *testing.T) {
	box, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	spread := func(levels int) float32 {
		m, _ := displaceMesh(t, StaticMesh{Mesh: box, Material: displacedMaterial(heightImage(1, 1, func(int, int) float64 { return 1 }), 0.001)}, frontCamera(), DisplacementOptions{EdgeLength: 0.1, SubdivisionLevels: levels})
		lo, hi := float32(math.Inf(1)), float32(0)
		for _, p := range m.Positions {
			lo, hi = min(lo, p.Len()), max(hi, p.Len())
		}
		return hi / lo
	}
	if cube, smooth := spread(0), spread(3); !(cube >= 1.7) || !(smooth <= 1.35) {
		t.Fatalf("furthest over nearest distance is %v for the box and %v subdivided, want about 1.73 and well under it", cube, smooth)
	}
}

// TestDisplacementRecomputesNormals displaces a plane by a ramp, whose surface has one known normal, with the winding and normals a mirroring skin leaves and without normals too.
func TestDisplacementRecomputesNormals(t *testing.T) {
	ramp := heightImage(256, 1, func(x, _ int) float64 { return (float64(x) + 0.5) / 256 })
	mat := displacedMaterial(ramp, 1)
	mat.Samplers.Displacement = &render3d.SamplerOptions{MagFilter: gpu.FilterLinear, AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge}
	quad := cameraQuad(1)
	quad.Tangents = slices.Repeat([]math3d.Vec4{{X: 1, W: 1}}, 4)
	reversed := quad
	reversed.Indices = []uint32{0, 2, 1, 0, 3, 2}
	flat, flatReversed := quad, reversed
	flat.Normals, flatReversed.Normals = nil, nil
	want := math3d.Vec3{X: -0.5, Z: 1}.Norm()
	for name, sm := range map[string]StaticMesh{
		"smooth":                 {Mesh: quad},
		"no normals":             {Mesh: flat},
		"mirrored by skin":       {Mesh: reversed, skinMirrored: true},
		"mirrored, no normals":   {Mesh: flatReversed, skinMirrored: true},
		"mirrored by world":      {Mesh: quad, World: math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})},
		"scaled by world matrix": {Mesh: quad, World: math3d.Scale(math3d.Vec3{X: 3, Y: 3, Z: 3})},
	} {
		t.Run(name, func(t *testing.T) {
			sm.Material = mat
			m, _ := displaceMesh(t, sm, frontCamera(), DisplacementOptions{EdgeLength: 0.1})
			checked := 0
			for i, p := range m.Positions {
				if absDiff32(p.X, 0) > 0.9 {
					continue // The clamped map is flat for half a texel at the border, which tilts the triangles there.
				}
				checked++
				if h := (p.X + 1) / 2; !(absDiff32(p.Z, h) <= 1e-4) {
					t.Fatalf("vertex %v is off the ramp's height %v", p, h)
				}
				if !(m.Normals[i].Sub(want).Len() <= 2e-3) {
					t.Fatalf("normal at %v = %v, want %v", p, m.Normals[i], want)
				}
				if tan := m.Tangents[i].XYZ(); !(absDiff32(tan.Dot(want), 0) <= 2e-3) || !(tan.X >= 0.8) {
					t.Fatalf("tangent at %v = %v, want it along +X in the ramp", p, tan)
				}
			}
			if checked < 100 {
				t.Fatalf("checked only %d vertices", checked)
			}
		})
	}
}

// TestDisplacementKeepsSixteenBits checks that heights less than an 8-bit step apart stay apart.
func TestDisplacementKeepsSixteenBits(t *testing.T) {
	src := image.NewGray16(image.Rect(0, 0, 4, 1))
	want := []float32{32768. / 65535, 32769. / 65535, 32800. / 65535, 1}
	for x, v := range []uint16{32768, 32769, 32800, 65535} {
		src.SetGray16(x, 0, color.Gray16{Y: v})
	}
	deep := image.NewNRGBA64(src.Bounds())
	for x := range 4 {
		v := src.Gray16At(x, 0).Y
		deep.SetNRGBA64(x, 0, color.NRGBA64{R: v, G: 1, B: 2, A: 0x8000})
	}
	for _, img := range []image.Image{src, deep} {
		tex := decodeLinearTexture(img)
		for x := range 4 {
			if got := tex.pix[x].X; got != want[x] {
				t.Errorf("%T texel %d = %v, want %v", img, x, got, want[x])
			}
		}
	}
	shallow := image.NewGray(image.Rect(0, 0, 2, 1))
	shallow.SetGray(1, 0, color.Gray{Y: 51})
	if tex := decodeLinearTexture(shallow); tex.pix[0].X != 0 || tex.pix[1].X != 0.2 {
		t.Errorf("8-bit texels = %v, want 0 and 0.2", tex.pix)
	}
}

// TestVectorDisplacement moves a plane by constant vector maps along its tangent, bitangent and normal, with the signs a normal map read at mirrored UVs has.
func TestVectorDisplacement(t *testing.T) {
	quad := cameraQuad(1)
	quad.Tangents = slices.Repeat([]math3d.Vec4{{X: 1, W: 1}}, 4)
	left := quad
	left.Tangents = slices.Repeat([]math3d.Vec4{{X: 1, W: -1}}, 4)
	one := func(c color.NRGBA64) image.Image {
		img := image.NewNRGBA64(image.Rect(0, 0, 1, 1))
		img.SetNRGBA64(0, 0, c)
		return img
	}
	red, green, blue := one(color.NRGBA64{R: 65535, A: 65535}), one(color.NRGBA64{G: 65535, A: 65535}), one(color.NRGBA64{B: 65535, A: 65535})
	for _, tc := range []struct {
		name string
		mesh render3d.Mesh
		img  image.Image
		uv   render3d.UVTransform
		want math3d.Vec3
	}{
		{"tangent", quad, red, render3d.UVTransform{}, math3d.Vec3{X: 0.2}},
		{"bitangent", quad, green, render3d.UVTransform{}, math3d.Vec3{Y: 0.2}},
		{"normal", quad, blue, render3d.UVTransform{}, math3d.Vec3{Z: 0.2}},
		{"left-handed bitangent", left, green, render3d.UVTransform{}, math3d.Vec3{Y: -0.2}},
		{"mirrored U tangent", quad, red, render3d.UVTransform{Scale: [2]float32{-1, 1}}, math3d.Vec3{X: -0.2}},
		{"mirrored U bitangent", quad, green, render3d.UVTransform{Scale: [2]float32{-1, 1}}, math3d.Vec3{Y: 0.2}},
		{"mirrored V bitangent", quad, green, render3d.UVTransform{Scale: [2]float32{1, -1}}, math3d.Vec3{Y: -0.2}},
	} {
		mat := displacedMaterial(tc.img, 0.2)
		mat.Displacement.Vector, mat.UVTransform = true, tc.uv
		m, _ := displaceMesh(t, StaticMesh{Mesh: tc.mesh, Material: mat}, frontCamera(), DisplacementOptions{EdgeLength: 0.5})
		for i, p := range m.Positions {
			from := math3d.Vec3{X: 2*m.UVs[i].X - 1, Y: 2*m.UVs[i].Y - 1}
			if !(p.Sub(from).Sub(tc.want).Len() <= 1e-5) {
				t.Errorf("%s: vertex moved by %v, want %v", tc.name, p.Sub(from), tc.want)
				break
			}
		}
	}
}

// TestSubdividedDisplacementKeepsHandedness moves a plane, subdivided first, along the bitangent of the glTF tangents scenemodel gives it, with either winding: subdivision must not turn the green axis of vector and normal maps around.
func TestSubdividedDisplacementKeepsHandedness(t *testing.T) {
	green := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	green.SetNRGBA(0, 0, color.NRGBA{G: 255, A: 255})
	for _, mirrored := range []bool{false, true} {
		quad := cameraQuad(1)
		if err := quad.GenerateMikkTSpaceTangents(); err != nil {
			t.Fatal(err)
		}
		if mirrored {
			quad.Indices = []uint32{0, 2, 1, 0, 3, 2}
		}
		mat := displacedMaterial(green, 0.2)
		mat.Displacement.Vector = true
		center := func(levels int) (math3d.Vec3, float32) {
			m, _ := displaceMesh(t, StaticMesh{Mesh: quad, Material: mat, skinMirrored: mirrored}, frontCamera(), DisplacementOptions{EdgeLength: 0.5, SubdivisionLevels: levels})
			var sum math3d.Vec3
			for _, p := range m.Positions {
				sum = sum.Add(p)
			}
			return sum.Scale(1 / float32(len(m.Positions))), m.Tangents[0].W
		}
		plain, w := center(0)
		if !(absDiff32(plain.Y, 0) >= 0.15) {
			t.Fatalf("mirrored %v: the plane moved to %v, want 0.2 along Y", mirrored, plain)
		}
		smooth, smoothW := center(2)
		if !(smooth.Sub(plain).Len() <= 0.05) || smoothW != w {
			t.Errorf("mirrored %v: the subdivided plane moved to %v with handedness %v, want %v with %v", mirrored, smooth, smoothW, plain, w)
		}
	}
}

// TestDicingFarFromTheOrigin dices a plane where coordinates are coarser than the edges asked for, seen by a camera whose near plane is closer than their rounding: dicing stops at the finest edges there are instead of splitting nothing until the budget runs out, and its pixel size stays that of the same view at the origin.
func TestDicingFarFromTheOrigin(t *testing.T) {
	at := func(offset float32, o DisplacementOptions) DisplacementStats {
		pos := math3d.Vec3{X: offset, Y: offset, Z: offset}
		cam := scene3d.NewPerspectiveCamera(pos.Add(math3d.Vec3{Z: 1}), math3d.DegToRad(50), 4.0/3, 0.0005, 100)
		o.MaxTriangles = 200000
		_, stats := displaceMesh(t, StaticMesh{Mesh: cameraQuad(0.125), World: math3d.Translate(pos), Material: displacedMaterial(lumpyImage(), 0.01)}, cam, o)
		return stats
	}
	const far = 1 << 14 // Coordinates here are 1/512 apart.
	if stats := at(far, DisplacementOptions{EdgeLength: 0.001}); stats.BudgetLimited || !(stats.LongestEdge <= 1./64) || !(stats.LongestEdge >= 1./512) {
		t.Errorf("stats = %+v, want edges of a few steps between coordinates, within the budget", stats)
	}
	near, away := at(0, DisplacementOptions{PixelEdge: 8}), at(far, DisplacementOptions{PixelEdge: 8})
	if away != near {
		t.Errorf("stats far from the origin = %+v, want %+v as at the origin", away, near)
	}
}

// TestTriplanarDisplacement checks that a triplanar material reads its heights by the object-space projection its other maps use, UV transform included.
func TestTriplanarDisplacement(t *testing.T) {
	mat := displacedMaterial(checkerImage(2), 0.1)
	mat.Samplers.Displacement = &render3d.SamplerOptions{MagFilter: gpu.FilterNearest, AddressU: gpu.AddressRepeat, AddressV: gpu.AddressRepeat}
	mat.Triplanar, mat.UVTransform = true, render3d.UVTransform{Scale: [2]float32{2, 2}, Offset: [2]float32{0.1, 0.2}}
	quad := cameraQuad(1)
	quad.UVs = nil
	m, _ := displaceMesh(t, StaticMesh{Mesh: quad, Material: mat}, frontCamera(), DisplacementOptions{EdgeLength: 0.1})
	seen := map[bool]int{}
	for _, p := range m.Positions {
		u, v := float64(p.X)*2+0.1, float64(-p.Y)*2+0.2
		raised := (int(math.Floor(u*2))+int(math.Floor(v*2)))%2 == 0
		seen[raised]++
		want := float32(0)
		if raised {
			want = 0.1
		}
		if !(absDiff32(p.Z, want) <= 1e-5) {
			t.Fatalf("vertex %v, want height %v", p, want)
		}
	}
	if seen[true] < 50 || seen[false] < 50 {
		t.Fatalf("raised and low vertices: %v", seen)
	}
}

// TestDisplacementSeparatesBackToBackSheets displaces two quads that share corners and face opposite ways: each moves along its own normal.
func TestDisplacementSeparatesBackToBackSheets(t *testing.T) {
	front := cameraQuad(1)
	n := math3d.Vec3{Z: -1}
	mesh := render3d.Mesh{
		Positions: append(slices.Clone(front.Positions), front.Positions...),
		Normals:   append(slices.Clone(front.Normals), n, n, n, n),
		UVs:       append(slices.Clone(front.UVs), front.UVs...),
		Indices:   []uint32{0, 1, 2, 0, 2, 3, 4, 6, 5, 4, 7, 6},
	}
	m, _ := displaceMesh(t, StaticMesh{Mesh: mesh, Material: displacedMaterial(heightImage(1, 1, func(int, int) float64 { return 1 }), 0.1)}, frontCamera(), DisplacementOptions{EdgeLength: 0.3})
	for i, p := range m.Positions {
		if !(absDiff32(p.Z, 0.1*m.Normals[i].Z) <= 1e-6) || !(absDiff32(m.Normals[i].Z, 0) >= 0.999) {
			t.Fatalf("vertex %v with normal %v, want each sheet 0.1 along its own normal", p, m.Normals[i])
		}
	}
}

// displacedCorner is cornerScene with a displaced floor, gold and glass sphere, so displaced triangles are seen, cast shadows, emit nothing, refract and are lit by every kind of light.
func displacedCorner() *Scene {
	scene := cornerScene()
	img := lumpyImage()
	for i, scale := range map[int]float32{0: 0.2, 3: 0.1, 4: -0.05} {
		scene.Meshes[i].Material.DisplacementTexture = img
		scene.Meshes[i].Material.Displacement = render3d.DisplacementFeature{Scale: scale, Midlevel: 0.5}
	}
	return scene
}

// TestDisplacementIsDeterministic checks that a displaced render does not depend on the workers or the run, alone and combined with every option that changes how the scene is traced or sampled, that nil options equal the explicit defaults, and that the scene passed in is left as it was.
func TestDisplacementIsDeterministic(t *testing.T) {
	base := CameraRenderOptions{Width: 32, Height: 24, Samples: 2, Bounces: 2, Seed: 5, Displacement: &DisplacementOptions{PixelEdge: 3}}
	render := func(t *testing.T, scene *Scene, o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	for name, change := range map[string]func(s *Scene, o *CameraRenderOptions){
		"plain":    func(*Scene, *CameraRenderOptions) {},
		"adaptive": func(_ *Scene, o *CameraRenderOptions) { o.Samples, o.AdaptiveError = 32, 0.2 },
		"caustics": func(_ *Scene, o *CameraRenderOptions) {
			o.TransmissiveShadows, o.Caustics = true, &CausticsOptions{Photons: 2000}
		},
		"depth of field": func(_ *Scene, o *CameraRenderOptions) {
			d := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 1, 2)
			o.DepthOfField = &d
		},
		"budget": func(_ *Scene, o *CameraRenderOptions) { o.Displacement = &DisplacementOptions{MaxTriangles: 3000} },
		"random walk SSS": func(s *Scene, o *CameraRenderOptions) {
			s.Meshes[3].Material = Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.4}, Roughness: 0.5, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0.5, 0.3}, Radius: 0.05}, DisplacementTexture: lumpyImage(), Displacement: render3d.DisplacementFeature{Scale: 0.1, Midlevel: 0.5}}
			o.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			scene, o := displacedCorner(), base
			change(scene, &o)
			before := slices.Clone(scene.Meshes)
			o.Workers = 1
			one := render(t, scene, o)
			o.Workers = 7
			many := render(t, scene, o)
			assertImagesBitIdentical(t, one, many)
			assertAllPixelsFiniteNonNegative(t, one)
			if one.Displacement != many.Displacement || one.Displacement.Meshes != 3 || one.Displacement.Triangles <= one.Displacement.SourceTriangles {
				t.Fatalf("stats = %+v and %+v, want the same three diced meshes", one.Displacement, many.Displacement)
			}
			if !reflect.DeepEqual(before, scene.Meshes) {
				t.Fatal("rendering changed the scene's meshes")
			}
			if name == "adaptive" {
				replay := o
				replay.AdaptiveError, replay.SamplePlan = 0, one.SamplePlan
				assertImagesBitIdentical(t, one, render(t, scene, replay))
			}
		})
	}
	t.Run("defaults", func(t *testing.T) {
		o := base
		o.Displacement = nil
		implicit := render(t, displacedCorner(), o)
		o.Displacement = &DisplacementOptions{PixelEdge: DefaultDicePixels, OffscreenScale: DefaultOffscreenDicing, MaxTriangles: DefaultDisplacedTriangles}
		explicit := render(t, displacedCorner(), o)
		assertImagesBitIdentical(t, implicit, explicit)
		if implicit.Displacement != explicit.Displacement {
			t.Fatalf("stats = %+v and %+v", implicit.Displacement, explicit.Displacement)
		}
		if slices.Equal(implicit.Pix, render(t, cornerScene(), o).Pix) {
			t.Fatal("displacement changed nothing")
		}
	})
}

// TestDisplacementOffIsByteIdentical checks that a scene no material displaces renders the same whatever the displacement options say, and that a map at scale 0 counts as none.
func TestDisplacementOffIsByteIdentical(t *testing.T) {
	o := CameraRenderOptions{Width: 32, Height: 24, Samples: 4, Bounces: 2, Seed: 5}
	render := func(scene *Scene, d *DisplacementOptions) *CameraImage {
		t.Helper()
		o.Displacement = d
		img, err := renderSceneCamera(scene, cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		if img.Displacement != (DisplacementStats{}) {
			t.Fatalf("stats = %+v, want none", img.Displacement)
		}
		return img
	}
	want := render(cornerScene(), nil)
	assertImagesBitIdentical(t, want, render(cornerScene(), &DisplacementOptions{}))
	assertImagesBitIdentical(t, want, render(cornerScene(), &DisplacementOptions{EdgeLength: 0.01, SubdivisionLevels: 2, MaxTriangles: 1}))
	zero := displacedCorner()
	for i := range zero.Meshes {
		zero.Meshes[i].Material.Displacement.Scale = 0
	}
	assertImagesBitIdentical(t, want, render(zero, nil))
}

// TestDisplacementGPU checks that GPU tracing, shadows, shading and ray queries see the displaced triangles, within the tolerance undisplaced scenes are held to.
func TestDisplacementGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	o := CameraRenderOptions{Width: 41, Height: 31, Samples: 4, Bounces: 2, Displacement: &DisplacementOptions{PixelEdge: 4}}
	cpu, err := renderSceneCamera(displacedCorner(), cornerCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	o.Hardware = hw
	for _, mode := range []string{"tracing", "shadows", "shading", "ray query"} {
		o.HardwareShadows = mode != "tracing"
		o.HardwareShading = mode == "shading"
		o.HardwareRayQuery = mode == "ray query" // The devices without ray queries trace this one as "shadows".
		if o.HardwareRayQuery {
			o.Passes = PassDepth // Recording a pass keeps the shading, and so the CPU's samples, on the CPU.
		}
		img, err := renderSceneCamera(displacedCorner(), cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		if img.Displacement != cpu.Displacement {
			t.Errorf("%s: stats = %+v, want %+v", mode, img.Displacement, cpu.Displacement)
		}
		var total, delta float32
		for i, c := range cpu.Pix {
			total += c.Len()
			delta += c.Sub(img.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.005*total) {
			t.Errorf("%s: radiance difference %v over %v", mode, delta, total)
		}
	}
}

// TestDisplacementValidation checks that options and meshes that cannot be displaced are refused with what is wrong.
func TestDisplacementValidation(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for want, d := range map[string]DisplacementOptions{
		"PixelEdge -1":                  {PixelEdge: -1},
		"PixelEdge NaN":                 {PixelEdge: nan},
		"EdgeLength +Inf":               {EdgeLength: inf},
		"cannot be combined":            {EdgeLength: 1, PixelEdge: 1},
		"cannot be combined with":       {EdgeLength: 1, OffscreenScale: 2},
		"OffscreenScale 0.5":            {OffscreenScale: 0.5},
		"SubdivisionLevels -1":          {SubdivisionLevels: -1},
		"SubdivisionLevels 4":           {SubdivisionLevels: 4},
		"MaxTriangles -1":               {MaxTriangles: -1},
		"MaxTriangles 67108865 must be": {MaxTriangles: MaxDisplacedTriangles + 1},
	} {
		// Bad options are refused whether or not anything is displaced.
		_, err := renderSceneCamera(cornerScene(), cornerCamera(), CameraRenderOptions{Width: 4, Height: 4, Samples: 1, Displacement: &d})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: error %v, want it to mention %q", d, err, want)
		}
	}
	for want, change := range map[string]func(sm *StaticMesh){
		"must be finite":      func(sm *StaticMesh) { sm.Material.Displacement.Scale = nan },
		"midlevel +Inf":       func(sm *StaticMesh) { sm.Material.Displacement.Midlevel = inf },
		"needs mesh UVs":      func(sm *StaticMesh) { sm.Mesh.UVs = nil },
		"needs mesh tangents": func(sm *StaticMesh) { sm.Material.Displacement.Vector = true },
		"cannot be triplanar": func(sm *StaticMesh) { sm.Material.Displacement.Vector, sm.Material.Triplanar = true, true },
		"map is empty":        func(sm *StaticMesh) { sm.Material.DisplacementTexture = image.NewGray(image.Rectangle{}) },
		"invalid mesh":        func(sm *StaticMesh) { sm.Mesh.Indices = []uint32{0, 1, 9} },
		"is not finite": func(sm *StaticMesh) {
			sm.Material.Displacement.Scale = math.MaxFloat32
			sm.Material.Displacement.Midlevel = -9
		},
	} {
		sm := StaticMesh{Object: "wall", Part: 2, Mesh: cameraQuad(1), Material: displacedMaterial(lumpyImage(), 0.1)}
		change(&sm)
		_, err := renderSceneCamera(&Scene{Meshes: []StaticMesh{sm}}, frontCamera(), CameraRenderOptions{Width: 4, Height: 4, Samples: 1, Displacement: &DisplacementOptions{EdgeLength: 1}})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), `"wall" part 2`) {
			t.Errorf("error %v, want it to name the object and mention %q", err, want)
		}
	}
}

// TestPanoramaDicingSeesAllAround dices for a full equirectangular panorama: geometry behind the camera is in its view, so it is diced as finely as geometry in front, to the panorama's pixels rather than the camera's narrower perspective ones.
func TestPanoramaDicingSeesAllAround(t *testing.T) {
	const w, h = 256, 128
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(30), 2, 0.1, 100)
	cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1})
	opts, err := CameraRenderOptions{Width: w, Height: h, Panorama: CameraPanorama{Kind: PanoramaEquirectangular}}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	dice, err := (*DisplacementOptions)(nil).normalized()
	if err != nil {
		t.Fatal(err)
	}
	flat, err := newDiceTarget(cam, nil, w, h, dice)
	if err != nil {
		t.Fatal(err)
	}
	pano, err := newDiceTarget(cam, newPanoramaCamera(cam, opts), w, h, dice)
	if err != nil {
		t.Fatal(err)
	}
	front, behind := math3d.Vec3{Z: -5}, math3d.Vec3{Z: 5}
	if a, b := flat.targetAt(front), flat.targetAt(behind); !(b > 2*a) {
		t.Fatalf("without the panorama the target behind the camera is %v and in front %v, want it coarser behind", b, a)
	}
	a, b := pano.targetAt(front), pano.targetAt(behind)
	if !(absDiff32(a, b) <= 1e-6*a) {
		t.Fatalf("panorama target is %v in front and %v behind, want them equal", a, b)
	}
	// A pixel of a 2:1 full panorama spans 2*Pi/w radians at the horizon, and the median pixel a little less across its narrower side.
	want := float32(5 * 2 * math.Pi / w)
	if !(a <= want*1.01 && a >= want/2) {
		t.Fatalf("panorama target at distance 5 is %v, want about %v", a, want)
	}
	if s := pano.ratio(math3d.Vec3{X: -1, Z: 5}, math3d.Vec3{X: 1, Z: 5}); !(s > 2/(want*1.01)) {
		t.Fatalf("edge 2 long at distance 5 behind the camera measures %v targets, want about %v", s, 2/want)
	}
}
