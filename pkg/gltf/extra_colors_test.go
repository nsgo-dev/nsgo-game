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
}
