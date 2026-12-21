// Package tactical3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package tactical3d provides a 3D Environment Query System (Query) and multi-floor 3D
// NavMesh polygon-graph influence maps (NavInfluenceMap) over math3d.Vec3 and pathfind3d.
//
// Query evaluates 3D candidate positions from cover points, concentric rings, navmesh-projected
// grids, and static or tiled 3D navigation meshes using ordered filter/score tests (distance,
// elevation, dot product, 3D line of sight compatible with perception3d.LineOfSight, 3D navmesh
// path distance with NavFilter, 3D influence sampling, cover height, and custom tests), exclusive
// 3D PointReservations, and budgeted single-step or multi-step time-sliced evaluation via
// ai.QueryBudget.
//
// NavInfluenceMap stores scalar influence values on the walkable polygon graph of a
// pathfind3d.NavMesh or pathfind3d.TiledNavMesh so tracked emitters, portal-graph diffusion,
// weighted combinations, and reachability extremum queries propagate smoothly along ramps and
// stairs without leaking vertically through stacked floors or ceilings.
package tactical3d
