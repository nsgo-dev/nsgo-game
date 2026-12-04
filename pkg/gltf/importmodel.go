package gltf

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	pathpkg "path"
	"strings"

	"github.com/hschendel/stl"
	"github.com/udhos/gwob"
)

// LoadModelFS loads a glTF, OBJ, or STL model from fsys. OBJ and STL files are
// converted to an in-memory glTF document so downstream scene and renderer
// code has one model contract. OBJ groups become named glTF nodes.
func LoadModelFS(fsys fs.FS, path string) (*Document, error) {
	ext := strings.ToLower(pathpkg.Ext(path))
	if ext != ".obj" && ext != ".stl" {
		return LoadFS(fsys, path)
	}
	data, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, fmt.Errorf("gltf: read model %s: %w", path, err)
	}
	if ext == ".stl" {
		return importSTL(data, path)
	}
	return importOBJ(fsys, path, data)
}

type importedPrimitive struct {
	indices  []uint32
	material *gwob.Material
}

type importedMesh struct {
	name       string
	primitives []importedPrimitive
}

func importOBJ(fsys fs.FS, path string, data []byte) (*Document, error) {
	obj, err := gwob.NewObjFromBuf(path, data, &gwob.ObjParserOptions{})
	if err != nil {
		return nil, fmt.Errorf("gltf: parse OBJ %s: %w", path, err)
	}
	stride := obj.StrideSize / 4
	count := obj.NumberOfElements()
	if stride < 3 || count == 0 {
		return nil, fmt.Errorf("gltf: OBJ %s has no vertices", path)
	}
	positions := make([][3]float32, count)
	uvs := make([][2]float32, count)
	normals := make([][3]float32, count)
	hasNormals := obj.NormCoordFound
	for i := range count {
		base := i * stride
		copy(positions[i][:], obj.Coord[base:base+3])
		if obj.TextCoordFound {
			copy(uvs[i][:], obj.Coord[base+obj.StrideOffsetTexture/4:base+obj.StrideOffsetTexture/4+2])
		}
		if hasNormals {
			copy(normals[i][:], obj.Coord[base+obj.StrideOffsetNormal/4:base+obj.StrideOffsetNormal/4+3])
		}
	}
	if !hasNormals {
		generateNormals(positions, obj.Indices, normals)
	}
	materials := gwob.NewMaterialLib()
	if obj.Mtllib != "" {
		mtlPath := pathpkg.Join(pathpkg.Dir(path), obj.Mtllib)
		mtlData, readErr := fs.ReadFile(fsys, mtlPath)
		if readErr != nil {
			return nil, fmt.Errorf("gltf: OBJ %s references missing MTL %s: %w", path, mtlPath, readErr)
		}
		materials, err = gwob.ReadMaterialLibFromBuf(mtlData, &gwob.ObjParserOptions{})
		if err != nil {
			return nil, fmt.Errorf("gltf: parse MTL %s: %w", mtlPath, err)
		}
	}
	meshes := make([]importedMesh, 0, len(obj.Groups))
	for i, group := range obj.Groups {
		name := group.Name
		if name == "" {
			name = fmt.Sprintf("group_%d", i)
		}
		end := group.IndexBegin + group.IndexCount
		if group.IndexBegin < 0 || end > len(obj.Indices) {
			return nil, fmt.Errorf("gltf: OBJ %s group %q has an invalid face range", path, name)
		}
		idx := make([]uint32, group.IndexCount)
		for j, v := range obj.Indices[group.IndexBegin:end] {
			if v < 0 || v >= count {
				return nil, fmt.Errorf("gltf: OBJ %s group %q references vertex %d", path, name, v)
			}
			idx[j] = uint32(v)
		}
		meshes = append(meshes, importedMesh{name: name, primitives: []importedPrimitive{{indices: idx, material: materials.Lib[group.Usemtl]}}})
	}
	if len(meshes) == 0 {
		idx := make([]uint32, len(obj.Indices))
		for i, v := range obj.Indices {
			idx[i] = uint32(v)
		}
		meshes = append(meshes, importedMesh{name: pathpkg.Base(path), primitives: []importedPrimitive{{indices: idx}}})
	}
	return encodeImported(path, positions, normals, uvs, meshes)
}

func importSTL(data []byte, path string) (*Document, error) {
	solid, err := stl.ReadAll(bytesReader(data))
	if err != nil {
		return nil, fmt.Errorf("gltf: parse STL %s: %w", path, err)
	}
	positions := make([][3]float32, 0, len(solid.Triangles)*3)
	normals := make([][3]float32, 0, len(solid.Triangles)*3)
	indices := make([]uint32, 0, len(solid.Triangles)*3)
	for _, tri := range solid.Triangles {
		start := uint32(len(positions))
		var p [3][3]float32
		for i := range 3 {
			p[i] = [3]float32{tri.Vertices[i][0], tri.Vertices[i][1], tri.Vertices[i][2]}
			positions = append(positions, p[i])
		}
		n := faceNormal(p[0], p[1], p[2])
		normals = append(normals, n, n, n)
		indices = append(indices, start, start+1, start+2)
	}
	if len(positions) == 0 {
		return nil, fmt.Errorf("gltf: STL %s has no triangles", path)
	}
	return encodeImported(path, positions, normals, nil, []importedMesh{{name: pathpkg.Base(path), primitives: []importedPrimitive{{indices: indices}}}})
}

type byteReader struct {
	data []byte
	off  int
}

func bytesReader(data []byte) *byteReader { return &byteReader{data: data} }
func (r *byteReader) Read(p []byte) (int, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}
func (r *byteReader) Seek(off int64, whence int) (int64, error) {
	var n int64
	switch whence {
	case 0:
		n = off
	case 1:
		n = int64(r.off) + off
	case 2:
		n = int64(len(r.data)) + off
	default:
		return 0, fmt.Errorf("invalid seek")
	}
	if n < 0 || n > int64(len(r.data)) {
		return 0, fmt.Errorf("seek out of range")
	}
	r.off = int(n)
	return n, nil
}

func encodeImported(name string, positions, normals [][3]float32, uvs [][2]float32, meshes []importedMesh) (*Document, error) {
	if len(normals) != len(positions) {
		return nil, fmt.Errorf("gltf: imported model %s has mismatched normals", name)
	}
	buf := make([]byte, 0, len(positions)*32)
	add := func(data []byte) int {
		for len(buf)%4 != 0 {
			buf = append(buf, 0)
		}
		at := len(buf)
		buf = append(buf, data...)
		return at
	}
	encodeVec3 := func(v [][3]float32) []byte {
		out := make([]byte, len(v)*12)
		for i, p := range v {
			for j, x := range p {
				binary.LittleEndian.PutUint32(out[(i*3+j)*4:], math.Float32bits(x))
			}
		}
		return out
	}
	encodeVec2 := func(v [][2]float32) []byte {
		out := make([]byte, len(v)*8)
		for i, p := range v {
			for j, x := range p {
				binary.LittleEndian.PutUint32(out[(i*2+j)*4:], math.Float32bits(x))
			}
		}
		return out
	}
	views := []map[string]any{}
	accessors := []map[string]any{}
	addAccessor := func(data []byte, count int, typ string, component int) int {
		off := add(data)
		views = append(views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": len(data), "target": 34962})
		accessors = append(accessors, map[string]any{"bufferView": len(views) - 1, "componentType": component, "count": count, "type": typ})
		return len(accessors) - 1
	}
	posAcc := addAccessor(encodeVec3(positions), len(positions), "VEC3", 5126)
	normAcc := addAccessor(encodeVec3(normals), len(normals), "VEC3", 5126)
	uvAcc := -1
	if len(uvs) == len(positions) {
		uvAcc = addAccessor(encodeVec2(uvs), len(uvs), "VEC2", 5126)
	}
	mats := []map[string]any{}
	nodes := []map[string]any{}
	glMeshes := []map[string]any{}
	for _, m := range meshes {
		prims := []map[string]any{}
		for _, p := range m.primitives {
			idata := make([]byte, len(p.indices)*4)
			for i, v := range p.indices {
				binary.LittleEndian.PutUint32(idata[i*4:], v)
			}
			ia := addAccessor(idata, len(p.indices), "SCALAR", 5125)
			attrs := map[string]any{"POSITION": posAcc, "NORMAL": normAcc}
			if uvAcc >= 0 {
				attrs["TEXCOORD_0"] = uvAcc
			}
			pm := map[string]any{"attributes": attrs, "indices": ia}
			if p.material != nil {
				mi := len(mats)
				mats = append(mats, objMaterial(*p.material))
				pm["material"] = mi
			}
			prims = append(prims, pm)
		}
		glMeshes = append(glMeshes, map[string]any{"name": m.name, "primitives": prims})
		nodes = append(nodes, map[string]any{"name": m.name, "mesh": len(glMeshes) - 1})
	}
	root := map[string]any{"asset": map[string]any{"version": "2.0", "generator": "nsgo-dev/game mesh importer"}, "scene": 0, "scenes": []any{map[string]any{"nodes": func() []int {
		v := make([]int, len(nodes))
		for i := range v {
			v[i] = i
		}
		return v
	}()}}, "nodes": nodes, "meshes": glMeshes, "accessors": accessors, "bufferViews": views, "buffers": []any{map[string]any{"byteLength": len(buf), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf)}}, "materials": mats}
	jsonData, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	return Load(jsonData, nil)
}

func objMaterial(m gwob.Material) map[string]any {
	color := m.Kd
	if color == [3]float32{} {
		color = [3]float32{1, 1, 1}
	}
	alpha := float32(1)
	if m.D > 0 {
		alpha = m.D
	}
	if m.Tr > 0 {
		alpha = 1 - m.Tr
	}
	out := map[string]any{"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{color[0], color[1], color[2], alpha}, "metallicFactor": 0, "roughnessFactor": 1}}
	if alpha < .999 {
		out["alphaMode"] = "BLEND"
	}
	return out
}
func generateNormals(pos [][3]float32, idx []int, out [][3]float32) {
	for i := 0; i+2 < len(idx); i += 3 {
		a, b, c := pos[idx[i]], pos[idx[i+1]], pos[idx[i+2]]
		n := faceNormal(a, b, c)
		out[idx[i]] = n
		out[idx[i+1]] = n
		out[idx[i+2]] = n
	}
}
func faceNormal(a, b, c [3]float32) [3]float32 {
	ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
	x, y, z := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
	l := float32(math.Sqrt(float64(x*x + y*y + z*z)))
	if l == 0 {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{x / l, y / l, z / l}
}
