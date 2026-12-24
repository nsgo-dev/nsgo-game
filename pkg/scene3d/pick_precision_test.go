package scene3d_test

import (
	"math"
	"math/rand"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func vec3Approx(a, b math3d.Vec3, eps float32) bool {
	return a.Sub(b).Len() <= eps
}

func vec2Approx(a, b math3d.Vec2, eps float32) bool {
	dx, dy := a.X-b.X, a.Y-b.Y
	return float32(math.Sqrt(float64(dx*dx+dy*dy))) <= eps
}

func TestMeshColliderBarycentricAndUV(t *testing.T) {
	v0 := math3d.Vec3{X: 0, Y: 0, Z: 0}
	v1 := math3d.Vec3{X: 2, Y: 0, Z: 0}
	v2 := math3d.Vec3{X: 0, Y: 2, Z: 0}
	uv0 := math3d.Vec2{X: 0.1, Y: 0.2}
	uv1 := math3d.Vec2{X: 0.9, Y: 0.2}
	uv2 := math3d.Vec2{X: 0.1, Y: 0.8}

	sc := scene3d.NewScene()
	n := scene3d.NewNode("tri")
	n.SetCollider(&scene3d.MeshCollider{
		Triangles: []math3d.Vec3{v0, v1, v2},
		UVs:       []math3d.Vec2{uv0, uv1, uv2},
	})
	_ = sc.Add(n)
	sc.UpdateTransforms()

	wantU, wantV := float32(0.3), float32(0.45)
	wantW0 := 1 - wantU - wantV
	target := v0.Scale(wantW0).Add(v1.Scale(wantU)).Add(v2.Scale(wantV))
	wantUV := math3d.Vec2{
		X: wantW0*uv0.X + wantU*uv1.X + wantV*uv2.X,
		Y: wantW0*uv0.Y + wantU*uv1.Y + wantV*uv2.Y,
	}

	ray := math3d.Ray{
		Origin: math3d.Vec3{X: target.X, Y: target.Y, Z: 5},
		Dir:    math3d.Vec3{Z: -1},
	}
	hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
	if !ok {
		t.Fatal("expected triangle hit")
	}
	if !hit.HasBarycentric {
		t.Fatal("expected HasBarycentric == true")
	}
	if !vec2Approx(hit.Barycentric, math3d.Vec2{X: wantU, Y: wantV}, 1e-5) {
		t.Fatalf("Barycentric = %v, want (%v, %v)", hit.Barycentric, wantU, wantV)
	}
	if !hit.HasUV {
		t.Fatal("expected HasUV == true")
	}
	if !vec2Approx(hit.UV, wantUV, 1e-5) {
		t.Fatalf("UV = %v, want %v", hit.UV, wantUV)
	}
	if hit.TriangleIndex != 0 || hit.ElementIndex != 0 {
		t.Fatalf("TriangleIndex=%d ElementIndex=%d, want 0", hit.TriangleIndex, hit.ElementIndex)
	}
	if hit.InstanceID != -1 {
		t.Fatalf("InstanceID = %d, want -1 for non-instanced hit", hit.InstanceID)
	}
	if !vec3Approx(hit.Point, target, 1e-5) {
		t.Fatalf("Point = %v, want %v", hit.Point, target)
	}
	if !vec3Approx(hit.Normal, math3d.Vec3{Z: 1}, 1e-5) {
		t.Fatalf("Normal = %v, want (0,0,1)", hit.Normal)
	}

	// Collider without UVs reports HasUV == false while preserving barycentrics.
	n.SetCollider(&scene3d.MeshCollider{Triangles: []math3d.Vec3{v0, v1, v2}})
	hit2, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
	if !ok || !hit2.HasBarycentric || hit2.HasUV || hit2.InstanceID != -1 {
		t.Fatalf("no-UV hit: %+v ok=%v", hit2, ok)
	}
}

func TestMeshColliderCullBackfacesAndMirroredAndSmallScale(t *testing.T) {
	tris := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
	}

	cases := []struct {
		name         string
		scale        math3d.Vec3
		frontOrigin  math3d.Vec3
		frontDir     math3d.Vec3
		backOrigin   math3d.Vec3
		backDir      math3d.Vec3
		wantNormal   math3d.Vec3
	}{
		{
			name:        "unit_normal",
			scale:       math3d.Vec3{X: 1, Y: 1, Z: 1},
			frontOrigin: math3d.Vec3{X: 0.25, Y: 0.25, Z: 5},
			frontDir:    math3d.Vec3{Z: -1},
			backOrigin:  math3d.Vec3{X: 0.25, Y: 0.25, Z: -5},
			backDir:     math3d.Vec3{Z: 1},
			wantNormal:  math3d.Vec3{Z: 1},
		},
		{
			name:        "mirrored_x",
			scale:       math3d.Vec3{X: -1, Y: 1, Z: 1},
			frontOrigin: math3d.Vec3{X: -0.25, Y: 0.25, Z: 5},
			frontDir:    math3d.Vec3{Z: -1},
			backOrigin:  math3d.Vec3{X: -0.25, Y: 0.25, Z: -5},
			backDir:     math3d.Vec3{Z: 1},
			wantNormal:  math3d.Vec3{Z: 1},
		},
		{
			name:        "mirrored_z",
			scale:       math3d.Vec3{X: 1, Y: 1, Z: -1},
			frontOrigin: math3d.Vec3{X: 0.25, Y: 0.25, Z: -5},
			frontDir:    math3d.Vec3{Z: 1},
			backOrigin:  math3d.Vec3{X: 0.25, Y: 0.25, Z: 5},
			backDir:     math3d.Vec3{Z: -1},
			wantNormal:  math3d.Vec3{Z: -1},
		},
		{
			name:        "tiny_scale_0.001",
			scale:       math3d.Vec3{X: 0.001, Y: 0.001, Z: 0.001},
			frontOrigin: math3d.Vec3{X: 0.00025, Y: 0.00025, Z: 1},
			frontDir:    math3d.Vec3{Z: -1},
			backOrigin:  math3d.Vec3{X: 0.00025, Y: 0.00025, Z: -1},
			backDir:     math3d.Vec3{Z: 1},
			wantNormal:  math3d.Vec3{Z: 1},
		},
		{
			name:        "tiny_mirrored_scale_0.0001",
			scale:       math3d.Vec3{X: -0.0001, Y: 0.0001, Z: 0.0001},
			frontOrigin: math3d.Vec3{X: -0.000025, Y: 0.000025, Z: 1},
			frontDir:    math3d.Vec3{Z: -1},
			backOrigin:  math3d.Vec3{X: -0.000025, Y: 0.000025, Z: -1},
			backDir:     math3d.Vec3{Z: 1},
			wantNormal:  math3d.Vec3{Z: 1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc := scene3d.NewScene()
			node := scene3d.NewNode(tc.name)
			node.SetScale(tc.scale)
			mc := &scene3d.MeshCollider{Triangles: tris, CullBackfaces: true}
			node.SetCollider(mc)
			_ = sc.Add(node)
			sc.UpdateTransforms()

			frontRay := math3d.Ray{Origin: tc.frontOrigin, Dir: tc.frontDir}
			hit, ok := sc.RaycastFirst(frontRay, scene3d.LayerAll)
			if !ok {
				t.Fatalf("expected front-face hit with CullBackfaces=true")
			}
			if !vec3Approx(hit.Normal, tc.wantNormal, 1e-4) {
				t.Fatalf("Normal = %v, want %v", hit.Normal, tc.wantNormal)
			}
			if !(frontRay.Dir.Dot(hit.Normal) < 0) {
				t.Fatalf("front hit normal %v does not oppose ray dir %v", hit.Normal, frontRay.Dir)
			}

			backRay := math3d.Ray{Origin: tc.backOrigin, Dir: tc.backDir}
			if hitBack, ok := sc.RaycastFirst(backRay, scene3d.LayerAll); ok {
				t.Fatalf("expected back-face ray to be culled, got %+v", hitBack)
			}

			// Double-sided must hit from the back as well.
			mc.CullBackfaces = false
			if _, ok := sc.RaycastFirst(backRay, scene3d.LayerAll); !ok {
				t.Fatalf("expected back-face hit with CullBackfaces=false")
			}
		})
	}
}

func TestMeshColliderFlatAxisAlignedQuadBoundary(t *testing.T) {
	// Flat quad lying strictly in Z = 0 with 16 triangles (triggers BVH).
	var tris []math3d.Vec3
	for gx := range 4 {
		for gy := range 4 {
			x0, y0 := float32(gx), float32(gy)
			x1, y1 := x0+1, y0+1
			tris = append(tris,
				math3d.Vec3{X: x0, Y: y0, Z: 0},
				math3d.Vec3{X: x1, Y: y0, Z: 0},
				math3d.Vec3{X: x1, Y: y1, Z: 0},
				math3d.Vec3{X: x0, Y: y0, Z: 0},
				math3d.Vec3{X: x1, Y: y1, Z: 0},
				math3d.Vec3{X: x0, Y: y1, Z: 0},
			)
		}
	}
	mc := &scene3d.MeshCollider{Triangles: tris}
	if mc.TriangleBVHNodeCount() == 0 {
		t.Fatal("expected local triangle BVH to be built")
	}

	// Strictly axis-aligned ray (dir.X == 0, dir.Y == 0) hitting exact cell boundary.
	for _, pt := range []math3d.Vec2{{X: 0, Y: 0}, {X: 2, Y: 2}, {X: 4, Y: 4}, {X: 1.5, Y: 3.0}} {
		ray := math3d.Ray{Origin: math3d.Vec3{X: pt.X, Y: pt.Y, Z: 3}, Dir: math3d.Vec3{Z: -1}}
		ch, ok := mc.IntersectRayDetail(ray, math3d.Mat4Identity())
		if !ok {
			t.Fatalf("axis-aligned ray at %v missed flat quad BVH", pt)
		}
		if !(math.Abs(float64(ch.T-3)) <= 1e-4) {
			t.Fatalf("T = %v, want 3", ch.T)
		}
	}
}

func TestMeshColliderLargeBVHParityAndInvalidation(t *testing.T) {
	// Build a 12,800-triangle wavy terrain grid (80 x 80 quads * 2 tris).
	const grid = 80
	tris := make([]math3d.Vec3, 0, grid*grid*2*3)
	uvs := make([]math3d.Vec2, 0, grid*grid*2*3)
	height := func(x, z int) float32 {
		fx := float64(x) * 0.25
		fz := float64(z) * 0.25
		return float32(math.Sin(fx)*math.Cos(fz)*0.5 + math.Sin(fx*0.5+fz*0.3)*0.25)
	}
	for gx := range grid {
		for gz := range grid {
			x0, z0 := float32(gx)*0.1, float32(gz)*0.1
			x1, z1 := float32(gx+1)*0.1, float32(gz+1)*0.1
			p00 := math3d.Vec3{X: x0, Y: height(gx, gz), Z: z0}
			p10 := math3d.Vec3{X: x1, Y: height(gx+1, gz), Z: z0}
			p11 := math3d.Vec3{X: x1, Y: height(gx+1, gz+1), Z: z1}
			p01 := math3d.Vec3{X: x0, Y: height(gx, gz+1), Z: z1}

			u0, v0 := float32(gx)/grid, float32(gz)/grid
			u1, v1 := float32(gx+1)/grid, float32(gz+1)/grid
			t00, t10, t11, t01 := math3d.Vec2{X: u0, Y: v0}, math3d.Vec2{X: u1, Y: v0}, math3d.Vec2{X: u1, Y: v1}, math3d.Vec2{X: u0, Y: v1}

			tris = append(tris, p00, p01, p11, p00, p11, p10)
			uvs = append(uvs, t00, t01, t11, t00, t11, t10)
		}
	}
	if len(tris)/3 != 12800 {
		t.Fatalf("tri count = %d, want 12800", len(tris)/3)
	}

	mc := &scene3d.MeshCollider{Triangles: tris, UVs: uvs}
	if nodes := mc.TriangleBVHNodeCount(); nodes < 1000 {
		t.Fatalf("expected multi-level triangle BVH for 12800 tris, got %d nodes", nodes)
	}

	worldMat := math3d.Translate(math3d.Vec3{X: -4, Y: 1, Z: -4}).Mul(math3d.RotateY(0.35)).Mul(math3d.Scale(math3d.Vec3{X: 1.2, Y: 0.8, Z: 1.5}))
	invWorld, ok := worldMat.Inverse()
	if !ok {
		t.Fatal("worldMat not invertible")
	}

	// Brute-force oracle in local space.
	bruteForce := func(worldRay math3d.Ray) (float32, int, bool) {
		lr := math3d.Ray{Origin: invWorld.TransformPoint(worldRay.Origin), Dir: invWorld.TransformDir(worldRay.Dir)}
		bestT := float32(math.Inf(1))
		bestTri := -1
		for i := 0; i < len(tris); i += 3 {
			tHit, _, _, hit := lr.IntersectTriangle(tris[i], tris[i+1], tris[i+2])
			if hit && tHit < bestT {
				bestT = tHit
				bestTri = i / 3
			}
		}
		return bestT, bestTri, bestTri >= 0
	}

	rng := rand.New(rand.NewSource(4287))
	hitsChecked := 0
	for i := range 80 {
		ox := (rng.Float32()*12 - 6)
		oz := (rng.Float32()*12 - 6)
		dir := math3d.Vec3{X: rng.Float32()*0.6 - 0.3, Y: -1, Z: rng.Float32()*0.6 - 0.3}.Norm()
		ray := math3d.Ray{Origin: math3d.Vec3{X: ox, Y: 8, Z: oz}, Dir: dir}

		got, gotOK := mc.IntersectRayDetail(ray, worldMat)
		wantT, wantTri, wantOK := bruteForce(ray)
		if gotOK != wantOK {
			t.Fatalf("ray %d: gotOK=%v wantOK=%v", i, gotOK, wantOK)
		}
		if gotOK {
			hitsChecked++
			if !(math.Abs(float64(got.T-wantT)) <= 1e-4) {
				t.Fatalf("ray %d: T=%v want=%v (tri %d vs %d)", i, got.T, wantT, got.TriangleIndex, wantTri)
			}
			if !got.HasUV || !got.HasBarycentric {
				t.Fatalf("ray %d: missing UV/barycentrics: %+v", i, got)
			}
		}
	}
	if hitsChecked < 15 {
		t.Fatalf("expected >= 15 hits across random rays, got %d", hitsChecked)
	}

	// Verify SetTriangles invalidates the cached BVH.
	shifted := make([]math3d.Vec3, len(tris))
	for i, p := range tris {
		shifted[i] = p.Add(math3d.Vec3{Y: 20})
	}
	mc.SetTriangles(shifted)
	ray := math3d.Ray{Origin: math3d.Vec3{X: 2, Y: 30, Z: 2}, Dir: math3d.Vec3{Y: -1}}
	hit, ok := mc.IntersectRayDetail(ray, math3d.Mat4Identity())
	if !ok {
		t.Fatal("expected hit on shifted mesh after SetTriangles")
	}
	if pt := ray.At(hit.T); !(pt.Y >= 18) {
		t.Fatalf("expected hit near shifted Y~20, got %v", pt)
	}
}

type nonComparableCollider struct {
	box math3d.AABB
	tag []byte // makes value type non-comparable
}

func (c nonComparableCollider) LocalBounds() math3d.AABB { return c.box }
func (c nonComparableCollider) IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	inv, ok := worldMat.Inverse()
	if !ok {
		return 0, math3d.Vec3{}, -1, false
	}
	lr := worldRay.Transform(inv)
	t, _, hit := lr.IntersectAABB(c.box)
	if !hit {
		return 0, math3d.Vec3{}, -1, false
	}
	return t, math3d.Vec3{Z: 1}, -1, true
}

func TestLineAndPointBVHNonUniformScaleDiagonalAngularThreshold(t *testing.T) {
	// Scale(1, 10, 1) with diagonal ray and AngularThreshold = 1.0 over >= 8 items
	// previously computed tProj in local space instead of world space, causing BVH false misses.
	scaleMat := math3d.Scale(math3d.Vec3{X: 1, Y: 10, Z: 1})
	pts := make([]math3d.Vec3, 12)
	for i := range pts {
		pts[i] = math3d.Vec3{X: float32(i)*2 - 10, Y: 1.0, Z: 0}
	}
	// Target point 8 is at local (6, 1, 0) -> world (6, 10, 0).
	// Diagonal ray starts at (0, 0, 5) toward (1, 1, -0.5).Norm(); at world point (6, 10, 0),
	// world t > 10 so tol = 1.0 * t > 10 easily covers the point, whereas localRay.Dir
	// has Y divided by 10.
	ray := math3d.Ray{
		Origin: math3d.Vec3{X: 0, Y: 0, Z: 5},
		Dir:    math3d.Vec3{X: 0.4, Y: 0.9, Z: -0.2}.Norm(),
	}

	pc := &scene3d.PointCloudCollider{Points: pts, AngularThreshold: 1.0}
	if _, ok := pc.IntersectRayDetail(ray, scaleMat); !ok {
		t.Fatal("PointCloudCollider BVH missed under Scale(1,10,1) + diagonal ray + AngularThreshold=1.0")
	}

	lc := &scene3d.LineCollider{Points: pts, Topology: scene3d.LineStrip, AngularThreshold: 1.0}
	if _, ok := lc.IntersectRayDetail(ray, scaleMat); !ok {
		t.Fatal("LineCollider BVH missed under Scale(1,10,1) + diagonal ray + AngularThreshold=1.0")
	}
}

func TestSceneBroadPhaseMatchesNarrowPhaseForScaledLineAndPointCloud(t *testing.T) {
	// 1) LineCollider with Scale(0.1, 0.1, 0.1) and world Threshold = 0.5:
	// world segment is [0,0,0]..[0.1,0,0], ray passes 0.35 away in Y (within 0.5 world threshold,
	// well outside 0.1*0.5 = 0.05 if Threshold had been scaled down in LocalBounds!).
	sc := scene3d.NewScene()
	lineNode := scene3d.NewNode("scaled_line")
	lineNode.SetScale(math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1})
	lineNode.SetCollider(scene3d.NewLineCollider([]math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}}, scene3d.LineList, 0.5))
	_ = sc.Add(lineNode)
	sc.UpdateTransforms()

	lineRay := math3d.Ray{Origin: math3d.Vec3{X: 0.05, Y: 0.35, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	hit, ok := sc.RaycastFirst(lineRay, scene3d.LayerAll)
	if !ok || hit.Node != lineNode || hit.ElementIndex != 0 {
		t.Fatalf("Scene.RaycastFirst on Scale(0.1) LineCollider = (%+v, %v), want hit on scaled_line", hit, ok)
	}

	// 2) PointCloudCollider with Scale(4, 1, 1) and per-point Radii = 0.35:
	// Point at local (1, 0, 0) -> world (4, 0, 0) with isotropic world radius 0.35*4 = 1.4.
	// Ray at (4, 1.1, 5) passes 1.1 away along Y (outside LocalBounds Y=0.35 if transformed directly!).
	sc2 := scene3d.NewScene()
	ptNode := scene3d.NewNode("scaled_points")
	ptNode.SetScale(math3d.Vec3{X: 4, Y: 1, Z: 1})
	ptNode.SetCollider(&scene3d.PointCloudCollider{
		Points:    []math3d.Vec3{{X: 1, Y: 0, Z: 0}},
		Radii:     []float32{0.35},
		Threshold: 0.02,
	})
	_ = sc2.Add(ptNode)
	sc2.UpdateTransforms()

	ptRay := math3d.Ray{Origin: math3d.Vec3{X: 4, Y: 1.1, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	hit2, ok := sc2.RaycastFirst(ptRay, scene3d.LayerAll)
	if !ok || hit2.Node != ptNode || hit2.ElementIndex != 0 {
		t.Fatalf("Scene.RaycastFirst on Scale(4,1,1) PointCloudCollider = (%+v, %v), want hit on scaled_points", hit2, ok)
	}
}

func TestAnisotropicScaleNormalsPixelThresholdAndEdgeCases(t *testing.T) {
	// Strongly anisotropic invertible scale: Scale(1000, 0.001, 0.001) and mirrored variant.
	tri := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
	}
	mc := &scene3d.MeshCollider{Triangles: tri, CullBackfaces: true}
	for _, sx := range []float32{1000, -1000} {
		m := math3d.Scale(math3d.Vec3{X: sx, Y: 0.001, Z: 0.001})
		ray := math3d.Ray{Origin: math3d.Vec3{X: sx * 0.25, Y: 0.00025, Z: 5}, Dir: math3d.Vec3{Z: -1}}
		ch, ok := mc.IntersectRayDetail(ray, m)
		if !ok {
			t.Fatalf("anisotropic scale sx=%v missed", sx)
		}
		if !vec3Approx(ch.Normal, math3d.Vec3{Z: 1}, 1e-4) {
			t.Fatalf("anisotropic scale sx=%v Normal = %v, want (0,0,1)", sx, ch.Normal)
		}
	}

	// PixelPickThreshold: Asymmetric perspective and FOVY >= pi guard.
	asymCam := &scene3d.Camera{
		Projection: scene3d.AsymmetricPerspectiveProjection(-0.5, 0.5, -0.2, 0.8, 0.1, 100),
	}
	wTh, aTh := scene3d.PixelPickThreshold(asymCam, 10, 200)
	if wTh != 0 || !(math.Abs(float64(aTh-0.05)) <= 1e-5) {
		t.Fatalf("asymmetric PixelPickThreshold = (%v, %v), want (0, 0.05)", wTh, aTh)
	}
	badCam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math.Pi, 1, 0.1, 100)
	if w, a := scene3d.PixelPickThreshold(badCam, 5, 100); w != 0 || a != 0 {
		t.Fatalf("FOVY=pi PixelPickThreshold = (%v, %v), want (0, 0)", w, a)
	}

	// Non-comparable value-type Collider inside InstancedCollider must not panic.
	nc := nonComparableCollider{
		box: math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		tag: []byte("ok"),
	}
	ic := scene3d.NewInstancedColliderFromTransforms(nc, []math3d.Mat4{math3d.Mat4Identity()})
	_ = ic.LocalBounds()
	hit, ok := ic.IntersectRayDetail(math3d.Ray{Origin: math3d.Vec3{Z: 5}, Dir: math3d.Vec3{Z: -1}}, math3d.Mat4Identity())
	if !ok || hit.InstanceID != 0 {
		t.Fatalf("non-comparable InstancedCollider hit = (%+v, %v), want InstanceID=0", hit, ok)
	}

	// Partial UVs slice shorter than Triangles must report HasUV == false consistently.
	mcPartialUV := &scene3d.MeshCollider{
		Triangles: append(tri, math3d.Vec3{X: 2, Y: 0, Z: 0}, math3d.Vec3{X: 3, Y: 0, Z: 0}, math3d.Vec3{X: 2, Y: 1, Z: 0}),
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}}, // only 1 triangle of UVs for 2 triangles
	}
	pHit, ok := mcPartialUV.IntersectRayDetail(math3d.Ray{Origin: math3d.Vec3{X: 0.25, Y: 0.25, Z: 5}, Dir: math3d.Vec3{Z: -1}}, math3d.Mat4Identity())
	if !ok || pHit.HasUV {
		t.Fatalf("partial UVs hit = (%+v, %v), want ok=true HasUV=false", pHit, ok)
	}

	// All-NaN mesh (>= 8 tris) caches empty BVH without error or panic.
	nanTris := make([]math3d.Vec3, 30)
	for i := range nanTris {
		nanTris[i] = math3d.Vec3{X: float32(math.NaN())}
	}
	mcNaN := &scene3d.MeshCollider{Triangles: nanTris}
	if mcNaN.TriangleBVHNodeCount() != 0 {
		t.Fatal("expected 0 BVH nodes for all-NaN mesh")
	}
	if _, ok := mcNaN.IntersectRayDetail(math3d.Ray{Origin: math3d.Vec3{Z: 5}, Dir: math3d.Vec3{Z: -1}}, math3d.Mat4Identity()); ok {
		t.Fatal("expected miss on all-NaN mesh")
	}
}

func TestInstancedColliderExactInstanceIDAndFiltering(t *testing.T) {
	// Unit front-facing quad centered at origin in XY plane.
	base := &scene3d.MeshCollider{
		Triangles: []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: 0.5, Z: 0},
			{X: -0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: 0.5, Z: 0}, {X: -0.5, Y: 0.5, Z: 0},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1},
			{X: 0, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		CullBackfaces: true,
	}

	const count = 40
	transforms := make([]math3d.Mat4, count)
	visible := make([]bool, count)
	for i := range count {
		x := float32(i) * 2.0
		sx := float32(1)
		if i%5 == 0 {
			sx = -1 // mirrored instance!
		}
		transforms[i] = math3d.Translate(math3d.Vec3{X: x, Y: 0, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: sx, Y: 1, Z: 1}))
		visible[i] = true
	}
	// Hide instance 7; make instance 11 singular (zero scale); make instance 13 NaN.
	visible[7] = false
	transforms[11] = math3d.Scale(math3d.Vec3{X: 0, Y: 1, Z: 1})
	transforms[13][12] = float32(math.NaN())

	ic := scene3d.NewInstancedColliderFromTransforms(base, transforms)
	ic.SetVisible(visible)

	sc := scene3d.NewScene()
	node := scene3d.NewNode("props")
	node.SetPosition(math3d.Vec3{Y: 2})
	node.SetCollider(ic)
	_ = sc.Add(node)
	sc.UpdateTransforms()

	for _, idx := range []int{0, 5, 10, 22, 39} {
		ray := math3d.Ray{Origin: math3d.Vec3{X: float32(idx) * 2.0, Y: 2, Z: 5}, Dir: math3d.Vec3{Z: -1}}
		hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
		if !ok {
			t.Fatalf("instance %d missed", idx)
		}
		if hit.InstanceID != idx {
			t.Fatalf("instance %d: got InstanceID=%d", idx, hit.InstanceID)
		}
		if !hit.HasUV || !vec2Approx(hit.UV, math3d.Vec2{X: 0.5, Y: 0.5}, 1e-4) {
			t.Fatalf("instance %d: UV=%v HasUV=%v, want (0.5,0.5)", idx, hit.UV, hit.HasUV)
		}
		if !vec3Approx(hit.Normal, math3d.Vec3{Z: 1}, 1e-4) {
			t.Fatalf("instance %d: Normal=%v, want (0,0,1)", idx, hit.Normal)
		}
	}

	// Hidden, singular, and NaN instances must be skipped cleanly.
	for _, skip := range []int{7, 11, 13} {
		ray := math3d.Ray{Origin: math3d.Vec3{X: float32(skip) * 2.0, Y: 2, Z: 5}, Dir: math3d.Vec3{Z: -1}}
		if hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll); ok {
			t.Fatalf("skipped instance %d unexpectedly hit: %+v", skip, hit)
		}
	}
}

func TestLineColliderTopologiesThresholdAndBVH(t *testing.T) {
	// LineStrip with 3 segments plus a degenerate zero-length segment.
	lc := scene3d.NewLineCollider([]math3d.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 2, Y: 0, Z: 0},
		{X: 2, Y: 0, Z: 0}, // degenerate segment 1
		{X: 2, Y: 2, Z: 0}, // segment 2
	}, scene3d.LineStrip, 0.1)

	sc := scene3d.NewScene()
	n := scene3d.NewNode("polyline")
	n.SetCollider(lc)
	_ = sc.Add(n)
	sc.UpdateTransforms()

	// Hit segment 0 at midpoint (x=1, y=0.05 within threshold 0.1).
	ray := math3d.Ray{Origin: math3d.Vec3{X: 1.0, Y: 0.05, Z: 4}, Dir: math3d.Vec3{Z: -1}}
	hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
	if !ok {
		t.Fatal("expected hit on line segment 0")
	}
	if hit.TriangleIndex != 0 || hit.ElementIndex != 0 || hit.InstanceID != -1 {
		t.Fatalf("segment 0 indices = (tri=%d elem=%d inst=%d), want (0, 0, -1)", hit.TriangleIndex, hit.ElementIndex, hit.InstanceID)
	}
	if !hit.HasBarycentric || !(math.Abs(float64(hit.Barycentric.X-0.5)) <= 1e-4) {
		t.Fatalf("Barycentric = %v Has=%v, want X=0.5", hit.Barycentric, hit.HasBarycentric)
	}
	if !(math.Abs(float64(hit.T-4)) <= 1e-4) {
		t.Fatalf("T = %v, want 4", hit.T)
	}

	// Hit segment 2 at t_seg = 0.75 (y = 1.5).
	ray2 := math3d.Ray{Origin: math3d.Vec3{X: 2.04, Y: 1.5, Z: 4}, Dir: math3d.Vec3{Z: -1}}
	hit2, ok := sc.RaycastFirst(ray2, scene3d.LayerAll)
	if !ok || hit2.ElementIndex != 2 || !(math.Abs(float64(hit2.Barycentric.X-0.75)) <= 1e-4) {
		t.Fatalf("segment 2 hit = %+v ok=%v, want elem=2 tSeg=0.75", hit2, ok)
	}

	// Miss outside threshold.
	missRay := math3d.Ray{Origin: math3d.Vec3{X: 1.0, Y: 0.25, Z: 4}, Dir: math3d.Vec3{Z: -1}}
	if hitM, ok := sc.RaycastFirst(missRay, scene3d.LayerAll); ok {
		t.Fatalf("expected miss outside threshold, got %+v", hitM)
	}

	// LineLoop closing segment (points 2 -> 0) and screen-space angular threshold.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	_, angTh := scene3d.PixelPickThreshold(cam, 8, 200)
	if !(angTh > 0) {
		t.Fatalf("expected positive angular threshold, got %v", angTh)
	}
	loop := &scene3d.LineCollider{
		Points:           []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0}, {X: 0, Y: 2, Z: 0}},
		Topology:         scene3d.LineLoop,
		AngularThreshold: angTh,
	}
	// Closing segment 2 connects (0,2,0) -> (0,0,0). At z=0 from z=10, dist=10, tol = angTh*10 ~ 0.46.
	loopRay := math3d.Ray{Origin: math3d.Vec3{X: -0.2, Y: 1.0, Z: 10}, Dir: math3d.Vec3{Z: -1}}
	ch, ok := loop.IntersectRayDetail(loopRay, math3d.Mat4Identity())
	if !ok || ch.ElementIndex != 2 {
		t.Fatalf("closing segment hit = %+v ok=%v, want elem=2", ch, ok)
	}

	// Large polyline (64 segments) exercising local segment BVH + NaN guard.
	bigPts := make([]math3d.Vec3, 66)
	for i := range 65 {
		bigPts[i] = math3d.Vec3{X: float32(i) * 0.5, Y: float32(i%2) * 0.2, Z: 0}
	}
	bigPts[65] = math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: 0}
	bigLC := scene3d.NewLineCollider(bigPts, scene3d.LineStrip, 0.08)
	bRay := math3d.Ray{Origin: math3d.Vec3{X: 15.25, Y: 0.1, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	bHit, ok := bigLC.IntersectRayDetail(bRay, math3d.Mat4Identity())
	if !ok || bHit.ElementIndex != 30 {
		t.Fatalf("large polyline hit = %+v ok=%v, want elem=30", bHit, ok)
	}
}

func TestPointCloudColliderRadiiBVHAndInstancing(t *testing.T) {
	const nPts = 64
	pts := make([]math3d.Vec3, nPts)
	radii := make([]float32, nPts)
	for i := range nPts {
		pts[i] = math3d.Vec3{X: float32(i%8) * 1.5, Y: float32(i/8) * 1.5, Z: 0}
		radii[i] = 0.05
	}
	radii[19] = 0.35 // larger point at (3*1.5=4.5, 2*1.5=3.0)
	pts[63] = math3d.Vec3{X: float32(math.NaN())}

	pc := &scene3d.PointCloudCollider{
		Points:    pts,
		Radii:     radii,
		Threshold: 0.02,
	}

	sc := scene3d.NewScene()
	node := scene3d.NewNode("cloud")
	node.SetCollider(pc)
	_ = sc.Add(node)
	sc.UpdateTransforms()

	// Ray offset by 0.25 from point 19: hits because radii[19]+Threshold = 0.37.
	ray := math3d.Ray{Origin: math3d.Vec3{X: 4.75, Y: 3.0, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
	if !ok {
		t.Fatal("expected hit on enlarged point 19")
	}
	if hit.ElementIndex != 19 || hit.TriangleIndex != -1 || hit.InstanceID != -1 {
		t.Fatalf("point 19 hit indices = (elem=%d tri=%d inst=%d), want (19, -1, -1)", hit.ElementIndex, hit.TriangleIndex, hit.InstanceID)
	}

	// Same 0.25 offset on normal point 18 (r=0.07) must miss.
	missRay := math3d.Ray{Origin: math3d.Vec3{X: 3.25, Y: 3.0, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	if hitM, ok := sc.RaycastFirst(missRay, scene3d.LayerAll); ok {
		t.Fatalf("expected miss on point 18, got %+v", hitM)
	}

	// Non-uniform scale must still hit enlarged point radius via conservative BVH expansion.
	nonUni := math3d.Scale(math3d.Vec3{X: 4, Y: 1, Z: 1})
	// Point 19 moves to X = 4.5*4 = 18, Y = 3, world radius = 0.35*4 + 0.02 = 1.42.
	nuRay := math3d.Ray{Origin: math3d.Vec3{X: 18, Y: 4.1, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	nuHit, ok := pc.IntersectRayDetail(nuRay, nonUni)
	if !ok || nuHit.ElementIndex != 19 {
		t.Fatalf("non-uniform scale point hit = %+v ok=%v, want elem=19", nuHit, ok)
	}

	// Composing PointCloudCollider inside InstancedCollider preserves both InstanceID and ElementIndex.
	ic := scene3d.NewInstancedColliderFromTransforms(pc, []math3d.Mat4{
		math3d.Translate(math3d.Vec3{Z: -10}),
		math3d.Translate(math3d.Vec3{Z: 0}),
	})
	compHit, ok := ic.IntersectRayDetail(ray, math3d.Mat4Identity())
	if !ok || compHit.InstanceID != 1 || compHit.ElementIndex != 19 {
		t.Fatalf("instanced point cloud hit = %+v ok=%v, want InstanceID=1 ElementIndex=19", compHit, ok)
	}
}

func TestNonInstancedRayHitsAlwaysReportMinusOneInstanceID(t *testing.T) {
	sc := scene3d.NewScene()

	aabbNode := scene3d.NewNode("aabb")
	aabbNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	_ = sc.Add(aabbNode)

	sphereNode := scene3d.NewNode("sphere")
	sphereNode.SetPosition(math3d.Vec3{X: 5})
	sphereNode.SetCollider(&scene3d.SphereCollider{Radius: 1})
	_ = sc.Add(sphereNode)

	sc.UpdateTransforms()

	hAABB, ok := sc.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{Z: 5}, Dir: math3d.Vec3{Z: -1}}, scene3d.LayerAll)
	if !ok || hAABB.InstanceID != -1 || hAABB.ElementIndex != -1 {
		t.Fatalf("AABB fallback hit = %+v ok=%v, want InstanceID=-1 ElementIndex=-1", hAABB, ok)
	}
	hSphere, ok := sc.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{X: 5, Z: 5}, Dir: math3d.Vec3{Z: -1}}, scene3d.LayerAll)
	if !ok || hSphere.InstanceID != -1 || hSphere.ElementIndex != -1 {
		t.Fatalf("SphereCollider hit = %+v ok=%v, want InstanceID=-1 ElementIndex=-1", hSphere, ok)
	}
}

func TestPrecisionCollidersConcurrentRaceSafety(t *testing.T) {
	var tris []math3d.Vec3
	for i := range 64 {
		x := float32(i) * 0.2
		tris = append(tris,
			math3d.Vec3{X: x, Y: 0, Z: 0},
			math3d.Vec3{X: x + 0.15, Y: 0, Z: 0},
			math3d.Vec3{X: x, Y: 0.15, Z: 0},
		)
	}
	mc := &scene3d.MeshCollider{Triangles: tris}

	transforms := make([]math3d.Mat4, 16)
	for i := range transforms {
		transforms[i] = math3d.Translate(math3d.Vec3{Y: float32(i)})
	}
	ic := scene3d.NewInstancedColliderFromTransforms(mc, transforms)

	linePts := make([]math3d.Vec3, 32)
	for i := range linePts {
		linePts[i] = math3d.Vec3{X: float32(i) * 0.2, Y: 0, Z: 0}
	}
	lc := scene3d.NewLineCollider(linePts, scene3d.LineStrip, 0.05)
	pc := scene3d.NewPointCloudCollider(linePts, 0.05)

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 100 {
				x := float32((id*13+i)%64)*0.2 + 0.02
				ray := math3d.Ray{Origin: math3d.Vec3{X: x, Y: 0.02, Z: 2}, Dir: math3d.Vec3{Z: -1}}
				_ = mc.LocalBounds()
				_, _ = mc.IntersectRayDetail(ray, math3d.Mat4Identity())
				_ = ic.LocalBounds()
				_, _ = ic.IntersectRayDetail(ray, math3d.Mat4Identity())
				_ = lc.LocalBounds()
				_, _ = lc.IntersectRayDetail(ray, math3d.Mat4Identity())
				_ = pc.LocalBounds()
				_, _ = pc.IntersectRayDetail(ray, math3d.Mat4Identity())
			}
		}(g)
	}
	wg.Wait()
}
