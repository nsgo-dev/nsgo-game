package render3d_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

func makeUnitBoxMesh(t *testing.T) render3d.Mesh {
	t.Helper()
	m, err := mesh3d.BoxMesh(1, 1, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("mesh3d.BoxMesh: %v", err)
	}
	if err := m.GenerateTangents(); err != nil {
		t.Fatalf("GenerateTangents: %v", err)
	}
	return m
}

func makeSegmentedBarMesh(t *testing.T, axis render3d.DeformAxis, length float32, segs int) render3d.Mesh {
	t.Helper()
	var w, h, d float32 = 0.2, 0.2, 0.2
	var sw, sh, sd int = 1, 1, 1
	switch axis {
	case render3d.DeformAxisX:
		w, sw = length, segs
	case render3d.DeformAxisY:
		h, sh = length, segs
	case render3d.DeformAxisZ:
		d, sd = length, segs
	}
	m, err := mesh3d.BoxMesh(w, h, d, sw, sh, sd)
	if err != nil {
		t.Fatalf("mesh3d.BoxMesh: %v", err)
	}
	if err := m.GenerateTangents(); err != nil {
		t.Fatalf("GenerateTangents: %v", err)
	}
	return m
}

func assertUnitNormalsAndValid(t *testing.T, m render3d.Mesh) {
	t.Helper()
	if err := m.Validate(); err != nil {
		t.Fatalf("mesh.Validate: %v", err)
	}
	for i, n := range m.Normals {
		l := n.Len()
		if math.Abs(float64(l-1)) > 1e-3 {
			t.Fatalf("normal %d = %v has len %v, want 1", i, n, l)
		}
	}
	for i, tg := range m.Tangents {
		v := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
		l := v.Len()
		if math.Abs(float64(l-1)) > 1e-3 {
			t.Fatalf("tangent %d = %v has len %v, want 1", i, tg, l)
		}
		if len(m.Normals) == len(m.Positions) {
			dot := math.Abs(float64(v.Dot(m.Normals[i])))
			if dot > 1e-3 {
				t.Fatalf("tangent %d not orthogonal to normal: dot=%v", i, dot)
			}
		}
	}
}

func TestTwistBendTaperAndSliceMesh(t *testing.T) {
	box := makeUnitBoxMesh(t)
	origPos := slices.Clone(box.Positions)
	origNorm := slices.Clone(box.Normals)

	t.Run("twist_accuracy_and_immutability", func(t *testing.T) {
		got, err := render3d.TwistMesh(box, render3d.TwistOptions{
			Axis:   render3d.DeformAxisY,
			Angle:  float32(math.Pi / 2),
			Slices: 8,
		})
		if err != nil {
			t.Fatalf("TwistMesh: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		// Top corner (0.5, 0.5, 0.5) rotated +90 deg around +Y moves to (0.5, 0.5, -0.5).
		found := slices.ContainsFunc(got.Positions, func(p math3d.Vec3) bool {
			return p.ApproxEqual(math3d.Vec3{X: 0.5, Y: 0.5, Z: -0.5}, 1e-4)
		})
		if !found {
			t.Fatal("expected twisted top corner at (0.5, 0.5, -0.5)")
		}
		if !slices.Equal(box.Positions, origPos) || !slices.Equal(box.Normals, origNorm) {
			t.Fatal("TwistMesh mutated input mesh")
		}
	})

	t.Run("bend_arc_length_and_custom_direction", func(t *testing.T) {
		dirZ := render3d.DeformAxisZ
		got, err := render3d.BendMesh(box, render3d.BendOptions{
			Axis:      render3d.DeformAxisY,
			Direction: &dirZ,
			Angle:     float32(math.Pi / 2),
			Slices:    24,
		})
		if err != nil {
			t.Fatalf("BendMesh: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		// Top face bends 90 degrees toward +Z and lands at Z = r = 1 / (pi/2) with normal +Z.
		r := float32(2 / math.Pi)
		b := got.Bounds()
		if math.Abs(float64(b.Max.Z-r)) > 1e-3 {
			t.Fatalf("bent bounds Max.Z = %v, expected %v", b.Max.Z, r)
		}
		foundEndNormals := 0
		for i, p := range got.Positions {
			if math.Abs(float64(p.Z-r)) < 1e-3 && got.Normals[i].Z > 0.99 {
				foundEndNormals++
			}
		}
		if foundEndNormals == 0 {
			t.Fatal("expected bent top face normals pointing along +Z")
		}
		if !slices.Equal(box.Positions, origPos) {
			t.Fatal("BendMesh mutated input mesh")
		}
	})

	t.Run("taper_collapse_and_identity", func(t *testing.T) {
		got, err := render3d.TaperMesh(box, render3d.TaperOptions{
			Axis:   render3d.DeformAxisY,
			Factor: -1,
			Slices: 4,
		})
		if err != nil {
			t.Fatalf("TaperMesh: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		for _, p := range got.Positions {
			if math.Abs(float64(p.Y-0.5)) < 1e-5 && (math.Abs(float64(p.X)) > 1e-4 || math.Abs(float64(p.Z)) > 1e-4) {
				t.Fatalf("top vertex %v did not collapse to axis", p)
			}
		}

		// Zero factor returns an independent copy.
		id, err := render3d.TaperMesh(box, render3d.TaperOptions{Factor: 0})
		if err != nil {
			t.Fatalf("identity TaperMesh: %v", err)
		}
		id.Positions[0].X += 10
		if !slices.Equal(box.Positions, origPos) {
			t.Fatal("identity TaperMesh aliased input slice")
		}
	})

	t.Run("slice_mesh_preserves_all_attributes", func(t *testing.T) {
		m := render3d.Mesh{
			Positions:    []math3d.Vec3{{Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
			Normals:      []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			UVs:          []math3d.Vec2{{Y: 0}, {X: 1, Y: 1}, {Y: 1}},
			UV2s:         []math3d.Vec2{{Y: 0}, {X: 1, Y: 1}, {Y: 1}},
			ExtraUVs:     [][]math3d.Vec2{{{X: 0, Y: 0}, {X: 2, Y: 2}, {X: 0, Y: 2}}},
			Tangents:     []math3d.Vec4{{X: 1, W: -1}, {X: 1, W: -1}, {X: 1, W: -1}},
			Colors:       []core.Color{0x000000ff, 0xffffffff, 0xffffffff},
			LinearColors: []math3d.Vec4{{W: 1}, {X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}},
			Custom: map[string]render3d.VertexAttribute{
				"_MASK": {Format: render3d.VertexAttributeFloat, Components: 1, Data: []float32{0, 1, 1}},
			},
			Indices: []uint32{0, 1, 2},
		}
		got, err := render3d.SliceMesh(m, render3d.DeformAxisY, 0)
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		if len(got.Positions) != 5 || len(got.Indices) != 9 {
			t.Fatalf("got %d verts, %d indices; want 5 and 9", len(got.Positions), len(got.Indices))
		}
		for i := 3; i < 5; i++ {
			if math.Abs(float64(got.LinearColors[i].X-0.5)) > 1e-5 {
				t.Fatalf("cut vertex %d LinearColor = %v, want 0.5", i, got.LinearColors[i])
			}
			if math.Abs(float64(got.Custom["_MASK"].Data[i]-0.5)) > 1e-5 {
				t.Fatalf("cut vertex %d _MASK = %v, want 0.5", i, got.Custom["_MASK"].Data[i])
			}
			if math.Abs(float64(got.ExtraUVs[0][i].Y-1.0)) > 1e-5 {
				t.Fatalf("cut vertex %d ExtraUVs = %v, want Y=1", i, got.ExtraUVs[0][i])
			}
		}
	})

	t.Run("invalid_options_rejected", func(t *testing.T) {
		sameDir := render3d.DeformAxisY
		badLim := [2]float32{0.6, 0.4}
		if _, err := render3d.TwistMesh(box, render3d.TwistOptions{Angle: float32(math.NaN())}); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("NaN angle err = %v", err)
		}
		if _, err := render3d.BendMesh(box, render3d.BendOptions{Axis: render3d.DeformAxisY, Direction: &sameDir, Angle: 1}); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("same bend direction err = %v", err)
		}
		if _, err := render3d.TaperMesh(box, render3d.TaperOptions{Factor: 1, Limits: &badLim}); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("inverted limits err = %v", err)
		}
		if _, err := render3d.SliceMesh(box, render3d.DeformAxisY, float32(math.Inf(1))); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("inf slice plane err = %v", err)
		}
	})
}

func TestDeformAlongCurveStraightLineIdentityAllAxes(t *testing.T) {
	tests := []struct {
		name string
		axis render3d.DeformAxis
		p0   math3d.Vec3
		p3   math3d.Vec3
	}{
		{"axis_x", render3d.DeformAxisX, math3d.Vec3{X: -2}, math3d.Vec3{X: 2}},
		{"axis_y", render3d.DeformAxisY, math3d.Vec3{Y: -2}, math3d.Vec3{Y: 2}},
		{"axis_z", render3d.DeformAxisZ, math3d.Vec3{Z: -2}, math3d.Vec3{Z: 2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bar := makeSegmentedBarMesh(t, tc.axis, 4, 8)
			p1 := tc.p0.Lerp(tc.p3, 1.0/3.0)
			p2 := tc.p0.Lerp(tc.p3, 2.0/3.0)
			curve := math3d.NewCubicBezier3D(tc.p0, p1, p2, tc.p3)

			got, err := render3d.DeformAlongCurve(bar, curve, render3d.CurveDeformOptions{
				Axis: tc.axis,
			})
			if err != nil {
				t.Fatalf("DeformAlongCurve: %v", err)
			}
			assertUnitNormalsAndValid(t, got)
			for i := range bar.Positions {
				if !got.Positions[i].ApproxEqual(bar.Positions[i], 1e-3) {
					t.Fatalf("vert %d pos = %v, want %v", i, got.Positions[i], bar.Positions[i])
				}
				if !got.Normals[i].ApproxEqual(bar.Normals[i], 1e-3) {
					t.Fatalf("vert %d normal = %v, want %v", i, got.Normals[i], bar.Normals[i])
				}
			}
		})
	}
}

func TestDeformAlongCurveQuarterCircleArcLengthAndNormals(t *testing.T) {
	// Quarter-circle in the XZ plane of radius R=4 from (4,0,0) to (0,0,4), arc length = 2*pi.
	const R = float32(4)
	k := R * float32(4.0*(math.Sqrt2-1.0)/3.0)
	curve := math3d.NewCubicBezier3D(
		math3d.Vec3{X: R, Y: 0, Z: 0},
		math3d.Vec3{X: R, Y: 0, Z: k},
		math3d.Vec3{X: k, Y: 0, Z: R},
		math3d.Vec3{X: 0, Y: 0, Z: R},
	)
	arcLen := curve.Length()
	wantArcLen := float32(0.5 * math.Pi * float64(R))
	if math.Abs(float64(arcLen-wantArcLen)) > 0.01 {
		t.Fatalf("quarter-circle curve length = %v, want ~%v", arcLen, wantArcLen)
	}

	bar := makeSegmentedBarMesh(t, render3d.DeformAxisX, arcLen, 32)
	origPos := slices.Clone(bar.Positions)

	got, err := render3d.DeformAlongCurve(bar, curve, render3d.CurveDeformOptions{
		Axis: render3d.DeformAxisX,
	})
	if err != nil {
		t.Fatalf("DeformAlongCurve quarter circle: %v", err)
	}
	assertUnitNormalsAndValid(t, got)
	if !slices.Equal(bar.Positions, origPos) {
		t.Fatal("DeformAlongCurve mutated input mesh")
	}

	// Check every deformed vertex lies within the annular band [R - 0.12, R + 0.12] in XZ,
	// and end-cap vertices align with curve.Point(1) = (0,0,R) with outward normal pointing -X.
	endCapFound := false
	for i, orig := range bar.Positions {
		p := got.Positions[i]
		radial := math.Hypot(float64(p.X), float64(p.Z))
		if radial < float64(R)-0.15 || radial > float64(R)+0.15 {
			t.Fatalf("vert %d deformed pos %v has radial %v outside [%v, %v]", i, p, radial, R-0.15, R+0.15)
		}
		if orig.X > arcLen*0.5-1e-4 && math.Abs(float64(bar.Normals[i].X-1)) < 1e-4 {
			endCapFound = true
			// Tangent at t=1 points along -X; +X cap normal must now point along -X.
			if got.Normals[i].Dot(math3d.Vec3{X: -1}) < 0.99 {
				t.Fatalf("end cap normal = %v, want ~(-1, 0, 0)", got.Normals[i])
			}
		}
	}
	if !endCapFound {
		t.Fatal("no end-cap vertices verified")
	}

	// Verify triangle winding and normal agreement across the bent mesh.
	for k := 0; k+2 < len(got.Indices); k += 3 {
		a, b, c := got.Positions[got.Indices[k]], got.Positions[got.Indices[k+1]], got.Positions[got.Indices[k+2]]
		face := b.Sub(a).Cross(c.Sub(a))
		if face.LenSq() < 1e-10 {
			continue
		}
		face = face.Norm()
		for _, vi := range got.Indices[k : k+3] {
			if d := face.Dot(got.Normals[vi]); d < 0.7 {
				t.Fatalf("tri %d vertex %d normal %v disagrees with face normal %v (dot=%v)", k/3, vi, got.Normals[vi], face, d)
			}
		}
	}
}

func TestDeformAlongCurveSCurveInflectionNoFlip(t *testing.T) {
	// 3D S-curve with inflection point at the middle: Frenet frames flip 180 degrees here,
	// whereas Rotation-Minimizing Frames stay continuous with no flip.
	curve := math3d.NewCatmullRom3D([]math3d.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 2, Y: 0, Z: 2},
		{X: 4, Y: 0, Z: 0},
		{X: 6, Y: 0, Z: -2},
		{X: 8, Y: 0, Z: 0},
	}, false)

	// Build a strip of quads lying on the +Y top face with +Y normals along +X.
	const segs = 40
	length := curve.Length()
	m := render3d.Mesh{
		Positions: make([]math3d.Vec3, 0, (segs+1)*2),
		Normals:   make([]math3d.Vec3, 0, (segs+1)*2),
		Indices:   make([]uint32, 0, segs*6),
	}
	for i := 0; i <= segs; i++ {
		x := length * float32(i) / float32(segs)
		m.Positions = append(m.Positions, math3d.Vec3{X: x, Y: 0, Z: -0.2}, math3d.Vec3{X: x, Y: 0, Z: 0.2})
		m.Normals = append(m.Normals, math3d.Vec3Up(), math3d.Vec3Up())
		if i < segs {
			b := uint32(i * 2)
			m.Indices = append(m.Indices, b, b+1, b+3, b, b+3, b+2)
		}
	}

	got, err := render3d.DeformAlongCurve(m, curve, render3d.CurveDeformOptions{
		Axis: render3d.DeformAxisX,
	})
	if err != nil {
		t.Fatalf("DeformAlongCurve S-curve: %v", err)
	}
	assertUnitNormalsAndValid(t, got)

	// Every deformed normal along the strip must remain closely aligned with +Y (no 180-deg flip).
	for i, n := range got.Normals {
		if n.Y < 0.95 {
			t.Fatalf("vertex %d normal %v flipped through inflection point", i, n)
		}
	}
}

func TestDeformAlongCurveClosedLoopClosureAndOptions(t *testing.T) {
	// Closed Catmull-Rom loop in 3D with vertical undulation (tests holonomy twist closure).
	const pts = 12
	ctrl := make([]math3d.Vec3, pts)
	for i := range pts {
		ang := 2 * math.Pi * float64(i) / float64(pts)
		ctrl[i] = math3d.Vec3{
			X: float32(5 * math.Cos(ang)),
			Y: float32(0.8 * math.Sin(2*ang)),
			Z: float32(5 * math.Sin(ang)),
		}
	}
	loop := math3d.NewCatmullRom3D(ctrl, true)

	// Open tube along +Z from z=0 to z=1 (no end caps), fitted to the full closed loop.
	const rings = 48
	const sides = 8
	const rTube = 0.25
	tube := render3d.Mesh{}
	for r := 0; r <= rings; r++ {
		z := float32(r) / float32(rings)
		for s := 0; s < sides; s++ {
			a := 2 * math.Pi * float64(s) / float64(sides)
			nx, ny := float32(math.Cos(a)), float32(math.Sin(a))
			tube.Positions = append(tube.Positions, math3d.Vec3{X: rTube * nx, Y: rTube * ny, Z: z})
			tube.Normals = append(tube.Normals, math3d.Vec3{X: nx, Y: ny, Z: 0})
		}
		if r < rings {
			for s := 0; s < sides; s++ {
				sNext := (s + 1) % sides
				i0 := uint32(r*sides + s)
				i1 := uint32(r*sides + sNext)
				i2 := uint32((r+1)*sides + s)
				i3 := uint32((r+1)*sides + sNext)
				tube.Indices = append(tube.Indices, i0, i2, i3, i0, i3, i1)
			}
		}
	}

	got, err := render3d.DeformAlongCurve(tube, loop, render3d.CurveDeformOptions{
		Axis:       render3d.DeformAxisZ,
		FitToCurve: true,
	})
	if err != nil {
		t.Fatalf("DeformAlongCurve closed loop: %v", err)
	}
	assertUnitNormalsAndValid(t, got)

	// Start ring (r=0) and end ring (r=rings) must match in both position and normal (holonomy closed).
	for s := range sides {
		pStart, pEnd := got.Positions[s], got.Positions[rings*sides+s]
		if !pStart.ApproxEqual(pEnd, 2e-2) {
			t.Fatalf("closed loop seam mismatch at side %d: start=%v end=%v", s, pStart, pEnd)
		}
		nStart, nEnd := got.Normals[s], got.Normals[rings*sides+s]
		if nStart.Dot(nEnd) < 0.98 {
			t.Fatalf("closed loop seam normal mismatch at side %d: start=%v end=%v (dot=%v)", s, nStart, nEnd, nStart.Dot(nEnd))
		}
	}

	// Verify Clamp, Wrap, Offset, Twist, Bank, and Slices options produce valid unit-normal meshes.
	box := makeUnitBoxMesh(t)
	openLine := math3d.NewCubicBezier3D(
		math3d.Vec3{Y: 0}, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 2}, math3d.Vec3{Y: 3},
	)
	for _, mode := range []render3d.CurveOutOfRange{
		render3d.CurveOutOfRangeExtend,
		render3d.CurveOutOfRangeClamp,
		render3d.CurveOutOfRangeWrap,
	} {
		out, err := render3d.DeformAlongCurve(box, openLine, render3d.CurveDeformOptions{
			Axis:       render3d.DeformAxisY,
			Offset:     2.5,
			Scale:      2.0,
			Twist:      float32(math.Pi / 2),
			Bank:       0.3,
			OutOfRange: mode,
			Slices:     8,
		})
		if err != nil {
			t.Fatalf("DeformAlongCurve mode %d: %v", mode, err)
		}
		assertUnitNormalsAndValid(t, out)
	}
}

func TestDeformAlongCurveErrorHandling(t *testing.T) {
	box := makeUnitBoxMesh(t)
	goodCurve := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0}, math3d.Vec3{X: 1}, math3d.Vec3{X: 2}, math3d.Vec3{X: 3},
	)
	degenerateCurve := math3d.NewCubicBezier3D(
		math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{},
	)
	nanCurve := math3d.NewCubicBezier3D(
		math3d.Vec3{X: float32(math.NaN())}, math3d.Vec3{X: 1}, math3d.Vec3{X: 2}, math3d.Vec3{X: 3},
	)
	flatPlane := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0}},
	}

	cases := []struct {
		name  string
		mesh  render3d.Mesh
		curve math3d.Curve3D
		opts  render3d.CurveDeformOptions
	}{
		{"nil_curve", box, nil, render3d.CurveDeformOptions{}},
		{"degenerate_curve", box, degenerateCurve, render3d.CurveDeformOptions{}},
		{"nan_curve", box, nanCurve, render3d.CurveDeformOptions{}},
		{"empty_mesh", render3d.Mesh{}, goodCurve, render3d.CurveDeformOptions{}},
		{"negative_scale", box, goodCurve, render3d.CurveDeformOptions{Scale: -1}},
		{"nan_offset", box, goodCurve, render3d.CurveDeformOptions{Offset: float32(math.NaN())}},
		{"nan_twist", box, goodCurve, render3d.CurveDeformOptions{Twist: float32(math.NaN())}},
		{"inf_bank", box, goodCurve, render3d.CurveDeformOptions{Bank: float32(math.Inf(1))}},
		{"bad_axis", box, goodCurve, render3d.CurveDeformOptions{Axis: 99}},
		{"bad_out_of_range", box, goodCurve, render3d.CurveDeformOptions{OutOfRange: 99}},
		{"bad_slices", box, goodCurve, render3d.CurveDeformOptions{Slices: render3d.MaxDeformSlices + 1}},
		{"fit_to_curve_zero_span", flatPlane, goodCurve, render3d.CurveDeformOptions{Axis: render3d.DeformAxisY, FitToCurve: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := render3d.DeformAlongCurve(tc.mesh, tc.curve, tc.opts); !errors.Is(err, render3d.ErrInvalidMesh) {
				t.Fatalf("got err %v, want wrapping ErrInvalidMesh", err)
			}
		})
	}
}
