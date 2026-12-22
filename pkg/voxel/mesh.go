package voxel

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

// UVMode controls how texture coordinates are assigned to merged voxel quads.
type UVMode uint8

const (
	// UVWorld spans UVs from (0, 0) to (width, height) in voxel units so
	// repeating textures tile seamlessly across greedy-merged quads.
	UVWorld UVMode = iota
	// UVUnit assigns [0, 1] x [0, 1] UVs to each quad regardless of size.
	UVUnit
)

// MeshOptions configures greedy chunk meshing.
// The zero value enables greedy meshing, cross-chunk neighbor culling,
// chunk-local vertex positions, and tiling UVWorld coordinates.
type MeshOptions struct {
	// AmbientOcclusion computes per-vertex Minecraft-style ambient occlusion
	// levels (0..3) in ChunkMesh.AO and flips quad diagonals to avoid
	// interpolation artifacts. Faces merge only when all four AO corners match.
	AmbientOcclusion bool
	// Lighting samples per-voxel sky and block light levels (0..15) across chunk
	// boundaries into ChunkMesh.SkyLight, ChunkMesh.BlockLight, and linear RGBA
	// vertex colors in ChunkMesh.Colors (returned by ChunkMesh.VertexColors).
	// Greedy meshing merges faces only when lighting matches.
	Lighting bool
	// SmoothLighting enables 4-voxel corner light averaging when Lighting is
	// true, eliminating per-block lighting stair-steps across faces and chunk
	// boundaries. Ignored when Lighting is false.
	SmoothLighting bool
	// LightStyle controls how sky light, block light, and ambient occlusion
	// combine into ChunkMesh.Colors when Lighting is true. The zero value uses
	// [DefaultLightStyle].
	LightStyle LightStyle
	// WorldSpace offsets emitted vertex positions by ChunkMesh.Origin so the
	// mesh can be drawn with an identity model transform. When false (default),
	// positions are chunk-local in [0, ChunkSize*VoxelSize].
	WorldSpace bool
	// DisableGreedy emits one quad per visible voxel face without merging
	// coplanar neighbors. Useful for comparison benchmarks and debugging.
	DisableGreedy bool
	// IgnoreNeighbors treats voxels outside the chunk as Air instead of
	// sampling neighboring chunks for face culling, ambient occlusion, and
	// lighting.
	IgnoreNeighbors bool
	// UVMode controls quad UV scaling (default UVWorld).
	UVMode UVMode
	// LODLevel selects the downsampling level for distant chunk meshing:
	// 0 = full 1:1 resolution (default), 1 = 2x, 2 = 4x, 3 = 8x.
	// Clamped to [MaxLODLevel] and ChunkSize.
	LODLevel uint8
	// SkirtDepth sets the world-space height of boundary skirt quads emitted
	// around outer chunk edges when LODLevel > 0 to eliminate T-junction cracks.
	// Zero defaults to one LOD cell height (LODStep(LODLevel) * VoxelSize).
	SkirtDepth float32
	// DisableSkirts suppresses boundary skirt quads on LOD > 0 meshes.
	DisableSkirts bool
}

// SubMesh describes a contiguous index range in [ChunkMesh.Mesh] sharing one
// [BlockDef.MaterialID].
type SubMesh struct {
	MaterialID uint32
	FirstIndex uint32
	IndexCount uint32
}

// ChunkMesh holds the triangulated geometry generated for one chunk. Mesh is a
// [mesh3d.Mesh], the same type as render3d.Mesh, so it uploads with
// render3d.UploadMesh; for vertex light and AO shading, build a
// render3d.ColoredMesh from Mesh and [ChunkMesh.VertexColors].
type ChunkMesh struct {
	// Coord is the chunk's grid coordinate.
	Coord ChunkCoord
	// Origin is the world-space minimum corner of the chunk.
	Origin math3d.Vec3
	// Bounds is the tight axis-aligned bounding box of Mesh.Positions, or
	// math3d.AABBEmpty when the chunk emitted no faces.
	Bounds math3d.AABB
	// Mesh holds CCW front-facing indexed triangle geometry compatible with
	// render3d.UploadMesh.
	Mesh mesh3d.Mesh
	// SubMeshes partitions Mesh.Indices by BlockDef.MaterialID in ascending
	// MaterialID order.
	SubMeshes []SubMesh
	// AO holds per-vertex ambient occlusion levels in [0, 3] (3 = unoccluded,
	// 0 = fully occluded) when MeshOptions.AmbientOcclusion is true; nil otherwise.
	AO []uint8
	// SkyLight holds per-vertex sky light levels in [0, 15] when
	// MeshOptions.Lighting is true; nil otherwise.
	SkyLight []uint8
	// BlockLight holds per-vertex effective block light levels in [0, 15]
	// (the maximum of scalar block light and any colored RGB channel) when
	// MeshOptions.Lighting is true; nil otherwise.
	BlockLight []uint8
	// BlockLightRGB holds per-vertex 12-bit colored RGB block light (each
	// channel in [0, 15]) when MeshOptions.Lighting is true; nil otherwise.
	BlockLightRGB [][3]uint8
	// Colors holds per-vertex linear RGBA shading colors combining sky light, block light, RGB block light, and AO when MeshOptions.Lighting is true, and nil otherwise unless a registered block sets BlockDef.Color: then every vertex holds its lighting and AO shading (or its AO alone, or white) multiplied by its block's color.
	Colors []math3d.Vec4
	// LODLevel is the effective LOD level (0..3) used to generate this mesh.
	LODLevel uint8
	// QuadCount is the number of emitted quads (len(Mesh.Indices) / 6).
	QuadCount int
}

// Empty reports whether the chunk produced no visible triangles.
func (cm ChunkMesh) Empty() bool {
	return len(cm.Mesh.Positions) == 0
}

// VertexColors returns per-vertex linear RGBA shading colors for Mesh, such as
// the Colors of a render3d.ColoredMesh uploaded with render3d.UploadColoredMesh.
//
// When [ChunkMesh.Colors] is populated (from MeshOptions.Lighting or a block's BlockDef.Color), it is returned directly. Otherwise, if [ChunkMesh.AO] is populated, grayscale linear AO colors are generated; if neither is populated, it returns nil (which render3d uploads as linear white).
func (cm ChunkMesh) VertexColors() []math3d.Vec4 {
	if len(cm.Colors) > 0 {
		return cm.Colors
	}
	if len(cm.AO) == 0 || len(cm.AO) != len(cm.Mesh.Positions) {
		return nil
	}
	colors := make([]math3d.Vec4, len(cm.AO))
	for i, ao := range cm.AO {
		f := AOFactor(ao)
		colors[i] = math3d.Vec4{X: f, Y: f, Z: f, W: 1}
	}
	return colors
}

// AOFactor converts a discrete ambient occlusion level (0..3) into a linear
// brightness multiplier in [0.25, 1.0].
func AOFactor(level uint8) float32 {
	switch level {
	case 0:
		return 0.25
	case 1:
		return 0.5
	case 2:
		return 0.75
	default:
		return 1.0
	}
}

const fastMatBucketCount = 64

// Mesher builds chunk meshes using reusable scratch buffers so incremental
// per-frame remeshing avoids temporary working-set allocations.
// A Mesher is not safe for concurrent use by multiple goroutines; give each
// worker its own Mesher.
type Mesher struct {
	padSize      int
	padded       []BlockID
	opaque       []bool
	paddedLight  []uint8
	paddedRGB    []uint16
	hasPaddedRGB bool
	hasNonCube   bool
	mask         []uint64
	maskRGB      []uint64
	yMin, yMax   int

	// Reusable per-material index buckets (fast direct slice for materialID < 64).
	matFast    [fastMatBucketCount][]uint32
	matIndices map[uint32][]uint32
	matOrder   []uint32

	// Reusable vertex attribute scratch slices to avoid slice-growth reallocations per chunk.
	posBuf  []math3d.Vec3
	normBuf []math3d.Vec3
	uvBuf   []math3d.Vec2
	aoBuf   []uint8
	skyBuf  []uint8
	blkBuf  []uint8
	rgbBuf  [][3]uint8
	colBuf  []math3d.Vec4

	// colored reports that the chunk being meshed belongs to a world whose registry has a block with a Color, so every emitted vertex gets a color in colBuf even without Lighting; worlds without block colors mesh exactly as before.
	colored bool
}

// NewMesher returns a reusable Mesher.
func NewMesher() *Mesher {
	return &Mesher{}
}

func (m *Mesher) ensureScratch(gridSize int, needLight, needRGB bool) {
	p := gridSize + 2
	if m.padSize != p {
		m.padSize = p
		m.padded = make([]BlockID, p*p*p)
		m.opaque = make([]bool, p*p*p)
		m.paddedLight = nil
		m.paddedRGB = nil
		m.mask = make([]uint64, gridSize*gridSize)
		m.maskRGB = nil
	}
	if needLight && len(m.paddedLight) != p*p*p {
		m.paddedLight = make([]uint8, p*p*p)
	}
	if needLight && needRGB {
		if len(m.paddedRGB) != p*p*p {
			m.paddedRGB = make([]uint16, p*p*p)
		}
		if len(m.maskRGB) != gridSize*gridSize {
			m.maskRGB = make([]uint64, gridSize*gridSize)
		}
	}
}

func (m *Mesher) getMatBucket(matID uint32) []uint32 {
	if matID < fastMatBucketCount {
		return m.matFast[matID]
	}
	if m.matIndices == nil {
		return nil
	}
	return m.matIndices[matID]
}

func (m *Mesher) setMatBucket(matID uint32, b []uint32) {
	if matID < fastMatBucketCount {
		m.matFast[matID] = b
		return
	}
	if m.matIndices == nil {
		m.matIndices = make(map[uint32][]uint32)
	}
	m.matIndices[matID] = b
}

// MeshChunk builds a [ChunkMesh] for the chunk at cc in w.
// If cc does not exist or has no visible faces, MeshChunk returns an empty
// ChunkMesh with Coord and Origin populated.
func (m *Mesher) MeshChunk(w *World, cc ChunkCoord, opts MeshOptions) ChunkMesh {
	origin := w.ChunkWorldOrigin(cc)
	out := ChunkMesh{
		Coord:  cc,
		Origin: origin,
		Bounds: math3d.AABBEmpty(),
	}
	if w == nil {
		return out
	}
	ch := w.chunks[cc]
	if ch == nil || ch.nonAir == 0 {
		return out
	}

	n := w.chunkSize
	effLOD, step := effectiveLODLevel(opts.LODLevel, n)
	out.LODLevel = effLOD
	needRGB := w.rgbChunkCount > 0

	gn := n / step
	cellVS := float32(step) * w.voxelSize
	m.ensureScratch(gn, opts.Lighting, needRGB)
	if effLOD > 0 {
		m.fillPaddedLOD(w, ch, gn, step, opts)
	} else {
		m.fillPadded(w, ch, opts)
	}

	var baseOffset math3d.Vec3
	if opts.WorldSpace {
		baseOffset = origin
	}

	// Clear only previously used per-material buckets without freeing backing arrays.
	for _, matID := range m.matOrder {
		if matID < fastMatBucketCount {
			m.matFast[matID] = m.matFast[matID][:0]
		} else if m.matIndices != nil {
			m.matIndices[matID] = m.matIndices[matID][:0]
		}
	}
	m.matOrder = m.matOrder[:0]

	m.posBuf = m.posBuf[:0]
	m.normBuf = m.normBuf[:0]
	m.uvBuf = m.uvBuf[:0]
	m.aoBuf = m.aoBuf[:0]
	m.skyBuf = m.skyBuf[:0]
	m.blkBuf = m.blkBuf[:0]
	m.rgbBuf = m.rgbBuf[:0]
	m.colBuf = m.colBuf[:0]
	m.colored = w.registry != nil && w.registry.anyColor

	emitSkirts := effLOD > 0 && !opts.DisableSkirts
	skirtDepth := opts.SkirtDepth
	if emitSkirts && (math.IsNaN(float64(skirtDepth)) || math.IsInf(float64(skirtDepth), 0) || skirtDepth <= 0) {
		skirtDepth = cellVS
	}

	// Sweep each of the 6 face directions.
	for face := range Face(FaceCount) {
		m.meshFaceDir(w, face, gn, cellVS, float32(step), baseOffset, opts, effLOD == 0, emitSkirts, skirtDepth)
	}

	// Emit non-cube block shapes at full resolution (LOD 0).
	if effLOD == 0 && m.hasNonCube {
		m.meshNonCubeBlocks(w, ch, n, w.voxelSize, baseOffset, opts)
	}

	nv := len(m.posBuf)
	if nv == 0 {
		return out
	}

	// Copy vertex attributes into exact-sized output slices (1 alloc per slice instead of repeated doubling).
	positions := make([]math3d.Vec3, nv)
	copy(positions, m.posBuf)
	normals := make([]math3d.Vec3, nv)
	copy(normals, m.normBuf)
	uvs := make([]math3d.Vec2, nv)
	copy(uvs, m.uvBuf)

	var aos, skyLights, blockLights []uint8
	var blockLightRGB [][3]uint8
	var colors []math3d.Vec4
	if len(m.aoBuf) > 0 {
		aos = make([]uint8, len(m.aoBuf))
		copy(aos, m.aoBuf)
	}
	if len(m.skyBuf) > 0 {
		skyLights = make([]uint8, len(m.skyBuf))
		copy(skyLights, m.skyBuf)
		blockLights = make([]uint8, len(m.blkBuf))
		copy(blockLights, m.blkBuf)
		blockLightRGB = make([][3]uint8, len(m.rgbBuf))
		copy(blockLightRGB, m.rgbBuf)
	}
	if len(m.colBuf) > 0 {
		colors = make([]math3d.Vec4, len(m.colBuf))
		copy(colors, m.colBuf)
	}

	// Build contiguous Mesh.Indices ordered by ascending MaterialID.
	totalIndices := 0
	for _, matID := range m.matOrder {
		totalIndices += len(m.getMatBucket(matID))
	}
	if len(m.matOrder) > 1 {
		slices.Sort(m.matOrder)
	}

	indices := make([]uint32, 0, totalIndices)
	subMeshes := make([]SubMesh, 0, len(m.matOrder))
	for _, matID := range m.matOrder {
		bucket := m.getMatBucket(matID)
		if len(bucket) == 0 {
			continue
		}
		subMeshes = append(subMeshes, SubMesh{
			MaterialID: matID,
			FirstIndex: uint32(len(indices)),
			IndexCount: uint32(len(bucket)),
		})
		indices = append(indices, bucket...)
	}

	mesh := mesh3d.Mesh{
		Positions: positions,
		Normals:   normals,
		UVs:       uvs,
		Indices:   indices,
	}
	out.Mesh = mesh
	out.Bounds = mesh.Bounds()
	out.SubMeshes = subMeshes
	out.AO = aos
	out.SkyLight = skyLights
	out.BlockLight = blockLights
	out.BlockLightRGB = blockLightRGB
	out.Colors = colors
	out.QuadCount = len(indices) / 6
	return out
}

// RemeshDirty meshes every chunk currently marked dirty in w in deterministic
// [CompareChunkCoords] order, clears their dirty flags, and returns the
// rebuilt [ChunkMesh] list. Chunks that became completely empty still appear
// in the result with Empty()==true so callers can discard stale GPU meshes.
func (m *Mesher) RemeshDirty(w *World, opts MeshOptions) []ChunkMesh {
	if w == nil || len(w.dirty) == 0 {
		return nil
	}
	coords := w.DirtyChunks()
	out := make([]ChunkMesh, len(coords))
	for i, cc := range coords {
		out[i] = m.MeshChunk(w, cc, opts)
		w.ClearDirty(cc)
	}
	return out
}

// MeshChunk is a convenience wrapper around [Mesher.MeshChunk] for one-off builds.
// For repeated per-frame remeshing, keep a reusable [Mesher].
func (w *World) MeshChunk(cc ChunkCoord, opts MeshOptions) ChunkMesh {
	return NewMesher().MeshChunk(w, cc, opts)
}

// RemeshDirty is a convenience wrapper around [Mesher.RemeshDirty].
func (w *World) RemeshDirty(opts MeshOptions) []ChunkMesh {
	return NewMesher().RemeshDirty(w, opts)
}

func (m *Mesher) padIdx(px, py, pz int) int {
	p := m.padSize
	return (py*p+pz)*p + px
}

func (m *Mesher) fillPadded(w *World, ch *Chunk, opts MeshOptions) {
	n := w.chunkSize
	p := m.padSize
	reg := w.registry
	cc := ch.coord

	clear(m.padded)
	clear(m.opaque)
	m.hasNonCube = false
	m.hasPaddedRGB = false
	if opts.Lighting {
		for i := range m.paddedLight {
			m.paddedLight[i] = defaultLightByte
		}
		if len(m.paddedRGB) > 0 {
			clear(m.paddedRGB)
		}
	}

	// Copy interior N x N x N block (and optionally light) data row by row,
	// tracking the tight [yMin, yMax] non-air layer range for early slice skipping.
	var fast []blockEntry
	if reg != nil {
		fast = reg.fast
	}
	fastLen := len(fast)
	padded := m.padded
	opaque := m.opaque
	yMin, yMax := n, -1
	hasChunkRGB := opts.Lighting && ch.rgbLight != nil
	if hasChunkRGB {
		m.hasPaddedRGB = true
	}

	for ly := range n {
		py := ly + 1
		rowHasNonAir := false
		for lz := range n {
			pz := lz + 1
			srcOff := (ly*n + lz) * n
			dstOff := (py*p+pz)*p + 1
			dstRow := padded[dstOff : dstOff+n]
			ch.blocks.unpackRow(srcOff, n, dstRow)
			if opts.Lighting {
				copy(m.paddedLight[dstOff:dstOff+n], ch.light[srcOff:srcOff+n])
				if hasChunkRGB {
					copy(m.paddedRGB[dstOff:dstOff+n], ch.rgbLight[srcOff:srcOff+n])
				}
			}
			opRow := opaque[dstOff : dstOff+n]
			for lx, id := range dstRow {
				if id != Air {
					rowHasNonAir = true
					if int(id) >= fastLen {
						opRow[lx] = true
					} else {
						e := fast[id]
						if e.flags&flagNonCube != 0 {
							m.hasNonCube = true
						}
						opRow[lx] = e.flags&flagRegistered == 0 || e.flags&(flagTransparent|flagNonCube) == 0
					}
				}
			}
		}
		if rowHasNonAir {
			if ly < yMin {
				yMin = ly
			}
			yMax = ly
		}
	}
	m.yMin = yMin
	m.yMax = yMax

	if opts.IgnoreNeighbors {
		return
	}

	// Copy the 6 face-adjacent slabs (always needed for cross-chunk face culling).
	if nb := w.chunks[cc.Add(ChunkCoord{X: -1})]; nb != nil && nb.nonAir > 0 {
		for ly := range n {
			for lz := range n {
				m.setPad(0, ly+1, lz+1, nb.getUnchecked(n-1, ly, lz), reg)
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{X: 1})]; nb != nil && nb.nonAir > 0 {
		for ly := range n {
			for lz := range n {
				m.setPad(n+1, ly+1, lz+1, nb.getUnchecked(0, ly, lz), reg)
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Y: -1})]; nb != nil && nb.nonAir > 0 {
		for lz := range n {
			for lx := range n {
				m.setPad(lx+1, 0, lz+1, nb.getUnchecked(lx, n-1, lz), reg)
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Y: 1})]; nb != nil && nb.nonAir > 0 {
		for lz := range n {
			for lx := range n {
				m.setPad(lx+1, n+1, lz+1, nb.getUnchecked(lx, 0, lz), reg)
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Z: -1})]; nb != nil && nb.nonAir > 0 {
		for ly := range n {
			for lx := range n {
				m.setPad(lx+1, ly+1, 0, nb.getUnchecked(lx, ly, n-1), reg)
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Z: 1})]; nb != nil && nb.nonAir > 0 {
		for ly := range n {
			for lx := range n {
				m.setPad(lx+1, ly+1, n+1, nb.getUnchecked(lx, ly, 0), reg)
			}
		}
	}

	if opts.Lighting {
		m.fillPaddedLightNeighbors(w, cc, n, opts.SmoothLighting)
	}

	if !opts.AmbientOcclusion && !(opts.Lighting && opts.SmoothLighting) && !m.hasNonCube {
		return
	}

	// Copy the 12 edge strips and 8 corners for seamless cross-chunk AO and smooth lighting.
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, n)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, n)
			if nb := w.chunks[cc.Add(ChunkCoord{X: dx, Y: dy})]; nb != nil && nb.nonAir > 0 {
				for lz := range n {
					m.setPad(px, py, lz+1, nb.getUnchecked(nlx, nly, lz), reg)
				}
			}
		}
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, n)
			if nb := w.chunks[cc.Add(ChunkCoord{X: dx, Z: dz})]; nb != nil && nb.nonAir > 0 {
				for ly := range n {
					m.setPad(px, ly+1, pz, nb.getUnchecked(nlx, ly, nlz), reg)
				}
			}
		}
	}
	for _, dy := range [2]int{-1, 1} {
		py, nly := padSide(dy, n)
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, n)
			if nb := w.chunks[cc.Add(ChunkCoord{Y: dy, Z: dz})]; nb != nil && nb.nonAir > 0 {
				for lx := range n {
					m.setPad(lx+1, py, pz, nb.getUnchecked(lx, nly, nlz), reg)
				}
			}
		}
	}
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, n)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, n)
			for _, dz := range [2]int{-1, 1} {
				pz, nlz := padSide(dz, n)
				if nb := w.chunks[cc.Add(ChunkCoord{X: dx, Y: dy, Z: dz})]; nb != nil && nb.nonAir > 0 {
					m.setPad(px, py, pz, nb.getUnchecked(nlx, nly, nlz), reg)
				}
			}
		}
	}
}

func (w *World) chunkLightSlice(cc ChunkCoord) []uint8 {
	if ch := w.chunks[cc]; ch != nil {
		return ch.light
	}
	if al := w.airLight[cc]; al != nil {
		return al.light
	}
	return nil
}

func (w *World) chunkRGBSlice(cc ChunkCoord) []uint16 {
	if ch := w.chunks[cc]; ch != nil {
		return ch.rgbLight
	}
	if al := w.airLight[cc]; al != nil {
		return al.rgbLight
	}
	return nil
}

func (m *Mesher) fillPaddedLightNeighbors(w *World, cc ChunkCoord, n int, smooth bool) {
	origin := w.ChunkOrigin(cc)
	atBottom := w.hasMinChunkY && cc.Y == w.minChunkY
	checkRGB := w.rgbChunkCount > 0

	// 6 face-adjacent light slabs.
	if ls := w.chunkLightSlice(cc.Add(ChunkCoord{X: -1})); ls != nil {
		for ly := range n {
			for lz := range n {
				m.paddedLight[m.padIdx(0, ly+1, lz+1)] = ls[(ly*n+lz)*n+(n-1)]
			}
		}
	}
	if checkRGB {
		if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{X: -1})); rs != nil {
			m.hasPaddedRGB = true
			for ly := range n {
				for lz := range n {
					m.paddedRGB[m.padIdx(0, ly+1, lz+1)] = rs[(ly*n+lz)*n+(n-1)]
				}
			}
		}
	}
	if ls := w.chunkLightSlice(cc.Add(ChunkCoord{X: 1})); ls != nil {
		for ly := range n {
			for lz := range n {
				m.paddedLight[m.padIdx(n+1, ly+1, lz+1)] = ls[(ly*n+lz)*n]
			}
		}
	}
	if checkRGB {
		if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{X: 1})); rs != nil {
			m.hasPaddedRGB = true
			for ly := range n {
				for lz := range n {
					m.paddedRGB[m.padIdx(n+1, ly+1, lz+1)] = rs[(ly*n+lz)*n]
				}
			}
		}
	}
	if atBottom {
		for lz := range n {
			for lx := range n {
				m.paddedLight[m.padIdx(lx+1, 0, lz+1)] = w.lightByteAt(BlockCoord{
					X: origin.X + lx,
					Y: origin.Y - 1,
					Z: origin.Z + lz,
				})
			}
		}
	} else if ls := w.chunkLightSlice(cc.Add(ChunkCoord{Y: -1})); ls != nil {
		for lz := range n {
			for lx := range n {
				m.paddedLight[m.padIdx(lx+1, 0, lz+1)] = ls[((n-1)*n+lz)*n+lx]
			}
		}
	}
	if checkRGB {
		if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{Y: -1})); rs != nil {
			m.hasPaddedRGB = true
			for lz := range n {
				for lx := range n {
					m.paddedRGB[m.padIdx(lx+1, 0, lz+1)] = rs[((n-1)*n+lz)*n+lx]
				}
			}
		}
	}
	if ls := w.chunkLightSlice(cc.Add(ChunkCoord{Y: 1})); ls != nil {
		for lz := range n {
			for lx := range n {
				m.paddedLight[m.padIdx(lx+1, n+1, lz+1)] = ls[lz*n+lx]
			}
		}
	}
	if checkRGB {
		if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{Y: 1})); rs != nil {
			m.hasPaddedRGB = true
			for lz := range n {
				for lx := range n {
					m.paddedRGB[m.padIdx(lx+1, n+1, lz+1)] = rs[lz*n+lx]
				}
			}
		}
	}
	if ls := w.chunkLightSlice(cc.Add(ChunkCoord{Z: -1})); ls != nil {
		for ly := range n {
			for lx := range n {
				m.paddedLight[m.padIdx(lx+1, ly+1, 0)] = ls[(ly*n+(n-1))*n+lx]
			}
		}
	}
	if checkRGB {
		if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{Z: -1})); rs != nil {
			m.hasPaddedRGB = true
			for ly := range n {
				for lx := range n {
					m.paddedRGB[m.padIdx(lx+1, ly+1, 0)] = rs[(ly*n+(n-1))*n+lx]
				}
			}
		}
	}
	if ls := w.chunkLightSlice(cc.Add(ChunkCoord{Z: 1})); ls != nil {
		for ly := range n {
			for lx := range n {
				m.paddedLight[m.padIdx(lx+1, ly+1, n+1)] = ls[(ly*n)*n+lx]
			}
		}
	}
	if checkRGB {
		if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{Z: 1})); rs != nil {
			m.hasPaddedRGB = true
			for ly := range n {
				for lx := range n {
					m.paddedRGB[m.padIdx(lx+1, ly+1, n+1)] = rs[(ly*n)*n+lx]
				}
			}
		}
	}

	if !smooth {
		return
	}

	// 12 edge strips and 8 corners for seamless cross-chunk smooth lighting.
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, n)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, n)
			if dy < 0 && atBottom {
				for lz := range n {
					m.paddedLight[m.padIdx(px, py, lz+1)] = w.lightByteAt(BlockCoord{
						X: origin.X + px - 1,
						Y: origin.Y - 1,
						Z: origin.Z + lz,
					})
				}
			} else if ls := w.chunkLightSlice(cc.Add(ChunkCoord{X: dx, Y: dy})); ls != nil {
				for lz := range n {
					m.paddedLight[m.padIdx(px, py, lz+1)] = ls[(nly*n+lz)*n+nlx]
				}
			}
			if checkRGB {
				if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{X: dx, Y: dy})); rs != nil {
					m.hasPaddedRGB = true
					for lz := range n {
						m.paddedRGB[m.padIdx(px, py, lz+1)] = rs[(nly*n+lz)*n+nlx]
					}
				}
			}
		}
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, n)
			if ls := w.chunkLightSlice(cc.Add(ChunkCoord{X: dx, Z: dz})); ls != nil {
				for ly := range n {
					m.paddedLight[m.padIdx(px, ly+1, pz)] = ls[(ly*n+nlz)*n+nlx]
				}
			}
			if checkRGB {
				if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{X: dx, Z: dz})); rs != nil {
					m.hasPaddedRGB = true
					for ly := range n {
						m.paddedRGB[m.padIdx(px, ly+1, pz)] = rs[(ly*n+nlz)*n+nlx]
					}
				}
			}
		}
	}
	for _, dy := range [2]int{-1, 1} {
		py, nly := padSide(dy, n)
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, n)
			if dy < 0 && atBottom {
				for lx := range n {
					m.paddedLight[m.padIdx(lx+1, py, pz)] = w.lightByteAt(BlockCoord{
						X: origin.X + lx,
						Y: origin.Y - 1,
						Z: origin.Z + pz - 1,
					})
				}
			} else if ls := w.chunkLightSlice(cc.Add(ChunkCoord{Y: dy, Z: dz})); ls != nil {
				for lx := range n {
					m.paddedLight[m.padIdx(lx+1, py, pz)] = ls[(nly*n+nlz)*n+lx]
				}
			}
			if checkRGB {
				if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{Y: dy, Z: dz})); rs != nil {
					m.hasPaddedRGB = true
					for lx := range n {
						m.paddedRGB[m.padIdx(lx+1, py, pz)] = rs[(nly*n+nlz)*n+lx]
					}
				}
			}
		}
	}
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, n)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, n)
			for _, dz := range [2]int{-1, 1} {
				pz, nlz := padSide(dz, n)
				if dy < 0 && atBottom {
					m.paddedLight[m.padIdx(px, py, pz)] = w.lightByteAt(BlockCoord{
						X: origin.X + px - 1,
						Y: origin.Y - 1,
						Z: origin.Z + pz - 1,
					})
				} else if ls := w.chunkLightSlice(cc.Add(ChunkCoord{X: dx, Y: dy, Z: dz})); ls != nil {
					m.paddedLight[m.padIdx(px, py, pz)] = ls[(nly*n+nlz)*n+nlx]
				}
				if checkRGB {
					if rs := w.chunkRGBSlice(cc.Add(ChunkCoord{X: dx, Y: dy, Z: dz})); rs != nil {
						m.hasPaddedRGB = true
						m.paddedRGB[m.padIdx(px, py, pz)] = rs[(nly*n+nlz)*n+nlx]
					}
				}
			}
		}
	}
}

func padSide(dir, n int) (padCoord, neighborLocal int) {
	if dir < 0 {
		return 0, n - 1
	}
	return n + 1, 0
}

func (m *Mesher) setPad(px, py, pz int, id BlockID, reg *Registry) {
	if id == Air {
		return
	}
	idx := m.padIdx(px, py, pz)
	m.padded[idx] = id
	if reg.IsOpaque(id) {
		m.opaque[idx] = true
	}
}

type faceAxisSpec struct {
	d           int  // normal axis: 0=X, 1=Y, 2=Z
	u           int  // tangent U axis
	v           int  // tangent V axis
	step        int  // +1 or -1 along d
	planeOffset int  // 1 for positive face, 0 for negative face
	ccwNormal   bool // true when e_u x e_v == outward normal
}

var faceSpecs = [FaceCount]faceAxisSpec{
	// X axis: u=Z, v=Y, e_u x e_v = Z x Y = -X
	FacePosX: {d: 0, u: 2, v: 1, step: 1, planeOffset: 1, ccwNormal: false},
	FaceNegX: {d: 0, u: 2, v: 1, step: -1, planeOffset: 0, ccwNormal: true},
	// Y axis: u=X, v=Z, e_u x e_v = X x Z = -Y
	FacePosY: {d: 1, u: 0, v: 2, step: 1, planeOffset: 1, ccwNormal: false},
	FaceNegY: {d: 1, u: 0, v: 2, step: -1, planeOffset: 0, ccwNormal: true},
	// Z axis: u=X, v=Y, e_u x e_v = X x Y = +Z
	FacePosZ: {d: 2, u: 0, v: 1, step: 1, planeOffset: 1, ccwNormal: true},
	FaceNegZ: {d: 2, u: 0, v: 1, step: -1, planeOffset: 0, ccwNormal: false},
}

func (m *Mesher) meshFaceDir(
	w *World,
	face Face,
	n int,
	vs float32,
	uvScale float32,
	baseOffset math3d.Vec3,
	opts MeshOptions,
	skipNonCube bool,
	emitSkirts bool,
	skirtDepth float32,
) {
	if m.yMax < m.yMin {
		return
	}
	spec := faceSpecs[face]
	normal := faceNormals[face]
	p := m.padSize
	strides := [3]int{1, p * p, p} // index = (py*p + pz)*p + px => dx=1, dy=p*p, dz=p
	dStride := strides[spec.d]
	uStride := strides[spec.u]
	vStride := strides[spec.v]
	nStep := spec.step * dStride

	mask := m.mask[:n*n]
	useRGB := opts.Lighting && m.hasPaddedRGB
	var maskRGB []uint64
	if useRGB {
		maskRGB = m.maskRGB[:n*n]
	}
	padded := m.padded
	opaque := m.opaque
	paddedLight := m.paddedLight
	paddedRGB := m.paddedRGB
	reg := w.registry
	style := resolveLightStyle(opts.LightStyle)
	hasNonCube := skipNonCube && m.hasNonCube

	// Base index in padded array for local (0, 0, 0) is (1, 1, 1).
	originPad := dStride + uStride + vStride

	sStart, sEnd := 0, n
	vStart, vEnd := 0, n
	if spec.d == 1 {
		sStart, sEnd = m.yMin, m.yMax+1
	} else if spec.v == 1 {
		vStart, vEnd = m.yMin, m.yMax+1
	}

	simpleMode := !opts.AmbientOcclusion && !opts.Lighting && !hasNonCube

	for s := sStart; s < sEnd; s++ {
		sliceBase := originPad + s*dStride
		anyVisible := false
		// Note: mask (and maskRGB) are already zeroed at the start of every slice
		// because the greedy pass clears every non-zero cell it consumes.

		if simpleMode && uStride == 1 {
			for v := vStart; v < vEnd; v++ {
				rowBase := sliceBase + v*vStride
				pRow := padded[rowBase : rowBase+n]
				nbRow := padded[rowBase+nStep : rowBase+nStep+n]
				opNb := opaque[rowBase+nStep : rowBase+nStep+n]
				opCur := opaque[rowBase : rowBase+n]
				mRow := mask[v*n : v*n+n]
				for u, block := range pRow {
					if block == Air {
						continue
					}
					nb := nbRow[u]
					if nb != Air {
						if opNb[u] {
							continue
						}
						if !opCur[u] && nb == block {
							continue
						}
					}
					mRow[u] = uint64(block)
					anyVisible = true
				}
			}
		} else if simpleMode {
			for v := vStart; v < vEnd; v++ {
				rowBase := sliceBase + v*vStride
				mRow := mask[v*n : v*n+n]
				curIdx := rowBase
				for u := range n {
					block := padded[curIdx]
					if block != Air {
						nbIdx := curIdx + nStep
						nb := padded[nbIdx]
						if nb == Air || (!opaque[nbIdx] && (opaque[curIdx] || nb != block)) {
							mRow[u] = uint64(block)
							anyVisible = true
						}
					}
					curIdx += uStride
				}
			}
		} else {
			for v := vStart; v < vEnd; v++ {
				rowBase := sliceBase + v*vStride
				maskRow := v * n
				curIdx := rowBase
				for u := range n {
					block := padded[curIdx]
					if block == Air || (hasNonCube && !reg.IsFullCube(block)) {
						curIdx += uStride
						continue
					}
					nbIdx := curIdx + nStep
					nb := padded[nbIdx]
					if nb != Air {
						if opaque[nbIdx] {
							curIdx += uStride
							continue
						}
						if !opaque[curIdx] && nb == block {
							curIdx += uStride
							continue
						}
					}
					key := uint64(block)
					if opts.AmbientOcclusion {
						a0 := vertexAO(opaque[nbIdx-uStride], opaque[nbIdx-vStride], opaque[nbIdx-uStride-vStride])
						a1 := vertexAO(opaque[nbIdx+uStride], opaque[nbIdx-vStride], opaque[nbIdx+uStride-vStride])
						a2 := vertexAO(opaque[nbIdx+uStride], opaque[nbIdx+vStride], opaque[nbIdx+uStride+vStride])
						a3 := vertexAO(opaque[nbIdx-uStride], opaque[nbIdx+vStride], opaque[nbIdx-uStride+vStride])
						aoPacked := uint64(a0) | uint64(a1)<<2 | uint64(a2)<<4 | uint64(a3)<<6
						key |= aoPacked << 16
					}
					if opts.Lighting {
						selfEm := reg.scalarEmissive(block)
						var l0, l1, l2, l3 uint8
						if opts.SmoothLighting {
							l0 = smoothVertexLight(opaque, paddedLight, nbIdx, -uStride, -vStride, selfEm)
							l1 = smoothVertexLight(opaque, paddedLight, nbIdx, uStride, -vStride, selfEm)
							l2 = smoothVertexLight(opaque, paddedLight, nbIdx, uStride, vStride, selfEm)
							l3 = smoothVertexLight(opaque, paddedLight, nbIdx, -uStride, vStride, selfEm)
						} else {
							lb := paddedLight[nbIdx]
							if selfEm > unpackBlock(lb) {
								lb = packLight(unpackSky(lb), selfEm)
							}
							l0, l1, l2, l3 = lb, lb, lb, lb
						}
						key |= uint64(l0)<<24 | uint64(l1)<<32 | uint64(l2)<<40 | uint64(l3)<<48

						if useRGB {
							selfRGB := reg.emissiveRGBPacked(block)
							var r0, r1, r2, r3 uint16
							if opts.SmoothLighting {
								r0 = smoothVertexRGB(opaque, paddedRGB, nbIdx, -uStride, -vStride, selfRGB)
								r1 = smoothVertexRGB(opaque, paddedRGB, nbIdx, uStride, -vStride, selfRGB)
								r2 = smoothVertexRGB(opaque, paddedRGB, nbIdx, uStride, vStride, selfRGB)
								r3 = smoothVertexRGB(opaque, paddedRGB, nbIdx, -uStride, vStride, selfRGB)
							} else {
								rv := maxRGBPackedPair(paddedRGB[nbIdx], selfRGB)
								r0, r1, r2, r3 = rv, rv, rv, rv
							}
							maskRGB[maskRow+u] = uint64(r0) | uint64(r1)<<12 | uint64(r2)<<24 | uint64(r3)<<36
						}
					}
					mask[maskRow+u] = key
					anyVisible = true
					curIdx += uStride
				}
			}
		}

		if !anyVisible {
			continue
		}

		planePos := float32(s+spec.planeOffset) * vs

		for v := vStart; v < vEnd; v++ {
			vRow := v * n
			for u := 0; u < n; {
				cell := mask[vRow+u]
				if cell == 0 {
					u++
					continue
				}
				var cellRGB uint64
				if useRGB {
					cellRGB = maskRGB[vRow+u]
				}

				qw := 1
				qh := 1
				if !opts.DisableGreedy {
					if useRGB {
						for u+qw < n && mask[vRow+u+qw] == cell && maskRGB[vRow+u+qw] == cellRGB {
							qw++
						}
						done := false
						for v+qh < vEnd && !done {
							row := (v + qh) * n
							for k := 0; k < qw; k++ {
								if mask[row+u+k] != cell || maskRGB[row+u+k] != cellRGB {
									done = true
									break
								}
							}
							if !done {
								qh++
							}
						}
					} else {
						for u+qw < n && mask[vRow+u+qw] == cell {
							qw++
						}
						done := false
						for v+qh < vEnd && !done {
							row := (v + qh) * n
							for k := 0; k < qw; k++ {
								if mask[row+u+k] != cell {
									done = true
									break
								}
							}
							if !done {
								qh++
							}
						}
					}
				}

				// Clear consumed cells from the mask.
				for dv := 0; dv < qh; dv++ {
					row := (v + dv) * n
					clear(mask[row+u : row+u+qw])
					if useRGB {
						clear(maskRGB[row+u : row+u+qw])
					}
				}

				// Emit one quad.
				baseVert := uint32(len(m.posBuf))
				u0 := float32(u) * vs
				u1 := float32(u+qw) * vs
				v0 := float32(v) * vs
				v1 := float32(v+qh) * vs

				var p0, p1, p2, p3 [3]float32
				p0[spec.d], p0[spec.u], p0[spec.v] = planePos, u0, v0
				p1[spec.d], p1[spec.u], p1[spec.v] = planePos, u1, v0
				p2[spec.d], p2[spec.u], p2[spec.v] = planePos, u1, v1
				p3[spec.d], p3[spec.u], p3[spec.v] = planePos, u0, v1

				m.posBuf = append(m.posBuf,
					math3d.Vec3{X: p0[0] + baseOffset.X, Y: p0[1] + baseOffset.Y, Z: p0[2] + baseOffset.Z},
					math3d.Vec3{X: p1[0] + baseOffset.X, Y: p1[1] + baseOffset.Y, Z: p1[2] + baseOffset.Z},
					math3d.Vec3{X: p2[0] + baseOffset.X, Y: p2[1] + baseOffset.Y, Z: p2[2] + baseOffset.Z},
					math3d.Vec3{X: p3[0] + baseOffset.X, Y: p3[1] + baseOffset.Y, Z: p3[2] + baseOffset.Z},
				)
				m.normBuf = append(m.normBuf, normal, normal, normal, normal)

				uvW, uvH := float32(qw)*uvScale, float32(qh)*uvScale
				if opts.UVMode == UVUnit {
					uvW, uvH = 1, 1
				}
				m.uvBuf = append(m.uvBuf,
					math3d.Vec2{X: 0, Y: 0},
					math3d.Vec2{X: uvW, Y: 0},
					math3d.Vec2{X: uvW, Y: uvH},
					math3d.Vec2{X: 0, Y: uvH},
				)

				flipDiag := false
				var a0, a1, a2, a3 uint8 = 3, 3, 3, 3
				aoScale0, aoScale1, aoScale2, aoScale3 := float32(1), float32(1), float32(1), float32(1)
				if opts.AmbientOcclusion {
					aoPacked := cell >> 16
					a0 = uint8(aoPacked & 3)
					a1 = uint8((aoPacked >> 2) & 3)
					a2 = uint8((aoPacked >> 4) & 3)
					a3 = uint8((aoPacked >> 6) & 3)
					m.aoBuf = append(m.aoBuf, a0, a1, a2, a3)
					aoScale0 = AOFactor(a0)
					aoScale1 = AOFactor(a1)
					aoScale2 = AOFactor(a2)
					aoScale3 = AOFactor(a3)
					// Flip diagonal so AO interpolates across the brighter pair.
					if a0+a2 < a1+a3 {
						flipDiag = true
					}
				}
				if opts.Lighting {
					l0 := uint8((cell >> 24) & 0xFF)
					l1 := uint8((cell >> 32) & 0xFF)
					l2 := uint8((cell >> 40) & 0xFF)
					l3 := uint8((cell >> 48) & 0xFF)
					s0, b0 := unpackSky(l0), unpackBlock(l0)
					s1, b1 := unpackSky(l1), unpackBlock(l1)
					s2, b2 := unpackSky(l2), unpackBlock(l2)
					s3, b3 := unpackSky(l3), unpackBlock(l3)
					var rgb0, rgb1, rgb2, rgb3 [3]uint8
					eb0, eb1, eb2, eb3 := b0, b1, b2, b3
					if useRGB {
						p0r := uint16(cellRGB & 0xFFF)
						p1r := uint16((cellRGB >> 12) & 0xFFF)
						p2r := uint16((cellRGB >> 24) & 0xFFF)
						p3r := uint16((cellRGB >> 36) & 0xFFF)
						rgb0 = unpackRGB(p0r)
						rgb1 = unpackRGB(p1r)
						rgb2 = unpackRGB(p2r)
						rgb3 = unpackRGB(p3r)
						if m0 := maxRGBPacked(p0r); m0 > eb0 {
							eb0 = m0
						}
						if m1 := maxRGBPacked(p1r); m1 > eb1 {
							eb1 = m1
						}
						if m2 := maxRGBPacked(p2r); m2 > eb2 {
							eb2 = m2
						}
						if m3 := maxRGBPacked(p3r); m3 > eb3 {
							eb3 = m3
						}
					}
					m.skyBuf = append(m.skyBuf, s0, s1, s2, s3)
					m.blkBuf = append(m.blkBuf, eb0, eb1, eb2, eb3)
					m.rgbBuf = append(m.rgbBuf, rgb0, rgb1, rgb2, rgb3)
					c0 := CombineLightColorRGB(s0, b0, rgb0, aoScale0, style)
					c1 := CombineLightColorRGB(s1, b1, rgb1, aoScale1, style)
					c2 := CombineLightColorRGB(s2, b2, rgb2, aoScale2, style)
					c3 := CombineLightColorRGB(s3, b3, rgb3, aoScale3, style)
					// Flip diagonal across the brighter lighting/AO pair when smooth shading varies.
					lum02 := (c0.X + c0.Y + c0.Z) + (c2.X + c2.Y + c2.Z)
					lum13 := (c1.X + c1.Y + c1.Z) + (c3.X + c3.Y + c3.Z)
					if lum02 != lum13 {
						flipDiag = lum02 < lum13
					}
					if m.colored {
						bc := reg.Color(BlockID(cell & 0xFFFF))
						c0, c1, c2, c3 = tintVertex(c0, bc), tintVertex(c1, bc), tintVertex(c2, bc), tintVertex(c3, bc)
					}
					m.colBuf = append(m.colBuf, c0, c1, c2, c3)
				} else if m.colored {
					bc := reg.Color(BlockID(cell & 0xFFFF))
					m.colBuf = append(m.colBuf,
						math3d.Vec4{X: bc.X * aoScale0, Y: bc.Y * aoScale0, Z: bc.Z * aoScale0, W: 1},
						math3d.Vec4{X: bc.X * aoScale1, Y: bc.Y * aoScale1, Z: bc.Z * aoScale1, W: 1},
						math3d.Vec4{X: bc.X * aoScale2, Y: bc.Y * aoScale2, Z: bc.Z * aoScale2, W: 1},
						math3d.Vec4{X: bc.X * aoScale3, Y: bc.Y * aoScale3, Z: bc.Z * aoScale3, W: 1},
					)
				}

				blockID := BlockID(cell & 0xFFFF)
				matID := reg.MaterialID(blockID)
				bucket := m.getMatBucket(matID)
				if len(bucket) == 0 {
					m.matOrder = append(m.matOrder, matID)
				}
				if spec.ccwNormal {
					if !flipDiag {
						bucket = append(bucket,
							baseVert+0, baseVert+1, baseVert+2,
							baseVert+0, baseVert+2, baseVert+3,
						)
					} else {
						bucket = append(bucket,
							baseVert+0, baseVert+1, baseVert+3,
							baseVert+1, baseVert+2, baseVert+3,
						)
					}
				} else {
					if !flipDiag {
						bucket = append(bucket,
							baseVert+0, baseVert+2, baseVert+1,
							baseVert+0, baseVert+3, baseVert+2,
						)
					} else {
						bucket = append(bucket,
							baseVert+0, baseVert+3, baseVert+1,
							baseVert+1, baseVert+3, baseVert+2,
						)
					}
				}
				m.setMatBucket(matID, bucket)

				if emitSkirts {
					m.emitLODSkirts(face, u, v, qw, qh, n, planePos, vs, skirtDepth, uvScale, baseOffset, matID, opts, baseVert)
				}

				u += qw
			}
		}
	}
}

// tintVertex multiplies the RGB of the vertex color c by the linear block color bc.
func tintVertex(c math3d.Vec4, bc math3d.Vec3) math3d.Vec4 {
	return math3d.Vec4{X: c.X * bc.X, Y: c.Y * bc.Y, Z: c.Z * bc.Z, W: c.W}
}

func smoothVertexRGB(opaque []bool, paddedRGB []uint16, nbIdx, sU, sV int, selfRGB uint16) uint16 {
	v0 := paddedRGB[nbIdx]
	rSum := int((v0 >> 8) & 0x0F)
	gSum := int((v0 >> 4) & 0x0F)
	bSum := int(v0 & 0x0F)
	count := 1

	oU := opaque[nbIdx+sU]
	oV := opaque[nbIdx+sV]
	if !oU {
		vu := paddedRGB[nbIdx+sU]
		rSum += int((vu >> 8) & 0x0F)
		gSum += int((vu >> 4) & 0x0F)
		bSum += int(vu & 0x0F)
		count++
	}
	if !oV {
		vv := paddedRGB[nbIdx+sV]
		rSum += int((vv >> 8) & 0x0F)
		gSum += int((vv >> 4) & 0x0F)
		bSum += int(vv & 0x0F)
		count++
	}
	if (!oU || !oV) && !opaque[nbIdx+sU+sV] {
		vc := paddedRGB[nbIdx+sU+sV]
		rSum += int((vc >> 8) & 0x0F)
		gSum += int((vc >> 4) & 0x0F)
		bSum += int(vc & 0x0F)
		count++
	}
	r := uint8((rSum + count/2) / count)
	g := uint8((gSum + count/2) / count)
	b := uint8((bSum + count/2) / count)
	res := packRGB(r, g, b)
	if selfRGB != 0 {
		res = maxRGBPackedPair(res, selfRGB)
	}
	return res
}

func smoothVertexLight(opaque []bool, paddedLight []uint8, nbIdx, sU, sV int, selfEmissive uint8) uint8 {
	b0 := paddedLight[nbIdx]
	skySum := int(unpackSky(b0))
	blkSum := int(unpackBlock(b0))
	count := 1

	oU := opaque[nbIdx+sU]
	oV := opaque[nbIdx+sV]
	if !oU {
		bu := paddedLight[nbIdx+sU]
		skySum += int(unpackSky(bu))
		blkSum += int(unpackBlock(bu))
		count++
	}
	if !oV {
		bv := paddedLight[nbIdx+sV]
		skySum += int(unpackSky(bv))
		blkSum += int(unpackBlock(bv))
		count++
	}
	if (!oU || !oV) && !opaque[nbIdx+sU+sV] {
		bc := paddedLight[nbIdx+sU+sV]
		skySum += int(unpackSky(bc))
		blkSum += int(unpackBlock(bc))
		count++
	}
	sky := uint8((skySum + count/2) / count)
	blk := uint8((blkSum + count/2) / count)
	if selfEmissive > blk {
		blk = selfEmissive
	}
	return packLight(sky, blk)
}

func vertexAO(side1, side2, corner bool) uint8 {
	if side1 && side2 {
		return 0
	}
	var occ uint8
	if side1 {
		occ++
	}
	if side2 {
		occ++
	}
	if corner {
		occ++
	}
	return 3 - occ
}
