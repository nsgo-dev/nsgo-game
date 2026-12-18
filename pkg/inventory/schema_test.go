package inventory_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"testing"
)

func TestSchemaCatalogShape(t *testing.T) {
	s, err := inventory.Schema(jsonschema.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Property("version") == nil || s.Property("items") == nil {
		t.Fatalf("schema properties = %+v", s.Properties)
	}
	if s.AdditionalProperties == nil {
		t.Fatal("schema allows unknown fields")
	}
	items := s.Property("items")
	if items == nil || items.Items == nil || len(items.Items.Types) == 0 || items.Items.Types[0] != jsonschema.TypeObject {
		t.Fatalf("items schema = %+v, want array of item objects", items)
	}
	if items.Items.Property("data") == nil {
		t.Fatalf("item schema missing data property: %+v", items.Items.Properties)
	}
	for _, ver := range []int{inventory.MinVersion, inventory.CurrentVersion} {
		vs, err := inventory.SchemaForVersion(ver, jsonschema.Options{})
		if err != nil {
			t.Fatalf("SchemaForVersion(%d): %v", ver, err)
		}
		vItems := vs.Property("items")
		if vItems == nil || vItems.Items == nil || vItems.Items.Property("data") == nil {
			t.Fatalf("SchemaForVersion(%d) missing item data property", ver)
		}
		if vs.Definitions["DataField"] == nil {
			t.Fatalf("SchemaForVersion(%d) missing DataField definition", ver)
		}
	}
}
