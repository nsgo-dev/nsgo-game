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

// instancingDoc returns a glTF document with one triangle mesh whose node 0 carries an EXT_mesh_gpu_instancing extension with the given attributes JSON over three instances, listed in extensionsRequired, and a mesh-less node 1 carrying the same extension. Its buffer holds, in order: the triangle's positions (accessor 0), three float translations (1), three normalized SHORT rotations (2), three float scales (3), three normalized UNSIGNED_BYTE RGBA colors (4), three float IDs (5), three normalized UNSIGNED_BYTE rotations (6) and two float translations (7).
func instancingDoc(attributes string) []byte {
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	put(0, 0, 0, 1, 0, 0, 0, 1, 0)                                                        // POSITION, 36 bytes at 0
	put(1, 2, 3, -4, 5, 6, 7, 8, -9)                                                      // TRANSLATION, 36 bytes at 36
	for _, q := range [][4]int16{{0, 0, 0, 32767}, {32767, 0, 0, 0}, {0, 0, -32767, 0}} { // ROTATION, 24 bytes at 72
		for _, c := range q {
			_ = binary.Write(&bin, binary.LittleEndian, c)
		}
	}
	put(1, 1, 1, 2, 2, 2, 0.5, -1, 3)                               // SCALE, 36 bytes at 96
	bin.Write([]byte{255, 0, 0, 255, 0, 255, 0, 128, 0, 0, 255, 0}) // _COLOR, 12 bytes at 132
	put(10, 20, 30)                                                 // _ID, 12 bytes at 144
	bin.Write([]byte{0, 0, 0, 255, 0, 0, 0, 255, 0, 0, 0, 255})     // ROTATION as UNSIGNED_BYTE, 12 bytes at 156
	put(1, 2, 3, 4, 5, 6)                                           // two translations, 24 bytes at 168
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	return []byte(fmt.Sprintf(`{"asset":{"version":"2.0"},"extensionsUsed":["EXT_mesh_gpu_instancing"],"extensionsRequired":["EXT_mesh_gpu_instancing"],
"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],
"nodes":[{"mesh":0,"extensions":{"EXT_mesh_gpu_instancing":{"attributes":%s}}},{"extensions":{"EXT_mesh_gpu_instancing":{"attributes":%s}}}],
"scenes":[{"nodes":[0,1]}],
"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3","min":[0,0,0],"max":[1,1,0]},
{"bufferView":1,"componentType":5126,"count":3,"type":"VEC3"},
{"bufferView":2,"componentType":5122,"normalized":true,"count":3,"type":"VEC4"},
{"bufferView":3,"componentType":5126,"count":3,"type":"VEC3"},
{"bufferView":4,"componentType":5121,"normalized":true,"count":3,"type":"VEC4"},
{"bufferView":5,"componentType":5126,"count":3,"type":"SCALAR"},
{"bufferView":6,"componentType":5121,"normalized":true,"count":3,"type":"VEC4"},
{"bufferView":7,"componentType":5126,"count":2,"type":"VEC3"}],
"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":36},{"buffer":0,"byteOffset":36,"byteLength":36},{"buffer":0,"byteOffset":72,"byteLength":24},{"buffer":0,"byteOffset":96,"byteLength":36},{"buffer":0,"byteOffset":132,"byteLength":12},{"buffer":0,"byteOffset":144,"byteLength":12},{"buffer":0,"byteOffset":156,"byteLength":12},{"buffer":0,"byteOffset":168,"byteLength":24}],
"buffers":[{"byteLength":%d,"uri":%q}]}`, attributes, attributes, bin.Len(), uri))
}

// TestLoadMeshGPUInstancing checks that Load accepts EXT_mesh_gpu_instancing in extensionsRequired and decodes a mesh node's TRANSLATION, normalized ROTATION, SCALE and underscore-prefixed instance attributes into Node.Instances, leaving a mesh-less node without instances (#4078).
func TestLoadMeshGPUInstancing(t *testing.T) {
	doc, err := gltf.Load(instancingDoc(`{"TRANSLATION":1,"ROTATION":2,"SCALE":3,"_COLOR":4,"_ID":5,"FOO":5}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Nodes[1].Instances != nil {
		t.Fatalf("mesh-less node Instances = %+v, want nil", doc.Nodes[1].Instances)
	}
	in := doc.Nodes[0].Instances
	if in == nil || in.Count != 3 {
		t.Fatalf("Instances = %+v, want 3 instances", in)
	}
	if want := []math3d.Vec3{{X: 1, Y: 2, Z: 3}, {X: -4, Y: 5, Z: 6}, {X: 7, Y: 8, Z: -9}}; !slices.Equal(in.Translations, want) {
		t.Fatalf("Translations = %v, want %v", in.Translations, want)
	}
	if want := []math3d.Quat{{W: 1}, {X: 1}, {Z: -1}}; !slices.Equal(in.Rotations, want) {
		t.Fatalf("Rotations = %v, want %v", in.Rotations, want)
	}
	if want := []math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 2, Y: 2, Z: 2}, {X: 0.5, Y: -1, Z: 3}}; !slices.Equal(in.Scales, want) {
		t.Fatalf("Scales = %v, want %v", in.Scales, want)
	}
	if got := in.Transform(1); got.Pos != (math3d.Vec3{X: -4, Y: 5, Z: 6}) || got.Rot != (math3d.Quat{X: 1}) || got.Scale != (math3d.Vec3{X: 2, Y: 2, Z: 2}) {
		t.Fatalf("Transform(1) = %+v", got)
	}
	if len(in.Custom) != 2 {
		t.Fatalf("Custom = %+v, want _COLOR and _ID only", in.Custom)
	}
	color := in.Custom["_COLOR"]
	if color.ComponentType != gltf.ComponentUnsignedByte || !color.Normalized || color.Components != 4 || !slices.Equal(color.Data, []float32{1, 0, 0, 1, 0, 1, 0, 128.0 / 255, 0, 0, 1, 0}) {
		t.Fatalf("_COLOR = %+v", color)
	}
	if id := in.Custom["_ID"]; id.Components != 1 || !slices.Equal(id.Data, []float32{10, 20, 30}) {
		t.Fatalf("_ID = %+v", id)
	}
	if in.Attributes["FOO"] != 5 || in.Attributes["TRANSLATION"] != 1 || len(in.Attributes) != 6 {
		t.Fatalf("Attributes = %v", in.Attributes)
	}
}

// TestLoadMeshGPUInstancingDefaults checks that the attributes an EXT_mesh_gpu_instancing extension leaves out stay nil and default to the identity in Transform (#4078).
func TestLoadMeshGPUInstancingDefaults(t *testing.T) {
	doc, err := gltf.Load(instancingDoc(`{"_ID":5}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	in := doc.Nodes[0].Instances
	if in == nil || in.Count != 3 || in.Translations != nil || in.Rotations != nil || in.Scales != nil {
		t.Fatalf("Instances = %+v, want 3 instances with only _ID", in)
	}
	if got := in.Transform(2); got != math3d.TransformIdentity() {
		t.Fatalf("Transform(2) = %+v, want identity", got)
	}
}

// TestLoadMeshGPUInstancingErrors checks that Load refuses malformed EXT_mesh_gpu_instancing attributes, naming the attribute (#4078).
func TestLoadMeshGPUInstancingErrors(t *testing.T) {
	for _, tc := range []struct {
		name, attributes, want string
	}{
		{"count mismatch", `{"TRANSLATION":1,"SCALE":7}`, "TRANSLATION has 3 elements, want 2"},
		{"translation type", `{"TRANSLATION":2}`, "TRANSLATION must be VEC3"},
		{"rotation type", `{"ROTATION":1}`, "ROTATION must be VEC4"},
		{"rotation component", `{"ROTATION":6}`, "ROTATION has component type 5121"},
		{"no attributes", `{}`, "has no attributes"},
		{"bad accessor", `{"TRANSLATION":99}`, "invalid accessor 99"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gltf.Load(instancingDoc(tc.attributes), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "EXT_mesh_gpu_instancing") {
				t.Fatalf("Load error = %v, want one naming EXT_mesh_gpu_instancing and %q", err, tc.want)
			}
		})
	}
}
