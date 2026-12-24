package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestCrowdRoomRunsDrawsAndTogglesObstacle(t *testing.T) {
	var c *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		c, node = NewView(cx)
		return node
	}, nsgotest.Size(VirtualWidth, VirtualHeight))

	app.Advance(2 * time.Second)
	if c.Loop.Steps() == 0 {
		t.Fatal("expected simulation steps to advance")
	}
	if ov := c.Scene.MaxOverlap(); !(ov <= 0.10*AgentRadius) {
		t.Fatalf("MaxOverlap = %.4f > %.4f", ov, 0.10*AgentRadius)
	}
	for i, u := range c.Scene.Units {
		if _, ok := c.Scene.Mesh.FindPolygon(u.agent.Pos()); !ok {
			t.Fatalf("unit %d left tiled navmesh at %v", i, u.agent.Pos())
		}
	}
	if !strings.Contains(app.Find("hud-status").Text, "agents:64") {
		t.Fatalf("hud-status = %q, want agents:64", app.Find("hud-status").Text)
	}
	if len(app.Find("crowdroom-canvas").Drawing.Ops) < 64 {
		t.Fatalf("expected draw ops for room and 64 agents, got %d", len(app.Find("crowdroom-canvas").Drawing.Ops))
	}

	app.Post(func() { c.Scene.ToggleObstacle() })
	app.Settle()
	app.Advance(time.Second)
	if !c.Scene.Obstacle {
		t.Fatal("expected dynamic obstacle to be enabled")
	}
	if ov := c.Scene.MaxOverlap(); !(ov <= 0.10*AgentRadius) {
		t.Fatalf("MaxOverlap with dynamic obstacle = %.4f > %.4f", ov, 0.10*AgentRadius)
	}
}
