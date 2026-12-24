package assetbuild_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"golang.org/x/image/font/gofont/goregular"
)

func textureMetaOf(t *testing.T, root, rel string) (format ktx2.Format, w, h, levels uint32, kvd map[string][]byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	hdr, _, err := ktx2.DecodeHeader(data)
	if err != nil {
		t.Fatal(err)
	}
	f, _, ok := ktx2.FormatFromVk(hdr.VkFormat)
	if !ok {
		t.Fatalf("unknown vkFormat %d", hdr.VkFormat)
	}
	kvd, err = ktx2.DecodeKVD(data[hdr.KVDByteOffset : hdr.KVDByteOffset+hdr.KVDByteLength])
	if err != nil {
		t.Fatal(err)
	}
	return f, hdr.PixelWidth, hdr.PixelHeight, hdr.LevelCount, kvd
}

func TestTextureMaxSizeAndPlatformTargetsCache(t *testing.T) {
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "art/albedo.png"), 64, 32, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	writePNG(t, filepath.Join(root, "art/small.png"), 8, 4, color.NRGBA{R: 40, G: 80, B: 120, A: 255})
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte(`version: 1
image:
  format: bc7
  maxSize: 32
  mipmaps: true
  targets:
    ios:
      format: astc4x4
      maxSize: 16
      filter: nearest
    web:
      format: etc2
      maxSize: 16
      mipmaps: false
`))
	writeFile(t, filepath.Join(root, "art/small.png.import.yaml"), []byte("version: 1\nimage:\n  format: rgba8\n  maxSize: 64\n"))
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(`version: 2
name: PlatformTex
id: dev.example.platformtex
appVersion: '1'
window: {width: 320, height: 240}
assets:
  textures:
    - in: art/albedo.png
      out: assets/albedo.ktx2
    - in: art/small.png
      out: assets/small.ktx2
`))

	cacheKeyFor := func(targetID string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, project.DefaultAssetsCache))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(raw), "\n")
		for i, line := range lines {
			if strings.TrimSpace(line) == "- target: "+targetID && i+1 < len(lines) {
				return strings.TrimSpace(lines[i+1])
			}
		}
		t.Fatalf("cache missing entry for %s:\n%s", targetID, raw)
		return ""
	}

	// Build for iOS: astc4x4, 16x8 (aspect-preserving from 64x32), nearest filter.
	rep := build(t, root, assetbuild.Builder{Platform: "ios"})
	if rep.Count(assetbuild.Built) != 2 {
		t.Fatalf("ios first build = %+v, want 2 built", rep.Targets)
	}
	f, w, h, levels, kvd := textureMetaOf(t, root, "assets/albedo.ktx2")
	if f != ktx2.FormatASTC4x4 || w != 16 || h != 8 || levels != 5 || string(kvd[importsettings.FilterKey]) != "nearest" {
		t.Fatalf("ios albedo = (%s, %dx%d, levels=%d, filter=%q), want (astc4x4, 16x8, 5, nearest)", f, w, h, levels, kvd[importsettings.FilterKey])
	}
	// small.png (8x4) must never be upscaled by maxSize: 64.
	_, sw, sh, _, _ := textureMetaOf(t, root, "assets/small.ktx2")
	if sw != 8 || sh != 4 {
		t.Fatalf("small.ktx2 = %dx%d, want 8x4 (no upscale)", sw, sh)
	}
	iosKey := cacheKeyFor("texture assets/albedo.ktx2")
	iosBytes, _ := os.ReadFile(filepath.Join(root, "assets/albedo.ktx2"))

	// Repeating iOS build hits the cache.
	rep = build(t, root, assetbuild.Builder{Platform: "ios"})
	if rep.Count(assetbuild.UpToDate) != 2 {
		t.Fatalf("ios second build = %+v, want 2 up to date", rep.Targets)
	}

	// Switching to web invalidates cache and builds etc2, 16x8, 1 mip level.
	rep = build(t, root, assetbuild.Builder{Platform: "web"})
	if rep.Count(assetbuild.Built) != 2 {
		t.Fatalf("web build = %+v, want 2 built", rep.Targets)
	}
	f, w, h, levels, kvd = textureMetaOf(t, root, "assets/albedo.ktx2")
	if f != ktx2.FormatETC2 || w != 16 || h != 8 || levels != 1 || kvd[importsettings.FilterKey] != nil {
		t.Fatalf("web albedo = (%s, %dx%d, levels=%d, filter=%q), want (etc2, 16x8, 1, empty)", f, w, h, levels, kvd[importsettings.FilterKey])
	}
	webKey := cacheKeyFor("texture assets/albedo.ktx2")
	webBytes, _ := os.ReadFile(filepath.Join(root, "assets/albedo.ktx2"))

	// Switching to windows uses base settings: bc7, 32x16, full mipmaps.
	rep = build(t, root, assetbuild.Builder{Platform: "windows"})
	if rep.Count(assetbuild.Built) != 2 {
		t.Fatalf("windows build = %+v, want 2 built", rep.Targets)
	}
	f, w, h, levels, _ = textureMetaOf(t, root, "assets/albedo.ktx2")
	if f != ktx2.FormatBC7 || w != 32 || h != 16 || levels != 6 {
		t.Fatalf("windows albedo = (%s, %dx%d, levels=%d), want (bc7, 32x16, 6)", f, w, h, levels)
	}
	winKey := cacheKeyFor("texture assets/albedo.ktx2")
	winBytes, _ := os.ReadFile(filepath.Join(root, "assets/albedo.ktx2"))

	if iosKey == webKey || webKey == winKey || iosKey == winKey {
		t.Fatalf("platform cache keys collided: ios=%q web=%q windows=%q", iosKey, webKey, winKey)
	}
	if bytes.Equal(iosBytes, webBytes) || bytes.Equal(webBytes, winBytes) || bytes.Equal(iosBytes, winBytes) {
		t.Fatal("expected distinct KTX2 bytes across ios, web, and windows")
	}

	// Invalid platform and negative Jobs are refused cleanly.
	if _, err := tryBuild(root, assetbuild.Builder{Platform: "bogus"}); err == nil || !strings.Contains(err.Error(), "unknown platform") {
		t.Fatalf("unknown platform err = %v", err)
	}
	if _, err := tryBuild(root, assetbuild.Builder{Jobs: -1}); err == nil || !strings.Contains(err.Error(), "Jobs") {
		t.Fatalf("negative Jobs err = %v", err)
	}
}

func TestModelEmbeddedTexturePlatformOverridesAndMaxSize(t *testing.T) {
	root := t.TempDir()
	var bin bytes.Buffer
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 1} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	gltfJSON, err := json.Marshal(map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"name": "Tri", "mesh": 0}},
		"meshes": []any{map[string]any{
			"primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": 0, "TEXCOORD_0": 1},
				"material":   0,
			}},
		}},
		"materials": []any{map[string]any{
			"pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 0}},
		}},
		"textures": []any{map[string]any{"source": 0}},
		"images":   []any{map[string]any{"uri": "albedo.png"}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC2"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 24},
		},
		"buffers": []any{map[string]any{"uri": "tri.bin", "byteLength": bin.Len()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "models/tri.gltf"), gltfJSON)
	writeFile(t, filepath.Join(root, "models/tri.bin"), bin.Bytes())
	writePNG(t, filepath.Join(root, "models/albedo.png"), 32, 16, color.NRGBA{R: 180, G: 90, B: 45, A: 255})
	writeFile(t, filepath.Join(root, "models/albedo.png.import.yaml"), []byte(`version: 1
image:
  maxSize: 16
  targets:
    ios:
      maxSize: 8
      filter: nearest
`))
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(`version: 2
name: ModelTex
id: dev.example.modeltex
appVersion: '1'
window: {width: 320, height: 240}
assets:
  models:
    - in: models/tri.gltf
      out: assets/tri.glb
      textureFormat: uastc
`))

	checkEmbedded := func(platform string, wantW, wantH uint32, wantFilter string) {
		t.Helper()
		build(t, root, assetbuild.Builder{Platform: platform})
		doc := loadGLB(t, root, "assets/tri.glb")
		imgBytes, err := doc.ImageBytes(0)
		if err != nil {
			t.Fatalf("%s ImageBytes(0): %v", platform, err)
		}
		hdr, _, err := ktx2.DecodeHeader(imgBytes)
		if err != nil {
			t.Fatalf("%s DecodeHeader: %v", platform, err)
		}
		kvd, err := ktx2.DecodeKVD(imgBytes[hdr.KVDByteOffset : hdr.KVDByteOffset+hdr.KVDByteLength])
		if err != nil {
			t.Fatalf("%s DecodeKVD: %v", platform, err)
		}
		if hdr.PixelWidth != wantW || hdr.PixelHeight != wantH || string(kvd[importsettings.FilterKey]) != wantFilter {
			t.Fatalf("%s embedded KTX2 = (%dx%d, filter=%q), want (%dx%d, %q)", platform, hdr.PixelWidth, hdr.PixelHeight, kvd[importsettings.FilterKey], wantW, wantH, wantFilter)
		}
	}

	checkEmbedded("windows", 16, 8, "")
	checkEmbedded("ios", 8, 4, "nearest")
}

func makeSkinnedRigGLTF(t *testing.T) ([]byte, []byte) {
	t.Helper()
	var bin bytes.Buffer
	// Positions (3 * vec3 = 36 bytes), Joints (3 * u16x4 = 24 bytes), Weights (3 * vec4 = 48 bytes),
	// IBM (1 * mat4 = 64 bytes), Anim times (2 * f32 = 8 bytes), Anim trans (2 * vec3 = 24 bytes).
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	for range 3 {
		for _, j := range []uint16{0, 0, 0, 0} {
			_ = binary.Write(&bin, binary.LittleEndian, j)
		}
	}
	for range 3 {
		for _, w := range []float32{1, 0, 0, 0} {
			_ = binary.Write(&bin, binary.LittleEndian, w)
		}
	}
	// Identity 4x4 matrix.
	for _, f := range []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Times: 0, 1
	for _, f := range []float32{0, 1} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Translations: (0,0,0), (2,0,0)
	for _, f := range []float32{0, 0, 0, 2, 0, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}

	raw := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{gltf.ExtAnimationPointer},
		"scene":          0,
		"scenes":         []any{map[string]any{"nodes": []int{0}}},
		"nodes": []any{
			map[string]any{"name": "Rig", "children": []int{1, 2, 3}},
			map[string]any{"name": "Camera", "children": []int{4}},
			map[string]any{"name": "Body", "mesh": 0, "skin": 0},
			map[string]any{"name": "Joint0"},
			map[string]any{"name": "CameraTarget"},
		},
		"meshes": []any{map[string]any{
			"primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": 0, "JOINTS_0": 1, "WEIGHTS_0": 2},
			}},
		}},
		"skins": []any{map[string]any{
			"joints":              []int{3},
			"skeleton":            0,
			"inverseBindMatrices": 3,
		}},
		"animations": []any{map[string]any{
			"name": "Walk",
			"channels": []any{
				map[string]any{"sampler": 0, "target": map[string]any{"node": 1, "path": "translation"}},
				map[string]any{"sampler": 0, "target": map[string]any{"node": 2, "path": "translation"}},
				map[string]any{"sampler": 0, "target": map[string]any{
					"path": "pointer",
					"extensions": map[string]any{
						gltf.ExtAnimationPointer: map[string]any{"pointer": "/nodes/4/translation"},
					},
				}},
				map[string]any{"sampler": 0, "target": map[string]any{
					"path": "pointer",
					"extensions": map[string]any{
						gltf.ExtAnimationPointer: map[string]any{"pointer": "/nodes/2/scale"},
					},
				}},
			},
			"samplers": []any{
				map[string]any{"input": 4, "output": 5, "interpolation": "LINEAR"},
			},
		}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5123, "count": 3, "type": "VEC4"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 3, "type": "VEC4"},
			map[string]any{"bufferView": 3, "componentType": 5126, "count": 1, "type": "MAT4"},
			map[string]any{"bufferView": 4, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float32{0}, "max": []float32{1}},
			map[string]any{"bufferView": 5, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 24},
			map[string]any{"buffer": 0, "byteOffset": 60, "byteLength": 48},
			map[string]any{"buffer": 0, "byteOffset": 108, "byteLength": 64},
			map[string]any{"buffer": 0, "byteOffset": 172, "byteLength": 8},
			map[string]any{"buffer": 0, "byteOffset": 180, "byteLength": 24},
		},
		"buffers": []any{map[string]any{"uri": "rig.bin", "byteLength": bin.Len()}},
	}
	js, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return js, bin.Bytes()
}

func TestModelSkipNodesPrunesSubtreeRemapsSkinsAndAnimations(t *testing.T) {
	root := t.TempDir()
	js, bin := makeSkinnedRigGLTF(t)
	writeFile(t, filepath.Join(root, "models/rig.gltf"), js)
	writeFile(t, filepath.Join(root, "models/rig.bin"), bin)
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(`version: 2
name: SkipTest
id: dev.example.skiptest
appVersion: '1'
window: {width: 320, height: 240}
assets:
  models:
    - in: models/rig.gltf
      out: assets/rig.glb
`))

	// Skipping Camera prunes Camera and its descendant CameraTarget, remapping Body -> 1, Joint0 -> 2.
	writeFile(t, filepath.Join(root, "models/rig.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes:\n    - Camera\n"))
	build(t, root, assetbuild.Builder{})
	doc := loadGLB(t, root, "assets/rig.glb")
	gotNames := make([]string, len(doc.Nodes))
	for i, n := range doc.Nodes {
		gotNames[i] = n.Name
	}
	if !slices.Equal(gotNames, []string{"Rig", "Body", "Joint0"}) {
		t.Fatalf("nodes = %v, want [Rig Body Joint0]", gotNames)
	}
	if !slices.Equal(doc.Nodes[0].Children, []int{1, 2}) {
		t.Fatalf("Rig children = %v, want [1 2]", doc.Nodes[0].Children)
	}
	if len(doc.Skins) != 1 || !slices.Equal(doc.Skins[0].Joints, []int{2}) || doc.Skins[0].Skeleton != 0 {
		t.Fatalf("skins = %+v, want joints=[2] skeleton=0", doc.Skins)
	}
	if len(doc.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(doc.Animations))
	}
	anim := doc.Animations[0]
	if len(anim.Channels) != 1 || anim.Channels[0].TargetNode != 1 {
		t.Fatalf("anim.Channels = %+v, want 1 channel targeting Body (1)", anim.Channels)
	}
	if len(anim.Pointers) != 1 || anim.Pointers[0].Pointer != "/nodes/1/scale" {
		t.Fatalf("anim.Pointers = %+v, want 1 pointer targeting /nodes/1/scale", anim.Pointers)
	}

	// Skipping a joint still referenced by a kept skinned mesh must fail clearly.
	writeFile(t, filepath.Join(root, "models/rig.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes:\n    - Joint0\n"))
	if _, err := tryBuild(root, assetbuild.Builder{}); err == nil || !strings.Contains(err.Error(), "referenced as a joint by skin") {
		t.Fatalf("skipping active joint err = %v, want skin joint error", err)
	}

	// Skipping both the skinned mesh and its joint drops the unused skin cleanly.
	writeFile(t, filepath.Join(root, "models/rig.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes:\n    - Body\n    - Joint0\n"))
	build(t, root, assetbuild.Builder{})
	doc = loadGLB(t, root, "assets/rig.glb")
	if len(doc.Skins) != 0 {
		t.Fatalf("skins after skipping Body and Joint0 = %d, want 0", len(doc.Skins))
	}
}

func makeAnimatedClipsGLTF(t *testing.T) ([]byte, []byte) {
	t.Helper()
	var bin bytes.Buffer
	// Positions: 3 * vec3 (36 bytes)
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Anim 0 ("mixamo.com") times: 0.0, 3.0 (8 bytes)
	for _, f := range []float32{0, 3} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Anim 0 translation: (0,0,0) -> (3,0,0) (24 bytes)
	for _, f := range []float32{0, 0, 0, 3, 0, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Anim 0 rotation: identity -> 90 deg around Y (32 bytes)
	s45 := float32(math.Sin(math.Pi / 4))
	c45 := float32(math.Cos(math.Pi / 4))
	for _, f := range []float32{0, 0, 0, 1, 0, s45, 0, c45} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Anim 1 ("Die") times: 0.0, 1.0 (8 bytes)
	for _, f := range []float32{0, 1} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Anim 1 scale: (1,1,1) -> (0,0,0) (24 bytes)
	for _, f := range []float32{1, 1, 1, 0, 0, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}

	raw := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"name": "Hero", "mesh": 0}},
		"meshes": []any{map[string]any{
			"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0}}},
		}},
		"animations": []any{
			map[string]any{
				"name": "mixamo.com",
				"channels": []any{
					map[string]any{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}},
					map[string]any{"sampler": 1, "target": map[string]any{"node": 0, "path": "rotation"}},
				},
				"samplers": []any{
					map[string]any{"input": 1, "output": 2, "interpolation": "LINEAR"},
					map[string]any{"input": 1, "output": 3, "interpolation": "LINEAR"},
				},
			},
			map[string]any{
				"name": "Die",
				"channels": []any{
					map[string]any{"sampler": 0, "target": map[string]any{"node": 0, "path": "scale"}},
				},
				"samplers": []any{
					map[string]any{"input": 4, "output": 5, "interpolation": "LINEAR"},
				},
			},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float32{0}, "max": []float32{3}},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 2, "type": "VEC3"},
			map[string]any{"bufferView": 3, "componentType": 5126, "count": 2, "type": "VEC4"},
			map[string]any{"bufferView": 4, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float32{0}, "max": []float32{1}},
			map[string]any{"bufferView": 5, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 8},
			map[string]any{"buffer": 0, "byteOffset": 44, "byteLength": 24},
			map[string]any{"buffer": 0, "byteOffset": 68, "byteLength": 32},
			map[string]any{"buffer": 0, "byteOffset": 100, "byteLength": 8},
			map[string]any{"buffer": 0, "byteOffset": 108, "byteLength": 24},
		},
		"buffers": []any{map[string]any{"uri": "hero.bin", "byteLength": bin.Len()}},
	}
	js, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return js, bin.Bytes()
}

func TestModelClipsSliceRenameLoopAndFPSResample(t *testing.T) {
	root := t.TempDir()
	js, bin := makeAnimatedClipsGLTF(t)
	writeFile(t, filepath.Join(root, "models/hero.gltf"), js)
	writeFile(t, filepath.Join(root, "models/hero.bin"), bin)
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(`version: 2
name: ClipsTest
id: dev.example.clipstest
appVersion: '1'
window: {width: 320, height: 240}
assets:
  models:
    - in: models/hero.gltf
      out: assets/hero.glb
`))

	writeFile(t, filepath.Join(root, "models/hero.gltf.import.yaml"), []byte(`version: 1
model:
  fps: 10
  clips:
    - from: mixamo.com
      slices:
        - name: idle
          start: 0
          end: 10
          loop: true
        - name: attack
          start: 15
          end: 25
          loop: false
    - from: Die
      name: die
      loop: false
`))

	build(t, root, assetbuild.Builder{})
	doc := loadGLB(t, root, "assets/hero.glb")
	if len(doc.Animations) != 3 {
		t.Fatalf("len(Animations) = %d, want 3", len(doc.Animations))
	}
	gotNames := []string{doc.Animations[0].Name, doc.Animations[1].Name, doc.Animations[2].Name}
	if !slices.Equal(gotNames, []string{"idle", "attack", "die"}) {
		t.Fatalf("animation names = %v, want [idle attack die]", gotNames)
	}

	readLoop := func(a gltf.Animation) bool {
		t.Helper()
		var ex struct {
			Loop bool `json:"loop"`
		}
		if err := json.Unmarshal(a.Extras, &ex); err != nil {
			t.Fatalf("unmarshal extras %s: %v", a.Extras, err)
		}
		return ex.Loop
	}

	// idle: frames 0..10 at 10fps -> 11 keyframes, 0.0..1.0s, X from 0.0 to 1.0, loop=true.
	idle := doc.Animations[0]
	if !readLoop(idle) {
		t.Fatal("idle loop = false, want true")
	}
	if !(math.Abs(float64(idle.Duration-1.0)) <= 1e-4) {
		t.Fatalf("idle duration = %v, want 1.0", idle.Duration)
	}
	if len(idle.Channels[0].Times) != 11 {
		t.Fatalf("idle keyframes = %d, want 11", len(idle.Channels[0].Times))
	}
	if s0, s1 := idle.Channels[0].Sample(0).Translation.X, idle.Channels[0].Sample(1.0).Translation.X; !(math.Abs(float64(s0)) <= 1e-4) || !(math.Abs(float64(s1-1.0)) <= 1e-4) {
		t.Fatalf("idle translation X = (%v..%v), want (0..1)", s0, s1)
	}

	// attack: frames 15..25 at 10fps -> 11 keyframes, rebased 0.0..1.0s, X from 1.5 to 2.5, loop=false.
	attack := doc.Animations[1]
	if readLoop(attack) {
		t.Fatal("attack loop = true, want false")
	}
	if len(attack.Channels[0].Times) != 11 {
		t.Fatalf("attack keyframes = %d, want 11", len(attack.Channels[0].Times))
	}
	if s0, s1 := attack.Channels[0].Sample(0).Translation.X, attack.Channels[0].Sample(1.0).Translation.X; !(math.Abs(float64(s0-1.5)) <= 1e-4) || !(math.Abs(float64(s1-2.5)) <= 1e-4) {
		t.Fatalf("attack translation X = (%v..%v), want (1.5..2.5)", s0, s1)
	}

	// die: renamed from Die, resampled at 10fps -> 11 keyframes, scale (1..0), loop=false.
	die := doc.Animations[2]
	if readLoop(die) {
		t.Fatal("die loop = true, want false")
	}
	if len(die.Channels[0].Times) != 11 {
		t.Fatalf("die keyframes = %d, want 11", len(die.Channels[0].Times))
	}
	if sMid := die.Channels[0].Sample(0.5).Scale.X; !(math.Abs(float64(sMid-0.5)) <= 1e-4) {
		t.Fatalf("die scale at 0.5s = %v, want 0.5", sMid)
	}

	// Cache hit when nothing changes; cache invalidates when FPS changes.
	if rep := build(t, root, assetbuild.Builder{}); rep.Count(assetbuild.UpToDate) != 1 {
		t.Fatalf("second build = %+v, want UpToDate", rep.Targets)
	}
	writeFile(t, filepath.Join(root, "models/hero.gltf.import.yaml"), []byte("version: 1\nmodel:\n  fps: 5\n"))
	if rep := build(t, root, assetbuild.Builder{}); rep.Count(assetbuild.Built) != 1 {
		t.Fatalf("fps-only change build = %+v, want Built", rep.Targets)
	}
	doc = loadGLB(t, root, "assets/hero.glb")
	// FPS alone resamples both original animations at 5 Hz (3.0s -> 16 frames, 1.0s -> 6 frames).
	if len(doc.Animations) != 2 || len(doc.Animations[0].Channels[0].Times) != 16 || len(doc.Animations[1].Channels[0].Times) != 6 {
		t.Fatalf("fps=5 resampled counts = (%d, %d), want (16, 6)", len(doc.Animations[0].Channels[0].Times), len(doc.Animations[1].Channels[0].Times))
	}

	// Refusals: missing source animation, slices without fps, out-of-range slice start.
	for _, tc := range []struct {
		name, sidecar, want string
	}{
		{"unknown source", "version: 1\nmodel:\n  clips:\n    - from: Missing\n      name: x\n", `animation "Missing" not found`},
		{"slices without fps", "version: 1\nmodel:\n  clips:\n    - from: mixamo.com\n      slices:\n        - {name: idle, start: 0, end: 5}\n", "require model.fps > 0"},
		{"slice past duration", "version: 1\nmodel:\n  fps: 10\n  clips:\n    - from: Die\n      slices:\n        - {name: late, start: 20, end: 30}\n", "exceeds animation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, filepath.Join(root, "models/hero.gltf.import.yaml"), []byte(tc.sidecar))
			if _, err := tryBuild(root, assetbuild.Builder{}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func newMultiTargetProject(t *testing.T) string {
	t.Helper()
	root := newProject(t)
	writePNG(t, filepath.Join(root, "art/normal.png"), 32, 16, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
	writeFile(t, filepath.Join(root, "art/normal.png.import.yaml"), []byte("version: 1\nimage:\n  format: rgba8\n  maxSize: 16\n"))
	writeFile(t, filepath.Join(root, "fonts/go.ttf"), goregular.TTF)
	writeFile(t, filepath.Join(root, "models/tri.gltf"), []byte(triangleGLTF))
	writeFile(t, filepath.Join(root, "models/tri.bin"), triangleBin())
	writePNG(t, filepath.Join(root, "models/tri skin.png"), 4, 4, color.NRGBA{R: 255, A: 255})
	editProject(t, root, "  textures:\n", "  textures:\n    - in: art/normal.png\n      out: assets/normal.ktx2\n")
	editProject(t, root, "  manifest:\n", "  fonts:\n    - in: fonts/go.ttf\n      out: assets/fonts/hud.fnt\n      size: 16\n      chars: \"AB \"\n  models:\n    - in: models/tri.gltf\n      out: assets/tri.glb\n  manifest:\n")
	return root
}

func TestParallelBuildMatchesSequentialByteForByte(t *testing.T) {
	dir1 := newMultiTargetProject(t)
	dirN := newMultiTargetProject(t)

	rep1 := build(t, dir1, assetbuild.Builder{Version: "v1", Jobs: 1})
	repN := build(t, dirN, assetbuild.Builder{Version: "v1", Jobs: 4})

	if !reflect.DeepEqual(rep1, repN) {
		t.Fatalf("parallel report differs from sequential:\njobs=1: %+v\njobs=4: %+v", rep1, repN)
	}

	// Compare every built output and the incremental cache byte-for-byte.
	var paths []string
	for _, tgt := range rep1.Targets {
		paths = append(paths, tgt.Outputs...)
	}
	paths = append(paths, project.DefaultAssetsCache)
	for _, rel := range paths {
		b1, err := os.ReadFile(filepath.Join(dir1, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read jobs=1 %s: %v", rel, err)
		}
		bN, err := os.ReadFile(filepath.Join(dirN, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read jobs=4 %s: %v", rel, err)
		}
		if !bytes.Equal(b1, bN) {
			t.Fatalf("%s differs between Jobs=1 (%d B) and Jobs=4 (%d B)", rel, len(b1), len(bN))
		}
	}

	// Incremental rebuild and Check under parallel execution.
	if rep := build(t, dirN, assetbuild.Builder{Version: "v1", Jobs: 4}); rep.Count(assetbuild.UpToDate) != len(rep1.Targets) {
		t.Fatalf("parallel up-to-date = %+v, want all %d UpToDate", rep.Targets, len(rep1.Targets))
	}
	if rep := build(t, dirN, assetbuild.Builder{Version: "v1", Jobs: 4, Check: true}); rep.Count(assetbuild.UpToDate) != len(rep1.Targets) {
		t.Fatalf("parallel check = %+v, want all %d UpToDate", rep.Targets, len(rep1.Targets))
	}
}

func TestParallelBuildAggregatesErrorsDeterministicallyAndSavesGoodTargets(t *testing.T) {
	root := newMultiTargetProject(t)
	// Break two independent targets while leaving others valid.
	writeFile(t, filepath.Join(root, "art/albedo.png"), []byte("not a png"))
	writeFile(t, filepath.Join(root, "models/tri.gltf"), []byte("not json"))

	rep, err := tryBuild(root, assetbuild.Builder{Jobs: 4})
	if err == nil {
		t.Fatal("expected error from broken texture and model")
	}
	msg := err.Error()
	texIdx := strings.Index(msg, "texture assets/albedo.ktx2")
	modIdx := strings.Index(msg, "model assets/tri.glb")
	if texIdx < 0 || modIdx < 0 || texIdx > modIdx {
		t.Fatalf("error = %q, want deterministic order (texture before model)", msg)
	}
	// Valid targets still built and were saved to the cache.
	if rep.Count(assetbuild.Built) < 3 {
		t.Fatalf("expected valid targets to be recorded in report, got %+v", rep.Targets)
	}

	// Fixing both broken inputs rebuilds only those two targets (plus manifest), proving the good targets were cached.
	writePNG(t, filepath.Join(root, "art/albedo.png"), 16, 16, color.NRGBA{R: 30, G: 60, B: 90, A: 255})
	writeFile(t, filepath.Join(root, "models/tri.gltf"), []byte(triangleGLTF))
	rep2 := build(t, root, assetbuild.Builder{Jobs: 4})
	if got := statuses(rep2)["atlas assets/atlases/ui"]; got != assetbuild.UpToDate {
		t.Fatalf("ui atlas status after recovery = %s, want UpToDate", got)
	}
	if got := statuses(rep2)["texture assets/albedo.ktx2"]; got != assetbuild.Built {
		t.Fatalf("albedo status after recovery = %s, want Built", got)
	}
	if got := statuses(rep2)["model assets/tri.glb"]; got != assetbuild.Built {
		t.Fatalf("model status after recovery = %s, want Built", got)
	}
}

func TestParallelBuildCanceledContext(t *testing.T) {
	root := newMultiTargetProject(t)
	a, err := loadAssets(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := &assetbuild.Builder{Root: root, Jobs: 4}
	if _, err := b.Build(ctx, a); err != context.Canceled {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestModelFPSLongDurationAndHighFPSNoTimestampCollision(t *testing.T) {
	root := t.TempDir()
	var bin bytes.Buffer
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Long duration >= 20s where float32 ULP exceeds 1e-6.
	for _, f := range []float32{0, 25} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	for _, f := range []float32{0, 0, 0, 25, 0, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	raw := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"name": "Long", "mesh": 0}},
		"meshes": []any{map[string]any{
			"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0}}},
		}},
		"animations": []any{map[string]any{
			"name":     "LongWalk",
			"channels": []any{map[string]any{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}}},
			"samplers": []any{map[string]any{"input": 1, "output": 2, "interpolation": "LINEAR"}},
		}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float32{0}, "max": []float32{25}},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 8},
			map[string]any{"buffer": 0, "byteOffset": 44, "byteLength": 24},
		},
		"buffers": []any{map[string]any{"uri": "long.bin", "byteLength": bin.Len()}},
	}
	js, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "models/long.gltf"), js)
	writeFile(t, filepath.Join(root, "models/long.bin"), bin.Bytes())
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(`version: 2
name: LongAnim
id: dev.example.longanim
appVersion: '1'
window: {width: 320, height: 240}
assets:
  models:
    - in: models/long.gltf
      out: assets/long.glb
`))

	for _, fps := range []string{"240", "1000"} {
		writeFile(t, filepath.Join(root, "models/long.gltf.import.yaml"), []byte("version: 1\nmodel:\n  fps: "+fps+"\n"))
		build(t, root, assetbuild.Builder{})
		doc := loadGLB(t, root, "assets/long.glb")
		times := doc.Animations[0].Channels[0].Times
		if len(times) < 100 || times[0] != 0 || times[len(times)-1] != 25 {
			t.Fatalf("fps=%s times range = [%v..%v] (len=%d)", fps, times[0], times[len(times)-1], len(times))
		}
		for i := 1; i < len(times); i++ {
			if !(times[i] > times[i-1]) {
				t.Fatalf("fps=%s non-increasing timestamps at %d: %v <= %v", fps, i, times[i], times[i-1])
			}
		}
	}
}

func TestModelClipsCubicSplineStepAndQuaternionContinuity(t *testing.T) {
	root := t.TempDir()
	var bin bytes.Buffer
	// Positions: 3 * vec3 = 36 bytes
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Times: 0.0, 2.0 (8 bytes)
	for _, f := range []float32{0, 2} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// CUBICSPLINE translation (2 keys * 3 vec3 [inTangent, value, outTangent] = 18 floats = 72 bytes).
	// v0=(0,0,0), outTangent=(0,0,0), inTangent=(0,0,0), v1=(2,0,0) -> smooth S-curve: at t=1.0 -> X=1.0, at t=0.5 -> X=0.3125.
	for _, f := range []float32{
		0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 2, 0, 0, 0, 0, 0,
	} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// STEP scale: (1,1,1) -> (3,3,3) (24 bytes)
	for _, f := range []float32{1, 1, 1, 3, 3, 3} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Rotation with antipodal sign flip (dot < 0): (0,0,0,1) -> -(0, sin(15°), 0, cos(15°)) (32 bytes)
	s15 := float32(math.Sin(15 * math.Pi / 180))
	c15 := float32(math.Cos(15 * math.Pi / 180))
	for _, f := range []float32{0, 0, 0, 1, 0, -s15, 0, -c15} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	// Pointer VEC4 (non-rotation nested path): (1,2,3,4) -> (5,6,7,8) (32 bytes)
	for _, f := range []float32{1, 2, 3, 4, 5, 6, 7, 8} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}

	raw := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{gltf.ExtAnimationPointer},
		"scene":          0,
		"scenes":         []any{map[string]any{"nodes": []int{0}}},
		"nodes":          []any{map[string]any{"name": "Rig", "mesh": 0}},
		"meshes":         []any{map[string]any{"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0}}}}},
		"animations": []any{map[string]any{
			"name": "Curves",
			"channels": []any{
				map[string]any{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}},
				map[string]any{"sampler": 1, "target": map[string]any{"node": 0, "path": "scale"}},
				map[string]any{"sampler": 2, "target": map[string]any{"node": 0, "path": "rotation"}},
				map[string]any{"sampler": 3, "target": map[string]any{
					"path": "pointer",
					"extensions": map[string]any{
						gltf.ExtAnimationPointer: map[string]any{"pointer": "/nodes/0/extensions/custom/rotation"},
					},
				}},
			},
			"samplers": []any{
				map[string]any{"input": 1, "output": 2, "interpolation": "CUBICSPLINE"},
				map[string]any{"input": 1, "output": 3, "interpolation": "STEP"},
				map[string]any{"input": 1, "output": 4, "interpolation": "LINEAR"},
				map[string]any{"input": 1, "output": 5, "interpolation": "LINEAR"},
			},
		}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float32{0}, "max": []float32{2}},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 6, "type": "VEC3"},
			map[string]any{"bufferView": 3, "componentType": 5126, "count": 2, "type": "VEC3"},
			map[string]any{"bufferView": 4, "componentType": 5126, "count": 2, "type": "VEC4"},
			map[string]any{"bufferView": 5, "componentType": 5126, "count": 2, "type": "VEC4"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 8},
			map[string]any{"buffer": 0, "byteOffset": 44, "byteLength": 72},
			map[string]any{"buffer": 0, "byteOffset": 116, "byteLength": 24},
			map[string]any{"buffer": 0, "byteOffset": 140, "byteLength": 32},
			map[string]any{"buffer": 0, "byteOffset": 172, "byteLength": 32},
		},
		"buffers": []any{map[string]any{"uri": "curves.bin", "byteLength": bin.Len()}},
	}
	js, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "models/curves.gltf"), js)
	writeFile(t, filepath.Join(root, "models/curves.bin"), bin.Bytes())
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(`version: 2
name: CurvesTest
id: dev.example.curvestest
appVersion: '1'
window: {width: 320, height: 240}
assets:
  models:
    - in: models/curves.gltf
      out: assets/curves.glb
`))

	// Slice frames 0..4 at fps 4 (0.0..1.0s) and verify CUBICSPLINE evaluation, STEP preservation, quaternion continuity, and non-rotation pointer.
	writeFile(t, filepath.Join(root, "models/curves.gltf.import.yaml"), []byte(`version: 1
model:
  fps: 4
  clips:
    - from: Curves
      slices:
        - name: first_half
          start: 0
          end: 4
`))
	build(t, root, assetbuild.Builder{})
	doc := loadGLB(t, root, "assets/curves.glb")
	anim := doc.Animations[0]
	if anim.Name != "first_half" || len(anim.Channels) != 3 || len(anim.Pointers) != 1 {
		t.Fatalf("sliced anim = %q (%d channels, %d pointers)", anim.Name, len(anim.Channels), len(anim.Pointers))
	}
	// CUBICSPLINE baked to LINEAR with Hermite value at t=0.5s: s=0.25, h01=3*s^2-2*s^3=0.15625, v1=2 -> 0.3125.
	transCh := anim.Channels[0]
	if transCh.Interpolation != gltf.InterpolationLinear {
		t.Fatalf("translation interp = %s, want LINEAR", transCh.Interpolation)
	}
	if got := transCh.Sample(0.5).Translation.X; !(math.Abs(float64(got-0.3125)) <= 1e-4) {
		t.Fatalf("cubic spline X at 0.5s = %v, want 0.3125", got)
	}
	// STEP preserved.
	if anim.Channels[1].Interpolation != gltf.InterpolationStep {
		t.Fatalf("scale interp = %s, want STEP", anim.Channels[1].Interpolation)
	}
	// Quaternion hemisphere continuity across consecutive keyframes (all dot products >= 0).
	rotVals := anim.Channels[2].Values
	for k := 1; k < len(anim.Channels[2].Times); k++ {
		p, c := (k-1)*4, k*4
		dot := rotVals[p]*rotVals[c] + rotVals[p+1]*rotVals[c+1] + rotVals[p+2]*rotVals[c+2] + rotVals[p+3]*rotVals[c+3]
		if !(dot >= 0) {
			t.Fatalf("quaternion flipped hemisphere between key %d and %d (dot=%v)", k-1, k, dot)
		}
	}
	// Non-rotation nested pointer /nodes/0/extensions/custom/rotation was NOT normalized as a unit quaternion.
	ptrVals := anim.Pointers[0].Values
	if !(math.Abs(float64(ptrVals[0]-1)) <= 1e-4) || !(math.Abs(float64(ptrVals[3]-4)) <= 1e-4) {
		t.Fatalf("nested custom/rotation pointer was altered: got %v, want [1 2 3 4 ...]", ptrVals[:4])
	}
}

func TestModelSkipNodesLODSpringBoneSkeletonDuplicatesAndMissing(t *testing.T) {
	t.Run("msft_lod_and_screencoverage_lockstep", func(t *testing.T) {
		root := t.TempDir()
		var bin bytes.Buffer
		for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
			_ = binary.Write(&bin, binary.LittleEndian, f)
		}
		raw := map[string]any{
			"asset":          map[string]any{"version": "2.0"},
			"extensionsUsed": []string{gltf.ExtMSFTLOD},
			"scene":          0,
			"scenes":         []any{map[string]any{"nodes": []int{0}}},
			"nodes": []any{
				map[string]any{
					"name": "Tree_LOD0",
					"mesh": 0,
					"extensions": map[string]any{
						gltf.ExtMSFTLOD: map[string]any{"ids": []int{1, 2}},
					},
					"extras": map[string]any{
						"MSFT_screencoverage": []float64{0.8, 0.4, 0.1},
					},
				},
				map[string]any{"name": "Tree_LOD1", "mesh": 0},
				map[string]any{"name": "Tree_LOD2", "mesh": 0},
			},
			"meshes":      []any{map[string]any{"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0}}}}},
			"accessors":   []any{map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}}},
			"bufferViews": []any{map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36}},
			"buffers":     []any{map[string]any{"uri": "lod.bin", "byteLength": bin.Len()}},
		}
		js, _ := json.Marshal(raw)
		writeFile(t, filepath.Join(root, "models/lod.gltf"), js)
		writeFile(t, filepath.Join(root, "models/lod.bin"), bin.Bytes())
		writeFile(t, filepath.Join(root, "game.yaml"), []byte("version: 2\nname: LOD\nid: dev.example.lod\nappVersion: '1'\nwindow: {width: 320, height: 240}\nassets:\n  models:\n    - in: models/lod.gltf\n      out: assets/lod.glb\n"))

		// Skip middle LOD1 -> ids remapped to [1] (Tree_LOD2) and coverage becomes [0.8, 0.1].
		writeFile(t, filepath.Join(root, "models/lod.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes: [Tree_LOD1]\n"))
		build(t, root, assetbuild.Builder{})
		doc := loadGLB(t, root, "assets/lod.glb")
		if !slices.Equal(doc.Nodes[0].LODs, []int{1}) {
			t.Fatalf("LODs = %v, want [1]", doc.Nodes[0].LODs)
		}
		if len(doc.Nodes[0].LODScreenCoverage) != 2 || !(math.Abs(float64(doc.Nodes[0].LODScreenCoverage[0]-0.8)) <= 1e-4) || !(math.Abs(float64(doc.Nodes[0].LODScreenCoverage[1]-0.1)) <= 1e-4) {
			t.Fatalf("LODScreenCoverage = %v, want [0.8 0.1]", doc.Nodes[0].LODScreenCoverage)
		}

		// Skip both LOD1 and LOD2 -> MSFT_lod and MSFT_screencoverage are both stripped cleanly.
		writeFile(t, filepath.Join(root, "models/lod.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes: [Tree_LOD1, Tree_LOD2]\n"))
		build(t, root, assetbuild.Builder{})
		doc = loadGLB(t, root, "assets/lod.glb")
		if len(doc.Nodes[0].LODs) != 0 || len(doc.Nodes[0].LODScreenCoverage) != 0 {
			t.Fatalf("expected LODs and coverage stripped, got LODs=%v cov=%v", doc.Nodes[0].LODs, doc.Nodes[0].LODScreenCoverage)
		}
	})

	t.Run("vrmc_springbone_remaps_and_drops_skipped_collider", func(t *testing.T) {
		root := t.TempDir()
		raw := map[string]any{
			"asset":          map[string]any{"version": "2.0"},
			"extensionsUsed": []string{gltf.ExtVRMCSpringBone},
			"scene":          0,
			"scenes":         []any{map[string]any{"nodes": []int{0, 1, 2}}},
			"nodes": []any{
				map[string]any{"name": "SkipMe"},
				map[string]any{"name": "Head", "children": []int{3}},
				map[string]any{"name": "SkipCollider"},
				map[string]any{"name": "HairTip"},
			},
			"extensions": map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []any{
						map[string]any{"node": 2, "shape": map[string]any{"sphere": map[string]any{"radius": 0.1}}},
						map[string]any{"node": 1, "shape": map[string]any{"sphere": map[string]any{"radius": 0.2}}},
					},
					"colliderGroups": []any{
						map[string]any{"name": "g0", "colliders": []int{0}},
						map[string]any{"name": "g1", "colliders": []int{1}},
					},
					"springs": []any{
						map[string]any{
							"name":           "hair",
							"center":         1,
							"colliderGroups": []int{0, 1},
							"joints": []any{
								map[string]any{"node": 1},
								map[string]any{"node": 3},
							},
						},
					},
				},
			},
		}
		js, _ := json.Marshal(raw)
		writeFile(t, filepath.Join(root, "models/sb.gltf"), js)
		writeFile(t, filepath.Join(root, "models/sb.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes: [SkipMe, SkipCollider]\n"))
		writeFile(t, filepath.Join(root, "game.yaml"), []byte("version: 2\nname: SB\nid: dev.example.sb\nappVersion: '1'\nwindow: {width: 320, height: 240}\nassets:\n  models:\n    - in: models/sb.gltf\n      out: assets/sb.glb\n"))

		build(t, root, assetbuild.Builder{})
		doc := loadGLB(t, root, "assets/sb.glb")
		sb, err := doc.SpringBone()
		if err != nil {
			t.Fatalf("SpringBone(): %v", err)
		}
		// Remaining nodes: [0: Head, 1: HairTip]. Collider 0 dropped; collider 1 remapped to node 0.
		if len(sb.Colliders) != 1 || sb.Colliders[0].Node != 0 {
			t.Fatalf("colliders = %+v, want 1 collider on node 0", sb.Colliders)
		}
		if len(sb.Springs) != 1 || sb.Springs[0].Center != 0 || sb.Springs[0].Joints[0].Node != 0 || sb.Springs[0].Joints[1].Node != 1 {
			t.Fatalf("springs = %+v, want center=0 joints=[0,1]", sb.Springs)
		}
	})

	t.Run("skin_skeleton_non_ancestor_and_duplicates_and_missing", func(t *testing.T) {
		root := t.TempDir()
		js, bin := makeSkinnedRigGLTF(t)
		// Parse and tweak: add a non-ancestor SkeletonHelper node (index 5) set as skin.skeleton,
		// and two nodes both named "DupHelper" (indices 6, 7).
		var raw map[string]any
		if err := json.Unmarshal(js, &raw); err != nil {
			t.Fatal(err)
		}
		nodes := raw["nodes"].([]any)
		nodes = append(nodes,
			map[string]any{"name": "SkeletonHelper"},
			map[string]any{"name": "DupHelper"},
			map[string]any{"name": "DupHelper"},
		)
		raw["nodes"] = nodes
		raw["scenes"].([]any)[0].(map[string]any)["nodes"] = []int{0, 5, 6, 7}
		raw["skins"].([]any)[0].(map[string]any)["skeleton"] = 5
		modJS, _ := json.Marshal(raw)
		writeFile(t, filepath.Join(root, "models/rig.gltf"), modJS)
		writeFile(t, filepath.Join(root, "models/rig.bin"), bin)
		writeFile(t, filepath.Join(root, "game.yaml"), []byte("version: 2\nname: SkelTest\nid: dev.example.skeltest\nappVersion: '1'\nwindow: {width: 320, height: 240}\nassets:\n  models:\n    - in: models/rig.gltf\n      out: assets/rig.glb\n"))

		// Non-existent node name is a clean no-op.
		writeFile(t, filepath.Join(root, "models/rig.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes: [DoesNotExist]\n"))
		build(t, root, assetbuild.Builder{})
		doc := loadGLB(t, root, "assets/rig.glb")
		if len(doc.Nodes) != 8 {
			t.Fatalf("missing skipNodes altered node count: got %d, want 8", len(doc.Nodes))
		}

		// Skipping non-ancestor SkeletonHelper deletes skin.skeleton cleanly, and skipping DupHelper removes BOTH duplicates.
		writeFile(t, filepath.Join(root, "models/rig.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes: [SkeletonHelper, DupHelper]\n"))
		build(t, root, assetbuild.Builder{})
		doc = loadGLB(t, root, "assets/rig.glb")
		if len(doc.Nodes) != 5 {
			t.Fatalf("nodes after skipping SkeletonHelper + both DupHelper = %d, want 5", len(doc.Nodes))
		}
		if doc.Skins[0].Skeleton != -1 {
			t.Fatalf("skin.Skeleton = %d, want -1 (deleted)", doc.Skins[0].Skeleton)
		}

		// Skipping Rig (which contains both Body and Joint0) drops the whole rig; instead test
		// skipping an ancestor of Joint0 (Armature, set as skin.skeleton) while Body survives.
		nodes[0].(map[string]any)["children"] = []int{1, 2, 8}
		nodes = append(nodes, map[string]any{"name": "Armature", "children": []int{3}})
		raw["nodes"] = nodes
		raw["skins"].([]any)[0].(map[string]any)["skeleton"] = 8
		modJS2, _ := json.Marshal(raw)
		writeFile(t, filepath.Join(root, "models/rig.gltf"), modJS2)
		writeFile(t, filepath.Join(root, "models/rig.gltf.import.yaml"), []byte("version: 1\nmodel:\n  skipNodes: [Armature]\n"))
		if _, err := tryBuild(root, assetbuild.Builder{}); err == nil || !strings.Contains(err.Error(), "referenced as a joint by skin") {
			t.Fatalf("skipping skin.skeleton ancestor of active joint err = %v, want skin joint error", err)
		}
	})
}
