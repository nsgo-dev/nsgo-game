package navbake3d

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func (a AgentType) pathfind3dProfile() pathfind3d.AgentType {
	return pathfind3d.AgentType{
		Name:     a.Name,
		Radius:   a.Radius,
		Height:   a.Height,
		MaxSlope: a.MaxSlope,
		MaxClimb: a.MaxClimb,
	}
}

// NavMeshSet builds a runtime pathfind3d.NavMeshSet containing one static *pathfind3d.NavMesh per baked agent type in f.Meshes, preserving all baked off-mesh links. The set's Filter is f.NavFilter, so its paths and the agents it creates follow f's area costs.
func (f *File) NavMeshSet() *pathfind3d.NavMeshSet {
	set := pathfind3d.NewNavMeshSet()
	if f == nil {
		return set
	}
	set.SetFilter(f.NavFilter())
	for i := range f.Meshes {
		m := &f.Meshes[i]
		set.AddStatic(m.Agent.pathfind3dProfile(), m.NavMesh())
	}
	return set
}

// TiledNavMeshSet builds a runtime pathfind3d.NavMeshSet containing one *pathfind3d.TiledNavMesh (partitioned at tileSize) per baked agent type in f.Meshes, preserving all baked off-mesh links. The set's Filter is f.NavFilter, as in NavMeshSet.
func (f *File) TiledNavMeshSet(tileSize float32) *pathfind3d.NavMeshSet {
	set := pathfind3d.NewNavMeshSet()
	if f == nil {
		return set
	}
	set.SetFilter(f.NavFilter())
	for i := range f.Meshes {
		m := &f.Meshes[i]
		set.AddTiled(m.Agent.pathfind3dProfile(), m.TiledNavMesh(tileSize))
	}
	return set
}

// RebakeNavMeshSet rebakes each tile in coords from g for every tiled agent profile registered in
// set using that profile's physical dimensions and installs the updated tiles in sync.
func RebakeNavMeshSet(set *pathfind3d.NavMeshSet, g *Geometry, settings Settings, coords ...world3d.ChunkCoord) error {
	if set == nil || len(coords) == 0 {
		return nil
	}
	return set.RebakeTiles(coords, func(p pathfind3d.AgentType, coord world3d.ChunkCoord, _ math3d.AABB) (*pathfind3d.NavTile, error) {
		tm, ok := set.Tiled(p.Name)
		if !ok {
			return nil, nil
		}
		agent := AgentType{
			Name:     p.Name,
			Radius:   p.Radius,
			Height:   p.Height,
			MaxSlope: p.MaxSlope,
			MaxClimb: p.MaxClimb,
		}
		return BakeTile(g, settings, agent, coord, tm.TileSize(), tm.Origin())
	})
}
