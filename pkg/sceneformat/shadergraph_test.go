package sceneformat_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestLocalMaterialShaderGraphAndBoolShaderParams(t *testing.T) {
	const raw = `version: 4
layers:
  - name: world
    objects:
      - id: rock
        mesh: box
        material: materials/snow.material.yaml
        localMaterial: true
        shaderParams:
          float:
            height: 0.75
          bool:
            enableSnow: false
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	obj := doc.Layers[0].Objects[0]
	if !obj.LocalMaterial {
		t.Fatal("LocalMaterial = false, want true")
	}
	if obj.ShaderParams == nil || obj.ShaderParams.IsEmpty() {
		t.Fatal("ShaderParams is empty")
	}
	if got, ok := obj.ShaderParams.Bool["enableSnow"]; !ok || got {
		t.Fatalf("ShaderParams.Bool[enableSnow] = %v, %v", got, ok)
	}

	cp := obj.ShaderParams.Clone()
	if !cp.Equal(obj.ShaderParams) {
		t.Fatal("Clone not Equal")
	}
	cp.Delete("enableSnow")
	if cp.Equal(obj.ShaderParams) {
		t.Fatal("Delete did not remove bool param")
	}

	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(enc) != string(enc2) {
		t.Fatalf("round-trip mismatch:\n%s\n---\n%s", enc, enc2)
	}
}
