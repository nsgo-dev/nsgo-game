package editor_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"strings"
	"sync"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

// recordedMappedCall is one raw argument map a mapped-schema generator
// received, kept exactly as the wire carried it.
type recordedMappedCall struct {
	args map[string]any
}

// startFixtureMappedGenerator runs an image generator whose tool schema spells
// its arguments in snake_case with an enum aspect ratio and a nested size
// object, so the canonical vocabulary maps onto real provider shapes.
func startFixtureMappedGenerator(t *testing.T, license string) (sdkmcp.Transport, *[]recordedMappedCall, *sync.Mutex) {
	t.Helper()
	img := makePixelSpritePNG(t, 16, 12, []color.RGBA{{90, 160, 220, 255}, {40, 60, 110, 255}, {230, 240, 250, 255}, {12, 14, 30, 255}})

	var calls []recordedMappedCall
	var mu sync.Mutex
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fal-gen", Version: "1.0.0"}, nil)
	srv.AddTool(&sdkmcp.Tool{
		Name: "generate_image",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"target": {"type": "string"},
				"prompt": {"type": "string"},
				"negative_prompt": {"type": "string"},
				"num_images": {"type": "integer", "minimum": 1, "maximum": 8},
				"seed": {"type": "integer"},
				"references": {"type": "array", "items": {"type": "string"}},
				"aspect_ratio": {"type": "string", "enum": ["1:1", "16:9", "9:16"]},
				"transparent": {"type": "boolean"}
			},
			"required": ["prompt", "target"]
		}`),
	}, func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		raw := map[string]any{}
		if req.Params != nil && len(req.Params.Arguments) > 0 {
			_ = json.Unmarshal(req.Params.Arguments, &raw)
		}
		mu.Lock()
		calls = append(calls, recordedMappedCall{args: raw})
		mu.Unlock()
		body, _ := json.Marshal(map[string]any{
			"model":         "fal-v1",
			"license":       license,
			"commercialUse": true,
			"candidates": []map[string]any{
				{"seed": 9001, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(img)},
				{"seed": 9002, "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(img)},
			},
		})
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(body)}}}, nil
	})

	clientT, serverT := sdkmcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Run(ctx, serverT)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return clientT, &calls, &mu
}

// Acceptance: a valid canonical request reaches a snake_case server under its
// wire names, an out-of-range or wrong-enum value is refused before any call,
// and a server using the private argument set still works unchanged.
func TestGenerateAssetValidatesAgainstToolSchema(t *testing.T) {
	ed, _ := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()

	transport, calls, mu := startFixtureMappedGenerator(t, "fal-commercial-1.0")
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{
		Name: "fal-gen",
		Kind: editor.AssetGenImages,
	}, transport); err != nil {
		t.Fatalf("ConnectAssetGenerator: %v", err)
	}

	// A valid canonical request: the enum aspect ratio and the negative
	// prompt travel under the server's snake_case wire names, count under
	// num_images, and the private target still reaches the declared
	// property.
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "fal-gen",
		Prompt:     "ice slime, 16 px pixel art",
		Count:      2,
		ExtraParams: map[string]any{
			"aspectRatio":    "16:9",
			"negativePrompt": "mud, dirt",
		},
	})
	if err != nil {
		t.Fatalf("GenerateAsset: %v", err)
	}
	if len(req.Candidates) != 2 {
		t.Fatalf("got %d candidates, want 2", len(req.Candidates))
	}
	mu.Lock()
	if len(*calls) != 1 {
		t.Fatalf("the generator received %d calls, want 1", len(*calls))
	}
	args := (*calls)[0].args
	mu.Unlock()
	if _, ok := args["num_images"]; !ok {
		t.Errorf("count did not travel under num_images: %v", args)
	}
	if args["aspect_ratio"] != "16:9" {
		t.Errorf("aspect ratio = %v, want 16:9 under aspect_ratio", args["aspect_ratio"])
	}
	if args["negative_prompt"] != "mud, dirt" {
		t.Errorf("negative prompt = %v, want it under negative_prompt", args["negative_prompt"])
	}
	// The mapped tool receives the brief-anchored composition under its prompt property, as a legacy server does.
	if want := editor.ComposeAssetPrompt("ice slime, 16 px pixel art", ed.AssetStyleBrief(), editor.AssetGenImages); args["prompt"] != want || req.ComposedPrompt != want {
		t.Errorf("prompt = %v, composed = %q, want %q", args["prompt"], req.ComposedPrompt, want)
	}
	if args["target"] != "art/characters/slime_frost.png" {
		t.Errorf("target = %v, want the declared private property", args["target"])
	}
	if _, arrives := args["seed"]; arrives {
		t.Errorf("seed arrived although the request set none: %v", args)
	}

	// An enum value the schema does not offer is refused before any paid
	// call, naming the canonical key.
	before := len(*calls)
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "fal-gen",
		Prompt:     "ice slime",
		ExtraParams: map[string]any{
			"aspectRatio": "21:9",
		},
	}); err == nil || !strings.Contains(err.Error(), "aspectRatio") || !strings.Contains(err.Error(), "21:9") {
		t.Errorf("GenerateAsset with an off-enum ratio = %v, want an aspectRatio refusal", err)
	}
	// An undeclared canonical key is refused too.
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "fal-gen",
		Prompt:     "ice slime",
		ExtraParams: map[string]any{
			"faceLimit": 4,
		},
	}); err == nil || !strings.Contains(err.Error(), "faceLimit") {
		t.Errorf("GenerateAsset with an undeclared key = %v, want a faceLimit refusal", err)
	}
	mu.Lock()
	if len(*calls) != before {
		t.Fatalf("the generator received %d calls after refusals, want %d: a refused value must not reach the server", len(*calls), before)
	}
	mu.Unlock()
}

// Acceptance: a tool whose schema names none of the canonical vocabulary keeps
// the private argument set, unvalidated and unchanged.
func TestGenerateAssetLegacyServerKeepsPrivateArguments(t *testing.T) {
	ed, _ := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()

	transport, _, _ := startFixtureImageGenerator(t, "pixellab-commercial-1.2", true, nil)
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{
		Name: "pixel-gen",
		Kind: editor.AssetGenImages,
	}, transport); err != nil {
		t.Fatalf("ConnectAssetGenerator: %v", err)
	}
	// The empty schema maps nothing, so an ExtraParams entry is refused
	// rather than silently dropped.
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "pixel-gen",
		Prompt:     "ice slime",
		ExtraParams: map[string]any{
			"aspectRatio": "16:9",
		},
	}); err == nil || !strings.Contains(err.Error(), "ExtraParams") {
		t.Errorf("GenerateAsset ExtraParams on a legacy server = %v, want a refusal", err)
	}
	// The plain request still generates, private arguments intact.
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "pixel-gen",
		Prompt:     "ice slime",
	})
	if err != nil {
		t.Fatalf("GenerateAsset on a legacy server: %v", err)
	}
	if len(req.Candidates) == 0 {
		t.Fatal("a legacy server produced no candidates")
	}
}

// Acceptance: Generated Assets shows a control only for parameters the schema
// declares.
func TestAssetGeneratorParameterControls(t *testing.T) {
	ed, _ := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()

	transport, _, _ := startFixtureMappedGenerator(t, "fal-commercial-1.0")
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{
		Name: "fal-gen",
		Kind: editor.AssetGenImages,
	}, transport); err != nil {
		t.Fatalf("ConnectAssetGenerator: %v", err)
	}
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "fal-gen",
		Prompt:     "ice slime",
	}); err != nil {
		t.Fatalf("GenerateAsset: %v", err)
	}
	ed.SetAssetGeneratorOpen(true)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// The schema declares aspectRatio (enum), background (the transparent
	// boolean flag) and negativePrompt; a control exists for each.
	for _, id := range []string{"asset-gen-param-aspectRatio", "asset-gen-param-background", "asset-gen-param-negativePrompt"} {
		if !app.Exists("id:" + id) {
			t.Errorf("no control rendered for the declared parameter behind %s", id)
		}
	}
	// The schema declares no loop or duration, so no control exists for
	// either.
	for _, id := range []string{"asset-gen-param-loop", "asset-gen-param-duration"} {
		if app.Exists("id:" + id) {
			t.Errorf("a control rendered for %s, which the schema does not declare", id)
		}
	}
	app.Screenshot("asset-gen-parameters")
}

// Acceptance: the values chosen for a generator travel as ExtraParams on the
// request's regenerate call, and a value the request itself sets wins.
func TestGenerateAssetAppliesStoredParameterValues(t *testing.T) {
	ed, _ := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()

	transport, calls, mu := startFixtureMappedGenerator(t, "fal-commercial-1.0")
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{
		Name: "fal-gen",
		Kind: editor.AssetGenImages,
	}, transport); err != nil {
		t.Fatalf("ConnectAssetGenerator: %v", err)
	}
	req, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "fal-gen",
		Prompt:     "ice slime",
	})
	if err != nil {
		t.Fatalf("GenerateAsset: %v", err)
	}
	ed.SetAssetGenParamValue("fal-gen", "aspectRatio", "9:16")
	ed.SetAssetGenParamValue("fal-gen", "negativePrompt", "mud, dirt")
	ed.SetAssetGenParamValue("fal-gen", "background", true)
	if v := ed.AssetGenParamValue("fal-gen", "aspectRatio"); v != "9:16" {
		t.Fatalf("AssetGenParamValue(aspectRatio) = %v, want 9:16", v)
	}
	// Regenerate carries the stored values as extra parameters.
	if _, err := ed.RegenerateAsset(context.Background(), req.ID); err != nil {
		t.Fatalf("RegenerateAsset: %v", err)
	}
	mu.Lock()
	if len(*calls) != 2 {
		t.Fatalf("the generator received %d calls, want 2", len(*calls))
	}
	args := (*calls)[1].args
	mu.Unlock()
	if args["aspect_ratio"] != "9:16" {
		t.Errorf("aspect ratio = %v, want the stored 9:16", args["aspect_ratio"])
	}
	if args["negative_prompt"] != "mud, dirt" {
		t.Errorf("negative prompt = %v, want the stored mud, dirt", args["negative_prompt"])
	}
	if args["transparent"] != true {
		t.Errorf("background = %v, want the stored true under transparent", args["transparent"])
	}

	// Clearing a stored value stops sending it.
	ed.SetAssetGenParamValue("fal-gen", "background", nil)
	ed.SetAssetGenParamValue("fal-gen", "aspectRatio", nil)
	ed.SetAssetGenParamValue("fal-gen", "negativePrompt", nil)
	if _, err := ed.RegenerateAsset(context.Background(), req.ID); err != nil {
		t.Fatalf("RegenerateAsset: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*calls) != 3 {
		t.Fatalf("the generator received %d calls, want 3", len(*calls))
	}
	args = (*calls)[2].args
	for _, wire := range []string{"aspect_ratio", "negative_prompt", "transparent"} {
		if _, arrives := args[wire]; arrives {
			t.Errorf("%s arrived after its value was cleared: %v", wire, args)
		}
	}
}

// Acceptance: the generator entry's params override renames a wire key the
// alias table does not cover.
func TestGenerateAssetParamsOverrideNamesWireKey(t *testing.T) {
	ed, _ := newAssetGenTestProject(t)
	defer ed.DisconnectAllAssetGenerators()

	transport, calls, mu := startFixtureMappedGenerator(t, "fal-commercial-1.0")
	if err := ed.ConnectAssetGenerator(context.Background(), editor.GeneratorServerConfig{
		Name: "fal-gen",
		Kind: editor.AssetGenImages,
		// The alias table already resolves aspect_ratio; route background
		// onto the server's transparent flag through the override.
		Params: map[string]string{"background": "transparent"},
	}, transport); err != nil {
		t.Fatalf("ConnectAssetGenerator: %v", err)
	}
	if _, err := ed.GenerateAsset(context.Background(), editor.GenerateAssetParams{
		TargetPath: "art/characters/slime_frost.png",
		Generator:  "fal-gen",
		Prompt:     "ice slime",
		ExtraParams: map[string]any{
			"background": true,
		},
	}); err != nil {
		t.Fatalf("GenerateAsset: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*calls) != 1 {
		t.Fatalf("the generator received %d calls, want 1", len(*calls))
	}
	if (*calls)[0].args["transparent"] != true {
		t.Errorf("background = %v, want true under transparent", (*calls)[0].args["transparent"])
	}
}
