package csg_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func buildBenchSolids(b *testing.B) (sphereA, sphereB, box, cyl *csg.Solid) {
	b.Helper()
	var err error
	sphereA, err = csg.Sphere(1.0, 16, 10)
	if err != nil {
		b.Fatal(err)
	}
	sphereB = sphereA.Transform(math3d.Translate(math3d.Vec3{X: 0.7, Y: 0.2, Z: 0.1}))
	box, err = csg.Box(math3d.Vec3{X: 2.0, Y: 2.0, Z: 2.0})
	if err != nil {
		b.Fatal(err)
	}
	cyl, err = csg.Cylinder(0.6, 3.0, 24)
	if err != nil {
		b.Fatal(err)
	}
	return sphereA, sphereB, box, cyl
}

func BenchmarkCSGUnionSpheres(b *testing.B) {
	a, s, _, _ := buildBenchSolids(b)
	b.ReportAllocs()
	for b.Loop() {
		out, err := a.Union(s)
		if err != nil {
			b.Fatal(err)
		}
		if out.IsEmpty() {
			b.Fatal("empty union")
		}
	}
}

func BenchmarkCSGSubtractBoxCylinder(b *testing.B) {
	_, _, box, cyl := buildBenchSolids(b)
	b.ReportAllocs()
	for b.Loop() {
		out, err := box.Subtract(cyl)
		if err != nil {
			b.Fatal(err)
		}
		if out.IsEmpty() {
			b.Fatal("empty subtract")
		}
	}
}

func BenchmarkCSGIntersectSpheres(b *testing.B) {
	a, s, _, _ := buildBenchSolids(b)
	b.ReportAllocs()
	for b.Loop() {
		out, err := a.Intersect(s)
		if err != nil {
			b.Fatal(err)
		}
		if out.IsEmpty() {
			b.Fatal("empty intersect")
		}
	}
}

func BenchmarkCSGToMesh(b *testing.B) {
	a, s, _, _ := buildBenchSolids(b)
	merged, err := a.Union(s)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		res := merged.ToMesh()
		if len(res.Mesh.Indices) == 0 {
			b.Fatal("empty mesh")
		}
	}
}
