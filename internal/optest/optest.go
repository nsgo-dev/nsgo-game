// Package optest compares recorded canvas operations in tests. An operation keeps its text, font, gradient, dash, image, sprites and vertices in the core.Drawing that recorded it, so comparing []core.DrawOp values compares the places they are stored at rather than what is drawn.
package optest

import (
	"math"
	"reflect"

	"github.com/nsgo-dev/nsgo/core"
)

// Equal reports whether a and b recorded the same operations.
func Equal(a, b *core.Drawing) bool {
	if len(a.Ops) != len(b.Ops) {
		return false
	}
	for i := range a.Ops {
		if !Near(a, a.Ops[i], b, b.Ops[i], 0) {
			return false
		}
	}
	return true
}

// Near reports whether op a of da and op b of db are the same operation, their coordinates and their sprites' transforms within eps of each other and the rest equal. Images are compared by their sources, wherever each drawing stores them.
func Near(da *core.Drawing, a core.DrawOp, db *core.Drawing, b core.DrawOp, eps float64) bool {
	near := func(x, y float32) bool { return x == y || math.Abs(float64(x-y)) < eps }
	// Cap reads the byte that Join, Composite, TextAlign and ColorSpace share, and EvenOdd the flag that CCW and Tinted share.
	if a.Kind != b.Kind || a.Color != b.Color || a.Shader != b.Shader || a.Cap() != b.Cap() || a.TextBaseline() != b.TextBaseline() ||
		a.EvenOdd() != b.EvenOdd() || a.Dither() != b.Dither() || a.Sampling() != b.Sampling() || a.TextRendering() != b.TextRendering() {
		return false
	}
	if !near(a.X, b.X) || !near(a.Y, b.Y) || !near(a.X1, b.X1) || !near(a.Y1, b.Y1) || !near(a.X2, b.X2) || !near(a.Y2, b.Y2) || !near(a.W, b.W) || !near(a.H, b.H) {
		return false
	}
	sa, sb := da.AtlasSprites(&a), db.AtlasSprites(&b)
	if len(sa) != len(sb) {
		return false
	}
	for i := range sa {
		s, t := sa[i].Transform, sb[i].Transform
		if sa[i].Rect != sb[i].Rect || sa[i].Color != sb[i].Color || !near(s.A, t.A) || !near(s.B, t.B) || !near(s.C, t.C) || !near(s.D, t.D) || !near(s.TX, t.TX) || !near(s.TY, t.TY) {
			return false
		}
	}
	return da.OpText(&a) == db.OpText(&b) && reflect.DeepEqual(da.OpFont(&a), db.OpFont(&b)) &&
		reflect.DeepEqual(da.OpGradient(&a), db.OpGradient(&b)) && reflect.DeepEqual(da.OpDash(&a), db.OpDash(&b)) &&
		reflect.DeepEqual(da.Image(&a), db.Image(&b)) && reflect.DeepEqual(da.MeshVertices(&a), db.MeshVertices(&b))
}
