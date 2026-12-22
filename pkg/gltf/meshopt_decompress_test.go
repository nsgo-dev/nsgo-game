package gltf_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// splitGLB returns the JSON and BIN chunk payloads of a GLB that has both.
func splitGLB(t testing.TB, data []byte) ([]byte, []byte) {
	t.Helper()
	n := binary.LittleEndian.Uint32(data[12:16])
	js := data[20 : 20+n]
	rest := data[20+n:]
	if len(rest) < 8 {
		return js, nil
	}
	m := binary.LittleEndian.Uint32(rest[:4])
	return js, rest[8 : 8+m]
}

// editGLB rewrites a GLB's JSON with edit, which may also return a replacement BIN chunk.
func editGLB(t testing.TB, data []byte, edit func(doc map[string]any, bin []byte) []byte) []byte {
	t.Helper()
	js, bin := splitGLB(t, data)
	var doc map[string]any
	if err := json.Unmarshal(js, &doc); err != nil {
		t.Fatal(err)
	}
	bin = edit(doc, slices.Clone(bin))
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := glb.Encode(out, bin)
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

// requireSameLoad requires two loaded documents to hold identical scenes, accessors, images, materials, meshes, skins and animations, which differ only in how their buffers are laid out.
func requireSameLoad(t *testing.T, want, got *gltf.Document) {
	t.Helper()
	for _, f := range []struct {
		name      string
		want, got any
	}{
		{"scenes", want.Scenes, got.Scenes},
		{"nodes", want.Nodes, got.Nodes},
		{"accessors", want.Accessors, got.Accessors},
		{"images", want.Images, got.Images},
		{"materials", want.Materials, got.Materials},
		{"meshes", want.Meshes, got.Meshes},
		{"skins", want.Skins, got.Skins},
		{"animations", want.Animations, got.Animations},
	} {
		if !reflect.DeepEqual(f.want, f.got) {
			t.Fatalf("%s differ after DecompressGLB", f.name)
		}
	}
}

// requireNoMeshopt requires a GLB's JSON never to name either meshopt extension.
func requireNoMeshopt(t *testing.T, data []byte) {
	t.Helper()
	js, _ := splitGLB(t, data)
	if bytes.Contains(js, []byte("_meshopt_compression")) {
		t.Fatal("decompressed JSON still names a meshopt extension")
	}
}

func mustLoad(t *testing.T, data []byte) *gltf.Document {
	t.Helper()
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestDecompressGLBInvertsCompressGLB(t *testing.T) {
	src, f := meshoptFixtureGLB(t)
	for _, khr := range []bool{false, true} {
		compressed, err := gltf.CompressGLB(src, gltf.MeshoptOptions{KHR: khr})
		if err != nil {
			t.Fatal(err)
		}
		out, err := gltf.DecompressGLB(compressed)
		if err != nil {
			t.Fatalf("KHR %v: %v", khr, err)
		}
		again, err := gltf.DecompressGLB(compressed)
		if err != nil || !bytes.Equal(out, again) {
			t.Fatalf("KHR %v: second decompression differs (err %v)", khr, err)
		}
		requireNoMeshopt(t, out)
		js := glbJSON(t, out)
		for _, list := range []string{"extensionsUsed", "extensionsRequired"} {
			if names := js[list].([]any); !slices.Equal(names, []any{"KHR_mesh_quantization"}) {
				t.Fatalf("KHR %v: %s %v, want only KHR_mesh_quantization", khr, list, names)
			}
		}
		buffers := js["buffers"].([]any)
		if len(buffers) != 1 {
			t.Fatalf("KHR %v: %d buffers, want the fallback buffer removed", khr, len(buffers))
		}
		// Every view is packed 4-byte aligned, so the BIN chunk holds no compressed stream.
		packed := 0
		for _, v := range js["bufferViews"].([]any) {
			view := v.(map[string]any)
			if b, _ := view["buffer"].(float64); b != 0 {
				t.Fatalf("KHR %v: bufferView reads buffer %v", khr, b)
			}
			packed += (int(view["byteLength"].(float64)) + 3) &^ 3
		}
		if n := int(buffers[0].(map[string]any)["byteLength"].(float64)); n > packed {
			t.Fatalf("KHR %v: BIN chunk is %d bytes, more than the %d its bufferViews need", khr, n, packed)
		}

		// Members DecompressGLB has no reason to touch keep their bytes.
		var before, after map[string]json.RawMessage
		srcJSON, _ := splitGLB(t, compressed)
		outJSON, _ := splitGLB(t, out)
		if err := json.Unmarshal(srcJSON, &before); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(outJSON, &after); err != nil {
			t.Fatal(err)
		}
		for key, raw := range before {
			switch key {
			case "bufferViews", "buffers", "extensionsUsed", "extensionsRequired":
				continue
			}
			if !bytes.Equal(after[key], raw) {
				t.Fatalf("KHR %v: %s changed from %s to %s", khr, key, raw, after[key])
			}
		}

		got := mustLoad(t, out)
		requireSameLoad(t, mustLoad(t, compressed), got)

		// The lossless codecs give back the source values exactly.
		p := got.Meshes[0].Primitives[0]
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
		lines := got.Meshes[0].Primitives[1].Indices
		for i, v := range f.lines {
			if lines[i] != uint32(v) {
				t.Fatalf("KHR %v: line indices %v, want %v", khr, lines, f.lines)
			}
		}
		for _, ch := range got.Animations[0].Channels {
			if !slices.Equal(ch.Times, f.times) {
				t.Fatalf("KHR %v: times %v, want %v", khr, ch.Times, f.times)
			}
			if ch.Path == gltf.PathTranslation && !slices.Equal(ch.Values, f.translations) {
				t.Fatalf("KHR %v: translations %v, want %v", khr, ch.Values, f.translations)
			}
		}
	}
}

// meshoptCubeGLB packs the required MeshoptCubeTest variant into a GLB whose BIN chunk is its compressed buffer.
func meshoptCubeGLB(t testing.TB) []byte {
	t.Helper()
	js, err := os.ReadFile("testdata/khronos/MeshoptCubeTest/glTF-Meshopt/MeshoptCubeTest.gltf")
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile("testdata/khronos/MeshoptCubeTest/glTF-Meshopt/MeshoptCubeTest.bin")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(js, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc["buffers"].([]any)[0].(map[string]any), "uri")
	js, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	out, err := glb.Encode(js, bin)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDecompressGLBMeshoptCubeTest(t *testing.T) {
	compressed := meshoptCubeGLB(t)
	out, err := gltf.DecompressGLB(compressed)
	if err != nil {
		t.Fatal(err)
	}
	requireNoMeshopt(t, out)
	got := mustLoad(t, out)
	if slices.Contains(got.ExtensionsUsed, "KHR_meshopt_compression") || slices.Contains(got.ExtensionsRequired, "KHR_meshopt_compression") {
		t.Fatalf("extensions used %v, required %v", got.ExtensionsUsed, got.ExtensionsRequired)
	}
	if len(got.Buffers) != 1 {
		t.Fatalf("%d buffers, want the fallback buffer removed", len(got.Buffers))
	}
	requireSameLoad(t, mustLoad(t, compressed), got)

	refFS, _ := khronosFS(t, "MeshoptCubeTest/glTF", "MeshoptCubeTest.gltf", stripMeshopt)
	want, err := gltf.LoadFS(refFS, "MeshoptCubeTest.gltf")
	if err != nil {
		t.Fatal(err)
	}
	requireSameMeshopt(t, want, got)
	if !reflect.DeepEqual(got.Images, want.Images) {
		t.Fatal("images differ from the uncompressed sample")
	}
}

func TestDecompressGLBWithoutMeshoptIsUnchanged(t *testing.T) {
	src, _ := meshoptFixtureGLB(t)
	boxJSON, boxBin, _, _, _ := buildKhronosBox()
	boxJS, err := json.Marshal(boxJSON)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"fixture": src, "box": buildGLB(boxJS, boxBin)} {
		out, err := gltf.DecompressGLB(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(out, data) {
			t.Fatalf("%s: a GLB without meshopt changed", name)
		}
	}
}

// TestDecompressGLBInPlaceAndDataURI covers compressed bufferViews that decode into the BIN chunk itself, and compressed streams read from a data: URI buffer.
func TestDecompressGLBInPlaceAndDataURI(t *testing.T) {
	src, _ := meshoptFixtureGLB(t)
	compressed, err := gltf.CompressGLB(src, gltf.MeshoptOptions{KHR: true})
	if err != nil {
		t.Fatal(err)
	}
	want := mustLoad(t, compressed)

	// Reserve the fallback range at the end of the BIN chunk, as gltfpack's optional variant does.
	inPlace := editGLB(t, compressed, func(doc map[string]any, bin []byte) []byte {
		base := (len(bin) + 3) &^ 3
		buffers := doc["buffers"].([]any)
		fallbackLen := int(buffers[1].(map[string]any)["byteLength"].(float64))
		for _, v := range doc["bufferViews"].([]any) {
			view := v.(map[string]any)
			if view["buffer"].(float64) == 1 {
				off, _ := view["byteOffset"].(float64)
				view["buffer"], view["byteOffset"] = 0, base+int(off)
			}
		}
		bin = append(bin, make([]byte, base-len(bin)+fallbackLen)...)
		buffers[0].(map[string]any)["byteLength"] = len(bin)
		doc["buffers"] = buffers[:1]
		return bin
	})
	out, err := gltf.DecompressGLB(inPlace)
	if err != nil {
		t.Fatal(err)
	}
	requireNoMeshopt(t, out)
	requireSameLoad(t, want, mustLoad(t, out))
	if _, srcBin := splitGLB(t, inPlace); len(splitGLBBin(t, out)) >= len(srcBin) {
		t.Fatal("decoding in place did not cut the compressed streams")
	}

	// Read the compressed streams from a data: URI copy of the BIN chunk.
	dataURI := editGLB(t, compressed, func(doc map[string]any, bin []byte) []byte {
		buffers := doc["buffers"].([]any)
		n := int(buffers[0].(map[string]any)["byteLength"].(float64))
		doc["buffers"] = append(buffers, map[string]any{"byteLength": n, "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin[:n])})
		for _, v := range doc["bufferViews"].([]any) {
			if ext, ok := v.(map[string]any)["extensions"].(map[string]any)["KHR_meshopt_compression"].(map[string]any); ok {
				ext["buffer"] = 2
			}
		}
		return bin
	})
	// Its BIN chunk runs on past buffer 0, room that appending the decoded views must not write into.
	dataURI = editGLB(t, dataURI, func(doc map[string]any, bin []byte) []byte {
		return append(bin, bytes.Repeat([]byte{0xa5}, 1<<16)...)
	})
	original := slices.Clone(dataURI)
	out, err = gltf.DecompressGLB(dataURI)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dataURI, original) {
		t.Fatal("DecompressGLB modified its input")
	}
	requireNoMeshopt(t, out)
	got := mustLoad(t, out)
	requireSameLoad(t, want, got)
	if len(got.Buffers) != 1 {
		t.Fatalf("%d buffers, want the fallback and data: URI buffers removed", len(got.Buffers))
	}

	// Buffer 0 is a fallback buffer with a uri that nothing fetches, the streams sit in a data: URI buffer, and there is no BIN chunk.
	fallbackFirst := editGLB(t, compressed, func(doc map[string]any, bin []byte) []byte {
		buffers := doc["buffers"].([]any)
		n := int(buffers[0].(map[string]any)["byteLength"].(float64))
		fallback := buffers[1].(map[string]any)
		fallback["uri"] = "fallback.bin"
		doc["buffers"] = []any{fallback, map[string]any{"byteLength": n, "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin[:n])}}
		for _, v := range doc["bufferViews"].([]any) {
			view := v.(map[string]any)
			b, _ := view["buffer"].(float64)
			view["buffer"] = 1 - b
			exts, _ := view["extensions"].(map[string]any)
			if ext, ok := exts["KHR_meshopt_compression"].(map[string]any); ok {
				ext["buffer"] = 1
			}
		}
		return nil
	})
	if _, err := gltf.Load(fallbackFirst, nil); err != nil {
		t.Fatal(err)
	}
	out, err = gltf.DecompressGLB(fallbackFirst)
	if err != nil {
		t.Fatal(err)
	}
	requireNoMeshopt(t, out)
	if buffer0 := glbJSON(t, out)["buffers"].([]any)[0].(map[string]any); buffer0["uri"] != nil {
		t.Fatalf("buffer 0 keeps uri %v, want it to name the BIN chunk", buffer0["uri"])
	}
	requireSameLoad(t, want, mustLoad(t, out))
}

func splitGLBBin(t testing.TB, data []byte) []byte {
	_, bin := splitGLB(t, data)
	return bin
}

func TestDecompressGLBRejectsMalformed(t *testing.T) {
	src, _ := meshoptFixtureGLB(t)
	for _, khr := range []bool{false, true} {
		compressed, err := gltf.CompressGLB(src, gltf.MeshoptOptions{KHR: khr})
		if err != nil {
			t.Fatal(err)
		}
		ext := "EXT_meshopt_compression"
		if khr {
			ext = "KHR_meshopt_compression"
		}
		views := glbJSON(t, compressed)["bufferViews"].([]any)
		for vi, v := range views {
			payload, ok := v.(map[string]any)["extensions"].(map[string]any)[ext].(map[string]any)
			if !ok {
				continue
			}
			length := int(payload["byteLength"].(float64))
			offset := int(payload["byteOffset"].(float64))
			editPayload := func(edit func(p map[string]any, bin []byte)) []byte {
				return editGLB(t, compressed, func(doc map[string]any, bin []byte) []byte {
					edit(doc["bufferViews"].([]any)[vi].(map[string]any)["extensions"].(map[string]any)[ext].(map[string]any), bin)
					return bin
				})
			}
			cases := map[string][]byte{
				"empty stream":    editPayload(func(p map[string]any, _ []byte) { p["byteLength"] = 0 }),
				"one byte":        editPayload(func(p map[string]any, _ []byte) { p["byteLength"] = 1 }),
				"half stream":     editPayload(func(p map[string]any, _ []byte) { p["byteLength"] = length / 2 }),
				"short stream":    editPayload(func(p map[string]any, _ []byte) { p["byteLength"] = length - 1 }),
				"bad header":      editPayload(func(_ map[string]any, bin []byte) { bin[offset] = 0 }),
				"past the chunk":  editPayload(func(p map[string]any, bin []byte) { p["byteOffset"] = len(bin) }),
				"missing count":   editPayload(func(p map[string]any, _ []byte) { delete(p, "count") }),
				"wrong count":     editPayload(func(p map[string]any, _ []byte) { p["count"] = p["count"].(float64) + 1 }),
				"unknown mode":    editPayload(func(p map[string]any, _ []byte) { p["mode"] = "POINTS" }),
				"external source": editPayload(func(p map[string]any, _ []byte) { p["buffer"] = 2 }),
				"negative offset": editPayload(func(p map[string]any, _ []byte) { p["byteOffset"] = -4 }),
				"not an object":   editPayload(func(p map[string]any, _ []byte) { p["mode"] = []any{} }),
				"huge count":      editPayload(func(p map[string]any, _ []byte) { p["count"] = 1 << 40 }),
				"source fallback": editPayload(func(p map[string]any, _ []byte) { p["buffer"] = 1 }),
			}
			for name, data := range cases {
				if name == "external source" {
					data = editGLB(t, data, func(doc map[string]any, bin []byte) []byte {
						doc["buffers"] = append(doc["buffers"].([]any), map[string]any{"byteLength": 4, "uri": "streams.bin"})
						return bin
					})
				}
				if _, err := gltf.DecompressGLB(data); err == nil {
					t.Errorf("KHR %v bufferView %d %s: want an error", khr, vi, name)
				}
			}
		}
	}

	compressed, err := gltf.CompressGLB(src, gltf.MeshoptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gltf.DecompressGLB(compressed[:len(compressed)-4]); err == nil {
		t.Fatal("truncated GLB: want an error")
	}

	// Decoded views need buffer 0 to be the BIN chunk.
	external := editGLB(t, compressed, func(doc map[string]any, bin []byte) []byte {
		buffers := doc["buffers"].([]any)
		n := int(buffers[0].(map[string]any)["byteLength"].(float64))
		doc["buffers"] = append([]any{map[string]any{"byteLength": 4, "uri": "other.bin"}}, buffers...)
		buffers[0].(map[string]any)["uri"] = "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin[:n])
		for _, v := range doc["bufferViews"].([]any) {
			view := v.(map[string]any)
			view["buffer"] = view["buffer"].(float64) + 1
			if ext, ok := view["extensions"].(map[string]any)["EXT_meshopt_compression"].(map[string]any); ok {
				ext["buffer"] = 1
			}
		}
		return nil
	})
	if _, err := gltf.DecompressGLB(external); err == nil || !strings.Contains(err.Error(), "BIN chunk") {
		t.Fatalf("buffer 0 external: got %v, want an error naming the BIN chunk", err)
	}
}

// TestDecompressGLBRejectsEmptyBIN covers inputs whose BIN chunk would be left empty: a GLB omits an empty BIN chunk, so the URI-less buffer 0 would have no bytes and the output would not load.
func TestDecompressGLBRejectsEmptyBIN(t *testing.T) {
	// Only zero-vertex streams, so the cut BIN chunk and every decoded view are empty.
	streamsOnly, err := glb.Encode([]byte(`{"asset":{"version":"2.0"},"extensionsUsed":["EXT_meshopt_compression"],"buffers":[{"byteLength":33},{"byteLength":0,"extensions":{"EXT_meshopt_compression":{"fallback":true}}}],"bufferViews":[{"buffer":1,"byteLength":0,"extensions":{"EXT_meshopt_compression":{"buffer":0,"byteLength":33,"byteStride":4,"count":0,"mode":"ATTRIBUTES"}}}]}`), append([]byte{0xa0}, make([]byte, 32)...))
	if err != nil {
		t.Fatal(err)
	}
	// An empty BIN chunk that glb.Encode cannot write, framed by hand.
	js := []byte(`{"asset":{"version":"2.0"},"extensionsUsed":["EXT_meshopt_compression"],"buffers":[{"byteLength":0}]}`)
	js = append(js, bytes.Repeat([]byte{' '}, (4-len(js)%4)%4)...)
	emptyBIN := binary.LittleEndian.AppendUint32(nil, 0x46546C67)
	emptyBIN = binary.LittleEndian.AppendUint32(emptyBIN, 2)
	emptyBIN = binary.LittleEndian.AppendUint32(emptyBIN, uint32(12+8+len(js)+8))
	emptyBIN = binary.LittleEndian.AppendUint32(emptyBIN, uint32(len(js)))
	emptyBIN = binary.LittleEndian.AppendUint32(emptyBIN, 0x4E4F534A)
	emptyBIN = append(emptyBIN, js...)
	emptyBIN = binary.LittleEndian.AppendUint32(emptyBIN, 0)
	emptyBIN = binary.LittleEndian.AppendUint32(emptyBIN, 0x004E4942)

	for name, data := range map[string][]byte{"streams only": streamsOnly, "empty BIN chunk": emptyBIN} {
		if _, err := gltf.Load(data, nil); err != nil {
			t.Fatalf("%s: input does not load: %v", name, err)
		}
		if _, err := gltf.DecompressGLB(data); err == nil || !strings.Contains(err.Error(), "BIN chunk") {
			t.Errorf("%s: got %v, want an error naming the BIN chunk", name, err)
		}
	}
}

func FuzzDecompressGLB(f *testing.F) {
	src, _ := meshoptFixtureGLB(f)
	f.Add(src)
	for _, khr := range []bool{false, true} {
		out, err := gltf.CompressGLB(src, gltf.MeshoptOptions{KHR: khr})
		if err != nil {
			f.Fatal(err)
		}
		f.Add(out)
	}
	f.Add(meshoptCubeGLB(f))
	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := gltf.DecompressGLB(data)
		if err != nil {
			return
		}
		if _, err := gltf.Load(data, nil); err != nil {
			return
		}
		if _, err := gltf.Load(out, nil); err != nil {
			t.Fatalf("the input loads but its decompressed copy does not: %v", err)
		}
	})
}
