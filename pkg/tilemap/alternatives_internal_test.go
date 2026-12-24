package tilemap

import (
	"math"
	"testing"
)

func TestComposeFlipFlagsMatchesMatrixMultiplication(t *testing.T) {
	allFlags := []uint32{
		0,
		FlipHorizontal,
		FlipVertical,
		FlipDiagonal,
		FlipHorizontal | FlipVertical,
		FlipHorizontal | FlipDiagonal,
		FlipVertical | FlipDiagonal,
		FlipHorizontal | FlipVertical | FlipDiagonal,
	}
	const tw, th float32 = 16, 16
	pts := [][2]float32{{1, 2}, {15, 3}, {4, 13}, {12, 11}}
	for _, altF := range allFlags {
		aa, ab, ac, ad, ae, af := flipMatrix(altF, 0, 0, tw, th)
		for _, cellF := range allFlags {
			ca, cb, cc, cd, ce, cf := flipMatrix(cellF, 0, 0, tw, th)
			composed := composeFlipFlags(altF, cellF)
			ma, mb, mc, md, me, mf := flipMatrix(composed, 0, 0, tw, th)
			for _, p := range pts {
				// Apply alt first, then cell.
				x1 := aa*p[0] + ac*p[1] + ae
				y1 := ab*p[0] + ad*p[1] + af
				wantX := ca*x1 + cc*y1 + ce
				wantY := cb*x1 + cd*y1 + cf

				gotX := ma*p[0] + mc*p[1] + me
				gotY := mb*p[0] + md*p[1] + mf
				if !(math.Abs(float64(gotX-wantX)) <= 1e-4) || !(math.Abs(float64(gotY-wantY)) <= 1e-4) {
					t.Fatalf("composeFlipFlags(%#x, %#x) = %#x: pt %v got (%v,%v) want (%v,%v)",
						altF, cellF, composed, p, gotX, gotY, wantX, wantY)
				}
			}
		}
	}
}
