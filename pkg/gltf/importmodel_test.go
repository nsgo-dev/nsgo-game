package gltf

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hschendel/stl"
)

func TestLoadModelFSOBJGroupsMaterialsAndNormals(t *testing.T) {
	fsys := fstest.MapFS{
		"models/tri.obj": {Data: []byte("mtllib tri.mtl\no Body\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl red\nf 1/1 2/2 3/3\n")},
		"models/tri.mtl": {Data: []byte("newmtl red\nKd 1 0 0\n")},
	}
	doc, err := LoadModelFS(fsys, "models/tri.obj")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Nodes) != 1 || doc.Nodes[0].Name != "Body" {
		t.Fatalf("nodes = %+v", doc.Nodes)
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.Positions) != 3 || len(prim.Normals) != 3 || len(prim.TexCoords0) != 3 {
		t.Fatalf("primitive = %+v", prim)
	}
	// OBJ's v runs up from the bottom; glTF's runs down from the top.
	if uv := prim.TexCoords0[2]; uv.X != 0 || uv.Y != 0 {
		t.Fatalf("uv of vt 0 1 = %+v, want (0, 0)", uv)
	}
	if len(doc.Materials) != 1 || doc.Materials[0].Name != "red" || doc.Materials[0].BaseColorFactor.X != 1 || doc.Materials[0].BaseColorFactor.Y != 0 {
		t.Fatalf("materials = %+v", doc.Materials)
	}
}

func TestLoadModelFSOBJWithoutTexCoordsHasNone(t *testing.T) {
	doc := loadOBJ(t, "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")
	if tc := doc.Meshes[0].Primitives[0].TexCoords0; tc != nil {
		t.Fatalf("TexCoords0 = %v, want none", tc)
	}
}

// Two perpendicular faces share an edge. Each face's vertices must carry that face's normal, not whichever face was written last.
func TestLoadModelFSOBJFlatNormalsPerFace(t *testing.T) {
	doc := loadOBJ(t, "v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nf 1 2 3\nf 1 4 2\n")
	prim := doc.Meshes[0].Primitives[0]
	want := []struct{ x, y, z float32 }{{0, 0, 1}, {0, 1, 0}}
	for tri := range 2 {
		for k := range 3 {
			i := prim.Indices[tri*3+k]
			n := prim.Normals[i]
			if n.X != want[tri].x || n.Y != want[tri].y || n.Z != want[tri].z {
				t.Fatalf("face %d vertex %d normal = %+v, want %+v", tri, k, n, want[tri])
			}
		}
	}
}

func TestLoadModelFSOBJKeepsFileNormals(t *testing.T) {
	doc := loadOBJ(t, "v 0 0 0\nv 1 0 0\nv 0 1 0\nvn 1 0 0\nf 1//1 2//1 3//1\n")
	for _, n := range doc.Meshes[0].Primitives[0].Normals {
		if n.X != 1 || n.Y != 0 || n.Z != 0 {
			t.Fatalf("normal = %+v, want the file's (1, 0, 0)", n)
		}
	}
}

// usemtl and s changes inside one object keep it one node and mesh, with one primitive per material; an empty group (Maya's "g default") is dropped.
func TestLoadModelFSOBJObjectWithSeveralMaterials(t *testing.T) {
	fsys := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\ng default\nv 0 0 0\nv 1 0 0\nv 0 1 0\nv 1 1 0\no Body\nusemtl a\ns 1\nf 1 2 3\nusemtl b\nf 2 4 3\ns off\nusemtl a\nf 1 3 4\no Lid\nusemtl b\nf 1 2 4\n")},
		"m.mtl": {Data: []byte("newmtl a\nKd 1 0 0\nnewmtl b\nKd 0 0 1\n")},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range doc.Nodes {
		names = append(names, n.Name)
	}
	if strings.Join(names, ",") != "Body,Lid" {
		t.Fatalf("nodes = %v, want Body,Lid", names)
	}
	body := doc.Meshes[0]
	if body.Name != "Body" || len(body.Primitives) != 2 {
		t.Fatalf("Body mesh = %q with %d primitives, want 2", body.Name, len(body.Primitives))
	}
	if n := len(body.Primitives[0].Indices); n != 6 {
		t.Fatalf("material a primitive has %d indices, want both of its runs (6)", n)
	}
	if len(doc.Materials) != 2 || body.Primitives[1].Material != doc.Meshes[1].Primitives[0].Material {
		t.Fatalf("materials = %d, Body b = %d, Lid b = %d; want two shared materials", len(doc.Materials), body.Primitives[1].Material, doc.Meshes[1].Primitives[0].Material)
	}
}

func TestLoadModelFSMTLColors(t *testing.T) {
	fsys := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl black\nf 1 2 3\nusemtl clear\nf 1 3 2\nusemtl glass\nf 2 1 3\nusemtl plain\nf 2 3 1\n")},
		"m.mtl": {Data: []byte("newmtl black\nKd 0 0 0\nKe 0.5 2 0\nnewmtl clear\nd 0\nnewmtl glass\nTr 0.25\nnewmtl plain\nKa 1 1 1\nillum 2\n")},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Material{}
	for _, m := range doc.Materials {
		byName[m.Name] = m
	}
	black := byName["black"]
	if c := black.BaseColorFactor; c.X != 0 || c.Y != 0 || c.Z != 0 || c.W != 1 {
		t.Fatalf("black baseColorFactor = %+v, want opaque black", c)
	}
	if e := black.EmissiveFactor; e.X != 0.5 || e.Y != 1 || e.Z != 0 {
		t.Fatalf("black emissiveFactor = %+v, want Ke clamped to (0.5, 1, 0)", e)
	}
	if c := byName["clear"]; c.BaseColorFactor.W != 0 || c.AlphaMode != AlphaBlend {
		t.Fatalf("clear = alpha %v mode %v, want 0 BLEND", c.BaseColorFactor.W, c.AlphaMode)
	}
	if g := byName["glass"]; g.BaseColorFactor.W != 0.75 || g.AlphaMode != AlphaBlend {
		t.Fatalf("glass = alpha %v mode %v, want 0.75 BLEND", g.BaseColorFactor.W, g.AlphaMode)
	}
	if p := byName["plain"]; p.BaseColorFactor.X != 1 || p.BaseColorFactor.W != 1 || p.AlphaMode != AlphaOpaque {
		t.Fatalf("plain = %+v, want opaque white", p)
	}
}

func TestLoadModelFSMTLTexture(t *testing.T) {
	var pngData bytes.Buffer
	if err := encodePNG(&pngData); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"models/m.obj":              {Data: []byte("mtllib mat/m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl tex\nf 1/1 2/2 3/3\n")},
		"models/mat/m.mtl":          {Data: []byte("newmtl tex\nmap_Kd tex/albedo.png\n")},
		"models/mat/tex/albedo.png": {Data: pngData.Bytes()},
	}
	doc, err := LoadModelFS(fsys, "models/m.obj")
	if err != nil {
		t.Fatal(err)
	}
	ref := doc.Materials[0].BaseColorTexture
	if ref == nil {
		t.Fatal("no baseColorTexture")
	}
	img := doc.Images[doc.Textures[ref.TextureIndex].Source]
	if img.MimeType != "image/png" {
		t.Fatalf("image mimeType = %q", img.MimeType)
	}
	data, err := doc.ImageBytes(doc.Textures[ref.TextureIndex].Source)
	if err != nil || !bytes.Equal(data, pngData.Bytes()) {
		t.Fatalf("image data = %d bytes, %v; want the PNG", len(data), err)
	}
}

func TestLoadModelFSMTLPBRFactors(t *testing.T) {
	fsys := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl steel\nf 1 2 3\nusemtl plain\nf 1 3 2\nusemtl over\nf 2 1 3\n")},
		"m.mtl": {Data: []byte("newmtl steel\nKd 0.8 0.8 0.8\nPr 0.2\nPm 1.0\nnewmtl plain\nKd 1 1 1\nnewmtl over\nPr 3\nPm -1\n")},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]float32{"steel": {0.2, 1}, "plain": {1, 0}, "over": {1, 0}}
	for _, m := range doc.Materials {
		w := want[m.Name]
		if m.RoughnessFactor != w[0] || m.MetallicFactor != w[1] {
			t.Errorf("%s roughness, metallic = %v, %v; want %v, %v", m.Name, m.RoughnessFactor, m.MetallicFactor, w[0], w[1])
		}
	}
}

func TestLoadModelFSMTLNormalMap(t *testing.T) {
	var pngData bytes.Buffer
	if err := encodePNG(&pngData); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		stmt  string
		scale float32
	}{
		{"map_Bump -bm 0.5 n.png", 0.5},
		{"bump n.png", 1},
		{"norm n.png", 1},
		{"map_Bump -bm 1.000000 n.png", 1},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			fsys := fstest.MapFS{
				"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl a\nf 1/1 2/2 3/3\n")},
				"m.mtl": {Data: []byte("newmtl a\n" + tc.stmt + "\n")},
				"n.png": {Data: pngData.Bytes()},
			}
			doc, err := LoadModelFS(fsys, "m.obj")
			if err != nil {
				t.Fatal(err)
			}
			ref := doc.Materials[0].NormalTexture
			if ref == nil {
				t.Fatal("no normalTexture")
			}
			if ref.Scale != tc.scale {
				t.Fatalf("normalTexture.scale = %v, want %v", ref.Scale, tc.scale)
			}
			data, err := doc.ImageBytes(doc.Textures[ref.TextureIndex].Source)
			if err != nil || !bytes.Equal(data, pngData.Bytes()) {
				t.Fatalf("normal map = %d bytes, %v; want the PNG", len(data), err)
			}
		})
	}
}

// map_Pr and map_Pm are packed into one metallicRoughnessTexture: roughness in green, metallic in blue, white where a map is absent.
func TestLoadModelFSMTLMetallicRoughnessMaps(t *testing.T) {
	grey := func(levels ...uint8) []byte {
		img := image.NewGray(image.Rect(0, 0, 2, 1))
		img.Pix[0], img.Pix[1] = levels[0], levels[1]
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	fsys := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl both\nf 1/1 2/2 3/3\nusemtl rough\nf 1/1 3/3 2/2\n")},
		"m.mtl": {Data: []byte("newmtl both\nPr 0.5\nmap_Pr r.png\nmap_Pm m.png\nnewmtl rough\nmap_Pr r.png\n")},
		"r.png": {Data: grey(10, 200)},
		"m.png": {Data: grey(0, 255)},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2][4]uint8{"both": {{255, 10, 0, 255}, {255, 200, 255, 255}}, "rough": {{255, 10, 255, 255}, {255, 200, 255, 255}}}
	for _, m := range doc.Materials {
		ref := m.MetallicRoughnessTexture
		if ref == nil {
			t.Fatalf("%s has no metallicRoughnessTexture", m.Name)
		}
		data, err := doc.ImageBytes(doc.Textures[ref.TextureIndex].Source)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for x, w := range want[m.Name] {
			c := color.NRGBAModel.Convert(img.At(x, 0)).(color.NRGBA)
			if got := [4]uint8{c.R, c.G, c.B, c.A}; got != w {
				t.Errorf("%s pixel %d = %v, want %v", m.Name, x, got, w)
			}
		}
	}
	if m := doc.Materials[0]; m.RoughnessFactor != 0.5 || m.MetallicFactor != 0 {
		t.Fatalf("both factors = %v, %v; want Pr 0.5 and the default metallic 0", m.RoughnessFactor, m.MetallicFactor)
	}
}

func TestLoadModelFSSTLASCII(t *testing.T) {
	data := []byte("solid tri\n facet normal 0 0 0\n  outer loop\n   vertex 0 0 0\n   vertex 1 0 0\n   vertex 0 1 0\n  endloop\n endfacet\nendsolid tri\n")
	doc, err := LoadModelFS(fstest.MapFS{"tri.stl": {Data: data}}, "tri.stl")
	if err != nil {
		t.Fatal(err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(doc.Meshes) != 1 || doc.Nodes[0].Name != "tri" || len(prim.Positions) != 3 {
		t.Fatalf("meshes = %+v", doc.Meshes)
	}
	// The file's zero facet normal is replaced by the winding-derived one.
	if n := prim.Normals[0]; n.Z != 1 {
		t.Fatalf("normal = %+v, want +Z", n)
	}
}

func TestLoadModelFSSTLBinary(t *testing.T) {
	data := binarySTL(t)
	doc, err := LoadModelFS(fstest.MapFS{"Part.STL": {Data: data}}, "Part.STL")
	if err != nil {
		t.Fatal(err)
	}
	if prim := doc.Meshes[0].Primitives[0]; len(prim.Positions) != 6 || prim.Normals[3].Y != 1 {
		t.Fatalf("primitive = %d positions, normal %+v; want 6 and +Y on the second facet", len(prim.Positions), prim.Normals[3])
	}
}

func TestLoadModelFSErrors(t *testing.T) {
	full := binarySTL(t)
	tests := []struct {
		name string
		fsys fstest.MapFS
		path string
		want string
	}{
		{"out of range index", fstest.MapFS{"m.obj": {Data: []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\nf 1 2 99\n")}}, "m.obj", "line=5"},
		{"bad vertex", fstest.MapFS{"m.obj": {Data: []byte("v 0 x 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")}}, "m.obj", "parseLine 1"},
		{"mixed face layouts", fstest.MapFS{"m.obj": {Data: []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nf 1/1 2/1 3/1\nf 1 3 2\n")}}, "m.obj", "line 6"},
		{"no faces", fstest.MapFS{"m.obj": {Data: []byte("v 0 0 0\n")}}, "m.obj", "has no faces"},
		{"missing MTL", fstest.MapFS{"m.obj": {Data: []byte("mtllib gone.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")}}, "m.obj", "mtllib gone.mtl"},
		{"bad MTL color", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nKd 1 x 0\n")}}, "m.obj", "line 2: Kd"},
		{"missing texture", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl a\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nmap_Kd gone.png\n")}}, "m.obj", "m.mtl line 2: map_Kd gone.png"},
		{"missing normal map", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl a\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nKd 1 1 1\nmap_Bump -bm 0.5 gone.png\n")}}, "m.obj", "m.mtl line 3: map_Bump gone.png"},
		{"missing norm", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl a\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nnorm gone.png\n")}}, "m.obj", "m.mtl line 2: norm gone.png"},
		{"unsupported bump option", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nbump -clamp on n.png\n")}}, "m.obj", "line 2: bump option -clamp"},
		{"bad bump scale", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nmap_Bump -bm x n.png\n")}}, "m.obj", "line 2: map_Bump -bm"},
		{"bad Pm", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nPm high\n")}}, "m.obj", "line 2: Pm"},
		{"missing map_Pm", fstest.MapFS{"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl a\nf 1 2 3\n")}, "m.mtl": {Data: []byte("newmtl a\nmap_Pm gone.png\n")}}, "m.obj", "m.mtl line 2: map_Pm gone.png"},
		{"truncated binary STL", fstest.MapFS{"p.stl": {Data: full[:len(full)-10]}}, "p.stl", "triangle 1 at byte 134"},
		{"bad ASCII STL", fstest.MapFS{"p.stl": {Data: []byte("solid p\n facet normal 0 0 1\n  outer loop\n   vertex 0 x 0\n   vertex 1 0 0\n   vertex 0 1 0\n  endloop\n endfacet\nendsolid p\n")}}, "p.stl", "line 4: Unable to parse float"},
		{"truncated ASCII STL", fstest.MapFS{"p.stl": {Data: []byte("solid p\n facet normal 0 0 1\n  outer loop\n   vertex 0 0\n")}}, "p.stl", "truncated"},
		{"missing file", fstest.MapFS{}, "gone.obj", "gone.obj"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadModelFS(tc.fsys, tc.path)
			if err == nil {
				t.Fatal("LoadModelFS succeeded")
			}
			if !strings.Contains(err.Error(), tc.path) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to name %s and contain %q", err, tc.path, tc.want)
			}
		})
	}
}

func TestLoadModelFSKeepsGLTFLoader(t *testing.T) {
	data := []byte(`{"asset":{"version":"2.0"},"scenes":[{"nodes":[]}],"scene":0}`)
	if _, err := LoadModelFS(fstest.MapFS{"empty.gltf": {Data: data}}, "empty.gltf"); err != nil {
		t.Fatal(err)
	}
}

func FuzzLoadModelFSOBJ(f *testing.F) {
	f.Add([]byte("mtllib m.mtl\no A\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvn 0 0 1\nusemtl a\nf 1/1/1 2/1/1 3/1/1\n"), []byte("newmtl a\nKd 1 0 0\nd 0.5\nKe 0 0 1\n"))
	f.Add([]byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nv 1 1 0\nf -4 -3 -2 -1\ng b\nf 1 2 4\n"), []byte(""))
	f.Add([]byte("v 0 0 0\nvt 0 0\nf 1/1 1 1\n"), []byte("Kd 1 1 1\n"))
	f.Fuzz(func(t *testing.T, obj, mtl []byte) {
		_, _ = LoadModelFS(fstest.MapFS{"m.obj": {Data: obj}, "m.mtl": {Data: mtl}}, "m.obj")
	})
}

func FuzzLoadModelFSSTL(f *testing.F) {
	f.Add([]byte("solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid t\n"))
	f.Add(binarySTL(f))
	f.Add(binarySTL(f)[:100])
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = LoadModelFS(fstest.MapFS{"p.stl": {Data: data}}, "p.stl")
	})
}

func loadOBJ(t *testing.T, src string) *Document {
	t.Helper()
	doc, err := LoadModelFS(fstest.MapFS{"m.obj": {Data: []byte(src)}}, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// binarySTL returns a two-facet binary STL: one facing +Z and one facing +Y, both with zero facet normals.
func binarySTL(tb testing.TB) []byte {
	tb.Helper()
	solid := stl.Solid{Triangles: []stl.Triangle{
		{Vertices: [3]stl.Vec3{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}},
		{Vertices: [3]stl.Vec3{{0, 0, 0}, {0, 0, 1}, {1, 0, 0}}},
	}}
	var buf bytes.Buffer
	if err := solid.WriteAll(&buf); err != nil {
		tb.Fatal(err)
	}
	if n := binary.LittleEndian.Uint32(buf.Bytes()[80:84]); n != 2 || buf.Len() != 84+2*50 {
		tb.Fatalf("binary STL has %d triangles and %d bytes", n, buf.Len())
	}
	return buf.Bytes()
}

func encodePNG(buf *bytes.Buffer) error {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255})
	img.Set(1, 1, color.NRGBA{B: 255, A: 255})
	return png.Encode(buf, img)
}
