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
		if !(math.Abs(float64(l-1)) <= 1e-3) {
			t.Fatalf("normal %d = %v has len %v, want 1", i, n, l)
		}
	}
	for i, tg := range m.Tangents {
		v := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
		l := v.Len()
		if !(math.Abs(float64(l-1)) <= 1e-3) {
			t.Fatalf("tangent %d = %v has len %v, want 1", i, tg, l)
		}
		if len(m.Normals) == len(m.Positions) {
			dot := math.Abs(float64(v.Dot(m.Normals[i])))
			if !(dot <= 1e-3) {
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
		if !(math.Abs(float64(b.Max.Z-r)) <= 1e-3) {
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
			if !(math.Abs(float64(p.Y-0.5)) >= 1e-5) && (!(math.Abs(float64(p.X)) <= 1e-4) || !(math.Abs(float64(p.Z)) <= 1e-4)) {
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
			if !(math.Abs(float64(got.LinearColors[i].X-0.5)) <= 1e-5) {
				t.Fatalf("cut vertex %d LinearColor = %v, want 0.5", i, got.LinearColors[i])
			}
			if !(math.Abs(float64(got.Custom["_MASK"].Data[i]-0.5)) <= 1e-5) {
				t.Fatalf("cut vertex %d _MASK = %v, want 0.5", i, got.Custom["_MASK"].Data[i])
			}
			if !(math.Abs(float64(got.ExtraUVs[0][i].Y-1.0)) <= 1e-5) {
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
	if !(math.Abs(float64(arcLen-wantArcLen)) <= 0.01) {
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
		if !(radial >= float64(R)-0.15) || !(radial <= float64(R)+0.15) {
			t.Fatalf("vert %d deformed pos %v has radial %v outside [%v, %v]", i, p, radial, R-0.15, R+0.15)
		}
		if !(orig.X <= arcLen*0.5-1e-4) && !(math.Abs(float64(bar.Normals[i].X-1)) >= 1e-4) {
			endCapFound = true
			// Tangent at t=1 points along -X; +X cap normal must now point along -X.
			if !(got.Normals[i].Dot(math3d.Vec3{X: -1}) >= 0.99) {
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
			if d := face.Dot(got.Normals[vi]); !(d >= 0.7) {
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
		if !(n.Y >= 0.95) {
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
		if !(nStart.Dot(nEnd) >= 0.98) {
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

func TestDeformAlongCurveBoundaryNormalsWrapExtendAndNon2PiTwist(t *testing.T) {
	// Open straight line along +Y from Y=0 to Y=4: side +X normal must stay (+1,0,0) and
	// top/bottom cap normals (+Y/-Y) must stay aligned at exact s=0 and s=curveLen.
	openLine := math3d.NewCubicBezier3D(
		math3d.Vec3{Y: 0}, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 3}, math3d.Vec3{Y: 4},
	)
	bar := makeSegmentedBarMesh(t, render3d.DeformAxisY, 4, 8) // y in [-2, 2], length = 4

	t.Run("open_curve_wrap_no_normal_flip_at_seam", func(t *testing.T) {
		got, err := render3d.DeformAlongCurve(bar, openLine, render3d.CurveDeformOptions{
			Axis:       render3d.DeformAxisY,
			OutOfRange: render3d.CurveOutOfRangeWrap,
		})
		if err != nil {
			t.Fatalf("DeformAlongCurve open wrap: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		for i := range bar.Positions {
			// Straight line along +Y maps identity frame everywhere; zero 180-deg normal flips!
			if dot := got.Normals[i].Dot(bar.Normals[i]); !(dot >= 0.99) {
				t.Fatalf("vert %d (orig %v) normal %v flipped from %v (dot=%v)", i, bar.Positions[i], got.Normals[i], bar.Normals[i], dot)
			}
		}
	})

	t.Run("open_curve_extend_full_derivative_at_endpoints", func(t *testing.T) {
		// Quarter-circle arc along +X -> +Z of radius R=4; check start (s=0) and end (s=L)
		// outward normals match the exact rotated frame with Twist=0 and Twist=pi/2.
		const R = float32(4)
		k := R * float32(4.0*(math.Sqrt2-1.0)/3.0)
		arc := math3d.NewCubicBezier3D(
			math3d.Vec3{X: R, Y: 0, Z: 0},
			math3d.Vec3{X: R, Y: 0, Z: k},
			math3d.Vec3{X: k, Y: 0, Z: R},
			math3d.Vec3{X: 0, Y: 0, Z: R},
		)
		arcBar := makeSegmentedBarMesh(t, render3d.DeformAxisX, arc.Length(), 16)
		got, err := render3d.DeformAlongCurve(arcBar, arc, render3d.CurveDeformOptions{
			Axis:       render3d.DeformAxisX,
			Twist:      float32(math.Pi / 2),
			OutOfRange: render3d.CurveOutOfRangeExtend,
		})
		if err != nil {
			t.Fatalf("DeformAlongCurve open extend with twist: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		// Verify start cap (-X -> -Z at t=0) and end cap (+X -> -X at t=1) outward normals stay > 0.99.
		startChecked, endChecked := 0, 0
		halfLen := arc.Length() * 0.5
		for i, orig := range arcBar.Positions {
			if !(orig.X >= -halfLen+1e-4) && !(arcBar.Normals[i].X >= -0.99) {
				startChecked++
				if dot := got.Normals[i].Dot(math3d.Vec3{Z: -1}); !(dot >= 0.99) {
					t.Fatalf("start cap vert %d normal %v, want (0,0,-1) (dot=%v)", i, got.Normals[i], dot)
				}
			}
			if !(orig.X <= halfLen-1e-4) && !(arcBar.Normals[i].X <= 0.99) {
				endChecked++
				if dot := got.Normals[i].Dot(math3d.Vec3{X: -1}); !(dot >= 0.99) {
					t.Fatalf("end cap vert %d normal %v, want (-1,0,0) (dot=%v)", i, got.Normals[i], dot)
				}
			}
		}
		if startChecked == 0 || endChecked == 0 {
			t.Fatalf("checked start=%d end=%d cap vertices, want both > 0", startChecked, endChecked)
		}
	})

	t.Run("closed_loop_non_2pi_twist_smooth_end_normals", func(t *testing.T) {
		const pts = 16
		ctrl := make([]math3d.Vec3, pts)
		for i := range pts {
			ang := 2 * math.Pi * float64(i) / float64(pts)
			ctrl[i] = math3d.Vec3{X: float32(6 * math.Cos(ang)), Y: 0, Z: float32(6 * math.Sin(ang))}
		}
		loop := math3d.NewCatmullRom3D(ctrl, true)
		barZ := makeSegmentedBarMesh(t, render3d.DeformAxisZ, loop.Length(), 32)
		for _, twistAngle := range []float32{float32(math.Pi / 2), float32(math.Pi)} {
			got, err := render3d.DeformAlongCurve(barZ, loop, render3d.CurveDeformOptions{
				Axis:       render3d.DeformAxisZ,
				FitToCurve: true,
				Twist:      twistAngle,
			})
			if err != nil {
				t.Fatalf("closed loop twist=%v: %v", twistAngle, err)
			}
			assertUnitNormalsAndValid(t, got)
			// End cap normals at s=0 and s=L must align with -T(0) and +T(1) (both along +Z on this circle) with dot > 0.99.
			t0 := loop.Tangent(0)
			t1 := loop.Tangent(1)
			halfL := loop.Length() * 0.5
			for i, orig := range barZ.Positions {
				if !(orig.Z >= -halfL+1e-4) && !(barZ.Normals[i].Z >= -0.99) {
					if dot := got.Normals[i].Dot(t0.Neg()); !(dot >= 0.99) {
						t.Fatalf("twist=%v s=0 cap vert %d normal %v, want %v (dot=%v)", twistAngle, i, got.Normals[i], t0.Neg(), dot)
					}
				}
				if !(orig.Z <= halfL-1e-4) && !(barZ.Normals[i].Z <= 0.99) {
					if dot := got.Normals[i].Dot(t1); !(dot >= 0.99) {
						t.Fatalf("twist=%v s=L cap vert %d normal %v, want %v (dot=%v)", twistAngle, i, got.Normals[i], t1, dot)
					}
				}
			}
		}
	})
}

func TestDeformAlongCurveFitToCurveWrapKeepsFarEndOnCurveEnd(t *testing.T) {
	// For this span/length pair (v-lo)*(curveLen/meshSpan) overshoots curveLen by one ulp, so the far ring used to wrap to the curve start.
	const span = float32(8.374074935913086)
	const length = float32(43.84394073486328)
	bar := makeSegmentedBarMesh(t, render3d.DeformAxisY, span, 4)
	line := math3d.NewLineCurve3D(math3d.Vec3{}, math3d.Vec3{Z: length})
	curveLen := line.Length()

	got, err := render3d.DeformAlongCurve(bar, line, render3d.CurveDeformOptions{
		Axis:       render3d.DeformAxisY,
		FitToCurve: true,
		OutOfRange: render3d.CurveOutOfRangeWrap,
	})
	if err != nil {
		t.Fatalf("DeformAlongCurve: %v", err)
	}
	assertUnitNormalsAndValid(t, got)
	top := 0
	for i, orig := range bar.Positions {
		if orig.Y < span/2-1e-4 {
			continue
		}
		top++
		if d := got.Positions[i].Z - curveLen; !(d <= 1e-3) || !(d >= -1e-3) {
			t.Fatalf("far-end vert %d z = %v, want curve end %v", i, got.Positions[i].Z, curveLen)
		}
	}
	if top == 0 {
		t.Fatal("no far-end vertices checked")
	}
}

func TestDeformEdgeCasesTightBendRawCoordBoundsLimitsAndTinyAngle(t *testing.T) {
	t.Run("tight_bend_collapsed_jacobian_tangents_stay_orthogonal", func(t *testing.T) {
		// Quarter circle of radius R=0.5 with a bar of cross-section radius 0.5 (R == crossRadius)
		// collapses the inner side's primary-axis Jacobian column; normals and tangents must stay unit & orthogonal.
		const R = float32(0.5)
		k := R * float32(4.0*(math.Sqrt2-1.0)/3.0)
		tightArc := math3d.NewCubicBezier3D(
			math3d.Vec3{X: R, Y: 0, Z: 0},
			math3d.Vec3{X: R, Y: 0, Z: k},
			math3d.Vec3{X: k, Y: 0, Z: R},
			math3d.Vec3{X: 0, Y: 0, Z: R},
		)
		thickBar, err := mesh3d.BoxMesh(tightArc.Length(), 1.0, 1.0, 16, 2, 2)
		if err != nil {
			t.Fatalf("BoxMesh: %v", err)
		}
		if err := thickBar.GenerateTangents(); err != nil {
			t.Fatalf("GenerateTangents: %v", err)
		}
		got, err := render3d.DeformAlongCurve(thickBar, tightArc, render3d.CurveDeformOptions{
			Axis: render3d.DeformAxisX,
		})
		if err != nil {
			t.Fatalf("tight DeformAlongCurve: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
	})

	t.Run("use_raw_axis_coord_maps_zero_to_offset", func(t *testing.T) {
		line := math3d.NewCubicBezier3D(
			math3d.Vec3{X: 0}, math3d.Vec3{X: 2}, math3d.Vec3{X: 4}, math3d.Vec3{X: 6},
		)
		box := makeUnitBoxMesh(t) // X in [-0.5, 0.5]
		got, err := render3d.DeformAlongCurve(box, line, render3d.CurveDeformOptions{
			Axis:            render3d.DeformAxisX,
			Offset:          2.0,
			UseRawAxisCoord: true,
		})
		if err != nil {
			t.Fatalf("UseRawAxisCoord: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		b := got.Bounds()
		if !(math.Abs(float64(b.Min.X-1.5)) <= 1e-4) || !(math.Abs(float64(b.Max.X-2.5)) <= 1e-4) {
			t.Fatalf("UseRawAxisCoord X bounds = [%v, %v], want [1.5, 2.5]", b.Min.X, b.Max.X)
		}
	})

	t.Run("inverted_bounds_rejected_without_fit_to_curve", func(t *testing.T) {
		line := math3d.NewCubicBezier3D(
			math3d.Vec3{Y: 0}, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 2}, math3d.Vec3{Y: 3},
		)
		invBounds := math3d.AABB{Min: math3d.Vec3{X: 2, Y: 0, Z: 0}, Max: math3d.Vec3{X: -2, Y: 1, Z: 1}}
		if _, err := render3d.DeformAlongCurve(makeUnitBoxMesh(t), line, render3d.CurveDeformOptions{
			Axis:   render3d.DeformAxisY,
			Bounds: &invBounds,
		}); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("inverted Bounds err = %v, want ErrInvalidMesh", err)
		}
	})

	t.Run("translated_mesh_collapsed_limits_rejected", func(t *testing.T) {
		box := makeUnitBoxMesh(t)
		for i := range box.Positions {
			box.Positions[i].Y += 1000.5 // Y in [1000, 1001]
		}
		tinyLim := [2]float32{0, 1e-30}
		if _, err := render3d.TwistMesh(box, render3d.TwistOptions{
			Axis:   render3d.DeformAxisY,
			Angle:  1,
			Limits: &tinyLim,
		}); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("collapsed Limits err = %v, want ErrInvalidMesh", err)
		}
	})

	t.Run("tiny_angle_bend_does_not_flatten_mesh", func(t *testing.T) {
		box := makeUnitBoxMesh(t)
		origBounds := box.Bounds()
		got, err := render3d.BendMesh(box, render3d.BendOptions{
			Axis:   render3d.DeformAxisY,
			Angle:  1e-17,
			Slices: 4,
		})
		if err != nil {
			t.Fatalf("tiny-angle BendMesh: %v", err)
		}
		assertUnitNormalsAndValid(t, got)
		b := got.Bounds()
		if !b.Min.ApproxEqual(origBounds.Min, 1e-5) || !b.Max.ApproxEqual(origBounds.Max, 1e-5) {
			t.Fatalf("tiny-angle BendMesh flattened bounds: got %v, want %v", b, origBounds)
		}
	})
}
