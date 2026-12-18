package gltf_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// TestLoadDecodesCustomAttributes checks that Load decodes a primitive's underscore-prefixed SCALAR to VEC4 attributes into Primitive.Custom, unpacking normalized integers, and leaves matrix and unprefixed ones in Attributes only (#4030).
func TestLoadDecodesCustomAttributes(t *testing.T) {
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	put(0, 0, 0, 1, 0, 0, 0, 1, 0) // POSITION
	put(0.25, -1, 8)               // _MASK
	for _, v := range []uint16{0, 65535, 32768} {
		_ = binary.Write(&bin, binary.LittleEndian, v)
		_ = binary.Write(&bin, binary.LittleEndian, uint16(0))
	} // _SHADE, padded to a 4-byte stride
	put(make([]float32, 12)...) // _BLOCK (MAT2) and FOO
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	src := fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":{"POSITION":0,"_MASK":1,"_SHADE":2,"_BLOCK":3,"FOO":1}}]}],
"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},{"bufferView":1,"componentType":5126,"count":3,"type":"SCALAR"},{"bufferView":2,"componentType":5123,"normalized":true,"count":3,"type":"SCALAR"},{"bufferView":3,"componentType":5126,"count":3,"type":"MAT2"}],
"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":36},{"buffer":0,"byteOffset":36,"byteLength":12},{"buffer":0,"byteOffset":48,"byteLength":12,"byteStride":4},{"buffer":0,"byteOffset":60,"byteLength":48}],
"buffers":[{"byteLength":108,"uri":%q}]}`, uri)
	doc, err := gltf.Load([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	custom := doc.Meshes[0].Primitives[0].Custom
	if len(custom) != 2 {
		t.Fatalf("Custom = %+v, want _MASK and _SHADE only", custom)
	}
	if got := custom["_MASK"]; got.ComponentType != gltf.ComponentFloat || got.Normalized || got.Components != 1 || !slices.Equal(got.Data, []float32{0.25, -1, 8}) {
		t.Fatalf("_MASK = %+v", got)
	}
	if got := custom["_SHADE"]; got.ComponentType != gltf.ComponentUnsignedShort || !got.Normalized || got.Components != 1 || !slices.Equal(got.Data, []float32{0, 1, 32768.0 / 65535}) {
		t.Fatalf("_SHADE = %+v", got)
	}
}
