package render3d_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"go.yaml.in/yaml/v3"
)

func shFromRGB(r, g, b float32) render3d.IrradianceSH {
	return render3d.ProjectDirectionIrradianceSH(math3d.Vec3{Y: 1}, [3]float32{r, g, b})
}

func linearFieldSH(p math3d.Vec3) render3d.IrradianceSH {
	var sh render3d.IrradianceSH
	for k := range 9 {
		fk := float32(k + 1)
		sh.Coeff[k] = [3]float32{
			0.5 + 0.13*p.X + 0.07*p.Y - 0.05*p.Z + 0.02*fk,
			0.3 - 0.04*p.X + 0.19*p.Y + 0.09*p.Z + 0.01*fk,
			0.7 + 0.08*p.X - 0.06*p.Y + 0.11*p.Z + 0.03*fk,
		}
	}
	return sh
}

func maxSHDiff(a, b render3d.IrradianceSH) float32 {
	var best float32
	for k := range 9 {
		for ch := range 3 {
			d := float32(math.Abs(float64(a.Coeff[k][ch] - b.Coeff[k][ch])))
			if math.IsNaN(float64(d)) {
				// "d > best" skips a NaN, which would make every "maxSHDiff(...) > tol" check pass, so count it as an infinite difference.
				return float32(math.Inf(1))
			}
			if d > best {
				best = d
			}
		}
	}
	return best
}

func assertValidDelaunayTopology(t *testing.T, vol *render3d.TetrahedralProbeVolume) {
	t.Helper()
	if err := vol.Validate(); err != nil {
		t.Fatalf("vol.Validate(): %v", err)
	}
	nTets := len(vol.Tetrahedra)
	if nTets == 0 {
		t.Fatal("expected non-empty tetrahedralization")
	}

	faceVerts := [4][3]int{{1, 2, 3}, {0, 3, 2}, {0, 1, 3}, {0, 2, 1}}
	sort3 := func(a, b, c int32) [3]int32 {
		if a > b {
			a, b = b, a
		}
		if b > c {
			b, c = c, b
		}
		if a > b {
			a, b = b, a
		}
		return [3]int32{a, b, c}
	}

	used := make([]bool, len(vol.Probes))
	for ti, tet := range vol.Tetrahedra {
		for k := range 4 {
			used[tet.Vertices[k]] = true
			nb := tet.Neighbors[k]
			if nb < 0 {
				continue
			}
			fv := faceVerts[k]
			myKey := sort3(tet.Vertices[fv[0]], tet.Vertices[fv[1]], tet.Vertices[fv[2]])
			nbTet := vol.Tetrahedra[nb]
			matched := false
			for nf := range 4 {
				if nbTet.Neighbors[nf] == int32(ti) {
					nfv := faceVerts[nf]
					nbKey := sort3(nbTet.Vertices[nfv[0]], nbTet.Vertices[nfv[1]], nbTet.Vertices[nfv[2]])
					if nbKey == myKey {
						matched = true
						break
					}
				}
			}
			if !matched {
				t.Fatalf("tet %d face %d neighbor %d is not symmetric across shared face %v", ti, k, nb, myKey)
			}
		}
	}
	for i, u := range used {
		if !u {
			t.Fatalf("probe %d (%v) was not referenced by any tetrahedron", i, vol.Probes[i].Position)
		}
	}
}

func TestTetrahedralProbeVolumeRegularAndIrregularClouds(t *testing.T) {
	t.Run("regular 3x3x3 cospherical lattice", func(t *testing.T) {
		var probes []render3d.TetraProbe
		for iz := range 3 {
			for iy := range 3 {
				for ix := range 3 {
					p := math3d.Vec3{X: float32(ix) * 2, Y: float32(iy) * 2, Z: float32(iz) * 2}
					probes = append(probes, render3d.TetraProbe{Position: p, SH: linearFieldSH(p)})
				}
			}
		}
		vol, err := render3d.NewTetrahedralProbeVolume(probes)
		if err != nil {
			t.Fatalf("NewTetrahedralProbeVolume: %v", err)
		}
		assertValidDelaunayTopology(t, vol)

		// Verify total tetrahedral volume matches cube volume (4 * 4 * 4 = 64).
		var totalVol float64
		for _, tet := range vol.Tetrahedra {
			p0 := vol.Probes[tet.Vertices[0]].Position
			p1 := vol.Probes[tet.Vertices[1]].Position
			p2 := vol.Probes[tet.Vertices[2]].Position
			p3 := vol.Probes[tet.Vertices[3]].Position
			e1 := p1.Sub(p0)
			e2 := p2.Sub(p0)
			e3 := p3.Sub(p0)
			totalVol += math.Abs(float64(e1.Cross(e2).Dot(e3))) / 6.0
		}
		if !(math.Abs(totalVol-64.0) <= 1e-3) {
			t.Fatalf("total tetrahedral volume = %v, want 64.0", totalVol)
		}

		// Exact barycentric reproduction of linear SH field everywhere inside the lattice.
		for ix := range 9 {
			for iy := range 9 {
				for iz := range 9 {
					qPos := math3d.Vec3{
						X: float32(ix) * 0.5,
						Y: float32(iy) * 0.5,
						Z: float32(iz) * 0.5,
					}
					res := vol.Query(qPos)
					if res.Exterior {
						t.Fatalf("interior point %v reported Exterior=true", qPos)
					}
					wSum := res.Weights[0] + res.Weights[1] + res.Weights[2] + res.Weights[3]
					if !(math.Abs(float64(wSum-1)) <= 1e-4) {
						t.Fatalf("point %v weight sum = %v, want 1", qPos, wSum)
					}
					got := vol.SampleSH(qPos)
					want := linearFieldSH(qPos)
					if diff := maxSHDiff(got, want); !(diff <= 1e-4) {
						t.Fatalf("linear field reproduction error at %v: %v", qPos, diff)
					}
				}
			}
		}
	})

	t.Run("irregular dense doorway plus sparse outdoor", func(t *testing.T) {
		var probes []render3d.TetraProbe
		// Sparse outdoor box corners.
		for _, x := range []float32{-20, 20} {
			for _, y := range []float32{0, 12} {
				for _, z := range []float32{-20, 20} {
					p := math3d.Vec3{X: x, Y: y, Z: z}
					probes = append(probes, render3d.TetraProbe{Position: p, SH: linearFieldSH(p)})
				}
			}
		}
		// Dense cluster around an interior doorway near (0, 1.5, 0).
		for _, x := range []float32{-0.8, -0.2, 0.2, 0.8} {
			for _, y := range []float32{0.5, 1.5, 2.5} {
				for _, z := range []float32{-0.6, 0.0, 0.6} {
					p := math3d.Vec3{X: x, Y: y, Z: z}
					probes = append(probes, render3d.TetraProbe{Position: p, SH: linearFieldSH(p)})
				}
			}
		}
		// Include an intentional near-duplicate to verify deterministic deduplication.
		probes = append(probes, render3d.TetraProbe{Position: math3d.Vec3{X: 0.2, Y: 1.5, Z: 0.0}, SH: linearFieldSH(math3d.Vec3{X: 0.2, Y: 1.5, Z: 0.0})})

		vol, err := render3d.NewTetrahedralProbeVolume(probes)
		if err != nil {
			t.Fatalf("NewTetrahedralProbeVolume: %v", err)
		}
		assertValidDelaunayTopology(t, vol)
		if len(vol.Probes) != len(probes)-1 {
			t.Fatalf("expected 1 duplicate merged: got %d probes, want %d", len(vol.Probes), len(probes)-1)
		}

		// Sample across dense doorway and sparse outdoor transition: exact linear reproduction.
		for i := range 200 {
			fi := float32(i) / 199.0
			p := math3d.Vec3{
				X: -18 + 36*fi,
				Y: 0.5 + 10*float32(math.Sin(float64(fi)*6.0)*0.5+0.5),
				Z: -15 + 30*float32(math.Cos(float64(fi)*4.0)*0.5+0.5),
			}
			got := vol.SampleSH(p)
			want := linearFieldSH(p)
			if diff := maxSHDiff(got, want); !(diff <= 2e-4) {
				t.Fatalf("irregular cloud linear reproduction error at %v: %v", p, diff)
			}
		}
	})

	t.Run("high aspect ratio 100x1x1 hallway", func(t *testing.T) {
		var probes []render3d.TetraProbe
		for ix := range 11 {
			x := float32(ix) * 10.0 // 0..100
			for _, y := range []float32{0, 1} {
				for _, z := range []float32{0, 1} {
					p := math3d.Vec3{X: x, Y: y, Z: z}
					probes = append(probes, render3d.TetraProbe{Position: p, SH: linearFieldSH(p)})
				}
			}
		}
		vol, err := render3d.NewTetrahedralProbeVolume(probes)
		if err != nil {
			t.Fatalf("NewTetrahedralProbeVolume(hallway): %v", err)
		}
		assertValidDelaunayTopology(t, vol)
		for _, p := range []math3d.Vec3{
			{X: 0.5, Y: 0.5, Z: 0.5},
			{X: 50.0, Y: 0.3, Z: 0.7},
			{X: 99.5, Y: 0.8, Z: 0.2},
		} {
			got := vol.SampleSH(p)
			want := linearFieldSH(p)
			if diff := maxSHDiff(got, want); !(diff <= 5e-4) {
				t.Fatalf("hallway linear reproduction error at %v: %v", p, diff)
			}
		}
	})
}

func TestTetrahedralProbeVolumeC0ContinuityAndExteriorProjection(t *testing.T) {
	// Irregular tetra-decomposed octahedron + offset interior point.
	pts := []math3d.Vec3{
		{X: -3, Y: 0, Z: 0},
		{X: 3, Y: 0, Z: 0},
		{X: 0, Y: -2, Z: 0},
		{X: 0, Y: 4, Z: 0},
		{X: 0, Y: 0, Z: -3},
		{X: 0, Y: 0, Z: 3},
		{X: 0.4, Y: 0.7, Z: -0.3},
		{X: -1.1, Y: 1.3, Z: 0.9},
	}
	probes := make([]render3d.TetraProbe, len(pts))
	for i, p := range pts {
		// Distinct nonlinear SH per probe to catch any C0 jump across shared faces or hull boundaries.
		probes[i] = render3d.TetraProbe{
			Position: p,
			SH:       shFromRGB(float32(i+1)*0.4, float32((i*3)%7)*0.3+0.1, float32(len(pts)-i)*0.25),
		}
	}
	vol, err := render3d.NewTetrahedralProbeVolume(probes)
	if err != nil {
		t.Fatalf("NewTetrahedralProbeVolume: %v", err)
	}
	assertValidDelaunayTopology(t, vol)

	// 1. Check C0 continuity across every shared interior face (step +-1e-5 across face centroid
	// and verify exact agreement with the analytical face-centroid SH average).
	faceVerts := [4][3]int{{1, 2, 3}, {0, 3, 2}, {0, 1, 3}, {0, 2, 1}}
	for ti, tet := range vol.Tetrahedra {
		for f := range 4 {
			fv := faceVerts[f]
			pa := vol.Probes[tet.Vertices[fv[0]]]
			pb := vol.Probes[tet.Vertices[fv[1]]]
			pc := vol.Probes[tet.Vertices[fv[2]]]
			cent := pa.Position.Add(pb.Position).Add(pc.Position).Scale(1.0 / 3.0)
			wantFace := pa.SH.Add(pb.SH).Add(pc.SH).Scale(1.0 / 3.0)
			if diff := maxSHDiff(vol.SampleSH(cent), wantFace); !(diff <= 1e-4) {
				t.Fatalf("face centroid SH mismatch on tet %d face %d: diff=%v", ti, f, diff)
			}
			n := pb.Position.Sub(pa.Position).Cross(pc.Position.Sub(pa.Position)).Norm()
			inPt := cent.Sub(n.Scale(1e-5))
			outPt := cent.Add(n.Scale(1e-5))
			shIn := vol.SampleSH(inPt)
			shOut := vol.SampleSH(outPt)
			if diff := maxSHDiff(shIn, shOut); !(diff <= 5e-3) {
				t.Fatalf("C0 discontinuity across tet %d face %d (neighbor %d): diff=%v", ti, f, tet.Neighbors[f], diff)
			}
			if tet.Neighbors[f] < 0 {
				// Exterior projection across convex hull boundary must also be C0 continuous and report Exterior=true outside.
				resOut := vol.Query(cent.Add(n.Scale(0.5)))
				if !resOut.Exterior {
					t.Fatalf("point outside hull face of tet %d reported Exterior=false", ti)
				}
				wSum := resOut.Weights[0] + resOut.Weights[1] + resOut.Weights[2] + resOut.Weights[3]
				if !(math.Abs(float64(wSum-1)) <= 1e-4) {
					t.Fatalf("exterior projection weight sum = %v, want 1", wSum)
				}
			}
		}
	}

	// 2. Sweep a long line passing from far exterior -> through multiple interior tets -> far exterior.
	prev := vol.SampleSH(math3d.Vec3{X: -6, Y: -3, Z: -4})
	const steps = 400
	for s := 1; s <= steps; s++ {
		u := float32(s) / float32(steps)
		p := math3d.Vec3{X: -6 + 12*u, Y: -3 + 9*u, Z: -4 + 9*u}
		cur := vol.SampleSH(p)
		if diff := maxSHDiff(prev, cur); !(diff <= 0.12) {
			t.Fatalf("C0 jump along exterior-interior-exterior sweep at step %d (%v): diff=%v", s, p, diff)
		}
		prev = cur
	}
}

func TestTetrahedralProbeVolumeDegenerateClouds(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		fb := shFromRGB(0.2, 0.4, 0.6)
		vol, err := render3d.BuildTetrahedralProbeVolume(nil, fb)
		if err != nil {
			t.Fatalf("BuildTetrahedralProbeVolume(nil): %v", err)
		}
		got := vol.SampleSH(math3d.Vec3{X: 1, Y: 2, Z: 3})
		if !(maxSHDiff(got, fb) <= 1e-6) {
			t.Fatalf("empty volume did not return FallbackSH")
		}
	})

	t.Run("single probe", func(t *testing.T) {
		pSH := shFromRGB(1, 0.5, 0.25)
		vol, err := render3d.NewTetrahedralProbeVolume([]render3d.TetraProbe{
			{Position: math3d.Vec3{X: 1, Y: 2, Z: 3}, SH: pSH},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(vol.Tetrahedra) != 0 {
			t.Fatalf("single probe should produce 0 tetrahedra, got %d", len(vol.Tetrahedra))
		}
		if !(maxSHDiff(vol.SampleSH(math3d.Vec3{X: 10, Y: -5, Z: 2}), pSH) <= 1e-6) {
			t.Fatal("single probe volume did not return probe SH")
		}
	})

	t.Run("collinear probes", func(t *testing.T) {
		vol, err := render3d.NewTetrahedralProbeVolume([]render3d.TetraProbe{
			{Position: math3d.Vec3{X: 0, Y: 0, Z: 0}, SH: shFromRGB(0, 0, 0)},
			{Position: math3d.Vec3{X: 2, Y: 0, Z: 0}, SH: shFromRGB(2, 0, 0)},
			{Position: math3d.Vec3{X: 4, Y: 0, Z: 0}, SH: shFromRGB(4, 0, 0)},
			{Position: math3d.Vec3{X: 6, Y: 0, Z: 0}, SH: shFromRGB(6, 0, 0)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(vol.Tetrahedra) != 0 {
			t.Fatalf("collinear cloud should produce 0 tetrahedra, got %d", len(vol.Tetrahedra))
		}
		mid := vol.SampleSH(math3d.Vec3{X: 3, Y: 1, Z: -2})
		want := shFromRGB(3, 0, 0)
		if diff := maxSHDiff(mid, want); !(diff <= 1e-4) {
			t.Fatalf("collinear midpoint diff = %v", diff)
		}
	})

	t.Run("coplanar sheet", func(t *testing.T) {
		var probes []render3d.TetraProbe
		for ix := range 3 {
			for iz := range 3 {
				p := math3d.Vec3{X: float32(ix) * 2, Y: 1, Z: float32(iz) * 2}
				probes = append(probes, render3d.TetraProbe{Position: p, SH: linearFieldSH(p)})
			}
		}
		vol, err := render3d.NewTetrahedralProbeVolume(probes)
		if err != nil {
			t.Fatal(err)
		}
		if len(vol.Tetrahedra) != 0 {
			t.Fatalf("coplanar cloud should produce 0 tetrahedra, got %d", len(vol.Tetrahedra))
		}
		p := math3d.Vec3{X: 1.5, Y: 1.0, Z: 2.5}
		if diff := maxSHDiff(vol.SampleSH(p), linearFieldSH(p)); !(diff <= 1e-4) {
			t.Fatalf("coplanar sheet interpolation error = %v", diff)
		}
	})

	t.Run("non-finite probe rejected", func(t *testing.T) {
		_, err := render3d.NewTetrahedralProbeVolume([]render3d.TetraProbe{
			{Position: math3d.Vec3{X: float32(math.NaN())}},
		})
		if !errors.Is(err, render3d.ErrInvalidProbe) {
			t.Fatalf("expected ErrInvalidProbe for NaN position, got %v", err)
		}
	})
}

func TestTetrahedralProbeVolumeThinWallAntiLeak(t *testing.T) {
	// Lit room at x > 0 (bright warm irradiance), dark room at x < 0 (zero irradiance),
	// separated by a thin wall at x = 0. Probes near the wall record their room-facing Normal
	// and an embedded wall probe has Validity = 0.
	bright := shFromRGB(8, 6, 4)
	dark := render3d.IrradianceSH{}

	probes := []render3d.TetraProbe{
		// Lit room probes (x > 0)
		{Position: math3d.Vec3{X: 0.4, Y: 0, Z: -2}, SH: bright, Validity: 1, Normal: math3d.Vec3{X: 1}},
		{Position: math3d.Vec3{X: 0.4, Y: 0, Z: 2}, SH: bright, Validity: 1, Normal: math3d.Vec3{X: 1}},
		{Position: math3d.Vec3{X: 0.4, Y: 3, Z: 0}, SH: bright, Validity: 1, Normal: math3d.Vec3{X: 1}},
		{Position: math3d.Vec3{X: 3.0, Y: 1.5, Z: 0}, SH: bright, Validity: 1},
		// Dark room probes (x < 0)
		{Position: math3d.Vec3{X: -0.4, Y: 0, Z: -2}, SH: dark, Validity: 1, Normal: math3d.Vec3{X: -1}},
		{Position: math3d.Vec3{X: -0.4, Y: 0, Z: 2}, SH: dark, Validity: 1, Normal: math3d.Vec3{X: -1}},
		{Position: math3d.Vec3{X: -0.4, Y: 3, Z: 0}, SH: dark, Validity: 1, Normal: math3d.Vec3{X: -1}},
		{Position: math3d.Vec3{X: -3.0, Y: 1.5, Z: 0}, SH: dark, Validity: 1},
		// Embedded wall probe (invalid, bright garbage SH that must NOT leak)
		{Position: math3d.Vec3{X: 0, Y: 1, Z: 0}, SH: shFromRGB(100, 100, 100), Validity: 0, Invalid: true, BackfaceFraction: 0.9},
	}

	vol, err := render3d.NewTetrahedralProbeVolume(probes)
	if err != nil {
		t.Fatalf("NewTetrahedralProbeVolume: %v", err)
	}
	assertValidDelaunayTopology(t, vol)

	// Query inside the dark room very close to the thin wall with normal facing into the dark room (-X).
	darkPos := math3d.Vec3{X: -0.15, Y: 1.0, Z: 0.0}
	darkIrr := vol.SampleIrradiance(darkPos, math3d.Vec3{X: -1})
	if !(darkIrr[0] <= 1e-4) || !(darkIrr[1] <= 1e-4) || !(darkIrr[2] <= 1e-4) {
		t.Fatalf("light leaked across thin wall into dark room (facing -X): got %v, want ~0", darkIrr)
	}

	// Regression: receiver surface inside the dark room whose normal points TOWARD the thin wall (+X)
	// must STILL not receive light from the bright room across the wall!
	darkFacingWallIrr := vol.SampleIrradiance(darkPos, math3d.Vec3{X: 1})
	if !(darkFacingWallIrr[0] <= 1e-4) || !(darkFacingWallIrr[1] <= 1e-4) || !(darkFacingWallIrr[2] <= 1e-4) {
		t.Fatalf("light leaked across thin wall onto dark-room surface facing wall (+X): got %v, want ~0", darkFacingWallIrr)
	}

	// Also test with explicit WallDistance recorded (as BakeTetrahedralProbes populates).
	withDist := append([]render3d.TetraProbe(nil), probes...)
	for i := range 3 {
		withDist[i].WallDistance = 0.4
	}
	for i := 4; i < 7; i++ {
		withDist[i].WallDistance = 0.4
	}
	volDist, err := render3d.NewTetrahedralProbeVolume(withDist)
	if err != nil {
		t.Fatalf("NewTetrahedralProbeVolume(withDist): %v", err)
	}
	if irr := volDist.SampleIrradiance(darkPos, math3d.Vec3{X: 1}); !(irr[0] <= 1e-4) || !(irr[1] <= 1e-4) || !(irr[2] <= 1e-4) {
		t.Fatalf("with WallDistance: light leaked onto dark-room surface facing wall (+X): got %v, want ~0", irr)
	}
	if irr := volDist.SampleIrradiance(math3d.Vec3{X: 0.15, Y: 1.0, Z: 0}, math3d.Vec3{X: -1}); !(irr[0] >= bright.Evaluate(math3d.Vec3{X: -1})[0]*0.8) {
		t.Fatalf("with WallDistance: lit-room surface facing wall (-X) too dark: got %v", irr)
	}

	// Query inside the lit room very close to the thin wall with normal facing into the lit room (+X).
	litPos := math3d.Vec3{X: 0.15, Y: 1.0, Z: 0.0}
	litIrr := vol.SampleIrradiance(litPos, math3d.Vec3{X: 1})
	wantLit := bright.Evaluate(math3d.Vec3{X: 1})
	if !(litIrr[0] >= wantLit[0]*0.8) {
		t.Fatalf("lit room irradiance near wall = %v, want near %v (embedded invalid probe must not corrupt)", litIrr, wantLit)
	}
	if !(litIrr[0] <= wantLit[0]*1.2) {
		t.Fatalf("invalid wall probe leaked into lit room: got %v, want near %v", litIrr, wantLit)
	}
}

func TestTetrahedralProbeVolumeYAMLRoundTripAndValidation(t *testing.T) {
	probes := []render3d.TetraProbe{
		{Position: math3d.Vec3{X: 0, Y: 0, Z: 0}, SH: linearFieldSH(math3d.Vec3{X: 0, Y: 0, Z: 0}), Validity: 1},
		{Position: math3d.Vec3{X: 2, Y: 0, Z: 0}, SH: linearFieldSH(math3d.Vec3{X: 2, Y: 0, Z: 0}), Validity: 1, Normal: math3d.Vec3{X: -1}},
		{Position: math3d.Vec3{X: 0, Y: 2, Z: 0}, SH: linearFieldSH(math3d.Vec3{X: 0, Y: 2, Z: 0}), Validity: 0.85, BackfaceFraction: 0.15, VirtualOffset: math3d.Vec3{Y: 0.1}},
		{Position: math3d.Vec3{X: 0, Y: 0, Z: 2}, SH: linearFieldSH(math3d.Vec3{X: 0, Y: 0, Z: 2}), Validity: 1},
		{Position: math3d.Vec3{X: 2, Y: 2, Z: 2}, SH: linearFieldSH(math3d.Vec3{X: 2, Y: 2, Z: 2}), Validity: 0, Invalid: true, BackfaceFraction: 0.95},
	}
	fb := shFromRGB(0.1, 0.2, 0.3)
	vol, err := render3d.BuildTetrahedralProbeVolume(probes, fb)
	if err != nil {
		t.Fatalf("BuildTetrahedralProbeVolume: %v", err)
	}

	raw1, err := vol.SaveYAML()
	if err != nil {
		t.Fatalf("SaveYAML: %v", err)
	}
	if !strings.Contains(string(raw1), "version: 1") {
		t.Fatalf("expected version: 1 in YAML output:\n%s", string(raw1))
	}

	loaded, err := render3d.LoadTetrahedralProbeVolumeYAML(raw1)
	if err != nil {
		t.Fatalf("LoadTetrahedralProbeVolumeYAML: %v", err)
	}
	raw2, err := loaded.SaveYAML()
	if err != nil {
		t.Fatalf("second SaveYAML: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("YAML round-trip is not deterministic:\n--- first ---\n%s\n--- second ---\n%s", raw1, raw2)
	}

	// Verify yaml.Marshal / yaml.Unmarshal works identically with strict KnownFields.
	mBytes, err := yaml.Marshal(vol)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var viaYAML render3d.TetrahedralProbeVolume
	if err := yaml.Unmarshal(mBytes, &viaYAML); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	qPt := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	if diff := maxSHDiff(vol.SampleSH(qPt), viaYAML.SampleSH(qPt)); !(diff <= 1e-6) {
		t.Fatalf("round-tripped volume SH diff = %v", diff)
	}

	// LoadTetrahedralProbeVolumeFS.
	fsys := fstest.MapFS{"probes/scene.tetraprobes.yaml": &fstest.MapFile{Data: raw1}}
	fromFS, err := render3d.LoadTetrahedralProbeVolumeFS(fsys, "probes/scene.tetraprobes.yaml")
	if err != nil {
		t.Fatalf("LoadTetrahedralProbeVolumeFS: %v", err)
	}
	if len(fromFS.Tetrahedra) != len(vol.Tetrahedra) {
		t.Fatalf("FS load tetrahedra count = %d, want %d", len(fromFS.Tetrahedra), len(vol.Tetrahedra))
	}

	// Reject unknown fields via both LoadTetrahedralProbeVolumeYAML and yaml.Unmarshal.
	unknownYAML := string(raw1) + "\nextraUnknownField: 123\n"
	if _, err := render3d.LoadTetrahedralProbeVolumeYAML([]byte(unknownYAML)); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("expected ErrInvalidProbe for unknown field, got %v", err)
	}
	var badVol render3d.TetrahedralProbeVolume
	if err := yaml.Unmarshal([]byte(unknownYAML), &badVol); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("expected ErrInvalidProbe from yaml.Unmarshal on unknown field, got %v", err)
	}

	// Reject out-of-range tetrahedron vertex index.
	badDoc, err := render3d.TetrahedralProbeVolumeToDoc(vol)
	if err != nil {
		t.Fatal(err)
	}
	badDoc.Tetrahedra[0].Vertices[0] = 999
	if err := render3d.ValidateTetrahedralProbeVolumeDoc(badDoc); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("expected ErrInvalidProbe for out-of-range vertex index, got %v", err)
	}

	// Reject NaN SH coefficient.
	nanDoc, err := render3d.TetrahedralProbeVolumeToDoc(vol)
	if err != nil {
		t.Fatal(err)
	}
	nanDoc.Probes[0].SH[0][0] = float32(math.NaN())
	if err := render3d.ValidateTetrahedralProbeVolumeDoc(nanDoc); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("expected ErrInvalidProbe for NaN SH, got %v", err)
	}

	// Reject wrong version.
	verYAML := strings.Replace(string(raw1), "version: 1", "version: 99", 1)
	if _, err := render3d.LoadTetrahedralProbeVolumeYAML([]byte(verYAML)); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("expected ErrInvalidProbe for unsupported version, got %v", err)
	}

	// Empty volume must round-trip cleanly through SaveYAML and LoadTetrahedralProbeVolumeYAML.
	emptyVol, err := render3d.BuildTetrahedralProbeVolume(nil, fb)
	if err != nil {
		t.Fatalf("empty BuildTetrahedralProbeVolume: %v", err)
	}
	emptyRaw, err := emptyVol.SaveYAML()
	if err != nil {
		t.Fatalf("empty SaveYAML: %v", err)
	}
	emptyLoaded, err := render3d.LoadTetrahedralProbeVolumeYAML(emptyRaw)
	if err != nil {
		t.Fatalf("empty LoadTetrahedralProbeVolumeYAML: %v", err)
	}
	if len(emptyLoaded.Probes) != 0 || !(maxSHDiff(emptyLoaded.FallbackSH, fb) <= 1e-6) {
		t.Fatalf("empty round-trip mismatch: probes=%d fallback=%v", len(emptyLoaded.Probes), emptyLoaded.FallbackSH)
	}
	qEmpty := emptyLoaded.Query(math3d.Vec3{X: 1, Y: 2, Z: 3})
	if !qEmpty.Exterior || qEmpty.Indices[0] >= 0 {
		t.Fatalf("empty volume Query = %+v, want Exterior=true and Indices[0]<0", qEmpty)
	}
	qNaN := vol.Query(math3d.Vec3{X: float32(math.NaN())})
	if !qNaN.Exterior || qNaN.Indices[0] >= 0 {
		t.Fatalf("NaN Query = %+v, want Exterior=true and Indices[0]<0", qNaN)
	}
}

func TestTetrahedralProbeVolumeDocRebuildNormalizeAndNeighborValidation(t *testing.T) {
	docSH := func(p math3d.Vec3) [9]render3d.ProbeVec3 {
		sh := linearFieldSH(p)
		var out [9]render3d.ProbeVec3
		for k := range 9 {
			out[k] = render3d.ProbeVec3(sh.Coeff[k])
		}
		return out
	}
	// 1. ToVolume with empty Tetrahedra on a 3D cloud must rebuild Delaunay tetrahedra,
	// normalize non-unit Normal vectors, and zero Validity when Invalid is true.
	doc := &render3d.TetrahedralProbeVolumeDoc{
		Version: 1,
		Probes: []render3d.TetraProbeDoc{
			{Position: [3]float32{0, 0, 0}, SH: docSH(math3d.Vec3{X: 0, Y: 0, Z: 0}), Validity: 1, Normal: &render3d.ProbeVec3{3, 4, 0}},
			{Position: [3]float32{2, 0, 0}, SH: docSH(math3d.Vec3{X: 2, Y: 0, Z: 0}), Validity: 1},
			{Position: [3]float32{0, 2, 0}, SH: docSH(math3d.Vec3{X: 0, Y: 2, Z: 0}), Validity: 1},
			{Position: [3]float32{0, 0, 2}, SH: docSH(math3d.Vec3{X: 0, Y: 0, Z: 2}), Validity: 1},
			{Position: [3]float32{2, 2, 2}, SH: docSH(math3d.Vec3{X: 2, Y: 2, Z: 2}), Validity: 0.7, Invalid: true},
		},
	}
	vol, err := doc.ToVolume()
	if err != nil {
		t.Fatalf("doc.ToVolume(): %v", err)
	}
	if len(vol.Tetrahedra) == 0 {
		t.Fatal("expected ToVolume() with empty Tetrahedra to rebuild Delaunay tetrahedra")
	}
	assertValidDelaunayTopology(t, vol)
	if !(math.Abs(float64(vol.Probes[0].Normal.Len()-1)) <= 1e-5) {
		t.Fatalf("expected ToVolume() to normalize Normal, got %v (len=%v)", vol.Probes[0].Normal, vol.Probes[0].Normal.Len())
	}
	if vol.Probes[4].Validity != 0 {
		t.Fatalf("expected ToVolume() to zero Validity when Invalid=true, got %v", vol.Probes[4].Validity)
	}

	// 2. Neighbor symmetry and shared-face checks in Validate() and ValidateTetrahedralProbeVolumeDoc().
	baseDoc, err := render3d.TetrahedralProbeVolumeToDoc(vol)
	if err != nil {
		t.Fatal(err)
	}
	// Find an internal neighbor link and break symmetry on one side.
	brokenSym := false
	for ti := range baseDoc.Tetrahedra {
		for f := range 4 {
			if baseDoc.Tetrahedra[ti].Neighbors[f] >= 0 {
				baseDoc.Tetrahedra[ti].Neighbors[f] = -1
				brokenSym = true
				break
			}
		}
		if brokenSym {
			break
		}
	}
	if !brokenSym {
		t.Fatal("expected at least one shared interior face in 5-probe tetrahedralization")
	}
	if err := render3d.ValidateTetrahedralProbeVolumeDoc(baseDoc); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("expected ErrInvalidProbe for asymmetric neighbor link in doc, got %v", err)
	}
	badRaw, err := yaml.Marshal(baseDoc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := render3d.LoadTetrahedralProbeVolumeYAML(badRaw); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("expected LoadTetrahedralProbeVolumeYAML to reject asymmetric neighbors, got %v", err)
	}

	// Also verify mismatched shared-face neighbor link (symmetric indices but wrong face slots).
	badFaceVol := &render3d.TetrahedralProbeVolume{
		Bounds:     vol.Bounds,
		Probes:     vol.Probes,
		Tetrahedra: append([]render3d.Tetrahedron(nil), vol.Tetrahedra...),
		FallbackSH: vol.FallbackSH,
	}
	for ti := range badFaceVol.Tetrahedra {
		for f := range 4 {
			nb := badFaceVol.Tetrahedra[ti].Neighbors[f]
			if nb >= 0 {
				// Swap face f with another face slot on ti so the 3 shared vertices no longer match.
				other := (f + 1) % 4
				badFaceVol.Tetrahedra[ti].Neighbors[f], badFaceVol.Tetrahedra[ti].Neighbors[other] =
					badFaceVol.Tetrahedra[ti].Neighbors[other], badFaceVol.Tetrahedra[ti].Neighbors[f]
				if err := badFaceVol.Validate(); !errors.Is(err, render3d.ErrInvalidProbe) {
					t.Fatalf("expected Validate() to reject mismatched shared-face neighbor, got %v", err)
				}
				return
			}
		}
	}
}

func TestTetrahedralProbeVolumeConcurrentQueriesRaceFree(t *testing.T) {
	probes := make([]render3d.TetraProbe, 0, 27)
	for ix := range 3 {
		for iy := range 3 {
			for iz := range 3 {
				p := math3d.Vec3{
					X: float32(ix)*2 + float32((iy+iz)%2)*0.15,
					Y: float32(iy)*2 + float32((ix+iz)%2)*0.11,
					Z: float32(iz)*2 + float32((ix+iy)%2)*0.13,
				}
				probes = append(probes, render3d.TetraProbe{Position: p, SH: linearFieldSH(p)})
			}
		}
	}
	vol, err := render3d.NewTetrahedralProbeVolume(probes)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := vol.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	// Freshly decoded volume has nil atomic accel pointer so concurrent queries race to initialize it.
	fresh, err := render3d.LoadTetrahedralProbeVolumeYAML(raw)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	const workers = 8
	wg.Add(workers)
	for w := range workers {
		go func(id int) {
			defer wg.Done()
			for i := range 64 {
				p := math3d.Vec3{
					X: 0.4 + float32((id*17+i)%30)*0.11,
					Y: 0.4 + float32((id*11+i*3)%30)*0.11,
					Z: 0.4 + float32((id*7+i*5)%30)*0.11,
				}
				q := fresh.Query(p)
				if q.Exterior {
					t.Errorf("interior point %v reported Exterior=true", p)
					return
				}
				sh := fresh.SampleSH(p)
				if diff := maxSHDiff(sh, linearFieldSH(p)); !(diff <= 2e-3) {
					t.Errorf("concurrent SampleSH(%v) diff=%v", p, diff)
					return
				}
				_ = fresh.SampleSHWithNormal(p, math3d.Vec3{Y: 1})
			}
		}(w)
	}
	wg.Wait()
}

func TestTetrahedralProbeVolumeYAMLKeepsUnitNormals(t *testing.T) {
	// Whether normalizing a unit vector twice moves its last digit depends on the direction and the architecture, so cover many directions.
	for i := range 2000 {
		a, b := float64(i)*0.7, float64(i)*0.31
		n := math3d.Vec3{X: float32(math.Cos(a) * math.Cos(b)), Y: float32(math.Sin(b)), Z: float32(math.Sin(a) * math.Cos(b))}.Norm()
		doc := &render3d.TetrahedralProbeVolumeDoc{Version: 1, Probes: []render3d.TetraProbeDoc{{Validity: 1, WallDistance: 0.5, Normal: &render3d.ProbeVec3{n.X, n.Y, n.Z}}}}
		vol, err := doc.ToVolume()
		if err != nil {
			t.Fatalf("ToVolume: %v", err)
		}
		if got := vol.Probes[0].Normal; got != n {
			t.Fatalf("loaded normal = %v, want the saved %v", got, n)
		}
	}

	// A hand-written normal of another length is still normalized.
	doc := &render3d.TetrahedralProbeVolumeDoc{Version: 1, Probes: []render3d.TetraProbeDoc{{Validity: 1, WallDistance: 0.5, Normal: &render3d.ProbeVec3{0, 3, 0}}}}
	vol, err := doc.ToVolume()
	if err != nil {
		t.Fatalf("ToVolume: %v", err)
	}
	if got := vol.Probes[0].Normal; got != (math3d.Vec3{Y: 1}) {
		t.Fatalf("normal of length 3 loaded as %v, want unit length", got)
	}
}
