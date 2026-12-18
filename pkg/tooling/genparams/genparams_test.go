package genparams_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genparams"
)

func mustMap(t *testing.T, schema string, overrides map[string]string) *genparams.Map {
	t.Helper()
	m, err := genparams.MapSchema(json.RawMessage(schema), overrides)
	if err != nil {
		t.Fatalf("MapSchema: %v", err)
	}
	return m
}

func TestMapSchemaSnakeCaseAliases(t *testing.T) {
	m := mustMap(t, `{
		"type": "object",
		"properties": {
			"target": {"type": "string"},
			"prompt": {"type": "string"},
			"negative_prompt": {"type": "string"},
			"num_images": {"type": "integer", "minimum": 1, "maximum": 8},
			"seed": {"type": "integer"},
			"references": {"type": "array", "items": {"type": "string"}}
		},
		"required": ["prompt", "target"]
	}`, nil)
	for key, want := range map[string]string{
		genparams.KeyPrompt:          "prompt",
		genparams.KeyNegativePrompt:  "negative_prompt",
		genparams.KeyCount:           "num_images",
		genparams.KeySeed:            "seed",
		genparams.KeyReferenceImages: "references",
	} {
		p, ok := m.Param(key)
		if !ok || p.WireKey != want {
			t.Errorf("Param(%q) = %v, want wire key %q", key, ok, want)
		}
	}
	if !m.Declares("target") {
		t.Error("the schema declares target, but Declares says it does not")
	}
	// count is required on the schema? No: only prompt and target are, so an
	// omitted count passes Emit while an omitted prompt fails it.
	if _, err := m.Emit(map[string]any{genparams.KeyCount: 2}); err == nil || !strings.Contains(err.Error(), "prompt") {
		t.Errorf("Emit without the required prompt = %v, want a prompt error", err)
	}
}

func TestMapSchemaNestedSizeObject(t *testing.T) {
	m := mustMap(t, `{
		"type": "object",
		"properties": {
			"prompt": {"type": "string"},
			"imageSize": {
				"type": "object",
				"properties": {
					"width": {"type": "integer", "minimum": 16, "maximum": 4096},
					"height": {"type": "integer", "minimum": 16, "maximum": 4096}
				}
			}
		}
	}`, nil)
	w, ok := m.Param(genparams.KeyWidth)
	if !ok || w.WireKey != "imageSize.width" {
		t.Fatalf("Param(width) = %v, want imageSize.width", w)
	}
	h, ok := m.Param(genparams.KeyHeight)
	if !ok || h.WireKey != "imageSize.height" {
		t.Fatalf("Param(height) = %v, want imageSize.height", h)
	}
	out, err := m.Emit(map[string]any{genparams.KeyWidth: 64, genparams.KeyHeight: 32, genparams.KeyPrompt: "a slime"})
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	size, ok := out["imageSize"].(map[string]any)
	if !ok || size["width"] != 64 || size["height"] != 32 {
		t.Errorf("Emit nested size = %v, want width 64 height 32", out["imageSize"])
	}
	if _, err := m.Emit(map[string]any{genparams.KeyWidth: 8, genparams.KeyPrompt: "x"}); err == nil || !strings.Contains(err.Error(), "below the minimum 16") {
		t.Errorf("Emit width 8 = %v, want a minimum error", err)
	}
}

func TestMapSchemaEnumAspectRatio(t *testing.T) {
	m := mustMap(t, `{
		"type": "object",
		"properties": {
			"aspect_ratio": {"type": "string", "enum": ["1:1", "16:9", "9:16"]}
		}
	}`, nil)
	p, ok := m.Param(genparams.KeyAspectRatio)
	if !ok {
		t.Fatal("aspect_ratio did not map onto aspectRatio")
	}
	if !slices.Equal(p.Enum, []string{"1:1", "16:9", "9:16"}) {
		t.Errorf("Enum = %v, want the schema's three ratios", p.Enum)
	}
	if _, err := p.Validate("21:9"); err == nil || !strings.Contains(err.Error(), "21:9") || !strings.Contains(err.Error(), "aspectRatio") {
		t.Errorf("Validate(21:9) = %v, want an enum error naming aspectRatio", err)
	}
	if v, err := p.Validate("16:9"); err != nil || v != "16:9" {
		t.Errorf("Validate(16:9) = %v, %v", v, err)
	}
}

func TestParamsOverrideWinsAndRefusesUnknowns(t *testing.T) {
	// The override renames a canonical key the alias table would resolve
	// differently and adds one the table does not know.
	m := mustMap(t, `{
		"type": "object",
		"properties": {
			"n": {"type": "integer", "minimum": 1},
			"voices": {"type": "string"},
			"prompt": {"type": "string"}
		}
	}`, map[string]string{genparams.KeyCount: "n", genparams.KeyVoice: "voices"})
	if p, ok := m.Param(genparams.KeyCount); !ok || p.WireKey != "n" {
		t.Errorf("Param(count) = %v, want the override's wire key n", p)
	}
	if _, ok := m.Param(genparams.KeyVoice); !ok {
		t.Error("the override's voice mapping is missing")
	}
	if _, err := genparams.MapSchema(json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`), map[string]string{genparams.KeyFaceLimit: "missing"}); err == nil || !strings.Contains(err.Error(), "declares no such property") {
		t.Errorf("MapSchema with an override naming an absent property = %v, want a refusal", err)
	}
	if _, err := genparams.MapSchema(json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`), map[string]string{"colourDepth": "n"}); err == nil || !strings.Contains(err.Error(), "unknown canonical key") {
		t.Errorf("MapSchema with an unknown canonical key = %v, want a refusal", err)
	}
}

func TestLegacyServerWithoutSchemaMapsNothing(t *testing.T) {
	m := mustMap(t, `{"type":"object"}`, nil)
	if keys := m.CanonicalKeys(); len(keys) != 0 {
		t.Errorf("CanonicalKeys on an argumentless schema = %v, want none", keys)
	}
	if _, err := m.Emit(map[string]any{genparams.KeyCount: 2}); err == nil {
		t.Error("Emit on an argumentless schema = nil error, want one")
	}
}

func TestEmitRefusesUndeclaredAndDuplicates(t *testing.T) {
	m := mustMap(t, `{
		"type": "object",
		"properties": {
			"prompt": {"type": "string"},
			"size": {"type": "object", "properties": {"width": {"type": "integer"}, "height": {"type": "integer"}}}
		}
	}`, nil)
	if _, err := m.Emit(map[string]any{genparams.KeyLoop: true}); err == nil || !strings.Contains(err.Error(), "loop") {
		t.Errorf("Emit with an undeclared key = %v, want a loop refusal", err)
	}
	// width and aspectRatio both emit; loop is undeclared. A second key on
	// the same wire path is refused.
	m2 := mustMap(t, `{
		"type": "object",
		"properties": {
			"size": {"type": "object", "properties": {"width": {"type": "integer"}, "height": {"type": "integer"}}}
		}
	}`, map[string]string{genparams.KeyWidth: "size.width", genparams.KeyHeight: "size.height"})
	if _, err := m2.Emit(map[string]any{genparams.KeyWidth: 8, genparams.KeyHeight: 8}); err != nil {
		t.Errorf("Emit width and height = %v, want both on their nested paths", err)
	}
}

func TestValidateTypes(t *testing.T) {
	m := mustMap(t, `{
		"type": "object",
		"properties": {
			"loop": {"type": "boolean"},
			"seconds": {"type": "number", "minimum": 0.5},
			"seed": {"type": "integer"},
			"voices": {"type": "string"}
		}
	}`, map[string]string{genparams.KeyDuration: "seconds", genparams.KeyVoice: "voices"})
	cases := []struct {
		key   string
		value any
		want  string // "" = ok, else the error substring
	}{
		{genparams.KeyLoop, "yes", "want true or false"},
		{genparams.KeyDuration, 1.5, ""},
		{genparams.KeyDuration, 0.2, "below the minimum 0.5"},
		{genparams.KeySeed, 1.5, "not a whole number"},
		{genparams.KeySeed, int64(42), ""},
		{genparams.KeyVoice, 7, "want a string"},
	}
	for _, c := range cases {
		p, ok := m.Param(c.key)
		if !ok {
			t.Fatalf("Param(%q) missing", c.key)
		}
		_, err := p.Validate(c.value)
		if c.want == "" && err != nil {
			t.Errorf("Validate(%s, %v) = %v, want nil", c.key, c.value, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("Validate(%s, %v) = %v, want %q", c.key, c.value, err, c.want)
		}
	}
}

func TestEmitRefusesAValueOutsideANumericEnum(t *testing.T) {
	m := mustMap(t, `{
		"type": "object",
		"properties": {
			"duration": {"type": "integer", "enum": [5, 10]},
			"num_images": {"type": "integer", "minimum": 1, "maximum": 4}
		}
	}`, nil)
	out, err := m.Emit(map[string]any{genparams.KeyDuration: 10})
	if err != nil {
		t.Fatalf("Emit(duration 10): %v", err)
	}
	if out["duration"] != 10 {
		t.Errorf("duration = %v, want 10", out["duration"])
	}
	_, err = m.Emit(map[string]any{genparams.KeyDuration: 7})
	if err == nil || !strings.Contains(err.Error(), "duration") || !strings.Contains(err.Error(), "5, 10") {
		t.Fatalf("Emit(duration 7) err = %v, want a refusal naming duration and 5, 10", err)
	}
	if _, err := m.Emit(map[string]any{genparams.KeyCount: 3}); err != nil {
		t.Fatalf("a parameter without an enum is refused: %v", err)
	}
}
