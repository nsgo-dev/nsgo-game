package resource_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// builtInKinds lists the kinds Schema has an arm for, in its oneOf order.
var builtInKinds = []resource.Kind{
	resource.KindMaterial, resource.KindCurve, resource.KindGradient, resource.KindAnimation, resource.KindTheme, resource.KindBusLayout,
	resource.KindPhysicsMaterial, resource.KindAnimGraph, resource.KindSound, resource.KindMusic, resource.KindLabelStyle, resource.KindSoundBlend,
}

// TestKindSchemaValidatesMaterialFixtures checks that the material schema accepts every material file in the repository that Parse accepts, and points at the key of a material that has one its kind does not define.
func TestKindSchemaValidatesMaterialFixtures(t *testing.T) {
	s, err := resource.KindSchema(resource.KindMaterial, jsonschema.Options{ID: resource.SchemaURL})
	if err != nil {
		t.Fatal(err)
	}
	if s.Schema != jsonschema.Draft07 || s.ID != resource.SchemaURL || s.Property("type").Const != "material" {
		t.Fatalf("KindSchema(material) root = $schema %q, $id %q, type %v", s.Schema, s.ID, s.Property("type").Const)
	}
	checked := 0
	err = filepath.WalkDir(filepath.Join("..", ".."), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != filepath.Join("..", "..") && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".material.yaml") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if r, err := resource.Parse(data); err != nil || r.Kind() != resource.KindMaterial {
			return nil
		}
		checked++
		if err := s.ValidateYAML(data); err != nil {
			t.Errorf("%s: Parse accepts it, the material schema refuses it: %v", path, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no material fixture found")
	}

	err = s.ValidateYAML([]byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughnes: 0.5\n"))
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) || len(verr.Issues) != 1 || verr.Issues[0].Path != "/roughnes" {
		t.Fatalf("misspelled key: error = %v, want one issue at /roughnes", err)
	}
}

// TestSchemaArmsAreKindSchemas checks that each arm of Schema's oneOf, with its $refs resolved, is the schema KindSchema returns for that kind, so the two cannot diverge.
func TestSchemaArmsAreKindSchemas(t *testing.T) {
	root, err := resource.Schema(jsonschema.Options{ID: resource.SchemaURL, Title: "resources"})
	if err != nil {
		t.Fatal(err)
	}
	if len(root.OneOf) != len(builtInKinds) {
		t.Fatalf("Schema has %d arms, want %d", len(root.OneOf), len(builtInKinds))
	}
	for i, kind := range builtInKinds {
		ks, err := resource.KindSchema(kind, jsonschema.Options{})
		if err != nil {
			t.Fatalf("KindSchema(%s): %v", kind, err)
		}
		if ks.Schema != jsonschema.Draft07 || ks.ID != "" || ks.Title != "" {
			t.Fatalf("KindSchema(%s) root keywords = %q %q %q", kind, ks.Schema, ks.ID, ks.Title)
		}
		arm := resolveRefs(t, root.OneOf[i], root.Definitions, 0)
		want := resolveRefs(t, ks, ks.Definitions, 0)
		armJSON, err := withoutRootKeywords(arm).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		wantJSON, err := withoutRootKeywords(want).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if string(armJSON) != string(wantJSON) {
			t.Errorf("Schema arm %d differs from KindSchema(%s):\narm:  %s\nkind: %s", i, kind, armJSON, wantJSON)
		}
	}
}

// TestKindSchemaRefusesUnknownKinds checks that KindSchema has no schema for a kind that is not built in.
func TestKindSchemaRefusesUnknownKinds(t *testing.T) {
	for _, kind := range []resource.Kind{"", "spaceship"} {
		if _, err := resource.KindSchema(kind, jsonschema.Options{}); err == nil || !strings.Contains(err.Error(), "built-in kinds only") {
			t.Errorf("KindSchema(%q) error = %v, want an unknown-kind error", kind, err)
		}
	}
}

// withoutRootKeywords returns a copy of s without the keywords only a root schema has.
func withoutRootKeywords(s *jsonschema.Schema) *jsonschema.Schema {
	c := *s
	c.Schema, c.ID, c.Title, c.Definitions = "", "", "", nil
	return &c
}

// resolveRefs returns a copy of s with every "#/definitions/<name>" $ref replaced by that definition, itself resolved, so schemas that keep their definitions in different places compare equal.
func resolveRefs(t *testing.T, s *jsonschema.Schema, defs map[string]*jsonschema.Schema, depth int) *jsonschema.Schema {
	t.Helper()
	if s == nil {
		return nil
	}
	if depth > 64 {
		t.Fatal("recursive $ref")
	}
	if name, ok := strings.CutPrefix(s.Ref, "#/definitions/"); ok {
		def, ok := defs[name]
		if !ok {
			t.Fatalf("$ref %q has no definition", s.Ref)
		}
		return resolveRefs(t, def, defs, depth+1)
	}
	c := *s
	c.Items = resolveRefs(t, s.Items, defs, depth+1)
	c.AdditionalProperties = resolveRefs(t, s.AdditionalProperties, defs, depth+1)
	c.Properties = nil
	for _, p := range s.Properties {
		c.Properties = append(c.Properties, jsonschema.Property{Name: p.Name, Schema: resolveRefs(t, p.Schema, defs, depth+1)})
	}
	for _, list := range []*[]*jsonschema.Schema{&c.AllOf, &c.OneOf} {
		resolved := make([]*jsonschema.Schema, 0, len(*list))
		for _, sub := range *list {
			resolved = append(resolved, resolveRefs(t, sub, defs, depth+1))
		}
		if len(resolved) > 0 {
			*list = resolved
		}
	}
	c.Definitions = nil
	return &c
}

// TestSchemaMatchesPublished checks that Schema, describing fields from schemadocs rather than the package sources, builds the published resource.v1.json byte for byte, and that KindSchema describes fields too.
func TestSchemaMatchesPublished(t *testing.T) {
	s, err := resource.Schema(jsonschema.Options{ID: resource.SchemaURL, Title: "NSGo game resource (version 1)"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "docs", "public", "schemas", "resource.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Error("Schema differs from the published resource.v1.json; run go run ./tools/gameschema")
	}
	m, err := resource.KindSchema(resource.KindMaterial, jsonschema.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Property("roughness").Description == "" {
		t.Error("KindSchema(material) has no description for roughness")
	}
}
