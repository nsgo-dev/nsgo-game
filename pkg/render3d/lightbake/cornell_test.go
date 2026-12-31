package lightbake_test

import (
	"image"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
)

// makeQuad creates a single-sided quad facing its normal with UV0/UV2 in [0, 1]^2.
func makeQuad(p0, p1, p2, p3, normal math3d.Vec3) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{p0, p1, p2, p3},
		Normals:   []math3d.Vec3{normal, normal, normal, normal},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		UV2s:      []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
}

// sampleObjectUV samples the baked atlas irradiance at object UV2 (u, v).
func sampleObjectUV(res *lightbake.LowLevelBakeResult, objIdx int, u, v float32) math3d.Vec3 {
	bo := res.Objects[objIdx]
	a := &res.Atlases[bo.AtlasIndex]
	au := u*bo.Scale[0] + bo.Offset[0]
	av := v*bo.Scale[1] + bo.Offset[1]
	x := min(max(int(au*float32(a.Width)), 0), a.Width-1)
	y := min(max(int(av*float32(a.Height)), 0), a.Height-1)
	return a.Irradiance[y*a.Width+x]
}

// buildClosedBox builds an inward-facing 2x2x2 cube centered at origin, with each face as a separate mesh.
func buildClosedBox(albedo [6]math3d.Vec3, emissive [6]math3d.Vec3) []lightbake.StaticMesh {
	// Face order: 0=floor(-Y), 1=ceiling(+Y), 2=back(-Z), 3=left(-X), 4=right(+X), 5=front(+Z)
	quads := [6]render3d.Mesh{
		// Floor y=-1, normal +Y (CCW viewed from inside +Y)
		makeQuad(math3d.Vec3{X: -1, Y: -1, Z: 1}, math3d.Vec3{X: 1, Y: -1, Z: 1}, math3d.Vec3{X: 1, Y: -1, Z: -1}, math3d.Vec3{X: -1, Y: -1, Z: -1}, math3d.Vec3{Y: 1}),
		// Ceiling y=+1, normal -Y
		makeQuad(math3d.Vec3{X: -1, Y: 1, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Vec3{X: -1, Y: 1, Z: 1}, math3d.Vec3{Y: -1}),
		// Back wall z=-1, normal +Z
		makeQuad(math3d.Vec3{X: -1, Y: -1, Z: -1}, math3d.Vec3{X: 1, Y: -1, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: -1}, math3d.Vec3{X: -1, Y: 1, Z: -1}, math3d.Vec3{Z: 1}),
		// Left wall x=-1, normal +X
		makeQuad(math3d.Vec3{X: -1, Y: -1, Z: 1}, math3d.Vec3{X: -1, Y: -1, Z: -1}, math3d.Vec3{X: -1, Y: 1, Z: -1}, math3d.Vec3{X: -1, Y: 1, Z: 1}, math3d.Vec3{X: 1}),
		// Right wall x=+1, normal -X
		makeQuad(math3d.Vec3{X: 1, Y: -1, Z: -1}, math3d.Vec3{X: 1, Y: -1, Z: 1}, math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Vec3{X: 1, Y: 1, Z: -1}, math3d.Vec3{X: -1}),
		// Front wall z=+1, normal -Z
		makeQuad(math3d.Vec3{X: 1, Y: -1, Z: 1}, math3d.Vec3{X: -1, Y: -1, Z: 1}, math3d.Vec3{X: -1, Y: 1, Z: 1}, math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Vec3{Z: -1}),
	}
	names := [6]string{"floor", "ceiling", "back", "left", "right", "front"}
	out := make([]lightbake.StaticMesh, 6)
	for i := range 6 {
		out[i] = lightbake.StaticMesh{
			Object:   names[i],
			Mesh:     quads[i],
			World:    math3d.Mat4Identity(),
			Material: lightbake.Material{BaseColor: albedo[i], Roughness: 1, Emissive: emissive[i]},
			HasUV2:   true,
		}
	}
	return out
}

// TestFurnaceEnergyConservation verifies unbiased multi-bounce energy conservation against the exact
// analytical solution in a closed diffuse enclosure: sum_{k=0..B} rho^k = (1 - rho^(B+1)) / (1 - rho).
func TestFurnaceEnergyConservation(t *testing.T) {
	rho := float32(0.5)
	albedo := [6]math3d.Vec3{
		{X: rho, Y: rho, Z: rho}, {X: rho, Y: rho, Z: rho}, {X: rho, Y: rho, Z: rho},
		{X: rho, Y: rho, Z: rho}, {X: rho, Y: rho, Z: rho}, {X: rho, Y: rho, Z: rho},
	}
	emit := [6]math3d.Vec3{
		{X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1},
		{X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1},
	}
	scene := &lightbake.Scene{Meshes: buildClosedBox(albedo, emit)}
	opts := lightbake.Options{
		Resolution:    64,
		TexelsPerUnit: 8,
		Padding:       2,
		Samples:       1024,
		Bounces:       4,
		Denoise:       lightbake.DenoiseNone,
		Dilation:      2,
		Seed:          7,
		Workers:       4,
	}
	res, err := lightbake.Bake(scene, opts)
	if err != nil {
		t.Fatalf("Bake furnace: %v", err)
	}

	// Analytical radiance / pi for B=4 bounces with rho=0.5, L_e=1.0:
	// 1 + 0.5 + 0.25 + 0.125 + 0.0625 = 1.9375.
	// Average interior 5x5 texels on each face to reduce single-texel Monte Carlo noise.
	const want = 1.9375
	const tol = 0.09 // ~4.5% tolerance
	for i := range 6 {
		var sum math3d.Vec3
		count := 0
		for iy := range 5 {
			v := 0.3 + 0.1*float32(iy)
			for ix := range 5 {
				u := 0.3 + 0.1*float32(ix)
				sum = sum.Add(sampleObjectUV(res, i, u, v))
				count++
			}
		}
		c := sum.Scale(1 / float32(count))
		avg := (c.X + c.Y + c.Z) / 3
		if !(math.Abs(float64(avg-want)) <= tol) {
			t.Errorf("face %d (%s) mean interior irradiance = %v (avg %.4f), want %.4f ± %.2f", i, scene.Meshes[i].Object, c, avg, want, tol)
		}
	}
}

// TestCornellBoxEnergyColorBleedAndDeterminism verifies:
//   - Cornell box floor & back-wall energy matches a high-sample reference within tolerance,
//   - multi-bounce indirect lighting produces red color bleeding near the red wall and green near the green wall,
//   - fixed seed yields bit-for-bit identical output across Workers=1 and Workers=4,
//   - directional L1 SH lightmap points upward toward the ceiling light.
func TestCornellBoxEnergyColorBleedAndDeterminism(t *testing.T) {
	white := math3d.Vec3{X: 0.75, Y: 0.75, Z: 0.75}
	red := math3d.Vec3{X: 0.85, Y: 0.08, Z: 0.08}
	green := math3d.Vec3{X: 0.08, Y: 0.85, Z: 0.08}
	zero := math3d.Vec3Zero()

	meshes := buildClosedBox(
		[6]math3d.Vec3{white, white, white, red, green, white},
		[6]math3d.Vec3{zero, zero, zero, zero, zero, zero},
	)
	// Add emissive ceiling panel slightly below y=1, facing -Y.
	panel := makeQuad(
		math3d.Vec3{X: -0.45, Y: 0.99, Z: -0.45},
		math3d.Vec3{X: 0.45, Y: 0.99, Z: -0.45},
		math3d.Vec3{X: 0.45, Y: 0.99, Z: 0.45},
		math3d.Vec3{X: -0.45, Y: 0.99, Z: 0.45},
		math3d.Vec3{Y: -1},
	)
	meshes = append(meshes, lightbake.StaticMesh{
		Object: "light_panel",
		Mesh:   panel,
		World:  math3d.Mat4Identity(),
		Material: lightbake.Material{
			BaseColor: math3d.Vec3One(),
			Roughness: 1,
			Emissive:  math3d.Vec3{X: 8, Y: 8, Z: 8},
		},
		HasUV2: true,
	})

	scene := &lightbake.Scene{Meshes: meshes}
	opts := lightbake.Options{
		Resolution:    64,
		TexelsPerUnit: 8,
		Padding:       2,
		Samples:       64,
		Bounces:       2,
		Directional:   true,
		Denoise:       lightbake.DenoiseATrous,
		Dilation:      3,
		Seed:          42,
		Workers:       4,
	}

	res4, err := lightbake.Bake(scene, opts)
	if err != nil {
		t.Fatalf("Bake Cornell (4 workers): %v", err)
	}

	// 1. Determinism: Workers=1 with the same seed must produce bit-identical texels.
	opts1 := opts
	opts1.Workers = 1
	res1, err := lightbake.Bake(scene, opts1)
	if err != nil {
		t.Fatalf("Bake Cornell (1 worker): %v", err)
	}
	if len(res4.Atlases) != len(res1.Atlases) {
		t.Fatalf("atlas count mismatch: %d vs %d", len(res4.Atlases), len(res1.Atlases))
	}
	for ai := range res4.Atlases {
		if !slices.Equal(res4.Atlases[ai].Irradiance, res1.Atlases[ai].Irradiance) {
			t.Fatalf("atlas %d irradiance differs between Workers=1 and Workers=4", ai)
		}
		if !slices.Equal(res4.Atlases[ai].Direction, res1.Atlases[ai].Direction) {
			t.Fatalf("atlas %d direction differs between Workers=1 and Workers=4", ai)
		}
	}

	// 2. Compare floor interior mean irradiance against a high-sample undenoised reference.
	// Check both an undenoised bake (tight 8% tolerance for unbiased MC estimator) and the
	// denoised bake (15% tolerance accounting for à-trous edge smoothing on a 64x64 atlas).
	refOpts := opts
	refOpts.Samples = 256
	refOpts.Denoise = lightbake.DenoiseNone
	refOpts.Seed = 999
	refRes, err := lightbake.Bake(scene, refOpts)
	if err != nil {
		t.Fatalf("Bake Cornell reference: %v", err)
	}
	rawOpts := opts
	rawOpts.Denoise = lightbake.DenoiseNone
	rawRes, err := lightbake.Bake(scene, rawOpts)
	if err != nil {
		t.Fatalf("Bake Cornell undenoised: %v", err)
	}
	meanFloor := func(r *lightbake.LowLevelBakeResult) math3d.Vec3 {
		var sum math3d.Vec3
		n := 0
		for iy := range 5 {
			v := 0.25 + 0.125*float32(iy)
			for ix := range 5 {
				u := 0.25 + 0.125*float32(ix)
				sum = sum.Add(sampleObjectUV(r, 0, u, v))
				n++
			}
		}
		return sum.Scale(1 / float32(n))
	}
	floorRaw := meanFloor(rawRes)
	floorDenoised := meanFloor(res4)
	floorRef := meanFloor(refRes)
	if !(floorRef.X > 0.3) {
		t.Fatalf("reference floor mean unexpectedly dark: %v", floorRef)
	}
	for ch, pair := range [3][2]float32{{floorRaw.X, floorRef.X}, {floorRaw.Y, floorRef.Y}, {floorRaw.Z, floorRef.Z}} {
		relErr := math.Abs(float64(pair[0]-pair[1])) / math.Max(float64(pair[1]), 1e-3)
		if !(relErr <= 0.08) {
			t.Errorf("undenoised floor mean channel %d = %.4f, reference = %.4f (relErr %.2f%% > 8%%)", ch, pair[0], pair[1], relErr*100)
		}
	}
	for ch, pair := range [3][2]float32{{floorDenoised.X, floorRef.X}, {floorDenoised.Y, floorRef.Y}, {floorDenoised.Z, floorRef.Z}} {
		relErr := math.Abs(float64(pair[0]-pair[1])) / math.Max(float64(pair[1]), 1e-3)
		if !(relErr <= 0.15) {
			t.Errorf("denoised floor mean channel %d = %.4f, reference = %.4f (relErr %.2f%% > 15%%)", ch, pair[0], pair[1], relErr*100)
		}
	}

	// 3. Color bleeding: floor near red wall (u=0.12) must be warmer (R > G), near green wall (u=0.88) must be greener (G > R).
	nearRed := sampleObjectUV(res4, 0, 0.12, 0.5)
	nearGreen := sampleObjectUV(res4, 0, 0.88, 0.5)
	if !(nearRed.X > nearRed.Y*1.08) {
		t.Errorf("expected red color bleed near red wall, got %v", nearRed)
	}
	if !(nearGreen.Y > nearGreen.X*1.08) {
		t.Errorf("expected green color bleed near green wall, got %v", nearGreen)
	}

	// 4. Directional lightmap: dominant incoming direction at floor center must point predominantly upward (+Y).
	bo := res4.Objects[0]
	a := &res4.Atlases[bo.AtlasIndex]
	cx := int((0.5*bo.Scale[0] + bo.Offset[0]) * float32(a.Width))
	cy := int((0.5*bo.Scale[1] + bo.Offset[1]) * float32(a.Height))
	domDir := a.Direction[cy*a.Width+cx]
	if !(domDir.Y >= 0.5) {
		t.Errorf("floor center dominant light direction = %v, want Y >= 0.5 (toward ceiling light)", domDir)
	}
}

func BenchmarkBakeCornellTextured(b *testing.B) {
	white := math3d.Vec3{X: 0.75, Y: 0.75, Z: 0.75}
	red := math3d.Vec3{X: 0.75, Y: 0.12, Z: 0.12}
	green := math3d.Vec3{X: 0.12, Y: 0.75, Z: 0.12}
	zero := math3d.Vec3Zero()
	meshes := buildClosedBox(
		[6]math3d.Vec3{white, white, white, red, green, white},
		[6]math3d.Vec3{zero, zero, zero, zero, zero, zero},
	)
	panel := makeQuad(
		math3d.Vec3{X: -0.45, Y: 0.99, Z: -0.45},
		math3d.Vec3{X: 0.45, Y: 0.99, Z: -0.45},
		math3d.Vec3{X: 0.45, Y: 0.99, Z: 0.45},
		math3d.Vec3{X: -0.45, Y: 0.99, Z: 0.45},
		math3d.Vec3{Y: -1},
	)
	meshes = append(meshes, lightbake.StaticMesh{
		Object: "light_panel",
		Mesh:   panel,
		World:  math3d.Mat4Identity(),
		Material: lightbake.Material{
			BaseColor: math3d.Vec3One(),
			Roughness: 1,
			Emissive:  math3d.Vec3{X: 8, Y: 8, Z: 8},
		},
		HasUV2: true,
	})
	tex := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			off := tex.PixOffset(x, y)
			tex.Pix[off+0] = uint8((x*4 + y*2) & 255)
			tex.Pix[off+1] = uint8((x*2 + y*4) & 255)
			tex.Pix[off+2] = uint8((x + y) & 255)
			tex.Pix[off+3] = 255
		}
	}
	for i := range meshes {
		if meshes[i].Material.Emissive.LenSq() == 0 {
			meshes[i].Material.BaseColorTexture = tex
		}
	}
	scene := &lightbake.Scene{Meshes: meshes}
	opts := lightbake.Options{
		Resolution:    64,
		TexelsPerUnit: 8,
		Padding:       2,
		Samples:       16,
		Bounces:       2,
		Directional:   true,
		Denoise:       lightbake.DenoiseATrous,
		Dilation:      4,
		Seed:          42,
		Workers:       4,
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := lightbake.Bake(scene, opts); err != nil {
			b.Fatal(err)
		}
	}
}
