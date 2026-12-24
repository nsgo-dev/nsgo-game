package gltf_test

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// attributeFixture builds a GLB from bufferViews and accessors added one at a time.
type attributeFixture struct {
	buf       bytes.Buffer
	views     []any
	accessors []any
}

// view appends data as a bufferView, with byteStride when stride is not 0, and returns its index.
func (f *attributeFixture) view(data any, stride, target int) int {
	pad4(&f.buf, 0)
	off := f.buf.Len()
	b, err := binary.Append(nil, binary.LittleEndian, data)
	if err != nil {
		panic(err)
	}
	f.buf.Write(b)
	v := map[string]any{"buffer": 0, "byteOffset": off, "byteLength": len(b)}
	if stride != 0 {
		v["byteStride"] = stride
	}
	if target != 0 {
		v["target"] = target
	}
	f.views = append(f.views, v)
	return len(f.views) - 1
}

// accessor adds an accessor over a whole bufferView and returns its index.
func (f *attributeFixture) accessor(view, componentType, count int, typ string, normalized bool) int {
	a := map[string]any{"bufferView": view, "componentType": componentType, "count": count, "type": typ}
	if normalized {
		a["normalized"] = true
	}
	f.accessors = append(f.accessors, a)
	return len(f.accessors) - 1
}

// attributeFixtureGLB returns an uncompressed GLB with an accessor of every kind CompressGLB treats differently: float positions, normals, tangents, texture coordinates, colors, weights and morph targets; normalized-integer texture coordinates, normals, tangents and colors, some of which a filter reproduces exactly and some it does not; joints; triangle lists that the triangle codec keeps and one it rotates, lines and points, with 16- and 32-bit indices; and LINEAR rotation keyframes as floats and as normalized shorts, with translation, scale and morph weight channels. It also returns the accessor indices by name.
func attributeFixtureGLB(t testing.TB) ([]byte, map[string]int) {
	t.Helper()
	var f attributeFixture
	const w, h = 6, 5
	n := w * h
	var pos, nrm, tan, uv, col, wgt, dpos, dnrm []float32
	var uv16, col16 []uint16
	var col8, joints []uint8
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Every product is converted on its own so arm64 cannot fuse it into a multiply-add and the fixture's bytes are the same on every architecture.
			fx, fy := float32(float32(x)*0.41)-1.2, float32(float32(y)*0.33)-0.7
			pos = append(pos, fx, fy, float32(float32(fx*fy)*0.5))
			nx, ny, nz := float64(fx)*0.2, float64(fy)*0.5, 1.0
			l := math.Sqrt(float64(nx*nx) + float64(ny*ny) + float64(nz*nz))
			nrm = append(nrm, float32(nx/l), float32(ny/l), float32(nz/l))
			tan = append(tan, float32(nz/l), 0, float32(-nx/l), float32(1-2*(x%2)))
			uv = append(uv, float32(x)/(w-1), float32(y)/(h-1))
			uv16 = append(uv16, uint16(x*13107), uint16(y*16383))
			col = append(col, float32(x)/(w-1), float32(y)/(h-1), 0.25, 1)
			col8 = append(col8, uint8(x*51), uint8(y*63), uint8(200-x*y*7), uint8(255-x*9))
			col16 = append(col16, uint16(x*1000+y), uint16(y*700+1), uint16(40000-x*99), uint16(65535-y*3))
			joints = append(joints, uint8(x), uint8(y), 0, 1)
			a := float32(x) / (w - 1)
			wgt = append(wgt, a, 1-a, 0, 0)
			dpos = append(dpos, 0, 0, float32(x*y)*0.01)
			dnrm = append(dnrm, float32(x)*0.01, 0, 0)
		}
	}
	var tris []uint16
	for y := 0; y < h-1; y++ {
		for x := 0; x < w-1; x++ {
			a := uint16(y*w + x)
			tris = append(tris, a, a+w, a+1, a+1, a+w, a+w+1)
		}
	}
	posA := f.accessor(f.view(pos, 0, 34962), 5126, n, "VEC3", false)
	nrmA := f.accessor(f.view(nrm, 0, 34962), 5126, n, "VEC3", false)
	tanA := f.accessor(f.view(tan, 0, 34962), 5126, n, "VEC4", false)
	uvA := f.accessor(f.view(uv, 0, 34962), 5126, n, "VEC2", false)
	uv16A := f.accessor(f.view(uv16, 0, 34962), 5123, n, "VEC2", true)
	colA := f.accessor(f.view(col, 0, 34962), 5126, n, "VEC4", false)
	col8A := f.accessor(f.view(col8, 0, 34962), 5121, n, "VEC4", true)
	col16A := f.accessor(f.view(col16, 0, 34962), 5123, n, "VEC4", true)
	jntA := f.accessor(f.view(joints, 0, 34962), 5121, n, "VEC4", false)
	wgtA := f.accessor(f.view(wgt, 0, 34962), 5126, n, "VEC4", false)
	dposA := f.accessor(f.view(dpos, 0, 34962), 5126, n, "VEC3", false)
	dnrmA := f.accessor(f.view(dnrm, 0, 34962), 5126, n, "VEC3", false)
	triA := f.accessor(f.view(tris, 0, 34963), 5123, len(tris), "SCALAR", false)

	// A quad whose normalized-integer attributes the filters reproduce exactly: axis-aligned normals and tangents, gray colors.
	quadPos := []float32{0, 0, 0, 1, 0, 0, 0, 1, 0, 1, 1, 0}
	quadNrm := []int8{0, 0, 127, 0, 127, 0, 0, 0, 0, -127, 0, 0, 0, 0, -127, 0}
	quadTan := []int16{32767, 0, 0, 32767, 0, 32767, 0, -32767, 0, 0, 32767, 32767, -32767, 0, 0, -32767}
	quadCol8 := []uint8{0, 0, 0, 255, 255, 255, 255, 255, 128, 128, 128, 255, 17, 17, 17, 0}
	quadCol16 := []uint16{0, 0, 0, 0, 65535, 65535, 65535, 0, 1234, 1234, 1234, 0, 40000, 40000, 40000, 0}
	quadPosA := f.accessor(f.view(quadPos, 0, 34962), 5126, 4, "VEC3", false)
	quadNrmA := f.accessor(f.view(quadNrm, 4, 34962), 5120, 4, "VEC3", true)
	quadTanA := f.accessor(f.view(quadTan, 0, 34962), 5122, 4, "VEC4", true)
	quadCol8A := f.accessor(f.view(quadCol8, 0, 34962), 5121, 4, "VEC4", true)
	quadCol16A := f.accessor(f.view(quadCol16, 8, 34962), 5123, 4, "VEC3", true)
	quadTriA := f.accessor(f.view([]uint32{0, 1, 2, 2, 1, 3}, 0, 34963), 5125, 6, "SCALAR", false)
	// The triangle codec starts the second triangle at its shared edge, so it decodes as 2, 1, 3.
	turnTriA := f.accessor(f.view([]uint16{0, 1, 2, 3, 2, 1}, 0, 34963), 5123, 6, "SCALAR", false)

	// Points whose normalized-integer attributes the filters cannot reproduce: diagonal normals, saturated and odd colors.
	ptPos := []float32{0, 0, 1, 1, 0, 1, 0, 1, 1}
	ptNrm := []int8{90, 90, 0, 0, -73, 73, 73, 0, 50, -60, 70, 0}
	ptCol := []uint8{255, 0, 0, 0, 3, 250, 7, 0, 99, 1, 200, 0}
	ptPosA := f.accessor(f.view(ptPos, 0, 34962), 5126, 3, "VEC3", false)
	ptNrmA := f.accessor(f.view(ptNrm, 4, 34962), 5120, 3, "VEC3", true)
	ptColA := f.accessor(f.view(ptCol, 4, 34962), 5121, 3, "VEC3", true)
	lineA := f.accessor(f.view([]uint16{0, 1, 1, 2, 2, 0, 9, 29}, 0, 34963), 5123, 8, "SCALAR", false)

	times := []float32{0, 0.5, 1, 1.5}
	timeA := f.accessor(f.view(times, 0, 0), 5126, 4, "SCALAR", false)
	rotF := []float32{0, 0, 0, 1, 0, 0.6, 0, 0.8, 0.6, 0, 0, 0.8, 0, 0, 0.28, 0.96}
	rotI := []int16{0, 0, 0, 32767, 0, 0, 0, 32767, 0, 0, 0, 32767, 0, 0, 0, 32767}
	rotJ := []int16{0, 19660, 0, 26214, 19660, 0, 0, 26214, 0, 0, 9175, 31456, 1000, 2000, 3000, 32550}
	traF := []float32{0, 1, 0, 0.25, 1, -1, 0.5, 1, -2, 0.75, 1, -3}
	sclF := []float32{1, 1, 1, 2, 2, 2, 1, 1, 1, 0.5, 0.5, 0.5}
	mwF := []float32{0, 0.5, 1, 0.25}
	rotFA := f.accessor(f.view(rotF, 0, 0), 5126, 4, "VEC4", false)
	rotIA := f.accessor(f.view(rotI, 0, 0), 5122, 4, "VEC4", true)
	rotJA := f.accessor(f.view(rotJ, 0, 0), 5122, 4, "VEC4", true)
	traA := f.accessor(f.view(traF, 0, 0), 5126, 4, "VEC3", false)
	sclA := f.accessor(f.view(sclF, 0, 0), 5126, 4, "VEC3", false)
	mwA := f.accessor(f.view(mwF, 0, 0), 5126, 4, "SCALAR", false)
	pad4(&f.buf, 0)

	channel := func(sampler, node int, path string) any {
		return map[string]any{"sampler": sampler, "target": map[string]any{"node": node, "path": path}}
	}
	sampler := func(output int) any { return map[string]any{"input": timeA, "output": output} }
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": f.buf.Len()}},
		"bufferViews": f.views,
		"accessors":   f.accessors,
		"meshes": []any{
			map[string]any{"weights": []float32{0}, "primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": posA, "NORMAL": nrmA, "TANGENT": tanA, "TEXCOORD_0": uvA, "TEXCOORD_1": uv16A, "COLOR_0": col8A, "COLOR_1": colA, "COLOR_2": col16A, "JOINTS_0": jntA, "WEIGHTS_0": wgtA},
				"targets":    []any{map[string]any{"POSITION": dposA, "NORMAL": dnrmA}},
				"indices":    triA,
			}}},
			map[string]any{"primitives": []any{
				map[string]any{"attributes": map[string]any{"POSITION": quadPosA, "NORMAL": quadNrmA, "TANGENT": quadTanA, "COLOR_0": quadCol8A, "COLOR_1": quadCol16A}, "indices": quadTriA},
				map[string]any{"attributes": map[string]any{"POSITION": ptPosA, "NORMAL": ptNrmA, "COLOR_0": ptColA}, "mode": 0},
				map[string]any{"attributes": map[string]any{"POSITION": posA}, "indices": lineA, "mode": 1},
				map[string]any{"attributes": map[string]any{"POSITION": quadPosA}, "indices": turnTriA},
			}},
		},
		"nodes":  []any{map[string]any{"mesh": 0}, map[string]any{"mesh": 1}, map[string]any{}},
		"scenes": []any{map[string]any{"nodes": []any{0, 1, 2}}},
		"animations": []any{map[string]any{
			"channels": []any{channel(0, 2, "rotation"), channel(1, 1, "rotation"), channel(2, 0, "rotation"), channel(3, 2, "translation"), channel(4, 2, "scale"), channel(5, 0, "weights")},
			"samplers": []any{sampler(rotFA), sampler(rotIA), sampler(rotJA), sampler(traA), sampler(sclA), sampler(mwA)},
		}},
	}
	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	out, err := glb.Encode(js, f.buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return out, map[string]int{
		"POSITION": posA, "NORMAL": nrmA, "TANGENT": tanA, "TEXCOORD_0": uvA, "TEXCOORD_1 unorm16": uv16A,
		"COLOR float": colA, "COLOR unorm8": col8A, "COLOR unorm16": col16A, "JOINTS_0": jntA, "WEIGHTS_0": wgtA,
		"target POSITION": dposA, "target NORMAL": dnrmA, "triangles": triA,
		"quad POSITION": quadPosA, "quad NORMAL snorm8": quadNrmA, "quad TANGENT snorm16": quadTanA, "quad COLOR unorm8": quadCol8A, "quad COLOR unorm16": quadCol16A, "quad triangles": quadTriA, "turned triangles": turnTriA,
		"point POSITION": ptPosA, "point NORMAL snorm8": ptNrmA, "point COLOR unorm8": ptColA, "lines": lineA,
		"times": timeA, "rotation float": rotFA, "rotation identity snorm16": rotIA, "rotation snorm16": rotJA, "translation": traA, "scale": sclA, "morph weights": mwA,
	}
}

// TestCompressGLBDefaultOutputUnchanged pins the compressed bytes of the default options. The fixture under KHR and the attribute fixture under EXT hash as they did before Lossless and the COLOR filter existed; the attribute fixture under KHR changed only through its normalized-integer colors.
func TestCompressGLBDefaultOutputUnchanged(t *testing.T) {
	plain, _ := meshoptFixtureGLB(t)
	attrs, _ := attributeFixtureGLB(t)
	for _, tc := range []struct {
		name string
		src  []byte
		khr  bool
		want string
	}{
		{"fixture KHR", plain, true, "b11de74e8346b493531482005472f545cce0da657de6f177d7dcea188798b774"},
		{"attributes EXT", attrs, false, "5b8da7e0cee0bfb2673dfde5fc5f0ddb8fdf21e7047d7a909b15d0c6e871e960"},
		{"attributes KHR", attrs, true, "c6b0057f9c925c6cce9b78c85dd4694fa089e500a2b2512cdf52b3a65702d788"},
	} {
		out, err := gltf.CompressGLB(tc.src, gltf.MeshoptOptions{KHR: tc.khr})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		sum := sha256.Sum256(out)
		if got := hex.EncodeToString(sum[:]); got != tc.want {
			t.Errorf("%s: compressed GLB hash %s, want %s", tc.name, got, tc.want)
		}
	}
}

// accessorBytes returns the bytes of every element of accessor i in a GLB whose bufferViews all read its BIN chunk, without the padding of strided views.
func accessorBytes(t *testing.T, data []byte, i int) []byte {
	t.Helper()
	js, bin := splitGLB(t, data)
	var doc struct {
		BufferViews []struct {
			Buffer, ByteOffset, ByteLength, ByteStride int
		} `json:"bufferViews"`
		Accessors []struct {
			BufferView, ByteOffset, ComponentType, Count int
			Type                                         string
		} `json:"accessors"`
	}
	if err := json.Unmarshal(js, &doc); err != nil {
		t.Fatal(err)
	}
	a := doc.Accessors[i]
	v := doc.BufferViews[a.BufferView]
	if v.Buffer != 0 {
		t.Fatalf("accessor %d reads bufferView %d of buffer %d, not the BIN chunk", i, a.BufferView, v.Buffer)
	}
	size := map[int]int{5120: 1, 5121: 1, 5122: 2, 5123: 2, 5125: 4, 5126: 4}[a.ComponentType] * map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
	stride := cmp.Or(v.ByteStride, size)
	var out []byte
	for k := 0; k < a.Count; k++ {
		off := v.ByteOffset + a.ByteOffset + k*stride
		out = append(out, bin[off:off+size]...)
	}
	return out
}

// viewModes returns the meshopt mode and filter of the bufferView behind each named accessor, or "" for an uncompressed one.
func viewModes(t *testing.T, data []byte, ext string, names map[string]int) map[string]string {
	t.Helper()
	js := glbJSON(t, data)
	views, accessors := js["bufferViews"].([]any), js["accessors"].([]any)
	modes := map[string]string{}
	for name, i := range names {
		v := views[int(accessors[i].(map[string]any)["bufferView"].(float64))].(map[string]any)
		if e, ok := v["extensions"].(map[string]any)[ext].(map[string]any); ok {
			filter, _ := e["filter"].(string)
			modes[name] = strings.TrimSpace(e["mode"].(string) + " " + filter)
		}
	}
	return modes
}

func TestCompressGLBLossless(t *testing.T) {
	src, names := attributeFixtureGLB(t)
	for _, khr := range []bool{false, true} {
		out, err := gltf.CompressGLB(src, gltf.MeshoptOptions{KHR: khr, Lossless: true})
		if err != nil {
			t.Fatal(err)
		}
		ext := "EXT_meshopt_compression"
		if khr {
			ext = "KHR_meshopt_compression"
		}
		js := glbJSON(t, out)
		for _, list := range []string{"extensionsUsed", "extensionsRequired"} {
			got, _ := js[list].([]any)
			if !slices.Equal(got, []any{ext}) {
				t.Fatalf("KHR %v: %s is %v, want only %s", khr, list, got, ext)
			}
		}

		// Filters and the triangle codec stay only where they give back the same bytes; COLOR needs KHR.
		color := "ATTRIBUTES"
		if khr {
			color = "ATTRIBUTES COLOR"
		}
		want := map[string]string{
			"quad NORMAL snorm8": "ATTRIBUTES OCTAHEDRAL", "quad TANGENT snorm16": "ATTRIBUTES OCTAHEDRAL", "rotation identity snorm16": "ATTRIBUTES QUATERNION",
			"quad COLOR unorm8": color, "quad COLOR unorm16": color, "quad triangles": "TRIANGLES", "turned triangles": "INDICES", "lines": "INDICES",
			"point NORMAL snorm8": "ATTRIBUTES", "point COLOR unorm8": "ATTRIBUTES", "rotation snorm16": "ATTRIBUTES", "COLOR unorm8": "ATTRIBUTES", "COLOR unorm16": "ATTRIBUTES",
			"POSITION": "ATTRIBUTES", "NORMAL": "ATTRIBUTES", "TANGENT": "ATTRIBUTES", "rotation float": "ATTRIBUTES", "TEXCOORD_1 unorm16": "ATTRIBUTES",
		}
		modes := viewModes(t, out, ext, names)
		for name, mode := range want {
			if modes[name] != mode {
				t.Errorf("KHR %v: %s is stored as %q, want %q", khr, name, modes[name], mode)
			}
		}
		if m := modes["triangles"]; m != "TRIANGLES" && m != "INDICES" {
			t.Errorf("KHR %v: triangles are stored as %q", khr, m)
		}

		dec, err := gltf.DecompressGLB(out)
		if err != nil {
			t.Fatalf("KHR %v: DecompressGLB: %v", khr, err)
		}
		if got, want := glbJSON(t, dec)["accessors"], glbJSON(t, src)["accessors"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("KHR %v: accessors changed:\n got %v\nwant %v", khr, got, want)
		}
		for name, i := range names {
			if got, want := accessorBytes(t, dec, i), accessorBytes(t, src, i); !bytes.Equal(got, want) {
				t.Errorf("KHR %v: accessor %d (%s) decodes to %x, want %x", khr, i, name, got, want)
			}
		}
		if _, err := gltf.Load(out, nil); err != nil {
			t.Fatalf("KHR %v: load: %v", khr, err)
		}
	}
}

func TestCompressGLBColorFilter(t *testing.T) {
	src, names := attributeFixtureGLB(t)
	colors := []string{"COLOR unorm8", "COLOR unorm16", "quad COLOR unorm8", "quad COLOR unorm16", "point COLOR unorm8"}
	for _, khr := range []bool{false, true} {
		out, err := gltf.CompressGLB(src, gltf.MeshoptOptions{KHR: khr})
		if err != nil {
			t.Fatal(err)
		}
		ext, want := "EXT_meshopt_compression", "ATTRIBUTES"
		if khr {
			ext, want = "KHR_meshopt_compression", "ATTRIBUTES COLOR"
		}
		modes := viewModes(t, out, ext, names)
		for _, name := range colors {
			if modes[name] != want {
				t.Errorf("KHR %v: %s is stored as %q, want %q", khr, name, modes[name], want)
			}
		}
		if m := modes["COLOR float"]; m != "ATTRIBUTES" {
			t.Errorf("KHR %v: float colors are stored as %q, want the attribute codec alone", khr, m)
		}
		dec, err := gltf.DecompressGLB(out)
		if err != nil {
			t.Fatalf("KHR %v: DecompressGLB: %v", khr, err)
		}
		for _, name := range colors {
			got, src := accessorBytes(t, dec, names[name]), accessorBytes(t, src, names[name])
			wide := strings.Contains(name, "unorm16")
			for k := 0; k < len(src); {
				var g, s int
				if wide {
					g, s = int(binary.LittleEndian.Uint16(got[k:])), int(binary.LittleEndian.Uint16(src[k:]))
					k += 2
				} else {
					g, s = int(got[k]), int(src[k])
					k++
				}
				// Red and green within a step of the channel's bits, alpha within half a step of one bit fewer.
				if d := g - s; d < -2 || d > 2 {
					t.Fatalf("KHR %v: %s component at byte %d is %d, want %d", khr, name, k, g, s)
				}
			}
		}
	}
}
