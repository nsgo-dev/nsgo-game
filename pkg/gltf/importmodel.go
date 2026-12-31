package gltf

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // map_Pr, map_Pm, map_Kd, and map_d may be JPEG images.
	"image/png"
	"io/fs"
	"math"
	pathpkg "path"
	"strconv"
	"strings"

	"github.com/hschendel/stl"
	"github.com/udhos/gwob"
)

// LoadModelFS loads a glTF, VRM, OBJ, STL, PLY, FBX, 3MF, Collada, PCD, or USD/USDZ model from fsys by the extension of path, in any case. A .gltf, .glb, or .vrm file loads with LoadFS. An OBJ, STL, PLY, FBX, 3MF, Collada, PCD, or USD/USDZ file is converted to an in-memory glTF document, so downstream scene, renderer, physics and navmesh code keep one model contract:
//
//   - OBJ: each o or g statement becomes a node with a mesh of the same name, and each material the object uses becomes one primitive of that mesh, with the vertices its faces use. Faces of more than three corners, convex or concave, are triangulated, as in PLY files. Faces without vn get area-weighted smooth normals across faces sharing a non-zero smoothing group (s <group> or s on), and flat face normals for s off, s 0, or across smoothing-group boundaries. Texture coordinates are flipped from OBJ's bottom-left origin to glTF's top-left one. The mtllib file is resolved relative to the .obj, and its Kd, d or Tr, Ke, Pr and Pm become baseColorFactor, alpha (with alphaMode BLEND below 1), emissiveFactor, roughnessFactor (falling back from Ns/Ks when Pr is omitted, or 1 when all are absent) and metallicFactor (0 when absent), all clamped to [0, 1]. In a file whose header names a version of Blender, which writes Pr and Pm only on request, Ns, Ka, illum, map_Ns and map_refl give the roughness and metallic of its Principled shader instead. Its maps are PNG, JPEG, or WebP images resolved relative to the .mtl: map_Kd becomes baseColorTexture (combined with map_d opacity into alpha with alphaMode BLEND when map_d is set); map_Ke becomes emissiveTexture (with emissiveFactor defaulting to white when Ke is absent); map_Bump, bump or norm becomes normalTexture (with -bm as scale); map_Pr and map_Pm, greyscale images of one size, are packed into one PNG as the green and blue channels of metallicRoughnessTexture. Texture map options -s uScale vScale [wScale] and -o uOffset vOffset [wOffset] map to KHR_texture_transform.
//   - STL, ASCII or binary: one node and mesh named after the file, with flat normals derived from each facet's winding (the facet normals in the file are ignored).
//   - PLY, ASCII or binary (little- or big-endian): one node and mesh named after the file, supporting triangle/polygon meshes and point clouds (ModePoints when 0 faces), with POSITION, optional NORMAL, COLOR_0, TEXCOORD_0, and custom scalar attributes.
//   - FBX, binary (v7100–v7700, including zlib-compressed arrays) or ASCII: normalized from GlobalSettings axes and UnitScaleFactor (default 1 cm = 0.01 m) to glTF right-handed Y-up meters, with triangulated polygons, normals (or smoothing-group/flat normals when omitted), multi-set UVs (V-flipped), vertex colors, multi-material primitives, Phong/Lambert/PBR materials with embedded Video Content or external PNG/JPEG/WebP textures, node hierarchies (including PreRotation/PostRotation/RotationOrder/pivots/geometric transforms), skeletal skins (top-4 normalized joints), BlendShape morph targets, and keyframe TRS and morph-weight animations.
//   - 3MF (.3mf): Open Packaging Conventions ZIP container with model units scaled to meters (default millimeter = 0.001 m; preserves 3MF's right-handed Z-up axes without rotation), multi-level component hierarchies and 3x4 affine transforms, external part references (p:path), base materials (sRGB-to-linear baseColorFactor), color groups (COLOR_0), and flat face normals.
//   - Collada (.dae): XML scene graph with <asset> unit scaling and up-axis (Y_UP, Z_UP, X_UP) conversion to right-handed Y-up meters, triangulated <triangles>/<polylist>/<polygons> and <lines>, multi-input attributes (POSITION, NORMAL, V-flipped TEXCOORD_0/1, COLOR_0), Lambert/Phong/Blinn/Constant materials with safe fs.FS texture resolution, and nested <node>/<instance_node> hierarchies.
//   - PCD (.pcd): Point Cloud Library ASCII, binary, and binary_compressed (LZF, SoA de-interleaved) point clouds as ModePoints primitives with POSITION, optional NORMAL, COLOR_0 (packed rgb/rgba), and _intensity custom attributes.
//   - USD / USDZ (.usdz, .usda, .usdc, .usd): OpenUSD ASCII (.usda), binary Crate (.usdc), and ZIP-packaged USDZ (.usdz) stages normalized from upAxis (Y or Z) and metersPerUnit to glTF right-handed Y-up meters, with Xform hierarchies, triangulated polygon Mesh geometry (handling leftHanded winding, GeomSubset multi-material primitives, faceVarying/vertex/uniform/constant normals and V-flipped primvars:st UVs), UsdPreviewSurface + UsdUVTexture PBR materials and embedded/relative textures, and timeSamples transform animations.
//
// No unit or axis conversion is applied to OBJ, STL, PLY, or PCD; 3MF scales units to meters without rotating axes, while FBX, Collada, and USD normalize both units and axes to glTF right-handed Y-up meters. A malformed file, a missing .mtl or texture, and a face that mixes vertices with and without texture coordinates or normals are errors naming the file and the line or byte offset.
func LoadModelFS(fsys fs.FS, path string) (*Document, error) {
	return LoadModelFSWithOptions(fsys, path, LoadOptions{})
}

// LoadModelFSWithOptions is [LoadModelFS] passing opts to [LoadFSWithOptions]
// for glTF/GLB/VRM files.
func LoadModelFSWithOptions(fsys fs.FS, path string, opts LoadOptions) (*Document, error) {
	ext := strings.ToLower(pathpkg.Ext(path))
	switch ext {
	case ".obj", ".stl", ".ply", ".fbx", ".3mf", ".dae", ".pcd", ".usdz", ".usda", ".usdc", ".usd":
	default:
		return LoadFSWithOptions(fsys, path, opts)
	}
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	switch ext {
	case ".ply":
		return LoadPLYFS(fsys, path)
	case ".fbx":
		return LoadFBXFS(fsys, path)
	case ".3mf":
		return Load3MFFS(fsys, path)
	case ".dae":
		return LoadColladaFS(fsys, path)
	case ".pcd":
		return LoadPCDFS(fsys, path)
	case ".usdz":
		return LoadUSDZFS(fsys, path)
	case ".usda":
		return LoadUSDAFS(fsys, path)
	case ".usdc":
		return LoadUSDCFS(fsys, path)
	case ".usd":
		return LoadUSDFS(fsys, path)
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

// importedModel is an OBJ or STL file converted to the parts of a glTF document: the vertices of the file, which the primitives of every mesh index, the meshes (one node each), and the materials and embedded images they use.
type importedModel struct {
	positions        [][3]float32
	normals          [][3]float32
	uvs              [][2]float32 // nil when the file has no texture coordinates
	meshes           []importedMesh
	materials        []map[string]any
	images           []importedImage
	usesTexTransform bool
	usesTextureWebP  bool
}

type importedMesh struct {
	name       string
	primitives []importedPrimitive
}

type importedPrimitive struct {
	indices []uint32
	// faces is Primitive.Faces for indices, nil for a format without polygons.
	faces []uint32
	// triSmooth holds one smoothing group ID per triangle (len == len(indices)/3)
	// when imported from OBJ; 0 means flat-shaded (s off / s 0 / unspecified).
	triSmooth []int
	// material indexes importedModel.materials, or is -1 for none.
	material int
}

type importedImage struct {
	data     []byte
	mimeType string
}

func importOBJ(fsys fs.FS, path string, data []byte) (*Document, error) {
	polygons, err := scanOBJFaces(data)
	if err != nil {
		return nil, fmt.Errorf("gltf: parse OBJ %s: %w", path, err)
	}
	normalized := normalizeOBJSmoothOn(data)
	// gwob drops a malformed line, such as a face with an out-of-range index, and only logs it; the first such message becomes the error.
	var parseErr error
	opts := &gwob.ObjParserOptions{Logger: func(msg string) {
		if parseErr == nil {
			parseErr = objParseError(msg)
		}
	}}
	obj, err := gwob.NewObjFromBuf(path, normalized, opts)
	if err == nil {
		err = parseErr
	}
	if err != nil {
		return nil, fmt.Errorf("gltf: parse OBJ %s: %w", path, err)
	}
	stride := obj.StrideSize / 4
	count := obj.NumberOfElements()
	if count == 0 || len(obj.Indices) == 0 {
		return nil, fmt.Errorf("gltf: OBJ %s has no faces", path)
	}
	if len(obj.Coord) != count*stride {
		return nil, fmt.Errorf("gltf: OBJ %s has %d vertex values, not a whole number of %d-value vertices", path, len(obj.Coord), stride)
	}
	m := &importedModel{positions: make([][3]float32, count), normals: make([][3]float32, count)}
	if obj.TextCoordFound {
		m.uvs = make([][2]float32, count)
	}
	tex, norm := obj.StrideOffsetTexture/4, obj.StrideOffsetNormal/4
	for i := range count {
		v := obj.Coord[i*stride : (i+1)*stride]
		copy(m.positions[i][:], v[:3])
		if m.uvs != nil {
			m.uvs[i] = [2]float32{v[tex], 1 - v[tex+1]}
		}
		if obj.NormCoordFound {
			copy(m.normals[i][:], v[norm:norm+3])
		}
	}
	// gwob fans every face from its first corner, which fits convex faces only.
	retriangulateFaces(obj.Indices, polygons, 1, m.positions)

	mtl := map[string]*mtlMaterial{}
	mtlPath := ""
	if obj.Mtllib != "" {
		mtlPath = pathpkg.Join(pathpkg.Dir(path), strings.ReplaceAll(obj.Mtllib, `\`, "/"))
		mtlData, err := fs.ReadFile(fsys, mtlPath)
		if err != nil {
			return nil, fmt.Errorf("gltf: OBJ %s: mtllib %s: %w", path, mtlPath, err)
		}
		if mtl, err = parseMTL(mtlData); err != nil {
			return nil, fmt.Errorf("gltf: OBJ %s: parse MTL %s: %w", path, mtlPath, err)
		}
	}
	materialIndex := map[string]int{}
	imageIndex := map[string]int{}
	material := func(name string) (int, error) {
		if i, ok := materialIndex[name]; ok {
			return i, nil
		}
		mm := mtl[name]
		if mm == nil {
			// usemtl naming no material of the library (or with no library) draws with the default material, as other importers do.
			return -1, nil
		}
		out := mm.gltf()
		pbr := out["pbrMetallicRoughness"].(map[string]any)
		if mm.mapKd.file != "" || mm.mapD.file != "" {
			var img int
			var err error
			var activeMap mtlMap
			if mm.mapD.file != "" {
				img, activeMap, err = m.baseColorAlphaImage(fsys, mtlPath, mm.mapKd, mm.mapD, imageIndex)
				if err != nil {
					return 0, err
				}
				out["alphaMode"] = "BLEND"
			} else {
				img, err = m.image(fsys, mtlPath, mm.mapKd, imageIndex)
				if err != nil {
					return 0, err
				}
				activeMap = mm.mapKd
			}
			pbr["baseColorTexture"] = m.textureInfo(img, activeMap)
		}
		if mm.mapKe.file != "" {
			img, err := m.image(fsys, mtlPath, mm.mapKe, imageIndex)
			if err != nil {
				return 0, err
			}
			out["emissiveTexture"] = m.textureInfo(img, mm.mapKe)
			if !mm.hasKe {
				// glTF multiplies emissiveTexture by emissiveFactor (default 0,0,0), so default to white when Ke was omitted.
				out["emissiveFactor"] = []float32{1, 1, 1}
			}
		}
		if mm.bump.file != "" {
			img, err := m.image(fsys, mtlPath, mm.bump, imageIndex)
			if err != nil {
				return 0, err
			}
			normal := m.textureInfo(img, mm.bump)
			if mm.bumpScale != 1 {
				normal["scale"] = mm.bumpScale
			}
			out["normalTexture"] = normal
		}
		if mm.mapPr.file != "" || mm.mapPm.file != "" {
			img, activeMap, err := m.metallicRoughnessImage(fsys, mtlPath, mm.mapPr, mm.mapPm, imageIndex)
			switch {
			case err == nil:
				pbr["metallicRoughnessTexture"] = m.textureInfo(img, activeMap)
			case mm.blender != nil && mm.blender.legacyMaps:
				// Blender names its maps in any format and size, and by paths of the machine it ran on. A model that only lacks these two still opens, with plain factors.
				pbr["roughnessFactor"], pbr["metallicFactor"] = mm.blender.roughness, mm.blender.metallic
			default:
				return 0, err
			}
		}
		i := len(m.materials)
		m.materials = append(m.materials, out)
		materialIndex[name] = i
		return i, nil
	}

	// gwob starts a new group at every o, g, usemtl and s change; groups of one name become one mesh, with one primitive per material.
	meshOf := map[string]int{}
	for _, group := range obj.Groups {
		if group.IndexCount <= 0 {
			continue
		}
		name := group.Name
		if name == "" {
			name = strings.TrimSuffix(pathpkg.Base(path), pathpkg.Ext(path))
		}
		end := group.IndexBegin + group.IndexCount
		if group.IndexBegin < 0 || end > len(obj.Indices) {
			return nil, fmt.Errorf("gltf: OBJ %s group %q has an invalid face range", path, name)
		}
		mi, ok := meshOf[name]
		if !ok {
			mi = len(m.meshes)
			meshOf[name] = mi
			m.meshes = append(m.meshes, importedMesh{name: name})
		}
		mat, err := material(group.Usemtl)
		if err != nil {
			return nil, fmt.Errorf("gltf: OBJ %s: %w", path, err)
		}
		mesh := &m.meshes[mi]
		pi := -1
		for i, p := range mesh.primitives {
			if p.material == mat {
				pi = i
				break
			}
		}
		if pi < 0 {
			pi = len(mesh.primitives)
			mesh.primitives = append(mesh.primitives, importedPrimitive{material: mat})
		}
		prim := &mesh.primitives[pi]
		for _, v := range obj.Indices[group.IndexBegin:end] {
			if v < 0 || v >= count {
				return nil, fmt.Errorf("gltf: OBJ %s group %q references vertex %d of %d", path, name, v, count)
			}
			prim.indices = append(prim.indices, uint32(v))
		}
		prim.faces = faceCorners(prim.faces, polygons, group.IndexBegin, end)
		for tri := 0; tri+2 < group.IndexCount; tri += 3 {
			prim.triSmooth = append(prim.triSmooth, group.Smooth)
		}
	}
	if !obj.NormCoordFound {
		m.computeNormals()
	}
	return m.encode(path)
}

// normalizeOBJSmoothOn rewrites standalone "s on" lines (case-insensitive) to
// "s 1" while preserving exact line counts so gwob parses them as smoothing
// group 1 instead of logging a boolean smooth error.
func normalizeOBJSmoothOn(data []byte) []byte {
	lines := strings.Split(string(data), "\n")
	changed := false
	for i, raw := range lines {
		cr := ""
		line := raw
		if strings.HasSuffix(line, "\r") {
			cr = "\r"
			line = line[:len(line)-1]
		}
		trimmed := strings.TrimSpace(line)
		fields := strings.Fields(trimmed)
		if len(fields) == 2 && fields[0] == "s" && strings.EqualFold(fields[1], "on") {
			lines[i] = "s 1" + cr
			changed = true
		}
	}
	if !changed {
		return data
	}
	return []byte(strings.Join(lines, "\n"))
}

func canonicalPosKey(p [3]float32) [3]uint32 {
	canon := func(v float32) uint32 {
		if v == 0 {
			return 0
		}
		return math.Float32bits(v)
	}
	return [3]uint32{canon(p[0]), canon(p[1]), canon(p[2])}
}

// computeNormals generates vertex normals when the OBJ omitted vn statements.
// Triangles in a non-zero smoothing group accumulate area-weighted face normals
// across all triangles in the same mesh and smoothing group sharing a 3D
// position. Triangles with smoothing group 0 (s off / s 0 / unspecified) get
// unshared vertices with flat face normals.
func (m *importedModel) computeNormals() {
	type smoothPosKey struct {
		mesh   int
		smooth int
		pos    [3]uint32
	}
	type smoothVertKey struct {
		mesh   int
		smooth int
		oldIdx uint32
	}

	accum := map[smoothPosKey][3]float64{}
	for mi := range m.meshes {
		for pi := range m.meshes[mi].primitives {
			p := &m.meshes[mi].primitives[pi]
			for t := 0; t+2 < len(p.indices); t += 3 {
				sg := 0
				if ti := t / 3; ti < len(p.triSmooth) {
					sg = p.triSmooth[ti]
				}
				if sg == 0 {
					continue
				}
				a, b, c := p.indices[t], p.indices[t+1], p.indices[t+2]
				pa, pb, pc := m.positions[a], m.positions[b], m.positions[c]
				ux, uy, uz := float64(pb[0]-pa[0]), float64(pb[1]-pa[1]), float64(pb[2]-pa[2])
				vx, vy, vz := float64(pc[0]-pa[0]), float64(pc[1]-pa[1]), float64(pc[2]-pa[2])
				// Unnormalized cross product has magnitude 2 * triangle area.
				cx, cy, cz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
				if math.IsNaN(cx) || math.IsNaN(cy) || math.IsNaN(cz) || math.IsInf(cx, 0) || math.IsInf(cy, 0) || math.IsInf(cz, 0) {
					continue
				}
				for _, v := range [3]uint32{a, b, c} {
					key := smoothPosKey{mesh: mi, smooth: sg, pos: canonicalPosKey(m.positions[v])}
					cur := accum[key]
					cur[0] += cx
					cur[1] += cy
					cur[2] += cz
					accum[key] = cur
				}
			}
		}
	}

	var pos, nrm [][3]float32
	var uvs [][2]float32
	smoothVerts := map[smoothVertKey]uint32{}

	for mi := range m.meshes {
		for pi := range m.meshes[mi].primitives {
			p := &m.meshes[mi].primitives[pi]
			out := make([]uint32, 0, len(p.indices))
			for t := 0; t+2 < len(p.indices); t += 3 {
				a, b, c := p.indices[t], p.indices[t+1], p.indices[t+2]
				sg := 0
				if ti := t / 3; ti < len(p.triSmooth) {
					sg = p.triSmooth[ti]
				}
				if sg == 0 {
					n := faceNormal(m.positions[a], m.positions[b], m.positions[c])
					for _, v := range [3]uint32{a, b, c} {
						out = append(out, uint32(len(pos)))
						pos = append(pos, m.positions[v])
						nrm = append(nrm, n)
						if m.uvs != nil {
							uvs = append(uvs, m.uvs[v])
						}
					}
					continue
				}
				for _, v := range [3]uint32{a, b, c} {
					vk := smoothVertKey{mesh: mi, smooth: sg, oldIdx: v}
					if idx, ok := smoothVerts[vk]; ok {
						out = append(out, idx)
						continue
					}
					pk := smoothPosKey{mesh: mi, smooth: sg, pos: canonicalPosKey(m.positions[v])}
					sum := accum[pk]
					l := math.Sqrt(sum[0]*sum[0] + sum[1]*sum[1] + sum[2]*sum[2])
					n := [3]float32{0, 1, 0}
					if l > 0 && !math.IsNaN(l) && !math.IsInf(l, 0) {
						n = [3]float32{float32(sum[0] / l), float32(sum[1] / l), float32(sum[2] / l)}
					}
					idx := uint32(len(pos))
					smoothVerts[vk] = idx
					out = append(out, idx)
					pos = append(pos, m.positions[v])
					nrm = append(nrm, n)
					if m.uvs != nil {
						uvs = append(uvs, m.uvs[v])
					}
				}
			}
			p.indices = out
		}
	}
	m.positions, m.normals, m.uvs = pos, nrm, uvs
}

// textureInfo constructs a glTF textureInfo object for texture index img and
// attaches KHR_texture_transform when mp carries -s or -o options.
//
// OBJ texture coordinates have a bottom-left origin while glTF uses top-left
// (v_gltf = 1 - v_obj). Applying OBJ scale (su, sv) and offset (ou, ov) gives:
//
//	v'_obj  = sv * (1 - v_gltf) + ov
//	v'_gltf = 1 - v'_obj = sv * v_gltf + (1 - sv - ov)
//
// so glTF scale is [su, sv] and glTF offset is [ou, 1 - sv - ov].
func (m *importedModel) textureInfo(img int, mp mtlMap) map[string]any {
	info := map[string]any{"index": img}
	if !mp.hasTransform {
		return info
	}
	su, sv := mp.scale[0], mp.scale[1]
	ou, ov := mp.offset[0], mp.offset[1]
	gltfOffset := [2]float32{ou, 1 - sv - ov}
	gltfScale := [2]float32{su, sv}
	tt := map[string]any{}
	if gltfOffset != [2]float32{0, 0} {
		tt["offset"] = gltfOffset[:]
	}
	if gltfScale != [2]float32{1, 1} {
		tt["scale"] = gltfScale[:]
	}
	if len(tt) > 0 {
		m.usesTexTransform = true
		info["extensions"] = map[string]any{extTextureTransform: tt}
	}
	return info
}

// image returns the index of the image mp names, resolved relative to the .mtl at mtlPath, adding a texture for it on first use.
func (m *importedModel) image(fsys fs.FS, mtlPath string, mp mtlMap, seen map[string]int) (int, error) {
	p := mtlImagePath(mtlPath, mp)
	if i, ok := seen[p]; ok {
		return i, nil
	}
	data, mime, err := readMTLImage(fsys, mtlPath, mp)
	if err != nil {
		return 0, err
	}
	if mime == "image/webp" {
		m.usesTextureWebP = true
	}
	i := len(m.images)
	m.images = append(m.images, importedImage{data: data, mimeType: mime})
	seen[p] = i
	return i, nil
}

func (mp mtlMap) effectiveScaleOffset() ([2]float32, [2]float32) {
	if !mp.hasTransform {
		return [2]float32{1, 1}, [2]float32{0, 0}
	}
	return mp.scale, mp.offset
}

// mergeMTLMapTransforms resolves the effective UV transform when two MTL maps
// are combined into one glTF texture (map_Pr+map_Pm or map_Kd+map_d). When both
// maps are present, their effective transforms (defaulting to scale [1,1],
// offset [0,0] when omitted) must match so neither map's transform is silently
// applied to the other.
func mergeMTLMapTransforms(mtlPath string, a, b mtlMap) (mtlMap, error) {
	switch {
	case a.file != "" && b.file == "":
		return a, nil
	case a.file == "" && b.file != "":
		return b, nil
	case a.file != "" && b.file != "":
		aScale, aOff := a.effectiveScaleOffset()
		bScale, bOff := b.effectiveScaleOffset()
		if aScale != bScale || aOff != bOff {
			return mtlMap{}, fmt.Errorf("MTL %s line %d: %s and %s have different UV transforms (-s/-o); glTF packs both into one texture, so their transforms must match", mtlPath, b.line, a.stmt, b.stmt)
		}
		if a.hasTransform {
			return a, nil
		}
		return b, nil
	default:
		return a, nil
	}
}

// decodeBoundedMTLImage checks image dimensions and format via DecodeConfig
// before decoding pixels so malformed or decompression-bomb textures fail fast.
func decodeBoundedMTLImage(data []byte, expectFormat string) (image.Image, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if expectFormat != "" && format != expectFormat {
		return nil, fmt.Errorf("expected %s image, got %s", expectFormat, format)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("invalid image dimensions %dx%d", cfg.Width, cfg.Height)
	}
	w, h := uint64(cfg.Width), uint64(cfg.Height)
	if w > DefaultMaxDecodedBytes/4 || h > DefaultMaxDecodedBytes/4 || w*h*4 > DefaultMaxDecodedBytes {
		return nil, fmt.Errorf("image dimensions %dx%d exceed decoded memory limit", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return img, nil
}

// baseColorAlphaImage packs map_Kd (or white when omitted) and greyscale map_d
// opacity into one RGBA PNG for glTF's baseColorTexture.
func (m *importedModel) baseColorAlphaImage(fsys fs.FS, mtlPath string, kd, alphaMap mtlMap, seen map[string]int) (int, mtlMap, error) {
	activeMap, err := mergeMTLMapTransforms(mtlPath, kd, alphaMap)
	if err != nil {
		return 0, mtlMap{}, err
	}
	key := "\x00baseColorAlpha\x00"
	if kd.file != "" {
		key += mtlImagePath(mtlPath, kd)
	}
	key += "\x00" + mtlImagePath(mtlPath, alphaMap)
	if i, ok := seen[key]; ok {
		return i, activeMap, nil
	}

	alphaBytes, _, err := readMTLImage(fsys, mtlPath, alphaMap)
	if err != nil {
		return 0, mtlMap{}, err
	}
	alphaImg, err := decodeBoundedMTLImage(alphaBytes, "")
	if err != nil {
		return 0, mtlMap{}, fmt.Errorf("MTL %s line %d: %s %s: %w", mtlPath, alphaMap.line, alphaMap.stmt, mtlImagePath(mtlPath, alphaMap), err)
	}
	bounds := alphaImg.Bounds()

	var kdImg image.Image
	if kd.file != "" {
		kdBytes, _, err := readMTLImage(fsys, mtlPath, kd)
		if err != nil {
			return 0, mtlMap{}, err
		}
		kdImg, err = decodeBoundedMTLImage(kdBytes, "")
		if err != nil {
			return 0, mtlMap{}, fmt.Errorf("MTL %s line %d: %s %s: %w", mtlPath, kd.line, kd.stmt, mtlImagePath(mtlPath, kd), err)
		}
		if kdImg.Bounds().Size() != bounds.Size() {
			return 0, mtlMap{}, fmt.Errorf("MTL %s line %d: %s %s is %v but map_Kd %s is %v; glTF packs both into one baseColorTexture, so they must be the same size", mtlPath, alphaMap.line, alphaMap.stmt, alphaMap.file, bounds.Size(), kd.file, kdImg.Bounds().Size())
		}
	}

	out := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			a := color.GrayModel.Convert(alphaImg.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.Gray).Y
			if kdImg == nil {
				out.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
			} else {
				kb := kdImg.Bounds()
				c := color.NRGBAModel.Convert(kdImg.At(kb.Min.X+x, kb.Min.Y+y)).(color.NRGBA)
				combinedA := uint8((uint16(c.A)*uint16(a) + 127) / 255)
				out.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: combinedA})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return 0, mtlMap{}, fmt.Errorf("MTL %s: pack map_Kd and map_d: %w", mtlPath, err)
	}
	i := len(m.images)
	m.images = append(m.images, importedImage{data: buf.Bytes(), mimeType: "image/png"})
	seen[key] = i
	return i, activeMap, nil
}

// metallicRoughnessImage returns the index of a PNG that packs the greyscale map_Pr image pr into green and the map_Pm image pm into blue, as glTF's metallicRoughnessTexture stores them, adding a texture for it on first use. A channel without a map is white, so the material's factor alone applies; both maps must have the same size.
func (m *importedModel) metallicRoughnessImage(fsys fs.FS, mtlPath string, pr, pm mtlMap, seen map[string]int) (int, mtlMap, error) {
	activeMap, err := mergeMTLMapTransforms(mtlPath, pr, pm)
	if err != nil {
		return 0, mtlMap{}, err
	}
	key := "\x00metallicRoughness\x00"
	if pr.file != "" {
		key += mtlImagePath(mtlPath, pr)
	}
	key += "\x00"
	if pm.file != "" {
		key += mtlImagePath(mtlPath, pm)
	}
	if i, ok := seen[key]; ok {
		return i, activeMap, nil
	}
	var grey [2]image.Image
	var bounds image.Rectangle
	for k, mp := range [2]mtlMap{pr, pm} {
		if mp.file == "" {
			continue
		}
		data, _, err := readMTLImage(fsys, mtlPath, mp)
		if err != nil {
			return 0, mtlMap{}, err
		}
		img, err := decodeBoundedMTLImage(data, "")
		if err != nil {
			return 0, mtlMap{}, fmt.Errorf("MTL %s line %d: %s %s: %w", mtlPath, mp.line, mp.stmt, mtlImagePath(mtlPath, mp), err)
		}
		if grey[0] != nil && img.Bounds().Size() != bounds.Size() {
			return 0, mtlMap{}, fmt.Errorf("MTL %s line %d: %s %s is %v but map_Pr %s is %v; glTF packs both into one image, so they must be the same size", mtlPath, mp.line, mp.stmt, mp.file, img.Bounds().Size(), pr.file, bounds.Size())
		}
		grey[k], bounds = img, img.Bounds()
	}
	out := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	level := func(img image.Image, x, y int) uint8 {
		if img == nil {
			return 255
		}
		return color.GrayModel.Convert(img.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.Gray).Y
	}
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			out.SetNRGBA(x, y, color.NRGBA{R: 255, G: level(grey[0], x, y), B: level(grey[1], x, y), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return 0, mtlMap{}, fmt.Errorf("MTL %s: pack map_Pr and map_Pm: %w", mtlPath, err)
	}
	i := len(m.images)
	m.images = append(m.images, importedImage{data: buf.Bytes(), mimeType: "image/png"})
	seen[key] = i
	return i, activeMap, nil
}

// mtlImagePath resolves the image mp names relative to the .mtl at mtlPath.
func mtlImagePath(mtlPath string, mp mtlMap) string {
	return pathpkg.Join(pathpkg.Dir(mtlPath), strings.ReplaceAll(mp.file, `\`, "/"))
}

// readMTLImage reads the PNG, JPEG, or WebP image mp names, with its MIME type.
func readMTLImage(fsys fs.FS, mtlPath string, mp mtlMap) ([]byte, string, error) {
	p := mtlImagePath(mtlPath, mp)
	var mime string
	switch strings.ToLower(pathpkg.Ext(p)) {
	case ".png":
		mime = "image/png"
	case ".jpg", ".jpeg":
		mime = "image/jpeg"
	case ".webp":
		mime = "image/webp"
	default:
		return nil, "", fmt.Errorf("MTL %s line %d: %s %q must be a PNG, JPEG, or WebP image", mtlPath, mp.line, mp.stmt, mp.file)
	}
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, "", fmt.Errorf("MTL %s line %d: %s %s: %w", mtlPath, mp.line, mp.stmt, p, err)
	}
	if mime == "image/webp" {
		if _, err := decodeBoundedMTLImage(data, "webp"); err != nil {
			return nil, "", fmt.Errorf("MTL %s line %d: %s %s: invalid WebP image: %w", mtlPath, mp.line, mp.stmt, p, err)
		}
	}
	return data, mime, nil
}

// objParseError returns the error in a message gwob logs, or nil for a message that reports no problem with the file. gwob logs a dropped line as "readLines: <error>" or "scanLines: <error>"; a statement it does not know ends in "]: unexpected" and is ignored, as are its statistics and warnings, which have other prefixes.
func objParseError(msg string) error {
	for _, prefix := range []string{"readLines: ", "scanLines: "} {
		if rest, ok := strings.CutPrefix(msg, prefix); ok {
			if strings.HasSuffix(rest, "]: unexpected") || strings.Contains(rest, "bad boolean smooth=[") && !strings.Contains(rest, "bad face=[") {
				return nil
			}
			return errors.New(rest)
		}
	}
	return nil
}

// scanOBJFaces returns where gwob's index list holds the faces of more than three corners, and reports a face vertex whose v/vt/vn layout differs from the first face's. gwob packs each vertex's values into one array whose stride it takes from whether any vertex had a texture coordinate or normal, so a file that mixes layouts has no fixed stride.
func scanOBJFaces(data []byte) ([]fanFace, error) {
	first, firstLine := -1, 0
	indices := 0
	var polygons []fanFace
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "f ") {
			continue
		}
		corners := strings.Fields(line[2:])
		if len(corners) > 3 {
			polygons = append(polygons, fanFace{first: indices, corners: len(corners)})
		}
		indices += 3 * max(0, len(corners)-2)
		for _, v := range corners {
			// The same reading of v, v/vt, v//vn and v/vt/vn as gwob's addVertex.
			parts := strings.FieldsFunc(strings.Replace(v, "//", "/0/", 1), func(r rune) bool { return r == '/' })
			layout := 0
			if !strings.Contains(v, "//") && len(parts) > 1 {
				layout |= 1
			}
			if len(parts) > 2 {
				layout |= 2
			}
			if first < 0 {
				first, firstLine = layout, n+1
			} else if layout != first {
				return nil, fmt.Errorf("line %d: face vertex %q has a different v/vt/vn layout than the faces from line %d; export every face with the same layout (all with or all without texture coordinates and normals)", n+1, v, firstLine)
			}
		}
	}
	return polygons, nil
}

// mtlMaterial is the part of an MTL material the importer converts.
type mtlMaterial struct {
	name  string
	kd    [3]float32
	hasKd bool
	ke    [3]float32
	hasKe bool
	alpha float32
	// roughness and metallic are Pr and Pm, 1 and 0 when absent.
	roughness float32
	hasPr     bool
	metallic  float32
	// Phong shininess exponent (Ns) and specular color (Ks), used as roughness fallback when Pr is omitted.
	ns    float32
	hasNs bool
	ks    [3]float32
	hasKs bool
	mapKd mtlMap
	mapKe mtlMap
	mapD  mtlMap
	// bump is the normal map from map_Bump, bump or norm; bumpScale is its -bm option, 1 when absent.
	bump      mtlMap
	bumpScale float32
	mapPr     mtlMap
	mapPm     mtlMap
	// blender holds what only a file Blender wrote is read for, nil for every other program's.
	blender *mtlBlender
}

// mtlBlender is the metallic of a material Blender exported without its PBR extensions option: the grey Ka where the illumination model reflects, so its illum and the metallic map's map_refl are kept too.
type mtlBlender struct {
	ka    float32
	hasKa bool
	illum int
	hasPm bool
	// mapNs is the roughness map itself, not an exponent, and mapRefl the metallic one.
	mapNs, mapRefl mtlMap
	// legacyMaps is set when either of those two is used, and roughness and metallic are the factors without them.
	legacyMaps          bool
	roughness, metallic float32
}

// mtlMap is an image file named by an MTL texture statement, with optional -s/-o UV transform and the statement and line that named it for errors; file is empty when the material has no such map.
type mtlMap struct {
	file         string
	stmt         string
	line         int
	hasTransform bool
	scale        [2]float32
	offset       [2]float32
}

// blenderMTL reports whether an MTL file's leading comments name the version of Blender that wrote it, as in "# Blender 5.2.0 LTS MTL File: 'None'".
func blenderMTL(data []byte) bool {
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line != "" && line[0] != '#' {
			return false
		}
		if v, ok := strings.CutPrefix(line, "# Blender "); ok && v != "" && v[0] >= '0' && v[0] <= '9' && strings.Contains(v, " MTL File") {
			return true
		}
	}
	return false
}

// resolveBlender turns what Blender's exporter wrote of a Principled material into Pr and Pm where the file has neither: Ns is 1000 * (1 - roughness)^2, and Ka the metallic, except that a metallic of 0 is written as 1 with an illum that does not reflect. map_Ns and map_refl take the place of map_Pr and map_Pm, with the factors to use without them kept in blender.
func (m *mtlMaterial) resolveBlender() {
	b := m.blender
	if !b.hasPm && b.hasKa && (b.illum == 3 || b.illum == 6 || b.ka < 1) {
		m.metallic = b.ka
	}
	if !m.hasPr && m.hasNs {
		m.roughness, m.hasPr = clamp01(1-float32(math.Sqrt(float64(m.ns)/1000))), true
	}
	b.roughness, b.metallic = m.roughness, m.metallic
	if !m.hasPr {
		// The Principled default, for a roughness map that cannot be read.
		b.roughness = 0.5
	}
	if m.mapPr.file == "" && b.mapNs.file != "" {
		m.mapPr, b.legacyMaps = b.mapNs, true
	}
	if m.mapPm.file == "" && b.mapRefl.file != "" {
		m.mapPm, b.legacyMaps = b.mapRefl, true
	}
	// Blender writes a map instead of the value, so the map is the whole of it.
	if m.mapPr.file != "" && !m.hasPr {
		m.roughness, m.hasPr = 1, true
	}
	if m.mapPm.file != "" && !b.hasPm {
		m.metallic = 1
	}
}

// effectiveRoughness returns Pr when set, else converts Ns/Ks to PBR roughness,
// defaulting to 1 when none are specified.
func (m *mtlMaterial) effectiveRoughness() float32 {
	if m.hasPr {
		return m.roughness
	}
	if m.hasNs {
		if m.hasKs && max(m.ks[0], m.ks[1], m.ks[2]) == 0 {
			return 1
		}
		return clamp01(float32(math.Sqrt(2.0 / (float64(m.ns) + 2.0))))
	}
	if m.hasKs {
		return clamp01(1 - max(m.ks[0], m.ks[1], m.ks[2]))
	}
	return 1
}

// gltf returns m as a glTF material object, without textures.
func (m *mtlMaterial) gltf() map[string]any {
	color := [3]float32{1, 1, 1}
	if m.hasKd {
		color = m.kd
	}
	out := map[string]any{
		"name": m.name,
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{color[0], color[1], color[2], m.alpha},
			"metallicFactor":  m.metallic,
			"roughnessFactor": m.effectiveRoughness(),
		},
	}
	if m.hasKe && m.ke != [3]float32{} {
		out["emissiveFactor"] = m.ke[:]
	}
	if m.alpha < 1 {
		out["alphaMode"] = "BLEND"
	}
	return out
}

// parseMTL reads the materials of an MTL file by name. gwob's own MTL reader cannot tell an absent Kd from black, ignores Tr and keeps Ke as unparsed text, so the importer reads the statements it converts itself and ignores the rest.
func parseMTL(data []byte) (map[string]*mtlMaterial, error) {
	lib := map[string]*mtlMaterial{}
	blender := blenderMTL(data)
	var cur *mtlMaterial
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		key := strings.Fields(line)[0]
		rest := strings.TrimSpace(line[len(key):])
		switch key {
		case "newmtl":
			if rest == "" {
				return nil, fmt.Errorf("line %d: newmtl without a name", n+1)
			}
			cur = &mtlMaterial{name: rest, alpha: 1, roughness: 1, bumpScale: 1}
			if blender {
				cur.blender = &mtlBlender{}
			}
			lib[rest] = cur
			continue
		case "Kd", "Ke", "Ks", "Ns", "d", "Tr", "Pr", "Pm", "map_Kd", "map_Ke", "map_d", "map_Pr", "map_Pm", "map_Bump", "bump", "norm":
		case "Ka", "illum", "map_Ns", "map_refl":
			if !blender {
				continue
			}
		default:
			continue
		}
		if cur == nil {
			return nil, fmt.Errorf("line %d: %s before any newmtl", n+1, key)
		}
		switch key {
		case "Kd", "Ke", "Ks", "Ka":
			c, err := mtlFloats(rest, 3)
			if err != nil && key == "Ka" {
				// Nothing Blender wrote, and of no use to anyone else.
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("line %d: %s: %w", n+1, key, err)
			}
			v := [3]float32{clamp01(c[0]), clamp01(c[1]), clamp01(c[2])}
			switch key {
			case "Kd":
				cur.kd, cur.hasKd = v, true
			case "Ke":
				cur.ke, cur.hasKe = v, true
			case "Ks":
				cur.ks, cur.hasKs = v, true
			case "Ka":
				cur.blender.ka, cur.blender.hasKa = v[0], true
			}
		case "illum":
			if c, err := mtlFloats(rest, 1); err == nil {
				cur.blender.illum = int(c[0])
			}
		case "Ns":
			c, err := mtlFloats(rest, 1)
			if err != nil {
				return nil, fmt.Errorf("line %d: Ns: %w", n+1, err)
			}
			if c[0] < 0 {
				return nil, fmt.Errorf("line %d: Ns %v must be non-negative", n+1, c[0])
			}
			cur.ns, cur.hasNs = c[0], true
		case "d", "Tr", "Pr", "Pm":
			c, err := mtlFloats(rest, 1)
			if err != nil {
				return nil, fmt.Errorf("line %d: %s: %w", n+1, key, err)
			}
			v := clamp01(c[0])
			switch key {
			case "d":
				cur.alpha = v
			case "Tr":
				cur.alpha = 1 - v
			case "Pr":
				cur.roughness, cur.hasPr = v, true
			case "Pm":
				cur.metallic = v
				if blender {
					cur.blender.hasPm = true
				}
			}
		case "map_Kd", "map_Ke", "map_d", "map_Pr", "map_Pm", "map_Ns", "map_refl":
			mp, _, err := parseMTLMap(key, rest, n+1, false)
			if err != nil {
				if key == "map_Ns" || key == "map_refl" {
					continue
				}
				return nil, err
			}
			switch key {
			case "map_Kd":
				cur.mapKd = mp
			case "map_Ke":
				cur.mapKe = mp
			case "map_d":
				cur.mapD = mp
			case "map_Pr":
				cur.mapPr = mp
			case "map_Pm":
				cur.mapPm = mp
			case "map_Ns":
				cur.blender.mapNs = mp
			case "map_refl":
				cur.blender.mapRefl = mp
			}
		case "map_Bump", "bump", "norm":
			mp, scale, err := parseMTLMap(key, rest, n+1, true)
			if err != nil {
				return nil, err
			}
			cur.bump, cur.bumpScale = mp, scale
		}
	}
	if blender {
		for _, m := range lib {
			m.resolveBlender()
		}
	}
	return lib, nil
}

// parseMTLMap parses an MTL texture directive's leading options (-s, -o, and
// optionally -bm) followed by the image filename.
func parseMTLMap(key, rest string, line int, allowBM bool) (mtlMap, float32, error) {
	mp := mtlMap{
		stmt:  key,
		line:  line,
		scale: [2]float32{1, 1},
	}
	bumpScale := float32(1)
	s := strings.TrimSpace(rest)

	nextToken := func(str string) (tok, tail string) {
		str = strings.TrimLeft(str, " \t")
		if str == "" {
			return "", ""
		}
		end := strings.IndexAny(str, " \t")
		if end < 0 {
			return str, ""
		}
		return str[:end], strings.TrimLeft(str[end:], " \t")
	}
	parseFinite := func(tok string) (float32, bool) {
		v, err := strconv.ParseFloat(tok, 32)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return float32(v), true
	}

	for strings.HasPrefix(s, "-") {
		opt, after := nextToken(s)
		switch opt {
		case "-bm":
			if !allowBM {
				return mtlMap{}, 0, fmt.Errorf("line %d: %s option %s is not supported", line, key, opt)
			}
			valTok, afterVal := nextToken(after)
			v, ok := parseFinite(valTok)
			if !ok {
				return mtlMap{}, 0, fmt.Errorf("line %d: %s -bm: %q is not a finite number", line, key, valTok)
			}
			bumpScale = v
			s = afterVal
		case "-s", "-o":
			var nums []float32
			cur := after
			for len(nums) < 3 {
				tok, next := nextToken(cur)
				if tok == "" {
					break
				}
				// Always leave at least one trailing token for the filename unless more options follow.
				if next == "" {
					break
				}
				v, ok := parseFinite(tok)
				if !ok {
					break
				}
				nums = append(nums, v)
				cur = next
			}
			if len(nums) < 2 {
				return mtlMap{}, 0, fmt.Errorf("line %d: %s %s requires u and v finite numbers before the filename", line, key, opt)
			}
			mp.hasTransform = true
			if opt == "-s" {
				mp.scale = [2]float32{nums[0], nums[1]}
			} else {
				mp.offset = [2]float32{nums[0], nums[1]}
			}
			s = cur
		default:
			return mtlMap{}, 0, fmt.Errorf("line %d: %s option %s is not supported", line, key, opt)
		}
	}

	if s == "" {
		return mtlMap{}, 0, fmt.Errorf("line %d: %s must name an image file", line, key)
	}
	mp.file = s
	return mp, bumpScale, nil
}

// mtlFloats parses exactly n finite numbers from s.
func mtlFloats(s string, n int) ([]float32, error) {
	f := strings.Fields(s)
	if len(f) != n {
		return nil, fmt.Errorf("want %d numbers, got %q", n, s)
	}
	out := make([]float32, n)
	for i, x := range f {
		v, err := strconv.ParseFloat(x, 32)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%q is not a finite number", x)
		}
		out[i] = float32(v)
	}
	return out, nil
}

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

func importSTL(data []byte, path string) (*Document, error) {
	if err := checkBinarySTLLength(data); err != nil {
		return nil, fmt.Errorf("gltf: parse STL %s: %w", path, err)
	}
	solid, err := stl.ReadAll(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("gltf: parse STL %s: %s", path, stlErrorText(err))
	}
	m := &importedModel{
		positions: make([][3]float32, 0, len(solid.Triangles)*3),
		normals:   make([][3]float32, 0, len(solid.Triangles)*3),
	}
	indices := make([]uint32, 0, len(solid.Triangles)*3)
	for _, tri := range solid.Triangles {
		start := uint32(len(m.positions))
		var p [3][3]float32
		for i := range 3 {
			p[i] = [3]float32(tri.Vertices[i])
			m.positions = append(m.positions, p[i])
		}
		n := faceNormal(p[0], p[1], p[2])
		m.normals = append(m.normals, n, n, n)
		indices = append(indices, start, start+1, start+2)
	}
	if len(m.positions) == 0 {
		return nil, fmt.Errorf("gltf: STL %s has no triangles", path)
	}
	name := strings.TrimSuffix(pathpkg.Base(path), pathpkg.Ext(path))
	m.meshes = []importedMesh{{name: name, primitives: []importedPrimitive{{indices: indices, material: -1}}}}
	return m.encode(path)
}

// stlErrorText rewrites the stl package's ASCII parse error, lines of "<line>: <problem>" after a "Triangles had to be skipped." summary, as one line of "line <n>: <problem>" items.
func stlErrorText(err error) string {
	var items []string
	for _, l := range strings.Split(strings.TrimSpace(err.Error()), "\n") {
		if l == "" || l == "Triangles had to be skipped." {
			continue
		}
		if n, problem, ok := strings.Cut(l, ": "); ok {
			if _, numErr := strconv.Atoi(n); numErr == nil {
				l = "line " + n + ": " + problem
			}
		}
		items = append(items, l)
	}
	if len(items) == 0 {
		return "an ASCII facet is incomplete; the file may be truncated"
	}
	return strings.Join(items, "; ")
}

// checkBinarySTLLength reports a binary STL whose length does not match the triangle count in its header. The stl package reads any file whose length does not match as ASCII, so a truncated binary file would otherwise fail with an unrelated ASCII syntax error.
func checkBinarySTLLength(data []byte) error {
	const header, triangle = 84, 50
	if bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("solid")) || len(data) < header {
		return nil
	}
	n := int64(binary.LittleEndian.Uint32(data[80:84]))
	if want := header + n*triangle; want != int64(len(data)) {
		complete := (int64(len(data)) - header) / triangle
		return fmt.Errorf("binary STL header declares %d triangles (%d bytes) but the file has %d bytes; triangle %d at byte %d is incomplete or the file has trailing data", n, want, len(data), complete, header+complete*triangle)
	}
	return nil
}

// encode builds the glTF document for m. It emits glTF JSON with an embedded buffer and loads it with Load, so the result is validated by the same loader as any other model.
func (m *importedModel) encode(name string) (*Document, error) {
	if len(m.normals) != len(m.positions) {
		return nil, fmt.Errorf("gltf: imported model %s has mismatched normals", name)
	}
	var buf []byte
	views := []map[string]any{}
	addView := func(data []byte, target int) int {
		for len(buf)%4 != 0 {
			buf = append(buf, 0)
		}
		view := map[string]any{"buffer": 0, "byteOffset": len(buf), "byteLength": len(data)}
		if target != 0 {
			view["target"] = target
		}
		buf = append(buf, data...)
		views = append(views, view)
		return len(views) - 1
	}
	accessors := []map[string]any{}
	addAccessor := func(data []byte, count int, typ string, component, target int) int {
		accessors = append(accessors, map[string]any{"bufferView": addView(data, target), "componentType": component, "count": count, "type": typ})
		return len(accessors) - 1
	}
	floats := func(n int, at func(i int) []float32) []byte {
		var out []byte
		for i := range n {
			for _, x := range at(i) {
				out = binary.LittleEndian.AppendUint32(out, math.Float32bits(x))
			}
		}
		return out
	}
	const arrayBuffer, elementArrayBuffer, float, uint32Component = 34962, 34963, 5126, 5125
	// addVertices adds the vertices numbered verts and returns the attributes of a primitive that has them alone.
	addVertices := func(verts []uint32) map[string]any {
		n := len(verts)
		posAcc := addAccessor(floats(n, func(i int) []float32 { return m.positions[verts[i]][:] }), n, "VEC3", float, arrayBuffer)
		// glTF requires POSITION accessors to carry their bounds.
		lo, hi := m.positions[verts[0]], m.positions[verts[0]]
		for _, v := range verts {
			for k, x := range m.positions[v] {
				lo[k], hi[k] = min(lo[k], x), max(hi[k], x)
			}
		}
		accessors[posAcc]["min"], accessors[posAcc]["max"] = lo[:], hi[:]
		attrs := map[string]any{"POSITION": posAcc}
		attrs["NORMAL"] = addAccessor(floats(n, func(i int) []float32 { return m.normals[verts[i]][:] }), n, "VEC3", float, arrayBuffer)
		if m.uvs != nil {
			attrs["TEXCOORD_0"] = addAccessor(floats(n, func(i int) []float32 { return m.uvs[verts[i]][:] }), n, "VEC2", float, arrayBuffer)
		}
		return attrs
	}
	images := []map[string]any{}
	textures := []map[string]any{}
	for i, img := range m.images {
		images = append(images, map[string]any{"bufferView": addView(img.data, 0), "mimeType": img.mimeType})
		if img.mimeType == "image/webp" {
			textures = append(textures, map[string]any{
				"extensions": map[string]any{
					ExtTextureWebP: map[string]any{"source": i},
				},
			})
		} else {
			textures = append(textures, map[string]any{"source": i})
		}
	}
	nodes := []map[string]any{}
	meshes := []map[string]any{}
	sceneNodes := []int{}
	for _, mesh := range m.meshes {
		prims := []map[string]any{}
		for _, p := range mesh.primitives {
			// A primitive gets only the vertices its faces use, in the file's order: with those of the whole file, a model of many materials would hold, upload and skin every vertex once for each of them.
			verts, at := usedVertices(p.indices, len(m.positions))
			idata := make([]byte, 0, len(p.indices)*4)
			for _, v := range p.indices {
				idata = binary.LittleEndian.AppendUint32(idata, at[v])
			}
			prim := map[string]any{"attributes": addVertices(verts), "indices": addAccessor(idata, len(p.indices), "SCALAR", uint32Component, elementArrayBuffer)}
			if p.material >= 0 {
				prim["material"] = p.material
			}
			if extras := facesExtras(p.faces); extras != nil {
				prim["extras"] = extras
			}
			prims = append(prims, prim)
		}
		meshes = append(meshes, map[string]any{"name": mesh.name, "primitives": prims})
		sceneNodes = append(sceneNodes, len(nodes))
		node := map[string]any{"name": mesh.name, "mesh": len(meshes) - 1}
		if (Node{Name: mesh.name}).IsSocket() {
			// OBJ and STL have no sockets, so a name such as socket_plate is only a name, and the geometry must be drawn.
			node["extras"] = map[string]any{"socket": false}
		}
		nodes = append(nodes, node)
	}
	root := map[string]any{
		"asset":       map[string]any{"version": "2.0", "generator": "nsgo-dev/game OBJ/STL importer"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": sceneNodes}},
		"nodes":       nodes,
		"meshes":      meshes,
		"accessors":   accessors,
		"bufferViews": views,
		"buffers":     []any{map[string]any{"byteLength": len(buf), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf)}},
		"materials":   m.materials,
		"images":      images,
		"textures":    textures,
	}
	var extUsed []string
	var extRequired []string
	if m.usesTextureWebP {
		extUsed = append(extUsed, ExtTextureWebP)
		extRequired = append(extRequired, ExtTextureWebP)
	}
	if m.usesTexTransform {
		extUsed = append(extUsed, extTextureTransform)
	}
	if len(extUsed) > 0 {
		root["extensionsUsed"] = extUsed
	}
	if len(extRequired) > 0 {
		root["extensionsRequired"] = extRequired
	}
	jsonData, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("gltf: imported model %s: %w", name, err)
	}
	doc, err := Load(jsonData, nil)
	if err != nil {
		return nil, fmt.Errorf("gltf: imported model %s: %w", name, err)
	}
	return doc, nil
}

// usedVertices returns the vertices below n that indices name, in ascending order, and the place of each among them.
func usedVertices(indices []uint32, n int) (verts, at []uint32) {
	at = make([]uint32, n)
	for _, v := range indices {
		at[v] = 1
	}
	for v, used := range at {
		if used != 0 {
			at[v] = uint32(len(verts))
			verts = append(verts, uint32(v))
		}
	}
	return verts, at
}

func faceNormal(a, b, c [3]float32) [3]float32 {
	ux, uy, uz := float64(b[0]-a[0]), float64(b[1]-a[1]), float64(b[2]-a[2])
	vx, vy, vz := float64(c[0]-a[0]), float64(c[1]-a[1]), float64(c[2]-a[2])
	x, y, z := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
	l := math.Sqrt(x*x + y*y + z*z)
	if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{float32(x / l), float32(y / l), float32(z / l)}
}
