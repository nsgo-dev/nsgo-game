package editor_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestAssetGeneratorKindsValidAndGeneratable(t *testing.T) {
	for _, kind := range []editor.AssetGeneratorKind{
		editor.AssetGenImages,
		editor.AssetGenSound,
		editor.AssetGenTextures,
		editor.AssetGenModels,
		editor.AssetGenAnimation,
		editor.AssetGenTiles,
	} {
		if !kind.Valid() {
			t.Errorf("kind %q rejected by Valid", kind)
		}
		if !kind.Generatable() {
			t.Errorf("kind %q rejected by Generatable", kind)
		}
	}
	if editor.AssetGeneratorKind("meshes").Valid() {
		t.Fatal(`unknown kind "meshes" accepted by Valid`)
	}
	if editor.AssetGeneratorKind("meshes").Generatable() {
		t.Fatal(`unknown kind "meshes" accepted by Generatable`)
	}
}

func makeSolidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildFixtureGLB builds a minimal valid glTF 2.0 binary (.glb) in memory with configurable triangle count, bounding extent, optional embedded PNG texture, and optional animation clip.
func buildFixtureGLB(t *testing.T, tris int, extent float32, texDim int, withAnimation bool) []byte {
	t.Helper()
	if tris < 1 {
		tris = 1
	}
	if extent <= 0 {
		extent = 1.0
	}
	half := extent * 0.5

	var bin bytes.Buffer
	pad4 := func() {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
	}

	// 1. Positions: 3 vertices per triangle for simplicity.
	posOffset := bin.Len()
	vertCount := tris * 3
	minP := [3]float32{-half, 0, -half}
	maxP := [3]float32{half, extent, half}
	for i := 0; i < tris; i++ {
		z := -half + extent*float32(i%max(1, tris))/float32(max(1, tris))
		verts := [3][3]float32{
			{-half, 0, z},
			{half, 0, z},
			{0, extent, half},
		}
		for _, v := range verts {
			for _, f := range v {
				_ = binary.Write(&bin, binary.LittleEndian, f)
			}
		}
	}
	posLen := bin.Len() - posOffset
	pad4()

	bufferViews := []map[string]any{
		{"buffer": 0, "byteOffset": posOffset, "byteLength": posLen, "target": 34962},
	}
	accessors := []map[string]any{
		{
			"bufferView":    0,
			"componentType": 5126,
			"count":         vertCount,
			"type":          "VEC3",
			"min":           []float32{minP[0], minP[1], minP[2]},
			"max":           []float32{maxP[0], maxP[1], maxP[2]},
		},
	}

	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []map[string]any{
			{"nodes": []int{0}},
		},
		"nodes": []map[string]any{
			{"name": "Prop", "mesh": 0, "translation": []float32{0, 0, 0}},
		},
		"meshes": []map[string]any{
			{
				"name": "PropMesh",
				"primitives": []map[string]any{
					{"attributes": map[string]int{"POSITION": 0}, "mode": 4, "material": 0},
				},
			},
		},
		"materials": []map[string]any{
			{
				"name": "PropMat",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{0.6, 0.72, 0.88, 1.0},
					"metallicFactor":  0.1,
					"roughnessFactor": 0.7,
				},
			},
		},
	}

	if texDim > 0 {
		pngBytes := makeSolidPNG(t, texDim, texDim, color.RGBA{0x7A, 0x9B, 0xC4, 0xFF})
		imgOffset := bin.Len()
		bin.Write(pngBytes)
		imgLen := len(pngBytes)
		pad4()
		bvIdx := len(bufferViews)
		bufferViews = append(bufferViews, map[string]any{
			"buffer":     0,
			"byteOffset": imgOffset,
			"byteLength": imgLen,
		})
		doc["images"] = []map[string]any{
			{"bufferView": bvIdx, "mimeType": "image/png"},
		}
		doc["textures"] = []map[string]any{
			{"source": 0},
		}
		doc["materials"].([]map[string]any)[0]["pbrMetallicRoughness"].(map[string]any)["baseColorTexture"] = map[string]int{"index": 0}
	}

	if withAnimation {
		timeOffset := bin.Len()
		_ = binary.Write(&bin, binary.LittleEndian, float32(0.0))
		_ = binary.Write(&bin, binary.LittleEndian, float32(0.5))
		timeLen := bin.Len() - timeOffset
		pad4()
		timeBV := len(bufferViews)
		bufferViews = append(bufferViews, map[string]any{"buffer": 0, "byteOffset": timeOffset, "byteLength": timeLen})
		timeAcc := len(accessors)
		accessors = append(accessors, map[string]any{
			"bufferView":    timeBV,
			"componentType": 5126,
			"count":         2,
			"type":          "SCALAR",
			"min":           []float32{0.0},
			"max":           []float32{0.5},
		})

		valOffset := bin.Len()
		for _, f := range []float32{0, 0, 0, 0, 0.5, 0} {
			_ = binary.Write(&bin, binary.LittleEndian, f)
		}
		valLen := bin.Len() - valOffset
		pad4()
		valBV := len(bufferViews)
		bufferViews = append(bufferViews, map[string]any{"buffer": 0, "byteOffset": valOffset, "byteLength": valLen})
		valAcc := len(accessors)
		accessors = append(accessors, map[string]any{
			"bufferView":    valBV,
			"componentType": 5126,
			"count":         2,
			"type":          "VEC3",
		})

		doc["animations"] = []map[string]any{
			{
				"name": "bob",
				"samplers": []map[string]any{
					{"input": timeAcc, "output": valAcc, "interpolation": "LINEAR"},
				},
				"channels": []map[string]any{
					{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}},
				},
			},
		}
	}

	doc["buffers"] = []map[string]any{{"byteLength": bin.Len()}}
	doc["bufferViews"] = bufferViews
	doc["accessors"] = accessors

	jsonChunk, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	binChunk := bin.Bytes()
	for len(binChunk)%4 != 0 {
		binChunk = append(binChunk, 0)
	}

	totalLen := 12 + 8 + len(jsonChunk) + 8 + len(binChunk)
	var out bytes.Buffer
	out.WriteString("glTF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jsonChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A)) // JSON
	out.Write(jsonChunk)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(binChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942)) // BIN
	out.Write(binChunk)
	return out.Bytes()
}

func startCustomGeneratorServer(t *testing.T, name, toolName string, handler func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error)) sdkmcp.Transport {
	t.Helper()
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{Name: name, Version: "1.0.0"}, nil)
	srv.AddTool(&sdkmcp.Tool{Name: toolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, handler)
	ct, st := sdkmcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = srv.Run(ctx, st) }()
	return ct
}

func TestGenerateAssetTexturesKind(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	before := listAllFiles(t, dir)

	albedo := makeSolidPNG(t, 32, 32, color.RGBA{0x70, 0x7A, 0x88, 0xFF})
	normal := makeSolidPNG(t, 32, 32, color.RGBA{0x80, 0x80, 0xFF, 0xFF})
	rough := makeSolidPNG(t, 32, 32, color.RGBA{0xC0, 0xC0, 0xC0, 0xFF})
	badMode := true

	tr := startCustomGeneratorServer(t, "tex-gen", "generate_texture", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		cand := map[string]any{
			"seed":          101,
			"mimeType":      "image/png",
			"data":          base64.StdEncoding.EncodeToString(albedo),
			"normalMap":     base64.StdEncoding.EncodeToString([]byte("<html>not an image</html>")),
			"roughnessMap":  base64.StdEncoding.EncodeToString(rough),
			"license":       "CC0-1.0",
			"commercialUse": true,
		}
		if !badMode {
			cand["normalMap"] = base64.StdEncoding.EncodeToString(normal)
		}
		body, _ := json.Marshal(map[string]any{"model": "pbr-v1", "candidates": []any{cand}})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "tex-gen", Kind: editor.AssetGenTextures}, tr); err != nil {
		t.Fatal(err)
	}

	// Malformed normal map payload must be refused in memory without writing any files.
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/textures/stone.png",
		Generator:  "tex-gen",
		Prompt:     "dungeon stone",
		Count:      1,
	}); err == nil || !strings.Contains(err.Error(), "normal map") {
		t.Fatalf("malformed texture payload err = %v, want normal map refusal", err)
	}
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("refused texture generation wrote files: %v", after)
	}

	// Valid payload previews in memory and writes zero project files before Pick.
	badMode = false
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/textures/stone.png",
		Generator:  "tex-gen",
		Prompt:     "weathered dungeon stone",
		Count:      1,
	})
	if err != nil {
		t.Fatalf("GenerateAsset(textures): %v", err)
	}
	if len(req.Candidates) != 1 || req.Candidates[0].Pixels == nil || len(req.Candidates[0].ExtraFiles) != 3 {
		t.Fatalf("texture candidate = %+v, want pixels + 3 secondary files (normal, roughness, material)", req.Candidates)
	}
	if afterGen := listAllFiles(t, dir); !slices.Equal(before, afterGen) {
		t.Fatalf("texture generation wrote files before Pick: %v", afterGen)
	}

	// Pick writes albedo + normal + roughness + .material.yaml + .source.yaml as ONE undo step.
	if err := ed.PickGeneratedCandidate(req.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate(textures): %v", err)
	}
	for _, rel := range []string{
		"art/textures/stone.png",
		"art/textures/stone_normal.png",
		"art/textures/stone_roughness.png",
		"art/textures/stone.material.yaml",
		"art/textures/stone.png.source.yaml",
	} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected picked texture file %s: %v", rel, err)
		}
	}
	matBytes, err := os.ReadFile(filepath.Join(dir, "art", "textures", "stone.material.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	mat, err := resource.ParseAs[*resource.Material](matBytes)
	if err != nil {
		t.Fatalf("ParseMaterial draft: %v", err)
	}
	if mat.Texture != "art/textures/stone.png" || mat.NormalMap == nil || mat.NormalMap.Texture != "art/textures/stone_normal.png" || mat.RoughnessMap != "art/textures/stone_roughness.png" {
		t.Fatalf("material draft = %+v", mat)
	}
	srcBytes, err := os.ReadFile(filepath.Join(dir, "art", "textures", "stone.png.source.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := importsettings.ParseAssetSource(srcBytes)
	if err != nil {
		t.Fatalf("ParseAssetSource: %v", err)
	}
	if src.Version != importsettings.AssetSourceCurrentVersion || src.Kind != "textures" || len(src.Files) != 4 {
		t.Fatalf("source sidecar = %+v, want v2 kind=textures with 4 covered files", src)
	}

	// Single Undo removes ALL 5 files cleanly.
	ed.Undo()
	if afterUndo := listAllFiles(t, dir); !slices.Equal(before, afterUndo) {
		t.Fatalf("Undo did not clean up all texture files: before=%v after=%v", before, afterUndo)
	}
}

func TestGenerateAssetModelsKind(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	before := listAllFiles(t, dir)

	goodGLB := buildFixtureGLB(t, 12, 1.5, 64, false)
	overBudgetGLB := buildFixtureGLB(t, 200, 14.0, 64, false)
	badMode := true

	tr := startCustomGeneratorServer(t, "mesh-gen", "generate_model", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		if badMode {
			body, _ := json.Marshal(map[string]any{
				"model": "mesh-v1",
				"candidates": []map[string]any{
					{"seed": 1, "mimeType": "model/gltf-binary", "data": base64.StdEncoding.EncodeToString([]byte("not a glb"))},
				},
			})
			return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
		}
		body, _ := json.Marshal(map[string]any{
			"model":         "mesh-v1",
			"license":       "CC0-1.0",
			"commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 10, "mimeType": "model/gltf-binary", "data": base64.StdEncoding.EncodeToString(goodGLB)},
				{"seed": 11, "mimeType": "model/gltf-binary", "data": base64.StdEncoding.EncodeToString(overBudgetGLB)},
			},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "mesh-gen", Kind: editor.AssetGenModels}, tr); err != nil {
		t.Fatal(err)
	}

	brief := editor.DefaultAssetStyleBrief()
	brief.MaxModelTriangles = 100
	brief.MaxModelBounds = 5.0
	ed.SetAssetStyleBrief(brief)

	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "models/crate.glb",
		Generator:  "mesh-gen",
		Prompt:     "wooden crate",
	}); err == nil || !strings.Contains(err.Error(), "3D model") {
		t.Fatalf("malformed GLB err = %v, want 3D model refusal", err)
	}
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("refused model generation wrote files: %v", after)
	}

	badMode = false
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "models/crate.glb",
		Generator:  "mesh-gen",
		Prompt:     "wooden crate with iron bands",
		Count:      2,
	})
	if err != nil {
		t.Fatalf("GenerateAsset(models): %v", err)
	}
	if len(req.Candidates) != 2 || req.Candidates[0].Pixels == nil || req.Candidates[0].ModelTriangles != 12 {
		t.Fatalf("model candidate A = %+v", req.Candidates[0])
	}
	for _, chk := range req.Candidates[0].Checks {
		if !chk.Pass {
			t.Errorf("in-budget model candidate A failed check %s: %s", chk.Title, chk.Detail)
		}
	}
	failedBudget := false
	for _, chk := range req.Candidates[1].Checks {
		if !chk.Pass {
			failedBudget = true
		}
	}
	if !failedBudget {
		t.Fatal("over-budget model candidate B passed all brief checks, want failure")
	}

	// Previewing candidate A in the 3D model viewer works purely in memory without writing to disk.
	info, err := ed.PreviewGeneratedModelCandidate(req.ID, "A")
	if err != nil {
		t.Fatalf("PreviewGeneratedModelCandidate: %v", err)
	}
	if len(info.Meshes) == 0 || info.Meshes[0].Triangles != 12 {
		t.Fatalf("model preview info = %+v, want 12 triangles", info)
	}
	if afterPreview := listAllFiles(t, dir); !slices.Equal(before, afterPreview) {
		t.Fatalf("model preview wrote files before Pick: %v", afterPreview)
	}

	if err := ed.PickGeneratedCandidate(req.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate(models): %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "models", "crate.glb")); err != nil {
		t.Fatalf("crate.glb missing after Pick: %v", err)
	}
	srcBytes, err := os.ReadFile(filepath.Join(dir, "models", "crate.glb.source.yaml"))
	if err != nil {
		t.Fatalf("crate.glb.source.yaml missing after Pick: %v", err)
	}
	src, err := importsettings.ParseAssetSource(srcBytes)
	if err != nil {
		t.Fatalf("ParseAssetSource(models): %v", err)
	}
	if src.Version != importsettings.AssetSourceCurrentVersion || src.Kind != "models" {
		t.Fatalf("model source = %+v, want v2 kind=models", src)
	}

	ed.Undo()
	if afterUndo := listAllFiles(t, dir); !slices.Equal(before, afterUndo) {
		t.Fatalf("Undo did not clean up model files: %v", afterUndo)
	}
}

func TestGenerateAssetAnimationKindSpriteStripAndGLTF(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	before := listAllFiles(t, dir)

	// 1. Sprite strip: malformed single-frame strip refused; valid 64x16 (4 frames of 16x16) slices into atlas JSON.
	singleFrame := makeSolidPNG(t, 16, 16, color.RGBA{0x44, 0xAA, 0x66, 0xFF})
	stripPNG := makeSolidPNG(t, 64, 16, color.RGBA{0x44, 0xAA, 0x66, 0xFF})
	animGLB := buildFixtureGLB(t, 8, 1.0, 0, true)
	staticGLB := buildFixtureGLB(t, 8, 1.0, 0, false)
	mode := "bad-strip"

	tr := startCustomGeneratorServer(t, "anim-gen", "generate_animation", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		var cand map[string]any
		switch mode {
		case "bad-strip":
			cand = map[string]any{"seed": 1, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(singleFrame)}
		case "good-strip":
			cand = map[string]any{"seed": 2, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(stripPNG), "frameWidth": 16, "frameHeight": 16, "fps": 10, "clipName": "walk"}
		case "bad-glb":
			cand = map[string]any{"seed": 3, "mimeType": "model/gltf-binary", "data": base64.StdEncoding.EncodeToString(staticGLB)}
		case "good-glb":
			cand = map[string]any{"seed": 4, "mimeType": "model/gltf-binary", "data": base64.StdEncoding.EncodeToString(animGLB)}
		}
		body, _ := json.Marshal(map[string]any{"model": "anim-v1", "license": "CC0-1.0", "commercialUse": true, "candidates": []any{cand}})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "anim-gen", Kind: editor.AssetGenAnimation}, tr); err != nil {
		t.Fatal(err)
	}

	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/anim/hero_walk.png",
		Generator:  "anim-gen",
		Prompt:     "hero walking cycle",
	}); err == nil {
		t.Fatal("single-frame sprite strip accepted, want refusal")
	}
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("refused sprite strip wrote files: %v", after)
	}

	mode = "good-strip"
	stripReq, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/anim/hero_walk.png",
		Generator:  "anim-gen",
		Prompt:     "hero walking cycle 4 frames",
	})
	if err != nil {
		t.Fatalf("GenerateAsset(animation strip): %v", err)
	}
	if len(stripReq.Candidates) != 1 || stripReq.Candidates[0].AnimFrameCount != 4 || len(stripReq.Candidates[0].ExtraFiles) != 1 {
		t.Fatalf("strip candidate = %+v", stripReq.Candidates[0])
	}
	if err := ed.PickGeneratedCandidate(stripReq.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate(animation strip): %v", err)
	}
	atlasData, err := os.ReadFile(filepath.Join(dir, "art", "anim", "hero_walk.json"))
	if err != nil {
		t.Fatalf("hero_walk.json missing after Pick: %v", err)
	}
	atlas, err := sprite.LoadAtlas(core.ImageSource{Pixels: stripReq.Candidates[0].Pixels}, atlasData)
	if err != nil || len(atlas.Frames) != 4 || len(atlas.Animations) != 1 {
		t.Fatalf("LoadAtlas = (frames=%d anims=%d err=%v), want 4 frames and 1 clip", len(atlas.Frames), len(atlas.Animations), err)
	}
	ed.Undo()
	if afterUndo := listAllFiles(t, dir); !slices.Equal(before, afterUndo) {
		t.Fatalf("Undo did not clean up animation strip + atlas files: %v", afterUndo)
	}

	// 2. glTF animation clips: static GLB without clips refused; animated GLB succeeds.
	mode = "bad-glb"
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "models/hero_bob.glb",
		Generator:  "anim-gen",
		Kind:       editor.AssetGenAnimation,
		Prompt:     "idle bob clip",
	}); err == nil || !strings.Contains(err.Error(), "animation clips") {
		t.Fatalf("static GLB for animation kind err = %v, want no animation clips refusal", err)
	}
	mode = "good-glb"
	glbReq, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "models/hero_bob.glb",
		Generator:  "anim-gen",
		Kind:       editor.AssetGenAnimation,
		Prompt:     "idle bob clip animated",
	})
	if err != nil {
		t.Fatalf("GenerateAsset(animation glb): %v", err)
	}
	if len(glbReq.Candidates) != 1 || !slices.Equal(glbReq.Candidates[0].ModelAnimations, []string{"bob"}) {
		t.Fatalf("glb anim candidate = %+v", glbReq.Candidates[0])
	}
	if err := ed.PickGeneratedCandidate(glbReq.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate(animation glb): %v", err)
	}
	ed.Undo()
	if afterUndo := listAllFiles(t, dir); !slices.Equal(before, afterUndo) {
		t.Fatalf("Undo did not clean up animated GLB files: %v", afterUndo)
	}
}

func TestGenerateAssetTilesKind(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	before := listAllFiles(t, dir)

	badPNG := makeSolidPNG(t, 20, 20, color.RGBA{0x55, 0x66, 0x77, 0xFF})
	goodPNG := makeSolidPNG(t, 64, 64, color.RGBA{0x55, 0x66, 0x77, 0xFF})
	badMode := true

	tr := startCustomGeneratorServer(t, "tile-gen", "generate_tiles", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		raw := goodPNG
		if badMode {
			raw = badPNG
		}
		body, _ := json.Marshal(map[string]any{
			"model":         "tiles-v1",
			"license":       "CC0-1.0",
			"commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 500, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(raw), "tileWidth": 16, "tileHeight": 16, "terrainName": "cave_stone", "terrainMode": "cardinal"},
			},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "tile-gen", Kind: editor.AssetGenTiles}, tr); err != nil {
		t.Fatal(err)
	}

	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "tiles/cave.png",
		Generator:  "tile-gen",
		Prompt:     "cave stone tileset",
	}); err == nil || !strings.Contains(err.Error(), "evenly divisible") {
		t.Fatalf("misaligned tileset err = %v, want divisibility refusal", err)
	}
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("refused tileset wrote files: %v", after)
	}

	badMode = false
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "tiles/cave.png",
		Generator:  "tile-gen",
		Prompt:     "cave stone 16px tileset",
	})
	if err != nil {
		t.Fatalf("GenerateAsset(tiles): %v", err)
	}
	if len(req.Candidates) != 1 || req.Candidates[0].TileCount != 16 || len(req.Candidates[0].ExtraFiles) != 1 {
		t.Fatalf("tiles candidate = %+v", req.Candidates[0])
	}
	if err := ed.PickGeneratedCandidate(req.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate(tiles): %v", err)
	}
	tsData, err := os.ReadFile(filepath.Join(dir, "tiles", "cave.tileset.yaml"))
	if err != nil {
		t.Fatalf("cave.tileset.yaml missing after Pick: %v", err)
	}
	tsDoc, err := tilemap.ParseTileset(tsData)
	if err != nil {
		t.Fatalf("ParseTileset draft: %v", err)
	}
	if tsDoc.TileWidth != 16 || tsDoc.TileHeight != 16 || tsDoc.TileCount != 16 || len(tsDoc.Terrains) != 1 || tsDoc.Terrains[0].Name != "cave_stone" || len(tsDoc.Tiles) != 16 {
		t.Fatalf("tileset draft = %+v", tsDoc)
	}
	srcData, err := os.ReadFile(filepath.Join(dir, "tiles", "cave.png.source.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := importsettings.ParseAssetSource(srcData)
	if err != nil {
		t.Fatal(err)
	}
	if src.Kind != "tiles" || !slices.Equal(src.Files, []string{"tiles/cave.png", "tiles/cave.tileset.yaml"}) {
		t.Fatalf("tiles source sidecar = %+v", src)
	}
	ed.Undo()
	if afterUndo := listAllFiles(t, dir); !slices.Equal(before, afterUndo) {
		t.Fatalf("Undo did not clean up tileset files: %v", afterUndo)
	}
}

func TestPickGeneratedCandidatePersonOnly(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	before := listAllFiles(t, dir)

	tr, _, _ := startFixtureImageGenerator(t, "CC0-1.0", true, nil)
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "pixel-gen", Kind: editor.AssetGenImages}, tr); err != nil {
		t.Fatal(err)
	}
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/hero.png",
		Generator:  "pixel-gen",
		Prompt:     "pixel hero",
		Count:      2,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Agent can recommend, NEVER pick.
	if err := ed.WithAgentActor(func() error {
		return ed.RecommendGeneratedCandidate(req.ID, "A", "Clean silhouette matching the brief")
	}); err != nil {
		t.Fatalf("agent RecommendGeneratedCandidate: %v", err)
	}
	if err := ed.WithAgentActor(func() error {
		return ed.PickGeneratedCandidate(req.ID, "A")
	}); !errors.Is(err, editor.ErrAssetPickPersonOnly) {
		t.Fatalf("agent PickGeneratedCandidate err = %v, want ErrAssetPickPersonOnly", err)
	}
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("agent attempt to pick wrote files: %v", after)
	}
}

func TestEditorSettingsV2GeneratorsAndMigration(t *testing.T) {
	// v1 refuses agent.generators with a migration hint.
	v1Bad := "version: 1\nlanguage: en\nappearance: dark\nagent:\n  generators:\n    - name: mesh-gen\n      kind: models\n"
	if _, err := editor.ParseEditorSettings([]byte(v1Bad)); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Fatalf("v1 settings with generators err = %v, want version 2 migration error", err)
	}

	// Migrate v1 -> v2 cleanly and attach all 6 generator kinds.
	v1 := editor.DefaultEditorSettings()
	v2, err := editor.MigrateEditorSettings(&v1)
	if err != nil {
		t.Fatalf("MigrateEditorSettings: %v", err)
	}
	if v2.Version != editor.SettingsCurrentVersion {
		t.Fatalf("migrated version = %d, want %d", v2.Version, editor.SettingsCurrentVersion)
	}
	v2.Agent = &editor.AgentSettings{
		Generators: []editor.GeneratorServerConfig{
			{Name: "img", Kind: editor.AssetGenImages, Command: "img-mcp"},
			{Name: "snd", Kind: editor.AssetGenSound, Command: "snd-mcp"},
			{Name: "tex", Kind: editor.AssetGenTextures, Command: "tex-mcp"},
			{Name: "mod", Kind: editor.AssetGenModels, Command: "mod-mcp"},
			{Name: "ani", Kind: editor.AssetGenAnimation, Command: "ani-mcp"},
			{Name: "til", Kind: editor.AssetGenTiles, Command: "til-mcp"},
		},
	}
	enc, err := editor.EncodeEditorSettings(v2)
	if err != nil {
		t.Fatalf("EncodeEditorSettings(v2): %v", err)
	}
	if !strings.HasPrefix(string(enc), editor.SettingsSchemaCommentV2+"\n") {
		t.Fatalf("encoded v2 settings missing v2 schema comment:\n%s", enc)
	}
	parsed, err := editor.ParseEditorSettings(enc)
	if err != nil {
		t.Fatalf("ParseEditorSettings(v2): %v", err)
	}
	again, err := editor.EncodeEditorSettings(parsed)
	if err != nil || !bytes.Equal(enc, again) {
		t.Fatalf("v2 settings round-trip mismatch:\ngot:\n%s\nwant:\n%s", again, enc)
	}
}

func TestAssetSourceKindAndFilesRoundTrip(t *testing.T) {
	in := &importsettings.AssetSource{
		Version:   importsettings.AssetSourceCurrentVersion,
		Kind:      "models",
		Files:     []string{"art/hero.glb", "art/hero.material.yaml"},
		Generator: "gen",
		Prompt:    "hero",
		License:   "CC0-1.0",
	}
	b, err := importsettings.EncodeAssetSource(in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := importsettings.ParseAssetSource(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "models" || !slices.Equal(got.Files, in.Files) {
		t.Fatalf("metadata = %+v", got)
	}
	again, err := importsettings.EncodeAssetSource(got)
	if err != nil || !bytes.Equal(b, again) {
		t.Fatalf("source YAML not canonical:\ngot:\n%s\nwant:\n%s", again, b)
	}

	for _, bad := range []*importsettings.AssetSource{
		{Version: 2, Kind: "models", Files: []string{""}, Generator: "gen", Prompt: "hero"},
		{Version: 2, Kind: "models", Files: []string{" art/hero.glb"}, Generator: "gen", Prompt: "hero"},
		{Version: 2, Kind: "two\nlines", Generator: "gen", Prompt: "hero"},
		{Version: 2, Kind: "meshes", Generator: "gen", Prompt: "hero"},
	} {
		if err := importsettings.ValidateAssetSource(bad); err == nil {
			t.Errorf("ValidateAssetSource(%+v) accepted invalid kind or files", bad)
		}
	}
}

func TestAssetGenSecurityAndEdgeCases(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	before := listAllFiles(t, dir)

	img := makeSolidPNG(t, 32, 32, color.RGBA{0x70, 0x80, 0x90, 0xFF})
	imgTr := startCustomGeneratorServer(t, "img-gen", "generate_image", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		body, _ := json.Marshal(map[string]any{
			"model": "img-v1", "license": "CC0-1.0", "commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 1, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(img)},
			},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "img-gen", Kind: editor.AssetGenImages}, imgTr); err != nil {
		t.Fatal(err)
	}

	// 1. Reject traversal, backslash, absolute, and Windows drive-letter targets before touching disk.
	for _, badTarget := range []string{
		`..\escape.png`,
		`art\..\escape.png`,
		`art\sub.png`,
		`../escape.png`,
		`/tmp/escape.png`,
		`C:escape.png`,
		`C:/escape.png`,
	} {
		if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
			TargetPath: badTarget,
			Generator:  "img-gen",
			Prompt:     "test",
		}); err == nil {
			t.Errorf("GenerateAsset(%q) succeeded, want path confinement error", badTarget)
		}
	}
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("rejected target paths wrote files: %v", after)
	}

	// 2. Oversized sprite strip frame count (128x128 with 1x1 frames = 16384 > 1024) refused without OOM or disk writes.
	bigStrip := makeSolidPNG(t, 128, 128, color.RGBA{0x44, 0xAA, 0x66, 0xFF})
	animTr := startCustomGeneratorServer(t, "anim-gen", "generate_animation", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		body, _ := json.Marshal(map[string]any{
			"model": "anim-v1", "license": "CC0-1.0", "commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 2, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(bigStrip), "frameWidth": 1, "frameHeight": 1},
			},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "anim-gen", Kind: editor.AssetGenAnimation}, animTr); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/anim/huge.png",
		Generator:  "anim-gen",
		Prompt:     "too many frames",
	}); err == nil || !strings.Contains(err.Error(), "safety limit") {
		t.Fatalf("oversized sprite strip err = %v, want safety limit refusal", err)
	}
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/anim/walk.json",
		Generator:  "anim-gen",
		Prompt:     "json target collision",
	}); err == nil || !strings.Contains(err.Error(), "atlas .json") {
		t.Fatalf("sprite strip .json target err = %v, want atlas .json refusal", err)
	}

	// 3. Textures target ending in .material.yaml normalizes to .png + valid .material.yaml without clobbering YAML with PNG bytes.
	texTr := startCustomGeneratorServer(t, "tex-gen", "generate_texture", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		body, _ := json.Marshal(map[string]any{
			"model": "pbr-v1", "license": "CC0-1.0", "commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 3, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(img)},
			},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "tex-gen", Kind: editor.AssetGenTextures}, texTr); err != nil {
		t.Fatal(err)
	}
	texReq, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/materials/brick.material.yaml",
		Prompt:     "dungeon brick",
		Count:      1,
	})
	if err != nil {
		t.Fatalf("GenerateAsset(brick.material.yaml): %v", err)
	}
	if texReq.TargetPath != "art/materials/brick.png" {
		t.Fatalf("normalized texture TargetPath = %q, want art/materials/brick.png", texReq.TargetPath)
	}
	if err := ed.PickGeneratedCandidate(texReq.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate(brick): %v", err)
	}
	matBytes, err := os.ReadFile(filepath.Join(dir, "art", "materials", "brick.material.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	mat, err := resource.ParseAs[*resource.Material](matBytes)
	if err != nil || mat.Texture != "art/materials/brick.png" {
		t.Fatalf("parsed material = (%+v, %v), want texture art/materials/brick.png", mat, err)
	}
	ed.Undo()
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("Undo did not clean up normalized material files: %v", after)
	}

	// 4. Tiles target ending in .tileset.yaml normalizes to .png + valid .tileset.yaml.
	tileImg := makeSolidPNG(t, 64, 64, color.RGBA{0x55, 0x66, 0x77, 0xFF})
	tileTr := startCustomGeneratorServer(t, "tile-gen", "generate_tiles", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		body, _ := json.Marshal(map[string]any{
			"model": "tile-v1", "license": "CC0-1.0", "commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 4, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(tileImg), "tileWidth": 16, "tileHeight": 16},
			},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "tile-gen", Kind: editor.AssetGenTiles}, tileTr); err != nil {
		t.Fatal(err)
	}
	tileReq, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "tiles/floor.tileset.yaml",
		Prompt:     "stone floor tiles",
		Count:      1,
	})
	if err != nil {
		t.Fatalf("GenerateAsset(floor.tileset.yaml): %v", err)
	}
	if tileReq.TargetPath != "tiles/floor.png" {
		t.Fatalf("normalized tileset TargetPath = %q, want tiles/floor.png", tileReq.TargetPath)
	}
	if err := ed.PickGeneratedCandidate(tileReq.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate(floor): %v", err)
	}
	tsBytes, err := os.ReadFile(filepath.Join(dir, "tiles", "floor.tileset.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if tsDoc, err := tilemap.ParseTileset(tsBytes); err != nil || tsDoc.Image != "tiles/floor.png" {
		t.Fatalf("parsed tileset = (%+v, %v), want image tiles/floor.png", tsDoc, err)
	}
	ed.Undo()
	if after := listAllFiles(t, dir); !slices.Equal(before, after) {
		t.Fatalf("Undo did not clean up normalized tileset files: %v", after)
	}

	// 5. Multi-byte UTF-8 recommendation reason > 500 runes truncates cleanly without invalid UTF-8.
	longZH := strings.Repeat("推荐", 300) // 600 runes, 1800 bytes
	if err := ed.RecommendGeneratedCandidate(texReq.ID, "A", longZH); err != nil {
		t.Fatalf("RecommendGeneratedCandidate(UTF-8): %v", err)
	}
	var gotReason string
	for _, r := range ed.GeneratedAssetRequests() {
		if r.ID == texReq.ID && len(r.Candidates) > 0 {
			gotReason = r.Candidates[0].RecommendationReason
		}
	}
	if !utf8.ValidString(gotReason) || len([]rune(gotReason)) != 500 {
		t.Fatalf("UTF-8 truncated reason valid=%v runes=%d, want valid and 500 runes", utf8.ValidString(gotReason), len([]rune(gotReason)))
	}

	// 6. Pick overwriting a pre-existing user file restores the exact original bytes on Undo (never deletes user files).
	existingPath := filepath.Join(dir, "art", "existing.png")
	if err := os.MkdirAll(filepath.Dir(existingPath), 0o755); err != nil {
		t.Fatal(err)
	}
	origBytes := []byte("ORIGINAL_USER_ART_BYTES")
	if err := os.WriteFile(existingPath, origBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	ovReq, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/existing.png",
		Generator:  "img-gen",
		Prompt:     "replacement art",
		Count:      1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.PickGeneratedCandidate(ovReq.ID, "A"); err != nil {
		t.Fatal(err)
	}
	ed.Undo()
	restored, err := os.ReadFile(existingPath)
	if err != nil || !bytes.Equal(restored, origBytes) {
		t.Fatalf("Undo after overwrite = (%q, %v), want original bytes %q", restored, err, origBytes)
	}
	if _, err := os.Stat(existingPath + ".source.yaml"); !os.IsNotExist(err) {
		t.Fatalf("Undo left new .source.yaml sidecar behind: %v", err)
	}

	// 7. ApplySettings with nil Agent clears configured generators.
	if err := ed.SetGeneratorServerConfigs([]editor.GeneratorServerConfig{{Name: "saved-gen", Kind: editor.AssetGenModels}}); err != nil {
		t.Fatal(err)
	}
	if err := ed.ApplySettings(editor.DefaultEditorSettings()); err != nil {
		t.Fatal(err)
	}
	for _, srv := range ed.AssetGenerators() {
		if srv.Config.Name == "saved-gen" {
			t.Fatalf("ApplySettings(DefaultEditorSettings) left stale configured generator %q", srv.Config.Name)
		}
	}
}

func TestGenerateAssetTexturesRecoveredAndRepicked(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	albedo := makeSolidPNG(t, 16, 16, color.RGBA{0x70, 0x7A, 0x88, 0xFF})
	normal := makeSolidPNG(t, 16, 16, color.RGBA{0x80, 0x80, 0xFF, 0xFF})
	calls := 0
	tr := startCustomGeneratorServer(t, "tex-gen", "generate_texture", func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		calls++
		cand := map[string]any{"mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(albedo), "license": "CC0-1.0", "commercialUse": true}
		// The first prompt returns a normal map; the second returns none.
		if calls == 1 {
			cand["normalMap"] = base64.StdEncoding.EncodeToString(normal)
		}
		body, _ := json.Marshal(map[string]any{"model": "pbr-v1", "candidates": []any{cand}})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "tex-gen", Kind: editor.AssetGenTextures}, tr); err != nil {
		t.Fatal(err)
	}
	params := editor.GenerateAssetParams{TargetPath: "art/stone.png", Generator: "tex-gen", Prompt: "mossy stone", Count: 1}
	if _, err := ed.GenerateAsset(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	// The same request again is served from the persisted job: the secondary files must come back with it.
	req, err := ed.GenerateAsset(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("generator called %d times, want the second request served from the job record", calls)
	}
	if len(req.Candidates) != 1 || len(req.Candidates[0].ExtraFiles) != 2 {
		t.Fatalf("recovered candidate has %d secondary files, want normal map and material", len(req.Candidates[0].ExtraFiles))
	}
	if err := ed.PickGeneratedCandidate(req.ID, "A"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"art/stone.png", "art/stone_normal.png", "art/stone.material.yaml", "art/stone.png.source.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("recovered pick did not write %s: %v", rel, err)
		}
	}

	// A new request for the same target without a normal map replaces the earlier pick and removes the map it no longer covers.
	params.Prompt = "smooth stone"
	req2, err := ed.GenerateAsset(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.PickGeneratedCandidate(req2.ID, "A"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "art", "stone_normal.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale normal map left after re-pick: %v", err)
	}
	srcBytes, err := os.ReadFile(filepath.Join(dir, "art", "stone.png.source.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	src, err := importsettings.ParseAssetSource(srcBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(src.Files, []string{"art/stone.material.yaml", "art/stone.png"}) && !slices.Equal(src.Files, []string{"art/stone.png", "art/stone.material.yaml"}) {
		t.Fatalf("re-picked sidecar files = %v", src.Files)
	}
	// Undo of the re-pick brings the earlier normal map back.
	ed.Undo()
	if _, err := os.Stat(filepath.Join(dir, "art", "stone_normal.png")); err != nil {
		t.Fatalf("Undo did not restore the earlier normal map: %v", err)
	}
}

func TestSetGeneratorServerConfigsRejectsInvalidWithoutChangingSettings(t *testing.T) {
	ed, _ := newAssetGenTestProject(t)
	ed.SettingsPath = filepath.Join(t.TempDir(), "editor.yaml")
	good := []editor.GeneratorServerConfig{{Name: "pixel-gen", Kind: editor.AssetGenImages, Command: "pixel-mcp"}}
	if err := ed.SetGeneratorServerConfigs(good); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]editor.GeneratorServerConfig{
		"space in name":      {Name: "pixel gen", Kind: editor.AssetGenImages},
		"control in command": {Name: "pixel-gen", Kind: editor.AssetGenImages, Command: "pixel\x01mcp"},
		"NUL in args":        {Name: "pixel-gen", Kind: editor.AssetGenImages, Args: []string{"a\x00b"}},
	} {
		if err := ed.SetGeneratorServerConfigs([]editor.GeneratorServerConfig{bad}); err == nil {
			t.Errorf("%s accepted", name)
		}
		if got := ed.Settings().Agent.Generators; len(got) != 1 || got[0].Name != "pixel-gen" || got[0].Command != "pixel-mcp" {
			t.Fatalf("%s changed settings to %+v", name, got)
		}
	}
	// A rejected list must not block later saves.
	if err := ed.SetGeneratorServerConfigs(nil); err != nil {
		t.Fatalf("save after rejected list: %v", err)
	}
}
