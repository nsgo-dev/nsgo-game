package sceneformat_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestObjectTintParseBuildSyncAndOverride(t *testing.T) {
	raw := []byte(`version: 2
layers:
  - name: main
    objects:
      - id: hero
        tint: "#ff4040"
        sprite:
          atlas: sheet
          frame: idle
`)
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	wantRed, _ := core.ParseColor("#ff4040")
	if got := doc.Layers[0].Objects[0].EffectiveTint(); got != wantRed {
		t.Fatalf("EffectiveTint = %#08x, want %#08x", got, wantRed)
	}
	atlas := &sprite.Atlas{
		Frames: map[string]sprite.Frame{
			"idle": {Name: "idle", W: 16, H: 16},
		},
	}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"sheet": atlas})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	bo := built.Object("hero")
	if bo.Sprite.Tint != wantRed {
		t.Fatalf("built Sprite.Tint = %#08x, want %#08x", bo.Sprite.Tint, wantRed)
	}
	bo.Doc.Tint = "#40ff80"
	bo.Sync()
	wantGreen, _ := core.ParseColor("#40ff80")
	if bo.Sprite.Tint != wantGreen {
		t.Fatalf("synced Sprite.Tint = %#08x, want %#08x", bo.Sprite.Tint, wantGreen)
	}
	// Transparent black (#00000000, core.Color(0)) must still drive alpha to 0 instead of falling back to untinted.
	bo.Doc.Tint = "#00000000"
	bo.Sync()
	if bo.Sprite.Alpha != 0 {
		t.Fatalf("synced transparent tint Sprite.Alpha = %v, want 0", bo.Sprite.Alpha)
	}

	// Invalid CSS color tint is refused.
	if _, err := sceneformat.Parse([]byte("version: 2\nlayers:\n  - name: main\n    objects:\n      - id: hero\n        tint: notacolor\n")); err == nil {
		t.Fatal("expected invalid tint color to be refused")
	}
}

func TestFieldColorRegistrationAndValidation(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "glow",
		Fields: []sceneformat.Field{
			{Name: "color", Kind: sceneformat.FieldColor, Default: "#ffffff", Doc: "Glow color."},
		},
	}); err != nil {
		t.Fatalf("Register FieldColor: %v", err)
	}
	resolved, err := reg.Resolve("glow", nil)
	if err != nil || resolved["color"] != "#ffffff" {
		t.Fatalf("Resolve default = %v, %v; want #ffffff", resolved, err)
	}
	resolved, err = reg.Resolve("glow", map[string]any{"color": "rgba(255, 64, 64, 0.5)"})
	if err != nil || resolved["color"] != "rgba(255, 64, 64, 0.5)" {
		t.Fatalf("Resolve custom = %v, %v", resolved, err)
	}
	if _, err := reg.Resolve("glow", map[string]any{"color": "notacolor"}); err == nil {
		t.Fatal("expected invalid FieldColor value to be refused")
	}
	if _, err := reg.Resolve("glow", map[string]any{"color": 123}); err == nil {
		t.Fatal("expected non-string FieldColor value to be refused")
	}
	if sceneformat.FieldColor.String() != "color" {
		t.Fatalf("FieldColor.String() = %q, want color", sceneformat.FieldColor.String())
	}
}
