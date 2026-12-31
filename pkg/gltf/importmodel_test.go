package gltf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hschendel/stl"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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

// TestLoadModelFSOBJPartsHaveTheirOwnVertices checks that each material's primitive holds only the vertices its faces use, with their bounds, texture coordinates and the normals smoothed across the materials.
func TestLoadModelFSOBJPartsHaveTheirOwnVertices(t *testing.T) {
	fsys := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 5 5 5\nv 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nv 6 5 5\nv 5 6 5\nvt 0 0\nvt 0.5 0\nvt 1 0\ns 1\nusemtl a\nf 3/1 4/2 2/3\nusemtl b\nf 1/1 6/2 7/3\nf 2/3 4/2 5/1\n")},
		"m.mtl": {Data: []byte("newmtl a\nKd 1 0 0\nnewmtl b\nKd 0 0 1\n")},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	a, b := doc.Meshes[0].Primitives[0], doc.Meshes[0].Primitives[1]
	if len(a.Positions) != 3 || len(a.Normals) != 3 || len(a.TexCoords0) != 3 || len(b.Positions) != 6 {
		t.Fatalf("material a has %d positions, %d normals and %d texture coordinates, b %d positions; want 3, 3, 3 and 6", len(a.Positions), len(a.Normals), len(a.TexCoords0), len(b.Positions))
	}
	corner := func(p Primitive, i int) (math3d.Vec3, math3d.Vec2) {
		v := p.Indices[i]
		return p.Positions[v], p.TexCoords0[v]
	}
	for i, want := range []math3d.Vec3{{X: 1}, {Y: 1}, {}} {
		if pos, uv := corner(a, i); pos != want || uv.X != float32(i)/2 {
			t.Errorf("corner %d of a is at %v with u %g, want %v and %g", i, pos, uv.X, want, float32(i)/2)
		}
	}
	if pos, _ := corner(b, 5); pos != (math3d.Vec3{Z: 1}) {
		t.Errorf("the last corner of b is at %v, want 0 0 1", pos)
	}
	normal := func(p Primitive, at math3d.Vec3) math3d.Vec3 {
		for i, pos := range p.Positions {
			if pos == at {
				return p.Normals[i]
			}
		}
		t.Fatalf("no vertex at %v", at)
		return math3d.Vec3{}
	}
	if na, nb := normal(a, math3d.Vec3{Y: 1}), normal(b, math3d.Vec3{Y: 1}); na != nb || na.X == 0 || na.Z == 0 {
		t.Errorf("the edge between the materials has normals %v and %v, want one smoothed over both faces", na, nb)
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

// The statements are those Blender 5.2 writes without its PBR extensions option, for the metallic and roughness each name gives.
func TestLoadModelFSMTLFromBlender(t *testing.T) {
	const header = "# Blender 5.2.0 LTS MTL File: 'None'\n# www.blender.org\n\n"
	const mtl = `newmtl m0.4:0.35
Ns 422.499969
Ka 0.400000 0.400000 0.400000
Ks 0.500000 0.500000 0.500000
illum 3
newmtl m1:0.1
Ns 810.000000
Ka 1.000000 1.000000 1.000000
illum 3
newmtl m0:0.8
Ns 39.999996
Ka 1.000000 1.000000 1.000000
d 0.400000
illum 9
newmtl m0:0.2
Ns 640.000000
Ka 1.000000 1.000000 1.000000
illum 2
newmtl m0.3:0.7
Ns 90.000000
Ka 0.300000 0.300000 0.300000
d 0.500000
illum 6
newmtl m0.02:0
Ns 1000.000000
Ka 0.020000 0.020000 0.020000
Ks 0.000000 0.000000 0.000000
illum 1
newmtl m0.7:1
Ns 0.000000
Ka 0.700000 0.700000 0.700000
illum 3
newmtl m0.6:0.25
Pr 0.250000
Pm 0.600000
Ks 0.500000 0.500000 0.500000
illum 3
`
	var names []string
	obj := "mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\n"
	for line := range strings.Lines(mtl) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "newmtl "); ok {
			names = append(names, name)
			obj += "usemtl " + name + "\nf 1 2 3\n"
		}
	}
	load := func(t *testing.T, text string) []Material {
		t.Helper()
		doc, err := LoadModelFS(fstest.MapFS{"m.obj": {Data: []byte(obj)}, "m.mtl": {Data: []byte(text)}}, "m.obj")
		if err != nil {
			t.Fatal(err)
		}
		if len(doc.Materials) != len(names) {
			t.Fatalf("%d materials, want %d", len(doc.Materials), len(names))
		}
		return doc.Materials
	}
	for _, m := range load(t, header+mtl) {
		var metallic, roughness float64
		if _, err := fmt.Sscanf(m.Name, "m%g:%g", &metallic, &roughness); err != nil {
			t.Fatal(err)
		}
		if !(math.Abs(float64(m.MetallicFactor)-metallic) <= 1e-4) || !(math.Abs(float64(m.RoughnessFactor)-roughness) <= 1e-4) {
			t.Errorf("metallic and roughness = %v and %v, want %v and %v", m.MetallicFactor, m.RoughnessFactor, metallic, roughness)
		}
	}
	// What Blender never writes there is skipped, as in the files of every other program.
	odd := strings.Replace(mtl, "Ka 0.400000 0.400000 0.400000\n", "Ka 0.400000 0.400000 0.400000\nKa spectral a.rfl 1\nillum\nmap_refl -type sphere\n", 1)
	if m := load(t, header+odd)[0]; !(math.Abs(float64(m.MetallicFactor-0.4)) <= 1e-4) {
		t.Errorf("odd statements: metallic = %v, want 0.4", m.MetallicFactor)
	}
	// Without the header, or with one that names no version of Blender, the same statements keep the meaning they have everywhere else.
	for _, h := range []string{"", "# Blender MTL File: 'None'\n", "# exported for Blender 5\n"} {
		m := load(t, h+mtl)[0]
		if want := float32(math.Sqrt(2 / (422.499969 + 2))); m.MetallicFactor != 0 || !(math.Abs(float64(m.RoughnessFactor-want)) <= 1e-6) {
			t.Errorf("header %q: metallic and roughness = %v and %v, want 0 and %v", h, m.MetallicFactor, m.RoughnessFactor, want)
		}
	}
}

func TestLoadModelFSMTLFromBlenderMaps(t *testing.T) {
	grey := func(size int, v uint8) *fstest.MapFile {
		img := image.NewGray(image.Rect(0, 0, size, size))
		for i := range img.Pix {
			img.Pix[i] = v
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return &fstest.MapFile{Data: buf.Bytes()}
	}
	files := func(mtl string) fstest.MapFS {
		return fstest.MapFS{
			"m.obj":   {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl a\nf 1/1 2/2 3/3\n")},
			"m.mtl":   {Data: []byte("# Blender 5.2.0 LTS MTL File: 'None'\n\nnewmtl a\nKs 0.5 0.5 0.5\n" + mtl)},
			"r.png":   grey(2, 64),
			"m.png":   grey(2, 200),
			"big.png": grey(4, 200),
		}
	}
	for name, tc := range map[string]struct {
		mtl                 string
		metallic, roughness float32
		green, blue         uint8 // Zero for no texture.
	}{
		"both maps":      {"Ka 1 1 1\nillum 2\nmap_Ns r.png\nmap_refl m.png\n", 1, 1, 64, 200},
		"roughness map":  {"Ka 0.3 0.3 0.3\nillum 3\nmap_Ns r.png\n", 0.3, 1, 64, 255},
		"metallic map":   {"Ns 250\nKa 1 1 1\nillum 2\nmap_refl m.png\n", 1, 0.5, 255, 200},
		"PBR extensions": {"illum 2\nmap_Pr r.png\nmap_Pm m.png\n", 1, 1, 64, 200},
		"no such file":   {"Ns 90\nKa 0.3 0.3 0.3\nillum 3\nmap_refl gone.png\n", 0.3, 0.7, 0, 0},
		"other format":   {"Ka 1 1 1\nillum 2\nmap_Ns r.exr\n", 0, 0.5, 0, 0},
		"two sizes":      {"Ka 1 1 1\nillum 2\nmap_Ns r.png\nmap_refl big.png\n", 0, 0.5, 0, 0},
	} {
		doc, err := LoadModelFS(files(tc.mtl), "m.obj")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		m := doc.Materials[0]
		if m.MetallicFactor != tc.metallic || m.RoughnessFactor != tc.roughness {
			t.Errorf("%s: metallic and roughness factors = %v and %v, want %v and %v", name, m.MetallicFactor, m.RoughnessFactor, tc.metallic, tc.roughness)
		}
		if (m.MetallicRoughnessTexture != nil) != (tc.green > 0) {
			t.Errorf("%s: metallicRoughnessTexture = %v", name, m.MetallicRoughnessTexture)
			continue
		}
		if tc.green == 0 {
			continue
		}
		data, err := doc.ImageBytes(doc.Textures[m.MetallicRoughnessTexture.TextureIndex].Source)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if c := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); c.G != tc.green || c.B != tc.blue {
			t.Errorf("%s: packed pixel = %v, want green %d and blue %d", name, c, tc.green, tc.blue)
		}
	}
	// A map the PBR extensions name must still be readable.
	if _, err := LoadModelFS(files("map_Pr gone.png\n"), "m.obj"); err == nil {
		t.Error("a missing map_Pr loaded without an error")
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
	f.Add([]byte("v 0 0 0\nv 2 0 0\nv 2 1 0\nv 1 1 0\nv 1 2 0\nv 0 2 0\nf 5 4 3 2 1 6\nf 1 3 2 4 1 5 6\n"), []byte(""))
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

func encodeTestWebP(c color.NRGBA) []byte {
	var bits uint64
	var nbits uint
	var stream []byte
	writeBits := func(val uint32, n uint) {
		bits |= uint64(val) << nbits
		nbits += n
		for nbits >= 8 {
			stream = append(stream, byte(bits))
			bits >>= 8
			nbits -= 8
		}
	}
	writeBits(0, 1)
	writeBits(0, 1)
	writeBits(0, 1)
	for _, sym := range []uint32{uint32(c.G), uint32(c.R), uint32(c.B), uint32(c.A), 0} {
		writeBits(1, 1)
		writeBits(0, 1)
		writeBits(1, 1)
		writeBits(sym, 8)
	}
	if nbits > 0 {
		stream = append(stream, byte(bits))
	}
	vp8l := make([]byte, 0, 5+len(stream))
	vp8l = append(vp8l, 0x2f)
	vp8l = binary.LittleEndian.AppendUint32(vp8l, uint32(1<<28))
	vp8l = append(vp8l, stream...)
	chunkPadded := len(vp8l)
	if chunkPadded%2 != 0 {
		chunkPadded++
	}
	out := make([]byte, 0, 12+8+chunkPadded)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+8+chunkPadded))
	out = append(out, "WEBP"...)
	out = append(out, "VP8L"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(vp8l)))
	out = append(out, vp8l...)
	if len(vp8l)%2 != 0 {
		out = append(out, 0)
	}
	return out
}

func TestLoadModelFSMTLEmissiveAndOpacityMaps(t *testing.T) {
	makePNG := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		img.SetNRGBA(0, 0, c)
		img.SetNRGBA(1, 0, c)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	makeGray := func(a, b uint8) []byte {
		img := image.NewGray(image.Rect(0, 0, 2, 1))
		img.Pix[0], img.Pix[1] = a, b
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	fsys := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl glow\nf 1/1 2/2 3/3\nusemtl glow_tinted\nf 1/1 3/3 2/2\nusemtl cutout\nf 2/2 1/1 3/3\nusemtl alpha_only\nf 2/2 3/3 1/1\n")},
		"m.mtl": {Data: []byte(strings.Join([]string{
			"newmtl glow",
			"map_Ke emit.png",
			"newmtl glow_tinted",
			"Ke 0.5 0.25 0",
			"map_Ke emit.png",
			"newmtl cutout",
			"map_Kd albedo.png",
			"map_d mask.png",
			"newmtl alpha_only",
			"Kd 0.2 0.4 0.6",
			"map_d mask.png",
			"",
		}, "\n"))},
		"emit.png":   {Data: makePNG(color.NRGBA{R: 255, G: 128, B: 0, A: 255})},
		"albedo.png": {Data: makePNG(color.NRGBA{R: 100, G: 150, B: 200, A: 255})},
		"mask.png":   {Data: makeGray(0, 200)},
	}

	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Material{}
	for _, m := range doc.Materials {
		byName[m.Name] = m
	}

	glow := byName["glow"]
	if glow.EmissiveTexture == nil {
		t.Fatal("glow missing EmissiveTexture")
	}
	if glow.EmissiveFactor.X != 1 || glow.EmissiveFactor.Y != 1 || glow.EmissiveFactor.Z != 1 {
		t.Fatalf("glow EmissiveFactor = %+v, want (1,1,1) when Ke omitted", glow.EmissiveFactor)
	}

	tinted := byName["glow_tinted"]
	if tinted.EmissiveTexture == nil || tinted.EmissiveFactor.X != 0.5 || tinted.EmissiveFactor.Y != 0.25 || tinted.EmissiveFactor.Z != 0 {
		t.Fatalf("glow_tinted = %+v", tinted)
	}

	cutout := byName["cutout"]
	if cutout.BaseColorTexture == nil || cutout.AlphaMode != AlphaBlend {
		t.Fatalf("cutout = tex:%v mode:%v", cutout.BaseColorTexture, cutout.AlphaMode)
	}
	img, err := doc.DecodeImage(doc.Textures[cutout.BaseColorTexture.TextureIndex].ImageIndex())
	if err != nil {
		t.Fatal(err)
	}
	p0 := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	p1 := color.NRGBAModel.Convert(img.At(1, 0)).(color.NRGBA)
	if p0 != (color.NRGBA{R: 100, G: 150, B: 200, A: 0}) || p1 != (color.NRGBA{R: 100, G: 150, B: 200, A: 200}) {
		t.Fatalf("cutout combined pixels = %+v, %+v", p0, p1)
	}

	alphaOnly := byName["alpha_only"]
	if alphaOnly.BaseColorTexture == nil || alphaOnly.AlphaMode != AlphaBlend {
		t.Fatalf("alpha_only = tex:%v mode:%v", alphaOnly.BaseColorTexture, alphaOnly.AlphaMode)
	}
	aImg, err := doc.DecodeImage(doc.Textures[alphaOnly.BaseColorTexture.TextureIndex].ImageIndex())
	if err != nil {
		t.Fatal(err)
	}
	ap1 := color.NRGBAModel.Convert(aImg.At(1, 0)).(color.NRGBA)
	if ap1 != (color.NRGBA{R: 255, G: 255, B: 255, A: 200}) {
		t.Fatalf("alpha_only pixel[1] = %+v, want white RGB with alpha 200", ap1)
	}
}

func TestLoadModelFSMTLTextureTransformScaleOffset(t *testing.T) {
	var pngData bytes.Buffer
	if err := encodePNG(&pngData); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"m.obj":   {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0.2 0.3\nvt 1 0\nvt 0 1\nusemtl tiled\nf 1/1 2/2 3/3\n")},
		"m.mtl":   {Data: []byte("newmtl tiled\nmap_Kd -s 2 0.5 1 -o 0.1 0.2 0 tex.png\nmap_Bump -bm 0.4 -s 3 3 -o -0.25 0.5 tex.png\n")},
		"tex.png": {Data: pngData.Bytes()},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	hasExt := false
	for _, e := range doc.ExtensionsUsed {
		if e == extTextureTransform {
			hasExt = true
		}
	}
	if !hasExt {
		t.Fatalf("ExtensionsUsed = %v, want %q", doc.ExtensionsUsed, extTextureTransform)
	}
	prim := doc.Meshes[0].Primitives[0]
	ref := doc.Materials[0].BaseColorTexture
	if ref == nil || ref.Transform == nil {
		t.Fatal("missing KHR_texture_transform on BaseColorTexture")
	}
	// Verify exact UV transformation matches OBJ bottom-left math converted to glTF top-left:
	// vt = (0.2, 0.3), -s 2 0.5 -o 0.1 0.2 -> OBJ (0.5, 0.35) -> glTF (0.5, 0.65).
	uvs, err := doc.TransformTexCoords(prim, ref, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := uvs[prim.Indices[0]]
	if !(abs32(got.X-0.5) <= 1e-5) || !(abs32(got.Y-0.65) <= 1e-5) {
		t.Fatalf("transformed UV = %+v, want (0.5, 0.65)", got)
	}

	nRef := doc.Materials[0].NormalTexture
	if nRef == nil || nRef.Transform == nil || !(abs32(nRef.Scale-0.4) <= 1e-5) {
		t.Fatalf("NormalTexture = %+v", nRef)
	}
	if nRef.Transform.Scale != [2]float32{3, 3} || !(abs32(nRef.Transform.Offset[0]-(-0.25)) <= 1e-5) || !(abs32(nRef.Transform.Offset[1]-(-2.5)) <= 1e-5) {
		t.Fatalf("NormalTexture transform = %+v", nRef.Transform)
	}
}

func TestLoadModelFSMTLNsAndKsRoughnessFallback(t *testing.T) {
	fsys := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl ns_only\nf 1 2 3\nusemtl pr_wins\nf 1 3 2\nusemtl ns_zero_ks\nf 2 1 3\nusemtl ks_only\nf 2 3 1\n")},
		"m.mtl": {Data: []byte(strings.Join([]string{
			"newmtl ns_only",
			"Ns 98",
			"newmtl pr_wins",
			"Ns 1000",
			"Pr 0.75",
			"newmtl ns_zero_ks",
			"Ns 200",
			"Ks 0 0 0",
			"newmtl ks_only",
			"Ks 0.2 0.6 0.4",
			"",
		}, "\n"))},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Material{}
	for _, m := range doc.Materials {
		byName[m.Name] = m
	}
	// sqrt(2 / (98 + 2)) = sqrt(0.02) ~= 0.14142135
	if got := byName["ns_only"].RoughnessFactor; !(abs32(got-0.14142135) <= 1e-4) {
		t.Fatalf("ns_only roughness = %v, want ~0.1414", got)
	}
	if got := byName["pr_wins"].RoughnessFactor; !(abs32(got-0.75) <= 1e-5) {
		t.Fatalf("pr_wins roughness = %v, want 0.75", got)
	}
	if got := byName["ns_zero_ks"].RoughnessFactor; !(abs32(got-1) <= 1e-5) {
		t.Fatalf("ns_zero_ks roughness = %v, want 1", got)
	}
	if got := byName["ks_only"].RoughnessFactor; !(abs32(got-0.4) <= 1e-5) {
		t.Fatalf("ks_only roughness = %v, want 0.4", got)
	}
}

func TestLoadModelFSMTLWebPTextures(t *testing.T) {
	wantColor := color.NRGBA{R: 33, G: 144, B: 222, A: 255}
	webpBytes := encodeTestWebP(wantColor)
	fsys := fstest.MapFS{
		"m.obj":       {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl w\nf 1/1 2/2 3/3\n")},
		"m.mtl":       {Data: []byte("newmtl w\nmap_Kd albedo.webp\nmap_Pr rough.webp\n")},
		"albedo.webp": {Data: webpBytes},
		"rough.webp":  {Data: encodeTestWebP(color.NRGBA{R: 128, G: 128, B: 128, A: 255})},
	}
	doc, err := LoadModelFS(fsys, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	ref := doc.Materials[0].BaseColorTexture
	if ref == nil {
		t.Fatal("missing BaseColorTexture")
	}
	tex := doc.Textures[ref.TextureIndex]
	if tex.WebPSource < 0 || tex.ImageIndex() != tex.WebPSource {
		t.Fatalf("texture = %+v, want EXT_texture_webp WebPSource", tex)
	}
	if doc.Images[tex.ImageIndex()].MimeType != "image/webp" {
		t.Fatalf("mime = %q, want image/webp", doc.Images[tex.ImageIndex()].MimeType)
	}
	img, err := doc.DecodeImage(tex.ImageIndex())
	if err != nil {
		t.Fatal(err)
	}
	if got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); got != wantColor {
		t.Fatalf("decoded WebP pixel = %+v, want %+v", got, wantColor)
	}
	if doc.Materials[0].MetallicRoughnessTexture == nil {
		t.Fatal("missing MetallicRoughnessTexture from WebP map_Pr")
	}

	// Corrupt WebP must fail cleanly naming the file.
	badFS := fstest.MapFS{
		"m.obj":    {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl w\nf 1 2 3\n")},
		"m.mtl":    {Data: []byte("newmtl w\nmap_Kd bad.webp\n")},
		"bad.webp": {Data: []byte("not a webp")},
	}
	if _, err := LoadModelFS(badFS, "m.obj"); err == nil || !strings.Contains(err.Error(), "bad.webp") {
		t.Fatalf("corrupt WebP err = %v, want error naming bad.webp", err)
	}
}

func TestLoadModelFSOBJSmoothingGroups(t *testing.T) {
	// Two perpendicular triangles sharing edge (0,0,0)-(1,0,0):
	// Tri 1: (0,0,0), (1,0,0), (0,2,0) -> cross = (0, 0, 2) (area = 1.0)
	// Tri 2: (0,0,0), (0,0,1), (1,0,0) -> cross = (0, 1, 0) (area = 0.5)
	// Under s 1, shared vertices accumulate (0, 1, 2) -> normalized (0, 1/sqrt(5), 2/sqrt(5)).
	smoothOBJ := strings.Join([]string{
		"v 0 0 0",
		"v 1 0 0",
		"v 0 2 0",
		"v 0 0 1",
		"s 1",
		"f 1 2 3",
		"f 1 4 2",
		"",
	}, "\n")
	doc := loadOBJ(t, smoothOBJ)
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.Positions) != 4 {
		t.Fatalf("smooth group should share vertices (got %d positions, want 4)", len(prim.Positions))
	}
	wantSharedY := float32(1.0 / 2.2360679775)
	wantSharedZ := float32(2.0 / 2.2360679775)
	for _, vi := range []uint32{prim.Indices[0], prim.Indices[1]} {
		n := prim.Normals[vi]
		if !(abs32(n.X) <= 1e-5) || !(abs32(n.Y-wantSharedY) <= 1e-4) || !(abs32(n.Z-wantSharedZ) <= 1e-4) {
			t.Fatalf("shared vertex %d normal = %+v, want area-weighted (0, %v, %v)", vi, n, wantSharedY, wantSharedZ)
		}
	}
	// Unshared vertices keep their own face normal.
	if n := prim.Normals[prim.Indices[2]]; !(abs32(n.Z-1) <= 1e-5) {
		t.Fatalf("unshared tri1 vertex normal = %+v, want (0,0,1)", n)
	}
	if n := prim.Normals[prim.Indices[4]]; !(abs32(n.Y-1) <= 1e-5) {
		t.Fatalf("unshared tri2 vertex normal = %+v, want (0,1,0)", n)
	}

	// Different smoothing groups (s 1 vs s 2) must split vertices and keep flat face normals.
	splitOBJ := "v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\ns 1\nf 1 2 3\ns 2\nf 1 4 2\n"
	splitDoc := loadOBJ(t, splitOBJ)
	sPrim := splitDoc.Meshes[0].Primitives[0]
	if len(sPrim.Positions) != 6 {
		t.Fatalf("different smoothing groups should split shared edge (got %d positions, want 6)", len(sPrim.Positions))
	}
	if n := sPrim.Normals[sPrim.Indices[0]]; !(abs32(n.Z-1) <= 1e-5) {
		t.Fatalf("s 1 normal = %+v, want (0,0,1)", n)
	}
	if n := sPrim.Normals[sPrim.Indices[3]]; !(abs32(n.Y-1) <= 1e-5) {
		t.Fatalf("s 2 normal = %+v, want (0,1,0)", n)
	}

	// "s on" behaves like smoothing group 1.
	onOBJ := "v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\ns on\nf 1 2 3\nf 1 4 2\n"
	onDoc := loadOBJ(t, onOBJ)
	onPrim := onDoc.Meshes[0].Primitives[0]
	if len(onPrim.Positions) != 4 {
		t.Fatalf("s on positions = %d, want 4", len(onPrim.Positions))
	}
	if n := onPrim.Normals[onPrim.Indices[0]]; !(abs32(n.Y-0.70710678) <= 1e-4) || !(abs32(n.Z-0.70710678) <= 1e-4) {
		t.Fatalf("s on shared normal = %+v, want (0, 0.7071, 0.7071)", n)
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestLoadModelFSMTLAndOBJSmoothingEdgeCases(t *testing.T) {
	makePNG := func(w, h int) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	// 1. map_Kd with -s 2 2 combined with untransformed map_d must fail with transform mismatch.
	mismatchTransformFS := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl a\nf 1 2 3\n")},
		"m.mtl": {Data: []byte("newmtl a\nmap_Kd -s 2 2 c.png\nmap_d d.png\n")},
		"c.png": {Data: makePNG(2, 2)},
		"d.png": {Data: makePNG(2, 2)},
	}
	if _, err := LoadModelFS(mismatchTransformFS, "m.obj"); err == nil || !strings.Contains(err.Error(), "different UV transforms") {
		t.Fatalf("map_Kd -s 2 2 + untransformed map_d err = %v, want transform mismatch", err)
	}

	// 2. map_Ke with explicit Ke 0 0 0 keeps EmissiveFactor (0, 0, 0).
	zeroKeFS := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nvt 1 0\nvt 0 1\nusemtl a\nf 1/1 2/2 3/3\n")},
		"m.mtl": {Data: []byte("newmtl a\nKe 0 0 0\nmap_Ke e.png\n")},
		"e.png": {Data: makePNG(2, 2)},
	}
	doc, err := LoadModelFS(zeroKeFS, "m.obj")
	if err != nil {
		t.Fatal(err)
	}
	if ef := doc.Materials[0].EmissiveFactor; ef.X != 0 || ef.Y != 0 || ef.Z != 0 {
		t.Fatalf("explicit Ke 0 0 0 with map_Ke gave EmissiveFactor = %+v, want (0,0,0)", ef)
	}

	// 3. map_d dimension mismatch with map_Kd returns a clear error.
	mismatchSizeFS := fstest.MapFS{
		"m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl a\nf 1 2 3\n")},
		"m.mtl": {Data: []byte("newmtl a\nmap_Kd c.png\nmap_d d.png\n")},
		"c.png": {Data: makePNG(2, 2)},
		"d.png": {Data: makePNG(4, 2)},
	}
	if _, err := LoadModelFS(mismatchSizeFS, "m.obj"); err == nil || !strings.Contains(err.Error(), "same size") {
		t.Fatalf("map_d size mismatch err = %v, want same size error", err)
	}

	// 4. PNG disguised with .webp extension must be rejected instead of accepted as image/webp.
	fakeWebPFS := fstest.MapFS{
		"m.obj":     {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl a\nf 1 2 3\n")},
		"m.mtl":     {Data: []byte("newmtl a\nmap_Kd fake.webp\n")},
		"fake.webp": {Data: makePNG(2, 2)},
	}
	if _, err := LoadModelFS(fakeWebPFS, "m.obj"); err == nil || !strings.Contains(err.Error(), "expected webp") {
		t.Fatalf("PNG renamed .webp err = %v, want expected webp error", err)
	}

	// 5. Smoothing group across a UV seam (same 3D position, different vt) and degenerate zero-area triangle.
	uvSeamOBJ := strings.Join([]string{
		"v 0 0 0",
		"v 1 0 0",
		"v 0 1 0",
		"v 0 0 1",
		"vt 0 0",
		"vt 1 0",
		"vt 0 1",
		"vt 0.5 0.5",
		"s 1",
		"f 1/1 2/2 3/3",
		"f 1/4 4/3 2/2", // vertex 1 uses a different vt (UV seam)
		"f 1/1 1/1 2/2", // degenerate zero-area triangle must not produce NaN
		"",
	}, "\n")
	seamDoc := loadOBJ(t, uvSeamOBJ)
	sPrim := seamDoc.Meshes[0].Primitives[0]
	// Both UV-seam copies of v1 (at tri 0 corner 0 and tri 1 corner 0) must share the smooth diagonal normal (0, 1/sqrt(2), 1/sqrt(2)).
	n0 := sPrim.Normals[sPrim.Indices[0]]
	n1 := sPrim.Normals[sPrim.Indices[3]]
	if !(abs32(n0.Y-0.70710678) <= 1e-4) || !(abs32(n0.Z-0.70710678) <= 1e-4) {
		t.Fatalf("UV seam vertex copy 0 normal = %+v, want (0, 0.7071, 0.7071)", n0)
	}
	if !(abs32(n1.Y-0.70710678) <= 1e-4) || !(abs32(n1.Z-0.70710678) <= 1e-4) {
		t.Fatalf("UV seam vertex copy 1 normal = %+v, want (0, 0.7071, 0.7071)", n1)
	}
}

// OBJ and STL cannot hold attachment sockets, so geometry named like one keeps its name and is no socket, which would not be drawn.
func TestLoadModelFSNamesNoSockets(t *testing.T) {
	const tri = "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"
	const solid = "solid a\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid a\n"
	fsys := fstest.MapFS{
		"named.obj":        {Data: []byte("o socket_plate\n" + tri + "g wall-socket\nf 1 2 3\no plate\nf 1 2 3\n")},
		"Socket_Box.obj":   {Data: []byte(tri)},
		"SOCKET_Blade.stl": {Data: []byte(solid)},
	}
	for file, want := range map[string][]string{
		"named.obj":        {"socket_plate", "wall-socket", "plate"},
		"Socket_Box.obj":   {"Socket_Box"},
		"SOCKET_Blade.stl": {"SOCKET_Blade"},
	} {
		doc, err := LoadModelFS(fsys, file)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for i, n := range doc.Nodes {
			names = append(names, n.Name)
			if doc.IsSocketNode(i) || !n.IsDrawable() {
				t.Errorf("%s: node %q is a socket or not drawable", file, n.Name)
			}
		}
		if !slices.Equal(names, want) {
			t.Errorf("%s: nodes %q, want %q", file, names, want)
		}
	}
}
