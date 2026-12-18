package mcp3d_test

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d"
)

// scene is a tiny in-memory Provider: a ground plane and a player standing on it.
type scene struct{ nodes []mcp3d.Node }

func (s scene) Nodes() []mcp3d.Node { return s.nodes }

func (scene) Camera() mcp3d.Camera {
	return mcp3d.Camera{Position: mcp3d.Vec3{Y: 2, Z: -5}, Forward: mcp3d.Vec3{Z: 1}, Projection: "perspective", FOV: 60}
}

// Raycast hits the ground for any ray pointing down and misses otherwise.
func (scene) Raycast(origin, direction mcp3d.Vec3) (mcp3d.Hit, bool) {
	if direction.Y >= 0 {
		return mcp3d.Hit{}, false
	}
	return mcp3d.Hit{NodePath: "world/ground", Point: mcp3d.Vec3{X: origin.X, Z: origin.Z}, Normal: mcp3d.Vec3{Y: 1}, Distance: origin.Y}, true
}

// ExampleFind inspects an in-memory scene through the Provider contract.
func ExampleFind() {
	var p mcp3d.Provider = scene{nodes: []mcp3d.Node{
		{Path: "world/ground", Kind: "mesh", Model: "models/ground.glb"},
		{Path: "world/player", Kind: "mesh", Name: "Player", Position: mcp3d.Vec3{Y: 1}},
	}}

	player, err := mcp3d.Find(p.Nodes(), "world/player")
	fmt.Println(player.Name, player.Position.Y, err)
	_, err = mcp3d.Find(p.Nodes(), "world/enemy")
	fmt.Println(errors.Is(err, mcp3d.ErrNotFound))

	cam := p.Camera()
	fmt.Println(cam.Projection, cam.FOV)

	hit, ok := p.Raycast(mcp3d.Vec3{Y: 3}, mcp3d.Vec3{Y: -1})
	fmt.Println(ok, hit.NodePath, hit.Distance)
	_, ok = p.Raycast(mcp3d.Vec3{Y: 3}, mcp3d.Vec3{Y: 1})
	fmt.Println(ok)
	// Output:
	// Player 1 <nil>
	// true
	// perspective 60
	// true world/ground 3
	// false
}
