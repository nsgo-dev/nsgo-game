package gltf_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func makeTestPNGBytes(t *testing.T, r, g, b, a uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEGBytes(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestZIP(t *testing.T, files []struct {
	name string
	data []byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		hdr := &zip.FileHeader{Name: f.name, Method: zip.Store}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("CreateHeader %s: %v", f.name, err)
		}
		if _, err := w.Write(f.data); err != nil {
			t.Fatalf("Write %s: %v", f.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip Close: %v", err)
	}
	return buf.Bytes()
}

func TestLoadUSDAHierarchyQuadFaceVaryingAndMaterial(t *testing.T) {
	usda := `#usda 1.0
(
    defaultPrim = "Root"
    metersPerUnit = 1
    upAxis = "Y"
)

def Xform "Root"
{
    double3 xformOp:translate = (1, 2, 3)
    quatf xformOp:orient = (0.70710677, 0, 0.70710677, 0)
    float3 xformOp:scale = (2, 2, 2)
    uniform token[] xformOpOrder = ["xformOp:translate", "xformOp:orient", "xformOp:scale"]

    def Scope "Materials"
    {
        def Material "CarPaint"
        {
            token outputs:surface.connect = </Root/Materials/CarPaint/Surface.outputs:surface>
            def Shader "Surface"
            {
                uniform token info:id = "UsdPreviewSurface"
                color3f inputs:diffuseColor.connect = </Root/Materials/CarPaint/DiffTex.outputs:rgb>
                float inputs:metallic = 0.8
                float inputs:roughness = 0.25
                color3f inputs:emissiveColor = (2, 0.5, 0)
                float inputs:clearcoat = 0.9
                float inputs:clearcoatRoughness = 0.1
                float inputs:ior = 1.65
                float inputs:opacity = 0.75
                token outputs:surface
            }
            def Shader "STReader"
            {
                uniform token info:id = "UsdPrimvarReader_float2"
                token inputs:varname = "st"
                float2 outputs:result
            }
            def Shader "DiffTex"
            {
                uniform token info:id = "UsdUVTexture"
                asset inputs:file = @textures/albedo.png@
                float2 inputs:st.connect = </Root/Materials/CarPaint/STReader.outputs:result>
                token inputs:wrapS = "clamp"
                token inputs:wrapT = "mirror"
                float3 outputs:rgb
            }
        }
    }

    def Mesh "Quad" (
        prepend apiSchemas = ["MaterialBindingAPI"]
    )
    {
        int[] faceVertexCounts = [4]
        int[] faceVertexIndices = [0, 1, 2, 3]
        point3f[] points = [(0, 0, 0), (1, 0, 0), (1, 1, 0), (0, 1, 0)]
        normal3f[] normals = [(0, 0, 1)] (
            interpolation = "constant"
        )
        texCoord2f[] primvars:st = [(0, 0), (1, 0), (1, 1), (0, 1)] (
            interpolation = "faceVarying"
        )
        rel material:binding = </Root/Materials/CarPaint>
        uniform bool doubleSided = 1
    }
}
`
	fsys := fstest.MapFS{
		"models/car.usda":            {Data: []byte(usda)},
		"models/textures/albedo.png": {Data: makeTestPNGBytes(t, 200, 100, 50, 255)},
	}

	doc, err := gltf.LoadModelFS(fsys, "models/car.usda")
	if err != nil {
		t.Fatalf("LoadModelFS(.usda): %v", err)
	}
	if len(doc.Nodes) != 2 {
		t.Fatalf("len(doc.Nodes) = %d, want 2 (Root + Quad)", len(doc.Nodes))
	}
	root := doc.Nodes[0]
	if root.Name != "Root" {
		t.Fatalf("root name = %q, want Root", root.Name)
	}
	if !(math.Abs(float64(root.Translation.X-1)) <= 1e-5) || !(math.Abs(float64(root.Translation.Y-2)) <= 1e-5) || !(math.Abs(float64(root.Translation.Z-3)) <= 1e-5) {
		t.Fatalf("root translation = %v, want (1,2,3)", root.Translation)
	}
	// USD quatf (w=0.7071, x=0, y=0.7071, z=0) -> glTF (x=0, y=0.7071, z=0, w=0.7071)
	if !(math.Abs(float64(root.Rotation.Y-0.70710677)) <= 1e-4) || !(math.Abs(float64(root.Rotation.W-0.70710677)) <= 1e-4) {
		t.Fatalf("root rotation = %v, want (0, 0.7071, 0, 0.7071)", root.Rotation)
	}
	if root.Scale != (math3d.Vec3{X: 2, Y: 2, Z: 2}) {
		t.Fatalf("root scale = %v, want (2,2,2)", root.Scale)
	}

	quad := doc.Nodes[1]
	if quad.Parent != 0 || quad.Mesh < 0 {
		t.Fatalf("quad node = %+v, want child of 0 with mesh", quad)
	}
	prim := doc.Meshes[quad.Mesh].Primitives[0]
	// Quad triangulates into 2 triangles (6 indices).
	if len(prim.Indices) != 6 {
		t.Fatalf("len(Indices) = %d, want 6", len(prim.Indices))
	}
	// Verify V-flip: USD (0, 0) bottom-left -> glTF (0, 1) top-left; USD (1, 1) -> glTF (1, 0).
	if len(prim.TexCoords0) != 4 {
		t.Fatalf("len(TexCoords0) = %d, want 4", len(prim.TexCoords0))
	}
	foundFlipped := false
	for _, uv := range prim.TexCoords0 {
		if uv.X == 0 && uv.Y == 1 {
			foundFlipped = true
		}
	}
	if !foundFlipped {
		t.Fatalf("expected V-flipped UV (0,1) in %v", prim.TexCoords0)
	}

	// Verify UsdPreviewSurface material mapping.
	if len(doc.Materials) != 1 {
		t.Fatalf("len(Materials) = %d, want 1", len(doc.Materials))
	}
	mat := doc.Materials[0]
	if !mat.DoubleSided {
		t.Fatalf("expected doubleSided = true")
	}
	if mat.AlphaMode != gltf.AlphaBlend || !(math.Abs(float64(mat.BaseColorFactor.W-0.75)) <= 1e-4) {
		t.Fatalf("alpha = (%s, %v), want (BLEND, 0.75)", mat.AlphaMode, mat.BaseColorFactor.W)
	}
	if !(math.Abs(float64(mat.MetallicFactor-0.8)) <= 1e-4) || !(math.Abs(float64(mat.RoughnessFactor-0.25)) <= 1e-4) {
		t.Fatalf("metallic/roughness = (%v, %v), want (0.8, 0.25)", mat.MetallicFactor, mat.RoughnessFactor)
	}
	if mat.Clearcoat == nil || !(math.Abs(float64(mat.Clearcoat.Factor-0.9)) <= 1e-4) || !(math.Abs(float64(mat.Clearcoat.RoughnessFactor-0.1)) <= 1e-4) {
		t.Fatalf("clearcoat = %+v, want (0.9, 0.1)", mat.Clearcoat)
	}
	ior, err := mat.IOR()
	if err != nil || !(math.Abs(float64(ior-1.65)) <= 1e-4) {
		t.Fatalf("IOR = (%v, %v), want 1.65", ior, err)
	}
	emStrength, err := mat.EmissiveStrength()
	if err != nil || !(math.Abs(float64(emStrength-2.0)) <= 1e-4) {
		t.Fatalf("EmissiveStrength = (%v, %v), want 2.0", emStrength, err)
	}
	if mat.BaseColorTexture == nil {
		t.Fatalf("expected BaseColorTexture")
	}
	tex := doc.Textures[mat.BaseColorTexture.TextureIndex]
	samp := doc.Samplers[tex.Sampler]
	if samp.WrapS != gltf.WrapClampToEdge || samp.WrapT != gltf.WrapMirroredRepeat {
		t.Fatalf("sampler wrap = (%d, %d), want (ClampToEdge, MirroredRepeat)", samp.WrapS, samp.WrapT)
	}
	img, err := doc.DecodeImage(tex.ImageIndex())
	if err != nil {
		t.Fatalf("DecodeImage: %v", err)
	}
	if img.Bounds().Dx() != 2 || img.Bounds().Dy() != 2 {
		t.Fatalf("decoded image size = %v, want 2x2", img.Bounds())
	}
}

func TestLoadUSDAZUpLeftHandedAndTimeSamples(t *testing.T) {
	usda := `#usda 1.0
(
    defaultPrim = "Mover"
    metersPerUnit = 0.01
    upAxis = "Z"
    timeCodesPerSecond = 24
)

def Mesh "Mover"
{
    double3 xformOp:translate.timeSamples = {
        0: (0, 0, 100),
        24: (200, 100, 300),
    }
    uniform token[] xformOpOrder = ["xformOp:translate"]

    uniform token orientation = "leftHanded"
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(0, 0, 0), (100, 0, 0), (0, 100, 0)]
}
`
	doc, err := gltf.LoadUSDABytes([]byte(usda))
	if err != nil {
		t.Fatalf("LoadUSDABytes: %v", err)
	}
	if len(doc.Meshes) != 1 {
		t.Fatalf("len(Meshes) = %d, want 1", len(doc.Meshes))
	}
	prim := doc.Meshes[0].Primitives[0]
	// In Z-up cm:
	// p0=(0,0,0), p1=(1,0,0), p2=(0,0,-1) in Y-up meters (since (x,y,z)_Zup -> (x,z,-y)_Yup).
	// Left-handed winding flips (0,1,2) -> (0,2,1), whose cross product (p2-p0)x(p1-p0) = (0,0,-1)x(1,0,0) = (0,-1,0).
	if len(prim.Positions) != 3 {
		t.Fatalf("len(Positions) = %d, want 3", len(prim.Positions))
	}
	// Check converted positions include (1,0,0) and (0,0,-1).
	hasP1, hasP2 := false, false
	for _, p := range prim.Positions {
		if math.Abs(float64(p.X-1)) < 1e-5 && math.Abs(float64(p.Y)) < 1e-5 && math.Abs(float64(p.Z)) < 1e-5 {
			hasP1 = true
		}
		if math.Abs(float64(p.X)) < 1e-5 && math.Abs(float64(p.Y)) < 1e-5 && math.Abs(float64(p.Z+1)) < 1e-5 {
			hasP2 = true
		}
	}
	if !hasP1 || !hasP2 {
		t.Fatalf("Z-up cm->m conversion failed: positions = %v", prim.Positions)
	}
	// Verify leftHanded flipped flat normal points along -Y (vs +Y for rightHanded).
	if !(prim.Normals[0].Y <= -0.99) {
		t.Fatalf("leftHanded winding flip normal = %v, want (0,-1,0)", prim.Normals[0])
	}

	// Verify animation timeSamples converted to seconds and Y-up meters.
	if len(doc.Animations) != 1 || len(doc.Animations[0].Channels) != 1 {
		t.Fatalf("expected 1 animation with 1 channel, got %+v", doc.Animations)
	}
	anim := &doc.Animations[0]
	if !(math.Abs(float64(anim.Duration-1.0)) <= 1e-5) {
		t.Fatalf("animation duration = %v, want 1.0", anim.Duration)
	}
	// At t=0: (0, 0, 100) cm Z-up -> (0, 1, 0) m Y-up.
	s0 := anim.Sample(0)[0]
	if !(math.Abs(float64(s0.Translation.Y-1.0)) <= 1e-5) {
		t.Fatalf("t=0 translation = %v, want (0,1,0)", s0.Translation)
	}
	// At t=1: (200, 100, 300) cm Z-up -> (2, 3, -1) m Y-up.
	s1 := anim.Sample(1)[0]
	if !(math.Abs(float64(s1.Translation.X-2)) <= 1e-5) || !(math.Abs(float64(s1.Translation.Y-3)) <= 1e-5) || !(math.Abs(float64(s1.Translation.Z+1)) <= 1e-5) {
		t.Fatalf("t=1 translation = %v, want (2,3,-1)", s1.Translation)
	}
}

func TestLoadUSDZAndUppercaseLoadModelFS(t *testing.T) {
	usda := `#usda 1.0
(
    defaultPrim = "Prop"
    upAxis = "Y"
)

def Xform "Prop"
{
    def Scope "Materials"
    {
        def Material "Mat"
        {
            token outputs:surface.connect = </Prop/Materials/Mat/Surf.outputs:surface>
            def Shader "Surf"
            {
                uniform token info:id = "UsdPreviewSurface"
                color3f inputs:diffuseColor.connect = </Prop/Materials/Mat/Tex.outputs:rgb>
                float inputs:roughness = 0.4
                token outputs:surface
            }
            def Shader "Tex"
            {
                uniform token info:id = "UsdUVTexture"
                asset inputs:file = @textures/pic.jpg@
                float3 outputs:rgb
            }
        }
    }
    def Mesh "Tri"
    {
        int[] faceVertexCounts = [3]
        int[] faceVertexIndices = [0, 1, 2]
        point3f[] points = [(0, 0, 0), (1, 0, 0), (0, 1, 0)]
        texCoord2f[] primvars:st = [(0, 0), (1, 0), (0, 1)] (interpolation = "vertex")
        rel material:binding = </Prop/Materials/Mat>
    }
}
`
	usdz := makeTestZIP(t, []struct {
		name string
		data []byte
	}{
		{name: "root.usda", data: []byte(usda)},
		{name: "textures/pic.jpg", data: makeTestJPEGBytes(t, 40, 180, 90)},
	})

	// Uppercase extension dispatch via LoadModelFS.
	fsys := fstest.MapFS{
		"ASSET.USDZ": {Data: usdz},
		"PLAIN.USDA": {Data: []byte(`#usda 1.0
def Mesh "T" {
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
}
`)},
	}
	doc, err := gltf.LoadModelFS(fsys, "ASSET.USDZ")
	if err != nil {
		t.Fatalf("LoadModelFS(ASSET.USDZ): %v", err)
	}
	if len(doc.Meshes) != 1 || len(doc.Images) != 1 {
		t.Fatalf("got %d meshes, %d images, want 1, 1", len(doc.Meshes), len(doc.Images))
	}
	if doc.Images[0].MimeType != "image/jpeg" {
		t.Fatalf("mimeType = %q, want image/jpeg", doc.Images[0].MimeType)
	}
	if _, err := gltf.LoadModelFS(fsys, "PLAIN.USDA"); err != nil {
		t.Fatalf("LoadModelFS(PLAIN.USDA): %v", err)
	}
}

// --- Synthetic OpenUSD Binary Crate (.usdc 0.8.0) Encoder for Tests ---

// lz4EncodeRawLiterals encodes raw bytes as valid uncompressed LZ4 literal runs
// wrapped in OpenUSD's TfFastCompression single-chunk header (0x00).
func encodeFastLZ4Literals(raw []byte) []byte {
	var out bytes.Buffer
	out.WriteByte(0) // TfFastCompression single-chunk marker
	if len(raw) == 0 {
		return out.Bytes()
	}
	n := len(raw)
	if n < 15 {
		out.WriteByte(byte(n << 4))
	} else {
		out.WriteByte(0xF0)
		rem := n - 15
		for rem >= 255 {
			out.WriteByte(255)
			rem -= 255
		}
		out.WriteByte(byte(rem))
	}
	out.Write(raw)
	return out.Bytes()
}

func encodeCrateInts32(vals []int32) []byte {
	var enc bytes.Buffer
	// commonValue = 0
	var b4 [4]byte
	enc.Write(b4[:])
	numCodes := (len(vals)*2 + 7) / 8
	codes := make([]byte, numCodes)
	var vints bytes.Buffer
	var prev int32
	for i, v := range vals {
		delta := v - prev
		prev = v
		// Use code 3 (large int32) for simplicity and generality.
		codes[i/4] |= 3 << ((i % 4) * 2)
		binary.LittleEndian.PutUint32(b4[:], uint32(delta))
		vints.Write(b4[:])
	}
	enc.Write(codes)
	enc.Write(vints.Bytes())
	return encodeFastLZ4Literals(enc.Bytes())
}

func makeCrateValueRep(typ uint8, inlined, array, compressed bool, payload uint64) uint64 {
	rep := (uint64(typ) << 48) | (payload & ((1 << 48) - 1))
	if array {
		rep |= 1 << 63
	}
	if inlined {
		rep |= 1 << 62
	}
	if compressed {
		rep |= 1 << 61
	}
	return rep
}

func buildSyntheticUSDC(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	// Reserve 88-byte bootstrap header.
	buf.Write(make([]byte, 88))

	// Token table
	tokens := []string{
		"",                  // 0
		"upAxis",            // 1
		"Y",                 // 2
		"metersPerUnit",     // 3
		"primChildren",      // 4
		"specifier",         // 5
		"typeName",          // 6
		"Mesh",              // 7
		"Box",               // 8
		"default",           // 9
		"points",            // 10
		"faceVertexCounts",  // 11
		"faceVertexIndices", // 12
		"xformOp:translate", // 13
		"xformOp:orient",    // 14
		"xformOpOrder",      // 15
		"timeSamples",       // 16
	}
	tokIdx := map[string]uint32{}
	for i, s := range tokens {
		tokIdx[s] = uint32(i)
	}

	writeU64 := func(v uint64) {
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], v)
		buf.Write(b[:])
	}
	writeI64 := func(v int64) { writeU64(uint64(v)) }
	writeU32 := func(v uint32) {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		buf.Write(b[:])
	}
	writeF32 := func(v float32) { writeU32(math.Float32bits(v)) }
	writeF64 := func(v float64) { writeU64(math.Float64bits(v)) }

	// Write external payloads BEFORE structural sections:
	// 1) Root primChildren TokenVector: ["Box"]
	rootChildrenOff := uint64(buf.Len())
	writeU64(1)
	writeU32(tokIdx["Box"])

	// 2) points Vec3f array (4 vertices)
	pointsOff := uint64(buf.Len())
	pts := [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}}
	writeU64(uint64(len(pts)))
	for _, p := range pts {
		writeF32(p[0])
		writeF32(p[1])
		writeF32(p[2])
	}

	// 3) faceVertexCounts compressed int32 array (16 triangles to exercise compressed int array!)
	// Wait: use 18 indices (6 triangles) or 16 faces: let's do 16 triangles (16 entries >= 16) to test compressed int arrays!
	fvc := make([]int32, 16)
	fvi := make([]int32, 48)
	for i := range 16 {
		fvc[i] = 3
		fvi[i*3+0] = 0
		fvi[i*3+1] = 1
		fvi[i*3+2] = 2
	}
	fvcOff := uint64(buf.Len())
	writeU64(uint64(len(fvc)))
	fvcComp := encodeCrateInts32(fvc)
	writeU64(uint64(len(fvcComp)))
	buf.Write(fvcComp)

	fviOff := uint64(buf.Len())
	writeU64(uint64(len(fvi)))
	fviComp := encodeCrateInts32(fvi)
	writeU64(uint64(len(fviComp)))
	buf.Write(fviComp)

	// 4) xformOpOrder Token array: ["xformOp:translate", "xformOp:orient"]
	xformOrderOff := uint64(buf.Len())
	writeU64(2)
	writeU32(tokIdx["xformOp:translate"])
	writeU32(tokIdx["xformOp:orient"])

	// 5) Quatf (binary layout: imaginary x, y, z, real w) = 90 deg around Y -> (0, sin45, 0, cos45)
	quatOff := uint64(buf.Len())
	s45 := float32(math.Sin(math.Pi / 4))
	c45 := float32(math.Cos(math.Pi / 4))
	writeF32(0)
	writeF32(s45)
	writeF32(0)
	writeF32(c45)

	// 6) TimeSamples for xformOp:translate at t=0 -> (0,0,0), t=24 -> (5,0,0)
	timesVecOff := uint64(buf.Len())
	writeU64(2)
	writeF64(0)
	writeF64(24)

	tsOff := uint64(buf.Len())
	// Real OpenUSD Crate TimeSamples layout:
	// tRel at tsOff points to timesRep at tsOff + 16 (skipping 8-byte sentinel at tsOff + 8);
	// vRel is read immediately AFTER timesRep at tsOff + 24, pointing to numVals at tsOff + 32.
	writeI64(16)
	writeU64(0xDEADBEEFDEADBEEF) // sentinel: reading vRel from tBase+8 would fail!
	// timesRep at tsOff + 16 (DoubleVector = 48)
	writeU64(makeCrateValueRep(48, false, false, false, timesVecOff))
	// vRel at tsOff + 24 -> target at tsOff + 32 (rel = 8)
	writeI64(8)
	// numValues = 2 at tsOff + 32, followed by 2 inlined Vec3f ValueReps!
	writeU64(2)
	// (0, 0, 0) inlined as 3 int8 bytes
	writeU64(makeCrateValueRep(24, true, false, false, 0))
	// (5, 0, 0) inlined as int8{5, 0, 0}
	writeU64(makeCrateValueRep(24, true, false, false, 5))

	// Build FIELDS & FIELDSETS
	type fEntry struct {
		tok uint32
		rep uint64
	}
	var fields []fEntry
	var fieldSets []uint32
	addFS := func(entries ...fEntry) uint32 {
		start := uint32(len(fieldSets))
		for _, fe := range entries {
			fi := uint32(len(fields))
			fields = append(fields, fe)
			fieldSets = append(fieldSets, fi)
		}
		fieldSets = append(fieldSets, ^uint32(0))
		return start
	}

	fsRoot := addFS(
		fEntry{tokIdx["upAxis"], makeCrateValueRep(11, true, false, false, uint64(tokIdx["Y"]))},
		fEntry{tokIdx["metersPerUnit"], makeCrateValueRep(9, true, false, false, uint64(math.Float32bits(1.0)))},
		fEntry{tokIdx["primChildren"], makeCrateValueRep(41, false, false, false, rootChildrenOff)},
	)
	fsBox := addFS(
		fEntry{tokIdx["specifier"], makeCrateValueRep(42, true, false, false, 0)}, // def
		fEntry{tokIdx["typeName"], makeCrateValueRep(11, true, false, false, uint64(tokIdx["Mesh"]))},
	)
	fsPoints := addFS(
		fEntry{tokIdx["default"], makeCrateValueRep(24, false, true, false, pointsOff)}, // Vec3f[]
	)
	fsFVC := addFS(
		fEntry{tokIdx["default"], makeCrateValueRep(3, false, true, true, fvcOff)}, // compressed Int[]
	)
	fsFVI := addFS(
		fEntry{tokIdx["default"], makeCrateValueRep(3, false, true, true, fviOff)}, // compressed Int[]
	)
	fsOrder := addFS(
		fEntry{tokIdx["default"], makeCrateValueRep(11, false, true, false, xformOrderOff)}, // Token[]
	)
	fsOrient := addFS(
		fEntry{tokIdx["default"], makeCrateValueRep(17, false, false, false, quatOff)}, // Quatf
	)
	fsTranslate := addFS(
		fEntry{tokIdx["timeSamples"], makeCrateValueRep(46, false, false, false, tsOff)}, // TimeSamples
	)

	// Write structural sections & record TOC.
	type secRec struct {
		name  string
		start int64
		size  int64
	}
	var secs []secRec

	// TOKENS
	tokStart := int64(buf.Len())
	var rawTok bytes.Buffer
	for _, s := range tokens {
		rawTok.WriteString(s)
		rawTok.WriteByte(0)
	}
	compTok := encodeFastLZ4Literals(rawTok.Bytes())
	writeU64(uint64(len(tokens)))
	writeU64(uint64(rawTok.Len()))
	writeU64(uint64(len(compTok)))
	buf.Write(compTok)
	secs = append(secs, secRec{"TOKENS", tokStart, int64(buf.Len()) - tokStart})

	// STRINGS (empty)
	strStart := int64(buf.Len())
	writeU64(0)
	secs = append(secs, secRec{"STRINGS", strStart, int64(buf.Len()) - strStart})

	// FIELDS
	fldStart := int64(buf.Len())
	writeU64(uint64(len(fields)))
	fToks := make([]int32, len(fields))
	var repsRaw bytes.Buffer
	for i, fe := range fields {
		fToks[i] = int32(fe.tok)
		var b8 [8]byte
		binary.LittleEndian.PutUint64(b8[:], fe.rep)
		repsRaw.Write(b8[:])
	}
	fTokComp := encodeCrateInts32(fToks)
	writeU64(uint64(len(fTokComp)))
	buf.Write(fTokComp)
	repsComp := encodeFastLZ4Literals(repsRaw.Bytes())
	writeU64(uint64(len(repsComp)))
	buf.Write(repsComp)
	secs = append(secs, secRec{"FIELDS", fldStart, int64(buf.Len()) - fldStart})

	// FIELDSETS
	fsStart := int64(buf.Len())
	writeU64(uint64(len(fieldSets)))
	fsSigned := make([]int32, len(fieldSets))
	for i, v := range fieldSets {
		fsSigned[i] = int32(v)
	}
	fsComp := encodeCrateInts32(fsSigned)
	writeU64(uint64(len(fsComp)))
	buf.Write(fsComp)
	secs = append(secs, secRec{"FIELDSETS", fsStart, int64(buf.Len()) - fsStart})

	// PATHS:
	// 0: / (jump = -1: child at 1, no sibling)
	// 1: /Box (elem = +Box, jump = -1: child at 2, no sibling)
	// 2: /Box.points (elem = -points, jump = 0: sibling at 3)
	// 3: /Box.faceVertexCounts (elem = -fvc, jump = 0: sibling at 4)
	// 4: /Box.faceVertexIndices (elem = -fvi, jump = 0: sibling at 5)
	// 5: /Box.xformOpOrder (elem = -order, jump = 0: sibling at 6)
	// 6: /Box.xformOp:orient (elem = -orient, jump = 0: sibling at 7)
	// 7: /Box.xformOp:translate (elem = -translate, jump = -2: leaf, no sibling)
	pathStart := int64(buf.Len())
	pathIdxs := []int32{0, 1, 2, 3, 4, 5, 6, 7}
	elemToks := []int32{
		0,
		int32(tokIdx["Box"]),
		-int32(tokIdx["points"]),
		-int32(tokIdx["faceVertexCounts"]),
		-int32(tokIdx["faceVertexIndices"]),
		-int32(tokIdx["xformOpOrder"]),
		-int32(tokIdx["xformOp:orient"]),
		-int32(tokIdx["xformOp:translate"]),
	}
	jumps := []int32{-1, -1, 0, 0, 0, 0, 0, -2}
	writeU64(uint64(len(pathIdxs))) // totalNumPaths
	writeU64(uint64(len(pathIdxs))) // numEncodedPaths
	for _, arr := range [][]int32{pathIdxs, elemToks, jumps} {
		comp := encodeCrateInts32(arr)
		writeU64(uint64(len(comp)))
		buf.Write(comp)
	}
	secs = append(secs, secRec{"PATHS", pathStart, int64(buf.Len()) - pathStart})

	// SPECS
	specStart := int64(buf.Len())
	specPaths := []int32{0, 1, 2, 3, 4, 5, 6, 7}
	specFS := []int32{
		int32(fsRoot),
		int32(fsBox),
		int32(fsPoints),
		int32(fsFVC),
		int32(fsFVI),
		int32(fsOrder),
		int32(fsOrient),
		int32(fsTranslate),
	}
	specTypes := []int32{7, 6, 1, 1, 1, 1, 1, 1}
	writeU64(uint64(len(specPaths)))
	for _, arr := range [][]int32{specPaths, specFS, specTypes} {
		comp := encodeCrateInts32(arr)
		writeU64(uint64(len(comp)))
		buf.Write(comp)
	}
	secs = append(secs, secRec{"SPECS", specStart, int64(buf.Len()) - specStart})

	// TOC
	tocOff := int64(buf.Len())
	writeU64(uint64(len(secs)))
	for _, s := range secs {
		var name [16]byte
		copy(name[:], s.name)
		buf.Write(name[:])
		writeI64(s.start)
		writeI64(s.size)
	}

	// Patch bootstrap header
	out := buf.Bytes()
	copy(out[0:8], "PXR-USDC")
	out[8], out[9], out[10] = 0, 8, 0 // version 0.8.0
	binary.LittleEndian.PutUint64(out[16:24], uint64(tocOff))
	return out
}

func TestLoadUSDCBinaryCrate(t *testing.T) {
	usdc := buildSyntheticUSDC(t)

	// Direct LoadUSDCBytes
	doc, err := gltf.LoadUSDCBytes(usdc)
	if err != nil {
		t.Fatalf("LoadUSDCBytes: %v", err)
	}
	if len(doc.Nodes) != 1 || doc.Nodes[0].Name != "Box" {
		t.Fatalf("nodes = %+v, want 1 node named Box", doc.Nodes)
	}
	// Verify binary GfQuatf (x, y, z, w) -> glTF rotation (0, sin45, 0, cos45).
	rot := doc.Nodes[0].Rotation
	wantS := float32(math.Sin(math.Pi / 4))
	wantC := float32(math.Cos(math.Pi / 4))
	if !(math.Abs(float64(rot.Y-wantS)) <= 1e-4) || !(math.Abs(float64(rot.W-wantC)) <= 1e-4) {
		t.Fatalf("USDC Box rotation = %v, want (0, %v, 0, %v)", rot, wantS, wantC)
	}
	if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives[0].Indices) != 48 {
		t.Fatalf("USDC mesh indices = %d, want 48", len(doc.Meshes[0].Primitives[0].Indices))
	}
	if len(doc.Animations) != 1 || len(doc.Animations[0].Channels) != 1 {
		t.Fatalf("USDC expected 1 animation with 1 channel, got %+v", doc.Animations)
	}
	sEnd := doc.Animations[0].Sample(1.0)[0]
	if !(math.Abs(float64(sEnd.Translation.X-5.0)) <= 1e-4) {
		t.Fatalf("USDC animation t=1 translation = %v, want (5,0,0)", sEnd.Translation)
	}

	// Also verify uppercase .USDC dispatch in LoadModelFS and USDC inside USDZ!
	usdz := makeTestZIP(t, []struct {
		name string
		data []byte
	}{
		{name: "model.usdc", data: usdc},
	})
	fsys := fstest.MapFS{
		"MODEL.USDC":  {Data: usdc},
		"PACKED.USDZ": {Data: usdz},
	}
	if _, err := gltf.LoadModelFS(fsys, "MODEL.USDC"); err != nil {
		t.Fatalf("LoadModelFS(MODEL.USDC): %v", err)
	}
	if _, err := gltf.LoadModelFS(fsys, "PACKED.USDZ"); err != nil {
		t.Fatalf("LoadModelFS(PACKED.USDZ with USDC): %v", err)
	}
}

func TestLoadUSDMalformedAndAdversarial(t *testing.T) {
	// Deeply nested prims (> 64 levels)
	var deep strings.Builder
	deep.WriteString("#usda 1.0\n")
	for range 80 {
		deep.WriteString("def Xform \"A\" {\n")
	}
	for range 80 {
		deep.WriteString("}\n")
	}

	// Truncated / malicious USDC headers
	badTOCCrate := make([]byte, 128)
	copy(badTOCCrate[:8], "PXR-USDC")
	badTOCCrate[8], badTOCCrate[9] = 0, 8
	binary.LittleEndian.PutUint64(badTOCCrate[16:24], 88)
	binary.LittleEndian.PutUint64(badTOCCrate[88:96], 0xFFFFFFFFFFFFFFFF) // giant section count

	// Path traversal inside USDZ
	traversalUSDA := `#usda 1.0
def Xform "Root" {
    def Material "M" {
        token outputs:surface.connect = </Root/M/S.outputs:surface>
        def Shader "S" {
            uniform token info:id = "UsdPreviewSurface"
            color3f inputs:diffuseColor.connect = </Root/M/T.outputs:rgb>
            token outputs:surface
        }
        def Shader "T" {
            uniform token info:id = "UsdUVTexture"
            asset inputs:file = @../secret.png@
            float3 outputs:rgb
        }
    }
    def Mesh "Mesh" {
        int[] faceVertexCounts = [3]
        int[] faceVertexIndices = [0, 1, 2]
        point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
        rel material:binding = </Root/M>
    }
}`
	traversalUSDZ := makeTestZIP(t, []struct {
		name string
		data []byte
	}{
		{name: "scene.usda", data: []byte(traversalUSDA)},
	})

	// ZIP with traversal entry name
	evilEntryUSDZ := makeTestZIP(t, []struct {
		name string
		data []byte
	}{
		{name: "../evil.usda", data: []byte("#usda 1.0\n")},
	})

	cases := []struct {
		name string
		data []byte
	}{
		{name: "empty", data: nil},
		{name: "garbage", data: []byte("not a usd file")},
		{name: "corrupted_zip", data: []byte("PK\x03\x04corrupt_zip_payload")},
		{name: "truncated_usdc", data: []byte("PXR-USDC\x00\x08\x00")},
		{name: "giant_usdc_toc", data: badTOCCrate},
		{name: "deep_nesting", data: []byte(deep.String())},
		{name: "nan_transform", data: []byte(`#usda 1.0
def Mesh "Bad" {
    double3 xformOp:translate = (nan, 0, 0)
    uniform token[] xformOpOrder = ["xformOp:translate"]
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
}`)},
		{name: "inf_points", data: []byte(`#usda 1.0
def Mesh "Bad" {
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(inf,0,0),(1,0,0),(0,1,0)]
}`)},
		{name: "oob_face_index", data: []byte(`#usda 1.0
def Mesh "Bad" {
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 999]
    point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
}`)},
		{name: "path_traversal_ref", data: traversalUSDZ},
		{name: "path_traversal_entry", data: evilEntryUSDZ},
		{name: "no_mesh_geometry", data: []byte("#usda 1.0\ndef Xform \"Empty\" {}\n")},
		{name: "deep_nested_tuple", data: []byte("#usda 1.0\ndef Mesh \"M\" {\n float3 x = " + strings.Repeat("(", 200) + "0,0,0" + strings.Repeat(")", 200) + "\n}\n")},
		{name: "extreme_translate_overflow", data: []byte(`#usda 1.0
def Mesh "M" {
    double3 xformOp:translate = (1e100, 0, 0)
    uniform token[] xformOpOrder = ["xformOp:translate"]
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
}`)},
		{name: "extreme_scale_overflow", data: []byte(`#usda 1.0
def Mesh "M" {
    double3 xformOp:scale = (1e100, 1, 1)
    uniform token[] xformOpOrder = ["xformOp:scale"]
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
}`)},
		{name: "extreme_anim_time_overflow", data: []byte(`#usda 1.0
def Mesh "M" {
    double3 xformOp:translate.timeSamples = { 0: (0,0,0), 1e100: (1,0,0) }
    uniform token[] xformOpOrder = ["xformOp:translate"]
    int[] faceVertexCounts = [3]
    int[] faceVertexIndices = [0, 1, 2]
    point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
}`)},
		{name: "cyclic_uv_texture_connect", data: []byte(`#usda 1.0
def Xform "Root" {
    def Material "Mat" {
        token outputs:surface.connect = </Root/Mat/Surf.outputs:surface>
        color3f inputs:a.connect = </Root/Mat.inputs:b>
        color3f inputs:b.connect = </Root/Mat.inputs:a>
        def Shader "Surf" {
            uniform token info:id = "UsdPreviewSurface"
            color3f inputs:diffuseColor.connect = </Root/Mat.inputs:a>
            token outputs:surface
        }
    }
    def Mesh "Tri" {
        int[] faceVertexCounts = [3]
        int[] faceVertexIndices = [0, 1, 2]
        point3f[] points = [(0,0,0),(1,0,0),(0,1,0)]
        rel material:binding = </Root/Mat>
    }
}`)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gltf.LoadUSDBytes(tc.data)
			if err == nil || doc != nil {
				t.Fatalf("case %q unexpectedly succeeded: doc=%v err=%v", tc.name, doc, err)
			}
		})
	}
}

func TestLoadUSDCRichTypesAndBounds(t *testing.T) {
	// Build a Crate 0.8.0 file exercising:
	// - empty inlined VtDictionary (payload=0, isInlined=true)
	// - multi-entry VtDictionary with non-trivial relOff (value payload before ValueRep)
	// - VtValue (crateTypeValue) with int64 relative offset
	// - asset[] array using StringIndex (different from TokenIndex!)
	// - Quatf[], Bool[], UChar[], TimeCode[], Matrix4d[] arrays
	// - huge uncompressed array count on tiny buffer (separate test case)
	buildRichCrate := func(hugePoints bool) []byte {
		var buf bytes.Buffer
		buf.Write(make([]byte, 88))
		writeU64 := func(v uint64) {
			var b [8]byte
			binary.LittleEndian.PutUint64(b[:], v)
			buf.Write(b[:])
		}
		writeI64 := func(v int64) { writeU64(uint64(v)) }
		writeU32 := func(v uint32) {
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], v)
			buf.Write(b[:])
		}
		writeF32 := func(v float32) { writeU32(math.Float32bits(v)) }
		writeF64 := func(v float64) { writeU64(math.Float64bits(v)) }

		tokens := []string{
			"",                  // 0
			"upAxis",            // 1
			"Y",                 // 2
			"specifier",         // 3
			"typeName",          // 4
			"Mesh",              // 5
			"Box",               // 6
			"points",            // 7
			"faceVertexCounts",  // 8
			"faceVertexIndices", // 9
			"default",           // 10
			"customData",        // 11
			"emptyDict",         // 12
			"wrappedVal",        // 13
			"assetArr",          // 14
			"quatArr",           // 15
			"boolArr",           // 16
			"ucharArr",          // 17
			"timeCodeArr",       // 18
			"matArr",            // 19
			"keyA",              // 20
			"keyB",              // 21
			"textures/a.png",    // 22
			"primChildren",      // 23
		}
		tokIdx := map[string]uint32{}
		for i, s := range tokens {
			tokIdx[s] = uint32(i)
		}
		// STRINGS table: string[0] -> token "keyA" (20), string[1] -> token "keyB" (21),
		// string[2] -> token "textures/a.png" (22). Notice StringIndex != TokenIndex!
		stringsTable := []uint32{tokIdx["keyA"], tokIdx["keyB"], tokIdx["textures/a.png"]}

		rootChildrenOff := uint64(buf.Len())
		writeU64(1)
		writeU32(tokIdx["Box"])

		pointsOff := uint64(buf.Len())
		if hugePoints {
			// Claim 10 million Vec3f points with only 12 bytes following -> must fail immediately!
			writeU64(10_000_000)
			writeF32(0)
			writeF32(0)
			writeF32(0)
		} else {
			writeU64(3)
			for _, p := range [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}} {
				writeF32(p[0])
				writeF32(p[1])
				writeF32(p[2])
			}
		}

		fvcOff := uint64(buf.Len())
		writeU64(1)
		writeU32(3)

		fviOff := uint64(buf.Len())
		writeU64(3)
		writeU32(0)
		writeU32(1)
		writeU32(2)

		// Multi-entry VtDictionary: 2 entries!
		// Entry 0: key=string[0]("keyA"), relOff=16 (8B out-of-line double payload at +8, ValueRep at +16)
		// Entry 1: key=string[1]("keyB") immediately at +24, relOff=8, inlined int=42 at +32
		dictOff := uint64(buf.Len())
		writeU64(2) // count
		// Entry 0
		writeU32(0) // StringIndex 0 -> "keyA"
		val0Start := uint64(buf.Len())
		writeI64(16) // relOff = 16 -> ValueRep at val0Start + 16
		dblPayloadOff := uint64(buf.Len())
		writeF64(3.5) // 8B out-of-line double between relOff and ValueRep!
		_ = val0Start
		writeU64(makeCrateValueRep(9, false, false, false, dblPayloadOff)) // Double out-of-line
		// Entry 1 immediately follows ValueRep of Entry 0!
		writeU32(1) // StringIndex 1 -> "keyB"
		writeI64(8) // relOff = 8 -> ValueRep immediately follows relOff
		writeU64(makeCrateValueRep(3, true, false, false, 42))

		// crateTypeValue (52): int64 relOff = 16 (skip 8B sentinel), then inlined int=7
		vtValOff := uint64(buf.Len())
		writeI64(16)
		writeU64(0xCAFEBABECAFEBABE) // sentinel
		writeU64(makeCrateValueRep(3, true, false, false, 7))

		// asset[] (12): 1 entry with StringIndex 2 -> "textures/a.png"
		assetArrOff := uint64(buf.Len())
		writeU64(1)
		writeU32(2) // StringIndex 2

		// Quatf[] (17): 1 entry (0, 0, 0, 1)
		quatArrOff := uint64(buf.Len())
		writeU64(1)
		writeF32(0)
		writeF32(0)
		writeF32(0)
		writeF32(1)

		// Bool[] (1): 2 entries
		boolArrOff := uint64(buf.Len())
		writeU64(2)
		buf.Write([]byte{1, 0})

		// UChar[] (2): 2 entries
		ucharArrOff := uint64(buf.Len())
		writeU64(2)
		buf.Write([]byte{7, 9})

		// TimeCode[] (56): 2 entries
		tcArrOff := uint64(buf.Len())
		writeU64(2)
		writeF64(0)
		writeF64(12)

		// Matrix4d[] (15): 1 entry (16 float64s)
		matArrOff := uint64(buf.Len())
		writeU64(1)
		for range 16 {
			writeF64(0)
		}

		type fEntry struct {
			tok uint32
			rep uint64
		}
		var fields []fEntry
		var fieldSets []uint32
		addFS := func(entries ...fEntry) uint32 {
			start := uint32(len(fieldSets))
			for _, fe := range entries {
				fi := uint32(len(fields))
				fields = append(fields, fe)
				fieldSets = append(fieldSets, fi)
			}
			fieldSets = append(fieldSets, ^uint32(0))
			return start
		}

		fsRoot := addFS(
			fEntry{tokIdx["upAxis"], makeCrateValueRep(11, true, false, false, uint64(tokIdx["Y"]))},
			fEntry{tokIdx["primChildren"], makeCrateValueRep(41, false, false, false, rootChildrenOff)},
			fEntry{tokIdx["emptyDict"], makeCrateValueRep(31, true, false, false, 0)}, // inlined empty VtDictionary!
			fEntry{tokIdx["customData"], makeCrateValueRep(31, false, false, false, dictOff)},
			fEntry{tokIdx["wrappedVal"], makeCrateValueRep(52, false, false, false, vtValOff)},
			fEntry{tokIdx["assetArr"], makeCrateValueRep(12, false, true, false, assetArrOff)},
			fEntry{tokIdx["quatArr"], makeCrateValueRep(17, false, true, false, quatArrOff)},
			fEntry{tokIdx["boolArr"], makeCrateValueRep(1, false, true, false, boolArrOff)},
			fEntry{tokIdx["ucharArr"], makeCrateValueRep(2, false, true, false, ucharArrOff)},
			fEntry{tokIdx["timeCodeArr"], makeCrateValueRep(56, false, true, false, tcArrOff)},
			fEntry{tokIdx["matArr"], makeCrateValueRep(15, false, true, false, matArrOff)},
		)
		fsBox := addFS(
			fEntry{tokIdx["specifier"], makeCrateValueRep(42, true, false, false, 0)},
			fEntry{tokIdx["typeName"], makeCrateValueRep(11, true, false, false, uint64(tokIdx["Mesh"]))},
		)
		fsPoints := addFS(fEntry{tokIdx["default"], makeCrateValueRep(24, false, true, false, pointsOff)})
		fsFVC := addFS(fEntry{tokIdx["default"], makeCrateValueRep(3, false, true, false, fvcOff)})
		fsFVI := addFS(fEntry{tokIdx["default"], makeCrateValueRep(3, false, true, false, fviOff)})

		type secRec struct {
			name        string
			start, size int64
		}
		var secs []secRec

		tokStart := int64(buf.Len())
		var rawTok bytes.Buffer
		for _, s := range tokens {
			rawTok.WriteString(s)
			rawTok.WriteByte(0)
		}
		compTok := encodeFastLZ4Literals(rawTok.Bytes())
		writeU64(uint64(len(tokens)))
		writeU64(uint64(rawTok.Len()))
		writeU64(uint64(len(compTok)))
		buf.Write(compTok)
		secs = append(secs, secRec{"TOKENS", tokStart, int64(buf.Len()) - tokStart})

		strStart := int64(buf.Len())
		writeU64(uint64(len(stringsTable)))
		for _, ti := range stringsTable {
			writeU32(ti)
		}
		secs = append(secs, secRec{"STRINGS", strStart, int64(buf.Len()) - strStart})

		fldStart := int64(buf.Len())
		writeU64(uint64(len(fields)))
		fToks := make([]int32, len(fields))
		var repsRaw bytes.Buffer
		for i, fe := range fields {
			fToks[i] = int32(fe.tok)
			var b8 [8]byte
			binary.LittleEndian.PutUint64(b8[:], fe.rep)
			repsRaw.Write(b8[:])
		}
		fTokComp := encodeCrateInts32(fToks)
		writeU64(uint64(len(fTokComp)))
		buf.Write(fTokComp)
		repsComp := encodeFastLZ4Literals(repsRaw.Bytes())
		writeU64(uint64(len(repsComp)))
		buf.Write(repsComp)
		secs = append(secs, secRec{"FIELDS", fldStart, int64(buf.Len()) - fldStart})

		fsStart := int64(buf.Len())
		writeU64(uint64(len(fieldSets)))
		fsSigned := make([]int32, len(fieldSets))
		for i, v := range fieldSets {
			fsSigned[i] = int32(v)
		}
		fsComp := encodeCrateInts32(fsSigned)
		writeU64(uint64(len(fsComp)))
		buf.Write(fsComp)
		secs = append(secs, secRec{"FIELDSETS", fsStart, int64(buf.Len()) - fsStart})

		pathStart := int64(buf.Len())
		pathIdxs := []int32{0, 1, 2, 3, 4}
		elemToks := []int32{0, int32(tokIdx["Box"]), -int32(tokIdx["points"]), -int32(tokIdx["faceVertexCounts"]), -int32(tokIdx["faceVertexIndices"])}
		jumps := []int32{-1, -1, 0, 0, -2}
		writeU64(uint64(len(pathIdxs)))
		writeU64(uint64(len(pathIdxs)))
		for _, arr := range [][]int32{pathIdxs, elemToks, jumps} {
			comp := encodeCrateInts32(arr)
			writeU64(uint64(len(comp)))
			buf.Write(comp)
		}
		secs = append(secs, secRec{"PATHS", pathStart, int64(buf.Len()) - pathStart})

		specStart := int64(buf.Len())
		specPaths := []int32{0, 1, 2, 3, 4}
		specFS := []int32{int32(fsRoot), int32(fsBox), int32(fsPoints), int32(fsFVC), int32(fsFVI)}
		specTypes := []int32{7, 6, 1, 1, 1}
		writeU64(uint64(len(specPaths)))
		for _, arr := range [][]int32{specPaths, specFS, specTypes} {
			comp := encodeCrateInts32(arr)
			writeU64(uint64(len(comp)))
			buf.Write(comp)
		}
		secs = append(secs, secRec{"SPECS", specStart, int64(buf.Len()) - specStart})

		tocOff := int64(buf.Len())
		writeU64(uint64(len(secs)))
		for _, s := range secs {
			var name [16]byte
			copy(name[:], s.name)
			buf.Write(name[:])
			writeI64(s.start)
			writeI64(s.size)
		}
		out := buf.Bytes()
		copy(out[0:8], "PXR-USDC")
		out[8], out[9], out[10] = 0, 8, 0
		binary.LittleEndian.PutUint64(out[16:24], uint64(tocOff))
		return out
	}

	doc, err := gltf.LoadUSDCBytes(buildRichCrate(false))
	if err != nil {
		t.Fatalf("LoadUSDCBytes rich crate: %v", err)
	}
	if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives[0].Indices) != 3 {
		t.Fatalf("unexpected mesh from rich crate: %+v", doc.Meshes)
	}

	if _, err := gltf.LoadUSDCBytes(buildRichCrate(true)); err == nil {
		t.Fatalf("expected truncated error for huge uncompressed USDC array count on tiny buffer")
	}
}

func TestLoadUSDARealWorldMetadataAndDeleteListOp(t *testing.T) {
	usda := `#usda 1.0
(
    upAxis = "Y"
    string[] customTags = ["hero", "v1"]
    subLayers = [
        @sub/materials.usda@ (offset = 10, scale = 2)
    ]
    relocates = {
        </OldPrim>: </Root>
    }
)

def Xform "Root" (
    prepend references = @ext.usd@</TargetPrim>
    append payload = [@p1.usd@</A> (offset = 1), @p2.usd@</B>]
)
{
    def Material "GoodMat" {
        token outputs:surface.connect = </Root/GoodMat/Surf.outputs:surface>
        def Shader "Surf" {
            uniform token info:id = "UsdPreviewSurface"
            color3f inputs:diffuseColor = (0.2, 0.8, 0.4)
            delete color3f inputs:diffuseColor.connect = </Root/GoodMat/NonExistent.outputs:rgb>
            token outputs:surface
        }
    }
    def Mesh "Tri" {
        int[] faceVertexCounts = [3]
        int[] faceVertexIndices = [0, 1, 2]
        point3f[] points = [(0,0,0), (1,0,0), (0,1,0)]
        normal3f[] primvars:normals = [(0,0,1), (0,0,1), (0,0,1)]
        texCoord2f[] primvars:st = [(0,0), (1,0), (0,1)]
        texCoord2f[] primvars:st1 = [(0,0), (0.5,0), (0,0.5)]
        rel material:binding = </Root/GoodMat>
        delete rel material:binding = </Root/DeletedMat>
    }
}
`
	subUSDA := `#usda 1.0
def Xform "Root" {
    def Material "SubMat" {
        token outputs:surface.connect = </Root/SubMat/Surf.outputs:surface>
        def Shader "Surf" {
            uniform token info:id = "UsdPreviewSurface"
            color3f inputs:diffuseColor.connect = </Root/SubMat/Tex.outputs:rgb>
            token outputs:surface
        }
        def Shader "Tex" {
            uniform token info:id = "UsdUVTexture"
            asset inputs:file = @albedo.png@
            float3 outputs:rgb
        }
    }
    def Mesh "SubTri" {
        int[] faceVertexCounts = [3]
        int[] faceVertexIndices = [0, 1, 2]
        point3f[] points = [(2,0,0), (3,0,0), (2,1,0)]
        rel material:binding = </Root/SubMat>
    }
}
`
	fsys := fstest.MapFS{
		"scene.usda":         {Data: []byte(usda)},
		"sub/materials.usda": {Data: []byte(subUSDA)},
		"sub/albedo.png":     {Data: makeTestPNGBytes(t, 120, 200, 80, 255)},
	}
	doc, err := gltf.LoadModelFS(fsys, "scene.usda")
	if err != nil {
		t.Fatalf("LoadModelFS real-world USDA + subdir subLayer: %v", err)
	}
	if len(doc.Meshes) != 2 {
		t.Fatalf("meshes = %d, want 2 (Tri + SubTri from subLayer)", len(doc.Meshes))
	}
	if len(doc.Images) != 1 {
		t.Fatalf("images = %d, want 1 (resolved from sub/albedo.png)", len(doc.Images))
	}
	// Verify delete rel did not override GoodMat binding, and primvars:st1 was loaded.
	foundTri := false
	for _, m := range doc.Meshes {
		if m.Name == "Tri" {
			foundTri = true
			prim := m.Primitives[0]
			if prim.Material < 0 || doc.Materials[prim.Material].Name != "GoodMat" {
				t.Fatalf("Tri material = %d, want GoodMat", prim.Material)
			}
			if len(prim.TexCoords1) != 3 {
				t.Fatalf("Tri TexCoords1 = %d, want 3", len(prim.TexCoords1))
			}
		}
	}
	if !foundTri {
		t.Fatalf("Tri mesh not found")
	}
}

func TestLoadUSDSubLayerCyclesAndAmplification(t *testing.T) {
	selfCycle := fstest.MapFS{
		"a.usda": {Data: []byte("#usda 1.0\n(\n subLayers = [@a.usda@]\n)\ndef Mesh \"M\" { int[] faceVertexCounts=[3] int[] faceVertexIndices=[0,1,2] point3f[] points=[(0,0,0),(1,0,0),(0,1,0)] }\n")},
	}
	if _, err := gltf.LoadModelFS(selfCycle, "a.usda"); err == nil {
		t.Fatalf("expected error on self-cyclic subLayer")
	}

	mutualCycle := fstest.MapFS{
		"a.usda": {Data: []byte("#usda 1.0\n(\n subLayers = [@b.usda@]\n)\ndef Mesh \"M\" { int[] faceVertexCounts=[3] int[] faceVertexIndices=[0,1,2] point3f[] points=[(0,0,0),(1,0,0),(0,1,0)] }\n")},
		"b.usda": {Data: []byte("#usda 1.0\n(\n subLayers = [@a.usda@]\n)\n")},
	}
	if _, err := gltf.LoadModelFS(mutualCycle, "a.usda"); err == nil {
		t.Fatalf("expected error on mutually cyclic subLayers")
	}

	// Exponential DAG amplification: 0 -> 1,1; 1 -> 2,2; ... 7 -> 8,8 (2^7 = 128 loads > 64 limit).
	amp := fstest.MapFS{}
	for i := range 8 {
		next := fmt.Sprintf("l%d.usda", i+1)
		body := fmt.Sprintf("#usda 1.0\n(\n subLayers = [@%s@, @%s@]\n)\n", next, next)
		if i == 0 {
			body += "def Mesh \"M\" { int[] faceVertexCounts=[3] int[] faceVertexIndices=[0,1,2] point3f[] points=[(0,0,0),(1,0,0),(0,1,0)] }\n"
		}
		amp[fmt.Sprintf("l%d.usda", i)] = &fstest.MapFile{Data: []byte(body)}
	}
	amp["l8.usda"] = &fstest.MapFile{Data: []byte("#usda 1.0\n")}
	if _, err := gltf.LoadModelFS(amp, "l0.usda"); err == nil {
		t.Fatalf("expected error on subLayer amplification exceeding limit")
	}
}

func TestLoadUSDPBRReviewFixes(t *testing.T) {
	// 1) Single-channel metallic (outputs:b) with non-zero scalar roughness=0.7 on a texture whose G=0!
	//    Must NOT take raw fast path (which would multiply 0.7 * 0 = 0); packed PNG must have G=255.
	// 2) NormalScale = 0.5 (scale=(1,1,2,1), bias=(-0.5,-0.5,-1,0)).
	// 3) OcclusionStrength = 0.5 (scale=(0.5,1,1,1), bias=(0.5,0,0,0)).
	// 4) UsdTransform2d with 90-degree rotation + scale + translation.
	// 5) UsdPrimvarReader_float2 varname="st1" -> TEXCOORD_1 (TexCoord == 1).
	metalZeroG := makeTestPNGBytes(t, 0, 0, 204, 255) // B=0.8, G=0!
	normPNG := makeTestPNGBytes(t, 128, 128, 255, 255)
	occPNG := makeTestPNGBytes(t, 255, 255, 255, 255)
	diffPNG := makeTestPNGBytes(t, 255, 255, 255, 255)

	// For glTF su=2, sv=3, ou=0.1, ov=0.2, r=90deg (pi/2):
	// USD tu = 0.1 + 3*sin(90) = 3.1, tv = 1 - 0.2 - 3*cos(90) = 0.8
	usda := `#usda 1.0
def Xform "Root" {
    def Material "Mat" {
        token outputs:surface.connect = </Root/Mat/Surf.outputs:surface>
        def Shader "Surf" {
            uniform token info:id = "UsdPreviewSurface"
            color3f inputs:diffuseColor.connect = </Root/Mat/Diff.outputs:rgb>
            float inputs:metallic.connect = </Root/Mat/Metal.outputs:b>
            float inputs:roughness = 0.7
            normal3f inputs:normal.connect = </Root/Mat/Norm.outputs:rgb>
            float inputs:occlusion.connect = </Root/Mat/Occ.outputs:r>
            token outputs:surface
        }
        def Shader "Reader1" {
            uniform token info:id = "UsdPrimvarReader_float2"
            token inputs:varname = "st1"
            float2 outputs:result
        }
        def Shader "Xfm" {
            uniform token info:id = "UsdTransform2d"
            float2 inputs:in.connect = </Root/Mat/Reader1.outputs:result>
            float inputs:rotation = 90
            float2 inputs:scale = (2, 3)
            float2 inputs:translation = (3.1, 0.8)
            float2 outputs:result
        }
        def Shader "Diff" {
            uniform token info:id = "UsdUVTexture"
            asset inputs:file = @diff.png@
            float2 inputs:st.connect = </Root/Mat/Xfm.outputs:result>
            float3 outputs:rgb
        }
        def Shader "Metal" {
            uniform token info:id = "UsdUVTexture"
            asset inputs:file = @metal.png@
            float outputs:b
        }
        def Shader "Norm" {
            uniform token info:id = "UsdUVTexture"
            asset inputs:file = @norm.png@
            float4 inputs:scale = (1, 1, 2, 1)
            float4 inputs:bias = (-0.5, -0.5, -1, 0)
            float3 outputs:rgb
        }
        def Shader "Occ" {
            uniform token info:id = "UsdUVTexture"
            asset inputs:file = @occ.png@
            float4 inputs:scale = (0.5, 1, 1, 1)
            float4 inputs:bias = (0.5, 0, 0, 0)
            float outputs:r
        }
    }
    def Mesh "Quad" {
        int[] faceVertexCounts = [3]
        int[] faceVertexIndices = [0, 1, 2]
        point3f[] points = [(0,0,0), (1,0,0), (0,1,0)]
        texCoord2f[] primvars:st = [(0,0), (1,0), (0,1)]
        texCoord2f[] primvars:st1 = [(0,0), (1,0), (0,1)]
        rel material:binding = </Root/Mat>
    }
}
`
	usdz := makeTestZIP(t, []struct {
		name string
		data []byte
	}{
		{name: "scene.usda", data: []byte(usda)},
		{name: "diff.png", data: diffPNG},
		{name: "metal.png", data: metalZeroG},
		{name: "norm.png", data: normPNG},
		{name: "occ.png", data: occPNG},
	})
	doc, err := gltf.LoadUSDZBytes(usdz)
	if err != nil {
		t.Fatalf("LoadUSDZBytes: %v", err)
	}
	mat := doc.Materials[0]
	if !(math.Abs(float64(mat.RoughnessFactor-0.7)) <= 1e-4) {
		t.Fatalf("RoughnessFactor = %v, want 0.7", mat.RoughnessFactor)
	}
	if mat.MetallicRoughnessTexture == nil {
		t.Fatalf("expected MetallicRoughnessTexture")
	}
	mrTex := doc.Textures[mat.MetallicRoughnessTexture.TextureIndex]
	decImg, err := doc.DecodeImage(mrTex.Source)
	if err != nil {
		t.Fatalf("DecodeImage packed MR image: %v", err)
	}
	px := color.NRGBAModel.Convert(decImg.At(0, 0)).(color.NRGBA)
	if px.G != 255 || px.B != 204 {
		t.Fatalf("packed MR pixel = (R=%d G=%d B=%d), want G=255 B=204", px.R, px.G, px.B)
	}

	if mat.NormalTexture == nil || !(math.Abs(float64(mat.NormalTexture.Scale-0.5)) <= 1e-4) {
		t.Fatalf("NormalTexture = %+v, want Scale=0.5", mat.NormalTexture)
	}
	if mat.OcclusionTexture == nil || !(math.Abs(float64(mat.OcclusionTexture.Strength-0.5)) <= 1e-4) {
		t.Fatalf("OcclusionTexture = %+v, want Strength=0.5", mat.OcclusionTexture)
	}
	if mat.BaseColorTexture == nil {
		t.Fatalf("expected BaseColorTexture")
	}
	if mat.BaseColorTexture.TexCoord != 1 {
		t.Fatalf("BaseColorTexture.TexCoord = %d, want 1 (from st1)", mat.BaseColorTexture.TexCoord)
	}
	tr := mat.BaseColorTexture.Transform
	if tr == nil {
		t.Fatalf("expected KHR_texture_transform on BaseColorTexture")
	}
	if !(math.Abs(float64(tr.Offset[0]-0.1)) <= 1e-4) || !(math.Abs(float64(tr.Offset[1]-0.2)) <= 1e-4) {
		t.Fatalf("transform Offset = %v, want [0.1, 0.2]", tr.Offset)
	}
	if !(math.Abs(float64(tr.Scale[0]-2)) <= 1e-4) || !(math.Abs(float64(tr.Scale[1]-3)) <= 1e-4) {
		t.Fatalf("transform Scale = %v, want [2, 3]", tr.Scale)
	}
	if !(math.Abs(float64(tr.Rotation-float32(math.Pi/2))) <= 1e-4) {
		t.Fatalf("transform Rotation = %v, want pi/2", tr.Rotation)
	}
}
