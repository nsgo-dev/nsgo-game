package physics3d

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestBroadphaseParityForShapeCastClosestPointAndRaycastWith(t *testing.T) {
	rng := rand.New(rand.NewPCG(4372, 99))
	buildWorld := func(brute bool) *World {
		r := rand.New(rand.NewPCG(4372, 7))
		w := NewWorld()
		w.bp.bruteForce = brute

		cubePts := []Vec3{
			{-0.4, -0.4, -0.4}, {0.4, -0.4, -0.4}, {0.4, 0.4, -0.4}, {-0.4, 0.4, -0.4},
			{-0.4, -0.4, 0.4}, {0.4, -0.4, 0.4}, {0.4, 0.4, 0.4}, {-0.4, 0.4, 0.4},
		}
		hull, err := NewConvexHull(cubePts, 16)
		if err != nil {
			t.Fatalf("NewConvexHull: %v", err)
		}

		for i := range 60 {
			pos := Vec3{
				X: (r.Float32()*2 - 1) * 18,
				Y: (r.Float32()*2 - 1) * 10,
				Z: (r.Float32()*2 - 1) * 18,
			}
			rot := QuatFromAxisAngle(Vec3{X: r.Float32() + 0.1, Y: r.Float32() + 0.1, Z: r.Float32() + 0.1}.Norm(), r.Float32()*math.Pi)
			var sh Shape
			switch i % 8 {
			case 0:
				sh = BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.4, Z: 0.6}})
			case 1:
				sh = SphereShape(Sphere{Radius: 0.55})
			case 2:
				sh = CapsuleShape(VerticalCapsule(Vec3{}, 0.35, 1.2))
			case 3:
				sh = ConvexHullShape(hull)
			case 4:
				sh = CylinderShape(VerticalCylinder(Vec3{}, 0.45, 1.1))
			case 5:
				sh = TaperedCapsuleShape(VerticalTaperedCapsule(Vec3{}, 0.45, 0.25, 1.3))
			case 6:
				sh = TaperedCylinderShape(VerticalTaperedCylinder(Vec3{}, 0.5, 0.2, 1.1))
			case 7:
				sh = CompoundShape(
					CompoundChild{Shape: SphereShape(Sphere{Radius: 0.35}), Offset: Vec3{X: -0.35}, Trigger: i%16 == 7},
					CompoundChild{Shape: CylinderShape(VerticalCylinder(Vec3{}, 0.3, 0.8)), Offset: Vec3{X: 0.35}},
				)
			}
			var b Body
			if i%3 == 0 {
				b = NewDynamicBody(sh, pos, 2)
			} else {
				b = NewStaticBody(sh, pos)
			}
			b.Rot = rot
			b.Layer = LayerBit(uint(i % 4))
			if i%11 == 0 {
				b.IsTrigger = true
			}
			w.AddBody(b)
		}

		// Add a triangle mesh and heightfield so staticTree contains all collider kinds.
		w.AddTriMesh(NewTriMeshCollider(
			[]Vec3{{X: -12, Y: -6, Z: -12}, {X: 12, Y: -6, Z: -12}, {X: 12, Y: -6, Z: 12}, {X: -12, Y: -6, Z: 12}},
			[]uint32{0, 2, 1, 0, 3, 2},
		))
		heights := make([]float32, 5*5)
		for idx := range heights {
			heights[idx] = -8 + float32(idx%5)*0.4
		}
		w.AddHeightfield(NewHeightfieldCollider(5, 5, 4, Vec3{X: -8, Y: 0, Z: -8}, heights))
		return w
	}

	wTree := buildWorld(false)
	wBrute := buildWorld(true)

	cubePts := []Vec3{
		{-0.3, -0.3, -0.3}, {0.3, -0.3, -0.3}, {0.3, 0.3, -0.3}, {-0.3, 0.3, -0.3},
		{-0.3, -0.3, 0.3}, {0.3, -0.3, 0.3}, {0.3, 0.3, 0.3}, {-0.3, 0.3, 0.3},
	}
	castHull, _ := NewConvexHull(cubePts, 16)
	castShapes := []Shape{
		SphereShape(Sphere{Radius: 0.4}),
		ConvexHullShape(castHull),
		CylinderShape(VerticalCylinder(Vec3{}, 0.35, 0.9)),
		TaperedCapsuleShape(VerticalTaperedCapsule(Vec3{}, 0.35, 0.2, 1.0)),
		TaperedCylinderShape(VerticalTaperedCylinder(Vec3{}, 0.35, 0.15, 0.9)),
	}

	hitID := func(h RaycastHit) (int, int, int) {
		k, id := hitTieOrder(h)
		return k, id, h.ChildIndex
	}
	closestID := func(h ClosestPointHit) (int, int, int, int) {
		k, id := closestHitTieOrder(h)
		return k, id, h.ChildIndex, h.TriangleIndex
	}

	// 1. ShapeCast & ShapeCastAll parity.
	for i := range 60 {
		sh := castShapes[i%len(castShapes)]
		orig := Vec3{X: (rng.Float32()*2 - 1) * 20, Y: (rng.Float32()*2 - 1) * 10, Z: (rng.Float32()*2 - 1) * 20}
		delta := Vec3{X: (rng.Float32()*2 - 1) * 25, Y: (rng.Float32()*2 - 1) * 12, Z: (rng.Float32()*2 - 1) * 25}
		opts := ShapeCastOptions{
			LayerMask:      LayerAll,
			IgnoreTriggers: i%2 == 0,
		}
		ht, okt := wTree.ShapeCastWith(sh, orig, QuatIdentity(), delta, opts)
		hb, okb := wBrute.ShapeCastWith(sh, orig, QuatIdentity(), delta, opts)
		if okt != okb {
			t.Fatalf("ShapeCast %d: tree ok=%v brute ok=%v", i, okt, okb)
		}
		if okt {
			tk, tid, tc := hitID(ht)
			bk, bid, bc := hitID(hb)
			if tk != bk || tid != bid || tc != bc || ht.T != hb.T || ht.Point != hb.Point || ht.Normal != hb.Normal {
				t.Fatalf("ShapeCast %d diverged:\ntree = (%d,%d,%d) %+v\nbrute= (%d,%d,%d) %+v", i, tk, tid, tc, ht, bk, bid, bc, hb)
			}
		}

		at := wTree.ShapeCastAllWith(sh, orig, QuatIdentity(), delta, opts)
		ab := wBrute.ShapeCastAllWith(sh, orig, QuatIdentity(), delta, opts)
		if len(at) != len(ab) {
			t.Fatalf("ShapeCastAll %d len: tree=%d brute=%d", i, len(at), len(ab))
		}
		for j := range at {
			tk, tid, tc := hitID(at[j])
			bk, bid, bc := hitID(ab[j])
			if tk != bk || tid != bid || tc != bc || at[j].T != ab[j].T {
				t.Fatalf("ShapeCastAll %d[%d] diverged", i, j)
			}
		}
	}

	// 2. ClosestPoint parity.
	for i := range 80 {
		p := Vec3{X: (rng.Float32()*2 - 1) * 22, Y: (rng.Float32()*2 - 1) * 12, Z: (rng.Float32()*2 - 1) * 22}
		opts := ClosestPointOptions{
			MaxDistance:    float32(i%4) * 4.5, // 0 => +Inf
			IgnoreTriggers: i%2 == 0,
		}
		ht, okt := wTree.ClosestPointWith(p, opts)
		hb, okb := wBrute.ClosestPointWith(p, opts)
		if okt != okb {
			t.Fatalf("ClosestPoint %d: tree ok=%v brute ok=%v", i, okt, okb)
		}
		if okt {
			tk, tid, tc, tt := closestID(ht)
			bk, bid, bc, bt := closestID(hb)
			if tk != bk || tid != bid || tc != bc || tt != bt || ht.Distance != hb.Distance || ht.Point != hb.Point || ht.Inside != hb.Inside {
				t.Fatalf("ClosestPoint %d diverged:\ntree = (%d,%d,%d,%d) %+v\nbrute= (%d,%d,%d,%d) %+v", i, tk, tid, tc, tt, ht, bk, bid, bc, bt, hb)
			}
		}
	}

	// 3. RaycastWith & RaycastFirstWith parity.
	for i := range 80 {
		from := Vec3{X: (rng.Float32()*2 - 1) * 20, Y: (rng.Float32()*2 - 1) * 10, Z: (rng.Float32()*2 - 1) * 20}
		to := Vec3{X: (rng.Float32()*2 - 1) * 20, Y: (rng.Float32()*2 - 1) * 10, Z: (rng.Float32()*2 - 1) * 20}
		opts := RaycastOptions{
			HitFromInside:   i%3 == 0,
			BackfaceCulling: i%2 == 0,
			IgnoreTriggers:  i%4 == 0,
		}
		ht, okt := wTree.RaycastFirstWith(from, to, opts)
		hb, okb := wBrute.RaycastFirstWith(from, to, opts)
		if okt != okb {
			t.Fatalf("RaycastFirstWith %d: tree ok=%v brute ok=%v", i, okt, okb)
		}
		if okt {
			tk, tid, tc := hitID(ht)
			bk, bid, bc := hitID(hb)
			if tk != bk || tid != bid || tc != bc || ht.T != hb.T {
				t.Fatalf("RaycastFirstWith %d diverged: tree=(%d,%d,%d) T=%v vs brute=(%d,%d,%d) T=%v", i, tk, tid, tc, ht.T, bk, bid, bc, hb.T)
			}
		}
		at := wTree.RaycastWith(from, to, opts)
		ab := wBrute.RaycastWith(from, to, opts)
		if len(at) != len(ab) {
			t.Fatalf("RaycastWith %d len: tree=%d brute=%d", i, len(at), len(ab))
		}
	}
}

func TestClosestPointOnTriangle64DegenerateAndBoxIsFiniteOverflow(t *testing.T) {
	// Coincident vertices, collinear vertices, and zero-length edges must never return NaN.
	degen := [][3]dv{
		{{1, 2, 3}, {1, 2, 3}, {1, 2, 3}},
		{{0, 0, 0}, {2, 0, 0}, {4, 0, 0}},
		{{0, 0, 0}, {2, 0, 0}, {2, 0, 0}},
		{{0, 0, 0}, {0, 0, 0}, {2, 0, 0}},
	}
	queries := []dv{{0, 0, 0}, {1, 1, 1}, {5, -3, 2}, {-1, 0, 0}}
	for i, tri := range degen {
		for _, q := range queries {
			pt := closestPointOnTriangle64(q, tri[0], tri[1], tri[2])
			if math.IsNaN(pt.x) || math.IsNaN(pt.y) || math.IsNaN(pt.z) || math.IsInf(pt.x, 0) || math.IsInf(pt.y, 0) || math.IsInf(pt.z, 0) {
				t.Fatalf("degenerate tri %d q=%+v produced non-finite point %+v", i, q, pt)
			}
		}
	}

	// boxIsFinite must reject boxes whose Center + HalfExtents overflows float32 to +Inf.
	overflowBox := Box{
		Center:      Vec3{X: 3e38},
		HalfExtents: Vec3{X: 3e38, Y: 1, Z: 1},
	}
	if boxIsFinite(overflowBox) {
		t.Fatalf("boxIsFinite accepted overflowing box %+v", overflowBox)
	}
	if !boxIsFinite(Box{Center: Vec3{X: 1}, HalfExtents: Vec3{X: 2, Y: 3, Z: 4}}) {
		t.Fatal("boxIsFinite rejected valid finite box")
	}
}
