package gltf_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// compressFixture holds the source values of meshoptFixtureGLB for comparison with what a compressed copy decodes to.
type compressFixture struct {
	positions, normals, tangents, uvs []float32
	triangles                         []uint16
	lines                             []uint16
	times, rotations, translations    []float32
}

// meshoptFixtureGLB returns an uncompressed GLB with a triangle primitive (POSITION, NORMAL, TANGENT, TEXCOORD_0, uint16 indices), a line primitive sharing its vertices, and an animation with LINEAR rotation and translation channels.
func meshoptFixtureGLB(t testing.TB) ([]byte, compressFixture) {
	t.Helper()
	const w, h = 9, 7
	var f compressFixture
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float32(x)*0.37-1.5, float32(y)*0.29-0.8
			f.positions = append(f.positions, fx, fy, float32(float32(fx*fy)*0.25))
			nx, ny, nz := float64(fx)*0.3, float64(fy)*-0.4, 1.0
			if (x+y)%5 == 0 {
				nz = -0.7
			}
			l := math.Sqrt(float64(nx*nx) + float64(ny*ny) + float64(nz*nz))
			f.normals = append(f.normals, float32(nx/l), float32(ny/l), float32(nz/l))
			hand := float32(1)
			if x%3 == 0 {
				hand = -1
			}
			tl := math.Sqrt(float64(nz*nz) + float64(nx*nx))
			f.tangents = append(f.tangents, float32(nz/tl), 0, float32(-nx/tl), hand)
			f.uvs = append(f.uvs, float32(x)/(w-1), float32(y)/(h-1))
		}
	}
	for y := 0; y < h-1; y++ {
		for x := 0; x < w-1; x++ {
			a := uint16(y*w + x)
			f.triangles = append(f.triangles, a, a+w, a+1, a+1, a+w, a+w+1)
		}
	}
	f.lines = []uint16{0, 1, 1, 2, 2, 11, 11, 20, 40, 3}
	f.times = []float32{0, 0.5, 1, 1.5, 2}
	for i := range f.times {
		// A normalized (0, y, 0, 1) avoids math.Sincos, whose result may differ by architecture.
		y := float64(i) * 0.3
		l := math.Sqrt(float64(y*y) + 1)
		f.rotations = append(f.rotations, 0, float32(y/l), 0, float32(1/l))
		f.translations = append(f.translations, float32(i)*0.25, 1, float32(-i))
	}
	var buf bytes.Buffer
	var views []any
	addView := func(target int, write func()) int {
		pad4(&buf, 0)
		off := buf.Len()
		write()
		view := map[string]any{"buffer": 0, "byteOffset": off, "byteLength": buf.Len() - off}
		if target != 0 {
			view["target"] = target
		}
		views = append(views, view)
		return len(views) - 1
	}
	pos := addView(34962, func() { appendFloat32s(&buf, f.positions...) })
	nrm := addView(34962, func() { appendFloat32s(&buf, f.normals...) })
	tan := addView(34962, func() { appendFloat32s(&buf, f.tangents...) })
	uv := addView(34962, func() { appendFloat32s(&buf, f.uvs...) })
	tri := addView(34963, func() { appendUint16s(&buf, f.triangles...) })
	lin := addView(34963, func() { appendUint16s(&buf, f.lines...) })
	tim := addView(0, func() { appendFloat32s(&buf, f.times...) })
	rot := addView(0, func() { appendFloat32s(&buf, f.rotations...) })
	tra := addView(0, func() { appendFloat32s(&buf, f.translations...) })
	pad4(&buf, 0)
	n := w * h
	lo, hi := []float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}, []float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	for i, v := range f.positions {
		lo[i%3], hi[i%3] = min(lo[i%3], v), max(hi[i%3], v)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len()}},
		"bufferViews": views,
		"accessors": []any{
			map[string]any{"bufferView": pos, "componentType": 5126, "count": n, "type": "VEC3", "min": lo, "max": hi},
			map[string]any{"bufferView": nrm, "componentType": 5126, "count": n, "type": "VEC3"},
			map[string]any{"bufferView": tan, "componentType": 5126, "count": n, "type": "VEC4"},
			map[string]any{"bufferView": uv, "componentType": 5126, "count": n, "type": "VEC2"},
			map[string]any{"bufferView": tri, "componentType": 5123, "count": len(f.triangles), "type": "SCALAR"},
			map[string]any{"bufferView": lin, "componentType": 5123, "count": len(f.lines), "type": "SCALAR"},
			map[string]any{"bufferView": tim, "componentType": 5126, "count": len(f.times), "type": "SCALAR", "min": []float32{0}, "max": []float32{2}},
			map[string]any{"bufferView": rot, "componentType": 5126, "count": len(f.times), "type": "VEC4"},
			map[string]any{"bufferView": tra, "componentType": 5126, "count": len(f.times), "type": "VEC3"},
		},
		"meshes": []any{map[string]any{"primitives": []any{
			map[string]any{"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TANGENT": 2, "TEXCOORD_0": 3}, "indices": 4},
			map[string]any{"attributes": map[string]any{"POSITION": 0}, "indices": 5, "mode": 1},
		}}},
		"nodes":  []any{map[string]any{"mesh": 0}},
		"scenes": []any{map[string]any{"nodes": []any{0}}},
		"animations": []any{map[string]any{
			"channels": []any{
				map[string]any{"sampler": 0, "target": map[string]any{"node": 0, "path": "rotation"}},
				map[string]any{"sampler": 1, "target": map[string]any{"node": 0, "path": "translation"}},
			},
			"samplers": []any{
				map[string]any{"input": 6, "output": 7},
				map[string]any{"input": 6, "output": 8},
			},
		}},
	}
	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	out, err := glb.Encode(js, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return out, f
}

func glbJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	n := binary.LittleEndian.Uint32(data[12:16])
	var doc map[string]any
	if err := json.Unmarshal(data[20:20+n], &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestCompressGLBRoundTrip(t *testing.T) {
	src, f := meshoptFixtureGLB(t)
	for _, khr := range []bool{false, true} {
		out, err := gltf.CompressGLB(src, gltf.MeshoptOptions{KHR: khr})
		if err != nil {
			t.Fatal(err)
		}
		if len(out) >= len(src) {
			t.Fatalf("KHR %v: compressed GLB is %d bytes, source %d", khr, len(out), len(src))
		}
		ext := "EXT_meshopt_compression"
		if khr {
			ext = "KHR_meshopt_compression"
		}
		js := glbJSON(t, out)
		for _, name := range []string{ext, "KHR_mesh_quantization"} {
			for _, list := range []string{"extensionsUsed", "extensionsRequired"} {
				names, _ := js[list].([]any)
				if !slices.Contains(names, any(name)) {
					t.Fatalf("KHR %v: %s %v lacks %s", khr, list, names, name)
				}
			}
		}
		modes := map[string]int{}
		for _, v := range js["bufferViews"].([]any) {
			if e, ok := v.(map[string]any)["extensions"].(map[string]any)[ext].(map[string]any); ok {
				filter, _ := e["filter"].(string)
				modes[e["mode"].(string)+" "+filter]++
			}
		}
		want := map[string]int{"ATTRIBUTES EXPONENTIAL": 1, "ATTRIBUTES OCTAHEDRAL": 2, "ATTRIBUTES ": 3, "TRIANGLES ": 1, "INDICES ": 1, "ATTRIBUTES QUATERNION": 1}
		if !maps.Equal(modes, want) {
			t.Fatalf("KHR %v: modes %v, want %v", khr, modes, want)
		}

		doc, err := gltf.Load(out, nil)
		if err != nil {
			t.Fatalf("KHR %v: load: %v", khr, err)
		}
		prims := doc.Meshes[0].Primitives
		p := prims[0]
		for i, pv := range p.Positions {
			v := [3]float32{pv.X, pv.Y, pv.Z}
			for c := 0; c < 3; c++ {
				// 16 mantissa bits under an exponent shared by values below 4: half a step is 2^-14.
				if d := math.Abs(float64(v[c] - f.positions[3*i+c])); !(d <= 1.0/(1<<14)) {
					t.Fatalf("KHR %v: position %d component %d off by %g", khr, i, c, d)
				}
			}
		}
		for i, nv := range p.Normals {
			v := [3]float32{nv.X, nv.Y, nv.Z}
			for c := 0; c < 3; c++ {
				if d := math.Abs(float64(v[c] - f.normals[3*i+c])); !(d <= 3.2/127) {
					t.Fatalf("KHR %v: normal %d component %d off by %g", khr, i, c, d)
				}
			}
		}
		for i, tv := range p.Tangents {
			v := [4]float32{tv.X, tv.Y, tv.Z, tv.W}
			for c := 0; c < 3; c++ {
				if d := math.Abs(float64(v[c] - f.tangents[4*i+c])); !(d <= 3.2/127) {
					t.Fatalf("KHR %v: tangent %d component %d off by %g", khr, i, c, d)
				}
			}
			if v[3] != f.tangents[4*i+3] {
				t.Fatalf("KHR %v: tangent %d handedness %g, want %g", khr, i, v[3], f.tangents[4*i+3])
			}
		}
		for i, v := range p.TexCoords0 {
			if v.X != f.uvs[2*i] || v.Y != f.uvs[2*i+1] {
				t.Fatalf("KHR %v: uv %d changed", khr, i)
			}
		}
		want32 := make([]uint32, len(f.triangles))
		for i, v := range f.triangles {
			want32[i] = uint32(v)
		}
		if !sameTriangles(p.Indices, want32) {
			t.Fatalf("KHR %v: triangles %v, want %v up to rotation", khr, p.Indices, f.triangles)
		}
		for i, v := range prims[1].Indices {
			if v != uint32(f.lines[i]) {
				t.Fatalf("KHR %v: line indices %v, want %v", khr, prims[1].Indices, f.lines)
			}
		}
		for _, ch := range doc.Animations[0].Channels {
			if !slices.Equal(ch.Times, f.times) {
				t.Fatalf("KHR %v: times %v, want %v", khr, ch.Times, f.times)
			}
			switch ch.Path {
			case gltf.PathRotation:
				for i, v := range ch.Values {
					// 12 bits: within 1/2047 per component, plus the 16-bit storage.
					if d := math.Abs(float64(v - f.rotations[i])); !(d <= 1.0/2047+1.0/32767) {
						t.Fatalf("KHR %v: rotation value %d is %g, want %g", khr, i, v, f.rotations[i])
					}
				}
			case gltf.PathTranslation:
				if !slices.Equal(ch.Values, f.translations) {
					t.Fatalf("KHR %v: translations %v, want %v", khr, ch.Values, f.translations)
				}
			}
		}
	}
}

// TestCompressGLBGolden pins the compressed bytes, which CI checks on amd64 and arm64.
func TestCompressGLBGolden(t *testing.T) {
	src, _ := meshoptFixtureGLB(t)
	out, err := gltf.CompressGLB(src, gltf.MeshoptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	again, err := gltf.CompressGLB(src, gltf.MeshoptOptions{})
	if err != nil || !bytes.Equal(out, again) {
		t.Fatalf("second compression differs (err %v)", err)
	}
	sum := sha256.Sum256(out)
	if got, want := hex.EncodeToString(sum[:]), "ad0296a1123f96c9d5cd133a14fb7b8658c2cfb6b769d62083ec62e03846c961"; got != want {
		t.Fatalf("compressed GLB hash %s, want %s", got, want)
	}
}

func TestCompressGLBRejects(t *testing.T) {
	src, _ := meshoptFixtureGLB(t)
	if _, err := gltf.CompressGLB(src, gltf.MeshoptOptions{NormalBits: 17}); err == nil || !strings.Contains(err.Error(), "NormalBits") {
		t.Fatalf("NormalBits 17: got %v", err)
	}
	out, err := gltf.CompressGLB(src, gltf.MeshoptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gltf.CompressGLB(out, gltf.MeshoptOptions{}); err == nil || !strings.Contains(err.Error(), "already uses meshopt") {
		t.Fatalf("compressing twice: got %v", err)
	}
	if _, err := gltf.CompressGLB([]byte("{}"), gltf.MeshoptOptions{}); err == nil {
		t.Fatal("JSON input: want error")
	}
}

func TestCompressGLBKeepsPinnedViews(t *testing.T) {
	js := []byte(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":16}],"bufferViews":[{"buffer":0,"byteLength":16}],"accessors":[{"bufferView":0,"componentType":5126,"count":4,"type":"SCALAR"}],"images":[{"bufferView":0,"mimeType":"image/png"}]}`)
	src, err := glb.Encode(js, make([]byte, 16))
	if err != nil {
		t.Fatal(err)
	}
	out, err := gltf.CompressGLB(src, gltf.MeshoptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, src) {
		t.Fatal("a bufferView an image reads was compressed")
	}
}
