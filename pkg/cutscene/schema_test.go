package cutscene_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/jsonschema"
)

// TestSchemaMatchesPublished checks that Schema with zero options builds the published version 1 and 2 schemas byte for byte, field descriptions included, without reading the package sources.
func TestSchemaMatchesPublished(t *testing.T) {
	for _, tc := range []struct {
		version int
		file    string
	}{
		{cutscene.MinVersion, "cutscene.v1.json"},
		{cutscene.CurrentVersion, "cutscene.v2.json"},
	} {
		s, err := cutscene.Schema(tc.version, jsonschema.Options{})
		if err != nil {
			t.Fatalf("Schema(%d): %v", tc.version, err)
		}
		got, err := s.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("..", "..", "apps", "website", "public", "schemas", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("Schema(%d) differs from the published %s; run go run ./tools/gameschema", tc.version, tc.file)
		}
	}
}

// TestSchemaEnforcesValidateRules checks rules the schemas add to the Go types: version 1 refuses timeline fields and requires source, and version 2 refuses a non-scalar marker argument.
func TestSchemaEnforcesValidateRules(t *testing.T) {
	v1, err := cutscene.Schema(cutscene.MinVersion, jsonschema.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v1.ValidateYAML([]byte("version: 1\nkind: timeline\n")); err == nil || !strings.Contains(err.Error(), "kind") || !strings.Contains(err.Error(), "source") {
		t.Errorf("version 1 timeline without source: %v", err)
	}
	v2, err := cutscene.Schema(cutscene.CurrentVersion, jsonschema.Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := "version: 2\nkind: timeline\nscene: scenes/a.scene.yaml\nlength: 1s\ntracks:\n  - id: signals\n    kind: signal\n    markers:\n      - {at: 0s, name: hit, args: {power: [1, 2]}}\n"
	if err := v2.ValidateYAML([]byte(doc)); err == nil || !strings.Contains(err.Error(), "/args/power") || strings.Count(err.Error(), "\n") != 0 {
		t.Errorf("version 2 marker with a list argument: %v", err)
	}
	if _, err := cutscene.Schema(3, jsonschema.Options{}); err == nil {
		t.Error("Schema(3) succeeded")
	}
}
