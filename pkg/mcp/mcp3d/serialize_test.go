package mcp3d_test

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// serializeScene builds a scene with duplicate, empty and colliding sibling names plus a socket attachment, the cases the path rules disambiguate.
func serializeScene(t *testing.T) (*scene3d.Scene, *scene3d.Node) {
	t.Helper()
	sc := scene3d.NewScene()
	hero := scene3d.NewNode("hero")
	hero.SetPosition(math3d.Vec3{Y: 1})
	hero.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
	hero.AddTag("player")
	for _, n := range []*scene3d.Node{hero, scene3d.NewNode("box"), scene3d.NewNode("box"), scene3d.NewNode("box#1"), scene3d.NewNode(""), scene3d.NewNode("")} {
		if err := sc.Root().AddChild(n); err != nil {
			t.Fatal(err)
		}
	}
	hero.DefineSocket("hand_r", math3d.Transform{Pos: math3d.Vec3{X: 0.4}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	if err := hero.Attach("hand_r", scene3d.NewNode("sword")); err != nil {
		t.Fatal(err)
	}
	return sc, hero
}

func serializeCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1, Z: 6}, math3d.DegToRad(50), 16.0/9.0, 0.1, 50)
	cam.LookAt(math3d.Vec3{Y: 1}, math3d.Vec3Up())
	return cam
}

func TestNodesPathsAndHierarchy(t *testing.T) {
	sc, hero := serializeScene(t)
	nodes := mcp3d.Nodes(sc, nil)

	var paths []string
	for _, n := range nodes {
		paths = append(paths, n.Path)
	}
	want := []string{"root", "root/hero", "root/hero/hand_r", "root/hero/hand_r/sword", "root/box#1", "root/box#2", "root/box#1#2", "root/node#1", "root/node#2"}
	if !slices.Equal(paths, want) {
		t.Fatalf("Nodes paths = %q, want %q", paths, want)
	}

	pathByNode := mcp3d.NodePaths(sc)
	if len(pathByNode) != len(nodes) {
		t.Fatalf("NodePaths has %d entries, Nodes has %d", len(pathByNode), len(nodes))
	}
	if got := pathByNode[hero]; got != "root/hero" {
		t.Fatalf("NodePaths[hero] = %q, want root/hero", got)
	}

	h, err := mcp3d.Find(nodes, "root/hero")
	if err != nil {
		t.Fatal(err)
	}
	if h.Parent != "root" || !slices.Equal(h.Tags, []string{"player"}) || !h.HasBounds || h.Position.Y != 1 {
		t.Fatalf("hero = %+v", h)
	}
	if len(h.Sockets) != 1 || h.Sockets[0].Path != "root/hero/hand_r" || !slices.Equal(h.Sockets[0].Attached, []string{"root/hero/hand_r/sword"}) {
		t.Fatalf("hero sockets = %+v", h.Sockets)
	}

	direct := mcp3d.NodeFromScene3D(hero, pathByNode, nil)
	if direct.Path != h.Path || direct.Parent != h.Parent || !slices.Equal(direct.Children, h.Children) || direct.World == nil || *direct.World != *h.World {
		t.Fatalf("NodeFromScene3D = %+v, Nodes entry = %+v", direct, h)
	}

	if mcp3d.Nodes(nil, nil) != nil || mcp3d.NodePaths(nil) != nil {
		t.Fatal("nil scene must yield nil")
	}
}

func TestCameraFromScene3D(t *testing.T) {
	got, err := mcp3d.CameraFromScene3D(serializeCamera())
	if err != nil {
		t.Fatal(err)
	}
	if got.Projection != "perspective" || !(math.Abs(float64(got.FOV-50)) <= 1e-3) || got.Near != 0.1 || got.Far != 50 || len(got.Frustum) != 6 || got.Frustum[4].Name != "near" {
		t.Fatalf("camera = %+v", got)
	}
	if !(got.Forward.Z < 0) {
		t.Fatalf("camera looking at -Z has forward %+v", got.Forward)
	}

	degenerate := scene3d.NewPerspectiveCamera(math3d.Vec3{}, float32(math.NaN()), 0, -1, -2)
	safe, err := mcp3d.CameraFromScene3D(degenerate)
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(float64(safe.FOV-60)) <= 1e-3) || safe.Aspect != 1 || safe.Near != 0.1 || !(safe.Far > safe.Near) {
		t.Fatalf("degenerate camera = %+v, want defaults", safe)
	}

	if _, err := mcp3d.CameraFromScene3D(nil); err == nil {
		t.Fatal("nil camera: want error")
	}
	bad := serializeCamera()
	bad.Pos.X = float32(math.Inf(1))
	if _, err := mcp3d.CameraFromScene3D(bad); err == nil {
		t.Fatal("non-finite position: want error")
	}

	// Lens shift is serialized, round-trips through JSON, and non-finite shifts sanitize to 0.
	shifted := serializeCamera()
	shifted.Projection.ShiftX = -0.15
	shifted.Projection.ShiftY = 0.25
	gotShifted, err := mcp3d.CameraFromScene3D(shifted)
	if err != nil {
		t.Fatal(err)
	}
	if gotShifted.ShiftX != -0.15 || gotShifted.ShiftY != 0.25 {
		t.Fatalf("shifted camera = (%v, %v), want (-0.15, 0.25)", gotShifted.ShiftX, gotShifted.ShiftY)
	}
	raw, err := json.Marshal(gotShifted)
	if err != nil {
		t.Fatal(err)
	}
	var decoded mcp3d.Camera
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ShiftX != -0.15 || decoded.ShiftY != 0.25 {
		t.Fatalf("JSON round-trip shift = (%v, %v), want (-0.15, 0.25)", decoded.ShiftX, decoded.ShiftY)
	}

	nanShift := serializeCamera()
	nanShift.Projection.ShiftX = float32(math.NaN())
	nanShift.Projection.ShiftY = float32(math.Inf(1))
	safeShift, err := mcp3d.CameraFromScene3D(nanShift)
	if err != nil {
		t.Fatal(err)
	}
	if safeShift.ShiftX != 0 || safeShift.ShiftY != 0 {
		t.Fatalf("non-finite shift sanitized to (%v, %v), want (0, 0)", safeShift.ShiftX, safeShift.ShiftY)
	}
}
