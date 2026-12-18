package editormcp_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

func encodeSolidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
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

func encodeMinimalGLB(t *testing.T) []byte {
	t.Helper()
	var bin bytes.Buffer
	for _, f := range []float32{-0.5, 0, -0.5, 0.5, 0, -0.5, 0, 1, 0.5} {
		_ = binary.Write(&bin, binary.LittleEndian, f)
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []map[string]any{{"nodes": []int{0}}},
		"nodes":       []map[string]any{{"name": "Crate", "mesh": 0}},
		"meshes":      []map[string]any{{"name": "CrateMesh", "primitives": []map[string]any{{"attributes": map[string]int{"POSITION": 0}, "mode": 4}}}},
		"buffers":     []map[string]any{{"byteLength": bin.Len()}},
		"bufferViews": []map[string]any{{"buffer": 0, "byteOffset": 0, "byteLength": bin.Len(), "target": 34962}},
		"accessors": []map[string]any{{
			"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3",
			"min": []float32{-0.5, 0, -0.5}, "max": []float32{0.5, 1, 0.5},
		}},
	}
	jsonChunk, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	binChunk := bin.Bytes()
	totalLen := 12 + 8 + len(jsonChunk) + 8 + len(binChunk)
	var out bytes.Buffer
	out.WriteString("glTF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jsonChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A))
	out.Write(jsonChunk)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(binChunk)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942))
	out.Write(binChunk)
	return out.Bytes()
}

func startFakeMCPGen(t *testing.T, name, toolName string, reply func() map[string]any) sdkmcp.Transport {
	t.Helper()
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{Name: name, Version: "1.0.0"}, nil)
	srv.AddTool(&sdkmcp.Tool{Name: toolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		body, _ := json.Marshal(reply())
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	ct, st := sdkmcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = srv.Run(ctx, st) }()
	return ct
}

func snapshotDirFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func TestAssetGenerateToolsPrivacyRecommendAndNoPick(t *testing.T) {
	f := openFixture(t)
	defer f.ed.DisconnectAllAssetGenerators()
	before := snapshotDirFiles(t, f.dir)

	imgA := encodeSolidPNG(t, 16, 16, color.RGBA{0x7C, 0xC4, 0xE8, 0xFF})
	imgB := encodeSolidPNG(t, 16, 16, color.RGBA{0x5F, 0xBF, 0x7A, 0xFF})
	imgTr := startFakeMCPGen(t, "pixel-gen", "generate_image", func() map[string]any {
		return map[string]any{
			"model":         "pixflux-1",
			"license":       "CC0-1.0",
			"commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 1001, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(imgA)},
				{"seed": 1002, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(imgB)},
			},
		}
	})
	if err := f.ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "pixel-gen", Kind: editor.AssetGenImages}, imgTr); err != nil {
		t.Fatal(err)
	}

	glb := encodeMinimalGLB(t)
	modTr := startFakeMCPGen(t, "mesh-gen", "generate_model", func() map[string]any {
		return map[string]any{
			"model":         "mesh-v1",
			"license":       "CC0-1.0",
			"commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 2001, "mimeType": "model/gltf-binary", "data": base64.StdEncoding.EncodeToString(glb)},
			},
		}
	})
	if err := f.ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "mesh-gen", Kind: editor.AssetGenModels}, modTr); err != nil {
		t.Fatal(err)
	}

	s := editormcp.New(f.ed, editormcp.Options{OnPermissionAsk: allowAsk})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// 1. Verify NO pick tool is registered on the MCP server.
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tool.Name, "pick") {
			t.Fatalf("MCP server exposes pick-like tool %q; picking must stay strictly person-only", tool.Name)
		}
	}

	// 2. Art and audio privacy switch is OFF by default -> asset_generate / asset_candidates / asset_vary / asset_recommend must be refused.
	refused := call(t, cs, editormcp.ToolAssetGenerate, map[string]any{
		"target": "art/slime.png",
		"prompt": "frost slime",
		"kind":   "images",
		"count":  2,
	})
	if !refused.IsError || !strings.Contains(text(refused), "Art and audio files") {
		t.Fatalf("asset_generate with art/audio privacy off = (isErr=%v, %q), want privacy refusal", refused.IsError, text(refused))
	}
	if refusedList := call(t, cs, editormcp.ToolAssetCandidates, map[string]any{}); !refusedList.IsError || !strings.Contains(text(refusedList), "Art and audio files") {
		t.Fatalf("asset_candidates with art/audio privacy off = (isErr=%v, %q), want privacy refusal", refusedList.IsError, text(refusedList))
	}
	if refusedVary := call(t, cs, editormcp.ToolAssetVary, map[string]any{"requestId": "req-1", "candidateId": "A"}); !refusedVary.IsError || !strings.Contains(text(refusedVary), "Art and audio files") {
		t.Fatalf("asset_vary with art/audio privacy off = (isErr=%v, %q), want privacy refusal", refusedVary.IsError, text(refusedVary))
	}
	if refusedRec := call(t, cs, editormcp.ToolAssetRecommend, map[string]any{"requestId": "req-1", "candidateId": "A", "reason": "best"}); !refusedRec.IsError || !strings.Contains(text(refusedRec), "Art and audio files") {
		t.Fatalf("asset_recommend with art/audio privacy off = (isErr=%v, %q), want privacy refusal", refusedRec.IsError, text(refusedRec))
	}

	// 3. Turn ON Art and audio privacy (and turn OFF Viewport images to prove art thumbnails follow ArtAndAudio, not ViewportImages).
	if err := f.ed.SetAgentPrivacy(editor.PrivacyArtAndAudio, true); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.SetAgentPrivacy(editor.PrivacyViewportImages, false); err != nil {
		t.Fatal(err)
	}

	// 4. Generate 3D model candidates via asset_generate -> returns candidate IDs, checks, and PNG thumbnail.
	genRes := call(t, cs, editormcp.ToolAssetGenerate, map[string]any{
		"target": "models/crate.glb",
		"prompt": "wooden crate",
		"kind":   "models",
		"count":  1,
	})
	mustOK(t, genRes)
	var genOut struct {
		RequestID        string   `json:"requestId"`
		Kind             string   `json:"kind"`
		Target           string   `json:"target"`
		Candidates       []string `json:"candidates"`
		CandidateDetails []struct {
			ID        string `json:"id"`
			Triangles int    `json:"triangles"`
			Checks    []struct {
				Pass  bool   `json:"pass"`
				Title string `json:"title"`
			} `json:"checks"`
		} `json:"candidateDetails"`
		Note string `json:"note"`
	}
	structured(t, genRes, &genOut)
	if genOut.RequestID == "" || genOut.Kind != "models" || len(genOut.Candidates) != 1 || len(genOut.CandidateDetails) != 1 || genOut.CandidateDetails[0].Triangles != 1 || len(genOut.CandidateDetails[0].Checks) == 0 {
		t.Fatalf("asset_generate(models) structured = %+v", genOut)
	}
	thumb := pngOf(t, genRes)
	if thumb.Bounds().Dx() == 0 || thumb.Bounds().Dy() == 0 {
		t.Fatalf("asset_generate(models) returned empty thumbnail")
	}

	// 5. Recommend candidate A with a reason via asset_recommend.
	recRes := call(t, cs, editormcp.ToolAssetRecommend, map[string]any{
		"requestId":   genOut.RequestID,
		"candidateId": "A",
		"reason":      "Fits triangle and bounds budgets with clean silhouette",
	})
	mustOK(t, recRes)

	// 6. List candidates via asset_candidates -> shows recommendation metadata and checks.
	listRes := call(t, cs, editormcp.ToolAssetCandidates, map[string]any{"requestId": genOut.RequestID})
	mustOK(t, listRes)
	var listOut []struct {
		ID               string `json:"id"`
		Kind             string `json:"kind"`
		CandidateDetails []struct {
			ID                   string `json:"id"`
			Recommended          bool   `json:"recommended"`
			RecommendationReason string `json:"recommendationReason"`
		} `json:"candidateDetails"`
	}
	structured(t, listRes, &listOut)
	if len(listOut) != 1 || len(listOut[0].CandidateDetails) != 1 || !listOut[0].CandidateDetails[0].Recommended || !strings.Contains(listOut[0].CandidateDetails[0].RecommendationReason, "clean silhouette") {
		t.Fatalf("asset_candidates = %+v, want recommended candidate A with reason", listOut)
	}

	// 7. Vary candidate A via asset_vary -> returns new variations and thumbnail.
	varyRes := call(t, cs, editormcp.ToolAssetVary, map[string]any{
		"requestId":   genOut.RequestID,
		"candidateId": "A",
	})
	mustOK(t, varyRes)
	if varyThumb := pngOf(t, varyRes); varyThumb.Bounds().Dx() == 0 {
		t.Fatal("asset_vary returned empty thumbnail")
	}

	// 8. Verify ZERO authored project files were written by any agent MCP tool (Pick remains person-only).
	if after := snapshotDirFiles(t, f.dir); !slices.Equal(before, after) {
		t.Fatalf("agent asset generation tools wrote project files without person Pick: before=%v after=%v", before, after)
	}
}
