package gltf_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// encodeSolidWebP builds a valid 1x1 lossless VP8L WebP image with pixel c.
func encodeSolidWebP(c color.NRGBA) []byte {
	var bits uint64
	var nbits uint
	var stream []byte
	writeBits := func(val uint32, n uint) {
		bits |= uint64(val) << nbits
		nbits += n
		for nbits >= 8 {
			stream = append(stream, byte(bits))
			bits >>= 8
			nbits -= 8
		}
	}
	// VP8L bitstream: no transforms (0), no color cache (0), no meta-Huffman (0).
	writeBits(0, 1)
	writeBits(0, 1)
	writeBits(0, 1)
	// Five 1-symbol simple Huffman trees: green, red, blue, alpha, distance.
	for _, sym := range []uint32{uint32(c.G), uint32(c.R), uint32(c.B), uint32(c.A), 0} {
		writeBits(1, 1)   // simple code
		writeBits(0, 1)   // 1 symbol
		writeBits(1, 1)   // 8-bit symbol
		writeBits(sym, 8) // symbol value
	}
	if nbits > 0 {
		stream = append(stream, byte(bits))
	}

	vp8l := make([]byte, 0, 5+len(stream))
	vp8l = append(vp8l, 0x2f)                                    // VP8L signature
	vp8l = binary.LittleEndian.AppendUint32(vp8l, uint32(1<<28)) // 1x1, alpha_is_used=1, version=0
	vp8l = append(vp8l, stream...)

	chunkPadded := len(vp8l)
	if chunkPadded%2 != 0 {
		chunkPadded++
	}
	out := make([]byte, 0, 12+8+chunkPadded)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+8+chunkPadded))
	out = append(out, "WEBP"...)
	out = append(out, "VP8L"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(vp8l)))
	out = append(out, vp8l...)
	if len(vp8l)%2 != 0 {
		out = append(out, 0)
	}
	return out
}

func encodeSolidPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.SetNRGBA(0, 0, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSunglassesKhronosDracoLoadsAndDecodesWebPWithoutStripping(t *testing.T) {
	want := color.NRGBA{R: 42, G: 158, B: 211, A: 255}
	fsys, _ := khronosFS(t, "SunglassesKhronos/glTF-Draco", "SunglassesKhronos.gltf", nil)
	rec := fsys.(recordingFS)
	rec.MapFS["SunglassesKhronos.webp"] = &fstest.MapFile{Data: encodeSolidWebP(want)}

	doc, err := gltf.LoadFS(rec, "SunglassesKhronos.gltf")
	if err != nil {
		t.Fatalf("LoadFS SunglassesKhronos without stripping extensionsRequired: %v", err)
	}
	if len(doc.Textures) != 1 {
		t.Fatalf("textures = %d, want 1", len(doc.Textures))
	}
	tex := doc.Textures[0]
	if tex.Source != -1 || tex.BasisSource != -1 || tex.WebPSource != 0 || tex.ImageIndex() != 0 {
		t.Fatalf("texture[0] = %+v, want Source=-1 BasisSource=-1 WebPSource=0 ImageIndex=0", tex)
	}
	img, err := doc.DecodeImage(tex.ImageIndex())
	if err != nil {
		t.Fatalf("DecodeImage(WebP): %v", err)
	}
	got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	if got != want {
		t.Fatalf("decoded WebP pixel = %+v, want %+v", got, want)
	}
}

func TestTextureWebPPrecedenceAndValidation(t *testing.T) {
	webpColor := color.NRGBA{R: 12, G: 200, B: 90, A: 255}
	pngColor := color.NRGBA{R: 220, G: 30, B: 40, A: 255}
	webpURI := "data:image/webp;base64," + base64.StdEncoding.EncodeToString(encodeSolidWebP(webpColor))
	pngURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(encodeSolidPNG(t, pngColor))
	ktxURI := "data:image/ktx2;base64," + base64.StdEncoding.EncodeToString([]byte{0xab, 'K', 'T', 'X', ' ', '2', '0', 0xbb, '\r', '\n', 0x1a, '\n'})

	raw := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsUsed":     []string{gltf.ExtTextureWebP, "KHR_texture_basisu"},
		"extensionsRequired": []string{gltf.ExtTextureWebP},
		"images": []any{
			map[string]any{"uri": pngURI, "mimeType": "image/png"},
			map[string]any{"uri": webpURI, "mimeType": "image/webp"},
			map[string]any{"uri": ktxURI, "mimeType": "image/ktx2"},
		},
		"textures": []any{
			// WebP wins over PNG fallback.
			map[string]any{
				"source": 0,
				"extensions": map[string]any{
					gltf.ExtTextureWebP: map[string]any{"source": 1},
				},
			},
			// BasisU wins over WebP and PNG fallback.
			map[string]any{
				"source": 0,
				"extensions": map[string]any{
					"KHR_texture_basisu": map[string]any{"source": 2},
					gltf.ExtTextureWebP:  map[string]any{"source": 1},
				},
			},
			// Plain PNG source has WebPSource = -1.
			map[string]any{"source": 0},
		},
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if tex := doc.Textures[0]; tex.Source != 0 || tex.WebPSource != 1 || tex.BasisSource != -1 || tex.ImageIndex() != 1 {
		t.Fatalf("texture[0] = %+v, want Source=0 WebPSource=1 BasisSource=-1 ImageIndex=1", tex)
	}
	if tex := doc.Textures[1]; tex.Source != 0 || tex.WebPSource != 1 || tex.BasisSource != 2 || tex.ImageIndex() != 2 {
		t.Fatalf("texture[1] = %+v, want Source=0 WebPSource=1 BasisSource=2 ImageIndex=2", tex)
	}
	if tex := doc.Textures[2]; tex.Source != 0 || tex.WebPSource != -1 || tex.BasisSource != -1 || tex.ImageIndex() != 0 {
		t.Fatalf("texture[2] = %+v, want Source=0 WebPSource=-1 BasisSource=-1 ImageIndex=0", tex)
	}
	img, err := doc.DecodeImage(doc.Textures[0].ImageIndex())
	if err != nil {
		t.Fatalf("DecodeImage(webp): %v", err)
	}
	if got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); got != webpColor {
		t.Fatalf("texture[0] pixel = %+v, want %+v", got, webpColor)
	}

	// Malformed EXT_texture_webp payloads must return *loaderr.Error.
	badCases := []struct {
		name string
		ext  any
	}{
		{"non_object", "invalid"},
		{"missing_source", map[string]any{}},
		{"null_source", map[string]any{"source": nil}},
		{"float_source", map[string]any{"source": 0.5}},
		{"string_source", map[string]any{"source": "0"}},
		{"negative_source", map[string]any{"source": -1}},
		{"out_of_range_source", map[string]any{"source": 9}},
	}
	for _, tc := range badCases {
		t.Run("malformed_"+tc.name, func(t *testing.T) {
			badDoc := map[string]any{
				"asset":          map[string]any{"version": "2.0"},
				"extensionsUsed": []string{gltf.ExtTextureWebP},
				"images":         []any{map[string]any{"uri": webpURI}},
				"textures": []any{
					map[string]any{"extensions": map[string]any{gltf.ExtTextureWebP: tc.ext}},
				},
			}
			b, _ := json.Marshal(badDoc)
			_, err := gltf.Load(b, nil)
			if err == nil {
				t.Fatalf("expected error for malformed EXT_texture_webp %s", tc.name)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("error %T (%v) is not *loaderr.Error", err, err)
			}
			if !strings.Contains(err.Error(), "textures[0]") {
				t.Fatalf("error %q does not name textures[0]", err.Error())
			}
		})
	}

	// BufferView-backed WebP image decodes cleanly.
	bvColor := color.NRGBA{R: 33, G: 99, B: 177, A: 255}
	bvWebP := encodeSolidWebP(bvColor)
	bvBufURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bvWebP)
	bvDoc := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsUsed":     []string{gltf.ExtTextureWebP},
		"extensionsRequired": []string{gltf.ExtTextureWebP},
		"buffers":            []any{map[string]any{"byteLength": len(bvWebP), "uri": bvBufURI}},
		"bufferViews":        []any{map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": len(bvWebP)}},
		"images":             []any{map[string]any{"bufferView": 0, "mimeType": "image/webp"}},
		"textures":           []any{map[string]any{"extensions": map[string]any{gltf.ExtTextureWebP: map[string]any{"source": 0}}}},
	}
	bvJSON, _ := json.Marshal(bvDoc)
	loadedBV, err := gltf.Load(bvJSON, nil)
	if err != nil {
		t.Fatalf("Load bufferView WebP: %v", err)
	}
	bvImg, err := loadedBV.DecodeImage(loadedBV.Textures[0].ImageIndex())
	if err != nil {
		t.Fatalf("DecodeImage(bufferView WebP): %v", err)
	}
	if got := color.NRGBAModel.Convert(bvImg.At(0, 0)).(color.NRGBA); got != bvColor {
		t.Fatalf("bufferView WebP pixel = %+v, want %+v", got, bvColor)
	}

	// Corrupt WebP image bytes fail cleanly on DecodeImage without panicking.
	corruptDoc := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsUsed":     []string{gltf.ExtTextureWebP},
		"extensionsRequired": []string{gltf.ExtTextureWebP},
		"images":             []any{map[string]any{"uri": "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte("RIFF\x04\x00\x00\x00WEBPbad"))}},
		"textures":           []any{map[string]any{"extensions": map[string]any{gltf.ExtTextureWebP: map[string]any{"source": 0}}}},
	}
	corruptJSON, _ := json.Marshal(corruptDoc)
	loadedCorrupt, err := gltf.Load(corruptJSON, nil)
	if err != nil {
		t.Fatalf("Load corrupt image doc: %v", err)
	}
	if _, err := loadedCorrupt.DecodeImage(0); err == nil {
		t.Fatal("DecodeImage accepted corrupt WebP bytes, want error")
	}
}

func TestMaterialsIORAllowedInExtensionsRequired(t *testing.T) {
	raw := `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["KHR_materials_ior"],
		"extensionsRequired": ["KHR_materials_ior"],
		"materials": [
			{"name": "water", "extensions": {"KHR_materials_ior": {"ior": 1.333}}},
			{"name": "default_ior", "extensions": {"KHR_materials_ior": {}}}
		]
	}`
	doc, err := gltf.Load([]byte(raw), nil)
	if err != nil {
		t.Fatalf("Load with required KHR_materials_ior: %v", err)
	}
	ior, err := doc.Materials[0].IOR()
	if err != nil || ior != 1.333 {
		t.Fatalf("water IOR = %v (%v), want 1.333", ior, err)
	}
	defIOR, err := doc.Materials[1].IOR()
	if err != nil || defIOR != 1.5 {
		t.Fatalf("default_ior IOR = %v (%v), want 1.5", defIOR, err)
	}

	// Unknown required extensions must still be rejected with *loaderr.Error.
	unknownReq := `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["EXT_unknown_future_extension"],
		"extensionsRequired": ["EXT_unknown_future_extension"]
	}`
	_, err = gltf.Load([]byte(unknownReq), nil)
	if err == nil {
		t.Fatal("Load accepted unknown required extension, want error")
	}
	if _, ok := loaderr.As(err); !ok {
		t.Fatalf("unknown required extension error %T (%v) is not *loaderr.Error", err, err)
	}
	if !strings.Contains(err.Error(), "EXT_unknown_future_extension") {
		t.Fatalf("unknown required extension error %q does not name extension", err.Error())
	}
}

func TestXMPJSONLDParsingAndEntityResolution(t *testing.T) {
	posBin := floats(0, 0, 0, 1, 0, 0, 0, 1, 0)
	timeBin := floats(0, 1)
	transBin := floats(0, 0, 0, 1, 0, 0)
	bin := append(append(append([]byte(nil), posBin...), timeBin...), transBin...)
	bufURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)
	pngURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(encodeSolidPNG(t, color.NRGBA{R: 255, A: 255}))

	raw := map[string]any{
		"asset": map[string]any{
			"version": "2.0",
			"extensions": map[string]any{
				gltf.ExtXMPJSONLD: map[string]any{"packet": 0},
			},
		},
		"extensionsUsed":     []string{gltf.ExtXMPJSONLD},
		"extensionsRequired": []string{gltf.ExtXMPJSONLD},
		"extensions": map[string]any{
			gltf.ExtXMPJSONLD: map[string]any{
				"packets": []any{
					map[string]any{
						"@context": map[string]any{
							"dc":  "http://purl.org/dc/elements/1.1/",
							"xmp": "http://ns.adobe.com/xap/1.0/",
						},
						"dc:title":        map[string]any{"@value": "Asset Title"},
						"xmp:CreatorTool": "nsgo-test",
					},
					map[string]any{
						"@context": map[string]any{
							"dc": "http://purl.org/dc/elements/1.1/",
						},
						"dc:description": "Entity Metadata",
					},
				},
			},
		},
		"buffers": []any{map[string]any{"byteLength": len(bin), "uri": bufURI}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": len(posBin)},
			map[string]any{"buffer": 0, "byteOffset": len(posBin), "byteLength": len(timeBin)},
			map[string]any{"buffer": 0, "byteOffset": len(posBin) + len(timeBin), "byteLength": len(transBin)},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 2, "type": "SCALAR"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
		"images": []any{
			map[string]any{"uri": pngURI, "extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 1}}},
			map[string]any{"uri": pngURI},
		},
		"materials": []any{
			map[string]any{"name": "mat", "extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 1}}},
		},
		"meshes": []any{
			map[string]any{
				"name":       "mesh",
				"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0}, "material": 0}},
				"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 1}},
			},
		},
		"nodes": []any{
			map[string]any{"name": "node", "mesh": 0, "extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 1}}},
		},
		"scenes": []any{
			map[string]any{"name": "scene", "nodes": []int{0}, "extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 0}}},
		},
		"animations": []any{
			map[string]any{
				"name":       "anim",
				"samplers":   []any{map[string]any{"input": 1, "output": 2}},
				"channels":   []any{map[string]any{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}}},
				"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 1}},
			},
		},
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load XMP doc: %v", err)
	}
	if len(doc.XMPPackets) != 2 {
		t.Fatalf("XMPPackets = %d, want 2", len(doc.XMPPackets))
	}

	assetPkt, err := doc.AssetXMP()
	if err != nil || assetPkt == nil {
		t.Fatalf("AssetXMP = (%v, %v), want packet 0", assetPkt, err)
	}
	if uri, ok := assetPkt.NamespaceURI("dc"); !ok || uri != "http://purl.org/dc/elements/1.1/" {
		t.Fatalf("dc namespace = (%q, %v)", uri, ok)
	}
	if title, ok := assetPkt.String("dc:title"); !ok || title != "Asset Title" {
		t.Fatalf("dc:title = (%q, %v), want Asset Title", title, ok)
	}
	if tool, ok := assetPkt.String("xmp:CreatorTool"); !ok || tool != "nsgo-test" {
		t.Fatalf("xmp:CreatorTool = (%q, %v), want nsgo-test", tool, ok)
	}
	if prop, ok := assetPkt.Property("xmp:CreatorTool"); !ok || string(prop) != `"nsgo-test"` {
		t.Fatalf("Property(xmp:CreatorTool) = (%s, %v)", prop, ok)
	}

	if pkt, err := doc.SceneXMP(0); err != nil || pkt != &doc.XMPPackets[0] {
		t.Fatalf("SceneXMP(0) = (%p, %v), want packet 0", pkt, err)
	}
	for name, fn := range map[string]func() (*gltf.XMPPacket, error){
		"NodeXMP":      func() (*gltf.XMPPacket, error) { return doc.NodeXMP(0) },
		"MeshXMP":      func() (*gltf.XMPPacket, error) { return doc.MeshXMP(0) },
		"MaterialXMP":  func() (*gltf.XMPPacket, error) { return doc.MaterialXMP(0) },
		"ImageXMP":     func() (*gltf.XMPPacket, error) { return doc.ImageXMP(0) },
		"AnimationXMP": func() (*gltf.XMPPacket, error) { return doc.AnimationXMP(0) },
	} {
		pkt, err := fn()
		if err != nil || pkt != &doc.XMPPackets[1] {
			t.Fatalf("%s = (%p, %v), want packet 1", name, pkt, err)
		}
		if desc, ok := pkt.String("dc:description"); !ok || desc != "Entity Metadata" {
			t.Fatalf("%s dc:description = (%q, %v)", name, desc, ok)
		}
	}
	// Image 1 has no XMP extension.
	if pkt, err := doc.ImageXMP(1); err != nil || pkt != nil {
		t.Fatalf("ImageXMP(1) = (%v, %v), want (nil, nil)", pkt, err)
	}
	// Out-of-range and negative entity indices return errors on all indexed *XMP accessors.
	for name, fn := range map[string]func() (*gltf.XMPPacket, error){
		"SceneXMP(-1)":     func() (*gltf.XMPPacket, error) { return doc.SceneXMP(-1) },
		"NodeXMP(-1)":      func() (*gltf.XMPPacket, error) { return doc.NodeXMP(-1) },
		"NodeXMP(5)":       func() (*gltf.XMPPacket, error) { return doc.NodeXMP(5) },
		"MeshXMP(-1)":      func() (*gltf.XMPPacket, error) { return doc.MeshXMP(-1) },
		"MaterialXMP(-1)":  func() (*gltf.XMPPacket, error) { return doc.MaterialXMP(-1) },
		"ImageXMP(-1)":     func() (*gltf.XMPPacket, error) { return doc.ImageXMP(-1) },
		"AnimationXMP(-1)": func() (*gltf.XMPPacket, error) { return doc.AnimationXMP(-1) },
	} {
		if _, err := fn(); err == nil {
			t.Fatalf("%s succeeded, want out-of-range error", name)
		}
	}

	// Nil *Document returns an error on all 7 *XMP accessors.
	var nilDoc *gltf.Document
	for name, fn := range map[string]func() (*gltf.XMPPacket, error){
		"AssetXMP":     func() (*gltf.XMPPacket, error) { return nilDoc.AssetXMP() },
		"SceneXMP":     func() (*gltf.XMPPacket, error) { return nilDoc.SceneXMP(0) },
		"NodeXMP":      func() (*gltf.XMPPacket, error) { return nilDoc.NodeXMP(0) },
		"MeshXMP":      func() (*gltf.XMPPacket, error) { return nilDoc.MeshXMP(0) },
		"MaterialXMP":  func() (*gltf.XMPPacket, error) { return nilDoc.MaterialXMP(0) },
		"ImageXMP":     func() (*gltf.XMPPacket, error) { return nilDoc.ImageXMP(0) },
		"AnimationXMP": func() (*gltf.XMPPacket, error) { return nilDoc.AnimationXMP(0) },
	} {
		if _, err := fn(); err == nil {
			t.Fatalf("nilDoc.%s succeeded, want error", name)
		}
	}
}

func TestXMPJSONLDRejectsMalformedAndOutOfBounds(t *testing.T) {
	validRoot := map[string]any{
		gltf.ExtXMPJSONLD: map[string]any{
			"packets": []any{
				map[string]any{"@context": map[string]any{"dc": "http://purl.org/dc/elements/1.1/"}},
			},
		},
	}
	cases := []struct {
		name     string
		doc      map[string]any
		wantPath string
	}{
		{
			name: "root_not_object",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": map[string]any{gltf.ExtXMPJSONLD: "bad"},
			},
			wantPath: "extensions.KHR_xmp_json_ld",
		},
		{
			name: "empty_packets",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packets": []any{}}},
			},
			wantPath: "extensions.KHR_xmp_json_ld.packets",
		},
		{
			name: "packet_not_object",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packets": []any{123}}},
			},
			wantPath: "extensions.KHR_xmp_json_ld.packets[0]",
		},
		{
			name: "missing_context",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packets": []any{map[string]any{"dc:title": "x"}}}},
			},
			wantPath: "@context",
		},
		{
			name: "non_string_context_uri",
			doc: map[string]any{
				"asset": map[string]any{"version": "2.0"},
				"extensions": map[string]any{
					gltf.ExtXMPJSONLD: map[string]any{
						"packets": []any{map[string]any{"@context": map[string]any{"dc": 42}}},
					},
				},
			},
			wantPath: "@context.dc",
		},
		{
			name: "asset_packet_without_root_packets",
			doc: map[string]any{
				"asset": map[string]any{
					"version":    "2.0",
					"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 0}},
				},
			},
			wantPath: "asset.extensions.KHR_xmp_json_ld.packet",
		},
		{
			name: "node_packet_out_of_bounds",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": validRoot,
				"nodes": []any{
					map[string]any{"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 2}}},
				},
			},
			wantPath: "nodes[0].extensions.KHR_xmp_json_ld.packet",
		},
		{
			name: "material_packet_negative",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": validRoot,
				"materials": []any{
					map[string]any{"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": -1}}},
				},
			},
			wantPath: "materials[0].extensions.KHR_xmp_json_ld.packet",
		},
		{
			name: "scene_packet_float",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": validRoot,
				"scenes": []any{
					map[string]any{"extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{"packet": 0.5}}},
				},
			},
			wantPath: "scenes[0].extensions.KHR_xmp_json_ld.packet",
		},
		{
			name: "image_packet_missing",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": validRoot,
				"images": []any{
					map[string]any{"uri": "a.png", "extensions": map[string]any{gltf.ExtXMPJSONLD: map[string]any{}}},
				},
			},
			wantPath: "images[0].extensions.KHR_xmp_json_ld.packet",
		},
		{
			name: "node_entity_extension_not_object",
			doc: map[string]any{
				"asset":      map[string]any{"version": "2.0"},
				"extensions": validRoot,
				"nodes": []any{
					map[string]any{"extensions": map[string]any{gltf.ExtXMPJSONLD: "bad"}},
				},
			},
			wantPath: "nodes[0].extensions.KHR_xmp_json_ld",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.doc)
			if err != nil {
				t.Fatal(err)
			}
			_, err = gltf.Load(data, nil)
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("error %T (%v) is not *loaderr.Error", err, err)
			}
			if !strings.Contains(err.Error(), tc.wantPath) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantPath)
			}
		})
	}
}
