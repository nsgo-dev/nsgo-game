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
	_ "image/jpeg" // map_Pr and map_Pm may be JPEG images.
	"image/png"
	"io/fs"
	"math"
	pathpkg "path"
	"strconv"
	"strings"

	"github.com/hschendel/stl"
	"github.com/udhos/gwob"
)

// LoadModelFS loads a glTF, OBJ, or STL model from fsys by the extension of path, in any case. A .gltf or .glb file loads with LoadFS. An OBJ or STL file is converted to an in-memory glTF document, so downstream scene, renderer, physics and navmesh code keep one model contract:
//
//   - OBJ: each o or g statement becomes a node with a mesh of the same name, and each material the object uses becomes one primitive of that mesh. Faces without vn get flat face normals. Texture coordinates are flipped from OBJ's bottom-left origin to glTF's top-left one. The mtllib file is resolved relative to the .obj, and its Kd, d or Tr, Ke, Pr and Pm become baseColorFactor, alpha (with alphaMode BLEND below 1), emissiveFactor, roughnessFactor (1 when absent) and metallicFactor (0 when absent), all clamped to [0, 1]. Its maps are PNG or JPEG images resolved relative to the .mtl: map_Kd becomes baseColorTexture; map_Bump, bump or norm becomes normalTexture, whose scale is the -bm option, the only option read; map_Pr and map_Pm, greyscale images of one size, are packed into one PNG as the green and blue channels of metallicRoughnessTexture. Statements this importer does not use, such as l, s, Ka or Ks, are ignored.
//   - STL, ASCII or binary: one node and mesh named after the file, with flat normals derived from each facet's winding (the facet normals in the file are ignored).
//
// No unit or axis conversion is applied. A malformed file, a missing .mtl or texture, and a face that mixes vertices with and without texture coordinates or normals are errors naming the file and the line or byte offset.
func LoadModelFS(fsys fs.FS, path string) (*Document, error) {
	ext := strings.ToLower(pathpkg.Ext(path))
	if ext != ".obj" && ext != ".stl" {
		return LoadFS(fsys, path)
	}
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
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

// importedModel is an OBJ or STL file converted to the parts of a glTF document: one vertex set shared by every primitive, the meshes (one node each), and the materials and embedded images they use.
type importedModel struct {
	positions [][3]float32
	normals   [][3]float32
	// uvs is nil when the file has no texture coordinates.
	uvs       [][2]float32
	meshes    []importedMesh
	materials []map[string]any
	images    []importedImage
}

type importedMesh struct {
	name       string
	primitives []importedPrimitive
}

type importedPrimitive struct {
	indices []uint32
	// material indexes importedModel.materials, or is -1 for none.
	material int
}

type importedImage struct {
	data     []byte
	mimeType string
}

func importOBJ(fsys fs.FS, path string, data []byte) (*Document, error) {
	if err := checkOBJFaceLayouts(data); err != nil {
		return nil, fmt.Errorf("gltf: parse OBJ %s: %w", path, err)
	}
	// gwob drops a malformed line, such as a face with an out-of-range index, and only logs it; the first such message becomes the error.
	var parseErr error
	opts := &gwob.ObjParserOptions{Logger: func(msg string) {
		if parseErr == nil {
			parseErr = objParseError(msg)
		}
	}}
	obj, err := gwob.NewObjFromBuf(path, data, opts)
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
		if mm.mapKd.file != "" {
			img, err := m.image(fsys, mtlPath, mm.mapKd, imageIndex)
			if err != nil {
				return 0, err
			}
			pbr["baseColorTexture"] = map[string]any{"index": img}
		}
		if mm.bump.file != "" {
			img, err := m.image(fsys, mtlPath, mm.bump, imageIndex)
			if err != nil {
				return 0, err
			}
			normal := map[string]any{"index": img}
			if mm.bumpScale != 1 {
				normal["scale"] = mm.bumpScale
			}
			out["normalTexture"] = normal
		}
		if mm.mapPr.file != "" || mm.mapPm.file != "" {
			img, err := m.metallicRoughnessImage(fsys, mtlPath, mm.mapPr, mm.mapPm, imageIndex)
			if err != nil {
				return 0, err
			}
			pbr["metallicRoughnessTexture"] = map[string]any{"index": img}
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
	}
	if !obj.NormCoordFound {
		m.flatten()
	}
	return m.encode(path)
}

// flatten gives every triangle its own three vertices and sets their normals to the triangle's face normal. gwob shares a vertex between faces that name the same v/vt pair, so writing face normals into shared vertices would let the last face win.
func (m *importedModel) flatten() {
	var pos, nrm [][3]float32
	var uvs [][2]float32
	for mi := range m.meshes {
		for pi := range m.meshes[mi].primitives {
			p := &m.meshes[mi].primitives[pi]
			out := make([]uint32, 0, len(p.indices))
			for t := 0; t+2 < len(p.indices); t += 3 {
				a, b, c := p.indices[t], p.indices[t+1], p.indices[t+2]
				n := faceNormal(m.positions[a], m.positions[b], m.positions[c])
				for _, v := range [3]uint32{a, b, c} {
					out = append(out, uint32(len(pos)))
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
	i := len(m.images)
	m.images = append(m.images, importedImage{data: data, mimeType: mime})
	seen[p] = i
	return i, nil
}

// metallicRoughnessImage returns the index of a PNG that packs the greyscale map_Pr image pr into green and the map_Pm image pm into blue, as glTF's metallicRoughnessTexture stores them, adding a texture for it on first use. A channel without a map is white, so the material's factor alone applies; both maps must have the same size.
func (m *importedModel) metallicRoughnessImage(fsys fs.FS, mtlPath string, pr, pm mtlMap, seen map[string]int) (int, error) {
	key := "\x00metallicRoughness\x00"
	if pr.file != "" {
		key += mtlImagePath(mtlPath, pr)
	}
	key += "\x00"
	if pm.file != "" {
		key += mtlImagePath(mtlPath, pm)
	}
	if i, ok := seen[key]; ok {
		return i, nil
	}
	var grey [2]image.Image
	var bounds image.Rectangle
	for k, mp := range [2]mtlMap{pr, pm} {
		if mp.file == "" {
			continue
		}
		data, _, err := readMTLImage(fsys, mtlPath, mp)
		if err != nil {
			return 0, err
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return 0, fmt.Errorf("MTL %s line %d: %s %s: %w", mtlPath, mp.line, mp.stmt, mtlImagePath(mtlPath, mp), err)
		}
		if grey[0] != nil && img.Bounds().Size() != bounds.Size() {
			return 0, fmt.Errorf("MTL %s line %d: %s %s is %v but map_Pr %s is %v; glTF packs both into one image, so they must be the same size", mtlPath, mp.line, mp.stmt, mp.file, img.Bounds().Size(), pr.file, bounds.Size())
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
		return 0, fmt.Errorf("MTL %s: pack map_Pr and map_Pm: %w", mtlPath, err)
	}
	i := len(m.images)
	m.images = append(m.images, importedImage{data: buf.Bytes(), mimeType: "image/png"})
	seen[key] = i
	return i, nil
}

// mtlImagePath resolves the image mp names relative to the .mtl at mtlPath.
func mtlImagePath(mtlPath string, mp mtlMap) string {
	return pathpkg.Join(pathpkg.Dir(mtlPath), strings.ReplaceAll(mp.file, `\`, "/"))
}

// readMTLImage reads the PNG or JPEG image mp names, with its MIME type.
func readMTLImage(fsys fs.FS, mtlPath string, mp mtlMap) ([]byte, string, error) {
	p := mtlImagePath(mtlPath, mp)
	var mime string
	switch strings.ToLower(pathpkg.Ext(p)) {
	case ".png":
		mime = "image/png"
	case ".jpg", ".jpeg":
		mime = "image/jpeg"
	default:
		return nil, "", fmt.Errorf("MTL %s line %d: %s %q must be a PNG or JPEG image", mtlPath, mp.line, mp.stmt, mp.file)
	}
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, "", fmt.Errorf("MTL %s line %d: %s %s: %w", mtlPath, mp.line, mp.stmt, p, err)
	}
	return data, mime, nil
}

// objParseError returns the error in a message gwob logs, or nil for a message that reports no problem with the file. gwob logs a dropped line as "readLines: <error>" or "scanLines: <error>"; a statement it does not know ends in "]: unexpected" and is ignored, as are its statistics and warnings, which have other prefixes.
func objParseError(msg string) error {
	for _, prefix := range []string{"readLines: ", "scanLines: "} {
		if rest, ok := strings.CutPrefix(msg, prefix); ok {
			// Smoothing groups are out of scope, so a value gwob cannot read, such as "s on", is ignored like the statement itself.
			if strings.HasSuffix(rest, "]: unexpected") || strings.Contains(rest, "bad boolean smooth") {
				return nil
			}
			return errors.New(rest)
		}
	}
	return nil
}

// checkOBJFaceLayouts reports a face vertex whose v/vt/vn layout differs from the first face's. gwob packs each vertex's values into one array whose stride it takes from whether any vertex had a texture coordinate or normal, so a file that mixes layouts has no fixed stride.
func checkOBJFaceLayouts(data []byte) error {
	first, firstLine := -1, 0
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "f ") {
			continue
		}
		for _, v := range strings.Fields(line[2:]) {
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
				return fmt.Errorf("line %d: face vertex %q has a different v/vt/vn layout than the faces from line %d; export every face with the same layout (all with or all without texture coordinates and normals)", n+1, v, firstLine)
			}
		}
	}
	return nil
}

// mtlMaterial is the part of an MTL material the importer converts.
type mtlMaterial struct {
	name  string
	kd    [3]float32
	hasKd bool
	ke    [3]float32
	alpha float32
	// roughness and metallic are Pr and Pm, 1 and 0 when absent.
	roughness float32
	metallic  float32
	mapKd     mtlMap
	// bump is the normal map from map_Bump, bump or norm; bumpScale is its -bm option, 1 when absent.
	bump      mtlMap
	bumpScale float32
	mapPr     mtlMap
	mapPm     mtlMap
}

// mtlMap is an image file named by an MTL texture statement, with the statement and line that named it for errors; file is empty when the material has no such map.
type mtlMap struct {
	file string
	stmt string
	line int
}

// gltf returns m as a glTF material object, without textures.
func (m *mtlMaterial) gltf() map[string]any {
	color := [3]float32{1, 1, 1}
	if m.hasKd {
		color = m.kd
	}
	out := map[string]any{
		"name":                 m.name,
		"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{color[0], color[1], color[2], m.alpha}, "metallicFactor": m.metallic, "roughnessFactor": m.roughness},
	}
	if m.ke != [3]float32{} {
		out["emissiveFactor"] = m.ke[:]
	}
	if m.alpha < 1 {
		out["alphaMode"] = "BLEND"
	}
	return out
}

// parseMTL reads the materials of an MTL file by name. gwob's own MTL reader cannot tell an absent Kd from black, ignores Tr and keeps Ke as unparsed text, so the importer reads the few statements it converts itself and ignores the rest.
func parseMTL(data []byte) (map[string]*mtlMaterial, error) {
	lib := map[string]*mtlMaterial{}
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
			lib[rest] = cur
			continue
		case "Kd", "Ke", "d", "Tr", "Pr", "Pm", "map_Kd", "map_Pr", "map_Pm", "map_Bump", "bump", "norm":
		default:
			continue
		}
		if cur == nil {
			return nil, fmt.Errorf("line %d: %s before any newmtl", n+1, key)
		}
		switch key {
		case "Kd", "Ke":
			c, err := mtlFloats(rest, 3)
			if err != nil {
				return nil, fmt.Errorf("line %d: %s: %w", n+1, key, err)
			}
			v := [3]float32{clamp01(c[0]), clamp01(c[1]), clamp01(c[2])}
			if key == "Kd" {
				cur.kd, cur.hasKd = v, true
			} else {
				cur.ke = v
			}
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
				cur.roughness = v
			case "Pm":
				cur.metallic = v
			}
		case "map_Kd", "map_Pr", "map_Pm":
			if rest == "" || rest[0] == '-' {
				return nil, fmt.Errorf("line %d: %s must name only the image file, without options", n+1, key)
			}
			m := mtlMap{file: rest, stmt: key, line: n + 1}
			switch key {
			case "map_Kd":
				cur.mapKd = m
			case "map_Pr":
				cur.mapPr = m
			case "map_Pm":
				cur.mapPm = m
			}
		case "map_Bump", "bump", "norm":
			// Blender writes map_Bump -bm <strength> <file>; -bm is the only option read, as glTF's normalTexture.scale.
			file, scale := rest, float32(1)
			for strings.HasPrefix(file, "-") {
				opt, after, _ := strings.Cut(file, " ")
				if opt != "-bm" {
					return nil, fmt.Errorf("line %d: %s option %s is not supported; only -bm is", n+1, key, opt)
				}
				value, after, _ := strings.Cut(strings.TrimSpace(after), " ")
				c, err := mtlFloats(value, 1)
				if err != nil {
					return nil, fmt.Errorf("line %d: %s -bm: %w", n+1, key, err)
				}
				scale, file = c[0], strings.TrimSpace(after)
			}
			if file == "" {
				return nil, fmt.Errorf("line %d: %s must name an image file", n+1, key)
			}
			cur.bump, cur.bumpScale = mtlMap{file: file, stmt: key, line: n + 1}, scale
		}
	}
	return lib, nil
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
	posAcc := addAccessor(floats(len(m.positions), func(i int) []float32 { return m.positions[i][:] }), len(m.positions), "VEC3", float, arrayBuffer)
	// glTF requires POSITION accessors to carry their bounds.
	lo, hi := m.positions[0], m.positions[0]
	for _, p := range m.positions {
		for k := range 3 {
			lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
		}
	}
	accessors[posAcc]["min"], accessors[posAcc]["max"] = lo[:], hi[:]
	normAcc := addAccessor(floats(len(m.normals), func(i int) []float32 { return m.normals[i][:] }), len(m.normals), "VEC3", float, arrayBuffer)
	uvAcc := -1
	if m.uvs != nil {
		uvAcc = addAccessor(floats(len(m.uvs), func(i int) []float32 { return m.uvs[i][:] }), len(m.uvs), "VEC2", float, arrayBuffer)
	}
	images := []map[string]any{}
	textures := []map[string]any{}
	for i, img := range m.images {
		images = append(images, map[string]any{"bufferView": addView(img.data, 0), "mimeType": img.mimeType})
		textures = append(textures, map[string]any{"source": i})
	}
	nodes := []map[string]any{}
	meshes := []map[string]any{}
	sceneNodes := []int{}
	for _, mesh := range m.meshes {
		prims := []map[string]any{}
		for _, p := range mesh.primitives {
			idata := make([]byte, 0, len(p.indices)*4)
			for _, v := range p.indices {
				idata = binary.LittleEndian.AppendUint32(idata, v)
			}
			attrs := map[string]any{"POSITION": posAcc, "NORMAL": normAcc}
			if uvAcc >= 0 {
				attrs["TEXCOORD_0"] = uvAcc
			}
			prim := map[string]any{"attributes": attrs, "indices": addAccessor(idata, len(p.indices), "SCALAR", uint32Component, elementArrayBuffer)}
			if p.material >= 0 {
				prim["material"] = p.material
			}
			prims = append(prims, prim)
		}
		meshes = append(meshes, map[string]any{"name": mesh.name, "primitives": prims})
		sceneNodes = append(sceneNodes, len(nodes))
		nodes = append(nodes, map[string]any{"name": mesh.name, "mesh": len(meshes) - 1})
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

func faceNormal(a, b, c [3]float32) [3]float32 {
	ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
	x, y, z := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
	l := float32(math.Sqrt(float64(x*x + y*y + z*z)))
	if l == 0 || math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{x / l, y / l, z / l}
}
