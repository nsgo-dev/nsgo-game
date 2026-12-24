package lightbake

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// areaPool is the light an area light bakes onto a plane under it.
type areaPool struct {
	// axis and diagonal average irradiance / pi over the plane's texels 1.0 to 1.2 m from the center within 15 degrees of an axis and of a diagonal.
	axis, diagonal float64
	// power sums irradiance / pi over the whole plane times the texel area.
	power float64
	atlas AtlasData
}

// bakeAreaShapePlane bakes direct light only from one area light 0.25 m above the middle of a 4 m square plane at z = 0 facing +Z.
func bakeAreaShapePlane(t *testing.T, shape render3d.AreaShape, size float32, workers int) areaPool {
	t.Helper()
	const half = 2
	quad := cameraQuad(half)
	quad.UV2s = quad.UVs
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "plane", Mesh: quad, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}, HasUV2: true}},
		Lights: []StaticLight{{
			Kind: LightArea, Position: math3d.Vec3{Z: 0.25}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1},
			Width: size, Height: size, Shape: shape, Color: math3d.Vec3One(), Intensity: 10,
		}},
	}
	opts := DefaultOptions()
	opts.Resolution = 128
	opts.TexelsPerUnit = 30
	opts.Samples = 256
	opts.DirectOnly = true
	opts.Denoise = DenoiseNone
	opts.Workers = workers
	res, err := Bake(scene, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Atlases) != 1 || len(res.Objects) != 1 {
		t.Fatalf("baked %d atlases and %d objects, want one of each", len(res.Atlases), len(res.Objects))
	}
	pool := areaPool{atlas: res.Atlases[0]}
	w, h := pool.atlas.Width, pool.atlas.Height
	obj := res.Objects[0]
	// The plane's UV2 maps x and y in [-half, half] linearly onto [0, 1], which the atlas places at Scale and Offset.
	var nAxis, nDiag int
	for i, ok := range pool.atlas.Valid {
		if !ok {
			continue
		}
		c := pool.atlas.Irradiance[i]
		lum := float64(c.X+c.Y+c.Z) / 3
		pool.power += lum
		u := ((float32(i%w)+0.5)/float32(w) - obj.Offset[0]) / obj.Scale[0]
		v := ((float32(i/w)+0.5)/float32(h) - obj.Offset[1]) / obj.Scale[1]
		x, y := float64(2*half*(u-0.5)), float64(2*half*(v-0.5))
		if r := math.Hypot(x, y); r < 1 || r > 1.2 {
			continue
		}
		// Degrees from the nearest axis, in [0, 45].
		deg := math.Mod(math.Atan2(math.Abs(y), math.Abs(x))*180/math.Pi, 90)
		deg = min(deg, 90-deg)
		switch {
		case deg < 15:
			pool.axis += lum
			nAxis++
		case deg > 30:
			pool.diagonal += lum
			nDiag++
		}
	}
	if nAxis == 0 || nDiag == 0 {
		t.Fatalf("annulus holds %d texels near an axis and %d near a diagonal", nAxis, nDiag)
	}
	pool.axis /= float64(nAxis)
	pool.diagonal /= float64(nDiag)
	pool.power *= float64(2*half/(obj.Scale[0]*float32(w))) * float64(2*half/(obj.Scale[1]*float32(h)))
	return pool
}

// TestBakeDiskAreaLightPoolIsRoundWithRectanglePower checks that a disk area light bakes a round light pool, unlike a square of the same area, carrying the same total power onto the plane under it, and that its bake is deterministic for a fixed seed.
func TestBakeDiskAreaLightPoolIsRoundWithRectanglePower(t *testing.T) {
	const size = 2
	// A square of the disk's area: side size * sqrt(pi) / 2, about 1.77.
	square := float32(size * math.Sqrt(math.Pi) / 2)
	disk := bakeAreaShapePlane(t, render3d.AreaShapeDisk, size, 3)
	rect := bakeAreaShapePlane(t, render3d.AreaShapeRect, square, 3)

	// The annulus 1.0 to 1.2 m from the center lies just past the disk's edge all round, but past the square's edge only near an axis: near a diagonal it is inside.
	for _, c := range []struct {
		name       string
		pool       areaPool
		minR, maxR float64
	}{{"disk", disk, 0.95, 1.05}, {"square", rect, 1.5, math.Inf(1)}} {
		t.Logf("%s light annulus: axis %.4f, diagonal %.4f", c.name, c.pool.axis, c.pool.diagonal)
		if ratio := c.pool.diagonal / c.pool.axis; !(c.pool.axis > 0) || !(ratio >= c.minR) || !(ratio <= c.maxR) {
			t.Errorf("%s light pool: diagonal / axis irradiance %.3f, want within [%g, %g]", c.name, ratio, c.minR, c.maxR)
		}
	}

	t.Logf("total power on the plane: disk %.4f, square %.4f", disk.power, rect.power)
	if !(rect.power > 0) || !(math.Abs(disk.power/rect.power-1) <= 0.02) {
		t.Errorf("disk light power %.4f, square light of equal area %.4f: want within 2%%", disk.power, rect.power)
	}

	again := bakeAreaShapePlane(t, render3d.AreaShapeDisk, size, 1)
	if !slices.Equal(disk.atlas.Irradiance, again.atlas.Irradiance) {
		t.Error("disk area light bake differs between runs with the same seed")
	}
}

// TestAreaPointCoversShapeUniformly checks that areaPoint maps the unit square onto the ellipse and only inside it, and that areaContains and areaClosest agree with the shape.
func TestAreaPointCoversShapeUniformly(t *testing.T) {
	l := StaticLight{Kind: LightArea, Width: 4, Height: 2, Shape: render3d.AreaShapeDisk}
	const n = 64
	var inner int
	for i := range n {
		for j := range n {
			u := 2*(float32(i)+0.5)/n - 1
			v := 2*(float32(j)+0.5)/n - 1
			a, b := l.areaPoint(u, v)
			if !l.areaContains(a, b) {
				t.Fatalf("areaPoint(%v, %v) = (%v, %v), outside the 4 x 2 ellipse", u, v, a, b)
			}
			// Uniform density puts a quarter of the points inside the ellipse of half the radii.
			if x, y := a/1, b/0.5; x*x+y*y < 1 {
				inner++
			}
		}
	}
	if got := float64(inner) / (n * n); !(math.Abs(got-0.25) <= 0.01) {
		t.Errorf("share of points inside the half-size ellipse = %.4f, want 0.25", got)
	}
	if a, b := l.areaClosest(4, 0); a != 2 || b != 0 {
		t.Errorf("areaClosest(4, 0) = (%v, %v), want the ellipse's edge (2, 0)", a, b)
	}
	if a, b := l.areaClosest(0.5, 0.2); a != 0.5 || b != 0.2 {
		t.Errorf("areaClosest of a point inside = (%v, %v), want it unchanged", a, b)
	}
	if got, want := l.areaSize(), float32(2*math.Pi); !(math.Abs(float64(got-want)) <= 1e-5) {
		t.Errorf("areaSize = %v, want %v", got, want)
	}
	if l.areaContains(1.9, 0.9) {
		t.Error("areaContains reports the rectangle's corner region as part of the ellipse")
	}
}
