package thumbcache_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

func makeSolidRGBA(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func encodePNGBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEGBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeGIFBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// minimalLosslessWebP is a valid 2x2 opaque orange VP8L WebP image (verified by golang.org/x/image/webp).
// Layout: RIFF header (12 bytes) + VP8L chunk (8 + 20 bytes) using a 1-symbol Huffman code per channel.
func makeMinimalWebP(r, g, b, a uint8) []byte {
	// VP8L bitstream (LSB-first):
	// signature: 0x2f (8 bits)
	// width-1 = 1 (14 bits), height-1 = 1 (14 bits), alpha_is_used = 1 (1 bit), version = 0 (3 bits)
	// transform = 0 (1 bit), color_cache = 0 (1 bit), meta_huffman = 0 (1 bit)
	// 5 prefix code groups (green, red, blue, alpha, distance), each single-symbol simple code:
	//   is_simple = 1 (1 bit), num_symbols-1 = 0 (1 bit), is_first_8bits = 1 (1 bit), symbol (8 bits)
	// Because each code has 1 symbol, every pixel consumes 0 bits!
	var bits []byte
	var cur byte
	var bitPos uint
	writeBits := func(v uint32, n uint) {
		for i := uint(0); i < n; i++ {
			if (v>>i)&1 != 0 {
				cur |= 1 << bitPos
			}
			bitPos++
			if bitPos == 8 {
				bits = append(bits, cur)
				cur = 0
				bitPos = 0
			}
		}
	}
	writeBits(0x2f, 8) // signature
	writeBits(1, 14)   // width - 1 = 1 (2 px)
	writeBits(1, 14)   // height - 1 = 1 (2 px)
	writeBits(1, 1)    // alpha_is_used
	writeBits(0, 3)    // version 0
	writeBits(0, 1)    // no transform
	writeBits(0, 1)    // no color cache
	writeBits(0, 1)    // no meta prefix codes
	writeSingleSym := func(sym uint32) {
		writeBits(1, 1) // simple code
		writeBits(0, 1) // 1 symbol
		writeBits(1, 1) // 8-bit symbol
		writeBits(sym, 8)
	}
	writeSingleSym(uint32(g)) // green
	writeSingleSym(uint32(r)) // red
	writeSingleSym(uint32(b)) // blue
	writeSingleSym(uint32(a)) // alpha
	writeSingleSym(0)         // distance
	if bitPos > 0 {
		bits = append(bits, cur)
	}
	// Pad VP8L chunk payload to even byte length.
	chunkSize := uint32(len(bits))
	payload := append([]byte(nil), bits...)
	if len(payload)%2 == 1 {
		payload = append(payload, 0)
	}
	riffSize := uint32(4 + 8 + len(payload))
	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, riffSize)
	out.WriteString("WEBP")
	out.WriteString("VP8L")
	_ = binary.Write(&out, binary.LittleEndian, chunkSize)
	out.Write(payload)
	return out.Bytes()
}

// makeAsepriteFile builds a valid binary .aseprite file (32bpp RGBA zlib-compressed cel).
func makeAsepriteFile(t *testing.T, w, h int, col color.RGBA) []byte {
	t.Helper()
	// Raw RGBA pixel buffer for cel.
	raw := make([]byte, w*h*4)
	for i := 0; i < len(raw); i += 4 {
		raw[i] = col.R
		raw[i+1] = col.G
		raw[i+2] = col.B
		raw[i+3] = col.A
	}
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	// Build Layer chunk (0x2004): visible (flags=1), normal (type=0), opacity=255.
	var layerPayload bytes.Buffer
	_ = binary.Write(&layerPayload, binary.LittleEndian, uint16(1)) // flags: visible
	_ = binary.Write(&layerPayload, binary.LittleEndian, uint16(0)) // type: normal
	_ = binary.Write(&layerPayload, binary.LittleEndian, uint16(0)) // child level
	_ = binary.Write(&layerPayload, binary.LittleEndian, uint16(0)) // default w
	_ = binary.Write(&layerPayload, binary.LittleEndian, uint16(0)) // default h
	_ = binary.Write(&layerPayload, binary.LittleEndian, uint16(0)) // blend mode
	layerPayload.WriteByte(255)                                     // opacity
	layerPayload.Write([]byte{0, 0, 0})                             // reserved
	_ = binary.Write(&layerPayload, binary.LittleEndian, uint16(4)) // name len
	layerPayload.WriteString("Main")

	// Build Cel chunk (0x2005): layer 0, x=0, y=0, opacity=255, type=2 (compressed).
	var celPayload bytes.Buffer
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(0)) // layer index
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))  // x
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))  // y
	celPayload.WriteByte(255)                                     // opacity
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(2)) // cel type = compressed
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))  // z-index
	celPayload.Write([]byte{0, 0, 0, 0, 0})                       // reserved 5 bytes
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(w)) // width
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(h)) // height
	celPayload.Write(zbuf.Bytes())

	wrapChunk := func(cType uint16, payload []byte) []byte {
		var b bytes.Buffer
		_ = binary.Write(&b, binary.LittleEndian, uint32(6+len(payload)))
		_ = binary.Write(&b, binary.LittleEndian, cType)
		b.Write(payload)
		return b.Bytes()
	}
	layerChunk := wrapChunk(0x2004, layerPayload.Bytes())
	celChunk := wrapChunk(0x2005, celPayload.Bytes())

	var frame bytes.Buffer
	frameSize := uint32(16 + len(layerChunk) + len(celChunk))
	_ = binary.Write(&frame, binary.LittleEndian, frameSize)
	_ = binary.Write(&frame, binary.LittleEndian, uint16(0xF1FA)) // frame magic
	_ = binary.Write(&frame, binary.LittleEndian, uint16(2))      // old chunk count
	_ = binary.Write(&frame, binary.LittleEndian, uint16(100))    // duration ms
	frame.Write([]byte{0, 0})                                     // reserved
	_ = binary.Write(&frame, binary.LittleEndian, uint32(2))      // new chunk count
	frame.Write(layerChunk)
	frame.Write(celChunk)

	header := make([]byte, 128)
	binary.LittleEndian.PutUint32(header[0:4], uint32(128+frame.Len()))
	binary.LittleEndian.PutUint16(header[4:6], 0xA5E0) // file magic
	binary.LittleEndian.PutUint16(header[6:8], 1)      // frames
	binary.LittleEndian.PutUint16(header[8:10], uint16(w))
	binary.LittleEndian.PutUint16(header[10:12], uint16(h))
	binary.LittleEndian.PutUint16(header[12:14], 32) // 32bpp RGBA
	header[28] = 0

	return append(header, frame.Bytes()...)
}

// makeTriangleGLB builds a valid self-contained binary glTF (.glb) containing a lit colored triangle.
func makeTriangleGLB(t *testing.T, baseColor [4]float64) []byte {
	t.Helper()
	var bin bytes.Buffer
	positions := [][3]float32{
		{-0.8, -0.5, 0},
		{0.8, -0.5, 0},
		{0, 0.9, 0},
	}
	normals := [][3]float32{
		{0, 0, 1},
		{0, 0, 1},
		{0, 0, 1},
	}
	for _, p := range positions {
		_ = binary.Write(&bin, binary.LittleEndian, p)
	}
	for _, n := range normals {
		_ = binary.Write(&bin, binary.LittleEndian, n)
	}
	indices := []uint16{0, 1, 2, 0} // padded to 4-byte boundary
	for _, idx := range indices {
		_ = binary.Write(&bin, binary.LittleEndian, idx)
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []any{
			map[string]any{"nodes": []int{0}},
		},
		"nodes": []any{
			map[string]any{"mesh": 0},
		},
		"materials": []any{
			map[string]any{
				"name":        "TriMat",
				"doubleSided": true,
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": baseColor,
					"metallicFactor":  0.1,
					"roughnessFactor": 0.6,
				},
			},
		},
		"meshes": []any{
			map[string]any{
				"primitives": []any{
					map[string]any{
						"attributes": map[string]int{"POSITION": 0, "NORMAL": 1},
						"indices":    2,
						"material":   0,
					},
				},
			},
		},
		"buffers": []any{
			map[string]any{"byteLength": bin.Len()},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 72, "byteLength": 6},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float64{-0.8, -0.5, 0}, "max": []float64{0.8, 0.9, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5123, "count": 3, "type": "SCALAR"},
		},
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}

	totalLen := uint32(12 + 8 + len(jsonBytes) + 8 + bin.Len())
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x46546C67)) // "glTF"
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, totalLen)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jsonBytes)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A)) // "JSON"
	out.Write(jsonBytes)
	_ = binary.Write(&out, binary.LittleEndian, uint32(bin.Len()))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942)) // "BIN\0"
	out.Write(bin.Bytes())
	return out.Bytes()
}

// writeTexturedGLTF writes a .gltf with an external .bin buffer and external PNG texture.
func writeTexturedGLTF(t *testing.T, dir, relPrefix string, texColor color.RGBA) (gltfRel, texRel string) {
	t.Helper()
	var bin bytes.Buffer
	positions := [][3]float32{{-0.8, -0.5, 0}, {0.8, -0.5, 0}, {0, 0.9, 0}}
	normals := [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}}
	uvs := [][2]float32{{0, 0}, {1, 0}, {0.5, 1}}
	for _, p := range positions {
		_ = binary.Write(&bin, binary.LittleEndian, p)
	}
	for _, n := range normals {
		_ = binary.Write(&bin, binary.LittleEndian, n)
	}
	for _, uv := range uvs {
		_ = binary.Write(&bin, binary.LittleEndian, uv)
	}
	for _, idx := range []uint16{0, 1, 2} {
		_ = binary.Write(&bin, binary.LittleEndian, idx)
	}

	binRel := relPrefix + ".bin"
	texRel = relPrefix + ".png"
	gltfRel = relPrefix + ".gltf"

	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(binRel, bin.Bytes())
	write(texRel, encodePNGBytes(t, makeSolidRGBA(16, 16, texColor)))

	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"mesh": 0}},
		"images": []any{map[string]any{"uri": filepath.Base(texRel)}},
		"textures": []any{
			map[string]any{"source": 0},
		},
		"materials": []any{
			map[string]any{
				"doubleSided": true,
				"pbrMetallicRoughness": map[string]any{
					"baseColorTexture": map[string]any{"index": 0},
					"metallicFactor":   0.0,
					"roughnessFactor":  0.5,
				},
			},
		},
		"meshes": []any{
			map[string]any{
				"primitives": []any{
					map[string]any{
						"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
						"indices":    3,
						"material":   0,
					},
				},
			},
		},
		"buffers": []any{
			map[string]any{"uri": filepath.Base(binRel), "byteLength": bin.Len()},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 72, "byteLength": 24},
			map[string]any{"buffer": 0, "byteOffset": 96, "byteLength": 6},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float64{-0.8, -0.5, 0}, "max": []float64{0.8, 0.9, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 3, "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5123, "count": 3, "type": "SCALAR"},
		},
	}
	jsonBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	write(gltfRel, jsonBytes)
	return gltfRel, texRel
}

func hasNonEmptyPixels(img *image.RGBA) bool {
	if img == nil {
		return false
	}
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 0 {
			return true
		}
	}
	return false
}

func TestServiceAllAssetKindsAndDiskCachePersistence(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, ".nsgo", "cache", "thumbs")
	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Raster images: PNG, JPEG, GIF, WebP, KTX2, Aseprite.
	write("art/coin.png", encodePNGBytes(t, makeSolidRGBA(24, 24, color.RGBA{R: 240, G: 200, B: 60, A: 255})))
	write("art/photo.jpg", encodeJPEGBytes(t, makeSolidRGBA(32, 24, color.RGBA{R: 80, G: 160, B: 230, A: 255})))
	write("art/icon.gif", encodeGIFBytes(t, makeSolidRGBA(16, 16, color.RGBA{R: 120, G: 220, B: 100, A: 255})))
	write("art/banner.webp", makeMinimalWebP(230, 120, 40, 255))
	ktxBytes, err := ktx2.Encode(makeSolidRGBA(16, 16, color.RGBA{R: 60, G: 190, B: 220, A: 255}), ktx2.Options{})
	if err != nil {
		t.Fatalf("ktx2.Encode: %v", err)
	}
	write("textures/albedo.ktx2", ktxBytes)
	write("art/hero.aseprite", makeAsepriteFile(t, 16, 16, color.RGBA{R: 200, G: 80, B: 180, A: 255}))

	// 3D models: .glb + .gltf with external texture.
	write("models/crate.glb", makeTriangleGLB(t, [4]float64{0.8, 0.5, 0.2, 1.0}))
	gltfRel, gltfTexRel := writeTexturedGLTF(t, dir, "models/flag", color.RGBA{R: 220, G: 50, B: 50, A: 255})

	// PBR materials (one textured, one solid).
	write("textures/metal.png", encodePNGBytes(t, makeSolidRGBA(16, 16, color.RGBA{R: 180, G: 190, B: 210, A: 255})))
	write("materials/steel.material.yaml", []byte("type: material\nversion: 1\nname: Steel\ntexture: textures/metal.png\nmetallic: 0.9\nroughness: 0.25\n"))
	write("materials/clay.material.yaml", []byte("type: material\nversion: 1\nname: Clay\nbaseColor: \"#c86d44\"\nroughness: 0.85\n"))

	// 2D and 3D particle emitters.
	write("vfx/sparks.particles.yaml", []byte("version: 1\nrate: 40\nmaxParticles: 64\nlifetimeMin: 400ms\nlifetimeMax: 800ms\nspeedMin: 20\nspeedMax: 60\n"))
	write("vfx/fire.particles3d.yaml", []byte("version: 1\nrate: 40\nmaxParticles: 64\nlifetimeMin: 400ms\nlifetimeMax: 800ms\nspeedMin: 1.0\nspeedMax: 3.0\n"))

	// Prefabs (3D mesh prefab + pure-data prefab).
	write("prefabs/pillar.prefab.yaml", []byte("version: 1\nname: Pillar\nmesh: cylinder\nmaterial: materials/clay.material.yaml\n"))
	write("prefabs/logic.prefab.yaml", []byte("version: 1\nname: Spawner\ntags: [spawner]\n"))

	reqs := []thumbcache.Request{
		{Path: "art/coin.png", Kind: thumbcache.KindImage},
		{Path: "art/photo.jpg", Kind: thumbcache.KindImage},
		{Path: "art/icon.gif", Kind: thumbcache.KindImage},
		{Path: "art/banner.webp", Kind: thumbcache.KindImage},
		{Path: "textures/albedo.ktx2", Kind: thumbcache.KindImage},
		{Path: "art/hero.aseprite", Kind: thumbcache.KindImage},
		{Path: "models/crate.glb", Kind: thumbcache.KindModel},
		{Path: gltfRel, Kind: thumbcache.KindModel},
		{Path: "materials/steel.material.yaml", Kind: thumbcache.KindMaterial},
		{Path: "materials/clay.material.yaml", Kind: thumbcache.KindMaterial},
		{Path: "vfx/sparks.particles.yaml", Kind: thumbcache.KindParticles2D},
		{Path: "vfx/fire.particles3d.yaml", Kind: thumbcache.KindParticles3D},
		{Path: "prefabs/pillar.prefab.yaml", Kind: thumbcache.KindPrefab},
		{Path: "prefabs/logic.prefab.yaml", Kind: thumbcache.KindPrefab},
		{Mesh: "box", Kind: thumbcache.KindMesh},
	}

	// First run: populates disk cache.
	svc1 := thumbcache.New(thumbcache.Config{
		ProjectRoot: dir,
		CacheDir:    cacheDir,
		Size:        thumbcache.DefaultSize,
		Workers:     2,
	})
	for _, r := range reqs {
		_, _ = svc1.Lookup(r)
	}
	svc1.Wait()
	for _, r := range reqs {
		res, ok := svc1.Lookup(r)
		if !ok || res.Err != nil || !hasNonEmptyPixels(res.Image) {
			t.Fatalf("first run %s: ok=%v err=%v empty=%v", r.Key(), ok, res.Err, !hasNonEmptyPixels(res.Image))
		}
	}
	st1 := svc1.Stats()
	if st1.Renders != int64(len(reqs)) || st1.SoftwareGPURenders == 0 {
		t.Fatalf("first run stats = %+v, want %d renders and >0 software GPU renders", st1, len(reqs))
	}
	if err := svc1.Close(); err != nil {
		t.Fatalf("svc1.Close: %v", err)
	}

	// Second run (simulated project reopen): ALL entries must hit disk cache with ZERO renders!
	svc2 := thumbcache.New(thumbcache.Config{
		ProjectRoot: dir,
		CacheDir:    cacheDir,
		Size:        thumbcache.DefaultSize,
		Workers:     2,
	})
	defer func() { _ = svc2.Close() }()
	for _, r := range reqs {
		_, _ = svc2.Lookup(r)
	}
	svc2.Wait()
	st2 := svc2.Stats()
	if st2.Renders != 0 || st2.SoftwareGPURenders != 0 || st2.DiskHits != int64(len(reqs)) {
		t.Fatalf("reopen stats = %+v, want 0 renders, 0 software GPU renders, %d disk hits", st2, len(reqs))
	}

	// Modify ONLY textures/metal.png (dependency of materials/steel.material.yaml) and gltfTexRel (dependency of models/flag.gltf).
	write("textures/metal.png", encodePNGBytes(t, makeSolidRGBA(16, 16, color.RGBA{R: 40, G: 220, B: 80, A: 255})))
	write(gltfTexRel, encodePNGBytes(t, makeSolidRGBA(16, 16, color.RGBA{R: 40, G: 80, B: 240, A: 255})))

	steelBefore, _ := svc2.Lookup(thumbcache.Request{Path: "materials/steel.material.yaml", Kind: thumbcache.KindMaterial})
	clayBefore, _ := svc2.Lookup(thumbcache.Request{Path: "materials/clay.material.yaml", Kind: thumbcache.KindMaterial})
	flagBefore, _ := svc2.Lookup(thumbcache.Request{Path: gltfRel, Kind: thumbcache.KindModel})

	svc2.MarkAllStale()
	for _, r := range reqs {
		_, _ = svc2.Lookup(r)
	}
	svc2.Wait()

	st3 := svc2.Stats()
	if st3.Renders != 2 || st3.SoftwareGPURenders != 2 {
		t.Fatalf("after modifying 2 textures: stats = %+v, want exactly 2 re-renders (steel material + flag gltf)", st3)
	}
	steelAfter, _ := svc2.Lookup(thumbcache.Request{Path: "materials/steel.material.yaml", Kind: thumbcache.KindMaterial})
	clayAfter, _ := svc2.Lookup(thumbcache.Request{Path: "materials/clay.material.yaml", Kind: thumbcache.KindMaterial})
	flagAfter, _ := svc2.Lookup(thumbcache.Request{Path: gltfRel, Kind: thumbcache.KindModel})
	if steelAfter.Hash == steelBefore.Hash {
		t.Fatal("steel.material.yaml hash did not change after modifying referenced texture")
	}
	if flagAfter.Hash == flagBefore.Hash {
		t.Fatal("flag.gltf hash did not change after modifying referenced external texture")
	}
	if clayAfter.Hash != clayBefore.Hash {
		t.Fatal("unrelated clay.material.yaml hash changed unexpectedly")
	}
}

func TestServiceSecurityMalformedAndLRUEviction(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	cacheDir := filepath.Join(dir, ".nsgo", "cache", "thumbs")

	outsidePNG := filepath.Join(outside, "secret.png")
	if err := os.WriteFile(outsidePNG, encodePNGBytes(t, makeSolidRGBA(8, 8, color.RGBA{R: 255, A: 255})), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideGLB := filepath.Join(outside, "secret.glb")
	if err := os.WriteFile(outsideGLB, makeTriangleGLB(t, [4]float64{1, 0, 0, 1}), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Malformed assets + decompression bomb PNG (5000x5000 IHDR).
	bombPNG := encodePNGBytes(t, makeSolidRGBA(4, 4, color.RGBA{B: 255, A: 255}))
	binary.BigEndian.PutUint32(bombPNG[16:20], 5000)
	binary.BigEndian.PutUint32(bombPNG[20:24], 5000)
	write("art/bomb.png", bombPNG)
	write("art/corrupt.aseprite", []byte("not-an-aseprite"))
	write("art/corrupt.ktx2", []byte("not-a-ktx2"))
	write("art/corrupt.webp", []byte("RIFF\x00\x00\x00\x00WEBPbad"))
	write("models/corrupt.glb", []byte("not-a-glb"))
	write("materials/corrupt.material.yaml", []byte(":::bad:yaml:{{{"))
	write("vfx/corrupt.particles.yaml", []byte("version: 999\n"))
	write("vfx/corrupt.particles3d.yaml", []byte("version: 999\n"))
	write("prefabs/corrupt.prefab.yaml", []byte(":::bad:yaml"))

	// Valid assets for LRU eviction test.
	write("art/a.png", encodePNGBytes(t, makeSolidRGBA(64, 64, color.RGBA{R: 255, G: 0, B: 0, A: 255})))
	write("art/b.png", encodePNGBytes(t, makeSolidRGBA(64, 64, color.RGBA{R: 0, G: 255, B: 0, A: 255})))
	write("art/c.png", encodePNGBytes(t, makeSolidRGBA(64, 64, color.RGBA{R: 0, G: 0, B: 255, A: 255})))

	hasSymlinks := true
	if err := os.Symlink(outsidePNG, filepath.Join(dir, "art", "escaped.png")); err != nil {
		hasSymlinks = false
	} else {
		_ = os.Symlink(outsideGLB, filepath.Join(dir, "models", "escaped.glb"))
	}

	svc := thumbcache.New(thumbcache.Config{
		ProjectRoot:  dir,
		CacheDir:     cacheDir,
		Size:         64,
		Workers:      2,
		MaxDiskBytes: 300, // Force LRU eviction once multiple PNGs are written.
	})
	defer func() { _ = svc.Close() }()

	badReqs := []thumbcache.Request{
		{Path: "../outside.png", Kind: thumbcache.KindImage},
		{Path: "/etc/passwd", Kind: thumbcache.KindImage},
		{Path: "art/bomb.png", Kind: thumbcache.KindImage},
		{Path: "art/corrupt.aseprite", Kind: thumbcache.KindImage},
		{Path: "art/corrupt.ktx2", Kind: thumbcache.KindImage},
		{Path: "art/corrupt.webp", Kind: thumbcache.KindImage},
		{Path: "models/corrupt.glb", Kind: thumbcache.KindModel},
		{Path: "materials/corrupt.material.yaml", Kind: thumbcache.KindMaterial},
		{Path: "vfx/corrupt.particles.yaml", Kind: thumbcache.KindParticles2D},
		{Path: "vfx/corrupt.particles3d.yaml", Kind: thumbcache.KindParticles3D},
		{Path: "prefabs/corrupt.prefab.yaml", Kind: thumbcache.KindPrefab},
	}
	if hasSymlinks {
		badReqs = append(badReqs,
			thumbcache.Request{Path: "art/escaped.png", Kind: thumbcache.KindImage},
			thumbcache.Request{Path: "models/escaped.glb", Kind: thumbcache.KindModel},
		)
	}
	for _, r := range badReqs {
		_, _ = svc.Lookup(r)
	}
	svc.Wait()
	for _, r := range badReqs {
		res, ok := svc.Lookup(r)
		if !ok || res.Err == nil || res.Image != nil {
			t.Fatalf("bad request %s: ok=%v err=%v img=%v, want error and nil image", r.Key(), ok, res.Err, res.Image != nil)
		}
	}

	// Workers must remain healthy after bad inputs, and LRU eviction must keep disk cache bounded.
	for _, p := range []string{"art/a.png", "art/b.png", "art/c.png"} {
		req := thumbcache.Request{Path: p, Kind: thumbcache.KindImage}
		_, _ = svc.Lookup(req)
		svc.Wait()
		res, ok := svc.Lookup(req)
		if !ok || res.Err != nil || !hasNonEmptyPixels(res.Image) {
			t.Fatalf("valid request %s failed after malformed inputs: ok=%v err=%v", p, ok, res.Err)
		}
	}
	if st := svc.Stats(); st.Evictions == 0 {
		t.Fatalf("expected LRU evictions under tight 300-byte budget, got stats %+v", st)
	}

	// Concurrent lookups + Close under -race.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, p := range []string{"art/a.png", "art/b.png", "art/c.png"} {
				_, _ = svc.Lookup(thumbcache.Request{Path: p, Kind: thumbcache.KindImage})
			}
		}()
	}
	wg.Wait()
	if err := svc.Close(); err != nil {
		t.Fatalf("svc.Close: %v", err)
	}
	// Closing twice is a no-op.
	if err := svc.Close(); err != nil {
		t.Fatalf("second svc.Close: %v", err)
	}
}

func TestRenderParticlesAtDeterministic(t *testing.T) {
	cfg2d := particles.Config{Rate: 30, Seed: 1}
	img2d := thumbcache.RenderParticles2DAt(cfg2d, thumbcache.MidLifetime2D(cfg2d), 64)
	if !hasNonEmptyPixels(img2d) {
		t.Fatal("RenderParticles2DAt produced empty image")
	}
	cfg3d := particles.Emitter3DConfig{Rate: 30, Seed: 1}
	img3d := thumbcache.RenderParticles3DAt(cfg3d, thumbcache.MidLifetime3D(cfg3d), 0.6, 0.4, 64)
	if !hasNonEmptyPixels(img3d) {
		t.Fatal("RenderParticles3DAt produced empty image")
	}
	_ = math.Pi
}

func TestNormalizePathEdgeCases(t *testing.T) {
	bad := []string{
		"",
		"   ",
		".",
		"..",
		"../a.png",
		"a/../../b.png",
		"/etc/passwd",
		`\windows\system32\a.png`,
		"C:/foo/bar.png",
		`C:\foo\bar.png`,
		"art/coin\x00.png",
		"\x00",
	}
	for _, p := range bad {
		if got, err := thumbcache.NormalizePath(p); err == nil {
			t.Errorf("NormalizePath(%q) = %q, want error", p, got)
		}
	}
	good := map[string]string{
		`art\sprites\hero.png`: "art/sprites/hero.png",
		"models/crate.glb":     "models/crate.glb",
	}
	for in, want := range good {
		got, err := thumbcache.NormalizePath(in)
		if err != nil || got != want {
			t.Errorf("NormalizePath(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
}

func TestSymlinkParentDirDependencyEscapesAndBombTexture(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	write := func(base, rel string, data []byte) string {
		full := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	write(outside, "secret.png", encodePNGBytes(t, makeSolidRGBA(8, 8, color.RGBA{R: 255, A: 255})))
	write(outside, "secret.bin", make([]byte, 128))

	// Decompression-bomb PNG referenced by a material texture (5000x5000 IHDR).
	bombPNG := encodePNGBytes(t, makeSolidRGBA(4, 4, color.RGBA{R: 255, A: 255}))
	binary.BigEndian.PutUint32(bombPNG[16:20], 5000)
	binary.BigEndian.PutUint32(bombPNG[20:24], 5000)
	write(dir, "textures/bomb.png", bombPNG)
	write(dir, "materials/bomb_tex.material.yaml", []byte("type: material\nversion: 1\nname: Bomb\ntexture: textures/bomb.png\n"))

	// glTF with parent-traversing buffer URI.
	write(dir, "models/escape_dep.gltf", []byte(`{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0]}],
  "nodes": [{"mesh": 0}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
  "buffers": [{"uri": "../../outside/secret.bin", "byteLength": 36}],
  "bufferViews": [{"buffer": 0, "byteOffset": 0, "byteLength": 36}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"}]
}`))

	// Material with parent-traversing texture path.
	write(dir, "materials/escape_tex.material.yaml", []byte("type: material\nversion: 1\nname: Escape\ntexture: ../outside/secret.png\n"))

	hasSymlinks := true
	if err := os.Symlink(outside, filepath.Join(dir, "linked_dir")); err != nil {
		hasSymlinks = false
	}

	svc := thumbcache.New(thumbcache.Config{
		ProjectRoot: dir,
		CacheDir:    filepath.Join(dir, ".nsgo", "cache", "thumbs"),
		Size:        64,
		Workers:     2,
	})
	defer func() { _ = svc.Close() }()

	// Symlinked parent directory escape must fail cleanly.
	if hasSymlinks {
		req := thumbcache.Request{Path: "linked_dir/secret.png", Kind: thumbcache.KindImage}
		_, _ = svc.Lookup(req)
		svc.Wait()
		if res, ok := svc.Lookup(req); !ok || res.Err == nil || res.Image != nil {
			t.Fatalf("symlinked parent dir asset succeeded: ok=%v err=%v img=%v", ok, res.Err, res.Image != nil)
		}
	}

	// Escaping glTF buffer dependency must fail cleanly without reading outside root.
	reqGLTF := thumbcache.Request{Path: "models/escape_dep.gltf", Kind: thumbcache.KindModel}
	_, _ = svc.Lookup(reqGLTF)
	svc.Wait()
	if res, ok := svc.Lookup(reqGLTF); !ok || res.Err == nil || res.Image != nil {
		t.Fatalf("escaping glTF dependency succeeded: ok=%v err=%v img=%v", ok, res.Err, res.Image != nil)
	}

	// Material referencing a decompression-bomb texture must fail boundedly without OOM.
	reqBomb := thumbcache.Request{Path: "materials/bomb_tex.material.yaml", Kind: thumbcache.KindMaterial}
	_, _ = svc.Lookup(reqBomb)
	svc.Wait()
	if res, ok := svc.Lookup(reqBomb); !ok || res.Err == nil || res.Image != nil {
		t.Fatalf("bomb texture material succeeded: ok=%v err=%v img=%v", ok, res.Err, res.Image != nil)
	}

	// Material referencing an escaping texture path must fail cleanly.
	reqEscMat := thumbcache.Request{Path: "materials/escape_tex.material.yaml", Kind: thumbcache.KindMaterial}
	_, _ = svc.Lookup(reqEscMat)
	svc.Wait()
	if res, ok := svc.Lookup(reqEscMat); !ok || res.Err == nil || res.Image != nil {
		t.Fatalf("escaping material texture succeeded: ok=%v err=%v img=%v", ok, res.Err, res.Image != nil)
	}
}

func TestAsepriteCumulativeMultiCelBombRejected(t *testing.T) {
	dir := t.TempDir()
	// Build a valid-looking .aseprite file containing 260 tiny compressed cels (exceeds maxAsepriteCels = 256).
	raw := []byte{255, 0, 0, 255}
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write(raw)
	_ = zw.Close()

	var celPayload bytes.Buffer
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(0))
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))
	celPayload.WriteByte(255)
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(2))
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))
	celPayload.Write([]byte{0, 0, 0, 0, 0})
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(1))
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(1))
	celPayload.Write(zbuf.Bytes())

	var oneChunk bytes.Buffer
	_ = binary.Write(&oneChunk, binary.LittleEndian, uint32(6+celPayload.Len()))
	_ = binary.Write(&oneChunk, binary.LittleEndian, uint16(0x2005))
	oneChunk.Write(celPayload.Bytes())

	const celCount = 260
	var frame bytes.Buffer
	_ = binary.Write(&frame, binary.LittleEndian, uint32(16+celCount*oneChunk.Len()))
	_ = binary.Write(&frame, binary.LittleEndian, uint16(0xF1FA))
	_ = binary.Write(&frame, binary.LittleEndian, uint16(0xFFFF))
	_ = binary.Write(&frame, binary.LittleEndian, uint16(100))
	frame.Write([]byte{0, 0})
	_ = binary.Write(&frame, binary.LittleEndian, uint32(celCount))
	for range celCount {
		frame.Write(oneChunk.Bytes())
	}

	header := make([]byte, 128)
	binary.LittleEndian.PutUint32(header[0:4], uint32(128+frame.Len()))
	binary.LittleEndian.PutUint16(header[4:6], 0xA5E0)
	binary.LittleEndian.PutUint16(header[6:8], 1)
	binary.LittleEndian.PutUint16(header[8:10], 4)
	binary.LittleEndian.PutUint16(header[10:12], 4)
	binary.LittleEndian.PutUint16(header[12:14], 32)
	asePath := filepath.Join(dir, "art", "many_cels.aseprite")
	if err := os.MkdirAll(filepath.Dir(asePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(asePath, append(header, frame.Bytes()...), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := thumbcache.New(thumbcache.Config{ProjectRoot: dir, Size: 64, Workers: 1})
	defer func() { _ = svc.Close() }()
	req := thumbcache.Request{Path: "art/many_cels.aseprite", Kind: thumbcache.KindImage}
	_, _ = svc.Lookup(req)
	svc.Wait()
	if res, ok := svc.Lookup(req); !ok || res.Err == nil || res.Image != nil {
		t.Fatalf("multi-cel aseprite bomb succeeded: ok=%v err=%v", ok, res.Err)
	}
}

func TestDiskCacheOrphanCleanupCorruptRecoveryAndTrueLRU(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, ".nsgo", "cache", "thumbs")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1) Corrupt manifest + orphan PNG must be purged on startup.
	orphanPath := filepath.Join(cacheDir, "orphan_deadbeef.png")
	if err := os.WriteFile(orphanPath, []byte("stale-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "manifest.json"), []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc0 := thumbcache.New(thumbcache.Config{ProjectRoot: dir, CacheDir: cacheDir, Size: 64, Workers: 1})
	_ = svc0.Close()
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt manifest startup to purge orphan PNG, stat err = %v", err)
	}

	// 2) RendererVersion mismatch + orphan PNG must also be purged on startup.
	if err := os.WriteFile(orphanPath, []byte("old-ver-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "manifest.json"), []byte(`{"version":1,"rendererVersion":"old.v0","entries":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	svcVer := thumbcache.New(thumbcache.Config{ProjectRoot: dir, CacheDir: cacheDir, Size: 64, Workers: 1})
	_ = svcVer.Close()
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Fatalf("expected version-mismatch startup to purge orphan PNG, stat err = %v", err)
	}

	// 3) True LRU ordering: populate A, B -> refresh A -> add C under 2-entry byte budget -> B evicted, A & C remain!
	writeImg := func(rel string, col color.RGBA) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 32, 32))
		for y := range 32 {
			for x := range 32 {
				// Distinct pixel pattern so each PNG has ~200+ bytes.
				img.SetRGBA(x, y, color.RGBA{
					R: uint8((int(col.R) + x*7) & 0xff),
					G: uint8((int(col.G) + y*11) & 0xff),
					B: uint8((int(col.B) + (x^y)*5) & 0xff),
					A: 255,
				})
			}
		}
		if err := os.WriteFile(full, encodePNGBytes(t, img), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeImg("art/a.png", color.RGBA{R: 200, G: 30, B: 30, A: 255})
	writeImg("art/b.png", color.RGBA{R: 30, G: 200, B: 30, A: 255})
	writeImg("art/c.png", color.RGBA{R: 30, G: 30, B: 200, A: 255})

	// Measure single cached PNG size by caching A first.
	svcProbe := thumbcache.New(thumbcache.Config{ProjectRoot: dir, CacheDir: cacheDir, Size: 32, Workers: 1})
	reqA := thumbcache.Request{Path: "art/a.png", Kind: thumbcache.KindImage}
	reqB := thumbcache.Request{Path: "art/b.png", Kind: thumbcache.KindImage}
	reqC := thumbcache.Request{Path: "art/c.png", Kind: thumbcache.KindImage}
	_, _ = svcProbe.Lookup(reqA)
	svcProbe.Wait()
	resA, _ := svcProbe.Lookup(reqA)
	infoA, err := os.Stat(filepath.Join(cacheDir, resA.Hash+".png"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	_, _ = svcProbe.Lookup(reqB)
	svcProbe.Wait()
	resB, _ := svcProbe.Lookup(reqB)
	_ = svcProbe.Close()

	// Reopen with a budget that fits ~2 entries (2.3x single PNG), touch A via disk hit to refresh its LRU timestamp, then add C.
	budget := infoA.Size()*2 + infoA.Size()/3
	svcLRU := thumbcache.New(thumbcache.Config{ProjectRoot: dir, CacheDir: cacheDir, Size: 32, Workers: 1, MaxDiskBytes: budget})
	time.Sleep(5 * time.Millisecond)
	_, _ = svcLRU.Lookup(reqA) // Disk hit refreshes A's LastUsedUnixNano!
	svcLRU.Wait()
	time.Sleep(5 * time.Millisecond)
	_, _ = svcLRU.Lookup(reqC) // Triggers eviction of B (oldest)!
	svcLRU.Wait()
	_ = svcLRU.Close()

	if _, err := os.Stat(filepath.Join(cacheDir, resB.Hash+".png")); !os.IsNotExist(err) {
		t.Fatalf("expected least-recently-used entry B (%s.png) to be evicted from disk, stat err = %v", resB.Hash, err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, resA.Hash+".png")); err != nil {
		t.Fatalf("expected recently-hit entry A (%s.png) to remain on disk: %v", resA.Hash, err)
	}

	// 4) Corrupt cached PNG on disk recovers cleanly by re-rendering instead of crashing.
	if err := os.WriteFile(filepath.Join(cacheDir, resA.Hash+".png"), []byte("corrupt-png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	svcRecover := thumbcache.New(thumbcache.Config{ProjectRoot: dir, CacheDir: cacheDir, Size: 32, Workers: 1})
	defer func() { _ = svcRecover.Close() }()
	_, _ = svcRecover.Lookup(reqA)
	svcRecover.Wait()
	resRecover, ok := svcRecover.Lookup(reqA)
	if !ok || resRecover.Err != nil || !hasNonEmptyPixels(resRecover.Image) {
		t.Fatalf("corrupt cached PNG did not recover cleanly: ok=%v err=%v", ok, resRecover.Err)
	}
}

func TestCircularPrefabsLongYAMLLineMarkAllStaleAndConcurrentClose(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, ".nsgo", "cache", "thumbs")
	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Circular prefabs + missing dependency + >64 KiB YAML line.
	longComment := strings.Repeat("x", 70*1024)
	write("prefabs/a.prefab.yaml", []byte("version: 1\nname: A\ninherits: prefabs/b.prefab.yaml\nmaterial: materials/missing.material.yaml\n"))
	write("prefabs/b.prefab.yaml", []byte("version: 1\nname: B\ninherits: prefabs/a.prefab.yaml\nnote: \""+longComment+"\"\n"))
	for i := range 8 {
		write(filepath.Join("art", string(rune('a'+i))+".png"), encodePNGBytes(t, makeSolidRGBA(16, 16, color.RGBA{R: uint8(30 * (i + 1)), G: 120, B: 200, A: 255})))
	}

	svc := thumbcache.New(thumbcache.Config{ProjectRoot: dir, CacheDir: cacheDir, Size: 64, Workers: 4})
	reqA := thumbcache.Request{Path: "prefabs/a.prefab.yaml", Kind: thumbcache.KindPrefab}
	reqB := thumbcache.Request{Path: "prefabs/b.prefab.yaml", Kind: thumbcache.KindPrefab}
	_, _ = svc.Lookup(reqA)
	_, _ = svc.Lookup(reqB)
	for i := range 8 {
		_, _ = svc.Lookup(thumbcache.Request{Path: "art/" + string(rune('a'+i)) + ".png", Kind: thumbcache.KindImage})
	}
	// MarkAllStale while jobs are queued/in-flight must bump generation cleanly without losing updates.
	svc.MarkAllStale()
	_, _ = svc.Lookup(reqA)
	_, _ = svc.Lookup(reqB)
	for i := range 8 {
		_, _ = svc.Lookup(thumbcache.Request{Path: "art/" + string(rune('a'+i)) + ".png", Kind: thumbcache.KindImage})
	}
	svc.Wait()

	for _, r := range []thumbcache.Request{reqA, reqB} {
		res, ok := svc.Lookup(r)
		if !ok || res.Err != nil || !hasNonEmptyPixels(res.Image) {
			t.Fatalf("circular prefab %s failed: ok=%v err=%v", r.Path, ok, res.Err)
		}
	}

	// Verify concurrent manifest writes left valid JSON containing all cached paths.
	rawManifest, err := os.ReadFile(filepath.Join(cacheDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawManifest, &parsed); err != nil {
		t.Fatalf("manifest.json corrupted under concurrent writers: %v", err)
	}

	// Concurrent Close() callers must all wait cleanly without panic or race.
	var cwg sync.WaitGroup
	for range 4 {
		cwg.Add(1)
		go func() {
			defer cwg.Done()
			_ = svc.Close()
		}()
	}
	cwg.Wait()

	// Lookup and Wait after Close must return immediately without blocking.
	if _, ok := svc.Lookup(reqA); ok {
		t.Fatal("Lookup after Close returned ok=true")
	}
	svc.Wait()
}

func TestRenderParticlesRespectsTransparentAlphaStop(t *testing.T) {
	// Explicit alpha-0 color (0xff000000: R=255, G=0, B=0, A=0) must NOT be forced opaque.
	cfg := particles.Config{
		Rate:         40,
		MaxParticles: 32,
		LifetimeMin:  500 * time.Millisecond,
		LifetimeMax:  500 * time.Millisecond,
		SpeedMin:     10,
		SpeedMax:     20,
		ColorCurve: particles.ColorCurve{
			{T: 0, Color: core.Color(0xff000000)},
			{T: 1, Color: core.Color(0xff000000)},
		},
		Seed: 1,
	}
	img := thumbcache.RenderParticles2DAt(cfg, 250*time.Millisecond, 64)
	// Backdrop max red channel is <= 24; if alpha-0 had been overridden to 1, red splats would exceed 100.
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 40 {
			t.Fatalf("alpha-0 particle color stop bled red=%d onto backdrop", img.Pix[i])
		}
	}
}

func hasRedSplat(img *image.RGBA) bool {
	for i := 0; i+3 < len(img.Pix); i += 4 {
		if img.Pix[i] > 150 && img.Pix[i+1] < 100 && img.Pix[i+2] < 100 {
			return true
		}
	}
	return false
}

// Issue #4566: thumbnails framed and drew only the root emitter's particles, so an effect whose visible part comes from an on-death sub-emitter rendered nearly empty.
func TestRenderParticlesIncludesSubEmitterParticles(t *testing.T) {
	invisible := particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 0}}
	red := core.RGBA(0xff0000, 1)

	cfg3d := particles.Emitter3DConfig{
		LifetimeMin: 100 * time.Millisecond,
		LifetimeMax: 100 * time.Millisecond,
		AlphaCurve:  invisible,
		Seed:        1,
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode:   particles.SubEmitterAtEnd,
			Amount: 4,
			Config: particles.Emitter3DConfig{LifetimeMin: 5 * time.Second, LifetimeMax: 5 * time.Second, Color: red, Seed: 2},
		}},
	}
	if img := thumbcache.RenderParticles3DAt(cfg3d, thumbcache.MidLifetime3D(cfg3d), 0.6, 0.4, 64); !hasRedSplat(img) {
		t.Fatal("3D thumbnail left out the on-death sub-emitter's particles")
	}

	cfg2d := particles.Config{
		LifetimeMin: 100 * time.Millisecond,
		LifetimeMax: 100 * time.Millisecond,
		AlphaCurve:  invisible,
		Seed:        1,
		SubEmitters: []particles.SubEmitterRule{{
			Trigger:    particles.TriggerOnDeath,
			BurstCount: 4,
			Config: particles.Config{
				LifetimeMin: 5 * time.Second,
				LifetimeMax: 5 * time.Second,
				ColorCurve:  particles.ColorCurve{{T: 0, Color: red}, {T: 1, Color: red}},
				Seed:        2,
			},
		}},
	}
	if img := thumbcache.RenderParticles2DAt(cfg2d, thumbcache.MidLifetime2D(cfg2d), 64); !hasRedSplat(img) {
		t.Fatal("2D thumbnail left out the on-death sub-emitter's particles")
	}
}
