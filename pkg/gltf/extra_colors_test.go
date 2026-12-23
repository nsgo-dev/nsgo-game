package gltf_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// TestLoadDecodesExtraColors checks that Load decodes COLOR_0, COLOR_1 and COLOR_2 (VEC3/VEC4, FLOAT and normalized UNSIGNED_BYTE / UNSIGNED_SHORT) into Primitive.Colors while keeping Colors0 equal to Colors[0], and rejects invalid types, count mismatches and non-finite values in COLOR_1 (#4853).
func TestLoadDecodesExtraColors(t *testing.T) {
	var bin bytes.Buffer
	putF32 := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	// 0: POSITION (3 VEC3 float = 36 bytes, off 0)
	putF32(0, 0, 0, 1, 0, 0, 0, 1, 0)
	// 1: COLOR_0 (3 VEC4 float = 48 bytes, off 36)
	c0 := []math3d.Vec4{
		{X: 1, Y: 0.25, Z: 0, W: 0.75},
		{X: 0, Y: 1, Z: 0.5, W: 1},
		{X: 0.25, Y: 0.5, Z: 1, W: 0.5},
	}
	for _, c := range c0 {
		putF32(c.X, c.Y, c.Z, c.W)
	}
	// 2: COLOR_1 (3 VEC3 UNSIGNED_BYTE normalized, padded to 4-byte stride = 12 bytes, off 84)
	c1Raw := [][3]uint8{{255, 0, 128}, {0, 255, 64}, {64, 128, 255}}
	for _, c := range c1Raw {
		bin.Write([]byte{c[0], c[1], c[2], 0})
	}
	// 3: COLOR_2 (3 VEC4 UNSIGNED_SHORT normalized = 24 bytes, off 96)
	c2Raw := [][4]uint16{{65535, 0, 32768, 65535}, {0, 65535, 0, 32768}, {16384, 32768, 49152, 65535}}
	for _, c := range c2Raw {
		for _, v := range c {
			_ = binary.Write(&bin, binary.LittleEndian, v)
		}
	}

	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	src := fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":{"POSITION":0,"COLOR_0":1,"COLOR_1":2,"COLOR_2":3}}]}],
"accessors":[
  {"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
  {"bufferView":1,"componentType":5126,"count":3,"type":"VEC4"},
  {"bufferView":2,"componentType":5121,"normalized":true,"count":3,"type":"VEC3"},
  {"bufferView":3,"componentType":5123,"normalized":true,"count":3,"type":"VEC4"}
],
"bufferViews":[
  {"buffer":0,"byteOffset":0,"byteLength":36},
  {"buffer":0,"byteOffset":36,"byteLength":48},
  {"buffer":0,"byteOffset":84,"byteLength":12,"byteStride":4},
  {"buffer":0,"byteOffset":96,"byteLength":24}
],
"buffers":[{"byteLength":%d,"uri":%q}]}`, bin.Len(), uri)

	doc, err := gltf.Load([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.Colors) != 3 {
		t.Fatalf("len(prim.Colors) = %d, want 3", len(prim.Colors))
	}
	if !slices.Equal(prim.Colors0, c0) || !slices.Equal(prim.Colors[0], c0) {
		t.Fatalf("COLOR_0 = %v, want %v", prim.Colors[0], c0)
	}
	for i, raw := range c1Raw {
		want := math3d.Vec4{X: float32(raw[0]) / 255, Y: float32(raw[1]) / 255, Z: float32(raw[2]) / 255, W: 1}
		if prim.Colors[1][i] != want {
			t.Fatalf("COLOR_1[%d] = %v, want %v", i, prim.Colors[1][i], want)
		}
	}
	for i, raw := range c2Raw {
		want := math3d.Vec4{
			X: float32(raw[0]) / 65535,
			Y: float32(raw[1]) / 65535,
			Z: float32(raw[2]) / 65535,
			W: float32(raw[3]) / 65535,
		}
		if prim.Colors[2][i] != want {
			t.Fatalf("COLOR_2[%d] = %v, want %v", i, prim.Colors[2][i], want)
		}
	}

	// Count mismatch between COLOR_1 and POSITION returns an error mentioning COLOR_1.
	badCount := fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":{"POSITION":0,"COLOR_0":1,"COLOR_1":2}}]}],
"accessors":[
  {"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
  {"bufferView":1,"componentType":5126,"count":3,"type":"VEC4"},
  {"bufferView":2,"componentType":5121,"normalized":true,"count":2,"type":"VEC3"}
],
"bufferViews":[
  {"buffer":0,"byteOffset":0,"byteLength":36},
  {"buffer":0,"byteOffset":36,"byteLength":48},
  {"buffer":0,"byteOffset":84,"byteLength":8,"byteStride":4}
],
"buffers":[{"byteLength":%d,"uri":%q}]}`, bin.Len(), uri)
	if _, err := gltf.Load([]byte(badCount), nil); err == nil || !strings.Contains(err.Error(), "COLOR_1") {
		t.Fatalf("count mismatch error = %v, want error mentioning COLOR_1", err)
	}

	// Invalid accessor type (VEC2) for COLOR_1 returns an error mentioning COLOR_1.
	badType := fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":{"POSITION":0,"COLOR_0":1,"COLOR_1":2}}]}],
"accessors":[
  {"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
  {"bufferView":1,"componentType":5126,"count":3,"type":"VEC4"},
  {"bufferView":2,"componentType":5126,"count":3,"type":"VEC2"}
],
"bufferViews":[
  {"buffer":0,"byteOffset":0,"byteLength":36},
  {"buffer":0,"byteOffset":36,"byteLength":48},
  {"buffer":0,"byteOffset":36,"byteLength":24}
],
"buffers":[{"byteLength":%d,"uri":%q}]}`, bin.Len(), uri)
	if _, err := gltf.Load([]byte(badType), nil); err == nil || !strings.Contains(err.Error(), "COLOR_1") {
		t.Fatalf("bad type error = %v, want error mentioning COLOR_1", err)
	}
}

// TestLoadDecodesMAT4CustomAttribute checks that Load decodes an underscore-prefixed MAT4 custom attribute into Primitive.Custom as 16 column-major float32 values per vertex and rejects count mismatches against POSITION (#4853).
func TestLoadDecodesMAT4CustomAttribute(t *testing.T) {
	var bin bytes.Buffer
	putF32 := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	putF32(0, 0, 0, 1, 0, 0, 0, 1, 0) // POSITION: 36 bytes
	mats := make([]float32, 3*16)
	for i := range mats {
		mats[i] = float32(i+1) * 0.5
	}
	putF32(mats...) // _XFORM: 192 bytes

	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	src := fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":{"POSITION":0,"_XFORM":1}}]}],
"accessors":[
  {"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
  {"bufferView":1,"componentType":5126,"count":3,"type":"MAT4"}
],
"bufferViews":[
  {"buffer":0,"byteOffset":0,"byteLength":36},
  {"buffer":0,"byteOffset":36,"byteLength":192}
],
"buffers":[{"byteLength":%d,"uri":%q}]}`, bin.Len(), uri)

	doc, err := gltf.Load([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := doc.Meshes[0].Primitives[0].Custom["_XFORM"]
	if !ok {
		t.Fatalf("missing _XFORM in Primitive.Custom: %+v", doc.Meshes[0].Primitives[0].Custom)
	}
	if got.ComponentType != gltf.ComponentFloat || got.Normalized || got.Components != 16 || !slices.Equal(got.Data, mats) {
		t.Fatalf("_XFORM = %+v, want 16-component float matching mats", got)
	}

	// Count mismatch between _XFORM and POSITION returns a clear error.
	badCount := fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":{"POSITION":0,"_XFORM":1}}]}],
"accessors":[
  {"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
  {"bufferView":1,"componentType":5126,"count":2,"type":"MAT4"}
],
"bufferViews":[
  {"buffer":0,"byteOffset":0,"byteLength":36},
  {"buffer":0,"byteOffset":36,"byteLength":128}
],
"buffers":[{"byteLength":%d,"uri":%q}]}`, bin.Len(), uri)
	if _, err := gltf.Load([]byte(badCount), nil); err == nil || !strings.Contains(err.Error(), "_XFORM") {
		t.Fatalf("MAT4 count mismatch error = %v, want error mentioning _XFORM", err)
	}

	// Exporting a MAT4-bearing Document (e.g. via ExportPLY) must pass validateExportPrimitive.
	doc.Scenes = []gltf.Scene{{Roots: []int{0}}}
	doc.Scene = 0
	doc.Nodes = []gltf.Node{{Parent: -1, Mesh: 0, Skin: -1, Camera: -1, Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}, Rotation: math3d.QuatIdentity(), WorldMatrix: math3d.Mat4Identity()}}
	plyBytes, err := gltf.ExportPLY(doc, gltf.PLYExportOptions{Format: gltf.PLYASCII})
	if err != nil {
		t.Fatalf("ExportPLY with MAT4 custom attribute: %v", err)
	}
	if !strings.Contains(string(plyBytes), "property float XFORM_0") || !strings.Contains(string(plyBytes), "property float XFORM_15") {
		t.Fatalf("ExportPLY output missing MAT4 columns:\n%s", string(plyBytes))
	}
}

// TestLoadExtraColorsEdgeCases checks NaN/Inf rejection in COLOR_1, gap handling (COLOR_0 + COLOR_2 without COLOR_1), leading-zero suffix ignored (COLOR_01), and EXT_mesh_gpu_instancing MAT4 decoding (#4853).
func TestLoadExtraColorsEdgeCases(t *testing.T) {
	makeDoc := func(color1Vals []float32, attrsJSON string) ([]byte, error) {
		var bin bytes.Buffer
		putF32 := func(vs ...float32) {
			for _, v := range vs {
				_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
			}
		}
		putF32(0, 0, 0, 1, 0, 0, 0, 1, 0)          // 0: POSITION (36B, off 0)
		putF32(1, 0, 0, 1, 0, 1, 0, 1, 0, 0, 1, 1) // 1: COLOR_0 (48B, off 36)
		putF32(color1Vals...)                      // 2: extra color (48B, off 84)
		uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
		src := fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":%s}]}],
"accessors":[
  {"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
  {"bufferView":1,"componentType":5126,"count":3,"type":"VEC4"},
  {"bufferView":2,"componentType":5126,"count":3,"type":"VEC4"}
],
"bufferViews":[
  {"buffer":0,"byteOffset":0,"byteLength":36},
  {"buffer":0,"byteOffset":36,"byteLength":48},
  {"buffer":0,"byteOffset":84,"byteLength":48}
],
"buffers":[{"byteLength":%d,"uri":%q}]}`, attrsJSON, bin.Len(), uri)
		return []byte(src), nil
	}

	// NaN and +Inf in COLOR_1 must be rejected.
	for _, tc := range []struct {
		name string
		bad  float32
	}{
		{"NaN", float32(math.NaN())},
		{"Inf", float32(math.Inf(1))},
	} {
		vals := []float32{1, 0, 0, 1, tc.bad, 1, 0, 1, 0, 0, 1, 1}
		src, _ := makeDoc(vals, `{"POSITION":0,"COLOR_0":1,"COLOR_1":2}`)
		if _, err := gltf.Load(src, nil); err == nil || !strings.Contains(err.Error(), "COLOR_1") {
			t.Fatalf("%s in COLOR_1: err = %v, want error mentioning COLOR_1", tc.name, err)
		}
	}

	// Gap (COLOR_0 + COLOR_2 without COLOR_1) stops at COLOR_0.
	validVals := []float32{0.1, 0.2, 0.3, 1, 0.4, 0.5, 0.6, 1, 0.7, 0.8, 0.9, 1}
	gapSrc, _ := makeDoc(validVals, `{"POSITION":0,"COLOR_0":1,"COLOR_2":2}`)
	gapDoc, err := gltf.Load(gapSrc, nil)
	if err != nil {
		t.Fatalf("gap load failed: %v", err)
	}
	if len(gapDoc.Meshes[0].Primitives[0].Colors) != 1 {
		t.Fatalf("gap len(Colors) = %d, want 1", len(gapDoc.Meshes[0].Primitives[0].Colors))
	}

	// Leading-zero suffix COLOR_01 is ignored (not decoded as COLOR_1).
	lzSrc, _ := makeDoc(validVals, `{"POSITION":0,"COLOR_0":1,"COLOR_01":2}`)
	lzDoc, err := gltf.Load(lzSrc, nil)
	if err != nil {
		t.Fatalf("leading-zero load failed: %v", err)
	}
	if len(lzDoc.Meshes[0].Primitives[0].Colors) != 1 {
		t.Fatalf("COLOR_01 len(Colors) = %d, want 1", len(lzDoc.Meshes[0].Primitives[0].Colors))
	}

	// EXT_mesh_gpu_instancing with MAT4 custom attribute decodes 16 floats per instance.
	var ibin bytes.Buffer
	putF32 := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&ibin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	putF32(0, 0, 0, 1, 0, 0, 0, 1, 0) // 0: POSITION (36B, off 0)
	putF32(1, 2, 3, 4, 5, 6)          // 1: TRANSLATION for 2 instances (24B, off 36)
	instMats := make([]float32, 2*16)
	for i := range instMats {
		instMats[i] = float32(i+1) * 0.25
	}
	putF32(instMats...) // 2: _INST_XFORM MAT4 for 2 instances (128B, off 60)
	iuri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(ibin.Bytes())
	isrc := fmt.Sprintf(`{"asset":{"version":"2.0"},"extensionsUsed":["EXT_mesh_gpu_instancing"],
"scene":0,"scenes":[{"nodes":[0]}],
"nodes":[{"mesh":0,"extensions":{"EXT_mesh_gpu_instancing":{"attributes":{"TRANSLATION":1,"_INST_XFORM":2}}}}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],
"accessors":[
  {"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
  {"bufferView":1,"componentType":5126,"count":2,"type":"VEC3"},
  {"bufferView":2,"componentType":5126,"count":2,"type":"MAT4"}
],
"bufferViews":[
  {"buffer":0,"byteOffset":0,"byteLength":36},
  {"buffer":0,"byteOffset":36,"byteLength":24},
  {"buffer":0,"byteOffset":60,"byteLength":128}
],
"buffers":[{"byteLength":%d,"uri":%q}]}`, ibin.Len(), iuri)
	idoc, err := gltf.Load([]byte(isrc), nil)
	if err != nil {
		t.Fatalf("instancing MAT4 load failed: %v", err)
	}
	in := idoc.Nodes[0].Instances
	if in == nil {
		t.Fatal("missing Node.Instances")
	}
	gotInst, ok := in.Custom["_INST_XFORM"]
	if !ok || gotInst.Components != 16 || !slices.Equal(gotInst.Data, instMats) {
		t.Fatalf("instance _INST_XFORM = %+v, want 16-component float matching instMats", gotInst)
	}
}
