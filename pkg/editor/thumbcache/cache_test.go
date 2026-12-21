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
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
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
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(0))   // layer index
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))    // x
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))    // y
	celPayload.WriteByte(255)                                       // opacity
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(2))   // cel type = compressed
	_ = binary.Write(&celPayload, binary.LittleEndian, int16(0))    // z-index
	celPayload.Write([]byte{0, 0, 0, 0, 0})                         // reserved 5 bytes
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(w))   // width
	_ = binary.Write(&celPayload, binary.LittleEndian, uint16(h))   // height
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
