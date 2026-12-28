package sceneformat_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestPass3ParseWithDeferredASTErrorParity(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "collider3d",
		Fields: []sceneformat.Field{
			{Name: "layer", Kind: sceneformat.FieldString},
		},
	}); err != nil {
		t.Fatal(err)
	}
	layers, err := sceneformat.NewPhysicsLayerTable([]sceneformat.PhysicsLayerDef{
		{Name: "default", Bit: 0},
		{Name: "props", Bit: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	visLayers, err := sceneformat.NewVisibilityLayerTable([]sceneformat.VisibilityLayerDef{
		{Name: "world", Bit: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	opts := sceneformat.ParseOptions{
		File:             "test.scene.yaml",
		Components:       reg,
		PhysicsLayers:    layers,
		VisibilityLayers: visLayers,
	}

	// Valid scene succeeds without secondary YAML AST parse.
	validYAML := []byte(`version: 4
layers:
  - name: world
    objects:
      - id: obj1
        visibilityLayers: [world]
        components:
          collider3d:
            layer: props
`)
	if _, err := sceneformat.ParseWith(validYAML, opts); err != nil {
		t.Fatalf("valid ParseWith failed: %v", err)
	}

	// Invalid component field must still return *ComponentError with non-zero Line and Column.
	badCompYAML := []byte(`version: 4
layers:
  - name: world
    objects:
      - id: obj1
        components:
          collider3d:
            bogusField: 123
`)
	_, err = sceneformat.ParseWith(badCompYAML, opts)
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) || ce.Line == 0 || ce.Column == 0 || ce.File != "test.scene.yaml" {
		t.Fatalf("bad component error = %#v, want *ComponentError with File/Line/Column", err)
	}

	// Invalid physics layer must still return *loaderr.Error with exact non-zero Line and Column.
	badPhysYAML := []byte(`version: 4
layers:
  - name: world
    objects:
      - id: obj1
        components:
          collider3d:
            layer: nonexistent
`)
	_, err = sceneformat.ParseWith(badPhysYAML, opts)
	var le *loaderr.Error
	if !errors.As(err, &le) || le.Line == 0 || le.Column == 0 || le.File != "test.scene.yaml" {
		t.Fatalf("bad physics layer error = %#v, want *loaderr.Error with File/Line/Column", err)
	}

	// Invalid visibility layer must still return *loaderr.Error with exact non-zero Line and Column.
	badVisYAML := []byte(`version: 4
layers:
  - name: world
    objects:
      - id: obj1
        visibilityLayers: [ghost]
`)
	_, err = sceneformat.ParseWith(badVisYAML, opts)
	le = nil
	if !errors.As(err, &le) || le.Line == 0 || le.Column == 0 || le.File != "test.scene.yaml" {
		t.Fatalf("bad visibility layer error = %#v, want *loaderr.Error with File/Line/Column", err)
	}
}
