package math3d_test

import (
	"fmt"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// v prints a vector to two decimals, writing a rounded negative zero as 0.
func v(p math3d.Vec3) string {
	num := func(f float32) string {
		s := strconv.FormatFloat(float64(f), 'f', 2, 32)
		if s == "-0.00" {
			s = "0.00"
		}
		return s
	}
	return "(" + num(p.X) + ", " + num(p.Y) + ", " + num(p.Z) + ")"
}

// Vec3 holds positions and directions in a right-handed, Y-up space where -Z is forward.
func ExampleVec3() {
	a := math3d.Vec3{X: 1, Y: 2, Z: 2}
	fmt.Println(a.Len(), v(a.Norm()))
	fmt.Println(v(math3d.Vec3Right().Cross(math3d.Vec3Up())), v(math3d.Vec3Forward()))
	fmt.Println(v(a.Lerp(math3d.Vec3Zero(), 0.5)))
	// Output:
	// 3 (0.33, 0.67, 0.67)
	// (0.00, 0.00, 1.00) (0.00, 0.00, -1.00)
	// (0.50, 1.00, 1.00)
}

// A Quat rotates vectors; composing quaternions composes their rotations.
func ExampleQuat() {
	yaw := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90))
	fmt.Println(v(yaw.RotateVec3(math3d.Vec3Forward())))
	turnAround := yaw.Mul(yaw)
	fmt.Println(v(turnAround.RotateVec3(math3d.Vec3Forward())))
	half := math3d.QuatIdentity().Slerp(yaw, 0.5)
	_, y, _ := half.ToEuler()
	fmt.Printf("%.0f\n", math3d.RadToDeg(y))
	// Output:
	// (-1.00, 0.00, 0.00)
	// (0.00, 0.00, 1.00)
	// 45
}

// Transform composes a parent's and a child's translation, rotation and scale, and Inverse maps world points back into local space.
func ExampleTransform() {
	parent := math3d.Transform{Pos: math3d.Vec3{X: 10}, Rot: math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90)), Scale: math3d.Vec3{X: 2, Y: 2, Z: 2}}
	child := math3d.TransformIdentity()
	child.Pos = math3d.Vec3{X: 1}
	world := parent.Mul(child)
	fmt.Println(v(world.Pos))
	fmt.Println(v(parent.Inverse().TransformPoint(world.Pos)))
	// Output:
	// (10.00, 0.00, -2.00)
	// (1.00, 0.00, 0.00)
}

// Perspective and LookAt build the view-projection matrix of a camera, which maps a point in front of it into clip space and a Frustum for culling.
func ExampleLookAt() {
	view := math3d.LookAt(math3d.Vec3{Z: 5}, math3d.Vec3Zero(), math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(90), 1, 0.1, 100)
	vp := proj.Mul(view)
	clip := vp.MulVec4(math3d.Vec3{X: 1, Y: 1}.Vec4(1))
	fmt.Printf("ndc x=%.2f y=%.2f\n", clip.X/clip.W, clip.Y/clip.W)

	f := math3d.FrustumFromMat4(vp)
	fmt.Println(f.ContainsPoint(math3d.Vec3Zero()), f.ContainsPoint(math3d.Vec3{Z: 10}))
	// Output:
	// ndc x=0.20 y=0.20
	// true false
}

// Ray tests intersections with boxes, spheres, planes and triangles, as picking and line-of-sight checks do.
func ExampleRay() {
	r := math3d.Ray{Origin: math3d.Vec3{Z: 10}, Dir: math3d.Vec3Forward()}
	box := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3One()}
	tMin, tMax, hit := r.IntersectAABB(box)
	fmt.Println(hit, tMin, tMax, v(r.At(tMin)))
	t, hit := r.IntersectSphere(math3d.Sphere{Center: math3d.Vec3{Z: -5}, Radius: 2})
	fmt.Println(hit, t)
	// Output:
	// true 9 11 (0.00, 0.00, 1.00)
	// true 13
}

// AABB grows to contain points and tests overlaps between boxes.
func ExampleAABB() {
	b := math3d.AABBEmpty()
	for _, p := range []math3d.Vec3{{X: 1, Y: 2}, {X: -1, Z: 3}, {Y: -2}} {
		b = b.ExpandPoint(p)
	}
	fmt.Println(v(b.Min), v(b.Max), v(b.Center()))
	fmt.Println(b.Intersects(math3d.AABB{Min: math3d.Vec3{X: 0.5}, Max: math3d.Vec3{X: 5, Y: 5, Z: 5}}))
	// Output:
	// (-1.00, -2.00, 0.00) (1.00, 2.00, 3.00) (0.00, 0.00, 1.50)
	// true
}

// A CatmullRom3D curve passes through its control points; PointAtDistance moves along it at an even speed, as a camera rail or a patrol route needs.
func ExampleCatmullRom3D() {
	c := math3d.NewCatmullRom3D([]math3d.Vec3{{}, {X: 10}, {X: 10, Z: -10}}, false)
	fmt.Println(v(c.Point(0)), v(c.Point(1)))
	fmt.Printf("length %.1f\n", c.Length())
	fmt.Println(v(c.PointAtDistance(0)))
	// Output:
	// (0.00, 0.00, 0.00) (10.00, 0.00, -10.00)
	// length 20.4
	// (0.00, 0.00, 0.00)
}

// InverseMat4 inverts any Transform exactly, including a non-uniform scale under a rotation, whose inverse shears and so is not a Transform.
func ExampleTransform_InverseMat4() {
	t := math3d.Transform{
		Pos:   math3d.Vec3{X: 1},
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90)),
		Scale: math3d.Vec3{X: 2, Y: 1, Z: 1},
	}
	world := t.TransformPoint(math3d.Vec3{X: 1, Y: 1})
	inv, _ := t.InverseMat4()
	fmt.Println(v(world), v(inv.TransformPoint(world)))
	// Output:
	// (1.00, 1.00, -2.00) (1.00, 1.00, 0.00)
}

// Euler converts intrinsic Euler angles in any of the six rotation orders to and from Quat and Mat4.
func ExampleEuler() {
	e := math3d.Euler{X: math3d.DegToRad(30), Y: math3d.DegToRad(45), Z: math3d.DegToRad(60), Order: math3d.EulerZYX}
	q := math3d.QuatFromEulerOrder(e)
	back := q.ToEulerOrder(math3d.EulerZYX)
	fmt.Printf("%s x=%.0f y=%.0f z=%.0f\n", back.Order, math3d.RadToDeg(back.X), math3d.RadToDeg(back.Y), math3d.RadToDeg(back.Z))
	fmt.Println(q.ToMat4().ApproxEqual(math3d.Mat4FromEulerOrder(e), 1e-4))
	// Output:
	// ZYX x=30 y=45 z=60
	// true
}

// QuatFromUnitVectors builds the shortest-arc quaternion mapping one direction onto another, including antiparallel opposites.
func ExampleQuatFromUnitVectors() {
	q := math3d.QuatFromUnitVectors(math3d.Vec3UnitX(), math3d.Vec3UnitY())
	fmt.Println(v(q.RotateVec3(math3d.Vec3UnitX())))
	flip := math3d.QuatFromUnitVectors(math3d.Vec3UnitZ(), math3d.Vec3Forward())
	fmt.Println(v(flip.RotateVec3(math3d.Vec3UnitZ())))
	// Output:
	// (0.00, 1.00, 0.00)
	// (0.00, 0.00, -1.00)
}

// Triangle computes normals, areas, barycentric coordinates, and closest points on a 3D triangle.
func ExampleTriangle() {
	tri := math3d.Triangle{
		A: math3d.Vec3Zero(),
		B: math3d.Vec3{X: 4},
		C: math3d.Vec3{Y: 3},
	}
	bary, _ := tri.Barycoord(tri.Midpoint())
	fmt.Printf("area=%.1f normal=%s bary=%s\n", tri.Area(), v(tri.Normal()), v(bary))
	fmt.Println(tri.ContainsPoint(math3d.Vec3{X: 1, Y: 1}), v(tri.ClosestPoint(math3d.Vec3{X: 2, Y: -3})))
	// Output:
	// area=6.0 normal=(0.00, 0.00, 1.00) bary=(0.33, 0.33, 0.33)
	// true (2.00, 0.00, 0.00)
}

// Line3 represents a 3D line segment and finds closest points along the clamped segment or infinite line.
func ExampleLine3() {
	seg := math3d.Line3{Start: math3d.Vec3Zero(), End: math3d.Vec3{X: 4}}
	fmt.Printf("len=%.1f mid=%s\n", seg.Distance(), v(seg.At(0.5)))
	fmt.Println(v(seg.ClosestPointToPoint(math3d.Vec3{X: 6, Y: 2}, true)), v(seg.ClosestPointToPoint(math3d.Vec3{X: 6, Y: 2}, false)))
	// Output:
	// len=4.0 mid=(2.00, 0.00, 0.00)
	// (4.00, 0.00, 0.00) (6.00, 0.00, 0.00)
}

// Spherical converts between right-handed Y-up spherical coordinates and Vec3, with ClampPoles keeping orbit cameras away from the poles.
func ExampleSpherical() {
	s := math3d.SphericalFromVec3(math3d.Vec3{X: 3, Z: 0})
	fmt.Printf("r=%.1f phi=%.0f theta=%.0f %s\n", s.Radius, math3d.RadToDeg(s.Phi), math3d.RadToDeg(s.Theta), v(s.ToVec3()))
	pole := (math3d.Spherical{Radius: 5, Phi: 0}).ClampPoles()
	fmt.Println(pole.Phi > 0)
	// Output:
	// r=3.0 phi=90 theta=90 (3.00, 0.00, 0.00)
	// true
}

// Cylindrical converts between right-handed Y-up cylindrical coordinates and Vec3.
func ExampleCylindrical() {
	c := math3d.CylindricalFromVec3(math3d.Vec3{X: 3, Y: 2, Z: 0})
	fmt.Printf("r=%.1f theta=%.0f y=%.1f %s\n", c.Radius, math3d.RadToDeg(c.Theta), c.Y, v(c.ToVec3()))
	// Output:
	// r=3.0 theta=90 y=2.0 (3.00, 2.00, 0.00)
}

// LineCurve3D implements Curve3D for a straight 3D segment.
func ExampleLineCurve3D() {
	line := math3d.NewLineCurve3D(math3d.Vec3Zero(), math3d.Vec3{X: 3, Y: 4})
	fmt.Printf("len=%.1f mid=%s\n", line.Length(), v(line.PointAtDistance(2.5)))
	// Output:
	// len=5.0 mid=(1.50, 2.00, 0.00)
}

// EllipseCurve3D evaluates 3D circular and elliptical arcs in any plane with Gauss-Legendre arc-length parameterization.
func ExampleEllipseCurve3D() {
	arc := math3d.NewArcCurve3D(math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3UnitY(), 2, 0, math.Pi/2, false)
	fmt.Printf("len=%.2f end=%s closed=%v\n", arc.Length(), v(arc.Point(1)), arc.Closed())
	// Output:
	// len=3.14 end=(0.00, 2.00, 0.00) closed=false
}

// CurvePath3D joins heterogeneous Curve3D segments with uniform arc-length lookup and continuous Rotation-Minimizing Frames across joins.
func ExampleCurvePath3D() {
	path := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewLineCurve3D(math3d.Vec3Zero(), math3d.Vec3{X: 2}),
		math3d.NewArcCurve3D(math3d.Vec3{X: 2, Y: 1}, math3d.Vec3UnitX(), math3d.Vec3UnitY(), 1, -math.Pi/2, 0, false),
		math3d.NewLineCurve3D(math3d.Vec3{X: 3, Y: 1}, math3d.Vec3{X: 3, Y: 3}),
	}, false)
	f := path.FrameAt(1, math3d.Vec3Up())
	fmt.Printf("segs=%d len=%.2f end=%s up=%s\n", path.SegmentCount(), path.Length(), v(f.Position), v(f.Up))
	// Output:
	// segs=3 len=5.57 end=(3.00, 3.00, 0.00) up=(-1.00, 0.00, 0.00)
}

// OBB tests oriented box containment, 15-axis SAT intersections, and rotated ray hits.
func ExampleOBB() {
	box := math3d.OBB{
		Center:   math3d.Vec3Zero(),
		HalfSize: math3d.Vec3{X: 1, Y: 1, Z: 1},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(45)),
	}
	r := math3d.Ray{Origin: math3d.Vec3{X: 5}, Dir: math3d.Vec3{X: -1}}
	tMin, tMax, hit := box.IntersectRay(r)
	fmt.Printf("hit=%v tMin=%.2f tMax=%.2f contains=%v\n", hit, tMin, tMax, box.ContainsPoint(math3d.Vec3Zero()))
	// Output:
	// hit=true tMin=3.59 tMax=6.41 contains=true
}

// Capsule tests swept-sphere containment, capsule-capsule overlap, and ray intersections.
func ExampleCapsule() {
	cap := math3d.Capsule{Start: math3d.Vec3{Y: -1}, End: math3d.Vec3{Y: 1}, Radius: 0.5}
	tMin, tMax, hit := cap.IntersectRay(math3d.Ray{Origin: math3d.Vec3{X: -3}, Dir: math3d.Vec3UnitX()})
	fmt.Printf("hit=%v tMin=%.2f tMax=%.2f contains=%v\n", hit, tMin, tMax, cap.ContainsPoint(math3d.Vec3{Y: 1.4}))
	// Output:
	// hit=true tMin=2.50 tMax=3.50 contains=true
}

// NURBSCurve represents exact rational conic sections (such as circular arcs) while implementing Curve3D.
func ExampleNURBSCurve() {
	w := float32(math.Sqrt2 * 0.5)
	arc, _ := math3d.NewNURBSCurve(
		2,
		[]float32{0, 0, 0, 1, 1, 1},
		[]math3d.Vec3{{X: 2}, {X: 2, Y: 2}, {Y: 2}},
		[]float32{1, w, 1},
	)
	fmt.Printf("mid=%s len=%.2f\n", v(arc.Point(0.5)), arc.Length())
	// Output:
	// mid=(1.41, 1.41, 0.00) len=3.14
}

// NURBSSurface evaluates rational tensor-product positions, tangents, and outward unit normals.
func ExampleNURBSSurface() {
	w := float32(math.Sqrt2 * 0.5)
	cyl, _ := math3d.NewNURBSSurface(
		2, 1,
		[]float32{0, 0, 0, 1, 1, 1},
		[]float32{0, 0, 1, 1},
		[][]math3d.Vec3{
			{{X: 2, Y: 0, Z: 0}, {X: 2, Y: 4, Z: 0}},
			{{X: 2, Y: 0, Z: -2}, {X: 2, Y: 4, Z: -2}},
			{{X: 0, Y: 0, Z: -2}, {X: 0, Y: 4, Z: -2}},
		},
		[][]float32{{1, 1}, {w, w}, {1, 1}},
	)
	fmt.Printf("pos=%s normal=%s\n", v(cyl.Point(0, 0.5)), v(cyl.Normal(0, 0.5)))
	// Output:
	// pos=(2.00, 2.00, 0.00) normal=(1.00, 0.00, 0.00)
}
