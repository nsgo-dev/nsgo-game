package scenemodel

import (
	"fmt"
	"image"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// TerrainAttachmentKey is the scene3d.Node attachment under which Build stores
// the *Terrain of each node that draws terrain geometry, so code holding a node
// (such as an editor's picking or live terrain brush sync) can retrieve it with
// scene3d.AttachmentAs.
const TerrainAttachmentKey = "scenemodel.terrain"

// MaxFoliageInteractors is the maximum number of active world-space actor
// spheres or capsules evaluated per foliage vertex in the GPU foliage shader.
const MaxFoliageInteractors = 8

// FoliageWind configures global runtime wind animation for instanced terrain
// foliage rendered by [Renderer]. When Override is false, Time advances
// authored per-layer world3d.FoliageWind settings and non-zero fields act as
// fallbacks for layers that left them unset. When Override is true, the global
// wind parameters replace authored per-layer wind values.
type FoliageWind struct {
	// Time is the simulation clock in seconds driving wind sway and travelling gusts.
	Time float32
	// Direction is the horizontal XZ wind direction vector; a zero vector falls back to the layer's direction (or (1, 0)).
	Direction math3d.Vec2
	// Speed is the angular sway oscillation rate in radians per second (non-negative).
	Speed float32
	// Strength is the horizontal sway displacement amplitude in world units (non-negative).
	Strength float32
	// GustFrequency is the temporal rate of travelling gust waves in radians per second (non-negative).
	GustFrequency float32
	// GustScale is the spatial frequency of travelling gust waves in radians per world unit (non-negative).
	GustScale float32
	// GustStrength is the additional horizontal sway amplitude from travelling gust peaks in world units (non-negative).
	GustStrength float32
	// Override replaces authored per-layer wind parameters with this global configuration.
	Override bool
}

// FoliageInteractor describes a world-space actor sphere or capsule (such as a
// character, vehicle, or shockwave) that radially bends and tramples nearby
// terrain foliage in the GPU vertex shader.
type FoliageInteractor struct {
	// Position is the sphere center (or capsule segment start point) in world space.
	Position math3d.Vec3
	// EndPosition is the capsule segment end point in world space when Capsule is true; ignored for spheres.
	EndPosition math3d.Vec3
	// Capsule selects capsule bending along the segment [Position, EndPosition] instead of a sphere at Position.
	Capsule bool
	// Radius is the radial influence distance in world units (non-negative), added to each layer's InteractiveBend.Radius.
	Radius float32
	// Strength scales the radial bend displacement (non-negative; 0 disables the interactor).
	Strength float32
}

// FoliagePart is one mesh/material part of a TerrainFoliage layer with its
// model-local transform baked relative to the foliage instance origin.
type FoliagePart struct {
	Part
	// LocalMatrix transforms vertices from the glTF node's local space into the foliage instance's local space.
	LocalMatrix math3d.Mat4
}

// TerrainFoliage holds one scattered foliage layer on a Terrain, pairing its
// world3d.FoliageField with the mesh parts instanced by Renderer.
type TerrainFoliage struct {
	// Name is the foliage layer's name from TerrainDoc.Foliage.
	Name string
	// Doc is the source foliage layer declaration.
	Doc world3d.FoliageLayerDoc
	// Field holds the deterministically scattered instances across the terrain heightmap.
	Field *world3d.FoliageField
	// Parts are the mesh and material parts drawn for every visible instance.
	Parts []FoliagePart
	// Quality overrides the foliage culling quality profile; the zero value uses world3d.DefaultQualityProfile(world3d.QualityHigh).
	Quality world3d.QualityProfile
	// ImpostorAtlas is an optional baked octahedral impostor atlas drawn in a single
	// instanced draw call for distant instances beyond the full-3D foliage distance.
	// Call [TerrainFoliage.BakeImpostor] to generate one from Parts, or assign a pre-baked atlas.
	ImpostorAtlas *render3d.ImpostorAtlas
	// ImpostorUpload optionally configures GPU upload parameters (alpha cutoff, parallax) for ImpostorAtlas.
	ImpostorUpload render3d.ImpostorAtlasUpload
	// defaultRadius is the mesh bounding radius at scale 1 used when Doc.BoundingRadius <= 0.
	defaultRadius float32
}

// Terrain is a built 3D terrain object in a Built scene: its scene3d node,
// parsed TerrainDoc, runtime Heightmap, chunked TerrainLOD, validated
// TerrainMaterial, and any scattered foliage layers.
type Terrain struct {
	// Node is the scene3d node the terrain is attached to; its LocalBounds hold the heightmap bounds.
	Node *scene3d.Node
	// Object is the ID of the scene object that declared ObjectDoc.Terrain.
	Object string
	// Rays is how the terrain and its foliage take part in a path-traced image.
	Rays RayFlags
	// Path is the project-relative *.terrain.yaml path from ObjectDoc.Terrain.
	Path string
	// Doc is the parsed terrain definition.
	Doc *world3d.TerrainDoc
	// Heightmap is the runtime heightmap shared with LOD, foliage, and heightfield colliders.
	Heightmap *world3d.Heightmap
	// LOD partitions Heightmap into crack-free stitched, distance-selected chunks.
	LOD *world3d.TerrainLOD
	// Material is the validated splat-blended PBR terrain material.
	Material render3d.TerrainMaterial
	// Foliage holds the scattered foliage layers declared in Doc.Foliage.
	Foliage []*TerrainFoliage
	// Collider optionally references the runtime physics heightfield collider for
	// this terrain so SetHole, InvalidateWorldRect, and InvalidateAll keep visual
	// LOD chunks and physics collision synchronized in place.
	Collider *physics3d.HeightfieldCollider

	// Revision counters observed by Renderer to upload modified splats or uniforms in place.
	splatRev   uint64
	uniformRev uint64
}

// InvalidateAll recomputes every terrain chunk's bounds and marks all cached
// chunk meshes for rebuild on the next Renderer.Prepare / PrepareScene call,
// refreshing Node.LocalBounds from Heightmap and syncing any attached Collider
// in place.
func (t *Terrain) InvalidateAll() {
	if t == nil {
		return
	}
	if t.LOD != nil {
		t.LOD.InvalidateAll()
	}
	if t.Node != nil && t.Heightmap != nil {
		t.Node.SetLocalBounds(t.Heightmap.Bounds())
	}
	if t.Collider != nil && t.Heightmap != nil && t.Heightmap.Cols >= 2 && t.Heightmap.Rows >= 2 {
		t.Heightmap.SyncColliderRegion(t.Collider, 0, 0, t.Heightmap.Cols-1, t.Heightmap.Rows-1)
	}
}

// SetHole marks or clears carved terrain hole cell (col, row) on Heightmap and
// invalidates the affected visual LOD chunks (including adjacent border chunks)
// and any attached Collider in place.
func (t *Terrain) SetHole(col, row int, hole bool) {
	if t == nil || t.Heightmap == nil {
		return
	}
	hm := t.Heightmap
	if hm.Cols < 2 || hm.Rows < 2 || hm.CellSize <= 0 || col < 0 || col >= hm.Cols-1 || row < 0 || row >= hm.Rows-1 {
		return
	}
	hm.SetHole(col, row, hole)
	minX := hm.Origin.X + float32(col)*hm.CellSize
	maxX := hm.Origin.X + float32(col+1)*hm.CellSize
	minZ := hm.Origin.Z + float32(row)*hm.CellSize
	maxZ := hm.Origin.Z + float32(row+1)*hm.CellSize
	t.InvalidateWorldRect(minX, minZ, maxX, maxZ)
}

// InvalidateWorldRect recomputes bounds and marks cached chunk meshes for rebuild
// for every chunk whose grid footprint (including a 1-cell border for shared vertex
// normals and border-hole stitching) overlaps the heightmap-local XZ rectangle
// [minX, maxX] x [minZ, maxZ], and syncs any attached Collider region in place.
func (t *Terrain) InvalidateWorldRect(minX, minZ, maxX, maxZ float32) {
	if t == nil || t.Heightmap == nil {
		return
	}
	if t.LOD == nil {
		if t.Node != nil {
			t.Node.SetLocalBounds(t.Heightmap.Bounds())
		}
		if t.Collider != nil && t.Heightmap.Cols >= 2 && t.Heightmap.Rows >= 2 {
			hm := t.Heightmap
			if !isFinite32(minX) || !isFinite32(minZ) || !isFinite32(maxX) || !isFinite32(maxZ) || hm.CellSize <= 0 {
				hm.SyncColliderRegion(t.Collider, 0, 0, hm.Cols-1, hm.Rows-1)
				return
			}
			if minX > maxX {
				minX, maxX = maxX, minX
			}
			if minZ > maxZ {
				minZ, maxZ = maxZ, minZ
			}
			c0 := max(0, int(math.Floor(float64((minX-hm.Origin.X)/hm.CellSize)))-1)
			c1 := min(hm.Cols-1, int(math.Ceil(float64((maxX-hm.Origin.X)/hm.CellSize)))+1)
			r0 := max(0, int(math.Floor(float64((minZ-hm.Origin.Z)/hm.CellSize)))-1)
			r1 := min(hm.Rows-1, int(math.Ceil(float64((maxZ-hm.Origin.Z)/hm.CellSize)))+1)
			if c0 <= c1 && r0 <= r1 {
				hm.SyncColliderRegion(t.Collider, c0, r0, c1, r1)
			}
		}
		return
	}
	hm := t.Heightmap
	if hm.Cols < 2 || hm.Rows < 2 || hm.CellSize <= 0 {
		t.InvalidateAll()
		return
	}
	if !isFinite32(minX) || !isFinite32(minZ) || !isFinite32(maxX) || !isFinite32(maxZ) {
		t.InvalidateAll()
		return
	}
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	if minZ > maxZ {
		minZ, maxZ = maxZ, minZ
	}
	chunkCells := t.LOD.ChunkCells()
	chunkWorld := t.LOD.ChunkWorldSize()
	gridCols, gridRows := t.LOD.GridSize()
	if chunkCells <= 0 || chunkWorld <= 0 || gridCols <= 0 || gridRows <= 0 {
		t.InvalidateAll()
		return
	}

	c0 := max(0, int(math.Floor(float64((minX-hm.Origin.X)/hm.CellSize)))-1)
	c1 := min(hm.Cols-1, int(math.Ceil(float64((maxX-hm.Origin.X)/hm.CellSize)))+1)
	r0 := max(0, int(math.Floor(float64((minZ-hm.Origin.Z)/hm.CellSize)))-1)
	r1 := min(hm.Rows-1, int(math.Ceil(float64((maxZ-hm.Origin.Z)/hm.CellSize)))+1)

	if c0 <= c1 && r0 <= r1 {
		baseX := int32(math.Floor(float64(hm.Origin.X) / chunkWorld))
		baseZ := int32(math.Floor(float64(hm.Origin.Z) / chunkWorld))
		cx0 := max(0, min(c0/chunkCells, gridCols-1))
		if c0 > 0 && c0%chunkCells == 0 && cx0 > 0 {
			cx0--
		}
		cx1 := max(0, min(c1/chunkCells, gridCols-1))
		cz0 := max(0, min(r0/chunkCells, gridRows-1))
		if r0 > 0 && r0%chunkCells == 0 && cz0 > 0 {
			cz0--
		}
		cz1 := max(0, min(r1/chunkCells, gridRows-1))
		for cz := cz0; cz <= cz1; cz++ {
			for cx := cx0; cx <= cx1; cx++ {
				t.LOD.InvalidateChunk(world3d.ChunkCoord{
					X: baseX + int32(cx),
					Z: baseZ + int32(cz),
				})
			}
		}
		if t.Collider != nil {
			hm.SyncColliderRegion(t.Collider, c0, r0, c1, r1)
		}
	}
	if t.Node != nil {
		t.Node.SetLocalBounds(hm.Bounds())
	}
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// SetSplatMaps replaces t.Material's RGBA splat map images in place and marks
// them for GPU upload on the next Renderer.Prepare / PrepareScene call without
// recreating the renderer or rebuilding the scene.
func (t *Terrain) SetSplatMaps(splat0, splat1 image.Image) {
	if t == nil {
		return
	}
	if splat0 != nil {
		t.Material.SplatMap0 = splat0
	}
	if splat1 != nil {
		t.Material.SplatMap1 = splat1
	}
	t.splatRev++
}

// MarkMaterialDirty marks t.Material's scalar uniform parameters (height blend
// contrast, triplanar settings, layer factors/UV scales) for GPU upload on the
// next Renderer.Prepare / PrepareScene call.
func (t *Terrain) MarkMaterialDirty() {
	if t == nil {
		return
	}
	t.uniformRev++
}

// RebuildFoliage re-scatters every foliage layer on t from t.Heightmap (for
// example after editing heights or foliage density maps in place).
func (t *Terrain) RebuildFoliage() error {
	if t == nil || t.Heightmap == nil || len(t.Foliage) == 0 {
		return nil
	}
	for _, fl := range t.Foliage {
		if fl == nil {
			continue
		}
		var opts world3d.FoliageBuildOptions
		if t.Heightmap.FoliageDensity != nil {
			if dm := t.Heightmap.FoliageDensity[fl.Name]; dm != nil {
				attached := dm
				opts.LoadDensityMap = func(string) (*world3d.DensityMap, error) { return attached, nil }
			}
		}
		layer, err := fl.Doc.ToLayer(opts)
		if err != nil {
			return fmt.Errorf("scenemodel: terrain %q foliage %q: %w", t.Object, fl.Name, err)
		}
		if layer.DensityMap == nil && t.Heightmap.FoliageDensity != nil {
			layer.DensityMap = t.Heightmap.FoliageDensity[fl.Name]
		}
		if layer.BoundingRadius <= 0 && fl.defaultRadius > 0 {
			layer.BoundingRadius = fl.defaultRadius
		}
		if fl.Field != nil {
			prev := fl.Field.Layer
			layer.ImpostorEnabled = prev.ImpostorEnabled
			layer.ImpostorStartDistance = prev.ImpostorStartDistance
			layer.ImpostorMaxDistance = prev.ImpostorMaxDistance
			layer.ImpostorCrossFadeWidth = prev.ImpostorCrossFadeWidth
			layer.ImpostorFadeStartRatio = prev.ImpostorFadeStartRatio
		}
		fl.Field = world3d.Scatter(t.Heightmap, layer, math3d.AABB{})
	}
	return nil
}

// loadTerrain loads the terrain asset at path through the resolver's TerrainResolver once.
func (b *builder) loadTerrain(path string) (*TerrainAsset, error) {
	if ta, ok := b.terrains[path]; ok {
		return ta, nil
	}
	tr, ok := b.models.(TerrainResolver)
	if !ok {
		return nil, fmt.Errorf("terrain %q requires a ModelResolver that is also a TerrainResolver", path)
	}
	ta, err := tr.TerrainAsset(path)
	if err != nil {
		return nil, fmt.Errorf("terrain %q: %w", path, err)
	}
	if ta == nil || ta.Doc == nil || ta.Heightmap == nil {
		return nil, fmt.Errorf("terrain %q: the TerrainResolver returned an incomplete terrain", path)
	}
	if b.terrains == nil {
		b.terrains = make(map[string]*TerrainAsset)
	}
	b.terrains[path] = ta
	return ta, nil
}

// terrain builds a 3D terrain object, creating its TerrainLOD and scattering
// any foliage layers declared in the terrain file.
func (b *builder) terrain(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	ta, err := b.loadTerrain(o.Terrain)
	if err != nil {
		return err
	}
	lod := ta.Doc.BuildLOD(ta.Heightmap)
	t := &Terrain{
		Node:      n,
		Object:    o.ID,
		Rays:      rayFlagsFromDoc(o),
		Path:      o.Terrain,
		Doc:       ta.Doc,
		Heightmap: ta.Heightmap,
		LOD:       lod,
		Material:  ta.Material,
	}

	if len(ta.Doc.Foliage) > 0 {
		t.Foliage = make([]*TerrainFoliage, 0, len(ta.Doc.Foliage))
		for _, flDoc := range ta.Doc.Foliage {
			parts, radius, err := b.foliageParts(o.ID, flDoc)
			if err != nil {
				return fmt.Errorf("terrain %q foliage %q: %w", o.Terrain, flDoc.Name, err)
			}
			var opts world3d.FoliageBuildOptions
			if ta.Heightmap.FoliageDensity != nil {
				if dm := ta.Heightmap.FoliageDensity[flDoc.Name]; dm != nil {
					attached := dm
					opts.LoadDensityMap = func(string) (*world3d.DensityMap, error) { return attached, nil }
				}
			}
			layer, err := flDoc.ToLayer(opts)
			if err != nil {
				return fmt.Errorf("terrain %q foliage %q: %w", o.Terrain, flDoc.Name, err)
			}
			if layer.DensityMap == nil && ta.Heightmap.FoliageDensity != nil {
				layer.DensityMap = ta.Heightmap.FoliageDensity[flDoc.Name]
			}
			if layer.BoundingRadius <= 0 && radius > 0 {
				layer.BoundingRadius = radius
			}
			field := world3d.Scatter(ta.Heightmap, layer, math3d.AABB{})
			t.Foliage = append(t.Foliage, &TerrainFoliage{
				Name:          flDoc.Name,
				Doc:           flDoc,
				Field:         field,
				Parts:         parts,
				defaultRadius: radius,
			})
		}
	}

	if bounds := ta.Heightmap.Bounds(); !bounds.Empty() {
		n.SetLocalBounds(bounds)
	}
	n.SetAttachment(TerrainAttachmentKey, t)
	b.built.Terrains[o.ID] = t
	b.built.TerrainList = append(b.built.TerrainList, t)
	return nil
}

// foliageParts loads the mesh and material parts for a terrain foliage layer,
// supporting model files (glTF, OBJ, STL) and built-in primitive shape names, and returns the
// flattened parts along with a bounding sphere radius around the pivot at scale 1.
func (b *builder) foliageParts(objectID string, fl world3d.FoliageLayerDoc) ([]FoliagePart, float32, error) {
	if !sceneformat.IsModelPath(fl.Mesh) {
		if mesh, err := b.shape(fl.Mesh, 0); err == nil {
			mat, matID, matKey, err := b.primitiveMaterial(fl.Material)
			if err != nil {
				return nil, 0, err
			}
			mk := meshKey{primitive: fl.Mesh, uvFrom: -1, valid: true}
			fp := FoliagePart{
				Part: Part{
					Mesh:        mesh,
					MeshID:      b.meshID(mk),
					Material:    mat,
					MaterialID:  matID,
					meshKey:     mk,
					materialKey: matKey,
				},
				LocalMatrix: math3d.Mat4Identity(),
			}
			return []FoliagePart{fp}, foliageBoundsRadius(mesh.Bounds()), nil
		}
	}

	gltfDoc, err := b.loadModel(fl.Mesh)
	if err != nil {
		return nil, 0, err
	}
	g := gltfObject{builder: b, doc: gltfDoc, object: objectID, override: fl.Material, sidecarModel: fl.Mesh}
	var out []FoliagePart
	bounds := math3d.AABBEmpty()

	var walk func(ni int, parentMat math3d.Mat4) error
	walk = func(ni int, parentMat math3d.Mat4) error {
		if ni < 0 || ni >= len(gltfDoc.Nodes) {
			return nil
		}
		gn := &gltfDoc.Nodes[ni]
		nodeMat := gn.LocalMatrix
		if !gn.HasMatrix {
			nodeMat = gn.Transform().ToMat4()
		}
		local := parentMat.Mul(nodeMat)
		if gn.Mesh >= 0 && gn.Mesh < len(gltfDoc.Meshes) {
			parts, err := g.meshParts(gn.Mesh, gn.Weights)
			if err != nil {
				return fmt.Errorf("model node %d (%q): %w", ni, gn.Name, err)
			}
			for _, p := range parts {
				out = append(out, FoliagePart{Part: p, LocalMatrix: local})
				bounds = bounds.Union(p.Mesh.Bounds().Transform(local))
			}
		}
		for _, ci := range gn.Children {
			if err := walk(ci, local); err != nil {
				return err
			}
		}
		return nil
	}

	for _, root := range sceneRoots(gltfDoc) {
		if err := walk(root, math3d.Mat4Identity()); err != nil {
			return nil, 0, err
		}
	}
	return out, foliageBoundsRadius(bounds), nil
}

func foliageBoundsRadius(b math3d.AABB) float32 {
	if b.Empty() {
		return 1
	}
	var maxSq float32
	for _, x := range [2]float32{b.Min.X, b.Max.X} {
		for _, y := range [2]float32{b.Min.Y, b.Max.Y} {
			for _, z := range [2]float32{b.Min.Z, b.Max.Z} {
				sq := x*x + y*y + z*z
				if sq > maxSq {
					maxSq = sq
				}
			}
		}
	}
	r := float32(math.Sqrt(float64(maxSq)))
	if r <= 0 {
		return 1
	}
	return r
}
