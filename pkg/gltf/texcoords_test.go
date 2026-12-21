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

// texCoordsTriangle returns a glTF triangle whose primitive has the UV sets named in sets, TEXCOORD_n holding (n, v) for vertex v.
func texCoordsTriangle(sets ...int) string {
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	put(0, 0, 0, 1, 0, 0, 0, 1, 0)
	attrs := []string{`"POSITION":0`}
	accessors := []string{`{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]}`}
	views := []string{`{"buffer":0,"byteOffset":0,"byteLength":36}`}
	for i, set := range sets {
		off := bin.Len()
		for v := range 3 {
			put(float32(set), float32(v))
		}
		attrs = append(attrs, fmt.Sprintf(`"TEXCOORD_%d":%d`, set, i+1))
		accessors = append(accessors, fmt.Sprintf(`{"bufferView":%d,"componentType":5126,"count":3,"type":"VEC2"}`, i+1))
		views = append(views, fmt.Sprintf(`{"buffer":0,"byteOffset":%d,"byteLength":24}`, off))
	}
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	return fmt.Sprintf(`{"asset":{"version":"2.0"},"meshes":[{"primitives":[{"attributes":{%s}}]}],"accessors":[%s],"bufferViews":[%s],"buffers":[{"byteLength":%d,"uri":%q}]}`,
		strings.Join(attrs, ","), strings.Join(accessors, ","), strings.Join(views, ","), bin.Len(), uri)
}

func texCoordsSet(set int) []math3d.Vec2 {
	return []math3d.Vec2{{X: float32(set)}, {X: float32(set), Y: 1}, {X: float32(set), Y: 2}}
}

// TestLoadDecodesEveryTexCoordSet checks that Load decodes TEXCOORD_0 to TEXCOORD_3 into Primitive.TexCoords in order, with TexCoords0 and TexCoords1 sharing the first two, and that PrimitiveTexCoords returns the loaded sets (#4075).
func TestLoadDecodesEveryTexCoordSet(t *testing.T) {
	doc, err := gltf.Load([]byte(texCoordsTriangle(0, 1, 2, 3)), nil)
	if err != nil {
		t.Fatal(err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.TexCoords) != 4 {
		t.Fatalf("TexCoords has %d sets, want 4", len(prim.TexCoords))
	}
	for set, uv := range prim.TexCoords {
		if !slices.Equal(uv, texCoordsSet(set)) {
			t.Fatalf("TexCoords[%d] = %v, want %v", set, uv, texCoordsSet(set))
		}
		got, err := doc.PrimitiveTexCoords(prim, set)
		if err != nil || &got[0] != &uv[0] {
			t.Fatalf("PrimitiveTexCoords(%d) = %v, %v, want the loaded set", set, got, err)
		}
	}
	if &prim.TexCoords[0][0] != &prim.TexCoords0[0] || &prim.TexCoords[1][0] != &prim.TexCoords1[0] {
		t.Fatal("TexCoords[0] and TexCoords[1] do not share TexCoords0 and TexCoords1")
	}
}

// TestLoadStopsTexCoordsAtGap checks that Primitive.TexCoords ends at the first missing UV set, as glTF numbers them without gaps, while PrimitiveTexCoords still decodes a set after the gap on demand (#4075).
func TestLoadStopsTexCoordsAtGap(t *testing.T) {
	doc, err := gltf.Load([]byte(texCoordsTriangle(0, 2)), nil)
	if err != nil {
		t.Fatal(err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.TexCoords) != 1 || !slices.Equal(prim.TexCoords[0], texCoordsSet(0)) {
		t.Fatalf("TexCoords = %v, want TEXCOORD_0 only", prim.TexCoords)
	}
	got, err := doc.PrimitiveTexCoords(prim, 2)
	if err != nil || !slices.Equal(got, texCoordsSet(2)) {
		t.Fatalf("PrimitiveTexCoords(2) = %v, %v, want %v", got, err, texCoordsSet(2))
	}

	doc, err = gltf.Load([]byte(texCoordsTriangle(1)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if prim := doc.Meshes[0].Primitives[0]; prim.TexCoords != nil || !slices.Equal(prim.TexCoords1, texCoordsSet(1)) {
		t.Fatalf("TexCoords = %v, TexCoords1 = %v, want no TexCoords without TEXCOORD_0", prim.TexCoords, prim.TexCoords1)
	}
}

// TestLoadRefusesNonFiniteExtraTexCoords checks that a NaN in TEXCOORD_2 fails Load as one in TEXCOORD_0 does (#4075).
func TestLoadRefusesNonFiniteExtraTexCoords(t *testing.T) {
	src := texCoordsTriangle(0, 1, 2)
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	put(0, 0, 0, 1, 0, 0, 0, 1, 0)
	for set := range 3 {
		for v := range 3 {
			x := float32(set)
			if set == 2 && v == 1 {
				x = float32(math.NaN())
			}
			put(x, float32(v))
		}
	}
	start := strings.Index(src, "base64,") + len("base64,")
	end := start + strings.Index(src[start:], `"`)
	src = src[:start] + base64.StdEncoding.EncodeToString(bin.Bytes()) + src[end:]
	if _, err := gltf.Load([]byte(src), nil); err == nil || !strings.Contains(err.Error(), "TEXCOORD") {
		t.Fatalf("Load with a NaN TEXCOORD_2 = %v, want a TEXCOORD error", err)
	}
}
