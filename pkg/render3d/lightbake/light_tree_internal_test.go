package lightbake

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func lightTreeFloorQuad(half float32) render3d.Mesh {
	n := math3d.Vec3{Y: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -half, Y: 0, Z: half},
			{X: half, Y: 0, Z: half},
			{X: half, Y: 0, Z: -half},
			{X: -half, Y: 0, Z: -half},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestLightTreeConeUnionAndMeasure(t *testing.T) {
	// Single hemisphere emitter: M_omega = pi.
	hemi := lightCone{axis: math3d.Vec3{Y: -1}, thetaO: 0, thetaE: float32(math.Pi * 0.5)}
	if got := coneMeasure(hemi); !(math.Abs(float64(got)-math.Pi) <= 1e-4) {
		t.Fatalf("coneMeasure(hemi) = %v, want pi", got)
	}
	// Isotropic emitter: M_omega = 4*pi.
	iso := lightCone{axis: math3d.Vec3{Y: 1}, thetaO: float32(math.Pi), thetaE: float32(math.Pi * 0.5)}
	if got := coneMeasure(iso); !(math.Abs(float64(got)-4*math.Pi) <= 1e-4) {
		t.Fatalf("coneMeasure(iso) = %v, want 4*pi", got)
	}
	// Zero-aperture cone: M_omega = 0.
	zero := lightCone{axis: math3d.Vec3{X: 1}, thetaO: 0, thetaE: 0}
	if got := coneMeasure(zero); got != 0 {
		t.Fatalf("coneMeasure(zero) = %v, want 0", got)
	}

	// Union of two orthogonal axes must enclose both axes tightly.
	a := lightCone{axis: math3d.Vec3{X: 1}, thetaO: 0.1, thetaE: 0.4}
	b := lightCone{axis: math3d.Vec3{Y: 1}, thetaO: 0.2, thetaE: 0.6}
	u := coneUnion(a, b)
	if u.thetaE != 0.6 {
		t.Fatalf("union thetaE = %v, want 0.6", u.thetaE)
	}
	angA := float32(math.Acos(float64(math3d.Clamp(u.axis.Dot(a.axis), -1, 1))))
	angB := float32(math.Acos(float64(math3d.Clamp(u.axis.Dot(b.axis), -1, 1))))
	if !(angA+a.thetaO <= u.thetaO+1e-4) || !(angB+b.thetaO <= u.thetaO+1e-4) {
		t.Fatalf("union cone %+v does not enclose inputs: angA=%v angB=%v", u, angA, angB)
	}

	// Opposite axes produce a half-sphere or full-sphere axis cone.
	opp := coneUnion(
		lightCone{axis: math3d.Vec3{Y: 1}, thetaO: 0, thetaE: 0.5},
		lightCone{axis: math3d.Vec3{Y: -1}, thetaO: 0, thetaE: 0.5},
	)
	if !(math.Abs(float64(opp.thetaO)-math.Pi*0.5) <= 1e-4) {
		t.Fatalf("opposite axes thetaO = %v, want pi/2", opp.thetaO)
	}

	// Union with isotropic stays isotropic.
	withIso := coneUnion(a, iso)
	if !(math.Abs(float64(withIso.thetaO)-math.Pi) <= 1e-4) {
		t.Fatalf("union with iso thetaO = %v, want pi", withIso.thetaO)
	}
}

func TestLightTreeBuildAndInvariants(t *testing.T) {
	// At or below threshold returns nil.
	small := make([]StaticLight, lightTreeThreshold)
	for i := range small {
		small[i] = StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i)}, Color: math3d.Vec3One(), Intensity: 1}
	}
	if tree := buildLightTree(small, nil); tree != nil {
		t.Fatalf("buildLightTree(%d lights) != nil, want nil", len(small))
	}

	// Mixed light types plus directional and inactive lights.
	lights := []StaticLight{
		{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 2},
		{Kind: LightPoint, Position: math3d.Vec3{X: 0, Y: 2, Z: 0}, Color: math3d.Vec3One(), Intensity: 0}, // inactive
	}
	for i := range 20 {
		x := float32(i) * 1.5
		switch i % 4 {
		case 0:
			lights = append(lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: x, Y: 2, Z: 0}, Color: math3d.Vec3One(), Intensity: 5, Radius: 0.2})
		case 1:
			lights = append(lights, StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: x, Y: 3, Z: 1}, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 8, InnerConeAngle: 0.2, OuterConeAngle: 0.6})
		case 2:
			lights = append(lights, StaticLight{Kind: LightArea, Position: math3d.Vec3{X: x, Y: 4, Z: -1}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 0.5, Color: math3d.Vec3One(), Intensity: 10})
		case 3:
			lights = append(lights, StaticLight{Kind: LightArea, Position: math3d.Vec3{X: x, Y: 4, Z: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 0.8, Height: 0.8, Spread: 0.9, Color: math3d.Vec3One(), Intensity: 6})
		}
	}

	tree := buildLightTree(lights, nil)
	if tree == nil {
		t.Fatal("buildLightTree returned nil for 20 local lights")
	}
	if len(tree.distant) != 1 || tree.distant[0] != 0 {
		t.Fatalf("distant = %v, want [0]", tree.distant)
	}
	if !tree.hasExtentLights {
		t.Fatal("hasExtentLights = false, want true")
	}
	if tree.lightToLeaf[0] != -1 || tree.lightToLeaf[1] != -1 {
		t.Fatalf("directional/inactive lightToLeaf = (%d, %d), want (-1, -1)", tree.lightToLeaf[0], tree.lightToLeaf[1])
	}

	// Verify structural invariants on every node.
	maxDepth := 0
	for idx, nd := range tree.nodes {
		if idx == 0 {
			if nd.parent != -1 {
				t.Fatalf("root parent = %d, want -1", nd.parent)
			}
		} else {
			p := &tree.nodes[nd.parent]
			if p.left != int32(idx) && p.right != int32(idx) {
				t.Fatalf("node %d parent %d does not reference child", idx, nd.parent)
			}
		}
		if nd.right >= 0 {
			l, r := &tree.nodes[nd.left], &tree.nodes[nd.right]
			if !(math.Abs(float64(nd.energy-(l.energy+r.energy))) <= 1e-3) {
				t.Fatalf("node %d energy %v != left+right %v", idx, nd.energy, l.energy+r.energy)
			}
		} else {
			if tree.lightToLeaf[nd.left] != int32(idx) {
				t.Fatalf("leaf %d light %d lightToLeaf mismatch", idx, nd.left)
			}
			depth := 0
			for cur := int32(idx); cur != 0; cur = tree.nodes[cur].parent {
				depth++
			}
			if depth > maxDepth {
				maxDepth = depth
			}
		}
	}

	// 1D collinear lights (64 street lamps along X) must build a balanced tree, not a degenerate chain.
	street := make([]StaticLight, 64)
	for i := range street {
		street[i] = StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i) * 2, Y: 4, Z: 0}, Color: math3d.Vec3One(), Intensity: 10}
	}
	st := buildLightTree(street, nil)
	if st == nil {
		t.Fatal("buildLightTree returned nil for 64 collinear lights")
	}
	streetMaxDepth := 0
	for i := range street {
		depth := 0
		for cur := st.lightToLeaf[i]; cur != 0; cur = st.nodes[cur].parent {
			depth++
		}
		if depth > streetMaxDepth {
			streetMaxDepth = depth
		}
	}
	if streetMaxDepth > 12 {
		t.Fatalf("64 collinear lights produced unbalanced tree depth %d, want <= 12", streetMaxDepth)
	}
}

func TestLightTreePMFSumAndMISParity(t *testing.T) {
	// 1) All-reachable isotropic point lights: pmf over all lights must sum to 1.0.
	pts := make([]StaticLight, 64)
	for i := range pts {
		gx, gz := i%8, i/8
		pts[i] = StaticLight{
			Kind:      LightPoint,
			Position:  math3d.Vec3{X: float32(gx-4) * 1.3, Y: 2.5 + float32(i%3)*0.5, Z: float32(gz-4) * 1.3},
			Color:     math3d.Vec3{X: 1, Y: 0.8 + 0.05*float32(i%4), Z: 0.6},
			Intensity: 1 + float32(i%7)*3,
		}
	}
	tree := buildLightTree(pts, nil)
	if tree == nil {
		t.Fatal("expected non-nil lightTree")
	}

	contexts := []lightTreeContext{
		{pos: math3d.Vec3{X: 0.2, Y: 0, Z: -0.4}, n: math3d.Vec3{Y: 1}, hasNormal: true},
		{pos: math3d.Vec3{X: 3.1, Y: 0, Z: 2.7}, n: math3d.Vec3{Y: 1}, hasNormal: true},
		{pos: math3d.Vec3{X: -1.5, Y: 2.8, Z: 0.5}, hasNormal: false},
	}
	for ci, ctx := range contexts {
		var sum float64
		for i := range pts {
			p := tree.pdf(i, &ctx)
			if !(p > 0) {
				t.Fatalf("ctx %d light %d pdf = %v, want > 0", ci, i, p)
			}
			sum += float64(p)
		}
		if !(math.Abs(sum-1.0) <= 1e-5) {
			t.Fatalf("ctx %d sum(pdf) = %.8f, want 1.0", ci, sum)
		}

		// MIS PDF parity: every sampled (lightIdx, pmf) must match tree.pdf(lightIdx, ctx).
		const samples = 2000
		for s := range samples {
			u := (float32(s) + 0.5) / float32(samples)
			idx, pmf, ok := tree.sample(&ctx, u)
			if !ok {
				t.Fatalf("ctx %d sample %d returned ok=false", ci, s)
			}
			gotPDF := tree.pdf(idx, &ctx)
			if !(math.Abs(float64(pmf-gotPDF)) <= 1e-6) {
				t.Fatalf("ctx %d sample %d light %d: sampled pmf=%v != pdf=%v", ci, s, idx, pmf, gotPDF)
			}
		}
	}

	// 2) Mixed point/spot/area lights with partial culling: sampled pmf == pdf on every hit.
	mixed := make([]StaticLight, 32)
	for i := range mixed {
		x := float32(i%8-4) * 1.5
		z := float32(i/8-2) * 1.5
		switch i % 3 {
		case 0:
			mixed[i] = StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: x, Y: 3, Z: z}, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 10, OuterConeAngle: 0.5}
		case 1:
			mixed[i] = StaticLight{Kind: LightArea, Position: math3d.Vec3{X: x, Y: 3, Z: z}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 0.6, Height: 0.6, Spread: 1.2, Color: math3d.Vec3One(), Intensity: 8}
		case 2:
			mixed[i] = StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: x, Y: -2, Z: z}, Color: math3d.Vec3One(), Intensity: 5, Radius: 0.15} // below floor
		}
	}
	mt := buildLightTree(mixed, nil)
	ctx := lightTreeContext{pos: math3d.Vec3{X: 0, Y: 0, Z: 0}, n: math3d.Vec3{Y: 1}, hasNormal: true}
	const samples = 1000
	hits := 0
	for s := range samples {
		u := (float32(s) + 0.5) / float32(samples)
		idx, pmf, ok := mt.sample(&ctx, u)
		if !ok {
			continue
		}
		hits++
		gotPDF := mt.pdf(idx, &ctx)
		if !(math.Abs(float64(pmf-gotPDF)) <= 1e-6) {
			t.Fatalf("mixed sample %d light %d: pmf=%v != pdf=%v", s, idx, pmf, gotPDF)
		}
	}
	if hits == 0 {
		t.Fatal("mixed tree produced 0 hits")
	}
}

func TestLightTreeMasksUnbiasedAndNoZeroDiv(t *testing.T) {
	lights := make([]StaticLight, 32)
	for i := range lights {
		var mask uint32
		switch i % 3 {
		case 0:
			mask = 1 << 0
		case 1:
			mask = 1 << 1
		case 2:
			mask = 1 << 2
		}
		lights[i] = StaticLight{
			Kind:      LightPoint,
			Position:  math3d.Vec3{X: float32(i%8 - 4), Y: 3, Z: float32(i/8 - 2)},
			Color:     math3d.Vec3One(),
			Intensity: 5,
			LightMask: mask,
		}
	}
	scene := &Scene{
		Meshes: []StaticMesh{
			{Mesh: lightTreeFloorQuad(1), Layer: 1 << 0},
			{Mesh: lightTreeFloorQuad(1), Layer: 1 << 1},
		},
		Lights: lights,
	}
	links := newLightLinks(scene)
	tree := buildLightTree(lights, links)
	if tree == nil || !tree.hasMasks {
		t.Fatal("expected masked lightTree")
	}

	// Layer 0: only lights with bit 0 may be sampled, and their PDFs must sum to 1.0.
	ctx0 := lightTreeContext{pos: math3d.Vec3{Y: 0}, n: math3d.Vec3{Y: 1}, hasNormal: true, layer: 1 << 0}
	var sum0 float64
	for i := range lights {
		p := tree.pdf(i, &ctx0)
		if lights[i].LightMask&(1<<0) == 0 {
			if p != 0 {
				t.Fatalf("masked-out light %d has pdf %v, want 0", i, p)
			}
		} else {
			if !(p > 0) {
				t.Fatalf("active layer-0 light %d has pdf %v, want > 0", i, p)
			}
			sum0 += float64(p)
		}
	}
	if !(math.Abs(sum0-1.0) <= 1e-5) {
		t.Fatalf("layer 0 sum(pdf) = %.8f, want 1.0", sum0)
	}
	for s := range 500 {
		idx, pmf, ok := tree.sample(&ctx0, (float32(s)+0.5)/500)
		if !ok {
			t.Fatalf("layer 0 sample %d failed", s)
		}
		if lights[idx].LightMask&(1<<0) == 0 {
			t.Fatalf("layer 0 sampled masked-out light %d", idx)
		}
		if !(math.Abs(float64(pmf-tree.pdf(idx, &ctx0))) <= 1e-6) {
			t.Fatalf("layer 0 pmf=%v != pdf=%v", pmf, tree.pdf(idx, &ctx0))
		}
	}

	// Layer 3 (no light has bit 3): must return ok=false with no NaN or division by zero.
	ctxNone := lightTreeContext{pos: math3d.Vec3{Y: 0}, n: math3d.Vec3{Y: 1}, hasNormal: true, layer: 1 << 3}
	if idx, pmf, ok := tree.sample(&ctxNone, 0.5); ok || idx != -1 || pmf != 0 {
		t.Fatalf("all-masked sample = (%d, %v, %v), want (-1, 0, false)", idx, pmf, ok)
	}
	for i := range lights {
		if p := tree.pdf(i, &ctxNone); p != 0 {
			t.Fatalf("all-masked light %d pdf = %v, want 0", i, p)
		}
	}
}

func makeManyPointLightsScene(n int) (*Scene, *scene3d.Camera) {
	floor := lightTreeFloorQuad(12)
	side := int(math.Ceil(math.Sqrt(float64(n))))
	lights := make([]StaticLight, 0, n)
	for i := range n {
		gx, gz := i%side, i/side
		x := (float32(gx) - float32(side-1)*0.5) * 1.1
		z := (float32(gz) - float32(side-1)*0.5) * 1.1
		intensity := float32(0.15)
		if (gx+gz)%7 == 0 {
			intensity = 0.8
		}
		lights = append(lights, StaticLight{
			Kind:      LightPoint,
			Position:  math3d.Vec3{X: x, Y: 2.2 + 0.25*float32(i%4), Z: z},
			Color:     math3d.Vec3{X: 1.0, Y: 0.85 + 0.1*float32(i%2), Z: 0.7 + 0.15*float32(i%3)},
			Intensity: intensity,
		})
	}
	scene := &Scene{
		Meshes: []StaticMesh{
			{
				Object:   "floor",
				Mesh:     floor,
				World:    math3d.Mat4Identity(),
				Material: Material{BaseColor: math3d.Vec3{X: 0.75, Y: 0.75, Z: 0.75}, Roughness: 0.9},
			},
			{
				Object:   "wall",
				Mesh:     cameraQuad(3),
				World:    math3d.Translate(math3d.Vec3{X: 0, Y: 3, Z: -4}),
				Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.4, Z: 0.3}, Metallic: 0.2, Roughness: 0.35},
			},
		},
		Lights: lights,
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4.5, Z: 7.5}, math3d.DegToRad(45), 16.0/9.0, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.4, Z: 0}, math3d.Vec3Up())
	return scene, cam
}

func renderSceneInternal(t *testing.T, scene *Scene, cam *scene3d.Camera, opts CameraRenderOptions, useTree bool) ([]math3d.Vec3, time.Duration) {
	t.Helper()
	rt := pathTracer(scene)
	rt.links = newLightLinks(scene)
	if useTree {
		rt.lightTree = buildLightTreeWithThreshold(scene.Lights, rt.links, 0)
	}
	invVP, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("singular camera matrix")
	}
	lens := newCameraLens(cam, invVP, opts)
	pix := make([]math3d.Vec3, opts.Width*opts.Height)
	start := time.Now()
	for y := range opts.Height {
		for x := range opts.Width {
			pix[y*opts.Width+x] = rt.renderPixel(invVP, x, y, opts, &lens, nil)
		}
	}
	return pix, time.Since(start)
}

func meanRGB(pix []math3d.Vec3) math3d.Vec3 {
	var sx, sy, sz float64
	for _, c := range pix {
		sx += float64(c.X)
		sy += float64(c.Y)
		sz += float64(c.Z)
	}
	inv := 1.0 / float64(len(pix))
	return math3d.Vec3{X: float32(sx * inv), Y: float32(sy * inv), Z: float32(sz * inv)}
}

func TestLightTreeUnbiasedness256LightsAndSpeedup(t *testing.T) {
	scene, cam := makeManyPointLightsScene(256)
	opts := CameraRenderOptions{
		Width:   24,
		Height:  16,
		Samples: 64,
		Bounces: 1,
		Seed:    7,
		Workers: 1,
	}

	gotTree, durTree := renderSceneInternal(t, scene, cam, opts, true)
	gotRef, durRef := renderSceneInternal(t, scene, cam, opts, false)

	meanTree := meanRGB(gotTree)
	meanRef := meanRGB(gotRef)
	for ch, pair := range [][2]float32{{meanTree.X, meanRef.X}, {meanTree.Y, meanRef.Y}, {meanTree.Z, meanRef.Z}} {
		if !(pair[1] > 0.05) {
			t.Fatalf("channel %d reference mean too dark: %v", ch, pair[1])
		}
		rel := math.Abs(float64(pair[0]-pair[1])) / float64(pair[1])
		if !(rel <= 0.03) {
			t.Fatalf("256-light channel %d mean mismatch: tree=%v ref=%v (rel=%.4f > 0.03)", ch, pair[0], pair[1], rel)
		}
	}
	t.Logf("256 lights @ %dx%d %dspp: tree=%v ref=%v (%.1fx faster), meanTree=%v meanRef=%v",
		opts.Width, opts.Height, opts.Samples, durTree, durRef, float64(durRef)/float64(durTree), meanTree, meanRef)

	// Deterministic shadow-ray reduction check (immune to wall-clock / -race variance):
	// at Bounces=0 on a lit floor pixel, light tree traces 1 shadow ray per sample vs 256 for exhaustive.
	countShadowRays := func(useTree bool) int {
		rt := pathTracer(scene)
		if useTree {
			rt.lightTree = buildLightTreeWithThreshold(scene.Lights, nil, 0)
		}
		invVP, _ := cam.ViewProj().Inverse()
		qOpts := CameraRenderOptions{Width: 16, Height: 16, Samples: 4, Bounces: 0, Seed: 7, Workers: 1, HardwareShadows: true}
		lens := newCameraLens(cam, invVP, qOpts)
		shadows := 0
		q := &rayQuery{trace: func(r Ray, minT, maxT float32, kind rayKind) (Hit, bool) {
			if kind == visibilityRay {
				shadows++
				return Hit{}, rt.bvh.Occluded(r, minT, maxT)
			}
			return rt.bvh.Intersect(r, minT, maxT)
		}}
		rt.renderPixel(invVP, 8, 12, qOpts, &lens, q)
		return shadows
	}
	treeShadows := countShadowRays(true)
	refShadows := countShadowRays(false)
	if treeShadows != 4 || refShadows != 4*256 {
		t.Fatalf("shadow rays: tree=%d ref=%d, want tree=4 ref=%d", treeShadows, refShadows, 4*256)
	}
}

func TestLightTreePMFUnderflowAndNonFiniteInputs(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// Non-finite Radius / Direction / Right / Spread must be rejected without poisoning ancestor AABBs.
	bad := []StaticLight{
		{Kind: LightPoint, Position: math3d.Vec3{Y: 2}, Radius: nan, Color: math3d.Vec3One(), Intensity: 5},
		{Kind: LightPoint, Position: math3d.Vec3{Y: 2}, Radius: inf, Color: math3d.Vec3One(), Intensity: 5},
		{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: 0.5, Radius: nan, Color: math3d.Vec3One(), Intensity: 5},
		{Kind: LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: nan}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 5},
		{Kind: LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: inf}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 5},
		{Kind: LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 1, Spread: nan, Color: math3d.Vec3One(), Intensity: 5},
	}
	lights := append([]StaticLight{}, bad...)
	for i := range 10 {
		lights = append(lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i), Y: 2}, Color: math3d.Vec3One(), Intensity: 2})
	}
	tree := buildLightTree(lights, nil)
	if tree == nil {
		t.Fatal("expected non-nil lightTree")
	}
	for i := range bad {
		if tree.lightToLeaf[i] != -1 {
			t.Fatalf("bad light %d was included in tree at leaf %d", i, tree.lightToLeaf[i])
		}
	}
	if !isFiniteVec3(tree.nodes[0].bounds.Min) || !isFiniteVec3(tree.nodes[0].bounds.Max) {
		t.Fatalf("root AABB poisoned: %+v", tree.nodes[0].bounds)
	}

	// Extreme HDR dynamic range: pmf64 underflowing float32 must never return ok=true with pmf==0.
	extreme := make([]StaticLight, 12)
	extreme[0] = StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: 0, Y: 1, Z: 0}, Color: math3d.Vec3One(), Intensity: 1e35}
	for i := 1; i < len(extreme); i++ {
		extreme[i] = StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i) * 100, Y: 1, Z: 0}, Color: math3d.Vec3One(), Intensity: 1e-30}
	}
	et := buildLightTree(extreme, nil)
	if et == nil {
		t.Fatal("expected non-nil extreme lightTree")
	}
	ctx := lightTreeContext{pos: math3d.Vec3{}, n: math3d.Vec3{Y: 1}, hasNormal: true}
	for _, u := range []float32{0, 0.5, math.Nextafter32(1, 0)} {
		idx, pmf, ok := et.sample(&ctx, u)
		if ok && (!(pmf > 0) || !isFinite32(pmf)) {
			t.Fatalf("sample(u=%v) returned invalid pmf=%v for light %d", u, pmf, idx)
		}
	}
	for i := range extreme {
		p := et.pdf(i, &ctx)
		if !isFinite32(p) || !(p >= 0) {
			t.Fatalf("pdf(%d) = %v, want finite >= 0", i, p)
		}
	}
}

func BenchmarkLightTree256Lights(b *testing.B) {
	scene, cam := makeManyPointLightsScene(256)
	opts := CameraRenderOptions{Width: 16, Height: 12, Samples: 4, Bounces: 1, Seed: 7, Workers: 1}
	invVP, _ := cam.ViewProj().Inverse()
	lens := newCameraLens(cam, invVP, opts)

	for _, tc := range []struct {
		name    string
		useTree bool
	}{
		{"LightTree", true},
		{"Exhaustive", false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			rt := pathTracer(scene)
			if tc.useTree {
				rt.lightTree = buildLightTreeWithThreshold(scene.Lights, nil, 0)
			}
			b.ResetTimer()
			for range b.N {
				for y := range opts.Height {
					for x := range opts.Width {
						_ = rt.renderPixel(invVP, x, y, opts, &lens, nil)
					}
				}
			}
		})
	}
}

func TestLightTreeUnbiasedMISAreaAndSphereLights(t *testing.T) {
	// Glossy floor under 24 area + sphere lights: both NEE and BSDF-hit MIS contribute heavily.
	floor := lightTreeFloorQuad(8)
	lights := make([]StaticLight, 0, 24)
	for i := range 24 {
		gx, gz := i%6, i/6
		x := (float32(gx) - 2.5) * 1.6
		z := (float32(gz) - 1.5) * 1.6
		if i%2 == 0 {
			lights = append(lights, StaticLight{
				Kind:      LightArea,
				Position:  math3d.Vec3{X: x, Y: 2.5, Z: z},
				Direction: math3d.Vec3{Y: -1},
				Right:     math3d.Vec3{X: 1},
				Width:     0.7,
				Height:    0.7,
				Color:     math3d.Vec3{X: 1, Y: 0.9, Z: 0.8},
				Intensity: 1.5,
			})
		} else {
			lights = append(lights, StaticLight{
				Kind:      LightPoint,
				Position:  math3d.Vec3{X: x, Y: 2.0, Z: z},
				Radius:    0.25,
				Color:     math3d.Vec3{X: 0.8, Y: 0.9, Z: 1.0},
				Intensity: 1.5,
			})
		}
	}
	scene := &Scene{
		Meshes: []StaticMesh{
			{
				Object:   "glossy_floor",
				Mesh:     floor,
				World:    math3d.Mat4Identity(),
				Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Metallic: 0.5, Roughness: 0.15},
			},
		},
		Lights: lights,
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.5, Z: 6.5}, math3d.DegToRad(45), 16.0/9.0, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	opts := CameraRenderOptions{
		Width:   20,
		Height:  12,
		Samples: 128,
		Bounces: 2,
		Seed:    19,
		Workers: 1,
	}
	gotTree, _ := renderSceneInternal(t, scene, cam, opts, true)
	gotRef, _ := renderSceneInternal(t, scene, cam, opts, false)

	meanTree := meanRGB(gotTree)
	meanRef := meanRGB(gotRef)
	for ch, pair := range [][2]float32{{meanTree.X, meanRef.X}, {meanTree.Y, meanRef.Y}, {meanTree.Z, meanRef.Z}} {
		rel := math.Abs(float64(pair[0]-pair[1])) / float64(max(pair[1], 1e-4))
		if !(rel <= 0.04) {
			t.Fatalf("MIS area+sphere channel %d mean mismatch: tree=%v ref=%v (rel=%.4f > 0.04)", ch, pair[0], pair[1], rel)
		}
	}
}

func TestRenderCameraLightTreeSmallCountByteIdentical(t *testing.T) {
	// 1-light scene must bypass light tree (rt.lightTree == nil) and match exhaustive byte-for-byte.
	scene, cam := makeManyPointLightsScene(1)
	if tree := buildLightTree(scene.Lights, nil); tree != nil {
		t.Fatal("1-light scene unexpectedly built a lightTree")
	}
	opts := CameraRenderOptions{Width: 16, Height: 12, Samples: 8, Bounces: 1, Seed: 42, Workers: 1}
	gotDefault, _ := renderSceneInternal(t, scene, cam, opts, false)

	// Re-run via normal renderSceneCamera (buildLightTree returns nil for 1 light).
	img, err := renderSceneCamera(scene, cam, opts)
	if err != nil {
		t.Fatal(err)
	}
	for i, got := range img.Pix {
		want := gotDefault[i]
		if math.Float32bits(got.X) != math.Float32bits(want.X) ||
			math.Float32bits(got.Y) != math.Float32bits(want.Y) ||
			math.Float32bits(got.Z) != math.Float32bits(want.Z) {
			t.Fatalf("pixel %d bits differ: got %v want %v", i, got, want)
		}
	}
}

func TestRenderCameraLightTreeDeterminism(t *testing.T) {
	scene, cam := makeManyPointLightsScene(64)
	for _, sampler := range []CameraSampler{CameraSamplerIndependent, CameraSamplerSobol} {
		opts1 := CameraRenderOptions{Width: 24, Height: 16, Samples: 8, Bounces: 1, Seed: 99, Workers: 1, Sampler: sampler}
		opts4 := opts1
		opts4.Workers = 4

		a, err := renderSceneCamera(scene, cam, opts1)
		if err != nil {
			t.Fatal(err)
		}
		b, err := renderSceneCamera(scene, cam, opts4)
		if err != nil {
			t.Fatal(err)
		}
		c, err := renderSceneCamera(scene, cam, opts4)
		if err != nil {
			t.Fatal(err)
		}
		for i := range a.Pix {
			if math.Float32bits(a.Pix[i].X) != math.Float32bits(b.Pix[i].X) ||
				math.Float32bits(a.Pix[i].Y) != math.Float32bits(b.Pix[i].Y) ||
				math.Float32bits(a.Pix[i].Z) != math.Float32bits(b.Pix[i].Z) {
				t.Fatalf("sampler %v pixel %d differs between Workers=1 (%v) and Workers=4 (%v)", sampler, i, a.Pix[i], b.Pix[i])
			}
			if math.Float32bits(b.Pix[i].X) != math.Float32bits(c.Pix[i].X) ||
				math.Float32bits(b.Pix[i].Y) != math.Float32bits(c.Pix[i].Y) ||
				math.Float32bits(b.Pix[i].Z) != math.Float32bits(c.Pix[i].Z) {
				t.Fatalf("sampler %v pixel %d differs across repeated runs", sampler, i)
			}
		}
	}
}
