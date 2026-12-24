package gltf_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// --- Binary FBX Test Builder (supports v7400 32-bit and v7500 64-bit) ---

type testFBXProp struct {
	typ byte
	val any
	zip bool // for array types: compress with zlib (encoding=1)
}

type testFBXNode struct {
	name     string
	props    []testFBXProp
	children []*testFBXNode
}

func fbxStr(s string) testFBXProp                { return testFBXProp{typ: 'S', val: s} }
func fbxRaw(b []byte) testFBXProp                { return testFBXProp{typ: 'R', val: b} }
func fbxI16(v int16) testFBXProp                 { return testFBXProp{typ: 'Y', val: v} }
func fbxBool(v byte) testFBXProp                 { return testFBXProp{typ: 'C', val: v} }
func fbxI32(v int32) testFBXProp                 { return testFBXProp{typ: 'I', val: v} }
func fbxI64(v int64) testFBXProp                 { return testFBXProp{typ: 'L', val: v} }
func fbxF32(v float32) testFBXProp               { return testFBXProp{typ: 'F', val: v} }
func fbxF64(v float64) testFBXProp               { return testFBXProp{typ: 'D', val: v} }
func fbxF64s(v []float64, zip bool) testFBXProp  { return testFBXProp{typ: 'd', val: v, zip: zip} }
func fbxF32s(v []float32, zip bool) testFBXProp  { return testFBXProp{typ: 'f', val: v, zip: zip} }
func fbxI32s(v []int32, zip bool) testFBXProp    { return testFBXProp{typ: 'i', val: v, zip: zip} }
func fbxI64s(v []int64, zip bool) testFBXProp    { return testFBXProp{typ: 'l', val: v, zip: zip} }
func fbxBytesArr(v []byte, zip bool) testFBXProp { return testFBXProp{typ: 'b', val: v, zip: zip} }

func fbxNodeDef(name string, props []testFBXProp, children ...*testFBXNode) *testFBXNode {
	return &testFBXNode{name: name, props: props, children: children}
}

func fbxP70(name, typ, sub, flags string, vals ...testFBXProp) *testFBXNode {
	ps := []testFBXProp{fbxStr(name), fbxStr(typ), fbxStr(sub), fbxStr(flags)}
	ps = append(ps, vals...)
	return fbxNodeDef("P", ps)
}

func fbxOO(src, dst int64) *testFBXNode {
	return fbxNodeDef("C", []testFBXProp{fbxStr("OO"), fbxI64(src), fbxI64(dst)})
}

func fbxOP(src, dst int64, prop string) *testFBXNode {
	return fbxNodeDef("C", []testFBXProp{fbxStr("OP"), fbxI64(src), fbxI64(dst), fbxStr(prop)})
}

func encodeTestFBXProp(p testFBXProp) []byte {
	var out []byte
	out = append(out, p.typ)
	switch p.typ {
	case 'Y':
		out = binary.LittleEndian.AppendUint16(out, uint16(p.val.(int16)))
	case 'C':
		out = append(out, p.val.(byte))
	case 'I':
		out = binary.LittleEndian.AppendUint32(out, uint32(p.val.(int32)))
	case 'F':
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(p.val.(float32)))
	case 'D':
		out = binary.LittleEndian.AppendUint64(out, math.Float64bits(p.val.(float64)))
	case 'L':
		out = binary.LittleEndian.AppendUint64(out, uint64(p.val.(int64)))
	case 'S':
		s := p.val.(string)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(s)))
		out = append(out, s...)
	case 'R':
		b := p.val.([]byte)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(b)))
		out = append(out, b...)
	case 'd', 'f', 'i', 'l', 'b', 'c':
		var raw []byte
		var arrLen uint32
		switch p.typ {
		case 'd':
			xs := p.val.([]float64)
			arrLen = uint32(len(xs))
			for _, x := range xs {
				raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(x))
			}
		case 'f':
			xs := p.val.([]float32)
			arrLen = uint32(len(xs))
			for _, x := range xs {
				raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(x))
			}
		case 'i':
			xs := p.val.([]int32)
			arrLen = uint32(len(xs))
			for _, x := range xs {
				raw = binary.LittleEndian.AppendUint32(raw, uint32(x))
			}
		case 'l':
			xs := p.val.([]int64)
			arrLen = uint32(len(xs))
			for _, x := range xs {
				raw = binary.LittleEndian.AppendUint64(raw, uint64(x))
			}
		case 'b', 'c':
			xs := p.val.([]byte)
			arrLen = uint32(len(xs))
			raw = append(raw, xs...)
		}
		var enc uint32
		payload := raw
		if p.zip {
			enc = 1
			var zb bytes.Buffer
			zw := zlib.NewWriter(&zb)
			_, _ = zw.Write(raw)
			_ = zw.Close()
			payload = zb.Bytes()
		}
		out = binary.LittleEndian.AppendUint32(out, arrLen)
		out = binary.LittleEndian.AppendUint32(out, enc)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(payload)))
		out = append(out, payload...)
	}
	return out
}

func buildBinaryFBX(version uint32, nodes ...*testFBXNode) []byte {
	is64 := version >= 7500
	nullLen := 13
	if is64 {
		nullLen = 25
	}
	var out []byte
	out = append(out, "Kaydara FBX Binary  \x00"...)
	out = append(out, 0x1A, 0x00)
	out = binary.LittleEndian.AppendUint32(out, version)

	var writeNode func(n *testFBXNode)
	writeNode = func(n *testFBXNode) {
		var propBytes []byte
		for _, p := range n.props {
			propBytes = append(propBytes, encodeTestFBXProp(p)...)
		}
		hdrStart := len(out)
		if is64 {
			out = append(out, make([]byte, 24)...)
		} else {
			out = append(out, make([]byte, 12)...)
		}
		out = append(out, byte(len(n.name)))
		out = append(out, n.name...)
		out = append(out, propBytes...)
		if len(n.children) > 0 {
			for _, ch := range n.children {
				writeNode(ch)
			}
			out = append(out, make([]byte, nullLen)...)
		}
		endOff := uint64(len(out))
		if is64 {
			binary.LittleEndian.PutUint64(out[hdrStart:hdrStart+8], endOff)
			binary.LittleEndian.PutUint64(out[hdrStart+8:hdrStart+16], uint64(len(n.props)))
			binary.LittleEndian.PutUint64(out[hdrStart+16:hdrStart+24], uint64(len(propBytes)))
		} else {
			binary.LittleEndian.PutUint32(out[hdrStart:hdrStart+4], uint32(endOff))
			binary.LittleEndian.PutUint32(out[hdrStart+4:hdrStart+8], uint32(len(n.props)))
			binary.LittleEndian.PutUint32(out[hdrStart+8:hdrStart+12], uint32(len(propBytes)))
		}
	}

	for _, n := range nodes {
		writeNode(n)
	}
	out = append(out, make([]byte, nullLen)...)
	return out
}

func makeTestPNG(w, h int, c color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func approxF32(a, b, eps float32) bool {
	return float32(math.Abs(float64(a-b))) <= eps
}

func approxVec3(a, b math3d.Vec3, eps float32) bool {
	return approxF32(a.X, b.X, eps) && approxF32(a.Y, b.Y, eps) && approxF32(a.Z, b.Z, eps)
}

func approxQuat(a, b math3d.Quat, eps float32) bool {
	same := approxF32(a.X, b.X, eps) && approxF32(a.Y, b.Y, eps) && approxF32(a.Z, b.Z, eps) && approxF32(a.W, b.W, eps)
	neg := approxF32(a.X, -b.X, eps) && approxF32(a.Y, -b.Y, eps) && approxF32(a.Z, -b.Z, eps) && approxF32(a.W, -b.W, eps)
	return same || neg
}

// --- 1. Binary v7400 (32-bit) & v7500 (64-bit), zlib arrays, multi-material quad/n-gon, UVs, colors, embedded+external PNG/WebP ---

func buildMultiMaterialBinaryFBX(version uint32, compress bool, embeddedPNG []byte) []byte {
	// Quad (0,1,2,3) with Material 0 + Concave Pentagon (4,5,6,7,8) with Material 1.
	// Coordinates in cm (UnitScaleFactor = 1.0 -> 0.01 m).
	verts := []float64{
		// Quad: [0..100] x [0..100] at z=0
		0, 0, 0,
		100, 0, 0,
		100, 100, 0,
		0, 100, 0,
		// Concave pentagon (arrow shape) at x=[200..400], y=[0..200]
		200, 0, 0,
		400, 0, 0,
		320, 100, 0, // concave reflex notch
		400, 200, 0,
		200, 200, 0,
	}
	polyIdx := []int32{
		0, 1, 2, ^int32(3),
		4, 5, 6, 7, ^int32(8),
	}
	// 9 polygon-vertex normals (all +Z).
	normals := []float64{
		0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1,
		0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1,
	}
	// UV0 via IndexToDirect (V will be flipped: 1 - v).
	uv0 := []float64{0, 0, 1, 0, 1, 1, 0, 1, 0.5, 0.5}
	uv0Idx := []int32{0, 1, 2, 3, 0, 1, 4, 2, 3}
	// UV1 via Direct ByVertice.
	uv1 := []float64{
		0, 0.2, 0.5, 0.2, 0.5, 0.8, 0, 0.8,
		0.1, 0.1, 0.9, 0.1, 0.5, 0.5, 0.9, 0.9, 0.1, 0.9,
	}
	// Vertex colors (AllSame or ByVertice).
	colors := []float64{1, 0.5, 0.25, 1}

	return buildBinaryFBX(version,
		fbxNodeDef("FBXHeaderExtension", nil,
			fbxNodeDef("FBXVersion", []testFBXProp{fbxI32(int32(version)), fbxI16(7), fbxBool(1), fbxF32(1.5)}),
			fbxNodeDef("ExtraArrays", []testFBXProp{
				fbxF32s([]float32{1, 2, 3}, compress),
				fbxBytesArr([]byte{1, 0, 1}, compress),
			}),
		),
		fbxNodeDef("GlobalSettings", nil,
			fbxNodeDef("Properties70", nil,
				fbxP70("UpAxis", "int", "Integer", "", fbxI32(1)),
				fbxP70("UpAxisSign", "int", "Integer", "", fbxI32(1)),
				fbxP70("FrontAxis", "int", "Integer", "", fbxI32(2)),
				fbxP70("FrontAxisSign", "int", "Integer", "", fbxI32(1)),
				fbxP70("CoordAxis", "int", "Integer", "", fbxI32(0)),
				fbxP70("CoordAxisSign", "int", "Integer", "", fbxI32(1)),
				fbxP70("UnitScaleFactor", "double", "Number", "", fbxF64(1.0)),
			),
		),
		fbxNodeDef("Objects", nil,
			fbxNodeDef("Model", []testFBXProp{fbxI64(100), fbxStr("MultiMatMesh\x00\x01Model"), fbxStr("Mesh")},
				fbxNodeDef("Properties70", nil,
					fbxP70("Lcl Translation", "Lcl Translation", "", "A", fbxF64(0), fbxF64(0), fbxF64(0)),
				),
			),
			fbxNodeDef("Geometry", []testFBXProp{fbxI64(200), fbxStr("MultiMatGeom\x00\x01Geometry"), fbxStr("Mesh")},
				fbxNodeDef("Vertices", []testFBXProp{fbxF64s(verts, compress)}),
				fbxNodeDef("PolygonVertexIndex", []testFBXProp{fbxI32s(polyIdx, compress)}),
				fbxNodeDef("LayerElementNormal", []testFBXProp{fbxI32(0)},
					fbxNodeDef("MappingInformationType", []testFBXProp{fbxStr("ByPolygonVertex")}),
					fbxNodeDef("ReferenceInformationType", []testFBXProp{fbxStr("Direct")}),
					fbxNodeDef("Normals", []testFBXProp{fbxF64s(normals, compress)}),
				),
				fbxNodeDef("LayerElementUV", []testFBXProp{fbxI32(0)},
					fbxNodeDef("MappingInformationType", []testFBXProp{fbxStr("ByPolygonVertex")}),
					fbxNodeDef("ReferenceInformationType", []testFBXProp{fbxStr("IndexToDirect")}),
					fbxNodeDef("UV", []testFBXProp{fbxF64s(uv0, compress)}),
					fbxNodeDef("UVIndex", []testFBXProp{fbxI32s(uv0Idx, compress)}),
				),
				fbxNodeDef("LayerElementUV", []testFBXProp{fbxI32(1)},
					fbxNodeDef("MappingInformationType", []testFBXProp{fbxStr("ByVertice")}),
					fbxNodeDef("ReferenceInformationType", []testFBXProp{fbxStr("Direct")}),
					fbxNodeDef("UV", []testFBXProp{fbxF64s(uv1, compress)}),
				),
				fbxNodeDef("LayerElementColor", []testFBXProp{fbxI32(0)},
					fbxNodeDef("MappingInformationType", []testFBXProp{fbxStr("AllSame")}),
					fbxNodeDef("ReferenceInformationType", []testFBXProp{fbxStr("Direct")}),
					fbxNodeDef("Colors", []testFBXProp{fbxF64s(colors, compress)}),
				),
				fbxNodeDef("LayerElementMaterial", []testFBXProp{fbxI32(0)},
					fbxNodeDef("MappingInformationType", []testFBXProp{fbxStr("ByPolygon")}),
					fbxNodeDef("ReferenceInformationType", []testFBXProp{fbxStr("IndexToDirect")}),
					fbxNodeDef("Materials", []testFBXProp{fbxI32s([]int32{0, 1}, compress)}),
				),
			),
			// Material 0: embedded PNG diffuse + normal + PBR params
			fbxNodeDef("Material", []testFBXProp{fbxI64(300), fbxStr("BrickMat\x00\x01Material"), fbxStr("")},
				fbxNodeDef("Properties70", nil,
					fbxP70("DiffuseColor", "Color", "", "A", fbxF64(0.8), fbxF64(0.4), fbxF64(0.2)),
					fbxP70("EmissiveColor", "Color", "", "A", fbxF64(0.1), fbxF64(0.2), fbxF64(0.3)),
					fbxP70("Metallic", "Number", "", "A", fbxF64(0.25)),
					fbxP70("Roughness", "Number", "", "A", fbxF64(0.6)),
					fbxP70("BumpFactor", "Number", "", "A", fbxF64(0.5)),
				),
			),
			// Material 1: external WebP diffuse + packed roughness/metallic PNGs + BLEND transparency
			fbxNodeDef("Material", []testFBXProp{fbxI64(301), fbxStr("GlassMat\x00\x01Material"), fbxStr("")},
				fbxNodeDef("Properties70", nil,
					fbxP70("DiffuseColor", "Color", "", "A", fbxF64(1.0), fbxF64(1.0), fbxF64(1.0)),
					fbxP70("TransparencyFactor", "Number", "", "A", fbxF64(0.4)),
					fbxP70("ShininessExponent", "Number", "", "A", fbxF64(30.0)),
				),
			),
			// Embedded Texture & Video for Material 0
			fbxNodeDef("Texture", []testFBXProp{fbxI64(400), fbxStr("BrickTex\x00\x01Texture"), fbxStr("")},
				fbxNodeDef("Properties70", nil,
					fbxP70("WrapModeU", "enum", "", "", fbxI32(0)),
					fbxP70("WrapModeV", "enum", "", "", fbxI32(1)),
					fbxP70("Scaling", "Vector", "", "A", fbxF64(2.0), fbxF64(3.0), fbxF64(1.0)),
					fbxP70("Translation", "Vector", "", "A", fbxF64(0.1), fbxF64(0.2), fbxF64(0.0)),
				),
			),
			fbxNodeDef("Video", []testFBXProp{fbxI64(500), fbxStr("BrickVid\x00\x01Video"), fbxStr("Clip")},
				fbxNodeDef("Content", []testFBXProp{fbxRaw(embeddedPNG)}),
			),
			// External WebP Texture for Material 1
			fbxNodeDef("Texture", []testFBXProp{fbxI64(401), fbxStr("GlassWebP\x00\x01Texture"), fbxStr("")},
				fbxNodeDef("RelativeFilename", []testFBXProp{fbxStr("textures/albedo.webp")}),
			),
			fbxNodeDef("Texture", []testFBXProp{fbxI64(402), fbxStr("GlassRough\x00\x01Texture"), fbxStr("")},
				fbxNodeDef("RelativeFilename", []testFBXProp{fbxStr("textures/rough.png")}),
			),
			fbxNodeDef("Texture", []testFBXProp{fbxI64(403), fbxStr("GlassMetal\x00\x01Texture"), fbxStr("")},
				fbxNodeDef("RelativeFilename", []testFBXProp{fbxStr("textures/metal.png")}),
			),
		),
		fbxNodeDef("Connections", nil,
			fbxOO(100, 0),
			fbxOO(200, 100),
			fbxOO(300, 100),
			fbxOO(301, 100),
			fbxOO(500, 400),
			fbxOP(400, 300, "DiffuseColor"),
			fbxOP(400, 300, "NormalMap"),
			fbxOP(401, 301, "DiffuseColor"),
			fbxOP(402, 301, "Roughness"),
			fbxOP(403, 301, "Metallic"),
		),
	)
}

func TestLoadFBX_BinaryV7400AndV7500_MultiMaterialQuadNGon(t *testing.T) {
	brickCol := color.NRGBA{R: 200, G: 80, B: 40, A: 255}
	embeddedPNG := makeTestPNG(2, 2, brickCol)
	webpCol := color.NRGBA{R: 30, G: 180, B: 220, A: 255}
	extWebP := encodeSolidWebP(webpCol)
	roughPNG := makeTestPNG(2, 2, color.NRGBA{R: 120, G: 120, B: 120, A: 255})
	metalPNG := makeTestPNG(2, 2, color.NRGBA{R: 210, G: 210, B: 210, A: 255})

	for _, tc := range []struct {
		name     string
		version  uint32
		compress bool
	}{
		{"v7400_raw", 7400, false},
		{"v7400_zlib", 7400, true},
		{"v7500_64bit_zlib", 7500, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fbxBytes := buildMultiMaterialBinaryFBX(tc.version, tc.compress, embeddedPNG)

			fsys := fstest.MapFS{
				"models/scene.FBX":            {Data: fbxBytes},
				"models/textures/albedo.webp": {Data: extWebP},
				"models/textures/rough.png":   {Data: roughPNG},
				"models/textures/metal.png":   {Data: metalPNG},
			}

			// Test LoadModelFS (case-insensitive .FBX).
			doc, err := gltf.LoadModelFS(fsys, "models/scene.FBX")
			if err != nil {
				t.Fatalf("LoadModelFS: %v", err)
			}
			if len(doc.Meshes) != 1 {
				t.Fatalf("meshes = %d, want 1", len(doc.Meshes))
			}
			mesh := doc.Meshes[0]
			if len(mesh.Primitives) != 2 {
				t.Fatalf("primitives = %d, want 2 (one per material)", len(mesh.Primitives))
			}

			// Primitive 0: quad -> 2 triangles (6 indices), scaled cm->m [0..1]x[0..1].
			p0 := mesh.Primitives[0]
			if len(p0.Indices) != 6 {
				t.Fatalf("prim 0 indices = %d, want 6", len(p0.Indices))
			}
			if !approxVec3(p0.Bounds.Min, math3d.Vec3{X: 0, Y: 0, Z: 0}, 1e-5) ||
				!approxVec3(p0.Bounds.Max, math3d.Vec3{X: 1, Y: 1, Z: 0}, 1e-5) {
				t.Fatalf("prim 0 bounds = %+v, want [0,0,0]..[1,1,0]", p0.Bounds)
			}
			if len(p0.TexCoords0) != len(p0.Positions) || len(p0.TexCoords1) != len(p0.Positions) {
				t.Fatalf("expected both TEXCOORD_0 and TEXCOORD_1")
			}
			// Check V-flip on control point 0 (0,0,0): FBX UV0=(0,0) -> glTF (0,1), FBX UV1=(0,0.2) -> glTF (0,0.8).
			// And control point 3 (0,1,0): FBX UV0=(0,1) -> glTF (0,0), FBX UV1=(0,0.8) -> glTF (0,0.2).
			foundCP0, foundCP3 := false, false
			for i, pos := range p0.Positions {
				if approxVec3(pos, math3d.Vec3{X: 0, Y: 0, Z: 0}, 1e-5) {
					foundCP0 = true
					if !approxF32(p0.TexCoords0[i].X, 0, 1e-5) || !approxF32(p0.TexCoords0[i].Y, 1, 1e-5) {
						t.Fatalf("cp0 UV0 = %+v, want (0, 1)", p0.TexCoords0[i])
					}
					if !approxF32(p0.TexCoords1[i].Y, 0.8, 1e-5) {
						t.Fatalf("cp0 UV1 = %+v, want Y=0.8", p0.TexCoords1[i])
					}
				}
				if approxVec3(pos, math3d.Vec3{X: 0, Y: 1, Z: 0}, 1e-5) {
					foundCP3 = true
					if !approxF32(p0.TexCoords0[i].X, 0, 1e-5) || !approxF32(p0.TexCoords0[i].Y, 0, 1e-5) {
						t.Fatalf("cp3 UV0 = %+v, want (0, 0)", p0.TexCoords0[i])
					}
					if !approxF32(p0.TexCoords1[i].Y, 0.2, 1e-5) {
						t.Fatalf("cp3 UV1 = %+v, want Y=0.2", p0.TexCoords1[i])
					}
				}
			}
			if !foundCP0 || !foundCP3 {
				t.Fatalf("missing expected quad vertices (cp0=%v, cp3=%v)", foundCP0, foundCP3)
			}
			if len(p0.Colors0) != len(p0.Positions) || !approxF32(p0.Colors0[0].Y, 0.5, 1e-5) {
				t.Fatalf("Colors0 = %+v, want (1, 0.5, 0.25, 1)", p0.Colors0)
			}

			// Primitive 1: concave pentagon -> 3 triangles (9 indices), positive total area.
			p1 := mesh.Primitives[1]
			if len(p1.Indices) != 9 {
				t.Fatalf("prim 1 indices = %d, want 9 (pentagon -> 3 tris)", len(p1.Indices))
			}
			// Verify concave pentagon area = rect(2x2=4) - triangle notch(base=2, height=0.8 -> 0.8) = 3.2 m^2.
			var areaSum float64
			for i := 0; i < len(p1.Indices); i += 3 {
				a := p1.Positions[p1.Indices[i]]
				b := p1.Positions[p1.Indices[i+1]]
				c := p1.Positions[p1.Indices[i+2]]
				cr := b.Sub(a).Cross(c.Sub(a))
				if !(cr.Z >= 0) {
					t.Fatalf("concave pentagon triangle %d has flipped winding (cross.Z=%v)", i/3, cr.Z)
				}
				areaSum += float64(cr.Len()) * 0.5
			}
			if !(math.Abs(areaSum-3.2) <= 1e-4) {
				t.Fatalf("concave pentagon area = %v, want 3.2", areaSum)
			}

			// Material 0: embedded PNG + KHR_texture_transform + normal scale 0.5.
			mat0 := doc.Materials[p0.Material]
			if mat0.Name != "BrickMat" || !approxF32(mat0.MetallicFactor, 0.25, 1e-5) || !approxF32(mat0.RoughnessFactor, 0.6, 1e-5) {
				t.Fatalf("mat0 = %+v", mat0)
			}
			if mat0.BaseColorTexture == nil || mat0.BaseColorTexture.Transform == nil {
				t.Fatalf("expected BaseColorTexture with KHR_texture_transform")
			}
			if !approxF32(mat0.BaseColorTexture.Transform.Scale[0], 2, 1e-5) ||
				!approxF32(mat0.BaseColorTexture.Transform.Scale[1], 3, 1e-5) ||
				!approxF32(mat0.BaseColorTexture.Transform.Offset[1], 1-3-0.2, 1e-5) {
				t.Fatalf("mat0 UV transform = %+v", mat0.BaseColorTexture.Transform)
			}
			if mat0.NormalTexture == nil || !approxF32(mat0.NormalTexture.Scale, 0.5, 1e-5) {
				t.Fatalf("mat0 normalTexture = %+v, want scale 0.5", mat0.NormalTexture)
			}
			img0, err := doc.DecodeImage(doc.Textures[mat0.BaseColorTexture.TextureIndex].ImageIndex())
			if err != nil {
				t.Fatalf("DecodeImage(embedded PNG): %v", err)
			}
			if got := color.NRGBAModel.Convert(img0.At(0, 0)).(color.NRGBA); got != brickCol {
				t.Fatalf("embedded PNG pixel = %+v, want %+v", got, brickCol)
			}

			// Material 1: external WebP (EXT_texture_webp) + packed metallicRoughness + BLEND alpha 0.6.
			mat1 := doc.Materials[p1.Material]
			if mat1.AlphaMode != gltf.AlphaBlend || !approxF32(mat1.BaseColorFactor.W, 0.6, 1e-5) {
				t.Fatalf("mat1 alpha = %+v / %v, want BLEND / 0.6", mat1.AlphaMode, mat1.BaseColorFactor.W)
			}
			tex1 := doc.Textures[mat1.BaseColorTexture.TextureIndex]
			if tex1.WebPSource < 0 {
				t.Fatalf("expected EXT_texture_webp WebPSource on mat1, got %+v", tex1)
			}
			img1, err := doc.DecodeImage(tex1.ImageIndex())
			if err != nil {
				t.Fatalf("DecodeImage(external WebP): %v", err)
			}
			if got := color.NRGBAModel.Convert(img1.At(0, 0)).(color.NRGBA); got != webpCol {
				t.Fatalf("WebP pixel = %+v, want %+v", got, webpCol)
			}
			if mat1.MetallicRoughnessTexture == nil {
				t.Fatalf("expected packed metallicRoughnessTexture on mat1")
			}
			mrImg, err := doc.DecodeImage(doc.Textures[mat1.MetallicRoughnessTexture.TextureIndex].ImageIndex())
			if err != nil {
				t.Fatalf("DecodeImage(packed MR): %v", err)
			}
			mrPx := color.NRGBAModel.Convert(mrImg.At(0, 0)).(color.NRGBA)
			if mrPx.G != 120 || mrPx.B != 210 {
				t.Fatalf("packed MR pixel = %+v, want G=120 B=210", mrPx)
			}

			// Also verify LoadFBX (io.Reader) works when only embedded media is available.
			if _, err := gltf.LoadFBX(bytes.NewReader(fbxBytes)); err != nil {
				t.Fatalf("LoadFBX(io.Reader): %v", err)
			}
		})
	}
}

// --- 2. ASCII FBX, Coordinate System (Z-up & Left-Handed), Units, Pivots, Geometric Transforms, RotationOrder ---

func TestLoadFBX_ASCII_CoordinateSystemPivotsAndGeom(t *testing.T) {
	// Blender-style Z-up FBX (Up=+Z, Front=-Y, Coord=+X), UnitScaleFactor=100 (meters).
	// Mesh has GeometricTranslation=(0, 0, 1) (shifts +1 in Z-up -> +1 in glTF +Y!).
	// Node has PreRotation=(0, 0, 90) and Lcl Translation=(2, 0, 3) -> glTF (2, 3, 0).
	ascii := `; FBX 7.4.0 project file
; Comment line with quotes "ignored"
FBXHeaderExtension:  {
	FBXHeaderVersion: 1003
	FBXVersion: 7400
}
GlobalSettings:  {
	Version: 1000
	Properties70:  {
		P: "UpAxis", "int", "Integer", "",2
		P: "UpAxisSign", "int", "Integer", "",1
		P: "FrontAxis", "int", "Integer", "",1
		P: "FrontAxisSign", "int", "Integer", "",-1
		P: "CoordAxis", "int", "Integer", "",0
		P: "CoordAxisSign", "int", "Integer", "",1
		P: "UnitScaleFactor", "double", "Number", "",100.0
	}
}
Objects:  {
	Geometry: 1001, "Geometry::Tri", "Mesh" {
		Vertices: *9 {
			a: 0,0,0,
			   1,0,0,
			   0,0,2
		}
		PolygonVertexIndex: *3 {
			a: 0,1,-3
		}
		LayerElementNormal: 0 {
			MappingInformationType: "ByPolygonVertex"
			ReferenceInformationType: "Direct"
			Normals: *9 {
				a: 0,-1,0, 0,-1,0, 0,-1,0
			}
		}
	}
	Model: 2001, "Model::Prop", "Mesh" {
		Shading: T
		Properties70:  {
			P: "Lcl Translation", "Lcl Translation", "", "A",2,0,3
			P: "PreRotation", "Vector3D", "Vector", "",0,0,90
			P: "GeometricTranslation", "Vector3D", "Vector", "",0,0,1
			P: "RotationOrder", "enum", "", "",3
		}
	}
}
Connections:  {
	C: "OO",2001,0
	C: "OO",1001,2001
}
`
	doc, err := gltf.LoadFBXBytes([]byte(ascii))
	if err != nil {
		t.Fatalf("LoadFBXBytes(ASCII): %v", err)
	}
	if len(doc.Nodes) != 1 || len(doc.Meshes) != 1 {
		t.Fatalf("nodes=%d meshes=%d, want 1, 1", len(doc.Nodes), len(doc.Meshes))
	}
	node := doc.Nodes[0]
	// Z-up (2, 0, 3) -> Y-up glTF (2, 3, 0).
	if !approxVec3(node.Translation, math3d.Vec3{X: 2, Y: 3, Z: 0}, 1e-5) {
		t.Fatalf("node.Translation = %+v, want (2, 3, 0)", node.Translation)
	}
	// PreRotation +90 around FBX +Z (= glTF +Y) -> +90 around glTF +Y.
	wantQ := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, float32(math.Pi/2))
	if !approxQuat(node.Rotation, wantQ, 1e-5) {
		t.Fatalf("node.Rotation = %+v, want %+v", node.Rotation, wantQ)
	}
	// Vertex (0, 0, 2) + GeoT(0, 0, 1) = (0, 0, 3) in Z-up -> (0, 3, 0) in glTF Y-up.
	prim := doc.Meshes[0].Primitives[0]
	if !approxVec3(prim.Positions[2], math3d.Vec3{X: 0, Y: 3, Z: 0}, 1e-5) {
		t.Fatalf("Positions[2] = %+v, want (0, 3, 0)", prim.Positions[2])
	}
	// Normal (0, -1, 0) in Z-up -> (0, 0, +1) in glTF Y-up.
	if !approxVec3(prim.Normals[0], math3d.Vec3{X: 0, Y: 0, Z: 1}, 1e-5) {
		t.Fatalf("Normals[0] = %+v, want (0, 0, 1)", prim.Normals[0])
	}

	// Test RotationPivot: rotating 90 deg around Z with pivot (1, 0, 0) maps origin (0,0,0) -> (1, -1, 0).
	pivotASCII := `GlobalSettings: {
		Properties70: { P: "UnitScaleFactor", "double", "Number", "",100.0 }
	}
	Objects: {
		Model: 1, "Model::Pivoted", "Null" {
			Properties70: {
				P: "RotationPivot", "Vector3D", "Vector", "",1,0,0
				P: "Lcl Rotation", "Lcl Rotation", "", "A",0,0,90
			}
		}
	}
	Connections: { C: "OO",1,0 }`
	pdoc, err := gltf.LoadFBXBytes([]byte(pivotASCII))
	if err != nil {
		t.Fatalf("LoadFBXBytes(pivot): %v", err)
	}
	gotPos := pdoc.Nodes[0].WorldMatrix.TransformPoint(math3d.Vec3Zero())
	// T(1,0,0) * Rz(90) * T(-1,0,0) * (0,0,0) = (1,0,0) + (0,-1,0) = (1,-1,0).
	if !approxVec3(gotPos, math3d.Vec3{X: 1, Y: -1, Z: 0}, 1e-5) {
		t.Fatalf("pivoted origin = %+v, want (1, -1, 0)", gotPos)
	}

	// Test left-handed coordinate system (CoordAxisSign = -1) flips winding to preserve outward CCW normal.
	lhASCII := `GlobalSettings: {
		Properties70: {
			P: "UpAxis", "int", "Integer", "",1
			P: "UpAxisSign", "int", "Integer", "",1
			P: "FrontAxis", "int", "Integer", "",2
			P: "FrontAxisSign", "int", "Integer", "",1
			P: "CoordAxis", "int", "Integer", "",0
			P: "CoordAxisSign", "int", "Integer", "",-1
			P: "UnitScaleFactor", "double", "Number", "",100.0
		}
	}
	Objects: {
		Geometry: 10, "Geometry::LH", "Mesh" {
			Vertices: *9 { a: 0,0,0, 1,0,0, 0,1,0 }
			PolygonVertexIndex: *3 { a: 0,1,-3 }
		}
		Model: 11, "Model::LH", "Mesh" {}
	}
	Connections: { C: "OO",11,0  C: "OO",10,11 }`
	lhDoc, err := gltf.LoadFBXBytes([]byte(lhASCII))
	if err != nil {
		t.Fatalf("LoadFBXBytes(LH): %v", err)
	}
	lhPrim := lhDoc.Meshes[0].Primitives[0]
	a := lhPrim.Positions[lhPrim.Indices[0]]
	b := lhPrim.Positions[lhPrim.Indices[1]]
	c := lhPrim.Positions[lhPrim.Indices[2]]
	// Original (+X,+Y) -> reflected (-X,+Y); flipping winding keeps cross product along +Z.
	if cr := b.Sub(a).Cross(c.Sub(a)); !(cr.Z > 0) {
		t.Fatalf("left-handed triangle cross = %+v, want +Z after winding flip", cr)
	}
}

// --- 3. LayerElementSmoothing: Smooth vs Hard-Edge Split vs Flat Normals ---

func TestLoadFBX_SmoothingGroupsAndFlatNormals(t *testing.T) {
	// Three triangles sharing edge (0,1):
	// Tri 0 (xy plane, normal +Z) sg=1
	// Tri 1 (yz plane, normal +X) sg=1 -> smoothed with Tri 0 at shared verts 0,1 -> (1,0,1)/sqrt(2)
	// Tri 2 (xz plane, normal +Y) sg=2 -> hard split from sg=1 -> pure (0,1,0)
	ascii := `GlobalSettings: {
		Properties70: { P: "UnitScaleFactor", "double", "Number", "",100.0 }
	}
	Objects: {
		Geometry: 10, "Geometry::Smooth", "Mesh" {
			Vertices: *15 {
				a: 0,0,0, 0,1,0, -1,0,0, 0,0,-1, 1,0,1
			}
			PolygonVertexIndex: *9 {
				a: 0,1,-3, 0,3,-2, 0,4,-3
			}
			LayerElementSmoothing: 0 {
				MappingInformationType: "ByPolygon"
				ReferenceInformationType: "Direct"
				Smoothing: *3 { a: 1, 1, 2 }
			}
		}
		Model: 11, "Model::Smooth", "Mesh" {}
	}
	Connections: { C: "OO",11,0  C: "OO",10,11 }`
	doc, err := gltf.LoadFBXBytes([]byte(ascii))
	if err != nil {
		t.Fatalf("LoadFBXBytes(smoothing): %v", err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.Indices) != 9 {
		t.Fatalf("indices = %d, want 9", len(prim.Indices))
	}
	// Tri 0 and Tri 1 share vertex 0 with sg=1 -> same vertex index and blended normal.
	n0 := prim.Normals[prim.Indices[0]]
	n1 := prim.Normals[prim.Indices[3]]
	if !approxVec3(n0, n1, 1e-5) {
		t.Fatalf("sg=1 shared vertex normals differ: %+v vs %+v", n0, n1)
	}
	// Tri 2 has sg=2 -> distinct normal from sg=1 at vertex 0.
	n2 := prim.Normals[prim.Indices[6]]
	if approxVec3(n0, n2, 1e-2) {
		t.Fatalf("sg=2 vertex normal %+v should differ from sg=1 normal %+v", n2, n0)
	}
}

// --- 4. Skinned Mixamo-style Skeleton + Top-4 Weight Normalization + TRS Keyframe Animation ---

func buildSkinnedAnimatedBinaryFBX() []byte {
	const tickSec = int64(46186158000)
	// Mesh: 2 triangles forming a vertical strip y=[100..200] cm (glTF [1..2] m).
	verts := []float64{
		-10, 100, 0,
		10, 100, 0,
		10, 200, 0,
		-10, 200, 0,
	}
	polyIdx := []int32{0, 1, 2, ^int32(3)}

	// Joint bind world matrices (column-major / FBX row-vector):
	// Hips at (0, 100, 0) cm
	// Spine at (0, 150, 0) cm
	// Extra bones 2,3,4 at (0, 160, 0), (0, 170, 0), (0, 180, 0) to test 5->4 influence pruning.
	ident := []float64{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
	matT := func(x, y, z float64) []float64 {
		return []float64{
			1, 0, 0, 0,
			0, 1, 0, 0,
			0, 0, 1, 0,
			x, y, z, 1,
		}
	}

	return buildBinaryFBX(7400,
		fbxNodeDef("GlobalSettings", nil,
			fbxNodeDef("Properties70", nil,
				fbxP70("UnitScaleFactor", "double", "Number", "", fbxF64(1.0)),
			),
		),
		fbxNodeDef("Objects", nil,
			// Skeleton hierarchy: Hips(10) -> Spine(11) -> Bone2(12) -> Bone3(13) -> Bone4(14)
			fbxNodeDef("Model", []testFBXProp{fbxI64(10), fbxStr("Hips\x00\x01Model"), fbxStr("LimbNode")},
				fbxNodeDef("Properties70", nil,
					fbxP70("Lcl Translation", "Lcl Translation", "", "A", fbxF64(0), fbxF64(100), fbxF64(0)),
				),
			),
			fbxNodeDef("Model", []testFBXProp{fbxI64(11), fbxStr("Spine\x00\x01Model"), fbxStr("LimbNode")},
				fbxNodeDef("Properties70", nil,
					fbxP70("Lcl Translation", "Lcl Translation", "", "A", fbxF64(0), fbxF64(50), fbxF64(0)),
					fbxP70("PreRotation", "Vector3D", "Vector", "", fbxF64(0), fbxF64(0), fbxF64(30)),
				),
			),
			fbxNodeDef("Model", []testFBXProp{fbxI64(12), fbxStr("Bone2\x00\x01Model"), fbxStr("LimbNode")},
				fbxNodeDef("Properties70", nil,
					fbxP70("Lcl Translation", "Lcl Translation", "", "A", fbxF64(0), fbxF64(10), fbxF64(0)),
				),
			),
			fbxNodeDef("Model", []testFBXProp{fbxI64(13), fbxStr("Bone3\x00\x01Model"), fbxStr("LimbNode")},
				fbxNodeDef("Properties70", nil,
					fbxP70("Lcl Translation", "Lcl Translation", "", "A", fbxF64(0), fbxF64(10), fbxF64(0)),
				),
			),
			fbxNodeDef("Model", []testFBXProp{fbxI64(14), fbxStr("Bone4\x00\x01Model"), fbxStr("LimbNode")},
				fbxNodeDef("Properties70", nil,
					fbxP70("Lcl Translation", "Lcl Translation", "", "A", fbxF64(0), fbxF64(10), fbxF64(0)),
				),
			),
			// Mesh
			fbxNodeDef("Model", []testFBXProp{fbxI64(20), fbxStr("HeroMesh\x00\x01Model"), fbxStr("Mesh")}),
			fbxNodeDef("Geometry", []testFBXProp{fbxI64(21), fbxStr("HeroGeom\x00\x01Geometry"), fbxStr("Mesh")},
				fbxNodeDef("Vertices", []testFBXProp{fbxF64s(verts, true)}),
				fbxNodeDef("PolygonVertexIndex", []testFBXProp{fbxI32s(polyIdx, true)}),
			),
			// Skin + 5 Clusters (vertex 2 gets 5 weights: 0.4, 0.3, 0.2, 0.1, 0.05 -> smallest 0.05 dropped, top 4 renormalized to 1.0)
			fbxNodeDef("Deformer", []testFBXProp{fbxI64(30), fbxStr("HeroSkin\x00\x01Deformer"), fbxStr("Skin")}),
			fbxNodeDef("Deformer", []testFBXProp{fbxI64(31), fbxStr("ClHips\x00\x01SubDeformer"), fbxStr("Cluster")},
				fbxNodeDef("Indexes", []testFBXProp{fbxI32s([]int32{0, 1, 2}, true)}),
				fbxNodeDef("Weights", []testFBXProp{fbxF64s([]float64{1.0, 1.0, 0.4}, true)}),
				fbxNodeDef("Transform", []testFBXProp{fbxF64s(ident, false)}),
				fbxNodeDef("TransformLink", []testFBXProp{fbxF64s(matT(0, 100, 0), false)}),
			),
			fbxNodeDef("Deformer", []testFBXProp{fbxI64(32), fbxStr("ClSpine\x00\x01SubDeformer"), fbxStr("Cluster")},
				fbxNodeDef("Indexes", []testFBXProp{fbxI32s([]int32{2}, true)}),
				fbxNodeDef("Weights", []testFBXProp{fbxF64s([]float64{0.3}, true)}),
				fbxNodeDef("Transform", []testFBXProp{fbxF64s(ident, false)}),
				fbxNodeDef("TransformLink", []testFBXProp{fbxF64s(matT(0, 150, 0), false)}),
			),
			fbxNodeDef("Deformer", []testFBXProp{fbxI64(33), fbxStr("ClB2\x00\x01SubDeformer"), fbxStr("Cluster")},
				fbxNodeDef("Indexes", []testFBXProp{fbxI32s([]int32{2}, true)}),
				fbxNodeDef("Weights", []testFBXProp{fbxF64s([]float64{0.2}, true)}),
				fbxNodeDef("Transform", []testFBXProp{fbxF64s(ident, false)}),
				fbxNodeDef("TransformLink", []testFBXProp{fbxF64s(matT(0, 160, 0), false)}),
			),
			fbxNodeDef("Deformer", []testFBXProp{fbxI64(34), fbxStr("ClB3\x00\x01SubDeformer"), fbxStr("Cluster")},
				fbxNodeDef("Indexes", []testFBXProp{fbxI32s([]int32{2}, true)}),
				fbxNodeDef("Weights", []testFBXProp{fbxF64s([]float64{0.1}, true)}),
				fbxNodeDef("Transform", []testFBXProp{fbxF64s(ident, false)}),
				fbxNodeDef("TransformLink", []testFBXProp{fbxF64s(matT(0, 170, 0), false)}),
			),
			fbxNodeDef("Deformer", []testFBXProp{fbxI64(35), fbxStr("ClB4\x00\x01SubDeformer"), fbxStr("Cluster")},
				fbxNodeDef("Indexes", []testFBXProp{fbxI32s([]int32{2}, true)}),
				fbxNodeDef("Weights", []testFBXProp{fbxF64s([]float64{0.05}, true)}),
				fbxNodeDef("Transform", []testFBXProp{fbxF64s(ident, false)}),
				fbxNodeDef("TransformLink", []testFBXProp{fbxF64s(matT(0, 180, 0), false)}),
			),
			// AnimationStack "Walk": Hips translates +100 cm on X, Spine rotates +60 deg Z (composed with PreRotation +30 deg Z -> +90 deg Z total!).
			fbxNodeDef("AnimationStack", []testFBXProp{fbxI64(40), fbxStr("Walk\x00\x01AnimStack"), fbxStr("")}),
			fbxNodeDef("AnimationLayer", []testFBXProp{fbxI64(41), fbxStr("BaseLayer\x00\x01AnimLayer"), fbxStr("")}),
			fbxNodeDef("AnimationCurveNode", []testFBXProp{fbxI64(42), fbxStr("T\x00\x01AnimCurveNode"), fbxStr("")},
				fbxNodeDef("Properties70", nil,
					fbxP70("d|X", "Number", "", "A", fbxF64(0)),
					fbxP70("d|Y", "Number", "", "A", fbxF64(100)),
					fbxP70("d|Z", "Number", "", "A", fbxF64(0)),
				),
			),
			fbxNodeDef("AnimationCurve", []testFBXProp{fbxI64(43), fbxStr("\x00\x01AnimCurve"), fbxStr("")},
				fbxNodeDef("KeyTime", []testFBXProp{fbxI64s([]int64{0, tickSec}, true)}),
				fbxNodeDef("KeyValueFloat", []testFBXProp{fbxF32s([]float32{0, 100}, true)}),
			),
			fbxNodeDef("AnimationCurveNode", []testFBXProp{fbxI64(44), fbxStr("R\x00\x01AnimCurveNode"), fbxStr("")},
				fbxNodeDef("Properties70", nil,
					fbxP70("d|X", "Number", "", "A", fbxF64(0)),
					fbxP70("d|Y", "Number", "", "A", fbxF64(0)),
					fbxP70("d|Z", "Number", "", "A", fbxF64(0)),
				),
			),
			fbxNodeDef("AnimationCurve", []testFBXProp{fbxI64(45), fbxStr("\x00\x01AnimCurve"), fbxStr("")},
				fbxNodeDef("KeyTime", []testFBXProp{fbxI64s([]int64{0, tickSec}, true)}),
				fbxNodeDef("KeyValueFloat", []testFBXProp{fbxF32s([]float32{0, 60}, true)}),
			),
		),
		fbxNodeDef("Connections", nil,
			fbxOO(10, 0),
			fbxOO(11, 10),
			fbxOO(12, 11),
			fbxOO(13, 12),
			fbxOO(14, 13),
			fbxOO(20, 0),
			fbxOO(21, 20),
			fbxOO(30, 21),
			fbxOO(31, 30), fbxOO(10, 31),
			fbxOO(32, 30), fbxOO(11, 32),
			fbxOO(33, 30), fbxOO(12, 33),
			fbxOO(34, 30), fbxOO(13, 34),
			fbxOO(35, 30), fbxOO(14, 35),
			fbxOO(41, 40),
			fbxOO(42, 41), fbxOP(42, 10, "Lcl Translation"), fbxOP(43, 42, "d|X"),
			fbxOO(44, 41), fbxOP(44, 11, "Lcl Rotation"), fbxOP(45, 44, "d|Z"),
		),
	)
}

func TestLoadFBX_SkinnedMixamoRigAndAnimation(t *testing.T) {
	doc, err := gltf.LoadFBXBytes(buildSkinnedAnimatedBinaryFBX())
	if err != nil {
		t.Fatalf("LoadFBXBytes(skinned): %v", err)
	}
	if len(doc.Skins) != 1 {
		t.Fatalf("skins = %d, want 1", len(doc.Skins))
	}
	skin := doc.Skins[0]
	if len(skin.Joints) != 5 {
		t.Fatalf("skin.Joints = %d, want 5", len(skin.Joints))
	}
	if skin.Skeleton != skin.Joints[0] {
		t.Fatalf("skin.Skeleton = %d, want Hips node %d", skin.Skeleton, skin.Joints[0])
	}
	// Check Hips bind world * IBM == Identity (Hips is at y=1.0 m, IBM translates by y=-1.0 m).
	hipsNode := doc.Nodes[skin.Joints[0]]
	prod := hipsNode.WorldMatrix.Mul(skin.InverseBindMatrices[0])
	if !prod.ApproxEqual(math3d.Mat4Identity(), 1e-4) {
		t.Fatalf("Hips WorldBind * IBM = %+v, want Identity", prod)
	}

	// Verify vertex 2 kept top 4 weights [0.4, 0.3, 0.2, 0.1] normalized to sum 1.0, and unskinned vertex 3 has [1,0,0,0].
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.Joints0) != len(prim.Positions) || len(prim.Weights0) != len(prim.Positions) {
		t.Fatalf("missing JOINTS_0 / WEIGHTS_0")
	}
	for i, w := range prim.Weights0 {
		sum := w.X + w.Y + w.Z + w.W
		if !approxF32(sum, 1.0, 1e-4) {
			t.Fatalf("vertex %d weights sum = %v, want 1.0", i, sum)
		}
	}
	// Find vertex at (0.1, 2.0, 0) (original vertex 2).
	foundV2 := false
	for i, p := range prim.Positions {
		if approxVec3(p, math3d.Vec3{X: 0.1, Y: 2.0, Z: 0}, 1e-4) {
			foundV2 = true
			if prim.Joints0[i] != [4]uint16{0, 1, 2, 3} {
				t.Fatalf("v2 joints = %v, want [0 1 2 3]", prim.Joints0[i])
			}
			w := prim.Weights0[i]
			if !approxF32(w.X, 0.4, 1e-4) || !approxF32(w.Y, 0.3, 1e-4) || !approxF32(w.Z, 0.2, 1e-4) || !approxF32(w.W, 0.1, 1e-4) {
				t.Fatalf("v2 weights = %+v, want (0.4, 0.3, 0.2, 0.1)", w)
			}
		}
	}
	if !foundV2 {
		t.Fatalf("vertex 2 not found in skinned primitive")
	}

	// Verify AnimationStack "Walk".
	if len(doc.Animations) != 1 || doc.Animations[0].Name != "Walk" {
		t.Fatalf("animations = %+v, want [Walk]", doc.Animations)
	}
	anim := &doc.Animations[0]
	if !approxF32(anim.Duration, 1.0, 1e-4) {
		t.Fatalf("anim.Duration = %v, want 1.0", anim.Duration)
	}

	// Apply at t=1.0s: Hips should be at (1.0, 1.0, 0) m; Spine rotation should be PreRotation(30)+Lcl(60) = +90 deg Z!
	anim.Apply(doc, 1.0)
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("ComputeWorldMatrices after Apply: %v", err)
	}
	if !approxVec3(doc.Nodes[skin.Joints[0]].Translation, math3d.Vec3{X: 1, Y: 1, Z: 0}, 1e-4) {
		t.Fatalf("Hips animated translation = %+v, want (1, 1, 0)", doc.Nodes[skin.Joints[0]].Translation)
	}
	wantSpineQ := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, float32(math.Pi/2))
	if !approxQuat(doc.Nodes[skin.Joints[1]].Rotation, wantSpineQ, 1e-4) {
		t.Fatalf("Spine animated rotation = %+v, want +90deg Z (%+v)", doc.Nodes[skin.Joints[1]].Rotation, wantSpineQ)
	}
}

// --- 5. BlendShape Morph Targets + DeformPercent (0..100 -> 0..1) Animation ---

func TestLoadFBX_MorphTargetsAndBlendShapeAnimation(t *testing.T) {
	ascii := `; FBX 7.4.0 project file
GlobalSettings: {
	Properties70: { P: "UnitScaleFactor", "double", "Number", "",1.0 }
}
Objects: {
	Model: 100, "Model::Face", "Mesh" {}
	Geometry: 200, "Geometry::FaceGeom", "Mesh" {
		Vertices: *9 { a: 0,0,0, 100,0,0, 0,100,0 }
		PolygonVertexIndex: *3 { a: 0,1,-3 }
		LayerElementNormal: 0 {
			MappingInformationType: "ByVertice"
			ReferenceInformationType: "Direct"
			Normals: *9 { a: 0,0,1, 0,0,1, 0,0,1 }
		}
	}
	Deformer: 300, "Deformer::FaceBS", "BlendShape" {}
	Deformer: 301, "SubDeformer::Smile", "BlendShapeChannel" {
		Properties70: { P: "DeformPercent", "Number", "", "A",25.0 }
	}
	Deformer: 302, "SubDeformer::Blink", "BlendShapeChannel" {
		Properties70: { P: "DeformPercent", "Number", "", "A",0.0 }
	}
	Geometry: 401, "Geometry::SmileShape", "Shape" {
		Indexes: *1 { a: 2 }
		Vertices: *3 { a: 0,50,0 }
		Normals: *3 { a: 0,0,0 }
	}
	Geometry: 402, "Geometry::BlinkShape", "Shape" {
		Indexes: *1 { a: 1 }
		Vertices: *3 { a: 0,-20,0 }
	}
	AnimationStack: 500, "AnimStack::Expr", "" {}
	AnimationLayer: 501, "AnimLayer::Base", "" {}
	AnimationCurveNode: 502, "AnimCurveNode::DeformPercent", "" {}
	AnimationCurve: 503, "AnimCurve::", "" {
		KeyTime: *3 { a: 0, 23093079000, 46186158000 }
		KeyValueFloat: *3 { a: 0.0, 100.0, 50.0 }
	}
}
Connections: {
	C: "OO",100,0
	C: "OO",200,100
	C: "OO",300,200
	C: "OO",301,300
	C: "OO",302,300
	C: "OO",401,301
	C: "OO",402,302
	C: "OO",501,500
	C: "OO",502,501
	C: "OP",502,301,"DeformPercent"
	C: "OP",503,502,"d|DeformPercent"
}
`
	doc, err := gltf.LoadFBXBytes([]byte(ascii))
	if err != nil {
		t.Fatalf("LoadFBXBytes(morph): %v", err)
	}
	mesh := doc.Meshes[0]
	if len(mesh.Weights) != 2 || !approxF32(mesh.Weights[0], 0.25, 1e-5) || !approxF32(mesh.Weights[1], 0, 1e-5) {
		t.Fatalf("mesh.Weights = %v, want [0.25, 0]", mesh.Weights)
	}
	names := mesh.TargetNames()
	if len(names) != 2 || names[0] != "Smile" || names[1] != "Blink" {
		t.Fatalf("mesh.TargetNames() = %v, want [Smile Blink]", names)
	}
	prim := mesh.Primitives[0]
	if len(prim.Targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(prim.Targets))
	}
	// Vertex 2 delta = (0, 50, 0) cm = (0, 0.5, 0) m.
	if !approxVec3(prim.Targets[0].Positions[2], math3d.Vec3{X: 0, Y: 0.5, Z: 0}, 1e-5) {
		t.Fatalf("target 0 pos delta[2] = %+v, want (0, 0.5, 0)", prim.Targets[0].Positions[2])
	}

	if len(doc.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(doc.Animations))
	}
	weights, ok := gltf.SampleMorphWeights(doc.Animations[0], 0, 0.5, nil)
	if !ok || len(weights) != 2 || !approxF32(weights[0], 1.0, 1e-4) || !approxF32(weights[1], 0.0, 1e-4) {
		t.Fatalf("SampleMorphWeights(0.5) = %v (ok=%v), want [1.0, 0.0]", weights, ok)
	}
	var res gltf.MorphResult
	gltf.ApplyMorphWeights(prim, weights, &res)
	// Base vertex 2 is (0, 1.0, 0) m + 1.0 * (0, 0.5, 0) = (0, 1.5, 0) m.
	if !approxVec3(res.Positions[2], math3d.Vec3{X: 0, Y: 1.5, Z: 0}, 1e-4) {
		t.Fatalf("morphed Positions[2] = %+v, want (0, 1.5, 0)", res.Positions[2])
	}
}

// --- 6. Security, Malformed Inputs, Zip-Bombs, Cycles, NaN/Inf, Path Traversal ---

func TestLoadFBX_SecurityAndMalformedInputs(t *testing.T) {
	// Helper for zip-bomb: compress 1 MiB of zeros into tiny zlib stream, then claim arrayLen=1 (8 bytes).
	var bombBuf bytes.Buffer
	zw := zlib.NewWriter(&bombBuf)
	_, _ = zw.Write(make([]byte, 1<<20))
	_ = zw.Close()
	bombPayload := bombBuf.Bytes()

	buildZipBombMismatch := func() []byte {
		// Hand-craft binary FBX with a 'd' array declaring 1 element (8 bytes) whose zlib stream expands to 1 MiB.
		var prop []byte
		prop = append(prop, 'd')
		prop = binary.LittleEndian.AppendUint32(prop, 1) // arrayLen = 1 (expected 8 bytes)
		prop = binary.LittleEndian.AppendUint32(prop, 1) // encoding = zlib
		prop = binary.LittleEndian.AppendUint32(prop, uint32(len(bombPayload)))
		prop = append(prop, bombPayload...)

		var out []byte
		out = append(out, "Kaydara FBX Binary  \x00"...)
		out = append(out, 0x1A, 0x00)
		out = binary.LittleEndian.AppendUint32(out, 7400)
		name := "Vertices"
		endOff := uint32(len(out) + 12 + 1 + len(name) + len(prop))
		out = binary.LittleEndian.AppendUint32(out, endOff)
		out = binary.LittleEndian.AppendUint32(out, 1)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(prop)))
		out = append(out, byte(len(name)))
		out = append(out, name...)
		out = append(out, prop...)
		out = append(out, make([]byte, 13)...)
		return out
	}

	buildHugeDeclaredArray := func() []byte {
		var prop []byte
		prop = append(prop, 'd')
		prop = binary.LittleEndian.AppendUint32(prop, 50_000_000) // > maxFBXArrayElements & budget
		prop = binary.LittleEndian.AppendUint32(prop, 1)
		prop = binary.LittleEndian.AppendUint32(prop, uint32(len(bombPayload)))
		prop = append(prop, bombPayload...)

		var out []byte
		out = append(out, "Kaydara FBX Binary  \x00"...)
		out = append(out, 0x1A, 0x00)
		out = binary.LittleEndian.AppendUint32(out, 7400)
		name := "Vertices"
		endOff := uint32(len(out) + 12 + 1 + len(name) + len(prop))
		out = binary.LittleEndian.AppendUint32(out, endOff)
		out = binary.LittleEndian.AppendUint32(out, 1)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(prop)))
		out = append(out, byte(len(name)))
		out = append(out, name...)
		out = append(out, prop...)
		out = append(out, make([]byte, 13)...)
		return out
	}

	buildBackwardOffset := func() []byte {
		var out []byte
		out = append(out, "Kaydara FBX Binary  \x00"...)
		out = append(out, 0x1A, 0x00)
		out = binary.LittleEndian.AppendUint32(out, 7400)
		out = binary.LittleEndian.AppendUint32(out, 10) // backward endOffset < current pos
		out = binary.LittleEndian.AppendUint32(out, 0)
		out = binary.LittleEndian.AppendUint32(out, 0)
		out = append(out, 1, 'X')
		out = append(out, make([]byte, 13)...)
		return out
	}

	buildDeepBinary := func(depth int) []byte {
		cur := fbxNodeDef("Leaf", nil)
		for range depth {
			cur = fbxNodeDef("N", nil, cur)
		}
		return buildBinaryFBX(7400, cur)
	}

	buildDeepASCII := func(depth int) []byte {
		var sb strings.Builder
		sb.WriteString("Objects: {\n")
		for range depth {
			sb.WriteString("N: {\n")
		}
		for range depth {
			sb.WriteString("}\n")
		}
		sb.WriteString("}\n")
		return []byte(sb.String())
	}

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"truncated_magic", []byte("Kaydara FBX")},
		{"truncated_header", []byte("Kaydara FBX Binary  \x00\x1a\x00")},
		{"bad_header_bytes", []byte("Kaydara FBX Binary  \x00\x00\x00\xe8\x1c\x00\x00")},
		{"unsupported_version_low", buildBinaryFBX(7000)},
		{"unsupported_version_high", buildBinaryFBX(7800)},
		{"truncated_binary_no_sentinel", []byte("Kaydara FBX Binary  \x00\x1a\x00\xe8\x1c\x00\x00")},
		{"corrupt_backward_offset", buildBackwardOffset()},
		{"deep_binary_nesting", buildDeepBinary(80)},
		{"deep_ascii_nesting", buildDeepASCII(80)},
		{"zip_bomb_amplification", buildZipBombMismatch()},
		{"zip_bomb_huge_declared_count", buildHugeDeclaredArray()},
		{"non_fbx_text", []byte("hello: world\n")},
		{"ascii_unterminated_brace", []byte("Objects: {\nModel: 1, \"A\", \"Null\" {\n")},
		{"ascii_unterminated_string", []byte("Objects: { Model: 1, \"unterminated }")},
		{"ascii_mismatched_array_len", []byte("Objects: { Geometry: 1, \"G\", \"Mesh\" { Vertices: *6 { a: 0,0,0 } } }")},
		{"ascii_nan_vertex", []byte("Objects: { Model: 1, \"M\", \"Mesh\" {} Geometry: 2, \"G\", \"Mesh\" { Vertices: *3 { a: NaN,0,0 } PolygonVertexIndex: *3 { a: 0,0,-1 } } } Connections: { C: \"OO\",1,0 C: \"OO\",2,1 }")},
		{"binary_nan_vertex", buildBinaryFBX(7400,
			fbxNodeDef("Objects", nil,
				fbxNodeDef("Model", []testFBXProp{fbxI64(1), fbxStr("M"), fbxStr("Mesh")}),
				fbxNodeDef("Geometry", []testFBXProp{fbxI64(2), fbxStr("G"), fbxStr("Mesh")},
					fbxNodeDef("Vertices", []testFBXProp{fbxF64s([]float64{math.NaN(), 0, 0, 1, 0, 0, 0, 1, 0}, false)}),
					fbxNodeDef("PolygonVertexIndex", []testFBXProp{fbxI32s([]int32{0, 1, ^int32(2)}, false)}),
				),
			),
			fbxNodeDef("Connections", nil, fbxOO(1, 0), fbxOO(2, 1)),
		)},
		{"binary_inf_anim_value", buildBinaryFBX(7400,
			fbxNodeDef("Objects", nil,
				fbxNodeDef("Model", []testFBXProp{fbxI64(1), fbxStr("M"), fbxStr("Null")}),
				fbxNodeDef("AnimationStack", []testFBXProp{fbxI64(2), fbxStr("S"), fbxStr("")}),
				fbxNodeDef("AnimationLayer", []testFBXProp{fbxI64(3), fbxStr("L"), fbxStr("")}),
				fbxNodeDef("AnimationCurveNode", []testFBXProp{fbxI64(4), fbxStr("T"), fbxStr("")}),
				fbxNodeDef("AnimationCurve", []testFBXProp{fbxI64(5), fbxStr(""), fbxStr("")},
					fbxNodeDef("KeyTime", []testFBXProp{fbxI64s([]int64{0}, false)}),
					fbxNodeDef("KeyValueFloat", []testFBXProp{fbxF32s([]float32{float32(math.Inf(1))}, false)}),
				),
			),
			fbxNodeDef("Connections", nil, fbxOO(1, 0), fbxOO(3, 2), fbxOO(4, 3), fbxOP(4, 1, "Lcl Translation"), fbxOP(5, 4, "d|X")),
		)},
		{"cyclic_model_oo", []byte(`Objects: {
			Model: 1, "A", "Null" {}
			Model: 2, "B", "Null" {}
		}
		Connections: {
			C: "OO",1,2
			C: "OO",2,1
		}`)},
		{"cyclic_deformer_oo", []byte(`Objects: {
			Model: 1, "M", "Mesh" {}
			Geometry: 2, "G", "Mesh" {
				Vertices: *9 { a: 0,0,0, 1,0,0, 0,1,0 }
				PolygonVertexIndex: *3 { a: 0,1,-3 }
			}
			Deformer: 3, "S", "Skin" {}
			Deformer: 4, "C", "Cluster" {}
		}
		Connections: {
			C: "OO",1,0
			C: "OO",2,1
			C: "OO",3,2
			C: "OO",4,3
			C: "OO",3,4
		}`)},
		{"self_loop_oo", []byte(`Objects: { Model: 1, "A", "Null" {} } Connections: { C: "OO",1,1 }`)},
		{"non_orthogonal_axes", []byte(`GlobalSettings: {
			Properties70: {
				P: "UpAxis", "int", "Integer", "",1
				P: "FrontAxis", "int", "Integer", "",1
				P: "CoordAxis", "int", "Integer", "",0
			}
		}
		Objects: { Model: 1, "A", "Null" {} }
		Connections: { C: "OO",1,0 }`)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := gltf.LoadFBXBytes(tc.data); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	// Path traversal on external texture filenames must be rejected in both LoadFBXFS and LoadFBXBytes.
	for _, badPath := range []string{"../../secret.png", "/etc/passwd", `C:\windows\win.ini`} {
		traversalFBX := buildBinaryFBX(7400,
			fbxNodeDef("Objects", nil,
				fbxNodeDef("Model", []testFBXProp{fbxI64(1), fbxStr("M"), fbxStr("Mesh")}),
				fbxNodeDef("Geometry", []testFBXProp{fbxI64(2), fbxStr("G"), fbxStr("Mesh")},
					fbxNodeDef("Vertices", []testFBXProp{fbxF64s([]float64{0, 0, 0, 1, 0, 0, 0, 1, 0}, false)}),
					fbxNodeDef("PolygonVertexIndex", []testFBXProp{fbxI32s([]int32{0, 1, ^int32(2)}, false)}),
				),
				fbxNodeDef("Material", []testFBXProp{fbxI64(3), fbxStr("Mat"), fbxStr("")}),
				fbxNodeDef("Texture", []testFBXProp{fbxI64(4), fbxStr("Tex"), fbxStr("")},
					fbxNodeDef("RelativeFilename", []testFBXProp{fbxStr(badPath)}),
				),
			),
			fbxNodeDef("Connections", nil, fbxOO(1, 0), fbxOO(2, 1), fbxOO(3, 1), fbxOP(4, 3, "DiffuseColor")),
		)
		fsys := fstest.MapFS{
			"sub/model.fbx": {Data: traversalFBX},
			"secret.png":    {Data: makeTestPNG(1, 1, color.NRGBA{A: 255})},
		}
		if _, err := gltf.LoadFBXFS(fsys, "sub/model.fbx"); err == nil {
			t.Fatalf("LoadFBXFS accepted traversal path %q", badPath)
		}
		if _, err := gltf.LoadFBXBytes(traversalFBX); err == nil {
			t.Fatalf("LoadFBXBytes accepted traversal path %q", badPath)
		}
	}

	// Nil reader / nil fs.FS.
	if _, err := gltf.LoadFBX(nil); err == nil {
		t.Fatal("LoadFBX(nil) succeeded, want error")
	}
	if _, err := gltf.LoadFBXFS(nil, "a.fbx"); err == nil {
		t.Fatal("LoadFBXFS(nil, ...) succeeded, want error")
	}
}

// --- 7. Regression Tests (Adversarial Review Fixes) ---

func TestLoadFBX_Regression_MorphNormalsUnitScaleAndZUp(t *testing.T) {
	// Default cm (UnitScaleFactor=1.0 -> meterScale=0.01) + Z-up (Up=+Z, Front=-Y, Coord=+X)
	// + uniform GeometricScaling=(2,2,2). Shape normal delta (0, 0, 0.5) in Z-up must map to
	// unit-scaled (0, 0.5, 0) in glTF Y-up (NOT 50.0 from 1/meterScale amplification!).
	ascii := `GlobalSettings: {
		Properties70: {
			P: "UpAxis", "int", "Integer", "",2
			P: "UpAxisSign", "int", "Integer", "",1
			P: "FrontAxis", "int", "Integer", "",1
			P: "FrontAxisSign", "int", "Integer", "",-1
			P: "CoordAxis", "int", "Integer", "",0
			P: "CoordAxisSign", "int", "Integer", "",1
			P: "UnitScaleFactor", "double", "Number", "",1.0
		}
	}
	Objects: {
		Model: 1, "Model::M", "Mesh" {
			Properties70: {
				P: "GeometricScaling", "Vector3D", "Vector", "",2,2,2
			}
		}
		Geometry: 2, "Geometry::G", "Mesh" {
			Vertices: *9 { a: 0,0,0, 100,0,0, 0,0,100 }
			PolygonVertexIndex: *3 { a: 0,1,-3 }
			LayerElementNormal: 0 {
				MappingInformationType: "ByVertice"
				ReferenceInformationType: "Direct"
				Normals: *9 { a: 0,-1,0, 0,-1,0, 0,-1,0 }
			}
		}
		Deformer: 3, "Deformer::BS", "BlendShape" {}
		Deformer: 4, "SubDeformer::Ch", "BlendShapeChannel" {}
		Geometry: 5, "Geometry::Sh", "Shape" {
			Indexes: *1 { a: 2 }
			Vertices: *3 { a: 0,0,50 }
			Normals: *3 { a: 0,0,0.5 }
		}
	}
	Connections: {
		C: "OO",1,0  C: "OO",2,1
		C: "OO",3,2  C: "OO",4,3  C: "OO",5,4
	}`
	doc, err := gltf.LoadFBXBytes([]byte(ascii))
	if err != nil {
		t.Fatalf("LoadFBXBytes(morph normal scale): %v", err)
	}
	prim := doc.Meshes[0].Primitives[0]
	// Base normal (0, -1, 0) in Z-up -> (0, 0, +1) in glTF.
	if !approxVec3(prim.Normals[2], math3d.Vec3{X: 0, Y: 0, Z: 1}, 1e-5) {
		t.Fatalf("base normal = %+v, want (0, 0, 1)", prim.Normals[2])
	}
	// Morph normal delta (0, 0, 0.5) in Z-up -> (0, 0.5, 0) in glTF (unit-scaled, NOT 50!).
	if !approxVec3(prim.Targets[0].Normals[2], math3d.Vec3{X: 0, Y: 0.5, Z: 0}, 1e-5) {
		t.Fatalf("morph normal delta = %+v, want (0, 0.5, 0)", prim.Targets[0].Normals[2])
	}
	// Morph position delta (0, 0, 50) cm * geomScale(2) * 0.01 = (0, 1.0, 0) m.
	if !approxVec3(prim.Targets[0].Positions[2], math3d.Vec3{X: 0, Y: 1.0, Z: 0}, 1e-5) {
		t.Fatalf("morph pos delta = %+v, want (0, 1, 0)", prim.Targets[0].Positions[2])
	}

	// Also verify singular GeometricScaling=(0,0,0) still rotates base normals via basis B.
	singular := strings.Replace(ascii, "2,2,2", "0,0,0", 1)
	sdoc, err := gltf.LoadFBXBytes([]byte(singular))
	if err != nil {
		t.Fatalf("LoadFBXBytes(singular geom scale): %v", err)
	}
	if !approxVec3(sdoc.Meshes[0].Primitives[0].Normals[0], math3d.Vec3{X: 0, Y: 0, Z: 1}, 1e-5) {
		t.Fatalf("singular geom normal = %+v, want (0, 0, 1)", sdoc.Meshes[0].Primitives[0].Normals[0])
	}
}

func TestLoadFBX_Regression_SharedGeomMorphDuplicateJointsAndUVSeam(t *testing.T) {
	// Two Model nodes (100, 101) share one Geometry (200) that has:
	// - 2 materials, UV seam splitting vertex 0 across triangles
	// - Skin with 2 Clusters targeting the SAME joint node (10) -> must deduplicate joint in Skin.Joints and sum weights!
	// - BlendShape with duplicate OO edge to BlendShapeChannel (401) -> must deduplicate target and animate BOTH Models!
	ascii := `GlobalSettings: {
		Properties70: { P: "UnitScaleFactor", "double", "Number", "",100.0 }
	}
	Objects: {
		Model: 10, "Model::JointA", "LimbNode" {}
		Model: 11, "Model::JointB", "LimbNode" {}
		Model: 100, "Model::MeshA", "Mesh" {}
		Model: 101, "Model::MeshB", "Mesh" {}
		Material: 50, "Material::M0", "" {}
		Material: 51, "Material::M1", "" {}
		Geometry: 200, "Geometry::Shared", "Mesh" {
			Vertices: *12 { a: 0,0,0, 1,0,0, 0,1,0, 1,1,0 }
			PolygonVertexIndex: *6 { a: 0,1,-3, 0,2,-4 }
			LayerElementUV: 0 {
				MappingInformationType: "ByPolygonVertex"
				ReferenceInformationType: "Direct"
				UV: *12 { a: 0,0, 1,0, 0,1,  0.5,0.5, 0,1, 1,1 }
			}
			LayerElementMaterial: 0 {
				MappingInformationType: "ByPolygon"
				ReferenceInformationType: "IndexToDirect"
				Materials: *2 { a: 0, 1 }
			}
		}
		Deformer: 300, "Deformer::Skin", "Skin" {}
		Deformer: 301, "SubDeformer::ClA1", "Cluster" {
			Indexes: *2 { a: 0, 0 }
			Weights: *2 { a: 0.2, 0.3 }
		}
		Deformer: 302, "SubDeformer::ClA2", "Cluster" {
			Indexes: *1 { a: 0 }
			Weights: *1 { a: 0.25 }
		}
		Deformer: 303, "SubDeformer::ClB", "Cluster" {
			Indexes: *1 { a: 0 }
			Weights: *1 { a: 0.25 }
		}
		Deformer: 400, "Deformer::BS", "BlendShape" {}
		Deformer: 401, "SubDeformer::Grow", "BlendShapeChannel" {}
		Geometry: 402, "Geometry::GrowShape", "Shape" {
			Indexes: *1 { a: 0 }
			Vertices: *3 { a: 0,0,1 }
		}
		AnimationStack: 500, "AnimStack::Pulse", "" {}
		AnimationLayer: 501, "AnimLayer::Base", "" {}
		AnimationCurveNode: 502, "AnimCurveNode::DeformPercent", "" {}
		AnimationCurve: 503, "AnimCurve::", "" {
			KeyTime: *2 { a: 0, 46186158000 }
			KeyValueFloat: *2 { a: 0.0, 100.0 }
		}
	}
	Connections: {
		C: "OO",10,0  C: "OO",11,10
		C: "OO",100,0  C: "OO",101,0
		C: "OO",200,100  C: "OO",200,101
		C: "OO",50,100  C: "OO",51,100
		C: "OO",50,101  C: "OO",51,101
		C: "OO",300,200
		C: "OO",301,300  C: "OO",10,301
		C: "OO",302,300  C: "OO",10,302
		C: "OO",303,300  C: "OO",11,303
		C: "OO",400,200
		C: "OO",401,400  C: "OO",401,400
		C: "OO",402,401
		C: "OO",501,500  C: "OO",502,501
		C: "OP",502,401,"DeformPercent"
		C: "OP",503,502,"d|DeformPercent"
	}`
	doc, err := gltf.LoadFBXBytes([]byte(ascii))
	if err != nil {
		t.Fatalf("LoadFBXBytes(shared): %v", err)
	}
	// JointA must appear only once in Skin.Joints (2 joints total: JointA, JointB).
	if len(doc.Skins) != 2 {
		t.Fatalf("skins = %d, want 2 (one per skinned mesh node)", len(doc.Skins))
	}
	if len(doc.Skins[0].Joints) != 2 {
		t.Fatalf("skin 0 joints = %d, want 2 (deduplicated JointA + JointB)", len(doc.Skins[0].Joints))
	}
	// Vertex 0 accumulated 0.2 + 0.3 + 0.25 = 0.75 on JointA and 0.25 on JointB across BOTH primitives!
	for pi, prim := range doc.Meshes[0].Primitives {
		if len(prim.Targets) != 1 {
			t.Fatalf("prim %d targets = %d, want 1 (deduplicated BlendShapeChannel)", pi, len(prim.Targets))
		}
		if !approxVec3(prim.Targets[0].Positions[0], math3d.Vec3{X: 0, Y: 0, Z: 1}, 1e-5) {
			t.Fatalf("prim %d target pos delta[0] = %+v, want (0,0,1)", pi, prim.Targets[0].Positions[0])
		}
		if prim.Joints0[0] != [4]uint16{0, 1, 0, 0} || !approxF32(prim.Weights0[0].X, 0.75, 1e-5) || !approxF32(prim.Weights0[0].Y, 0.25, 1e-5) {
			t.Fatalf("prim %d v0 skin = joints %v weights %+v, want [0 1 0 0] / (0.75, 0.25, 0, 0)", pi, prim.Joints0[0], prim.Weights0[0])
		}
	}
	// Both MeshA (node 2) and MeshB (node 3) must receive the animated morph weights channel!
	if len(doc.Animations) != 1 || len(doc.Animations[0].Channels) != 2 {
		t.Fatalf("animation channels = %d, want 2 (one for each Model sharing the Geometry)", len(doc.Animations[0].Channels))
	}
	for _, nodeIdx := range []int{2, 3} {
		w, ok := gltf.SampleMorphWeights(doc.Animations[0], nodeIdx, 1.0, nil)
		if !ok || len(w) != 1 || !approxF32(w[0], 1.0, 1e-5) {
			t.Fatalf("node %d morph weights at t=1 = %v (ok=%v), want [1.0]", nodeIdx, w, ok)
		}
	}
}

func TestLoadFBX_Regression_PivotedAnimatedZeroNegativeScaleAndStep(t *testing.T) {
	// Pivoted node animated with STEP (KeyAttrFlags=2) through zero scale (0,0,0) and negative scale (-1, 2, 1)
	// while rotated +90 deg Z around RotationPivot (1, 0, 0) and ScalingPivot (2, 0, 0).
	ascii := `GlobalSettings: {
		Properties70: { P: "UnitScaleFactor", "double", "Number", "",100.0 }
	}
	Objects: {
		Model: 1, "Model::Piv", "Null" {
			Properties70: {
				P: "RotationPivot", "Vector3D", "Vector", "",1,0,0
				P: "ScalingPivot", "Vector3D", "Vector", "",2,0,0
				P: "Lcl Rotation", "Lcl Rotation", "", "A",0,0,90
				P: "Lcl Scaling", "Lcl Scaling", "", "A",0,0,0
			}
		}
		AnimationStack: 10, "AnimStack::ScaleFlip", "" {}
		AnimationLayer: 11, "AnimLayer::Base", "" {}
		AnimationCurveNode: 12, "AnimCurveNode::S", "" {}
		AnimationCurve: 13, "AnimCurve::SX", "" {
			KeyTime: *2 { a: 0, 46186158000 }
			KeyValueFloat: *2 { a: 0.0, -1.0 }
			KeyAttrFlags: *2 { a: 2, 2 }
		}
		AnimationCurve: 14, "AnimCurve::SY", "" {
			KeyTime: *2 { a: 0, 46186158000 }
			KeyValueFloat: *2 { a: 0.0, 2.0 }
			KeyAttrFlags: *2 { a: 2, 2 }
		}
		AnimationCurve: 15, "AnimCurve::SZ", "" {
			KeyTime: *2 { a: 0, 46186158000 }
			KeyValueFloat: *2 { a: 0.0, 1.0 }
			KeyAttrFlags: *2 { a: 2, 2 }
		}
	}
	Connections: {
		C: "OO",1,0
		C: "OO",11,10  C: "OO",12,11
		C: "OP",12,1,"Lcl Scaling"
		C: "OP",13,12,"d|X"  C: "OP",14,12,"d|Y"  C: "OP",15,12,"d|Z"
	}`
	doc, err := gltf.LoadFBXBytes([]byte(ascii))
	if err != nil {
		t.Fatalf("LoadFBXBytes(pivoted zero/neg scale): %v", err)
	}
	wantQ := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, float32(math.Pi/2))
	// Static rest pose has zero scale, yet rotation MUST remain +90 deg Z!
	if !approxQuat(doc.Nodes[0].Rotation, wantQ, 1e-5) {
		t.Fatalf("static zero-scale pivoted rotation = %+v, want +90deg Z (%+v)", doc.Nodes[0].Rotation, wantQ)
	}
	if !approxVec3(doc.Nodes[0].Scale, math3d.Vec3Zero(), 1e-5) {
		t.Fatalf("static scale = %+v, want (0,0,0)", doc.Nodes[0].Scale)
	}
	// Animation channels must preserve InterpolationStep.
	anim := &doc.Animations[0]
	for _, ch := range anim.Channels {
		if ch.Interpolation != gltf.InterpolationStep {
			t.Fatalf("channel %s interpolation = %s, want STEP", ch.Path, ch.Interpolation)
		}
	}
	// At t=1.0s (negative scale (-1, 2, 1)), rotation stays +90 deg Z and scale stays (-1, 2, 1).
	anim.Apply(doc, 1.0)
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("ComputeWorldMatrices: %v", err)
	}
	if !approxQuat(doc.Nodes[0].Rotation, wantQ, 1e-5) {
		t.Fatalf("animated neg-scale rotation = %+v, want +90deg Z", doc.Nodes[0].Rotation)
	}
	if !approxVec3(doc.Nodes[0].Scale, math3d.Vec3{X: -1, Y: 2, Z: 1}, 1e-5) {
		t.Fatalf("animated neg-scale = %+v, want (-1, 2, 1)", doc.Nodes[0].Scale)
	}
	// Verify WorldMatrix applied to (2, 0, 0) (ScalingPivot): S leaves Sp fixed -> Rz(90) around Rp(1,0,0) maps (2,0,0) -> (1, 1, 0)!
	got := doc.Nodes[0].WorldMatrix.TransformPoint(math3d.Vec3{X: 2, Y: 0, Z: 0})
	if !approxVec3(got, math3d.Vec3{X: 1, Y: 1, Z: 0}, 1e-4) {
		t.Fatalf("WorldMatrix * (2,0,0) = %+v, want (1, 1, 0)", got)
	}
}

func TestLoadFBX_Regression_UnmappedMinusOneIndices(t *testing.T) {
	ascii := `GlobalSettings: {
		Properties70: { P: "UnitScaleFactor", "double", "Number", "",100.0 }
	}
	Objects: {
		Model: 1, "Model::M", "Mesh" {}
		Material: 3, "Material::Red", "" {
			Properties70: { P: "DiffuseColor", "Color", "", "A",1,0,0 }
		}
		Geometry: 2, "Geometry::G", "Mesh" {
			Vertices: *12 { a: 0,0,0, 1,0,0, 0,1,0, 1,1,0 }
			PolygonVertexIndex: *6 { a: 0,1,-3, 1,3,-3 }
			LayerElementNormal: 0 {
				MappingInformationType: "ByPolygonVertex"
				ReferenceInformationType: "IndexToDirect"
				Normals: *3 { a: 0,0,1 }
				NormalsIndex: *6 { a: 0,0,0, -1,-1,-1 }
			}
			LayerElementUV: 0 {
				MappingInformationType: "ByPolygonVertex"
				ReferenceInformationType: "IndexToDirect"
				UV: *6 { a: 0,0, 1,0, 0,1 }
				UVIndex: *6 { a: 0,1,2, -1,-1,-1 }
			}
			LayerElementColor: 0 {
				MappingInformationType: "ByPolygonVertex"
				ReferenceInformationType: "IndexToDirect"
				Colors: *4 { a: 0.2,0.4,0.6,0.8 }
				ColorIndex: *6 { a: 0,0,0, -1,-1,-1 }
			}
			LayerElementMaterial: 0 {
				MappingInformationType: "ByPolygon"
				ReferenceInformationType: "IndexToDirect"
				Materials: *2 { a: 0, -1 }
			}
		}
	}
	Connections: { C: "OO",1,0  C: "OO",2,1  C: "OO",3,1 }`
	doc, err := gltf.LoadFBXBytes([]byte(ascii))
	if err != nil {
		t.Fatalf("LoadFBXBytes(-1 unmapped): %v", err)
	}
	prims := doc.Meshes[0].Primitives
	if len(prims) != 2 {
		t.Fatalf("primitives = %d, want 2 (mat 0 and unmapped -1)", len(prims))
	}
	if prims[0].Material != 0 || prims[1].Material != -1 {
		t.Fatalf("primitive materials = [%d, %d], want [0, -1]", prims[0].Material, prims[1].Material)
	}
	// Unmapped color on prim 1 must default to opaque white (1,1,1,1), not transparent black!
	if !approxF32(prims[1].Colors0[0].X, 1, 1e-5) || !approxF32(prims[1].Colors0[0].W, 1, 1e-5) {
		t.Fatalf("unmapped color = %+v, want (1,1,1,1)", prims[1].Colors0[0])
	}
	// Index -2 must still be rejected.
	bad := strings.Replace(ascii, "UVIndex: *6 { a: 0,1,2, -1,-1,-1 }", "UVIndex: *6 { a: 0,1,2, -2,-1,-1 }", 1)
	if _, err := gltf.LoadFBXBytes([]byte(bad)); err == nil {
		t.Fatal("expected error for UVIndex -2, got nil")
	}
}

func TestLoadFBX_Regression_ASCIIDoSLargePolyAndOverflowGuards(t *testing.T) {
	// 1. 33-byte ASCII *N pre-allocation DoS must fail immediately.
	if _, err := gltf.LoadFBXBytes([]byte(`Objects: { V: *8388608 { a: 1.0 } }`)); err == nil {
		t.Fatal("expected truncated error for huge ASCII *N array")
	}

	// 2. Large 600-vertex polygon exercises >512 ear-clipping budget cap cleanly.
	const nVerts = 600
	verts := make([]float64, nVerts*3)
	polyIdx := make([]int32, nVerts)
	for i := range nVerts {
		ang := 2 * math.Pi * float64(i) / float64(nVerts)
		r := 100.0
		if i%2 == 1 {
			r = 80.0
		}
		verts[i*3] = r * math.Cos(ang)
		verts[i*3+1] = r * math.Sin(ang)
		if i == nVerts-1 {
			polyIdx[i] = ^int32(i)
		} else {
			polyIdx[i] = int32(i)
		}
	}
	bigPoly := buildBinaryFBX(7400,
		fbxNodeDef("Objects", nil,
			fbxNodeDef("Model", []testFBXProp{fbxI64(1), fbxStr("Big"), fbxStr("Mesh")}),
			fbxNodeDef("Geometry", []testFBXProp{fbxI64(2), fbxStr("BigG"), fbxStr("Mesh")},
				fbxNodeDef("Vertices", []testFBXProp{fbxF64s(verts, true)}),
				fbxNodeDef("PolygonVertexIndex", []testFBXProp{fbxI32s(polyIdx, true)}),
			),
		),
		fbxNodeDef("Connections", nil, fbxOO(1, 0), fbxOO(2, 1)),
	)
	doc, err := gltf.LoadFBXBytes(bigPoly)
	if err != nil {
		t.Fatalf("LoadFBXBytes(600-gon): %v", err)
	}
	if got := len(doc.Meshes[0].Primitives[0].Indices); got != (nVerts-2)*3 {
		t.Fatalf("600-gon indices = %d, want %d", got, (nVerts-2)*3)
	}

	// 3. Out-of-range float-to-int and float32 overflow guards on material/texture/morph properties.
	overflowCases := []struct {
		name string
		data []byte
	}{
		{"bump_overflow", []byte(`Objects: { Model: 1, "M", "Null" {} Material: 2, "Mat", "" { Properties70: { P: "BumpFactor", "Number", "", "A",1e300 } } } Connections: { C: "OO",1,0 }`)},
		{"tex_scale_overflow", []byte(`Objects: { Model: 1, "M", "Null" {} Texture: 2, "T", "" { Properties70: { P: "Scaling", "Vector", "", "A",1e300,1,1 } } } Connections: { C: "OO",1,0 }`)},
		{"deform_percent_overflow", []byte(`Objects: { Model: 1, "M", "Null" {} Deformer: 2, "Ch", "BlendShapeChannel" { Properties70: { P: "DeformPercent", "Number", "", "A",1e300 } } } Connections: { C: "OO",1,0 }`)},
		{"float_to_int32_overflow", buildBinaryFBX(7400,
			fbxNodeDef("Objects", nil,
				fbxNodeDef("Model", []testFBXProp{fbxI64(1), fbxStr("M"), fbxStr("Mesh")}),
				fbxNodeDef("Geometry", []testFBXProp{fbxI64(2), fbxStr("G"), fbxStr("Mesh")},
					fbxNodeDef("Vertices", []testFBXProp{fbxF64s([]float64{0, 0, 0, 1, 0, 0, 0, 1, 0}, false)}),
					fbxNodeDef("PolygonVertexIndex", []testFBXProp{fbxF32s([]float32{0, 1, 1e20}, false)}),
				),
			),
			fbxNodeDef("Connections", nil, fbxOO(1, 0), fbxOO(2, 1)),
		)},
	}
	for _, tc := range overflowCases {
		if _, err := gltf.LoadFBXBytes(tc.data); err == nil {
			t.Fatalf("expected error for %s, got nil", tc.name)
		}
	}
}

func TestLoadFBX_Regression_RotationOrdersPostRotNegTimeVideoAndTransparency(t *testing.T) {
	// 1. Verify all 6 FBX RotationOrders + PostRotation^-1.
	qx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, float32(30*math.Pi/180))
	qy := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, float32(45*math.Pi/180))
	qz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, float32(60*math.Pi/180))
	qPostInv := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, float32(-15*math.Pi/180))
	wantByOrder := []math3d.Quat{
		qz.Mul(qy).Mul(qx).Mul(qPostInv), // 0: XYZ -> Rz*Ry*Rx * Rpost^-1
		qy.Mul(qz).Mul(qx).Mul(qPostInv), // 1: XZY -> Ry*Rz*Rx * Rpost^-1
		qx.Mul(qz).Mul(qy).Mul(qPostInv), // 2: YZX -> Rx*Rz*Ry * Rpost^-1
		qz.Mul(qx).Mul(qy).Mul(qPostInv), // 3: YXZ -> Rz*Rx*Ry * Rpost^-1
		qy.Mul(qx).Mul(qz).Mul(qPostInv), // 4: ZXY -> Ry*Rx*Rz * Rpost^-1
		qx.Mul(qy).Mul(qz).Mul(qPostInv), // 5: ZYX -> Rx*Ry*Rz * Rpost^-1
	}
	for order, wantQ := range wantByOrder {
		fbx := buildBinaryFBX(7400,
			fbxNodeDef("Objects", nil,
				fbxNodeDef("Model", []testFBXProp{fbxI64(1), fbxStr("R"), fbxStr("Null")},
					fbxNodeDef("Properties70", nil,
						fbxP70("Lcl Rotation", "Lcl Rotation", "", "A", fbxF64(30), fbxF64(45), fbxF64(60)),
						fbxP70("PostRotation", "Vector3D", "Vector", "", fbxF64(15), fbxF64(0), fbxF64(0)),
						fbxP70("RotationOrder", "enum", "", "", fbxI32(int32(order))),
					),
				),
			),
			fbxNodeDef("Connections", nil, fbxOO(1, 0)),
		)
		doc, err := gltf.LoadFBXBytes(fbx)
		if err != nil {
			t.Fatalf("order %d: %v", order, err)
		}
		if !approxQuat(doc.Nodes[0].Rotation, wantQ.Norm(), 1e-4) {
			t.Fatalf("order %d rotation = %+v, want %+v", order, doc.Nodes[0].Rotation, wantQ.Norm())
		}
	}

	// 2. Negative KeyTime shift + disjoint X/Y curve merging.
	const tick = int64(46186158000)
	negAnim := buildBinaryFBX(7400,
		fbxNodeDef("GlobalSettings", nil,
			fbxNodeDef("Properties70", nil, fbxP70("UnitScaleFactor", "double", "Number", "", fbxF64(100.0))),
		),
		fbxNodeDef("Objects", nil,
			fbxNodeDef("Model", []testFBXProp{fbxI64(1), fbxStr("Mover"), fbxStr("Null")}),
			fbxNodeDef("AnimationStack", []testFBXProp{fbxI64(2), fbxStr("Shift"), fbxStr("")}),
			fbxNodeDef("AnimationLayer", []testFBXProp{fbxI64(3), fbxStr("L"), fbxStr("")}),
			fbxNodeDef("AnimationCurveNode", []testFBXProp{fbxI64(4), fbxStr("T"), fbxStr("")}),
			// X keyed at [-1s, 1s] -> shifted to [0s, 2s]
			fbxNodeDef("AnimationCurve", []testFBXProp{fbxI64(5), fbxStr(""), fbxStr("")},
				fbxNodeDef("KeyTime", []testFBXProp{fbxI64s([]int64{-tick, tick}, false)}),
				fbxNodeDef("KeyValueFloat", []testFBXProp{fbxF32s([]float32{0, 10}, false)}),
			),
			// Y keyed at [0s] -> shifted to [1s], where X should interpolate to 5.0
			fbxNodeDef("AnimationCurve", []testFBXProp{fbxI64(6), fbxStr(""), fbxStr("")},
				fbxNodeDef("KeyTime", []testFBXProp{fbxI64s([]int64{0}, false)}),
				fbxNodeDef("KeyValueFloat", []testFBXProp{fbxF32s([]float32{4}, false)}),
			),
		),
		fbxNodeDef("Connections", nil,
			fbxOO(1, 0), fbxOO(3, 2), fbxOO(4, 3),
			fbxOP(4, 1, "Lcl Translation"), fbxOP(5, 4, "d|X"), fbxOP(6, 4, "d|Y"),
		),
	)
	ndoc, err := gltf.LoadFBXBytes(negAnim)
	if err != nil {
		t.Fatalf("LoadFBXBytes(neg KeyTime): %v", err)
	}
	if !approxF32(ndoc.Animations[0].Duration, 2.0, 1e-4) {
		t.Fatalf("shifted duration = %v, want 2.0", ndoc.Animations[0].Duration)
	}
	s := ndoc.Animations[0].Sample(1.0)
	if len(s) != 1 || !approxVec3(s[0].Translation, math3d.Vec3{X: 5, Y: 4, Z: 0}, 1e-4) {
		t.Fatalf("sample at t=1.0 = %+v, want (5, 4, 0)", s)
	}

	// 3. Multi-chunk ASCII Video.Content + TransparencyFactor map inversion (255 - a) + mismatched UV transform error.
	diffPNG := makeTestPNG(2, 2, color.NRGBA{R: 100, G: 150, B: 200, A: 255})
	// Transparency map with Y=200 (mostly transparent -> alpha should become 255 - 200 = 55!).
	transpPNG := makeTestPNG(2, 2, color.NRGBA{R: 200, G: 200, B: 200, A: 255})
	b64Diff := encodeBase64Chunks(diffPNG)
	b64Transp := encodeBase64Chunks(transpPNG)

	asciiVideo := `Objects: {
		Model: 1, "Model::Q", "Mesh" {}
		Geometry: 2, "Geometry::QG", "Mesh" {
			Vertices: *9 { a: 0,0,0, 100,0,0, 0,100,0 }
			PolygonVertexIndex: *3 { a: 0,1,-3 }
		}
		Material: 3, "Material::TMat", "" {}
		Texture: 4, "Texture::DiffTex", "" {}
		Video: 5, "Video::DiffVid", "Clip" {
			Content: ` + b64Diff + `
		}
		Texture: 6, "Texture::TranspTex", "" {}
		Video: 7, "Video::TranspVid", "Clip" {
			Content: ` + b64Transp + `
		}
	}
	Connections: {
		C: "OO",1,0  C: "OO",2,1  C: "OO",3,1
		C: "OO",5,4  C: "OO",7,6
		C: "OP",4,3,"DiffuseColor"
		C: "OP",6,3,"TransparencyFactor"
	}`
	vdoc, err := gltf.LoadFBXBytes([]byte(asciiVideo))
	if err != nil {
		t.Fatalf("LoadFBXBytes(multi-chunk ASCII video + TransparencyFactor): %v", err)
	}
	mat := vdoc.Materials[0]
	if mat.AlphaMode != gltf.AlphaBlend || mat.BaseColorTexture == nil {
		t.Fatalf("expected BLEND material with packed baseColorTexture, got %+v", mat)
	}
	packedImg, err := vdoc.DecodeImage(vdoc.Textures[mat.BaseColorTexture.TextureIndex].ImageIndex())
	if err != nil {
		t.Fatalf("DecodeImage(packed): %v", err)
	}
	px := color.NRGBAModel.Convert(packedImg.At(0, 0)).(color.NRGBA)
	if px.R != 100 || px.G != 150 || px.B != 200 || px.A != 55 {
		t.Fatalf("packed pixel = %+v, want {100, 150, 200, 55} (inverted TransparencyFactor)", px)
	}

	// Mismatched UV transforms on packed diffuse + transparency textures must return an error.
	mismatchUV := strings.Replace(asciiVideo,
		`Texture: 4, "Texture::DiffTex", "" {}`,
		`Texture: 4, "Texture::DiffTex", "" { Properties70: { P: "Scaling", "Vector", "", "A",2,2,1 } }`,
		1,
	)
	if _, err := gltf.LoadFBXBytes([]byte(mismatchUV)); err == nil {
		t.Fatal("expected error for mismatched UV transforms on packed diffuse+transparency textures")
	}
}

func encodeBase64Chunks(raw []byte) string {
	// Split standard base64 across 3 quoted ASCII FBX string properties.
	const tbl = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var b bytes.Buffer
	for i := 0; i < len(raw); i += 3 {
		var n uint32
		rem := len(raw) - i
		n |= uint32(raw[i]) << 16
		if rem > 1 {
			n |= uint32(raw[i+1]) << 8
		}
		if rem > 2 {
			n |= uint32(raw[i+2])
		}
		b.WriteByte(tbl[(n>>18)&63])
		b.WriteByte(tbl[(n>>12)&63])
		if rem > 1 {
			b.WriteByte(tbl[(n>>6)&63])
		} else {
			b.WriteByte('=')
		}
		if rem > 2 {
			b.WriteByte(tbl[n&63])
		} else {
			b.WriteByte('=')
		}
	}
	s := b.String()
	n1 := len(s) / 3
	n2 := (2 * len(s)) / 3
	return `"` + s[:n1] + `", "` + s[n1:n2] + `", "` + s[n2:] + `"`
}

// --- 8. FuzzLoadFBX ---

func FuzzLoadFBX(f *testing.F) {
	pngBytes := makeTestPNG(2, 2, color.NRGBA{R: 128, G: 64, B: 32, A: 255})
	f.Add(buildMultiMaterialBinaryFBX(7400, false, pngBytes))
	f.Add(buildMultiMaterialBinaryFBX(7400, true, pngBytes))
	f.Add(buildMultiMaterialBinaryFBX(7500, true, pngBytes))
	f.Add(buildSkinnedAnimatedBinaryFBX())
	f.Add([]byte(`; FBX 7.4.0 project file
Objects: {
	Model: 1, "Model::Cube", "Mesh" {}
	Geometry: 2, "Geometry::Cube", "Mesh" {
		Vertices: *9 { a: 0,0,0, 100,0,0, 0,100,0 }
		PolygonVertexIndex: *3 { a: 0,1,-3 }
	}
}
Connections: { C: "OO",1,0 C: "OO",2,1 }`))
	f.Add([]byte{})
	f.Add([]byte("Kaydara FBX Binary  \x00\x1a\x00\xe8\x1c\x00\x00"))
	f.Add([]byte("Objects: { Model: 1, \"A\", \"Null\" {} } Connections: { C: \"OO\",1,1 }"))

	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := gltf.LoadFBXBytes(data)
		if err != nil || doc == nil {
			return
		}
		_ = doc.ComputeWorldMatrices()
		for i := range doc.Meshes {
			for _, prim := range doc.Meshes[i].Primitives {
				if len(prim.Targets) > 0 && len(prim.Positions) <= 4096 {
					w := gltf.ResolveWeights(doc, 0)
					_ = gltf.EvaluateMorphPositions(prim, w, nil)
				}
			}
		}
		for i := range doc.Images {
			_, _ = doc.DecodeImage(i)
		}
		for i := range doc.Animations {
			_ = doc.Animations[i].Sample(0)
			_ = doc.Animations[i].Sample(doc.Animations[i].Duration * 0.5)
		}
	})
}
