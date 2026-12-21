package sceneformat

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// GridMapResolver may optionally be implemented by an AssetResolver (such as *scenemodel.Assets) to load the grid map files objects name in ObjectDoc.GridMap when they set ObjectDoc.GridMapColliders. If the resolver instead implements FileResolver, BuildPhysics and BuildPhysics3D parse those files with world3d.ParseGridMapWith.
type GridMapResolver interface {
	GridMap(path string) (*world3d.GridMapDoc, error)
}

// GridMapMeshLibrary builds the world3d.MeshLibrary of a grid map's glTF mesh library from its loaded document, with the tiles world3d.LoadMeshLibraryFromGLTF reads from the file's bytes (see world3d.NewMeshLibraryFromNodes). Package scenemodel draws grid maps with it and BuildPhysics builds their colliders with it, so both see the same tiles. A nil doc gives an empty library.
func GridMapMeshLibrary(doc *gltf.Document) *world3d.MeshLibrary {
	if doc == nil {
		return world3d.NewMeshLibrary()
	}
	meshes := make([]world3d.MeshLibraryMesh, len(doc.Meshes))
	for mi := range doc.Meshes {
		mesh := &doc.Meshes[mi]
		m := world3d.MeshLibraryMesh{Name: mesh.Name, Bounds: math3d.AABBEmpty()}
		hasMat := false
		for pi := range mesh.Primitives {
			prim := &mesh.Primitives[pi]
			if !hasMat && prim.Material >= 0 {
				m.MaterialID = uint32(prim.Material)
				hasMat = true
			}
			if !prim.Bounds.Empty() {
				m.Bounds = m.Bounds.Union(prim.Bounds)
				continue
			}
			for _, p := range prim.Positions {
				m.Bounds = m.Bounds.ExpandPoint(p)
			}
		}
		meshes[mi] = m
	}
	nodes := make([]world3d.MeshLibraryNode, len(doc.Nodes))
	for i := range doc.Nodes {
		n := &doc.Nodes[i]
		local := n.LocalMatrix
		if !n.MatrixNotTRS {
			local = n.Transform().ToMat4()
		}
		nodes[i] = world3d.MeshLibraryNode{Name: n.Name, Mesh: n.Mesh, Children: n.Children, Local: local}
	}
	return world3d.NewMeshLibraryFromNodes(nodes, meshes)
}

// physicsGridMap is a grid map file loaded for its colliders: the runtime grid map and the glTF mesh library document its tiles draw from, nil when the file names no mesh library.
type physicsGridMap struct {
	grid    *world3d.GridMap
	library *gltf.Document
}

// gridMap loads the grid map file p and its mesh library once and returns them.
func (c *physics3DAssetCache) gridMap(p string) (*physicsGridMap, error) {
	if c == nil || c.resolver == nil {
		return nil, fmt.Errorf("gridMap %q requires a GridMapResolver or FileResolver", p)
	}
	if gm, ok := c.gridMaps[p]; ok {
		return gm, nil
	}
	var doc *world3d.GridMapDoc
	var err error
	if gr, ok := c.resolver.(GridMapResolver); ok {
		doc, err = gr.GridMap(p)
	} else if fr, ok := c.resolver.(FileResolver); ok {
		var data []byte
		if data, err = fr.ReadFile(p); err == nil {
			doc, err = world3d.ParseGridMapWith(data, p)
		}
	} else {
		return nil, fmt.Errorf("gridMap %q requires a GridMapResolver or FileResolver", p)
	}
	if err != nil {
		return nil, fmt.Errorf("load gridMap %q: %w", p, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("resolver returned nil gridMap for %q", p)
	}
	out := &physicsGridMap{}
	var lib *world3d.MeshLibrary
	if doc.MeshLibrary != "" {
		if out.library, err = c.model(doc.MeshLibrary); err != nil {
			return nil, fmt.Errorf("gridMap %q: %w", p, err)
		}
		lib = GridMapMeshLibrary(out.library)
	}
	if out.grid, err = doc.Build(lib); err != nil {
		return nil, fmt.Errorf("gridMap %q: %w", p, err)
	}
	if c.gridMaps == nil {
		c.gridMaps = make(map[string]*physicsGridMap)
	}
	c.gridMaps[p] = out
	return out, nil
}

// buildGridMapColliders3D adds the static colliders o.GridMapColliders asks for to col's world, placed with world, the object's world transform.
func buildGridMapColliders3D(col *physics3DCollector, o *ObjectDoc, world math3d.Transform) error {
	if o.GridMap == "" || o.GridMapColliders == "" {
		return nil
	}
	gm, err := col.assetCache.gridMap(o.GridMap)
	if err != nil {
		return fmt.Errorf("sceneformat: object %q gridMapColliders: %w", o.ID, err)
	}
	switch o.GridMapColliders {
	case GridMapCollidersBoxes:
		bodies := gm.grid.BuildStaticBodies(world3d.GridColliderOptions{Tag: o.ID})
		sx, sy, sz := absScale3D(world.Scale)
		rot := physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}
		for _, b := range bodies {
			// A box placed by a rotation and a scale stays a box: its center moves with the object and its half extents scale with the object's axes.
			center := world.TransformPoint(math3d.Vec3{X: b.Pos.X, Y: b.Pos.Y, Z: b.Pos.Z})
			half := b.Shape.Box.HalfExtents
			b.Shape = physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: half.X * sx, Y: half.Y * sy, Z: half.Z * sz}})
			b.Pos = physics3d.Vec3{X: center.X, Y: center.Y, Z: center.Z}
			b.Rot = rot
			stored := col.world.AddBody(b)
			if col.gridMapBodies != nil {
				col.gridMapBodies[o.ID] = append(col.gridMapBodies[o.ID], stored)
			}
			if col.onBody != nil {
				col.onBody("static", stored, false, "")
			}
		}
	case GridMapCollidersMesh:
		if gm.grid.Count() == 0 {
			return nil
		}
		verts, indices := gridMapTriangles(gm, world.ToMat4())
		tm := physics3d.NewTriMeshCollider(verts, indices)
		if len(tm.Triangles) == 0 {
			return fmt.Errorf("sceneformat: object %q gridMapColliders mesh: the tiles of gridMap %q have no triangle geometry", o.ID, o.GridMap)
		}
		tm.Tag = o.ID
		col.triMeshes[o.ID] = col.world.AddTriMesh(tm)
	}
	return nil
}

// gridMapTriangles returns the triangles of every mesh the cells of gm draw, placed by xform times each cell's transform (and each tile part's), in (Y, Z, X) cell order.
func gridMapTriangles(gm *physicsGridMap, xform math3d.Mat4) ([]physics3d.Vec3, []uint32) {
	if gm.library == nil {
		return nil, nil
	}
	type placed struct {
		at   world3d.GridCoord
		cell world3d.GridCell
	}
	cells := make([]placed, 0, gm.grid.Count())
	gm.grid.EachCell(func(c world3d.GridCoord, cell world3d.GridCell) bool {
		cells = append(cells, placed{at: c, cell: cell})
		return true
	})
	slices.SortFunc(cells, func(a, b placed) int {
		return cmp.Or(cmp.Compare(a.at.Y, b.at.Y), cmp.Compare(a.at.Z, b.at.Z), cmp.Compare(a.at.X, b.at.X))
	})
	var verts []math3d.Vec3
	var indices []uint32
	for _, pc := range cells {
		def, ok := gm.grid.Library.Get(pc.cell.TileID)
		if !ok {
			continue
		}
		cellM := xform.Mul(gm.grid.CellTransform(pc.at, pc.cell.Orientation))
		if len(def.Parts) == 0 {
			verts, indices = appendGLTFMeshTriangles(verts, indices, gm.library, int(def.MeshID), nil, cellM)
			continue
		}
		for _, part := range def.Parts {
			verts, indices = appendGLTFMeshTriangles(verts, indices, gm.library, int(part.MeshID), nil, cellM.Mul(part.Transform))
		}
	}
	out := make([]physics3d.Vec3, len(verts))
	for i, v := range verts {
		out[i] = physics3d.Vec3{X: v.X, Y: v.Y, Z: v.Z}
	}
	return out, indices
}
