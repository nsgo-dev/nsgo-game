package mesh3d

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// MergeMeshes combines meshes into one [Mesh], preserving every per-vertex attribute
// (Positions, Normals, UVs, UV2s, Colors, LinearColors, Tangents, ExtraUVs, ExtraColors, and Custom).
//
// All inputs must pass [Mesh.Validate] and carry the same optional attribute presence and
// Custom attribute schemas (name, format, and component count); mismatches return an error
// wrapping [ErrInvalidMesh]. If any input is indexed, the merged mesh is indexed and
// non-indexed inputs receive sequential indices; if all inputs are non-indexed, the merged
// mesh remains non-indexed.
//
// When buildGroups is true, the merged mesh's Groups contains one [MeshGroup] per input
// mesh in order with MaterialIndex = i. When buildGroups is false, existing Groups from
// inputs that define them are preserved with their Start offsets shifted into the merged
// range, while inputs with empty Groups contribute no group entries (so mixed grouped and
// ungrouped inputs keep only the explicit groups).
//
// The merged mesh has Faces when an input has valid ones ([Mesh.FacesValid]); the triangles of the others are faces of their own.
func MergeMeshes(meshes []Mesh, buildGroups bool) (Mesh, error) {
	if len(meshes) == 0 {
		return Mesh{}, fmt.Errorf("%w: MergeMeshes requires at least one mesh", ErrInvalidMesh)
	}

	var (
		totalVerts uint64
		totalElems uint64
		anyIndexed bool
		anyGroups  bool
	)
	for i := range meshes {
		if err := meshes[i].Validate(); err != nil {
			return Mesh{}, fmt.Errorf("merge mesh %d: %w", i, err)
		}
		m := meshes[i]
		n := uint64(len(m.Positions))
		totalVerts += n
		if m.Indexed() {
			anyIndexed = true
			totalElems += uint64(len(m.Indices))
		} else {
			totalElems += n
		}
		if len(m.Groups) > 0 {
			anyGroups = true
		}
		if totalVerts > math.MaxUint32 || totalVerts > uint64(math.MaxInt) {
			return Mesh{}, fmt.Errorf("%w: merged vertex count %d exceeds index range", ErrInvalidMesh, totalVerts)
		}
		if totalElems > math.MaxUint32 || totalElems > uint64(math.MaxInt) {
			return Mesh{}, fmt.Errorf("%w: merged element count %d exceeds draw range", ErrInvalidMesh, totalElems)
		}
	}

	ref := meshes[0]
	hasNormals := len(ref.Normals) > 0
	hasUVs := len(ref.UVs) > 0
	hasUV2s := len(ref.UV2s) > 0
	hasColors := len(ref.Colors) > 0
	hasLinearColors := len(ref.LinearColors) > 0
	hasTangents := len(ref.Tangents) > 0

	extraUVSlots := extraUVPresentMask(ref.ExtraUVs)
	extraColorSlots := extraColorPresentMask(ref.ExtraColors)
	var customNames []string
	if len(ref.Custom) > 0 {
		customNames = slices.Sorted(maps.Keys(ref.Custom))
	}

	for i := 1; i < len(meshes); i++ {
		m := meshes[i]
		if (len(m.Normals) > 0) != hasNormals {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent Normals presence", ErrInvalidMesh, i)
		}
		if (len(m.UVs) > 0) != hasUVs {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent UVs presence", ErrInvalidMesh, i)
		}
		if (len(m.UV2s) > 0) != hasUV2s {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent UV2s presence", ErrInvalidMesh, i)
		}
		if (len(m.Colors) > 0) != hasColors {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent Colors presence", ErrInvalidMesh, i)
		}
		if (len(m.LinearColors) > 0) != hasLinearColors {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent LinearColors presence", ErrInvalidMesh, i)
		}
		if (len(m.Tangents) > 0) != hasTangents {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent Tangents presence", ErrInvalidMesh, i)
		}
		if !extraUVMatchesMask(m.ExtraUVs, extraUVSlots) {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent ExtraUVs presence", ErrInvalidMesh, i)
		}
		if !extraColorMatchesMask(m.ExtraColors, extraColorSlots) {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent ExtraColors presence", ErrInvalidMesh, i)
		}
		if len(m.Custom) != len(customNames) {
			return Mesh{}, fmt.Errorf("%w: merge mesh %d has inconsistent Custom attribute set", ErrInvalidMesh, i)
		}
		for _, name := range customNames {
			a, ok := m.Custom[name]
			if !ok {
				return Mesh{}, fmt.Errorf("%w: merge mesh %d is missing Custom attribute %q", ErrInvalidMesh, i, name)
			}
			ra := ref.Custom[name]
			if a.Format != ra.Format || a.Components != ra.Components {
				return Mesh{}, fmt.Errorf("%w: merge mesh %d Custom attribute %q has schema (%s, %d), want (%s, %d)",
					ErrInvalidMesh, i, name, a.Format, a.Components, ra.Format, ra.Components)
			}
		}
	}

	nv := int(totalVerts)
	out := Mesh{
		Positions: make([]math3d.Vec3, 0, nv),
	}
	if hasNormals {
		out.Normals = make([]math3d.Vec3, 0, nv)
	}
	if hasUVs {
		out.UVs = make([]math3d.Vec2, 0, nv)
	}
	if hasUV2s {
		out.UV2s = make([]math3d.Vec2, 0, nv)
	}
	if hasColors {
		out.Colors = make([]core.Color, 0, nv)
	}
	if hasLinearColors {
		out.LinearColors = make([]math3d.Vec4, 0, nv)
	}
	if hasTangents {
		out.Tangents = make([]math3d.Vec4, 0, nv)
	}
	if len(extraUVSlots) > 0 {
		out.ExtraUVs = make([][]math3d.Vec2, len(extraUVSlots))
		for k, present := range extraUVSlots {
			if present {
				out.ExtraUVs[k] = make([]math3d.Vec2, 0, nv)
			}
		}
	}
	if len(extraColorSlots) > 0 {
		out.ExtraColors = make([][]math3d.Vec4, len(extraColorSlots))
		for k, present := range extraColorSlots {
			if present {
				out.ExtraColors[k] = make([]math3d.Vec4, 0, nv)
			}
		}
	}
	if len(customNames) > 0 {
		out.Custom = make(map[string]VertexAttribute, len(customNames))
		for _, name := range customNames {
			ra := ref.Custom[name]
			if totalVerts > uint64(math.MaxInt)/uint64(ra.Components) {
				return Mesh{}, fmt.Errorf("%w: merged Custom attribute %q data length exceeds int range", ErrInvalidMesh, name)
			}
			out.Custom[name] = VertexAttribute{
				Format:     ra.Format,
				Components: ra.Components,
				Data:       make([]float32, 0, nv*ra.Components),
			}
		}
	}
	if anyIndexed {
		out.Indices = make([]uint32, 0, int(totalElems))
	}
	if buildGroups {
		out.Groups = make([]MeshGroup, 0, len(meshes))
	} else if anyGroups {
		var groupCap int
		for i := range meshes {
			groupCap += len(meshes[i].Groups)
		}
		out.Groups = make([]MeshGroup, 0, groupCap)
	}

	var vertOffset uint32
	var elemOffset uint32
	for i := range meshes {
		m := meshes[i]
		out.Positions = append(out.Positions, m.Positions...)
		if hasNormals {
			out.Normals = append(out.Normals, m.Normals...)
		}
		if hasUVs {
			out.UVs = append(out.UVs, m.UVs...)
		}
		if hasUV2s {
			out.UV2s = append(out.UV2s, m.UV2s...)
		}
		if hasColors {
			out.Colors = append(out.Colors, m.Colors...)
		}
		if hasLinearColors {
			out.LinearColors = append(out.LinearColors, m.LinearColors...)
		}
		if hasTangents {
			out.Tangents = append(out.Tangents, m.Tangents...)
		}
		for k, present := range extraUVSlots {
			if present {
				out.ExtraUVs[k] = append(out.ExtraUVs[k], m.ExtraUVs[k]...)
			}
		}
		for k, present := range extraColorSlots {
			if present {
				out.ExtraColors[k] = append(out.ExtraColors[k], m.ExtraColors[k]...)
			}
		}
		for _, name := range customNames {
			dst := out.Custom[name]
			dst.Data = append(dst.Data, m.Custom[name].Data...)
			out.Custom[name] = dst
		}

		var elemCount uint32
		if anyIndexed {
			if m.Indexed() {
				if vertOffset == 0 {
					out.Indices = append(out.Indices, m.Indices...)
				} else {
					base := len(out.Indices)
					out.Indices = out.Indices[:base+len(m.Indices)]
					dst := out.Indices[base:]
					for j, idx := range m.Indices {
						dst[j] = idx + vertOffset
					}
				}
				elemCount = uint32(len(m.Indices))
			} else {
				base := len(out.Indices)
				out.Indices = out.Indices[:base+len(m.Positions)]
				dst := out.Indices[base:]
				for j := range dst {
					dst[j] = vertOffset + uint32(j)
				}
				elemCount = uint32(len(m.Positions))
			}
		} else {
			elemCount = uint32(len(m.Positions))
		}

		if buildGroups {
			out.Groups = append(out.Groups, MeshGroup{
				Start:         elemOffset,
				Count:         elemCount,
				MaterialIndex: i,
			})
		} else if len(m.Groups) > 0 {
			for _, g := range m.Groups {
				out.Groups = append(out.Groups, MeshGroup{
					Start:         elemOffset + g.Start,
					Count:         g.Count,
					MaterialIndex: g.MaterialIndex,
				})
			}
		}

		vertOffset += uint32(len(m.Positions))
		elemOffset += elemCount
	}
	out.Faces = mergedFaces(meshes)

	return out, nil
}

func extraUVPresentMask(sets [][]math3d.Vec2) []bool {
	last := -1
	for k, set := range sets {
		if len(set) > 0 {
			last = k
		}
	}
	if last < 0 {
		return nil
	}
	mask := make([]bool, last+1)
	for k := 0; k <= last; k++ {
		mask[k] = len(sets[k]) > 0
	}
	return mask
}

func extraColorPresentMask(sets [][]math3d.Vec4) []bool {
	last := -1
	for k, set := range sets {
		if len(set) > 0 {
			last = k
		}
	}
	if last < 0 {
		return nil
	}
	mask := make([]bool, last+1)
	for k := 0; k <= last; k++ {
		mask[k] = len(sets[k]) > 0
	}
	return mask
}

func extraUVMatchesMask(sets [][]math3d.Vec2, mask []bool) bool {
	last := -1
	for k, set := range sets {
		if len(set) > 0 {
			last = k
		}
	}
	if last+1 != len(mask) {
		return false
	}
	for k, want := range mask {
		if (len(sets[k]) > 0) != want {
			return false
		}
	}
	return true
}

func extraColorMatchesMask(sets [][]math3d.Vec4, mask []bool) bool {
	last := -1
	for k, set := range sets {
		if len(set) > 0 {
			last = k
		}
	}
	if last+1 != len(mask) {
		return false
	}
	for k, want := range mask {
		if (len(sets[k]) > 0) != want {
			return false
		}
	}
	return true
}

type weldScratch struct {
	visited []uint32
	slots   []uint32
}

var weldScratchPool = sync.Pool{New: func() any { return new(weldScratch) }}

// WeldVertices deduplicates vertices whose positions lie within Euclidean distance posTol
// and whose present per-vertex attributes match, converting a non-indexed mesh to indexed
// and preserving triangle order and [Mesh.Groups].
//
// Seam preservation contract:
//   - When posTol == 0, vertices merge only when their cleaned positions (-0 normalized to +0)
//     and every present attribute (Normals, UVs, UV2s, Colors, LinearColors, Tangents,
//     ExtraUVs, ExtraColors, Custom) are bit-identical.
//   - When posTol > 0, vertices merge only when their Euclidean position distance is at most
//     posTol, Colors match identically, and every present floating-point attribute component
//     differs by at most 1e-5, keeping hard-edge normals, UV seams, and custom seams intact.
//
// Unreferenced vertices in an indexed mesh are removed. Negative or non-finite posTol and
// invalid meshes return an error wrapping [ErrInvalidMesh] without mutating m.
func (m *Mesh) WeldVertices(posTol float32) error {
	if m == nil {
		return fmt.Errorf("%w: nil mesh", ErrInvalidMesh)
	}
	if !finite(posTol) || posTol < 0 {
		return fmt.Errorf("%w: weld tolerance %v must be finite and non-negative", ErrInvalidMesh, posTol)
	}
	if err := m.Validate(); err != nil {
		return err
	}

	n := len(m.Positions)
	indexed := m.Indexed()
	hasNormals := len(m.Normals) == n
	hasUVs := len(m.UVs) == n
	hasUV2s := len(m.UV2s) == n
	hasColors := len(m.Colors) == n
	hasLinearColors := len(m.LinearColors) == n
	hasTangents := len(m.Tangents) == n

	var extraSets []int
	for k, set := range m.ExtraUVs {
		if len(set) == n {
			extraSets = append(extraSets, k)
		}
	}
	var extraColorSets []int
	for k, set := range m.ExtraColors {
		if len(set) == n {
			extraColorSets = append(extraColorSets, k)
		}
	}
	var customNames []string
	if len(m.Custom) > 0 {
		customNames = slices.Sorted(maps.Keys(m.Custom))
	}

	elemCount := n
	if indexed {
		elemCount = len(m.Indices)
	}

	// Non-indexed triangle soups typically share each vertex across 4-6 corners;
	// starting at n/3 avoids massive over-allocation while growing cleanly if unique.
	initCap := n
	if !indexed && n > 192 {
		initCap = n / 3
	}

	outPos := make([]math3d.Vec3, 0, initCap)
	var outNrm []math3d.Vec3
	if hasNormals {
		outNrm = make([]math3d.Vec3, 0, initCap)
	}
	var outUV []math3d.Vec2
	if hasUVs {
		outUV = make([]math3d.Vec2, 0, initCap)
	}
	var outUV2 []math3d.Vec2
	if hasUV2s {
		outUV2 = make([]math3d.Vec2, 0, initCap)
	}
	var outColors []core.Color
	if hasColors {
		outColors = make([]core.Color, 0, initCap)
	}
	var outLinearColors []math3d.Vec4
	if hasLinearColors {
		outLinearColors = make([]math3d.Vec4, 0, initCap)
	}
	var outTangents []math3d.Vec4
	if hasTangents {
		outTangents = make([]math3d.Vec4, 0, initCap)
	}
	var srcVerts []uint32
	if len(extraSets) > 0 || len(extraColorSets) > 0 || len(customNames) > 0 {
		srcVerts = make([]uint32, 0, initCap)
	}
	outIndices := make([]uint32, elemCount)

	appendVertex := func(orig uint32) uint32 {
		id := uint32(len(outPos))
		outPos = append(outPos, cleanMeshVec3(m.Positions[orig]))
		if hasNormals {
			outNrm = append(outNrm, cleanMeshVec3(m.Normals[orig]))
		}
		if hasUVs {
			outUV = append(outUV, cleanMeshVec2(m.UVs[orig]))
		}
		if hasUV2s {
			outUV2 = append(outUV2, cleanMeshVec2(m.UV2s[orig]))
		}
		if hasColors {
			outColors = append(outColors, m.Colors[orig])
		}
		if hasLinearColors {
			outLinearColors = append(outLinearColors, cleanMeshVec4(m.LinearColors[orig]))
		}
		if hasTangents {
			outTangents = append(outTangents, cleanMeshVec4(m.Tangents[orig]))
		}
		if srcVerts != nil {
			srcVerts = append(srcVerts, orig)
		}
		return id
	}

	sc := weldScratchPool.Get().(*weldScratch)
	defer func() {
		if cap(sc.visited) <= 131072 && cap(sc.slots) <= 262144 {
			weldScratchPool.Put(sc)
		}
	}()

	// Cache old-vertex -> new-vertex remapping only for indexed meshes, where the same
	// source vertex index is visited across multiple triangles.
	const unvisited = ^uint32(0)
	var visited []uint32
	if indexed {
		visited = mikkResizeNoZero(&sc.visited, n)
		for i := range visited {
			visited[i] = unvisited
		}
	}

	if posTol == 0 {
		customKeys := customVertexKeys(m.Custom, n)
		extraUVKeys := extraUVVertexKeys(m.ExtraUVs, n)
		extraColorKeys := extraColorVertexKeys(m.ExtraColors, n)
		simpleAttrs := !hasUV2s && !hasColors && !hasLinearColors && !hasTangents && customKeys == nil && extraUVKeys == nil && extraColorKeys == nil
		if simpleAttrs {
			slots := mikkResize(&sc.slots, mikkNextPow2(initCap*2))
			mask := uint64(len(slots) - 1)
			positions := m.Positions
			normals := m.Normals
			uvs := m.UVs
			indices := m.Indices
			for k := range elemCount {
				orig := uint32(k)
				if indexed {
					orig = indices[k]
					if mapped := visited[orig]; mapped != unvisited {
						outIndices[k] = mapped
						continue
					}
				}
				pos := cleanMeshVec3(positions[orig])
				var nrm math3d.Vec3
				if hasNormals {
					nrm = cleanMeshVec3(normals[orig])
				}
				var uv math3d.Vec2
				if hasUVs {
					uv = cleanMeshVec2(uvs[orig])
				}
				if len(outPos)*2 >= len(slots) {
					slots = rehashCleanVertSlots(slots, outPos, outNrm, outUV, hasNormals, hasUVs)
					sc.slots = slots
					mask = uint64(len(slots) - 1)
				}
				h := hashCleanVertPNU(pos, nrm, uv) & mask
				var id uint32
				for {
					entry := slots[h]
					if entry == 0 {
						id = uint32(len(outPos))
						slots[h] = id + 1
						outPos = append(outPos, pos)
						if hasNormals {
							outNrm = append(outNrm, nrm)
						}
						if hasUVs {
							outUV = append(outUV, uv)
						}
						break
					}
					cand := entry - 1
					if outPos[cand] == pos && (!hasNormals || outNrm[cand] == nrm) && (!hasUVs || outUV[cand] == uv) {
						id = cand
						break
					}
					h = (h + 1) & mask
				}
				if indexed {
					visited[orig] = id
				}
				outIndices[k] = id
			}
		} else {
			type exactKey struct {
				px, py, pz         uint32
				nx, ny, nz         uint32
				u, v               uint32
				u2, v2             uint32
				color              core.Color
				lcr, lcg, lcb, lca uint32
				tx, ty, tz, tw     uint32
				custom             uint32
				extraUV            uint32
				extraColor         uint32
			}
			vertMap := make(map[exactKey]uint32, initCap)
			for k := range elemCount {
				orig := uint32(k)
				if indexed {
					orig = m.Indices[k]
					if mapped := visited[orig]; mapped != unvisited {
						outIndices[k] = mapped
						continue
					}
				}
				pos := cleanMeshVec3(m.Positions[orig])
				key := exactKey{
					px: math.Float32bits(pos.X),
					py: math.Float32bits(pos.Y),
					pz: math.Float32bits(pos.Z),
				}
				if hasNormals {
					nrm := cleanMeshVec3(m.Normals[orig])
					key.nx = math.Float32bits(nrm.X)
					key.ny = math.Float32bits(nrm.Y)
					key.nz = math.Float32bits(nrm.Z)
				}
				if hasUVs {
					uv := cleanMeshVec2(m.UVs[orig])
					key.u = math.Float32bits(uv.X)
					key.v = math.Float32bits(uv.Y)
				}
				if hasUV2s {
					uv2 := cleanMeshVec2(m.UV2s[orig])
					key.u2 = math.Float32bits(uv2.X)
					key.v2 = math.Float32bits(uv2.Y)
				}
				if hasColors {
					key.color = m.Colors[orig]
				}
				if hasLinearColors {
					lc := cleanMeshVec4(m.LinearColors[orig])
					key.lcr = math.Float32bits(lc.X)
					key.lcg = math.Float32bits(lc.Y)
					key.lcb = math.Float32bits(lc.Z)
					key.lca = math.Float32bits(lc.W)
				}
				if hasTangents {
					t := cleanMeshVec4(m.Tangents[orig])
					key.tx = math.Float32bits(t.X)
					key.ty = math.Float32bits(t.Y)
					key.tz = math.Float32bits(t.Z)
					key.tw = math.Float32bits(t.W)
				}
				if customKeys != nil {
					key.custom = customKeys[orig]
				}
				if extraUVKeys != nil {
					key.extraUV = extraUVKeys[orig]
				}
				if extraColorKeys != nil {
					key.extraColor = extraColorKeys[orig]
				}
				id, ok := vertMap[key]
				if !ok {
					id = appendVertex(orig)
					vertMap[key] = id
				}
				if indexed {
					visited[orig] = id
				}
				outIndices[k] = id
			}
		}
	} else {
		const attrTol = 1e-5
		tol64 := float64(posTol)
		tolSq64 := tol64 * tol64

		// Per-axis spatial cell coordinate: when |c|/tol64 <= 1e15, quantize into int64 grid
		// cells and probe {-1, 0, +1}; when |c|/tol64 > 1e15, float32 ULP exceeds tol64 by
		// orders of magnitude so no distinct float32 value can lie within posTol on that axis,
		// and exact cleaned float32 bits with offset {0} stay O(1) without int64 overflow.
		type axisCell struct {
			exact bool
			v     int64
		}
		type cellKey struct{ x, y, z axisCell }
		type repEntry struct {
			outIdx  uint32
			origIdx uint32
		}
		grid := make(map[cellKey][]repEntry, n)

		axisCellOf := func(c32 float32) axisCell {
			cc := cleanMeshFloat32(c32)
			c := float64(cc)
			if math.Abs(c)/tol64 <= 1e15 {
				return axisCell{exact: false, v: int64(math.Floor(c / tol64))}
			}
			return axisCell{exact: true, v: int64(math.Float32bits(cc))}
		}

		closeF := func(a, b float32) bool {
			return math.Abs(float64(a)-float64(b)) <= attrTol
		}
		close2 := func(a, b math3d.Vec2) bool {
			return closeF(a.X, b.X) && closeF(a.Y, b.Y)
		}
		close3 := func(a, b math3d.Vec3) bool {
			return closeF(a.X, b.X) && closeF(a.Y, b.Y) && closeF(a.Z, b.Z)
		}
		close4 := func(a, b math3d.Vec4) bool {
			return closeF(a.X, b.X) && closeF(a.Y, b.Y) && closeF(a.Z, b.Z) && closeF(a.W, b.W)
		}
		attrsMatch := func(a, b uint32) bool {
			if hasNormals && !close3(m.Normals[a], m.Normals[b]) {
				return false
			}
			if hasUVs && !close2(m.UVs[a], m.UVs[b]) {
				return false
			}
			if hasUV2s && !close2(m.UV2s[a], m.UV2s[b]) {
				return false
			}
			if hasColors && m.Colors[a] != m.Colors[b] {
				return false
			}
			if hasLinearColors && !close4(m.LinearColors[a], m.LinearColors[b]) {
				return false
			}
			if hasTangents && !close4(m.Tangents[a], m.Tangents[b]) {
				return false
			}
			for _, s := range extraSets {
				if !close2(m.ExtraUVs[s][a], m.ExtraUVs[s][b]) {
					return false
				}
			}
			for _, s := range extraColorSets {
				if !close4(m.ExtraColors[s][a], m.ExtraColors[s][b]) {
					return false
				}
			}
			for _, name := range customNames {
				attr := m.Custom[name]
				c := attr.Components
				oa, ob := int(a)*c, int(b)*c
				for j := range c {
					if !closeF(attr.Data[oa+j], attr.Data[ob+j]) {
						return false
					}
				}
			}
			return true
		}

		for k := range elemCount {
			orig := uint32(k)
			if indexed {
				orig = m.Indices[k]
				if mapped := visited[orig]; mapped != unvisited {
					outIndices[k] = mapped
					continue
				}
			}
			p := m.Positions[orig]
			px, py, pz := float64(p.X), float64(p.Y), float64(p.Z)
			ax, ay, az := axisCellOf(p.X), axisCellOf(p.Y), axisCellOf(p.Z)

			dxLo, dxHi := int64(-1), int64(1)
			if ax.exact {
				dxLo, dxHi = 0, 0
			}
			dyLo, dyHi := int64(-1), int64(1)
			if ay.exact {
				dyLo, dyHi = 0, 0
			}
			dzLo, dzHi := int64(-1), int64(1)
			if az.exact {
				dzLo, dzHi = 0, 0
			}

			found := false
			var matchedID uint32
			for dx := dxLo; dx <= dxHi && !found; dx++ {
				for dy := dyLo; dy <= dyHi && !found; dy++ {
					for dz := dzLo; dz <= dzHi && !found; dz++ {
						entries := grid[cellKey{
							x: axisCell{exact: ax.exact, v: ax.v + dx},
							y: axisCell{exact: ay.exact, v: ay.v + dy},
							z: axisCell{exact: az.exact, v: az.v + dz},
						}]
						for _, e := range entries {
							rp := outPos[e.outIdx]
							ex := px - float64(rp.X)
							ey := py - float64(rp.Y)
							ez := pz - float64(rp.Z)
							if ex*ex+ey*ey+ez*ez <= tolSq64 && attrsMatch(orig, e.origIdx) {
								matchedID = e.outIdx
								found = true
								break
							}
						}
					}
				}
			}
			if !found {
				matchedID = appendVertex(orig)
				ck := cellKey{x: ax, y: ay, z: az}
				grid[ck] = append(grid[ck], repEntry{outIdx: matchedID, origIdx: orig})
			}
			if indexed {
				visited[orig] = matchedID
			}
			outIndices[k] = matchedID
		}
	}

	if srcVerts != nil {
		m.ExtraUVs = gatherExtraUVs(m.ExtraUVs, n, srcVerts)
		m.ExtraColors = gatherExtraColors(m.ExtraColors, n, srcVerts)
		m.Custom = gatherCustom(m.Custom, n, srcVerts)
	}
	m.Positions = outPos
	m.Normals = outNrm
	m.UVs = outUV
	m.UV2s = outUV2
	m.Colors = outColors
	m.LinearColors = outLinearColors
	m.Tangents = outTangents
	m.Indices = outIndices
	return nil
}

// Transform applies an invertible affine mat to m in place: positions are transformed by
// mat, normals are transformed by the inverse-transpose of mat's w-normalized upper-left
// 3x3 (normal matrix) and re-normalized, and tangent XYZ vectors are transformed by the
// w-normalized upper-left 3x3, re-orthogonalized against the transformed normal (when
// present), and re-normalized.
//
// When the w-normalized upper-left 3x3 determinant is negative (a reflection / negative
// scale), triangle winding is reversed via [Mesh.FlipWinding] and tangent W handedness is
// negated so tangent frames and outward faces remain consistent. All other attributes (UVs,
// UV2s, Colors, LinearColors, ExtraUVs, Custom) and Groups are preserved unchanged.
//
// Non-finite, non-affine projective, singular, or nearly-singular matrices (where the
// inverse-transpose normal matrix overflows float64) and invalid meshes return an error
// wrapping [ErrInvalidMesh] without mutating m.
func (m *Mesh) Transform(mat math3d.Mat4) error {
	if m == nil {
		return fmt.Errorf("%w: nil mesh", ErrInvalidMesh)
	}
	if err := m.Validate(); err != nil {
		return err
	}
	for i, v := range mat {
		if !finite(v) {
			return fmt.Errorf("%w: transform matrix element %d is not finite", ErrInvalidMesh, i)
		}
	}
	if mat[3] != 0 || mat[7] != 0 || mat[11] != 0 || mat[15] == 0 {
		return fmt.Errorf("%w: transform matrix must be affine with non-zero w", ErrInvalidMesh)
	}
	// Normalize the affine upper-left 3x3 by mat[15] in float64 so homogeneous scaling
	// (including -Mat4Identity() and diag(1, 1, 1, -1)) keeps positions, normals, tangents,
	// and reflection winding consistent, and small/large uniform scales do not hit float32
	// determinant underflow or overflow.
	w := float64(mat[15])
	a00, a10, a20 := float64(mat[0])/w, float64(mat[1])/w, float64(mat[2])/w
	a01, a11, a21 := float64(mat[4])/w, float64(mat[5])/w, float64(mat[6])/w
	a02, a12, a22 := float64(mat[8])/w, float64(mat[9])/w, float64(mat[10])/w

	c00 := a11*a22 - a12*a21
	c10 := -(a01*a22 - a02*a21)
	c20 := a01*a12 - a02*a11

	c01 := -(a10*a22 - a12*a20)
	c11 := a00*a22 - a02*a20
	c21 := -(a00*a12 - a02*a10)

	c02 := a10*a21 - a11*a20
	c12 := -(a00*a21 - a01*a20)
	c22 := a00*a11 - a01*a10

	det3 := a00*c00 + a01*c01 + a02*c02
	if math.IsNaN(det3) || math.IsInf(det3, 0) || det3 == 0 {
		return fmt.Errorf("%w: transform matrix is singular", ErrInvalidMesh)
	}
	invDet3 := 1.0 / det3
	if math.IsNaN(invDet3) || math.IsInf(invDet3, 0) {
		return fmt.Errorf("%w: transform matrix is nearly singular", ErrInvalidMesh)
	}
	// Normal matrix N = (M3^-1)^T = cofactor(M3) / det(M3).
	// Column j of N is [c0j, c1j, c2j] * invDet3.
	n00, n10, n20 := c00*invDet3, c10*invDet3, c20*invDet3
	n01, n11, n21 := c01*invDet3, c11*invDet3, c21*invDet3
	n02, n12, n22 := c02*invDet3, c12*invDet3, c22*invDet3
	for _, v := range [9]float64{n00, n10, n20, n01, n11, n21, n02, n12, n22} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: transform normal matrix is not finite", ErrInvalidMesh)
		}
	}

	// Pre-validate all transformed positions before mutating m.
	txw, tyw, tzw := float64(mat[12])/w, float64(mat[13])/w, float64(mat[14])/w
	newPos := make([]math3d.Vec3, len(m.Positions))
	for i, p := range m.Positions {
		px, py, pz := float64(p.X), float64(p.Y), float64(p.Z)
		tp := math3d.Vec3{
			X: float32(a00*px + a01*py + a02*pz + txw),
			Y: float32(a10*px + a11*py + a12*pz + tyw),
			Z: float32(a20*px + a21*py + a22*pz + tzw),
		}
		if !finite3(tp) {
			return fmt.Errorf("%w: transformed position %d is not finite", ErrInvalidMesh, i)
		}
		newPos[i] = cleanMeshVec3(tp)
	}

	copy(m.Positions, newPos)

	hasNormals := len(m.Normals) == len(m.Positions)
	if hasNormals {
		for i, n := range m.Normals {
			nx, ny, nz := float64(n.X), float64(n.Y), float64(n.Z)
			if nx == 0 && ny == 0 && nz == 0 {
				m.Normals[i] = math3d.Vec3{}
				continue
			}
			tx := n00*nx + n01*ny + n02*nz
			ty := n10*nx + n11*ny + n12*nz
			tz := n20*nx + n21*ny + n22*nz
			if nv, ok := norm3d64(tx, ty, tz); ok {
				m.Normals[i] = nv
			} else {
				m.Normals[i] = math3d.Vec3{}
			}
		}
	}

	reflect := det3 < 0
	if len(m.Tangents) == len(m.Positions) {
		for i, t := range m.Tangents {
			tw := t.W
			if reflect {
				tw = -tw
			}
			tx0, ty0, tz0 := float64(t.X), float64(t.Y), float64(t.Z)
			if tx0 == 0 && ty0 == 0 && tz0 == 0 {
				m.Tangents[i] = cleanMeshVec4(math3d.Vec4{W: tw})
				continue
			}
			tx := a00*tx0 + a01*ty0 + a02*tz0
			ty := a10*tx0 + a11*ty0 + a12*tz0
			tz := a20*tx0 + a21*ty0 + a22*tz0
			if hasNormals {
				nv := m.Normals[i]
				nx, ny, nz := float64(nv.X), float64(nv.Y), float64(nv.Z)
				if nx*nx+ny*ny+nz*nz > 0 {
					dot := tx*nx + ty*ny + tz*nz
					tx -= nx * dot
					ty -= ny * dot
					tz -= nz * dot
				}
			}
			if tv, ok := norm3d64(tx, ty, tz); ok {
				m.Tangents[i] = cleanMeshVec4(math3d.Vec4{
					X: tv.X,
					Y: tv.Y,
					Z: tv.Z,
					W: tw,
				})
			} else {
				m.Tangents[i] = cleanMeshVec4(math3d.Vec4{W: tw})
			}
		}
	}

	if reflect {
		m.FlipWinding()
	}
	return nil
}

// norm3d64 normalizes (x, y, z) without intermediate squaring overflow or underflow.
func norm3d64(x, y, z float64) (math3d.Vec3, bool) {
	scale := max(math.Abs(x), max(math.Abs(y), math.Abs(z)))
	if scale == 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return math3d.Vec3{}, false
	}
	sx, sy, sz := x/scale, y/scale, z/scale
	l := math.Sqrt(sx*sx + sy*sy + sz*sz)
	if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
		return math3d.Vec3{}, false
	}
	inv := 1.0 / l
	v := math3d.Vec3{X: float32(sx * inv), Y: float32(sy * inv), Z: float32(sz * inv)}
	if !finite3(v) {
		return math3d.Vec3{}, false
	}
	return cleanMeshVec3(v), true
}

// Center translates m's positions in place by -c so its axis-aligned bounding box is
// centered at the origin, and returns c (the previous bounding-box center). Translating
// the centered mesh by the returned vector restores its original positions. If m is nil,
// empty, or has non-finite bounds, Center leaves m unchanged and returns [math3d.Vec3Zero].
func (m *Mesh) Center() math3d.Vec3 {
	if m == nil || len(m.Positions) == 0 {
		return math3d.Vec3{}
	}
	b := m.Bounds()
	if b.Empty() || !b.IsFinite() {
		return math3d.Vec3{}
	}
	cx := 0.5 * (float64(b.Min.X) + float64(b.Max.X))
	cy := 0.5 * (float64(b.Min.Y) + float64(b.Max.Y))
	cz := 0.5 * (float64(b.Min.Z) + float64(b.Max.Z))
	for i, p := range m.Positions {
		m.Positions[i] = cleanMeshVec3(math3d.Vec3{
			X: float32(float64(p.X) - cx),
			Y: float32(float64(p.Y) - cy),
			Z: float32(float64(p.Z) - cz),
		})
	}
	return cleanMeshVec3(math3d.Vec3{X: float32(cx), Y: float32(cy), Z: float32(cz)})
}

// BoundingSphere returns a tight [math3d.Sphere] enclosing all of m's positions, or an empty
// sphere (Radius -1, matching [math3d.AABB.BoundingSphere]) when m has no positions or
// non-finite coordinates.
//
// It evaluates both the AABB-centered minimal-radius sphere and Ritter's sphere in float64,
// keeps the smaller radius, and guarantees every finite position satisfies Sphere.Contains.
func (m Mesh) BoundingSphere() math3d.Sphere {
	if len(m.Positions) == 0 {
		return math3d.Sphere{Radius: -1}
	}
	positions := m.Positions
	p0 := positions[0]
	if !finite3(p0) {
		return math3d.Sphere{Radius: -1}
	}
	minX, maxX := 0, 0
	minY, maxY := 0, 0
	minZ, maxZ := 0, 0
	minV, maxV := p0, p0
	for i := 1; i < len(positions); i++ {
		p := positions[i]
		if !finite3(p) {
			return math3d.Sphere{Radius: -1}
		}
		if p.X < minV.X {
			minV.X = p.X
			minX = i
		}
		if p.X > maxV.X {
			maxV.X = p.X
			maxX = i
		}
		if p.Y < minV.Y {
			minV.Y = p.Y
			minY = i
		}
		if p.Y > maxV.Y {
			maxV.Y = p.Y
			maxY = i
		}
		if p.Z < minV.Z {
			minV.Z = p.Z
			minZ = i
		}
		if p.Z > maxV.Z {
			maxV.Z = p.Z
			maxZ = i
		}
	}

	// Candidate 1: AABB center + exact max vertex distance.
	acx := 0.5 * (float64(minV.X) + float64(maxV.X))
	acy := 0.5 * (float64(minV.Y) + float64(maxV.Y))
	acz := 0.5 * (float64(minV.Z) + float64(maxV.Z))
	var aMaxSq float64
	for _, p := range positions {
		dx := float64(p.X) - acx
		dy := float64(p.Y) - acy
		dz := float64(p.Z) - acz
		if d2 := dx*dx + dy*dy + dz*dz; d2 > aMaxSq {
			aMaxSq = d2
		}
	}
	aRad := math.Sqrt(aMaxSq)

	// Candidate 2: Ritter's bounding sphere seeded from the widest axis-extreme pair.
	pairDistSq := func(i, j int) float64 {
		a, b := positions[i], positions[j]
		dx := float64(b.X) - float64(a.X)
		dy := float64(b.Y) - float64(a.Y)
		dz := float64(b.Z) - float64(a.Z)
		return dx*dx + dy*dy + dz*dz
	}
	pIdx, qIdx := minX, maxX
	bestD2 := pairDistSq(minX, maxX)
	if d2 := pairDistSq(minY, maxY); d2 > bestD2 {
		pIdx, qIdx, bestD2 = minY, maxY, d2
	}
	if d2 := pairDistSq(minZ, maxZ); d2 > bestD2 {
		pIdx, qIdx, bestD2 = minZ, maxZ, d2
	}
	pa, pb := m.Positions[pIdx], m.Positions[qIdx]
	rcx := 0.5 * (float64(pa.X) + float64(pb.X))
	rcy := 0.5 * (float64(pa.Y) + float64(pb.Y))
	rcz := 0.5 * (float64(pa.Z) + float64(pb.Z))
	rRad := 0.5 * math.Sqrt(bestD2)
	rRadSq := rRad * rRad
	for _, p := range m.Positions {
		dx := float64(p.X) - rcx
		dy := float64(p.Y) - rcy
		dz := float64(p.Z) - rcz
		d2 := dx*dx + dy*dy + dz*dz
		if d2 > rRadSq {
			d := math.Sqrt(d2)
			newR := 0.5 * (rRad + d)
			k := (newR - rRad) / d
			rcx += dx * k
			rcy += dy * k
			rcz += dz * k
			rRad = newR
			rRadSq = newR * newR
		}
	}

	cx, cy, cz := acx, acy, acz
	if rRad < aRad {
		cx, cy, cz = rcx, rcy, rcz
	}

	center := math3d.Vec3{X: float32(cx), Y: float32(cy), Z: float32(cz)}
	var maxDistSq float64
	for _, p := range m.Positions {
		dx := float64(p.X) - float64(center.X)
		dy := float64(p.Y) - float64(center.Y)
		dz := float64(p.Z) - float64(center.Z)
		if d2 := dx*dx + dy*dy + dz*dz; d2 > maxDistSq {
			maxDistSq = d2
		}
	}
	radius := float32(math.Sqrt(maxDistSq))
	if !finite(radius) {
		return math3d.Sphere{Radius: -1}
	}
	// Absorb at most a couple ULPs of float32 rounding so Sphere.Contains(p) is true for every vertex.
	for _, p := range m.Positions {
		distSq := center.DistSq(p)
		if !finite(distSq) {
			continue
		}
		for distSq > radius*radius {
			next := math.Nextafter32(radius, float32(math.Inf(1)))
			if !finite(next) {
				return math3d.Sphere{Radius: -1}
			}
			radius = next
		}
	}
	return math3d.Sphere{Center: center, Radius: radius}
}

// ToNonIndexed expands an indexed [Mesh] into non-indexed vertex arrays (with Indices nil),
// preserving every per-vertex attribute (Positions, Normals, UVs, UV2s, Colors, LinearColors,
// Tangents, ExtraUVs, Custom) and [Mesh.Groups]. If m is already non-indexed, an independent
// deep copy with Indices nil is returned. If m has no positions or an out-of-range index, an
// empty Mesh is returned.
func (m Mesh) ToNonIndexed() Mesh {
	n := len(m.Positions)
	if n == 0 {
		return Mesh{}
	}
	if !m.Indexed() {
		out := cloneMeshFull(m)
		out.Indices = nil
		return out
	}
	for _, idx := range m.Indices {
		if uint64(idx) >= uint64(n) {
			return Mesh{}
		}
	}
	count := len(m.Indices)
	out := Mesh{
		Positions: make([]math3d.Vec3, count),
		Groups:    slices.Clone(m.Groups),
		Faces:     slices.Clone(m.Faces),
	}
	hasNormals := len(m.Normals) == n
	hasUVs := len(m.UVs) == n
	hasUV2s := len(m.UV2s) == n
	hasColors := len(m.Colors) == n
	hasLinearColors := len(m.LinearColors) == n
	hasTangents := len(m.Tangents) == n

	if hasNormals {
		out.Normals = make([]math3d.Vec3, count)
	}
	if hasUVs {
		out.UVs = make([]math3d.Vec2, count)
	}
	if hasUV2s {
		out.UV2s = make([]math3d.Vec2, count)
	}
	if hasColors {
		out.Colors = make([]core.Color, count)
	}
	if hasLinearColors {
		out.LinearColors = make([]math3d.Vec4, count)
	}
	if hasTangents {
		out.Tangents = make([]math3d.Vec4, count)
	}

	for k, idx := range m.Indices {
		out.Positions[k] = m.Positions[idx]
		if hasNormals {
			out.Normals[k] = m.Normals[idx]
		}
		if hasUVs {
			out.UVs[k] = m.UVs[idx]
		}
		if hasUV2s {
			out.UV2s[k] = m.UV2s[idx]
		}
		if hasColors {
			out.Colors[k] = m.Colors[idx]
		}
		if hasLinearColors {
			out.LinearColors[k] = m.LinearColors[idx]
		}
		if hasTangents {
			out.Tangents[k] = m.Tangents[idx]
		}
	}
	out.ExtraUVs = gatherExtraUVs(m.ExtraUVs, n, m.Indices)
	out.ExtraColors = gatherExtraColors(m.ExtraColors, n, m.Indices)
	out.Custom = gatherCustom(m.Custom, n, m.Indices)
	return out
}

// FlipWinding reverses the winding order of every triangle in m in place (swapping the
// second and third corners of each triangle) for both indexed and non-indexed meshes.
// For non-indexed meshes, every per-vertex attribute whose length matches len(m.Positions)
// is swapped in lockstep so attributes stay paired with their vertices. Groups remain valid.
func (m *Mesh) FlipWinding() {
	if m == nil {
		return
	}
	if len(m.Indices) > 0 {
		for i := 0; i+2 < len(m.Indices); i += 3 {
			m.Indices[i+1], m.Indices[i+2] = m.Indices[i+2], m.Indices[i+1]
		}
		return
	}
	n := len(m.Positions)
	hasNormals := len(m.Normals) == n
	hasUVs := len(m.UVs) == n
	hasUV2s := len(m.UV2s) == n
	hasColors := len(m.Colors) == n
	hasLinearColors := len(m.LinearColors) == n
	hasTangents := len(m.Tangents) == n

	var extraSets [][]math3d.Vec2
	for _, set := range m.ExtraUVs {
		if len(set) == n {
			extraSets = append(extraSets, set)
		}
	}
	var extraColorSets [][]math3d.Vec4
	for _, set := range m.ExtraColors {
		if len(set) == n {
			extraColorSets = append(extraColorSets, set)
		}
	}
	var customAttrs []VertexAttribute
	for _, attr := range m.Custom {
		if ((attr.Components >= 1 && attr.Components <= 4) || attr.Components == 16) && n > 0 && len(attr.Data)%attr.Components == 0 && len(attr.Data)/attr.Components == n {
			customAttrs = append(customAttrs, attr)
		}
	}

	for i := 0; i+2 < n; i += 3 {
		a, b := i+1, i+2
		m.Positions[a], m.Positions[b] = m.Positions[b], m.Positions[a]
		if hasNormals {
			m.Normals[a], m.Normals[b] = m.Normals[b], m.Normals[a]
		}
		if hasUVs {
			m.UVs[a], m.UVs[b] = m.UVs[b], m.UVs[a]
		}
		if hasUV2s {
			m.UV2s[a], m.UV2s[b] = m.UV2s[b], m.UV2s[a]
		}
		if hasColors {
			m.Colors[a], m.Colors[b] = m.Colors[b], m.Colors[a]
		}
		if hasLinearColors {
			m.LinearColors[a], m.LinearColors[b] = m.LinearColors[b], m.LinearColors[a]
		}
		if hasTangents {
			m.Tangents[a], m.Tangents[b] = m.Tangents[b], m.Tangents[a]
		}
		for _, set := range extraSets {
			set[a], set[b] = set[b], set[a]
		}
		for _, set := range extraColorSets {
			set[a], set[b] = set[b], set[a]
		}
		for _, attr := range customAttrs {
			c := attr.Components
			oa, ob := a*c, b*c
			for j := range c {
				attr.Data[oa+j], attr.Data[ob+j] = attr.Data[ob+j], attr.Data[oa+j]
			}
		}
	}
}

func cloneMeshFull(m Mesh) Mesh {
	var extraUVs [][]math3d.Vec2
	if len(m.ExtraUVs) > 0 {
		extraUVs = make([][]math3d.Vec2, len(m.ExtraUVs))
		for i, set := range m.ExtraUVs {
			if len(set) > 0 {
				extraUVs[i] = slices.Clone(set)
			}
		}
	}
	var extraColors [][]math3d.Vec4
	if len(m.ExtraColors) > 0 {
		extraColors = make([][]math3d.Vec4, len(m.ExtraColors))
		for i, set := range m.ExtraColors {
			if len(set) > 0 {
				extraColors[i] = slices.Clone(set)
			}
		}
	}
	var custom map[string]VertexAttribute
	if len(m.Custom) > 0 {
		custom = make(map[string]VertexAttribute, len(m.Custom))
		for name, attr := range m.Custom {
			custom[name] = VertexAttribute{
				Format:     attr.Format,
				Components: attr.Components,
				Data:       slices.Clone(attr.Data),
			}
		}
	}
	return Mesh{
		Positions:    slices.Clone(m.Positions),
		Normals:      slices.Clone(m.Normals),
		UVs:          slices.Clone(m.UVs),
		Indices:      slices.Clone(m.Indices),
		Colors:       slices.Clone(m.Colors),
		LinearColors: slices.Clone(m.LinearColors),
		Tangents:     slices.Clone(m.Tangents),
		UV2s:         slices.Clone(m.UV2s),
		ExtraUVs:     extraUVs,
		ExtraColors:  extraColors,
		Custom:       custom,
		Groups:       slices.Clone(m.Groups),
		Faces:        slices.Clone(m.Faces),
	}
}
