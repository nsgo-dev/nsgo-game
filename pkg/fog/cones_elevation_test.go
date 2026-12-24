package fog_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fog"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDirectionalConeOrthogonalAndWrapAround(t *testing.T) {
	const size = 11
	const cx, cy = 5, 5

	t.Run("east_90deg", func(t *testing.T) {
		f := fog.New(size, size, 16, 16)
		f.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 4, Angle: 0, Spread: math.Pi / 2})
		f.Update()
		// Origin and east ray are visible.
		for col := cx; col <= cx+4; col++ {
			if !f.Visible(blue, col, cy) {
				t.Fatalf("expected east cell (%d,%d) visible", col, cy)
			}
		}
		// Boundary diagonals (dx=2, dy=±2 -> ±45°) are included.
		if !f.Visible(blue, cx+2, cy-2) || !f.Visible(blue, cx+2, cy+2) {
			t.Fatal("expected ±45° boundary cells inside 90° east cone")
		}
		// West, north, south cells are outside the cone.
		for _, pt := range [][2]int{{cx - 1, cy}, {cx, cy - 1}, {cx, cy + 1}, {cx - 3, cy}} {
			if f.Visible(blue, pt[0], pt[1]) {
				t.Fatalf("cell %v should be outside east 90° cone", pt)
			}
		}
	})

	t.Run("west_wrap_across_pi", func(t *testing.T) {
		for _, angle := range []float32{math.Pi, -math.Pi, 3 * math.Pi, -3 * math.Pi} {
			f := fog.New(size, size, 16, 16)
			f.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 4, Angle: angle, Spread: math.Pi / 2})
			f.Update()
			// Origin and west ray + WNW/WSW diagonals are visible.
			for _, pt := range [][2]int{{cx, cy}, {cx - 1, cy}, {cx - 4, cy}, {cx - 2, cy - 1}, {cx - 2, cy + 1}, {cx - 2, cy - 2}, {cx - 2, cy + 2}} {
				if !f.Visible(blue, pt[0], pt[1]) {
					t.Fatalf("angle=%v: expected west cell %v visible", angle, pt)
				}
			}
			// East, north, south are hidden.
			for _, pt := range [][2]int{{cx + 1, cy}, {cx, cy - 1}, {cx, cy + 1}, {cx + 3, cy}} {
				if f.Visible(blue, pt[0], pt[1]) {
					t.Fatalf("angle=%v: cell %v should be hidden outside west cone", angle, pt)
				}
			}
		}
	})

	t.Run("seam_crossing_offset_angle", func(t *testing.T) {
		// Angle slightly above -pi so the cone straddles the ±pi seam asymmetrically.
		f := fog.New(size, size, 16, 16)
		f.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 4, Angle: float32(-math.Pi + 0.15), Spread: float32(0.8)})
		f.Update()
		// West (-pi/+pi) and slightly N of west (-pi + 0.25) and slightly S of west (+pi - 0.15) are all inside.
		if !f.Visible(blue, cx, cy) || !f.Visible(blue, cx-3, cy) || !f.Visible(blue, cx-4, cy-1) || !f.Visible(blue, cx-4, cy+1) {
			t.Fatal("seam-crossing cone missed cells across ±pi boundary")
		}
		if f.Visible(blue, cx+1, cy) || f.Visible(blue, cx, cy+2) {
			t.Fatal("seam-crossing cone leaked behind source")
		}
	})

	t.Run("narrow_and_wide_and_full_circle", func(t *testing.T) {
		// Very narrow cone still always reveals origin cell and cardinal ray.
		narrow := fog.New(size, size, 16, 16)
		narrow.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 4, Angle: math.Pi / 2, Spread: 0.02})
		narrow.Update()
		if !narrow.Visible(blue, cx, cy) || !narrow.Visible(blue, cx, cy+3) {
			t.Fatal("narrow south cone must see origin and direct south ray")
		}
		if narrow.Visible(blue, cx+1, cy+3) || narrow.Visible(blue, cx-1, cy+3) || narrow.Visible(blue, cx, cy-1) {
			t.Fatal("narrow south cone saw cells off axis")
		}

		// Wide 270° cone facing east leaves only the 90° west wedge dark.
		wide := fog.New(size, size, 16, 16)
		wide.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 4, Angle: 0, Spread: 1.5 * math.Pi})
		wide.Update()
		if !wide.Visible(blue, cx+3, cy) || !wide.Visible(blue, cx, cy-3) || !wide.Visible(blue, cx, cy+3) {
			t.Fatal("270° east cone missed E/N/S cells")
		}
		if wide.Visible(blue, cx-3, cy) {
			t.Fatal("270° east cone should not see directly behind (west)")
		}

		// Spread <= 0, >= 2*pi, or NaN/Inf behaves as 360° circle.
		fullRef := fog.New(size, size, 16, 16)
		fullRef.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 3})
		fullRef.Update()
		for _, spr := range []float32{0, -1, 2 * math.Pi, 10, float32(math.NaN()), float32(math.Inf(1))} {
			g := fog.New(size, size, 16, 16)
			g.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 3, Angle: 1.2, Spread: spr})
			g.Update()
			if picture(g, blue) != picture(fullRef, blue) {
				t.Fatalf("spread=%v did not match 360° circle", spr)
			}
		}

		// Non-finite Angle with directional Spread reveals nothing and does not panic.
		badAng := fog.New(size, size, 16, 16)
		badAng.AddSource(fog.Source{Team: blue, Col: cx, Row: cy, Radius: 3, Angle: float32(math.NaN()), Spread: math.Pi / 2})
		badAng.Update()
		if badAng.ExploredCount(blue) != 0 {
			t.Fatalf("NaN directional angle revealed %d cells, want 0", badAng.ExploredCount(blue))
		}
	})
}

func TestDirectionalConePreservesSymmetricShadowcasting(t *testing.T) {
	// Compare cone visibility against full-circle shadowcasting intersected with the open-ground cone:
	// obstacles must cast the exact same symmetric shadows inside the cone.
	fFull := fog.New(13, 13, 16, 16)
	fOpenCone := fog.New(13, 13, 16, 16)
	fWallCone := fog.New(13, 13, 16, 16)

	walls := [][2]int{{8, 5}, {8, 6}, {8, 7}, {7, 4}, {9, 8}}
	for _, w := range walls {
		fFull.SetOpaque(w[0], w[1], true)
		fWallCone.SetOpaque(w[0], w[1], true)
	}

	const angle = float32(0.15)
	const spread = float32(math.Pi * 0.6)
	fFull.AddSource(fog.Source{Team: blue, Col: 5, Row: 6, Radius: 6})
	fOpenCone.AddSource(fog.Source{Team: blue, Col: 5, Row: 6, Radius: 6, Angle: angle, Spread: spread})
	fWallCone.AddSource(fog.Source{Team: blue, Col: 5, Row: 6, Radius: 6, Angle: angle, Spread: spread})
	fFull.Update()
	fOpenCone.Update()
	fWallCone.Update()

	// Behind the wall at (9,6) and (10,6) must be shadowed inside the cone.
	if fWallCone.Visible(blue, 9, 6) || fWallCone.Visible(blue, 10, 6) {
		t.Fatalf("wall failed to cast shadow inside cone:\n%s", picture(fWallCone, blue))
	}
	// Exact intersection identity: wallCone == fullShadowcast ∩ openCone.
	for row := range 13 {
		for col := range 13 {
			got := fWallCone.Visible(blue, col, row)
			want := fFull.Visible(blue, col, row) && fOpenCone.Visible(blue, col, row)
			if got != want {
				t.Fatalf("cell (%d,%d): wallCone=%v, want full&&openCone=%v", col, row, got, want)
			}
		}
	}
}

func TestDirectionalConeProjectedOrientations(t *testing.T) {
	configs := []struct {
		name        string
		orientation tilemap.Orientation
		axis        tilemap.StaggerAxis
		index       tilemap.StaggerIndex
		tw, th      float32
	}{
		{"isometric", tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32},
		{"staggered_y", tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32},
		{"staggered_x", tilemap.OrientationStaggered, tilemap.StaggerX, tilemap.StaggerEven, 64, 32},
		{"hex_pointy", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 36},
		{"hex_flat", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerEven, 36, 32},
	}

	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			m := tilemap.New(11, 11, tc.tw, tc.th)
			m.Orientation = tc.orientation
			m.StaggerAxis = tc.axis
			m.StaggerIndex = tc.index

			f := fog.NewFromTilemap(m, 0)
			const ox, oy = 5, 5
			// Facing east (Angle = 0) with 90° spread.
			f.AddSource(fog.Source{Team: blue, Col: ox, Row: oy, Radius: 4, Angle: 0, Spread: math.Pi / 2})
			f.Update()

			if !f.Visible(blue, ox, oy) {
				t.Fatal("origin cell not visible")
			}

			originPt := m.TileToWorld(ox, oy)
			sawEast := false
			for row := range 11 {
				for col := range 11 {
					if col == ox && row == oy {
						continue
					}
					if !f.Visible(blue, col, row) {
						continue
					}
					pt := m.TileToWorld(col, row)
					dx := float64(pt.X - originPt.X)
					dy := float64(pt.Y - originPt.Y)
					ang := math.Atan2(dy, dx)
					if !(math.Abs(ang) <= math.Pi/4+1e-3) {
						t.Fatalf("visible cell (%d,%d) has world angle %.4f rad outside east ±pi/4 cone", col, row, ang)
					}
					if dx > 0 {
						sawEast = true
					}
				}
			}
			if !sawEast {
				t.Fatal("east cone revealed no cells to the east")
			}
		})
	}
}

func TestElevationBlockingAndHighGroundRules(t *testing.T) {
	// Layout (9x5):
	// Col 0..2: low ground (elev 0)
	// Col 4: ridge (elev 1)
	// Col 6..8: low ground (elev 0), with a high plateau at (1,2) elev 2 in one subtest.
	t.Run("low_ground_blocked_behind_cliff_high_sees_over", func(t *testing.T) {
		f := fog.New(9, 5, 16, 16)
		f.SetElevationRect(4, 0, 1, 5, 1) // vertical cliff wall at col 4, height 1
		if f.Elevation(4, 2) != 1 || f.Elevation(3, 2) != 0 || f.Elevation(-1, 0) != 0 {
			t.Fatalf("unexpected elevations: (4,2)=%d (3,2)=%d (-1,0)=%d", f.Elevation(4, 2), f.Elevation(3, 2), f.Elevation(-1, 0))
		}

		// Low-ground scout on team blue at (1, 2) with cell elevation 0.
		f.AddSource(fog.Source{Team: blue, Col: 1, Row: 2, Radius: 8})
		// High-ground watchtower on team red at (1, 2) on a height-2 hill (or Source.Elevation=2).
		f.SetElevation(1, 0, 2)
		f.AddSource(fog.Source{Team: red, Col: 1, Row: 0, Radius: 8})
		f.Update()

		// Blue (elev 0) sees cliff face at col 4 itself, but is blocked behind col 4 (cols 5..8).
		if !f.Visible(blue, 4, 2) {
			t.Fatal("low-ground scout should see the cliff edge cell itself")
		}
		for col := 5; col < 9; col++ {
			if f.Visible(blue, col, 2) {
				t.Fatalf("low-ground scout saw cell (%d,2) behind height-1 cliff:\n%s", col, picture(f, blue))
			}
		}

		// Red stands on cell elevation 2 (inherits terrain height with Source.Elevation=0) -> sees right over height-1 ridge!
		for col := 0; col < 9; col++ {
			if !f.Visible(red, col, 0) {
				t.Fatalf("high-ground unit at elev 2 should see (%d,0) over height-1 ridge:\n%s", col, picture(f, red))
			}
		}
	})

	t.Run("source_elevation_offset_vs_cell_elevation", func(t *testing.T) {
		f := fog.New(9, 3, 16, 16)
		// Ridge at col 4 has height 2.
		f.SetElevationRect(4, 0, 1, 3, 2)
		// Cell (1, 1) has terrain elevation 1.
		f.SetElevation(1, 1, 1)

		// Source with Elevation=0 inherits terrain height 1 -> still blocked by height-2 ridge.
		id := f.AddSource(fog.Source{Team: blue, Col: 1, Row: 1, Radius: 7, Elevation: 0})
		f.Update()
		if f.Visible(blue, 6, 1) {
			t.Fatal("effective elev 1 should be blocked by height-2 ridge")
		}

		// Raising Source.Elevation to +1 makes effective height 1 + 1 = 2 -> now sees over height-2 ridge!
		f.SetSource(id, fog.Source{Team: blue, Col: 1, Row: 1, Radius: 7, Elevation: 1})
		f.Update()
		if !f.Visible(blue, 6, 1) {
			t.Fatal("effective elev 2 (cell 1 + source 1) should see over height-2 ridge")
		}

		// Lowering Source.Elevation to -1 on cell elev 1 makes effective height 0 -> blocked even by height-1 terrain.
		f.SetElevationRect(4, 0, 1, 3, 1)
		f.SetSource(id, fog.Source{Team: blue, Col: 1, Row: 1, Radius: 7, Elevation: -1})
		f.Update()
		if f.Visible(blue, 6, 1) {
			t.Fatal("effective elev 0 (cell 1 + source -1) should be blocked by height-1 ridge")
		}
	})

	t.Run("trench_negative_elevation_blocked_by_zero_ground", func(t *testing.T) {
		f := fog.New(7, 3, 16, 16)
		f.SetElevation(1, 1, -1) // trench at (1, 1); surrounding ground is elevation 0.
		f.AddSource(fog.Source{Team: blue, Col: 1, Row: 1, Radius: 5})
		f.Update()
		// Immediate rim cell (2,1) is visible as cliff face, but (3,1) and beyond are blocked by elev 0 > -1.
		if !f.Visible(blue, 1, 1) || !f.Visible(blue, 2, 1) {
			t.Fatal("trench source should see its own cell and immediate rim")
		}
		if f.Visible(blue, 3, 1) || f.Visible(blue, 4, 1) {
			t.Fatalf("trench source saw past higher ground:\n%s", picture(f, blue))
		}
	})

	t.Run("elevation_on_hex_grid", func(t *testing.T) {
		f := fog.New(9, 9, 32, 36)
		f.Orientation = tilemap.OrientationHexagonal
		f.StaggerAxis = tilemap.StaggerY
		f.StaggerIndex = tilemap.StaggerOdd
		// Ridge east of (3, 4).
		f.SetElevation(4, 3, 2)
		f.SetElevation(4, 4, 2)
		f.SetElevation(4, 5, 2)

		id := f.AddSource(fog.Source{Team: blue, Col: 3, Row: 4, Radius: 4})
		f.Update()
		if f.Visible(blue, 6, 4) {
			t.Fatal("low hex source should be blocked behind height-2 hex ridge")
		}

		f.SetSource(id, fog.Source{Team: blue, Col: 3, Row: 4, Radius: 4, Elevation: 2})
		f.Update()
		if !f.Visible(blue, 6, 4) {
			t.Fatal("elevated hex source should see over height-2 hex ridge")
		}
	})

	t.Run("elevation_on_isometric_and_staggered", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			orient tilemap.Orientation
		}{
			{"isometric", tilemap.OrientationIsometric},
			{"staggered", tilemap.OrientationStaggered},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := fog.New(9, 9, 64, 32)
				f.Orientation = tc.orient
				// Ridge dividing col 4 across rows 0..8.
				f.SetElevationRect(4, 0, 1, 9, 2)

				id := f.AddSource(fog.Source{Team: blue, Col: 2, Row: 4, Radius: 6})
				f.Update()
				if f.Visible(blue, 6, 4) {
					t.Fatalf("%s: low source saw past height-2 ridge", tc.name)
				}

				f.SetSource(id, fog.Source{Team: blue, Col: 2, Row: 4, Radius: 6, Elevation: 2})
				f.Update()
				if !f.Visible(blue, 6, 4) {
					t.Fatalf("%s: elevated source should see over height-2 ridge", tc.name)
				}
			})
		}
	})

	t.Run("set_elevation_rect_overflow_guard", func(t *testing.T) {
		f := fog.New(4, 4, 16, 16)
		// Negative w/h with math.MinInt col/row must not underflow and corrupt the grid.
		f.SetElevationRect(math.MinInt, 0, -1, 1, 5)
		f.SetElevationRect(0, math.MinInt, 1, -1, 5)
		f.SetElevationRect(math.MinInt, math.MinInt, 1, 1, 5)
		for row := range 4 {
			for col := range 4 {
				if h := f.Elevation(col, row); h != 0 {
					t.Fatalf("cell (%d,%d) elevation = %d, want 0", col, row, h)
				}
			}
		}
	})
}

func TestDirectionalConeProjectedWallsOriginAndNonFiniteGuards(t *testing.T) {
	// Cone + wall intersection identity on isometric, staggered, and hexagonal grids.
	configs := []struct {
		name   string
		orient tilemap.Orientation
		axis   tilemap.StaggerAxis
		index  tilemap.StaggerIndex
		tw, th float32
	}{
		{"isometric", tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32},
		{"staggered", tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32},
		{"hexagonal", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 36},
	}
	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			makeFog := func(withWalls bool) *fog.Fog {
				f := fog.New(11, 11, tc.tw, tc.th)
				f.Orientation = tc.orient
				f.StaggerAxis = tc.axis
				f.StaggerIndex = tc.index
				if withWalls {
					f.SetOpaque(6, 5, true)
					f.SetOpaque(6, 4, true)
					f.SetOpaque(6, 6, true)
				}
				return f
			}
			fFull := makeFog(true)
			fOpenCone := makeFog(false)
			fWallCone := makeFog(true)

			const angle = float32(0)
			const spread = float32(math.Pi * 0.65)
			fFull.AddSource(fog.Source{Team: blue, Col: 4, Row: 5, Radius: 5})
			fOpenCone.AddSource(fog.Source{Team: blue, Col: 4, Row: 5, Radius: 5, Angle: angle, Spread: spread})
			fWallCone.AddSource(fog.Source{Team: blue, Col: 4, Row: 5, Radius: 5, Angle: angle, Spread: spread})
			fFull.Update()
			fOpenCone.Update()
			fWallCone.Update()

			for row := range 11 {
				for col := range 11 {
					got := fWallCone.Visible(blue, col, row)
					want := fFull.Visible(blue, col, row) && fOpenCone.Visible(blue, col, row)
					if got != want {
						t.Fatalf("%s cell (%d,%d): wallCone=%v, want full&&openCone=%v", tc.name, col, row, got, want)
					}
				}
			}
		})
	}

	// Large world Origin must not cause float32 cancellation in projected cone math.
	base := fog.New(9, 9, 32, 36)
	base.Orientation = tilemap.OrientationHexagonal
	base.AddSource(fog.Source{Team: blue, Col: 4, Row: 4, Radius: 3, Angle: 0.3, Spread: math.Pi / 2})
	base.Update()

	shifted := fog.New(9, 9, 32, 36)
	shifted.Orientation = tilemap.OrientationHexagonal
	shifted.Origin = core.Point{X: 1e7, Y: 1e7}
	shifted.AddSource(fog.Source{Team: blue, Col: 4, Row: 4, Radius: 3, Angle: 0.3, Spread: math.Pi / 2})
	shifted.Update()
	if picture(shifted, blue) != picture(base, blue) {
		t.Fatalf("large Origin altered projected cone:\ngot:\n%s\nwant:\n%s", picture(shifted, blue), picture(base, blue))
	}

	// Non-finite TileWidth / TileHeight / HexSideLength fall back cleanly without panicking or hiding origin.
	badTile := fog.New(7, 7, float32(math.NaN()), float32(math.Inf(1)))
	badTile.Orientation = tilemap.OrientationHexagonal
	badTile.HexSideLength = float32(math.NaN())
	badTile.AddSource(fog.Source{Team: blue, Col: 3, Row: 3, Radius: 2, Angle: 0, Spread: math.Pi / 2})
	badTile.Update()
	if !badTile.Visible(blue, 3, 3) || !badTile.Visible(blue, 4, 3) {
		t.Fatal("non-finite tile dimensions broke projected cone fallback")
	}
}

func TestSnapshotV1BackwardCompatibilityAndV2RoundTrip(t *testing.T) {
	// Exact v1 snapshot from prior version must remain 100% loadable.
	const v1Text = `{"version":1,"width":3,"height":2,"tileWidth":8,"tileHeight":8,"opaque":[".#.","..."],"nextSource":2,"sources":[{"id":1,"team":2,"col":2,"row":1,"radius":1},{"id":2,"team":1,"col":0,"row":0,"radius":0}],"teams":[{"team":1,"explored":["#..","..."]},{"team":2,"explored":[".##",".##"]}]}`
	var fromV1 fog.Fog
	if err := json.Unmarshal([]byte(v1Text), &fromV1); err != nil {
		t.Fatalf("v1 snapshot refused: %v", err)
	}
	if !fromV1.Opaque(1, 0) || !fromV1.Visible(blue, 0, 0) || !fromV1.Visible(red, 2, 1) || fromV1.Elevation(1, 0) != 0 {
		t.Fatalf("v1 snapshot state mismatch")
	}

	// Build a v2 fog with negative/positive elevations, directional cone, and source elevation offset.
	f := fog.New(5, 3, 16, 16)
	f.SetElevation(2, 0, 2)
	f.SetElevation(2, 1, 2)
	f.SetElevation(2, 2, 2)
	f.SetElevation(0, 1, -1)
	f.AddSource(fog.Source{Team: blue, Col: 1, Row: 1, Radius: 4, Angle: 0, Spread: math.Pi / 2, Elevation: 2})
	f.Update()

	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("Marshal v2: %v", err)
	}
	if !strings.Contains(string(raw), `"version":2`) || !strings.Contains(string(raw), `"elevation"`) || !strings.Contains(string(raw), `"spread"`) {
		t.Fatalf("v2 snapshot missing expected fields: %s", raw)
	}

	var loaded fog.Fog
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatalf("Unmarshal v2: %v\n%s", err, raw)
	}
	if loaded.Elevation(2, 1) != 2 || loaded.Elevation(0, 1) != -1 {
		t.Fatalf("loaded elevations = (%d, %d), want (2, -1)", loaded.Elevation(2, 1), loaded.Elevation(0, 1))
	}
	if picture(&loaded, blue) != picture(f, blue) {
		t.Fatalf("loaded visibility differs:\ngot:\n%s\nwant:\n%s", picture(&loaded, blue), picture(f, blue))
	}
	again, err := json.Marshal(&loaded)
	if err != nil {
		t.Fatalf("re-marshal v2: %v", err)
	}
	if !bytes.Equal(raw, again) {
		t.Fatalf("v2 snapshot not deterministic:\n%s\n%s", raw, again)
	}

	// Invalid v1/v2 snapshots must be rejected cleanly.
	bad := map[string]struct {
		raw  string
		want error
	}{
		"v1_with_elevation": {
			`{"version":1,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"elevation":[[0,1]],"nextSource":0}`,
			fog.ErrInvalidSnapshot,
		},
		"v1_with_source_spread": {
			`{"version":1,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"nextSource":1,"sources":[{"id":1,"team":1,"col":0,"row":0,"radius":1,"spread":1.5}],"teams":[{"team":1,"explored":["#."]}]}`,
			fog.ErrInvalidSnapshot,
		},
		"v1_with_zero_angle": {
			`{"version":1,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"nextSource":1,"sources":[{"id":1,"team":1,"col":0,"row":0,"radius":1,"angle":0}],"teams":[{"team":1,"explored":["#."]}]}`,
			fog.ErrInvalidSnapshot,
		},
		"v1_with_zero_spread": {
			`{"version":1,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"nextSource":1,"sources":[{"id":1,"team":1,"col":0,"row":0,"radius":1,"spread":0}],"teams":[{"team":1,"explored":["#."]}]}`,
			fog.ErrInvalidSnapshot,
		},
		"v1_with_zero_elevation": {
			`{"version":1,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"nextSource":1,"sources":[{"id":1,"team":1,"col":0,"row":0,"radius":1,"elevation":0}],"teams":[{"team":1,"explored":["#."]}]}`,
			fog.ErrInvalidSnapshot,
		},
		"v2_bad_elevation_rows": {
			`{"version":2,"width":2,"height":2,"tileWidth":1,"tileHeight":1,"elevation":[[0,1]],"nextSource":0}`,
			fog.ErrInvalidSnapshot,
		},
		"v2_bad_elevation_cols": {
			`{"version":2,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"elevation":[[0,1,2]],"nextSource":0}`,
			fog.ErrInvalidSnapshot,
		},
		"v2_negative_spread": {
			`{"version":2,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"nextSource":1,"sources":[{"id":1,"team":1,"col":0,"row":0,"radius":1,"spread":-0.5}],"teams":[{"team":1,"explored":["#."]}]}`,
			fog.ErrInvalidSnapshot,
		},
		"future_v3": {
			`{"version":3,"width":2,"height":1,"tileWidth":1,"tileHeight":1,"nextSource":0}`,
			fog.ErrFutureVersion,
		},
	}
	for name, tc := range bad {
		t.Run(name, func(t *testing.T) {
			var g fog.Fog
			err := json.Unmarshal([]byte(tc.raw), &g)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}
