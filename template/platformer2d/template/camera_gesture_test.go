package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

// TestTwoFingerGesturesDriveTheCamera checks that scripted touches move the level camera through
// tilemap.Camera.ApplyPinchPan the way a player's pinch and two-finger drag do: the world point
// under the fingers stays under them as they zoom and move.
func TestTwoFingerGesturesDriveTheCamera(t *testing.T) {
	run, err := newWorld(mustLoadData(), 320, 180)
	if err != nil {
		t.Fatal(err)
	}
	cam := &run.camera
	cam.X, cam.Y, cam.Zoom = 40, 30, 2

	touches := func(phase core.TouchPhase, x1, y1, x2, y2 core.Points) core.TouchEvent {
		return core.TouchEvent{Phase: phase, Touches: []core.Touch{
			{ID: 1, Position: core.Point{X: x1, Y: y1}, Changed: true},
			{ID: 2, Position: core.Point{X: x2, Y: y2}, Changed: true},
		}}
	}
	midpoint := core.Point{X: 120, Y: 70}
	near := func(a, b core.Point) bool {
		return math.Abs(float64(a.X-b.X)) <= 0.01 && math.Abs(float64(a.Y-b.Y)) <= 0.01
	}

	g := input.NewGestureRecognizer(nil)
	g.OnTouch(touches(core.TouchStart, 60, 70, 180, 70))
	g.Update(time.Second / 60)
	if !cam.ApplyPinchPan(g) {
		t.Fatal("ApplyPinchPan reported no two-finger gesture on the touch-down step")
	}

	before := cam.ViewToWorld(midpoint)
	// Spreading the fingers from 120 to 180 points apart zooms by 1.5 about their midpoint.
	g.OnTouch(touches(core.TouchMove, 30, 70, 210, 70))
	g.Update(time.Second / 60)
	cam.ApplyPinchPan(g)
	if cam.Zoom != 3 {
		t.Fatalf("Zoom = %v, want 3", cam.Zoom)
	}
	if got := cam.ViewToWorld(midpoint); !near(before, got) {
		t.Fatalf("world point under the midpoint moved from %#v to %#v", before, got)
	}

	// Dragging both fingers right and down by the same amount keeps their world point under them.
	g.OnTouch(touches(core.TouchMove, 46, 78, 226, 78))
	g.Update(time.Second / 60)
	anchor := cam.ViewToWorld(midpoint)
	cam.ApplyPinchPan(g)
	after := cam.ViewToWorld(core.Point{X: midpoint.X + 16, Y: midpoint.Y + 8})
	if !near(anchor, after) {
		t.Fatalf("world point under the dragging fingers moved from %#v to %#v", anchor, after)
	}
}
