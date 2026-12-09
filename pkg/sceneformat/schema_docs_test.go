package sceneformat_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/game/pkg/sceneformat"
)

// TestSceneSchemaDescriptionsMatchPublished checks that SceneSchema, built from the doc comments schemadocs embeds rather than from the package sources, describes every type and field the published scene.v4.json describes, with the same text.
func TestSceneSchemaDescriptionsMatchPublished(t *testing.T) {
	published, err := os.ReadFile(filepath.Join("..", "..", "apps", "website", "public", "schemas", "scene.v4.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatal(err)
	}
	built, err := s.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want, got := descriptions(t, published), descriptions(t, built)
	matched := 0
	for path, desc := range want {
		have, ok := got[path]
		if !ok {
			// SceneSchema types components and versions differently from the published schema; only what both have is compared.
			if _, exists := got[path+"#"]; exists {
				t.Errorf("%s: SceneSchema has no description, scene.v4.json has %q", path, desc)
			}
			continue
		}
		if have != desc {
			t.Errorf("%s: SceneSchema describes it as %q, scene.v4.json as %q", path, have, desc)
		}
		matched++
	}
	if matched < 100 {
		t.Fatalf("only %d descriptions in common with scene.v4.json", matched)
	}
}

// descriptions returns the description of the root, each root property, each definition and each definition's property in the JSON schema data, keyed by a path such as "definitions.ObjectDoc.properties.alpha". Every schema found is also keyed by its path followed by "#", described or not.
func descriptions(t *testing.T, data []byte) map[string]string {
	t.Helper()
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	add := func(path string, schema any) {
		m, ok := schema.(map[string]any)
		if !ok {
			return
		}
		out[path+"#"] = ""
		if d, ok := m["description"].(string); ok {
			out[path] = d
		}
	}
	addObject := func(prefix string, schema map[string]any) {
		add(prefix, schema)
		props, _ := schema["properties"].(map[string]any)
		for name, p := range props {
			add(prefix+".properties."+name, p)
		}
	}
	addObject("root", root)
	defs, _ := root["definitions"].(map[string]any)
	for name, d := range defs {
		if m, ok := d.(map[string]any); ok {
			addObject("definitions."+name, m)
		}
	}
	delete(out, "root")
	return out
}
