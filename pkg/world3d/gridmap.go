package world3d

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// GridOrientationCount is the number of distinct proper 3D orthogonal 90-degree rotations (the 24 rotational symmetries of a cube). Orientations 0..3 are 0°, 90°, 180°, and 270° counter-clockwise quarter-turns around the +Y axis. GridCell.Orientation also holds their mirror images, from GridOrientationMirrored up to GridOrientationCountWithMirrors.
const GridOrientationCount = 24

// GridOrientationMirrored is the first mirrored orientation: orientation GridOrientationMirrored+r, for a rotation r in 0..23, negates the tile's local X axis and then applies rotation r, so the tile is drawn as the mirror image of orientation r. Its matrix has a negative determinant, which the renderer meets by flipping triangle winding, as it does for a negative scale.
const GridOrientationMirrored = GridOrientationCount

// GridOrientationCountWithMirrors is the number of orientations GridCell.Orientation holds: the 24 rotations 0..23 and their mirror images 24..47.
const GridOrientationCountWithMirrors = 2 * GridOrientationCount

const gridChunkDim = 8

// gridOrientations holds exact {-1, 0, 1} 4x4 matrices for all 48 orientations: the 24 right-handed rotations, indices 0..3 being the 4 +Y quarter-turns, followed by each of them applied after negating local X.
var (
	gridOrientationsOnce sync.Once
	gridOrientations     [GridOrientationCountWithMirrors]math3d.Mat4
)

func ensureGridOrientations() {
	gridOrientationsOnce.Do(func() {
		gridOrientations = buildGridOrientations()
	})
}

func buildGridOrientations() [GridOrientationCountWithMirrors]math3d.Mat4 {
	// Six base orientations placing local +Y along +Y, -Y, +X, -X, +Z, -Z,
	// each a proper right-handed rotation (det = +1).
	bases := [6]math3d.Mat3{
		// 0: +Y up (identity)
		{
			1, 0, 0,
			0, 1, 0,
			0, 0, 1,
		},
		// 1: -Y up (Rx 180°)
		{
			1, 0, 0,
			0, -1, 0,
			0, 0, -1,
		},
		// 2: +X up (Rz -90°: local +Y -> +X, local +X -> -Y)
		{
			0, -1, 0,
			1, 0, 0,
			0, 0, 1,
		},
		// 3: -X up (Rz +90°: local +Y -> -X, local +X -> +Y)
		{
			0, 1, 0,
			-1, 0, 0,
			0, 0, 1,
		},
		// 4: +Z up (Rx +90°: local +Y -> +Z, local +Z -> -Y)
		{
			1, 0, 0,
			0, 0, 1,
			0, -1, 0,
		},
		// 5: -Z up (Rx -90°: local +Y -> -Z, local +Z -> +Y)
		{
			1, 0, 0,
			0, 0, -1,
			0, 1, 0,
		},
	}

	// Four exact right-handed quarter-turns around +Y (0°, 90°, 180°, 270°).
	// Column-major: c0 = (cos, 0, -sin), c1 = (0, 1, 0), c2 = (sin, 0, cos).
	yTurns := [4]math3d.Mat3{
		{
			1, 0, 0,
			0, 1, 0,
			0, 0, 1,
		},
		{
			0, 0, -1,
			0, 1, 0,
			1, 0, 0,
		},
		{
			-1, 0, 0,
			0, 1, 0,
			0, 0, -1,
		},
		{
			0, 0, 1,
			0, 1, 0,
			-1, 0, 0,
		},
	}

	var out [GridOrientationCountWithMirrors]math3d.Mat4
	for b := range 6 {
		for k := range 4 {
			m := bases[b].Mul(yTurns[k])
			out[b*4+k] = math3d.Mat4{
				m[0], m[1], m[2], 0,
				m[3], m[4], m[5], 0,
				m[6], m[7], m[8], 0,
				0, 0, 0, 1,
			}
		}
	}
	// A mirrored orientation is its rotation times diag(-1, 1, 1): the rotation's first column negated.
	for i := range GridOrientationCount {
		m := out[i]
		m[0], m[1], m[2] = -m[0], -m[1], -m[2]
		out[GridOrientationMirrored+i] = m
	}
	return out
}

// GridOrientationMat4 returns the exact orthogonal 4x4 matrix for orientation index orient (modulo GridOrientationCountWithMirrors). Orientations 0..3 correspond to 0°, 90°, 180°, and 270° rotations around the +Y axis; orientations 24..47 are the mirror images of 0..23 (see GridOrientationMirrored).
func GridOrientationMat4(orient uint8) math3d.Mat4 {
	ensureGridOrientations()
	return gridOrientations[orient%GridOrientationCountWithMirrors]
}

// GridOrientationIsMirrored reports whether orientation orient (modulo GridOrientationCountWithMirrors) is a mirror image, one whose matrix has a negative determinant.
func GridOrientationIsMirrored(orient uint8) bool {
	return orient%GridOrientationCountWithMirrors >= GridOrientationMirrored
}

// GridAxis identifies a principal 3D axis for 90-degree GridMap item rotations.
type GridAxis int

const (
	// GridAxisX is the world X axis.
	GridAxisX GridAxis = iota
	// GridAxisY is the world Y axis.
	GridAxisY
	// GridAxisZ is the world Z axis.
	GridAxisZ
)

var gridAxisQuarterTurns = [3][4]math3d.Mat4{
	// GridAxisX: 0°, 90°, 180°, 270° around +X
	{
		math3d.Mat4Identity(),
		{1, 0, 0, 0, 0, 0, 1, 0, 0, -1, 0, 0, 0, 0, 0, 1},
		{1, 0, 0, 0, 0, -1, 0, 0, 0, 0, -1, 0, 0, 0, 0, 1},
		{1, 0, 0, 0, 0, 0, -1, 0, 0, 1, 0, 0, 0, 0, 0, 1},
	},
	// GridAxisY: 0°, 90°, 180°, 270° around +Y
	{
		math3d.Mat4Identity(),
		{0, 0, -1, 0, 0, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 1},
		{-1, 0, 0, 0, 0, 1, 0, 0, 0, 0, -1, 0, 0, 0, 0, 1},
		{0, 0, 1, 0, 0, 1, 0, 0, -1, 0, 0, 0, 0, 0, 0, 1},
	},
	// GridAxisZ: 0°, 90°, 180°, 270° around +Z
	{
		math3d.Mat4Identity(),
		{0, 1, 0, 0, -1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1},
		{-1, 0, 0, 0, 0, -1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1},
		{0, -1, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1},
	},
}

// FindGridOrientation returns the orientation index (0..47) whose exact orthogonal matrix matches the upper-left 3x3 of m, or (0, false) if none does. A rotation matches one of 0..23 and a rotation combined with a reflection (negative determinant) one of 24..47.
func FindGridOrientation(m math3d.Mat4) (uint8, bool) {
	ensureGridOrientations()
	for i := range GridOrientationCountWithMirrors {
		o := gridOrientations[i]
		if math.Abs(float64(m[0]-o[0])) < 1e-4 &&
			math.Abs(float64(m[1]-o[1])) < 1e-4 &&
			math.Abs(float64(m[2]-o[2])) < 1e-4 &&
			math.Abs(float64(m[4]-o[4])) < 1e-4 &&
			math.Abs(float64(m[5]-o[5])) < 1e-4 &&
			math.Abs(float64(m[6]-o[6])) < 1e-4 &&
			math.Abs(float64(m[8]-o[8])) < 1e-4 &&
			math.Abs(float64(m[9]-o[9])) < 1e-4 &&
			math.Abs(float64(m[10]-o[10])) < 1e-4 {
			return uint8(i), true
		}
	}
	return 0, false
}

// RotateGridOrientation applies quarterTurns 90-degree rotations around axis (world-space X, Y, or Z) to orient and returns the resulting orientation in 0..47. Composing X, Y, and Z quarter-turns reaches all 24 rotations, and a mirrored orientation stays mirrored.
func RotateGridOrientation(orient uint8, axis GridAxis, quarterTurns int) uint8 {
	orient %= GridOrientationCountWithMirrors
	if axis < GridAxisX || axis > GridAxisZ {
		return orient
	}
	turns := ((quarterTurns % 4) + 4) % 4
	if turns == 0 {
		return orient
	}
	ensureGridOrientations()
	combined := gridAxisQuarterTurns[axis][turns].Mul(gridOrientations[orient])
	if next, ok := FindGridOrientation(combined); ok {
		return next
	}
	return orient
}

// MirrorGridOrientation reflects orient across the world-space plane perpendicular to axis (negating world X, Y, or Z after orient is applied) and returns the resulting orientation in 0..47: a rotation becomes a mirrored orientation and a mirrored one a rotation. Mirroring twice across the same axis returns orient.
func MirrorGridOrientation(orient uint8, axis GridAxis) uint8 {
	orient %= GridOrientationCountWithMirrors
	if axis < GridAxisX || axis > GridAxisZ {
		return orient
	}
	ensureGridOrientations()
	reflect := math3d.Mat4Identity()
	reflect[int(axis)*5] = -1
	if next, ok := FindGridOrientation(reflect.Mul(gridOrientations[orient])); ok {
		return next
	}
	return orient
}

// MeshTileDef describes a modular 3D tile stored in a MeshLibrary.
type MeshTileDef struct {
	ID            uint16
	Name          string
	MeshID        uint32
	MaterialID    uint32
	LocalBounds   math3d.AABB
	ColliderBoxes []math3d.AABB
	// Parts lists the meshes of a tile made of several meshes or of a mesh its glTF nodes move, rotate or scale, each placed in the tile's local space by its own transform; GridMap.BuildInstances emits one instance per part. When Parts is empty, the tile draws MeshID with MaterialID at its local origin. LoadMeshLibraryFromGLTF sets MeshID and MaterialID to the first part's.
	Parts []MeshTilePart
}

// MeshTilePart is one mesh a multi-part MeshTileDef draws.
type MeshTilePart struct {
	MeshID     uint32
	MaterialID uint32
	// Transform places the mesh in the tile's local space.
	Transform math3d.Mat4
}

// MeshLibrary is a registry of MeshTileDef entries indexed by ID and Name.
// Tile ID 0 is reserved to denote an empty grid cell.
type MeshLibrary struct {
	byID     map[uint16]MeshTileDef
	byName   map[string]uint16
	nextID   uint16
	revision uint64
}

// NewMeshLibrary returns an empty MeshLibrary ready to register tile definitions.
func NewMeshLibrary() *MeshLibrary {
	return &MeshLibrary{
		byID:   make(map[uint16]MeshTileDef),
		byName: make(map[string]uint16),
		nextID: 1,
	}
}

// Add registers def in the library and returns its assigned non-zero tile ID.
// If def.ID is 0, the next available ID starting from 1 is assigned. If def.ID
// already exists in the library, its definition is replaced. When all 65535 IDs are taken, Add registers nothing and returns 0 (#546).
func (l *MeshLibrary) Add(def MeshTileDef) uint16 {
	if l.byID == nil {
		l.byID = make(map[uint16]MeshTileDef)
		l.byName = make(map[string]uint16)
		l.nextID = 1
	}
	if def.ID == 0 {
		if len(l.byID) >= math.MaxUint16 {
			return 0
		}
		for l.nextID == 0 || l.hasID(l.nextID) {
			l.nextID++
		}
		def.ID = l.nextID
		l.nextID++
	} else if def.ID >= l.nextID {
		l.nextID = def.ID + 1
	}

	if old, exists := l.byID[def.ID]; exists && old.Name != "" && old.Name != def.Name {
		if curID, ok := l.byName[old.Name]; ok && curID == def.ID {
			delete(l.byName, old.Name)
		}
	}

	if len(def.ColliderBoxes) > 0 {
		cloned := make([]math3d.AABB, len(def.ColliderBoxes))
		copy(cloned, def.ColliderBoxes)
		def.ColliderBoxes = cloned
	} else {
		def.ColliderBoxes = nil
	}
	if len(def.Parts) > 0 {
		def.Parts = slices.Clone(def.Parts)
	} else {
		def.Parts = nil
	}

	l.byID[def.ID] = def
	if def.Name != "" {
		l.byName[def.Name] = def.ID
	}
	l.revision++
	return def.ID
}

func (l *MeshLibrary) hasID(id uint16) bool {
	_, ok := l.byID[id]
	return ok
}

// Get looks up a tile definition by ID.
func (l *MeshLibrary) Get(id uint16) (MeshTileDef, bool) {
	if l == nil {
		return MeshTileDef{}, false
	}
	def, ok := l.byID[id]
	return def, ok
}

// ByName looks up a tile definition by Name.
func (l *MeshLibrary) ByName(name string) (MeshTileDef, bool) {
	if l == nil || name == "" {
		return MeshTileDef{}, false
	}
	id, ok := l.byName[name]
	if !ok {
		return MeshTileDef{}, false
	}
	def, ok := l.byID[id]
	return def, ok
}

// Len returns the number of tile definitions registered in the library.
func (l *MeshLibrary) Len() int {
	if l == nil {
		return 0
	}
	return len(l.byID)
}

// Items returns all tile definitions registered in the library sorted by
// ascending ID. Each returned entry owns a copy of its ColliderBoxes and Parts.
func (l *MeshLibrary) Items() []MeshTileDef {
	if l == nil || len(l.byID) == 0 {
		return nil
	}
	out := make([]MeshTileDef, 0, len(l.byID))
	for _, def := range l.byID {
		if len(def.ColliderBoxes) > 0 {
			def.ColliderBoxes = slices.Clone(def.ColliderBoxes)
		}
		if len(def.Parts) > 0 {
			def.Parts = slices.Clone(def.Parts)
		}
		out = append(out, def)
	}
	slices.SortFunc(out, func(a, b MeshTileDef) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// Revision returns a counter that changes whenever Add replaces or registers a
// definition, so caches derived from the library can invalidate.
func (l *MeshLibrary) Revision() uint64 {
	if l == nil {
		return 0
	}
	return l.revision
}

type gltfLibraryDoc struct {
	Asset struct {
		Version string `json:"version"`
	} `json:"asset"`
	Nodes     []gltfNode     `json:"nodes"`
	Meshes    []gltfMesh     `json:"meshes"`
	Accessors []gltfAccessor `json:"accessors"`
}

type gltfNode struct {
	Name        string    `json:"name"`
	Mesh        *int      `json:"mesh"`
	Children    []int     `json:"children"`
	Matrix      []float32 `json:"matrix"`
	Translation []float32 `json:"translation"`
	Rotation    []float32 `json:"rotation"`
	Scale       []float32 `json:"scale"`
}

type gltfMesh struct {
	Name       string          `json:"name"`
	Primitives []gltfPrimitive `json:"primitives"`
}

type gltfPrimitive struct {
	Attributes map[string]int `json:"attributes"`
	Material   *int           `json:"material"`
}

type gltfAccessor struct {
	Min []float32 `json:"min"`
	Max []float32 `json:"max"`
}

// MeshLibraryNode is one glTF node NewMeshLibraryFromNodes reads.
type MeshLibraryNode struct {
	Name string
	// Mesh is the index of the node's mesh in the meshes NewMeshLibraryFromNodes reads, or -1 when the node has none.
	Mesh int
	// Children lists the indices of the node's child nodes.
	Children []int
	// Local is the node's transform relative to its parent.
	Local math3d.Mat4
}

// MeshLibraryMesh is one glTF mesh NewMeshLibraryFromNodes reads.
type MeshLibraryMesh struct {
	Name string
	// MaterialID is the material index of the mesh's first primitive that names one, or 0.
	MaterialID uint32
	// Bounds is the union of the mesh's primitive POSITION bounds; it may be empty.
	Bounds math3d.AABB
}

// NewMeshLibraryFromNodes builds the MeshLibrary of a glTF document from its nodes and meshes, as LoadMeshLibraryFromGLTF does after decoding the document; a caller that already decoded the document, such as package scenemodel, gets the same tiles from it.
//
// Each top node (one no other node lists as a child) whose subtree holds a mesh becomes one tile, keyed by the top node's name, else its own mesh's name, else "tile_<index>". The tile draws every mesh of the subtree where the nodes place it: each descendant's transform applies, and so do the top node's rotation and scale, while the top node's translation, which only lays tiles out in the authoring file, does not, so the tile's origin is the top node's origin. A tile that draws one mesh untransformed sets MeshID and MaterialID; any other also sets Parts. LocalBounds is the union of the placed mesh bounds and ColliderBoxes is that one box. A document without nodes makes one tile per mesh, named after it or "mesh_<index>". Mesh and child indices out of range and child cycles are skipped.
func NewMeshLibraryFromNodes(nodes []MeshLibraryNode, meshes []MeshLibraryMesh) *MeshLibrary {
	lib := NewMeshLibrary()
	if len(nodes) == 0 {
		for mi, mesh := range meshes {
			name := mesh.Name
			if name == "" {
				name = fmt.Sprintf("mesh_%d", mi)
			}
			addMeshLibraryTile(lib, name, meshes, []MeshTilePart{{MeshID: uint32(mi), MaterialID: mesh.MaterialID, Transform: math3d.Mat4Identity()}})
		}
		return lib
	}

	isChild := make([]bool, len(nodes))
	for _, n := range nodes {
		for _, c := range n.Children {
			if c >= 0 && c < len(nodes) {
				isChild[c] = true
			}
		}
	}
	inStack := make([]bool, len(nodes))
	var parts []MeshTilePart
	var walk func(ni int, xform math3d.Mat4)
	walk = func(ni int, xform math3d.Mat4) {
		if inStack[ni] {
			return
		}
		inStack[ni] = true
		defer func() { inStack[ni] = false }()
		n := &nodes[ni]
		if n.Mesh >= 0 && n.Mesh < len(meshes) {
			parts = append(parts, MeshTilePart{MeshID: uint32(n.Mesh), MaterialID: meshes[n.Mesh].MaterialID, Transform: xform})
		}
		for _, c := range n.Children {
			if c >= 0 && c < len(nodes) {
				walk(c, xform.Mul(nodes[c].Local))
			}
		}
	}
	for i := range nodes {
		if isChild[i] {
			continue
		}
		top := nodes[i].Local
		top[12], top[13], top[14] = 0, 0, 0
		parts = parts[:0]
		walk(i, top)
		if len(parts) == 0 {
			continue
		}
		name := nodes[i].Name
		if name == "" && nodes[i].Mesh >= 0 && nodes[i].Mesh < len(meshes) {
			name = meshes[nodes[i].Mesh].Name
		}
		if name == "" {
			name = fmt.Sprintf("tile_%d", i)
		}
		addMeshLibraryTile(lib, name, meshes, parts)
	}
	return lib
}

// addMeshLibraryTile adds the tile named name drawing parts, which reference meshes, to lib.
func addMeshLibraryTile(lib *MeshLibrary, name string, meshes []MeshLibraryMesh, parts []MeshTilePart) {
	bounds := math3d.AABBEmpty()
	for _, p := range parts {
		if mb := meshes[p.MeshID].Bounds; !mb.Empty() {
			bounds = bounds.Union(mb.Transform(p.Transform))
		}
	}
	var colliders []math3d.AABB
	if !bounds.Empty() {
		colliders = []math3d.AABB{bounds}
	}
	def := MeshTileDef{
		Name:          name,
		MeshID:        parts[0].MeshID,
		MaterialID:    parts[0].MaterialID,
		LocalBounds:   bounds,
		ColliderBoxes: colliders,
	}
	if len(parts) > 1 || parts[0].Transform != math3d.Mat4Identity() {
		def.Parts = parts
	}
	lib.Add(def)
}

// LoadMeshLibraryFromGLTF parses a glTF 2.0 JSON (.gltf) or binary (.glb) document's nodes, meshes, and POSITION accessor min/max bounds to build a MeshLibrary without external dependencies. Each top node whose subtree holds a mesh becomes a MeshTileDef drawing every mesh of that subtree where its nodes place it, as NewMeshLibraryFromNodes describes; a mesh's MaterialID is its first primitive's material index (or 0 if omitted) and its bounds the union of its POSITION accessor bounds. A document without nodes makes one tile per mesh.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read the document from a file names it with loaderr.WithFile.
func LoadMeshLibraryFromGLTF(gltfJSON []byte) (*MeshLibrary, error) {
	if len(gltfJSON) >= 4 && binary.LittleEndian.Uint32(gltfJSON[:4]) == 0x46546C67 {
		jsonChunk, err := extractGLBJSONChunk(gltfJSON)
		if err != nil {
			return nil, loaderr.Locate(err, "", nil, fixGLTFLibrary)
		}
		lib, err := loadMeshLibraryFromGLTF(jsonChunk)
		return lib, loaderr.Locate(err, "", nil, fixGLTFLibrary)
	}
	lib, err := loadMeshLibraryFromGLTF(gltfJSON)
	return lib, loaderr.Locate(err, "", gltfJSON, fixGLTFLibrary)
}

func extractGLBJSONChunk(data []byte) ([]byte, error) {
	if len(data) < 20 {
		return nil, loaderr.Errorf("", fixGLTFLibrary, "truncated glTF binary (.glb) header")
	}
	version := binary.LittleEndian.Uint32(data[4:8])
	if version != 2 {
		return nil, &loaderr.Error{Field: "asset.version", Problem: fmt.Sprintf("unsupported GLB version %d", version), Expected: "2", Fix: fixGLTFLibrary}
	}
	chunkLen := binary.LittleEndian.Uint32(data[12:16])
	chunkType := binary.LittleEndian.Uint32(data[16:20])
	if chunkType != 0x4E4F534A {
		return nil, loaderr.Errorf("", fixGLTFLibrary, "first GLB chunk is not JSON")
	}
	if uint64(20)+uint64(chunkLen) > uint64(len(data)) {
		return nil, loaderr.Errorf("", fixGLTFLibrary, "truncated GLB JSON chunk")
	}
	return data[20 : 20+chunkLen], nil
}

// fixGLTFLibrary is the fix for a mesh library error that has no more specific one.
const fixGLTFLibrary = "export the mesh library again as glTF 2.0 (.gltf) from Blender or another exporter"

func loadMeshLibraryFromGLTF(gltfJSON []byte) (*MeshLibrary, error) {
	if len(gltfJSON) == 0 {
		return nil, loaderr.Errorf("", fixGLTFLibrary, "empty glTF JSON")
	}
	var doc gltfLibraryDoc
	if err := json.Unmarshal(gltfJSON, &doc); err != nil {
		return nil, err
	}
	if doc.Asset.Version != "" && !strings.HasPrefix(doc.Asset.Version, "2.") {
		return nil, &loaderr.Error{Field: "asset.version", Problem: fmt.Sprintf("unsupported glTF version %q", doc.Asset.Version), Expected: `"2.0"`, Fix: fixGLTFLibrary}
	}

	meshes := make([]MeshLibraryMesh, len(doc.Meshes))
	for mi, mesh := range doc.Meshes {
		meshes[mi] = MeshLibraryMesh{Name: mesh.Name, Bounds: math3d.AABBEmpty()}
		hasMat := false
		for pi, prim := range mesh.Primitives {
			if !hasMat && prim.Material != nil && *prim.Material >= 0 {
				meshes[mi].MaterialID = uint32(*prim.Material)
				hasMat = true
			}
			posIdx, hasPos := prim.Attributes["POSITION"]
			if !hasPos {
				continue
			}
			if posIdx < 0 || posIdx >= len(doc.Accessors) {
				return nil, loaderr.Errorf(loaderr.Path("meshes", mi, "primitives", pi, "attributes", "POSITION"), fmt.Sprintf("use the index of an accessor in accessors, below %d", len(doc.Accessors)), "glTF mesh %d references invalid POSITION accessor %d", mi, posIdx)
			}
			acc := doc.Accessors[posIdx]
			if len(acc.Min) >= 3 && len(acc.Max) >= 3 {
				meshes[mi].Bounds = meshes[mi].Bounds.Union(math3d.AABB{
					Min: math3d.Vec3{X: acc.Min[0], Y: acc.Min[1], Z: acc.Min[2]},
					Max: math3d.Vec3{X: acc.Max[0], Y: acc.Max[1], Z: acc.Max[2]},
				})
			}
		}
	}

	nodes := make([]MeshLibraryNode, len(doc.Nodes))
	parent := make([]int, len(doc.Nodes))
	for i := range parent {
		parent[i] = -1
	}
	for i, node := range doc.Nodes {
		nodes[i] = MeshLibraryNode{Name: node.Name, Mesh: -1, Children: node.Children}
		if node.Mesh != nil {
			if *node.Mesh < 0 || *node.Mesh >= len(doc.Meshes) {
				return nil, loaderr.Errorf(loaderr.Path("nodes", i, "mesh"), fmt.Sprintf("use the index of a mesh in meshes, below %d", len(doc.Meshes)), "glTF node %q references invalid mesh index %d", node.Name, *node.Mesh)
			}
			nodes[i].Mesh = *node.Mesh
		}
		local, err := gltfNodeLocal(node, i)
		if err != nil {
			return nil, err
		}
		nodes[i].Local = local
		for ci, c := range node.Children {
			field := loaderr.Path("nodes", i, "children", ci)
			if c < 0 || c >= len(doc.Nodes) {
				return nil, loaderr.Errorf(field, fmt.Sprintf("use the index of a node in nodes, below %d", len(doc.Nodes)), "glTF node %q lists invalid child node %d", node.Name, c)
			}
			if parent[c] >= 0 {
				return nil, loaderr.Errorf(field, "give each node at most one parent", "glTF node %d is a child of both node %d and node %d", c, parent[c], i)
			}
			parent[c] = i
		}
	}
	// With one parent per node, a cycle is a chain of parents that comes back to where it started.
	for i := range nodes {
		steps := 0
		for p := parent[i]; p >= 0 && steps <= len(nodes); p = parent[p] {
			if p == i {
				return nil, loaderr.Errorf(loaderr.Path("nodes", i, "children"), "make the node hierarchy a tree", "glTF node %d is its own ancestor", i)
			}
			steps++
		}
	}
	return NewMeshLibraryFromNodes(nodes, meshes), nil
}

// gltfNodeLocal returns node's transform relative to its parent: its matrix, or else the product of its translation, rotation and scale. index is the node's index for errors.
func gltfNodeLocal(node gltfNode, index int) (math3d.Mat4, error) {
	if node.Matrix != nil {
		if len(node.Matrix) != 16 {
			return math3d.Mat4{}, loaderr.Errorf(loaderr.Path("nodes", index, "matrix"), "write the matrix as 16 numbers in column-major order", "glTF node %q matrix has %d numbers", node.Name, len(node.Matrix))
		}
		return math3d.Mat4(node.Matrix), nil
	}
	pos, scale, rot := math3d.Vec3{}, math3d.Vec3One(), math3d.QuatIdentity()
	if node.Translation != nil {
		if len(node.Translation) != 3 {
			return math3d.Mat4{}, loaderr.Errorf(loaderr.Path("nodes", index, "translation"), "write the translation as [x, y, z]", "glTF node %q translation has %d numbers", node.Name, len(node.Translation))
		}
		pos = math3d.Vec3{X: node.Translation[0], Y: node.Translation[1], Z: node.Translation[2]}
	}
	if node.Rotation != nil {
		if len(node.Rotation) != 4 {
			return math3d.Mat4{}, loaderr.Errorf(loaderr.Path("nodes", index, "rotation"), "write the rotation as a unit quaternion [x, y, z, w]", "glTF node %q rotation has %d numbers", node.Name, len(node.Rotation))
		}
		rot = math3d.Quat{X: node.Rotation[0], Y: node.Rotation[1], Z: node.Rotation[2], W: node.Rotation[3]}
		if rot.LenSq() == 0 {
			return math3d.Mat4{}, loaderr.Errorf(loaderr.Path("nodes", index, "rotation"), "write the rotation as a unit quaternion [x, y, z, w]", "glTF node %q rotation is all zeros", node.Name)
		}
		rot = rot.Norm()
	}
	if node.Scale != nil {
		if len(node.Scale) != 3 {
			return math3d.Mat4{}, loaderr.Errorf(loaderr.Path("nodes", index, "scale"), "write the scale as [x, y, z]", "glTF node %q scale has %d numbers", node.Name, len(node.Scale))
		}
		scale = math3d.Vec3{X: node.Scale[0], Y: node.Scale[1], Z: node.Scale[2]}
	}
	return math3d.TRS(pos, rot, scale), nil
}

// GridCoord identifies a discrete 3D cell coordinate in a GridMap.
type GridCoord struct {
	X, Y, Z int
}

// GridCell stores the tile ID and orthogonal orientation of a GridMap cell: a rotation (0..23) or a mirrored one (24..47, see GridOrientationMirrored).
type GridCell struct {
	TileID      uint16
	Orientation uint8
}

// GridHit describes the closest intersection between a ray and an occupied GridMap cell.
type GridHit struct {
	Coord    GridCoord
	Cell     GridCell
	Point    math3d.Vec3
	Normal   math3d.Vec3
	Distance float32
}

// GridInstanceBatch groups world-space instance transforms sharing the same
// (MeshID, MaterialID) pair for instanced 3D rendering.
type GridInstanceBatch struct {
	MeshID     uint32
	MaterialID uint32
	Transforms []math3d.Mat4
}

type gridChunkKey struct {
	x, y, z int
}

type gridBatchKey struct {
	meshID     uint32
	materialID uint32
}

type gridChunk struct {
	cells       map[GridCoord]GridCell
	localBounds math3d.AABB // bounds relative to GridMap.Origin
	dirtyBounds bool
}

// GridMap is a sparse 3D grid of modular mesh tiles with runtime editing, frustum-culled instanced batch generation, AABB collision queries, and raycasting.
//
// Each cell c spans [Origin + c*CellSize, Origin + (c+1)*CellSize] and places its tile's local origin at the center of that cell, rotated (or mirrored) by GridOrientationMat4(cell.Orientation).
type GridMap struct {
	Origin   math3d.Vec3
	CellSize math3d.Vec3
	Library  *MeshLibrary

	chunks     map[gridChunkKey]*gridChunk
	count      int
	batchIndex map[gridBatchKey]int
	// libRevision is the MeshLibrary revision the chunks' bounds were built
	// from; a changed library invalidates every chunk's cached bounds.
	libRevision uint64
}

// NewGridMap creates an empty GridMap with the given cell dimensions and tile
// library. Any non-positive CellSize axis defaults to 1.0.
func NewGridMap(cellSize math3d.Vec3, lib *MeshLibrary) *GridMap {
	if cellSize.X <= 0 {
		cellSize.X = 1
	}
	if cellSize.Y <= 0 {
		cellSize.Y = 1
	}
	if cellSize.Z <= 0 {
		cellSize.Z = 1
	}
	return &GridMap{
		CellSize:   cellSize,
		Library:    lib,
		chunks:     make(map[gridChunkKey]*gridChunk),
		batchIndex: make(map[gridBatchKey]int),
	}
}

func floorDiv(a, b int) int {
	q := a / b
	r := a % b
	if r < 0 {
		q--
	}
	return q
}

func chunkKeyFor(c GridCoord) gridChunkKey {
	return gridChunkKey{
		x: floorDiv(c.X, gridChunkDim),
		y: floorDiv(c.Y, gridChunkDim),
		z: floorDiv(c.Z, gridChunkDim),
	}
}

// SetCell places tileID with orientation orient (0..47, taken modulo GridOrientationCountWithMirrors) at grid coordinate c. Setting tileID to 0 clears the cell.
func (g *GridMap) SetCell(c GridCoord, tileID uint16, orient uint8) {
	if g == nil {
		return
	}
	if tileID == 0 {
		g.ClearCell(c)
		return
	}
	if g.chunks == nil {
		g.chunks = make(map[gridChunkKey]*gridChunk)
	}
	key := chunkKeyFor(c)
	ch := g.chunks[key]
	if ch == nil {
		ch = &gridChunk{
			cells:       make(map[GridCoord]GridCell),
			dirtyBounds: true,
		}
		g.chunks[key] = ch
	}
	if _, existed := ch.cells[c]; !existed {
		g.count++
	}
	ch.cells[c] = GridCell{
		TileID:      tileID,
		Orientation: orient % GridOrientationCountWithMirrors,
	}
	ch.dirtyBounds = true
}

// ClearCell removes any tile stored at grid coordinate c.
func (g *GridMap) ClearCell(c GridCoord) {
	if g == nil || len(g.chunks) == 0 {
		return
	}
	key := chunkKeyFor(c)
	ch := g.chunks[key]
	if ch == nil {
		return
	}
	if _, existed := ch.cells[c]; !existed {
		return
	}
	delete(ch.cells, c)
	g.count--
	if len(ch.cells) == 0 {
		delete(g.chunks, key)
		return
	}
	ch.dirtyBounds = true
}

// Clear removes all cells from the GridMap.
func (g *GridMap) Clear() {
	if g == nil {
		return
	}
	clear(g.chunks)
	g.count = 0
}

// Count returns the number of occupied cells in the GridMap.
func (g *GridMap) Count() int {
	if g == nil {
		return 0
	}
	return g.count
}

// Cell returns the GridCell at coordinate c, or (GridCell{}, false) if empty.
func (g *GridMap) Cell(c GridCoord) (GridCell, bool) {
	if g == nil || len(g.chunks) == 0 {
		return GridCell{}, false
	}
	ch := g.chunks[chunkKeyFor(c)]
	if ch == nil {
		return GridCell{}, false
	}
	cell, ok := ch.cells[c]
	return cell, ok
}

// EachCell calls fn for every occupied cell in the GridMap until fn returns
// false or all cells have been visited.
func (g *GridMap) EachCell(fn func(c GridCoord, cell GridCell) bool) {
	if g == nil || fn == nil || g.count == 0 {
		return
	}
	for _, ch := range g.chunks {
		for c, cell := range ch.cells {
			if !fn(c, cell) {
				return
			}
		}
	}
}

// FillBox sets every cell in the inclusive coordinate box [minC, maxC] to
// tileID with orientation orient. Component order is normalized automatically
// if any minC axis exceeds maxC. Setting tileID to 0 clears the box.
func (g *GridMap) FillBox(minC, maxC GridCoord, tileID uint16, orient uint8) {
	if g == nil {
		return
	}
	x0, x1 := min(minC.X, maxC.X), max(minC.X, maxC.X)
	y0, y1 := min(minC.Y, maxC.Y), max(minC.Y, maxC.Y)
	z0, z1 := min(minC.Z, maxC.Z), max(minC.Z, maxC.Z)
	for y := y0; y <= y1; y++ {
		for z := z0; z <= z1; z++ {
			for x := x0; x <= x1; x++ {
				g.SetCell(GridCoord{X: x, Y: y, Z: z}, tileID, orient)
			}
		}
	}
}

func (g *GridMap) localCellBounds(c GridCoord) math3d.AABB {
	lo := math3d.Vec3{
		X: float32(c.X) * g.CellSize.X,
		Y: float32(c.Y) * g.CellSize.Y,
		Z: float32(c.Z) * g.CellSize.Z,
	}
	return math3d.AABB{
		Min: lo,
		Max: lo.Add(g.CellSize),
	}
}

// CellBounds returns the world-space axis-aligned bounding box of cell c.
func (g *GridMap) CellBounds(c GridCoord) math3d.AABB {
	b := g.localCellBounds(c)
	return math3d.AABB{
		Min: b.Min.Add(g.Origin),
		Max: b.Max.Add(g.Origin),
	}
}

func (g *GridMap) localCellTransform(c GridCoord, orient uint8) math3d.Mat4 {
	m := GridOrientationMat4(orient)
	m[12] = (float32(c.X) + 0.5) * g.CellSize.X
	m[13] = (float32(c.Y) + 0.5) * g.CellSize.Y
	m[14] = (float32(c.Z) + 0.5) * g.CellSize.Z
	return m
}

// CellTransform returns the world-space transform matrix placing a tile at the
// center of cell c rotated, and for orientations 24..47 mirrored, by orient.
func (g *GridMap) CellTransform(c GridCoord, orient uint8) math3d.Mat4 {
	m := g.localCellTransform(c, orient)
	m[12] += g.Origin.X
	m[13] += g.Origin.Y
	m[14] += g.Origin.Z
	return m
}

func (g *GridMap) localTileBounds(c GridCoord, cell GridCell, def MeshTileDef, hasDef bool) math3d.AABB {
	if hasDef {
		xform := g.localCellTransform(c, cell.Orientation)
		b := math3d.AABBEmpty()
		if !def.LocalBounds.Empty() {
			b = def.LocalBounds.Transform(xform)
		}
		for _, cb := range def.ColliderBoxes {
			if !cb.Empty() {
				b = b.Union(cb.Transform(xform))
			}
		}
		if !b.Empty() {
			return b
		}
	}
	return g.localCellBounds(c)
}

func (g *GridMap) chunkWorldBounds(ch *gridChunk) math3d.AABB {
	if rev := g.Library.Revision(); rev != g.libRevision {
		g.libRevision = rev
		for _, other := range g.chunks {
			other.dirtyBounds = true
		}
	}
	if ch.dirtyBounds {
		b := math3d.AABBEmpty()
		for c, cell := range ch.cells {
			def, hasDef := g.Library.Get(cell.TileID)
			b = b.Union(g.localTileBounds(c, cell, def, hasDef))
		}
		ch.localBounds = b
		ch.dirtyBounds = false
	}
	if ch.localBounds.Empty() {
		return ch.localBounds
	}
	return math3d.AABB{
		Min: ch.localBounds.Min.Add(g.Origin),
		Max: ch.localBounds.Max.Add(g.Origin),
	}
}

// Bounds returns the tight world-space AABB enclosing all occupied cells.
func (g *GridMap) Bounds() math3d.AABB {
	if g == nil || g.count == 0 {
		return math3d.AABBEmpty()
	}
	out := math3d.AABBEmpty()
	for _, ch := range g.chunks {
		out = out.Union(g.chunkWorldBounds(ch))
	}
	return out
}

// CollisionBoxesIn returns all world-space collider AABBs from occupied cells
// that intersect region. Tiles with no ColliderBoxes emit no collision boxes.
func (g *GridMap) CollisionBoxesIn(region math3d.AABB) []math3d.AABB {
	if g == nil || g.count == 0 || g.Library == nil || region.Empty() {
		return nil
	}
	var out []math3d.AABB
	for _, ch := range g.chunks {
		if !g.chunkWorldBounds(ch).Intersects(region) {
			continue
		}
		for c, cell := range ch.cells {
			def, ok := g.Library.Get(cell.TileID)
			if !ok || len(def.ColliderBoxes) == 0 {
				continue
			}
			xform := g.CellTransform(c, cell.Orientation)
			for _, localBox := range def.ColliderBoxes {
				if localBox.Empty() {
					continue
				}
				worldBox := localBox.Transform(xform)
				if worldBox.Intersects(region) {
					out = append(out, worldBox)
				}
			}
		}
	}
	return out
}

type chunkRayCandidate struct {
	chunk *gridChunk
	tMin  float32
}

// Raycast intersects ray with occupied cells up to maxDist (in world-space
// Euclidean units; ray.Dir need not be unit-length). For each cell, Raycast
// tests its transformed ColliderBoxes when present, falling back to its
// transformed LocalBounds or CellBounds so non-colliding tiles remain pickable.
func (g *GridMap) Raycast(ray math3d.Ray, maxDist float32) (GridHit, bool) {
	if g == nil || g.count == 0 || maxDist < 0 {
		return GridHit{}, false
	}
	dirLen := ray.Dir.Len()
	if dirLen < 1e-7 {
		return GridHit{}, false
	}
	unitRay := math3d.Ray{
		Origin: ray.Origin,
		Dir:    ray.Dir.Scale(1 / dirLen),
	}

	var candidates [32]chunkRayCandidate
	hits := candidates[:0]
	for _, ch := range g.chunks {
		wb := g.chunkWorldBounds(ch)
		tMin, _, ok := unitRay.IntersectAABB(wb)
		if !ok || tMin > maxDist {
			continue
		}
		hits = append(hits, chunkRayCandidate{chunk: ch, tMin: tMin})
	}
	if len(hits) == 0 {
		return GridHit{}, false
	}
	if len(hits) > 1 {
		slices.SortFunc(hits, func(a, b chunkRayCandidate) int {
			if a.tMin < b.tMin {
				return -1
			}
			if a.tMin > b.tMin {
				return 1
			}
			return 0
		})
	}

	var best GridHit
	bestT := maxDist + 1
	found := false

	testBox := func(c GridCoord, cell GridCell, b math3d.AABB) {
		t, normal, ok := rayIntersectAABBWithNormal(unitRay, b)
		if ok && t <= maxDist && t < bestT {
			bestT = t
			found = true
			best = GridHit{
				Coord:    c,
				Cell:     cell,
				Point:    unitRay.At(t),
				Normal:   normal,
				Distance: t,
			}
		}
	}

	for _, cand := range hits {
		if found && cand.tMin > bestT {
			break
		}
		for c, cell := range cand.chunk.cells {
			def, hasDef := g.Library.Get(cell.TileID)
			if hasDef && len(def.ColliderBoxes) > 0 {
				xform := g.CellTransform(c, cell.Orientation)
				for _, lb := range def.ColliderBoxes {
					if !lb.Empty() {
						testBox(c, cell, lb.Transform(xform))
					}
				}
				continue
			}
			if hasDef && !def.LocalBounds.Empty() {
				xform := g.CellTransform(c, cell.Orientation)
				testBox(c, cell, def.LocalBounds.Transform(xform))
				continue
			}
			testBox(c, cell, g.CellBounds(c))
		}
	}

	return best, found
}

// appendInstance adds xform to the batch of out drawing meshID with materialID, starting the batch (and reusing a slot past len(out)) when it is new, and returns out.
func (g *GridMap) appendInstance(out []GridInstanceBatch, meshID, materialID uint32, xform math3d.Mat4) []GridInstanceBatch {
	key := gridBatchKey{meshID: meshID, materialID: materialID}
	idx, exists := g.batchIndex[key]
	if !exists {
		idx = len(out)
		if idx < cap(out) {
			out = out[:idx+1]
			out[idx].MeshID = meshID
			out[idx].MaterialID = materialID
			out[idx].Transforms = out[idx].Transforms[:0]
		} else {
			out = append(out, GridInstanceBatch{
				MeshID:     meshID,
				MaterialID: materialID,
			})
		}
		g.batchIndex[key] = idx
	}
	out[idx].Transforms = append(out[idx].Transforms, xform)
	return out
}

func rayIntersectAABBWithNormal(unitRay math3d.Ray, b math3d.AABB) (float32, math3d.Vec3, bool) {
	if b.Empty() {
		return 0, math3d.Vec3{}, false
	}
	t0 := float32(math.Inf(-1))
	t1 := float32(math.Inf(1))
	var hitAxis int
	var hitSign float32

	checkAxis := func(origin, dir, bMin, bMax float32, axis int) bool {
		if dir == 0 {
			return origin >= bMin && origin <= bMax
		}
		invD := 1 / dir
		near := (bMin - origin) * invD
		far := (bMax - origin) * invD
		sign := float32(-1)
		if near > far {
			near, far = far, near
			sign = 1
		}
		if near > t0 {
			t0 = near
			hitAxis = axis
			hitSign = sign
		}
		if far < t1 {
			t1 = far
		}
		return t0 <= t1
	}

	if !checkAxis(unitRay.Origin.X, unitRay.Dir.X, b.Min.X, b.Max.X, 0) {
		return 0, math3d.Vec3{}, false
	}
	if !checkAxis(unitRay.Origin.Y, unitRay.Dir.Y, b.Min.Y, b.Max.Y, 1) {
		return 0, math3d.Vec3{}, false
	}
	if !checkAxis(unitRay.Origin.Z, unitRay.Dir.Z, b.Min.Z, b.Max.Z, 2) {
		return 0, math3d.Vec3{}, false
	}
	if t1 < 0 {
		return 0, math3d.Vec3{}, false
	}
	if t0 < 0 {
		return 0, unitRay.Dir.Neg(), true
	}
	var normal math3d.Vec3
	switch hitAxis {
	case 0:
		normal.X = hitSign
	case 1:
		normal.Y = hitSign
	case 2:
		normal.Z = hitSign
	}
	return t0, normal, true
}

// BuildInstances gathers world transforms for all visible occupied cells, grouped into instanced draw batches by (MeshID, MaterialID). A tile with Parts adds one transform per part, the cell's transform times the part's.
//
// If frustum is non-nil, chunks and cells outside the view frustum are culled. To avoid steady-state heap allocations, callers can pass back the slice returned from the previous frame; its batch slots and Transforms backing arrays are reused in place.
func (g *GridMap) BuildInstances(frustum *math3d.Frustum, out []GridInstanceBatch) []GridInstanceBatch {
	out = out[:0]
	if g == nil || g.count == 0 || g.Library == nil {
		return out
	}
	if g.batchIndex == nil {
		g.batchIndex = make(map[gridBatchKey]int)
	} else {
		clear(g.batchIndex)
	}

	for _, ch := range g.chunks {
		if frustum != nil && !frustum.IntersectsAABB(g.chunkWorldBounds(ch)) {
			continue
		}
		for c, cell := range ch.cells {
			def, ok := g.Library.Get(cell.TileID)
			if !ok {
				continue
			}
			xform := g.CellTransform(c, cell.Orientation)
			if frustum != nil {
				var wb math3d.AABB
				if !def.LocalBounds.Empty() {
					wb = def.LocalBounds.Transform(xform)
				} else {
					wb = g.CellBounds(c)
				}
				if !frustum.IntersectsAABB(wb) {
					continue
				}
			}

			if len(def.Parts) == 0 {
				out = g.appendInstance(out, def.MeshID, def.MaterialID, xform)
				continue
			}
			for _, part := range def.Parts {
				out = g.appendInstance(out, part.MeshID, part.MaterialID, xform.Mul(part.Transform))
			}
		}
	}

	if len(out) > 1 {
		slices.SortFunc(out, func(a, b GridInstanceBatch) int {
			if a.MeshID != b.MeshID {
				if a.MeshID < b.MeshID {
					return -1
				}
				return 1
			}
			if a.MaterialID < b.MaterialID {
				return -1
			}
			if a.MaterialID > b.MaterialID {
				return 1
			}
			return 0
		})
	}
	return out
}
