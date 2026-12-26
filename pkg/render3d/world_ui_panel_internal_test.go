package render3d

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func worldUIFillRectOps(c core.Color, x, y, w, h float32) []core.DrawOp {
	return []core.DrawOp{
		{Kind: core.DrawFillColor, Color: c},
		{Kind: core.DrawBeginPath},
		{Kind: core.DrawRect, X: x, Y: y, W: w, H: h},
		{Kind: core.DrawFill},
	}
}

// A clip split inside a nested Save must not leave the outer Save's translate applied after both Restores.
func TestRasterizeWorldUIDrawingRestoresTransformAcrossClipSplit(t *testing.T) {
	ops := []core.DrawOp{
		{Kind: core.DrawSave},
		{Kind: core.DrawTranslate, X: 40},
		{Kind: core.DrawSave},
		{Kind: core.DrawBeginPath},
		{Kind: core.DrawRect, X: 0, Y: 0, W: 10, H: 10},
		{Kind: core.DrawClip},
		{Kind: core.DrawFill},
		{Kind: core.DrawRestore},
		{Kind: core.DrawRestore},
	}
	ops = append(ops, worldUIFillRectOps(core.RGB(0xff0000), 0, 0, 10, 10)...)
	img := rasterizeWorldUIDrawing(64, 16, &core.Drawing{Ops: ops}, color.RGBA{}, nil)
	if got := img.RGBAAt(5, 5); got.R < 250 || got.A < 250 {
		t.Fatalf("pixel (5,5) = %+v, want opaque red drawn at the untranslated origin", got)
	}
	if got := img.RGBAAt(45, 5); got.R > 5 {
		t.Fatalf("pixel (45,5) = %+v, want no red: the outer translate leaked past Restore", got)
	}
}

// A clip path built from MoveTo, LineTo and Arc (ImageProgress's radial pie) must clip to the arc's extent, not to the two straight-edge points.
func TestRasterizeWorldUIDrawingClipBoundsIncludeArc(t *testing.T) {
	ops := []core.DrawOp{
		{Kind: core.DrawSave},
		{Kind: core.DrawBeginPath},
		{Kind: core.DrawMoveTo, X: 32, Y: 32},
		{Kind: core.DrawLineTo, X: 32, Y: 0},
		{Kind: core.DrawArc, X: 32, Y: 32, X1: 32, Y1: -math.Pi / 2, X2: math.Pi / 2},
		{Kind: core.DrawClosePath},
		{Kind: core.DrawClip},
	}
	ops = append(ops, worldUIFillRectOps(core.RGB(0xff0000), 0, 0, 64, 64)...)
	ops = append(ops, core.DrawOp{Kind: core.DrawRestore})
	img := rasterizeWorldUIDrawing(64, 64, &core.Drawing{Ops: ops}, color.RGBA{}, nil)
	if got := img.RGBAAt(48, 32); got.R < 250 || got.A < 250 {
		t.Fatalf("pixel (48,32) inside the half-disc clip = %+v, want opaque red", got)
	}
	if got := img.RGBAAt(16, 32); got.A != 0 {
		t.Fatalf("pixel (16,32) left of the half-disc clip = %+v, want transparent", got)
	}
}

func TestAppendArcClipBounds(t *testing.T) {
	id := clipAffine2D{a: 1, d: 1}
	tests := []struct {
		name                   string
		a0, a1                 float64
		ccw                    bool
		minX, minY, maxX, maxY float64
	}{
		{"right half clockwise", -math.Pi / 2, math.Pi / 2, false, 0, -1, 1, 1},
		{"left half counterclockwise", -math.Pi / 2, math.Pi / 2, true, -1, -1, 0, 1},
		{"first quadrant", 0, math.Pi / 2, false, 0, 0, 1, 1},
		{"full circle", 0, 2 * math.Pi, false, -1, -1, 1, 1},
		{"wrapped sweep", 3 * math.Pi / 2, math.Pi / 2, false, 0, -1, 1, 1},
	}
	for _, tt := range tests {
		pts := appendArcClipBounds(nil, id, 0, 0, 1, 1, tt.a0, tt.a1, tt.ccw)
		if len(pts) != 4 {
			t.Fatalf("%s: got %d points, want 4", tt.name, len(pts))
		}
		minX, minY, maxX, maxY := pts[0][0], pts[0][1], pts[0][0], pts[0][1]
		for _, p := range pts[1:] {
			minX, maxX = min(minX, p[0]), max(maxX, p[0])
			minY, maxY = min(minY, p[1]), max(maxY, p[1])
		}
		const eps = 1e-9
		if !(math.Abs(minX-tt.minX) <= eps) || !(math.Abs(minY-tt.minY) <= eps) || !(math.Abs(maxX-tt.maxX) <= eps) || !(math.Abs(maxY-tt.maxY) <= eps) {
			t.Fatalf("%s: bounds (%v,%v)-(%v,%v), want (%v,%v)-(%v,%v)", tt.name, minX, minY, maxX, maxY, tt.minX, tt.minY, tt.maxX, tt.maxY)
		}
	}
	if pts := appendArcClipBounds(nil, id, 0, 0, -1, -1, 0, math.Pi, false); len(pts) != 0 {
		t.Fatalf("negative radius: got %d points, want none", len(pts))
	}
}

// A node scaled to zero must collapse the panel on the GPU too, not leave the last invertible model matrix in the uniform buffer.
func TestWorldUIPanelSingularNodeMatrixReachesUniforms(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	node := scene3d.NewNode("panel")
	panel, err := NewWorldUIPanel(nil, sr.Device(), WorldUIPanelOptions{
		Label:       "singular-node",
		Draw:        func(*core.Drawing, core.Bounds) {},
		PixelWidth:  16,
		PixelHeight: 16,
		WorldWidth:  1,
		WorldHeight: 1,
		Node:        node,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel: %v", err)
	}
	t.Cleanup(func() { _ = panel.Close() })
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	node.SetScale(math3d.Vec3{})
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync after zero scale: %v", err)
	}
	want := node.WorldMatrix()
	if panel.uniformMod != want {
		t.Fatalf("uniform model matrix = %v, want the node's singular matrix %v", panel.uniformMod, want)
	}
	if _, ok := panel.HitTest(math3d.Ray{Origin: math3d.Vec3{Z: 1}, Dir: math3d.Vec3{Z: -1}}); ok {
		t.Fatal("HitTest hit a panel whose node is scaled to zero")
	}

	node.SetScale(math3d.Vec3{X: float32(math.NaN()), Y: 1, Z: 1})
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync after non-finite scale: %v", err)
	}
	if want := (math3d.Mat4{15: 1}); panel.uniformMod != want {
		t.Fatalf("uniform model matrix = %v, want the collapsed matrix %v for a non-finite node transform", panel.uniformMod, want)
	}
}
