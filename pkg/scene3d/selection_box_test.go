package scene3d_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func addBoxNode(sc *scene3d.Scene, name string, pos math3d.Vec3, half float32, layer uint32) *scene3d.Node {
	n := scene3d.NewNode(name)
	n.SetPosition(pos)
	n.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -half, Y: -half, Z: -half},
		Max: math3d.Vec3{X: half, Y: half, Z: half},
	})
	n.Layer = layer
	_ = sc.Add(n)
	return n
}

func nodeNames(nodes []*scene3d.Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Name
	}
	slices.Sort(out)
	return out
}

func TestSelectionBoxTouchVsEncloseAcrossCameras(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)

	// Place three boxes at Z = -10 (in front of camera at origin looking down -Z):
	// - "inside": centered at (0, 0, -10), half-extent 0.4 -> fully inside central marquee
	// - "straddle": centered at (2.0, 0, -10), half-extent 0.6 -> straddles right edge of marquee
	// - "outside": centered at (-5.0, 0, -10), half-extent 0.4 -> completely outside marquee
	// - "behind": centered at (0, 0, +5), half-extent 0.4 -> behind camera
	// - "hidden": centered at (0, 0, -10), Visible=false -> filtered out
	// - "layer2": centered at (0, 0, -10), Layer=1<<1 -> filtered by LayerDefault
	sc := scene3d.NewScene()
	inside := addBoxNode(sc, "inside", math3d.Vec3{X: 0, Y: 0, Z: -10}, 0.4, scene3d.LayerDefault)
	straddle := addBoxNode(sc, "straddle", math3d.Vec3{X: 2.0, Y: 0, Z: -10}, 0.6, scene3d.LayerDefault)
	_ = addBoxNode(sc, "outside", math3d.Vec3{X: -5.0, Y: 0, Z: -10}, 0.4, scene3d.LayerDefault)
	_ = addBoxNode(sc, "behind", math3d.Vec3{X: 0, Y: 0, Z: 5}, 0.4, scene3d.LayerDefault)
	hidden := addBoxNode(sc, "hidden", math3d.Vec3{X: 0, Y: 0, Z: -10}, 0.4, scene3d.LayerDefault)
	hidden.SetVisible(false)
	_ = addBoxNode(sc, "layer2", math3d.Vec3{X: 0, Y: 0, Z: -10}, 0.4, 1<<1)
	sc.UpdateTransforms()

	cameras := []struct {
		name string
		cam  *scene3d.Camera
	}{
		{
			name: "perspective_forwardZ",
			cam:  scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), viewW/viewH, 0.1, 100),
		},
		{
			name: "perspective_reversedZ_finite",
			cam: &scene3d.Camera{
				Pos:        math3d.Vec3Zero(),
				Rot:        math3d.QuatIdentity(),
				Projection: scene3d.PerspectiveReversedProjection(math3d.DegToRad(60), viewW/viewH, 0.1, 100),
			},
		},
		{
			name: "perspective_reversedZ_infinite",
			cam: &scene3d.Camera{
				Pos:        math3d.Vec3Zero(),
				Rot:        math3d.QuatIdentity(),
				Projection: scene3d.PerspectiveReversedProjection(math3d.DegToRad(60), viewW/viewH, 0.1, float32(math.Inf(1))),
			},
		},
		{
			name: "orthographic_forwardZ",
			cam:  scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 10, viewW/viewH, 0.1, 100),
		},
		{
			name: "orthographic_reversedZ",
			cam: &scene3d.Camera{
				Pos:        math3d.Vec3Zero(),
				Rot:        math3d.QuatIdentity(),
				Projection: scene3d.OrthographicReversedProjection(10, viewW/viewH, 0.1, 100),
			},
		},
	}

	for _, tc := range cameras {
		t.Run(tc.name, func(t *testing.T) {
			// Build a marquee whose right edge cuts directly through straddle's center X=2.0,
			// while fully enclosing "inside" and excluding "outside".
			inMin, _, ok1 := tc.cam.WorldToScreen(inside.WorldBounds().Min, viewW, viewH)
			inMax, _, ok2 := tc.cam.WorldToScreen(inside.WorldBounds().Max, viewW, viewH)
			strCenter, _, ok3 := tc.cam.WorldToScreen(straddle.WorldTransform().Pos, viewW, viewH)
			if !ok1 || !ok2 || !ok3 {
				t.Fatalf("test boxes not visible: ok1=%v ok2=%v ok3=%v", ok1, ok2, ok3)
			}
			x0 := min(inMin.X, inMax.X) - 20
			x1 := strCenter.X // bisects "straddle"
			y0 := min(inMin.Y, inMax.Y) - 20
			y1 := max(inMin.Y, inMax.Y) + 20

			// Touch mode selects both "inside" and "straddle".
			touch := sc.SelectBox(tc.cam, x0, y0, x1, y1, viewW, viewH, scene3d.SelectBoxTouch, scene3d.LayerDefault)
			if got := nodeNames(touch); !slices.Equal(got, []string{"inside", "straddle"}) {
				t.Fatalf("Touch = %v, want [inside straddle]", got)
			}

			// Enclose mode selects ONLY "inside" ("straddle" extends past x1).
			enclose := sc.SelectBox(tc.cam, x0, y0, x1, y1, viewW, viewH, scene3d.SelectBoxEnclose, scene3d.LayerDefault)
			if got := nodeNames(enclose); !slices.Equal(got, []string{"inside"}) {
				t.Fatalf("Enclose = %v, want [inside]", got)
			}

			// Reversed drag corner orders produce identical results.
			rev := sc.SelectBox(tc.cam, x1, y1, x0, y0, viewW, viewH, scene3d.SelectBoxTouch, scene3d.LayerDefault)
			if got := nodeNames(rev); !slices.Equal(got, []string{"inside", "straddle"}) {
				t.Fatalf("reversed corners Touch = %v, want [inside straddle]", got)
			}

			// LayerAll includes layer2 as well.
			allLayers := sc.SelectBox(tc.cam, x0, y0, x1, y1, viewW, viewH, scene3d.SelectBoxEnclose, scene3d.LayerAll)
			if got := nodeNames(allLayers); !slices.Equal(got, []string{"inside", "layer2"}) {
				t.Fatalf("LayerAll Enclose = %v, want [inside layer2]", got)
			}
		})
	}
}

func TestSelectionFrustumEdgeCasesAndZeroAllocInto(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), viewW/viewH, 0.1, 100)
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// Degenerate, off-screen, non-finite, and nil inputs return ok=false.
	badCases := []struct {
		name               string
		cam                *scene3d.Camera
		x0, y0, x1, y1     float32
		vw, vh             float32
	}{
		{"nil_cam", nil, 10, 10, 100, 100, viewW, viewH},
		{"zero_width", cam, 50, 10, 50, 100, viewW, viewH},
		{"zero_height", cam, 10, 50, 100, 50, viewW, viewH},
		{"offscreen_left", cam, -100, 10, -10, 100, viewW, viewH},
		{"offscreen_right", cam, 810, 10, 900, 100, viewW, viewH},
		{"offscreen_top", cam, 10, -100, 100, -1, viewW, viewH},
		{"offscreen_bottom", cam, 10, 610, 100, 700, viewW, viewH},
		{"nan_x0", cam, nan, 10, 100, 100, viewW, viewH},
		{"inf_y1", cam, 10, 10, 100, inf, viewW, viewH},
		{"zero_viewW", cam, 10, 10, 100, 100, 0, viewH},
		{"neg_viewH", cam, 10, 10, 100, 100, viewW, -10},
	}
	for _, tc := range badCases {
		if _, ok := scene3d.SelectionFrustum(tc.cam, tc.x0, tc.y0, tc.x1, tc.y1, tc.vw, tc.vh); ok {
			t.Fatalf("%s: expected ok=false", tc.name)
		}
	}

	// Partially off-screen rect clamps cleanly and still returns ok=true.
	if _, ok := scene3d.SelectionFrustum(cam, -50, -50, 400, 300, viewW, viewH); !ok {
		t.Fatal("partially off-screen rect unexpectedly rejected")
	}

	// SelectBoxInto zero-allocation steady state.
	sc := scene3d.NewScene()
	addBoxNode(sc, "a", math3d.Vec3{X: 0, Y: 0, Z: -10}, 0.5, scene3d.LayerDefault)
	sc.UpdateTransforms()
	sc.SyncBVH()

	buf := make([]*scene3d.Node, 0, 16)
	buf = sc.SelectBoxInto(cam, 100, 100, 700, 500, viewW, viewH, scene3d.SelectBoxEnclose, scene3d.LayerDefault, buf[:0])
	if len(buf) != 1 {
		t.Fatalf("SelectBoxInto count = %d, want 1", len(buf))
	}
	allocs := testing.AllocsPerRun(20, func() {
		buf = sc.SelectBoxInto(cam, 100, 100, 700, 500, viewW, viewH, scene3d.SelectBoxEnclose, scene3d.LayerDefault, buf[:0])
	})
	if allocs != 0 {
		t.Fatalf("SelectBoxInto allocated %v times per call, want 0", allocs)
	}
}
