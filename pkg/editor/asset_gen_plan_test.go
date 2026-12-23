package editor_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const assetGenPlanYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/assets-plan.v1.json
version: 1
batches:
  # Floor 3 monsters.
  - id: floor3
    approval: ana
    assets:
      - id: frost-slime
        kind: image
        target: art/characters/slime_frost.png
        priority: high # focal enemy
        status: placeholder # the green slime stands in
        generator: editor pixel-gen
      - id: frost-bat
        kind: image
        target: art/characters/bat_frost.png
        priority: low
`

func writeAssetGenPlan(t *testing.T, dir, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, project.AssetsPlanFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readAssetGenPlan(t *testing.T, dir string) (string, *project.AssetsPlan) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, project.AssetsPlanFileName))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := project.ParseAssetsPlan(data)
	if err != nil {
		t.Fatalf("plan does not parse: %v\n%s", err, data)
	}
	return string(data), plan
}

func generateFrostSlime(t *testing.T, ed *editor.Editor) *editor.AssetGenerationRequest {
	t.Helper()
	imgT, _, _ := startFixtureImageGenerator(t, "CC0-1.0", true, nil)
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "pixel-gen", Kind: editor.AssetGenImages}, imgT); err != nil {
		t.Fatal(err)
	}
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "pixel-gen",
		Prompt:     "frost slime",
		Count:      2,
	})
	if err != nil {
		t.Fatalf("GenerateAsset: %v", err)
	}
	return req
}

func TestAssetGeneratorPickMarksPlanItemPickedInOneUndoStep(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	writeAssetGenPlan(t, dir, assetGenPlanYAML)

	req := generateFrostSlime(t, ed)
	if got, _ := readAssetGenPlan(t, dir); got != assetGenPlanYAML {
		t.Fatalf("GenerateAsset changed the plan:\n%s", got)
	}
	if err := ed.PickGeneratedCandidate(req.ID, "B"); err != nil {
		t.Fatalf("PickGeneratedCandidate: %v", err)
	}
	text, plan := readAssetGenPlan(t, dir)
	if got := plan.Batches[0].Assets[0].Status; got != "picked" {
		t.Fatalf("frost-slime status = %q, want picked\n%s", got, text)
	}
	if got := plan.Batches[0].Assets[1].Status; got != "" {
		t.Fatalf("frost-bat status = %q, want unchanged", got)
	}
	for _, c := range []string{"# yaml-language-server", "# Floor 3 monsters.", "# focal enemy", "# the green slime stands in"} {
		if !strings.Contains(text, c) {
			t.Fatalf("pick dropped comment %q:\n%s", c, text)
		}
	}

	ed.Undo()
	if got, _ := readAssetGenPlan(t, dir); got != assetGenPlanYAML {
		t.Fatalf("Undo did not restore the plan:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "art/characters/slime_frost.png")); !os.IsNotExist(err) {
		t.Fatalf("Undo kept the picked image: %v", err)
	}
	ed.Redo()
	if _, plan := readAssetGenPlan(t, dir); plan.Batches[0].Assets[0].Status != "picked" {
		t.Fatal("Redo did not mark frost-slime picked again")
	}
}

func TestAssetGeneratorUndoPickKeepsLaterPlanEdits(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	writeAssetGenPlan(t, dir, assetGenPlanYAML)

	req := generateFrostSlime(t, ed)
	if err := ed.PickGeneratedCandidate(req.ID, "B"); err != nil {
		t.Fatalf("PickGeneratedCandidate: %v", err)
	}
	// Another tool records an attempt on a different item after the pick, and an unrelated edit buries the pick in History.
	data, err := os.ReadFile(filepath.Join(dir, project.AssetsPlanFileName))
	if err != nil {
		t.Fatal(err)
	}
	data, err = project.UpdateAssetsPlanItem(data, "frost-bat", func(it *project.AssetsPlanItem) { it.Status = "generating" })
	if err != nil {
		t.Fatal(err)
	}
	writeAssetGenPlan(t, dir, string(data))
	if _, err := ed.PlaceObject("main", sceneformat.ObjectDoc{ID: "after_pick", Name: "after_pick"}); err != nil {
		t.Fatalf("PlaceObject: %v", err)
	}

	if err := ed.UndoPickedCandidate(req.ID, "B"); err != nil {
		t.Fatalf("UndoPickedCandidate: %v", err)
	}
	text, plan := readAssetGenPlan(t, dir)
	if got := plan.Batches[0].Assets[0].Status; got != "placeholder" {
		t.Fatalf("frost-slime status = %q after undoing the pick, want placeholder\n%s", got, text)
	}
	if got := plan.Batches[0].Assets[1].Status; got != "generating" {
		t.Fatalf("undoing the pick reverted frost-bat's later status to %q\n%s", got, text)
	}
	if !strings.Contains(text, "# the green slime stands in") {
		t.Fatalf("undoing the pick dropped a comment:\n%s", text)
	}
}

func TestAssetGeneratorRefusesUnapprovedPlanBatch(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	pending := strings.Replace(assetGenPlanYAML, "    approval: ana\n", "    approval: ana\n    approvalState: pending\n", 1)
	writeAssetGenPlan(t, dir, pending)

	imgT, calls, mu := startFixtureImageGenerator(t, "CC0-1.0", true, nil)
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "pixel-gen", Kind: editor.AssetGenImages}, imgT); err != nil {
		t.Fatal(err)
	}
	params := editor.GenerateAssetParams{TargetPath: "art/characters/slime_frost.png", Generator: "pixel-gen", Prompt: "frost slime", Count: 2}
	if _, err := ed.GenerateAsset(context.Background(), params); err == nil || !strings.Contains(err.Error(), `batch "floor3", whose approval is pending`) {
		t.Fatalf("GenerateAsset for a pending batch: err = %v", err)
	}
	mu.Lock()
	n := len(*calls)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("the generator was called %d times for a pending batch", n)
	}

	// A target the plan does not list is not restricted.
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{TargetPath: "art/characters/slime_extra.png", Generator: "pixel-gen", Prompt: "extra slime", Count: 2}); err != nil {
		t.Fatalf("GenerateAsset for an unplanned target: %v", err)
	}

	writeAssetGenPlan(t, dir, strings.Replace(pending, "approvalState: pending", "approvalState: approved", 1))
	if _, err := ed.GenerateAsset(context.Background(), params); err != nil {
		t.Fatalf("GenerateAsset for an approved batch: %v", err)
	}
}

func TestAssetGeneratorRefusesInvalidPlan(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	writeAssetGenPlan(t, dir, strings.Replace(assetGenPlanYAML, "generator: editor pixel-gen", "generator: pixel-gen", 1))

	imgT, _, _ := startFixtureImageGenerator(t, "CC0-1.0", true, nil)
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "pixel-gen", Kind: editor.AssetGenImages}, imgT); err != nil {
		t.Fatal(err)
	}
	_, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{TargetPath: "art/characters/slime_frost.png", Generator: "pixel-gen", Prompt: "frost slime", Count: 2})
	if err == nil || !strings.Contains(err.Error(), project.AssetsPlanFileName) {
		t.Fatalf("GenerateAsset with an invalid plan: err = %v", err)
	}
}

func TestAssetGeneratorPlanMatchesNormalizedTextureTarget(t *testing.T) {
	ed, dir := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()
	const plan = `version: 1
batches:
  - id: walls
    approval: ana
    approvalState: pending
    assets:
      - id: brick
        kind: texture
        target: art/materials/brick.material.yaml
        priority: normal
        generator: editor tex-gen
`
	writeAssetGenPlan(t, dir, plan)

	img := makeSolidPNG(t, 32, 32, color.RGBA{0x70, 0x80, 0x90, 0xFF})
	texTr := startCustomGeneratorServer(t, "tex-gen", "generate_texture", func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		body, _ := json.Marshal(map[string]any{
			"model": "pbr-v1", "license": "CC0-1.0", "commercialUse": true,
			"candidates": []map[string]any{{"seed": 3, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(img)}},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{Name: "tex-gen", Kind: editor.AssetGenTextures}, texTr); err != nil {
		t.Fatal(err)
	}
	params := editor.GenerateAssetParams{TargetPath: "art/materials/brick.material.yaml", Generator: "tex-gen", Prompt: "dungeon brick", Count: 1}
	// The request normalizes to brick.png, but the pending batch plans the material file it also writes.
	if _, err := ed.GenerateAsset(context.Background(), params); err == nil || !strings.Contains(err.Error(), `batch "walls", whose approval is pending`) {
		t.Fatalf("GenerateAsset for a pending material target: err = %v", err)
	}

	writeAssetGenPlan(t, dir, strings.Replace(plan, "approvalState: pending", "approvalState: approved", 1))
	req, err := ed.GenerateAsset(context.Background(), params)
	if err != nil {
		t.Fatalf("GenerateAsset for an approved batch: %v", err)
	}
	if err := ed.PickGeneratedCandidate(req.ID, "A"); err != nil {
		t.Fatalf("PickGeneratedCandidate: %v", err)
	}
	if _, got := readAssetGenPlan(t, dir); got.Batches[0].Assets[0].Status != "picked" {
		t.Fatalf("brick status = %q after picking its texture, want picked", got.Batches[0].Assets[0].Status)
	}
}
