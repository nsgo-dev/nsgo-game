package assetbuild_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"github.com/nsgo-dev/nsgo/gpu"
)

func solidTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type validatedFile struct {
	SHA256     string `json:"sha256"`
	ByteLength int    `json:"byteLength"`
	NumErrors  int    `json:"numErrors"`
}

// basisuValidatorReport is testdata/ktx2_basisu/validator_report.json. Khronos glTF-Validator has no KHR_texture_basisu rules (KhronosGroup/glTF-Validator#177), so the report also holds KTX-Software's `ktx validate --gltf-basisu` result for every embedded image, which checks the extension's supercompression, DFD and color-space rules.
type basisuValidatorReport struct {
	GLTFValidator struct {
		Version string `json:"version"`
		Files   map[string]struct {
			validatedFile
			Warnings []string `json:"warnings"`
		} `json:"files"`
	} `json:"gltfValidator"`
	KTXValidate struct {
		Version string `json:"version"`
		Options string `json:"options"`
		Files   map[string]struct {
			validatedFile
			Valid bool `json:"valid"`
		} `json:"files"`
	} `json:"ktxValidate"`
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// assertKHRTextureBasisUValidatorReport holds a packed GLB to its golden in testdata/ktx2_basisu and to the committed validator report for it (#4046): glTF-Validator finds no errors and only the warnings a validator without KTX2 support gives, and `ktx validate --gltf-basisu` passes every image. UPDATE_GOLDEN=1 rewrites the golden; the report must then be regenerated with both validators.
func assertKHRTextureBasisUValidatorReport(t *testing.T, name string, glb []byte, images [][]byte) {
	t.Helper()
	dir := filepath.Join("testdata", "ktx2_basisu")
	golden := filepath.Join(dir, name)
	if gametest.ShouldUpdateGolden() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, glb, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read %s: %v (UPDATE_GOLDEN=1 writes it)", golden, err)
	}
	if !bytes.Equal(glb, want) {
		t.Fatalf("%s differs from the packed GLB (got sha256=%s); rewrite it with UPDATE_GOLDEN=1 and re-run the validators", golden, sha256Hex(glb))
	}

	reportPath := filepath.Join(dir, "validator_report.json")
	rawReport, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read %s: %v", reportPath, err)
	}
	var report basisuValidatorReport
	dec := json.NewDecoder(bytes.NewReader(rawReport))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil {
		t.Fatalf("parse %s: %v", reportPath, err)
	}
	if report.GLTFValidator.Version == "" || report.KTXValidate.Version == "" || report.KTXValidate.Options != "--gltf-basisu" {
		t.Fatalf("%s needs both validator versions and ktx validate --gltf-basisu", reportPath)
	}
	checkEntry := func(key string, entry validatedFile, ok bool, data []byte) {
		t.Helper()
		if !ok {
			t.Fatalf("%s missing entry for %s", reportPath, key)
		}
		if got := sha256Hex(data); entry.SHA256 != got || entry.ByteLength != len(data) {
			t.Fatalf("%s entry for %s is stale (report sha256=%s len=%d, actual sha256=%s len=%d); re-run the validators", reportPath, key, entry.SHA256, entry.ByteLength, got, len(data))
		}
		if entry.NumErrors != 0 {
			t.Fatalf("%s: validator reported %d errors for %s", reportPath, entry.NumErrors, key)
		}
	}

	gltfEntry, ok := report.GLTFValidator.Files[name]
	checkEntry(name, gltfEntry.validatedFile, ok, glb)
	for _, w := range gltfEntry.Warnings {
		// glTF-Validator accepts only PNG and JPEG images, and the minimal fixture has no tangents.
		code, pointer, _ := strings.Cut(w, " ")
		expected := (code == "VALUE_NOT_IN_LIST" && strings.HasPrefix(pointer, "/images/") && strings.HasSuffix(pointer, "/mimeType")) ||
			code == "IMAGE_UNRECOGNIZED_FORMAT" || code == "MESH_PRIMITIVE_GENERATED_TANGENT_SPACE"
		if !expected {
			t.Fatalf("%s: unexpected glTF-Validator warning %q for %s", reportPath, w, name)
		}
	}
	if len(report.KTXValidate.Files) != len(images) {
		t.Fatalf("%s lists %d ktx validate entries, want %d", reportPath, len(report.KTXValidate.Files), len(images))
	}
	for i, data := range images {
		key := fmt.Sprintf("%s/images/%d", name, i)
		entry, ok := report.KTXValidate.Files[key]
		checkEntry(key, entry.validatedFile, ok, data)
		if !entry.Valid {
			t.Fatalf("%s: ktx validate --gltf-basisu rejected %s", reportPath, key)
		}
	}
}

func TestModelTargetTextureFormatUASTCPacksKHRTextureBasisU(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Minimal triangle glTF with external PNG baseColor (sRGB) and normal (linear) textures.
	bin := make([]byte, 3*12+3*8)
	// 3 vertices (pos) + 3 UVs (zeros are fine for a valid accessor)
	// Give non-degenerate positions: (0,0,0), (1,0,0), (0,1,0)
	putF32 := func(off int, v float32) {
		b := [4]byte{}
		bits := uint32(0)
		switch v {
		case 1:
			bits = 0x3f800000
		}
		b[0] = byte(bits)
		b[1] = byte(bits >> 8)
		b[2] = byte(bits >> 16)
		b[3] = byte(bits >> 24)
		copy(bin[off:off+4], b[:])
	}
	putF32(12, 1) // v1.x = 1
	putF32(28, 1) // v2.y = 1

	gltfObj := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"name": "Tri", "mesh": 0}},
		"meshes": []any{map[string]any{
			"name": "TriMesh",
			"primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": 0, "TEXCOORD_0": 1},
				"material":   0,
			}},
		}},
		"materials": []any{map[string]any{
			"name": "Textured",
			"pbrMetallicRoughness": map[string]any{
				"baseColorTexture": map[string]any{"index": 0},
			},
			"normalTexture": map[string]any{"index": 1},
		}},
		"textures": []any{
			map[string]any{"source": 0},
			map[string]any{"source": 1},
		},
		"images": []any{
			map[string]any{"name": "albedo", "uri": "albedo.png"},
			map[string]any{"name": "normal", "uri": "normal.png"},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC2"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 24},
		},
		"buffers": []any{map[string]any{"uri": "tri.bin", "byteLength": len(bin)}},
	}
	gltfJSON, err := json.Marshal(gltfObj)
	if err != nil {
		t.Fatal(err)
	}

	mustWrite("src/tri.gltf", gltfJSON)
	mustWrite("src/tri.bin", bin)
	mustWrite("src/albedo.png", solidTestPNG(t, 8, 8, color.NRGBA{R: 220, G: 120, B: 60, A: 255}))
	mustWrite("src/normal.png", solidTestPNG(t, 8, 8, color.NRGBA{R: 128, G: 128, B: 255, A: 255}))
	mustWrite("src/albedo.png.import.yaml", []byte("version: 1\nimage:\n  filter: nearest\n  mipmaps: false\n"))

	assets := &project.Assets{
		Models: []project.ModelTarget{{
			In:            "src/tri.gltf",
			Out:           "gen/tri.glb",
			TextureFormat: "uastc",
		}},
	}
	b := &assetbuild.Builder{Root: dir, Version: "test"}
	rep, err := b.Build(context.Background(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(rep.Targets) != 1 || rep.Targets[0].Status != assetbuild.Built {
		t.Fatalf("report = %+v, want 1 built model target", rep)
	}

	glbData, err := os.ReadFile(filepath.Join(dir, "gen", "tri.glb"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(glbData, nil)
	if err != nil {
		t.Fatalf("gltf.Load packed GLB: %v", err)
	}
	if !slices.Contains(doc.ExtensionsRequired, "KHR_texture_basisu") || !slices.Contains(doc.ExtensionsUsed, "KHR_texture_basisu") {
		t.Fatalf("extensions used=%v required=%v, want KHR_texture_basisu in both", doc.ExtensionsUsed, doc.ExtensionsRequired)
	}
	if len(doc.Textures) != 2 || doc.Textures[0].BasisSource != 0 || doc.Textures[0].Source != -1 || doc.Textures[1].BasisSource != 1 || doc.Textures[1].Source != -1 {
		t.Fatalf("textures = %+v, want BasisSource 0 and 1 without PNG source", doc.Textures)
	}

	albedoKTX2, err := doc.ImageKTX2(0)
	if err != nil {
		t.Fatalf("ImageKTX2(0): %v", err)
	}
	albedoDec, err := ktx2.Decode(albedoKTX2)
	if err != nil {
		t.Fatalf("ktx2.Decode(albedo): %v", err)
	}
	if albedoDec.Format != ktx2.FormatUASTC || !albedoDec.SRGB || len(albedoDec.Levels) != 1 {
		t.Fatalf("albedo KTX2 format=%s srgb=%v levels=%d, want uastc srgb=true levels=1 (sidecar mipmaps: false)", albedoDec.Format, albedoDec.SRGB, len(albedoDec.Levels))
	}
	if got := string(albedoDec.KVD[render3d.KTX2FilterKey]); got != "nearest" {
		t.Fatalf("albedo KTX2 game.filter = %q, want nearest from image sidecar", got)
	}

	normalKTX2, err := doc.ImageKTX2(1)
	if err != nil {
		t.Fatalf("ImageKTX2(1): %v", err)
	}
	normalDec, err := ktx2.Decode(normalKTX2)
	if err != nil {
		t.Fatalf("ktx2.Decode(normal): %v", err)
	}
	if normalDec.Format != ktx2.FormatUASTC || normalDec.SRGB || len(normalDec.Levels) != 4 {
		t.Fatalf("normal KTX2 format=%s srgb=%v levels=%d, want uastc srgb=false levels=4", normalDec.Format, normalDec.SRGB, len(normalDec.Levels))
	}

	// KHR_texture_basisu allows UASTC only without supercompression or with Zstandard, and wants BT.709 primaries on color data and unspecified primaries on linear data.
	for name, dec := range map[string]*ktx2.Texture{"albedo": albedoDec, "normal": normalDec} {
		if dec.Header.SupercompressionScheme != ktx2.SupercompressionNone {
			t.Fatalf("%s KTX2 supercompression = %d, want none for KHR_texture_basisu", name, dec.Header.SupercompressionScheme)
		}
	}
	if albedoDec.DFD.ColorPrimaries != ktx2.DFDPrimariesBT709 || albedoDec.DFD.TransferFunction != ktx2.DFDTransferSRGB {
		t.Fatalf("albedo DFD primaries=%d transfer=%d, want BT.709 sRGB", albedoDec.DFD.ColorPrimaries, albedoDec.DFD.TransferFunction)
	}
	if normalDec.DFD.ColorPrimaries != ktx2.DFDPrimariesUnspecified || normalDec.DFD.TransferFunction != ktx2.DFDTransferLinear {
		t.Fatalf("normal DFD primaries=%d transfer=%d, want unspecified linear", normalDec.DFD.ColorPrimaries, normalDec.DFD.TransferFunction)
	}
	assertKHRTextureBasisUValidatorReport(t, "tri_uastc.glb", glbData, [][]byte{albedoKTX2, normalKTX2})

	// Second build with unchanged inputs is up to date; changing the image sidecar rebuilds.
	rep2, err := b.Build(context.Background(), assets)
	if err != nil || rep2.Targets[0].Status != assetbuild.UpToDate {
		t.Fatalf("second Build = %+v, %v; want UpToDate", rep2, err)
	}
	mustWrite("src/albedo.png.import.yaml", []byte("version: 1\nimage:\n  filter: linear\n  mipmaps: true\n"))
	rep3, err := b.Build(context.Background(), assets)
	if err != nil || rep3.Targets[0].Status != assetbuild.Built {
		t.Fatalf("third Build after sidecar edit = %+v, %v; want Built", rep3, err)
	}

	// The packed GLB builds and renders end-to-end through scenemodel.
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "l", Objects: []sceneformat.ObjectDoc{{ID: "tri", Model: "gen/tri.glb"}}}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatalf("scenemodel.Build packed KTX2 GLB: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "packed"})
	if err != nil {
		t.Fatalf("scenemodel.NewRenderer packed KTX2 GLB: %v", err)
	}
	_ = r.Close()

	// Unsupported sidecar format (bc7 is not Basis Universal) is refused clearly.
	mustWrite("src/albedo.png.import.yaml", []byte("version: 1\nimage:\n  format: bc7\n"))
	if _, err := b.Build(context.Background(), assets); err == nil || !strings.Contains(err.Error(), "KHR_texture_basisu") {
		t.Fatalf("Build with bc7 image sidecar = %v, want error naming KHR_texture_basisu", err)
	}
}

func TestModelTargetTextureFormatDataURIEmbeddedGLBAndOptionalBasisU(t *testing.T) {
	pngBytes := solidTestPNG(t, 8, 8, color.NRGBA{R: 200, G: 80, B: 40, A: 255})
	existingKTX2, err := ktx2.Encode(image.NewNRGBA(image.Rect(0, 0, 8, 8)), ktx2.Options{
		Format:           ktx2.FormatUASTC,
		SRGB:             true,
		Mipmaps:          false,
		Supercompression: ktx2.SupercompressionZLIB,
		KVD:              map[string]string{render3d.KTX2FilterKey: "nearest"},
	})
	if err != nil {
		t.Fatal(err)
	}

	makeTriBin := func() []byte {
		bin := make([]byte, 3*12+3*8)
		binary.LittleEndian.PutUint32(bin[12:16], 0x3f800000)
		binary.LittleEndian.PutUint32(bin[28:32], 0x3f800000)
		return bin
	}

	t.Run("data URI PNG converts to UASTC via model sidecar", func(t *testing.T) {
		dir := t.TempDir()
		bin := makeTriBin()
		dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
		docObj := map[string]any{
			"asset":       map[string]any{"version": "2.0"},
			"scene":       0,
			"scenes":      []any{map[string]any{"nodes": []int{0}}},
			"nodes":       []any{map[string]any{"mesh": 0}},
			"meshes":      []any{map[string]any{"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0, "TEXCOORD_0": 1}, "material": 0}}}},
			"materials":   []any{map[string]any{"pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 0}}}},
			"textures":    []any{map[string]any{"source": 0}},
			"images":      []any{map[string]any{"uri": dataURI}},
			"accessors":   []any{map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}}, map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC2"}},
			"bufferViews": []any{map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36}, map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 24}},
			"buffers":     []any{map[string]any{"uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin), "byteLength": len(bin)}},
		}
		js, _ := json.Marshal(docObj)
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "tri.gltf"), js, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "tri.gltf.import.yaml"), []byte("version: 1\nmodel:\n  textureFormat: uastc\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		b := &assetbuild.Builder{Root: dir, Version: "test"}
		if _, err := b.Build(context.Background(), &project.Assets{
			Models: []project.ModelTarget{{In: "src/tri.gltf", Out: "gen/tri.glb"}},
		}); err != nil {
			t.Fatalf("Build: %v", err)
		}
		glb, err := os.ReadFile(filepath.Join(dir, "gen", "tri.glb"))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := gltf.Load(glb, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		if doc.Textures[0].BasisSource != 0 || doc.Textures[0].Source != -1 {
			t.Fatalf("texture = %+v, want BasisSource=0 Source=-1", doc.Textures[0])
		}
		raw, err := doc.ImageKTX2(0)
		if err != nil {
			t.Fatalf("ImageKTX2(0): %v", err)
		}
		dec, err := ktx2.Decode(raw)
		if err != nil || dec.Format != ktx2.FormatUASTC || !dec.SRGB {
			t.Fatalf("decoded = %+v, err=%v; want UASTC sRGB", dec, err)
		}
	})

	t.Run("GLB embedded PNG converts and optional KHR_texture_basisu preserves existing KTX2 source", func(t *testing.T) {
		dir := t.TempDir()
		bin := makeTriBin()
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		pngOff := len(bin)
		bin = append(bin, pngBytes...)
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		ktxOff := len(bin)
		bin = append(bin, existingKTX2...)
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		docObj := map[string]any{
			"asset":          map[string]any{"version": "2.0"},
			"extensionsUsed": []string{"KHR_texture_basisu"},
			"scene":          0,
			"scenes":         []any{map[string]any{"nodes": []int{0}}},
			"nodes":          []any{map[string]any{"mesh": 0}},
			"meshes":         []any{map[string]any{"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0, "TEXCOORD_0": 1}, "material": 0}}}},
			"materials": []any{map[string]any{
				"pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 0}},
				"normalTexture":        map[string]any{"index": 1},
			}},
			"textures": []any{
				// Texture 0 has optional KHR_texture_basisu pointing to image 1 (existing KTX2) plus PNG fallback 0.
				map[string]any{"source": 0, "extensions": map[string]any{"KHR_texture_basisu": map[string]any{"source": 1}}},
				// Texture 1 uses only embedded PNG image 0.
				map[string]any{"source": 0},
			},
			"images": []any{
				map[string]any{"bufferView": 2, "mimeType": "image/png"},
				map[string]any{"bufferView": 3, "mimeType": "image/ktx2"},
			},
			"accessors": []any{
				map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
				map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC2"},
			},
			"bufferViews": []any{
				map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
				map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 24},
				map[string]any{"buffer": 0, "byteOffset": pngOff, "byteLength": len(pngBytes)},
				map[string]any{"buffer": 0, "byteOffset": ktxOff, "byteLength": len(existingKTX2)},
			},
			"buffers": []any{map[string]any{"byteLength": len(bin)}},
		}
		js, _ := json.Marshal(docObj)
		for len(js)%4 != 0 {
			js = append(js, ' ')
		}
		total := 12 + 8 + len(js) + 8 + len(bin)
		glbIn := make([]byte, 0, total)
		glbIn = binary.LittleEndian.AppendUint32(glbIn, 0x46546C67)
		glbIn = binary.LittleEndian.AppendUint32(glbIn, 2)
		glbIn = binary.LittleEndian.AppendUint32(glbIn, uint32(total))
		glbIn = binary.LittleEndian.AppendUint32(glbIn, uint32(len(js)))
		glbIn = binary.LittleEndian.AppendUint32(glbIn, 0x4E4F534A)
		glbIn = append(glbIn, js...)
		glbIn = binary.LittleEndian.AppendUint32(glbIn, uint32(len(bin)))
		glbIn = binary.LittleEndian.AppendUint32(glbIn, 0x004E4942)
		glbIn = append(glbIn, bin...)

		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "in.glb"), glbIn, 0o644); err != nil {
			t.Fatal(err)
		}
		b := &assetbuild.Builder{Root: dir, Version: "test"}
		if _, err := b.Build(context.Background(), &project.Assets{
			Models: []project.ModelTarget{{In: "src/in.glb", Out: "gen/out.glb", TextureFormat: "uastc"}},
		}); err != nil {
			t.Fatalf("Build: %v", err)
		}
		glbOut, err := os.ReadFile(filepath.Join(dir, "gen", "out.glb"))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := gltf.Load(glbOut, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		// Texture 0 must keep its original KTX2 BasisSource=1 (not overwrite with converted PNG 0) and drop core source.
		if doc.Textures[0].BasisSource != 1 || doc.Textures[0].Source != -1 {
			t.Fatalf("texture[0] = %+v, want BasisSource=1 Source=-1", doc.Textures[0])
		}
		// Texture 1 must now reference converted image 0 via KHR_texture_basisu.
		if doc.Textures[1].BasisSource != 0 || doc.Textures[1].Source != -1 {
			t.Fatalf("texture[1] = %+v, want BasisSource=0 Source=-1", doc.Textures[1])
		}
		raw1, err := doc.ImageKTX2(1)
		if err != nil || !bytes.Equal(raw1, existingKTX2) {
			t.Fatalf("existing KTX2 image[1] was modified or unreadable: err=%v", err)
		}
		if _, err := doc.ImageKTX2(0); err != nil {
			t.Fatalf("embedded PNG image[0] was not converted to KTX2: %v", err)
		}
	})
}
