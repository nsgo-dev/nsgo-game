package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestVisibleOnScreenNotifier3DEnterExitAndHysteresis(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	node := scene3d.NewNode("enemy")
	node.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})

	var enters, exits int
	n := &scene3d.VisibleOnScreenNotifier3D{
		Node:          node,
		Margin:        2,
		BeginDistance: 5,
		EndDistance:   20,
		OnEnter:       func() { enters++ },
		OnExit:        func() { exits++ },
	}

	// Distance 10 -> inside [5, 20] and in frustum -> enter.
	if !n.Update(cam) || !n.OnScreen() {
		t.Fatalf("expected on-screen at z=0 (dist=10)")
	}
	if enters != 1 || exits != 0 {
		t.Fatalf("enters=%d exits=%d, want 1/0", enters, exits)
	}

	// Move to z=-11 (dist=21): inside EndDistance+Margin (22), so hysteresis keeps it on-screen.
	node.SetPosition(math3d.Vec3{Z: -11})
	if !n.Update(cam) || enters != 1 || exits != 0 {
		t.Fatalf("expected hysteresis keep at dist=21: onScreen=%v enters=%d exits=%d", n.OnScreen(), enters, exits)
	}

	// Move to z=-13 (dist=23): beyond EndDistance+Margin (22) -> exit.
	node.SetPosition(math3d.Vec3{Z: -13})
	if n.Update(cam) || n.OnScreen() || enters != 1 || exits != 1 {
		t.Fatalf("expected exit at dist=23: onScreen=%v enters=%d exits=%d", n.OnScreen(), enters, exits)
	}

	// Move back to z=-11 (dist=21): still outside EndDistance (20) while off-screen -> stays off-screen.
	node.SetPosition(math3d.Vec3{Z: -11})
	if n.Update(cam) || enters != 1 || exits != 1 {
		t.Fatalf("expected stay off-screen at dist=21: onScreen=%v enters=%d exits=%d", n.OnScreen(), enters, exits)
	}

	// Move back to z=-9 (dist=19 <= 20) -> re-enter.
	node.SetPosition(math3d.Vec3{Z: -9})
	if !n.Update(cam) || enters != 2 || exits != 1 {
		t.Fatalf("expected re-enter at dist=19: onScreen=%v enters=%d exits=%d", n.OnScreen(), enters, exits)
	}

	// Hide node -> immediately exits.
	node.Visible = false
	if n.Update(cam) || enters != 2 || exits != 2 {
		t.Fatalf("expected exit when hidden: onScreen=%v enters=%d exits=%d", n.OnScreen(), enters, exits)
	}
}

func TestVisibleOnScreenNotifier3DMultiCameraAndGuards(t *testing.T) {
	camA := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	camA.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camB := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 50, Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	camB.LookAt(math3d.Vec3{X: 50}, math3d.Vec3Up())

	n := &scene3d.VisibleOnScreenNotifier3D{
		LocalBounds: math3d.AABB{Min: math3d.Vec3{X: 49.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 50.5, Y: 0.5, Z: 0.5}},
	}
	if n.Update(camA) {
		t.Fatal("expected off-screen for camA alone")
	}
	if !n.Update(camA, camB) {
		t.Fatal("expected on-screen when visible to camB")
	}

	// Guard NaN/Inf/inverted bounds.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		name  string
		begin float32
		end   float32
	}{
		{"nan-begin", nan, 10},
		{"inf-end", 0, inf},
		{"inverted", 20, 10},
	} {
		g := &scene3d.VisibleOnScreenNotifier3D{
			LocalBounds:   math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}},
			BeginDistance: tc.begin,
			EndDistance:   tc.end,
		}
		if g.Update(camA) {
			t.Errorf("%s: expected off-screen for invalid range", tc.name)
		}
	}

	// Guard NaN viewProj, NaN camPos, NaN bounds, and nil cameras.
	unitBox := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	nanMat := camA.ViewProj()
	nanMat[0] = nan
	gMat := &scene3d.VisibleOnScreenNotifier3D{LocalBounds: unitBox}
	if gMat.UpdateView(nanMat, camA.Pos) {
		t.Errorf("NaN viewProj must report off-screen")
	}
	if gMat.UpdateView(camA.ViewProj(), math3d.Vec3{X: nan}) {
		t.Errorf("NaN camPos must report off-screen")
	}
	nanBox := &scene3d.VisibleOnScreenNotifier3D{
		LocalBounds: math3d.AABB{Min: math3d.Vec3{X: nan}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}},
	}
	if nanBox.Update(camA) {
		t.Errorf("NaN LocalBounds must report off-screen")
	}
	if gMat.Update(nil, nil) {
		t.Errorf("nil cameras must report off-screen")
	}
}

func TestVisibleOnScreenNotifier3DReentrantAndZeroAllocs(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	node := scene3d.NewNode("reentrant")
	node.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})

	var enters, exits int
	var n *scene3d.VisibleOnScreenNotifier3D
	n = &scene3d.VisibleOnScreenNotifier3D{
		Node: node,
		OnEnter: func() {
			enters++
			// Re-entrant call while on-screen must not double-fire OnEnter.
			if !n.OnScreen() {
				t.Errorf("OnScreen() false inside OnEnter")
			}
			n.Update(cam)
		},
		OnExit: func() {
			exits++
			if n.OnScreen() {
				t.Errorf("OnScreen() true inside OnExit")
			}
			n.Update(cam)
		},
	}
	n.Update(cam)
	node.SetPosition(math3d.Vec3{Z: 50})
	n.Update(cam)
	if enters != 1 || exits != 1 {
		t.Fatalf("reentrant enters=%d exits=%d, want 1/1", enters, exits)
	}

	// Steady-state zero allocations.
	node.SetPosition(math3d.Vec3Zero())
	n.OnEnter = nil
	n.OnExit = nil
	vp := cam.ViewProj()
	pos := cam.Pos
	n.UpdateView(vp, pos)
	if allocs := testing.AllocsPerRun(50, func() {
		n.UpdateView(vp, pos)
	}); allocs != 0 {
		t.Errorf("UpdateView steady-state allocs = %v, want 0", allocs)
	}
}
